// 选题主编（个人爆款选题 Skill 训练工坊 + 毒舌主编决策台 + 模拟封面 + 4D红绿灯 + 封面试水 PK）(#822)
import { api, clear, closeModal, confirmModal, copyText, el, localImg, showModal, showStackedModal, toast } from "../api.js";
import { createHandrawLoaderOverlay } from "../handraw-loader.js";
import { createTextModelPicker } from "../skills-ui.js";
import { createVaultRecallController } from "../vault-recall.js";
import { openSampleCurationWorkbench } from "./topic-editor-samples.js";

const TE_TEXT_MODEL_KEY = "handraw.topicEditor.textModelRef.v1";
const TE_ACTIVE_EDITOR_KEY = "handraw.topicEditor.activeEditorId.v1";

const PLATFORM_OPTIONS = [
  { id: "xiaohongshu", label: "小红书", ratio: "3:4" },
  { id: "wechat_article", label: "公众号", ratio: "2.35:1" },
  { id: "x", label: "X / 长文", ratio: "16:9" },
  { id: "douyin", label: "抖音 / 短视频", ratio: "3:4" },
];

const RATIO_PREVIEW_OPTIONS = [
  { id: "3:4", label: "3:4 小红书", cls: "ratio-3x4", platform: "xiaohongshu" },
  { id: "2.35:1", label: "2.35:1 公众号", cls: "ratio-235", platform: "wechat_article" },
  { id: "16:9", label: "16:9 X", cls: "ratio-16x9", platform: "x" },
];

const LIGHT_DEFS = [
  { key: "visualizable", label: "能不能画出来" },
  { key: "hook3s", label: "3 秒看不懂" },
  { key: "saveWorthy", label: "划走后不后悔" },
  { key: "infoGap", label: "是不是正确废话" },
];

const POS_REASON_TAGS = [
  "反常识戳痛点",
  "一眼能画出画面",
  "收藏型强干货",
  "评论区天然有争议",
  "标题3秒钩子强",
  "极度贴合我人设",
];

const NEG_REASON_TAGS = [
  "太大太空假大空",
  "太像营销号套路",
  "全是抽象概念画不出",
  "正确废话没新意",
  "和我人设风格不符",
  "审美疲劳老掉牙",
];

const REJECT_FEEDBACK_REASONS = [
  "太大太虚",
  "太像营销号",
  "画出来太乱",
  "和我人设不符",
];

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

function platformLabel(id) {
  const hit = PLATFORM_OPTIONS.find((p) => p.id === id);
  return hit ? hit.label : (id || "小红书");
}

function defaultRatioForPlatform(platform) {
  if (platform === "wechat_article") return "2.35:1";
  if (platform === "x" || platform === "x_article") return "16:9";
  return "3:4";
}

function ratioClassFor(ratio) {
  if (ratio === "2.35:1") return "ratio-235";
  if (ratio === "16:9") return "ratio-16x9";
  return "ratio-3x4";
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
    // 4-panel storyboard sketch
    add("rect", { x: 4, y: 4, width: 25, height: 20, rx: 3 });
    add("rect", { x: 35, y: 4, width: 25, height: 20, rx: 3 });
    add("rect", { x: 4, y: 28, width: 25, height: 20, rx: 3 });
    add("rect", { x: 35, y: 28, width: 25, height: 20, rx: 3 });
    add("circle", { cx: 14, cy: 14, r: 4 });
    add("path", { d: "M42 15 L52 15 M42 11 L49 11" });
    add("path", { d: "M10 38 L22 38 M12 34 L20 34" });
    add("path", { d: "M44 35 L50 41 L55 34" });
  } else if (kind === "IG") {
    // Structured infographic / comparison cards
    add("rect", { x: 4, y: 4, width: 56, height: 10, rx: 2.5 });
    add("rect", { x: 4, y: 18, width: 26, height: 30, rx: 3 });
    add("rect", { x: 34, y: 18, width: 26, height: 30, rx: 3 });
    add("path", { d: "M9 26 L24 26 M9 33 L21 33 M9 40 L25 40" });
    add("path", { d: "M39 26 L54 26 M39 33 L51 33 M39 40 L55 40" });
  } else {
    // SC visual hero + hand-drawn callout
    add("rect", { x: 4, y: 4, width: 56, height: 44, rx: 4 });
    add("circle", { cx: 22, cy: 23, r: 9 });
    add("path", { d: "M12 40 C15 33 29 33 32 40" });
    add("path", { d: "M37 16 L54 16 M37 23 L51 23 M37 30 L48 30" });
  }
  return svg;
}

