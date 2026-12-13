import { api, clear, el, toast } from "../api.js";

const TREND_SOURCES = [
  { id: "all", label: "全部热榜" },
  { id: "zhihu", label: "知乎" },
  { id: "weibo", label: "微博" },
  { id: "bilibili", label: "B站" },
  { id: "baidu", label: "百度" },
  { id: "douyin", label: "抖音" },
  { id: "hn", label: "科技 HN" },
];

const QUICK_RSS_PRESETS = [
  { label: "阮一峰周刊", url: "https://www.ruanyifeng.com/blog/atom.xml", title: "阮一峰的网络日志" },
  { label: "少数派", url: "https://sspai.com/feed", title: "少数派" },
  { label: "36氪", url: "https://36kr.com/feed", title: "36氪" },
];

function openExternal(url) {
  if (!url) return;
  api("POST", "/api/open", { url }).catch(() => window.open(url, "_blank", "noopener"));
}

function buildArticleDraftFromRadar({ title, summary, sourceLabel, url }) {
  const lines = [];
  lines.push(`> 选题来源：${sourceLabel || "热点雷达"}${url ? ` · [查看原文](${url})` : ""}`);
  if (summary) {
    lines.push("", "## 核心背景", summary);
  }
  lines.push(
    "",
    "## 切入角度与提纲",
    "- 为什么这个话题值得现在聊：",
    "- 我的核心判断 / 独特视角：",
    "- 读者能立刻带走的建议：",
    "",
    "（提示：可以直接点击右上角「AI 助手」基于上述素材扩写初稿，或继续往下写作。）"
  );
  return {
    draftTitle: String(title || "热点选题草稿").trim(),
    draftContent: lines.join("\n"),
  };
}

