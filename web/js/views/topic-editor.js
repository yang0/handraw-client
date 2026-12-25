// 选题主编（选题拍板决策台 + 模拟封面 + 四维选题体检 + 封面试水 PK）(#822, #922)
import { api, clear, confirmModal, el, localImg, showStackedModal, toast } from "../api.js";
import { preflightGeneratePermissions } from "../economy.js";
import { createHandrawLoaderOverlay } from "../handraw-loader.js";
import { createTextModelPicker } from "../skills-ui.js";
import { createVaultRecallController } from "../vault-recall.js";
import { NEG_REASON_TAGS, POS_REASON_TAGS } from "./topic-editor-samples.js";

const TE_TEXT_MODEL_KEY = "handraw.topicEditor.textModelRef.v1";
const TE_ACTIVE_EDITOR_KEY = "handraw.topicEditor.activeEditorId.v1";
const TE_FILTER_QUEUE_KEY = "handraw.topicEditor.filterQueue.v1";

const PLATFORM_OPTIONS = [
  { id: "xiaohongshu", label: "小红书", ratio: "3:4" },
  { id: "wechat_article", label: "公众号", ratio: "2.35:1" },
  { id: "x", label: "X / 长文", ratio: "16:9" },
  { id: "douyin", label: "抖音 / 短视频", ratio: "3:4" },
];

const TARGET_PLATFORM_SWITCH = [
  { platform: "xiaohongshu", ratio: "3:4", label: "3:4 小红书" },
  { platform: "wechat_article", ratio: "2.35:1", label: "2.35:1 公众号" },
  { platform: "x", ratio: "16:9", label: "16:9 X" },
  { platform: "douyin", ratio: "3:4", label: "3:4 抖音" },
];

const RATIO_PREVIEW_OPTIONS = [
  { id: "3:4", label: "3:4 小红书", cls: "ratio-3x4", platform: "xiaohongshu" },
  { id: "2.35:1", label: "2.35:1 公众号", cls: "ratio-235", platform: "wechat_article" },
  { id: "16:9", label: "16:9 X", cls: "ratio-16x9", platform: "x" },
];

const EXTRA_PLATFORM_LABELS = {
  wechat_gallery: "小绿书",
  wechat_channels: "视频号",
  bilibili: "B站",
  x_article: "X 长文",
  youtube: "YouTube",
  video_script: "短视频口播",
  general: "通用写作",
  other: "其他",
};

const LIGHT_DEFS = [
  { key: "visualizable", label: "一眼可画" },
  { key: "hook3s", label: "3 秒钩子" },
  { key: "saveWorthy", label: "干货收藏欲" },
  { key: "infoGap", label: "反常识信息差" },
];

const REJECT_FEEDBACK_REASONS = [
  "太大太虚",
  "太像营销号",
  "画出来太乱",
  "和我人设不符",
];

const MODE_LABELS = {
  filter: "筛题",
  generate: "出题",
  rewrite: "整容",
};

function loadSaved(key, fallback = "") {
  try {
    return window.localStorage.getItem(key) || fallback;
  } catch {
    return fallback;
  }
}

function saveLocal(key, val) {
  try {
    if (val) window.localStorage.setItem(key, String(val));
    else window.localStorage.removeItem(key);
  } catch {}
}

function loadSessionQueue() {
  try {
    const raw = window.sessionStorage.getItem(TE_FILTER_QUEUE_KEY);
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    return Array.isArray(parsed) ? parsed.filter((x) => x && String(x.title || "").trim()) : [];
  } catch {
    return [];
  }
}

function saveSessionQueue(queue) {
  try {
    if (Array.isArray(queue) && queue.length) {
      window.sessionStorage.setItem(TE_FILTER_QUEUE_KEY, JSON.stringify(queue.slice(0, 60)));
    } else {
      window.sessionStorage.removeItem(TE_FILTER_QUEUE_KEY);
    }
  } catch {}
}

function platformLabel(id) {
  const key = String(id || "").toLowerCase().trim();
  const hit = PLATFORM_OPTIONS.find((p) => p.id === key);
  if (hit) return hit.label;
  if (EXTRA_PLATFORM_LABELS[key]) return EXTRA_PLATFORM_LABELS[key];
  return id ? String(id) : "小红书";
}

function defaultRatioForPlatform(platform) {
  const p = String(platform || "").toLowerCase().trim();
  if (p === "wechat_article") return "2.35:1";
  if (p === "x" || p === "x_article") return "16:9";
  return "3:4";
}

function ratioClassFor(ratio) {
  if (ratio === "2.35:1") return "ratio-235";
  if (ratio === "16:9") return "ratio-16x9";
  return "ratio-3x4";
}

function formatBadgeWithIcon(icon, raw, fallback) {
  const clean = String(raw || "")
    .trim()
    .replace(/^(?:(?:[\uD83C-\uD83E][\uDC00-\uDFFF]|[\u2600-\u27BF])\uFE0F?(?:\u200D(?:[\uD83C-\uD83E][\uDC00-\uDFFF]|[\u2600-\u27BF])\uFE0F?)*)+\s*/g, "")
    .trim();
  return `${icon} ${clean || fallback}`;
}

function normalizeOutcome(raw) {
  const oc = raw?.outcome || raw?.Outcome || {};
  const rating = String(oc.rating || oc.Rating || raw?.rating || "").toLowerCase().trim();
  return {
    runId: String(raw?.runId || raw?.RunID || ""),
    title: String(raw?.title || raw?.Title || "未命名作品"),
    rating,
    patternName: String(oc.patternName || oc.PatternName || ""),
    likes: Number(oc.likes || oc.Likes || 0) || 0,
    collects: Number(oc.collects || oc.Collects || 0) || 0,
    createdAt: String(raw?.createdAt || raw?.CreatedAt || ""),
  };
}

function resolveImageModelInfo(models) {
  const defaultRef = String(models?.defaultModel || "").trim() || "site:gpt-image-2.6";
  const label = defaultRef.startsWith("site:")
    ? `网站模型 (${defaultRef.slice(5)})`
    : defaultRef;
  return { ref: defaultRef, label };
}

function createWireframeSVG(layoutKind) {
  const ns = "http://www.w3.org/2000/svg";
  const svg = document.createElementNS(ns, "svg");
  svg.setAttribute("viewBox", "0 0 64 52");
  svg.setAttribute("fill", "none");
  svg.setAttribute("stroke", "currentColor");
  svg.setAttribute("stroke-width", "1.6");
  svg.setAttribute("stroke-linecap", "round");
  svg.setAttribute("stroke-linejoin", "round");
  svg.setAttribute("aria-hidden", "true");

  const add = (tag, attrs) => {
    const node = document.createElementNS(ns, tag);
    Object.keys(attrs).forEach((k) => node.setAttribute(k, String(attrs[k])));
    svg.appendChild(node);
  };

  const kind = String(layoutKind || "SC").toUpperCase();
  if (kind === "SB") {
    add("rect", { x: 4, y: 4, width: 25, height: 20, rx: 3 });
    add("rect", { x: 35, y: 4, width: 25, height: 20, rx: 3 });
    add("rect", { x: 4, y: 28, width: 25, height: 20, rx: 3 });
    add("rect", { x: 35, y: 28, width: 25, height: 20, rx: 3 });
    add("circle", { cx: 14, cy: 14, r: 4 });
    add("path", { d: "M42 15 L52 15 M42 11 L49 11" });
    add("path", { d: "M10 38 L22 38 M12 34 L20 34" });
    add("path", { d: "M44 35 L50 41 L55 34" });
  } else if (kind === "IG") {
    add("rect", { x: 4, y: 4, width: 56, height: 10, rx: 2.5 });
    add("rect", { x: 4, y: 18, width: 26, height: 30, rx: 3 });
    add("rect", { x: 34, y: 18, width: 26, height: 30, rx: 3 });
    add("path", { d: "M9 26 L24 26 M9 33 L21 33 M9 40 L25 40" });
    add("path", { d: "M39 26 L54 26 M39 33 L51 33 M39 40 L55 40" });
  } else {
    add("rect", { x: 4, y: 4, width: 56, height: 44, rx: 4 });
    add("circle", { cx: 22, cy: 23, r: 9 });
    add("path", { d: "M12 40 C15 33 29 33 32 40" });
    add("path", { d: "M37 16 L54 16 M37 23 L51 23 M37 30 L48 30" });
  }
  return svg;
}

function buildFallbackOutline(pick, targetPages, isComic) {
  const title = String(pick.coverTitle || "精选选题").trim();
  const angle = String(pick.angleSummary || pick.hardReason || title).trim();
  const scene = String(pick.visualScene || "").trim();
  const comments = Array.isArray(pick.commentSignals) ? pick.commentSignals.filter(Boolean) : [];
  const firstSignal = comments[0] ? `回应读者高频疑问「${comments[0]}」` : `点破与「${title}」相关的常见误区`;

  const templates = isComic
    ? [
        scene ? `${scene}，用具体冲突镜头直接抛出现实痛点` : `主角在真实日常场景中遭遇「${title}」的核心困扰，表情紧绷、道具细节明确`,
        `展示大家最常踩的错误做法，用夸张对比画面呈现「${firstSignal}」的翻车瞬间`,
        `转折切入关键解法：围绕「${angle}」呈现可立刻照做的具体动作与前后反差`,
        `收尾定格主角轻松落地的状态，画面留出清晰记忆点，呼应标题结论`,
      ]
    : [
        scene ? `${scene}；主视觉突出「${title}」的核心反差与情绪钩子` : `封面/开篇直接亮出「${title}」与核心反差结果，3 秒建立阅读动机`,
        `拆解误区：${firstSignal}，用具体对比说明为什么常规做法行不通`,
        `给出实操：围绕「${angle}」拆成 2–3 个可直接照搬的具体步骤与场景案例`,
        `行动清单：提炼成一页可收藏的避坑自检表，并抛出评论区互动问题`,
      ];

  const out = [];
  for (let i = 0; i < targetPages; i++) {
    if (i < templates.length) {
      out.push(templates[i]);
    } else {
      const extraComment = comments[i - templates.length + 1];
      out.push(
        extraComment
          ? `补充案例：围绕读者关心的「${extraComment}」展开对比说明与可复用细节`
          : `延伸拆解第 ${i + 1} 步：结合「${angle}」补充具体场景、数据或操作前后对比`
      );
    }
  }
  return out;
}

function buildArticleDraft(pick) {
  const spec = pick.recommendedSpec || {};
  const title = String(pick.coverTitle || "精选选题").trim();
  const subtitle = String(pick.coverSubtitle || "").trim();
  const outline = Array.isArray(spec.outline) ? spec.outline.map((s) => String(s || "").trim()).filter(Boolean) : [];
  const lines = [`# ${title}`];
  if (subtitle) {
    lines.push("", `> ${subtitle}`);
  }
  lines.push("");
  if (pick.angleSummary) {
    lines.push(`**核心切入角度**：${pick.angleSummary}`, "");
  }
  if (pick.hardReason) {
    lines.push(`**选题判断依据**：${pick.hardReason}`, "");
  }
  if (Array.isArray(pick.commentSignals) && pick.commentSignals.length) {
    lines.push(`**读者高频痛点**：${pick.commentSignals.join("；")}`, "");
  }
  if (pick.visualScene) {
    lines.push(`**建议封面与配图画面**：${pick.visualScene}`, "");
  }
  const sections = outline.length ? outline : buildFallbackOutline(pick, 4, false);
  lines.push("## 建议文章结构", "");
  sections.forEach((sec, idx) => {
    lines.push(`### ${idx + 1}. ${sec}`, "", "（在此展开具体案例、数据或个人经历……）", "");
  });
  return lines.join("\n").trim() + "\n";
}