function buildPreparedTopic(pick, editor, session, pkEntry, fallbackRatio) {
  const spec = pick.recommendedSpec || {};
  const layoutId = String(spec.layout || "").trim();
  const isComic = /^SB-/i.test(layoutId) || String(spec.layoutKind || "").toUpperCase() === "SB";
  const ratio = String(spec.ratio || fallbackRatio || defaultRatioForPlatform(editor?.platform) || "3:4").trim();
  const rawOutline = Array.isArray(spec.outline) ? spec.outline.map((s) => String(s || "").trim()).filter(Boolean) : [];
  const targetPages = Math.max(1, Math.min(9, Number(spec.pageCount || rawOutline.length || (isComic ? 4 : 1))));

  const pages = [];
  if (rawOutline.length > 0) {
    rawOutline.slice(0, 9).forEach((line, idx) => {
      const isP1 = idx === 0;
      pages.push({
        title: isP1 ? (isComic ? `第 1 格 · ${pick.coverTitle}` : pick.coverTitle) : `第 ${idx + 1} 页`,
        subject: isP1 && pick.visualScene ? `${pick.visualScene}。${line}` : line,
        displayCopy: isP1 && !isComic ? [pick.coverTitle, pick.coverSubtitle].filter(Boolean).join("\n") : "",
        layout: layoutId,
        ratio,
      });
    });
  } else {
    pages.push({
      title: pick.coverTitle || "精选选题",
      subject: pick.visualScene || pick.angleSummary || pick.coverTitle || "",
      displayCopy: isComic ? "" : [pick.coverTitle, pick.coverSubtitle].filter(Boolean).join("\n"),
      layout: layoutId,
      ratio,
    });
    for (let i = 1; i < targetPages; i++) {
      pages.push({
        title: `第 ${i + 1} 页`,
        subject: `${pick.coverTitle} — 第 ${i + 1} 幕：延续主视觉与人物设定，围绕「${pick.angleSummary || pick.hardReason || pick.coverTitle}」展开具体场景与细节`,
        displayCopy: "",
        layout: layoutId,
        ratio,
      });
    }
  }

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
  const state = {
    loaded: false,
    loading: false,
    editors: [],
    templates: [],
    activeEditorId: loadSaved(TE_ACTIVE_EDITOR_KEY, ""),
    activeSamples: [],
    sessions: [],
    currentSession: null,
    subview: "decide", // decide | workshop
    wsSampleFilter: "all", // all | pos | neg
    wsRightTab: "rules", // rules | skill | versions
    wsCompiling: false,
    wsBanner: "",
    mode: "filter", // filter | generate | rewrite
    modeInitialized: false,
    previewRatio: "3:4",
    promptText: "",
    filterQueue: [], // TopicCandidateInput[]
    filterPasteText: "",
    autoSources: new Set(["radar", "vault", "archive"]),
    useLocalContext: true,
    preferComments: false,
    localPool: { items: [], counts: { radar: 0, vault: 0, archive: 0, works: 0, withComments: 0 } },
    localPoolLoaded: false,
    bootstrapping: false,
    bootstrapHint: "",
    bootstrapSources: new Set(["radar", "vault", "works", "archive"]),
    deciding: false,
    fixingKey: "", // `${pickId}:${lightKey}`
    pkSelectedIds: new Set(),
    pkRunning: false,
    models: null,
    textModelRef: loadSaved(TE_TEXT_MODEL_KEY, ""),
  };

  let mountHost = null;

  function activeEditor() {
    if (!state.editors.length) return null;
    const hit = state.editors.find((e) => e.id === state.activeEditorId);
    return hit || state.editors[0];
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
        // Auto-select smart filter mode when user has real local data
        if (!state.modeInitialized) {
          state.modeInitialized = true;
          const totalCands = (res.counts.radar || 0) + (res.counts.vault || 0) + (res.counts.archive || 0);
          state.mode = totalCands > 0 ? "filter" : "generate";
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
    const list = [
      ["radar", "📡 雷达", c.radar || 0],
      ["vault", "🔥 爆款库", c.vault || 0],
      ["archive", "🗂 已购档案", c.archive || 0],
      ["works", "🖼️ 作品", c.works || 0],
    ];
    return list;
  }

  function buildAutoBootstrapCard({ compact = false, onDone = null } = {}) {
    const c = state.localPool.counts || {};
    const totalData = (c.radar || 0) + (c.vault || 0) + (c.archive || 0) + (c.works || 0);
    const hintIn = el("input", {
      class: "input",
      value: state.bootstrapHint || "",
      placeholder: "可选：补一句方向（留空也行，AI 会自动从你的数据里归纳赛道与口味）",
      onInput: () => { state.bootstrapHint = hintIn.value; },
    });
    const srcChips = el("div", { class: "te-src-chips" },
      ...buildLocalDataBadges(c).map(([k, lbl, cnt]) => {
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
                const key = buildLocalDataBadges(c)[idx][0];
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
      disabled: state.bootstrapping || totalData === 0,
      onClick: () => void runAutoBootstrap({ hint: hintIn.value, onDone }),
    }, state.bootstrapping ? "⏳ AI 正在通读本地数据…" : (totalData > 0 ? "✨ AI 读取现有数据一键生成专属主编" : "本地暂无数据（请先用下方模板）"));

    const bootCard = el("div", { class: "te-auto-boot-card" + (compact ? " is-compact" : "") },
      el("div", { class: "te-auto-boot-head" },
        el("strong", null, "✨ 零手填冷启动：让 AI 从你的现有数据里“长出”专属主编"),
        el("span", { class: "te-tpl-tag" }, "推荐")
      ),
      el("p", { class: "te-auto-boot-desc" },
        totalData > 0
          ? `检测到你本地已有 ${totalData} 条真实数据（自动读取高爆发动态、爆款收藏与近期作品），无需手写人设和母题，一键生成主编人设 + 首批正反例样本 + 本地 SKILL.md。`
          : "当前本地还没有雷达/爆款/作品数据，可以先启用下方官方开箱模板，或先去爆款库收藏几条后再一键生成。"
      ),
      srcChips,
      el("div", { class: "te-auto-boot-row" }, hintIn, goBtn)
    );
    if (state.bootstrapping) {
      createHandrawLoaderOverlay(bootCard, {
        title: "AI 正在通读你的本地素材库",
        subtitle: "自动归纳垂直赛道、挑出首批正反例，并为你生成专属主编与 SKILL.md",
        sealText: "生",
        inline: true,
        compact: compact,
        steps: [
          { label: "扫描雷达、爆款收藏与近期作品原文", durationMs: 2200 },
          { label: "提炼高频爆款母题与绝对避雷红线", durationMs: 3600 },
          { label: "装入首批正反例并写入本地 SKILL.md", durationMs: 4200 },
        ],
      });
    }
    return bootCard;
  }

  function openLocalPickerModal({ title = "从现有本地库选择一条素材", single = true, onPickSingle = null, onImportBatch = null } = {}) {
    let curSrc = "all";
    let kw = "";
    let items = [];
    let loading = true;
    const picked = new Map(); // key -> { item, isPositive }
    const listHost = el("div", { class: "te-picker-list" });
    const countLabel = el("span", { class: "muted", style: { fontSize: "12px" } }, "");
    const importBtn = !single
      ? el("button", { type: "button", class: "btn btn-primary btn-sm", disabled: true }, "导入所选样本")
      : null;

    let dlg = null;

    const srcLabels = { radar: "📡 雷达", vault: "🔥 爆款库", archive: "🗂 档案", works: "🖼️ 作品" };
    const itemKey = (it) => `${it.sourceType}:${it.id || it.title}`;

    const syncImportBtn = () => {
      if (!importBtn) return;
      importBtn.disabled = picked.size === 0;
      importBtn.textContent = picked.size ? `✓ 批量导入所选 (${picked.size} 条)` : "导入所选样本";
    };

    const renderList = () => {
      clear(listHost);
      if (loading) {
        listHost.append(el("div", { class: "muted", style: { padding: "20px", textAlign: "center" } }, "正在读取本地数据…"));
        return;
      }
      if (!items.length) {
        listHost.append(el("div", { class: "muted", style: { padding: "20px", textAlign: "center" } }, "没有匹配的本地条目"));
        return;
      }
      items.forEach((it) => {
        const k = itemKey(it);
        const sel = picked.get(k);
        const badges = [
          el("span", { class: "te-spec-pill" }, srcLabels[it.sourceType] || it.sourceType),
          it.likes > 0 ? el("span", { class: "te-spec-pill" }, `👍 ${it.likes}`) : null,
          it.collects > 0 ? el("span", { class: "te-spec-pill" }, `⭐ ${it.collects}`) : null,
          it.outlier >= 1.8 ? el("span", { class: "te-spec-pill is-hot" }, `🔥 ${it.outlier}×`) : null,
          it.growth24h > 0 ? el("span", { class: "te-spec-pill is-rise" }, `📈 +${it.growth24h}/24h`) : null,
          it.topComments?.length ? el("span", { class: "te-spec-pill" }, `💬 ${it.topComments.length}热评`) : null,
          it.rating === "hot" ? el("span", { class: "te-spec-pill is-hot" }, "小爆") : null,
          it.rating === "cold" ? el("span", { class: "te-spec-pill" }, "偏凉") : null,
        ].filter(Boolean);

        const rightCtrls = single
          ? el("button", {
              type: "button",
              class: "btn btn-sm btn-primary",
              onClick: () => {
                dlg?._closeSelf?.();
                onPickSingle?.(it);
              },
            }, "选用")
          : el("div", { class: "row", style: { gap: "4px", flexShrink: 0 } },
              el("button", {
                type: "button",
                class: "btn btn-sm" + (sel?.isPositive === true ? " btn-primary" : ""),
                onClick: () => {
                  if (sel?.isPositive === true) picked.delete(k);
                  else picked.set(k, { item: it, isPositive: true });
                  syncImportBtn();
                  renderList();
                },
              }, "👍 正例"),
              el("button", {
                type: "button",
                class: "btn btn-sm" + (sel?.isPositive === false ? " btn-danger" : ""),
                onClick: () => {
                  if (sel?.isPositive === false) picked.delete(k);
                  else picked.set(k, { item: it, isPositive: false });
                  syncImportBtn();
                  renderList();
                },
              }, "👎 反例")
            );

        listHost.append(el("div", { class: "te-picker-row" + (sel ? " is-picked" : "") },
          el("div", { class: "col", style: { gap: "3px", minWidth: 0, flex: 1 } },
            el("div", { class: "row", style: { gap: "4px", flexWrap: "wrap", alignItems: "center" } }, ...badges),
            el("strong", { style: { fontSize: "12.5px", lineHeight: "1.35" } }, it.title),
            it.summary ? el("span", { class: "muted", style: { fontSize: "11.5px", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" } }, it.summary) : null
          ),
          rightCtrls
        ));
      });
      countLabel.textContent = `共 ${items.length} 条可用素材`;
    };

    const reload = async () => {
      loading = true;
      renderList();
      const res = await loadLocalPool({ source: curSrc, q: kw, limit: 30 });
      items = Array.isArray(res?.items) ? res.items : [];
      loading = false;
      renderList();
    };

    const searchIn = el("input", { class: "input", placeholder: "搜索标题、作者或关键词…" });
    let tmr = null;
    searchIn.addEventListener("input", () => {
      kw = searchIn.value.trim();
      clearTimeout(tmr);
      tmr = setTimeout(() => void reload(), 180);
    });

    const tabBar = el("div", { class: "te-mode-tabs" },
      ...[["all", "全部"], ["radar", "📡 雷达"], ["vault", "🔥 爆款库"], ["archive", "🗂 已购档案"], ["works", "🖼️ 作品"]].map(([k, lbl]) => {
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

    if (importBtn) {
      importBtn.addEventListener("click", async () => {
        if (!picked.size) return;
        importBtn.disabled = true;
        importBtn.textContent = "正在批量导入并提炼基因…";
        try {
          const list = Array.from(picked.values()).map(({ item, isPositive }) => ({
            isPositive,
            sourceType: item.sourceType || "vault",
            sourceId: item.id || "",
            platform: item.platform || "",
            title: item.title || "",
            content: item.summary || "",
            sourceUrl: item.sourceUrl || "",
            coverPath: item.coverPath || "",
            coverUrl: item.coverUrl || "",
            reasonTags: isPositive ? ["本地高潜素材"] : ["反面参考"],
          }));
          await onImportBatch?.(list);
          dlg?._closeSelf?.();
        } finally {
          syncImportBtn();
        }
      });
    }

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
      importBtn,
    ].filter(Boolean));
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
        state.previewRatio = defaultRatioForPlatform(res.editor.platform);
      }
      state.activeSamples = Array.isArray(res?.samples) ? res.samples : [];
      state.sessions = Array.isArray(res?.sessions) ? res.sessions : [];
      state.currentSession = state.sessions[0] || null;
      state.pkSelectedIds = new Set();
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
    if (typeof onQueueChanged === "function") onQueueChanged(state.filterQueue.length);
    if (mountHost && mountHost.isConnected) render();
    return added;
  }

  function getQueueCount() {
    return state.filterQueue.length;
  }

  // ==================== Modal: 新建 / 模板启用 ====================
  function openCreateEditorModal() {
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
            ...state.templates.map((tpl) =>
              el(
                "div",
                { class: "te-tpl-card", style: { padding: "12px" } },
                el(
                  "div",
                  { class: "te-tpl-title" },
                  el("strong", { style: { fontSize: "13.5px" } }, tpl.name),
                  el("span", { class: "te-tpl-tag" }, tpl.badge || platformLabel(tpl.platform))
                ),
                el("p", { class: "te-tpl-tagline" }, tpl.description),
                el(
                  "button",
                  {
                    type: "button",
                    class: "btn btn-sm btn-primary",
                    onClick: async () => {
                      await activateTemplate(tpl.id);
                      closeModal();
                    },
                  },
                  "🚀 启用此模板"
                )
              )
            )
          )
        )
      : null;

    const body = el(
      "div",
      { class: "col", style: { gap: "12px", maxHeight: "72vh", overflowY: "auto" } },
      buildAutoBootstrapCard({ compact: true, onDone: () => closeModal() }),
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
          el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "我的网感与口味偏好"), tasteIn)
        )
      )
    );

    const createBtn = el(
      "button",
      {
        type: "button",
        class: "btn btn-primary",
        onClick: async () => {
          const name = nameIn.value.trim();
          if (!name) return toast("请先给这位主编起个名字");
          createBtn.disabled = true;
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
              closeModal();
              toast(`已创建主编「${res.editor.name}」并同步为本地 Skill`);
              await refreshEditorsList(res.editor.id);
              render();
            }
          } catch (err) {
            toast(err?.message || "创建主编失败");
          } finally {
            createBtn.disabled = false;
          }
        },
      },
      "✓ 创建并启用"
    );

    showModal("新建 / 选用选题主编", body, [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
      createBtn,
    ], { wide: true });
  }

  async function activateTemplate(templateId) {
    try {
      const res = await api("POST", "/api/topic-editors", { templateId });
      if (res?.editor) {
        toast(`已启用「${res.editor.name}」并同步为可复用的本地 SKILL.md`);
        await refreshEditorsList(res.editor.id);
        render();
      }
    } catch (err) {
      toast(err?.message || "启用模板失败");
    }
  }

  // ==================== Modal: ＋ 喂给选题主编（供雷达/爆款库/云端榜单/作品库一键调用） ====================
  async function openFeedSampleModal(prefill = {}) {
    if (!state.loaded) await refreshEditorsList();
    await loadModels();

    if (!state.editors.length) {
      const ok = await confirmModal(
        "还没有选题主编",
        "需要先启用一位官方模板主编（1 秒完成），才能把这条内容喂进样本库。现在启用「小红书手绘干货主编」吗？",
        { confirmText: "立即启用并喂样本" }
      );
      if (!ok) return;
      await activateTemplate("tpl_xhs_handdraw_guide");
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
            title: "正在研墨提炼爆款基因",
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

  function openSampleWorkbench(initialTab = "library", onDoneExtra = null) {
    const ed = activeEditor();
    if (!ed) return openCreateEditorModal();
    openSampleCurationWorkbench({
      editor: ed,
      modelRef: state.textModelRef || "",
      initialTab,
      onCompleted: async (res) => {
        if (res?.editor) updateEditorInState(res.editor);
        await loadActiveEditorDetail(ed.id);
        state.subview = "workshop";
        state.wsBanner = `✓ 新录入的样例已存入左侧「品味训练样例库」（当前共 ${state.activeSamples.length} 条）` + (res?.compiled ? "，并已自动升级主编规则！" : "；确认无误后可点右上角「⚡ 蒸馏升级」融进主编规则。");
        render();
        if (typeof onDoneExtra === "function") onDoneExtra(res);
      },
    });
  }

  // ==================== Modal: 编辑已录入样例 (#885) ====================
  function openEditSampleModal(ed, sm) {
    if (!ed || !sm) return;
    let isPositive = Boolean(sm.isPositive);
    const selectedTags = new Set(Array.isArray(sm.reasonTags) ? sm.reasonTags : []);
    const titleIn = el("input", { class: "input", value: sm.title || "", placeholder: "样例标题", maxlength: 140 });
    const contentIn = el("textarea", { class: "input", rows: 4, placeholder: "正文摘要、核心钩子或原文片段（可选）" }, sm.content || "");
    const noteIn = el("input", { class: "input", value: sm.userNote || "", placeholder: "你的直觉备注：为什么喜欢 / 为什么讨厌？（可选）", maxlength: 180 });
    const reGeneChk = el("input", { type: "checkbox" });

    const tagsHost = el("div", { class: "te-chip-list" });
    const posBtn = el("button", { type: "button", class: "btn btn-sm" }, "👍 正例（想多做这种）");
    const negBtn = el("button", { type: "button", class: "btn btn-sm" }, "👎 反例（永久避开）");

    function paintPolar() {
      posBtn.className = "btn btn-sm" + (isPositive ? " btn-primary" : "");
      negBtn.className = "btn btn-sm" + (!isPositive ? " btn-danger" : "");
      clear(tagsHost);
      const pool = isPositive ? POS_REASON_TAGS : NEG_REASON_TAGS;
      pool.forEach((tag) => {
        const active = selectedTags.has(tag);
        tagsHost.append(el("button", {
          type: "button",
          class: "te-quick-chip",
          style: active ? { background: "#b74227", color: "#fff", borderColor: "#b74227" } : {},
          onClick: () => {
            if (selectedTags.has(tag)) selectedTags.delete(tag);
            else selectedTags.add(tag);
            paintPolar();
          },
        }, tag));
      });
    }
    posBtn.addEventListener("click", () => { isPositive = true; paintPolar(); });
    negBtn.addEventListener("click", () => { isPositive = false; paintPolar(); });
    paintPolar();

    let editDlg = null;
    const saveBtn = el("button", {
      type: "button",
      class: "btn btn-primary",
      onClick: async () => {
        const nextTitle = titleIn.value.trim();
        const nextContent = contentIn.value.trim();
        if (!nextTitle && !nextContent) return toast("标题和正文不能同时为空");
        saveBtn.disabled = true;
        saveBtn.textContent = reGeneChk.checked ? "保存并重提基因中…" : "保存中…";
        try {
          const res = await api("PATCH", `/api/topic-editors/${encodeURIComponent(ed.id)}/samples/${encodeURIComponent(sm.id)}`, {
            isPositive,
            title: nextTitle,
            content: nextContent,
            reasonTags: Array.from(selectedTags),
            userNote: noteIn.value.trim(),
            reExtractGene: Boolean(reGeneChk.checked),
            modelRef: state.textModelRef || "",
          });
          if (res?.editor) updateEditorInState(res.editor);
          if (res?.sample) {
            state.activeSamples = state.activeSamples.map((x) => (x.id === sm.id ? res.sample : x));
          }
          editDlg?._closeSelf?.();
          toast("✓ 已更新样例（点右上角「蒸馏升级」可同步进主编规则）");
          render();
        } catch (err) {
          toast(err?.message || "保存样例修改失败");
          saveBtn.disabled = false;
          saveBtn.textContent = "保存修改";
        }
      },
    }, "保存修改");

    const body = el("div", { class: "col", style: { gap: "11px", minWidth: "min(560px, 88vw)" } },
      el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap" } }, posBtn, negBtn),
      el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "样例标题"), titleIn),
      el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "正文 / 摘要"), contentIn),
      el("div", { class: "col", style: { gap: "5px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "直觉标签"), tagsHost),
      el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "直觉备注"), noteIn),
      el("label", { class: "row", style: { gap: "6px", fontSize: "12.5px", cursor: "pointer" } }, reGeneChk, "✨ 保存时让 AI 重新提炼这张爆款基因卡")
    );

    editDlg = showStackedModal("✎ 编辑训练样例", body, [
      el("button", { type: "button", class: "btn", onClick: () => editDlg?._closeSelf?.() }, "取消"),
      saveBtn,
    ]);
  }

  // ==================== Full-Screen Subview: 主编训练与规则工坊 (#885) ====================
  function openWorkshopModal() {
    const ed = activeEditor();
    if (!ed) return openCreateEditorModal();
    state.subview = "workshop";
    render();
  }

  function renderWorkshopSubview(ed) {
    const draft = {
      name: ed.name || "",
      platform: ed.platform || "xiaohongshu",
      niche: ed.niche || "",
      audience: ed.audience || "",
      tasteProfile: ed.tasteProfile || "",
      antiPatterns: Array.isArray(ed.antiPatterns) ? ed.antiPatterns.slice() : [],
      customRules: Array.isArray(ed.customRules) ? ed.customRules.slice() : [],
    };

    const editorSel = el(
      "select",
      {
        class: "input te-editor-select",
        onChange: async () => {
          state.activeEditorId = editorSel.value;
          saveLocal(TE_ACTIVE_EDITOR_KEY, state.activeEditorId);
          state.wsBanner = "";
          await loadActiveEditorDetail(state.activeEditorId);
          render();
        },
      },
      ...state.editors.map((item) =>
        el("option", { value: item.id, selected: item.id === ed.id }, `${item.name} · ${platformLabel(item.platform)}`)
      )
    );

    const compileBtn = el(
      "button",
      {
        type: "button",
        class: "btn te-upgrade-btn",
        disabled: state.wsCompiling,
        onClick: async () => {
          state.wsCompiling = true;
          render();
          const loaderHost = mountHost || document.body;
          const loader = createHandrawLoaderOverlay(loaderHost, {
            title: `正在蒸馏升级至 v${(ed.version || 1) + 1}`,
            subtitle: "融合左侧全部正反例样本、否决记录与实战战绩，重铸专属 SKILL.md",
            sealText: "炼",
            steps: [
              { label: "汇总正反例基因卡与历史实战表现", durationMs: 1800 },
              { label: "对比提炼爆款母题公式与避雷红线", durationMs: 3600 },
              { label: "写入新版本快照并同步本地 SKILL.md", durationMs: 3200 },
            ],
          });
          try {
            const res = await api("POST", `/api/topic-editors/${encodeURIComponent(ed.id)}/compile`, {
              modelRef: state.textModelRef || "",
            });
            if (res?.editor) {
              updateEditorInState(res.editor);
              state.wsRightTab = "rules";
              state.wsBanner = `✨ 已蒸馏升级至 v${res.editor.version}：${res.changelog || res.editor.lastChangelog || "已同步更新本地 SKILL.md"}`;
              toast(`⚡ 已蒸馏升级至 v${res.editor.version}`);
            }
          } catch (err) {
            toast(err?.message || "蒸馏编译失败");
          } finally {
            loader.destroy();
            state.wsCompiling = false;
            render();
          }
        },
      },
      state.wsCompiling ? "正在蒸馏升级…" : `⚡ 蒸馏升级至 v${(ed.version || 1) + 1}`
    );

    const wsHeader = el("div", { class: "te-ws-full-head" },
      el("div", { class: "row", style: { gap: "10px", alignItems: "center", flexWrap: "wrap" } },
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => {
            state.subview = "decide";
            state.wsBanner = "";
            render();
          },
        }, "← 返回选题拍板台"),
        editorSel,
        el("span", { class: "te-ver-pill", title: `已同步本地 Skill：${ed.skillId || ""}` }, formatEditorVersionText(ed))
      ),
      el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
        ed.feedbackSinceCompile > 0
          ? el("span", { class: "te-sample-pill" }, `有 ${ed.feedbackSinceCompile} 项新变动待蒸馏`)
          : null,
        compileBtn
      )
    );

    const leftCol = el("div", { class: "te-ws-col" });
    const rightCol = el("div", { class: "te-ws-col" });
    const grid = el("div", { class: "te-workshop-grid is-fullscreen" }, leftCol, rightCol);

    // ---- Left Column: Training Samples ----
    const posCnt = state.activeSamples.filter((s) => s.isPositive).length;
    const negCnt = state.activeSamples.filter((s) => !s.isPositive).length;

    leftCol.append(
      el("div", { class: "te-ws-purpose-box" },
        el("strong", null, `📚 品味训练样例库（共 ${state.activeSamples.length} 条）`),
        el("p", null, "录入的样例都保存在这里：👍 正例教主编多挑你喜欢的爆款路子，👎 反例教主编永久拉黑讨厌的套路。随时可改可删，改完点右上角「⚡ 蒸馏升级」即可生效。")
      ),
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
        el("div", { class: "row", style: { gap: "6px" } },
          ...[
            ["all", `全部 (${state.activeSamples.length})`],
            ["pos", `👍 正例 (${posCnt})`],
            ["neg", `👎 反例 (${negCnt})`],
          ].map(([k, lbl]) => el("button", {
            type: "button",
            class: "te-ratio-btn" + (state.wsSampleFilter === k ? " is-active" : ""),
            onClick: () => { state.wsSampleFilter = k; render(); },
          }, lbl))
        ),
        el("div", { class: "row", style: { gap: "6px" } },
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            onClick: () => openSampleWorkbench("library"),
          }, "＋ 从本地库挑样例"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => openSampleWorkbench("paste"),
          }, "✍️ 手动粘贴录入")
        )
      )
    );

    const filteredSamples = state.activeSamples.filter((s) => {
      if (state.wsSampleFilter === "pos") return s.isPositive;
      if (state.wsSampleFilter === "neg") return !s.isPositive;
      return true;
    });

    const sampleListHost = el("div", { class: "te-ws-scroll-list" });
    if (!filteredSamples.length) {
      sampleListHost.append(el("div", { class: "te-ws-card", style: { alignItems: "center", textAlign: "center", padding: "28px 16px" } },
        el("p", { class: "muted", style: { margin: 0, fontSize: "13px", lineHeight: "1.65" } },
          state.wsSampleFilter === "neg"
            ? "还没有反例样本。把让你反感的营销号/假大空标题录进来，主编会自动拉黑同类套路。"
            : "还没有训练样例。点击上方「＋ 从本地库挑样例」，挑 3–5 条喜欢的正例就能蒸馏出专属网感。"
        )
      ));
    } else {
      filteredSamples.forEach((sm) => {
        const gene = sm.gene || {};
        const flipBtn = el("button", {
          type: "button",
          class: "btn btn-sm",
          style: { padding: "2px 7px", fontSize: "11px" },
          title: sm.isPositive ? "切换为反例样本" : "切换为正例样本",
          onClick: async () => {
            flipBtn.disabled = true;
            try {
              const res = await api("PATCH", `/api/topic-editors/${encodeURIComponent(ed.id)}/samples/${encodeURIComponent(sm.id)}`, {
                isPositive: !sm.isPositive,
              });
              if (res?.editor) updateEditorInState(res.editor);
              if (res?.sample) {
                state.activeSamples = state.activeSamples.map((x) => (x.id === sm.id ? res.sample : x));
              }
              toast(res?.sample?.isPositive ? "已改为 👍 正例" : "已改为 👎 反例");
              render();
            } catch (err) {
              toast(err?.message || "切换失败");
              flipBtn.disabled = false;
            }
          },
        }, sm.isPositive ? "⇄ 改反例" : "⇄ 改正例");

        const editBtn = el("button", {
          type: "button",
          class: "btn btn-sm",
          style: { padding: "2px 7px", fontSize: "11px" },
          onClick: () => openEditSampleModal(ed, sm),
        }, "✎ 编辑");

        const delBtn = el("button", {
          type: "button",
          class: "btn btn-sm",
          style: { padding: "2px 7px", fontSize: "11px" },
          onClick: async () => {
            try {
              const res = await api("DELETE", `/api/topic-editors/${encodeURIComponent(ed.id)}/samples/${encodeURIComponent(sm.id)}`);
              if (res?.editor) updateEditorInState(res.editor);
              state.activeSamples = state.activeSamples.filter((x) => x.id !== sm.id);
              render();
            } catch (err) {
              toast(err?.message || "删除样本失败");
            }
          },
        }, "删除");

        sampleListHost.append(el("div", { class: "te-sample-item " + (sm.isPositive ? "is-pos" : "is-neg") },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "flex-start", gap: "8px" } },
            el("strong", { style: { fontSize: "13px", lineHeight: "1.45", flex: 1 } }, (sm.isPositive ? "👍 " : "👎 ") + sm.title),
            el("div", { class: "row", style: { gap: "4px", flexShrink: 0 } }, flipBtn, editBtn, delBtn)
          ),
          sm.content ? el("div", { class: "muted", style: { fontSize: "12px", lineHeight: "1.5" } }, sm.content.slice(0, 140) + (sm.content.length > 140 ? "…" : "")) : null,
          sm.reasonTags && sm.reasonTags.length
            ? el("div", { class: "te-chip-list" }, ...sm.reasonTags.map((t) => el("span", { class: "te-spec-pill" }, t)))
            : null,
          sm.userNote ? el("div", { class: "muted", style: { fontSize: "12px" } }, `备注：${sm.userNote}`) : null,
          gene.hookPattern || gene.whyVerdict
            ? el("div", { style: { fontSize: "11.5px", color: "#4f463e", background: "#f7f2e7", padding: "6px 8px", borderRadius: "8px", lineHeight: "1.45" } },
                gene.hookPattern ? el("div", null, `🪝 钩子：${gene.hookPattern}`) : null,
                gene.humanTrigger ? el("div", null, `🧠 心理：${gene.humanTrigger}`) : null,
                gene.visualFit ? el("div", null, `🎨 画面：${gene.visualFit}`) : null,
                gene.whyVerdict ? el("div", null, `💡 拆解：${gene.whyVerdict}`) : null
              )
            : null,
          sm.driftWarning ? el("div", { class: "te-drift-banner" }, `⚠️ 赛道漂移提醒：${sm.driftWarning}`) : null
        ));
      });
    }
    leftCol.append(sampleListHost);

    // ---- Right Column: Rules / SKILL.md / Versions ----
    function renderRight() {
      clear(rightCol);
      const curEd = activeEditor() || ed;

      rightCol.append(el("div", { class: "te-mode-tabs", style: { alignSelf: "flex-start" } },
        ...[
          { id: "rules", label: "🎛 白盒规则与母题" },
          { id: "skill", label: "📄 SKILL.md 全文" },
          { id: "versions", label: `🕘 历史版本 (${(curEd.versions || []).length + 1})` },
        ].map((t) => el("button", {
          type: "button",
          class: "te-mode-tab" + (state.wsRightTab === t.id ? " is-active" : ""),
          onClick: () => { state.wsRightTab = t.id; renderRight(); },
        }, t.label))
      ));

      const bannerMsg = state.wsBanner || (curEd.lastChangelog ? `最近变更：${curEd.lastChangelog}` : "");
      if (bannerMsg) {
        rightCol.append(el("div", {
          class: "te-drift-banner",
          style: { background: "#eef7f1", borderColor: "rgba(22,163,74,0.3)", color: "#14532d" },
        }, bannerMsg));
      }

      const rightScroll = el("div", { class: "te-ws-scroll-list" });
      rightCol.append(rightScroll);

      if (state.wsRightTab === "rules") {
        const tuneIn = el("input", {
          class: "input",
          style: { flex: 1 },
          placeholder: "一句话让 AI 调整主编规则，如：多做实操对比清单、标题更口语、别推纯行业新闻…",
        });
        const tuneBtn = el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          onClick: async () => {
            const instruction = tuneIn.value.trim();
            if (!instruction) return toast("先输入一句你想怎么调整这位主编");
            tuneBtn.disabled = true;
            tuneBtn.textContent = "调教中…";
            try {
              const res = await api("POST", `/api/topic-editors/${encodeURIComponent(curEd.id)}/ai-tune`, {
                instruction,
                modelRef: state.textModelRef || "",
              });
              if (res?.editor) {
                updateEditorInState(res.editor);
                state.wsBanner = `✨ 已按指令调教升级至 v${res.editor.version}：${res.changelog || res.editor.lastChangelog || ""}`;
                toast(`✨ 已升级至 v${res.editor.version}`);
                render();
              }
            } catch (err) {
              toast(err?.message || "AI 调教失败", { type: "error" });
              tuneBtn.disabled = false;
              tuneBtn.textContent = "✨ AI 微调规则";
            }
          },
        }, "✨ AI 微调规则");
        tuneIn.addEventListener("keydown", (e) => {
          if (e.isComposing || e.keyCode === 229) return;
          if (e.key === "Enter") { e.preventDefault(); tuneBtn.click(); }
        });

        const nameIn = el("input", { class: "input", value: draft.name, onInput: () => { draft.name = nameIn.value; } });
        const nicheIn = el("input", { class: "input", value: draft.niche, onInput: () => { draft.niche = nicheIn.value; } });
        const tasteIn = el("textarea", { class: "input", rows: 3, onInput: () => { draft.tasteProfile = tasteIn.value; } }, draft.tasteProfile);

        const antiInput = el("input", { class: "input", style: { flex: 1 }, placeholder: "新增一条绝对避雷规则，回车添加…" });
        const addAnti = () => {
          const v = antiInput.value.trim();
          if (!v || draft.antiPatterns.includes(v)) return;
          draft.antiPatterns.push(v);
          antiInput.value = "";
          renderRight();
        };
        antiInput.addEventListener("keydown", (e) => {
          if (e.isComposing || e.keyCode === 229) return;
          if (e.key === "Enter") { e.preventDefault(); addAnti(); }
        });

        const ruleInput = el("input", { class: "input", style: { flex: 1 }, placeholder: "新增一条个人硬规则（如：封面主标题不超过 12 字）…" });
        const addRule = () => {
          const v = ruleInput.value.trim();
          if (!v || draft.customRules.includes(v)) return;
          draft.customRules.push(v);
          ruleInput.value = "";
          renderRight();
        };
        ruleInput.addEventListener("keydown", (e) => {
          if (e.isComposing || e.keyCode === 229) return;
          if (e.key === "Enter") { e.preventDefault(); addRule(); }
        });

        const saveBtn = el("button", {
          type: "button",
          class: "btn btn-primary btn-sm",
          onClick: async () => {
            saveBtn.disabled = true;
            try {
              const res = await api("PATCH", `/api/topic-editors/${encodeURIComponent(curEd.id)}`, {
                name: draft.name.trim() || curEd.name,
                niche: draft.niche.trim(),
                tasteProfile: draft.tasteProfile.trim(),
                antiPatterns: draft.antiPatterns,
                customRules: draft.customRules,
              });
              if (res?.editor) {
                updateEditorInState(res.editor);
                toast("✓ 已保存白盒规则并同步 SKILL.md");
                render();
              }
            } catch (err) {
              toast(err?.message || "保存规则失败");
            } finally {
              saveBtn.disabled = false;
            }
          },
        }, "💾 保存白盒修改");

        const delEditorBtn = el("button", {
          type: "button",
          class: "btn btn-sm",
          style: { color: "#b91c1c" },
          onClick: async () => {
            const ok = await confirmModal("删除这位选题主编？", `将删除「${curEd.name}」及其全部样本、会话记录与对应本地 SKILL.md，此操作不可恢复。`, { danger: true, confirmText: "确认删除" });
            if (!ok) return;
            try {
              await api("DELETE", `/api/topic-editors/${encodeURIComponent(curEd.id)}`);
              state.subview = "decide";
              toast("已删除主编");
              await refreshEditorsList();
              render();
            } catch (err) {
              toast(err?.message || "删除失败");
            }
          },
        }, "🗑 删除此主编");

        rightScroll.append(
          el("div", { class: "te-ws-card te-ai-tune-card" },
            el("strong", { style: { fontSize: "12.5px" } }, "💬 一句话让 AI 调教这位主编（无需手改下方表单）"),
            el("div", { class: "row", style: { gap: "6px" } }, tuneIn, tuneBtn)
          ),
          el("div", { class: "te-ws-card" },
            el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap" } },
              el("label", { class: "col", style: { flex: "1 1 200px", gap: "3px" } }, el("span", { class: "muted", style: { fontSize: "11.5px" } }, "主编名称"), nameIn),
              el("label", { class: "col", style: { flex: "1 1 200px", gap: "3px" } }, el("span", { class: "muted", style: { fontSize: "11.5px" } }, "垂直赛道"), nicheIn)
            ),
            el("label", { class: "col", style: { gap: "3px" } }, el("span", { class: "muted", style: { fontSize: "11.5px" } }, "品味与网感定位（可直接改写）"), tasteIn)
          ),
          el("div", { class: "te-ws-card" },
            el("strong", { style: { fontSize: "12.5px" } }, `🎯 蒸馏出的爆款母题公式 (${(curEd.patterns || []).length})`),
            ...(curEd.patterns || []).map((p) => el("div", {
              style: { padding: "8px 10px", background: "#fff", borderRadius: "8px", border: "1px solid rgba(31,28,24,0.08)", fontSize: "12px", lineHeight: "1.45" },
            },
              el("div", { class: "row", style: { justifyContent: "space-between", gap: "6px" } },
                el("strong", null, p.name),
                el("span", { class: "te-spec-pill" }, [p.preferredLayout, p.pageRange].filter(Boolean).join(" · ") || "通用版式")
              ),
              el("div", { style: { color: "#4f463e", marginTop: "3px" } }, `公式：${p.formula}`),
              p.bestFor ? el("div", { class: "muted", style: { fontSize: "11.5px" } }, `适用：${p.bestFor}`) : null
            ))
          ),
          el("div", { class: "te-ws-card" },
            el("strong", { style: { fontSize: "12.5px", color: "#9e321a" } }, `🚫 绝对避雷反模式 (${draft.antiPatterns.length})`),
            el("div", { class: "te-chip-list" },
              ...draft.antiPatterns.map((ap, i) => el("span", { class: "te-rule-chip is-anti" },
                ap,
                el("button", { type: "button", title: "移除", onClick: () => { draft.antiPatterns.splice(i, 1); renderRight(); } }, "×")
              ))
            ),
            el("div", { class: "row", style: { gap: "6px" } }, antiInput, el("button", { type: "button", class: "btn btn-sm", onClick: addAnti }, "＋ 添加"))
          ),
          el("div", { class: "te-ws-card" },
            el("strong", { style: { fontSize: "12.5px" } }, `📌 个人硬规则 (${draft.customRules.length})`),
            el("div", { class: "te-chip-list" },
              ...draft.customRules.map((cr, i) => el("span", { class: "te-rule-chip" },
                cr,
                el("button", { type: "button", title: "移除", onClick: () => { draft.customRules.splice(i, 1); renderRight(); } }, "×")
              ))
            ),
            el("div", { class: "row", style: { gap: "6px" } }, ruleInput, el("button", { type: "button", class: "btn btn-sm", onClick: addRule }, "＋ 添加"))
          ),
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", paddingTop: "4px" } }, delEditorBtn, saveBtn)
        );
      } else if (state.wsRightTab === "skill") {
        rightScroll.append(el("div", { class: "te-ws-card" },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px" } },
            el("div", { class: "col", style: { gap: "2px" } },
              el("strong", { style: { fontSize: "13px" } }, `Skill ID: ${curEd.skillId || "(尚未同步)"}`),
              el("span", { class: "muted", style: { fontSize: "11.5px" } }, "已同步到本机 Skills 目录，画布分镜、文章写作与通用对话助手均可直接挂载。")
            ),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: async () => toast((await copyText(curEd.compiledMd || "")) ? "已复制完整 SKILL.md" : "复制失败"),
            }, "📋 复制 SKILL.md")
          ),
          el("pre", { class: "te-skill-pre is-tall mono" }, curEd.compiledMd || "（暂无内容，请点击右上角「蒸馏升级」生成）")
        ));
      } else {
        // Show CURRENT active version first so the user always sees what is currently live!
        rightScroll.append(el("div", { class: "te-ws-card", style: { borderColor: "rgba(22,163,74,0.45)", background: "#f4fbf6" } },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px" } },
            el("strong", { style: { color: "#14532d" } }, `🟢 ${formatEditorVersionText(curEd)}（当前正在生效）`),
            el("span", { class: "muted", style: { fontSize: "11.5px" } },
              `母题 ${(curEd.patterns || []).length} 条 · 避雷 ${(curEd.antiPatterns || []).length} 条`
            )
          ),
          curEd.tasteProfile ? el("div", { style: { fontSize: "12px", color: "#374151" } }, `当前口味：${curEd.tasteProfile}`) : null,
          curEd.lastChangelog ? el("div", { class: "muted", style: { fontSize: "11.5px" } }, `说明：${curEd.lastChangelog}`) : null
        ));

        const versions = Array.isArray(curEd.versions) ? curEd.versions : [];
        if (!versions.length) {
          rightScroll.append(el("p", { class: "muted", style: { fontSize: "12.5px" } },
            "暂无更早的历史快照。每次「蒸馏升级」或「AI 调教」前都会自动备份旧版本，随时可在此一键恢复。"
          ));
        } else {
          versions.forEach((v) => {
            rightScroll.append(el("div", { class: "te-ws-card" },
              el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px" } },
                el("div", { class: "row", style: { gap: "8px", alignItems: "center" } },
                  el("strong", null, `历史快照 v${v.version}`),
                  el("span", { class: "te-spec-pill" }, `母题 ${(v.patterns || []).length} · 避雷 ${(v.antiPatterns || []).length}`),
                  el("span", { class: "muted", style: { fontSize: "11.5px" } }, fmtShortTime(v.compiledAt))
                ),
                el("button", {
                  type: "button",
                  class: "btn btn-sm btn-primary",
                  onClick: async () => {
                    try {
                      const res = await api("POST", `/api/topic-editors/${encodeURIComponent(curEd.id)}/rollback`, { version: v.version });
                      if (res?.editor) {
                        updateEditorInState(res.editor);
                        state.wsRightTab = "rules";
                        state.wsBanner = `✓ 已切换使用 v${res.editor.version}（共 ${Math.max(1, (res.editor.versions || []).length)} 个版本，未新增版本，随时可切回其他版本）`;
                        toast(`✓ 已切换使用 v${res.editor.version}`);
                        render();
                      }
                    } catch (err) {
                      toast(err?.message || "切换历史版本失败");
                    }
                  },
                }, `启用 v${v.version}`)
              ),
              v.tasteProfile ? el("div", { style: { fontSize: "12px", color: "#4f463e" } }, `当时口味：${v.tasteProfile}`) : null,
              v.changelog ? el("div", { class: "muted", style: { fontSize: "11.5px" } }, `快照备注：${v.changelog}`) : null
            ));
          });
        }
      }
    }

    renderRight();
    return el("div", { class: "te-ws-fullscreen-page" }, wsHeader, grid);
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
          candidates.push({ title: line, platform: ed.platform });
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
      const ratioOpt = RATIO_PREVIEW_OPTIONS.find((r) => r.id === state.previewRatio);
      const res = await api("POST", `/api/topic-editors/${encodeURIComponent(ed.id)}/decide`, {
        mode: state.mode,
        prompt: state.promptText.trim(),
        candidates,
        autoSources: state.mode === "filter" ? Array.from(state.autoSources) : undefined,
        useLocalContext: state.mode === "generate" ? state.useLocalContext : undefined,
        preferComments: state.preferComments,
        platform: ratioOpt?.platform || ed.platform,
        modelRef: state.textModelRef || "",
      });
      if (res?.editor) updateEditorInState(res.editor);
      if (res?.session) {
        state.currentSession = res.session;
        state.sessions = [res.session, ...state.sessions.filter((s) => s.id !== res.session.id)].slice(0, 20);
        state.pkSelectedIds = new Set();
        toast("毒舌主编已完成筛选与 4D 红绿灯体检");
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
      toast(res?.changeSummary ? `✨ 已改绿：${res.changeSummary}` : "✨ 已针对该风险灯完成一键改绿");
    } catch (err) {
      toast(err?.message || "一键改绿失败");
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
      el("p", { class: "muted", style: { margin: 0, fontSize: "12px" } }, "这条否决会立刻写入本地 2-gram 降权记忆，下次同类选题自动靠边站。")
    );

    showModal("👎 否决并教会主编", body, [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
      el(
        "button",
        {
          type: "button",
          class: "btn btn-primary",
          onClick: async () => {
            const reason = [chosenReason, customIn.value.trim()].filter(Boolean).join(" · ");
            try {
              const res = await api("POST", `/api/topic-editors/${encodeURIComponent(ed.id)}/feedback`, {
                sessionId: sess.id,
                pickId: pick.id,
                action: "reject",
                title: pick.coverTitle,
                reason,
              });
              closeModal();
              if (res?.editor) updateEditorInState(res.editor);
              if (res?.session) state.currentSession = res.session;
              toast("已记入避雷降权库，主编越来越懂你");
              render();
            } catch (err) {
              toast(err?.message || "提交反馈失败");
            }
          },
        },
        "确认否决"
      ),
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
      await new Promise((r) => setTimeout(r, 2000));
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

    state.pkRunning = true;
    render();
    let okCount = 0;
    try {
      for (const pick of picks) {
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
        if (!runId) continue;
        toast(`🎨 已提交「${pick.coverTitle}」1K 封面试水，等待显影…`);
        const imgRes = await pollRunFirstDoneImage(runId);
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
        render();
      }
      if (okCount > 0) toast(`✨ 已完成 ${okCount} 张手绘封面试水，选最顺眼的一张展开整套图文吧`);
    } catch (err) {
      toast(err?.message || "封面试水执行中断");
    } finally {
      state.pkRunning = false;
      render();
    }
  }

  function handoffToCreate(pick, pkEntry = null) {
    const ed = activeEditor();
    const sess = state.currentSession;
    if (!pick) return;
    if (ed && sess) {
      // Fire-and-forget accept feedback
      api("POST", `/api/topic-editors/${encodeURIComponent(ed.id)}/feedback`, {
        sessionId: sess.id,
        pickId: pick.id,
        action: "accept",
        title: pick.coverTitle,
      }).catch(() => {});
    }
    const preparedTopic = buildPreparedTopic(pick, ed, sess, pkEntry, state.previewRatio);
    ctx?.go?.("create", { preparedTopic });
  }

  // ==================== Renderers ====================
  function renderSimulatedCover(pick) {
    const spec = pick.recommendedSpec || {};
    const ratioCls = ratioClassFor(state.previewRatio);
    const kind = String(spec.layoutKind || (/^IG-/i.test(spec.layout || "") ? "IG" : /^SB-/i.test(spec.layout || "") ? "SB" : "SC")).toUpperCase();
    const pageCnt = Number(spec.pageCount || (Array.isArray(spec.outline) ? spec.outline.length : 1) || 1);

    return el(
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
          el("h4", { class: "te-sim-cover-title" }, pick.coverTitle || "未命名选题"),
          pick.coverSubtitle ? el("p", { class: "te-sim-cover-sub" }, pick.coverSubtitle) : null
        ),
        el(
          "div",
          { class: "te-sim-sketch" },
          createWireframeSVG(kind),
          el("div", { class: "te-sim-scene-text" }, pick.visualScene || pick.angleSummary || "手绘主视觉场景构图占位")
        ),
        el(
          "div",
          { class: "te-sim-cover-foot" },
          spec.layout ? el("span", { class: "te-spec-pill" }, `图型 ${spec.layout}`) : null,
          spec.style ? el("span", { class: "te-spec-pill" }, `画风 ${spec.style}`) : null,
          el("span", { class: "te-spec-pill" }, `${pageCnt} 页`)
        )
      )
    );
  }

  function renderPickCard(pick, isPrimary) {
    const sess = state.currentSession;
    const pkSelected = state.pkSelectedIds.has(pick.id);
    const pkHit = (sess?.pkEntries || []).find((p) => p.pickId === pick.id && p.imagePath);
    const lights = pick.lights || {};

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
          isPrimary ? `🏆 ${pick.goalBadge || "今日唯一主推"}` : `🎯 ${pick.goalBadge || "差异化备选"}`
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
      renderSimulatedCover(pick),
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
                  isFixing ? "改绿中…" : "✨ 一键改绿"
                )
              : null
          );
        })
      ),
      el(
        "div",
        { class: "te-pick-actions" },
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
        el(
          "button",
          {
            type: "button",
            class: "btn btn-sm",
            title: "否决这条选题并告诉主编你的雷区",
            onClick: () => openRejectFeedbackModal(pick),
          },
          pick.feedback === "rejected" ? "已否决" : "👎 没感觉"
        )
      )
    );
    return card;
  }

  function renderResultsStage() {
    const sess = state.currentSession;
    if (!sess) return null;

    const picks = allSessionPicks(sess);
    const pkEntries = Array.isArray(sess.pkEntries) ? sess.pkEntries : [];
    const rejected = Array.isArray(sess.rejected) ? sess.rejected : [];

    const historySel = state.sessions.length > 1
      ? el(
          "select",
          {
            class: "input",
            style: { maxWidth: "240px", fontSize: "12px", padding: "4px 8px" },
            onChange: (e) => {
              const hit = state.sessions.find((s) => s.id === e.target.value);
              if (hit) {
                state.currentSession = hit;
                state.pkSelectedIds = new Set();
                render();
              }
            },
          },
          ...state.sessions.map((s) =>
            el(
              "option",
              { value: s.id, selected: s.id === sess.id },
              `${fmtShortTime(s.createdAt)} · ${s.primaryPick?.coverTitle || s.inputSummary || s.mode}`
            )
          )
        )
      : null;

    const pkBar =
      state.pkSelectedIds.size > 0
        ? el(
            "div",
            { class: "te-pk-bar" },
            el(
              "div",
              { class: "col", style: { gap: "2px" } },
              el("strong", { style: { fontSize: "13.5px", color: "#92400e" } }, `🎨 封面试水 PK：已勾选 ${state.pkSelectedIds.size} 张候选封面`),
              el("span", { class: "muted", style: { fontSize: "12px" } }, "只生成 1K 单图封面（不展开全套），先看哪张手绘封面最想点开，再一键以它为 P1 锚点展开全套！")
            ),
            el(
              "button",
              {
                type: "button",
                class: "btn btn-primary btn-sm",
                disabled: state.pkRunning,
                onClick: runCoverPK,
              },
              state.pkRunning ? "正在渲染 1K 试水封面…" : `🎨 先画封面试水 (${state.pkSelectedIds.size} 张)`
            )
          )
        : null;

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
      title: "切换模拟封面预览比例",
      onChange: () => {
        state.previewRatio = ratioMiniSel.value;
        render();
      },
    }, ...RATIO_PREVIEW_OPTIONS.map((r) => el("option", { value: r.id, selected: r.id === state.previewRatio }, `画幅 ${r.label}`)));

    return el(
      "div",
      { class: "te-results-stage" },
      el(
        "div",
        { class: "te-results-head" },
        el("div", { class: "te-gut-prompt" }, "👀「如果你现在刷手机，你会点开哪张？」"),
        el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
          ratioMiniSel,
          historySel
        )
      ),
      pkBar,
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
          el("h2", null, "🎯 你的私人毒舌选题主编"),
          el("p", null, "不再手写一堆表单。直接让 AI 读取你现有的雷达、爆款库、已购档案和作品，一键生成专属主编与可编辑 SKILL.md —— 每次只给你 1 个主推 + 2 个差异化备选，自带模拟手绘封面和 4D 红绿灯体检。")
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
        ...state.templates.map((tpl) =>
          el(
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
            el(
              "button",
              {
                type: "button",
                class: "btn btn-primary btn-sm",
                style: { marginTop: "auto" },
                onClick: () => activateTemplate(tpl.id),
              },
              "🚀 立即启用这位主编"
            )
          )
        )
      )
    );
  }

  function render() {
    if (!mountHost || !mountHost.isConnected) return;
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
      return;
    }

    const ed = activeEditor();
    if (state.subview === "workshop" && ed) {
      wrap.append(renderWorkshopSubview(ed));
      mountHost.append(wrap);
      return;
    }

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
        el("span", { class: "te-ver-pill", title: `已同步本地 Skill：${ed.skillId || ""}` }, formatEditorVersionText(ed)),
        el("button", { type: "button", class: "btn btn-sm", onClick: openCreateEditorModal }, "＋ 新建主编")
      ),
      el(
        "div",
        { class: "te-topbar-right" },
        modelPicker ? modelPicker.el : null,
        el("button", {
          type: "button",
          class: "btn btn-sm" + (needUpgrade ? " te-upgrade-btn" : ""),
          title: "前往独立「⚗️ 蒸馏工坊」调教该主编：喂正反例、对比历史版本 A/B、查看规则 Diff",
          onClick: () => {
            if (typeof onOpenDistill === "function") {
              onOpenDistill(ed.id, "debug");
            } else if (ctx?.go) {
              ctx.go("distill", { role: "editor", id: ed.id, step: "debug" });
            } else {
              openWorkshopModal();
            }
          },
        }, needUpgrade
          ? `⚗️ 去蒸馏工坊调教（已学 ${totalSamples} 条 · 可升级）`
          : `⚗️ 去蒸馏工坊调教（已学 ${totalSamples} 条）`)
      )
    );

    // Decision Panel (Simplified & Calm)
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
              render();
            },
          },
          m.label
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

      inputArea.append(
        el("details", { class: "te-manual-fold", open: Boolean(state.filterPasteText.trim()) || totalLocal === 0 },
          el("summary", null, "⚙ 筛选范围与手动贴题（可选）"),
          el("div", { class: "col", style: { gap: "8px", paddingTop: "8px" } },
            el("div", { class: "te-src-chips" },
              ...sourceDefs.map(([k, lbl]) => el("button", {
                type: "button",
                class: "te-src-chip" + (state.autoSources.has(k) ? " is-active" : ""),
                onClick: () => {
                  if (state.autoSources.has(k)) state.autoSources.delete(k);
                  else state.autoSources.add(k);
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
        )
      );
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
              single: true,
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
      el("div", { class: "te-mode-row" },
        modeTabs,
        el("span", { class: "muted", style: { fontSize: "12px" } },
          ed.tasteProfile ? `当前口味：${ed.tasteProfile.slice(0, 46)}${ed.tasteProfile.length > 46 ? "…" : ""}` : ""
        )
      ),
      inputArea,
      el("div", { class: "te-decision-foot", style: { justifyContent: "flex-end" } }, decideBtn)
    );

    wrap.append(topBar, decisionPanel);
    if (state.deciding) {
      const stageLoaderHost = el("div", { class: "te-decide-loader-host" });
      createHandrawLoaderOverlay(stageLoaderHost, {
        title: "毒舌主编正在研墨审稿",
        subtitle: "对照你的白盒规则、社媒数据与 4D 红绿灯，帮你拍板今日最值得画的一篇",
        sealText: "审",
        inline: true,
        steps: [
          { label: "读取候选素材原文、热评与社媒表现", durationMs: 2200 },
          { label: "剔除踩雷与正确废话，筛选 1 主推 + 2 备选", durationMs: 3800 },
          { label: "绘制模拟封面构图并完成 4D 红绿灯体检", durationMs: 4200 },
        ],
      });
      wrap.append(stageLoaderHost);
    }
    const stage = renderResultsStage();
    if (stage) wrap.append(stage);
    mountHost.append(wrap);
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
      state.autoSources = new Set(["radar", "vault", "archive"]);
      void runDecide();
    }
  }

  return {
    mount,
    enqueueFilterCandidates,
    getQueueCount,
    openFeedSampleModal,
    openSampleWorkbench,
    openWorkshopModal,
    autoDecideFromRadar: async () => {
      if (!state.loaded) await Promise.all([refreshEditorsList(), loadModels(), loadLocalPool()]);
      if (!activeEditor()) {
        render();
        return false;
      }
      state.mode = "filter";
      state.autoSources = new Set(["radar", "vault"]);
      void runDecide();
      return true;
    },
    refresh: async () => {
      await Promise.all([refreshEditorsList(state.activeEditorId), loadLocalPool()]);
      render();
    },
  };
}
