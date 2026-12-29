import { api, clear, closeModal, copyText, el, getToken, inkFeedback, localImg, pulseAnchor, showModal, toast } from "../api.js";
import { replaceInlineMath, renderMathHTML } from "../math-render.js";
import { createTextModelPicker, openSharedSkillPickerModal } from "../skills-ui.js";

const STORAGE_KEY = "handraw-article-typeset-v1";
const CUSTOM_THEMES_KEY = "handraw-article-typeset-custom-themes-v1";
const AI_HTML_CACHE_KEY = "handraw-article-typeset-ai-html-v1";
const AI_HTML_CACHE_MAX_ENTRIES = 20;

function readAiHtmlCacheMap() {
  try {
    const raw = JSON.parse(localStorage.getItem(AI_HTML_CACHE_KEY) || "null");
    if (raw && typeof raw === "object" && !Array.isArray(raw)) return raw;
  } catch {}
  return {};
}

function writeAiHtmlCacheMap(cacheMap) {
  const entries = Object.entries(cacheMap || {})
    .filter(([, v]) => v && typeof v === "object" && typeof v.templateHtml === "string" && v.templateHtml.trim())
    .sort((a, b) => (Number(b[1]?.updatedAt) || 0) - (Number(a[1]?.updatedAt) || 0))
    .slice(0, AI_HTML_CACHE_MAX_ENTRIES);
  while (entries.length >= 0) {
    try {
      localStorage.setItem(AI_HTML_CACHE_KEY, JSON.stringify(Object.fromEntries(entries)));
      return;
    } catch {
      if (entries.length === 0) return;
      entries.pop();
    }
  }
}

function refreshLocalMediaUrlToken(rawUrl) {
  const s = String(rawUrl || "").trim();
  if (!s || !/^\/files\/(?:local|vault-asset|remote)\?/i.test(s)) return s;
  const tok = String(getToken() || "").trim();
  if (!tok) return s;
  const qIdx = s.indexOf("?");
  if (qIdx < 0) return s;
  try {
    const base = s.slice(0, qIdx);
    const params = new URLSearchParams(s.slice(qIdx + 1));
    params.set("t", tok);
    return `${base}?${params.toString()}`;
  } catch {
    return s;
  }
}

function refreshHtmlLocalMediaTokens(html) {
  const raw = String(html || "");
  if (!raw || !raw.includes("/files/")) return raw;
  return raw.replace(/\/files\/(?:local|vault-asset|remote)\?[^"'\s<>)]+/gi, (m) => refreshLocalMediaUrlToken(m));
}

function refreshImageMapPreviewSrcs(imageMap, activeFile = "") {
  if (!Array.isArray(imageMap)) return [];
  return imageMap.map((item) => {
    if (!item || typeof item !== "object") return item;
    const rawPath = String(item.rawPath || "").trim();
    const previewSrc = rawPath
      ? resolveImgSrc(rawPath, activeFile, false)
      : refreshLocalMediaUrlToken(item.previewSrc || "");
    return { ...item, previewSrc };
  });
}

function loadPersistedAiHtmlState(articleKey, activeFile = "") {
  const key = String(articleKey || "").trim();
  if (!key) return null;
  const cacheMap = readAiHtmlCacheMap();
  const entry = cacheMap[key];
  if (!entry || typeof entry !== "object" || !String(entry.templateHtml || "").trim()) return null;
  const effActiveFile = String(activeFile || entry.activeFile || (key.startsWith("unsaved|") ? "" : key)).trim();
  return {
    articleKey: key,
    activeFile: effActiveFile,
    templateHtml: refreshHtmlLocalMediaTokens(String(entry.templateHtml)),
    imageMap: refreshImageMapPreviewSrcs(entry.imageMap, effActiveFile),
    themeName: String(entry.themeName || "AI 定制排版"),
    summary: String(entry.summary || ""),
    skills: Array.isArray(entry.skills) ? entry.skills : [],
    missingTokens: Array.isArray(entry.missingTokens) ? entry.missingTokens : [],
    blueprint: entry.blueprint && typeof entry.blueprint === "object" ? entry.blueprint : null,
    sourceSnapshot: String(entry.sourceSnapshot || ""),
    useAiHtmlInPreview: entry.useAiHtmlInPreview !== false,
  };
}

function savePersistedAiHtmlState(stateObj, usePreview = true) {
  if (!stateObj || !stateObj.articleKey || !String(stateObj.templateHtml || "").trim()) return;
  const cacheMap = readAiHtmlCacheMap();
  cacheMap[stateObj.articleKey] = {
    activeFile: stateObj.activeFile || "",
    templateHtml: stateObj.templateHtml,
    imageMap: Array.isArray(stateObj.imageMap) ? stateObj.imageMap : [],
    themeName: stateObj.themeName || "AI 定制排版",
    summary: stateObj.summary || "",
    skills: Array.isArray(stateObj.skills) ? stateObj.skills : [],
    missingTokens: Array.isArray(stateObj.missingTokens) ? stateObj.missingTokens : [],
    blueprint: stateObj.blueprint && typeof stateObj.blueprint === "object" ? stateObj.blueprint : null,
    sourceSnapshot: stateObj.sourceSnapshot || "",
    useAiHtmlInPreview: Boolean(usePreview),
    updatedAt: Date.now(),
  };
  writeAiHtmlCacheMap(cacheMap);
}

function deletePersistedAiHtmlState(articleKey) {
  const key = String(articleKey || "").trim();
  if (!key) return;
  const cacheMap = readAiHtmlCacheMap();
  if (key in cacheMap) {
    delete cacheMap[key];
    writeAiHtmlCacheMap(cacheMap);
  }
}

export const TYPESET_THEMES = [
  {
    id: "editorial_paper",
    name: "人文社论",
    desc: "手绘风招牌 · 柔和米白底色 + 醒目竖标",
    accent: "#c84b31",
    bg: "#fffdf9",
    text: "#2c2825",
    muted: "#736b63",
    quoteBg: "#f9f4ec",
    tableHeadBg: "#f6efe5",
    border: "#e6ddd0",
    codeBg: "#282421",
    codeText: "#f3ece2",
    headingStyle: "bar",
    fontFamily: "-apple-system, BlinkMacSystemFont, 'PingFang SC', 'Hiragino Sans GB', 'Microsoft YaHei', sans-serif",
  },
  {
    id: "minimal_ink",
    name: "极简黑金",
    desc: "深度专栏 · 居中底线 + 克制黑白",
    accent: "#1f1f1f",
    bg: "#ffffff",
    text: "#262626",
    muted: "#737373",
    quoteBg: "#f7f7f7",
    tableHeadBg: "#f2f2f2",
    border: "#e5e5e5",
    codeBg: "#1e1e1e",
    codeText: "#e8e8e8",
    headingStyle: "center",
    fontFamily: "'Songti SC', 'Noto Serif SC', Georgia, 'PingFang SC', serif",
  },
  {
    id: "tech_indigo",
    name: "科技靛蓝",
    desc: "AI 干货教程 · 靛蓝胶囊 + 清晰数据表",
    accent: "#4f46e5",
    bg: "#ffffff",
    text: "#1f2937",
    muted: "#6b7280",
    quoteBg: "#f3f4fe",
    tableHeadBg: "#eef2ff",
    border: "#e0e7ff",
    codeBg: "#181a27",
    codeText: "#e5e9f8",
    headingStyle: "pill",
    fontFamily: "-apple-system, BlinkMacSystemFont, 'PingFang SC', 'Microsoft YaHei', sans-serif",
  },
  {
    id: "magazine_red",
    name: "红刊深度",
    desc: "商业杂志 · 醒目红标顶线 + 强节奏",
    accent: "#d93829",
    bg: "#ffffff",
    text: "#222222",
    muted: "#666666",
    quoteBg: "#fff5f4",
    tableHeadBg: "#fdecea",
    border: "#f3d5d1",
    codeBg: "#231f20",
    codeText: "#f5eceb",
    headingStyle: "underline",
    fontFamily: "-apple-system, BlinkMacSystemFont, 'PingFang SC', 'Microsoft YaHei', sans-serif",
  },
  {
    id: "forest_journal",
    name: "墨绿手账",
    desc: "文艺随笔 · 森绿柔标 + 温润阅读感",
    accent: "#2e6f56",
    bg: "#fcfdf9",
    text: "#26332d",
    muted: "#64756d",
    quoteBg: "#eff6f2",
    tableHeadBg: "#e6f2ec",
    border: "#d4e5dc",
    codeBg: "#1d2924",
    codeText: "#e4f0ea",
    headingStyle: "bar",
    fontFamily: "-apple-system, BlinkMacSystemFont, 'PingFang SC', 'Microsoft YaHei', sans-serif",
  },
  {
    id: "amber_book",
    name: "暖杏书摘",
    desc: "读书复盘 · 琥珀金线 + 便签引用",
    accent: "#c4791d",
    bg: "#fffcf7",
    text: "#33291e",
    muted: "#7c6b58",
    quoteBg: "#fdf5e6",
    tableHeadBg: "#faedd6",
    border: "#eddcc0",
    codeBg: "#28221b",
    codeText: "#f7efe3",
    headingStyle: "bar",
    fontFamily: "-apple-system, BlinkMacSystemFont, 'PingFang SC', 'Microsoft YaHei', sans-serif",
  },
  {
    id: "slate_brief",
    name: "青灰研报",
    desc: "行业账本 · 沉稳青灰 + 紧凑表格",
    accent: "#3b5978",
    bg: "#ffffff",
    text: "#242c35",
    muted: "#64748b",
    quoteBg: "#f3f6f9",
    tableHeadBg: "#eaf0f6",
    border: "#d8e2ec",
    codeBg: "#1c242d",
    codeText: "#e3ecf5",
    headingStyle: "underline",
    fontFamily: "-apple-system, BlinkMacSystemFont, 'PingFang SC', 'Microsoft YaHei', sans-serif",
  },
  {
    id: "violet_creative",
    name: "丁香创意",
    desc: "设计师/IP · 柔和紫罗兰 + 圆润层次",
    accent: "#7c3aed",
    bg: "#ffffff",
    text: "#2b2538",
    muted: "#6d6482",
    quoteBg: "#f6f2ff",
    tableHeadBg: "#efe9fe",
    border: "#e2d7fd",
    codeBg: "#211c2e",
    codeText: "#eee8fc",
    headingStyle: "pill",
    fontFamily: "-apple-system, BlinkMacSystemFont, 'PingFang SC', 'Microsoft YaHei', sans-serif",
  },
  {
    id: "ocean_clean",
    name: "海盐清爽",
    desc: "效率指南 · 清透天蓝 + 极易扫读",
    accent: "#0284c7",
    bg: "#ffffff",
    text: "#1e293b",
    muted: "#64748b",
    quoteBg: "#f0f9ff",
    tableHeadBg: "#e0f2fe",
    border: "#bae6fd",
    codeBg: "#172330",
    codeText: "#e0f2fe",
    headingStyle: "bar",
    fontFamily: "-apple-system, BlinkMacSystemFont, 'PingFang SC', 'Microsoft YaHei', sans-serif",
  },
  {
    id: "classic_wechat",
    name: "微信经典绿",
    desc: "微信原生 · 零花哨最稳妥",
    accent: "#07c160",
    bg: "#ffffff",
    text: "#333333",
    muted: "#888888",
    quoteBg: "#f4fbf7",
    tableHeadBg: "#edf9f2",
    border: "#d9efe2",
    codeBg: "#222624",
    codeText: "#eaf3ee",
    headingStyle: "bar",
    fontFamily: "-apple-system, BlinkMacSystemFont, 'PingFang SC', 'Microsoft YaHei', sans-serif",
  },
];

const QUICK_ACCENTS = ["#c84b31", "#4f46e5", "#07c160", "#0284c7", "#c4791d", "#7c3aed", "#1f1f1f"];

const DEFAULT_CFG = {
  themeId: "editorial_paper",
  accentOverride: "",
  fontSize: 15,
  lineHeight: 1.75,
  headingStyle: "theme", // theme | bar | pill | center | underline | plain
  imgRadius: 8,
  imgShadow: true,
  showCaption: true,
  linkMode: "plain", // plain | accent
  device: "mobile", // mobile | desktop | html
  skillIds: [],
  aiMode: "design", // design | html | markdown
  aiInstruction: "",
  recentInstructions: [],
  textModelRef: "",
};

const CUSTOM_TYPESET_SKILL_TEMPLATE = `# 公众号排版规范

## 视觉基调
- 整体保持干净克制、适合微信手机端长文深度阅读。
- 主强调色：暖砖红 #c84b31（或根据文章题材微调为沉稳深蓝/墨绿）。
- 背景：浅暖白 #fffdf9，正文深炭色 #2c2825，字号 15px，行高 1.8，字间距 0.03em。

## 结构与标题
- 二级标题（##）：采用序号徽章或左侧 4px 彩色竖条，上下留足呼吸空间。
- 三级标题（###）：加粗强调色，轻盈区隔小节。
- 关键结论与金句：使用浅底色引用卡片突出呈现，避免大段纯文字堆砌。

## 段落与细节
- 手机端每段控制在 2～4 句，关键短语用加粗提炼扫读锚点。
- 配图圆角 8px、轻阴影，保留居中图注；表格使用柔和表头底色与细边框。
- 严格保留正文全部文字与图片占位符，不删减内容。`;

const CALLOUT_INLINE_COLORS = {
  note: { icon: "📝", label: "说明", border: "#3b6ea5", bg: "#f1f6fb" },
  info: { icon: "ℹ️", label: "信息", border: "#3b6ea5", bg: "#f1f6fb" },
  tip: { icon: "💡", label: "提示", border: "#2f7d57", bg: "#eef8f3" },
  hint: { icon: "💡", label: "提示", border: "#2f7d57", bg: "#eef8f3" },
  important: { icon: "📌", label: "重要", border: "#6b4e9b", bg: "#f5f1fb" },
  warning: { icon: "⚠️", label: "注意", border: "#b45309", bg: "#fdf6ec" },
  caution: { icon: "🚨", label: "警示", border: "#b91c1c", bg: "#fdf1f1" },
  danger: { icon: "🚨", label: "危险", border: "#b91c1c", bg: "#fdf1f1" },
  quote: { icon: "❝", label: "引用", border: "#64748b", bg: "#f5f7fa" },
};

export function loadCustomTypesetThemes() {
  try {
    const arr = JSON.parse(localStorage.getItem(CUSTOM_THEMES_KEY) || "[]");
    if (!Array.isArray(arr)) return [];
    return arr.filter((t) => t && typeof t === "object" && t.id && t.name);
  } catch {
    return [];
  }
}

export function saveCustomTypesetThemes(list) {
  try {
    localStorage.setItem(CUSTOM_THEMES_KEY, JSON.stringify((list || []).slice(0, 24)));
  } catch {}
}

export function getAllTypesetThemes() {
  return [...loadCustomTypesetThemes(), ...TYPESET_THEMES];
}

export function loadTypesetConfig() {
  try {
    const saved = JSON.parse(localStorage.getItem(STORAGE_KEY) || "null");
    if (saved && typeof saved === "object") {
      return {
        ...DEFAULT_CFG,
        ...saved,
        skillIds: Array.isArray(saved.skillIds) ? saved.skillIds.filter(Boolean) : [],
        recentInstructions: Array.isArray(saved.recentInstructions)
          ? saved.recentInstructions.map((s) => String(s || "").trim()).filter(Boolean).slice(0, 6)
          : [],
      };
    }
  } catch {}
  return { ...DEFAULT_CFG, skillIds: [], recentInstructions: [] };
}

export function saveTypesetConfig(patch) {
  const next = { ...loadTypesetConfig(), ...(patch || {}) };
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(next));
  } catch {}
  return next;
}

function escHtml(s) {
  return String(s || "")
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;");
}

