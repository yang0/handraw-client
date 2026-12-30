import { scriptDialogue } from "./dialogue-status.js";
import { createChapterRefresh } from "./chapter-refresh.js";
import { chapterVoiceList } from "./chapter-movie.js";
import { detectDraftFormat, draftLengthLabel, formatMeta } from "./novel-voiceover.js";
import { api, clear, closeModal, confirmModal, copyText, el, getToken, inkFeedback, localImg, pulseAnchor, registerSaveShortcut, remoteThumb, showModal, showStackedModal, toast } from "../api.js";
import { maybeHandleGenerationPermissionError, preflightGeneratePermissions } from "../economy.js";
import { openMediaLightbox, revealWorkPath } from "../lightbox.js";
import { createTextModelPicker } from "../skills-ui.js";
import {
  aiDesignNovelVoices,
  buildBibleNarratorVoiceBox,
  buildCharacterVoicePickerRow,
  buildNodeAdvancedDrawer,
  createNovelVideoController,
  getEffectiveCharacterVoice,
  isCharacterVoiceConfigured,
  normalizeNovelVideoNode,
  playVoiceAudition,
} from "./canvas-novel-video.js";
import { openResourceDialog, randomFreeStyleCode, readModelPref, resourceId, resourceName, writeModelPref } from "./studio-controls.js";
import {
  normalizeCustomLayoutStrategy,
  openCustomLayoutStrategyModal,
  presetToCustomLayoutStrategy,
  summarizeCustomLayoutStrategy,
} from "./layout-strategy-modal.js";

export const DIRECTOR_TEXT_OPTIONS = Object.freeze({
  comicGraphicText: true, comicNarration: true, comicBubble: true,
});

const LARGE_NOVEL_THRESHOLD_RUNES = 18000;

export const NOVEL_PROMO_NODE_ENTRIES = [
  {
    type: "novel_source",
    name: "📖 剧本文稿与分集",
    group: "小说推文",
    detail: "承接上游小说当前选段或直接粘贴本章正文，选择拆解模型/段数/张数/视角，AI 一键拆解推文分集大纲",
    in: true,
    out: true,
  },
  {
    type: "novel_bible",
    name: "🎭 角色与场景设定",
    group: "小说推文",
    detail: "统一锁定人物外貌、关键道具与场景空镜锚点，支持自选定妆生图模型生成 IP-002 三视图/空镜图并跨画布复用",
    in: true,
    out: true,
  },
  {
    type: "novel_director",
    name: "🎬 分镜审稿与出图",
    group: "小说推文",
    detail: "支持漫画分镜、社媒卡、信息图混合编排，独立选择分镜文字模型与生图厂商模型，导出套图或竖版条漫长图",
    in: true,
    out: true,
  },
  {
    type: "novel_video",
    name: "🎞️ 漫剧视频合成",
    group: "小说推文",
    detail: "火山引擎 Seed-TTS 2.0 多角色有声演播 + 分格导览运镜 + 手绘粒子氛围，一键合成 9:16 竖屏高清 MP4 成片",
    in: true,
  },
];

export const NOVEL_FORMAT_STRATEGIES = [
  {
    id: "hybrid_promo",
    label: "🔥 漫剧混排（漫画格 + 金句故事卡，新手推荐）",
    short: "漫剧混排",
    desc: "动作和对话用多格漫画，关键金句和心理独白穿插大字留白插画卡——观感最有起伏，适合大多数小说推文、小红书图文和解说视频。",
  },
  {
    id: "comic_storyboard",
    label: "🎞️ 纯漫画分镜（全篇连贯漫画格）",
    short: "纯漫画分镜",
    desc: "从头到尾全是连贯的多格漫画（四格、对角分镜、中央大格等），不插金句卡片——像看漫画书，适合连载漫剧、打斗和条漫阅读。",
  },
  {
    id: "social_story_cards",
    label: "🃏 金句故事卡（大图 + 醒目金句为主）",
    short: "金句故事卡",
    desc: "以「插画大图 + 醒目金句/独白文字」为主，节奏舒缓、文字清晰好读——适合言情、治愈、现实情感和鸡汤共鸣类推文。",
  },
  {
    id: "infographic_decode",
    label: "🧩 悬疑解密信息图（漫画 + 线索/时间轴图鉴）",
    short: "悬疑解密图",
    desc: "在漫画里穿插时间轴复盘、双列线索对比和证物图鉴卡，帮读者理清烧脑设定——适合悬疑推理、无限流和规则怪谈。",
  },
  {
    id: "single_layout",
    label: "🎯 整篇固定同一种版式",
    short: "固定单版式",
    desc: "整篇所有分镜统一用同一套构图模板，排版最整齐统一（之后仍可在审片台对单张微调）。",
  },
  {
    id: "custom",
    label: "🎛️ 高阶自定义编排（自选版式池 / 逐页排）",
    short: "自定义编排",
    desc: "给进阶创作者：自由勾选用哪些版式、按开场/中段/尾页配规则，或指定每页固定版式并存为模板。",
  },
];

const NOVEL_POV_OPTIONS = [
  ["first_person", "第一人称沉浸（「我」）"],
  ["third_person", "第三人称电影感叙事"],
  ["dialogue", "原著对话冲突驱动"],
];

const NOVEL_ADAPT_STYLE_OPTIONS = [
  ["viral_hook", "🔥 爆款强钩子推文（信息差 + 强悬念）"],
  ["faithful_immersive", "📖 忠实原著沉浸流（顺叙保韵味）"],
];

const NOVEL_GATE_OPTIONS = [
  ["plan_first", "先出分镜审改再出图（推荐）"],
  ["canary", "首集出完暂停验收"],
  ["auto", "全程自动直出"],
];

const SLICE_WINDOW_PRESETS = [
  [6000, "约 0.6 万字（精简 1~2 集）"],
  [12000, "约 1.2 万字（标准 1~4 集）"],
  [20000, "约 2.0 万字（中段 3~6 集）"],
  [32000, "约 3.2 万字（长跨度多集）"],
];

const CUSTOM_BIBLE_ID = "__custom__";

const NOVEL_ASSET_SCOPE_OPTIONS = [
  ["core", "★ 常驻核心（跨全书常驻）"],
  ["arc", "◈ 阶段重要（本卷/数章）"],
  ["ephemeral", "○ 本章过场（下章自动归档）"],
];

export function computeNovelTextSig(text) {
  const clean = String(text || "").replace(/\s+/g, "").trim();
  if (!clean) return "";
  return `${clean.length}:${clean.slice(0, 48)}:${clean.slice(-48)}`;
}

export function normalizeNovelAssetScope(raw, fallback = "arc") {
  const s = String(raw || "").trim().toLowerCase();
  if (s === "core" || s === "arc" || s === "ephemeral") return s;
  return fallback;
}

export function syncCharacterActiveLookFields(ch) {
  if (!ch || typeof ch !== "object") return ch;
  if (!Array.isArray(ch.looks) || !ch.looks.length) {
    const initDesc = [String(ch.appearance || "").trim(), ch.wardrobe ? `服饰：${String(ch.wardrobe).trim()}` : ""].filter(Boolean).join("；");
    ch.looks = [{
      id: "look_1",
      label: "默认常态",
      periodTag: "",
      appearance: initDesc,
      lockBaseRef: false,
      refSpecs: Array.isArray(ch.refSpecs) ? ch.refSpecs.filter(Boolean) : [],
    }];
  } else {
    ch.looks = ch.looks.map((lk, idx) => ({
      id: String(lk?.id || `look_${idx + 1}`),
      label: String(lk?.label || (idx === 0 ? "默认常态" : `造型${idx + 1}`)),
      periodTag: String(lk?.periodTag || ""),
      age: String(lk?.age || ""),
      identity: String(lk?.identity || ""),
      outfitScene: String(lk?.outfitScene || ""),
      appearance: String(lk?.appearance || ""),
      voiceId: String(lk?.voiceId || ""),
      voicePrompt: String(lk?.voicePrompt || ""),
      auditionLine: String(lk?.auditionLine || ""),
      lockBaseRef: idx === 0 ? Boolean(lk?.lockBaseRef) : lk?.lockBaseRef !== false,
      refSpecs: Array.isArray(lk?.refSpecs) ? lk.refSpecs.filter(Boolean) : [],
    }));
  }
  let active = ch.looks.find((lk) => lk.id === ch.activeLookId) || ch.looks[0];
  ch.activeLookId = active.id;
  ch.appearance = String(active.appearance || ch.appearance || "");
  ch.refSpecs = Array.isArray(active.refSpecs) ? active.refSpecs.filter(Boolean) : [];
  return ch;
}

export function normalizeNovelCharacterItem(ch, idx = 0) {
  const rawAliases = Array.isArray(ch?.aliases)
    ? ch.aliases
    : (typeof ch?.aliases === "string" ? ch.aliases.split(/[、,，/｜|]+/) : []);
  const item = {
    id: String(ch?.id || `char_${idx + 1}`),
    name: String(ch?.name || ""),
    aliases: rawAliases.map((s) => String(s || "").trim()).filter(Boolean).slice(0, 8),
    roleTag: String(ch?.roleTag || ""),
    scope: normalizeNovelAssetScope(ch?.scope, idx < 2 ? "core" : "arc"),
    voiceId: String(ch?.voiceId || ""),
    voicePrompt: String(ch?.voicePrompt || ""),
    auditionLine: String(ch?.auditionLine || ""),
    baseFeatures: String(ch?.baseFeatures || ""),
    appearance: String(ch?.appearance || ""),
    wardrobe: String(ch?.wardrobe || ""),
    activeLookId: String(ch?.activeLookId || ""),
    looks: Array.isArray(ch?.looks) ? JSON.parse(JSON.stringify(ch.looks)) : [],
    layout: String(ch?.layout || ""),
    ratio: String(ch?.ratio || ""),
    refSpecs: Array.isArray(ch?.refSpecs) ? ch.refSpecs.filter(Boolean) : [],
  };
  return syncCharacterActiveLookFields(item);
}

export function normalizeNovelPropItem(pr, idx = 0) {
  const revRaw = pr?.revealedAtSegment;
  const revSeg = Number.isInteger(Number(revRaw)) && revRaw !== "" && revRaw !== null && revRaw !== undefined && Number(revRaw) >= 0
    ? Number(revRaw)
    : undefined;
  return {
    id: String(pr?.id || `prop_${idx + 1}`),
    name: String(pr?.name || ""),
    aliases: Array.isArray(pr?.aliases) ? pr.aliases.map((x) => String(x || "").trim()).filter(Boolean) : [],
    inscription: String(pr?.inscription || "").trim(),
    ...(revSeg !== undefined ? { revealedAtSegment: revSeg } : {}),
    scope: normalizeNovelAssetScope(pr?.scope, "arc"),
    description: String(pr?.description || ""),
    layout: String(pr?.layout || ""),
    ratio: String(pr?.ratio || ""),
    refSpecs: Array.isArray(pr?.refSpecs) ? pr.refSpecs.filter(Boolean) : [],
  };
}

export function normalizeNovelSceneItem(sc, idx = 0) {
  const variants = (Array.isArray(sc?.variants) ? sc.variants : []).map((v, vIdx) => ({
    id: String(v?.id || `var_${vIdx + 1}`),
    label: String(v?.label || `变体${vIdx + 1}`),
    description: String(v?.description || ""),
    refSpecs: Array.isArray(v?.refSpecs) ? v.refSpecs.filter(Boolean) : [],
  }));
  return {
    id: String(sc?.id || `scene_${idx + 1}`),
    name: String(sc?.name || ""),
    scope: normalizeNovelAssetScope(sc?.scope, "arc"),
    description: String(sc?.description || ""),
    activeVariantId: String(sc?.activeVariantId || ""),
    variants,
    layout: String(sc?.layout || ""),
    ratio: String(sc?.ratio || ""),
    refSpecs: Array.isArray(sc?.refSpecs) ? sc.refSpecs.filter(Boolean) : [],
  };
}

function clampInt(val, min, max, fallback) {
  const n = Number(val);
  if (!Number.isFinite(n)) return fallback;
  return Math.max(min, Math.min(max, Math.round(n)));
}

function shortId(prefix) {
  return `${prefix}_${Math.random().toString(36).slice(2, 8)}`;
}

function appendNodes(parent, ...items) {
  for (const item of items) {
    if (item === null || item === undefined || item === false) continue;
    if (Array.isArray(item)) appendNodes(parent, ...item);
    else parent.append(item);
  }
  return parent;
}

export function decodeNovelFileBytes(buffer) {
  const bytes = buffer instanceof Uint8Array ? buffer : new Uint8Array(buffer);
  let text = "";
  try {
    text = new TextDecoder("utf-8", { fatal: true }).decode(bytes);
  } catch {
    try {
      text = new TextDecoder("gb18030").decode(bytes);
    } catch {
      text = new TextDecoder("utf-8").decode(bytes);
    }
  }
  return text.replace(/^\uFEFF/, "");
}

function parseChineseNumeral(str) {
  const s = String(str || "").trim();
  if (!s) return 0;
  if (/^\d+$/.test(s)) return Number(s);
  const digits = { 零: 0, 〇: 0, 一: 1, 二: 2, 两: 2, 三: 3, 四: 4, 五: 5, 六: 6, 七: 7, 八: 8, 九: 9 };
  const units = { 十: 10, 廿: 20, 卅: 30, 百: 100, 千: 1000, 万: 10000 };
  let total = 0;
  let section = 0;
  let num = 0;
  for (const ch of s) {
    if (ch in digits) {
      num = digits[ch];
    } else if (ch in units) {
      const u = units[ch];
      if (u === 10000) {
        section = (section + num) * u;
        total += section;
        section = 0;
        num = 0;
      } else if (u === 20 || u === 30) {
        section += u;
        num = 0;
      } else {
        if (num === 0 && u === 10) num = 1;
        section += num * u;
        num = 0;
      }
    } else {
      return 0;
    }
  }
  return total + section + num;
}

// Parse real chapter number from a chapter heading / slice label (e.g. "第三章 七玄门" -> 3,
// "第12章" -> 12, "Chapter 3" -> 3), falling back to segmentStart + 1 (#346).
export function parseChapterSeqFromSlice(sliceRes, fallbackSeq = 1) {
  const candidates = [
    String(sliceRes?.label || "").split("（")[0].trim(),
    String(sliceRes?.text || "").trim().slice(0, 80),
  ];
  for (const cand of candidates) {
    if (!cand) continue;
    const mZh = cand.match(/第\s*([一二三四五六七八九十百千万零〇两廿卅0-9]+)\s*[章节回集幕]/);
    if (mZh && mZh[1]) {
      const n = parseChineseNumeral(mZh[1]);
      if (n > 0) return n;
    }
    const mEn = cand.match(/\bChapter\s+(\d+)\b/i);
    if (mEn && mEn[1]) {
      const n = Number(mEn[1]);
      if (n > 0) return n;
    }
  }
  if (sliceRes?.sliceMode === "segments" && Number.isFinite(Number(sliceRes?.segmentStart)) && Number(sliceRes.segmentStart) >= 0) {
    return Number(sliceRes.segmentStart) + 1;
  }
  return Math.max(1, Number(fallbackSeq || 1));
}

function isDemoSampleBibleData(bibleObj) {
  if (!bibleObj) return false;
  const tit = String(bibleObj.title || bibleObj.novelTitle || "").trim();
  if (tit === "烬雪断簪录") return true;
  const chars = Array.isArray(bibleObj.characters) ? bibleObj.characters : [];
  return chars.some((c) => c?.name === "沈清秋" || c?.name === "谢危楼");
}

// Resolve a book's real existing Bible/Vault from NovelProject -> saved NovelBible -> last saved Canvas.
// Returns null for brand-new novels so callers can initialize a completely clean empty Bible (#346).
function mergeBibleVoiceDonations(target, donor) {
  if (!target || !donor) return target;
  if (target.narratorMode !== "character" && donor.narratorMode === "character" && donor.narratorCharacterId) {
    const donorChars = Array.isArray(donor.characters) ? donor.characters : [];
    const boundDonor = donorChars.find((c) => c.id === donor.narratorCharacterId || c.name === donor.narratorCharacterId);
    const boundName = String(boundDonor?.name || "").trim();
    const targetHit = (target.characters || []).find((c) => (boundName && c.name === boundName) || c.id === donor.narratorCharacterId);
    if (targetHit) {
      target.narratorMode = "character";
      target.narratorCharacterId = targetHit.id;
    }
  }
  if (!target.narratorVoicePrompt && donor.narratorVoicePrompt) target.narratorVoicePrompt = donor.narratorVoicePrompt;
  if (!target.narratorVoiceId && donor.narratorVoiceId) target.narratorVoiceId = donor.narratorVoiceId;
  if (!target.narratorAuditionLine && donor.narratorAuditionLine) target.narratorAuditionLine = donor.narratorAuditionLine;

  const donorChars = Array.isArray(donor.characters) ? donor.characters : [];
  (target.characters || []).forEach((tc) => {
    const tName = String(tc?.name || "").trim();
    if (!tName) return;
    const dc = donorChars.find((x) => String(x?.name || "").trim() === tName || (Array.isArray(tc.aliases) && tc.aliases.includes(String(x?.name || "").trim())));
    if (!dc) return;
    if (!tc.voicePrompt && dc.voicePrompt) tc.voicePrompt = dc.voicePrompt;
    if (!tc.voiceId && dc.voiceId) tc.voiceId = dc.voiceId;
    if (!tc.auditionLine && dc.auditionLine) tc.auditionLine = dc.auditionLine;
    if (Array.isArray(tc.looks) && Array.isArray(dc.looks)) {
      tc.looks.forEach((tl) => {
        const dl = dc.looks.find((x) => x.label === tl.label || x.id === tl.id);
        if (!dl) return;
        if (!tl.voicePrompt && dl.voicePrompt) tl.voicePrompt = dl.voicePrompt;
        if (!tl.voiceId && dl.voiceId) tl.voiceId = dl.voiceId;
        if (!tl.auditionLine && dl.auditionLine) tl.auditionLine = dl.auditionLine;
      });
    }
  });
  return target;
}

export async function resolveRealBibleForBook(bookId, bookTitle, history) {
  const cleanTitle = String(bookTitle || "").trim();
  const candidates = [];
  // 1. NovelProject full-book Vault (authoritative cross-chapter source)
  if (history?.projectId) {
    try {
      const res = await api("GET", `/api/canvas/novel/projects/${encodeURIComponent(history.projectId)}`);
      const proj = res?.project;
      const v = proj?.vault;
      if (v && !isDemoSampleBibleData(v)) {
        const hasAssets = (v.characters?.length || 0) + (v.props?.length || 0) + (v.scenes?.length || 0) > 0;
        if (hasAssets || v.worldSummary || v.eraSpec || v.genre) {
          candidates.push({
            presetId: history.bibleId || "custom",
            projectId: proj.id || history.projectId,
            title: proj.title || v.title || cleanTitle,
            genre: proj.genre || v.genre || "",
            eraSpec: proj.eraSpec || v.eraSpec || "",
            worldSummary: proj.worldSummary || v.worldSummary || "",
            style: proj.style || v.style || history.style || "",
            narrativePov: proj.narrativePov || v.narrativePov || history.narrativePov || "first_person",
            narratorMode: v.narratorMode || "custom",
            narratorCharacterId: v.narratorCharacterId || "",
            narratorVoiceId: v.narratorVoiceId || "",
            narratorVoicePrompt: v.narratorVoicePrompt || "",
            narratorAuditionLine: v.narratorAuditionLine || "",
            characters: JSON.parse(JSON.stringify(v.characters || [])),
            props: JSON.parse(JSON.stringify(v.props || [])),
            scenes: JSON.parse(JSON.stringify(v.scenes || [])),
            source: "project",
          });
        }
      }
    } catch {}
  }

  // 2. Saved non-builtin NovelBible library doc
  if (history?.bibleId || cleanTitle) {
    try {
      const res = await api("GET", "/api/canvas/novel/bibles");
      const list = (res?.items || []).filter((b) => !b.builtin && !isDemoSampleBibleData(b));
      const matched = (history?.bibleId ? list.find((b) => b.id === history.bibleId) : null)
        || list.find((b) => String(b.title || "").trim() === cleanTitle);
      if (matched) {
        candidates.push({
          presetId: matched.id,
          projectId: history?.projectId || "",
          title: matched.title || cleanTitle,
          genre: matched.genre || "",
          eraSpec: matched.eraSpec || history?.eraSpec || "",
          worldSummary: matched.worldSummary || "",
          style: matched.style || history?.style || "",
          narrativePov: matched.narrativePov || history?.narrativePov || "first_person",
          narratorMode: matched.narratorMode || "custom",
          narratorCharacterId: matched.narratorCharacterId || "",
          narratorVoiceId: matched.narratorVoiceId || "",
          narratorVoicePrompt: matched.narratorVoicePrompt || "",
          narratorAuditionLine: matched.narratorAuditionLine || "",
          characters: JSON.parse(JSON.stringify(matched.characters || [])),
          props: JSON.parse(JSON.stringify(matched.props || [])),
          scenes: JSON.parse(JSON.stringify(matched.scenes || [])),
          source: "bible",
        });
      }
    } catch {}
  }

  // 3. Last saved Canvas doc for this book (if user didn't save a NovelProject or click 存库)
  if (history?.lastCanvasId) {
    try {
      const res = await api("GET", `/api/docs/canvas/${encodeURIComponent(history.lastCanvasId)}`);
      const raw = res?.doc?.data;
      const parsed = typeof raw === "string" ? JSON.parse(raw) : (raw || {});
      const canvasNodes = Array.isArray(parsed?.nodes) ? parsed.nodes : [];
      const bk = canvasNodes.find((n) => n.type === "novel_book");
      const nb = canvasNodes.find((n) => n.type === "novel_bible");
      const nd = canvasNodes.find((n) => n.type === "novel_director");
      const canvasStyle = String(nb?.style || bk?.style || nd?.style1 || history?.style || "").trim();
      if (nb && !isDemoSampleBibleData(nb)) {
        const hasAssets = (nb.characters?.length || 0) + (nb.props?.length || 0) + (nb.scenes?.length || 0) > 0;
        if (hasAssets || nb.worldSummary || nb.eraSpec || canvasStyle) {
          candidates.push({
            presetId: "custom",
            projectId: nb.projectId || bk?.projectId || history?.projectId || "",
            title: nb.novelTitle || bk?.novelTitle || cleanTitle,
            genre: nb.genre || "",
            eraSpec: nb.eraSpec || bk?.eraSpec || history?.eraSpec || "",
            worldSummary: nb.worldSummary || "",
            style: canvasStyle,
            narrativePov: nb.narrativePov || history?.narrativePov || "first_person",
            narratorMode: nb.narratorMode || "custom",
            narratorCharacterId: nb.narratorCharacterId || "",
            narratorVoiceId: nb.narratorVoiceId || "",
            narratorVoicePrompt: nb.narratorVoicePrompt || "",
            narratorAuditionLine: nb.narratorAuditionLine || "",
            characters: JSON.parse(JSON.stringify(nb.characters || [])),
            props: JSON.parse(JSON.stringify(nb.props || [])),
            scenes: JSON.parse(JSON.stringify(nb.scenes || [])),
            source: "canvas",
          });
        }
      } else if (canvasStyle) {
        candidates.push({
          presetId: "custom",
          projectId: bk?.projectId || history?.projectId || "",
          title: bk?.novelTitle || cleanTitle,
          genre: "",
          eraSpec: bk?.eraSpec || history?.eraSpec || "",
          worldSummary: "",
          style: canvasStyle,
          narrativePov: history?.narrativePov || "first_person",
          narratorMode: "custom",
          narratorCharacterId: "",
          narratorVoiceId: "",
          narratorVoicePrompt: "",
          narratorAuditionLine: "",
          characters: [],
          props: [],
          scenes: [],
          source: "canvas",
        });
      }
    } catch {}
  }
  if (!candidates.length) return null;
  const primary = candidates[0];
  for (let i = 1; i < candidates.length; i++) {
    mergeBibleVoiceDonations(primary, candidates[i]);
    if (!String(primary.style || "").trim() && String(candidates[i]?.style || "").trim()) {
      primary.style = String(candidates[i].style).trim();
    }
  }
  return primary;
}

function splitChapterAssetMatchTokens(raw) {
  const s = String(raw || "").trim();
  if (!s) return [];
  const out = [s];
  const seen = new Set([s.toLowerCase()]);
  const parts = s.split(/[（()）/／、·・\-—\s,，：:]+/);
  for (const p of parts) {
    const t = String(p || "").trim();
    if (t.length < 2) continue;
    const lk = t.toLowerCase();
    if (!seen.has(lk)) {
      seen.add(lk);
      out.push(t);
    }
  }
  return out;
}

function isProtagonistRoleTag(roleTag) {
  const rt = String(roleTag || "").trim();
  if (!rt) return false;
  const relWords = ["之父", "之母", "之妹", "之弟", "之兄", "之姐", "之叔", "之师", "之友", "之徒", "的", "父", "母", "妹", "弟", "兄", "姐", "叔", "伯", "舅", "师父", "师兄", "师姐", "师弟", "师妹", "闺蜜", "反派", "配角", "路人"];
  if (relWords.some((w) => rt.includes(w))) return false;
  return rt.includes("男主") || rt.includes("女主") || rt.includes("主角") || rt.includes("第一人称") || rt.includes("“我”") || rt.includes("\"我\"");
}

export function doesAssetAppearInChapterCorpus(kind, item, corpus, bibleNode = null) {
  const rawCorpus = String(corpus || "").trim();
  if (!rawCorpus || !item) return true;
  if (item.pinnedInChapter) return true;
  const name = String(item.name || "").trim();
  if (!name) return true; // brand-new untitled entry just added by user
  const lowerCorpus = rawCorpus.toLowerCase();
  const hasTerm = (term) => splitChapterAssetMatchTokens(term).some((tok) => lowerCorpus.includes(tok.toLowerCase()));
  if (hasTerm(name)) return true;
  if (Array.isArray(item.aliases)) {
    for (const al of item.aliases) {
      if (hasTerm(al)) return true;
    }
  }
  // Descriptive prop/scene names (e.g. "七玄门外门石阶", "神手谷竹林石屋", "墨大夫药瓶")
  // rarely appear verbatim as one string in raw text; match 3-char anchor windows (#358).
  if (kind === "prop" || kind === "scene") {
    const candidateTerms = [name, ...(Array.isArray(item.aliases) ? item.aliases : [])];
    for (const term of candidateTerms) {
      for (const tok of splitChapterAssetMatchTokens(term)) {
        const chars = Array.from(String(tok || "").trim());
        if (chars.length >= 4) {
          for (let i = 0; i + 3 <= chars.length; i++) {
            const win = chars.slice(i, i + 3).join("").toLowerCase();
            if (lowerCorpus.includes(win)) return true;
          }
        }
      }
    }
  }
  if (kind === "character") {
    const isFirstPerson = (bibleNode?.narrativePov === "first_person") || rawCorpus.includes("我");
    if (isFirstPerson) {
      const narrId = String(bibleNode?.narratorCharacterId || "").trim();
      if (bibleNode?.narratorMode === "character" && narrId && (item.id === narrId || name === narrId)) {
        return true;
      }
      if (isProtagonistRoleTag(item.roleTag)) {
        return true;
      }
    }
  }
  return false;
}

export function buildChapterAssetCorpus(sNode, dNode = null) {
  const parts = [];
  if (sNode?.novelText) parts.push(String(sNode.novelText));
  if (Array.isArray(sNode?.episodes)) {
    for (const ep of sNode.episodes) {
      if (!ep) continue;
      parts.push(ep.topic || "", ep.openingHook || "", ep.angle || "", ep.sourceExcerpt || "", ep.payoff || "", ep.cliffhanger || "", ep.suspense || "");
    }
  }
  if (dNode?.lastBatchTopic) parts.push(String(dNode.lastBatchTopic));
  return parts.join("\n").trim();
}

export function filterBibleListsByChapterText(chars, props, scenes, chapterText, bibleMeta = null) {
  const corpus = String(chapterText || "").trim();
  if (!corpus) {
    return { characters: chars || [], props: props || [], scenes: scenes || [] };
  }
  let nextChars = (chars || []).filter((c) => doesAssetAppearInChapterCorpus("character", c, corpus, bibleMeta));
  if (!nextChars.length && (chars || []).length) {
    nextChars = (chars || []).filter((c) => c.scope === "core").slice(0, 2);
    if (!nextChars.length) nextChars = [chars[0]];
  }
  const nextProps = (props || []).filter((p) => doesAssetAppearInChapterCorpus("prop", p, corpus, bibleMeta));
  const nextScenes = (scenes || []).filter((s) => doesAssetAppearInChapterCorpus("scene", s, corpus, bibleMeta));
  return { characters: nextChars, props: nextProps, scenes: nextScenes };
}

// Hydrate Node 3 (novel_bible) with the chosen book's real Bible/Vault, or reset it cleanly empty
// so hardcoded demo sample characters (沈清秋/谢危楼) NEVER leak into another novel (#346)!
// When projectId exists and chapterText is already loaded, pre-scope to assets appearing in this chapter (#357).
export function applyBookBibleHydration(bNode, bookTitle, hydrated, { projectId = "", eraSpec = "", narrativePov = "", overrideStyle = "", chapterText = "", chapterRecord = null } = {}) {
  if (!bNode) return false;
  if (hydrated) {
    bNode.presetId = hydrated.presetId || "custom";
    bNode.projectId = hydrated.projectId || projectId || bNode.projectId || "";
    bNode.novelTitle = hydrated.title || bookTitle || "";
    bNode.genre = hydrated.genre || "";
    bNode.eraSpec = hydrated.eraSpec || eraSpec || "";
    bNode.worldSummary = hydrated.worldSummary || "";
    bNode.narrativePov = hydrated.narrativePov || narrativePov || "first_person";
    bNode.narratorMode = hydrated.narratorMode === "character" ? "character" : "custom";
    bNode.narratorCharacterId = hydrated.narratorCharacterId || "";
    bNode.narratorVoiceId = hydrated.narratorVoiceId || "";
    bNode.narratorVoicePrompt = hydrated.narratorVoicePrompt || "";
    bNode.narratorAuditionLine = hydrated.narratorAuditionLine || "";
    let hChars = JSON.parse(JSON.stringify(hydrated.characters || []));
    let hProps = JSON.parse(JSON.stringify(hydrated.props || []));
    let hScenes = JSON.parse(JSON.stringify(hydrated.scenes || []));
    const hasExplicitChRec = Boolean(
      chapterRecord && (
        (chapterRecord.activeCharacterIds?.length || 0)
        + (chapterRecord.lookDirectives?.length || 0)
        + Object.keys(chapterRecord.lookAssignments || {}).length
        + (chapterRecord.activePropIds?.length || 0)
        + (chapterRecord.activeSceneIds?.length || 0)
        > 0
      )
    );
    if (hasExplicitChRec) {
      // Strictly mirror Workbench's per-chapter explicit IDs so Node UI and Workbench never drift (#412)
      const idMatches = (arr, it) => Array.isArray(arr) && arr.some((x) => (it.id && x === it.id) || (it.name && x === it.name));
      hChars = hChars.filter((c) => (
        idMatches(chapterRecord.activeCharacterIds, c)
        || Boolean(chapterRecord.lookAssignments?.[c.id] || chapterRecord.lookAssignments?.[c.name])
        || (chapterRecord.lookDirectives || []).some((d) => d.characterId === c.id || d.characterName === c.name)
      ));
      hProps = hProps.filter((p) => idMatches(chapterRecord.activePropIds, p));
      hScenes = hScenes.filter((s) => idMatches(chapterRecord.activeSceneIds, s));
    } else if (bNode.projectId && String(chapterText || "").trim()) {
      const scoped = filterBibleListsByChapterText(hChars, hProps, hScenes, chapterText, bNode);
      hChars = scoped.characters;
      hProps = scoped.props;
      hScenes = scoped.scenes;
    }
    bNode.characters = hChars;
    bNode.props = hProps;
    bNode.scenes = hScenes;
    bNode.userClearedBible = false;
    bNode.chapterScopedTextSig = "";
    bNode.lookDirectives = Array.isArray(hydrated.lookDirectives) ? JSON.parse(JSON.stringify(hydrated.lookDirectives)) : [];
    const st = String(overrideStyle || hydrated.style || "").trim();
    if (st) {
      bNode.style = st;
      bNode.styleUserPicked = true;
    }
    return true;
  }
  // Brand-new novel with no prior Bible/Vault: wipe any demo template or previous-book contamination cleanly!
  bNode.presetId = "custom";
  bNode.projectId = projectId || "";
  bNode.novelTitle = bookTitle || "";
  bNode.genre = "";
  bNode.eraSpec = eraSpec || "";
  bNode.worldSummary = "";
  if (narrativePov) bNode.narrativePov = narrativePov;
  bNode.narratorMode = "custom";
  bNode.narratorCharacterId = "";
  bNode.narratorVoiceId = "";
  bNode.narratorVoicePrompt = "";
  bNode.narratorAuditionLine = "";
  bNode.characters = [];
  bNode.props = [];
  bNode.scenes = [];
  bNode.userClearedBible = false;
  bNode.lookDirectives = [];
  bNode.chapterScopedTextSig = "";
  if (overrideStyle) {
    bNode.style = overrideStyle;
    bNode.styleUserPicked = true;
  } else {
    bNode.styleUserPicked = false;
  }
  return false;
}

function isNonStoryPrefaceSegment(sg) {
  if (!sg) return false;
  const idx = Number(sg.index);
  const title = String(sg.title || "").trim();
  if (!title) return false;
  if (/^第\s*[零一二三四五六七八九十百千万两〇0-9]+\s*[章回节集幕部]/.test(title)) return false;
  if (idx === 0 && (/制作说明|版权|声明|简介|书友|藏书|整理|下载|内容提要|作品相关|前言|自序/.test(title) || (/^片段\s*0*1\b/.test(title) && Number(sg.runeCount || 0) < 900))) {
    return true;
  }
  return false;
}

// Extract real chapter short label (e.g. "第一章", "第12章", "前言") from segment title so books
// with a preface/copyright segment 0 never display Chapter 1 as "第 2 章" (#405).
function formatSegmentShortLabel(sg, fallbackIdx = -1) {
  const idx = Number.isFinite(Number(sg?.index)) ? Number(sg.index) : Number(fallbackIdx);
  const title = String(sg?.title || "").trim();
  if (title) {
    const chMatch = title.match(/^(第\s*[零一二三四五六七八九十百千万两〇0-9]+\s*[章回节集幕部])/);
    if (chMatch) return chMatch[1].replace(/\s+/g, "");
    const specialMatch = title.match(/^(序章|序言|楔子|引子|前言|番外|尾声|后记)/);
    if (specialMatch) return specialMatch[1];
    if (isNonStoryPrefaceSegment(sg)) return "前言";
  }
  return idx >= 0 ? `第${idx + 1}章` : "本章";
}

function formatRuneCount(count) {
  const n = Math.max(0, Number(count) || 0);
  if (!n) return "0 字";
  if (n >= 10000) return `${(n / 10000).toFixed(n >= 100000 ? 1 : 2)} 万字`;
  return `${n} 字`;
}

function formatNovelCharCount(raw) {
  return formatRuneCount([...String(raw || "").trim()].length);
}

/**
 * Builds an image model <select> where every option explicitly displays the vendor/channel
 * prefix (`【官网】gpt-image-2.6` or `【厂商名】模型名`) even when the select is closed (#312).
 */
export function buildVendorImageModelSelect(modelsData = {}, currentRef = "", { allowFollow = false, followLabel = "🔗 跟随导演台生图模型" } = {}) {
  const sel = el("select", {
    class: "select select-sm",
    style: { width: "100%", maxWidth: "100%" },
    "aria-label": "选择生图厂商与模型",
  });

  if (allowFollow) {
    sel.appendChild(el("option", { value: "" }, followLabel));
  }

  const rawSite = modelsData?.site;
  const siteModels = Array.isArray(rawSite)
    ? rawSite
    : (rawSite?.specifications || rawSite?.models || rawSite?.items || []);
  const providers = Array.isArray(modelsData?.providers) ? modelsData.providers : [];
  const siteGroupLabel = modelsData?.loggedIn ? "手绘风官网模型" : "手绘风官网模型（需登录）";

  const gSite = el("optgroup", { label: siteGroupLabel });
  const seenRefs = new Set();
  for (const m of siteModels) {
    if (m && m.enabled === false) continue;
    const id = m?.model || m?.id || "";
    if (!id) continue;
    const ref = `site:${id}`;
    if (seenRefs.has(ref)) continue;
    seenRefs.add(ref);
    const label = m.label || m.name || id;
    gSite.appendChild(el("option", { value: ref }, `【官网】${label}`));
  }
  if (gSite.children.length > 0) sel.appendChild(gSite);

  for (const p of providers) {
    const models = p?.models || [];
    if (!models.length) continue;
    const vendorName = p.name || p.id || "第三方";
    const g = el("optgroup", { label: `第三方生图厂商 · ${vendorName}` });
    for (const m of models) {
      const ref = `${p.id}:${m.id}`;
      const label = m.label || m.name || m.id;
      g.appendChild(el("option", { value: ref }, `【${vendorName}】${label}`));
    }
    sel.appendChild(g);
  }

  if (sel.options.length === 0 || (!allowFollow && sel.options.length === 0)) {
    sel.appendChild(el("option", { value: "site:gpt-image-2.6" }, "【官网】gpt-image-2.6"));
  }

  const hasOption = (v) => Array.from(sel.options).some((o) => o.value === v);
  if (allowFollow && !currentRef) {
    sel.value = "";
  } else if (currentRef && hasOption(currentRef)) {
    sel.value = currentRef;
  } else if (modelsData?.defaultModel && hasOption(modelsData.defaultModel)) {
    sel.value = modelsData.defaultModel;
  } else if (hasOption("site:gpt-image-2.6")) {
    sel.value = "site:gpt-image-2.6";
  }
  return sel;
}

export function normalizeNovelPromoNode(n, catalog) {
  if (n.type === "novel_book") {
    return {
      ...n,
      title: n.title || "1. 小说导入与管理",
      projectId: String(n.projectId || ""),
      chapterId: String(n.chapterId || ""),
      chapterSeq: Math.max(1, Number(n.chapterSeq || 1)),
      novelTitle: String(n.novelTitle || ""),
      eraSpec: String(n.eraSpec || ""),
      style: String(n.style || "").trim(),
      styleUserPicked: Boolean(n.styleUserPicked),
      bookId: String(n.bookId || ""),
      bookTotalRunes: Number(n.bookTotalRunes || 0),
      bookSegmentCount: Number(n.bookSegmentCount || 0),
      bookStructureKind: String(n.bookStructureKind || ""),
      sliceMode: String(n.sliceMode || ""),
      sliceSegmentStart: Number.isFinite(Number(n.sliceSegmentStart)) && n.sliceSegmentStart !== "" && n.sliceSegmentStart !== null && n.sliceSegmentStart !== undefined ? Number(n.sliceSegmentStart) : -1,
      sliceSegmentEnd: Number.isFinite(Number(n.sliceSegmentEnd)) && n.sliceSegmentEnd !== "" && n.sliceSegmentEnd !== null && n.sliceSegmentEnd !== undefined ? Number(n.sliceSegmentEnd) : -1,
      sliceStartRune: Number(n.sliceStartRune || 0),
      sliceEndRune: Number(n.sliceEndRune || 0),
      sliceWindowRunes: clampInt(n.sliceWindowRunes, 2000, 40000, 12000),
      sliceLabel: String(n.sliceLabel || ""),
      runMode: n.runMode === "multi" ? "multi" : "single",
      selectedSegments: Array.isArray(n.selectedSegments)
        ? [...new Set(n.selectedSegments.map((x) => Number(x)).filter((x) => Number.isInteger(x) && x >= 0))].sort((a, b) => a - b)
        : [],
      multiStartSeg: Number.isFinite(Number(n.multiStartSeg)) ? Number(n.multiStartSeg) : -1,
      multiEndSeg: Number.isFinite(Number(n.multiEndSeg)) ? Number(n.multiEndSeg) : -1,
      autoCharRefs: n.autoCharRefs !== false,
      autoVoices: n.autoVoices !== false,
    };
  }

  if (n.type === "novel_source") {
    const defImgCnt = clampInt(n.defaultImageCount, 1, 20, 8);
    const rawEps = Array.isArray(n.episodes) ? n.episodes : [];
    return {
      ...n,
      title: n.title || "1. 小说原作与分集",
      projectId: String(n.projectId || ""),
      chapterId: String(n.chapterId || ""),
      novelTitle: String(n.novelTitle || ""),
      novelText: String(n.novelText || ""),
      bookId: String(n.bookId || ""),
      bookTotalRunes: Number(n.bookTotalRunes || 0),
      bookSegmentCount: Number(n.bookSegmentCount || 0),
      bookStructureKind: String(n.bookStructureKind || ""),
      sliceMode: String(n.sliceMode || ""),
      sliceSegmentStart: Number.isFinite(Number(n.sliceSegmentStart)) && n.sliceSegmentStart !== "" && n.sliceSegmentStart !== null && n.sliceSegmentStart !== undefined ? Number(n.sliceSegmentStart) : -1,
      sliceSegmentEnd: Number.isFinite(Number(n.sliceSegmentEnd)) && n.sliceSegmentEnd !== "" && n.sliceSegmentEnd !== null && n.sliceSegmentEnd !== undefined ? Number(n.sliceSegmentEnd) : -1,
      sliceStartRune: Number(n.sliceStartRune || 0),
      sliceEndRune: Number(n.sliceEndRune || 0),
      sliceWindowRunes: clampInt(n.sliceWindowRunes, 2000, 40000, 12000),
      sliceLabel: String(n.sliceLabel || ""),
      incrementalBible: Boolean(n.incrementalBible),
      episodeWriteMode: ["auto", "append", "replace"].includes(n.episodeWriteMode) ? n.episodeWriteMode : "auto",
      lastAnalyzedTextSig: String(n.lastAnalyzedTextSig || ""),
      previousContext: String(n.previousContext || ""),
      chapterSeq: Math.max(1, Number(n.chapterSeq || 1)),
      splitMode: n.splitMode === "episodes" ? "episodes" : "single",
      episodeCountMode: n.episodeCountMode === "custom" ? "custom" : "auto",
      episodeCount: clampInt(n.episodeCount, 2, 15, 3),
      imageCountMode: n.imageCountMode === "custom" ? "custom" : "auto",
      defaultImageCount: defImgCnt,
      aiPacingReason: String(n.aiPacingReason || ""),
      aiStoryCore: String(n.aiStoryCore || ""),
      narrativePov: ["first_person", "third_person", "dialogue"].includes(n.narrativePov) ? n.narrativePov : "first_person",
      adaptStyle: n.adaptStyle === "faithful_immersive" ? "faithful_immersive" : "viral_hook",
      direction: String(n.direction || ""),
      modelRef: String(n.modelRef || ""),
      episodes: rawEps.map((ep, idx) => ({
        id: String(ep?.id || shortId("tp")),
        index: idx,
        topic: String(ep?.topic || ""),
        sourceLabel: String(ep?.sourceLabel || ""),
        openingHook: String(ep?.openingHook || ""),
        angle: String(ep?.angle || ""),
        sourceExcerpt: String(ep?.sourceExcerpt || ""),
        payoff: String(ep?.payoff || ""),
        cliffhanger: String(ep?.cliffhanger || ""),
        suspense: String(ep?.suspense || ""),
        imageCount: clampInt(ep?.imageCount, 1, 20, defImgCnt),
        styleOverride: String(ep?.styleOverride || ""),
        enabled: ep?.enabled !== false,
        status: String(ep?.status || (ep?.enabled === false ? "skipped" : "pending")),
      })),
    };
  }

  if (n.type === "novel_bible") {
    const normChars = (Array.isArray(n.characters) ? n.characters : []).map((ch, idx) => normalizeNovelCharacterItem(ch, idx));
    const normProps = (Array.isArray(n.props) ? n.props : []).map((pr, idx) => normalizeNovelPropItem(pr, idx));
    const normScenes = (Array.isArray(n.scenes) ? n.scenes : []).map((sc, idx) => normalizeNovelSceneItem(sc, idx));
    return {
      ...n,
      title: n.title || "2. 角色与场景设定",
      projectId: String(n.projectId || ""),
      presetId: String(n.presetId || CUSTOM_BIBLE_ID),
      novelTitle: String(n.novelTitle || ""),
      genre: String(n.genre || ""),
      eraSpec: String(n.eraSpec || ""),
      worldSummary: String(n.worldSummary || ""),
      style: String(n.style || "").trim(),
      styleUserPicked: Boolean(n.styleUserPicked),
      narrativePov: ["first_person", "third_person", "dialogue"].includes(n.narrativePov) ? n.narrativePov : "first_person",
      narratorMode: n.narratorMode === "character" ? "character" : "custom",
      narratorCharacterId: String(n.narratorCharacterId || ""),
      narratorVoiceId: String(n.narratorVoiceId || ""),
      narratorVoicePrompt: String(n.narratorVoicePrompt || ""),
      narratorAuditionLine: String(n.narratorAuditionLine || ""),
      imageModelRef: String(n.imageModelRef || ""), // "" = follow director
      resolution: ["1k", "2k", "4k"].includes(n.resolution) ? n.resolution : "",
      vaultMode: n.vaultMode === "vault" ? "vault" : "onstage",
      chapterScopedTextSig: String(n.chapterScopedTextSig || ""),
      userClearedBible: Boolean(n.userClearedBible),
      activeTab: ["characters", "props", "scenes"].includes(n.activeTab) ? n.activeTab : "characters",
      characters: normChars,
      props: normProps,
      scenes: normScenes,
    };
  }

  if (n.type === "novel_video") {
    return normalizeNovelVideoNode(n);
  }

  if (n.type === "novel_director") {
    const existingStyle1 = String(n.style1 || "").trim();
    const validStrategies = NOVEL_FORMAT_STRATEGIES.map((s) => s.id);
    return {
      ...n,
      title: n.title || "3. 分镜审稿与出图",
      batchId: String(n.batchId || ""),
      gateMode: ["plan_first", "plan_each", "canary", "auto"].includes(n.gateMode) ? n.gateMode : "plan_first",
      formatStrategy: validStrategies.includes(n.formatStrategy) ? n.formatStrategy : "hybrid_promo",
      customLayoutStrategy: n.customLayoutStrategy ? normalizeCustomLayoutStrategy(n.customLayoutStrategy) : null,
      styleStrategy: "single",
      style1: existingStyle1,
      styleUserPicked: Boolean(n.styleUserPicked),
      layout: String(n.layout || "SB-002"),
      ...DIRECTOR_TEXT_OPTIONS,
      ratio: String(n.ratio || "3:4"),
      onError: n.onError === "skip" ? "skip" : "pause",
      autopilotCount: clampInt(n.autopilotCount, 1, 50, 10),
      autoCoreCharacterRefs: Boolean(n.autoCoreCharacterRefs),
      ipRefMode: ["auto", "all", "none"].includes(n.ipRefMode) ? n.ipRefMode : "all",
      modelRef: String(n.modelRef || ""),
      resolution: ["1k", "2k", "4k"].includes(n.resolution) ? n.resolution : "1k",
      platform: String(n.platform || "xiaohongshu"),
      tone: String(n.tone || "悬念沉浸"),
      copyModelRef: String(n.copyModelRef || ""),
      copyRequirement: String(n.copyRequirement || ""),
      skillIds: Array.isArray(n.skillIds) ? n.skillIds.filter(Boolean) : [],
      planSkillIds: Array.isArray(n.planSkillIds) ? n.planSkillIds.filter(Boolean) : [],
    };
  }
  return n;
}

export function buildNovelBibleFromNode(bNode, sNode = null, dNode = null) {
  if (!bNode) return null;
  return {
    id: bNode.presetId && bNode.presetId !== CUSTOM_BIBLE_ID && !String(bNode.presetId).startsWith("preset_") ? bNode.presetId : "",
    projectId: String(bNode.projectId || sNode?.projectId || "").trim(),
    title: String(bNode.novelTitle || sNode?.novelTitle || "").trim(),
    genre: String(bNode.genre || "").trim(),
    eraSpec: String(bNode.eraSpec || "").trim(),
    worldSummary: String(bNode.worldSummary || "").trim(),
    style: String(bNode.style || dNode?.style1 || "").trim(),
    narrativePov: bNode.narrativePov || sNode?.narrativePov || "first_person",
    narratorMode: bNode.narratorMode === "character" ? "character" : "custom",
    narratorCharacterId: String(bNode.narratorCharacterId || "").trim(),
    narratorVoiceId: String(bNode.narratorVoiceId || "").trim(),
    narratorVoicePrompt: String(bNode.narratorVoicePrompt || "").trim(),
    narratorAuditionLine: String(bNode.narratorAuditionLine || "").trim(),
    ...(bNode.shotLookNotes?.length && bNode.chapterScopedTextSig === computeNovelTextSig(sNode?.novelText)
      ? { shotLookNotes: bNode.shotLookNotes } : {}),
    ...(Array.isArray(bNode.lookDirectives) && bNode.lookDirectives.length ? { lookDirectives: bNode.lookDirectives } : {}),
    characters: (bNode.characters || []).map((rawCh, idx) => {
      const ch = normalizeNovelCharacterItem(rawCh, idx);
      return {
        id: ch.id || `char_${idx + 1}`,
        name: String(ch.name || "").trim(),
        aliases: ch.aliases || [],
        roleTag: String(ch.roleTag || "").trim(),
        scope: ch.scope,
        voiceId: String(ch.voiceId || "").trim(),
        voicePrompt: String(ch.voicePrompt || "").trim(),
        auditionLine: String(ch.auditionLine || "").trim(),
        baseFeatures: String(ch.baseFeatures || "").trim(),
        appearance: String(ch.appearance || "").trim(),
        wardrobe: String(ch.wardrobe || "").trim(),
        activeLookId: ch.activeLookId,
        looks: ch.looks,
        refSpecs: Array.isArray(ch.refSpecs) ? ch.refSpecs.filter(Boolean) : [],
      };
    }).filter((ch) => ch.name || ch.appearance || ch.refSpecs.length || ch.looks?.some((l) => l.appearance || l.refSpecs?.length)),
    props: (bNode.props || []).map((pr, idx) => ({
      id: pr.id || `prop_${idx + 1}`,
      name: String(pr.name || "").trim(),
      aliases: Array.isArray(pr.aliases) ? pr.aliases.map((x) => String(x || "").trim()).filter(Boolean) : [],
      inscription: String(pr.inscription || "").trim(),
      ...(Number.isInteger(Number(pr.revealedAtSegment)) && pr.revealedAtSegment !== "" && pr.revealedAtSegment !== null && pr.revealedAtSegment !== undefined && Number(pr.revealedAtSegment) >= 0
        ? { revealedAtSegment: Number(pr.revealedAtSegment) }
        : {}),
      scope: normalizeNovelAssetScope(pr.scope, "arc"),
      description: String(pr.description || "").trim(),
      refSpecs: Array.isArray(pr.refSpecs) ? pr.refSpecs.filter(Boolean) : [],
    })).filter((pr) => pr.name || pr.description || pr.refSpecs.length),
    scenes: (bNode.scenes || []).map((sc, idx) => ({
      id: sc.id || `scene_${idx + 1}`,
      name: String(sc.name || "").trim(),
      scope: normalizeNovelAssetScope(sc.scope, "arc"),
      description: String(sc.description || "").trim(),
      activeVariantId: String(sc.activeVariantId || ""),
      variants: Array.isArray(sc.variants) ? sc.variants : [],
      refSpecs: Array.isArray(sc.refSpecs) ? sc.refSpecs.filter(Boolean) : [],
    })).filter((sc) => sc.name || sc.description || sc.refSpecs.length),
  };
}

export function createNovelPromoController({
  state,
  ctx = null,
  catalog,
  modRes,
  recordEdit,
  renderWorkspace,
  renderDrawer,
  openRefPickerForList,
  xhsBatch,
  saveCanvas,
  autoSaveExecutedCanvas,
  openContinuationCanvas,
  openCanvasById,
  drawEdges = null,
  focusNodeInViewport = null,
  initialNovelStudioRef = null,
}) {
  const chapterRefresh = createChapterRefresh({
    state, xhsBatch, recordEdit, renderWorkspace, saveCanvas,
    signature: computeNovelTextSig, buildBible: buildNovelBibleFromNode,
  });
  let biblesCache = [];
  let biblesLoaded = false;
  let projectsList = [];
  let projectsLoaded = false;
  const projectsById = new Map(); // projectId -> full NovelProject (with Vault & Chapters)
  const inflightProjectLoads = new Set();
  const bookSegmentsById = new Map(); // bookId -> [{ index, title, runeCount }]
  const inflightBookSegLoads = new Set();
  const localChapterSnapshots = new Map(); // `${bookId || projectId}::seg_${segIdx}` -> chapter node snapshot (#363)
  let activeAutopilotSession = null; // live multi-chapter coordinator state (#364)
  let checkedAutopilotBookKey = "";
  const analyzingIds = new Set();
  const importingBookIds = new Set();
  const assetJobs = new Map(); // `${nodeId}:${kind}:${assetId}` -> live job tracking object
  let activeSourceStudio = null; // { nodeId, paintAll, focusEpisode, close }
  let activeBibleStudio = null; // { nodeId, refreshLiveSlots, paintAll, close }
  let pollAssetTimer = null;
  let elapsedTickTimer = null;
  let syncInFlight = false;
  let batchSession = {
    active: false,
    nodeId: "",
    total: 0,
    completed: 0,
    failed: 0,
    canceled: 0,
    pending: [], // [{ nodeId, kind, itemId }]
    concurrency: 2,
    stopped: false,
    startedAt: 0,
  };

  async function ensureBiblesLoaded() {
    try {
      const res = await api("GET", "/api/canvas/novel/bibles");
      biblesCache = Array.isArray(res?.items) ? res.items : [];
      biblesLoaded = true;
    } catch {
      biblesLoaded = true;
    }
  }

  async function ensureProjectsLoaded({ force = false } = {}) {
    if (projectsLoaded && !force) return projectsList;
    try {
      const res = await api("GET", "/api/canvas/novel/projects");
      projectsList = Array.isArray(res?.items) ? res.items : [];
      projectsLoaded = true;
    } catch {
      projectsLoaded = true;
    }
    return projectsList;
  }

  async function loadProjectDetail(projectId, { force = false } = {}) {
    const pid = String(projectId || "").trim();
    if (!pid) return null;
    if (!force && projectsById.has(pid)) return projectsById.get(pid);
    if (inflightProjectLoads.has(pid)) return projectsById.get(pid) || null;
    inflightProjectLoads.add(pid);
    try {
      const res = await api("GET", `/api/canvas/novel/projects/${encodeURIComponent(pid)}`);
      if (res?.project?.id) {
        projectsById.set(res.project.id, res.project);
        const projStyle = String(res.project.style || res.project.vault?.style || "").trim();
        const { bkNode, sNode, bNode, dNode } = getGraphNovelNodes();
        if (projStyle && getActiveProjectId() === res.project.id) {
          if (bkNode && !bkNode.style) bkNode.style = projStyle;
          if ((bNode || dNode) && !bNode?.styleUserPicked && !dNode?.styleUserPicked) {
            applyCanonicalNovelStyle(bNode, projStyle, { userPicked: true, dirNode: dNode });
          }
        }
        if (bkNode && bkNode.projectId === res.project.id) {
          syncBookNodeDownstream(bkNode, sNode, bNode);
        }
        return res.project;
      }
    } catch {
      // Ignore missing/deleted project
    } finally {
      inflightProjectLoads.delete(pid);
    }
    return null;
  }

  function getGraphNovelNodes() {
    const nodes = state.graph?.nodes || [];
    const bkNode = nodes.find((n) => n.type === "novel_book") || null;
    const sNode = (bkNode ? findConnectedNode(bkNode.id, "novel_source") : null) || nodes.find((n) => n.type === "novel_source") || null;
    const bNode = (sNode ? findConnectedNode(sNode.id, "novel_bible") : null) || nodes.find((n) => n.type === "novel_bible") || null;
    const dNode = (sNode ? findConnectedNode(sNode.id, "novel_director") : null) || (bNode ? findConnectedNode(bNode.id, "novel_director") : null) || nodes.find((n) => n.type === "novel_director") || null;
    return { bkNode, sNode, bNode, dNode };
  }

  function findLinkedUpstreamBookNode(sourceNode) {
    if (!sourceNode) return null;
    const edges = state.graph?.edges || [];
    const nodes = state.graph?.nodes || [];
    for (const e of edges) {
      if (e.to === sourceNode.id) {
        const hit = nodes.find((n) => n.id === e.from && n.type === "novel_book");
        if (hit) return hit;
      }
    }
    return null;
  }

  function findPersistedChapterInProject(proj, { segmentIndex = -1, sliceLabel = "" } = {}) {
    if (!proj?.chapters?.length) return null;
    const cleanLbl = String(sliceLabel || "").split("（")[0].trim();
    return proj.chapters.find((ch) => {
      if (segmentIndex >= 0 && Number.isFinite(Number(ch.segmentIndex)) && Number(ch.segmentIndex) === segmentIndex) return true;
      if (segmentIndex >= 0 && ch.segmentIndex === undefined && ch.seq === segmentIndex + 1 && (ch.episodes?.length || ch.batchId)) return true;
      if (cleanLbl && String(ch.sliceLabel || ch.title || "").split("（")[0].trim() === cleanLbl && (ch.episodes?.length || ch.batchId)) return true;
      return false;
    }) || null;
  }

  // Hydrate persisted chapter decomposition (episodes/storyCore/pacingReason + chapterBible/batchId)
  // onto Node 2/3/4 whenever mounting a book or reopening a canvas after restart (#404).
  function hydratePersistedChapterWorkFromProject(bkNode, sNode, bNode, dNode, proj, { force = false, sliceText = "" } = {}) {
    if (!proj?.chapters?.length || !sNode) return null;
    const segIdx = Number.isFinite(Number(bkNode?.sliceSegmentStart)) && Number(bkNode?.sliceSegmentStart) >= 0
      ? Number(bkNode.sliceSegmentStart)
      : (Number.isFinite(Number(sNode.sliceSegmentStart)) && Number(sNode.sliceSegmentStart) >= 0 ? Number(sNode.sliceSegmentStart) : -1);
    const sliceLbl = String(bkNode?.sliceLabel || sNode.sliceLabel || "");
    const hit = findPersistedChapterInProject(proj, { segmentIndex: segIdx, sliceLabel: sliceLbl });
    if (!hit) return null;

    let restoredEps = 0;
    const hasLocalEps = Array.isArray(sNode.episodes) && sNode.episodes.length > 0;
    if ((force || (!hasLocalEps && !sNode.userClearedEpisodes)) && Array.isArray(hit.episodes) && hit.episodes.length > 0) {
      sNode.episodes = JSON.parse(JSON.stringify(hit.episodes)).map((ep, idx) => ({
        ...ep,
        index: idx,
        enabled: ep.enabled !== false,
      }));
      sNode.userClearedEpisodes = false;
      sNode.aiStoryCore = String(hit.storyCore || sNode.aiStoryCore || "");
      sNode.aiPacingReason = String(hit.pacingReason || sNode.aiPacingReason || "");
      if (sNode.novelText || sliceText) {
        sNode.lastAnalyzedTextSig = computeNovelTextSig(sNode.novelText || sliceText);
      }
      sNode.incrementalBible = true;
      if (hit.id) sNode.chapterId = hit.id;
      if (hit.seq) sNode.chapterSeq = Math.max(1, Number(hit.seq));
      if (bkNode) {
        if (hit.id) bkNode.chapterId = hit.id;
        if (hit.seq) bkNode.chapterSeq = Math.max(1, Number(hit.seq));
      }
      restoredEps = sNode.episodes.length;
    }

    if (bNode && hit.chapterBible && (force || (!bNode.userClearedBible && !((bNode.characters?.length || 0) + (bNode.props?.length || 0) + (bNode.scenes?.length || 0))))) {
      applyScopedProjectBibleToNode(bNode, hit.chapterBible);
      if (proj.vault) mergeBibleVoiceDonations(bNode, proj.vault);
      bNode.chapterScopedTextSig = computeNovelTextSig(sNode.novelText || sliceText || "");
    }

    if (dNode && !dNode.batchId && hit.batchId && (force || restoredEps > 0)) {
      dNode.batchId = String(hit.batchId || "");
      state.activeBatchId = dNode.batchId;
      if (dNode.batchId && xhsBatch?.refreshBatchDetail) {
        void xhsBatch.refreshBatchDetail(dNode.batchId).then(() => renderWorkspace());
      }
    }

    return { hit, restoredEps };
  }

  function syncBookNodeDownstream(bkNode, sNode = null, bNode = null) {
    if (!bkNode) return;
    const { sNode: defS, bNode: defB, dNode: defD } = getGraphNovelNodes();
    const s = sNode || defS;
    const b = bNode || defB;
    const d = defD;
    const pid = String(bkNode.projectId || s?.projectId || b?.projectId || "").trim();
    const cachedProj = pid ? projectsById.get(pid) : null;
    const summaryProj = !cachedProj && pid ? projectsList.find((p) => p.id === pid) : null;
    const inheritedStyle = String(
      bkNode.style
      || cachedProj?.style
      || cachedProj?.vault?.style
      || summaryProj?.style
      || ""
    ).trim();
    if (inheritedStyle && !bkNode.style) {
      bkNode.style = inheritedStyle;
    }
    if (s) {
      if (bkNode.projectId && !s.projectId) s.projectId = bkNode.projectId;
      if (bkNode.novelTitle) s.novelTitle = bkNode.novelTitle;
      if (bkNode.bookId) {
        s.bookId = bkNode.bookId;
        s.bookTotalRunes = Number(bkNode.bookTotalRunes || s.bookTotalRunes || 0);
        s.bookSegmentCount = Number(bkNode.bookSegmentCount || s.bookSegmentCount || 0);
        s.bookStructureKind = String(bkNode.bookStructureKind || s.bookStructureKind || "");
        s.sliceMode = String(bkNode.sliceMode || s.sliceMode || "");
        if (Number.isFinite(Number(bkNode.sliceSegmentStart)) && Number(bkNode.sliceSegmentStart) >= 0) {
          s.sliceSegmentStart = Number(bkNode.sliceSegmentStart);
        }
        if (Number.isFinite(Number(bkNode.sliceSegmentEnd)) && Number(bkNode.sliceSegmentEnd) >= 0) {
          s.sliceSegmentEnd = Number(bkNode.sliceSegmentEnd);
        }
        s.sliceStartRune = Number(bkNode.sliceStartRune ?? s.sliceStartRune ?? 0);
        s.sliceEndRune = Number(bkNode.sliceEndRune ?? s.sliceEndRune ?? 0);
        s.sliceWindowRunes = Number(bkNode.sliceWindowRunes || s.sliceWindowRunes || 12000);
        if (bkNode.sliceLabel) s.sliceLabel = bkNode.sliceLabel;
      }
      if (bkNode.chapterSeq) s.chapterSeq = Math.max(1, Number(bkNode.chapterSeq));
      if (cachedProj?.chapters?.length) {
        hydratePersistedChapterWorkFromProject(bkNode, s, b, d, cachedProj, { force: false });
      }
    }
    if (b) {
      const bkTitleClean = String(bkNode.novelTitle || "").trim();
      const bTitleClean = String(b.novelTitle || "").trim();
      const bibleMismatched = Boolean(
        bkNode.bookId && (
          (bkTitleClean && bTitleClean && bTitleClean !== bkTitleClean)
          || (bkNode.projectId && b.projectId && b.projectId !== bkNode.projectId)
          || (!bkNode.projectId && Boolean(b.projectId))
        )
      );
      if (bibleMismatched) {
        b.projectId = bkNode.projectId || "";
        b.novelTitle = bkTitleClean || b.novelTitle;
        b.eraSpec = bkNode.eraSpec || "";
      } else {
        if (bkNode.projectId && !b.projectId) b.projectId = bkNode.projectId;
        if (bkTitleClean && (!bTitleClean || bTitleClean === "烬雪断簪录")) b.novelTitle = bkTitleClean;
        if (bkNode.eraSpec && !b.eraSpec) b.eraSpec = bkNode.eraSpec;
      }
      const bIsEmpty = !((b.characters?.length || 0) + (b.props?.length || 0) + (b.scenes?.length || 0));
      if (((bIsEmpty && !b.userClearedBible) || bibleMismatched) && cachedProj?.vault && !isDemoSampleBibleData(cachedProj.vault)) {
        const vHasAssets = (cachedProj.vault.characters?.length || 0) + (cachedProj.vault.props?.length || 0) + (cachedProj.vault.scenes?.length || 0) > 0;
        if (vHasAssets || cachedProj.vault.worldSummary || cachedProj.vault.eraSpec) {
          const curSegForHyd = Number.isFinite(Number(bkNode?.sliceSegmentStart)) && Number(bkNode.sliceSegmentStart) >= 0
            ? Number(bkNode.sliceSegmentStart)
            : (Number.isFinite(Number(s?.sliceSegmentStart)) && Number(s.sliceSegmentStart) >= 0 ? Number(s.sliceSegmentStart) : -1);
          const matchedChForNode = (curSegForHyd >= 0 && Array.isArray(cachedProj.chapters))
            ? cachedProj.chapters.find((c) => Number(c.segmentIndex) === curSegForHyd || (c.segmentIndex == null && Number(c.seq) === curSegForHyd + 1)) || null
            : null;
          applyBookBibleHydration(b, bkTitleClean || cachedProj.title, {
            ...cachedProj.vault,
            projectId: cachedProj.id,
            title: cachedProj.title || cachedProj.vault.title || bkTitleClean || "",
            genre: cachedProj.genre || cachedProj.vault.genre || "",
            eraSpec: cachedProj.eraSpec || cachedProj.vault.eraSpec || bkNode.eraSpec || "",
            worldSummary: cachedProj.worldSummary || cachedProj.vault.worldSummary || "",
            style: inheritedStyle || cachedProj.style || cachedProj.vault.style || "",
            narrativePov: cachedProj.narrativePov || cachedProj.vault.narrativePov || s?.narrativePov || "first_person",
          }, {
            projectId: cachedProj.id,
            eraSpec: bkNode.eraSpec || cachedProj.eraSpec || "",
            narrativePov: cachedProj.narrativePov || s?.narrativePov || "",
            overrideStyle: inheritedStyle,
            chapterText: String(s?.novelText || ""),
            chapterRecord: matchedChForNode,
          });
        }
      } else if (bibleMismatched && !bkNode.projectId) {
        applyBookBibleHydration(b, bkTitleClean, null, {
          projectId: "",
          eraSpec: bkNode.eraSpec || "",
          overrideStyle: inheritedStyle,
        });
      }
    }
    if (inheritedStyle) {
      if (b && !b.styleUserPicked) {
        applyCanonicalNovelStyle(b, inheritedStyle, { userPicked: true, dirNode: d });
      } else if (!b && d && !d.styleUserPicked) {
        applyCanonicalNovelStyle(null, inheritedStyle, { userPicked: true, dirNode: d });
      } else if (d && !d.styleUserPicked && d.style1 !== (b?.style || inheritedStyle)) {
        d.style1 = b?.style || inheritedStyle;
        d.styleUserPicked = true;
      }
    }
    if (pid && !cachedProj && !inflightProjectLoads.has(pid)) {
      void loadProjectDetail(pid).then((loaded) => {
        if (loaded) renderWorkspace();
      });
    }
  }

  function syncBookPipelineDownstream() {
    const { bkNode, sNode, bNode, dNode } = getGraphNovelNodes();
    if (bkNode) {
      syncBookNodeDownstream(bkNode, sNode, bNode);
      return;
    }
    const bibStyle = String(bNode?.style || "").trim();
    if (bibStyle && dNode && !dNode.styleUserPicked && dNode.style1 !== bibStyle) {
      dNode.style1 = bibStyle;
    }
  }

  function getActiveProjectId() {
    const { bkNode, sNode, bNode } = getGraphNovelNodes();
    const pid = String(bkNode?.projectId || sNode?.projectId || bNode?.projectId || "").trim();
    if (pid) {
      if (bkNode && bkNode.projectId !== pid) bkNode.projectId = pid;
      if (sNode && sNode.projectId !== pid) sNode.projectId = pid;
      if (bNode && bNode.projectId !== pid) bNode.projectId = pid;
    }
    return pid;
  }

  function buildCurrentChapterSummary() {
    const { bkNode, sNode, bNode, dNode } = getGraphNovelNodes();
    const rawSeg = Number.isFinite(Number(bkNode?.sliceSegmentStart)) && Number(bkNode?.sliceSegmentStart) >= 0
      ? Number(bkNode.sliceSegmentStart)
      : (Number.isFinite(Number(sNode?.sliceSegmentStart)) && Number(sNode?.sliceSegmentStart) >= 0 ? Number(sNode.sliceSegmentStart) : -1);
    const seq = rawSeg >= 0 ? rawSeg + 1 : Math.max(1, Number(bkNode?.chapterSeq || sNode?.chapterSeq || 1));
    const eps = Array.isArray(sNode?.episodes) ? sNode.episodes : [];
    const batchLive = dNode?.batchId ? xhsBatch?.getBatchDetail?.(dNode.batchId) : null;
    const doneImages = Number(batchLive?.stats?.doneImages || 0);
    let status = "draft";
    if (doneImages > 0 || batchLive?.batch?.status === "completed") status = "done";
    else if (dNode?.batchId) status = "planned";
    else if (eps.length > 0) status = "analyzed";
    const srcLabel = sNode ? detectEpisodeSourceLabel(sNode) : `第 ${seq} 章`;
    return {
      id: rawSeg >= 0 ? `seg_${rawSeg}` : String(sNode?.chapterId || bkNode?.chapterId || `ch_${seq}`),
      seq,
      segmentIndex: rawSeg >= 0 ? rawSeg : undefined,
      title: srcLabel || `第 ${seq} 章`,
      sliceLabel: String(bkNode?.sliceLabel || sNode?.sliceLabel || ""),
      startRune: Number(bkNode?.sliceStartRune || sNode?.sliceStartRune || 0),
      endRune: Number(bkNode?.sliceEndRune || sNode?.sliceEndRune || 0),
      canvasId: String(state.docId || ""),
      batchId: String(dNode?.batchId || ""),
      episodeCount: eps.length,
      doneImages,
      status,
      storyCore: String(sNode?.aiStoryCore || ""),
      pacingReason: String(sNode?.aiPacingReason || ""),
      episodes: JSON.parse(JSON.stringify(eps)),
      handoffSummary: buildPreviousContextFromEpisodes(eps),
      activeCharacterIds: (bNode?.characters || []).map((c) => c.id).filter(Boolean),
      activePropIds: (bNode?.props || []).map((p) => p.id).filter(Boolean),
      activeSceneIds: (bNode?.scenes || []).map((s) => s.id).filter(Boolean),
    };
  }

  async function syncCurrentChapterToProject({ silent = true, forceCreate = false } = {}) {
    const { bkNode, sNode, bNode, dNode } = getGraphNovelNodes();
    if (!bkNode && !sNode && !bNode) return null;

    // Always write progress back to Novel Studio or Article chapter frontmatter when present (#658, #664).
    if (sNode?.novelStudioRef?.projectDir) {
      try {
        if (!state.docId && typeof saveCanvas === "function") {
          await saveCanvas({ silent: true, auto: true });
        }
        const nsSummary = buildCurrentChapterSummary();
        await api("POST", "/api/novel-studio/chapter/sync-status", {
          dir: sNode.novelStudioRef.projectDir,
          adaptation: sNode.novelStudioRef.adaptation || "",
          adaptationPath: sNode.novelStudioRef.adaptationPath || "",
          chapterKey: sNode.novelStudioRef.chapterKey || "",
          status: nsSummary.status,
          canvasId: nsSummary.canvasId || String(state.docId || ""),
          expectedCanvasId: String(state.docId || ""),
          doneImages: nsSummary.doneImages || 0,
          handoffSummary: sNode.sourceMode === "script" ? "" : nsSummary.handoffSummary || "",
        });
      } catch {}
    } else if (sNode?.articleChapterPath) {
      try {
        if (!state.docId && typeof saveCanvas === "function") {
          await saveCanvas({ silent: true, auto: true });
        }
        const artSummary = buildCurrentChapterSummary();
        await api("POST", "/api/article/novel/sync-chapter-status", {
          chapterPath: sNode.articleChapterPath,
          status: artSummary.status,
          canvasId: artSummary.canvasId || String(state.docId || ""),
          doneImages: artSummary.doneImages || 0,
          handoffSummary: artSummary.handoffSummary || "",
        });
      } catch {}
    }

    let pid = getActiveProjectId();
    if (!pid && !forceCreate) return null;

    if (!state.docId && typeof saveCanvas === "function") {
      await saveCanvas({ silent: true, auto: true });
    }
    const chSummary = buildCurrentChapterSummary();
    if (bkNode && !bkNode.chapterId) bkNode.chapterId = chSummary.id;
    if (sNode && !sNode.chapterId) sNode.chapterId = chSummary.id;
    const chapterBible = bNode ? buildNovelBibleFromNode(bNode, sNode, dNode) : null;
    const styleCode = resolveCanonicalNovelStyle(bNode, dNode);

    try {
      if (!pid) {
        const bookTitle = String(bkNode?.novelTitle || sNode?.novelTitle || bNode?.novelTitle || state.name || "未命名连载小说")
          .replace(/·第\d+章$/, "")
          .trim() || "未命名连载小说";
        const createdRes = await api("POST", "/api/canvas/novel/projects", {
          title: bookTitle,
          genre: bNode?.genre || "",
          eraSpec: bkNode?.eraSpec || bNode?.eraSpec || "",
          worldSummary: bNode?.worldSummary || "",
          style: styleCode || "",
          narrativePov: sNode?.narrativePov || bNode?.narrativePov || "first_person",
          adaptStyle: sNode?.adaptStyle || "viral_hook",
          bookId: bkNode?.bookId || sNode?.bookId || "",
          vault: chapterBible || { title: bookTitle },
          chapters: [chSummary],
        });
        const savedProj = createdRes?.project;
        if (savedProj?.id) {
          pid = savedProj.id;
          if (bkNode) bkNode.projectId = pid;
          if (sNode) sNode.projectId = pid;
          if (bNode) bNode.projectId = pid;
          projectsById.set(pid, savedProj);
          await ensureProjectsLoaded({ force: true });
          recordEdit(false);
          if (state.docId && typeof saveCanvas === "function") {
            await saveCanvas({ silent: true, auto: true });
          }
          if (!silent) {
            renderWorkspace();
            toast(`📚 已创建连载小说项目《${savedProj.title}》，当前画布已登记为第 ${chSummary.seq} 章`);
          }
          return savedProj;
        }
        return null;
      }

      const syncRes = await api("POST", `/api/canvas/novel/projects/${encodeURIComponent(pid)}/sync-chapter`, {
        chapter: chSummary,
        chapterBible,
        style: styleCode || "",
        eraSpec: bkNode?.eraSpec || bNode?.eraSpec || "",
        worldSummary: bNode?.worldSummary || "",
        bookId: bkNode?.bookId || sNode?.bookId || "",
      });
      if (syncRes?.project?.id) {
        projectsById.set(syncRes.project.id, syncRes.project);
        void ensureProjectsLoaded({ force: true });
        if (!silent) {
          renderWorkspace();
          toast(`📚 已同步至《${syncRes.project.title}》全书总库`);
        }
        return syncRes.project;
      }
    } catch (e) {
      if (!silent) toast(e?.message || "同步小说连载项目失败");
    }
    return null;
  }

  let voiceVaultSyncTimer = null;
  function scheduleVoiceVaultSync(bibleNode = null) {
    if (voiceVaultSyncTimer) clearTimeout(voiceVaultSyncTimer);
    voiceVaultSyncTimer = setTimeout(() => {
      voiceVaultSyncTimer = null;
      const { bkNode, sNode, bNode } = getGraphNovelNodes();
      const targetB = bibleNode || bNode;
      const hasBookOrProj = Boolean(getActiveProjectId() || bkNode?.bookId || sNode?.bookId || targetB?.novelTitle);
      if (hasBookOrProj) {
        void syncCurrentChapterToProject({ silent: true, forceCreate: Boolean(bkNode?.bookId || sNode?.bookId) });
      }
      if (targetB?.presetId && targetB.presetId !== CUSTOM_BIBLE_ID && !String(targetB.presetId).startsWith("preset_")) {
        void syncBibleToLibrary(targetB, { silent: true });
      }
    }, 700);
  }

  function hasConfiguredVoicesOnBibleNode(bibleNode) {
    if (!bibleNode) return false;
    if (bibleNode.narratorMode === "character" && bibleNode.narratorCharacterId) return true;
    if (String(bibleNode.narratorVoicePrompt || "").trim() || String(bibleNode.narratorVoiceId || "").trim()) return true;
    return (bibleNode.characters || []).some((c) => isCharacterVoiceConfigured(c));
  }

  function applyScopedProjectBibleToNode(bibleNode, scopedBible) {
    if (!bibleNode || !scopedBible) return;
    if (scopedBible.projectId) bibleNode.projectId = scopedBible.projectId;
    if (scopedBible.title) bibleNode.novelTitle = scopedBible.title;
    if (scopedBible.genre) bibleNode.genre = scopedBible.genre;
    if (scopedBible.eraSpec) bibleNode.eraSpec = scopedBible.eraSpec;
    if (scopedBible.worldSummary) bibleNode.worldSummary = scopedBible.worldSummary;
    if (scopedBible.style && !bibleNode.styleUserPicked) {
      applyCanonicalNovelStyle(bibleNode, scopedBible.style, { userPicked: true });
    }
    bibleNode.narrativePov = scopedBible.narrativePov || bibleNode.narrativePov || "first_person";
    if (scopedBible.narratorMode === "character" && scopedBible.narratorCharacterId) {
      bibleNode.narratorMode = "character";
      bibleNode.narratorCharacterId = scopedBible.narratorCharacterId;
    }
    if (scopedBible.narratorVoiceId) bibleNode.narratorVoiceId = scopedBible.narratorVoiceId;
    if (scopedBible.narratorVoicePrompt) bibleNode.narratorVoicePrompt = scopedBible.narratorVoicePrompt;
    if (scopedBible.narratorAuditionLine) bibleNode.narratorAuditionLine = scopedBible.narratorAuditionLine;
    if (Array.isArray(scopedBible.lookDirectives)) {
      bibleNode.lookDirectives = JSON.parse(JSON.stringify(scopedBible.lookDirectives));
    }

    const prevCharsById = new Map((bibleNode.characters || []).map((c) => [c.id, c]));
    const prevCharsByName = new Map((bibleNode.characters || []).filter((c) => c.name).map((c) => [c.name, c]));
    const prevPropsById = new Map((bibleNode.props || []).map((p) => [p.id, p]));
    const prevScenesById = new Map((bibleNode.scenes || []).map((s) => [s.id, s]));
    bibleNode.characters = (scopedBible.characters || []).map((ch, idx) => {
      const prev = prevCharsById.get(ch.id) || prevCharsByName.get(ch.name);
      return normalizeNovelCharacterItem({
        ...ch,
        voiceId: ch.voiceId || prev?.voiceId || "",
        voicePrompt: ch.voicePrompt || prev?.voicePrompt || "",
        auditionLine: ch.auditionLine || prev?.auditionLine || "",
        layout: prev?.layout || ch.layout || "",
        ratio: prev?.ratio || ch.ratio || "",
      }, idx);
    });
    bibleNode.props = (scopedBible.props || []).map((pr, idx) => {
      const prev = prevPropsById.get(pr.id);
      return normalizeNovelPropItem({ ...pr, layout: prev?.layout || pr.layout || "", ratio: prev?.ratio || pr.ratio || "" }, idx);
    });
    bibleNode.scenes = (scopedBible.scenes || []).map((sc, idx) => {
      const prev = prevScenesById.get(sc.id);
      return normalizeNovelSceneItem({ ...sc, layout: prev?.layout || sc.layout || "", ratio: prev?.ratio || sc.ratio || "" }, idx);
    });
    if ((bibleNode.characters?.length || 0) + (bibleNode.props?.length || 0) + (bibleNode.scenes?.length || 0) > 0) {
      bibleNode.userClearedBible = false;
    }
  }

  function countLockedRefsOnBibleObj(bibleObj) {
    if (!bibleObj) return 0;
    let cnt = 0;
    (bibleObj.characters || []).forEach((c) => {
      if (Array.isArray(c.looks) && c.looks.length) {
        c.looks.forEach((lk) => { if (lk?.refSpecs?.length) cnt++; });
      } else if (c?.refSpecs?.length) {
        cnt++;
      }
    });
    (bibleObj.props || []).forEach((p) => { if (p?.refSpecs?.length) cnt++; });
    (bibleObj.scenes || []).forEach((sc) => {
      if (sc?.refSpecs?.length) cnt++;
      (sc.variants || []).forEach((v) => { if (v?.refSpecs?.length) cnt++; });
    });
    return cnt;
  }

  function clearAllRefsOnBibleObj(bibleObj) {
    if (!bibleObj) return 0;
    let cleared = 0;
    (bibleObj.characters || []).forEach((c) => {
      if (c?.refSpecs?.length) {
        c.refSpecs = [];
        cleared++;
      }
      if (Array.isArray(c.looks)) {
        c.looks.forEach((lk) => {
          if (lk?.refSpecs?.length) {
            lk.refSpecs = [];
            cleared++;
          }
        });
      }
      syncCharacterActiveLookFields(c);
    });
    (bibleObj.props || []).forEach((p) => {
      if (p?.refSpecs?.length) {
        p.refSpecs = [];
        cleared++;
      }
    });
    (bibleObj.scenes || []).forEach((sc) => {
      if (sc?.refSpecs?.length) {
        sc.refSpecs = [];
        cleared++;
      }
      if (Array.isArray(sc.variants)) {
        sc.variants.forEach((v) => {
          if (v?.refSpecs?.length) {
            v.refSpecs = [];
            cleared++;
          }
        });
      }
    });
    return cleared;
  }

  function pruneAssetFromBibleObj(bibleObj, kind, itemId, itemName) {
    if (!bibleObj) return false;
    const wantId = String(itemId || "").trim().toLowerCase();
    const wantName = String(itemName || "").trim().toLowerCase();
    if (!wantId && !wantName) return false;
    const isHit = (x) => {
      if (!x) return false;
      if (wantId && String(x.id || "").trim().toLowerCase() === wantId) return true;
      if (wantName && String(x.name || "").trim().toLowerCase() === wantName) return true;
      return false;
    };
    const key = kind === "character" ? "characters" : (kind === "prop" ? "props" : "scenes");
    const prev = Array.isArray(bibleObj[key]) ? bibleObj[key] : [];
    const next = prev.filter((x) => !isHit(x));
    const removed = next.length !== prev.length;
    bibleObj[key] = next;
    if (removed && kind === "character" && bibleObj.narratorMode === "character") {
      const nar = String(bibleObj.narratorCharacterId || "").trim().toLowerCase();
      if (nar && (nar === wantId || nar === wantName)) {
        bibleObj.narratorCharacterId = "";
        bibleObj.narratorMode = "custom";
      }
    }
    return removed;
  }

  function pruneAssetFromProjectCache(proj, kind, itemId, itemName, { scope = "project", segmentIndex = -1 } = {}) {
    if (!proj) return;
    const wantId = String(itemId || "").trim().toLowerCase();
    const wantName = String(itemName || "").trim().toLowerCase();
    const dropSet = new Set([wantId, wantName].filter(Boolean));
    if (scope === "project" && proj.vault) {
      pruneAssetFromBibleObj(proj.vault, kind, itemId, itemName);
    }
    (proj.chapters || []).forEach((ch) => {
      if (scope === "chapter" && segmentIndex >= 0 && Number(ch.segmentIndex) !== segmentIndex) return;
      if (ch.chapterBible) pruneAssetFromBibleObj(ch.chapterBible, kind, itemId, itemName);
      if (kind === "character") {
        if (Array.isArray(ch.activeCharacterIds)) {
          ch.activeCharacterIds = ch.activeCharacterIds.filter((x) => !dropSet.has(String(x || "").trim().toLowerCase()));
        }
        if (ch.lookAssignments && typeof ch.lookAssignments === "object") {
          Object.keys(ch.lookAssignments).forEach((k) => {
            if (dropSet.has(String(k || "").trim().toLowerCase())) delete ch.lookAssignments[k];
          });
        }
        if (Array.isArray(ch.lookDirectives)) {
          ch.lookDirectives = ch.lookDirectives.filter((d) => !dropSet.has(String(d?.characterId || "").trim().toLowerCase()) && !dropSet.has(String(d?.characterName || "").trim().toLowerCase()));
        }
      } else if (kind === "prop" && Array.isArray(ch.activePropIds)) {
        ch.activePropIds = ch.activePropIds.filter((x) => !dropSet.has(String(x || "").trim().toLowerCase()));
      } else if (kind === "scene" && Array.isArray(ch.activeSceneIds)) {
        ch.activeSceneIds = ch.activeSceneIds.filter((x) => !dropSet.has(String(x || "").trim().toLowerCase()));
      }
    });
  }

  // Serialize delete/clear calls against NovelProject so rapid × clicks never race or lose updates (#412).
  let projectDeleteQueue = Promise.resolve();
  function enqueueProjectDelete(taskFn) {
    const next = projectDeleteQueue.then(taskFn, taskFn);
    projectDeleteQueue = next.catch(() => {});
    return next;
  }

  function resolveCurrentCanvasSegIndex() {
    const { bkNode, sNode } = getGraphNovelNodes();
    if (Number.isFinite(Number(bkNode?.sliceSegmentStart)) && Number(bkNode.sliceSegmentStart) >= 0) {
      return Number(bkNode.sliceSegmentStart);
    }
    if (Number.isFinite(Number(sNode?.sliceSegmentStart)) && Number(sNode.sliceSegmentStart) >= 0) {
      return Number(sNode.sliceSegmentStart);
    }
    return -1;
  }

  async function clearChapterBibleAssets(bibleNode, { confirmUser = true } = {}) {
    if (!bibleNode) return;
    const totalNow = (bibleNode.characters?.length || 0) + (bibleNode.props?.length || 0) + (bibleNode.scenes?.length || 0);
    if (confirmUser && totalNow > 0) {
      const ok = await confirmModal({
        title: "清空本章设定",
        message: "确定清空当前章节全部角色、道具和场景设定？",
        detail: "清空后可在工作台重新 AI 规划。",
        tone: "danger",
        confirmText: "确认清空",
      });
      if (!ok) return;
    }
    bibleNode.characters = [];
    bibleNode.props = [];
    bibleNode.scenes = [];
    bibleNode.lookDirectives = [];
    bibleNode.userClearedBible = true;
    const pid = String(bibleNode.projectId || getActiveProjectId() || "").trim();
    const curSeg = resolveCurrentCanvasSegIndex();
    if (pid) {
      const cached = projectsById.get(pid);
      if (cached && Array.isArray(cached.chapters)) {
        cached.chapters.forEach((ch) => {
          const sameSeg = curSeg >= 0
            ? (Number(ch.segmentIndex) === curSeg || (ch.segmentIndex == null && Number(ch.seq) === curSeg + 1))
            : true;
          if (!sameSeg) return;
          ch.activeCharacterIds = [];
          ch.activePropIds = [];
          ch.activeSceneIds = [];
          ch.lookAssignments = {};
          ch.lookDirectives = [];
          if (ch.chapterBible) {
            ch.chapterBible.characters = [];
            ch.chapterBible.props = [];
            ch.chapterBible.scenes = [];
          }
        });
      }
    }
    recordEdit(true);
    if (activeBibleStudio) activeBibleStudio.paintAll();
    else renderWorkspace();

    if (pid) {
      await enqueueProjectDelete(async () => {
        const res = await api("POST", `/api/canvas/novel/projects/${encodeURIComponent(pid)}/delete-asset`, {
          clearAll: true,
          scope: curSeg >= 0 ? "chapter" : "project",
          segmentIndex: curSeg >= 0 ? curSeg : undefined,
        });
        if (res?.project?.id) {
          projectsById.set(res.project.id, res.project);
          activeBibleStudio?.syncProject?.(res.project);
        }
      }).catch((e) => {
        toast(e?.message || "清空章节设定失败");
      });
    }
    if (typeof autoSaveExecutedCanvas === "function") {
      void autoSaveExecutedCanvas({ reason: "bible_clear_chapter", triggerAIName: false });
    }
    pulseAnchor(null, "muted");
  }

  // Permanent delete: removes asset from current node, local snapshots, NovelProject Vault &
  // all chapters so deleted characters/props/scenes never resurrect (#402, #412).
  async function deleteBibleAsset(bibleNode, kind, item, { removeFromProject = true, onDone = null } = {}) {
    if (!bibleNode || !item) return;
    const itemId = String(item.id || "").trim();
    const itemName = String(item.name || "").trim();
    pruneAssetFromBibleObj(bibleNode, kind, itemId, itemName);
    assetJobs.delete(assetJobKey(bibleNode.id, kind, itemId));
    const remainingTotal = (bibleNode.characters?.length || 0) + (bibleNode.props?.length || 0) + (bibleNode.scenes?.length || 0);
    bibleNode.userClearedBible = remainingTotal === 0;

    for (const snap of localChapterSnapshots.values()) {
      if (snap?.chapterBible) pruneAssetFromBibleObj(snap.chapterBible, kind, itemId, itemName);
    }

    const pid = String(bibleNode.projectId || getActiveProjectId() || "").trim();
    const curSeg = resolveCurrentCanvasSegIndex();
    const clearedEntireNode = !activeBibleStudio && remainingTotal === 0;
    if (removeFromProject && pid) {
      const cached = projectsById.get(pid);
      if (cached) {
        pruneAssetFromProjectCache(cached, kind, itemId, itemName, { scope: "project" });
        if (clearedEntireNode && Array.isArray(cached.chapters)) {
          cached.chapters.forEach((ch) => {
            const sameSeg = curSeg >= 0
              ? (Number(ch.segmentIndex) === curSeg || (ch.segmentIndex == null && Number(ch.seq) === curSeg + 1))
              : true;
            if (!sameSeg) return;
            ch.activeCharacterIds = [];
            ch.activePropIds = [];
            ch.activeSceneIds = [];
            ch.lookAssignments = {};
            ch.lookDirectives = [];
          });
        }
      }
    }

    recordEdit(false);
    if (typeof onDone === "function") onDone();
    else if (activeBibleStudio) activeBibleStudio.paintAll();
    else renderWorkspace();

    if (removeFromProject && pid && (itemId || itemName)) {
      await enqueueProjectDelete(async () => {
        try {
          const res = await api("POST", `/api/canvas/novel/projects/${encodeURIComponent(pid)}/delete-asset`, {
            kind,
            id: itemId,
            name: itemName,
            scope: "project",
          });
          if (res?.project?.id) {
            projectsById.set(res.project.id, res.project);
            activeBibleStudio?.syncProject?.(res.project);
          }
          // When user deletes the very last asset in the Canvas Node UI, also clear any orphaned
          // chapter-scoped props/scenes in the current chapter record so Workbench stays 100% empty (#412).
          if (clearedEntireNode) {
            const clrRes = await api("POST", `/api/canvas/novel/projects/${encodeURIComponent(pid)}/delete-asset`, {
              clearAll: true,
              scope: curSeg >= 0 ? "chapter" : "project",
              segmentIndex: curSeg >= 0 ? curSeg : undefined,
            });
            if (clrRes?.project?.id) {
              projectsById.set(clrRes.project.id, clrRes.project);
              activeBibleStudio?.syncProject?.(clrRes.project);
            }
          }
        } catch (e) {
          toast(e?.message || `从本书设定库删除「${itemName || "设定项"}」失败`);
        }
      });
    }
    if (bibleNode.presetId && bibleNode.presetId !== CUSTOM_BIBLE_ID && !String(bibleNode.presetId).startsWith("preset_")) {
      void syncBibleToLibrary(bibleNode, { silent: true });
    }
    if (typeof autoSaveExecutedCanvas === "function") {
      void autoSaveExecutedCanvas({ reason: "bible_delete", triggerAIName: false });
    }
    pulseAnchor(null, "muted");
  }

  async function unbindBibleAssetRef(bibleNode, kind, item, { lookId = "", onDone = null } = {}) {
    if (!bibleNode || !item) return;
    const itemId = String(item.id || "").trim();
    const itemName = String(item.name || "").trim();
    if (kind === "character") {
      syncCharacterActiveLookFields(item);
      const lk = (item.looks || []).find((l) => l.id === (lookId || item.activeLookId)) || item.looks?.[0];
      if (lk) lk.refSpecs = [];
      syncCharacterActiveLookFields(item);
    } else {
      item.refSpecs = [];
    }
    assetJobs.delete(assetJobKey(bibleNode.id, kind, itemId));
    recordEdit(false);
    if (typeof onDone === "function") onDone();
    else if (activeBibleStudio) activeBibleStudio.refreshLiveSlots();
    else renderWorkspace();

    const pid = getActiveProjectId();
    if (pid && (itemId || itemName)) {
      try {
        const res = await api("POST", `/api/canvas/novel/projects/${encodeURIComponent(pid)}/delete-asset`, {
          kind,
          id: itemId,
          name: itemName,
          unbindRefOnly: true,
          lookId: lookId || item.activeLookId || "",
        });
        if (res?.project?.id) {
          projectsById.set(res.project.id, res.project);
          activeBibleStudio?.syncProject?.(res.project);
        }
      } catch {}
    }
    if (typeof autoSaveExecutedCanvas === "function") {
      void autoSaveExecutedCanvas({ reason: "bible_unbind_ref", triggerAIName: false });
    }
  }

  function applyLocalStyleToProjectCaches(pid, newStyle, { clearRefs = false } = {}) {
    if (!pid || !newStyle) return;
    const cached = projectsById.get(pid);
    if (cached) {
      cached.style = newStyle;
      if (cached.vault) cached.vault.style = newStyle;
      (cached.chapters || []).forEach((ch) => {
        if (ch.chapterBible) ch.chapterBible.style = newStyle;
      });
      if (clearRefs) {
        if (cached.vault) clearAllRefsOnBibleObj(cached.vault);
        (cached.chapters || []).forEach((ch) => {
          if (ch.chapterBible) clearAllRefsOnBibleObj(ch.chapterBible);
        });
      }
    }
    const summary = projectsList.find((p) => p.id === pid);
    if (summary) summary.style = newStyle;
  }

  async function commitNovelStyleSwitch(bibleNode, newStyle, { dirNode = null, clearRefs = false, clearBatch = false, autoRedrawChapter = false, onAfter = null } = {}) {
    const cleanStyle = String(newStyle || "").trim();
    if (!cleanStyle) return;
    const { dNode: graphD } = getGraphNovelNodes();
    const effDir = dirNode || graphD;
    if (!clearBatch && effDir?.batchId && cleanStyle !== bibleNode?.style) {
      try {
        await xhsBatch.switchNovelStyle(effDir.batchId, cleanStyle);
      } catch (e) {
        toast(e?.message || "分镜画风未能同步，已保留原设置");
        return;
      }
    }
    applyCanonicalNovelStyle(bibleNode, cleanStyle, { userPicked: true, dirNode: effDir });

    let clearedLocal = 0;
    if (clearRefs && bibleNode) {
      clearedLocal = clearAllRefsOnBibleObj(bibleNode);
      for (const [k] of assetJobs.entries()) {
        if (k.startsWith(`${bibleNode.id}:`)) assetJobs.delete(k);
      }
      for (const snap of localChapterSnapshots.values()) {
        if (snap?.chapterBible) {
          snap.chapterBible.style = cleanStyle;
          clearAllRefsOnBibleObj(snap.chapterBible);
        }
        if (clearBatch) snap.batchId = "";
      }
    }
    if (clearBatch && effDir) {
      effDir.batchId = "";
      state.activeBatchId = "";
    }

    const pid = getActiveProjectId();
    applyLocalStyleToProjectCaches(pid, cleanStyle, { clearRefs });
    recordEdit(true);

    if (pid) {
      try {
        const res = await api("POST", `/api/canvas/novel/projects/${encodeURIComponent(pid)}/switch-style`, {
          style: cleanStyle,
          clearRefs: Boolean(clearRefs),
          scope: "all",
        });
        if (res?.project?.id) {
          projectsById.set(res.project.id, res.project);
          activeBibleStudio?.syncProject?.(res.project);
        }
      } catch (e) {
        toast(e?.message || "同步新画风到连载项目失败");
      }
    }
    if (bibleNode?.presetId && bibleNode.presetId !== CUSTOM_BIBLE_ID && !String(bibleNode.presetId).startsWith("preset_")) {
      void syncBibleToLibrary(bibleNode, { silent: true });
    }
    if (typeof autoSaveExecutedCanvas === "function") {
      void autoSaveExecutedCanvas({ reason: "style_switch", triggerAIName: false });
    }
    if (typeof onAfter === "function") onAfter();
    if (activeBibleStudio) activeBibleStudio.paintAll();

    const styleObj = (catalog?.styles || []).find((s) => String(resourceId(s) || "").toUpperCase() === cleanStyle.toUpperCase());
    const styleLabel = styleObj ? `${cleanStyle} · ${resourceName(styleObj)}` : cleanStyle;

    if (clearRefs) {
      inkFeedback(`已切换画风 · ${styleLabel}`, { tone: "seal" });
      if (autoRedrawChapter && bibleNode) {
        const toDraw = collectAllBibleEntries(bibleNode).filter(({ kind, item }) => item.name || getAssetDescText(kind, item));
        if (toDraw.length > 0) {
          void triggerBatchAssetSheets(bibleNode, toDraw);
        }
      }
    } else {
      inkFeedback(`已切换画风 · ${styleLabel}`, { tone: "seal" });
    }
    return clearedLocal;
  }

  // Unified art-style change handler (#402): syncs new style to NovelProject and prompts
  // whether to clear old-style locked turnaround refs + batch so the user can smoothly redo.
  function handleUserStyleChange(bibleNode, picked, { dirNode = null, onAfter = null } = {}) {
    const newStyle = String(picked || "").trim();
    if (!newStyle) return;
    const { dNode: graphD } = getGraphNovelNodes();
    const effDir = dirNode || graphD;
    const prevStyle = resolveCanonicalNovelStyle(bibleNode, effDir);
    const pid = getActiveProjectId();
    const cachedProj = pid ? projectsById.get(pid) : null;
    const lockedCount = Math.max(
      countLockedRefsOnBibleObj(bibleNode),
      countLockedRefsOnBibleObj(cachedProj?.vault)
    );
    const hasOldBatch = Boolean(effDir?.batchId);

    if (newStyle.toUpperCase() === String(prevStyle || "").toUpperCase() || (lockedCount === 0 && !hasOldBatch)) {
      void commitNovelStyleSwitch(bibleNode, newStyle, { dirNode: effDir, clearRefs: false, clearBatch: false, onAfter });
      return;
    }

    const styleObj = (catalog?.styles || []).find((s) => String(resourceId(s) || "").toUpperCase() === newStyle.toUpperCase());
    const newStyleLabel = styleObj ? `${newStyle} · ${resourceName(styleObj)}` : newStyle;
    const prevObj = (catalog?.styles || []).find((s) => String(resourceId(s) || "").toUpperCase() === String(prevStyle || "").toUpperCase());
    const prevStyleLabel = prevObj ? `${prevStyle} · ${resourceName(prevObj)}` : (prevStyle || "原画风");

    const curEntriesCount = bibleNode ? collectAllBibleEntries(bibleNode).filter(({ kind, item }) => item.name || getAssetDescText(kind, item)).length : 0;
    const autoRedrawChk = el("input", { type: "checkbox", checked: curEntriesCount > 0 });
    const body = el("div", { class: "col", style: { gap: "10px", maxWidth: "460px" } },
      el("p", { style: { margin: "0", fontSize: "13px", lineHeight: "1.6" } },
        `已选择新画风「${newStyleLabel}」（原画风：${prevStyleLabel}）。`
      ),
      el("div", {
        class: "col",
        style: { gap: "4px", padding: "9px 11px", borderRadius: "8px", background: "var(--paper)", border: "1px solid var(--line)", fontSize: "12px", lineHeight: "1.55" },
      },
        lockedCount > 0 ? el("span", null, `• 检测到已有 ${lockedCount} 组旧画风定妆参考图：如果不清空，后续生图仍会强锚定旧画风人物/场景画风。`) : null,
        hasOldBatch ? el("span", null, "• 检测到当前章节已关联旧画风成片批次：重置后可直接按新画风重新规划分镜并出图。") : null
      ),
      curEntriesCount > 0 ? el("label", { class: "pc-comic-param-chk", style: { fontSize: "12.5px" } },
        autoRedrawChk,
        el("span", null, `清空旧图后立即按新画风批量重绘本章全部 ${curEntriesCount} 项定妆图`)
      ) : null
    );

    let dlg = null;
    const closeSelf = () => { dlg?._closeSelf?.(); };
    const cancelBtn = el("button", { type: "button", class: "btn btn-sm", onClick: closeSelf }, "取消");
    const keepBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: () => {
        closeSelf();
        void commitNovelStyleSwitch(bibleNode, newStyle, { dirNode: effDir, clearRefs: false, clearBatch: false, onAfter });
      },
    }, "仅切换画风（保留旧图）");
    const redoBtn = el("button", {
      type: "button",
      class: "btn btn-sm btn-primary",
      onClick: () => {
        closeSelf();
        void commitNovelStyleSwitch(bibleNode, newStyle, {
          dirNode: effDir,
          clearRefs: true,
          clearBatch: true,
          autoRedrawChapter: Boolean(autoRedrawChk.checked),
          onAfter,
        });
      },
    }, "🎨 清空旧定妆图并按新画风重做");
    dlg = showStackedModal("更换统一画风并重做", body, [cancelBtn, keepBtn, redoBtn]);
  }

  async function redrawAllCurrentChapterAssets(bibleNode, { onAfter = null } = {}) {
    if (!bibleNode) return;
    const entries = collectAllBibleEntries(bibleNode).filter(({ kind, item }) => item.name || getAssetDescText(kind, item));
    if (!entries.length) {
      toast("当前章节暂无可重绘的角色、道具或场景");
      return;
    }
    const { dNode } = getGraphNovelNodes();
    const curStyle = resolveCanonicalNovelStyle(bibleNode, dNode);
    const okRedraw = await confirmModal({
      title: "清空并重绘全部定妆图",
      message: `确定清空本章 ${entries.length} 项现有定妆图，并按当前统一画风（${curStyle || "当前画风"}）全部重新绘制吗？`,
      tone: "warn",
      confirmText: "确认重绘",
    });
    if (!okRedraw) {
      return;
    }
    clearAllRefsOnBibleObj(bibleNode);
    const pid = getActiveProjectId();
    const { bkNode, sNode } = getGraphNovelNodes();
    const segIdx = Number.isFinite(Number(bkNode?.sliceSegmentStart)) && Number(bkNode?.sliceSegmentStart) >= 0
      ? Number(bkNode.sliceSegmentStart)
      : (Number.isFinite(Number(sNode?.sliceSegmentStart)) && Number(sNode?.sliceSegmentStart) >= 0 ? Number(sNode.sliceSegmentStart) : -1);
    if (pid && curStyle) {
      try {
        const res = await api("POST", `/api/canvas/novel/projects/${encodeURIComponent(pid)}/switch-style`, {
          style: curStyle,
          clearRefs: true,
          scope: segIdx >= 0 ? "chapter" : "all",
          ...(segIdx >= 0 ? { segmentIndex: segIdx } : {}),
        });
        if (res?.project?.id) {
          projectsById.set(res.project.id, res.project);
          activeBibleStudio?.syncProject?.(res.project);
        }
      } catch {}
    }
    recordEdit(true);
    if (typeof onAfter === "function") onAfter();
    void triggerBatchAssetSheets(bibleNode, entries);
  }

  async function archiveAssetOutOfChapter(bibleNode, kind, itemId) {
    if (!bibleNode) return;
    // Ensure asset & any refSpecs are safely stored in NovelProject Vault before removing from this chapter's on-stage list!
    await syncCurrentChapterToProject({ silent: true, forceCreate: true });
    const list = kind === "character" ? bibleNode.characters : (kind === "prop" ? bibleNode.props : bibleNode.scenes);
    const pos = (list || []).findIndex((x) => x.id === itemId);
    if (pos < 0) return;
    const [removed] = list.splice(pos, 1);
    bibleNode.userClearedBible = ((bibleNode.characters?.length || 0) + (bibleNode.props?.length || 0) + (bibleNode.scenes?.length || 0)) === 0;
    const pid = getActiveProjectId();
    const { bkNode, sNode } = getGraphNovelNodes();
    const segIdx = Number.isFinite(Number(bkNode?.sliceSegmentStart)) && Number(bkNode?.sliceSegmentStart) >= 0
      ? Number(bkNode.sliceSegmentStart)
      : (Number.isFinite(Number(sNode?.sliceSegmentStart)) && Number(sNode?.sliceSegmentStart) >= 0 ? Number(sNode.sliceSegmentStart) : -1);
    if (pid && segIdx >= 0) {
      pruneAssetFromProjectCache(projectsById.get(pid), kind, itemId, removed?.name || "", { scope: "chapter", segmentIndex: segIdx });
      try {
        const res = await api("POST", `/api/canvas/novel/projects/${encodeURIComponent(pid)}/delete-asset`, {
          kind,
          id: itemId,
          name: removed?.name || "",
          scope: "chapter",
          segmentIndex: segIdx,
        });
        if (res?.project?.id) {
          projectsById.set(res.project.id, res.project);
          activeBibleStudio?.syncProject?.(res.project);
        }
      } catch {}
    }
    recordEdit(false);
    if (activeBibleStudio) activeBibleStudio.paintAll();
    else renderWorkspace();
    inkFeedback("已移入全书总库", { tone: "muted", icon: "none" });
  }

  function recallVaultAssetToChapter(bibleNode, kind, vaultItem) {
    if (!bibleNode || !vaultItem) return false;
    bibleNode.userClearedBible = false;
    if (kind === "character") {
      bibleNode.characters = bibleNode.characters || [];
      const existing = bibleNode.characters.find((c) => c.id === vaultItem.id || (c.name && c.name === vaultItem.name));
      if (existing) {
        if (!existing.pinnedInChapter) {
          existing.pinnedInChapter = true;
          recordEdit(false);
          if (activeBibleStudio) activeBibleStudio.paintAll();
          else renderWorkspace();
          pulseAnchor();
          return true;
        }
        toast(`「${vaultItem.name}」已在本章登场列表中`);
        return false;
      }
      const nextItem = normalizeNovelCharacterItem(JSON.parse(JSON.stringify(vaultItem)), bibleNode.characters.length);
      nextItem.pinnedInChapter = true;
      bibleNode.characters.push(nextItem);
    } else if (kind === "prop") {
      bibleNode.props = bibleNode.props || [];
      const existing = bibleNode.props.find((p) => p.id === vaultItem.id || (p.name && p.name === vaultItem.name));
      if (existing) {
        if (!existing.pinnedInChapter) {
          existing.pinnedInChapter = true;
          recordEdit(false);
          if (activeBibleStudio) activeBibleStudio.paintAll();
          else renderWorkspace();
          pulseAnchor();
          return true;
        }
        toast(`「${vaultItem.name}」已在本章登场列表中`);
        return false;
      }
      const nextItem = normalizeNovelPropItem(JSON.parse(JSON.stringify(vaultItem)), bibleNode.props.length);
      nextItem.pinnedInChapter = true;
      bibleNode.props.push(nextItem);
    } else {
      bibleNode.scenes = bibleNode.scenes || [];
      const existing = bibleNode.scenes.find((s) => s.id === vaultItem.id || (s.name && s.name === vaultItem.name));
      if (existing) {
        if (!existing.pinnedInChapter) {
          existing.pinnedInChapter = true;
          recordEdit(false);
          if (activeBibleStudio) activeBibleStudio.paintAll();
          else renderWorkspace();
          pulseAnchor();
          return true;
        }
        toast(`「${vaultItem.name}」已在本章登场列表中`);
        return false;
      }
      const nextItem = normalizeNovelSceneItem(JSON.parse(JSON.stringify(vaultItem)), bibleNode.scenes.length);
      nextItem.pinnedInChapter = true;
      bibleNode.scenes.push(nextItem);
    }
    recordEdit(false);
    if (activeBibleStudio) activeBibleStudio.paintAll();
    else renderWorkspace();
    inkFeedback("已召回至本章", { tone: "seal" });
    return true;
  }

  async function openNovelProjectModal() {
    const { sNode, bNode, dNode } = getGraphNovelNodes();
    await ensureProjectsLoaded({ force: true });
    let pid = getActiveProjectId();
    let proj = pid ? await loadProjectDetail(pid, { force: true }) : null;

    if (!proj) {
      // Offer 1-click creation OR binding to an existing NovelProject
      const bookGuess = String(sNode?.novelTitle || bNode?.novelTitle || state.name || "未命名连载小说")
        .replace(/·第\d+章$/, "")
        .trim() || "未命名连载小说";
      const titleIn = el("input", { class: "input", value: bookGuess, placeholder: "输入小说书名，如：凡人修仙传" });
      const eraIn = el("input", {
        class: "input",
        value: bNode?.eraSpec || "",
        placeholder: "具象年代与服制建筑基准（如：架空五代北宋乡野粗麻短褐与夯土农舍，勿填泛泛古装）",
      });
      const existingBox = projectsList.length
        ? el("div", { class: "col", style: { gap: "6px", marginTop: "6px" } },
            el("span", { class: "muted", style: { fontSize: "12px", fontWeight: "600" } }, "或将当前画布并入已有连载小说项目："),
            ...projectsList.map((p) => el("div", { class: "pc-novel-vault-row" },
              el("div", { class: "col", style: { gap: "2px", minWidth: "0" } },
                el("strong", { style: { fontSize: "13px" } }, `📚 《${p.title}》`),
                el("span", { class: "muted mono", style: { fontSize: "11px" } },
                  `共 ${p.chapterCount || 0} 章 · 总库 ${p.characterCount || 0} 人物 / ${p.propCount || 0} 道具 / ${p.sceneCount || 0} 场景`
                )
              ),
              el("button", {
                type: "button",
                class: "btn btn-sm",
                onClick: async () => {
                  const full = await loadProjectDetail(p.id, { force: true });
                  if (!full) return;
                  if (sNode) {
                    sNode.projectId = full.id;
                    sNode.chapterSeq = Math.max(1, (full.chapters?.length || 0) + 1);
                    sNode.chapterId = `ch_${sNode.chapterSeq}`;
                    if (!sNode.novelTitle) sNode.novelTitle = full.title;
                    if (!sNode.bookId && full.bookId) sNode.bookId = full.bookId;
                  }
                  if (bNode) {
                    bNode.projectId = full.id;
                    if (!bNode.novelTitle) bNode.novelTitle = full.title;
                    if (!bNode.eraSpec && full.eraSpec) bNode.eraSpec = full.eraSpec;
                    if (full.style && !bNode.styleUserPicked) applyCanonicalNovelStyle(bNode, full.style, { userPicked: true, dirNode: dNode });
                  }
                  await syncCurrentChapterToProject({ silent: true });
                  closeModal();
                  renderWorkspace();
                  openNovelProjectModal();
                },
              }, "并入此书 →")
            ))
          )
        : null;

      showModal("📚 开启连载小说项目（章节串联 + 全书资产总库）", el("div", { class: "col", style: { gap: "10px", minWidth: "min(540px, 90vw)" } },
        el("div", { class: "muted", style: { fontSize: "12.5px", lineHeight: "1.6" } },
          "将当前画布升级为「连载小说项目」后：不同章节画布一键切换串联；过场场景自动沉淀进「全书资产总库」不再越积越多；同一角色支持跨时期/多场景多套造型（锁脸换装）。"
        ),
        el("label", { class: "pc-xhs-field" }, el("span", null, "小说书名"), titleIn),
        el("label", { class: "pc-xhs-field" }, el("span", null, "全书具象年代与器物服制基准（防朝代混搭）"), eraIn),
        existingBox
      ), [
        el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
        el("button", {
          type: "button",
          class: "btn btn-primary",
          onClick: async () => {
            const nextTitle = titleIn.value.trim() || bookGuess;
            if (sNode) sNode.novelTitle = nextTitle;
            if (bNode) {
              bNode.novelTitle = nextTitle;
              bNode.eraSpec = eraIn.value.trim();
            }
            closeModal();
            const created = await syncCurrentChapterToProject({ silent: false, forceCreate: true });
            if (created) openNovelProjectModal();
          },
        }, "✨ 创建连载项目并登记第 1 章"),
      ]);
      return;
    }

    // Active NovelProject Overview & Chapter Switcher Modal
    const titleIn = el("input", { class: "input", value: proj.title || "", style: { fontWeight: "700", flex: "1" } });
    const eraIn = el("input", {
      class: "input",
      value: proj.eraSpec || bNode?.eraSpec || "",
      placeholder: "具象年代与服制建筑基准（如：架空五代北宋乡野粗麻短褐、青砖飞檐酒楼）",
    });
    const vaultChars = proj.vault?.characters?.length || 0;
    const vaultProps = proj.vault?.props?.length || 0;
    const vaultScenes = proj.vault?.scenes?.length || 0;
    const onStageCnt = (bNode?.characters?.length || 0) + (bNode?.props?.length || 0) + (bNode?.scenes?.length || 0);

    const statusTextMap = {
      done: ["✓ 已出成片", "badge-ok"],
      planned: ["🎬 已排分镜", "badge-accent"],
      analyzed: ["📋 已拆大纲", "badge-warn"],
      draft: ["草稿", ""],
    };

    const chaptersBox = el("div", { class: "col", style: { gap: "6px", maxHeight: "42vh", overflowY: "auto" } });
    (proj.chapters || []).forEach((ch) => {
      const isCurrent = Boolean((state.docId && ch.canvasId === state.docId) || (!ch.canvasId && Number(sNode?.chapterSeq || 1) === ch.seq));
      const [stLbl, stCls] = statusTextMap[ch.status] || statusTextMap.draft;
      chaptersBox.appendChild(el("div", {
        class: "pc-novel-vault-row" + (isCurrent ? " is-active" : ""),
      },
        el("div", { class: "col", style: { gap: "3px", minWidth: "0", flex: "1" } },
          el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
            el("span", { class: "badge badge-accent mono" }, `第 ${ch.seq} 章`),
            el("strong", { style: { fontSize: "13px" } }, ch.title || `第 ${ch.seq} 章`),
            ch.sliceLabel ? el("span", { class: "muted mono", style: { fontSize: "11px" } }, ch.sliceLabel) : null,
            el("span", { class: `badge ${stCls}`.trim(), style: { fontSize: "10.5px" } }, stLbl),
            ch.episodeCount ? el("span", { class: "muted mono", style: { fontSize: "11px" } }, `${ch.episodeCount} 集`) : null
          ),
          ch.handoffSummary
            ? el("span", { class: "muted", style: { fontSize: "11.5px", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }, title: ch.handoffSummary }, `承接摘要：${ch.handoffSummary}`)
            : null
        ),
            el("button", {
              type: "button",
              class: "pc-series-mini-act",
              title: "修改此章名称（同步更新全书目录、分集与画布标题）",
              onClick: () => {
                openSeriesRenameModal({
                  bookId: proj.bookId || sNode?.bookId || "",
                  projectId: proj.id,
                  chapterId: ch.id,
                  segmentIndex: Number.isFinite(Number(ch.segmentIndex)) ? Number(ch.segmentIndex) : -1,
                  oldChapterLabel: ch.title || ch.sliceLabel || `第 ${ch.seq} 章`,
                  chapterTitle: ch.title || `第 ${ch.seq} 章`,
                  canvasId: ch.canvasId || "",
                  onSaved: async () => {
                    closeModal();
                    await openNovelProjectModal();
                  },
                });
              },
            }, "✏️"),
            el("button", {
              type: "button",
              class: "pc-series-mini-act is-danger",
              title: "删除此章节记录及其重复批次/成片（可选同时删除关联重复画布）",
              onClick: () => {
                openSeriesDeleteConfirmModal({
                  scope: "chapter",
                  displayTitle: ch.title || `第 ${ch.seq} 章`,
                  bookId: proj.bookId || sNode?.bookId || "",
                  projectId: proj.id,
                  chapterId: ch.id,
                  segmentIndex: Number.isFinite(Number(ch.segmentIndex)) ? Number(ch.segmentIndex) : -1,
                  batchId: ch.batchId || "",
                  canvasId: ch.canvasId || "",
                  canvasName: ch.title || "",
                  onDeleted: async () => {
                    closeModal();
                    await openNovelProjectModal();
                  },
                });
              },
            }, "🗑"),
            isCurrent
              ? el("span", { class: "badge badge-accent", style: { flexShrink: "0" } }, "● 当前章节")
              : (ch.canvasId && typeof openCanvasById === "function"
                  ? el("button", {
                      type: "button",
                      class: "btn btn-sm",
                      onClick: async () => {
                        closeModal();
                        await openCanvasById(ch.canvasId);
                      },
                    }, "切换至此章 →")
                  : el("span", { class: "muted", style: { fontSize: "11px" } }, "未绑定画布"))
      ));
    });

    const body = el("div", { class: "col", style: { gap: "12px", minWidth: "min(640px, 92vw)" } },
      el("div", { class: "card col", style: { gap: "8px", padding: "10px 12px", background: "var(--paper)" } },
        el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
          el("span", { class: "muted", style: { fontSize: "12px" } }, "连载书名："),
          titleIn,
          proj.style ? el("span", { class: "badge badge-accent mono" }, `统一画风 ${proj.style}`) : null
        ),
        el("div", { class: "row", style: { gap: "8px", alignItems: "center" } },
          el("span", { class: "muted", style: { fontSize: "12px", whiteSpace: "nowrap" } }, "年代与服制："),
          eraIn
        ),
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", flexWrap: "wrap", gap: "8px" } },
          el("span", { class: "muted mono", style: { fontSize: "11.5px" } },
            `🗄️ 全书总库沉淀：👤 ${vaultChars} 人物 · 🗡️ ${vaultProps} 道具 · 🏯 ${vaultScenes} 场景 ｜ 🎬 当前章登场：${onStageCnt} 项`
          ),
          bNode ? el("button", {
            type: "button",
            class: "pc-link-btn",
            onClick: () => {
              closeModal();
              bNode.vaultMode = "vault";
              openBibleReviewStudio(bNode);
            },
          }, "🗄️ 打开全书资产总库 →") : null
        )
      ),
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
        el("strong", { style: { fontSize: "13px" } }, `📑 章节连载台账（共 ${proj.chapters?.length || 0} 章）`),
        sNode ? el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          onClick: () => {
            closeModal();
            openContinueNextChapterModal(sNode);
          },
        }, "＋ 新建下一章") : null
      ),
      chaptersBox
    );

    showModal(`📚 小说连载台 · 《${proj.title}》`, body, [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "关闭"),
      el("button", {
        type: "button",
        class: "btn btn-primary",
        onClick: async () => {
          proj.title = titleIn.value.trim() || proj.title;
          proj.eraSpec = eraIn.value.trim();
          if (sNode) sNode.novelTitle = proj.title;
          if (bNode) {
            bNode.novelTitle = proj.title;
            bNode.eraSpec = proj.eraSpec;
          }
          await api("POST", "/api/canvas/novel/projects", proj);
          const synced = await syncCurrentChapterToProject({ silent: true });
          if (synced) projectsById.set(synced.id, synced);
          closeModal();
          renderWorkspace();
          inkFeedback("已保存项目设置", { tone: "seal" });
        },
      }, "💾 保存并同步本章"),
    ]);
  }

  function syncHeaderProjectSlot(slotEl) {
    if (!slotEl) return;
    const { bkNode, sNode, bNode, dNode } = getGraphNovelNodes();
    const studioRef = (sNode?.novelStudioRef?.projectDir ? sNode.novelStudioRef : null)
      || (initialNovelStudioRef?.projectDir ? initialNovelStudioRef : null);
    if (!bkNode && !sNode && !bNode && !dNode && !studioRef) {
      slotEl.hidden = true;
      clear(slotEl);
      return;
    }
    slotEl.hidden = false;
    clear(slotEl);
    if (studioRef?.projectDir) {
      slotEl.appendChild(el("button", {
        type: "button",
        class: "btn btn-sm",
        style: { whiteSpace: "nowrap", flexShrink: "0" },
        title: studioRef.bookTitle ? `返回有声漫工作台《${studioRef.bookTitle}》` : "返回有声漫工作台",
        onClick: () => ctx?.go?.("comic", {
          projectDir: studioRef.projectDir,
          chapterKey: studioRef.chapterKey || "",
          tab: "rewrite",
        }),
      }, "← 返回有声漫"));
    }
    if (!bkNode && !sNode && !bNode && !dNode) return;
    const pid = getActiveProjectId();
    if (!pid) {
      if (!studioRef?.projectDir) {
        slotEl.appendChild(el("button", {
          type: "button",
          class: "pc-novel-proj-pill is-unbound",
          title: "将当前画布升级为「连载小说项目」：串联多章节画布、沉淀全书资产总库、支持角色跨时期多套造型",
          onClick: () => { void openNovelProjectModal(); },
        }, "设为连载小说"));
      }
      slotEl.appendChild(el("button", {
        type: "button",
        class: "pc-ghost-btn pc-novel-theater-btn",
        title: "查看本书已做章节进度、集中检阅多段视频，或启动多章 AI 全托管出片",
        onClick: () => { void openNovelSeriesTheaterModal(); },
      }, "剧集检阅"));
      return;
    }
    const cached = projectsById.get(pid);
    if (!cached && !inflightProjectLoads.has(pid)) {
      void loadProjectDetail(pid).then((loaded) => {
        if (loaded) syncHeaderProjectSlot(slotEl);
      });
    }
    const curSegNow = Number.isFinite(Number(bkNode?.sliceSegmentStart)) && Number(bkNode?.sliceSegmentStart) >= 0
      ? Number(bkNode.sliceSegmentStart)
      : (Number.isFinite(Number(sNode?.sliceSegmentStart)) && Number(sNode?.sliceSegmentStart) >= 0 ? Number(sNode.sliceSegmentStart) : -1);
    const seq = curSegNow >= 0 ? curSegNow + 1 : Math.max(1, Number(bkNode?.chapterSeq || sNode?.chapterSeq || 1));
    const bookTitle = cached?.title || bkNode?.novelTitle || sNode?.novelTitle || bNode?.novelTitle || "连载小说";
    const chapters = Array.isArray(cached?.chapters) ? cached.chapters : [];
    const totalCh = Math.max(seq, chapters.length || 1, Number(bkNode?.bookSegmentCount || sNode?.bookSegmentCount || 1));

    slotEl.appendChild(el("button", {
      type: "button",
      class: "pc-novel-proj-pill",
      title: "打开小说连载台：一键切换第 1..N 章、续做新章、查看全书资产总库",
      onClick: () => { void openNovelProjectModal(); },
    }, `《${bookTitle}》· 第 ${seq}/${totalCh} 章 ▾`));
    slotEl.appendChild(el("button", {
      type: "button",
      class: "pc-ghost-btn pc-novel-theater-btn",
      title: "查看本书已做多少章、连续播放检阅全部 MP4 视频成片，或开启多章 AI 全自动托管",
      onClick: () => { void openNovelSeriesTheaterModal(); },
    }, "剧集检阅"));
  }

  function findConnectedNode(fromId, targetType) {
    const edges = state.graph.edges || [];
    const nodes = state.graph.nodes || [];
    for (const e of edges) {
      if (e.from === fromId) {
        const hit = nodes.find((n) => n.id === e.to && n.type === targetType);
        if (hit) return hit;
      }
      if (e.to === fromId) {
        const hit = nodes.find((n) => n.id === e.from && n.type === targetType);
        if (hit) return hit;
      }
    }
    return nodes.find((n) => n.type === targetType) || null;
  }

  // Canonical art style lives on Node 3 (novel_bible) and mirrors across Node 1 (novel_book)
  // and Node 4 (novel_director) so self-built workflows always inherit a book's established style (#325, #371).
  function resolveCanonicalNovelStyle(bibleNode = null, dirNode = null) {
    const nodes = state.graph?.nodes || [];
    const bkNode = nodes.find((n) => n.type === "novel_book") || null;
    const bNode = bibleNode || nodes.find((n) => n.type === "novel_bible") || null;
    const dNode = dirNode || (bNode ? findConnectedNode(bNode.id, "novel_director") : nodes.find((n) => n.type === "novel_director")) || null;
    const pid = String(bkNode?.projectId || bNode?.projectId || getActiveProjectId() || "").trim();
    const cachedProj = pid ? projectsById.get(pid) : null;
    const summaryProj = !cachedProj && pid ? projectsList.find((p) => p.id === pid) : null;

    const userPickedBibleStyle = bNode?.styleUserPicked ? String(bNode.style || "").trim() : "";
    if (userPickedBibleStyle) {
      if (dNode && dNode.style1 !== userPickedBibleStyle) dNode.style1 = userPickedBibleStyle;
      if (bkNode && !bkNode.style) bkNode.style = userPickedBibleStyle;
      return userPickedBibleStyle;
    }

    const inheritedBookStyle = String(
      bkNode?.style
      || cachedProj?.style
      || cachedProj?.vault?.style
      || summaryProj?.style
      || ""
    ).trim();
    if (inheritedBookStyle) {
      if (bkNode && !bkNode.style) bkNode.style = inheritedBookStyle;
      if (bNode && bNode.style !== inheritedBookStyle) {
        bNode.style = inheritedBookStyle;
        bNode.styleUserPicked = true;
      }
      if (dNode && !dNode.styleUserPicked && dNode.style1 !== inheritedBookStyle) {
        dNode.style1 = inheritedBookStyle;
        dNode.styleUserPicked = true;
      }
      return inheritedBookStyle;
    }

    const explicit = String(bNode?.style || "").trim() || String(dNode?.style1 || "").trim();
    if (explicit) {
      if (bNode && !bNode.style) bNode.style = explicit;
      if (dNode && dNode.style1 !== explicit) dNode.style1 = explicit;
      return explicit;
    }
    const fallback = randomFreeStyleCode(catalog?.styles);
    if (fallback) {
      if (bNode) bNode.style = fallback;
      if (dNode) dNode.style1 = fallback;
    }
    return fallback;
  }

  function applyCanonicalNovelStyle(bibleNode, picked, { userPicked = true, dirNode = null } = {}) {
    const code = String(picked || "").trim();
    if (!code) return;
    const nodes = state.graph?.nodes || [];
    const bkNode = nodes.find((n) => n.type === "novel_book") || null;
    const bNode = bibleNode || nodes.find((n) => n.type === "novel_bible") || null;
    const dNode = dirNode || (bNode ? findConnectedNode(bNode.id, "novel_director") : nodes.find((n) => n.type === "novel_director")) || null;
    if (bkNode) {
      bkNode.style = code;
      if (userPicked) bkNode.styleUserPicked = true;
    }
    if (bNode) {
      bNode.style = code;
      if (userPicked) bNode.styleUserPicked = true;
    }
    if (dNode) {
      dNode.style1 = code;
      if (userPicked) dNode.styleUserPicked = true;
    }
  }

  function applySliceResultToSourceNode(node, bookSummary, sliceRes) {
    const applyMeta = (target) => {
      if (!target) return;
      if (bookSummary?.id) {
        target.bookId = bookSummary.id;
        target.bookTotalRunes = Number(bookSummary.totalRunes || 0);
        target.bookSegmentCount = Number(bookSummary.segmentCount || 0);
        target.bookStructureKind = String(bookSummary.structureKind || "");
        if (bookSummary.title) {
          target.novelTitle = bookSummary.title;
        }
      }
      if (sliceRes) {
        if (sliceRes.sliceMode) target.sliceMode = String(sliceRes.sliceMode);
        if (Number.isFinite(Number(sliceRes.segmentStart)) && Number(sliceRes.segmentStart) >= 0) {
          target.sliceSegmentStart = Number(sliceRes.segmentStart);
        }
        if (Number.isFinite(Number(sliceRes.segmentEnd)) && Number(sliceRes.segmentEnd) >= 0) {
          target.sliceSegmentEnd = Number(sliceRes.segmentEnd);
        }
        target.sliceStartRune = Number(sliceRes.startRune || 0);
        target.sliceEndRune = Number(sliceRes.endRune || 0);
        target.sliceLabel = String(sliceRes.label || "");
        const parsedSeq = parseChapterSeqFromSlice(sliceRes, target.chapterSeq || 1);
        if (parsedSeq > 0) {
          target.chapterSeq = parsedSeq;
          target.chapterId = `ch_${parsedSeq}`;
        }
      }
    };

    applyMeta(node);
    if (node.type === "novel_source" && sliceRes) {
      node.novelText = String(sliceRes.text || "");
      const upBk = findLinkedUpstreamBookNode(node);
      if (upBk) applyMeta(upBk);
    } else if (node.type === "novel_book") {
      const sNode = findConnectedNode(node.id, "novel_source");
      if (sNode) {
        applyMeta(sNode);
        if (sliceRes) {
          sNode.novelText = String(sliceRes.text || "");
          sNode.splitMode = "episodes";
          sNode.episodeCountMode = sNode.episodeCountMode || "auto";
        }
      }
      const bNode = sNode ? findConnectedNode(sNode.id, "novel_bible") : (state.graph?.nodes || []).find((n) => n.type === "novel_bible");
      if (bNode && node.novelTitle && (!bNode.novelTitle || bNode.novelTitle === "烬雪断簪录")) {
        bNode.novelTitle = node.novelTitle;
      }
    }
  }

  function makeChapterSnapKey(bookId, projectId, segIdx, startRune = 0) {
    const scope = String(bookId || projectId || "local").trim();
    if (Number.isFinite(Number(segIdx)) && Number(segIdx) >= 0) {
      return `${scope}::seg_${Number(segIdx)}`;
    }
    return `${scope}::rune_${Number(startRune || 0)}`;
  }

  function stashOutgoingChapterSnapshot() {
    const { bkNode, sNode, bNode, dNode } = getGraphNovelNodes();
    if (!sNode && !bNode && !dNode) return;
    const bookId = String(bkNode?.bookId || sNode?.bookId || "").trim();
    const pid = getActiveProjectId();
    const segIdx = Number.isFinite(Number(bkNode?.sliceSegmentStart)) && Number(bkNode?.sliceSegmentStart) >= 0
      ? Number(bkNode.sliceSegmentStart)
      : (Number.isFinite(Number(sNode?.sliceSegmentStart)) && Number(sNode?.sliceSegmentStart) >= 0 ? Number(sNode.sliceSegmentStart) : -1);
    const startRune = Number(bkNode?.sliceStartRune ?? sNode?.sliceStartRune ?? 0);
    const eps = Array.isArray(sNode?.episodes) ? sNode.episodes : [];
    const hasWork = Boolean(eps.length > 0 || dNode?.batchId || (bNode?.chapterScopedTextSig));
    if (!hasWork) return;

    const key = makeChapterSnapKey(bookId, pid, segIdx, startRune);
    localChapterSnapshots.set(key, {
      segmentIndex: segIdx,
      startRune,
      sliceLabel: String(bkNode?.sliceLabel || sNode?.sliceLabel || ""),
      storyCore: String(sNode?.aiStoryCore || ""),
      pacingReason: String(sNode?.aiPacingReason || ""),
      episodes: JSON.parse(JSON.stringify(eps)),
      chapterBible: bNode ? buildNovelBibleFromNode(bNode, sNode, dNode) : null,
      batchId: String(dNode?.batchId || ""),
      handoffSummary: buildPreviousContextFromEpisodes(eps),
    });

    if (bookId || pid) {
      void syncCurrentChapterToProject({ silent: true, forceCreate: Boolean(bookId) });
    }
  }

  async function findSavedSnapshotForSlice(bookId, projectId, sliceRes) {
    const segIdx = Number.isFinite(Number(sliceRes?.segmentStart)) && Number(sliceRes?.segmentStart) >= 0
      ? Number(sliceRes.segmentStart)
      : -1;
    const startRune = Number(sliceRes?.startRune || 0);
    const key = makeChapterSnapKey(bookId, projectId, segIdx, startRune);
    if (localChapterSnapshots.has(key)) {
      return localChapterSnapshots.get(key);
    }

    let proj = projectId ? projectsById.get(projectId) : null;
    if (!proj && projectId) {
      proj = await loadProjectDetail(projectId);
    }
    const cleanLbl = String(sliceRes?.label || "").split("（")[0].trim();
    if (proj?.chapters?.length) {
      const hit = proj.chapters.find((ch) => {
        if (segIdx >= 0 && Number.isFinite(Number(ch.segmentIndex)) && Number(ch.segmentIndex) === segIdx) return true;
        if (segIdx >= 0 && ch.segmentIndex === undefined && ch.seq === segIdx + 1 && (ch.episodes?.length || ch.batchId)) return true;
        if (cleanLbl && String(ch.sliceLabel || ch.title || "").split("（")[0].trim() === cleanLbl && (ch.episodes?.length || ch.batchId)) return true;
        return false;
      });
      if (hit && (hit.episodes?.length || hit.batchId || hit.chapterBible)) {
        // Rehydrate episodes from batch if hit only recorded batchId earlier
        let resolvedEps = Array.isArray(hit.episodes) ? hit.episodes : [];
        if (!resolvedEps.length && hit.batchId && xhsBatch?.refreshBatchDetail) {
          await xhsBatch.refreshBatchDetail(hit.batchId);
          const det = xhsBatch.getBatchDetail?.(hit.batchId);
          if (det?.batch?.items?.length) {
            resolvedEps = det.batch.items;
          }
        }
        return {
          segmentIndex: segIdx,
          startRune,
          canvasId: String(hit.canvasId || ""),
          produced: Boolean(hit.batchId || hit.doneImages > 0 || ["done", "running", "planned"].includes(String(hit.status || "").toLowerCase())),
          decomposed: Boolean(resolvedEps.length > 0),
          storyCore: hit.storyCore || "",
          pacingReason: hit.pacingReason || "",
          episodes: resolvedEps,
          chapterBible: hit.chapterBible || null,
          batchId: hit.batchId || "",
          handoffSummary: hit.handoffSummary || "",
        };
      }
    }

    // Fallback: check series-overview for historical batches produced before per-chapter snapshot storage (#363)
    if (bookId || projectId) {
      try {
        const qs = new URLSearchParams();
        if (bookId) qs.set("bookId", bookId);
        if (projectId) qs.set("projectId", projectId);
        const ov = await api("GET", `/api/canvas/novel/series-overview?${qs.toString()}`);
        if (ov?.project?.id && !proj) {
          proj = await loadProjectDetail(ov.project.id, { force: true });
        }
        const segMeta = (ov?.book?.segments || []).find((sg) => Number(sg.index) === segIdx) || null;
        const matchedEps = (ov?.episodes || []).filter((ep) =>
          (segIdx >= 0 && ep.segmentIndex === segIdx) ||
          (cleanLbl && ep.chapterLabel && (ep.chapterLabel === cleanLbl || cleanLbl.includes(ep.chapterLabel)))
        );
        if (matchedEps.length > 0) {
          const bId = matchedEps[0].batchId;
          const histCanvasId = String(matchedEps[0].canvasId || segMeta?.canvasId || "");
          if (bId && xhsBatch?.refreshBatchDetail) {
            await xhsBatch.refreshBatchDetail(bId);
            const det = xhsBatch.getBatchDetail?.(bId);
            const batchItems = (det?.batch?.items || []).filter((it) =>
              !cleanLbl || !it.sourceLabel || it.sourceLabel.includes(cleanLbl) || cleanLbl.includes(it.sourceLabel)
            );
            return {
              segmentIndex: segIdx,
              startRune,
              canvasId: histCanvasId,
              produced: true,
              decomposed: true,
              storyCore: "",
              pacingReason: "",
              episodes: batchItems.length ? batchItems : matchedEps.map((me, i) => ({
                id: me.topicId,
                index: i,
                topic: me.topic,
                openingHook: me.openingHook || "",
                imageCount: me.slideCount || 7,
                enabled: true,
                status: me.status || "done",
              })),
              chapterBible: det?.batch?.novelBible || null,
              batchId: bId,
            };
          }
          if (histCanvasId) {
            return {
              segmentIndex: segIdx,
              startRune,
              canvasId: histCanvasId,
              produced: true,
              decomposed: true,
              episodes: [],
              batchId: bId || "",
            };
          }
        } else if (segMeta?.produced && segMeta?.canvasId) {
          return {
            segmentIndex: segIdx,
            startRune,
            canvasId: String(segMeta.canvasId || ""),
            produced: true,
            decomposed: Boolean(segMeta.decomposed),
            episodes: [],
            batchId: String(segMeta.batchId || ""),
          };
        }
      } catch {
        // ignore overview fallback errors
      }
    }
    return null;
  }

  // Synchronized Chapter Switch (#363, #397, #398): stashes outgoing chapter work, checks whether the
  // target chapter already has a historical canvas (auto-loading it unless forceRemake is explicitly true),
  // and hydrates persisted decomposition + Bible + batch results cleanly!
  async function switchChapterSliceAndHydrateNodes(targetNode, sliceRes, {
    bookMeta = null,
    toastPrefix = "已切换至",
    forceRemake = false,
    preferHistoricalCanvas = true,
  } = {}) {
    if (!sliceRes) return;
    stashOutgoingChapterSnapshot();

    const { bkNode, sNode, bNode, dNode } = getGraphNovelNodes();
    const bookId = String(targetNode?.bookId || bkNode?.bookId || sNode?.bookId || sliceRes.bookId || "").trim();
    const pid = getActiveProjectId();
    const segIdx = Number.isFinite(Number(sliceRes.segmentStart)) && Number(sliceRes.segmentStart) >= 0
      ? Number(sliceRes.segmentStart)
      : -1;

    const snap = await findSavedSnapshotForSlice(bookId, pid, sliceRes);
    // Default behavior (#398): if this chapter was already produced in another saved canvas, load that historical canvas directly unless user explicitly chose remake!
    if (preferHistoricalCanvas && !forceRemake && snap?.canvasId && snap.canvasId !== state.docId && (snap.produced || snap.batchId) && typeof openCanvasById === "function") {
      const opened = await openCanvasById(snap.canvasId);
      if (opened !== false) {
        if (toastPrefix) {
          toast(`📂 ${sliceRes.label || `第 ${segIdx + 1} 章`}已制作过，已自动加载历史画布（如需重做可点「🔄 重新制作本章」）`);
        }
        return;
      }
    }

    applySliceResultToSourceNode(targetNode || bkNode || sNode, bookMeta, sliceRes);
    if (segIdx >= 0) {
      if (bkNode) {
        bkNode.chapterSeq = segIdx + 1;
        bkNode.chapterId = `seg_${segIdx}`;
      }
      if (sNode) {
        sNode.chapterSeq = segIdx + 1;
        sNode.chapterId = `seg_${segIdx}`;
      }
    }

    const proj = pid ? projectsById.get(pid) : null;

    if (snap && (snap.episodes?.length || (!forceRemake && snap.batchId) || snap.chapterBible)) {
      if (sNode) {
        sNode.episodes = JSON.parse(JSON.stringify(snap.episodes || [])).map((ep, idx) => ({
          ...ep,
          index: idx,
          enabled: ep.enabled !== false,
          ...(forceRemake ? { status: "pending" } : {}),
        }));
        sNode.aiStoryCore = String(snap.storyCore || "");
        sNode.aiPacingReason = String(snap.pacingReason || "");
        sNode.lastAnalyzedTextSig = sNode.episodes.length ? computeNovelTextSig(sNode.novelText) : "";
        sNode.incrementalBible = true;
      }
      if (bNode) {
        const projInheritedStyle = String(proj?.style || proj?.vault?.style || bkNode?.style || "").trim();
        if (snap.chapterBible) {
          applyScopedProjectBibleToNode(bNode, snap.chapterBible);
          if (proj?.vault) {
            mergeBibleVoiceDonations(bNode, proj.vault);
          }
          bNode.chapterScopedTextSig = computeNovelTextSig(sNode?.novelText || sliceRes.text || "");
        } else if (proj?.vault) {
          const scoped = filterBibleListsByChapterText(
            JSON.parse(JSON.stringify(proj.vault.characters || [])),
            JSON.parse(JSON.stringify(proj.vault.props || [])),
            JSON.parse(JSON.stringify(proj.vault.scenes || [])),
            String(sliceRes.text || ""),
            bNode
          );
          bNode.characters = scoped.characters.map((c, i) => normalizeNovelCharacterItem(c, i));
          bNode.props = scoped.props.map((p, i) => normalizeNovelPropItem(p, i));
          bNode.scenes = scoped.scenes.map((sc, i) => normalizeNovelSceneItem(sc, i));
          bNode.chapterScopedTextSig = "";
        }
        if (projInheritedStyle && !bNode.styleUserPicked) {
          applyCanonicalNovelStyle(bNode, projInheritedStyle, { userPicked: true, dirNode: dNode });
        }
      }
      if (dNode) {
        dNode.batchId = forceRemake ? "" : String(snap.batchId || "");
        state.activeBatchId = dNode.batchId;
        if (dNode.batchId && xhsBatch?.refreshBatchDetail) {
          void xhsBatch.refreshBatchDetail(dNode.batchId).then(() => renderWorkspace());
        }
      }
      recordEdit(true);
      if (toastPrefix) {
        if (forceRemake) {
          toast(`🔄 已进入「${sliceRes.label}」重新制作模式（已保留既有持久化拆解与老角色定妆）`);
        } else if (snap.batchId || snap.produced) {
          toast(`${toastPrefix}：${sliceRes.label}（已恢复本章历史制作成果；如需重做请点「🔄 重新制作本章」）`);
        } else if (snap.episodes?.length) {
          toast(`${toastPrefix}：${sliceRes.label}（已自动载入持久化拆解分集 ${snap.episodes.length} 集，无需重复拆解）`);
        } else {
          toast(`${toastPrefix}：${sliceRes.label}（已同步恢复本章设定）`);
        }
      }
      return;
    }

    // Brand-new unworked chapter: clear previous chapter's stale episodes, batch, and video cleanly!
    let prevHandoff = "";
    if (proj?.chapters?.length && segIdx > 0) {
      const prevCh = [...proj.chapters]
        .filter((c) => (Number.isFinite(Number(c.segmentIndex)) ? Number(c.segmentIndex) < segIdx : c.seq <= segIdx) && c.handoffSummary)
        .pop();
      if (prevCh?.handoffSummary) prevHandoff = prevCh.handoffSummary;
    }
    if (sNode) {
      sNode.episodes = [];
      sNode.aiStoryCore = "";
      sNode.aiPacingReason = "";
      sNode.lastAnalyzedTextSig = "";
      sNode.previousContext = prevHandoff;
      sNode.incrementalBible = true;
    }
    if (bNode) {
      const vaultSource = proj?.vault || buildNovelBibleFromNode(bNode, sNode, dNode);
      if (vaultSource) {
        const scoped = filterBibleListsByChapterText(
          JSON.parse(JSON.stringify(vaultSource.characters || [])),
          JSON.parse(JSON.stringify(vaultSource.props || [])),
          JSON.parse(JSON.stringify(vaultSource.scenes || [])),
          String(sliceRes.text || ""),
          bNode
        );
        bNode.characters = scoped.characters.map((c, i) => normalizeNovelCharacterItem(c, i));
        bNode.props = scoped.props.map((p, i) => normalizeNovelPropItem(p, i));
        bNode.scenes = scoped.scenes.map((sc, i) => normalizeNovelSceneItem(sc, i));
      }
      const projInheritedStyle = String(proj?.style || proj?.vault?.style || bkNode?.style || "").trim();
      if (projInheritedStyle && !bNode.styleUserPicked) {
        applyCanonicalNovelStyle(bNode, projInheritedStyle, { userPicked: true, dirNode: dNode });
      }
      bNode.chapterScopedTextSig = "";
    }
    if (dNode) {
      dNode.batchId = "";
      state.activeBatchId = "";
    }
    recordEdit(true);
    if (toastPrefix) {
      toast(`${toastPrefix}：${sliceRes.label}（待拆解本章分集，老角色定妆与配音已从总库就绪）`);
    }
  }

  async function activateProjectChapterEntry(ch, { forceRemake = false } = {}) {
    if (!ch) return;
    // Default behavior (#398): if this chapter already lives in a saved historical canvas, load that canvas directly unless user asked to remake.
    if (!forceRemake && ch.canvasId && ch.canvasId !== state.docId && typeof openCanvasById === "function") {
      const opened = await openCanvasById(ch.canvasId);
      if (opened !== false) {
        pulseAnchor();
        return;
      }
    }
    const { bkNode, sNode } = getGraphNovelNodes();
    const bookId = String(bkNode?.bookId || sNode?.bookId || "").trim();
    const segIdx = Number.isFinite(Number(ch.segmentIndex)) && Number(ch.segmentIndex) >= 0
      ? Number(ch.segmentIndex)
      : (ch.seq > 0 ? ch.seq - 1 : -1);
    if (bookId && segIdx >= 0) {
      try {
        const res = await api("POST", `/api/canvas/novel/books/${encodeURIComponent(bookId)}/slice`, {
          mode: "segments",
          segmentStart: segIdx,
          segmentEnd: segIdx,
        });
        await switchChapterSliceAndHydrateNodes(bkNode || sNode, res, { toastPrefix: `已切换至第 ${ch.seq} 章`, forceRemake });
        return;
      } catch {
        // fall through to canvas jump if slice fails
      }
    }
    if (ch.canvasId && ch.canvasId !== state.docId && typeof openCanvasById === "function") {
      await openCanvasById(ch.canvasId);
    }
  }

  function hasPrevSliceAvailable(refNode) {
    if (!refNode?.bookId) return false;
    const segStart = Number(refNode?.sliceSegmentStart);
    const isSegmentMode = refNode?.sliceMode === "segments" || (refNode?.bookStructureKind === "chapters" && Number.isFinite(segStart) && segStart >= 0);
    if (isSegmentMode && Number.isFinite(segStart) && segStart >= 0) {
      return segStart > 0;
    }
    return Number(refNode?.sliceStartRune || 0) > 0;
  }

  function buildPrevSliceRequestPayload(refNode, fallbackStartRune = 0, fallbackWinRunes = 12000) {
    const segStart = Number(refNode?.sliceSegmentStart);
    const isSegmentMode = refNode?.sliceMode === "segments" || (refNode?.bookStructureKind === "chapters" && Number.isFinite(segStart) && segStart >= 0);
    if (isSegmentMode && Number.isFinite(segStart) && segStart > 0) {
      const targetSeg = Math.max(0, segStart - 1);
      return {
        mode: "segments",
        segmentStart: targetSeg,
        segmentEnd: targetSeg,
      };
    }
    const win = Number(refNode?.sliceWindowRunes || fallbackWinRunes || 12000);
    const curStart = Number(refNode?.sliceStartRune ?? fallbackStartRune ?? 0);
    return {
      mode: "char_window",
      startRune: Math.max(0, curStart - win),
      windowRunes: win,
    };
  }

  async function ensureBookSegmentsCached(bookId) {
    const cleanId = String(bookId || "").trim();
    if (!cleanId) return [];
    if (bookSegmentsById.has(cleanId)) return bookSegmentsById.get(cleanId);
    if (inflightBookSegLoads.has(cleanId)) return [];
    inflightBookSegLoads.add(cleanId);
    try {
      const res = await api("GET", `/api/canvas/novel/books/${encodeURIComponent(cleanId)}?offset=0&limit=120`);
      const segs = Array.isArray(res?.segments) ? res.segments : [];
      bookSegmentsById.set(cleanId, segs);
      return segs;
    } catch {
      return [];
    } finally {
      inflightBookSegLoads.delete(cleanId);
    }
  }

  function buildNextSliceRequestPayload(refNode, fallbackEndRune = 0, fallbackWinRunes = 12000) {
    const segCount = Number(refNode?.bookSegmentCount || 0);
    const segEnd = Number(refNode?.sliceSegmentEnd);
    const isSegmentMode = refNode?.sliceMode === "segments" || (refNode?.bookStructureKind === "chapters" && Number.isFinite(segEnd) && segEnd >= 0);
    if (isSegmentMode && Number.isFinite(segEnd) && segEnd >= 0 && (segCount <= 0 || segEnd + 1 < segCount)) {
      return {
        mode: "segments",
        segmentStart: segEnd + 1,
        segmentEnd: segEnd + 1,
      };
    }
    return {
      mode: "char_window",
      startRune: Number(refNode?.sliceEndRune ?? fallbackEndRune ?? 0),
      windowRunes: Number(refNode?.sliceWindowRunes || fallbackWinRunes || 12000),
    };
  }

  function detectEpisodeSourceLabel(node) {
    const raw = String(node?.novelText || "").trim();
    const headMatch = raw.match(/(?:^|\n)\s*((?:第[一二三四五六七八九十百千万零〇0-9]+[章节回集幕]|Chapter\s+\d+)[^\n]{0,20})/i);
    if (headMatch && headMatch[1]) {
      return headMatch[1].trim().slice(0, 18);
    }
    if (node?.sliceLabel) {
      return String(node.sliceLabel).split("（")[0].trim().slice(0, 18);
    }
    return `第 ${Math.max(1, Number(node?.chapterSeq || 1))} 章`;
  }

  function buildPreviousContextFromEpisodes(episodes) {
    const list = (Array.isArray(episodes) ? episodes : []).filter((ep) => String(ep?.topic || ep?.sourceExcerpt || "").trim());
    if (!list.length) return "";
    const last = list[list.length - 1];
    const parts = [];
    if (last.topic) parts.push(`上一集标题：《${last.topic}》`);
    if (last.payoff) parts.push(`上一集已兑现结果：${last.payoff}`);
    else if (last.sourceExcerpt) parts.push(`上一集剧情梗概：${String(last.sourceExcerpt).slice(0, 140)}`);
    if (last.cliffhanger) parts.push(`上一集结尾悬念：${last.cliffhanger}`);
    if (last.suspense) parts.push(`未解长线伏笔：${last.suspense}`);
    return parts.join("；");
  }

  function countBibleLockedRefs(bNode) {
    if (!bNode) return 0;
    const all = [
      ...(Array.isArray(bNode.characters) ? bNode.characters : []),
      ...(Array.isArray(bNode.props) ? bNode.props : []),
      ...(Array.isArray(bNode.scenes) ? bNode.scenes : []),
    ];
    return all.filter((x) => Array.isArray(x?.refSpecs) && x.refSpecs.length > 0).length;
  }

  async function syncBibleToLibrary(bibleNode, { silent = false } = {}) {
    if (!bibleNode) return null;
    const sNode = findConnectedNode(bibleNode.id, "novel_source");
    const dNode = findConnectedNode(bibleNode.id, "novel_director");
    const payload = buildNovelBibleFromNode(bibleNode, sNode, dNode);
    if (!payload?.title && !(payload?.characters?.length)) {
      if (!silent) toast("请先填写书名或添加至少 1 位人物设定");
      return null;
    }
    try {
      const res = await api("POST", "/api/canvas/novel/bibles", payload);
      if (res?.bible?.id) {
        const wasSaved = bibleNode.presetId && bibleNode.presetId !== CUSTOM_BIBLE_ID && !String(bibleNode.presetId).startsWith("preset_");
        bibleNode.presetId = res.bible.id;
        await ensureBiblesLoaded();
        recordEdit(false);
        if (!silent) {
          renderWorkspace();
          toast(`${wasSaved ? "已更新" : "已保存"}角色设定集「${res.bible.title}」（含 ${countBibleLockedRefs(bibleNode)} 张定妆图与统一画风），后续连载可直接复用`);
        }
        return res.bible;
      }
    } catch (e) {
      if (!silent) toast(e?.message || "保存角色设定集失败");
    }
    return null;
  }

  function mergeAnalyzedBibleIntoNode(bibleNode, incomingBible, incremental = false) {
    if (!bibleNode || !incomingBible) return;
    const prevChars = Array.isArray(bibleNode.characters) ? bibleNode.characters : [];
    const prevProps = Array.isArray(bibleNode.props) ? bibleNode.props : [];
    const prevScenes = Array.isArray(bibleNode.scenes) ? bibleNode.scenes : [];
    const prevCharsByName = new Map(prevChars.map((c) => [String(c.name || "").trim(), c]));
    const prevPropsByName = new Map(prevProps.map((p) => [String(p.name || "").trim(), p]));
    const prevScenesByName = new Map(prevScenes.map((s) => [String(s.name || "").trim(), s]));

    if (!incremental) bibleNode.presetId = CUSTOM_BIBLE_ID;
    bibleNode.novelTitle = (incremental && bibleNode.novelTitle) ? bibleNode.novelTitle : (incomingBible.title || bibleNode.novelTitle || "");
    bibleNode.genre = (incremental && bibleNode.genre) ? bibleNode.genre : (incomingBible.genre || bibleNode.genre || "");
    bibleNode.worldSummary = (incremental && bibleNode.worldSummary) ? bibleNode.worldSummary : (incomingBible.worldSummary || bibleNode.worldSummary || "");
    bibleNode.narrativePov = incomingBible.narrativePov || bibleNode.narrativePov || "first_person";

    if (incremental) {
      // Safe serialized merge: keep 100% of prior chapter assets & casting sheets, append only new ones (#328).
      const mergedChars = prevChars.map((c) => ({ ...c }));
      const charIdx = new Map(mergedChars.map((c, i) => [String(c.name || "").trim().toLowerCase(), i]));
      for (const ch of (incomingBible.characters || [])) {
        const key = String(ch?.name || "").trim().toLowerCase();
        if (!key) continue;
        if (charIdx.has(key)) {
          const ex = mergedChars[charIdx.get(key)];
          if (!ex.appearance && ch.appearance) ex.appearance = ch.appearance;
          if (!ex.roleTag && ch.roleTag) ex.roleTag = ch.roleTag;
          if (!ex.wardrobe && ch.wardrobe) ex.wardrobe = ch.wardrobe;
          if ((!ex.refSpecs || !ex.refSpecs.length) && ch.refSpecs?.length) ex.refSpecs = ch.refSpecs;
        } else if (mergedChars.length < 36) {
          charIdx.set(key, mergedChars.length);
          mergedChars.push({
            id: `char_${mergedChars.length + 1}`,
            name: ch.name || "",
            roleTag: ch.roleTag || "",
            appearance: ch.appearance || "",
            wardrobe: ch.wardrobe || "",
            layout: "",
            ratio: "",
            refSpecs: Array.isArray(ch.refSpecs) ? ch.refSpecs : [],
          });
        }
      }
      bibleNode.characters = mergedChars;

      const mergedProps = prevProps.map((p) => ({ ...p }));
      const propIdx = new Map(mergedProps.map((p, i) => [String(p.name || "").trim().toLowerCase(), i]));
      for (const pr of (incomingBible.props || [])) {
        const key = String(pr?.name || "").trim().toLowerCase();
        if (!key) continue;
        if (propIdx.has(key)) {
          const ex = mergedProps[propIdx.get(key)];
          if (!ex.description && pr.description) ex.description = pr.description;
          if ((!ex.refSpecs || !ex.refSpecs.length) && pr.refSpecs?.length) ex.refSpecs = pr.refSpecs;
        } else if (mergedProps.length < 24) {
          propIdx.set(key, mergedProps.length);
          mergedProps.push({
            id: `prop_${mergedProps.length + 1}`,
            name: pr.name || "",
            description: pr.description || "",
            layout: "",
            ratio: "",
            refSpecs: Array.isArray(pr.refSpecs) ? pr.refSpecs : [],
          });
        }
      }
      bibleNode.props = mergedProps;

      const mergedScenes = prevScenes.map((s) => ({ ...s }));
      const sceneIdx = new Map(mergedScenes.map((s, i) => [String(s.name || "").trim().toLowerCase(), i]));
      for (const sc of (incomingBible.scenes || [])) {
        const key = String(sc?.name || "").trim().toLowerCase();
        if (!key) continue;
        if (sceneIdx.has(key)) {
          const ex = mergedScenes[sceneIdx.get(key)];
          if (!ex.description && sc.description) ex.description = sc.description;
          if ((!ex.refSpecs || !ex.refSpecs.length) && sc.refSpecs?.length) ex.refSpecs = sc.refSpecs;
        } else if (mergedScenes.length < 24) {
          sceneIdx.set(key, mergedScenes.length);
          mergedScenes.push({
            id: `scene_${mergedScenes.length + 1}`,
            name: sc.name || "",
            description: sc.description || "",
            layout: "",
            ratio: "",
            refSpecs: Array.isArray(sc.refSpecs) ? sc.refSpecs : [],
          });
        }
      }
      bibleNode.scenes = mergedScenes;
      return;
    }

    bibleNode.characters = (incomingBible.characters || []).map((ch, idx) => {
      const prev = prevCharsByName.get(String(ch.name || "").trim());
      return {
        id: prev?.id || ch.id || `char_${idx + 1}`,
        name: ch.name || "",
        roleTag: ch.roleTag || prev?.roleTag || "",
        appearance: ch.appearance || prev?.appearance || "",
        wardrobe: ch.wardrobe || prev?.wardrobe || "",
        layout: prev?.layout || "",
        ratio: prev?.ratio || "",
        refSpecs: (ch.refSpecs && ch.refSpecs.length) ? ch.refSpecs : (prev?.refSpecs || []),
      };
    });
    bibleNode.props = (incomingBible.props || []).map((pr, idx) => {
      const prev = prevPropsByName.get(String(pr.name || "").trim());
      return {
        id: prev?.id || pr.id || `prop_${idx + 1}`,
        name: pr.name || "",
        description: pr.description || prev?.description || "",
        layout: prev?.layout || "",
        ratio: prev?.ratio || "",
        refSpecs: (pr.refSpecs && pr.refSpecs.length) ? pr.refSpecs : (prev?.refSpecs || []),
      };
    });
    bibleNode.scenes = (incomingBible.scenes || []).map((sc, idx) => {
      const prev = prevScenesByName.get(String(sc.name || "").trim());
      return {
        id: prev?.id || sc.id || `scene_${idx + 1}`,
        name: sc.name || "",
        description: sc.description || prev?.description || "",
        layout: prev?.layout || "",
        ratio: prev?.ratio || "",
        refSpecs: (sc.refSpecs && sc.refSpecs.length) ? sc.refSpecs : (prev?.refSpecs || []),
      };
    });
  }

  // ==================== Serialized Multi-Chapter Continuation Wizard (#328) ====================
  function openContinueNextChapterModal(anchorNode) {
    const { bkNode: graphBk, sNode: graphS } = getGraphNovelNodes();
    const bkNode = anchorNode?.type === "novel_book" ? anchorNode : graphBk;
    const sNode = anchorNode?.type === "novel_source"
      ? anchorNode
      : (findConnectedNode(anchorNode?.id, "novel_source") || graphS);
    if (!sNode) {
      toast("当前画布未找到「本章原文与分集」节点");
      return;
    }
    const bNode = findConnectedNode(sNode.id, "novel_bible");
    const dNode = findConnectedNode(sNode.id, "novel_director");
    const curBookId = String(bkNode?.bookId || sNode.bookId || "");
    const curTotalRunes = Number(bkNode?.bookTotalRunes || sNode.bookTotalRunes || 0);
    const curEndRune = Number(bkNode?.sliceEndRune || sNode.sliceEndRune || 0);
    const curWinRunes = Number(bkNode?.sliceWindowRunes || sNode.sliceWindowRunes || 12000);
    const nextSeq = Math.max(2, Number(bkNode?.chapterSeq || sNode.chapterSeq || 1) + 1);
    const hasBookMore = Boolean(curBookId && curTotalRunes > 0 && curEndRune < curTotalRunes);
    const prevSummary = buildPreviousContextFromEpisodes(sNode.episodes);
    const lockedRefCount = countBibleLockedRefs(bNode);
    const bibleCount = (bNode?.characters?.length || 0) + (bNode?.props?.length || 0) + (bNode?.scenes?.length || 0);

    const runNewCanvasContinuation = async () => {
      closeModal();
      if (activeSourceStudio) activeSourceStudio.close();
      if (activeBibleStudio) activeBibleStudio.close();

      // 1. Auto-upgrade / sync current chapter & Vault into NovelProject (#329, #330) + library Bible backup.
      if (bNode && bibleCount > 0) {
        await syncBibleToLibrary(bNode, { silent: true });
      }
      const proj = await syncCurrentChapterToProject({ silent: true, forceCreate: true });

      // 2. Optionally fetch next slice (single next chapter when in chapter/segment mode) if full book is attached.
      let nextSlice = null;
      if (hasBookMore) {
        try {
          const nextReq = buildNextSliceRequestPayload(bkNode || sNode, curEndRune, curWinRunes);
          nextSlice = await api("POST", `/api/canvas/novel/books/${encodeURIComponent(curBookId)}/slice`, nextReq);
        } catch (e) {
          toast(e?.message || "读取下一段失败，可进入续章后手动选段");
        }
      }

      // 3. Clone current graph cleanly for Chapter N+1, keeping ONLY core/arc assets on-stage while ephemeral scenes stay archived in Vault (#330)!
      const clonedGraph = JSON.parse(JSON.stringify({
        nodes: state.graph?.nodes || [],
        edges: state.graph?.edges || [],
      }));
      const nextBk = clonedGraph.nodes.find((n) => n.id === bkNode?.id) || clonedGraph.nodes.find((n) => n.type === "novel_book");
      const nextS = clonedGraph.nodes.find((n) => n.id === sNode.id) || clonedGraph.nodes.find((n) => n.type === "novel_source");
      const nextB = clonedGraph.nodes.find((n) => n.id === bNode?.id) || clonedGraph.nodes.find((n) => n.type === "novel_bible");
      const nextD = clonedGraph.nodes.find((n) => n.id === dNode?.id) || clonedGraph.nodes.find((n) => n.type === "novel_director");
      if (nextBk) {
        if (proj?.id) nextBk.projectId = proj.id;
        nextBk.chapterSeq = nextSeq;
        nextBk.chapterId = `ch_${nextSeq}`;
        if (nextSlice) {
          if (nextSlice.sliceMode) nextBk.sliceMode = String(nextSlice.sliceMode);
          if (Number.isFinite(Number(nextSlice.segmentStart))) nextBk.sliceSegmentStart = Number(nextSlice.segmentStart);
          if (Number.isFinite(Number(nextSlice.segmentEnd))) nextBk.sliceSegmentEnd = Number(nextSlice.segmentEnd);
          nextBk.sliceStartRune = Number(nextSlice.startRune || 0);
          nextBk.sliceEndRune = Number(nextSlice.endRune || 0);
          nextBk.sliceLabel = String(nextSlice.label || "");
        }
      }
      if (nextS) {
        if (proj?.id) nextS.projectId = proj.id;
        nextS.chapterSeq = nextSeq;
        nextS.chapterId = `ch_${nextSeq}`;
        nextS.incrementalBible = true;
        nextS.episodeWriteMode = "auto";
        nextS.lastAnalyzedTextSig = "";
        nextS.previousContext = prevSummary;
        nextS.episodes = [];
        nextS.aiPacingReason = "";
        nextS.aiStoryCore = "";
        if (nextSlice) {
          nextS.novelText = String(nextSlice.text || "");
          if (nextSlice.sliceMode) nextS.sliceMode = String(nextSlice.sliceMode);
          if (Number.isFinite(Number(nextSlice.segmentStart))) nextS.sliceSegmentStart = Number(nextSlice.segmentStart);
          if (Number.isFinite(Number(nextSlice.segmentEnd))) nextS.sliceSegmentEnd = Number(nextSlice.segmentEnd);
          nextS.sliceStartRune = Number(nextSlice.startRune || 0);
          nextS.sliceEndRune = Number(nextSlice.endRune || 0);
          nextS.sliceLabel = String(nextSlice.label || "");
        } else if (!nextS.bookId) {
          nextS.novelText = "";
          nextS.sliceLabel = "";
        }
      }
      if (nextB) {
        if (proj?.id) nextB.projectId = proj.id;
        nextB.vaultMode = "onstage";
        nextB.chapterScopedTextSig = "";
        if (nextSlice?.text) {
          // Pre-scope Chapter N+1 initial on-stage cast to entities appearing in the next slice (#357); all others stay safe in Project Vault!
          const scopedNext = filterBibleListsByChapterText(nextB.characters || [], nextB.props || [], nextB.scenes || [], nextSlice.text, nextB);
          nextB.characters = scopedNext.characters;
          nextB.props = scopedNext.props;
          nextB.scenes = scopedNext.scenes;
        } else {
          // Auto-prune one-off ephemeral assets from Chapter N+1 initial on-stage list; they remain safely recallable in Project Vault!
          nextB.characters = (nextB.characters || []).filter((c) => normalizeNovelAssetScope(c.scope, "arc") !== "ephemeral");
          nextB.props = (nextB.props || []).filter((p) => normalizeNovelAssetScope(p.scope, "arc") !== "ephemeral");
          nextB.scenes = (nextB.scenes || []).filter((s) => normalizeNovelAssetScope(s.scope, "arc") === "core");
        }
      }
      if (nextD) {
        nextD.batchId = "";
      }

      const bookName = String(proj?.title || sNode.novelTitle || bNode?.novelTitle || "小说连载").trim();
      const nextCanvasName = `${bookName}·第${nextSeq}章`;

      if (typeof openContinuationCanvas === "function") {
        await openContinuationCanvas({
          name: nextCanvasName,
          graph: clonedGraph,
          selectedId: nextS?.id || "",
        });
        // Register the new Chapter N+1 canvas into NovelProject ledger immediately so top-bar switcher shows it!
        await syncCurrentChapterToProject({ silent: true });
        renderWorkspace();
        const liveNextS = (state.graph?.nodes || []).find((n) => n.type === "novel_source");
        if (liveNextS) {
          openSourceReviewStudio(liveNextS);
        }
        toast(
          hasBookMore && nextSlice
            ? `已封存前章至《${bookName}》并新建「第 ${nextSeq} 章」：常驻角色定妆已继承，旧章过场场景已自动归入全书总库`
            : `已封存前章至《${bookName}》并新建「第 ${nextSeq} 章」：粘贴第 ${nextSeq} 章原文拆解即可按需召回老角色并补充新造型`
        );
      }
    };

    const runSameCanvasAppend = async () => {
      closeModal();
      sNode.chapterSeq = nextSeq;
      sNode.incrementalBible = true;
      sNode.episodeWriteMode = "append";
      if (prevSummary) sNode.previousContext = prevSummary;

      if (hasBookMore) {
        try {
          const nextReq = buildNextSliceRequestPayload(sNode, sNode.sliceEndRune || 0, sNode.sliceWindowRunes || 12000);
          const nextSlice = await api("POST", `/api/canvas/novel/books/${encodeURIComponent(sNode.bookId)}/slice`, nextReq);
          applySliceResultToSourceNode(sNode, null, nextSlice);
        } catch (e) {
          toast(e?.message || "读取下一段失败");
        }
      } else {
        sNode.novelText = "";
        sNode.sliceLabel = "";
      }
      recordEdit(true);
      openSourceReviewStudio(sNode);
      toast(
        hasBookMore
          ? `已保留前章 ${sNode.episodes?.length || 0} 集并翻到下一段，点击「✨ AI 拆解」将追加到现有分集后`
          : `已保留前章 ${sNode.episodes?.length || 0} 集并开启增量合并，粘贴第 ${nextSeq} 章原文后拆解将自动追加`
      );
    };

    const body = el("div", { class: "col", style: { gap: "10px", minWidth: "min(500px, 88vw)" } },
      el("div", { class: "muted", style: { fontSize: "12.5px", lineHeight: "1.6" } },
        `当前已保留 ${sNode.episodes?.length || 0} 集大纲、${bibleCount} 项角色与场景设定（含 ${lockedRefCount} 张已锁定定妆图）。选择你的连载推进方式：`
      ),
      prevSummary
        ? el("div", { class: "pc-novel-pacing-note", style: { fontSize: "11.5px" } }, `🔗 将自动带入前情承接：${prevSummary.slice(0, 110)}${prevSummary.length > 110 ? "…" : ""}`)
        : null,
      el("div", {
        class: "col",
        style: {
          gap: "6px", padding: "11px 12px", borderRadius: "10px",
          border: "1.5px solid var(--accent)", background: "rgba(181, 83, 47, 0.05)",
        },
      },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px" } },
          el("strong", { style: { fontSize: "13.5px" } }, `📖 另开独立续章画布（第 ${nextSeq} 章 · 推荐）`),
          el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => { void runNewCanvasContinuation(); } }, "一键开启续章 →")
        ),
        el("div", { class: "muted", style: { fontSize: "11.5px", lineHeight: "1.55" } },
          "① 自动封存当前章画布（随时在顶部「📂 打开」回看第 1 章分段与成片）；② 自动把角色与场景设定（含全部定妆图与统一画风）同步入库并完整继承到新画布；③ 自动开启连载增量合并（只给新出场角色补定妆图）并带入前情承接。"
        )
      ),
      el("div", {
        class: "col",
        style: {
          gap: "6px", padding: "11px 12px", borderRadius: "10px",
          border: "1px solid var(--line)", background: "var(--paper)",
        },
      },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px" } },
          el("strong", { style: { fontSize: "13.5px" } }, "＋ 留在当前画布追加续集（同画布连载）"),
          el("button", { type: "button", class: "btn btn-sm", onClick: () => { void runSameCanvasAppend(); } }, "同画布追加 →")
        ),
        el("div", { class: "muted", style: { fontSize: "11.5px", lineHeight: "1.55" } },
          "保留当前画布里第 1 章的全部已拆解分集与已出成片，自动切换为「追加分集 + 增量合并设定」，适合把 2~5 章放在同一张画布里集中管理。"
        )
      )
    );
    showModal("📖 续做下一章（保留前章 + 复用角色设定）", body, [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
    ]);
  }

  // ==================== Million-Word Unstructured Book Navigator & Search Modal ====================
  async function openBookNavigatorModal(node, onApplied = null) {
    if (!node.bookId) {
      toast("请先导入长篇小说文件");
      return;
    }
    let initData = null;
    try {
      initData = await api("GET", `/api/canvas/novel/books/${encodeURIComponent(node.bookId)}?offset=0&limit=100`);
    } catch (e) {
      toast(e?.message || "读取书源索引失败，请重新导入小说文件");
      return;
    }
    const book = initData?.book || {};
    const totalRunes = Number(book.totalRunes || node.bookTotalRunes || 1);
    let curWindowRunes = clampInt(node.sliceWindowRunes, 2000, 40000, 12000);
    let curStartRune = clampInt(node.sliceStartRune, 0, Math.max(0, totalRunes - 1000), Number(book.storyStartRune || 0));
    let selectedSegStart = Number.isFinite(Number(node.sliceSegmentStart)) && Number(node.sliceSegmentStart) >= 0 ? Number(node.sliceSegmentStart) : -1;
    let selectedSegEnd = Number.isFinite(Number(node.sliceSegmentEnd)) && Number(node.sliceSegmentEnd) >= 0 ? Number(node.sliceSegmentEnd) : -1;
    let lastSegBrowserState = { segs: initData.segments || [], offset: 0, total: Number(initData.total || book.segmentCount || 0) };
    let previewSlice = null;

    const posLabel = el("strong", { class: "mono", style: { fontSize: "12.5px", color: "var(--accent)" } }, "");
    const extendNextSegBtn = el("button", {
      type: "button",
      class: "btn btn-sm hidden",
      title: "在当前选中章节的基础上，顺延多包含紧邻的下一章",
      onClick: () => {
        if (selectedSegStart < 0) return;
        const nextEnd = Math.min(Math.max(0, (lastSegBrowserState.total || 1) - 1), Math.max(selectedSegStart, selectedSegEnd) + 1);
        void fetchPreviewSlice({ mode: "segments", segmentStart: selectedSegStart, segmentEnd: nextEnd });
      },
    }, "＋ 顺延包含下一章");

    const syncPosLabel = () => {
      if (previewSlice?.sliceMode === "segments" && selectedSegStart >= 0) {
        posLabel.textContent = `已选精准章节：${previewSlice.label || `第 ${selectedSegStart + 1} 段`}`;
        const canExtend = lastSegBrowserState.total > 0 && selectedSegEnd + 1 < lastSegBrowserState.total;
        extendNextSegBtn.classList.toggle("hidden", !canExtend);
        return;
      }
      extendNextSegBtn.classList.add("hidden");
      const pct = totalRunes > 0 ? ((curStartRune / totalRunes) * 100).toFixed(1) : "0.0";
      posLabel.textContent = `起点：${pct}%（第 ${(curStartRune / 10000).toFixed(2)} 万字 / 全书 ${formatRuneCount(totalRunes)}）`;
    };
    syncPosLabel();

    const rangeInput = el("input", {
      type: "range",
      min: "0",
      max: String(Math.max(0, totalRunes - 1000)),
      step: "1000",
      value: String(curStartRune),
      style: { width: "100%", accentColor: "var(--accent)" },
    });

    const wanInput = el("input", {
      class: "input",
      type: "number",
      min: "0",
      max: String((totalRunes / 10000).toFixed(2)),
      step: "0.5",
      value: (curStartRune / 10000).toFixed(2),
      style: { width: "92px" },
      title: "直接输入从第几万字开始截取（完全无需章节结构）",
    });

    const winSel = el("select", { class: "select select-sm" },
      ...SLICE_WINDOW_PRESETS.map(([val, lbl]) => el("option", { value: String(val), selected: curWindowRunes === val }, lbl))
    );

    const previewBox = el("pre", {
      class: "pc-novel-slice-preview",
    }, node.novelText ? node.novelText.slice(0, 700) + (node.novelText.length > 700 ? "\n……" : "") : "点击「预览该位置原文」或下方搜索结果查看片段…");

    const fetchPreviewSlice = async (payload) => {
      try {
        const res = await api("POST", `/api/canvas/novel/books/${encodeURIComponent(node.bookId)}/slice`, {
          windowRunes: curWindowRunes,
          ...payload,
        });
        previewSlice = res;
        curStartRune = Number(res.startRune || 0);
        if (res.sliceMode === "segments" && Number.isFinite(Number(res.segmentStart))) {
          selectedSegStart = Number(res.segmentStart);
          selectedSegEnd = Number(res.segmentEnd ?? res.segmentStart);
        } else {
          selectedSegStart = -1;
          selectedSegEnd = -1;
        }
        rangeInput.value = String(curStartRune);
        wanInput.value = (curStartRune / 10000).toFixed(2);
        syncPosLabel();
        if (!searchIn.value.trim()) {
          renderSegmentBrowser(lastSegBrowserState.segs, lastSegBrowserState.offset, lastSegBrowserState.total);
        }
        const txt = String(res.text || "");
        previewBox.textContent = `【${res.label}】\n\n` + txt.slice(0, 900) + (txt.length > 900 ? "\n\n……（仅包含上述精准选段内容，点击右下「应用此选段」即可载入拆解）" : "");
      } catch (e) {
        toast(e?.message || "提取原文片段失败");
      }
    };

    rangeInput.addEventListener("input", () => {
      curStartRune = clampInt(rangeInput.value, 0, totalRunes, 0);
      wanInput.value = (curStartRune / 10000).toFixed(2);
      syncPosLabel();
    });
    rangeInput.addEventListener("change", () => {
      void fetchPreviewSlice({ mode: "char_window", startRune: curStartRune });
    });

    wanInput.addEventListener("change", () => {
      const wan = Math.max(0, Number(wanInput.value) || 0);
      curStartRune = Math.min(Math.max(0, totalRunes - 1000), Math.round(wan * 10000));
      rangeInput.value = String(curStartRune);
      syncPosLabel();
      void fetchPreviewSlice({ mode: "char_window", startRune: curStartRune });
    });

    winSel.addEventListener("change", () => {
      curWindowRunes = Number(winSel.value) || 12000;
      void fetchPreviewSlice({ mode: "char_window", startRune: curStartRune });
    });

    // Full-text keyword search & segment browser
    const searchIn = el("input", {
      class: "input",
      type: "search",
      placeholder: "输入人物名 / 关键道具 / 台词 / 名场面词（如：掌天瓶、墨大夫、筑基、退婚）回车秒搜全书…",
      style: { flex: "1" },
    });
    const resultsBox = el("div", { class: "col pc-novel-search-results", style: { gap: "6px" } });

    const renderSegmentBrowser = (segs, segOffset, totalSegs) => {
      lastSegBrowserState = { segs, offset: segOffset, total: totalSegs };
      clear(resultsBox);
      resultsBox.appendChild(el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
        el("span", { class: "muted", style: { fontSize: "11.5px" } },
          book.structureKind === "unstructured_blocks"
            ? `自动切分剧情片区（共 ${totalSegs} 段，点选即精准载入单段）：`
            : `全书章节目录（共 ${totalSegs} 章，当前第 ${segOffset + 1}~${Math.min(totalSegs, segOffset + segs.length)} 章 · 点击精准载入单章，不带入后续章节）：`
        ),
        el("div", { class: "row", style: { gap: "4px" } },
          segOffset > 0 ? el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: async () => {
              const nextOff = Math.max(0, segOffset - 80);
              const r = await api("GET", `/api/canvas/novel/books/${encodeURIComponent(node.bookId)}?offset=${nextOff}&limit=80`);
              renderSegmentBrowser(r.segments || [], nextOff, r.total || totalSegs);
            },
          }, "‹ 上一页") : null,
          segOffset + segs.length < totalSegs ? el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: async () => {
              const nextOff = segOffset + 80;
              const r = await api("GET", `/api/canvas/novel/books/${encodeURIComponent(node.bookId)}?offset=${nextOff}&limit=80`);
              renderSegmentBrowser(r.segments || [], nextOff, r.total || totalSegs);
            },
          }, "下一页 ›") : null
        )
      ));
      segs.forEach((sg) => {
        const isPicked = selectedSegStart >= 0 && sg.index >= selectedSegStart && sg.index <= Math.max(selectedSegStart, selectedSegEnd);
        resultsBox.appendChild(el("div", {
          class: "pc-novel-hit-row" + (isPicked ? " is-selected" : ""),
          style: isPicked ? { borderColor: "var(--accent)", background: "color-mix(in srgb, var(--accent) 8%, var(--paper))" } : null,
          onClick: () => {
            // Slice STRICTLY this single chapter/segment without pulling trailing chapters (#343)!
            void fetchPreviewSlice({ mode: "segments", segmentStart: sg.index, segmentEnd: sg.index });
          },
        },
          el("div", { class: "row", style: { justifyContent: "space-between", gap: "8px", alignItems: "center" } },
            el("strong", { style: { fontSize: "12px", color: isPicked ? "var(--accent)" : "" } }, `${isPicked ? "✓ " : ""}${sg.title}`),
            el("span", { class: "muted mono", style: { fontSize: "11px", flexShrink: "0" } },
              `${sg.runeCount ? `${sg.runeCount}字 · ` : ""}${(sg.runeStart / 10000).toFixed(2)}万字`
            )
          ),
          sg.preview ? el("span", { class: "muted", style: { fontSize: "11px" } }, sg.preview) : null
        ));
      });
    };

    const runKeywordSearch = async () => {
      const q = searchIn.value.trim();
      if (!q) {
        renderSegmentBrowser(initData.segments || [], 0, initData.total || 0);
        return;
      }
      clear(resultsBox);
      resultsBox.appendChild(el("span", { class: "muted", style: { fontSize: "12px" } }, `正在检索全书 ${formatRuneCount(totalRunes)} 中的「${q}」…`));
      try {
        const res = await api("GET", `/api/canvas/novel/books/${encodeURIComponent(node.bookId)}?q=${encodeURIComponent(q)}&limit=10`);
        const hits = Array.isArray(res?.searchHits) ? res.searchHits : [];
        clear(resultsBox);
        if (!hits.length) {
          resultsBox.appendChild(el("div", { class: "muted", style: { fontSize: "12px", padding: "8px 0" } }, `未找到包含「${q}」的段落，请换个关键词试试。`));
          return;
        }
        resultsBox.appendChild(el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
          el("span", { class: "muted", style: { fontSize: "11.5px" } }, `找到 ${hits.length} 处名场面位置（点击任一结果自动截取该处前后剧情）：`),
          el("button", {
            type: "button",
            class: "pc-link-btn",
            onClick: () => {
              searchIn.value = "";
              renderSegmentBrowser(initData.segments || [], 0, initData.total || 0);
            },
          }, "返回片区浏览")
        ));
        hits.forEach((h) => {
          resultsBox.appendChild(el("div", {
            class: "pc-novel-hit-row",
            onClick: () => { void fetchPreviewSlice({ mode: "around_rune", aroundRune: h.runeOffset }); },
          },
            el("div", { class: "row", style: { justifyContent: "space-between", gap: "8px" } },
              el("strong", { style: { fontSize: "12px", color: "var(--accent)" } }, `🎯 ${h.segmentTitle || `位置 #${h.index + 1}`}`),
              el("span", { class: "badge mono" }, `${h.percent.toFixed(1)}% · ${(h.runeOffset / 10000).toFixed(2)}万字`)
            ),
            el("span", { style: { fontSize: "11.5px", lineHeight: "1.45" } }, h.snippet)
          ));
        });
      } catch (e) {
        toast(e?.message || "全文检索失败");
      }
    };

    searchIn.addEventListener("keydown", (ev) => {
      if (ev.key === "Enter") {
        ev.preventDefault();
        void runKeywordSearch();
      }
    });

    renderSegmentBrowser(initData.segments || [], 0, initData.total || 0);

    const body = el("div", { class: "col", style: { gap: "12px", minWidth: "min(760px, 90vw)" } },
      el("div", { class: "card col", style: { gap: "8px", padding: "10px 12px", background: "var(--paper)" } },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", flexWrap: "wrap", gap: "8px" } },
          posLabel,
          el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => { void fetchPreviewSlice({ mode: "opening" }); },
            }, "🔥 跳至黄金开篇"),
            extendNextSegBtn,
            el("span", { class: "muted", style: { fontSize: "11.5px" } }, "起始万字："),
            wanInput,
            el("span", { class: "muted", style: { fontSize: "11.5px" } }, "截取长度："),
            winSel
          )
        ),
        rangeInput,
        previewBox
      ),
      el("div", { class: "row", style: { gap: "6px" } },
        searchIn,
        el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: runKeywordSearch }, "🔍 全书检索定位")
      ),
      resultsBox
    );

    showModal(`📚 全书选段与名场面检索 · 《${book.title || node.novelTitle || "长篇小说"}》（${formatRuneCount(totalRunes)}）`, body, [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
      el("button", {
        type: "button",
        class: "btn btn-primary",
        onClick: async () => {
          node.sliceWindowRunes = curWindowRunes;
          if (!previewSlice) {
            try {
              const reqPayload = selectedSegStart >= 0
                ? { mode: "segments", segmentStart: selectedSegStart, segmentEnd: Math.max(selectedSegStart, selectedSegEnd) }
                : { mode: "char_window", startRune: curStartRune, windowRunes: curWindowRunes };
              previewSlice = await api("POST", `/api/canvas/novel/books/${encodeURIComponent(node.bookId)}/slice`, reqPayload);
            } catch (e) {
              toast(e?.message || "提取选段失败");
              return;
            }
          }
          applySliceResultToSourceNode(node, book, previewSlice);
          await switchChapterSliceAndHydrateNodes(node, previewSlice, { bookMeta: book, toastPrefix: "已载入选段" });
          closeModal();
          if (typeof onApplied === "function") onApplied();
        },
      }, "✅ 应用此选段（送入拆解）"),
    ]);
  }

  async function openNovelBookManagerModal(node) {
    const paintManager = async () => {
      await ensureProjectsLoaded({ force: true });
      let items = [];
      try {
        const res = await api("GET", "/api/canvas/novel/books");
        items = Array.isArray(res?.items) ? res.items : [];
      } catch (e) {
        toast(e?.message || "加载小说书库失败");
        return;
      }

      let q = "";
      const activeBookId = String(node?.bookId || "");
      const searchIn = el("input", {
        class: "input",
        type: "search",
        placeholder: "搜索已导入的小说书名或文件名…",
        style: { flex: "1" },
      });
      const hiddenImportIn = el("input", { type: "file", accept: ".txt,.md,.markdown", hidden: true });
      hiddenImportIn.addEventListener("change", async () => {
        const f = hiddenImportIn.files?.[0];
        hiddenImportIn.value = "";
        if (!f) return;
        closeModal();
        const ok = await importNovelFileIntoNode(node, f);
        if (ok) void openNovelBookManagerModal(node);
      });

      const listBox = el("div", { class: "col", style: { gap: "7px", maxHeight: "52vh", overflowY: "auto" } });
      const renderRows = () => {
        clear(listBox);
        const kw = q.trim().toLowerCase();
        const filtered = items.filter((bk) => !kw || `${bk.title || ""} ${bk.fileName || ""}`.toLowerCase().includes(kw));
        if (!filtered.length) {
          listBox.appendChild(el("div", { class: "pc-novel-book-empty" },
            el("strong", { style: { fontSize: "13.5px" } }, items.length ? "没有匹配的小说" : "书库中还没有已导入的小说"),
            el("span", { class: "muted", style: { fontSize: "12px" } }, "支持导入任意大小（千字短篇至几百万字长篇）的 .txt / .md 文件，自动识别 UTF-8 / GBK 编码并建立高速选段索引。"),
            el("button", {
              type: "button",
              class: "btn btn-sm btn-primary",
              onClick: () => hiddenImportIn.click(),
            }, "📂 导入本地小说 (.txt / .md)")
          ));
          return;
        }
        filtered.forEach((bk) => {
          const isCurrent = activeBookId && bk.id === activeBookId;
          const linkedProj = projectsList.find((p) => p.bookId === bk.id || (p.title && bk.title && p.title === bk.title));
          let renaming = false;
          const rowHost = el("div", { class: "pc-novel-vault-row" + (isCurrent ? " is-active" : "") });

          const paintRow = () => {
            clear(rowHost);
            if (renaming) {
              const nameIn = el("input", { class: "input", value: bk.title || "", style: { flex: "1" } });
              const saveRename = async () => {
                const nextTitle = nameIn.value.trim();
                if (!nextTitle) {
                  toast("书名不能为空");
                  return;
                }
                try {
                  await api("PATCH", `/api/canvas/novel/books/${encodeURIComponent(bk.id)}`, { title: nextTitle });
                  bk.title = nextTitle;
                  if (node?.bookId === bk.id) {
                    node.novelTitle = nextTitle;
                    syncBookNodeDownstream(node);
                    recordEdit(false);
                    renderWorkspace();
                  }
                  renaming = false;
                  paintRow();
                  pulseAnchor();
                } catch (e) {
                  toast(e?.message || "重命名失败");
                }
              };
              nameIn.addEventListener("keydown", (ev) => {
                if (ev.isComposing || ev.keyCode === 229) return;
                if (ev.key === "Enter") { ev.preventDefault(); void saveRename(); }
                if (ev.key === "Escape") { renaming = false; paintRow(); }
              });
              rowHost.append(
                nameIn,
                el("div", { class: "row", style: { gap: "4px", flexShrink: "0" } },
                  el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: saveRename }, "保存"),
                  el("button", { type: "button", class: "btn btn-sm", onClick: () => { renaming = false; paintRow(); } }, "取消")
                )
              );
              setTimeout(() => nameIn.focus(), 10);
              return;
            }

            rowHost.append(
              el("div", { class: "col", style: { gap: "3px", minWidth: "0", flex: "1" } },
                el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
                  el("strong", { style: { fontSize: "13px" } }, `📖 《${bk.title}》`),
                  isCurrent ? el("span", { class: "badge badge-accent" }, "● 当前挂载") : null,
                  (linkedProj || bk.history?.hasPreviousChapters)
                    ? el("span", { class: "badge mono" },
                        `已做 ${linkedProj?.chapterCount || bk.history?.chapterCount || 1} 章${bk.history?.style ? ` · 画风 ${bk.history.style}` : ""}`
                      )
                    : null
                ),
                el("span", { class: "muted mono", style: { fontSize: "11px" } },
                  `全书 ${formatRuneCount(bk.totalRunes)} · ${bk.segmentCount || 1} ${bk.structureKind === "chapters" ? "章" : "片区"}${bk.fileName ? ` · ${bk.fileName}` : ""}`
                )
              ),
              el("div", { class: "row", style: { gap: "5px", flexShrink: "0", alignItems: "center" } },
                el("button", {
                  type: "button",
                  class: "btn btn-sm" + (isCurrent ? "" : " btn-primary"),
                  onClick: async () => {
                    try {
                      const sl = await api("POST", `/api/canvas/novel/books/${encodeURIComponent(bk.id)}/slice`, {
                        mode: "opening",
                        windowRunes: node.sliceWindowRunes || 12000,
                      });
                      node.novelTitle = bk.title || node.novelTitle;
                      const { sNode, bNode, dNode } = getGraphNovelNodes();
                      const prevBookId = String(node.bookId || "");
                      const switchedBook = prevBookId !== bk.id;
                      const bookHist = {
                        ...(bk.history || {}),
                        projectId: linkedProj?.id || bk.history?.projectId || "",
                      };
                      const hydratedBible = await resolveRealBibleForBook(bk.id, bk.title, bookHist);
                      const inheritedStyle = String(hydratedBible?.style || linkedProj?.style || bookHist.style || "").trim();
                      const bibleMismatched = Boolean(
                        bNode && (
                          String(bNode.novelTitle || "").trim() !== String(bk.title || "").trim()
                          || (bookHist.projectId && String(bNode.projectId || "") !== String(bookHist.projectId))
                          || (!bookHist.projectId && Boolean(bNode.projectId))
                        )
                      );

                      if (switchedBook) {
                        node.selectedSegments = [];
                        node.multiStartSeg = -1;
                        node.multiEndSeg = -1;
                      }
                      let loadedBookProj = null;
                      if (bookHist.projectId) {
                        node.projectId = bookHist.projectId;
                        if (sNode) sNode.projectId = bookHist.projectId;
                        loadedBookProj = await loadProjectDetail(bookHist.projectId, { force: true });
                      } else if (switchedBook || bibleMismatched) {
                        node.projectId = "";
                        if (sNode) sNode.projectId = "";
                      }
                      if (hydratedBible?.eraSpec || bookHist.eraSpec) {
                        node.eraSpec = hydratedBible?.eraSpec || bookHist.eraSpec;
                      } else if (switchedBook || bibleMismatched) {
                        node.eraSpec = "";
                      }
                      if (inheritedStyle) {
                        node.style = inheritedStyle;
                        node.styleUserPicked = true;
                      } else if (switchedBook || bibleMismatched) {
                        node.style = "";
                        node.styleUserPicked = false;
                      }

                      if (sNode && (switchedBook || bibleMismatched)) {
                        sNode.episodes = [];
                        sNode.userClearedEpisodes = false;
                        sNode.aiPacingReason = "";
                        sNode.aiStoryCore = "";
                        sNode.lastAnalyzedTextSig = "";
                        sNode.previousContext = "";
                        sNode.incrementalBible = Boolean(hydratedBible);
                        if (hydratedBible?.narrativePov || bookHist.narrativePov) {
                          sNode.narrativePov = hydratedBible?.narrativePov || bookHist.narrativePov;
                        }
                      }
                      if (dNode && switchedBook) {
                        dNode.batchId = "";
                        state.activeBatchId = "";
                        if (!inheritedStyle) {
                          dNode.style1 = "";
                          dNode.styleUserPicked = false;
                        }
                      }
                      if (bNode && (switchedBook || isDemoSampleBibleData(bNode) || bibleMismatched)) {
                        applyBookBibleHydration(bNode, bk.title, hydratedBible, {
                          projectId: bookHist.projectId,
                          eraSpec: bookHist.eraSpec,
                          narrativePov: bookHist.narrativePov,
                          chapterText: String(sl?.text || ""),
                          overrideStyle: inheritedStyle,
                        });
                      }
                      if (inheritedStyle && (bNode || dNode)) {
                        // Auto-switch style to match previous chapters of this book across Node 1 / 3 / 4 (#345, #371)
                        applyCanonicalNovelStyle(bNode, inheritedStyle, { userPicked: true, dirNode: dNode });
                      }
                      applySliceResultToSourceNode(node, bk, sl);
                      const restoredWork = loadedBookProj
                        ? hydratePersistedChapterWorkFromProject(node, sNode, bNode, dNode, loadedBookProj, { force: true, sliceText: String(sl?.text || "") })
                        : null;
                      syncBookNodeDownstream(node, sNode, bNode);
                      recordEdit(true);
                      closeModal();
                      toast(restoredWork?.restoredEps > 0
                        ? `已挂载《${bk.title}》，已自动恢复「${sl?.label || "开篇"}」已存拆解分集（${restoredWork.restoredEps} 集）与本书设定，无需重复拆解`
                        : (hydratedBible
                            ? `已挂载《${bk.title}》，下游角色设定已同步为本书设定（${hydratedBible.characters?.length || 0} 人物）${inheritedStyle ? `与画风 ${inheritedStyle}` : ""}`
                            : `已挂载《${bk.title}》并清空旧书设定，可直接点「🎭 角色与定妆工作台」或「AI 拆解」生成本书专属设定`));
                    } catch (e) {
                      toast(e?.message || "载入小说失败");
                    }
                  },
                }, isCurrent ? "重新截取开篇" : "选用此书"),
                el("button", {
                  type: "button",
                  class: "btn btn-sm",
                  title: "修改书名",
                  onClick: () => { renaming = true; paintRow(); },
                }, "✏️"),
                el("button", {
                  type: "button",
                  class: "btn btn-sm",
                  title: "从小说书库中删除此书源",
                  onClick: async () => {
                    try {
                      await api("DELETE", `/api/canvas/novel/books/${encodeURIComponent(bk.id)}`, {});
                      items = items.filter((x) => x.id !== bk.id);
                      const { bkNode, sNode } = getGraphNovelNodes();
                      for (const target of [node, bkNode, sNode]) {
                        if (target && target.bookId === bk.id) {
                          target.bookId = "";
                          target.bookTotalRunes = 0;
                          target.sliceLabel = "";
                        }
                      }
                      recordEdit(false);
                      renderWorkspace();
                      renderRows();
                      pulseAnchor(null, "muted");
                    } catch (e) {
                      toast(e?.message || "删除书源失败");
                    }
                  },
                }, "🗑️")
              )
            );
          };
          paintRow();
          listBox.appendChild(rowHost);
        });
      };

      searchIn.addEventListener("input", () => {
        q = searchIn.value;
        renderRows();
      });
      renderRows();

      const body = el("div", { class: "col", style: { gap: "10px", minWidth: "min(620px, 90vw)" } },
        hiddenImportIn,
        el("div", { class: "row", style: { gap: "8px", alignItems: "center" } },
          searchIn,
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            onClick: () => hiddenImportIn.click(),
          }, "📂 导入新小说 (.txt/.md)")
        ),
        listBox
      );

      showModal(`📚 小说书库管理（已收录 ${items.length} 本）`, body, [
        el("button", { type: "button", class: "btn", onClick: closeModal }, "关闭"),
      ]);
    };
    await paintManager();
  }

  async function openSwitchHistoryBookModal(node) {
    return openNovelBookManagerModal(node);
  }

  // ==================== Node 1: Novel Import & Management + Node 2: Chapter Source (#318, #334) ====================
  function getSplitSelectValue(node) {
    if (node.splitMode !== "episodes") return "single";
    return node.episodeCountMode === "custom" ? "episodes_custom" : "episodes_auto";
  }

  function applySplitSelectValue(node, val) {
    if (val === "single") {
      node.splitMode = "single";
    } else if (val === "episodes_custom") {
      node.splitMode = "episodes";
      node.episodeCountMode = "custom";
    } else {
      node.splitMode = "episodes";
      node.episodeCountMode = "auto";
    }
  }

  async function importNovelFileIntoNode(node, f) {
    if (!f) return false;
    importingBookIds.add(node.id);
    if (activeSourceStudio && activeSourceStudio.nodeId === node.id) activeSourceStudio.paintAll();
    else renderWorkspace();
    try {
      const buf = await f.arrayBuffer();
      const decoded = decodeNovelFileBytes(buf);
      if (!decoded.trim()) {
        toast("文件内容为空");
        return false;
      }
      const baseName = f.name
        .replace(/\.(txt|md|markdown)$/i, "")
        .replace(/[《》「」『』]/g, " ")
        .replace(/\s+/g, " ")
        .trim();
      const fd = new FormData();
      fd.append("title", baseName || node.novelTitle || "");
      fd.append("windowRunes", String(node.sliceWindowRunes || 12000));
      fd.append("file", new Blob([decoded], { type: "text/plain;charset=utf-8" }), f.name);
      const res = await api("POST", "/api/canvas/novel/books/import", fd);
      const prevBookId = String(node.bookId || "");
      const newBookId = String(res.book?.id || "");
      const newTitle = res.book?.title || baseName || node.novelTitle;
      const switchedBook = Boolean(newBookId && prevBookId !== newBookId);
      node.novelTitle = newTitle;
      if (node.type === "novel_source") {
        node.splitMode = decoded.length > LARGE_NOVEL_THRESHOLD_RUNES ? "episodes" : node.splitMode;
        node.episodeCountMode = node.episodeCountMode || "auto";
      }
      const { bkNode, sNode, bNode, dNode } = getGraphNovelNodes();
      const bookHist = res.book?.history || {};
      const hydratedBible = await resolveRealBibleForBook(newBookId, newTitle, bookHist);
      const inheritedStyle = String(hydratedBible?.style || bookHist.style || "").trim();
      const bibleMismatched = Boolean(
        bNode && (
          switchedBook
          || isDemoSampleBibleData(bNode)
          || String(bNode.novelTitle || "").trim() !== String(newTitle || "").trim()
        )
      );
      const bookTarget = node.type === "novel_book" ? node : bkNode;
      if (bookTarget) {
        if (switchedBook) {
          bookTarget.selectedSegments = [];
          bookTarget.multiStartSeg = -1;
          bookTarget.multiEndSeg = -1;
        }
        bookTarget.projectId = bookHist.projectId || "";
        bookTarget.eraSpec = hydratedBible?.eraSpec || bookHist.eraSpec || "";
        bookTarget.style = inheritedStyle;
        bookTarget.styleUserPicked = Boolean(inheritedStyle);
      }
      if (sNode && (switchedBook || bibleMismatched)) {
        sNode.projectId = bookHist.projectId || "";
        sNode.episodes = [];
        sNode.userClearedEpisodes = false;
        sNode.aiPacingReason = "";
        sNode.aiStoryCore = "";
        sNode.lastAnalyzedTextSig = "";
        sNode.previousContext = "";
        sNode.incrementalBible = Boolean(hydratedBible);
      }
      if (dNode && switchedBook) {
        dNode.batchId = "";
        state.activeBatchId = "";
        if (!inheritedStyle) {
          dNode.style1 = "";
          dNode.styleUserPicked = false;
        }
      }
      if (bNode && bibleMismatched) {
        applyBookBibleHydration(bNode, newTitle, hydratedBible, {
          projectId: bookHist.projectId || "",
          eraSpec: bookHist.eraSpec || "",
          narrativePov: bookHist.narrativePov || "",
          chapterText: String(res.initialSlice?.text || ""),
          overrideStyle: inheritedStyle,
        });
      }
      if (inheritedStyle && (bNode || dNode)) {
        applyCanonicalNovelStyle(bNode, inheritedStyle, { userPicked: true, dirNode: dNode });
      }
      applySliceResultToSourceNode(node, res.book, res.initialSlice);
      let loadedImportProj = null;
      if (bookHist.projectId) {
        loadedImportProj = await loadProjectDetail(bookHist.projectId, { force: true });
      }
      const restoredImportWork = loadedImportProj
        ? hydratePersistedChapterWorkFromProject(bookTarget || node, sNode, bNode, dNode, loadedImportProj, { force: true, sliceText: String(res.initialSlice?.text || "") })
        : null;
      if (bookTarget) syncBookNodeDownstream(bookTarget, sNode, bNode);
      recordEdit(true);
      toast(restoredImportWork?.restoredEps > 0
        ? `已导入《${newTitle}》，已自动恢复已存拆解分集（${restoredImportWork.restoredEps} 集）与本书设定，无需重复拆解`
        : (hydratedBible
            ? `已导入《${newTitle}》（全书 ${formatRuneCount(res.book?.totalRunes)}），下游角色设定已同步为本书设定`
            : `已导入《${newTitle}》（全书 ${formatRuneCount(res.book?.totalRunes)}），已清空旧书设定，可点「🎭 角色与定妆工作台」或「AI 拆解」`));
      return true;
    } catch (e) {
      toast(e?.message || "导入小说文件失败");
      return false;
    } finally {
      importingBookIds.delete(node.id);
      if (activeSourceStudio && activeSourceStudio.nodeId === node.id) activeSourceStudio.paintAll();
      else renderWorkspace();
    }
  }

  async function runNovelAnalyze(node, { modelRefOverride = "" } = {}) {
    if (!String(node.novelText || "").trim() && !node.bookId) {
      toast("请先粘贴小说原文或点击「📂 导入小说」");
      return false;
    }
    if (analyzingIds.has(node.id)) return false;
    analyzingIds.add(node.id);
    if (activeSourceStudio && activeSourceStudio.nodeId === node.id) activeSourceStudio.paintAll();
    else renderWorkspace();

    const isEpAuto = node.splitMode === "episodes" && node.episodeCountMode !== "custom";
    const isImgAuto = node.imageCountMode !== "custom";
    const curTextSig = computeNovelTextSig(node.novelText);
    const existingEps = Array.isArray(node.episodes) ? node.episodes : [];
    const shouldAppend = existingEps.length > 0 && (
      node.episodeWriteMode === "append"
      || (node.episodeWriteMode !== "replace" && Boolean(node.lastAnalyzedTextSig) && node.lastAnalyzedTextSig !== curTextSig)
    );

    try {
      const bNode = findConnectedNode(node.id, "novel_bible");
      const activePid = String(node.projectId || bNode?.projectId || "").trim();
      const hasLockedBible = countBibleLockedRefs(bNode) > 0 || hasConfiguredVoicesOnBibleNode(bNode) || (bNode?.characters?.length > 0 && Boolean(node.bookId));
      const effectiveIncremental = Boolean(node.incrementalBible || shouldAppend || (hasLockedBible && node.incrementalBible !== false));
      if (effectiveIncremental && !node.incrementalBible) {
        node.incrementalBible = true;
      }
      // Always pass local existingBible when bNode has characters/voices/refs so Vault also merges latest local voice edits (#355)!
      const existingBible = (bNode && (effectiveIncremental || hasConfiguredVoicesOnBibleNode(bNode))) ? buildNovelBibleFromNode(bNode, node) : null;
      const effectivePrevCtx = String(node.previousContext || "").trim()
        || (shouldAppend ? buildPreviousContextFromEpisodes(existingEps) : "");
      const segIdxForAnalyze = Number.isFinite(Number(node.sliceSegmentStart)) && Number(node.sliceSegmentStart) >= 0
        ? Number(node.sliceSegmentStart)
        : undefined;
      const res = await api("POST", "/api/canvas/novel/analyze", {
        projectId: activePid,
        eraSpec: bNode?.eraSpec || "",
        title: node.novelTitle || "",
        text: node.novelText,
        bookId: node.bookId || "",
        ...(segIdxForAnalyze !== undefined ? { segmentIndex: segIdxForAnalyze } : {}),
        startRune: node.sliceStartRune || 0,
        windowRunes: node.sliceWindowRunes || 12000,
        existingBible,
        incrementalBible: effectiveIncremental,
        splitMode: node.splitMode || "single",
        episodeCount: isEpAuto ? 0 : (node.episodeCount || 3),
        episodeCountAuto: isEpAuto,
        defaultImageCount: isImgAuto ? 0 : (node.defaultImageCount || 7),
        imageCountAuto: isImgAuto,
        narrativePov: node.narrativePov || "first_person",
        adaptStyle: node.adaptStyle === "faithful_immersive" ? "faithful_immersive" : "viral_hook",
        previousContext: effectivePrevCtx,
        direction: node.direction || "",
        modelRef: modelRefOverride || node.modelRef || modRes?.sceneModels?.canvas || modRes?.defaultTextModel || "",
      });
      if (res?.project?.id) {
        projectsById.set(res.project.id, res.project);
        node.projectId = res.project.id;
        if (bNode) bNode.projectId = res.project.id;
      }
      const establishedStyle = String(res?.project?.style || res?.project?.vault?.style || res?.bible?.style || "").trim();
      if (establishedStyle) {
        const dNode = findConnectedNode(node.id, "novel_director");
        if ((bNode && !bNode.styleUserPicked) || (!bNode && dNode && !dNode.styleUserPicked)) {
          applyCanonicalNovelStyle(bNode, establishedStyle, { userPicked: true, dirNode: dNode });
        }
      }
      if (res?.bible) {
        if (res.bible.title && !node.novelTitle) node.novelTitle = res.bible.title;
        if (bNode) {
          if (activePid || res?.project?.id) {
            // Two-tier Project Vault scoping: backend already merged into Vault and returned lean On-Stage Bible (#330, #331, #357)!
            applyScopedProjectBibleToNode(bNode, res.bible);
            bNode.chapterScopedTextSig = curTextSig;
          } else {
            if (res.bible.eraSpec && !bNode.eraSpec) bNode.eraSpec = res.bible.eraSpec;
            mergeAnalyzedBibleIntoNode(bNode, res.bible, effectiveIncremental);
            bNode.characters = (bNode.characters || []).map((c, idx) => normalizeNovelCharacterItem(c, idx));
            bNode.props = (bNode.props || []).map((p, idx) => normalizeNovelPropItem(p, idx));
            bNode.scenes = (bNode.scenes || []).map((s, idx) => normalizeNovelSceneItem(s, idx));
          }
          if (effectiveIncremental && bNode.presetId && bNode.presetId !== CUSTOM_BIBLE_ID && !String(bNode.presetId).startsWith("preset_")) {
            void syncBibleToLibrary(bNode, { silent: true });
          }
        }
      }
      const srcTag = detectEpisodeSourceLabel(node);
      let addedCount = 0;
      if (Array.isArray(res?.episodes) && res.episodes.length) {
        const mapped = res.episodes.map((ep, i) => ({
          id: ep.id || shortId("tp"),
          index: i,
          topic: ep.topic || "",
          sourceLabel: srcTag,
          openingHook: ep.openingHook || "",
          angle: ep.angle || "",
          sourceExcerpt: ep.sourceExcerpt || "",
          payoff: ep.payoff || "",
          cliffhanger: ep.cliffhanger || "",
          suspense: ep.suspense || "",
          imageCount: clampInt(ep.imageCount, 1, 20, node.defaultImageCount || 8),
          enabled: true,
          status: "pending",
        }));
        addedCount = mapped.length;
        if (shouldAppend) {
          node.episodes = [...existingEps, ...mapped].map((ep, idx) => ({ ...ep, index: idx }));
        } else {
          node.episodes = mapped;
        }
      }
      node.lastAnalyzedTextSig = curTextSig;
      node.userClearedEpisodes = false;
      node.aiPacingReason = String(res?.pacingReason || "").trim();
      node.aiStoryCore = String(res?.storyCore || "").trim();
      if (res?.recommendedStyle) {
        const dNode = findConnectedNode(node.id, "novel_director");
        if (bNode && !bNode.styleUserPicked) {
          applyCanonicalNovelStyle(bNode, res.recommendedStyle, { userPicked: false, dirNode: dNode });
        } else if (!bNode && dNode && !dNode.styleUserPicked) {
          dNode.style1 = res.recommendedStyle;
        }
      }
      recordEdit(true);
      if (typeof autoSaveExecutedCanvas === "function") {
        void autoSaveExecutedCanvas({ reason: "novel_analyze" }).then(() => {
          if (getActiveProjectId()) void syncCurrentChapterToProject({ silent: true });
        });
      } else if (getActiveProjectId()) {
        void syncCurrentChapterToProject({ silent: true });
      }
      const cCnt = bNode?.characters?.length || res?.bible?.characters?.length || 0;
      const pCnt = bNode?.props?.length || res?.bible?.props?.length || 0;
      const sCnt = bNode?.scenes?.length || res?.bible?.scenes?.length || 0;
      if (cCnt > 0) node.allowNoCharacters = false;
      if (Array.isArray(res?.warnings) && res.warnings.length > 0) {
        toast(res.warnings[0], { type: "warn", title: "角色拆解提示" });
      }
      toast(
        shouldAppend
          ? `已追加 ${addedCount} 集（保留前章 ${existingEps.length} 集，共 ${node.episodes.length} 集）；角色与场景设定增量合并至 ${cCnt} 人物 / ${pCnt} 道具 / ${sCnt} 场景`
          : `拆解完成：共 ${cCnt} 人物 / ${pCnt} 道具 / ${sCnt} 场景，生成 ${node.episodes.length} 集推文大纲`
      );
      return true;
    } catch (e) {
      toast(e?.message || "AI 拆解小说失败", { type: "error", title: "AI 拆解当前选段失败" });
      return false;
    } finally {
      analyzingIds.delete(node.id);
      if (activeSourceStudio && activeSourceStudio.nodeId === node.id) activeSourceStudio.paintAll();
      else renderWorkspace();
    }
  }

  function closeSourceStudio() {
    if (activeSourceStudio && typeof activeSourceStudio.close === "function") {
      activeSourceStudio.close();
    }
  }

  function openSourceReviewStudio(node, { focusEpId = "" } = {}) {
    if (!node) return;
    if (xhsBatch && typeof xhsBatch.closeReviewStudio === "function") {
      xhsBatch.closeReviewStudio();
    }
    if (activeBibleStudio && typeof activeBibleStudio.close === "function") {
      activeBibleStudio.close();
    }
    if (activeSourceStudio) {
      if (activeSourceStudio.nodeId === node.id) {
        if (focusEpId) activeSourceStudio.focusEpisode(focusEpId);
        else activeSourceStudio.paintAll();
        return;
      }
      activeSourceStudio.close();
    }

    let highlightedEpId = focusEpId || "";
    let closed = false;
    let appendingNextChapter = false;
    const appendUndoStack = [];

    const overlay = el("div", {
      class: "xhs-studio-overlay",
      role: "dialog",
      "aria-modal": "true",
      "aria-label": "小说原作与分集全屏审稿台",
    });

    const headerEl = el("header", { class: "xhs-studio-header" });
    const sourcePaneEl = el("section", { class: "pc-novel-source-pane" });
    const epHeadEl = el("div", { class: "xhs-studio-main-head" });
    const epScrollEl = el("div", { class: "xhs-studio-main-scroll" });
    const epPaneEl = el("main", { class: "pc-novel-ep-pane" }, epHeadEl, epScrollEl);
    const bodyEl = el("div", { class: "pc-novel-source-studio-body" }, sourcePaneEl, epPaneEl);

    const hiddenFileIn = el("input", { type: "file", accept: ".txt,.md,.markdown", hidden: true });
    hiddenFileIn.addEventListener("change", async () => {
      const f = hiddenFileIn.files?.[0];
      hiddenFileIn.value = "";
      if (f) await importNovelFileIntoNode(node, f);
    });

    appendNodes(overlay, headerEl, bodyEl, hiddenFileIn);

    const paintHeader = () => {
      clear(headerEl);
      const isAnalyzing = analyzingIds.has(node.id);
      const isImporting = importingBookIds.has(node.id);
      const eps = Array.isArray(node.episodes) ? node.episodes : [];
      const enabledEps = eps.filter((x) => x.enabled !== false);
      const totalImgs = enabledEps.reduce((sum, x) => sum + (Number(x.imageCount) || 7), 0);

      const titleIn = el("input", {
        class: "input",
        type: "text",
        value: node.novelTitle || "",
        placeholder: "书名 / 企划名",
        style: { width: "180px", fontWeight: "700", padding: "4px 9px", fontSize: "13.5px" },
      });
      titleIn.addEventListener("input", () => {
        node.novelTitle = titleIn.value.trim();
        const bNode = findConnectedNode(node.id, "novel_bible");
        if (bNode && !bNode.novelTitle) bNode.novelTitle = node.novelTitle;
        recordEdit(false);
      });

      const leftGroup = el("div", { class: "xhs-studio-head-left" },
        el("button", { type: "button", class: "btn btn-sm", onClick: () => close() }, "← 返回画布"),
        el("strong", { class: "xhs-studio-title" }, "📖 小说原作与分集审稿台"),
        titleIn,
        el("span", { class: "badge mono", "data-source-rune-stat": "1" }, formatNovelCharCount(node.novelText)),
        node.bookId ? el("span", { class: "badge badge-accent mono" }, `📚 全书 ${formatRuneCount(node.bookTotalRunes)}`) : null,
        el("span", { class: "muted mono xhs-studio-stat-pill" }, `分集 ${enabledEps.length}/${eps.length} · 预计 ${totalImgs} 张图`)
      );

      const hasPrev = hasPrevSliceAvailable(node);
      const hasMoreNext = Boolean(node.bookId && node.bookTotalRunes > 0 && node.sliceEndRune < node.bookTotalRunes);
      const rightGroup = el("div", { class: "xhs-studio-head-right" },
        el("button", {
          type: "button",
          class: "btn btn-sm",
          disabled: isImporting,
          onClick: () => hiddenFileIn.click(),
        }, isImporting ? "⏳ 索引中…" : "📂 导入小说"),
        node.bookId ? el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => openBookNavigatorModal(node, () => paintAll()),
        }, "🔍 选段 / 搜名场面") : null,
        hasPrev ? el("button", {
          type: "button",
          class: "btn btn-sm",
          title: "切回上一章/上一段原文并同步恢复该章下游结果 (#360, #363)",
          onClick: async () => {
            try {
              const prevReq = buildPrevSliceRequestPayload(node, node.sliceStartRune, node.sliceWindowRunes || 12000);
              const res = await api("POST", `/api/canvas/novel/books/${encodeURIComponent(node.bookId)}/slice`, prevReq);
              await switchChapterSliceAndHydrateNodes(node, res, { toastPrefix: "已切回上一章" });
              paintAll();
            } catch (e) {
              toast(e?.message || "切回上一段失败");
            }
          },
        }, "⏮ 上一章") : null,
        hasMoreNext ? el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: async () => {
            try {
              const nextReq = buildNextSliceRequestPayload(node, node.sliceEndRune, node.sliceWindowRunes || 12000);
              const res = await api("POST", `/api/canvas/novel/books/${encodeURIComponent(node.bookId)}/slice`, nextReq);
              await switchChapterSliceAndHydrateNodes(node, res, { toastPrefix: "已切入下一章" });
              paintAll();
            } catch (e) {
              toast(e?.message || "切入下一段失败");
            }
          },
        }, "⏭ 接力下一段") : null,
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          disabled: isAnalyzing,
          onClick: () => { void runNovelAnalyze(node); },
        }, isAnalyzing ? "✨ 正在拆解设定与分集…" : "✨ AI 拆解当前选段"),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          title: "保存并回到画布 (Ctrl/Cmd+S)",
          onClick: () => close(),
        }, "✅ 完成并返回")
      );
      appendNodes(headerEl, leftGroup, rightGroup);
    };

    const paintSourcePane = () => {
      clear(sourcePaneEl);
      const isAnalyzing = analyzingIds.has(node.id);

      const splitVal = getSplitSelectValue(node);
      const splitSel = el("select", { class: "select select-sm", style: { flex: "1", minWidth: "160px" } },
        el("option", { value: "episodes_auto", selected: splitVal === "episodes_auto" }, "✨ AI 推荐段数（按剧情连贯自适应）"),
        el("option", { value: "episodes_custom", selected: splitVal === "episodes_custom" }, "多集拆解 · 自填段数"),
        el("option", { value: "single", selected: splitVal === "single" }, "单篇高能精华（1 篇）")
      );
      splitSel.addEventListener("change", () => {
        applySplitSelectValue(node, splitSel.value);
        recordEdit(false);
        paintSourcePane();
      });

      const epCntIn = el("input", {
        class: "input",
        type: "number",
        min: "2",
        max: "15",
        value: String(node.episodeCount || 3),
        style: { width: "66px", padding: "4px 6px" },
        title: "自填拆解集数（2~15 集）",
      });
      epCntIn.addEventListener("change", () => {
        node.episodeCount = clampInt(epCntIn.value, 2, 15, 3);
        epCntIn.value = String(node.episodeCount);
        recordEdit(false);
      });

      const imgModeSel = el("select", { class: "select select-sm", style: { flex: "1", minWidth: "150px" } },
        el("option", { value: "auto", selected: node.imageCountMode !== "custom" }, "✨ 每集张数 · AI 推荐"),
        el("option", { value: "custom", selected: node.imageCountMode === "custom" }, "每集张数 · 自填")
      );
      imgModeSel.addEventListener("change", () => {
        node.imageCountMode = imgModeSel.value === "custom" ? "custom" : "auto";
        recordEdit(false);
        paintSourcePane();
      });

      const imgCntIn = el("input", {
        class: "input",
        type: "number",
        min: "1",
        max: "20",
        value: String(node.defaultImageCount || 7),
        style: { width: "64px", padding: "4px 6px" },
        title: "自填每集图片张数（1~20 张）",
      });
      imgCntIn.addEventListener("change", () => {
        node.defaultImageCount = clampInt(imgCntIn.value, 1, 20, 8);
        imgCntIn.value = String(node.defaultImageCount);
        recordEdit(false);
      });

      const povSel = el("select", { class: "select select-sm", style: { flex: "1" } },
        ...NOVEL_POV_OPTIONS.map(([val, lbl]) => el("option", { value: val, selected: (node.narrativePov || "first_person") === val }, lbl))
      );
      povSel.addEventListener("change", () => {
        node.narrativePov = povSel.value;
        const bNode = findConnectedNode(node.id, "novel_bible");
        if (bNode) bNode.narrativePov = node.narrativePov;
        recordEdit(false);
      });

      const adaptStyleSel = el("select", { class: "select select-sm", style: { flex: "1" }, title: "选择推文改编节奏风格" },
        ...NOVEL_ADAPT_STYLE_OPTIONS.map(([val, lbl]) => el("option", { value: val, selected: (node.adaptStyle || "viral_hook") === val }, lbl))
      );
      adaptStyleSel.addEventListener("change", () => {
        node.adaptStyle = adaptStyleSel.value;
        recordEdit(false);
      });

      const modelPicker = createTextModelPicker(
        modRes,
        node.modelRef || state.assistantModelRef || readModelPref("canvas", "text") || modRes?.sceneModels?.canvas || modRes?.defaultTextModel || "",
        "canvas",
        (val) => {
          node.modelRef = val;
          state.assistantModelRef = val;
          writeModelPref("canvas", "text", val);
          recordEdit(false);
        }
      );
      modelPicker.el.style.flex = "1";

      const dirIn = el("input", {
        class: "input",
        type: "text",
        value: node.direction || "",
        placeholder: "可选：改编重点或侧重（如：突出主角反杀名场面、保留原著经典台词）…",
        style: { fontSize: "12.5px" },
      });
      dirIn.addEventListener("input", () => {
        node.direction = dirIn.value;
        recordEdit(false);
      });

      const incChk = el("input", {
        type: "checkbox",
        checked: Boolean(node.incrementalBible),
        onChange: () => {
          node.incrementalBible = incChk.checked;
          recordEdit(false);
        },
      });

      const writeModeSel = el("select", {
        class: "select select-sm",
        style: { flex: "1" },
        title: "已有分集时，再次点 AI 拆解是保留前章追加，还是覆盖重拆",
      },
        el("option", { value: "auto", selected: (node.episodeWriteMode || "auto") === "auto" }, "✨ 智能（新章自动追加 / 同章覆盖重拆）"),
        el("option", { value: "append", selected: node.episodeWriteMode === "append" }, "＋ 始终追加到现有分集后（保留前章）"),
        el("option", { value: "replace", selected: node.episodeWriteMode === "replace" }, "↻ 覆盖重拆当前分集")
      );
      writeModeSel.addEventListener("change", () => {
        node.episodeWriteMode = writeModeSel.value;
        recordEdit(false);
      });

      let prevCtxBox = null;
      if (node.previousContext) {
        const prevTa = el("textarea", {
          class: "textarea",
          rows: "2",
          style: { fontSize: "11.5px", lineHeight: "1.5", minHeight: "48px" },
          placeholder: "上一章结尾状态与悬念（将自动喂给 AI 衔接本章开头）…",
        });
        prevTa.value = node.previousContext;
        prevTa.addEventListener("input", () => {
          node.previousContext = prevTa.value;
          recordEdit(false);
        });
        prevCtxBox = el("div", { class: "col", style: { gap: "4px", padding: "7px 8px", borderRadius: "8px", background: "rgba(181, 83, 47, 0.06)", border: "1px solid rgba(181, 83, 47, 0.22)" } },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
            el("span", { style: { fontSize: "11.5px", fontWeight: "600", color: "var(--accent)" } }, "🔗 前情承接（已自动带入上章结尾）"),
            el("button", {
              type: "button",
              class: "pc-link-btn",
              onClick: () => {
                node.previousContext = "";
                recordEdit(false);
                paintSourcePane();
              },
            }, "清空")
          ),
          prevTa
        );
      }

      const strategyBox = el("div", { class: "pc-novel-source-strategy" },
        el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
          el("span", { class: "muted", style: { fontSize: "11.5px", whiteSpace: "nowrap" } }, "拆解段数"),
          splitSel,
          splitVal === "episodes_custom" ? epCntIn : null,
          splitVal === "episodes_custom" ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, "集") : null
        ),
        el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
          el("span", { class: "muted", style: { fontSize: "11.5px", whiteSpace: "nowrap" } }, "每集张数"),
          imgModeSel,
          node.imageCountMode === "custom" ? imgCntIn : null,
          node.imageCountMode === "custom" ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, "张") : null
        ),
        el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
          el("span", { class: "muted", style: { fontSize: "11.5px", whiteSpace: "nowrap" } }, "改编节奏"),
          adaptStyleSel
        ),
        (Array.isArray(node.episodes) && node.episodes.length > 0) ? el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
          el("span", { class: "muted", style: { fontSize: "11.5px", whiteSpace: "nowrap" } }, "分集写入"),
          writeModeSel
        ) : null,
        el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
          povSel,
          modelPicker.el
        ),
        dirIn,
        prevCtxBox,
        el("label", { class: "row muted", style: { gap: "5px", alignItems: "center", fontSize: "11.5px", cursor: "pointer" } },
          incChk,
          el("span", null, "🔒 连载增量合并角色设定（保留老角色外貌与全部定妆图，仅追加新出场角色/道具/场景）")
        ),
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          style: { width: "100%", marginTop: "2px" },
          disabled: isAnalyzing,
          onClick: () => { void runNovelAnalyze(node, { modelRefOverride: modelPicker.value || "" }); },
        }, isAnalyzing ? "✨ 正在拆解人物/道具/场景与分集…" : "✨ AI 拆解当前选段（提取角色设定 + 分集）")
      );

      const novelTa = el("textarea", {
        class: "textarea pc-novel-source-ta",
        placeholder: "粘贴当前要拆解的小说原文（超过 1.8 万字粘贴或点击右上「📂 导入小说」将自动转为高速全本书源索引，零卡顿选段与全文检索）…",
      });
      novelTa.value = node.novelText || "";
      novelTa.addEventListener("input", () => {
        node.novelText = novelTa.value;
        const badge = headerEl.querySelector("[data-source-rune-stat]");
        if (badge) badge.textContent = formatNovelCharCount(node.novelText);
        recordEdit(false);
      });
      novelTa.addEventListener("change", async () => {
        if ([...node.novelText].length > LARGE_NOVEL_THRESHOLD_RUNES && !node.bookId) {
          try {
            const imp = await api("POST", "/api/canvas/novel/books/import", {
              title: node.novelTitle || "长篇小说",
              text: node.novelText,
              windowRunes: node.sliceWindowRunes || 12000,
            });
            applySliceResultToSourceNode(node, imp.book, imp.initialSlice);
            recordEdit(false);
            paintAll();
            toast(`检测到超长文本（${formatRuneCount(imp.book?.totalRunes)}），已自动建索引并截取黄金开篇`);
          } catch {}
        }
      });

      const subBar = el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", flexShrink: "0" } },
        el("strong", { style: { fontSize: "13px" } }, node.bookId ? `📄 当前截取选段原文（${node.sliceLabel || "已挂载全本"}）` : "📄 小说原文审阅与微调"),
        el("button", {
          type: "button",
          class: "pc-link-btn",
          onClick: async () => toast((await copyText(node.novelText || "")) ? "已复制当前选段原文" : "复制失败"),
        }, "📋 复制原文")
      );

      // Footer bar directly below the reading textarea: one-click "＋ 追加一章" + "↩ 撤回追加" (#347)
      let taFooterBar = null;
      const effectiveBookId = String(node.bookId || findLinkedUpstreamBookNode(node)?.bookId || "").trim();
      if (effectiveBookId) {
        const upBk = findLinkedUpstreamBookNode(node);
        const totalSegs = Number(node.bookSegmentCount || upBk?.bookSegmentCount || 0);
        const totalRunes = Number(node.bookTotalRunes || upBk?.bookTotalRunes || 0);
        const rawStartSeg = Number.isFinite(Number(node.sliceSegmentStart)) && Number(node.sliceSegmentStart) >= 0
          ? Number(node.sliceSegmentStart)
          : (Number.isFinite(Number(upBk?.sliceSegmentStart)) && Number(upBk?.sliceSegmentStart) >= 0 ? Number(upBk.sliceSegmentStart) : -1);
        const rawEndSeg = Number.isFinite(Number(node.sliceSegmentEnd)) && Number(node.sliceSegmentEnd) >= 0
          ? Number(node.sliceSegmentEnd)
          : (Number.isFinite(Number(upBk?.sliceSegmentEnd)) && Number(upBk?.sliceSegmentEnd) >= 0 ? Number(upBk.sliceSegmentEnd) : rawStartSeg);
        const isChapterBook = (node.bookStructureKind || upBk?.bookStructureKind) !== "unstructured_blocks";
        const hasMoreToAppend = rawEndSeg >= 0
          ? (totalSegs <= 0 || rawEndSeg + 1 < totalSegs)
          : (totalRunes > 0 && Number(node.sliceEndRune || upBk?.sliceEndRune || 0) < totalRunes);

        const appendNextOne = async () => {
          if (appendingNextChapter || !hasMoreToAppend) return;
          const curLen = [...String(node.novelText || "")].length;
          if (curLen >= 38000) {
            toast("当前原文已接近单次拆解推荐上限（约 4 万字），建议先拆解当前选段后再续做后续章节");
            return;
          }
          appendingNextChapter = true;
          paintSourcePane();
          try {
            const reqPayload = rawEndSeg >= 0
              ? { mode: "segments", segmentStart: rawEndSeg + 1, segmentEnd: rawEndSeg + 1 }
              : { mode: "char_window", startRune: Number(node.sliceEndRune || upBk?.sliceEndRune || 0), windowRunes: 3500 };
            const nextRes = await api("POST", `/api/canvas/novel/books/${encodeURIComponent(effectiveBookId)}/slice`, reqPayload);
            const nextText = String(nextRes?.text || "").trim();
            if (!nextText) {
              toast("后续已无更多正文可追加");
              return;
            }
            appendUndoStack.push({
              novelText: String(node.novelText || ""),
              sliceMode: String(node.sliceMode || ""),
              sliceSegmentStart: rawStartSeg,
              sliceSegmentEnd: rawEndSeg,
              sliceEndRune: Number(node.sliceEndRune || 0),
              sliceLabel: String(node.sliceLabel || ""),
            });

            const existingText = String(node.novelText || "").trimEnd();
            const mergedText = existingText ? `${existingText}\n\n${nextText}` : nextText;
            const mergedRunes = [...mergedText].length;
            const nextSegStart = rawStartSeg >= 0 ? rawStartSeg : (Number.isFinite(Number(nextRes.segmentStart)) ? Number(nextRes.segmentStart) : -1);
            const nextSegEnd = Number.isFinite(Number(nextRes.segmentEnd)) && Number(nextRes.segmentEnd) >= 0 ? Number(nextRes.segmentEnd) : (rawEndSeg >= 0 ? rawEndSeg + 1 : -1);
            const startHead = String(node.sliceLabel || "").split("（")[0].split("~")[0].trim();
            const endHead = String(nextRes.label || "").split("（")[0].trim();
            let nextLabel = "";
            if (nextSegStart >= 0 && nextSegEnd > nextSegStart && startHead && endHead) {
              const unit = isChapterBook ? "章" : "段";
              nextLabel = `${startHead} ~ ${endHead}（共 ${nextSegEnd - nextSegStart + 1} ${unit} · ${mergedRunes} 字）`;
            } else if (startHead && endHead && startHead !== endHead) {
              nextLabel = `${startHead} ~ ${endHead}（共 ${mergedRunes} 字）`;
            } else {
              nextLabel = `${endHead || startHead || "合并选段"}（共 ${mergedRunes} 字）`;
            }

            node.novelText = mergedText;
            const syncTargets = upBk ? [node, upBk] : [node];
            syncTargets.forEach((t) => {
              if (nextRes.sliceMode) t.sliceMode = String(nextRes.sliceMode);
              if (nextSegStart >= 0) t.sliceSegmentStart = nextSegStart;
              if (nextSegEnd >= 0) t.sliceSegmentEnd = nextSegEnd;
              if (Number(nextRes.endRune || 0) > 0) t.sliceEndRune = Number(nextRes.endRune);
              t.sliceLabel = nextLabel;
            });

            recordEdit(false);
            paintAll();
            requestAnimationFrame(() => {
              const taEl = sourcePaneEl.querySelector(".pc-novel-source-ta");
              if (taEl) taEl.scrollTop = taEl.scrollHeight;
            });
            pulseAnchor();
          } catch (e) {
            toast(e?.message || "追加下一章失败");
          } finally {
            appendingNextChapter = false;
            if (!closed) paintSourcePane();
          }
        };

        const undoLastAppend = () => {
          const prev = appendUndoStack.pop();
          if (!prev) return;
          node.novelText = prev.novelText;
          const syncTargets = upBk ? [node, upBk] : [node];
          syncTargets.forEach((t) => {
            t.sliceMode = prev.sliceMode;
            t.sliceSegmentStart = prev.sliceSegmentStart;
            t.sliceSegmentEnd = prev.sliceSegmentEnd;
            t.sliceEndRune = prev.sliceEndRune;
            t.sliceLabel = prev.sliceLabel;
          });
          recordEdit(false);
          paintAll();
          pulseAnchor(null, "muted");
        };

        const spanCount = (rawStartSeg >= 0 && rawEndSeg >= rawStartSeg) ? (rawEndSeg - rawStartSeg + 1) : 1;
        const unitLabel = isChapterBook ? "章" : "段";
        taFooterBar = el("div", {
          class: "row",
          style: {
            justifyContent: "space-between",
            alignItems: "center",
            gap: "8px",
            flexWrap: "wrap",
            flexShrink: "0",
            paddingTop: "4px",
          },
        },
          el("span", { class: "muted mono", style: { fontSize: "11.5px" } },
            `当前已载入 ${spanCount} ${unitLabel} · ${formatNovelCharCount(node.novelText)}${!hasMoreToAppend ? "（已至全书末尾）" : ""}`
          ),
          el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
            appendUndoStack.length > 0 ? el("button", {
              type: "button",
              class: "btn btn-sm",
              disabled: appendingNextChapter,
              title: "撤回最近一次追加进来的章节，恢复追加前正文",
              onClick: undoLastAppend,
            }, `↩ 撤回追加 (${appendUndoStack.length})`) : null,
            el("button", {
              type: "button",
              class: "btn btn-sm" + (hasMoreToAppend ? " btn-primary" : ""),
              disabled: appendingNextChapter || !hasMoreToAppend,
              title: hasMoreToAppend
                ? "把紧邻的下一章正文无缝追加到文本框末尾（保留已有编辑，方便合章拆解或补全误切）"
                : "已经到达全书最后一章",
              onClick: () => { void appendNextOne(); },
            }, appendingNextChapter ? "⏳ 正在追加…" : (isChapterBook ? "＋ 追加一章" : "＋ 追加下一段"))
          )
        );
      }

      appendNodes(sourcePaneEl, strategyBox, subBar, novelTa, taFooterBar);
    };

    const paintEpisodesPane = () => {
      clear(epHeadEl);
      clear(epScrollEl);

      const eps = Array.isArray(node.episodes) ? node.episodes : [];
      const enabledCount = eps.filter((x) => x.enabled !== false).length;
      const totalImgs = eps.filter((x) => x.enabled !== false).reduce((sum, x) => sum + (Number(x.imageCount) || 7), 0);
      const isAnalyzing = analyzingIds.has(node.id);

      appendNodes(epHeadEl,
        el("div", { class: "col", style: { gap: "4px", flex: "1", minWidth: "0" } },
          el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
            el("h2", { class: "xhs-studio-topic-heading" }, `📋 分集大纲审校（已启用 ${enabledCount}/${eps.length} 集 · 合计 ${totalImgs} 张）`)
          ),
          node.aiStoryCore
            ? el("div", { class: "pc-novel-pacing-note", style: { background: "rgba(181, 83, 47, 0.08)", borderColor: "rgba(181, 83, 47, 0.24)" } }, `💡 故事核与信息差：${node.aiStoryCore}`)
            : null,
          node.aiPacingReason
            ? el("div", { class: "pc-novel-pacing-note" }, `✨ AI 推荐说明：${node.aiPacingReason}`)
            : (!node.aiStoryCore ? el("span", { class: "muted", style: { fontSize: "12px" } }, "每集大纲将直接送入右侧「角色与场景设定 + 分镜审稿与出图」生成分镜，可在此逐集精修开场钩子、因果细纲、阶段兑现与断章悬念。") : null)
        ),
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } },
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            disabled: isAnalyzing,
            title: "按左侧当前原文与段数/张数配置，由 AI 拆解提取角色场景设定与逐集大纲",
            onClick: () => { void runNovelAnalyze(node); },
          }, isAnalyzing ? "✨ 拆解中…" : (eps.length ? "✨ AI 拆解" : "✨ AI 拆解")),
          eps.length ? el("button", {
            type: "button",
            class: "btn btn-sm",
            title: "保留当前章分段与角色定妆图，继续做下一章（支持另开续章画布或同画布追加）",
            onClick: () => openContinueNextChapterModal(node),
          }, "📖 续做下一章") : null,
          eps.length ? el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => {
              const allOn = eps.every((x) => x.enabled !== false);
              eps.forEach((x) => { x.enabled = !allOn; });
              recordEdit(false);
              paintHeader();
              paintEpisodesPane();
            },
          }, eps.every((x) => x.enabled !== false) ? "全部停用" : "全部启用") : null,
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => {
              const newEp = {
                id: shortId("tp"),
                index: eps.length,
                topic: `第 ${eps.length + 1} 集：新增高能剧情`,
                openingHook: "",
                angle: "",
                sourceExcerpt: "",
                payoff: "",
                cliffhanger: "",
                suspense: "",
                imageCount: node.defaultImageCount || 7,
                enabled: true,
                status: "pending",
              };
              node.episodes = [...eps, newEp];
              highlightedEpId = newEp.id;
              recordEdit(false);
              paintHeader();
              paintEpisodesPane();
              requestAnimationFrame(() => {
                const elCard = epScrollEl.querySelector(`[data-novel-ep-id="${newEp.id}"]`);
                if (elCard) elCard.scrollIntoView({ behavior: "smooth", block: "center" });
              });
            },
          }, "＋ 新增一集")
        )
      );

      if (!eps.length) {
        epScrollEl.appendChild(el("div", { class: "xhs-studio-empty" },
          el("strong", { style: { fontSize: "15px" } }, isAnalyzing ? "✨ AI 正在分析原文提取设定与分集…" : "尚未拆解推文分集"),
          el("p", { class: "muted", style: { margin: "6px 0 14px", maxWidth: "460px", lineHeight: "1.6" } },
            "在左侧选择「✨ AI 推荐段数」与「✨ AI 推荐张数」（或手动填写），点击右上「✨ AI 拆解当前选段」，即可一次生成人物/道具/场景设定与逐集爆款大纲。"
          ),
          el("button", {
            type: "button",
            class: "btn btn-primary",
            disabled: isAnalyzing,
            onClick: () => { void runNovelAnalyze(node); },
          }, isAnalyzing ? "✨ 拆解中…" : "✨ 立即 AI 拆解")
        ));
        return;
      }

      const cardsWrap = el("div", { class: "col", style: { gap: "12px" } });
      eps.forEach((ep, idx) => {
        const chk = el("input", {
          type: "checkbox",
          checked: ep.enabled !== false,
          title: "勾选后本集将送入导演台出图",
          onChange: () => {
            ep.enabled = chk.checked;
            recordEdit(false);
            paintHeader();
            paintEpisodesPane();
          },
        });
        const topicIn = el("input", {
          class: "input",
          type: "text",
          value: ep.topic || "",
          placeholder: "爆款悬念主标题（14~28字）",
          style: { flex: "1", fontWeight: "600", fontSize: "13.5px" },
        });
        topicIn.addEventListener("input", () => {
          ep.topic = topicIn.value;
          recordEdit(false);
        });

        const cntIn = el("input", {
          class: "input",
          type: "number",
          min: "1",
          max: "20",
          value: String(ep.imageCount || 7),
          style: { width: "62px", padding: "4px 6px" },
          title: "本集配图张数（1~20 张）",
        });
        cntIn.addEventListener("change", () => {
          ep.imageCount = clampInt(cntIn.value, 1, 20, node.defaultImageCount || 8);
          cntIn.value = String(ep.imageCount);
          recordEdit(false);
          paintHeader();
        });

        const openingHookIn = el("input", {
          class: "input",
          type: "text",
          value: ep.openingHook || "",
          placeholder: "首屏 3 秒具象开场钩子（反常画面 / 逼人处境 / 物证穿帮 / 点睛独白，将直接喂给第 1 页封面）…",
          style: { fontSize: "12.5px" },
        });
        openingHookIn.addEventListener("input", () => {
          ep.openingHook = openingHookIn.value;
          recordEdit(false);
        });

        const angleIn = el("input", {
          class: "input",
          type: "text",
          value: ep.angle || "",
          placeholder: "核心信息差 / 情绪冲突抓手（谁知情、谁误判、看点在哪）…",
          style: { fontSize: "12.5px" },
        });
        angleIn.addEventListener("input", () => {
          ep.angle = angleIn.value;
          recordEdit(false);
        });

        const excerptTa = el("textarea", {
          class: "textarea xhs-studio-theme-ta",
          rows: "4",
          style: { minHeight: "106px", fontSize: "13px", lineHeight: "1.65" },
          placeholder: "因果咬合的连贯情节细纲（因为→所以→但是→所以）：写清看得见的动作、物证变化与 1~2 句原著锋芒短台词…",
        });
        excerptTa.value = ep.sourceExcerpt || "";
        excerptTa.addEventListener("input", () => {
          ep.sourceExcerpt = excerptTa.value;
          recordEdit(false);
        });
        bindAutoGrowAssetTa(excerptTa, 106, 300);

        const payoffIn = el("input", {
          class: "input",
          type: "text",
          value: ep.payoff || "",
          placeholder: "本集砸实的具体阶段结果（先喂肉：救下谁 / 赢回哪口气 / 拿到什么筹码 / 关系挪到哪一步）…",
          style: { fontSize: "12.5px" },
        });
        payoffIn.addEventListener("input", () => {
          ep.payoff = payoffIn.value;
          recordEdit(false);
        });

        const cliffIn = el("input", {
          class: "input",
          type: "text",
          value: ep.cliffhanger || "",
          placeholder: "从结果自然长出的具象新险境或致命疑问（严禁“更大危机才刚开始”等万能空话）…",
          style: { fontSize: "12.5px" },
        });
        cliffIn.addEventListener("input", () => {
          ep.cliffhanger = cliffIn.value;
          recordEdit(false);
        });

        const suspenseIn = el("input", {
          class: "input",
          type: "text",
          value: ep.suspense || "",
          placeholder: "可选：留待后文回收的长线未解暗线/伏笔…",
          style: { fontSize: "12.5px" },
        });
        suspenseIn.addEventListener("input", () => {
          ep.suspense = suspenseIn.value;
          recordEdit(false);
        });

        const card = el("article", {
          class: "xhs-studio-slide-card pc-bible-studio-card"
            + (highlightedEpId === ep.id ? " is-highlighted" : "")
            + (ep.enabled === false ? " is-off" : ""),
          style: ep.enabled === false ? { opacity: "0.58" } : {},
          "data-novel-ep-id": ep.id,
        },
          el("div", { class: "xhs-studio-card-head" },
            el("div", { class: "row", style: { gap: "6px", alignItems: "center", flex: "1", minWidth: "200px" } },
              chk,
              el("span", { class: "pc-xhs-slide-num mono is-cover" }, `E${idx + 1}`),
              ep.sourceLabel ? el("span", { class: "badge", style: { fontSize: "10.5px", whiteSpace: "nowrap" }, title: `来源选段：${ep.sourceLabel}` }, ep.sourceLabel) : null,
              topicIn
            ),
            el("div", { class: "row", style: { gap: "4px", alignItems: "center" } },
              el("span", { class: "muted", style: { fontSize: "11.5px" } }, "张数"),
              cntIn,
              idx > 0 ? el("button", {
                type: "button",
                class: "icon-btn",
                title: "上移一集",
                onClick: () => {
                  [node.episodes[idx - 1], node.episodes[idx]] = [node.episodes[idx], node.episodes[idx - 1]];
                  node.episodes.forEach((x, k) => { x.index = k; });
                  recordEdit(false);
                  paintEpisodesPane();
                },
              }, "↑") : null,
              idx < eps.length - 1 ? el("button", {
                type: "button",
                class: "icon-btn",
                title: "下移一集",
                onClick: () => {
                  [node.episodes[idx], node.episodes[idx + 1]] = [node.episodes[idx + 1], node.episodes[idx]];
                  node.episodes.forEach((x, k) => { x.index = k; });
                  recordEdit(false);
                  paintEpisodesPane();
                },
              }, "↓") : null,
              eps.length > 1 ? el("button", {
                type: "button",
                class: "icon-btn",
                title: "删除本集",
                onClick: () => {
                  node.episodes.splice(idx, 1);
                  node.episodes.forEach((x, k) => { x.index = k; });
                  recordEdit(false);
                  paintHeader();
                  paintEpisodesPane();
                },
              }, "×") : null
            )
          ),
          el("label", { class: "pc-xhs-field" }, el("span", null, "🪝 开场钩子（首屏 3 秒抓人切入）"), openingHookIn),
          el("label", { class: "pc-xhs-field" }, el("span", null, "🎯 核心信息差与冲突抓手"), angleIn),
          el("label", { class: "pc-xhs-field" }, el("span", null, "📖 因果细纲与原著锋芒台词（写看得见的动作）"), excerptTa),
          el("label", { class: "pc-xhs-field" }, el("span", null, "🥩 本集阶段兑现（先喂肉）"), payoffIn),
          el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap" } },
            el("label", { class: "pc-xhs-field", style: { flex: "1.3", minWidth: "220px" } }, el("span", null, "⚡ 结尾断章钩子（由结果长出新悬念）"), cliffIn),
            el("label", { class: "pc-xhs-field", style: { flex: "1", minWidth: "180px" } }, el("span", null, "🧵 长线伏笔（可选）"), suspenseIn)
          )
        );
        cardsWrap.appendChild(card);
      });
      epScrollEl.appendChild(cardsWrap);
    };

    const paintAll = () => {
      paintHeader();
      paintSourcePane();
      paintEpisodesPane();
    };

    const unregSourceStudioSave = registerSaveShortcut({
      id: "canvas-novel-source-studio",
      element: overlay,
      priority: 30,
      onSave: () => {
        recordEdit(false);
        inkFeedback("已保存修改", { tone: "seal" });
      },
    });

    const onKeyDown = (e) => {
      if (e.key === "Escape") {
        if (document.querySelector(".modal-backdrop:not([hidden]), .lightbox-backdrop, .media-lightbox, .lb-backdrop")) return;
        e.preventDefault();
        close();
      }
    };

    const close = () => {
      if (closed) return;
      closed = true;
      unregSourceStudioSave();
      document.removeEventListener("keydown", onKeyDown);
      overlay.remove();
      activeSourceStudio = null;
      recordEdit(true);
    };

    activeSourceStudio = {
      nodeId: node.id,
      paintAll,
      focusEpisode: (epId) => {
        highlightedEpId = epId;
        paintEpisodesPane();
        requestAnimationFrame(() => {
          const elCard = epScrollEl.querySelector(`[data-novel-ep-id="${epId}"]`);
          if (elCard) elCard.scrollIntoView({ behavior: "smooth", block: "center" });
        });
      },
      close,
    };

    document.body.appendChild(overlay);
    document.addEventListener("keydown", onKeyDown);
    paintAll();
    if (highlightedEpId) {
      requestAnimationFrame(() => {
        const elCard = epScrollEl.querySelector(`[data-novel-ep-id="${highlightedEpId}"]`);
        if (elCard) elCard.scrollIntoView({ behavior: "smooth", block: "center" });
      });
    }
  }

  function spawnUpstreamBookNode(sourceNode) {
    if (!sourceNode || !state.graph) return null;
    const existing = findLinkedUpstreamBookNode(sourceNode) || (state.graph.nodes || []).find((n) => n.type === "novel_book");
    if (existing) {
      if (!(state.graph.edges || []).some((e) => e.from === existing.id && e.to === sourceNode.id)) {
        state.graph.edges = state.graph.edges || [];
        state.graph.edges.push({ id: shortId("edge"), from: existing.id, to: sourceNode.id });
      }
      syncBookNodeDownstream(existing, sourceNode);
      recordEdit(true);
      return existing;
    }
    const { bNode } = getGraphNovelNodes();
    const bk = normalizeNovelPromoNode({
      id: shortId("nbook"),
      type: "novel_book",
      title: "1. 小说导入与管理",
      x: Math.max(16, (sourceNode.x || 36) - 388),
      y: sourceNode.y || 52,
      projectId: sourceNode.projectId || bNode?.projectId || "",
      chapterId: sourceNode.chapterId || "",
      chapterSeq: sourceNode.chapterSeq || 1,
      novelTitle: sourceNode.novelTitle || bNode?.novelTitle || "",
      eraSpec: bNode?.eraSpec || "",
      bookId: sourceNode.bookId || "",
      bookTotalRunes: sourceNode.bookTotalRunes || 0,
      bookSegmentCount: sourceNode.bookSegmentCount || 0,
      bookStructureKind: sourceNode.bookStructureKind || "",
      sliceStartRune: sourceNode.sliceStartRune || 0,
      sliceEndRune: sourceNode.sliceEndRune || 0,
      sliceWindowRunes: sourceNode.sliceWindowRunes || 12000,
      sliceLabel: sourceNode.sliceLabel || "",
    }, catalog);
    if (sourceNode.title === "1. 小说原作与分集") sourceNode.title = "2. 本章原文与分集";
    state.graph.nodes.unshift(bk);
    state.graph.edges = state.graph.edges || [];
    state.graph.edges.push({ id: shortId("edge"), from: bk.id, to: sourceNode.id });
    recordEdit(true);
    pulseAnchor();
    return bk;
  }

  const NB_ICON_PATHS = {
    upload: '<path d="M10 13.5V4.5M6.5 7.8 10 4.3l3.5 3.5"/><path d="M4 13.5v1.8A1.2 1.2 0 0 0 5.2 16.5h9.6a1.2 1.2 0 0 0 1.2-1.2v-1.8"/>',
    library: '<path d="M4 4.5h3v11H4zM8.5 4.5h3v11h-3zM13 5l3.2 10.2-2.6.8L10.4 5.8z"/>',
    unlink: '<path d="M7.5 12.5 5.8 14.2a2.5 2.5 0 0 1-3.5-3.5L4 9M12.5 7.5l1.7-1.7a2.5 2.5 0 1 1 3.5 3.5L16 11M7.5 7.5l5 5"/>',
    edit: '<path d="M13.5 4.2 15.8 6.5 7.6 14.7 4.5 15.5l.8-3.1z"/>',
    search: '<circle cx="9" cy="9" r="5"/><path d="m13 13 3.2 3.2"/>',
    sparkles: '<path d="M10 3.2 11.4 7.6 15.8 9 11.4 10.4 10 14.8 8.6 10.4 4.2 9 8.6 7.6z"/><path d="M15.5 3.2v2.4M14.3 4.4h2.4"/>',
    refresh: '<path d="M15.8 10a5.8 5.8 0 1 1-1.5-3.9"/><path d="M15.8 4.2v2.6h-2.6"/>',
    film: '<rect x="3.5" y="4.5" width="13" height="11" rx="2"/><path d="M7 4.5v11M13 4.5v11M3.5 10h13"/>',
    book: '<path d="M4.5 4.5h9.5A1.5 1.5 0 0 1 15.5 6v10H6a1.5 1.5 0 0 1-1.5-1.5z"/><path d="M6 13.2h9.5"/>',
    listCheck: '<path d="M4 6h2.2M9 6h7M4 10h2.2M9 10h7M4 14h2.2M9 14h7"/>',
  };

  function nbIcon(name, size = 14) {
    const span = document.createElement("span");
    span.className = "pc-nb-ico";
    span.setAttribute("aria-hidden", "true");
    span.innerHTML = `<svg viewBox="0 0 20 20" width="${size}" height="${size}" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round">${NB_ICON_PATHS[name] || ""}</svg>`;
    return span;
  }

  async function openChapterPickerModal(node, { curSegIdx = 0, initialSelected = [], onApply } = {}) {
    if (!node?.bookId) return;
    let segs = bookSegmentsById.get(node.bookId) || null;
    if (!segs || !segs.length) {
      segs = await ensureBookSegmentsCached(node.bookId);
    }
    if (!segs || !segs.length) {
      toast("该小说暂无可选章节");
      return;
    }

    const projForMarks = getActiveProjectId() ? projectsById.get(getActiveProjectId()) : null;
    const decomposedSegSet = new Set();
    const producedSegSet = new Set();
    (projForMarks?.chapters || []).forEach((ch) => {
      if (Number.isFinite(Number(ch.segmentIndex))) {
        const si = Number(ch.segmentIndex);
        if (Array.isArray(ch.episodes) && ch.episodes.length > 0) decomposedSegSet.add(si);
        if (ch.batchId || ch.doneImages > 0 || ["done", "running", "planned"].includes(String(ch.status || "").toLowerCase())) {
          producedSegSet.add(si);
        }
      }
    });

    const maxIdx = segs.length - 1;
    const cleanInit = [...new Set((initialSelected || []).map(Number).filter((x) => Number.isInteger(x) && x >= 0 && x <= maxIdx))].sort((a, b) => a - b);
    const selectedSet = new Set(cleanInit.length ? cleanInit : [Math.max(0, Math.min(maxIdx, curSegIdx))]);
    let lastClickedIdx = -1;
    let query = "";

    const formatCompactRanges = (indices) => {
      if (!indices.length) return "未选章节";
      const runs = [];
      let s = indices[0];
      let p = indices[0];
      for (let i = 1; i < indices.length; i++) {
        if (indices[i] === p + 1) {
          p = indices[i];
        } else {
          runs.push(s === p ? `第${s + 1}章` : `第${s + 1}~${p + 1}章`);
          s = p = indices[i];
        }
      }
      runs.push(s === p ? `第${s + 1}章` : `第${s + 1}~${p + 1}章`);
      return runs.slice(0, 4).join("、") + (runs.length > 4 ? "…" : "");
    };

    const searchIn = el("input", {
      class: "input",
      type: "search",
      placeholder: "搜索章节号或章节标题…（支持 Shift 连选）",
      style: { flex: "1", minWidth: "160px" },
    });

    const summaryEl = el("span", { class: "pc-nb-picker-summary" }, "");
    const confirmBtn = el("button", {
      type: "button",
      class: "btn btn-sm btn-primary",
    }, "确认选择");
    const listHost = el("div", { class: "pc-nb-picker-list" });

    const syncFooter = () => {
      const sorted = [...selectedSet].sort((a, b) => a - b);
      summaryEl.textContent = sorted.length
        ? `已选 ${sorted.length} 章 · ${formatCompactRanges(sorted)}`
        : "请至少选择 1 个章节";
      confirmBtn.disabled = sorted.length === 0;
      confirmBtn.textContent = sorted.length > 1
        ? `确认选择 (${sorted.length}章)`
        : (sorted.length === 1 ? "确认选择 (1章)" : "请先选择章节");
    };

    const paintList = () => {
      clear(listHost);
      const kw = query.trim().toLowerCase();
      const filtered = kw
        ? segs.filter((sg) => {
            const label = `第${sg.index + 1}章 ${sg.title || ""}`.toLowerCase();
            return label.includes(kw) || String(sg.index + 1) === kw;
          })
        : segs;

      if (!filtered.length) {
        listHost.appendChild(el("div", { class: "pc-nb-picker-empty muted" }, "未找到匹配章节"));
        syncFooter();
        return;
      }

      filtered.forEach((sg) => {
        const isSel = selectedSet.has(sg.index);
        const isCur = sg.index === curSegIdx;
        const isDone = producedSegSet.has(sg.index);
        const isDecomp = !isDone && decomposedSegSet.has(sg.index);
        const chk = el("input", {
          type: "checkbox",
          checked: isSel,
          tabIndex: -1,
          style: { pointerEvents: "none" },
        });
        const row = el("button", {
          type: "button",
          class: "pc-nb-picker-row" + (isSel ? " is-selected" : "") + (isCur ? " is-current" : ""),
          onClick: (ev) => {
            if (ev.shiftKey && lastClickedIdx >= 0) {
              const a = Math.min(lastClickedIdx, sg.index);
              const b = Math.max(lastClickedIdx, sg.index);
              const shouldSelect = !selectedSet.has(sg.index);
              for (let i = a; i <= b; i++) {
                if (shouldSelect) selectedSet.add(i);
                else selectedSet.delete(i);
              }
            } else {
              if (selectedSet.has(sg.index)) selectedSet.delete(sg.index);
              else selectedSet.add(sg.index);
            }
            lastClickedIdx = sg.index;
            paintList();
          },
        },
          chk,
          el("span", { class: "pc-nb-picker-idx mono" }, String(sg.index + 1).padStart(2, "0")),
          el("span", { class: "pc-nb-picker-title" }, sg.title || `第 ${sg.index + 1} 章`),
          el("span", { class: "pc-nb-picker-badges" },
            isCur ? el("span", { class: "pc-nb-tag is-current" }, "当前") : null,
            isDone ? el("span", { class: "pc-nb-tag is-done" }, "已制作")
              : (isDecomp ? el("span", { class: "pc-nb-tag is-decomp" }, "已拆解") : null),
            sg.runeCount ? el("span", { class: "pc-nb-picker-runes muted mono" }, formatRuneCount(sg.runeCount)) : null
          )
        );
        listHost.appendChild(row);
      });
      syncFooter();
    };

    searchIn.addEventListener("input", () => {
      query = searchIn.value;
      paintList();
    });

    confirmBtn.addEventListener("click", async () => {
      const sorted = [...selectedSet].sort((a, b) => a - b);
      if (!sorted.length) return;
      closeModal();
      if (typeof onApply === "function") {
        await onApply(sorted);
      }
    });

    paintList();

    showModal(
      `选择章节 · ${node.novelTitle || "当前小说"}`,
      el("div", { class: "col pc-nb-picker-body", style: { gap: "10px", width: "min(520px, 88vw)" } },
        el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
          searchIn,
          el("button", {
            type: "button",
            class: "btn btn-sm",
            title: "勾选尚未制作的前 10 章",
            onClick: () => {
              const unproduced = segs.filter((sg) => !producedSegSet.has(sg.index)).slice(0, 10).map((sg) => sg.index);
              if (!unproduced.length) {
                toast("当前全部章节均已制作过");
                return;
              }
              selectedSet.clear();
              unproduced.forEach((i) => selectedSet.add(i));
              paintList();
            },
          }, "选未做"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => {
              selectedSet.clear();
              paintList();
            },
          }, "清空")
        ),
        listHost
      ),
      [
        summaryEl,
        el("div", { class: "row", style: { gap: "6px", marginLeft: "auto" } },
          el("button", { type: "button", class: "btn btn-sm", onClick: closeModal }, "取消"),
          confirmBtn
        ),
      ]
    );
  }

  function renderNovelBookNodeBody(node) {
    const wrap = el("div", { class: "col pc-xhs-node-body pc-novel-node-body pc-nb-body", style: { gap: "8px" } });
    // Legacy retirement notice: novel import & chapter management now live in Articles (#659).
    wrap.appendChild(el("div", { class: "pc-art-link-banner is-legacy" },
      el("div", { class: "col", style: { gap: "2px", flex: "1", minWidth: "0" } },
        el("strong", { style: { fontSize: "12px" } }, "📚 书源与拆章已升级至「文章」工作台"),
        el("span", { class: "muted", style: { fontSize: "11px" } }, "新建小说漫画流程不再需要此节点；可将历史小说一键迁入文章管理。")
      ),
      el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          onClick: async () => {
            try {
              const res = await api("POST", "/api/article/novel/migrate-legacy", { projectId: node.projectId || "" });
              toast(res?.migratedCount > 0 ? `✓ 已迁移 ${res.migratedCount} 部小说到文章工作台` : "历史小说均已迁移");
              if (res?.firstIndexPath) ctx?.go?.("article", { openVaultFile: res.firstIndexPath });
            } catch (e) {
              toast(e?.message || "迁移失败", { type: "error" });
            }
          },
        }, "✨ 一键迁入文章"),
        el("button", { type: "button", class: "btn btn-sm", onClick: () => ctx?.go?.("article") }, "打开文章")
      )
    ));
    const isImporting = importingBookIds.has(node.id);
    const { sNode, bNode, dNode } = getGraphNovelNodes();

    // Hydrate from legacy downstream node if user just loaded an older canvas or connected nodes
    if (!node.bookId && sNode?.bookId) {
      node.bookId = sNode.bookId;
      node.bookTotalRunes = sNode.bookTotalRunes || 0;
      node.bookSegmentCount = sNode.bookSegmentCount || 0;
      node.bookStructureKind = sNode.bookStructureKind || "";
      node.sliceStartRune = sNode.sliceStartRune || 0;
      node.sliceEndRune = sNode.sliceEndRune || 0;
      node.sliceLabel = sNode.sliceLabel || "";
    }
    if (!node.novelTitle && (sNode?.novelTitle || bNode?.novelTitle)) {
      node.novelTitle = sNode?.novelTitle || bNode?.novelTitle || "";
    }
    if (!node.eraSpec && bNode?.eraSpec) {
      node.eraSpec = bNode.eraSpec;
    }

    const fileInput = el("input", { type: "file", accept: ".txt,.md,.markdown", hidden: true });
    fileInput.addEventListener("change", async () => {
      const f = fileInput.files?.[0];
      fileInput.value = "";
      if (f) await importNovelFileIntoNode(node, f);
    });

    const eraIn = el("input", {
      class: "input",
      type: "text",
      value: node.eraSpec || "",
      placeholder: "如：架空五代北宋粗麻短褐与夯土农舍",
      style: { fontSize: "12px" },
    });
    eraIn.addEventListener("change", () => {
      node.eraSpec = eraIn.value.trim();
      if (bNode) bNode.eraSpec = node.eraSpec;
      recordEdit(false);
    });

    let bookSection = null;
    if (node.bookId) {
      const totalRunes = Math.max(1, Number(node.bookTotalRunes || 0));
      const pctEnd = Math.min(100, Math.max(1, ((Number(node.sliceEndRune || 0) / totalRunes) * 100)));
      const cachedSegs = bookSegmentsById.get(node.bookId) || null;
      if (!cachedSegs && !inflightBookSegLoads.has(node.bookId)) {
        void ensureBookSegmentsCached(node.bookId).then((loaded) => {
          if (loaded?.length) renderWorkspace();
        });
      }
      const curSegIdx = Number.isFinite(Number(node.sliceSegmentStart)) && Number(node.sliceSegmentStart) >= 0
        ? Number(node.sliceSegmentStart)
        : 0;
      const pidForCheck = getActiveProjectId();
      const checkKey = `${node.bookId}::${pidForCheck}`;
      if (checkedAutopilotBookKey !== checkKey) {
        checkedAutopilotBookKey = checkKey;
        void api("GET", `/api/canvas/novel/autopilot/status?bookId=${encodeURIComponent(node.bookId)}&projectId=${encodeURIComponent(pidForCheck)}`)
          .then((r) => {
            if (r?.session) {
              activeAutopilotSession = r.session;
              renderWorkspace();
            }
          })
          .catch(() => {});
      }

      const isApRunning = Boolean(
        activeAutopilotSession?.running &&
        (activeAutopilotSession.bookId === node.bookId || (pidForCheck && activeAutopilotSession.projectId === pidForCheck))
      );
      const isApDone = Boolean(
        !isApRunning &&
        activeAutopilotSession?.status === "completed" &&
        activeAutopilotSession.bookId === node.bookId
      );

      const titleIn = el("input", {
        class: "pc-nb-title-in",
        type: "text",
        value: node.novelTitle || "",
        placeholder: "未命名小说",
        title: "点击修改小说书名",
      });
      titleIn.addEventListener("change", () => {
        node.novelTitle = titleIn.value.trim();
        syncBookNodeDownstream(node, sNode, bNode);
        recordEdit(false);
      });

      const headerCard = el("div", { class: "pc-nb-header" },
        el("div", { class: "pc-nb-header-top" },
          titleIn,
          el("div", { class: "pc-nb-header-acts" },
            el("button", {
              type: "button",
              class: "pc-nb-ico-btn",
              disabled: isApRunning,
              title: "打开小说书库（切换、重命名或删除已导入小说）",
              "aria-label": "打开小说书库",
              onClick: () => { void openNovelBookManagerModal(node); },
            }, nbIcon("library", 14)),
            el("button", {
              type: "button",
              class: "pc-nb-ico-btn",
              disabled: isImporting || isApRunning,
              title: isImporting ? "正在导入并索引小说…" : "导入新的 .txt / .md 小说文件",
              "aria-label": "导入新小说",
              onClick: () => fileInput.click(),
            }, nbIcon("upload", 14)),
            el("button", {
              type: "button",
              class: "pc-nb-ico-btn is-subtle",
              disabled: isApRunning,
              title: "解绑当前书源（书库中仍保留）",
              "aria-label": "解绑当前书源",
              onClick: () => {
                node.bookId = "";
                node.bookTotalRunes = 0;
                node.sliceLabel = "";
                node.selectedSegments = [];
                node.runMode = "single";
                if (sNode) {
                  sNode.bookId = "";
                  sNode.bookTotalRunes = 0;
                  sNode.sliceLabel = "";
                }
                recordEdit(true);
              },
            }, nbIcon("unlink", 13))
          )
        ),
        el("div", { class: "pc-nb-meta-row" },
          el("span", { class: "pc-nb-meta-text" },
            `${formatRuneCount(node.bookTotalRunes)} · ${node.bookSegmentCount || 1} 章`
          ),
          el("span", { class: "pc-nb-meta-pct mono" }, `${Math.round(pctEnd)}%`)
        ),
        el("div", { class: "pc-novel-book-progress" },
          el("div", { class: "pc-novel-book-progress-bar", style: { width: `${pctEnd.toFixed(1)}%` } })
        )
      );

      // Resolve selected chapters cleanly: 1 selected => single chapter, >=2 selected => multi-chapter queue (#470).
      const segLimit = cachedSegs && cachedSegs.length ? cachedSegs.length : Math.max(1, Number(node.bookSegmentCount || 1));
      const cleanStoredSelected = Array.isArray(node.selectedSegments)
        ? [...new Set(node.selectedSegments.map(Number).filter((x) => Number.isInteger(x) && x >= 0 && x < segLimit))].sort((a, b) => a - b)
        : [];
      const selectedSegs = cleanStoredSelected.length
        ? cleanStoredSelected
        : [Math.max(0, Math.min(segLimit - 1, curSegIdx))];
      const isMultiSelected = selectedSegs.length > 1;
      node.runMode = isMultiSelected ? "multi" : "single";

      const formatCompactSegSummary = (indices) => {
        if (!indices.length) return "未选章节";
        const runs = [];
        let start = indices[0];
        let prev = indices[0];
        for (let i = 1; i < indices.length; i++) {
          if (indices[i] === prev + 1) {
            prev = indices[i];
          } else {
            runs.push(start === prev ? `第${start + 1}章` : `第${start + 1}~${prev + 1}章`);
            start = prev = indices[i];
          }
        }
        runs.push(start === prev ? `第${start + 1}章` : `第${start + 1}~${prev + 1}章`);
        return runs.slice(0, 3).join("、") + (runs.length > 3 ? "…" : "");
      };

      const curSegObj = (cachedSegs || []).find((sg) => Number(sg.index) === curSegIdx);
      const curChapterTitle = curSegObj?.title
        || String(node.sliceLabel || "").split("（")[0].trim()
        || `第 ${curSegIdx + 1} 章`;

      const jumpToSegment = async (targetIdx, toastPrefix = "已切换至") => {
        try {
          const res = await api("POST", `/api/canvas/novel/books/${encodeURIComponent(node.bookId)}/slice`, {
            mode: "segments",
            segmentStart: targetIdx,
            segmentEnd: targetIdx,
          });
          await switchChapterSliceAndHydrateNodes(node, res, { toastPrefix });
        } catch (e) {
          toast(e?.message || "章节切换失败");
        }
      };

      const applySelectedChaptersFromPicker = async (nextSegs) => {
        const clean = [...new Set((nextSegs || []).map(Number).filter((x) => Number.isInteger(x) && x >= 0))].sort((a, b) => a - b);
        if (!clean.length) return;
        node.selectedSegments = clean;
        node.multiStartSeg = clean[0];
        node.multiEndSeg = clean[clean.length - 1];
        node.runMode = clean.length > 1 ? "multi" : "single";

        const needSwitchCur = clean.length === 1
          ? clean[0] !== curSegIdx
          : !clean.includes(curSegIdx);

        if (needSwitchCur) {
          await jumpToSegment(clean[0], clean.length > 1 ? "当前章已切换至" : "已选择");
        } else {
          recordEdit(true);
          if (typeof drawEdges === "function") drawEdges();
          pulseAnchor();
        }
      };

      const inspectDownstreamTopology = () => {
        const nodes = state.graph?.nodes || [];
        const edges = state.graph?.edges || [];
        const src = findConnectedNode(node.id, "novel_source") || nodes.find((n) => n.type === "novel_source") || null;
        const bib = (src ? findConnectedNode(src.id, "novel_bible") : null) || nodes.find((n) => n.type === "novel_bible") || null;
        const dir = (bib ? findConnectedNode(bib.id, "novel_director") : null)
          || (src ? findConnectedNode(src.id, "novel_director") : null)
          || nodes.find((n) => n.type === "novel_director") || null;
        const vid = (dir ? findConnectedNode(dir.id, "novel_video") : null) || nodes.find((n) => n.type === "novel_video") || null;
        const hasEdge = (a, b) => Boolean(a && b && edges.some((e) => e.from === a.id && e.to === b.id));
        return {
          src,
          bib,
          dir,
          vid,
          wiredSource: Boolean(src && hasEdge(node, src)),
          wiredBible: Boolean(bib && src && hasEdge(src, bib)),
          wiredDirector: Boolean(dir && ((bib && hasEdge(bib, dir)) || (src && hasEdge(src, dir)))),
          wiredVideo: Boolean(vid && dir && hasEdge(dir, vid)),
          hasCoreChain: Boolean(src && bib && dir),
        };
      };

      const autoWireDownstreamPipeline = ({ includeVideo = true } = {}) => {
        const nodes = state.graph.nodes || (state.graph.nodes = []);
        const edges = state.graph.edges || (state.graph.edges = []);
        const ensureEdge = (fromId, toId) => {
          if (!fromId || !toId) return;
          if (!edges.some((e) => e.from === fromId && e.to === toId)) {
            edges.push({ id: shortId("edge"), from: fromId, to: toId });
          }
        };
        const baseX = Number(node.x || 24);
        const baseY = Number(node.y || 52);

        let src = nodes.find((n) => n.type === "novel_source");
        if (!src) {
          src = normalizeNovelPromoNode({
            id: shortId("novel_src"),
            type: "novel_source",
            title: "2. 本章原文与分集",
            x: baseX + 388,
            y: baseY,
            bookId: node.bookId || "",
            projectId: node.projectId || "",
            novelTitle: node.novelTitle || "",
            sliceLabel: node.sliceLabel || "",
            narrativePov: "first_person",
            adaptStyle: "viral_hook",
          }, catalog);
          nodes.push(src);
        }
        const cachedProj = node.projectId ? projectsById.get(node.projectId) : null;
        const summaryProj = !cachedProj && node.projectId ? projectsList.find((p) => p.id === node.projectId) : null;
        const inheritedStyle = String(node.style || cachedProj?.style || cachedProj?.vault?.style || summaryProj?.style || "").trim();
        let bib = nodes.find((n) => n.type === "novel_bible");
        if (!bib) {
          bib = normalizeNovelPromoNode({
            id: shortId("novel_bib"),
            type: "novel_bible",
            title: "3. 角色与场景设定",
            x: Number(src.x || baseX + 388) + 388,
            y: baseY,
            projectId: node.projectId || "",
            novelTitle: node.novelTitle || "",
            eraSpec: node.eraSpec || "",
            style: inheritedStyle,
            styleUserPicked: Boolean(inheritedStyle),
            narrativePov: src.narrativePov || "first_person",
          }, catalog);
          nodes.push(bib);
        }
        let dir = nodes.find((n) => n.type === "novel_director");
        if (!dir) {
          const dirStyle = inheritedStyle || bib.style || "";
          dir = normalizeNovelPromoNode({
            id: shortId("novel_dir"),
            type: "novel_director",
            title: "4. 分镜审稿与出图",
            x: Number(bib.x || baseX + 776) + 388,
            y: baseY,
            formatStrategy: "hybrid_promo",
            style1: dirStyle,
            styleUserPicked: Boolean(dirStyle && (inheritedStyle || bib.styleUserPicked)),
            layout: "SB-002",
            ...DIRECTOR_TEXT_OPTIONS,
            ratio: "3:4",
            gateMode: "auto",
          }, catalog);
          nodes.push(dir);
        }
        ensureEdge(node.id, src.id);
        ensureEdge(src.id, bib.id);
        ensureEdge(src.id, dir.id);
        ensureEdge(bib.id, dir.id);

        if (includeVideo) {
          let vid = nodes.find((n) => n.type === "novel_video");
          if (!vid) {
            vid = normalizeNovelVideoNode({
              id: shortId("novel_vid"),
              type: "novel_video",
              title: "5. 漫剧视频合成",
              x: Number(dir.x || baseX + 1164) + 388,
              y: baseY,
              dialogueEnabled: true,
              bgmMood: "auto",
              sfxEnabled: true,
              atmosphereMode: "auto",
              subtitleStyle: "none",
            });
            nodes.push(vid);
          }
          ensureEdge(dir.id, vid.id);
        }
        syncBookNodeDownstream(node, src, bib);
        recordEdit(true);
        if (typeof drawEdges === "function") drawEdges();
        pulseAnchor();
      };

      // Unified Chapter Status Card: shows Current Chapter + Selected Chapters + ONE "选择章节" button (#470).
      const visiblePills = selectedSegs.slice(0, 6);
      const hiddenPillCnt = Math.max(0, selectedSegs.length - visiblePills.length);
      const chapterOverviewCard = !isApRunning
        ? el("div", { class: "pc-nb-ch-card" },
            el("div", { class: "pc-nb-ch-cur-row" },
              el("div", { class: "pc-nb-ch-cur-meta" },
                el("span", { class: "pc-nb-ch-label" }, "当前章节"),
                el("span", { class: "pc-nb-ch-value", title: curChapterTitle }, curChapterTitle)
              ),
              el("button", {
                type: "button",
                class: "pc-nb-ico-btn",
                title: "修改当前章节名称",
                "aria-label": "修改当前章节名称",
                onClick: () => {
                  openSeriesRenameModal({
                    bookId: node.bookId,
                    projectId: getActiveProjectId(),
                    segmentIndex: curSegIdx,
                    oldChapterLabel: curChapterTitle,
                    chapterTitle: curChapterTitle,
                    canvasId: state.docId || "",
                  });
                },
              }, nbIcon("edit", 13))
            ),
            el("div", { class: "pc-nb-ch-sel-row" },
              el("span", { class: "pc-nb-ch-sel-info", title: formatCompactSegSummary(selectedSegs) },
                `已选 ${selectedSegs.length} 章 · ${formatCompactSegSummary(selectedSegs)}`
              ),
              el("button", {
                type: "button",
                class: "btn btn-sm pc-nb-pick-btn pc-nb-icon-text-btn",
                title: "打开章节选择器（支持单选或多选章节）",
                onClick: () => {
                  void openChapterPickerModal(node, {
                    curSegIdx,
                    initialSelected: selectedSegs,
                    onApply: applySelectedChaptersFromPicker,
                  });
                },
              }, nbIcon("listCheck", 13), el("span", null, "选择章节"))
            ),
            isMultiSelected
              ? el("div", { class: "pc-nb-selected-pills", role: "group", "aria-label": "已选章节列表" },
                  ...visiblePills.map((sIdx) => {
                    const isCur = sIdx === curSegIdx;
                    const sg = (cachedSegs || []).find((x) => Number(x.index) === sIdx);
                    return el("button", {
                      type: "button",
                      class: "pc-nb-sel-pill" + (isCur ? " is-current" : ""),
                      title: isCur
                        ? `当前预览：${sg?.title || `第 ${sIdx + 1} 章`}`
                        : `点击切换当前预览至 ${sg?.title || `第 ${sIdx + 1} 章`}（保留多选队列）`,
                      onClick: () => {
                        if (!isCur) void jumpToSegment(sIdx, "当前章已切换至");
                      },
                    }, `${isCur ? "● " : ""}第${sIdx + 1}章`);
                  }),
                  hiddenPillCnt > 0
                    ? el("span", { class: "pc-nb-sel-more" }, `+${hiddenPillCnt}`)
                    : null
                )
              : null
          )
        : null;

      let activeModeControls = null;
      if (isApRunning) {
        const qList = Array.isArray(activeAutopilotSession.queue) ? activeAutopilotSession.queue : [];
        const doneSet = new Set(activeAutopilotSession.completedSegments || []);
        const curRunSeg = Number(activeAutopilotSession.currentSegment ?? -1);
        activeModeControls = el("div", { class: "pc-nb-ap-card" },
          el("div", { class: "pc-nb-ap-head" },
            el("span", { class: "pc-nb-ap-title" }, "多章连跑中"),
            el("span", { class: "badge badge-accent mono pc-novel-mini-badge" }, `${doneSet.size}/${qList.length} 章`)
          ),
          el("div", { class: "muted", style: { fontSize: "11px", lineHeight: "1.45" } }, activeAutopilotSession.stage || "正在自动执行…"),
          qList.length ? el("div", { class: "row", style: { gap: "4px", flexWrap: "wrap" } },
            ...qList.map((sIdx) => {
              const isDone = doneSet.has(sIdx);
              const isNow = sIdx === curRunSeg && !isDone;
              return el("span", {
                class: "badge pc-novel-mini-badge " + (isDone ? "badge-ok" : (isNow ? "badge-accent" : "")),
              }, `第${sIdx + 1}章`);
            })
          ) : null,
          el("div", { class: "pc-nb-actions" },
            el("button", {
              type: "button",
              class: "btn btn-sm",
              style: { flex: "1" },
              title: "立即暂停并留在当前章画布由人工接管微调",
              onClick: async () => {
                await api("POST", "/api/canvas/novel/autopilot/stop", {
                  projectId: getActiveProjectId(),
                  bookId: node.bookId,
                  mode: "pause_takeover",
                });
                toast("已暂停连跑，当前章已留在画布供人工微调");
              },
            }, "暂停并接管"),
            !activeAutopilotSession.stopAfterCurrent ? el("button", {
              type: "button",
              class: "btn btn-sm",
              title: "等当前这一章成片完毕后自动停下，不再开启后续章节",
              onClick: async () => {
                await api("POST", "/api/canvas/novel/autopilot/stop", {
                  projectId: getActiveProjectId(),
                  bookId: node.bookId,
                  mode: "stop_after_current",
                });
                toast("本章完成后将自动停止后续章节");
              },
            }, "本章完即停") : el("span", { class: "badge pc-novel-mini-badge" }, "本章完即停")
          )
        );
      } else if (isMultiSelected) {
        const projForMarks = getActiveProjectId() ? projectsById.get(getActiveProjectId()) : null;
        const producedSegSet = new Set();
        (projForMarks?.chapters || []).forEach((ch) => {
          if (Number.isFinite(Number(ch.segmentIndex)) && (ch.batchId || ch.doneImages > 0 || ["done", "running", "planned"].includes(String(ch.status || "").toLowerCase()))) {
            producedSegSet.add(Number(ch.segmentIndex));
          }
        });

        const topo = inspectDownstreamTopology();
        const topoNotice = !topo.hasCoreChain
          ? el("div", { class: "pc-nb-topo-notice" },
              el("span", { class: "muted" }, "下游节点未完整连接"),
              el("button", {
                type: "button",
                class: "pc-link-btn",
                onClick: () => autoWireDownstreamPipeline({ includeVideo: true }),
              }, "一键补齐")
            )
          : (!topo.vid
              ? el("div", { class: "pc-nb-topo-notice" },
                  el("span", { class: "muted" }, "未接视频节点（仅出分镜）"),
                  el("button", {
                    type: "button",
                    class: "pc-link-btn",
                    onClick: () => autoWireDownstreamPipeline({ includeVideo: true }),
                  }, "补接视频")
                )
              : null);

        const autoRefChk = el("input", { type: "checkbox", checked: node.autoCharRefs !== false });
        autoRefChk.addEventListener("change", () => { node.autoCharRefs = autoRefChk.checked; recordEdit(false); });
        const autoVoiceChk = el("input", { type: "checkbox", checked: node.autoVoices !== false });
        autoVoiceChk.addEventListener("change", () => { node.autoVoices = autoVoiceChk.checked; recordEdit(false); });
        const forceRemakeChk = el("input", { type: "checkbox", checked: Boolean(node.forceRemake) });
        forceRemakeChk.addEventListener("change", () => { node.forceRemake = forceRemakeChk.checked; recordEdit(false); });
        const selectedProducedCnt = selectedSegs.filter((i) => producedSegSet.has(i)).length;

        const runMultiAutopilot = (targetSegs) => {
          if (!topo.hasCoreChain) {
            autoWireDownstreamPipeline({ includeVideo: true });
          }
          const latestTopo = inspectDownstreamTopology();
          void startNovelMultiChapterAutopilot({
            bookId: node.bookId,
            segmentIndices: targetSegs,
            segmentStart: targetSegs[0],
            segmentEnd: targetSegs[targetSegs.length - 1],
            autoCharacterRefs: node.autoCharRefs !== false,
            autoDesignVoices: node.autoVoices !== false,
            autoRenderVideo: Boolean(latestTopo.vid),
            forceRemake: Boolean(node.forceRemake),
            openTheater: false,
          });
        };

        activeModeControls = el("div", { class: "pc-nb-multi-panel" },
          topoNotice,
          el("div", { class: "pc-nb-opts" },
            el("label", { class: "pc-comic-param-chk", title: "缺少造型参考图的角色/道具/场景自动定妆" }, autoRefChk, el("span", null, "自动定妆")),
            el("label", { class: "pc-comic-param-chk", title: "为新出场角色自动匹配配音音色" }, autoVoiceChk, el("span", null, "自动配声")),
            el("label", { class: "pc-comic-param-chk", title: "默认跳过已制作章节；勾选后强制覆盖重做" }, forceRemakeChk, el("span", null, "重做已完章"))
          ),
          selectedProducedCnt > 0 && !node.forceRemake
            ? el("div", { class: "pc-nb-skip-hint" }, `已选队列含 ${selectedProducedCnt} 章已制作，将自动跳过`)
            : null,
          el("div", { class: "pc-nb-actions" },
            el("button", {
              type: "button",
              class: "btn btn-sm btn-primary",
              style: { flex: "1" },
              title: "跑前先在全屏校对台检查章节名与正文边界，确认无误后自动连跑",
              onClick: () => {
                void openMultiChapterProofreadModal({
                  bookNode: node,
                  bookId: node.bookId,
                  segmentIndices: selectedSegs,
                  onConfirmRun: (finalSegs) => {
                    node.selectedSegments = finalSegs;
                    node.multiStartSeg = finalSegs[0];
                    node.multiEndSeg = finalSegs[finalSegs.length - 1];
                    recordEdit(true);
                    runMultiAutopilot(finalSegs);
                  },
                });
              },
            }, `校对并连跑 (${selectedSegs.length}章)`),
            el("button", {
              type: "button",
              class: "btn btn-sm pc-nb-icon-text-btn",
              title: "先拆解所选章节并统一规划跨章角色/道具/场景定妆",
              onClick: () => {
                void openMultiChapterBiblePlanModal({
                  bookNode: node,
                  bookId: node.bookId,
                  segmentIndices: selectedSegs,
                  onAppliedAndRun: (finalSegs) => {
                    node.selectedSegments = finalSegs;
                    node.multiStartSeg = finalSegs[0];
                    node.multiEndSeg = finalSegs[finalSegs.length - 1];
                    recordEdit(true);
                    runMultiAutopilot(finalSegs);
                  },
                });
              },
            }, nbIcon("sparkles", 13), el("span", null, "定妆"))
          ),
          el("div", { class: "pc-nb-direct-row" },
            el("button", {
              type: "button",
              class: "pc-link-btn",
              style: { fontSize: "11px" },
              title: "若已校对过所选章节，可跳过校对台直接开始连跑",
              onClick: () => runMultiAutopilot(selectedSegs),
            }, "跳过校对直跑 →")
          )
        );
      } else {
        activeModeControls = el("div", { class: "col", style: { gap: "6px" } },
          el("div", { class: "pc-nb-actions" },
            el("button", {
              type: "button",
              class: "btn btn-sm pc-nb-icon-text-btn",
              style: { flex: "1" },
              title: "按关键词检索全书名场面并快速切段",
              onClick: () => openBookNavigatorModal(node, () => renderWorkspace()),
            }, nbIcon("search", 13), el("span", null, "搜名场面")),
            el("button", {
              type: "button",
              class: "btn btn-sm pc-nb-icon-text-btn",
              style: { flex: "1" },
              title: "打开角色与定妆工作台：自动拆解未拆章节并统一规划跨章角色、道具、场景造型",
              onClick: () => {
                void openMultiChapterBiblePlanModal({
                  bookNode: node,
                  bookId: node.bookId,
                  segmentIndices: [],
                });
              },
            }, nbIcon("sparkles", 13), el("span", null, "角色与定妆"))
          ),
          dNode?.batchId ? el("div", { class: "pc-nb-context-bar" },
            el("span", { class: "muted", style: { fontSize: "11px" } }, "本章已有历史成片"),
            el("button", {
              type: "button",
              class: "pc-nb-inline-btn",
              title: "清除历史缓存并覆盖重做本章分集与画面",
              onClick: async () => {
                if (!node.bookId || curSegIdx < 0) {
                  dNode.batchId = "";
                  state.activeBatchId = "";
                  recordEdit(true);
                  pulseAnchor();
                  return;
                }
                try {
                  const res = await api("POST", `/api/canvas/novel/books/${encodeURIComponent(node.bookId)}/slice`, {
                    mode: "segments",
                    segmentStart: curSegIdx,
                    segmentEnd: curSegIdx,
                  });
                  await switchChapterSliceAndHydrateNodes(node, res, {
                    toastPrefix: "已切换至",
                    forceRemake: true,
                    preferHistoricalCanvas: false,
                  });
                } catch (e) {
                  toast(e?.message || "切换重新制作模式失败");
                }
              },
            }, nbIcon("refresh", 12), el("span", null, "重新制作"))
          ) : null,
          isApDone ? el("div", { class: "pc-nb-context-bar is-accent" },
            el("span", { style: { fontSize: "11px", fontWeight: "500" } }, "多章连跑已完成"),
            el("button", {
              type: "button",
              class: "btn btn-sm btn-primary pc-nb-icon-text-btn",
              onClick: () => { void openNovelSeriesTheaterModal(); },
            }, nbIcon("film", 13), el("span", null, "检阅成片"))
          ) : null
        );
      }

      bookSection = el("div", { class: "pc-nb-card col", style: { gap: "8px" } },
        headerCard,
        chapterOverviewCard,
        activeModeControls
      );
    } else {
      const emptyCard = el("div", { class: "pc-novel-book-empty pc-nb-empty" },
        el("div", { class: "pc-nb-empty-ico" }, nbIcon("book", 20)),
        el("div", { class: "pc-nb-empty-title" }, isImporting ? "正在导入并索引小说…" : "导入全本小说"),
        el("div", { class: "muted", style: { fontSize: "11.5px", lineHeight: "1.45" } },
          "支持 .txt / .md（UTF-8 / GBK），可拖入文件或从书库载入"
        ),
        el("div", { class: "pc-nb-empty-acts" },
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary pc-nb-icon-text-btn",
            disabled: isImporting,
            onClick: () => fileInput.click(),
          }, nbIcon("upload", 13), el("span", null, isImporting ? "索引中…" : "导入文件")),
          el("button", {
            type: "button",
            class: "btn btn-sm pc-nb-icon-text-btn",
            disabled: isImporting,
            onClick: () => { void openNovelBookManagerModal(node); },
          }, nbIcon("library", 13), el("span", null, "从书库选择"))
        )
      );
      emptyCard.addEventListener("dragover", (ev) => {
        ev.preventDefault();
        emptyCard.classList.add("is-dragover");
      });
      emptyCard.addEventListener("dragleave", () => {
        emptyCard.classList.remove("is-dragover");
      });
      emptyCard.addEventListener("drop", async (ev) => {
        ev.preventDefault();
        emptyCard.classList.remove("is-dragover");
        const f = ev.dataTransfer?.files?.[0];
        if (!f) return;
        if (!/\.(txt|md|markdown)$/i.test(f.name || "")) {
          toast("请拖入 .txt 或 .md 小说文件");
          return;
        }
        await importNovelFileIntoNode(node, f);
      });
      bookSection = emptyCard;
    }

    // Embedded Serialized Chapter Management Ledger inside Node 1
    const pid = getActiveProjectId();
    const cachedProj = pid ? projectsById.get(pid) : null;
    if (pid && !cachedProj && !inflightProjectLoads.has(pid)) {
      void loadProjectDetail(pid).then((loaded) => {
        if (loaded) renderWorkspace();
      });
    }
    const curSegForChips = Number.isFinite(Number(node.sliceSegmentStart)) && Number(node.sliceSegmentStart) >= 0
      ? Number(node.sliceSegmentStart)
      : (Number.isFinite(Number(sNode?.sliceSegmentStart)) && Number(sNode?.sliceSegmentStart) >= 0 ? Number(sNode.sliceSegmentStart) : -1);
    const curSeq = curSegForChips >= 0 ? curSegForChips + 1 : Math.max(1, Number(node.chapterSeq || sNode?.chapterSeq || 1));
    const chapters = cachedProj?.chapters || [];
    const chapterChips = chapters.length
      ? el("div", { class: "row", style: { gap: "4px", flexWrap: "wrap" } },
          ...chapters.map((ch) => {
            const isCur = (Number.isFinite(Number(ch.segmentIndex)) && curSegForChips >= 0)
              ? Number(ch.segmentIndex) === curSegForChips
              : ch.seq === curSeq;
            return el("button", {
              type: "button",
              class: "pc-novel-look-chip" + (isCur ? " is-active" : ""),
              title: isCur ? `当前所在：第 ${ch.seq} 章` : `切换画布至第 ${ch.seq} 章（${ch.title || ""}）`,
              onClick: async () => {
                if (isCur) return;
                await activateProjectChapterEntry(ch);
              },
            }, `第${ch.seq}章${ch.status === "done" ? " ✓" : ""}`);
          })
        )
      : null;

    const projectCard = el("div", { class: "pc-novel-chapter-box col", style: { gap: "6px" } },
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px" } },
        el("strong", { style: { fontSize: "11.5px" } },
          pid ? `连载台账（第 ${curSeq} 章 · 共 ${chapters.length} 章）` : "连载台账"
        ),
        el("button", {
          type: "button",
          class: "pc-link-btn",
          onClick: () => { void openNovelProjectModal(); },
        }, pid ? "管理台账 ▸" : "开启连载 ▸")
      ),
      chapterChips,
      cachedProj?.vault
        ? el("span", { class: "muted", style: { fontSize: "11px" } },
            `已沉淀资产：角色 ${cachedProj.vault.characters?.length || 0} · 道具 ${cachedProj.vault.props?.length || 0} · 场景 ${cachedProj.vault.scenes?.length || 0}`
          )
        : null,
      el("button", {
        type: "button",
        class: "btn btn-sm",
        style: { width: "100%" },
        title: "封存本章画布与分段，继承全书角色与场景设定开启下一章新画布",
        onClick: () => openContinueNextChapterModal(node),
      }, "＋ 新建下一章画布")
    );

    const refreshEdges = () => { if (typeof drawEdges === "function") drawEdges(); };
    const bookAdvSummary = `${node.eraSpec ? "已设年代 · " : ""}${chapters.length ? `台账 ${chapters.length} 章` : `第 ${curSeq} 章`}`;
    const bookAdvDrawer = buildNodeAdvancedDrawer(
      node.id,
      "时代服制与连载管理",
      bookAdvSummary,
      refreshEdges,
      el("label", { class: "pc-xhs-field" },
        el("span", null, "全书年代与服制建筑基准（防朝代混搭）"),
        eraIn
      ),
      projectCard
    );

    appendNodes(wrap,
      fileInput,
      bookSection,
      bookAdvDrawer
    );
    return [wrap];
  }

  function renderNovelSourceNodeBody(node) {
    const wrap = el("div", { class: "col pc-xhs-node-body pc-novel-node-body", style: { gap: "8px" } });
    const isAnalyzing = analyzingIds.has(node.id);
    const isImporting = importingBookIds.has(node.id);
    const linkedBookNode = findLinkedUpstreamBookNode(node);
    if (linkedBookNode) {
      syncBookNodeDownstream(linkedBookNode, node);
    }

    if (node.sourceMode === "script" && node.episodes?.length === 1 && !linkedBookNode) {
      const ep = node.episodes[0];
      const ref = node.novelStudioRef;
      wrap.appendChild(el("div", { class: "pc-chapter-heading" },
        el("strong", { class: "pc-script-heading" }, ep.topic),
        ref?.projectDir && ref.useAdaptation ? chapterRefresh(node) : null));
      const dir = findConnectedNode(node.id, "novel_director");
      const pages = el("input", {
        type: "number", class: "input", min: 1, max: 20, step: 1, value: ep.imageCount,
        "aria-label": "漫画页数", disabled: Boolean(dir?.batchId), style: { width: "70px" },
      });
      pages.addEventListener("change", () => {
        node.defaultImageCount = ep.imageCount = clampInt(Math.round(Number(pages.value)), 1, 20, ep.imageCount);
        pages.value = String(ep.imageCount);
        recordEdit(false);
      });
      const fmt = detectDraftFormat(ep.sourceExcerpt, node.adaptationFormat || ref?.adaptationFormat || "");
      const fm = formatMeta(fmt);
      appendNodes(wrap,
        el("div", { class: "row muted", style: { gap: "6px", alignItems: "center", flexWrap: "wrap", fontSize: "12px" } },
          el("span", { class: "pc-script-fmt-badge", title: fm.hint }, fm.label),
          el("span", null, [ref?.adaptation, draftLengthLabel(ep.sourceExcerpt, fmt)].filter(Boolean).join(" · "))
        ),
        el("div", { class: "pc-script-preview", tabindex: "0" }, ep.sourceExcerpt),
        el("div", { class: "row", style: { justifyContent: "space-between" } },
          el("label", { class: "row" }, "漫画页数", pages),
          ref?.projectDir ? el("button", { type: "button", class: "pc-link-btn",
            onClick: () => ctx?.go?.("comic", { projectDir: ref.projectDir,
              tab: "rewrite", chapterKey: ref.chapterKey || "", adaptation: ref.adaptation, adaptationPath: ref.adaptationPath }),
          }, "← 返回有声漫") : null),
        el("small", { class: "muted" }, dir?.batchId ? "本集已进入制作，请在导演台查看分镜。" : "整稿作为一集，确认页数后到导演台规划分镜。")
      );
      return [wrap];
    }

    if (node.novelStudioRef?.projectDir) {
      const ref = node.novelStudioRef;
      wrap.appendChild(el("div", { class: "pc-art-link-banner" },
        el("div", { class: "row", style: { gap: "6px", alignItems: "center", minWidth: "0", flex: "1" } },
          el("span", null, "📖"),
          el("span", { class: "pc-art-link-path", title: ref.projectDir }, `${ref.chapterTitle || "章节"}（${ref.useAdaptation ? "改写稿" : "原作"}）`)
        ),
        el("div", { class: "row", style: { gap: "4px", flexWrap: "wrap" } },
          el("button", {
            type: "button",
            class: "pc-link-btn",
            style: { fontSize: "11px" },
            onClick: () => ctx?.go?.("comic", { projectDir: ref.projectDir, chapterKey: ref.chapterKey || "", tab: ref.useAdaptation === false ? "read" : "rewrite" }),
          }, "← 返回有声漫"),
          el("button", {
            type: "button",
            class: "pc-link-btn",
            style: { fontSize: "11px" },
            onClick: async () => {
              try {
                const q = new URLSearchParams({ dir: ref.projectDir, adaptation: ref.adaptation || "", key: ref.chapterKey || "" });
                if (ref.adaptationPath) q.set("adaptationPath", ref.adaptationPath);
                const cr = await api("GET", `/api/novel-studio/chapter/read?${q.toString()}`);
                const latest = String((ref.useAdaptation ? cr?.adaptationText : cr?.original) || "").trim();
                if (!latest) throw new Error("未找到对应文稿，已保留画布内容");
                node.novelText = latest;
                recordEdit(false);
                renderWorkspace();
                inkFeedback("已同步最新文稿");
              } catch (e) {
                toast(e?.message || "同步失败", { type: "error" });
              }
            },
          }, "🔄 同步"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            style: { fontSize: "11px", height: "22px", padding: "0 8px" },
            onClick: async () => {
              try {
                await syncCurrentChapterToProject({ silent: true });
                const tr = await api("GET", `/api/novel-studio/tree?dir=${encodeURIComponent(ref.projectDir)}&adaptation=${encodeURIComponent(ref.adaptation || "")}`);
                const flat = [];
                (tr?.volumes || []).forEach((v) => (v.chapters || []).forEach((c) => flat.push(c)));
                const curIdx = flat.findIndex((c) => c.key === ref.chapterKey);
                const nextCh = curIdx >= 0 ? flat[curIdx + 1] : null;
                if (!nextCh) { toast("已经是本书最后一章啦！"); return; }
                const prevSummary = buildPreviousContextFromEpisodes(node.episodes || []);
                ctx?.go?.("canvas", {
                  fromNovelStudio: {
                    projectDir: ref.projectDir,
                    bookTitle: tr?.manifest?.title || ref.bookTitle,
                    assetKitId: tr?.manifest?.assetKitId || "",
                    defaultStyleId: tr?.manifest?.defaultStyleId || "",
                    narrativePov: tr?.recipe?.narrativePov || tr?.manifest?.narrativePov || "",
                    adaptation: ref.adaptation || "",
                    adaptationPath: nextCh.adaptationPath || "",
                    adaptationFormat: ref.adaptationFormat || "",
                    chapterKey: nextCh.key,
                    chapterTitle: nextCh.adaptationTitle || nextCh.title,
                    seq: nextCh.seq || (curIdx + 2),
                    useAdaptation: Boolean(nextCh.hasAdaptation),
                    canvasId: nextCh.canvasId || "",
                    prevHandoffSummary: prevSummary,
                  },
                });
              } catch (e) {
                toast(e?.message || "跳转下一章失败", { type: "error" });
              }
            },
          }, "➡️ 下一章")
        )
      ));
    } else if (node.articleChapterPath) {
      const shortPath = String(node.articleChapterPath).split("/").pop() || node.articleChapterPath;
      wrap.appendChild(el("div", { class: "pc-art-link-banner" },
        el("div", { class: "row", style: { gap: "6px", alignItems: "center", minWidth: "0", flex: "1" } },
          el("span", null, "📖"),
          el("span", { class: "pc-art-link-path", title: node.articleChapterPath }, `来自文章：${shortPath}`)
        ),
        el("div", { class: "row", style: { gap: "4px", flexWrap: "wrap" } },
          el("button", {
            type: "button",
            class: "pc-link-btn",
            style: { fontSize: "11px" },
            title: "跳回文章工作台编辑本章正文",
            onClick: () => ctx?.go?.("article", { openVaultFile: node.articleChapterPath }),
          }, "编辑"),
          el("button", {
            type: "button",
            class: "pc-link-btn",
            style: { fontSize: "11px" },
            title: "从文章 .md 重新拉取最新正文",
            onClick: async () => {
              try {
                const [{ parseFrontmatterQuick }, fr] = await Promise.all([
                  import("./article-novel-book.js"),
                  api("GET", `/api/article/vault/file?path=${encodeURIComponent(node.articleChapterPath)}`),
                ]);
                const { body } = parseFrontmatterQuick(fr?.content || "");
                node.novelText = body.trim();
                recordEdit(false);
                renderWorkspace();
                inkFeedback("已同步最新正文");
              } catch (e) {
                toast(e?.message || "同步失败", { type: "error" });
              }
            },
          }, "🔄 同步"),
          node.articleBookDir ? el("button", {
            type: "button",
            class: "pc-link-btn",
            style: { fontSize: "11px" },
            title: "打开本书目控制台",
            onClick: () => ctx?.go?.("article", { openVaultFile: `${node.articleBookDir}/00-目录.md` }),
          }, "书目") : null,
          node.articleBookDir ? el("button", {
            type: "button",
            class: "btn btn-sm",
            style: { fontSize: "11px", height: "22px", padding: "0 8px" },
            title: "保存本章进度并一键开启下一章画布",
            onClick: async () => {
              try {
                await syncCurrentChapterToProject({ silent: true });
                const [mod, br] = await Promise.all([
                  import("./article-novel-book.js"),
                  api("GET", `/api/article/novel/book?dir=${encodeURIComponent(node.articleBookDir)}`),
                ]);
                const chs = br?.chapters || [];
                const curIdx = chs.findIndex((c) => c.path === node.articleChapterPath);
                const nextCh = curIdx >= 0 ? chs[curIdx + 1] : null;
                if (!nextCh) {
                  toast("已经是本书最后一章啦！");
                  return;
                }
                let nextPath = nextCh.path;
                if (!nextCh.materialized || !nextPath) {
                  const er = await api("POST", "/api/article/novel/extract-chapters", { bookDir: node.articleBookDir, indices: [nextCh.segmentIndex] });
                  nextPath = er?.extracted?.[0];
                }
                if (!nextPath) return;
                const prevSummary = buildPreviousContextFromEpisodes(node.episodes || []);
                await mod.launchChapterToComic({
                  ctx,
                  chapterPath: nextPath,
                  chapterTitle: nextCh.title,
                  bookDir: node.articleBookDir,
                  bookTitle: br?.meta?.title || node.articleBookDir,
                  seq: nextCh.seq,
                  assetKitId: br?.meta?.assetKitId || "",
                  defaultStyleId: br?.meta?.defaultStyleId || "",
                  narrativePov: br?.meta?.narrativePov || "",
                  adaptStyle: br?.meta?.adaptStyle || "",
                  canvasId: nextCh.canvasId || "",
                  prevHandoffSummary: prevSummary,
                  skipAssetPrompt: true,
                });
              } catch (e) {
                toast(e?.message || "跳转下一章失败", { type: "error" });
              }
            },
          }, "➡️ 下一章") : null
        )
      ));
    }

    const titleIn = el("input", {
      class: "input",
      type: "text",
      value: node.novelTitle || "",
      placeholder: "书名 / 企划名（如：凡人修仙传）",
      style: { flex: "1", minWidth: "0" },
    });
    titleIn.addEventListener("change", () => {
      node.novelTitle = titleIn.value.trim();
      const bNode = findConnectedNode(node.id, "novel_bible");
      if (bNode && !bNode.novelTitle) bNode.novelTitle = node.novelTitle;
      recordEdit(false);
    });

    const fileInput = el("input", { type: "file", accept: ".txt,.md,.markdown", hidden: true });
    const importBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      disabled: isImporting,
      title: "导入任意大小 .txt / .md 小说（支持几百万字非结构化全本与 UTF-8/GBK 编码，自动建索引零卡顿）",
      onClick: () => fileInput.click(),
    }, isImporting ? "⏳ 索引中…" : "📂 导入小说");

    fileInput.addEventListener("change", async () => {
      const f = fileInput.files?.[0];
      fileInput.value = "";
      if (f) await importNovelFileIntoNode(node, f);
    });

    // Mounted Long-Novel Navigator Card (shown when a large/million-word book is attached)
    let bookCard = null;
    if (node.bookId) {
      const hasMoreNext = node.bookTotalRunes > 0 && node.sliceEndRune < node.bookTotalRunes;
      bookCard = el("div", { class: "pc-novel-book-banner col", style: { gap: "6px" } },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px" } },
          el("span", { style: { fontSize: "11.5px", fontWeight: "600", color: "var(--accent)" } },
            `📚 全本书源：${formatRuneCount(node.bookTotalRunes)}（${node.bookSegmentCount || 1} 片区）`
          ),
          el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
            el("button", { type: "button", class: "pc-link-btn", onClick: () => openSwitchHistoryBookModal(node) }, "换书"),
            el("button", {
              type: "button",
              class: "pc-link-btn",
              title: "解绑全本书源，仅保留下方当前选段文本",
              onClick: () => {
                node.bookId = "";
                node.bookTotalRunes = 0;
                node.sliceLabel = "";
                recordEdit(true);
              },
            }, "解绑")
          )
        ),
        el("div", { class: "muted mono", style: { fontSize: "11px" } },
          `当前选段：${node.sliceLabel || `${formatNovelCharCount(node.novelText)}`}`
        ),
        el("div", { class: "row", style: { gap: "5px", flexWrap: "wrap" } },
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            onClick: () => openBookNavigatorModal(node),
          }, "🔍 选段 / 全书搜名场面"),
          hasMoreNext ? el("button", {
            type: "button",
            class: "btn btn-sm",
            title: "顺序切入紧邻的下一段原文继续做连载推文，并自动开启角色设定增量合并",
            onClick: async () => {
              try {
                const nextReq = buildNextSliceRequestPayload(node, node.sliceEndRune, node.sliceWindowRunes || 12000);
                const res = await api("POST", `/api/canvas/novel/books/${encodeURIComponent(node.bookId)}/slice`, nextReq);
                await switchChapterSliceAndHydrateNodes(node, res, { toastPrefix: "已接力切入下一章/段" });
                node.incrementalBible = true;
                recordEdit(true);
              } catch (e) {
                toast(e?.message || "切入下一段失败");
              }
            },
          }, "⏭ 接力下一段") : null
        )
      );
    }

    const charBadge = el("span", { class: "muted mono", style: { fontSize: "11px" } }, formatNovelCharCount(node.novelText));

    const textPreviewTa = el("textarea", {
      class: "textarea",
      rows: node.bookId ? "3" : "4",
      style: { minHeight: node.bookId ? "64px" : "82px", maxHeight: "128px", fontSize: "12px", lineHeight: "1.5" },
      placeholder: "粘贴章节/片段，或点击右上「📂 导入小说」挂载百万字 .txt / .md 全本（支持无章回非结构化文本）…",
    });
    textPreviewTa.value = node.novelText || "";
    textPreviewTa.addEventListener("input", () => {
      node.novelText = textPreviewTa.value;
      charBadge.textContent = formatNovelCharCount(node.novelText);
    });
    textPreviewTa.addEventListener("change", async () => {
      clearDemoOrMarkStaleOnTextChange(node);
      if ([...node.novelText].length > LARGE_NOVEL_THRESHOLD_RUNES && !node.bookId) {
        try {
          const imp = await api("POST", "/api/canvas/novel/books/import", {
            title: node.novelTitle || "长篇小说",
            text: node.novelText,
            windowRunes: node.sliceWindowRunes || 12000,
          });
          applySliceResultToSourceNode(node, imp.book, imp.initialSlice);
          toast(`超长文本已自动转为高速书源索引（全书 ${formatRuneCount(imp.book?.totalRunes)}）`);
        } catch {}
      }
      recordEdit(true);
    });
    textPreviewTa.addEventListener("wheel", (e) => {
      if (textPreviewTa.scrollHeight > textPreviewTa.clientHeight + 2) e.stopPropagation();
    }, { passive: true });

    // Split count: AI Recommended vs Custom N vs Single (#318)
    const splitVal = getSplitSelectValue(node);
    const splitSel = el("select", { class: "select select-sm", style: { flex: "1" } },
      el("option", { value: "episodes_auto", selected: splitVal === "episodes_auto" }, "✨ AI 推荐段数（按剧情连贯自适应）"),
      el("option", { value: "episodes_custom", selected: splitVal === "episodes_custom" }, "多集拆解 · 自填段数"),
      el("option", { value: "single", selected: splitVal === "single" }, "单篇高能推文（1 篇精华）")
    );
    splitSel.addEventListener("change", () => {
      applySplitSelectValue(node, splitSel.value);
      recordEdit(true);
    });

    const epCntIn = el("input", {
      class: "input",
      type: "number",
      min: "2",
      max: "15",
      value: String(node.episodeCount || 3),
      style: { width: "58px", padding: "4px 6px" },
      title: "将当前选段拆分为几集连载推文（2~15 集）",
    });
    epCntIn.addEventListener("change", () => {
      node.episodeCount = clampInt(epCntIn.value, 2, 15, 3);
      epCntIn.value = String(node.episodeCount);
      recordEdit(false);
    });

    // Per-episode image count: AI Recommended vs Custom M (#318)
    const imgModeSel = el("select", { class: "select select-sm", style: { flex: "1" } },
      el("option", { value: "auto", selected: node.imageCountMode !== "custom" }, "✨ 每集张数 · AI 推荐"),
      el("option", { value: "custom", selected: node.imageCountMode === "custom" }, "每集张数 · 自填")
    );
    imgModeSel.addEventListener("change", () => {
      node.imageCountMode = imgModeSel.value === "custom" ? "custom" : "auto";
      recordEdit(true);
    });

    const imgCntIn = el("input", {
      class: "input",
      type: "number",
      min: "1",
      max: "20",
      value: String(node.defaultImageCount || 7),
      style: { width: "58px", padding: "4px 6px" },
      title: "默认每集图片张数（1~20 张）",
    });
    imgCntIn.addEventListener("change", () => {
      node.defaultImageCount = clampInt(imgCntIn.value, 1, 20, 7);
      imgCntIn.value = String(node.defaultImageCount);
      recordEdit(false);
    });

    const povSel = el("select", { class: "select select-sm", style: { width: "100%" } },
      ...NOVEL_POV_OPTIONS.map(([val, lbl]) => el("option", { value: val, selected: (node.narrativePov || "first_person") === val }, lbl))
    );
    povSel.addEventListener("change", () => {
      node.narrativePov = povSel.value;
      const bNode = findConnectedNode(node.id, "novel_bible");
      if (bNode) bNode.narrativePov = node.narrativePov;
      recordEdit(false);
    });

    const adaptStyleSel = el("select", { class: "select select-sm", style: { width: "100%" }, title: "选择改编节奏风格" },
      ...NOVEL_ADAPT_STYLE_OPTIONS.map(([val, lbl]) => el("option", { value: val, selected: (node.adaptStyle || "viral_hook") === val }, lbl))
    );
    adaptStyleSel.addEventListener("change", () => {
      node.adaptStyle = adaptStyleSel.value;
      recordEdit(false);
    });

    const incCheckbox = el("input", {
      type: "checkbox",
      checked: Boolean(node.incrementalBible),
      onChange: () => {
        node.incrementalBible = incCheckbox.checked;
        recordEdit(false);
      },
    });
    const incLabel = el("label", {
      class: "row muted",
      style: { gap: "5px", alignItems: "center", fontSize: "11px", cursor: "pointer" },
      title: "开启后，拆解新片段时保留已有角色的外貌与定妆图，仅增量补充新登场的人物/道具/场景",
    }, incCheckbox, el("span", null, "连载增量合并设定（保留老角色定妆，追加新出场设定）"));

    const analyzeBtn = el("button", {
      type: "button",
      class: "btn btn-sm btn-primary",
      style: { flex: "1" },
      disabled: isAnalyzing,
      onClick: () => { void runNovelAnalyze(node, { modelRefOverride: state.assistantModelRef || node.modelRef || "" }); },
    }, isAnalyzing ? "✨ 正在拆解…" : "✨ AI 拆解设定与分集");

    const expandStudioBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      title: "打开全屏原文与分集审稿台，同屏精修原文、调整 AI 推荐策略与逐集大纲",
      onClick: () => openSourceReviewStudio(node),
    }, "⛶ 全屏审稿");

    const nextChapterBtn = (Array.isArray(node.episodes) && node.episodes.length > 0) ? el("button", {
      type: "button",
      class: "btn btn-sm",
      title: "封存本章分段并自动复用角色与场景设定（含定妆图与统一画风），继续制作下一章",
      onClick: () => openContinueNextChapterModal(node),
    }, "📖 续做下一章") : null;

    const epList = el("div", { class: "col pc-novel-ep-list", style: { gap: "5px" } });
    const episodes = Array.isArray(node.episodes) ? node.episodes : [];
    episodes.forEach((ep, idx) => {
      const chk = el("input", {
        type: "checkbox",
        checked: ep.enabled !== false,
        onChange: () => {
          ep.enabled = chk.checked;
          recordEdit(true);
        },
      });
      epList.appendChild(el("div", { class: "pc-novel-ep-row" + (ep.enabled === false ? " is-off" : "") },
        chk,
        el("button", {
          type: "button",
          class: "pc-novel-ep-main",
          title: [ep.topic, ep.openingHook ? `开场钩：${ep.openingHook}` : "", ep.payoff ? `兑现：${ep.payoff}` : "", ep.cliffhanger ? `断章：${ep.cliffhanger}` : ""].filter(Boolean).join("\n"),
          onClick: () => openSourceReviewStudio(node, { focusEpId: ep.id }),
        },
          el("span", { class: "pc-novel-ep-idx mono" }, `E${idx + 1}`),
          ep.sourceLabel ? el("span", { class: "badge", style: { fontSize: "10px", padding: "0 4px", flexShrink: "0" } }, ep.sourceLabel) : null,
          el("span", { class: "pc-novel-ep-title" }, ep.topic || "点击进入全屏审稿台填写标题"),
          el("span", { class: "badge mono" }, `${ep.imageCount || 7}图`)
        ),
        episodes.length > 1 ? el("button", {
          type: "button",
          class: "icon-btn",
          title: "删除本集",
          onClick: () => {
            node.episodes.splice(idx, 1);
            recordEdit(true);
          },
        }, "×") : null
      ));
    });

    const pacingNoteEl = node.aiPacingReason
      ? el("div", { class: "pc-novel-pacing-note", style: { fontSize: "11px", padding: "5px 8px" } }, `✨ ${node.aiPacingReason}`)
      : null;

    const upstreamLinkBar = linkedBookNode
      ? el("div", { class: "pc-novel-upstream-bar row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px" } },
          el("span", { style: { fontSize: "11.5px", minWidth: "0", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" } },
            (() => {
              const bkTitle = linkedBookNode.novelTitle || node.novelTitle || "未命名小说";
              const rawLbl = String(linkedBookNode.sliceLabel || node.sliceLabel || "").split("（")[0].trim();
              const seqNum = linkedBookNode.chapterSeq || node.chapterSeq || 1;
              const chTag = rawLbl && rawLbl.length <= 18 ? rawLbl : `第 ${seqNum} 章`;
              return `🔗 书源：《${bkTitle}》 · ${chTag}`;
            })()
          ),
          linkedBookNode.bookId
            ? el("button", {
                type: "button",
                class: "pc-link-btn",
                style: { flexShrink: "0" },
                onClick: () => openBookNavigatorModal(linkedBookNode, () => renderWorkspace()),
              }, "🔍 换选段")
            : el("button", {
                type: "button",
                class: "pc-link-btn",
                style: { flexShrink: "0" },
                onClick: () => { void openNovelBookManagerModal(linkedBookNode); },
              }, "📚 书库")
        )
      : null;

    const splitShort = splitVal === "single" ? "单篇精华" : (splitVal === "episodes_custom" ? `${node.episodeCount || 3}集` : "AI段数");
    const imgCntShort = node.imageCountMode === "custom" ? `${node.defaultImageCount || 7}图/集` : "AI张数";
    const povShort = (node.narrativePov || "first_person") === "third_person" ? "第三人称" : "第一人称";
    const srcAdvDrawer = buildNodeAdvancedDrawer(
      node.id,
      "⚙️ 改编参数定制",
      `${splitShort} · ${imgCntShort} · ${povShort}`,
      () => { if (typeof drawEdges === "function") drawEdges(); },
      el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
        splitSel,
        splitVal === "episodes_custom" ? epCntIn : null
      ),
      el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
        imgModeSel,
        node.imageCountMode === "custom" ? imgCntIn : null
      ),
      povSel,
      adaptStyleSel,
      incLabel
    );

    const isApAnalyzing = Boolean(
      activeAutopilotSession?.running
      && activeAutopilotSession?.phase === "analyzing"
      && (!activeAutopilotSession.bookId || activeAutopilotSession.bookId === (linkedBookNode?.bookId || node.bookId || ""))
    );
    const liveAnalyzeBanner = (isAnalyzing || isApAnalyzing)
      ? el("div", { class: "pc-node-live-stage-banner" },
          el("span", null, activeAutopilotSession?.stage || "✨ AI 正在通读本章原文，提取剧情爽点、人物设定与分集大纲…")
        )
      : null;

    appendNodes(wrap,
      !linkedBookNode ? fileInput : null,
      upstreamLinkBar,
      !linkedBookNode ? el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
        titleIn,
        importBtn,
        el("button", { type: "button", class: "btn btn-sm", title: "管理小说书库", onClick: () => { void openNovelBookManagerModal(node); } }, "📚"),
        el("button", { type: "button", class: "btn btn-sm", title: "在左侧独立拆分出「📚 小说导入与管理」节点", onClick: () => spawnUpstreamBookNode(node) }, "拆分节点")
      ) : null,
      !linkedBookNode ? bookCard : null,
      el("div", { class: "col", style: { gap: "4px" } },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
          el("span", { class: "muted", style: { fontSize: "11.5px" } }, (linkedBookNode?.bookId || node.bookId) ? "本章待拆解选段原文" : "本章原文（可直接粘贴，或在左侧节点导入全书）"),
          el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
            charBadge,
            el("button", { type: "button", class: "pc-link-btn", onClick: () => openSourceReviewStudio(node) }, "⛶ 展开/追加章")
          )
        ),
        textPreviewTa
      ),
      el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } }, analyzeBtn, expandStudioBtn, !linkedBookNode ? nextChapterBtn : null),
      liveAnalyzeBanner,
      srcAdvDrawer,
      pacingNoteEl,
      el("div", { class: "col", style: { gap: "4px", marginTop: "2px" } },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
          el("span", { class: "muted", style: { fontSize: "11.5px", fontWeight: "600" } }, `已拆解推文分集 (${episodes.filter((x) => x.enabled !== false).length}/${episodes.length})`),
          el("button", {
            type: "button",
            class: "pc-link-btn",
            onClick: () => {
              node.episodes = node.episodes || [];
              const newEp = {
                id: shortId("tp"),
                index: node.episodes.length,
                topic: `第 ${node.episodes.length + 1} 集：新增高潮剧情`,
                openingHook: "",
                angle: "",
                sourceExcerpt: "",
                payoff: "",
                cliffhanger: "",
                suspense: "",
                imageCount: node.defaultImageCount || 7,
                enabled: true,
                status: "pending",
              };
              node.episodes.push(newEp);
              recordEdit(true);
              openSourceReviewStudio(node, { focusEpId: newEp.id });
            },
          }, "＋ 新增一集")
        ),
        episodes.length ? epList : el("div", { class: "muted", style: { fontSize: "11.5px", padding: "6px 0" } }, "点击上方「AI 拆解设定与分集」或「⛶ 展开」审阅原文与分集")
      )
    );
    return [wrap];
  }

  // ==================== Node 2: Consistency World Bible + Fullscreen Casting Studio (#314) ====================
  const KIND_META = {
    character: { label: "人物", icon: "👤", role: "角色长相", defLayout: "IP-002", defRatio: "4:3" },
    prop: { label: "关键道具", icon: "🗡️", role: "服装道具", defLayout: "", defRatio: "1:1" },
    scene: { label: "核心场景", icon: "🏯", role: "场景氛围", defLayout: "", defRatio: "3:4" },
  };

  function assetJobKey(nodeId, kind, itemId) {
    return `${nodeId}:${kind}:${itemId}`;
  }

  function isJobInFlightStatus(st) {
    return st === "submitting" || st === "queued" || st === "running";
  }

  function isJobActiveStatus(st) {
    return isJobInFlightStatus(st) || st === "batch_waiting";
  }

  function formatElapsedSec(startedAt) {
    if (!startedAt) return "0s";
    const sec = Math.max(1, Math.floor((Date.now() - startedAt) / 1000));
    if (sec >= 60) {
      const m = Math.floor(sec / 60);
      const s = String(sec % 60).padStart(2, "0");
      return `${m}:${s}`;
    }
    return `${sec}s`;
  }

  function bindAutoGrowAssetTa(ta, minHeight = 108, maxHeight = 320) {
    const resize = () => {
      if (!ta) return;
      ta.style.height = "auto";
      ta.style.height = `${Math.min(maxHeight, Math.max(minHeight, ta.scrollHeight + 2))}px`;
    };
    ta.addEventListener("input", resize);
    ta.addEventListener("wheel", (e) => {
      if (ta.scrollHeight > ta.clientHeight + 2) e.stopPropagation();
    }, { passive: true });
    requestAnimationFrame(resize);
    return resize;
  }

  let vaultPersistTimer = null;
  function getActiveNovelProjectCached() {
    const pid = getActiveProjectId();
    if (pid && projectsById.has(pid)) return projectsById.get(pid);
    if (activeBibleStudio && typeof activeBibleStudio.getActiveProject === "function") {
      return activeBibleStudio.getActiveProject();
    }
    return null;
  }

  function persistProjectVaultSilent(proj = null, { immediate = false } = {}) {
    const target = proj || getActiveNovelProjectCached();
    if (!target?.id) return;
    const doSave = async () => {
      try {
        const res = await api("POST", "/api/canvas/novel/projects", target);
        if (res?.project?.id) {
          projectsById.set(res.project.id, res.project);
          if (activeBibleStudio && typeof activeBibleStudio.syncProjectSilent === "function") {
            activeBibleStudio.syncProjectSilent(res.project);
          }
        }
      } catch {
        // Silent background persist; user can still retry via explicit save.
      }
    };
    if (immediate) {
      if (vaultPersistTimer) {
        clearTimeout(vaultPersistTimer);
        vaultPersistTimer = null;
      }
      void doSave();
      return;
    }
    if (vaultPersistTimer) clearTimeout(vaultPersistTimer);
    vaultPersistTimer = setTimeout(() => {
      vaultPersistTimer = null;
      void doSave();
    }, 350);
  }

  function findProjectVaultAssetItem(kind, itemId) {
    const proj = getActiveNovelProjectCached();
    if (!proj?.vault || !itemId) return null;
    const list = kind === "character" ? proj.vault.characters : (kind === "prop" ? proj.vault.props : proj.vault.scenes);
    return (list || []).find((x) => x.id === itemId) || null;
  }

  function findBibleNodeById(nodeId) {
    const found = (state.graph.nodes || []).find((n) => n.id === nodeId && n.type === "novel_bible") || null;
    if (found) return found;
    if (activeBibleStudio?.nodeId === nodeId && activeBibleStudio?.bibleNode) {
      return activeBibleStudio.bibleNode;
    }
    return null;
  }

  function findBibleAssetItem(bibleNode, kind, itemId) {
    if (bibleNode && itemId) {
      const list = kind === "character" ? bibleNode.characters : (kind === "prop" ? bibleNode.props : bibleNode.scenes);
      const hit = (list || []).find((x) => x.id === itemId);
      if (hit) return hit;
    }
    return findProjectVaultAssetItem(kind, itemId);
  }

  function getAssetDescText(kind, item) {
    if (!item) return "";
    if (kind === "character") {
      syncCharacterActiveLookFields(item);
      const activeLk = (item.looks || []).find((l) => l.id === item.activeLookId) || item.looks?.[0];
      return [activeLk?.appearance || item.appearance, item.wardrobe ? `当前服饰：${item.wardrobe}` : ""].filter(Boolean).join("；");
    }
    return String(item.description || "");
  }

  function resolveCharacterLookMetaForGeneration(item) {
    if (!item) return { lookId: "", lookLabel: "", baseFeatures: "", baseRefPath: "", lockBaseRef: false };
    syncCharacterActiveLookFields(item);
    const looks = item.looks || [];
    const active = looks.find((l) => l.id === item.activeLookId) || looks[0];
    const primaryRefPath = String(looks[0]?.refSpecs?.[0]?.path || looks[0]?.refSpecs?.[0]?.localPath || "").trim();
    const isSecondaryLook = Boolean(active && looks[0] && active.id !== looks[0].id);
    const lockBaseRef = Boolean(isSecondaryLook && active.lockBaseRef !== false && primaryRefPath);
    return {
      lookId: active?.id || "look_1",
      lookLabel: active?.label || "默认常态",
      baseFeatures: String(item.baseFeatures || "").trim(),
      baseRefPath: lockBaseRef ? primaryRefPath : "",
      lockBaseRef,
    };
  }

  function openAddCharacterLookModal(bibleNode, ch, onDone = null) {
    syncCharacterActiveLookFields(ch);
    const looks = ch.looks || [];
    const hasPrimaryRef = Boolean(looks[0]?.refSpecs?.[0]?.path || looks[0]?.refSpecs?.[0]?.localPath);
    const labelIn = el("input", {
      class: "input",
      placeholder: "例如：十四岁七玄门青衫 / 夜行黑斗篷 / 筑基期道袍",
    });
    const periodIn = el("input", {
      class: "input",
      placeholder: "阶段或场景标签（如：七玄门入门期 / 潜行夜战）",
    });
    const appTa = el("textarea", {
      class: "textarea",
      rows: "4",
      placeholder: "填写该时期/场景的年龄体态、发型发饰与全身服饰配色材质（五官骨相会自动沿用角色恒定特征）…",
      value: ch.appearance || "",
    });
    const lockChk = el("input", { type: "checkbox", checked: true });
    const body = el("div", { class: "col", style: { gap: "10px", minWidth: "min(480px, 88vw)" } },
      el("div", { class: "muted", style: { fontSize: "12px", lineHeight: "1.55" } },
        `为「${ch.name || "角色"}」新增一套独立时期或场景造型。不同章节可激活不同默认造型，同一集的不同分镜也可在审片台按页切换造型！`
      ),
      el("label", { class: "pc-xhs-field" }, el("span", null, "造型名称（必填）"), labelIn),
      el("label", { class: "pc-xhs-field" }, el("span", null, "适用时期 / 场景标签"), periodIn),
      el("label", { class: "pc-xhs-field" }, el("span", null, "本套造型外貌与服饰描述"), appTa),
      el("label", { class: "row", style: { gap: "6px", alignItems: "center", fontSize: "12px", cursor: "pointer" } },
        lockChk,
        el("span", null, hasPrimaryRef
          ? "🔗 生成此造型定妆图时，自动垫入首套主定妆图锁定五官神韵（换装/成长不换脸 · 推荐）"
          : "🔗 锁定首套主定妆脸部神韵（首套定妆图生成后自动生效）")
      )
    );
    showModal(`🎭 新增角色时期/场景造型 · ${ch.name || "角色"}`, body, [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
      el("button", {
        type: "button",
        class: "btn btn-primary",
        onClick: () => {
          const lbl = labelIn.value.trim();
          if (!lbl) {
            toast("请填写造型名称（如：十四岁青衫 / 夜行装）");
            return;
          }
          const newId = `look_${looks.length + 1}_${Math.random().toString(36).slice(2, 5)}`;
          ch.looks.push({
            id: newId,
            label: lbl,
            periodTag: periodIn.value.trim(),
            appearance: appTa.value.trim() || ch.appearance || "",
            lockBaseRef: lockChk.checked,
            refSpecs: [],
          });
          ch.activeLookId = newId;
          syncCharacterActiveLookFields(ch);
          recordEdit(false);
          closeModal();
          if (typeof onDone === "function") onDone();
          pulseAnchor();
        },
      }, "＋ 添加并切换至此造型"),
    ]);
    requestAnimationFrame(() => labelIn.focus());
  }

  function openAddSceneVariantModal(bibleNode, sc, onDone = null) {
    sc.variants = Array.isArray(sc.variants) ? sc.variants : [];
    const labelIn = el("input", { class: "input", placeholder: "例如：雨夜战损态 / 灯火庆典态 / 清晨薄雾" });
    const descTa = el("textarea", {
      class: "textarea",
      rows: "3",
      placeholder: "描述同一主场景在该状态下的光影、天气或陈设变化（勿写人物）…",
      value: sc.description || "",
    });
    showModal(`🏯 新增场景状态变体 · ${sc.name || "场景"}`, el("div", { class: "col", style: { gap: "10px", minWidth: "min(440px, 86vw)" } },
      el("label", { class: "pc-xhs-field" }, el("span", null, "状态变体名称"), labelIn),
      el("label", { class: "pc-xhs-field" }, el("span", null, "环境与光影变化描述"), descTa)
    ), [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
      el("button", {
        type: "button",
        class: "btn btn-primary",
        onClick: () => {
          const lbl = labelIn.value.trim();
          if (!lbl) {
            toast("请填写场景变体名称");
            return;
          }
          sc.variants.push({
            id: `var_${sc.variants.length + 1}_${Math.random().toString(36).slice(2, 5)}`,
            label: lbl,
            description: descTa.value.trim(),
            refSpecs: [],
          });
          recordEdit(false);
          closeModal();
          if (typeof onDone === "function") onDone();
          pulseAnchor();
        },
      }, "保存变体"),
    ]);
    requestAnimationFrame(() => labelIn.focus());
  }

  function renderCharacterLookBar(bibleNode, ch, { compact = false, onChanged = null } = {}) {
    syncCharacterActiveLookFields(ch);
    const looks = ch.looks || [];
    const bar = el("div", { class: "pc-novel-look-bar" + (compact ? " is-compact" : "") });
    looks.forEach((lk, idx) => {
      const isAct = lk.id === ch.activeLookId;
      const hasLkRef = Boolean(lk.refSpecs?.[0]?.path || lk.refSpecs?.[0]?.localPath);
      const chip = el("button", {
        type: "button",
        class: "pc-novel-look-chip" + (isAct ? " is-active" : ""),
        title: `${lk.label}${lk.periodTag ? `（${lk.periodTag}）` : ""}${hasLkRef ? " · 已锁图" : " · 待锁图"}\n${lk.appearance || ""}`,
        onClick: (ev) => {
          ev.stopPropagation();
          ch.activeLookId = lk.id;
          syncCharacterActiveLookFields(ch);
          recordEdit(false);
          if (typeof onChanged === "function") onChanged();
        },
      }, `${isAct ? "✓ " : ""}${lk.label || `造型${idx + 1}`}${hasLkRef ? " 🔒" : ""}`);
      bar.appendChild(chip);

      if (!compact && isAct && idx > 0) {
        bar.appendChild(el("button", {
          type: "button",
          class: "icon-btn",
          style: { fontSize: "11px", padding: "0 4px" },
          title: `删除造型「${lk.label}」`,
          onClick: (ev) => {
            ev.stopPropagation();
            ch.looks.splice(idx, 1);
            ch.activeLookId = ch.looks[0]?.id || "look_1";
            syncCharacterActiveLookFields(ch);
            recordEdit(false);
            if (typeof onChanged === "function") onChanged();
          },
        }, "×"));
      }
    });
    bar.appendChild(el("button", {
      type: "button",
      class: "pc-novel-look-chip is-add",
      title: "为同一角色添加新时期/新场景造型（支持参考主定妆图锁脸换装）",
      onClick: (ev) => {
        ev.stopPropagation();
        openAddCharacterLookModal(bibleNode, ch, onChanged);
      },
    }, compact ? "＋造型" : "＋ 新时期/场景造型"));
    return bar;
  }

  function collectAllBibleEntries(bibleNode) {
    if (!bibleNode) return [];
    const out = [];
    (bibleNode.characters || []).forEach((item, idx) => out.push({ kind: "character", item, idx }));
    (bibleNode.props || []).forEach((item, idx) => out.push({ kind: "prop", item, idx }));
    (bibleNode.scenes || []).forEach((item, idx) => out.push({ kind: "scene", item, idx }));
    return out;
  }

  function collectLockedLightboxItems(bibleNode) {
    const entries = [...collectAllBibleEntries(bibleNode)];
    const proj = getActiveNovelProjectCached();
    if (proj?.vault) {
      const seen = new Set(entries.map(({ kind, item }) => `${kind}:${item.id}`));
      const addVault = (kind, list) => {
        (list || []).forEach((item, idx) => {
          const k = `${kind}:${item.id}`;
          if (!seen.has(k)) {
            seen.add(k);
            entries.push({ kind, item, idx });
          }
        });
      };
      addVault("character", proj.vault.characters);
      addVault("prop", proj.vault.props);
      addVault("scene", proj.vault.scenes);
    }
    return entries
      .map(({ kind, item }) => {
        const path = item.refSpecs?.[0]?.path || item.refSpecs?.[0]?.localPath || "";
        if (!path) return null;
        const meta = KIND_META[kind] || KIND_META.character;
        return {
          key: `${kind}:${item.id}`,
          path,
          thumb: path,
          title: `${meta.icon} ${meta.label}定妆 · ${item.name || meta.label}${item.roleTag ? `（${item.roleTag}）` : ""}`,
        };
      })
      .filter(Boolean);
  }

  function openBibleAssetLightbox(bibleNode, kind, itemId) {
    const items = collectLockedLightboxItems(bibleNode);
    if (!items.length) return;
    const idx = Math.max(0, items.findIndex((x) => x.key === `${kind}:${itemId}`));
    openMediaLightbox({
      items,
      index: idx,
      title: `${bibleNode.novelTitle || "角色与场景设定"} · 定妆基准图`,
    });
  }

  function resolveEffectiveAssetVisual(bibleNode, kind, item) {
    const dirNode = findConnectedNode(bibleNode.id, "novel_director");
    const meta = KIND_META[kind] || KIND_META.character;
    const modelRef = state.modelRef || bibleNode.imageModelRef || dirNode?.modelRef || modRes?.defaultModel || "site:gpt-image-2.6";
    const style = resolveCanonicalNovelStyle(bibleNode, dirNode);
    const resolution = bibleNode.resolution || dirNode?.resolution || "1k";
    const layout = String(item?.layout || meta.defLayout || "").trim();
    const ratio = String(item?.ratio || meta.defRatio || "3:4").trim();
    return { dirNode, modelRef, style, resolution, layout, ratio };
  }

  function hasAnyInFlightAssetJob() {
    for (const j of assetJobs.values()) {
      if (isJobActiveStatus(j.status)) return true;
    }
    return batchSession.active && batchSession.pending.length > 0;
  }

  function notifyAssetProgressUI({ structural = false } = {}) {
    if (activeBibleStudio) {
      if (structural) activeBibleStudio.paintAll();
      else activeBibleStudio.refreshLiveSlots();
    } else {
      renderWorkspace();
    }
  }

  function ensureElapsedTicker() {
    if (elapsedTickTimer) return;
    elapsedTickTimer = setInterval(() => {
      if (!hasAnyInFlightAssetJob()) {
        clearInterval(elapsedTickTimer);
        elapsedTickTimer = null;
        return;
      }
      document.querySelectorAll("[data-bible-elapsed-key]").forEach((node) => {
        const key = node.dataset.bibleElapsedKey;
        const job = assetJobs.get(key);
        if (job && isJobInFlightStatus(job.status)) {
          node.textContent = formatElapsedSec(job.startedAt);
        }
      });
    }, 1000);
  }

  function scheduleAssetStatusPoll(delayMs = 1100) {
    clearTimeout(pollAssetTimer);
    if (!hasAnyInFlightAssetJob()) return;
    ensureElapsedTicker();
    pollAssetTimer = setTimeout(async () => {
      await syncActiveAssetRuns();
      if (hasAnyInFlightAssetJob()) {
        scheduleAssetStatusPoll(1200);
      }
    }, delayMs);
  }

  async function submitOneAssetJob(bibleNode, kind, item) {
    const key = assetJobKey(bibleNode.id, kind, item.id);
    const meta = KIND_META[kind] || KIND_META.character;
    const desc = getAssetDescText(kind, item);
    if (!String(item.name || "").trim() && !String(desc || "").trim()) {
      toast(`请先填写${meta.label}名称或外观特征描述`);
      return false;
    }
    const { modelRef, style, resolution, layout, ratio } = resolveEffectiveAssetVisual(bibleNode, kind, item);
    const lookMeta = kind === "character" ? resolveCharacterLookMetaForGeneration(item) : null;
    const job = {
      key,
      nodeId: bibleNode.id,
      kind,
      itemId: item.id,
      lookId: lookMeta?.lookId || "",
      lookLabel: lookMeta?.lookLabel || "",
      name: item.name || meta.label,
      refRole: meta.role,
      note: desc,
      runId: "",
      imageId: "",
      status: "submitting",
      startedAt: Date.now(),
      finishedAt: 0,
      remoteUrl: "",
      path: "",
      thumb: "",
      error: "",
      modelRef,
      style,
      layout,
      ratio,
    };
    assetJobs.set(key, job);
    ensureElapsedTicker();
    notifyAssetProgressUI({ structural: false });

    try {
      const res = await api("POST", "/api/canvas/novel/asset-image", {
        kind,
        id: item.id,
        name: item.name || "",
        roleTag: item.roleTag || "",
        baseFeatures: lookMeta?.baseFeatures || "",
        lookId: lookMeta?.lookId || "",
        lookLabel: lookMeta?.lookLabel || "",
        baseRefPath: lookMeta?.baseRefPath || "",
        lockBaseRef: Boolean(lookMeta?.lockBaseRef),
        eraSpec: bibleNode.eraSpec || "",
        inscription: kind === "prop" ? String(item.inscription || "").trim() : "",
        description: desc,
        worldSummary: bibleNode.worldSummary || "",
        style,
        layout: item.layout || "",
        ratio: item.ratio || "",
        modelRef,
        resolution,
        wait: false,
      });
      job.runId = String(res?.runId || "");
      job.imageId = String(res?.imageId || "");
      job.status = String(res?.status || "queued");
      job.refRole = res?.refRole || meta.role;
      job.layout = res?.layout ?? job.layout;
      job.ratio = res?.ratio || job.ratio;
      job.modelRef = res?.modelRef || job.modelRef;
      notifyAssetProgressUI({ structural: false });
      scheduleAssetStatusPoll(500);
      return true;
    } catch (e) {
      job.status = "failed";
      job.error = e?.message || "提交定妆生图失败";
      job.finishedAt = Date.now();
      if (batchSession.active && batchSession.nodeId === bibleNode.id) {
        batchSession.failed++;
      }
      const permHandled = maybeHandleGenerationPermissionError(e, {
        stacked: true,
        styles: catalog?.styles || [],
        layouts: catalog?.layouts || [],
        resolution,
        actionLabel: "解锁并重试定妆生图",
        onRetry: () => { void triggerSingleAssetSheet(bibleNode, kind, item); },
      });
      if (permHandled) {
        if (batchSession.active && batchSession.nodeId === bibleNode.id) {
          batchSession.stopped = true;
        }
      } else {
        toast(job.error);
      }
      notifyAssetProgressUI({ structural: false });
      void pumpBatchQueue();
      return false;
    }
  }

  async function pumpBatchQueue() {
    if (!batchSession.active) return;
    const bNode = findBibleNodeById(batchSession.nodeId);
    if (!bNode || batchSession.stopped) {
      // Drain remaining pending items if stopped
      while (batchSession.pending.length > 0) {
        const next = batchSession.pending.shift();
        const k = assetJobKey(next.nodeId, next.kind, next.itemId);
        if (assetJobs.get(k)?.status === "batch_waiting") {
          assetJobs.delete(k);
        }
      }
    } else {
      let inFlight = 0;
      for (const j of assetJobs.values()) {
        if (j.nodeId === batchSession.nodeId && isJobInFlightStatus(j.status)) {
          inFlight++;
        }
      }
      while (inFlight < batchSession.concurrency && batchSession.pending.length > 0 && !batchSession.stopped) {
        const next = batchSession.pending.shift();
        const item = findBibleAssetItem(bNode, next.kind, next.itemId);
        const k = assetJobKey(next.nodeId, next.kind, next.itemId);
        if (!item) {
          assetJobs.delete(k);
          continue;
        }
        inFlight++;
        void submitOneAssetJob(bNode, next.kind, item);
      }
    }

    // Check if entire batch session reached quiescence
    let stillActive = batchSession.pending.length > 0;
    if (!stillActive) {
      for (const j of assetJobs.values()) {
        if (j.nodeId === batchSession.nodeId && isJobInFlightStatus(j.status)) {
          stillActive = true;
          break;
        }
      }
    }
    if (!stillActive && batchSession.active) {
      const { completed, total, failed, stopped } = batchSession;
      batchSession.active = false;
      notifyAssetProgressUI({ structural: false });
      if (stopped) {
        toast(`已停止后续排队（已完成 ${completed}/${total} 张）`);
      } else if (total > 0) {
        toast(failed > 0
          ? `批量定妆结束：成功 ${completed} 张，失败 ${failed} 张`
          : `🎉 批量定妆完成：共锁定 ${completed} 张设定基准图`);
      }
    }
  }

  async function syncActiveAssetRuns() {
    if (syncInFlight) return;
    const activeByRunId = new Map();
    for (const job of assetJobs.values()) {
      if (job.runId && isJobInFlightStatus(job.status)) {
        activeByRunId.set(job.runId, job);
      }
    }
    if (activeByRunId.size === 0) {
      if (batchSession.active) await pumpBatchQueue();
      return;
    }

    syncInFlight = true;
    let stateChanged = false;
    let terminalReached = false;
    try {
      const res = await api("POST", "/api/canvas/novel/asset-status", {
        runIds: [...activeByRunId.keys()],
      });
      const runsMap = res?.runs || {};
      for (const [rid, job] of activeByRunId.entries()) {
        const run = runsMap[rid];
        const im = run?.images?.[0];
        if (!im) continue;

        const nextStatus = String(im.status || job.status);
        const nextRemote = String(im.remoteUrl || "");
        const nextPath = String(im.path || "");
        const nextThumb = String(im.thumb || im.path || "");
        const nextErr = String(im.error || "");

        if (
          nextStatus !== job.status
          || nextRemote !== job.remoteUrl
          || nextPath !== job.path
          || nextErr !== job.error
        ) {
          stateChanged = true;
        }
        job.status = nextStatus;
        if (nextRemote) job.remoteUrl = nextRemote;
        if (nextPath) job.path = nextPath;
        if (nextThumb) job.thumb = nextThumb;
        if (nextErr) job.error = nextErr;

        if (nextStatus === "done" && nextPath) {
          job.finishedAt = job.finishedAt || Date.now();
          const bNode = findBibleNodeById(job.nodeId);
          const nodeList = bNode
            ? (job.kind === "character" ? bNode.characters : (job.kind === "prop" ? bNode.props : bNode.scenes))
            : null;
          const nodeItem = (nodeList || []).find((x) => x.id === job.itemId) || null;
          const vaultItem = findProjectVaultAssetItem(job.kind, job.itemId);
          const item = nodeItem || vaultItem;
          if (item) {
            const desc = getAssetDescText(job.kind, item);
            const newSpec = {
              path: nextPath,
              role: job.refRole,
              label: (job.kind === "character" && job.lookLabel && job.lookLabel !== "默认常态")
                ? `${item.name || job.name}（${job.lookLabel}）`
                : (item.name || job.name),
              note: desc,
            };
            const applySpecToItem = (target) => {
              if (!target) return;
              if (job.kind === "character") {
                syncCharacterActiveLookFields(target);
                const targetLk = (target.looks || []).find((l) => l.id === job.lookId) || (target.looks || []).find((l) => l.id === target.activeLookId) || target.looks?.[0];
                if (targetLk) {
                  targetLk.refSpecs = [JSON.parse(JSON.stringify(newSpec))];
                }
                syncCharacterActiveLookFields(target);
              } else {
                target.refSpecs = [JSON.parse(JSON.stringify(newSpec))];
              }
            };
            applySpecToItem(nodeItem);
            if (vaultItem && vaultItem !== nodeItem) {
              applySpecToItem(vaultItem);
            }
            // Protect newly generated casting sheets by defaulting connected source node to incremental Bible merge (#328).
            const sNodeDone = findConnectedNode(bNode?.id, "novel_source");
            if (sNodeDone && !sNodeDone.incrementalBible) {
              sNodeDone.incrementalBible = true;
            }
            recordEdit(false);
            if (nodeItem) {
              if (bNode?.presetId && bNode.presetId !== CUSTOM_BIBLE_ID && !String(bNode.presetId).startsWith("preset_")) {
                void syncBibleToLibrary(bNode, { silent: true });
              }
              if (getActiveProjectId()) {
                void syncCurrentChapterToProject({ silent: true });
              }
            } else if (vaultItem) {
              persistProjectVaultSilent(null, { immediate: true });
            }
            if (typeof autoSaveExecutedCanvas === "function") {
              void autoSaveExecutedCanvas({ reason: "novel_asset_done", triggerAIName: false });
            }
          }
          if (batchSession.active && batchSession.nodeId === job.nodeId) {
            batchSession.completed++;
          } else {
            toast(`✓ 已锁定「${item?.name || job.name}」定妆基准图`);
          }
          terminalReached = true;
        } else if (nextStatus === "failed" || nextStatus === "canceled") {
          job.finishedAt = job.finishedAt || Date.now();
          if (batchSession.active && batchSession.nodeId === job.nodeId) {
            if (nextStatus === "canceled") batchSession.canceled++;
            else batchSession.failed++;
          }
          terminalReached = true;
        }
      }
    } catch {
      // Ignore transient poll errors; next tick or SSE will retry.
    } finally {
      syncInFlight = false;
    }

    if (terminalReached && batchSession.active) {
      await pumpBatchQueue();
    }
    if (stateChanged || terminalReached) {
      notifyAssetProgressUI({ structural: false });
    }
  }

  async function triggerSingleAssetSheet(bibleNode, kind, item) {
    const key = assetJobKey(bibleNode.id, kind, item.id);
    const existing = assetJobs.get(key);
    if (existing && isJobInFlightStatus(existing.status)) {
      toast("该项正在生成定妆图中，请稍候…");
      return false;
    }
    const desc = getAssetDescText(kind, item);
    if (!String(item.name || "").trim() && !String(desc || "").trim()) {
      toast("请先填写名称与静态外观锚点词");
      return false;
    }
    const { modelRef, style, layout } = resolveEffectiveAssetVisual(bibleNode, kind, item);
    if (preflightGeneratePermissions({
      modelRef,
      items: [{ style, layout }],
      styles: catalog?.styles || [],
      layouts: catalog?.layouts || [],
      actionLabel: "解锁并生定妆图",
      onUnlocked: () => { void triggerSingleAssetSheet(bibleNode, kind, item); },
    })) {
      return false;
    }
    if (typeof autoSaveExecutedCanvas === "function") {
      void autoSaveExecutedCanvas({ reason: "novel_asset_single" });
    }
    return submitOneAssetJob(bibleNode, kind, item);
  }

  async function triggerBatchAssetSheets(bibleNode, entries, { waitForCompletion = true } = {}) {
    const valid = (entries || []).filter(({ kind, item }) => {
      if (!item) return false;
      const key = assetJobKey(bibleNode.id, kind, item.id);
      if (isJobInFlightStatus(assetJobs.get(key)?.status)) return false;
      const desc = getAssetDescText(kind, item);
      return Boolean(String(item.name || "").trim() || String(desc || "").trim());
    });
    if (!valid.length) {
      toast("当前没有可提交生图的有效设定项（请确认已填写名称或外观描述）");
      return { started: false, reason: "empty" };
    }
    const { modelRef, style } = resolveEffectiveAssetVisual(bibleNode, valid[0].kind, valid[0].item);
    const checkItems = valid.map(({ kind, item }) => {
      const v = resolveEffectiveAssetVisual(bibleNode, kind, item);
      return { style: v.style || style, layout: v.layout };
    });
    if (preflightGeneratePermissions({
      modelRef,
      items: checkItems,
      styles: catalog?.styles || [],
      layouts: catalog?.layouts || [],
      actionLabel: "解锁并批量出定妆图",
      onUnlocked: () => { void triggerBatchAssetSheets(bibleNode, entries); },
    })) {
      return { started: false, reason: "need_unlock" };
    }
    if (typeof autoSaveExecutedCanvas === "function") {
      void autoSaveExecutedCanvas({ reason: "novel_asset_batch" });
    }

    batchSession = {
      active: true,
      nodeId: bibleNode.id,
      total: valid.length,
      completed: 0,
      failed: 0,
      canceled: 0,
      pending: valid.map(({ kind, item }, idx) => {
        const k = assetJobKey(bibleNode.id, kind, item.id);
        assetJobs.set(k, {
          key: k,
          nodeId: bibleNode.id,
          kind,
          itemId: item.id,
          name: item.name || KIND_META[kind]?.label || "资产",
          refRole: KIND_META[kind]?.role || "角色长相",
          status: "batch_waiting",
          queueIndex: idx + 1,
          queueTotal: valid.length,
          startedAt: 0,
        });
        return { nodeId: bibleNode.id, kind, itemId: item.id };
      }),
      concurrency: 3,
      stopped: false,
      startedAt: Date.now(),
    };
    notifyAssetProgressUI({ structural: false });
    const pumpPromise = pumpBatchQueue();
    if (waitForCompletion) {
      await pumpPromise;
    } else {
      void pumpPromise;
    }
    return { started: true, reason: "ok", total: valid.length };
  }

  function hasActiveAssetWorkForNode(bibleNodeId) {
    if (!bibleNodeId) return false;
    if (batchSession.active && batchSession.nodeId === bibleNodeId && batchSession.pending.length > 0) {
      return true;
    }
    for (const j of assetJobs.values()) {
      if (j.nodeId === bibleNodeId && (isJobInFlightStatus(j.status) || j.status === "batch_waiting")) {
        return true;
      }
    }
    return false;
  }

  function isDemoNovelNodeData(sNode, bNode) {
    const eps = Array.isArray(sNode?.episodes) ? sNode.episodes : [];
    const hasDemoEp = eps.some((e) => String(e?.id || "").startsWith("tp_novel_demo_"));
    const chars = Array.isArray(bNode?.characters) ? bNode.characters : [];
    const demoNames = new Set(["沈清秋", "谢危楼"]);
    const isDemoChars = chars.length > 0 && chars.every((c) => demoNames.has(String(c?.name || "").trim()));
    return hasDemoEp || isDemoChars || String(sNode?.novelTitle || "").trim() === "烬雪断簪录";
  }

  function isDemoNovelText(text) {
    const t = String(text || "").trim();
    return Boolean(t && (t.includes("谢危楼") || t.includes("沈清秋") || t.includes("青玉断簪")));
  }

  function isNovelSourceStale(sNode, bNode = null) {
    if (!sNode) return false;
    const text = String(sNode.novelText || "").trim();
    if (!text) return false;
    const eps = Array.isArray(sNode.episodes) ? sNode.episodes.filter((e) => e.enabled !== false) : [];
    if (eps.length === 0) return false;
    if (isDemoNovelNodeData(sNode, bNode) && !isDemoNovelText(text)) return true;
    if (sNode.lastAnalyzedTextSig && computeNovelTextSig(text) !== sNode.lastAnalyzedTextSig) return true;
    return false;
  }

  function clearDemoOrMarkStaleOnTextChange(sNode) {
    if (!sNode) return;
    const text = String(sNode.novelText || "").trim();
    const bNode = findConnectedNode(sNode.id, "novel_bible")
      || (state.graph?.nodes || []).find((n) => n.type === "novel_bible");
    if (isDemoNovelNodeData(sNode, bNode) && !isDemoNovelText(text) && [...text].length >= 10) {
      sNode.episodes = [];
      sNode.lastAnalyzedTextSig = "";
      sNode.storyCore = "";
      sNode.allowNoCharacters = false;
      if (String(sNode.novelTitle || "").trim() === "烬雪断簪录") {
        sNode.novelTitle = "";
      }
      if (bNode && isDemoNovelNodeData(null, bNode)) {
        bNode.characters = [];
        bNode.props = [];
        bNode.scenes = [];
        if (String(bNode.title || "").includes("烬雪断簪录")) bNode.title = "3. 角色与场景设定";
      }
      toast("原文已更新，已自动清空示例数据，请点击拆解或直接启动批跑");
      return;
    }
    if (sNode.lastAnalyzedTextSig && text && computeNovelTextSig(text) !== sNode.lastAnalyzedTextSig) {
      sNode.allowNoCharacters = false;
      if ((sNode.episodes || []).length > 0) {
        toast("原文已修改，当前分集与设定已过期；重新拆解或启动批跑时将自动同步", { type: "warn" });
      }
    }
  }

  async function ensureUpstreamBibleAssetsReady(dirNode, { mode = "await" } = {}) {
    const bNode = findConnectedNode(dirNode?.id, "novel_bible")
      || (state.graph?.nodes || []).find((n) => n.type === "novel_bible");
    if (!bNode) return { ok: true, triggered: 0, missing: 0 };

    const skipNonCore = Boolean(bNode.skipNonCorePropsScenes);
    const allEntries = collectAllBibleEntries(bNode);
    const missing = allEntries.filter(({ kind, item }) => {
      if (!item) return false;
      if (skipNonCore && (kind === "prop" || kind === "scene") && String(item.scope || "").toLowerCase() !== "core") {
        return false;
      }
      const hasRef = Boolean(item.refSpecs?.[0]?.path || item.refSpecs?.[0]?.localPath);
      if (hasRef) return false;
      const k = assetJobKey(bNode.id, kind, item.id);
      if (isJobInFlightStatus(assetJobs.get(k)?.status) || assetJobs.get(k)?.status === "batch_waiting") {
        return false;
      }
      const desc = getAssetDescText(kind, item);
      return Boolean(String(item.name || "").trim() || String(desc || "").trim());
    });

    const alreadyBusy = hasActiveAssetWorkForNode(bNode.id);
    if (!missing.length && !alreadyBusy) {
      return { ok: true, triggered: 0, missing: 0 };
    }

    if (missing.length > 0) {
      const startRes = await triggerBatchAssetSheets(bNode, missing, { waitForCompletion: false });
      if (!startRes?.started) {
        return { ok: false, triggered: 0, missing: missing.length, status: startRes?.reason || "blocked" };
      }
      toast(
        mode === "parallel"
          ? `🎨 检测到上游「角色与场景设定」尚缺 ${missing.length} 张定妆图，已自动开启定妆与分镜规划并行运行！`
          : `🎨 检测到上游「角色与场景设定」尚缺 ${missing.length} 张定妆图，先并行补齐三视图/道具/场景定妆，完成后自动继续出图…`
      );
    } else if (alreadyBusy && mode === "await") {
      toast("⏳ 上游「角色与场景设定」正在完成定妆图，锁图完毕后将自动接力出漫剧…");
    }

    if (mode === "parallel") {
      renderWorkspace();
      return { ok: true, triggered: missing.length, missing: missing.length, parallel: true };
    }

    const deadline = Date.now() + 420000;
    await new Promise((resolve) => setTimeout(resolve, 120));
    while (hasActiveAssetWorkForNode(bNode.id) && Date.now() < deadline) {
      await new Promise((resolve) => setTimeout(resolve, 400));
    }
    if (getActiveProjectId()) {
      await syncCurrentChapterToProject({ silent: true });
    }
    renderWorkspace();
    if (missing.length > 0 && batchSession.nodeId === bNode.id && batchSession.completed === 0 && (batchSession.failed > 0 || batchSession.canceled > 0)) {
      toast("上游定妆图生成未成功，已暂停导演台出图；请检查定妆节点后重试", { type: "error" });
      return { ok: false, triggered: missing.length, missing: missing.length, status: "failed" };
    }
    return { ok: true, triggered: missing.length, missing: missing.length, completed: true };
  }

  async function ensureNovelPipelineReadyForDirector(dirNode, { mode = "await", autoAnalyze = true } = {}) {
    const sNode = findConnectedNode(dirNode?.id, "novel_source")
      || (state.graph?.nodes || []).find((n) => n.type === "novel_source");
    const bNode = findConnectedNode(dirNode?.id, "novel_bible")
      || (state.graph?.nodes || []).find((n) => n.type === "novel_bible");

    if (!sNode || (!String(sNode.novelText || "").trim() && !sNode.bookId)) {
      toast("请先在「本章原文与分集」节点粘贴原文或导入小说", { type: "warn" });
      if (sNode && typeof focusNodeInViewport === "function") focusNodeInViewport(sNode.id);
      return { ready: false, reason: "no_source" };
    }

    const enabledEps = (sNode.episodes || []).filter((e) => e.enabled !== false);
    const stale = isNovelSourceStale(sNode, bNode);
    const missingChars = Boolean(bNode && !(bNode.characters || []).length && !sNode.allowNoCharacters);
    const needsAnalyze = enabledEps.length === 0 || stale || missingChars;

    if (needsAnalyze) {
      if (!autoAnalyze) {
        if (typeof focusNodeInViewport === "function") focusNodeInViewport(sNode.id);
        return { ready: false, reason: "needs_analyze" };
      }
      clearDemoOrMarkStaleOnTextChange(sNode);
      toast("⚡ 检测到上游原文尚未拆解或已变更，正在自动拆解分集与角色…");
      const ok = await runNovelAnalyze(sNode);
      const afterEps = (sNode.episodes || []).filter((e) => e.enabled !== false);
      if (!ok || afterEps.length === 0) {
        return { ready: false, reason: "analyze_failed" };
      }
    }

    if (bNode && !(bNode.characters || []).length && !sNode.allowNoCharacters) {
      const proceed = await confirmModal({
        title: "未拆解出登场角色",
        message: "当前「角色与场景设定」中没有角色。继续出图可能导致人物形象不统一，是否仍无角色继续？",
        detail: "建议点「去补充角色」在节点 3 手动添加或重试拆解。",
        tone: "warn",
        confirmText: "仍无角色继续",
        cancelText: "去补充角色",
      });
      if (!proceed) {
        if (typeof focusNodeInViewport === "function") focusNodeInViewport(bNode.id);
        return { ready: false, reason: "no_characters" };
      }
      sNode.allowNoCharacters = true;
    }

    if (mode === "plan_only") return { ready: true };
    const castRes = await ensureUpstreamBibleAssetsReady(dirNode, { mode });
    if (castRes && castRes.ok === false) {
      return { ready: false, reason: castRes.status || "casting_blocked" };
    }
    return { ready: true };
  }

  async function cancelAssetGeneration(key) {
    const job = assetJobs.get(key);
    if (!job) return;
    if (job.status === "batch_waiting") {
      batchSession.pending = batchSession.pending.filter(
        (p) => assetJobKey(p.nodeId, p.kind, p.itemId) !== key
      );
      assetJobs.delete(key);
      batchSession.canceled++;
      notifyAssetProgressUI({ structural: false });
      await pumpBatchQueue();
      return;
    }
    if (job.imageId && isJobInFlightStatus(job.status)) {
      try {
        await api("POST", `/api/images/${encodeURIComponent(job.imageId)}/cancel`, {});
        job.status = "canceled";
        job.finishedAt = Date.now();
        notifyAssetProgressUI({ structural: false });
        if (batchSession.active) await pumpBatchQueue();
      } catch (e) {
        toast(e?.message || "取消任务失败");
      }
    }
  }

  function stopBatchPendingQueue() {
    if (!batchSession.active) return;
    batchSession.stopped = true;
    void pumpBatchQueue();
  }

  async function previewAssetAssembledPrompt(bibleNode, kind, item) {
    const desc = getAssetDescText(kind, item);
    if (!String(item.name || "").trim() && !String(desc || "").trim()) {
      toast("请先填写名称与静态外观特征词后再预览提示词");
      return;
    }
    const { style, layout, ratio } = resolveEffectiveAssetVisual(bibleNode, kind, item);
    const lookMeta = kind === "character" ? resolveCharacterLookMetaForGeneration(item) : null;
    try {
      const spec = await api("POST", "/api/canvas/novel/asset-image", {
        kind,
        id: item.id,
        name: item.name || "",
        roleTag: item.roleTag || "",
        baseFeatures: lookMeta?.baseFeatures || "",
        lookId: lookMeta?.lookId || "",
        lookLabel: lookMeta?.lookLabel || "",
        baseRefPath: lookMeta?.baseRefPath || "",
        lockBaseRef: Boolean(lookMeta?.lockBaseRef),
        eraSpec: bibleNode.eraSpec || "",
        inscription: kind === "prop" ? String(item.inscription || "").trim() : "",
        description: desc,
        worldSummary: bibleNode.worldSummary || "",
        style,
        layout: item.layout || "",
        ratio: item.ratio || "",
        previewOnly: true,
      });
      const promptRes = await api("POST", "/api/prompt", {
        style: spec.style || style,
        layout: spec.layout || "",
        theme: spec.theme || desc,
        ratio: spec.ratio || ratio,
        mode: spec.mode || "pure-visual",
        suppressGraphicTextSuffix: spec.suppressGraphicTextSuffix !== false,
      });
      const pObj = promptRes?.result || promptRes || {};
      const assembled = pObj.primary || pObj.zh || pObj.en || spec.theme || desc;
      const meta = KIND_META[kind] || KIND_META.character;
      const body = el("div", { class: "col", style: { gap: "10px", minWidth: "min(620px, 86vw)" } },
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
          el("span", { class: "badge badge-accent" }, `${meta.icon} ${meta.label}定妆 · ${item.name || "未命名"}`),
          spec.style ? el("span", { class: "badge" }, `画风 ${spec.style}`) : null,
          spec.layout ? el("span", { class: "badge" }, `版式 ${spec.layout}`) : el("span", { class: "badge" }, "纯视觉设定图"),
          el("span", { class: "badge" }, `比例 ${spec.ratio || ratio}`)
        ),
        promptRes?.siteModelOnlyNotice
          ? el("p", { class: "muted", style: { margin: 0, fontSize: "12px", color: "var(--accent)" } }, promptRes.siteModelOnlyNotice)
          : el("p", { class: "muted", style: { margin: 0, fontSize: "12px" } }, "以下提示词与正式定妆生图使用完全相同的规则拼接引擎："),
        el("pre", { class: "xhs-studio-prompt-pre" }, assembled)
      );
      showModal(`👁 定妆提示词预览 · ${item.name || meta.label}`, body, [
        el("button", {
          type: "button",
          class: "btn",
          onClick: async () => toast((await copyText(assembled)) ? "已复制完整定妆提示词" : "复制失败"),
        }, "📋 复制提示词"),
        el("button", { type: "button", class: "btn btn-primary", onClick: closeModal }, "关闭"),
      ]);
    } catch (e) {
      if (maybeHandleGenerationPermissionError(e, {
        stacked: true,
        styles: catalog?.styles || [],
        layouts: catalog?.layouts || [],
        actionLabel: "解锁并预览定妆提示词",
        onRetry: () => { void previewAssetAssembledPrompt(bibleNode, kind, item); },
      })) {
        return;
      }
      toast(e?.message || "预览定妆提示词失败");
    }
  }

  // ==================== Fullscreen Novel Bible Review & Casting Studio (#314) ====================
  function closeBibleStudio() {
    if (activeSourceStudio && typeof activeSourceStudio.close === "function") {
      activeSourceStudio.close();
    }
    if (activeBibleStudio && typeof activeBibleStudio.close === "function") {
      activeBibleStudio.close();
    }
  }

  function openBibleReviewStudio(bibleNode, {
    focusKind = "",
    focusId = "",
    initialTab = "",
    initialScope = "",
    bookNode = null,
    bookId = "",
    segmentIndices = [],
    onAppliedAndRun = null,
  } = {}) {
    const { bkNode: gBkNode, sNode: gSNode, bNode: gBNode } = getGraphNovelNodes();
    if (!bibleNode) {
      bibleNode = gBNode || {
        id: "__virtual_bible__",
        isVirtual: true,
        type: "novel_bible",
        novelTitle: bookNode?.novelTitle || gBkNode?.novelTitle || gSNode?.novelTitle || "未命名小说",
        style: resolveCanonicalNovelStyle(null, null) || "",
        characters: [],
        props: [],
        scenes: [],
      };
    }
    const targetBookNode = bookNode || gBkNode || null;
    const effBookId = String(bookId || targetBookNode?.bookId || gSNode?.bookId || "").trim();
    const wantInitialAll = initialScope === "all" || initialTab === "vault" || bibleNode.vaultMode === "vault";
    bibleNode.vaultMode = "onstage";

    if (xhsBatch && typeof xhsBatch.closeReviewStudio === "function") {
      xhsBatch.closeReviewStudio();
    }
    if (activeSourceStudio && typeof activeSourceStudio.close === "function") {
      activeSourceStudio.close();
    }
    if (activeBibleStudio) {
      if (activeBibleStudio.nodeId === bibleNode.id) {
        if (typeof activeBibleStudio.applyOpenOpts === "function") {
          activeBibleStudio.applyOpenOpts({ initialScope: wantInitialAll ? "all" : initialScope, segmentIndices, onAppliedAndRun });
        }
        if (focusKind && focusId && typeof activeBibleStudio.focusAsset === "function") {
          activeBibleStudio.focusAsset(focusKind, focusId);
        } else {
          activeBibleStudio.paintAll();
        }
        return;
      }
      activeBibleStudio.close();
    }

    const ALL_PAGE_SIZE = 12;
    let bookOverview = null;
    let allSegs = [];
    let activeSegIdx = Number.isFinite(Number(targetBookNode?.sliceSegmentStart)) && Number(targetBookNode.sliceSegmentStart) >= 0
      ? Number(targetBookNode.sliceSegmentStart)
      : (Number.isFinite(Number(gSNode?.sliceSegmentStart)) && Number(gSNode.sliceSegmentStart) >= 0
          ? Number(gSNode.sliceSegmentStart)
          : -1);
    let viewScope = wantInitialAll
      ? "all"
      : (Array.isArray(segmentIndices) && segmentIndices.length > 0
          ? Number(segmentIndices[0])
          : (activeSegIdx >= 0 ? activeSegIdx : "current")); // "all" | number (0-based segIdx) | "current"
    let allPage = 1;
    let settingsExpanded = false;
    let chatOpen = true;
    let studioFilter = "all"; // all | character | prop | scene | unlocked | locked
    let studioSearch = "";
    let studioLayout = "grid"; // grid | list
    let showOffStageInOnstage = false;
    let highlightedCardKey = focusKind && focusId ? `${focusKind}:${focusId}` : "";
    let savingBible = false;
    let voiceDesignBusy = false;
    let closed = false;

    const overlay = el("div", {
      class: "xhs-studio-overlay",
      role: "dialog",
      "aria-modal": "true",
      "aria-label": "角色与定妆工作台",
    });

    const headerEl = el("header", { class: "xhs-studio-header" });
    const chapterRowEl = el("div", { class: "pc-cast-strip-row" });
    const topStripEl = el("div", { class: "pc-cast-top-strip" }, chapterRowEl);

    const searchIn = el("input", {
      type: "search",
      class: "input",
      placeholder: "搜索姓名、身份或外观特征…",
      style: { width: "210px", padding: "4px 9px", fontSize: "12px" },
    });
    const filterPillsHost = el("div", { class: "row", style: { gap: "4px", flexWrap: "wrap", alignItems: "center" } });
    const quickAddHost = el("div", { class: "row", style: { gap: "5px", alignItems: "center", flexWrap: "wrap" } });
    const filterBarEl = el("div", { class: "pc-cast-filter-bar" },
      el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap", flex: "1", minWidth: "240px" } },
        searchIn,
        filterPillsHost
      ),
      quickAddHost
    );

    const mainHeadEl = el("div", { class: "xhs-studio-main-head", hidden: true });
    const heroHostEl = el("div", { class: "pc-cast-hero-stage", hidden: true });
    const planDrawerEl = el("div", { class: "col", style: { gap: "8px" }, hidden: true });
    const mainGridEl = el("div", { class: "xhs-studio-slides is-grid" });
    const pagerEl = el("div", { class: "pc-cast-pager", hidden: true });
    const mainFootEl = el("div", { class: "xhs-studio-main-foot" });
    const mainScrollEl = el("div", { class: "pc-cast-scroll" }, planDrawerEl, mainGridEl, pagerEl, mainFootEl);
    const mainColEl = el("main", { class: "pc-cast-main-col" }, filterBarEl, mainHeadEl, heroHostEl, mainScrollEl);
    const chatEl = el("aside", { class: "pc-batch-bible-chat", hidden: true });
    const bodyEl = el("div", { class: "pc-cast-workbench-body is-chat-collapsed" }, mainColEl, chatEl);
    appendNodes(overlay, headerEl, topStripEl, bodyEl);

    const hiddenUploadIn = el("input", { type: "file", accept: "image/*", hidden: true });
    let pendingUploadTarget = null;
    hiddenUploadIn.addEventListener("change", async () => {
      const f = hiddenUploadIn.files?.[0];
      hiddenUploadIn.value = "";
      const target = pendingUploadTarget;
      pendingUploadTarget = null;
      if (!f || !target) return;
      try {
        const fd = new FormData();
        fd.append("file", f);
        const up = await api("POST", "/api/images/import", fd);
        if (up?.path) {
          const meta = KIND_META[target.kind] || KIND_META.character;
          const uploadedSpec = {
            path: up.path,
            role: meta.role,
            label: target.item.name || meta.label,
            note: getAssetDescText(target.kind, target.item),
          };
          if (target.kind === "character") {
            syncCharacterActiveLookFields(target.item);
            const lk = (target.item.looks || []).find((l) => l.id === target.item.activeLookId) || target.item.looks?.[0];
            if (lk) lk.refSpecs = [uploadedSpec];
            syncCharacterActiveLookFields(target.item);
          } else {
            target.item.refSpecs = [uploadedSpec];
          }
          recordEdit(false);
          if (target.inCurrentNode === false) {
            persistProjectVaultSilent(getActiveProj(), { immediate: true });
          } else if (getActiveProjectId()) {
            void syncCurrentChapterToProject({ silent: true });
          }
          refreshLiveSlots();
          inkFeedback("已绑定定妆参考图", { tone: "seal" });
        }
      } catch (e) {
        toast(e?.message || "导入定妆参考图失败");
      }
    });
    overlay.appendChild(hiddenUploadIn);

    const getChapterPartition = () => {
      const all = collectAllBibleEntries(bibleNode);
      const sNode = findConnectedNode(bibleNode.id, "novel_source") || (state.graph?.nodes || []).find((n) => n.type === "novel_source");
      const dNode = findConnectedNode(bibleNode.id, "novel_director") || (state.graph?.nodes || []).find((n) => n.type === "novel_director");
      // If this chapter was already freshly scoped by backend AI Analyze for the exact current text,
      // trust all returned characters, props, and scenes (including newly discovered descriptive names) (#358)!
      const curSig = computeNovelTextSig(sNode?.novelText);
      if (bibleNode.chapterScopedTextSig && curSig && bibleNode.chapterScopedTextSig === curSig) {
        return { all, onStage: all, offStage: [], hasChapterCorpus: true };
      }
      const corpus = buildChapterAssetCorpus(sNode, dNode);
      if (!corpus) {
        return { all, onStage: all, offStage: [], hasChapterCorpus: false };
      }
      const onStage = [];
      const offStage = [];
      for (const entry of all) {
        if (doesAssetAppearInChapterCorpus(entry.kind, entry.item, corpus, bibleNode)) {
          onStage.push(entry);
        } else {
          offStage.push(entry);
        }
      }
      // Safety fallback: if text is present yet zero characters matched, keep core/first character so cast never appears mysteriously empty.
      const hasAnyChar = all.some((e) => e.kind === "character");
      const hasOnStageChar = onStage.some((e) => e.kind === "character");
      if (hasAnyChar && !hasOnStageChar) {
        const coreChars = offStage.filter((e) => e.kind === "character" && e.item.scope === "core").slice(0, 2);
        const fallbackChars = coreChars.length ? coreChars : offStage.filter((e) => e.kind === "character").slice(0, 1);
        const moveSet = new Set(fallbackChars);
        for (const f of fallbackChars) onStage.push(f);
        for (let i = offStage.length - 1; i >= 0; i--) {
          if (moveSet.has(offStage[i])) offStage.splice(i, 1);
        }
      }
      return { all, onStage, offStage, hasChapterCorpus: true };
    };

    const getActiveProj = () => {
      const pid = getActiveProjectId() || bookOverview?.project?.id || "";
      const cached = pid ? projectsById.get(pid) : null;
      if (cached?.vault) return cached;
      if (bookOverview?.project?.vault) return bookOverview.project;
      return cached || bookOverview?.project || null;
    };

    const getChapterRecordBySeg = (segIdx) => {
      const proj = getActiveProj();
      const chs = Array.isArray(proj?.chapters) ? proj.chapters : [];
      return chs.find((c) => Number(c.segmentIndex) === segIdx || (c.segmentIndex == null && Number(c.seq) === segIdx + 1)) || null;
    };

    const ensureItemInBibleNode = (kind, item) => {
      if (!item) return item;
      const listKey = kind === "character" ? "characters" : (kind === "prop" ? "props" : "scenes");
      bibleNode[listKey] = Array.isArray(bibleNode[listKey]) ? bibleNode[listKey] : [];
      const ex = bibleNode[listKey].find((x) => (item.id && x.id === item.id) || (item.name && x.name === item.name));
      if (ex) return ex;
      const cloned = JSON.parse(JSON.stringify(item));
      if (kind === "character") syncCharacterActiveLookFields(cloned);
      bibleNode[listKey].push(cloned);
      recordEdit(false);
      return cloned;
    };

    // Unified full-book pool merging live bibleNode + NovelProject Vault (deduped by id/name, zero separate Vault page #386)
    const getMergedBookPool = () => {
      const proj = getActiveProj();
      const chapters = Array.isArray(proj?.chapters) ? proj.chapters : [];
      const liveEntries = collectAllBibleEntries(bibleNode);
      const out = [];
      const seenKeys = new Set();

      const chapterNumsFor = (kind, item) => {
        const nums = [];
        const id = String(item?.id || "").trim();
        const name = String(item?.name || "").trim();
        chapters.forEach((ch) => {
          const sIdx = Number.isInteger(Number(ch.segmentIndex)) ? Number(ch.segmentIndex) : (Number(ch.seq || 0) - 1);
          if (sIdx < 0) return;
          let hit = false;
          if (kind === "character") {
            if ((ch.activeCharacterIds || []).some((x) => x === id || x === name)) hit = true;
            else if (ch.lookAssignments && ((id && ch.lookAssignments[id]) || (name && ch.lookAssignments[name]))) hit = true;
            else if ((ch.lookDirectives || []).some((d) => (id && d.characterId === id) || (name && d.characterName === name))) hit = true;
          } else if (kind === "prop") {
            if ((ch.activePropIds || []).some((x) => x === id || x === name)) hit = true;
          } else {
            if ((ch.activeSceneIds || []).some((x) => x === id || x === name)) hit = true;
          }
          if (hit) nums.push(sIdx + 1);
        });
        return [...new Set(nums)].sort((a, b) => a - b);
      };

      const pushEntry = (kind, item, inCurrentNode) => {
        if (!item) return;
        const idKey = item.id ? `${kind}:id:${item.id}` : "";
        const nameKey = item.name ? `${kind}:nm:${String(item.name).trim().toLowerCase()}` : "";
        if ((idKey && seenKeys.has(idKey)) || (nameKey && seenKeys.has(nameKey))) return;
        if (idKey) seenKeys.add(idKey);
        if (nameKey) seenKeys.add(nameKey);
        out.push({
          kind,
          item,
          idx: out.filter((x) => x.kind === kind).length,
          inCurrentNode,
          chapterNums: chapterNumsFor(kind, item),
        });
      };

      liveEntries.forEach(({ kind, item }) => pushEntry(kind, item, true));
      if (proj?.vault) {
        (proj.vault.characters || []).forEach((c) => pushEntry("character", c, false));
        (proj.vault.props || []).forEach((p) => pushEntry("prop", p, false));
        (proj.vault.scenes || []).forEach((s) => pushEntry("scene", s, false));
      }
      return out;
    };

    const getVisibleScopeEntries = () => {
      if (viewScope === "all") {
        return getMergedBookPool();
      }
      if (typeof viewScope === "number" && viewScope >= 0) {
        const chRec = getChapterRecordBySeg(viewScope);
        const pool = getMergedBookPool();
        const isCanvasCur = activeSegIdx >= 0 && viewScope === activeSegIdx;
        const result = [];
        const addedKeys = new Set();
        const addWithChapterMeta = (entry) => {
          const k = `${entry.kind}:${entry.item.id || entry.item.name}`;
          if (addedKeys.has(k)) return;
          addedKeys.add(k);
          let chapterLookId = "";
          let chapterDirective = null;
          if (entry.kind === "character" && chRec) {
            chapterLookId = chRec.lookAssignments?.[entry.item.id] || chRec.lookAssignments?.[entry.item.name] || "";
            chapterDirective = (chRec.lookDirectives || []).find((d) => d.characterId === entry.item.id || d.characterName === entry.item.name) || null;
          }
          result.push({ ...entry, chapterLookId, chapterDirective });
        };

        if (isCanvasCur && bibleNode.userClearedBible && !((bibleNode.characters?.length || 0) + (bibleNode.props?.length || 0) + (bibleNode.scenes?.length || 0))) {
          return [];
        }
        const hasExplicitChapterData = Boolean(
          chRec && (
            (chRec.activeCharacterIds?.length || 0)
            + (chRec.lookDirectives?.length || 0)
            + Object.keys(chRec.lookAssignments || {}).length
            + (chRec.activePropIds?.length || 0)
            + (chRec.activeSceneIds?.length || 0)
            > 0
          )
        );
        if (hasExplicitChapterData) {
          const idMatches = (arr, it) => Array.isArray(arr) && arr.some((x) => (it.id && x === it.id) || (it.name && x === it.name));
          pool.forEach((entry) => {
            if (entry.kind === "character") {
              const hit = idMatches(chRec.activeCharacterIds, entry.item)
                || Boolean(chRec.lookAssignments?.[entry.item.id] || chRec.lookAssignments?.[entry.item.name])
                || (chRec.lookDirectives || []).some((d) => d.characterId === entry.item.id || d.characterName === entry.item.name);
              if (hit) addWithChapterMeta(entry);
            } else if (entry.kind === "prop") {
              if (idMatches(chRec.activePropIds, entry.item)) addWithChapterMeta(entry);
            } else {
              if (idMatches(chRec.activeSceneIds, entry.item)) addWithChapterMeta(entry);
            }
          });
          // Also include items the user manually pinned/added on the current canvas chapter in this session (#410)
          if (isCanvasCur) {
            collectAllBibleEntries(bibleNode).forEach(({ kind, item }) => {
              if (!item?.pinnedInChapter) return;
              const match = pool.find((p) => p.kind === kind && (p.item.id === item.id || p.item.name === item.name));
              addWithChapterMeta(match || { kind, item, idx: result.length, inCurrentNode: true, chapterNums: activeSegIdx >= 0 ? [activeSegIdx + 1] : [] });
            });
          }
        } else if (isCanvasCur) {
          const part = getChapterPartition();
          const base = showOffStageInOnstage ? part.all : part.onStage;
          base.forEach(({ kind, item }) => {
            const match = pool.find((p) => p.kind === kind && (p.item.id === item.id || p.item.name === item.name));
            addWithChapterMeta(match || { kind, item, idx: result.length, inCurrentNode: true, chapterNums: activeSegIdx >= 0 ? [activeSegIdx + 1] : [] });
          });
        }
        return result;
      }
      const part = getChapterPartition();
      const base = showOffStageInOnstage ? part.all : part.onStage;
      return base.map((e) => ({ ...e, inCurrentNode: true, chapterNums: activeSegIdx >= 0 ? [activeSegIdx + 1] : [] }));
    };

    const resolveEntryRefPath = (entry) => {
      const it = entry?.item;
      if (!it) return "";
      if (entry.kind === "character") {
        syncCharacterActiveLookFields(it);
        const effLookId = entry.chapterLookId || it.activeLookId || it.looks?.[0]?.id;
        const lk = (it.looks || []).find((l) => l.id === effLookId) || it.looks?.[0];
        return String(lk?.refSpecs?.[0]?.path || lk?.refSpecs?.[0]?.localPath || it.refSpecs?.[0]?.path || it.refSpecs?.[0]?.localPath || "");
      }
      return String(it.refSpecs?.[0]?.path || it.refSpecs?.[0]?.localPath || "");
    };

    // Active-scope unlocked entries: batch image generation strictly targets the currently viewed chapter (#410)
    const getActiveScopeUnlockedEntries = () => {
      return getVisibleScopeEntries().filter((entry) => {
        const { kind, item } = entry;
        return !resolveEntryRefPath(entry) && Boolean(item?.name || getAssetDescText(kind, item));
      });
    };

    const getVisibleOnStageBase = () => getVisibleScopeEntries();

    const archiveOffStageAssetsToVault = async () => {
      const { offStage } = getChapterPartition();
      if (!offStage.length) return;
      // Always persist every current asset into NovelProject Vault BEFORE removing off-stage ones from Chapter Bible!
      await syncCurrentChapterToProject({ silent: true, forceCreate: true });
      const offCharIds = new Set(offStage.filter((e) => e.kind === "character").map((e) => e.item.id));
      const offPropIds = new Set(offStage.filter((e) => e.kind === "prop").map((e) => e.item.id));
      const offSceneIds = new Set(offStage.filter((e) => e.kind === "scene").map((e) => e.item.id));
      bibleNode.characters = (bibleNode.characters || []).filter((c) => !offCharIds.has(c.id));
      bibleNode.props = (bibleNode.props || []).filter((p) => !offPropIds.has(p.id));
      bibleNode.scenes = (bibleNode.scenes || []).filter((s) => !offSceneIds.has(s.id));
      showOffStageInOnstage = false;
      recordEdit(false);
      await syncCurrentChapterToProject({ silent: true });
      paintAll();
      toast(`🧹 已将 ${offStage.length} 项本章未登场历史设定归档至「全书总库」，本章画布与定妆台已精简`);
    };

    const getFilteredEntries = () => {
      const all = getVisibleOnStageBase();
      const q = studioSearch.trim().toLowerCase();
      return all.filter((entry) => {
        const { kind, item } = entry;
        const hasRef = Boolean(resolveEntryRefPath(entry));
        if (studioFilter === "character" && kind !== "character") return false;
        if (studioFilter === "prop" && kind !== "prop") return false;
        if (studioFilter === "scene" && kind !== "scene") return false;
        if (studioFilter === "unlocked" && hasRef) return false;
        if (studioFilter === "locked" && !hasRef) return false;
        if (q) {
          const hay = `${item.name || ""} ${item.roleTag || ""} ${getAssetDescText(kind, item)}`.toLowerCase();
          if (!hay.includes(q)) return false;
        }
        return true;
      });
    };

    const getCountsSummary = () => {
      const allEntries = getVisibleOnStageBase();
      const chars = allEntries.filter((e) => e.kind === "character");
      const props = allEntries.filter((e) => e.kind === "prop");
      const scenes = allEntries.filter((e) => e.kind === "scene");
      const lockedChars = chars.filter((e) => Boolean(resolveEntryRefPath(e))).length;
      const lockedProps = props.filter((e) => Boolean(resolveEntryRefPath(e))).length;
      const lockedScenes = scenes.filter((e) => Boolean(resolveEntryRefPath(e))).length;
      const unlockedEntries = allEntries.filter((e) => !resolveEntryRefPath(e) && (e.item?.name || getAssetDescText(e.kind, e.item)));
      let inFlightCnt = 0;
      let waitingCnt = 0;
      const activeNames = [];
      for (const { kind, item } of allEntries) {
        const j = assetJobs.get(assetJobKey(bibleNode.id, kind, item.id));
        if (!j) continue;
        if (isJobInFlightStatus(j.status)) {
          inFlightCnt++;
          if (activeNames.length < 3) activeNames.push(item.name || KIND_META[kind]?.label || "资产");
        } else if (j.status === "batch_waiting") {
          waitingCnt++;
        }
      }
      return {
        chars: chars.map((e) => e.item),
        props: props.map((e) => e.item),
        scenes: scenes.map((e) => e.item),
        lockedChars,
        lockedProps,
        lockedScenes,
        totalAll: allEntries.length,
        lockedAll: lockedChars + lockedProps + lockedScenes,
        unlockedEntries,
        inFlightCnt,
        waitingCnt,
        activeNames,
      };
    };

    const saveBibleToLibrary = async () => {
      if (savingBible) return;
      const sNode = findConnectedNode(bibleNode.id, "novel_source");
      const payload = buildNovelBibleFromNode(bibleNode, sNode);
      if (!payload?.title && !(payload?.characters?.length)) {
        toast("请先填写书名或至少添加 1 位人物设定");
        return;
      }
      savingBible = true;
      paintHeader();
      try {
        const res = await api("POST", "/api/canvas/novel/bibles", payload);
        if (res?.bible?.id) {
          bibleNode.presetId = res.bible.id;
          await ensureBiblesLoaded();
        }
        recordEdit(false);
        inkFeedback("已保存设定集", { tone: "seal" });
      } catch (e) {
        toast(e?.message || "保存角色设定集失败");
      } finally {
        savingBible = false;
        paintHeader();
      }
    };

    const addNewAssetAndFocus = (kind) => {
      bibleNode.userClearedBible = false;
      const proj = getActiveProj();
      const listKey = kind === "character" ? "characters" : (kind === "prop" ? "props" : "scenes");
      const chField = kind === "character" ? "activeCharacterIds" : (kind === "prop" ? "activePropIds" : "activeSceneIds");
      const viewingNonCanvasChapter = typeof viewScope === "number" && viewScope >= 0 && viewScope !== activeSegIdx && Boolean(proj?.vault);
      const baseLen = (viewingNonCanvasChapter ? proj.vault[listKey]?.length : bibleNode[listKey]?.length) || 0;
      let created = null;
      if (kind === "character") {
        created = { id: `char_${baseLen + 1}_${Math.random().toString(36).slice(2, 5)}`, name: "", roleTag: "配角", appearance: "", wardrobe: "", layout: "", ratio: "", refSpecs: [], pinnedInChapter: true };
      } else if (kind === "prop") {
        created = { id: `prop_${baseLen + 1}_${Math.random().toString(36).slice(2, 5)}`, name: "", description: "", layout: "", ratio: "", refSpecs: [], pinnedInChapter: true };
      } else {
        created = { id: `scene_${baseLen + 1}_${Math.random().toString(36).slice(2, 5)}`, name: "", description: "", layout: "", ratio: "", refSpecs: [], pinnedInChapter: true };
      }
      if (viewingNonCanvasChapter) {
        proj.vault[listKey] = Array.isArray(proj.vault[listKey]) ? proj.vault[listKey] : [];
        proj.vault[listKey].push(created);
        proj.chapters = Array.isArray(proj.chapters) ? proj.chapters : [];
        let chRec = getChapterRecordBySeg(viewScope);
        if (!chRec) {
          const sg = allSegs.find((s) => s.index === viewScope);
          chRec = {
            id: `seg_${viewScope}`,
            seq: viewScope + 1,
            segmentIndex: viewScope,
            title: sg?.title || `第 ${viewScope + 1} 章`,
            sliceLabel: sg?.title || `第 ${viewScope + 1} 章`,
            status: "draft",
            activeCharacterIds: [],
            activePropIds: [],
            activeSceneIds: [],
          };
          proj.chapters.push(chRec);
        }
        chRec[chField] = Array.isArray(chRec[chField]) ? chRec[chField] : [];
        if (!chRec[chField].includes(created.id)) chRec[chField].push(created.id);
        persistProjectVaultSilent(proj, { immediate: true });
      } else {
        bibleNode[listKey] = Array.isArray(bibleNode[listKey]) ? bibleNode[listKey] : [];
        bibleNode[listKey].push(created);
        if (typeof viewScope === "number" && viewScope >= 0 && proj) {
          const chRec = getChapterRecordBySeg(viewScope);
          if (chRec) {
            chRec[chField] = Array.isArray(chRec[chField]) ? chRec[chField] : [];
            if (!chRec[chField].includes(created.id)) chRec[chField].push(created.id);
          }
          proj.vault = proj.vault || {};
          proj.vault[listKey] = Array.isArray(proj.vault[listKey]) ? proj.vault[listKey] : [];
          if (!proj.vault[listKey].some((x) => x.id === created.id)) {
            proj.vault[listKey].push(JSON.parse(JSON.stringify(created)));
          }
          persistProjectVaultSilent(proj);
        }
      }
      if (studioFilter !== "all" && studioFilter !== kind && studioFilter !== "unlocked") {
        studioFilter = "all";
      }
      allPage = 1;
      highlightedCardKey = `${kind}:${created.id}`;
      recordEdit(false);
      paintAll();
      requestAnimationFrame(() => {
        const cardEl = mainGridEl.querySelector(`[data-bible-card-key="${highlightedCardKey}"]`);
        if (cardEl) {
          cardEl.scrollIntoView({ behavior: "smooth", block: "center" });
          const firstInput = cardEl.querySelector("input");
          if (firstInput) firstInput.focus();
        }
      });
    };

    const buildAssetPreviewDOM = (kind, item) => {
      const meta = KIND_META[kind] || KIND_META.character;
      const key = assetJobKey(bibleNode.id, kind, item.id);
      const job = assetJobs.get(key);
      const refPath = item.refSpecs?.[0]?.path || item.refSpecs?.[0]?.localPath || "";

      if (job && isJobActiveStatus(job.status)) {
        const st = job.status;
        const stepIdx = st === "batch_waiting" ? 0 : (st === "submitting" ? 1 : (st === "queued" ? 2 : (job.remoteUrl ? 4 : 3)));
        const stageText = st === "batch_waiting"
          ? `⏳ 批量队列待调度（第 ${job.queueIndex || "?"}/${job.queueTotal || "?"} 项）`
          : (st === "submitting"
            ? "① 正在组装定妆提示词并提交任务…"
            : (st === "queued"
              ? "② 已进入生图队列，等待模型通道响应…"
              : (job.remoteUrl
                ? "④ 已出预览图，正在拉取无损高清原图并锁死参考…"
                : `③ 模型正在绘制${kind === "character" ? "角色三视图 (IP-002)" : (kind === "prop" ? "道具设定图" : "场景无人空镜")}…`)));

        const stepsRow = el("div", { class: "pc-bible-steps" },
          ...[
            [1, "1.组装提示词"],
            [2, "2.队列调度"],
            [3, "3.模型绘制"],
            [4, "4.原图锁死"],
          ].map(([idx, lbl]) => el("span", {
            class: "pc-bible-step-pill" + (stepIdx === idx ? " is-active" : (stepIdx > idx ? " is-done" : "")),
          }, lbl))
        );

        const remotePreviewNode = job.remoteUrl
          ? el("img", {
              src: remoteThumb(job.remoteUrl, 480),
              alt: item.name || meta.label,
              style: { maxHeight: "180px", width: "auto", borderRadius: "8px", margin: "4px auto 0", display: "block", border: "1px solid var(--line)" },
            })
          : null;

        return el("div", { class: "pc-bible-live-stage" },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px" } },
            el("strong", { style: { fontSize: "12.5px", color: "var(--accent)" } }, stageText),
            el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
              isJobInFlightStatus(st)
                ? el("span", { class: "badge badge-accent mono", "data-bible-elapsed-key": key }, formatElapsedSec(job.startedAt))
                : null,
              el("button", {
                type: "button",
                class: "btn btn-sm",
                style: { padding: "2px 8px", fontSize: "11px" },
                onClick: () => { void cancelAssetGeneration(key); },
              }, "✕ 取消")
            )
          ),
          stepsRow,
          job.modelRef ? el("div", { class: "muted mono", style: { fontSize: "11px" } },
            `模型：${job.modelRef}${job.style ? ` · 画风 ${job.style}` : ""}${job.layout ? ` · 版式 ${job.layout}` : ""} · 比例 ${job.ratio || meta.defRatio}`
          ) : null,
          remotePreviewNode
        );
      }

      if (refPath) {
        return el("div", {
          class: "xhs-studio-card-preview has-image",
          title: "点击全屏放大检视定妆细节（支持左右键切换全部定妆图）",
          onClick: () => openBibleAssetLightbox(bibleNode, kind, item.id),
        },
          el("img", { src: localImg(refPath, 640), alt: item.name || meta.label, loading: "lazy" }),
          el("span", { class: "xhs-studio-preview-badge" }, `✓ 已锁${meta.label}基准图 · 点击放大`),
          el("button", {
            type: "button",
            class: "pc-bible-preview-unlink",
            title: "解绑此参考图（改回仅使用文字视觉锚点）",
            onClick: (ev) => {
              ev.stopPropagation();
              void unbindBibleAssetRef(bibleNode, kind, item, {
                lookId: kind === "character" ? (item.activeLookId || item.looks?.[0]?.id || "") : "",
                onDone: () => refreshLiveSlots(),
              });
            },
          }, "✕ 解绑")
        );
      }

      if (job && job.status === "failed") {
        return el("div", { class: "xhs-studio-card-preview is-failed" },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
            el("span", { style: { fontWeight: "600" } }, "✕ 定妆图生成失败"),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => { void triggerSingleAssetSheet(bibleNode, kind, item); },
            }, "↻ 重试")
          ),
          job.error ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, job.error) : null
        );
      }

      return el("div", { class: "pc-bible-preview-empty" },
        el("span", { style: { fontSize: "20px" } }, meta.icon),
        el("span", null, kind === "character"
          ? "尚未生成角色三视图 · 可点右下「🎨 单张生图」或顶部「🚀 批量出图」"
          : (kind === "prop" ? "尚未生成关键道具图 · 可单张生图或批量补齐" : "尚未生成场景参考图（可选）· 未出图时自动拼接场景文字提示词"))
      );
    };

    const syncActionBtnState = (btn, kind, item) => {
      if (!btn) return;
      const key = assetJobKey(bibleNode.id, kind, item.id);
      const job = assetJobs.get(key);
      const hasRef = Boolean(item.refSpecs?.[0]?.path || item.refSpecs?.[0]?.localPath);
      const active = Boolean(job && isJobActiveStatus(job.status));
      btn.disabled = active;
      btn.className = "btn btn-sm" + (!hasRef && !active ? " btn-primary" : "");
      btn.textContent = active
        ? (job.status === "batch_waiting" ? "⏳ 排队待出…" : "⚡ 绘制中…")
        : (hasRef ? "↻ 重出这张" : "🎨 单张生图");
    };

    const refreshLiveSlots = () => {
      if (closed) return;
      paintHeader();
      paintFilterBar();
      mainGridEl.querySelectorAll("[data-bible-preview-key]").forEach((host) => {
        const [kind, itemId] = String(host.dataset.biblePreviewKey || "").split(":");
        const item = findBibleAssetItem(bibleNode, kind, itemId);
        if (!item) return;
        clear(host);
        host.appendChild(buildAssetPreviewDOM(kind, item));
      });
      mainGridEl.querySelectorAll("[data-bible-genbtn-key]").forEach((btn) => {
        const [kind, itemId] = String(btn.dataset.bibleGenbtnKey || "").split(":");
        const item = findBibleAssetItem(bibleNode, kind, itemId);
        if (!item) return;
        syncActionBtnState(btn, kind, item);
      });
    };

    const isHeroPlannerMode = () => {
      if (!effBookId) return false;
      return getVisibleScopeEntries().length === 0;
    };

    const plannerAdvisor = createWorkbenchPlanAndAdvisor({
      heroEl: heroHostEl,
      planDrawerEl,
      chatEl,
      bibleNode,
      bookNode: targetBookNode,
      bookId: effBookId,
      initialSegmentIndices: segmentIndices,
      onAppliedAndRun,
      onManualAdd: (kind) => addNewAssetAndFocus(kind),
      onStateChange: () => {
        if (!closed) {
          paintHeader();
          paintChapterRow();
        }
      },
      onApplied: ({ savedProj, finalSegs, launchAfter }) => {
        if (savedProj?.id) {
          projectsById.set(savedProj.id, savedProj);
          if (bookOverview) {
            bookOverview.project = savedProj;
          }
        }
        if (launchAfter && typeof onAppliedAndRun === "function") {
          close();
          onAppliedAndRun(finalSegs);
          return;
        }
        if (!closed) {
          // Auto-focus the first newly planned chapter if current viewScope isn't in the planned set (#410, #411)
          if (Array.isArray(finalSegs) && finalSegs.length > 0) {
            const curInPlanned = typeof viewScope === "number" && finalSegs.includes(viewScope);
            if (!curInPlanned) {
              viewScope = Number(finalSegs[0]);
              if (activeSegIdx < 0) {
                activeSegIdx = Number(finalSegs[0]);
              }
            }
          }
          allPage = 1;
          plannerAdvisor.syncContext({ overview: bookOverview, allSegs, activeSegIdx, viewScope });
          paintAll();
        }
      },
    });

    const runStudioAIDesignVoices = async ({ forceOverwrite = false, silentNoop = false } = {}) => {
      const visibleChars = getVisibleScopeEntries().filter((e) => e.kind === "character").map((e) => e.item);
      const studioChars = visibleChars.length ? visibleChars : (bibleNode.characters || []);
      if (!studioChars.length) {
        if (!silentNoop) toast("当前章节暂无角色卡片，请先点「✨ AI 规划」或手动添加角色");
        return;
      }
      const studioUnvoiced = studioChars.filter((c) => !isCharacterVoiceConfigured(c));
      if (!forceOverwrite && studioUnvoiced.length === 0) {
        if (!silentNoop) toast("当前展示的角色均已设定声线");
        return;
      }
      if (forceOverwrite) {
        const okVoice = await confirmModal({
          title: "重新设计全部声线",
          message: "当前角色均已设定声线，确定要让 AI 重新覆盖设计吗？",
          detail: "如只想重设单个角色，请点该角色卡片上的「↻ AI 重设」。",
          tone: "warn",
          confirmText: "确认覆盖设计",
        });
        if (!okVoice) return;
      }
      if (voiceDesignBusy) return;
      voiceDesignBusy = true;
      paintHeader();
      try {
        const sNode = (state.graph?.nodes || []).find((n) => n.type === "novel_source");
        const vNode = (state.graph?.nodes || []).find((n) => n.type === "novel_video");
        const baseBible = buildNovelBibleFromNode(bibleNode, sNode, null);
        // Ensure all characters in the current view (including subsequent chapters' Vault characters) are passed to voice design (#410)
        const existingIds = new Set((baseBible.characters || []).map((c) => c.id));
        const mergedChars = [...(baseBible.characters || [])];
        studioChars.forEach((sc) => {
          if (sc?.id && !existingIds.has(sc.id)) {
            existingIds.add(sc.id);
            mergedChars.push(JSON.parse(JSON.stringify(sc)));
          }
        });
        baseBible.characters = mergedChars;

        const res = await aiDesignNovelVoices({
          target: "all",
          bible: baseBible,
          sampleText: sNode?.novelText || "",
          currentNarratorVoiceId: bibleNode.narratorVoiceId || vNode?.narratorVoiceId || "",
          currentNarratorVoicePrompt: bibleNode.narratorVoicePrompt || vNode?.narratorVoicePrompt || "",
        });
        let cnt = 0;
        let skipped = 0;
        const proj = getActiveProj();
        const applyVoiceToList = (list, dc) => {
          const ch = (list || []).find((c) => (dc.id && c.id === dc.id) || (dc.name && c.name === dc.name));
          if (!ch) return false;
          if (!forceOverwrite && isCharacterVoiceConfigured(ch)) return "skipped";
          if (dc.voiceId) ch.voiceId = dc.voiceId;
          if (dc.voicePrompt) ch.voicePrompt = dc.voicePrompt;
          if (dc.auditionLine) ch.auditionLine = dc.auditionLine;
          return true;
        };
        (res?.characters || []).forEach((dc) => {
          const r1 = applyVoiceToList(bibleNode.characters, dc);
          const r2 = proj?.vault?.characters ? applyVoiceToList(proj.vault.characters, dc) : false;
          if (r1 === true || r2 === true) cnt++;
          else if (r1 === "skipped" || r2 === "skipped") skipped++;
        });
        const narrAlreadySet = bibleNode.narratorMode === "character"
          || Boolean(String(bibleNode.narratorVoicePrompt || "").trim() || String(bibleNode.narratorVoiceId || "").trim());
        if (res?.narrator && !narrAlreadySet) {
          if (res.narrator.voiceId) bibleNode.narratorVoiceId = res.narrator.voiceId;
          if (res.narrator.voicePrompt) bibleNode.narratorVoicePrompt = res.narrator.voicePrompt;
          if (res.narrator.auditionLine) bibleNode.narratorAuditionLine = res.narrator.auditionLine;
          if (vNode) {
            vNode.narratorVoiceId = bibleNode.narratorVoiceId;
            vNode.narratorVoicePrompt = bibleNode.narratorVoicePrompt;
            vNode.narratorAuditionLine = bibleNode.narratorAuditionLine;
          }
        }
        recordEdit(false);
        if (typeof autoSaveExecutedCanvas === "function") {
          void autoSaveExecutedCanvas({ reason: "voice_cast", triggerAIName: false });
        }
        if (proj?.id) {
          persistProjectVaultSilent(proj, { immediate: true });
        } else {
          scheduleVoiceVaultSync(bibleNode);
        }
        if (!closed) {
          paintHeader();
          if (settingsExpanded) paintSubHeader();
          paintMainCards();
        }
        toast(skipped > 0
          ? `✨ 已为 ${cnt} 名未配声角色设计声线（已保护跳过 ${skipped} 名已设角色）`
          : `✨ 已由 AI 完成 ${cnt} 名角色专属声线设计！点每个角色「🔊 试听」即可试听`);
      } catch (e) {
        toast(e?.message || "AI 设计声线失败");
      } finally {
        voiceDesignBusy = false;
        if (!closed) {
          paintHeader();
        }
      }
    };

    const loadWorkbenchOverview = async () => {
      if (!effBookId) {
        plannerAdvisor.syncContext({ overview: null, allSegs: [], activeSegIdx, viewScope });
        paintAll();
        return;
      }
      try {
        // Wait for any just-clicked node deletes to finish persisting before fetching fresh overview (#412)
        await projectDeleteQueue;
        const ov = await api("GET", `/api/canvas/novel/series-overview?bookId=${encodeURIComponent(effBookId)}&projectId=${encodeURIComponent(getActiveProjectId())}`);
        if (closed) return;
        bookOverview = ov;
        allSegs = Array.isArray(ov?.book?.segments) ? ov.book.segments : [];
        if (ov?.project?.id && ov?.project?.vault) {
          projectsById.set(ov.project.id, ov.project);
        }
        if (activeSegIdx < 0 && allSegs.length) {
          const firstStory = allSegs.find((sg) => !isNonStoryPrefaceSegment(sg));
          activeSegIdx = firstStory ? firstStory.index : 0;
        }
        if (viewScope === "current" && allSegs.length) {
          viewScope = activeSegIdx >= 0 ? activeSegIdx : 0;
        }
        plannerAdvisor.syncContext({ overview: bookOverview, allSegs, activeSegIdx, viewScope });
        paintAll();
      } catch (e) {
        if (!closed) {
          plannerAdvisor.syncContext({ overview: null, allSegs: [], activeSegIdx, viewScope });
          paintAll();
        }
      }
    };

    const getViewScopeShortLabel = () => {
      if (viewScope === "all") return "全书";
      if (typeof viewScope === "number" && viewScope >= 0) {
        const sg = allSegs.find((s) => s.index === viewScope);
        return formatSegmentShortLabel(sg, viewScope);
      }
      const sg = activeSegIdx >= 0 ? allSegs.find((s) => s.index === activeSegIdx) : null;
      return activeSegIdx >= 0 ? formatSegmentShortLabel(sg, activeSegIdx) : "本章";
    };

    const paintHeader = () => {
      clear(headerEl);
      const heroMode = isHeroPlannerMode();
      const { bkNode: curBkNode, sNode: curSNode } = getGraphNovelNodes();
      const sNode = findConnectedNode(bibleNode.id, "novel_source") || curSNode;
      const dirNode = findConnectedNode(bibleNode.id, "novel_director");
      const curStyle = resolveCanonicalNovelStyle(bibleNode, dirNode);
      const bookTitle = bibleNode.novelTitle || curBkNode?.novelTitle || sNode?.novelTitle || "未命名小说";
      const counts = getCountsSummary();
      const scopeUnlocked = getActiveScopeUnlockedEntries();
      const isBatchRunning = batchSession.active && batchSession.nodeId === bibleNode.id;
      const anyActive = counts.inFlightCnt > 0 || counts.waitingCnt > 0 || isBatchRunning;
      const viewLabel = getViewScopeShortLabel();

      let statusBadge = null;
      if (!heroMode) {
        if (anyActive) {
          const detailTxt = counts.activeNames.length
            ? `⚡ 绘制中 (${counts.activeNames.join("、")})`
            : `⚡ 定妆生图中 (${counts.inFlightCnt} 进行中)`;
          statusBadge = el("span", { class: "badge badge-accent" }, detailTxt);
        } else if (counts.totalAll > 0 && scopeUnlocked.length === 0) {
          statusBadge = el("span", { class: "badge badge-ok" }, `✓ ${viewLabel}已全锁图 (${counts.lockedAll})`);
        } else if (counts.totalAll > 0) {
          statusBadge = el("span", { class: "badge badge-warn" }, `${viewLabel} · 已锁 ${counts.lockedAll}/${counts.totalAll}`);
        }
      }

      const leftGroup = el("div", { class: "xhs-studio-head-left" },
        el("button", { type: "button", class: "btn btn-sm", onClick: () => close() }, "← 返回画布"),
        el("strong", { class: "xhs-studio-title" }, `🎭 《${bookTitle}》角色与定妆工作台`),
        statusBadge
      );

      // Single unified Style Chip in Header (#410, #411)
      const styleChip = xhsBatch.renderStyleChip(curStyle || "未选画风", {
        size: "xs",
        reason: "全书统一画风，定妆图与正片分镜共用 · 点击更换",
        modelRef: bibleNode.imageModelRef || dirNode?.modelRef || state.modelRef || "",
        onClick: () => {
          openResourceDialog({
            title: "选择统一画风（定妆图与正片分镜共用）",
            items: catalog?.styles || [],
            selected: curStyle,
            onPick: (picked) => {
              if (picked) {
                handleUserStyleChange(bibleNode, picked, {
                  dirNode,
                  onAfter: () => {
                    paintHeader();
                    if (settingsExpanded) paintSubHeader();
                    if (!isHeroPlannerMode()) paintMainCards();
                  },
                });
              }
            },
          });
        },
      });

      const scopeChars = counts.chars || [];
      const scopeUnvoiced = scopeChars.filter((c) => !isCharacterVoiceConfigured(c));
      const isViewingCanvasCur = viewScope === "current" || (typeof viewScope === "number" && viewScope === activeSegIdx);

      const rightGroup = el("div", { class: "xhs-studio-head-right" },
        styleChip,
        (!heroMode && scopeChars.length > 0) ? el("button", {
          type: "button",
          class: "btn btn-sm",
          disabled: voiceDesignBusy,
          style: scopeUnvoiced.length > 0
            ? { color: "var(--accent)", borderColor: "color-mix(in srgb, var(--accent) 48%, var(--line))", fontWeight: "600" }
            : {},
          title: scopeUnvoiced.length > 0
            ? `一键为${viewLabel} ${scopeUnvoiced.length} 名未配声角色由 AI 自动设计声线与试听台词（不覆盖已设声线）`
            : `${viewLabel}角色已全员配声；点击可确认是否重设`,
          onClick: () => { void runStudioAIDesignVoices({ forceOverwrite: scopeUnvoiced.length === 0 }); },
        }, voiceDesignBusy
          ? "⏳ 配声中…"
          : (scopeUnvoiced.length > 0 ? `🎙️ AI 配声线 (${scopeUnvoiced.length})` : "🎙️ 已配声")) : null,
        (!heroMode && isBatchRunning)
          ? el("span", { class: "badge badge-accent mono", style: { padding: "5px 10px" } },
              `进度 ${batchSession.completed}/${batchSession.total}${counts.waitingCnt > 0 ? ` · 待出 ${counts.waitingCnt}` : ""}`
            )
          : null,
        (!heroMode && isBatchRunning && batchSession.pending.length > 0)
          ? el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => stopBatchPendingQueue(),
            }, `⏸ 停止排队 (${batchSession.pending.length})`)
          : null,
        (!heroMode && !isBatchRunning && scopeUnlocked.length > 0)
          ? el("button", {
              type: "button",
              class: "btn btn-sm btn-primary",
              title: `一键批量补齐「${viewLabel}」中 ${scopeUnlocked.length} 张未锁图的人物/道具/场景定妆基准图`,
              onClick: () => { void triggerBatchAssetSheets(bibleNode, scopeUnlocked); },
            }, `🚀 补齐${viewLabel}定妆图 (${scopeUnlocked.length})`)
          : ((!heroMode && !isBatchRunning && isViewingCanvasCur && counts.totalAll > 0)
              ? el("button", {
                  type: "button",
                  class: "btn btn-sm",
                  title: `清空${viewLabel}已有定妆图，并按当前统一画风重新批量绘制`,
                  onClick: () => { void redrawAllCurrentChapterAssets(bibleNode, { onAfter: () => paintAll() }); },
                }, `↻ 重绘${viewLabel}定妆图`)
              : null),
        el("button", {
          type: "button",
          class: "btn btn-sm" + (settingsExpanded ? " btn-soft" : ""),
          title: "展开或收起全局参数（生图模型、清晰度、题材年代、世界观与旁白声线）",
          onClick: () => {
            settingsExpanded = !settingsExpanded;
            mainHeadEl.hidden = !settingsExpanded;
            paintHeader();
            if (settingsExpanded) paintSubHeader();
          },
        }, settingsExpanded ? "⚙️ 参数 ▴" : "⚙️ 参数 ▾"),
        !heroMode ? el("button", {
          type: "button",
          class: "btn btn-sm" + (chatOpen ? " btn-soft" : ""),
          title: "展开或收起右侧「✨ AI 辅助设计」面板（选章规划 + 对话微调）",
          onClick: () => {
            chatOpen = !chatOpen;
            bodyEl.classList.toggle("is-chat-collapsed", !chatOpen);
            chatEl.hidden = !chatOpen;
            paintHeader();
          },
        }, chatOpen ? "✨ 收起 AI 助手" : "✨ AI 助手") : null,
        (!heroMode && counts.lockedAll > 0) ? el("button", {
          type: "button",
          class: "btn btn-sm",
          title: "打开本地定妆图输出文件夹",
          onClick: () => revealWorkPath({ relDir: "工作流/小说设定圣经", create: true }),
        }, "📂 目录") : null,
        (!heroMode && !bibleNode.isVirtual) ? el("button", {
          type: "button",
          class: "btn btn-sm",
          disabled: savingBible,
          title: "保存当前角色与场景设定到跨画布复用库 (Ctrl/Cmd+S)",
          onClick: () => { void saveBibleToLibrary(); },
        }, savingBible ? "保存中…" : "💾 保存") : null
      );

      appendNodes(headerEl, leftGroup, rightGroup);
    };

    const paintChapterRow = () => {
      clear(chapterRowEl);
      const fullPoolCount = getMergedBookPool().length;
      const planSet = plannerAdvisor.getSelectedSet();

      const chWrap = el("div", { class: "pc-cast-ch-chips" });
      chWrap.appendChild(el("button", {
        type: "button",
        class: "pc-cast-ch-pill" + (viewScope === "all" ? " is-active" : ""),
        title: "查看全书所有章节的角色、道具与场景设定卡片（支持分页浏览）",
        onClick: () => {
          viewScope = "all";
          allPage = 1;
          plannerAdvisor.syncContext({ overview: bookOverview, allSegs, activeSegIdx, viewScope });
          paintAll();
        },
      }, `🌐 全部 (${fullPoolCount})`));

      if (allSegs.length) {
        allSegs.forEach((sg) => {
          const isCurView = viewScope === sg.index;
          const isCanvasCur = sg.index === activeSegIdx;
          const isInPlan = planSet.has(sg.index);
          const chRec = getChapterRecordBySeg(sg.index);
          const hasPlannedData = Boolean(
            (chRec?.activeCharacterIds?.length || 0)
            + (chRec?.lookDirectives?.length || 0)
            + Object.keys(chRec?.lookAssignments || {}).length
            + (chRec?.activePropIds?.length || 0)
            + (chRec?.activeSceneIds?.length || 0)
            > 0
          );
          const cls = "pc-cast-ch-pill"
            + (isCurView ? " is-active" : (isInPlan ? " is-in-plan" : ""));
          const shortSegLbl = formatSegmentShortLabel(sg, sg.index);
          chWrap.appendChild(el("button", {
            type: "button",
            class: cls,
            title: `${sg.title}${isCanvasCur ? "（画布当前章）" : ""}${hasPlannedData ? " · 已有章节设定（点击切换查看）" : " · 尚未规划"}`,
            onClick: () => {
              viewScope = sg.index;
              allPage = 1;
              plannerAdvisor.syncContext({ overview: bookOverview, allSegs, activeSegIdx, viewScope });
              paintAll();
            },
          },
            isCanvasCur ? `★ ${shortSegLbl}` : shortSegLbl,
            hasPlannedData && !isCurView ? el("span", { style: { fontSize: "9px", color: "var(--ok, #1d8f5b)" } }, "●") : null
          ));
        });
      } else {
        chWrap.appendChild(el("button", {
          type: "button",
          class: "pc-cast-ch-pill" + (viewScope !== "all" ? " is-active" : ""),
          onClick: () => {
            viewScope = "current";
            paintAll();
          },
        }, "★ 当前画布章节"));
      }

      // Pure chapter navigation strip ONLY — AI planning lives in centered Hero (State A) or right AI Co-Pilot (State B) (#411)
      appendNodes(chapterRowEl,
        el("div", { class: "row", style: { gap: "6px", alignItems: "center", flex: "1", minWidth: "0" } },
          el("strong", { style: { fontSize: "12px", flexShrink: "0" } }, "章节:"),
          chWrap
        )
      );
    };

    const paintFilterBar = () => {
      const counts = getCountsSummary();
      clear(filterPillsHost);
      [
        ["all", `全部 ${counts.totalAll}`],
        ["character", `👤 人物 ${counts.chars.length}`],
        ["prop", `🗡️ 道具 ${counts.props.length}`],
        ["scene", `🏯 场景 ${counts.scenes.length}`],
        ["unlocked", `⏳ 待锁 ${counts.totalAll - counts.lockedAll}`],
        ["locked", `✓ 已锁 ${counts.lockedAll}`],
      ].forEach(([fid, label]) => {
        filterPillsHost.appendChild(el("button", {
          type: "button",
          class: "pc-xhs-filter-pill" + (studioFilter === fid ? " is-active" : ""),
          onClick: () => {
            studioFilter = fid;
            allPage = 1;
            paintFilterBar();
            paintMainCards();
          },
        }, label));
      });

      clear(quickAddHost);
      [
        ["character", "＋ 人物"],
        ["prop", "＋ 道具"],
        ["scene", "＋ 场景"],
      ].forEach(([k, lbl]) => {
        quickAddHost.appendChild(el("button", {
          type: "button",
          class: "btn btn-sm",
          style: { fontSize: "11.5px", padding: "3px 8px" },
          onClick: () => addNewAssetAndFocus(k),
        }, lbl));
      });
      quickAddHost.appendChild(el("div", { class: "xhs-studio-layout-seg", role: "group" },
        el("button", {
          type: "button",
          class: "pc-xhs-gate-chip" + (studioLayout === "grid" ? " is-active" : ""),
          onClick: () => {
            studioLayout = "grid";
            paintFilterBar();
            paintMainCards();
          },
        }, "⊞ 卡片"),
        el("button", {
          type: "button",
          class: "pc-xhs-gate-chip" + (studioLayout === "list" ? " is-active" : ""),
          onClick: () => {
            studioLayout = "list";
            paintFilterBar();
            paintMainCards();
          },
        }, "☰ 宽卡")
      ));
    };
    const paintRail = () => paintFilterBar();

    searchIn.addEventListener("input", () => {
      studioSearch = searchIn.value;
      allPage = 1;
      paintFilterBar();
      paintMainCards();
    });

    const paintSubHeader = () => {
      clear(mainHeadEl);
      const dirNode = findConnectedNode(bibleNode.id, "novel_director");

      const modelSel = buildVendorImageModelSelect(modRes, bibleNode.imageModelRef || "", {
        allowFollow: true,
        followLabel: "🔗 跟随导演台生图模型",
      });
      modelSel.style.width = "220px";
      modelSel.addEventListener("change", () => {
        bibleNode.imageModelRef = modelSel.value;
        if (modelSel.value) writeModelPref("canvas", "image", modelSel.value);
        recordEdit(false);
        paintSubHeader();
      });

      const effRes = bibleNode.resolution || dirNode?.resolution || "1k";
      const resSel = el("select", { class: "select select-sm", style: { width: "74px" }, title: "定妆图清晰度" },
        ...["1k", "2k", "4k"].map((r) => el("option", { value: r, selected: effRes === r }, r.toUpperCase()))
      );
      resSel.addEventListener("change", () => {
        bibleNode.resolution = resSel.value;
        recordEdit(false);
      });

      const genreIn = el("input", {
        class: "input",
        type: "text",
        value: bibleNode.genre || "",
        placeholder: "题材（如：古风仙侠）",
        style: { width: "145px", padding: "5px 8px", fontSize: "12.5px" },
      });
      genreIn.addEventListener("change", () => {
        bibleNode.genre = genreIn.value.trim();
        recordEdit(false);
      });

      const eraIn = el("input", {
        class: "input",
        type: "text",
        value: bibleNode.eraSpec || "",
        placeholder: "具象年代与服制建筑基准（如：架空北宋乡野粗麻短褐与夯土农舍，防朝代混搭）…",
        style: { flex: "1", minWidth: "220px", padding: "5px 9px", fontSize: "12.5px" },
      });
      eraIn.addEventListener("change", () => {
        bibleNode.eraSpec = eraIn.value.trim();
        recordEdit(false);
      });

      const worldIn = el("input", {
        class: "input",
        type: "text",
        value: bibleNode.worldSummary || "",
        placeholder: "世界观美术与光影色调氛围（会自动注入所有定妆提示词）…",
        style: { flex: "1", minWidth: "200px", padding: "5px 9px", fontSize: "12.5px" },
      });
      worldIn.addEventListener("change", () => {
        bibleNode.worldSummary = worldIn.value.trim();
        recordEdit(false);
      });

      const activePid = getActiveProjectId();
      if (activePid && !projectsById.has(activePid) && !inflightProjectLoads.has(activePid)) {
        void loadProjectDetail(activePid).then(() => paintAll());
      }

      const studioNarrBox = buildBibleNarratorVoiceBox(bibleNode, (rerender) => {
        const vNode = (state.graph?.nodes || []).find((n) => n.type === "novel_video");
        if (vNode && bibleNode.narratorMode !== "character") {
          if (bibleNode.narratorVoiceId) vNode.narratorVoiceId = bibleNode.narratorVoiceId;
          if (bibleNode.narratorVoicePrompt) vNode.narratorVoicePrompt = bibleNode.narratorVoicePrompt;
          if (bibleNode.narratorAuditionLine) vNode.narratorAuditionLine = bibleNode.narratorAuditionLine;
        }
        recordEdit(false);
        if (typeof autoSaveExecutedCanvas === "function") {
          void autoSaveExecutedCanvas({ reason: "voice_cast", triggerAIName: false });
        }
        scheduleVoiceVaultSync(bibleNode);
        if (rerender) {
          paintSubHeader();
          paintMainCards();
        }
      }, {
        compact: false,
        getSampleText: () => {
          const sNode = (state.graph?.nodes || []).find((n) => n.type === "novel_source");
          return sNode?.novelText || "";
        },
      });

      // Only non-duplicated global parameters live here (Style & AI Voice live exclusively in the top Header #410)
      appendNodes(mainHeadEl,
        el("div", { class: "col", style: { gap: "8px", flex: "1", minWidth: "0" } },
          el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
            el("div", { class: "row", style: { gap: "5px", alignItems: "center" } },
              el("span", { class: "muted", style: { fontSize: "12px" } }, "生图模型："),
              modelSel,
              resSel
            ),
            genreIn,
            eraIn
          ),
          el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
            worldIn
          ),
          studioNarrBox
        )
      );
    };

    const paintMainCards = () => {
      clear(mainGridEl);
      clear(mainFootEl);
      clear(pagerEl);
      pagerEl.hidden = true;

      mainGridEl.className = "xhs-studio-slides " + (studioLayout === "list" ? "is-list" : "is-grid");

      const filtered = getFilteredEntries();
      if (!filtered.length) {
        const hasActiveFilter = studioFilter !== "all" || Boolean(studioSearch.trim());
        mainGridEl.appendChild(el("div", { class: "xhs-studio-empty" },
          el("strong", { style: { fontSize: "15px" } },
            hasActiveFilter ? "当前筛选条件下暂无匹配卡片" : "当前章节暂无设定卡片"
          ),
          el("p", { class: "muted", style: { margin: "6px 0 14px", maxWidth: "460px", lineHeight: "1.6", fontSize: "12.5px" } },
            hasActiveFilter
              ? "可以清空搜索关键词或切回「全部」查看本章卡片。"
              : "可点击筛选栏右侧「＋ 人物 / ＋ 道具 / ＋ 场景」手动创建设定卡片，或在画布「1. 小说导入与管理」载入小说启用 AI 规划。"
          ),
          hasActiveFilter
            ? el("button", {
                type: "button",
                class: "btn btn-sm",
                onClick: () => {
                  studioFilter = "all";
                  studioSearch = "";
                  searchIn.value = "";
                  paintFilterBar();
                  paintMainCards();
                },
              }, "↺ 重置筛选")
            : null
        ));
        return;
      }

      let pageEntries = filtered;
      if (viewScope === "all" && filtered.length > ALL_PAGE_SIZE) {
        const totalPages = Math.max(1, Math.ceil(filtered.length / ALL_PAGE_SIZE));
        if (allPage > totalPages) allPage = totalPages;
        if (allPage < 1) allPage = 1;
        const startIdx = (allPage - 1) * ALL_PAGE_SIZE;
        pageEntries = filtered.slice(startIdx, startIdx + ALL_PAGE_SIZE);

        pagerEl.hidden = false;
        const pagesHost = el("div", { class: "pc-cast-pager-pages" });
        const maxButtons = 7;
        let pStart = Math.max(1, allPage - 3);
        let pEnd = Math.min(totalPages, pStart + maxButtons - 1);
        if (pEnd - pStart + 1 < maxButtons) pStart = Math.max(1, pEnd - maxButtons + 1);
        for (let p = pStart; p <= pEnd; p++) {
          pagesHost.appendChild(el("button", {
            type: "button",
            class: "btn btn-sm" + (p === allPage ? " btn-primary" : ""),
            style: { minWidth: "30px", padding: "3px 7px" },
            onClick: () => {
              allPage = p;
              paintMainCards();
              mainScrollEl.scrollTop = 0;
            },
          }, String(p)));
        }
        pagerEl.append(
          el("span", { class: "muted", style: { fontSize: "12px" } },
            `全书共 ${filtered.length} 项设定 · 第 ${allPage} / ${totalPages} 页（每页 ${ALL_PAGE_SIZE} 张卡片）`
          ),
          el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
            el("button", {
              type: "button",
              class: "btn btn-sm",
              disabled: allPage <= 1,
              onClick: () => {
                allPage = Math.max(1, allPage - 1);
                paintMainCards();
                mainScrollEl.scrollTop = 0;
              },
            }, "← 上一页"),
            pagesHost,
            el("button", {
              type: "button",
              class: "btn btn-sm",
              disabled: allPage >= totalPages,
              onClick: () => {
                allPage = Math.min(totalPages, allPage + 1);
                paintMainCards();
                mainScrollEl.scrollTop = 0;
              },
            }, "下一页 →")
          )
        );
      }

      pageEntries.forEach(({ kind, item, idx, inCurrentNode = true, chapterNums = [], chapterLookId = "", chapterDirective = null }) => {
        const meta = KIND_META[kind] || KIND_META.character;
        const cardKey = `${kind}:${item.id}`;
        const effLayout = String(item.layout || meta.defLayout || "").trim();
        const effRatio = String(item.ratio || meta.defRatio || "3:4").trim();
        const layObj = effLayout
          ? (catalog?.layouts || []).find((l) => String(resourceId(l) || "").toUpperCase() === effLayout.toUpperCase())
          : null;

        const nameIn = el("input", {
          class: "input",
          type: "text",
          value: item.name || "",
          placeholder: `${meta.label}名称`,
          style: { width: "132px", fontWeight: "600", padding: "4px 8px", fontSize: "13px" },
        });
        nameIn.addEventListener("input", () => {
          item.name = nameIn.value.trim();
          recordEdit(false);
          paintRail();
        });

        const roleIn = kind === "character"
          ? el("input", {
              class: "input",
              type: "text",
              value: item.roleTag || "",
              placeholder: "女主/男主/配角",
              style: { width: "92px", padding: "4px 7px", fontSize: "12px" },
            })
          : null;
        if (roleIn) {
          roleIn.addEventListener("input", () => {
            item.roleTag = roleIn.value.trim();
            recordEdit(false);
            paintRail();
          });
        }

        const layoutBtn = el("button", {
          type: "button",
          class: "pc-novel-slide-layout-pill",
          title: "点击切换此定妆图的版式（人物默认 IP-002 三视图，道具/场景默认纯视觉设定图）",
          onClick: () => {
            openResourceDialog({
              title: `选择「${item.name || meta.label}」定妆图版式`,
              items: catalog?.layouts || [],
              selected: effLayout,
              allowEmpty: true,
              onPick: (picked) => {
                item.layout = picked || "";
                recordEdit(false);
                paintMainCards();
              },
            });
          },
        }, effLayout ? `📐 ${effLayout}${layObj ? " " + resourceName(layObj) : ""}` : "📐 纯视觉设定");

        const ratioSel = el("select", {
          class: "select select-sm",
          style: { width: "70px", padding: "2px 6px", fontSize: "11.5px" },
          title: "定妆图画幅比例",
        },
          ...["4:3", "1:1", "3:4", "16:9", "9:16"].map((r) => el("option", { value: r, selected: effRatio === r }, r))
        );
        ratioSel.addEventListener("change", () => {
          item.ratio = ratioSel.value;
          recordEdit(false);
        });

        if (kind === "character") {
          syncCharacterActiveLookFields(item);
          if (chapterLookId && (item.looks || []).some((l) => l.id === chapterLookId) && item.activeLookId !== chapterLookId) {
            item.activeLookId = chapterLookId;
            syncCharacterActiveLookFields(item);
          }
        }
        const persistCardMutation = () => {
          recordEdit(false);
          if (!inCurrentNode) {
            persistProjectVaultSilent(getActiveProj());
          } else if (getActiveProjectId()) {
            persistProjectVaultSilent(getActiveProj());
          }
        };
        const scopeSel = el("select", {
          class: "select select-sm",
          style: { width: "108px", padding: "2px 6px", fontSize: "11px" },
          title: "设定常驻级别：过场场景/配角在后续章节中自动退居后台，需要时切到「全部」卡片即可查看",
        },
          ...NOVEL_ASSET_SCOPE_OPTIONS.map(([val, lbl]) => el("option", { value: val, selected: normalizeNovelAssetScope(item.scope, "arc") === val }, lbl.slice(0, 6)))
        );
        scopeSel.addEventListener("change", () => {
          item.scope = scopeSel.value;
          persistCardMutation();
        });

        const previewHost = el("div", { "data-bible-preview-key": cardKey }, buildAssetPreviewDOM(kind, item));

        const lookBarEl = kind === "character"
          ? renderCharacterLookBar(bibleNode, item, {
              compact: false,
              onChanged: () => {
                if (typeof viewScope === "number" && viewScope >= 0) {
                  const chRecNow = getChapterRecordBySeg(viewScope);
                  if (chRecNow) {
                    chRecNow.lookAssignments = chRecNow.lookAssignments || {};
                    chRecNow.lookAssignments[item.id] = item.activeLookId;
                  }
                }
                persistCardMutation();
                paintAll();
              },
            })
          : null;

        const baseIdentityRow = kind === "character"
          ? (() => {
              const bfIn = el("input", {
                class: "input",
                type: "text",
                value: item.baseFeatures || "",
                placeholder: "跨时期恒定面部骨相与神韵（如：皮肤微黑、眉眼沉稳内敛的普通农家少年骨相）",
                style: { flex: "1", fontSize: "12px", padding: "4px 8px" },
              });
              bfIn.addEventListener("input", () => {
                item.baseFeatures = bfIn.value;
                persistCardMutation();
              });
              const aliasIn = el("input", {
                class: "input",
                type: "text",
                value: Array.isArray(item.aliases) ? item.aliases.join("、") : "",
                placeholder: "小名/别称（如：二愣子）",
                style: { width: "136px", fontSize: "12px", padding: "4px 8px" },
              });
              aliasIn.addEventListener("change", () => {
                item.aliases = aliasIn.value.split(/[、,，/｜|]+/).map((s) => s.trim()).filter(Boolean).slice(0, 8);
                persistCardMutation();
              });
              return el("div", { class: "col", style: { gap: "6px", width: "100%" } },
                el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } }, bfIn, aliasIn),
                buildCharacterVoicePickerRow(item, () => {
                  persistCardMutation();
                  if (typeof autoSaveExecutedCanvas === "function") {
                    void autoSaveExecutedCanvas({ reason: "voice_cast", triggerAIName: false });
                  }
                  if (inCurrentNode) scheduleVoiceVaultSync(bibleNode);
                }, {
                  getBible: () => ({
                    title: bibleNode.novelTitle || "",
                    genre: bibleNode.genre || "",
                    eraSpec: bibleNode.eraSpec || "",
                    worldSummary: bibleNode.worldSummary || "",
                    narrativePov: bibleNode.narrativePov || "first_person",
                    characters: getMergedBookPool().filter((e) => e.kind === "character").map((e) => e.item),
                  }),
                  getSampleText: () => {
                    const sNode = (state.graph?.nodes || []).find((n) => n.type === "novel_source");
                    return sNode?.novelText || "";
                  },
                })
              );
            })()
          : (kind === "prop"
              ? (() => {
                  const inscIn = el("input", {
                    class: "input",
                    type: "text",
                    value: item.inscription || "",
                    placeholder: "表面真实题字（如：长生经；留空则强制无字表面，防封皮印出设定标签）",
                    style: { flex: "1", fontSize: "12px", padding: "4px 8px" },
                  });
                  inscIn.addEventListener("change", () => {
                    item.inscription = inscIn.value.trim();
                    persistCardMutation();
                  });
                  const pAliasIn = el("input", {
                    class: "input",
                    type: "text",
                    value: Array.isArray(item.aliases) ? item.aliases.join("、") : "",
                    placeholder: "前文指代/别称（如：墨大夫的旧书）",
                    style: { width: "176px", fontSize: "12px", padding: "4px 8px" },
                  });
                  pAliasIn.addEventListener("change", () => {
                    item.aliases = pAliasIn.value.split(/[、,，/｜|]+/).map((s) => s.trim()).filter(Boolean).slice(0, 8);
                    persistCardMutation();
                  });
                  return el("div", { class: "row", style: { gap: "6px", width: "100%", alignItems: "center", flexWrap: "wrap" } }, inscIn, pAliasIn);
                })()
              : null);

        const sceneVariantRow = kind === "scene"
          ? (() => {
              const vars = Array.isArray(item.variants) ? item.variants : [];
              return el("div", { class: "pc-novel-look-bar is-compact" },
                ...vars.map((v, vIdx) => el("span", { class: "pc-novel-look-chip", title: v.description || "" },
                  `🏮 ${v.label}`,
                  el("button", {
                    type: "button",
                    class: "icon-btn",
                    style: { fontSize: "10px", padding: "0 2px", marginLeft: "3px" },
                    onClick: () => {
                      item.variants.splice(vIdx, 1);
                      recordEdit(false);
                      paintMainCards();
                    },
                  }, "×")
                )),
                el("button", {
                  type: "button",
                  class: "pc-novel-look-chip is-add",
                  onClick: () => openAddSceneVariantModal(bibleNode, item, () => paintMainCards()),
                }, "＋ 状态变体（昼夜/天气/战损）")
              );
            })()
          : null;

        const activeLookObj = kind === "character"
          ? ((item.looks || []).find((l) => l.id === item.activeLookId) || item.looks?.[0])
          : null;

        const descTa = el("textarea", {
          class: "textarea xhs-studio-theme-ta",
          rows: "4",
          style: { minHeight: "108px", fontSize: "13px", lineHeight: "1.6" },
          placeholder: kind === "character"
            ? "当前激活造型的外貌与常服锚点（年龄体态、发型发色、标志性服饰与配色，勿写单镜头临时动作）…"
            : (kind === "prop"
              ? "道具材质、颜色、具体器型与表面纹样细节（勿写人物动作）…"
              : "纯环境空间建筑结构、标志性陈设与光影天气氛围（勿写任何人物）…"),
        });
        descTa.value = kind === "character" ? (activeLookObj?.appearance ?? item.appearance ?? "") : (item.description || "");
        descTa.addEventListener("input", () => {
          if (kind === "character") {
            if (activeLookObj) activeLookObj.appearance = descTa.value;
            item.appearance = descTa.value;
          } else {
            item.description = descTa.value;
          }
          persistCardMutation();
        });
        bindAutoGrowAssetTa(descTa, 108, 320);

        const wardrobeIn = null;

        const singleGenBtn = el("button", {
          type: "button",
          "data-bible-genbtn-key": cardKey,
          onClick: () => {
            void triggerSingleAssetSheet(bibleNode, kind, item);
          },
        });
        syncActionBtnState(singleGenBtn, kind, item);

        const chapterMetaBadges = [];
        if (viewScope === "all" && chapterNums.length) {
          const chTxt = chapterNums.length <= 4
            ? `第${chapterNums.join("、")}章`
            : `第${chapterNums.slice(0, 3).join("、")}…等${chapterNums.length}章`;
          chapterMetaBadges.push(el("span", { class: "badge mono", style: { fontSize: "10.5px" } }, chTxt));
        }
        if (kind === "character" && (chapterLookId || chapterDirective)) {
          const targetLk = (item.looks || []).find((l) => l.id === chapterLookId || l.id === chapterDirective?.lookId);
          const dirParts = [];
          if (targetLk?.label || chapterDirective?.lookLabel) {
            dirParts.push(`👗 本章造型：${targetLk?.label || chapterDirective.lookLabel}`);
          }
          if (chapterDirective?.switchToLookId) {
            const swLk = (item.looks || []).find((l) => l.id === chapterDirective.switchToLookId);
            dirParts.push(`→ 中途换：${swLk?.label || chapterDirective.switchToLookId}`);
          }
          if (chapterDirective?.deltaNote) {
            dirParts.push(`微状态：${chapterDirective.deltaNote}`);
          }
          if (dirParts.length) {
            chapterMetaBadges.push(el("span", { class: "pc-cast-directive-pill" }, dirParts.join(" · ")));
          }
        }
        if (!inCurrentNode && viewScope === "all") {
          chapterMetaBadges.push(el("button", {
            type: "button",
            class: "btn btn-sm",
            style: { padding: "1px 7px", fontSize: "10.5px" },
            title: "将该设定加入当前画布章节，便于在当前章分镜中直接引用",
            onClick: () => {
              recallVaultAssetToChapter(bibleNode, kind, item);
              paintAll();
            },
          }, "＋ 引入当前画布章"));
        }

        const card = el("article", {
          class: "xhs-studio-slide-card pc-bible-studio-card" + (highlightedCardKey === cardKey ? " is-highlighted" : ""),
          "data-bible-card-key": cardKey,
        },
          el("div", { class: "xhs-studio-card-head" },
            el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
              el("span", { class: "pc-xhs-slide-num mono" + (kind === "character" ? " is-cover" : "") }, `${meta.icon} ${meta.label}#${idx + 1}`),
              nameIn,
              roleIn,
              scopeSel
            ),
            el("div", { class: "row", style: { gap: "4px", alignItems: "center" } },
              layoutBtn,
              ratioSel,
              el("button", {
                type: "button",
                class: "icon-btn",
                title: `彻底删除此${meta.label}（同步从本章与全书设定库移除，不再复活）`,
                onClick: () => {
                  void deleteBibleAsset(bibleNode, kind, item, {
                    removeFromProject: true,
                    onDone: () => {
                      if (bookOverview?.project?.id && projectsById.has(bookOverview.project.id)) {
                        bookOverview.project = projectsById.get(bookOverview.project.id);
                      }
                      paintAll();
                    },
                  });
                },
              }, "×")
            )
          ),
          chapterMetaBadges.length ? el("div", { class: "row", style: { gap: "5px", flexWrap: "wrap", alignItems: "center" } }, ...chapterMetaBadges) : null,
          lookBarEl,
          baseIdentityRow,
          sceneVariantRow,
          previewHost,
          el("label", { class: "pc-xhs-field xhs-studio-theme-field" },
            el("span", null, kind === "character" && activeLookObj
              ? `当前造型「${activeLookObj.label}」静态视觉锚点（正片出场时自动注入）`
              : `锁定${meta.label}静态视觉锚点（正片每镜出场时自动注入）`),
            descTa
          ),
          wardrobeIn,
          el("div", { class: "xhs-studio-card-foot" },
            el("div", { class: "row", style: { gap: "4px", alignItems: "center", flexWrap: "wrap" } },
              el("button", {
                type: "button",
                class: "btn btn-sm",
                title: "预览拼接后的完整定妆提示词",
                onClick: () => { void previewAssetAssembledPrompt(bibleNode, kind, item); },
              }, "👁 提示词"),
              openRefPickerForList ? el("button", {
                type: "button",
                class: "btn btn-sm",
                title: "从图鉴或历史作品库选择已有图片锁定为定妆图",
                onClick: () => {
                  openRefPickerForList(item.refSpecs || [], 1, meta.role, (picked) => {
                    const nextSpecs = (picked || []).slice(0, 1).map((r) => ({
                      ...r,
                      role: meta.role,
                      label: item.name || meta.label,
                      note: getAssetDescText(kind, item),
                    }));
                    if (kind === "character") {
                      syncCharacterActiveLookFields(item);
                      const lk = (item.looks || []).find((l) => l.id === item.activeLookId) || item.looks?.[0];
                      if (lk) lk.refSpecs = nextSpecs;
                      syncCharacterActiveLookFields(item);
                    } else {
                      item.refSpecs = nextSpecs;
                    }
                    recordEdit(false);
                    if (!inCurrentNode) {
                      persistProjectVaultSilent(getActiveProj(), { immediate: true });
                    } else if (getActiveProjectId()) {
                      void syncCurrentChapterToProject({ silent: true });
                    }
                    refreshLiveSlots();
                  });
                },
              }, "🖼 选图") : null,
              el("button", {
                type: "button",
                class: "btn btn-sm",
                title: "上传本地图片锁定为定妆基准图",
                onClick: () => {
                  pendingUploadTarget = { kind, item, inCurrentNode };
                  hiddenUploadIn.click();
                },
              }, "📁 上传")
            ),
            singleGenBtn
          )
        );
        mainGridEl.appendChild(card);
      });
    };

    const paintAll = () => {
      const heroMode = isHeroPlannerMode();
      filterBarEl.hidden = heroMode;
      heroHostEl.hidden = !heroMode;
      mainScrollEl.hidden = heroMode;
      const showRightChat = !heroMode && chatOpen;
      chatEl.hidden = !showRightChat;
      bodyEl.classList.toggle("is-chat-collapsed", !showRightChat);

      paintHeader();
      paintChapterRow();
      if (settingsExpanded) paintSubHeader();
      plannerAdvisor.paintAll({ heroMode });
      if (!heroMode) {
        paintFilterBar();
        paintMainCards();
      }
    };

    const unregBibleStudioSave = registerSaveShortcut({
      id: "canvas-novel-bible-studio",
      element: overlay,
      priority: 30,
      when: () => !bibleNode.isVirtual,
      onSave: () => saveBibleToLibrary(),
    });

    const onKeyDown = (e) => {
      if (e.key === "Escape") {
        if (document.querySelector(".modal-backdrop:not([hidden]), .lightbox-backdrop, .media-lightbox, .lb-backdrop")) return;
        e.preventDefault();
        close();
      }
    };

    const close = () => {
      if (closed) return;
      closed = true;
      unregBibleStudioSave();
      try { plannerAdvisor.destroy(); } catch {}
      document.removeEventListener("keydown", onKeyDown);
      overlay.remove();
      activeBibleStudio = null;
      if (!bibleNode.isVirtual) recordEdit(true);
    };

    activeBibleStudio = {
      nodeId: bibleNode.id,
      bibleNode,
      getActiveProject: () => getActiveProj(),
      syncProjectSilent: (savedProj) => {
        if (!savedProj?.id) return;
        if (bookOverview) bookOverview.project = savedProj;
      },
      refreshLiveSlots,
      paintAll,
      syncProject: (savedProj) => {
        if (!savedProj?.id) return;
        if (bookOverview) {
          bookOverview.project = savedProj;
          plannerAdvisor.syncContext({ overview: bookOverview, allSegs, activeSegIdx, viewScope });
        }
        if (!closed) paintAll();
      },
      applyOpenOpts: ({ initialScope: sc = "", segmentIndices: segs = [], onAppliedAndRun: runCb = null } = {}) => {
        if (sc === "all") {
          viewScope = "all";
          allPage = 1;
        } else if (Array.isArray(segs) && segs.length) {
          viewScope = Number(segs[0]);
          allPage = 1;
          plannerAdvisor.setCustomSegments(segs, runCb);
        }
        plannerAdvisor.syncContext({ overview: bookOverview, allSegs, activeSegIdx, viewScope });
      },
      focusAsset: (kind, id) => {
        highlightedCardKey = `${kind}:${id}`;
        studioFilter = "all";
        paintAll();
        requestAnimationFrame(() => {
          const cardEl = mainGridEl.querySelector(`[data-bible-card-key="${highlightedCardKey}"]`);
          if (cardEl) cardEl.scrollIntoView({ behavior: "smooth", block: "center" });
        });
      },
      close,
    };

    document.body.appendChild(overlay);
    document.addEventListener("keydown", onKeyDown);
    paintAll();
    void loadWorkbenchOverview();
    if (highlightedCardKey) {
      requestAnimationFrame(() => {
        const cardEl = mainGridEl.querySelector(`[data-bible-card-key="${highlightedCardKey}"]`);
        if (cardEl) cardEl.scrollIntoView({ behavior: "smooth", block: "center" });
      });
    }
    if (hasAnyInFlightAssetJob()) {
      scheduleAssetStatusPoll(400);
    }
  }

  function renderNovelBibleNodeBody(node) {
    const wrap = el("div", { class: "col pc-xhs-node-body pc-novel-node-body", style: { gap: "8px" } });
    if (node.assetKitId && node.assetKitId !== "kit_default") {
      wrap.appendChild(el("div", { class: "pc-art-link-banner" },
        el("span", { class: "muted", style: { fontSize: "11px", flex: "1" } }, `📦 已关联资产库（${(node.characters || []).length} 角色 · ${(node.props || []).length} 道具 · ${(node.scenes || []).length} 场景）`),
        el("button", {
          type: "button",
          class: "pc-link-btn",
          style: { fontSize: "11px" },
          onClick: () => ctx?.go?.("asset-kits", { kitId: node.assetKitId }),
        }, "去资产库管理 →")
      ));
    }

    const presetSel = el("select", { class: "select select-sm", style: { flex: "1", minWidth: "0" }, "aria-label": "选择或加载角色设定集" });
    const fillPresets = () => {
      clear(presetSel);
      const customLbl = node.novelTitle && node.novelTitle !== "烬雪断簪录"
        ? `📖 《${node.novelTitle}》专属角色设定`
        : "✨ 当前画布角色设定";
      presetSel.appendChild(el("option", { value: CUSTOM_BIBLE_ID }, customLbl));
      const mine = biblesCache.filter((b) => !b.builtin);
      const builtins = biblesCache.filter((b) => b.builtin);
      if (mine.length) {
        const g = el("optgroup", { label: "已保存的小说设定集" });
        mine.forEach((b) => g.appendChild(el("option", { value: b.id }, `[我的] ${b.title}`)));
        presetSel.appendChild(g);
      }
      if (builtins.length) {
        const g = el("optgroup", { label: "内置示例设定集" });
        builtins.forEach((b) => g.appendChild(el("option", { value: b.id }, `[示例] ${b.title}`)));
        presetSel.appendChild(g);
      }
      const cur = String(node.presetId || CUSTOM_BIBLE_ID);
      presetSel.value = Array.from(presetSel.options).some((o) => o.value === cur) ? cur : CUSTOM_BIBLE_ID;
    };
    fillPresets();
    if (!biblesLoaded) {
      ensureBiblesLoaded().then(() => fillPresets());
    }

    presetSel.addEventListener("change", () => {
      const pickedId = presetSel.value;
      node.presetId = pickedId;
      const found = biblesCache.find((b) => b.id === pickedId);
      if (found) {
        node.novelTitle = found.title || "";
        node.genre = found.genre || "";
        node.worldSummary = found.worldSummary || "";
        if (found.style) applyCanonicalNovelStyle(node, found.style, { userPicked: true });
        node.narrativePov = found.narrativePov || "first_person";
        node.characters = JSON.parse(JSON.stringify(found.characters || []));
        node.props = JSON.parse(JSON.stringify(found.props || []));
        node.scenes = JSON.parse(JSON.stringify(found.scenes || []));
        // Auto-enable incremental Bible merge on connected source node so Chapter 2+ analysis never wipes loaded casting sheets (#328).
        const sNode = findConnectedNode(node.id, "novel_source");
        if (sNode) {
          if (!sNode.novelTitle && found.title) sNode.novelTitle = found.title;
          sNode.narrativePov = node.narrativePov;
          sNode.incrementalBible = true;
        }
        const refCnt = countBibleLockedRefs(node);
        toast(`已复用角色设定集「${found.title}」（含 ${refCnt} 张定妆图${found.style ? ` · 画风 ${found.style}` : ""}），已自动开启连载增量合并`);
      }
      recordEdit(true);
    });

    const curCustom = biblesCache.find((b) => !b.builtin && b.id === node.presetId);
    const saveBibleBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      title: curCustom
        ? `原地更新已保存的角色设定集「${curCustom.title}」（同步最新角色、定妆图与统一画风）`
        : "保存当前人物/道具/场景设定集（含全部定妆图与统一画风），供后续续章或其他画布一键复用",
      onClick: () => { void syncBibleToLibrary(node, { silent: false }); },
    }, curCustom ? "💾 更新库" : "💾 存库");
    const delBibleBtn = curCustom ? el("button", {
      type: "button",
      class: "btn btn-sm btn-danger",
      title: `删除已存设定集「${curCustom.title}」`,
      onClick: async () => {
        try {
          await api("DELETE", `/api/canvas/novel/bibles/${encodeURIComponent(curCustom.id)}`);
          node.presetId = CUSTOM_BIBLE_ID;
          await ensureBiblesLoaded();
          renderWorkspace();
          pulseAnchor(null, "muted");
        } catch (e) {
          toast(e?.message || "删除失败");
        }
      },
    }, "🗑") : null;

    const eraNodeIn = el("input", {
      class: "input",
      type: "text",
      value: node.eraSpec || "",
      placeholder: "具象年代与服制基准（如：架空北宋乡野粗麻短褐与夯土农舍）",
    });
    eraNodeIn.addEventListener("change", () => {
      node.eraSpec = eraNodeIn.value.trim();
      recordEdit(false);
    });

    const worldIn = el("input", {
      class: "input",
      type: "text",
      value: node.worldSummary || "",
      placeholder: "世界观与光影基调（如：仙侠古风山门云海、冷暖光影电影感）",
    });
    worldIn.addEventListener("change", () => {
      node.worldSummary = worldIn.value.trim();
      recordEdit(false);
    });

    const dirNodeForBible = findConnectedNode(node.id, "novel_director");
    const canonicalStyle = resolveCanonicalNovelStyle(node, dirNodeForBible);
    const bibleStyleChip = xhsBatch.renderStyleChip(canonicalStyle || "未选画风", {
      size: "md",
      reason: "定妆基准图与下游正片分镜共用统一画风 · 点击更换",
      modelRef: state.modelRef || node.imageModelRef || dirNodeForBible?.modelRef || "",
      onClick: () => {
        openResourceDialog({
          title: "选择统一画风（定妆基准图与正片分镜共用）",
          items: catalog?.styles || [],
          selected: canonicalStyle,
          onPick: (picked) => {
            if (picked) {
              handleUserStyleChange(node, picked, { dirNode: dirNodeForBible });
            }
          },
        });
      },
    });

    const chars = node.characters || [];
    const props = node.props || [];
    const scenes = node.scenes || [];
    const source = findConnectedNode(node.id, "novel_source");
    const dialogue = scriptDialogue(node, source?.novelText);
    const editVoice = node.assetKitId ? ch => ctx.go("asset-kits", { kitId: node.assetKitId, voiceCharacterId: ch.id }) : null;
    if (node.assetMode === "snapshot") {
      wrap.appendChild(el("div", { class: "pc-chapter-heading" }, bibleStyleChip,
        source?.novelStudioRef?.useAdaptation && node.assetKitId ? chapterRefresh(node) : null));
      const images = [];
      const add = (title, item) => {
        const path = item.refSpecs?.[0]?.path || item.refSpecs?.[0]?.localPath;
        if (path) images.push({ title, path, thumb: path });
      };
      for (const ch of chars) {
        if (!ch.looks?.length) add(ch.name, ch);
        else for (const look of ch.looks) add([ch.name, look.age, look.label].filter(Boolean).join(" · "), look);
      }
      for (const item of [...scenes, ...props]) add(item.name, item);
      appendNodes(wrap,
        el("div", { class: "pc-script-gallery" }, ...images.map((image, index) =>
          el("button", { type: "button", title: image.title,
            onClick: () => openMediaLightbox({ items: images, index, title: "本章参考图" }),
          }, el("img", { src: localImg(image.path, 220, node.assetRefreshVersion), alt: image.title, loading: "lazy" }),
          el("span", null, image.title)))),
        chapterVoiceList(node, dialogue, editVoice),
        node.shotLookNotes?.length ? el("details", { class: "pc-script-notes" },
          el("summary", null, "造型关联 · " + node.shotLookNotes.length),
          ...node.shotLookNotes.map(note => el("div", null, note))) : null,
        node.chapterScopedTextSig === "" && source?.novelStudioRef?.useAdaptation
          ? el("small", { class: "muted" }, "稿件已更新，如有角色或造型变化，请刷新资产。") : null
      );
      return [wrap];
    }
    const activeTab = ["characters", "props", "scenes"].includes(node.activeTab) ? node.activeTab : "characters";

    // Live Generation Progress Banner on the Canvas Node (#314)
    const allEntries = collectAllBibleEntries(node);
    const activeNodeJobs = allEntries
      .map(({ kind, item }) => ({ kind, item, job: assetJobs.get(assetJobKey(node.id, kind, item.id)) }))
      .filter((x) => x.job && isJobActiveStatus(x.job.status));
    const isBatchForNode = batchSession.active && batchSession.nodeId === node.id;

    let liveProgressBox = null;
    if (activeNodeJobs.length > 0 || isBatchForNode) {
      const inFlightList = activeNodeJobs.filter((x) => isJobInFlightStatus(x.job.status));
      const waitingCnt = activeNodeJobs.filter((x) => x.job.status === "batch_waiting").length;
      const total = isBatchForNode ? batchSession.total : activeNodeJobs.length;
      const done = isBatchForNode ? batchSession.completed : 0;
      const pct = total > 0 ? Math.min(100, Math.max(8, Math.round(((done + inFlightList.length * 0.35) / total) * 100))) : 25;
      const namesStr = inFlightList.map((x) => x.item.name || KIND_META[x.kind]?.label).filter(Boolean).slice(0, 2).join("、");

      liveProgressBox = el("div", { class: "pc-novel-live-box col", style: { gap: "5px" } },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px", fontSize: "11.5px" } },
          el("strong", { style: { color: "var(--accent)" } },
            namesStr ? `⚡ 正在绘制：${namesStr}` : "⚡ 正在调度定妆生图…"
          ),
          el("span", { class: "mono muted" },
            isBatchForNode ? `${done}/${total} 完成${waitingCnt ? ` · 待出 ${waitingCnt}` : ""}` : "实时生成中"
          )
        ),
        el("div", { class: "pc-xhs-progress-track" },
          el("div", { class: "pc-xhs-progress-fill", style: { width: `${pct}%` } })
        ),
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px" } },
          el("button", {
            type: "button",
            class: "pc-link-btn",
            onClick: () => openBibleReviewStudio(node),
          }, "⛶ 全屏查看绘制过程与提示词"),
          (isBatchForNode && batchSession.pending.length > 0) ? el("button", {
            type: "button",
            class: "pc-link-btn",
            onClick: () => stopBatchPendingQueue(),
          }, "⏸ 停止排队") : null
        )
      );
    }

    const tabBar = el("div", { class: "pc-novel-tabs", role: "tablist" },
      ...[
        ["characters", `👤 人物 (${chars.length})`],
        ["props", `🗡️ 道具 (${props.length})`],
        ["scenes", `🏯 场景 (${scenes.length})`],
      ].map(([id, label]) => el("button", {
        type: "button",
        class: "pc-novel-tab" + (activeTab === id ? " is-active" : ""),
        onClick: () => {
          node.activeTab = id;
          renderWorkspace();
        },
      }, label))
    );

    const kindMap = { characters: "character", props: "prop", scenes: "scene" };
    const curKind = kindMap[activeTab];
    const curList = activeTab === "characters" ? chars : (activeTab === "props" ? props : scenes);

    const cardsBox = el("div", { class: "col pc-novel-asset-list", style: { gap: "6px" } });
    curList.forEach((item, idx) => {
      const refPath = item.refSpecs?.[0]?.path || item.refSpecs?.[0]?.localPath || "";
      const key = assetJobKey(node.id, curKind, item.id);
      const job = assetJobs.get(key);
      const isGen = Boolean(job && isJobActiveStatus(job.status));
      const desc = curKind === "character" ? item.appearance : item.description;

      let thumbNode;
      if (isGen) {
        thumbNode = el("span", { class: "pc-novel-asset-thumb is-spinning", title: "正在生成定妆基准图…" }, "⚡");
      } else if (refPath) {
        thumbNode = el("img", {
          class: "pc-novel-asset-thumb",
          src: localImg(refPath, 160),
          alt: item.name || "",
          title: "点击放大查看定妆基准图",
          onClick: (ev) => {
            ev.stopPropagation();
            openBibleAssetLightbox(node, curKind, item.id);
          },
        });
      } else {
        thumbNode = el("span", { class: "pc-novel-asset-thumb is-empty" }, curKind === "character" ? "👤" : (curKind === "prop" ? "🗡️" : "🏯"));
      }

      let statusPill = null;
      if (isGen) {
        statusPill = job.status === "batch_waiting"
          ? el("span", { class: "badge", style: { fontSize: "10px", padding: "1px 5px" } }, "排队")
          : el("span", {
              class: "badge badge-accent mono",
              style: { fontSize: "10px", padding: "1px 5px" },
              "data-bible-elapsed-key": key,
            }, formatElapsedSec(job.startedAt));
      } else if (job?.status === "failed") {
        statusPill = el("span", { class: "badge badge-err", style: { fontSize: "10px", padding: "1px 5px" }, title: job.error || "" }, "失败");
      } else if (refPath) {
        statusPill = el("span", { class: "pc-novel-ref-dot", title: "已锁定视觉参考图" }, "● 锁图");
      }

      if (curKind === "character") syncCharacterActiveLookFields(item);
      const compactLookBar = (curKind === "character" && (item.looks?.length > 1 || item.name))
        ? renderCharacterLookBar(node, item, { compact: true, onChanged: () => renderWorkspace() })
        : null;

      const effCharVoice = curKind === "character" ? getEffectiveCharacterVoice(item) : null;

      const statusBadges = [
        item.scope === "ephemeral" ? el("span", { class: "pc-novel-scope-pill is-ephemeral" }, "过场") : null,
        statusPill,
        curKind === "character"
          ? dialogue.badge(item, item.looks?.find(l => l.id === item.activeLookId), editVoice && (() => editVoice(item)))
          : null,
        (curKind === "character" && node.narratorMode === "character" && (node.narratorCharacterId === item.id || (item.name && node.narratorCharacterId === item.name)))
          ? el("span", { class: "badge badge-accent pc-novel-mini-badge", title: "本书第一人称旁白已绑定使用该角色声线" }, "📢 兼任旁白")
          : null,
      ].filter(Boolean);

      const actionButtons = [
        curKind === "character" ? (() => {
          const quickAudBtn = el("button", {
            type: "button",
            class: "pc-novel-asset-act",
            title: effCharVoice?.voicePrompt ? `试听「${item.name}」声线：${effCharVoice.voicePrompt}` : `试听「${item.name}」声线`,
            onClick: (ev) => {
              ev.stopPropagation();
              const curEff = getEffectiveCharacterVoice(item);
              const targetVoice = curEff.voiceId || (String(item.roleTag || "").includes("女") ? "zh_female_wanwanxiaohe_moon_bigtts" : "zh_male_m191_uranus_bigtts");
              const line = curEff.auditionLine
                || (item.name ? `我是${item.name}，这件事既然交给我，就绝不会半途而废。` : "这一局，才刚刚开始。");
              void playVoiceAudition(targetVoice, line, quickAudBtn, {
                voicePrompt: curEff.voicePrompt || "",
                role: "character",
                characterName: item.name || "角色",
              });
            },
          }, "🔊");
          return quickAudBtn;
        })() : null,
        el("button", {
          type: "button",
          class: "pc-novel-asset-act" + (!isGen && !refPath ? " is-label" : ""),
          disabled: isGen,
          title: refPath ? "重新生成此项定妆基准图" : "用选定生图模型与统一画风单张生成定妆基准图",
          onClick: (ev) => {
            ev.stopPropagation();
            void triggerSingleAssetSheet(node, curKind, item);
          },
        }, isGen ? "⚡" : (refPath ? "↻" : "🎨定妆")),
        getActiveProjectId() ? el("button", {
          type: "button",
          class: "pc-novel-asset-act",
          title: "归档至全书总库（移出本章登场，定妆图不丢失）",
          onClick: (ev) => {
            ev.stopPropagation();
            void archiveAssetOutOfChapter(node, curKind, item.id);
          },
        }, "📥") : null,
        el("button", {
          type: "button",
          class: "pc-novel-asset-act is-danger",
          title: "彻底删除此项（同步从本书设定库移除，不会再次出现）",
          onClick: (ev) => {
            ev.stopPropagation();
            void deleteBibleAsset(node, curKind, item, { removeFromProject: true });
          },
        }, "×"),
      ].filter(Boolean);

      cardsBox.appendChild(el("div", {
        class: "pc-novel-asset-card" + (refPath ? " has-ref" : "") + (isGen ? " is-generating" : ""),
        title: "点击进入全屏定妆审校台编辑或单张生图",
        onClick: () => openBibleReviewStudio(node, { focusKind: curKind, focusId: item.id }),
      },
        el("div", { class: "pc-novel-asset-head" },
          thumbNode,
          el("div", { class: "pc-novel-asset-head-main" },
            el("div", { class: "pc-novel-asset-title-row" },
              el("div", { class: "pc-novel-asset-name-group" },
                el("strong", { class: "pc-novel-asset-name", title: item.name || "未命名" }, item.name || "未命名"),
                item.roleTag ? el("span", { class: "badge pc-novel-asset-role", title: item.roleTag }, item.roleTag) : null
              ),
              el("div", { class: "pc-novel-asset-actions" }, ...actionButtons)
            ),
            statusBadges.length ? el("div", { class: "pc-novel-asset-badges" }, ...statusBadges) : null
          )
        ),
        el("div", { class: "pc-novel-asset-body" },
          compactLookBar,
          el("span", { class: "pc-novel-asset-desc muted" }, desc || "点击在全屏定妆台补充静态外观锚点词…"),
          (curKind === "character" && effCharVoice?.voicePrompt)
            ? el("span", { class: "pc-novel-asset-voice", title: effCharVoice.voicePrompt }, `🎙️ ${effCharVoice.voicePrompt}`)
            : null
        )
      ));
    });

    const missingAssets = allEntries.filter(
      ({ kind, item }) => !(item.refSpecs?.length) && (item.name || getAssetDescText(kind, item))
    );

    const addLabel = activeTab === "characters" ? "＋ 人物" : (activeTab === "props" ? "＋ 道具" : "＋ 场景");
    const footRow = el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "5px", flexWrap: "wrap" } },
      el("div", { class: "row", style: { gap: "5px", alignItems: "center" } },
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => {
            node.userClearedBible = false;
            let newItem;
            if (activeTab === "characters") {
              newItem = { id: `char_${node.characters.length + 1}_${Math.random().toString(36).slice(2, 5)}`, name: "", roleTag: "配角", appearance: "", wardrobe: "", refSpecs: [] };
              node.characters.push(newItem);
              recordEdit(true);
              openBibleReviewStudio(node, { focusKind: "character", focusId: newItem.id });
            } else if (activeTab === "props") {
              newItem = { id: `prop_${node.props.length + 1}_${Math.random().toString(36).slice(2, 5)}`, name: "", description: "", refSpecs: [] };
              node.props.push(newItem);
              recordEdit(true);
              openBibleReviewStudio(node, { focusKind: "prop", focusId: newItem.id });
            } else {
              newItem = { id: `scene_${node.scenes.length + 1}_${Math.random().toString(36).slice(2, 5)}`, name: "", description: "", refSpecs: [] };
              node.scenes.push(newItem);
              recordEdit(true);
              openBibleReviewStudio(node, { focusKind: "scene", focusId: newItem.id });
            }
          },
        }, addLabel),
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          title: "打开三合一「角色与定妆工作台」：按章节或全部卡片查看设定、默认 AI 规划 3 章（仅出本章定妆图）、右侧常驻 AI 服化造型顾问 (#386)",
          onClick: () => {
            const { bkNode: bkForStudio, sNode: sForStudio } = getGraphNovelNodes();
            const bid = String(bkForStudio?.bookId || sForStudio?.bookId || "").trim();
            openBibleReviewStudio(node, {
              bookNode: bkForStudio,
              bookId: bid,
              segmentIndices: bkForStudio?.runMode === "multi" && Array.isArray(bkForStudio?.selectedSegments) ? bkForStudio.selectedSegments : [],
            });
          },
        }, "🎭 打开角色与定妆工作台"),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          title: "直接从上游「本章原文与分集」节点拆解本章登场角色、道具与场景 (#650)",
          onClick: async () => {
            const sNode = findConnectedNode(node.id, "novel_source")
              || (state.graph?.nodes || []).find((n) => n.type === "novel_source");
            if (!sNode || (!String(sNode.novelText || "").trim() && !sNode.bookId)) {
              toast("请先在上游「本章原文与分集」节点粘贴原文或导入小说");
              if (sNode && typeof focusNodeInViewport === "function") focusNodeInViewport(sNode.id);
              return;
            }
            await runNovelAnalyze(sNode);
          },
        }, "✨ 从上游拆解角色"),
        (activeTab === "characters" && chars.length > 0) ? (() => {
          const unvoicedChars = chars.filter((c) => !isCharacterVoiceConfigured(c));
          const aiVoiceNodeBtn = el("button", {
            type: "button",
            class: "btn btn-sm",
            style: { color: "var(--accent)" },
            title: unvoicedChars.length > 0
              ? `仅为未配声线的 ${unvoicedChars.length} 名角色自动设计声线，绝不覆盖已设定的角色与旁白`
              : "全部角色均已设定声线；点击可选择是否全部重设",
            onClick: async () => {
              const forceOverwrite = unvoicedChars.length === 0;
              if (forceOverwrite) {
                const okVoiceAll = await confirmModal({
                  title: "重新设计全部声线",
                  message: "当前全部角色均已设定声线，确定要让 AI 重新覆盖设计吗？",
                  detail: "若只想改单个角色，请进「全屏定妆台」点该角色的「↻ AI 重设」。",
                  tone: "warn",
                  confirmText: "确认覆盖设计",
                });
                if (!okVoiceAll) return;
              }
              const orig = aiVoiceNodeBtn.textContent;
              aiVoiceNodeBtn.disabled = true;
              aiVoiceNodeBtn.textContent = "⏳ 设计中…";
              try {
                const sNode = (state.graph?.nodes || []).find((n) => n.type === "novel_source");
                const vNode = (state.graph?.nodes || []).find((n) => n.type === "novel_video");
                const res = await aiDesignNovelVoices({
                  target: "all",
                  bible: buildNovelBibleFromNode(node, sNode, null),
                  sampleText: sNode?.novelText || "",
                  currentNarratorVoiceId: node.narratorVoiceId || vNode?.narratorVoiceId || "",
                  currentNarratorVoicePrompt: node.narratorVoicePrompt || vNode?.narratorVoicePrompt || "",
                });
                let cnt = 0;
                let skipped = 0;
                (res?.characters || []).forEach((dc) => {
                  const ch = (node.characters || []).find((c) => c.id === dc.id || c.name === dc.name);
                  if (!ch) return;
                  if (!forceOverwrite && isCharacterVoiceConfigured(ch)) {
                    skipped++;
                    return;
                  }
                  if (dc.voiceId) ch.voiceId = dc.voiceId;
                  if (dc.voicePrompt) ch.voicePrompt = dc.voicePrompt;
                  if (dc.auditionLine) ch.auditionLine = dc.auditionLine;
                  cnt++;
                });
                const narrAlreadySet = node.narratorMode === "character"
                  || Boolean(String(node.narratorVoicePrompt || "").trim() || String(node.narratorVoiceId || "").trim());
                if (res?.narrator && !narrAlreadySet) {
                  if (res.narrator.voiceId) node.narratorVoiceId = res.narrator.voiceId;
                  if (res.narrator.voicePrompt) node.narratorVoicePrompt = res.narrator.voicePrompt;
                  if (res.narrator.auditionLine) node.narratorAuditionLine = res.narrator.auditionLine;
                  if (vNode) {
                    vNode.narratorVoiceId = node.narratorVoiceId;
                    vNode.narratorVoicePrompt = node.narratorVoicePrompt;
                    vNode.narratorAuditionLine = node.narratorAuditionLine;
                  }
                }
                recordEdit(true);
                toast(skipped > 0
                  ? `✨ 已为 ${cnt} 名未配声角色设计声线（已保护跳过 ${skipped} 名已设角色）`
                  : `✨ 已由 AI 设计 ${cnt} 名角色声线！点角色旁「🔊」即可试听`);
              } catch (e) {
                toast(e?.message || "AI 设计角色声线失败");
              } finally {
                aiVoiceNodeBtn.disabled = false;
                aiVoiceNodeBtn.textContent = orig;
              }
            },
          }, unvoicedChars.length > 0 ? `🎙️ AI补配声线(${unvoicedChars.length})` : "✓ 已全配声(↻重设)");
          return aiVoiceNodeBtn;
        })() : null
      ),
      missingAssets.length ? el("button", {
        type: "button",
        class: "btn btn-sm",
        disabled: isBatchForNode,
        title: `一键批量为全部 ${missingAssets.length} 个未锁图的人物/道具/场景生成定妆基准图（场景图可选，未生成也会自动拼接文字提示词）`,
        onClick: () => { void triggerBatchAssetSheets(node, missingAssets); },
      }, isBatchForNode ? "⚡ 批量生图中…" : `⚡ 批量出图 (${missingAssets.length})`) : (allEntries.length ? el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
        el("span", { class: "muted", style: { fontSize: "11px" } }, "✓ 全部已锁图"),
        !isBatchForNode ? el("button", {
          type: "button",
          class: "btn btn-sm",
          title: "清空现有定妆图并按当前统一画风重新批量绘制全部定妆基准图 (#402)",
          onClick: () => { void redrawAllCurrentChapterAssets(node); },
        }, "↻ 重绘定妆") : null
      ) : null)
    );

    const nodePid = getActiveProjectId();
    const cachedNodeProj = nodePid ? projectsById.get(nodePid) : null;
    const nodeVaultTotal = cachedNodeProj
      ? ((cachedNodeProj.vault?.characters?.length || 0) + (cachedNodeProj.vault?.props?.length || 0) + (cachedNodeProj.vault?.scenes?.length || 0))
      : 0;
    const deletedBlockedCnt = cachedNodeProj
      ? ((cachedNodeProj.deletedCharacters?.length || 0) + (cachedNodeProj.deletedProps?.length || 0) + (cachedNodeProj.deletedScenes?.length || 0))
      : 0;
    const lookDirCount = Array.isArray(node.lookDirectives) ? node.lookDirectives.length : 0;
    const vaultHintRow = el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px", flexWrap: "wrap", padding: "4px 7px", borderRadius: "7px", background: "var(--paper)", border: "1px dashed var(--line)", fontSize: "11px" } },
      el("span", { class: "muted" }, nodePid
        ? `🎬 本章登场 ${chars.length + props.length + scenes.length} 项 · 🌐 全书共 ${nodeVaultTotal} 项${lookDirCount ? ` · 👗 造型调度 ${lookDirCount} 条` : ""}`
        : "🎬 当前展示本章登场设定"),
      el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
        el("label", {
          class: "row muted",
          style: { gap: "4px", alignItems: "center", fontSize: "11px", cursor: "pointer" },
          title: "勾选后，启动导演台时仅强制等待角色与核心道具/场景锁图，跳过非核心道具与场景",
        },
          (() => {
            const cb = el("input", { type: "checkbox" });
            cb.checked = Boolean(node.skipNonCorePropsScenes);
            cb.addEventListener("change", () => {
              node.skipNonCorePropsScenes = cb.checked;
              recordEdit(true);
            });
            return cb;
          })(),
          "跳过非核心道具/场景"
        ),
        (chars.length + props.length + scenes.length > 0) ? el("button", {
          type: "button",
          class: "pc-link-btn",
          style: { color: "var(--muted)" },
          title: "一键清空当前章节全部角色、道具与场景设定，清空后打开工作台可直接重新规划 (#412)",
          onClick: () => { void clearChapterBibleAssets(node, { confirmUser: true }); },
        }, "🗑 清空本章") : null,
        deletedBlockedCnt > 0 ? el("button", {
          type: "button",
          class: "pc-link-btn",
          title: "已屏蔽您删除过的角色/道具/场景，防止重新拆解时复活；点击可清空屏蔽并允许 AI 重新提取 (#403)",
          onClick: async () => {
            if (!nodePid) return;
            try {
              const res = await api("POST", `/api/canvas/novel/projects/${encodeURIComponent(nodePid)}/delete-asset`, { clearDeleted: true });
              if (res?.project?.id) {
                projectsById.set(res.project.id, res.project);
                activeBibleStudio?.syncProject?.(res.project);
              }
              renderWorkspace();
              inkFeedback("已清空屏蔽列表");
            } catch (e) {
              toast(e?.message || "清空删除屏蔽失败");
            }
          },
        }, `♻️ 已屏蔽(${deletedBlockedCnt})`) : null,
        el("button", {
          type: "button",
          class: "pc-link-btn",
          onClick: async () => {
            if (getActiveProjectId()) {
              await syncCurrentChapterToProject({ silent: true });
            }
            const refreshed = getActiveProjectId() ? projectsById.get(getActiveProjectId()) : cachedNodeProj;
            if (refreshed?.assetKitId && typeof ctx?.go === "function") {
              ctx.go("asset-kits", { kitId: refreshed.assetKitId });
              return;
            }
            openBibleReviewStudio(node, { initialScope: "all" });
          },
        }, cachedNodeProj?.assetKitId ? "📦 打开资产库" : "🌐 查看全书卡片")
      )
    );

    const cardNarratorBox = buildBibleNarratorVoiceBox(node, (rerender) => {
      const vNode = (state.graph?.nodes || []).find((n) => n.type === "novel_video");
      if (vNode && node.narratorMode !== "character") {
        if (node.narratorVoiceId) vNode.narratorVoiceId = node.narratorVoiceId;
        if (node.narratorVoicePrompt) vNode.narratorVoicePrompt = node.narratorVoicePrompt;
        if (node.narratorAuditionLine) vNode.narratorAuditionLine = node.narratorAuditionLine;
      }
      recordEdit(Boolean(rerender));
      if (typeof autoSaveExecutedCanvas === "function") {
        void autoSaveExecutedCanvas({ reason: "voice_cast", triggerAIName: false });
      }
      scheduleVoiceVaultSync(node);
    }, {
      compact: true,
      getSampleText: () => {
        const sNode = (state.graph?.nodes || []).find((n) => n.type === "novel_source");
        return sNode?.novelText || "";
      },
    });

    const bibleAdvSummary = [
      nodePid ? `全书 ${nodeVaultTotal} 项` : "本章设定",
      node.eraSpec ? "已设年代" : "",
    ].filter(Boolean).join(" · ");
    const bibleAdvDrawer = buildNodeAdvancedDrawer(
      node.id,
      "⚙️ 设定集与世界观",
      bibleAdvSummary,
      () => { if (typeof drawEdges === "function") drawEdges(); },
      el("div", { class: "row", style: { gap: "6px", alignItems: "center" } }, presetSel, saveBibleBtn, delBibleBtn),
      vaultHintRow,
      eraNodeIn,
      worldIn
    );

    const isApCasting = Boolean(
      activeAutopilotSession?.running
      && activeAutopilotSession?.phase === "casting"
    );
    const apCastingBanner = isApCasting
      ? el("div", { class: "pc-node-live-stage-banner" },
          el("span", null, activeAutopilotSession.stage || "🎨 正在为新登场角色生成三视图定妆与声线配置…")
        )
      : null;

    appendNodes(wrap,
      el("div", { class: "pc-xhs-field" },
        el("span", null, "🖌️ 统一画风（定妆基准图与正片分镜共用）"),
        bibleStyleChip
      ),
      cardNarratorBox,
      apCastingBanner,
      liveProgressBox,
      tabBar,
      curList.length ? cardsBox : el("div", { class: "muted", style: { fontSize: "11.5px", padding: "8px 2px" } }, "暂无条目，可点下方「🎭 打开角色与定妆工作台」让 AI 自动规划，或由左侧小说一键拆解"),
      footRow,
      bibleAdvDrawer
    );
    return [wrap];
  }

  function handleJobSSE(msg) {
    const rid = msg?.data?.runId || msg?.data?.id || "";
    if (!rid) return false;
    for (const job of assetJobs.values()) {
      if (job.runId === rid && isJobInFlightStatus(job.status)) {
        void syncActiveAssetRuns();
        return true;
      }
    }
    return false;
  }

  // ==================== Node 3: Novel Promo Director (Hybrid Layouts + Consistency Execution) ====================
  function renderNovelDirectorNodeBody(node) {
    const wrap = el("div", { class: "col pc-xhs-node-body pc-novel-node-body", style: { gap: "9px" } });

    const live = node.batchId ? xhsBatch.getBatchDetail(node.batchId) : null;
    if (node.batchId && !live) {
      xhsBatch.refreshBatchDetail(node.batchId, true).then((d) => { if (d) renderWorkspace(); });
    }
    const batch = live?.batch || null;
    const stats = live?.stats || null;
    const isRunning = batch?.status === "running";
    const isPaused = batch && ["paused", "paused_canary", "paused_plan_review", "paused_error", "paused_recovered"].includes(batch.status);

    const curStrategy = NOVEL_FORMAT_STRATEGIES.find((s) => s.id === node.formatStrategy) || NOVEL_FORMAT_STRATEGIES[0];
    const openStrategyBuilder = (seedPreset = curStrategy.id) => {
      openCustomLayoutStrategyModal({
        value: node.formatStrategy === "custom" ? node.customLayoutStrategy : null,
        basePreset: seedPreset === "custom" ? "hybrid_promo" : seedPreset,
        lockedLayout: node.layout || "SB-002",
        catalog,
        onApply: (cs) => {
          node.formatStrategy = "custom";
          node.customLayoutStrategy = cs;
          recordEdit(true);
          pulseAnchor();
        },
        onResetPreset: node.formatStrategy === "custom" ? () => {
          node.formatStrategy = "hybrid_promo";
          recordEdit(true);
          pulseAnchor();
        } : null,
      });
    };
    const fmtSel = el("select", { class: "select select-sm", disabled: isRunning },
      ...NOVEL_FORMAT_STRATEGIES.map((s) => el("option", { value: s.id, selected: curStrategy.id === s.id }, s.label))
    );
    fmtSel.addEventListener("change", () => {
      const next = fmtSel.value;
      const prev = node.formatStrategy || "hybrid_promo";
      if (next === "custom") {
        if (!node.customLayoutStrategy) {
          node.customLayoutStrategy = presetToCustomLayoutStrategy(prev === "custom" ? "hybrid_promo" : prev, node.layout || "SB-002");
        }
        node.formatStrategy = "custom";
        recordEdit(true);
        openStrategyBuilder(prev);
        return;
      }
      node.formatStrategy = next;
      recordEdit(true);
    });

    const customStrategyBar = el("div", { class: "row cls-node-bar" },
      curStrategy.id === "custom"
        ? el("span", { class: "cls-node-summary", title: summarizeCustomLayoutStrategy(node.customLayoutStrategy) }, summarizeCustomLayoutStrategy(node.customLayoutStrategy))
        : el("span", { class: "muted", style: { fontSize: "11px", flex: "1" } }, "想只用特定图型或自排节奏？"),
      el("button", {
        type: "button",
        class: "btn btn-sm" + (curStrategy.id === "custom" ? " btn-primary" : ""),
        disabled: isRunning,
        onClick: () => openStrategyBuilder(curStrategy.id),
      }, curStrategy.id === "custom" ? "🎛️ 配置编排" : "基于此自定义")
    );

    let lockedLayoutRow = null;
    if (curStrategy.id === "single_layout") {
      const layObj = (catalog?.layouts || []).find((l) => String(l.id || l.number || "").toUpperCase() === String(node.layout || "").toUpperCase());
      lockedLayoutRow = el("button", {
        type: "button",
        class: "btn btn-sm",
        disabled: isRunning,
        onClick: () => {
          openResourceDialog({
            title: "选择整篇固定的推文图型（漫画分镜 / 社媒卡 / 信息图）",
            items: catalog?.layouts || [],
            selected: node.layout || "SB-002",
            onPick: (picked) => {
              if (picked) {
                node.layout = picked;
                recordEdit(true);
              }
            },
          });
        },
      }, `📐 固定版式：${node.layout || "SB-002"}${layObj ? " · " + resourceName(layObj) : ""}（点击更换）`);
    }

    const bNodeForDir = findConnectedNode(node.id, "novel_bible");
    const scriptBoard = bNodeForDir?.assetMode === "snapshot" || findConnectedNode(node.id, "novel_source")?.sourceMode === "script";
    // Keep legacy canvases in sync without a second style control.
    resolveCanonicalNovelStyle(bNodeForDir, node);

    const ratioSel = el("select", { class: "select select-sm", style: { flex: "1" }, disabled: isRunning },
      ...[
        ["3:4", "3:4 小红书推文"],
        ["9:16", "9:16 竖屏漫剧"],
        ["1:1", "1:1 方图推文"],
        ["4:3", "4:3 横版连环画"],
      ].map(([v, l]) => el("option", { value: v, selected: (node.ratio || "3:4") === v }, l))
    );
    ratioSel.addEventListener("change", () => {
      node.ratio = ratioSel.value;
      recordEdit(false);
    });

    const resSel = el("select", { class: "select select-sm", style: { width: "76px" }, disabled: isRunning },
      ...["1k", "2k", "4k"].map((r) => el("option", { value: r, selected: (node.resolution || "1k") === r }, r.toUpperCase()))
    );
    resSel.addEventListener("change", () => {
      node.resolution = resSel.value;
      recordEdit(false);
    });

    const gateSel = el("select", { class: "select select-sm", disabled: isRunning },
      ...NOVEL_GATE_OPTIONS.map(([v, l]) => el("option", { value: v, selected: (node.gateMode || "plan_first") === v }, l))
    );
    gateSel.addEventListener("change", () => {
      node.gateMode = gateSel.value;
      recordEdit(false);
    });

    let progressBox = null;
    if (batch && stats) {
      const pct = stats.totalImages > 0
        ? Math.round(((stats.doneImages || 0) / stats.totalImages) * 100)
        : (stats.enabled > 0 ? Math.round((((stats.done || 0) + (stats.partial || 0)) / stats.enabled) * 100) : 0);
      const quotaActive = Number(batch.runQuotaRemaining || 0) > 0;
      const quotaTotal = Number(batch.runQuotaTarget || 0) || (Number(batch.runQuotaCompleted || 0) + Number(batch.runQuotaRemaining || 0));
      progressBox = el("div", { class: "col", style: { gap: "4px", padding: "8px 10px", borderRadius: "8px", background: "var(--paper)", border: "1px solid var(--line)" } },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", fontSize: "12px", gap: "6px", flexWrap: "wrap" } },
          el("strong", null, quotaActive
            ? `🚀 定额连跑中 (${batch.runQuotaCompleted || 0}/${quotaTotal} 篇)`
            : (batch.status === "paused_plan_review" ? "📋 分镜已就绪，待审阅出图" : (isRunning ? "⚡ 正在生成推文…" : `状态：${batch.status}`))),
          el("span", { class: "mono muted" }, `${stats.done || 0}/${stats.enabled || 0} 集 · ${stats.doneImages || 0}/${stats.totalImages || 0} 图`)
        ),
        el("div", { class: "pc-xhs-progress-track" },
          el("div", { class: "pc-xhs-progress-fill", style: { width: `${Math.min(100, Math.max(4, pct))}%` } })
        ),
        batch.autopilotStage ? el("div", { class: "muted", style: { fontSize: "11px", color: "var(--accent)" } }, batch.autopilotStage) : null,
        (!isRunning && batch.pauseReason) ? el("div", { class: "muted", style: { fontSize: "11px", lineHeight: "1.4" } }, batch.pauseReason) : null
      );
    }

    const apCountLabel = clampInt(node.autopilotCount || batch?.runQuotaTarget || 10, 1, 50, 10);
    const autopilotBtn = !isRunning ? el("button", {
      type: "button",
      class: "btn btn-sm",
      title: "前两篇参数调优满意后，按当前锁定参数定量连续制作 N 篇（支持全本书源自动顺延切段），跑满自动暂停验收",
      onClick: () => xhsBatch.openAutopilotModal(node),
    }, `🚀 定量连做 ${apCountLabel} 篇`) : null;

    const actions = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } });
    if (isRunning) {
      actions.appendChild(el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => xhsBatch.pauseBatch(node.batchId),
      }, "⏸ 暂停"));
    } else if (isPaused && node.batchId) {
      actions.appendChild(el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        style: { flex: "1" },
        onClick: () => xhsBatch.resumeBatch(node.batchId, node),
      }, batch?.status === "paused_plan_review" ? "▶ 确认分镜并出图" : "▶ 继续生成"));
    } else if ((node.gateMode || "plan_first") !== "plan_first") {
      actions.appendChild(el("button", {
        type: "button", class: "btn btn-sm btn-primary",
        onClick: () => xhsBatch.startOrSyncBatch(node),
      }, "▶ 启动推文生成"));
    }

    if (!isRunning) {
      actions.appendChild(el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        title: "规划或重新规划分镜脚本，完成后可进入审片台出图",
        onClick: () => xhsBatch.planDirectorScripts(node),
      }, "🎬 规划分镜"));
    }
    if (node.batchId) {
      actions.appendChild(el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => xhsBatch.openReviewStudio(node.batchId, "", node),
      }, "🎞️ 分镜审片台"));
    }

    if (node.batchId && stats && ((stats.done || 0) + (stats.partial || 0) > 0 || (stats.doneImages || 0) > 0)) {
      appendNodes(actions,
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => xhsBatch.exportAllBatchPosts(node.batchId),
        }, "📦 导出套图"),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          title: "按分镜顺序无损拼接竖版高清条漫长图（适配公众号/微博长图/社群分享）",
          onClick: () => xhsBatch.exportLongstripBatch(node.batchId),
        }, "📜 条漫长图"),
        bNodeForDir?.assetMode === "snapshot" ? null : el("button", {
          type: "button",
          class: "btn btn-sm",
          title: "封存本章分段与成片，自动复用角色与场景设定（含全部定妆图与统一画风）继续制作下一章",
          onClick: () => openContinueNextChapterModal(node),
        }, "📖 续下一章")
      );
    }

    const fmtShort = curStrategy.id === "comic_storyboard"
      ? "纯分镜"
      : (curStrategy.id === "single_layout" ? "固定版式" : (curStrategy.id === "custom" ? "自定义编排" : "漫剧混排"));
    const gateShort = (node.gateMode || "plan_first") === "plan_first" ? "先审分镜" : "直出";
    const dirAdvDrawer = buildNodeAdvancedDrawer(
      node.id,
      scriptBoard ? "更多出图设置" : "⚙️ 导演参数与批量连跑",
      `${fmtShort} · ${(node.resolution || "1k").toUpperCase()} · ${gateShort}`,
      () => { if (typeof drawEdges === "function") drawEdges(); },
      el("label", { class: "pc-xhs-field" },
        el("span", null, "图型编排策略（支持漫画 / 社媒卡 / 信息图 / 自定义）"),
        fmtSel,
        el("span", { class: "muted", style: { fontSize: "11px", lineHeight: "1.4" } }, curStrategy.desc)
      ),
      customStrategyBar,
      lockedLayoutRow,
      el("div", { class: "row", style: { gap: "6px", alignItems: "center", justifyContent: "space-between" } },
        el("span", { class: "muted", style: { fontSize: "11.5px" } }, "生图清晰度："),
        resSel
      ),
      el("label", { class: "pc-xhs-field" }, el("span", null, "导演审核节奏"), gateSel),
      el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
        autopilotBtn,
        node.batchId ? el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => {
            state.activeBatchId = node.batchId;
            state.activePanel = "batch";
            renderDrawer();
          },
        }, "📊 进度抽屉") : null
      )
    );

    // Inline Live Episode & Comic Slide Strip inside Node 4 (#365)
    let liveEpisodeStripBox = null;
    const enabledItems = (batch?.items || []).filter((it) => it.enabled !== false);
    if (enabledItems.length > 0) {
      const epCards = enabledItems.map((it, epIdx) => {
        const epImgs = xhsBatch.resolveTopicImages ? xhsBatch.resolveTopicImages(node.batchId, it) : [];
        const slideCnt = Math.max(
          Array.isArray(it.planSlides) && it.planSlides.length ? it.planSlides.length : 0,
          epImgs.length,
          clampInt(it.imageCount, 1, 20, 8)
        );
        const doneCnt = epImgs.filter((im) => im && (im.path || im.thumb || im.remoteUrl)).length;
        const epActive = isRunning && (it.status === "planning" || it.status === "generating" || it.status === "copywriting" || it.status === "assembling");
        let stLabel = "排队中";
        let stCls = "";
        if (it.videoPath) {
          stLabel = `🎞️ 已出成片`;
          stCls = "badge-ok";
        } else if (["planning", "tts", "rendering"].includes(it.videoStatus)) {
          stLabel = "⏳ 合成 MP4 中";
          stCls = "badge-accent";
        } else if (it.status === "done" || (doneCnt > 0 && doneCnt >= slideCnt)) {
          stLabel = `✓ ${doneCnt} 图就绪`;
          stCls = "badge-ok";
        } else if (it.status === "planning") {
          stLabel = "⚡ 排分镜中…";
          stCls = "badge-accent";
        } else if (it.status === "generating" || (epActive && doneCnt < slideCnt)) {
          stLabel = `🎨 出图 ${doneCnt}/${slideCnt}`;
          stCls = "badge-accent";
        } else if (it.status === "plan_ready") {
          stLabel = `📋 ${slideCnt} 镜待出图`;
          stCls = "badge-warn";
        } else if (doneCnt > 0) {
          stLabel = `🎨 ${doneCnt}/${slideCnt} 图`;
          stCls = "badge-warn";
        }

        const strip = el("div", { class: "pc-director-slide-strip" });
        const maxSlots = Math.min(12, slideCnt);
        let markedGeneratingSlot = false;
        for (let sIdx = 0; sIdx < maxSlots; sIdx++) {
          const im = epImgs[sIdx] || null;
          const imgPath = im?.thumb || im?.path || "";
          const remoteSrc = !imgPath && im?.remoteUrl ? im.remoteUrl : "";
          const isSlotGen = !imgPath && !remoteSrc && (
            im?.status === "running"
            || im?.status === "queued"
            || (!markedGeneratingSlot && (it.status === "planning" || it.status === "generating"))
          );
          if (isSlotGen) markedGeneratingSlot = true;

          const slPlan = it.planSlides?.[sIdx];
          const tip = slPlan?.headline || slPlan?.visual || `第 ${sIdx + 1} 镜（点击打开分镜审片台）`;
          strip.appendChild(el("button", {
            type: "button",
            class: "pc-director-slide-thumb" + (isSlotGen ? " is-generating" : ""),
            title: tip,
            onClick: () => xhsBatch.openReviewStudio(node.batchId, it.id, node),
          },
            (imgPath || remoteSrc)
              ? el("img", {
                  src: imgPath ? localImg(imgPath, 160) : remoteSrc, alt: `P${sIdx + 1}`,
                  onError: ({ currentTarget: img }) => {
                    if (!img.parentElement) return;
                    if (im?.thumb && im.path && im.path !== im.thumb && !img.dataset.triedOriginal) {
                      img.dataset.triedOriginal = "1";
                      img.src = localImg(im.path, 160);
                      return;
                    }
                    img.parentElement.title = "无法读取本地图片，请检查作品目录";
                    img.replaceWith(el("span", { class: "muted" }, "图片不可用"));
                  },
                })
              : el("span", { class: "mono" }, isSlotGen ? "⚡绘" : `P${sIdx + 1}`),
            el("span", { class: "pc-director-slide-tag mono" }, `P${sIdx + 1}`)
          ));
        }

        return el("div", { class: "pc-director-ep-card" + (epActive ? " is-running" : "") },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px" } },
            el("button", {
              type: "button",
              class: "pc-link-btn",
              style: { fontWeight: "600", fontSize: "11.5px", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", flex: "1", textAlign: "left" },
              title: "点击打开全屏分镜审片台查看大图与脚本",
              onClick: () => xhsBatch.openReviewStudio(node.batchId, it.id, node),
            }, `E${epIdx + 1} · ${it.topic || `第 ${epIdx + 1} 集`}`),
            el("span", { class: `badge pc-novel-mini-badge ${stCls}`.trim() }, stLabel)
          ),
          strip
        );
      });
      liveEpisodeStripBox = el("div", { class: "pc-director-ep-results" }, ...epCards);
    }

    appendNodes(wrap,
      el("label", { class: "pc-xhs-field" },
        el("span", null, "📐 画面比例（小红书推文选 3:4 · 抖音/视频号选 9:16）"),
        ratioSel
      ),
      progressBox,
      liveEpisodeStripBox,
      actions,
      dirAdvDrawer
    );
    return [wrap];
  }

  const novelVideo = createNovelVideoController({
    state,
    recordEdit,
    renderWorkspace,
    xhsBatch,
    autoSaveExecutedCanvas,
    drawEdges,
    onVoiceChanged: () => scheduleVoiceVaultSync(null),
    onOpenSeriesTheater: (opts) => openNovelSeriesTheaterModal(opts || {}),
  });

  let lastAutopilotStartArgs = null;

  async function startNovelMultiChapterAutopilot({
    bookId = "",
    segmentStart = 0,
    segmentEnd = 0,
    segmentIndices = null,
    style = "",
    autoCharacterRefs = true,
    autoDesignVoices = true,
    autoRenderVideo = null,
    forceRemake = false,
    openTheater = true,
  } = {}) {
    lastAutopilotStartArgs = {
      bookId,
      segmentStart,
      segmentEnd,
      segmentIndices,
      style,
      autoCharacterRefs,
      autoDesignVoices,
      autoRenderVideo,
      forceRemake,
      openTheater,
    };
    const { bkNode, sNode, bNode, dNode } = getGraphNovelNodes();
    const vNode = (state.graph?.nodes || []).find((n) => n.type === "novel_video") || null;
    const effAutoRenderVideo = typeof autoRenderVideo === "boolean" ? autoRenderVideo : Boolean(vNode);
    const effBookId = String(bookId || bkNode?.bookId || sNode?.bookId || "").trim();
    if (!effBookId) {
      toast("请先导入或选择一部小说书源");
      return null;
    }
    if (!state.docId && typeof saveCanvas === "function") {
      await saveCanvas({ silent: true, auto: true });
    }
    const effStyle = String(style || bNode?.style || dNode?.style1 || "").trim();
    const payload = {
      bookId: effBookId,
      projectId: getActiveProjectId(),
      canvasId: state.docId || "",
      directorNodeId: dNode?.id || "novel_dir1",
      segmentIndices: Array.isArray(segmentIndices) && segmentIndices.length ? segmentIndices : undefined,
      segmentStart: Number.isFinite(Number(segmentStart)) ? Number(segmentStart) : 0,
      segmentEnd: Number.isFinite(Number(segmentEnd)) ? Number(segmentEnd) : Number(segmentStart || 0),
      style: effStyle,
      formatStrategy: dNode?.formatStrategy || "hybrid_promo",
      customLayoutStrategy: dNode?.formatStrategy === "custom" ? (dNode.customLayoutStrategy || undefined) : undefined,
      layout: dNode?.layout || "SB-002",
      ratio: dNode?.ratio || "3:4",
      ...DIRECTOR_TEXT_OPTIONS,
      narrativePov: sNode?.narrativePov || bNode?.narrativePov || "first_person",
      adaptStyle: sNode?.adaptStyle || "viral_hook",
      direction: sNode?.direction || "",
      analyzeModelRef: state.assistantModelRef || sNode?.modelRef || readModelPref("canvas", "text") || modRes?.sceneModels?.canvas || modRes?.defaultTextModel || "",
      imageModelRef: state.modelRef || dNode?.modelRef || bNode?.imageModelRef || readModelPref("canvas", "image") || modRes?.defaultModel || "",
      resolution: dNode?.resolution || bNode?.resolution || "1k",
      autoCharacterRefs: Boolean(autoCharacterRefs),
      autoDesignVoices: Boolean(autoDesignVoices),
      autoRenderVideo: effAutoRenderVideo,
      forceRemake: Boolean(forceRemake),
      videoConfig: vNode ? {
        audioEngine: vNode.audioEngine || "auto",
        presentationMode: vNode.presentationMode || "webtoon_cinema",
        spotlightMode: vNode.spotlightMode || "auto",
        subtitleStyle: vNode.subtitleStyle || "none",
        narratorVoiceId: vNode.narratorVoiceId || bNode?.narratorVoiceId || "",
        narratorVoicePrompt: vNode.narratorVoicePrompt || bNode?.narratorVoicePrompt || "",
        dialogueEnabled: vNode.dialogueEnabled !== false,
        bgmMood: vNode.bgmMood || "auto",
        bgmPrompt: vNode.bgmPrompt || "",
        sfxEnabled: vNode.sfxEnabled !== false,
        atmosphereMode: vNode.atmosphereMode || "auto",
      } : undefined,
    };
    if (preflightGeneratePermissions({
      model: payload.imageModelRef,
      modelRef: payload.imageModelRef,
      items: [{ style: payload.style, layout: payload.layout }],
      styles: catalog?.styles || [],
      layouts: catalog?.layouts || [],
      stacked: true,
      actionLabel: "解锁并启动多章自动连跑",
      onUnlocked: () => {
        void startNovelMultiChapterAutopilot({
          bookId,
          segmentStart,
          segmentEnd,
          segmentIndices,
          style,
          autoCharacterRefs,
          autoDesignVoices,
          autoRenderVideo,
          forceRemake,
          openTheater,
        });
      },
    })) {
      return null;
    }
    let res;
    try {
      res = await api("POST", "/api/canvas/novel/autopilot/start", payload);
    } catch (e) {
      if (maybeHandleGenerationPermissionError(e, {
        stacked: true,
        styles: catalog?.styles || [],
        layouts: catalog?.layouts || [],
        resolution: payload.resolution,
        actionLabel: "解锁并启动多章自动连跑",
        onRetry: () => {
          void startNovelMultiChapterAutopilot({
            bookId,
            segmentStart,
            segmentEnd,
            segmentIndices,
            style,
            autoCharacterRefs,
            autoDesignVoices,
            autoRenderVideo,
            forceRemake,
            openTheater,
          });
        },
      })) {
        return null;
      }
      throw e;
    }
    // Default duplicate-production guard (#398): if all requested chapters are already produced,
    // load the existing historical canvas instead of re-producing!
    if (res?.alreadyProduced) {
      const histCid = String(res.existingCanvasId || "").trim();
      if (histCid && histCid !== state.docId && typeof openCanvasById === "function") {
        await openCanvasById(histCid);
        toast("📂 所选章节已制作过，已自动加载历史画布（如需重做请勾选「允许重做已制作章节」）");
        return res;
      }
      const firstExistingSeg = Array.isArray(res.skippedProducedSegments) && res.skippedProducedSegments.length
        ? Number(res.skippedProducedSegments[0])
        : -1;
      if (firstExistingSeg >= 0 && effBookId) {
        try {
          const sl = await api("POST", `/api/canvas/novel/books/${encodeURIComponent(effBookId)}/slice`, {
            mode: "segments",
            segmentStart: firstExistingSeg,
            segmentEnd: firstExistingSeg,
          });
          await switchChapterSliceAndHydrateNodes(bkNode || sNode, sl, {
            toastPrefix: "已加载历史章节",
            forceRemake: false,
            preferHistoricalCanvas: true,
          });
        } catch {}
      }
      toast(res.message || "所选章节已制作过，已恢复历史制作结果（如需重做请勾选「允许重做已制作章节」）");
      return res;
    }
    if (res?.session) {
      activeAutopilotSession = res.session;
    }
    if (res?.projectId) {
      if (bkNode) bkNode.projectId = res.projectId;
      if (sNode) sNode.projectId = res.projectId;
      if (bNode) bNode.projectId = res.projectId;
      void loadProjectDetail(res.projectId, { force: true });
    }
    recordEdit(true);
    if (typeof saveCanvas === "function") {
      void saveCanvas({ silent: true, auto: true });
    }
    const skippedList = Array.isArray(res?.skippedProducedSegments) ? res.skippedProducedSegments : [];
    if (skippedList.length > 0) {
      toast(`🤖 已自动跳过 ${skippedList.length} 个已制作章节（第 ${skippedList.map((x) => x + 1).join("、")} 章），本次仅连跑未完成的 ${res?.totalChapters || 1} 章！`);
    } else {
      toast(`🤖 已在当前画布启动多章自动连跑（共 ${res?.totalChapters || 1} 章），右侧各节点将逐章实时推进！`);
    }
    if (openTheater) {
      void openNovelSeriesTheaterModal();
    }
    return res;
  }

  const handledAutopilotPermKeys = new Set();

  function handleAutopilotSSE(evData) {
    if (!evData) return;
    const { bkNode, sNode, bNode, dNode } = getGraphNovelNodes();
    const curBookId = String(bkNode?.bookId || sNode?.bookId || "").trim();
    const curPid = getActiveProjectId();
    if (evData.bookId && curBookId && evData.bookId !== curBookId) return;
    if (!curBookId && evData.projectId && curPid && evData.projectId !== curPid) return;

    activeAutopilotSession = evData;
    if (evData.projectId) {
      if (bkNode) bkNode.projectId = evData.projectId;
      if (sNode) sNode.projectId = evData.projectId;
      if (bNode) bNode.projectId = evData.projectId;
    }
    const segIdx = Number.isFinite(Number(evData.currentSegment)) ? Number(evData.currentSegment) : -1;

    if (evData.slice) {
      applySliceResultToSourceNode(bkNode || sNode, null, evData.slice);
      if (segIdx >= 0) {
        if (bkNode) {
          bkNode.chapterSeq = segIdx + 1;
          bkNode.chapterId = `seg_${segIdx}`;
        }
        if (sNode) {
          sNode.chapterSeq = segIdx + 1;
          sNode.chapterId = `seg_${segIdx}`;
        }
      }
      if (sNode && Array.isArray(evData.episodes) && evData.episodes.length === 0) {
        sNode.episodes = [];
        sNode.aiStoryCore = "";
        sNode.aiPacingReason = "";
      }
      if (dNode && evData.batchId === "") {
        dNode.batchId = "";
        state.activeBatchId = "";
      }
    }

    if (Array.isArray(evData.episodes) && evData.episodes.length > 0 && sNode) {
      sNode.episodes = evData.episodes.map((ep, i) => ({
        ...ep,
        index: i,
        enabled: ep.enabled !== false,
      }));
      if (evData.storyCore) sNode.aiStoryCore = evData.storyCore;
      if (evData.pacingReason) sNode.aiPacingReason = evData.pacingReason;
      sNode.lastAnalyzedTextSig = computeNovelTextSig(sNode.novelText);
    }

    if (evData.bible && bNode) {
      applyScopedProjectBibleToNode(bNode, evData.bible);
      bNode.chapterScopedTextSig = computeNovelTextSig(sNode?.novelText || "");
    }

    if (evData.batchId && dNode) {
      const vNode = (state.graph?.nodes || []).find((n) => n.type === "novel_video") || null;
      const switchedBatch = dNode.batchId !== evData.batchId;
      dNode.batchId = evData.batchId;
      dNode.autoRenderVideo = true;
      dNode.gateMode = "auto";
      state.activeBatchId = evData.batchId;
      if (vNode) vNode.autoRenderOnBatch = true;
      if (switchedBatch && xhsBatch?.refreshBatchDetail) {
        void xhsBatch.refreshBatchDetail(evData.batchId).then(() => renderWorkspace());
      }
    }

    if (evData.status === "completed" || evData.status === "paused" || evData.status === "failed") {
      if (evData.projectId) {
        void loadProjectDetail(evData.projectId, { force: true }).then(() => renderWorkspace());
      }
      if (evData.status === "completed") {
        toast(evData.stage || "✅ 多章自动连跑已全部完成！可点击「🎬 剧集与成片检阅」连播验收");
      } else if (
        (evData.status === "failed" || evData.status === "paused")
        && (evData.lastErrorCode || evData.pauseErrorCode || evData.errorCode || evData.pauseReason || evData.error)
      ) {
        const errKey = `${evData.sessionId || evData.bookId || ""}:${evData.status}:${evData.updatedAt || evData.pauseReason || evData.error || ""}`;
        const retryAutopilot = () => {
          if (lastAutopilotStartArgs) {
            void startNovelMultiChapterAutopilot(lastAutopilotStartArgs);
            return;
          }
          if (evData.batchId && xhsBatch?.resumeBatch) {
            void xhsBatch.resumeBatch(evData.batchId, dNode);
            return;
          }
          const retryBookId = String(evData.bookId || bkNode?.bookId || sNode?.bookId || "").trim();
          const retryQueue = Array.isArray(evData.queue) ? evData.queue : [];
          if (retryBookId && retryQueue.length) {
            void startNovelMultiChapterAutopilot({
              bookId: retryBookId,
              segmentIndices: retryQueue,
              style: String(bNode?.style || dNode?.style1 || "").trim(),
            });
          }
        };
        const permHandled = !handledAutopilotPermKeys.has(errKey) && maybeHandleGenerationPermissionError(evData, {
          stacked: true,
          styles: catalog?.styles || [],
          layouts: catalog?.layouts || [],
          actionLabel: "继续多章连跑",
          onRetry: retryAutopilot,
        });
        if (permHandled) {
          handledAutopilotPermKeys.add(errKey);
        } else if (evData.status === "failed" && (evData.pauseReason || evData.error)) {
          toast(`⚠️ ${evData.pauseReason || evData.error}`);
        }
      }
    }
    renderWorkspace();
  }

  let activeProofreadOverlay = null;
  async function openMultiChapterProofreadModal({
    bookNode = null,
    bookId = "",
    segmentIndices = [],
    onConfirmRun = null,
  } = {}) {
    if (activeProofreadOverlay && typeof activeProofreadOverlay.close === "function") {
      activeProofreadOverlay.close();
    }
    const { bkNode, sNode } = getGraphNovelNodes();
    const targetBookNode = bookNode || bkNode;
    const effBookId = String(bookId || targetBookNode?.bookId || sNode?.bookId || "").trim();
    if (!effBookId) {
      toast("请先导入或选择一部小说书源");
      return;
    }
    const cleanIndices = [...new Set((segmentIndices || []).map(Number).filter((x) => Number.isInteger(x) && x >= 0))].sort((a, b) => a - b);
    if (!cleanIndices.length) {
      toast("请先选择至少 1 个章节再校对");
      return;
    }

    let resp = null;
    try {
      resp = await api("POST", `/api/canvas/novel/books/${encodeURIComponent(effBookId)}/segments/batch-read`, {
        segmentIndices: cleanIndices,
      });
    } catch (e) {
      toast(e?.message || "读取所选章节原文失败");
      return;
    }
    const rawSegs = Array.isArray(resp?.segments) ? resp.segments : [];
    if (!rawSegs.length) {
      toast("未读取到有效章节内容");
      return;
    }

    const AD_NOISE_PATTERNS = [
      /手机用户请浏览/i,
      /求推荐票|求月票|求收藏|求订阅/,
      /笔趣阁|新笔趣阁|起点中文网|纵横中文网|晋江文学城/,
      /最快更新|无弹窗|记住本站域名|请记住本书首发域名/,
      /https?:\/\/\S+|www\.\S+|wap\.\S+/i,
    ];
    const computeClientWarnings = (text) => {
      const t = String(text || "").trim();
      const rc = [...t].length;
      const w = [];
      if (rc === 0) w.push("本章正文为空，建议取消勾选或补全正文");
      else if (rc < 260) w.push(`字数偏少（仅 ${rc} 字），疑似目录页/卷名/请假条`);
      else if (rc > 12000) w.push(`字数偏多（共 ${rc} 字），疑似多章未切分`);
      if (AD_NOISE_PATTERNS.some((re) => re.test(t))) {
        w.push("检测到疑似网文广告/外链杂行（可点击左侧「🧹 一键去广告杂行」）");
      }
      return w;
    };

    const drafts = rawSegs.map((sg, i) => ({
      index: Number(sg.index),
      origTitle: String(sg.title || `第 ${Number(sg.index) + 1} 章`),
      title: String(sg.title || `第 ${Number(sg.index) + 1} 章`),
      origText: String(sg.text || ""),
      text: String(sg.text || ""),
      included: [...String(sg.text || "").trim()].length > 0,
      viewed: i === 0,
      dirty: false,
      warnings: Array.isArray(sg.warnings) ? sg.warnings : computeClientWarnings(sg.text),
    }));

    let activePos = 0;
    let saving = false;
    let closed = false;

    const overlay = el("div", {
      class: "xhs-studio-overlay",
      role: "dialog",
      "aria-modal": "true",
      "aria-label": "多章原文跑前校对台",
    });
    const headerEl = el("header", { class: "xhs-studio-header" });
    const railTopEl = el("div", { class: "pc-proofread-rail-top" });
    const railListEl = el("div", { class: "pc-proofread-rail-list" });
    const editorEl = el("main", { class: "pc-proofread-editor" });

    overlay.append(
      headerEl,
      el("div", { class: "pc-proofread-body" },
        el("aside", { class: "pc-proofread-rail" }, railTopEl, railListEl),
        editorEl
      )
    );
    document.body.appendChild(overlay);

    const closeProofread = () => {
      if (closed) return;
      closed = true;
      window.removeEventListener("keydown", onKeyDown, true);
      overlay.remove();
      if (activeProofreadOverlay?.close === closeProofread) activeProofreadOverlay = null;
    };
    const onKeyDown = (ev) => {
      if (ev.key === "Escape") {
        if (document.querySelector("dialog[open]")) return;
        ev.stopPropagation();
        closeProofread();
      }
    };
    window.addEventListener("keydown", onKeyDown, true);

    const persistDirtyDrafts = async () => {
      const updates = drafts
        .filter((d) => d.dirty || d.title.trim() !== d.origTitle || d.text.trim() !== d.origText)
        .map((d) => ({
          index: d.index,
          title: d.title.trim() || d.origTitle,
          text: d.text,
        }));
      if (!updates.length) return true;
      await api("POST", `/api/canvas/novel/books/${encodeURIComponent(effBookId)}/segments/batch-update`, {
        projectId: getActiveProjectId(),
        updates,
      });
      updates.forEach((u) => {
        const hit = drafts.find((d) => d.index === u.index);
        if (hit) {
          hit.origTitle = u.title;
          hit.origText = u.text.trim();
          hit.dirty = false;
        }
      });
      bookSegmentsById.delete(effBookId);
      await ensureBookSegmentsCached(effBookId);
      // If current canvas is viewing one of the edited segments, refresh its text & label immediately
      const curSegNow = Number(targetBookNode?.sliceSegmentStart ?? sNode?.sliceSegmentStart ?? -1);
      const editedCur = updates.find((u) => u.index === curSegNow);
      if (editedCur) {
        const rc = [...editedCur.text.trim()].length;
        const nextLbl = `${editedCur.title}（共 ${rc} 字）`;
        if (targetBookNode) targetBookNode.sliceLabel = nextLbl;
        if (sNode) {
          sNode.sliceLabel = nextLbl;
          sNode.novelText = editedCur.text.trim();
        }
        recordEdit(false);
      }
      renderWorkspace();
      return true;
    };

    const paintHeader = () => {
      clear(headerEl);
      const includedDrafts = drafts.filter((d) => d.included);
      const dirtyCnt = drafts.filter((d) => d.dirty).length;
      const warnCnt = includedDrafts.filter((d) => d.warnings.length > 0).length;

      headerEl.append(
        el("div", { class: "xhs-studio-head-left" },
          el("button", { type: "button", class: "btn btn-sm", onClick: closeProofread }, "← 返回画布"),
          el("strong", { class: "xhs-studio-title" }, `📋 《${resp?.title || targetBookNode?.novelTitle || "小说"}》多章原文跑前校对台`),
          el("span", { class: "badge badge-accent mono" }, `将执行 ${includedDrafts.length} / ${drafts.length} 章`),
          dirtyCnt > 0 ? el("span", { class: "badge badge-warn mono" }, `未保存修改 ${dirtyCnt} 章`) : null,
          warnCnt > 0 ? el("span", { class: "badge badge-warn mono" }, `⚠️ 待检查异常 ${warnCnt} 章`) : el("span", { class: "badge badge-ok mono" }, "✓ 原文状态正常")
        ),
        el("div", { class: "xhs-studio-head-right" },
          el("button", {
            type: "button",
            class: "btn btn-sm",
            disabled: saving || dirtyCnt === 0,
            onClick: async () => {
              saving = true;
              paintHeader();
              try {
                await persistDirtyDrafts();
                inkFeedback("已写回书源", { tone: "seal" });
              } catch (e) {
                toast(e?.message || "保存校对失败");
              } finally {
                saving = false;
                paintAll();
              }
            },
          }, saving ? "⏳ 保存中…" : "💾 仅保存校对"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            disabled: saving || includedDrafts.length === 0,
            title: "保存当前校对并进入「角色与定妆工作台」，审核多章造型建议与衔接校对后再启动连跑 (#373, #386)",
            onClick: async () => {
              saving = true;
              paintHeader();
              try {
                await persistDirtyDrafts();
                const finalSegs = drafts.filter((d) => d.included).map((d) => d.index);
                closeProofread();
                void openMultiChapterBiblePlanModal({
                  bookNode: targetBookNode,
                  bookId: effBookId,
                  segmentIndices: finalSegs,
                  onAppliedAndRun: typeof onConfirmRun === "function" ? onConfirmRun : null,
                });
              } catch (e) {
                toast(e?.message || "保存校对失败");
                saving = false;
                paintHeader();
              }
            },
          }, `🎭 下一步：角色与造型规划 (${includedDrafts.length}章)`),
          typeof onConfirmRun === "function" ? el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            disabled: saving || includedDrafts.length === 0,
            onClick: async () => {
              saving = true;
              paintHeader();
              try {
                await persistDirtyDrafts();
                const finalSegs = drafts.filter((d) => d.included).map((d) => d.index);
                closeProofread();
                onConfirmRun(finalSegs);
              } catch (e) {
                toast(e?.message || "保存校对失败，暂未启动连跑");
                saving = false;
                paintHeader();
              }
            },
          }, `🚀 确认无误，开始自动连跑 (${includedDrafts.length} 章)`) : null
        )
      );
    };

    const paintRail = () => {
      clear(railTopEl);
      clear(railListEl);
      const viewedCnt = drafts.filter((d) => d.viewed).length;
      railTopEl.append(
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px" } },
          el("strong", { style: { fontSize: "12.5px" } }, `待跑章节队列 (${viewedCnt}/${drafts.length} 已浏览)`),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            title: "自动删除所选章节中的常见网文广告行、求票提示与站外网址行",
            onClick: () => {
              let removedLines = 0;
              let touchedCh = 0;
              drafts.forEach((d) => {
                if (!d.included) return;
                const lines = d.text.split("\n");
                const kept = [];
                let chRemoved = 0;
                for (const ln of lines) {
                  if (AD_NOISE_PATTERNS.some((re) => re.test(ln))) {
                    chRemoved++;
                    continue;
                  }
                  kept.push(ln);
                }
                if (chRemoved > 0) {
                  d.text = kept.join("\n").replace(/\n{3,}/g, "\n\n").trim();
                  d.dirty = true;
                  d.warnings = computeClientWarnings(d.text);
                  removedLines += chRemoved;
                  touchedCh++;
                }
              });
              if (removedLines > 0) {
                toast(`🧹 已自动清理 ${touchedCh} 章共 ${removedLines} 行疑似广告/外链杂行（记得点保存或直接启动）`);
                paintAll();
              } else {
                toast("✓ 所选章节未发现常见广告/外链杂行");
              }
            },
          }, "🧹 一键去广告杂行")
        ),
        el("span", { class: "muted", style: { fontSize: "11px", lineHeight: "1.4" } },
          "勾选决定是否纳入本次连跑；发现目录页/空章可直接取消勾选跳过，点右侧可改章名和正文。"
        )
      );

      drafts.forEach((d, pos) => {
        const isAct = pos === activePos;
        const rc = [...d.text.trim()].length;
        const chk = el("input", {
          type: "checkbox",
          checked: d.included,
          title: "勾选则纳入本次多章自动连跑",
          onClick: (ev) => ev.stopPropagation(),
          onChange: () => {
            d.included = chk.checked;
            paintHeader();
            paintRail();
          },
        });
        let stBadge = null;
        if (!d.included) {
          stBadge = el("span", { class: "badge pc-novel-mini-badge" }, "已跳过");
        } else if (d.warnings.length > 0) {
          stBadge = el("span", { class: "badge badge-warn pc-novel-mini-badge" }, "⚠️ 需检查");
        } else if (d.dirty) {
          stBadge = el("span", { class: "badge badge-accent pc-novel-mini-badge" }, "● 已修改");
        } else if (d.viewed) {
          stBadge = el("span", { class: "badge badge-ok pc-novel-mini-badge" }, "✓ 已看");
        } else {
          stBadge = el("span", { class: "badge pc-novel-mini-badge", style: { opacity: "0.7" } }, "待看");
        }
        railListEl.appendChild(el("div", {
          class: "pc-proofread-ch-row" + (isAct ? " is-active" : "") + (!d.included ? " is-excluded" : ""),
          onClick: () => {
            activePos = pos;
            d.viewed = true;
            paintRail();
            paintEditor();
          },
        },
          chk,
          el("div", { class: "col", style: { gap: "3px", flex: "1", minWidth: "0" } },
            el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "5px" } },
              el("strong", { style: { fontSize: "12.5px", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" } }, d.title),
              stBadge
            ),
            el("span", { class: "muted mono", style: { fontSize: "11px" } }, `序号 #${d.index + 1} · ${rc} 字`)
          )
        ));
      });
    };

    const paintEditor = () => {
      clear(editorEl);
      const cur = drafts[activePos];
      if (!cur) return;
      cur.viewed = true;

      const titleIn = el("input", {
        class: "input",
        type: "text",
        value: cur.title,
        placeholder: "章节名称（如：第一章 山边小村）",
        style: { flex: "1", fontWeight: "700", fontSize: "14px" },
      });
      const countSpan = el("span", { class: "badge mono" }, `${[...cur.text.trim()].length} 字`);
      titleIn.addEventListener("input", () => {
        cur.title = titleIn.value;
        cur.dirty = cur.title.trim() !== cur.origTitle || cur.text.trim() !== cur.origText;
        paintHeader();
        paintRail();
      });

      const navBar = el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
        el("span", { class: "muted", style: { fontSize: "12px", flexShrink: "0" } }, "章节名："),
        titleIn,
        countSpan,
        el("button", {
          type: "button",
          class: "btn btn-sm",
          disabled: activePos <= 0,
          onClick: () => {
            if (activePos > 0) {
              activePos--;
              drafts[activePos].viewed = true;
              paintRail();
              paintEditor();
            }
          },
        }, "◀ 上一章"),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          disabled: activePos >= drafts.length - 1,
          onClick: () => {
            if (activePos < drafts.length - 1) {
              activePos++;
              drafts[activePos].viewed = true;
              paintRail();
              paintEditor();
            }
          },
        }, "下一章 ▶")
      );

      const warnHost = el("div", { class: "col", style: { gap: "4px" } });
      const syncWarnHost = () => {
        clear(warnHost);
        if (cur.warnings.length > 0) {
          warnHost.appendChild(el("div", { class: "pc-proofread-warn" }, `⚠️ 源头检查提醒：${cur.warnings.join("；")}`));
        }
      };
      syncWarnHost();

      const ta = el("textarea", {
        class: "pc-proofread-ta",
        placeholder: "在此直接删改错别字、剔除作者废话/广告行，或补全缺失段落…",
      });
      ta.value = cur.text;
      ta.addEventListener("input", () => {
        cur.text = ta.value;
        cur.dirty = cur.title.trim() !== cur.origTitle || cur.text.trim() !== cur.origText;
        cur.warnings = computeClientWarnings(cur.text);
        countSpan.textContent = `${[...cur.text.trim()].length} 字`;
        syncWarnHost();
        paintHeader();
        paintRail();
      });

      editorEl.append(navBar, warnHost, ta);
    };

    const paintAll = () => {
      paintHeader();
      paintRail();
      paintEditor();
    };

    activeProofreadOverlay = { close: closeProofread };
    paintAll();
  }

  // Two-State Unified Workbench AI Planner & Co-Pilot (#373, #384, #386, #410, #411)
  // State A (unplanned chapter): centered Hero Planner (chapter span + optional prompt + plan button).
  // State B (planned workspace): docked right-side AI Co-Pilot sharing the exact same scope & prompt controls!
  function createWorkbenchPlanAndAdvisor({
    heroEl,
    planDrawerEl,
    chatEl,
    bibleNode = null,
    bookNode = null,
    bookId = "",
    initialSegmentIndices = [],
    onAppliedAndRun = null,
    onManualAdd = null,
    onApplied = null,
    onStateChange = null,
  } = {}) {
    const { bkNode, sNode, bNode, dNode } = getGraphNovelNodes();
    const targetBookNode = bookNode || bkNode || null;
    const effBookId = String(bookId || targetBookNode?.bookId || sNode?.bookId || "").trim();

    let destroyed = false;
    let currentHeroMode = false;
    let overview = null;
    let allSegs = [];
    let activeSegIdx = -1;
    let curViewScope = "current";
    let runCbRef = onAppliedAndRun;
    let userCustomizedSegs = Array.isArray(initialSegmentIndices) && initialSegmentIndices.length > 0;
    let selectedSet = new Set(
      (Array.isArray(initialSegmentIndices) ? initialSegmentIndices : [])
        .map((x) => Number(x))
        .filter((x) => Number.isInteger(x) && x >= 0)
    );
    let planSpanCount = Math.max(1, Math.min(10, selectedSet.size || 3));
    const getSortedSelected = () => [...selectedSet].sort((a, b) => a - b);

    const computeDefaultSegments = (count = planSpanCount) => {
      const targetCnt = Math.max(1, Math.min(100, Number(count) || 3));
      if (!allSegs.length) return [];
      const isProd = (sg) => Boolean(sg?.produced || sg?.adapted);
      const unproducedSegs = allSegs.filter((sg) => !isProd(sg) && !isNonStoryPrefaceSegment(sg));
      if (typeof curViewScope === "number" && curViewScope >= 0 && curViewScope < allSegs.length) {
        const picked = [];
        for (let i = curViewScope; i < allSegs.length && picked.length < targetCnt; i++) {
          picked.push(i);
        }
        if (picked.length) return picked;
      }
      if (unproducedSegs.length) {
        return unproducedSegs.slice(0, targetCnt).map((sg) => sg.index);
      }
      const base = (activeSegIdx >= 0 && activeSegIdx < allSegs.length ? activeSegIdx : 0);
      const arr = [];
      for (let i = base; i < Math.min(allSegs.length, base + targetCnt); i++) arr.push(i);
      return arr;
    };

    const applyPlanSpanCount = (n, { silentRender = false } = {}) => {
      const cnt = Math.max(1, Math.min(100, Number(n) || 3));
      planSpanCount = cnt;
      userCustomizedSegs = false;
      const base = (typeof curViewScope === "number" && curViewScope >= 0 && curViewScope < allSegs.length)
        ? curViewScope
        : (activeSegIdx >= 0 && activeSegIdx < allSegs.length ? activeSegIdx : 0);
      const picked = [];
      for (let i = base; i < allSegs.length && picked.length < cnt; i++) {
        picked.push(i);
      }
      selectedSet = new Set(picked.length ? picked : computeDefaultSegments(cnt));
      if (!silentRender) {
        paintHeader();
        paintHero();
        paintChat();
      }
    };

    // Automatic silent continuity anchor: previous story chapter (never exposed in UI #413)
    const resolveAnchorIndex = () => {
      const sel = getSortedSelected();
      if (!sel.length || sel[0] <= 0) return -1;
      const prevIdx = sel[0] - 1;
      const prevSeg = allSegs.find((s) => s.index === prevIdx);
      if (isNonStoryPrefaceSegment(prevSeg)) return -1;
      return prevIdx;
    };

    let scanning = false;
    let applying = false;
    let lastError = "";
    let lastScanNotice = null; // { chapters, summary, warnings, promotedProps, partialErr }
    let scanModelRef = String(sNode?.modelRef || state.assistantModelRef || readModelPref("canvas", "text") || modRes?.sceneModels?.canvas || modRes?.defaultTextModel || "").trim();
    let scanAbortCtrl = null;
    let scanRunSeq = 0;
    let scanStartedAt = 0;
    let scanTickTimer = null;
    let scanElapsedSec = 0;
    let scanBatchIndex = 0;
    let scanBatchTotal = 0;
    let scanCurrentChunk = [];
    let scanBisectCount = 0;
    let scanLiveStats = "";
    let chatBusy = false;
    let chatAbortCtrl = null;
    let promptInputText = ""; // Shared optional prompt input between centered Hero & right Co-Pilot (#411, #413)
    const chatMessages = [
      {
        role: "assistant",
        text: "你好！我是 AI 辅助设计助手。\n选好连规章数和模型直接点「✨ 规划」即可继续规划后续章节（无需输入文字）；也可以直接输入需求，我会自动判断是局部微调造型还是大范围跨章规划。",
        patch: null,
        applied: false,
      },
    ];

    const stopScanTimer = () => {
      if (scanTickTimer) {
        clearInterval(scanTickTimer);
        scanTickTimer = null;
      }
    };
    const abortActiveScan = ({ silent = false } = {}) => {
      scanRunSeq += 1;
      if (scanAbortCtrl) {
        try { scanAbortCtrl.abort(new Error("user_cancel")); } catch {}
        scanAbortCtrl = null;
      }
      stopScanTimer();
      if (scanning) {
        scanning = false;
        if (!silent) pulseAnchor(null, "muted");
        if (!destroyed) paintAll();
      }
    };
    const abortActiveChat = ({ silent = false } = {}) => {
      if (chatAbortCtrl) {
        try { chatAbortCtrl.abort(); } catch {}
        chatAbortCtrl = null;
      }
      if (chatBusy) {
        chatBusy = false;
        if (!silent) pulseAnchor(null, "muted");
        if (!destroyed) paintChat();
      }
    };

    const mainEl = planDrawerEl;

    const formatSegIdxLabel = (idx) => formatSegmentShortLabel(allSegs.find((s) => s.index === idx), idx);
    const formatPlanChapterHeading = (idx, fallbackTitle = "") => {
      const sg = allSegs.find((s) => s.index === idx);
      const rawTitle = String(sg?.title || fallbackTitle || "").trim();
      if (rawTitle) return rawTitle;
      return formatSegIdxLabel(idx);
    };

    const formatChapterSpan = (indices) => {
      const list = Array.isArray(indices) ? indices : [];
      if (!list.length) return "";
      if (list.length <= 6) return list.map((i) => formatSegIdxLabel(i)).join("、");
      return `${formatSegIdxLabel(list[0])}~${formatSegIdxLabel(list[list.length - 1])}（共 ${list.length} 章）`;
    };

    const runBatchScan = async ({ overridePrompt = null, skipEchoUserMsg = false } = {}) => {
      const sel = getSortedSelected();
      if (!sel.length) {
        toast("请先在顶部选择至少 1 个目标章节");
        return;
      }
      if (sel.length > 100) {
        toast("单次跨章规划最多支持 100 章，请分批规划");
        return;
      }
      abortActiveScan({ silent: true });
      const myRunSeq = ++scanRunSeq;
      const BATCH_CHUNK_SIZE = 2;
      const queue = [];
      for (let i = 0; i < sel.length; i += BATCH_CHUNK_SIZE) {
        queue.push(sel.slice(i, i + BATCH_CHUNK_SIZE));
      }

      scanning = true;
      lastError = "";
      scanStartedAt = Date.now();
      scanElapsedSec = 0;
      scanBatchIndex = 1;
      scanBatchTotal = queue.length;
      scanCurrentChunk = queue[0] || [];
      scanBisectCount = 0;
      scanLiveStats = "";
      let scanPhase = sel.length >= 2 ? "decompose" : "plan";
      let completedBatches = 0;
      let chunkStartedAt = Date.now();

      const customUserPrompt = String(overridePrompt != null ? overridePrompt : (promptInputText || "")).trim();
      const updateScanProgressUI = () => {
        if (!scanning || destroyed) return;
        scanElapsedSec = Math.max(0, Math.floor((Date.now() - scanStartedAt) / 1000));
        const chunkElapsed = Math.max(0, Math.floor((Date.now() - chunkStartedAt) / 1000));
        const roots = [heroEl, mainEl, chatEl].filter(Boolean);
        const totalBatches = Math.max(1, scanBatchTotal);
        const chunkLabel = formatChapterSpan(scanCurrentChunk);
        const allLabel = formatChapterSpan(sel);
        const clockTxt = scanPhase === "decompose"
          ? `阶段 1/2 并发拆解 · 已耗时 ${scanElapsedSec}s`
          : `阶段 ${sel.length >= 2 ? "2/2" : "1/1"} 第 ${Math.min(scanBatchIndex, totalBatches)}/${totalBatches} 批 · 已耗时 ${scanElapsedSec}s`;
        const bisectHint = scanBisectCount > 0 ? `（已自动二分降级 ${scanBisectCount} 次防超时）` : "";
        const statsHint = scanLiveStats ? ` · ${scanLiveStats}` : "";
        let stageTxt = "";
        if (scanPhase === "decompose") {
          stageTxt = `① 正在 3 路并发拆解 ${allLabel}（已存拆解自动秒复用，拆完即串行滚动规划造型）…`;
        } else if (chunkElapsed < 4) {
          stageTxt = `② 正在基于 ${chunkLabel} 已拆解分集大纲，提取真实出镜角色、多造型与核心场景…${statsHint}${bisectHint}`;
        } else if (chunkElapsed < 20) {
          stageTxt = `② 正在滚动衔接 ${chunkLabel} 人物造型、道具与章末连续性状态…${statsHint}${bisectHint}`;
        } else {
          stageTxt = `③ 当前批次（${chunkLabel}）模型推理中（本批已等 ${chunkElapsed}s，超时自动二分单章精简重试）…${statsHint}${bisectHint}`;
        }
        let pct = 10;
        if (scanPhase === "decompose") {
          pct = Math.min(32, Math.max(8, Math.round(8 + (1 - Math.exp(-chunkElapsed / 14)) * 24)));
        } else {
          const startOffset = sel.length >= 2 ? 32 : 0;
          const spanBudget = 94 - startOffset;
          const basePct = startOffset + (completedBatches / totalBatches) * spanBudget;
          const withinChunk = (1 - Math.exp(-chunkElapsed / 18)) * (spanBudget / totalBatches) * 0.88;
          pct = Math.min(96, Math.max(startOffset + 4, Math.round(basePct + withinChunk)));
        }
        const metaTxt = `模型：${scanModelRef || "默认画布文本模型"} · 3 路并发拆解 + 每批 ${BATCH_CHUNK_SIZE} 章串行滚动衔接`;

        roots.forEach((root) => {
          root.querySelectorAll("[data-batch-scan-elapsed]").forEach((n) => { n.textContent = clockTxt; });
          root.querySelectorAll("[data-batch-scan-stage]").forEach((n) => { n.textContent = stageTxt; });
          root.querySelectorAll("[data-batch-scan-fill]").forEach((n) => { n.style.width = `${pct}%`; });
          root.querySelectorAll("[data-batch-scan-meta]").forEach((n) => { n.textContent = metaTxt; });
          root.querySelectorAll("[data-batch-scan-cancel-btn]").forEach((n) => { n.textContent = `⏹ 取消 (${scanElapsedSec}s)`; });
        });
      };

      scanTickTimer = setInterval(() => {
        if (!scanning || myRunSeq !== scanRunSeq) {
          stopScanTimer();
          return;
        }
        updateScanProgressUI();
      }, 1000);
      paintAll();

      let accumulatedPlan = null;
      let curAnchor = resolveAnchorIndex();
      let totalWindowsScanned = 0;
      let totalNewlyDecomposed = 0;
      let totalReusedDecomposed = 0;
      let preDecomposedDone = false;
      let lastModel = "";
      try {
        // Phase 1 (#407): For multi-chapter planning (>=2 chapters), pre-decompose all uncached
        // chapters in one bounded 3-way parallel backend call before Stage-2 rolling Bible planning.
        if (sel.length >= 2) {
          const dCtrl = new AbortController();
          scanAbortCtrl = dCtrl;
          const decompTimeoutMs = Math.max(240000, Math.ceil(sel.length / 3) * 140000);
          const dTimeoutId = setTimeout(() => {
            try { dCtrl.abort(new Error("client_timeout")); } catch {}
          }, decompTimeoutMs);
          try {
            const dResp = await fetch("/api/canvas/novel/chapters/decompose", {
              method: "POST",
              headers: {
                "Content-Type": "application/json",
                "X-Handraw-Token": getToken(),
              },
              body: JSON.stringify({
                bookId: effBookId,
                projectId: getActiveProjectId() || overview?.project?.id || "",
                segmentIndices: sel,
                narrativePov: sNode?.narrativePov || bNode?.narrativePov || "first_person",
                adaptStyle: sNode?.adaptStyle || "viral_hook",
                direction: sNode?.direction || customUserPrompt || "",
                modelRef: scanModelRef,
              }),
              signal: dCtrl.signal,
            });
            const dTxt = await dResp.text();
            let dRes = null;
            try { dRes = dTxt ? JSON.parse(dTxt) : null; } catch {}
            if (!dResp.ok) {
              throw new Error(dRes?.error || dRes?.message || `并发章节拆解失败 (HTTP ${dResp.status})`);
            }
            if (destroyed || myRunSeq !== scanRunSeq) return;
            totalNewlyDecomposed = Array.isArray(dRes?.newlyDecomposedSegments) ? dRes.newlyDecomposedSegments.length : 0;
            totalReusedDecomposed = Array.isArray(dRes?.reusedSegments) ? dRes.reusedSegments.length : 0;
            preDecomposedDone = true;
            if (dRes?.project?.id) {
              projectsById.set(dRes.project.id, dRes.project);
              if (bkNode) bkNode.projectId = dRes.project.id;
              if (sNode) sNode.projectId = dRes.project.id;
              if (bNode) bNode.projectId = dRes.project.id;
              if (sNode && activeSegIdx >= 0 && (!Array.isArray(sNode.episodes) || !sNode.episodes.length)) {
                const actCh = (dRes.project.chapters || []).find((c) => Number(c.segmentIndex) === activeSegIdx);
                if (actCh && Array.isArray(actCh.episodes) && actCh.episodes.length) {
                  sNode.episodes = JSON.parse(JSON.stringify(actCh.episodes)).map((ep, i) => ({ ...ep, index: i, enabled: ep.enabled !== false }));
                  sNode.aiStoryCore = actCh.storyCore || "";
                  sNode.aiPacingReason = actCh.pacingReason || "";
                  recordEdit(false);
                }
              }
            }
            scanLiveStats = `拆解就绪（新拆 ${totalNewlyDecomposed} / 复用 ${totalReusedDecomposed} 章）`;
          } catch (dErr) {
            if (dCtrl.signal.aborted && dCtrl.signal.reason?.message !== "client_timeout") {
              return;
            }
            throw dErr;
          } finally {
            clearTimeout(dTimeoutId);
            if (scanAbortCtrl === dCtrl) scanAbortCtrl = null;
          }
          scanPhase = "plan";
          chunkStartedAt = Date.now();
          updateScanProgressUI();
        }

        while (queue.length > 0) {
          if (destroyed || myRunSeq !== scanRunSeq) return;
          const chunk = queue.shift();
          scanBatchIndex = completedBatches + 1;
          scanBatchTotal = completedBatches + 1 + queue.length;
          scanCurrentChunk = chunk;
          chunkStartedAt = Date.now();
          updateScanProgressUI();

          const ctrl = new AbortController();
          scanAbortCtrl = ctrl;
          // 220s per 1~2 chapter micro-batch so backend has full budget for decompose-first + bisection + compact retry
          const chunkTimeoutId = setTimeout(() => {
            try { ctrl.abort(new Error("client_timeout")); } catch {}
          }, 220000);
          try {
            const rawResp = await fetch("/api/canvas/novel/bible/batch-plan", {
              method: "POST",
              headers: {
                "Content-Type": "application/json",
                "X-Handraw-Token": getToken(),
              },
              body: JSON.stringify({
                bookId: effBookId,
                projectId: getActiveProjectId() || overview?.project?.id || "",
                segmentIndices: chunk,
                anchorSegmentIndex: curAnchor,
                carryPlan: accumulatedPlan || undefined,
                ensureDecomposed: true,
                narrativePov: sNode?.narrativePov || bNode?.narrativePov || "first_person",
                adaptStyle: sNode?.adaptStyle || "viral_hook",
                direction: sNode?.direction || "",
                userPrompt: customUserPrompt,
                modelRef: scanModelRef,
              }),
              signal: ctrl.signal,
            });
            const rawTxt = await rawResp.text();
            let res = null;
            try { res = rawTxt ? JSON.parse(rawTxt) : null; } catch {}
            if (!rawResp.ok) {
              throw new Error(res?.error || res?.message || `跨章扫描失败 (HTTP ${rawResp.status})`);
            }
            if (!res?.plan) throw new Error("未返回有效跨章规划结果");
            accumulatedPlan = res.plan;
            totalWindowsScanned += Number(res?.windowsScanned || 1);
            if (!preDecomposedDone) {
              totalNewlyDecomposed += Array.isArray(res?.decomposedSummary?.newlyDecomposedSegments) ? res.decomposedSummary.newlyDecomposedSegments.length : 0;
              totalReusedDecomposed += Array.isArray(res?.decomposedSummary?.reusedSegments) ? res.decomposedSummary.reusedSegments.length : 0;
            }
            if (res?.project?.id) {
              projectsById.set(res.project.id, res.project);
              if (bkNode) bkNode.projectId = res.project.id;
              if (sNode) sNode.projectId = res.project.id;
              if (bNode) bNode.projectId = res.project.id;
              // Sync active chapter's persisted decomposition right onto Node 2 if empty!
              if (sNode && activeSegIdx >= 0 && (!Array.isArray(sNode.episodes) || !sNode.episodes.length)) {
                const actCh = (res.project.chapters || []).find((c) => Number(c.segmentIndex) === activeSegIdx);
                if (actCh && Array.isArray(actCh.episodes) && actCh.episodes.length) {
                  sNode.episodes = JSON.parse(JSON.stringify(actCh.episodes)).map((ep, i) => ({ ...ep, index: i, enabled: ep.enabled !== false }));
                  sNode.aiStoryCore = actCh.storyCore || "";
                  sNode.aiPacingReason = actCh.pacingReason || "";
                  recordEdit(false);
                }
              }
            }
            if (res?.model) lastModel = res.model;
            curAnchor = chunk[chunk.length - 1];
            completedBatches += 1;
            const chCount = accumulatedPlan.characters?.length || 0;
            const lkCount = (accumulatedPlan.characters || []).reduce((n, c) => n + (c.proposedLooks?.length || 0), 0);
            const prCount = accumulatedPlan.props?.length || 0;
            scanLiveStats = `已累计 ${chCount} 人物 / ${lkCount} 套新造型 / ${prCount} 道具`;
            updateScanProgressUI();
          } catch (chunkErr) {
            if (ctrl.signal.aborted) {
              if (ctrl.signal.reason?.message === "client_timeout") {
                if (chunk.length > 1) {
                  // Frontend adaptive bisection safety net: split timed-out 2-chapter chunk into single chapters
                  const mid = Math.floor(chunk.length / 2);
                  queue.unshift(chunk.slice(mid));
                  queue.unshift(chunk.slice(0, mid));
                  scanBisectCount += 1;
                  scanBatchTotal = completedBatches + queue.length;
                  updateScanProgressUI();
                  continue;
                }
                throw new Error(`${formatSegIdxLabel(chunk[0])}等待超时，建议在顶部切换响应更快的文本模型后重试`);
              }
              return;
            }
            throw chunkErr;
          } finally {
            clearTimeout(chunkTimeoutId);
            if (scanAbortCtrl === ctrl) scanAbortCtrl = null;
          }
        }

        if (destroyed || myRunSeq !== scanRunSeq) return;
        if (!accumulatedPlan) throw new Error("未返回有效跨章规划结果");
        [heroEl, mainEl].filter(Boolean).forEach((root) => {
          root.querySelectorAll("[data-batch-scan-stage]").forEach((n) => {
            n.textContent = "③ 规划完成，正在写入全书设定库并生成各章定妆卡片…";
          });
        });
        const appliedInfo = await persistPlanToProject(accumulatedPlan, {
          finalSegs: sel,
          decompHint: (totalNewlyDecomposed > 0 || totalReusedDecomposed > 0)
            ? ` · 拆解(新拆${totalNewlyDecomposed}/复用${totalReusedDecomposed}章)`
            : "",
        });
        if (destroyed || myRunSeq !== scanRunSeq) return;
        const promotedProps = (accumulatedPlan.props || []).filter((p) => p.replacedOldName);
        lastScanNotice = {
          chapters: sel.slice(),
          summary: accumulatedPlan.summary || "",
          warnings: Array.isArray(accumulatedPlan.continuityWarnings) ? accumulatedPlan.continuityWarnings : [],
          promotedProps,
          addedAssets: Number(appliedInfo?.res?.addedAssets || 0),
          addedLooks: Number(appliedInfo?.res?.addedLooks || 0),
          partialErr: "",
        };
        if (customUserPrompt) {
          if (!skipEchoUserMsg) {
            chatMessages.push({ role: "user", text: `【规划 ${formatChapterSpan(sel)}】${customUserPrompt}` });
          }
          promptInputText = "";
        }
        chatMessages.push({
          role: "assistant",
          text: `✅ 已完成 ${formatChapterSpan(sel)} 规划并写入左侧分章卡片（${accumulatedPlan.characters?.length || 0} 人物 · ${accumulatedPlan.props?.length || 0} 道具 · ${accumulatedPlan.scenes?.length || 0} 场景）。${accumulatedPlan.summary ? `\n${accumulatedPlan.summary}` : ""}\n点击上方章节标签即可切换查看各章卡片，或直接在这里继续规划后续章节 / 输入需求自动微调。`,
          patch: null,
          applied: false,
        });
      } catch (e) {
        if (myRunSeq !== scanRunSeq) return;
        const errMsg = e?.message || "跨章扫描失败，请重试";
        if (accumulatedPlan && Array.isArray(accumulatedPlan.chapterSchedules) && accumulatedPlan.chapterSchedules.length > 0) {
          const doneSegs = accumulatedPlan.chapterSchedules.map((cs) => Number(cs.segmentIndex)).filter((x) => Number.isInteger(x) && x >= 0);
          try {
            await persistPlanToProject(accumulatedPlan, { finalSegs: doneSegs, silentToast: true });
            lastScanNotice = {
              chapters: doneSegs,
              summary: accumulatedPlan.summary || "",
              warnings: Array.isArray(accumulatedPlan.continuityWarnings) ? accumulatedPlan.continuityWarnings : [],
              promotedProps: (accumulatedPlan.props || []).filter((p) => p.replacedOldName),
              addedAssets: 0,
              addedLooks: 0,
              partialErr: `已完成前 ${doneSegs.length} 章并保存为卡片，后续章节中断：${errMsg}`,
            };
            lastError = "";
            toast(`已完成前 ${doneSegs.length} 章规划并写入卡片，后续章节中断：${errMsg}`);
          } catch {
            lastError = errMsg;
            toast(lastError);
          }
        } else {
          lastError = errMsg;
          toast(lastError);
        }
      } finally {
        if (myRunSeq === scanRunSeq) {
          scanAbortCtrl = null;
          stopScanTimer();
          scanning = false;
          if (!destroyed) paintAll();
        }
      }
    };

    const persistPlanToProject = async (planPayload, { finalSegs = null, launchAfter = false, decompHint = "", silentToast = false } = {}) => {
      if (!planPayload) return null;
      applying = true;
      try {
        const payload = {
          ...planPayload,
          style: planPayload.style || resolveCanonicalNovelStyle(bNode, dNode) || overview?.project?.style || "",
        };
        const res = await api("POST", "/api/canvas/novel/bible/batch-apply", payload);
        const savedProj = res?.project;
        const resolvedSegs = Array.isArray(finalSegs) && finalSegs.length
          ? finalSegs
          : (Array.isArray(planPayload.segmentIndices) && planPayload.segmentIndices.length ? planPayload.segmentIndices : getSortedSelected());

        if (savedProj?.id) {
          projectsById.set(savedProj.id, savedProj);
          if (overview) overview.project = savedProj;
          if (targetBookNode) targetBookNode.projectId = savedProj.id;
          if (sNode) sNode.projectId = savedProj.id;
          const hydrateTargets = [bNode, bibleNode].filter((n, idx, arr) => n && arr.indexOf(n) === idx);
          const targetSegForHydrate = (activeSegIdx >= 0 && resolvedSegs.includes(activeSegIdx))
            ? activeSegIdx
            : (resolvedSegs.length ? Number(resolvedSegs[0]) : (Number.isFinite(Number(sNode?.sliceSegmentStart)) && Number(sNode.sliceSegmentStart) >= 0 ? Number(sNode.sliceSegmentStart) : 0));
          hydrateTargets.forEach((targetBible) => {
            targetBible.projectId = savedProj.id;
            const matchedCh = (savedProj.chapters || []).find((c) => Number(c.segmentIndex) === targetSegForHydrate || c.seq === targetSegForHydrate + 1);
            if (savedProj.vault) {
              applyBookBibleHydration(targetBible, savedProj.title, {
                ...savedProj.vault,
                projectId: savedProj.id,
                style: savedProj.style || savedProj.vault.style || payload.style,
              }, {
                projectId: savedProj.id,
                eraSpec: savedProj.eraSpec,
                narrativePov: savedProj.narrativePov,
                overrideStyle: savedProj.style || payload.style,
                chapterText: String(sNode?.novelText || ""),
                chapterRecord: matchedCh || null,
              });
              if (matchedCh?.lookAssignments) {
                (targetBible.characters || []).forEach((ch) => {
                  const assigned = matchedCh.lookAssignments[ch.id] || matchedCh.lookAssignments[ch.name];
                  if (assigned) {
                    ch.activeLookId = assigned;
                    syncCharacterActiveLookFields(ch);
                  }
                });
              }
              if (Array.isArray(matchedCh?.lookDirectives)) {
                targetBible.lookDirectives = JSON.parse(JSON.stringify(matchedCh.lookDirectives));
              }
            }
          });
          void ensureProjectsLoaded({ force: true });
        }
        if (targetBookNode && resolvedSegs.length) {
          targetBookNode.selectedSegments = resolvedSegs;
          targetBookNode.multiStartSeg = resolvedSegs[0];
          targetBookNode.multiEndSeg = resolvedSegs[resolvedSegs.length - 1];
        }
        recordEdit(true);
        if (typeof saveCanvas === "function" && state.docId) {
          void saveCanvas({ silent: true, auto: true });
        }
        if (!silentToast) {
          toast(`✨ 已完成 ${resolvedSegs.length} 章规划并写入分章定妆卡片${decompHint}（切换上方章节可查看对应卡片）`);
        }
        if (typeof onApplied === "function") {
          onApplied({ savedProj, res, finalSegs: resolvedSegs, launchAfter });
        }
        return { savedProj, res, finalSegs: resolvedSegs };
      } finally {
        applying = false;
      }
    };

    const paintHeader = () => {
      if (!destroyed && typeof onStateChange === "function") {
        onStateChange();
      }
    };

    // Unified submit handler: empty input or Hero state -> directly run multi-chapter planning;
    // State B with non-empty text -> send to AI advisor which automatically decides tweak vs broad planning (#413)
    const handleUnifiedSubmit = () => {
      if (scanning || applying || chatBusy) return;
      const ask = String(promptInputText || "").trim();
      if (currentHeroMode || !ask) {
        void runBatchScan({ overridePrompt: ask });
      } else {
        void sendAdvisorMessage(ask);
      }
    };

    // Single co-located AI composer shared by State A (Centered Hero) & State B (Right Co-Pilot) (#413):
    // Textarea on top + compact toolbar directly below with [Chapter Span] + [Model] + ONE primary action button.
    const buildUnifiedComposer = ({ mode = "sidebar" } = {}) => {
      const isHero = mode === "hero";
      const sel = getSortedSelected();
      const rangeHint = sel.length
        ? (sel.length === 1 ? formatSegIdxLabel(sel[0]) : `${formatSegIdxLabel(sel[0])}~${formatSegIdxLabel(sel[sel.length - 1])}`)
        : "";

      const ta = el("textarea", {
        class: isHero ? "input pc-cast-hero-ta" : "input pc-cast-sidebar-ta",
        rows: isHero ? "3" : "2",
        disabled: scanning || applying,
        placeholder: isHero
          ? "可选：输入本批规划的额外要求（留空即可直接规划）。例如：韩立进七玄门后换上外门青衣；整体偏写实朴素古风…"
          : "可选：留空直接规划所选章数；输入需求由 AI 自动判断是微调还是重规划（Enter 执行）…",
      });
      ta.value = promptInputText;

      const formatPrimaryLabel = (hasText) => {
        if (!allSegs.length && effBookId) return "⏳ 读取目录…";
        if (isHero) {
          return sel.length === 1 ? "✨ 开始规划 (本章)" : `✨ 开始规划 (${sel.length}章)`;
        }
        if (hasText) return "✨ 执行";
        return sel.length === 1 ? "✨ 规划本章" : `✨ 规划 ${sel.length} 章`;
      };

      let primaryBtn = null;
      if (scanning) {
        primaryBtn = el("button", {
          type: "button",
          class: isHero ? "btn btn-danger pc-cast-hero-cta" : "btn btn-sm btn-danger",
          "data-batch-scan-cancel-btn": "1",
          onClick: () => abortActiveScan(),
        }, `⏹ 取消 (${scanElapsedSec}s)`);
      } else if (chatBusy) {
        primaryBtn = el("button", {
          type: "button",
          class: isHero ? "btn btn-danger pc-cast-hero-cta" : "btn btn-sm btn-danger",
          onClick: () => abortActiveChat(),
        }, "⏹ 停止");
      } else {
        const hasInitialText = Boolean(String(promptInputText || "").trim());
        primaryBtn = el("button", {
          type: "button",
          class: isHero ? "btn btn-primary pc-cast-hero-cta" : "btn btn-sm btn-primary",
          disabled: applying || (effBookId && (!allSegs.length || sel.length === 0) && !hasInitialText),
          title: rangeHint
            ? `留空将直接规划：${rangeHint}；输入需求时由 AI 自动判断微调或跨章规划`
            : "输入需求或选定章节后执行",
          onClick: () => { handleUnifiedSubmit(); },
        }, formatPrimaryLabel(hasInitialText));
      }

      ta.addEventListener("input", () => {
        promptInputText = ta.value;
        if (!scanning && !chatBusy && primaryBtn) {
          const hasText = Boolean(promptInputText.trim());
          primaryBtn.textContent = formatPrimaryLabel(hasText);
          primaryBtn.disabled = applying || (effBookId && (!allSegs.length || sel.length === 0) && !hasText);
        }
      });
      ta.addEventListener("keydown", (ev) => {
        if (ev.isComposing || ev.keyCode === 229) return;
        if (isHero) {
          if ((ev.ctrlKey || ev.metaKey) && ev.key === "Enter" && !scanning && !applying && sel.length > 0) {
            ev.preventDefault();
            handleUnifiedSubmit();
          }
        } else if (ev.key === "Enter" && !ev.shiftKey) {
          const hasText = Boolean(ta.value.trim());
          if (hasText || ev.ctrlKey || ev.metaKey) {
            ev.preventDefault();
            handleUnifiedSubmit();
          }
        }
      });

      const controlsLeft = el("div", { class: "pc-cast-composer-controls" });
      if (effBookId && allSegs.length) {
        const spanOpts = [1, 2, 3, 4, 5, 8, 10];
        const curCnt = spanOpts.includes(planSpanCount) ? planSpanCount : (spanOpts.includes(sel.length) ? sel.length : 0);
        const spanSel = el("select", {
          class: isHero ? "select pc-cast-composer-span" : "select select-sm pc-cast-composer-span",
          disabled: scanning || applying || chatBusy,
          title: rangeHint ? `从当前章起连续规划：${rangeHint}` : "选择连续规划章数",
        },
          ...spanOpts.map((n) => el("option", {
            value: String(n),
            selected: curCnt === n,
          }, n === 1 ? "仅本章 (1章)" : `连规 ${n} 章`)),
          (curCnt === 0 && sel.length > 0)
            ? el("option", { value: String(sel.length), selected: true }, `连规 ${sel.length} 章`)
            : null
        );
        spanSel.addEventListener("change", () => {
          const n = Number(spanSel.value);
          if (Number.isInteger(n) && n >= 1) applyPlanSpanCount(n);
        });
        controlsLeft.appendChild(spanSel);
      } else if (effBookId) {
        controlsLeft.appendChild(el("span", { class: "muted", style: { fontSize: "11.5px" } }, "⏳ 读取目录…"));
      }

      const modelPicker = createTextModelPicker(
        modRes,
        scanModelRef,
        "canvas",
        (val) => {
          scanModelRef = val;
          state.assistantModelRef = val;
          writeModelPref("canvas", "text", val);
        },
        { className: isHero ? "pc-cast-composer-model-btn" : "pc-cast-composer-model-btn is-compact" }
      );
      controlsLeft.appendChild(modelPicker.el);

      const actionsRight = el("div", { class: "pc-cast-composer-actions" });
      appendNodes(actionsRight,
        typeof runCbRef === "function" ? el("button", {
          type: "button",
          class: isHero ? "btn" : "btn btn-sm",
          disabled: scanning || applying || chatBusy || sel.length === 0,
          title: `直接按当前选定 ${sel.length} 章启动多章连跑`,
          onClick: () => {
            if (typeof onApplied === "function") {
              onApplied({ savedProj: overview?.project || null, res: null, finalSegs: sel, launchAfter: true });
            }
          },
        }, isHero ? `🚀 连跑 (${sel.length}章)` : "🚀 连跑") : null,
        primaryBtn
      );

      const bar = el("div", { class: "pc-cast-composer-bar" + (isHero ? " is-hero" : " is-sidebar") },
        controlsLeft,
        actionsRight
      );

      return el("div", { class: "pc-cast-composer" + (isHero ? " is-hero" : " is-sidebar") }, ta, bar);
    };

    const buildScanProgressCard = () => {
      const sel = getSortedSelected();
      const totalBatches = Math.max(1, scanBatchTotal);
      const pct = Math.min(96, Math.max(8, Math.round(((Math.max(0, scanBatchIndex - 1)) / totalBatches) * 92 + 8)));
      const chunkLabel = formatChapterSpan(scanCurrentChunk);
      return el("div", { class: "pc-cast-plan-drawer" },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
          el("strong", { style: { fontSize: "13.5px", color: "var(--accent)" } }, `⚡ AI 正在规划 ${formatChapterSpan(sel)} 角色、造型、道具与场景…`),
          el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
            el("span", { class: "badge badge-accent mono", "data-batch-scan-elapsed": "1" }, `第 ${Math.min(scanBatchIndex, totalBatches)}/${totalBatches} 批 · 已耗时 ${scanElapsedSec}s`),
            el("button", { type: "button", class: "btn btn-sm btn-danger", onClick: () => abortActiveScan() }, "⏹ 取消")
          )
        ),
        el("div", { class: "pc-xhs-progress-track", style: { height: "6px" } },
          el("div", { class: "pc-xhs-progress-fill", "data-batch-scan-fill": "1", style: { width: `${pct}%`, transition: "width 0.6s ease" } })
        ),
        el("div", { class: "muted", style: { fontSize: "12px", lineHeight: "1.5" }, "data-batch-scan-stage": "1" },
          `① 正在分段扫描 ${chunkLabel || formatChapterSpan(sel)}，完成后自动生成分章定妆卡片…${scanLiveStats ? ` · ${scanLiveStats}` : ""}`
        ),
        el("div", { class: "muted mono", style: { fontSize: "11px" }, "data-batch-scan-meta": "1" },
          `模型：${scanModelRef || "默认画布文本模型"} · 3 路并发拆解 + 每批 2 章滚动衔接`
        )
      );
    };

    // State A: Centered Hero Planner when the current chapter has zero planned cards (#411, #413)
    const paintHero = () => {
      if (!heroEl) return;
      clear(heroEl);
      if (!currentHeroMode) return;

      const viewSegObj = (typeof curViewScope === "number" && curViewScope >= 0)
        ? allSegs.find((s) => s.index === curViewScope)
        : null;
      const segTitle = viewSegObj?.title || (typeof curViewScope === "number" && curViewScope >= 0 ? `第 ${curViewScope + 1} 章` : (overview?.book?.title || bibleNode?.novelTitle || "当前章节"));

      const heroCard = el("div", { class: "pc-cast-hero-card" });
      appendNodes(heroCard,
        el("div", { class: "col", style: { gap: "4px" } },
          el("h3", { style: { margin: 0, fontSize: "17px", lineHeight: "1.35" } }, `📖 ${segTitle}`),
          el("p", { class: "muted", style: { margin: 0, fontSize: "12.5px", lineHeight: "1.55" } },
            "选好连规章数和模型直接开始规划即可，无需输入任何要求；如有特殊服化或画风偏好，也可在下方补充。"
          )
        )
      );

      if (scanning) {
        heroCard.appendChild(buildScanProgressCard());
      } else {
        if (lastError) {
          heroCard.appendChild(
            el("div", { class: "pc-batch-bible-warn row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px" } },
              el("span", null, `⚠️ ${lastError}`),
              el("button", { type: "button", class: "icon-btn", onClick: () => { lastError = ""; paintHero(); } }, "×")
            )
          );
        }

        const manualFooter = typeof onManualAdd === "function" ? el("div", { class: "pc-cast-hero-manual" },
          el("span", { class: "muted", style: { fontSize: "11.5px" } }, "不想用 AI？直接手动创建首个卡片："),
          el("button", { type: "button", class: "pc-link-btn", style: { fontSize: "11.5px" }, onClick: () => onManualAdd("character") }, "＋ 人物"),
          el("button", { type: "button", class: "pc-link-btn", style: { fontSize: "11.5px" }, onClick: () => onManualAdd("prop") }, "＋ 道具"),
          el("button", { type: "button", class: "pc-link-btn", style: { fontSize: "11.5px" }, onClick: () => onManualAdd("scene") }, "＋ 场景")
        ) : null;

        appendNodes(heroCard, buildUnifiedComposer({ mode: "hero" }), manualFooter);
      }

      heroEl.appendChild(heroCard);
    };

    // Builds a live snapshot from the real persisted project vault & chapters for AI Advisor context & direct patching (#410)
    const buildLivePlanSnapshot = (extraSegs = []) => {
      const proj = overview?.project || (getActiveProjectId() ? projectsById.get(getActiveProjectId()) : null);
      const vault = proj?.vault || {};
      const selSet = new Set([...getSortedSelected(), ...extraSegs].filter((x) => Number.isInteger(x) && x >= 0));
      const segs = [...selSet].sort((a, b) => a - b);
      const chapters = Array.isArray(proj?.chapters) ? proj.chapters : [];
      return {
        bookId: effBookId,
        projectId: getActiveProjectId() || proj?.id || "",
        title: overview?.book?.title || proj?.title || targetBookNode?.novelTitle || "",
        genre: proj?.genre || bibleNode?.genre || "",
        eraSpec: proj?.eraSpec || bibleNode?.eraSpec || "",
        worldSummary: proj?.worldSummary || bibleNode?.worldSummary || "",
        style: resolveCanonicalNovelStyle(bNode, dNode) || proj?.style || "",
        segmentIndices: segs,
        characters: (vault.characters || []).map((c) => ({
          id: c.id,
          name: c.name,
          aliases: c.aliases || [],
          roleTag: c.roleTag || "",
          scope: c.scope || "arc",
          baseFeatures: c.baseFeatures || "",
          appearance: c.appearance || "",
          isExisting: true,
          approved: true,
          existingLooks: JSON.parse(JSON.stringify(c.looks || [])),
          proposedLooks: [],
        })),
        props: (vault.props || []).map((p) => ({
          id: p.id,
          name: p.name,
          aliases: p.aliases || [],
          inscription: p.inscription || "",
          scope: p.scope || "arc",
          description: p.description || "",
          isExisting: true,
          approved: true,
        })),
        scenes: (vault.scenes || []).map((s) => ({
          id: s.id,
          name: s.name,
          scope: s.scope || "arc",
          description: s.description || "",
          isExisting: true,
          approved: true,
        })),
        chapterSchedules: segs.map((idx) => {
          const sg = allSegs.find((x) => x.index === idx);
          const chRec = chapters.find((c) => Number(c.segmentIndex) === idx || (c.segmentIndex == null && Number(c.seq) === idx + 1));
          return {
            segmentIndex: idx,
            chapterTitle: chRec?.title || sg?.title || `第 ${idx + 1} 章`,
            directives: JSON.parse(JSON.stringify(chRec?.lookDirectives || [])),
            propIds: [...(chRec?.activePropIds || [])],
            sceneIds: [...(chRec?.activeSceneIds || [])],
            endState: JSON.parse(JSON.stringify(chRec?.endState || {})),
          };
        }),
        continuityWarnings: [],
      };
    };

    const applyAdvisorPatchDirectly = async (patch) => {
      if (!patch) return 0;
      const patchSegs = (patch.updateDirectives || []).map((d) => Number(d.segmentIndex)).filter((x) => Number.isInteger(x) && x >= 0);
      const snapshot = buildLivePlanSnapshot(patchSegs);
      let changes = 0;
      const tempLookAlias = new Map();
      (patch.addOrUpdateLooks || []).forEach((op) => {
        const cName = String(op.characterName || "").trim();
        if (!cName && !op.characterId) return;
        let ch = (snapshot.characters || []).find((c) => (op.characterId && c.id === op.characterId) || (cName && c.name === cName));
        if (!ch) {
          ch = {
            id: op.characterId || `char_${(snapshot.characters?.length || 0) + 1}`,
            name: cName || op.characterId,
            aliases: [],
            roleTag: "角色",
            scope: "core",
            baseFeatures: "",
            appearance: op.appearance || "",
            isExisting: false,
            approved: true,
            existingLooks: [],
            proposedLooks: [],
          };
          snapshot.characters.push(ch);
        }
        ch.proposedLooks = ch.proposedLooks || [];
        const lbl = String(op.label || "").trim() || "顾问建议造型";
        let target = ch.proposedLooks.find((pl) => (op.lookId && pl.id === op.lookId) || pl.label === lbl);
        if (target) {
          if (op.appearance) target.appearance = op.appearance;
          if (op.periodTag) target.periodTag = op.periodTag;
          if (op.reason) target.reason = op.reason;
          target.approved = true;
        } else {
          const nextIdx = (ch.existingLooks?.length || 0) + ch.proposedLooks.length + (ch.isExisting ? 1 : 2);
          const newId = `look_${nextIdx}`;
          target = {
            id: newId,
            label: lbl,
            periodTag: String(op.periodTag || "").trim(),
            appearance: String(op.appearance || ch.appearance || "").trim(),
            triggerChapterIndex: Number.isInteger(Number(op.triggerChapterIndex)) ? Number(op.triggerChapterIndex) : (snapshot.segmentIndices[0] ?? 0),
            basisKind: op.basisKind === "explicit" ? "explicit" : "semantic",
            triggerQuote: String(op.triggerQuote || "").trim(),
            reason: String(op.reason || "AI 造型顾问建议").trim(),
            approved: true,
          };
          ch.proposedLooks.push(target);
        }
        if (op.lookId) tempLookAlias.set(`${ch.id}::${op.lookId}`, target.id);
        tempLookAlias.set(`${ch.id}::${lbl}`, target.id);
        changes++;
      });

      (patch.updateDirectives || []).forEach((dop) => {
        const segIdx = Number(dop.segmentIndex);
        if (!Number.isInteger(segIdx) || segIdx < 0) return;
        let cs = snapshot.chapterSchedules.find((x) => Number(x.segmentIndex) === segIdx);
        if (!cs) {
          const sg = allSegs.find((x) => x.index === segIdx);
          cs = { segmentIndex: segIdx, chapterTitle: sg?.title || `第 ${segIdx + 1} 章`, directives: [], propIds: [], sceneIds: [], endState: {} };
          snapshot.chapterSchedules.push(cs);
          snapshot.chapterSchedules.sort((a, b) => a.segmentIndex - b.segmentIndex);
        }
        const ch = (snapshot.characters || []).find((c) => (dop.characterId && c.id === dop.characterId) || (dop.characterName && c.name === dop.characterName));
        const cid = ch?.id || dop.characterId || dop.characterName || "";
        const cName = ch?.name || dop.characterName || cid;
        const mapLook = (raw) => {
          const s = String(raw || "").trim();
          if (!s) return "";
          return tempLookAlias.get(`${cid}::${s}`) || s;
        };
        const mappedLook = mapLook(dop.lookId) || mapLook(dop.lookLabel) || "look_1";
        const mappedSwitch = mapLook(dop.switchToLookId);
        cs.directives = cs.directives || [];
        const ex = cs.directives.find((d) => d.characterId === cid || d.characterName === cName);
        if (ex) {
          if (mappedLook) ex.lookId = mappedLook;
          if (dop.lookLabel) ex.lookLabel = dop.lookLabel;
          if (dop.switchToLookId !== undefined) ex.switchToLookId = mappedSwitch;
          if (dop.switchTrigger !== undefined) ex.switchTrigger = dop.switchTrigger;
          if (dop.deltaNote !== undefined) ex.deltaNote = dop.deltaNote;
          if (dop.reason) ex.reason = dop.reason;
        } else {
          cs.directives.push({
            characterId: cid,
            characterName: cName,
            lookId: mappedLook,
            lookLabel: String(dop.lookLabel || "").trim(),
            switchToLookId: mappedSwitch,
            switchTrigger: String(dop.switchTrigger || "").trim(),
            deltaNote: String(dop.deltaNote || "").trim(),
            reason: String(dop.reason || "").trim(),
          });
        }
        changes++;
      });

      if (changes > 0) {
        await persistPlanToProject(snapshot, { finalSegs: snapshot.segmentIndices, silentToast: true });
      }
      return changes;
    };

    const sendAdvisorMessage = async (promptText) => {
      const ask = String(promptText || "").trim();
      if (!ask || chatBusy) return;
      if (!effBookId) {
        chatMessages.push({ role: "user", text: ask });
        chatMessages.push({
          role: "assistant",
          text: "当前画布尚未关联小说书源，请先在画布「1. 小说导入与管理」导入或从书库选择一部小说，我就能通读章节正文并为你规划角色、道具与场景造型。",
          patch: null,
          applied: false,
        });
        promptInputText = "";
        paintChat();
        return;
      }
      const sel = getSortedSelected();
      chatMessages.push({ role: "user", text: ask });
      promptInputText = "";
      chatBusy = true;
      const ctrl = new AbortController();
      chatAbortCtrl = ctrl;
      paintChat();
      let autoPlanRequest = null;
      try {
        const hist = chatMessages
          .slice(0, -1)
          .filter((m) => m.role === "user" || m.role === "assistant")
          .slice(-6)
          .map((m) => ({ role: m.role, content: m.text }));
        const rawResp = await fetch("/api/canvas/novel/bible/batch-advise", {
          method: "POST",
          headers: {
            "Content-Type": "application/json",
            "X-Handraw-Token": getToken(),
          },
          body: JSON.stringify({
            bookId: effBookId,
            projectId: getActiveProjectId() || overview?.project?.id || "",
            segmentIndices: sel,
            plan: buildLivePlanSnapshot(),
            history: hist,
            userPrompt: ask,
            modelRef: scanModelRef,
          }),
          signal: ctrl.signal,
        });
        const rawTxt = await rawResp.text();
        let res = null;
        try { res = rawTxt ? JSON.parse(rawTxt) : null; } catch {}
        if (!rawResp.ok) {
          throw new Error(res?.error || res?.message || `AI 顾问请求失败 (HTTP ${rawResp.status})`);
        }
        if (res?.action === "plan") {
          const reqSpan = Number(res?.planSpanCount);
          if (Number.isInteger(reqSpan) && reqSpan >= 1) {
            applyPlanSpanCount(reqSpan, { silentRender: true });
          }
          chatMessages.push({
            role: "assistant",
            text: String(res?.reply || `好的，已自动为你启动 ${formatChapterSpan(getSortedSelected())} 的跨章规划…`),
            patch: null,
            applied: false,
          });
          autoPlanRequest = { overridePrompt: ask, skipEchoUserMsg: true };
        } else {
          chatMessages.push({
            role: "assistant",
            text: String(res?.reply || "已完成分析。"),
            patch: res?.patch || null,
            applied: false,
          });
        }
      } catch (e) {
        if (!ctrl.signal.aborted) {
          chatMessages.push({
            role: "assistant",
            text: `⚠️ ${e?.message || "请求失败，请稍后重试或切换文本模型"}`,
            patch: null,
            applied: false,
          });
        }
      } finally {
        if (chatAbortCtrl === ctrl) chatAbortCtrl = null;
        chatBusy = false;
        if (!destroyed) {
          if (autoPlanRequest) paintHeader();
          paintChat();
        }
      }
      if (autoPlanRequest && !destroyed) {
        void runBatchScan(autoPlanRequest);
      }
    };

    const paintChat = () => {
      clear(chatEl);
      const quickPrompts = [
        ["🔍 查漏隐性换装", "请通读这几章，站在动画视觉导演视角排查：哪些地方原文没明写换衣服，但角色身份、场合或环境已变（比如村里砍柴→进宗门/赴宴/夜探），画面不换装会很奇怪？请直接给出建议和补丁。"],
        ["👗 优化主角造型", "请帮我优化主要角色在这几章的造型区分度与静态服饰描写，并区分哪些该建独立造型、哪些只写进微状态备注。"],
        ["📌 排查跨章穿帮", "请对照前章结尾和这几章衔接点，帮我检查有没有造型或道具穿帮隐患，并给出修正方案。"],
      ];

      const logEl = el("div", { class: "pc-batch-bible-chat-log" });
      chatMessages.forEach((m) => {
        const hasPatch = Boolean(m.patch && ((m.patch.addOrUpdateLooks?.length || 0) + (m.patch.updateDirectives?.length || 0) > 0));
        const patchSummary = hasPatch
          ? [
              m.patch.addOrUpdateLooks?.length ? `${m.patch.addOrUpdateLooks.length} 套造型` : "",
              m.patch.updateDirectives?.length ? `${m.patch.updateDirectives.length} 条分章调度` : "",
            ].filter(Boolean).join(" + ")
          : "";
        logEl.appendChild(
          el("div", { class: "pc-batch-bible-msg " + (m.role === "user" ? "is-user" : "is-ai") },
            el("div", null, m.text),
            hasPatch ? el("div", { style: { marginTop: "7px", paddingTop: "6px", borderTop: "1px dashed var(--line)" } },
              el("button", {
                type: "button",
                class: "btn btn-sm " + (m.applied ? "" : "btn-primary"),
                style: { width: "100%", fontSize: "11.5px" },
                disabled: m.applied || applying,
                onClick: async () => {
                  try {
                    const cnt = await applyAdvisorPatchDirectly(m.patch);
                    m.applied = true;
                    paintAll();
                    toast(`✅ 已将顾问建议（${cnt} 项改动）直接写入左侧定妆卡片`);
                  } catch (err) {
                    toast(err?.message || "写入顾问建议失败");
                  }
                },
              }, m.applied ? "✓ 已更新到左侧卡片" : `✅ 一键应用到左侧卡片（${patchSummary}）`)
            ) : null
          )
        );
      });
      if (chatBusy) {
        logEl.appendChild(
          el("div", { class: "pc-batch-bible-msg is-ai" },
            el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px" } },
              el("span", { class: "muted" }, "⏳ AI 正在分析你的需求（自动判断微调或跨章规划）…"),
              el("button", {
                type: "button",
                class: "pc-link-btn",
                style: { fontSize: "11px", color: "var(--accent)" },
                onClick: () => abortActiveChat(),
              }, "取消")
            )
          )
        );
      }

      appendNodes(chatEl,
        el("div", { class: "pc-batch-bible-chat-head" },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
            el("strong", { style: { fontSize: "13px" } }, "✨ AI 辅助设计"),
            el("span", { class: "muted", style: { fontSize: "10.5px" } }, "自动判断微调 / 规划")
          ),
          el("div", { class: "row", style: { gap: "4px", flexWrap: "wrap" } },
            ...quickPrompts.map(([lbl, q]) => el("button", {
              type: "button",
              class: "btn btn-sm",
              disabled: chatBusy || scanning,
              style: { fontSize: "10.5px", padding: "2px 6px" },
              onClick: () => { void sendAdvisorMessage(q); },
            }, lbl))
          )
        ),
        logEl,
        el("div", { class: "pc-batch-bible-chat-foot" },
          buildUnifiedComposer({ mode: "sidebar" })
        )
      );
      requestAnimationFrame(() => {
        logEl.scrollTop = logEl.scrollHeight;
      });
    };

    const paintMain = () => {
      clear(mainEl);
      if (currentHeroMode || (!scanning && !lastError && !lastScanNotice)) {
        mainEl.hidden = true;
        return;
      }
      mainEl.hidden = false;
      if (scanning) {
        mainEl.appendChild(buildScanProgressCard());
        return;
      }
      if (lastError) {
        mainEl.appendChild(
          el("div", { class: "pc-batch-bible-warn row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px" } },
            el("span", null, `⚠️ ${lastError}`),
            el("div", { class: "row", style: { gap: "6px" } },
              el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => { void runBatchScan(); } }, "↻ 重试"),
              el("button", { type: "button", class: "btn btn-sm", onClick: () => { lastError = ""; paintMain(); } }, "关闭")
            )
          )
        );
        return;
      }

      // Compact dismissible post-scan notice bar (only shown when warnings, true-name merges, or partial errors exist #410, #411)
      if (lastScanNotice) {
        const hasWarnings = Array.isArray(lastScanNotice.warnings) && lastScanNotice.warnings.length > 0;
        const hasPromoted = Array.isArray(lastScanNotice.promotedProps) && lastScanNotice.promotedProps.length > 0;
        if (!hasWarnings && !hasPromoted && !lastScanNotice.partialErr) {
          mainEl.hidden = true;
          return;
        }
        const chSpanLbl = formatChapterSpan(lastScanNotice.chapters || []);
        const noticeCard = el("div", { class: "pc-cast-notice-bar" },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
            el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap", fontSize: "12px" } },
              el("strong", { style: { color: lastScanNotice.partialErr ? "#8a4b08" : "#216643" } },
                lastScanNotice.partialErr ? "⚠️ 部分章节已完成规划并保存" : `✅ ${chSpanLbl} 规划衔接与真名提醒`
              ),
              lastScanNotice.partialErr ? el("span", { class: "muted" }, lastScanNotice.partialErr) : null
            ),
            el("button", {
              type: "button",
              class: "icon-btn",
              title: "收起提示",
              onClick: () => {
                lastScanNotice = null;
                paintMain();
              },
            }, "×")
          )
        );
        if (hasPromoted) {
          noticeCard.appendChild(
            el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", fontSize: "11.5px", paddingTop: "4px", borderTop: "1px dashed var(--line)" } },
              el("strong", { style: { color: "var(--accent)" } }, "🔗 真名道具自动归并："),
              ...lastScanNotice.promotedProps.map((pr) => el("span", { class: "badge badge-accent" }, `${pr.replacedOldName} → ${pr.name}`))
            )
          );
        }
        if (hasWarnings) {
          lastScanNotice.warnings.forEach((w) => {
            noticeCard.appendChild(
              el("div", { class: "pc-batch-bible-warn", style: { padding: "5px 8px", fontSize: "11.5px" } },
                el("strong", null, `⚠️ 衔接提醒（${formatPlanChapterHeading(w.segmentIndex ?? 0, w.chapterTitle)}${w.characterName ? ` · ${w.characterName}` : ""}）：`),
                w.issue,
                w.suggestion ? ` 👉 ${w.suggestion}` : ""
              )
            );
          });
        }
        mainEl.appendChild(noticeCard);
      }
    };

    const paintAll = ({ heroMode } = {}) => {
      if (destroyed) return;
      if (typeof heroMode === "boolean") {
        currentHeroMode = heroMode;
      }
      paintHero();
      paintMain();
      if (!currentHeroMode) {
        paintChat();
      }
    };

    const syncContext = ({ overview: nextOv = null, allSegs: nextSegs = [], activeSegIdx: nextActive = -1, viewScope: nextScope = "current" } = {}) => {
      overview = nextOv;
      allSegs = Array.isArray(nextSegs) ? nextSegs : [];
      activeSegIdx = nextActive;
      curViewScope = nextScope;
      if (allSegs.length) {
        if (!userCustomizedSegs || !selectedSet.size) {
          selectedSet = new Set(computeDefaultSegments());
        } else {
          selectedSet = new Set([...selectedSet].filter((x) => x >= 0 && x < allSegs.length));
          if (!selectedSet.size) {
            userCustomizedSegs = false;
            selectedSet = new Set(computeDefaultSegments());
          }
        }
      }
      paintAll();
    };

    return {
      syncContext,
      paintAll,
      getSelectedSet: () => new Set(selectedSet),
      getSelectedCount: () => selectedSet.size,
      getPlanSpanCount: () => planSpanCount,
      setPlanSpanCount: (n) => applyPlanSpanCount(n),
      setCustomSegments: (segs, nextRunCb = null) => {
        if (typeof nextRunCb === "function") runCbRef = nextRunCb;
        const clean = (Array.isArray(segs) ? segs : []).map((x) => Number(x)).filter((x) => Number.isInteger(x) && x >= 0);
        if (clean.length) {
          userCustomizedSegs = true;
          planSpanCount = clean.length;
          selectedSet = new Set(clean);
          paintAll();
        }
      },
      triggerScan: () => runBatchScan(),
      hasPendingPlan: () => false,
      destroy: () => {
        destroyed = true;
        abortActiveScan({ silent: true });
        abortActiveChat({ silent: true });
        if (heroEl) clear(heroEl);
        clear(mainEl);
        clear(chatEl);
      },
    };
  }

  // Unified entrypoint: delegates directly to the 3-in-1 Character & Casting Workbench (#386)
  async function openMultiChapterBiblePlanModal({
    bookNode = null,
    bookId = "",
    segmentIndices = [],
    onAppliedAndRun = null,
  } = {}) {
    const { bkNode, sNode, bNode } = getGraphNovelNodes();
    const effBookId = String(bookId || bookNode?.bookId || bkNode?.bookId || sNode?.bookId || "").trim();
    if (!effBookId) {
      toast("请先在「1. 小说导入与管理」导入或选择一部小说");
      return;
    }
    openBibleReviewStudio(bNode, {
      bookNode: bookNode || bkNode || null,
      bookId: effBookId,
      segmentIndices,
      onAppliedAndRun,
    });
  }

  async function openMultiChapterAutopilotModal(refNode = null, { onStarted = null } = {}) {
    const { bkNode, sNode, bNode, dNode } = getGraphNovelNodes();
    const effBookId = String(refNode?.bookId || bkNode?.bookId || sNode?.bookId || "").trim();
    if (!effBookId) {
      toast("请先在「1. 小说导入与管理」导入或选择一部小说");
      return;
    }
    let overview = null;
    try {
      overview = await api("GET", `/api/canvas/novel/series-overview?bookId=${encodeURIComponent(effBookId)}&projectId=${encodeURIComponent(getActiveProjectId())}`);
    } catch (e) {
      toast(e?.message || "读取小说章节目录失败");
      return;
    }
    const segs = Array.isArray(overview?.book?.segments) ? overview.book.segments : [];
    if (!segs.length) {
      toast("当前小说暂无可切分的章节目录");
      return;
    }

    // Default start = first unproduced chapter (#398)
    const firstUnadapted = segs.find((sg) => !sg.produced && !sg.adapted)?.index ?? 0;
    let startIdx = firstUnadapted;
    let endIdx = Math.min(segs.length - 1, startIdx + 2); // default 3 chapters batch!

    const startSel = el("select", { class: "select", style: { flex: "1" } },
      ...segs.map((sg) => el("option", {
        value: String(sg.index),
        selected: sg.index === startIdx,
      }, `${sg.title}${sg.hasVideo ? " ✓已出片" : (sg.produced || sg.adapted ? " · ✓已制作" : (sg.decomposed ? " · 📝已拆解" : ""))}`))
    );
    const endSel = el("select", { class: "select", style: { flex: "1" } },
      ...segs.map((sg) => el("option", {
        value: String(sg.index),
        selected: sg.index === endIdx,
      }, `${sg.title}${sg.hasVideo ? " ✓已出片" : (sg.produced || sg.adapted ? " · ✓已制作" : (sg.decomposed ? " · 📝已拆解" : ""))}`))
    );
    const countBadge = el("span", { class: "badge badge-accent mono" }, "");
    const syncRangeSummary = () => {
      startIdx = Number(startSel.value);
      endIdx = Number(endSel.value);
      if (endIdx < startIdx) {
        endIdx = startIdx;
        endSel.value = String(endIdx);
      }
      countBadge.textContent = `共连续制作 ${endIdx - startIdx + 1} 章`;
    };
    startSel.addEventListener("change", () => {
      if (Number(endSel.value) < Number(startSel.value)) {
        endSel.value = startSel.value;
      }
      syncRangeSummary();
    });
    endSel.addEventListener("change", syncRangeSummary);
    syncRangeSummary();

    const charRefChk = el("input", { type: "checkbox", checked: true });
    const voiceChk = el("input", { type: "checkbox", checked: true });
    const forceRemakeChk = el("input", { type: "checkbox", checked: false });

    const curStyle = resolveCanonicalNovelStyle(bNode, dNode) || overview?.project?.style || "";
    const body = el("div", { class: "col", style: { gap: "12px", minWidth: "min(560px, 92vw)" } },
      el("div", { class: "pc-novel-pacing-note" },
        `🤖 AI 全自动托管模式（放弃中间人工逐章确认）：AI 将按所选章节顺序自动拆解剧情、复用老角色锁脸与既有配音、为新角色补齐定妆与声线、绘制全套漫剧分镜，并直接合成 60fps 无抖动有声视频。跑完后你只需在「剧集检阅台」连播验收！`
      ),
      el("div", { class: "card col", style: { gap: "10px", padding: "12px", background: "var(--paper)" } },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", flexWrap: "wrap", gap: "8px" } },
          el("strong", { style: { fontSize: "13px" } }, `📚 《${overview?.title || "当前小说"}》章节范围选择`),
          countBadge
        ),
        el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
          el("span", { class: "muted", style: { fontSize: "12px", flexShrink: "0" } }, "起始章："),
          startSel
        ),
        el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
          el("span", { class: "muted", style: { fontSize: "12px", flexShrink: "0" } }, "结束章："),
          endSel
        ),
        curStyle ? el("div", { class: "muted mono", style: { fontSize: "11.5px" } }, `🎨 统一画风：${curStyle}（自动继承全书总库已锁定人物造型与声线）`) : null
      ),
      el("div", { class: "col", style: { gap: "8px" } },
        el("label", { class: "pc-comic-param-chk", style: { fontSize: "12.5px" } },
          charRefChk,
          el("span", null, "新登场核心角色自动补齐三视图定妆基准图（老角色直接沿用已锁长相）")
        ),
        el("label", { class: "pc-comic-param-chk", style: { fontSize: "12.5px" } },
          voiceChk,
          el("span", null, "新登场角色由 AI 自动匹配年龄/性格声线（100% 保留你已设定的角色与旁白声线）")
        ),
        el("label", { class: "pc-comic-param-chk", style: { fontSize: "12.5px" } },
          forceRemakeChk,
          el("span", null, "允许重新制作已完成章节（默认自动跳过已制作章节；若所选全已做则直接加载历史画布）")
        )
      )
    );

    const proofreadFirstBtn = el("button", {
      type: "button",
      class: "btn btn-primary",
      onClick: () => {
        const rangeSegs = [];
        for (let i = startIdx; i <= endIdx; i++) rangeSegs.push(i);
        closeModal();
        void openMultiChapterProofreadModal({
          bookId: effBookId,
          segmentIndices: rangeSegs,
          onConfirmRun: async (finalSegs) => {
            try {
              const res = await startNovelMultiChapterAutopilot({
                bookId: effBookId,
                segmentIndices: finalSegs,
                segmentStart: finalSegs[0],
                segmentEnd: finalSegs[finalSegs.length - 1],
                style: curStyle,
                autoCharacterRefs: charRefChk.checked,
                autoDesignVoices: voiceChk.checked,
                forceRemake: forceRemakeChk.checked,
                openTheater: false,
              });
              if (typeof onStarted === "function") onStarted(res);
            } catch (e) {
              toast(e?.message || "启动多章全自动托管失败");
            }
          },
        });
      },
    }, "📋 校对原文并启动");

    const launchBtn = el("button", {
      type: "button",
      class: "btn",
      onClick: async () => {
        launchBtn.disabled = true;
        launchBtn.textContent = "⏳ 正在启动…";
        try {
          closeModal();
          const res = await startNovelMultiChapterAutopilot({
            bookId: effBookId,
            segmentStart: startIdx,
            segmentEnd: endIdx,
            style: curStyle,
            autoCharacterRefs: charRefChk.checked,
            autoDesignVoices: voiceChk.checked,
            forceRemake: forceRemakeChk.checked,
            openTheater: false,
          });
          if (typeof onStarted === "function") onStarted(res);
        } catch (e) {
          toast(e?.message || "启动多章全自动托管失败");
        }
      },
    }, "⚡ 跳过校对直接启动");

    showModal("🤖 多章 AI 全自动托管直出视频", body, [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
      launchBtn,
      proofreadFirstBtn,
    ]);
  }

  function openSeriesRenameModal({
    bookId = "",
    projectId = "",
    chapterId = "",
    segmentIndex = -1,
    oldChapterLabel = "",
    chapterTitle = "",
    batchId = "",
    topicId = "",
    episodeTitle = "",
    canvasId = "",
    canvasName = "",
    onlyCanvas = false,
    onSaved = null,
  } = {}) {
    const chIn = !onlyCanvas ? el("input", {
      class: "input",
      type: "text",
      value: chapterTitle || oldChapterLabel || "",
      placeholder: "例如：第二章 七玄门测试",
    }) : null;
    const epIn = (!onlyCanvas && batchId && topicId) ? el("input", {
      class: "input",
      type: "text",
      value: episodeTitle || "",
      placeholder: "例如：韩立爬上炼骨崖",
    }) : null;
    const cvIn = (onlyCanvas && canvasId) ? el("input", {
      class: "input",
      type: "text",
      value: canvasName || "",
      placeholder: "例如：凡人修仙传 · 第二章精修版",
    }) : null;

    const body = el("div", { class: "col", style: { gap: "10px", minWidth: "min(440px, 88vw)" } },
      chIn ? el("label", { class: "pc-xhs-field" },
        el("span", null, "📑 章节名称（同步更新全书章节目录、连载台账、分集归属与画布选段）"),
        chIn
      ) : null,
      epIn ? el("label", { class: "pc-xhs-field" },
        el("span", null, "🎬 本集剧集标题"),
        epIn
      ) : null,
      cvIn ? el("label", { class: "pc-xhs-field" },
        el("span", null, "🗺 画布名称"),
        cvIn
      ) : null
    );

    let dlgRef = null;
    const saveBtn = el("button", {
      type: "button",
      class: "btn btn-primary",
      onClick: async () => {
        const nextCh = chIn ? chIn.value.trim() : "";
        const nextEp = epIn ? epIn.value.trim() : "";
        const nextCv = cvIn ? cvIn.value.trim() : "";
        if (!nextCh && !nextEp && !nextCv) {
          toast("名称不能为空");
          return;
        }
        saveBtn.disabled = true;
        saveBtn.textContent = "⏳ 保存中…";
        try {
          await api("POST", "/api/canvas/novel/series-rename", {
            bookId,
            projectId: projectId || getActiveProjectId(),
            chapterId,
            segmentIndex: Number.isFinite(Number(segmentIndex)) ? Number(segmentIndex) : -1,
            oldChapterLabel,
            chapterTitle: nextCh,
            batchId,
            topicId,
            episodeTitle: nextEp,
            canvasId,
            canvasName: nextCv,
          });
          if (bookId) {
            bookSegmentsById.delete(bookId);
            void ensureBookSegmentsCached(bookId).then(() => renderWorkspace());
          }
          const effPid = projectId || getActiveProjectId();
          if (effPid) {
            void loadProjectDetail(effPid, { force: true }).then(() => renderWorkspace());
          }
          if (batchId && xhsBatch?.refreshBatchDetail) {
            void xhsBatch.refreshBatchDetail(batchId, true).then(() => renderWorkspace());
          }
          const { bkNode, sNode } = getGraphNovelNodes();
          if (nextCh) {
            const matchSeg = Number.isFinite(Number(segmentIndex)) && Number(segmentIndex) >= 0
              && Number(bkNode?.sliceSegmentStart ?? sNode?.sliceSegmentStart ?? -2) === Number(segmentIndex);
            const matchLbl = oldChapterLabel && (
              String(bkNode?.sliceLabel || "").startsWith(oldChapterLabel)
              || String(sNode?.sliceLabel || "").startsWith(oldChapterLabel)
            );
            if (matchSeg || matchLbl) {
              const replacePrefix = (lbl) => {
                const raw = String(lbl || "");
                const idxP = raw.indexOf("（");
                return idxP >= 0 ? `${nextCh}${raw.slice(idxP)}` : nextCh;
              };
              if (bkNode) bkNode.sliceLabel = replacePrefix(bkNode.sliceLabel);
              if (sNode) {
                sNode.sliceLabel = replacePrefix(sNode.sliceLabel);
                (sNode.episodes || []).forEach((ep) => {
                  if (!ep.sourceLabel || ep.sourceLabel === oldChapterLabel) ep.sourceLabel = nextCh;
                });
              }
              recordEdit(false);
            }
          }
          if (nextCv && canvasId && canvasId === state.docId) {
            state.name = nextCv;
            recordEdit(false);
          }
          renderWorkspace();
          dlgRef?._closeSelf?.();
          inkFeedback("已保存名称", { tone: "seal" });
          if (typeof onSaved === "function") await onSaved({ chapterTitle: nextCh, episodeTitle: nextEp, canvasName: nextCv });
        } catch (e) {
          toast(e?.message || "重命名失败");
          saveBtn.disabled = false;
          saveBtn.textContent = "保存修改";
        }
      },
    }, "保存修改");

    dlgRef = showStackedModal(onlyCanvas ? "✏️ 修改画布名称" : "✏️ 修改章节 / 剧集名称", body, [
      el("button", { type: "button", class: "btn", onClick: () => dlgRef?._closeSelf?.() }, "取消"),
      saveBtn,
    ]);
  }

  function openSeriesDeleteConfirmModal({
    scope = "episode", // "episode" | "chapter" | "canvas"
    displayTitle = "",
    bookId = "",
    projectId = "",
    chapterId = "",
    segmentIndex = -1,
    batchId = "",
    topicId = "",
    canvasId = "",
    canvasName = "",
    onDeleted = null,
  } = {}) {
    const canAlsoDeleteCanvas = Boolean(scope !== "canvas" && canvasId && canvasId !== state.docId);
    const delCanvasChk = canAlsoDeleteCanvas ? el("input", { type: "checkbox", checked: false }) : null;
    const alsoDelBatchesChk = scope === "canvas" ? el("input", { type: "checkbox", checked: true }) : null;

    const descText = scope === "canvas"
      ? `确定要删除画布「${displayTitle || canvasName || canvasId}」吗？适合清理同一章重复创建的冗余画布。`
      : (scope === "chapter"
          ? `确定要清理「${displayTitle}」已生成的漫剧批次、分集与 MP4 成片记录吗？（原著书源文本不会丢失，可随时重做本章）`
          : `确定要从检阅台删除剧集「${displayTitle}」及其已压制的 MP4 视频吗？`);

    const body = el("div", { class: "col", style: { gap: "10px", minWidth: "min(440px, 88vw)" } },
      el("p", { style: { margin: 0, fontSize: "13px", lineHeight: "1.6", color: "var(--ink)" } }, descText),
      canAlsoDeleteCanvas ? el("label", { class: "pc-comic-param-chk", style: { fontSize: "12.5px" } },
        delCanvasChk,
        el("span", null, `同时删除关联的独立画布「${canvasName || canvasId}」（若这是做重复的章节画布建议勾选）`)
      ) : null,
      alsoDelBatchesChk ? el("label", { class: "pc-comic-param-chk", style: { fontSize: "12.5px" } },
        alsoDelBatchesChk,
        el("span", null, "同时清理该重复画布产出的漫剧分集与 MP4 成片，从检阅台彻底移除")
      ) : null
    );

    let dlgRef = null;
    const confirmBtn = el("button", {
      type: "button",
      class: "btn btn-primary",
      style: { background: "var(--err, #c43e2f)", borderColor: "var(--err, #c43e2f)" },
      onClick: async () => {
        confirmBtn.disabled = true;
        confirmBtn.textContent = "⏳ 正在清理…";
        try {
          await api("POST", "/api/canvas/novel/series-delete", {
            scope,
            bookId,
            projectId: projectId || getActiveProjectId(),
            chapterId,
            segmentIndex: Number.isFinite(Number(segmentIndex)) ? Number(segmentIndex) : -1,
            batchId,
            topicId,
            canvasId,
            deleteCanvas: scope === "canvas" ? true : Boolean(delCanvasChk?.checked),
            deleteBatch: scope === "canvas" ? Boolean(alsoDelBatchesChk?.checked) : true,
          });
          const effPid = projectId || getActiveProjectId();
          if (effPid) {
            void loadProjectDetail(effPid, { force: true }).then(() => renderWorkspace());
          }
          const { dNode, sNode } = getGraphNovelNodes();
          if (dNode?.batchId && dNode.batchId === batchId) {
            if (scope !== "episode") {
              dNode.batchId = "";
              state.activeBatchId = "";
            } else if (xhsBatch?.refreshBatchDetail) {
              const refreshed = await xhsBatch.refreshBatchDetail(batchId, true);
              if (!refreshed?.batch) {
                dNode.batchId = "";
                state.activeBatchId = "";
              }
            }
          }
          if (scope === "episode" && topicId && Array.isArray(sNode?.episodes)) {
            const pos = sNode.episodes.findIndex((e) => e.id === topicId);
            if (pos >= 0 && dNode?.batchId === batchId) {
              sNode.episodes.splice(pos, 1);
            }
          }
          renderWorkspace();
          dlgRef?._closeSelf?.();
          pulseAnchor(null, "muted");
          if (typeof onDeleted === "function") await onDeleted();
        } catch (e) {
          toast(e?.message || "删除失败");
          confirmBtn.disabled = false;
          confirmBtn.textContent = "确认删除";
        }
      },
    }, "确认删除");

    dlgRef = showStackedModal("🗑 删除重复剧集 / 章节画布", body, [
      el("button", { type: "button", class: "btn", onClick: () => dlgRef?._closeSelf?.() }, "取消"),
      confirmBtn,
    ]);
  }

  let activeSeriesTheater = null;
  async function openNovelSeriesTheaterModal({ initialBatchId = "", initialTopicId = "" } = {}) {
    if (activeSeriesTheater && typeof activeSeriesTheater.close === "function") {
      activeSeriesTheater.close();
    }
    const { bkNode, sNode, bNode } = getGraphNovelNodes();
    const qBookId = String(bkNode?.bookId || sNode?.bookId || "").trim();
    const qProjId = getActiveProjectId();
    const qTitle = String(bkNode?.novelTitle || sNode?.novelTitle || bNode?.novelTitle || state.name || "")
      .replace(/·.*$/, "")
      .trim();

    let data = null;
    try {
      const qs = new URLSearchParams();
      if (qBookId) qs.set("bookId", qBookId);
      if (qProjId) qs.set("projectId", qProjId);
      if (qTitle) qs.set("title", qTitle);
      data = await api("GET", `/api/canvas/novel/series-overview?${qs.toString()}`);
    } catch (e) {
      toast(e?.message || "读取小说剧集总览失败");
      return;
    }

    let railTab = "playlist"; // "playlist" | "chapters"
    let autoPlayNext = true;
    let selectedKey = "";
    let renderingEpisodeKey = "";
    let closed = false;
    let refreshTimer = null;

    const pickInitialKey = (eps) => {
      if (!eps.length) return "";
      if (initialBatchId && initialTopicId) {
        const hit = eps.find((e) => e.batchId === initialBatchId && e.topicId === initialTopicId);
        if (hit) return `${hit.batchId}::${hit.topicId}`;
      }
      const firstWithVideo = eps.find((e) => e.videoPath);
      if (firstWithVideo) return `${firstWithVideo.batchId}::${firstWithVideo.topicId}`;
      return `${eps[0].batchId}::${eps[0].topicId}`;
    };
    selectedKey = pickInitialKey(data?.episodes || []);

    const overlay = el("div", {
      class: "xhs-studio-overlay",
      role: "dialog",
      "aria-modal": "true",
      "aria-label": "小说漫剧剧集总览与成片检阅台",
    });
    const headerEl = el("header", { class: "xhs-studio-header" });
    const railTopEl = el("div", { class: "pc-series-theater-rail-top" });
    const railListEl = el("div", { class: "pc-series-theater-list" });
    const stageEl = el("main", { class: "pc-series-theater-stage" });

    overlay.append(
      headerEl,
      el("div", { class: "pc-series-theater-body" },
        el("aside", { class: "pc-series-theater-rail" }, railTopEl, railListEl),
        stageEl
      )
    );
    document.body.appendChild(overlay);

    const closeTheater = () => {
      if (closed) return;
      closed = true;
      if (refreshTimer) clearInterval(refreshTimer);
      window.removeEventListener("keydown", onKeyDown, true);
      overlay.remove();
      if (activeSeriesTheater?.close === closeTheater) activeSeriesTheater = null;
    };
    const onKeyDown = (ev) => {
      if (ev.key === "Escape") {
        if (document.querySelector("dialog[open]")) return;
        ev.stopPropagation();
        closeTheater();
      }
    };
    window.addEventListener("keydown", onKeyDown, true);

    const fetchFreshOverview = async ({ preserveVideoPlayback = true } = {}) => {
      if (closed) return;
      const vidEl = stageEl.querySelector("video");
      const isPlayingNow = Boolean(preserveVideoPlayback && vidEl && !vidEl.paused && !vidEl.ended);
      try {
        const qs = new URLSearchParams();
        if (data?.bookId || qBookId) qs.set("bookId", data?.bookId || qBookId);
        if (data?.projectId || qProjId) qs.set("projectId", data?.projectId || qProjId);
        if (qTitle) qs.set("title", qTitle);
        const next = await api("GET", `/api/canvas/novel/series-overview?${qs.toString()}`);
        if (closed) return;
        data = next;
        if (!selectedKey && data?.episodes?.length) {
          selectedKey = pickInitialKey(data.episodes);
        }
        paintHeader();
        paintRail();
        if (!isPlayingNow) {
          paintStage({ autoPlay: false });
        }
      } catch {
        // ignore transient refresh failure
      }
    };

    const paintHeader = () => {
      clear(headerEl);
      const st = data?.stats || {};
      const ap = data?.activeAutopilot || null;
      const bookChTotal = Number(st.totalBookChapters || 0);
      const adaptedCnt = Number(st.adaptedChapterCount || 0);
      const totalEps = Number(st.totalEpisodes || 0);
      const videoCnt = Number(st.renderedVideoCount || 0);

      const leftGroup = el("div", { class: "xhs-studio-head-left" },
        el("button", { type: "button", class: "btn btn-sm", onClick: closeTheater }, "← 返回画布"),
        el("strong", { class: "xhs-studio-title" }, `🎬 《${data?.title || "小说漫剧"}》剧集总览与成片检阅台`),
        el("span", { class: "badge badge-accent mono" },
          bookChTotal > 0 ? `📖 已做 ${adaptedCnt} / 原著 ${bookChTotal} 章` : `📖 已做 ${adaptedCnt} 章`
        ),
        el("span", { class: "badge badge-ok mono" }, `🎞️ 成片 ${videoCnt} / ${totalEps} 集`),
        ap?.running
          ? el("span", { class: "badge badge-accent mono" },
              `🤖 AI 全托管运行中${ap.remainingChapters > 0 ? `（剩余 ${ap.remainingChapters} 章）` : ""} · ${ap.autopilotStage || "正在绘制与压制视频…"}`
            )
          : null
      );

      const rightGroup = el("div", { class: "xhs-studio-head-right" },
        ap?.running ? el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: async () => {
            if (ap.id) {
              await api("POST", "/api/canvas/novel/autopilot/stop", {
                projectId: data?.projectId || qProjId,
                bookId: data?.bookId || qBookId,
                mode: "pause_takeover",
              });
            } else if (ap.batchId) {
              await api("POST", `/api/canvas/batch/${encodeURIComponent(ap.batchId)}/pause`, { reason: "用户手动暂停多章托管，可随时抽检或继续" });
            }
            pulseAnchor(null, "muted");
            await fetchFreshOverview({ preserveVideoPlayback: true });
          },
        }, "⏸ 暂停 AI 托管") : null,
        ap?.batchId && !ap.running && String(ap.status || "").startsWith("paused") ? el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          onClick: async () => {
            await api("POST", `/api/canvas/batch/${encodeURIComponent(ap.batchId)}/resume`, {});
            pulseAnchor();
            await fetchFreshOverview({ preserveVideoPlayback: true });
          },
        }, "▶ 继续 AI 托管") : null,
        (data?.bookId || qBookId) ? el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          onClick: () => {
            void openMultiChapterAutopilotModal({ bookId: data?.bookId || qBookId }, {
              onStarted: () => { void fetchFreshOverview({ preserveVideoPlayback: false }); },
            });
          },
        }, "🤖 多章 AI 全托管出片") : null,
        st.videoOutputDir ? el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => revealWorkPath({ path: st.videoOutputDir, create: true }),
        }, "📂 打开成片目录") : null,
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => { void fetchFreshOverview({ preserveVideoPlayback: false }); },
        }, "🔄 刷新")
      );
      headerEl.append(leftGroup, rightGroup);
    };

    const paintRail = () => {
      clear(railTopEl);
      clear(railListEl);
      const eps = Array.isArray(data?.episodes) ? data.episodes : [];
      const segs = Array.isArray(data?.book?.segments) ? data.book.segments : [];
      const canvases = Array.isArray(data?.canvases) ? data.canvases : [];

      const tabBar = el("div", { class: "xhs-studio-layout-seg", role: "tablist" },
        el("button", {
          type: "button",
          class: "pc-xhs-gate-chip" + (railTab === "playlist" ? " is-active" : ""),
          onClick: () => { railTab = "playlist"; paintRail(); },
        }, `🎞️ 视频与分集 (${eps.length})`),
        (segs.length || canvases.length) ? el("button", {
          type: "button",
          class: "pc-xhs-gate-chip" + (railTab === "chapters" ? " is-active" : ""),
          onClick: () => { railTab = "chapters"; paintRail(); },
        }, `📑 章节与画布 (${segs.length || canvases.length})`) : null
      );

      const autoChk = el("input", { type: "checkbox", checked: autoPlayNext });
      autoChk.addEventListener("change", () => { autoPlayNext = autoChk.checked; });
      const autoRow = railTab === "playlist"
        ? el("label", { class: "pc-comic-param-chk", style: { fontSize: "12px" } },
            autoChk,
            el("span", null, "🔁 当前视频播完自动连播下一部成片")
          )
        : el("span", { class: "muted", style: { fontSize: "11.5px" } }, "支持修改章节名、清理重复制作的章节或删除多余画布");
      railTopEl.append(tabBar, autoRow);

      if (railTab === "chapters") {
        if (canvases.length > 0) {
          railListEl.appendChild(el("div", {
            class: "muted",
            style: { fontSize: "11.5px", fontWeight: "700", padding: "2px 4px" },
          }, `🗺 本书关联画布 (${canvases.length}) — 可直接删除重复画布`));
          canvases.forEach((cv) => {
            const isCurDoc = cv.id === state.docId;
            railListEl.appendChild(el("div", { class: "pc-series-ep-item", style: { cursor: "default" } },
              el("div", { class: "col", style: { gap: "3px", flex: "1", minWidth: "0" } },
                el("div", { class: "row", style: { gap: "5px", alignItems: "center", flexWrap: "wrap" } },
                  el("strong", { style: { fontSize: "12.5px", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" } }, cv.name || "未命名画布"),
                  isCurDoc ? el("span", { class: "badge badge-accent pc-novel-mini-badge" }, "● 当前打开") : null
                ),
                cv.chapterLabel ? el("span", { class: "muted", style: { fontSize: "11px" } }, `选段：${cv.chapterLabel}`) : null
              ),
              el("div", { class: "row", style: { gap: "4px", alignItems: "center", flexShrink: "0" } },
                (!isCurDoc && typeof openCanvasById === "function") ? el("button", {
                  type: "button",
                  class: "btn btn-sm",
                  onClick: async () => {
                    closeTheater();
                    await openCanvasById(cv.id);
                  },
                }, "打开") : null,
                el("button", {
                  type: "button",
                  class: "pc-series-mini-act",
                  title: "修改画布名称",
                  onClick: () => {
                    openSeriesRenameModal({
                      bookId: data?.bookId || qBookId,
                      projectId: data?.projectId || qProjId,
                      canvasId: cv.id,
                      canvasName: cv.name || "",
                      onlyCanvas: true,
                      onSaved: () => fetchFreshOverview({ preserveVideoPlayback: true }),
                    });
                  },
                }, "✏️"),
                (!isCurDoc || (canvases.length > 1 && typeof openCanvasById === "function")) ? el("button", {
                  type: "button",
                  class: "pc-series-mini-act is-danger",
                  title: isCurDoc ? "删除当前打开的重复画布并自动切到另一张画布" : "删除此重复画布及其关联的重复分集/视频",
                  onClick: () => {
                    const fallbackCanvas = isCurDoc ? canvases.find((c) => c.id !== cv.id) : null;
                    openSeriesDeleteConfirmModal({
                      scope: "canvas",
                      displayTitle: cv.name || cv.id,
                      bookId: data?.bookId || qBookId,
                      projectId: data?.projectId || qProjId,
                      batchId: cv.batchId || "",
                      canvasId: cv.id,
                      canvasName: cv.name || "",
                      onDeleted: async () => {
                        if (fallbackCanvas?.id && typeof openCanvasById === "function") {
                          await openCanvasById(fallbackCanvas.id);
                        }
                        await fetchFreshOverview({ preserveVideoPlayback: false });
                      },
                    });
                  },
                }, "🗑") : null
              )
            ));
          });
        }

        if (segs.length > 0) {
          railListEl.appendChild(el("div", {
            class: "muted",
            style: { fontSize: "11.5px", fontWeight: "700", padding: "6px 4px 2px" },
          }, `📑 原著章节目录 (${segs.length})`));
        }

        segs.forEach((sg) => {
          const chTitle = sg.title || `第 ${sg.index + 1} 章`;
          railListEl.appendChild(el("div", { class: "pc-series-ep-item", style: { cursor: "default" } },
            el("div", { class: "col", style: { gap: "3px", flex: "1", minWidth: "0" } },
              el("div", { class: "row", style: { gap: "5px", alignItems: "center", flexWrap: "wrap" } },
                el("strong", { style: { fontSize: "12.5px" } }, chTitle),
                sg.hasVideo
                  ? el("span", { class: "badge badge-ok pc-novel-mini-badge" }, "✓ 已出成片")
                  : ((sg.produced || sg.adapted)
                      ? el("span", { class: "badge badge-accent pc-novel-mini-badge" }, `🎨 已做 ${sg.episodeCount || 1} 集`)
                      : (sg.decomposed
                          ? el("span", { class: "badge pc-novel-mini-badge" }, `📝 已拆解 ${sg.decomposedEpisodeCount || sg.episodeCount || 1} 集`)
                          : el("span", { class: "badge pc-novel-mini-badge", style: { opacity: "0.65" } }, "○ 未制作")))
              ),
              el("span", { class: "muted mono", style: { fontSize: "11px" } }, `${sg.runeCount || 0} 字`)
            ),
            el("div", { class: "row", style: { gap: "4px", alignItems: "center", flexShrink: "0" } },
              el("button", {
                type: "button",
                class: "pc-series-mini-act",
                title: "修改此章名称",
                onClick: () => {
                  openSeriesRenameModal({
                    bookId: data?.bookId || qBookId,
                    projectId: data?.projectId || qProjId,
                    chapterId: sg.chapterId || "",
                    segmentIndex: sg.index,
                    oldChapterLabel: chTitle,
                    chapterTitle: chTitle,
                    canvasId: sg.canvasId || "",
                    onSaved: () => fetchFreshOverview({ preserveVideoPlayback: true }),
                  });
                },
              }, "✏️"),
              (sg.adapted || sg.hasVideo) ? el("button", {
                type: "button",
                class: "pc-series-mini-act is-danger",
                title: "清理本章已生成的批次与视频（保留原著章节，可重做）",
                onClick: () => {
                  openSeriesDeleteConfirmModal({
                    scope: "chapter",
                    displayTitle: chTitle,
                    bookId: data?.bookId || qBookId,
                    projectId: data?.projectId || qProjId,
                    chapterId: sg.chapterId || "",
                    segmentIndex: sg.index,
                    canvasId: sg.canvasId || "",
                    canvasName: chTitle,
                    onDeleted: () => fetchFreshOverview({ preserveVideoPlayback: false }),
                  });
                },
              }, "🗑") : null,
              sg.canvasId && typeof openCanvasById === "function"
                ? el("div", { class: "row", style: { gap: "4px" } },
                    el("button", {
                      type: "button",
                      class: "btn btn-sm btn-primary",
                      title: "默认加载本章已制作的历史画布 (#398)",
                      onClick: async () => {
                        closeTheater();
                        await openCanvasById(sg.canvasId);
                      },
                    }, "📂 历史画布"),
                    el("button", {
                      type: "button",
                      class: "btn btn-sm",
                      title: "显式要求重新制作本章（保留全书老角色定妆与配音）(#398)",
                      onClick: () => {
                        void startNovelMultiChapterAutopilot({
                          bookId: data?.bookId || qBookId,
                          segmentStart: sg.index,
                          segmentEnd: sg.index,
                          forceRemake: true,
                          openTheater: false,
                        }).then(() => fetchFreshOverview({ preserveVideoPlayback: false }));
                      },
                    }, "🔄 重做")
                  )
                : el("button", {
                    type: "button",
                    class: "btn btn-sm",
                    title: "单独启动此章 AI 全自动出片（自动复用已存拆解分集）",
                    onClick: () => {
                      void startNovelMultiChapterAutopilot({
                        bookId: data?.bookId || qBookId,
                        segmentStart: sg.index,
                        segmentEnd: sg.index,
                        openTheater: false,
                      }).then(() => fetchFreshOverview({ preserveVideoPlayback: false }));
                    },
                  }, "🚀 出片")
            )
          ));
        });
        return;
      }

      if (!eps.length) {
        railListEl.appendChild(el("div", { class: "muted", style: { padding: "24px 12px", textAlign: "center", lineHeight: "1.6", fontSize: "12.5px" } },
          "本书暂未生成分集或视频。可点击右上角「🤖 多章 AI 全托管出片」一次选择多章自动生成全套视频！"
        ));
        return;
      }

      eps.forEach((ep, idx) => {
        const key = `${ep.batchId}::${ep.topicId}`;
        const isAct = key === selectedKey;
        const thumb = ep.coverPath
          ? el("img", { class: "pc-series-ep-thumb", src: localImg(ep.coverPath, 140), alt: "" })
          : el("span", { class: "pc-series-ep-thumb" }, ep.videoPath ? "🎞️" : "🎨");
        let badge;
        if (ep.videoPath) {
          badge = el("span", { class: "badge badge-ok pc-novel-mini-badge" }, `✓ 成片 ${ep.videoDurationSec ? `${ep.videoDurationSec}s` : ""}`.trim());
        } else if (renderingEpisodeKey === key || ["planning", "tts", "rendering"].includes(ep.videoStatus)) {
          badge = el("span", { class: "badge badge-accent pc-novel-mini-badge" }, "⏳ 合成视频中");
        } else if (ep.doneSlideCount > 0) {
          badge = el("span", { class: "badge badge-warn pc-novel-mini-badge" }, `🎨 ${ep.doneSlideCount} 图待成片`);
        } else {
          badge = el("span", { class: "badge pc-novel-mini-badge" }, ep.status === "running" || ep.status === "generating" ? "⚡ 绘制漫图中" : "排队待绘");
        }

        railListEl.appendChild(el("div", { class: "pc-series-ep-row-wrap" },
          el("button", {
            type: "button",
            class: "pc-series-ep-item" + (isAct ? " is-active" : ""),
            onClick: () => {
              selectedKey = key;
              paintRail();
              paintStage({ autoPlay: true });
            },
          },
            thumb,
            el("div", { class: "col", style: { gap: "3px", flex: "1", minWidth: "0" } },
              el("div", { class: "row", style: { gap: "5px", alignItems: "center", flexWrap: "wrap" } },
                el("span", { class: "badge mono pc-novel-mini-badge" }, `#${idx + 1}`),
                ep.chapterLabel ? el("span", { class: "muted", style: { fontSize: "11px", fontWeight: "600" } }, ep.chapterLabel) : null,
                badge
              ),
              el("strong", { style: { fontSize: "12.5px", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" } }, ep.topic || `第 ${idx + 1} 集`),
              ep.canvasName ? el("span", { class: "muted", style: { fontSize: "10.5px", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" } }, `🗺 ${ep.canvasName}`) : null
            )
          ),
          el("div", { class: "pc-series-ep-side-acts" },
            el("button", {
              type: "button",
              class: "pc-series-mini-act",
              title: "修改所属章节名称或本集标题 (#366)",
              onClick: (ev) => {
                ev.stopPropagation();
                openSeriesRenameModal({
                  bookId: data?.bookId || qBookId,
                  projectId: data?.projectId || qProjId,
                  segmentIndex: ep.segmentIndex,
                  oldChapterLabel: ep.chapterLabel || "",
                  chapterTitle: ep.chapterLabel || "",
                  batchId: ep.batchId,
                  topicId: ep.topicId,
                  episodeTitle: ep.topic || "",
                  canvasId: ep.canvasId || "",
                  onSaved: () => fetchFreshOverview({ preserveVideoPlayback: true }),
                });
              },
            }, "✏️"),
            el("button", {
              type: "button",
              class: "pc-series-mini-act is-danger",
              title: "从检阅台删除此重复分集/成片（可选同时删除关联重复画布）(#366)",
              onClick: (ev) => {
                ev.stopPropagation();
                openSeriesDeleteConfirmModal({
                  scope: "episode",
                  displayTitle: `${ep.chapterLabel ? ep.chapterLabel + " · " : ""}${ep.topic || `第 ${idx + 1} 集`}`,
                  bookId: data?.bookId || qBookId,
                  projectId: data?.projectId || qProjId,
                  segmentIndex: ep.segmentIndex,
                  batchId: ep.batchId,
                  topicId: ep.topicId,
                  canvasId: ep.canvasId || "",
                  canvasName: ep.canvasName || "",
                  onDeleted: () => {
                    if (selectedKey === key) selectedKey = "";
                    return fetchFreshOverview({ preserveVideoPlayback: false });
                  },
                });
              },
            }, "🗑")
          )
        ));
      });
    };

    const paintStage = ({ autoPlay = false } = {}) => {
      clear(stageEl);
      const eps = Array.isArray(data?.episodes) ? data.episodes : [];
      const curIdx = eps.findIndex((e) => `${e.batchId}::${e.topicId}` === selectedKey);
      const curEp = curIdx >= 0 ? eps[curIdx] : eps[0] || null;
      if (!curEp) {
        stageEl.appendChild(el("div", { class: "card col", style: { padding: "28px", alignItems: "center", gap: "12px", maxWidth: "460px", textAlign: "center" } },
          el("strong", { style: { fontSize: "16px" } }, "🎬 尚无待检阅成片"),
          el("span", { class: "muted", style: { lineHeight: "1.6", fontSize: "13px" } },
            "点击右上角「🤖 多章 AI 全托管出片」，选择你要制作的连续章节，AI 会自动完成拆解、定妆、配音、分镜出图与 60fps MP4 压制，完成后在此连续播放检阅。"
          ),
          (data?.bookId || qBookId) ? el("button", {
            type: "button",
            class: "btn btn-primary",
            onClick: () => {
              void openMultiChapterAutopilotModal({ bookId: data?.bookId || qBookId }, {
                onStarted: () => { void fetchFreshOverview({ preserveVideoPlayback: false }); },
              });
            },
          }, "🚀 选择多章交给 AI 全自动制作") : null
        ));
        return;
      }

      const prevVideoEp = curIdx > 0 ? eps.slice(0, curIdx).reverse().find((e) => e.videoPath) : null;
      const nextVideoEp = curIdx >= 0 ? eps.slice(curIdx + 1).find((e) => e.videoPath) : null;

      const titleBar = el("div", { class: "col", style: { alignItems: "center", gap: "4px", textAlign: "center", maxWidth: "620px" } },
        el("div", { class: "row", style: { gap: "6px", alignItems: "center", justifyContent: "center", flexWrap: "wrap" } },
          curEp.chapterLabel ? el("span", { class: "badge badge-accent" }, curEp.chapterLabel) : null,
          el("strong", { style: { fontSize: "15px", color: "var(--ink)" } }, curEp.topic || "未命名剧集")
        ),
        curEp.openingHook ? el("span", { class: "muted", style: { fontSize: "12px" } }, curEp.openingHook) : null
      );

      let playerNode;
      if (curEp.videoPath) {
        const vSrc = localImg(curEp.videoPath) + `&_t=${encodeURIComponent(curEp.updatedAt || Date.now())}`;
        const videoEl = el("video", {
          class: "pc-series-theater-video",
          src: vSrc,
          controls: true,
          autoplay: Boolean(autoPlay),
          preload: "metadata",
        });
        videoEl.addEventListener("ended", () => {
          if (autoPlayNext && nextVideoEp) {
            selectedKey = `${nextVideoEp.batchId}::${nextVideoEp.topicId}`;
            paintRail();
            paintStage({ autoPlay: true });
          }
        });
        playerNode = videoEl;
      } else {
        const curKey = `${curEp.batchId}::${curEp.topicId}`;
        const isSynthNow = renderingEpisodeKey === curKey || ["planning", "tts", "rendering"].includes(curEp.videoStatus);
        playerNode = el("div", {
          class: "card col",
          style: { width: "min(100%, 380px)", padding: "24px 20px", alignItems: "center", textAlign: "center", gap: "12px" },
        },
          curEp.coverPath ? el("img", {
            src: localImg(curEp.coverPath, 480),
            alt: "",
            style: { width: "180px", borderRadius: "10px", objectFit: "cover", border: "1px solid var(--line)" },
          }) : null,
          el("strong", { style: { fontSize: "14px" } },
            isSynthNow
              ? "🎞️ 正在为此集生成多角色配音与 60fps MP4 视频…"
              : (curEp.doneSlideCount > 0 ? `🎨 本集已完成 ${curEp.doneSlideCount} 张漫剧图，尚未压制 MP4` : "⚡ 本集正在后台排队拆解与绘制漫剧分镜…")
          ),
          curEp.videoError ? el("span", { style: { fontSize: "12px", color: "var(--err)" } }, curEp.videoError) : null,
          (curEp.doneSlideCount > 0 && !isSynthNow) ? el("button", {
            type: "button",
            class: "btn btn-primary",
            onClick: async () => {
              renderingEpisodeKey = curKey;
              paintRail();
              paintStage({ autoPlay: false });
              try {
                await api("POST", "/api/canvas/novel/video/render", {
                  batchId: curEp.batchId,
                  topicId: curEp.topicId,
                });
                toast("✓ 本集 MP4 视频压制完成！");
              } catch (e) {
                toast(e?.message || "合成此集视频失败");
              } finally {
                renderingEpisodeKey = "";
                await fetchFreshOverview({ preserveVideoPlayback: false });
                paintStage({ autoPlay: true });
              }
            },
          }, "⚡ 立即合成此集 MP4 视频") : null
        );
      }

      const controlsBar = el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap", justifyContent: "center" } },
        el("button", {
          type: "button",
          class: "btn btn-sm",
          disabled: !prevVideoEp,
          onClick: () => {
            if (!prevVideoEp) return;
            selectedKey = `${prevVideoEp.batchId}::${prevVideoEp.topicId}`;
            paintRail();
            paintStage({ autoPlay: true });
          },
        }, "⏮ 上一部成片"),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          disabled: !nextVideoEp,
          onClick: () => {
            if (!nextVideoEp) return;
            selectedKey = `${nextVideoEp.batchId}::${nextVideoEp.topicId}`;
            paintRail();
            paintStage({ autoPlay: true });
          },
        }, "下一部成片 ⏭"),
        curEp.videoPath ? el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => revealWorkPath({ path: curEp.videoPath }),
        }, "📂 定位 MP4 文件") : null,
        curEp.videoPath ? el("button", {
          type: "button",
          class: "btn btn-sm",
          title: "按最新声线与无抖动渲染引擎重新压制本集 MP4",
          onClick: async () => {
            const curKey = `${curEp.batchId}::${curEp.topicId}`;
            renderingEpisodeKey = curKey;
            paintRail();
            paintStage({ autoPlay: false });
            try {
              await api("POST", "/api/canvas/novel/video/render", {
                batchId: curEp.batchId,
                topicId: curEp.topicId,
              });
              toast("✓ 已重新合成此集无抖动 60fps MP4！");
            } catch (e) {
              toast(e?.message || "重出此集视频失败");
            } finally {
              renderingEpisodeKey = "";
              await fetchFreshOverview({ preserveVideoPlayback: false });
              paintStage({ autoPlay: true });
            }
          },
        }, "↻ 重新合成此集视频") : null,
        (curEp.canvasId && curEp.canvasId !== state.docId && typeof openCanvasById === "function") ? el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: async () => {
            closeTheater();
            await openCanvasById(curEp.canvasId);
          },
        }, "🗺 跳转此章画布精修") : null,
        el("button", {
          type: "button",
          class: "btn btn-sm",
          title: "修改所属章节名称或本集标题",
          onClick: () => {
            openSeriesRenameModal({
              bookId: data?.bookId || qBookId,
              projectId: data?.projectId || qProjId,
              segmentIndex: curEp.segmentIndex,
              oldChapterLabel: curEp.chapterLabel || "",
              chapterTitle: curEp.chapterLabel || "",
              batchId: curEp.batchId,
              topicId: curEp.topicId,
              episodeTitle: curEp.topic || "",
              canvasId: curEp.canvasId || "",
              onSaved: () => fetchFreshOverview({ preserveVideoPlayback: true }),
            });
          },
        }, "✏️ 改名"),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          style: { color: "var(--err, #c43e2f)" },
          title: "删除此集或清理重复制作的章节画布",
          onClick: () => {
            openSeriesDeleteConfirmModal({
              scope: "episode",
              displayTitle: `${curEp.chapterLabel ? curEp.chapterLabel + " · " : ""}${curEp.topic || "当前剧集"}`,
              bookId: data?.bookId || qBookId,
              projectId: data?.projectId || qProjId,
              segmentIndex: curEp.segmentIndex,
              batchId: curEp.batchId,
              topicId: curEp.topicId,
              canvasId: curEp.canvasId || "",
              canvasName: curEp.canvasName || "",
              onDeleted: () => {
                selectedKey = "";
                return fetchFreshOverview({ preserveVideoPlayback: false });
              },
            });
          },
        }, "🗑 删除本集")
      );

      stageEl.append(titleBar, playerNode, controlsBar);
    };

    paintHeader();
    paintRail();
    paintStage({ autoPlay: false });

    refreshTimer = setInterval(() => {
      if (data?.activeAutopilot?.running || renderingEpisodeKey || (data?.stats?.renderingVideoCount || 0) > 0) {
        void fetchFreshOverview({ preserveVideoPlayback: true });
      }
    }, 3500);

    activeSeriesTheater = { close: closeTheater, refresh: fetchFreshOverview };
  }

  function syncPipelineStepperBar(barEl, { hidden = false } = {}) {
    if (!barEl) return;
    const nodes = state.graph?.nodes || [];
    const bkNode = nodes.find((n) => n.type === "novel_book") || null;
    const srcNode = nodes.find((n) => n.type === "novel_source") || null;
    const bibNode = nodes.find((n) => n.type === "novel_bible") || null;
    const dirNode = nodes.find((n) => n.type === "novel_director") || null;
    const vidNode = nodes.find((n) => n.type === "novel_video") || null;

    const isNovelFlow = Boolean(srcNode || bibNode || dirNode);
    if (hidden || !isNovelFlow) {
      barEl.classList.add("hidden");
      clear(barEl);
      return;
    }
    barEl.classList.remove("hidden");
    clear(barEl);

    const hasText = Boolean(String(srcNode?.novelText || "").trim() || bkNode?.bookId);
    const epCnt = Array.isArray(srcNode?.episodes) ? srcNode.episodes.filter((e) => e.enabled !== false).length : 0;
    const charCnt = Array.isArray(bibNode?.characters) ? bibNode.characters.length : 0;
    const lockedRefs = bibNode ? countBibleLockedRefs(bibNode) : 0;
    const batchLive = dirNode?.batchId ? xhsBatch?.getBatchDetail?.(dirNode.batchId) : null;
    const batchItems = (batchLive?.batch?.items || []).filter((it) => it.enabled !== false);
    const doneComicCnt = batchItems.filter((it) => it.status === "done" ||
      (it.status === "partial" && (srcNode?.sourceMode !== "script" || (batchLive.stats?.totalImages > 0 &&
        batchLive.stats.doneImages >= batchLive.stats.totalImages)))).length;
    const doneVidCnt = batchItems.filter((it) => it.videoPath).length;

    const steps = srcNode?.sourceMode === "script" && !bkNode ? [
      { node: srcNode, done: hasText && epCnt > 0, label: "① 改写稿", tip: "查看本集文稿并调整漫画页数" },
      bibNode && { node: bibNode, done: lockedRefs > 0, label: "② 画风与角色", tip: "检查本章造型和音色，回放已保存的试听" },
      dirNode && { node: dirNode, done: doneComicCnt > 0,
        label: doneComicCnt ? "③ 漫画成图" : batchLive?.batch?.status === "paused_plan_review" ? "③ 审核分镜" : "③ 分镜与出图",
        tip: "规划分镜、审核并出图" },
      vidNode && { node: vidNode, done: doneVidCnt > 0, label: "④ 漫剧视频合成", tip: "配音、合成有声视频或查看成片" },
    ].filter(Boolean) : [
      bkNode || srcNode ? {
        node: bkNode || srcNode,
        done: hasText,
        label: hasText ? "① 选书选章 ✓" : "① 选书选章",
        tip: "第 1 步：导入小说并选择本章原文（点击定位节点）",
      } : null,
      srcNode ? {
        node: srcNode,
        done: epCnt > 0,
        label: epCnt > 0 ? `② 拆解分集 (${epCnt}集) ✓` : "② AI 拆解分集",
        tip: "第 2 步：点击「✨ AI 拆解设定与分集」提取分集大纲与人物设定",
      } : null,
      bibNode ? {
        node: bibNode,
        done: charCnt > 0 && lockedRefs > 0,
        softDone: charCnt > 0,
        label: lockedRefs > 0 ? `③ 定妆与配声 (${lockedRefs}图) ✓` : (charCnt > 0 ? `③ 定妆与配声 (${charCnt}角色)` : "③ 定妆与配声"),
        tip: "第 3 步：生成人物/场景定妆基准图锁脸，并设置旁白与角色声线",
      } : null,
      dirNode ? {
        node: dirNode,
        done: doneComicCnt > 0,
        label: doneComicCnt > 0 ? `④ 漫画分镜 (${doneComicCnt}集) ✓` : "④ 生成漫画分镜",
        tip: "第 4 步：规划分镜脚本并生成整集漫画推文图片",
      } : null,
      vidNode ? {
        node: vidNode,
        done: doneVidCnt > 0,
        label: doneVidCnt > 0 ? `⑤ 有声漫 MP4 (${doneVidCnt}集) ✓` : "⑤ 合成有声漫 MP4",
        tip: "第 5 步：用火山多角色广播剧 + 动作拟音 + AI 配乐合成 60fps 竖屏 MP4",
      } : null,
    ].filter(Boolean);

    // Multi-chapter loop / queue visual indicator at the front of the top stepper bar (#369)
    const apActiveTop = isAutopilotActiveForCurrentGraph();
    const selMultiTop = bkNode?.runMode === "multi" && Array.isArray(bkNode.selectedSegments) ? bkNode.selectedSegments : [];
    if (apActiveTop) {
      const doneCnt = Array.isArray(activeAutopilotSession?.completedSegments) ? activeAutopilotSession.completedSegments.length : 0;
      const totCnt = Array.isArray(activeAutopilotSession?.queue) ? activeAutopilotSession.queue.length : 1;
      const curLbl = activeAutopilotSession?.currentChapterLabel || `第${Math.min(totCnt, doneCnt + 1)}章`;
      barEl.appendChild(el("button", {
        type: "button",
        class: "pc-novel-step-pill is-executing",
        title: activeAutopilotSession?.stage || "多章自动连跑执行中（点击定位首节点）",
        onClick: () => { if (bkNode?.id && typeof focusNodeInViewport === "function") focusNodeInViewport(bkNode.id); },
      }, `🔁 连跑 ${Math.min(totCnt, doneCnt + 1)}/${totCnt}章 · ${curLbl}`));
      barEl.appendChild(el("span", { class: "pc-novel-step-arrow", "aria-hidden": "true" }, "｜"));
    } else if (selMultiTop.length >= 2) {
      barEl.appendChild(el("button", {
        type: "button",
        class: "pc-novel-step-pill is-loop",
        title: "首节点已勾选多章节连跑队列（点击定位「小说导入与管理」节点查看或启动）",
        onClick: () => { if (bkNode?.id && typeof focusNodeInViewport === "function") focusNodeInViewport(bkNode.id); },
      }, `🔁 多章队列 (${selMultiTop.length}章)`));
      barEl.appendChild(el("span", { class: "pc-novel-step-arrow", "aria-hidden": "true" }, "｜"));
    }

    // Highlight the earliest actionable incomplete step for clear beginner guidance
    let nextIdx = steps.findIndex((s) => !s.done);
    if (nextIdx === -1) nextIdx = steps.length - 1;

    steps.forEach((st, idx) => {
      if (idx > 0) {
        barEl.appendChild(el("span", { class: "pc-novel-step-arrow", "aria-hidden": "true" }, "→"));
      }
      const stExec = getNodeExecutionState(st.node);
      const isExec = stExec?.status === "executing";
      const isNext = idx === nextIdx && !st.done && !isExec;
      barEl.appendChild(el("button", {
        type: "button",
        class: "pc-novel-step-pill" + (isExec ? " is-executing" : (st.done ? " is-done" : (isNext ? " is-next" : ""))),
        title: stExec?.stage || st.tip,
        onClick: () => {
          if (st.node?.id && typeof focusNodeInViewport === "function") {
            focusNodeInViewport(st.node.id);
          }
        },
      }, isExec && stExec?.badge ? `${st.label.replace(/ ✓$/, "")} · ${stExec.badge}` : st.label));
    });

    const stepBookId = String(bkNode?.bookId || srcNode?.bookId || "").trim();
    if (stepBookId) {
      barEl.appendChild(el("span", { class: "pc-novel-step-arrow", "aria-hidden": "true" }, "｜"));
      barEl.appendChild(el("button", {
        type: "button",
        class: "pc-novel-step-pill",
        title: "打开三合一「角色与定妆工作台」：按章节/全部卡片查看设定、默认 AI 规划 3 章（仅出本章定妆图）、右侧常驻 AI 服化造型顾问 (#386)",
        onClick: () => {
          void openMultiChapterBiblePlanModal({
            bookNode: bkNode,
            bookId: stepBookId,
            segmentIndices: bkNode?.runMode === "multi" && Array.isArray(bkNode?.selectedSegments) ? bkNode.selectedSegments : [],
          });
        },
      }, "🎭 角色与定妆工作台"));
    }
  }

  function isAutopilotActiveForCurrentGraph() {
    if (!activeAutopilotSession?.running) return false;
    const { bkNode, sNode } = getGraphNovelNodes();
    const curBookId = String(bkNode?.bookId || sNode?.bookId || "").trim();
    const curPid = getActiveProjectId();
    if (activeAutopilotSession.bookId && curBookId) {
      return activeAutopilotSession.bookId === curBookId;
    }
    if (activeAutopilotSession.projectId && curPid) {
      return activeAutopilotSession.projectId === curPid;
    }
    return true;
  }

  function getNodeExecutionState(node) {
    if (!node) return null;
    const apActive = isAutopilotActiveForCurrentGraph();
    const apPhase = apActive ? String(activeAutopilotSession?.phase || "") : "";
    const apStage = apActive ? String(activeAutopilotSession?.stage || "") : "";

    if (node.type === "novel_book") {
      if (importingBookIds.has(node.id)) {
        return { status: "executing", badge: "⚡ 索引中", stage: "正在建立全书章节目录索引…", pct: 0 };
      }
      if (apActive && apPhase === "slicing") {
        return { status: "executing", badge: "⚡ 切章中", stage: apStage || "正在切入下一章…", pct: 0 };
      }
      if (apActive) {
        const doneCnt = Array.isArray(activeAutopilotSession?.completedSegments) ? activeAutopilotSession.completedSegments.length : 0;
        const totCnt = Array.isArray(activeAutopilotSession?.queue) ? activeAutopilotSession.queue.length : 1;
        return { status: "done", badge: `🤖 连跑 ${Math.min(totCnt, doneCnt + 1)}/${totCnt} 章`, stage: apStage };
      }
      if (node.bookId) {
        const selMulti = node.runMode === "multi" && Array.isArray(node.selectedSegments) ? node.selectedSegments : [];
        if (selMulti.length >= 2) {
          return { status: "done", badge: `🔁 已选 ${selMulti.length} 章` };
        }
        return { status: "done", badge: "✓ 已选章" };
      }
      return null;
    }

    if (node.type === "novel_source") {
      if (analyzingIds.has(node.id) || (apActive && apPhase === "analyzing")) {
        return { status: "executing", badge: "⚡ 拆解中", stage: apStage || "AI 正在拆解本章分集与人物设定…", pct: 0 };
      }
      const enCnt = Array.isArray(node.episodes) ? node.episodes.filter((e) => e.enabled !== false).length : 0;
      const bNode = findConnectedNode(node.id, "novel_bible")
        || (state.graph?.nodes || []).find((n) => n.type === "novel_bible");
      if (isNovelSourceStale(node, bNode)) {
        return { status: "warn", badge: "🟡 已过期" };
      }
      if (enCnt > 0) {
        return { status: "done", badge: `✓ ${enCnt} 集` };
      }
      return { status: "idle", badge: "⚪ 待拆解" };
    }

    if (node.type === "novel_bible") {
      let inFlight = 0;
      for (const j of assetJobs.values()) {
        if (j.nodeId === node.id && (isJobInFlightStatus(j.status) || j.status === "batch_waiting")) {
          inFlight++;
        }
      }
      if (inFlight > 0 || (apActive && apPhase === "casting")) {
        let pct = 0;
        let badge = inFlight > 0 ? `🎨 定妆中(${inFlight})` : "🎨 定妆配声";
        if (batchSession.active && batchSession.nodeId === node.id && batchSession.total > 0) {
          pct = Math.round((batchSession.completed / batchSession.total) * 100);
          badge = `🎨 定妆 ${batchSession.completed}/${batchSession.total}`;
        } else if (apActive && apPhase === "casting" && Number(activeAutopilotSession?.castingTotal || 0) > 0) {
          const cDone = Number(activeAutopilotSession.castingDone || 0);
          const cTot = Number(activeAutopilotSession.castingTotal || 0);
          pct = Math.round((cDone / cTot) * 100);
          badge = `🎨 定妆 ${cDone}/${cTot}`;
        }
        return {
          status: "executing",
          badge,
          stage: apStage || "正在并行生成人物三视图、道具与场景定妆图…",
          pct,
        };
      }
      const locked = countBibleLockedRefs(node);
      const totalAssets = (node.characters?.length || 0) + (node.props?.length || 0) + (node.scenes?.length || 0);
      if (totalAssets > 0 && locked >= totalAssets) {
        return { status: "done", badge: `✓ ${locked} 锁图` };
      }
      if (totalAssets > 0) {
        return { status: "warn", badge: `🟡 待锁图 ${totalAssets - locked}` };
      }
      return { status: "idle", badge: "⚪ 待拆解" };
    }

    if (node.type === "novel_director") {
      const live = node.batchId ? xhsBatch?.getBatchDetail?.(node.batchId) : null;
      const batch = live?.batch || null;
      const stats = live?.stats || null;
      const vidBusy = node.batchId ? novelVideo.getBatchVideoBusyState(node.batchId) : null;
      const batchInVidSynth = Boolean(
        batch?.status === "running"
        && (
          String(batch.autopilotStage || "").includes("MP4")
          || (batch.items || []).some((it) => ["planning", "tts", "rendering"].includes(it.videoStatus))
        )
      );
      if (
        (batch?.status === "running" && !vidBusy && !batchInVidSynth && apPhase !== "rendering_video")
        || (apActive && apPhase === "generating" && !vidBusy && !batchInVidSynth)
      ) {
        const pct = stats?.totalImages > 0
          ? Math.round(((stats.doneImages || 0) / stats.totalImages) * 100)
          : 0;
        return {
          status: "executing",
          badge: stats?.totalImages > 0 ? `🎬 出图 ${stats.doneImages || 0}/${stats.totalImages}` : "🎬 排镜出图",
          stage: batch?.autopilotStage || apStage || "正在规划分镜并绘制漫剧画面…",
          pct,
        };
      }
      if (stats && ((stats.doneImages || 0) > 0 || (stats.done || 0) > 0)) {
        return { status: "done", badge: `✓ ${stats.doneImages || 0} 图` };
      }
      return null;
    }

    if (node.type === "novel_video") {
      const dNode = findConnectedNode(node.id, "novel_director")
        || (state.graph?.nodes || []).find((n) => n.type === "novel_director");
      const batchId = dNode?.batchId || "";
      const vidBusy = batchId ? novelVideo.getBatchVideoBusyState(batchId) : null;
      const live = batchId ? xhsBatch?.getBatchDetail?.(batchId) : null;
      const batch = live?.batch || null;
      const items = (batch?.items || []).filter((it) => it.enabled !== false);
      const batchInVidSynth = Boolean(batch?.status === "running" && String(batch.autopilotStage || "").includes("MP4"));
      if (vidBusy || batchInVidSynth || (apActive && apPhase === "rendering_video")) {
        const pct = Number(vidBusy?.pct || 0);
        return {
          status: "executing",
          badge: vidBusy?.stopping ? "停止中" : pct > 0 ? `合成 ${pct}%` : "合成视频",
          stage: vidBusy?.stage || batch?.autopilotStage || apStage || "正在合成多角色配音与 60fps MP4 视频…",
          pct,
        };
      }
      const doneVidCnt = items.filter((it) => it.videoPath).length;
      if (doneVidCnt > 0) {
        return { status: "done", badge: `✓ ${doneVidCnt} 成片` };
      }
      return null;
    }

    return null;
  }

  function getEdgeFlowBadge(edge) {
    if (!edge) return null;
    const nodes = state.graph?.nodes || [];
    const fromNode = nodes.find((n) => n.id === edge.from);
    const toNode = nodes.find((n) => n.id === edge.to);
    if (!fromNode || !toNode) return null;
    const apActive = isAutopilotActiveForCurrentGraph();
    const bkNode = nodes.find((n) => n.type === "novel_book") || null;
    const selMulti = bkNode?.runMode === "multi" && Array.isArray(bkNode.selectedSegments) ? bkNode.selectedSegments : [];

    if (fromNode.type === "novel_book") {
      if (apActive) {
        const doneCnt = Array.isArray(activeAutopilotSession?.completedSegments) ? activeAutopilotSession.completedSegments.length : 0;
        const totCnt = Array.isArray(activeAutopilotSession?.queue) ? activeAutopilotSession.queue.length : 1;
        return { isBatch: true, isRunning: true, label: `🔁 连跑 ${Math.min(totCnt, doneCnt + 1)}/${totCnt} 章` };
      }
      if (selMulti.length >= 2) {
        return { isBatch: true, isRunning: false, label: `🔁 ${selMulti.length} 章队列` };
      }
    }
    if (fromNode.type === "novel_director" && toNode.type === "novel_video") {
      if (apActive) {
        return { isBatch: true, isRunning: activeAutopilotSession?.phase === "rendering_video", label: "🎞️ 逐章成片" };
      }
      if (selMulti.length >= 2) {
        return { isBatch: true, isRunning: false, label: `🎞️ 连跑 ${selMulti.length} 章成片` };
      }
    }
    return null;
  }

  function diagnoseNovelNodes() {
    const out = [];
    const nodes = state.graph?.nodes || [];
    const sNode = nodes.find((n) => n.type === "novel_source") || null;
    const bNode = nodes.find((n) => n.type === "novel_bible") || null;
    const dNode = nodes.find((n) => n.type === "novel_director") || null;
    const vNode = nodes.find((n) => n.type === "novel_video") || null;
    const focus = (id) => { if (id && typeof focusNodeInViewport === "function") focusNodeInViewport(id); };

    if (sNode) {
      const hasText = Boolean(String(sNode.novelText || "").trim() || sNode.bookId);
      const enCnt = (sNode.episodes || []).filter((e) => e.enabled !== false).length;
      if (!hasText) {
        out.push({
          severity: "error",
          nodeId: sNode.id,
          title: "「本章原文与分集」缺少原文",
          detail: "请粘贴小说正文或导入 .txt/.md 书源后再拆解。",
          fixLabel: "去粘贴",
          fix: () => focus(sNode.id),
        });
      } else if (isNovelSourceStale(sNode, bNode)) {
        out.push({
          severity: "warn",
          nodeId: sNode.id,
          title: "原文已修改，当前分集与设定已过期",
          detail: "请重新拆解原文，确保分集大纲与角色设定与最新正文一致。",
          fixLabel: "立即重新拆解",
          fix: () => { clearDemoOrMarkStaleOnTextChange(sNode); void runNovelAnalyze(sNode); },
        });
      } else if (enCnt === 0) {
        out.push({
          severity: "warn",
          nodeId: sNode.id,
          title: "「本章原文与分集」尚未拆解",
          detail: "需先拆解出分集大纲与登场角色后才能出漫剧。",
          fixLabel: "立即 AI 拆解",
          fix: () => { void runNovelAnalyze(sNode); },
        });
      }
    }

    if (bNode) {
      const cCnt = bNode.characters?.length || 0;
      const allEntries = collectAllBibleEntries(bNode);
      const unlocked = allEntries.filter(({ item }) => item && !(item.refSpecs?.[0]?.path || item.refSpecs?.[0]?.localPath));
      if (cCnt === 0 && sNode && !sNode.allowNoCharacters && (String(sNode.novelText || "").trim() || sNode.bookId)) {
        out.push({
          severity: "error",
          nodeId: bNode.id,
          title: "「角色与场景设定」尚未拆解出角色",
          detail: "缺少角色定妆可能导致人物串脸；可从上游拆解或手动添加。",
          fixLabel: "从上游拆解",
          fix: () => { void runNovelAnalyze(sNode); },
        });
      } else if (unlocked.length > 0) {
        out.push({
          severity: "warn",
          nodeId: bNode.id,
          title: `尚有 ${unlocked.length} 项定妆图未锁图`,
          detail: "建议先并行生成三视图/道具/场景定妆图以保证画面一致。",
          fixLabel: `一键生成 (${unlocked.length})`,
          fix: () => { void triggerBatchAssetSheets(bNode, unlocked); },
        });
      }
    }

    if (vNode && dNode && sNode?.sourceMode !== "script") {
      const live = dNode.batchId ? xhsBatch?.getBatchDetail?.(dNode.batchId) : null;
      const doneImgs = live?.stats?.doneImages || 0;
      if (doneImgs === 0) {
        out.push({
          severity: "warn",
          nodeId: vNode.id,
          title: "「漫剧视频合成」尚无上游成图",
          detail: "请先在导演台完成分镜出图后再合成视频。",
          fixLabel: "定位导演台",
          fix: () => focus(dNode.id),
        });
      }
    }
    return out;
  }

  return {
    renderNovelBookNodeBody,
    renderNovelSourceNodeBody,
    renderNovelBibleNodeBody,
    renderNovelDirectorNodeBody,
    disposeVideo: novelVideo.dispose,
    renderNovelVideoNodeBody: novelVideo.renderNovelVideoNodeBody,
    openNovelVideoStudioModal: (...args) => novelVideo.openNovelVideoStudioModal(...args),
    openBibleReviewStudio,
    closeBibleStudio,
    openNovelProjectModal,
    openNovelBookManagerModal,
    openNovelSeriesTheaterModal,
    openMultiChapterAutopilotModal,
    openMultiChapterProofreadModal,
    openMultiChapterBiblePlanModal,
    startNovelMultiChapterAutopilot,
    syncHeaderProjectSlot,
    syncPipelineStepperBar,
    syncBookPipelineDownstream,
    getNodeExecutionState,
    getEdgeFlowBadge,
    ensureUpstreamBibleAssetsReady,
    ensureNovelPipelineReadyForDirector,
    runNovelAnalyze,
    diagnoseNovelNodes,
    handleJobSSE,
    handleAutopilotSSE,
  };
}