export async function renderRadarTab(stage, ctx, opts = {}) {
  let subMode = "trends"; // trends | rss
  let selectedSource = "all";
  let selectedFeedId = "";
  let keyword = "";
  let loading = false;
  let trendsData = { items: [], sources: [] };
  let rssData = { feeds: [], items: [] };
  let savedIds = new Set();

  const wrap = el("div", { class: "radar-shell col", style: { gap: "12px" } });
  const topBar = el("div", { class: "radar-topbar" });
  const subBar = el("div", { class: "radar-subbar" });
  const listHost = el("div", { class: "radar-list" });
  wrap.append(topBar, subBar, listHost);
  stage.appendChild(wrap);

  async function saveRadarItemToVault(item, btn) {
    if (!item || savedIds.has(item.id)) return;
    const orig = btn.textContent;
    btn.disabled = true;
    btn.textContent = "收藏中…";
    try {
      const sourceLabel = item.sourceCn || item.feedTitle || "热点雷达";
      const rawLines = [
        `# ${item.title}`,
        item.summary ? `\n${item.summary}` : "",
        item.url ? `\n原文链接：${item.url}` : "",
      ].filter(Boolean).join("\n");
      await api("POST", "/api/inspirations", {
        title: item.title,
        rawText: rawLines,
        prompt: rawLines,
        source: subMode === "rss" ? "rss" : (item.source || "radar"),
        sourceUrl: item.url || "",
        sourceAuthor: sourceLabel,
        tags: [subMode === "rss" ? "RSS订阅" : "热点选题", sourceLabel],
        autoOrganize: false,
      });
      savedIds.add(item.id);
      btn.textContent = "✓ 已进灵感";
      btn.classList.add("is-saved");
      toast(`📌 已收进灵感库：${item.title}`);
      opts.onSaved?.();
    } catch (e) {
      btn.disabled = false;
      btn.textContent = orig;
      toast(e?.message || "收进灵感库失败");
    }
  }

  function startArticleFromItem(item) {
    const draft = buildArticleDraftFromRadar({
      title: item.title,
      summary: item.summary,
      sourceLabel: item.sourceCn || item.feedTitle || "热点雷达",
      url: item.url,
    });
    ctx.go("article", draft);
  }

  async function loadTrends(force = false) {
    loading = true;
    renderList();
    try {
      const q = new URLSearchParams({ source: selectedSource });
      if (force) q.set("force", "1");
      const res = await api("GET", `/api/inspirations/radar/trends?${q.toString()}`);
      trendsData = {
        items: Array.isArray(res?.items) ? res.items : [],
        sources: Array.isArray(res?.sources) ? res.sources : [],
      };
    } catch (e) {
      toast(e?.message || "拉取热榜失败");
    } finally {
      loading = false;
      renderSubBar();
      renderList();
    }
  }

  async function loadRSS(force = false) {
    loading = true;
    renderList();
    try {
      const q = new URLSearchParams();
      if (force) q.set("force", "1");
      if (selectedFeedId) q.set("feedId", selectedFeedId);
      const res = await api("GET", `/api/inspirations/radar/rss?${q.toString()}`);
      rssData = {
        feeds: Array.isArray(res?.feeds) ? res.feeds : [],
        items: Array.isArray(res?.items) ? res.items : [],
      };
    } catch (e) {
      toast(e?.message || "拉取 RSS 订阅失败");
    } finally {
      loading = false;
      renderSubBar();
      renderList();
    }
  }

  async function addRSSFeed(rawUrl, title = "") {
    const u = String(rawUrl || "").trim();
    if (!u) return toast("请输入 RSS / Atom 地址");
    try {
      toast("正在校验并订阅 RSS 源…");
      await api("POST", "/api/inspirations/radar/rss", { url: u, title });
      toast("✓ 已订阅该 RSS 源");
      selectedFeedId = "";
      await loadRSS(false);
    } catch (e) {
      toast(e?.message || "添加 RSS 订阅失败");
    }
  }

  function renderTopBar() {
    clear(topBar);
    const seg = el("div", { class: "ic-ts-seg" },
      el("button", {
        type: "button",
        class: "ic-ts-seg-btn" + (subMode === "trends" ? " is-active" : ""),
        onClick: () => {
          if (subMode === "trends") return;
          subMode = "trends";
          renderTopBar();
          renderSubBar();
          if (!trendsData.items.length) void loadTrends(false);
          else renderList();
        },
      }, "🔥 全网热榜"),
      el("button", {
        type: "button",
        class: "ic-ts-seg-btn" + (subMode === "rss" ? " is-active" : ""),
        onClick: () => {
          if (subMode === "rss") return;
          subMode = "rss";
          renderTopBar();
          renderSubBar();
          void loadRSS(false);
        },
      }, `📡 RSS 订阅${rssData.feeds.length ? ` (${rssData.feeds.length})` : ""}`)
    );

    const searchIn = el("input", {
      class: "input",
      type: "search",
      placeholder: subMode === "trends" ? "按关键词筛选热点…" : "按关键词筛选订阅文章…",
      value: keyword,
      style: { width: "220px" },
      onInput: (e) => {
        keyword = e.target.value;
        renderList();
      },
    });

    const refreshBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      disabled: loading,
      onClick: () => {
        if (subMode === "trends") void loadTrends(true);
        else void loadRSS(true);
      },
    }, loading ? "⏳ 刷新中…" : "🔄 刷新");

    topBar.append(
      seg,
      el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
        searchIn,
        refreshBtn
      )
    );
  }

  function renderSubBar() {
    clear(subBar);
    if (subMode === "trends") {
      const chips = el("div", { class: "radar-chip-row" });
      for (const s of TREND_SOURCES) {
        const st = trendsData.sources.find((x) => x.source === s.id);
        const failMark = st && !st.ok ? " · 暂不可用" : "";
        chips.appendChild(el("button", {
          type: "button",
          class: "radar-chip" + (selectedSource === s.id ? " is-active" : ""),
          title: st?.error || "",
          onClick: () => {
            selectedSource = s.id;
            renderSubBar();
            void loadTrends(false);
          },
        }, `${s.label}${failMark}`));
      }
      subBar.appendChild(chips);
      return;
    }

    // RSS mode: add bar + feed pills
    const urlInput = el("input", {
      class: "input",
      type: "url",
      placeholder: "粘贴 RSS / Atom 链接（如 https://sspai.com/feed）",
      style: { flex: "1 1 280px" },
      onKeyDown: (e) => {
        if (e.key === "Enter") {
          e.preventDefault();
          void addRSSFeed(urlInput.value);
          urlInput.value = "";
        }
      },
    });
    const addBtn = el("button", {
      type: "button",
      class: "btn btn-sm btn-primary",
      onClick: async () => {
        await addRSSFeed(urlInput.value);
        urlInput.value = "";
      },
    }, "＋ 添加订阅");

    subBar.appendChild(el("div", { class: "row", style: { gap: "8px", width: "100%", flexWrap: "wrap" } }, urlInput, addBtn));

    if (rssData.feeds.length === 0) {
      const presetRow = el("div", { class: "radar-chip-row", style: { marginTop: "6px" } },
        el("span", { class: "muted", style: { fontSize: "12px", alignSelf: "center" } }, "快速试试：")
      );
      for (const p of QUICK_RSS_PRESETS) {
        presetRow.appendChild(el("button", {
          type: "button",
          class: "radar-chip",
          onClick: () => void addRSSFeed(p.url, p.title),
        }, `＋ ${p.label}`));
      }
      subBar.appendChild(presetRow);
    } else {
      const feedRow = el("div", { class: "radar-chip-row", style: { marginTop: "6px" } },
        el("button", {
          type: "button",
          class: "radar-chip" + (selectedFeedId === "" ? " is-active" : ""),
          onClick: () => {
            selectedFeedId = "";
            renderSubBar();
            void loadRSS(false);
          },
        }, `全部订阅 (${rssData.feeds.length})`)
      );
      for (const f of rssData.feeds) {
        const pill = el("span", { class: "radar-feed-pill" + (selectedFeedId === f.id ? " is-active" : "") },
          el("button", {
            type: "button",
            class: "radar-feed-name",
            title: f.lastError ? `拉取失败：${f.lastError}` : f.url,
            onClick: () => {
              selectedFeedId = f.id;
              renderSubBar();
              void loadRSS(false);
            },
          }, f.title || f.url),
          el("button", {
            type: "button",
            class: "radar-feed-del",
            title: "取消订阅",
            onClick: async (ev) => {
              ev.stopPropagation();
              try {
                await api("DELETE", `/api/inspirations/radar/rss/${encodeURIComponent(f.id)}`);
                if (selectedFeedId === f.id) selectedFeedId = "";
                toast(`已取消订阅：${f.title}`);
                await loadRSS(false);
                renderTopBar();
              } catch (e) {
                toast(e?.message || "删除失败");
              }
            },
          }, "×")
        );
        feedRow.appendChild(pill);
      }
      subBar.appendChild(feedRow);
    }
  }

  function renderList() {
    clear(listHost);
    const kw = keyword.trim().toLowerCase();
    const rawItems = subMode === "trends" ? trendsData.items : rssData.items;
    const filtered = kw
      ? rawItems.filter((it) => `${it.title} ${it.summary || ""} ${it.sourceCn || it.feedTitle || ""}`.toLowerCase().includes(kw))
      : rawItems;

    if (loading && filtered.length === 0) {
      listHost.appendChild(el("div", { class: "radar-empty muted" }, subMode === "trends" ? "⏳ 正在拉取今日全网热点…" : "⏳ 正在拉取 RSS 订阅更新…"));
      return;
    }
    if (filtered.length === 0) {
      const msg = subMode === "rss" && rssData.feeds.length === 0
        ? "还没有添加 RSS 订阅源。粘贴任意 RSS / Atom 地址，或点上方推荐源一键订阅。"
        : (kw ? `没有匹配「${keyword.trim()}」的条目` : "当前来源暂未拉取到条目，可以切换来源或稍后点刷新。");
      listHost.appendChild(el("div", { class: "radar-empty muted" }, msg));
      return;
    }

    for (const item of filtered) {
      const isSaved = savedIds.has(item.id);
      const saveBtn = el("button", {
        type: "button",
        class: "btn btn-sm" + (isSaved ? " is-saved" : ""),
        disabled: isSaved,
        onClick: () => void saveRadarItemToVault(item, saveBtn),
      }, isSaved ? "✓ 已进灵感" : "📌 收进灵感");

      const writeBtn = el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        onClick: () => startArticleFromItem(item),
      }, "✍️ 直接起稿");

      const metaParts = [
        item.sourceCn || item.feedTitle || "",
        item.hotText || "",
        item.publishedAt ? item.publishedAt.slice(0, 16) : "",
      ].filter(Boolean);

      const card = el("div", { class: "radar-card" },
        el("div", { class: "radar-card-main" },
          el("div", { class: "radar-card-head" },
            item.rank ? el("span", { class: "radar-rank" + (item.rank <= 3 ? " is-top" : "") }, String(item.rank)) : null,
            el("button", {
              type: "button",
              class: "radar-title-link",
              title: item.url || item.title,
              onClick: () => openExternal(item.url),
            }, item.title)
          ),
          item.summary ? el("div", { class: "radar-summary muted" }, item.summary) : null,
          metaParts.length ? el("div", { class: "radar-meta muted" }, metaParts.join(" · ")) : null
        ),
        el("div", { class: "radar-card-acts" }, saveBtn, writeBtn)
      );
      listHost.appendChild(card);
    }
  }

  renderTopBar();
  renderSubBar();
  await loadTrends(false);
}
