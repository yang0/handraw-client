import { api, el, clear, inkFeedback, localImg, pulseAnchor, toast, showModal, showStackedModal, closeModal, onEvent, copyText } from "../api.js";
import { getAllTypesetThemes, loadTypesetConfig, saveTypesetConfig } from "./article-typeset.js";

const PLATFORM_DEFS = [
  {
    id: "handraw_web",
    name: "手绘风社区",
    icon: "🎨",
    badge: "官方 API 直发 · 免插件",
    needsExtension: false,
    authKey: "handraw_web",
  },
  {
    id: "weixin",
    name: "微信公众号",
    icon: "💬",
    badge: "存入草稿箱",
    needsExtension: true,
    authKey: "weixin",
    loginUrl: "https://mp.weixin.qq.com/",
  },
  {
    id: "xiaohongshu",
    name: "小红书图文",
    icon: "📕",
    badge: "存入草稿箱",
    needsExtension: true,
    authKey: "xiaohongshu",
    loginUrl: "https://creator.xiaohongshu.com/login",
  },
  {
    id: "douyin",
    name: "抖音图文",
    icon: "🎵",
    badge: "待发编辑页",
    needsExtension: true,
    authKey: "douyin",
    loginUrl: "https://creator.douyin.com/",
  },
  {
    id: "x_article",
    name: "X Articles 长文",
    icon: "✍️",
    badge: "存入草稿箱",
    needsExtension: true,
    authKey: "x",
    loginUrl: "https://x.com/compose/articles",
  },
  {
    id: "x_post",
    name: "X 图文推文",
    icon: "🐦",
    badge: "存入草稿箱 · ≤4图",
    needsExtension: true,
    authKey: "x",
    loginUrl: "https://x.com/compose/post",
  },
  {
    id: "toutiao",
    name: "今日头条",
    icon: "📰",
    badge: "存入草稿箱",
    needsExtension: true,
    authKey: "toutiao",
    loginUrl: "https://mp.toutiao.com/auth/page/login",
  },
  {
    id: "zhihu",
    name: "知乎专栏",
    icon: "💡",
    badge: "存入草稿箱",
    needsExtension: true,
    authKey: "zhihu",
    loginUrl: "https://www.zhihu.com/signin",
  },
  {
    id: "baijiahao",
    name: "百家号",
    icon: "🐾",
    badge: "存入草稿箱",
    needsExtension: true,
    authKey: "baijiahao",
    loginUrl: "https://baijiahao.baidu.com/builder/theme/bjh/login",
  },
];

const DEFAULT_HANDRAW_BOARDS = [
  { id: "showcase", label: "杂七杂八" },
  { id: "prompts", label: "贴图与提示词" },
  { id: "windvane", label: "风向标" },
  { id: "experience", label: "官方指南" },
];

const PUBLISH_BOARD_STORAGE_KEY = "handraw_publish_board_v1";
const PUBLISH_WX_AUTHOR_STORAGE_KEY = "handraw_publish_weixin_author_v1";
const PUBLISH_WX_LAYOUT_STORAGE_KEY = "handraw_publish_weixin_layout_v1";
const PUBLISH_WX_ADV_STORAGE_KEY = "handraw_publish_weixin_adv_v1";
const PUBLISH_WX_DRAFT_MAP_KEY = "handraw_publish_weixin_draft_map_v1";

function loadSavedWeixinAdv() {
  try {
    const raw = JSON.parse(window.localStorage?.getItem(PUBLISH_WX_ADV_STORAGE_KEY) || "null");
    if (raw && typeof raw === "object") {
      return {
        needOpenComment: raw.needOpenComment !== false,
        onlyFansCanComment: Boolean(raw.onlyFansCanComment),
        showCoverPic: Boolean(raw.showCoverPic),
        sourceUrl: String(raw.sourceUrl || ""),
      };
    }
  } catch {}
  return { needOpenComment: true, onlyFansCanComment: false, showCoverPic: false, sourceUrl: "" };
}
function saveWeixinAdv(val) {
  try { window.localStorage?.setItem(PUBLISH_WX_ADV_STORAGE_KEY, JSON.stringify(val || {})); } catch {}
}
function loadSavedWeixinDraft(scopeKey, accountKey, articleType = "news") {
  if (!scopeKey) return null;
  const type = String(articleType || "news");
  try {
    const map = JSON.parse(window.localStorage?.getItem(PUBLISH_WX_DRAFT_MAP_KEY) || "null");
    if (!map || typeof map !== "object") return null;
    const typedKey = `${scopeKey}::${accountKey || "default"}::${type}`;
    const typedHit = map[typedKey] || (accountKey ? null : map[`${scopeKey}::default::${type}`]);
    if (typedHit && typedHit.draftId && (!typedHit.articleType || typedHit.articleType === type)) {
      return typedHit;
    }
    if (type === "news") {
      const legacyKey = `${scopeKey}::${accountKey || "default"}`;
      const legacyHit = map[legacyKey] || (accountKey ? null : map[`${scopeKey}::default`]);
      if (legacyHit && legacyHit.draftId && (!legacyHit.articleType || legacyHit.articleType === "news")) {
        return legacyHit;
      }
    }
    return null;
  } catch {
    return null;
  }
}
function saveWeixinDraftRecord(scopeKey, accountKey, rec) {
  if (!scopeKey || !rec?.draftId) return;
  try {
    const map = JSON.parse(window.localStorage?.getItem(PUBLISH_WX_DRAFT_MAP_KEY) || "null") || {};
    const type = String(rec.articleType || "news");
    const key = `${scopeKey}::${accountKey || "default"}::${type}`;
    map[key] = {
      draftId: String(rec.draftId),
      articleType: type,
      updatedAt: new Date().toISOString(),
    };
    const entries = Object.entries(map)
      .sort((a, b) => String(b[1]?.updatedAt || "").localeCompare(String(a[1]?.updatedAt || "")))
      .slice(0, 80);
    window.localStorage?.setItem(PUBLISH_WX_DRAFT_MAP_KEY, JSON.stringify(Object.fromEntries(entries)));
  } catch {}
}

function loadSavedWeixinAuthor() {
  try { return String(window.localStorage?.getItem(PUBLISH_WX_AUTHOR_STORAGE_KEY) || "").trim(); } catch { return ""; }
}
function saveWeixinAuthor(val) {
  try { window.localStorage?.setItem(PUBLISH_WX_AUTHOR_STORAGE_KEY, String(val || "").trim()); } catch {}
}
function loadSavedWeixinLayout() {
  try { return String(window.localStorage?.getItem(PUBLISH_WX_LAYOUT_STORAGE_KEY) || "").trim(); } catch { return ""; }
}
function saveWeixinLayout(val) {
  try { window.localStorage?.setItem(PUBLISH_WX_LAYOUT_STORAGE_KEY, String(val || "").trim()); } catch {}
}

function publishTargetsStorageKey(source) {
  const bucket = source === "post" || source === "canvas_xhs" ? "post" : (source || "article");
  return `handraw_publish_targets_v1:${bucket}`;
}

function loadSavedPublishTargets(source, visibleIds, fallbackTargets) {
  try {
    const raw = window.localStorage?.getItem(publishTargetsStorageKey(source));
    if (raw) {
      const parsed = JSON.parse(raw);
      if (Array.isArray(parsed)) {
        const valid = parsed.filter((id) => typeof id === "string" && visibleIds.has(id));
        if (valid.length > 0) return valid;
      }
    }
  } catch {}
  return (fallbackTargets || []).filter((id) => visibleIds.has(id));
}

function savePublishTargets(source, selectedSet) {
  try {
    window.localStorage?.setItem(
      publishTargetsStorageKey(source),
      JSON.stringify(Array.from(selectedSet))
    );
  } catch {}
}

function loadSavedHandrawBoard(fallbackId) {
  try {
    const saved = window.localStorage?.getItem(PUBLISH_BOARD_STORAGE_KEY);
    if (saved && saved.trim()) return saved.trim();
  } catch {}
  return fallbackId;
}

function saveHandrawBoard(boardId) {
  try {
    if (boardId) window.localStorage?.setItem(PUBLISH_BOARD_STORAGE_KEY, String(boardId));
  } catch {}
}

function openExternalURL(url) {
  if (!url) return;
  api("POST", "/api/open", { url }).catch(() => window.open(url, "_blank", "noopener"));
}

export const WX_KEEPALIVE_MIN_EXT_VERSION = "1.0.28";

export function isPublisherVersionOlder(ver, minVer = WX_KEEPALIVE_MIN_EXT_VERSION) {
  const clean = String(ver || "").trim().replace(/^v/i, "");
  if (!clean) return false;
  const a = clean.split(".").map((n) => parseInt(n, 10) || 0);
  const b = String(minVer || "").trim().replace(/^v/i, "").split(".").map((n) => parseInt(n, 10) || 0);
  const len = Math.max(a.length, b.length);
  for (let i = 0; i < len; i++) {
    const av = a[i] || 0;
    const bv = b[i] || 0;
    if (av !== bv) return av < bv;
  }
  return false;
}

function pad2Num(n) {
  return String(n).padStart(2, "0");
}

function formatMonthDayTime(ms) {
  const d = new Date(ms);
  return `${pad2Num(d.getMonth() + 1)}-${pad2Num(d.getDate())} ${pad2Num(d.getHours())}:${pad2Num(d.getMinutes())}`;
}

function formatClockTime(ms) {
  const d = new Date(ms);
  const now = new Date();
  const sameDay = d.getFullYear() === now.getFullYear()
    && d.getMonth() === now.getMonth()
    && d.getDate() === now.getDate();
  return sameDay
    ? `${pad2Num(d.getHours())}:${pad2Num(d.getMinutes())}`
    : formatMonthDayTime(ms);
}

export function formatWxKeepAliveValidity(estimatedExpireAt, nowMs = Date.now(), expireSource = "") {
  if (!estimatedExpireAt) return "";
  const expMs = Date.parse(String(estimatedExpireAt));
  if (!Number.isFinite(expMs)) return "";
  const diffMs = expMs - nowMs;
  if (diffMs <= 0) return "登录态可能已过期，建议重新扫码";
  const timeStr = formatMonthDayTime(expMs);
  const sourceLabel = expireSource === "cookie"
    ? " · 实际Cookie到期"
    : (expireSource === "estimate" ? " · 按72h估算" : "");
  if (diffMs < 3600000) {
    const mins = Math.max(1, Math.round(diffMs / 60000));
    return `剩余约 ${mins} 分钟（至 ${timeStr}${sourceLabel}）`;
  }
  const hrs = Math.max(1, Math.round(diffMs / 3600000));
  return `剩余约 ${hrs} 小时（至 ${timeStr}${sourceLabel}）`;
}

const WX_BAIT_KEYWORDS = [
  "点赞", "关注", "转发", "评论区", "留言区",
  "扣1", "扣 1", "领资料", "免费领取", "在看",
  "求赞", "三连", "私信领",
];

// Exclude benign editorial phrases without JS RegExp lookbehinds (HP-009).
const WX_BAIT_EXCLUSIONS = {
  关注: ["值得关注", "重点关注", "备受关注", "引起关注", "引发关注", "密切关注", "持续关注"],
  在看: ["正在看", "都在看", "在看书", "在看视频", "在看电视"],
};

function containsWxBaitKeyword(text, kw) {
  const s = String(text || "");
  if (!s) return false;
  const skips = WX_BAIT_EXCLUSIONS[kw];
  let idx = s.indexOf(kw);
  while (idx !== -1) {
    let excluded = false;
    if (skips) {
      for (const phrase of skips) {
        const offset = phrase.indexOf(kw);
        if (offset >= 0) {
          const start = idx - offset;
          if (start >= 0 && s.slice(start, start + phrase.length) === phrase) {
            excluded = true;
            break;
          }
        }
      }
    }
    if (!excluded) return true;
    idx = s.indexOf(kw, idx + kw.length);
  }
  return false;
}

function stripTrailingClosers(text) {
  return String(text || "").replace(/[\s"'”’」』】）)》\]]+$/g, "");
}

function endsWithQuestionMark(text) {
  const s = stripTrailingClosers(text);
  return s.endsWith("?") || s.endsWith("？");
}

function extractLastContentLine(text) {
  const lines = String(text || "").split(/\r?\n/);
  for (let i = lines.length - 1; i >= 0; i--) {
    const line = lines[i].trim();
    if (!line) continue;
    if (/^!\[[^\]]*\]\([^)]+\)$/.test(line)) continue;
    if (/^(-{3,}|\*{3,}|_{3,})$/.test(line)) continue;
    return line;
  }
  return "";
}