function buildPreparedTopic(pick, editor, session, pkEntry, fallbackRatio) {
  const spec = pick.recommendedSpec || {};
  const layoutId = String(spec.layout || "").trim();
  const isComic = /^SB-/i.test(layoutId) || String(spec.layoutKind || "").toUpperCase() === "SB";
  const ratio = String(spec.ratio || fallbackRatio || defaultRatioForPlatform(editor?.platform) || "3:4").trim();
  const rawOutline = Array.isArray(spec.outline) ? spec.outline.map((s) => String(s || "").trim()).filter(Boolean) : [];
  const targetPages = Math.max(1, Math.min(9, Number(spec.pageCount || rawOutline.length || (isComic ? 4 : 1))));
  const effectiveOutline = rawOutline.length > 0 ? rawOutline.slice(0, 9) : buildFallbackOutline(pick, targetPages, isComic);

  const pages = effectiveOutline.map((line, idx) => {
    const isP1 = idx === 0;
    const p1Subject = isP1 && pick.visualScene && !line.includes(pick.visualScene)
      ? `${pick.visualScene}。${line}`
      : line;
    return {
      title: isP1 ? (isComic ? `第 1 格 · ${pick.coverTitle}` : pick.coverTitle) : `第 ${idx + 1} 页`,
      subject: isP1 ? p1Subject : line,
      displayCopy: isP1 && !isComic ? [pick.coverTitle, pick.coverSubtitle].filter(Boolean).join("\n") : "",
      layout: layoutId,
      ratio,
    };
  });

  return {
    title: pick.coverTitle || "精选选题",
    subtitle: pick.coverSubtitle || "",
    summary: pick.angleSummary || pick.hardReason || "",
    style: String(spec.style || "").trim(),
    layout: layoutId,
    ratio,
    isComic,
    pages,
    pkCoverPath: pkEntry?.imagePath || "",
    pkThumbPath: pkEntry?.thumbPath || "",
    pkRunId: pkEntry?.runId || "",
    topicMeta: {
      editorId: editor?.id || "",
      editorName: editor?.name || "",
      editorVersion: editor?.version || 1,
      sessionId: session?.id || "",
      pickId: pick.id || "",
      patternName: pick.matchedPattern || "",
      coverTitle: pick.coverTitle || "",
    },
  };
}

function fmtShortTime(iso) {
  if (!iso) return "";
  try {
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return "";
    const mm = String(d.getMonth() + 1).padStart(2, "0");
    const dd = String(d.getDate()).padStart(2, "0");
    const hh = String(d.getHours()).padStart(2, "0");
    const mi = String(d.getMinutes()).padStart(2, "0");
    return `${mm}-${dd} ${hh}:${mi}`;
  } catch {
    return "";
  }
}

function formatEditorVersionText(ed) {
  const v = Number(ed?.version || 1) || 1;
  const verSet = new Set([v]);
  for (const it of (Array.isArray(ed?.versions) ? ed.versions : [])) {
    const vn = Number(it?.version || 0);
    if (vn > 0) verSet.add(vn);
  }
  return verSet.size > 1 ? `正在使用 v${v} · 共 ${verSet.size} 版` : `v${v}`;
}

