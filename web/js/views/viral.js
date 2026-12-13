import { api, clear, closeModal, copyText, el, localImg, onEvent, openURL, showModal, toast, viralCoverImg } from "../api.js";
import { createTextModelPicker } from "../skills-ui.js";

const PLATFORM_META = {
  xiaohongshu: { label: "小红书", short: "小红书", tone: "xhs" },
  wechat_article: { label: "公众号文章", short: "公众号", tone: "wx" },
  wechat_gallery: { label: "公众号贴图", short: "小绿书", tone: "wx" },
  x_article: { label: "X / 文章", short: "X", tone: "x" },
  douyin: { label: "抖音视频", short: "抖音", tone: "dy" },
  wechat_channels: { label: "微信视频号", short: "视频号", tone: "wx" },
  youtube: { label: "YouTube", short: "YouTube", tone: "yt" },
  rss: { label: "RSS 订阅", short: "RSS", tone: "rss" },
  web: { label: "网页", short: "网页", tone: "web" },
  other: { label: "其他", short: "其他", tone: "web" },
};

const PLATFORM_FILTERS = [
  { id: "all", label: "全部" },
  { id: "xiaohongshu", label: "小红书" },
  { id: "wechat_article", label: "公众号文章" },
  { id: "wechat_gallery", label: "公众号贴图" },
  { id: "x_article", label: "X 文章" },
  { id: "douyin", label: "抖音" },
  { id: "wechat_channels", label: "视频号" },
  { id: "youtube", label: "YouTube" },
  { id: "rss", label: "RSS / 其他" },
];

const DRIVER_LABELS = {
  rss: "RSS",
  "http-json": "JSON 接口",
  pack: "静态包",
  command: "本地脚本",
  push: "推送接入",
};

const SEARCH_PRESET_CHIPS = {
  "hn-search": ["AI Agent", "Claude", "Cursor", "MCP", "Local-first", "Open Source"],
  default: ["AI Agent", "自媒体", "效率工具", "提示词"],
};

const VIRAL_TRANS_MODEL_KEY = "handraw_viral_translate_model";
function loadSavedTransModel() {
  try { return localStorage.getItem(VIRAL_TRANS_MODEL_KEY) || ""; } catch { return ""; }
}
function saveTransModel(ref) {
  try { localStorage.setItem(VIRAL_TRANS_MODEL_KEY, ref || ""); } catch {}
}
function needsChineseTranslate(text) {
  const s = String(text || "");
  let han = 0;
  let latin = 0;
  for (const ch of s) {
    const code = ch.codePointAt(0);
    if (code >= 0x4E00 && code <= 0x9FFF) han++;
    else if ((code >= 65 && code <= 90) || (code >= 97 && code <= 122)) latin++;
  }
  return latin >= 6 && han * 2 < latin;
}

const RSS_EXAMPLES = [
  {
    label: "海外 AI 官博",
    name: "海外 AI 官博精选",
    category: "AI官方",
    direct: false,
    urls: "https://huggingface.co/blog/feed.xml\nhttps://simonwillison.net/atom/everything/\nhttps://github.blog/ai-and-ml/feed/",
  },
  {
    label: "独立开发者观察",
    name: "独立开发者与架构周刊",
    category: "开发者",
    direct: false,
    urls: "https://simonwillison.net/atom/everything/\nhttps://www.latent.space/feed",
  },
];

const HTTPJSON_EXAMPLES = [
  {
    label: "掘金热门文章",
    name: "掘金热门文章",
    cfg: {
      url: "https://api.juejin.cn/content_api/v1/content/article_rank?category_id=1&type=hot",
      method: "GET",
      direct: true,
      itemsPath: "data",
      defaults: { platform: "web", contentType: "article", category: "技术文章", tags: ["掘金热门"] },
      mapping: {
        id: "content.content_id",
        title: "content.title",
        summary: "content.brief",
        sourceUrl: "https://juejin.cn/post/{{content.content_id}}",
        authorName: "author.name",
        "metrics.views": "content_counter.view",
        "metrics.likes": "content_counter.like",
        "metrics.collects": "content_counter.collect",
      },
    },
  },
  {
    label: "B站热门视频",
    name: "B站热门视频",
    cfg: {
      url: "https://api.bilibili.com/x/web-interface/popular?ps=20&pn=1",
      method: "GET",
      headers: { Referer: "https://www.bilibili.com/" },
      direct: true,
      itemsPath: "data.list",
      defaults: { platform: "web", contentType: "video", tags: ["B站热门"] },
      mapping: {
        id: "bvid",
        title: "title",
        summary: "desc",
        sourceUrl: "https://www.bilibili.com/video/{{bvid}}",
        coverUrl: "pic",
        authorName: "owner.name",
        category: "tname",
        "metrics.views": "stat.view",
        "metrics.likes": "stat.like",
        "metrics.collects": "stat.favorite",
        "metrics.durationSec": "duration",
      },
    },
  },
  {
    label: "知乎热榜",
    name: "知乎热榜",
    cfg: {
      url: "https://api.zhihu.com/topstory/hot-lists/total?limit=25",
      method: "GET",
      direct: true,
      itemsPath: "data",
      defaults: { platform: "web", contentType: "topic", category: "知乎热榜" },
      mapping: {
        id: "target.id",
        title: "target.title",
        summary: "target.excerpt",
        sourceUrl: "https://www.zhihu.com/question/{{target.id}}",
        coverUrl: "children.0.thumbnail",
        "metrics.heat": "detail_text",
        "metrics.comments": "target.answer_count",
      },
    },
  },
];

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

function fmtDuration(sec) {
  const s = Math.max(0, Math.round(Number(sec || 0)));
  if (!s) return "";
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const r = s % 60;
  if (h > 0) return `${h}:${String(m).padStart(2, "0")}:${String(r).padStart(2, "0")}`;
  return `${String(m).padStart(2, "0")}:${String(r).padStart(2, "0")}`;
}

function fmtDateShort(iso) {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return String(iso).slice(0, 10);
  const mm = String(d.getMonth() + 1).padStart(2, "0");
  const dd = String(d.getDate()).padStart(2, "0");
  return `${d.getFullYear()}-${mm}-${dd}`;
}

function readFileAsDataURL(file) {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result || ""));
    reader.onerror = () => reject(new Error("读取文件失败"));
    reader.readAsDataURL(file);
  });
}

function renderMetricChips(m = {}) {
  const chips = [];
  if (m.views) chips.push(el("span", { class: "vr-metric-chip", title: "浏览 / 播放 / 阅读" }, `▶ ${fmtCount(m.views)}`));
  if (m.likes) chips.push(el("span", { class: "vr-metric-chip", title: "点赞" }, `♥ ${fmtCount(m.likes)}`));
  if (m.collects) chips.push(el("span", { class: "vr-metric-chip", title: "收藏 / 在看" }, `★ ${fmtCount(m.collects)}`));
  if (m.comments) chips.push(el("span", { class: "vr-metric-chip", title: "评论" }, `💬 ${fmtCount(m.comments)}`));
  if (m.shares) chips.push(el("span", { class: "vr-metric-chip", title: "转发 / 分享" }, `↗ ${fmtCount(m.shares)}`));
  if (!chips.length && m.heat) chips.push(el("span", { class: "vr-metric-chip", title: "热度" }, `🔥 ${fmtCount(m.heat)}`));
  return chips;
}