function resolveImgSrc(raw, activeFile, forPublish = false) {
  const s = String(raw || "").trim();
  if (!s) return "";
  if (forPublish && /^local:\/\/\d+$/i.test(s)) return s;
  if (/^https?:\/\//i.test(s) || /^data:/i.test(s)) return s;
  if (s.startsWith("/") || /^[a-zA-Z]:[\\/]/.test(s)) return localImg(s);
  const q = new URLSearchParams({ path: s, from: activeFile || "", t: getToken() });
  return `/files/vault-asset?${q.toString()}`;
}

function splitTableRow(ln) {
  let s = String(ln || "").trim();
  if (s.startsWith("|")) s = s.slice(1);
  if (s.endsWith("|")) s = s.slice(0, -1);
  return s.split("|").map((c) => c.trim());
}

const isTableSep = (ln) => /^\s*\|?\s*:?-{2,}:?\s*(\|\s*:?-{2,}:?\s*)+\|?\s*$/.test(ln || "");

function renderInlineHTML(rawText, cfg, accent) {
  // Preserve explicit colored <mark style="background:#...">...</mark> spans safely before escaping
  const marks = [];
  let s = String(rawText || "").replace(/<mark\s+style="background:\s*([^";]+);?"\s*>([\s\S]*?)<\/mark>/gi, (_, bg, inner) => {
    const idx = marks.length;
    marks.push({ bg: bg.replace(/[^#a-zA-Z0-9(),.\s%-]/g, ""), inner });
    return `@@MARK_${idx}@@`;
  });

  // Preserve inline code and LaTeX math before HTML escaping & markdown bold/italic so \times / _ / * stay intact (#596)
  const codeSlots = [];
  s = s.replace(/`([^`\r\n]+)`/g, (_, code) => {
    const idx = codeSlots.length;
    codeSlots.push(code);
    return `@@CODE_${idx}@@`;
  });
  const mathSlots = [];
  s = replaceInlineMath(s, (full, blockTex, inlineTex) => {
    const tex = (blockTex !== undefined ? blockTex : inlineTex || "").trim();
    if (!tex) return full;
    const idx = mathSlots.length;
    mathSlots.push({ tex, displayMode: blockTex !== undefined });
    return `@@MATH_${idx}@@`;
  });

  s = escHtml(s);

  // Wikilinks [[target|alias]] -> clean text or subtle underlined accent (no ugly [[ ]] brackets in WeChat!)
  s = s.replace(/\[\[([^\[\]\r\n]+)\]\]/g, (match, inner, offset, str) => {
    if (offset > 0 && str.charCodeAt(offset - 1) === 33) return match;
    const parts = inner.split("|");
    const label = (parts[1] || parts[0] || "").trim();
    if (cfg.linkMode === "accent") {
      return `<span style="color:${accent};border-bottom:1px solid ${accent};padding-bottom:1px;">${label}</span>`;
    }
    return label;
  });

  // External links [label](url)
  s = s.replace(/\[([^\[\]\r\n]+)\]\((https?:\/\/[^\s)]+)\)/g, (match, lbl, url, offset, str) => {
    if (offset > 0 && str.charCodeAt(offset - 1) === 33) return match;
    return `<a href="${url}" style="color:${accent};text-decoration:underline;">${lbl}</a>`;
  });

  // Inline code `...`
  s = s.replace(/`([^`\r\n]+)`/g, (_, code) =>
    `<code style="font-family:Menlo,Consolas,monospace;font-size:0.88em;background:${cfg.quoteBg};color:${accent};padding:2px 5px;border-radius:4px;">${code}</code>`
  );

  // Default highlight ==...==
  s = s.replace(/==([^=\r\n]+)==/g, (_, hl) =>
    `<mark style="background:#fff1a6;color:#222;padding:1px 4px;border-radius:3px;">${hl}</mark>`
  );

  // Bold **...**
  s = s.replace(/\*\*([^\*\r\n]+)\*\*/g, (_, b) =>
    `<strong style="font-weight:700;color:${cfg.text};">${b}</strong>`
  );

  // Strikethrough ~~...~~
  s = s.replace(/~~([^~\r\n]+)~~/g, (_, st) =>
    `<del style="color:${cfg.muted};">${st}</del>`
  );

  // Italic *...*
  s = s.replace(/\*([^\*\r\n]+)\*(?!\*)/g, (match, em, offset, str) => {
    if (offset > 0 && str.charCodeAt(offset - 1) === 42) return match;
    return `<em style="font-style:italic;">${em}</em>`;
  });

  // Strip Obsidian %%comments%% from published output
  s = s.replace(/%%[^%\r\n]+%%/g, "");

  // Restore inline code spans
  s = s.replace(/@@CODE_(\d+)@@/g, (_, idxStr) => {
    const code = codeSlots[Number(idxStr)];
    if (code === undefined) return "";
    return `<code style="font-family:Menlo,Consolas,monospace;font-size:0.88em;background:${cfg.quoteBg};color:${accent};padding:2px 5px;border-radius:4px;">${escHtml(code)}</code>`;
  });

  // Restore inline LaTeX math via KaTeX (#596)
  s = s.replace(/@@MATH_(\d+)@@/g, (_, idxStr) => {
    const item = mathSlots[Number(idxStr)];
    if (!item) return "";
    return `<span class="hw-math-inline" style="display:inline-block;vertical-align:middle;">${renderMathHTML(item.tex, item.displayMode)}</span>`;
  });

  // Restore colored <mark> highlights
  s = s.replace(/@@MARK_(\d+)@@/g, (_, idxStr) => {
    const item = marks[Number(idxStr)];
    if (!item) return "";
    return `<mark style="background:${item.bg};color:#222;padding:1px 4px;border-radius:3px;">${escHtml(item.inner)}</mark>`;
  });

  return s;
}

function headingInlineHTML(level, innerHTML, styleKind, accent, theme) {
  if (level === 1) {
    if (styleKind === "center") {
      return `<h1 style="margin:24px 0 16px;font-size:21px;font-weight:700;line-height:1.4;text-align:center;color:${theme.text};padding-bottom:10px;border-bottom:2px solid ${accent};">${innerHTML}</h1>`;
    }
    return `<h1 style="margin:24px 0 14px;font-size:21px;font-weight:700;line-height:1.4;color:${theme.text};padding-bottom:8px;border-bottom:1.5px solid ${theme.border};">${innerHTML}</h1>`;
  }
  if (level === 2) {
    if (styleKind === "pill") {
      return `<h2 style="margin:24px 0 12px;font-size:17px;font-weight:700;line-height:1.4;"><span style="display:inline-block;background:${accent};color:#ffffff;padding:4px 14px;border-radius:6px;">${innerHTML}</span></h2>`;
    }
    if (styleKind === "center") {
      return `<h2 style="margin:26px 0 14px;font-size:18px;font-weight:700;line-height:1.4;text-align:center;color:${theme.text};"><span style="display:inline-block;padding:0 12px 6px;border-bottom:2.5px solid ${accent};">${innerHTML}</span></h2>`;
    }
    if (styleKind === "underline") {
      return `<h2 style="margin:24px 0 12px;font-size:18px;font-weight:700;line-height:1.4;color:${accent};padding-bottom:6px;border-bottom:2px solid ${accent};">${innerHTML}</h2>`;
    }
    if (styleKind === "plain") {
      return `<h2 style="margin:24px 0 10px;font-size:18px;font-weight:700;line-height:1.4;color:${theme.text};">${innerHTML}</h2>`;
    }
    // default "bar"
    return `<h2 style="margin:24px 0 12px;font-size:17.5px;font-weight:700;line-height:1.4;color:${theme.text};padding-left:11px;border-left:4px solid ${accent};">${innerHTML}</h2>`;
  }
  if (level === 3) {
    return `<h3 style="margin:18px 0 8px;font-size:16px;font-weight:700;line-height:1.45;color:${accent};">${innerHTML}</h3>`;
  }
  return `<h4 style="margin:14px 0 6px;font-size:15px;font-weight:700;line-height:1.5;color:${theme.text};">${innerHTML}</h4>`;
}

function figureHTML(src, alt, cfg, theme) {
  const shadow = cfg.imgShadow ? "box-shadow:0 6px 20px rgba(0,0,0,0.08);" : "";
  const cap = cfg.showCaption && alt
    ? `<figcaption style="margin-top:6px;text-align:center;font-size:12.5px;color:${theme.muted};">${escHtml(alt)}</figcaption>`
    : "";
  return `<figure style="margin:16px 0;padding:0;text-align:center;"><img src="${escHtml(src)}" alt="${escHtml(alt)}" style="display:block;max-width:100%;height:auto;margin:0 auto;border-radius:${cfg.imgRadius}px;${shadow}" />${cap}</figure>`;
}

export function compileWeChatInlineHTML({
  title,
  content,
  slots,
  activeFile,
  cfg,
  themeOverride = null,
  forPublish = false,
  skipTitle = false,
  skipCover = false,
}) {
  const safeCfg = { ...DEFAULT_CFG, ...(cfg || {}) };
  const allThemes = getAllTypesetThemes();
  const theme = themeOverride || allThemes.find((t) => t.id === safeCfg.themeId) || TYPESET_THEMES[0];
  const accent = safeCfg.accentOverride || theme.accent;
  const hStyle = safeCfg.headingStyle === "theme" ? theme.headingStyle : safeCfg.headingStyle;
  const rt = { ...theme, linkMode: safeCfg.linkMode };

  const stripped = String(content || "").replace(/^---\r?\n[\s\S]*?\r?\n---\r?\n?/, "");
  const lines = stripped.replace(/\r\n/g, "\n").split("\n");
  const out = [];

  // Optional article title if not already duplicated as first H1
  const firstNonEmpty = lines.find((l) => l.trim()) || "";
  if (!skipTitle && title && !firstNonEmpty.trim().startsWith("# ")) {
    out.push(headingInlineHTML(1, escHtml(title), hStyle, accent, theme));
  }

  // Cover slot (skipped when publishing to WeChat MP because cover is set via thumb_media_id)
  const coverSlot = skipCover ? null : (slots || []).find((s) => s.role === "cover");
  if (coverSlot) {
    if (coverSlot.imagePath) {
      out.push(figureHTML(localImg(coverSlot.imagePath), coverSlot.title || "文章封面", safeCfg, theme));
    } else if (!forPublish) {
      out.push(`<section style="margin:14px 0;padding:12px 14px;border-radius:8px;border:1px dashed ${accent};background:${theme.quoteBg};font-size:13px;color:${accent};text-align:center;">🎨 封面配图位（待生成）：${escHtml(coverSlot.theme || coverSlot.title || "")}</section>`);
    }
  }

  const inlineSlots = (slots || []).filter((s) => s.role !== "cover");
  const usedSlots = new Set();
  const appendMatchedSlots = (blockRaw) => {
    inlineSlots.forEach((sl) => {
      if (usedSlots.has(sl.id)) return;
      if (sl.anchor && blockRaw.includes(sl.anchor)) {
        usedSlots.add(sl.id);
        if (sl.imagePath) {
          out.push(figureHTML(localImg(sl.imagePath), sl.title || "", safeCfg, theme));
        } else if (!forPublish) {
          out.push(`<section style="margin:14px 0;padding:10px 14px;border-radius:8px;border:1px dashed ${theme.border};background:${theme.quoteBg};font-size:12.5px;color:${theme.muted};text-align:center;">🖼 正文配图位（待生成）：${escHtml(sl.theme || sl.title || "")}</section>`);
        }
      }
    });
  };

  let i = 0;
  while (i < lines.length) {
    const raw = lines[i];
    const trimmed = raw.trim();
    if (!trimmed) { i++; continue; }

    // 1. Fenced code block
    if (/^(?:`{3,}|~{3,})/.test(trimmed)) {
      const fence = trimmed.startsWith("~~~") ? "~~~" : "```";
      const lang = trimmed.replace(/^(`{3,}|~{3,})/, "").trim() || "code";
      const start = i;
      i++;
      const bodyLines = [];
      while (i < lines.length && !lines[i].trim().startsWith(fence)) {
        bodyLines.push(lines[i]);
        i++;
      }
      if (i < lines.length) i++;
      out.push(
        `<section style="margin:16px 0;border-radius:8px;overflow:hidden;background:${theme.codeBg};border:1px solid rgba(0,0,0,0.08);">` +
        `<section style="padding:7px 12px;background:rgba(255,255,255,0.06);display:flex;align-items:center;justify-content:space-between;">` +
        `<span style="font-size:11px;letter-spacing:2px;"><span style="display:inline-block;width:9px;height:9px;border-radius:50%;background:#ff5f56;margin-right:5px;"></span><span style="display:inline-block;width:9px;height:9px;border-radius:50%;background:#ffbd2e;margin-right:5px;"></span><span style="display:inline-block;width:9px;height:9px;border-radius:50%;background:#27c93f;"></span></span>` +
        `<span style="font-family:Menlo,Consolas,monospace;font-size:11px;color:rgba(255,255,255,0.55);">${escHtml(lang)}</span>` +
        `</section>` +
        `<pre style="margin:0;padding:12px 14px;overflow-x:auto;font-family:Menlo,Consolas,monospace;font-size:12.5px;line-height:1.6;color:${theme.codeText};white-space:pre;"><code>${escHtml(bodyLines.join("\n"))}</code></pre>` +
        `</section>`
      );
      appendMatchedSlots(lines.slice(start, i).join("\n"));
      continue;
    }

    // 1.5. Block Math $$...$$ (single-line or multi-line, #596)
    const singleMath = trimmed.match(/^\$\$(.+?)\$\$$/);
    if (singleMath && singleMath[1].trim()) {
      const tex = singleMath[1].trim();
      out.push(
        `<section class="hw-math-block" style="margin:16px 0;padding:12px 16px;overflow-x:auto;text-align:center;background:${theme.quoteBg};border-radius:8px;border:1px solid ${theme.border};">${renderMathHTML(tex, true)}</section>`
      );
      appendMatchedSlots(raw);
      i++;
      continue;
    }
    if (/^\$\$/.test(trimmed)) {
      const start = i;
      const openRest = trimmed.slice(2).trim();
      const bodyParts = openRest ? [openRest] : [];
      let endIdx = -1;
      for (let k = i + 1; k < lines.length && k <= i + 60; k++) {
        if (/\$\$\s*$/.test(lines[k].trim())) {
          endIdx = k;
          break;
        }
        bodyParts.push(lines[k]);
      }
      if (endIdx > i) {
        const closeRest = lines[endIdx].trim().replace(/\$\$\s*$/, "").trim();
        if (closeRest) bodyParts.push(closeRest);
        const tex = bodyParts.join("\n").trim();
        if (tex) {
          out.push(
            `<section class="hw-math-block" style="margin:16px 0;padding:12px 16px;overflow-x:auto;text-align:center;background:${theme.quoteBg};border-radius:8px;border:1px solid ${theme.border};">${renderMathHTML(tex, true)}</section>`
          );
        }
        i = endIdx + 1;
        appendMatchedSlots(lines.slice(start, i).join("\n"));
        continue;
      }
    }

    // 2. GFM Markdown Table
    if (raw.includes("|") && i + 1 < lines.length && isTableSep(lines[i + 1])) {
      const start = i;
      const headers = splitTableRow(lines[i]);
      i += 2;
      const bodyRows = [];
      while (i < lines.length && lines[i].trim() && lines[i].includes("|")) {
        bodyRows.push(splitTableRow(lines[i]));
        i++;
      }
      const ths = headers.map((h) =>
        `<th style="padding:8px 10px;border:1px solid ${theme.border};background:${theme.tableHeadBg};color:${theme.text};font-weight:700;text-align:left;">${renderInlineHTML(h, rt, accent)}</th>`
      ).join("");
      const trs = bodyRows.map((cells, rIdx) => {
        const rowBg = rIdx % 2 === 1 ? theme.quoteBg : theme.bg;
        const tds = headers.map((_, ci) =>
          `<td style="padding:8px 10px;border:1px solid ${theme.border};background:${rowBg};color:${theme.text};vertical-align:top;">${renderInlineHTML(cells[ci] || "", rt, accent)}</td>`
        ).join("");
        return `<tr>${tds}</tr>`;
      }).join("");
      out.push(`<section style="margin:16px 0;overflow-x:auto;"><table style="width:100%;border-collapse:collapse;font-size:${Math.max(12.5, safeCfg.fontSize - 1.5)}px;line-height:1.55;"><thead><tr>${ths}</tr></thead><tbody>${trs}</tbody></table></section>`);
      appendMatchedSlots(lines.slice(start, i).join("\n"));
      continue;
    }

    // 3. Heading
    const hm = trimmed.match(/^(#{1,6})\s+(.+)$/);
    if (hm) {
      out.push(headingInlineHTML(hm[1].length, renderInlineHTML(hm[2], rt, accent), hStyle, accent, theme));
      appendMatchedSlots(raw);
      i++;
      continue;
    }

    // 4. Horizontal Rule
    if (/^(?:-{3,}|\*{3,}|_{3,})$/.test(trimmed)) {
      out.push(`<hr style="border:0;border-top:1px solid ${theme.border};margin:20px 0;" />`);
      i++;
      continue;
    }

    // 5. Standalone media/image embed ![[...]], ![alt](src), or HTML <video>/<audio> (#141)
    const videoExtRe = /\.(mp4|webm|mov|m4v|ogv|mkv)(?:[?#].*)?$/i;
    const audioExtRe = /\.(mp3|wav|ogg|m4a|flac|aac|opus)(?:[?#].*)?$/i;
    const imgExtRe = /\.(png|jpe?g|webp|gif|svg|bmp|avif|ico)(?:[?#].*)?$/i;
    const cleanMdHref = (h) => {
      let s = String(h || "").trim();
      if (s.startsWith("<") && s.endsWith(">")) s = s.slice(1, -1).trim();
      const ti = s.search(/\s+["']/);
      return ti > 0 ? s.slice(0, ti).trim() : s;
    };
    const videoFigureHTML = (src, caption, widthPx = 0, poster = "") => {
      const capHtml = caption ? `<figcaption style="margin-top:6px;font-size:12px;color:${theme.muted};text-align:center;">${escHtml(caption)}</figcaption>` : "";
      const wStyle = widthPx ? `max-width:${widthPx}px;` : "max-width:100%;";
      const posterAttr = poster ? ` poster="${escHtml(poster)}"` : "";
      return `<figure style="margin:18px 0;text-align:center;"><video controls playsinline preload="metadata" src="${escHtml(src)}"${posterAttr} style="${wStyle}width:100%;border-radius:10px;background:#141210;display:block;margin:0 auto;"></video>${capHtml}</figure>`;
    };
    const audioFigureHTML = (src, caption) => {
      const capHtml = caption ? `<figcaption style="margin-top:6px;font-size:12px;color:${theme.muted};text-align:center;">${escHtml(caption)}</figcaption>` : "";
      return `<figure style="margin:18px 0;padding:12px 14px;border-radius:10px;border:1px solid ${theme.border};background:${theme.quoteBg};"><audio controls preload="metadata" src="${escHtml(src)}" style="width:100%;display:block;"></audio>${capHtml}</figure>`;
    };

    const imgWiki = trimmed.match(/^!\[\[([^\[\]|]+?)(?:\|([^\[\]]*))?\]\]$/);
    if (imgWiki) {
      const wTarget = imgWiki[1].trim();
      const wAlias = (imgWiki[2] || "").trim();
      const wNum = /^\d+$/.test(wAlias) ? parseInt(wAlias, 10) : 0;
      const wCap = wNum ? "" : wAlias;
      if (videoExtRe.test(wTarget)) {
        out.push(videoFigureHTML(resolveImgSrc(wTarget, activeFile, forPublish), wCap, wNum));
        i++;
        continue;
      }
      if (audioExtRe.test(wTarget)) {
        out.push(audioFigureHTML(resolveImgSrc(wTarget, activeFile, forPublish), wCap));
        i++;
        continue;
      }
      if (imgExtRe.test(wTarget)) {
        out.push(figureHTML(resolveImgSrc(wTarget, activeFile, forPublish), wCap, safeCfg, theme));
        i++;
        continue;
      }
    }
    const imgMd = trimmed.match(/^!\[([^\]]*)\]\(([^)]+)\)$/);
    if (imgMd) {
      const mAlt = imgMd[1] || "";
      const mHref = cleanMdHref(imgMd[2]);
      if (videoExtRe.test(mHref)) {
        out.push(videoFigureHTML(resolveImgSrc(mHref, activeFile, forPublish), mAlt));
      } else if (audioExtRe.test(mHref)) {
        out.push(audioFigureHTML(resolveImgSrc(mHref, activeFile, forPublish), mAlt));
      } else {
        out.push(figureHTML(resolveImgSrc(mHref, activeFile, forPublish), mAlt, safeCfg, theme));
      }
      i++;
      continue;
    }
    const htmlMediaStart = trimmed.match(/^<(video|audio)\b/i);
    if (htmlMediaStart) {
      const tagName = htmlMediaStart[1].toLowerCase();
      const closeRe = new RegExp(`</${tagName}\\s*>\\s*$`, "i");
      let j = i;
      let block = trimmed;
      if (!closeRe.test(trimmed) && !/\/>\s*$/.test(trimmed)) {
        while (j + 1 < lines.length && j - i < 12) {
          j++;
          block += "\n" + lines[j].trim();
          if (closeRe.test(lines[j].trim())) break;
        }
      }
      const srcM = block.match(/\bsrc\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))/i);
      const rawSrc = srcM ? (srcM[1] || srcM[2] || srcM[3] || "").trim() : "";
      if (rawSrc) {
        const wM = block.match(/\bwidth\s*=\s*(?:"(\d+)"|'(\d+)'|(\d+))/i);
        const wPx = wM ? parseInt(wM[1] || wM[2] || wM[3], 10) : 0;
        const pM = block.match(/\bposter\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))/i);
        const rawPoster = pM ? (pM[1] || pM[2] || pM[3] || "").trim() : "";
        const resolvedSrc = resolveImgSrc(rawSrc, activeFile, forPublish);
        const resolvedPoster = rawPoster ? resolveImgSrc(rawPoster, activeFile, forPublish) : "";
        out.push(tagName === "video" ? videoFigureHTML(resolvedSrc, "", wPx, resolvedPoster) : audioFigureHTML(resolvedSrc, ""));
        i = j + 1;
        continue;
      }
    }

    // 6. Blockquote / Obsidian Callout
    if (/^>\s?/.test(trimmed)) {
      const start = i;
      const qLines = [];
      while (i < lines.length && /^\s*>\s?/.test(lines[i])) {
        qLines.push(lines[i].replace(/^\s*>\s?/, ""));
        i++;
      }
      const cm = (qLines[0] || "").match(/^\[!([a-zA-Z]+)\](?:[+-])?\s*(.*)$/);
      if (cm) {
        const meta = CALLOUT_INLINE_COLORS[cm[1].toLowerCase()] || CALLOUT_INLINE_COLORS.note;
        const cTitle = cm[2].trim() || meta.label;
        const cBody = qLines.slice(1).filter((l) => l.trim()).map((l) =>
          `<p style="margin:6px 0 0;color:${theme.text};">${renderInlineHTML(l, rt, accent)}</p>`
        ).join("");
        out.push(
          `<section style="margin:16px 0;padding:12px 14px;border-radius:8px;border-left:4px solid ${meta.border};background:${meta.bg};">` +
          `<p style="margin:0;font-weight:700;color:${meta.border};font-size:${safeCfg.fontSize - 0.5}px;">${meta.icon} ${escHtml(cTitle)}</p>` +
          `${cBody}</section>`
        );
      } else {
        const qBody = qLines.filter((l) => l.trim()).map((l) =>
          `<p style="margin:4px 0;color:${theme.muted};">${renderInlineHTML(l, rt, accent)}</p>`
        ).join("");
        out.push(`<blockquote style="margin:16px 0;padding:10px 14px;border-left:3.5px solid ${accent};background:${theme.quoteBg};border-radius:0 6px 6px 0;">${qBody}</blockquote>`);
      }
      appendMatchedSlots(lines.slice(start, i).join("\n"));
      continue;
    }

    // 7. Lists (bullet, ordered, task)
    if (/^(?:[-*+]\s+|\d+\.\s+)/.test(trimmed)) {
      const start = i;
      const ordered = /^\d+\.\s+/.test(trimmed);
      const listItems = [];
      while (i < lines.length && /^\s*(?:[-*+]\s+|\d+\.\s+)/.test(lines[i])) {
        const itemRaw = lines[i].trim().replace(/^(?:[-*+]\s+|\d+\.\s+)/, "");
        const tm = itemRaw.match(/^\[([ xX])\]\s+(.+)$/);
        if (tm) {
          const done = tm[1].toLowerCase() === "x";
          const mark = done ? "☑" : "☐";
          const st = done ? `color:${theme.muted};text-decoration:line-through;` : `color:${theme.text};`;
          listItems.push(`<li style="margin:5px 0;list-style:none;margin-left:-18px;${st}"><span style="color:${accent};margin-right:6px;">${mark}</span>${renderInlineHTML(tm[2], rt, accent)}</li>`);
        } else {
          listItems.push(`<li style="margin:5px 0;color:${theme.text};">${renderInlineHTML(itemRaw, rt, accent)}</li>`);
        }
        i++;
      }
      const tag = ordered ? "ol" : "ul";
      out.push(`<${tag} style="margin:12px 0;padding-left:22px;">${listItems.join("")}</${tag}>`);
      appendMatchedSlots(lines.slice(start, i).join("\n"));
      continue;
    }

    // 8. Normal paragraph
    const start = i;
    const pLines = [trimmed];
    i++;
    while (
      i < lines.length &&
      lines[i].trim() &&
      !/^(?:#{1,6}\s+|>\s?|[-*+]\s+|\d+\.\s+|`{3,}|~{3,}|-{3,}$|!\[\[|!\[)/.test(lines[i].trim()) &&
      !(lines[i].includes("|") && i + 1 < lines.length && isTableSep(lines[i + 1]))
    ) {
      pLines.push(lines[i].trim());
      i++;
    }
    const pRaw = pLines.join("\n");
    out.push(`<p style="margin:12px 0;color:${theme.text};">${renderInlineHTML(pLines.join(" "), rt, accent)}</p>`);
    appendMatchedSlots(pRaw);
  }

  return `<section style="font-family:${theme.fontFamily};font-size:${safeCfg.fontSize}px;line-height:${safeCfg.lineHeight};color:${theme.text};background:${theme.bg};padding:22px 20px 28px;letter-spacing:0.02em;word-break:break-word;box-sizing:border-box;">${out.join("\n")}</section>`;
}

/**
 * Tokenizes inline slot images and Markdown/Obsidian local images into stable
 * `{{IMG_N}}` placeholders before sending Markdown to AI HTML typesetting, so
 * the model can never corrupt or drop local file paths (#308).
 */
function prepareTokenizedMarkdownForAiHtml(content, slots, activeFile) {
  const imageMap = [];
  const registerImg = (rawPath, alt) => {
    const clean = String(rawPath || "").trim();
    const token = `{{IMG_${imageMap.length}}}`;
    imageMap.push({
      token,
      rawPath: clean,
      basename: clean.split(/[\\/]/).pop() || "",
      previewSrc: resolveImgSrc(clean, activeFile, false),
      alt: String(alt || "").trim(),
    });
    return token;
  };

  let md = String(content || "").replace(/^---\r?\n[\s\S]*?\r?\n---\r?\n?/, "");
  const inlineSlots = (slots || []).filter((sl) => sl && sl.role !== "cover" && sl.imagePath);
  inlineSlots.forEach((sl) => {
    if (!sl.anchor || !md.includes(sl.anchor)) return;
    const pos = md.indexOf(sl.anchor) + sl.anchor.length;
    const nextNl = md.indexOf("\n", pos);
    const insertAt = nextNl >= 0 ? nextNl : md.length;
    const tok = registerImg(sl.imagePath, sl.title || "配图");
    md = md.slice(0, insertAt) + `\n\n![${sl.title || "配图"}](${tok})\n` + md.slice(insertAt);
  });

  // Tokenize standard Markdown image embeds ![alt](path)
  md = md.replace(/!\[([^\]]*)\]\(([^)]+)\)/g, (full, alt, rawHref) => {
    let href = String(rawHref || "").trim();
    if (href.startsWith("{{IMG_")) return full;
    if (href.startsWith("<") && href.endsWith(">")) href = href.slice(1, -1).trim();
    const ti = href.search(/\s+["']/);
    if (ti > 0) href = href.slice(0, ti).trim();
    if (!href) return full;
    const tok = registerImg(href, alt);
    return `![${alt}](${tok})`;
  });

  // Tokenize Obsidian wiki image embeds ![[path|alias]]
  const imgExtRe = /\.(png|jpe?g|webp|gif|svg|bmp|avif|ico)(?:[?#].*)?$/i;
  md = md.replace(/!\[\[([^\[\]|]+?)(?:\|([^\[\]]*))?\]\]/g, (full, target, alias) => {
    const clean = String(target || "").trim();
    if (!imgExtRe.test(clean)) return full;
    const wAlias = String(alias || "").trim();
    const cap = /^\d+$/.test(wAlias) ? "" : wAlias;
    const tok = registerImg(clean, cap);
    return `![${cap}](${tok})`;
  });

  return { markdown: md, imageMap };
}

function detectDominantAccentHex(html) {
  const counts = new Map();
  const matches = String(html || "").match(/#[0-9a-fA-F]{6}\b/g) || [];
  for (const raw of matches) {
    const hex = raw.toLowerCase();
    const r = parseInt(hex.slice(1, 3), 16) / 255;
    const g = parseInt(hex.slice(3, 5), 16) / 255;
    const b = parseInt(hex.slice(5, 7), 16) / 255;
    const max = Math.max(r, g, b);
    const min = Math.min(r, g, b);
    const l = (max + min) / 2;
    const d = max - min;
    const s = d === 0 ? 0 : d / (1 - Math.abs(2 * l - 1));
    // Skip near-white, near-black, and neutral grays so we only pick true accent colors
    if (l < 0.14 || l > 0.82 || s < 0.24) continue;
    counts.set(hex, (counts.get(hex) || 0) + 1);
  }
  let best = "";
  let bestCount = 0;
  for (const [hex, n] of counts.entries()) {
    if (n > bestCount) {
      best = hex;
      bestCount = n;
    }
  }
  return best;
}

/**
 * Dynamically applies a theme skin + user typography/accent overrides onto an
 * AI-generated WeChat HTML template (zero extra LLM calls, live instant re-skinning, #308).
 */
function applyThemeTokensToAiHtml(templateHtml, theme, cfg) {
  const safeCfg = { ...DEFAULT_CFG, ...(cfg || {}) };
  const t = theme || TYPESET_THEMES[0];
  const accent = safeCfg.accentOverride || t.accent;
  const imgShadowCss = safeCfg.imgShadow ? "0 6px 20px rgba(0,0,0,0.08)" : "none";
  const hadAccentToken = /\{\{ACCENT\}\}/i.test(templateHtml || "");

  let html = String(templateHtml || "");
  const creditText = "本文由手绘风客户端完成排版";
  if (html.trim() && !html.includes(creditText)) {
    const creditHtml = `<p style="margin:24px 0 0;padding-top:12px;border-top:1px solid {{BORDER}};font-size:12px;line-height:1.6;color:{{MUTED}};text-align:center;letter-spacing:0.04em;">${creditText}</p>`;
    const closingIdx = html.toLowerCase().lastIndexOf("</section>");
    if (closingIdx >= 0) {
      html = `${html.slice(0, closingIdx)}\n${creditHtml}\n${html.slice(closingIdx)}`;
    } else {
      html = `${html}\n${creditHtml}`;
    }
  }
  const tokenPairs = [
    ["{{ACCENT}}", accent],
    ["{{BG}}", t.bg],
    ["{{TEXT}}", t.text],
    ["{{MUTED}}", t.muted],
    ["{{QUOTE_BG}}", t.quoteBg],
    ["{{TABLE_HEAD_BG}}", t.tableHeadBg],
    ["{{BORDER}}", t.border],
    ["{{CODE_BG}}", t.codeBg],
    ["{{CODE_TEXT}}", t.codeText],
    ["{{FONT_FAMILY}}", t.fontFamily],
    ["{{FONT_SIZE}}", `${safeCfg.fontSize}px`],
    ["{{LINE_HEIGHT}}", String(safeCfg.lineHeight)],
    ["{{IMG_RADIUS}}", `${safeCfg.imgRadius}px`],
    ["{{IMG_SHADOW}}", imgShadowCss],
  ];
  for (const [tok, val] of tokenPairs) {
    html = html.replace(new RegExp(tok.replace(/[{}]/g, "\\$&"), "gi"), val);
  }

  // Fallback when a model hardcoded a hex color instead of using {{ACCENT}}:
  // re-map its dominant saturated accent hex to the currently selected theme/accent.
  if (!hadAccentToken) {
    const domHex = detectDominantAccentHex(html);
    if (domHex && domHex.toLowerCase() !== accent.toLowerCase()) {
      html = html.replace(new RegExp(domHex, "gi"), accent);
    }
  }

  // DOM-level typography & image harmonization so fontSize, lineHeight, fontFamily,
  // paper background, imgRadius, imgShadow, and showCaption ALWAYS respond live.
  if (typeof document !== "undefined") {
    try {
      const holder = document.createElement("div");
      holder.innerHTML = html;
      const rootEl = holder.firstElementChild;
      if (rootEl && rootEl.style) {
        rootEl.style.fontFamily = t.fontFamily;
        rootEl.style.fontSize = `${safeCfg.fontSize}px`;
        rootEl.style.lineHeight = String(safeCfg.lineHeight);
        rootEl.style.color = t.text;
        rootEl.style.backgroundColor = t.bg;
      }
      holder.querySelectorAll("img").forEach((img) => {
        img.style.borderRadius = `${safeCfg.imgRadius}px`;
        img.style.boxShadow = imgShadowCss;
      });
      holder.querySelectorAll("figcaption").forEach((cap) => {
        if (!safeCfg.showCaption) {
          cap.style.display = "none";
        } else if (cap.style.display === "none") {
          cap.style.display = "";
        }
      });
      html = holder.innerHTML;
    } catch {}
  }

  return html;
}

function hydrateAiHtmlForPreview(templateHtml, imageMap, theme, cfg) {
  const safeCfg = { ...DEFAULT_CFG, ...(cfg || {}) };
  const t = theme || TYPESET_THEMES[0];
  let html = refreshHtmlLocalMediaTokens(applyThemeTokensToAiHtml(templateHtml, t, safeCfg));
  (imageMap || []).forEach((item) => {
    const src = refreshLocalMediaUrlToken(item.previewSrc || "");
    if (html.includes(item.token)) {
      html = html.split(item.token).join(src);
    } else if (src) {
      // Auto-recover any image placeholder the LLM accidentally dropped so no image is ever lost.
      html += `\n${figureHTML(src, item.alt || "", safeCfg, t)}`;
    }
  });
  return html;
}

function hydrateAiHtmlForPublish(templateHtml, imageMap, mediaList, theme, cfg) {
  const safeCfg = { ...DEFAULT_CFG, ...(cfg || {}) };
  const t = theme || TYPESET_THEMES[0];
  let html = applyThemeTokensToAiHtml(templateHtml, t, safeCfg);
  const norm = (p) => String(p || "").replace(/\\/g, "/").replace(/^\.\//, "").trim();
  const baseOf = (p) => norm(p).split("/").pop() || "";

  const resolveMediaPlaceholder = (item) => {
    const rawNorm = norm(item.rawPath);
    const rawBase = baseOf(item.rawPath);
    let hit = (mediaList || []).find((m) => norm(m.path) === rawNorm);
    if (!hit && rawBase) {
      hit = (mediaList || []).find((m) => baseOf(m.path) === rawBase || m.filename === rawBase);
    }
    if (hit) {
      return hit.placeholder || `local://${(mediaList || []).indexOf(hit)}`;
    }
    return /^https?:\/\//i.test(item.rawPath) ? item.rawPath : "";
  };

  (imageMap || []).forEach((item) => {
    const targetSrc = resolveMediaPlaceholder(item);
    if (!targetSrc) return;
    if (html.includes(item.token)) {
      html = html.split(item.token).join(targetSrc);
    } else {
      html += `\n${figureHTML(targetSrc, item.alt || "", safeCfg, t)}`;
    }
  });
  return html;
}

function isLocalUnpasteableImgSrc(rawSrc) {
  const s = String(rawSrc || "").trim();
  if (!s) return false;
  if (/^\/files\//i.test(s)) return true;
  if (/^https?:\/\/(?:127\.0\.0\.1|localhost)(?::\d+)?\//i.test(s)) return true;
  if (/^(?:blob:|data:image\/)/i.test(s)) return true;
  if (/^file:\/\//i.test(s)) return true;
  if (/^[a-zA-Z]:[\\/]/.test(s)) return true;
  return false;
}

function collectLocalImgSrcsFromHtml(html) {
  const doc = new DOMParser().parseFromString(`<div>${String(html || "")}</div>`, "text/html");
  const root = doc.body.firstElementChild;
  if (!root) return [];
  const seen = new Set();
  const out = [];
  root.querySelectorAll("img").forEach((img) => {
    const raw = String(img.getAttribute("src") || "").trim();
    if (!raw || !isLocalUnpasteableImgSrc(raw) || seen.has(raw)) return;
    seen.add(raw);
    out.push(raw);
  });
  return out;
}

function rewriteHtmlImagesForWeChat(html, urlMap = {}, { stripUnresolvedLocal = false } = {}) {
  const doc = new DOMParser().parseFromString(`<div>${String(html || "")}</div>`, "text/html");
  const root = doc.body.firstElementChild;
  if (!root) return { html: String(html || ""), replacedCount: 0, strippedCount: 0, unresolvedCount: 0 };
  let replacedCount = 0;
  let strippedCount = 0;
  let unresolvedCount = 0;

  Array.from(root.querySelectorAll("img")).forEach((img) => {
    const raw = String(img.getAttribute("src") || "").trim();
    if (!raw) return;
    // Strip cross-origin flags that can trigger WeChat editor rejections (#946).
    img.removeAttribute("crossorigin");
    img.removeAttribute("referrerpolicy");

    const mapped = urlMap && typeof urlMap === "object" ? urlMap[raw] : "";
    if (mapped) {
      img.setAttribute("src", mapped);
      img.removeAttribute("data-src");
      replacedCount++;
      return;
    }
    if (isLocalUnpasteableImgSrc(raw)) {
      if (stripUnresolvedLocal) {
        const fig = img.closest("figure");
        if (fig && fig.querySelectorAll("img").length === 1) {
          const cap = fig.querySelector("figcaption");
          const capTxt = String(cap?.textContent || img.getAttribute("alt") || "").trim();
          const note = doc.createElement("p");
          note.setAttribute("style", "font-size:12px;color:#8c8276;text-align:center;margin:12px 0;padding:8px 12px;background:#f7f2ea;border-radius:6px;");
          note.textContent = capTxt ? `【此处插入配图：${capTxt}】` : "【此处插入配图】";
          fig.replaceWith(note);
        } else {
          const note = doc.createElement("p");
          note.setAttribute("style", "font-size:12px;color:#8c8276;text-align:center;margin:10px 0;");
          const altTxt = String(img.getAttribute("alt") || "").trim();
          note.textContent = altTxt ? `【此处插入配图：${altTxt}】` : "【此处插入配图】";
          img.replaceWith(note);
        }
        strippedCount++;
      } else {
        unresolvedCount++;
      }
      return;
    }
    // Upgrade plain http://mmbiz.qpic.cn links to https://
    if (/^http:\/\/mmbiz\./i.test(raw)) {
      img.setAttribute("src", `https://${raw.slice(7)}`);
    }
  });

  return {
    html: root.innerHTML,
    replacedCount,
    strippedCount,
    unresolvedCount,
  };
}

async function copyRichHTMLToClipboard(html, plainText, { silent = false } = {}) {
  try {
    if (navigator.clipboard?.write && typeof ClipboardItem !== "undefined") {
      await navigator.clipboard.write([
        new ClipboardItem({
          "text/html": new Blob([html], { type: "text/html" }),
          "text/plain": new Blob([plainText], { type: "text/plain" }),
        }),
      ]);
      if (!silent) inkFeedback("已复制富文本", { icon: "copy", tone: "seal" });
      return true;
    }
  } catch {
    // Fall through to hidden DOM rich selection copy
  }
  const holder = document.createElement("div");
  holder.contentEditable = "true";
  holder.style.position = "fixed";
  holder.style.left = "-9999px";
  holder.style.top = "0";
  holder.innerHTML = html;
  document.body.appendChild(holder);
  const range = document.createRange();
  range.selectNodeContents(holder);
  const sel = window.getSelection();
  sel.removeAllRanges();
  sel.addRange(range);
  try {
    const ok = Boolean(document.execCommand("copy"));
    if (ok && !silent) inkFeedback("已复制富文本", { icon: "copy", tone: "seal" });
    return ok;
  } catch {
    if (!silent) toast("复制失败，请切换到「内联 HTML」手动复制");
    return false;
  } finally {
    sel.removeAllRanges();
    holder.remove();
  }
}

function openWeChatCopyReadyModal(readyHtml, plainText, summaryText) {
  const copyBtn = el("button", {
    type: "button",
    class: "btn btn-sm btn-primary",
    onClick: async () => {
      const ok = await copyRichHTMLToClipboard(readyHtml, plainText, { silent: true });
      if (ok) {
        closeModal();
        inkFeedback("已复制富文本，可直接粘贴到公众号", { icon: "copy", tone: "seal" });
      } else {
        toast("浏览器阻止了自动复制，请重试或改用「发布到公众号」");
      }
    },
  }, "📋 一键复制富文本");
  showModal(
    "配图已上传到公众号",
    el("div", { class: "col", style: { gap: "10px" } },
      el("p", { style: { margin: 0, lineHeight: "1.6" } }, summaryText),
      el("p", { class: "muted", style: { margin: 0, fontSize: "12px", lineHeight: "1.6" } },
        "由于浏览器安全限制，等待图片上传完成后需再点一次按钮完成写入剪贴板，粘贴到微信公众号编辑器即可正常显示全部图片。"
      )
    ),
    [
      el("button", { type: "button", class: "btn btn-sm", onClick: closeModal }, "关闭"),
      copyBtn,
    ]
  );
}

function openWeChatLocalImageCopyGuideModal({
  localCount,
  reasonText,
  html,
  plainText,
  onPublish,
  onExportImages,
}) {
  const actions = [];
  if (onPublish) {
    actions.push(el("button", {
      type: "button",
      class: "btn btn-sm btn-primary",
      onClick: () => {
        closeModal();
        onPublish();
      },
    }, "🚀 发布到公众号草稿箱"));
  }
  const copyNoImgBtn = el("button", {
    type: "button",
    class: "btn btn-sm" + (onPublish ? "" : " btn-primary"),
    onClick: async () => {
      const cleaned = rewriteHtmlImagesForWeChat(html, {}, { stripUnresolvedLocal: true });
      const ok = await copyRichHTMLToClipboard(cleaned.html, plainText, { silent: true });
      closeModal();
      if (ok) {
        toast(`已复制纯排版富文本（已将 ${cleaned.strippedCount} 处本地图改为占位提示），可配合配图包拖入公众号`);
      } else {
        toast("复制失败，请切换到「内联 HTML」手动复制");
      }
    },
  }, "📋 仅复制排版（不含本地图）");
  actions.push(copyNoImgBtn);
  if (onExportImages) {
    actions.push(el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: () => {
        onExportImages();
      },
    }, "🖼 导出配图包"));
  }
  actions.push(el("button", {
    type: "button",
    class: "btn btn-sm",
    title: "直接复制原 HTML 可能带本地图片路径，粘贴到微信公众号会显示图片加载失败（仅适合本地预览或自查）",
    onClick: async () => {
      const ok = await copyRichHTMLToClipboard(html, plainText, { silent: true });
      closeModal();
      if (ok) toast("已复制原 HTML（可能带本地图片路径，直接粘贴到公众号会显示图片加载失败）");
    },
  }, "仍复制原 HTML"));

  showModal(
    `含 ${localCount} 张本地配图 · 公众号粘贴提示`,
    el("div", { class: "col", style: { gap: "10px" } },
      el("p", { style: { margin: 0, lineHeight: "1.6" } },
        "微信公众号编辑器无法读取电脑上的本地图片地址；直接复制原 HTML 可能带本地路径，粘贴到公众号后会显示图片加载失败。"
      ),
      reasonText
        ? el("p", {
            class: "muted",
            style: {
              margin: 0,
              fontSize: "12.5px",
              lineHeight: "1.55",
              padding: "8px 10px",
              borderRadius: "8px",
              background: "var(--surface-2, #f5f0e8)",
            },
          }, `自动上传未完成：${reasonText}`)
        : null,
      el("p", { class: "muted", style: { margin: 0, fontSize: "12px", lineHeight: "1.6" } },
        "自动上传本地图需要保持扩展已连接，且 Chrome / Edge 已登录公众号后台。更新后无需重装，在 Chrome 扩展页点 ↻ 刷新即可；微信内置浏览器不支持扩展，请使用 Chrome 或 Edge。完成后再点「复制富文本」即可自动上传配图并替换链接，也可以直接点击「发布到公众号草稿箱」。"
      ),
      el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } },
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: async () => {
            const ok = await copyText("chrome://extensions").catch(() => false);
            toast(ok
              ? "已复制 chrome://extensions：切到 Chrome / Edge 地址栏粘贴回车，找到「手绘风多平台发布助手」点 ↻ 刷新"
              : "请在 Chrome / Edge 地址栏输入 chrome://extensions，找到「手绘风多平台发布助手」点 ↻ 刷新");
          },
        }, "📋 复制扩展页地址"),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => {
            void import("./publish-modal.js")
              .then(({ openPublisherSetupModal }) => openPublisherSetupModal({}, { stacked: true }))
              .catch(() => toast("打开扩展安装指引失败"));
          },
        }, "🧩 扩展安装指引")
      )
    ),
    actions
  );
}

async function copyRichTextForWeChat({
  html,
  plainText,
  btnEl,
  onPublish,
  onExportImages,
}) {
  const localSrcs = collectLocalImgSrcsFromHtml(html);
  if (localSrcs.length === 0) {
    const cleaned = rewriteHtmlImagesForWeChat(html, {}, { stripUnresolvedLocal: false });
    await copyRichHTMLToClipboard(cleaned.html, plainText);
    return;
  }

  const origLabel = btnEl ? btnEl.textContent : "📋 复制富文本";
  if (btnEl) {
    btnEl.disabled = true;
    btnEl.textContent = `⏳ 上传配图 (${localSrcs.length})…`;
  }
  let res = null;
  let uploadErr = null;
  try {
    res = await api("POST", "/api/publisher/weixin/upload-images", { sources: localSrcs });
  } catch (err) {
    uploadErr = err;
  } finally {
    if (btnEl && btnEl.isConnected) {
      btnEl.disabled = false;
      btnEl.textContent = origLabel;
    }
  }

  if (uploadErr || !res?.ok) {
    const reason = uploadErr?.message || "自动上传本地图需要保持扩展已连接（更新后点 ↻ 刷新），且 Chrome / Edge 已登录公众号后台";
    openWeChatLocalImageCopyGuideModal({
      localCount: localSrcs.length,
      reasonText: reason,
      html,
      plainText,
      onPublish,
      onExportImages,
    });
    return;
  }

  const urlMap = res.urlMap || {};
  const missingCount = Array.isArray(res.missing) ? res.missing.length : 0;
  const errorEntries = res.errors && typeof res.errors === "object"
    ? Object.values(res.errors).map((v) => String(v || "").trim()).filter(Boolean)
    : [];
  const uniqueErrReasons = Array.from(new Set(errorEntries)).slice(0, 2);
  const rewritten = rewriteHtmlImagesForWeChat(html, urlMap, { stripUnresolvedLocal: missingCount > 0 });
  const uploadedCnt = Number(res.uploaded || 0);
  const cachedCnt = Number(res.cached || 0);
  const readyCount = rewritten.replacedCount;
  const parts = [];
  if (uploadedCnt > 0) parts.push(`已上传 ${uploadedCnt} 张`);
  if (cachedCnt > 0) parts.push(`复用已传 ${cachedCnt} 张`);
  if (rewritten.strippedCount > 0) {
    const reasonSuffix = uniqueErrReasons.length ? `（原因：${uniqueErrReasons.join("；")}）` : "";
    if (errorEntries.length > 0 && missingCount > errorEntries.length) {
      const localMissingCnt = missingCount - errorEntries.length;
      parts.push(`${errorEntries.length} 张上传失败、${localMissingCnt} 张未找到本地文件（共 ${rewritten.strippedCount} 处已改占位提示）${reasonSuffix}`);
    } else if (errorEntries.length > 0) {
      parts.push(`${rewritten.strippedCount} 张上传失败已改占位提示${reasonSuffix}`);
    } else {
      parts.push(`${rewritten.strippedCount} 张未找到本地文件已改占位提示`);
    }
  }
  const summary = parts.length
    ? `配图处理完成（${parts.join("，")}），共就绪 ${readyCount} 张公众号可用图片。`
    : `已处理 ${readyCount} 张公众号可用图片。`;

  const copied = await copyRichHTMLToClipboard(rewritten.html, plainText, { silent: true });
  if (copied) {
    inkFeedback(summary.replace(/。$/, "，可直接粘贴"), { icon: "copy", tone: "seal" });
  } else {
    openWeChatCopyReadyModal(rewritten.html, plainText, summary);
  }
}

export function createArticleTypesetController(opts) {
  const {
    getTitle,
    getContent,
    getSlots,
    getActivePath,
    getSkills,
    setSkills,
    getModelsInfo,
    getDefaultTextModel,
    isAiDrawerOpen,
    onToggleAiDrawer,
    onApplyMarkdown,
    onPublish,
    onExport,
  } = opts;

  let cfg = loadTypesetConfig();
  let customThemes = loadCustomTypesetThemes();
  let lastContainer = null;
  let lastAiContainer = null;

  // Ephemeral AI typesetting state scoped to current session/article
  let aiBusy = false;
  let aiBusyLabel = "";
  let aiBusyThemeId = "";
  let aiBusyElapsedSec = 0;
  let aiBusyTimer = null;
  let aiDesignTheme = null; // temporary AI-generated theme preview before saving
  let aiDesignSummary = "";
  let aiHtmlState = null; // { articleKey, templateHtml, imageMap, themeName, summary, skills, missingTokens, sourceSnapshot }
  let useAiHtmlInPreview = false;
  let inlineEditMode = false;
  let activePromptTextarea = null;

  function startAiBusy(label, themeId = "") {
    aiBusy = true;
    aiBusyLabel = label || "AI 正在排版中…";
    aiBusyThemeId = themeId || "";
    aiBusyElapsedSec = 0;
    if (aiBusyTimer) clearInterval(aiBusyTimer);
    aiBusyTimer = setInterval(() => {
      aiBusyElapsedSec += 1;
      document.querySelectorAll(".ic-ts-busy-sec").forEach((elNode) => {
        elNode.textContent = `${aiBusyElapsedSec}s`;
      });
    }, 1000);
    rerenderBoth();
  }

  function stopAiBusy() {
    aiBusy = false;
    aiBusyLabel = "";
    aiBusyThemeId = "";
    if (aiBusyTimer) {
      clearInterval(aiBusyTimer);
      aiBusyTimer = null;
    }
  }

  const currentArticleKey = () => {
    const active = String(getActivePath?.() || "").trim().replace(/\\/g, "/");
    if (active) return active;
    return `unsaved|${(getTitle?.() || "").slice(0, 40)}`;
  };
  function syncAiHtmlCacheForCurrentArticle() {
    const key = currentArticleKey();
    if (aiHtmlState && aiHtmlState.articleKey === key) return;
    const restored = loadPersistedAiHtmlState(key, getActivePath?.() || "");
    if (restored && restored.templateHtml) {
      aiHtmlState = restored;
      useAiHtmlInPreview = restored.useAiHtmlInPreview !== false;
      inlineEditMode = false;
    } else if (aiHtmlState && aiHtmlState.articleKey !== key) {
      aiHtmlState = null;
      useAiHtmlInPreview = false;
      inlineEditMode = false;
    }
  }
  const makeSourceSnapshot = (t, c) => `${String(t || "").trim()}\n---\n${String(c || "").replace(/\r\n/g, "\n").trim()}`;
  const isAiHtmlStale = () => {
    if (!hasValidAiHtml() || !aiHtmlState?.sourceSnapshot) return false;
    return makeSourceSnapshot(getTitle?.(), getContent?.()) !== aiHtmlState.sourceSnapshot;
  };

  function dehydrateEditedPreviewHtml(editedRoot, imageMap, theme, cfgObj) {
    const clone = editedRoot.cloneNode(true);
    // Restore {{IMG_N}} tokens on <img> elements
    const imgs = Array.from(clone.querySelectorAll("img"));
    const byUrl = new Map();
    (imageMap || []).forEach((item) => {
      if (item.previewSrc && item.token) byUrl.set(item.previewSrc, item.token);
    });
    imgs.forEach((imgEl) => {
      const explicitTok = imgEl.getAttribute("data-ts-token");
      const rawSrc = imgEl.getAttribute("src") || "";
      const tok = explicitTok || byUrl.get(rawSrc) || "";
      if (tok) imgEl.setAttribute("src", tok);
      imgEl.removeAttribute("data-ts-token");
    });
    let out = clone.innerHTML.trim();
    // Re-tokenize theme palette hex colors back to semantic {{TOKEN}} placeholders so skin switching keeps working
    const t = theme || TYPESET_THEMES[0];
    const safeCfg = { ...DEFAULT_CFG, ...(cfgObj || {}) };
    const accent = safeCfg.accentOverride || t.accent;
    const esc = (s) => String(s || "").replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
    const colorPairs = [
      [accent, "{{ACCENT}}", false],
      [t.quoteBg, "{{QUOTE_BG}}", true],
      [t.tableHeadBg, "{{TABLE_HEAD_BG}}", true],
      [t.border, "{{BORDER}}", false],
      [t.codeBg, "{{CODE_BG}}", true],
      [t.codeText, "{{CODE_TEXT}}", false],
      [t.muted, "{{MUTED}}", false],
      [t.text, "{{TEXT}}", false],
      [t.bg, "{{BG}}", true],
    ];
    const seen = new Set();
    for (const [hexRaw, tok, bgOnly] of colorPairs) {
      const hex = String(hexRaw || "").trim().toLowerCase();
      if (!/^#(?:[0-9a-f]{3}|[0-9a-f]{6})$/.test(hex) || seen.has(hex)) continue;
      if ((hex === "#ffffff" || hex === "#fff") && !bgOnly) continue;
      seen.add(hex);
      if (bgOnly) {
        out = out.replace(new RegExp(`(background(?:-color)?\\s*:\\s*)${esc(hex)}\\b`, "gi"), `$1${tok}`);
      } else {
        out = out.replace(new RegExp(`${esc(hex)}\\b`, "gi"), tok);
      }
    }
    return out;
  }

  function openInlineBlockEditor(blockEl, container) {
    const oldText = String(blockEl?.textContent || "").replace(/\s+/g, " ").trim();
    if (!oldText) return;
    const ta = el("textarea", {
      class: "input",
      rows: "5",
      style: { width: "100%", fontSize: "13px", lineHeight: "1.65" },
    });
    ta.value = oldText;
    const saveEdit = () => {
      const nextText = ta.value.trim();
      if (!nextText || nextText === oldText) {
        closeModal();
        return;
      }
      const md = String(getContent?.() || "").replace(/\r\n/g, "\n");
      let nextMd = "";
      if (md.includes(oldText)) {
        nextMd = md.replace(oldText, nextText);
      } else {
        // Fuzzy line-by-line match ignoring inline Markdown markers (*, _, `)
        const stripMd = (s) => s.replace(/^#{1,6}\s+/, "").replace(/^>\s?/, "").replace(/^[-*+]\s+/, "").replace(/^\d+\.\s+/, "").replace(/[*_`~]/g, "").replace(/\s+/g, " ").trim();
        const lines = md.split("\n");
        const hitIdx = lines.findIndex((ln) => stripMd(ln) === oldText);
        if (hitIdx >= 0) {
          const origLine = lines[hitIdx];
          const prefixMatch = origLine.match(/^(\s*(?:#{1,6}\s+|>\s?|[-*+]\s+|\d+\.\s+)?)/);
          const prefix = prefixMatch ? prefixMatch[1] : "";
          lines[hitIdx] = prefix + nextText;
          nextMd = lines.join("\n");
        }
      }
      if (!nextMd) {
        toast("未在 Markdown 原文中精确定位到该段（可能含跨段格式），请切回正文微调");
        return;
      }
      onApplyMarkdown?.(nextMd);
      closeModal();
      render(container);
      pulseAnchor();
    };
    showModal("✏️ 修改当前段落文字（同步写回正文）", el("div", { class: "col", style: { gap: "8px" } },
      el("p", { class: "muted", style: { margin: 0, fontSize: "12px" } }, "保存后直接更新 Markdown 原文并即时刷新当前排版，无需重排。"),
      ta
    ), [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
      el("button", { type: "button", class: "btn btn-primary", onClick: saveEdit }, "保存并刷新排版"),
    ]);
    setTimeout(() => { ta.focus(); ta.setSelectionRange(ta.value.length, ta.value.length); }, 30);
  }

  async function runSyncAiHtml(container) {
    if (aiBusy || !hasValidAiHtml()) return;
    const title = getTitle?.() || "";
    const content = getContent?.() || "";
    const activeFile = getActivePath?.() || "";
    const slots = getSlots?.() || [];
    const textModelRef = cfg.textModelRef || getDefaultTextModel?.() || "";
    const curTheme = aiDesignTheme || getAllTypesetThemes().find((t) => t.id === cfg.themeId) || TYPESET_THEMES[0];
    const { markdown: tokenizedMd, imageMap } = prepareTokenizedMarkdownForAiHtml(content, slots, activeFile);

    startAiBusy(`正在将最新正文同步到「${aiHtmlState.themeName || curTheme.name}」版式…`, curTheme.id);
    try {
      const res = await api("POST", "/api/article/typeset", {
        title,
        content: tokenizedMd,
        mode: "sync_html",
        previousHtml: aiHtmlState.templateHtml,
        blueprint: aiHtmlState.blueprint || undefined,
        skillIds: Array.isArray(cfg.skillIds) ? cfg.skillIds : [],
        textModelRef,
        currentTheme: {
          id: curTheme.id,
          name: curTheme.name,
          desc: curTheme.desc || "",
          accent: cfg.accentOverride || curTheme.accent,
          bg: curTheme.bg,
          text: curTheme.text,
          muted: curTheme.muted,
          quoteBg: curTheme.quoteBg,
          tableHeadBg: curTheme.tableHeadBg,
          border: curTheme.border,
          codeBg: curTheme.codeBg,
          codeText: curTheme.codeText,
          headingStyle: cfg.headingStyle === "theme" ? curTheme.headingStyle : cfg.headingStyle,
          fontFamily: curTheme.fontFamily,
          fontSize: cfg.fontSize,
          lineHeight: cfg.lineHeight,
          imgRadius: cfg.imgRadius,
          imgShadow: cfg.imgShadow,
        },
        imageTokens: imageMap.map((im) => im.token),
      });
      const htmlTpl = String(res?.html || "").trim();
      if (!htmlTpl) throw new Error("AI 未返回同步后的有效 HTML");
      aiHtmlState = {
        ...aiHtmlState,
        articleKey: currentArticleKey(),
        templateHtml: htmlTpl,
        imageMap,
        themeName: res.themeName || aiHtmlState.themeName || "AI 定制排版",
        summary: res.summary || "已将最新正文同步到当前版式",
        missingTokens: Array.isArray(res.missingImageTokens) ? res.missingImageTokens : [],
        blueprint: res.blueprint && typeof res.blueprint === "object" ? res.blueprint : aiHtmlState.blueprint || null,
        sourceSnapshot: makeSourceSnapshot(title, content),
      };
      useAiHtmlInPreview = true;
      inlineEditMode = false;
      savePersistedAiHtmlState(aiHtmlState, useAiHtmlInPreview);
      inkFeedback("已同步最新正文");
    } catch (e) {
      toast(e?.message || "同步正文到当前版式失败");
    } finally {
      stopAiBusy();
      if (container && container.isConnected) render(container);
      else rerenderBoth();
    }
  }

  function persist() {
    saveTypesetConfig(cfg);
  }

  function recordRecentInstruction(raw) {
    const text = String(raw || "").trim();
    if (!text) return;
    const prev = Array.isArray(cfg.recentInstructions) ? cfg.recentInstructions : [];
    cfg.recentInstructions = [text, ...prev.filter((x) => x !== text)].slice(0, 6);
  }

  function buildLocalStyleSkillDraft(htmlState, theme) {
    const t = theme || TYPESET_THEMES[0];
    const effAccent = cfg.accentOverride || t.accent;
    const snippet = String(htmlState?.templateHtml || "").slice(0, 1400);
    const parts = [
      `# ${htmlState?.themeName || "自定义 AI 排版风格"}`,
      "",
      "## 视觉与版式要点",
      `- 风格简介：${htmlState?.summary || "AI 定制微信公众号长文版式"}`,
      `- 搭配皮肤：${t.name}（强调色使用 {{ACCENT}}，默认 ${effAccent}；底色 {{BG}}；正文 {{TEXT}}；引用底色 {{QUOTE_BG}}；边框 {{BORDER}}）`,
      `- 阅读参数：正文字号 {{FONT_SIZE}}（默认 ${cfg.fontSize}px），行高 {{LINE_HEIGHT}}（默认 ${cfg.lineHeight}），配图圆角 {{IMG_RADIUS}}（默认 ${cfg.imgRadius}px）。`,
    ];
    if (cfg.aiInstruction && cfg.aiInstruction.trim()) {
      parts.push(`- 核心提示词要求：${cfg.aiInstruction.trim()}`);
    }
    parts.push(
      "",
      "## 动态换肤规范",
      "- 所有颜色与排版参数请优先使用 {{ACCENT}}、{{BG}}、{{TEXT}}、{{MUTED}}、{{QUOTE_BG}}、{{TABLE_HEAD_BG}}、{{BORDER}}、{{FONT_SIZE}}、{{LINE_HEIGHT}}、{{IMG_RADIUS}}、{{IMG_SHADOW}}，以便后续自由换肤与调色。",
      "- 严格保留文章全部文字与 {{IMG_N}} 图片占位符。",
      "",
      "## 参考版式 HTML 结构片段（仅复用其组件结构，不要照搬原文章文字）",
      "```html",
      snippet,
      "```"
    );
    return parts.join("\n");
  }

  function openSaveAiStyleModal(activeTheme, container) {
    if (!hasValidAiHtml()) {
      toast("请先运行「AI 深度 HTML」排版后再保存风格");
      return;
    }
    const baseTheme = activeTheme || TYPESET_THEMES[0];
    const effAccent = cfg.accentOverride || baseTheme.accent;

    const nameIn = el("input", {
      class: "input",
      type: "text",
      value: aiHtmlState.themeName || `${baseTheme.name} · AI版式`,
      placeholder: "给这套满意的 AI 风格起个名字（4-12字）",
    });
    const descIn = el("input", {
      class: "input",
      type: "text",
      value: aiHtmlState.summary || `复刻「${aiHtmlState.themeName || "AI 定制"}」版式与结构`,
      placeholder: "一句话描述这套风格的视觉亮点",
    });
    const contentIn = el("textarea", {
      class: "input",
      rows: "11",
      style: { fontFamily: "var(--mono)", fontSize: "12px", lineHeight: "1.55", resize: "vertical" },
    });
    contentIn.value = buildLocalStyleSkillDraft(aiHtmlState, baseTheme);

    let userEditedSkill = false;
    contentIn.addEventListener("input", () => { userEditedSkill = true; });
    let userEditedName = false;
    nameIn.addEventListener("input", () => { userEditedName = true; });
    let userEditedDesc = false;
    descIn.addEventListener("input", () => { userEditedDesc = true; });

    const extractBadge = el("span", { class: "badge badge-accent", style: { fontSize: "11px" } }, "✨ AI 正在提炼可复用规范…");
    const runExtract = async (forceOverwrite = false) => {
      extractBadge.textContent = "✨ AI 正在提炼可复用规范…";
      try {
        const res = await api("POST", "/api/article/typeset", {
          title: aiHtmlState.themeName || "",
          content: aiHtmlState.templateHtml || "",
          mode: "extract_skill",
          instruction: cfg.aiInstruction || "",
          textModelRef: cfg.textModelRef || getDefaultTextModel?.() || "",
          currentTheme: {
            name: baseTheme.name,
            accent: effAccent,
            bg: baseTheme.bg,
            text: baseTheme.text,
            quoteBg: baseTheme.quoteBg,
            border: baseTheme.border,
            fontSize: cfg.fontSize,
            lineHeight: cfg.lineHeight,
          },
        });
        if (!contentIn.isConnected) return;
        if (res?.skillContent && (forceOverwrite || !userEditedSkill)) {
          contentIn.value = res.skillContent;
        }
        if (res?.name && (forceOverwrite || !userEditedName)) {
          nameIn.value = res.name;
        }
        if (res?.description && (forceOverwrite || !userEditedDesc)) {
          descIn.value = res.description;
        }
        extractBadge.textContent = "✓ AI 已提炼为可复用排版规范";
      } catch {
        if (!contentIn.isConnected) return;
        extractBadge.textContent = "已生成基础复刻模板（可直接保存）";
      }
    };

    const savePresetCb = el("input", { type: "checkbox", checked: true });
    savePresetCb.checked = true;

    const saveBtn = el("button", { type: "button", class: "btn btn-primary" }, "💾 保存此风格（下次复用）");
    saveBtn.addEventListener("click", async () => {
      const nameVal = nameIn.value.trim();
      const descVal = descIn.value.trim() || "从满意的 AI 排版保存的可复用风格";
      const contentVal = contentIn.value.trim();
      if (!nameVal) {
        toast("请先填写风格名称");
        nameIn.focus();
        return;
      }
      if (!contentVal) {
        toast("排版规范内容不能为空");
        contentIn.focus();
        return;
      }
      saveBtn.disabled = true;
      saveBtn.textContent = "保存中…";
      try {
        const slug = nameVal.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "");
        const skillId = `typeset-ai-${slug ? slug.slice(0, 18) + "-" : ""}${Date.now().toString(36)}`;
        const res = await api("POST", "/api/skills/install", {
          id: skillId,
          name: nameVal,
          description: descVal,
          content: contentVal,
        });
        const created = res?.skill;
        await refreshSkillsFromServer();

        const finalSkillId = created?.id || skillId;
        const nextSkills = new Set(cfg.skillIds || []);
        nextSkills.add(finalSkillId);
        cfg.skillIds = Array.from(nextSkills);

        if (savePresetCb.checked) {
          const savedPreset = {
            ...baseTheme,
            id: `custom_ai_${Date.now().toString(36)}`,
            name: nameVal,
            desc: descVal,
            accent: effAccent,
            fontSize: cfg.fontSize,
            lineHeight: cfg.lineHeight,
            headingStyle: cfg.headingStyle === "theme" ? baseTheme.headingStyle : cfg.headingStyle,
            imgRadius: cfg.imgRadius,
            imgShadow: cfg.imgShadow,
            showCaption: cfg.showCaption,
            linkMode: cfg.linkMode,
            isCustom: true,
            isAiStyle: true,
            linkedSkillId: finalSkillId,
            linkedInstruction: (cfg.aiInstruction || "").trim(),
          };
          customThemes = [savedPreset, ...customThemes.filter((x) => x.name !== savedPreset.name)];
          saveCustomTypesetThemes(customThemes);
          cfg.themeId = savedPreset.id;
          cfg.accentOverride = "";
        }
        persist();
        closeModal();
        inkFeedback("已保存 AI 风格", { tone: "seal" });
        if (container && container.isConnected) render(container);
      } catch (e) {
        toast("保存失败：" + (e?.message || e));
        saveBtn.disabled = false;
        saveBtn.textContent = "💾 保存此风格（下次复用）";
      }
    });

    showModal("保存满意的 AI 排版风格（下次复用）", el("div", { class: "col", style: { gap: "10px" } },
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
        extractBadge,
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => runExtract(true),
        }, "🔄 重新 AI 提炼")
      ),
      el("div", { class: "field" }, el("label", null, "风格名称"), nameIn),
      el("div", { class: "field" }, el("label", null, "风格简介"), descIn),
      el("div", { class: "field" },
        el("label", null, "可复用排版 Skill 规范（将自动保存为本地 Skill）"),
        contentIn
      ),
      el("label", { class: "ic-obs-check-lbl" },
        savePresetCb,
        el("span", null, "同时存为左侧「★ 我的风格」快捷卡片（记住配色/字号 + 绑定此 Skill，新文章点 ✨ 一键复刻）")
      )
    ), [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
      saveBtn,
    ]);

    void runExtract(false);
  }

  function resolveSkillsList() {
    return Array.isArray(getSkills?.()) ? getSkills() : [];
  }

  async function refreshSkillsFromServer() {
    const res = await api("GET", "/api/skills").catch(() => ({ items: [] }));
    const next = (res.items || []).filter((sk) => sk.enabled !== false);
    setSkills?.(next);
    return next;
  }

  function hasValidAiHtml() {
    syncAiHtmlCacheForCurrentArticle();
    return Boolean(aiHtmlState && aiHtmlState.templateHtml && aiHtmlState.articleKey === currentArticleKey());
  }

  function openCustomSkillEditorModal(existingSkill = null) {
    const isEdit = Boolean(existingSkill && existingSkill.id);
    const nameIn = el("input", {
      class: "input",
      type: "text",
      placeholder: "如：我的科技专栏公众号排版",
      value: isEdit ? (existingSkill.name || existingSkill.id) : "",
      disabled: isEdit,
    });
    const descIn = el("input", {
      class: "input",
      type: "text",
      placeholder: "一句话说明排版风格与适用场景（可选）",
      value: isEdit ? (existingSkill.description || "") : "",
      disabled: isEdit,
    });
    const contentIn = el("textarea", {
      class: "input",
      rows: "12",
      style: { fontFamily: "var(--mono)", fontSize: "12.5px", lineHeight: "1.6", resize: "vertical" },
      placeholder: "输入你的公众号排版 Skill 规则（Markdown 格式，描述配色、标题样式、金句卡片、段距、文末样式等）…",
    });
    contentIn.value = isEdit
      ? (existingSkill.content || "")
      : CUSTOM_TYPESET_SKILL_TEMPLATE;

    const saveBtn = el("button", { type: "button", class: "btn btn-primary" }, isEdit ? "保存修改" : "创建并挂载此排版 Skill");
    saveBtn.addEventListener("click", async () => {
      const contentVal = contentIn.value.trim();
      const nameVal = nameIn.value.trim();
      if (!isEdit && !nameVal) {
        toast("请先填写排版 Skill 名称");
        nameIn.focus();
        return;
      }
      if (!contentVal) {
        toast("请填写排版规范正文");
        contentIn.focus();
        return;
      }
      saveBtn.disabled = true;
      saveBtn.textContent = "保存中…";
      try {
        if (isEdit) {
          await api("PATCH", `/api/skills/${encodeURIComponent(existingSkill.id)}`, { content: contentVal });
          await refreshSkillsFromServer();
          inkFeedback("已更新排版 Skill", { tone: "seal" });
        } else {
          const slug = nameVal.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "");
          const id = `typeset-${slug ? slug.slice(0, 20) + "-" : ""}${Date.now().toString(36)}`;
          const res = await api("POST", "/api/skills/install", {
            id,
            name: nameVal,
            description: descIn.value.trim() || "自定义公众号排版规范",
            content: contentVal,
          });
          const created = res?.skill;
          await refreshSkillsFromServer();
          if (created?.id) {
            const set = new Set(cfg.skillIds || []);
            set.add(created.id);
            cfg.skillIds = Array.from(set);
            persist();
          }
          inkFeedback("已创建排版 Skill", { tone: "seal" });
        }
        closeModal();
        if (lastContainer) render(lastContainer);
      } catch (e) {
        toast("保存失败：" + (e?.message || e));
        saveBtn.disabled = false;
        saveBtn.textContent = isEdit ? "保存修改" : "创建并挂载此排版 Skill";
      }
    });

    const formBody = el("div", { class: "col", style: { gap: "10px" } },
      el("div", { class: "field" }, el("label", null, "Skill 名称"), nameIn),
      el("div", { class: "field" }, el("label", null, "风格简介（可选）"), descIn),
      el("div", { class: "field" },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
          el("label", null, "排版规范指令（SKILL.md 内容）"),
          !isEdit ? el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => { contentIn.value = CUSTOM_TYPESET_SKILL_TEMPLATE; },
          }, "恢复示例模板") : null
        ),
        contentIn
      ),
      el("div", { class: "muted", style: { fontSize: "11.5px", lineHeight: "1.5" } },
        "提示：保存后会成为正式本地 Skill，不仅能在排版台被 AI 辅助排版调用，也可在「文章 AI 助手」与「对话」中复用。"
      )
    );

    showModal(
      isEdit ? `编辑排版 Skill：${existingSkill.name || existingSkill.id}` : "新建自定义排版 Skill",
      formBody,
      [
        el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
        saveBtn,
      ]
    );
    if (!isEdit) nameIn.focus();
    else contentIn.focus();
  }

  async function runAiTypeset(container) {
    if (aiBusy) return;
    const title = getTitle?.() || "";
    const content = getContent?.() || "";
    const slots = getSlots?.() || [];
    const activeFile = getActivePath?.() || "";
    if (!content.trim() && !title.trim()) {
      toast("请先打开或输入文章内容");
      return;
    }

    const mode = cfg.aiMode || "design";
    const textModelRef = cfg.textModelRef || getDefaultTextModel?.() || "";
    const skillIds = Array.isArray(cfg.skillIds) ? cfg.skillIds : [];

    // Always capture the latest textarea value (including IME input) and NEVER clear it (#308).
    if (activePromptTextarea && activePromptTextarea.isConnected) {
      cfg.aiInstruction = activePromptTextarea.value;
    }
    recordRecentInstruction(cfg.aiInstruction);
    persist();

    const curThemeForLabel = aiDesignTheme || getAllTypesetThemes().find((t) => t.id === cfg.themeId) || TYPESET_THEMES[0];
    const busyLabel = mode === "html"
      ? `正在按「${curThemeForLabel.name}」设计版式蓝图并渲染 HTML…`
      : (mode === "markdown"
        ? "AI 正在优化文章分段与层级结构…"
        : `正在为当前文章智能设计配色与主题参数…`);
    startAiBusy(busyLabel, mode === "html" ? curThemeForLabel.id : "");

    try {
      if (mode === "design") {
        const curTheme = aiDesignTheme || getAllTypesetThemes().find((t) => t.id === cfg.themeId) || TYPESET_THEMES[0];
        const res = await api("POST", "/api/article/typeset", {
          title,
          content,
          mode: "design",
          instruction: cfg.aiInstruction || "",
          skillIds,
          textModelRef,
          currentTheme: {
            name: curTheme.name,
            accent: cfg.accentOverride || curTheme.accent,
            bg: curTheme.bg,
            headingStyle: cfg.headingStyle === "theme" ? curTheme.headingStyle : cfg.headingStyle,
            fontSize: cfg.fontSize,
            lineHeight: cfg.lineHeight,
          },
        });
        const t = res?.theme;
        if (!t) throw new Error("未收到有效排版主题参数");
        aiDesignTheme = { ...t, id: `ai_preview_${Date.now().toString(36)}` };
        aiDesignSummary = res.summary || "AI 已生成定制主题";
        cfg.accentOverride = "";
        cfg.fontSize = Number(t.fontSize) || cfg.fontSize;
        cfg.lineHeight = Number(t.lineHeight) || cfg.lineHeight;
        cfg.headingStyle = t.headingStyle || "theme";
        cfg.imgRadius = Number.isFinite(Number(t.imgRadius)) ? Number(t.imgRadius) : cfg.imgRadius;
        if (typeof t.imgShadow === "boolean") cfg.imgShadow = t.imgShadow;
        if (typeof t.showCaption === "boolean") cfg.showCaption = t.showCaption;
        if (t.linkMode === "accent" || t.linkMode === "plain") cfg.linkMode = t.linkMode;
        useAiHtmlInPreview = false;
        persist();
        pulseAnchor();
      } else if (mode === "html") {
        const curTheme = aiDesignTheme || getAllTypesetThemes().find((t) => t.id === cfg.themeId) || TYPESET_THEMES[0];
        const { markdown: tokenizedMd, imageMap } = prepareTokenizedMarkdownForAiHtml(content, slots, activeFile);
        const res = await api("POST", "/api/article/typeset", {
          title,
          content: tokenizedMd,
          mode: "html",
          instruction: cfg.aiInstruction || "",
          skillIds,
          textModelRef,
          currentTheme: {
            id: curTheme.id,
            name: curTheme.name,
            desc: curTheme.desc || "",
            accent: cfg.accentOverride || curTheme.accent,
            bg: curTheme.bg,
            text: curTheme.text,
            muted: curTheme.muted,
            quoteBg: curTheme.quoteBg,
            tableHeadBg: curTheme.tableHeadBg,
            border: curTheme.border,
            codeBg: curTheme.codeBg,
            codeText: curTheme.codeText,
            headingStyle: cfg.headingStyle === "theme" ? curTheme.headingStyle : cfg.headingStyle,
            fontFamily: curTheme.fontFamily,
            fontSize: cfg.fontSize,
            lineHeight: cfg.lineHeight,
            imgRadius: cfg.imgRadius,
            imgShadow: cfg.imgShadow,
          },
          imageTokens: imageMap.map((im) => im.token),
        });
        const htmlTpl = String(res?.html || "").trim();
        if (!htmlTpl) throw new Error("AI 未返回有效 HTML");
        aiHtmlState = {
          articleKey: currentArticleKey(),
          templateHtml: htmlTpl,
          imageMap,
          themeName: res.themeName || "AI 定制排版",
          summary: res.summary || "已完成 AI 公众号深度排版",
          skills: (res.usedSkills || []).map((s) => s.name || s.id).filter(Boolean),
          missingTokens: Array.isArray(res.missingImageTokens) ? res.missingImageTokens : [],
          blueprint: res.blueprint && typeof res.blueprint === "object" ? res.blueprint : null,
          sourceSnapshot: makeSourceSnapshot(title, content),
        };
        useAiHtmlInPreview = true;
        inlineEditMode = false;
        savePersistedAiHtmlState(aiHtmlState, useAiHtmlInPreview);
        toast(
          aiHtmlState.missingTokens.length
            ? `✨ AI 深度排版完成（已自动补回 ${aiHtmlState.missingTokens.length} 张配图，左侧可自由换肤调色）`
            : `✨ AI 深度排版完成，左侧可随时切换主题皮肤与强调主色`
        );
      } else if (mode === "markdown") {
        const res = await api("POST", "/api/article/typeset", {
          title,
          content,
          mode: "markdown",
          instruction: cfg.aiInstruction || "",
          skillIds,
          textModelRef,
        });
        const nextMd = String(res?.markdown || "").trim();
        if (!nextMd) throw new Error("AI 未返回优化后的 Markdown");
        const sum = res.summary || "已完成段落拆分与层级结构优化";
        showModal("AI 优化分段与排版结构", el("div", { class: "col", style: { gap: "10px" } },
          el("div", { class: "badge badge-accent", style: { alignSelf: "flex-start" } }, `✨ ${sum}`),
          el("div", { class: "muted", style: { fontSize: "12px" } }, "确认后将更新当前文章 Markdown（可在编辑器中 Ctrl+Z 撤销），并立即在排版台刷新预览："),
          el("pre", {
            class: "mono",
            style: {
              margin: "0",
              maxHeight: "360px",
              overflow: "auto",
              padding: "12px",
              borderRadius: "8px",
              border: "1px solid var(--line)",
              background: "var(--paper)",
              whiteSpace: "pre-wrap",
              fontSize: "12px",
              lineHeight: "1.6",
            },
          }, nextMd)
        ), [
          el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
          el("button", {
            type: "button",
            class: "btn btn-primary",
            onClick: () => {
              onApplyMarkdown?.(nextMd);
              closeModal();
              inkFeedback("已应用到正文", { tone: "seal" });
              if (lastContainer) render(lastContainer);
            },
          }, "✓ 应用到文章正文"),
        ]);
      }
    } catch (e) {
      toast("AI 辅助排版失败：" + (e?.message || e));
    } finally {
      stopAiBusy();
      if (container && container.isConnected) render(container);
      else rerenderBoth();
    }
  }

  function rerenderBoth() {
    if (lastContainer && lastContainer.isConnected) render(lastContainer);
    else if (lastAiContainer && lastAiContainer.isConnected) renderAiPanel(lastAiContainer);
  }

  function renderAiPanel(aiContainer) {
    if (!aiContainer) return;
    lastAiContainer = aiContainer;
    const prevScroll = aiContainer.querySelector(".ic-ts-ai-drawer-body")?.scrollTop || 0;
    const wasFocused = activePromptTextarea && document.activeElement === activePromptTextarea;
    const selStart = wasFocused ? activePromptTextarea.selectionStart : null;
    const selEnd = wasFocused ? activePromptTextarea.selectionEnd : null;

    clear(aiContainer);

    customThemes = loadCustomTypesetThemes();
    const allThemes = [...customThemes, ...TYPESET_THEMES];
    const activeTheme = aiDesignTheme || allThemes.find((t) => t.id === cfg.themeId) || TYPESET_THEMES[0];
    const aiHtmlReady = hasValidAiHtml();
    const showingAiHtml = aiHtmlReady && useAiHtmlInPreview;

    const skillsList = resolveSkillsList();
    const skillById = new Map(skillsList.map((s) => [s.id, s]));
    const activeSkillIds = (cfg.skillIds || []).filter((id) => skillById.has(id));

    const skillChipsWrap = el("div", { class: "ic-ts-skill-chips" });
    if (activeSkillIds.length) {
      activeSkillIds.forEach((sid) => {
        const sk = skillById.get(sid);
        if (!sk) return;
        const canEdit = !sk.builtin;
        skillChipsWrap.appendChild(el("span", { class: "ic-ts-skill-chip", title: sk.description || sk.id },
          el("button", {
            type: "button",
            class: "ic-ts-skill-chip-lbl",
            title: canEdit ? "点击查看 / 编辑此自定义排版 Skill" : (sk.description || sk.name),
            onClick: () => {
              if (canEdit) openCustomSkillEditorModal(sk);
              else toast(`内置 Skill「${sk.name}」：${sk.description || "只读"}`);
            },
          }, `⚡ ${sk.name || sk.id}${canEdit ? " ✎" : ""}`),
          el("button", {
            type: "button",
            class: "ic-ts-skill-chip-x",
            title: "移除此排版 Skill",
            onClick: () => {
              cfg.skillIds = (cfg.skillIds || []).filter((id) => id !== sid);
              persist();
              rerenderBoth();
            },
          }, "×")
        ));
      });
    } else {
      skillChipsWrap.appendChild(el("span", { class: "muted", style: { fontSize: "11.5px" } }, "未挂载排版 Skill（可选已有、从本机导入或直接新建）"));
    }

    const modInfo = getModelsInfo?.();
    const modelPicker = modInfo
      ? createTextModelPicker(modInfo, cfg.textModelRef || getDefaultTextModel?.() || "", "articleEdit", (val) => {
          cfg.textModelRef = val;
          persist();
        }, { allowEmpty: false })
      : null;

    const instrInput = el("textarea", {
      class: "input ic-ts-ai-input",
      rows: "4",
      placeholder: "输入你的排版要求（自动保留，不会清空）：如 杂志专栏感、二级标题用编号徽章、金句加柔和卡片、手机端段距透气…",
    });
    instrInput.value = cfg.aiInstruction || "";
    activePromptTextarea = instrInput;
    const syncPromptVal = () => {
      cfg.aiInstruction = instrInput.value;
      persist();
    };
    instrInput.addEventListener("input", syncPromptVal);
    instrInput.addEventListener("change", syncPromptVal);
    instrInput.addEventListener("blur", syncPromptVal);
    instrInput.addEventListener("compositionend", syncPromptVal);

    const recentList = Array.isArray(cfg.recentInstructions) ? cfg.recentInstructions : [];
    const promptMetaRow = el("div", { class: "ic-ts-prompt-bar" },
      el("span", { class: "muted", style: { fontSize: "11px" } }, "排版提示词（自动保留）"),
      cfg.aiInstruction ? el("button", {
        type: "button",
        class: "btn-link-inline",
        style: { fontSize: "11px" },
        onClick: () => {
          cfg.aiInstruction = "";
          instrInput.value = "";
          persist();
          renderAiPanel(aiContainer);
        },
      }, "清空") : null
    );
    const recentChipsRow = recentList.length ? el("div", { class: "ic-ts-recent-prompts" },
      el("span", { class: "muted", style: { fontSize: "11px", flexShrink: "0" } }, "最近："),
      ...recentList.map((txt) => {
        const shortTxt = Array.from(txt).length > 16 ? `${Array.from(txt).slice(0, 16).join("")}…` : txt;
        const isSame = (cfg.aiInstruction || "").trim() === txt;
        return el("button", {
          type: "button",
          class: "ic-ts-recent-chip" + (isSame ? " is-active" : ""),
          title: `点击填入：${txt}`,
          onClick: () => {
            cfg.aiInstruction = txt;
            instrInput.value = txt;
            persist();
            renderAiPanel(aiContainer);
          },
        }, shortTxt);
      })
    ) : null;

    const aiModeSeg = el("div", { class: "ic-ts-seg" },
      ...[
        ["design", "🎨 AI 配色主题"],
        ["html", "✨ AI 深度 HTML"],
        ["markdown", "📝 优化分段"],
      ].map(([v, lbl]) => el("button", {
        type: "button",
        class: "ic-ts-seg-btn" + ((cfg.aiMode || "design") === v ? " is-active" : ""),
        onClick: () => { cfg.aiMode = v; persist(); renderAiPanel(aiContainer); },
      }, lbl))
    );

    const runAiBtn = el("button", {
      type: "button",
      class: "btn btn-sm btn-primary",
      style: { width: "100%", justifyContent: "center", padding: "7px 12px" },
      disabled: aiBusy,
      onClick: () => runAiTypeset(lastContainer),
    }, aiBusy
      ? "⏳ AI 正在排版中…"
      : (cfg.aiMode === "html"
          ? "✨ AI 生成定制公众号 HTML"
          : (cfg.aiMode === "markdown" ? "✨ AI 优化分段与层级" : "✨ AI 智能配色与主题")));

    const aiDesignBanner = aiDesignTheme ? el("div", { class: "ic-ts-ai-banner" },
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px" } },
        el("strong", { style: { fontSize: "12px" } }, `✨ 预览中：${aiDesignTheme.name}`),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => {
            aiDesignTheme = null;
            aiDesignSummary = "";
            rerenderBoth();
          },
        }, "恢复")
      ),
      aiDesignSummary ? el("div", { class: "muted", style: { fontSize: "11.5px", lineHeight: "1.45" } }, aiDesignSummary) : null,
      el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        style: { width: "100%", justifyContent: "center", marginTop: "4px" },
        onClick: () => {
          const saved = {
            ...aiDesignTheme,
            id: `custom_${Date.now().toString(36)}`,
            fontSize: cfg.fontSize,
            lineHeight: cfg.lineHeight,
            imgRadius: cfg.imgRadius,
            imgShadow: cfg.imgShadow,
            showCaption: cfg.showCaption,
            linkMode: cfg.linkMode,
            linkedInstruction: (cfg.aiInstruction || "").trim(),
            isCustom: true,
          };
          customThemes = [saved, ...customThemes.filter((x) => x.name !== saved.name)];
          saveCustomTypesetThemes(customThemes);
          cfg.themeId = saved.id;
          cfg.accentOverride = "";
          aiDesignTheme = null;
          aiDesignSummary = "";
          persist();
          inkFeedback("已保存主题", { tone: "seal" });
          rerenderBoth();
        },
      }, "💾 存为我的自定义主题")
    ) : null;

    const aiHtmlSaveBanner = showingAiHtml ? el("div", { class: "ic-ts-ai-banner" },
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px" } },
        el("strong", { style: { fontSize: "12px" } }, `✨ 当前版式：${aiHtmlState.themeName}`),
        el("span", { class: "badge badge-accent", style: { fontSize: "10px" } }, `皮肤 · ${activeTheme.name}`)
      ),
      aiHtmlState.summary ? el("div", { class: "muted", style: { fontSize: "11.5px", lineHeight: "1.45" } }, aiHtmlState.summary) : null,
      el("div", { class: "muted", style: { fontSize: "11px", lineHeight: "1.45" } },
        "左侧可随时切换主题皮肤与主色/字号；满意这套 AI 风格可直接保存供新文章复用："
      ),
      el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        style: { width: "100%", justifyContent: "center", marginTop: "2px" },
        onClick: () => openSaveAiStyleModal(activeTheme, lastContainer),
      }, "💾 保存此 AI 风格（下次复用）")
    ) : null;

    const header = el("div", { class: "ic-cop-head" },
      el("div", { class: "ic-cop-head-title" },
        el("strong", null, "✨ AI 排版助手"),
        el("span", { class: "muted", style: { fontSize: "11.5px" } }, "结合皮肤与 Skill 智能排版")
      ),
      onToggleAiDrawer ? el("button", {
        type: "button",
        class: "btn btn-sm",
        title: "关闭右侧抽屉",
        onClick: () => onToggleAiDrawer(false),
      }, "✕") : null
    );

    const body = el("div", { class: "ic-ts-ai-drawer-body" },
      modelPicker ? el("div", { class: "ic-ts-sec" },
        el("div", { class: "ic-ts-sec-head" }, el("strong", null, "文本模型引擎")),
        modelPicker.el
      ) : null,
      el("div", { class: "ic-ts-sec" },
        el("div", { class: "ic-ts-sec-head" },
          el("strong", null, "排版 Skill（可自定义/导入）"),
          el("span", { class: "muted", style: { fontSize: "11px" } }, activeSkillIds.length ? `已选 ${activeSkillIds.length}` : "可选")
        ),
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
          el("button", {
            type: "button",
            class: "btn btn-sm",
            style: { flex: "1 1 auto" },
            onClick: () => openSharedSkillPickerModal({
              title: "选择排版 Skill（支持导入本机客户端 Skill）",
              selectedIds: cfg.skillIds || [],
              onChange: (ids, latestList) => {
                if (Array.isArray(latestList)) setSkills?.(latestList);
                cfg.skillIds = ids;
                persist();
                rerenderBoth();
              },
              onSkillsUpdated: (latestList) => {
                if (Array.isArray(latestList)) setSkills?.(latestList);
                rerenderBoth();
              },
            }),
          }, "⚡ 选择 / 导入 Skill"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            style: { flex: "1 1 auto" },
            onClick: () => openCustomSkillEditorModal(null),
          }, "＋ 新建自定义 Skill")
        ),
        skillChipsWrap
      ),
      el("div", { class: "ic-ts-sec" },
        el("div", { class: "ic-ts-sec-head" }, el("strong", null, "AI 排版模式")),
        aiModeSeg
      ),
      el("div", { class: "ic-ts-sec" },
        promptMetaRow,
        instrInput,
        recentChipsRow
      ),
      runAiBtn,
      aiDesignBanner,
      aiHtmlSaveBanner
    );

    aiContainer.append(header, body);
    body.scrollTop = prevScroll;
    if (wasFocused && instrInput.isConnected) {
      instrInput.focus({ preventScroll: true });
      if (typeof selStart === "number" && typeof selEnd === "number") {
        try { instrInput.setSelectionRange(selStart, selEnd); } catch {}
      }
    }
  }

  function render(container) {
    if (!container) return;
    lastContainer = container;
    // Preserve scroll positions across re-renders so clicking controls at the bottom NEVER jumps back to top (#308).
    const prevPanelScroll = container.querySelector(".ic-ts-panel")?.scrollTop || 0;
    const prevPreviewScroll = container.querySelector(".ic-ts-preview-scroll")?.scrollTop || 0;
    clear(container);

    customThemes = loadCustomTypesetThemes();
    const allThemes = [...customThemes, ...TYPESET_THEMES];
    const activeTheme = aiDesignTheme || allThemes.find((t) => t.id === cfg.themeId) || TYPESET_THEMES[0];
    const effectiveAccent = cfg.accentOverride || activeTheme.accent;

    const aiHtmlReady = hasValidAiHtml();
    const showingAiHtml = aiHtmlReady && useAiHtmlInPreview;

    const compiledHTML = showingAiHtml
      ? hydrateAiHtmlForPreview(aiHtmlState.templateHtml, aiHtmlState.imageMap, activeTheme, cfg)
      : compileWeChatInlineHTML({
          title: getTitle?.() || "",
          content: getContent?.() || "",
          slots: getSlots?.() || [],
          activeFile: getActivePath?.() || "",
          cfg,
          themeOverride: aiDesignTheme,
        });

    const skillsList = resolveSkillsList();
    const skillById = new Map(skillsList.map((s) => [s.id, s]));

    const mkSeg = (options, curVal, onPick) => el("div", { class: "ic-ts-seg" },
      ...options.map(([v, lbl]) => el("button", {
        type: "button",
        class: "ic-ts-seg-btn" + (curVal === v ? " is-active" : ""),
        onClick: () => { onPick(v); persist(); render(container); },
      }, lbl))
    );

    // ---- 2. Theme Picker (Custom + Built-in 10) ----
    // Works BOTH for standard rendering AND live re-skinning of AI HTML (#308)!
    const applySavedStyleExtras = (t, { forceInstruction = false } = {}) => {
      if (Number.isFinite(Number(t.fontSize))) cfg.fontSize = Number(t.fontSize);
      if (Number.isFinite(Number(t.lineHeight))) cfg.lineHeight = Number(t.lineHeight);
      if (Number.isFinite(Number(t.imgRadius))) cfg.imgRadius = Number(t.imgRadius);
      if (typeof t.imgShadow === "boolean") cfg.imgShadow = t.imgShadow;
      if (typeof t.showCaption === "boolean") cfg.showCaption = t.showCaption;
      if (t.linkMode === "accent" || t.linkMode === "plain") cfg.linkMode = t.linkMode;
      if (t.linkedSkillId && skillById.has(t.linkedSkillId)) {
        const nextSkills = new Set(cfg.skillIds || []);
        nextSkills.add(t.linkedSkillId);
        cfg.skillIds = Array.from(nextSkills);
      }
      if (t.linkedInstruction && (forceInstruction || !(cfg.aiInstruction || "").trim())) {
        cfg.aiInstruction = t.linkedInstruction;
      }
    };

    const themeGrid = el("div", { class: "ic-ts-theme-grid" },
      ...allThemes.map((t) => {
        const selected = !aiDesignTheme && t.id === cfg.themeId;
        const pickTheme = () => {
          cfg.themeId = t.id;
          cfg.accentOverride = "";
          aiDesignTheme = null;
          aiDesignSummary = "";
          if (t.isCustom) {
            applySavedStyleExtras(t, { forceInstruction: false });
          }
          persist();
          render(container);
        };
        const hasLinkedAi = Boolean(t.isCustom && (t.isAiStyle || t.linkedSkillId));
        const card = el("div", {
          class: "ic-ts-theme-card" + (selected ? " is-active" : ""),
          role: "button",
          tabIndex: "0",
          dataset: { themeId: t.id },
          onClick: pickTheme,
          onKeyDown: (e) => {
            if (e.key === "Enter" || e.key === " ") {
              e.preventDefault();
              pickTheme();
            }
          },
        },
          el("div", { class: "ic-ts-theme-swatch", style: { background: t.bg, borderColor: t.border } },
            el("span", { class: "ic-ts-sw-bar", style: { background: t.accent } }),
            el("span", { class: "ic-ts-sw-lines" },
              el("i", { style: { background: t.text, width: "68%" } }),
              el("i", { style: { background: t.muted, width: "92%" } })
            )
          ),
          el("div", { class: "ic-ts-theme-meta", style: { flex: "1 1 auto" } },
            el("strong", null, t.isCustom ? `★ ${t.name}` : t.name, hasLinkedAi ? el("span", { class: "ic-ts-ai-tag" }, "AI") : null),
            el("span", { class: "muted" }, t.desc || "")
          ),
          hasLinkedAi ? el("button", {
            type: "button",
            class: "ic-ts-theme-run" + (aiBusy && aiBusyThemeId === t.id ? " is-running" : ""),
            title: aiBusy ? "AI 正在排版中…" : "一键用此保存的 AI 风格排版当前文章",
            disabled: aiBusy,
            onClick: (e) => {
              e.stopPropagation();
              cfg.themeId = t.id;
              cfg.accentOverride = "";
              aiDesignTheme = null;
              aiDesignSummary = "";
              cfg.aiMode = "html";
              if (t.linkedSkillId && skillById.has(t.linkedSkillId)) {
                cfg.skillIds = [t.linkedSkillId];
              }
              applySavedStyleExtras(t, { forceInstruction: true });
              persist();
              void runAiTypeset(container);
            },
          }, aiBusy && aiBusyThemeId === t.id ? "⏳" : "✨") : null,
          t.isCustom ? el("button", {
            type: "button",
            class: "ic-ts-theme-del",
            title: "删除自定义主题",
            onClick: (e) => {
              e.stopPropagation();
              customThemes = customThemes.filter((x) => x.id !== t.id);
              saveCustomTypesetThemes(customThemes);
              if (cfg.themeId === t.id) cfg.themeId = TYPESET_THEMES[0].id;
              persist();
              render(container);
            },
          }, "×") : null
        );
        return card;
      })
    );

    const colorInput = el("input", {
      type: "color",
      class: "ic-ts-color-picker",
      value: effectiveAccent,
      title: "自定义主强调色",
    });
    colorInput.addEventListener("input", () => {
      cfg.accentOverride = colorInput.value;
      persist();
      render(container);
    });

    const captionCb = el("input", { type: "checkbox", checked: cfg.showCaption });
    captionCb.checked = Boolean(cfg.showCaption);
    captionCb.addEventListener("change", () => { cfg.showCaption = captionCb.checked; persist(); render(container); });

    const shadowCb = el("input", { type: "checkbox", checked: cfg.imgShadow });
    shadowCb.checked = Boolean(cfg.imgShadow);
    shadowCb.addEventListener("change", () => { cfg.imgShadow = shadowCb.checked; persist(); render(container); });

    const leftPanel = el("aside", { class: "ic-ts-panel", "aria-label": "多主题排版设置" },
      el("div", { class: "ic-ts-sec" },
        el("div", { class: "ic-ts-sec-head" },
          el("strong", null, `排版主题皮肤 (${allThemes.length})`),
          el("span", { class: "muted", style: { fontSize: "11px" } }, showingAiHtml ? "实时给 AI 排版换肤" : "不改原 MD")
        ),
        themeGrid
      ),
      el("div", { class: "ic-ts-sec" },
        el("div", { class: "ic-ts-sec-head" }, el("strong", null, "强调主色")),
        el("div", { class: "ic-ts-accent-row" },
          ...QUICK_ACCENTS.map((hex) => el("button", {
            type: "button",
            class: "ic-ts-accent-dot" + (effectiveAccent.toLowerCase() === hex.toLowerCase() ? " is-active" : ""),
            style: { background: hex },
            title: hex,
            onClick: () => { cfg.accentOverride = hex; persist(); render(container); },
          })),
          colorInput
        )
      ),
      el("div", { class: "ic-ts-sec" },
        el("div", { class: "ic-ts-sec-head" }, el("strong", null, "正文字号")),
        mkSeg([[14, "14px"], [15, "15px"], [16, "16px"], [17, "17px"]], cfg.fontSize, (v) => { cfg.fontSize = v; })
      ),
      el("div", { class: "ic-ts-sec" },
        el("div", { class: "ic-ts-sec-head" }, el("strong", null, "行间距")),
        mkSeg([[1.6, "紧凑"], [1.75, "舒适"], [1.9, "宽松"]], cfg.lineHeight, (v) => { cfg.lineHeight = v; })
      ),
      el("div", { class: "ic-ts-sec" },
        el("div", { class: "ic-ts-sec-head" }, el("strong", null, "二级标题样式")),
        mkSeg([["theme", "跟随主题"], ["bar", "左竖条"], ["pill", "胶囊"], ["center", "居中线"], ["underline", "底线"]], cfg.headingStyle, (v) => { cfg.headingStyle = v; })
      ),
      el("div", { class: "ic-ts-sec" },
        el("div", { class: "ic-ts-sec-head" }, el("strong", null, "配图圆角与修饰")),
        mkSeg([[0, "直角"], [8, "微圆角"], [14, "大圆角"]], cfg.imgRadius, (v) => { cfg.imgRadius = v; }),
        el("div", { class: "row", style: { gap: "12px", marginTop: "6px" } },
          el("label", { class: "ic-obs-check-lbl" }, captionCb, el("span", null, "显示图注")),
          el("label", { class: "ic-obs-check-lbl" }, shadowCb, el("span", null, "柔和阴影"))
        )
      ),
      el("div", { class: "ic-ts-sec" },
        el("div", { class: "ic-ts-sec-head" }, el("strong", null, "双链 [[…]] 导出")),
        mkSeg([["plain", "转为纯正文"], ["accent", "保留主题下划线"]], cfg.linkMode, (v) => { cfg.linkMode = v; })
      )
    );

    // ---- Right Live Preview Stage ----
    const deviceSwitch = el("div", { class: "ic-article-segmented-switch", role: "group", "aria-label": "预览设备切换" },
      ...[
        ["mobile", "📱 微信手机 (414px)"],
        ["desktop", "🖥 桌面宽幅"],
        ["html", "</> 内联 HTML"],
      ].map(([k, lbl]) => el("button", {
        type: "button",
        class: "ic-article-seg-btn" + (cfg.device === k ? " is-active" : ""),
        onClick: () => { cfg.device = k; persist(); render(container); },
      }, lbl))
    );

    const staleAiHtml = showingAiHtml && isAiHtmlStale();
    const aiStatusStrip = aiHtmlReady ? el("div", { class: "ic-ts-ai-strip" + (staleAiHtml ? " is-stale" : "") },
      el("span", { style: { fontSize: "12px" } },
        staleAiHtml
          ? `⚡ 检测到正文已修改，当前 AI 版式「${aiHtmlState.themeName}」仍是旧文本`
          : (showingAiHtml
            ? `✨ AI 版式「${aiHtmlState.themeName}」 × 皮肤「${activeTheme.name}」${aiHtmlState.skills?.length ? ` · ${aiHtmlState.skills.join(" + ")}` : ""}（左侧可随时换肤、调主色/字号/行距）`
            : `✨ 已保留 AI 版式「${aiHtmlState.themeName}」（当前预览为标准主题排版）`)
      ),
      el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
        staleAiHtml ? el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          disabled: aiBusy,
          title: "保留当前 AI 排版的视觉样式与卡片结构，仅把修改后的正文文字增量同步进来",
          onClick: () => runSyncAiHtml(container),
        }, aiBusy ? "⏳ 同步中…" : "🔄 同步正文到当前版式") : null,
        !staleAiHtml ? el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          title: "把这套满意的 AI 排版提炼成可复用风格与 Skill，下次写新文章一键套用",
          onClick: () => openSaveAiStyleModal(activeTheme, container),
        }, "💾 保存此风格") : null,
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => {
            useAiHtmlInPreview = !showingAiHtml;
            inlineEditMode = false;
            if (aiHtmlState) savePersistedAiHtmlState(aiHtmlState, useAiHtmlInPreview);
            render(container);
          },
        }, showingAiHtml ? "切回实时主题排版" : "切回 AI 版式"),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => {
            deletePersistedAiHtmlState(currentArticleKey());
            aiHtmlState = null;
            useAiHtmlInPreview = false;
            inlineEditMode = false;
            render(container);
          },
        }, "清除 AI 版式")
      )
    ) : null;

    let activeMountEl = null;
    const inlineEditBanner = inlineEditMode ? el("div", { class: "ic-ts-inline-edit-bar" },
      el("span", { style: { fontSize: "12px" } },
        showingAiHtml
          ? "✏️ 已开启排版内直接改字：直接点击下方文章文字即可修改（配图占位自动保护），改完点右侧「✓ 完成改字」。"
          : "✏️ 已开启排版内直接改字：点击下方任意段落或标题即可就地微调并同步写回 Markdown 正文。"
      ),
      el("div", { class: "row", style: { gap: "6px", flexShrink: "0" } },
        showingAiHtml ? el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          onClick: () => {
            if (activeMountEl && aiHtmlState) {
              aiHtmlState.templateHtml = dehydrateEditedPreviewHtml(activeMountEl, aiHtmlState.imageMap, activeTheme, cfg);
              aiHtmlState.blueprint = null;
              savePersistedAiHtmlState(aiHtmlState, useAiHtmlInPreview);
              inkFeedback("已保存微调", { tone: "seal" });
            }
            inlineEditMode = false;
            render(container);
          },
        }, "✓ 完成改字") : null,
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => { inlineEditMode = false; render(container); },
        }, showingAiHtml ? "取消" : "退出改字")
      )
    ) : null;

    const stageTopbar = el("div", { class: "ic-ts-topbar" },
      deviceSwitch,
      el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
        cfg.device !== "html" ? el("button", {
          type: "button",
          class: "btn btn-sm" + (inlineEditMode ? " is-active" : ""),
          title: showingAiHtml
            ? "直接在排版预览里修改文字错别字，无需重新排版"
            : "点击预览中的任意段落即可就地微调并同步写回 Markdown",
          onClick: () => {
            if (inlineEditMode && showingAiHtml && activeMountEl && aiHtmlState) {
              aiHtmlState.templateHtml = dehydrateEditedPreviewHtml(activeMountEl, aiHtmlState.imageMap, activeTheme, cfg);
              aiHtmlState.blueprint = null;
              savePersistedAiHtmlState(aiHtmlState, useAiHtmlInPreview);
              inkFeedback("已保存微调", { tone: "seal" });
            }
            inlineEditMode = !inlineEditMode;
            render(container);
          },
        }, inlineEditMode ? "✓ 退出改字" : "✏️ 直接改字") : null,
        onToggleAiDrawer ? el("button", {
          type: "button",
          class: "btn btn-sm" + (isAiDrawerOpen?.() ? " is-active" : ""),
          title: "打开 / 收起右侧 AI 排版助手（自定义排版 Skill & AI 辅助排版）",
          onClick: () => onToggleAiDrawer(),
        }, aiBusy ? "⏳ AI 排版中…" : "✨ AI 排版助手") : null,
        onPublish ? el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          title: "带着当前选中的公众号排版方案打开发布弹窗",
          onClick: () => onPublish({
            preferAiHtml: showingAiHtml,
            themeId: cfg.themeId,
          }),
        }, "🚀 发布到公众号…") : null,
        el("button", {
          type: "button",
          class: "btn btn-sm" + (onPublish ? "" : " btn-primary"),
          title: "复制完整内联 CSS 富文本，可直接 Ctrl+V 粘贴到公众号。自动上传本地图需要保持扩展已连接，且浏览器已登录公众号后台",
          onClick: (ev) => void copyRichTextForWeChat({
            html: compiledHTML,
            plainText: getContent?.() || "",
            btnEl: ev.currentTarget,
            onPublish: onPublish ? () => onPublish({ preferAiHtml: showingAiHtml, themeId: cfg.themeId }) : null,
            onExportImages: onExport ? () => onExport("images_zip", false) : null,
          }),
        }, "📋 复制富文本"),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          title: "复制原始 HTML 源码（可能带本地图片路径，直接粘贴到公众号会显示图片加载失败，建议改用「复制富文本」或「发布到公众号」）",
          onClick: () => {
            navigator.clipboard?.writeText(compiledHTML).catch(() => {});
            inkFeedback("已复制内联 HTML", { icon: "copy" });
            if (String(compiledHTML || "").includes("/files/")) {
              toast("当前 HTML 带本地图片路径（/files/），直接粘贴到公众号会显示图片加载失败，建议改用「复制富文本」或「发布到公众号」");
            }
          },
        }, "</> 复制 HTML"),
        el("button", { type: "button", class: "btn btn-sm", onClick: () => onExport?.("markdown_zip", false) }, "📦 MD+图 ZIP"),
        el("button", { type: "button", class: "btn btn-sm", onClick: () => onExport?.("images_zip", false) }, "🖼 配图包")
      )
    );

    const previewScroll = el("div", { class: "ic-ts-preview-scroll" });
    const navTitle = showingAiHtml
      ? `${aiHtmlState.themeName} · ${activeTheme.name}`
      : `${activeTheme.name} · 公众号预览`;
    const attachMountEditBehavior = (mountEl) => {
      activeMountEl = mountEl;
      if (!inlineEditMode) return;
      mountEl.classList.add("is-inline-editing");
      if (showingAiHtml) {
        // Tag hydrated images with their original {{IMG_N}} token before editing
        const imgs = Array.from(mountEl.querySelectorAll("img"));
        const byUrl = new Map();
        (aiHtmlState?.imageMap || []).forEach((item) => {
          if (item.previewSrc && item.token) byUrl.set(item.previewSrc, item.token);
        });
        imgs.forEach((imgEl) => {
          const src = imgEl.getAttribute("src") || "";
          const tok = byUrl.get(src);
          if (tok) imgEl.setAttribute("data-ts-token", tok);
          imgEl.setAttribute("contenteditable", "false");
        });
        mountEl.setAttribute("contenteditable", "true");
      } else {
        mountEl.addEventListener("click", (ev) => {
          const blk = ev.target?.closest?.("p, h1, h2, h3, h4, blockquote, li");
          if (!blk || !mountEl.contains(blk) || blk.querySelector("img")) return;
          ev.preventDefault();
          openInlineBlockEditor(blk, container);
        });
      }
    };

    if (cfg.device === "html") {
      previewScroll.appendChild(el("div", { class: "ic-ts-html-box" },
        el("pre", { class: "mono" }, compiledHTML)
      ));
    } else if (cfg.device === "mobile") {
      const renderMount = el("div", { class: "ic-ts-render-mount" });
      renderMount.innerHTML = compiledHTML;
      attachMountEditBehavior(renderMount);
      previewScroll.appendChild(el("div", { class: "ic-ts-phone-frame" },
        el("div", { class: "ic-ts-phone-nav" },
          el("span", null, "‹"),
          el("strong", null, navTitle),
          el("span", null, "···")
        ),
        renderMount
      ));
    } else {
      const renderMount = el("div", { class: "ic-ts-render-mount ic-ts-desktop-sheet" });
      renderMount.innerHTML = compiledHTML;
      attachMountEditBehavior(renderMount);
      previewScroll.appendChild(renderMount);
    }

    const aiBusyBanner = aiBusy ? el("div", { class: "ic-ts-busy-banner", role: "status", "aria-live": "polite" },
      el("div", { class: "ic-ts-busy-row" },
        el("span", { class: "ic-cop-dot", "aria-hidden": "true" }),
        el("strong", { style: { fontSize: "12.5px" } }, aiBusyLabel || "AI 正在排版中…"),
        el("span", { class: "muted mono ic-ts-busy-sec", style: { fontSize: "11.5px" } }, `${aiBusyElapsedSec}s`),
        el("span", { class: "muted", style: { fontSize: "11.5px" } }, "完成后将自动刷新预览")
      ),
      el("div", { class: "ic-ts-busy-bar" }, el("div", { class: "ic-ts-busy-bar-fill" }))
    ) : null;

    const rightStage = el("div", { class: "ic-ts-stage" }, stageTopbar, aiBusyBanner, aiStatusStrip, inlineEditBanner, previewScroll);
    container.appendChild(el("div", { class: "ic-ts-layout" }, leftPanel, rightStage));

    // Restore scroll offsets immediately and on next frame so parameter clicks never jump to top (#308).
    leftPanel.scrollTop = prevPanelScroll;
    previewScroll.scrollTop = prevPreviewScroll;
    requestAnimationFrame(() => {
      if (leftPanel.isConnected) leftPanel.scrollTop = prevPanelScroll;
      if (previewScroll.isConnected) previewScroll.scrollTop = prevPreviewScroll;
    });

    if (lastAiContainer && lastAiContainer.isConnected) {
      renderAiPanel(lastAiContainer);
    }
  }

  function getAiHtmlMeta() {
    if (!hasValidAiHtml()) return null;
    return {
      themeName: aiHtmlState.themeName || "AI 定制排版",
      summary: aiHtmlState.summary || "",
      skills: aiHtmlState.skills || [],
      activeInStage: Boolean(useAiHtmlInPreview),
    };
  }

  function resolveThemeForId(themeId) {
    const all = getAllTypesetThemes();
    const chosenId = themeId || cfg.themeId || TYPESET_THEMES[0].id;
    const useOverride = aiDesignTheme && (!themeId || themeId === aiDesignTheme.id);
    const theme = useOverride ? aiDesignTheme : (all.find((t) => t.id === chosenId) || TYPESET_THEMES[0]);
    const effCfg = {
      ...cfg,
      themeId: chosenId,
      accentOverride: chosenId === cfg.themeId ? cfg.accentOverride : "",
    };
    return { theme, effCfg, useOverride };
  }

  function buildPublishHtml({ markdown, title, activeFile, media, mode = "theme", themeId = "" } = {}) {
    if (mode === "raw") return "";
    const { theme, effCfg, useOverride } = resolveThemeForId(themeId);
    if (mode === "ai_html" && hasValidAiHtml()) {
      return hydrateAiHtmlForPublish(aiHtmlState.templateHtml, aiHtmlState.imageMap, media || [], theme, effCfg);
    }
    return compileWeChatInlineHTML({
      title: title || getTitle?.() || "",
      content: markdown ?? (getContent?.() || ""),
      slots: [],
      activeFile: activeFile ?? (getActivePath?.() || ""),
      cfg: effCfg,
      themeOverride: useOverride ? aiDesignTheme : null,
      forPublish: true,
      skipTitle: true,
      skipCover: true,
    });
  }

  function buildPreviewHtml({ mode = "theme", themeId = "" } = {}) {
    if (mode === "raw") {
      return compileWeChatInlineHTML({
        title: getTitle?.() || "",
        content: getContent?.() || "",
        slots: getSlots?.() || [],
        activeFile: getActivePath?.() || "",
        cfg: { ...DEFAULT_CFG, themeId: "classic_wechat", headingStyle: "plain", imgRadius: 4, imgShadow: false },
        skipTitle: true,
      });
    }
    const { theme, effCfg, useOverride } = resolveThemeForId(themeId);
    if (mode === "ai_html" && hasValidAiHtml()) {
      return hydrateAiHtmlForPreview(aiHtmlState.templateHtml, aiHtmlState.imageMap, theme, effCfg);
    }
    return compileWeChatInlineHTML({
      title: getTitle?.() || "",
      content: getContent?.() || "",
      slots: getSlots?.() || [],
      activeFile: getActivePath?.() || "",
      cfg: effCfg,
      themeOverride: useOverride ? aiDesignTheme : null,
      skipTitle: true,
    });
  }

  return {
    render,
    renderAiPanel,
    getConfig: () => ({ ...cfg }),
    setTheme: (id) => {
      if (!id) return;
      cfg.themeId = id;
      cfg.accentOverride = "";
      aiDesignTheme = null;
      persist();
    },
    getAiHtmlMeta,
    buildPublishHtml,
    buildPreviewHtml,
  };
}