export function lintWeixinCompliance({ title = "", content = "", targets = [] } = {}) {
  const list = Array.isArray(targets) ? targets : Array.from(targets || []);
  const active = list.some((t) => t === "weixin" || t === "weixin_newspic");
  if (!active) {
    return {
      active: false,
      clean: true,
      questionTitle: false,
      questionEnding: false,
      baitKeywords: [],
      baitInTitle: false,
      baitInClosing: false,
      items: [],
    };
  }

  const cleanTitle = String(title || "").trim();
  const cleanBody = String(content || "").trim();
  const lastLine = extractLastContentLine(cleanBody);
  const questionTitle = Boolean(cleanTitle) && endsWithQuestionMark(cleanTitle);
  const questionEnding = Boolean(lastLine) && endsWithQuestionMark(lastLine);

  const closingBody = cleanBody.length > 200 ? cleanBody.slice(cleanBody.length - 200) : cleanBody;
  const baitKeywords = [];
  let baitInTitle = false;
  let baitInClosing = false;
  for (const kw of WX_BAIT_KEYWORDS) {
    const inTitle = containsWxBaitKeyword(cleanTitle, kw);
    const inBody = containsWxBaitKeyword(cleanBody, kw);
    if (inTitle || inBody) {
      baitKeywords.push(kw);
      if (inTitle) baitInTitle = true;
      if (containsWxBaitKeyword(closingBody, kw)) baitInClosing = true;
    }
  }

  const items = [
    {
      level: "info",
      code: "wx_ai_label",
      message: "发布至公众号草稿后，建议在后台手动勾选「内容由 AI 生成」声明，符合平台规则与 GB 45438-2025。",
    },
  ];

  if (questionTitle || questionEnding) {
    const parts = [];
    if (questionTitle) parts.push("标题");
    if (questionEnding) parts.push("结尾");
    items.push({
      level: "warn",
      code: "wx_question_tone",
      message: `检测到${parts.join("和")}以问号结尾：近期多位创作者实测问句标题/结尾易触发隐形限流，建议改用陈述句。`,
    });
  }

  if (baitKeywords.length > 0) {
    const pos = [];
    if (baitInTitle) pos.push("标题");
    if (baitInClosing) pos.push("结尾 200 字内");
    const posNote = pos.length > 0 ? `（出现在${pos.join("、")}）` : "";
    items.push({
      level: "warn",
      code: "wx_bait_phrases",
      message: `检测到常见诱导互动词：${baitKeywords.join("、")}${posNote}，建议按需精简以降低限流风险（不阻断发布）。`,
    });
  }

  const clean = !questionTitle && !questionEnding && baitKeywords.length === 0;
  if (clean) {
    items.push({
      level: "ok",
      code: "wx_lint_clean",
      message: "未检测到问句标题/结尾或常见诱导互动词",
    });
  }

  return {
    active: true,
    clean,
    questionTitle,
    questionEnding,
    baitKeywords,
    baitInTitle,
    baitInClosing,
    items,
  };
}

export function formatWxKeepAliveHeartbeat(lastHeartbeatAt, nowMs = Date.now()) {
  if (!lastHeartbeatAt) return "";
  const ts = Date.parse(String(lastHeartbeatAt));
  if (!Number.isFinite(ts)) return "";
  const diffMs = Math.max(0, nowMs - ts);
  const clock = formatClockTime(ts);
  if (diffMs < 60000) return `上次心跳 刚刚（${clock}）`;
  if (diffMs < 3600000) {
    const mins = Math.floor(diffMs / 60000);
    return `上次心跳 ${clock}（${mins} 分钟前）`;
  }
  if (diffMs < 86400000) {
    const hrs = Math.floor(diffMs / 3600000);
    return `上次心跳 ${clock}（${hrs} 小时前）`;
  }
  return `上次心跳 ${formatMonthDayTime(ts)}`;
}

const PUB_RECENT_DISCONNECT_WINDOW_MS = 5 * 60 * 1000;
const PUB_TRANSIENT_DISCONNECT_HINT = "扩展刚刚断开，正在等待自动重连（可点击刷新重试；若持续未恢复请检查浏览器扩展是否仍在运行）";
const PUB_PREVIOUSLY_CONNECTED_DISCONNECT_HINT = "扩展已断开，请确认浏览器扩展正在运行（可点击刷新重试）";

export function isPublisherTransientDisconnect(pubStatus, nowMs = Date.now()) {
  if (!pubStatus || pubStatus.connected) return false;
  for (const raw of [pubStatus.lastDisconnectedAt, pubStatus.lastSeenAt]) {
    if (!raw) continue;
    const ts = Date.parse(String(raw));
    if (Number.isFinite(ts) && ts <= nowMs + 60000 && (nowMs - ts) <= PUB_RECENT_DISCONNECT_WINDOW_MS) {
      return true;
    }
  }
  return false;
}

export function describeWeixinKeepAlive(pubStatus, { compact = false } = {}) {
  const connected = Boolean(pubStatus?.connected);
  const extVer = String(pubStatus?.extensionVersion || "").trim();
  const ka = pubStatus?.weixinKeepAlive && typeof pubStatus.weixinKeepAlive === "object"
    ? pubStatus.weixinKeepAlive
    : null;
  const fallbackAccount = String(pubStatus?.platforms?.weixin?.username || "").trim();
  const accountName = String(ka?.accountName || fallbackAccount || "").trim();
  const outdated = connected && !ka && isPublisherVersionOlder(extVer, WX_KEEPALIVE_MIN_EXT_VERSION);

  if (!connected) {
    const transient = isPublisherTransientDisconnect(pubStatus);
    const wasEverConnected = Boolean(pubStatus?.everConnected);
    return {
      connected: false,
      outdated: false,
      hasData: false,
      status: "offline",
      badge: transient ? "扩展暂断开" : (wasEverConnected ? "扩展已断开" : "扩展未连接"),
      tone: transient ? "warn" : "muted",
      accountName: "",
      primaryText: transient
        ? (compact ? "扩展刚刚断开，正在等待自动重连" : PUB_TRANSIENT_DISCONNECT_HINT)
        : (wasEverConnected
            ? (compact ? "扩展已断开，请确认浏览器扩展正在运行" : PUB_PREVIOUSLY_CONNECTED_DISCONNECT_HINT)
            : (compact
                ? "连接发布助手后可保活与手动续期（最长约 72h）"
                : "连接浏览器发布助手扩展后，可检测并手动续期公众号登录态（预计最长 72h，关闭浏览器或无免扫码权限时会提前失效）")),
      heartbeatText: "",
      lastError: "",
      enabled: ka ? Boolean(ka.enabled) : true,
      autoRenew: ka ? Boolean(ka.autoRenew) : true,
      intervalMinutes: Number(ka?.intervalMinutes) || 15,
    };
  }

  if (outdated) {
    return {
      connected: true,
      outdated: true,
      hasData: false,
      status: "outdated",
      badge: "需刷新扩展",
      tone: "warn",
      accountName,
      primaryText: compact
        ? `扩展 v${extVer} 较旧，请刷新至 v${WX_KEEPALIVE_MIN_EXT_VERSION}+`
        : `当前发布助手为 v${extVer}，请点击「一键打开扩展目录」并在浏览器扩展页点击刷新（↻）升级至 v${WX_KEEPALIVE_MIN_EXT_VERSION}+`,
      heartbeatText: "",
      lastError: "",
      enabled: false,
      autoRenew: false,
      intervalMinutes: 15,
    };
  }

  if (!ka) {
    return {
      connected: true,
      outdated: false,
      hasData: false,
      status: "idle",
      badge: "待同步",
      tone: "muted",
      accountName,
      primaryText: compact
        ? "点击「立即续期」同步保活状态"
        : "发布助手已连接，点击「立即续期」同步公众号保活状态",
      heartbeatText: "",
      lastError: "",
      enabled: true,
      autoRenew: true,
      intervalMinutes: 15,
    };
  }

  const enabled = ka.enabled !== false;
  const autoRenew = ka.autoRenew !== false;
  const intervalMinutes = Number(ka.intervalMinutes) || 15;
  const rawStatus = !enabled ? "disabled" : String(ka.status || "idle");
  const validityText = formatWxKeepAliveValidity(ka.estimatedExpireAt, Date.now(), ka.expireSource || "");
  const heartbeatText = formatWxKeepAliveHeartbeat(ka.lastHeartbeatAt);
  const lastMsg = String(ka.lastMessage || "").trim();
  const lastErr = String(ka.lastError || "").trim();

  let badge = "保活中";
  let tone = "ok";
  let primaryText = validityText || lastMsg;

  switch (rawStatus) {
    case "renewed":
      badge = "已续期";
      tone = "ok";
      primaryText = validityText || lastMsg || "已完成免扫码续期（关闭浏览器或 Cookie 提前失效时需重新扫码）";
      break;
    case "active":
      badge = "保活中";
      tone = "ok";
      primaryText = validityText || lastMsg || `每 ${intervalMinutes} 分钟心跳检测并每日自动续期`;
      break;
    case "heartbeat_only":
      badge = "仅心跳";
      tone = ka.switchPermit === false ? "warn" : "ok";
      primaryText = validityText || lastMsg || (ka.switchPermit === false
        ? "当前公众号暂不支持免扫码续期（仅保持心跳，浏览器关闭或满约 72h 后需重新扫码）"
        : `每 ${intervalMinutes} 分钟心跳保活中（未开启每日自动续期）`);
      break;
    case "deferred_open_tab":
      badge = compact ? "编辑页延迟" : "编辑页保护延迟";
      tone = "warn";
      primaryText = validityText || lastMsg || "检测到公众号编辑页打开，本次仅做心跳保活，关闭编辑页后将自动续期";
      break;
    case "logged_out":
      badge = compact ? "需重新扫码" : "登录已失效";
      tone = "err";
      primaryText = compact
        ? "需前往 mp.weixin.qq.com 重新扫码"
        : (lastMsg || "公众号登录已失效，请前往 mp.weixin.qq.com 重新扫码登录");
      break;
    case "disabled":
      badge = "未开启";
      tone = "muted";
      primaryText = compact
        ? "未开启保活"
        : "已暂停后台保活，开启后将自动维持公众号登录态";
      break;
    case "error":
      badge = "保活异常";
      tone = "err";
      primaryText = lastErr || lastMsg || "保活请求异常，请点击「立即续期」重试";
      break;
    default:
      badge = "待保活";
      tone = "muted";
      primaryText = validityText || lastMsg || "等待首次心跳检测，可点击「立即续期」立即执行";
      break;
  }

  return {
    connected: true,
    outdated: false,
    hasData: true,
    status: rawStatus,
    badge,
    tone,
    accountName,
    primaryText,
    heartbeatText,
    lastError: lastErr,
    enabled,
    autoRenew,
    intervalMinutes,
  };
}

export function formatWxKeepAliveActionError(err, pubStatus) {
  const raw = String(err?.message || err || "").trim();
  const extVer = String(pubStatus?.extensionVersion || "").trim();
  if (!pubStatus?.connected) {
    if (raw) return raw;
    if (isPublisherTransientDisconnect(pubStatus)) return PUB_TRANSIENT_DISCONNECT_HINT;
    if (pubStatus?.everConnected) return PUB_PREVIOUSLY_CONNECTED_DISCONNECT_HINT;
    return "发布助手扩展未连接，请先在 Chrome / Edge 中打开并配对「手绘风多平台发布助手」";
  }
  if (isPublisherVersionOlder(extVer, WX_KEEPALIVE_MIN_EXT_VERSION)) {
    return `当前发布助手为 v${extVer}，请在浏览器扩展页刷新加载最新 handraw-publisher（v${WX_KEEPALIVE_MIN_EXT_VERSION}+）后再试`;
  }
  if (/timeout|timed out|超时|unsupported|unknown/i.test(raw)) {
    return `${raw || "保活指令响应超时"} — 请在 chrome://extensions 点击「手绘风多平台发布助手」的刷新图标（↻）`;
  }
  return raw || "操作公众号保活失败，请确认发布助手扩展已连接并升级至最新版本";
}

