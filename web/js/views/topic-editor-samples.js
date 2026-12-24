// 选题主编 · 宣纸样例挑拣台（阅读完整原文 + 社媒数据筛选 + AI 初筛挑样 + 手绘风进度动效）(#878)
import { api, clear, el, inkFeedback, localImg, showStackedModal, toast } from "../api.js";
import { createHandrawLoaderOverlay } from "../handraw-loader.js";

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

const SOURCE_TABS = [
  { id: "all", label: "全部素材" },
  { id: "radar", label: "📡 对标雷达" },
  { id: "vault", label: "🔥 爆款库" },
  { id: "archive", label: "🗂 已购档案" },
  { id: "works", label: "🖼️ 我的作品" },
];

const SORT_OPTIONS = [
  { id: "recommended", label: "✨ 综合爆款度" },
  { id: "likes", label: "👍 点赞最高" },
  { id: "collects", label: "⭐ 收藏最高" },
  { id: "outlier", label: "🔥 爆款倍率最高" },
  { id: "growth", label: "📈 24h 飙升最快" },
  { id: "comments", label: "💬 评论最多" },
  { id: "newest", label: "🕒 最新发布" },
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
};

const SOURCE_LABELS = {
  radar: "📡 雷达",
  self: "🏠 主号实战",
  vault: "🔥 爆款库",
  archive: "🗂 已购档案",
  works: "🖼️ 我的作品",
  manual: "✍️ 粘贴原文",
};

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

function candKey(it) {
  return `${it.sourceType || "local"}:${it.id || it.title || ""}`;
}

function coverSrcFor(it) {
  if (it?.coverPath) return localImg(it.coverPath);
  if (it?.coverUrl) return String(it.coverUrl);
  return "";
}

async function openExternalURL(url) {
  const u = String(url || "").trim();
  if (!u) return;
  try {
    await api("POST", "/api/open-url", { url: u });
  } catch {
    window.open(u, "_blank", "noopener,noreferrer");
  }
}

/**
 * Open the Handraw Sample Curation Workbench ("宣纸样例挑拣台").
 * Allows reading full original text & metrics, filtering/sorting, running AI pre-screening,
 * pasting custom text with AI assistance, and batch-importing with optional auto-compile.
 */
