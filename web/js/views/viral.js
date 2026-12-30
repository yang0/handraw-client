import { api, bindNativeMediaDrag, clear, closeModal, confirmModal, copyMediaToWeChat, copyText, el, getCachedApi, getToken, inkFeedback, localImg, onEvent, openURL, promptModal, pulseAnchor, showModal, showStackedModal, toast, viralCoverImg, viralVideoSrc } from "../api.js";
import { ensureYouTubeLocalVideo } from "../yt-ejs-solver.js";
import { createCardSizeSwitcher, masonry } from "../masonry.js";
import { createTextModelPicker, openSharedSkillPickerModal } from "../skills-ui.js";
import { openClipperSetupModal } from "./inspirations.js";
import { BALANCE_UPDATED_EVENT, openWallet } from "../economy.js";
import { createCloudArchiveController, createHotRanksController, createTopicSearchController, createViralMoreMenu, createViralStatusCapsule, isInsufficientCashError, isWithinDailyCloudBudget, openCloudBillingHistoryModal, openCloudSyncConfirmModal, openInsufficientCashModal, refreshViralCloudStatus, renderCloudAccountSearchPane, resolveExternalPostLink, triggerCloudPostDetailWithConfirm } from "./viral_cloud.js";
import { createTopicEditorController } from "./topic-editor.js";
import { createViralAccountsController, openRadarAIGroupModal } from "./viral-accounts.js";
import { mountBriefingView } from "./viral-briefing.js";
import { openBookmarkSyncModal, openVaultAIOrganizeModal, openVaultSynthesizeModal, renderVaultResurfaceStrip } from "./viral-vault-alchemy.js";
import {
  attachRetryableCoverError,
  bindDetailKeyboardController,
  buildDetailNavBar,
  buildMetricSparklineSVG,
  classifyItemFreshness,
  isTypingOrImeEvent,
  normalizeCloudItemToModalPost,
  renderMagazineArticleBody,
  renderTimeBucketDivider,
  renderTranslateBar,
  renderUnifiedMetricChips,
} from "./viral-detail-modal.js";

const VIRAL_SNAP_KEY = "handraw_viral_snap_v1";

function loadViralSnap() {
  try {
    const raw = JSON.parse(localStorage.getItem(VIRAL_SNAP_KEY) || "null");
    if (raw && typeof raw === "object" && !Array.isArray(raw)) return raw;
  } catch {}
  return {};
}

function saveViralSnap(patch) {
  try {
    const next = { ...loadViralSnap(), ...(patch || {}), updatedAt: Date.now() };
    localStorage.setItem(VIRAL_SNAP_KEY, JSON.stringify(next));
  } catch {}
}

const PLATFORM_META = {
  douyin: { label: "抖音", short: "抖音", tone: "dy" },
  xiaohongshu: { label: "小红书", short: "小红书", tone: "xhs" },
  bilibili: { label: "B站", short: "B站", tone: "bili" },
  youtube: { label: "YouTube", short: "YouTube", tone: "yt" },
  wechat_article: { label: "公众号文章", short: "公众号", tone: "wx" },
  wechat_gallery: { label: "公众号贴图", short: "小绿书", tone: "wx" },
  x_article: { label: "X / 文章", short: "X", tone: "x" },
  wechat_channels: { label: "微信视频号", short: "视频号", tone: "wx" },
  rss: { label: "RSS", short: "RSS", tone: "rss" },
  web: { label: "网页", short: "网页", tone: "web" },
  other: { label: "其他", short: "其他", tone: "web" },
};

const RADAR_PLATFORMS = [
  { id: "all", label: "全部平台" },
  { id: "douyin", label: "抖音" },
  { id: "xiaohongshu", label: "小红书" },
  { id: "wechat_article", label: "公众号 ☁" },
  { id: "wechat_channels", label: "视频号 ☁" },
  { id: "x_article", label: "X" },
  { id: "bilibili", label: "B站" },
  { id: "youtube", label: "YouTube" },
  { id: "rss", label: "RSS" },
];

const VAULT_PLATFORM_FILTERS = [
  { id: "all", label: "全部" },
  { id: "xiaohongshu", label: "小红书" },
  { id: "douyin", label: "抖音" },
  { id: "wechat_article", label: "公众号" },
  { id: "wechat_channels", label: "视频号" },
  { id: "bilibili", label: "B站" },
  { id: "youtube", label: "YouTube" },
  { id: "x_article", label: "X 文章" },
  { id: "other", label: "本地/其他" },
];

const CLOUD_RADAR_PLATFORM_IDS = new Set(["wechat_article", "wechat_channels"]);

const GUARD_PLATFORM_META = [
  { id: "xiaohongshu", label: "小红书", risk: "high", openUrl: "https://www.xiaohongshu.com/explore", hint: "本地/扩展账号可按需开启静默巡检，建议保持低频与随机长冷却；云端账号仅手动触发同步" },
  { id: "douyin", label: "抖音", risk: "medium", openUrl: "https://www.douyin.com/", hint: "通过 Chrome 扩展静默巡检，建议保留夜间静默模拟真人作息" },
  { id: "wechat_article", label: "公众号", risk: "medium", openUrl: "https://mp.weixin.qq.com/", hint: "本地直连/扩展账号可独立开关静默定时巡检；云端账号仅按需手动同步" },
  { id: "wechat_channels", label: "视频号", risk: "low", openUrl: "https://channels.weixin.qq.com/", hint: "本地直连账号可独立开关静默定时巡检；云端账号仅按需手动同步" },
  { id: "x_article", label: "X", risk: "medium", openUrl: "https://x.com/home", hint: "自动获取全文与配图，访问过频时会自动暂停休息" },
  { id: "bilibili", label: "B站", risk: "low", openUrl: "https://www.bilibili.com/", hint: "直接获取公开内容，稳定不易受限，可保持较高更新频率" },
  { id: "youtube", label: "YouTube", risk: "low", openUrl: "https://www.youtube.com/", hint: "官方订阅通道，极低风险" },
  { id: "rss", label: "RSS", risk: "low", openUrl: "", hint: "标准订阅源，极低风险" },
];

const GUARD_RISK_LABEL = { high: "高风控", medium: "中风控", low: "低风控" };

function defaultPlatformPolicies() {
  return {
    xiaohongshu: { enabled: true, intervalMinutes: 360, maxPerHour: 4, maxPerDay: 24, minCooldownSec: 90, maxCooldownSec: 180, quietHours: true, circuitBreakMin: 240 },
    wechat_article: { enabled: true, intervalMinutes: 240, maxPerHour: 6, maxPerDay: 36, minCooldownSec: 65, maxCooldownSec: 120, quietHours: true, circuitBreakMin: 240 },
    douyin: { enabled: true, intervalMinutes: 180, maxPerHour: 8, maxPerDay: 48, minCooldownSec: 30, maxCooldownSec: 65, quietHours: true, circuitBreakMin: 180 },
    x_article: { enabled: true, intervalMinutes: 180, maxPerHour: 8, maxPerDay: 48, minCooldownSec: 35, maxCooldownSec: 75, quietHours: true, circuitBreakMin: 180 },
    wechat_channels: { enabled: true, intervalMinutes: 180, maxPerHour: 12, maxPerDay: 80, minCooldownSec: 15, maxCooldownSec: 35, quietHours: false, circuitBreakMin: 120 },
    bilibili: { enabled: true, intervalMinutes: 120, maxPerHour: 20, maxPerDay: 120, minCooldownSec: 10, maxCooldownSec: 25, quietHours: false, circuitBreakMin: 60 },
    youtube: { enabled: true, intervalMinutes: 120, maxPerHour: 30, maxPerDay: 240, minCooldownSec: 5, maxCooldownSec: 15, quietHours: false, circuitBreakMin: 60 },
    rss: { enabled: true, intervalMinutes: 120, maxPerHour: 30, maxPerDay: 240, minCooldownSec: 5, maxCooldownSec: 15, quietHours: false, circuitBreakMin: 60 },
  };
}

function presetForPlatform(plat, mode) {
  const base = defaultPlatformPolicies()[plat] || defaultPlatformPolicies().bilibili;
  if (mode === "balanced") return { ...base };
  if (mode === "safe") {
    return {
      ...base,
      intervalMinutes: Math.min(1440, Math.round(base.intervalMinutes * 1.5)),
      maxPerHour: Math.max(2, Math.floor(base.maxPerHour * 0.6)),
      maxPerDay: Math.max(8, Math.floor(base.maxPerDay * 0.6)),
      minCooldownSec: Math.min(300, Math.round(base.minCooldownSec * 1.5)),
      maxCooldownSec: Math.min(480, Math.round(base.maxCooldownSec * 1.5)),
      quietHours: true,
      circuitBreakMin: Math.min(480, Math.round(base.circuitBreakMin * 1.5)),
    };
  }
  const minIv = plat === "xiaohongshu" ? 120 : (plat === "wechat_article" ? 60 : 30);
  const minCool = plat === "xiaohongshu" ? 45 : (plat === "wechat_article" ? 30 : (plat === "douyin" || plat === "x_article" ? 15 : 5));
  return {
    ...base,
    intervalMinutes: Math.max(minIv, Math.round(base.intervalMinutes * 0.5)),
    maxPerHour: Math.min(plat === "xiaohongshu" ? 8 : (plat === "wechat_article" ? 12 : 40), Math.round(base.maxPerHour * 1.5)),
    maxPerDay: Math.min(plat === "xiaohongshu" ? 60 : (plat === "wechat_article" ? 80 : 360), Math.round(base.maxPerDay * 1.5)),
    minCooldownSec: Math.max(minCool, Math.round(base.minCooldownSec * 0.65)),
    maxCooldownSec: Math.max(minCool + 10, Math.round(base.maxCooldownSec * 0.65)),
    quietHours: plat === "xiaohongshu" || plat === "wechat_article",
  };
}

function isLikelyNonImageViralMediaUrl(raw) {
  const s = String(raw || "").trim();
  if (!s) return true;
  if (/wxapp\.tc\.qq\.com\/.*\/stodownload\b/i.test(s) || /\/stodownload\?/i.test(s)) return true;
  if (/(?:^|\/\/|[.])(?:mpvideo\.qpic\.cn|finder\.video\.qq\.com)\b/i.test(s)) return true;
  if (/\.(?:mp4|mov|m3u8|flv|webm|avi|mkv)(?:[?#]|$)/i.test(s)) return true;
  return false;
}

function stripGalleryMarkdownMediaFromBody(rawText) {
  const s = String(rawText || "");
  if (!s) return "";
  return s
    .replace(/^[ \t]*!\[[^\]]*\]\(\s*(?:https?:\/\/|\/files\/)[^)]+\)[ \t]*$/gm, "")
    .replace(/\n{3,}/g, "\n\n")
    .trim();
}

// Extracts deduplicated headline, body, fullText, and all media URLs for clean card & local reader rendering.
function mediaAssetDedupKey(raw) {
  const s = String(raw || "").trim();
  if (!s) return "";
  try {
    const u = new URL(s);
    const host = u.hostname.toLowerCase();
    let path = u.pathname || "";
    if (host.includes("xhscdn.com")) {
      // Xiaohongshu signed CDN URLs change timestamp/hash prefix (/202612132248/<32hex>/) and !nd_... style suffix.
      path = path.replace(/^\/\d{8,14}\/[0-9a-f]{16,64}\//i, "/").replace(/![^/]+$/, "");
      return `xhscdn:${path}`;
    }
    if (host.includes("pbs.twimg.com")) {
      return `twimg:${path}`;
    }
    if (host.includes("hdslb.com")) {
      return `bili:${path.replace(/@[^/]+$/, "")}`;
    }
    if (host.includes("mmbiz.qpic.cn")) {
      return `wxpic:${path}`;
    }
    const keyParams = [];
    for (const k of ["filekey", "m", "id", "vid", "media_id", "pic_id"]) {
      const v = u.searchParams.get(k);
      if (v) keyParams.push(`${k}=${v}`);
    }
    return keyParams.length ? `${host}${path}?${keyParams.join("&")}` : `${host}${path}`;
  } catch {
    return s;
  }
}

function extractPostReadingContent(post) {
  const rawTitle = String(post?.title || "").trim();
  const rawSummary = String(post?.summary || "").trim();
  const rawFull = String(post?.fullText || "").trim();

  // Deduplicate legacy cached posts where summary started with title.
  let cleanSummary = rawSummary;
  if (rawTitle && cleanSummary && cleanSummary.startsWith(rawTitle)) {
    cleanSummary = cleanSummary.slice(rawTitle.length).replace(/^[\s\n:：-]+/, "").trim();
  }

  let fullText = rawFull;
  if (!fullText) {
    if (rawTitle && cleanSummary) fullText = `${rawTitle}\n\n${cleanSummary}`;
    else fullText = rawTitle || cleanSummary;
  }

  let headline = rawTitle;
  let bodyText = cleanSummary;
  if (rawFull) {
    const lines = rawFull.split("\n");
    const firstNonEmptyIdx = lines.findIndex((l) => l.trim() !== "");
    if (firstNonEmptyIdx >= 0) {
      const firstL = lines[firstNonEmptyIdx].trim();
      const rest = lines.slice(firstNonEmptyIdx + 1).join("\n").trim();
      if (!headline) headline = firstL;
      if (firstL === headline || headline.startsWith(firstL) || firstL.startsWith(headline)) {
        bodyText = rest;
      } else {
        bodyText = rawFull;
      }
    }
  }

  const mediaUrls = [];
  const seen = new Set();
  const addU = (u) => {
    const s = String(u || "").trim();
    if (!s || isLikelyNonImageViralMediaUrl(s)) return;
    const key = mediaAssetDedupKey(s);
    if (seen.has(key)) return;
    seen.add(key);
    mediaUrls.push(s);
  };
  if (Array.isArray(post?.mediaUrls)) {
    for (const u of post.mediaUrls) addU(u);
  }
  if (!mediaUrls.length && rawFull) {
    for (const m of rawFull.matchAll(/!\[[^\]]*\]\(\s*(https?:\/\/[^)\s]+)\s*\)/g)) {
      addU(m[1]);
    }
  }
  if (post?.coverUrl && !(post?.platform === "wechat_article" && mediaUrls.length > 0)) {
    addU(post.coverUrl);
  }

  return { headline, bodyText, fullText, mediaUrls };
}

function fmtTimeClock(iso) {
  if (!iso) return "";
  try {
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return "";
    return `${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`;
  } catch {
    return "";
  }
}

const RADAR_BATCH_SIZE = 36;
const VAULT_BATCH_SIZE = 48;
const VIRAL_TRANS_MODEL_KEY = "handraw_viral_translate_model";
const VIRAL_VIEW_MODE_KEY = "handraw_viral_view_mode";

function normalizeViewMode(v) {
  return (v === "list" || v === "split" || v === "grid") ? v : "grid";
}
function loadSavedViewMode() {
  try { return normalizeViewMode(localStorage.getItem(VIRAL_VIEW_MODE_KEY)); } catch { return "grid"; }
}
function saveViewMode(mode) {
  try { localStorage.setItem(VIRAL_VIEW_MODE_KEY, normalizeViewMode(mode)); } catch {}
}

function loadSavedTransModel() {
  try { return localStorage.getItem(VIRAL_TRANS_MODEL_KEY) || ""; } catch { return ""; }
}
function saveTransModel(ref) {
  try { localStorage.setItem(VIRAL_TRANS_MODEL_KEY, ref || ""); } catch {}
}


function platformInfo(id) {
  return PLATFORM_META[id] || PLATFORM_META.other;
}

function fmtCount(n) {
  const v = Number(n || 0);
  if (!Number.isFinite(v) || v <= 0) return "";
  if (v >= 1e8) return (v / 1e8).toFixed(1).replace(/\.0$/, "") + "亿";
  if (v >= 1e4) return (v / 1e4).toFixed(1).replace(/\.0$/, "") + "万";
  if (v >= 1e3) return (v / 1e3).toFixed(1).replace(/\.0$/, "") + "k";
  return String(Math.round(v));
}

function fmtBytes(n) {
  const b = Number(n || 0);
  if (!Number.isFinite(b) || b <= 0) return "0 KB";
  if (b < 1024 * 1024) return `${Math.max(1, Math.round(b / 1024))} KB`;
  return `${(b / (1024 * 1024)).toFixed(1)} MB`;
}

function fmtDuration(sec) {
  const s = Number(sec || 0);
  if (!s || s < 0) return "";
  const m = Math.floor(s / 60);
  const r = Math.floor(s % 60);
  return `${m}:${String(r).padStart(2, "0")}`;
}

function fmtRelativeTime(iso) {
  if (!iso) return "";
  try {
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return "";
    const diffSec = Math.floor((Date.now() - d.getTime()) / 1000);
    if (diffSec < 60) return "刚刚";
    if (diffSec < 3600) return `${Math.floor(diffSec / 60)}分钟前`;
    if (diffSec < 86400) return `${Math.floor(diffSec / 3600)}小时前`;
    if (diffSec < 86400 * 7) return `${Math.floor(diffSec / 86400)}天前`;
    return `${d.getMonth() + 1}/${d.getDate()}`;
  } catch {
    return "";
  }
}

function fmtDateShort(iso) {
  if (!iso) return "";
  try {
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return String(iso).slice(0, 10);
    return `${d.getMonth() + 1}/${d.getDate()} ${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`;
  } catch {
    return "";
  }
}

// Distinguish genuine source publish time vs crawler fetch time across radar cards and detail modals (#576).
function resolveRadarTimeMeta(post) {
  const pub = String(post?.publishedAt || "").trim();
  const fetched = String(post?.fetchedAt || "").trim();
  if (pub && pub !== fetched) {
    const rel = fmtRelativeTime(pub);
    const full = fmtDateShort(pub);
    return {
      kind: "published",
      iso: pub,
      cardText: rel || full,
      cardTitle: full ? `发布时间：${full}` : "",
      detailText: full ? `发布于 ${full}` : "",
    };
  }
  const fIso = fetched || pub;
  if (!fIso) return { kind: "", iso: "", cardText: "", cardTitle: "", detailText: "" };
  const rel = fmtRelativeTime(fIso);
  const full = fmtDateShort(fIso);
  return {
    kind: "fetched",
    iso: fIso,
    cardText: rel ? `抓取 ${rel}` : (full ? `抓取 ${full}` : ""),
    cardTitle: full ? `抓取时间：${full}（原帖列表未提供发布时间）` : "",
    detailText: full ? `抓取于 ${full}` : "",
  };
}

function defaultAspectRatio(platform, contentType) {
  if (platform === "douyin" || platform === "xiaohongshu" || platform === "wechat_channels" || contentType === "note") {
    return "3 / 4";
  }
  if (platform === "bilibili" || platform === "youtube" || platform === "wechat_article") {
    return "16 / 9";
  }
  return "4 / 3";
}

function readFileAsDataURL(file) {
  return new Promise((resolve, reject) => {
    const fr = new FileReader();
    fr.onload = () => resolve(String(fr.result || ""));
    fr.onerror = () => reject(new Error("读取文件失败"));
    fr.readAsDataURL(file);
  });
}

function renderMetricChips(m = {}, opts = {}) {
  return renderUnifiedMetricChips(m, opts);
}

function isAccountIssueStatus(st) {
  return st === "risk_control" || st === "needs_login" || st === "transient" || st === "error";
}

function accountStatusText(acc) {
  if (!acc) return "";
  switch (acc.status) {
    case "syncing": return acc.stageLabel || "正在抓取主页…";
    case "queued": return acc.stageLabel || "排队待拉取";
    case "risk_control": return "🛡 触发验证/限流";
    case "needs_login": return "🔑 未登录/游客态";
    case "transient": return "⏳ 暂未就绪/待重试";
    case "error": return "⚠ 异常";
    case "ok": return acc.lastCheckedAt ? fmtRelativeTime(acc.lastCheckedAt) : "已同步";
    default: return "待巡检";
  }
}

function accountShortIssueTag(st) {
  switch (st) {
    case "risk_control": return "验证/限流";
    case "needs_login": return "未登录";
    case "transient": return "待重试";
    case "error": return "异常";
    default: return "";
  }
}

function accountIssueHint(acc) {
  if (!acc) return "";
  const rawErr = String(acc.lastError || "").trim();
  switch (acc.status) {
    case "risk_control":
      return `🛡 ${rawErr || "触发安全验证或限流，请在 Chrome 正常浏览过一次验证后再恢复（并非未登录）"}`;
    case "needs_login":
      return `🔑 ${rawErr || "检测到未登录/游客态，请在 Chrome 打开平台确认登录，登录后将自动恢复"}`;
    case "transient":
      return `⏳ ${rawErr || "页面暂未就绪，后台将按退避节奏自动重试（并非未登录）"}`;
    case "error":
      return `⚠ ${rawErr || "上次巡检未成功，可点击右侧去浏览器查看或重新巡检"}`;
    default:
      return rawErr;
  }
}

const SYNC_STEP_DEFS = [
  { key: "queued", label: "识别入队" },
  { key: "connecting", label: "抓取主页" },
  { key: "ingesting", label: "解析入库" },
  { key: "done", label: "完成" },
];

function resolveAccountSyncStage(acc, act, workerOnline) {
  const stageRaw = act?.stage || acc?.stage || "";
  const st = acc?.status || "";
  let stage = stageRaw;
  if (!stage) {
    if (isAccountIssueStatus(st)) stage = "error";
    else if (st === "syncing") stage = "connecting";
    else if (st === "queued") stage = "queued";
    else if (st === "ok") stage = "done";
    else stage = "idle";
  }
  const pct = Number(act?.progress || acc?.progress || (
    stage === "done" || stage === "error" ? 100 :
    stage === "ingesting" ? 80 :
    stage === "connecting" ? 48 :
    stage === "idle" ? 0 : 18
  ));
  let label = act?.stageLabel || acc?.stageLabel || "";
  if (!label) {
    if (stage === "error") label = acc?.lastError || "抓取遇到异常";
    else if (stage === "done") label = (act?.added ?? acc?.lastAdded ?? 0) > 0 ? `✓ 完成 · 新增 ${act?.added ?? acc?.lastAdded} 条` : "已完成 · 库内已是最新";
    else if (stage === "idle") label = "待巡检";
    else if (stage === "ingesting") label = "正在解析作品与去重入库…";
    else if (stage === "connecting") label = acc?.engine === "extension" ? "Chrome 捕手已接单，正在静默抓取…" : "正在直连抓取主页与最新作品…";
    else if (acc?.engine === "extension" && !workerOnline) label = "已入队，等待 Chrome「手绘风灵感捕手」扩展接单…";
    else label = "已入队，准备开始抓取…";
  }
  return {
    stage,
    pct: Math.max(8, Math.min(100, pct)),
    label,
    added: Number(act?.added ?? acc?.lastAdded ?? 0) || 0,
    isLive: stage === "queued" || stage === "connecting" || stage === "ingesting",
    isError: stage === "error" || isAccountIssueStatus(st),
  };
}

function makeRadarWaveEl(tone = "live") {
  const wrap = el("span", { class: `vr-radar-wave is-${tone}`, "aria-hidden": "true" },
    el("span", { class: "vr-radar-ring vr-radar-ring-1" }),
    el("span", { class: "vr-radar-ring vr-radar-ring-2" }),
    el("span", { class: "vr-radar-core" })
  );
  return wrap;
}

function parseLinkPreviewChips(rawText) {
  const lines = String(rawText || "").split(/[\n\r]+/).map((s) => s.trim()).filter(Boolean);
  const items = [];
  const seen = new Set();
  for (const line of lines) {
    const urlMatch = line.match(/https?:\/\/[^\s，。！）>"'【】]+/i);
    const tok = urlMatch ? urlMatch[0] : line;
    const low = tok.toLowerCase();
    let plat = "";
    if (/douyin\.com|iesdouyin\.com/.test(low)) plat = "douyin";
    else if (/xiaohongshu\.com|xhslink\.(?:com|cn)/.test(low)) plat = "xiaohongshu";
    else if (/bilibili\.com|b23\.tv/.test(low)) plat = "bilibili";
    else if (/youtube\.com|youtu\.be/.test(low)) plat = "youtube";
    else if (/x\.com\/|twitter\.com\//.test(low)) plat = "x_article";
    else if (/mp\.weixin\.qq\.com/.test(low)) plat = "wechat_article";
    else if (/weixin\.qq\.com\/sph\/|channels\.weixin\.qq\.com/.test(low)) plat = "wechat_channels";
    else if (/^https?:\/\/.+/i.test(low)) plat = "rss";
    else if (/^(?:公众号|wx|mp)[:：]\s*\S+/.test(line)) plat = "wechat_article";
    if (!plat) continue;
    const key = `${plat}:${tok}`;
    if (seen.has(key)) continue;
    seen.add(key);
    const isDirect = plat === "bilibili" || plat === "youtube" || plat === "rss" || plat === "wechat_channels" ||
      (plat === "wechat_article" && (/mp\.weixin\.qq\.com\/s|appmsgalbum|__biz=/.test(low)));
    items.push({ platform: plat, engine: isDirect ? "direct" : "extension", raw: tok });
    if (items.length >= 20) break;
  }
  return items;
}

const VIRAL_VIEW_STATE_KEY = "handraw_viral_view_state";
let savedViralViewState = null;
const activeYouTubeCaches = new Map();     // ytVid -> { vid, sourceUrl, postId, itemId, title, pct, msg, listeners: Set }
const cachedYouTubeVideoPaths = new Map(); // ytVid -> local videoPath
const cachedBilibiliVideoPaths = new Map(); // bvid -> local videoPath
const cachedXVideoPaths = new Map(); // statusId -> local videoPath
let activeModalDeepFetchHook = null;
let activeVaultVideoCachedHook = null;
let activeRadarVideoCachedHook = null;
let activeViralViewOps = null;

function extractYouTubeVid(raw) {
  const m = String(raw || "").match(/(?:[?&]v=|youtu\.be\/|\/shorts\/|\/live\/|\/embed\/)([A-Za-z0-9_-]{8,16})/);
  return m ? m[1] : "";
}

function extractBilibiliBvid(raw) {
  const m = String(raw || "").match(/\b(BV[0-9A-Za-z]{8,14})\b/);
  return m ? m[1] : "";
}

function extractXStatusId(raw) {
  const s = String(raw || "").trim();
  const m = s.match(/(?:x|twitter|fxtwitter|vxtwitter|fixupx|fixvx)\.com\/(?:i\/web|[^/\s?#]+)\/status\/(\d+)/i);
  if (m) return m[1];
  const ck = s.match(/^x:(\d+)$/i);
  return ck ? ck[1] : "";
}

// Unified cross-platform video detection so all video posts show 「🎬 视频截帧做同款」 instead of 「做同款图文」 (#585).
function isVideoContentItem(obj) {
  if (!obj) return false;
  const p = String(obj.platform || "").toLowerCase();
  const ct = String(obj.contentType || "").toLowerCase();
  const dur = Number(obj.metrics?.durationSec || 0);
  if (ct === "video") return true;
  if (p === "youtube" || p === "bilibili" || p === "wechat_channels") return true;
  if (Boolean(String(obj.videoPath || "").trim()) || Boolean(String(obj.videoUrl || "").trim())) return true;
  if (dur > 0) return true;
  const src = String(obj.sourceUrl || "").trim();
  if (src && (/\/video\/BV[0-9A-Za-z]{8,14}/i.test(src) || /(?:youtube\.com\/(?:watch|shorts|live)|youtu\.be\/)/i.test(src))) return true;
  if (p === "douyin" && ct !== "gallery" && ct !== "image" && ct !== "article") {
    const imgs = Array.isArray(obj.mediaUrls) ? obj.mediaUrls : (Array.isArray(obj.imagePaths) ? obj.imagePaths : []);
    if (imgs.length <= 1) return true;
  }
  return false;
}

// Whether a video item already has a downloaded/playable video stream ready for frame capture in remix (#585).
function hasDownloadedVideoForRemix(obj) {
  if (!obj) return false;
  const vp = String(obj.videoPath || "").trim();
  if (vp) return true;
  const vu = String(obj.videoUrl || "").trim();
  if (!vu) return false;
  const p = String(obj.platform || "").toLowerCase();
  // YouTube & Bilibili require local cached MP4 (never remote iframe/expiring stream).
  if (p === "youtube" || p === "bilibili") {
    return !/^https?:\/\//i.test(vu) && !vu.startsWith("//");
  }
  return true;
}

async function promptDownloadVideoFirst({ platform, canDownload = false, downloadLabel = "立即下载视频到本地", onDownload = null }) {
  const pName = platformInfo(platform).label;
  const ok = await confirmModal({
    title: "请先把视频下载到本地",
    tone: "warn",
    message: canDownload
      ? `当前${pName}视频还没有下载到本地，无法直接截帧做同款。\n请先点击下方按钮将视频下载到本地，下载完成后即可自由拖动进度条手动截帧。`
      : `当前${pName}视频还没有下载到本地，无法直接截帧做同款。\n请先通过详情页的「缓存本地视频」或「深抓全文/视频」将视频下载到本地后，再点击「🎬 视频截帧做同款」。`,
    confirmText: canDownload ? downloadLabel : "知道了",
    cancelText: canDownload ? "稍后再说" : "关闭",
  });
  if (ok && canDownload && typeof onDownload === "function") {
    onDownload();
  }
}

function loadSavedViralViewState() {
  if (savedViralViewState) return { ...savedViralViewState };
  try {
    const raw = window.sessionStorage.getItem(VIRAL_VIEW_STATE_KEY);
    if (raw) {
      const parsed = JSON.parse(raw);
      if (parsed && typeof parsed === "object") {
        savedViralViewState = parsed;
        return { ...parsed };
      }
    }
  } catch {}
  return {};
}

function persistViralViewState(st, scrollTop = null) {
  const prev = savedViralViewState || {};
  const tabKey = st.tab || "ranks";
  const nextScrollByTab = { ...(prev.scrollByTab || {}), ...(st.scrollByTab || {}) };
  if (typeof scrollTop === "number" && Number.isFinite(scrollTop)) {
    nextScrollByTab[tabKey] = Math.max(0, Math.round(scrollTop));
  }
  const snap = {
    tab: tabKey,
    tabExplicit: Boolean(st.tabExplicit),
    viewMode: normalizeViewMode(st.viewMode),
    radarPlatform: st.radarPlatform || "all",
    radarAccountId: st.radarAccountId || "",
    radarGroup: st.radarGroup || "",
    radarTimeRange: st.radarTimeRange || "",
    radarOnlyToday: Boolean(st.radarOnlyToday),
    radarOnlyUnread: Boolean(st.radarOnlyUnread),
    radarOnlyOutliers: Boolean(st.radarOnlyOutliers),
    radarOnlyRising: Boolean(st.radarOnlyRising),
    radarContentType: st.radarContentType || "",
    radarHasFullText: Boolean(st.radarHasFullText),
    radarUnsaved: Boolean(st.radarUnsaved),
    radarSort: st.radarSort || "",
    radarQ: st.radarQ || "",
    vaultPlatform: st.vaultPlatform || "all",
    vaultSort: st.vaultSort || "latest",
    vaultOnlyRecent: Boolean(st.vaultOnlyRecent),
    vaultFavoriteOnly: Boolean(st.vaultFavoriteOnly),
    vaultFolder: st.vaultFolder || "",
    vaultDigestStatus: st.vaultDigestStatus || "",
    vaultContentType: st.vaultContentType || "",
    vaultHasTranscript: Boolean(st.vaultHasTranscript),
    vaultAnalyzed: Boolean(st.vaultAnalyzed),
    vaultQ: st.vaultQ || "",
    scrollTop: typeof scrollTop === "number" && Number.isFinite(scrollTop) ? Math.max(0, Math.round(scrollTop)) : (prev.scrollTop || 0),
    scrollByTab: nextScrollByTab,
  };
  savedViralViewState = snap;
  try {
    window.sessionStorage.setItem(VIRAL_VIEW_STATE_KEY, JSON.stringify(snap));
  } catch {}
}

export async function renderViral(root, ctx, params = {}) {
  const navParams = (params && typeof params === "object") ? { ...(ctx.params || {}), ...params } : { ...(ctx.params || {}) };
  const expandBriefingParam = Boolean(navParams.expandBriefing || ctx.params?.expandBriefing);
  const initialBriefingRunId = String(navParams.briefingRunId || ctx.params?.briefingRunId || "").trim();
  const initialOpenVaultItemId = String(navParams.openVaultItemId || ctx.params?.openVaultItemId || "").trim();
  if (navParams.expandBriefing) navParams.expandBriefing = false;
  if (ctx.params && ctx.params.expandBriefing) ctx.params.expandBriefing = false;
  if (navParams.briefingRunId) navParams.briefingRunId = "";
  if (ctx.params && ctx.params.briefingRunId) ctx.params.briefingRunId = "";
  if (navParams.openVaultItemId) navParams.openVaultItemId = "";
  if (ctx.params && ctx.params.openVaultItemId) ctx.params.openVaultItemId = "";
  const editorOneShotKeys = [
    "seedPrompt",
    "editorId",
    "autoDecide",
    "mode",
    "autoSources",
    "sources",
    "candidates",
    "replaceQueue",
    "openFilterFold",
  ];
  if (ctx.params && typeof ctx.params === "object") {
    for (let i = 0; i < editorOneShotKeys.length; i++) {
      const k = editorOneShotKeys[i];
      if (k in ctx.params) delete ctx.params[k];
    }
  }
  const prevState = loadSavedViralViewState();
  const explicitTab = navParams.tab;
  const isKnownViralTab = (t) => t === "vault" || t === "ranks" || t === "topic" || t === "radar" || t === "accounts" || t === "archive" || t === "editor";
  const viralSnap = loadViralSnap();
  const cachedOverview = (typeof getCachedApi === "function" ? getCachedApi("/api/viral/radar/overview") : null) || viralSnap.overview || null;
  const overviewHasAccounts = (ov) => {
    if (!ov || typeof ov !== "object") return false;
    if (Array.isArray(ov.accounts) && ov.accounts.length > 0) return true;
    return Number(ov.stats?.accountCount || 0) > 0;
  };
  const hasExplicitTab = isKnownViralTab(explicitTab);
  const hasSavedExplicitTab = isKnownViralTab(prevState.tab) && (
    prevState.tabExplicit === true ||
    (prevState.tabExplicit === undefined && prevState.tab !== "radar")
  );
  const deferInitialBody = !hasExplicitTab && !hasSavedExplicitTab && !cachedOverview;
  let autoTabDecided = !deferInitialBody;
  const initialTab = hasExplicitTab
    ? explicitTab
    : (hasSavedExplicitTab
        ? prevState.tab
        : (cachedOverview ? (overviewHasAccounts(cachedOverview) ? "radar" : "ranks") : "ranks"));
  const initialScrollByTab = (prevState.scrollByTab && typeof prevState.scrollByTab === "object") ? { ...prevState.scrollByTab } : {};
  const initialScrollTop = hasExplicitTab ? 0 : Number(initialScrollByTab[initialTab] ?? prevState.scrollTop ?? 0);

  const state = {
    tab: initialTab, // radar | topic | ranks | vault
    tabExplicit: hasExplicitTab || hasSavedExplicitTab,
    viewMode: normalizeViewMode(prevState.viewMode || loadSavedViewMode()),
    scrollByTab: initialScrollByTab,
    // Radar state
    accounts: [],
    syncActivity: new Map(), // accountId -> { stage, stageLabel, progress, added, finishedAt, dismissed }
    syncStripExpanded: false,
    deepFetchJobs: [],
    dismissedDeepFetchIds: new Set(),
    settings: {
      autoEnabled: true,
      intervalMinutes: 120,
      xhsIntervalMinutes: 360,
      xhsMaxPerHour: 4,
      xhsMaxPerDay: 24,
      quietHoursEnabled: true,
      retentionDays: 30,
      maxPostsPerAccount: 60,
      coverCacheMaxMB: 250,
    },
    stats: { totalPosts: 0, unreadPosts: 0, outlierPosts: 0, accountCount: 0, cacheFiles: 0, cacheBytes: 0, workerOnline: false, xhsGuard: null },
    radarPlatform: prevState.radarPlatform || "all",
    radarAccountId: prevState.radarAccountId || "",
    radarGroup: prevState.radarGroup || "",
    radarOnlyToday: Boolean(prevState.radarOnlyToday || prevState.radarTimeRange === "24h"),
    radarTimeRange: (prevState.radarOnlyToday || prevState.radarTimeRange === "24h") ? "24h" : (prevState.radarTimeRange || ""), // "" | "24h" | "7d" | "30d"
    radarOnlyUnread: Boolean(prevState.radarOnlyUnread),
    radarOnlyOutliers: Boolean(prevState.radarOnlyOutliers),
    radarOnlyRising: Boolean(prevState.radarOnlyRising),
    radarOnlyIgnored: false,
    radarContentType: prevState.radarContentType || "", // "" | "image" | "video" | "article"
    radarHasFullText: Boolean(prevState.radarHasFullText),
    radarUnsaved: Boolean(prevState.radarUnsaved),
    radarSort: prevState.radarSort || "", // "" | "outlier" | "likes" | "views" | "comments"
    radarQ: prevState.radarQ || "",
    radarPosts: [],
    radarTotal: 0,
    radarHasMore: false,
    radarLoading: false,
    radarLoaded: false,
    radarPlatformCounts: {},
    radarGroupCounts: {},
    radarAccountCounts: {},
    radarUnreadTotal: 0,
    radarOutlierTotal: 0,
    radarRisingTotal: 0,
    radarIgnoredTotal: 0,
    radarLoadSeq: 0,
    radarSplitActiveId: "",
    briefingCollapsed: expandBriefingParam
      ? false
      : (() => { try { return localStorage.getItem("handraw:viral:briefingCollapsed") !== "0"; } catch { return true; } })(),
    pendingBriefingRunId: initialBriefingRunId,
    pendingOpenVaultItemId: initialOpenVaultItemId,
    pendingEditorSeedPrompt: "",
    pendingEditorAutoDecide: false,
    // Vault state
    vaultItems: [],
    vaultTotal: 0,
    vaultFilteredTotal: 0,
    vaultHasMore: false,
    vaultLoading: false,
    vaultLoadSeq: 0,
    vaultDigestStats: {},
    vaultTranscriptMatches: {},
    vaultFolders: [],
    vaultFolderCounts: {},
    vaultFolder: prevState.vaultFolder || "",
    vaultDigestStatus: prevState.vaultDigestStatus || "", // "" | "undigested" | "reused" | "evergreen" | "archived"
    vaultContentType: prevState.vaultContentType || "", // "" | "image" | "video" | "article"
    vaultHasTranscript: Boolean(prevState.vaultHasTranscript),
    vaultAnalyzed: Boolean(prevState.vaultAnalyzed),
    vaultResurface: null,
    resurfaceCollapsed: (() => { try { return localStorage.getItem("handraw:viral:resurfaceCollapsed") !== "0"; } catch { return true; } })(),
    accountsIssueCount: 0,
    archiveCount: 0,
    vaultPlatformCounts: {},
    vaultPlatform: prevState.vaultPlatform || "all",
    vaultSort: prevState.vaultSort || "latest", // latest | likes | heat | views | published
    vaultOnlyRecent: Boolean(prevState.vaultOnlyRecent),
    vaultRecentCount: 0,
    vaultFavoriteOnly: Boolean(prevState.vaultFavoriteOnly),
    vaultQ: prevState.vaultQ || "",
    vaultBatchMode: false,
    vaultSelectedIds: new Set(),
    vaultSplitActiveId: "",
    // Shared
    models: null,
    translateModelRef: loadSavedTransModel(),
  };

  const getScrollHost = () => root.closest("main") || document.querySelector("main") || document.scrollingElement;
  const saveCurrentViewState = (withScroll = false) => {
    const sh = withScroll ? getScrollHost() : null;
    if (sh) state.scrollByTab[state.tab] = Math.max(0, Math.round(sh.scrollTop));
    persistViralViewState(state, sh ? sh.scrollTop : null);
  };
  const switchTab = (nextTab) => {
    if (!nextTab || state.tab === nextTab) return;
    const sh = getScrollHost();
    if (sh) state.scrollByTab[state.tab] = Math.max(0, Math.round(sh.scrollTop));
    state.tab = nextTab;
    state.tabExplicit = true;
    saveCurrentViewState(false);
    updateHeader();
    renderBody();
    if (nextTab === "radar" && !state.radarLoaded && !state.radarLoading) {
      void resetAndLoadRadarPosts();
    }
    const targetScroll = Number(state.scrollByTab[nextTab] || 0);
    requestAnimationFrame(() => {
      if (!root.isConnected) return;
      const sh2 = getScrollHost();
      if (sh2) sh2.scrollTop = targetScroll;
    });
  };

  const viewWrap = root;
  const pageHead = el("div", { class: "page-head" });
  const tabBar = el("div", { class: "tabs", role: "tablist", "aria-label": "爆款栏目切换" });
  const headActions = el("div", { class: "page-head-actions row", style: { gap: "8px", flexWrap: "wrap", alignItems: "center" } });
  const subSwitchHost = el("div", { class: "vr-sub-switch-bar" });
  const bodyEl = el("div", { class: "vr-body" });

  // Keep the input and its ancestors mounted across search and live sync
  // responses. Restoring focus after a rebuild would still cancel the IME.
  let radarSearchTimer = null;
  let radarComposing = false;
  function queueRadarSearch() {
    clearTimeout(radarSearchTimer);
    state.radarQ = radarSearch.value;
    radarSearchTimer = setTimeout(() => void resetAndLoadRadarPosts(), 180);
  }
  const radarSearch = el("input", {
    type: "search",
    class: "input pp-search-input",
    placeholder: "搜索标题、摘要或对标博主…",
    value: state.radarQ,
    onCompositionStart: () => {
      radarComposing = true;
      clearTimeout(radarSearchTimer);
    },
    onCompositionEnd: () => {
      radarComposing = false;
      queueRadarSearch();
    },
    onInput: (e) => {
      if (!radarComposing && !e.isComposing && e.keyCode !== 229) queueRadarSearch();
    },
  });
  const radarPlatforms = el("div", { class: "pp-pack-pills", role: "tablist", "aria-label": "按平台筛选对标雷达" });
  const radarActions = el("div", { style: { display: "contents" } });
  const radarFilters = el("div", { class: "pp-toolbar-row2" });
  const radarNav = el("div", { class: "vr-sticky-subnav vr-sticky-subnav-radar" },
    el("div", { class: "pp-toolbar-shell col" },
      el("div", { class: "pp-toolbar-row1" },
        radarPlatforms,
        el("div", { class: "pp-toolbar-right" }, radarActions, radarSearch)
      ),
      radarFilters
    )
  );

  // Persistent Vault toolbar shell + IME-safe search box (HP-004: never rebuild <input> on keystroke)
  let vaultSearchTimer = null;
  let vaultComposing = false;
  function queueVaultSearch() {
    clearTimeout(vaultSearchTimer);
    state.vaultQ = vaultSearch.value;
    vaultSearchTimer = setTimeout(async () => {
      await loadVault(false);
      if (state.tab === "vault") renderBody();
    }, 200);
  }
  const vaultSearch = el("input", {
    type: "search",
    class: "input vr-vault-search",
    placeholder: "搜标题、正文、口播逐字稿金句、热评或作者…",
    value: state.vaultQ,
    onCompositionStart: () => {
      vaultComposing = true;
      clearTimeout(vaultSearchTimer);
    },
    onCompositionEnd: () => {
      vaultComposing = false;
      queueVaultSearch();
    },
    onInput: (e) => {
      if (!vaultComposing && !e.isComposing && e.keyCode !== 229) queueVaultSearch();
    },
  });
  const vaultFiltersHost = el("div", { class: "vr-vault-filters", role: "tablist", "aria-label": "按平台筛选我的爆款库" });
  const vaultBatchBtnHost = el("div", { style: { display: "contents" } });
  const vaultToolbar = el("div", { class: "vr-vault-toolbar" },
    vaultFiltersHost,
    el("div", { class: "vr-vault-tools" }, vaultSearch, vaultBatchBtnHost)
  );
  const vaultSmartBarHost = el("div", { class: "vr-vault-smart-bar" });
  const vaultFolderBarHost = el("div", { class: "vr-folder-bar" });
  const vaultBatchBarHost = el("div", { class: "vr-vault-batch-bar", hidden: true });
  const vaultNav = el("div", { class: "vr-sticky-subnav vr-sticky-subnav-vault" },
    vaultToolbar,
    vaultSmartBarHost,
    vaultFolderBarHost,
    vaultBatchBarHost
  );

  let hotRanksCtrl = null;
  let topicSearchCtrl = null;
  let archiveCtrl = null;

  const sizeSwitcher = createCardSizeSwitcher({
    storageKey: "handraw_viral_card_size",
    defaultSize: "2x",
    host: bodyEl,
    onChange: (nextSize) => {
      hotRanksCtrl?.setCardSize?.(nextSize);
      topicSearchCtrl?.setCardSize?.(nextSize);
      archiveCtrl?.setCardSize?.(nextSize);
    },
  });

  // Shared View Mode Switcher: 瀑布流 (grid) / 列表 (list) / 分栏 (split)
  const VIEW_MODE_DEFS = [
    { id: "grid", label: "瀑布流", title: "瀑布流卡片视图" },
    { id: "list", label: "列表", title: "高密度紧凑列表，一屏快速横评 15-20 条" },
    { id: "split", label: "分栏", title: "左右分栏速读，支持 J/K 键盘快筛" },
  ];
  const viewModeBtns = [];
  function applyViewMode(nextMode) {
    const target = normalizeViewMode(nextMode);
    if (state.viewMode === target) return;
    state.viewMode = target;
    saveViewMode(target);
    saveCurrentViewState(false);
    viewModeBtns.forEach((b) => b.setAttribute("aria-pressed", String(b.dataset.mode === target)));
    hotRanksCtrl?.setViewMode?.(target);
    topicSearchCtrl?.setViewMode?.(target);
    archiveCtrl?.setViewMode?.(target);
    if (state.tab === "radar" || state.tab === "vault") {
      renderBody();
    }
  }
  for (const def of VIEW_MODE_DEFS) {
    viewModeBtns.push(el("button", {
      type: "button",
      class: "vr-view-mode-btn",
      dataset: { mode: def.id },
      "aria-pressed": String(state.viewMode === def.id),
      title: def.title,
      onClick: () => applyViewMode(def.id),
    }, def.label));
  }
  const viewModeSwitcher = el("div", {
    class: "vr-view-switcher",
    role: "toolbar",
    "aria-label": "浏览视图模式切换",
  }, ...viewModeBtns);

  pageHead.append(
    el("div", { class: "row", style: { gap: "14px", alignItems: "center", flexWrap: "wrap" } },
      el("h2", null, "爆款"),
      tabBar
    ),
    headActions
  );
  // .page-head MUST be a direct child of .view-pane for app.js sticky header tracking.
  root.append(pageHead, subSwitchHost, bodyEl);

  // Offscreen image eviction & infinite-scroll sentinel observers (mirrors prompt-packs.js).
  let imgRecycleObserver = null;
  let sentinelObserver = null;
  let currentMasonryGrid = null;
  let currentSentinelEl = null;

  let currentSplitCleanup = null;

  let currentBriefingCtrl = null;
  function disconnectObservers() {
    if (currentBriefingCtrl) {
      try { currentBriefingCtrl.destroy(); } catch {}
      currentBriefingCtrl = null;
    }
    if (typeof currentSplitCleanup === "function") {
      try { currentSplitCleanup(); } catch {}
      currentSplitCleanup = null;
    }
    if (imgRecycleObserver) {
      imgRecycleObserver.disconnect();
      imgRecycleObserver = null;
    }
    if (sentinelObserver) {
      sentinelObserver.disconnect();
      sentinelObserver = null;
    }
    currentSentinelEl = null;
  }

  function ensureImgRecycleObserver() {
    if (imgRecycleObserver || typeof IntersectionObserver === "undefined") return imgRecycleObserver;
    const scrollRoot = document.getElementById("main") || null;
    imgRecycleObserver = new IntersectionObserver((entries) => {
      if (!viewWrap.isConnected) {
        disconnectObservers();
        return;
      }
      for (const entry of entries) {
        const img = entry.target;
        const url = img.dataset.src || "";
        if (!url) continue;
        if (entry.isIntersecting) {
          if (img.getAttribute("src") !== url) {
            img.src = url;
          }
        } else if (img.dataset.sized === "1" && img.getAttribute("src")) {
          // Release far-offscreen decoded bitmap to keep WebView2 RAM flat.
          img.removeAttribute("src");
        }
      }
    }, { root: scrollRoot, rootMargin: "1400px 0px 1400px 0px" });
    return imgRecycleObserver;
  }

  function observeWaterfallSentinel(sentinelEl) {
    if (sentinelObserver) {
      sentinelObserver.disconnect();
      sentinelObserver = null;
    }
    currentSentinelEl = sentinelEl;
    if (!sentinelEl || typeof IntersectionObserver === "undefined") return;
    const scrollRoot = document.getElementById("main") || null;
    sentinelObserver = new IntersectionObserver((entries) => {
      if (!viewWrap.isConnected) {
        disconnectObservers();
        return;
      }
      if (entries.some((e) => e.isIntersecting)) {
        if (state.tab === "radar" && state.radarHasMore && !state.radarLoading) {
          void loadRadarPosts(true);
        } else if (state.tab === "vault" && state.vaultHasMore && !state.vaultLoading) {
          void loadVault(true);
        }
      }
    }, { root: scrollRoot, rootMargin: "900px 0px 900px 0px" });
    sentinelObserver.observe(sentinelEl);
  }

  async function ensureModels() {
    if (state.models) return state.models;
    try {
      state.models = await api("GET", "/api/models");
    } catch {
      state.models = {};
    }
    return state.models;
  }

  let liveRefreshTimer = null;
  const cloudCardCallbacks = {
    onSavedToVault: async () => {
      await loadVault();
      updateHeader();
    },
    onTrackedAccount: async () => {
      await loadRadarOverview();
      updateHeader();
    },
    openWallet: (url) => openWallet(url || "https://handraw-style.com/?view=wallet"),
    onOpenRankItem: async (item, context = null) => {
      if (!item) return;
      const source = context?.source || (state.tab === "topic" ? "topic" : (state.tab === "archive" ? "archive" : "ranks"));
      const rawItems = Array.isArray(context?.items) && context.items.length ? context.items : [item];
      const normalizedItems = rawItems.map((x) => normalizeCloudItemToModalPost(x, source)).filter(Boolean);
      let idx = typeof context?.index === "number" ? context.index : rawItems.indexOf(item);
      if (idx < 0 || idx >= normalizedItems.length) idx = 0;
      const targetPost = normalizedItems[idx] || normalizeCloudItemToModalPost(item, source);
      if (targetPost) {
        void openRadarPostModal(targetPost, null, {
          items: normalizedItems,
          index: idx,
          source,
          onItemSaved: context?.onItemSaved,
        });
      } else {
        const ext = resolveExternalPostLink(item);
        if (ext?.url) openURL(ext.url);
      }
    },
    onSearchTopic: (item) => {
      const kw = String(item?.title || item?.authorName || "").trim();
      if (!kw) return toast("当前条目暂无可用于检索的标题或关键词");
      topicSearchCtrl.openWithKeyword(null, kw, { preferredPlatform: item?.platform });
      switchTab("topic");
    },
    onSendToTopicEditor: (items) => {
      const added = topicEditorCtrl.enqueueFilterCandidates(items);
      switchTab("editor");
      toast(added > 0 ? `已送入 ${added} 条候选素材给「选题决策」，点击「✨ 让主编拍板」即可筛出今日主推` : "已切换到「选题决策」");
    },
    onFeedTopicSample: (prefill) => {
      void topicEditorCtrl.openFeedSampleModal(prefill);
    },
  };
  const topicEditorCtrl = createTopicEditorController({
    ctx,
    ensureModels,
    onQueueChanged: () => updateHeader(),
    onOpenDistill: (editorId, step) => {
      if (ctx?.go) ctx.go("distill", { role: "editor", id: editorId || "", step: step || "debug" });
    },
  });
  const accountsCtrl = createViralAccountsController({
    onOpenAddModal: () => openAddAccountsModal({ initialMode: "links", initialPlatform: "wechat_article" }),
    onInspectAccountPosts: (accountId) => {
      state.radarAccountId = accountId;
      state.tab = "radar";
      state.tabExplicit = true;
      updateHeader();
      void resetAndLoadRadarPosts();
    },
    onTriggerSync: (accountId, platform) => void triggerRadarSync(accountId, platform),
    onDataChanged: async () => {
      await loadRadarOverview();
      updateHeader();
    },
    onCountChange: (issueCnt) => {
      state.accountsIssueCount = Number(issueCnt || 0);
      if (root.isConnected) updateHeader();
    },
  });
  hotRanksCtrl = createHotRanksController({
    ...cloudCardCallbacks,
    initialCardSize: sizeSwitcher.getSize(),
    initialViewMode: state.viewMode,
    showViewModeSwitcher: false,
    onViewModeChange: (m) => applyViewMode(m),
    onOpenArchive: (ent) => {
      switchTab("archive");
      if (ent?.cacheKey) {
        setTimeout(() => void archiveCtrl.openSnapshot(bodyEl, { cacheKey: ent.cacheKey, requestId: ent.latestRequestId || "" }), 80);
      }
    },
  });
  topicSearchCtrl = createTopicSearchController({
    ...cloudCardCallbacks,
    initialCardSize: sizeSwitcher.getSize(),
    initialViewMode: state.viewMode,
    showViewModeSwitcher: false,
    onViewModeChange: (m) => applyViewMode(m),
    getSuggestedKeywords: () => {
      const kws = [];
      const seen = new Set();
      const push = (w) => {
        const s = String(w || "").trim();
        if (!s || s.length < 2 || s.length > 14 || seen.has(s.toLowerCase())) return;
        seen.add(s.toLowerCase());
        kws.push(s);
      };
      for (const f of state.vaultFolders || []) push(f);
      for (const g of Object.keys(state.radarGroupCounts || {})) push(g);
      for (const it of (state.vaultItems || []).slice(0, 20)) {
        for (const t of (it.tags || []).slice(0, 2)) push(t);
      }
      return kws.slice(0, 6);
    },
  });
  archiveCtrl = createCloudArchiveController({
    ...cloudCardCallbacks,
    initialCardSize: sizeSwitcher.getSize(),
    initialViewMode: state.viewMode,
    showViewModeSwitcher: false,
    onViewModeChange: (m) => applyViewMode(m),
    onCountChange: (n) => {
      const nextN = Math.max(0, Number(n || 0));
      if (state.archiveCount !== nextN) {
        state.archiveCount = nextN;
        if (root.isConnected) updateHeader();
      }
    },
  });
  const openBillingWithArchive = (opts = {}) => openCloudBillingHistoryModal({
    ...opts,
    onOpenRankItem: cloudCardCallbacks.onOpenRankItem,
    onSavedToVault: cloudCardCallbacks.onSavedToVault,
    onSendToTopicEditor: cloudCardCallbacks.onSendToTopicEditor,
    onOpenInArchive: ({ cacheKey, requestId }) => {
      switchTab("archive");
      archiveCtrl.openSnapshot(bodyEl, { cacheKey, requestId });
    },
  });
  const statusCapsule = createViralStatusCapsule({
    openWallet: cloudCardCallbacks.openWallet,
    openBillingHistory: openBillingWithArchive,
    onAutoUnlockChange: () => {
      if (state.tab === "ranks") hotRanksCtrl.onBalanceRefresh({ force: false });
    },
  });
  // Fetch accurate archive count on initial mount via lightweight summary endpoint (#930)
  async function loadInitialArchiveCount() {
    try {
      const res = await api("GET", "/api/viral/cloud/archive/summary");
      const cnt = Number(res?.totalArchives || 0);
      if (cnt > 0 && state.archiveCount !== cnt) {
        state.archiveCount = cnt;
        if (root.isConnected) updateHeader();
      }
    } catch {
      void archiveCtrl.preloadCount?.();
    }
  }
  void loadInitialArchiveCount();

  // #607: Refresh hot-rank & topic-search quotes when balance updates or when
  // returning to the desktop window after recharging on the website.
  let lastViralFocusQuoteAt = 0;
  const onViralBalanceUpdated = () => {
    if (!root.isConnected) {
      window.removeEventListener(BALANCE_UPDATED_EVENT, onViralBalanceUpdated);
      window.removeEventListener("focus", onViralWindowFocus);
      statusCapsule.destroy();
      return;
    }
    void refreshViralCloudStatus({ force: true });
    hotRanksCtrl.onBalanceRefresh({ force: true });
    topicSearchCtrl.onBalanceRefresh({ force: true });
    archiveCtrl.onBalanceRefresh();
  };
  const onViralWindowFocus = () => {
    if (!root.isConnected) {
      window.removeEventListener(BALANCE_UPDATED_EVENT, onViralBalanceUpdated);
      window.removeEventListener("focus", onViralWindowFocus);
      statusCapsule.destroy();
      return;
    }
    const now = Date.now();
    if (now - lastViralFocusQuoteAt < 1500) return;
    lastViralFocusQuoteAt = now;
    void refreshViralCloudStatus({ force: false });
    hotRanksCtrl.onBalanceRefresh({ force: false });
    topicSearchCtrl.onBalanceRefresh({ force: false });
    archiveCtrl.onBalanceRefresh();
  };
  window.addEventListener(BALANCE_UPDATED_EVENT, onViralBalanceUpdated);
  window.addEventListener("focus", onViralWindowFocus);
  let syncStripRetireTimer = null;
  let activeDrawerRefresh = null;
  let activeAddTrackerRefresh = null;
  const deepFetchWaiters = new Set();
  let radarSyncStripHost = null;
  let refreshRadarAccountControl = null;
  let deepFetchStripHost = null;
  const unsubEvents = onEvent((msg) => {
    if (!root.isConnected) return;
    const kind = msg?.type;
    const ev = msg?.data || {};
    if (kind === "viral_radar") {
      const action = String(ev?.action || "");
      if (action === "post_deleted" && ev?.postId) {
        const pid = String(ev.postId);
        state.radarPosts = state.radarPosts.filter((p) => p.id !== pid);
        const oldCard = bodyEl?.querySelector?.(`[data-radar-post-id="${CSS.escape(pid)}"]`);
        if (oldCard) {
          oldCard.remove();
          currentMasonryGrid?.relayout?.();
        }
        return;
      }
      if (action === "post_updated" && ev?.post?.id) {
        const up = ev.post;
        const idx = state.radarPosts.findIndex((p) => p.id === up.id);
        if (idx >= 0) {
          Object.assign(state.radarPosts[idx], up);
          const oldCard = bodyEl?.querySelector?.(`[data-radar-post-id="${CSS.escape(up.id)}"]`);
          if (oldCard && oldCard.parentElement) {
            const freshCard = renderRadarCard(state.radarPosts[idx]);
            oldCard.replaceWith(freshCard);
            currentMasonryGrid?.relayout?.();
          }
        }
        return;
      }
      if (action === "sync_canceled") {
        const ids = Array.isArray(ev?.accountIds) ? ev.accountIds.map(String) : (ev?.accountId ? [String(ev.accountId)] : []);
        for (const cid of ids) {
          state.syncActivity.set(cid, { stage: "idle", stageLabel: "", progress: 0, added: 0, finishedAt: 0, dismissed: true });
          const cacc = state.accounts.find((a) => a.id === cid);
          if (cacc && (cacc.status === "queued" || cacc.status === "syncing")) {
            cacc.status = cacc.lastCheckedAt ? "ok" : "idle";
            cacc.stage = "";
            cacc.stageLabel = "";
            cacc.progress = 0;
          }
        }
        renderRadarSyncStrip();
        activeAddTrackerRefresh?.();
        activeDrawerRefresh?.();
        return;
      }
      const aid = String(ev?.accountId || "");
      if (aid) {
        const acc = state.accounts.find((a) => a.id === aid);
        const now = Date.now();
        const prev = state.syncActivity.get(aid) || {};
        if (action === "sync_stage") {
          const next = {
            stage: ev.stage || prev.stage || "connecting",
            stageLabel: ev.stageLabel || prev.stageLabel || "",
            progress: Number(ev.progress || prev.progress || 40),
            added: Number(ev.added ?? prev.added ?? 0),
            finishedAt: (ev.stage === "done" || ev.stage === "error") ? now : 0,
            dismissed: false,
          };
          state.syncActivity.set(aid, next);
          if (acc) {
            acc.stage = next.stage;
            acc.stageLabel = next.stageLabel;
            acc.progress = next.progress;
            if (next.stage === "connecting" || next.stage === "ingesting") acc.status = "syncing";
            else if (next.stage === "queued") acc.status = "queued";
            else if (next.stage === "done") acc.status = "ok";
            else if (next.stage === "error") acc.status = "error";
          }
          renderRadarSyncStrip();
          activeAddTrackerRefresh?.();
          activeDrawerRefresh?.();
          return;
        }
        if (action === "syncing") {
          const prevSt = state.syncActivity.get(aid);
          if (!prevSt || prevSt.stage === "queued" || prevSt.stage === "done") {
            state.syncActivity.set(aid, {
              stage: "connecting",
              stageLabel: acc?.engine === "extension" ? "Chrome 捕手已接单，正在抓取主页…" : "正在直连抓取主页与最新作品…",
              progress: 45,
              added: 0,
              finishedAt: 0,
              dismissed: false,
            });
          }
          if (acc) acc.status = "syncing";
          renderRadarSyncStrip();
          activeAddTrackerRefresh?.();
          activeDrawerRefresh?.();
          return;
        }
        if (action === "synced") {
          const addedCnt = Number(ev.added || 0);
          state.syncActivity.set(aid, {
            stage: "done",
            stageLabel: addedCnt > 0 ? `✓ 完成 · 新增 ${addedCnt} 条` : "✓ 已完成 · 暂无新增",
            progress: 100,
            added: addedCnt,
            finishedAt: now,
            dismissed: false,
          });
          if (acc) {
            acc.status = "ok";
            acc.stage = "done";
            acc.progress = 100;
            acc.lastAdded = addedCnt;
          }
          renderRadarSyncStrip();
          activeAddTrackerRefresh?.();
          activeDrawerRefresh?.();
          if (addedCnt === 0) {
            // Silently refresh overview counts without disturbing the masonry grid.
            void loadRadarOverview().then(() => {
              renderRadarSyncStrip();
              activeAddTrackerRefresh?.();
              activeDrawerRefresh?.();
            });
            return;
          }
        }
        if (action === "sync_error") {
          state.syncActivity.set(aid, {
            stage: "error",
            stageLabel: ev.error || acc?.lastError || "抓取失败",
            progress: 100,
            added: 0,
            finishedAt: now,
            dismissed: false,
          });
          if (acc) {
            acc.status = ev.status || "error";
            acc.stage = "error";
            if (ev.error) acc.lastError = ev.error;
          }
          renderRadarSyncStrip();
          activeAddTrackerRefresh?.();
          activeDrawerRefresh?.();
        }
      }
      clearTimeout(liveRefreshTimer);
      liveRefreshTimer = setTimeout(async () => {
        await loadRadarOverview();
        activeDrawerRefresh?.();
        activeAddTrackerRefresh?.();
        renderRadarSyncStrip();
        if (state.tab === "radar") {
          await resetAndLoadRadarPosts();
        } else {
          updateHeader();
        }
      }, 280);
      return;
    }
    if (kind === "viral_deepfetch") {
      const job = ev?.job;
      if (job && job.id) {
        const idx = state.deepFetchJobs.findIndex((j) => j.id === job.id);
        if (idx >= 0) state.deepFetchJobs[idx] = job;
        else state.deepFetchJobs.unshift(job);
        if (job.status === "canceled" || ev?.action === "canceled") {
          state.dismissedDeepFetchIds.add(job.id);
        } else {
          state.dismissedDeepFetchIds.delete(job.id);
        }
      }
      const updatedPost = ev?.post;
      if (updatedPost && updatedPost.id) {
        const pIdx = state.radarPosts.findIndex((p) => p.id === updatedPost.id);
        if (pIdx >= 0) {
          Object.assign(state.radarPosts[pIdx], updatedPost);
        }
      }
      renderDeepFetchStrip();
      syncDeepFetchButtons();
      const refreshLiveRadarCardAndModal = async () => {
        if (ev?.action === "done") {
          await loadVault().catch(() => {});
          if (updatedPost?.id && bodyEl?.isConnected && state.tab === "radar") {
            const pIdx = state.radarPosts.findIndex((p) => p.id === updatedPost.id);
            const oldCard = bodyEl.querySelector(`[data-radar-post-id="${CSS.escape(updatedPost.id)}"]`);
            if (pIdx >= 0 && oldCard) {
              const freshCard = renderRadarCard(state.radarPosts[pIdx]);
              oldCard.replaceWith(freshCard);
              currentMasonryGrid?.relayout?.();
            }
          }
        }
        activeModalDeepFetchHook?.(ev);
      };
      void refreshLiveRadarCardAndModal();
      for (const fn of [...deepFetchWaiters]) {
        try { fn(ev); } catch {}
      }
      if (ev?.action === "done" && updatedPost) {
        const ytVid = updatedPost.platform === "youtube" ? extractYouTubeVid(updatedPost.sourceUrl) : "";
        const knownCachedPath = ytVid ? (cachedYouTubeVideoPaths.get(ytVid) || "") : "";
        if (knownCachedPath && !updatedPost.videoUrl) {
          updatedPost.videoUrl = knownCachedPath;
        }
        if (updatedPost.platform === "youtube" && !updatedPost.videoUrl && updatedPost.sourceUrl) {
          toast("✓ 已抓回简介、字幕与热评，正在继续缓存本地 MP4 视频…");
          void autoCacheYouTubeVideoAfterFetch({
            sourceUrl: updatedPost.sourceUrl,
            itemId: updatedPost.savedViralId && updatedPost.savedViralId !== "saved" ? updatedPost.savedViralId : "",
            postId: updatedPost.id,
            title: updatedPost.title || "",
            jobId: job?.id || "",
          });
        } else {
          toast(`✓ 单条全量深抓完成：${job?.message || updatedPost.title}`);
        }
      } else if (ev?.action === "error" && job?.error) {
        toast(`单条深抓未完成：${job.error}`);
      }
      return;
    }
    if (kind === "viral") {
      if (ev?.action === "video_cached" && ev?.videoPath) {
        const matchedItems = (state.vaultItems || []).filter((x) => ev?.id && x.id === ev.id);
        let evYtVid = extractYouTubeVid(ev?.sourceUrl || "");
        let evBvid = String(ev?.bvid || "").trim() || extractBilibiliBvid(ev?.sourceUrl || "");
        let evXid = String(ev?.statusId || "").trim() || extractXStatusId(ev?.sourceUrl || "");
        for (const x of matchedItems) {
          x.videoPath = ev.videoPath;
          if (!evYtVid && x.platform === "youtube") evYtVid = extractYouTubeVid(x.sourceUrl);
          if (!evBvid && x.platform === "bilibili") evBvid = extractBilibiliBvid(x.sourceUrl || x.canonicalKey);
          if (!evXid && x.platform === "x_article") evXid = extractXStatusId(x.sourceUrl || x.canonicalKey);
        }
        for (const rp of state.radarPosts) {
          const rpVid = rp.platform === "youtube" ? extractYouTubeVid(rp.sourceUrl) : "";
          const rpBvid = rp.platform === "bilibili" ? extractBilibiliBvid(rp.sourceUrl || rp.canonicalKey) : "";
          const rpXid = rp.platform === "x_article" ? extractXStatusId(rp.sourceUrl || rp.canonicalKey) : "";
          if ((ev?.postId && rp.id === ev.postId)
              || (ev?.id && rp.savedViralId === ev.id)
              || (evYtVid && rpVid === evYtVid)
              || (evBvid && rpBvid === evBvid)
              || (evXid && rpXid === evXid)) {
            rp.videoUrl = ev.videoPath;
            if (!evYtVid && rpVid) evYtVid = rpVid;
            if (!evBvid && rpBvid) evBvid = rpBvid;
            if (!evXid && rpXid) evXid = rpXid;
          }
        }
        if (evYtVid) {
          cachedYouTubeVideoPaths.set(evYtVid, ev.videoPath);
          ev.ytVid = evYtVid;
        }
        if (evBvid) {
          cachedBilibiliVideoPaths.set(evBvid, ev.videoPath);
          ev.bvid = evBvid;
        }
        if (evXid) {
          cachedXVideoPaths.set(evXid, ev.videoPath);
          ev.statusId = evXid;
        }
        activeVaultVideoCachedHook?.(ev);
        activeRadarVideoCachedHook?.(ev);
      }
      void loadVault().then(() => {
        updateHeader();
        if (state.tab === "vault") renderBody();
      });
      return;
    }
    if (kind === "sse_reconnected") {
      void loadRadarOverview().then(() => {
        renderDeepFetchStrip();
        syncDeepFetchButtons();
        activeDrawerRefresh?.();
      });
    }
  });
  const scrollHostEl = getScrollHost();
  const onMainScroll = () => {
    if (!root.isConnected || root.classList.contains("is-staging")) return;
    const sh = getScrollHost();
    if (sh) persistViralViewState(state, sh.scrollTop);
  };
  scrollHostEl?.addEventListener("scroll", onMainScroll, { passive: true });

  const handleUnmount = () => {
    saveCurrentViewState(true);
    scrollHostEl?.removeEventListener("scroll", onMainScroll);
    clearTimeout(liveRefreshTimer);
    clearTimeout(radarSearchTimer);
    clearTimeout(vaultSearchTimer);
    clearTimeout(syncStripRetireTimer);
    activeModalDeepFetchHook = null;
    activeVaultVideoCachedHook = null;
    activeRadarVideoCachedHook = null;
    if (activeViralViewOps?.pane === root) activeViralViewOps = null;
    deepFetchWaiters.clear();
    activeAddTrackerRefresh = null;
    document.querySelector(".vr-drawer-backdrop")?.remove();
    archiveCtrl?.destroy?.();
    disconnectObservers();
    unsubEvents?.();
  };
  activeViralViewOps = {
    pane: root,
    getState: () => state,
    loadVault: () => loadVault(),
    renderBody: () => renderBody(),
    loadRadarOverview: () => loadRadarOverview(),
    updateHeader: () => updateHeader(),
  };
  ctx.setViewLifecycle?.(root, { onUnmount: handleUnmount });
  ctx.onCleanup?.(handleUnmount);

  async function loadRadarOverview() {
    const res = await api("GET", "/api/viral/radar/overview").catch(() => null);
    if (!res || !viewWrap.isConnected) return false;
    state.accounts = res.accounts || [];
    if (Array.isArray(res.deepFetchJobs)) state.deepFetchJobs = res.deepFetchJobs;
    if (res.settings) state.settings = res.settings;
    if (res.stats) state.stats = res.stats;
    if (state.radarAccountId && !state.accounts.some((a) => a.id === state.radarAccountId)) {
      state.radarAccountId = "";
    }
    saveViralSnap({
      overview: {
        accounts: Array.isArray(res.accounts) ? res.accounts.slice(0, 80) : [],
        settings: res.settings || null,
        stats: res.stats || null,
      },
    });
    if (!autoTabDecided && !state.tabExplicit) {
      state.tab = overviewHasAccounts({ accounts: state.accounts, stats: state.stats }) ? "radar" : "ranks";
      autoTabDecided = true;
    }
    updateHeader();
    renderRadarSyncStrip();
    renderDeepFetchStrip();
    refreshRadarAccountControl?.();
    return true;
  }

  function renderRadarSyncStrip() {
    clearTimeout(syncStripRetireTimer);
    if (!radarSyncStripHost || !radarSyncStripHost.isConnected) return;
    clear(radarSyncStripHost);
    const nowMs = Date.now();
    const visible = [];
    for (const acc of state.accounts) {
      const act = state.syncActivity.get(acc.id);
      if (act?.dismissed) continue;
      const isActiveStatus = acc.status === "queued" || acc.status === "syncing";
      const info = resolveAccountSyncStage(acc, act, state.stats.workerOnline);
      if (isActiveStatus || info.isLive) {
        visible.push({ acc, info });
        continue;
      }
      if (act?.finishedAt && nowMs - act.finishedAt < 18000) {
        visible.push({ acc, info });
      }
    }
    if (!visible.length) {
      radarSyncStripHost.style.display = "none";
      return;
    }
    radarSyncStripHost.style.display = "";

    const liveItems = visible.filter((v) => v.info.isLive);
    const errItems = visible.filter((v) => !v.info.isLive && v.info.isError);
    const doneItems = visible.filter((v) => !v.info.isLive && !v.info.isError);
    const allFinished = liveItems.length === 0;
    const avgPct = Math.round(visible.reduce((sum, v) => sum + v.info.pct, 0) / visible.length);
    const totalAdded = visible.reduce((sum, v) => sum + (v.info.added || 0), 0);
    const extQueuedWithoutWorker = liveItems.some((v) => v.acc.engine === "extension" && v.info.stage === "queued" && !state.stats.workerOnline);

    let headline = "";
    if (!allFinished) {
      const lead = liveItems[0];
      headline = liveItems.length === 1
        ? `${lead.acc.name || "对标号"} · ${lead.info.label}`
        : `正在抓取 ${liveItems.length} 个对标号（已完成 ${doneItems.length}/${visible.length}）· ${lead.info.label}`;
    } else if (errItems.length && !doneItems.length) {
      headline = `${errItems.length} 个对标号巡检未完成，点击可查看原因或重试`;
    } else {
      headline = totalAdded > 0
        ? `对标号抓取完成 · 共新增 ${totalAdded} 条动态`
        : "对标号巡检完成 · 暂未发现更早之后的新作品";
    }

    const pills = el("div", { class: "vr-sync-pills" },
      ...visible.slice(0, 6).map(({ acc, info }) => {
        const pInfo = platformInfo(acc.platform);
        const stateCls = info.isLive ? (info.stage === "queued" ? "is-queued" : "is-live") : (info.isError ? "is-err" : "is-done");
        const suffix = info.isLive
          ? (info.stage === "queued" ? "入队" : info.stage === "ingesting" ? "入库" : "抓取中")
          : (info.isError ? "需处理" : (info.added > 0 ? `+${info.added}` : "已最新"));
        return el("button", {
          type: "button",
          class: `vr-sync-pill ${stateCls}`,
          title: `${acc.name || acc.profileUrl}\n${info.label}`,
          onClick: () => {
            if (info.isError) {
              openCreatorsDrawer("problem");
            } else {
              state.radarAccountId = acc.id;
              void resetAndLoadRadarPosts();
            }
          },
        },
          el("span", { class: `vr-plat-badge is-${pInfo.tone}`, style: { position: "static" } }, pInfo.short),
          el("span", { class: "vr-sync-pill-name" }, (acc.name || acc.platformUserID || "解析中").slice(0, 12)),
          el("span", { class: "vr-sync-pill-state" }, suffix)
        );
      }),
      visible.length > 6 ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, `等 ${visible.length} 个`) : null
    );

    let activeClipperAttention = false;
    const setClipperAttention = (flag) => {
      activeClipperAttention = Boolean(flag);
      const btn = headActions.querySelector(".vr-clipper-head-btn");
      if (btn) btn.classList.toggle("is-attention", activeClipperAttention);
    };
    setClipperAttention(Boolean(extQueuedWithoutWorker));

    const onDismissAll = async () => {
      const cancelIds = liveItems.map(({ acc }) => acc.id).filter(Boolean);
      for (const { acc } of visible) {
        const prev = state.syncActivity.get(acc.id) || {};
        state.syncActivity.set(acc.id, { ...prev, stage: "idle", progress: 0, dismissed: true });
        if (acc.status === "queued" || acc.status === "syncing") {
          acc.status = acc.lastCheckedAt ? "ok" : "idle";
          acc.stage = "";
          acc.stageLabel = "";
          acc.progress = 0;
        }
      }
      renderRadarSyncStrip();
      activeDrawerRefresh?.();
      if (cancelIds.length) {
        try {
          await api("POST", "/api/viral/radar/sync/cancel", { accountIds: cancelIds });
          pulseAnchor(null, "muted");
        } catch (err) {
          toast(err?.message || "取消排队失败", "error");
        }
      }
    };

    const slimSummary = !allFinished
      ? `抓取中 ${doneItems.length}/${visible.length}${extQueuedWithoutWorker ? " · 等待 Chrome 捕手接单" : ` · ${liveItems[0]?.acc?.name || ""}`}`
      : (errItems.length && !doneItems.length
          ? `${errItems.length} 个对标号巡检需处理`
          : (totalAdded > 0 ? `巡检完成 · 新增 ${totalAdded} 条` : "巡检完成 · 已是最新"));

    if (!state.syncStripExpanded) {
      radarSyncStripHost.append(
        el("div", { class: "vr-sync-slim" + (allFinished ? (errItems.length ? " is-warn" : " is-done") : "") },
          el("div", { class: "vr-sync-slim-left" },
            makeRadarWaveEl(allFinished ? (errItems.length ? "warn" : "done") : "live"),
            el("span", { class: "vr-sync-slim-text", title: headline }, slimSummary),
            !allFinished ? el("span", { class: "vr-deep-pct" }, `${avgPct}%`) : null
          ),
          el("div", { class: "vr-sync-slim-acts" },
            extQueuedWithoutWorker
              ? el("button", {
                  type: "button",
                  class: "btn btn-xs btn-primary",
                  onClick: () => openClipperSetupModal({}),
                }, "安装插件")
              : null,
            el("button", {
              type: "button",
              class: "btn-link vr-sync-slim-toggle",
              onClick: () => {
                state.syncStripExpanded = true;
                renderRadarSyncStrip();
              },
            }, "展开 ▾"),
            el("button", {
              type: "button",
              class: "vr-deep-dismiss",
              title: allFinished ? "收起" : "取消排队并收起",
              "aria-label": allFinished ? "收起" : "取消排队并收起",
              onClick: onDismissAll,
            }, "×")
          )
        )
      );
    } else {
      radarSyncStripHost.append(
        el("div", { class: "vr-sync-card" + (allFinished ? (errItems.length ? " is-warn" : " is-done") : "") },
          el("div", { class: "vr-sync-top" },
            el("div", { class: "vr-sync-head-left" },
              makeRadarWaveEl(allFinished ? (errItems.length ? "warn" : "done") : "live"),
              el("div", { class: "col", style: { gap: "2px", minWidth: 0 } },
                el("div", { class: "vr-sync-headline" }, headline),
                extQueuedWithoutWorker
                  ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, "小红书 / 抖音 / X 需通过 Chrome 浏览器插件采集，当前未检测到插件上线")
                  : null
              )
            ),
            el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexShrink: 0 } },
              !allFinished ? el("span", { class: "vr-deep-pct" }, `${avgPct}%`) : null,
              el("button", {
                type: "button",
                class: "btn-link vr-sync-slim-toggle",
                onClick: () => {
                  state.syncStripExpanded = false;
                  renderRadarSyncStrip();
                },
              }, "收起 ▴"),
              el("button", {
                type: "button",
                class: "vr-deep-dismiss",
                title: allFinished ? "收起" : "取消排队并收起",
                "aria-label": allFinished ? "收起" : "取消排队并收起",
                onClick: onDismissAll,
              }, "×")
            )
          ),
          extQueuedWithoutWorker
            ? el("div", { class: "vr-clipper-guide-bar" },
                el("span", { class: "vr-clipper-guide-text" },
                  "☝ 还没装插件或未连接？点击右侧按钮按 2 步引导安装/刷新，并在 Chrome 登录对应平台后自动接单。"
                ),
                el("button", {
                  type: "button",
                  class: "btn btn-sm btn-primary vr-clipper-guide-cta",
                  onClick: () => openClipperSetupModal({}),
                }, "🧩 安装 / 配置 Chrome 灵感捕手 →")
              )
            : null,
          pills,
          !allFinished
            ? el("div", { class: "vr-sync-progress-track", role: "progressbar", "aria-valuemin": "0", "aria-valuemax": "100", "aria-valuenow": String(avgPct) },
                el("div", { class: "vr-sync-progress-fill is-flowing", style: { width: `${avgPct}%` } })
              )
            : null
        )
      );
    }
    if (allFinished) {
      syncStripRetireTimer = setTimeout(() => {
        if (root.isConnected) renderRadarSyncStrip();
      }, 18200);
    }
  }

  function activeDeepFetchForPost(postId) {
    return state.deepFetchJobs.find(
      (j) => j.postId === postId && (j.status === "queued" || j.status === "running")
    ) || null;
  }

  function isLongFormArticleForWorkbench(item) {
    if (!item) return false;
    const plat = String(item.platform || "").toLowerCase();
    if (plat === "wechat_article" || plat === "rss" || plat === "web") return true;
    if (plat === "x_article") {
      const txt = String(item.fullText || item.rawText || item.summary || "").trim();
      return item.contentType === "article" || txt.length >= 280;
    }
    return false;
  }

  /**
   * Warm-paper Handraw modal to choose target Article Project (Vault),
   * target subdirectory, and file name before importing a WeChat or X long-form
   * article into the Article Workbench (#550).
   */
  function openImportToArticleModal(srcItem, opts = {}) {
    const rawTitle = String(srcItem?.title || "未命名复刻文章").trim();
    const rawBody = String(srcItem?.fullText || srcItem?.rawText || srcItem?.summary || "").trim();
    const defaultStem = rawTitle
      .replace(/[<>:"/\\|?*]+/g, " ")
      .replace(/\s+/g, " ")
      .trim()
      .slice(0, 48) || "未命名复刻文章";

    let curVaultDir = "";
    let curVaultName = "默认文章库";
    let vaults = [];
    let dirTree = [];
    let flatDirs = [];
    const expandedImpDirs = new Set();
    let selectedDir = "";
    let dirFilter = "";
    let loadingTree = true;
    let creatingDir = false;
    let importing = false;

    const buildDirTree = (nodes, depth = 0) => {
      const out = [];
      for (const n of (Array.isArray(nodes) ? nodes : [])) {
        if (!n || n.kind !== "dir" || !n.path) continue;
        if (/^(assets|node_modules|vendor|\.obsidian|\.git)$/i.test(n.name || "")) continue;
        const children = Array.isArray(n.children) ? buildDirTree(n.children, depth + 1) : [];
        out.push({ path: n.path, name: n.name || n.path, depth, children });
      }
      return out;
    };
    const flattenDirTree = (nodes, out = []) => {
      for (const d of (Array.isArray(nodes) ? nodes : [])) {
        out.push(d);
        if (d.children?.length) flattenDirTree(d.children, out);
      }
      return out;
    };

    const mkFolderSvg = (isRoot = false) => {
      const ns = "http://www.w3.org/2000/svg";
      const svg = document.createElementNS(ns, "svg");
      svg.setAttribute("viewBox", "0 0 16 16");
      svg.setAttribute("class", "vr-imp-dir-ico");
      svg.setAttribute("fill", "none");
      svg.setAttribute("stroke", "currentColor");
      svg.setAttribute("stroke-width", "1.4");
      svg.setAttribute("stroke-linecap", "round");
      svg.setAttribute("stroke-linejoin", "round");
      const p = document.createElementNS(ns, "path");
      p.setAttribute("d", isRoot
        ? "M2 4.5A1.5 1.5 0 0 1 3.5 3h3l1.4 1.5h4.6A1.5 1.5 0 0 1 14 6v6a1.5 1.5 0 0 1-1.5 1.5h-9A1.5 1.5 0 0 1 2 12V4.5Z"
        : "M2.2 4.8A1.3 1.3 0 0 1 3.5 3.5h2.8l1.2 1.3h5A1.3 1.3 0 0 1 13.8 6.1v5.6A1.3 1.3 0 0 1 12.5 13h-9a1.3 1.3 0 0 1-1.3-1.3V4.8Z");
      svg.appendChild(p);
      return svg;
    };

    const projGrid = el("div", { class: "vr-imp-proj-list" });
    const dirListEl = el("div", { class: "vr-imp-dir-list" });
    const newDirWrap = el("div", { class: "row hidden", style: { gap: "6px", alignItems: "center" } });
    const newDirIn = el("input", {
      type: "text",
      class: "input",
      placeholder: "输入新目录名称（如：公众号拆解）",
      style: { flex: "1", height: "32px", fontSize: "12.5px" },
    });
    const newDirConfirmBtn = el("button", {
      type: "button",
      class: "btn btn-sm btn-primary",
      onClick: async () => {
        const name = newDirIn.value.trim().replace(/^\/+|\/+$/g, "");
        if (!name) return;
        const fullRel = selectedDir ? `${selectedDir}/${name}` : name;
        newDirConfirmBtn.disabled = true;
        try {
          await api("POST", "/api/article/vault/mkdir", { path: fullRel });
          newDirIn.value = "";
          creatingDir = false;
          newDirWrap.classList.add("hidden");
          if (selectedDir) {
            const parts = selectedDir.split("/");
            for (let i = 1; i <= parts.length; i++) expandedImpDirs.add(parts.slice(0, i).join("/"));
          }
          await loadVaultTree();
          selectedDir = fullRel;
          paintDirs();
          updatePreview();
        } catch (e) {
          toast(e?.message || "新建目录失败");
        } finally {
          newDirConfirmBtn.disabled = false;
        }
      },
    }, "创建");
    newDirWrap.append(newDirIn, newDirConfirmBtn);

    const fileNameIn = el("input", {
      type: "text",
      class: "input",
      value: defaultStem,
      placeholder: "文章文件名（无需 .md 后缀）",
      style: { fontSize: "13px" },
      onInput: () => updatePreview(),
    });
    const previewEl = el("div", { class: "vr-imp-preview" });
    const localizeChk = el("input", { type: "checkbox", checked: true });

    const updatePreview = () => {
      const fn = (fileNameIn.value.trim() || defaultStem).replace(/\.md$/i, "");
      const rel = selectedDir ? `${selectedDir}/${fn}.md` : `${fn}.md`;
      previewEl.textContent = `保存路径：${curVaultName} / ${rel}`;
    };

    const paintProjects = () => {
      clear(projGrid);
      if (loadingTree && !vaults.length) {
        projGrid.append(el("span", { class: "muted", style: { fontSize: "12px", padding: "6px" } }, "正在加载文章项目…"));
        return;
      }
      if (!vaults.length) {
        projGrid.append(el("div", { class: "vr-imp-proj-card is-active" }, el("span", { class: "vr-imp-proj-name" }, curVaultName)));
        return;
      }
      for (const v of vaults) {
        const isAct = Boolean(v.active || (curVaultDir && v.dir === curVaultDir));
        projGrid.append(
          el("button", {
            type: "button",
            class: "vr-imp-proj-card" + (isAct ? " is-active" : ""),
            title: v.dir || "",
            onClick: async () => {
              if (isAct || importing) return;
              loadingTree = true;
              selectedDir = "";
              expandedImpDirs.clear();
              paintDirs();
              try {
                const res = await api("POST", "/api/article/vault/root", { dir: v.dir });
                applyTreeData(res);
              } catch (e) {
                toast(e?.message || "切换项目失败");
                loadingTree = false;
                paintDirs();
              }
            },
          },
            el("span", { class: "vr-imp-proj-name" }, v.name || v.dir),
            Number.isFinite(Number(v.noteCount)) ? el("span", { class: "vr-imp-proj-cnt" }, `${v.noteCount}`) : null
          )
        );
      }
    };

    const dirFilterIn = el("input", {
      type: "search",
      class: "input",
      placeholder: "筛选目录…",
      style: { width: "200px", height: "30px", fontSize: "12.5px" },
      onInput: (ev) => {
        dirFilter = String(ev.target.value || "").trim().toLowerCase();
        paintDirs();
      },
    });

    const paintDirs = () => {
      const prevScrollTop = dirListEl.scrollTop;
      clear(dirListEl);
      if (loadingTree) {
        dirListEl.append(el("div", { class: "muted", style: { fontSize: "13px", padding: "24px", textAlign: "center" } }, "正在读取目录…"));
        return;
      }
      const mkDirBtn = (pathVal, labelText, depth, { hasChildren = false, isOpen = false, subPath = "" } = {}) => {
        const isAct = selectedDir === pathVal;
        const chev = el("span", {
          class: "vr-imp-dir-chevron" + (hasChildren ? (isOpen ? " is-open" : "") : " is-leaf"),
          "aria-hidden": "true",
          title: hasChildren ? (isOpen ? "收起子目录" : "展开子目录") : "",
          onClick: (ev) => {
            if (!hasChildren) return;
            ev.stopPropagation();
            if (expandedImpDirs.has(pathVal)) expandedImpDirs.delete(pathVal);
            else expandedImpDirs.add(pathVal);
            paintDirs();
          },
        }, "▸");
        return el("button", {
          type: "button",
          class: "vr-imp-dir-item" + (isAct ? " is-active" : ""),
          style: { paddingLeft: `${8 + depth * 20}px` },
          onClick: () => {
            selectedDir = pathVal;
            if (hasChildren) expandedImpDirs.add(pathVal);
            paintDirs();
            updatePreview();
          },
          onDblClick: () => {
            if (!hasChildren) return;
            if (expandedImpDirs.has(pathVal)) expandedImpDirs.delete(pathVal);
            else expandedImpDirs.add(pathVal);
            paintDirs();
          },
        },
          chev,
          mkFolderSvg(pathVal === ""),
          el("span", null, labelText),
          subPath ? el("span", { class: "vr-imp-dir-path" }, subPath) : null,
          isAct ? el("span", { class: "vr-imp-dir-check", "aria-hidden": "true" }, "✓") : null
        );
      };

      if (dirFilter) {
        if ("项目根目录".includes(dirFilter)) {
          dirListEl.append(mkDirBtn("", "项目根目录（/）", 0));
        }
        const matched = flatDirs.filter((d) => d.path.toLowerCase().includes(dirFilter) || d.name.toLowerCase().includes(dirFilter));
        for (const d of matched) {
          dirListEl.append(mkDirBtn(d.path, d.name, 0, { subPath: d.depth > 0 ? d.path : "" }));
        }
      } else {
        dirListEl.append(mkDirBtn("", "项目根目录（/）", 0));
        const renderBranch = (nodes) => {
          for (const d of nodes) {
            const hasCh = Boolean(d.children?.length);
            const isOpen = hasCh && expandedImpDirs.has(d.path);
            dirListEl.append(mkDirBtn(d.path, d.name, d.depth, { hasChildren: hasCh, isOpen }));
            if (isOpen) renderBranch(d.children);
          }
        };
        renderBranch(dirTree);
      }

      if (!dirListEl.childElementCount) {
        dirListEl.append(el("div", { class: "muted", style: { fontSize: "12.5px", padding: "24px", textAlign: "center" } }, "未找到匹配的目录，可点击右上角「+ 新建目录」"));
      }
      dirListEl.scrollTop = prevScrollTop;
    };

    const applyTreeData = (res) => {
      loadingTree = false;
      curVaultDir = res?.dir || "";
      curVaultName = res?.name || "默认文章库";
      vaults = Array.isArray(res?.vaults) ? res.vaults : [];
      dirTree = buildDirTree(res?.tree || []);
      flatDirs = flattenDirTree(dirTree);
      if (selectedDir && !flatDirs.some((d) => d.path === selectedDir)) {
        selectedDir = "";
      }
      paintProjects();
      paintDirs();
      updatePreview();
    };

    const loadVaultTree = async () => {
      loadingTree = true;
      paintProjects();
      paintDirs();
      try {
        const res = await api("GET", "/api/article/vault/tree");
        applyTreeData(res);
      } catch (e) {
        loadingTree = false;
        paintProjects();
        paintDirs();
        toast(e?.message || "读取文章库目录失败");
      }
    };

    const radarPost = opts.radarPost || null;
    const isPoisonedWechatShell = (p) => {
      const txt = String(p?.fullText || "");
      return txt.includes("微信扫一扫可打开此内容") && (txt.includes("轻点两下取消赞") || txt.includes("使用小程序"));
    };
    const needsFreshFullFetch = (p) => Boolean(p?.id && (!p.fullFetchedAt || isPoisonedWechatShell(p) || activeDeepFetchForPost(p.id)));
    const hadFullAtOpen = Boolean(radarPost?.fullFetchedAt && !isPoisonedWechatShell(radarPost));
    let dlgClosed = false;
    let autoFetchPromise = null;
    const fetchStatusEl = el("div", { class: "vr-imp-fetch-bar hidden" });

    const setFetchStatus = (tone, text) => {
      if (dlgClosed) return;
      fetchStatusEl.className = `vr-imp-fetch-bar ${tone}`;
      fetchStatusEl.textContent = text;
    };

    const startAutoFetch = () => {
      if (!radarPost?.id) return Promise.resolve(null);
      if (!needsFreshFullFetch(radarPost)) {
        setFetchStatus("is-done", "✓ 全文已就绪，确认后将导入完整正文与配图");
        return Promise.resolve(radarPost);
      }
      if (autoFetchPromise) return autoFetchPromise;
      setFetchStatus("is-loading", "⏳ 尚未抓取全文，正在后台自动抓取完整正文与配图…");
      autoFetchPromise = ensureRadarPostFullFetched(radarPost, {
        silent: true,
        onProgress: (job) => {
          const pct = deepFetchPercent(job);
          setFetchStatus("is-loading", `⏳ 正在后台自动抓取全文（${pct}%）…`);
          if (importing && !dlgClosed) {
            confirmBtn.textContent = `正在自动抓取全文 (${pct}%)…`;
          }
        },
      }).then((updated) => {
        autoFetchPromise = null;
        if (updated?.title && fileNameIn.value.trim() === "未命名复刻文章") {
          const cleanStem = String(updated.title)
            .replace(/[<>:"/\\|?*]+/g, " ")
            .replace(/\s+/g, " ")
            .trim()
            .slice(0, 48);
          if (cleanStem) {
            fileNameIn.value = cleanStem;
            updatePreview();
          }
        }
        setFetchStatus("is-done", "✓ 已自动抓完全文，确认后将导入完整正文与配图");
        return updated;
      }).catch((err) => {
        autoFetchPromise = null;
        setFetchStatus("is-error", `⚠ 自动抓全文未完成（${err?.message || "请重试"}），点击确认将重新尝试`);
        throw err;
      });
      return autoFetchPromise;
    };

    const body = el("div", { class: "vr-imp-studio" },
      el("aside", { class: "vr-imp-rail" },
        el("div", { class: "vr-imp-rail-title" }, "文章项目"),
        projGrid
      ),
      el("div", { class: "vr-imp-main" },
        el("div", { class: "vr-imp-toolbar" },
          el("span", { class: "vr-imp-toolbar-title" }, "选择存放目录"),
          el("div", { class: "row", style: { gap: "8px", alignItems: "center" } },
            dirFilterIn,
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => {
                creatingDir = !creatingDir;
                newDirWrap.classList.toggle("hidden", !creatingDir);
                if (creatingDir) newDirIn.focus();
              },
            }, "+ 新建目录")
          )
        ),
        newDirWrap,
        dirListEl,
        el("div", { class: "vr-imp-meta-card" },
          fetchStatusEl,
          el("div", { class: "row", style: { gap: "10px", alignItems: "center" } },
            el("span", { class: "vr-imp-rail-title", style: { padding: 0, flexShrink: 0 } }, "文件名"),
            fileNameIn
          ),
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "10px", flexWrap: "wrap" } },
            previewEl,
            el("label", { class: "row", style: { gap: "6px", alignItems: "center", fontSize: "12px", color: "var(--ink-muted)", cursor: "pointer", flexShrink: 0 } },
              localizeChk,
              "自动本地化配图与视频"
            )
          )
        )
      )
    );

    let dlg = null;
    const cancelBtn = el("button", { type: "button", class: "btn", onClick: () => dlg?._closeSelf?.() }, "取消");
    const confirmBtn = el("button", {
      type: "button",
      class: "btn btn-primary",
      onClick: async () => {
        if (importing) return;
        importing = true;
        confirmBtn.disabled = true;
        try {
          if (needsFreshFullFetch(radarPost)) {
            confirmBtn.textContent = "正在自动抓取全文…";
            await startAutoFetch();
          }
          if (dlgClosed) return;
          confirmBtn.textContent = localizeChk.checked ? "正在导入并本地化媒体…" : "正在导入…";
          let importTitle = rawTitle;
          let importBody = rawBody;
          let importCover = srcItem?.coverUrl || "";
          let importVideo = srcItem?.videoUrl || "";
          let galleryMediaUrls = [];
          if (radarPost && radarPost.fullFetchedAt) {
            const latestReading = extractPostReadingContent(radarPost);
            if (!(opts.preferProvidedText && hadFullAtOpen)) {
              importTitle = String(latestReading.headline || radarPost.title || importTitle).trim();
              importBody = String(latestReading.bodyText || latestReading.fullText || radarPost.fullText || radarPost.summary || importBody).trim();
            }
            galleryMediaUrls = latestReading.mediaUrls || [];
            importCover = radarPost.coverUrl || galleryMediaUrls[0] || importCover;
            importVideo = radarPost.videoUrl || importVideo;
          } else {
            const fallbackUrls = Array.isArray(radarPost?.mediaUrls) && radarPost.mediaUrls.length
              ? radarPost.mediaUrls
              : (Array.isArray(srcItem?.remoteImageUrls) ? srcItem.remoteImageUrls : []);
            galleryMediaUrls = fallbackUrls.filter((u) => u && !isLikelyNonImageViralMediaUrl(u));
            if (!importCover && galleryMediaUrls[0]) importCover = galleryMediaUrls[0];
          }
          // Strip any non-image Live Photo stodownload markdown embeds from legacy cached text
          importBody = String(importBody || "")
            .replace(/^[ \t]*!\[[^\]]*\]\(\s*(https?:\/\/[^)\s]+)\s*\)[ \t]*$/gm, (line, url) => (isLikelyNonImageViralMediaUrl(url) ? "" : line))
            .replace(/\n{3,}/g, "\n\n")
            .trim();
          // Ensure gallery posts whose prose was kept clean still carry all gallery images into Article Workbench
          if (galleryMediaUrls.length > 0 && !/!\[[^\]]*\]\(\s*(?:https?:\/\/|\/files\/)/.test(importBody)) {
            const mdImgs = galleryMediaUrls
              .filter((u) => !isLikelyNonImageViralMediaUrl(u))
              .map((u, idx) => `![图${idx + 1}](${u})`)
              .join("\n\n");
            if (mdImgs) {
              importBody = importBody ? `${importBody}\n\n${mdImgs}` : mdImgs;
            }
          }
          const res = await api("POST", "/api/article/vault/import-viral", {
            vaultDir: curVaultDir,
            targetDir: selectedDir,
            fileName: fileNameIn.value.trim() || defaultStem,
            title: importTitle,
            author: radarPost?.authorName || srcItem?.authorName || "",
            platform: radarPost?.platform || srcItem?.platform || "",
            sourceUrl: radarPost?.sourceUrl || srcItem?.sourceUrl || "",
            coverUrl: importCover,
            videoUrl: importVideo,
            content: importBody,
            localizeImages: Boolean(localizeChk.checked),
          });
          void api("POST", "/api/viral/track-convert", { target: "article", platform: srcItem?.platform || "" }).catch(() => {});
          dlg?._closeSelf?.();
          if (opts.closeParentModal) {
            activeModalDeepFetchHook = null;
            closeModal();
          }
          const mediaParts = [];
          if (res?.localizedImages > 0) mediaParts.push(`${res.localizedImages} 张本地配图`);
          if (res?.localizedVideos > 0) mediaParts.push(`${res.localizedVideos} 个本地视频`);
          const mediaTip = mediaParts.length ? `（含 ${mediaParts.join(" · ")}）` : "";
          toast(`✓ 已导入文章工作台，可开始 AI 改写${mediaTip}`);
          ctx.go("article", {
            openVaultFile: res?.path || "",
            openAiAssistant: true,
            aiNewSession: true,
            aiMode: "edit",
          });
        } catch (err) {
          toast(err?.message || "导入文章失败");
          importing = false;
          if (!dlgClosed) {
            confirmBtn.disabled = false;
            confirmBtn.textContent = "确认导入并开始改写";
          }
        }
      },
    }, "确认导入并开始改写");

    dlg = showStackedModal("导入文章改写", body, [cancelBtn, confirmBtn], {
      className: "modal-import-article",
      onClose: () => {
        dlgClosed = true;
      },
    });
    void loadVaultTree();
    if (needsFreshFullFetch(radarPost)) {
      void startAutoFetch().catch(() => {});
    }
  }

  async function deleteRadarPost(post, cardEl = null, { fromModal = false } = {}) {
    if (!post?.id) return false;
    try {
      await api("DELETE", `/api/viral/radar/posts/${encodeURIComponent(post.id)}`);
      state.radarPosts = state.radarPosts.filter((p) => p.id !== post.id);
      const targetCard = cardEl || bodyEl?.querySelector?.(`[data-radar-post-id="${CSS.escape(post.id)}"]`);
      if (targetCard) {
        targetCard.remove();
        currentMasonryGrid?.relayout?.();
      }
      if (fromModal) {
        activeModalDeepFetchHook = null;
        closeModal();
      }
      pulseAnchor(null, "muted");
      void loadRadarOverview();
      return true;
    } catch (err) {
      toast(err?.message || "删除卡片失败");
      return false;
    }
  }

  async function autoCacheYouTubeVideoAfterFetch({ sourceUrl, itemId = "", postId = "", title = "", jobId = "" }) {
    const vid = extractYouTubeVid(sourceUrl);
    const key = vid || String(postId || itemId || sourceUrl || "").trim();
    if (!key || !sourceUrl) return null;
    if (activeYouTubeCaches.has(key)) return activeYouTubeCaches.get(key).promise;

    const entry = {
      vid: key,
      sourceUrl,
      itemId,
      postId,
      title,
      jobId,
      pct: 12,
      msg: "正在解析 YouTube 视频流…",
      listeners: new Set(),
      promise: null,
    };
    const notifyEntry = (msg, pct) => {
      entry.msg = msg || entry.msg;
      if (Number(pct) > 0) entry.pct = Number(pct);
      for (const fn of [...entry.listeners]) {
        try { fn(entry.msg, entry.pct); } catch {}
      }
      renderDeepFetchStrip();
    };
    activeYouTubeCaches.set(key, entry);
    renderDeepFetchStrip();

    entry.promise = (async () => {
      try {
        const cached = await ensureYouTubeLocalVideo({
          sourceUrl,
          itemId,
          postId,
          onStage: (msg, pct) => notifyEntry(msg, pct),
        });
        if (cached?.videoPath) {
          if (vid) cachedYouTubeVideoPaths.set(vid, cached.videoPath);
          const savedId = cached?.item?.id || itemId || "";
          for (const x of (state.vaultItems || [])) {
            if ((savedId && x.id === savedId) || (vid && x.platform === "youtube" && extractYouTubeVid(x.sourceUrl) === vid)) {
              x.videoPath = cached.videoPath;
            }
          }
          for (const rp of state.radarPosts) {
            if ((postId && rp.id === postId) || (savedId && rp.savedViralId === savedId) || (vid && rp.platform === "youtube" && extractYouTubeVid(rp.sourceUrl) === vid)) {
              rp.videoUrl = cached.videoPath;
            }
          }
          if (jobId) {
            const jObj = state.deepFetchJobs.find((j) => j.id === jobId);
            if (jObj && jObj.message && !jObj.message.includes("可播视频")) {
              jObj.message = jObj.message.replace(" · 已自动收入", " · 🎬 可播视频 · 已自动收入");
            }
          }
          const synthEv = { action: "video_cached", id: savedId, postId, ytVid: vid, sourceUrl, videoPath: cached.videoPath };
          activeVaultVideoCachedHook?.(synthEv);
          activeRadarVideoCachedHook?.(synthEv);
          const mb = cached.size > 0 ? `（${(cached.size / (1024 * 1024)).toFixed(1)} MB）` : "";
          toast(`✓ 已缓存 YouTube 本地可播视频${mb}：支持离线播放与手动截帧`);
          return cached;
        }
        return null;
      } catch (err) {
        toast(`YouTube 本地视频缓存未完成：${err?.message || "可稍后在详情页或复刻台重试"}`);
        return null;
      } finally {
        activeYouTubeCaches.delete(key);
        renderDeepFetchStrip();
      }
    })();
    return entry.promise;
  }

  async function triggerPostDeepFetch(post, force = false, { silent = false } = {}) {
    if (!post?.id) return null;
    try {
      const res = await api("POST", `/api/viral/radar/posts/${encodeURIComponent(post.id)}/deep-fetch`, { force });
      if (res?.post) {
        Object.assign(post, res.post);
      }
      const job = res?.job;
      if (job && job.id) {
        const idx = state.deepFetchJobs.findIndex((j) => j.id === job.id);
        if (idx >= 0) state.deepFetchJobs[idx] = job;
        else state.deepFetchJobs.unshift(job);
        state.dismissedDeepFetchIds.delete(job.id);
        renderDeepFetchStrip();
      }
      if (!silent) {
        if (job?.status === "done") {
          toast(job.message || "该条爆款已具备完整内容");
        } else {
          toast(
            job?.engine === "direct"
              ? "已进入独立深抓线，不占雷达通道"
              : (res?.workerOnline
                  ? "已派发至 Chrome 独立深抓线，不占雷达通道"
                  : "已入独立深抓队列，请确认 Chrome 已启用「灵感捕手 v1.3.1」")
          );
        }
      }
      return res;
    } catch (err) {
      if (!silent) toast(err?.message || "启动单条深抓失败");
      return null;
    }
  }

  async function ensureRadarPostFullFetched(post, { onProgress = null, silent = false, timeoutMs = 90000 } = {}) {
    if (!post?.id) return post;
    const poisonedShell = String(post.fullText || "").includes("微信扫一扫可打开此内容")
      && (String(post.fullText || "").includes("轻点两下取消赞") || String(post.fullText || "").includes("使用小程序"));
    if (post.fullFetchedAt && !poisonedShell && !activeDeepFetchForPost(post.id)) return post;

    let job = activeDeepFetchForPost(post.id);
    if (!job) {
      const res = await triggerPostDeepFetch(post, poisonedShell, { silent });
      if (!res) {
        throw new Error("启动自动抓取全文失败");
      }
      if (res.post) Object.assign(post, res.post);
      job = res.job || activeDeepFetchForPost(post.id);
      if (job?.status === "done" || post.fullFetchedAt) {
        return post;
      }
      if (job?.status === "error") {
        throw new Error(job.error || "自动抓取全文失败");
      }
    }

    if (job) onProgress?.(job);

    return await new Promise((resolve, reject) => {
      let settled = false;
      const finish = (ok, val) => {
        if (settled) return;
        settled = true;
        clearTimeout(timer);
        deepFetchWaiters.delete(onEv);
        if (ok) resolve(val);
        else reject(val);
      };
      const onEv = (ev) => {
        const evPostId = ev?.post?.id || ev?.job?.postId;
        if (evPostId !== post.id) return;
        if (ev?.post) Object.assign(post, ev.post);
        if (ev?.job) onProgress?.(ev.job);
        if (ev?.action === "done" || ev?.job?.status === "done") {
          finish(true, post);
        } else if (ev?.action === "error" || ev?.job?.status === "error") {
          finish(false, new Error(ev?.job?.error || "自动抓取全文失败"));
        } else if (ev?.action === "canceled" || ev?.job?.status === "canceled") {
          finish(false, new Error("已取消全文抓取"));
        }
      };
      const timer = setTimeout(() => {
        finish(false, new Error("自动抓取全文超时，请重试或先手动点击「抓全文」"));
      }, timeoutMs);

      deepFetchWaiters.add(onEv);

      const latest = state.deepFetchJobs.find((j) => j.postId === post.id && (!job?.id || j.id === job.id));
      if (post.fullFetchedAt && (!latest || latest.status === "done")) {
        finish(true, post);
      } else if (latest?.status === "done") {
        const cached = state.radarPosts.find((p) => p.id === post.id);
        if (cached) Object.assign(post, cached);
        finish(true, post);
      } else if (latest?.status === "error") {
        finish(false, new Error(latest.error || "自动抓取全文失败"));
      } else if (latest?.status === "canceled") {
        finish(false, new Error("已取消全文抓取"));
      }
    });
  }

  function deepFetchPercent(job) {
    if (!job) return 0;
    if (job.status === "done") return 100;
    const p = Number(job.progress || 0);
    if (Number.isFinite(p) && p > 0) return Math.min(99, Math.max(5, Math.round(p)));
    return job.status === "running" ? 25 : 8;
  }

  function hasRadarPostLocalContent(post) {
    if (!post) return false;
    const vu = String(post.videoUrl || "").trim();
    const hasLocalVideo = Boolean(vu && !/^https?:\/\//i.test(vu) && !vu.startsWith("//"));
    if (hasLocalVideo) return true;
    if (!post.fullFetchedAt) return false;
    const rawTxt = String(post.fullText || "").trim();
    const isWechatShellOnly = rawTxt.includes("微信扫一扫可打开此内容")
      && (rawTxt.includes("轻点两下取消赞") || rawTxt.includes("使用小程序"));
    const hasText = Boolean(rawTxt) && !isWechatShellOnly;
    const hasVideo = Boolean(vu);
    const hasGallery = Array.isArray(post.mediaUrls) && post.mediaUrls.length > 1;
    const hasComments = Array.isArray(post.topComments)
      && post.topComments.some((c) => c && /[\p{L}\p{N}]/u.test(String(c.content || "").replace(/[\u200B-\u200D\uFEFF\u2060]/g, "").trim()));
    return hasText || hasVideo || hasGallery || hasComments || Boolean(post.savedViralId);
  }

  function deepFetchBtnText(post, liveJob) {
    if (liveJob) {
      if (liveJob.status === "queued") return `排队 ${deepFetchPercent(liveJob)}%`;
      return `深抓 ${deepFetchPercent(liveJob)}%`;
    }
    const hasLocal = hasRadarPostLocalContent(post);
    if (post?.platform === "wechat_article") {
      return hasLocal ? "✓ 已抓全文" : "深度抓取";
    }
    return hasLocal ? "✓ 已全量" : "深度抓取";
  }

  function syncDeepFetchButtons() {
    if (!bodyEl || !bodyEl.isConnected) return;
    const btns = bodyEl.querySelectorAll("button[data-deep-btn-post]");
    for (const b of btns) {
      const pid = b.getAttribute("data-deep-btn-post");
      if (!pid) continue;
      const post = state.radarPosts.find((p) => p.id === pid);
      const live = activeDeepFetchForPost(pid);
      const hasLocal = hasRadarPostLocalContent(post);
      if (b.classList.contains("pp-hover-btn") || b.classList.contains("vr-wx-hover-deep")) {
        b.textContent = live
          ? `深抓 ${deepFetchPercent(live)}%`
          : (hasLocal ? "↻ 重抓" : "深度抓取");
        b.title = live
          ? (live.message || "独立深抓中…")
          : (hasLocal ? "本地已有抓取内容 · 点击重新抓取最新正文、配图、视频、字幕与热评" : "本地暂无完整内容 · 点击深度抓取正文、配图、视频、字幕与热评");
      } else {
        b.textContent = deepFetchBtnText(post, live);
        b.title = live
          ? (live.message || "独立深抓中…")
          : (hasLocal ? "本地已有抓取内容 · 点击阅读或查看详情" : "本地暂无完整内容 · 点击深度抓取完整内容");
      }
      b.disabled = Boolean(live);
      if (b.classList.contains("vr-x-act-btn") || b.classList.contains("vr-wx-free-btn")) {
        b.classList.toggle("is-saved", Boolean(hasLocal && !live));
      }
      if (hasLocal && !live) {
        const cardNode = b.closest(".vr-wf-card");
        if (cardNode && !cardNode.querySelector(`[data-full-badge-post="${CSS.escape(pid)}"]`)) {
          const badgeEl = el("span", {
            class: "vr-full-pill",
            "data-full-badge-post": pid,
            title: `已完成单条全量深抓并落盘（${fmtDateShort(post.fullFetchedAt)}）`,
          }, "✓ 已抓全文");
          const tlHost = cardNode.querySelector(".vr-wf-badges-tl");
          const wxLeft = cardNode.querySelector(".vr-wx-head-left");
          const xRight = cardNode.querySelector(".vr-x-head-right");
          if (tlHost) tlHost.appendChild(badgeEl);
          else if (wxLeft) wxLeft.appendChild(badgeEl);
          else if (xRight) xRight.insertBefore(badgeEl, xRight.firstChild);
        }
      }
    }
    const refetchBtns = bodyEl.querySelectorAll("button[data-deep-refetch-post]");
    for (const rb of refetchBtns) {
      const pid = rb.getAttribute("data-deep-refetch-post");
      if (!pid) continue;
      const post = state.radarPosts.find((p) => p.id === pid);
      const live = activeDeepFetchForPost(pid);
      const hasLocal = hasRadarPostLocalContent(post);
      rb.hidden = !hasLocal && !live;
      rb.disabled = Boolean(live);
      rb.textContent = live ? `${deepFetchPercent(live)}%` : "↻ 重抓";
    }
    const saveBtns = bodyEl.querySelectorAll("button[data-save-btn-post]");
    for (const sb of saveBtns) {
      const pid = sb.getAttribute("data-save-btn-post");
      if (!pid) continue;
      const post = state.radarPosts.find((p) => p.id === pid);
      if (!post?.savedViralId) continue;
      if (sb.classList.contains("vr-x-act-btn")) {
        sb.classList.add("is-saved");
        sb.textContent = "★ 已收";
        sb.title = "已自动收入「我的爆款库」";
      } else {
        sb.textContent = "✓ 已进爆款库";
        sb.title = "已自动收入「我的爆款库」";
      }
      const cardNode = sb.closest(".vr-wf-card");
      if (cardNode && post.isRead) {
        applyRadarPostReadDom(post);
      }
    }
  }

  async function cancelDeepFetchJob(jobId) {
    if (!jobId) return;
    // Optimistically dismiss & mark canceled locally so the progress bar disappears immediately.
    state.dismissedDeepFetchIds.add(jobId);
    const localIdx = state.deepFetchJobs.findIndex((j) => j.id === jobId);
    if (localIdx >= 0) {
      state.deepFetchJobs[localIdx] = {
        ...state.deepFetchJobs[localIdx],
        status: "canceled",
        message: "已取消深抓",
      };
    }
    renderDeepFetchStrip();
    syncDeepFetchButtons();
    try {
      const res = await api("DELETE", `/api/viral/deepfetch/jobs/${encodeURIComponent(jobId)}`);
      if (res?.job?.id) {
        const idx = state.deepFetchJobs.findIndex((j) => j.id === res.job.id);
        if (idx >= 0) state.deepFetchJobs[idx] = res.job;
        state.dismissedDeepFetchIds.add(res.job.id);
      }
      renderDeepFetchStrip();
      syncDeepFetchButtons();
      pulseAnchor(null, "muted");
    } catch (err) {
      renderDeepFetchStrip();
      syncDeepFetchButtons();
      toast(err?.message || "已移除深抓进度条");
    }
  }

  function renderDeepFetchStrip() {
    if (!deepFetchStripHost || !deepFetchStripHost.isConnected) return;
    clear(deepFetchStripHost);
    const nowMs = Date.now();
    const visibleJobs = state.deepFetchJobs.filter((j) => {
      if (state.dismissedDeepFetchIds.has(j.id)) return false;
      if (j.status === "canceled") return false;
      if (j.status === "queued" || j.status === "running") return true;
      const fin = Date.parse(j.finishedAt || j.updatedAt || "");
      return Number.isFinite(fin) && nowMs - fin < 120000;
    });
    if (!visibleJobs.length) {
      deepFetchStripHost.style.display = "none";
      return;
    }
    deepFetchStripHost.style.display = "";
    let anyDeepNeedsClipper = false;
    for (const job of visibleJobs.slice(0, 2)) {
      const pInfo = platformInfo(job.platform);
      const targetPost = state.radarPosts.find((p) => p.id === job.postId);
      const ytVid = job.platform === "youtube" ? extractYouTubeVid(job.sourceUrl || targetPost?.sourceUrl || "") : "";
      const ytCache = ytVid ? activeYouTubeCaches.get(ytVid) : null;
      const isLive = job.status === "queued" || job.status === "running" || Boolean(ytCache);
      const isErr = !ytCache && job.status === "error";
      const pct = ytCache ? Math.max(12, Math.min(99, Number(ytCache.pct || 45))) : deepFetchPercent(job);
      const railLabel = ytCache ? "缓存视频" : (isLive ? "独立深抓" : (isErr ? "深抓失败" : "已抓全量"));
      const railMsg = ytCache ? ytCache.msg : (job.error || job.message || "正在提取正文、全图与热评…");
      const needsClipper = job.engine === "extension" && (
        (isLive && !state.stats.workerOnline) ||
        (isErr && /扩展|捕手|插件|Chrome|离线|超时|未接单/i.test(railMsg))
      );
      if (needsClipper) anyDeepNeedsClipper = true;
      deepFetchStripHost.append(
        el("div", { class: "vr-deep-rail" + (isErr ? " is-warn" : "") + (!isLive && !isErr ? " is-done" : "") },
          el("div", { class: "vr-deep-rail-top" },
            el("div", { class: "vr-deep-rail-main" },
              el("span", { class: "vr-deep-dot" + (isLive ? " is-live" : "") + (isErr ? " is-err" : "") }),
              el("span", { class: "vr-deep-label" }, railLabel),
              isLive ? el("span", { class: "vr-deep-pct" }, `${pct}%`) : null,
              el("span", { class: `vr-plat-badge is-${pInfo.tone}`, style: { position: "static" } }, pInfo.short),
              el("span", { class: "vr-deep-title" }, job.title || job.postId),
              el("span", { class: "vr-deep-msg" }, railMsg)
            ),
            el("div", { class: "vr-deep-rail-acts" },
              isErr && targetPost
                ? el("button", {
                    type: "button",
                    class: "btn btn-sm",
                    onClick: () => triggerPostDeepFetch(targetPost, true),
                  }, "重试")
                : null,
              !isLive && !isErr && targetPost
                ? el("button", {
                    type: "button",
                    class: "btn btn-sm btn-primary",
                    onClick: () => openRadarPostModal(targetPost, null),
                  }, "查看全文")
                : null,
              isLive
                ? el("button", {
                    type: "button",
                    class: "btn-link",
                    style: { fontSize: "12px" },
                    onClick: () => cancelDeepFetchJob(job.id),
                  }, "取消")
                : el("button", {
                    type: "button",
                    class: "vr-deep-dismiss",
                    title: "收起提示",
                    onClick: () => {
                      state.dismissedDeepFetchIds.add(job.id);
                      renderDeepFetchStrip();
                    },
                  }, "×")
            )
          ),
          needsClipper
            ? el("div", { class: "vr-clipper-guide-bar", style: { marginTop: "8px" } },
                el("span", { class: "vr-clipper-guide-text" },
                  "☝ 该平台深抓需通过 Chrome 浏览器插件完成，当前未检测到插件上线（也可点击右上角高亮的「🧩 Chrome 灵感捕手」）。"
                ),
                el("button", {
                  type: "button",
                  class: "btn btn-sm btn-primary vr-clipper-guide-cta",
                  onClick: () => openClipperSetupModal({}),
                }, "🧩 安装 / 配置 Chrome 灵感捕手 →")
              )
            : null,
          isLive
            ? el("div", { class: "vr-deep-progress-track", role: "progressbar", "aria-valuemin": "0", "aria-valuemax": "100", "aria-valuenow": String(pct) },
                el("div", { class: "vr-deep-progress-fill", style: { width: `${pct}%` } })
              )
            : null
        )
      );
    }
    if (anyDeepNeedsClipper) {
      const btn = headActions.querySelector(".vr-clipper-head-btn");
      if (btn) btn.classList.add("is-attention");
    }
  }

  async function toggleRadarPostIgnore(post, ignored, cardEl) {
    try {
      await api("POST", "/api/viral/radar/posts/ignore", { postId: post.id, ignored: Boolean(ignored) });
      post.isIgnored = Boolean(ignored);
      if (ignored) state.radarIgnoredTotal = (state.radarIgnoredTotal || 0) + 1;
      else state.radarIgnoredTotal = Math.max(0, (state.radarIgnoredTotal || 0) - 1);
      const shouldRemoveFromCurrent = (ignored && !state.radarOnlyIgnored) || (!ignored && state.radarOnlyIgnored);
      if (shouldRemoveFromCurrent) {
        state.radarPosts = state.radarPosts.filter((x) => x.id !== post.id);
        state.radarTotal = Math.max(0, (state.radarTotal || 0) - 1);
        cardEl?.remove?.();
        currentMasonryGrid?.relayout?.();
        updateSentinelText();
      }
      inkFeedback(ignored ? "已忽略（保留去重与中位数基线）" : "已恢复显示", { tone: ignored ? "ink" : "seal" });
      await loadRadarPosts(false);
    } catch (err) {
      toast(err?.message || (ignored ? "忽略失败" : "恢复失败"));
    }
  }

  async function loadResurface() {
    const res = await api("GET", "/api/viral/resurface?limit=3").catch(() => null);
    if (!res) return;
    state.vaultResurface = res;
  }

  let currentVaultListEl = null;
  let currentRadarListEl = null;

  function isRadarTimeSorted() {
    return !state.radarSort || state.radarSort === "latest" || state.radarSort === "time";
  }

  function isVaultTimeSorted() {
    return !state.vaultSort || state.vaultSort === "latest" || state.vaultSort === "published";
  }

  function getVaultPrimaryDateIso(it) {
    if (!it) return "";
    if (state.vaultSort === "published") {
      return String(it.publishedAt || it.capturedAt || it.updatedAt || "").trim();
    }
    return String(it.capturedAt || it.createdAt || it.updatedAt || it.publishedAt || "").trim();
  }

  function isVaultItemRecent(it, nowMs = Date.now()) {
    if (!it) return false;
    const iso = String(it.capturedAt || it.createdAt || it.updatedAt || it.publishedAt || "").trim();
    if (!iso) return false;
    return classifyItemFreshness(iso, { nowMs }).isWithin3d;
  }

  function getVisibleVaultItems() {
    if (!state.vaultOnlyRecent) return state.vaultItems;
    const nowMs = Date.now();
    return state.vaultItems.filter((it) => isVaultItemRecent(it, nowMs));
  }

  function applyRadarPostReadDom(post) {
    if (!post?.id || !bodyEl) return;
    let nodes = [];
    try {
      nodes = Array.from(bodyEl.querySelectorAll(`[data-radar-post-id="${CSS.escape(post.id)}"]`));
    } catch {
      nodes = [];
    }
    for (const node of nodes) {
      node.classList.remove("is-unread", "is-fresh-new");
      node.classList.add("is-read-dim", "is-seen-old");
      node.querySelectorAll(`[data-fresh-badge-overlay="${CSS.escape(post.id)}"]`).forEach((b) => b.remove());
      node.querySelectorAll(".vr-new-pill, .vr-wx-unread-dot").forEach((b) => b.remove());
      node.querySelectorAll(`[data-fresh-badge-post="${CSS.escape(post.id)}"]`).forEach((b) => {
        b.className = "vr-seen-pill";
        b.textContent = "已读";
        b.title = "已读";
      });
      node.querySelectorAll(`[data-read-pill-post="${CSS.escape(post.id)}"]`).forEach((b) => {
        b.hidden = false;
      });
      node.querySelectorAll(`[data-fresh-time-post="${CSS.escape(post.id)}"]`).forEach((t) => {
        t.classList.remove("is-fresh");
        t.classList.add("is-old");
      });
    }
  }

  function syncRadarUnreadBadgesLive() {
    const cnt = Math.max(0, Number(state.radarUnreadTotal || 0));
    const cntEl = radarFilters.querySelector("[data-radar-unread-cnt]");
    if (cntEl) {
      cntEl.textContent = cnt > 0 ? `(${cnt})` : "";
      cntEl.hidden = cnt <= 0;
    }
    const markAllBtn = radarFilters.querySelector("[data-radar-mark-all-read]");
    if (markAllBtn) {
      markAllBtn.hidden = cnt <= 0;
    }
    updateHeader();
  }

  function markRadarPostReadLive(post, { skipApi = false } = {}) {
    if (!post || post.isRead || post._isNormalizedCloudPost || post.accountId === "rank_feed") return;
    post.isRead = true;
    applyRadarPostReadDom(post);
    state.radarUnreadTotal = Math.max(0, (state.radarUnreadTotal || 0) - 1);
    if (state.stats && typeof state.stats.unreadPosts === "number") {
      state.stats.unreadPosts = Math.max(0, state.stats.unreadPosts - 1);
    }
    syncRadarUnreadBadgesLive();
    if (!skipApi && post.id) {
      void api("POST", "/api/viral/radar/posts/read", { postId: post.id }).catch(() => {});
    }
  }

  function appendBucketedListNodes(container, newItems, allItems, startIdx, getDateIso, renderItemFn, useBuckets) {
    if (!container || !Array.isArray(newItems) || !newItems.length) return;
    const nowMs = Date.now();
    const frag = document.createDocumentFragment();
    if (!useBuckets) {
      for (let i = 0; i < newItems.length; i++) {
        frag.appendChild(renderItemFn(newItems[i], startIdx + i));
      }
      container.appendChild(frag);
      return;
    }

    const counts = { today: 0, yesterday: 0, week: 0, earlier: 0 };
    for (const item of allItems) {
      const b = classifyItemFreshness(getDateIso(item), { nowMs }).bucket;
      counts[b] = (counts[b] || 0) + 1;
    }

    let lastBucket = "";
    if (startIdx > 0) {
      const existingDividers = container.querySelectorAll("[data-time-bucket]");
      if (existingDividers.length > 0) {
        lastBucket = existingDividers[existingDividers.length - 1].getAttribute("data-time-bucket") || "";
      }
      existingDividers.forEach((div) => {
        const bk = div.getAttribute("data-time-bucket") || "";
        const cntSpan = div.querySelector("[data-bucket-count]");
        if (cntSpan && bk && typeof counts[bk] === "number") {
          cntSpan.textContent = `${counts[bk]} 条`;
        }
      });
    }

    for (let i = 0; i < newItems.length; i++) {
      const item = newItems[i];
      const bk = classifyItemFreshness(getDateIso(item), { nowMs }).bucket;
      if (bk !== lastBucket) {
        frag.appendChild(renderTimeBucketDivider(bk, counts[bk] || 1));
        lastBucket = bk;
      }
      frag.appendChild(renderItemFn(item, startIdx + i));
    }
    container.appendChild(frag);
  }

  async function loadVault(append = false) {
    if (state.vaultLoading && append) return;
    const seq = ++state.vaultLoadSeq;
    const offset = append ? state.vaultItems.length : 0;
    state.vaultLoading = true;
    if (append && currentSentinelEl) {
      currentSentinelEl.textContent = "正在加载更多收藏…";
    }
    try {
      const qs = new URLSearchParams();
      if (state.vaultPlatform && state.vaultPlatform !== "all") qs.set("platform", state.vaultPlatform);
      if (state.vaultFavoriteOnly) qs.set("favorite", "1");
      if (state.vaultFolder) qs.set("folder", state.vaultFolder);
      if (state.vaultDigestStatus) qs.set("digestStatus", state.vaultDigestStatus);
      if (state.vaultContentType) qs.set("contentType", state.vaultContentType);
      if (state.vaultHasTranscript) qs.set("hasTranscript", "1");
      if (state.vaultAnalyzed) qs.set("analyzed", "1");
      if (state.vaultSort && state.vaultSort !== "latest") qs.set("sort", state.vaultSort);
      if (state.vaultQ.trim()) qs.set("q", state.vaultQ.trim());
      const reqLimit = (!append && state.vaultOnlyRecent) ? 200 : VAULT_BATCH_SIZE;
      qs.set("offset", String(offset));
      qs.set("limit", String(reqLimit));
      const res = await api("GET", `/api/viral?${qs.toString()}`).catch(() => ({ items: [], total: 0, platformCounts: {}, folders: [], folderCounts: {}, digestStats: {} }));
      if (seq !== state.vaultLoadSeq || !viewWrap.isConnected) return;
      const incoming = Array.isArray(res.items) ? res.items : [];
      state.vaultTranscriptMatches = (res && typeof res.transcriptMatches === "object" && res.transcriptMatches)
        ? (append ? { ...state.vaultTranscriptMatches, ...res.transcriptMatches } : res.transcriptMatches)
        : (append ? state.vaultTranscriptMatches : {});
      state.vaultFolders = Array.isArray(res.folders) ? res.folders : [];
      state.vaultFolderCounts = (res.folderCounts && typeof res.folderCounts === "object") ? res.folderCounts : {};
      state.vaultDigestStats = (res.digestStats && typeof res.digestStats === "object") ? res.digestStats : {};
      state.vaultTotal = Number(res.total ?? incoming.length) || 0;
      state.vaultFilteredTotal = Number(res.filteredTotal ?? res.total ?? incoming.length) || 0;
      state.vaultPlatformCounts = res.platformCounts || {};
      const nextCount = append ? (state.vaultItems.length + incoming.length) : incoming.length;
      state.vaultHasMore = state.vaultOnlyRecent
        ? false
        : (typeof res.hasMore === "boolean"
            ? res.hasMore
            : (incoming.length >= reqLimit && nextCount < state.vaultFilteredTotal));
      for (const it of incoming) {
        if (it.platform === "youtube" && it.videoPath) {
          const vid = extractYouTubeVid(it.sourceUrl);
          if (vid) cachedYouTubeVideoPaths.set(vid, it.videoPath);
        } else if (it.platform === "bilibili" && it.videoPath) {
          const bvid = extractBilibiliBvid(it.sourceUrl || it.canonicalKey);
          if (bvid) cachedBilibiliVideoPaths.set(bvid, it.videoPath);
        } else if (it.platform === "x_article" && it.videoPath) {
          const xid = extractXStatusId(it.sourceUrl || it.canonicalKey);
          if (xid) cachedXVideoPaths.set(xid, it.videoPath);
        }
      }
      if (append && incoming.length > 0 && state.tab === "vault") {
        const startIdx = state.vaultItems.length;
        state.vaultItems = state.vaultItems.concat(incoming);
        const nowMs = Date.now();
        const isBaseLatest = !state.vaultQ.trim() && state.vaultPlatform === "all" && !state.vaultFolder && !state.vaultFavoriteOnly && !state.vaultDigestStatus && !state.vaultContentType && !state.vaultHasTranscript && !state.vaultAnalyzed;
        if (isBaseLatest || state.vaultOnlyRecent) {
          state.vaultRecentCount = state.vaultItems.filter((it) => isVaultItemRecent(it, nowMs)).length;
        }
        if (state.viewMode === "grid" && currentMasonryGrid && currentMasonryGrid.isConnected) {
          const frag = document.createDocumentFragment();
          for (let i = 0; i < incoming.length; i++) {
            frag.appendChild(renderVaultCard(incoming[i], startIdx + i));
          }
          currentMasonryGrid.appendChild(frag);
          currentMasonryGrid.relayout?.();
        } else if (state.viewMode === "list" && currentVaultListEl && currentVaultListEl.isConnected) {
          appendBucketedListNodes(
            currentVaultListEl,
            incoming,
            state.vaultItems,
            startIdx,
            getVaultPrimaryDateIso,
            renderVaultListRow,
            isVaultTimeSorted()
          );
        } else {
          renderBody();
        }
        updateVaultSentinelText();
      } else {
        state.vaultItems = incoming;
        const nowMs = Date.now();
        const isBaseLatest = !state.vaultQ.trim() && state.vaultPlatform === "all" && !state.vaultFolder && !state.vaultFavoriteOnly && !state.vaultDigestStatus && !state.vaultContentType && !state.vaultHasTranscript && !state.vaultAnalyzed;
        if (isBaseLatest || state.vaultOnlyRecent || state.vaultRecentCount === 0) {
          state.vaultRecentCount = state.vaultItems.filter((it) => isVaultItemRecent(it, nowMs)).length;
        }
        if (state.pendingOpenVaultItemId && state.tab === "vault") {
          const targetId = state.pendingOpenVaultItemId;
          state.pendingOpenVaultItemId = "";
          const hitIdx = state.vaultItems.findIndex((x) => x && x.id === targetId);
          if (hitIdx >= 0) {
            void openVaultDetailModal(state.vaultItems[hitIdx], { items: state.vaultItems, index: hitIdx });
          } else {
            void api("GET", "/api/viral?limit=200").then((allRes) => {
              if (!viewWrap.isConnected) return;
              const allItems = Array.isArray(allRes?.items) ? allRes.items : [];
              const found = allItems.find((x) => x && x.id === targetId);
              if (found) void openVaultDetailModal(found, { items: [found], index: 0 });
            }).catch(() => {});
          }
        }
      }
      updateHeader();
    } finally {
      if (seq === state.vaultLoadSeq) state.vaultLoading = false;
    }
  }

  function updateVaultSentinelText() {
    if (!currentSentinelEl || state.tab !== "vault") return;
    const vis = getVisibleVaultItems();
    const displayTotal = state.vaultOnlyRecent ? vis.length : (state.vaultFilteredTotal || state.vaultTotal);
    if (state.vaultHasMore && !state.vaultOnlyRecent) {
      currentSentinelEl.textContent = `已加载 ${vis.length} / ${displayTotal} 条收藏，向下滚动继续加载…`;
    } else if (vis.length > 0) {
      currentSentinelEl.textContent = state.vaultOnlyRecent
        ? `已展示近 3 天新收全部 ${vis.length} 条收藏`
        : `已展示全部 ${vis.length} 条收藏`;
    } else {
      currentSentinelEl.textContent = "";
    }
  }

  // ==================== REUSABLE XHS-STYLE CAROUSEL & VIDEO STAGE (#521) ====================

  function resolveEmbedVideo(platform, sourceUrl) {
    const raw = String(sourceUrl || "").trim();
    if (!raw) return null;
    const p = String(platform || "").toLowerCase();
    const bvMatch = raw.match(/\/video\/(BV[0-9A-Za-z]{8,14})/i);
    if (p === "bilibili" || bvMatch) {
      const bvid = bvMatch ? bvMatch[1] : "";
      if (bvid) {
        return {
          kind: "iframe",
          provider: "bilibili",
          label: "B站高清播放器",
          src: `https://player.bilibili.com/player.html?bvid=${encodeURIComponent(bvid)}&high_quality=1&autoplay=1&danmaku=0`,
        };
      }
    }
    const ytMatch = raw.match(/(?:[?&]v=|youtu\.be\/|\/shorts\/|\/embed\/)([A-Za-z0-9_-]{11})/);
    if (p === "youtube" || ytMatch) {
      const vid = ytMatch ? ytMatch[1] : "";
      if (vid) {
        const originParam = window?.location?.origin ? `&origin=${encodeURIComponent(window.location.origin)}` : "";
        return {
          kind: "iframe",
          provider: "youtube",
          label: "YouTube 播放器",
          src: `https://www.youtube-nocookie.com/embed/${encodeURIComponent(vid)}?autoplay=1&rel=0&playsinline=1${originParam}`,
        };
      }
    }
    return null;
  }

  function findMatchingVaultItemForRadarPost(post) {
    if (!post || !Array.isArray(state.vaultItems) || !state.vaultItems.length) return null;
    return state.vaultItems.find((x) =>
      (post.savedViralId && post.savedViralId !== "saved" && x.id === post.savedViralId) ||
      (post.canonicalKey && x.canonicalKey && x.canonicalKey === post.canonicalKey) ||
      (post.sourceUrl && x.sourceUrl && x.sourceUrl === post.sourceUrl)
    ) || null;
  }

  function createMediaStage({
    slides = [],
    posterSrc = "",
    videoSrc = "",
    videoPath = "",
    videoUrl = "",
    title = "",
    sourceUrl = "",
    platform = "",
    contentType = "",
    durationSec = 0,
    hasLocalContent = false,
    videoUnavailableHint = "",
    isVault = false,
    onRequestVideoFetch = null,
    onRegisterCleanup = null,
  }) {
    const embedInfo = resolveEmbedVideo(platform, sourceUrl);
    const isVideoPost = contentType === "video" || Boolean(videoSrc) || Boolean(embedInfo);
    const hasGallery = slides.length > 0;
    let mode = isVideoPost ? "video" : "gallery";
    let curIdx = 0;

    const host = el("div", { class: "vr-media-stage" });

    // Optional clean mode switch pill when a video item also has multiple reference images.
    const modeTabs = (isVideoPost && slides.length > 1)
      ? el("div", { class: "vr-stage-mode-switch" },
          el("button", {
            type: "button",
            class: "vr-stage-mode-btn is-active",
            onClick: () => { mode = "video"; paint(); },
          }, "▶ 视频"),
          el("button", {
            type: "button",
            class: "vr-stage-mode-btn",
            onClick: () => { mode = "gallery"; paint(); },
          }, `图集 (${slides.length})`)
        )
      : null;

    const inner = el("div", { class: "vr-stage-inner" });
    const shareBar = el("div", { class: "vr-stage-share-bar" });
    if (modeTabs) host.append(modeTabs);
    host.append(inner, shareBar);

    function getActiveShareTarget() {
      if (mode === "video" && (videoPath || videoUrl || videoSrc)) {
        return {
          kind: "video",
          path: videoPath || "",
          url: videoUrl || videoSrc || "",
          title: title || "爆款视频",
        };
      }
      const s = slides[curIdx] || slides[0];
      if (s && (s.localPath || s.remoteUrl || s.fullSrc || s.src)) {
        return {
          kind: "image",
          path: s.localPath || "",
          url: s.remoteUrl || s.fullSrc || s.src || "",
          title: title || "爆款图片",
          isFallbackCover: mode === "video",
        };
      }
      return null;
    }

    function syncShareBar() {
      clear(shareBar);
      const t = getActiveShareTarget();
      if (!t) {
        shareBar.hidden = true;
        return;
      }
      shareBar.hidden = false;
      const isVid = t.kind === "video";
      const copyLabel = isVid ? "📋 复制视频" : (t.isFallbackCover ? "📋 复制封面" : "📋 复制图片");
      const dragLabel = isVid ? "⋮⋮ 拖到微信" : (t.isFallbackCover ? "⋮⋮ 拖出封面" : "⋮⋮ 拖到微信");

      const cpBtn = el("button", {
        type: "button",
        class: "btn btn-sm vr-stage-share-btn",
        title: isVid ? "复制视频文件到剪贴板，去微信按 Ctrl+V / Cmd+V 发送" : "复制高清图片到剪贴板，去微信按 Ctrl+V / Cmd+V 发送",
        onClick: () => void copyMediaToWeChat({ ...getActiveShareTarget(), buttonEl: cpBtn }),
      }, copyLabel);

      const dragBtn = el("button", {
        type: "button",
        class: "btn btn-sm vr-stage-drag-pill",
        title: isVid ? "按住拖出即可把视频直接拖入微信聊天窗或桌面" : "按住拖出即可把图片直接拖入微信聊天窗或桌面",
      }, dragLabel);
      bindNativeMediaDrag(dragBtn, () => getActiveShareTarget(), { onRegisterCleanup });

      shareBar.append(
        cpBtn,
        dragBtn,
        el("span", { class: "vr-stage-share-tip muted" }, isVid ? "可复制粘贴或直接拖入微信发送" : "可按住拖入微信，或点击复制粘贴")
      );
    }

    let parseOverlayEl = null;
    function setParsingState(pState) {
      if (!pState || pState.stage === "idle" || pState.active === false) {
        parseOverlayEl?.remove();
        parseOverlayEl = null;
        return;
      }
      const isPaidCloud = platform === "wechat_channels";
      const boxHost = inner.querySelector(".vr-video-poster-box") || inner.querySelector(".vr-stage-frame") || inner;
      if (!parseOverlayEl || parseOverlayEl.parentElement !== boxHost) {
        parseOverlayEl?.remove();
        const svgWrap = el("div", { class: "vr-sketch-art", "aria-hidden": "true" });
        svgWrap.innerHTML = `
          <svg class="vr-sketch-svg" viewBox="0 0 184 126" fill="none" xmlns="http://www.w3.org/2000/svg">
            <g class="vr-sketch-spark vr-spark-1">
              <path d="M22 22 L25 14 L28 22 L36 25 L28 28 L25 36 L22 28 L14 25 Z" stroke="var(--accent)" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"/>
            </g>
            <g class="vr-sketch-spark vr-spark-2">
              <path d="M158 24 L160 18 L162 24 L168 26 L162 28 L160 34 L158 28 L152 26 Z" stroke="var(--ink)" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/>
            </g>
            <g class="vr-sketch-spark vr-spark-3">
              <circle cx="162" cy="96" r="3" stroke="var(--accent)" stroke-width="1.6"/>
              <path d="M26 98 Q31 92 36 98" stroke="var(--ink-muted)" stroke-width="1.6" stroke-linecap="round"/>
            </g>
            <path class="vr-sketch-frame" d="M36 26 C62 24 122 24 148 26 C152 27 153 31 153 36 C154 56 154 74 152 94 C151 99 148 101 143 101 C116 103 66 102 39 101 C34 100 32 97 32 91 C31 71 31 53 32 34 C32 29 33 26 36 26 Z" fill="var(--paper)" stroke="var(--ink)" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"/>
            <path d="M34 40 C68 39 116 39 151 40" stroke="var(--ink)" stroke-width="1.5" stroke-dasharray="3 2" stroke-linecap="round" opacity="0.45"/>
            <path d="M34 86 C68 87 116 87 151 86" stroke="var(--ink)" stroke-width="1.5" stroke-dasharray="3 2" stroke-linecap="round" opacity="0.45"/>
            <g class="vr-sketch-sprockets">
              <rect x="42" y="30" width="9" height="6" rx="1.5" stroke="var(--ink)" stroke-width="1.4"/>
              <rect x="62" y="30" width="9" height="6" rx="1.5" stroke="var(--ink)" stroke-width="1.4"/>
              <rect x="82" y="30" width="9" height="6" rx="1.5" stroke="var(--ink)" stroke-width="1.4"/>
              <rect x="102" y="30" width="9" height="6" rx="1.5" stroke="var(--ink)" stroke-width="1.4"/>
              <rect x="122" y="30" width="9" height="6" rx="1.5" stroke="var(--ink)" stroke-width="1.4"/>
              <rect x="139" y="30" width="8" height="6" rx="1.5" stroke="var(--ink)" stroke-width="1.4"/>
              <rect x="42" y="90" width="9" height="6" rx="1.5" stroke="var(--ink)" stroke-width="1.4"/>
              <rect x="62" y="90" width="9" height="6" rx="1.5" stroke="var(--ink)" stroke-width="1.4"/>
              <rect x="82" y="90" width="9" height="6" rx="1.5" stroke="var(--ink)" stroke-width="1.4"/>
              <rect x="102" y="90" width="9" height="6" rx="1.5" stroke="var(--ink)" stroke-width="1.4"/>
              <rect x="122" y="90" width="9" height="6" rx="1.5" stroke="var(--ink)" stroke-width="1.4"/>
              <rect x="139" y="90" width="8" height="6" rx="1.5" stroke="var(--ink)" stroke-width="1.4"/>
            </g>
            <circle class="vr-sketch-ring" cx="92" cy="63" r="17" stroke="var(--accent)" stroke-width="2" stroke-dasharray="4 3" stroke-linecap="round"/>
            <path class="vr-sketch-play" d="M86 55 C86 54 88 53 89 54 L103 61.5 C104.5 62.4 104.5 63.8 103 64.6 L89 72 C87.8 72.7 86 72 86 70.5 Z" fill="color-mix(in srgb, var(--accent) 16%, transparent)" stroke="var(--accent)" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"/>
          </svg>
        `;
        const titleEl = el("div", { class: "vr-sketch-title" }, isPaidCloud ? "正在解析无水印视频…" : "正在缓存本地视频…");
        const labelEl = el("div", { class: "vr-sketch-label" }, pState.label || "");
        const barFill = el("div", { class: "vr-sketch-bar-fill", style: { width: "18%" } },
          el("span", { class: "vr-sketch-nib", "aria-hidden": "true" })
        );
        const barTrack = el("div", { class: "vr-sketch-bar-track", role: "progressbar", "aria-valuemin": "0", "aria-valuemax": "100", "aria-valuenow": "18" }, barFill);
        const stepDefs = Array.isArray(pState.steps) && pState.steps.length
          ? pState.steps
          : (isPaidCloud ? ["准备通道", "无水印解析", "落盘本机"] : ["解析视频流", "计算播放签名", "下载落盘本机"]);
        const stepsEl = el("div", { class: "vr-sketch-steps" },
          ...stepDefs.map((lbl, idx) =>
            el("span", { class: "vr-sketch-step", "data-step-idx": String(idx) }, `${idx + 1}. ${lbl}`)
          )
        );
        const card = el("div", { class: "vr-sketch-card" },
          svgWrap,
          titleEl,
          labelEl,
          barTrack,
          stepsEl
        );
        parseOverlayEl = el("div", { class: "vr-sketch-overlay" }, card);
        parseOverlayEl._refs = { titleEl, labelEl, barFill, barTrack, stepsEl };
        boxHost.append(parseOverlayEl);
      }
      const { titleEl, labelEl, barFill, barTrack, stepsEl } = parseOverlayEl._refs;
      const pct = Math.max(10, Math.min(100, Number(pState.pct || 25)));
      const stepIdx = Number(pState.step ?? 0);
      parseOverlayEl.classList.toggle("is-done", pState.stage === "done");
      if (pState.title) {
        titleEl.textContent = pState.title;
      } else if (isPaidCloud) {
        titleEl.textContent = pState.stage === "done"
          ? "✨ 无水印高清视频已就绪"
          : (pState.stage === "quoting" ? "正在核对云端快照…" : "正在解析无水印高清视频…");
      } else {
        titleEl.textContent = pState.stage === "done"
          ? "✨ 本地视频已就绪"
          : "正在缓存本地视频…";
      }
      labelEl.textContent = pState.label || "";
      barFill.style.width = `${pct}%`;
      barTrack.setAttribute("aria-valuenow", String(pct));
      Array.from(stepsEl.children).forEach((node, idx) => {
        node.classList.toggle("is-done", idx < stepIdx || pState.stage === "done");
        node.classList.toggle("is-active", idx === stepIdx && pState.stage !== "done");
      });
    }
    host.setParsingState = setParsingState;

    function syncModeButtons() {
      if (!modeTabs) return;
      const btns = modeTabs.querySelectorAll("button");
      btns[0]?.classList.toggle("is-active", mode === "video");
      btns[1]?.classList.toggle("is-active", mode === "gallery");
    }

    function renderVideoFallback(reasonText = "") {
      clear(inner);
      const posterUrl = posterSrc || slides[0]?.src || "";
      const box = el("div", { class: "vr-video-poster-box" + (videoUnavailableHint ? " is-unavail" : "") });
      if (posterUrl) {
        box.append(el("img", {
          class: "vr-video-poster-img",
          src: posterUrl,
          alt: "视频封面",
          "data-local-fallback": "1",
          onError: (ev) => { ev.currentTarget.style.display = "none"; },
        }));
      }
      if (videoUnavailableHint) {
        box.append(
          el("div", { class: "vr-video-unavail-scrim" },
            el("div", { class: "vr-video-unavail-pill" }, videoUnavailableHint)
          )
        );
        inner.append(box);
        return;
      }
      const playActs = el("div", { class: "vr-video-overlay" },
        el("button", {
          type: "button",
          class: "vr-video-play-circle",
          title: embedInfo ? `播放${embedInfo.label}` : (onRequestVideoFetch ? "深抓视频直链" : "去原帖播放"),
          onClick: () => {
            if (embedInfo) {
              renderIframePlayer(embedInfo);
            } else if (onRequestVideoFetch) {
              onRequestVideoFetch();
            } else if (sourceUrl) {
              openURL(sourceUrl);
            }
          },
        }, "▶"),
        el("div", { class: "vr-video-overlay-caption" },
          reasonText
            || (embedInfo
              ? `点击播放${embedInfo.label}${durationSec > 0 ? ` · ${fmtDuration(durationSec)}` : ""}${(embedInfo.provider === "youtube" || embedInfo.provider === "bilibili") && videoSrc ? " · 已缓存本地视频（可截帧复刻）" : ""}`
              : (onRequestVideoFetch
                ? (platform === "wechat_channels"
                    ? "已收录基础信息 · 点击下方按钮下载本地 MP4（支持离线播放与截帧）"
                    : (platform === "x_article"
                        ? "暂未缓存本地视频 · 点击下方按钮直接解析并下载 X 原视频 MP4（离线播放/截帧）"
                        : "暂未缓存视频流 · 点击尝试深抓直链"))
                : "点击前往原帖播放完整视频"))
        ),
        el("div", { class: "row", style: { gap: "8px", justifyContent: "center", flexWrap: "wrap" } },
          onRequestVideoFetch && (!embedInfo || ((embedInfo.provider === "youtube" || embedInfo.provider === "bilibili") && !videoSrc) || Boolean(reasonText))
            ? el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => onRequestVideoFetch() },
                reasonText
                  ? "↻ 重新拉取本地视频"
                  : ((embedInfo?.provider === "youtube" || embedInfo?.provider === "bilibili")
                    ? "⬇ 缓存本地视频（离线播放/截帧）"
                    : (platform === "wechat_channels"
                        ? "⬇ 下载本地视频（离线播放/截帧）"
                        : (platform === "x_article" ? "⬇ 下载 X 原视频（离线播放/截帧）" : (isVault ? "↻ 重新拉取本地视频" : "获取视频直链")))))
            : null,
          sourceUrl
            ? el("button", { type: "button", class: "btn btn-sm", onClick: () => openURL(sourceUrl) }, "原帖播放 ↗")
            : null
        )
      );
      box.append(playActs);
      inner.append(box);
    }

    function renderIframePlayer(embed) {
      clear(inner);
      const iframe = el("iframe", {
        class: "vr-stage-iframe",
        src: embed.src,
        allow: "autoplay; fullscreen; picture-in-picture; encrypted-media",
        allowfullscreen: "true",
        // YouTube embed rejects no-referrer with Error 153; send origin for YouTube while keeping no-referrer for Bilibili (#557).
        referrerpolicy: embed.provider === "youtube" ? "strict-origin-when-cross-origin" : "no-referrer",
        frameborder: "0",
      });
      inner.append(el("div", { class: "vr-stage-frame is-video" }, iframe));
    }

    const playbackSubs = new Set();
    let playbackRafId = 0;
    const stopPlaybackRaf = () => {
      if (playbackRafId) {
        window.cancelAnimationFrame(playbackRafId);
        playbackRafId = 0;
      }
    };
    const emitPlaybackTime = (vEl, playing) => {
      if (!vEl) return;
      const ms = Math.max(0, Math.round(Number(vEl.currentTime || 0) * 1000));
      for (const cb of playbackSubs) {
        try { cb(ms, Boolean(playing), vEl); } catch {}
      }
    };
    onRegisterCleanup?.(() => {
      stopPlaybackRaf();
      playbackSubs.clear();
    });

    function renderVideoPane() {
      clear(inner);
      stopPlaybackRaf();
      // Cached local MP4 (including YouTube muxed itag=18 audio+video MP4) plays natively offline (#580).
      if (videoSrc) {
        const posterUrl = posterSrc || slides[0]?.src || "";
        const videoEl = el("video", {
          class: "vr-stage-video",
          src: videoSrc,
          poster: posterUrl || undefined,
          controls: true,
          playsinline: true,
          preload: "metadata",
        });
        const tickRaf = () => {
          if (!videoEl.isConnected || videoEl.paused || videoEl.ended) {
            playbackRafId = 0;
            return;
          }
          emitPlaybackTime(videoEl, true);
          playbackRafId = window.requestAnimationFrame(tickRaf);
        };
        videoEl.addEventListener("play", () => {
          emitPlaybackTime(videoEl, true);
          if (!playbackRafId) playbackRafId = window.requestAnimationFrame(tickRaf);
        });
        videoEl.addEventListener("pause", () => {
          stopPlaybackRaf();
          emitPlaybackTime(videoEl, false);
        });
        videoEl.addEventListener("ended", () => {
          stopPlaybackRaf();
          emitPlaybackTime(videoEl, false);
        });
        videoEl.addEventListener("seeked", () => emitPlaybackTime(videoEl, !videoEl.paused && !videoEl.ended));
        videoEl.addEventListener("timeupdate", () => {
          if (!playbackRafId) emitPlaybackTime(videoEl, !videoEl.paused && !videoEl.ended);
        });
        videoEl.addEventListener("error", () => {
          stopPlaybackRaf();
          if (embedInfo) {
            renderVideoFallback("直链已过期，可点击内嵌播放器观看");
          } else {
            renderVideoFallback("平台视频直链已过期或受防盗链限制，请刷新深抓或去原帖观看");
          }
        }, { once: true });
        inner.append(el("div", { class: "vr-stage-frame is-video" }, videoEl));
        return;
      }
      renderVideoFallback();
    }

    function openGalleryLightbox(startIdx) {
      if (!slides.length) return;
      let lbIdx = Math.max(0, Math.min(slides.length - 1, startIdx));
      const lbBrokenText = hasLocalContent
        ? "当前配图原链接已失效 · 可点下方「↻ 重抓」或右上「原帖 ↗」"
        : "该配图原链接已失效 · 可点右侧「深度抓取」或「原帖 ↗」";
      const lbBrokenHint = el("div", {
        class: "hd-img-fallback is-social",
        hidden: true,
        style: { maxWidth: "380px", maxHeight: "190px", margin: "auto" },
      },
        el("span", { class: "hd-img-fallback-ico", "aria-hidden": "true" }, "🖼"),
        el("span", { class: "hd-img-fallback-txt" }, "图片加载失败"),
        el("div", { class: "row", style: { gap: "8px", marginTop: "6px", justifyContent: "center" } },
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            onClick: (ev) => {
              ev.stopPropagation();
              const s = slides[lbIdx];
              if (!s) return;
              const raw = s.fullSrc || s.src || "";
              const sep = raw.includes("?") ? "&" : "?";
              lbBrokenHint.hidden = true;
              lbImg.hidden = false;
              lbImg.src = `${raw}${sep}_r=${Date.now()}`;
            },
          }, "↻ 重试封面"),
          sourceUrl
            ? el("button", { type: "button", class: "btn btn-sm", onClick: (ev) => { ev.stopPropagation(); openURL(sourceUrl); } }, "打开原帖 ↗")
            : null
        )
      );
      const lbImg = el("img", {
        class: "vr-lb-img",
        alt: "",
        "data-local-fallback": "1",
        onLoad: () => {
          lbImg.hidden = false;
          lbBrokenHint.hidden = true;
        },
        onError: () => {
          const cur = slides[lbIdx];
          if (cur?.remoteFallbackSrc && lbImg.dataset.triedFallback !== "1" && lbImg.src !== cur.remoteFallbackSrc) {
            lbImg.dataset.triedFallback = "1";
            lbImg.src = cur.remoteFallbackSrc;
            return;
          }
          lbImg.hidden = true;
          lbBrokenHint.hidden = false;
        },
      });
      const lbCounter = slides.length > 1 ? el("span", { class: "vr-xhs-counter" }) : null;
      const lbPrev = slides.length > 1
        ? el("button", {
            type: "button",
            class: "vr-xhs-nav is-prev",
            "aria-label": "上一张",
            onClick: (e) => { e.stopPropagation(); setLbSlide(lbIdx - 1); },
          }, "‹")
        : null;
      const lbNext = slides.length > 1
        ? el("button", {
            type: "button",
            class: "vr-xhs-nav is-next",
            "aria-label": "下一张",
            onClick: (e) => { e.stopPropagation(); setLbSlide(lbIdx + 1); },
          }, "›")
        : null;
      const lbCpBtn = el("button", {
        type: "button",
        class: "btn btn-sm vr-stage-share-btn",
        title: "复制当前大图到剪贴板，去微信按 Ctrl+V / Cmd+V 发送",
        onClick: () => {
          const s = slides[lbIdx];
          if (!s) return;
          void copyMediaToWeChat({
            kind: "image",
            path: s.localPath || "",
            url: s.remoteUrl || s.fullSrc || s.src || "",
            title: title || "爆款图片",
            buttonEl: lbCpBtn,
          });
        },
      }, "📋 复制图片");
      const lbDragBtn = el("button", {
        type: "button",
        class: "btn btn-sm vr-stage-drag-pill",
        title: "按住拖出即可把大图直接拖入微信聊天窗或桌面",
      }, "⋮⋮ 拖到微信");
      const getLbTarget = () => {
        const s = slides[lbIdx];
        if (!s) return {};
        return {
          kind: "image",
          path: s.localPath || "",
          url: s.remoteUrl || s.fullSrc || s.src || "",
          title: title || "爆款图片",
        };
      };
      bindNativeMediaDrag(lbDragBtn, getLbTarget, { onRegisterCleanup });
      bindNativeMediaDrag(lbImg, getLbTarget, { onRegisterCleanup });

      const lbShareBar = el("div", { class: "vr-lb-share-bar" }, lbCpBtn, lbDragBtn);
      const stage = el("div", { class: "vr-lb-stage" }, lbImg, lbBrokenHint, lbCounter, lbPrev, lbNext, lbShareBar);

      function setLbSlide(nextIdx) {
        if (nextIdx < 0 || nextIdx >= slides.length) return;
        lbIdx = nextIdx;
        const s = slides[lbIdx];
        lbBrokenHint.hidden = true;
        lbImg.hidden = false;
        lbImg.dataset.triedFallback = "";
        lbImg.src = s.fullSrc || s.src;
        lbImg.alt = `原图 ${lbIdx + 1}`;
        if (lbCounter) lbCounter.textContent = `${lbIdx + 1} / ${slides.length}`;
        if (lbPrev) lbPrev.hidden = lbIdx === 0;
        if (lbNext) lbNext.hidden = lbIdx === slides.length - 1;
        inner._stepSlide?.(lbIdx - curIdx);
      }

      const onLbKey = (e) => {
        if (!stage.isConnected || slides.length <= 1) return;
        if (e.key === "ArrowLeft") { e.preventDefault(); e.stopPropagation(); setLbSlide(lbIdx - 1); }
        else if (e.key === "ArrowRight") { e.preventDefault(); e.stopPropagation(); setLbSlide(lbIdx + 1); }
      };
      window.addEventListener("keydown", onLbKey, true);
      setLbSlide(lbIdx);
      showStackedModal(slides.length > 1 ? `图片预览（${lbIdx + 1}/${slides.length}）` : "图片预览", stage, [], {
        className: "modal-viral-lightbox",
        hideFooter: true,
        onClose: () => window.removeEventListener("keydown", onLbKey, true),
      });
    }

    function renderGalleryPane() {
      clear(inner);
      if (!hasGallery) {
        inner.append(el("div", { class: "vr-stage-empty muted" }, "暂无配图"));
        return;
      }

      const frame = el("div", { class: "vr-xhs-stage" });
      let stageRetryCount = 0;
      const stageBrokenHint = el("div", {
        class: "hd-img-fallback is-social",
        hidden: true,
        style: { position: "absolute", inset: "16px", width: "auto", height: "auto" },
      },
        el("span", { class: "hd-img-fallback-ico", "aria-hidden": "true" }, "🖼"),
        el("span", { class: "hd-img-fallback-txt" }, isVault ? "图片加载失败" : "图片加载失败 · 可点击重试或打开原帖"),
        el("div", { class: "row", style: { gap: "8px", marginTop: "6px", justifyContent: "center" } },
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            onClick: (ev) => {
              ev.stopPropagation();
              const cur = slides[curIdx];
              if (!cur || !cur.src) return;
              stageRetryCount++;
              const sep = cur.src.includes("?") ? "&" : "?";
              stageBrokenHint.hidden = true;
              mainImg.style.visibility = "";
              mainImg.src = `${cur.src}${sep}_r=${Date.now()}_${stageRetryCount}`;
            },
          }, "↻ 重试封面"),
          sourceUrl
            ? el("button", {
                type: "button",
                class: "btn btn-sm",
                onClick: (ev) => { ev.stopPropagation(); openURL(sourceUrl); },
              }, "打开原帖 ↗")
            : null
        )
      );
      const mainImg = el("img", {
        class: "vr-xhs-img",
        alt: `配图 ${curIdx + 1}`,
        title: "点击查看大图 · 按住可直接拖入微信",
        "data-local-fallback": "1",
        onLoad: (e) => {
          e.currentTarget.style.visibility = "";
          stageBrokenHint.hidden = true;
        },
        onError: (e) => {
          const cur = slides[curIdx];
          if (cur?.remoteFallbackSrc && mainImg.dataset.triedFallback !== "1" && mainImg.src !== cur.remoteFallbackSrc) {
            mainImg.dataset.triedFallback = "1";
            mainImg.src = cur.remoteFallbackSrc;
            return;
          }
          e.currentTarget.style.visibility = "hidden";
          stageBrokenHint.hidden = false;
        },
        onClick: (e) => {
          e.stopPropagation();
          if (Date.now() - (mainImg._lastMediaDragAt || 0) < 400) return;
          openGalleryLightbox(curIdx);
        },
      });
      bindNativeMediaDrag(mainImg, () => {
        const cur = slides[curIdx];
        if (!cur) return {};
        return {
          kind: "image",
          path: cur.localPath || "",
          url: cur.remoteUrl || cur.fullSrc || cur.src || "",
          title: title || "爆款图片",
        };
      }, { onRegisterCleanup });
      frame.append(mainImg, stageBrokenHint);

      let counterPill = null;
      let prevBtn = null;
      let nextBtn = null;
      let dotsRow = null;
      let thumbsRow = null;

      if (slides.length > 1) {
        counterPill = el("span", { class: "vr-xhs-counter" });
        prevBtn = el("button", {
          type: "button",
          class: "vr-xhs-nav is-prev",
          "aria-label": "上一张",
          onClick: (e) => { e.stopPropagation(); setSlide(curIdx - 1); },
        }, "‹");
        nextBtn = el("button", {
          type: "button",
          class: "vr-xhs-nav is-next",
          "aria-label": "下一张",
          onClick: (e) => { e.stopPropagation(); setSlide(curIdx + 1); },
        }, "›");
        dotsRow = el("div", { class: "vr-xhs-dots" },
          ...slides.map((_, i) => el("button", {
            type: "button",
            class: "vr-xhs-dot",
            "aria-label": `第 ${i + 1} 张`,
            onClick: (e) => { e.stopPropagation(); setSlide(i); },
          }))
        );
        frame.append(counterPill, prevBtn, nextBtn, dotsRow);

        thumbsRow = el("div", { class: "vr-xhs-thumbs" },
          ...slides.map((s, i) => el("button", {
            type: "button",
            class: "vr-xhs-thumb",
            title: `第 ${i + 1} 张`,
            onClick: () => setSlide(i),
          }, el("img", {
            src: s.thumbSrc || s.src,
            alt: "",
            loading: "lazy",
            "data-local-fallback": "1",
            onLoad: (ev) => {
              ev.currentTarget.style.display = "";
              ev.currentTarget.closest(".vr-xhs-thumb")?.classList.remove("is-broken");
            },
            onError: (ev) => {
              const imgNode = ev.currentTarget;
              if (s.remoteFallbackSrc && imgNode.dataset.triedFallback !== "1" && imgNode.src !== s.remoteFallbackSrc) {
                imgNode.dataset.triedFallback = "1";
                imgNode.src = s.remoteFallbackSrc;
                return;
              }
              imgNode.style.display = "none";
              imgNode.closest(".vr-xhs-thumb")?.classList.add("is-broken");
            },
          })))
        );
      }

      // Support smooth wheel horizontal / trackpad swipe on the stage.
      let wheelLock = 0;
      frame.addEventListener("wheel", (e) => {
        if (slides.length <= 1) return;
        const absX = Math.abs(e.deltaX);
        const absY = Math.abs(e.deltaY);
        if (absX > 24 && absX > absY) {
          e.preventDefault();
          const now = Date.now();
          if (now - wheelLock < 260) return;
          wheelLock = now;
          setSlide(curIdx + (e.deltaX > 0 ? 1 : -1));
        }
      }, { passive: false });

      inner.append(frame);
      if (thumbsRow) inner.append(thumbsRow);

      function setSlide(nextIdx) {
        if (nextIdx < 0 || nextIdx >= slides.length) return;
        curIdx = nextIdx;
        const cur = slides[curIdx];
        stageBrokenHint.hidden = true;
        mainImg.style.visibility = "";
        mainImg.dataset.triedFallback = "";
        mainImg.src = cur.src;
        mainImg.alt = `配图 ${curIdx + 1}`;
        if (counterPill) counterPill.textContent = `${curIdx + 1} / ${slides.length}`;
        if (prevBtn) prevBtn.hidden = curIdx === 0;
        if (nextBtn) nextBtn.hidden = curIdx === slides.length - 1;
        if (dotsRow) {
          Array.from(dotsRow.children).forEach((d, i) => d.classList.toggle("is-active", i === curIdx));
        }
        if (thumbsRow) {
          const items = Array.from(thumbsRow.children);
          items.forEach((t, i) => t.classList.toggle("is-active", i === curIdx));
          items[curIdx]?.scrollIntoView?.({ behavior: "smooth", block: "nearest", inline: "center" });
        }
        syncShareBar();
      }
      setSlide(curIdx);

      // Expose slide stepper for keyboard arrows.
      inner._stepSlide = (delta) => setSlide(curIdx + delta);
    }

    function paint() {
      syncModeButtons();
      if (mode === "video") renderVideoPane();
      else renderGalleryPane();
      syncShareBar();
    }

    const onKeyDown = (e) => {
      if (!host.isConnected || mode !== "gallery" || slides.length <= 1) return;
      const tag = (document.activeElement?.tagName || "").toLowerCase();
      if (tag === "input" || tag === "textarea" || tag === "select" || document.activeElement?.isContentEditable) return;
      if (e.key === "ArrowLeft") {
        e.preventDefault();
        inner._stepSlide?.(-1);
      } else if (e.key === "ArrowRight") {
        e.preventDefault();
        inner._stepSlide?.(1);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    onRegisterCleanup?.(() => window.removeEventListener("keydown", onKeyDown));

    paint();
    host.seekTo = (seconds) => {
      const targetSec = Math.max(0, Number(seconds || 0));
      if (mode !== "video" && hasVideoSurface) {
        mode = "video";
        paint();
      }
      const vEl = inner.querySelector("video.vr-stage-video");
      if (vEl) {
        try {
          vEl.currentTime = targetSec;
          const p = vEl.play();
          if (p && typeof p.catch === "function") p.catch(() => {});
          emitPlaybackTime(vEl, true);
          return true;
        } catch {}
      }
      return false;
    };
    host.subscribePlaybackTime = (cb) => {
      if (typeof cb !== "function") return () => {};
      playbackSubs.add(cb);
      const vEl = inner.querySelector("video.vr-stage-video");
      if (vEl) {
        try { cb(Math.max(0, Math.round(Number(vEl.currentTime || 0) * 1000)), !vEl.paused && !vEl.ended, vEl); } catch {}
      }
      return () => playbackSubs.delete(cb);
    };
    return host;
  }

  function buildRadarPostsQuery(offset) {
    const qs = new URLSearchParams();
    if (state.radarPlatform && state.radarPlatform !== "all") qs.set("platform", state.radarPlatform);
    if (state.radarAccountId) qs.set("accountId", state.radarAccountId);
    if (state.radarGroup) qs.set("group", state.radarGroup);
    if (state.radarOnlyToday) qs.set("timeRange", "24h");
    else if (state.radarTimeRange) qs.set("timeRange", state.radarTimeRange);
    if (state.radarOnlyUnread) qs.set("onlyUnread", "1");
    if (state.radarOnlyOutliers) qs.set("onlyOutliers", "1");
    if (state.radarOnlyRising) qs.set("onlyRising", "1");
    if (state.radarOnlyIgnored) qs.set("onlyIgnored", "1");
    if (state.radarContentType) qs.set("contentType", state.radarContentType);
    if (state.radarHasFullText) qs.set("hasFullText", "1");
    if (state.radarUnsaved) qs.set("unsaved", "1");
    if (state.radarSort) qs.set("sort", state.radarSort);
    if (state.radarQ.trim()) qs.set("q", state.radarQ.trim());
    qs.set("offset", String(offset));
    qs.set("limit", String(RADAR_BATCH_SIZE));
    return qs.toString();
  }

  async function loadRadarPosts(append = false) {
    if (state.radarLoading && append) return;
    const seq = ++state.radarLoadSeq;
    const offset = append ? state.radarPosts.length : 0;
    state.radarLoading = true;
    if (append && currentSentinelEl) {
      currentSentinelEl.textContent = "正在加载更多动态…";
    }
    try {
      const queryStr = buildRadarPostsQuery(offset);
      const res = await api("GET", `/api/viral/radar/posts?${queryStr}`);
      if (seq !== state.radarLoadSeq || !viewWrap.isConnected) return;
      const incoming = res.posts || [];
      state.radarTotal = res.total || 0;
      state.radarHasMore = Boolean(res.hasMore);
      state.radarPlatformCounts = res.platformCounts || {};
      state.radarGroupCounts = res.groupCounts || {};
      state.radarAccountCounts = res.accountCounts || {};
      state.radarUnreadTotal = res.unreadTotal || 0;
      state.radarOutlierTotal = res.outlierTotal || 0;
      state.radarRisingTotal = res.risingTotal || 0;
      state.radarIgnoredTotal = res.ignoredTotal || 0;
      if (!append && offset === 0 && !state.radarQ.trim()) {
        saveViralSnap({
          radarPosts: {
            key: queryStr,
            posts: incoming.slice(0, 24),
            total: state.radarTotal,
            hasMore: state.radarHasMore,
            platformCounts: state.radarPlatformCounts,
            groupCounts: state.radarGroupCounts,
            accountCounts: state.radarAccountCounts,
            unreadTotal: state.radarUnreadTotal,
            outlierTotal: state.radarOutlierTotal,
            risingTotal: state.radarRisingTotal,
            ignoredTotal: state.radarIgnoredTotal,
          },
        });
      }
      if (append && state.tab === "radar") {
        const startIdx = state.radarPosts.length;
        state.radarPosts = state.radarPosts.concat(incoming);
        if (state.viewMode === "grid" && currentMasonryGrid && currentMasonryGrid.isConnected) {
          const frag = document.createDocumentFragment();
          for (const p of incoming) {
            frag.appendChild(renderRadarCard(p));
          }
          currentMasonryGrid.appendChild(frag);
          currentMasonryGrid.relayout?.();
        } else if (state.viewMode === "list" && currentRadarListEl && currentRadarListEl.isConnected) {
          appendBucketedListNodes(
            currentRadarListEl,
            incoming,
            state.radarPosts,
            startIdx,
            (p) => resolveRadarTimeMeta(p).iso,
            renderRadarListRow,
            isRadarTimeSorted()
          );
        } else {
          renderBody();
        }
        updateSentinelText();
      } else {
        state.radarPosts = incoming;
        if (state.tab === "radar") renderBody();
      }
      updateHeader();
    } catch (err) {
      if (append && currentSentinelEl) {
        currentSentinelEl.textContent = `加载失败：${err?.message || "请重试"}`;
      }
    } finally {
      if (seq === state.radarLoadSeq) {
        state.radarLoading = false;
      }
    }
  }

  async function resetAndLoadRadarPosts({ preserveExisting = false } = {}) {
    // A filter change or sync refresh already includes the committed query.
    clearTimeout(radarSearchTimer);
    state.radarLoaded = true;
    if (!preserveExisting) {
      state.radarPosts = [];
      state.radarHasMore = false;
    }
    await loadRadarPosts(false);
  }

  function updateSentinelText() {
    if (!currentSentinelEl) return;
    if (state.radarHasMore) {
      currentSentinelEl.textContent = `已加载 ${state.radarPosts.length} / ${state.radarTotal} 条，向下滚动继续加载…`;
    } else if (state.radarPosts.length > 0) {
      currentSentinelEl.textContent = `已展示全部 ${state.radarPosts.length} 条动态（自动滚动保留近 ${state.settings.retentionDays} 天）`;
    } else {
      currentSentinelEl.textContent = "";
    }
  }

  function updateHeader() {
    clear(tabBar);
    const isDiscoverGroup = state.tab === "radar" || state.tab === "topic" || state.tab === "ranks" || state.tab === "accounts";
    const isVaultGroup = state.tab === "vault" || state.tab === "archive";
    const isEditorGroup = state.tab === "editor";
    if (state.tab === "radar" || state.tab === "topic" || state.tab === "ranks") {
      state._lastDiscoverTab = state.tab;
    }
    if (state.tab === "vault" || state.tab === "archive") {
      state._lastVaultTab = state.tab;
    }

    const mkTopTab = (groupId, targetTab, label, count = 0, isUnreadBadge = false, active = false) =>
      el("button", {
        type: "button",
        role: "tab",
        class: "tab" + (active ? " active" : ""),
        "aria-selected": String(active),
        onClick: () => {
          if (active) return;
          switchTab(targetTab);
        },
      }, label, count > 0 ? el("span", { class: "pp-tab-cnt" + (isUnreadBadge ? " vr-unread-cnt" : "") }, String(count)) : null);

    const unreadCount = state.radarUnreadTotal || state.stats.unreadPosts || 0;
    const accIssueCount = state.accountsIssueCount || state.accounts.filter((a) => isAccountIssueStatus(a.status)).length;
    tabBar.append(
      mkTopTab("discover", state._lastDiscoverTab || "radar", "发现爆款", unreadCount, unreadCount > 0, isDiscoverGroup),
      mkTopTab("vault", state._lastVaultTab || "vault", "我的爆款库", state.vaultTotal, false, isVaultGroup),
      mkTopTab("editor", "editor", "选题决策", topicEditorCtrl.getQueueCount(), false, isEditorGroup)
    );

    clear(subSwitchHost);
    if (isDiscoverGroup) {
      subSwitchHost.hidden = false;
      const segs = el("div", { class: "vr-sub-segs", role: "tablist", "aria-label": "发现爆款通道" },
        ...[
          ["radar", "📡 对标雷达", unreadCount],
          ["topic", "🔎 关键词找爆款", 0],
          ["ranks", "🏆 热门榜单", 0],
        ].map(([id, lbl, cnt]) => {
          const isAct = state.tab === id || (id === "radar" && state.tab === "accounts");
          return el("button", {
            type: "button",
            role: "tab",
            class: "vr-sub-seg" + (isAct ? " is-active" : ""),
            "aria-selected": String(isAct),
            onClick: () => {
              if (state.tab === id) return;
              switchTab(id);
            },
          }, lbl, cnt > 0 ? el("span", { class: "pp-pill-cnt" }, String(cnt)) : null);
        })
      );
      const rightSlot = state.tab === "accounts"
        ? el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => switchTab("radar"),
          }, "← 返回对标雷达")
        : (state.tab === "radar"
            ? el("button", {
                type: "button",
                class: "btn btn-sm",
                title: accIssueCount > 0 ? `${accIssueCount} 个对标号需要关注登录或状态` : "管理对标号分组、平台登录态与我的创作账号",
                onClick: () => switchTab("accounts"),
              },
                "⚙ 对标号与分组",
                accIssueCount > 0 ? el("span", { class: "pp-tab-cnt vr-unread-cnt", style: { marginLeft: "4px" } }, String(accIssueCount)) : null
              )
            : null);
      subSwitchHost.append(...[segs, rightSlot].filter(Boolean));
    } else if (isVaultGroup) {
      subSwitchHost.hidden = false;
      subSwitchHost.append(
        el("div", { class: "vr-sub-segs", role: "tablist", "aria-label": "我的爆款资产来源" },
          ...[
            ["vault", "🔥 本地收藏", state.vaultTotal],
            ["archive", "🗂 历史数据档案", state.archiveCount || 0],
          ].map(([id, lbl, cnt]) => {
            const isAct = state.tab === id;
            return el("button", {
              type: "button",
              role: "tab",
              class: "vr-sub-seg" + (isAct ? " is-active" : ""),
              "aria-selected": String(isAct),
              onClick: () => {
                if (state.tab === id) return;
                switchTab(id);
              },
            }, lbl, cnt > 0 ? el("span", { class: "pp-pill-cnt" }, String(cnt)) : null);
          })
        )
      );
    } else {
      subSwitchHost.hidden = true;
    }

    clear(headActions);
    const sendRadarToTopicEditor = (posts) => {
      const list = Array.isArray(posts) ? posts.slice(0, 50) : [];
      if (!list.length) return toast("当前雷达列表暂无可筛选动态");
      cloudCardCallbacks.onSendToTopicEditor(list.map((p) => ({
        id: p.id,
        title: p.title,
        summary: p.summary || "",
        platform: p.platform,
        sourceUrl: p.sourceUrl || "",
        authorName: p.authorName || "",
        likes: Number(p.metrics?.likes || 0) || 0,
        collects: Number(p.metrics?.collects || 0) || 0,
        views: Number(p.metrics?.views || 0) || 0,
        comments: Number(p.metrics?.comments || 0) || 0,
        outlier: Number(p.outlierRatio || 0) || 0,
      })));
    };
    const sendVaultToTopicEditor = (items) => {
      const list = Array.isArray(items) ? items.slice(0, 50) : [];
      if (!list.length) return toast("我的爆款库还没有可筛选内容");
      cloudCardCallbacks.onSendToTopicEditor(list.map((it) => ({
        id: it.id,
        title: it.title,
        summary: it.summary || "",
        platform: it.platform,
        sourceUrl: it.sourceUrl || "",
        authorName: it.authorName || "",
        likes: Number(it.metrics?.likes || 0) || 0,
        collects: Number(it.metrics?.collects || 0) || 0,
        views: Number(it.metrics?.views || 0) || 0,
        comments: Number(it.metrics?.comments || 0) || 0,
      })));
    };
    if (state.tab === "radar") {
      const hasExtAcc = state.accounts.some((a) => a.engine === "extension");
      const needWarn = !state.stats.workerOnline && hasExtAcc;
      const radarMore = createViralMoreMenu({
        label: "⋯ 更多",
        title: "雷达工具与设置",
        warnDot: needWarn,
        items: [
          {
            label: "🎯 送入选题决策",
            sub: "把当前列表前 50 条送进主编漏斗挑主推",
            onClick: () => sendRadarToTopicEditor(state.radarPosts),
          },
          {
            label: "⚙ 雷达巡检与缓存设置",
            sub: `近 ${state.settings.retentionDays} 天自动保留 · 缓存 ${fmtBytes(state.stats.cacheBytes)}`,
            onClick: () => openRadarSettingsModal(),
          },
          { divider: true },
          {
            label: "🧩 Chrome 灵感捕手配置",
            badge: state.stats.workerOnline ? "在线" : (hasExtAcc ? "待连接" : "可选"),
            badgeWarn: !state.stats.workerOnline && hasExtAcc,
            onClick: () => openClipperSetupModal({}),
          },
        ],
      });
      headActions.append(
        el("button", {
          type: "button",
          class: "btn btn-sm",
          title: "按当前平台立即触发一次巡检",
          onClick: () => triggerRadarSync("", state.radarPlatform),
        }, "↻ 立即巡检"),
        el("button", {
          type: "button",
          class: "btn btn-primary btn-sm",
          onClick: () => openAddAccountsModal({
            initialMode: CLOUD_RADAR_PLATFORM_IDS.has(state.radarPlatform) ? "cloud_search" : "links",
            initialPlatform: CLOUD_RADAR_PLATFORM_IDS.has(state.radarPlatform) ? state.radarPlatform : "wechat_article",
          }),
        }, "＋ 添加对标号"),
        radarMore,
        viewModeSwitcher,
        sizeSwitcher.el
      );
    } else if (state.tab === "topic") {
      headActions.append(
        createViralMoreMenu({
          label: "⋯ 更多",
          title: "历史档案与刷新",
          items: [
            { label: "↻ 刷新当前缓存状态", onClick: () => topicSearchCtrl.refresh(bodyEl) },
            { label: "🗂 查看全部历史数据档案", onClick: () => switchTab("archive") },
          ],
        }),
        viewModeSwitcher,
        sizeSwitcher.el
      );
    } else if (state.tab === "ranks") {
      headActions.append(
        createViralMoreMenu({
          label: "⋯ 更多",
          title: "历史档案与榜单目录刷新",
          items: [
            { label: "↻ 刷新榜单目录", onClick: () => hotRanksCtrl.refresh(bodyEl) },
            { label: "🗂 查看全部历史数据档案", onClick: () => switchTab("archive") },
          ],
        }),
        viewModeSwitcher,
        sizeSwitcher.el
      );
    } else if (state.tab === "accounts") {
      headActions.append(
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => accountsCtrl.refresh(),
        }, "↻ 刷新状态"),
        el("button", {
          type: "button",
          class: "btn btn-primary btn-sm",
          onClick: () => openAddAccountsModal({ initialMode: "links", initialPlatform: "wechat_article" }),
        }, "＋ 添加对标号")
      );
    } else if (state.tab === "archive") {
      headActions.append(
        viewModeSwitcher,
        sizeSwitcher.el
      );
    } else if (state.tab === "editor") {
      headActions.append(
        el("button", {
          type: "button",
          class: "btn btn-sm",
          title: "重新加载主编与历史决策记录",
          onClick: () => void topicEditorCtrl.refresh(),
        }, "↻ 刷新")
      );
    } else {
      const unorgVaultCnt = Number(state.vaultDigestStats?.unorganized || 0);
      const vaultMore = createViralMoreMenu({
        label: "⋯ 更多",
        title: "批量同步、导入与扩展工具",
        items: [
          {
            label: "📥 同步网页收藏夹",
            sub: "导入小红书 / X / B站 / 抖音收藏夹",
            onClick: () => openBookmarkSyncModal({
              workerOnline: Boolean(state.stats?.workerOnline),
              onOpenClipperSetup: () => openClipperSetupModal({}),
              onDone: async () => {
                await Promise.all([loadVault(), loadResurface()]);
                if (state.tab === "vault") renderBody();
              },
            }),
          },
          {
            label: "📷 截图智能识别导入",
            sub: "上传截图 OCR 自动匹配原帖收录",
            onClick: () => openScreenshotImportModal(),
          },
          {
            label: "🎯 送入选题决策",
            sub: "把当前爆款库前 50 条送入主编漏斗",
            onClick: () => sendVaultToTopicEditor(state.vaultItems),
          },
          { divider: true },
          {
            label: "🧩 Chrome 灵感捕手配置",
            badge: state.stats.workerOnline ? "在线" : "配置",
            onClick: () => openClipperSetupModal({}),
          },
        ],
      });
      headActions.append(
        el("button", { type: "button", class: "btn btn-primary btn-sm", onClick: () => openManualAddModal("link") }, "＋ 爆款收录"),
        el("button", {
          type: "button",
          class: "btn btn-sm vr-vault-ai-org-btn",
          title: "AI 批量分析收藏内容，自动归入专题文件夹并提炼可复用价值",
          onClick: () => void openVaultAIOrganizeModal({
            scope: "unorganized",
            onApplied: async () => {
              await Promise.all([loadVault(), loadResurface()]);
              if (state.tab === "vault") renderBody();
            },
          }),
        },
          "✨ AI 整理分类",
          unorgVaultCnt > 0 ? el("span", { class: "vr-vault-ai-org-cnt" }, String(unorgVaultCnt)) : null
        ),
        vaultMore,
        viewModeSwitcher,
        sizeSwitcher.el
      );
    }
    // Single calm top-right status capsule across all #viral sub-views (#915)
    headActions.append(statusCapsule.el);
  }

  async function triggerRadarSync(accountId = "", platform = "all") {
    const matchedAccounts = state.accounts.filter((a) =>
      (accountId ? a.id === accountId : a.enabled) && (platform === "all" || a.platform === platform)
    );
    const cloudMatches = matchedAccounts.filter((a) => a.engine === "cloud");
    const freeMatches = matchedAccounts.filter((a) => a.engine !== "cloud");

    try {
      let ranFree = false;
      if (freeMatches.length > 0 || cloudMatches.length === 0) {
        const res = await api("POST", "/api/viral/radar/sync", { accountId, platform });
        const d = Number(res?.directStarted || 0);
        const e = Number(res?.extQueued || 0);
        if (d === 0 && e === 0 && cloudMatches.length === 0) {
          const hasEnabled = state.accounts.some((a) => a.enabled && (platform === "all" || a.platform === platform));
          toast(hasEnabled
            ? "该平台当前处于风控冷却或配额保护期（点击单个账号的 ↻ 可强制单次重试）"
            : "当前筛选下还没有已启用的对标号");
          return;
        }
        if (d > 0 || e > 0) {
          ranFree = true;
          for (const a of freeMatches) {
            const prev = state.syncActivity.get(a.id);
            if (!prev || prev.stage === "done" || prev.stage === "error") {
              state.syncActivity.set(a.id, {
                stage: "queued",
                stageLabel: a.engine === "direct" ? "已触发直连抓取…" : "已入队，等待 Chrome 捕手接单…",
                progress: 18,
                added: 0,
                finishedAt: 0,
                dismissed: false,
              });
            }
          }
          renderRadarSyncStrip();
          const parts = [];
          if (d > 0) parts.push(`${d} 个直连号（B站/YouTube/RSS）已在后台拉取`);
          if (e > 0) {
            parts.push(
              res?.workerOnline
                ? `${e} 个扩展巡检号（抖音/小红书/X）已派发给 Chrome 灵感捕手静默巡检`
                : `${e} 个扩展巡检号（抖音/小红书/X）已入队，请打开已安装「手绘风灵感捕手」的 Chrome`
            );
          }
          if (parts.length) toast(parts.join("；"));
        }
      }

      if (cloudMatches.length > 0) {
        await openCloudSyncConfirmModal(cloudMatches, {
          openWallet: cloudCardCallbacks.openWallet,
          onSynced: async () => {
            await Promise.all([loadRadarOverview(), refreshViralCloudStatus({ force: true })]);
            if (state.tab === "radar") {
              await resetAndLoadRadarPosts();
            }
          },
        });
      } else if (ranFree) {
        await loadRadarOverview();
        if (state.tab === "radar") renderBody();
      }
    } catch (err) {
      toast(err?.message || "触发巡检失败");
    }
  }

  function renderBody() {
    saveCurrentViewState(false);
    const sh = getScrollHost();
    const keepSameTabScroll = (
      (state.tab === "radar" && radarNav.parentNode === bodyEl) ||
      (state.tab === "vault" && vaultNav.parentNode === bodyEl)
    );
    const savedScrollTop = (keepSameTabScroll && sh) ? sh.scrollTop : null;
    disconnectObservers();
    currentMasonryGrid = null;
    currentRadarListEl = null;
    currentVaultListEl = null;
    if (state.tab === "radar" && radarNav.parentNode === bodyEl) {
      while (radarNav.nextSibling) radarNav.nextSibling.remove();
    } else if (state.tab === "vault" && vaultNav.parentNode === bodyEl) {
      while (vaultNav.nextSibling) vaultNav.nextSibling.remove();
    } else {
      clear(bodyEl);
    }
    if (state.tab === "radar") {
      renderRadarTab();
    } else if (state.tab === "accounts") {
      accountsCtrl.mount(bodyEl);
    } else if (state.tab === "topic") {
      topicSearchCtrl.mount(bodyEl);
    } else if (state.tab === "ranks") {
      hotRanksCtrl.mount(bodyEl);
    } else if (state.tab === "archive") {
      archiveCtrl.mount(bodyEl);
    } else if (state.tab === "editor") {
      const seedPrompt = state.pendingEditorSeedPrompt || navParams.seedPrompt || ctx.params?.seedPrompt || "";
      const autoDecide = Boolean(navParams.autoDecide || state.pendingEditorAutoDecide || ctx.params?.autoDecide);
      const editorId = state.pendingEditorId || navParams.editorId || ctx.params?.editorId || "";
      const mode = String(navParams.mode || ctx.params?.mode || "").trim();
      const rawAutoSources = Array.isArray(navParams.autoSources)
        ? navParams.autoSources
        : (Array.isArray(navParams.sources)
            ? navParams.sources
            : (Array.isArray(ctx.params?.autoSources)
                ? ctx.params.autoSources
                : (Array.isArray(ctx.params?.sources) ? ctx.params.sources : null)));
      const autoSources = rawAutoSources ? rawAutoSources.slice() : undefined;
      const rawCandidates = Array.isArray(navParams.candidates)
        ? navParams.candidates
        : (Array.isArray(ctx.params?.candidates) ? ctx.params.candidates : null);
      const candidates = rawCandidates ? rawCandidates.slice() : undefined;
      const replaceQueue = Boolean(navParams.replaceQueue || ctx.params?.replaceQueue);
      const openFilterFold = navParams.openFilterFold !== undefined
        ? Boolean(navParams.openFilterFold)
        : (ctx.params?.openFilterFold !== undefined ? Boolean(ctx.params.openFilterFold) : undefined);

      state.pendingEditorSeedPrompt = "";
      state.pendingEditorAutoDecide = false;
      state.pendingEditorId = "";
      for (let i = 0; i < editorOneShotKeys.length; i++) {
        const k = editorOneShotKeys[i];
        delete navParams[k];
        if (ctx.params && k in ctx.params) delete ctx.params[k];
      }

      const mountOpts = { seedPrompt, autoDecide, editorId };
      if (mode) mountOpts.mode = mode;
      if (autoSources && autoSources.length) mountOpts.autoSources = autoSources;
      if (candidates && candidates.length) mountOpts.candidates = candidates;
      if (replaceQueue) mountOpts.replaceQueue = true;
      if (openFilterFold !== undefined) mountOpts.openFilterFold = openFilterFold;
      void topicEditorCtrl.mount(bodyEl, mountOpts);
    } else {
      renderVaultTab();
    }
    sizeSwitcher.applyToHost();
    if (savedScrollTop !== null && sh && sh.scrollTop !== savedScrollTop) {
      sh.scrollTop = savedScrollTop;
    }
  }

  // ==================== TAB 1: 对标雷达 (Masonry Waterfall) ====================

  function renderRadarTab() {
    const platTotal = Object.values(state.radarPlatformCounts).reduce((a, b) => a + b, 0);

    // Toolbar shell (Row 1: platforms + search + status; Row 2: 2 ultra-compact high-frequency filter & sort rows)
    radarPlatforms.replaceChildren(
      ...RADAR_PLATFORMS.map((p) => {
        const cnt = p.id === "all" ? platTotal : (state.radarPlatformCounts[p.id] || 0);
        const isAct = state.radarPlatform === p.id;
        return el("button", {
          type: "button",
          role: "tab",
          class: "pp-pack-pill" + (isAct ? " is-active" : ""),
          "aria-selected": String(isAct),
          onClick: () => {
            if (state.radarPlatform === p.id) return;
            state.radarPlatform = p.id;
            state.radarAccountId = "";
            void resetAndLoadRadarPosts();
          },
        }, p.label, cnt > 0 ? el("span", { class: "pp-pill-cnt" }, String(cnt)) : null);
      })
    );

    const hasExtAccounts = state.accounts.some((a) => a.engine === "extension");
    const visibleAccounts = state.radarPlatform === "all"
      ? state.accounts
      : state.accounts.filter((a) => a.platform === state.radarPlatform);
    const problemAccounts = visibleAccounts.filter((a) => isAccountIssueStatus(a.status));

    const activeCreatorPill = state.radarAccountId
      ? el("button", {
          type: "button",
          class: "btn btn-sm vr-creators-btn is-filtered",
          title: "点击取消单博主筛选",
          onClick: () => {
            state.radarAccountId = "";
            void resetAndLoadRadarPosts();
          },
        }, `博主：${(state.accounts.find((a) => a.id === state.radarAccountId)?.name || "已筛选").slice(0, 10)} ×`)
      : null;

    const riskCnt = problemAccounts.filter((a) => a.status === "risk_control").length;
    const loginCnt = problemAccounts.filter((a) => a.status === "needs_login").length;
    const transCnt = problemAccounts.filter((a) => a.status === "transient").length;
    const errCnt = problemAccounts.filter((a) => a.status === "error").length;
    let problemPillLabel = "";
    if (problemAccounts.length) {
      if (riskCnt > 0 && loginCnt === 0 && transCnt === 0 && errCnt === 0) problemPillLabel = `🛡 ${riskCnt} 个触发验证/限流`;
      else if (loginCnt > 0 && riskCnt === 0 && transCnt === 0 && errCnt === 0) problemPillLabel = `🔑 ${loginCnt} 个未登录/游客态`;
      else if (transCnt > 0 && riskCnt === 0 && loginCnt === 0 && errCnt === 0) problemPillLabel = `⏳ ${transCnt} 个暂未就绪/待重试`;
      else problemPillLabel = `⚠ ${problemAccounts.length} 个需处理`;
    }
    const problemPill = problemAccounts.length
      ? el("button", {
          type: "button",
          class: "vr-warn-pill",
          title: `有 ${problemAccounts.length} 个对标号待处理（验证/限流 ${riskCnt} · 未登录 ${loginCnt} · 待重试 ${transCnt} · 异常 ${errCnt}），点击查看`,
          onClick: () => openCreatorsDrawer("problem"),
        }, problemPillLabel)
      : null;

    const workerNeedsSetup = !state.stats.workerOnline && hasExtAccounts;
    const workerPill = workerNeedsSetup
      ? el("button", {
          type: "button",
          class: "vr-worker-pill is-needs-setup",
          title: "点击打开「Chrome 灵感捕手」安装与连接引导（追踪小红书 / 抖音 / X 对标号必需）",
          onClick: () => openClipperSetupModal({}),
        },
          el("span", { class: "vr-worker-dot" }),
          "等待捕手 · 点击连接"
        )
      : null;

    // ── Row 2A: Freshness group (front-and-center) + 1-Click Segmented Sort Pill Bar ──
    const unreadCnt = Math.max(0, Number(state.radarUnreadTotal || 0));
    const unreadToggleBtn = el("button", {
      type: "button",
      class: "vr-fresh-toggle" + (state.radarOnlyUnread ? " is-active" : ""),
      dataset: { radarUnreadToggle: "1" },
      "aria-pressed": String(Boolean(state.radarOnlyUnread)),
      onClick: () => {
        state.radarOnlyUnread = !state.radarOnlyUnread;
        state.radarOnlyIgnored = false;
        void resetAndLoadRadarPosts();
      },
    },
      "✨ 只看未读",
      el("span", {
        class: "vr-unread-pill-cnt",
        dataset: { radarUnreadCnt: "1" },
        hidden: unreadCnt <= 0,
      }, unreadCnt > 0 ? `(${unreadCnt})` : "")
    );

    const todayToggleBtn = el("button", {
      type: "button",
      class: "vr-fresh-toggle is-today" + (state.radarOnlyToday ? " is-active" : ""),
      "aria-pressed": String(Boolean(state.radarOnlyToday)),
      title: "只看近 24 小时内发布或新抓取的动态",
      onClick: () => {
        state.radarOnlyToday = !state.radarOnlyToday;
        state.radarTimeRange = state.radarOnlyToday ? "24h" : "";
        state.radarOnlyIgnored = false;
        void resetAndLoadRadarPosts();
      },
    }, "今日新增");

    const markAllReadBtn = el("button", {
      type: "button",
      class: "vr-mark-read-btn",
      dataset: { radarMarkAllRead: "1" },
      hidden: unreadCnt <= 0,
      title: "将当前范围下的未读动态全部标为已读",
      onClick: async (e) => {
        const btn = e.currentTarget;
        if (btn.disabled) return;
        btn.disabled = true;
        const prevText = btn.textContent;
        btn.textContent = "标记中…";
        try {
          const res = await api("POST", "/api/viral/radar/posts/read", {
            platform: state.radarPlatform === "all" ? "" : state.radarPlatform,
            accountId: state.radarAccountId || "",
          });
          const changed = Number(res?.changed || 0);
          for (const p of state.radarPosts) {
            if (!p.isRead) {
              p.isRead = true;
              applyRadarPostReadDom(p);
            }
          }
          if (state.radarPlatform === "all" && !state.radarAccountId) {
            state.radarUnreadTotal = 0;
            if (state.stats) state.stats.unreadPosts = 0;
          } else {
            state.radarUnreadTotal = Math.max(0, (state.radarUnreadTotal || 0) - changed);
          }
          syncRadarUnreadBadgesLive();
          inkFeedback(changed > 0 ? `已将 ${changed} 条标为已读` : "当前已全部为已读");
          void loadRadarOverview();
          if (state.radarOnlyUnread) {
            await resetAndLoadRadarPosts();
          }
        } catch (err) {
          toast(err?.message || "标记已读失败");
        } finally {
          btn.disabled = false;
          btn.textContent = prevText;
        }
      },
    }, "✓ 全部已读");

    const freshnessGroup = el("div", { class: "vr-ctrl-group is-freshness", role: "group", "aria-label": "新旧与未读筛选" },
      unreadToggleBtn,
      todayToggleBtn,
      markAllReadBtn
    );

    const activeRadarSort = state.radarSort === "growth" ? "outlier" : (state.radarSort || "");
    const radarSortOptions = [
      { id: "", label: "最新", title: "按发布/抓取时间从新到旧排序" },
      { id: "outlier", label: "爆发", title: "按相对博主常态的爆发倍数从高到低排序" },
      { id: "likes", label: "点赞", title: "按点赞数从高到低排序" },
      { id: "views", label: "阅读", title: "按阅读/播放量从高到低排序" },
      { id: "comments", label: "评论", title: "按评论数从高到低排序" },
    ];
    const sortGroup = el("div", { class: "vr-ctrl-group is-sort" },
      el("span", { class: "vr-ctrl-label" }, "排序"),
      el("div", { class: "vr-seg-group", role: "radiogroup", "aria-label": "对标动态排序" },
        ...radarSortOptions.map((opt) => {
          const isAct = activeRadarSort === opt.id;
          return el("button", {
            type: "button",
            role: "radio",
            class: "vr-seg-btn" + (isAct ? " is-active" : ""),
            "aria-checked": String(isAct),
            title: opt.title,
            onClick: () => {
              if (state.radarSort === opt.id) return;
              state.radarSort = opt.id;
              void resetAndLoadRadarPosts();
            },
          }, opt.label);
        })
      )
    );

    // ── Row 2B: Type segmented pills + Signal pills + Group + Active summary/Reset ──
    const radarTypeOptions = [
      { id: "", label: "全部" },
      { id: "image", label: "图文" },
      { id: "video", label: "视频" },
      { id: "article", label: "长文" },
    ];
    const typeSegGroup = el("div", { class: "vr-seg-group", role: "radiogroup", "aria-label": "按内容类型筛选" },
      ...radarTypeOptions.map((opt) => {
        const isAct = (state.radarContentType || "") === opt.id;
        return el("button", {
          type: "button",
          role: "radio",
          class: "vr-seg-btn" + (isAct ? " is-active" : ""),
          "aria-checked": String(isAct),
          onClick: () => {
            if ((state.radarContentType || "") === opt.id) return;
            state.radarContentType = opt.id;
            state.radarOnlyIgnored = false;
            void resetAndLoadRadarPosts();
          },
        }, opt.label);
      })
    );

    const signalPills = el("div", { class: "vr-ctrl-group is-signals" });
    const addSignalChip = (label, active, onClick, extraCls = "") => {
      signalPills.appendChild(el("button", {
        type: "button",
        class: "pp-filter-chip" + (active ? " is-active" : "") + (extraCls ? " " + extraCls : ""),
        "aria-pressed": String(Boolean(active)),
        onClick,
      }, label));
    };
    addSignalChip(
      state.radarOutlierTotal > 0 ? `🔥 高爆发 ${state.radarOutlierTotal}` : "🔥 高爆发",
      state.radarOnlyOutliers,
      () => {
        state.radarOnlyOutliers = !state.radarOnlyOutliers;
        state.radarOnlyIgnored = false;
        void resetAndLoadRadarPosts();
      },
      "is-fav"
    );
    if (state.radarRisingTotal > 0 || state.radarOnlyRising) {
      addSignalChip(
        state.radarRisingTotal > 0 ? `📈 起量 ${state.radarRisingTotal}` : "📈 起量",
        state.radarOnlyRising,
        () => {
          state.radarOnlyRising = !state.radarOnlyRising;
          state.radarOnlyIgnored = false;
          void resetAndLoadRadarPosts();
        },
        "is-rise"
      );
    }
    addSignalChip("✓ 已深抓", state.radarHasFullText, () => {
      state.radarHasFullText = !state.radarHasFullText;
      state.radarOnlyIgnored = false;
      void resetAndLoadRadarPosts();
    });
    addSignalChip("☆ 未收藏", state.radarUnsaved, () => {
      state.radarUnsaved = !state.radarUnsaved;
      state.radarOnlyIgnored = false;
      void resetAndLoadRadarPosts();
    });
    if (state.radarIgnoredTotal > 0 || state.radarOnlyIgnored) {
      addSignalChip(`🙈 已忽略 ${state.radarIgnoredTotal || ""}`.trim(), state.radarOnlyIgnored, () => {
        const next = !state.radarOnlyIgnored;
        state.radarOnlyIgnored = next;
        if (next) {
          state.radarOnlyUnread = false;
          state.radarOnlyOutliers = false;
          state.radarOnlyRising = false;
        }
        void resetAndLoadRadarPosts();
      }, "is-muted");
    }

    // Always-visible Radar track grouping + AI auto-group entry (#926, HP-001)
    const groups = Object.entries(state.radarGroupCounts).sort((a, b) => b[1] - a[1]);
    const triggerRadarAIGroup = () => void openRadarAIGroupModal({
      onApplied: async () => {
        await Promise.all([loadRadarOverview(), resetAndLoadRadarPosts()]);
        if (state.radarGroup && !state.radarGroupCounts[state.radarGroup]) {
          state.radarGroup = "";
          await resetAndLoadRadarPosts();
        }
      },
    });
    let radarGroupControl = null;
    if (groups.length === 0) {
      radarGroupControl = el("div", { class: "vr-group-chips", role: "group", "aria-label": "赛道分组" },
        el("button", {
          type: "button",
          class: "pp-filter-chip vr-group-ai-btn",
          title: "让 AI 根据对标号近期内容自动归类赛道分组",
          onClick: triggerRadarAIGroup,
        }, "🏷 赛道分组 · ✨ AI 自动分组")
      );
    } else if (groups.length <= 5) {
      radarGroupControl = el("div", { class: "vr-group-chips", role: "group", "aria-label": "按赛道分组筛选" },
        el("span", { class: "vr-ctrl-label vr-group-label" }, "🏷 赛道"),
        ...groups.map(([g, cnt]) => el("button", {
          type: "button",
          class: "pp-filter-chip vr-group-chip" + (state.radarGroup === g ? " is-active" : ""),
          "aria-pressed": String(state.radarGroup === g),
          onClick: () => {
            const nextGroup = state.radarGroup === g ? "" : g;
            state.radarGroup = nextGroup;
            if (nextGroup && state.radarAccountId) {
              const curAcc = state.accounts.find((a) => a.id === state.radarAccountId);
              if (curAcc && (curAcc.group || "") !== nextGroup) state.radarAccountId = "";
            }
            void resetAndLoadRadarPosts();
          },
        }, `${g} ${cnt}`)),
        el("button", {
          type: "button",
          class: "pp-filter-chip vr-group-ai-btn",
          title: "用 AI 自动整理对标号赛道分组",
          onClick: triggerRadarAIGroup,
        }, "✨ AI 分组"),
        el("button", {
          type: "button",
          class: "vr-group-manage-btn",
          title: "管理对标号分组",
          "aria-label": "管理对标号分组",
          onClick: () => switchTab("accounts"),
        }, "⚙")
      );
    } else {
      const popWrap = el("div", { class: "vr-group-pop-wrap" });
      const popMenu = el("div", { class: "vr-group-popover", hidden: true });
      let gQuery = "";
      let gComposing = false;
      const popList = el("div", { class: "vr-group-pop-list" });
      let triggerBtn = null;
      const onOutside = (ev) => {
        if (!popWrap.contains(ev.target)) closePopover();
      };
      const onPopKey = (ev) => {
        if (ev.isComposing || ev.keyCode === 229) return;
        if (ev.key === "Escape") closePopover();
      };
      const closePopover = () => {
        popMenu.hidden = true;
        if (triggerBtn) triggerBtn.setAttribute("aria-expanded", "false");
        document.removeEventListener("pointerdown", onOutside, true);
        document.removeEventListener("keydown", onPopKey, true);
      };
      const paintGroupItems = () => {
        clear(popList);
        const qLow = gQuery.trim().toLowerCase();
        const filtered = qLow ? groups.filter(([g]) => g.toLowerCase().includes(qLow)) : groups;
        popList.append(
          el("button", {
            type: "button",
            class: "vr-group-pop-item" + (!state.radarGroup ? " is-active" : ""),
            onClick: () => {
              state.radarGroup = "";
              closePopover();
              void resetAndLoadRadarPosts();
            },
          }, el("span", null, "全部赛道分组"), el("span", { class: "muted" }, String(groups.length))),
          ...filtered.map(([g, cnt]) => el("button", {
            type: "button",
            class: "vr-group-pop-item" + (state.radarGroup === g ? " is-active" : ""),
            onClick: () => {
              const nextGroup = state.radarGroup === g ? "" : g;
              state.radarGroup = nextGroup;
              if (nextGroup && state.radarAccountId) {
                const curAcc = state.accounts.find((a) => a.id === state.radarAccountId);
                if (curAcc && (curAcc.group || "") !== nextGroup) state.radarAccountId = "";
              }
              closePopover();
              void resetAndLoadRadarPosts();
            },
          }, el("span", null, g), el("span", { class: "muted" }, String(cnt))))
        );
        if (!filtered.length) {
          popList.append(el("div", { class: "muted", style: { padding: "8px 10px", fontSize: "12px" } }, "无匹配分组"));
        }
      };
      const popSearch = el("input", {
        type: "search",
        class: "input vr-group-pop-search",
        placeholder: "搜索赛道分组…",
        onCompositionStart: () => { gComposing = true; },
        onCompositionEnd: (ev) => { gComposing = false; gQuery = ev.target.value; paintGroupItems(); },
        onInput: (ev) => { if (!gComposing && !ev.isComposing && ev.keyCode !== 229) { gQuery = ev.target.value; paintGroupItems(); } },
      });
      const popFoot = el("div", { class: "vr-group-pop-foot" },
        el("button", {
          type: "button",
          class: "vr-group-pop-foot-btn is-ai",
          onClick: () => {
            closePopover();
            triggerRadarAIGroup();
          },
        }, "✨ AI 一键自动分组"),
        el("button", {
          type: "button",
          class: "vr-group-pop-foot-btn",
          onClick: () => {
            closePopover();
            switchTab("accounts");
          },
        }, "⚙ 管理对标号分组")
      );
      popMenu.append(popSearch, popList, popFoot);
      const groupLabel = state.radarGroup
        ? `🏷 赛道：${state.radarGroup.length > 10 ? state.radarGroup.slice(0, 10) + "…" : state.radarGroup} ▾`
        : `🏷 赛道分组 (${groups.length}) ▾`;
      triggerBtn = el("button", {
        type: "button",
        class: "btn btn-sm vr-group-pop-btn" + (state.radarGroup ? " is-active" : ""),
        "aria-expanded": "false",
        onClick: (e) => {
          e.stopPropagation();
          const opening = popMenu.hidden;
          if (!opening) {
            closePopover();
            return;
          }
          popMenu.hidden = false;
          triggerBtn.setAttribute("aria-expanded", "true");
          paintGroupItems();
          requestAnimationFrame(() => popSearch.focus({ preventScroll: true }));
          document.addEventListener("pointerdown", onOutside, true);
          document.addEventListener("keydown", onPopKey, true);
        },
      }, groupLabel);
      popWrap.append(triggerBtn, popMenu);
      radarGroupControl = popWrap;
    }

    // Searchable Benchmark Account Picker in Radar Toolbar (#937, HP-001, HP-003 targeted refresh)
    const radarAccountControl = el("span", { class: "vr-acc-slot" });
    const buildRadarAccountPicker = () => {
      const existingOpenPop = radarAccountControl.querySelector(".vr-acc-popover:not([hidden])");
      if (existingOpenPop) return; // Don't clobber an open search popover on background overview ticks
      const accPostCount = (acc) => {
        if (!acc) return 0;
        if (Object.prototype.hasOwnProperty.call(state.radarAccountCounts || {}, acc.id)) {
          return Number(state.radarAccountCounts[acc.id] || 0);
        }
        return Number(acc.postCount || 0);
      };
      const curVisibleAccounts = state.radarPlatform === "all"
        ? state.accounts
        : state.accounts.filter((a) => a.platform === state.radarPlatform);
      const scopedAccounts = curVisibleAccounts
        .filter((a) => !state.radarGroup || (a.group || "") === state.radarGroup || a.id === state.radarAccountId)
        .slice()
        .sort((a, b) => {
          const diff = accPostCount(b) - accPostCount(a);
          if (diff !== 0) return diff;
          return String(a.name || a.platformUserID || "").localeCompare(String(b.name || b.platformUserID || ""), "zh-Hans-CN");
        });
      if (state.accounts.length === 0) {
        radarAccountControl.replaceChildren(el("button", {
          type: "button",
          class: "btn btn-sm vr-group-pop-btn vr-acc-pop-btn",
          title: "添加对标账号后可按账号筛选雷达动态",
          onClick: () => switchTab("accounts"),
        }, "👤 添加对标账号"));
        return;
      }
      const accPopWrap = el("div", { class: "vr-group-pop-wrap vr-acc-pop-wrap" });
      const accPopMenu = el("div", { class: "vr-group-popover vr-acc-popover", hidden: true });
      let aQuery = "";
      let aComposing = false;
      const accPopList = el("div", { class: "vr-group-pop-list vr-acc-pop-list" });
      let accTriggerBtn = null;
      const onAccOutside = (ev) => {
        if (!accPopWrap.contains(ev.target)) closeAccPopover();
      };
      const onAccKey = (ev) => {
        if (ev.isComposing || ev.keyCode === 229) return;
        if (ev.key === "Escape") closeAccPopover();
      };
      const closeAccPopover = () => {
        accPopMenu.hidden = true;
        accPopMenu.classList.remove("is-align-right");
        if (accTriggerBtn) accTriggerBtn.setAttribute("aria-expanded", "false");
        document.removeEventListener("pointerdown", onAccOutside, true);
        document.removeEventListener("keydown", onAccKey, true);
      };
      const paintAccountItems = () => {
        clear(accPopList);
        const qLow = aQuery.trim().toLowerCase();
        const filteredAccs = qLow
          ? scopedAccounts.filter((acc) => {
              const pi = platformInfo(acc.platform);
              const hay = `${acc.name || ""} ${acc.platformUserID || ""} ${acc.group || ""} ${pi.label || ""} ${pi.short || ""}`.toLowerCase();
              return hay.includes(qLow);
            })
          : scopedAccounts;
        accPopList.append(
          el("button", {
            type: "button",
            class: "vr-group-pop-item vr-acc-pop-item" + (!state.radarAccountId ? " is-active" : ""),
            onClick: () => {
              state.radarAccountId = "";
              closeAccPopover();
              void resetAndLoadRadarPosts();
            },
          },
            el("span", { class: "vr-acc-pop-name" }, "全部账号"),
            el("span", { class: "vr-acc-pop-cnt muted" }, `${scopedAccounts.length} 个`)
          )
        );
        for (const acc of filteredAccs) {
          const pi = platformInfo(acc.platform);
          const cnt = accPostCount(acc);
          const isAct = state.radarAccountId === acc.id;
          const hasWarn = isAccountIssueStatus(acc.status);
          const displayName = acc.name || acc.platformUserID || "未命名账号";
          const avaNode = acc.avatarUrl
            ? el("img", {
                class: "vr-acc-pop-ava",
                src: viralCoverImg(acc.avatarUrl),
                alt: "",
                "data-local-fallback": "1",
                onError: (ev) => {
                  ev.currentTarget.replaceWith(el("span", { class: `vr-plat-badge is-${pi.tone} vr-acc-pop-badge` }, pi.short));
                },
              })
            : el("span", { class: `vr-plat-badge is-${pi.tone} vr-acc-pop-badge` }, pi.short);
          const metaParts = [];
          if (state.radarPlatform === "all") metaParts.push(pi.short);
          if (acc.group) metaParts.push(acc.group);
          if (hasWarn) metaParts.push(accountShortIssueTag(acc.status) || "需处理");
          accPopList.append(
            el("button", {
              type: "button",
              class: "vr-group-pop-item vr-acc-pop-item" + (isAct ? " is-active" : "") + (hasWarn ? " is-warn" : ""),
              title: `${displayName}${metaParts.length ? " · " + metaParts.join(" · ") : ""}`,
              onClick: () => {
                state.radarAccountId = isAct ? "" : acc.id;
                closeAccPopover();
                void resetAndLoadRadarPosts();
              },
            },
              el("span", { class: "vr-acc-pop-left" },
                avaNode,
                el("span", { class: "vr-acc-pop-main" },
                  el("span", { class: "vr-acc-pop-name" }, displayName),
                  metaParts.length
                    ? el("span", { class: "vr-acc-pop-meta" }, metaParts.join(" · "))
                    : null
                )
              ),
              el("span", { class: "vr-acc-pop-cnt muted" }, String(cnt))
            )
          );
        }
        if (!filteredAccs.length) {
          accPopList.append(el("div", { class: "muted", style: { padding: "8px 10px", fontSize: "12px" } }, "无匹配对标账号"));
        }
      };
      const accSearch = el("input", {
        type: "search",
        class: "input vr-group-pop-search",
        placeholder: "搜索账号名、平台或赛道…",
        onCompositionStart: () => { aComposing = true; },
        onCompositionEnd: (ev) => { aComposing = false; aQuery = ev.target.value; paintAccountItems(); },
        onInput: (ev) => { if (!aComposing && !ev.isComposing && ev.keyCode !== 229) { aQuery = ev.target.value; paintAccountItems(); } },
      });
      const accFoot = el("div", { class: "vr-group-pop-foot is-row" },
        el("button", {
          type: "button",
          class: "vr-group-pop-foot-btn",
          onClick: () => {
            closeAccPopover();
            openCreatorsDrawer("all");
          },
        }, "📋 账号抽屉"),
        el("button", {
          type: "button",
          class: "vr-group-pop-foot-btn",
          onClick: () => {
            closeAccPopover();
            switchTab("accounts");
          },
        }, "⚙ 管理账号")
      );
      accPopMenu.append(accSearch, accPopList, accFoot);
      const selectedAcc = state.radarAccountId ? state.accounts.find((a) => a.id === state.radarAccountId) : null;
      const selName = selectedAcc ? (selectedAcc.name || selectedAcc.platformUserID || "已选账号") : "";
      const accBtnLabel = selectedAcc
        ? `👤 ${selName.length > 10 ? selName.slice(0, 10) + "…" : selName} ▾`
        : `👤 全部账号 (${scopedAccounts.length}) ▾`;
      accTriggerBtn = el("button", {
        type: "button",
        class: "btn btn-sm vr-group-pop-btn vr-acc-pop-btn" + (selectedAcc ? " is-active" : ""),
        title: selectedAcc ? `当前已筛选账号：${selName}（点击切换或重置）` : "按对标账号筛选雷达动态",
        "aria-expanded": "false",
        onClick: (e) => {
          e.stopPropagation();
          const opening = accPopMenu.hidden;
          if (!opening) {
            closeAccPopover();
            return;
          }
          accPopMenu.hidden = false;
          const rect = accTriggerBtn.getBoundingClientRect();
          accPopMenu.classList.toggle("is-align-right", rect.left + 300 > window.innerWidth - 12);
          accTriggerBtn.setAttribute("aria-expanded", "true");
          paintAccountItems();
          requestAnimationFrame(() => accSearch.focus({ preventScroll: true }));
          document.addEventListener("pointerdown", onAccOutside, true);
          document.addEventListener("keydown", onAccKey, true);
        },
      }, accBtnLabel);
      accPopWrap.append(accTriggerBtn, accPopMenu);
      radarAccountControl.replaceChildren(accPopWrap);
    };
    buildRadarAccountPicker();
    refreshRadarAccountControl = () => {
      if (radarAccountControl.isConnected) buildRadarAccountPicker();
    };

    const hasRadarActiveFilter = Boolean(
      state.radarOnlyUnread ||
      state.radarOnlyToday ||
      state.radarTimeRange ||
      state.radarOnlyOutliers ||
      state.radarOnlyRising ||
      state.radarOnlyIgnored ||
      state.radarContentType ||
      state.radarHasFullText ||
      state.radarUnsaved ||
      state.radarGroup ||
      state.radarAccountId ||
      (state.radarPlatform && state.radarPlatform !== "all") ||
      state.radarQ.trim()
    );
    const sendRadarFilteredToEditor = () => {
      if (!state.radarPosts.length) return toast("当前雷达列表暂无可筛选动态");
      cloudCardCallbacks.onSendToTopicEditor(state.radarPosts.slice(0, 50).map((p) => ({
        id: p.id,
        title: p.title,
        summary: p.summary || "",
        platform: p.platform,
        sourceUrl: p.sourceUrl || "",
        authorName: p.authorName || "",
        likes: Number(p.metrics?.likes || 0) || 0,
        collects: Number(p.metrics?.collects || 0) || 0,
        views: Number(p.metrics?.views || 0) || 0,
        comments: Number(p.metrics?.comments || 0) || 0,
        outlier: Number(p.outlierRatio || 0) || 0,
      })));
    };

    const radarResetChip = hasRadarActiveFilter
      ? el("button", {
          type: "button",
          class: "vr-active-reset-chip",
          title: "清空所有筛选与搜索条件",
          onClick: () => {
            state.radarPlatform = "all";
            state.radarAccountId = "";
            state.radarGroup = "";
            state.radarOnlyToday = false;
            state.radarTimeRange = "";
            state.radarOnlyUnread = false;
            state.radarOnlyOutliers = false;
            state.radarOnlyRising = false;
            state.radarOnlyIgnored = false;
            state.radarContentType = "";
            state.radarHasFullText = false;
            state.radarUnsaved = false;
            state.radarQ = "";
            if (!radarComposing) radarSearch.value = "";
            void resetAndLoadRadarPosts();
          },
        },
          el("span", { class: "vr-active-hit-cnt" }, `命中 ${state.radarTotal} 条`),
          el("span", { class: "vr-active-reset-x" }, "· × 重置")
        )
      : null;

    const filterDock = el("div", { class: "vr-filter-dock" },
      el("div", { class: "vr-filter-subrow" },
        freshnessGroup,
        sortGroup
      ),
      el("div", { class: "vr-filter-subrow" },
        el("div", { class: "vr-ctrl-group" },
          typeSegGroup,
          el("span", { class: "vr-bar-sep", "aria-hidden": "true" }),
          signalPills,
          el("span", { class: "vr-bar-sep", "aria-hidden": "true" }),
          radarGroupControl,
          radarAccountControl
        ),
        el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
          state.radarPosts.length > 0
            ? el("button", {
                type: "button",
                class: "btn btn-sm btn-accent-soft",
                title: `将当前列表前 ${Math.min(50, state.radarPosts.length)} 条动态送入「选题决策」漏斗筛出今日主推`,
                onClick: sendRadarFilteredToEditor,
              }, "🎯 送入选题决策")
            : null,
          radarResetChip
        )
      )
    );

    radarActions.replaceChildren(...[problemPill, activeCreatorPill, workerPill].filter(Boolean));
    radarFilters.replaceChildren(filterDock);
    if (radarNav.parentNode !== bodyEl) bodyEl.appendChild(radarNav);

    // Live Account Sync Dock + Independent Single-Post Deep-Fetch Strip
    radarSyncStripHost = el("div", { class: "vr-sync-strip col" });
    bodyEl.appendChild(radarSyncStripHost);
    renderRadarSyncStrip();

    deepFetchStripHost = el("div", { class: "vr-backfill-strip col" });
    bodyEl.appendChild(deepFetchStripHost);
    renderDeepFetchStrip();

    // Multi-platform anti-risk circuit-breaker banners (shown only for platforms currently paused)
    const pGuards = state.stats?.platformGuards || {};
    const pausedGuards = GUARD_PLATFORM_META
      .map((meta) => ({ meta, g: pGuards[meta.id] }))
      .filter(({ meta, g }) => g?.pausedUntil && (state.radarPlatform === "all" || state.radarPlatform === meta.id));
    for (const { meta, g } of pausedGuards) {
      const isRisk = !g.pauseKind || g.pauseKind === "risk_control";
      bodyEl.appendChild(
        el("div", { class: "vr-active-creator-bar is-warn" },
          el("div", { class: "col", style: { gap: "2px", minWidth: 0 } },
            el("strong", { style: { fontSize: "13px", color: "var(--accent)" } },
              isRisk
                ? `🛡 ${meta.label}触发验证/限流，已暂停后台巡检（预计 ${fmtDateShort(g.pausedUntil)} 恢复）`
                : `🛡 ${meta.label}已自动暂停休息（预计 ${fmtDateShort(g.pausedUntil)} 恢复）`
            ),
            el("span", { class: "muted", style: { fontSize: "12px" } },
              g.pauseReason || (isRisk
                ? `检测到 ${meta.label} 安全验证或频率限制，请在 Chrome 正常浏览过一次验证后再恢复（并非未登录）。`
                : `已自动停止后台巡检以保护账号安全，可先在 Chrome 正常浏览后再恢复。`)
            )
          ),
          el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
            meta.openUrl
              ? el("button", { type: "button", class: "btn btn-sm", onClick: () => openURL(meta.openUrl) }, `打开 ${meta.label} ↗`)
              : null,
            el("button", {
              type: "button",
              class: "btn btn-sm btn-primary",
              onClick: async () => {
                await api("POST", "/api/viral/radar/guard/resume", { platform: meta.id });
                pulseAnchor();
                await loadRadarOverview();
                renderBody();
              },
            }, "恢复巡检")
          )
        )
      );
    }

    // Empty onboarding state when user hasn't added any benchmark creator yet
    if (!state.accounts.length) {
      bodyEl.append(
        el("div", { class: "vr-empty card" },
          el("div", { style: { fontSize: "30px", lineHeight: 1 } }, "📡"),
          el("strong", { style: { fontSize: "16px" } }, "搭建你的垂直赛道对标号跟踪雷达"),
          el("p", { class: "muted", style: { maxWidth: "560px", textAlign: "center", lineHeight: "1.7", margin: "4px 0 12px", fontSize: "13px" } },
            "不用等添加对标号，先去热门榜单或关键词找爆款即可获得灵感；添加对标博主后则可自动跟踪新作动态，并标出超过常态表现 2× 以上的爆款。"
          ),
          el("div", { class: "row", style: { gap: "10px", flexWrap: "wrap", justifyContent: "center" } },
            el("button", { type: "button", class: "btn btn-primary", onClick: () => openAddAccountsModal() }, "＋ 批量添加对标号"),
            el("button", { type: "button", class: "btn", onClick: () => switchTab("ranks") }, "🏆 先逛热门榜单"),
            el("button", { type: "button", class: "btn", onClick: () => switchTab("topic") }, "🔎 关键词找爆款"),
            el("button", { type: "button", class: "btn", onClick: () => openClipperSetupModal({}) }, "🧩 安装采集扩展"),
            el("button", { type: "button", class: "btn", onClick: () => openRadarSettingsModal() }, "⚙ 查看巡检与历史清理规则")
          )
        )
      );
      return;
    }

    // Focused single-creator context bar (only shown when user drills into one creator)
    if (state.radarAccountId) {
      const selAcc = state.accounts.find((a) => a.id === state.radarAccountId);
      if (selAcc) {
        const pInfo = platformInfo(selAcc.platform);
        const hasWarn = isAccountIssueStatus(selAcc.status);
        bodyEl.appendChild(
          el("div", { class: "vr-active-creator-bar" + (hasWarn ? " is-warn" : "") },
            el("div", { class: "row", style: { gap: "10px", alignItems: "center", minWidth: 0, flexWrap: "wrap" } },
              selAcc.avatarUrl
                ? el("img", {
                    class: "vr-creator-ava",
                    style: { width: "28px", height: "28px" },
                    src: viralCoverImg(selAcc.avatarUrl),
                    alt: "",
                    "data-local-fallback": "1",
                    onError: (ev) => {
                      ev.currentTarget.replaceWith(el("span", { class: `vr-plat-badge is-${pInfo.tone}`, style: { position: "static" } }, pInfo.short));
                    },
                  })
                : el("span", { class: `vr-plat-badge is-${pInfo.tone}`, style: { position: "static" } }, pInfo.short),
              el("div", { class: "col", style: { gap: "2px", minWidth: 0 } },
                el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
                  el("strong", { style: { fontSize: "13.5px" } }, selAcc.name || selAcc.platformUserID),
                  el("span", { class: `vr-plat-badge is-${pInfo.tone}`, style: { position: "static" } }, pInfo.short),
                  selAcc.group ? el("span", { class: "vr-metric-chip" }, selAcc.group) : null,
                  selAcc.followers > 0 ? el("span", { class: "muted", style: { fontSize: "12px" } }, `${fmtCount(selAcc.followers)} 粉`) : null,
                  el("span", { class: "muted", style: { fontSize: "12px" } }, `· ${selAcc.postCount || 0} 条 · ${accountStatusText(selAcc)}`)
                ),
                hasWarn ? el("span", { style: { fontSize: "12px", color: selAcc.status === "transient" ? "var(--ink-muted)" : "var(--accent)" } }, accountIssueHint(selAcc)) : null
              )
            ),
            el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
              el("button", { type: "button", class: "btn btn-sm", onClick: () => openCreatorsDrawer("all") }, "切换对标号"),
              el("button", { type: "button", class: "btn btn-sm", onClick: () => openURL(selAcc.profileUrl) }, "主页 ↗"),
              el("button", {
                type: "button",
                class: "btn btn-sm",
                title: selAcc.engine === "cloud"
                  ? "按需同步该云端账号的最新内容"
                  : "日常雷达增量更新（仅抓取最新未收录作品）",
                onClick: () => triggerRadarSync(selAcc.id, selAcc.platform),
              }, selAcc.engine === "cloud" ? "☁ 云端同步" : "增量巡检"),
              el("button", {
                type: "button",
                class: "btn btn-sm",
                onClick: () => {
                  state.radarAccountId = "";
                  void resetAndLoadRadarPosts();
                },
              }, "查看全部 ×")
            )
          )
        );
      }
    }

    // Personal Daily Creative Briefing Engine (#929) — replaces legacy numeric-only strip while preserving fallback signals
    if (!state.radarOnlyIgnored) {
      const scoredSignals = state.radarPosts
        .filter((p) => !p.isIgnored)
        .map((p) => {
          const growth = Number(p.growth24h || 0);
          const ratio = Number(p.outlierRatio || 0);
          const comments = Number(p.metrics?.comments || 0);
          const score = (growth > 0 ? Math.min(120, growth / 10) : 0) + (ratio >= 1.5 ? ratio * 18 : 0) + (comments > 0 ? Math.min(30, comments / 5) : 0);
          return { p, growth, ratio, comments, score };
        })
        .filter((x) => x.score > 0 || x.p.title)
        .sort((a, b) => b.score - a.score)
        .slice(0, 3);

      const briefingHost = el("div", { class: "vr-briefing-host" });
      bodyEl.appendChild(briefingHost);
      const runIdToOpen = state.pendingBriefingRunId;
      state.pendingBriefingRunId = "";
      if (currentBriefingCtrl) {
        try { currentBriefingCtrl.destroy(); } catch {}
      }
      currentBriefingCtrl = mountBriefingView(briefingHost, ctx, {
        variant: "full",
        collapsed: state.briefingCollapsed,
        initialRunId: runIdToOpen,
        fallbackSignals: scoredSignals,
        onToggleCollapse: (nextCollapsed) => {
          state.briefingCollapsed = Boolean(nextCollapsed);
          try { localStorage.setItem("handraw:viral:briefingCollapsed", state.briefingCollapsed ? "1" : "0"); } catch {}
        },
        onOpenPost: (p) => openRadarPostModal(p, null),
        onSendFilteredToEditor: state.radarPosts.length > 0 ? sendRadarFilteredToEditor : null,
        onGoEditorAutoDecide: () => {
          state.pendingEditorAutoDecide = true;
          state.tab = "editor";
          updateHeader();
          renderBody();
        },
      });
    }

    if (!state.radarPosts.length) {
      const anySyncing = visibleAccounts.some((a) => a.status === "syncing" || a.status === "queued");
      bodyEl.append(
        el("div", { class: "vr-empty card" },
          anySyncing ? makeRadarWaveEl("live") : null,
          el("strong", null, anySyncing ? "正在拉取对标号最新作品…" : "当前筛选条件下暂无动态"),
          el("p", { class: "muted", style: { fontSize: "13px", maxWidth: "480px", textAlign: "center", lineHeight: "1.6" } },
            anySyncing
              ? "上方进度条正在实时显示每个账号的抓取阶段，完成后将自动呈现作品卡片。"
              : "可以切换平台/时间筛选，或点击右上角「↻ 立即巡检」拉取最新作品。"
          ),
          el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => triggerRadarSync(state.radarAccountId, state.radarPlatform) }, "↻ 立即巡检")
        )
      );
      return;
    }

    // Render according to active View Mode: grid | list | split
    if (state.viewMode === "list") {
      const listWrap = el("div", { class: "vr-list-wrap" });
      appendBucketedListNodes(
        listWrap,
        state.radarPosts,
        state.radarPosts,
        0,
        (p) => resolveRadarTimeMeta(p).iso,
        renderRadarListRow,
        isRadarTimeSorted()
      );
      currentRadarListEl = listWrap;
      bodyEl.appendChild(listWrap);
      const sentinel = el("div", { class: "vr-waterfall-sentinel muted" });
      bodyEl.appendChild(sentinel);
      observeWaterfallSentinel(sentinel);
      updateSentinelText();
      return;
    }

    if (state.viewMode === "split") {
      renderRadarSplitView(bodyEl);
      return;
    }

    // True Masonry Waterfall Grid
    const grid = masonry({ class: "vr-masonry-grid" }, ...state.radarPosts.map((p) => renderRadarCard(p)));
    currentMasonryGrid = grid;
    bodyEl.appendChild(grid);

    // Infinite scroll sentinel
    const sentinel = el("div", { class: "vr-waterfall-sentinel muted" });
    bodyEl.appendChild(sentinel);
    observeWaterfallSentinel(sentinel);
    updateSentinelText();
  }

  function renderAccountLearnTagsRow(tags) {
    if (!Array.isArray(tags) || !tags.length) return null;
    return el("div", { class: "vr-learn-tags-row" },
      ...tags.slice(0, 3).map((t) => el("span", { class: "vr-learn-tag", title: `对标号学习维度：${t}` }, `🎯 ${t}`))
    );
  }

  function renderRadarListRow(post, idx) {
    const pInfo = platformInfo(post.platform);
    const { headline, bodyText, fullText } = extractPostReadingContent(post);
    const coverSrc = post.coverUrl ? viralCoverImg(post.coverUrl, 520) : "";
    const isOutlier = Number(post.outlierRatio || 0) >= 2.0;
    const growthVal = Number(post.growth24h || 0);
    const spark = buildMetricSparklineSVG(post.metricSnapshots);
    const metrics = renderMetricChips(post.metrics, { maxChips: 5, compact: true });
    const tm = resolveRadarTimeMeta(post);
    const fresh = classifyItemFreshness(tm.iso, { isRead: Boolean(post.isRead) });
    const isUnread = !post.isRead;
    const timeDisplay = fresh.relativeTime || tm.cardText;

    const thumbBox = el("div", { class: "vr-list-thumb" },
      coverSrc
        ? el("img", {
            src: coverSrc,
            alt: "",
            loading: "lazy",
            decoding: "async",
            "data-local-fallback": "1",
            onError: (ev) => { ev.currentTarget.style.display = "none"; },
          })
        : el("span", { class: `vr-plat-badge is-${pInfo.tone}`, style: { position: "static" } }, pInfo.short)
    );

    const saveBtn = el("button", {
      type: "button",
      class: "btn btn-sm" + (post.savedViralId ? " is-saved-btn" : " btn-primary"),
      "data-save-btn-post": post.id,
      onClick: async (e) => {
        e.stopPropagation();
        if (saveBtn.disabled) return;
        saveBtn.disabled = true;
        try {
          const res = await api("POST", `/api/viral/radar/posts/${encodeURIComponent(post.id)}/save`, {
            title: headline || post.title,
            summary: bodyText || post.summary,
            rawText: fullText,
          });
          post.savedViralId = res?.item?.id || "saved";
          markRadarPostReadLive(post, { skipApi: true });
          saveBtn.className = "btn btn-sm is-saved-btn";
          saveBtn.textContent = "✓ 已收藏";
          inkFeedback("已收入爆款库", { icon: "heart", tone: "seal" });
          await loadVault(false);
        } catch (err) {
          toast(err?.message || "收藏失败");
          saveBtn.disabled = false;
        }
      },
    }, post.savedViralId ? "✓ 已收藏" : "★ 收藏");

    const row = el("article", {
      class: "vr-list-row" + (isUnread ? " is-unread is-fresh-new" : " is-read-dim is-seen-old"),
      dataset: { radarPostId: post.id },
      onClick: () => openRadarPostModal(post, row, { items: state.radarPosts, index: state.radarPosts.indexOf(post), source: "radar" }),
    },
      thumbBox,
      el("div", { class: "vr-list-main" },
        el("div", { class: "vr-list-title-line" },
          isUnread
            ? el("span", { class: "vr-fresh-badge is-new", "data-fresh-badge-post": post.id, title: fresh.isToday ? "今日新增未读" : "未读新动态" }, fresh.isToday ? "今日新" : "新")
            : el("span", { class: "vr-seen-pill", "data-fresh-badge-post": post.id, title: "已读" }, "已读"),
          el("span", { class: `vr-plat-badge is-${pInfo.tone}`, style: { position: "static", flexShrink: 0 } }, pInfo.short),
          el("h3", { class: "vr-list-title" }, headline || post.title || "未命名作品"),
          isOutlier ? el("span", { class: "vr-outlier-pill", style: { position: "static" } }, `🔥 ${post.outlierRatio}×`) : null,
          growthVal > 0 ? el("span", { class: "vr-growth-pill" }, `📈 +${fmtCount(growthVal)}/24h`) : null,
          hasRadarPostLocalContent(post) ? el("span", { class: "vr-full-pill" }, "✓ 已深抓") : null
        ),
        el("div", { class: "vr-list-sub-line" },
          el("span", { class: "vr-list-author" }, post.authorName || "对标博主"),
          Number(post.metrics?.followers || 0) > 0 ? el("span", { class: "muted" }, `粉 ${fmtCount(post.metrics.followers)}`) : null,
          timeDisplay
            ? el("span", {
                class: "vr-time-badge" + (isUnread && fresh.isRecentTime ? " is-fresh" : (!isUnread ? " is-old" : "")),
                "data-fresh-time-post": post.id,
                title: tm.cardTitle || undefined,
              }, timeDisplay)
            : null,
          ...(Array.isArray(post.accountLearnTags) ? post.accountLearnTags.slice(0, 2).map((t) => el("span", { class: "vr-learn-tag" }, `🎯 ${t}`)) : []),
          bodyText && bodyText !== headline ? el("span", { class: "vr-list-excerpt muted" }, bodyText.slice(0, 90)) : null
        )
      ),
      el("div", { class: "vr-list-metrics" },
        ...metrics,
        spark
      ),
      el("div", { class: "vr-list-actions" },
        saveBtn,
        post.sourceUrl
          ? el("button", {
              type: "button",
              class: "btn btn-sm",
              title: "打开原帖",
              onClick: (e) => { e.stopPropagation(); openURL(post.sourceUrl); },
            }, "↗")
          : null
      )
    );
    return row;
  }

  function renderRadarSplitView(host) {
    const posts = state.radarPosts;
    if (!posts.length) return;
    let activeIdx = Math.max(0, posts.findIndex((p) => p.id === state.radarSplitActiveId));
    state.radarSplitActiveId = posts[activeIdx]?.id || "";

    const listPane = el("div", { class: "vr-split-list" });
    const readerPane = el("div", { class: "vr-split-reader" });
    const splitWrap = el("div", { class: "vr-split-wrap" }, listPane, readerPane);
    host.appendChild(splitWrap);

    const listItems = [];
    const paintReader = () => {
      clear(readerPane);
      const post = posts[activeIdx];
      if (!post) return;
      state.radarSplitActiveId = post.id;
      listItems.forEach((node, i) => node.classList.toggle("is-active", i === activeIdx));

      const pInfo = platformInfo(post.platform);
      const { headline, bodyText, fullText, mediaUrls } = extractPostReadingContent(post);
      const tm = resolveRadarTimeMeta(post);
      const metrics = renderMetricChips(post.metrics, { maxChips: 8 });
      const spark = buildMetricSparklineSVG(post.metricSnapshots);
      const isLongForm = post.platform === "wechat_article" || post.platform === "rss" || post.platform === "web";

      const saveBtn = el("button", {
        type: "button",
        class: "btn btn-sm " + (post.savedViralId ? "is-saved-btn" : "btn-primary"),
        onClick: async () => {
          if (saveBtn.disabled) return;
          saveBtn.disabled = true;
          try {
            const res = await api("POST", `/api/viral/radar/posts/${encodeURIComponent(post.id)}/save`, {
              title: headline || post.title,
              summary: bodyText || post.summary,
              rawText: fullText,
            });
            post.savedViralId = res?.item?.id || "saved";
            markRadarPostReadLive(post, { skipApi: true });
            saveBtn.className = "btn btn-sm is-saved-btn";
            saveBtn.textContent = "✓ 已收藏";
            inkFeedback("已收入爆款库", { icon: "heart", tone: "seal" });
            await loadVault(false);
          } catch (err) {
            toast(err?.message || "收藏失败");
            saveBtn.disabled = false;
          }
        },
      }, post.savedViralId ? "✓ 已收藏 (S)" : "★ 收藏 (S)");

      const navBar = buildDetailNavBar({
        index: activeIdx,
        total: posts.length,
        sourceLabel: `${pInfo.short} · ${post.authorName || "对标博主"}`,
        hintText: "J/K 切换 · S 收藏 · I 忽略 · Enter 展开",
        onPrev: () => selectIndex(activeIdx - 1),
        onNext: () => selectIndex(activeIdx + 1),
        extraActions: [
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            onClick: () => openRadarPostModal(post, null, { items: posts, index: activeIdx, source: "radar" }),
          }, "⤢ 完整详情"),
        ],
      });

      const scrollBody = el("div", { class: "vr-split-reader-body" },
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } },
          el("span", { class: `vr-plat-badge is-${pInfo.tone}`, style: { position: "static" } }, pInfo.short),
          el("strong", { style: { fontSize: "13px" } }, post.authorName || "对标博主"),
          tm.detailText ? el("span", { class: "muted", style: { fontSize: "12px" } }, tm.detailText) : null,
          Number(post.outlierRatio || 0) >= 2.0 ? el("span", { class: "vr-outlier-pill", style: { position: "static" } }, `🔥 ${post.outlierRatio}×`) : null,
          spark
        ),
        renderAccountLearnTagsRow(post.accountLearnTags),
        el("h3", { class: "vr-split-reader-title" }, headline || post.title || "未命名作品"),
        metrics.length ? el("div", { class: "vr-metrics-row" }, ...metrics) : null,
        mediaUrls.length
          ? el("div", { class: "vr-split-media-strip" },
              ...mediaUrls.slice(0, 4).map((u) => {
                const src = viralCoverImg(u, 520);
                return el("img", {
                  class: "vr-split-media-img",
                  src,
                  alt: "",
                  loading: "lazy",
                  "data-local-fallback": "1",
                  onClick: () => openRadarPostModal(post, null, { items: posts, index: activeIdx, source: "radar" }),
                  onError: (ev) => { ev.currentTarget.style.display = "none"; },
                });
              })
            )
          : null,
        isLongForm
          ? renderMagazineArticleBody({
              title: headline || post.title,
              bodyText: bodyText || fullText,
              summaryText: post.summary,
              coverUrl: post.coverUrl,
              mediaUrls,
              videoUrl: post.videoUrl,
              sourceUrl: post.sourceUrl,
              copyTextValue: fullText || bodyText || post.summary,
              compact: true,
            })
          : (bodyText || fullText
              ? el("div", { class: "vr-radar-body-text" }, bodyText || fullText)
              : null),
        renderTopCommentsSection(post.topComments)
      );

      const foot = el("div", { class: "vr-split-reader-foot" },
        saveBtn,
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => void toggleRadarPostIgnore(post, !post.isIgnored, null),
        }, post.isIgnored ? "↩ 恢复" : "🙈 忽略 (I)"),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => void topicEditorCtrl.openFeedSampleModal({
            radarPostId: post.id,
            sourceType: "radar",
            sourceId: post.id,
            platform: post.platform,
            title: headline || post.title,
            content: (bodyText || post.summary || "").slice(0, 600),
            sourceUrl: post.sourceUrl || "",
            coverUrl: post.coverUrl || "",
          }),
        }, "🧪 喂主编"),
        post.sourceUrl
          ? el("button", { type: "button", class: "btn btn-sm", onClick: () => openURL(post.sourceUrl) }, "原帖 ↗")
          : null
      );

      readerPane.append(navBar, scrollBody, foot);
    };

    const selectIndex = (nextIdx, scrollIntoView = true) => {
      if (nextIdx < 0 || nextIdx >= posts.length) return;
      activeIdx = nextIdx;
      const targetPost = posts[activeIdx];
      if (targetPost) markRadarPostReadLive(targetPost);
      paintReader();
      if (scrollIntoView) {
        listItems[activeIdx]?.scrollIntoView?.({ block: "nearest", behavior: "smooth" });
      }
    };

    const useSplitBuckets = isRadarTimeSorted();
    const splitNowMs = Date.now();
    const splitBucketCounts = { today: 0, yesterday: 0, week: 0, earlier: 0 };
    if (useSplitBuckets) {
      for (const p of posts) {
        const bk = classifyItemFreshness(resolveRadarTimeMeta(p).iso, { nowMs: splitNowMs }).bucket;
        splitBucketCounts[bk] = (splitBucketCounts[bk] || 0) + 1;
      }
    }
    let lastSplitBucket = "";
    posts.forEach((p, idx) => {
      const pInfo = platformInfo(p.platform);
      const coverSrc = p.coverUrl ? viralCoverImg(p.coverUrl, 520) : "";
      const isOutlier = Number(p.outlierRatio || 0) >= 2.0;
      const tm = resolveRadarTimeMeta(p);
      const fresh = classifyItemFreshness(tm.iso, { isRead: Boolean(p.isRead), nowMs: splitNowMs });
      const isUnread = !p.isRead;
      if (useSplitBuckets && fresh.bucket !== lastSplitBucket) {
        listPane.appendChild(renderTimeBucketDivider(fresh.bucket, splitBucketCounts[fresh.bucket] || 1));
        lastSplitBucket = fresh.bucket;
      }
      const timeDisplay = fresh.relativeTime || tm.cardText;
      const itemBtn = el("button", {
        type: "button",
        class: "vr-split-item" + (idx === activeIdx ? " is-active" : "") + (isUnread ? " is-unread is-fresh-new" : " is-read-dim is-seen-old"),
        dataset: { radarPostId: p.id },
        onClick: () => selectIndex(idx, false),
      },
        coverSrc
          ? el("img", { class: "vr-split-item-thumb", src: coverSrc, alt: "", loading: "lazy", "data-local-fallback": "1", onError: (ev) => { ev.currentTarget.style.display = "none"; } })
          : null,
        el("div", { class: "vr-split-item-body" },
          el("div", { class: "vr-split-item-title" }, p.title || p.summary || "未命名作品"),
          el("div", { class: "vr-split-item-meta" },
            isUnread
              ? el("span", { class: "vr-fresh-badge is-new", "data-fresh-badge-post": p.id }, fresh.isToday ? "今日新" : "新")
              : el("span", { class: "vr-seen-pill", "data-fresh-badge-post": p.id }, "已读"),
            el("span", { class: `vr-plat-badge is-${pInfo.tone}`, style: { position: "static" } }, pInfo.short),
            el("span", { class: "vr-split-item-author" }, p.authorName || "博主"),
            timeDisplay
              ? el("span", { class: "vr-time-badge" + (isUnread && fresh.isRecentTime ? " is-fresh" : (!isUnread ? " is-old" : "")), "data-fresh-time-post": p.id }, timeDisplay)
              : null,
            isOutlier ? el("span", { class: "vr-outlier-pill", style: { position: "static" } }, `🔥 ${p.outlierRatio}×`) : null,
            p.savedViralId ? el("span", { class: "vr-saved-pill" }, "✓") : null
          )
        )
      );
      listItems.push(itemBtn);
      listPane.appendChild(itemBtn);
    });
    if (state.radarHasMore) {
      listPane.appendChild(
        el("button", {
          type: "button",
          class: "btn btn-sm",
          style: { margin: "8px auto" },
          onClick: () => void loadRadarPosts(true),
        }, `加载更多 (${posts.length}/${state.radarTotal})`)
      );
    }

    const onSplitKey = (e) => {
      if (!splitWrap.isConnected || state.tab !== "radar" || state.viewMode !== "split") return;
      if (document.querySelector("dialog.modal[open], html.no-dialog dialog.modal[open]")) return;
      if (isTypingOrImeEvent(e) || e.ctrlKey || e.metaKey || e.altKey) return;
      const k = e.key;
      if (k === "j" || k === "J" || k === "ArrowDown") {
        e.preventDefault();
        selectIndex(Math.min(posts.length - 1, activeIdx + 1));
      } else if (k === "k" || k === "K" || k === "ArrowUp") {
        e.preventDefault();
        selectIndex(Math.max(0, activeIdx - 1));
      } else if (k === "Enter") {
        const cur = posts[activeIdx];
        if (cur) {
          e.preventDefault();
          void openRadarPostModal(cur, null, { items: posts, index: activeIdx, source: "radar" });
        }
      } else if (k === "s" || k === "S") {
        const cur = posts[activeIdx];
        if (cur && !cur.savedViralId) {
          e.preventDefault();
          readerPane.querySelector(".vr-split-reader-foot .btn-primary")?.click();
        }
      } else if (k === "i" || k === "I") {
        const cur = posts[activeIdx];
        if (cur) {
          e.preventDefault();
          void toggleRadarPostIgnore(cur, !cur.isIgnored, null);
        }
      }
    };
    window.addEventListener("keydown", onSplitKey);
    currentSplitCleanup = () => window.removeEventListener("keydown", onSplitKey);
    paintReader();
  }

  function resolveMediaTypeBadge(item) {
    if (!item) return null;
    const dur = Number(item.metrics?.durationSec || 0);
    const isVideo = item.contentType === "video" || Boolean(item.videoUrl) || Boolean(item.videoPath) || dur > 0;
    if (isVideo) {
      return {
        kind: "video",
        label: dur > 0 ? `▶ ${fmtDuration(dur)}` : "▶ 视频",
        title: "视频笔记",
      };
    }
    const isNote = item.contentType === "note" || item.contentType === "gallery" || item.platform === "xiaohongshu";
    if (isNote) {
      const imgCount = Math.max(
        Array.isArray(item.imagePaths) ? item.imagePaths.length : 0,
        Array.isArray(item.mediaUrls) ? item.mediaUrls.length : 0,
        Number(item.metrics?.imageCount || 0)
      );
      return {
        kind: "note",
        label: imgCount > 1 ? `🖼 图文 · ${imgCount}图` : "🖼 图文",
        title: imgCount > 1 ? `图文笔记（共 ${imgCount} 张图）` : "图文笔记",
      };
    }
    if (item.contentType === "article") {
      return { kind: "article", label: "📄 文章", title: "长文章" };
    }
    return null;
  }

  function renderXRadarCard(post) {
    const { headline, bodyText, fullText, mediaUrls } = extractPostReadingContent(post);
    const isOutlier = Number(post.outlierRatio || 0) >= 2.0;
    const handleText = post.authorHandle
      ? `@${post.authorHandle.replace(/^@/, "")}`
      : "";
    const tm = resolveRadarTimeMeta(post);
    const fresh = classifyItemFreshness(tm.iso, { isRead: Boolean(post.isRead) });
    const isUnread = !post.isRead;
    const timeText = fresh.relativeTime || tm.cardText;

    const authorInitial = (post.authorName || "X").trim().slice(0, 1).toUpperCase();
    const avaEl = post.authorAvatar
      ? el("img", {
          class: "vr-x-ava",
          src: viralCoverImg(post.authorAvatar),
          alt: "",
          loading: "lazy",
          "data-local-fallback": "1",
          onError: (ev) => {
            ev.currentTarget.replaceWith(el("span", { class: "vr-x-ava-fallback" }, authorInitial));
          },
        })
      : el("span", { class: "vr-x-ava-fallback" }, authorInitial);

    const head = el("div", { class: "vr-x-head" },
      el("button", {
        type: "button",
        class: "vr-x-author",
        title: `只看「${post.authorName || "该博主"}」的动态`,
        onClick: (e) => {
          e.stopPropagation();
          if (!post.accountId) return;
          state.radarAccountId = state.radarAccountId === post.accountId ? "" : post.accountId;
          void resetAndLoadRadarPosts();
        },
      },
        avaEl,
        el("div", { class: "vr-x-author-meta" },
          el("span", { class: "vr-x-name" }, post.authorName || "X 博主"),
          el("span", { class: "vr-x-sub" },
            handleText ? el("span", null, handleText) : null,
            timeText
              ? el("span", {
                  class: "vr-time-badge" + (isUnread && fresh.isRecentTime ? " is-fresh" : (!isUnread ? " is-old" : "")),
                  "data-fresh-time-post": post.id,
                  title: tm.cardTitle || undefined,
                }, timeText)
              : null
          )
        )
      ),
      el("span", { class: "vr-x-logo", "aria-label": "X" }, "𝕏")
    );

    const xSignalBadges = [
      isUnread
        ? el("span", { class: "vr-fresh-badge is-new", "data-fresh-badge-post": post.id }, fresh.isToday ? "今日新" : "新")
        : el("span", { class: "vr-seen-pill", "data-fresh-badge-post": post.id }, "已读"),
      isOutlier
        ? el("span", { class: "vr-outlier-pill", style: { position: "static" }, title: `互动达到博主常态中位数 ${post.outlierRatio} 倍` }, `🔥 ${post.outlierRatio}×`)
        : null,
      Number(post.growth24h || 0) > 0
        ? el("span", { class: "vr-growth-pill" }, `📈 +${fmtCount(post.growth24h)}/24h`)
        : null,
      hasRadarPostLocalContent(post)
        ? el("span", {
            class: "vr-full-pill",
            "data-full-badge-post": post.id,
            title: `已完成单条全量深抓并落盘（${fmtDateShort(post.fullFetchedAt)}）`,
          }, "✓ 已抓全文")
        : null,
      buildMetricSparklineSVG(post.metricSnapshots),
    ].filter(Boolean);
    const xBadgeStrip = xSignalBadges.length ? el("div", { class: "vr-x-badge-strip" }, ...xSignalBadges) : null;

    const hasMedia = mediaUrls.length > 0;
    const isLong = fullText.length > 210 || fullText.split("\n").length > 6;
    const bodyElCard = el("div", { class: "vr-x-body" },
      headline ? el("h3", { class: "vr-x-title" }, headline) : null,
      bodyText ? el("p", { class: "vr-x-text" + (hasMedia ? " has-media" : "") }, bodyText) : null,
      isLong ? el("span", { class: "vr-x-more-hint" }, "点击本地读全文 →") : null
    );

    let mediaGrid = null;
    if (hasMedia) {
      const shown = mediaUrls.slice(0, 4);
      const gridCls = `vr-x-media-grid is-${shown.length}`;
      mediaGrid = el("div", { class: gridCls },
        ...shown.map((u, idx) => {
          const proxied = viralCoverImg(u, 520);
          const im = el("img", {
            src: proxied,
            alt: "",
            loading: "lazy",
            decoding: "async",
            "data-local-fallback": "1",
            dataset: { src: proxied, sized: "0" },
            onLoad: (ev) => {
              const elImg = ev.currentTarget;
              elImg.dataset.sized = "1";
              if (elImg.naturalWidth > 0 && elImg.naturalHeight > 0) {
                const tile = elImg.closest(".vr-x-media-tile");
                if (tile) {
                  const clampedH = Math.min(elImg.naturalHeight, Math.round(elImg.naturalWidth * 1.25));
                  tile.style.aspectRatio = `${elImg.naturalWidth} / ${clampedH}`;
                }
              }
              currentMasonryGrid?.relayout?.();
            },
          });
          attachRetryableCoverError(im, {
            originalSrc: proxied,
            sourceUrl: post.sourceUrl,
            onUnobserve: (elNode) => imgRecycleObserver?.unobserve(elNode),
            onReloadSuccess: () => currentMasonryGrid?.relayout?.(),
          });
          ensureImgRecycleObserver()?.observe(im);
          return el("div", { class: "vr-x-media-tile" },
            im,
            idx === 3 && mediaUrls.length > 4
              ? el("div", { class: "vr-x-media-more" }, `+${mediaUrls.length - 4}`)
              : null
          );
        })
      );
    }

    const statItems = renderMetricChips(post.metrics, { maxChips: 5, compact: true });

    const quickSaveBtn = el("button", {
      type: "button",
      class: "vr-x-act-btn is-primary-save" + (post.savedViralId ? " is-saved" : ""),
      "data-save-btn-post": post.id,
      title: post.savedViralId ? "已收入爆款库" : "收入我的爆款库",
      onClick: async (e) => {
        e.stopPropagation();
        if (quickSaveBtn.disabled) return;
        quickSaveBtn.disabled = true;
        try {
          const res = await api("POST", `/api/viral/radar/posts/${encodeURIComponent(post.id)}/save`, {
            title: headline || post.title,
            summary: bodyText || post.summary,
            rawText: fullText,
          });
          post.savedViralId = res?.item?.id || "saved";
          markRadarPostReadLive(post, { skipApi: true });
          quickSaveBtn.classList.add("is-saved");
          quickSaveBtn.textContent = "★ 已收藏";
          inkFeedback("已收入爆款库", { icon: "heart", tone: "seal" });
          await loadVault(false);
        } catch (err) {
          toast(err?.message || "收藏失败");
          quickSaveBtn.disabled = false;
        }
      },
    }, post.savedViralId ? "★ 已收藏" : "☆ 收藏");

    const liveDeepX = activeDeepFetchForPost(post.id);
    const xMoreMenu = createViralMoreMenu({
      label: "⋯",
      title: "更多操作",
      items: [
        {
          label: liveDeepX ? `深抓 ${deepFetchPercent(liveDeepX)}%` : (hasRadarPostLocalContent(post) ? "↻ 重新深抓全文" : "⚡ 深度抓取全文/配图"),
          onClick: async () => {
            await triggerPostDeepFetch(post, hasRadarPostLocalContent(post));
            syncDeepFetchButtons();
          },
        },
        {
          label: "📋 复制全文",
          onClick: async () => toast(await copyText(fullText || post.title) ? "✓ 已复制完整文案" : "复制失败"),
        },
        {
          label: post.isIgnored ? "↩ 恢复显示" : "🙈 忽略此动态",
          onClick: () => void toggleRadarPostIgnore(post, !post.isIgnored, card),
        },
        { divider: true },
        {
          label: "🗑 删除此卡片",
          onClick: () => void deleteRadarPost(post, card),
        },
      ],
    });
    xMoreMenu.addEventListener("click", (e) => e.stopPropagation());

    const foot = el("div", { class: "vr-x-foot" },
      statItems.length ? el("div", { class: "vr-x-stats" }, ...statItems) : null,
      el("div", { class: "vr-x-acts" },
        quickSaveBtn,
        el("div", { class: "vr-x-secondary-acts" },
          isLongFormArticleForWorkbench(post) && !isVideoContentItem(post)
            ? el("button", {
                type: "button",
                class: "vr-x-act-btn",
                title: "导入到文章工作台改写",
                onClick: (e) => {
                  e.stopPropagation();
                  openImportToArticleModal({
                    ...post,
                    title: String(post.title || "").trim() || "未命名长文",
                    fullText: post.fullText || post.rawText || post.summary || "",
                  }, {
                    radarPost: post,
                  });
                },
              }, "✍️ 改写")
            : null,
          el("button", {
            type: "button",
            class: "vr-x-act-btn" + (hasRadarPostLocalContent(post) ? " is-saved" : ""),
            "data-deep-btn-post": post.id,
            disabled: Boolean(liveDeepX),
            title: hasRadarPostLocalContent(post) ? "查看本地全文" : "深度抓取全文与配图",
            onClick: async (e) => {
              e.stopPropagation();
              if (hasRadarPostLocalContent(post)) {
                openRadarPostModal(post, card, { items: state.radarPosts, index: state.radarPosts.indexOf(post), source: "radar" });
                return;
              }
              const b = e.currentTarget;
              b.textContent = "深抓 8%";
              b.disabled = true;
              await triggerPostDeepFetch(post, false);
              syncDeepFetchButtons();
            },
          }, deepFetchBtnText(post, liveDeepX)),
          xMoreMenu
        )
      )
    );

    const learnRow = renderAccountLearnTagsRow(post.accountLearnTags);
    const card = el("article", {
      class: "vr-card vr-wf-card vr-x-card" + (isUnread ? " is-unread is-fresh-new" : " is-read-dim is-seen-old"),
      dataset: { radarPostId: post.id },
      onClick: () => openRadarPostModal(post, card, { items: state.radarPosts, index: state.radarPosts.indexOf(post), source: "radar" }),
    }, head, xBadgeStrip, learnRow, bodyElCard, mediaGrid, foot);
    return card;
  }

  function renderWechatRadarCard(post) {
    const isOutlier = Number(post.outlierRatio || 0) >= 2.0;
    const tm = resolveRadarTimeMeta(post);
    const fresh = classifyItemFreshness(tm.iso, { isRead: Boolean(post.isRead) });
    const isUnread = !post.isRead;
    const rawTitle = String(post.title || "").trim() || "未命名公众号文章";
    const summaryText = stripGalleryMarkdownMediaFromBody(String(post.summary || "").trim());
    const matchedVault = findMatchingVaultItemForRadarPost(post);
    const localCoverPath = matchedVault?.coverPath || matchedVault?.imagePaths?.[0] || "";
    const firstValidMediaUrl = (Array.isArray(post.mediaUrls) ? post.mediaUrls : []).find((u) => u && !isLikelyNonImageViralMediaUrl(u)) || "";
    const primaryCoverURL = localCoverPath
      ? localImg(localCoverPath, 520)
      : (post.coverUrl ? viralCoverImg(post.coverUrl, 520) : (firstValidMediaUrl ? viralCoverImg(firstValidMediaUrl, 520) : ""));
    const fallbackCoverURL = firstValidMediaUrl
      ? viralCoverImg(firstValidMediaUrl, 520)
      : (post.coverUrl ? viralCoverImg(post.coverUrl, 520) : "");
    const coverURL = primaryCoverURL;
    const liveDeep = activeDeepFetchForPost(post.id);

    let coverEl = null;
    if (coverURL) {
      const coverImg = el("img", {
        src: coverURL,
        alt: rawTitle,
        loading: "lazy",
        decoding: "async",
        "data-local-fallback": "1",
        dataset: { src: coverURL, sized: "1" },
        onLoad: (ev) => {
          ev.currentTarget.dataset.sized = "1";
        },
      });
      attachRetryableCoverError(coverImg, {
        originalSrc: fallbackCoverURL || coverURL,
        fallbackTitle: rawTitle,
        sourceUrl: post.sourceUrl,
        onUnobserve: (elNode) => imgRecycleObserver?.unobserve(elNode),
        onReloadSuccess: () => currentMasonryGrid?.relayout?.(),
      });
      ensureImgRecycleObserver()?.observe(coverImg);
      coverEl = el("div", { class: "vr-wx-cover" },
        coverImg,
        el("div", { class: "vr-wx-cover-badges-tl" },
          el("span", { class: "vr-plat-badge is-wx", style: { position: "static" } }, "公众号"),
          hasRadarPostLocalContent(post)
            ? el("span", {
                class: "vr-full-pill",
                "data-full-badge-post": post.id,
                title: `已抓取并保存正文（${fmtDateShort(post.fullFetchedAt)}）`,
              }, "✓ 全文")
            : null
        ),
        (isOutlier || post.contentType === "gallery")
          ? el("div", { class: "vr-wx-cover-badges" },
              isOutlier
                ? el("span", {
                    class: "vr-outlier-pill",
                    style: { position: "static" },
                    title: `互动达到该公众号近期中位数的 ${post.outlierRatio} 倍`,
                  }, `🔥 ${post.outlierRatio}×`)
                : null,
              post.contentType === "gallery"
                ? el("span", { class: "vr-type-pill is-note" }, "🖼 图文")
                : null
            )
          : null
      );
    }

    const wxTimeDisplay = fresh.relativeTime || tm.cardText;
    const headRight = el("div", { class: "vr-wx-head-right" },
      wxTimeDisplay
        ? el("span", {
            class: "vr-time-badge" + (isUnread && fresh.isRecentTime ? " is-fresh" : (!isUnread ? " is-old" : "")),
            "data-fresh-time-post": post.id,
            title: tm.cardTitle || undefined,
          }, wxTimeDisplay)
        : null
    );

    // Keep author row clean so author names NEVER crush to 1 character at 2x width
    const headRow = el("div", { class: "vr-wx-head" },
      el("div", { class: "vr-wx-head-left" },
        isUnread
          ? el("span", { class: "vr-fresh-badge is-new", "data-fresh-badge-post": post.id, title: fresh.isToday ? "今日新增未读" : "未读新文章" }, fresh.isToday ? "今日新" : "新")
          : el("span", { class: "vr-seen-pill", "data-fresh-badge-post": post.id, title: "已读" }, "已读"),
        el("button", {
          type: "button",
          class: "vr-author-btn",
          title: `只看「${post.authorName || "该公众号"}」的文章`,
          onClick: (e) => {
            e.stopPropagation();
            if (!post.accountId) return;
            state.radarAccountId = state.radarAccountId === post.accountId ? "" : post.accountId;
            void resetAndLoadRadarPosts();
          },
        },
          post.authorAvatar
            ? el("img", {
                class: "vr-mini-ava",
                src: viralCoverImg(post.authorAvatar, 120),
                alt: "",
                loading: "lazy",
                "data-local-fallback": "1",
                onError: (ev) => { ev.currentTarget.style.display = "none"; },
              })
            : null,
          el("span", { class: "vr-author" }, post.authorName || "公众号")
        )
      ),
      headRight
    );

    const wxExtraSignals = [
      (!coverURL && isOutlier)
        ? el("span", { class: "vr-outlier-pill", style: { position: "static" } }, `🔥 ${post.outlierRatio}×`)
        : null,
      Number(post.growth24h || 0) > 0
        ? el("span", { class: "vr-growth-pill" }, `📈 +${fmtCount(post.growth24h)}/24h`)
        : null,
      buildMetricSparklineSVG(post.metricSnapshots),
    ].filter(Boolean);

    const statItems = renderMetricChips(post.metrics, { maxChips: 5, compact: true });

    const quickSaveBtn = el("button", {
      type: "button",
      class: "vr-x-act-btn" + (post.savedViralId ? " is-saved" : ""),
      "data-save-btn-post": post.id,
      title: post.savedViralId ? "已收入爆款库" : "收入我的爆款库",
      onClick: async (e) => {
        e.stopPropagation();
        if (quickSaveBtn.disabled) return;
        quickSaveBtn.disabled = true;
        try {
          const res = await api("POST", `/api/viral/radar/posts/${encodeURIComponent(post.id)}/save`, {});
          post.savedViralId = res?.item?.id || "saved";
          markRadarPostReadLive(post, { skipApi: true });
          quickSaveBtn.classList.add("is-saved");
          quickSaveBtn.textContent = "★";
          inkFeedback("已收入爆款库", { icon: "heart", tone: "seal" });
          await loadVault(false);
        } catch (err) {
          toast(err?.message || "收藏失败");
          quickSaveBtn.disabled = false;
        }
      },
    }, post.savedViralId ? "★" : "☆");

    const hasLocalWx = hasRadarPostLocalContent(post);
    const bodyBox = el("div", { class: "vr-wx-body" },
      headRow,
      renderAccountLearnTagsRow(post.accountLearnTags),
      el("h3", { class: "vr-wx-title" }, rawTitle),
      summaryText && summaryText !== rawTitle ? el("p", { class: "vr-wx-excerpt" }, summaryText) : null,
      wxExtraSignals.length ? el("div", { class: "vr-x-badge-strip", style: { padding: "0" } }, ...wxExtraSignals) : null,
      statItems.length ? el("div", { class: "vr-wx-stats" }, ...statItems) : null
    );

    const canQuickRewriteWx = isLongFormArticleForWorkbench(post) && !isVideoContentItem(post);
    const wxRewriteBtn = canQuickRewriteWx
      ? el("button", {
          type: "button",
          class: "vr-x-act-btn",
          title: "导入到文章工作台改写",
          onClick: (e) => {
            e.stopPropagation();
            openImportToArticleModal({
              ...post,
              title: rawTitle,
              fullText: post.fullText || post.rawText || summaryText || "",
            }, {
              radarPost: post,
            });
          },
        }, "✍️ 改写")
      : null;

    const hoverBar = el("div", { class: "vr-wx-hover-bar" },
      ...[
        wxRewriteBtn,
        el("button", {
          type: "button",
          class: "vr-x-act-btn vr-wx-hover-deep" + (hasLocalWx ? " is-saved" : ""),
          "data-deep-btn-post": post.id,
          disabled: Boolean(liveDeep),
          title: hasLocalWx
            ? "本地已有抓取内容 · 点击重新抓取正文、封面、插图与视频"
            : "本地暂无全文 · 点击深度抓取正文、封面、插图与视频",
          onClick: async (e) => {
            e.stopPropagation();
            const b = e.currentTarget;
            const isRefetch = hasRadarPostLocalContent(post);
            b.textContent = isRefetch ? "重抓中…" : "深抓中…";
            b.disabled = true;
            await triggerPostDeepFetch(post, isRefetch);
            syncDeepFetchButtons();
          },
        }, liveDeep ? `深抓 ${deepFetchPercent(liveDeep)}%` : (hasLocalWx ? "↻ 重抓" : "深度抓取")),
        quickSaveBtn,
        el("button", {
          type: "button",
          class: "vr-x-act-btn",
          title: post.isIgnored ? "恢复显示此动态" : "忽略此动态（保留去重与中位数基线）",
          onClick: (e) => {
            e.stopPropagation();
            void toggleRadarPostIgnore(post, !post.isIgnored, card);
          },
        }, post.isIgnored ? "↩ 恢复" : "🙈"),
        el("button", {
          type: "button",
          class: "vr-x-act-btn is-danger",
          title: "删除此卡片",
          onClick: (e) => {
            e.stopPropagation();
            void deleteRadarPost(post, card);
          },
        }, "🗑"),
      ].filter(Boolean)
    );

    const card = el("article", {
      class: "vr-card vr-wf-card vr-wx-card" + (isUnread ? " is-unread is-fresh-new" : " is-read-dim is-seen-old"),
      dataset: { radarPostId: post.id },
      onClick: () => openRadarPostModal(post, card, { items: state.radarPosts, index: state.radarPosts.indexOf(post), source: "radar" }),
    }, coverEl, bodyBox, hoverBar);
    return card;
  }

  function renderRadarCard(post) {
    if (post.platform === "x_article") {
      return renderXRadarCard(post);
    }
    if (post.platform === "wechat_article") {
      return renderWechatRadarCard(post);
    }
    const pInfo = platformInfo(post.platform);
    const tm = resolveRadarTimeMeta(post);
    const fresh = classifyItemFreshness(tm.iso, { isRead: Boolean(post.isRead) });
    const isUnread = !post.isRead;
    const timeDisplay = fresh.relativeTime || tm.cardText;
    const hasRatio = Boolean(post.coverWidth > 0 && post.coverHeight > 0);
    // Clamp portrait cover aspect ratio so title + key metrics stay visible above the fold
    const clampedInitialRatio = hasRatio
      ? `${post.coverWidth} / ${Math.min(post.coverHeight, Math.round(post.coverWidth * 1.25))}`
      : defaultAspectRatio(post.platform, post.contentType);
    const aspectStyle = { aspectRatio: clampedInitialRatio };

    const matchedVaultForCard = findMatchingVaultItemForRadarPost(post);
    const localCardCover = matchedVaultForCard?.coverPath || matchedVaultForCard?.imagePaths?.[0] || "";
    const firstValidCardMedia = (Array.isArray(post.mediaUrls) ? post.mediaUrls : []).find((u) => u && !isLikelyNonImageViralMediaUrl(u)) || "";
    const coverURL = localCardCover
      ? localImg(localCardCover, 520)
      : (post.coverUrl ? viralCoverImg(post.coverUrl, 520) : (firstValidCardMedia ? viralCoverImg(firstValidCardMedia, 520) : ""));
    const cardFallbackCoverURL = firstValidCardMedia ? viralCoverImg(firstValidCardMedia, 520) : "";
    let imgEl = null;
    if (coverURL) {
      imgEl = el("img", {
        src: coverURL,
        alt: post.title || "",
        class: "vr-wf-img",
        loading: "lazy",
        decoding: "async",
        "data-local-fallback": "1",
        dataset: { src: coverURL, sized: hasRatio ? "1" : "0" },
        onLoad: (ev) => {
          const img = ev.currentTarget;
          let ratioChanged = false;
          if (!hasRatio && img.naturalWidth > 0 && img.naturalHeight > 0) {
            const clampedH = Math.min(img.naturalHeight, Math.round(img.naturalWidth * 1.25));
            const nextRatio = `${img.naturalWidth} / ${clampedH}`;
            if (media.style.aspectRatio !== nextRatio) {
              media.style.aspectRatio = nextRatio;
              ratioChanged = true;
            }
          }
          img.dataset.sized = "1";
          if (ratioChanged) currentMasonryGrid?.relayout?.();
        },
      });
      attachRetryableCoverError(imgEl, {
        originalSrc: cardFallbackCoverURL || coverURL,
        fallbackTitle: post.title || "未命名作品",
        sourceUrl: post.sourceUrl,
        onUnobserve: (elNode) => imgRecycleObserver?.unobserve(elNode),
        onReloadSuccess: () => currentMasonryGrid?.relayout?.(),
      });
      ensureImgRecycleObserver()?.observe(imgEl);
    }

    const saveBtn = el("button", {
      type: "button",
      class: "pp-hover-btn is-primary",
      "data-save-btn-post": post.id,
      onClick: async (e) => {
        e.stopPropagation();
        if (saveBtn.disabled) return;
        saveBtn.disabled = true;
        saveBtn.textContent = "收藏中…";
        try {
          const res = await api("POST", `/api/viral/radar/posts/${encodeURIComponent(post.id)}/save`, {});
          post.savedViralId = res?.item?.id || "saved";
          markRadarPostReadLive(post, { skipApi: true });
          saveBtn.textContent = "✓ 已进爆款库";
          inkFeedback("已收入爆款库", { icon: "heart", tone: "seal" });
          await loadVault(false);
        } catch (err) {
          toast(err?.message || "收藏失败");
          saveBtn.disabled = false;
          saveBtn.textContent = "★ 收进爆款库";
        }
      },
    }, post.savedViralId ? "✓ 已进爆款库" : "★ 收进爆款库");

    const isOutlier = Number(post.outlierRatio || 0) >= 2.0;
    const growthVal = Number(post.growth24h || 0);
    const isTextOnlyX = !imgEl && post.platform === "x_article";
    const typeBadge = resolveMediaTypeBadge(post);
    const hasRightBadges = Boolean(isOutlier || growthVal > 0 || typeBadge);
    const media = el("div", {
      class: "vr-wf-media" + (isTextOnlyX ? " is-text-quote" : ""),
      style: isTextOnlyX ? {} : aspectStyle,
    },
      imgEl || el("div", { class: "vr-text-cover" + (isTextOnlyX ? " is-x-quote" : "") }, post.summary ? `${post.title}\n${post.summary}` : (post.title || "未命名作品")),
      el("div", { class: "vr-wf-badges-tl" },
        el("span", { class: `vr-plat-badge is-${pInfo.tone}`, style: { position: "static" } }, pInfo.short),
        hasRadarPostLocalContent(post)
          ? el("span", {
              class: "vr-full-pill",
              "data-full-badge-post": post.id,
              title: `已完成单条全量深抓并落盘（${fmtDateShort(post.fullFetchedAt)}）`,
            }, "✓ 已抓全文")
          : null,
        isUnread
          ? el("span", {
              class: "vr-fresh-badge is-new",
              "data-fresh-badge-overlay": post.id,
              title: fresh.isToday ? "今日新增未读" : "未读新动态",
            }, fresh.isToday ? "今日新" : "新")
          : null
      ),
      hasRightBadges
        ? el("div", { class: "vr-wf-badges-tr" },
            growthVal > 0
              ? el("span", {
                  class: "vr-growth-pill is-overlay",
                  title: `近 24 小时预计新增互动 ${fmtCount(growthVal)}`,
                }, `📈 +${fmtCount(growthVal)}/24h`)
              : null,
            isOutlier
              ? el("span", {
                  class: "vr-outlier-pill",
                  style: { position: "static" },
                  title: `互动表现达到该博主近期中位数的 ${post.outlierRatio} 倍`,
                }, `🔥 ${post.outlierRatio}×`)
              : null,
            typeBadge
              ? el("span", {
                  class: `vr-type-pill is-${typeBadge.kind}`,
                  title: typeBadge.title,
                }, typeBadge.label)
              : null
          )
        : null,
      el("div", { class: "pp-card-hover-bar" },
        ...[
          saveBtn,
          (isLongFormArticleForWorkbench(post) && !isVideoContentItem(post))
            ? el("button", {
                type: "button",
                class: "pp-hover-btn",
                title: "导入到文章工作台改写",
                onClick: (e) => {
                  e.stopPropagation();
                  openImportToArticleModal({
                    ...post,
                    title: post.title || "未命名复刻文章",
                    fullText: post.fullText || post.rawText || post.summary || "",
                  }, {
                    radarPost: post,
                  });
                },
              }, "✍️ 改写")
            : null,
          (() => {
            const isCloudOnlyChannels = post.platform === "wechat_channels"
              && !/^https?:\/\/(?:weixin\.qq\.com\/sph\/|channels\.weixin\.qq\.com\/finder-preview\/)/i.test(String(post.sourceUrl || "").trim());
            if (isCloudOnlyChannels) return null;
            const liveDeepCard = activeDeepFetchForPost(post.id);
            const hasLocalCard = hasRadarPostLocalContent(post);
            return el("button", {
              type: "button",
              class: "pp-hover-btn",
              "data-deep-btn-post": post.id,
              disabled: Boolean(liveDeepCard),
              title: hasLocalCard
                ? "本地已有抓取内容 · 点击重新抓取最新正文、配图、视频、字幕与评论"
                : "本地暂无完整内容 · 点击深度抓取正文、配图、视频、字幕与评论",
              onClick: async (e) => {
                e.stopPropagation();
                const b = e.currentTarget;
                const isRefetch = hasRadarPostLocalContent(post);
                b.textContent = isRefetch ? "重抓中…" : "深抓中…";
                b.disabled = true;
                await triggerPostDeepFetch(post, isRefetch);
                syncDeepFetchButtons();
              },
            }, liveDeepCard ? `深抓 ${deepFetchPercent(liveDeepCard)}%` : (hasLocalCard ? "↻ 重抓" : "深度抓取"));
          })(),
          el("button", {
            type: "button",
            class: "pp-hover-btn",
            title: post.isIgnored ? "恢复显示此动态" : "忽略此动态（保留去重与中位数基线）",
            onClick: (e) => {
              e.stopPropagation();
              void toggleRadarPostIgnore(post, !post.isIgnored, card);
            },
          }, post.isIgnored ? "↩ 恢复" : "🙈"),
          el("button", {
            type: "button",
            class: "pp-hover-btn",
            title: "删除此卡片",
            onClick: (e) => {
              e.stopPropagation();
              void deleteRadarPost(post, card);
            },
          }, "🗑"),
        ].filter(Boolean)
      )
    );

    const metrics = renderMetricChips(post.metrics, { maxChips: 5, compact: true });
    const spark = buildMetricSparklineSVG(post.metricSnapshots);
    const card = el("article", {
      class: "vr-card vr-wf-card" + (isUnread ? " is-unread is-fresh-new" : " is-read-dim is-seen-old"),
      dataset: { radarPostId: post.id },
      onClick: () => openRadarPostModal(post, card, { items: state.radarPosts, index: state.radarPosts.indexOf(post), source: "radar" }),
    },
      media,
      el("div", { class: "vr-card-body" },
        isTextOnlyX ? null : el("h3", { class: "vr-card-title" }, post.title || "未命名作品"),
        el("div", { class: "vr-card-meta" },
          el("button", {
            type: "button",
            class: "vr-author-btn",
            title: `只看「${post.authorName || "该博主"}」的作品`,
            onClick: (e) => {
              e.stopPropagation();
              if (!post.accountId) return;
              state.radarAccountId = state.radarAccountId === post.accountId ? "" : post.accountId;
              void resetAndLoadRadarPosts();
            },
          },
            post.authorAvatar
              ? el("img", {
                  class: "vr-mini-ava",
                  src: viralCoverImg(post.authorAvatar, 120),
                  alt: "",
                  loading: "lazy",
                  "data-local-fallback": "1",
                  onError: (ev) => { ev.currentTarget.style.display = "none"; },
                })
              : null,
            el("span", { class: "vr-author" }, post.authorName || "对标博主")
          ),
          el("div", { class: "vr-card-meta-right" },
            el("span", { class: "vr-seen-pill", "data-read-pill-post": post.id, hidden: isUnread }, "已读"),
            timeDisplay
              ? el("span", {
                  class: "vr-time-badge" + (isUnread && fresh.isRecentTime ? " is-fresh" : (!isUnread ? " is-old" : "")),
                  "data-fresh-time-post": post.id,
                  title: tm.cardTitle || undefined,
                }, timeDisplay)
              : null
          )
        ),
        renderAccountLearnTagsRow(post.accountLearnTags),
        (metrics.length || spark) ? el("div", { class: "vr-metrics-row" }, ...metrics, spark) : null
      )
    );
    return card;
  }

  function extractSubtitleText(raw) {
    const s = String(raw || "");
    const idx = s.indexOf("【视频字幕】");
    if (idx < 0) return "";
    return s.slice(idx + "【视频字幕】".length).trim();
  }

  function renderTopCommentsSection(topComments) {
    const cleanComments = Array.isArray(topComments)
      ? topComments.filter((c) => c && /[\p{L}\p{N}]/u.test(String(c.content || "").replace(/[\u200B-\u200D\uFEFF\u2060]/g, "").trim()))
      : [];
    if (!cleanComments.length) return null;
    const copyCommentsText = () =>
      cleanComments.map((c, idx) => `${idx + 1}. ${c.author || "网友"}${c.likes > 0 ? ` (♥ ${fmtCount(c.likes)})` : ""}：${c.content}`).join("\n");
    return el("section", { class: "vr-radar-comments" },
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", marginBottom: "8px" } },
        el("strong", { style: { fontSize: "13px", color: "var(--ink)" } }, `热门评论 (${cleanComments.length})`),
        el("button", {
          type: "button",
          class: "btn-link",
          style: { fontSize: "12px" },
          onClick: async () => toast(await copyText(copyCommentsText()) ? "✓ 已复制热评" : "复制失败"),
        }, "复制热评")
      ),
      el("div", { class: "vr-radar-comments-list" },
        ...cleanComments.map((cm) =>
          el("div", { class: "vr-radar-comment-item" },
            el("div", { class: "row", style: { justifyContent: "space-between", gap: "8px", fontSize: "12px" } },
              el("strong", { style: { color: "var(--ink-muted)", fontWeight: 600 } }, cm.author || "网友"),
              cm.likes > 0 ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, `♥ ${fmtCount(cm.likes)}`) : null
            ),
            el("div", { class: "vr-comment-text" }, cm.content)
          )
        )
      )
    );
  }

  async function openRadarPostModal(initialPost, initialCardEl, navCtx = null) {
    const navSource = navCtx?.source || (initialPost?._cloudSource) || (initialPost?.accountId === "rank_feed" ? "ranks" : "radar");
    const isCloudSeries = navSource === "ranks" || navSource === "topic" || navSource === "archive";
    const navItems = (Array.isArray(navCtx?.items) && navCtx.items.length > 0)
      ? navCtx.items
      : (isCloudSeries ? [initialPost] : (state.radarPosts.some((p) => p.id === initialPost?.id) ? state.radarPosts : [initialPost]));
    let curIndex = typeof navCtx?.index === "number" && navCtx.index >= 0 && navCtx.index < navItems.length
      ? navCtx.index
      : Math.max(0, navItems.findIndex((p) => p && initialPost && p.id === initialPost.id));
    let post = navItems[curIndex] || initialPost;
    let cardEl = initialCardEl;

    const hydratePostState = () => {
      if (!post) return;
      const freshRadar = state.radarPosts.find((p) => p.id === post.id);
      if (freshRadar && freshRadar !== post) {
        Object.assign(post, freshRadar);
      }
      const postYtVid = post.platform === "youtube" ? extractYouTubeVid(post.sourceUrl) : "";
      const postBiliBvid = post.platform === "bilibili" ? extractBilibiliBvid(post.sourceUrl || post.canonicalKey) : "";
      const postXStatusId = post.platform === "x_article" ? extractXStatusId(post.sourceUrl || post.canonicalKey) : "";
      const postHasLocalFile = Boolean(post.videoUrl && !/^https?:\/\//i.test(String(post.videoUrl)) && !String(post.videoUrl).startsWith("/"));
      if (!postHasLocalFile) {
        if (postYtVid && cachedYouTubeVideoPaths.get(postYtVid)) {
          post.videoUrl = cachedYouTubeVideoPaths.get(postYtVid);
        } else if (postBiliBvid && cachedBilibiliVideoPaths.get(postBiliBvid)) {
          post.videoUrl = cachedBilibiliVideoPaths.get(postBiliBvid);
        } else if (postXStatusId && cachedXVideoPaths.get(postXStatusId)) {
          post.videoUrl = cachedXVideoPaths.get(postXStatusId);
        } else {
          const vMatch = (state.vaultItems || []).find((x) =>
            (post.savedViralId && x.id === post.savedViralId) ||
            (post.canonicalKey && x.canonicalKey === post.canonicalKey) ||
            (postYtVid && x.platform === "youtube" && extractYouTubeVid(x.sourceUrl) === postYtVid) ||
            (postBiliBvid && x.platform === "bilibili" && extractBilibiliBvid(x.sourceUrl || x.canonicalKey) === postBiliBvid) ||
            (postXStatusId && x.platform === "x_article" && extractXStatusId(x.sourceUrl || x.canonicalKey) === postXStatusId)
          );
          if (vMatch?.videoPath) {
            post.videoUrl = vMatch.videoPath;
            if (postYtVid) cachedYouTubeVideoPaths.set(postYtVid, vMatch.videoPath);
            if (postBiliBvid) cachedBilibiliVideoPaths.set(postBiliBvid, vMatch.videoPath);
            if (postXStatusId) cachedXVideoPaths.set(postXStatusId, vMatch.videoPath);
          }
        }
      }
      if (!post.isRead && !post._isNormalizedCloudPost && post.accountId !== "rank_feed") {
        markRadarPostReadLive(post);
      }
    };
    hydratePostState();

    const models = await ensureModels();
    let translatedTitle = "";
    let translatedBody = "";
    let showZh = false;

    const shell = el("div", { class: "vr-studio-shell" });
    let modalStageCleanups = [];
    let unbindDetailKeys = null;
    let triggerModalSave = null;
    const runModalCleanups = () => {
      for (const fn of modalStageCleanups) {
        try { fn(); } catch {}
      }
      modalStageCleanups = [];
    };

    const stepPost = (delta) => {
      const nextIdx = curIndex + delta;
      if (nextIdx < 0 || nextIdx >= navItems.length) return;
      curIndex = nextIdx;
      post = navItems[curIndex];
      cardEl = bodyEl?.querySelector?.(`[data-radar-post-id="${CSS.escape(post.id)}"]`) || null;
      translatedTitle = "";
      translatedBody = "";
      showZh = false;
      hydratePostState();
      renderModalContent();
    };

    const ensureMaterializedRadarPost = async () => {
      if (!post._isNormalizedCloudPost || post._materializedRadarId) return post;
      try {
        const payload = {
          ...(post._rawCloudItem || post),
          metrics: post.metrics,
          mediaUrls: post.mediaUrls,
        };
        const res = await api("POST", "/api/viral/cloud/open-item", payload);
        if (res?.post) {
          const keepMetrics = { ...(res.post.metrics || {}), ...(post.metrics || {}) };
          const keepMedia = (Array.isArray(post.mediaUrls) && post.mediaUrls.length) ? post.mediaUrls : (res.post.mediaUrls || []);
          Object.assign(post, res.post, {
            metrics: keepMetrics,
            mediaUrls: keepMedia,
            _materializedRadarId: res.post.id,
          });
        }
      } catch (err) {
        toast(err?.message || "初始化条目失败");
      }
      return post;
    };

    function renderModalContent() {
      runModalCleanups();
      clear(shell);
      const pInfo = platformInfo(post.platform);
      const postYtVid = post.platform === "youtube" ? extractYouTubeVid(post.sourceUrl) : "";
      const postBiliBvid = post.platform === "bilibili" ? extractBilibiliBvid(post.sourceUrl || post.canonicalKey) : "";
      const postXStatusId = post.platform === "x_article" ? extractXStatusId(post.sourceUrl || post.canonicalKey) : "";
      const isCloudOrigin = isCloudSeries || Boolean(post._isNormalizedCloudPost) || post.accountId === "rank_feed";
      const { headline, bodyText, fullText, mediaUrls } = extractPostReadingContent(post);
      const matchedVault = findMatchingVaultItemForRadarPost(post);
      const vaultLocalImgs = Array.isArray(matchedVault?.imagePaths)
        ? matchedVault.imagePaths.filter((p) => p && !isLikelyNonImageViralMediaUrl(p))
        : (matchedVault?.coverPath && !mediaUrls.length ? [matchedVault.coverPath] : []);
      const isWechatGallery = post.platform === "wechat_article" && post.contentType === "gallery";
      const isEditorialArticle = !isWechatGallery && (post.platform === "wechat_article" || post.platform === "rss" || post.platform === "web");
      const slideCountEst = Math.max(mediaUrls.length, vaultLocalImgs.length);
      const rawDispBody = (showZh && translatedBody) ? translatedBody : (bodyText || fullText || post.summary || "");
      const rawCopyBody = (showZh && translatedBody) ? translatedBody : (fullText || bodyText || post.summary || post.title || "");
      const dispTitle = (showZh && translatedTitle) ? translatedTitle : (headline || post.title || "未命名作品");
      const dispBody = (!isEditorialArticle && slideCountEst > 0)
        ? stripGalleryMarkdownMediaFromBody(rawDispBody)
        : rawDispBody;
      const copyBody = (!isEditorialArticle && slideCountEst > 0)
        ? (stripGalleryMarkdownMediaFromBody(rawCopyBody) || dispTitle)
        : rawCopyBody;
      const liveDeep = activeDeepFetchForPost(post.id);
      const latestPostJob = state.deepFetchJobs.find((j) => j.postId === post.id);
      const errDeep = !liveDeep && latestPostJob && latestPostJob.status === "error" ? latestPostJob : null;

      let radarSlides;
      if (vaultLocalImgs.length > 0 && (vaultLocalImgs.length >= mediaUrls.length || !mediaUrls.length)) {
        radarSlides = vaultLocalImgs.map((lp, idx) => {
          const remoteRaw = String(mediaUrls[idx] || "").trim();
          const isLocalHttp = /^https?:\/\//i.test(String(lp || ""));
          return {
            src: isLocalHttp ? viralCoverImg(lp) : localImg(lp, 1080),
            thumbSrc: isLocalHttp ? viralCoverImg(lp) : localImg(lp, 200),
            fullSrc: isLocalHttp ? viralCoverImg(lp) : localImg(lp, 2400),
            localPath: (!isLocalHttp && !String(lp || "").startsWith("/")) ? lp : "",
            remoteUrl: remoteRaw || (isLocalHttp ? lp : ""),
            remoteFallbackSrc: /^https?:\/\//i.test(remoteRaw) ? viralCoverImg(remoteRaw) : "",
          };
        });
      } else {
        radarSlides = mediaUrls.map((u, idx) => {
          const raw = String(u || "").trim();
          const isHttp = /^https?:\/\//i.test(raw);
          const pairedLocal = (vaultLocalImgs.length === mediaUrls.length) ? vaultLocalImgs[idx] : "";
          if (pairedLocal && !/^https?:\/\//i.test(pairedLocal)) {
            return {
              src: localImg(pairedLocal, 1080),
              thumbSrc: localImg(pairedLocal, 200),
              fullSrc: localImg(pairedLocal, 2400),
              localPath: pairedLocal,
              remoteUrl: isHttp ? raw : "",
              remoteFallbackSrc: isHttp ? viralCoverImg(raw) : "",
            };
          }
          return {
            src: isHttp ? viralCoverImg(raw) : localImg(raw, 1080),
            thumbSrc: isHttp ? viralCoverImg(raw) : localImg(raw, 200),
            fullSrc: isHttp ? viralCoverImg(raw) : localImg(raw, 2400),
            localPath: (!isHttp && !raw.startsWith("/")) ? raw : "",
            remoteUrl: isHttp ? raw : "",
            remoteFallbackSrc: "",
          };
        });
      }
      const radarHasVideo = post.contentType === "video" || Boolean(post.videoUrl) || Boolean(resolveEmbedVideo(post.platform, post.sourceUrl));
      const hasMedia = !isEditorialArticle && (radarSlides.length > 0 || radarHasVideo);

      // Sync dialog size class: editorial articles use full-height wide reader; short text-only posts use compact modal (#549, #552).
      const dlgEl = document.getElementById("app-dialog");
      if (dlgEl && dlgEl.classList.contains("modal-viral-studio")) {
        dlgEl.classList.toggle("is-editorial-modal", isEditorialArticle);
        dlgEl.classList.toggle("is-text-only-modal", !hasMedia && !isEditorialArticle);
      }

      const hasLocalPost = hasRadarPostLocalContent(post);
      const validSourceUrl = /^https?:\/\//i.test(String(post.sourceUrl || "").trim()) ? String(post.sourceUrl).trim() : "";
      const hasFreeChannelsShareURL = post.platform === "wechat_channels"
        && /^https?:\/\/(?:weixin\.qq\.com\/sph\/|channels\.weixin\.qq\.com\/finder-preview\/)/i.test(validSourceUrl);
      const isSphVideoDownloadable = post.platform === "wechat_channels"
        && /^https?:\/\/(?:weixin\.qq\.com\/sph\/|channels\.weixin\.qq\.com\/finder-preview\/pages\/sph\b)/i.test(validSourceUrl);
      const isUnfetchableChannels = post.platform === "wechat_channels" && !post.videoUrl && !isSphVideoDownloadable;
      const isCloudWechatPost = post.platform === "wechat_channels" && !hasFreeChannelsShareURL;
      const isXhsTokenless = post.platform === "xiaohongshu"
        && !hasLocalPost
        && (!validSourceUrl || !/[?&]xsec_token=[^&]+/i.test(validSourceUrl));
      const canDeepFetch = Boolean(validSourceUrl && !isCloudWechatPost && !isXhsTokenless);
      const isFreeWechatArticle = post.platform === "wechat_article";
      const isFreeDirectChannels = hasFreeChannelsShareURL;
      const channelsAuthorHint = post.authorName ? `「${post.authorName}」` : "该作者";

      let radarMediaStage = null;
      let radarBiliCaching = false;
      const runRadarBilibiliCacheMP4 = async () => {
        if (radarBiliCaching || !post.sourceUrl) return;
        radarBiliCaching = true;
        const steps = ["解析 B 站视频", "下载原视频", "保存到电脑"];
        radarMediaStage?.setParsingState?.({ active: true, stage: "parsing", step: 0, pct: 18, steps, label: "正在解析 B 站高清视频…" });
        try {
          const timer = window.setTimeout(() => {
            if (radarBiliCaching) {
              radarMediaStage?.setParsingState?.({ active: true, stage: "parsing", step: 1, pct: 55, steps, label: "正在下载 B 站原视频到电脑，完成后支持离线播放与手动截帧…" });
            }
          }, 1200);
          const res = await api("POST", "/api/viral/bilibili/cache-mp4", {
            sourceUrl: post.sourceUrl,
            itemId: post.savedViralId && post.savedViralId !== "saved" ? post.savedViralId : "",
            postId: post.id,
          });
          window.clearTimeout(timer);
          radarBiliCaching = false;
          if (res?.videoPath) {
            post.videoUrl = res.videoPath;
            const bv = res.bvid || postBiliBvid;
            if (bv) cachedBilibiliVideoPaths.set(bv, res.videoPath);
            for (const rp of state.radarPosts) {
              if (rp.id === post.id || (bv && rp.platform === "bilibili" && extractBilibiliBvid(rp.sourceUrl || rp.canonicalKey) === bv)) {
                rp.videoUrl = res.videoPath;
              }
            }
            for (const x of (state.vaultItems || [])) {
              if ((post.savedViralId && x.id === post.savedViralId) || (bv && x.platform === "bilibili" && extractBilibiliBvid(x.sourceUrl || x.canonicalKey) === bv)) {
                x.videoPath = res.videoPath;
              }
            }
            const mb = res.size > 0 ? `（${(res.size / (1024 * 1024)).toFixed(1)} MB）` : "";
            toast(`✓ 已下载 B 站原视频到电脑${mb}：支持离线播放与手动截帧`);
            renderModalContent();
            return;
          }
          radarMediaStage?.setParsingState?.({ active: false });
        } catch (err) {
          radarBiliCaching = false;
          radarMediaStage?.setParsingState?.({ active: false });
          toast(err?.message || "缓存 B 站本地视频失败");
        }
      };

      const startRadarYouTubeCache = () => {
        radarMediaStage?.setParsingState?.({ active: true, stage: "parsing", step: 0, pct: 12, label: "正在解析 YouTube 视频流…" });
        void autoCacheYouTubeVideoAfterFetch({
          sourceUrl: post.sourceUrl,
          itemId: post.savedViralId && post.savedViralId !== "saved" ? post.savedViralId : "",
          postId: post.id,
          title: post.title || "",
        }).then((cached) => {
          if (cached?.videoPath) {
            post.videoUrl = cached.videoPath;
            renderModalContent();
          } else {
            radarMediaStage?.setParsingState?.({ active: false });
          }
        });
        const liveEntry = postYtVid ? activeYouTubeCaches.get(postYtVid) : null;
        if (liveEntry) {
          const onProg = (msg, pct) => radarMediaStage?.setParsingState?.({
            active: true,
            stage: pct >= 100 ? "done" : "parsing",
            step: pct >= 40 ? 2 : (pct >= 25 ? 1 : 0),
            pct: pct || 25,
            label: msg,
          });
          liveEntry.listeners.add(onProg);
          modalStageCleanups.push(() => liveEntry.listeners.delete(onProg));
        }
      };

      let radarSphCaching = false;
      const runRadarSphVideoParse = async () => {
        if (radarSphCaching) return;
        radarSphCaching = true;
        const steps = ["解析视频", "下载原视频", "保存到电脑"];
        radarMediaStage?.setParsingState?.({ active: true, stage: "parsing", step: 0, pct: 18, steps, label: "正在获取视频号原视频…" });
        const timer = window.setTimeout(() => {
          if (radarSphCaching) {
            radarMediaStage?.setParsingState?.({ active: true, stage: "parsing", step: 1, pct: 56, steps, label: "正在下载视频号原视频到本机，完成后支持离线播放与手动截帧…" });
          }
        }, 1200);
        try {
          const res = await api("POST", "/api/viral/wechat-channels/cache-mp4", {
            sourceUrl: post.sourceUrl,
            itemId: post.savedViralId && post.savedViralId !== "saved" ? post.savedViralId : "",
            postId: post.id,
          });
          window.clearTimeout(timer);
          radarSphCaching = false;
          if (res?.videoPath) {
            post.videoUrl = res.videoPath;
            for (const rp of state.radarPosts) {
              if (rp.id === post.id) rp.videoUrl = res.videoPath;
            }
            for (const x of (state.vaultItems || [])) {
              if (post.savedViralId && x.id === post.savedViralId) x.videoPath = res.videoPath;
            }
            const mb = res.size > 0 ? `（${(res.size / (1024 * 1024)).toFixed(1)} MB）` : "";
            toast(`✓ 已下载视频号原视频${mb}：支持离线播放与手动截帧`);
            renderModalContent();
            return;
          }
          radarMediaStage?.setParsingState?.({ active: false });
        } catch (err) {
          window.clearTimeout(timer);
          radarSphCaching = false;
          radarMediaStage?.setParsingState?.({ active: false });
          const useCloud = await confirmModal({
            title: "直连通道暂不可用",
            tone: "warn",
            message: `${err?.message || "直连通道当前繁忙或维护中"}。\n是否改用云端解析下载原视频？`,
            confirmText: "改用云端解析",
            cancelText: "稍后再试",
          });
          if (useCloud) {
            await triggerCloudPostDetailWithConfirm(post, {
              isVideoDownload: true,
              openWallet: cloudCardCallbacks.openWallet,
              onStageChange: (st) => radarMediaStage?.setParsingState?.(st),
              onUpdated: () => renderModalContent(),
            });
          }
        }
      };

      let radarXCaching = false;
      const postHasLocalVideo = Boolean(post.videoUrl && !/^https?:\/\//i.test(String(post.videoUrl)) && !String(post.videoUrl).startsWith("/"));
      const isRadarXVideoDownloadable = post.platform === "x_article"
        && !postHasLocalVideo
        && Boolean(postXStatusId || /^https?:\/\//i.test(String(post.videoUrl || "").trim()));
      const runRadarXCacheMP4 = async () => {
        if (radarXCaching || (!post.sourceUrl && !post.videoUrl)) return;
        radarXCaching = true;
        const steps = ["解析 X 视频直链", "下载原视频 MP4", "保存到电脑"];
        radarMediaStage?.setParsingState?.({ active: true, stage: "parsing", step: 0, pct: 18, steps, label: "正在解析 X 高清 MP4 视频直链（无需打开浏览器）…" });
        const timer = window.setTimeout(() => {
          if (radarXCaching) {
            radarMediaStage?.setParsingState?.({ active: true, stage: "parsing", step: 1, pct: 56, steps, label: "正在下载 X 原视频 MP4 到电脑，完成后支持离线播放与手动截帧…" });
          }
        }, 1200);
        try {
          const res = await api("POST", "/api/viral/x/cache-mp4", {
            sourceUrl: post.sourceUrl || "",
            videoUrl: /^https?:\/\//i.test(String(post.videoUrl || "").trim()) ? post.videoUrl : "",
            itemId: post.savedViralId && post.savedViralId !== "saved" ? post.savedViralId : "",
            postId: post.id,
          });
          window.clearTimeout(timer);
          radarXCaching = false;
          if (res?.videoPath) {
            post.videoUrl = res.videoPath;
            const xid = res.statusId || postXStatusId;
            if (xid) cachedXVideoPaths.set(xid, res.videoPath);
            for (const rp of state.radarPosts) {
              if (rp.id === post.id || (xid && rp.platform === "x_article" && extractXStatusId(rp.sourceUrl || rp.canonicalKey) === xid)) {
                rp.videoUrl = res.videoPath;
              }
            }
            for (const x of (state.vaultItems || [])) {
              if ((post.savedViralId && x.id === post.savedViralId) || (xid && x.platform === "x_article" && extractXStatusId(x.sourceUrl || x.canonicalKey) === xid)) {
                x.videoPath = res.videoPath;
              }
            }
            const mb = res.size > 0 ? `（${(res.size / (1024 * 1024)).toFixed(1)} MB）` : "";
            toast(`✓ 已下载 X 原视频到电脑${mb}：支持离线播放与手动截帧`);
            renderModalContent();
            return;
          }
          radarMediaStage?.setParsingState?.({ active: false });
        } catch (err) {
          window.clearTimeout(timer);
          radarXCaching = false;
          radarMediaStage?.setParsingState?.({ active: false });
          toast(err?.message || "下载 X 本地视频失败");
        }
      };

      const leftPane = hasMedia
        ? (() => {
            radarMediaStage = createMediaStage({
              slides: radarSlides,
              posterSrc: radarSlides[0]?.src || (post.coverUrl ? viralCoverImg(post.coverUrl) : ""),
              videoSrc: post.videoUrl ? viralVideoSrc(post.videoUrl) : "",
              videoPath: (post.videoUrl && !/^https?:\/\//i.test(post.videoUrl) && !post.videoUrl.startsWith("/")) ? post.videoUrl : "",
              videoUrl: post.videoUrl || "",
              title: dispTitle,
              sourceUrl: post.sourceUrl || "",
              platform: post.platform,
              contentType: post.contentType,
              durationSec: post.metrics?.durationSec || 0,
              hasLocalContent: hasLocalPost,
              videoUnavailableHint: isUnfetchableChannels
                ? `受微信视频号限制，对标雷达暂不提供视频流 · 按右侧 3 步复制分享链接即可解析高清原视频`
                : "",
              onRequestVideoFetch: (!isUnfetchableChannels && !post.videoUrl && (!resolveEmbedVideo(post.platform, post.sourceUrl) || post.platform === "youtube" || post.platform === "bilibili"))
                ? () => {
                    if (isSphVideoDownloadable) {
                      void runRadarSphVideoParse();
                      return;
                    }
                    if (isRadarXVideoDownloadable) {
                      void runRadarXCacheMP4();
                      return;
                    }
                    if (post.platform === "bilibili" && post.sourceUrl) {
                      void runRadarBilibiliCacheMP4();
                      return;
                    }
                    if (post.platform === "youtube" && post.fullFetchedAt && post.sourceUrl) {
                      startRadarYouTubeCache();
                      return;
                    }
                    void triggerPostDeepFetch(post, true);
                    renderModalContent();
                  }
                : null,
              onRegisterCleanup: (fn) => modalStageCleanups.push(fn),
            });
            // If YouTube MP4 is already being cached in the background right now, attach live overlay immediately (#584).
            const activeYt = (!post.videoUrl && postYtVid) ? activeYouTubeCaches.get(postYtVid) : null;
            if (activeYt) {
              const syncYtOverlay = (msg, pct) => radarMediaStage?.setParsingState?.({
                active: true,
                stage: pct >= 100 ? "done" : "parsing",
                step: pct >= 40 ? 2 : (pct >= 25 ? 1 : 0),
                pct: pct || 45,
                label: msg,
              });
              syncYtOverlay(activeYt.msg, activeYt.pct);
              activeYt.listeners.add(syncYtOverlay);
              modalStageCleanups.push(() => activeYt.listeners.delete(syncYtOverlay));
            }
            return el("div", { class: "vr-studio-media" }, radarMediaStage);
          })()
        : null;

      const cloudVideoBtn = (isSphVideoDownloadable && !post.videoUrl)
        ? el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            title: "下载视频号无水印原视频到电脑（支持离线播放与手动截帧）",
            onClick: async () => {
              cloudVideoBtn.disabled = true;
              await runRadarSphVideoParse();
              cloudVideoBtn.disabled = false;
            },
          }, "⬇ 下载本地视频")
        : null;
      const radarXVideoBtn = (isRadarXVideoDownloadable && (post.contentType === "video" || /^https?:\/\//i.test(String(post.videoUrl || ""))))
        ? el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            title: "直接解析并下载 X 高清原视频 MP4 到电脑（无需打开浏览器，支持离线播放与手动截帧）",
            onClick: async () => {
              radarXVideoBtn.disabled = true;
              await runRadarXCacheMP4();
              radarXVideoBtn.disabled = false;
            },
          }, "⬇ 下载 X 本地视频")
        : null;
      const deepBtn = !canDeepFetch
        ? null
        : el("button", {
            type: "button",
            class: "btn btn-sm" + (!hasLocalPost && !liveDeep ? " btn-primary" : ""),
            disabled: Boolean(liveDeep),
            title: isFreeWechatArticle
              ? "直连抓取公众号原文、封面图与全部配图，抓完自动收入「我的爆款库」"
              : (isFreeDirectChannels
                  ? "直连刷新视频号完整文案与互动数据"
                  : "独立轨道深抓完整正文、全套配图、视频、标签与热门评论，完成后自动收入「我的爆款库」"),
            onClick: async () => {
              deepBtn.disabled = true;
              deepBtn.textContent = "深抓 8%";
              await ensureMaterializedRadarPost();
              await triggerPostDeepFetch(post, hasRadarPostLocalContent(post));
              syncDeepFetchButtons();
              renderModalContent();
            },
          }, liveDeep
            ? `深抓 ${deepFetchPercent(liveDeep)}%`
            : (hasLocalPost ? "↻ 重抓" : (errDeep ? "重试深抓" : "深度抓取")));

      // ---------- Continuous-Browsing Navigation Header ----------
      const navHeaderBar = buildDetailNavBar({
        index: curIndex,
        total: navItems.length,
        sourceLabel: isCloudOrigin ? (post._cloudSourceLabel || "云端榜单") : "对标雷达",
        hintText: navItems.length > 1 ? "J/K 切条 · S 收藏 · Esc 关闭" : "S 收藏 · Esc 关闭",
        onPrev: navItems.length > 1 ? () => stepPost(-1) : null,
        onNext: navItems.length > 1 ? () => stepPost(1) : null,
        onClose: () => {
          activeModalDeepFetchHook = null;
          closeModal();
        },
      });

      // ---------- Right Top Sticky Author Bar (XHS-style) ----------
      const authorLabel = post.authorName || (isCloudOrigin ? "榜单作者" : "对标博主");
      const handleLabel = post.authorHandle ? `@${post.authorHandle.replace(/^@/, "")}` : "";
      const followersNum = Number(post.metrics?.followers || 0);
      const likesNum = Number(post.metrics?.likes || 0);
      const lfRatio = followersNum > 0 && likesNum > 0 ? likesNum / followersNum : 0;
      const topBar = el("div", { class: "vr-studio-head vr-radar-head" },
        el("div", { class: "vr-radar-author-row" },
          post.authorAvatar
            ? el("img", {
                class: "vr-radar-head-ava",
                src: viralCoverImg(post.authorAvatar, 120),
                alt: "",
                "data-local-fallback": "1",
                onError: (ev) => { ev.currentTarget.style.display = "none"; },
              })
            : null,
          el("div", { class: "vr-radar-author-meta" },
            el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
              post.rank > 0 ? el("span", { class: "vr-rank-pill-inline" }, `#${post.rank}`) : null,
              el("strong", { class: "vr-radar-author-name" }, authorLabel),
              el("span", { class: `vr-plat-badge is-${pInfo.tone}`, style: { position: "static" } }, pInfo.short),
              followersNum > 0 ? el("span", { class: "vr-metric-chip" }, `粉 ${fmtCount(followersNum)}`) : null,
              lfRatio >= 0.3
                ? el("span", { class: "vr-metric-chip vr-ratio-pill" + (lfRatio >= 1.5 ? " is-hot" : "") }, `赞粉比 ${lfRatio >= 10 ? Math.round(lfRatio) : lfRatio.toFixed(1).replace(/\.0$/, "")}×`)
                : null,
              post.platform === "wechat_article"
                ? (isWechatGallery
                    ? el("span", {
                        class: "vr-wx-kind-tag is-gallery",
                        title: "微信小绿书/多图图文，适合点击「✦ 做同款图文」到生图工作台复刻",
                      }, "🖼 图文 · 适合生图")
                    : el("span", {
                        class: "vr-wx-kind-tag is-article",
                        title: "公众号普通长文，适合导入文章工作台改写",
                      }, "📄 长文"))
                : null,
              hasLocalPost ? el("span", { class: "vr-full-tag", title: `已完成单条全量深抓：${fmtDateShort(post.fullFetchedAt)}` }, "已全量") : null,
              (post.videoUrl && !/^https?:\/\//i.test(String(post.videoUrl)))
                ? el("span", { class: "vr-saved-pill", title: "原视频已缓存到本机，支持离线播放与手动截帧" }, "💾 本机已缓存")
                : null,
              post.savedViralId ? el("span", { class: "vr-saved-pill", title: "已保存在「我的爆款库」" }, "✓ 已入爆款库") : null,
              Number(post.outlierRatio || 0) >= 2.0
                ? el("span", { class: "vr-outlier-pill", style: { position: "static" } }, `🔥 ${post.outlierRatio}×`)
                : null
            ),
            handleLabel && handleLabel !== `@${authorLabel}`
              ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, handleLabel)
              : null
          )
        ),
        el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexShrink: 0 } },
          (() => {
            const ext = resolveExternalPostLink(post);
            return ext
              ? el("button", {
                  type: "button",
                  class: "btn btn-sm",
                  title: ext.title,
                  onClick: () => openURL(ext.url),
                }, ext.isSearchFallback ? ext.label : "原帖 ↗")
              : null;
          })()
        )
      );

      // ---------- Right Independently Scrollable Reader Column ----------
      const rightScroll = el("div", { class: "vr-studio-scroll vr-radar-scroll" + (isEditorialArticle ? " vr-ed-scroll" : "") });
      const contentHost = isEditorialArticle ? el("article", { class: "vr-ed-article" }) : rightScroll;

      if (isEditorialArticle && post.coverUrl) {
        const edCoverImg = el("img", {
          src: viralCoverImg(post.coverUrl),
          alt: dispTitle,
          "data-local-fallback": "1",
        });
        attachRetryableCoverError(edCoverImg, {
          originalSrc: viralCoverImg(post.coverUrl),
          fallbackTitle: dispTitle,
          sourceUrl: post.sourceUrl,
        });
        contentHost.append(el("div", { class: "vr-ed-cover" }, edCoverImg));
      }

      contentHost.append(el(isEditorialArticle ? "h2" : "h3", { class: isEditorialArticle ? "vr-ed-title" : "vr-studio-title" }, dispTitle));
      const detailLearnRow = renderAccountLearnTagsRow(post.accountLearnTags);
      if (detailLearnRow) contentHost.append(detailLearnRow);

      if (isUnfetchableChannels && !liveDeep && !errDeep) {
        contentHost.append(
          el("div", { class: "vr-sph-guide" },
            el("div", { class: "vr-sph-guide-head" },
              el("strong", null, "🎬 如何获取这条视频号的高清视频？"),
              el("span", { class: "muted", style: { fontSize: "12px" } }, "受微信视频号平台限制，对标雷达仅同步封面、文案与互动数据；如需下载完整视频播放或截帧复刻，只需 3 步：")
            ),
            el("ol", { class: "vr-sph-guide-steps" },
              el("li", null,
                el("strong", null, "微信复制链接："),
                `在微信客户端打开${channelsAuthorHint}的这条视频，点击分享按钮 → 选择「复制链接」（获取 `,
                el("code", null, "weixin.qq.com/sph/..."),
                " 分享链）。"
              ),
              el("li", null,
                el("strong", null, "爆款库链接收录："),
                "前往「爆款 → 我的爆款库 → 链接收录」，粘贴链接即可自动抓取封面、文案与互动数据并入库。"
              ),
              el("li", null,
                el("strong", null, "详情页下载原视频："),
                "在我的爆款库打开该视频详情页，点击「⬇ 下载本地视频」，即可获取可播放、可截帧复刻的高清原视频。"
              )
            ),
            el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap", justifyContent: "flex-end", marginTop: "6px" } },
              post.authorName
                ? el("button", {
                    type: "button",
                    class: "btn btn-sm",
                    onClick: async () => toast(await copyText(post.authorName) ? `✓ 已复制博主名「${post.authorName}」，可去微信搜索` : "复制失败"),
                  }, `复制博主名「${post.authorName}」`)
                : null,
              el("button", {
                type: "button",
                class: "btn btn-primary btn-sm",
                onClick: () => {
                  activeModalDeepFetchHook = null;
                  closeModal();
                  state.tab = "vault";
                  updateHeader();
                  renderBody();
                  openManualAddModal();
                },
              }, "去「链接收录」粘贴 →")
            )
          )
        );
      } else if (isXhsTokenless && !liveDeep) {
        const xhsSearchLink = resolveExternalPostLink(post);
        contentHost.append(
          el("div", { class: "vr-sph-guide" },
            el("div", { class: "vr-sph-guide-head" },
              el("strong", null, "📕 小红书榜单链接暂不支持直接抓全文"),
              el("span", { class: "muted", style: { fontSize: "12px" } }, "受小红书平台限制，榜单与搜索结果无法在后台直接抓取原文。你可以按以下方式继续创作：")
            ),
            el("ol", { class: "vr-sph-guide-steps" },
              el("li", null,
                el("strong", null, "用当前封面直接做同款（推荐）："),
                "点击右下角「✦ 做同款图文」或「★ 收入爆款库」，即可直接带入标题与高清封面进入生图/拆解流程。"
              ),
              el("li", null,
                el("strong", null, "Chrome 打开原帖一键剪藏全部多图与热评："),
                "点击下方「去小红书搜原贴 ↗」进入详情页后，点浏览器右上角「🧩 手绘风灵感捕手」即可完整抓取多图、正文与热评。"
              ),
              el("li", null,
                el("strong", null, "或粘贴分享链入库："),
                "在手机端/网页端点击「分享 → 复制链接」，前往「我的爆款库 → 链接收录」粘贴即可。"
              )
            ),
            el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap", justifyContent: "flex-end", marginTop: "6px" } },
              xhsSearchLink?.url
                ? el("button", {
                    type: "button",
                    class: "btn btn-sm",
                    title: xhsSearchLink.title,
                    onClick: () => openURL(xhsSearchLink.url),
                  }, "🔍 去小红书搜原贴 ↗")
                : null,
              el("button", {
                type: "button",
                class: "btn btn-primary btn-sm",
                onClick: () => {
                  activeModalDeepFetchHook = null;
                  closeModal();
                  state.tab = "vault";
                  updateHeader();
                  renderBody();
                  openManualAddModal();
                },
              }, "去「链接收录」粘贴 →")
            )
          )
        );
      } else if (!canDeepFetch && !hasLocalPost && !liveDeep) {
        contentHost.append(
          el("div", { class: "vr-deep-cta" },
            el("div", { class: "vr-deep-cta-copy" },
              el("span", { class: "muted", style: { fontSize: "12.5px" } }, "当前条目来源仅提供标题、封面或摘要（未附带可深抓原文直链），可直接点击下方「★ 收入爆款库」或创作按钮继续使用。")
            )
          )
        );
      } else if (deepBtn && (!hasLocalPost || liveDeep || errDeep)) {
        const livePct = liveDeep ? deepFetchPercent(liveDeep) : 0;
        contentHost.append(
          el("div", { class: "vr-deep-cta" + (errDeep ? " is-warn" : "") },
            el("div", { class: "vr-deep-cta-top" },
              el("div", { class: "vr-deep-cta-copy" },
                liveDeep
                  ? el("span", { class: "vr-deep-dot is-live" })
                  : (errDeep ? el("span", { class: "vr-deep-dot is-err" }) : null),
                liveDeep
                  ? el("span", { class: "vr-deep-pct" }, `${livePct}%`)
                  : null,
                el("span", { style: errDeep ? { color: "var(--accent)" } : null },
                  liveDeep
                    ? (liveDeep.message || "独立深抓线正在提取完整正文、全套配图与视频，完成后自动收入爆款库…")
                    : (errDeep
                        ? `上次深抓未完成：${errDeep.error || errDeep.message || "请重试"}`
                        : (isCloudOrigin
                            ? `来自${post._cloudSourceLabel || "云端数据"} · 点击右侧「深度抓取」可拉取完整正文与配图`
                            : (isFreeWechatArticle
                                ? "当前为预览摘要 · 点击右侧「深度抓取」获取完整正文与配图"
                                : (isFreeDirectChannels
                                    ? "当前为视频号分享链预览 · 点击右侧「深度抓取」获取完整文案与互动数据"
                                    : "当前为预览摘要 · 点击右侧「深度抓取」获取完整正文与热评并自动入库"))))
                )
              ),
              liveDeep
                ? el("button", {
                    type: "button",
                    class: "btn-link",
                    style: { fontSize: "12px", flexShrink: 0 },
                    onClick: async () => {
                      await cancelDeepFetchJob(liveDeep.id);
                      renderModalContent();
                    },
                  }, "取消")
                : deepBtn
            ),
            liveDeep
              ? el("div", { class: "vr-deep-progress-track", role: "progressbar", "aria-valuemin": "0", "aria-valuemax": "100", "aria-valuenow": String(livePct) },
                  el("div", { class: "vr-deep-progress-fill", style: { width: `${livePct}%` } })
                )
              : null
          )
        );
      }

      const transBar = renderTranslateBar({
        textToCheck: `${post.title || ""} ${fullText || post.summary || ""}`,
        title: headline || post.title || "",
        body: bodyText || fullText || post.summary || "",
        models,
        translateModelRef: state.translateModelRef,
        onModelChange: (ref) => { state.translateModelRef = ref; saveTransModel(ref); },
        showZh,
        translatedTitle,
        translatedBody,
        onTranslated: ({ titleZh, bodyZh }) => {
          translatedTitle = titleZh;
          translatedBody = bodyZh;
          showZh = true;
          renderModalContent();
        },
        onToggleZh: (nextZh) => {
          showZh = Boolean(nextZh);
          renderModalContent();
        },
      });
      if (transBar) contentHost.append(transBar);

      if (isEditorialArticle) {
        contentHost.append(
          renderMagazineArticleBody({
            title: dispTitle,
            bodyText: dispBody,
            summaryText: post.summary || "",
            coverUrl: post.coverUrl || "",
            mediaUrls: post.mediaUrls || [],
            videoUrl: post.videoUrl || "",
            sourceUrl: post.sourceUrl || "",
            copyTextValue: copyBody,
            onRefetchVideo: async () => {
              await ensureMaterializedRadarPost();
              await triggerPostDeepFetch(post, true);
              renderModalContent();
            },
          })
        );
      } else if (dispBody && dispBody !== dispTitle) {
        contentHost.append(el("div", { class: "vr-radar-body-text" }, dispBody));
      }

      if (Array.isArray(post.tags) && post.tags.length > 0) {
        contentHost.append(
          el("div", { class: "row", style: { gap: "5px", flexWrap: "wrap" } },
            ...post.tags.map((t) => el("span", { class: "vr-radar-tag" }, `#${t}`))
          )
        );
      }

      const metaParts = [];
      const tm = resolveRadarTimeMeta(post);
      if (tm.detailText) metaParts.push(tm.detailText);
      if (post.group) metaParts.push(`赛道 · ${post.group}`);
      if (radarSlides.length > 1) metaParts.push(`共 ${radarSlides.length} 张配图`);
      if (metaParts.length) {
        contentHost.append(el("div", { class: "vr-radar-meta-line muted" }, metaParts.join(" · ")));
      }

      const commentsSection = renderTopCommentsSection(post.topComments);
      if (commentsSection) contentHost.append(commentsSection);
      if (isEditorialArticle) rightScroll.append(contentHost);

      // ---------- Sticky Bottom Metrics & Action Dock ----------
      const hasTranslatedToSave = Boolean(showZh && translatedBody);
      const isLongFormRadar = isLongFormArticleForWorkbench(post);

      const performSaveToVault = async () => {
        if (post.savedViralId && !hasTranslatedToSave) {
          let found = state.vaultItems.find((v) => v.id === post.savedViralId);
          if (!found) {
            await loadVault(false);
            found = state.vaultItems.find((v) => v.id === post.savedViralId);
          }
          activeModalDeepFetchHook = null;
          closeModal();
          if (found) {
            void openVaultDetailModal(found);
          } else {
            switchTab("vault");
          }
          return;
        }
        directSaveBtn.disabled = true;
        directSaveBtn.textContent = "收藏中…";
        try {
          let res;
          if (post._isNormalizedCloudPost && !post._materializedRadarId) {
            const payload = {
              ...(post._rawCloudItem || {}),
              title: dispTitle,
              summary: hasTranslatedToSave ? translatedBody.slice(0, 360) : (bodyText || post.summary || ""),
              rawText: hasTranslatedToSave
                ? `${translatedTitle}\n\n${translatedBody}\n\n---\n原文：\n${fullText || post.title}`.trim()
                : (fullText || ""),
              platform: post.platform,
              sourceUrl: post.sourceUrl,
              coverUrl: post.coverUrl,
              mediaUrls: post.mediaUrls,
              authorName: post.authorName,
              authorAvatar: post.authorAvatar,
              metrics: post.metrics,
              rank: post.rank,
              growthPct: post.growthPct,
            };
            res = await api("POST", "/api/viral/cloud/save-item", payload);
            if (post._rawCloudItem) post._rawCloudItem.savedViralId = res?.item?.id || "saved";
            navCtx?.onItemSaved?.(post._rawCloudItem || post, res);
          } else {
            res = await api("POST", `/api/viral/radar/posts/${encodeURIComponent(post.id)}/save`, {
              title: dispTitle,
              summary: hasTranslatedToSave ? translatedBody.slice(0, 360) : (bodyText || post.summary || ""),
              rawText: hasTranslatedToSave
                ? `${translatedTitle}\n\n${translatedBody}\n\n---\n原文：\n${fullText || post.title}`.trim()
                : "",
            });
          }
          post.savedViralId = res?.item?.id || "saved";
          inkFeedback(hasTranslatedToSave ? "已同步译文入库" : "已收入爆款库", { icon: "heart", tone: "seal" });
          syncDeepFetchButtons();
          await loadVault(false);
          renderModalContent();
        } catch (err) {
          toast(err?.message || "收藏失败");
          directSaveBtn.disabled = false;
          directSaveBtn.textContent = hasTranslatedToSave ? "★ 保存译文" : "★ 收藏";
        }
      };

      const directSaveBtn = el("button", {
        type: "button",
        class: "btn btn-sm " + ((post.savedViralId && !hasTranslatedToSave) ? "is-saved-btn" : "btn-primary"),
        title: (post.savedViralId && !hasTranslatedToSave)
          ? "已收入我的爆款库 · 点击前往拆解"
          : "直接收藏到我的爆款库 (快捷键 S)",
        onClick: () => void performSaveToVault(),
      }, (post.savedViralId && !hasTranslatedToSave) ? "✓ 已收藏 · 去拆解" : (hasTranslatedToSave ? "★ 保存译文" : "★ 收藏"));
      triggerModalSave = performSaveToVault;

      const importArticleBtn = isLongFormRadar
        ? el("button", {
            type: "button",
            class: "btn btn-sm",
            title: "选择文章项目与目录，将正文、配图与视频导入文章工作台并打开 AI 改稿",
            onClick: () => openImportToArticleModal({
              ...post,
              title: dispTitle,
              fullText: dispBody || post.fullText || post.summary || "",
            }, {
              closeParentModal: true,
              radarPost: post,
              preferProvidedText: hasTranslatedToSave && Boolean(post.fullFetchedAt),
            }),
          }, "📝 导入文章改写")
        : null;

      const isVideoRemixPost = isVideoContentItem(post);
      const hasReadyVideoForRemix = hasDownloadedVideoForRemix(post);
      const remixBtn = el("button", {
        type: "button",
        class: (isWechatGallery || isVideoRemixPost) ? "btn btn-sm" : "btn btn-sm",
        title: isVideoRemixPost
          ? (hasReadyVideoForRemix
            ? "收入爆款库并前往复刻工作台载入视频，支持自由拖动进度条手动截帧"
            : "请先把视频下载到本地，再前往复刻工作台手动截帧做同款")
          : "收入爆款库并前往生图工作台做同款图文（纯文自动带入生图台）",
        onClick: async () => {
          if (isVideoRemixPost && !hasReadyVideoForRemix) {
            if (post.platform === "youtube" && postYtVid && activeYouTubeCaches.has(postYtVid)) {
              toast("当前 YouTube 视频正在下载缓存到本地，请稍候完成后再点击「🎬 视频截帧做同款」");
              return;
            }
            const canDl = Boolean(
              isSphVideoDownloadable
              || isRadarXVideoDownloadable
              || (post.platform === "bilibili" && post.sourceUrl)
              || (post.platform === "youtube" && post.sourceUrl)
              || (canDeepFetch && !isUnfetchableChannels && post.sourceUrl)
            );
            const dlLabel = (isSphVideoDownloadable || isRadarXVideoDownloadable || post.platform === "bilibili" || post.platform === "youtube")
              ? "立即下载视频到本地"
              : "立即深抓并下载视频";
            await promptDownloadVideoFirst({
              platform: post.platform,
              canDownload: canDl,
              downloadLabel: dlLabel,
              onDownload: async () => {
                if (isSphVideoDownloadable) {
                  void runRadarSphVideoParse();
                } else if (isRadarXVideoDownloadable) {
                  void runRadarXCacheMP4();
                } else if (post.platform === "bilibili") {
                  void runRadarBilibiliCacheMP4();
                } else if (post.platform === "youtube") {
                  startRadarYouTubeCache();
                } else {
                  await ensureMaterializedRadarPost();
                  void triggerPostDeepFetch(post, true);
                  renderModalContent();
                }
              },
            });
            return;
          }
          remixBtn.disabled = true;
          remixBtn.textContent = "载入中…";
          try {
            let viralId = post.savedViralId && post.savedViralId !== "saved" ? post.savedViralId : "";
            if (!viralId) {
              if (post._isNormalizedCloudPost && !post._materializedRadarId) {
                const saved = await api("POST", "/api/viral/cloud/save-item", {
                  ...(post._rawCloudItem || {}),
                  title: dispTitle,
                  summary: hasTranslatedToSave ? translatedBody.slice(0, 360) : (bodyText || post.summary || ""),
                  metrics: post.metrics,
                  mediaUrls: post.mediaUrls,
                });
                viralId = saved?.item?.id || "";
              } else {
                const saved = await api("POST", `/api/viral/radar/posts/${encodeURIComponent(post.id)}/save`, {
                  title: dispTitle,
                  summary: hasTranslatedToSave ? translatedBody.slice(0, 360) : (bodyText || post.summary || ""),
                  rawText: hasTranslatedToSave
                    ? `${translatedTitle}\n\n${translatedBody}\n\n---\n原文：\n${fullText || post.title}`.trim()
                    : "",
                });
                viralId = saved?.item?.id || "";
              }
              if (viralId) post.savedViralId = viralId;
              void loadVault(false);
            }
            if (viralId) {
              try {
                const rm = await api("POST", `/api/viral/${encodeURIComponent(viralId)}/open-remix`, {});
                activeModalDeepFetchHook = null;
                closeModal();
                ctx.go("remix", { fromViral: viralId, note: rm?.note || undefined });
                return;
              } catch {
                activeModalDeepFetchHook = null;
                closeModal();
                ctx.go("create", { theme: dispTitle || post.summary || "" });
                toast("已带入主题到「生图创作台」做同款");
                return;
              }
            }
            activeModalDeepFetchHook = null;
            closeModal();
            ctx.go("create", { theme: dispTitle || post.summary || "" });
          } catch (err) {
            toast(err?.message || "载入生图工作台失败");
            remixBtn.disabled = false;
            remixBtn.textContent = isVideoRemixPost ? "🎬 视频截帧做同款" : "✦ 做同款图文";
          }
        },
      }, isVideoRemixPost ? "🎬 视频截帧做同款" : "✦ 做同款图文");

      const footerMoreItems = [];
      if (copyBody) {
        footerMoreItems.push({
          label: "📋 复制正文",
          onClick: async () => toast(await copyText(copyBody) ? "✓ 已复制正文" : "复制失败"),
        });
      }
      if (hasLocalPost && !liveDeep && canDeepFetch) {
        footerMoreItems.push({
          label: "↻ 重新深度抓取",
          onClick: async () => {
            await ensureMaterializedRadarPost();
            await triggerPostDeepFetch(post, true);
            syncDeepFetchButtons();
            renderModalContent();
          },
        });
      }
      if (!isCloudOrigin) {
        footerMoreItems.push({
          label: post.isIgnored ? "↩ 恢复显示" : "🙈 忽略此动态 (I)",
          onClick: () => void toggleRadarPostIgnore(post, !post.isIgnored, cardEl),
        });
        footerMoreItems.push({ divider: true });
        footerMoreItems.push({
          label: "🗑 删除此卡片",
          onClick: () => void deleteRadarPost(post, cardEl, { fromModal: true }),
        });
      }
      const footerMoreMenu = footerMoreItems.length
        ? createViralMoreMenu({ label: "⋯", title: "更多操作", items: footerMoreItems })
        : null;

      const metricsChips = renderMetricChips(post.metrics, { maxChips: 7 });
      const detailSpark = buildMetricSparklineSVG(post.metricSnapshots);
      const footBar = el("div", { class: "vr-studio-foot vr-radar-foot" },
        (metricsChips.length || detailSpark)
          ? el("div", { class: "vr-metrics-row vr-radar-foot-metrics" }, ...metricsChips, detailSpark)
          : el("span", { class: "muted", style: { fontSize: "12px" } }, tm.detailText || ""),
        el("div", { class: "vr-radar-foot-actions" },
          cloudVideoBtn,
          radarXVideoBtn,
          el("button", {
            type: "button",
            class: "btn btn-sm",
            title: "把这条动态喂给「选题主编」当正例或反例样本",
            onClick: () => void topicEditorCtrl.openFeedSampleModal({
              radarPostId: post.id,
              sourceType: isCloudOrigin ? navSource : "radar",
              sourceId: post.id,
              platform: post.platform,
              title: dispTitle,
              content: (dispBody || post.summary || "").slice(0, 600),
              sourceUrl: post.sourceUrl || "",
              coverUrl: post.coverUrl || "",
            }),
          }, "🧪 喂主编"),
          importArticleBtn,
          isUnfetchableChannels ? null : remixBtn,
          directSaveBtn,
          footerMoreMenu
        )
      );

      const rightPane = el("div", { class: "vr-studio-side" },
        topBar,
        rightScroll,
        footBar
      );

      const gridCls = "vr-studio-grid" + (isEditorialArticle ? " is-editorial" : (leftPane ? "" : " is-text-only"));
      const grid = el("div", { class: gridCls },
        leftPane,
        rightPane
      );
      shell.append(navHeaderBar, grid);
    }

    const attachRadarModalHooks = () => {
      activeModalDeepFetchHook = (ev) => {
        if (!shell.isConnected) {
          activeModalDeepFetchHook = null;
          return;
        }
        if (ev?.job?.postId === post.id || ev?.post?.id === post.id) {
          if (ev?.post) Object.assign(post, ev.post);
          renderModalContent();
        }
      };
      activeRadarVideoCachedHook = (ev) => {
        if (!shell.isConnected) {
          activeRadarVideoCachedHook = null;
          return;
        }
        const curYtVid = post.platform === "youtube" ? extractYouTubeVid(post.sourceUrl) : "";
        const curBiliBvid = post.platform === "bilibili" ? extractBilibiliBvid(post.sourceUrl || post.canonicalKey) : "";
        if (ev?.videoPath && (ev?.postId === post.id || (post.savedViralId && ev?.id === post.savedViralId) || (curYtVid && ev?.ytVid === curYtVid) || (curBiliBvid && ev?.bvid === curBiliBvid))) {
          post.videoUrl = ev.videoPath;
          renderModalContent();
        }
      };
      if (unbindDetailKeys) unbindDetailKeys();
      unbindDetailKeys = bindDetailKeyboardController({
        isActive: () => shell.isConnected,
        onPrev: navItems.length > 1 ? () => stepPost(-1) : null,
        onNext: navItems.length > 1 ? () => stepPost(1) : null,
        onSave: () => void triggerModalSave?.(),
        onIgnore: !isCloudSeries ? () => void toggleRadarPostIgnore(post, !post.isIgnored, cardEl) : null,
        onClose: () => {
          activeModalDeepFetchHook = null;
          closeModal();
        },
      });
    };
    attachRadarModalHooks();

    const initialIsWechatGallery = post.platform === "wechat_article" && post.contentType === "gallery";
    const initialIsEditorial = !initialIsWechatGallery && (post.platform === "wechat_article" || post.platform === "rss" || post.platform === "web");
    const initialReading = extractPostReadingContent(post);
    const initialHasMedia = !initialIsEditorial && (
      initialReading.mediaUrls.length > 0
      || post.contentType === "video"
      || Boolean(post.videoUrl)
      || Boolean(resolveEmbedVideo(post.platform, post.sourceUrl))
    );
    const initialModalSizeCls = initialIsEditorial
      ? " is-editorial-modal"
      : (initialHasMedia ? "" : " is-text-only-modal");

    renderModalContent();
    showModal(isCloudSeries ? (post._cloudSourceLabel || "云端爆款详情") : (post.platform === "x_article" ? "X 图文阅读" : "对标动态详情"), shell, [], {
      className: "modal-viral-studio" + initialModalSizeCls,
      hideHeader: true,
      hideFooter: true,
      flush: true,
      onSuspend: () => {
        activeModalDeepFetchHook = null;
        activeRadarVideoCachedHook = null;
        if (unbindDetailKeys) { unbindDetailKeys(); unbindDetailKeys = null; }
      },
      onResume: () => {
        attachRadarModalHooks();
        const prevVid = post.videoUrl;
        const prevFull = post.fullFetchedAt;
        const latestLive = activeViralViewOps?.getState?.().radarPosts?.find((p) => p.id === post.id);
        if (latestLive) Object.assign(post, latestLive);
        const curYtVid = post.platform === "youtube" ? extractYouTubeVid(post.sourceUrl) : "";
        const curBiliBvid = post.platform === "bilibili" ? extractBilibiliBvid(post.sourceUrl || post.canonicalKey) : "";
        const curXid = post.platform === "x_article" ? extractXStatusId(post.sourceUrl || post.canonicalKey) : "";
        if (!post.videoUrl && curYtVid && cachedYouTubeVideoPaths.get(curYtVid)) post.videoUrl = cachedYouTubeVideoPaths.get(curYtVid);
        if (!post.videoUrl && curBiliBvid && cachedBilibiliVideoPaths.get(curBiliBvid)) post.videoUrl = cachedBilibiliVideoPaths.get(curBiliBvid);
        if (curXid && cachedXVideoPaths.get(curXid) && (!post.videoUrl || /^https?:\/\//i.test(post.videoUrl))) post.videoUrl = cachedXVideoPaths.get(curXid);
        if (post.videoUrl !== prevVid || post.fullFetchedAt !== prevFull) {
          renderModalContent();
        }
      },
      onClose: () => {
        activeModalDeepFetchHook = null;
        activeRadarVideoCachedHook = null;
        if (unbindDetailKeys) { unbindDetailKeys(); unbindDetailKeys = null; }
        runModalCleanups();
      },
    });
  }

  // ==================== ADD & MANAGE BENCHMARK ACCOUNTS MODALS ====================

  function openAddAccountsModal({ initialMode = "links", initialPlatform = "wechat_article" } = {}) {
    let step = "compose"; // compose | tracking
    let composeMode = initialMode === "cloud_search" ? "cloud_search" : "links"; // links | cloud_search
    let trackedIds = [];
    let trackedSnapshot = [];
    let modalWarnings = [];
    let modalWorkerOnline = Boolean(state.stats.workerOnline);
    let modalPollTimer = null;

    const modalBody = el("div", { class: "vr-add-shell col" });
    const modalFoot = el("div", { class: "vr-add-foot row" });

    const urlsIn = el("textarea", {
      class: "input vr-add-textarea",
      rows: 5,
      placeholder: "粘贴 1 个或多个主页链接（每行一条，支持直接贴 App 分享文案）：\n• B站：space.bilibili.com/946974 · YouTube：youtube.com/@OpenAI\n• 小红书 / 抖音 / X 主页或分享短链 · 任意 RSS / Atom 源",
    });
    const previewRow = el("div", { class: "vr-add-preview-row" });
    const groupIn = el("input", { class: "input", placeholder: "可选：赛道分组（如 AI 工具、手绘视觉、独立开发）" });
    const statusLine = el("div", { class: "vr-add-error" });

    const quickGroups = ["AI 工具", "手绘视觉", "内容运营", "独立开发", "知识干货"];
    const groupChips = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
      ...quickGroups.map((g) => el("button", {
        type: "button",
        class: "vr-sample-chip",
        onClick: () => { groupIn.value = g; },
      }, g))
    );

    const submitBtn = el("button", {
      type: "button",
      class: "btn btn-primary",
      onClick: submitAdd,
    }, "加入并开始抓取");

    function updateLinkPreview() {
      clear(previewRow);
      const parsed = parseLinkPreviewChips(urlsIn.value);
      if (!parsed.length) return;
      const needsExt = parsed.some((x) => x.engine === "extension");
      const previewNodes = [
        el("span", { class: "vr-add-preview-label" }, `已识别 ${parsed.length} 条`),
        ...parsed.slice(0, 6).map((item) => {
          const pInfo = platformInfo(item.platform);
          return el("span", { class: "vr-add-preview-chip" },
            el("span", { class: `vr-plat-badge is-${pInfo.tone}`, style: { position: "static" } }, pInfo.short),
            el("span", null, item.engine === "direct" ? "直连" : "Chrome 捕手")
          );
        }),
        parsed.length > 6 ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, `等 ${parsed.length} 条`) : null,
        needsExt && !state.stats.workerOnline
          ? el("span", { class: "vr-add-ext-hint" },
              "提示：小红书/抖音/X 需开启 Chrome 灵感捕手 ",
              el("button", {
                type: "button",
                class: "btn-link",
                style: { fontSize: "11.5px" },
                onClick: () => openClipperSetupModal({}),
              }, "去安装/配置 →")
            )
          : null,
      ].filter(Boolean);
      previewRow.append(...previewNodes);
    }
    urlsIn.addEventListener("input", updateLinkPreview);

    function renderComposeStep() {
      clear(modalBody);
      clear(modalFoot);
      submitBtn.disabled = false;
      submitBtn.textContent = "加入并开始抓取";

      const modeToggle = el("div", { class: "vr-seg-tabs", role: "tablist", style: { alignSelf: "flex-start" } },
        el("button", {
          type: "button",
          class: "vr-seg-tab" + (composeMode === "links" ? " is-active" : ""),
          onClick: () => {
            if (composeMode === "links") return;
            composeMode = "links";
            renderComposeStep();
          },
        }, "粘贴主页链接"),
        el("button", {
          type: "button",
          class: "vr-seg-tab" + (composeMode === "cloud_search" ? " is-active" : ""),
          onClick: () => {
            if (composeMode === "cloud_search") return;
            composeMode = "cloud_search";
            renderComposeStep();
          },
        }, "全网搜索账号")
      );

      modalBody.classList.toggle("is-cloud", composeMode === "cloud_search");
      if (composeMode === "cloud_search") {
        const cloudHost = el("div", { class: "vr-add-cloud-host col", style: { gap: "10px" } });
        modalBody.append(modeToggle, cloudHost);
        renderCloudAccountSearchPane(cloudHost, modalFoot, {
          groupInput: groupIn,
          initialPlatform,
          openWallet: cloudCardCallbacks.openWallet,
          onAccountAdded: async () => {
            await loadRadarOverview();
            if (state.tab === "radar") renderBody();
          },
        });
        return;
      }

      modalBody.append(
        modeToggle,
        el("div", { class: "vr-add-engines" },
          el("span", { class: "vr-engine-pill is-direct" }, "⚡ 客户端直连：B站 / YouTube / RSS"),
          el("span", { class: "vr-engine-pill is-ext" },
            state.stats.workerOnline ? "🟢 Chrome 捕手在线：小红书 / 抖音 / X" : "🔌 Chrome 捕手：小红书 / 抖音 / X"
          )
        ),
        urlsIn,
        previewRow,
        el("div", { class: "col", style: { gap: "6px" } }, groupIn, groupChips),
        statusLine
      );

      modalFoot.append(
        el("button", { type: "button", class: "btn", onClick: () => closeModal() }, "取消"),
        submitBtn
      );
    }

    function renderAccountProgressCard(acc) {
      const pInfo = platformInfo(acc.platform);
      const act = state.syncActivity.get(acc.id);
      const info = resolveAccountSyncStage(acc, act, modalWorkerOnline);
      const stageOrder = { queued: 0, connecting: 1, ingesting: 2, done: 3, error: 3 };
      const curIdx = stageOrder[info.stage] ?? 0;

      const stepper = el("div", { class: "vr-stepper", role: "list", "aria-label": "抓取步骤" },
        ...SYNC_STEP_DEFS.map((st, idx) => {
          const isFailedStep = info.isError && idx === SYNC_STEP_DEFS.length - 1;
          const isDoneStep = !isFailedStep && (idx < curIdx || (!info.isLive && !info.isError && idx === SYNC_STEP_DEFS.length - 1));
          const isActiveStep = !isFailedStep && info.isLive && idx === curIdx;
          const cls = "vr-step" +
            (isDoneStep ? " is-done" : "") +
            (isActiveStep ? " is-active" : "") +
            (isFailedStep ? " is-error" : "");
          const lbl = isFailedStep ? "需处理" : st.label;
          return el("div", { class: cls, role: "listitem" },
            el("span", { class: "vr-step-dot" }, isDoneStep ? "✓" : (isFailedStep ? "!" : String(idx + 1))),
            el("span", { class: "vr-step-label" }, lbl)
          );
        })
      );

      return el("div", {
        class: "vr-track-card" + (info.isError ? " is-error" : (!info.isLive ? " is-done" : " is-live")),
      },
        el("div", { class: "vr-track-head" },
          el("div", { class: "vr-track-ident" },
            acc.avatarUrl
              ? el("img", {
                  class: "vr-creator-ava",
                  style: { width: "30px", height: "30px" },
                  src: viralCoverImg(acc.avatarUrl),
                  alt: "",
                  "data-local-fallback": "1",
                  onError: (ev) => { ev.currentTarget.style.display = "none"; },
                })
              : makeRadarWaveEl(info.isLive ? "live" : (info.isError ? "warn" : "done")),
            el("span", { class: `vr-plat-badge is-${pInfo.tone}`, style: { position: "static" } }, pInfo.short),
            el("div", { class: "col", style: { gap: "1px", minWidth: 0 } },
              el("strong", { class: "vr-track-name" }, acc.name || acc.platformUserID || "解析中…"),
              el("span", { class: "vr-track-sub" }, acc.engine === "direct" ? "客户端直连引擎" : "Chrome 灵感捕手静默引擎")
            )
          ),
          el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexShrink: 0 } },
            info.isLive
              ? el("span", { class: "vr-deep-pct" }, `${info.pct}%`)
              : (info.isError && acc.profileUrl
                  ? el("button", { type: "button", class: "btn btn-sm", onClick: () => openURL(acc.profileUrl) }, "打开主页 ↗")
                  : el("span", { class: "vr-track-done-pill" }, info.added > 0 ? `+${info.added} 条` : "已就绪"))
          )
        ),
        stepper,
        el("div", { class: "vr-track-bar-track" },
          el("div", {
            class: "vr-track-bar-fill" + (info.isLive ? " is-flowing" : (info.isError ? " is-err" : " is-done")),
            style: { width: `${info.pct}%` },
          })
        ),
        el("div", { class: "vr-track-msg" + (info.isError ? " is-err" : "") }, info.label)
      );
    }

    function renderTrackingStep(animate = false) {
      clear(modalBody);
      clear(modalFoot);
      const list = trackedIds
        .map((id) => state.accounts.find((a) => a.id === id) || trackedSnapshot.find((a) => a.id === id))
        .filter(Boolean);
      const liveCnt = list.filter((a) => {
        const st = resolveAccountSyncStage(a, state.syncActivity.get(a.id), modalWorkerOnline);
        return st.isLive;
      }).length;
      const doneAdded = list.reduce((sum, a) => {
        const st = resolveAccountSyncStage(a, state.syncActivity.get(a.id), modalWorkerOnline);
        return sum + (st.added || 0);
      }, 0);
      const extQueued = list.some((a) => {
        const st = resolveAccountSyncStage(a, state.syncActivity.get(a.id), modalWorkerOnline);
        return a.engine === "extension" && st.stage === "queued";
      });

      const summaryTitle = liveCnt > 0
        ? `正在抓取 ${list.length} 个对标号（${list.length - liveCnt}/${list.length} 已完成）`
        : (doneAdded > 0 ? `✓ 抓取完成，共新增 ${doneAdded} 条爆款动态` : "✓ 巡检完成");

      const wrap = el("div", { class: "vr-track-wrap col" + (animate ? " vr-step-enter" : "") },
        el("div", { class: "vr-track-banner" },
          makeRadarWaveEl(liveCnt > 0 ? "live" : "done"),
          el("div", { class: "col", style: { gap: "2px", minWidth: 0, flex: 1 } },
            el("strong", { style: { fontSize: "13.5px", color: "var(--ink)" } }, summaryTitle),
            extQueued && !modalWorkerOnline
              ? el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
                  el("span", { style: { fontSize: "12px", color: "var(--accent)" } }, "Chrome「手绘风灵感捕手」当前未上线：安装并开启扩展后会自动接单。"),
                  el("button", {
                    type: "button",
                    class: "btn btn-sm btn-primary",
                    onClick: () => openClipperSetupModal({}),
                  }, "🧩 去安装 / 配置 →")
                )
              : el("span", { class: "muted", style: { fontSize: "12px" } },
                  liveCnt > 0
                    ? "各账号正在按步骤拉取与解析，你也可以随时收起到后台浏览其他内容。"
                    : "已自动存入雷达瀑布流，可直接按该博主筛选查看。"
                )
          )
        ),
        ...list.map(renderAccountProgressCard),
        modalWarnings.length
          ? el("div", { class: "vr-info-banner", style: { fontSize: "12px" } }, `已跳过或提示：${modalWarnings.join("；")}`)
          : null
      );
      modalBody.append(wrap);

      if (liveCnt > 0) {
        modalFoot.append(
          el("button", {
            type: "button",
            class: "btn btn-primary",
            onClick: () => {
              closeModal();
              void resetAndLoadRadarPosts();
            },
          }, "后台继续，先看雷达")
        );
      } else {
        modalFoot.append(
          el("button", {
            type: "button",
            class: "btn",
            onClick: () => {
              step = "compose";
              trackedIds = [];
              trackedSnapshot = [];
              modalWarnings = [];
              urlsIn.value = "";
              statusLine.textContent = "";
              activeAddTrackerRefresh = null;
              clearInterval(modalPollTimer);
              modalPollTimer = null;
              updateLinkPreview();
              renderComposeStep();
            },
          }, "继续添加"),
          el("button", {
            type: "button",
            class: "btn btn-primary",
            onClick: () => {
              if (list.length === 1) state.radarAccountId = list[0].id;
              closeModal();
              void resetAndLoadRadarPosts();
            },
          }, list.length === 1 ? "查看该博主动态 →" : "查看新增动态 →")
        );
      }
    }

    async function submitAdd() {
      const raw = urlsIn.value.trim();
      if (!raw) return toast("请至少粘贴一个对标号主页链接");
      submitBtn.disabled = true;
      submitBtn.textContent = "正在解析链接…";
      statusLine.textContent = "";
      try {
        const res = await api("POST", "/api/viral/radar/accounts", {
          text: raw,
          group: groupIn.value.trim(),
        });
        const added = res?.added || [];
        const warns = res?.warnings || [];
        if (typeof res?.workerOnline === "boolean") {
          modalWorkerOnline = res.workerOnline;
          state.stats.workerOnline = res.workerOnline;
        }
        if (!added.length) {
          statusLine.textContent = warns.join("；") || "未能识别有效主页链接，请检查格式后重试";
          submitBtn.disabled = false;
          submitBtn.textContent = "加入并开始抓取";
          return;
        }
        trackedSnapshot = added;
        trackedIds = added.map((a) => a.id);
        modalWarnings = warns;
        for (const a of added) {
          state.syncActivity.set(a.id, {
            stage: a.stage || "queued",
            stageLabel: a.stageLabel || "已入队，准备开始抓取…",
            progress: Number(a.progress || 18),
            added: 0,
            finishedAt: 0,
            dismissed: false,
          });
        }
        step = "tracking";
        activeAddTrackerRefresh = () => {
          if (step === "tracking" && modalBody.isConnected) {
            modalWorkerOnline = Boolean(state.stats.workerOnline);
            renderTrackingStep(false);
          }
        };
        // Safety fallback poll every 2.5s while modal is open so extension heartbeat updates too.
        modalPollTimer = setInterval(() => {
          if (!modalBody.isConnected || step !== "tracking") {
            clearInterval(modalPollTimer);
            modalPollTimer = null;
            return;
          }
          const anyStillLive = trackedIds.some((id) => {
            const a = state.accounts.find((x) => x.id === id) || trackedSnapshot.find((x) => x.id === id);
            return a && resolveAccountSyncStage(a, state.syncActivity.get(id), modalWorkerOnline).isLive;
          });
          if (!anyStillLive) {
            clearInterval(modalPollTimer);
            modalPollTimer = null;
            return;
          }
          void loadRadarOverview().then(() => {
            modalWorkerOnline = Boolean(state.stats.workerOnline);
            activeAddTrackerRefresh?.();
          });
        }, 2500);

        renderTrackingStep(true);
        await loadRadarOverview();
        renderTrackingStep(false);
        void resetAndLoadRadarPosts();
      } catch (err) {
        statusLine.textContent = err?.message || "添加失败";
        submitBtn.disabled = false;
        submitBtn.textContent = "加入并开始抓取";
      }
    }

    renderComposeStep();
    showModal("添加对标号", el("div", { class: "col", style: { gap: "12px" } }, modalBody, modalFoot), [], {
      hideFooter: true,
      className: "modal-works-dir-migrate modal-vr-add",
      onClose: () => {
        activeAddTrackerRefresh = null;
        if (modalPollTimer) {
          clearInterval(modalPollTimer);
          modalPollTimer = null;
        }
      },
    });
    setTimeout(() => urlsIn.focus(), 40);
  }

  function openCreatorsDrawer(initialFilter = "all") {
    document.querySelector(".vr-drawer-backdrop")?.remove();

    let dPlat = state.radarPlatform || "all";
    let dFilter = initialFilter; // all | unread | problem
    let dQuery = "";

    const backdrop = el("div", { class: "vr-drawer-backdrop" });
    const panel = el("aside", { class: "vr-drawer-panel col", role: "dialog", "aria-label": "对标号目录与管理" });
    const listWrap = el("div", { class: "vr-drawer-list col" });
    const filterBar = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } });
    const platBar = el("div", { class: "row", style: { gap: "5px", flexWrap: "wrap" } });

    const closeDrawer = () => {
      activeDrawerRefresh = null;
      window.removeEventListener("keydown", onEsc);
      backdrop.remove();
    };
    const onEsc = (e) => {
      if (e.key === "Escape") closeDrawer();
    };
    window.addEventListener("keydown", onEsc);
    backdrop.addEventListener("click", (e) => {
      if (e.target === backdrop) closeDrawer();
    });

    const searchIn = el("input", {
      type: "search",
      class: "input",
      placeholder: "搜索博主昵称、ID 或赛道分组…",
      onInput: (e) => {
        dQuery = e.target.value.trim().toLowerCase();
        paintList();
      },
    });

    function paintFilters() {
      clear(platBar);
      for (const p of RADAR_PLATFORMS) {
        const cnt = p.id === "all"
          ? state.accounts.length
          : state.accounts.filter((a) => a.platform === p.id).length;
        if (p.id !== "all" && cnt === 0) continue;
        platBar.append(
          el("button", {
            type: "button",
            class: "pp-filter-chip" + (dPlat === p.id ? " is-active" : ""),
            onClick: () => { dPlat = p.id; paintFilters(); paintList(); },
          }, `${p.label} ${cnt}`)
        );
      }

      clear(filterBar);
      const base = dPlat === "all" ? state.accounts : state.accounts.filter((a) => a.platform === dPlat);
      const unreadCnt = base.filter((a) => (a.unreadCount || 0) > 0).length;
      const probCnt = base.filter((a) => isAccountIssueStatus(a.status)).length;
      const mkF = (id, lbl) => el("button", {
        type: "button",
        class: "vr-drawer-tab" + (dFilter === id ? " is-active" : ""),
        onClick: () => { dFilter = id; paintFilters(); paintList(); },
      }, lbl);
      filterBar.append(
        mkF("all", `全部 (${base.length})`),
        mkF("unread", `有未读 (${unreadCnt})`)
      );
      if (probCnt > 0) {
        filterBar.append(mkF("problem", `⚠ 需处理 (${probCnt})`));
      }
    }

    function paintList() {
      clear(listWrap);
      let rows = dPlat === "all" ? state.accounts : state.accounts.filter((a) => a.platform === dPlat);
      if (dFilter === "unread") rows = rows.filter((a) => (a.unreadCount || 0) > 0);
      if (dFilter === "problem") rows = rows.filter((a) => isAccountIssueStatus(a.status));
      if (dQuery) {
        rows = rows.filter((a) => `${a.name || ""} ${a.group || ""} ${a.platformUserID || ""}`.toLowerCase().includes(dQuery));
      }

      if (!rows.length) {
        listWrap.append(el("p", { class: "muted", style: { textAlign: "center", padding: "32px 12px", fontSize: "13px" } }, "没有符合条件的对标号"));
        return;
      }

      for (const acc of rows) {
        const pInfo = platformInfo(acc.platform);
        const isSelected = state.radarAccountId === acc.id;
        const hasWarn = isAccountIssueStatus(acc.status);

        const groupBtn = el("button", {
          type: "button",
          class: "vr-drawer-act",
          title: "设置赛道分组",
          onClick: async (e) => {
            e.stopPropagation();
            const nextG = await promptModal({
              title: "设置赛道分组",
              message: `为「${acc.name}」设置赛道分组（留空可清除分组）：`,
              placeholder: "例如：AI资讯、效率工具、科技商业",
              defaultValue: acc.group || "",
              confirmText: "保存分组",
            });
            if (nextG === null) return;
            try {
              await api("PATCH", `/api/viral/radar/accounts/${encodeURIComponent(acc.id)}`, { group: nextG.trim() });
              pulseAnchor();
              await loadRadarOverview();
              await resetAndLoadRadarPosts();
              paintFilters();
              paintList();
            } catch (err) { toast(err?.message || "更新失败"); }
          },
        }, acc.group ? `#${acc.group}` : "+分组");

        listWrap.append(
          el("div", {
            class: "vr-drawer-row" + (isSelected ? " is-selected" : "") + (hasWarn ? " is-warn" : "") + (!acc.enabled ? " is-paused" : ""),
            onClick: () => {
              state.radarPlatform = dPlat;
              state.radarAccountId = isSelected ? "" : acc.id;
              closeDrawer();
              void resetAndLoadRadarPosts();
            },
          },
            el("div", { class: "row", style: { gap: "10px", alignItems: "center", minWidth: 0, flex: "1" } },
              acc.avatarUrl
                ? el("img", {
                    class: "vr-creator-ava",
                    style: { width: "34px", height: "34px" },
                    src: viralCoverImg(acc.avatarUrl),
                    alt: "",
                    loading: "lazy",
                    "data-local-fallback": "1",
                    onError: (ev) => { ev.currentTarget.style.display = "none"; },
                  })
                : el("span", { class: `vr-plat-badge is-${pInfo.tone}`, style: { position: "static" } }, pInfo.short),
              el("div", { class: "col", style: { gap: "3px", minWidth: 0, flex: "1" } },
                el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
                  el("strong", { class: "vr-drawer-name" }, acc.name || acc.platformUserID),
                  acc.engine === "cloud" ? el("span", { class: "vr-cloud-pill is-cache", style: { padding: "0 6px", fontSize: "10.5px" } }, "☁ 云端按需") : null,
                  acc.unreadCount > 0 ? el("span", { class: "vr-creator-unread" }, String(acc.unreadCount)) : null
                ),
                el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap", fontSize: "11.5px" } },
                  el("span", { class: "muted" }, pInfo.short),
                  el("span", { class: "muted" }, `${acc.postCount || 0} 条`),
                  acc.followers > 0 ? el("span", { class: "muted" }, `${fmtCount(acc.followers)} 粉`) : null,
                  el("span", { style: { color: hasWarn ? "var(--accent)" : "var(--ink-muted)" } }, accountStatusText(acc))
                ),
                hasWarn && acc.lastError
                  ? el("div", { style: { fontSize: "11px", color: "var(--accent)", lineHeight: "1.4" } }, acc.lastError)
                  : null
              )
            ),
            el("div", { class: "vr-drawer-acts row", onClick: (e) => e.stopPropagation() },
              groupBtn,
              acc.engine === "cloud"
                ? null
                : el("button", {
                    type: "button",
                    class: "vr-drawer-act",
                    title: acc.enabled ? "暂停自动定时巡检" : "恢复自动定时巡检",
                    onClick: async () => {
                      const nextEn = !acc.enabled;
                      await api("PATCH", `/api/viral/radar/accounts/${encodeURIComponent(acc.id)}`, { enabled: nextEn });
                      acc.enabled = nextEn;
                      pulseAnchor(null, nextEn ? "ink" : "muted");
                      paintList();
                    },
                  }, acc.enabled ? "暂停" : "恢复"),
              el("button", {
                type: "button",
                class: "vr-drawer-act",
                title: acc.engine === "cloud"
                  ? "按需同步该云端账号的最新内容"
                  : "立即增量巡检该账号（仅拉取新增内容）",
                onClick: async () => {
                  await triggerRadarSync(acc.id, acc.platform);
                  paintList();
                },
              }, acc.engine === "cloud" ? "☁ 同步" : "↻"),
              el("button", {
                type: "button",
                class: "vr-drawer-act",
                title: "在浏览器打开博主主页",
                onClick: () => openURL(acc.profileUrl),
              }, "↗"),
              el("button", {
                type: "button",
                class: "vr-drawer-act is-danger",
                title: "移除对标号",
                onClick: async () => {
                  const ok = await confirmModal({
                    title: "移除对标号",
                    message: `确定移除对标号「${acc.name}」及其雷达缓存动态吗？`,
                    detail: "已收入「我的爆款库」的内容不受影响。",
                    tone: "danger",
                    confirmText: "确认移除",
                  });
                  if (!ok) return;
                  await api("DELETE", `/api/viral/radar/accounts/${encodeURIComponent(acc.id)}`);
                  pulseAnchor(null, "muted");
                  await loadRadarOverview();
                  await resetAndLoadRadarPosts();
                  paintFilters();
                  paintList();
                },
              }, "×")
            )
          )
        );
      }
    }

    paintFilters();
    paintList();
    activeDrawerRefresh = () => {
      if (!backdrop.isConnected) { activeDrawerRefresh = null; return; }
      paintFilters();
      paintList();
    };

    panel.append(
      el("div", { class: "vr-drawer-head row", style: { justifyContent: "space-between", alignItems: "center" } },
        el("div", { class: "col", style: { gap: "2px" } },
          el("strong", { style: { fontSize: "15px" } }, `已跟踪对标号（${state.accounts.length}）`),
          el("span", { class: "muted", style: { fontSize: "11.5px" } }, "点击任意博主即筛选其瀑布流作品")
        ),
        el("button", { type: "button", class: "btn btn-sm", onClick: closeDrawer }, "✕")
      ),
      el("div", { class: "vr-drawer-controls col", style: { gap: "8px" } },
        searchIn,
        platBar,
        filterBar
      ),
      listWrap,
      el("div", { class: "vr-drawer-foot row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px" } },
        state.radarAccountId
          ? el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => {
                state.radarAccountId = "";
                closeDrawer();
                void resetAndLoadRadarPosts();
              },
            }, "查看全部博主")
          : el("span", { class: "muted", style: { fontSize: "11.5px" } }, "支持同时跟踪上百个对标号"),
        el("button", {
          type: "button",
          class: "btn btn-primary btn-sm",
          onClick: () => { closeDrawer(); openAddAccountsModal(); },
        }, "＋ 批量添加对标号")
      )
    );

    backdrop.appendChild(panel);
    document.body.appendChild(backdrop);
    setTimeout(() => searchIn.focus(), 40);
  }

  // ==================== RADAR SETTINGS & HISTORY GOVERNANCE MODAL ====================

  function openRadarSettingsModal() {
    const s = { ...state.settings };
    const defPols = defaultPlatformPolicies();
    const legacyGlobalAutoOff = s.autoEnabled === false;
    const draft = {
      retentionDays: s.retentionDays || 30,
      maxPostsPerAccount: s.maxPostsPerAccount || 60,
      coverCacheMaxMB: s.coverCacheMaxMB || 250,
      platforms: {},
    };
    for (const meta of GUARD_PLATFORM_META) {
      const merged = { ...defPols[meta.id], ...(s.platforms?.[meta.id] || {}) };
      if (legacyGlobalAutoOff) merged.enabled = false;
      draft.platforms[meta.id] = merged;
    }

    let activeTab = "guards"; // guards | storage
    let selectedPlat = (state.radarPlatform && state.radarPlatform !== "all" && draft.platforms[state.radarPlatform])
      ? state.radarPlatform
      : "xiaohongshu";

    const modalBody = el("div", { class: "col", style: { gap: "12px" } });

    function guardDotClass(platId) {
      const pol = draft.platforms[platId];
      const g = state.stats?.platformGuards?.[platId];
      if (!pol?.enabled) return "is-off";
      if (g?.pausedUntil) return "is-paused";
      if (g?.nextAllowedAt || g?.inQuietHours) return "is-cool";
      return "";
    }

    function renderSettingsBody() {
      clear(modalBody);

      const segTabs = el("div", { class: "vr-seg-tabs", role: "tablist" },
        el("button", {
          type: "button",
          class: "vr-seg-tab" + (activeTab === "guards" ? " is-active" : ""),
          onClick: () => { activeTab = "guards"; renderSettingsBody(); },
        }, "🛡 平台风控护栏"),
        el("button", {
          type: "button",
          class: "vr-seg-tab" + (activeTab === "storage" ? " is-active" : ""),
          onClick: () => { activeTab = "storage"; renderSettingsBody(); },
        }, "💾 存储与保留")
      );

      const enabledPlatCount = GUARD_PLATFORM_META.filter((m) => Boolean(draft.platforms[m.id]?.enabled)).length;
      const autoSummary = el("span", { class: "muted", style: { fontSize: "12px" } },
        `静默定时巡检：已开启 ${enabledPlatCount}/${GUARD_PLATFORM_META.length} 个平台（可按平台分别开关）`
      );

      modalBody.append(
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "10px", flexWrap: "wrap" } },
          segTabs,
          autoSummary
        )
      );

      if (activeTab === "guards") {
        const platStrip = el("div", { class: "vr-guard-plat-strip" },
          ...GUARD_PLATFORM_META.map((meta) => {
            const g = state.stats?.platformGuards?.[meta.id];
            const pol = draft.platforms[meta.id];
            const quotaTag = g ? `${g.hourUsed || 0}/${pol.maxPerHour}` : "";
            return el("button", {
              type: "button",
              class: "vr-guard-plat-pill" + (selectedPlat === meta.id ? " is-active" : ""),
              onClick: () => { selectedPlat = meta.id; renderSettingsBody(); },
            },
              el("span", { class: "vr-guard-dot " + guardDotClass(meta.id) }),
              el("span", null, meta.label),
              quotaTag ? el("span", { class: "muted", style: { fontSize: "10.5px" } }, quotaTag) : null
            );
          })
        );
        modalBody.append(platStrip);

        const meta = GUARD_PLATFORM_META.find((m) => m.id === selectedPlat) || GUARD_PLATFORM_META[0];
        const pol = draft.platforms[meta.id];
        const g = state.stats?.platformGuards?.[meta.id] || {};
        const pInfo = platformInfo(meta.id);

        const minIv = meta.id === "xiaohongshu" ? 120 : (meta.id === "wechat_article" ? 60 : 30);
        const ivOptions = [
          [0, "仅手动巡检"],
          [30, "每 30 分钟"],
          [60, "每 1 小时"],
          [120, "每 2 小时"],
          [180, "每 3 小时"],
          [240, "每 4 小时"],
          [360, "每 6 小时"],
          [720, "每 12 小时"],
          [1440, "每 24 小时"],
        ].filter(([v]) => v === 0 || v >= minIv);
        if (!ivOptions.some(([v]) => v === pol.intervalMinutes)) {
          ivOptions.push([pol.intervalMinutes, `每 ${pol.intervalMinutes} 分钟`]);
          ivOptions.sort((a, b) => a[0] - b[0]);
        }

        const ivSel = el("select", {
          class: "input",
          onChange: (e) => { pol.intervalMinutes = Number(e.target.value); },
        }, ...ivOptions.map(([v, lbl]) => el("option", { value: String(v), selected: pol.intervalMinutes === v }, lbl)));

        const mkNumIn = (val, minV, maxV, onSet) => el("input", {
          type: "number",
          class: "input",
          min: String(minV),
          max: String(maxV),
          value: String(val),
          onChange: (e) => {
            const n = Math.max(minV, Math.min(maxV, Number(e.target.value) || minV));
            e.target.value = String(n);
            onSet(n);
          },
        });

        const maxHourCap = meta.id === "xiaohongshu" ? 8 : (meta.id === "wechat_article" ? 12 : (meta.id === "douyin" || meta.id === "x_article" ? 20 : 60));
        const maxDayCap = meta.id === "xiaohongshu" ? 60 : (meta.id === "wechat_article" ? 80 : (meta.id === "douyin" || meta.id === "x_article" ? 120 : 500));
        const minCoolFloor = meta.id === "xiaohongshu" ? 45 : (meta.id === "wechat_article" ? 30 : (meta.id === "douyin" || meta.id === "x_article" ? 15 : 5));

        const breakOpts = [
          [30, "30 分钟"],
          [60, "1 小时"],
          [120, "2 小时"],
          [180, "3 小时"],
          [240, "4 小时"],
          [480, "8 小时"],
        ];
        if (!breakOpts.some(([v]) => v === pol.circuitBreakMin)) {
          breakOpts.push([pol.circuitBreakMin, `${pol.circuitBreakMin} 分钟`]);
          breakOpts.sort((a, b) => a[0] - b[0]);
        }
        const breakSel = el("select", {
          class: "input",
          onChange: (e) => { pol.circuitBreakMin = Number(e.target.value); },
        }, ...breakOpts.map(([v, lbl]) => el("option", { value: String(v), selected: pol.circuitBreakMin === v }, lbl)));

        const stateLabel = !pol.enabled
          ? "已关闭自动巡检"
          : (g.pausedUntil
            ? `已熔断至 ${fmtDateShort(g.pausedUntil)}`
            : (g.inQuietHours
              ? "夜间休眠中 (01:00–07:30)"
              : (g.nextAllowedAt ? `冷却至 ${fmtTimeClock(g.nextAllowedAt)}` : "正常运行")));

        const statusBar = el("div", { class: "vr-guard-status-bar" + (g.pausedUntil ? " is-paused" : "") },
          el("span", null,
            `本小时 ${g.hourUsed || 0}/${pol.maxPerHour} · 今日 ${g.dayUsed || 0}/${pol.maxPerDay} · `,
            el("strong", { style: { color: g.pausedUntil ? "var(--accent)" : "var(--ink)" } }, stateLabel)
          ),
          g.pausedUntil
            ? el("button", {
                type: "button",
                class: "btn btn-sm btn-primary",
                onClick: async () => {
                  await api("POST", "/api/viral/radar/guard/resume", { platform: meta.id });
                  pulseAnchor();
                  await loadRadarOverview();
                  renderSettingsBody();
                  if (state.tab === "radar") renderBody();
                },
              }, "解除熔断")
            : null
        );

        const card = el("div", { class: "vr-guard-card" },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
            el("div", { class: "row", style: { gap: "8px", alignItems: "center" } },
              el("span", { class: `vr-plat-badge is-${pInfo.tone}`, style: { position: "static" } }, meta.label),
              el("span", { class: `vr-risk-badge is-${meta.risk}` }, GUARD_RISK_LABEL[meta.risk] || "中风控"),
              el("label", { class: "row", style: { gap: "5px", alignItems: "center", fontSize: "12.5px", fontWeight: 600, cursor: "pointer", marginLeft: "4px" } },
                el("input", {
                  type: "checkbox",
                  checked: pol.enabled,
                  onChange: (e) => { pol.enabled = e.target.checked; renderSettingsBody(); },
                }),
                el("span", null, "开启静默定时巡检")
              )
            ),
            el("div", { class: "vr-preset-bar" },
              el("span", { class: "muted", style: { fontSize: "11px", marginRight: "2px" } }, "快捷预设"),
              ...[["safe", "保守"], ["balanced", "均衡"], ["fast", "积极"]].map(([mode, lbl]) =>
                el("button", {
                  type: "button",
                  class: "vr-preset-btn",
                  onClick: () => {
                    draft.platforms[meta.id] = presetForPlatform(meta.id, mode);
                    renderSettingsBody();
                  },
                }, lbl)
              )
            )
          ),
          statusBar,
          el("div", { class: "vr-guard-grid" },
            el("label", { class: "vr-guard-field" },
              el("span", { class: "muted" }, "单号巡检间隔"),
              ivSel
            ),
            el("label", { class: "vr-guard-field" },
              el("span", { class: "muted" }, `每小时上限 (≤${maxHourCap})`),
              mkNumIn(pol.maxPerHour, 1, maxHourCap, (n) => { pol.maxPerHour = n; if (pol.maxPerDay < n) pol.maxPerDay = n; })
            ),
            el("label", { class: "vr-guard-field" },
              el("span", { class: "muted" }, `每日总上限 (≤${maxDayCap})`),
              mkNumIn(pol.maxPerDay, 1, maxDayCap, (n) => { pol.maxPerDay = n; })
            ),
            el("label", { class: "vr-guard-field" },
              el("span", { class: "muted" }, `最小随机冷却 (≥${minCoolFloor}秒)`),
              mkNumIn(pol.minCooldownSec, minCoolFloor, 600, (n) => { pol.minCooldownSec = n; if (pol.maxCooldownSec < n) pol.maxCooldownSec = n; })
            ),
            el("label", { class: "vr-guard-field" },
              el("span", { class: "muted" }, "最大随机冷却 (秒)"),
              mkNumIn(pol.maxCooldownSec, minCoolFloor, 900, (n) => { pol.maxCooldownSec = Math.max(pol.minCooldownSec, n); })
            ),
            el("label", { class: "vr-guard-field" },
              el("span", { class: "muted" }, "异常/验证熔断时长"),
              breakSel
            )
          ),
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
            el("label", { class: "row", style: { gap: "6px", alignItems: "center", fontSize: "12.5px", cursor: "pointer" } },
              el("input", {
                type: "checkbox",
                checked: Boolean(pol.quietHours),
                onChange: (e) => { pol.quietHours = e.target.checked; },
              }),
              el("span", null, "夜间静默休眠（01:00 – 07:30 自动暂停该平台后台巡检）")
            ),
            el("button", {
              type: "button",
              class: "btn-link",
              style: { fontSize: "11.5px" },
              onClick: () => {
                draft.platforms = defaultPlatformPolicies();
                pulseAnchor();
                renderSettingsBody();
              },
            }, "恢复全部默认")
          ),
          el("span", { class: "muted", style: { fontSize: "11.5px", lineHeight: "1.5" } }, `💡 ${meta.hint}。全部配额与冷却均持久化在本地数据库，重启客户端或浏览器不失效。`)
        );
        modalBody.append(card);
      } else {
        const retSel = el("select", {
          class: "input",
          onChange: (e) => { draft.retentionDays = Number(e.target.value); },
        },
          ...[
            [14, "保留最近 14 天"],
            [30, "保留最近 30 天（推荐）"],
            [60, "保留最近 60 天"],
            [90, "保留最近 90 天"],
          ].map(([v, lbl]) => el("option", { value: String(v), selected: draft.retentionDays === v }, lbl))
        );
        const capSel = el("select", {
          class: "input",
          onChange: (e) => { draft.maxPostsPerAccount = Number(e.target.value); },
        },
          ...[
            [30, "单个对标号最多保留 30 条"],
            [60, "单个对标号最多保留 60 条（推荐）"],
            [100, "单个对标号最多保留 100 条"],
            [150, "单个对标号最多保留 150 条"],
          ].map(([v, lbl]) => el("option", { value: String(v), selected: draft.maxPostsPerAccount === v }, lbl))
        );
        const cacheSel = el("select", {
          class: "input",
          onChange: (e) => { draft.coverCacheMaxMB = Number(e.target.value); },
        },
          ...[
            [100, "封面缓存上限 100 MB"],
            [250, "封面缓存上限 250 MB（推荐）"],
            [500, "封面缓存上限 500 MB"],
          ].map(([v, lbl]) => el("option", { value: String(v), selected: draft.coverCacheMaxMB === v }, lbl))
        );

        const statsLine = el("div", { class: "vr-info-banner col", style: { gap: "4px" } },
          el("strong", null, `当前占用：${state.stats.totalPosts || 0} 条雷达动态 · ${state.stats.cacheFiles || 0} 张封面缓存（${fmtBytes(state.stats.cacheBytes)}）`),
          el("span", null, "已收入「我的爆款库」的内容独立永久保存，绝不会随雷达历史窗口被清理。")
        );

        const pruneBtn = el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: async () => {
            pruneBtn.disabled = true;
            pruneBtn.textContent = "清理中…";
            try {
              const res = await api("POST", "/api/viral/radar/prune", {});
              const rep = res?.report || {};
              const rmPosts = (rep.removedExpiredPosts || 0) + (rep.removedOverflowPosts || 0);
              toast(`清理完成：移除 ${rmPosts} 条过期/超额动态，释放缓存 ${fmtBytes(rep.freedCacheBytes)}`);
              await loadRadarOverview();
              await resetAndLoadRadarPosts();
              renderSettingsBody();
            } catch (err) {
              toast(err?.message || "清理失败");
              pruneBtn.disabled = false;
              pruneBtn.textContent = "立即清理过期历史与缓存";
            }
          },
        }, "立即清理过期历史与缓存");

        modalBody.append(
          statsLine,
          el("div", { class: "vr-manual-metrics" },
            el("label", { class: "col", style: { gap: "4px", fontSize: "12.5px" } },
              el("span", { class: "muted" }, "历史动态滚动保留期"),
              retSel
            ),
            el("label", { class: "col", style: { gap: "4px", fontSize: "12.5px" } },
              el("span", { class: "muted" }, "单博主条数上限"),
              capSel
            )
          ),
          el("label", { class: "col", style: { gap: "4px", fontSize: "12.5px" } },
            el("span", { class: "muted" }, "封面磁盘缓存预算（LRU 自动淘汰）"),
            cacheSel
          ),
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", paddingTop: "4px" } },
            el("span", { class: "muted", style: { fontSize: "12px" } }, "客户端每 30 分钟及每次巡检后自动清理"),
            pruneBtn
          )
        );
      }
    }

    const saveBtn = el("button", {
      type: "button",
      class: "btn btn-primary",
      onClick: async () => {
        saveBtn.disabled = true;
        try {
          const xp = draft.platforms.xiaohongshu || defPols.xiaohongshu;
          const anyAutoEnabled = Object.values(draft.platforms).some((p) => Boolean(p && p.enabled));
          await api("PUT", "/api/viral/radar/settings", {
            autoEnabled: anyAutoEnabled,
            intervalMinutes: draft.platforms.bilibili?.intervalMinutes ?? 120,
            xhsIntervalMinutes: xp.intervalMinutes,
            xhsMaxPerHour: xp.maxPerHour,
            xhsMaxPerDay: xp.maxPerDay,
            quietHoursEnabled: xp.quietHours,
            platforms: draft.platforms,
            retentionDays: draft.retentionDays,
            maxPostsPerAccount: draft.maxPostsPerAccount,
            coverCacheMaxMB: draft.coverCacheMaxMB,
          });
          inkFeedback("已保存设置", { tone: "seal" });
          closeModal();
          await loadRadarOverview();
          if (state.tab === "radar") renderBody();
        } catch (err) {
          toast(err?.message || "保存失败");
          saveBtn.disabled = false;
        }
      },
    }, "保存全部设置");

    renderSettingsBody();
    showModal("对标雷达设置", modalBody, [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
      saveBtn,
    ], { className: "modal-radar-settings" });
  }

  // ==================== TAB 2: 我的爆款库 (Masonry Waterfall + XHS Studio) ====================

  async function deleteVaultItem(it, { cardEl = null, fromModal = false } = {}) {
    if (!it?.id) return false;
    const titleLabel = String(it.title || "这条爆款记录").trim().slice(0, 48);
    const ok = await confirmModal({
      title: "删除爆款记录",
      message: `确定从本地爆款库删除「${titleLabel}」吗？`,
      detail: "删除后将无法恢复，本地关联媒体缓存也会一并清理。",
      tone: "danger",
      confirmText: "确认删除",
    });
    if (!ok) return false;
    try {
      await api("DELETE", `/api/viral/${encodeURIComponent(it.id)}`);
      state.vaultItems = state.vaultItems.filter((x) => x.id !== it.id);
      state.vaultSelectedIds.delete(it.id);
      if (fromModal) {
        closeModal();
      } else if (cardEl) {
        cardEl.remove();
        currentMasonryGrid?.relayout?.();
      }
      pulseAnchor(null, "muted");
      await loadVault();
      updateHeader();
      renderBody();
      return true;
    } catch (err) {
      toast(err?.message || "删除失败");
      return false;
    }
  }

  async function batchDeleteVaultItems(ids) {
    const cleanIds = [...new Set((ids || []).filter(Boolean))];
    if (!cleanIds.length) return false;
    const ok = await confirmModal({
      title: "批量删除爆款记录",
      message: `确定从本地爆款库永久删除选中的 ${cleanIds.length} 条记录吗？`,
      detail: "删除后将无法恢复，本地关联媒体缓存也会一并清理。",
      tone: "danger",
      confirmText: `确认删除 (${cleanIds.length})`,
    });
    if (!ok) return false;
    let deleted = 0;
    let failed = 0;
    for (const id of cleanIds) {
      try {
        await api("DELETE", `/api/viral/${encodeURIComponent(id)}`);
        state.vaultSelectedIds.delete(id);
        deleted++;
      } catch {
        failed++;
      }
    }
    state.vaultBatchMode = false;
    state.vaultSelectedIds.clear();
    await loadVault();
    updateHeader();
    renderBody();
    toast(failed > 0 ? `已删除 ${deleted} 条，${failed} 条删除失败` : `✓ 已批量删除 ${deleted} 条爆款记录`);
    return deleted > 0;
  }

  function syncVaultBatchBarUI() {
    if (!state.vaultBatchMode) {
      vaultBatchBarHost.hidden = true;
      clear(vaultBatchBarHost);
      return;
    }
    vaultBatchBarHost.hidden = false;
    const visibleIds = state.vaultItems.map((x) => x.id);
    const selectedCount = visibleIds.filter((id) => state.vaultSelectedIds.has(id)).length;
    const allSelected = visibleIds.length > 0 && selectedCount === visibleIds.length;
    const syncDomCardChecks = () => {
      bodyEl.querySelectorAll("[data-vault-item-id]").forEach((node) => {
        const id = node.dataset.vaultItemId || "";
        const sel = state.vaultSelectedIds.has(id);
        node.classList.toggle("is-batch-selected", sel);
        node.classList.toggle("is-selected", sel);
        const chk = node.querySelector(".vr-batch-check");
        if (chk) {
          chk.classList.toggle("is-checked", sel);
          chk.textContent = sel ? "✓" : "";
        }
      });
    };
    clear(vaultBatchBarHost);
    vaultBatchBarHost.append(
      el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
        el("span", { class: "vr-vault-batch-count" }, `已选 ${selectedCount} / ${visibleIds.length} 条`),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          disabled: visibleIds.length === 0,
          onClick: () => {
            if (allSelected) {
              for (const id of visibleIds) state.vaultSelectedIds.delete(id);
            } else {
              for (const id of visibleIds) state.vaultSelectedIds.add(id);
            }
            syncDomCardChecks();
            syncVaultBatchBarUI();
          },
        }, allSelected ? "取消全选" : "全选当前"),
        selectedCount > 0 && !allSelected
          ? el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => {
                state.vaultSelectedIds.clear();
                syncDomCardChecks();
                syncVaultBatchBarUI();
              },
            }, "清空选择")
          : null
      ),
      el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
        selectedCount >= 1
          ? el("button", {
              type: "button",
              class: "btn btn-sm btn-accent-soft",
              title: "把所选爆款送进「选题决策」漏斗，由专属主编筛选今日主推",
              onClick: () => {
                const picked = state.vaultItems.filter((it) => state.vaultSelectedIds.has(it.id));
                if (!picked.length) return;
                cloudCardCallbacks.onSendToTopicEditor(picked.slice(0, 50).map((it) => ({
                  id: it.id,
                  title: it.title,
                  summary: it.summary || "",
                  platform: it.platform,
                  sourceUrl: it.sourceUrl || "",
                  authorName: it.authorName || "",
                  likes: Number(it.metrics?.likes || 0) || 0,
                  collects: Number(it.metrics?.collects || 0) || 0,
                  views: Number(it.metrics?.views || 0) || 0,
                  comments: Number(it.metrics?.comments || 0) || 0,
                })));
              },
            }, `🎯 送入选题决策 (${selectedCount})`)
          : null,
        selectedCount >= 2
          ? el("button", {
              type: "button",
              class: "btn btn-sm btn-primary",
              onClick: () => {
                const picked = state.vaultItems.filter((it) => state.vaultSelectedIds.has(it.id));
                openVaultSynthesizeModal({
                  items: picked,
                  onSendToEditor: (seed) => {
                    state.pendingEditorSeedPrompt = seed;
                    switchTab("editor");
                  },
                  onGoArticle: () => ctx.go("article"),
                  onGoCreate: (theme) => ctx.go("create", { theme }),
                  onReused: async () => {
                    await Promise.all([loadVault(false), loadResurface()]);
                    renderBody();
                  },
                });
              },
            }, `🧪 融合所选 (${selectedCount})`)
          : null,
        el("button", {
          type: "button",
          class: "btn btn-sm btn-danger",
          disabled: selectedCount === 0,
          onClick: () => void batchDeleteVaultItems(visibleIds.filter((id) => state.vaultSelectedIds.has(id))),
        }, selectedCount > 0 ? `🗑 删除选中 (${selectedCount})` : "🗑 删除选中"),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => {
            state.vaultBatchMode = false;
            state.vaultSelectedIds.clear();
            renderBody();
          },
        }, "完成")
      )
    );
  }

  function renderVaultTab() {
    const visiblePlats = VAULT_PLATFORM_FILTERS.filter((pf) => {
      if (pf.id === "all" || state.vaultPlatform === pf.id) return true;
      return (state.vaultPlatformCounts[pf.id] || 0) > 0;
    });

    const visibleVaultItems = getVisibleVaultItems();
    const reloadVaultFromStart = async () => {
      await loadVault(false);
      if (state.tab === "vault") renderBody();
    };

    vaultFiltersHost.replaceChildren(
      ...visiblePlats.map((pf) => {
        const cnt = pf.id === "all" ? state.vaultTotal : (state.vaultPlatformCounts[pf.id] || 0);
        const isAct = state.vaultPlatform === pf.id;
        return el("button", {
          type: "button",
          role: "tab",
          class: "pp-pack-pill" + (isAct ? " is-active" : ""),
          "aria-selected": String(isAct),
          onClick: async () => {
            if (state.vaultPlatform === pf.id) return;
            state.vaultPlatform = pf.id;
            await reloadVaultFromStart();
          },
        }, pf.label, cnt > 0 ? el("span", { class: "pp-pill-cnt" }, String(cnt)) : null);
      })
    );
    if (vaultSearch.value !== state.vaultQ && !vaultComposing) {
      vaultSearch.value = state.vaultQ;
    }
    const sendVaultListToEditor = (items) => {
      const list = Array.isArray(items) ? items.slice(0, 50) : [];
      if (!list.length) return toast("我的爆款库还没有可筛选内容");
      cloudCardCallbacks.onSendToTopicEditor(list.map((it) => ({
        id: it.id,
        title: it.title,
        summary: it.summary || "",
        platform: it.platform,
        sourceUrl: it.sourceUrl || "",
        authorName: it.authorName || "",
        likes: Number(it.metrics?.likes || 0) || 0,
        collects: Number(it.metrics?.collects || 0) || 0,
        views: Number(it.metrics?.views || 0) || 0,
        comments: Number(it.metrics?.comments || 0) || 0,
      })));
    };
    const hasFolders = Boolean(state.vaultFolders && state.vaultFolders.length > 0);
    vaultBatchBtnHost.replaceChildren(
      ...((!hasFolders && visibleVaultItems.length > 0)
        ? [el("button", {
            type: "button",
            class: "btn btn-sm btn-accent-soft",
            title: `将当前列表前 ${Math.min(50, visibleVaultItems.length)} 条送入「选题决策」漏斗`,
            onClick: () => sendVaultListToEditor(visibleVaultItems),
          }, "🎯 送入选题决策")]
        : []),
      ...((visibleVaultItems.length > 0 || state.vaultBatchMode)
        ? [el("button", {
            type: "button",
            class: "btn btn-sm vr-vault-batch-btn" + (state.vaultBatchMode ? " is-active" : ""),
            onClick: () => {
              state.vaultBatchMode = !state.vaultBatchMode;
              if (!state.vaultBatchMode) state.vaultSelectedIds.clear();
              renderBody();
            },
          }, state.vaultBatchMode ? "退出批量" : "批量管理")]
        : [])
    );

    // 2 ultra-compact rows: Row 2A (Freshness & Triage + 1-Click Segmented Sort); Row 2B (Type + Secondary Status + Active Reset)
    const ds = state.vaultDigestStats || {};
    const recentCnt = Math.max(0, Number(state.vaultRecentCount || 0));
    const mkTriageChip = (label, active, onClick, extraCls = "") =>
      el("button", {
        type: "button",
        class: "pp-filter-chip" + (active ? " is-active" : "") + (extraCls ? " " + extraCls : ""),
        "aria-pressed": String(Boolean(active)),
        onClick,
      }, label);

    const recentBtn = el("button", {
      type: "button",
      class: "vr-fresh-toggle" + (state.vaultOnlyRecent ? " is-active" : ""),
      "aria-pressed": String(Boolean(state.vaultOnlyRecent)),
      title: "只看近 3 天新收录到爆款库的内容",
      onClick: () => {
        state.vaultOnlyRecent = !state.vaultOnlyRecent;
        void reloadVaultFromStart();
      },
    },
      "✨ 近3天新收",
      recentCnt > 0 ? el("span", { class: "vr-unread-pill-cnt" }, `(${recentCnt})`) : null
    );

    const vaultFreshTriageGroup = el("div", { class: "vr-ctrl-group is-freshness", role: "group", "aria-label": "新旧与消化筛选" },
      recentBtn,
      mkTriageChip(ds.unorganized > 0 ? `待消化 ${ds.unorganized}` : "待消化", state.vaultDigestStatus === "undigested", () => {
        state.vaultDigestStatus = state.vaultDigestStatus === "undigested" ? "" : "undigested";
        void reloadVaultFromStart();
      }),
      mkTriageChip("★ 仅标星", state.vaultFavoriteOnly, () => {
        state.vaultFavoriteOnly = !state.vaultFavoriteOnly;
        void reloadVaultFromStart();
      }, "is-fav"),
      mkTriageChip(ds.hasTranscript > 0 ? `🎙 有口播 ${ds.hasTranscript}` : "🎙 有口播", state.vaultHasTranscript, () => {
        state.vaultHasTranscript = !state.vaultHasTranscript;
        void reloadVaultFromStart();
      }),
      mkTriageChip(ds.analyzed > 0 ? `已拆解 ${ds.analyzed}` : "已拆解", state.vaultAnalyzed, () => {
        state.vaultAnalyzed = !state.vaultAnalyzed;
        void reloadVaultFromStart();
      })
    );

    const vaultSortOptions = [
      { id: "latest", label: "最新收录", title: "按收录/更新时间从新到旧排序" },
      { id: "published", label: "发布时间", title: "按原帖发布时间从新到旧排序" },
      { id: "likes", label: "点赞", title: "按点赞数从高到低排序" },
      { id: "views", label: "阅读", title: "按阅读/播放量从高到低排序" },
      { id: "heat", label: "热度", title: "按综合热度从高到低排序" },
    ];
    const activeVaultSort = state.vaultSort || "latest";
    const vaultSortGroup = el("div", { class: "vr-ctrl-group is-sort" },
      el("span", { class: "vr-ctrl-label" }, "排序"),
      el("div", { class: "vr-seg-group", role: "radiogroup", "aria-label": "爆款库排序" },
        ...vaultSortOptions.map((opt) => {
          const isAct = activeVaultSort === opt.id;
          return el("button", {
            type: "button",
            role: "radio",
            class: "vr-seg-btn" + (isAct ? " is-active" : ""),
            "aria-checked": String(isAct),
            title: opt.title,
            onClick: () => {
              if (activeVaultSort === opt.id) return;
              state.vaultSort = opt.id;
              void reloadVaultFromStart();
            },
          }, opt.label);
        })
      )
    );

    const vaultTypeGroup = el("div", { class: "vr-seg-group", role: "radiogroup", "aria-label": "按内容类型筛选" },
      ...[
        ["", "全部"],
        ["image", "图文"],
        ["video", "视频"],
        ["article", "长文"],
      ].map(([val, lbl]) => {
        const isAct = (state.vaultContentType || "") === val;
        return el("button", {
          type: "button",
          role: "radio",
          class: "vr-seg-btn" + (isAct ? " is-active" : ""),
          "aria-checked": String(isAct),
          onClick: () => {
            if ((state.vaultContentType || "") === val) return;
            state.vaultContentType = val;
            void reloadVaultFromStart();
          },
        }, lbl);
      })
    );

    const vaultSecondaryStatus = [];
    if (ds.reused > 0 || state.vaultDigestStatus === "reused") {
      vaultSecondaryStatus.push(mkTriageChip(
        ds.reused > 0 ? `✓ 已复用 ${ds.reused}` : "✓ 已复用",
        state.vaultDigestStatus === "reused",
        () => {
          state.vaultDigestStatus = state.vaultDigestStatus === "reused" ? "" : "reused";
          void reloadVaultFromStart();
        }
      ));
    }
    if (ds.evergreen > 0 || state.vaultDigestStatus === "evergreen") {
      vaultSecondaryStatus.push(mkTriageChip(
        ds.evergreen > 0 ? `📌 常青 ${ds.evergreen}` : "📌 常青",
        state.vaultDigestStatus === "evergreen",
        () => {
          state.vaultDigestStatus = state.vaultDigestStatus === "evergreen" ? "" : "evergreen";
          void reloadVaultFromStart();
        }
      ));
    }

    const hasVaultActiveFilter = Boolean(
      state.vaultOnlyRecent ||
      state.vaultFavoriteOnly ||
      state.vaultDigestStatus ||
      state.vaultContentType ||
      state.vaultHasTranscript ||
      state.vaultAnalyzed ||
      state.vaultFolder ||
      (state.vaultPlatform && state.vaultPlatform !== "all") ||
      state.vaultQ.trim()
    );
    const vaultHitCount = state.vaultOnlyRecent
      ? visibleVaultItems.length
      : (state.vaultFilteredTotal || visibleVaultItems.length);
    const vaultResetChip = hasVaultActiveFilter
      ? el("button", {
          type: "button",
          class: "vr-active-reset-chip",
          title: "清空爆款库所有筛选与搜索条件",
          onClick: () => {
            state.vaultPlatform = "all";
            state.vaultOnlyRecent = false;
            state.vaultFavoriteOnly = false;
            state.vaultDigestStatus = "";
            state.vaultContentType = "";
            state.vaultHasTranscript = false;
            state.vaultAnalyzed = false;
            state.vaultFolder = "";
            state.vaultQ = "";
            if (!vaultComposing) vaultSearch.value = "";
            void reloadVaultFromStart();
          },
        },
          el("span", { class: "vr-active-hit-cnt" }, `命中 ${vaultHitCount} 条`),
          el("span", { class: "vr-active-reset-x" }, "· × 重置")
        )
      : null;

    const vaultDock = el("div", { class: "vr-filter-dock" },
      el("div", { class: "vr-filter-subrow" },
        vaultFreshTriageGroup,
        vaultSortGroup
      ),
      el("div", { class: "vr-filter-subrow" },
        el("div", { class: "vr-ctrl-group" },
          vaultTypeGroup,
          vaultSecondaryStatus.length ? el("span", { class: "vr-bar-sep", "aria-hidden": "true" }) : null,
          ...vaultSecondaryStatus
        ),
        vaultResetChip
      )
    );
    vaultSmartBarHost.replaceChildren(vaultDock);

    if (hasFolders) {
      vaultFolderBarHost.hidden = false;
      const folderRightActs = [];
      if (visibleVaultItems.length > 0) {
        folderRightActs.push(el("button", {
          type: "button",
          class: "btn btn-sm btn-accent-soft",
          title: state.vaultFolder
            ? `将专题「${state.vaultFolder}」前 ${Math.min(50, visibleVaultItems.length)} 条送入「选题决策」漏斗`
            : `将当前列表前 ${Math.min(50, visibleVaultItems.length)} 条送入「选题决策」漏斗`,
          onClick: () => sendVaultListToEditor(visibleVaultItems),
        }, state.vaultFolder ? `🎯 送入选题决策 (${Math.min(50, visibleVaultItems.length)})` : "🎯 送入选题决策"));
      }
      if (state.vaultFolder && visibleVaultItems.length >= 2) {
        folderRightActs.push(el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          onClick: () => openVaultSynthesizeModal({
            items: visibleVaultItems.slice(0, 12),
            onSendToEditor: (seed) => {
              state.pendingEditorSeedPrompt = seed;
              switchTab("editor");
            },
            onGoArticle: () => ctx.go("article"),
            onGoCreate: (theme) => ctx.go("create", { theme }),
            onReused: async () => {
              await Promise.all([loadVault(false), loadResurface()]);
              renderBody();
            },
          }),
        }, `🧪 融合本专题 (${Math.min(12, visibleVaultItems.length)} 条)`));
      }
      vaultFolderBarHost.replaceChildren(
        el("button", {
          type: "button",
          class: "pp-filter-chip" + (!state.vaultFolder ? " is-active" : ""),
          onClick: async () => {
            state.vaultFolder = "";
            await reloadVaultFromStart();
          },
        }, "全部专题"),
        ...state.vaultFolders.map((f) => el("button", {
          type: "button",
          class: "pp-filter-chip" + (state.vaultFolder === f ? " is-active" : ""),
          onClick: async () => {
            state.vaultFolder = state.vaultFolder === f ? "" : f;
            await reloadVaultFromStart();
          },
        }, `📁 ${f} ${state.vaultFolderCounts?.[f] || ""}`)),
        ...(folderRightActs.length
          ? [el("div", { class: "row", style: { marginLeft: "auto", gap: "6px", alignItems: "center", flexWrap: "wrap" } }, ...folderRightActs)]
          : [])
      );
    } else {
      vaultFolderBarHost.hidden = true;
      clear(vaultFolderBarHost);
    }

    syncVaultBatchBarUI();

    if (vaultNav.parentNode !== bodyEl) bodyEl.appendChild(vaultNav);

    if (!state.vaultResurface) void loadResurface().then(() => { if (state.tab === "vault") renderBody(); });
    const resurfaceStrip = renderVaultResurfaceStrip({
      data: state.vaultResurface,
      collapsed: state.resurfaceCollapsed,
      onToggle: () => {
        state.resurfaceCollapsed = !state.resurfaceCollapsed;
        try { localStorage.setItem("handraw:viral:resurfaceCollapsed", state.resurfaceCollapsed ? "1" : "0"); } catch {}
        renderBody();
      },
      onOpenItem: (it) => void openVaultDetailModal(it, { items: visibleVaultItems, index: Math.max(0, visibleVaultItems.findIndex((x) => x.id === it.id)) }),
      onSendToEditor: (it) => {
        state.pendingEditorSeedPrompt = `旧藏唤醒二创：《${it.title || ""}》\n${it.reuseSummary || it.summary || ""}`.trim();
        switchTab("editor");
      },
      onMarkStatus: async (it, status) => {
        try {
          await api("PATCH", `/api/viral/${encodeURIComponent(it.id)}`, { digestStatus: status });
          inkFeedback(status === "evergreen" ? "已标为常青参考" : "已归档不再推送", { tone: "seal" });
          await Promise.all([loadVault(false), loadResurface()]);
          renderBody();
        } catch (err) {
          toast(err?.message || "操作失败");
        }
      },
    });
    if (resurfaceStrip) bodyEl.appendChild(resurfaceStrip);

    if (!visibleVaultItems.length) {
      bodyEl.append(
        el("div", { class: "vr-empty card" },
          el("div", { style: { fontSize: "28px", lineHeight: 1 } }, "🔥"),
          el("strong", { style: { fontSize: "15.5px" } }, state.vaultTotal === 0 ? "还没有收藏的爆款素材" : "当前筛选条件下没有匹配记录"),
          el("p", { class: "muted", style: { maxWidth: "480px", textAlign: "center", lineHeight: "1.65", margin: "4px 0 10px" } },
            state.vaultOnlyRecent && state.vaultTotal > 0
              ? "近 3 天暂无新收录的爆款素材，可以点击「× 重置」查看全部收藏，或去对标雷达挑选新素材。"
              : "可以从「对标雷达」一键收藏高倍率黑马作品，或在浏览小红书/抖音/B站/X/YouTube 时点击「手绘风灵感捕手」永久沉淀到本地爆款库。"
          ),
          el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap", justifyContent: "center" } },
            hasVaultActiveFilter
              ? el("button", {
                  type: "button",
                  class: "btn btn-sm",
                  onClick: () => {
                    state.vaultPlatform = "all";
                    state.vaultOnlyRecent = false;
                    state.vaultFavoriteOnly = false;
                    state.vaultDigestStatus = "";
                    state.vaultContentType = "";
                    state.vaultHasTranscript = false;
                    state.vaultAnalyzed = false;
                    state.vaultFolder = "";
                    state.vaultQ = "";
                    if (!vaultComposing) vaultSearch.value = "";
                    void reloadVaultFromStart();
                  },
                }, "× 重置筛选")
              : null,
            el("button", { type: "button", class: "btn btn-primary btn-sm", onClick: () => switchTab("radar") }, "去对标雷达逛逛"),
            el("button", { type: "button", class: "btn btn-sm", onClick: () => openManualAddModal("link") }, "＋ 爆款收录")
          )
        )
      );
      return;
    }

    if (state.viewMode === "list") {
      const listWrap = el("div", { class: "vr-list-wrap" });
      appendBucketedListNodes(
        listWrap,
        visibleVaultItems,
        visibleVaultItems,
        0,
        getVaultPrimaryDateIso,
        renderVaultListRow,
        isVaultTimeSorted()
      );
      currentVaultListEl = listWrap;
      bodyEl.appendChild(listWrap);
      const sentinel = el("div", { class: "vr-waterfall-sentinel muted" });
      bodyEl.appendChild(sentinel);
      observeWaterfallSentinel(sentinel);
      updateVaultSentinelText();
      return;
    }

    if (state.viewMode === "split") {
      renderVaultSplitView(bodyEl);
      return;
    }

    const grid = masonry({ class: "vr-masonry-grid" }, ...visibleVaultItems.map((it, idx) => renderVaultCard(it, idx)));
    currentMasonryGrid = grid;
    bodyEl.appendChild(grid);
    const sentinel = el("div", { class: "vr-waterfall-sentinel muted" });
    bodyEl.appendChild(sentinel);
    observeWaterfallSentinel(sentinel);
    updateVaultSentinelText();
  }

  function toggleVaultBatchSelectionInPlace(it, cardNode) {
    const nextSel = !state.vaultSelectedIds.has(it.id);
    if (nextSel) state.vaultSelectedIds.add(it.id);
    else state.vaultSelectedIds.delete(it.id);
    cardNode.classList.toggle("is-batch-selected", nextSel);
    cardNode.classList.toggle("is-selected", nextSel);
    const chk = cardNode.querySelector(".vr-batch-check");
    if (chk) {
      chk.classList.toggle("is-checked", nextSel);
      chk.textContent = nextSel ? "✓" : "";
    }
    syncVaultBatchBarUI();
  }

  function renderVaultListRow(it, idx) {
    const pInfo = platformInfo(it.platform);
    const imgSrc = it.coverPath ? localImg(it.coverPath, 520) : (it.coverUrl ? viralCoverImg(it.coverUrl, 520) : "");
    const inBatch = Boolean(state.vaultBatchMode);
    const isBatchSelected = inBatch && state.vaultSelectedIds.has(it.id);
    const hasTranscript = Boolean((it.transcript?.rawText || "").trim() || (Array.isArray(it.transcript?.segments) && it.transcript.segments.length > 0));
    const topCommentCount = Array.isArray(it.topComments) ? it.topComments.length : 0;
    const hookTeaser = String(it.analysis?.hookFormula || it.reuseSummary || "").trim();
    const metrics = renderMetricChips(it.metrics, { maxChips: 5, compact: true });
    const vaultDateIso = getVaultPrimaryDateIso(it);
    const isDone = it.digestStatus === "reused" || it.digestStatus === "archived" || (Array.isArray(it.usedInRefs) && it.usedInRefs.length > 0);
    const fresh = classifyItemFreshness(vaultDateIso, { isDone });
    const freshCls = fresh.tier === "fresh"
      ? " is-fresh-new"
      : (fresh.tier === "old" ? (isDone ? " is-read-dim is-seen-old" : " is-seen-old") : "");
    const timeTitle = state.vaultSort === "published"
      ? (vaultDateIso ? `发布时间：${fmtDateShort(vaultDateIso)}` : "")
      : (vaultDateIso ? `收录时间：${fmtDateShort(vaultDateIso)}` : "");

    const favStar = el("button", {
      type: "button",
      class: "vr-star-btn" + (it.favorite ? " is-fav" : ""),
      title: it.favorite ? "取消标星" : "标星收藏",
      onClick: async (e) => {
        e.stopPropagation();
        const next = !it.favorite;
        try {
          await api("PATCH", `/api/viral/${encodeURIComponent(it.id)}`, { favorite: next });
          it.favorite = next;
          favStar.classList.toggle("is-fav", next);
          favStar.textContent = next ? "★" : "☆";
        } catch (err) { toast(err.message); }
      },
    }, it.favorite ? "★" : "☆");

    const row = el("article", {
      class: "vr-list-row" + freshCls + (inBatch ? " is-batch-mode" : "") + (isBatchSelected ? " is-batch-selected is-selected" : ""),
      dataset: { vaultItemId: it.id },
      onClick: () => {
        if (state.vaultBatchMode) {
          toggleVaultBatchSelectionInPlace(it, row);
          return;
        }
        const vis = getVisibleVaultItems();
        void openVaultDetailModal(it, { items: vis, index: Math.max(0, vis.indexOf(it)) });
      },
    },
      inBatch
        ? el("span", { class: "vr-batch-check is-inline" + (isBatchSelected ? " is-checked" : ""), "aria-hidden": "true" }, isBatchSelected ? "✓" : "")
        : null,
      el("div", { class: "vr-list-thumb" },
        imgSrc
          ? el("img", { src: imgSrc, alt: "", loading: "lazy", decoding: "async", "data-local-fallback": "1", onError: (ev) => { ev.currentTarget.style.display = "none"; } })
          : el("span", { class: `vr-plat-badge is-${pInfo.tone}`, style: { position: "static" } }, pInfo.short)
      ),
      el("div", { class: "vr-list-main" },
        el("div", { class: "vr-list-title-line" },
          fresh.tier === "fresh"
            ? el("span", { class: "vr-fresh-badge is-today", title: fresh.isToday ? "今日新收" : "24小时内新收" }, fresh.isToday ? "今日" : "新收")
            : (isDone ? el("span", { class: "vr-seen-pill" }, it.digestStatus === "archived" ? "已归档" : "已复用") : null),
          el("span", { class: `vr-plat-badge is-${pInfo.tone}`, style: { position: "static", flexShrink: 0 } }, pInfo.short),
          el("h3", { class: "vr-list-title" }, it.title || "未命名爆款"),
          (it.analysis?.hookFormula || it.analysis?.whyItWorked) ? el("span", { class: "vr-analyzed-pill" }, "已拆解") : null,
          hasTranscript ? el("span", { class: "vr-signal-pill" }, "🎙 有口播") : null,
          topCommentCount > 0 ? el("span", { class: "vr-signal-pill" }, `💬 热评 ${topCommentCount}`) : null,
          it.folder ? el("span", { class: "va-mini-tag" }, `📁 ${it.folder}`) : null
        ),
        el("div", { class: "vr-list-sub-line" },
          it.authorName ? el("span", { class: "vr-list-author" }, `@${it.authorName}`) : null,
          Number(it.metrics?.followers || 0) > 0 ? el("span", { class: "muted" }, `粉 ${fmtCount(it.metrics.followers)}`) : null,
          fresh.relativeTime
            ? el("span", {
                class: "vr-time-badge" + (fresh.tier === "fresh" ? " is-fresh" : (fresh.tier === "old" ? " is-old" : "")),
                title: timeTitle || undefined,
              }, fresh.relativeTime)
            : null,
          hookTeaser ? el("span", { class: "vr-hook-inline", title: hookTeaser }, `🪝 ${hookTeaser.slice(0, 72)}`) : null,
          ...(Array.isArray(it.tags) ? it.tags.slice(0, 3).map((t) => el("span", { class: "vr-mini-hash" }, `#${t}`)) : [])
        )
      ),
      el("div", { class: "vr-list-metrics" }, ...metrics),
      el("div", { class: "vr-list-actions" },
        favStar,
        it.sourceUrl
          ? el("button", { type: "button", class: "btn btn-sm", title: "打开原帖", onClick: (e) => { e.stopPropagation(); openURL(it.sourceUrl); } }, "↗")
          : null
      )
    );
    return row;
  }

  function renderVaultSplitView(host) {
    const items = getVisibleVaultItems();
    if (!items.length) return;
    let activeIdx = Math.max(0, items.findIndex((x) => x.id === state.vaultSplitActiveId));
    state.vaultSplitActiveId = items[activeIdx]?.id || "";

    const listPane = el("div", { class: "vr-split-list" });
    const readerPane = el("div", { class: "vr-split-reader" });
    const splitWrap = el("div", { class: "vr-split-wrap" }, listPane, readerPane);
    host.appendChild(splitWrap);

    const listNodes = [];
    const paintReader = () => {
      clear(readerPane);
      const it = items[activeIdx];
      if (!it) return;
      state.vaultSplitActiveId = it.id;
      listNodes.forEach((node, i) => node.classList.toggle("is-active", i === activeIdx));

      const pInfo = platformInfo(it.platform);
      const metrics = renderMetricChips(it.metrics, { maxChips: 8 });
      const descText = String(it.rawText || it.summary || "").trim();
      const isLongForm = (it.platform === "wechat_article" || it.platform === "rss" || it.platform === "web") && it.contentType !== "gallery";
      const galleryImgs = (Array.isArray(it.imagePaths) && it.imagePaths.length)
        ? it.imagePaths.map((p) => localImg(p, 520))
        : (it.coverPath ? [localImg(it.coverPath, 520)] : (it.coverUrl ? [viralCoverImg(it.coverUrl, 520)] : []));

      const starBtn = el("button", {
        type: "button",
        class: "btn btn-sm" + (it.favorite ? " btn-primary" : ""),
        onClick: async () => {
          const next = !it.favorite;
          try {
            await api("PATCH", `/api/viral/${encodeURIComponent(it.id)}`, { favorite: next });
            it.favorite = next;
            paintReader();
            if (next) inkFeedback("已标星", { icon: "star", tone: "seal" });
          } catch (err) { toast(err?.message || "操作失败"); }
        },
      }, it.favorite ? "★ 已标星 (F)" : "☆ 标星 (F)");

      const navBar = buildDetailNavBar({
        index: activeIdx,
        total: items.length,
        sourceLabel: `爆款库 · ${pInfo.short}`,
        hintText: "J/K 切换 · F 标星 · Enter 打开拆解工作台",
        onPrev: () => selectIndex(activeIdx - 1),
        onNext: () => selectIndex(activeIdx + 1),
        extraActions: [
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            onClick: () => void openVaultDetailModal(it, { items, index: activeIdx }),
          }, "⤢ 完整详情 / AI 拆解"),
        ],
      });

      const analysisBox = (it.analysis?.hookFormula || it.analysis?.whyItWorked)
        ? el("div", { class: "vr-split-analysis-card" },
            el("strong", { style: { fontSize: "12.5px" } }, "✨ AI 爆款拆解摘要"),
            it.analysis.hookFormula ? el("div", { class: "vr-split-analysis-line" }, el("strong", null, "钩子公式："), it.analysis.hookFormula) : null,
            it.analysis.whyItWorked ? el("div", { class: "vr-split-analysis-line" }, el("strong", null, "爆款归因："), it.analysis.whyItWorked) : null
          )
        : null;

      const transcriptBox = (it.transcript?.rawText || "").trim()
        ? el("div", { class: "vr-split-analysis-card" },
            el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
              el("strong", { style: { fontSize: "12.5px" } }, "🎙 口播逐字稿摘录"),
              el("button", {
                type: "button",
                class: "btn-link",
                style: { fontSize: "12px" },
                onClick: () => void openVaultDetailModal(it, { items, index: activeIdx, initialTab: "transcript" }),
              }, "查看完整时间戳 →")
            ),
            el("div", { class: "muted", style: { fontSize: "12.5px", lineHeight: "1.6", whiteSpace: "pre-wrap" } },
              (it.transcript.cleanScript || it.transcript.rawText).slice(0, 320) + ((it.transcript.rawText.length > 320) ? "…" : "")
            )
          )
        : null;

      const scrollBody = el("div", { class: "vr-split-reader-body" },
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } },
          el("span", { class: `vr-plat-badge is-${pInfo.tone}`, style: { position: "static" } }, pInfo.short),
          it.authorName ? el("strong", { style: { fontSize: "13px" } }, `@${it.authorName}`) : null,
          it.folder ? el("span", { class: "va-mini-tag" }, `📁 ${it.folder}`) : null,
          ...(Array.isArray(it.tags) ? it.tags.slice(0, 5).map((t) => el("span", { class: "vr-mini-hash" }, `#${t}`)) : [])
        ),
        el("h3", { class: "vr-split-reader-title" }, it.title || "未命名爆款"),
        metrics.length ? el("div", { class: "vr-metrics-row" }, ...metrics) : null,
        analysisBox,
        transcriptBox,
        galleryImgs.length
          ? el("div", { class: "vr-split-media-strip" },
              ...galleryImgs.slice(0, 4).map((src) => el("img", {
                class: "vr-split-media-img",
                src,
                alt: "",
                loading: "lazy",
                "data-local-fallback": "1",
                onClick: () => void openVaultDetailModal(it, { items, index: activeIdx }),
                onError: (ev) => { ev.currentTarget.style.display = "none"; },
              }))
            )
          : null,
        descText
          ? (isLongForm
              ? renderMagazineArticleBody({
                  title: it.title || "",
                  bodyText: descText,
                  summaryText: it.summary || "",
                  coverUrl: it.coverUrl || "",
                  sourceUrl: it.sourceUrl || "",
                  copyTextValue: descText,
                  compact: true,
                })
              : el("div", { class: "vr-radar-body-text" }, descText))
          : null,
        renderTopCommentsSection(it.topComments)
      );

      const foot = el("div", { class: "vr-split-reader-foot" },
        starBtn,
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => void openVaultDetailModal(it, { items, index: activeIdx, initialTab: "analysis" }),
        }, "✨ AI 拆解"),
        it.sourceUrl
          ? el("button", { type: "button", class: "btn btn-sm", onClick: () => openURL(it.sourceUrl) }, "原帖 ↗")
          : null
      );
      readerPane.append(navBar, scrollBody, foot);
    };

    const selectIndex = (nextIdx, scrollIntoView = true) => {
      if (nextIdx < 0 || nextIdx >= items.length) return;
      activeIdx = nextIdx;
      paintReader();
      if (scrollIntoView) listNodes[activeIdx]?.scrollIntoView?.({ block: "nearest", behavior: "smooth" });
    };

    const useVaultSplitBuckets = isVaultTimeSorted();
    const splitNowMs = Date.now();
    const splitBucketCounts = { today: 0, yesterday: 0, week: 0, earlier: 0 };
    if (useVaultSplitBuckets) {
      for (const it of items) {
        const bk = classifyItemFreshness(getVaultPrimaryDateIso(it), { nowMs: splitNowMs }).bucket;
        splitBucketCounts[bk] = (splitBucketCounts[bk] || 0) + 1;
      }
    }
    let lastSplitBucket = "";
    items.forEach((it, idx) => {
      const pInfo = platformInfo(it.platform);
      const imgSrc = it.coverPath ? localImg(it.coverPath, 520) : (it.coverUrl ? viralCoverImg(it.coverUrl, 520) : "");
      const hasTr = Boolean((it.transcript?.rawText || "").trim());
      const isDone = it.digestStatus === "reused" || it.digestStatus === "archived" || (Array.isArray(it.usedInRefs) && it.usedInRefs.length > 0);
      const fresh = classifyItemFreshness(getVaultPrimaryDateIso(it), { isDone, nowMs: splitNowMs });
      if (useVaultSplitBuckets && fresh.bucket !== lastSplitBucket) {
        listPane.appendChild(renderTimeBucketDivider(fresh.bucket, splitBucketCounts[fresh.bucket] || 1));
        lastSplitBucket = fresh.bucket;
      }
      const freshCls = fresh.tier === "fresh"
        ? " is-fresh-new"
        : (fresh.tier === "old" ? (isDone ? " is-read-dim is-seen-old" : " is-seen-old") : "");
      const btn = el("button", {
        type: "button",
        class: "vr-split-item" + (idx === activeIdx ? " is-active" : "") + freshCls,
        dataset: { vaultItemId: it.id },
        onClick: () => selectIndex(idx, false),
      },
        imgSrc ? el("img", { class: "vr-split-item-thumb", src: imgSrc, alt: "", loading: "lazy", "data-local-fallback": "1", onError: (ev) => { ev.currentTarget.style.display = "none"; } }) : null,
        el("div", { class: "vr-split-item-body" },
          el("div", { class: "vr-split-item-title" }, it.title || "未命名爆款"),
          el("div", { class: "vr-split-item-meta" },
            fresh.tier === "fresh"
              ? el("span", { class: "vr-fresh-badge is-today" }, fresh.isToday ? "今日" : "新收")
              : (isDone ? el("span", { class: "vr-seen-pill" }, it.digestStatus === "archived" ? "已归档" : "已复用") : null),
            el("span", { class: `vr-plat-badge is-${pInfo.tone}`, style: { position: "static" } }, pInfo.short),
            it.authorName ? el("span", { class: "vr-split-item-author" }, `@${it.authorName}`) : null,
            fresh.relativeTime
              ? el("span", { class: "vr-time-badge" + (fresh.tier === "fresh" ? " is-fresh" : (fresh.tier === "old" ? " is-old" : "")) }, fresh.relativeTime)
              : null,
            it.favorite ? el("span", { class: "vr-star-inline" }, "★") : null,
            hasTr ? el("span", { class: "vr-signal-pill" }, "🎙") : null,
            (it.analysis?.hookFormula || it.analysis?.whyItWorked) ? el("span", { class: "vr-analyzed-pill" }, "拆") : null
          )
        )
      );
      listNodes.push(btn);
      listPane.appendChild(btn);
    });
    if (state.vaultHasMore) {
      const displayTotal = state.vaultFilteredTotal || state.vaultTotal;
      listPane.appendChild(
        el("button", {
          type: "button",
          class: "btn btn-sm",
          style: { margin: "8px auto" },
          onClick: () => void loadVault(true),
        }, `加载更多 (${items.length}/${displayTotal})`)
      );
    }

    const onSplitKey = (e) => {
      if (!splitWrap.isConnected || state.tab !== "vault" || state.viewMode !== "split") return;
      if (document.querySelector("dialog.modal[open], html.no-dialog dialog.modal[open]")) return;
      if (isTypingOrImeEvent(e) || e.ctrlKey || e.metaKey || e.altKey) return;
      const k = e.key;
      if (k === "j" || k === "J" || k === "ArrowDown") {
        e.preventDefault();
        selectIndex(Math.min(items.length - 1, activeIdx + 1));
      } else if (k === "k" || k === "K" || k === "ArrowUp") {
        e.preventDefault();
        selectIndex(Math.max(0, activeIdx - 1));
      } else if (k === "Enter") {
        const cur = items[activeIdx];
        if (cur) {
          e.preventDefault();
          void openVaultDetailModal(cur, { items, index: activeIdx });
        }
      } else if (k === "f" || k === "F") {
        e.preventDefault();
        readerPane.querySelector(".vr-split-reader-foot button")?.click();
      }
    };
    window.addEventListener("keydown", onSplitKey);
    currentSplitCleanup = () => window.removeEventListener("keydown", onSplitKey);
    paintReader();
  }

  function renderVaultCard(it, idx = -1) {
    const pInfo = platformInfo(it.platform);
    const imgSrc = it.coverPath ? localImg(it.coverPath, 520) : (it.coverUrl ? viralCoverImg(it.coverUrl, 520) : "");

    let imgEl = null;
    if (imgSrc) {
      imgEl = el("img", {
        src: imgSrc,
        alt: it.title || "",
        class: "vr-wf-img",
        loading: "lazy",
        decoding: "async",
        "data-local-fallback": "1",
        dataset: { src: imgSrc, sized: "0" },
        onLoad: (ev) => {
          const img = ev.currentTarget;
          if (img.naturalWidth > 0 && img.naturalHeight > 0) {
            const clampedH = Math.min(img.naturalHeight, Math.round(img.naturalWidth * 1.25));
            mediaEl.style.aspectRatio = `${img.naturalWidth} / ${clampedH}`;
          }
          img.dataset.sized = "1";
          currentMasonryGrid?.relayout?.();
        },
      });
      attachRetryableCoverError(imgEl, {
        originalSrc: imgSrc,
        fallbackTitle: it.title || "未命名爆款",
        sourceUrl: it.sourceUrl,
        onUnobserve: (elNode) => imgRecycleObserver?.unobserve(elNode),
        onReloadSuccess: () => currentMasonryGrid?.relayout?.(),
      });
      ensureImgRecycleObserver()?.observe(imgEl);
    }

    const favStar = el("button", {
      type: "button",
      class: "vr-star-btn" + (it.favorite ? " is-fav" : ""),
      title: it.favorite ? "取消标星" : "标星收藏",
      onClick: async (e) => {
        e.stopPropagation();
        const next = !it.favorite;
        try {
          await api("PATCH", `/api/viral/${encodeURIComponent(it.id)}`, { favorite: next });
          it.favorite = next;
          favStar.classList.toggle("is-fav", next);
          favStar.textContent = next ? "★" : "☆";
        } catch (err) { toast(err.message); }
      },
    }, it.favorite ? "★" : "☆");

    const inBatch = Boolean(state.vaultBatchMode);
    const isBatchSelected = inBatch && state.vaultSelectedIds.has(it.id);

    const vaultTypeBadge = resolveMediaTypeBadge(it);
    const hasLocalPersisted = Boolean(it.coverPath || it.videoPath || (Array.isArray(it.imagePaths) && it.imagePaths.length > 0) || String(it.fullText || "").trim().length > 40);
    const hasTranscript = Boolean((it.transcript?.rawText || "").trim() || (Array.isArray(it.transcript?.segments) && it.transcript.segments.length > 0));
    const topCommentCount = Array.isArray(it.topComments) ? it.topComments.length : 0;
    const hookTeaser = String(it.analysis?.hookFormula || "").trim();
    const vaultDateIso = getVaultPrimaryDateIso(it);
    const isDone = it.digestStatus === "reused" || it.digestStatus === "archived" || (Array.isArray(it.usedInRefs) && it.usedInRefs.length > 0);
    const fresh = classifyItemFreshness(vaultDateIso, { isDone });
    const freshCls = fresh.tier === "fresh"
      ? " is-fresh-new"
      : (fresh.tier === "old" ? (isDone ? " is-read-dim is-seen-old" : " is-seen-old") : "");

    const mediaEl = el("div", {
      class: "vr-wf-media",
      style: { aspectRatio: defaultAspectRatio(it.platform, it.contentType) },
    },
      imgEl || el("div", { class: "vr-text-cover" }, it.title || "未命名爆款"),
      el("div", { class: "vr-wf-badges-tl" },
        el("span", { class: `vr-plat-badge is-${pInfo.tone}`, style: { position: "static" } }, pInfo.short),
        fresh.tier === "fresh"
          ? el("span", { class: "vr-fresh-badge is-today", title: fresh.isToday ? "今日新收" : "24小时内新收" }, fresh.isToday ? "今日" : "新收")
          : null,
        hasLocalPersisted
          ? el("span", { class: "vr-full-pill", title: "图文/正文资源已持久化保存到本机爆款库" }, "✓ 已落盘")
          : null,
        it.analysis?.hookFormula || it.analysis?.whyItWorked
          ? el("span", { class: "vr-analyzed-pill" }, "已拆解")
          : null
      ),
      inBatch
        ? el("span", {
            class: "vr-batch-check" + (isBatchSelected ? " is-checked" : ""),
            "aria-hidden": "true",
          }, isBatchSelected ? "✓" : "")
        : (vaultTypeBadge
            ? el("div", { class: "vr-wf-badges-tr" },
                el("span", {
                  class: `vr-type-pill is-${vaultTypeBadge.kind}`,
                  title: vaultTypeBadge.title,
                }, vaultTypeBadge.label)
              )
            : null),
      inBatch
        ? null
        : el("div", { class: "pp-card-hover-bar" },
            it.sourceUrl
              ? el("button", {
                  type: "button",
                  class: "pp-hover-btn",
                  title: `复制原帖链接：${it.sourceUrl}`,
                  onClick: async (e) => {
                    e.stopPropagation();
                    toast(await copyText(it.sourceUrl) ? "✓ 已复制原帖链接" : "复制失败");
                  },
                }, "🔗")
              : null,
            it.sourceUrl
              ? el("button", {
                  type: "button",
                  class: "pp-hover-btn",
                  title: "在浏览器打开原帖",
                  onClick: (e) => {
                    e.stopPropagation();
                    openURL(it.sourceUrl);
                  },
                }, "↗")
              : null,
            el("button", {
              type: "button",
              class: "pp-hover-btn is-danger",
              title: "从爆款库删除",
              onClick: (e) => {
                e.stopPropagation();
                void deleteVaultItem(it, { cardEl: card });
              },
            }, "🗑")
          )
    );

    const metrics = renderMetricChips(it.metrics, { maxChips: 5, compact: true });
    const signalPills = [
      hasTranscript ? el("span", { class: "vr-signal-pill", title: "已提取视频口播逐字稿" }, "🎙 有口播") : null,
      topCommentCount > 0 ? el("span", { class: "vr-signal-pill", title: `已收录 ${topCommentCount} 条热评` }, `💬 热评 ${topCommentCount}`) : null,
    ].filter(Boolean);

    const card = el("article", {
      class: "vr-card vr-wf-card" + freshCls + (inBatch ? " is-batch-mode" : "") + (isBatchSelected ? " is-batch-selected is-selected" : ""),
      dataset: { vaultItemId: it.id },
      onClick: () => {
        if (state.vaultBatchMode) {
          toggleVaultBatchSelectionInPlace(it, card);
          return;
        }
        const vis = getVisibleVaultItems();
        const liveIdx = vis.indexOf(it);
        void openVaultDetailModal(it, { items: vis, index: Math.max(0, liveIdx >= 0 ? liveIdx : idx) });
      },
    },
      mediaEl,
      el("div", { class: "vr-card-body" },
        el("div", { class: "vr-card-title-row" },
          el("h3", { class: "vr-card-title" }, it.title || "未命名爆款"),
          favStar
        ),
        el("div", { class: "vr-card-meta" },
          it.authorName ? el("span", { class: "vr-author" }, `@${it.authorName}`) : el("span", null, ""),
          (() => {
            const fullDate = fmtDateShort(vaultDateIso);
            const titleStr = state.vaultSort === "published"
              ? (fullDate ? `发布时间：${fullDate}` : "")
              : (fullDate ? `收录时间：${fullDate}` : "");
            const label = fresh.relativeTime || fullDate;
            return el("div", { class: "vr-card-meta-right" },
              isDone ? el("span", { class: "vr-seen-pill" }, it.digestStatus === "archived" ? "已归档" : "已复用") : null,
              label
                ? el("span", {
                    class: "vr-time-badge" + (fresh.tier === "fresh" ? " is-fresh" : (fresh.tier === "old" ? " is-old" : "")),
                    title: titleStr || undefined,
                  }, label)
                : null
            );
          })()
        ),
        metrics.length ? el("div", { class: "vr-metrics-row" }, ...metrics) : null,
        signalPills.length ? el("div", { class: "vr-signal-row" }, ...signalPills) : null,
        hookTeaser ? el("div", { class: "vr-hook-teaser", title: hookTeaser }, `🪝 ${hookTeaser}`) : null,
        (it.folder || it.structureTag || it.digestStatus === "evergreen")
          ? el("div", { class: "vr-vault-alchemy-row" },
              it.folder ? el("span", { class: "va-mini-tag" }, `📁 ${it.folder}`) : null,
              it.structureTag ? el("span", { class: "va-mini-tag is-dim" }, it.structureTag) : null,
              it.digestStatus === "evergreen" ? el("span", { class: "va-mini-tag is-warn" }, "📌 常青") : null
            )
          : null,
        (Array.isArray(it.tags) && it.tags.length > 0)
          ? el("div", { class: "vr-card-tags-row" },
              ...it.tags.slice(0, 3).map((t) => el("span", { class: "vr-mini-hash" }, `#${t}`))
            )
          : null,
        it.reuseSummary ? el("div", { class: "vr-vault-reuse-line", title: it.reuseSummary }, `→ ${it.reuseSummary}`) : null,
        (() => {
          const hit = state.vaultTranscriptMatches?.[it.id];
          if (!hit || !hit.snippet) return null;
          const ms = Math.max(0, Number(hit.startMs || 0));
          const sec = Math.floor(ms / 1000);
          const mm = String(Math.floor(sec / 60)).padStart(2, "0");
          const ss = String(sec % 60).padStart(2, "0");
          return el("button", {
            type: "button",
            class: "vr-tr-hit-pill",
            title: `点击打开「口播稿」并跳转到 ${mm}:${ss}`,
            onClick: (e) => {
              e.stopPropagation();
              const vis = getVisibleVaultItems();
              void openVaultDetailModal(it, { items: vis, index: Math.max(0, vis.indexOf(it)), initialTab: "transcript", seekMs: ms });
            },
          }, `🎙 ${mm}:${ss} “${hit.snippet}”`);
        })()
      )
    );
    return card;
  }

  async function openVaultDetailModal(initialItem, opts = {}) {
    const navItems = (Array.isArray(opts?.items) && opts.items.length > 0)
      ? opts.items
      : (state.vaultItems.some((x) => x.id === initialItem?.id) ? state.vaultItems : [initialItem]);
    let curIndex = typeof opts?.index === "number" && opts.index >= 0 && opts.index < navItems.length
      ? opts.index
      : Math.max(0, navItems.findIndex((x) => x && initialItem && x.id === initialItem.id));

    let it = navItems[curIndex] || initialItem;
    let vaultYtVid = "";
    let vaultBiliBvid = "";
    let vaultXStatusId = "";
    const hydrateVaultItem = () => {
      const latestVault = (state.vaultItems || []).find((x) => x.id === it?.id);
      if (latestVault) it = latestVault;
      vaultYtVid = it?.platform === "youtube" ? extractYouTubeVid(it.sourceUrl) : "";
      vaultBiliBvid = it?.platform === "bilibili" ? extractBilibiliBvid(it.sourceUrl || it.canonicalKey) : "";
      vaultXStatusId = it?.platform === "x_article" ? extractXStatusId(it.sourceUrl || it.canonicalKey) : "";
      if (vaultYtVid && !it.videoPath && cachedYouTubeVideoPaths.get(vaultYtVid)) {
        it = { ...it, videoPath: cachedYouTubeVideoPaths.get(vaultYtVid) };
      } else if (vaultBiliBvid && !it.videoPath && cachedBilibiliVideoPaths.get(vaultBiliBvid)) {
        it = { ...it, videoPath: cachedBilibiliVideoPaths.get(vaultBiliBvid) };
      } else if (vaultXStatusId && !it.videoPath && cachedXVideoPaths.get(vaultXStatusId)) {
        it = { ...it, videoPath: cachedXVideoPaths.get(vaultXStatusId) };
      }
    };
    hydrateVaultItem();

    const models = await ensureModels();
    const isVideoVaultInitial = isVideoContentItem(it);
    const hasTranscriptInitial = Boolean((it.transcript?.rawText || "").trim() || extractSubtitleText(it.rawText || it.summary || ""));
    let activeRightTab = (opts?.initialTab === "transcript" && (isVideoVaultInitial || hasTranscriptInitial))
      ? "transcript"
      : (opts?.initialTab === "notes"
        ? "notes"
        : (opts?.initialTab === "analysis"
          ? "analysis"
          : ((it.notes && !(it.analysis?.hookFormula || it.analysis?.whyItWorked)) ? "notes" : "analysis")));
    let pendingSeekMs = Number(opts?.seekMs || 0) > 0 ? Number(opts.seekMs) : 0;
    let showMetricsEdit = false;
    let isCachingVideo = false;
    let vaultYouTubeFetching = false;
    let vaultTranslatedTitle = "";
    let vaultTranslatedBody = "";
    let vaultShowZh = false;
    let unbindVaultKeys = null;
    let triggerVaultStar = null;
    let trSubTab = it.transcript?.cleanScript ? "clean" : "raw";
    let trQuote = null;
    let trQuoteLoading = false;
    let trQuoteErr = "";
    let trQuoteVideoKey = "";
    let trExtracting = false;
    let trExtractStep = 0;
    let trExtractStatus = {
      stepIndex: 0,
      percent: 15,
      label: "正在提取视频声音…",
      detail: "正在从本地视频抽取并压缩音频轨，请稍候…",
      elapsedSec: 0,
    };
    let trProgressEls = null;
    let trStatusPollTimer = 0;
    let trPlaybackUnsub = null;
    let modalClosed = false;
    const stopTrPlaybackSync = () => {
      if (typeof trPlaybackUnsub === "function") {
        try { trPlaybackUnsub(); } catch {}
        trPlaybackUnsub = null;
      }
    };
    const fmtTsMilli = (ms) => {
      const v = Math.max(0, Math.floor(Number(ms || 0)));
      const mm = String(Math.floor(v / 60000)).padStart(2, "0");
      const ss = String(Math.floor((v % 60000) / 1000)).padStart(2, "0");
      const rem = String(v % 1000).padStart(3, "0");
      return `${mm}:${ss}.${rem}`;
    };
    const stopTrStatusPolling = () => {
      if (trStatusPollTimer) {
        window.clearInterval(trStatusPollTimer);
        trStatusPollTimer = 0;
      }
    };
    const applyTrStatusToDom = () => {
      if (!trProgressEls) return;
      const curPct = Math.max(8, Math.min(99, Number(trExtractStatus.percent || 15)));
      const curStep = Math.max(0, Math.min(2, Number(trExtractStatus.stepIndex || 0)));
      if (trProgressEls.titleEl) trProgressEls.titleEl.textContent = trExtractStatus.label || "正在提取视频口播稿…";
      if (trProgressEls.pctEl) trProgressEls.pctEl.textContent = `${curPct}%`;
      if (trProgressEls.barTrackEl) trProgressEls.barTrackEl.setAttribute("aria-valuenow", String(curPct));
      if (trProgressEls.fillEl) trProgressEls.fillEl.style.width = `${curPct}%`;
      if (trProgressEls.detailEl) trProgressEls.detailEl.textContent = trExtractStatus.detail || "";
      if (Array.isArray(trProgressEls.stepEls)) {
        trProgressEls.stepEls.forEach((stepEl, idx) => {
          stepEl.className = "vr-tr-step" + (idx < curStep ? " is-done" : (idx === curStep ? " is-active" : ""));
        });
      }
    };
    const pollTranscriptStatusOnce = async () => {
      if (modalClosed || !it?.id) return;
      try {
        const st = await api("GET", `/api/viral/${encodeURIComponent(it.id)}/transcript/status`, null, { noCache: true });
        if (modalClosed || !trExtracting || !st) return;
        if (st.active || st.stage === "saving" || st.stage === "completed") {
          trExtractStep = Math.max(0, Math.min(2, Number(st.stepIndex ?? trExtractStep)));
          trExtractStatus = {
            stepIndex: trExtractStep,
            percent: Number(st.percent || trExtractStatus.percent || 15),
            label: st.label || trExtractStatus.label || "正在提取视频口播稿…",
            detail: st.detail || trExtractStatus.detail || "",
            elapsedSec: Number(st.elapsedSec || 0),
          };
          applyTrStatusToDom();
        }
      } catch {
        // ignore transient status poll errors while extract request is in flight
      }
    };
    let trExtractErr = "";
    let trDownloadingVideo = false;
    let trPolishing = false;
    let trDownloadOpen = false;
    let trDownloading = false;
    let stageCleanups = [];
    const runStageCleanups = () => {
      for (const fn of stageCleanups) {
        try { fn(); } catch {}
      }
      stageCleanups = [];
    };

    const shell = el("div", { class: "vr-studio-shell" });

    const stepVaultItem = (delta) => {
      const nextIdx = curIndex + delta;
      if (nextIdx < 0 || nextIdx >= navItems.length) return;
      stopTrStatusPolling();
      stopTrPlaybackSync();
      curIndex = nextIdx;
      it = navItems[curIndex];
      hydrateVaultItem();
      showMetricsEdit = false;
      isCachingVideo = false;
      vaultYouTubeFetching = false;
      vaultTranslatedTitle = "";
      vaultTranslatedBody = "";
      vaultShowZh = false;
      trQuote = null;
      trQuoteLoading = false;
      trQuoteErr = "";
      trQuoteVideoKey = "";
      trExtracting = false;
      trExtractErr = "";
      trSubTab = it.transcript?.cleanScript ? "clean" : "raw";
      activeRightTab = (it.notes && !(it.analysis?.hookFormula || it.analysis?.whyItWorked)) ? "notes" : "analysis";
      renderDetail();
    };

    let attachVaultHook = () => {};
    function renderDetail() {
      stopTrPlaybackSync();
      runStageCleanups();
      clear(shell);
      const pInfo = platformInfo(it.platform);
      const galleryPaths = (it.imagePaths && it.imagePaths.length)
        ? it.imagePaths
        : (it.coverPath ? [it.coverPath] : []);

      const slides = [];
      const seenSlide = new Set();
      const remoteFallbacks = Array.isArray(it.remoteImageUrls)
        ? it.remoteImageUrls.filter((u) => u && !isLikelyNonImageViralMediaUrl(u))
        : [];
      for (let gi = 0; gi < galleryPaths.length; gi++) {
        const p = galleryPaths[gi];
        if (!p || isLikelyNonImageViralMediaUrl(p)) continue;
        const key = mediaAssetDedupKey(p);
        if (seenSlide.has(key)) continue;
        seenSlide.add(key);
        const isHttp = /^https?:\/\//i.test(String(p || ""));
        const pairedRemote = remoteFallbacks[gi] || "";
        slides.push({
          src: isHttp ? viralCoverImg(p) : localImg(p, 1080),
          thumbSrc: isHttp ? viralCoverImg(p) : localImg(p, 200),
          fullSrc: isHttp ? viralCoverImg(p) : localImg(p, 2400),
          localPath: (!isHttp && !String(p || "").startsWith("/")) ? p : "",
          remoteUrl: isHttp ? p : pairedRemote,
          remoteFallbackSrc: (!isHttp && /^https?:\/\//i.test(pairedRemote)) ? viralCoverImg(pairedRemote) : "",
        });
      }
      if (!slides.length && remoteFallbacks.length) {
        for (const ru of remoteFallbacks) {
          const key = mediaAssetDedupKey(ru);
          if (seenSlide.has(key)) continue;
          seenSlide.add(key);
          const proxied = viralCoverImg(ru);
          slides.push({ src: proxied, thumbSrc: proxied, fullSrc: proxied, localPath: "", remoteUrl: ru, remoteFallbackSrc: "" });
        }
      }
      if (!slides.length && it.coverUrl && !isLikelyNonImageViralMediaUrl(it.coverUrl)) {
        const u = viralCoverImg(it.coverUrl);
        slides.push({ src: u, thumbSrc: u, fullSrc: u, localPath: "", remoteUrl: it.coverUrl, remoteFallbackSrc: "" });
      }

      const rawVideo = it.videoPath || it.videoUrl || "";
      const videoSrc = rawVideo ? viralVideoSrc(rawVideo) : "";
      const hasMedia = slides.length > 0 || Boolean(videoSrc) || it.contentType === "video" || Boolean(resolveEmbedVideo(it.platform, it.sourceUrl));
      const isVaultSphDownloadable = it.platform === "wechat_channels"
        && /^https?:\/\/(?:weixin\.qq\.com\/sph\/|channels\.weixin\.qq\.com\/finder-preview\/pages\/sph\b)/i.test(String(it.sourceUrl || "").trim())
        && !rawVideo;
      const isVaultUnfetchableChannels = it.platform === "wechat_channels" && !rawVideo && !isVaultSphDownloadable;
      const isVaultYouTubeFetchable = it.platform === "youtube"
        && /^https?:\/\//i.test(String(it.sourceUrl || "").trim());
      const isVaultBilibiliFetchable = it.platform === "bilibili"
        && Boolean(vaultBiliBvid || /^https?:\/\//i.test(String(it.sourceUrl || "").trim()));
      const isVaultXVideoDownloadable = it.platform === "x_article"
        && !it.videoPath
        && Boolean(vaultXStatusId || /^https?:\/\//i.test(String(it.videoUrl || "").trim()))
        && (it.contentType === "video" || Boolean(it.videoUrl));
      const vaultYouTubeNeedsEnrich = isVaultYouTubeFetchable
        && (!Array.isArray(it.topComments) || it.topComments.length === 0);

      let vaultMediaStage = null;
      const runVaultYouTubeDeepFetch = async () => {
        if (vaultYouTubeFetching || !it.sourceUrl) return;
        vaultYouTubeFetching = true;
        try {
          toast("⚡ 正在派发至 Chrome 灵感捕手补抓视频、字幕与热评…");
          const res = await api("POST", "/api/viral/ingest-url", { url: it.sourceUrl });
          if (res?.mode === "saved" && res.item) {
            it = res.item;
            vaultYouTubeFetching = false;
            await loadVault();
            renderBody();
            renderDetail();
            toast("✓ 已补抓最新数据并更新到本地爆款库");
            return;
          }
          if (res?.mode === "async_deepfetch" && res.job?.id) {
            const targetJobId = res.job.id;
            const targetPostId = res.post?.id || "";
            activeModalDeepFetchHook = async (ev) => {
              const j = ev?.job;
              if (!j || (j.id !== targetJobId && (!targetPostId || j.postId !== targetPostId))) return;
              if (ev.action === "done") {
                activeModalDeepFetchHook = null;
                vaultYouTubeFetching = false;
                await loadVault();
                const fresh = (state.vaultItems || []).find((x) => x.id === it.id) || (state.vaultItems || []).find((x) => x.canonicalKey && x.canonicalKey === it.canonicalKey);
                if (fresh) it = fresh;
                renderBody();
                renderDetail();
                toast("✓ 灵感捕手已完成补抓（视频/字幕/热评已更新）");
              } else if (ev.action === "error" || ev.action === "canceled") {
                activeModalDeepFetchHook = null;
                vaultYouTubeFetching = false;
                renderDetail();
                if (ev.action === "error") toast(j.error || "补抓失败，请确认 Chrome 灵感捕手已刷新至最新版");
              }
            };
            renderDetail();
            return;
          }
          vaultYouTubeFetching = false;
        } catch (err) {
          vaultYouTubeFetching = false;
          toast(err?.message || "触发补抓失败，请确认 Chrome 灵感捕手扩展已开启");
          renderDetail();
        }
      };

      const runVaultYouTubeCacheMP4 = async () => {
        if (isCachingVideo || !it.sourceUrl) return;
        isCachingVideo = true;
        vaultMediaStage?.setParsingState?.({ active: true, stage: "parsing", step: 0, pct: 12, label: "正在解析 YouTube 视频流…" });
        try {
          const cached = await ensureYouTubeLocalVideo({
            sourceUrl: it.sourceUrl,
            itemId: it.id,
            onStage: (msg, pct) => {
              vaultMediaStage?.setParsingState?.({
                active: true,
                stage: pct >= 100 ? "done" : "parsing",
                step: pct >= 40 ? 2 : (pct >= 25 ? 1 : 0),
                pct: pct || 25,
                label: msg,
              });
            },
          });
          isCachingVideo = false;
          if (cached?.item) {
            it = cached.item;
          } else if (cached?.videoPath) {
            it.videoPath = cached.videoPath;
          }
          if (cached?.videoPath && vaultYtVid) {
            cachedYouTubeVideoPaths.set(vaultYtVid, cached.videoPath);
            for (const rp of state.radarPosts) {
              if (rp.platform === "youtube" && extractYouTubeVid(rp.sourceUrl) === vaultYtVid) {
                rp.videoUrl = cached.videoPath;
              }
            }
          }
          await loadVault();
          renderBody();
          renderDetail();
          toast("✓ YouTube 视频已缓存到本机，可离线播放或点「🎬 视频截帧做同款」");
        } catch (err) {
          isCachingVideo = false;
          vaultMediaStage?.setParsingState?.({ active: false });
          toast(err?.message || "缓存 YouTube 本地视频失败");
        }
      };

      const runVaultBilibiliCacheMP4 = async () => {
        if (isCachingVideo || !it.sourceUrl) return;
        isCachingVideo = true;
        const steps = ["解析 B 站直链", "下载 MP4", "落盘本机"];
        vaultMediaStage?.setParsingState?.({ active: true, stage: "parsing", step: 0, pct: 18, steps, label: "正在解析 B 站本地 MP4 视频流…" });
        try {
          const timer = window.setTimeout(() => {
            if (isCachingVideo) {
              vaultMediaStage?.setParsingState?.({ active: true, stage: "parsing", step: 1, pct: 55, steps, label: "正在下载 B 站 MP4 到本机，完成后支持离线播放与手动截帧…" });
            }
          }, 1200);
          const cached = await api("POST", "/api/viral/bilibili/cache-mp4", {
            sourceUrl: it.sourceUrl,
            itemId: it.id,
          });
          window.clearTimeout(timer);
          isCachingVideo = false;
          if (cached?.item) {
            it = cached.item;
          } else if (cached?.videoPath) {
            it.videoPath = cached.videoPath;
          }
          if (cached?.videoPath) {
            const bv = cached.bvid || vaultBiliBvid;
            if (bv) {
              cachedBilibiliVideoPaths.set(bv, cached.videoPath);
              for (const rp of state.radarPosts) {
                if (rp.platform === "bilibili" && extractBilibiliBvid(rp.sourceUrl || rp.canonicalKey) === bv) {
                  rp.videoUrl = cached.videoPath;
                }
              }
            }
          }
          await loadVault();
          renderBody();
          renderDetail();
          const mb = cached?.size > 0 ? `（${(cached.size / (1024 * 1024)).toFixed(1)} MB）` : "";
          toast(`✓ B 站视频已缓存到本机${mb}，可离线播放或点「🎬 视频截帧做同款」`);
        } catch (err) {
          isCachingVideo = false;
          vaultMediaStage?.setParsingState?.({ active: false });
          toast(err?.message || "缓存 B 站本地视频失败");
        }
      };

      const runVaultSphVideoParse = async () => {
        if (isCachingVideo) return;
        isCachingVideo = true;
        const steps = ["解析直链", "下载 MP4", "落盘本机"];
        vaultMediaStage?.setParsingState?.({ active: true, stage: "parsing", step: 0, pct: 18, steps, label: "正在解析视频号 MP4…" });
        const timer = window.setTimeout(() => {
          if (isCachingVideo) {
            vaultMediaStage?.setParsingState?.({ active: true, stage: "parsing", step: 1, pct: 56, steps, label: "正在下载视频号原视频到本机，完成后支持离线播放与手动截帧…" });
          }
        }, 1200);
        try {
          const cached = await api("POST", "/api/viral/wechat-channels/cache-mp4", {
            sourceUrl: it.sourceUrl,
            itemId: it.id,
          });
          window.clearTimeout(timer);
          isCachingVideo = false;
          if (cached?.item) {
            it = cached.item;
          } else if (cached?.videoPath) {
            it.videoPath = cached.videoPath;
          }
          await loadVault();
          renderBody();
          renderDetail();
          const mb = cached?.size > 0 ? `（${(cached.size / (1024 * 1024)).toFixed(1)} MB）` : "";
          toast(`✓ 视频号原视频已缓存到本机${mb}，可离线播放或点「🎬 视频截帧做同款」`);
        } catch (err) {
          window.clearTimeout(timer);
          isCachingVideo = false;
          vaultMediaStage?.setParsingState?.({ active: false });
          const useCloud = await confirmModal({
            title: "直连通道暂不可用",
            tone: "warn",
            message: `${err?.message || "直连通道当前繁忙或维护中"}。\n是否改用云端解析下载原视频？`,
            confirmText: "改用云端解析",
            cancelText: "稍后再试",
          });
          if (useCloud) {
            await triggerCloudPostDetailWithConfirm(it, {
              isVideoDownload: true,
              isVaultItem: true,
              openWallet: cloudCardCallbacks.openWallet,
              onStageChange: (st) => vaultMediaStage?.setParsingState?.(st),
              onUpdated: (_updated, res) => {
                if (res?.videoCaching) isCachingVideo = true;
                void loadVault();
                renderDetail();
              },
            });
          }
        }
      };

      const runVaultXCacheMP4 = async () => {
        if (isCachingVideo || (!it.sourceUrl && !it.videoUrl)) return;
        isCachingVideo = true;
        const steps = ["解析 X 视频直链", "下载 MP4", "落盘本机"];
        vaultMediaStage?.setParsingState?.({ active: true, stage: "parsing", step: 0, pct: 18, steps, label: "正在解析 X 高清 MP4 视频直链…" });
        const timer = window.setTimeout(() => {
          if (isCachingVideo) {
            vaultMediaStage?.setParsingState?.({ active: true, stage: "parsing", step: 1, pct: 56, steps, label: "正在下载 X 原视频 MP4 到本机，完成后支持离线播放与手动截帧…" });
          }
        }, 1200);
        try {
          const cached = await api("POST", "/api/viral/x/cache-mp4", {
            sourceUrl: it.sourceUrl || "",
            videoUrl: /^https?:\/\//i.test(String(it.videoUrl || "").trim()) ? it.videoUrl : "",
            itemId: it.id,
          });
          window.clearTimeout(timer);
          isCachingVideo = false;
          if (cached?.item) {
            it = cached.item;
          } else if (cached?.videoPath) {
            it.videoPath = cached.videoPath;
          }
          if (cached?.videoPath) {
            const xid = cached.statusId || vaultXStatusId;
            if (xid) {
              cachedXVideoPaths.set(xid, cached.videoPath);
              for (const rp of state.radarPosts) {
                if (rp.platform === "x_article" && extractXStatusId(rp.sourceUrl || rp.canonicalKey) === xid) {
                  rp.videoUrl = cached.videoPath;
                }
              }
            }
          }
          await loadVault();
          renderBody();
          renderDetail();
          const mb = cached?.size > 0 ? `（${(cached.size / (1024 * 1024)).toFixed(1)} MB）` : "";
          toast(`✓ X 原视频已下载到本机${mb}，可离线播放或点「🎬 视频截帧做同款」`);
        } catch (err) {
          window.clearTimeout(timer);
          isCachingVideo = false;
          vaultMediaStage?.setParsingState?.({ active: false });
          toast(err?.message || "下载 X 本地视频失败");
        }
      };

      const runVaultReingestVideo = async () => {
        if (isCachingVideo || !it.sourceUrl) return;
        isCachingVideo = true;
        vaultMediaStage?.setParsingState?.({ active: true, stage: "parsing", step: 0, pct: 22, label: "正在重新拉取本地视频…" });
        try {
          const res = await api("POST", "/api/viral/ingest-url", { url: it.sourceUrl });
          isCachingVideo = false;
          if (res?.mode === "saved" && res.item) {
            it = res.item;
            await loadVault(false);
            renderBody();
            renderDetail();
            toast("✓ 已重新拉取本地视频");
            return;
          }
          if (res?.mode === "async_deepfetch" && res.job?.id) {
            toast("⚡ 已派发至 Chrome 灵感捕手重新拉取视频…");
            vaultMediaStage?.setParsingState?.({ active: true, stage: "parsing", step: 1, pct: 55, label: "Chrome 灵感捕手正在重新拉取视频流…" });
            const targetJobId = res.job.id;
            activeModalDeepFetchHook = async (ev) => {
              if (ev?.job?.id !== targetJobId) return;
              if (ev.action === "done") {
                activeModalDeepFetchHook = null;
                await loadVault(false);
                const fresh = (state.vaultItems || []).find((x) => x.id === it.id);
                if (fresh) it = fresh;
                renderDetail();
                toast("✓ 本地视频已重新拉取完成");
              } else if (ev.action === "error" || ev.action === "canceled") {
                activeModalDeepFetchHook = null;
                vaultMediaStage?.setParsingState?.({ active: false });
                if (ev.action === "error") toast(ev?.job?.error || "重新拉取失败");
              }
            };
            return;
          }
          vaultMediaStage?.setParsingState?.({ active: false });
        } catch (err) {
          isCachingVideo = false;
          vaultMediaStage?.setParsingState?.({ active: false });
          toast(err?.message || "重新拉取视频失败，可尝试在浏览器打开原帖");
        }
      };

      const isLongFormVaultArticle = (it.platform === "wechat_article" || it.platform === "rss" || it.platform === "web") && it.contentType !== "gallery";
      const leftPane = (hasMedia && !isLongFormVaultArticle)
        ? (() => {
            vaultMediaStage = createMediaStage({
              slides,
              posterSrc: slides[0]?.src || (it.coverUrl ? viralCoverImg(it.coverUrl) : ""),
              videoSrc,
              videoPath: it.videoPath || "",
              videoUrl: it.videoUrl || "",
              title: it.title || "",
              sourceUrl: it.sourceUrl || "",
              platform: it.platform,
              contentType: it.contentType,
              durationSec: it.metrics?.durationSec || 0,
              isVault: true,
              hasLocalContent: true,
              videoUnavailableHint: isVaultUnfetchableChannels
                ? `该条记录缺少视频号分享链接（weixin.qq.com/sph/...）· 请在微信复制该视频的分享链接 → 点「爆款库 → 链接收录」即可自动下载原视频`
                : "",
              onRequestVideoFetch: isVaultSphDownloadable
                ? () => void runVaultSphVideoParse()
                : (isVaultXVideoDownloadable
                  ? () => void runVaultXCacheMP4()
                  : (isVaultYouTubeFetchable
                    ? () => void runVaultYouTubeCacheMP4()
                    : (isVaultBilibiliFetchable
                      ? () => void runVaultBilibiliCacheMP4()
                      : (it.sourceUrl ? () => void runVaultReingestVideo() : null)))),
              onRegisterCleanup: (fn) => stageCleanups.push(fn),
            });
            const activeVaultYt = (!rawVideo && vaultYtVid) ? activeYouTubeCaches.get(vaultYtVid) : null;
            if (activeVaultYt) {
              const syncVaultYtOverlay = (msg, pct) => vaultMediaStage?.setParsingState?.({
                active: true,
                stage: pct >= 100 ? "done" : "parsing",
                step: pct >= 40 ? 2 : (pct >= 25 ? 1 : 0),
                pct: pct || 45,
                label: msg,
              });
              syncVaultYtOverlay(activeVaultYt.msg, activeVaultYt.pct);
              activeVaultYt.listeners.add(syncVaultYtOverlay);
              stageCleanups.push(() => activeVaultYt.listeners.delete(syncVaultYtOverlay));
            }
            return el("div", { class: "vr-studio-media" }, vaultMediaStage);
          })()
        : null;

      // ---------- Right Editorial & Breakdown Workspace ----------
      const toggleVaultStarAction = async () => {
        const next = !it.favorite;
        try {
          const res = await api("PATCH", `/api/viral/${encodeURIComponent(it.id)}`, { favorite: next });
          it = res.item;
          if (curIndex >= 0 && curIndex < navItems.length) navItems[curIndex] = it;
          if (next) inkFeedback("已标星", { icon: "star", tone: "seal" });
          else pulseAnchor(null, "muted");
          await loadVault(false);
          renderBody();
          renderDetail();
        } catch (err) { toast(err.message); }
      };
      triggerVaultStar = toggleVaultStarAction;
      const starBtn = el("button", {
        type: "button",
        class: "vr-studio-icon-btn" + (it.favorite ? " is-fav" : ""),
        title: it.favorite ? "取消标星 (F)" : "标星收藏 (F)",
        onClick: () => void toggleVaultStarAction(),
      }, it.favorite ? "★" : "☆");

      const cacheBadgeHost = el("span", { class: "vr-cache-badge-slot" });
      const paintCacheBadge = (justCached = false) => {
        clear(cacheBadgeHost);
        if (it.videoPath) {
          cacheBadgeHost.append(
            el("span", {
              class: "vr-saved-pill" + (justCached ? " is-pop" : ""),
              title: "高清原视频已保存到本机爆款目录，支持离线播放与手动截帧复刻",
            }, "💾 本机已缓存")
          );
        } else if (isCachingVideo) {
          cacheBadgeHost.append(
            el("span", {
              class: "vr-caching-pill",
              title: "正在后台将无水印 MP4 保存到本机目录，完成后永久离线可看",
            }, el("span", { class: "vr-caching-dot" }), "本机落盘中…")
          );
        }
      };
      paintCacheBadge(false);
      attachVaultHook = () => {
        activeVaultVideoCachedHook = (ev) => {
          if (!cacheBadgeHost.isConnected) {
            activeVaultVideoCachedHook = null;
            return;
          }
          if (ev?.videoPath && (ev?.id === it.id || (vaultYtVid && ev?.ytVid === vaultYtVid) || (vaultBiliBvid && ev?.bvid === vaultBiliBvid))) {
            it.videoPath = ev.videoPath;
            isCachingVideo = false;
            paintCacheBadge(true);
            renderDetail();
          }
        };
      };
      attachVaultHook();

      const topBar = el("div", { class: "vr-studio-head" },
        el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap", minWidth: 0 } },
          el("span", { class: `vr-plat-badge is-${pInfo.tone}`, style: { position: "static" } }, pInfo.short),
          cacheBadgeHost,
          it.authorName ? el("strong", { style: { fontSize: "13px", color: "var(--ink)" } }, `@${it.authorName}`) : null,
          (() => {
            const pub = String(it.publishedAt || "").trim();
            const cap = String(it.capturedAt || "").trim();
            if (pub && pub !== cap) {
              return el("span", { class: "muted", style: { fontSize: "11.5px" } }, `发布于 ${fmtDateShort(pub)}`);
            }
            const s = fmtDateShort(cap);
            return s ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, `收录于 ${s}`) : null;
          })()
        ),
        el("div", { class: "row", style: { gap: "4px", alignItems: "center", flexShrink: 0 } },
          starBtn,
          it.sourceUrl
            ? el("button", {
                type: "button",
                class: "btn btn-sm",
                title: it.sourceUrl,
                onClick: async () => toast(await copyText(it.sourceUrl) ? "✓ 已复制链接" : "复制失败"),
              }, "复制链接")
            : null,
          (() => {
            const ext = resolveExternalPostLink(it);
            return ext
              ? el("button", { type: "button", class: "btn btn-sm", title: ext.title, onClick: () => openURL(ext.url) }, ext.isSearchFallback ? ext.label : "原帖 ↗")
              : null;
          })(),
          el("button", {
            type: "button",
            class: "vr-studio-icon-btn is-danger",
            title: "从爆款库删除",
            onClick: () => void deleteVaultItem(it, { fromModal: true }),
          }, "🗑")
        )
      );

      const vaultNavBar = buildDetailNavBar({
        index: curIndex,
        total: navItems.length,
        sourceLabel: "我的爆款库",
        hintText: navItems.length > 1 ? "J/K 切条 · F 标星 · Esc 关闭" : "F 标星 · Esc 关闭",
        onPrev: navItems.length > 1 ? () => stepVaultItem(-1) : null,
        onNext: navItems.length > 1 ? () => stepVaultItem(1) : null,
        onClose: () => closeModal(),
      });

      const vaultDispTitle = (vaultShowZh && vaultTranslatedTitle) ? vaultTranslatedTitle : (it.title || "未命名爆款");
      const rawDescText = (it.rawText || it.summary || "").trim();
      const cleanedDescText = (!isLongFormVaultArticle && slides.length > 0)
        ? stripGalleryMarkdownMediaFromBody(rawDescText)
        : rawDescText;
      const descText = (vaultShowZh && vaultTranslatedBody) ? vaultTranslatedBody : cleanedDescText;
      const subtitleText = extractSubtitleText(cleanedDescText);
      const vaultTransBar = renderTranslateBar({
        textToCheck: `${it.title || ""} ${cleanedDescText}`,
        title: it.title || "",
        body: cleanedDescText,
        models,
        translateModelRef: state.translateModelRef,
        onModelChange: (ref) => { state.translateModelRef = ref; saveTransModel(ref); },
        showZh: vaultShowZh,
        translatedTitle: vaultTranslatedTitle,
        translatedBody: vaultTranslatedBody,
        onTranslated: ({ titleZh, bodyZh }) => {
          vaultTranslatedTitle = titleZh;
          vaultTranslatedBody = bodyZh;
          vaultShowZh = true;
          renderDetail();
        },
        onToggleZh: (nextZh) => {
          vaultShowZh = Boolean(nextZh);
          renderDetail();
        },
      });

      const vaultArticleCover = isLongFormVaultArticle && (it.coverPath || it.coverUrl)
        ? el("div", { class: "vr-ed-cover" },
            el("img", {
              src: it.coverPath ? localImg(it.coverPath, 1080) : viralCoverImg(it.coverUrl),
              alt: vaultDispTitle,
              "data-local-fallback": "1",
              onError: (ev) => { ev.currentTarget.parentElement?.remove(); },
            })
          )
        : null;

      const bodySection = isLongFormVaultArticle
        ? el("div", { class: "vr-ed-vault-reader" },
            vaultArticleCover,
            renderMagazineArticleBody({
              title: vaultDispTitle,
              bodyText: descText,
              summaryText: it.summary || "",
              coverUrl: it.coverUrl || "",
              mediaUrls: Array.isArray(it.imagePaths) ? it.imagePaths.map((p) => localImg(p, 1080)) : [],
              videoUrl: it.videoPath || it.videoUrl || "",
              sourceUrl: it.sourceUrl || "",
              copyTextValue: descText,
              subtitleText,
            })
          )
        : (descText
            ? el("div", { class: "vr-studio-body-box" },
                el("div", { class: "vr-studio-body-head" },
                  el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
                    el("span", { class: "muted", style: { fontSize: "11.5px", fontWeight: "600" } }, `正文内容 · ${descText.length} 字`),
                    subtitleText ? el("span", { class: "vr-saved-pill" }, "📝 含视频字幕") : null
                  ),
                  el("div", { class: "row", style: { gap: "8px", alignItems: "center" } },
                    subtitleText
                      ? el("button", {
                          type: "button",
                          class: "btn-link",
                          style: { fontSize: "11.5px" },
                          onClick: async () => toast(await copyText(subtitleText) ? "✓ 已复制视频字幕" : "复制失败"),
                        }, "复制字幕")
                      : null,
                    el("button", {
                      type: "button",
                      class: "btn-link",
                      style: { fontSize: "11.5px" },
                      onClick: async () => toast(await copyText(descText) ? "✓ 已复制全文" : "复制失败"),
                    }, "📋 复制全文")
                  )
                ),
                el("div", { class: "vr-studio-body-text" }, descText)
              )
            : null);

      const tagsRow = Array.isArray(it.tags) && it.tags.length > 0
        ? el("div", { class: "row", style: { gap: "5px", flexWrap: "wrap" } },
            ...it.tags.map((t) => el("span", { class: "vr-metric-chip" }, `#${t}`))
          )
        : null;

      // Clean metrics display + collapsible editor (no input clutter by default).
      const m = it.metrics || {};
      const metricChips = renderMetricChips(m);
      const metricsStrip = el("div", { class: "vr-studio-metrics-bar" },
        el("div", { class: "vr-metrics-row", style: { flex: "1" } },
          ...(metricChips.length ? metricChips : [el("span", { class: "muted", style: { fontSize: "12px" } }, "暂无互动数据")])
        ),
        el("button", {
          type: "button",
          class: "btn-link",
          style: { fontSize: "12px", flexShrink: 0 },
          onClick: () => { showMetricsEdit = !showMetricsEdit; renderDetail(); },
        }, showMetricsEdit ? "收起" : "✎ 编辑数据")
      );

      let metricsEditor = null;
      if (showMetricsEdit) {
        const mkNum = (label, key) => {
          const inp = el("input", { class: "input vr-num-in", type: "number", min: "0", value: String(m[key] || 0) });
          return { el: el("label", { class: "vr-num-field" }, el("span", { class: "muted" }, label), inp), inp, key };
        };
        const numFields = [
          mkNum("浏览/阅读", "views"),
          mkNum("点赞", "likes"),
          mkNum("收藏/在看", "collects"),
          mkNum("评论", "comments"),
          mkNum("转发", "shares"),
        ];
        metricsEditor = el("div", { class: "vr-metrics-editor" },
          ...numFields.map((f) => f.el),
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            onClick: async () => {
              const nextMetrics = { ...m };
              for (const f of numFields) nextMetrics[f.key] = Math.max(0, Number(f.inp.value || 0));
              try {
                const res = await api("PATCH", `/api/viral/${encodeURIComponent(it.id)}`, { metrics: nextMetrics });
                it = res.item;
                showMetricsEdit = false;
                inkFeedback("已保存数据", { tone: "seal" });
                await loadVault();
                renderBody();
                renderDetail();
              } catch (err) { toast(err.message); }
            },
          }, "保存")
        );
      }

      // Workspace Tabs: AI Breakdown | Video Transcript | Personal Notes
      const hasAnalysis = Boolean(it.analysis && (it.analysis.hookFormula || it.analysis.whyItWorked));
      const hasNotes = Boolean((it.notes || "").trim());
      const showTranscriptTab = isVideoContentItem(it) || Boolean(it.transcript?.rawText);
      const hasTranscript = Boolean((it.transcript?.rawText || "").trim() || subtitleText);
      const fmtTsShort = (ms) => {
        const s = Math.max(0, Math.floor(Number(ms || 0) / 1000));
        const mm = String(Math.floor(s / 60)).padStart(2, "0");
        const ss = String(s % 60).padStart(2, "0");
        return `${mm}:${ss}`;
      };
      const fmtMicrosYuan = (micros) => {
        const v = Number(micros || 0) / 1_000_000;
        if (v <= 0) return "¥0.00";
        const s = v.toFixed(4).replace(/0+$/, "");
        const [i, f = ""] = s.split(".");
        return `¥${i}.${f.padEnd(2, "0")}`;
      };

      const loadTranscriptQuote = async (force = false) => {
        const vKey = `${it.id}|${it.videoPath || ""}|${it.transcript?.updatedAt || ""}`;
        if (!force && (trQuoteLoading || (trQuote && trQuoteVideoKey === vKey))) return;
        trQuoteLoading = true;
        trQuoteErr = "";
        trExtractErr = "";
        trQuoteVideoKey = vKey;
        renderDetail();
        try {
          const q = await api("POST", `/api/viral/${encodeURIComponent(it.id)}/transcript/quote`, { forceAsr: Boolean(force) });
          trQuote = q;
          if (q?.item) it = q.item;
        } catch (err) {
          trQuote = null;
          trQuoteErr = err?.message || "预估口播稿费用失败";
        } finally {
          trQuoteLoading = false;
          renderDetail();
        }
      };

      const runTranscriptExtract = async ({ forceAsr = false, skipConfirm = false } = {}) => {
        if (trExtracting || trDownloadingVideo) return;
        trExtractErr = "";
        let q = trQuote;
        if (!q || forceAsr) {
          trQuoteLoading = true;
          trQuoteErr = "";
          renderDetail();
          try {
            q = await api("POST", `/api/viral/${encodeURIComponent(it.id)}/transcript/quote`, { forceAsr });
            trQuote = q;
            if (q?.item) it = q.item;
          } catch (err) {
            const msg = err?.message || "无法获取语音转写报价";
            trQuoteErr = msg;
            trExtractErr = msg;
            trQuoteLoading = false;
            renderDetail();
            toast(msg);
            return;
          }
          trQuoteLoading = false;
          renderDetail();
        }
        if (q?.needsVideo) {
          const canAutoDlNow = Boolean(
            (it.platform === "wechat_channels" && /^https?:\/\/(?:weixin\.qq\.com\/sph\/|channels\.weixin\.qq\.com\/finder-preview\/pages\/sph\b)/i.test(String(it.sourceUrl || "").trim()))
            || (it.platform === "bilibili" && Boolean(vaultBiliBvid || /^https?:\/\//i.test(String(it.sourceUrl || "").trim())))
            || (it.platform === "youtube" && /^https?:\/\//i.test(String(it.sourceUrl || "").trim()))
          );
          if (canAutoDlNow && !it.videoPath) {
            await runDownloadThenExtract();
            return;
          }
          const dlHint = q.downloadError
            ? `自动下载视频失败（${q.downloadError}），请先手动将视频下载到本地后再提取口播稿`
            : "当前尚未缓存本地 MP4 视频，请先将视频下载到本地后再提取口播稿";
          trExtractErr = dlHint;
          renderDetail();
          toast(dlHint);
          return;
        }
        let enableAutoPay = false;
        const estMicros = Number(q?.estimatedMicros || 0);
        const estCents = Math.ceil(estMicros / 10000);
        const isPaidSiteAsr = q?.mode === "site" && !q?.free && !q?.freeReplay && estMicros > 0;
        if (isPaidSiteAsr && q?.sufficientBalance === false) {
          openInsufficientCashModal({
            openWallet: cloudCardCallbacks.openWallet,
            balanceCents: q?.availableCashMicros != null ? Math.round(Number(q.availableCashMicros) / 10000) : null,
            requiredCents: estCents,
          });
          return;
        }
        // Tiered friction (#915): single ASR < ¥0.10 within daily budget executes directly on click.
        // Only confirm when >= ¥0.20 or exceeding daily budget.
        const overBudget = isPaidSiteAsr && !isWithinDailyCloudBudget(estCents);
        const needConfirm = !skipConfirm && isPaidSiteAsr && (estMicros >= 200000 || overBudget);
        if (isPaidSiteAsr && !needConfirm) {
          enableAutoPay = true;
        }
        if (needConfirm) {
          const durText = fmtTsShort((q.durationSec || 0) * 1000);
          const ok = await confirmModal({
            title: overBudget ? "已达今日云端预算上限" : "确认提取较长口播稿",
            message: overBudget
              ? `视频时长约 ${durText}，本次语音转写预计 ${fmtMicrosYuan(estMicros)}，将超出今日预算上限，是否继续？`
              : `视频时长约 ${durText}，本次语音转写预计 ${fmtMicrosYuan(estMicros)}，识别失败自动退回。`,
            tone: "billing",
            confirmText: `确认提取 (${fmtMicrosYuan(estMicros)})`,
          });
          if (!ok) return;
          enableAutoPay = true;
        }

        trExtracting = true;
        trExtractStep = 0;
        trExtractStatus = {
          stepIndex: 0,
          percent: 15,
          label: "正在提取视频声音…",
          detail: "正在从本地视频抽取并压缩音频轨，请稍候…",
          elapsedSec: 0,
        };
        renderDetail();
        stopTrStatusPolling();
        trStatusPollTimer = window.setInterval(() => {
          if (!trExtracting || modalClosed) {
            stopTrStatusPolling();
            return;
          }
          void pollTranscriptStatusOnce();
        }, 800);
        try {
          const res = await api("POST", `/api/viral/${encodeURIComponent(it.id)}/transcript/extract`, {
            forceAsr,
            enableAutoPay,
          });
          stopTrStatusPolling();
          trExtracting = false;
          trProgressEls = null;
          if (res?.item) it = res.item;
          trQuote = null;
          trSubTab = "raw";
          const bill = res?.billing;
          const chargedMicros = Number(bill?.chargedMicros || 0);
          if (chargedMicros > 0) {
            void refreshViralCloudStatus({ force: true });
          }
          const costHint = chargedMicros >= 100000
            ? `（${fmtMicrosYuan(chargedMicros)}）`
            : "";
          const gotRaw = String(it?.transcript?.rawText || "").trim();
          if (gotRaw) {
            toast(`✓ 口播稿提取完成（共 ${gotRaw.length} 字）${costHint}`);
          } else {
            toast(`✓ 语音识别已完成，但未检测到清晰人声对白（可能为纯背景音乐或无声视频）`);
          }
          await loadVault();
          renderBody();
          renderDetail();
        } catch (err) {
          stopTrStatusPolling();
          trExtracting = false;
          trProgressEls = null;
          if (isInsufficientCashError(err)) {
            openInsufficientCashModal({ openWallet: cloudCardCallbacks.openWallet, err });
          } else {
            const msg = err?.message || "口播稿提取失败";
            trExtractErr = msg;
            toast(msg);
          }
          renderDetail();
        }
      };

      const runDownloadThenExtract = async () => {
        if (trDownloadingVideo || trExtracting) return;
        trDownloadingVideo = true;
        trExtractErr = "";
        renderDetail();
        try {
          if (isVaultSphDownloadable) {
            await runVaultSphVideoParse();
          } else if (isVaultXVideoDownloadable) {
            await runVaultXCacheMP4();
          } else if (isVaultBilibiliFetchable) {
            await runVaultBilibiliCacheMP4();
          } else if (isVaultYouTubeFetchable) {
            await runVaultYouTubeCacheMP4();
          }
        } finally {
          trDownloadingVideo = false;
        }
        if (it.videoPath) {
          trQuote = null;
          await loadTranscriptQuote(true);
          if (trQuote && !trQuote.needsVideo) {
            await runTranscriptExtract({ forceAsr: false });
          }
        } else {
          if (!trExtractErr) {
            trExtractErr = "视频尚未成功缓存到本地，请先确认左侧视频下载完成后再试";
          }
          renderDetail();
        }
      };

      const wsTabs = el("div", { class: "vr-studio-tabs" },
        el("button", {
          type: "button",
          class: "vr-studio-tab" + (activeRightTab === "analysis" ? " is-active" : ""),
          onClick: () => { activeRightTab = "analysis"; renderDetail(); },
        }, "✨ AI 爆款拆解", hasAnalysis ? el("span", { class: "vr-studio-tab-dot" }) : null),
        showTranscriptTab
          ? el("button", {
              type: "button",
              class: "vr-studio-tab" + (activeRightTab === "transcript" ? " is-active" : ""),
              onClick: () => {
                activeRightTab = "transcript";
                renderDetail();
                if (!hasTranscript && hasDownloadedVideoForRemix(it)) void loadTranscriptQuote(false);
              },
            }, "🎙 口播稿", hasTranscript ? el("span", { class: "vr-studio-tab-dot" }) : null)
          : null,
        el("button", {
          type: "button",
          class: "vr-studio-tab" + (activeRightTab === "notes" ? " is-active" : ""),
          onClick: () => { activeRightTab = "notes"; renderDetail(); },
        }, "📝 个人笔记", hasNotes ? el("span", { class: "vr-studio-tab-dot" }) : null)
      );

      let wsPanel = null;
      if (activeRightTab === "analysis") {
        const ANALYZE_SKILL_KEY = "handraw:viral:analyzeSkillIds";
        const readViralSkills = (k) => {
          try {
            const arr = JSON.parse(localStorage.getItem(k) || "[]");
            return Array.isArray(arr) ? arr.filter((v) => typeof v === "string" && v.trim()) : [];
          } catch { return []; }
        };
        const saveViralSkills = (k, ids) => {
          try { localStorage.setItem(k, JSON.stringify(Array.isArray(ids) ? ids.filter(Boolean) : [])); } catch {}
        };
        let analyzeSkillIds = readViralSkills(ANALYZE_SKILL_KEY);
        const analyzeSkillBtn = el("button", {
          type: "button",
          class: "btn btn-sm" + (analyzeSkillIds.length ? " pill-accent" : ""),
          title: "挂载爆款拆解 Skill（可选）",
          onClick: () => openSharedSkillPickerModal({
            selectedIds: analyzeSkillIds,
            title: "挂载爆款拆解 Skill（可选）",
            onChange: (ids) => {
              analyzeSkillIds = Array.isArray(ids) ? ids.filter(Boolean) : [];
              saveViralSkills(ANALYZE_SKILL_KEY, analyzeSkillIds);
              analyzeSkillBtn.textContent = analyzeSkillIds.length ? `🧩 Skill (${analyzeSkillIds.length})` : "🧩 Skill";
              analyzeSkillBtn.classList.toggle("pill-accent", analyzeSkillIds.length > 0);
            },
          }),
        }, analyzeSkillIds.length ? `🧩 Skill (${analyzeSkillIds.length})` : "🧩 Skill");
        const picker = createTextModelPicker(models, models?.defaultTextModel || "site:auto", "text", () => {}, {
          ariaLabel: "拆解模型",
          className: "hm-trigger-sm",
        });
        const analyzeBtn = el("button", {
          type: "button",
          class: "btn btn-primary btn-sm",
          onClick: async () => {
            analyzeBtn.disabled = true;
            analyzeBtn.textContent = "拆解中…";
            try {
              const res = await api("POST", `/api/viral/${encodeURIComponent(it.id)}/analyze`, {
                modelRef: picker.value,
                ...(analyzeSkillIds.length ? { skillIds: analyzeSkillIds } : {}),
              });
              it = res.item;
              toast("✓ 爆款结构拆解完成");
              await loadVault();
              renderBody();
              renderDetail();
            } catch (err) {
              toast(err?.message || "拆解失败");
              analyzeBtn.disabled = false;
              analyzeBtn.textContent = hasAnalysis ? "↻ 重新拆解" : "✨ 开始拆解";
            }
          },
        }, hasAnalysis ? "↻ 重新拆解" : "✨ 开始拆解");

        wsPanel = el("div", { class: "vr-studio-panel col", style: { gap: "10px" } },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
            el("span", { class: "muted", style: { fontSize: "12px" } }, "提取钩子、结构骨架与可复用标题"),
            el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } }, analyzeSkillBtn, picker.el, analyzeBtn)
          )
        );

        if (hasAnalysis) {
          const a = it.analysis;
          if (a.hookFormula) wsPanel.append(el("div", { class: "vr-ana-row" }, el("strong", null, "钩子公式："), el("span", null, a.hookFormula)));
          if (a.whyItWorked) wsPanel.append(el("div", { class: "vr-ana-row" }, el("strong", null, "爆款归因："), el("span", null, a.whyItWorked)));
          if (a.structure?.length) {
            wsPanel.append(
              el("div", { class: "vr-ana-row col", style: { gap: "3px" } },
                el("strong", null, "内容骨架："),
                el("ol", { style: { margin: "2px 0 0 18px", padding: 0, lineHeight: "1.65" } }, ...a.structure.map((s) => el("li", null, s)))
              )
            );
          }
          if (a.titleTemplates?.length) {
            wsPanel.append(
              el("div", { class: "vr-ana-row col", style: { gap: "4px" } },
                el("strong", null, "可复用标题（点击复制）："),
                el("div", { class: "col", style: { gap: "4px" } },
                  ...a.titleTemplates.map((tpl) =>
                    el("button", {
                      type: "button",
                      class: "vr-tpl-btn",
                      onClick: async () => toast(await copyText(tpl) ? "✓ 标题模板已复制" : "复制失败"),
                    }, tpl)
                  )
                )
              )
            );
          }
          if (a.visualStyleNotes) wsPanel.append(el("div", { class: "vr-ana-row" }, el("strong", null, "视觉特点："), el("span", null, a.visualStyleNotes)));
          const ci = a.commentInsights;
          if (ci && typeof ci === "object") {
            const quads = [
              { title: "❓ 高频提问", items: Array.isArray(ci.questions) ? ci.questions : [] },
              { title: "💢 吐槽抱怨", items: Array.isArray(ci.complaints) ? ci.complaints : [] },
              { title: "🛒 求推荐·求模板", items: Array.isArray(ci.toolRequests) ? ci.toolRequests : [] },
              { title: "🔥 催更·想要更多", items: Array.isArray(ci.moreRequests) ? ci.moreRequests : [] },
            ].filter((q) => q.items.length > 0);
            if (quads.length > 0) {
              wsPanel.append(
                el("div", { class: "vr-ci-box" },
                  el("div", { class: "vr-ci-head" }, "💬 热评需求四象限"),
                  el("div", { class: "vr-ci-grid" },
                    ...quads.map((q) =>
                      el("div", { class: "vr-ci-cell" },
                        el("strong", { class: "vr-ci-cell-title" }, q.title),
                        el("ul", { class: "vr-ci-list" }, ...q.items.map((txt) => el("li", null, String(txt))))
                      )
                    )
                  )
                )
              );
            }
            const angles = Array.isArray(ci.angles) ? ci.angles.filter(Boolean) : [];
            if (angles.length > 0) {
              wsPanel.append(
                el("div", { class: "vr-ci-angles-box" },
                  el("div", { class: "vr-ci-head" }, "💡 评论区衍生二创切角（点击送入选题决策）"),
                  el("div", { class: "vr-ci-chips" },
                    ...angles.map((ang) =>
                      el("button", {
                        type: "button",
                        class: "vr-ci-angle-chip",
                        onClick: () => {
                          closeModal();
                          state.pendingEditorSeedPrompt = `基于「${it.title || "这条爆款"}」评论区反馈切角：${ang}`;
                          state.tab = "editor";
                          updateHeader();
                          renderBody();
                        },
                      }, String(ang))
                    )
                  )
                )
              );
            }
          }
        } else {
          wsPanel.append(el("p", { class: "muted", style: { margin: "4px 0 0", fontSize: "12.5px", lineHeight: "1.6" } }, "点击「✨ 开始拆解」，一键提炼这条爆款的开头钩子、骨架和 3 个可直接仿写的标题模板。"));
        }
      } else if (activeRightTab === "transcript") {
        const tr = it.transcript;
        const effectiveRaw = (tr?.rawText || subtitleText || "").trim();
        const effectiveClean = (tr?.cleanScript || "").trim();
        const bestScript = effectiveClean || effectiveRaw;
        const hasReadyVideo = hasDownloadedVideoForRemix(it);

        if (trExtracting) {
          const steps = ["1. 提取视频声音", "2. 智能语音转文字", "3. 保存到爆款库"];
          const curStep = Math.max(0, Math.min(steps.length - 1, Number(trExtractStatus.stepIndex ?? trExtractStep)));
          const curPct = Math.max(8, Math.min(99, Number(trExtractStatus.percent || 15)));
          const titleEl = el("strong", { style: { fontSize: "13px" } }, trExtractStatus.label || "正在提取视频口播稿…");
          const pctEl = el("span", { class: "vr-tr-pct-num" }, `${curPct}%`);
          const fillEl = el("div", { class: "vr-tr-bar-fill", style: { width: `${curPct}%` } });
          const barTrackEl = el("div", {
            class: "vr-tr-bar-track",
            role: "progressbar",
            "aria-valuemin": "0",
            "aria-valuemax": "100",
            "aria-valuenow": String(curPct),
          }, fillEl);
          const stepEls = steps.map((lbl, idx) => el("span", {
            class: "vr-tr-step" + (idx < curStep ? " is-done" : (idx === curStep ? " is-active" : "")),
          }, lbl));
          const detailEl = el("p", { class: "muted", style: { margin: 0, fontSize: "12px", lineHeight: "1.55" } },
            trExtractStatus.detail || "已提取视频声音并开始识别，完成后云端临时音频会立即销毁，口播稿将永久保存在本机爆款库。"
          );
          trProgressEls = { titleEl, pctEl, barTrackEl, fillEl, stepEls, detailEl };
          wsPanel = el("div", { class: "vr-studio-panel vr-tr-progress-card col", style: { gap: "10px" } },
            el("div", { class: "row", style: { alignItems: "center", justifyContent: "space-between", gap: "8px" } },
              el("div", { class: "row", style: { alignItems: "center", gap: "8px" } },
                el("span", { class: "vr-caching-dot" }),
                titleEl
              ),
              pctEl
            ),
            barTrackEl,
            el("div", { class: "vr-tr-steps" }, ...stepEls),
            detailEl
          );
        } else if (!effectiveRaw && tr?.updatedAt) {
          trProgressEls = null;
          const durStr = fmtTsShort((tr.durationSec || it.metrics?.durationSec || 0) * 1000);
          wsPanel = el("div", { class: "vr-studio-panel vr-tr-nospeech-card col", style: { gap: "10px" } },
            el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", flexWrap: "wrap", gap: "6px" } },
              el("strong", { style: { fontSize: "13.5px" } }, `✓ 语音识别已完成${durStr !== "00:00" ? `（时长 ${durStr}）` : ""}`),
              el("span", { class: "vr-tr-nospeech-badge" }, "未检测到人声口播")
            ),
            el("p", { class: "muted", style: { margin: 0, fontSize: "12.5px", lineHeight: "1.65" } },
              "已完成完整音频扫描，但未检测到清晰人声对白（常见于纯背景音乐卡点、纯画面演示或无声视频）。无需重复点击提取，你可以直接按以下方式继续创作："
            ),
            el("div", { class: "vr-tr-handoff row" },
              hasReadyVideo
                ? el("button", {
                    type: "button",
                    class: "btn btn-sm btn-primary",
                    title: "直接进入复刻工作台手动截取视频精彩画面做同款",
                    onClick: async () => {
                      try {
                        const res = await api("POST", `/api/viral/${encodeURIComponent(it.id)}/open-remix`, {});
                        closeModal();
                        ctx.go("remix", { fromViral: it.id, note: res?.note || undefined });
                      } catch (err) { toast(err?.message || "载入复刻工作台失败"); }
                    },
                  }, "🎬 视频截帧做同款")
                : null,
              el("button", {
                type: "button",
                class: "btn btn-sm",
                onClick: () => { activeRightTab = "analysis"; renderDetail(); },
              }, "✨ 用标题/文案做 AI 拆解"),
              el("button", {
                type: "button",
                class: "btn btn-sm",
                onClick: () => { activeRightTab = "notes"; renderDetail(); },
              }, "📝 切到个人笔记手记")
            ),
            hasReadyVideo
              ? el("div", { class: "row", style: { gap: "12px", alignItems: "center", flexWrap: "wrap" } },
                  el("button", {
                    type: "button",
                    class: "btn-link",
                    style: { fontSize: "12px" },
                    title: "重新调用语音识别",
                    onClick: () => void runTranscriptExtract({ forceAsr: true }),
                  }, "↻ 重新识别声音")
                )
              : null
          );
        } else if (!effectiveRaw) {
          const canAutoDl = Boolean(isVaultSphDownloadable || isVaultXVideoDownloadable || isVaultBilibiliFetchable || isVaultYouTubeFetchable);
          const needsVideoCache = Boolean(trQuote?.needsVideo);
          let infoEl = null;
          if (trDownloadingVideo) {
            infoEl = el("div", { class: "row", style: { alignItems: "center", gap: "8px" } },
              el("span", { class: "vr-caching-dot" }),
              el("strong", { style: { fontSize: "12.5px" } }, "正在将原视频下载到本地，完成后将自动提取口播稿…")
            );
          } else if (!hasReadyVideo || needsVideoCache) {
            infoEl = el("p", { class: "muted", style: { margin: 0, fontSize: "12.5px", lineHeight: "1.6" } },
              trQuote?.downloadError
                ? `自动缓存远端视频失败（${trQuote.downloadError}）。${canAutoDl ? "点击下方按钮重试下载，或先在爆款库重新收录该视频链接。" : "请先将视频缓存到本地后再提取口播稿。"}`
                : (canAutoDl
                    ? "电脑里还没有保存原视频。点击下方按钮，将先下载视频并自动提取带时间戳的口播稿。"
                    : "请先缓存本地视频（或在爆款库粘贴视频分享链收录），即可一键提取带时间戳口播稿。")
            );
          } else if (trQuoteErr) {
            infoEl = el("p", { style: { margin: 0, fontSize: "12.5px", color: "#a32d1c" } }, trQuoteErr);
          } else {
            const durSec = Number(trQuote?.durationSec || it.metrics?.durationSec || 0);
            const durStr = durSec > 0 ? fmtTsShort(durSec * 1000) : "";
            const estMicros = Number(trQuote?.estimatedMicros || 0);
            const subtlePrice = (trQuote && trQuote.mode === "site" && !trQuote.free && !trQuote.freeReplay && estMicros > 0)
              ? ` · 预计 ${fmtMicrosYuan(estMicros)}`
              : "";
            infoEl = el("p", { class: "muted", style: { margin: 0, fontSize: "12.5px", lineHeight: "1.6" } },
              durStr
                ? `视频时长 ${durStr}${subtlePrice}，点击下方按钮一键提取带时间戳的口播稿。`
                : "点击下方按钮一键提取带时间戳的口播稿，便于拆解节奏与改写文案。"
            );
            if (!trQuote && !trQuoteLoading && hasReadyVideo) {
              void loadTranscriptQuote(false);
            }
          }

          const showDownloadBtn = (!hasReadyVideo || needsVideoCache) && canAutoDl;
          wsPanel = el("div", { class: "vr-studio-panel vr-tr-empty col", style: { gap: "10px" } },
            infoEl,
            (trExtractErr && trExtractErr !== trQuoteErr)
              ? el("div", { style: { fontSize: "12px", color: "#a32d1c", lineHeight: "1.55" } }, trExtractErr)
              : null,
            el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap", alignItems: "center" } },
              showDownloadBtn
                ? el("button", {
                    type: "button",
                    class: "btn btn-primary btn-sm",
                    disabled: trDownloadingVideo || trQuoteLoading,
                    onClick: () => void runDownloadThenExtract(),
                  }, trDownloadingVideo ? "正在下载视频…" : "⬇ 下载视频并提取口播稿")
                : el("button", {
                    type: "button",
                    class: "btn btn-primary btn-sm",
                    disabled: (!hasReadyVideo && !trQuoteErr) || trDownloadingVideo,
                    onClick: () => void runTranscriptExtract({ forceAsr: false }),
                  }, "🎙 提取口播稿")
            )
          );
        } else {
          const sourceLabel = tr?.source === "cloud_asr"
            ? `✓ ${tr.model || "豆包语音转文字"}`
            : tr?.source === "byok_asr"
              ? `✓ 自定义语音识别`
              : "✓ 原生字幕";
          const POLISH_SKILL_KEY = "handraw:viral:polishSkillIds";
          const readPolishSkills = () => {
            try {
              const arr = JSON.parse(localStorage.getItem(POLISH_SKILL_KEY) || "[]");
              return Array.isArray(arr) ? arr.filter((v) => typeof v === "string" && v.trim()) : [];
            } catch { return []; }
          };
          const savePolishSkills = (ids) => {
            try { localStorage.setItem(POLISH_SKILL_KEY, JSON.stringify(Array.isArray(ids) ? ids.filter(Boolean) : [])); } catch {}
          };
          let polishSkillIds = readPolishSkills();
          const polishSkillBtn = el("button", {
            type: "button",
            class: "btn btn-sm" + (polishSkillIds.length ? " pill-accent" : ""),
            title: "挂载口播整理 Skill（可选）",
            onClick: () => openSharedSkillPickerModal({
              selectedIds: polishSkillIds,
              title: "挂载口播稿整理 Skill（可选）",
              onChange: (ids) => {
                polishSkillIds = Array.isArray(ids) ? ids.filter(Boolean) : [];
                savePolishSkills(polishSkillIds);
                polishSkillBtn.textContent = polishSkillIds.length ? `🧩 Skill (${polishSkillIds.length})` : "🧩 Skill";
                polishSkillBtn.classList.toggle("pill-accent", polishSkillIds.length > 0);
              },
            }),
          }, polishSkillIds.length ? `🧩 Skill (${polishSkillIds.length})` : "🧩 Skill");
          const polishPicker = createTextModelPicker(models, models?.defaultTextModel || "site:auto", "text", () => {}, {
            ariaLabel: "整理模型",
            className: "hm-trigger-sm",
          });
          const runPolish = async () => {
            if (trPolishing) return;
            trPolishing = true;
            renderDetail();
            try {
              const res = await api("POST", `/api/viral/${encodeURIComponent(it.id)}/transcript/polish`, {
                modelRef: polishPicker.value,
                ...(polishSkillIds.length ? { skillIds: polishSkillIds } : {}),
              });
              if (res?.item) it = res.item;
              trSubTab = "clean";
              toast("✓ AI 口播稿整理完成");
              await loadVault();
              renderBody();
            } catch (err) {
              toast(err?.message || "AI 整理口播稿失败");
            } finally {
              trPolishing = false;
              renderDetail();
            }
          };

          const headerRow = el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
            el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
              el("div", { class: "vr-seg-tabs" },
                el("button", {
                  type: "button",
                  class: "vr-seg-tab" + (trSubTab === "raw" ? " is-active" : ""),
                  onClick: () => { trSubTab = "raw"; renderDetail(); },
                }, "原声逐字稿"),
                el("button", {
                  type: "button",
                  class: "vr-seg-tab" + (trSubTab === "clean" ? " is-active" : ""),
                  onClick: () => { trSubTab = "clean"; renderDetail(); },
                }, "✨ AI 整理稿")
              ),
              el("span", { class: "vr-saved-pill" }, sourceLabel)
            ),
            el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
              polishSkillBtn,
              polishPicker.el,
              el("button", {
                type: "button",
                class: "btn btn-sm btn-primary",
                disabled: trPolishing,
                onClick: () => void runPolish(),
              }, trPolishing ? "整理中…" : (effectiveClean ? "↻ 重整" : "✨ AI 整理")),
              hasReadyVideo
                ? el("button", {
                    type: "button",
                    class: "btn-link",
                    style: { fontSize: "11.5px" },
                    title: "重新调用语音识别提取口播稿",
                    onClick: () => void runTranscriptExtract({ forceAsr: true }),
                  }, "重提")
                : null
            )
          );

          let bodyContent = null;
          if (trSubTab === "clean") {
            if (effectiveClean) {
              bodyContent = el("div", { class: "col", style: { gap: "8px" } },
                tr?.hook
                  ? el("div", { class: "vr-tr-hook-card" },
                      el("strong", null, "🎯 开场钩子："),
                      el("span", null, tr.hook)
                    )
                  : null,
                Array.isArray(tr?.keyPoints) && tr.keyPoints.length > 0
                  ? el("div", { class: "vr-ana-row col", style: { gap: "3px" } },
                      el("strong", null, "📌 核心要点："),
                      el("ul", { style: { margin: "2px 0 0 18px", padding: 0, lineHeight: "1.6" } },
                        ...tr.keyPoints.map((kp) => el("li", null, kp))
                      )
                    )
                  : null,
                el("div", { class: "vr-tr-clean-body" }, effectiveClean)
              );
            } else {
              bodyContent = el("div", { class: "vr-tr-empty col", style: { gap: "8px", padding: "12px" } },
                el("p", { class: "muted", style: { margin: 0, fontSize: "12.5px", lineHeight: "1.6" } },
                  "点击「✨ AI 整理」，自动去除口癖与碎句、梳理段落节奏，并提炼开场钩子与核心论点。"
                ),
                el("div", null,
                  el("button", {
                    type: "button",
                    class: "btn btn-primary btn-sm",
                    disabled: trPolishing,
                    onClick: () => void runPolish(),
                  }, trPolishing ? "整理中…" : "✨ 一键 AI 整理口播稿")
                )
              );
            }
          } else {
            const segs = Array.isArray(tr?.segments) ? tr.segments : [];
            if (segs.length > 0) {
              const karaokeWords = [];
              const segRowBindings = [];
              let lastScrollWordEl = null;
              let lastHoverPauseAt = 0;

              const segListEl = el("div", {
                class: "vr-tr-seg-list",
                onWheel: () => { lastHoverPauseAt = Date.now(); },
                onMouseDown: () => { lastHoverPauseAt = Date.now(); },
              },
                ...segs.map((seg) => {
                  const words = Array.isArray(seg?.words) ? seg.words.filter((w) => String(w?.text || "").trim()) : [];
                  let textNode = null;
                  if (words.length > 0) {
                    const segText = String(seg.text || "");
                    const wordFlowNodes = [];
                    const buildWordSpan = (w, idxInSeg) => {
                      const stMs = Math.max(0, Number(w.startMs || 0));
                      const nextWord = words[idxInSeg + 1];
                      let edMs = Math.max(stMs, Number(w.endMs || stMs));
                      if (edMs === stMs && nextWord && Number(nextWord.startMs || 0) > stMs) {
                        edMs = Number(nextWord.startMs);
                      }
                      const wText = String(w.text || "");
                      const wEl = el("span", {
                        class: "vr-tr-w",
                        role: "button",
                        tabindex: "0",
                        title: `点击从 ${fmtTsMilli(stMs)} 播放`,
                        onClick: (e) => {
                          e.stopPropagation();
                          const ok = vaultMediaStage?.seekTo?.(stMs / 1000);
                          if (!ok) toast(`时间点 ${fmtTsMilli(stMs)}（请先确保左侧本地视频已就绪）`);
                        },
                        onKeyDown: (e) => {
                          if (e.key === "Enter" || e.key === " ") {
                            e.preventDefault();
                            const ok = vaultMediaStage?.seekTo?.(stMs / 1000);
                            if (!ok) toast(`时间点 ${fmtTsMilli(stMs)}（请先确保左侧本地视频已就绪）`);
                          }
                        },
                      }, wText);
                      karaokeWords.push({ el: wEl, st: stMs, ed: edMs, state: "pending" });
                      return wEl;
                    };

                    // Align timed words onto seg.text so inline punctuation stays natural;
                    // fallback cleanly if ITN tokens diverge from raw words.
                    let aligned = true;
                    let cursor = 0;
                    const tempChunks = [];
                    for (let i = 0; i < words.length; i++) {
                      const wt = String(words[i].text || "").trim();
                      const matchIdx = segText ? segText.indexOf(wt, cursor) : -1;
                      if (matchIdx >= 0 && matchIdx - cursor <= 8) {
                        if (matchIdx > cursor) {
                          tempChunks.push({ type: "punct", text: segText.slice(cursor, matchIdx) });
                        }
                        tempChunks.push({ type: "word", word: words[i], idx: i });
                        cursor = matchIdx + wt.length;
                      } else {
                        aligned = false;
                        break;
                      }
                    }
                    if (aligned && segText) {
                      if (cursor < segText.length) {
                        tempChunks.push({ type: "punct", text: segText.slice(cursor) });
                      }
                      for (const ch of tempChunks) {
                        if (ch.type === "punct") {
                          wordFlowNodes.push(el("span", { class: "vr-tr-punct" }, ch.text));
                        } else {
                          wordFlowNodes.push(buildWordSpan(ch.word, ch.idx));
                        }
                      }
                    } else {
                      karaokeWords.length -= 0; // build sequentially preserving ASCII spacing
                      for (let i = 0; i < words.length; i++) {
                        const prevT = i > 0 ? String(words[i - 1].text || "") : "";
                        const curT = String(words[i].text || "");
                        if (i > 0 && /[A-Za-z0-9]$/.test(prevT) && /^[A-Za-z0-9]/.test(curT)) {
                          wordFlowNodes.push(el("span", { class: "vr-tr-punct" }, " "));
                        }
                        wordFlowNodes.push(buildWordSpan(words[i], i));
                      }
                    }
                    textNode = el("span", { class: "vr-tr-seg-text vr-tr-word-flow" }, ...wordFlowNodes);
                  } else {
                    textNode = el("span", { class: "vr-tr-seg-text" }, seg.text);
                  }

                  const rowEl = el("div", { class: "vr-tr-seg-row" },
                    el("button", {
                      type: "button",
                      class: "vr-tr-ts-btn",
                      title: "点击跳转到视频对应时间播放",
                      onClick: () => {
                        const ok = vaultMediaStage?.seekTo?.((seg.startMs || 0) / 1000);
                        if (!ok) toast(`时间点 ${fmtTsShort(seg.startMs)}（请先确保左侧本地视频已就绪）`);
                      },
                    }, fmtTsShort(seg.startMs)),
                    textNode
                  );
                  segRowBindings.push({
                    el: rowEl,
                    st: Math.max(0, Number(seg.startMs || 0)),
                    ed: Math.max(0, Number(seg.endMs || seg.startMs || 0)),
                    active: false,
                  });
                  return rowEl;
                })
              );

              if (vaultMediaStage?.subscribePlaybackTime && (karaokeWords.length > 0 || segRowBindings.length > 0)) {
                const syncKaraokeAt = (ms, isPlaying) => {
                  const hasStarted = ms > 0 || isPlaying;
                  let speakingWord = null;
                  for (let i = 0; i < karaokeWords.length; i++) {
                    const kw = karaokeWords[i];
                    let nextState = "pending";
                    if (hasStarted) {
                      if (ms >= kw.st && ms <= kw.ed) {
                        nextState = "speaking";
                        speakingWord = kw;
                      } else if (ms > kw.ed) {
                        nextState = "spoken";
                      }
                    }
                    if (kw.state !== nextState) {
                      kw.state = nextState;
                      kw.el.classList.toggle("is-speaking", nextState === "speaking");
                      kw.el.classList.toggle("is-spoken", nextState === "spoken");
                    }
                  }
                  for (let i = 0; i < segRowBindings.length; i++) {
                    const sr = segRowBindings[i];
                    const isAct = hasStarted && ms >= sr.st && ms <= sr.ed;
                    if (sr.active !== isAct) {
                      sr.active = isAct;
                      sr.el.classList.toggle("is-active-seg", isAct);
                    }
                  }
                  if (isPlaying && speakingWord && speakingWord.el !== lastScrollWordEl && Date.now() - lastHoverPauseAt > 2500) {
                    lastScrollWordEl = speakingWord.el;
                    try {
                      const listRect = segListEl.getBoundingClientRect();
                      const wRect = speakingWord.el.getBoundingClientRect();
                      if (wRect.top < listRect.top + 18 || wRect.bottom > listRect.bottom - 18) {
                        speakingWord.el.scrollIntoView({ block: "nearest", behavior: "smooth" });
                      }
                    } catch {}
                  }
                };
                trPlaybackUnsub = vaultMediaStage.subscribePlaybackTime(syncKaraokeAt);
              }
              bodyContent = segListEl;
            } else {
              bodyContent = el("div", { class: "vr-tr-clean-body" }, effectiveRaw);
            }
          }

          const segsForMeta = Array.isArray(tr?.segments) ? tr.segments : [];
          const segCount = segsForMeta.length;
          const wordCount = segsForMeta.reduce((acc, s) => acc + (Array.isArray(s?.words) ? s.words.length : 0), 0);
          const summaryBanner = el("div", { class: "vr-tr-result-meta" },
            el("span", null,
              wordCount > 0
                ? `✓ 已提取 · 共 ${effectiveRaw.length} 字 · ${wordCount} 个卡拉OK逐字时间戳（播放视频实时高亮，点击任意字跳转）`
                : `✓ 已提取 · 共 ${effectiveRaw.length} 字${segCount > 0 ? ` · ${segCount} 句时间戳（点击时间点可跳转左侧视频；点上方「重提」可升级卡拉OK逐字高亮）` : ""}`
            )
          );

          const activeVariant = (trSubTab === "clean" && effectiveClean) ? "clean" : "raw";
          const runTranscriptDownload = async ({ format, variant = activeVariant, granularity = "", includeTimestamps = false, rawOnly = false }) => {
            if (trDownloading) return;
            trDownloading = true;
            trDownloadOpen = false;
            renderDetail();
            try {
              const res = await api("POST", `/api/viral/${encodeURIComponent(it.id)}/transcript/export`, {
                format,
                variant,
                granularity,
                includeTimestamps,
                rawOnly,
                reveal: true,
              });
              if (!res?.revealed && typeof res?.content === "string") {
                const mime = format === "md"
                  ? "text/markdown;charset=utf-8"
                  : format === "json"
                    ? "application/json;charset=utf-8"
                    : "text/plain;charset=utf-8";
                const blob = new Blob([res.content], { type: mime });
                const url = URL.createObjectURL(blob);
                const a = document.createElement("a");
                a.href = url;
                a.download = res.filename || `transcript.${format}`;
                document.body.appendChild(a);
                a.click();
                a.remove();
                setTimeout(() => URL.revokeObjectURL(url), 1000);
              }
              toast(res?.revealed
                ? `✓ 已保存逐字稿：${res.filename}（已定位所在目录）`
                : `✓ 已下载逐字稿：${res?.filename || `transcript.${format}`}`);
            } catch (err) {
              toast(err?.message || "下载逐字稿失败");
            } finally {
              trDownloading = false;
              renderDetail();
            }
          };

          const dlWrap = el("div", { class: "vr-tr-dl-wrap" });
          const dlBtn = el("button", {
            type: "button",
            class: "btn btn-sm" + (trDownloadOpen ? " is-active" : ""),
            disabled: trDownloading,
            "aria-expanded": String(trDownloadOpen),
            title: "下载逐字稿（逐字时间戳 .txt / 火山原始 .json / .srt 字幕）",
            onClick: (e) => {
              e.stopPropagation();
              trDownloadOpen = !trDownloadOpen;
              renderDetail();
            },
          }, trDownloading ? "保存中…" : "⬇ 下载逐字稿 ▾");
          dlWrap.append(dlBtn);

          if (trDownloadOpen) {
            const makeDlItem = (title, sub, opts, { disabled = false, tooltip = "" } = {}) => el("button", {
              type: "button",
              class: "vr-tr-dl-item",
              role: "menuitem",
              disabled,
              title: tooltip || undefined,
              onClick: () => void runTranscriptDownload(opts),
            },
              el("span", { class: "vr-tr-dl-item-title" }, title),
              el("span", { class: "vr-tr-dl-item-sub" }, sub)
            );

            const menuNodes = [
              el("div", { class: "vr-tr-dl-head" },
                activeVariant === "clean" ? "选择要下载的内容" : "选择要下载的逐字稿格式"
              ),
            ];
            if (activeVariant === "clean") {
              menuNodes.push(
                makeDlItem("✨ AI 整理口播稿 (.md)", "含钩子、要点与整理正文", { format: "md", variant: "clean" }),
                el("div", { class: "vr-tr-dl-sep" }, "火山原始逐字稿")
              );
            }
            menuNodes.push(
              makeDlItem("⏱ 逐字时间戳 (.txt)", wordCount > 0 ? `共 ${wordCount} 个单字/词毫秒级时间戳` : "旧版识别仅含句级，重提可获取", {
                format: "txt",
                variant: "raw",
                granularity: "word",
              }, {
                disabled: wordCount === 0,
                tooltip: wordCount === 0
                  ? "当前条目提取于旧版接口，仅保留了分句时间戳；点击上方「重提」即可获得每个字的毫秒级时间戳"
                  : "导出火山引擎返回的每个字/词精确起止时间",
              }),
              makeDlItem("🧾 火山原始数据 (.json)", wordCount > 0 ? "含 rawText 与 words[] 逐字数据" : "含 rawText 与分句 segments", {
                format: "json",
                variant: "raw",
              }),
              makeDlItem("🎬 SRT 字幕 (.srt)", segCount > 0 ? "剪映 / PR 标准时间轴字幕" : "无时间轴分段", {
                format: "srt",
                variant: "raw",
              }, {
                disabled: segCount === 0,
                tooltip: segCount === 0 ? "当前逐字稿暂无时间轴分段" : "导出标准 SRT 字幕文件",
              })
            );

            const dlPop = el("div", {
              class: "vr-tr-dl-popover",
              role: "menu",
              onClick: (e) => e.stopPropagation(),
            }, ...menuNodes);
            dlWrap.append(dlPop);
            const onDocClose = (ev) => {
              if (!dlWrap.contains(ev.target)) {
                trDownloadOpen = false;
                renderDetail();
              }
            };
            document.addEventListener("click", onDocClose);
            stageCleanups.push(() => document.removeEventListener("click", onDocClose));
          }

          const handoffBar = el("div", { class: "vr-tr-handoff row" },
            el("span", { class: "muted", style: { fontSize: "11.5px", alignSelf: "center" } }, "下一步："),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: async () => {
                const txt = trSubTab === "clean" && effectiveClean ? effectiveClean : effectiveRaw;
                toast(await copyText(txt) ? "✓ 已复制口播稿" : "复制失败");
              },
            }, "📋 复制全文"),
            dlWrap,
            el("button", {
              type: "button",
              class: "btn btn-sm btn-primary",
              title: "带着这份口播稿前往画布，直接策划小红书叙事图文与文案",
              onClick: () => {
                void api("POST", "/api/viral/track-convert", { target: "canvas_transcript", platform: it.platform }).catch(() => {});
                closeModal();
                ctx.go("canvas", {
                  fromTranscript: {
                    title: it.title || "爆款视频口播稿",
                    script: bestScript,
                    hook: tr?.hook || "",
                    platform: it.platform || "",
                    sourceUrl: it.sourceUrl || "",
                  },
                });
              },
            }, "🎨 送入画布做图文"),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              title: "将口播稿导入文章工作台，一键 AI 改写成公众号或长文",
              onClick: () => {
                const bodyMd = (tr?.hook ? `> 开场钩子：${tr.hook}\n\n` : "") + bestScript;
                openImportToArticleModal({
                  ...it,
                  fullText: bodyMd,
                  rawText: bodyMd,
                }, { closeParentModal: true });
              },
            }, "📝 导入文章改写")
          );

          wsPanel = el("div", { class: "vr-studio-panel col", style: { gap: "10px" } },
            headerRow,
            summaryBanner,
            bodyContent,
            handoffBar
          );
        }
      } else {
        const notesIn = el("textarea", {
          class: "input",
          rows: 5,
          placeholder: "记录你的拆解心得、可借鉴角度或后续选题灵感…",
          value: it.notes || "",
        });
        wsPanel = el("div", { class: "vr-studio-panel col", style: { gap: "8px" } },
          notesIn,
          el("div", { class: "row", style: { justifyContent: "flex-end" } },
            el("button", {
              type: "button",
              class: "btn btn-sm btn-primary",
              onClick: async () => {
                try {
                  const res = await api("PATCH", `/api/viral/${encodeURIComponent(it.id)}`, { notes: notesIn.value });
                  it = res.item;
                  inkFeedback("已保存笔记", { tone: "seal" });
                  await loadVault();
                  renderBody();
                  renderDetail();
                } catch (err) { toast(err.message); }
              },
            }, "保存笔记")
          )
        );
      }

      const vaultSphBtn = isVaultSphDownloadable
        ? el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            title: "下载视频号无水印原视频到电脑（支持离线播放与手动截帧）",
            onClick: async () => {
              vaultSphBtn.disabled = true;
              await runVaultSphVideoParse();
              vaultSphBtn.disabled = false;
            },
          }, "⬇ 下载本地视频")
        : null;

      const vaultYtBtn = isVaultYouTubeFetchable
        ? el("button", {
            type: "button",
            class: vaultYouTubeNeedsEnrich ? "btn btn-sm btn-primary" : "btn btn-sm",
            disabled: vaultYouTubeFetching,
            title: "通过 Chrome 灵感捕手补抓 YouTube 热门评论与完整字幕",
            onClick: () => void runVaultYouTubeDeepFetch(),
          }, vaultYouTubeFetching ? "灵感捕手抓取中…" : (vaultYouTubeNeedsEnrich ? "⚡ 补抓字幕与热评" : "刷新字幕与热评"))
        : null;

      const vaultXVideoBtn = isVaultXVideoDownloadable
        ? el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            title: "直接解析并下载 X 原视频 MP4 到电脑（支持离线播放、截帧复刻与提取口播稿）",
            onClick: async () => {
              vaultXVideoBtn.disabled = true;
              await runVaultXCacheMP4();
              vaultXVideoBtn.disabled = false;
            },
          }, "⬇ 下载 X 本地视频")
        : null;

      const isLongFormVaultItem = isLongFormArticleForWorkbench(it);
      const isVideoRemixTarget = isVideoContentItem(it);
      const hasReadyVaultVideo = hasDownloadedVideoForRemix(it);
      const convertBar = el("div", { class: "vr-studio-foot" },
        vaultSphBtn,
        vaultXVideoBtn,
        vaultYtBtn,
        isLongFormVaultItem
          ? el("button", {
              type: "button",
              class: "btn btn-primary btn-sm",
              title: "选择项目与目录，将正文、配图与视频导入文章工作台并打开 AI 改稿",
              onClick: () => openImportToArticleModal(it, { closeParentModal: true }),
            }, "📝 导入文章改写")
          : el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: async () => {
                const brief = buildArticleBrief(it);
                await copyText(brief);
                void api("POST", "/api/viral/track-convert", { target: "article", platform: it.platform }).catch(() => {});
                closeModal();
                ctx.go("article");
                toast("已复制拆解骨架并跳转到「文章」工作台");
              },
            }, "转文章大纲"),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          title: "把这条爆款喂给「选题主编」当正例或反例样本",
          onClick: () => void topicEditorCtrl.openFeedSampleModal({
            viralItemId: it.id,
            sourceType: "vault",
            sourceId: it.id,
            platform: it.platform,
            title: it.title || "",
            content: stripGalleryMarkdownMediaFromBody(it.summary || it.rawText || "").slice(0, 600),
            sourceUrl: it.sourceUrl || "",
            coverPath: it.coverPath || "",
            coverUrl: it.coverUrl || "",
          }),
        }, "🧪 喂主编"),
        (() => {
          const coverRef = String(it.coverPath || galleryPaths[0] || "").trim();
          return el("button", {
            type: "button",
            class: "btn btn-sm",
            title: coverRef
              ? "将封面图带入「灵感复刻」做 1 页同款封面（支持仅换画风 / 纯词复刻 / 借风重做）"
              : "当前条目无本地封面图，带入标题前往生图工作台创作封面",
            onClick: () => {
              void api("POST", "/api/viral/track-convert", { target: coverRef ? "remix_cover" : "studio", platform: it.platform }).catch(() => {});
              closeModal();
              if (coverRef) {
                ctx.go("remix", {
                  note: {
                    refs: [coverRef],
                    title: it.title || "",
                    text: it.summary || "",
                    count: 1,
                    viralId: it.id,
                    platform: it.platform,
                    sourceUrl: it.sourceUrl || "",
                  },
                });
              } else {
                ctx.go("create", { theme: it.title || it.summary || "" });
              }
            },
          }, coverRef ? "同款封面" : "借标题创作");
        })(),
        (!isLongFormVaultItem && (galleryPaths.length || isVideoRemixTarget))
          ? el("button", {
              type: "button",
              class: "btn btn-primary btn-sm",
              title: isVideoRemixTarget
                ? (hasReadyVaultVideo
                  ? "前往复刻工作台载入完整视频，自由拖动进度条手动截帧做同款"
                  : "请先把视频下载到本地，再前往复刻工作台手动截帧做同款")
                : "前往生图工作台读图做同款图文",
              onClick: async () => {
                if (isVideoRemixTarget && !hasReadyVaultVideo) {
                  if (it.platform === "youtube" && vaultYtVid && activeYouTubeCaches.has(vaultYtVid)) {
                    toast("当前 YouTube 视频正在下载缓存到本地，请稍候完成后再点击「🎬 视频截帧做同款」");
                    return;
                  }
                  const canDl = Boolean(isVaultSphDownloadable || isVaultXVideoDownloadable || isVaultYouTubeFetchable || isVaultBilibiliFetchable);
                  const dlLabel = "立即下载视频到本地";
                  await promptDownloadVideoFirst({
                    platform: it.platform,
                    canDownload: canDl,
                    downloadLabel: dlLabel,
                    onDownload: () => {
                      if (isVaultSphDownloadable) void runVaultSphVideoParse();
                      else if (isVaultXVideoDownloadable) void runVaultXCacheMP4();
                      else if (isVaultBilibiliFetchable) void runVaultBilibiliCacheMP4();
                      else if (isVaultYouTubeFetchable) void runVaultYouTubeCacheMP4();
                    },
                  });
                  return;
                }
                try {
                  const res = await api("POST", `/api/viral/${encodeURIComponent(it.id)}/open-remix`, {});
                  closeModal();
                  ctx.go("remix", { fromViral: it.id, note: res?.note || undefined });
                } catch (err) { toast(err?.message || "载入生图工作台失败"); }
              },
            }, isVideoRemixTarget ? "🎬 视频截帧做同款" : "✦ 做同款图文")
          : null
      );

      const rightScroll = el("div", { class: "vr-studio-scroll" + (isLongFormVaultArticle ? " vr-ed-scroll" : "") },
        el(isLongFormVaultArticle ? "h2" : "h3", { class: isLongFormVaultArticle ? "vr-ed-title" : "vr-studio-title" }, vaultDispTitle),
        metricsStrip,
        metricsEditor,
        vaultTransBar,
        bodySection,
        tagsRow,
        wsTabs,
        wsPanel,
        renderTopCommentsSection(it.topComments)
      );

      const rightPane = el("div", { class: "vr-studio-side" },
        topBar,
        rightScroll,
        convertBar
      );

      const grid = el("div", { class: "vr-studio-grid" + (isLongFormVaultArticle ? " is-editorial" : (leftPane ? "" : " is-text-only")) },
        leftPane,
        rightPane
      );
      const dlgEl = document.getElementById("app-dialog");
      if (dlgEl && dlgEl.classList.contains("modal-viral-studio")) {
        dlgEl.classList.toggle("is-editorial-modal", isLongFormVaultArticle);
        dlgEl.classList.toggle("is-text-only-modal", !leftPane && !isLongFormVaultArticle);
      }
      shell.append(vaultNavBar, grid);
    }

    const bindVaultKeyboard = () => {
      if (unbindVaultKeys) unbindVaultKeys();
      unbindVaultKeys = bindDetailKeyboardController({
        isActive: () => shell.isConnected,
        onPrev: navItems.length > 1 ? () => stepVaultItem(-1) : null,
        onNext: navItems.length > 1 ? () => stepVaultItem(1) : null,
        onStar: () => void triggerVaultStar?.(),
        onClose: () => closeModal(),
      });
    };

    renderDetail();
    bindVaultKeyboard();
    if (pendingSeekMs > 0) {
      const targetSec = pendingSeekMs / 1000;
      pendingSeekMs = 0;
      let seekTries = 0;
      const attemptSeek = () => {
        if (modalClosed) return;
        const vEl = shell.querySelector("video.vr-stage-video");
        if (vEl && vEl.readyState >= 1) {
          try { vEl.currentTime = targetSec; } catch {}
          return;
        }
        if (++seekTries < 20) setTimeout(attemptSeek, 150);
      };
      setTimeout(attemptSeek, 120);
    }
    showModal(it.title || "爆款详情", shell, [], {
      className: "modal-viral-studio",
      hideHeader: true,
      hideFooter: true,
      flush: true,
      onSuspend: () => {
        activeVaultVideoCachedHook = null;
        if (unbindVaultKeys) { unbindVaultKeys(); unbindVaultKeys = null; }
      },
      onResume: () => {
        attachVaultHook();
        bindVaultKeyboard();
        const prevVp = it.videoPath;
        const latestItem = activeViralViewOps?.getState?.().vaultItems?.find((x) => x.id === it.id);
        if (latestItem) it = latestItem;
        if (!it.videoPath && vaultYtVid && cachedYouTubeVideoPaths.get(vaultYtVid)) it.videoPath = cachedYouTubeVideoPaths.get(vaultYtVid);
        if (!it.videoPath && vaultBiliBvid && cachedBilibiliVideoPaths.get(vaultBiliBvid)) it.videoPath = cachedBilibiliVideoPaths.get(vaultBiliBvid);
        if (!it.videoPath && vaultXStatusId && cachedXVideoPaths.get(vaultXStatusId)) it.videoPath = cachedXVideoPaths.get(vaultXStatusId);
        if (it.videoPath !== prevVp) {
          renderDetail();
        }
      },
      onClose: () => {
        modalClosed = true;
        stopTrStatusPolling();
        stopTrPlaybackSync();
        trProgressEls = null;
        activeVaultVideoCachedHook = null;
        if (unbindVaultKeys) { unbindVaultKeys(); unbindVaultKeys = null; }
        runStageCleanups();
      },
    });
  }

  function buildArticleBrief(it) {
    const lines = [
      `# 爆款参考结构：${it.title || ""}`,
      `- 来源平台：${platformInfo(it.platform).label}${it.authorName ? ` · @${it.authorName}` : ""}`,
    ];
    if (it.analysis?.hookFormula) lines.push(`- 钩子公式：${it.analysis.hookFormula}`);
    if (it.analysis?.whyItWorked) lines.push(`- 爆款归因：${it.analysis.whyItWorked}`);
    if (it.analysis?.structure?.length) {
      lines.push("## 内容骨架");
      it.analysis.structure.forEach((s, i) => lines.push(`${i + 1}. ${s}`));
    }
    if (it.summary) lines.push(`\n## 原文摘要参考\n${it.summary}`);
    if (Array.isArray(it.topComments) && it.topComments.length > 0) {
      lines.push("\n## 热门评论参考");
      it.topComments.slice(0, 10).forEach((cm, i) => {
        lines.push(`${i + 1}. ${cm.author || "网友"}：${cm.content}`);
      });
    }
    lines.push("\n请借鉴上述爆款结构和节奏（严禁抄袭原文），帮我围绕【我的新主题】写一篇原创文章。");
    return lines.join("\n");
  }

  // ==================== SCREENSHOT OCR IMPORT MODAL ====================

  async function openScreenshotImportModal() {
    const models = await ensureModels();
    let imgDataURL = "";

    const previewBox = el("div", { class: "vr-shot-drop" },
      el("strong", null, "粘贴截图（Ctrl+V）、拖入图片或点击选择"),
      el("span", { class: "muted", style: { fontSize: "12px" } }, "适配各平台爆款数据截图，AI 视觉自动识别标题、博主与全部互动数据")
    );
    const fileIn = el("input", { type: "file", accept: "image/*", hidden: true });
    const platSel = el("select", { class: "input" },
      el("option", { value: "" }, "自动识别平台"),
      el("option", { value: "xiaohongshu" }, "小红书"),
      el("option", { value: "douyin" }, "抖音"),
      el("option", { value: "bilibili" }, "B站"),
      el("option", { value: "x_article" }, "X 文章"),
      el("option", { value: "youtube" }, "YouTube")
    );
    const urlIn = el("input", { class: "input", placeholder: "可选：粘贴原链接" });
    const textIn = el("textarea", { class: "input", rows: 2, placeholder: "可选：粘贴分享文案或补充介绍" });
    const picker = createTextModelPicker(models, models?.defaultVisionModel || "site:auto", "vision", () => {}, {
      ariaLabel: "识图模型",
      className: "hm-trigger-sm",
    });
    const statusLine = el("div", { class: "muted", style: { fontSize: "12.5px" } });

    async function acceptFile(f) {
      if (!f || !f.type.startsWith("image/")) return;
      imgDataURL = await readFileAsDataURL(f);
      clear(previewBox);
      previewBox.append(el("img", { src: imgDataURL, style: { maxHeight: "220px", maxWidth: "100%", borderRadius: "8px", objectFit: "contain" } }));
      statusLine.textContent = "已载入截图，点击下方「识别并收录」即可自动提取数据。";
    }

    previewBox.onclick = () => fileIn.click();
    previewBox.ondragover = (e) => e.preventDefault();
    previewBox.ondrop = (e) => {
      e.preventDefault();
      const f = e.dataTransfer?.files?.[0];
      if (f) void acceptFile(f);
    };
    fileIn.onchange = () => {
      if (fileIn.files?.[0]) void acceptFile(fileIn.files[0]);
      fileIn.value = "";
    };

    const onPaste = (e) => {
      const items = e.clipboardData?.items || [];
      for (const it of items) {
        if (it.type?.startsWith("image/")) {
          const f = it.getAsFile();
          if (f) {
            e.preventDefault();
            void acceptFile(f);
            break;
          }
        }
      }
    };
    window.addEventListener("paste", onPaste);

    const submitBtn = el("button", {
      type: "button",
      class: "btn btn-primary",
      onClick: async () => {
        if (!imgDataURL) return toast("请先粘贴或选择一张截图");
        submitBtn.disabled = true;
        submitBtn.textContent = "正在识图提取数据…";
        statusLine.textContent = "正在调用视觉模型识别标题、博主与赞/藏/评/播数据…";
        try {
          const res = await api("POST", "/api/viral/import-screenshot", {
            imageDataUrl: imgDataURL,
            platformHint: platSel.value,
            pastedText: textIn.value.trim(),
            sourceUrl: urlIn.value.trim(),
            modelRef: picker.value === "site:auto" ? "site:vision" : picker.value,
            autoSave: true,
          });
          closeModal();
          toast(`✓ 已识别并收入爆款库：${res?.item?.title || ""}`);
          await loadVault();
          state.tab = "vault";
          updateHeader();
          renderBody();
        } catch (err) {
          statusLine.textContent = err?.message || "识图失败，请检查视觉模型配置";
          toast(err?.message || "识图失败");
          submitBtn.disabled = false;
          submitBtn.textContent = "识别并收录";
        }
      },
    }, "识别并收录");

    showModal("截图导入爆款", el("div", { class: "col", style: { gap: "10px" } },
      fileIn,
      previewBox,
      el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap", alignItems: "center" } },
        platSel,
        el("div", { class: "row", style: { gap: "6px", alignItems: "center" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "识图模型"), picker.el)
      ),
      urlIn,
      textIn,
      statusLine
    ), [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
      submitBtn,
    ], {
      className: "modal-works-dir-migrate",
      onClose: () => window.removeEventListener("paste", onPaste),
    });
  }

  // ==================== SINGLE-LINK AUTO-INGEST MODAL (#567) ====================

  function openManualAddModal(initialMode = "link") {
    const SUPPORTED_PLATS = [
      { id: "wechat_article", label: "公众号", hint: "免登直连抓取全文、插图与小绿书图集" },
      { id: "wechat_channels", label: "视频号", hint: "免登直连抓取文案、封面与互动数据" },
      { id: "xiaohongshu", label: "小红书", hint: "优先免登直连，受限时自动接力 Chrome 灵感捕手" },
      { id: "douyin", label: "抖音", hint: "优先免登直连，受限时自动接力 Chrome 灵感捕手" },
      { id: "bilibili", label: "B站", hint: "自动展开 b23.tv 短链，免登直连拉取数据与热评" },
      { id: "youtube", label: "YouTube", hint: "由 Chrome 灵感捕手在已登录浏览器中抓取简介、字幕与热评（避免 429）" },
      { id: "x_article", label: "X / 推文", hint: "优先免登直连，受限时自动接力 Chrome 灵感捕手" },
      { id: "web", label: "通用网页", hint: "免登直连提取标题、正文与配图" },
    ];

    function detectPlatformFromInput(raw) {
      const m = String(raw || "").match(/https?:\/\/[^\s<>"'，。！？；：、（）【】《》「」『』]+/i);
      if (!m) return null;
      const cleanUrl = m[0].replace(/[.,;:!?)'"\]}]+$/, "");
      let u;
      try { u = new URL(cleanUrl); } catch { return null; }
      const h = u.hostname.toLowerCase();
      const p = u.pathname.toLowerCase();
      if (h === "mp.weixin.qq.com") return "wechat_article";
      if (h === "channels.weixin.qq.com" || (h === "weixin.qq.com" && p.startsWith("/sph/"))) return "wechat_channels";
      if (h === "xiaohongshu.com" || h.endsWith(".xiaohongshu.com") || h === "xhslink.com" || h.endsWith(".xhslink.com")) return "xiaohongshu";
      if (h === "douyin.com" || h.endsWith(".douyin.com") || h === "iesdouyin.com" || h.endsWith(".iesdouyin.com")) return "douyin";
      if (h === "bilibili.com" || h.endsWith(".bilibili.com") || h === "b23.tv") return "bilibili";
      if (h === "youtube.com" || h.endsWith(".youtube.com") || h === "youtu.be") return "youtube";
      if (h === "x.com" || h.endsWith(".x.com") || h === "twitter.com" || h.endsWith(".twitter.com") || h === "t.co" || h.includes("fxtwitter.com") || h.includes("vxtwitter.com")) return "x_article";
      return "web";
    }

    let mode = initialMode === "upload" ? "upload" : "link";
    let busy = false;
    let activeJobId = "";
    let activePostId = "";

    const MAX_UPLOAD_IMAGES = 24;
    const MAX_IMAGE_BYTES = 8 * 1024 * 1024;
    const MAX_VIDEO_BYTES = 200 * 1024 * 1024;
    let uploadImages = []; // Array<{ file: File, previewUrl: string }>
    let uploadVideo = null; // { file: File, previewUrl: string, coverDataUrl: string, durationSec: number } | null
    let dragDepth = 0;

    function revokeUploadPreviews() {
      for (const entry of uploadImages) {
        if (entry?.previewUrl) URL.revokeObjectURL(entry.previewUrl);
      }
      uploadImages = [];
      if (uploadVideo?.previewUrl) URL.revokeObjectURL(uploadVideo.previewUrl);
      uploadVideo = null;
    }

    function fileStem(name) {
      const s = String(name || "").trim();
      const idx = s.lastIndexOf(".");
      return (idx > 0 ? s.slice(0, idx) : s).trim();
    }

    function formatBytes(n) {
      const v = Number(n || 0);
      if (v >= 1024 * 1024) return `${(v / (1024 * 1024)).toFixed(1)} MB`;
      if (v >= 1024) return `${Math.round(v / 1024)} KB`;
      return `${v} B`;
    }

    function formatDuration(sec) {
      const s = Math.max(0, Math.round(Number(sec || 0)));
      if (!s) return "";
      const m = Math.floor(s / 60);
      const r = s % 60;
      return `${String(m).padStart(2, "0")}:${String(r).padStart(2, "0")}`;
    }

    function isImageFile(f) {
      if (!f) return false;
      const t = String(f.type || "").toLowerCase();
      if (t.startsWith("image/")) return true;
      return /\.(png|jpe?g|webp|gif)$/i.test(String(f.name || ""));
    }

    function isVideoFile(f) {
      if (!f) return false;
      const t = String(f.type || "").toLowerCase();
      if (t.startsWith("video/")) return true;
      return /\.(mp4|m4v|webm|mov|ogv)$/i.test(String(f.name || ""));
    }

    function probeVideoMeta(objectUrl) {
      return new Promise((resolve) => {
        const vid = document.createElement("video");
        let settled = false;
        const done = (res) => {
          if (settled) return;
          settled = true;
          clearTimeout(timer);
          vid.removeAttribute("src");
          try { vid.load(); } catch {}
          resolve(res);
        };
        const timer = setTimeout(() => done({ durationSec: 0, coverDataUrl: "" }), 3500);
        vid.preload = "metadata";
        vid.muted = true;
        vid.playsInline = true;
        vid.onloadedmetadata = () => {
          const dur = Number.isFinite(vid.duration) ? Math.round(vid.duration) : 0;
          try {
            vid.currentTime = dur > 0 ? Math.min(0.4, dur * 0.1) : 0;
          } catch {
            done({ durationSec: dur, coverDataUrl: "" });
          }
        };
        vid.onseeked = () => {
          const dur = Number.isFinite(vid.duration) ? Math.round(vid.duration) : 0;
          let coverDataUrl = "";
          try {
            const vw = vid.videoWidth || 0;
            const vh = vid.videoHeight || 0;
            if (vw > 0 && vh > 0) {
              const scale = Math.min(1, 960 / Math.max(vw, vh));
              const cw = Math.max(1, Math.round(vw * scale));
              const ch = Math.max(1, Math.round(vh * scale));
              const canvas = document.createElement("canvas");
              canvas.width = cw;
              canvas.height = ch;
              const ctx2d = canvas.getContext("2d");
              if (ctx2d) {
                ctx2d.drawImage(vid, 0, 0, cw, ch);
                coverDataUrl = canvas.toDataURL("image/jpeg", 0.84);
              }
            }
          } catch {
            coverDataUrl = "";
          }
          done({ durationSec: dur, coverDataUrl });
        };
        vid.onerror = () => done({ durationSec: 0, coverDataUrl: "" });
        vid.src = objectUrl;
      });
    }

    async function uploadBinaryFile(endpoint, file) {
      const resp = await fetch(endpoint, {
        method: "POST",
        headers: {
          "X-Handraw-Token": getToken(),
          "Content-Type": file.type || "application/octet-stream",
        },
        body: file,
      });
      const text = await resp.text();
      let data = {};
      try { data = text ? JSON.parse(text) : {}; } catch {}
      if (!resp.ok) {
        throw new Error(data?.error || data?.message || `上传失败（HTTP ${resp.status}）`);
      }
      return data;
    }

    const urlIn = el("textarea", {
      class: "input vr-ingest-input",
      rows: 3,
      placeholder: "粘贴任意平台链接或 App 分享文案，按 Enter 或点击下方按钮自动抓取并跳转详情…",
    });

    const titleIn = el("input", {
      type: "text",
      class: "input",
      maxlength: "200",
      placeholder: "输入爆款标题（必填，拖入文件后会自动填入文件名）",
    });
    const summaryIn = el("textarea", {
      class: "input vr-ingest-input",
      rows: 3,
      placeholder: "可选：记录爆款亮点、正文文案、来源平台或复用思路…",
    });
    const fileInput = el("input", {
      type: "file",
      accept: "image/png,image/jpeg,image/webp,image/gif,video/mp4,video/webm,video/quicktime,video/ogg,image/*,video/*",
      multiple: true,
      class: "hidden",
    });
    const dropzoneEl = el("div", {
      class: "vr-upload-dropzone",
      role: "button",
      tabindex: "0",
      "aria-label": "拖拽、点击选择或粘贴图片或视频",
    });
    const mediaPreviewSlot = el("div");

    const platStrip = el("div", { class: "vr-ingest-plats" });
    const detectHint = el("div", { class: "vr-ingest-hint muted" }, "支持直接贴 App 分享文案（自动提取链接并展开短链）");
    const stayBatchChk = el("input", { type: "checkbox" });
    const feedbackSlot = el("div", { class: "vr-ingest-feedback" });

    const submitBtn = el("button", {
      type: "button",
      class: "btn btn-primary",
      disabled: true,
      onClick: () => {
        if (mode === "upload") void runUpload();
        else void runIngest();
      },
    }, mode === "upload" ? "⬆ 保存到爆款库" : "⚡ 抓取并收录");

    function syncSubmitBtnState() {
      if (busy) {
        submitBtn.disabled = true;
        return;
      }
      if (mode === "upload") {
        submitBtn.textContent = "⬆ 保存到爆款库";
        const hasMedia = uploadImages.length > 0 || Boolean(uploadVideo);
        submitBtn.disabled = !titleIn.value.trim() || !hasMedia;
        return;
      }
      submitBtn.textContent = "⚡ 抓取并收录";
      submitBtn.disabled = !urlIn.value.trim();
    }

    function renderUploadMediaArea() {
      clear(dropzoneEl);
      clear(mediaPreviewSlot);
      if (uploadVideo) {
        dropzoneEl.classList.add("hidden");
        const v = uploadVideo;
        const metaParts = [formatBytes(v.file.size)];
        if (v.durationSec > 0) metaParts.push(formatDuration(v.durationSec));
        const posterEl = v.coverDataUrl
          ? el("img", { class: "vr-upload-video-poster", src: v.coverDataUrl, alt: "" })
          : el("div", { class: "vr-upload-video-poster", "aria-hidden": "true" }, "🎬");
        mediaPreviewSlot.append(
          el("div", { class: "vr-upload-video-card" },
            posterEl,
            el("div", { class: "vr-upload-video-meta" },
              el("div", { class: "vr-upload-video-name", title: v.file.name }, v.file.name || "本地视频"),
              el("div", { class: "vr-upload-video-sub" }, `视频 · ${metaParts.join(" · ")}${v.coverDataUrl ? " · 已提取首帧封面" : ""}`)
            ),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              disabled: busy,
              onClick: () => {
                if (uploadVideo?.previewUrl) URL.revokeObjectURL(uploadVideo.previewUrl);
                uploadVideo = null;
                renderUploadMediaArea();
                syncSubmitBtnState();
              },
            }, "移除")
          )
        );
      } else if (uploadImages.length > 0) {
        dropzoneEl.classList.add("hidden");
        const grid = el("div", { class: "vr-upload-grid" });
        uploadImages.forEach((entry, idx) => {
          grid.append(
            el("div", { class: "vr-upload-card" },
              el("img", { src: entry.previewUrl, alt: entry.file.name || `图片 ${idx + 1}` }),
              idx === 0 ? el("span", { class: "vr-upload-cover-badge" }, "封面") : null,
              idx > 0
                ? el("button", {
                    type: "button",
                    class: "vr-upload-setcover-btn",
                    disabled: busy,
                    onClick: () => {
                      const picked = uploadImages.splice(idx, 1)[0];
                      uploadImages.unshift(picked);
                      renderUploadMediaArea();
                    },
                  }, "设为封面")
                : null,
              el("button", {
                type: "button",
                class: "vr-upload-rm-btn",
                title: "移除此图",
                "aria-label": `移除第 ${idx + 1} 张图片`,
                disabled: busy,
                onClick: () => {
                  const removed = uploadImages.splice(idx, 1)[0];
                  if (removed?.previewUrl) URL.revokeObjectURL(removed.previewUrl);
                  renderUploadMediaArea();
                  syncSubmitBtnState();
                },
              }, "✕")
            )
          );
        });
        if (uploadImages.length < MAX_UPLOAD_IMAGES) {
          grid.append(
            el("button", {
              type: "button",
              class: "vr-upload-add-tile",
              disabled: busy,
              onClick: () => fileInput.click(),
            },
              el("span", { style: { fontSize: "18px", lineHeight: "1" } }, "＋"),
              el("span", null, `${uploadImages.length}/${MAX_UPLOAD_IMAGES}`)
            )
          );
        }
        mediaPreviewSlot.append(
          grid,
          el("div", { class: "muted", style: { fontSize: "11.5px", marginTop: "6px" } },
            `已选 ${uploadImages.length} 张图片（第 1 张为封面，支持继续拖入或 Ctrl/⌘ + V 粘贴，最多 ${MAX_UPLOAD_IMAGES} 张）`
          )
        );
      } else {
        dropzoneEl.classList.remove("hidden");
        dropzoneEl.append(
          el("div", { class: "vr-upload-dropzone-ico", "aria-hidden": "true" }, "📤"),
          el("div", { class: "vr-upload-dropzone-title" }, "拖拽图片或视频到这里，或点击选择文件"),
          el("div", { class: "vr-upload-dropzone-sub" }, `支持 1–${MAX_UPLOAD_IMAGES} 张图片（PNG/JPG/WebP/GIF，单张 ≤ 8MB）或 1 个视频（MP4/WebM/MOV，≤ 200MB），也支持 Ctrl/⌘ + V 粘贴`)
        );
      }
    }

    function acceptUploadFiles(fileList) {
      if (busy) return;
      const files = Array.from(fileList || []).filter(Boolean);
      if (!files.length) return;
      clear(feedbackSlot);
      const videoFiles = files.filter(isVideoFile);
      const imageFiles = files.filter(isImageFile);
      const unsupported = files.length - videoFiles.length - imageFiles.length;
      if (unsupported > 0) {
        toast(`已忽略 ${unsupported} 个不支持的文件格式`);
      }
      if (videoFiles.length > 0) {
        const vf = videoFiles[0];
        if (videoFiles.length > 1 || imageFiles.length > 0) {
          toast("单条爆款仅支持 1 个视频或 1 组图片，已选用首个视频");
        }
        if (vf.size > MAX_VIDEO_BYTES) {
          renderErrorBox(`视频「${vf.name}」超过 200MB 上限（当前 ${formatBytes(vf.size)}）`);
          return;
        }
        if (uploadImages.length > 0) {
          pulseAnchor();
        }
        revokeUploadPreviews();
        const previewUrl = URL.createObjectURL(vf);
        const entry = { file: vf, previewUrl, coverDataUrl: "", durationSec: 0 };
        uploadVideo = entry;
        if (!titleIn.value.trim()) titleIn.value = fileStem(vf.name).slice(0, 200);
        renderUploadMediaArea();
        syncSubmitBtnState();
        void probeVideoMeta(previewUrl).then((meta) => {
          if (uploadVideo !== entry) return;
          entry.durationSec = meta.durationSec || 0;
          entry.coverDataUrl = meta.coverDataUrl || "";
          renderUploadMediaArea();
        });
        return;
      }
      if (imageFiles.length > 0) {
        if (uploadVideo) {
          URL.revokeObjectURL(uploadVideo.previewUrl);
          uploadVideo = null;
          pulseAnchor();
        }
        let skippedSize = 0;
        let skippedCap = 0;
        for (const f of imageFiles) {
          if (f.size > MAX_IMAGE_BYTES) {
            skippedSize++;
            continue;
          }
          if (uploadImages.length >= MAX_UPLOAD_IMAGES) {
            skippedCap++;
            continue;
          }
          if (!titleIn.value.trim()) titleIn.value = fileStem(f.name).slice(0, 200);
          uploadImages.push({ file: f, previewUrl: URL.createObjectURL(f) });
        }
        if (skippedSize > 0) toast(`已跳过 ${skippedSize} 张超过 8MB 的图片`);
        if (skippedCap > 0) toast(`最多支持上传 ${MAX_UPLOAD_IMAGES} 张图片，超出部分已忽略`);
        renderUploadMediaArea();
        syncSubmitBtnState();
      }
    }

    async function runUpload() {
      const title = titleIn.value.trim();
      const summary = summaryIn.value.trim();
      if (!title) return toast("请输入爆款标题");
      if (!uploadImages.length && !uploadVideo) return toast("请先添加 1 张以上图片或 1 个视频");
      if (busy) return;
      busy = true;
      submitBtn.disabled = true;
      submitBtn.textContent = "保存中…";
      renderUploadMediaArea();
      clear(feedbackSlot);
      try {
        let payload;
        if (uploadVideo) {
          renderProgressBox(25, `正在保存本地视频「${uploadVideo.file.name}」（${formatBytes(uploadVideo.file.size)}）…`, false);
          const vRes = await uploadBinaryFile("/api/viral/clip/video", uploadVideo.file);
          if (!vRes?.videoPath) throw new Error("视频保存失败，未返回本地路径");
          renderProgressBox(85, "正在写入本地爆款库…", false);
          payload = {
            title,
            summary,
            rawText: summary,
            platform: "other",
            contentType: "video",
            videoPath: vRes.videoPath,
            coverDataUrl: uploadVideo.coverDataUrl || "",
            durationSec: uploadVideo.durationSec || 0,
            ingestMode: "manual",
          };
        } else {
          const localImagePaths = [];
          const total = uploadImages.length;
          for (let i = 0; i < total; i++) {
            const pct = Math.max(12, Math.round(((i + 0.5) / total) * 80));
            renderProgressBox(pct, `正在保存第 ${i + 1} / ${total} 张图片…`, false);
            const iRes = await uploadBinaryFile("/api/viral/upload-image", uploadImages[i].file);
            if (!iRes?.path) throw new Error(`第 ${i + 1} 张图片保存失败`);
            localImagePaths.push(iRes.path);
          }
          renderProgressBox(92, "正在写入本地爆款库…", false);
          payload = {
            title,
            summary,
            rawText: summary,
            platform: "other",
            contentType: localImagePaths.length > 1 ? "gallery" : "note",
            localImagePaths,
            ingestMode: "manual",
          };
        }
        const res = await api("POST", "/api/viral", payload);
        busy = false;
        await loadVault();
        state.tab = "vault";
        updateHeader();
        renderBody();
        const liveItem = (res?.item?.id && state.vaultItems.find((v) => v.id === res.item.id)) || res?.item || null;
        toast(`✓ 已收录到「我的爆款库」${liveItem?.title ? `：${liveItem.title}` : ""}`);
        if (!stayBatchChk.checked && liveItem) {
          activeModalDeepFetchHook = null;
          closeModal();
          void openVaultDetailModal(liveItem);
          return;
        }
        titleIn.value = "";
        summaryIn.value = "";
        revokeUploadPreviews();
        renderUploadMediaArea();
        syncSubmitBtnState();
        if (liveItem) renderSavedCard(liveItem, !res?.merged);
        else clear(feedbackSlot);
        titleIn.focus();
      } catch (err) {
        busy = false;
        renderUploadMediaArea();
        syncSubmitBtnState();
        renderErrorBox(err?.message || "保存失败，请重试");
      }
    }

    function paintPlatformPills() {
      const detected = detectPlatformFromInput(urlIn.value);
      clear(platStrip);
      for (const p of SUPPORTED_PLATS) {
        platStrip.append(
          el("span", { class: "vr-ingest-plat-chip" + (detected === p.id ? " is-detected" : "") }, p.label)
        );
      }
      if (detected) {
        const meta = SUPPORTED_PLATS.find((x) => x.id === detected);
        detectHint.textContent = `✓ 已识别：${meta?.label || "网页"} · ${meta?.hint || ""}`;
        detectHint.classList.add("is-ready");
      } else {
        detectHint.textContent = "支持直接贴 App 分享文案（自动提取链接并展开短链）";
        detectHint.classList.remove("is-ready");
      }
      syncSubmitBtnState();
    }
    paintPlatformPills();

    const cancelFooterBtn = el("button", {
      type: "button",
      class: "btn",
      onClick: () => {
        activeModalDeepFetchHook = null;
        closeModal();
      },
    }, "关闭");

    function renderSavedCard(item, created) {
      clear(feedbackSlot);
      if (!item) return;
      const pInfo = platformInfo(item.platform);
      const coverSrc = item.coverPath ? localImg(item.coverPath, 240) : (item.coverUrl ? viralCoverImg(item.coverUrl) : "");
      const mChips = renderMetricChips(item.metrics);
      feedbackSlot.append(
        el("div", { class: "vr-ingest-result" },
          el("div", { class: "row", style: { gap: "12px", alignItems: "flex-start" } },
            coverSrc
              ? el("img", {
                  class: "vr-ingest-thumb",
                  src: coverSrc,
                  alt: "",
                  "data-local-fallback": "1",
                  onError: (ev) => { ev.currentTarget.style.display = "none"; },
                })
              : null,
            el("div", { class: "col", style: { gap: "5px", minWidth: 0, flex: "1" } },
              el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
                el("span", { class: "vr-saved-pill" }, created === false ? "✓ 已更新到爆款库" : "✓ 已自动收入爆款库"),
                el("span", { class: `vr-plat-badge is-${pInfo.tone}`, style: { position: "static" } }, pInfo.short),
                item.authorName ? el("span", { class: "muted", style: { fontSize: "12px" } }, `@${item.authorName}`) : null
              ),
              el("strong", { class: "vr-ingest-res-title" }, item.title || "未命名爆款"),
              mChips.length ? el("div", { class: "vr-metrics-row" }, ...mChips) : null
            )
          ),
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", marginTop: "10px" } },
            el("span", { class: "muted", style: { fontSize: "12px" } }, mode === "upload" ? "已清空表单，可继续上传下一条素材" : "已清空输入框，可直接粘贴下一条链接"),
            el("button", {
              type: "button",
              class: "btn btn-primary btn-sm",
              onClick: () => {
                activeModalDeepFetchHook = null;
                closeModal();
                void openVaultDetailModal(item);
              },
            }, "查看详情 / AI 拆解 →")
          )
        )
      );
    }

    function finishIngestSuccess(savedItem, created) {
      toast(`✓ 已抓取并收入「我的爆款库」${savedItem?.title ? `：${savedItem.title}` : ""}`);
      if (!stayBatchChk.checked && savedItem) {
        activeModalDeepFetchHook = null;
        closeModal();
        void openVaultDetailModal(savedItem);
        return;
      }
      urlIn.value = "";
      paintPlatformPills();
      if (savedItem) {
        renderSavedCard(savedItem, created);
      } else {
        clear(feedbackSlot);
      }
      urlIn.focus();
    }

    function renderProgressBox(pct, text, canCancel) {
      clear(feedbackSlot);
      feedbackSlot.append(
        el("div", { class: "vr-deep-cta" },
          el("div", { class: "vr-deep-cta-top" },
            el("div", { class: "vr-deep-cta-copy" },
              el("span", { class: "vr-deep-dot is-live" }),
              pct > 0 ? el("span", { class: "vr-deep-pct" }, `${pct}%`) : null,
              el("span", null, text || "正在抓取内容并写入本地爆款库…")
            ),
            canCancel && activeJobId
              ? el("button", {
                  type: "button",
                  class: "btn-link",
                  style: { fontSize: "12px", flexShrink: 0 },
                  onClick: async () => {
                    const jid = activeJobId;
                    activeJobId = "";
                    activePostId = "";
                    busy = false;
                    submitBtn.textContent = "⚡ 抓取并收录";
                    syncSubmitBtnState();
                    clear(feedbackSlot);
                    await cancelDeepFetchJob(jid);
                  },
                }, "取消")
              : null
          ),
          el("div", { class: "vr-deep-progress-track", role: "progressbar", "aria-valuemin": "0", "aria-valuemax": "100", "aria-valuenow": String(Math.max(8, pct)) },
            el("div", { class: "vr-deep-progress-fill", style: { width: `${Math.max(8, pct)}%` } })
          ),
          canCancel && !state.stats.workerOnline
            ? el("div", { class: "vr-clipper-guide-bar", style: { marginTop: "8px" } },
                el("span", { class: "vr-clipper-guide-text" },
                  "☝ 当前未检测到「Chrome 灵感捕手」插件上线，安装并开启后会自动完成抓取。"
                ),
                el("button", {
                  type: "button",
                  class: "btn btn-sm btn-primary vr-clipper-guide-cta",
                  onClick: () => openClipperSetupModal({}),
                }, "🧩 安装 / 配置插件 →")
              )
            : null
        )
      );
    }

    function renderErrorBox(msg) {
      clear(feedbackSlot);
      const isClipperErr = /扩展|捕手|插件|Chrome|离线|超时|未接单/i.test(String(msg || ""));
      feedbackSlot.append(
        el("div", { class: "vr-deep-cta is-warn" },
          el("div", { class: "vr-deep-cta-top" },
            el("div", { class: "vr-deep-cta-copy" },
              el("span", { class: "vr-deep-dot is-err" }),
              el("span", { style: { color: "var(--accent)" } }, msg || "抓取失败，请检查链接后重试")
            ),
            isClipperErr
              ? el("button", {
                  type: "button",
                  class: "btn btn-sm btn-primary",
                  onClick: () => openClipperSetupModal({}),
                }, "🧩 安装 / 配置 Chrome 灵感捕手 →")
              : null
          )
        )
      );
    }

    async function runIngest() {
      const raw = urlIn.value.trim();
      if (!raw) return toast("请先粘贴一条内容链接");
      if (busy) return;
      busy = true;
      activeJobId = "";
      activePostId = "";
      submitBtn.disabled = true;
      submitBtn.textContent = "抓取中…";
      renderProgressBox(18, "正在识别链接并自动抓取正文、配图与互动数据…", false);
      try {
        const res = await api("POST", "/api/viral/ingest-url", { url: raw });
        if (res?.mode === "async_deepfetch" && res?.job?.id) {
          activeJobId = res.job.id;
          activePostId = res.post?.id || res.job.postId || "";
          const pct = deepFetchPercent(res.job);
          renderProgressBox(pct, res.job.message || res.message || "已派发至 Chrome 灵感捕手自动抓取…", true);
          activeModalDeepFetchHook = async (ev) => {
            if (!feedbackSlot.isConnected) {
              activeModalDeepFetchHook = null;
              return;
            }
            const job = ev?.job;
            if (!job || (job.id !== activeJobId && job.postId !== activePostId)) return;
            if (ev?.action === "done" || job.status === "done") {
              activeModalDeepFetchHook = null;
              activeJobId = "";
              activePostId = "";
              busy = false;
              submitBtn.textContent = "⚡ 抓取并收录";
              syncSubmitBtnState();
              await loadVault();
              state.tab = "vault";
              updateHeader();
              renderBody();
              const savedId = ev?.post?.savedViralId || "";
              const found = (savedId && state.vaultItems.find((v) => v.id === savedId)) || state.vaultItems[0] || null;
              finishIngestSuccess(found, true);
            } else if (ev?.action === "error" || job.status === "error") {
              activeModalDeepFetchHook = null;
              activeJobId = "";
              activePostId = "";
              busy = false;
              submitBtn.textContent = "⚡ 重新抓取";
              syncSubmitBtnState();
              renderErrorBox(job.error || job.message || "抓取未完成，请重试");
            } else if (ev?.action === "canceled" || job.status === "canceled") {
              activeModalDeepFetchHook = null;
              activeJobId = "";
              activePostId = "";
              busy = false;
              submitBtn.textContent = "⚡ 抓取并收录";
              syncSubmitBtnState();
              clear(feedbackSlot);
            } else {
              renderProgressBox(deepFetchPercent(job), job.message || "Chrome 灵感捕手正在抓取完整图文与数据…", true);
            }
          };
          return;
        }

        // Direct synchronous save succeeded!
        busy = false;
        submitBtn.textContent = "⚡ 抓取并收录";
        syncSubmitBtnState();
        await loadVault();
        state.tab = "vault";
        updateHeader();
        renderBody();
        const liveItem = (res?.item?.id && state.vaultItems.find((v) => v.id === res.item.id)) || res?.item || null;
        finishIngestSuccess(liveItem, res?.created);
      } catch (err) {
        busy = false;
        submitBtn.textContent = "⚡ 重新抓取";
        syncSubmitBtnState();
        renderErrorBox(err?.message || "抓取失败，请检查链接是否有效");
      }
    }

    urlIn.addEventListener("input", paintPlatformPills);
    urlIn.addEventListener("keydown", (e) => {
      if (e.isComposing || e.keyCode === 229) return;
      if (e.key === "Enter" && !e.shiftKey) {
        e.preventDefault();
        void runIngest();
      }
    });

    const linkPane = el("div", { class: "col", style: { gap: "10px" } },
      urlIn,
      platStrip,
      detectHint
    );
    const uploadPane = el("div", { class: "col", style: { gap: "10px" } },
      el("div", { class: "vr-upload-field" },
        el("label", { class: "vr-upload-label" }, "标题", el("span", { class: "vr-req" }, "*")),
        titleIn
      ),
      el("div", { class: "vr-upload-field" },
        el("label", { class: "vr-upload-label" }, "简介（可选）"),
        summaryIn
      ),
      el("div", { class: "vr-upload-field" },
        el("label", { class: "vr-upload-label" }, "图片或视频", el("span", { class: "vr-req" }, "*")),
        fileInput,
        dropzoneEl,
        mediaPreviewSlot
      )
    );

    const linkTabBtn = el("button", {
      type: "button",
      role: "tab",
      class: "vr-ingest-tab",
      onClick: () => setMode("link"),
    }, "🔗 链接收录");
    const uploadTabBtn = el("button", {
      type: "button",
      role: "tab",
      class: "vr-ingest-tab",
      onClick: () => setMode("upload"),
    }, "📤 上传图片 / 视频");
    const ocrTabBtn = el("button", {
      type: "button",
      role: "tab",
      class: "vr-ingest-tab",
      title: "上传或粘贴平台截图，OCR 自动搜回原帖并收录",
      onClick: () => {
        if (busy) return;
        activeModalDeepFetchHook = null;
        closeModal();
        openScreenshotImportModal();
      },
    }, "📷 截图智能识别");

    function setMode(next) {
      if (busy) return;
      mode = next === "upload" ? "upload" : "link";
      linkTabBtn.classList.toggle("is-active", mode === "link");
      linkTabBtn.setAttribute("aria-selected", String(mode === "link"));
      uploadTabBtn.classList.toggle("is-active", mode === "upload");
      uploadTabBtn.setAttribute("aria-selected", String(mode === "upload"));
      linkPane.classList.toggle("hidden", mode !== "link");
      uploadPane.classList.toggle("hidden", mode !== "upload");
      clear(feedbackSlot);
      syncSubmitBtnState();
      setTimeout(() => (mode === "upload" ? titleIn : urlIn).focus(), 20);
    }

    titleIn.addEventListener("input", syncSubmitBtnState);
    fileInput.addEventListener("change", () => {
      if (fileInput.files?.length) acceptUploadFiles(fileInput.files);
      fileInput.value = "";
    });
    dropzoneEl.addEventListener("click", () => { if (!busy) fileInput.click(); });
    dropzoneEl.addEventListener("keydown", (e) => {
      if ((e.key === "Enter" || e.key === " ") && !busy) {
        e.preventDefault();
        fileInput.click();
      }
    });

    const onUploadDragEnter = (e) => {
      if (mode !== "upload" || busy) return;
      e.preventDefault();
      dragDepth++;
      dropzoneEl.classList.add("is-dragover");
    };
    const onUploadDragOver = (e) => {
      if (mode !== "upload" || busy) return;
      e.preventDefault();
      if (e.dataTransfer) e.dataTransfer.dropEffect = "copy";
    };
    const onUploadDragLeave = (e) => {
      if (mode !== "upload") return;
      e.preventDefault();
      dragDepth = Math.max(0, dragDepth - 1);
      if (dragDepth === 0) dropzoneEl.classList.remove("is-dragover");
    };
    const onUploadDrop = (e) => {
      if (mode !== "upload" || busy) return;
      e.preventDefault();
      dragDepth = 0;
      dropzoneEl.classList.remove("is-dragover");
      if (e.dataTransfer?.files?.length) acceptUploadFiles(e.dataTransfer.files);
    };
    uploadPane.addEventListener("dragenter", onUploadDragEnter);
    uploadPane.addEventListener("dragover", onUploadDragOver);
    uploadPane.addEventListener("dragleave", onUploadDragLeave);
    uploadPane.addEventListener("drop", onUploadDrop);

    const onModalPaste = (e) => {
      if (mode !== "upload" || busy || !uploadPane.isConnected) return;
      const items = Array.from(e.clipboardData?.items || []);
      const pastedFiles = items
        .filter((it) => it.kind === "file")
        .map((it) => it.getAsFile())
        .filter(Boolean);
      if (pastedFiles.length > 0) {
        e.preventDefault();
        acceptUploadFiles(pastedFiles);
      }
    };
    window.addEventListener("paste", onModalPaste);

    renderUploadMediaArea();
    setMode(mode);

    const body = el("div", { class: "col vr-ingest-modal-body" },
      el("div", { class: "vr-ingest-tabs", role: "tablist", "aria-label": "收录方式" }, linkTabBtn, uploadTabBtn, ocrTabBtn),
      linkPane,
      uploadPane,
      el("label", { class: "vr-ingest-batch-toggle" },
        stayBatchChk,
        el("span", null, "连续收录多条（完成后留在当前窗口继续收录，默认完成后直接打开详情）")
      ),
      feedbackSlot
    );

    showModal("爆款收录", body, [cancelFooterBtn, submitBtn], {
      className: "modal-works-dir-migrate modal-vr-ingest",
      onClose: () => {
        activeModalDeepFetchHook = null;
        window.removeEventListener("paste", onModalPaste);
        revokeUploadPreviews();
      },
    });
  }

  // Initial load: hydrate warm cache/snapshot immediately, then refresh all endpoints in parallel (#949).
  if (cachedOverview) {
    state.accounts = Array.isArray(cachedOverview.accounts) ? cachedOverview.accounts : [];
    if (Array.isArray(cachedOverview.deepFetchJobs)) state.deepFetchJobs = cachedOverview.deepFetchJobs;
    if (cachedOverview.settings) state.settings = cachedOverview.settings;
    if (cachedOverview.stats) state.stats = cachedOverview.stats;
    if (state.radarAccountId && !state.accounts.some((a) => a.id === state.radarAccountId)) {
      state.radarAccountId = "";
    }
  }
  let hasWarmRadarPosts = false;
  if (state.tab === "radar") {
    const firstPageKey = buildRadarPostsQuery(0);
    const snapPosts = viralSnap.radarPosts;
    if (snapPosts && snapPosts.key === firstPageKey && Array.isArray(snapPosts.posts) && snapPosts.posts.length > 0) {
      state.radarLoaded = true;
      state.radarPosts = snapPosts.posts;
      state.radarTotal = Number(snapPosts.total) || snapPosts.posts.length;
      state.radarHasMore = Boolean(snapPosts.hasMore);
      state.radarPlatformCounts = snapPosts.platformCounts || {};
      state.radarGroupCounts = snapPosts.groupCounts || {};
      state.radarAccountCounts = snapPosts.accountCounts || {};
      state.radarUnreadTotal = Number(snapPosts.unreadTotal) || 0;
      state.radarOutlierTotal = Number(snapPosts.outlierTotal) || 0;
      state.radarRisingTotal = Number(snapPosts.risingTotal) || 0;
      state.radarIgnoredTotal = Number(snapPosts.ignoredTotal) || 0;
      hasWarmRadarPosts = true;
    }
  }
  let hasWarmVault = false;
  if (state.tab === "vault" && typeof getCachedApi === "function") {
    const vqs = new URLSearchParams();
    if (state.vaultPlatform && state.vaultPlatform !== "all") vqs.set("platform", state.vaultPlatform);
    if (state.vaultFavoriteOnly) vqs.set("favorite", "1");
    if (state.vaultFolder) vqs.set("folder", state.vaultFolder);
    if (state.vaultDigestStatus) vqs.set("digestStatus", state.vaultDigestStatus);
    if (state.vaultContentType) vqs.set("contentType", state.vaultContentType);
    if (state.vaultHasTranscript) vqs.set("hasTranscript", "1");
    if (state.vaultAnalyzed) vqs.set("analyzed", "1");
    if (state.vaultSort && state.vaultSort !== "latest") vqs.set("sort", state.vaultSort);
    if (state.vaultQ.trim()) vqs.set("q", state.vaultQ.trim());
    vqs.set("offset", "0");
    vqs.set("limit", String(state.vaultOnlyRecent ? 200 : VAULT_BATCH_SIZE));
    const cachedVault = getCachedApi(`/api/viral?${vqs.toString()}`);
    if (cachedVault && Array.isArray(cachedVault.items) && cachedVault.items.length > 0) {
      state.vaultItems = cachedVault.items;
      state.vaultFolders = Array.isArray(cachedVault.folders) ? cachedVault.folders : [];
      state.vaultFolderCounts = cachedVault.folderCounts || {};
      state.vaultDigestStats = cachedVault.digestStats || {};
      state.vaultTotal = Number(cachedVault.total ?? cachedVault.items.length) || 0;
      state.vaultFilteredTotal = Number(cachedVault.filteredTotal ?? cachedVault.total ?? cachedVault.items.length) || 0;
      state.vaultPlatformCounts = cachedVault.platformCounts || {};
      state.vaultHasMore = state.vaultOnlyRecent ? false : Boolean(cachedVault.hasMore);
      hasWarmVault = true;
    }
  }
  if (!deferInitialBody) {
    updateHeader();
    if (hasWarmRadarPosts || hasWarmVault || (state.tab !== "radar" && state.tab !== "vault")) {
      renderBody();
    }
  } else {
    clear(bodyEl);
    bodyEl.appendChild(el("div", {
      class: "muted",
      role: "status",
      "aria-live": "polite",
      style: { padding: "24px 4px", fontSize: "13px" },
    }, "正在准备爆款视图…"));
  }

  const overviewTask = loadRadarOverview();
  const initTasks = [overviewTask, loadVault(), refreshViralCloudStatus()];
  if (deferInitialBody) {
    await overviewTask;
    if (!viewWrap.isConnected) return;
    if (!autoTabDecided && !state.tabExplicit) {
      autoTabDecided = true;
    }
    updateHeader();
    renderBody();
    if (state.tab === "radar" && !state.radarLoaded && !state.radarLoading) {
      void resetAndLoadRadarPosts();
    }
    await Promise.all(initTasks);
    if (!viewWrap.isConnected) return;
    updateHeader();
  } else {
    if (state.tab === "radar") {
      initTasks.push(resetAndLoadRadarPosts({ preserveExisting: hasWarmRadarPosts }));
    }
    await Promise.all(initTasks);
    if (!viewWrap.isConnected) return;
    updateHeader();
    if (state.tab !== "radar") {
      renderBody();
    }
  }
  saveCurrentViewState(false);

  // Restore previous scroll position AFTER app.js commitPane() removes .is-staging & resets scrollTop (#561).
  if (initialScrollTop > 0) {
    let tries = 0;
    const restoreScroll = () => {
      if (!root.isConnected) return;
      if (root.classList.contains("is-staging")) {
        if (++tries < 40) requestAnimationFrame(restoreScroll);
        return;
      }
      const sh = getScrollHost();
      if (sh) sh.scrollTop = initialScrollTop;
      setTimeout(() => {
        if (!root.isConnected || root.classList.contains("is-staging")) return;
        const s2 = getScrollHost();
        if (s2 && Math.abs(s2.scrollTop - initialScrollTop) > 4) s2.scrollTop = initialScrollTop;
      }, 160);
    };
    requestAnimationFrame(restoreScroll);
  }
}