function createPublisherGuidePanel({ getInfo, onInfoUpdate, onCollapse = null, showHeader = true }) {
  const dirCode = el("code", { class: "mono pub-guide-path" }, "extensions/handraw-publisher");
  const copyDirBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    onClick: async () => {
      const dir = getInfo()?.publisherExtensionDir || "";
      if (!dir) return toast("暂未获取到扩展目录路径");
      toast((await copyText(dir)) ? "已复制扩展目录路径" : "复制失败");
    },
  }, "📋 复制路径");

  const openDirBtn = el("button", {
    type: "button",
    class: "btn btn-sm btn-primary",
    onClick: async () => {
      openDirBtn.disabled = true;
      try {
        const r = await api("POST", "/api/settings/publisher/prepare", { openFolder: true });
        if (r) {
          onInfoUpdate?.({
            publisherExtensionDir: r.publisherExtensionDir || getInfo()?.publisherExtensionDir,
            publisherExtensionExists: r.publisherExtensionExists !== false,
            publishToken: r.publishToken || getInfo()?.publishToken,
            publishEndpoint: r.publishEndpoint || getInfo()?.publishEndpoint,
          });
          sync();
        }
        if (r?.publisherExtensionDir) await copyText(r.publisherExtensionDir);
        toast(r?.opened
          ? "已打开扩展目录并复制路径：直接拖进浏览器扩展页即可（免填 Token）"
          : "扩展已释放并自动配对，已复制目录路径");
      } catch (e) {
        toast(e?.message || "准备扩展目录失败");
      } finally {
        openDirBtn.disabled = false;
      }
    },
  }, "📂 一键准备并打开扩展目录");

  const epCode = el("code", { class: "mono muted pub-guide-path" }, "http://127.0.0.1:18520");
  const tokenCode = el("code", { class: "mono muted pub-guide-path" }, "自动读取中…");

  const sync = () => {
    const cur = getInfo() || {};
    const dir = cur.publisherExtensionDir || "extensions/handraw-publisher";
    dirCode.textContent = dir;
    copyDirBtn.disabled = !cur.publisherExtensionDir;
    epCode.textContent = cur.publishEndpoint || "http://127.0.0.1:18520";
    tokenCode.textContent = cur.publishToken || "尚未生成（点上方准备按钮自动生成）";
  };

  const makeCopyUrlBtn = (label, url) => el("button", {
    type: "button",
    class: "btn btn-sm",
    onClick: async () => toast((await copyText(url)) ? `已复制 ${url}，粘贴到浏览器地址栏回车即可` : "复制失败"),
  }, label);

  const stepsEl = el("ol", { class: "pub-guide-steps" },
    el("li", { class: "pub-guide-step" },
      el("span", { class: "pub-guide-num", "aria-hidden": "true" }, "1"),
      el("div", { class: "pub-guide-step-body" },
        el("div", { class: "pub-guide-step-title" }, "打开内置扩展文件夹（已自动写入配对 Token，无需手动填写）"),
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", marginTop: "6px" } },
          openDirBtn,
          copyDirBtn
        ),
        dirCode
      )
    ),
    el("li", { class: "pub-guide-step" },
      el("span", { class: "pub-guide-num", "aria-hidden": "true" }, "2"),
      el("div", { class: "pub-guide-step-body" },
        el("div", { class: "pub-guide-step-title" },
          "在 Chrome / Edge 地址栏打开扩展管理页，开启右上角 ",
          el("strong", null, "「开发者模式」")
        ),
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", marginTop: "6px" } },
          makeCopyUrlBtn("📋 复制 chrome://extensions", "chrome://extensions"),
          makeCopyUrlBtn("📋 复制 edge://extensions", "edge://extensions")
        ),
        el("div", { class: "muted", style: { fontSize: "11.5px", marginTop: "4px", lineHeight: "1.5" } },
          "微信内置浏览器不支持扩展，请使用 Chrome 或 Edge。"
        )
      )
    ),
    el("li", { class: "pub-guide-step" },
      el("span", { class: "pub-guide-num", "aria-hidden": "true" }, "3"),
      el("div", { class: "pub-guide-step-body" },
        el("div", { class: "pub-guide-step-title" },
          "把打开的 ", el("code", { class: "mono" }, "handraw-publisher"), " 文件夹直接拖进扩展页（或点 ",
          el("strong", null, "「加载已解压的扩展程序」"), " 选择该目录）"
        ),
        el("div", { class: "muted", style: { fontSize: "11.5px", marginTop: "3px", lineHeight: "1.5" } },
          "装好后会自动连上客户端并实时变绿（无需重启客户端）。更新后无需重装，在 Chrome 扩展页点 ↻ 刷新即可。同步前请在浏览器保持公众号 / X / 小红书 / 抖音网页版处于登录状态。"
        )
      )
    )
  );

  const advDetails = el("details", { class: "pub-guide-adv" },
    el("summary", null, "高级：查看或重置本地桥接与配对 Token"),
    el("div", { class: "col", style: { gap: "8px", marginTop: "8px" } },
      el("div", { class: "row", style: { justifyContent: "space-between", flexWrap: "wrap", gap: "6px" } },
        el("span", { class: "muted", style: { fontSize: "11.5px" } }, "本地桥接地址（已自动预填）"),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: async () => toast((await copyText(epCode.textContent)) ? "已复制本地桥接地址" : "复制失败"),
        }, "复制地址")
      ),
      epCode,
      el("div", { class: "row", style: { justifyContent: "space-between", flexWrap: "wrap", gap: "6px", marginTop: "2px" } },
        el("span", { class: "muted", style: { fontSize: "11.5px" } }, "本机配对 Token（重置后在扩展页点 ↻ 刷新即可同步）"),
        el("div", { class: "row", style: { gap: "6px" } },
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: async () => {
              const tok = getInfo()?.publishToken || "";
              if (!tok) return toast("暂无配对 Token");
              toast((await copyText(tok)) ? "已复制配对 Token" : "复制失败");
            },
          }, "📋 复制 Token"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: async () => {
              try {
                const r = await api("POST", "/api/settings/publish-token/rotate", {});
                if (r?.publishToken) {
                  onInfoUpdate?.({ publishToken: r.publishToken });
                  sync();
                  toast("已重置配对 Token 并写入扩展配置，请在浏览器扩展页点一下 ↻ 刷新");
                }
              } catch (e) { toast(e?.message || "重置 Token 失败"); }
            },
          }, "重置 Token")
        )
      ),
      tokenCode,
      el("div", { class: "muted", style: { fontSize: "11.5px", lineHeight: "1.5" } },
        "排障提示：如果已加载插件但未自动连上，请点击「重检连接」，或在浏览器扩展页点击「手绘风多平台发布助手」卡片右下角的刷新图标 ↻。"
      )
    )
  );

  const card = el("div", { class: "pub-guide-card" },
    showHeader ? el("div", { class: "pub-guide-head" },
      el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } },
        el("strong", null, "🧩 3 步安装「手绘风多平台发布助手」扩展"),
        el("span", { class: "pub-plat-badge" }, "内置免填 Token · 仅存草稿箱")
      ),
      typeof onCollapse === "function"
        ? el("button", { type: "button", class: "btn btn-sm", onClick: onCollapse }, "收起")
        : null
    ) : null,
    stepsEl,
    advDetails
  );

  sync();
  return { el: card, sync };
}

export function openPublisherSetupModal(info = {}, { stacked = false } = {}) {
  let stateInfo = { ...(info || {}) };
  let unsub = null;

  const connPill = el("span", { class: "pub-conn-pill is-off" }, "🟡 正在检测扩展连接状态…");
  const syncStatusPill = () => {
    const on = Boolean(stateInfo.connected);
    connPill.className = "pub-conn-pill " + (on ? "is-on" : "is-off");
    connPill.textContent = on
      ? `🟢 发布助手已连接${stateInfo.extensionVersion ? ` (v${stateInfo.extensionVersion})` : ""}，可以直接同步草稿`
      : (isPublisherTransientDisconnect(stateInfo)
          ? `🟡 ${PUB_TRANSIENT_DISCONNECT_HINT}`
          : (stateInfo.everConnected
              ? `🟡 ${PUB_PREVIOUSLY_CONNECTED_DISCONNECT_HINT}`
              : "🟡 等待浏览器扩展连接（装好后将自动变绿，无需重启客户端）"));
  };

  const guide = createPublisherGuidePanel({
    getInfo: () => stateInfo,
    onInfoUpdate: (patch) => {
      stateInfo = { ...stateInfo, ...patch };
      syncStatusPill();
    },
    showHeader: false,
  });

  const refreshStatus = async (notify = false) => {
    try {
      const r = await api("GET", "/api/publisher/status");
      if (r) {
        stateInfo = { ...stateInfo, ...r };
        syncStatusPill();
        guide.sync();
        if (notify) {
          toast(stateInfo.connected
            ? "已检测到浏览器发布助手连接"
            : (isPublisherTransientDisconnect(stateInfo)
                ? PUB_TRANSIENT_DISCONNECT_HINT
                : (stateInfo.everConnected
                    ? PUB_PREVIOUSLY_CONNECTED_DISCONNECT_HINT
                    : "暂未检测到浏览器扩展连接，请确认已在浏览器扩展页加载")));
        }
      }
    } catch {
      if (notify) toast("检测连接失败");
    }
  };

  const statusRow = el("div", { class: "pub-status-bar" },
    connPill,
    el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: () => refreshStatus(true),
    }, "🔄 检测连接")
  );

  const body = el("div", { class: "col", style: { gap: "10px", maxWidth: "580px" } },
    el("p", { class: "muted", style: { margin: 0, lineHeight: "1.6", fontSize: "12.5px" } },
      "内置的「手绘风多平台发布助手」用于将文章与配图一键写入微信公众号（图文/贴图小绿书）、X（长文/推文）、小红书和抖音图文编辑页/草稿箱；手绘风社区直接走官方 API，无需插件。"
    ),
    statusRow,
    guide.el
  );

  let closeSelf = () => closeModal();
  const cleanup = () => {
    if (typeof unsub === "function") {
      unsub();
      unsub = null;
    }
  };

  unsub = onEvent((msg) => {
    if (!body.isConnected) {
      cleanup();
      return;
    }
    if (msg?.type === "publisher" && (msg.data?.event === "connected" || msg.data?.event === "disconnected")) {
      refreshStatus(false);
    }
  });

  const openFn = stacked ? showStackedModal : showModal;
  const dlg = openFn("安装手绘风多平台发布助手", body, [
    el("button", { type: "button", class: "btn btn-primary", onClick: () => { cleanup(); closeSelf(); } }, "知道了"),
  ], {
    onClose: cleanup,
  });
  if (stacked && dlg?._closeSelf) closeSelf = dlg._closeSelf;

  syncStatusPill();
  refreshStatus(false);
}

function defaultXhsTitle(raw) {
  return Array.from(String(raw || "").trim().replace(/\s+/g, " ")).slice(0, 20).join("");
}

function defaultPlainBody(markdown, plainText) {
  const src = String(plainText || markdown || "").trim();
  return src
    .replace(/!\[[^\]]*\]\([^)]+\)/g, "")
    .replace(/^#{1,6}\s+/gm, "")
    .replace(/\n{3,}/g, "\n\n")
    .trim();
}

function stripInlineMarkdownForNewspic(raw) {
  return String(raw || "")
    .replace(/\r\n/g, "\n")
    .replace(/```[\s\S]*?```/g, "")
    .replace(/!\[[^\]]*\]\([^)]+\)/g, "")
    .replace(/\[([^\]]+)\]\([^)]+\)/g, "$1")
    .replace(/^#{1,6}\s+/gm, "")
    .replace(/`([^`]+)`/g, "$1")
    .replace(/`/g, "")
    .replace(/\*\*([^*]+)\*\*/g, "$1")
    .replace(/__([^_]+)__/g, "$1")
    .replace(/\*\*/g, "")
    .replace(/\*([^*\n]+)\*/g, "$1")
    .replace(/(^|[\s(（【「])_([^_\n]+)_(?=$|[\s.,!?;:，。！？；：)）】」])/gm, "$1$2")
    .replace(/\n{3,}/g, "\n\n")
    .trim();
}