export function openSampleCurationWorkbench({
  editor,
  modelRef = "",
  initialTab = "library", // library | paste
  onCompleted = null,
} = {}) {
  if (!editor?.id) {
    toast("请先启用或选择一位选题主编");
    return null;
  }

  const st = {
    tab: initialTab === "paste" ? "paste" : "library",
    source: "all",
    platform: "all",
    sort: "recommended",
    query: "",
    onlyHot: false,
    preferComments: false,
    excludeSampled: false,
    loading: true,
    items: [],
    counts: { radar: 0, vault: 0, archive: 0, works: 0, withComments: 0 },
    platforms: {},
    activeKey: "",
    readerTab: "body", // body | transcript
    aiRecs: new Map(), // key -> recommendation
    aiSummary: "",
    aiMode: "",
    aiScreening: false,
    singleAnalyzingKey: "",
    staged: new Map(), // key -> { item, isPositive, reasonTags: Set<string>, userNote: string }
    autoCompile: true,
    importing: false,
    // Paste tab state
    pasteRaw: "",
    pasteTitle: "",
    pasteUrl: "",
    pasteLikes: "",
    pasteCollects: "",
    pastePolarity: true,
    pasteTags: new Set(),
    pasteNote: "",
    pasteAiAdvice: null,
  };

  let dlg = null;
  let searchTimer = null;

  const shell = el("div", { class: "te-cur-shell" });
  const headerBar = el("div", { class: "te-cur-head" });
  const contentArea = el("div", { class: "te-cur-main" });
  const footerBar = el("div", { class: "te-cur-foot" });
  shell.append(headerBar, contentArea, footerBar);

  function getActiveItem() {
    if (!st.items.length) return null;
    const hit = st.items.find((it) => candKey(it) === st.activeKey);
    return hit || st.items[0];
  }

  function stageItem(item, isPositive, opts = {}) {
    const k = candKey(item);
    const existing = st.staged.get(k);
    if (existing && existing.isPositive === isPositive && !opts.forceKeep) {
      st.staged.delete(k);
      return false;
    }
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
    st.loading = true;
    renderMain();
    try {
      const qs = new URLSearchParams();
      qs.set("source", st.source || "all");
      qs.set("limit", "60");
      qs.set("editorId", editor.id);
      if (st.platform && st.platform !== "all") qs.set("platform", st.platform);
      if (st.sort) qs.set("sort", st.sort);
      if (st.query.trim()) qs.set("q", st.query.trim());
      if (st.onlyHot) qs.set("onlyHot", "1");
      if (st.preferComments) qs.set("preferComments", "1");
      if (st.excludeSampled) qs.set("excludeSampled", "1");

      const res = await api("GET", `/api/topic-editors/local-pool?${qs.toString()}`);
      st.items = Array.isArray(res?.items) ? res.items : [];
      if (res?.counts) st.counts = res.counts;
      if (res?.platforms && typeof res.platforms === "object") st.platforms = res.platforms;
      if (!st.items.some((it) => candKey(it) === st.activeKey)) {
        st.activeKey = st.items[0] ? candKey(st.items[0]) : "";
        st.readerTab = "body";
      }
    } catch (err) {
      toast(err?.message || "读取素材库失败", { type: "error" });
    } finally {
      st.loading = false;
      renderAll();
    }
  }

  async function runAIPreScreen(anchorBtn = null) {
    const candidates = st.items.filter((it) => !it.alreadySampled).slice(0, 30);
    const poolToSend = candidates.length ? candidates : st.items.slice(0, 30);
    if (!poolToSend.length) {
      toast("当前筛选条件下没有可初筛的素材，请先放宽筛选条件");
      return;
    }
    st.aiScreening = true;
    const loader = createHandrawLoaderOverlay(contentArea, {
      title: "AI 主编正在研墨挑样",
      subtitle: `正在通读 ${poolToSend.length} 篇候选原文、热评与赞藏数据，帮你圈出最值得学的正反例`,
      sealText: "挑",
      steps: [
        { label: `读取 ${poolToSend.length} 篇候选原文与社媒互动数据`, durationMs: 1800 },
        { label: `对照「${editor.name}」的赛道定位与避雷红线`, durationMs: 3200 },
        { label: "圈定推荐正例、反例并生成大白话理由", durationMs: 4200 },
      ],
    });
    try {
      const res = await api("POST", `/api/topic-editors/${encodeURIComponent(editor.id)}/samples/ai-recommend`, {
        items: poolToSend,
        maxPositive: 5,
        maxNegative: 2,
        modelRef,
      });
      const recs = Array.isArray(res?.recommendations) ? res.recommendations : [];
      st.aiRecs.clear();
      recs.forEach((rec) => {
        const matched = poolToSend[(rec.idx || 0) - 1] || poolToSend.find((it) => it.id && it.id === rec.id);
        if (matched) {
          st.aiRecs.set(candKey(matched), rec);
        }
      });
      st.aiSummary = String(res?.summary || "");
      st.aiMode = String(res?.mode || "ai");
      // Focus the first AI-recommended card so the user sees it immediately
      if (recs.length) {
        const firstIt = poolToSend[(recs[0].idx || 0) - 1];
        if (firstIt) st.activeKey = candKey(firstIt);
      }
      loader.finish("✨ AI 初筛完成！");
      await new Promise((r) => setTimeout(r, 260));
      inkFeedback(`已圈出 ${st.aiRecs.size} 篇建议样例`, { anchor: anchorBtn, icon: "spark", tone: "seal" });
    } catch (err) {
      toast(err?.message || "AI 初筛失败，请稍后重试", { type: "error" });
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
      const res = await api("POST", `/api/topic-editors/${encodeURIComponent(editor.id)}/samples/ai-recommend`, {
        items: [item],
        maxPositive: 1,
        maxNegative: 1,
        modelRef,
      });
      const rec = Array.isArray(res?.recommendations) ? res.recommendations[0] : null;
      if (rec) {
        st.aiRecs.set(k, rec);
        inkFeedback(rec.polarity === "negative" ? "AI 建议录为反例" : "AI 建议录为正例", { anchor: anchorBtn, icon: "spark" });
      }
    } catch (err) {
      toast(err?.message || "AI 分析失败", { type: "error" });
    } finally {
      st.singleAnalyzingKey = "";
      renderAll();
    }
  }

  function acceptAllAIRecommendations(anchorBtn = null) {
    let added = 0;
    for (const it of st.items) {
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
      inkFeedback(`已采纳 ${added} 篇 AI 推荐`, { anchor: anchorBtn, icon: "spark", tone: "seal" });
      renderAll();
    }
  }

  async function runBatchConfirm(anchorBtn = null) {
    const entries = Array.from(st.staged.values());
    if (!entries.length || st.importing) return;
    st.importing = true;
    const willCompile = st.autoCompile;
    const loader = createHandrawLoaderOverlay(shell, {
      title: willCompile ? "正在录入样例并升级主编规则" : "正在录入样例并提炼爆款基因",
      subtitle: `共处理 ${entries.length} 篇样例，完成后会自动记住你的口味偏好`,
      sealText: "炼",
      steps: willCompile
        ? [
            { label: `打包 ${entries.length} 篇原文、热评与你的标注`, durationMs: 1600 },
            { label: "AI 逐篇拆解爆款钩子与避雷基因卡", durationMs: 4200 },
            { label: "融合全部样本，蒸馏升级主编 SKILL.md", durationMs: 5200 },
          ]
        : [
            { label: `读取 ${entries.length} 篇所选原文与社媒数据`, durationMs: 1400 },
            { label: "AI 提炼每篇的爆款钩子与避雷基因卡", durationMs: 3800 },
            { label: "写入样本库并更新计数", durationMs: 1800 },
          ],
    });
    try {
      const payloadItems = entries.map(({ item, isPositive, reasonTags, userNote }) => ({
        isPositive,
        sourceType: item.sourceType || "vault",
        sourceId: item.id || "",
        platform: item.platform || editor.platform || "",
        title: item.title || "",
        content: item.fullText || item.transcript || item.summary || "",
        sourceUrl: item.sourceUrl || "",
        coverPath: item.coverPath || "",
        coverUrl: item.coverUrl || "",
        reasonTags: Array.from(reasonTags || []).length ? Array.from(reasonTags) : (isPositive ? ["本地高潜素材"] : ["反面参考"]),
        userNote: String(userNote || "").trim(),
      }));
      const res = await api("POST", `/api/topic-editors/${encodeURIComponent(editor.id)}/samples/batch-import`, {
        items: payloadItems,
        modelRef,
        autoCompile: willCompile,
      });
      loader.finish(res?.compiled ? `✨ 已录入 ${res.added || entries.length} 篇并升级至 v${res.editor?.version || ""}` : `✨ 已录入 ${res?.added || entries.length} 篇样例`);
      await new Promise((r) => setTimeout(r, 420));
      loader.destroy();
      st.importing = false;
      dlg?._closeSelf?.();
      if (typeof onCompleted === "function") {
        await onCompleted(res);
      }
      if (res?.compiled) {
        toast(`✨ 已录入 ${res.added || entries.length} 篇样例并升级主编至 v${res.editor?.version || ""}${res.changelog ? ` · ${res.changelog}` : ""}`);
      } else if (res?.compileWarning) {
        toast(`✓ 已录入 ${res.added || entries.length} 篇样例（自动蒸馏暂缓：${res.compileWarning}）`);
      } else {
        toast(`✓ 已录入 ${res?.added || entries.length} 篇样例并提炼爆款基因`);
      }
    } catch (err) {
      loader.destroy();
      st.importing = false;
      toast(err?.message || "录入样例失败，请重试", { type: "error" });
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
      }, "📚 从素材库挑拣"),
      el("button", {
        type: "button",
        role: "tab",
        class: "te-cur-tab" + (st.tab === "paste" ? " is-active" : ""),
        "aria-selected": String(st.tab === "paste"),
        onClick: () => { st.tab = "paste"; renderAll(); },
      }, "✍️ 粘贴原文 / 标题")
    );

    headerBar.append(
      el("div", { class: "te-cur-head-top" },
        el("div", { class: "te-cur-title-group" },
          el("span", { class: "te-cur-seal-mini", "aria-hidden": "true" }, "挑"),
          el("div", null,
            el("h2", { class: "te-cur-title" }, `样例挑拣台 · ${editor.name}`),
            el("p", { class: "te-cur-guide" }, "挑 3~5 篇「我想做出这种感觉」标 👍 正例，再标 1~2 篇「我不喜欢/不想学」当 👎 反例，AI 会读完整原文自动学成你的眼光。")
          )
        ),
        el("div", { class: "row", style: { gap: "10px", alignItems: "center" } },
          tabs,
          el("button", {
            type: "button",
            class: "icon-btn modal-close",
            "aria-label": "关闭",
            onClick: () => dlg?._closeSelf?.(),
          }, "✕")
        )
      )
    );
  }

  function renderLibraryToolbar() {
    const c = st.counts || {};
    const totalAll = (c.radar || 0) + (c.vault || 0) + (c.archive || 0) + (c.works || 0);
    const cntMap = { all: totalAll, radar: c.radar || 0, vault: c.vault || 0, archive: c.archive || 0, works: c.works || 0 };

    const srcRow = el("div", { class: "te-cur-src-row" },
      el("div", { class: "te-cur-src-pills" },
        ...SOURCE_TABS.map((t) =>
          el("button", {
            type: "button",
            class: "te-cur-pill" + (st.source === t.id ? " is-active" : ""),
            onClick: () => {
              st.source = t.id;
              void fetchPool();
            },
          }, `${t.label} (${cntMap[t.id] || 0})`)
        )
      ),
      el("button", {
        type: "button",
        class: "btn btn-primary btn-sm te-cur-ai-btn",
        disabled: st.aiScreening || st.loading || !st.items.length,
        onClick: (e) => void runAIPreScreen(e.currentTarget),
      }, st.aiScreening ? "AI 挑样中…" : "✨ AI 帮我初筛挑样")
    );

    const searchIn = el("input", {
      class: "input te-cur-search",
      value: st.query,
      placeholder: "🔍 搜标题、原文关键词、作者或标签…",
    });
    searchIn.addEventListener("input", () => {
      st.query = searchIn.value;
      clearTimeout(searchTimer);
      searchTimer = setTimeout(() => void fetchPool(), 220);
    });

    const platKeys = Object.keys(st.platforms || {}).sort((a, b) => (st.platforms[b] || 0) - (st.platforms[a] || 0));
    const platSel = el("select", {
      class: "input te-cur-select",
      "aria-label": "筛选平台",
      onChange: () => {
        st.platform = platSel.value;
        void fetchPool();
      },
    },
      el("option", { value: "all", selected: st.platform === "all" }, "全平台"),
      ...platKeys.map((pk) =>
        el("option", { value: pk, selected: st.platform === pk }, `${platName(pk)} (${st.platforms[pk]})`)
      )
    );

    const sortSel = el("select", {
      class: "input te-cur-select",
      "aria-label": "排序方式",
      onChange: () => {
        st.sort = sortSel.value;
        void fetchPool();
      },
    },
      ...SORT_OPTIONS.map((op) =>
        el("option", { value: op.id, selected: st.sort === op.id }, op.label)
      )
    );

    const filterRow = el("div", { class: "te-cur-filter-row" },
      searchIn,
      platSel,
      sortSel,
      el("button", {
        type: "button",
        class: "te-cur-toggle" + (st.onlyHot ? " is-on" : ""),
        title: "只保留赞≥500、收藏≥300、爆款倍率≥2× 或实战小爆的素材",
        onClick: () => { st.onlyHot = !st.onlyHot; void fetchPool(); },
      }, "🔥 只看爆款"),
      el("button", {
        type: "button",
        class: "te-cur-toggle" + (st.preferComments ? " is-on" : ""),
        title: "把带有热门评论的素材排在前面，方便挖掘读者痛点",
        onClick: () => { st.preferComments = !st.preferComments; void fetchPool(); },
      }, "💬 热评优先"),
      el("button", {
        type: "button",
        class: "te-cur-toggle" + (st.excludeSampled ? " is-on" : ""),
        title: "隐藏已经录入过当前主编的素材",
        onClick: () => { st.excludeSampled = !st.excludeSampled; void fetchPool(); },
      }, "👀 隐藏已录")
    );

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
              el("span", { class: "te-cur-ai-badge" }, st.aiMode === "heuristic" ? "📊 数据初筛" : "✨ AI 初筛"),
              el("span", null, st.aiSummary || `已为你圈出 ${pCnt} 篇正例、${nCnt} 篇反例，点击卡片可核对原文与理由`)
            ),
            el("div", { class: "row", style: { gap: "6px", flexShrink: 0 } },
              el("button", {
                type: "button",
                class: "btn btn-sm btn-primary",
                onClick: (e) => acceptAllAIRecommendations(e.currentTarget),
              }, `⚡ 一键采纳 (${pCnt}正 / ${nCnt}反)`),
              el("button", {
                type: "button",
                class: "btn btn-sm",
                onClick: () => { st.aiRecs.clear(); st.aiSummary = ""; renderAll(); },
              }, "清除标记")
            )
          );
        })()
      : null;

    return el("div", { class: "te-cur-toolbar" }, srcRow, filterRow, aiBanner);
  }

  function renderCandidateList() {
    const listCol = el("div", { class: "te-cur-list" });
    if (st.loading) {
      const inlineLoader = createHandrawLoaderOverlay(listCol, {
        title: "正在翻阅本地素材库…",
        subtitle: "读取对标雷达、爆款收藏、已购档案与我的作品",
        sealText: "阅",
        inline: true,
        compact: true,
        steps: [{ label: "汇总各渠道原文与社媒数据", durationMs: 1200 }],
      });
      void inlineLoader;
      return listCol;
    }
    if (!st.items.length) {
      listCol.append(
        el("div", { class: "te-cur-empty" },
          el("strong", null, "没有找到符合条件的素材"),
          el("p", { class: "muted" }, "可以放宽上方筛选条件，或者点右上角「✍️ 粘贴原文 / 标题」直接粘贴一篇内容让 AI 帮看。"),
          el("div", { class: "row", style: { gap: "8px", justifyContent: "center" } },
            (st.onlyHot || st.excludeSampled || st.platform !== "all" || st.query.trim())
              ? el("button", {
                  type: "button",
                  class: "btn btn-sm",
                  onClick: () => {
                    st.source = "all";
                    st.platform = "all";
                    st.query = "";
                    st.onlyHot = false;
                    st.excludeSampled = false;
                    void fetchPool();
                  },
                }, "重置筛选")
              : null,
            el("button", {
              type: "button",
              class: "btn btn-sm btn-primary",
              onClick: () => { st.tab = "paste"; renderAll(); },
            }, "✍️ 去粘贴原文")
          )
        )
      );
      return listCol;
    }

    listCol.append(
      el("div", { class: "te-cur-list-meta" },
        el("span", null, `共 ${st.items.length} 篇候选 · 点任意卡片在右侧读全文`),
        el("span", { class: "muted" }, "↑↓ 键快速翻篇")
      )
    );

    st.items.forEach((it) => {
      const k = candKey(it);
      const active = k === st.activeKey;
      const staged = st.staged.get(k);
      const ai = st.aiRecs.get(k);
      const cov = coverSrcFor(it);

      const metricPills = [
        it.likes > 0 ? el("span", { class: "te-cur-m" }, `👍 ${fmtNum(it.likes)}`) : null,
        it.collects > 0 ? el("span", { class: "te-cur-m" }, `⭐ ${fmtNum(it.collects)}`) : null,
        it.comments > 0 ? el("span", { class: "te-cur-m" }, `💬 ${fmtNum(it.comments)}`) : null,
        it.views > 0 ? el("span", { class: "te-cur-m" }, `👁 ${fmtNum(it.views)}`) : null,
        it.outlier >= 1.8 ? el("span", { class: "te-cur-m is-hot" }, `🔥 ${it.outlier.toFixed(1)}×`) : null,
        it.growth24h > 0 ? el("span", { class: "te-cur-m is-rise" }, `📈 +${fmtNum(it.growth24h)}`) : null,
        it.rating === "hot" ? el("span", { class: "te-cur-m is-hot" }, "实战小爆") : null,
        it.rating === "cold" ? el("span", { class: "te-cur-m is-cold" }, "实战偏凉") : null,
      ].filter(Boolean);

      const thumb = cov
        ? (() => {
            const img = el("img", { src: cov, alt: "", loading: "lazy", class: "te-cur-thumb" });
            img.addEventListener("error", () => { img.style.display = "none"; });
            return img;
          })()
        : null;

      const card = el("div", {
        class: "te-cur-card"
          + (active ? " is-active" : "")
          + (staged ? (staged.isPositive ? " is-staged-pos" : " is-staged-neg") : "")
          + (ai ? (ai.polarity === "negative" ? " has-ai-neg" : " has-ai-pos") : ""),
        tabindex: "0",
        onClick: () => {
          st.activeKey = k;
          st.readerTab = "body";
          renderMain();
        },
      },
        el("div", { class: "te-cur-card-body" },
          thumb,
          el("div", { class: "te-cur-card-info" },
            el("div", { class: "te-cur-card-badges" },
              el("span", { class: "te-cur-src-tag" }, SOURCE_LABELS[it.sourceType] || it.sourceType || "素材"),
              it.platform ? el("span", { class: "te-cur-plat-tag" }, platName(it.platform)) : null,
              it.authorName ? el("span", { class: "te-cur-author" }, `@${it.authorName}`) : null,
              it.alreadySampled
                ? el("span", { class: "te-cur-sampled-stamp " + (it.sampledPolarity === "negative" ? "is-neg" : "is-pos") },
                    it.sampledPolarity === "negative" ? "✓ 已录反例" : "✓ 已录正例")
                : null
            ),
            el("div", { class: "te-cur-card-title" }, it.title || "未命名素材"),
            metricPills.length
              ? el("div", { class: "te-cur-card-metrics" }, ...metricPills)
              : el("div", { class: "te-cur-card-metrics muted" }, "点开右侧查看全文"),
            ai
              ? el("div", { class: "te-cur-card-ai " + (ai.polarity === "negative" ? "is-neg" : "is-pos") },
                  (ai.polarity === "negative" ? "⚠ AI 建议反例：" : "✨ AI 推荐正例：") + ai.reason
                )
              : null
          )
        ),
        el("div", { class: "te-cur-card-quick" },
          el("button", {
            type: "button",
            class: "te-cur-qbtn is-pos" + (staged?.isPositive === true ? " is-on" : ""),
            title: "标为正例（我想学这种）",
            onClick: (e) => {
              e.stopPropagation();
              const on = stageItem(it, true);
              st.activeKey = k;
              inkFeedback(on ? "已标正例" : "已取消", { anchor: e.currentTarget, icon: on ? "check" : "none" });
              renderAll();
            },
          }, "👍"),
          el("button", {
            type: "button",
            class: "te-cur-qbtn is-neg" + (staged?.isPositive === false ? " is-on" : ""),
            title: "标为反例（帮我避开这种）",
            onClick: (e) => {
              e.stopPropagation();
              const on = stageItem(it, false);
              st.activeKey = k;
              inkFeedback(on ? "已标反例" : "已取消", { anchor: e.currentTarget, icon: on ? "check" : "none", tone: on ? "seal" : "muted" });
              renderAll();
            },
          }, "👎")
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
          el("span", { class: "te-cur-seal-large", "aria-hidden": "true" }, "纸"),
          el("strong", null, "在左侧点选任意一篇素材"),
          el("p", { class: "muted" }, "这里会展开完整原文、视频口播稿、评论区热议与完整社媒数据，帮你边看边决定收入正例还是反例。")
        )
      );
      return pane;
    }

    const k = candKey(item);
    const staged = st.staged.get(k);
    const ai = st.aiRecs.get(k);
    const isAnalyzing = st.singleAnalyzingKey === k;
    const cov = coverSrcFor(item);
    const curIdx = st.items.findIndex((x) => candKey(x) === k);
    const nextItem = curIdx >= 0 && curIdx + 1 < st.items.length ? st.items[curIdx + 1] : null;

    // 1. Scrollable editorial paper area
    const paper = el("div", { class: "te-cur-paper" });

    // Top metadata & cover
    const headerCover = cov
      ? (() => {
          const im = el("img", { src: cov, alt: item.title || "", class: "te-cur-reader-cover" });
          im.addEventListener("error", () => { im.style.display = "none"; });
          return im;
        })()
      : null;

    const metaRow = el("div", { class: "te-cur-reader-meta" },
      el("span", { class: "te-cur-src-tag" }, SOURCE_LABELS[item.sourceType] || item.sourceType || "本地素材"),
      item.platform ? el("span", { class: "te-cur-plat-tag" }, platName(item.platform)) : null,
      item.authorName ? el("span", { class: "te-cur-meta-item" }, `作者：${item.authorName}`) : null,
      item.group ? el("span", { class: "te-cur-meta-item" }, `分组：${item.group}`) : null,
      item.publishedAt ? el("span", { class: "te-cur-meta-item" }, fmtDateShort(item.publishedAt)) : null,
      item.alreadySampled
        ? el("span", { class: "te-cur-sampled-stamp " + (item.sampledPolarity === "negative" ? "is-neg" : "is-pos") },
            item.sampledPolarity === "negative" ? "✓ 已在反例库" : "✓ 已在正例库")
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
          el("h3", { class: "te-cur-reader-title" }, item.title || "未命名素材")
        )
      )
    );

    // 2. Social Metrics Dashboard Strip
    const stats = [];
    if (item.likes > 0) stats.push({ label: "点赞", val: fmtNum(item.likes), tone: item.likes >= 1000 ? "hot" : "" });
    if (item.collects > 0) stats.push({ label: "收藏", val: fmtNum(item.collects), tone: item.collects >= 500 ? "hot" : "" });
    if (item.comments > 0) stats.push({ label: "评论", val: fmtNum(item.comments), tone: "" });
    if (item.views > 0) stats.push({ label: "播放 / 阅读", val: fmtNum(item.views), tone: "" });
    if (item.shares > 0) stats.push({ label: "转发", val: fmtNum(item.shares), tone: "" });
    if (item.outlier >= 1.2) stats.push({ label: "爆款倍率", val: `${item.outlier.toFixed(1)}×`, tone: item.outlier >= 2.0 ? "hot" : "" });
    if (item.growth24h > 0) stats.push({ label: "24h 增量", val: `+${fmtNum(item.growth24h)}`, tone: "rise" });
    if (item.likes > 0 && item.collects > 0) {
      const ratio = ((item.collects / item.likes) * 100).toFixed(0);
      stats.push({ label: "藏赞比", val: `${ratio}%`, tone: Number(ratio) >= 50 ? "rise" : "" });
    }
    if (item.rating) {
      const rMap = { hot: ["实战小爆", "hot"], normal: ["表现正常", ""], cold: ["表现偏凉", "cold"] };
      const [rl, rt] = rMap[item.rating] || [item.rating, ""];
      stats.push({ label: "发后战绩", val: rl, tone: rt });
    }

    paper.append(
      stats.length
        ? el("div", { class: "te-cur-metrics-grid" },
            ...stats.map((s) =>
              el("div", { class: "te-cur-metric-tile" + (s.tone ? ` is-${s.tone}` : "") },
                el("span", { class: "te-cur-metric-lbl" }, s.label),
                el("strong", { class: "te-cur-metric-val" }, s.val)
              )
            )
          )
        : el("div", { class: "te-cur-metrics-empty" }, "该条目暂无公开社媒互动数据（本地手稿 / 作品），可根据下方原文内容直接判断。")
    );

    // 3. AI Editorial Insight Box
    const aiBox = el("div", { class: "te-cur-ai-box" + (ai ? (ai.polarity === "negative" ? " is-neg" : " is-pos") : "") });
    if (isAnalyzing) {
      createHandrawLoaderOverlay(aiBox, {
        title: "AI 正在精读这篇原文…",
        subtitle: "结合社媒数据与主编赛道，判断它值不值得录为样例",
        sealText: "审",
        inline: true,
        compact: true,
        steps: [
          { label: "拆解标题钩子与正文信息差", durationMs: 1400 },
          { label: "核对社媒反馈并给出白话建议", durationMs: 2200 },
        ],
      });
    } else if (ai) {
      const isPos = ai.polarity !== "negative";
      const alreadyMatched = Boolean(staged && staged.isPositive === isPos);
      aiBox.append(
        el("div", { class: "te-cur-ai-box-head" },
          el("strong", null, isPos ? "✨ AI 助教建议：收入正例" : "⚠ AI 助教建议：收入反例"),
          el("button", {
            type: "button",
            class: "btn btn-sm " + (alreadyMatched ? "" : (isPos ? "btn-primary" : "")),
            disabled: alreadyMatched,
            onClick: (e) => {
              stageItem(item, isPos, { forceKeep: true, reasonTags: ai.reasonTags, userNote: ai.reason });
              inkFeedback(isPos ? "已按 AI 建议收入正例" : "已按 AI 建议收入反例", { anchor: e.currentTarget, icon: "spark" });
              renderAll();
            },
          }, alreadyMatched ? "✓ 已按建议采纳" : (isPos ? "✓ 采纳为正例" : "✓ 采纳为反例"))
        ),
        el("p", { class: "te-cur-ai-reason" }, ai.reason),
        Array.isArray(ai.reasonTags) && ai.reasonTags.length
          ? el("div", { class: "te-chip-list" }, ...ai.reasonTags.map((tg) => el("span", { class: "te-spec-pill" }, `# ${tg}`)))
          : null
      );
    } else {
      aiBox.append(
        el("div", { class: "te-cur-ai-box-head" },
          el("span", { class: "muted", style: { fontSize: "12.5px" } },
            item.existingInsight ? `💡 已有复盘笔记：${item.existingInsight}` : "拿不准这篇值不值得录？让 AI 读完原文和社媒数据给你出主意"
          ),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: (e) => void runSingleAIAnalyze(item, e.currentTarget),
          }, "✨ AI 帮我看这篇")
        )
      );
    }
    paper.append(aiBox);

    // 4. Full Original Text & Transcript Reader
    const bodyText = String(item.fullText || item.summary || "").trim();
    const transcriptText = String(item.transcript || "").trim();
    const hasBoth = Boolean(bodyText && transcriptText && bodyText !== transcriptText);

    const textHeader = el("div", { class: "te-cur-section-head" },
      el("strong", null, hasBoth && st.readerTab === "transcript" ? "🎙 视频口播逐字稿" : "📄 完整原文内容"),
      hasBoth
        ? el("div", { class: "te-cur-subswitch" },
            el("button", {
              type: "button",
              class: "te-cur-subtab" + (st.readerTab === "body" ? " is-active" : ""),
              onClick: () => { st.readerTab = "body"; renderMain(); },
            }, "原文正文"),
            el("button", {
              type: "button",
              class: "te-cur-subtab" + (st.readerTab === "transcript" ? " is-active" : ""),
              onClick: () => { st.readerTab = "transcript"; renderMain(); },
            }, "视频口播稿")
          )
        : el("span", { class: "muted", style: { fontSize: "11.5px" } }, bodyText ? `约 ${bodyText.length} 字` : "")
    );

    const shownText = hasBoth && st.readerTab === "transcript" ? transcriptText : (bodyText || transcriptText);
    paper.append(
      textHeader,
      el("div", { class: "te-cur-fulltext" },
        shownText || "（该素材仅抓取到标题与数据，暂无正文文本；可点击上方「↗ 打开原帖」查看完整页面）"
      )
    );

    if (Array.isArray(item.tags) && item.tags.length) {
      paper.append(
        el("div", { class: "te-chip-list", style: { marginTop: "6px" } },
          ...item.tags.slice(0, 10).map((t) => el("span", { class: "te-cur-hash-pill" }, t.startsWith("#") ? t : `#${t}`))
        )
      );
    }

    // 5. Top Comments
    if (Array.isArray(item.topComments) && item.topComments.length) {
      paper.append(
        el("div", { class: "te-cur-section-head", style: { marginTop: "12px" } },
          el("strong", null, `💬 评论区热议 (${item.topComments.length})`),
          el("span", { class: "muted", style: { fontSize: "11.5px" } }, "看读者真正在问什么、吐槽什么")
        ),
        el("div", { class: "te-cur-comments" },
          ...item.topComments.map((cm) => el("div", { class: "te-cur-comment-slip" }, `“${cm}”`))
        )
      );
    }

    // 6. Sticky Verdict Bar at bottom of Right Pane
    const verdictDock = el("div", { class: "te-cur-verdict-dock" });
    if (staged) {
      const pool = staged.isPositive ? POS_REASON_TAGS : NEG_REASON_TAGS;
      const noteIn = el("input", {
        class: "input te-cur-note-input",
        value: staged.userNote || "",
        placeholder: staged.isPositive
          ? "可选：补一句你最喜欢它哪一点（不填也行，AI 会自动总结）"
          : "可选：补一句你为什么不想做这种（不填也行，AI 会自动总结）",
        onInput: () => { staged.userNote = noteIn.value; },
      });
      verdictDock.append(
        el("div", { class: "te-cur-verdict-tags" },
          el("span", { class: "te-cur-verdict-lbl" }, staged.isPositive ? "已标 👍 正例 · 顺手点标签（可选）：" : "已标 👎 反例 · 顺手点雷区（可选）："),
          el("div", { class: "te-chip-list" },
            ...pool.map((tg) => {
              const on = staged.reasonTags.has(tg);
              return el("button", {
                type: "button",
                class: "te-cur-tag-btn" + (on ? " is-on" : ""),
                onClick: () => {
                  if (staged.reasonTags.has(tg)) staged.reasonTags.delete(tg);
                  else staged.reasonTags.add(tg);
                  renderMain();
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
      onClick: (e) => {
        const on = stageItem(item, true);
        inkFeedback(on ? "已收入正例篮" : "已移出待录篮", { anchor: e.currentTarget, icon: on ? "check" : "none" });
        renderAll();
      },
    }, staged?.isPositive === true ? "✓ 已选为 👍 正例（点击取消）" : "👍 收入正例（我想学这种）");

    const negBtn = el("button", {
      type: "button",
      class: "te-cur-stamp-btn is-neg" + (staged?.isPositive === false ? " is-active" : ""),
      onClick: (e) => {
        const on = stageItem(item, false);
        inkFeedback(on ? "已收入反例篮" : "已移出待录篮", { anchor: e.currentTarget, icon: on ? "check" : "none", tone: on ? "seal" : "muted" });
        renderAll();
      },
    }, staged?.isPositive === false ? "✓ 已选为 👎 反例（点击取消）" : "👎 收入反例（帮我避开这种）");

    const nextBtn = nextItem
      ? el("button", {
          type: "button",
          class: "btn btn-sm te-cur-next-btn",
          onClick: () => {
            st.activeKey = candKey(nextItem);
            st.readerTab = "body";
            renderMain();
          },
        }, "下一篇 →")
      : null;

    verdictDock.append(
      el("div", { class: "te-cur-verdict-btns" }, posBtn, negBtn, nextBtn)
    );

    pane.append(paper, verdictDock);
    return pane;
  }

  function renderPastePane() {
    const rawArea = el("textarea", {
      class: "input te-cur-paste-area",
      rows: 8,
      placeholder: "直接把你在小红书、公众号、抖音或 X 看到的整篇文案、笔记全文或标题粘贴到这里……\n\n不用自己拆分字段，点右侧「✨ AI 读原文帮我判断」会自动提炼标题、推荐正反例和标签。",
      onInput: () => { st.pasteRaw = rawArea.value; },
    }, st.pasteRaw);

    const titleIn = el("input", {
      class: "input",
      value: st.pasteTitle,
      placeholder: "标题（留空则自动取第一行）",
      onInput: () => { st.pasteTitle = titleIn.value; },
    });
    const urlIn = el("input", {
      class: "input",
      value: st.pasteUrl,
      placeholder: "原文链接（可选）",
      onInput: () => { st.pasteUrl = urlIn.value; },
    });
    const likesIn = el("input", {
      class: "input",
      type: "number",
      min: "0",
      value: st.pasteLikes,
      placeholder: "点赞数（可选）",
      onInput: () => { st.pasteLikes = likesIn.value; },
    });
    const collectsIn = el("input", {
      class: "input",
      type: "number",
      min: "0",
      value: st.pasteCollects,
      placeholder: "收藏数（可选）",
      onInput: () => { st.pasteCollects = collectsIn.value; },
    });
    const noteIn = el("input", {
      class: "input",
      value: st.pasteNote,
      placeholder: "一句话备注你的感受（可选，AI 会自动补全基因拆解）",
      onInput: () => { st.pasteNote = noteIn.value; },
    });

    const deriveTitle = () => {
      if (st.pasteTitle.trim()) return st.pasteTitle.trim();
      const firstLine = String(st.pasteRaw || "").split(/\r?\n/).map((s) => s.trim()).find(Boolean) || "";
      return firstLine.slice(0, 48);
    };

    const runPasteAI = async (btn) => {
      const txt = st.pasteRaw.trim();
      if (!txt) return toast("先粘贴一段标题或原文内容");
      const loader = createHandrawLoaderOverlay(contentArea, {
        title: "AI 正在品读你粘贴的原文",
        subtitle: "自动判断它适合做正例还是反例，并帮你选好标签",
        sealText: "品",
        steps: [
          { label: "通读原文内容与钩子结构", durationMs: 1400 },
          { label: `对照「${editor.name}」的审美规则给出建议`, durationMs: 2200 },
        ],
      });
      try {
        const cand = {
          id: "paste_" + Date.now(),
          sourceType: "manual",
          platform: editor.platform || "xiaohongshu",
          title: deriveTitle(),
          summary: txt.slice(0, 200),
          fullText: txt.slice(0, 3000),
          likes: Number(st.pasteLikes || 0) || 0,
          collects: Number(st.pasteCollects || 0) || 0,
        };
        const res = await api("POST", `/api/topic-editors/${encodeURIComponent(editor.id)}/samples/ai-recommend`, {
          items: [cand],
          maxPositive: 1,
          maxNegative: 1,
          modelRef,
        });
        const rec = Array.isArray(res?.recommendations) ? res.recommendations[0] : null;
        if (rec) {
          st.pasteAiAdvice = rec;
          st.pastePolarity = rec.polarity !== "negative";
          st.pasteTags = new Set(Array.isArray(rec.reasonTags) ? rec.reasonTags : []);
          if (!st.pasteTitle.trim()) st.pasteTitle = cand.title;
          if (!st.pasteNote.trim() && rec.reason) st.pasteNote = rec.reason;
          inkFeedback(st.pastePolarity ? "AI 建议录为正例" : "AI 建议录为反例", { anchor: btn, icon: "spark" });
        }
      } catch (err) {
        toast(err?.message || "AI 分析失败", { type: "error" });
      } finally {
        loader.destroy();
        renderAll();
      }
    };

    const pool = st.pastePolarity ? POS_REASON_TAGS : NEG_REASON_TAGS;

    const addPasteToBasket = (btn) => {
      const txt = st.pasteRaw.trim();
      const title = deriveTitle();
      if (!title && !txt) return toast("请先粘贴标题或原文内容");
      const newItem = {
        id: "manual_" + Date.now(),
        sourceType: "manual",
        platform: editor.platform || "xiaohongshu",
        title: title || txt.slice(0, 36),
        summary: txt.slice(0, 200),
        fullText: txt,
        sourceUrl: st.pasteUrl.trim(),
        likes: Number(st.pasteLikes || 0) || 0,
        collects: Number(st.pasteCollects || 0) || 0,
      };
      stageItem(newItem, st.pastePolarity, {
        forceKeep: true,
        reasonTags: Array.from(st.pasteTags),
        userNote: st.pasteNote.trim(),
      });
      // Reset paste box for next quick entry
      st.pasteRaw = "";
      st.pasteTitle = "";
      st.pasteUrl = "";
      st.pasteLikes = "";
      st.pasteCollects = "";
      st.pasteNote = "";
      st.pasteTags = new Set();
      st.pasteAiAdvice = null;
      inkFeedback("已加入待录篮，可继续粘贴或点右下角确认录入", { anchor: btn, icon: "check", tone: "seal" });
      renderAll();
    };

    return el("div", { class: "te-cur-paste-wrap" },
      el("div", { class: "te-cur-paste-card" },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "10px", flexWrap: "wrap" } },
          el("strong", { style: { fontSize: "14px" } }, "✍️ 粘贴站外爆款原文或避雷文案"),
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            onClick: (e) => void runPasteAI(e.currentTarget),
          }, "✨ AI 读原文帮我判断正反例")
        ),
        rawArea,
        st.pasteAiAdvice
          ? el("div", { class: "te-cur-ai-box " + (st.pastePolarity ? "is-pos" : "is-neg") },
              el("strong", null, st.pastePolarity ? "✨ AI 建议：收入正例" : "⚠ AI 建议：收入反例"),
              el("p", { class: "te-cur-ai-reason" }, st.pasteAiAdvice.reason)
            )
          : null,
        el("div", { class: "te-cur-paste-grid" },
          el("label", { class: "col", style: { gap: "4px", gridColumn: "span 2" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "样本标题"), titleIn),
          el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "点赞数（可选）"), likesIn),
          el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "收藏数（可选）"), collectsIn),
          el("label", { class: "col", style: { gap: "4px", gridColumn: "1 / -1" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "原文链接（可选）"), urlIn)
        ),
        el("div", { class: "te-cur-verdict-btns" },
          el("button", {
            type: "button",
            class: "te-cur-stamp-btn is-pos" + (st.pastePolarity ? " is-active" : ""),
            onClick: () => { st.pastePolarity = true; st.pasteTags.clear(); renderMain(); },
          }, "👍 标为正例（我想学这种）"),
          el("button", {
            type: "button",
            class: "te-cur-stamp-btn is-neg" + (!st.pastePolarity ? " is-active" : ""),
            onClick: () => { st.pastePolarity = false; st.pasteTags.clear(); renderMain(); },
          }, "👎 标为反例（帮我避开这种）")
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
        noteIn,
        el("div", { class: "row", style: { justifyContent: "flex-end", gap: "8px" } },
          el("button", {
            type: "button",
            class: "btn btn-primary",
            onClick: (e) => addPasteToBasket(e.currentTarget),
          }, "＋ 加入下方待录篮")
        )
      )
    );
  }

  function renderMain() {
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
  }

  function renderFooter() {
    clear(footerBar);
    const { pos, neg, total } = stagedCounts();

    const stagedChips = el("div", { class: "te-cur-basket-chips" });
    if (total === 0) {
      stagedChips.append(el("span", { class: "muted", style: { fontSize: "12.5px" } }, "还没挑样例：点右侧「👍 正例 / 👎 反例」，或直接点上方「✨ AI 帮我初筛挑样」"));
    } else {
      for (const [k, entry] of st.staged.entries()) {
        stagedChips.append(
          el("span", {
            class: "te-cur-basket-chip " + (entry.isPositive ? "is-pos" : "is-neg"),
            title: entry.item.title,
            onClick: () => {
              if (st.items.some((x) => candKey(x) === k)) {
                st.tab = "library";
                st.activeKey = k;
                renderAll();
              }
            },
          },
            el("span", null, (entry.isPositive ? "👍 " : "👎 ") + (entry.item.title || "未命名").slice(0, 14)),
            el("button", {
              type: "button",
              "aria-label": "移出",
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
      onClick: (e) => void runBatchConfirm(e.currentTarget),
    }, total > 0 ? `✨ 确认录入并提炼基因 (共 ${total} 篇)` : "请先挑至少 1 篇样例");

    footerBar.append(
      el("div", { class: "te-cur-foot-left" },
        el("div", { class: "te-cur-foot-counts" },
          el("span", { class: "te-cur-cnt-pill is-pos" }, `👍 正例 ${pos}`),
          el("span", { class: "te-cur-cnt-pill is-neg" }, `👎 反例 ${neg}`)
        ),
        stagedChips
      ),
      el("div", { class: "te-cur-foot-right" },
        el("label", {
          class: "te-cur-autocompile",
          title: "录入后自动把新样例融合进主编规则与 SKILL.md，无需再手动去规则工坊升级",
        }, autoChk, "⚡ 录入后自动升级主编规则"),
        confirmBtn
      )
    );
  }

  function renderAll() {
    renderHeader();
    renderMain();
    renderFooter();
  }

  // Keyboard ↑/↓ navigation inside candidate stream
  const onKeyDown = (e) => {
    if (st.tab !== "library" || !st.items.length) return;
    const tag = (document.activeElement?.tagName || "").toLowerCase();
    if (tag === "input" || tag === "textarea" || tag === "select") return;
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      const idx = Math.max(0, st.items.findIndex((x) => candKey(x) === st.activeKey));
      const next = e.key === "ArrowDown"
        ? Math.min(st.items.length - 1, idx + 1)
        : Math.max(0, idx - 1);
      if (next !== idx) {
        st.activeKey = candKey(st.items[next]);
        st.readerTab = "body";
        renderMain();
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
