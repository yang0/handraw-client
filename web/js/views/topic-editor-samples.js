// 样稿挑拣台（支持「选题主编」与「专栏写手」双角色 + 3 秒速读体检 + 折叠目录树 + 键盘/自动翻篇无痛精挑）(#878, #897, #900, #908)
import { api, clear, el, inkFeedback, localImg, openURL, showStackedModal, toast, viralCoverImg } from "../api.js";
import { createHandrawLoaderOverlay } from "../handraw-loader.js";
import { createArticleTreePicker, fetchArticleVaultNotesTree } from "./article-tree-picker.js";

export { fetchArticleVaultNotesTree };

export const POS_REASON_TAGS = [
  "反常识戳痛点",
  "一眼能画出画面",
  "收藏型强干货",
  "评论区天然有争议",
  "标题3秒钩子强",
  "极度贴合我人设",
];

export const NEG_REASON_TAGS = [
  "太大太空假大空",
  "太像营销号套路",
  "全是抽象概念画不出",
  "正确废话没新意",
  "和我人设风格不符",
  "审美疲劳老掉牙",
];

export const WRITER_POS_REASON_TAGS = [
  "开篇抓人",
  "短句呼吸感",
  "观点犀利不端着",
  "案例具体有画面",
  "口语像朋友聊天",
  "克制留白",
];

export const WRITER_NEG_REASON_TAGS = [
  "AI 味太重",
  "结尾强行升华",
  "空话套话多",
  "爹味说教",
  "结构太八股",
];

const COMMON_AI_SLOP_WORDS = [
  "值得注意的是",
  "总而言之",
  "综上所述",
  "赋能",
  "抓手",
  "闭环",
  "底层逻辑",
  "是一把双刃剑",
  "不言而喻",
  "毋庸置疑",
  "众所周知",
  "换言之",
];

const SOURCE_TABS = [
  { id: "all", label: "🗂 全部素材" },
  { id: "article", label: "📰 本地文章" },
  { id: "vault", label: "🔥 爆款库" },
  { id: "windvane", label: "🧭 每日风向标" },
  { id: "radar", label: "📡 对标雷达" },
  { id: "archive", label: "🗂 已购档案" },
  { id: "works", label: "🖼️ 我的作品" },
];

const SORT_OPTIONS = [
  { id: "recommended", label: "✨ 综合推荐" },
  { id: "newest", label: "🕒 最新" },
  { id: "likes", label: "👍 高赞" },
  { id: "collects", label: "⭐ 高藏" },
  { id: "outlier", label: "🔥 爆款倍率" },
  { id: "comments", label: "💬 多评" },
];

const PLATFORM_LABELS = {
  xiaohongshu: "小红书",
  douyin: "抖音",
  wechat_article: "公众号",
  wechat_gallery: "小绿书",
  wechat_channels: "视频号",
  bilibili: "B站",
  x: "X / 推特",
  x_article: "X 长文",
  youtube: "YouTube",
  windvane: "每日风向标",
  video_script: "短视频口播",
  general: "通用写作",
  other: "其他",
};

const SOURCE_LABELS = {
  radar: "📡 雷达",
  self: "🏠 主号实战",
  vault: "🔥 爆款库",
  windvane: "🧭 每日风向标",
  archive: "🗂 已购档案",
  works: "🖼️ 我的作品",
  article: "📰 文章库",
  url: "🔗 网页链接",
  manual: "✍️ 手动文稿",
  text: "✍️ 手动文稿",
};

function prefersReducedMotion() {
  try {
    return Boolean(typeof window !== "undefined" && window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches);
  } catch {
    return false;
  }
}

function fmtNum(n) {
  const v = Number(n || 0);
  if (!Number.isFinite(v) || v <= 0) return "0";
  if (v >= 100000) return `${Math.round(v / 10000)}万`;
  if (v >= 10000) return `${(v / 10000).toFixed(1).replace(/\.0$/, "")}万`;
  return String(Math.round(v));
}

function fmtDateShort(iso) {
  if (!iso) return "";
  try {
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return String(iso).slice(0, 10);
    const mm = String(d.getMonth() + 1).padStart(2, "0");
    const dd = String(d.getDate()).padStart(2, "0");
    return `${d.getFullYear()}-${mm}-${dd}`;
  } catch {
    return "";
  }
}

function platName(p) {
  const k = String(p || "").toLowerCase().trim();
  return PLATFORM_LABELS[k] || (p ? String(p) : "");
}

function normTitle(s) {
  return String(s || "").trim().toLowerCase().replace(/\s+/g, " ");
}

export function candKey(it) {
  if (!it) return "";
  return `${it.sourceType || "local"}:${it.id || it.sourceUrl || it.title || ""}`;
}

function coverSrcFor(it) {
  if (it?.coverPath) return localImg(it.coverPath);
  if (it?.coverUrl) return viralCoverImg(it.coverUrl);
  return "";
}

const VIDEO_PLATFORMS = new Set([
  "douyin",
  "wechat_channels",
  "bilibili",
  "youtube",
  "video_script",
]);

/**
 * Detects whether a candidate item represents a video post eligible for `🎙 提取字幕` (#909).
 */
export function isVideoCandidateItem(item) {
  if (!item || typeof item !== "object") return false;
  if (item.hasVideo === true) return true;
  if (String(item.mediaType || "").toLowerCase() === "video") return true;
  if (String(item.videoPath || "").trim() || String(item.videoUrl || "").trim()) return true;
  const plat = String(item.platform || "").toLowerCase().trim();
  return VIDEO_PLATFORMS.has(plat);
}

/**
 * Combines caption/body prose with any extracted spoken video `transcript` so feeding 👍/🚫
 * into Topic Editor or Writer Persona always includes the spoken script (#909).
 */
export function composeItemFullAndTranscript(item, { role = "editor", baseText = "" } = {}) {
  if (!item) return String(baseText || "").trim();
  const tr = String(item.transcript || "").trim();
  const base = String(baseText || item.fullText || item.content || item.summary || "").trim();
  if (!tr) return base;
  if (!base || base === tr || tr.includes(base)) return tr;
  if (base.includes(tr)) return base;
  if (role === "writer") {
    // If video caption is just a short title/hashtags (<60 meaningful chars), feed pure spoken script
    // so writer sentence-length & rhythm stylometry aren't skewed by hashtag lines.
    if (countMeaningfulChars(base) < 60) return tr;
    return `${base}\n\n${tr}`;
  }
  return `${base}\n\n【视频口播逐字稿】\n${tr}`;
}

/**
 * Calls unified `POST /api/topic-editors/samples/extract-transcript`, mutates `item.transcript`
 * (and `item.videoPath` when returned), and invalidates any cached body entry (#909).
 */
export async function extractSampleVideoTranscript(item, { force = false, contentCache = null } = {}) {
  if (!item) throw new Error("请先选择一条视频素材");
  const res = await api("POST", "/api/topic-editors/samples/extract-transcript", {
    sourceType: item.sourceType || "vault",
    id: item.id || "",
    platform: item.platform || "",
    sourceUrl: item.sourceUrl || "",
    videoUrl: item.videoUrl || "",
    videoPath: item.videoPath || "",
    title: item.title || "",
    force: Boolean(force),
  });
  const script = String(res?.transcript || res?.cleanScript || res?.rawText || "").trim();
  item.hasVideo = true;
  if (res?.videoPath) {
    item.videoPath = String(res.videoPath).trim();
  }
  if (script) {
    item.transcript = script;
  }
  if (contentCache && typeof contentCache.delete === "function") {
    contentCache.delete(candKey(item));
  }
  return {
    ...(res || {}),
    transcript: script,
    charCount: Number(res?.charCount ?? script.length) || 0,
  };
}

