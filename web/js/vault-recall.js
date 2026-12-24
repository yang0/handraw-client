import { api, clear, el, inkFeedback, localImg } from "./api.js";

function stripRecallSuffix(raw) {
  let s = String(raw || "").trim();
  for (const mk of ["（参考灵感：", "(参考灵感:", "（参考结构：", "(参考结构:"]) {
    const idx = s.indexOf(mk);
    if (idx >= 0) s = s.slice(0, idx).trim();
  }
  return s;
}

/**
 * Lightweight cross-page Vault Recall strip (#865, #874).
 * Watches a topic/title/prompt input and subtly surfaces relevant bookmarks
 * that carry reusable hooks, structure tags, or transcript snippets.
 */
export function createVaultRecallController({
  onPick,
  label = "你的收藏夹有相关旧藏",
  actionLabel = "＋ 引用",
  limit = 3,
  requireSubstance = false,
  enabled = null,
} = {}) {
  const host = el("div", { class: "vr-recall-strip", hidden: true });
  let timer = 0;
  let lastQuery = "";
  let dismissedQuery = "";
  let expanded = false;
  let hits = [];
  let seq = 0;

  const isEnabled = () => (typeof enabled === "function" ? Boolean(enabled()) : true);

  function render() {
    clear(host);
    if (!isEnabled() || !hits.length || (dismissedQuery && dismissedQuery === lastQuery)) {
      host.hidden = true;
      return;
    }
    host.hidden = false;
    host.append(
      el("div", { class: "vr-recall-head" },
        el("button", {
          type: "button",
          class: "vr-recall-toggle",
          onClick: () => { expanded = !expanded; render(); },
        },
          el("span", null, `💡 ${label}（${hits.length} 条）`),
          el("span", { class: "vr-recall-caret" }, expanded ? "收起 ▴" : "查看可借用结构 ▾")
        ),
        el("button", {
          type: "button",
          class: "vr-recall-dismiss",
          title: "忽略本次提示",
          "aria-label": "忽略本次旧藏提示",
          onClick: () => {
            dismissedQuery = lastQuery;
            expanded = false;
            render();
          },
        }, "×")
      ),
      ...(expanded
        ? [el("div", { class: "vr-recall-list" },
            ...hits.map((h) => {
              const thumbSrc = h.coverPath
                ? localImg(h.coverPath, 120)
                : (h.coverUrl && /^https?:\/\//i.test(h.coverUrl) ? h.coverUrl : "");
              const snippet = h.transcriptSnippet
                ? `🎙 “${h.transcriptSnippet}”`
                : (h.hookFormula || h.reuseSummary || "");
              return el("div", { class: "vr-recall-item" },
                thumbSrc ? el("img", { class: "vr-recall-thumb", src: thumbSrc, alt: "", loading: "lazy" }) : null,
                el("div", { class: "col", style: { gap: "2px", minWidth: 0, flex: "1" } },
                  el("div", { class: "row", style: { gap: "5px", alignItems: "center", flexWrap: "wrap" } },
                    ...(h.structureTag ? [el("span", { class: "va-mini-tag" }, h.structureTag)] : []),
                    el("strong", { style: { fontSize: "12px" } }, h.title || "未命名收藏"),
                    ...(h.matchReason ? [el("span", { class: "muted", style: { fontSize: "11px" } }, h.matchReason)] : [])
                  ),
                  ...(snippet
                    ? [el("span", { class: "muted", style: { fontSize: "11.5px", lineHeight: "1.45" } }, snippet)]
                    : [])
                ),
                el("button", {
                  type: "button",
                  class: "btn btn-sm",
                  style: { flexShrink: 0 },
                  onClick: async () => {
                    try {
                      await api("PATCH", `/api/viral/${encodeURIComponent(h.id)}`, { appendUsedInRef: "recall:引用" });
                    } catch {}
                    onPick?.(h);
                    inkFeedback("已挂载结构参考", { tone: "seal" });
                  },
                }, actionLabel)
              );
            })
          )]
        : [])
    );
  }

  function clearState() {
    window.clearTimeout(timer);
    seq++;
    lastQuery = "";
    dismissedQuery = "";
    expanded = false;
    hits = [];
    render();
  }

  function scheduleQuery(raw) {
    if (!isEnabled()) {
      if (hits.length || !host.hidden) clearState();
      return;
    }
    const q = stripRecallSuffix(raw);
    if (q === lastQuery) return;
    lastQuery = q;
    dismissedQuery = "";
    window.clearTimeout(timer);
    if (q.length < 3) {
      hits = [];
      expanded = false;
      render();
      return;
    }
    timer = window.setTimeout(async () => {
      if (!isEnabled()) return;
      const cur = ++seq;
      try {
        const subParam = requireSubstance ? "&requireSubstance=1" : "";
        const res = await api("GET", `/api/viral/recall?q=${encodeURIComponent(q.slice(0, 80))}&limit=${limit}${subParam}`);
        if (cur !== seq || !isEnabled()) return;
        hits = Array.isArray(res?.hits) ? res.hits : [];
        if (!hits.length) expanded = false;
        render();
      } catch {
        if (cur === seq) {
          hits = [];
          render();
        }
      }
    }, 450);
  }

  return {
    el: host,
    update: scheduleQuery,
    clear: clearState,
    refreshVisibility: () => {
      if (!isEnabled()) clearState();
      else render();
    },
    destroy: () => {
      window.clearTimeout(timer);
      seq++;
    },
  };
}