export function createTopicEditorController({ ctx, ensureModels, onQueueChanged, onOpenDistill } = {}) {
  const initialQueue = loadSessionQueue();
  const state = {
    loaded: false,
    loading: false,
    editors: [],
    templates: [],
    activeEditorId: loadSaved(TE_ACTIVE_EDITOR_KEY, ""),
    activeSamples: [],
    sessions: [],
    outcomes: [],
    currentSession: null,
    mode: initialQueue.length ? "filter" : "filter", // filter | generate | rewrite
    modeInitialized: initialQueue.length > 0,
    targetPlatform: "xiaohongshu",
    targetRatio: "3:4",
    previewRatio: "3:4",
    promptText: "",
    filterQueue: initialQueue,
    filterPasteText: "",
    filterFoldOpen: null, // null = auto until user toggles
    autoSources: new Set(["radar", "vault", "archive"]),
    useLocalContext: true,
    preferComments: false,
    localPool: { items: [], counts: { radar: 0, vault: 0, archive: 0, works: 0, articles: 0, withComments: 0 } },
    localPoolLoaded: false,
    bootstrapping: false,
    activatingTpl: "",
    bootstrapHint: "",
    bootstrapSources: new Set(["radar", "vault", "works", "archive", "article"]),
    deciding: false,
    fixingKey: "",
    pkSelectedIds: new Set(),
    pkRunning: false,
    openOutlineIds: new Set(),
    editingPickIds: new Set(),
    historyOpen: false,
    models: null,
    textModelRef: loadSaved(TE_TEXT_MODEL_KEY, ""),
  };

  let mountHost = null;

  function activeEditor() {
    if (!state.editors.length) return null;
    const hit = state.editors.find((e) => e.id === state.activeEditorId);
    return hit || state.editors[0];
  }

  function getScrollHost() {
    if (!mountHost) return null;
    return mountHost.closest("main") || document.querySelector("main") || document.scrollingElement;
  }

  async function loadLocalPool(opts = {}) {
    try {
      const qs = new URLSearchParams();
      qs.set("source", opts.source || "all");
      qs.set("limit", String(opts.limit || 25));
      if (opts.q) qs.set("q", String(opts.q));
      const res = await api("GET", `/api/topic-editors/local-pool?${qs.toString()}`);
      if (res?.counts && (!opts.source || opts.source === "all") && !opts.q) {
        state.localPool = {
          items: Array.isArray(res.items) ? res.items : [],
          counts: res.counts,
        };
        state.localPoolLoaded = true;
        if (!state.modeInitialized) {
          state.modeInitialized = true;
          const totalCands = (res.counts.radar || 0) + (res.counts.vault || 0) + (res.counts.archive || 0);
          state.mode = (totalCands > 0 || state.filterQueue.length > 0) ? "filter" : "generate";
        }
      }
      return res;
    } catch {
      return state.localPool;
    }
  }

  async function runAutoBootstrap({ sources, hint, platform, onDone } = {}) {
    if (state.bootstrapping) return;
    state.bootstrapping = true;
    if (mountHost && mountHost.isConnected) render();
    try {
      const res = await api("POST", "/api/topic-editors/auto-bootstrap", {
        sources: Array.isArray(sources) ? sources : Array.from(state.bootstrapSources),
        hint: String(hint ?? state.bootstrapHint ?? "").trim(),
        platform: String(platform || ""),
        modelRef: state.textModelRef || "",
      });
      if (res?.editor) {
        toast(`✨ AI 已读取 ${res.scannedCount || 0} 条本地数据，生成「${res.editor.name}」并自动装入 ${(res.samples || []).length} 条样本`);
        await refreshEditorsList(res.editor.id);
        state.bootstrapHint = "";
        if (typeof onDone === "function") onDone(res.editor);
        render();
      }
    } catch (err) {
      toast(err?.message || "AI 自动生成主编失败，请重试", { type: "error" });
    } finally {
      state.bootstrapping = false;
      if (mountHost && mountHost.isConnected) render();
    }
  }

  function buildLocalDataBadges(counts) {
    const c = counts || state.localPool.counts || {};
    return [
      ["radar", "📡 雷达", c.radar || 0],
      ["vault", "🔥 爆款库", c.vault || 0],
      ["archive", "🗂 已购档案", c.archive || 0],
      ["works", "🖼️ 作品", c.works || 0],
      ["article", "📰 本地文章", c.articles || 0],
    ];
  }

  function buildAutoBootstrapCard({ compact = false, onDone = null } = {}) {
    const c = state.localPool.counts || {};
    const totalData = (c.radar || 0) + (c.vault || 0) + (c.archive || 0) + (c.works || 0) + (c.articles || 0);

    const syncGoBtn = () => {
      const hasHint = Boolean(hintIn.value.trim());
      goBtn.disabled = state.bootstrapping || (totalData === 0 && !hasHint);
      if (state.bootstrapping) {
        goBtn.textContent = "⏳ AI 正在通读本地数据…";
      } else if (totalData > 0) {
        goBtn.textContent = "✨ AI 读取现有数据一键生成专属主编";
      } else if (hasHint) {
        goBtn.textContent = "✨ 按上方方向一键生成专属主编";
      } else {
        goBtn.textContent = "✨ 输入一句话方向即可一键生成";
      }
    };

    const hintIn = el("input", {
      class: "input",
      value: state.bootstrapHint || "",
      placeholder: totalData > 0
        ? "可选：补一句方向（留空也行，AI 会自动从你的数据里归纳赛道与口味）"
        : "输入一句话内容方向（如：小红书职场干货手绘图文），即可直接一键建档",
      onInput: () => {
        state.bootstrapHint = hintIn.value;
        syncGoBtn();
      },
    });

    const badges = buildLocalDataBadges(c);
    const srcChips = el("div", { class: "te-src-chips" },
      ...badges.map(([k, lbl, cnt]) => {
        const active = state.bootstrapSources.has(k);
        return el("button", {
          type: "button",
          class: "te-src-chip" + (active ? " is-active" : ""),
          disabled: cnt === 0,
          onClick: () => {
            if (state.bootstrapSources.has(k)) {
              if (state.bootstrapSources.size > 1) state.bootstrapSources.delete(k);
            } else {
              state.bootstrapSources.add(k);
            }
            if (mountHost && mountHost.isConnected && !compact) render();
            else {
              srcChips.querySelectorAll("button").forEach((b, idx) => {
                const key = badges[idx][0];
                b.classList.toggle("is-active", state.bootstrapSources.has(key));
              });
            }
          },
        }, `${lbl} ${cnt}`);
      })
    );

    const goBtn = el("button", {
      type: "button",
      class: "btn btn-primary" + (compact ? " btn-sm" : ""),
      onClick: async () => {
        if (state.bootstrapping) return;
        let modalLoader = null;
        if (compact) {
          goBtn.disabled = true;
          goBtn.textContent = "⏳ AI 正在通读本地数据…";
          modalLoader = createHandrawLoaderOverlay(bootCard, {
            title: "AI 正在通读你的本地素材库",
            subtitle: "自动归纳垂直赛道、挑出首批正反例，并为你生成专属主编规则",
            sealText: "生",
            inline: true,
            compact: true,
            steps: [
              { label: "扫描雷达、爆款收藏、文章与近期作品原文", durationMs: 2200 },
              { label: "提炼高频爆款母题与绝对避雷红线", durationMs: 3600 },
              { label: "装入首批正反例并生成专属主编规则卡", durationMs: 4200 },
            ],
          });
        }
        try {
          await runAutoBootstrap({ hint: hintIn.value, onDone });
        } finally {
          modalLoader?.destroy?.();
          syncGoBtn();
        }
      },
    }, "");
    syncGoBtn();

    const bootCard = el("div", { class: "te-auto-boot-card" + (compact ? " is-compact" : "") },
      el("div", { class: "te-auto-boot-head" },
        el("strong", null, "✨ 一键读取本地数据建档：让 AI 从现有素材中归纳你的专属主编"),
        el("span", { class: "te-tpl-tag" }, "推荐")
      ),
      el("p", { class: "te-auto-boot-desc" },
        totalData > 0
          ? `检测到你本地已有 ${totalData} 条真实数据（自动读取高爆发动态、爆款收藏、本地文章与近期作品），无需手写表单，一键生成主编定位、首批正反例与专属规则卡。`
          : "当前本地还没有雷达/爆款/文章/作品数据。你可以直接输入一句话内容方向让 AI 一键建档，或先启用下方官方模板。"
      ),
      srcChips,
      el("div", { class: "te-auto-boot-row" }, hintIn, goBtn)
    );
    if (state.bootstrapping) {
      createHandrawLoaderOverlay(bootCard, {
        title: "AI 正在通读你的本地素材库",
        subtitle: "自动归纳垂直赛道、挑出首批正反例，并为你生成专属主编规则",
        sealText: "生",
        inline: true,
        compact: compact,
        steps: [
          { label: "扫描雷达、爆款收藏、文章与近期作品原文", durationMs: 2200 },
          { label: "提炼高频爆款母题与绝对避雷红线", durationMs: 3600 },
          { label: "装入首批正反例并生成专属主编规则卡", durationMs: 4200 },
        ],
      });
    }
    return bootCard;
  }

  function openLocalPickerModal({ title = "从现有本地库选择一条素材", onPickSingle = null } = {}) {
    let curSrc = "all";
    let kw = "";
    let items = [];
    let latestCounts = state.localPool.counts || {};
    let loading = true;
    let isComposing = false;
    const listHost = el("div", { class: "te-picker-list" });
    const countLabel = el("span", { class: "muted", style: { fontSize: "12px" } }, "");

    let dlg = null;

    const srcLabels = { radar: "📡 雷达", vault: "🔥 爆款库", archive: "🗂 档案", works: "🖼️ 作品", article: "📰 文章" };

    const totalInSelectedPool = () => {
      const c = latestCounts || {};
      if (curSrc === "all") {
        return (c.radar || 0) + (c.vault || 0) + (c.archive || 0) + (c.works || 0) + (c.articles || 0);
      }
      if (curSrc === "article") return c.articles || 0;
      return c[curSrc] || 0;
    };

    const renderList = () => {
      clear(listHost);
      if (loading) {
        listHost.append(el("div", { class: "muted", style: { padding: "20px", textAlign: "center" } }, "正在读取本地数据…"));
        return;
      }
      if (!items.length) {
        listHost.append(el("div", { class: "muted", style: { padding: "20px", textAlign: "center" } }, "没有匹配的本地条目"));
        countLabel.textContent = "共 0 条匹配素材";
        return;
      }
      items.forEach((it) => {
        const badges = [
          el("span", { class: "te-spec-pill" }, srcLabels[it.sourceType] || it.sourceType),
          it.platform ? el("span", { class: "te-spec-pill" }, platformLabel(it.platform)) : null,
          it.likes > 0 ? el("span", { class: "te-spec-pill" }, `👍 ${it.likes}`) : null,
          it.collects > 0 ? el("span", { class: "te-spec-pill" }, `⭐ ${it.collects}`) : null,
          it.outlier >= 1.8 ? el("span", { class: "te-spec-pill is-hot" }, `🔥 ${it.outlier}×`) : null,
          it.growth24h > 0 ? el("span", { class: "te-spec-pill is-rise" }, `📈 +${it.growth24h}/24h`) : null,
          it.topComments?.length ? el("span", { class: "te-spec-pill" }, `💬 ${it.topComments.length}热评`) : null,
          it.rating === "hot" ? el("span", { class: "te-spec-pill is-hot" }, "小爆") : null,
          it.rating === "cold" ? el("span", { class: "te-spec-pill" }, "偏凉") : null,
        ].filter(Boolean);

        const pickBtn = el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => {
            dlg?._closeSelf?.();
            onPickSingle?.(it);
          },
        }, "选用");

        listHost.append(el("div", { class: "te-picker-row" },
          el("div", { class: "col", style: { gap: "3px", minWidth: 0, flex: 1 } },
            el("div", { class: "row", style: { gap: "4px", flexWrap: "wrap", alignItems: "center" } }, ...badges),
            el("strong", { style: { fontSize: "12.5px", lineHeight: "1.35" } }, it.title),
            it.summary ? el("span", { class: "muted", style: { fontSize: "11.5px", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" } }, it.summary) : null
          ),
          pickBtn
        ));
      });
      const poolTotal = totalInSelectedPool();
      if (!kw && poolTotal > items.length) {
        countLabel.textContent = `精选前 ${items.length} 条 · 可搜索全部 ${poolTotal} 条`;
      } else {
        countLabel.textContent = `共找到 ${items.length} 条可用素材`;
      }
    };

    const reload = async () => {
      loading = true;
      renderList();
      const res = await loadLocalPool({ source: curSrc, q: kw, limit: 30 });
      items = Array.isArray(res?.items) ? res.items : [];
      if (res?.counts) latestCounts = res.counts;
      loading = false;
      renderList();
    };

    const searchIn = el("input", { class: "input", placeholder: "搜索标题、作者或关键词…" });
    let tmr = null;
    const scheduleSearch = () => {
      kw = searchIn.value.trim();
      clearTimeout(tmr);
      tmr = setTimeout(() => void reload(), 200);
    };
    searchIn.addEventListener("compositionstart", () => { isComposing = true; });
    searchIn.addEventListener("compositionend", () => {
      isComposing = false;
      scheduleSearch();
    });
    searchIn.addEventListener("input", (e) => {
      if (isComposing || e.isComposing) return;
      scheduleSearch();
    });

    const tabBar = el("div", { class: "te-mode-tabs" },
      ...[["all", "全部"], ["radar", "📡 雷达"], ["vault", "🔥 爆款库"], ["archive", "🗂 已购档案"], ["works", "🖼️ 作品"], ["article", "📰 文章"]].map(([k, lbl]) => {
        const b = el("button", {
          type: "button",
          class: "te-mode-tab" + (curSrc === k ? " is-active" : ""),
          onClick: () => {
            curSrc = k;
            tabBar.querySelectorAll("button").forEach((x) => x.classList.remove("is-active"));
            b.classList.add("is-active");
            void reload();
          },
        }, lbl);
        return b;
      })
    );

    const body = el("div", { class: "col", style: { gap: "10px", minWidth: "min(680px, 90vw)" } },
      el("div", { class: "row", style: { justifyContent: "space-between", gap: "8px", flexWrap: "wrap", alignItems: "center" } },
        tabBar,
        countLabel
      ),
      searchIn,
      listHost
    );

    dlg = showStackedModal(title, body, [
      el("button", { type: "button", class: "btn btn-sm", onClick: () => dlg?._closeSelf?.() }, "关闭"),
    ]);
    void reload();
  }

  async function loadModels() {
    if (state.models) return state.models;
    if (typeof ensureModels === "function") {
      state.models = await ensureModels();
    } else {
      try {
        state.models = await api("GET", "/api/models");
      } catch {
        state.models = {};
      }
    }
    return state.models;
  }

  async function refreshEditorsList(selectId = "") {
    state.loading = true;
    try {
      const res = await api("GET", "/api/topic-editors");
      state.editors = Array.isArray(res?.editors) ? res.editors : [];
      state.templates = Array.isArray(res?.templates) ? res.templates : [];
      if (selectId && state.editors.some((e) => e.id === selectId)) {
        state.activeEditorId = selectId;
      } else if (!state.editors.some((e) => e.id === state.activeEditorId)) {
        state.activeEditorId = state.editors[0]?.id || "";
      }
      saveLocal(TE_ACTIVE_EDITOR_KEY, state.activeEditorId);
      state.loaded = true;
      if (state.activeEditorId) {
        await loadActiveEditorDetail(state.activeEditorId);
      } else {
        state.activeSamples = [];
        state.sessions = [];
        state.outcomes = [];
        state.currentSession = null;
      }
    } catch (err) {
      toast(err?.message || "加载选题主编失败");
    } finally {
      state.loading = false;
    }
  }

  async function loadActiveEditorDetail(editorId) {
    if (!editorId) return;
    try {
      const res = await api("GET", `/api/topic-editors/${encodeURIComponent(editorId)}`);
      if (res?.editor) {
        const idx = state.editors.findIndex((e) => e.id === res.editor.id);
        if (idx >= 0) state.editors[idx] = res.editor;
        else state.editors.unshift(res.editor);
        const defRatio = defaultRatioForPlatform(res.editor.platform);
        state.targetPlatform = res.editor.platform || "xiaohongshu";
        state.targetRatio = defRatio;
        state.previewRatio = defRatio;
      }
      state.activeSamples = Array.isArray(res?.samples) ? res.samples : [];
      state.sessions = Array.isArray(res?.sessions) ? res.sessions : [];
      state.outcomes = Array.isArray(res?.outcomes) ? res.outcomes : [];
      state.currentSession = state.sessions[0] || null;
      state.pkSelectedIds = new Set();
      state.editingPickIds = new Set();
      state.historyOpen = false;
    } catch (err) {
      toast(err?.message || "加载主编详情失败");
    }
  }

  function updateEditorInState(updated) {
    if (!updated?.id) return;
    const idx = state.editors.findIndex((e) => e.id === updated.id);
    if (idx >= 0) state.editors[idx] = updated;
    else state.editors.unshift(updated);
  }

  function enqueueFilterCandidates(items, { replace = false } = {}) {
    const arr = Array.isArray(items) ? items : [];
    const seen = new Set(replace ? [] : state.filterQueue.map((c) => String(c.title || "").trim()));
    if (replace) state.filterQueue = [];
    let added = 0;
    for (const raw of arr) {
      const title = String(raw?.title || "").trim();
      if (!title || seen.has(title)) continue;
      seen.add(title);
      state.filterQueue.push({
        id: String(raw?.id || ""),
        title,
        summary: String(raw?.summary || "").slice(0, 260),
        platform: String(raw?.platform || ""),
        sourceUrl: String(raw?.sourceUrl || raw?.url || ""),
        authorName: String(raw?.authorName || ""),
        likes: Number(raw?.likes || 0) || 0,
        collects: Number(raw?.collects || 0) || 0,
        views: Number(raw?.views || 0) || 0,
        comments: Number(raw?.comments || 0) || 0,
        outlier: Number(raw?.outlier || raw?.outlierRatio || 0) || 0,
      });
      added++;
    }
    state.mode = "filter";
    state.modeInitialized = true;
    saveSessionQueue(state.filterQueue);
    if (typeof onQueueChanged === "function") onQueueChanged(state.filterQueue.length);
    if (mountHost && mountHost.isConnected) render();
    return added;
  }

  function getQueueCount() {
    return state.filterQueue.length;
  }

  // ==================== Modal: 新建 / 模板启用 ====================
  function openCreateEditorModal() {
    let createDlg = null;

    const nameIn = el("input", { class: "input", placeholder: "例如：我的小红书手绘干货主编", maxlength: 40 });
    const nicheIn = el("input", { class: "input", placeholder: "例如：职场效率 / 心理成长 / AI 工具 / 情感生活", maxlength: 60 });
    const audienceIn = el("input", { class: "input", placeholder: "例如：25-35岁想副业提效的打工人", maxlength: 60 });
    const platSel = el(
      "select",
      { class: "input" },
      ...PLATFORM_OPTIONS.map((p) => el("option", { value: p.id }, p.label))
    );
    const goalSel = el(
      "select",
      { class: "input" },
      el("option", { value: "followers" }, "涨精准粉 · 立人设"),
      el("option", { value: "traffic" }, "拉自然流量 · 引评论"),
      el("option", { value: "authority" }, "专业背书 · 收藏干货"),
      el("option", { value: "conversion" }, "高意向转化 · 咨询/成交")
    );
    const tasteIn = el("textarea", {
      class: "input",
      rows: 3,
      placeholder: "一句话写下你的选题直觉：你喜欢什么样的角度，最烦哪种套路？（可留空，稍后喂 3-5 条样本让 AI 自动提炼）",
    });

    const tplGrid = state.templates.length
      ? el(
          "div",
          { class: "col", style: { gap: "8px", marginBottom: "14px" } },
          el("strong", { style: { fontSize: "13px" } }, "⚡ 一键启用官方开箱主编模板"),
          el(
            "div",
            { class: "te-tpl-grid" },
            ...state.templates.map((tpl) => {
              const tplBtn = el(
                "button",
                {
                  type: "button",
                  class: "btn btn-sm",
                  onClick: async () => {
                    const ok = await activateTemplate(tpl.id, tplBtn);
                    if (ok) createDlg?._closeSelf?.();
                  },
                },
                "选用此模板"
              );
              return el(
                "div",
                { class: "te-tpl-card", style: { padding: "12px" } },
                el(
                  "div",
                  { class: "te-tpl-title" },
                  el("strong", { style: { fontSize: "13.5px" } }, tpl.name),
                  el("span", { class: "te-tpl-tag" }, tpl.badge || platformLabel(tpl.platform))
                ),
                el("p", { class: "te-tpl-tagline" }, tpl.description),
                tplBtn
              );
            })
          )
        )
      : null;

    const createBtn = el(
      "button",
      {
        type: "button",
        class: "btn btn-sm",
        onClick: async () => {
          const name = nameIn.value.trim();
          if (!name) return toast("请先给这位主编起个名字");
          createBtn.disabled = true;
          createBtn.textContent = "创建中…";
          try {
            const res = await api("POST", "/api/topic-editors", {
              name,
              platform: platSel.value,
              niche: nicheIn.value.trim(),
              audience: audienceIn.value.trim(),
              goal: goalSel.value,
              tasteProfile: tasteIn.value.trim(),
            });
            if (res?.editor) {
              createDlg?._closeSelf?.();
              toast(`已创建主编「${res.editor.name}」并同步为专属规则卡`);
              await refreshEditorsList(res.editor.id);
              render();
            }
          } catch (err) {
            toast(err?.message || "创建主编失败");
          } finally {
            createBtn.disabled = false;
            createBtn.textContent = "✓ 创建并启用";
          }
        },
      },
      "✓ 创建并启用"
    );

    const body = el(
      "div",
      { class: "col", style: { gap: "12px", maxHeight: "72vh", overflowY: "auto" } },
      buildAutoBootstrapCard({ compact: true, onDone: () => createDlg?._closeSelf?.() }),
      tplGrid,
      el("details", { class: "te-manual-fold" },
        el("summary", null, "＋ 或展开手动填写定位（仅高级自定义时使用）"),
        el("div", { class: "col", style: { gap: "10px", paddingTop: "10px" } },
          el(
            "div",
            { class: "row", style: { gap: "10px", flexWrap: "wrap" } },
            el("label", { class: "col", style: { flex: "1 1 200px", gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "主编名称 *"), nameIn),
            el("label", { class: "col", style: { flex: "0 0 150px", gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "主战场平台"), platSel),
            el("label", { class: "col", style: { flex: "0 0 170px", gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "核心目标"), goalSel)
          ),
          el(
            "div",
            { class: "row", style: { gap: "10px", flexWrap: "wrap" } },
            el("label", { class: "col", style: { flex: "1 1 200px", gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "垂直赛道"), nicheIn),
            el("label", { class: "col", style: { flex: "1 1 200px", gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "目标受众"), audienceIn)
          ),
          el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "我的网感与口味偏好"), tasteIn),
          el("div", { class: "te-manual-foot" }, createBtn)
        )
      )
    );

    createDlg = showStackedModal("新建 / 选用选题主编", body, [
      el("button", { type: "button", class: "btn", onClick: () => createDlg?._closeSelf?.() }, "关闭"),
    ], { className: "modal-wide" });
  }

  async function activateTemplate(templateId, triggerBtn = null) {
    if (state.activatingTpl) return false;
    state.activatingTpl = String(templateId || "");
    const origText = triggerBtn ? triggerBtn.textContent : "";
    if (triggerBtn) {
      triggerBtn.disabled = true;
      triggerBtn.textContent = "启用中…";
    }
    try {
      const res = await api("POST", "/api/topic-editors", { templateId });
      if (res?.editor) {
        toast(`已启用「${res.editor.name}」并同步为可复用的专属规则卡`);
        await refreshEditorsList(res.editor.id);
        render();
        return true;
      }
      return false;
    } catch (err) {
      toast(err?.message || "启用模板失败");
      return false;
    } finally {
      state.activatingTpl = "";
      if (triggerBtn) {
        triggerBtn.disabled = false;
        triggerBtn.textContent = origText;
      }
    }
  }

  // ==================== Modal: ＋ 喂给选题主编（供雷达/爆款库/云端榜单/作品库一键调用） ====================
  async function openFeedSampleModal(prefill = {}) {
    if (!state.loaded) await refreshEditorsList();
    await loadModels();

    if (!state.editors.length) {
      const ok = await confirmModal({
        title: "还没有选题主编",
        message: "需要先启用一位官方模板主编（1 秒完成），才能把这条内容喂进样本库。现在启用「小红书避坑测评主编」吗？",
        confirmText: "立即启用并喂样本",
      });
      if (!ok) return;
      await activateTemplate("tpl_xhs_pitfall");
      if (!state.editors.length) return;
    }

    let selectedEditorId = activeEditor()?.id || state.editors[0].id;
    let isPositive = prefill.isPositive !== false;
    const selectedTags = new Set(Array.isArray(prefill.reasonTags) ? prefill.reasonTags : []);

    const edSel = el(
      "select",
      {
        class: "input",
        onChange: () => {
          selectedEditorId = edSel.value;
        },
      },
      ...state.editors.map((ed) =>
        el("option", { value: ed.id, selected: ed.id === selectedEditorId }, `${ed.name} (v${ed.version || 1})`)
      )
    );

    const titleIn = el("input", {
      class: "input",
      value: String(prefill.title || "").trim(),
      placeholder: "爆款标题或反面踩雷标题",
      maxlength: 120,
    });

    const contentIn = el("textarea", {
      class: "input",
      rows: 3,
      placeholder: "正文摘要、钩子句子或核心内容（可选）",
    }, String(prefill.content || "").trim());

    const noteIn = el("input", {
      class: "input",
      value: String(prefill.userNote || "").trim(),
      placeholder: "一句话写下你的直觉：为什么觉得它极好 / 为什么反感它？（可选）",
      maxlength: 180,
    });

    const tagsHost = el("div", { class: "te-chip-list" });
    const posBtn = el("button", { type: "button", class: "btn btn-sm" }, "👍 这是正例（我想多做这种）");
    const negBtn = el("button", { type: "button", class: "btn btn-sm" }, "👎 这是反例（帮我永久避开）");

    function renderPolarUI() {
      posBtn.className = "btn btn-sm" + (isPositive ? " btn-primary" : "");
      negBtn.className = "btn btn-sm" + (!isPositive ? " btn-primary" : "");
      clear(tagsHost);
      const pool = isPositive ? POS_REASON_TAGS : NEG_REASON_TAGS;
      pool.forEach((tag) => {
        const active = selectedTags.has(tag);
        tagsHost.append(
          el(
            "button",
            {
              type: "button",
              class: "te-quick-chip",
              style: active ? { background: "#b74227", color: "#fff", borderColor: "#b74227" } : {},
              onClick: () => {
                if (selectedTags.has(tag)) selectedTags.delete(tag);
                else selectedTags.add(tag);
                renderPolarUI();
              },
            },
            tag
          )
        );
      });
    }
    posBtn.addEventListener("click", () => {
      isPositive = true;
      selectedTags.clear();
      renderPolarUI();
    });
    negBtn.addEventListener("click", () => {
      isPositive = false;
      selectedTags.clear();
      renderPolarUI();
    });
    renderPolarUI();

    const body = el(
      "div",
      { class: "col", style: { gap: "12px", position: "relative" } },
      el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "喂给哪位主编"), edSel),
      el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap", alignItems: "center" } },
        posBtn,
        negBtn,
        el("button", {
          type: "button",
          class: "btn btn-sm",
          style: { marginLeft: "auto" },
          onClick: async (e) => {
            const btn = e.currentTarget;
            const t = titleIn.value.trim();
            const c = contentIn.value.trim();
            if (!t && !c) return toast("先填写标题或正文再让 AI 判断");
            btn.disabled = true;
            btn.textContent = "AI 分析中…";
            try {
              const res = await api("POST", `/api/topic-editors/${encodeURIComponent(selectedEditorId)}/samples/ai-recommend`, {
                items: [{ id: prefill.sourceId || "feed_1", sourceType: prefill.sourceType || "manual", platform: prefill.platform || "", title: t || c.slice(0, 36), summary: c.slice(0, 200), fullText: c.slice(0, 2000), likes: Number(prefill.likes || 0) || 0, collects: Number(prefill.collects || 0) || 0 }],
                maxPositive: 1,
                maxNegative: 1,
                modelRef: state.textModelRef || "",
              });
              const rec = Array.isArray(res?.recommendations) ? res.recommendations[0] : null;
              if (rec) {
                isPositive = rec.polarity !== "negative";
                selectedTags.clear();
                (rec.reasonTags || []).forEach((tg) => selectedTags.add(tg));
                if (!noteIn.value.trim() && rec.reason) noteIn.value = rec.reason;
                renderPolarUI();
                toast(isPositive ? `✨ AI 建议正例：${rec.reason}` : `⚠ AI 建议反例：${rec.reason}`);
              }
            } catch (err) {
              toast(err?.message || "AI 建议失败");
            } finally {
              btn.disabled = false;
              btn.textContent = "✨ AI 帮我判断";
            }
          },
        }, "✨ AI 帮我判断")
      ),
      el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "样本标题 *"), titleIn),
      el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "正文 / 摘要 / 钩子"), contentIn),
      el("div", { class: "col", style: { gap: "5px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "点选直觉标签（可选，AI 会自动补充基因拆解）"), tagsHost),
      el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "补充直觉备注（可选）"), noteIn)
    );

    let feedDlg = null;
    const saveBtn = el(
      "button",
      {
        type: "button",
        class: "btn btn-primary",
        onClick: async () => {
          const title = titleIn.value.trim();
          if (!title && !prefill.viralItemId && !prefill.radarPostId && !prefill.workRunId) {
            return toast("请填写样本标题");
          }
          saveBtn.disabled = true;
          saveBtn.textContent = "正在提炼基因…";
          const loader = createHandrawLoaderOverlay(body, {
            title: "正在提炼爆款基因",
            subtitle: "拆解标题钩子、人性触发点与视觉画面潜力",
            sealText: "炼",
            compact: true,
            steps: [
              { label: "阅读样本标题与原文内容", durationMs: 1200 },
              { label: "提炼结构化基因卡并写入样本库", durationMs: 2600 },
            ],
          });
          try {
            const res = await api("POST", `/api/topic-editors/${encodeURIComponent(selectedEditorId)}/samples`, {
              isPositive,
              sourceType: prefill.sourceType || "manual",
              sourceId: prefill.sourceId || "",
              viralItemId: prefill.viralItemId || "",
              radarPostId: prefill.radarPostId || "",
              workRunId: prefill.workRunId || "",
              platform: prefill.platform || "",
              title,
              content: contentIn.value.trim(),
              sourceUrl: prefill.sourceUrl || "",
              coverPath: prefill.coverPath || "",
              coverUrl: prefill.coverUrl || "",
              reasonTags: Array.from(selectedTags),
              userNote: noteIn.value.trim(),
              modelRef: state.textModelRef || "",
            });
            loader.destroy();
            feedDlg?._closeSelf?.();
            if (res?.editor) updateEditorInState(res.editor);
            if (selectedEditorId === state.activeEditorId && res?.sample) {
              state.activeSamples = [res.sample, ...state.activeSamples];
            }
            if (res?.driftWarning) {
              toast(`已喂入样本 · ⚠️ ${res.driftWarning}`);
            } else {
              toast(isPositive ? "已喂入正例样本并提炼爆款基因卡片" : "已喂入反例样本并写入避雷库");
            }
            if (mountHost && mountHost.isConnected) render();
          } catch (err) {
            loader.destroy();
            toast(err?.message || "添加样本失败");
          } finally {
            saveBtn.disabled = false;
            saveBtn.textContent = "✓ 喂给主编并提炼基因";
          }
        },
      },
      "✓ 喂给主编并提炼基因"
    );

    feedDlg = showStackedModal("🧪 喂给选题主编", body, [
      el("button", { type: "button", class: "btn", onClick: () => feedDlg?._closeSelf?.() }, "取消"),
      saveBtn,
    ]);
  }

  // ==================== Actions: Decide / FixLight / Feedback / Cover PK ====================
  async function runDecide() {
    const ed = activeEditor();
    if (!ed) return toast("请先启用或新建一位选题主编");

    let candidates = state.filterQueue.slice();
    if (state.mode === "filter") {
      const extraLines = String(state.filterPasteText || "")
        .split(/\r?\n/)
        .map((s) => s.trim())
        .filter(Boolean);
      extraLines.forEach((line) => {
        if (!candidates.some((c) => c.title === line)) {
          candidates.push({ title: line, platform: state.targetPlatform || ed.platform });
        }
      });
      const c = state.localPool.counts || {};
      const hasAnyLocal = (c.radar || 0) + (c.vault || 0) + (c.archive || 0) > 0;
      if (!candidates.length && !hasAnyLocal) {
        return toast("当前本地库暂无数据，请先收藏几条爆款或展开粘贴候选标题");
      }
    } else if (state.mode === "rewrite" && !state.promptText.trim()) {
      return toast("请先从本地库直接选一条，或输入一个需要整容的旧选题");
    }

    state.deciding = true;
    render();
    try {
      const res = await api("POST", `/api/topic-editors/${encodeURIComponent(ed.id)}/decide`, {
        mode: state.mode,
        prompt: state.promptText.trim(),
        candidates,
        autoSources: state.mode === "filter" ? Array.from(state.autoSources) : undefined,
        useLocalContext: state.mode === "generate" ? state.useLocalContext : undefined,
        preferComments: state.preferComments,
        platform: state.targetPlatform || ed.platform,
        modelRef: state.textModelRef || "",
      });
      if (res?.editor) updateEditorInState(res.editor);
      if (res?.session) {
        state.currentSession = res.session;
        state.sessions = [res.session, ...state.sessions.filter((s) => s.id !== res.session.id)].slice(0, 20);
        state.previewRatio = state.targetRatio || defaultRatioForPlatform(state.targetPlatform || ed.platform);
        state.pkSelectedIds = new Set();
        state.editingPickIds = new Set();
        state.historyOpen = false;
        toast("主编已完成筛选与四维选题体检");
      }
    } catch (err) {
      toast(err?.message || "主编决策失败");
    } finally {
      state.deciding = false;
      render();
    }
  }

  async function runFixLight(pick, lightKey) {
    const ed = activeEditor();
    const sess = state.currentSession;
    if (!ed || !sess || !pick) return;
    const fk = `${pick.id}:${lightKey}`;
    state.fixingKey = fk;
    render();
    try {
      const res = await api("POST", `/api/topic-editors/${encodeURIComponent(ed.id)}/fix-light`, {
        sessionId: sess.id,
        pickId: pick.id,
        lightKey,
        pick,
        modelRef: state.textModelRef || "",
      });
      if (res?.session) {
        state.currentSession = res.session;
        const idx = state.sessions.findIndex((s) => s.id === res.session.id);
        if (idx >= 0) state.sessions[idx] = res.session;
      }
      toast(res?.changeSummary ? `✨ 已优化达标：${res.changeSummary}` : "✨ 已针对该风险项完成一键优化");
    } catch (err) {
      toast(err?.message || "一键优化失败");
    } finally {
      state.fixingKey = "";
      render();
    }
  }

  function openRejectFeedbackModal(pick) {
    const ed = activeEditor();
    const sess = state.currentSession;
    if (!ed || !sess || !pick) return;

    let chosenReason = REJECT_FEEDBACK_REASONS[0];
    const customIn = el("input", { class: "input", placeholder: "也可以补一句你的真实反感点（可选）", maxlength: 120 });
    const chipHost = el("div", { class: "te-chip-list" });
    const renderChips = () => {
      clear(chipHost);
      REJECT_FEEDBACK_REASONS.forEach((r) => {
        chipHost.append(
          el(
            "button",
            {
              type: "button",
              class: "te-quick-chip",
              style: chosenReason === r ? { background: "#b74227", color: "#fff", borderColor: "#b74227" } : {},
              onClick: () => {
                chosenReason = r;
                renderChips();
              },
            },
            r
          )
        );
      });
    };
    renderChips();

    const body = el(
      "div",
      { class: "col", style: { gap: "10px" } },
      el("div", { style: { fontSize: "13px", fontWeight: 600 } }, `告诉主编为什么对「${pick.coverTitle}」没感觉：`),
      chipHost,
      customIn,
      el("p", { class: "muted", style: { margin: 0, fontSize: "12px" } }, "这条否决会立刻写入你的避雷偏好记忆，下次同类选题自动靠边站。")
    );

    let rejectDlg = null;
    const submitBtn = el(
      "button",
      {
        type: "button",
        class: "btn btn-primary",
        onClick: async () => {
          const reason = [chosenReason, customIn.value.trim()].filter(Boolean).join(" · ");
          submitBtn.disabled = true;
          submitBtn.textContent = "提交中…";
          try {
            const res = await api("POST", `/api/topic-editors/${encodeURIComponent(ed.id)}/feedback`, {
              sessionId: sess.id,
              pickId: pick.id,
              action: "reject",
              title: pick.coverTitle,
              reason,
            });
            rejectDlg?._closeSelf?.();
            if (res?.editor) updateEditorInState(res.editor);
            if (res?.session) {
              state.currentSession = res.session;
              const idx = state.sessions.findIndex((s) => s.id === res.session.id);
              if (idx >= 0) state.sessions[idx] = res.session;
            }
            // Optimistically ensure the rejected pick is marked even if backend response omitted session merge
            const activePicks = allSessionPicks(state.currentSession);
            const matched = activePicks.find((x) => x.pick.id === pick.id)?.pick;
            if (matched) matched.feedback = "rejected";
            pick.feedback = "rejected";
            toast("已记入避雷偏好库，主编越来越懂你");
            render();
          } catch (err) {
            toast(err?.message || "提交反馈失败");
            submitBtn.disabled = false;
            submitBtn.textContent = "确认否决";
          }
        },
      },
      "确认否决"
    );

    rejectDlg = showStackedModal("👎 否决并教会主编", body, [
      el("button", { type: "button", class: "btn", onClick: () => rejectDlg?._closeSelf?.() }, "取消"),
      submitBtn,
    ]);
  }

  function allSessionPicks(sess) {
    if (!sess) return [];
    const out = [];
    if (sess.primaryPick) out.push({ pick: sess.primaryPick, isPrimary: true });
    if (Array.isArray(sess.alternatives)) {
      sess.alternatives.forEach((a) => out.push({ pick: a, isPrimary: false }));
    }
    return out;
  }

  async function pollRunFirstDoneImage(runId, timeoutMs = 120000) {
    const started = Date.now();
    while (Date.now() - started < timeoutMs) {
      if (!mountHost || !mountHost.isConnected) return null;
      await new Promise((r) => setTimeout(r, 2000));
      if (!mountHost || !mountHost.isConnected) return null;
      try {
        const res = await api("GET", `/api/works/${encodeURIComponent(runId)}`);
        const run = res?.run || res;
        const imgs = Array.isArray(run?.images) ? run.images : [];
        const im = imgs[0];
        if (im && im.status === "done" && im.path) {
          return { path: im.path, thumb: im.thumb || im.path };
        }
        if (im && (im.status === "error" || im.status === "failed")) {
          throw new Error(im.error || "封面试水生图失败");
        }
      } catch (err) {
        if (String(err?.message || "").includes("失败")) throw err;
      }
    }
    throw new Error("封面试水等待超时，可稍后在「我的作品」中查看成片");
  }

  async function runCoverPK() {
    const ed = activeEditor();
    const sess = state.currentSession;
    if (!ed || !sess) return;
    const picks = allSessionPicks(sess)
      .map((x) => x.pick)
      .filter((p) => state.pkSelectedIds.has(p.id))
      .slice(0, 2);
    if (!picks.length) return toast("请先在卡片右上角勾选 1–2 个选题参与封面试水");

    await loadModels();
    const imgModel = resolveImageModelInfo(state.models);
    const previewItems = picks.map((pick) => {
      const spec = pick.recommendedSpec || {};
      return {
        style: spec.style || "FA-002",
        layout: spec.layout || "",
      };
    });

    if (preflightGeneratePermissions({
      modelRef: imgModel.ref,
      items: previewItems,
      styles: [],
      layouts: [],
      actionLabel: `生成 ${picks.length} 张 1K 试水封面`,
      onUnlocked: () => void runCoverPK(),
    })) {
      return;
    }

    state.pkRunning = true;
    render();
    let okCount = 0;
    const errors = [];

    try {
      toast(`🎨 已并行提交 ${picks.length} 张 1K 封面试水（${imgModel.label}），等待显影…`);
      await Promise.all(picks.map(async (pick) => {
        try {
          const spec = pick.recommendedSpec || {};
          const ratio = spec.ratio || state.previewRatio || defaultRatioForPlatform(ed.platform);
          const layoutId = spec.layout || "";
          const isComic = /^SB-/i.test(layoutId) || String(spec.layoutKind || "").toUpperCase() === "SB";
          const themeText = pick.visualScene
            ? `${pick.coverTitle}。画面：${pick.visualScene}`
            : pick.coverTitle;
          const res = await api("POST", "/api/generate", {
            mode: "single",
            title: `封面试水 · ${pick.coverTitle}`.slice(0, 28),
            originalRequest: themeText,
            resolution: "1k",
            confirmed: true,
            items: [
              {
                theme: themeText,
                style: spec.style || "FA-002",
                layout: layoutId,
                ratio,
                text: isComic ? "" : [pick.coverTitle, pick.coverSubtitle].filter(Boolean).join("\n"),
                mode: "graphic-text",
              },
            ],
            recipe: {
              styleIds: [spec.style || "FA-002"],
              layoutId,
              ratio,
              mode: "graphic-text",
              resolution: "1k",
            },
            topicMeta: {
              editorId: ed.id,
              editorName: ed.name,
              editorVersion: ed.version || 1,
              sessionId: sess.id,
              pickId: pick.id,
              patternName: pick.matchedPattern || "",
              isCoverPK: true,
            },
          });
          const runId = res?.run?.id || "";
          if (!runId) return;
          const imgRes = await pollRunFirstDoneImage(runId);
          if (!imgRes) return; // unmounted while polling
          const patchRes = await api(
            "PATCH",
            `/api/topic-editors/${encodeURIComponent(ed.id)}/sessions/${encodeURIComponent(sess.id)}`,
            {
              pkEntry: {
                pickId: pick.id,
                runId,
                imagePath: imgRes.path,
                thumbPath: imgRes.thumb,
                style: spec.style || "FA-002",
                layout: layoutId,
                ratio,
              },
            }
          );
          if (patchRes?.session) {
            state.currentSession = patchRes.session;
            const idx = state.sessions.findIndex((s) => s.id === patchRes.session.id);
            if (idx >= 0) state.sessions[idx] = patchRes.session;
          }
          okCount++;
          if (mountHost && mountHost.isConnected) render();
        } catch (err) {
          errors.push(err?.message || `「${pick.coverTitle}」生成失败`);
        }
      }));

      if (okCount > 0 && mountHost && mountHost.isConnected) {
        toast(`✨ 已完成 ${okCount} 张手绘封面试水，选最顺眼的一张展开整套图文吧`);
      } else if (errors.length && mountHost && mountHost.isConnected) {
        toast(errors[0], { type: "error" });
      }
    } finally {
      state.pkRunning = false;
      if (mountHost && mountHost.isConnected) render();
    }
  }

  function fireAcceptFeedback(pick) {
    const ed = activeEditor();
    const sess = state.currentSession;
    if (ed && sess && pick) {
      api("POST", `/api/topic-editors/${encodeURIComponent(ed.id)}/feedback`, {
        sessionId: sess.id,
        pickId: pick.id,
        action: "accept",
        title: pick.coverTitle,
      }).catch(() => {});
    }
  }

  function handoffToCreate(pick, pkEntry = null) {
    const ed = activeEditor();
    const sess = state.currentSession;
    if (!pick) return;
    fireAcceptFeedback(pick);
    const preparedTopic = buildPreparedTopic(pick, ed, sess, pkEntry, state.previewRatio);
    ctx?.go?.("create", { preparedTopic });
  }

  function handoffToArticle(pick) {
    const ed = activeEditor();
    if (!pick) return;
    fireAcceptFeedback(pick);
    ctx?.go?.("article", {
      mode: "notes",
      draftTitle: pick.coverTitle || "精选选题草稿",
      draftContent: buildArticleDraft(pick),
      activateDistillSkill: ed?.skillId ? { skillId: ed.skillId, role: "topic-editor", name: ed.name } : undefined,
      openAiAssistant: true,
    });
  }

  function handoffToCanvas(pick, pkEntry = null) {
    const ed = activeEditor();
    const sess = state.currentSession;
    if (!pick) return;
    fireAcceptFeedback(pick);
    const preparedTopic = buildPreparedTopic(pick, ed, sess, pkEntry, state.previewRatio);
    ctx?.go?.("canvas", { fromTopicEditor: preparedTopic });
  }

  // ==================== Renderers ====================
  function renderOutcomesStrip() {
    const list = (Array.isArray(state.outcomes) ? state.outcomes : []).map(normalizeOutcome).filter((o) => o.rating);
    if (!list.length) return null;
    const hot = list.filter((o) => o.rating === "hot").length;
    const normal = list.filter((o) => o.rating === "normal").length;
    const cold = list.filter((o) => o.rating === "cold").length;
    const winRate = Math.round(((hot + normal) / list.length) * 100);
    const ratingIcon = { hot: "🔥", normal: "👍", cold: "❄️" };

    return el(
      "div",
      { class: "te-outcomes-strip" },
      el("span", { class: "te-outcome-stat" }, `📊 实战战绩（${list.length} 篇）· 达标率 ${winRate}%`),
      el("span", null, `🔥 ${hot} 小爆 · 👍 ${normal} 正常 · ❄️ ${cold} 偏凉`),
      el(
        "div",
        { class: "te-outcome-pills" },
        ...list.slice(0, 3).map((oc) =>
          el("span", { class: "te-outcome-pill", title: `${oc.title}${oc.patternName ? ` · 母题：${oc.patternName}` : ""}` },
            `${ratingIcon[oc.rating] || "•"} ${oc.title}`
          )
        )
      )
    );
  }

  function renderSimulatedCover(pick, { isEditing = false, onToggleEdit = null } = {}) {
    const spec = pick.recommendedSpec || {};
    const ratioCls = ratioClassFor(state.previewRatio);
    const kind = String(spec.layoutKind || (/^IG-/i.test(spec.layout || "") ? "IG" : /^SB-/i.test(spec.layout || "") ? "SB" : "SC")).toUpperCase();
    const pageCnt = Number(spec.pageCount || (Array.isArray(spec.outline) ? spec.outline.length : 1) || 1);

    const titleEl = el("h4", { class: "te-sim-cover-title" }, pick.coverTitle || "未命名选题");
    const subEl = el("p", {
      class: "te-sim-cover-sub",
      style: pick.coverSubtitle ? {} : { display: "none" },
    }, pick.coverSubtitle || "");
    const sceneEl = el("div", { class: "te-sim-scene-text" }, pick.visualScene || pick.angleSummary || "手绘主视觉场景构图占位");

    const editToggleBtn = el("button", {
      type: "button",
      class: "te-inline-edit-btn" + (isEditing ? " is-active" : ""),
      title: "直接微调封面标题、副标题和主视觉画面描述",
      onClick: () => onToggleEdit?.(),
    }, isEditing ? "✓ 完成微调" : "✎ 微调文案");

    const wrapEl = el(
      "div",
      { class: "te-sim-cover-wrap" },
      el(
        "div",
        { class: `te-sim-cover ${ratioCls}` },
        el(
          "div",
          { class: "te-sim-cover-top" },
          el(
            "div",
            { class: "te-sim-cover-kicker" },
            el("span", null, kind === "SB" ? "🎬 故事首格草图" : kind === "IG" ? "📊 信息图结构草图" : "🖍️ 手绘封面预演"),
            el("span", null, state.previewRatio)
          ),
          titleEl,
          subEl
        ),
        el(
          "div",
          { class: "te-sim-sketch" },
          createWireframeSVG(kind),
          sceneEl
        )
      ),
      el(
        "div",
        { class: "te-sim-cover-foot" },
        el(
          "div",
          { class: "te-sim-spec-pills" },
          spec.layout ? el("span", { class: "te-spec-pill" }, `图型 ${spec.layout}`) : null,
          spec.style ? el("span", { class: "te-spec-pill" }, `画风 ${spec.style}`) : null,
          el("span", { class: "te-spec-pill" }, `${pageCnt} 页`)
        ),
        editToggleBtn
      )
    );

    return { wrapEl, titleEl, subEl, sceneEl, editToggleBtn };
  }

  function renderPickCard(pick, isPrimary) {
    const ed = activeEditor();
    const sess = state.currentSession;
    const pkSelected = state.pkSelectedIds.has(pick.id);
    const pkHit = (sess?.pkEntries || []).find((p) => p.pickId === pick.id && p.imagePath);
    const lights = pick.lights || {};
    const spec = pick.recommendedSpec || {};
    const outline = Array.isArray(spec.outline) ? spec.outline.map((s) => String(s || "").trim()).filter(Boolean) : [];
    const isEditing = state.editingPickIds.has(pick.id);

    const inlineEditHost = el("div", {
      class: "te-inline-edit-box",
      style: isEditing ? {} : { display: "none" },
    });

    const sim = renderSimulatedCover(pick, {
      isEditing,
      onToggleEdit: () => {
        const nowOpen = !state.editingPickIds.has(pick.id);
        if (nowOpen) state.editingPickIds.add(pick.id);
        else state.editingPickIds.delete(pick.id);
        inlineEditHost.style.display = nowOpen ? "" : "none";
        sim.editToggleBtn.classList.toggle("is-active", nowOpen);
        sim.editToggleBtn.textContent = nowOpen ? "✓ 完成微调" : "✎ 微调文案";
      },
    });

    const editTitleIn = el("input", {
      class: "input",
      value: pick.coverTitle || "",
      maxlength: 80,
      placeholder: "封面主标题",
      onInput: () => {
        pick.coverTitle = editTitleIn.value;
        sim.titleEl.textContent = pick.coverTitle.trim() || "未命名选题";
      },
    });
    const editSubIn = el("input", {
      class: "input",
      value: pick.coverSubtitle || "",
      maxlength: 120,
      placeholder: "封面副标题（可选）",
      onInput: () => {
        pick.coverSubtitle = editSubIn.value;
        sim.subEl.textContent = pick.coverSubtitle;
        sim.subEl.style.display = pick.coverSubtitle.trim() ? "" : "none";
      },
    });
    const editSceneIn = el("textarea", {
      class: "input",
      rows: 2,
      placeholder: "主视觉画面描述（越具体越容易画准）",
      onInput: () => {
        pick.visualScene = editSceneIn.value;
        sim.sceneEl.textContent = pick.visualScene.trim() || pick.angleSummary || "手绘主视觉场景构图占位";
      },
    }, pick.visualScene || "");

    inlineEditHost.append(
      el("label", null, "封面主标题", editTitleIn),
      el("label", null, "封面副标题", editSubIn),
      el("label", null, "主视觉画面", editSceneIn)
    );

    let outlineEl = null;
    if (outline.length) {
      outlineEl = el(
        "details",
        { class: "te-pick-outline", open: state.openOutlineIds.has(pick.id) },
        el("summary", null, `📑 P1–P${outline.length} 分镜大纲（展开预览）`),
        el(
          "div",
          { class: "te-pick-outline-list" },
          ...outline.map((line, i) =>
            el("div", { class: "te-pick-outline-item" },
              el("span", { class: "te-pick-outline-idx" }, `P${i + 1}`),
              el("span", null, line)
            )
          )
        )
      );
      outlineEl.addEventListener("toggle", () => {
        if (outlineEl.open) state.openOutlineIds.add(pick.id);
        else state.openOutlineIds.delete(pick.id);
      });
    }

    const effPlatform = String(sess?.platform || state.targetPlatform || ed?.platform || "xiaohongshu").toLowerCase();
    const isLongform = effPlatform === "wechat_article" || effPlatform === "x" || effPlatform === "x_article";

    const rejectBtn = el(
      "button",
      {
        type: "button",
        class: "btn btn-sm",
        title: "否决这条选题并告诉主编你的雷区",
        onClick: () => openRejectFeedbackModal(pick),
      },
      pick.feedback === "rejected" ? "已否决" : "👎 没感觉"
    );

    const actionsEl = isLongform
      ? el(
          "div",
          { class: "te-pick-actions" },
          el(
            "div",
            { class: "te-pick-actions-primary" },
            el(
              "button",
              {
                type: "button",
                class: "btn btn-sm " + (isPrimary ? "btn-primary" : ""),
                style: { flex: 1 },
                onClick: () => handoffToArticle(pick),
              },
              "📝 送入文章工作台"
            ),
            rejectBtn
          ),
          el(
            "div",
            { class: "te-pick-actions-secondary" },
            el(
              "button",
              {
                type: "button",
                class: "btn btn-sm",
                style: { flex: 1 },
                onClick: () => handoffToCreate(pick, pkHit || null),
              },
              "🚀 先生封面图"
            )
          )
        )
      : el(
          "div",
          { class: "te-pick-actions" },
          el(
            "div",
            { class: "te-pick-actions-primary" },
            el(
              "button",
              {
                type: "button",
                class: "btn btn-sm " + (isPrimary ? "btn-primary" : ""),
                style: { flex: 1 },
                onClick: () => handoffToCreate(pick, pkHit || null),
              },
              pkHit ? "🚀 用试水封面展开整套" : "🚀 送入生图工作台"
            ),
            rejectBtn
          ),
          el(
            "div",
            { class: "te-pick-actions-secondary" },
            el(
              "button",
              {
                type: "button",
                class: "btn btn-sm",
                style: { flex: 1 },
                onClick: () => handoffToCanvas(pick, pkHit || null),
              },
              "🧩 送画布"
            ),
            el(
              "button",
              {
                type: "button",
                class: "btn btn-sm",
                style: { flex: 1 },
                onClick: () => handoffToArticle(pick),
              },
              "📝 转文章"
            )
          )
        );

    const card = el(
      "div",
      {
        class: "te-pick-card" + (isPrimary ? " is-primary" : "") + (pkSelected ? " is-pk-selected" : ""),
        style: pick.feedback === "rejected" ? { opacity: "0.52" } : {},
      },
      el(
        "div",
        { class: "te-pick-head" },
        el(
          "span",
          { class: "te-role-badge " + (isPrimary ? "is-primary" : "is-alt") },
          isPrimary
            ? formatBadgeWithIcon("🏆", pick.goalBadge, "今日唯一主推")
            : formatBadgeWithIcon("🎯", pick.goalBadge, "差异化备选")
        ),
        el(
          "button",
          {
            type: "button",
            class: "te-pk-toggle" + (pkSelected ? " is-on" : ""),
            title: "勾选 1–2 个方案，用 1K 单图低成本试水封面效果",
            onClick: () => {
              if (state.pkSelectedIds.has(pick.id)) {
                state.pkSelectedIds.delete(pick.id);
              } else {
                if (state.pkSelectedIds.size >= 2) {
                  toast("封面试水 PK 最多同时勾选 2 张，先取消一张再选");
                  return;
                }
                state.pkSelectedIds.add(pick.id);
              }
              render();
            },
          },
          pkSelected ? "✓ 已选封面试水" : "🎨 选入试水 PK"
        )
      ),
      sim.wrapEl,
      inlineEditHost,
      el(
        "div",
        { class: "te-verdict-box" },
        el("div", null, el("strong", null, "毒舌判词："), pick.hardReason || "高可视化、有明确情绪或信息落差。"),
        Array.isArray(pick.commentSignals) && pick.commentSignals.length
          ? el("div", { class: "te-comment-signals" }, `💬 热评痛点：${pick.commentSignals.join(" · ")}`)
          : null,
        pick.matchedPattern || pick.evidenceSource
          ? el(
              "div",
              { class: "te-evidence-line" },
              [pick.matchedPattern ? `命中母题：${pick.matchedPattern}` : "", pick.evidenceSource ? `依据：${pick.evidenceSource}` : ""].filter(Boolean).join(" · ")
            )
          : null
      ),
      outlineEl,
      el(
        "div",
        { class: "te-lights-box" },
        ...LIGHT_DEFS.map((ld) => {
          const item = lights[ld.key] || { status: "green", reason: "通过" };
          const st = String(item.status || "green").toLowerCase();
          const needFix = st === "yellow" || st === "red";
          const isFixing = state.fixingKey === `${pick.id}:${ld.key}`;
          return el(
            "div",
            { class: `te-light-row is-${st}` },
            el(
              "div",
              { class: "te-light-main" },
              el("span", { class: `te-light-dot is-${st}`, title: st }),
              el("div", null,
                el("span", { class: "te-light-label" }, ld.label),
                el("span", { class: "te-light-reason" }, item.reason || (st === "green" ? "通过" : "存在风险"))
              )
            ),
            needFix
              ? el(
                  "button",
                  {
                    type: "button",
                    class: "te-fix-light-btn",
                    disabled: Boolean(state.fixingKey),
                    onClick: () => runFixLight(pick, ld.key),
                  },
                  isFixing ? "优化中…" : "✨ 一键改绿"
                )
              : null
          );
        })
      ),
      actionsEl
    );
    return card;
  }

  function renderEmptyBrief(ed) {
    const patterns = Array.isArray(ed.patterns) ? ed.patterns.slice(0, 3) : [];
    const antiPatterns = Array.isArray(ed.antiPatterns) ? ed.antiPatterns : [];
    const hotCands = (Array.isArray(state.localPool.items) ? state.localPool.items : [])
      .slice()
      .sort((a, b) => ((Number(b.outlier || 0) * 1000 + Number(b.likes || 0)) - (Number(a.outlier || 0) * 1000 + Number(a.likes || 0))))
      .slice(0, 3);

    const openDistill = () => {
      if (typeof onOpenDistill === "function") onOpenDistill(ed.id, "debug");
      else ctx?.go?.("distill", { role: "editor", id: ed.id, step: "debug" });
    };

    const outcomesStrip = renderOutcomesStrip();

    return el(
      "div",
      { class: "te-brief-card" },
      el(
        "div",
        { class: "te-brief-head" },
        el("div", { class: "row", style: { gap: "8px", alignItems: "center" } },
          el("strong", null, "📋 主编出题底牌摘要"),
          el("span", { class: "te-ver-pill" }, formatEditorVersionText(ed))
        ),
        el("button", { type: "button", class: "btn btn-sm", onClick: openDistill }, "去蒸馏工坊调整底牌 →")
      ),
      ed.tasteProfile
        ? el("p", { class: "te-brief-taste" }, ed.tasteProfile)
        : el("p", { class: "muted", style: { margin: 0, fontSize: "12.5px" } }, "尚未填写主编品味描述，可在「蒸馏工坊」喂入 3–5 篇代表作自动提炼。"),
      outcomesStrip,
      el(
        "div",
        { class: "te-brief-grid" },
        el(
          "div",
          { class: "te-brief-section" },
          el("span", { class: "te-brief-section-title" }, `🎯 常胜母题公式 (${patterns.length})`),
          patterns.length
            ? el("div", { class: "col", style: { gap: "7px" } },
                ...patterns.map((p) =>
                  el("div", { class: "te-brief-pattern" },
                    el("div", { class: "row", style: { justifyContent: "space-between", gap: "6px", marginBottom: "3px" } },
                      el("strong", null, p.name || "未命名母题"),
                      p.preferredLayout || p.pageRange
                        ? el("span", { class: "te-spec-pill" }, [p.preferredLayout, p.pageRange].filter(Boolean).join(" · "))
                        : null
                    ),
                    p.formula ? el("div", null, p.formula) : null
                  )
                )
              )
            : el("span", { class: "muted", style: { fontSize: "12px" } }, "暂无沉淀母题，点击上方「让主编拍板」或喂入样本后自动生成。")
        ),
        el(
          "div",
          { class: "te-brief-section" },
          el("span", { class: "te-brief-section-title" }, `🚫 避雷红线 (${antiPatterns.length})`),
          antiPatterns.length
            ? el("div", { class: "te-chip-list" },
                ...antiPatterns.map((ap) => el("span", { class: "te-brief-anti-chip" }, `✕ ${ap}`))
              )
            : el("span", { class: "muted", style: { fontSize: "12px" } }, "暂无避雷红线；拍板后点「👎 没感觉」会自动沉淀你的专属雷区。")
        )
      ),
      hotCands.length
        ? el(
            "div",
            { class: "te-brief-section" },
            el("span", { class: "te-brief-section-title" }, "🔥 本地素材库热度前 3（一键送入筛题或整容）"),
            el(
              "div",
              { class: "te-hot-list" },
              ...hotCands.map((it) =>
                el("div", { class: "te-hot-row" },
                  el("div", { class: "te-hot-row-info" },
                    el("span", { class: "te-hot-row-title", title: it.title }, it.title),
                    el("div", { class: "row", style: { gap: "5px", flexWrap: "wrap" } },
                      it.platform ? el("span", { class: "te-spec-pill" }, platformLabel(it.platform)) : null,
                      it.outlier >= 1.8 ? el("span", { class: "te-spec-pill is-hot" }, `🔥 ${it.outlier}×`) : null,
                      it.likes > 0 ? el("span", { class: "te-spec-pill" }, `👍 ${it.likes}`) : null
                    )
                  ),
                  el("div", { class: "row", style: { gap: "5px", flexShrink: 0 } },
                    el("button", {
                      type: "button",
                      class: "btn btn-sm",
                      onClick: () => {
                        enqueueFilterCandidates([it]);
                        toast("已加入待筛队列，点击「让主编拍板」即可筛选");
                      },
                    }, "加入筛题"),
                    el("button", {
                      type: "button",
                      class: "btn btn-sm",
                      onClick: () => {
                        state.mode = "rewrite";
                        state.modeInitialized = true;
                        state.promptText = it.summary ? `${it.title}\n（背景：${it.summary}）` : it.title;
                        render();
                      },
                    }, "旧题整容")
                  )
                )
              )
            )
          )
        : null
    );
  }

  function renderResultsStage() {
    const sess = state.currentSession;
    if (!sess) return null;

    const picks = allSessionPicks(sess);
    const pkEntries = Array.isArray(sess.pkEntries) ? sess.pkEntries : [];
    const rejected = Array.isArray(sess.rejected) ? sess.rejected : [];
    const imgModel = resolveImageModelInfo(state.models);

    const historyToggleBtn = state.sessions.length > 1
      ? el(
          "button",
          {
            type: "button",
            class: "btn btn-sm" + (state.historyOpen ? " is-active" : ""),
            onClick: () => {
              state.historyOpen = !state.historyOpen;
              render();
            },
          },
          state.historyOpen ? `收起历史拍板 (${state.sessions.length})` : `🕘 历史拍板 (${state.sessions.length})`
        )
      : null;

    const historyDrawer = state.historyOpen && state.sessions.length > 1
      ? el(
          "div",
          { class: "te-history-drawer" },
          ...state.sessions.map((s) => {
            const hasPk = Array.isArray(s.pkEntries) && s.pkEntries.some((p) => p.imagePath);
            const active = s.id === sess.id;
            return el(
              "button",
              {
                type: "button",
                class: "te-history-item" + (active ? " is-active" : ""),
                onClick: () => {
                  state.currentSession = s;
                  const sessRatio = s.primaryPick?.recommendedSpec?.ratio || defaultRatioForPlatform(s.platform || activeEditor()?.platform);
                  if (sessRatio) state.previewRatio = sessRatio;
                  state.pkSelectedIds = new Set();
                  state.editingPickIds = new Set();
                  state.historyOpen = false;
                  render();
                },
              },
              el(
                "div",
                { class: "te-history-item-main" },
                el("span", { class: "te-spec-pill" }, MODE_LABELS[s.mode] || s.mode || "拍板"),
                el("span", { class: "te-history-title" }, s.primaryPick?.coverTitle || s.inputSummary || "未命名拍板")
              ),
              el(
                "div",
                { class: "te-history-meta" },
                hasPk ? el("span", { class: "te-spec-pill is-hot" }, "🎨 含试水图") : null,
                el("span", null, fmtShortTime(s.createdAt))
              )
            );
          })
        )
      : null;

    const pkBar =
      state.pkSelectedIds.size > 0
        ? el(
            "div",
            { class: "te-pk-bar" },
            el(
              "div",
              { class: "col", style: { gap: "3px" } },
              el("strong", { style: { fontSize: "13.5px", color: "#92400e" } }, `🎨 封面试水 PK：已勾选 ${state.pkSelectedIds.size} 张候选封面`),
              el("span", { class: "muted", style: { fontSize: "12px" } }, "并行生成 1K 单图封面（不展开全套），先看哪张手绘封面最想点开，再一键展开全套。"),
              el("span", { class: "te-pk-cost-note" }, `当前出图模型：${imgModel.label} · 预计消耗 ${state.pkSelectedIds.size} 张 1K 单图额度`)
            ),
            el(
              "button",
              {
                type: "button",
                class: "btn btn-primary btn-sm",
                disabled: state.pkRunning,
                onClick: runCoverPK,
              },
              state.pkRunning ? "正在并行渲染 1K 试水封面…" : `🎨 并行画封面试水 (${state.pkSelectedIds.size} 张 1K)`
            )
          )
        : null;

    let pkLoaderHost = null;
    if (state.pkRunning) {
      pkLoaderHost = el("div", { class: "te-pk-loader-host" });
      createHandrawLoaderOverlay(pkLoaderHost, {
        title: `正在并行绘制 ${Math.max(1, state.pkSelectedIds.size)} 张 1K 试水封面`,
        subtitle: `使用 ${imgModel.label} 低成本试水封面视觉，完成后自动并排对比`,
        sealText: "画",
        inline: true,
        compact: true,
        steps: [
          { label: "并行提交 1K 单图封面生图任务", durationMs: 1600 },
          { label: "等待封面渲染显影并保存对比记录", durationMs: 6000 },
        ],
      });
    }

    const pkStage = pkEntries.length
      ? el(
          "div",
          { class: "col", style: { gap: "8px" } },
          el("strong", { style: { fontSize: "14px" } }, "🖼️ 真实手绘封面 PK 对比（点击胜出封面一键展开整套图文）"),
          el(
            "div",
            { class: "te-pk-grid" },
            ...pkEntries.map((entry) => {
              const matchedPick = picks.find((x) => x.pick.id === entry.pickId)?.pick;
              return el(
                "div",
                { class: "te-pk-card" },
                el(
                  "div",
                  { class: "te-pk-img-box" },
                  entry.imagePath
                    ? el("img", { src: localImg(entry.imagePath), alt: matchedPick?.coverTitle || "封面试水成片" })
                    : "等待图片显影…"
                ),
                el("strong", { style: { fontSize: "13px" } }, matchedPick?.coverTitle || entry.pickId),
                matchedPick
                  ? el(
                      "button",
                      {
                        type: "button",
                        class: "btn btn-primary btn-sm",
                        onClick: () => handoffToCreate(matchedPick, entry),
                      },
                      "🚀 以这张封面展开整套图文"
                    )
                  : null
              );
            })
          )
        )
      : null;

    const rejectedDrawer = rejected.length
      ? el(
          "details",
          { class: "te-rejected-box" },
          el("summary", null, `❌ 主编已帮你毙掉 ${rejected.length} 条踩雷选题（展开查看避坑原因）`),
          el(
            "div",
            { class: "te-rejected-list" },
            ...rejected.map((rej) =>
              el(
                "div",
                { class: "te-rejected-item" },
                el("strong", { style: { color: "#8f3122" } }, `✕ ${rej.title}`),
                el("div", null, rej.reason),
                rej.hitRule ? el("div", { class: "muted", style: { fontSize: "11.5px" } }, `命中避雷：${rej.hitRule}`) : null
              )
            )
          )
        )
      : null;

    const ratioMiniSel = el("select", {
      class: "input",
      style: { width: "auto", fontSize: "12px", padding: "3px 8px" },
      title: "仅切换下方模拟封面的预览比例",
      onChange: () => {
        state.previewRatio = ratioMiniSel.value;
        render();
      },
    }, ...RATIO_PREVIEW_OPTIONS.map((r) => el("option", { value: r.id, selected: r.id === state.previewRatio }, `预览画幅 ${r.label}`)));

    return el(
      "div",
      { class: "te-results-stage" },
      renderOutcomesStrip(),
      el(
        "div",
        { class: "te-results-head" },
        el("div", { class: "te-gut-prompt" }, "👀「如果你现在刷手机，你会点开哪张？」"),
        el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
          ratioMiniSel,
          historyToggleBtn
        )
      ),
      historyDrawer,
      pkBar,
      pkLoaderHost,
      el("div", { class: "te-picks-grid" }, ...picks.map((x) => renderPickCard(x.pick, x.isPrimary))),
      pkStage,
      rejectedDrawer
    );
  }

  function renderOnboarding() {
    return el(
      "div",
      { class: "te-onboarding" },
      el(
        "div",
        { class: "te-onboarding-head" },
        el(
          "div",
          null,
          el("h2", null, "🎯 你的私人选题主编"),
          el("p", null, "不再手写一堆表单。直接让 AI 读取你现有的雷达、爆款库、本地文章、已购档案和作品，一键生成专属主编与可编辑规则卡 —— 每次只给你 1 个主推 + 2 个差异化备选，自带模拟手绘封面和四维选题体检。")
        ),
        el(
          "button",
          { type: "button", class: "btn btn-sm", onClick: openCreateEditorModal },
          "手动创建"
        )
      ),
      buildAutoBootstrapCard({ compact: false }),
      el("div", { class: "te-tpl-section-title" }, "或直接启用开箱官方主编模板"),
      el(
        "div",
        { class: "te-tpl-grid" },
        ...state.templates.map((tpl) => {
          const btn = el(
            "button",
            {
              type: "button",
              class: "btn btn-sm",
              style: { marginTop: "auto" },
              onClick: () => void activateTemplate(tpl.id, btn),
            },
            "选用这位主编"
          );
          return el(
            "div",
            { class: "te-tpl-card" },
            el(
              "div",
              { class: "te-tpl-title" },
              el("strong", null, tpl.name),
              el("span", { class: "te-tpl-tag" }, tpl.badge || platformLabel(tpl.platform))
            ),
            el("p", { class: "te-tpl-tagline" }, tpl.description),
            el(
              "div",
              { class: "te-tpl-rules" },
              ...(tpl.patterns || []).slice(0, 2).map((p) => el("div", null, `• ${p.name}：${p.formula}`)),
              tpl.antiPatterns && tpl.antiPatterns[0]
                ? el("div", { class: "te-tpl-anti" }, `✕ 避雷：${tpl.antiPatterns[0]}`)
                : null
            ),
            btn
          );
        })
      )
    );
  }

  function render() {
    if (!mountHost || !mountHost.isConnected) return;
    const scrollHost = getScrollHost();
    const prevScrollTop = scrollHost ? scrollHost.scrollTop : 0;

    clear(mountHost);

    const wrap = el("div", { class: "te-root" });
    if (state.loading && !state.loaded) {
      wrap.append(el("div", { class: "muted", style: { padding: "28px", textAlign: "center" } }, "正在唤醒你的选题主编…"));
      mountHost.append(wrap);
      return;
    }

    if (!state.editors.length) {
      wrap.append(renderOnboarding());
      mountHost.append(wrap);
      if (scrollHost && prevScrollTop > 0) scrollHost.scrollTop = prevScrollTop;
      return;
    }

    const ed = activeEditor();

    const editorSel = el(
      "select",
      {
        class: "input te-editor-select",
        onChange: async () => {
          state.activeEditorId = editorSel.value;
          saveLocal(TE_ACTIVE_EDITOR_KEY, state.activeEditorId);
          await loadActiveEditorDetail(state.activeEditorId);
          render();
        },
      },
      ...state.editors.map((item) =>
        el("option", { value: item.id, selected: item.id === ed.id }, `${item.name} · ${platformLabel(item.platform)}`)
      )
    );

    const modelPicker = state.models
      ? createTextModelPicker(state.models, state.textModelRef, "text", (v) => {
          state.textModelRef = v || "";
          saveLocal(TE_TEXT_MODEL_KEY, state.textModelRef);
        }, { allowEmpty: true, compact: true })
      : null;

    const totalSamples = (ed.positiveCount || 0) + (ed.negativeCount || 0) || state.activeSamples.length;
    const needUpgrade = (ed.feedbackSinceCompile || 0) >= 3;
    const topBar = el(
      "div",
      { class: "te-topbar" },
      el(
        "div",
        { class: "te-topbar-left" },
        editorSel,
        el("span", { class: "te-ver-pill", title: ed.skillId ? `已同步专属规则：${ed.skillId}` : "" }, formatEditorVersionText(ed)),
        el("button", { type: "button", class: "btn btn-sm", onClick: openCreateEditorModal }, "＋ 新建主编")
      ),
      el(
        "div",
        { class: "te-topbar-right" },
        modelPicker ? modelPicker.el : null,
        el("button", {
          type: "button",
          class: "btn btn-sm" + (needUpgrade ? " te-upgrade-btn" : ""),
          title: "前往独立「⚗️ 蒸馏工坊」调教该主编：喂正反例、对比历史版本、查看规则变化",
          onClick: () => {
            if (typeof onOpenDistill === "function") {
              onOpenDistill(ed.id, "debug");
            } else if (ctx?.go) {
              ctx.go("distill", { role: "editor", id: ed.id, step: "debug" });
            }
          },
        }, needUpgrade
          ? `⚗️ 去蒸馏工坊调教（已学 ${totalSamples} 条 · 可升级）`
          : `⚗️ 去蒸馏工坊调教（已学 ${totalSamples} 条）`)
      )
    );

    // Decision Panel
    const modeTabs = el(
      "div",
      { class: "te-mode-tabs", role: "tablist" },
      ...[
        { id: "filter", label: `🔍 从素材库筛题${state.filterQueue.length ? ` (${state.filterQueue.length})` : ""}` },
        { id: "generate", label: "💡 直接帮我出题" },
        { id: "rewrite", label: "🩺 旧题整容" },
      ].map((m) =>
        el(
          "button",
          {
            type: "button",
            role: "tab",
            class: "te-mode-tab" + (state.mode === m.id ? " is-active" : ""),
            "aria-selected": String(state.mode === m.id),
            onClick: () => {
              state.mode = m.id;
              state.modeInitialized = true;
              render();
            },
          },
          m.label
        )
      )
    );

    const targetRatioSwitch = el(
      "div",
      { class: "te-ratio-switch", role: "group", "aria-label": "目标平台与画幅" },
      el("span", null, "目标平台："),
      ...TARGET_PLATFORM_SWITCH.map((opt) =>
        el(
          "button",
          {
            type: "button",
            class: "te-ratio-btn" + (state.targetPlatform === opt.platform ? " is-active" : ""),
            onClick: () => {
              state.targetPlatform = opt.platform;
              state.targetRatio = opt.ratio;
              if (!state.currentSession) state.previewRatio = opt.ratio;
              render();
            },
          },
          opt.label
        )
      )
    );

    const inputArea = el("div", { class: "col", style: { gap: "8px" } });
    if (state.mode === "filter") {
      const c = state.localPool.counts || {};
      const totalLocal = (c.radar || 0) + (c.vault || 0) + (c.archive || 0);
      const sourceDefs = [
        ["radar", `对标雷达 (${c.radar || 0})`],
        ["vault", `我的爆款库 (${c.vault || 0})`],
        ["archive", `已购档案 (${c.archive || 0})`],
      ];
      if (state.filterQueue.length) {
        inputArea.append(
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
            el("span", { style: { fontSize: "12.5px", fontWeight: 600 } }, `已选定 ${state.filterQueue.length} 条候选素材待主编筛选：`),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => {
                state.filterQueue = [];
                saveSessionQueue(state.filterQueue);
                if (typeof onQueueChanged === "function") onQueueChanged(0);
                render();
              },
            }, "清空")
          ),
          el("div", { class: "te-queue-chips" },
            ...state.filterQueue.map((item, idx) =>
              el("span", { class: "te-queue-chip", title: item.title },
                el("span", null, item.title),
                el("button", {
                  type: "button",
                  title: "移出",
                  onClick: () => {
                    state.filterQueue.splice(idx, 1);
                    saveSessionQueue(state.filterQueue);
                    if (typeof onQueueChanged === "function") onQueueChanged(state.filterQueue.length);
                    render();
                  },
                }, "×")
              )
            )
          )
        );
      } else {
        inputArea.append(el("div", { class: "te-calm-hint" },
          totalLocal > 0
            ? `已自动连接本地素材库（共 ${totalLocal} 条雷达/爆款/档案），无需填表，直接点右下角「让主编拍板」即可挑出 1 个今日主推。`
            : "本地素材库暂时为空，可展开下方手动粘贴几条候选标题，或切换到「💡 直接帮我出题」。"
        ));
      }

      const pasteArea = el("textarea", {
        class: "input te-input-textarea",
        placeholder: "可选：每行粘贴一条你想对比的候选标题…",
        onInput: () => { state.filterPasteText = pasteArea.value; },
      }, state.filterPasteText);

      const isFoldOpen = state.filterFoldOpen !== null
        ? state.filterFoldOpen
        : (Boolean(state.filterPasteText.trim()) || totalLocal === 0);

      const filterFold = el("details", { class: "te-manual-fold", open: isFoldOpen },
        el("summary", null, "⚙ 筛选范围与手动贴题（可选）"),
        el("div", { class: "col", style: { gap: "8px", paddingTop: "8px" } },
          el("div", { class: "te-src-chips" },
            ...sourceDefs.map(([k, lbl]) => el("button", {
              type: "button",
              class: "te-src-chip" + (state.autoSources.has(k) ? " is-active" : ""),
              onClick: () => {
                if (state.autoSources.has(k)) {
                  if (state.autoSources.size <= 1) {
                    toast("至少保留 1 个素材来源");
                    return;
                  }
                  state.autoSources.delete(k);
                } else {
                  state.autoSources.add(k);
                }
                render();
              },
            }, lbl)),
            el("button", {
              type: "button",
              class: "te-src-chip" + (state.preferComments ? " is-active" : ""),
              onClick: () => { state.preferComments = !state.preferComments; render(); },
            }, `优先含热评${c.withComments ? ` (${c.withComments})` : ""}`)
          ),
          pasteArea
        )
      );
      filterFold.addEventListener("toggle", () => {
        state.filterFoldOpen = filterFold.open;
      });
      inputArea.append(filterFold);
    } else if (state.mode === "generate") {
      const quickPrompts = [
        "帮我挑今天最值得发的一篇",
        "做一个让人忍不住收藏的反常识干货",
        "做一个容易引评论的争议痛点角度",
      ];
      const genArea = el("textarea", {
        class: "input te-input-textarea",
        placeholder: "输入今天想聊的方向（留空也行，主编会直接按你的口味和近期热点出题）…",
        onInput: () => {
          state.promptText = genArea.value;
          genRecall.update(genArea.value);
        },
      }, state.promptText);
      const genRecall = createVaultRecallController({
        label: "相关旧藏可一并参考",
        onPick: (h) => {
          const line = h.reuseSummary || h.hookFormula || h.transcriptSnippet || h.title;
          state.promptText = state.promptText ? `${state.promptText.trim()}\n参考旧藏：${line}` : `参考旧藏：${line}`;
          genArea.value = state.promptText;
        },
      });
      if (state.promptText) genRecall.update(state.promptText);
      inputArea.append(
        el("div", { class: "te-quick-prompts" },
          ...quickPrompts.map((q) => el("button", {
            type: "button",
            class: "te-quick-chip",
            onClick: () => {
              state.promptText = q;
              genArea.value = state.promptText;
              genRecall.update(state.promptText);
            },
          }, q))
        ),
        genRecall.el,
        genArea
      );
    } else {
      const rwArea = el("textarea", {
        class: "input te-input-textarea",
        placeholder: "输入一个觉得平淡的旧标题/想法，或点上方从本地库选一条，主编会帮你重塑成 1 主推 + 2 备选…",
        onInput: () => { state.promptText = rwArea.value; },
      }, state.promptText);
      inputArea.append(
        el("div", { class: "row", style: { gap: "8px", alignItems: "center" } },
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => openLocalPickerModal({
              title: "选择一条本地素材进行选题整容",
              onPickSingle: (it) => {
                state.promptText = it.summary ? `${it.title}\n（背景：${it.summary}）` : it.title;
                rwArea.value = state.promptText;
              },
            }),
          }, "📂 从本地库选一条旧题")
        ),
        rwArea
      );
    }

    const decideBtn = el(
      "button",
      {
        type: "button",
        class: "btn btn-primary",
        disabled: state.deciding,
        onClick: runDecide,
      },
      state.deciding ? "主编审稿拍板中…" : "✨ 让主编拍板"
    );

    const decisionPanel = el(
      "div",
      { class: "te-decision-panel" },
      el("div", { class: "te-mode-row" }, modeTabs, targetRatioSwitch),
      inputArea,
      el("div", { class: "te-decision-foot" },
        el("span", { class: "muted", style: { fontSize: "12px" } },
          ed.tasteProfile ? `当前口味：${ed.tasteProfile.slice(0, 52)}${ed.tasteProfile.length > 52 ? "…" : ""}` : ""
        ),
        decideBtn
      )
    );

    wrap.append(topBar, decisionPanel);
    if (state.deciding) {
      const stageLoaderHost = el("div", { class: "te-decide-loader-host" });
      createHandrawLoaderOverlay(stageLoaderHost, {
        title: "主编正在审稿拍板",
        subtitle: "对照你的主编规则、社媒数据与四维选题体检，帮你挑出今日最值得做的一篇",
        sealText: "审",
        inline: true,
        steps: [
          { label: "读取候选素材原文、热评与社媒表现", durationMs: 2200 },
          { label: "剔除踩雷与正确废话，筛选 1 主推 + 2 备选", durationMs: 3800 },
          { label: "绘制模拟封面构图并完成四维选题体检", durationMs: 4200 },
        ],
      });
      wrap.append(stageLoaderHost);
    }
    const stage = renderResultsStage();
    if (stage) {
      wrap.append(stage);
    } else if (!state.deciding && ed) {
      wrap.append(renderEmptyBrief(ed));
    }
    mountHost.append(wrap);
    if (scrollHost && prevScrollTop > 0) {
      scrollHost.scrollTop = prevScrollTop;
    }
  }

  async function mount(container, opts = {}) {
    mountHost = container;
    if (opts.seedPrompt) {
      state.promptText = String(opts.seedPrompt);
      state.mode = "generate";
      state.modeInitialized = true;
    }
    const wantEditorId = String(opts.editorId || "").trim();
    if (!state.loaded) {
      render();
      await Promise.all([refreshEditorsList(wantEditorId), loadModels(), loadLocalPool()]);
    } else {
      const tasks = [];
      if (!state.models) tasks.push(loadModels());
      if (wantEditorId && wantEditorId !== state.activeEditorId) {
        tasks.push(refreshEditorsList(wantEditorId));
      }
      tasks.push(loadLocalPool());
      await Promise.all(tasks);
    }
    render();
    if (opts.autoDecide && activeEditor()) {
      state.mode = "filter";
      state.modeInitialized = true;
      state.autoSources = new Set(["radar", "vault", "archive"]);
      void runDecide();
    }
  }

  return {
    mount,
    enqueueFilterCandidates,
    getQueueCount,
    openFeedSampleModal,
    refresh: async () => {
      await Promise.all([refreshEditorsList(state.activeEditorId), loadLocalPool()]);
      render();
    },
  };
}