async function openExternalURL(url) {
  const u = String(url || "").trim();
  if (!u || !/^https?:\/\//i.test(u)) return;
  try {
    await openURL(u);
  } catch {
    window.open(u, "_blank", "noopener,noreferrer");
  }
}

function stripMarkdownForReading(raw) {
  let s = String(raw || "").replace(/\r\n/g, "\n");
  // Strip YAML frontmatter if at top of markdown file
  if (s.startsWith("---\n")) {
    const endIdx = s.indexOf("\n---\n", 4);
    if (endIdx > 0 && endIdx < 800) {
      s = s.slice(endIdx + 5);
    }
  }
  s = s
    .replace(/!\[([^\]]*)\]\([^)]+\)/g, "")
    .replace(/\[([^\]]+)\]\([^)]+\)/g, "$1")
    .replace(/^#{1,6}\s+/gm, "")
    .replace(/\*\*([^*]+)\*\*/g, "$1")
    .replace(/`([^`]+)`/g, "$1")
    .replace(/^>\s?/gm, "");
  return s.trim();
}

function countMeaningfulChars(text) {
  const m = String(text || "").match(/[\u4e00-\u9fffA-Za-z0-9]/g);
  return m ? m.length : 0;
}

/**
 * Deterministic 3-second skimming vitals for prose/topic candidates (WebKit 15 safe).
 */
export function computeQuickProseVitals(rawText, extraBannedWords = []) {
  const cleaned = stripMarkdownForReading(rawText);
  const meaningfulChars = countMeaningfulChars(cleaned);
  const paragraphs = cleaned
    .split(/\n{2,}|\n/)
    .map((ln) => ln.trim())
    .filter(Boolean);

  const rawSentences = cleaned
    .split(/[。！？!?；;\n]+/)
    .map((seg) => seg.trim())
    .filter((seg) => countMeaningfulChars(seg) >= 2);

  let totalSentChars = 0;
  let shortCount = 0;
  for (const seg of rawSentences) {
    const len = countMeaningfulChars(seg);
    totalSentChars += len;
    if (len <= 15) shortCount++;
  }
  const sentenceCount = rawSentences.length;
  const avgSentenceLen = sentenceCount > 0 ? Math.max(1, Math.round(totalSentChars / sentenceCount)) : 0;
  const shortRatioPct = sentenceCount > 0 ? Math.round((shortCount / sentenceCount) * 100) : 0;

  const watchWords = Array.from(
    new Set([
      ...COMMON_AI_SLOP_WORDS,
      ...(Array.isArray(extraBannedWords) ? extraBannedWords : []).map((w) => String(w || "").trim()).filter((w) => w.length >= 2),
    ])
  );
  const slopHits = [];
  for (const w of watchWords) {
    if (cleaned.includes(w)) {
      slopHits.push(w);
      if (slopHits.length >= 4) break;
    }
  }
  const hasConcreteNumbers = /\d+(?:\.\d+)?(?:%|万|倍|天|小时|分钟|年|个|篇|条|元)/.test(cleaned);

  return {
    cleaned,
    paragraphs,
    charCount: cleaned.length,
    meaningfulChars,
    sentenceCount,
    avgSentenceLen,
    shortRatioPct,
    slopHits,
    hasConcreteNumbers,
    excerpt: paragraphs.join(" ").slice(0, 120),
  };
}

/**
 * Shared pool fetcher for both Topic Editor and Writer Persona.
 * Annotates client-side `alreadySampled` for writers so `隐藏已喂` & stamps work identically.
 */
export async function fetchSamplePoolForPersona({
  role = "editor",
  personaId = "",
  existingSamples = [],
  source = "all",
  query = "",
  platform = "all",
  folder = "all",
  accountId = "all",
  sort = "recommended",
  onlyHot = false,
  preferComments = false,
  excludeSampled = false,
  limit = 0,
} = {}) {
  const isWriter = role === "writer";
  const effLimit = Number(limit) > 0 ? Number(limit) : (source && source !== "all" ? 120 : 60);
  const qs = new URLSearchParams();
  qs.set("source", source || "all");
  qs.set("limit", String(effLimit));
  if (!isWriter && personaId) {
    qs.set("editorId", personaId);
  }
  if (platform && platform !== "all") qs.set("platform", platform);
  if (folder && folder !== "all") qs.set("folder", folder);
  if (accountId && accountId !== "all") qs.set("accountId", accountId);
  if (sort) qs.set("sort", sort);
  if (String(query || "").trim()) qs.set("q", String(query || "").trim());
  if (onlyHot) qs.set("onlyHot", "1");
  if (preferComments) qs.set("preferComments", "1");
  if (!isWriter && excludeSampled) qs.set("excludeSampled", "1");

  const res = await api("GET", `/api/topic-editors/local-pool?${qs.toString()}`);
  let items = Array.isArray(res?.items) ? res.items : [];

  if (Array.isArray(existingSamples) && existingSamples.length > 0) {
    const bySourceId = new Map();
    const byTitle = new Map();
    for (const sm of existingSamples) {
      if (!sm) continue;
      const pol = sm.isPositive === false ? "negative" : "positive";
      const sid = String(sm.sourceId || "").trim();
      if (sid) bySourceId.set(sid, pol);
      const nt = normTitle(sm.title);
      if (nt) byTitle.set(nt, pol);
    }
    items = items.map((it) => {
      if (it.alreadySampled) return it;
      const sid = String(it.id || "").trim();
      const hitPol = (sid && bySourceId.get(sid)) || byTitle.get(normTitle(it.title)) || "";
      if (!hitPol) return it;
      return {
        ...it,
        alreadySampled: true,
        sampledPolarity: hitPol,
      };
    });
  }

  if (excludeSampled) {
    items = items.filter((it) => !it.alreadySampled);
  }

  return {
    items,
    counts: res?.counts || { radar: 0, vault: 0, windvane: 0, archive: 0, works: 0, articles: 0, withComments: 0 },
    platforms: res?.platforms && typeof res.platforms === "object" ? res.platforms : {},
    articleFolders: Array.isArray(res?.articleFolders) ? res.articleFolders : [],
    articleVaults: Array.isArray(res?.articleVaults) ? res.articleVaults : [],
    activeVaultDir: String(res?.activeVaultDir || ""),
    radarAccounts: Array.isArray(res?.radarAccounts) ? res.radarAccounts : [],
    sampledIds: res?.sampledIds && typeof res.sampledIds === "object" ? res.sampledIds : {},
  };
}

/**
 * Lazily fetches full Markdown from `/api/article/vault/file` for local Article Vault notes.
 */
export async function loadFullSampleItemContent(item, cacheMap = null) {
  if (!item) return "";
  const key = candKey(item);
  if (item.sourceType === "article" && item.id) {
    if (cacheMap && key && cacheMap.has(key)) {
      return cacheMap.get(key) || "";
    }
    try {
      const fr = await api("GET", `/api/article/vault/file?path=${encodeURIComponent(item.id)}`);
      const full = String(fr?.content || item.fullText || item.summary || "").trim();
      if (cacheMap && key && full) cacheMap.set(key, full);
      return full;
    } catch {
      // Fallback to local-pool preview
    }
  }
  // Always compose dynamically for non-article items so newly extracted video `item.transcript` is never stale
  return composeItemFullAndTranscript(item, { role: "editor" });
}

/**
 * Fetches readable full-text preview from an external URL before the user decides 👍 vs 🚫.
 */
export async function fetchUrlArticlePreview(rawUrl) {
  const clean = String(rawUrl || "").trim();
  if (!clean) throw new Error("请先粘贴文章链接");
  const res = await api("POST", "/api/article/import", { url: clean });
  return {
    title: String(res?.title || clean).trim(),
    content: String(res?.content || "").trim(),
    platform: String(res?.platform || "").trim(),
    author: String(res?.author || "").trim(),
  };
}

/**
 * Pre-screens up to 30 candidates:
 * - Editor: calls `/api/topic-editors/{id}/samples/ai-recommend`
 * - Writer: runs instant client-side stylometry & AI-slop pre-screener (never 404s on topic-editor endpoint!)
 */
export async function screenSampleCandidatesForPersona({
  role = "editor",
  persona = null,
  candidates = [],
  modelRef = "",
} = {}) {
  const pool = (Array.isArray(candidates) ? candidates : []).slice(0, 30);
  if (!pool.length) {
    return { summary: "当前没有可初筛的候选样稿", recommendations: [], mode: "empty" };
  }

  if (role !== "writer" && persona?.id) {
    const res = await api("POST", `/api/topic-editors/${encodeURIComponent(persona.id)}/samples/ai-recommend`, {
      items: pool,
      maxPositive: 5,
      maxNegative: 2,
      modelRef: modelRef || "",
    });
    return {
      summary: String(res?.summary || ""),
      recommendations: Array.isArray(res?.recommendations) ? res.recommendations : [],
      mode: String(res?.mode || "ai"),
    };
  }

  // Writer deterministic stylometry & slop pre-screener
  const banned = Array.isArray(persona?.bannedWords) ? persona.bannedWords : [];
  const scored = pool.map((it, i) => {
    const text = composeItemFullAndTranscript(it, { role: "writer" });
    const v = computeQuickProseVitals(text, banned);
    let posScore = 0;
    if (v.meaningfulChars >= 180) posScore += 30;
    else if (v.meaningfulChars >= 80) posScore += 16;
    else posScore -= 40;

    if (v.avgSentenceLen >= 10 && v.avgSentenceLen <= 24) posScore += 22;
    if (v.shortRatioPct >= 28) posScore += 14;
    if (v.hasConcreteNumbers) posScore += 10;
    if (it.sourceType === "article") posScore += 12;
    if (Number(it.likes || 0) >= 300 || Number(it.collects || 0) >= 150) posScore += 8;
    posScore -= v.slopHits.length * 24;

    let negScore = 0;
    if (v.meaningfulChars >= 50) {
      negScore += v.slopHits.length * 28;
      if (v.avgSentenceLen >= 34) negScore += 22;
      if (v.shortRatioPct <= 12 && v.sentenceCount >= 4) negScore += 12;
    }

    return { it, idx: i + 1, v, posScore, negScore };
  });

  const posPicks = scored
    .filter((x) => x.v.meaningfulChars >= 80 && x.v.slopHits.length === 0 && x.posScore >= 25)
    .sort((a, b) => b.posScore - a.posScore)
    .slice(0, 5);

  const posSet = new Set(posPicks.map((x) => x.idx));
  const negPicks = scored
    .filter((x) => !posSet.has(x.idx) && x.v.meaningfulChars >= 50 && x.negScore >= 22)
    .sort((a, b) => b.negScore - a.negScore)
    .slice(0, 2);

  // Fallback if vault has clean notes slightly shorter or lightly mixed
  if (!posPicks.length) {
    scored
      .filter((x) => x.v.meaningfulChars >= 60)
      .sort((a, b) => b.posScore - a.posScore)
      .slice(0, 3)
      .forEach((x) => posPicks.push(x));
  }

  const recommendations = [];
  for (const x of posPicks) {
    const tags = [];
    if (x.v.shortRatioPct >= 30 || (x.v.avgSentenceLen > 0 && x.v.avgSentenceLen <= 19)) tags.push("短句呼吸感");
    if (x.v.hasConcreteNumbers) tags.push("案例具体有画面");
    if (!tags.length) tags.push("开篇抓人");
    recommendations.push({
      idx: x.idx,
      id: x.it.id || "",
      polarity: "positive",
      reason: `正文约 ${x.v.charCount} 字，均句 ${x.v.avgSentenceLen} 字（短句占 ${x.v.shortRatioPct}%），零常见 AI 套话，适合作为代表作学习语感。`,
      reasonTags: tags,
      highlightMetric: `${x.v.charCount}字 · 均句${x.v.avgSentenceLen}字`,
    });
  }
  for (const x of negPicks) {
    const slopNote = x.v.slopHits.length ? `检出套话「${x.v.slopHits.slice(0, 2).join("、")}」` : `均句长达 ${x.v.avgSentenceLen} 字偏书面冗长`;
    recommendations.push({
      idx: x.idx,
      id: x.it.id || "",
      polarity: "negative",
      reason: `${slopNote}，适合标为避雷样稿帮写手划清红线。`,
      reasonTags: x.v.slopHits.length ? ["AI 味太重", "空话套话多"] : ["结构太八股"],
      highlightMetric: x.v.slopHits.length ? `含套话 ${x.v.slopHits.length} 处` : `均句 ${x.v.avgSentenceLen} 字`,
    });
  }

  const summary = recommendations.length
    ? `已按句长节奏与 AI 套话体检圈出 ${posPicks.length} 篇推荐代表作${negPicks.length ? `、${negPicks.length} 篇避雷反例` : ""}，点卡片即可核对原文`
    : "当前候选大多字数偏短（不足 60 字），建议切到「📰 文章库」或直接粘贴完整代表作";

  return {
    summary,
    recommendations,
    mode: "stylometry",
  };
}

/**
 * Commits staged positive/negative samples for either Topic Editor or Writer Persona,
 * strictly mapping `sourceType` codes expected by each Go endpoint.
 */
export async function commitStagedSamplesForPersona({
  role = "editor",
  persona = null,
  entries = [],
  autoCompile = true,
  modelRef = "",
  contentCache = null,
  onStep = null,
} = {}) {
  if (!persona?.id) throw new Error("请先选择要投喂的分身");
  const list = Array.isArray(entries) ? entries.filter((e) => e && e.item) : [];
  if (!list.length) throw new Error("请先挑至少 1 篇样稿");

  const normalizeTags = (rawTags, isPos, isWriter) => {
    const arr = Array.isArray(rawTags) ? rawTags : Array.from(rawTags || []);
    const clean = arr.map((t) => String(t || "").trim()).filter(Boolean);
    if (clean.length) return clean;
    if (isWriter) return isPos ? ["短句呼吸感"] : ["AI 味太重"];
    return isPos ? ["极度贴合我人设"] : ["和我人设风格不符"];
  };

  if (role !== "writer") {
    if (typeof onStep === "function") onStep(`正在读取 ${list.length} 篇所选样稿全文…`);
    const payloadItems = [];
    for (const entry of list) {
      const it = entry.item;
      let fullBody = composeItemFullAndTranscript(it, { role: "editor" });
      if (it.sourceType === "article" && it.id) {
        fullBody = await loadFullSampleItemContent(it, contentCache);
      }
      payloadItems.push({
        isPositive: Boolean(entry.isPositive),
        sourceType: it.sourceType === "article" ? "manual" : (it.sourceType || "vault"),
        sourceId: it.id || "",
        platform: it.platform || persona.platform || "",
        title: it.title || fullBody.slice(0, 28) || "参考样稿",
        content: fullBody,
        sourceUrl: it.sourceUrl || "",
        coverPath: it.coverPath || "",
        coverUrl: it.coverUrl || "",
        reasonTags: normalizeTags(entry.reasonTags, Boolean(entry.isPositive), false),
        userNote: String(entry.userNote || "").trim(),
      });
    }
    if (typeof onStep === "function") {
      onStep(autoCompile ? "正在提炼样稿特征并升级主编风格基因…" : "正在批量拆解样稿爆款基因…");
    }
    const res = await api("POST", `/api/topic-editors/${encodeURIComponent(persona.id)}/samples/batch-import`, {
      items: payloadItems,
      modelRef: modelRef || "",
      autoCompile: Boolean(autoCompile),
    });
    return {
      added: Number(res?.added || payloadItems.length),
      skippedShort: 0,
      compiled: Boolean(res?.compiled),
      editor: res?.editor || null,
      changelog: res?.changelog || "",
      compileWarning: res?.compileWarning || "",
    };
  }

  // Writer Persona sample commit (maps local-pool sourceTypes -> h_writer_persona.go sourceTypes)
  let added = 0;
  let skippedShort = 0;
  let latestWriter = null;
  let latestSamples = null;

  for (let i = 0; i < list.length; i++) {
    const entry = list[i];
    const it = entry.item;
    const isPos = Boolean(entry.isPositive);
    const reasonTags = normalizeTags(entry.reasonTags, isPos, true);
    const userNote = String(entry.userNote || "").trim();
    if (typeof onStep === "function") {
      onStep(`正在收录并拆解第 ${i + 1} / ${list.length} 篇样稿…`);
    }

    let payload;
    if (it.sourceType === "article" && it.id) {
      payload = {
        isPositive: isPos,
        sourceType: "vault",
        sourceId: it.id,
        title: it.title || "",
        reasonTags,
        userNote,
        modelRef: modelRef || "",
      };
    } else if (it.sourceType === "url" && it.sourceUrl && !String(it.fullText || it.content || "").trim()) {
      payload = {
        isPositive: isPos,
        sourceType: "url",
        sourceUrl: it.sourceUrl,
        title: it.title || "",
        reasonTags,
        userNote,
        modelRef: modelRef || "",
      };
    } else {
      const fullContent = it.sourceType === "article"
        ? await loadFullSampleItemContent(it, contentCache)
        : composeItemFullAndTranscript(it, { role: "writer" });
      const meaningful = countMeaningfulChars(fullContent);
      if (it.sourceType === "vault" && meaningful < 40) {
        if (list.length === 1) {
          throw new Error("这篇收藏正文不足 40 字（仅含短标题），写手需要至少 40 字正文才能分析句长与语感，请换一篇长文或粘贴完整正文");
        }
        skippedShort++;
        continue;
      }
      if (meaningful < 40) {
        if (list.length === 1) {
          throw new Error("样稿正文不足 40 个有效字，请挑选完整段落或长文后再投喂给写手");
        }
        skippedShort++;
        continue;
      }
      payload = {
        isPositive: isPos,
        sourceType: "text",
        sourceId: it.id || "",
        title: it.title || "",
        content: fullContent,
        sourceUrl: it.sourceUrl || "",
        reasonTags,
        userNote,
        modelRef: modelRef || "",
      };
    }

    try {
      const sRes = await api("POST", `/api/writers/${encodeURIComponent(persona.id)}/samples`, payload);
      if (sRes?.writer) latestWriter = sRes.writer;
      if (Array.isArray(sRes?.samples)) latestSamples = sRes.samples;
      added++;
    } catch (err) {
      if (list.length > 1 && /过短|40/.test(String(err?.message || ""))) {
        skippedShort++;
        continue;
      }
      throw err;
    }
  }

  if (added === 0 && skippedShort > 0) {
    throw new Error("所选样稿正文均不足 40 字，写手无法统计句长节奏，请挑选带完整正文的文章或直接粘贴原文");
  }

  let compiled = false;
  let compileWarning = "";
  if (autoCompile && added > 0) {
    if (typeof onStep === "function") {
      onStep("正在融合全部样稿，提炼升级写手风格基因…");
    }
    try {
      const cRes = await api("POST", `/api/writers/${encodeURIComponent(persona.id)}/compile`, {
        modelRef: modelRef || "",
      });
      if (cRes?.writer) latestWriter = cRes.writer;
      compiled = true;
    } catch (cErr) {
      compileWarning = cErr?.message || "自动提炼暂缓";
    }
  }

  return {
    added,
    skippedShort,
    compiled,
    writer: latestWriter,
    samples: latestSamples,
    compileWarning,
  };
}

/**
 * Open the Full-Screen Handraw Sample Curation Workbench ("样稿挑拣台").
 * Generalized for both `role: "editor"` and `role: "writer"`, with zero dropdown menus,
 * 3-second skimming vitals, lazy Markdown loading, auto-advance, and keyboard `1/2/Space` culling.
 */
export function openSampleCurationWorkbench({
  role = "",
  editor = null,
  writer = null,
  persona = null,
  existingSamples = [],
  initialStaged = [],
  initialSource = "",
  modelRef = "",
  initialTab = "library", // library | paste
  onCompleted = null,
} = {}) {
  const isWriter = role === "writer" || (!editor && Boolean(writer));
  const resolvedRole = isWriter ? "writer" : "editor";
  const targetPersona = persona || (isWriter ? writer : editor);

  if (!targetPersona?.id) {
    toast(isWriter ? "请先启用或选择一位专栏写手" : "请先启用或选择一位选题主编");
    return null;
  }

  const posTagsPool = isWriter ? WRITER_POS_REASON_TAGS : POS_REASON_TAGS;
  const negTagsPool = isWriter ? WRITER_NEG_REASON_TAGS : NEG_REASON_TAGS;
  const validSourceIds = new Set(SOURCE_TABS.map((t) => t.id));
  const startSource = validSourceIds.has(initialSource)
    ? initialSource
    : (isWriter ? "article" : "all");

  const st = {
    tab: initialTab === "paste" ? "paste" : "library",
    source: startSource,
    triedAutoFallbackAll: startSource === "all",
    platform: "all",
    folder: "all",
    accountId: "all",
    accountSearch: "",
    sort: isWriter ? "newest" : "recommended",
    query: "",
    onlyUnjudged: false,
    onlyHot: false,
    preferComments: false,
    excludeSampled: false,
    loading: true,
    items: [],
    counts: { radar: 0, vault: 0, windvane: 0, archive: 0, works: 0, articles: 0, withComments: 0 },
    platforms: {},
    articleFolders: [],
    articleVaults: [],
    activeVaultDir: "",
    radarAccounts: [],
    sampledIds: {},
    treeLoaded: false,
    treeLoading: false,
    activeKey: "",
    readerTab: "body", // body | transcript
    aiRecs: new Map(), // key -> recommendation
    aiSummary: "",
    aiMode: "",
    aiScreening: false,
    singleAnalyzingKey: "",
    staged: new Map(), // key -> { item, isPositive, reasonTags: Set<string>, userNote: string }
    skippedKeys: new Set(),
    autoCompile: true,
    importing: false,
    loadingFullKey: "",
    extractingTranscriptKey: "",
    transcriptNotices: new Map(), // key -> { tone: "ok"|"warn"|"error", text: string }
    // Paste / Drop tab state
    pasteRaw: "",
    pasteTitle: "",
    pasteUrl: "",
    pastePolarity: true,
    pasteTags: new Set(),
    pasteNote: "",
  };

  if (Array.isArray(initialStaged)) {
    for (const ent of initialStaged) {
      if (!ent?.item) continue;
      const k = candKey(ent.item);
      if (!k) continue;
      st.staged.set(k, {
        item: ent.item,
        isPositive: Boolean(ent.isPositive),
        reasonTags: new Set(Array.isArray(ent.reasonTags) ? ent.reasonTags : Array.from(ent.reasonTags || [])),
        userNote: String(ent.userNote || ""),
      });
    }
  }

  const fullContentCache = new Map();
  let dlg = null;
  let searchTimer = null;
  let searchComposing = false;
  let accountSearchComposing = false;

  // Persistent inputs so typing Chinese keywords NEVER drops focus across re-renders (HP-008)
  const persistentSearchIn = el("input", {
    class: "input te-cur-search",
    value: st.query,
    placeholder: "🔍 搜标题、正文关键词、作者…",
  });
  persistentSearchIn.addEventListener("compositionstart", () => {
    searchComposing = true;
  });
  persistentSearchIn.addEventListener("compositionend", () => {
    searchComposing = false;
    st.query = persistentSearchIn.value;
    if (isTreeMode()) {
      if (!st.query.trim()) articleTreePicker.setBodyMatchPaths(null);
      articleTreePicker.render();
    }
    clearTimeout(searchTimer);
    searchTimer = setTimeout(() => void fetchPool(), 220);
  });
  persistentSearchIn.addEventListener("input", (e) => {
    st.query = persistentSearchIn.value;
    if (searchComposing || e.isComposing) return;
    if (isTreeMode()) {
      if (!st.query.trim()) articleTreePicker.setBodyMatchPaths(null);
      articleTreePicker.render();
    }
    clearTimeout(searchTimer);
    searchTimer = setTimeout(() => void fetchPool(), 220);
  });
  persistentSearchIn.addEventListener("keydown", (e) => {
    if (searchComposing || e.isComposing || e.keyCode === 229) return;
    if (e.key === "Enter") {
      e.preventDefault();
      clearTimeout(searchTimer);
      void fetchPool();
    }
  });

  const persistentAccountSearchIn = el("input", {
    class: "input te-cur-facet-search",
    value: "",
    placeholder: "🔍 搜对标账号…",
    "aria-label": "筛选对标账号",
  });
  persistentAccountSearchIn.addEventListener("compositionstart", () => { accountSearchComposing = true; });
  persistentAccountSearchIn.addEventListener("compositionend", () => {
    accountSearchComposing = false;
    st.accountSearch = persistentAccountSearchIn.value.trim();
    renderMain();
  });
  persistentAccountSearchIn.addEventListener("input", (e) => {
    st.accountSearch = persistentAccountSearchIn.value.trim();
    if (accountSearchComposing || e.isComposing) return;
    renderMain();
  });

  async function switchArticleVaultDir(dir) {
    const clean = String(dir || "").trim();
    if (!clean) return;
    try {
      await api("POST", "/api/article/vault/root", { dir: clean });
      fullContentCache.clear();
      st.folder = "all";
      st.activeKey = "";
      st.treeLoaded = false;
      articleTreePicker.setBodyMatchPaths(null);
      inkFeedback("已切换文章库项目目录", { icon: "spark" });
      await fetchPool();
    } catch (err) {
      toast(err?.message || "切换文章库目录失败", { type: "error" });
    }
  }

  async function pickNewArticleVaultDir() {
    try {
      const picked = await api("POST", "/api/host/pick-directory", {
        title: "选择文章库项目目录",
        defaultDir: st.activeVaultDir || "",
      });
      if (picked?.cancelled || !picked?.path) return;
      await switchArticleVaultDir(picked.path);
    } catch (err) {
      toast(err?.message || "打开系统目录选择失败", { type: "error" });
    }
  }

  const shell = el("div", { class: "te-cur-shell" });
  const headerBar = el("div", { class: "te-cur-head" });
  const contentArea = el("div", { class: "te-cur-main" });
  const footerBar = el("div", { class: "te-cur-foot" });
  shell.append(headerBar, contentArea, footerBar);

  function isTreeMode() {
    return st.tab === "library" && st.source === "article";
  }

  // Client-side + server sampledIds lookup so tree nodes badge already-fed status accurately
  const existingById = new Map();
  const existingByTitle = new Map();
  if (Array.isArray(existingSamples)) {
    for (const sm of existingSamples) {
      if (!sm) continue;
      const pol = sm.isPositive === false ? "negative" : "positive";
      const sid = String(sm.sourceId || "").trim();
      if (sid) existingById.set(sid, pol);
      const nt = normTitle(sm.title);
      if (nt) existingByTitle.set(nt, pol);
    }
  }

  function getSampledPolarity(item) {
    if (!item) return "";
    if (item.alreadySampled) {
      return item.sampledPolarity === "negative" ? "negative" : "positive";
    }
    const sid = String(item.id || "").trim();
    if (sid && st.sampledIds && st.sampledIds[sid]) {
      return st.sampledIds[sid] === "negative" ? "negative" : "positive";
    }
    if (sid && existingById.has(sid)) return existingById.get(sid);
    const nt = normTitle(item.title);
    if (nt && existingByTitle.has(nt)) return existingByTitle.get(nt);
    return "";
  }

  let lastRenderedReaderKey = "";

  function refreshReaderOnly({ preserveScroll = true } = {}) {
    const splitEl = contentArea.querySelector(".te-cur-split");
    if (!splitEl) {
      renderMain();
      return;
    }
    const oldReader = splitEl.querySelector(".te-cur-reader");
    const savedPaperScroll = preserveScroll ? (oldReader?.querySelector(".te-cur-paper")?.scrollTop || 0) : 0;
    const nextReader = renderReaderPane();
    if (oldReader) oldReader.replaceWith(nextReader);
    else splitEl.appendChild(nextReader);
    if (preserveScroll && savedPaperScroll > 0) {
      const nextPaper = nextReader.querySelector(".te-cur-paper");
      if (nextPaper) nextPaper.scrollTop = savedPaperScroll;
    }
  }

  async function runExtractTranscript(item, { force = false, anchorBtn = null } = {}) {
    if (!item || st.extractingTranscriptKey) return;
    const k = candKey(item);
    st.extractingTranscriptKey = k;
    st.transcriptNotices.delete(k);
    refreshReaderOnly({ preserveScroll: true });
    try {
      const res = await extractSampleVideoTranscript(item, {
        force,
        contentCache: fullContentCache,
      });
      const stagedEntry = st.staged.get(k);
      if (stagedEntry && stagedEntry.item && stagedEntry.item !== item) {
        stagedEntry.item.transcript = item.transcript || "";
        if (item.videoPath) stagedEntry.item.videoPath = item.videoPath;
      }
      if (!res.transcript || res.charCount <= 0) {
        st.transcriptNotices.set(k, {
          tone: "warn",
          text: "未在该视频中识别到人声口播（可能是纯配乐或画面展示视频）。",
        });
        toast("该视频未识别到人声口播");
      } else {
        st.readerTab = "transcript";
        const srcLabel = res.source === "native_subtitle"
          ? "原生字幕"
          : (res.cached ? "已缓存字幕" : (res.source === "byok_asr" ? "自定义语音识别" : "AI 语音转写"));
        const durLabel = Number(res.durationSec) > 0 ? ` · ${Math.round(Number(res.durationSec))}秒` : "";
        st.transcriptNotices.set(k, {
          tone: "ok",
          text: `🎙 已提取口播逐字稿（${res.charCount} 字 · ${srcLabel}${durLabel}），投喂时会自动包含完整口播内容。`,
        });
        inkFeedback(`🎙 已提取 ${res.charCount} 字视频字幕`, { anchor: anchorBtn, tone: "seal" });
      }
    } catch (err) {
      const msg = err?.message || "提取视频字幕失败";
      st.transcriptNotices.set(k, { tone: "error", text: msg });
      toast(msg, { type: "error" });
    } finally {
      st.extractingTranscriptKey = "";
      if (dlg?.isConnected && st.tab === "library") {
        renderMain();
      }
    }
  }

  const articleTreePicker = createArticleTreePicker({
    showQuickJudge: true,
    getActiveKey: () => st.activeKey,
    getStaged: (key) => st.staged.get(key) || null,
    getSampledPolarity: (item) => getSampledPolarity(item),
    isSkipped: (key) => st.skippedKeys.has(key),
    getAIRec: (key) => st.aiRecs.get(key) || null,
    getQuery: () => st.query,
    getOnlyUnjudged: () => st.onlyUnjudged,
    getExcludeSampled: () => st.excludeSampled,
    getStagedCounts: () => stagedCounts(),
    onSelect: (item) => {
      const k = candKey(item);
      st.activeKey = k;
      st.readerTab = "body";
      articleTreePicker.syncActive(k);
      ensureLazyFullTextForActive();
      refreshReaderOnly();
    },
    onQuickJudge: (item, isPositive) => {
      const k = candKey(item);
      const on = stageItem(item, isPositive);
      if (on) advanceToNextUnjudged(k);
      else st.activeKey = k;
      articleTreePicker.syncBadges();
      refreshReaderOnly();
      renderFooter();
    },
    onPickVaultDir: () => void pickNewArticleVaultDir(),
    onClearSearch: () => {
      st.query = "";
      persistentSearchIn.value = "";
      articleTreePicker.setBodyMatchPaths(null);
      articleTreePicker.render();
      refreshReaderOnly();
    },
  });

  function visibleItems() {
    if (isTreeMode()) {
      return articleTreePicker.getVisibleItems();
    }
    if (!st.onlyUnjudged) return st.items;
    return st.items.filter((it) => {
      const k = candKey(it);
      return !getSampledPolarity(it) && !st.staged.has(k) && !st.skippedKeys.has(k);
    });
  }

  function getActiveItem() {
    const vis = visibleItems();
    if (st.activeKey) {
      const hit = vis.find((it) => candKey(it) === st.activeKey);
      if (hit) return hit;
      if (isTreeMode() && st.activeKey.startsWith("article:")) {
        const treeItem = articleTreePicker.getItemByPath(st.activeKey.slice("article:".length));
        if (treeItem) return treeItem;
      }
    }
    return vis[0] || null;
  }

  function scrollActiveCardIntoView() {
    if (isTreeMode() && st.activeKey.startsWith("article:")) {
      articleTreePicker.revealItem(st.activeKey.slice("article:".length));
      return;
    }
    requestAnimationFrame(() => {
      const cardEl = contentArea.querySelector(".te-cur-card.is-active");
      if (cardEl && typeof cardEl.scrollIntoView === "function") {
        cardEl.scrollIntoView({
          block: "nearest",
          behavior: prefersReducedMotion() ? "auto" : "smooth",
        });
      }
    });
  }

  function ensureLazyFullTextForActive() {
    const active = getActiveItem();
    if (!active || active.sourceType !== "article" || !active.id) return;
    const k = candKey(active);
    if (fullContentCache.has(k) || st.loadingFullKey === k) return;
    st.loadingFullKey = k;
    void loadFullSampleItemContent(active, fullContentCache)
      .then((full) => {
        if (full) active.fullText = full;
      })
      .finally(() => {
        if (st.loadingFullKey === k) st.loadingFullKey = "";
        if (dlg?.isConnected && st.tab === "library") {
          if (isTreeMode()) refreshReaderOnly();
          else renderMain();
        }
      });
  }

  function advanceToNextUnjudged(fromKey) {
    const vis = visibleItems();
    if (!vis.length) {
      st.activeKey = "";
      return;
    }
    const startIdx = Math.max(0, vis.findIndex((it) => candKey(it) === fromKey));
    for (let offset = 1; offset <= vis.length; offset++) {
      const cand = vis[(startIdx + offset) % vis.length];
      const ck = candKey(cand);
      if (ck !== fromKey && !getSampledPolarity(cand) && !st.staged.has(ck) && !st.skippedKeys.has(ck)) {
        st.activeKey = ck;
        st.readerTab = "body";
        ensureLazyFullTextForActive();
        scrollActiveCardIntoView();
        return;
      }
    }
    // If all items are judged, step to next item if available
    if (startIdx + 1 < vis.length) {
      st.activeKey = candKey(vis[startIdx + 1]);
      st.readerTab = "body";
      ensureLazyFullTextForActive();
      scrollActiveCardIntoView();
    }
  }

  function stageItem(item, isPositive, opts = {}) {
    const k = candKey(item);
    const existing = st.staged.get(k);
    if (existing && existing.isPositive === isPositive && !opts.forceKeep) {
      st.staged.delete(k);
      return false;
    }
    st.skippedKeys.delete(k);
    const ai = st.aiRecs.get(k);
    const defaultTags = Array.isArray(opts.reasonTags) && opts.reasonTags.length
      ? opts.reasonTags
      : (ai && ((ai.polarity === "positive") === isPositive) && Array.isArray(ai.reasonTags) ? ai.reasonTags : []);
    const defaultNote = opts.userNote != null
      ? String(opts.userNote)
      : (existing?.userNote || (ai && ((ai.polarity === "positive") === isPositive) ? ai.reason : ""));
    st.staged.set(k, {
      item,
      isPositive,
      reasonTags: new Set(defaultTags),
      userNote: defaultNote,
    });
    return true;
  }

  function stagedCounts() {
    let pos = 0;
    let neg = 0;
    for (const v of st.staged.values()) {
      if (v.isPositive) pos++;
      else neg++;
    }
    return { pos, neg, total: pos + neg };
  }

  async function fetchPool() {
    const inArticleSource = st.source === "article";
    const trimmedQ = st.query.trim();
    if (inArticleSource) {
      if (!st.treeLoaded) {
        st.treeLoading = true;
        articleTreePicker.setLoading(true);
      }
    } else {
      st.loading = true;
    }
    renderMain();
    try {
      const poolLimit = inArticleSource ? (trimmedQ ? 120 : 30) : (st.source && st.source !== "all" ? 120 : 60);
      const poolPromise = fetchSamplePoolForPersona({
        role: resolvedRole,
        personaId: targetPersona.id,
        existingSamples,
        source: st.source || "all",
        query: trimmedQ,
        platform: st.platform,
        folder: inArticleSource ? "all" : st.folder,
        accountId: st.accountId,
        sort: st.sort,
        onlyHot: inArticleSource ? false : st.onlyHot,
        preferComments: inArticleSource ? false : st.preferComments,
        excludeSampled: st.excludeSampled,
        limit: poolLimit,
      });

      const treePromise = inArticleSource && !st.treeLoaded
        ? fetchArticleVaultNotesTree().catch(() => null)
        : Promise.resolve(null);

      const [res, treeRes] = await Promise.all([poolPromise, treePromise]);

      st.counts = res.counts;
      st.platforms = res.platforms;
      st.articleFolders = res.articleFolders || [];
      st.articleVaults = res.articleVaults || [];
      st.activeVaultDir = res.activeVaultDir || "";
      st.radarAccounts = res.radarAccounts || [];
      if (res.sampledIds && typeof res.sampledIds === "object") {
        st.sampledIds = { ...st.sampledIds, ...res.sampledIds };
      }

      if (inArticleSource) {
        if (treeRes) {
          articleTreePicker.setData(treeRes);
          st.treeLoaded = true;
          if (treeRes.noteCount > 0) {
            st.counts = { ...st.counts, articles: treeRes.noteCount };
          }
          if (Array.isArray(treeRes.vaults) && treeRes.vaults.length) {
            st.articleVaults = treeRes.vaults;
          }
          if (treeRes.dir) st.activeVaultDir = treeRes.dir;
        }
        if (trimmedQ) {
          const hitPaths = new Set((res.items || []).filter((x) => x?.sourceType === "article" && x.id).map((x) => x.id));
          articleTreePicker.setBodyMatchPaths(hitPaths);
        } else {
          articleTreePicker.setBodyMatchPaths(null);
        }
      }

      const totalAny =
        Number(st.counts.articles || 0) +
        Number(st.counts.vault || 0) +
        Number(st.counts.windvane || 0) +
        Number(st.counts.radar || 0) +
        Number(st.counts.archive || 0) +
        Number(st.counts.works || 0);

      // Auto-fallback from "article" to "all" if writer's Article Vault is empty but other pools have content
      const articleCountNow = inArticleSource ? Number(st.counts.articles || 0) : res.items.length;
      if (articleCountNow === 0 && st.source !== "all" && !st.triedAutoFallbackAll && totalAny > 0 && !trimmedQ) {
        st.triedAutoFallbackAll = true;
        st.source = "all";
        return fetchPool();
      }
      st.triedAutoFallbackAll = true;
      st.items = res.items;

      if (inArticleSource) {
        articleTreePicker.setLoading(false);
        const visTree = articleTreePicker.getVisibleItems();
        if (!st.activeKey || (!visTree.some((it) => candKey(it) === st.activeKey) && !articleTreePicker.getItemByPath(st.activeKey.replace(/^article:/, "")))) {
          const first = visTree[0] || null;
          st.activeKey = first ? candKey(first) : "";
          st.readerTab = "body";
        }
      } else {
        const vis = visibleItems();
        if (!vis.some((it) => candKey(it) === st.activeKey)) {
          st.activeKey = vis[0] ? candKey(vis[0]) : "";
          st.readerTab = "body";
        }
      }
      ensureLazyFullTextForActive();
    } catch (err) {
      toast(err?.message || "读取素材库失败", { type: "error" });
    } finally {
      st.loading = false;
      st.treeLoading = false;
      articleTreePicker.setLoading(false);
      renderAll();
    }
  }

  async function runAIPreScreen(anchorBtn = null) {
    let poolToSend = [];
    if (isTreeMode()) {
      const visTree = articleTreePicker.getVisibleItems().filter((it) => !getSampledPolarity(it));
      const baseList = visTree.length ? visTree : articleTreePicker.getAllMatchingItems(30).filter((it) => !getSampledPolarity(it));
      // Prefer full-text items from local-pool if tree items haven't loaded fullText yet
      const poolById = new Map((st.items || []).map((x) => [x.id, x]));
      poolToSend = baseList.slice(0, 30).map((it) => {
        const k = candKey(it);
        const cached = fullContentCache.get(k);
        if (cached) return { ...it, fullText: cached };
        const poolHit = poolById.get(it.id);
        if (poolHit && (poolHit.fullText || poolHit.summary)) return poolHit;
        return it;
      });
      if (!poolToSend.length || poolToSend.every((x) => !x.fullText && !x.summary)) {
        try {
          const fresh = await fetchSamplePoolForPersona({
            role: resolvedRole,
            personaId: targetPersona.id,
            existingSamples,
            source: "article",
            query: st.query.trim(),
            excludeSampled: true,
            limit: 30,
          });
          if (fresh.items?.length) poolToSend = fresh.items.slice(0, 30);
        } catch {}
      }
    } else {
      const vis = visibleItems();
      const candidates = vis.filter((it) => !getSampledPolarity(it)).slice(0, 30);
      poolToSend = candidates.length ? candidates : vis.slice(0, 30);
    }
    if (!poolToSend.length) {
      toast("当前筛选条件下没有可初筛的样稿，请先放宽筛选条件");
      return;
    }
    st.aiScreening = true;
    const loader = createHandrawLoaderOverlay(contentArea, {
      title: isWriter ? "正在速读候选文稿节奏与套话密度…" : "AI 主编正在快速挑样…",
      subtitle: `正在扫描 ${poolToSend.length} 篇候选原文，帮你圈出最值得学的代表作与避雷反例`,
      sealText: "挑",
      steps: [
        { label: `读取 ${poolToSend.length} 篇候选正文与互动指标`, durationMs: 1200 },
        { label: `对照「${targetPersona.name}」的风格标准逐篇体检`, durationMs: 2200 },
        { label: "圈出推荐喜欢样稿与避雷反例", durationMs: 2800 },
      ],
    });
    try {
      const res = await screenSampleCandidatesForPersona({
        role: resolvedRole,
        persona: targetPersona,
        candidates: poolToSend,
        modelRef,
      });
      const recs = Array.isArray(res?.recommendations) ? res.recommendations : [];
      st.aiRecs.clear();
      const matchedPaths = [];
      recs.forEach((rec) => {
        const matched = poolToSend[(rec.idx || 0) - 1] || poolToSend.find((it) => it.id && it.id === rec.id);
        if (matched) {
          st.aiRecs.set(candKey(matched), rec);
          if (matched.sourceType === "article" && matched.id) {
            matchedPaths.push(matched.id);
          }
        }
      });
      st.aiSummary = String(res?.summary || "");
      st.aiMode = String(res?.mode || "ai");
      if (recs.length) {
        const firstIt = poolToSend[(recs[0].idx || 0) - 1];
        if (firstIt) {
          st.activeKey = candKey(firstIt);
          ensureLazyFullTextForActive();
        }
      }
      if (isTreeMode() && matchedPaths.length) {
        articleTreePicker.revealPaths(matchedPaths, { scrollFirst: true });
      }
      loader.finish("✨ 初筛完成！");
      await new Promise((r) => setTimeout(r, 180));
      inkFeedback(`已圈出 ${st.aiRecs.size} 篇建议样稿`, { anchor: anchorBtn, icon: "spark", tone: "seal" });
    } catch (err) {
      toast(err?.message || "初筛失败，请稍后重试", { type: "error" });
    } finally {
      loader.destroy();
      st.aiScreening = false;
      renderAll();
    }
  }

  async function runSingleAIAnalyze(item, anchorBtn = null) {
    if (!item) return;
    const k = candKey(item);
    st.singleAnalyzingKey = k;
    renderMain();
    try {
      const res = await screenSampleCandidatesForPersona({
        role: resolvedRole,
        persona: targetPersona,
        candidates: [item],
        modelRef,
      });
      const rec = Array.isArray(res?.recommendations) ? res.recommendations[0] : null;
      if (rec) {
        st.aiRecs.set(k, rec);
        inkFeedback(rec.polarity === "negative" ? "建议标为避雷" : "建议收入喜欢", { anchor: anchorBtn, icon: "spark" });
      } else {
        toast("这篇字数偏短或特征中性，你可以直接按阅读感受决定");
      }
    } catch (err) {
      toast(err?.message || "分析失败", { type: "error" });
    } finally {
      st.singleAnalyzingKey = "";
      renderAll();
    }
  }

  function acceptAllAIRecommendations(anchorBtn = null) {
    let added = 0;
    const pool = isTreeMode()
      ? Array.from(st.aiRecs.keys()).map((k) => {
          const rel = k.startsWith("article:") ? k.slice("article:".length) : "";
          return (rel && articleTreePicker.getItemByPath(rel)) || st.items.find((x) => candKey(x) === k) || null;
        }).filter(Boolean)
      : st.items;
    for (const it of pool) {
      const rec = st.aiRecs.get(candKey(it));
      if (!rec) continue;
      stageItem(it, rec.polarity !== "negative", {
        forceKeep: true,
        reasonTags: Array.isArray(rec.reasonTags) ? rec.reasonTags : [],
        userNote: rec.reason || "",
      });
      added++;
    }
    if (added > 0) {
      inkFeedback(`已一键采纳 ${added} 篇推荐`, { anchor: anchorBtn, icon: "spark", tone: "seal" });
      if (isTreeMode()) {
        articleTreePicker.syncBadges();
        refreshReaderOnly();
        renderFooter();
      } else {
        renderAll();
      }
    }
  }

  async function runBatchConfirm() {
    const entries = Array.from(st.staged.values()).map((ent) => ({
      item: ent.item,
      isPositive: ent.isPositive,
      reasonTags: Array.from(ent.reasonTags || []),
      userNote: ent.userNote || "",
    }));
    if (!entries.length || st.importing) return;
    st.importing = true;
    const willCompile = st.autoCompile;
    const loader = createHandrawLoaderOverlay(shell, {
      title: willCompile ? "正在批量投喂样稿并提炼风格基因" : "正在批量收录样稿并拆解特征",
      subtitle: `共处理 ${entries.length} 篇样稿，完成后自动记住你的偏好`,
      sealText: "炼",
      steps: willCompile
        ? [
            { label: `整理 ${entries.length} 篇所选全文与你的标记`, durationMs: 1400 },
            { label: "逐篇拆解句式节奏、钩子与避雷点", durationMs: 3600 },
            { label: `融合全部样稿，升级「${targetPersona.name}」风格底牌`, durationMs: 4600 },
          ]
        : [
            { label: `读取 ${entries.length} 篇所选全文`, durationMs: 1200 },
            { label: "拆解每篇样稿的核心特征与雷区", durationMs: 3400 },
            { label: "写入样稿库并更新计数", durationMs: 1500 },
          ],
    });
    try {
      const res = await commitStagedSamplesForPersona({
        role: resolvedRole,
        persona: targetPersona,
        entries,
        autoCompile: willCompile,
        modelRef,
        contentCache: fullContentCache,
      });
      const ver = res?.editor?.version || res?.writer?.version || "";
      loader.finish(
        res?.compiled
          ? `✨ 已投喂 ${res.added} 篇并升级至 v${ver}`
          : `✨ 已投喂 ${res.added} 篇样稿`
      );
      await new Promise((r) => setTimeout(r, 320));
      loader.destroy();
      st.importing = false;
      dlg?._closeSelf?.();
      if (typeof onCompleted === "function") {
        await onCompleted(res);
      }
      const skipMsg = res?.skippedShort > 0 ? `（另有 ${res.skippedShort} 篇不足 40 字已自动跳过）` : "";
      if (res?.compiled) {
        toast(`✨ 已投喂 ${res.added} 篇样稿并升级至 v${ver}${skipMsg}`);
      } else if (res?.compileWarning) {
        toast(`✓ 已投喂 ${res.added} 篇样稿${skipMsg}（自动提炼暂缓：${res.compileWarning}）`);
      } else {
        toast(`✓ 已投喂 ${res.added} 篇样稿并拆解特征${skipMsg}`);
      }
    } catch (err) {
      loader.destroy();
      st.importing = false;
      toast(err?.message || "投喂样稿失败，请重试", { type: "error" });
      renderAll();
    }
  }

  function renderHeader() {
    clear(headerBar);
    const tabs = el("div", { class: "te-cur-tabs", role: "tablist" },
      el("button", {
        type: "button",
        role: "tab",
        class: "te-cur-tab" + (st.tab === "library" ? " is-active" : ""),
        "aria-selected": String(st.tab === "library"),
        onClick: () => { st.tab = "library"; renderAll(); },
      }, "📚 翻阅本地库挑样"),
      el("button", {
        type: "button",
        role: "tab",
        class: "te-cur-tab" + (st.tab === "paste" ? " is-active" : ""),
        "aria-selected": String(st.tab === "paste"),
        onClick: () => { st.tab = "paste"; renderAll(); },
      }, "✍️ 粘贴 / 拖入文稿")
    );

    headerBar.append(
      el("div", { class: "te-cur-head-top" },
        el("div", { class: "te-cur-title-group" },
          el("span", { class: "te-cur-seal-mini", "aria-hidden": "true" }, "挑"),
          el("div", { class: "col", style: { gap: "2px" } },
            el("h2", { class: "te-cur-title" },
              `样稿挑拣台 · 喂养「${targetPersona.name || (isWriter ? "专栏写手" : "选题主编")}」`
            ),
            el("p", { class: "te-cur-guide" },
              "先看右侧全文与 3 秒体检指标再拍板 · 按键盘 1 喜欢 / 2 避雷 / Space 跳过，自动滑向下一篇"
            )
          )
        ),
        el("div", { class: "row", style: { gap: "10px", alignItems: "center" } },
          tabs,
          el("button", {
            type: "button",
            class: "icon-btn",
            "aria-label": "关闭挑拣台",
            onClick: () => dlg?._closeSelf?.(),
          }, "✕")
        )
      )
    );
  }

  function renderLibraryToolbar() {
    const c = st.counts || {};
    const cntMap = {
      all: (c.radar || 0) + (c.vault || 0) + (c.windvane || 0) + (c.archive || 0) + (c.works || 0) + (c.articles || 0),
      radar: c.radar || 0,
      vault: c.vault || 0,
      windvane: c.windvane || 0,
      archive: c.archive || 0,
      works: c.works || 0,
      article: c.articles || 0,
    };

    const srcRow = el("div", { class: "te-cur-src-row" },
      el("div", { class: "te-cur-src-pills" },
        ...SOURCE_TABS.map((t) =>
          el("button", {
            type: "button",
            class: "te-cur-pill" + (st.source === t.id ? " is-active" : ""),
            onClick: () => {
              if (st.source === t.id) return;
              st.source = t.id;
              // Reset cross-source filters so stale platform/folder/account never silently hide items (#903)
              st.platform = "all";
              st.folder = "all";
              st.accountId = "all";
              st.accountSearch = "";
              persistentAccountSearchIn.value = "";
              void fetchPool();
            },
          }, `${t.label} (${cntMap[t.id] || 0})`)
        )
      ),
      el("button", {
        type: "button",
        class: "btn btn-primary btn-sm te-cur-ai-btn",
        disabled: st.aiScreening || st.loading || st.treeLoading || (!visibleItems().length && !(isTreeMode() && (st.counts.articles || 0) > 0)),
        onClick: (e) => void runAIPreScreen(e.currentTarget),
      }, st.aiScreening ? "正在初筛…" : "✨ AI 帮我先初筛")
    );

    if (persistentSearchIn.value !== st.query) {
      persistentSearchIn.value = st.query;
    }

    // Tactile Sort & Platform Pill Bars (zero dropdown menus)
    const sortPills = el("div", { class: "te-cur-src-pills" },
      ...SORT_OPTIONS.map((op) =>
        el("button", {
          type: "button",
          class: "te-cur-pill" + (st.sort === op.id ? " is-active" : ""),
          onClick: () => {
            if (st.sort === op.id) return;
            st.sort = op.id;
            void fetchPool();
          },
        }, op.label)
      )
    );

    const filterRow = el("div", { class: "te-cur-filter-row" },
      persistentSearchIn,
      el("button", {
        type: "button",
        class: "te-cur-toggle" + (st.onlyUnjudged ? " is-on" : ""),
        title: "只显示还没标记喜欢/避雷/跳过、也没喂过的候选样稿",
        onClick: () => {
          st.onlyUnjudged = !st.onlyUnjudged;
          if (isTreeMode()) {
            articleTreePicker.render();
          }
          const vis = visibleItems();
          if (!vis.some((it) => candKey(it) === st.activeKey)) {
            st.activeKey = vis[0] ? candKey(vis[0]) : "";
          }
          renderAll();
        },
      }, "🎯 只看未挑"),
      el("button", {
        type: "button",
        class: "te-cur-toggle" + (st.excludeSampled ? " is-on" : ""),
        title: "隐藏已经喂给过当前分身的样稿",
        onClick: () => {
          st.excludeSampled = !st.excludeSampled;
          if (isTreeMode()) {
            articleTreePicker.render();
            renderAll();
          } else {
            void fetchPool();
          }
        },
      }, "👀 隐藏已喂"),
      st.source !== "article"
        ? el("button", {
            type: "button",
            class: "te-cur-toggle" + (st.onlyHot ? " is-on" : ""),
            title: "只保留赞≥500、收藏≥300 或爆款倍率≥2× 的热门素材",
            onClick: () => { st.onlyHot = !st.onlyHot; void fetchPool(); },
          }, "🔥 高赞爆款")
        : null,
      !isWriter && st.source !== "article"
        ? el("button", {
            type: "button",
            class: "te-cur-toggle" + (st.preferComments ? " is-on" : ""),
            title: "把带有读者热评的素材排在前面",
            onClick: () => { st.preferComments = !st.preferComments; void fetchPool(); },
          }, "💬 热评优先")
        : null,
      st.source !== "article" ? sortPills : null
    );

    // Contextual Article Vault Switcher bar (#903, #908 — folder navigation moved to collapsible left tree)
    const articleVaultRow = st.source === "article"
      ? el("div", { class: "te-cur-facet-row" },
          el("span", { class: "te-cur-facet-label" }, "📚 文章库："),
          el("div", { class: "te-cur-src-pills" },
            ...(st.articleVaults || []).map((v) =>
              el("button", {
                type: "button",
                class: "te-cur-pill" + (v.active ? " is-active" : ""),
                title: v.dir || v.name,
                onClick: () => {
                  if (v.active) return;
                  void switchArticleVaultDir(v.dir);
                },
              }, v.name || v.dir)
            ),
            el("button", {
              type: "button",
              class: "te-cur-pill",
              title: "选择电脑上其他文章/知识库文件夹",
              onClick: () => void pickNewArticleVaultDir(),
            }, "📂 选择项目目录…")
          )
        )
      : null;

    // Contextual Radar Account filter bar (#903 — tactile pills + quick search, zero <select>)
    const radarAccountRow = st.source === "radar" && (st.radarAccounts?.length > 0 || st.accountId !== "all")
      ? (() => {
          const accKw = st.accountSearch.toLowerCase();
          const filteredAccs = accKw
            ? (st.radarAccounts || []).filter((a) => `${a.name} ${platName(a.platform)}`.toLowerCase().includes(accKw))
            : (st.radarAccounts || []);
          return el("div", { class: "te-cur-facet-row" },
            el("span", { class: "te-cur-facet-label" }, "👥 对标账号："),
            (st.radarAccounts || []).length > 8 ? persistentAccountSearchIn : null,
            el("div", { class: "te-cur-src-pills" },
              el("button", {
                type: "button",
                class: "te-cur-pill" + (st.accountId === "all" ? " is-active" : ""),
                onClick: () => { st.accountId = "all"; void fetchPool(); },
              }, `全部账号 (${st.radarAccounts.length})`),
              ...filteredAccs.slice(0, 20).map((acc) =>
                el("button", {
                  type: "button",
                  class: "te-cur-pill" + (st.accountId === acc.id ? " is-active" : ""),
                  title: `${acc.name}${acc.platform ? " · " + platName(acc.platform) : ""}`,
                  onClick: () => { st.accountId = acc.id; void fetchPool(); },
                }, `@${acc.name} (${acc.count})`)
              )
            )
          );
        })()
      : null;

    // Platform filter bar: visible on all / radar / vault / archive whenever >=1 platform OR active filter (#903)
    const platKeys = Object.keys(st.platforms || {}).sort((a, b) => (st.platforms[b] || 0) - (st.platforms[a] || 0));
    const showPlatBar = st.source !== "article" && st.source !== "works" && st.source !== "windvane" && (platKeys.length >= 1 || st.platform !== "all");
    const platRow = showPlatBar
      ? el("div", { class: "te-cur-facet-row" },
          el("span", { class: "te-cur-facet-label" }, "🌐 平台："),
          el("div", { class: "te-cur-src-pills" },
            el("button", {
              type: "button",
              class: "te-cur-pill" + (st.platform === "all" ? " is-active" : ""),
              onClick: () => { st.platform = "all"; void fetchPool(); },
            }, "全平台"),
            ...platKeys.slice(0, 10).map((pk) =>
              el("button", {
                type: "button",
                class: "te-cur-pill" + (st.platform === pk ? " is-active" : ""),
                onClick: () => { st.platform = pk; void fetchPool(); },
              }, `${platName(pk)} (${st.platforms[pk]})`)
            ),
            st.platform !== "all" && !platKeys.includes(st.platform)
              ? el("button", {
                  type: "button",
                  class: "te-cur-pill is-active",
                  onClick: () => { st.platform = "all"; void fetchPool(); },
                }, `${platName(st.platform)} ×`)
              : null
          )
        )
      : null;

    const aiBanner = st.aiRecs.size > 0
      ? (() => {
          let pCnt = 0;
          let nCnt = 0;
          for (const r of st.aiRecs.values()) {
            if (r.polarity === "negative") nCnt++;
            else pCnt++;
          }
          return el("div", { class: "te-cur-ai-banner" },
            el("div", { class: "te-cur-ai-banner-copy" },
              el("span", { class: "te-cur-ai-badge" }, st.aiMode === "stylometry" ? "📐 语感初筛" : (st.aiMode === "heuristic" ? "📊 数据初筛" : "✨ AI 初筛")),
              el("span", null, st.aiSummary || `已为你圈出 ${pCnt} 篇喜欢推荐、${nCnt} 篇避雷反例`)
            ),
            el("div", { class: "row", style: { gap: "6px", flexShrink: 0 } },
              el("button", {
                type: "button",
                class: "btn btn-sm btn-primary",
                onClick: (e) => acceptAllAIRecommendations(e.currentTarget),
              }, `⚡ 一键采纳推荐 (${pCnt}喜欢 / ${nCnt}避雷)`),
              el("button", {
                type: "button",
                class: "btn btn-sm",
                onClick: () => { st.aiRecs.clear(); st.aiSummary = ""; renderAll(); },
              }, "清除标记")
            )
          );
        })()
      : null;

    return el("div", { class: "te-cur-toolbar" }, srcRow, filterRow, articleVaultRow, radarAccountRow, platRow, aiBanner);
  }

  function renderCandidateList() {
    if (isTreeMode()) {
      const listCol = el("div", { class: "te-cur-list is-tree-mode" });
      articleTreePicker.render();
      listCol.appendChild(articleTreePicker.el);
      return listCol;
    }
    const listCol = el("div", { class: "te-cur-list" });
    if (st.loading) {
      createHandrawLoaderOverlay(listCol, {
        title: "正在翻阅本地文稿与素材库…",
        subtitle: "加载正文摘要、字数句长与互动指标",
        sealText: "阅",
        inline: true,
        compact: true,
        steps: [{ label: "汇总本地文章库、爆款收藏与对标雷达", durationMs: 1200 }],
      });
      return listCol;
    }

    const vis = visibleItems();
    const { pos, neg } = stagedCounts();

    if (!vis.length) {
      listCol.append(
        el("div", { class: "te-cur-empty" },
          el("strong", null, st.onlyUnjudged && st.items.length ? "🎉 当前列表里的候选都已经挑完啦！" : "没有找到符合条件的样稿"),
          el("p", { class: "muted" },
            st.onlyUnjudged && st.items.length
              ? "可以直接点右下角「确认投喂」，或者取消「只看未挑」回顾刚才的选择。"
              : "可以放宽筛选条件，或者点右上角「✍️ 粘贴 / 拖入文稿」直接导入你的代表作。"
          ),
          el("div", { class: "row", style: { gap: "8px", justifyContent: "center", flexWrap: "wrap" } },
            (st.onlyUnjudged || st.onlyHot || st.excludeSampled || st.platform !== "all" || st.folder !== "all" || st.accountId !== "all" || st.query.trim() || st.source !== "all")
              ? el("button", {
                  type: "button",
                  class: "btn btn-sm",
                  onClick: () => {
                    st.source = "all";
                    st.platform = "all";
                    st.folder = "all";
                    st.accountId = "all";
                    st.accountSearch = "";
                    persistentAccountSearchIn.value = "";
                    st.query = "";
                    persistentSearchIn.value = "";
                    st.onlyUnjudged = false;
                    st.onlyHot = false;
                    st.excludeSampled = false;
                    st.skippedKeys.clear();
                    void fetchPool();
                  },
                }, "显示全部候选")
              : null,
            el("button", {
              type: "button",
              class: "btn btn-sm btn-primary",
              onClick: () => { st.tab = "paste"; renderAll(); },
            }, "✍️ 粘贴 / 拖入文稿")
          )
        )
      );
      return listCol;
    }

    listCol.append(
      el("div", { class: "te-cur-list-meta" },
        el("span", null, `已挑 👍 ${pos} · 🚫 ${neg} / 候选 ${vis.length} 篇`),
        el("span", { class: "muted" }, "↑↓ 翻篇 · 1 喜欢 · 2 避雷 · Space 跳过")
      )
    );

    const banned = Array.isArray(targetPersona?.bannedWords) ? targetPersona.bannedWords : [];

    vis.forEach((it) => {
      const k = candKey(it);
      const active = k === st.activeKey;
      const staged = st.staged.get(k);
      const skipped = st.skippedKeys.has(k);
      const ai = st.aiRecs.get(k);
      const cov = coverSrcFor(it);
      const cachedFull = fullContentCache.get(k) || "";
      const isVid = isVideoCandidateItem(it);
      const hasSub = Boolean(String(it.transcript || "").trim());
      const vitals = computeQuickProseVitals(
        cachedFull || composeItemFullAndTranscript(it, { role: resolvedRole }),
        banned
      );

      const metricPills = [
        isVid ? el("span", { class: "te-cur-m" + (hasSub ? " is-rise" : "") }, hasSub ? "🎙 已有字幕" : "🎬 视频") : null,
        vitals.charCount > 0 ? el("span", { class: "te-cur-m" }, `${vitals.charCount}字`) : null,
        vitals.avgSentenceLen > 0 ? el("span", { class: "te-cur-m" }, `均句${vitals.avgSentenceLen}字`) : null,
        it.likes > 0 ? el("span", { class: "te-cur-m" }, `👍 ${fmtNum(it.likes)}`) : null,
        it.collects > 0 ? el("span", { class: "te-cur-m" }, `⭐ ${fmtNum(it.collects)}`) : null,
        it.outlier >= 1.8 ? el("span", { class: "te-cur-m is-hot" }, `🔥 ${it.outlier.toFixed(1)}×`) : null,
      ].filter(Boolean);

      const thumb = cov
        ? (() => {
            const img = el("img", { src: cov, alt: "", loading: "lazy", class: "te-cur-thumb", "data-local-fallback": "1" });
            img.addEventListener("error", () => { img.style.display = "none"; });
            return img;
          })()
        : null;

      const card = el("div", {
        class: "te-cur-card"
          + (active ? " is-active" : "")
          + (staged ? (staged.isPositive ? " is-staged-pos" : " is-staged-neg") : "")
          + (ai ? (ai.polarity === "negative" ? " has-ai-neg" : " has-ai-pos") : ""),
        style: skipped && !staged ? { opacity: "0.58" } : null,
        tabindex: "0",
        onClick: () => {
          st.activeKey = k;
          st.readerTab = hasSub && String(it.transcript || "").length > String(it.fullText || "").length ? "transcript" : "body";
          ensureLazyFullTextForActive();
          renderMain();
        },
      },
        el("div", { class: "te-cur-card-body" },
          thumb,
          el("div", { class: "te-cur-card-info" },
            el("div", { class: "te-cur-card-badges" },
              el("span", { class: "te-cur-src-tag" }, SOURCE_LABELS[it.sourceType] || it.sourceType || "素材"),
              it.platform && !(it.sourceType === "windvane" && it.platform === "windvane")
                ? el("span", { class: "te-cur-plat-tag" }, platName(it.platform))
                : null,
              it.authorName ? el("span", { class: "te-cur-author" }, `@${it.authorName}`) : null,
              it.alreadySampled
                ? el("span", { class: "te-cur-sampled-stamp " + (it.sampledPolarity === "negative" ? "is-neg" : "is-pos") },
                    it.sampledPolarity === "negative" ? "✓ 已喂避雷" : "✓ 已喂喜欢")
                : null,
              skipped && !staged
                ? el("span", { class: "te-cur-src-tag" }, "已跳过")
                : null
            ),
            el("div", { class: "te-cur-card-title" }, it.title || "未命名文稿"),
            vitals.excerpt
              ? el("div", {
                  class: "muted",
                  style: {
                    fontSize: "12px",
                    lineHeight: "1.5",
                    display: "-webkit-box",
                    webkitLineClamp: "2",
                    webkitBoxOrient: "vertical",
                    overflow: "hidden",
                  },
                }, vitals.excerpt)
              : null,
            metricPills.length
              ? el("div", { class: "te-cur-card-metrics" }, ...metricPills)
              : null,
            ai
              ? el("div", { class: "te-cur-card-ai " + (ai.polarity === "negative" ? "is-neg" : "is-pos") },
                  (ai.polarity === "negative" ? "⚠ 建议避雷：" : "✨ 推荐学习：") + ai.reason
                )
              : null
          )
        ),
        el("div", { class: "te-cur-card-quick" },
          el("button", {
            type: "button",
            class: "te-cur-qbtn is-pos" + (staged?.isPositive === true ? " is-on" : ""),
            title: "收入喜欢（快捷键 1）",
            onClick: (e) => {
              e.stopPropagation();
              const on = stageItem(it, true);
              if (on) advanceToNextUnjudged(k);
              else st.activeKey = k;
              renderAll();
            },
          }, "👍"),
          el("button", {
            type: "button",
            class: "te-cur-qbtn is-neg" + (staged?.isPositive === false ? " is-on" : ""),
            title: "收入避雷（快捷键 2）",
            onClick: (e) => {
              e.stopPropagation();
              const on = stageItem(it, false);
              if (on) advanceToNextUnjudged(k);
              else st.activeKey = k;
              renderAll();
            },
          }, "🚫")
        )
      );
      listCol.append(card);
    });

    return listCol;
  }

  function renderReaderPane() {
    const pane = el("div", { class: "te-cur-reader" });
    const item = getActiveItem();
    if (!item) {
      pane.append(
        el("div", { class: "te-cur-reader-empty" },
          el("span", { class: "te-cur-seal-large", "aria-hidden": "true" }, "阅"),
          el("strong", null, "在左侧点选任意一篇文稿"),
          el("p", { class: "muted" }, "这里会展开干净的阅读排版与 3 秒语感体检指标，帮你轻松决定「👍 喜欢」还是「🚫 避雷」。")
        )
      );
      return pane;
    }

    const k = candKey(item);
    const staged = st.staged.get(k);
    const ai = st.aiRecs.get(k);
    const isAnalyzing = st.singleAnalyzingKey === k;
    const cov = coverSrcFor(item);
    const banned = Array.isArray(targetPersona?.bannedWords) ? targetPersona.bannedWords : [];

    const paper = el("div", { class: "te-cur-paper" });

    const headerCover = cov
      ? (() => {
          const im = el("img", { src: cov, alt: item.title || "", class: "te-cur-reader-cover", "data-local-fallback": "1" });
          im.addEventListener("error", () => { im.style.display = "none"; });
          return im;
        })()
      : null;

    const sampledPol = getSampledPolarity(item);
    const isVideo = isVideoCandidateItem(item);
    const isExtractingAsr = st.extractingTranscriptKey === k;
    const asrNotice = st.transcriptNotices.get(k) || null;
    const transcriptText = String(item.transcript || "").trim();
    const hasTranscript = Boolean(transcriptText);

    const metaRow = el("div", { class: "te-cur-reader-meta" },
      el("span", { class: "te-cur-src-tag" }, SOURCE_LABELS[item.sourceType] || item.sourceType || "本地文稿"),
      item.platform && !(item.sourceType === "windvane" && item.platform === "windvane")
        ? el("span", { class: "te-cur-plat-tag" }, platName(item.platform))
        : null,
      isVideo ? el("span", { class: "te-cur-src-tag" }, hasTranscript ? "🎬 视频 · 已提字幕" : "🎬 视频素材") : null,
      item.authorName ? el("span", { class: "te-cur-meta-item" }, `作者：${item.authorName}`) : null,
      item.group ? el("span", { class: "te-cur-meta-item" }, `分组：${item.group}`) : null,
      item.publishedAt ? el("span", { class: "te-cur-meta-item" }, fmtDateShort(item.publishedAt)) : null,
      sampledPol
        ? el("span", { class: "te-cur-sampled-stamp " + (sampledPol === "negative" ? "is-neg" : "is-pos") },
            sampledPol === "negative" ? "✓ 已在避雷库" : "✓ 已在喜欢库")
        : null,
      item.sourceUrl
        ? el("button", {
            type: "button",
            class: "te-cur-ext-link",
            onClick: () => void openExternalURL(item.sourceUrl),
          }, "↗ 打开原帖")
        : null
    );

    paper.append(
      el("div", { class: "te-cur-reader-head" },
        headerCover,
        el("div", { class: "te-cur-reader-head-copy" },
          metaRow,
          el("h3", { class: "te-cur-reader-title" }, item.title || "未命名文稿")
        )
      )
    );

    // Full text & 3-Second Quick-Read Vitals Strip
    const fullFromCache = fullContentCache.get(k) || "";
    const bodyText = String(fullFromCache || item.fullText || item.content || item.summary || "").trim();
    const hasBoth = Boolean(bodyText && hasTranscript && bodyText !== transcriptText);
    const showingTranscript = hasTranscript && (st.readerTab === "transcript" || !bodyText || bodyText === transcriptText);
    const shownRaw = showingTranscript ? transcriptText : (bodyText || transcriptText);
    const vitals = computeQuickProseVitals(shownRaw, banned);

    const stats = [
      {
        label: "正文字数",
        val: `${vitals.charCount} 字`,
        tone: isWriter && vitals.meaningfulChars < 40 ? "cold" : (vitals.meaningfulChars >= 200 ? "rise" : ""),
      },
      {
        label: "句长节奏",
        val: vitals.avgSentenceLen ? `均句 ${vitals.avgSentenceLen} 字 · 短句 ${vitals.shortRatioPct}%` : "短标题/片段",
        tone: vitals.shortRatioPct >= 30 ? "rise" : "",
      },
      {
        label: "AI 套话体检",
        val: vitals.slopHits.length ? `含套话：${vitals.slopHits.slice(0, 2).join("、")}` : "🟢 零常见套话",
        tone: vitals.slopHits.length ? "hot" : "rise",
      },
    ];
    if (item.likes > 0) stats.push({ label: "点赞", val: fmtNum(item.likes), tone: item.likes >= 1000 ? "hot" : "" });
    if (item.collects > 0) stats.push({ label: "收藏", val: fmtNum(item.collects), tone: item.collects >= 500 ? "hot" : "" });
    if (item.outlier >= 1.2) stats.push({ label: "爆款倍率", val: `${item.outlier.toFixed(1)}×`, tone: item.outlier >= 2.0 ? "hot" : "" });

    paper.append(
      el("div", { class: "te-cur-metrics-grid" },
        ...stats.map((s) =>
          el("div", { class: "te-cur-metric-tile" + (s.tone ? ` is-${s.tone}` : "") },
            el("span", { class: "te-cur-metric-lbl" }, s.label),
            el("strong", { class: "te-cur-metric-val" }, s.val)
          )
        )
      )
    );

    if (isWriter && vitals.meaningfulChars > 0 && vitals.meaningfulChars < 40) {
      paper.append(
        el("div", { class: "te-cur-metrics-empty", style: { color: "var(--accent)" } },
          isVideo && !hasTranscript
            ? "⚠️ 当前仅抓到短标题/简介（不足 40 字），请先点击下方「🎙 提取字幕」获取视频口播台词后再投喂给写手。"
            : "⚠️ 这条素材有效正文不足 40 字，写手难以从中统计句长与语感，建议换一篇完整长文喂给写手。"
        )
      );
    }

    // AI Insight Box
    const aiBox = el("div", { class: "te-cur-ai-box" + (ai ? (ai.polarity === "negative" ? " is-neg" : " is-pos") : "") });
    if (isAnalyzing) {
      createHandrawLoaderOverlay(aiBox, {
        title: "正在精读这篇原文…",
        subtitle: "评估它适合作为喜欢范本还是避雷教材",
        sealText: "审",
        inline: true,
        compact: true,
        steps: [{ label: "分析句式呼吸感、钩子与套话命中率", durationMs: 1400 }],
      });
    } else if (ai) {
      const isPos = ai.polarity !== "negative";
      const alreadyMatched = Boolean(staged && staged.isPositive === isPos);
      aiBox.append(
        el("div", { class: "te-cur-ai-box-head" },
          el("strong", null, isPos ? "✨ 初筛建议：收入喜欢样稿" : "⚠ 初筛建议：收入避雷样稿"),
          el("button", {
            type: "button",
            class: "btn btn-sm " + (alreadyMatched ? "" : (isPos ? "btn-primary" : "")),
            disabled: alreadyMatched,
            onClick: (e) => {
              stageItem(item, isPos, { forceKeep: true, reasonTags: ai.reasonTags, userNote: ai.reason });
              advanceToNextUnjudged(k);
              inkFeedback(isPos ? "👍 已采纳为喜欢样稿" : "🚫 已采纳为避雷样稿", { anchor: e.currentTarget, icon: "spark" });
              renderAll();
            },
          }, alreadyMatched ? "✓ 已采纳" : (isPos ? "✓ 采纳并看下一篇" : "✓ 标避雷并看下一篇"))
        ),
        el("p", { class: "te-cur-ai-reason" }, ai.reason)
      );
    } else {
      aiBox.append(
        el("div", { class: "te-cur-ai-box-head" },
          el("span", { class: "muted", style: { fontSize: "12.5px" } },
            item.existingInsight ? `💡 已有笔记：${item.existingInsight}` : "拿不准这篇适不适合喂？点右侧快速诊断"
          ),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: (e) => void runSingleAIAnalyze(item, e.currentTarget),
          }, "✨ 帮我诊断这篇")
        )
      );
    }
    paper.append(aiBox);

    const asrActionBtn = isVideo
      ? el("button", {
          type: "button",
          class: (hasTranscript ? "btn btn-sm" : "btn btn-sm btn-primary") + " te-cur-asr-btn",
          disabled: Boolean(st.extractingTranscriptKey),
          title: hasTranscript ? "重新识别并覆盖当前视频口播字幕" : "一键提取视频口播逐字稿（优先读取原生字幕，无原生字幕时自动语音转写）",
          onClick: (e) => void runExtractTranscript(item, { force: hasTranscript, anchorBtn: e.currentTarget }),
        }, isExtractingAsr ? "⏳ 提取字幕中…" : (hasTranscript ? "🔄 重提字幕" : "🎙 提取字幕"))
      : null;

    const textHeader = el("div", { class: "te-cur-section-head" },
      el("strong", null,
        st.loadingFullKey === k
          ? "📄 正在展开完整原文…"
          : (showingTranscript ? `🎙 视频口播逐字稿 (${transcriptText.length} 字)` : "📄 完整原文阅读")
      ),
      el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
        hasBoth
          ? el("div", { class: "te-cur-subswitch" },
              el("button", {
                type: "button",
                class: "te-cur-subtab" + (!showingTranscript ? " is-active" : ""),
                onClick: () => { st.readerTab = "body"; refreshReaderOnly({ preserveScroll: true }); },
              }, "帖文简介"),
              el("button", {
                type: "button",
                class: "te-cur-subtab" + (showingTranscript ? " is-active" : ""),
                onClick: () => { st.readerTab = "transcript"; refreshReaderOnly({ preserveScroll: true }); },
              }, "🎙 视频口播稿")
            )
          : (item.sourceType === "article" && item.id
              ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, item.id)
              : null),
        asrActionBtn
      )
    );

    paper.append(textHeader);

    if (isExtractingAsr) {
      const asrLoadingBox = el("div", { class: "te-cur-asr-loading" });
      createHandrawLoaderOverlay(asrLoadingBox, {
        title: "正在提取视频口播字幕…",
        subtitle: "优先读取视频原生字幕，无原生字幕时自动调用语音识别转写",
        sealText: "听",
        inline: true,
        compact: true,
        steps: [
          { label: "解析视频源与原生字幕轨", durationMs: 1400 },
          { label: "识别人声口播并整理断句", durationMs: 3600 },
        ],
      });
      paper.append(asrLoadingBox);
    } else if (asrNotice) {
      paper.append(
        el("div", { class: `te-cur-asr-banner is-${asrNotice.tone}` },
          el("span", { class: "te-cur-asr-copy" }, asrNotice.text),
          asrNotice.tone === "error" && isVideo
            ? el("button", {
                type: "button",
                class: "btn btn-sm te-cur-asr-btn",
                disabled: Boolean(st.extractingTranscriptKey),
                onClick: (e) => void runExtractTranscript(item, { force: hasTranscript, anchorBtn: e.currentTarget }),
              }, "🔄 重试提取")
            : null
        )
      );
    } else if (isVideo && !hasTranscript) {
      paper.append(
        el("div", { class: "te-cur-asr-banner" },
          el("span", { class: "te-cur-asr-copy" },
            "🎬 这是一条视频内容，提取口播逐字稿后即可查看开头 3 秒钩子与完整台词，并在投喂时一并交给分身学习。"
          ),
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary te-cur-asr-btn",
            disabled: Boolean(st.extractingTranscriptKey),
            onClick: (e) => void runExtractTranscript(item, { force: false, anchorBtn: e.currentTarget }),
          }, "🎙 一键提取字幕")
        )
      );
    }

    const proseBox = el("div", { class: "te-cur-fulltext" });
    if (vitals.paragraphs.length) {
      vitals.paragraphs.forEach((para) => {
        proseBox.append(
          el("p", { style: { margin: "0 0 10px", lineHeight: "1.78" } }, para)
        );
      });
    } else {
      proseBox.append(
        el("span", { class: "muted" },
          isVideo && !hasTranscript
            ? "（该视频暂未提取口播字幕，点击上方「🎙 提取字幕」即可转写完整台词；也可点「↗ 打开原帖」查看原视频）"
            : "（该条目暂无完整正文，可点击上方「↗ 打开原帖」核对原网页）"
        )
      );
    }
    paper.append(proseBox);

    if (Array.isArray(item.topComments) && item.topComments.length) {
      paper.append(
        el("div", { class: "te-cur-section-head", style: { marginTop: "12px" } },
          el("strong", null, `💬 读者评论热议 (${item.topComments.length})`),
          el("span", { class: "muted", style: { fontSize: "11.5px" } }, "真实读者反馈")
        ),
        el("div", { class: "te-cur-comments" },
          ...item.topComments.map((cm) => el("div", { class: "te-cur-comment-slip" }, `“${cm}”`))
        )
      );
    }

    // Sticky Verdict Dock at bottom of Right Pane
    const verdictDock = el("div", { class: "te-cur-verdict-dock" });
    if (staged) {
      const pool = staged.isPositive ? posTagsPool : negTagsPool;
      const noteIn = el("input", {
        class: "input te-cur-note-input",
        value: staged.userNote || "",
        placeholder: staged.isPositive
          ? "可选：随手记一句喜欢它哪一点（不填也行，AI 自动拆解）"
          : "可选：随手记一句讨厌它哪一点（不填也行，AI 自动避雷）",
        onInput: () => { staged.userNote = noteIn.value; },
      });
      verdictDock.append(
        el("div", { class: "te-cur-verdict-tags" },
          el("span", { class: "te-cur-verdict-lbl" }, staged.isPositive ? "已标 👍 喜欢 · 可点选直觉标签：" : "已标 🚫 避雷 · 可点选雷区标签："),
          el("div", { class: "te-chip-list" },
            ...pool.map((tg) => {
              const on = staged.reasonTags.has(tg);
              return el("button", {
                type: "button",
                class: "te-cur-tag-btn" + (on ? " is-on" : ""),
                onClick: () => {
                  if (staged.reasonTags.has(tg)) staged.reasonTags.delete(tg);
                  else staged.reasonTags.add(tg);
                  refreshReaderOnly({ preserveScroll: true });
                },
              }, tg);
            })
          ),
          noteIn
        )
      );
    }

    const posBtn = el("button", {
      type: "button",
      class: "te-cur-stamp-btn is-pos" + (staged?.isPositive === true ? " is-active" : ""),
      onClick: () => {
        const on = stageItem(item, true);
        if (on) advanceToNextUnjudged(k);
        if (isTreeMode()) {
          articleTreePicker.syncBadges();
          refreshReaderOnly();
          renderFooter();
        } else {
          renderAll();
        }
      },
    }, staged?.isPositive === true ? "✓ 已选 👍 喜欢（点此取消） [1]" : "👍 喜欢这篇（让 AI 学） [1]");

    const negBtn = el("button", {
      type: "button",
      class: "te-cur-stamp-btn is-neg" + (staged?.isPositive === false ? " is-active" : ""),
      onClick: () => {
        const on = stageItem(item, false);
        if (on) advanceToNextUnjudged(k);
        if (isTreeMode()) {
          articleTreePicker.syncBadges();
          refreshReaderOnly();
          renderFooter();
        } else {
          renderAll();
        }
      },
    }, staged?.isPositive === false ? "✓ 已选 🚫 避雷（点此取消） [2]" : "🚫 避雷这篇（别这么写） [2]");

    const skipBtn = el("button", {
      type: "button",
      class: "btn btn-sm te-cur-next-btn",
      onClick: () => {
        st.skippedKeys.add(k);
        advanceToNextUnjudged(k);
        if (isTreeMode()) {
          articleTreePicker.syncBadges();
          refreshReaderOnly();
          renderFooter();
        } else {
          renderAll();
        }
      },
    }, "⏭ 跳过下一篇 [Space]");

    verdictDock.append(
      el("div", { class: "te-cur-verdict-btns" }, posBtn, negBtn, skipBtn)
    );

    pane.append(paper, verdictDock);
    return pane;
  }

  function renderPastePane() {
    const fileIn = el("input", {
      type: "file",
      accept: ".md,.markdown,.txt",
      hidden: true,
      onChange: () => {
        const f = fileIn.files?.[0];
        if (!f) return;
        const reader = new FileReader();
        reader.onload = () => {
          if (!st.pasteTitle.trim()) st.pasteTitle = f.name.replace(/\.(md|markdown|txt)$/i, "");
          st.pasteRaw = String(reader.result || "");
          renderMain();
        };
        reader.readAsText(f);
        fileIn.value = "";
      },
    });

    const rawArea = el("textarea", {
      class: "input te-cur-paste-area",
      rows: 9,
      placeholder: "把代表作全文、爆款文案或反面教材直接粘贴到这里，也可以把 .md / .txt 文件直接拖进来……",
      onInput: () => { st.pasteRaw = rawArea.value; },
    }, st.pasteRaw);

    rawArea.addEventListener("dragover", (e) => {
      e.preventDefault();
    });
    rawArea.addEventListener("drop", (e) => {
      const f = e.dataTransfer?.files?.[0];
      if (!f) return;
      e.preventDefault();
      const reader = new FileReader();
      reader.onload = () => {
        if (!st.pasteTitle.trim()) st.pasteTitle = f.name.replace(/\.(md|markdown|txt)$/i, "");
        st.pasteRaw = String(reader.result || "");
        renderMain();
      };
      reader.readAsText(f);
    });

    const titleIn = el("input", {
      class: "input",
      value: st.pasteTitle,
      placeholder: "样稿标题（留空自动取首行）",
      onInput: () => { st.pasteTitle = titleIn.value; },
    });
    const urlIn = el("input", {
      class: "input",
      value: st.pasteUrl,
      placeholder: "或粘贴公众号 / 小红书 / 博客链接，点右侧一键抓取正文…",
      onInput: () => { st.pasteUrl = urlIn.value; },
    });
    const noteIn = el("input", {
      class: "input",
      value: st.pasteNote,
      placeholder: "可选：一句备注你的感受",
      onInput: () => { st.pasteNote = noteIn.value; },
    });

    const deriveTitle = () => {
      if (st.pasteTitle.trim()) return st.pasteTitle.trim();
      const firstLine = stripMarkdownForReading(st.pasteRaw).split(/\r?\n/).map((s) => s.trim()).find(Boolean) || "";
      return firstLine.slice(0, 44);
    };

    const vitals = computeQuickProseVitals(st.pasteRaw, targetPersona?.bannedWords || []);
    const pool = st.pastePolarity ? posTagsPool : negTagsPool;

    const fetchFromUrlBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: async (ev) => {
        const u = st.pasteUrl.trim();
        if (!u) return toast("请先输入文章链接");
        const btn = ev.currentTarget;
        btn.disabled = true;
        btn.textContent = "抓取中…";
        try {
          const prev = await fetchUrlArticlePreview(u);
          st.pasteTitle = prev.title || st.pasteTitle;
          st.pasteRaw = prev.content || "";
          inkFeedback("已抓取链接全文，确认无误后加入待投篮", { anchor: btn, icon: "check" });
          renderMain();
        } catch (err) {
          toast(err?.message || "抓取链接正文失败");
          btn.disabled = false;
          btn.textContent = "🔍 抓取正文预览";
        }
      },
    }, "🔍 抓取正文预览");

    const addPasteToBasket = (btn) => {
      const txt = st.pasteRaw.trim();
      const title = deriveTitle();
      if (!txt) return toast("请先粘贴或导入文稿正文");
      if (isWriter && countMeaningfulChars(txt) < 40) {
        return toast("写手样稿至少需要 40 个有效字符才能分析句长与语感");
      }
      const newItem = {
        id: "manual_" + Date.now(),
        sourceType: "manual",
        platform: targetPersona.platform || (isWriter ? "wechat_article" : "xiaohongshu"),
        title: title || txt.slice(0, 32),
        summary: txt.slice(0, 200),
        fullText: txt,
        sourceUrl: st.pasteUrl.trim(),
      };
      stageItem(newItem, st.pastePolarity, {
        forceKeep: true,
        reasonTags: Array.from(st.pasteTags),
        userNote: st.pasteNote.trim(),
      });
      st.pasteRaw = "";
      st.pasteTitle = "";
      st.pasteUrl = "";
      st.pasteNote = "";
      st.pasteTags = new Set();
      inkFeedback("已加入下方待投篮，可继续添加或点右下角确认投喂", { anchor: btn, icon: "check", tone: "seal" });
      renderAll();
    };

    return el("div", { class: "te-cur-paste-wrap" },
      el("div", { class: "te-cur-paste-card" },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "10px", flexWrap: "wrap" } },
          el("strong", { style: { fontSize: "14px" } }, "✍️ 粘贴原文、拖入 .md/.txt 文稿，或抓链接预览后再投喂"),
          el("div", { class: "row", style: { gap: "8px" } },
            fileIn,
            el("button", { type: "button", class: "btn btn-sm", onClick: () => fileIn.click() }, "📂 选择 .md / .txt 文件")
          )
        ),
        el("div", { class: "row", style: { gap: "8px" } },
          el("div", { style: { flex: "1" } }, urlIn),
          fetchFromUrlBtn
        ),
        rawArea,
        vitals.charCount > 0
          ? el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap", fontSize: "12px" } },
              el("span", { class: "badge" }, `字数：${vitals.charCount} 字`),
              vitals.avgSentenceLen ? el("span", { class: "badge" }, `均句：${vitals.avgSentenceLen} 字 · 短句 ${vitals.shortRatioPct}%`) : null,
              el("span", { class: "badge" }, vitals.slopHits.length ? `⚠️ 检出套话：${vitals.slopHits.join("、")}` : "🟢 零常见 AI 套话")
            )
          : null,
        el("div", { class: "te-cur-paste-grid" },
          el("label", { class: "col", style: { gap: "4px", gridColumn: "span 2" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "样稿标题（选填）"), titleIn),
          el("label", { class: "col", style: { gap: "4px", gridColumn: "span 2" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "一句备注（选填）"), noteIn)
        ),
        el("div", { class: "te-cur-verdict-btns" },
          el("button", {
            type: "button",
            class: "te-cur-stamp-btn is-pos" + (st.pastePolarity ? " is-active" : ""),
            onClick: () => { st.pastePolarity = true; st.pasteTags.clear(); renderMain(); },
          }, "👍 标为喜欢样稿（让 AI 学）"),
          el("button", {
            type: "button",
            class: "te-cur-stamp-btn is-neg" + (!st.pastePolarity ? " is-active" : ""),
            onClick: () => { st.pastePolarity = false; st.pasteTags.clear(); renderMain(); },
          }, "🚫 标为避雷样稿（别这么写）")
        ),
        el("div", { class: "te-chip-list" },
          ...pool.map((tg) =>
            el("button", {
              type: "button",
              class: "te-cur-tag-btn" + (st.pasteTags.has(tg) ? " is-on" : ""),
              onClick: () => {
                if (st.pasteTags.has(tg)) st.pasteTags.delete(tg);
                else st.pasteTags.add(tg);
                renderMain();
              },
            }, tg)
          )
        ),
        el("div", { class: "row", style: { justifyContent: "flex-end", gap: "8px" } },
          el("button", {
            type: "button",
            class: "btn btn-primary",
            onClick: (e) => addPasteToBasket(e.currentTarget),
          }, "＋ 加入下方待投篮")
        )
      )
    );
  }

  function renderMain() {
    // Capture scroll & active input focus/caret before rebuilding so clicks never scroll-jump (HP-003) and typing never loses focus (HP-008)
    const prevListEl = contentArea.querySelector(".te-cur-list");
    const savedListScrollTop = prevListEl ? prevListEl.scrollTop : 0;
    const prevPaperEl = contentArea.querySelector(".te-cur-paper");
    const sameReaderItem = Boolean(st.activeKey && st.activeKey === lastRenderedReaderKey);
    const savedPaperScrollTop = (sameReaderItem && prevPaperEl) ? prevPaperEl.scrollTop : 0;
    const savedTreeScrollTop = articleTreePicker.getScrollTop();
    const prevFocused = document.activeElement;
    const wasSearchFocused = prevFocused === persistentSearchIn;
    const wasAccSearchFocused = prevFocused === persistentAccountSearchIn;
    const selStart = (wasSearchFocused || wasAccSearchFocused) ? prevFocused.selectionStart : null;
    const selEnd = (wasSearchFocused || wasAccSearchFocused) ? prevFocused.selectionEnd : null;

    clear(contentArea);
    if (st.tab === "paste") {
      contentArea.append(renderPastePane());
      return;
    }
    contentArea.append(
      renderLibraryToolbar(),
      el("div", { class: "te-cur-split" },
        renderCandidateList(),
        renderReaderPane()
      )
    );
    lastRenderedReaderKey = st.activeKey || "";

    if (isTreeMode()) {
      articleTreePicker.setScrollTop(savedTreeScrollTop);
    } else {
      const newListEl = contentArea.querySelector(".te-cur-list");
      if (newListEl && savedListScrollTop > 0) {
        newListEl.scrollTop = savedListScrollTop;
      }
    }
    if (sameReaderItem && savedPaperScrollTop > 0) {
      const newPaperEl = contentArea.querySelector(".te-cur-paper");
      if (newPaperEl) newPaperEl.scrollTop = savedPaperScrollTop;
    }
    if (wasSearchFocused && persistentSearchIn.isConnected) {
      persistentSearchIn.focus({ preventScroll: true });
      if (selStart !== null && selEnd !== null) {
        try { persistentSearchIn.setSelectionRange(selStart, selEnd); } catch {}
      }
    } else if (wasAccSearchFocused && persistentAccountSearchIn.isConnected) {
      persistentAccountSearchIn.focus({ preventScroll: true });
      if (selStart !== null && selEnd !== null) {
        try { persistentAccountSearchIn.setSelectionRange(selStart, selEnd); } catch {}
      }
    }
  }

  function renderFooter() {
    clear(footerBar);
    const { pos, neg, total } = stagedCounts();

    const stagedChips = el("div", { class: "te-cur-basket-chips" });
    if (total === 0) {
      stagedChips.append(
        el("span", { class: "muted", style: { fontSize: "12.5px" } },
          "还没挑样稿：看右侧全文点「👍 喜欢 / 🚫 避雷」（或按 1 / 2 键），也可点上方「✨ AI 帮我先初筛」"
        )
      );
    } else {
      for (const [k, entry] of st.staged.entries()) {
        stagedChips.append(
          el("span", {
            class: "te-cur-basket-chip " + (entry.isPositive ? "is-pos" : "is-neg"),
            title: "点击回看正文",
            onClick: () => {
              if (entry.item?.sourceType === "article" && entry.item.id) {
                st.tab = "library";
                st.source = "article";
                st.onlyUnjudged = false;
                st.activeKey = k;
                ensureLazyFullTextForActive();
                renderAll();
                articleTreePicker.revealItem(entry.item.id);
              } else if (st.items.some((x) => candKey(x) === k)) {
                st.tab = "library";
                st.onlyUnjudged = false;
                st.activeKey = k;
                ensureLazyFullTextForActive();
                renderAll();
              }
            },
          },
            el("span", null, (entry.isPositive ? "👍 " : "🚫 ") + (entry.item.title || "未命名").slice(0, 14)),
            el("button", {
              type: "button",
              title: "切换喜欢 ↔ 避雷",
              "aria-label": "切换喜欢或避雷",
              onClick: (e) => {
                e.stopPropagation();
                entry.isPositive = !entry.isPositive;
                entry.reasonTags.clear();
                renderAll();
              },
            }, "⇄"),
            el("button", {
              type: "button",
              "aria-label": "移出待投篮",
              onClick: (e) => {
                e.stopPropagation();
                st.staged.delete(k);
                renderAll();
              },
            }, "×")
          )
        );
      }
    }

    const autoChk = el("input", {
      type: "checkbox",
      checked: st.autoCompile,
      onChange: () => { st.autoCompile = autoChk.checked; },
    });

    const confirmBtn = el("button", {
      type: "button",
      class: "btn btn-primary te-cur-confirm-btn",
      disabled: total === 0 || st.importing,
      onClick: () => void runBatchConfirm(),
    }, total > 0 ? `✨ 一键投喂所选样稿（共 ${total} 篇）` : "请先挑至少 1 篇样稿");

    footerBar.append(
      el("div", { class: "te-cur-foot-left" },
        el("div", { class: "te-cur-foot-counts" },
          el("span", { class: "te-cur-cnt-pill is-pos" }, `👍 喜欢 ${pos}`),
          el("span", { class: "te-cur-cnt-pill is-neg" }, `🚫 避雷 ${neg}`)
        ),
        stagedChips
      ),
      el("div", { class: "te-cur-foot-right" },
        el("label", {
          class: "te-cur-autocompile",
          title: "投喂后自动把新样稿提炼进分身风格底牌，省去再手动点一次提炼",
        }, autoChk, "⚡ 投喂后顺便提炼升级风格基因"),
        confirmBtn
      )
    );
  }

  function renderAll() {
    renderHeader();
    renderMain();
    renderFooter();
  }

  // Effortless Keyboard Triage: ↑/↓ or J/K navigate, 1 like, 2 dislike, Space/→ skip (with strict Chinese IME guard)
  const onKeyDown = (e) => {
    if (e.isComposing || e.keyCode === 229) return;
    if (st.tab !== "library" || st.loading || st.importing) return;
    const activeEl = document.activeElement;
    const tag = (activeEl?.tagName || "").toLowerCase();
    if (tag === "input" || tag === "textarea" || tag === "select" || activeEl?.isContentEditable) return;

    const vis = visibleItems();
    if (!vis.length) return;

    if (e.key === "ArrowDown" || e.key === "j" || e.key === "J" || e.key === "ArrowUp" || e.key === "k" || e.key === "K") {
      e.preventDefault();
      const idx = Math.max(0, vis.findIndex((x) => candKey(x) === st.activeKey));
      const goingDown = e.key === "ArrowDown" || e.key === "j" || e.key === "J";
      const next = goingDown ? Math.min(vis.length - 1, idx + 1) : Math.max(0, idx - 1);
      if (next !== idx) {
        st.activeKey = candKey(vis[next]);
        st.readerTab = "body";
        ensureLazyFullTextForActive();
        if (isTreeMode()) {
          articleTreePicker.syncActive(st.activeKey);
          refreshReaderOnly();
        } else {
          renderMain();
        }
        scrollActiveCardIntoView();
      }
      return;
    }

    const cur = getActiveItem();
    if (!cur) return;
    const curKey = candKey(cur);

    if (e.key === "1") {
      e.preventDefault();
      const on = stageItem(cur, true);
      if (on) advanceToNextUnjudged(curKey);
      if (isTreeMode()) {
        articleTreePicker.syncBadges();
        refreshReaderOnly();
        renderFooter();
      } else {
        renderAll();
      }
    } else if (e.key === "2") {
      e.preventDefault();
      const on = stageItem(cur, false);
      if (on) advanceToNextUnjudged(curKey);
      if (isTreeMode()) {
        articleTreePicker.syncBadges();
        refreshReaderOnly();
        renderFooter();
      } else {
        renderAll();
      }
    } else if (e.key === " " || e.key === "ArrowRight") {
      e.preventDefault();
      st.skippedKeys.add(curKey);
      advanceToNextUnjudged(curKey);
      if (isTreeMode()) {
        articleTreePicker.syncBadges();
        refreshReaderOnly();
        renderFooter();
      } else {
        renderAll();
      }
    }
  };
  document.addEventListener("keydown", onKeyDown);

  dlg = showStackedModal("", shell, [], {
    className: "te-curation-modal",
    flush: true,
    hideHeader: true,
    hideFooter: true,
    onClose: () => {
      clearTimeout(searchTimer);
      document.removeEventListener("keydown", onKeyDown);
    },
  });

  renderAll();
  void fetchPool();
  return dlg;
}