export async function renderViral(root, ctx, params = {}) {
  clear(root);

  const initialTab = params.tab === "sources" || params.tab === "discover" || params.tab === "extensions"
    ? "sources"
    : "vault";

  const state = {
    tab: initialTab, // vault | sources
    platform: params.platform || "all",
    q: "",
    sort: "latest",
    favoriteOnly: false,
    items: [],
    platformCounts: {},
    total: 0,
    sources: [],
    sourcesDir: "",
    activeSourceId: "",
    activeFeedCategory: "",
    feedResult: null,
    feedLoading: false,
    feedProgress: "",
    feedError: "",
    searchInputs: {},
    models: null,
    translateModelRef: loadSavedTransModel(),
    showTranslated: false,
    translatingFeed: false,
    translations: {}, // key -> { titleZh, summaryZh }
    briefZh: "",
  };

  const tabBar = el("div", { class: "tabs" });
  const headActions = el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap", alignItems: "center" } });

  function updateHeader() {
    clear(tabBar);
    const defs = [
      ["vault", "我的爆款库", state.total],
      ["sources", "信源扩展库", state.sources.filter((s) => s.enabled).length],
    ];
    for (const [id, label, cnt] of defs) {
      tabBar.appendChild(
        el("button", {
          type: "button",
          class: "tab" + (state.tab === id ? " active" : ""),
          dataset: { tab: id },
          onClick: () => switchTab(id),
        },
          label,
          cnt > 0 ? el("span", { class: "pp-tab-cnt" }, String(cnt)) : null
        )
      );
    }

    clear(headActions);
    if (state.tab === "vault") {
      headActions.append(
        el("button", { type: "button", class: "btn btn-sm", onClick: () => openScreenshotImportModal() }, "截图导入"),
        el("button", { type: "button", class: "btn btn-primary btn-sm", onClick: () => openManualAddModal() }, "＋ 收录爆款")
      );
    }
  }

  // Direct child .page-head of .view-pane so app.js sticky header (#383) locks properly on scroll.
  const header = el("div", { class: "page-head vr-head" },
    el("div", { class: "row", style: { gap: "14px", alignItems: "center", flexWrap: "wrap" } },
      el("h1", { class: "page-title" }, "爆款"),
      tabBar
    ),
    headActions
  );

  const bodyEl = el("div", { class: "vr-body" });
  root.append(header, bodyEl);

  const unsubViral = onEvent("viral", () => {
    if (!root.isConnected) return;
    void loadVault().then(() => {
      if (state.tab === "vault") renderBody();
    });
  });
  const unsubProg = onEvent("viral_source_progress", (ev) => {
    if (!root.isConnected || !state.feedLoading) return;
    if (ev?.sourceId && ev.sourceId !== state.activeSourceId) return;
    const pct = ev?.percent > 0 ? ` (${ev.percent}%)` : "";
    state.feedProgress = `${ev?.message || "正在拉取信源…"}${pct}`;
    const elProg = bodyEl.querySelector("[data-role='vr-feed-progress']");
    if (elProg) elProg.textContent = state.feedProgress;
  });
  root._onUnmount = () => {
    unsubViral?.();
    unsubProg?.();
  };

  function switchTab(next) {
    state.tab = next;
    updateHeader();
    renderBody();
    if (next === "sources") {
      const enabled = state.sources.filter((s) => s.enabled);
      if (enabled.length && !state.activeSourceId) {
        state.activeSourceId = enabled[0].id;
        void runActiveSource(false);
      } else if (enabled.length && !state.feedResult && !state.feedLoading) {
        void runActiveSource(false);
      }
    }
  }

  async function loadVault() {
    const qs = new URLSearchParams();
    if (state.platform && state.platform !== "all" && state.platform !== "rss") qs.set("platform", state.platform);
    if (state.q.trim()) qs.set("q", state.q.trim());
    if (state.sort) qs.set("sort", state.sort);
    if (state.favoriteOnly) qs.set("favorite", "1");
    const res = await api("GET", `/api/viral?${qs.toString()}`).catch(() => ({ items: [], total: 0, platformCounts: {} }));
    let list = Array.isArray(res.items) ? res.items : [];
    if (state.platform === "rss") {
      list = list.filter((it) => it.platform === "rss" || it.platform === "web" || it.platform === "other");
    }
    state.items = list;
    state.total = Number(res.total || 0);
    state.platformCounts = res.platformCounts || {};
    updateHeader();
  }

  async function loadSources() {
    const res = await api("GET", "/api/viral/sources").catch(() => ({ sources: [], dir: "" }));
    state.sources = Array.isArray(res.sources) ? res.sources : [];
    state.sourcesDir = res.dir || "";
    const enabled = state.sources.filter((s) => s.enabled);
    if (state.activeSourceId && !enabled.some((s) => s.id === state.activeSourceId)) {
      state.activeSourceId = enabled[0]?.id || "";
      state.feedResult = null;
    }
    updateHeader();
  }

  async function ensureModels() {
    if (!state.models) {
      state.models = await api("GET", "/api/models").catch(() => ({}));
    }
    return state.models;
  }

  function renderBody() {
    clear(bodyEl);
    if (state.tab === "vault") renderVaultTab();
    else renderSourcesLibraryTab();
  }

  // ==================== TAB 1: 我的爆款库 ====================

  function renderVaultTab() {
    const filterPills = el("div", { class: "pp-filter-pills" },
      ...PLATFORM_FILTERS.map((pf) => {
        const cnt = pf.id === "all"
          ? state.total
          : pf.id === "rss"
            ? (state.platformCounts.rss || 0) + (state.platformCounts.web || 0) + (state.platformCounts.other || 0)
            : (state.platformCounts[pf.id] || 0);
        return el("button", {
          type: "button",
          class: "pp-filter-chip" + (state.platform === pf.id ? " is-active" : ""),
          onClick: async () => {
            state.platform = pf.id;
            await loadVault();
            renderBody();
          },
        }, pf.label, cnt > 0 ? el("span", { class: "pp-pill-cnt" }, String(cnt)) : null);
      })
    );

    const searchIn = el("input", {
      class: "input pp-search-input",
      type: "search",
      placeholder: "搜索标题、简介、博主、标签或备注…",
      value: state.q,
      onInput: (e) => {
        state.q = e.target.value;
        clearTimeout(searchIn._t);
        searchIn._t = setTimeout(async () => {
          await loadVault();
          renderBody();
        }, 200);
      },
    });

    const sortSel = el("select", {
      class: "input vr-sort-sel",
      onChange: async (e) => {
        state.sort = e.target.value;
        await loadVault();
        renderBody();
      },
    },
      el("option", { value: "latest", selected: state.sort === "latest" }, "最近收录"),
      el("option", { value: "likes", selected: state.sort === "likes" }, "按点赞数"),
      el("option", { value: "views", selected: state.sort === "views" }, "按播放/阅读"),
      el("option", { value: "heat", selected: state.sort === "heat" }, "按综合热度")
    );

    const favBtn = el("button", {
      type: "button",
      class: "pp-filter-chip" + (state.favoriteOnly ? " is-active" : ""),
      onClick: async () => {
        state.favoriteOnly = !state.favoriteOnly;
        await loadVault();
        renderBody();
      },
    }, state.favoriteOnly ? "★ 仅看标星" : "☆ 仅看标星");

    bodyEl.append(
      el("div", { class: "pp-toolbar-shell col", style: { marginBottom: "14px" } },
        el("div", { class: "pp-toolbar-row1" },
          filterPills,
          el("div", { class: "pp-toolbar-right" },
            searchIn,
            sortSel,
            favBtn
          )
        )
      )
    );

    if (!state.items.length) {
      bodyEl.append(
        el("div", { class: "vr-empty card" },
          el("strong", { style: { fontSize: "15.5px" } }, state.total > 0 ? "当前筛选下暂无匹配的爆款" : "本地爆款库还没有内容"),
          el("p", { class: "muted", style: { maxWidth: "520px", textAlign: "center", lineHeight: "1.65", margin: "4px 0 12px", fontSize: "13px" } },
            "全部爆款仅保存在本机。可通过浏览器「灵感捕手」一键收藏小红书、X、YouTube、抖音与公众号，也可粘贴视频号/公众号截图自动提取互动数据，或前往「信源扩展库」逛实时热榜直接收录。"
          ),
          el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap", justifyContent: "center" } },
            el("button", { type: "button", class: "btn btn-primary btn-sm", onClick: () => switchTab("sources") }, "去信源扩展库逛逛 →"),
            el("button", { type: "button", class: "btn btn-sm", onClick: () => openScreenshotImportModal() }, "截图导入（视频号/公众号）"),
            el("button", { type: "button", class: "btn btn-sm", onClick: () => openManualAddModal() }, "＋ 手动收录")
          )
        )
      );
      return;
    }

    const grid = el("div", { class: "vr-grid" });
    for (const it of state.items) {
      grid.appendChild(buildVaultCard(it));
    }
    bodyEl.appendChild(grid);
  }

  function buildVaultCard(it) {
    const pInfo = platformInfo(it.platform);
    const imgSrc = it.coverPath ? localImg(it.coverPath, 520) : (it.coverUrl ? viralCoverImg(it.coverUrl) : "");
    const countBadge = it.contentType === "video" && it.metrics?.durationSec
      ? fmtDuration(it.metrics.durationSec)
      : ((it.imagePaths?.length || it.metrics?.imageCount || 0) > 1
        ? `${Math.max(it.imagePaths?.length || 0, it.metrics?.imageCount || 0)} 图`
        : "");

    const mediaEl = imgSrc
      ? el("div", { class: "vr-card-media" },
          el("img", { src: imgSrc, alt: it.title || "", loading: "lazy" }),
          el("span", { class: `vr-plat-badge is-${pInfo.tone}` }, pInfo.short),
          countBadge ? el("span", { class: "vr-media-count" }, countBadge) : null,
          it.analysis?.hookFormula || it.analysis?.whyItWorked
            ? el("span", { class: "vr-analyzed-badge" }, "已拆解")
            : null
        )
      : el("div", { class: "vr-card-media vr-card-media-text" },
          el("span", { class: `vr-plat-badge is-${pInfo.tone}` }, pInfo.short),
          el("div", { class: "vr-text-cover" }, it.title || "未命名爆款"),
          it.analysis?.hookFormula || it.analysis?.whyItWorked
            ? el("span", { class: "vr-analyzed-badge" }, "已拆解")
            : null
        );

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

    const metrics = renderMetricChips(it.metrics);
    return el("article", {
      class: "vr-card",
      onClick: () => openVaultDetailModal(it),
    },
      mediaEl,
      el("div", { class: "vr-card-body" },
        el("div", { class: "vr-card-title-row" },
          el("h3", { class: "vr-card-title" }, it.title || "未命名爆款"),
          favStar
        ),
        it.summary ? el("p", { class: "vr-card-desc muted" }, it.summary) : null,
        el("div", { class: "vr-card-meta" },
          it.authorName ? el("span", { class: "vr-author" }, `@${it.authorName}`) : null,
          el("span", { class: "muted", style: { fontSize: "11.5px" } }, fmtDateShort(it.capturedAt))
        ),
        metrics.length ? el("div", { class: "vr-metrics-row" }, ...metrics) : null
      )
    );
  }

  async function openVaultDetailModal(initialItem) {
    let it = initialItem;
    const models = await ensureModels();
    const wrap = el("div", { class: "vr-detail col", style: { gap: "14px" } });

    function renderDetail() {
      clear(wrap);
      const pInfo = platformInfo(it.platform);
      const gallery = (it.imagePaths && it.imagePaths.length)
        ? it.imagePaths
        : (it.coverPath ? [it.coverPath] : []);

      if (gallery.length) {
        wrap.append(
          el("div", { class: "vr-detail-gallery" },
            ...gallery.map((p, idx) =>
              el("img", {
                src: localImg(p, 480),
                alt: `配图 ${idx + 1}`,
                title: "点击查看大图",
                onClick: () => showModal(`配图 ${idx + 1}`, el("img", { src: localImg(p), style: { maxWidth: "100%", maxHeight: "76vh", objectFit: "contain" } }), [
                  el("button", { type: "button", class: "btn", onClick: closeModal }, "关闭"),
                ], { stacked: true }),
              })
            )
          )
        );
      } else if (it.coverUrl) {
        wrap.append(
          el("div", { class: "vr-detail-gallery" },
            el("img", { src: viralCoverImg(it.coverUrl), alt: it.title || "" })
          )
        );
      }

      wrap.append(
        el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap", alignItems: "center", justifyContent: "space-between" } },
          el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } },
            el("span", { class: `vr-plat-badge is-${pInfo.tone}`, style: { position: "static" } }, pInfo.label),
            it.authorName ? el("span", { class: "vr-metric-chip" }, `@${it.authorName}`) : null,
            el("span", { class: "muted", style: { fontSize: "12px" } }, `快照于 ${fmtDateShort(it.capturedAt)}`)
          ),
          el("div", { class: "row", style: { gap: "6px" } },
            it.sourceUrl
              ? el("button", { type: "button", class: "btn btn-sm", onClick: () => openURL(it.sourceUrl) }, "查看原帖 ↗")
              : null,
            el("button", {
              type: "button",
              class: "btn btn-sm",
              style: { color: "var(--danger, #b91c1c)" },
              onClick: async () => {
                if (!confirm("确定从本地爆款库删除这条记录吗？")) return;
                await api("DELETE", `/api/viral/${encodeURIComponent(it.id)}`);
                closeModal();
                toast("已删除");
                await loadVault();
                renderBody();
              },
            }, "删除")
          )
        )
      );

      const m = it.metrics || {};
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
      wrap.append(
        el("div", { class: "vr-metrics-editor" },
          ...numFields.map((f) => f.el),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: async () => {
              const nextMetrics = { ...m };
              for (const f of numFields) nextMetrics[f.key] = Math.max(0, Number(f.inp.value || 0));
              try {
                const res = await api("PATCH", `/api/viral/${encodeURIComponent(it.id)}`, { metrics: nextMetrics });
                it = res.item;
                toast("互动数据已更新");
                await loadVault();
                renderBody();
              } catch (err) { toast(err.message); }
            },
          }, "保存数据")
        )
      );

      const descText = it.rawText || it.summary || "";
      if (descText) {
        wrap.append(
          el("div", { class: "vr-box" },
            el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", marginBottom: "6px" } },
              el("strong", { style: { fontSize: "13px" } }, "简介 / 正文记录"),
              el("button", { type: "button", class: "btn-link", style: { fontSize: "12px" }, onClick: async () => toast(await copyText(descText) ? "已复制" : "复制失败") }, "复制文本")
            ),
            el("p", { class: "vr-pre-text" }, descText)
          )
        );
      }

      const notesIn = el("textarea", {
        class: "input",
        rows: 2,
        placeholder: "记录你的拆解心得、想借用的角度或准备替换的新主题…",
      });
      notesIn.value = it.notes || "";
      wrap.append(
        el("div", { class: "col", style: { gap: "6px" } },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
            el("strong", { style: { fontSize: "13px" } }, "个人备注"),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: async () => {
                const res = await api("PATCH", `/api/viral/${encodeURIComponent(it.id)}`, { notes: notesIn.value });
                it = res.item;
                toast("备注已保存");
                await loadVault();
                renderBody();
              },
            }, "保存备注")
          ),
          notesIn
        )
      );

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
            const res = await api("POST", `/api/viral/${encodeURIComponent(it.id)}/analyze`, { modelRef: picker.value });
            it = res.item;
            toast("✓ 已完成 AI 爆款基因拆解");
            await loadVault();
            renderBody();
            renderDetail();
          } catch (err) {
            toast(err?.message || "拆解失败");
            analyzeBtn.disabled = false;
            analyzeBtn.textContent = "AI 拆解爆款基因";
          }
        },
      }, it.analysis?.hookFormula ? "重新 AI 拆解" : "AI 拆解爆款基因");

      const a = it.analysis;
      wrap.append(
        el("div", { class: "vr-analysis-card col", style: { gap: "10px" } },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", flexWrap: "wrap", gap: "8px" } },
            el("strong", { style: { fontSize: "13.5px" } }, "AI 爆款基因拆解"),
            el("div", { class: "row", style: { gap: "6px", alignItems: "center" } }, picker.el, analyzeBtn)
          ),
          a && (a.hookFormula || a.whyItWorked || a.visualStyleNotes || a.remixPages?.length)
            ? el("div", { class: "col", style: { gap: "8px" } },
                a.hookFormula ? el("div", { class: "vr-analysis-item" }, el("strong", null, "钩子 / 标题公式："), el("span", null, a.hookFormula)) : null,
                a.whyItWorked ? el("div", { class: "vr-analysis-item" }, el("strong", null, "为什么爆："), el("span", null, a.whyItWorked)) : null,
                a.structure?.length
                  ? el("div", { class: "vr-analysis-item" },
                      el("strong", null, "内容骨架："),
                      el("ol", { style: { margin: "4px 0 0", paddingLeft: "18px" } }, ...a.structure.map((s) => el("li", null, s)))
                    )
                  : null,
                a.visualStyleNotes ? el("div", { class: "vr-analysis-item" }, el("strong", null, "封面与视觉要点："), el("span", null, a.visualStyleNotes)) : null,
                a.recommendedStyles?.length
                  ? el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } },
                      el("strong", { style: { fontSize: "12.5px" } }, "推荐画风方向："),
                      ...a.recommendedStyles.map((st) => el("span", { class: "badge" }, st))
                    )
                  : null,
                a.titleTemplates?.length
                  ? el("div", { class: "vr-analysis-item" },
                      el("strong", null, "可套用标题模板："),
                      el("ul", { style: { margin: "4px 0 0", paddingLeft: "18px" } }, ...a.titleTemplates.map((t) => el("li", null, t)))
                    )
                  : null,
                a.remixPages?.length
                  ? el("details", null,
                      el("summary", { style: { cursor: "pointer", fontSize: "12.5px" } }, `已保存的复刻分镜描述（${a.remixPages.length} 页）`),
                      el("ul", { style: { margin: "6px 0 0", paddingLeft: "18px", fontSize: "12.5px" } }, ...a.remixPages.map((p) => el("li", null, p)))
                    )
                  : null
              )
            : el("p", { class: "muted", style: { margin: 0, fontSize: "12.5px" } }, "点击「AI 拆解爆款基因」，自动提炼标题公式、传播归因、内容骨架与封面画风建议。")
        )
      );

      wrap.append(
        el("div", { class: "vr-transfer-bar row", style: { gap: "8px", flexWrap: "wrap", justifyContent: "flex-end" } },
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: async () => {
              await copyText(buildArticlePromptFromViral(it));
              void api("POST", "/api/viral/track-convert", { target: "article", platform: it.platform }).catch(() => {});
              closeModal();
              ctx.go("article");
              toast("已复制爆款结构参考并进入「文章」工作台，粘贴给 AI 助手即可借结构写新题");
            },
          }, "借结构写文章"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => {
              void api("POST", "/api/viral/track-convert", { target: "studio", platform: it.platform }).catch(() => {});
              closeModal();
              ctx.go("create", { theme: it.title || it.summary || "" });
              toast("已带入主题到生图工作台");
            },
          }, "试跑封面画风"),
          el("button", {
            type: "button",
            class: "btn btn-primary btn-sm",
            onClick: async () => {
              try {
                await api("POST", `/api/viral/${encodeURIComponent(it.id)}/open-remix`, {});
                closeModal();
                const taken = await api("POST", "/api/remix/take", {});
                ctx.go("remix", { note: taken?.note || {} });
              } catch (err) { toast(err?.message || "打开复刻页失败"); }
            },
          }, "✦ 灵感复刻")
        )
      );
    }

    renderDetail();
    showModal(it.title || "爆款详情", wrap, [el("button", { type: "button", class: "btn", onClick: closeModal }, "关闭")], {
      className: "modal-viral-detail",
    });
  }

  function buildArticlePromptFromViral(it) {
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
    lines.push("\n请借鉴上述爆款结构和节奏（严禁抄袭原文），帮我围绕【我的新主题】写一篇原创文章。");
    return lines.join("\n");
  }

  // ==================== TAB 2: 信源扩展库（对齐「提示词扩展库」结构） ====================

  async function runActiveSource(forceFresh = false) {
    const src = state.sources.find((s) => s.id === state.activeSourceId);
    if (!src) return;
    if (src.driver === "command" && src.needsTrust) {
      openTrustCommandModal(src);
      return;
    }
    state.feedLoading = true;
    state.feedError = "";
    state.showTranslated = false;
    state.briefZh = "";
    state.feedProgress = src.driver === "command" ? "正在启动本地扩展脚本…" : `正在拉取「${src.name}」…`;
    renderBody();
    try {
      const inputs = {};
      for (const f of src.inputs || []) {
        const cur = state.searchInputs[`${src.id}:${f.key}`];
        if (cur !== undefined) inputs[f.key] = cur;
        else if (f.default !== undefined) inputs[f.key] = f.default;
      }
      const [res] = await Promise.all([
        api("POST", `/api/viral/sources/${encodeURIComponent(src.id)}/run`, {
          inputs,
          query: String(inputs.query || state.searchInputs[`${src.id}:__q`] || "").trim(),
          forceFresh,
          limit: 80,
        }),
        ensureModels(),
      ]);
      state.feedResult = res;
      state.activeFeedCategory = "";
    } catch (err) {
      state.feedError = err?.message || "拉取失败";
    } finally {
      state.feedLoading = false;
      state.feedProgress = "";
      if (state.tab === "sources") renderBody();
    }
  }

  function feedItemKey(fi, idx) {
    return String(fi.canonicalKey || fi.id || fi.sourceUrl || `${state.activeSourceId}:${fi.title || idx}`);
  }

  async function translateCurrentFeed() {
    if (state.translatingFeed || !state.feedResult) return;
    if (state.showTranslated) {
      state.showTranslated = false;
      renderBody();
      return;
    }
    let items = state.feedResult.items || [];
    if (state.activeFeedCategory) {
      items = items.filter((x) => x.category === state.activeFeedCategory);
    }
    const payloadItems = [];
    items.slice(0, 40).forEach((fi, idx) => {
      const k = feedItemKey(fi, idx);
      if (state.translations[k]) return;
      if (!needsChineseTranslate(`${fi.title || ""} ${fi.summary || ""}`)) return;
      payloadItems.push({ key: k, title: fi.title || "", summary: (fi.summary || "").slice(0, 260) });
    });
    const briefNeeds = Boolean(state.feedResult.brief && !state.briefZh && needsChineseTranslate(state.feedResult.brief));
    if (!payloadItems.length && !briefNeeds) {
      const anyTranslated = items.some((fi, idx) => Boolean(state.translations[feedItemKey(fi, idx)])) || Boolean(state.briefZh);
      if (anyTranslated) {
        state.showTranslated = true;
        renderBody();
      } else {
        toast("当前内容已经是中文，无需翻译");
      }
      return;
    }
    state.translatingFeed = true;
    renderBody();
    try {
      const ref = state.translateModelRef || state.models?.defaultTextModel || "site:auto";
      const res = await api("POST", "/api/viral/translate", {
        modelRef: ref === "site:auto" ? "site:text" : ref,
        brief: briefNeeds ? state.feedResult.brief : "",
        items: payloadItems,
      });
      if (res?.translations && typeof res.translations === "object") {
        Object.assign(state.translations, res.translations);
      }
      if (res?.briefZh) state.briefZh = res.briefZh;
      state.showTranslated = true;
      toast(`✓ 已翻译 ${Object.keys(res?.translations || {}).length} 条内容`);
    } catch (err) {
      toast(err?.message || "翻译失败，可切换模型重试");
    } finally {
      state.translatingFeed = false;
      if (state.tab === "sources") renderBody();
    }
  }

  function renderSourcesLibraryTab() {
    const enabledSources = state.sources.filter((s) => s.enabled);

    if (!enabledSources.length) {
      bodyEl.append(
        el("div", { class: "vr-empty card" },
          el("strong", { style: { fontSize: "15.5px" } }, "还没有已启用的扩展信源"),
          el("p", { class: "muted", style: { maxWidth: "480px", textAlign: "center", lineHeight: "1.65", margin: "4px 0 12px", fontSize: "13px" } },
            "点击「＋ 扩展信源」一键安装官方预置的热榜、RSS 与话题深挖信源，或接入你自己适配的自定义信源。"
          ),
          el("button", { type: "button", class: "btn btn-primary btn-sm", onClick: () => openSourceMarketModal() }, "＋ 扩展信源")
        )
      );
      return;
    }

    if (!state.activeSourceId || !enabledSources.some((s) => s.id === state.activeSourceId)) {
      state.activeSourceId = enabledSources[0].id;
    }
    const activeSrc = enabledSources.find((s) => s.id === state.activeSourceId);

    // Row 1: Installed source switcher pills + search + refresh + "＋ 扩展信源" (matching prompt-packs.js)
    const sourcePills = el("div", { class: "pp-pack-pills", role: "tablist", "aria-label": "切换爆款信源" },
      ...enabledSources.map((s) => {
        const isAct = s.id === activeSrc.id;
        return el("button", {
          type: "button",
          role: "tab",
          class: "pp-pack-pill" + (isAct ? " is-active" : ""),
          "aria-selected": String(isAct),
          title: s.description || s.name,
          onClick: () => {
            if (state.activeSourceId === s.id) return;
            state.activeSourceId = s.id;
            state.activeFeedCategory = "";
            state.feedResult = null;
            state.feedError = "";
            state.showTranslated = false;
            state.briefZh = "";
            const hasDefaultSearch = s.mode === "search" && (s.inputs || []).some((f) => f.default);
            if (s.mode !== "search" || hasDefaultSearch) void runActiveSource(false);
            else renderBody();
          },
        }, s.name, s.mode === "search" ? el("span", { class: "pp-pill-cnt" }, "搜索") : null);
      })
    );

    const qField = (activeSrc.inputs || []).find((f) => f.type === "text");
    const qKey = qField ? `${activeSrc.id}:${qField.key}` : `${activeSrc.id}:__q`;
    const curQVal = state.searchInputs[qKey] !== undefined ? state.searchInputs[qKey] : (qField?.default ?? "");
    const searchIn = el("input", {
      type: "search",
      class: "input pp-search-input",
      placeholder: qField?.placeholder || `在「${activeSrc.name}」中筛选关键词…`,
      value: String(curQVal || ""),
      onInput: (e) => { state.searchInputs[qKey] = e.target.value; },
      onKeydown: (e) => {
        if (e.key === "Enter") void runActiveSource(activeSrc.mode === "search");
      },
    });

    const refreshBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      disabled: state.feedLoading,
      onClick: () => runActiveSource(true),
    }, state.feedLoading ? "拉取中…" : (activeSrc.mode === "search" ? "检索" : "↻ 刷新"));

    const marketBtn = el("button", {
      type: "button",
      class: "btn btn-sm pp-market-btn",
      onClick: () => openSourceMarketModal(),
    }, "＋ 扩展信源");

    const hasForeignItems = (state.feedResult?.items || []).some((fi) => needsChineseTranslate(`${fi.title || ""} ${fi.summary || ""}`))
      || Boolean(state.feedResult?.brief && needsChineseTranslate(state.feedResult.brief));

    const transPicker = createTextModelPicker(
      state.models || {},
      state.translateModelRef || state.models?.defaultTextModel || "site:auto",
      "text",
      (ref) => {
        state.translateModelRef = ref;
        saveTransModel(ref);
      },
      { ariaLabel: "翻译模型", className: "hm-trigger-sm" }
    );
    const transBtn = el("button", {
      type: "button",
      class: "btn btn-sm" + (state.showTranslated ? " btn-primary" : ""),
      disabled: state.translatingFeed || state.feedLoading || !state.feedResult,
      title: "使用所选文本模型一键将外文标题与摘要翻译为简体中文",
      onClick: () => translateCurrentFeed(),
    }, state.translatingFeed ? "翻译中…" : (state.showTranslated ? "查看原文" : "一键译中文"));

    const topShell = el("div", { class: "pp-toolbar-shell col", style: { marginBottom: "14px" } },
      el("div", { class: "pp-toolbar-row1" },
        sourcePills,
        el("div", { class: "pp-toolbar-right" },
          searchIn,
          refreshBtn,
          marketBtn
        )
      ),
      state.feedResult && (hasForeignItems || state.showTranslated)
        ? el("div", { class: "row vr-translate-bar", style: { justifyContent: "space-between", alignItems: "center", flexWrap: "wrap", gap: "8px" } },
            el("span", { class: "muted", style: { fontSize: "12px" } },
              state.showTranslated ? "已切换为中文译文视图（点击「查看原文」可随时切回）" : "检测到外文条目，可一键批量翻译为简体中文"
            ),
            el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
              el("span", { class: "muted", style: { fontSize: "12px" } }, "翻译模型"),
              transPicker.el,
              transBtn
            )
          )
        : null
    );

    // Row 2: Search presets / extra declared inputs / category filter chips
    const row2 = el("div", { class: "pp-filter-pills" });
    if (activeSrc.mode === "search") {
      const chips = SEARCH_PRESET_CHIPS[activeSrc.id] || SEARCH_PRESET_CHIPS.default;
      const targetKey = qField ? `${activeSrc.id}:${qField.key}` : `${activeSrc.id}:__q`;
      row2.append(el("span", { class: "muted", style: { fontSize: "12px", padding: "3px 4px" } }, "示例词："));
      for (const kw of chips) {
        row2.append(
          el("button", {
            type: "button",
            class: "pp-filter-chip" + (String(state.searchInputs[targetKey] ?? qField?.default ?? "") === kw ? " is-active" : ""),
            onClick: () => {
              state.searchInputs[targetKey] = kw;
              void runActiveSource(true);
            },
          }, kw)
        );
      }
      // Extra select / multiselect inputs declared by command/http-json sources
      for (const f of activeSrc.inputs || []) {
        if (f.type === "text") continue;
        const fk = `${activeSrc.id}:${f.key}`;
        const fVal = state.searchInputs[fk] !== undefined ? state.searchInputs[fk] : (f.default ?? "");
        if (f.type === "select" && Array.isArray(f.options)) {
          const sel = el("select", {
            class: "input vr-inline-sel",
            onChange: (e) => { state.searchInputs[fk] = e.target.value; },
          }, ...f.options.map((opt) => el("option", { value: opt, selected: String(fVal) === String(opt) }, `${f.label}: ${opt}`)));
          row2.append(sel);
        }
      }
    } else if (state.feedResult?.items?.length) {
      const cats = [...new Set(state.feedResult.items.map((x) => x.category).filter(Boolean))].slice(0, 12);
      if (cats.length > 1) {
        row2.append(
          el("button", {
            type: "button",
            class: "pp-filter-chip" + (!state.activeFeedCategory ? " is-active" : ""),
            onClick: () => { state.activeFeedCategory = ""; renderBody(); },
          }, `全部 (${state.feedResult.items.length})`)
        );
        for (const c of cats) {
          row2.append(
            el("button", {
              type: "button",
              class: "pp-filter-chip" + (state.activeFeedCategory === c ? " is-active" : ""),
              onClick: () => { state.activeFeedCategory = c; renderBody(); },
            }, c)
          );
        }
      }
    }
    if (row2.childNodes.length) {
      topShell.appendChild(row2);
    }
    if (state.feedLoading) {
      topShell.appendChild(el("div", { class: "muted", dataset: { role: "vr-feed-progress" }, style: { fontSize: "12px", padding: "2px 2px 0" } }, state.feedProgress || "正在拉取…"));
    }
    if (state.feedError) {
      topShell.appendChild(el("div", { class: "works-dir-warn", style: { marginTop: "4px" } }, `⚠ ${state.feedError}`));
    }
    bodyEl.appendChild(topShell);

    if (!state.feedResult) {
      if (!state.feedLoading) {
        bodyEl.append(el("div", { class: "muted", style: { padding: "32px", textAlign: "center", fontSize: "13px" } },
          activeSrc.mode === "search" ? "点选上方示例词或输入关键词后点击「检索」。" : "点击右上角「↻ 刷新」拉取最新条目。"
        ));
      }
      return;
    }

    if (state.feedResult.warning) {
      bodyEl.append(el("div", { class: "works-dir-warn", style: { marginBottom: "12px" } }, state.feedResult.warning));
    }

    if (state.feedResult.brief) {
      const briefText = (state.showTranslated && state.briefZh) ? state.briefZh : state.feedResult.brief;
      bodyEl.append(
        el("div", { class: "card vr-brief-card col", style: { gap: "8px", marginBottom: "14px" } },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", flexWrap: "wrap", gap: "8px" } },
            el("strong", null, state.showTranslated && state.briefZh ? "综合研报简报（中文译文）" : "综合研报简报"),
            el("div", { class: "row", style: { gap: "6px" } },
              el("button", { type: "button", class: "btn btn-sm", onClick: async () => toast(await copyText(briefText) ? "已复制简报" : "复制失败") }, "复制简报"),
              el("button", {
                type: "button",
                class: "btn btn-primary btn-sm",
                onClick: async () => {
                  await copyText(briefText);
                  void api("POST", "/api/viral/track-convert", { target: "article", platform: activeSrc.driver }).catch(() => {});
                  ctx.go("article");
                  toast("已复制研报简报并进入「文章」工作台");
                },
              }, "转文章初稿")
            )
          ),
          el("pre", { class: "vr-brief-pre" }, briefText)
        )
      );
    }

    let items = state.feedResult.items || [];
    if (state.activeFeedCategory) {
      items = items.filter((x) => x.category === state.activeFeedCategory);
    }
    if (!items.length) {
      bodyEl.append(el("div", { class: "muted", style: { padding: "28px", textAlign: "center", fontSize: "13px" } }, "暂无匹配条目。"));
      return;
    }

    const list = el("div", { class: "vr-feed-list" });
    items.forEach((fi, idx) => {
      const pInfo = platformInfo(fi.platform);
      const tr = state.showTranslated ? state.translations[feedItemKey(fi, idx)] : null;
      const dispTitle = tr?.titleZh || fi.title || "未命名条目";
      const dispSummary = tr?.summaryZh || fi.summary || "";
      const collectBtn = el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: async () => {
          collectBtn.disabled = true;
          collectBtn.textContent = "收录中…";
          try {
            await api("POST", "/api/viral", {
              platform: fi.platform,
              contentType: fi.contentType,
              canonicalKey: fi.canonicalKey,
              title: dispTitle,
              summary: dispSummary,
              rawText: tr ? `${fi.title || ""}\n\n${fi.summary || ""}`.trim() : (fi.summary || ""),
              sourceUrl: fi.sourceUrl,
              authorName: fi.authorName,
              authorHandle: fi.authorHandle,
              coverUrl: fi.coverUrl,
              publishedAt: fi.publishedAt,
              category: fi.category,
              tags: fi.tags,
              metrics: fi.metrics,
              ingestMode: "extension",
              sourceExtId: activeSrc.id,
            });
            collectBtn.textContent = "✓ 已收录";
            toast(`✓ 已收入我的爆款库：${dispTitle}`);
            await loadVault();
          } catch (err) {
            toast(err?.message || "收录失败");
            collectBtn.disabled = false;
            collectBtn.textContent = "收入爆款库";
          }
        },
      }, "收入爆款库");

      list.append(
        el("div", { class: "card vr-feed-item" },
          fi.coverUrl
            ? el("img", {
                class: "vr-feed-thumb",
                src: viralCoverImg(fi.coverUrl),
                alt: "",
                loading: "lazy",
                onError: (ev) => { ev.currentTarget.style.display = "none"; },
              })
            : el("div", { class: "vr-feed-rank" }, String(fi.metrics?.rank || (idx + 1))),
          el("div", { class: "vr-feed-main col", style: { gap: "5px", flex: "1", minWidth: 0 } },
            el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
              fi.category ? el("span", { class: "vr-metric-chip" }, fi.category) : el("span", { class: `vr-plat-badge is-${pInfo.tone}`, style: { position: "static" } }, pInfo.short),
              tr ? el("span", { class: "storage-status-pill is-ok" }, "已译") : null,
              fi.authorName ? el("span", { class: "muted", style: { fontSize: "12px" } }, `@${fi.authorName}`) : null,
              fi.metrics?.durationSec ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, fmtDuration(fi.metrics.durationSec)) : null,
              fi.publishedAt ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, fmtDateShort(fi.publishedAt)) : null
            ),
            el("strong", {
              class: "vr-feed-title",
              title: tr && fi.title ? `原文：${fi.title}` : undefined,
              style: { cursor: fi.sourceUrl ? "pointer" : "default" },
              onClick: () => { if (fi.sourceUrl) openURL(fi.sourceUrl); },
            }, dispTitle),
            dispSummary ? el("p", { class: "muted vr-feed-summary" }, dispSummary) : null,
            el("div", { class: "vr-metrics-row" }, ...renderMetricChips(fi.metrics))
          ),
          el("div", { class: "col", style: { gap: "6px", alignItems: "flex-end", flexShrink: 0 } },
            collectBtn,
            fi.sourceUrl
              ? el("button", { type: "button", class: "btn-link", style: { fontSize: "12px" }, onClick: () => openURL(fi.sourceUrl) }, "原链接 ↗")
              : null
          )
        )
      );
    });
    bodyEl.appendChild(list);
  }

  // ==================== UNIFIED「＋ 扩展信源」MARKET & MANAGEMENT MODAL ====================

  async function openSourceMarketModal() {
    const host = el("div", { class: "col", style: { gap: "12px" } },
      el("p", { class: "muted", style: { margin: 0 } }, "正在加载信源扩展市场…")
    );
    showModal("信源扩展市场与管理", host, [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "关闭"),
    ], { className: "modal-wide" });

    let marketData = null;
    let modalTab = "market"; // market | installed
    let panelMode = ""; // "" | "rss" | "http-json" | "push" | "add-market"
    let busyId = "";

    const zipIn = el("input", {
      type: "file",
      accept: ".zip",
      hidden: true,
      onChange: async () => {
        const f = zipIn.files?.[0];
        zipIn.value = "";
        if (!f) return;
        try {
          const dataUrl = await readFileAsDataURL(f);
          const res = await api("POST", "/api/viral/sources/import-zip", { zipBase64: dataUrl });
          toast(`✓ 已导入扩展：${res?.source?.name || ""}`);
          await refreshAll();
        } catch (err) { toast(err?.message || "导入 ZIP 失败"); }
      },
    });

    async function refreshAll() {
      const [mRes] = await Promise.all([
        api("GET", "/api/viral/markets").catch(() => ({ markets: [], installed: {} })),
        loadSources(),
      ]);
      marketData = mRes;
      if (host.isConnected) paint();
      if (state.tab === "sources") renderBody();
    }

    function paintInlinePanel() {
      if (!panelMode) return null;

      if (panelMode === "rss") {
        const nameIn = el("input", { class: "input", placeholder: "信源名称，如：海外 AI 官博" });
        const urlsIn = el("textarea", { class: "input", rows: 3, placeholder: "每行一个 RSS / Atom / JSON Feed 地址" });
        const catIn = el("input", { class: "input", placeholder: "默认分类（可选）" });
        const directChk = el("input", { type: "checkbox" });
        nameIn.value = RSS_EXAMPLES[0].name;
        urlsIn.value = RSS_EXAMPLES[0].urls;
        catIn.value = RSS_EXAMPLES[0].category;
        return el("div", { class: "vr-box col", style: { gap: "8px" } },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", flexWrap: "wrap", gap: "6px" } },
            el("strong", { style: { fontSize: "13px" } }, "新建 RSS / Atom 订阅"),
            el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } },
              el("span", { class: "muted", style: { fontSize: "11.5px" } }, "示例："),
              ...RSS_EXAMPLES.map((ex) => el("button", {
                type: "button",
                class: "vr-sample-chip",
                onClick: () => { nameIn.value = ex.name; urlsIn.value = ex.urls; catIn.value = ex.category; directChk.checked = ex.direct; },
              }, ex.label))
            )
          ),
          el("div", { class: "row", style: { gap: "8px" } }, nameIn, catIn),
          urlsIn,
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
            el("label", { class: "row muted", style: { gap: "5px", fontSize: "12px" } }, directChk, "国内直连源（不走代理）"),
            el("button", {
              type: "button",
              class: "btn btn-primary btn-sm",
              onClick: async () => {
                const urls = urlsIn.value.split(/\r?\n/).map((s) => s.trim()).filter(Boolean);
                if (!nameIn.value.trim() || !urls.length) return toast("请填写名称和 RSS 地址");
                try {
                  const res = await api("POST", "/api/viral/sources", {
                    name: nameIn.value.trim(),
                    driver: "rss",
                    mode: "feed",
                    enabled: true,
                    cacheMinutes: 30,
                    config: { direct: directChk.checked, feeds: urls.map((u) => ({ url: u, category: catIn.value.trim() })) },
                  });
                  panelMode = "";
                  toast(`✓ 已添加「${res?.source?.name || nameIn.value.trim()}」`);
                  await refreshAll();
                } catch (err) { toast(err?.message || "创建失败"); }
              },
            }, "保存并启用")
          )
        );
      }

      if (panelMode === "http-json") {
        const nameIn = el("input", { class: "input", placeholder: "信源名称" });
        const cfgIn = el("textarea", { class: "input mono", rows: 8, style: { fontSize: "11.5px" } });
        nameIn.value = HTTPJSON_EXAMPLES[0].name;
        cfgIn.value = JSON.stringify(HTTPJSON_EXAMPLES[0].cfg, null, 2);
        return el("div", { class: "vr-box col", style: { gap: "8px" } },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", flexWrap: "wrap", gap: "6px" } },
            el("strong", { style: { fontSize: "13px" } }, "新建 HTTP-JSON 声明式映射（免写代码）"),
            el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } },
              el("span", { class: "muted", style: { fontSize: "11.5px" } }, "可运行示例："),
              ...HTTPJSON_EXAMPLES.map((ex) => el("button", {
                type: "button",
                class: "vr-sample-chip",
                onClick: () => { nameIn.value = ex.name; cfgIn.value = JSON.stringify(ex.cfg, null, 2); },
              }, ex.label))
            )
          ),
          nameIn,
          cfgIn,
          el("div", { class: "row", style: { justifyContent: "flex-end" } },
            el("button", {
              type: "button",
              class: "btn btn-primary btn-sm",
              onClick: async () => {
                if (!nameIn.value.trim()) return toast("请填写名称");
                let parsed;
                try { parsed = JSON.parse(cfgIn.value); } catch { return toast("JSON 格式有误"); }
                try {
                  await api("POST", "/api/viral/sources", {
                    name: nameIn.value.trim(),
                    driver: "http-json",
                    mode: "feed",
                    enabled: true,
                    cacheMinutes: 15,
                    config: parsed,
                  });
                  panelMode = "";
                  toast("✓ 已创建 HTTP-JSON 信源");
                  await refreshAll();
                } catch (err) { toast(err?.message || "创建失败"); }
              },
            }, "保存并启用")
          )
        );
      }

      if (panelMode === "push") {
        const idIn = el("input", { class: "input", placeholder: "信源 ID（如 my-scraper）" });
        const nameIn = el("input", { class: "input", placeholder: "显示名称（如：外部定时推送）" });
        return el("div", { class: "vr-box col", style: { gap: "8px" } },
          el("strong", { style: { fontSize: "13px" } }, "新建外部推送口（供脚本 / Agent / n8n 主动推送）"),
          el("div", { class: "row", style: { gap: "8px" } }, idIn, nameIn, el("button", {
            type: "button",
            class: "btn btn-primary btn-sm",
            onClick: async () => {
              if (!nameIn.value.trim()) return toast("请填写名称");
              try {
                await api("POST", "/api/viral/sources", {
                  id: idIn.value.trim(),
                  name: nameIn.value.trim(),
                  driver: "push",
                  mode: "push",
                  enabled: true,
                });
                panelMode = "";
                modalTab = "installed";
                toast("✓ 已创建推送接入点");
                await refreshAll();
              } catch (err) { toast(err?.message || "创建失败"); }
            },
          }, "创建"))
        );
      }

      if (panelMode === "add-market") {
        const nameIn = el("input", { class: "input", placeholder: "市场名称（如：我的自建爆款源）" });
        const urlIn = el("input", { class: "input", placeholder: "Format 1 index.json 地址（GitHub / Gitee Raw）" });
        return el("div", { class: "vr-box col", style: { gap: "8px" } },
          el("strong", { style: { fontSize: "13px" } }, "订阅自定义信源市场索引"),
          el("div", { class: "row", style: { gap: "8px" } }, nameIn, urlIn, el("button", {
            type: "button",
            class: "btn btn-primary btn-sm",
            onClick: async () => {
              if (!urlIn.value.trim()) return toast("请填写 index.json 地址");
              try {
                await api("POST", "/api/viral/markets", { name: nameIn.value.trim(), url: urlIn.value.trim() });
                panelMode = "";
                toast("✓ 已订阅市场源");
                await refreshAll();
              } catch (err) { toast(err?.message || "订阅失败"); }
            },
          }, "订阅"))
        );
      }
      return null;
    }

    function paint() {
      if (!host.isConnected) return;
      clear(host);
      host.appendChild(zipIn);

      // Top bar inside modal: Market/Installed tabs + quick creation/import buttons
      const innerTabs = el("div", { class: "tabs" },
        el("button", {
          type: "button",
          class: "tab" + (modalTab === "market" ? " active" : ""),
          onClick: () => { modalTab = "market"; paint(); },
        }, "官方与市场信源"),
        el("button", {
          type: "button",
          class: "tab" + (modalTab === "installed" ? " active" : ""),
          onClick: () => { modalTab = "installed"; paint(); },
        }, "已安装管理", state.sources.length ? el("span", { class: "pp-tab-cnt" }, String(state.sources.length)) : null)
      );

      const togglePanel = (mode) => { panelMode = panelMode === mode ? "" : mode; paint(); };
      const topActions = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } },
        el("button", { type: "button", class: "btn btn-sm" + (panelMode === "rss" ? " btn-primary" : ""), onClick: () => togglePanel("rss") }, "＋ RSS"),
        el("button", { type: "button", class: "btn btn-sm" + (panelMode === "http-json" ? " btn-primary" : ""), onClick: () => togglePanel("http-json") }, "＋ JSON 映射"),
        el("button", { type: "button", class: "btn btn-sm" + (panelMode === "push" ? " btn-primary" : ""), onClick: () => togglePanel("push") }, "＋ 推送口"),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: async () => {
            try {
              const res = await api("POST", "/api/viral/sources/import-dir", {});
              if (res?.canceled) return;
              modalTab = "installed";
              toast(`✓ 已导入本地扩展：${res?.source?.name || ""}`);
              await refreshAll();
            } catch (err) { toast(err?.message || "导入失败"); }
          },
        }, "导入目录"),
        el("button", { type: "button", class: "btn btn-sm", onClick: () => zipIn.click() }, "导入 ZIP"),
        el("button", { type: "button", class: "btn btn-sm" + (panelMode === "add-market" ? " btn-primary" : ""), onClick: () => togglePanel("add-market") }, "订阅市场")
      );

      host.append(
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", flexWrap: "wrap", gap: "10px" } },
          innerTabs,
          topActions
        ),
        paintInlinePanel()
      );

      if (modalTab === "market") {
        const markets = marketData?.markets || [];
        const installedMap = marketData?.installed || {};
        // Subscribed market badges
        const srcBadges = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } });
        for (const m of markets) {
          srcBadges.append(
            el("span", { class: "badge" + (m.official ? " badge-accent" : "") },
              m.title || m.source.name,
              ` · ${(m.entries || []).length}`,
              !m.official
                ? el("button", {
                    type: "button",
                    class: "gal-chip-x",
                    "aria-label": `移除市场 ${m.source.name}`,
                    onClick: async () => {
                      await api("DELETE", `/api/viral/markets/${encodeURIComponent(m.source.id)}`);
                      toast("已移除市场订阅");
                      await refreshAll();
                    },
                  }, "×")
                : null
            )
          );
        }
        if (marketData?.repoUrl) {
          srcBadges.append(
            el("button", { type: "button", class: "btn-link", style: { fontSize: "12px" }, onClick: () => openURL(marketData.repoUrl) }, "官方仓库 ↗")
          );
        }
        host.append(srcBadges);

        const grid = el("div", { class: "vr-market-grid" });
        for (const m of markets) {
          if (m.error) host.append(el("div", { class: "works-dir-warn" }, `${m.source.name}：${m.error}`));
          for (const entry of m.entries || []) {
            const isInst = Boolean(installedMap[entry.id]);
            const isBusy = busyId === entry.id;
            grid.append(
              el("div", { class: "card vr-market-card" },
                el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "flex-start", gap: "8px" } },
                  el("div", { class: "col", style: { gap: "4px" } },
                    el("strong", { style: { fontSize: "13.5px" } }, entry.name),
                    el("div", { class: "row", style: { gap: "5px", flexWrap: "wrap" } },
                      el("span", { class: "vr-metric-chip" }, DRIVER_LABELS[entry.driver] || entry.driver),
                      entry.mode === "search" ? el("span", { class: "vr-metric-chip" }, "关键词检索") : null
                    )
                  ),
                  el("div", { class: "row", style: { gap: "6px" } },
                    isInst
                      ? el("button", {
                          type: "button",
                          class: "btn btn-sm",
                          onClick: () => {
                            state.activeSourceId = entry.id;
                            state.feedResult = null;
                            closeModal();
                            switchTab("sources");
                            void runActiveSource(false);
                          },
                        }, "浏览")
                      : null,
                    el("button", {
                      type: "button",
                      class: isInst ? "btn btn-sm" : "btn btn-primary btn-sm",
                      disabled: isBusy,
                      onClick: async () => {
                        busyId = entry.id;
                        paint();
                        try {
                          await api("POST", "/api/viral/markets/install", entry);
                          toast(`✓ 已${isInst ? "更新" : "安装"}「${entry.name}」`);
                          await refreshAll();
                        } catch (err) { toast(err?.message || "安装失败"); }
                        finally { busyId = ""; if (host.isConnected) paint(); }
                      },
                    }, isBusy ? "安装中…" : (isInst ? "更新" : "安装"))
                  )
                ),
                entry.description ? el("p", { class: "muted", style: { margin: "2px 0 0", fontSize: "12px", lineHeight: "1.55" } }, entry.description) : null
              )
            );
          }
        }
        host.append(grid);
        return;
      }

      // Modal Tab 2: Installed sources management
      if (state.sourcesDir) {
        host.append(
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
            el("span", { class: "muted", style: { fontSize: "12px" } }, "可自由开关、试抓、配置本地脚本授权与密钥（支持参考 docs/viral-source-dev.md 自定义适配）"),
            el("button", { type: "button", class: "btn btn-sm", onClick: () => api("POST", "/api/open", { path: state.sourcesDir }).catch((e) => toast(e.message)) }, "打开本地目录")
          )
        );
      }
      if (!state.sources.length) {
        host.append(el("p", { class: "muted", style: { textAlign: "center", padding: "20px 0" } }, "暂未安装信源，可切换到「官方与市场信源」一键安装。"));
        return;
      }
      const list = el("div", { class: "col", style: { gap: "8px" } });
      for (const s of state.sources) {
        const toggleChk = el("input", {
          type: "checkbox",
          checked: Boolean(s.enabled),
          onChange: async (e) => {
            try {
              await api("PATCH", `/api/viral/sources/${encodeURIComponent(s.id)}`, { enabled: e.target.checked });
              s.enabled = e.target.checked;
              await loadSources();
              if (state.tab === "sources") renderBody();
            } catch (err) { e.target.checked = !e.target.checked; toast(err.message); }
          },
        });
        const actions = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } });
        if (s.driver === "command" && s.needsTrust) {
          actions.append(el("button", { type: "button", class: "btn btn-primary btn-sm", onClick: () => openTrustCommandModal(s, refreshAll) }, "核对授权"));
        }
        actions.append(el("button", { type: "button", class: "btn btn-sm", onClick: () => testSourcePreview(s) }, "试抓"));
        if (s.settings?.length) {
          actions.append(el("button", { type: "button", class: "btn btn-sm", onClick: () => openSourceSecretsModal(s, refreshAll) }, "配置密钥"));
        }
        if (s.driver === "push") {
          actions.append(el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: async () => {
              const ep = `${location.origin}/api/viral/sources/${s.id}/push`;
              toast(await copyText(ep) ? `已复制推送地址：${ep}` : "复制失败");
            },
          }, "复制地址"));
        }
        actions.append(
          el("button", {
            type: "button",
            class: "btn-link",
            style: { fontSize: "12px", color: "var(--ink-muted)" },
            onClick: async () => {
              if (!confirm(`确定卸载信源「${s.name}」吗？`)) return;
              await api("DELETE", `/api/viral/sources/${encodeURIComponent(s.id)}`);
              toast("已卸载");
              await refreshAll();
            },
          }, "卸载")
        );

        list.append(
          el("div", { class: "card vr-ext-card" },
            el("div", { class: "col", style: { gap: "4px", flex: "1", minWidth: 0 } },
              el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
                el("label", { class: "row", style: { gap: "7px", cursor: "pointer" } }, toggleChk, el("strong", { style: { fontSize: "13.5px" } }, s.name)),
                el("span", { class: "vr-metric-chip" }, DRIVER_LABELS[s.driver] || s.driver),
                s.driver === "command"
                  ? el("span", { class: "storage-status-pill " + (s.trusted ? "is-ok" : "is-pending") }, s.trusted ? "已授权" : "待授权")
                  : null
              ),
              s.description ? el("span", { class: "muted", style: { fontSize: "12px" } }, s.description) : null,
              s.commandPreview ? el("code", { class: "mono storage-path-readout" }, s.commandPreview) : null,
              s.driver === "push" ? el("code", { class: "mono storage-path-readout" }, `POST ${location.origin}/api/viral/sources/${s.id}/push`) : null
            ),
            actions
          )
        );
      }
      host.append(list);
    }

    await refreshAll();
  }

  function openTrustCommandModal(s, onDone) {
    const body = el("div", { class: "col", style: { gap: "10px" } },
      el("p", { style: { margin: 0, lineHeight: "1.6" } },
        `信源「${s.name}」使用本地脚本驱动。请核对将要执行的命令，确认可信后再授权：`
      ),
      el("code", { class: "mono works-dir-path-code" }, s.commandPreview || "（空命令）"),
      el("p", { class: "muted", style: { margin: 0, fontSize: "12px" } },
        "安全说明：严格通过参数数组执行命令（不经 Shell 拼接），后续若命令变更将自动失效并需重新确认。"
      )
    );
    showModal("授权运行本地脚本扩展", body, [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
      el("button", {
        type: "button",
        class: "btn btn-primary",
        onClick: async () => {
          try {
            await api("POST", `/api/viral/sources/${encodeURIComponent(s.id)}/trust`, {});
            closeModal();
            toast(`✓ 已授权「${s.name}」`);
            await loadSources();
            if (onDone) await onDone();
            renderBody();
          } catch (err) { toast(err?.message || "授权失败"); }
        },
      }, "核对无误，授权启用"),
    ], { stacked: true });
  }

  async function testSourcePreview(s) {
    const statusBox = el("div", { class: "col", style: { gap: "8px" } },
      el("span", { class: "muted" }, "正在试抓前 10 条数据…")
    );
    showModal(`试抓预览 · ${s.name}`, statusBox, [el("button", { type: "button", class: "btn", onClick: closeModal }, "关闭")], {
      className: "modal-works-dir-migrate",
      stacked: true,
    });
    try {
      const inputs = {};
      for (const f of s.inputs || []) {
        inputs[f.key] = f.default !== undefined ? f.default : (f.key === "query" ? "AI" : "");
      }
      const res = await api("POST", `/api/viral/sources/${encodeURIComponent(s.id)}/test`, { inputs, limit: 10 });
      clear(statusBox);
      statusBox.append(
        el("div", { class: "storage-status-pill is-ok", style: { alignSelf: "flex-start" } }, `✓ 试抓成功：返回 ${res.items?.length || 0} 条（总计 ${res.total || 0}）`)
      );
      if (res.brief) {
        statusBox.append(el("pre", { class: "vr-brief-pre", style: { maxHeight: "140px" } }, res.brief.slice(0, 400)));
      }
      for (const it of (res.items || []).slice(0, 6)) {
        statusBox.append(
          el("div", { class: "vr-box", style: { padding: "8px 10px" } },
            el("strong", { style: { fontSize: "13px" } }, it.title || "（无标题）"),
            el("div", { class: "muted", style: { fontSize: "11.5px", marginTop: "2px" } }, `${it.platform} · ${it.authorName || ""} ${it.sourceUrl || ""}`)
          )
        );
      }
    } catch (err) {
      clear(statusBox);
      statusBox.append(el("div", { class: "works-dir-warn" }, `试抓失败：${err?.message || "未知错误"}`));
    }
  }

  function openSourceSecretsModal(s, onDone) {
    const secretInputs = {};
    const settingInputs = {};
    const fields = [];
    for (const sf of s.settings || []) {
      const isSecret = sf.type === "secret";
      const inp = el("input", {
        class: "input",
        type: isSecret ? "password" : "text",
        placeholder: isSecret
          ? ((s.secretKeysSet || []).includes(sf.key) ? "已保存在系统凭据库（留空不变，输入覆盖）" : "输入密钥（安全存入系统凭据库）")
          : String(sf.default || ""),
        value: isSecret ? "" : String(s.settingsVal?.[sf.key] ?? sf.default ?? ""),
      });
      if (isSecret) secretInputs[sf.key] = inp;
      else settingInputs[sf.key] = inp;
      fields.push(el("label", { class: "col", style: { gap: "4px" } },
        el("strong", { style: { fontSize: "12.5px" } }, sf.title || sf.key),
        sf.description ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, sf.description) : null,
        inp
      ));
    }
    showModal(`配置与密钥 · ${s.name}`, el("div", { class: "col", style: { gap: "10px" } }, ...fields), [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
      el("button", {
        type: "button",
        class: "btn btn-primary",
        onClick: async () => {
          const secPayload = {};
          for (const [k, inp] of Object.entries(secretInputs)) {
            if (inp.value.trim()) secPayload[k] = inp.value.trim();
          }
          const valPayload = {};
          for (const [k, inp] of Object.entries(settingInputs)) {
            valPayload[k] = inp.value.trim();
          }
          try {
            if (Object.keys(secPayload).length) {
              await api("POST", `/api/viral/sources/${encodeURIComponent(s.id)}/secrets`, { secrets: secPayload });
            }
            if (Object.keys(valPayload).length) {
              await api("PATCH", `/api/viral/sources/${encodeURIComponent(s.id)}`, { settingsVal: valPayload });
            }
            closeModal();
            toast("配置已保存");
            if (onDone) await onDone();
          } catch (err) { toast(err?.message || "保存失败"); }
        },
      }, "保存"),
    ], { stacked: true });
  }

  // ==================== SCREENSHOT OCR IMPORT MODAL ====================

  async function openScreenshotImportModal() {
    const models = await ensureModels();
    let imgDataURL = "";

    const previewBox = el("div", { class: "vr-shot-drop" },
      el("strong", null, "粘贴截图（Ctrl+V）、拖入图片或点击选择"),
      el("span", { class: "muted", style: { fontSize: "12px" } }, "适配微信视频号、公众号阅读/点赞/在看截图，AI 视觉自动识别标题、博主与全部互动数据")
    );
    const fileIn = el("input", { type: "file", accept: "image/*", hidden: true });
    const platSel = el("select", { class: "input" },
      el("option", { value: "" }, "自动识别平台"),
      el("option", { value: "wechat_channels" }, "微信视频号"),
      el("option", { value: "wechat_article" }, "公众号文章"),
      el("option", { value: "wechat_gallery" }, "公众号贴图"),
      el("option", { value: "xiaohongshu" }, "小红书"),
      el("option", { value: "douyin" }, "抖音"),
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

    showModal("截图导入爆款（视频号 / 公众号数据）", el("div", { class: "col", style: { gap: "10px" } },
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

  // ==================== MANUAL ADD MODAL ====================

  function openManualAddModal() {
    const platSel = el("select", { class: "input" },
      ...Object.entries(PLATFORM_META).map(([k, v]) => el("option", { value: k }, v.label))
    );
    const titleIn = el("input", { class: "input", placeholder: "标题（必填）" });
    const urlIn = el("input", { class: "input", placeholder: "原帖链接（可选，自动识别平台并去重）" });
    const authorIn = el("input", { class: "input", placeholder: "作者 / 博主名（可选）" });
    const summaryIn = el("textarea", { class: "input", rows: 3, placeholder: "简介 / 爆点摘要 / 核心文案" });
    const viewsIn = el("input", { class: "input", placeholder: "浏览/播放（支持 1.2万）" });
    const likesIn = el("input", { class: "input", placeholder: "点赞（支持 1.2万）" });
    const collectsIn = el("input", { class: "input", placeholder: "收藏/在看" });
    const commentsIn = el("input", { class: "input", placeholder: "评论数" });
    const tagsIn = el("input", { class: "input", placeholder: "标签（空格或逗号分隔）" });

    const saveBtn = el("button", {
      type: "button",
      class: "btn btn-primary",
      onClick: async () => {
        if (!titleIn.value.trim() && !urlIn.value.trim()) return toast("请填写标题或链接");
        saveBtn.disabled = true;
        try {
          await api("POST", "/api/viral", {
            platform: platSel.value,
            title: titleIn.value.trim(),
            sourceUrl: urlIn.value.trim(),
            authorName: authorIn.value.trim(),
            summary: summaryIn.value.trim(),
            views: viewsIn.value.trim(),
            likes: likesIn.value.trim(),
            collects: collectsIn.value.trim(),
            comments: commentsIn.value.trim(),
            tags: tagsIn.value.split(/[\s,，#]+/).filter(Boolean),
            ingestMode: "manual",
          });
          closeModal();
          toast("✓ 已收入本地爆款库");
          await loadVault();
          state.tab = "vault";
          updateHeader();
          renderBody();
        } catch (err) {
          toast(err?.message || "保存失败");
          saveBtn.disabled = false;
        }
      },
    }, "收入爆款库");

    showModal("手动收录爆款", el("div", { class: "col", style: { gap: "10px" } },
      el("div", { class: "row", style: { gap: "8px" } }, platSel, authorIn),
      titleIn,
      urlIn,
      summaryIn,
      el("div", { class: "vr-manual-metrics" }, viewsIn, likesIn, collectsIn, commentsIn),
      tagsIn
    ), [el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"), saveBtn], {
      className: "modal-works-dir-migrate",
    });
  }

  // Initial load
  await Promise.all([loadVault(), loadSources()]);
  updateHeader();
  renderBody();
  if (state.tab === "sources") {
    const enabled = state.sources.filter((s) => s.enabled);
    if (enabled.length) {
      state.activeSourceId = enabled[0].id;
      void runActiveSource(false);
    }
  }
}