export async function openPublishModal(opts = {}) {
  const media = Array.isArray(opts.media) ? opts.media.filter((m) => m && m.path) : [];
  const initTitle = String(opts.title || "").trim() || "未命名作品";
  const initSummary = String(opts.summary || "").trim();
  const initMarkdown = String(opts.markdown || "");
  const initWechatHtml = String(opts.wechatHtml || "");
  const initPlain = defaultPlainBody(initMarkdown, opts.plainText);
  const initTags = Array.isArray(opts.tags) ? opts.tags.filter(Boolean) : [];
  const draftScopeKey = String(opts.draftKey || opts.activeFile || `${opts.source || "article"}:${initTitle}`).trim();

  // Live editable content for optional pre-publish humanization (#508).
  let curMarkdown = initMarkdown;
  let curPlain = initPlain;
  let humanizedMeta = null; // { intensity, model }

  const visibleDefs = Array.isArray(opts.allowedTargets) && opts.allowedTargets.length
    ? PLATFORM_DEFS.filter((d) => opts.allowedTargets.includes(d.id))
    : (opts.source === "article"
        ? PLATFORM_DEFS.filter((d) => ["handraw_web", "weixin", "toutiao", "zhihu", "baijiahao", "x_article", "x_post"].includes(d.id))
        : (opts.source === "post" || opts.source === "canvas_xhs"
            ? PLATFORM_DEFS.filter((d) => ["xiaohongshu", "douyin", "weixin", "x_post", "handraw_web"].includes(d.id))
            : PLATFORM_DEFS));
  const visibleIds = new Set(visibleDefs.map((d) => d.id));

  const explicitTargets = Array.isArray(opts.defaultTargets) && opts.defaultTargets.length
    ? opts.defaultTargets.filter((id) => typeof id === "string" && visibleIds.has(id))
    : [];
  const fallbackTargets = explicitTargets.length > 0
    ? explicitTargets
    : (opts.source === "canvas_xhs" || opts.source === "post"
        ? ["xiaohongshu"]
        : ["handraw_web", "weixin", "x_article"]);
  const selected = new Set(
    opts.forceTargets === true && explicitTargets.length > 0
      ? explicitTargets
      : loadSavedPublishTargets(opts.source, visibleIds, fallbackTargets)
  );

  let weixinArticleType = (opts.source === "post" || opts.source === "canvas_xhs") ? "newspic" : "news";

  // Multi-platform cover auto-matching (#598):
  // 1. Exact platform binding -> 2. Closest preferred aspect ratio -> 3. Primary cover fallback.
  const PLATFORM_PREF_RATIO = {
    weixin: 2.35,
    x_article: 2.35,
    handraw_web: 2.35,
    baijiahao: 1.5,
    zhihu: 1.5,
    toutiao: 1.0,
    xiaohongshu: 0.75,
    douyin: 0.75,
    x_post: 16 / 9,
  };
  const getPlatformPrefRatio = (platformId) => {
    if (platformId === "weixin") {
      return weixinArticleType === "newspic" ? 0.75 : 2.35;
    }
    return PLATFORM_PREF_RATIO[platformId];
  };
  const parseRatioVal = (r) => {
    const parts = String(r || "").split(":").map(Number);
    return (parts.length === 2 && parts[0] > 0 && parts[1] > 0) ? (parts[0] / parts[1]) : 0;
  };
  const coverItems = media
    .map((m, idx) => ({ ...m, idx }))
    .filter((m) => m.role === "cover" && Boolean(m.path));
  const autoMatchCoverIdx = (platformId) => {
    if (!coverItems.length) return -1;
    const exact = coverItems.find((c) => Array.isArray(c.platforms) && c.platforms.includes(platformId));
    if (exact) return exact.idx;
    const pref = getPlatformPrefRatio(platformId);
    if (pref) {
      let best = coverItems[0];
      let bestDiff = Infinity;
      for (const c of coverItems) {
        const rv = parseRatioVal(c.ratio);
        if (!rv) continue;
        const diff = Math.abs(Math.log(rv / pref));
        if (diff < bestDiff) {
          bestDiff = diff;
          best = c;
        }
      }
      if (best) return best.idx;
    }
    return coverItems[0].idx;
  };
  const platformCoverChoice = {};
  const manualCoverPicked = new Set();
  for (const d of PLATFORM_DEFS) {
    const matched = autoMatchCoverIdx(d.id);
    if (matched >= 0) platformCoverChoice[d.id] = matched;
  }
  const openCoverPickerForPlatform = (def) => {
    if (coverItems.length <= 1) return;
    const curIdx = platformCoverChoice[def.id];
    const grid = el("div", { class: "pub-cover-pick-grid" },
      ...coverItems.map((c) => {
        const isCur = c.idx === curIdx;
        return el("button", {
          type: "button",
          class: "pub-cover-pick-card" + (isCur ? " is-active" : ""),
          onClick: () => {
            platformCoverChoice[def.id] = c.idx;
            manualCoverPicked.add(def.id);
            closeModal();
            renderPlatforms();
          },
        },
          el("div", { class: "pub-cover-pick-thumb" },
            el("img", { src: localImg(c.path), alt: c.ratio || "封面" })
          ),
          el("div", { class: "pub-cover-pick-meta" },
            el("strong", null, c.ratio || "封面"),
            el("span", { class: "muted" }, isCur ? "当前使用" : "点击选用")
          )
        );
      })
    );
    showStackedModal(`选择「${def.name}」封面`, grid, [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "关闭"),
    ]);
  };

  let statusData = { connected: false, platforms: {} };
  let statusLoaded = false;
  let guideExpanded = false;
  let activeJob = null;
  let running = false;
  let unsubEvents = null;
  let jobPollTimer = null;
  const bufferedJobStates = new Map();

  // Handraw community publish metadata (content editing stays in the Note / Article editor, #284; live boards #297)
  let handrawBoards = DEFAULT_HANDRAW_BOARDS.slice();
  let handrawBoard = loadSavedHandrawBoard(handrawBoards[0].id);
  if (!handrawBoards.some((b) => b.id === handrawBoard)) {
    handrawBoard = handrawBoards[0].id;
  }
  let handrawPrice = 0;

  // WeChat MP typesetting choice (#308): combines optional AI HTML structure with any theme skin
  const wxTypeset = opts.wechatTypeset || null;
  const wxThemes = getAllTypesetThemes();
  const wxAiMeta = wxTypeset?.aiHtmlMeta || null;
  let weixinAuthor = loadSavedWeixinAuthor();
  let weixinAdv = loadSavedWeixinAdv();
  let weixinUpdateExisting = true;
  let weixinPreviewOpen = false;
  let preflightChecks = [];
  let preflightCanSubmit = true;
  let preflightTimer = null;
  let preflightSeq = 0;
  let weixinUseAiHtml = Boolean(wxAiMeta && (wxTypeset?.preferAiHtml || wxAiMeta.activeInStage));
  let weixinLayoutChoice = (() => {
    if (wxTypeset?.defaultThemeId && wxThemes.some((t) => t.id === wxTypeset.defaultThemeId)) {
      return wxTypeset.defaultThemeId;
    }
    const saved = loadSavedWeixinLayout();
    if (saved === "__raw__" && !weixinUseAiHtml) return "__raw__";
    if (saved && wxThemes.some((t) => t.id === saved)) return saved;
    const tsCfg = loadTypesetConfig();
    if (tsCfg.themeId && wxThemes.some((t) => t.id === tsCfg.themeId)) return tsCfg.themeId;
    return wxThemes[0]?.id || "editorial_paper";
  })();

  const resolveWeixinLayoutSpec = () => {
    if (weixinLayoutChoice === "__raw__" && !weixinUseAiHtml) {
      return { mode: "raw", themeId: "" };
    }
    const themeId = weixinLayoutChoice && weixinLayoutChoice !== "__raw__"
      ? weixinLayoutChoice
      : (wxThemes[0]?.id || "editorial_paper");
    if (weixinUseAiHtml && wxAiMeta) {
      return { mode: "ai_html", themeId };
    }
    return { mode: "theme", themeId };
  };

  const statusBar = el("div", { class: "pub-status-bar" });
  const dupWarnLine = el("div", {
    class: "muted hidden",
    style: { fontSize: "11.5px", lineHeight: "1.45", padding: "0 2px", color: "var(--warn, #9a6700)" },
  });
  const guideHost = el("div", { class: "pub-guide-host hidden" });
  const platformGrid = el("div", { class: "pub-plat-grid" });
  const tuningBox = el("div", { class: "pub-tuning-box" });
  const preflightBox = el("div", { class: "pub-preflight-box hidden" });
  const progressBox = el("div", { class: "pub-progress-box hidden" });
  const submitBtn = el("button", { type: "button", class: "btn btn-primary" }, "🚀 开始发布 / 存草稿");

  // Compact WeChat MP keep-alive inline bar (targeted DOM updates, #941 / #1007)
  let wxkaBusy = false;
  const wxkaPill = el("span", { class: "pub-wxka-pill is-muted" }, "检测中");
  const wxkaText = el("span", { class: "pub-wxka-inline-text muted" }, "正在检测公众号保活状态…");
  const wxkaToggle = el("input", {
    type: "checkbox",
    role: "switch",
    class: "pub-wxka-switch",
    "aria-label": "开启微信公众号登录保活",
    onChange: async () => {
      const nextEnabled = Boolean(wxkaToggle.checked);
      if (wxkaBusy) return;
      if (statusData.connected && !statusData.weixinKeepAlive && isPublisherVersionOlder(statusData.extensionVersion)) {
        toast(formatWxKeepAliveActionError(null, statusData));
        renderWxKeepAliveBar();
        return;
      }
      const curAutoRenew = statusData?.weixinKeepAlive?.autoRenew !== false;
      const curInterval = Number(statusData?.weixinKeepAlive?.intervalMinutes) || 15;
      wxkaBusy = true;
      renderWxKeepAliveBar();
      try {
        const res = await api("POST", "/api/publisher/weixin-keepalive", {
          action: "set_config",
          enabled: nextEnabled,
          autoRenew: curAutoRenew,
          intervalMinutes: curInterval,
        });
        if (!body.isConnected) return;
        if (res?.weixinKeepAlive) {
          statusData = { ...statusData, weixinKeepAlive: res.weixinKeepAlive };
        }
        toast(nextEnabled ? "已开启公众号登录保活（预计最长 72h，关闭浏览器或无权限时可能提前失效）" : "已暂停公众号登录保活");
      } catch (e) {
        toast(formatWxKeepAliveActionError(e, statusData));
      } finally {
        wxkaBusy = false;
        if (body.isConnected) renderWxKeepAliveBar();
      }
    },
  });
  const wxkaToggleWrap = el("label", { class: "pub-wxka-toggle pub-wxka-toggle-compact" },
    wxkaToggle,
    el("span", null, "保活")
  );
  const wxkaTriggerBtn = el("button", {
    type: "button",
    class: "btn btn-sm pub-wxka-trigger-btn",
    onClick: async () => {
      if (wxkaBusy) return;
      if (statusData.connected && !statusData.weixinKeepAlive && isPublisherVersionOlder(statusData.extensionVersion)) {
        toast(formatWxKeepAliveActionError(null, statusData));
        return;
      }
      wxkaBusy = true;
      renderWxKeepAliveBar();
      try {
        const res = await api("POST", "/api/publisher/weixin-keepalive", {
          action: "trigger_now",
          forceRenew: true,
        });
        if (!body.isConnected) return;
        if (res?.weixinKeepAlive) {
          statusData = { ...statusData, weixinKeepAlive: res.weixinKeepAlive };
        }
        toast(res?.weixinKeepAlive?.lastMessage || "已完成公众号保活检测");
      } catch (e) {
        toast(formatWxKeepAliveActionError(e, statusData));
      } finally {
        wxkaBusy = false;
        if (body.isConnected) renderWxKeepAliveBar();
      }
    },
  }, "立即续期");
  const wxKeepAliveBar = el("div", { class: "pub-wxka-inline" },
    el("div", { class: "pub-wxka-inline-info" },
      el("span", { class: "pub-wxka-inline-label" }, "登录保活"),
      wxkaPill,
      wxkaText
    ),
    el("div", { class: "pub-wxka-inline-actions" },
      wxkaToggleWrap,
      wxkaTriggerBtn
    )
  );

  const renderWxKeepAliveBar = () => {
    if (!statusLoaded) {
      wxkaPill.className = "pub-wxka-pill is-muted";
      wxkaPill.textContent = "检测中";
      wxkaText.textContent = "正在同步保活状态…";
      wxkaToggle.checked = false;
      wxkaToggle.disabled = true;
      wxkaToggleWrap.classList.add("is-disabled");
      wxkaTriggerBtn.disabled = true;
      wxkaTriggerBtn.textContent = "立即续期";
      return;
    }
    const info = describeWeixinKeepAlive(statusData, { compact: true });
    wxkaPill.className = `pub-wxka-pill is-${info.tone}`;
    wxkaPill.textContent = info.badge;
    wxkaText.textContent = info.primaryText || "";
    wxkaText.title = [info.accountName ? `公众号：${info.accountName}` : "", info.primaryText, info.heartbeatText].filter(Boolean).join(" · ");
    wxkaToggle.checked = Boolean(info.enabled);
    const controlsBlocked = wxkaBusy || !info.connected || info.outdated;
    wxkaToggle.disabled = controlsBlocked;
    wxkaToggleWrap.classList.toggle("is-disabled", controlsBlocked);
    wxkaTriggerBtn.disabled = controlsBlocked || !info.enabled;
    wxkaTriggerBtn.title = !info.enabled && info.connected && !info.outdated ? "请先开启公众号登录保活开关" : "";
    wxkaTriggerBtn.textContent = wxkaBusy ? "续期中…" : "立即续期";
  };

  const currentWeixinAccountKey = () => String(statusData?.platforms?.weixin?.username || "").trim();
  const getSavedWeixinDraft = () => loadSavedWeixinDraft(draftScopeKey, currentWeixinAccountKey(), weixinArticleType);

  const computeLocalPreflight = () => {
    const list = [];
    const targets = Array.from(selected);
    if (!initTitle.trim()) {
      list.push({ level: "error", platform: "common", code: "title_empty", message: "标题不能为空" });
    }
    if (targets.includes("weixin")) {
      const tLen = Array.from(initTitle).length;
      const sLen = Array.from(initSummary).length;
      if (weixinArticleType === "newspic") {
        if (tLen > 20) {
          list.push({ level: "warn", platform: "weixin", code: "wx_newspic_title_long", message: `公众号贴图标题 ${tLen} 字，超 20 字将自动截断` });
        }
        if (media.length === 0) {
          list.push({ level: "error", platform: "weixin", code: "wx_newspic_no_img", message: "公众号小绿书（贴图模式）至少需要 1 张图片" });
        } else if (media.length > 20) {
          list.push({ level: "warn", platform: "weixin", code: "wx_newspic_limit", message: `小绿书最多 20 张图，当前 ${media.length} 张（将取前 20 张）` });
        }
        const pLen = Array.from(stripInlineMarkdownForNewspic(curPlain)).length;
        if (pLen > 1000) list.push({ level: "warn", platform: "weixin", code: "wx_newspic_text_long", message: `小绿书正文 ${pLen} 字，超 1000 字将自动截断` });
      } else {
        if (tLen > 64) list.push({ level: "warn", platform: "weixin", code: "wx_title_long", message: `公众号标题 ${tLen} 字，超 64 字将被截断` });
        if (sLen > 120) list.push({ level: "warn", platform: "weixin", code: "wx_digest_long", message: `公众号摘要 ${sLen} 字，超 120 字将被截断` });
        if (media.length === 0) {
          list.push({ level: "warn", platform: "weixin", code: "wx_no_cover", message: "公众号图文暂无封面/配图，建议先配封面" });
        }
        const links = (curMarkdown.match(/https?:\/\/[^\s)"'<>]+/g) || []).filter(
          (u) => !/mp\.weixin\.qq\.com|weixin\.qq\.com|mmbiz\.qpic\.cn/i.test(u)
        );
        if (links.length > 0) {
          list.push({ level: "warn", platform: "weixin", code: "wx_ext_links", message: `正文含 ${links.length} 处外链，微信会自动去掉超链接（可用「原文链接」填写）` });
        }
      }
    }
    if (targets.includes("xiaohongshu")) {
      if (media.length === 0) list.push({ level: "error", platform: "xiaohongshu", code: "xhs_no_img", message: "小红书图文至少需要 1 张图片" });
      const tLen = Array.from(initTitle).length;
      if (tLen > 20) list.push({ level: "warn", platform: "xiaohongshu", code: "xhs_title_long", message: `小红书标题 ${tLen} 字，建议 ≤20 字（提交时自动适配）` });
    }
    if (targets.includes("douyin")) {
      if (media.length === 0) {
        list.push({ level: "error", platform: "douyin", code: "dy_no_img", message: "抖音图文至少需要 1 张图片" });
      } else if (media.length > 35) {
        list.push({ level: "warn", platform: "douyin", code: "dy_img_limit", message: `抖音图文单次最多 35 张图片，当前 ${media.length} 张（超出部分将被忽略）` });
      }
      const hasGif = media.some((m) => /\.gif$/i.test(String(m?.path || "")) || /\.gif$/i.test(String(m?.filename || "")));
      if (hasGif) {
        list.push({ level: "warn", platform: "douyin", code: "dy_gif_unsupported", message: "抖音图文暂不支持 GIF 动图，发送时将跳过或提示" });
      }
      const tLen = Array.from(initTitle).length;
      if (tLen > 20) {
        list.push({ level: "warn", platform: "douyin", code: "dy_title_long", message: `抖音图文标题 ${tLen} 字，超过 20 字将自动截断` });
      }
      const bLen = Array.from(stripInlineMarkdownForNewspic(curPlain)).length;
      if (bLen > 1000) {
        list.push({ level: "warn", platform: "douyin", code: "dy_body_long", message: `抖音图文正文 ${bLen} 字，超过 1000 字将自动截断` });
      }
    }
    if (targets.includes("x_post") && media.length > 4) {
      list.push({ level: "warn", platform: "x_post", code: "x_post_limit", message: `X 推文最多 4 张图，当前 ${media.length} 张（将取前 4 张）` });
    }
    if (targets.includes("toutiao")) {
      const tLen = Array.from(initTitle).length;
      if (tLen > 30) list.push({ level: "warn", platform: "toutiao", code: "tt_title_long", message: `今日头条标题 ${tLen} 字，建议 ≤30 字（最长 60 字）` });
    }
    if (targets.includes("zhihu")) {
      const tLen = Array.from(initTitle).length;
      if (tLen > 100) list.push({ level: "warn", platform: "zhihu", code: "zh_title_long", message: `知乎专栏标题 ${tLen} 字，超过 100 字将被截断` });
    }
    if (targets.includes("baijiahao")) {
      const tLen = Array.from(initTitle).length;
      if (tLen > 64) list.push({ level: "warn", platform: "baijiahao", code: "bjh_title_long", message: `百家号标题 ${tLen} 字，超过 64 字将被截断` });
    }
    return list;
  };

  let renderWeixinComplianceLint = null;
  const renderPreflight = () => {
    clear(preflightBox);
    if (selected.size === 0) {
      preflightBox.classList.add("hidden");
      preflightCanSubmit = true;
      syncSubmitBtn();
      return;
    }
    preflightBox.classList.remove("hidden");
    const errs = preflightChecks.filter((c) => c.level === "error");
    const warns = preflightChecks.filter((c) => c.level === "warn");
    preflightCanSubmit = errs.length === 0;
    if (errs.length === 0 && warns.length === 0) {
      preflightBox.className = "pub-preflight-box is-ok";
      preflightBox.appendChild(el("div", { class: "pub-pf-ok" }, "✅ 发布前体检通过：字数、配图与平台规则均就绪"));
    } else {
      preflightBox.className = "pub-preflight-box " + (errs.length > 0 ? "is-err" : "is-warn");
      preflightBox.appendChild(
        el("div", { class: "pub-pf-head" },
          errs.length > 0
            ? `⛔ 发布前体检发现 ${errs.length} 项阻断问题${warns.length ? ` · ${warns.length} 项提醒` : ""}`
            : `⚠️ 发布前体检提醒（${warns.length} 项，不阻断发布）`
        )
      );
      const ul = el("div", { class: "pub-pf-list" });
      for (const c of [...errs, ...warns]) {
        ul.appendChild(el("div", { class: `pub-pf-item is-${c.level}` },
          el("span", { "aria-hidden": "true" }, c.level === "error" ? "⛔" : "⚠️"),
          el("span", null, c.message)
        ));
      }
      preflightBox.appendChild(ul);
    }
    syncSubmitBtn();
    if (typeof renderWeixinComplianceLint === "function") {
      renderWeixinComplianceLint();
    }
  };

  const schedulePreflight = () => {
    preflightChecks = computeLocalPreflight();
    renderPreflight();
    if (preflightTimer) clearTimeout(preflightTimer);
    if (selected.size === 0) return;
    const seq = ++preflightSeq;
    preflightTimer = setTimeout(async () => {
      try {
        const cleanTags = initTags.map((t) => String(t).replace(/^[#＃]+/, "").trim()).filter(Boolean);
        const res = await api("POST", "/api/publisher/preflight", {
          source: opts.source || "article",
          title: initTitle,
          summary: initSummary,
          markdown: curMarkdown,
          plainText: curPlain,
          targets: Array.from(selected),
          media: media.map((m, idx) => ({
            path: m.path,
            role: m.role || (idx === 0 ? "cover" : "inline"),
            filename: m.filename || "",
          })),
          overrides: {
            weixin: { articleType: weixinArticleType, author: weixinAuthor.trim() },
            douyin: { title: initTitle, content: curPlain, tags: cleanTags },
          },
        });
        if (!body.isConnected || seq !== preflightSeq) return;
        if (Array.isArray(res?.checks)) {
          preflightChecks = res.checks;
          renderPreflight();
        }
      } catch {
        // Keep instant local preflight checks if backend call is unavailable.
      }
    }, 180);
  };

  const inlineGuide = createPublisherGuidePanel({
    getInfo: () => statusData,
    onInfoUpdate: (patch) => {
      statusData = { ...statusData, ...patch };
    },
    onCollapse: () => {
      guideExpanded = false;
      renderGuideHost();
      renderStatusBar();
    },
    showHeader: true,
  });
  guideHost.appendChild(inlineGuide.el);

  const renderGuideHost = (highlight = false) => {
    const show = !statusData.connected && guideExpanded;
    guideHost.classList.toggle("hidden", !show);
    if (show) {
      inlineGuide.sync();
      if (highlight) {
        guideHost.classList.remove("is-highlight");
        void guideHost.offsetWidth;
        guideHost.classList.add("is-highlight");
        try { guideHost.scrollIntoView({ behavior: "smooth", block: "nearest" }); } catch {}
      }
    }
  };

  const revealInstallGuide = () => {
    if (statusData.connected) {
      openPublisherSetupModal(statusData, { stacked: true });
      return;
    }
    guideExpanded = true;
    renderStatusBar();
    renderGuideHost(true);
  };

  const renderStatusBar = () => {
    clear(statusBar);
    const connected = Boolean(statusData.connected);
    const transient = !connected && isPublisherTransientDisconnect(statusData);
    const wasEverConnected = !connected && Boolean(statusData.everConnected);
    const pill = el("span", { class: "pub-conn-pill " + (connected ? "is-on" : "is-off") },
      !statusLoaded
        ? "⏳ 正在检测浏览器发布助手连接状态…"
        : (connected
            ? `🟢 发布助手已连接${statusData.extensionVersion ? ` (v${statusData.extensionVersion})` : ""}`
            : (transient
                ? `🟡 ${PUB_TRANSIENT_DISCONNECT_HINT}`
                : (wasEverConnected
                    ? `🟡 ${PUB_PREVIOUSLY_CONNECTED_DISCONNECT_HINT}`
                    : "🟡 暂未检测到浏览器扩展连接（手绘风社区仍可直接 API 发布）")))
    );
    const rightBtns = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
      connected
        ? el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: async () => {
              try {
                toast("正在检测各平台登录状态…");
                statusData = await api("POST", "/api/publisher/check-auth", {});
                renderStatusBar();
                renderPlatforms();
                renderWxKeepAliveBar();
              } catch (e) { toast(e?.message || "检测失败"); }
            },
          }, "刷新登录态")
        : null,
      connected
        ? el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => openPublisherSetupModal(statusData, { stacked: true }),
          }, "安装 / 排障")
        : null,
      !connected ? el("button", {
        type: "button",
        class: "btn btn-sm" + (guideExpanded ? "" : " btn-primary"),
        onClick: () => {
          guideExpanded = !guideExpanded;
          renderStatusBar();
          renderGuideHost(guideExpanded);
        },
      }, guideExpanded ? "收起安装引导" : "📖 安装引导") : null,
      !connected ? el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: async () => {
          statusData = await api("GET", "/api/publisher/status").catch(() => statusData);
          statusLoaded = true;
          if (statusData.connected) guideExpanded = false;
          renderStatusBar();
          renderGuideHost();
          renderPlatforms();
          renderWxKeepAliveBar();
          toast(statusData.connected
            ? "已连上浏览器发布助手"
            : (isPublisherTransientDisconnect(statusData)
                ? PUB_TRANSIENT_DISCONNECT_HINT
                : (statusData.everConnected
                    ? PUB_PREVIOUSLY_CONNECTED_DISCONNECT_HINT
                    : "暂未检测到浏览器扩展连接，请按引导拖入加载")));
        },
      }, (transient || wasEverConnected) ? "🔄 刷新重试" : "🔄 重检连接") : null
    );
    statusBar.append(pill, rightBtns);
    const dw = String(statusData.duplicateWarning || "").trim();
    if (dw) {
      dupWarnLine.textContent = `ℹ️ ${dw}`;
      dupWarnLine.classList.remove("hidden");
    } else {
      dupWarnLine.textContent = "";
      dupWarnLine.classList.add("hidden");
    }
  };

  const renderTuning = () => {
    clear(tuningBox);
    const blocks = [];
    if (selected.has("handraw_web")) {
      const boardSel = el("select", {
        class: "input",
        onChange: (e) => {
          handrawBoard = e.target.value;
          saveHandrawBoard(handrawBoard);
        },
      }, ...handrawBoards.map((b) => el("option", {
        value: b.id,
        selected: handrawBoard === b.id,
        title: b.desc || "",
      }, b.visibility === "private" ? `${b.label}（私密）` : b.label)));
      const priceIn = el("input", {
        class: "input",
        type: "number",
        min: "0",
        max: "100",
        value: String(handrawPrice),
        style: { width: "90px" },
        onInput: (e) => { handrawPrice = Math.max(0, Math.min(100, Number(e.target.value) || 0)); },
      });
      blocks.push(el("div", { class: "pub-tune-card" },
        el("div", { class: "pub-tune-title" }, "🎨 手绘风社区设置（官方 API 直发）"),
        el("div", { class: "row", style: { gap: "10px", flexWrap: "wrap", alignItems: "center" } },
          el("label", { class: "row", style: { gap: "6px", fontSize: "12px" } }, "板块", boardSel),
          el("label", { class: "row", style: { gap: "6px", fontSize: "12px" } }, "积分定价（0=免费）", priceIn)
        )
      ));
    }

    const wantRichLayout = selected.has("weixin") || selected.has("handraw_web");
    if (wantRichLayout && (selected.has("weixin") || opts.source === "article" || typeof opts.buildWechatHtml === "function")) {
      const bothRich = selected.has("weixin") && selected.has("handraw_web") && weixinArticleType !== "newspic";
      const layoutCardTitle = bothRich
        ? "🎨 公众号 & 手绘风论坛设置"
        : (selected.has("weixin") ? "💬 微信公众号草稿设置" : "🎨 手绘风论坛排版样式（兼容公众号 HTML）");
      const curSpec = resolveWeixinLayoutSpec();
      const curThemeObj = wxThemes.find((t) => t.id === curSpec.themeId) || null;
      const swatchDot = el("span", {
        class: "pub-wx-swatch-dot",
        style: {
          background: curSpec.mode === "raw" ? "#07c160" : (curThemeObj?.accent || "#c84b31"),
        },
      });
      const showNewsLayout = !selected.has("weixin") || weixinArticleType === "news";

      const switchWeixinArticleType = (nextType) => {
        weixinArticleType = nextType;
        if (nextType === "newspic") weixinPreviewOpen = false;
        if (!manualCoverPicked.has("weixin")) {
          const matched = autoMatchCoverIdx("weixin");
          if (matched >= 0) platformCoverChoice.weixin = matched;
        }
        renderPlatforms();
        renderTuning();
        schedulePreflight();
      };

      const wxModeSeg = selected.has("weixin") ? el("div", { class: "ic-ts-seg", style: { marginTop: "4px" } },
        el("button", {
          type: "button",
          class: "ic-ts-seg-btn" + (weixinArticleType === "news" ? " is-active" : ""),
          onClick: () => switchWeixinArticleType("news"),
        }, "📄 图文文章"),
        el("button", {
          type: "button",
          class: "ic-ts-seg-btn" + (weixinArticleType === "newspic" ? " is-active" : ""),
          title: "多图卡片流（类似小红书，最多 20 张图 + 1000 字内短文案）",
          onClick: () => switchWeixinArticleType("newspic"),
        }, `🖼 小绿书贴图 (${Math.min(20, media.length)}/20图)`)
      ) : null;

      const aiModeRow = (showNewsLayout && wxAiMeta) ? el("div", { class: "ic-ts-seg", style: { marginTop: "6px" } },
        el("button", {
          type: "button",
          class: "ic-ts-seg-btn" + (weixinUseAiHtml ? " is-active" : ""),
          onClick: () => {
            weixinUseAiHtml = true;
            if (weixinLayoutChoice === "__raw__") {
              weixinLayoutChoice = wxThemes[0]?.id || "editorial_paper";
            }
            renderTuning();
          },
        }, `✨ AI 版式（${wxAiMeta.themeName || "AI 定制"}）× 下方皮肤`),
        el("button", {
          type: "button",
          class: "ic-ts-seg-btn" + (!weixinUseAiHtml ? " is-active" : ""),
          onClick: () => {
            weixinUseAiHtml = false;
            renderTuning();
          },
        }, "📄 标准主题排版")
      ) : null;

      const layoutSel = el("select", {
        class: "input",
        style: { minWidth: "210px", flex: "1 1 210px" },
        "aria-label": "选择文章排版主题皮肤",
        onChange: (e) => {
          weixinLayoutChoice = e.target.value;
          saveWeixinLayout(weixinLayoutChoice);
          if (weixinLayoutChoice !== "__raw__") {
            saveTypesetConfig({ themeId: weixinLayoutChoice, accentOverride: "" });
            opts.onThemeChange?.(weixinLayoutChoice);
          } else {
            weixinUseAiHtml = false;
          }
          renderTuning();
        },
      });
      wxThemes.forEach((t) => {
        const prefix = t.isCustom ? "★ " : "";
        layoutSel.appendChild(el("option", {
          value: t.id,
          selected: curSpec.themeId === t.id,
        }, `${prefix}${t.name}${t.desc ? ` · ${t.desc}` : ""}`));
      });
      if (!weixinUseAiHtml) {
        layoutSel.appendChild(el("option", {
          value: "__raw__",
          selected: curSpec.mode === "raw",
        }, selected.has("weixin") ? "原生简洁模式（无额外装饰）" : "简洁原生排版（不使用额外样式皮肤）"));
      }

      const isWxNewsSelected = selected.has("weixin") && weixinArticleType === "news";

      const authorIn = isWxNewsSelected ? el("input", {
        class: "input",
        type: "text",
        placeholder: "作者（选填）",
        value: weixinAuthor,
        style: { width: "120px" },
        onInput: (e) => {
          weixinAuthor = e.target.value;
          saveWeixinAuthor(weixinAuthor);
        },
      }) : null;

      const savedDraft = isWxNewsSelected ? getSavedWeixinDraft() : null;
      const sameDraftRow = savedDraft ? el("label", { class: "row pub-wx-draft-reuse", style: { gap: "6px", fontSize: "12px", marginTop: "4px" } },
        el("input", {
          type: "checkbox",
          checked: weixinUpdateExisting,
          onChange: (e) => { weixinUpdateExisting = Boolean(e.target.checked); },
        }),
        el("span", null, `更新上次公众号草稿（#${String(savedDraft.draftId).slice(-6)}），取消勾选则新建草稿`)
      ) : null;

      const wxAdvDetails = isWxNewsSelected ? el("details", { class: "pub-wx-adv" },
        el("summary", null, "更多公众号草稿设置（留言 / 原文链接 / 封面显示）"),
        el("div", { class: "pub-wx-adv-body" },
          el("div", { class: "row", style: { gap: "14px", flexWrap: "wrap", alignItems: "center" } },
            el("label", { class: "row", style: { gap: "5px", fontSize: "12px" } },
              el("input", {
                type: "checkbox",
                checked: weixinAdv.needOpenComment,
                onChange: (e) => {
                  weixinAdv.needOpenComment = Boolean(e.target.checked);
                  if (!weixinAdv.needOpenComment) weixinAdv.onlyFansCanComment = false;
                  saveWeixinAdv(weixinAdv);
                  renderTuning();
                },
              }),
              "开启留言"
            ),
            el("label", { class: "row", style: { gap: "5px", fontSize: "12px" } },
              el("input", {
                type: "checkbox",
                checked: weixinAdv.onlyFansCanComment,
                disabled: !weixinAdv.needOpenComment,
                onChange: (e) => {
                  weixinAdv.onlyFansCanComment = Boolean(e.target.checked);
                  saveWeixinAdv(weixinAdv);
                },
              }),
              "仅关注后可留言"
            ),
            weixinArticleType === "news" ? el("label", { class: "row", style: { gap: "5px", fontSize: "12px" } },
              el("input", {
                type: "checkbox",
                checked: weixinAdv.showCoverPic,
                onChange: (e) => {
                  weixinAdv.showCoverPic = Boolean(e.target.checked);
                  saveWeixinAdv(weixinAdv);
                },
              }),
              "正文顶部显示封面"
            ) : null
          ),
          weixinArticleType === "news" ? el("label", { class: "row", style: { gap: "6px", fontSize: "12px", alignItems: "center" } },
            "原文链接",
            el("input", {
              class: "input",
              type: "url",
              placeholder: "https://...（选填，点击「阅读原文」跳转）",
              value: weixinAdv.sourceUrl || "",
              style: { flex: "1 1 220px" },
              onInput: (e) => {
                weixinAdv.sourceUrl = e.target.value;
                saveWeixinAdv(weixinAdv);
              },
            })
          ) : null
        )
      ) : null;

      const previewHost = el("div", { class: "pub-wx-preview" + (weixinPreviewOpen ? "" : " hidden") });
      if (showNewsLayout && weixinPreviewOpen && typeof opts.buildWechatPreviewHtml === "function") {
        const previewHtml = opts.buildWechatPreviewHtml(curSpec);
        const mount = el("div", { class: "pub-wx-preview-sheet" });
        mount.innerHTML = previewHtml || "<p style='padding:16px;color:#888;'>暂无正文可预览</p>";
        previewHost.appendChild(mount);
      }

      blocks.push(el("div", { class: "pub-tune-card" },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
          el("div", { class: "pub-tune-title", style: { margin: "0" } }, layoutCardTitle),
          showNewsLayout ? el("div", { class: "row", style: { gap: "6px" } },
            typeof opts.buildWechatPreviewHtml === "function" ? el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => {
                weixinPreviewOpen = !weixinPreviewOpen;
                renderTuning();
              },
            }, weixinPreviewOpen ? "收起预览" : "👁 预览排版") : null,
            typeof opts.onOpenTypeset === "function" ? el("button", {
              type: "button",
              class: "btn btn-sm",
              title: "进入排版台自定义排版 Skill 或使用 AI 辅助排版",
              onClick: () => {
                closeModal();
                opts.onOpenTypeset();
              },
            }, "🎨 排版台 / AI 排版") : null
          ) : null
        ),
        wxModeSeg,
        selected.has("weixin") ? wxKeepAliveBar : null,
        weixinArticleType === "newspic" && selected.has("weixin")
          ? el("div", { class: "muted", style: { fontSize: "12px", lineHeight: "1.5" } },
              `将上传前 ${Math.min(20, media.length)} 张图 + ${Math.min(1000, Array.from(curPlain).length)} 字正文（自动保留 #话题，标题 ≤20 字）到公众号「草稿箱 → 贴图」，绝不自动群发。`
            )
          : null,
        aiModeRow,
        showNewsLayout && (opts.source === "article" || typeof opts.buildWechatHtml === "function")
          ? el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap", alignItems: "center", marginTop: "6px" } },
              el("label", { class: "row", style: { gap: "6px", fontSize: "12px", flex: "1 1 240px", alignItems: "center" } },
                swatchDot,
                weixinUseAiHtml ? "叠加皮肤" : "排版主题",
                layoutSel
              ),
              authorIn ? el("label", { class: "row", style: { gap: "6px", fontSize: "12px", alignItems: "center" } }, "作者", authorIn) : null
            )
          : (authorIn ? el("div", { class: "row", style: { gap: "8px", alignItems: "center", marginTop: "4px" } },
              el("label", { class: "row", style: { gap: "6px", fontSize: "12px", alignItems: "center" } }, "作者", authorIn)
            ) : null),
        sameDraftRow,
        wxAdvDetails,
        previewHost
      ));
    }

    if (blocks.length) {
      tuningBox.classList.remove("hidden");
      tuningBox.append(...blocks);
    } else {
      tuningBox.classList.add("hidden");
    }
  };

  const renderPlatforms = () => {
    clear(platformGrid);
    const plats = statusData.platforms || {};
    const connected = Boolean(statusData.connected);

    for (const def of visibleDefs) {
      const auth = plats[def.authKey] || {};
      const disabled = def.needsExtension && !connected;
      if (disabled && selected.has(def.id)) {
        // Keep selection visual clear, only block submit if user doesn't connect.
      }
      const isChecked = selected.has(def.id);
      const chk = el("input", {
        type: "checkbox",
        checked: isChecked,
        disabled: running,
        onChange: () => {
          if (chk.checked) selected.add(def.id);
          else selected.delete(def.id);
          savePublishTargets(opts.source, selected);
          renderPlatforms();
          renderTuning();
          schedulePreflight();
          syncSubmitBtn();
        },
      });

      let authEl;
      if (!def.needsExtension) {
        authEl = auth.isAuthenticated
          ? el("span", { class: "pub-auth-ok" }, `✓ ${auth.username || "客户端已登录"}`)
          : el("span", { class: "pub-auth-warn" }, "需先登录手绘风账号");
      } else if (!connected) {
        authEl = el("button", {
          type: "button",
          class: "btn-link-inline",
          onClick: (e) => {
            e.preventDefault();
            e.stopPropagation();
            revealInstallGuide();
          },
        }, isPublisherTransientDisconnect(statusData)
          ? "扩展刚刚断开，等待重连 · 查看排障 ↑"
          : (statusData.everConnected
              ? "扩展已断开 · 查看排障 ↑"
              : "需安装发布助手 · 查看 3 步引导 ↑"));
      } else if (auth.isAuthenticated) {
        authEl = el("span", { class: "pub-auth-ok" }, `✓ ${auth.username || "已登录"}`);
      } else {
        authEl = el("button", {
          type: "button",
          class: "btn-link-inline",
          onClick: (e) => {
            e.preventDefault();
            e.stopPropagation();
            openExternalURL(auth.loginUrl || def.loginUrl);
          },
        }, "未登录 · 去登录 ↗");
      }

      const isWxNewspic = def.id === "weixin" && weixinArticleType === "newspic";
      const displayName = isWxNewspic ? "公众号贴图（小绿书）" : def.name;
      const displayBadge = isWxNewspic ? "贴图草稿 · ≤20图" : def.badge;

      const matchedCover = (coverItems.length > 1 && isChecked)
        ? (coverItems.find((c) => c.idx === platformCoverChoice[def.id]) || coverItems[0])
        : null;
      const coverChipEl = matchedCover
        ? el("button", {
            type: "button",
            class: "pub-plat-cover-chip",
            title: `已自动匹配 ${matchedCover.ratio || "封面"}（点击可切换此平台封面）`,
            onClick: (e) => {
              e.preventDefault();
              e.stopPropagation();
              openCoverPickerForPlatform(def);
            },
          },
            el("img", { src: localImg(matchedCover.path), alt: matchedCover.ratio || "封面" }),
            el("span", null, matchedCover.ratio || "封面")
          )
        : null;

      const card = el("label", {
        class: "pub-plat-card" + (isChecked ? " is-selected" : "") + (disabled ? " is-dim" : ""),
      },
        chk,
        el("div", { class: "pub-plat-body" },
          el("div", { class: "pub-plat-top" },
            el("span", { class: "pub-plat-name" }, `${def.icon} ${displayName}`),
            el("span", { class: "pub-plat-badge" }, displayBadge)
          ),
          el("div", { class: "pub-plat-sub" }, authEl)
        ),
        coverChipEl
      );
      platformGrid.appendChild(card);
    }
    syncSubmitBtn();
  };

  const syncSubmitBtn = () => {
    const targets = Array.from(selected);
    submitBtn.disabled = running || targets.length === 0 || !preflightCanSubmit;
    submitBtn.textContent = running
      ? "⏳ 正在同步…"
      : (!preflightCanSubmit
          ? "⛔ 请先解决体检阻断项"
          : (targets.length ? `🚀 同步到 ${targets.length} 个平台` : "请至少勾选 1 个平台"));
  };

  const renderProgress = () => {
    if (!activeJob) {
      progressBox.classList.add("hidden");
      return;
    }
    progressBox.classList.remove("hidden");
    clear(progressBox);
    progressBox.appendChild(el("div", { class: "pub-tune-title", style: { marginBottom: "6px" } }, "同步进度与结果"));

    for (const pid of activeJob.targets || []) {
      const def = PLATFORM_DEFS.find((d) => d.id === pid) || { icon: "📤", name: pid };
      const r = (activeJob.results || {})[pid] || { status: "pending", message: "等待中…" };
      const url = r.draftUrl || r.postUrl || "";
      const stIcon = r.status === "done" ? "✅" : (r.status === "error" ? "❌" : (r.status === "uncertain" ? "⚠️" : "⏳"));

      const progName = (pid === "weixin" && weixinArticleType === "newspic")
        ? "微信公众号（贴图）"
        : def.name;

      const row = el("div", { class: "pub-prog-row is-" + (r.status || "pending") },
        el("div", { class: "pub-prog-main" },
          el("span", { class: "pub-prog-name" }, `${stIcon} ${def.icon} ${progName}`),
          el("span", { class: "pub-prog-msg" }, r.error || r.message || (r.status === "done" ? "已完成" : "处理中…"))
        ),
        el("div", { class: "row", style: { gap: "6px", flexShrink: "0" } },
          url ? el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            onClick: () => openExternalURL(url),
          }, r.draftOnly ? "打开草稿箱 ↗" : "查看帖子 ↗") : null,
          (r.status === "error" || r.status === "uncertain") ? el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => runPublish([pid]),
          }, "重试") : null
        )
      );
      progressBox.appendChild(row);
    }
  };

  const stopJobPoll = () => {
    if (jobPollTimer) {
      clearInterval(jobPollTimer);
      jobPollTimer = null;
    }
  };

  const applyJobState = (nextJob) => {
    if (!nextJob) return;
    activeJob = nextJob;
    // Persist returned WeChat draftId so subsequent publishes can update the same draft (#508).
    const wxRes = nextJob?.results?.weixin;
    if (wxRes?.status === "done" && wxRes?.draftId) {
      saveWeixinDraftRecord(draftScopeKey, wxRes.accountKey || currentWeixinAccountKey(), {
        draftId: wxRes.draftId,
        articleType: weixinArticleType,
      });
    }
    renderProgress();
    if (activeJob.status !== "running") {
      running = false;
      stopJobPoll();
      renderTuning();
      syncSubmitBtn();
    }
  };

  const startJobPoll = (jobId) => {
    stopJobPoll();
    if (!jobId) return;
    jobPollTimer = setInterval(() => {
      if (!body.isConnected || !running || !activeJob || activeJob.jobId !== jobId) {
        stopJobPoll();
        return;
      }
      api("GET", `/api/publisher/jobs/${encodeURIComponent(jobId)}`).then((r) => {
        if (!body.isConnected || !activeJob || activeJob.jobId !== jobId) return;
        if (r?.job) applyJobState(r.job);
      }).catch(() => {});
    }, 2000);
  };

  const runPublish = async (overrideTargets = null) => {
    const targets = overrideTargets || Array.from(selected);
    if (!targets.length) {
      toast("请至少勾选一个目标平台");
      return;
    }
    if (!overrideTargets) {
      savePublishTargets(opts.source, selected);
    }
    const needsExt = targets.some((t) => t !== "handraw_web");
    if (needsExt && !statusData.connected) {
      revealInstallGuide();
      toast("请先按上方 3 步安装引导加载「手绘风多平台发布助手」浏览器插件");
      return;
    }
    if (targets.includes("xiaohongshu") && media.length === 0) {
      toast("小红书图文至少需要 1 张已生成图片");
      return;
    }
    if (targets.includes("douyin") && media.length === 0) {
      toast("抖音图文至少需要 1 张已生成图片");
      return;
    }
    running = true;
    stopJobPoll();
    syncSubmitBtn();
    try {
      const cleanTags = initTags.map((t) => String(t).replace(/^[#＃]+/, "").trim()).filter(Boolean);
      const xhsTitle = defaultXhsTitle(initTitle);
      const xhsBody = Array.from(curPlain).slice(0, 960).join("");
      const dyBody = Array.from(curPlain).slice(0, 1000).join("");
      const xPostText = [initTitle, Array.from(curPlain).slice(0, 200).join("")].filter(Boolean).join("\n\n");
      const savedWxDraft = weixinArticleType === "news" ? getSavedWeixinDraft() : null;
      const useExistingDraftId = (weixinArticleType === "news" && weixinUpdateExisting && savedWxDraft?.draftId) ? savedWxDraft.draftId : "";
      const needWechatHtml = targets.includes("handraw_web") || (targets.includes("weixin") && weixinArticleType !== "newspic");
      const finalWechatHtml = needWechatHtml
        ? (typeof opts.buildWechatHtml === "function"
            ? String(opts.buildWechatHtml({ ...resolveWeixinLayoutSpec(), markdownOverride: humanizedMeta ? curMarkdown : "" }) || "")
            : initWechatHtml)
        : "";
      const res = await api("POST", "/api/publisher/jobs", {
        source: opts.source || "article",
        title: initTitle,
        summary: initSummary,
        markdown: curMarkdown,
        wechatHtml: finalWechatHtml,
        plainText: curPlain,
        tags: cleanTags,
        targets,
        media: media.map((m, idx) => ({
          path: m.path,
          role: m.role || (idx === 0 ? "cover" : "inline"),
          filename: m.filename || "",
          placeholder: m.placeholder || `local://${idx}`,
        })),
        overrides: {
          handraw_web: {
            category: handrawBoard,
            price: handrawPrice,
            ...(typeof platformCoverChoice.handraw_web === "number" ? { coverMediaIdx: platformCoverChoice.handraw_web } : {}),
          },
          weixin: {
            author: weixinArticleType === "newspic" ? "" : weixinAuthor.trim(),
            layout: weixinLayoutChoice,
            articleType: weixinArticleType,
            ...(weixinArticleType === "newspic"
              ? {
                  title: xhsTitle,
                  tags: cleanTags,
                  content: "",
                  appMsgId: "",
                }
              : {
                  content: "",
                  appMsgId: useExistingDraftId,
                  needOpenComment: weixinAdv.needOpenComment,
                  onlyFansCanComment: weixinAdv.onlyFansCanComment,
                  showCoverPic: weixinAdv.showCoverPic,
                  sourceUrl: String(weixinAdv.sourceUrl || "").trim(),
                }),
            ...(typeof platformCoverChoice.weixin === "number" ? { coverMediaIdx: platformCoverChoice.weixin } : {}),
          },
          xiaohongshu: {
            title: xhsTitle,
            content: xhsBody,
            tags: cleanTags,
            ...(typeof platformCoverChoice.xiaohongshu === "number" ? { coverMediaIdx: platformCoverChoice.xiaohongshu } : {}),
          },
          douyin: {
            title: xhsTitle,
            content: dyBody,
            tags: cleanTags,
            ...(typeof platformCoverChoice.douyin === "number" ? { coverMediaIdx: platformCoverChoice.douyin } : {}),
          },
          x_article: {
            ...(typeof platformCoverChoice.x_article === "number" ? { coverMediaIdx: platformCoverChoice.x_article } : {}),
          },
          x_post: { text: xPostText },
          toutiao: {
            ...(typeof platformCoverChoice.toutiao === "number" ? { coverMediaIdx: platformCoverChoice.toutiao } : {}),
          },
          zhihu: {
            ...(typeof platformCoverChoice.zhihu === "number" ? { coverMediaIdx: platformCoverChoice.zhihu } : {}),
          },
          baijiahao: {
            ...(typeof platformCoverChoice.baijiahao === "number" ? { coverMediaIdx: platformCoverChoice.baijiahao } : {}),
          },
        },
      });
      const initialJob = res.job;
      const buffered = initialJob?.jobId ? bufferedJobStates.get(initialJob.jobId) : null;
      if (initialJob?.jobId) bufferedJobStates.delete(initialJob.jobId);
      applyJobState(buffered || initialJob);
      if (activeJob && activeJob.status === "running") {
        startJobPoll(activeJob.jobId);
      }
    } catch (e) {
      running = false;
      stopJobPoll();
      syncSubmitBtn();
      toast(e?.message || "发起发布任务失败");
    }
  };

  const needsArticleCoverConfirm = () => {
    if ((opts.source || "article") !== "article") return false;
    if (typeof opts.hasCover === "boolean") return !opts.hasCover;
    return media.length === 0 || !media.some((m) => m.role === "cover");
  };

  const confirmMissingCoverAndPublish = (overrideTargets = null) => {
    if (!needsArticleCoverConfirm()) {
      void runPublish(overrideTargets);
      return;
    }
    const noMediaAtAll = media.length === 0;
    const msgText = noMediaAtAll
      ? "当前文章还没有配封面（也暂无任何配图），发布到公众号、X 或社区时将缺少封面展示。是否确定继续发布？"
      : "当前文章还没有专门配封面（将临时使用正文首图作为默认封面）。是否确定继续发布？";
    let confirmDlg = null;
    const confirmBody = el("div", { class: "col", style: { gap: "8px" } },
      el("p", { style: { margin: 0, fontSize: "13px", lineHeight: "1.6" } }, msgText)
    );
    confirmDlg = showStackedModal("⚠️ 文章还没有配封面", confirmBody, [
      el("button", {
        type: "button",
        class: "btn",
        onClick: () => {
          confirmDlg?.close?.();
          if (typeof opts.onAddCover === "function") {
            closeModal();
            opts.onAddCover();
          }
        },
      }, typeof opts.onAddCover === "function" ? "去配封面" : "返回修改"),
      el("button", {
        type: "button",
        class: "btn btn-primary",
        onClick: () => {
          confirmDlg?.close?.();
          void runPublish(overrideTargets);
        },
      }, "确定发布"),
    ]);
  };

  submitBtn.addEventListener("click", () => confirmMissingCoverAndPublish(null));

  const summaryLineBox = el("div", { class: "pub-summary-line" });

  const openHumanizeDialog = () => {
    const srcText = curMarkdown || curPlain;
    if (!srcText.trim()) return toast("当前没有可润色的正文内容");
    let intensity = "medium";
    let runningH = false;
    let resultText = "";
    let resultWarn = "";
    let dlg = null;

    const statusLine = el("div", { class: "muted", style: { fontSize: "12px" } }, "保留所有图片、代码块与事实数据，只清理生硬 AI 腔调。");
    const previewTa = el("textarea", {
      class: "input",
      rows: "11",
      placeholder: "点击「开始去 AI 味」后，这里会显示润色后的正文，可直接微调再应用。",
      style: { width: "100%", fontFamily: "inherit", fontSize: "13px", lineHeight: "1.65", resize: "vertical" },
      onInput: (e) => { resultText = e.target.value; },
    });
    const writeBackChk = typeof opts.onApplyHumanized === "function" ? el("input", { type: "checkbox", checked: false }) : null;

    const intensityBtns = [
      { id: "gentle", label: "温和（微调）" },
      { id: "medium", label: "标准（推荐）" },
      { id: "deep", label: "深度（口语自然）" },
    ];
    const seg = el("div", { class: "ic-ts-seg" });
    const renderSeg = () => {
      clear(seg);
      for (const item of intensityBtns) {
        seg.appendChild(el("button", {
          type: "button",
          class: "ic-ts-seg-btn" + (intensity === item.id ? " is-active" : ""),
          disabled: runningH,
          onClick: () => { intensity = item.id; renderSeg(); },
        }, item.label));
      }
    };
    renderSeg();

    const applyBtn = el("button", {
      type: "button",
      class: "btn btn-primary",
      disabled: true,
      onClick: () => {
        const next = String(previewTa.value || resultText || "").trim();
        if (!next) return;
        if (initMarkdown) {
          curMarkdown = next;
          curPlain = defaultPlainBody(next, "");
        } else {
          curPlain = next;
        }
        humanizedMeta = { intensity };
        if (writeBackChk?.checked && typeof opts.onApplyHumanized === "function") {
          opts.onApplyHumanized(next);
        }
        renderSummaryLine();
        renderTuning();
        schedulePreflight();
        inkFeedback("已应用去 AI 味润色", { icon: "spark", tone: "seal" });
        dlg?.close?.();
      },
    }, "应用到本次发布");

    const runBtn = el("button", {
      type: "button",
      class: "btn btn-sm btn-primary",
      onClick: async () => {
        if (runningH) return;
        runningH = true;
        runBtn.disabled = true;
        runBtn.textContent = "⏳ 正在润色…";
        statusLine.textContent = "正在调用文本模型去除 AI 痕迹（自动保护图片与代码块）…";
        renderSeg();
        try {
          const res = await api("POST", "/api/article/humanize", {
            title: initTitle,
            content: srcText,
            intensity,
          });
          resultText = String(res?.text || "").trim();
          resultWarn = String(res?.warning || "").trim();
          previewTa.value = resultText;
          applyBtn.disabled = !resultText;
          statusLine.textContent = resultWarn
            ? `⚠️ ${resultWarn}`
            : `✅ 润色完成（${res?.model || "AI"}，已保护 ${res?.protectedCount || 0} 处图片/代码块）`;
        } catch (e) {
          statusLine.textContent = `❌ ${e?.message || "润色失败，请检查模型配置"}`;
        } finally {
          runningH = false;
          runBtn.disabled = false;
          runBtn.textContent = "✨ 重新润色";
          renderSeg();
        }
      },
    }, "✨ 开始去 AI 味");

    const hBody = el("div", { class: "col", style: { gap: "10px", maxWidth: "600px" } },
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", flexWrap: "wrap", gap: "8px" } },
        seg,
        runBtn
      ),
      statusLine,
      previewTa,
      writeBackChk ? el("label", { class: "row", style: { gap: "6px", fontSize: "12px" } }, writeBackChk, "同时写回当前文章编辑器") : null
    );
    dlg = showStackedModal("✨ 发布前去 AI 味轻量润色", hBody, [
      el("button", { type: "button", class: "btn", onClick: () => dlg?.close?.() }, "取消"),
      applyBtn,
    ]);
  };

  const renderSummaryLine = () => {
    clear(summaryLineBox);
    const plainLen = Array.from(curPlain).length;
    const plainSnippet = plainLen > 0
      ? (plainLen > 72 ? `${Array.from(curPlain).slice(0, 72).join("")}…` : curPlain)
      : "";
    const summaryParts = [
      plainLen > 0 ? `已带入正文 ${plainLen} 字` : "无正文",
      initTags.length > 0 ? `${initTags.length} 个话题` : "",
      `${media.length} 张配图`,
      "外部平台仅写入草稿箱，绝不自动群发",
    ].filter(Boolean);
    const missingCoverNotice = needsArticleCoverConfirm()
      ? el("div", {
          class: "badge",
          style: {
            alignSelf: "flex-start",
            marginTop: "2px",
            background: "color-mix(in srgb, #d97706 12%, var(--surface))",
            borderColor: "color-mix(in srgb, #d97706 35%, var(--line))",
            color: "#9a5404",
            fontSize: "11.5px",
          },
        }, media.length === 0 ? "⚠️ 文章还没有配封面" : "⚠️ 尚未设置专门封面（将使用正文首图）")
      : null;

    summaryLineBox.append(
      ...[
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
          el("strong", null, initTitle),
          plainLen > 0 ? el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
            humanizedMeta ? el("span", { class: "pub-plat-badge" }, "✨ 已去 AI 味") : null,
            humanizedMeta ? el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => {
                curMarkdown = initMarkdown;
                curPlain = initPlain;
                humanizedMeta = null;
                renderSummaryLine();
                renderTuning();
                schedulePreflight();
                pulseAnchor(null, "muted");
              },
            }, "恢复原文") : null,
            el("button", {
              type: "button",
              class: "btn btn-sm",
              title: "发布前用 AI 清理生硬套话，严格保留图片与事实",
              onClick: openHumanizeDialog,
            }, humanizedMeta ? "重新润色" : "✨ 去 AI 味")
          ) : null
        ),
        plainSnippet ? el("div", { class: "pub-summary-preview muted" }, plainSnippet) : null,
        el("span", { class: "muted", style: { fontSize: "11.5px" } }, summaryParts.join(" · ")),
        missingCoverNotice,
      ].filter(Boolean)
    );
  };
  renderSummaryLine();

  const loginProfileTip = el("div", {
    class: "muted",
    style: { fontSize: "11.5px", lineHeight: "1.45", padding: "0 2px" },
  }, "登录态跟随当前浏览器；如需换号请在对应网页切换，运营多号建议为每个账号建一个独立浏览器配置文件（Profile）隔离。");

  const noteDualHint = (opts.source === "post" || opts.source === "canvas_xhs")
    ? el("div", {
        class: "muted",
        style: { fontSize: "11.5px", lineHeight: "1.45", padding: "0 2px" },
      }, "💡 图文笔记支持同时勾选「小红书图文」「抖音图文」与「微信公众号（贴图/小绿书）」，一键同步到草稿箱/待发编辑页。")
    : null;

  const pacingTip = el("div", {
    class: "pub-status-bar muted",
    style: { fontSize: "12px", lineHeight: "1.5", justifyContent: "flex-start", gap: "6px" },
  }, "🛡️ 推荐通过浏览器扩展存入草稿箱再手动检查发布；批量发稿请错峰、避免短时间高频连发，保护账号安全。");

  const aiComplianceTip = el("div", {
    class: "muted",
    style: { fontSize: "11.5px", lineHeight: "1.45", padding: "0 2px" },
  }, "平台发布提醒：按《人工智能生成合成内容标识办法》（GB 45438-2025），公开发布前请勾选平台 AI 生成或辅助标识。");

  const wxComplianceBox = el("div", {
    class: "pub-tune-card hidden",
    style: {
      gap: "6px",
      padding: "10px 12px",
      borderRadius: "8px",
      border: "1px solid var(--line, #e5e0d5)",
      background: "var(--surface, #ffffff)",
    },
    role: "region",
    "aria-label": "公众号发布前合规自检",
  });
  let lastWxLintSig = "";
  renderWeixinComplianceLint = () => {
    const result = lintWeixinCompliance({
      title: initTitle,
      content: curPlain || curMarkdown,
      targets: Array.from(selected),
    });
    if (!result.active) {
      if (lastWxLintSig !== "inactive") {
        lastWxLintSig = "inactive";
        wxComplianceBox.classList.add("hidden");
        clear(wxComplianceBox);
        aiComplianceTip.classList.remove("hidden");
      }
      return;
    }
    const sig = JSON.stringify({
      clean: result.clean,
      items: result.items.map((it) => `${it.level}:${it.code}:${it.message}`),
    });
    if (sig === lastWxLintSig) return;
    lastWxLintSig = sig;
    aiComplianceTip.classList.add("hidden");
    wxComplianceBox.classList.remove("hidden");
    clear(wxComplianceBox);

    const warnCount = result.items.filter((it) => it.level === "warn").length;
    const head = el("div", {
      style: {
        display: "flex",
        alignItems: "center",
        justifyContent: "space-between",
        gap: "8px",
        fontSize: "12px",
        fontWeight: "600",
        color: warnCount > 0 ? "#9a5404" : "#2e7d32",
      },
    },
      el("span", null, warnCount > 0 ? `公众号合规预检（${warnCount} 项提醒，不阻断发布）` : "公众号合规预检（未发现常见限流风险）"),
      el("span", {
        style: {
          fontSize: "11px",
          fontWeight: "500",
          padding: "1px 7px",
          borderRadius: "999px",
          background: warnCount > 0 ? "#fff3e0" : "#e8f5e9",
          color: warnCount > 0 ? "#9a5404" : "#2e7d32",
          whiteSpace: "nowrap",
        },
      }, "非阻断")
    );

    const listEl = el("div", { class: "col", style: { gap: "4px", marginTop: "2px" } });
    for (const item of result.items) {
      let bg = "#f4f6fa";
      let fg = "#2b4368";
      let icon = "ℹ";
      if (item.level === "warn") {
        bg = "#fff8eb";
        fg = "#8a4b00";
        icon = "⚠";
      } else if (item.level === "ok") {
        bg = "#eef7ef";
        fg = "#256628";
        icon = "✓";
      }
      listEl.appendChild(el("div", {
        style: {
          display: "flex",
          alignItems: "flex-start",
          gap: "6px",
          fontSize: "11.5px",
          lineHeight: "1.45",
          padding: "5px 8px",
          borderRadius: "6px",
          background: bg,
          color: fg,
        },
      },
        el("span", { "aria-hidden": "true", style: { flexShrink: "0", fontWeight: "700" } }, icon),
        el("span", null, item.message)
      ));
    }

    wxComplianceBox.append(head, listEl);
  };
  renderWeixinComplianceLint();

  const body = el("div", { class: "col pub-modal-body", style: { gap: "10px" } },
    ...[
      summaryLineBox,
      statusBar,
      dupWarnLine,
      guideHost,
      platformGrid,
      loginProfileTip,
      noteDualHint,
      tuningBox,
      preflightBox,
      pacingTip,
      wxComplianceBox,
      aiComplianceTip,
      progressBox,
    ].filter(Boolean)
  );

  const cleanup = () => {
    stopJobPoll();
    if (preflightTimer) {
      clearTimeout(preflightTimer);
      preflightTimer = null;
    }
    if (typeof unsubEvents === "function") {
      unsubEvents();
      unsubEvents = null;
    }
  };

  unsubEvents = onEvent((msg) => {
    if (!body.isConnected) {
      cleanup();
      return;
    }
    if (msg?.type !== "publisher") return;
    const ev = msg.data || {};
    if (ev.event === "weixin_keepalive_updated" && ev.weixinKeepAlive) {
      statusData = { ...statusData, connected: true, weixinKeepAlive: ev.weixinKeepAlive };
      statusLoaded = true;
      renderWxKeepAliveBar();
    } else if (ev.event === "connected" || ev.event === "disconnected" || ev.event === "auth_updated") {
      const wasConnected = Boolean(statusData.connected);
      api("GET", "/api/publisher/status").then((s) => {
        statusData = s || statusData;
        statusLoaded = true;
        if (statusData.connected) {
          guideExpanded = false;
          if (!wasConnected && ev.event === "connected") {
            toast("🎉 浏览器发布助手已连接，正在检测平台登录状态…");
            api("POST", "/api/publisher/check-auth", {}).then((fresh) => {
              if (!body.isConnected) return;
              statusData = fresh || statusData;
              renderStatusBar();
              renderGuideHost();
              renderPlatforms();
              renderWxKeepAliveBar();
            }).catch(() => {});
          }
        }
        renderStatusBar();
        renderGuideHost();
        renderPlatforms();
        renderWxKeepAliveBar();
      }).catch(() => {});
    } else if (ev.event === "job_progress" && ev.jobId && ev.job) {
      if (activeJob && ev.jobId === activeJob.jobId) {
        applyJobState(ev.job);
      } else {
        bufferedJobStates.set(ev.jobId, ev.job);
      }
    }
  });

  const modalTitle = opts.source === "article"
    ? "🚀 发布文章（公众号 · X · 手绘风）"
    : (opts.source === "post" || opts.source === "canvas_xhs"
        ? "🚀 发布笔记（小红书 · 抖音图文 · 公众号贴图 · X · 手绘风）"
        : "🚀 发布与多平台草稿同步");
  showModal(modalTitle, body, [
    el("button", { type: "button", class: "btn", onClick: () => { cleanup(); closeModal(); } }, "关闭"),
    submitBtn,
  ], {
    onClose: cleanup,
  });

  renderStatusBar();
  renderGuideHost();
  renderPlatforms();
  renderWxKeepAliveBar();
  renderTuning();
  schedulePreflight();

  // Fetch live Handraw forum boards asynchronously (#297).
  api("GET", "/api/publisher/handraw-boards").then((res) => {
    if (!body.isConnected) return;
    const list = Array.isArray(res?.items) ? res.items.filter((x) => x && x.id) : [];
    if (list.length > 0) {
      handrawBoards = list;
      const savedBoard = loadSavedHandrawBoard("");
      if (savedBoard && handrawBoards.some((b) => b.id === savedBoard)) {
        handrawBoard = savedBoard;
      } else if (!handrawBoards.some((b) => b.id === handrawBoard)) {
        handrawBoard = handrawBoards[0].id;
      }
      renderTuning();
    }
  }).catch(() => {});

  // Fetch live broker status asynchronously.
  try {
    statusData = await api("GET", "/api/publisher/status");
    statusLoaded = true;
    guideExpanded = !statusData.connected && !isPublisherTransientDisconnect(statusData);
    renderStatusBar();
    renderGuideHost();
    renderPlatforms();
    renderWxKeepAliveBar();
    if (statusData.connected) {
      api("POST", "/api/publisher/check-auth", {}).then((fresh) => {
        if (!body.isConnected) return;
        statusData = fresh || statusData;
        renderStatusBar();
        renderGuideHost();
        renderPlatforms();
        renderWxKeepAliveBar();
      }).catch(() => {});
    }
  } catch {
    statusLoaded = true;
    guideExpanded = true;
    renderStatusBar();
    renderGuideHost();
    renderWxKeepAliveBar();
  }
}
