import { api, clear, closeModal, el, inkFeedback, openURL, showModal, toast, viralCoverImg } from "../api.js";
import { masonry, normalizeCardSize } from "../masonry.js";
import {
  CLOUD_PLATFORM_LABELS,
  ARCHIVE_ACTION_LABELS,
  computeLowFanSignal,
  createViralMoreMenu,
  dedupSummaryText,
  exportArchiveItems,
  fmtRelativeAgo,
  fmtShortNum,
  fmtStorageBytes,
  fmtTimeShort,
  isCloudItemSeen,
  isItemInSavedKeys,
  markCloudItemSeen,
  markSavedKeyVariants,
  normalizeViewMode,
  resolveExternalPostLink,
} from "./viral_cloud.js";

const POOL_PAGE_SIZE = 50;

const POOL_PRESETS = [
  { id: "all", label: "全部", facetKey: "all" },
  { id: "streak", label: "🔥 连续霸榜", facetKey: "streak", title: "连续多天出现在历史榜单中的常青爆款" },
  { id: "low_fan", label: "🌱 低粉黑马", facetKey: "low_fan", title: "粉丝不多但点赞或赞粉比突出的黑马内容" },
  { id: "recent_rank", label: "📈 近7天热榜", facetKey: "recent_rank", title: "近 7 天登上热门榜单的爆款" },
  { id: "unseen_unsaved", label: "✨ 未看未收", facetKey: null, title: "尚未点开查看且尚未收藏到爆款库的内容" },
  { id: "pinned", label: "★ 来自置顶档案", facetKey: "pinned", title: "来自已置顶常用档案的爆款内容" },
];

const CORE_PLATFORMS = [
  { id: "", label: "全部" },
  { id: "xiaohongshu", label: "小红书" },
  { id: "wechat_article", label: "公众号" },
  { id: "douyin", label: "抖音" },
  { id: "wechat_channels", label: "视频号" },
  { id: "hotspot", label: "热搜" },
];

const TIME_WINDOWS = [
  { days: 0, label: "全部180天" },
  { days: 7, label: "近7天" },
  { days: 30, label: "近30天" },
  { days: 90, label: "近90天" },
];

const SOURCE_CATEGORIES = [
  { id: "all", label: "全部来源" },
  { id: "rank", label: "热门榜单" },
  { id: "topic", label: "关键词搜索" },
];

const SORT_OPTIONS = [
  { id: "latest", label: "最新出现" },
  { id: "likes", label: "最高点赞" },
  { id: "views", label: "最高阅读" },
  { id: "ratio", label: "赞粉比" },
  { id: "hits", label: "上榜频次" },
];

const CLEANUP_RULE_DEFS = [
  {
    id: "older_topics_30d",
    title: "清理 30 天前非置顶关键词搜索",
    desc: "释放较早期的临时关键词检索缓存，保留置顶与热门榜单。",
    tone: "normal",
  },
  {
    id: "older_topics_90d",
    title: "清理 90 天前非置顶关键词搜索",
    desc: "仅清理 3 个月前的历史关键词检索缓存，保留近 90 天数据。",
    tone: "normal",
  },
  {
    id: "keep_latest_3_versions",
    title: "每个档案仅保留近 3 期旧版本",
    desc: "合并同一档案的过多历史期次，保留最新 3 期用于增量对比。",
    tone: "normal",
  },
  {
    id: "all_unpinned_local",
    title: "清理全部非置顶本机缓存（云端180天保留）",
    desc: "最大化释放当前电脑磁盘空间，置顶档案保留，云端随时可同步恢复。",
    tone: "caution",
  },
];

let activeArchivePopoverCloser = null;

function closeAnyArchivePopover() {
  if (typeof activeArchivePopoverCloser === "function") {
    const fn = activeArchivePopoverCloser;
    activeArchivePopoverCloser = null;
    try { fn(); } catch {}
  }
}

function positionAnchoredPopover(anchorEl, popEl, { preferredWidth = 310, align = "left" } = {}) {
  if (!anchorEl || !popEl) return;
  const rect = anchorEl.getBoundingClientRect();
  const vw = window.innerWidth || document.documentElement.clientWidth || 1080;
  const vh = window.innerHeight || document.documentElement.clientHeight || 760;
  const pw = Math.min(preferredWidth, vw - 16);
  popEl.style.width = `${pw}px`;
  const ph = Math.min(popEl.offsetHeight || 280, Math.max(200, vh - 24));
  let left = align === "right" ? rect.right - pw : rect.left;
  left = Math.max(8, Math.min(vw - pw - 8, left));
  let top = rect.bottom + 6;
  if (top + ph > vh - 10 && rect.top - ph - 6 > 8) {
    top = rect.top - ph - 6;
  } else if (top + ph > vh - 10) {
    top = Math.max(8, vh - ph - 10);
  }
  popEl.style.left = `${Math.round(left)}px`;
  popEl.style.top = `${Math.round(top)}px`;
}

function formatMonthLabel(monthKey) {
  const s = String(monthKey || "").trim();
  const m = s.match(/^(\d{4})-(\d{2})$/);
  if (m) return `${m[1]}年${Number(m[2])}月`;
  return s || "更早";
}

function formatShortMonthDay(isoOrDate) {
  const s = String(isoOrDate || "").trim();
  if (!s) return "";
  const dayMatch = s.match(/^(\d{4})-(\d{2})-(\d{2})/);
  if (dayMatch) return `${dayMatch[2]}-${dayMatch[3]}`;
  const ms = Date.parse(s);
  if (!Number.isFinite(ms)) return s.slice(0, 10);
  const d = new Date(ms);
  const pad = (n) => String(n).padStart(2, "0");
  return `${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}

function extractMonthKeyFromVersion(v) {
  const raw = String(v?.rankDate || v?.fetchedAt || "").trim();
  const m = raw.match(/^(\d{4}-\d{2})/);
  if (m) return m[1];
  const ms = Date.parse(v?.fetchedAt || "");
  if (Number.isFinite(ms)) {
    const d = new Date(ms);
    return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}`;
  }
  return "older";
}

/**
 * Horizontal Version Timeline Pills + searchable monthly Popover (#930).
 * Replaces native `<select>` (`buildArchiveVersionSelect`, HP-001).
 */
export function createVersionTimelineBar(versions, activeVersionId, onSelect, { maxPills = 4, compact = false } = {}) {
  if (!Array.isArray(versions) || versions.length < 2) return null;

  const effMax = compact ? Math.min(3, maxPills) : maxPills;
  const activeIdx = activeVersionId
    ? Math.max(0, versions.findIndex((v) => v.id === activeVersionId))
    : 0;
  const effActiveId = versions[activeIdx]?.id || versions[0]?.id || "";

  const wrap = el("div", {
    class: "vr-ap-ver-bar" + (compact ? " is-compact" : ""),
    role: "group",
    "aria-label": "历史期次切换",
  });

  const visibleVersions = versions.slice(0, effMax);
  const activeBeyondVisible = activeIdx >= effMax;

  const makePill = (v, idx) => {
    const isActive = v.id === effActiveId;
    const isLatest = idx === 0;
    const shortDate = formatShortMonthDay(v.fetchedAt || v.rankDate) || `第${versions.length - idx}期`;
    const isCloud = String(v.id || "").startsWith("cloud:") || v.source === "cloud";
    const lbl = isLatest ? `${shortDate} 最新` : shortDate;
    const fullTip = [
      fmtTimeShort(v.fetchedAt) || v.rankDate || lbl,
      `${v.itemCount || 0} 条`,
      isCloud ? "云端归档" : "本机已缓存",
    ].filter(Boolean).join(" · ");

    return el("button", {
      type: "button",
      class: "vr-ap-ver-pill" + (isActive ? " is-active" : ""),
      "aria-pressed": String(isActive),
      title: fullTip,
      onClick: () => {
        closeAnyArchivePopover();
        if (!isActive && typeof onSelect === "function") onSelect(v);
      },
    },
      lbl,
      isCloud ? el("span", { class: "vr-ap-ver-cloud-dot", "aria-hidden": "true" }, "☁") : null
    );
  };

  visibleVersions.forEach((v, idx) => {
    wrap.append(makePill(v, idx));
  });

  if (versions.length > effMax) {
    const moreBtn = el("button", {
      type: "button",
      class: "vr-ap-ver-more-btn" + (activeBeyondVisible ? " is-active" : ""),
      "aria-expanded": "false",
      title: `查看并搜索全部 ${versions.length} 期历史版本`,
    },
      activeBeyondVisible
        ? `${formatShortMonthDay(versions[activeIdx]?.fetchedAt || versions[activeIdx]?.rankDate)} · 全部 ${versions.length} 期 ▾`
        : `全部 ${versions.length} 期 ▾`
    );

    let popEl = null;
    let open = false;

    const closePop = () => {
      if (!open) return;
      open = false;
      moreBtn.setAttribute("aria-expanded", "false");
      if (popEl && popEl.parentNode) popEl.parentNode.removeChild(popEl);
      popEl = null;
      document.removeEventListener("pointerdown", onDocPointer, true);
      document.removeEventListener("keydown", onDocKey, true);
      window.removeEventListener("resize", onWinResize);
      if (activeArchivePopoverCloser === closePop) activeArchivePopoverCloser = null;
    };

    const onDocPointer = (ev) => {
      if (!moreBtn.isConnected) {
        closePop();
        return;
      }
      if (!moreBtn.contains(ev.target) && (!popEl || !popEl.contains(ev.target))) {
        closePop();
      }
    };
    const onDocKey = (ev) => {
      if (ev.key === "Escape") closePop();
    };
    const onWinResize = () => {
      if (open && popEl) positionAnchoredPopover(moreBtn, popEl, { preferredWidth: 320, align: "left" });
    };

    moreBtn.addEventListener("click", (ev) => {
      ev.stopPropagation();
      if (open) {
        closePop();
        return;
      }
      closeAnyArchivePopover();
      open = true;
      activeArchivePopoverCloser = closePop;
      moreBtn.setAttribute("aria-expanded", "true");

      let filterQ = "";
      let composing = false;
      const listBox = el("div", { class: "vr-ap-ver-pop-list" });
      const searchIn = el("input", {
        type: "search",
        class: "input vr-ap-ver-pop-search",
        placeholder: "按日期筛选（如 12-25 或 2026-11）…",
        "aria-label": "筛选历史期次",
      });

      const renderPopRows = () => {
        clear(listBox);
        const q = filterQ.trim().toLowerCase();
        const groups = new Map();
        versions.forEach((v, idx) => {
          const fullTime = fmtTimeShort(v.fetchedAt) || v.rankDate || "";
          const hay = `${fullTime} ${v.rankDate || ""} ${v.fetchedAt || ""} ${v.itemCount || ""}`.toLowerCase();
          if (q && !hay.includes(q)) return;
          const mk = extractMonthKeyFromVersion(v);
          if (!groups.has(mk)) groups.set(mk, []);
          groups.get(mk).push({ v, idx });
        });

        if (!groups.size) {
          listBox.append(el("div", { class: "vr-ap-pop-empty muted" }, "暂无匹配的历史期次"));
          return;
        }

        for (const [mk, rows] of groups.entries()) {
          listBox.append(el("div", { class: "vr-ap-ver-month-hd" }, `${formatMonthLabel(mk)} (${rows.length})`));
          for (const { v, idx } of rows) {
            const isAct = v.id === effActiveId;
            const isCloud = String(v.id || "").startsWith("cloud:") || v.source === "cloud";
            const dateTxt = fmtTimeShort(v.fetchedAt) || v.rankDate || `第 ${versions.length - idx} 期`;
            listBox.append(
              el("button", {
                type: "button",
                class: "vr-ap-ver-pop-row" + (isAct ? " is-active" : ""),
                onClick: () => {
                  closePop();
                  if (!isAct && typeof onSelect === "function") onSelect(v);
                },
              },
                el("div", { class: "vr-ap-ver-pop-main" },
                  el("span", { class: "vr-ap-ver-pop-date" }, dateTxt),
                  idx === 0 ? el("span", { class: "vr-ap-mini-tag is-accent" }, "最新") : null
                ),
                el("div", { class: "vr-ap-ver-pop-meta" },
                  el("span", { class: "muted" }, `${v.itemCount || 0} 条`),
                  el("span", { class: "vr-ap-mini-tag" + (isCloud ? " is-cloud" : " is-local") }, isCloud ? "☁ 云端" : "本机")
                )
              )
            );
          }
        }
      };

      searchIn.addEventListener("compositionstart", () => { composing = true; });
      searchIn.addEventListener("compositionend", () => {
        composing = false;
        filterQ = searchIn.value;
        renderPopRows();
      });
      searchIn.addEventListener("input", (e) => {
        if (e.isComposing || composing) return;
        filterQ = searchIn.value;
        renderPopRows();
      });
      searchIn.addEventListener("keydown", (e) => {
        if (e.isComposing || composing || e.keyCode === 229) return;
        if (e.key === "Escape") {
          e.stopPropagation();
          if (searchIn.value) {
            searchIn.value = "";
            filterQ = "";
            renderPopRows();
          } else {
            closePop();
          }
        }
      });

      popEl = el("div", {
        class: "vr-ap-popover vr-ap-ver-popover",
        role: "dialog",
        "aria-label": "选择历史期次",
      },
        el("div", { class: "vr-ap-pop-head" },
          el("strong", null, `全部 ${versions.length} 期快照`),
          el("button", {
            type: "button",
            class: "vr-ap-pop-close",
            "aria-label": "关闭",
            onClick: () => closePop(),
          }, "×")
        ),
        searchIn,
        listBox
      );

      renderPopRows();
      document.body.appendChild(popEl);
      positionAnchoredPopover(moreBtn, popEl, { preferredWidth: 320, align: "left" });
      document.addEventListener("pointerdown", onDocPointer, true);
      document.addEventListener("keydown", onDocKey, true);
      window.addEventListener("resize", onWinResize);
      setTimeout(() => { if (open && searchIn.isConnected) searchIn.focus(); }, 20);
    });

    wrap.append(moreBtn);
  }

  return wrap;
}

/**
 * Compact Provenance Popover showing chronological appearances of a post across archives (#930).
 */
export function openProvenancePopover(anchorEl, postMeta, { onJumpToSnapshot } = {}) {
  if (!anchorEl || !postMeta?.postKey) return;
  closeAnyArchivePopover();

  let closed = false;
  const bodyEl = el("div", { class: "vr-ap-prov-body" });
  const popEl = el("div", {
    class: "vr-ap-popover vr-ap-prov-popover",
    role: "dialog",
    "aria-label": "历史出没记录",
  },
    el("div", { class: "vr-ap-pop-head" },
      el("div", { class: "col", style: { gap: "2px", minWidth: "0" } },
        el("strong", { class: "vr-ap-prov-title" }, "历史出没轨迹"),
        el("span", { class: "muted vr-ap-prov-sub" },
          [
            postMeta.consecutiveDays >= 2 ? `连续 ${postMeta.consecutiveDays} 天上榜` : "",
            postMeta.archiveCount > 0 ? `共见于 ${postMeta.archiveCount} 份档案` : "",
            postMeta.bestRank > 0 ? `最高 #${postMeta.bestRank}` : "",
          ].filter(Boolean).join(" · ") || "跨档案出现记录"
        )
      ),
      el("button", {
        type: "button",
        class: "vr-ap-pop-close",
        "aria-label": "关闭",
        onClick: () => closePop(),
      }, "×")
    ),
    bodyEl
  );

  const onDocPointer = (ev) => {
    if (!anchorEl.isConnected) {
      closePop();
      return;
    }
    if (!anchorEl.contains(ev.target) && !popEl.contains(ev.target)) {
      closePop();
    }
  };
  const onDocKey = (ev) => {
    if (ev.key === "Escape") closePop();
  };
  const onWinResize = () => {
    if (!closed) positionAnchoredPopover(anchorEl, popEl, { preferredWidth: 348, align: "left" });
  };

  function closePop() {
    if (closed) return;
    closed = true;
    if (popEl.parentNode) popEl.parentNode.removeChild(popEl);
    document.removeEventListener("pointerdown", onDocPointer, true);
    document.removeEventListener("keydown", onDocKey, true);
    window.removeEventListener("resize", onWinResize);
    if (activeArchivePopoverCloser === closePop) activeArchivePopoverCloser = null;
  }

  activeArchivePopoverCloser = closePop;

  const loadHistory = async () => {
    clear(bodyEl);
    bodyEl.append(
      el("div", { class: "vr-ap-skeleton-list" },
        el("div", { class: "vr-ap-skeleton-line" }),
        el("div", { class: "vr-ap-skeleton-line is-short" }),
        el("div", { class: "vr-ap-skeleton-line" })
      )
    );
    try {
      const res = await api("GET", `/api/viral/cloud/archive/post-history?postKey=${encodeURIComponent(postMeta.postKey)}`);
      if (closed) return;
      const apps = Array.isArray(res?.appearances) ? res.appearances : [];
      clear(bodyEl);
      if (!apps.length) {
        bodyEl.append(el("div", { class: "vr-ap-pop-empty muted" }, "暂无更多历史出没记录"));
        return;
      }
      for (const app of apps) {
        const dayStr = formatShortMonthDay(app.rankDate || app.fetchedAt) || fmtTimeShort(app.fetchedAt);
        const rawLbl = String(app.label || "").trim();
        const friendlyLbl = (rawLbl && !rawLbl.includes("."))
          ? rawLbl
          : (ARCHIVE_ACTION_LABELS[app.action] || rawLbl || app.action || "历史档案");
        bodyEl.append(
          el("div", { class: "vr-ap-prov-row" },
            el("div", { class: "vr-ap-prov-row-info" },
              el("div", { class: "vr-ap-prov-row-top" },
                el("span", { class: "vr-ap-prov-date" }, dayStr || "近期"),
                app.rankPos > 0 ? el("span", { class: "vr-ap-mini-tag is-accent" }, `排名 #${app.rankPos}`) : null,
                app.pinned ? el("span", { class: "vr-ap-mini-tag is-pin", title: "来自置顶档案" }, "★") : null
              ),
              el("span", { class: "vr-ap-prov-label", title: friendlyLbl }, friendlyLbl)
            ),
            typeof onJumpToSnapshot === "function" && app.cacheKey
              ? el("button", {
                  type: "button",
                  class: "btn btn-sm btn-ghost vr-ap-prov-jump",
                  onClick: () => {
                    closePop();
                    onJumpToSnapshot({ cacheKey: app.cacheKey, versionId: app.versionId || "" });
                  },
                }, "查看该期快照 →")
              : null
          )
        );
      }
      positionAnchoredPopover(anchorEl, popEl, { preferredWidth: 348, align: "left" });
    } catch (err) {
      if (closed) return;
      clear(bodyEl);
      bodyEl.append(
        el("div", { class: "vr-ap-pop-err" },
          el("span", null, err?.message || "读取历史出没轨迹失败"),
          el("button", { type: "button", class: "btn btn-sm", onClick: () => void loadHistory() }, "重试")
        )
      );
    }
  };

  document.body.appendChild(popEl);
  positionAnchoredPopover(anchorEl, popEl, { preferredWidth: 348, align: "left" });
  document.addEventListener("pointerdown", onDocPointer, true);
  document.addEventListener("keydown", onDocKey, true);
  window.addEventListener("resize", onWinResize);
  void loadHistory();
}

/**
 * Smart Cleanup Preview Modal backed by bulk `POST /api/viral/cloud/archive/cleanup` (#930).
 * Replaces the old serial per-archive DELETE loop.
 */
export function openSmartCleanupModal({ summary = null, onCleaned = null } = {}) {
  let previewData = null;
  let liveSummary = summary ? { ...summary } : null;
  let loadingPreview = true;
  let previewErr = "";
  let executingRule = "";

  const shell = el("div", { class: "vr-ap-cleanup-shell col", style: { gap: "12px" } });

  async function loadPreview() {
    loadingPreview = true;
    previewErr = "";
    paint();
    try {
      previewData = await api("POST", "/api/viral/cloud/archive/cleanup", {
        rule: "preview_all",
        dryRun: true,
      });
      if (previewData?.summary && typeof previewData.summary === "object") {
        liveSummary = { ...(liveSummary || {}), ...previewData.summary };
      }
      loadingPreview = false;
      paint();
    } catch (err) {
      loadingPreview = false;
      previewErr = err?.message || "预估可释放空间失败";
      paint();
    }
  }

  async function runRule(ruleDef) {
    if (executingRule) return;
    executingRule = ruleDef.id;
    paint();
    try {
      const res = await api("POST", "/api/viral/cloud/archive/cleanup", {
        rule: ruleDef.id,
        dryRun: false,
      });
      executingRule = "";
      if (res?.summary && typeof res.summary === "object") {
        liveSummary = { ...(liveSummary || {}), ...res.summary };
      }
      const reclaimed = fmtStorageBytes(res?.reclaimedBytes || 0);
      const delArch = Number(res?.deletedArchives || 0);
      const delVer = Number(res?.deletedVersions || 0);
      const parts = [];
      if (delArch > 0) parts.push(`${delArch} 份档案`);
      if (delVer > 0) parts.push(`${delVer} 期版本`);
      inkFeedback(
        parts.length ? `已清理 ${parts.join(" · ")}，释放 ${reclaimed}` : `清理完成，释放 ${reclaimed}`,
        { tone: "seal" }
      );
      if (typeof onCleaned === "function") {
        await onCleaned(res);
      }
      await loadPreview();
    } catch (err) {
      executingRule = "";
      toast(err?.message || "执行空间清理失败");
      paint();
    }
  }

  function paint() {
    clear(shell);
    const rulesMap = previewData?.rules && typeof previewData.rules === "object" ? previewData.rules : {};
    const curBytes = previewData?.summary?.storageBytes ?? liveSummary?.storageBytes ?? 0;
    const curArchives = previewData?.summary?.totalArchives ?? liveSummary?.totalArchives ?? 0;

    shell.append(
      el("div", { class: "vr-cloud-quote-summary vr-ap-cleanup-banner" },
        el("div", { class: "vr-cloud-quote-row" },
          el("span", null, "本机 180 天档案当前占用"),
          el("strong", { style: { fontSize: "15px", fontVariantNumeric: "tabular-nums" } },
            `${fmtStorageBytes(curBytes)} · ${curArchives} 份档案`
          )
        ),
        el("span", { class: "muted", style: { fontSize: "12px", lineHeight: "1.55" } },
          "清理仅作用于当前电脑的本地缓存，已置顶档案永远安全保留；云端 180 天归档依然完整，随时可同步恢复。"
        )
      )
    );

    if (loadingPreview) {
      shell.append(
        el("div", { class: "vr-ap-skeleton-list", style: { padding: "8px 0" } },
          el("div", { class: "vr-ap-skeleton-card" }),
          el("div", { class: "vr-ap-skeleton-card" }),
          el("div", { class: "vr-ap-skeleton-card" })
        )
      );
      return;
    }

    if (previewErr) {
      shell.append(
        el("div", { class: "vr-cloud-err row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px" } },
          el("span", null, previewErr),
          el("button", { type: "button", class: "btn btn-sm", onClick: () => void loadPreview() }, "重新预估")
        )
      );
      return;
    }

    const cardsWrap = el("div", { class: "vr-ap-cleanup-cards col" });
    for (const def of CLEANUP_RULE_DEFS) {
      const stat = rulesMap[def.id] || { archiveCount: 0, versionCount: 0, reclaimBytes: 0 };
      const archCnt = Number(stat.archiveCount || 0);
      const verCnt = Number(stat.versionCount || 0);
      const reclaim = Number(stat.reclaimBytes || 0);
      const totalHits = archCnt + verCnt;
      const isRunning = executingRule === def.id;

      const statParts = [];
      if (archCnt > 0) statParts.push(`${archCnt} 份档案`);
      if (verCnt > 0) statParts.push(`${verCnt} 期旧版本`);
      const statSummary = totalHits > 0
        ? `预计清理 ${statParts.join(" / ")} · 可释放 ${fmtStorageBytes(reclaim)}`
        : "当前无需清理（0 项符合）";

      cardsWrap.append(
        el("div", { class: "vr-ap-cleanup-card" + (def.tone === "caution" ? " is-caution" : "") + (totalHits === 0 ? " is-empty" : "") },
          el("div", { class: "vr-ap-cleanup-info" },
            el("strong", { class: "vr-ap-cleanup-title" }, def.title),
            el("span", { class: "vr-ap-cleanup-desc muted" }, def.desc),
            el("span", { class: "vr-ap-cleanup-stat" + (totalHits > 0 ? " has-hits" : " muted") }, statSummary)
          ),
          el("button", {
            type: "button",
            class: "btn btn-sm" + (def.tone === "caution" && totalHits > 0 ? " btn-danger-soft" : ""),
            disabled: totalHits === 0 || Boolean(executingRule),
            onClick: () => void runRule(def),
          }, isRunning ? "清理中…" : (totalHits > 0 ? "立即清理" : "已整洁"))
        )
      );
    }
    shell.append(cardsWrap);
  }

  showModal(
    "🧹 智能空间管理",
    shell,
    [el("button", { type: "button", class: "btn btn-sm", onClick: () => closeModal() }, "完成")],
    { className: "modal-works-dir-migrate" }
  );
  void loadPreview();
}

function normalizePoolEntryToItem(entry) {
  const base = (entry?.item && typeof entry.item === "object") ? { ...entry.item } : {};
  const m = (base.metrics && typeof base.metrics === "object") ? { ...base.metrics } : {};
  if (entry.likes && !m.likes) m.likes = Number(entry.likes) || 0;
  if (entry.views && !m.views) m.views = Number(entry.views) || 0;
  if (entry.collects && !m.collects) m.collects = Number(entry.collects) || 0;
  if (entry.comments && !m.comments) m.comments = Number(entry.comments) || 0;
  if (entry.shares && !m.shares) m.shares = Number(entry.shares) || 0;
  if (entry.followers && !m.followers) m.followers = Number(entry.followers) || 0;

  return {
    ...base,
    id: base.id || entry.postKey,
    platform: base.platform || entry.platform || "",
    contentType: base.contentType || entry.contentType || "",
    title: base.title || entry.title || "",
    summary: base.summary || entry.summary || "",
    authorName: base.authorName || entry.author || "",
    authorId: base.authorId || entry.authorId || "",
    sourceUrl: base.sourceUrl || entry.sourceUrl || "",
    coverUrl: base.coverUrl || entry.coverUrl || "",
    publishedAt: base.publishedAt || entry.publishedAt || entry.lastSeenAt || "",
    metrics: m,
    _archiveMeta: {
      postKey: entry.postKey,
      consecutiveDays: Number(entry.consecutiveDays || 0),
      archiveCount: Number(entry.archiveCount || 0),
      hitCount: Number(entry.hitCount || 0),
      bestRank: Number(entry.bestRank || 0),
      fromPinned: Boolean(entry.fromPinned),
      sourceCategory: entry.sourceCategory || "",
      latestCacheKey: entry.latestCacheKey || "",
      latestAction: entry.latestAction || "",
      latestLabel: entry.latestLabel || "",
      firstSeenAt: entry.firstSeenAt || "",
      lastSeenAt: entry.lastSeenAt || "",
      lowFanRatio: Number(entry.lowFanRatio || 0),
    },
  };
}

/**
 * Post-centric deduplicated 180-Day Viral Post Pool controller (#930).
 * Features:
 * - Zero keyword gate: browses all deduplicated archived posts immediately
 * - Smart View Presets + Compact 2-Row Filter Dock (IME-safe)
 * - Cross-Snapshot Provenance Badge + Chronological History Popover
 * - Batch Triage Bar (Batch Save to Vault / Send to Topic Editor / Export MD & CSV)
 * - L1 Offscreen Page Section Hibernation + L2 Image Bitmap Recycling + Infinite Scroll
 */
export function createArchivePostPoolController({
  savedKeys = new Set(),
  onSavedToVault = null,
  onTrackedAccount = null,
  onOpenRankItem = null,
  onSearchTopic = null,
  onSendToTopicEditor = null,
  onFeedTopicSample = null,
  onJumpToSnapshot = null,
  onViewModeChange = null,
  initialCardSize = "2x",
  initialViewMode = "grid",
  showViewModeSwitcher = true,
} = {}) {
  const st = {
    preset: "all", // all | streak | low_fan | recent_rank | unseen_unsaved | pinned
    platform: "",
    days: 0, // 0 | 7 | 30 | 90
    category: "all", // all | rank | topic
    q: "",
    minLikes: 0, // 0 | 1000 | 5000
    minRatio: 0, // 0 | 1
    sort: "latest", // latest | likes | views | ratio | hits
    viewMode: normalizeViewMode(initialViewMode),
    cardSize: normalizeCardSize(initialCardSize),
    batchMode: false,
    selectedKeys: new Set(),
    batchSaving: false,

    // Paginated server state
    pages: [], // [{ pageIndex, entries }]
    total: 0,
    offset: 0,
    hasMore: false,
    loading: false,
    loadingMore: false,
    error: "",
    loadMoreError: "",
    backfillReady: true,
    facets: {
      byPlatform: {},
      byCategory: {},
      byPreset: {},
    },
    splitSelectedKey: "",
    mounted: false,
  };

  let activeHost = null;
  let reqSeq = 0;
  let searchDebounce = null;
  let composing = false;

  // Persistent DOM shell nodes (search input stays mounted across queries — HP-007)
  let rootEl = null;
  let presetBarEl = null;
  let dockRow1El = null;
  let dockRow2RightEl = null;
  let searchInputEl = null;
  let batchBarEl = null;
  let statusBannerEl = null;
  let feedHostEl = null;
  let sentinelHostEl = null;

  // Virtualization & cleanup registries
  let l1HibernateIO = null;
  let l2ImageIO = null;
  let bottomSentinelIO = null;
  let splitKeyListener = null;
  const hibernatedSections = new WeakMap(); // sectionEl -> liveInnerEl
  const renderedSections = [];
  const saveBtnRegistry = new Map(); // postKey -> Set<HTMLButtonElement>
  const cardNodeRegistry = new Map(); // postKey -> Set<HTMLElement>

  function getScrollRoot() {
    return document.getElementById("main") || null;
  }

  function disconnectObservers() {
    if (l1HibernateIO) {
      l1HibernateIO.disconnect();
      l1HibernateIO = null;
    }
    if (l2ImageIO) {
      l2ImageIO.disconnect();
      l2ImageIO = null;
    }
    if (bottomSentinelIO) {
      bottomSentinelIO.disconnect();
      bottomSentinelIO = null;
    }
    if (splitKeyListener) {
      document.removeEventListener("keydown", splitKeyListener);
      splitKeyListener = null;
    }
  }

  function getAllLoadedEntries() {
    const out = [];
    for (const p of st.pages) {
      for (const entry of p.entries) out.push(entry);
    }
    return out;
  }

  function isEntryVisible(entry) {
    if (st.preset !== "unseen_unsaved") return true;
    const item = entry._normItem || normalizePoolEntryToItem(entry);
    const seen = isCloudItemSeen(item);
    const saved = isItemInSavedKeys(item, entry.postKey, savedKeys);
    return !seen && !saved;
  }

  function getVisibleEntries() {
    const all = getAllLoadedEntries();
    if (st.preset !== "unseen_unsaved") return all;
    return all.filter(isEntryVisible);
  }

  function countLoadedUnseenUnsaved() {
    let n = 0;
    for (const p of st.pages) {
      for (const entry of p.entries) {
        const item = entry._normItem || normalizePoolEntryToItem(entry);
        if (!isCloudItemSeen(item) && !isItemInSavedKeys(item, entry.postKey, savedKeys)) {
          n += 1;
        }
      }
    }
    return n;
  }

  function hasActiveFilters() {
    return Boolean(
      st.preset !== "all"
      || st.platform
      || st.days > 0
      || st.category !== "all"
      || st.q.trim()
      || st.minLikes > 0
      || st.minRatio > 0
      || st.sort !== "latest"
    );
  }

  function resetAllFilters() {
    st.preset = "all";
    st.platform = "";
    st.days = 0;
    st.category = "all";
    st.q = "";
    st.minLikes = 0;
    st.minRatio = 0;
    st.sort = "latest";
    if (searchInputEl && !composing) searchInputEl.value = "";
    paintControls();
    void loadPage({ append: false });
  }

  function markPostSavedUI(entry) {
    const item = entry._normItem || normalizePoolEntryToItem(entry);
    markSavedKeyVariants(savedKeys, item, entry.postKey);
    const btns = saveBtnRegistry.get(entry.postKey);
    if (btns) {
      for (const b of btns) {
        b.disabled = true;
        b.textContent = "✓ 已收藏";
        b.classList.remove("btn-ghost");
      }
    }
    if (st.preset === "unseen_unsaved") {
      renderFeed();
      paintPresetBar();
    }
  }

  function markPostSeenUI(entry) {
    const item = entry._normItem || normalizePoolEntryToItem(entry);
    const newly = markCloudItemSeen(item);
    const nodes = cardNodeRegistry.get(entry.postKey);
    if (nodes) {
      for (const n of nodes) {
        n.classList.remove("is-cloud-fresh");
        n.classList.add("is-cloud-seen");
      }
    }
    if (newly && st.preset === "unseen_unsaved") {
      renderFeed();
      paintPresetBar();
    } else if (newly) {
      paintPresetBar();
    }
  }

  async function saveSinglePost(entry, btnEl) {
    const item = entry._normItem || normalizePoolEntryToItem(entry);
    markPostSeenUI(entry);
    if (isItemInSavedKeys(item, entry.postKey, savedKeys)) return;
    if (btnEl) {
      btnEl.disabled = true;
      btnEl.textContent = "收藏中…";
    }
    try {
      const res = await api("POST", "/api/viral/cloud/save-item", item);
      markPostSavedUI(entry);
      inkFeedback("已收藏到爆款库", { icon: "heart", tone: "seal" });
      if (typeof onSavedToVault === "function") await onSavedToVault(res?.item);
    } catch (err) {
      if (btnEl) {
        btnEl.disabled = false;
        btnEl.textContent = "★ 收藏";
      }
      toast(err?.message || "收藏失败");
    }
  }

  async function batchSaveSelected() {
    if (st.batchSaving) return;
    const all = getVisibleEntries();
    const targets = all.filter((e) => st.selectedKeys.has(e.postKey) && !isItemInSavedKeys(e._normItem, e.postKey, savedKeys));
    if (!targets.length) {
      toast("所选内容均已收藏到爆款库");
      return;
    }
    st.batchSaving = true;
    paintBatchBar();
    let savedCnt = 0;
    let failedCnt = 0;
    const concurrency = 3;
    let cursor = 0;
    const workers = Array.from({ length: Math.min(concurrency, targets.length) }, async () => {
      while (cursor < targets.length) {
        const cur = targets[cursor++];
        try {
          await api("POST", "/api/viral/cloud/save-item", cur._normItem);
          markPostSavedUI(cur);
          savedCnt += 1;
        } catch {
          failedCnt += 1;
        }
      }
    });
    await Promise.all(workers);
    st.batchSaving = false;
    paintBatchBar();
    if (savedCnt > 0 && typeof onSavedToVault === "function") {
      await onSavedToVault(null);
    }
    toast(`✓ 已批量入爆款库 ${savedCnt} 条${failedCnt > 0 ? `（${failedCnt} 条失败）` : ""}`);
  }

  function batchSendSelectedToEditor() {
    if (typeof onSendToTopicEditor !== "function") return;
    const selected = getVisibleEntries().filter((e) => st.selectedKeys.has(e.postKey));
    if (!selected.length) return toast("请先勾选要送往选题主编的爆款");
    onSendToTopicEditor(selected.slice(0, 60).map((e) => {
      const it = e._normItem;
      return {
        id: it.id || e.postKey,
        title: it.title || it.authorName || "",
        summary: it.summary || "",
        platform: it.platform || "",
        sourceUrl: it.sourceUrl || "",
        authorName: it.authorName || "",
        likes: Number(it.metrics?.likes || 0) || 0,
        collects: Number(it.metrics?.collects || 0) || 0,
        views: Number(it.metrics?.views || 0) || 0,
        comments: Number(it.metrics?.comments || 0) || 0,
      };
    }));
  }

  function batchExportSelected(fmt) {
    const selected = getVisibleEntries().filter((e) => st.selectedKeys.has(e.postKey));
    if (!selected.length) return toast("请先勾选要导出的爆款");
    exportArchiveItems(selected.map((e) => e._normItem), fmt, "180天爆款池精选");
  }

  function openEntryDetail(entry) {
    markPostSeenUI(entry);
    const vis = getVisibleEntries();
    const normList = vis.map((e) => e._normItem);
    const idx = vis.findIndex((e) => e.postKey === entry.postKey);
    const targetItem = entry._normItem;
    if (typeof onOpenRankItem === "function") {
      void onOpenRankItem(targetItem, {
        items: normList.length ? normList : [targetItem],
        index: idx >= 0 ? idx : 0,
        source: "archive",
        onItemSaved: () => markPostSavedUI(entry),
      });
    } else {
      const ext = resolveExternalPostLink(targetItem);
      if (ext?.url) openURL(ext.url);
    }
  }

  function buildProvenanceRow(entry) {
    const chips = [];
    const consec = Number(entry.consecutiveDays || 0);
    const archCnt = Number(entry.archiveCount || 0);
    const bestRank = Number(entry.bestRank || 0);

    const openPop = (ev) => {
      ev.stopPropagation();
      openProvenancePopover(ev.currentTarget, entry, { onJumpToSnapshot });
    };

    if (consec >= 2) {
      chips.push(el("button", {
        type: "button",
        class: "vr-ap-prov-pill is-streak",
        title: `连续 ${consec} 天出现在历史榜单中，点击查看全部出没轨迹`,
        onClick: openPop,
      }, `🔥 连榜 ${consec} 天`));
    } else if (archCnt >= 2) {
      chips.push(el("button", {
        type: "button",
        class: "vr-ap-prov-pill is-multi",
        title: `在 ${archCnt} 份历史档案中出现过，点击查看出没轨迹`,
        onClick: openPop,
      }, `📦 见于 ${archCnt} 份档案`));
    } else if (entry.latestLabel || entry.latestAction) {
      const rawLbl = String(entry.latestLabel || "").trim();
      const lbl = (rawLbl && !rawLbl.includes("."))
        ? rawLbl
        : (ARCHIVE_ACTION_LABELS[entry.latestAction] || rawLbl || "历史快照");
      chips.push(el("button", {
        type: "button",
        class: "vr-ap-prov-pill is-single",
        title: `来自「${lbl}」，点击查看所属快照`,
        onClick: openPop,
      }, `📦 ${lbl}`));
    }

    if (bestRank > 0) {
      chips.push(el("button", {
        type: "button",
        class: "vr-ap-prov-pill is-rank",
        title: `历史最高排名第 ${bestRank} 名，点击查看轨迹`,
        onClick: openPop,
      }, `🏆 最高 #${bestRank}`));
    }

    if (entry.fromPinned) {
      chips.push(el("span", { class: "vr-ap-mini-tag is-pin", title: "来自已置顶档案" }, "★ 置顶"));
    }

    if (!chips.length) return null;
    return el("div", { class: "vr-ap-prov-strip" }, ...chips);
  }

  function registerSaveBtn(postKey, btn) {
    let set = saveBtnRegistry.get(postKey);
    if (!set) {
      set = new Set();
      saveBtnRegistry.set(postKey, set);
    }
    set.add(btn);
  }

  function registerCardNode(postKey, node) {
    let set = cardNodeRegistry.get(postKey);
    if (!set) {
      set = new Set();
      cardNodeRegistry.set(postKey, set);
    }
    set.add(node);
  }

  function buildSaveBtn(entry, { primary = false } = {}) {
    const saved = isItemInSavedKeys(entry._normItem, entry.postKey, savedKeys);
    const btn = el("button", {
      type: "button",
      class: "btn btn-sm" + (saved ? "" : (primary ? " btn-primary" : " btn-ghost")),
      disabled: saved,
      onClick: (ev) => {
        ev.stopPropagation();
        void saveSinglePost(entry, btn);
      },
    }, saved ? "✓ 已收藏" : "★ 收藏");
    registerSaveBtn(entry.postKey, btn);
    return btn;
  }

  function buildTrackAction(it) {
    const accName = it.authorName || "";
    const canTrack = Boolean(accName && (it.platform === "wechat_article" || it.platform === "wechat_channels"));
    if (!canTrack) return null;
    return {
      label: `＋ 追踪作者「${accName.slice(0, 12)}」`,
      onClick: async () => {
        try {
          await api("POST", "/api/viral/cloud/accounts", {
            platform: it.platform,
            name: accName,
            account: it.authorId || "",
            avatarUrl: it.authorAvatar || "",
            group: it.category || "",
          });
          inkFeedback("已加入对标雷达", { tone: "seal" });
          if (typeof onTrackedAccount === "function") await onTrackedAccount();
        } catch (err) {
          toast(err?.message || "追踪失败");
        }
      },
    };
  }

  function buildMoreMenu(entry) {
    const it = entry._normItem;
    const ext = resolveExternalPostLink(it);
    const trackAct = buildTrackAction(it);
    return createViralMoreMenu({
      label: "⋯",
      title: "更多操作",
      btnClass: "btn btn-sm btn-ghost vr-card-more-btn",
      items: [
        entry.latestCacheKey && typeof onJumpToSnapshot === "function"
          ? {
              label: "🗂 查看最近所属快照",
              onClick: () => onJumpToSnapshot({ cacheKey: entry.latestCacheKey }),
            }
          : null,
        trackAct,
        typeof onSearchTopic === "function"
          ? { label: "🔍 搜同款选题", onClick: () => onSearchTopic(it) }
          : null,
        typeof onFeedTopicSample === "function"
          ? {
              label: "🧪 喂给选题主编当训练样例",
              onClick: () => onFeedTopicSample({
                sourceType: "cloud",
                sourceId: it.id || entry.postKey,
                platform: it.platform || "",
                title: it.title || "",
                content: it.summary || "",
                sourceUrl: it.sourceUrl || "",
                coverUrl: it.coverUrl || "",
              }),
            }
          : null,
        ext ? { label: ext.label || "↗ 打开原帖", title: ext.title, onClick: () => openURL(ext.url) } : null,
      ],
    });
  }

  function buildBatchCheckbox(entry) {
    if (!st.batchMode) return null;
    const checked = st.selectedKeys.has(entry.postKey);
    const cb = el("input", {
      type: "checkbox",
      class: "vr-ap-batch-cb",
      checked,
      "aria-label": `选择 ${entry.title || "该条爆款"}`,
      onClick: (ev) => ev.stopPropagation(),
      onChange: (ev) => {
        if (ev.currentTarget.checked) st.selectedKeys.add(entry.postKey);
        else st.selectedKeys.delete(entry.postKey);
        const nodes = cardNodeRegistry.get(entry.postKey);
        if (nodes) {
          for (const n of nodes) n.classList.toggle("is-batch-selected", ev.currentTarget.checked);
        }
        paintBatchBar();
      },
    });
    return el("label", {
      class: "vr-ap-batch-cb-wrap",
      onClick: (ev) => ev.stopPropagation(),
    }, cb);
  }

  function ensureShell(hostEl) {
    if (!hostEl || !hostEl.isConnected) return false;
    if (rootEl && rootEl.parentElement === hostEl) return true;
    clear(hostEl);

    presetBarEl = el("div", { class: "vr-ap-preset-bar", role: "tablist", "aria-label": "爆款池快捷视角" });
    dockRow1El = el("div", { class: "vr-filter-subrow vr-ap-dock-row1" });

    searchInputEl = el("input", {
      type: "search",
      class: "input vr-ap-search-input",
      placeholder: "搜索全部历史爆款标题、作者、关键词…",
      value: st.q,
      "aria-label": "搜索全部历史爆款",
    });

    const queueSearch = (val) => {
      st.q = val;
      clearTimeout(searchDebounce);
      searchDebounce = setTimeout(() => {
        if (activeHost && activeHost.isConnected && !composing) {
          paintDockRow2Right();
          void loadPage({ append: false });
        }
      }, 260);
    };

    searchInputEl.addEventListener("compositionstart", () => {
      composing = true;
      clearTimeout(searchDebounce);
    });
    searchInputEl.addEventListener("compositionend", () => {
      composing = false;
      queueSearch(String(searchInputEl.value || ""));
    });
    searchInputEl.addEventListener("input", (e) => {
      if (e.isComposing || composing) return;
      queueSearch(String(searchInputEl.value || ""));
    });
    searchInputEl.addEventListener("keydown", (e) => {
      if (e.isComposing || composing || e.keyCode === 229) return;
      if (e.key === "Enter") {
        e.preventDefault();
        clearTimeout(searchDebounce);
        st.q = String(searchInputEl.value || "");
        void loadPage({ append: false });
      } else if (e.key === "Escape" && searchInputEl.value) {
        e.preventDefault();
        searchInputEl.value = "";
        st.q = "";
        clearTimeout(searchDebounce);
        paintDockRow2Right();
        void loadPage({ append: false });
      }
    });

    dockRow2RightEl = el("div", { class: "vr-ap-dock-row2-right" });
    const dockRow2 = el("div", { class: "vr-filter-subrow vr-ap-dock-row2" },
      el("div", { class: "vr-ap-search-wrap" }, searchInputEl),
      dockRow2RightEl
    );

    const filterDockEl = el("div", { class: "vr-filter-dock vr-ap-dock" }, dockRow1El, dockRow2);

    batchBarEl = el("div", { class: "vr-ap-batch-bar", hidden: true });
    statusBannerEl = el("div", { class: "vr-ap-status-banner", hidden: true });
    feedHostEl = el("div", { class: "vr-ap-feed-host col" });
    sentinelHostEl = el("div", { class: "vr-ap-sentinel-host" });

    rootEl = el("div", { class: "vr-ap-root col" },
      presetBarEl,
      filterDockEl,
      batchBarEl,
      statusBannerEl,
      feedHostEl,
      sentinelHostEl
    );
    hostEl.append(rootEl);
    return true;
  }

  function paintPresetBar() {
    if (!presetBarEl) return;
    clear(presetBarEl);
    const byPreset = st.facets?.byPreset || {};
    const unseenUnsavedCnt = countLoadedUnseenUnsaved();

    for (const p of POOL_PRESETS) {
      const isAct = st.preset === p.id;
      let cntText = null;
      if (p.facetKey && byPreset[p.facetKey] !== undefined) {
        cntText = String(Number(byPreset[p.facetKey] || 0));
      } else if (p.id === "unseen_unsaved" && st.pages.length > 0) {
        cntText = `${unseenUnsavedCnt}${st.hasMore ? "+" : ""}`;
      }
      presetBarEl.append(
        el("button", {
          type: "button",
          role: "tab",
          "aria-selected": String(isAct),
          class: "vr-ap-preset-pill" + (isAct ? " is-active" : ""),
          title: p.title || undefined,
          onClick: () => {
            if (st.preset === p.id) return;
            const prevPreset = st.preset;
            st.preset = p.id;
            paintPresetBar();
            paintDockRow2Right();
            const bothBasePool = (prevPreset === "all" || prevPreset === "unseen_unsaved")
              && (p.id === "all" || p.id === "unseen_unsaved");
            if (bothBasePool && st.pages.length > 0) {
              renderFeed();
            } else {
              void loadPage({ append: false });
            }
          },
        },
          p.label,
          cntText !== null ? el("span", { class: "vr-ap-pill-cnt" }, cntText) : null
        )
      );
    }
  }

  function paintDockRow1() {
    if (!dockRow1El) return;
    clear(dockRow1El);
    const byPlat = st.facets?.byPlatform || {};
    const byCat = st.facets?.byCategory || {};

    // Build platform list: core set + any extra present platform from server facets
    const platDefs = [...CORE_PLATFORMS];
    const knownPlatIds = new Set(platDefs.map((x) => x.id));
    for (const [pk, cnt] of Object.entries(byPlat)) {
      if (!pk || knownPlatIds.has(pk) || Number(cnt || 0) <= 0) continue;
      platDefs.push({ id: pk, label: CLOUD_PLATFORM_LABELS[pk] || pk });
    }

    const totalPlatCount = Object.values(byPlat).reduce((a, b) => a + Number(b || 0), 0);

    const platGroup = el("div", { class: "vr-seg-group vr-ap-plat-seg", role: "group", "aria-label": "平台筛选" },
      ...platDefs.map((p) => {
        const cnt = p.id === "" ? (totalPlatCount || null) : (byPlat[p.id] !== undefined ? Number(byPlat[p.id]) : null);
        const active = st.platform === p.id;
        return el("button", {
          type: "button",
          class: "vr-seg-btn" + (active ? " is-active" : ""),
          "aria-pressed": String(active),
          onClick: () => {
            if (st.platform === p.id) return;
            st.platform = p.id;
            paintDockRow1();
            paintDockRow2Right();
            void loadPage({ append: false });
          },
        },
          p.label,
          cnt !== null && cnt > 0 ? el("span", { class: "vr-ap-seg-cnt" }, String(cnt)) : null
        );
      })
    );

    const timeGroup = el("div", { class: "vr-seg-group", role: "group", "aria-label": "时间窗口" },
      ...TIME_WINDOWS.map((tw) => {
        const active = st.days === tw.days;
        return el("button", {
          type: "button",
          class: "vr-seg-btn" + (active ? " is-active" : ""),
          "aria-pressed": String(active),
          onClick: () => {
            if (st.days === tw.days) return;
            st.days = tw.days;
            paintDockRow1();
            paintDockRow2Right();
            void loadPage({ append: false });
          },
        }, tw.label);
      })
    );

    const srcGroup = el("div", { class: "vr-seg-group", role: "group", "aria-label": "来源类型" },
      ...SOURCE_CATEGORIES.map((sc) => {
        const active = st.category === sc.id;
        const cnt = sc.id !== "all" && byCat[sc.id] !== undefined ? Number(byCat[sc.id]) : null;
        return el("button", {
          type: "button",
          class: "vr-seg-btn" + (active ? " is-active" : ""),
          "aria-pressed": String(active),
          onClick: () => {
            if (st.category === sc.id) return;
            st.category = sc.id;
            paintDockRow1();
            paintDockRow2Right();
            void loadPage({ append: false });
          },
        },
          sc.label,
          cnt !== null && cnt > 0 ? el("span", { class: "vr-ap-seg-cnt" }, String(cnt)) : null
        );
      })
    );

    dockRow1El.append(
      el("div", { class: "vr-ctrl-group" }, platGroup),
      el("div", { class: "vr-ctrl-group" }, timeGroup, srcGroup)
    );
  }

  function paintDockRow2Right() {
    if (!dockRow2RightEl) return;
    clear(dockRow2RightEl);

    // Metric threshold chips
    const thresholdGroup = el("div", { class: "vr-ctrl-group", role: "group", "aria-label": "数据门槛" },
      el("button", {
        type: "button",
        class: "vr-cloud-filter-pill" + (st.minLikes === 1000 ? " is-active" : ""),
        "aria-pressed": String(st.minLikes === 1000),
        onClick: () => {
          st.minLikes = st.minLikes === 1000 ? 0 : 1000;
          paintDockRow2Right();
          void loadPage({ append: false });
        },
      }, "赞 ≥ 1千"),
      el("button", {
        type: "button",
        class: "vr-cloud-filter-pill" + (st.minLikes === 5000 ? " is-active" : ""),
        "aria-pressed": String(st.minLikes === 5000),
        onClick: () => {
          st.minLikes = st.minLikes === 5000 ? 0 : 5000;
          paintDockRow2Right();
          void loadPage({ append: false });
        },
      }, "赞 ≥ 5千"),
      el("button", {
        type: "button",
        class: "vr-cloud-filter-pill" + (st.minRatio >= 1 ? " is-active" : ""),
        "aria-pressed": String(st.minRatio >= 1),
        onClick: () => {
          st.minRatio = st.minRatio >= 1 ? 0 : 1;
          paintDockRow2Right();
          void loadPage({ append: false });
        },
      }, "赞粉比 ≥ 1x")
    );

    // 1-Click Sort segmented control
    const sortGroup = el("div", { class: "vr-seg-group", role: "group", "aria-label": "排序方式" },
      ...SORT_OPTIONS.map((opt) => {
        const active = st.sort === opt.id;
        return el("button", {
          type: "button",
          class: "vr-seg-btn" + (active ? " is-active" : ""),
          "aria-pressed": String(active),
          onClick: () => {
            if (st.sort === opt.id) return;
            st.sort = opt.id;
            paintDockRow2Right();
            void loadPage({ append: false });
          },
        }, opt.label);
      })
    );

    const visCount = st.preset === "unseen_unsaved" ? getVisibleEntries().length : st.total;
    const hitPill = el("span", { class: "vr-cloud-hit-pill" }, `共 ${visCount} 条`);

    const resetBtn = hasActiveFilters()
      ? el("button", {
          type: "button",
          class: "vr-cloud-reset-btn",
          title: "清空全部筛选条件",
          onClick: () => resetAllFilters(),
        }, "× 重置")
      : null;

    const viewSwitcher = showViewModeSwitcher
      ? el("div", { class: "vr-cloud-view-seg", role: "group", "aria-label": "视图切换" },
          ...[
            ["grid", "瀑布流"],
            ["list", "列表"],
            ["split", "分栏速读"],
          ].map(([m, lbl]) => el("button", {
            type: "button",
            class: "vr-cloud-view-btn" + (st.viewMode === m ? " is-active" : ""),
            "aria-pressed": String(st.viewMode === m),
            onClick: () => {
              if (st.viewMode === m) return;
              st.viewMode = m;
              paintDockRow2Right();
              renderFeed();
              if (typeof onViewModeChange === "function") onViewModeChange(m);
            },
          }, lbl))
        )
      : null;

    const batchToggleBtn = el("button", {
      type: "button",
      class: "btn btn-sm" + (st.batchMode ? " btn-primary" : " btn-ghost"),
      "aria-pressed": String(st.batchMode),
      onClick: () => {
        st.batchMode = !st.batchMode;
        if (!st.batchMode) st.selectedKeys.clear();
        paintDockRow2Right();
        paintBatchBar();
        renderFeed();
      },
    }, st.batchMode ? "退出批量" : "☑ 批量管理");

    dockRow2RightEl.append(
      ...[thresholdGroup, sortGroup, hitPill, resetBtn, viewSwitcher, batchToggleBtn].filter(Boolean)
    );
  }

  function paintBatchBar() {
    if (!batchBarEl) return;
    if (!st.batchMode) {
      batchBarEl.hidden = true;
      clear(batchBarEl);
      return;
    }
    batchBarEl.hidden = false;
    clear(batchBarEl);
    const loadedVis = getVisibleEntries();
    const selCount = loadedVis.filter((e) => st.selectedKeys.has(e.postKey)).length;
    const allSelected = loadedVis.length > 0 && selCount === loadedVis.length;

    batchBarEl.append(
      el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
        el("button", {
          type: "button",
          class: "btn btn-sm",
          disabled: loadedVis.length === 0,
          onClick: () => {
            if (allSelected) {
              for (const e of loadedVis) st.selectedKeys.delete(e.postKey);
            } else {
              for (const e of loadedVis) st.selectedKeys.add(e.postKey);
            }
            paintBatchBar();
            renderFeed();
          },
        }, allSelected ? "取消全选" : `全选已加载 (${loadedVis.length})`),
        el("span", { class: "vr-cloud-hit-pill" }, `已选 ${selCount} 条`)
      ),
      el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          disabled: selCount === 0 || st.batchSaving,
          onClick: () => void batchSaveSelected(),
        }, st.batchSaving ? "正在批量收藏…" : "★ 批量入爆款库（永久保存）"),
        typeof onSendToTopicEditor === "function"
          ? el("button", {
              type: "button",
              class: "btn btn-sm",
              disabled: selCount === 0,
              onClick: () => batchSendSelectedToEditor(),
            }, "🎯 批量送选题主编")
          : null,
        el("button", {
          type: "button",
          class: "btn btn-sm btn-ghost",
          disabled: selCount === 0,
          onClick: () => batchExportSelected("md"),
        }, "⬇ 导出 MD"),
        el("button", {
          type: "button",
          class: "btn btn-sm btn-ghost",
          disabled: selCount === 0,
          onClick: () => batchExportSelected("csv"),
        }, "⬇ 导出 CSV")
      )
    );
  }

  function paintStatusBanner() {
    if (!statusBannerEl) return;
    clear(statusBannerEl);
    if (!st.backfillReady) {
      statusBannerEl.hidden = false;
      statusBannerEl.append(
        el("div", { class: "vr-ap-backfill-note" },
          el("span", null, "正在后台为历史档案建立去重索引，部分早期记录将在几秒后自动补齐…"),
          el("button", {
            type: "button",
            class: "btn btn-sm btn-ghost",
            onClick: () => void loadPage({ append: false }),
          }, "↻ 刷新索引")
        )
      );
      return;
    }
    statusBannerEl.hidden = true;
  }

  function paintControls() {
    paintPresetBar();
    paintDockRow1();
    paintDockRow2Right();
    paintBatchBar();
    paintStatusBanner();
  }

  function setupL2ImageObserver() {
    if (l2ImageIO) l2ImageIO.disconnect();
    if (typeof IntersectionObserver === "undefined") return;
    l2ImageIO = new IntersectionObserver((entries) => {
      if (!feedHostEl || !feedHostEl.isConnected) {
        l2ImageIO?.disconnect();
        return;
      }
      for (const ioEntry of entries) {
        const img = ioEntry.target;
        const stored = img.dataset.src || "";
        if (!stored) continue;
        if (ioEntry.isIntersecting) {
          if (img.getAttribute("src") !== stored) img.src = stored;
        } else if (img.dataset.sized === "1" && img.getAttribute("src")) {
          img.removeAttribute("src");
        }
      }
    }, { root: getScrollRoot(), rootMargin: "1500px 0px 1500px 0px" });
  }

  function observeImagesIn(container) {
    if (!l2ImageIO || !container) return;
    container.querySelectorAll("img.vr-ap-recycle-img").forEach((img) => l2ImageIO.observe(img));
  }

  function setupL1HibernateObserver() {
    if (l1HibernateIO) l1HibernateIO.disconnect();
    if (typeof IntersectionObserver === "undefined") return;
    l1HibernateIO = new IntersectionObserver((entries) => {
      if (!feedHostEl || !feedHostEl.isConnected) {
        l1HibernateIO?.disconnect();
        return;
      }
      for (const ioEntry of entries) {
        const sec = ioEntry.target;
        const isHib = sec.dataset.hibernated === "1";
        if (ioEntry.isIntersecting) {
          if (isHib) {
            const inner = hibernatedSections.get(sec);
            if (inner) {
              sec.appendChild(inner);
              sec.style.minHeight = "";
              sec.dataset.hibernated = "0";
              observeImagesIn(inner);
              const grid = inner.querySelector(".vr-cloud-masonry");
              if (grid && typeof grid.relayout === "function") grid.relayout();
            }
          }
        } else if (!isHib && sec.firstElementChild && renderedSections.length > 2) {
          const h = Math.round(sec.getBoundingClientRect().height);
          if (h > 120) {
            const inner = sec.firstElementChild;
            hibernatedSections.set(sec, inner);
            sec.style.minHeight = `${h}px`;
            sec.dataset.hibernated = "1";
            sec.removeChild(inner);
          }
        }
      }
    }, { root: getScrollRoot(), rootMargin: "2200px 0px 2200px 0px" });
  }

  function buildMasonryCard(entry, onRelayout) {
    const it = entry._normItem;
    const m = it.metrics || {};
    const lf = computeLowFanSignal(it);
    const seen = isCloudItemSeen(it);
    const selected = st.batchMode && st.selectedKeys.has(entry.postKey);
    const plat = String(it.platform || "").toLowerCase();
    const ratioCls = (plat === "wechat_article" || plat === "rss" || plat === "youtube" || plat === "bilibili")
      ? "is-ratio-wide"
      : ((plat === "xiaohongshu" || plat === "douyin" || plat === "wechat_channels") ? "is-ratio-portrait" : "is-ratio-std");

    const mediaBox = el("div", {
      class: `vr-rank-card-media ${ratioCls}` + (it.coverUrl ? "" : " is-textcover"),
    },
      buildBatchCheckbox(entry),
      el("div", { class: "vr-rank-card-tags" },
        lf.badge ? el("span", { class: "vr-rank-tag is-lowfan" }, lf.badge) : null,
        it.contentType === "video" ? el("span", { class: "vr-rank-tag" }, "▶ 视频") : null,
        it.platform ? el("span", { class: "vr-rank-tag" }, CLOUD_PLATFORM_LABELS[it.platform] || it.platform) : null
      )
    );

    if (it.coverUrl) {
      const src = viralCoverImg(it.coverUrl, 520);
      mediaBox.append(
        el("img", {
          class: "vr-rank-card-img vr-ap-recycle-img",
          src,
          alt: "",
          loading: "lazy",
          dataset: { src, sized: "0" },
          "data-local-fallback": "1",
          onLoad: (e) => {
            e.currentTarget.dataset.sized = "1";
            if (typeof onRelayout === "function") onRelayout();
          },
          onError: (e) => {
            mediaBox.classList.add("is-textcover");
            e.currentTarget.replaceWith(
              el("div", { class: "vr-rank-card-textcover" },
                el("span", { class: "vr-rank-card-textcover-q" }, (it.title || it.summary || "爆款内容").slice(0, 68)),
                it.authorName ? el("span", { class: "muted", style: { fontSize: "11px" } }, `@${it.authorName}`) : null
              )
            );
            if (typeof onRelayout === "function") onRelayout();
          },
        })
      );
    } else {
      mediaBox.append(
        el("div", { class: "vr-rank-card-textcover" },
          el("span", { class: "vr-rank-card-textcover-q" }, (it.title || it.summary || "爆款内容").slice(0, 68)),
          it.authorName ? el("span", { class: "muted", style: { fontSize: "11px" } }, `@${it.authorName}`) : null
        )
      );
    }

    const metricChips = [
      m.views ? el("span", { class: "vr-rank-metric" }, `阅读 ${fmtShortNum(m.views)}`) : null,
      m.likes ? el("span", { class: "vr-rank-metric" }, `赞 ${fmtShortNum(m.likes)}`) : null,
      m.collects ? el("span", { class: "vr-rank-metric" }, `藏 ${fmtShortNum(m.collects)}`) : null,
      m.comments ? el("span", { class: "vr-rank-metric" }, `评 ${fmtShortNum(m.comments)}`) : null,
      lf.hasFollowers ? el("span", { class: "vr-rank-metric" + (lf.isLowFan ? " is-lowfan" : "") }, `粉 ${fmtShortNum(lf.followers)}`) : null,
      entry.lowFanRatio >= 0.25 && !lf.badge ? el("span", { class: "vr-rank-metric is-outlier" }, `赞粉比 ${Number(entry.lowFanRatio).toFixed(1)}x`) : null,
    ].filter(Boolean);

    const summaryText = dedupSummaryText(it.title, it.summary);
    const agoText = fmtRelativeAgo(entry.lastSeenAt || entry.publishedAt);

    const card = el("article", {
      class: "vr-rank-card vr-ap-card" + (seen ? " is-cloud-seen" : " is-cloud-fresh") + (lf.isLowFan ? " is-lowfan-hit" : "") + (selected ? " is-batch-selected" : ""),
      tabIndex: 0,
      onClick: (ev) => {
        if (ev.target.closest("button, a, input, label, .vr-more-wrap")) return;
        openEntryDetail(entry);
      },
      onKeydown: (ev) => {
        if (ev.isComposing || ev.keyCode === 229) return;
        if ((ev.key === "Enter" || ev.key === " ") && ev.target === ev.currentTarget) {
          ev.preventDefault();
          openEntryDetail(entry);
        }
      },
    },
      mediaBox,
      el("div", { class: "vr-rank-card-body col" },
        buildProvenanceRow(entry),
        el("div", { class: "vr-cloud-card-statebar" },
          seen
            ? el("span", { class: "vr-cloud-seen-pill" }, "已看")
            : el("span", { class: "vr-fresh-pill is-unseen" }, "未看"),
          agoText ? el("span", { class: "vr-cloud-time-badge", title: fmtTimeShort(entry.lastSeenAt) }, `最近 ${agoText}`) : null
        ),
        el("strong", { class: "vr-rank-card-title", title: it.title || "" }, it.title || it.authorName || "未命名内容"),
        summaryText ? el("p", { class: "vr-rank-card-summary" }, summaryText) : null,
        metricChips.length ? el("div", { class: "vr-rank-card-metrics" }, ...metricChips) : null,
        el("div", { class: "vr-rank-card-foot" },
          el("div", { class: "vr-rank-card-author" },
            it.authorName ? el("span", { title: it.authorName }, `@${it.authorName}`) : el("span", null, CLOUD_PLATFORM_LABELS[it.platform] || "历史爆款")
          ),
          el("div", { class: "vr-rank-card-acts" },
            buildSaveBtn(entry),
            buildMoreMenu(entry)
          )
        )
      )
    );
    registerCardNode(entry.postKey, card);
    return card;
  }

  function buildListRow(entry, globalIdx) {
    const it = entry._normItem;
    const m = it.metrics || {};
    const lf = computeLowFanSignal(it);
    const seen = isCloudItemSeen(it);
    const selected = st.batchMode && st.selectedKeys.has(entry.postKey);
    const thumbSrc = it.coverUrl || it.authorAvatar || "";
    const thumbEl = thumbSrc
      ? el("img", {
          class: "vr-cloud-list-thumb vr-ap-recycle-img",
          src: viralCoverImg(thumbSrc, 520),
          alt: "",
          loading: "lazy",
          dataset: { src: viralCoverImg(thumbSrc, 520), sized: "0" },
          "data-local-fallback": "1",
          onLoad: (e) => { e.currentTarget.dataset.sized = "1"; },
          onError: (e) => e.currentTarget.replaceWith(el("span", { class: "vr-cloud-list-thumb-fb" }, CLOUD_PLATFORM_LABELS[it.platform] || "#")),
        })
      : el("span", { class: "vr-cloud-list-thumb-fb" }, CLOUD_PLATFORM_LABELS[it.platform] || "#");

    const numCell = (val) => el("span", { class: "vr-cloud-list-num" + (val ? "" : " is-muted") }, val ? fmtShortNum(val) : "—");
    const row = el("article", {
      class: "vr-cloud-list-row vr-ap-list-row" + (seen ? " is-cloud-seen" : " is-cloud-fresh") + (selected ? " is-batch-selected" : ""),
      onClick: (ev) => {
        if (ev.target.closest("button, a, input, label, .vr-more-wrap")) return;
        openEntryDetail(entry);
      },
    },
      el("div", { class: "row", style: { gap: "4px", alignItems: "center" } },
        buildBatchCheckbox(entry),
        el("span", { class: "muted", style: { fontSize: "12px", fontVariantNumeric: "tabular-nums" } }, String(globalIdx + 1))
      ),
      thumbEl,
      el("div", { class: "vr-cloud-list-titlebox" },
        el("span", { class: "vr-cloud-list-title", title: it.title || "" }, it.title || it.authorName || "未命名"),
        buildProvenanceRow(entry)
      ),
      el("div", { class: "vr-cloud-list-author" },
        el("strong", { title: it.authorName || "" }, it.authorName ? `@${it.authorName}` : "—"),
        el("span", null, lf.hasFollowers ? `粉 ${fmtShortNum(lf.followers)}` : (CLOUD_PLATFORM_LABELS[it.platform] || "—"))
      ),
      numCell(m.views),
      numCell(m.likes),
      numCell(m.collects),
      numCell(m.comments),
      numCell(m.shares),
      el("div", { class: "vr-cloud-list-acts" },
        buildSaveBtn(entry),
        el("button", {
          type: "button",
          class: "btn btn-sm btn-ghost",
          onClick: (ev) => { ev.stopPropagation(); openEntryDetail(entry); },
        }, "详情"),
        buildMoreMenu(entry)
      )
    );
    registerCardNode(entry.postKey, row);
    return row;
  }

  function renderPageSection(pageObj, baseIdx) {
    const entries = st.preset === "unseen_unsaved" ? pageObj.entries.filter(isEntryVisible) : pageObj.entries;
    if (!entries.length) return null;

    const sectionEl = el("div", {
      class: "vr-ap-page-section",
      dataset: { pageIdx: String(pageObj.pageIndex), hibernated: "0" },
    });

    if (st.viewMode === "list") {
      const inner = el("div", { class: "vr-cloud-list vr-ap-list-section" });
      if (baseIdx === 0) {
        inner.append(
          el("div", { class: "vr-cloud-list-head" },
            el("span", null, "#"),
            el("span", null, "封面"),
            el("span", null, "标题 / 出没轨迹"),
            el("span", null, "作者 / 粉丝"),
            el("span", { class: "is-num" }, "阅读"),
            el("span", { class: "is-num" }, "赞"),
            el("span", { class: "is-num" }, "藏"),
            el("span", { class: "is-num" }, "评"),
            el("span", { class: "is-num" }, "转"),
            el("span", { style: { textAlign: "right" } }, "操作")
          )
        );
      }
      entries.forEach((entry, i) => inner.append(buildListRow(entry, baseIdx + i)));
      sectionEl.append(inner);
      observeImagesIn(inner);
    } else {
      const gridEl = masonry({
        class: "vr-cloud-masonry",
        dataset: { cardSize: st.cardSize },
      });
      const cards = entries.map((entry) => buildMasonryCard(entry, () => gridEl.relayout?.()));
      gridEl.append(...cards);
      const inner = el("div", { class: "vr-ap-grid-section" }, gridEl);
      sectionEl.append(inner);
      gridEl.relayout?.();
      observeImagesIn(inner);
    }

    renderedSections.push(sectionEl);
    if (l1HibernateIO) l1HibernateIO.observe(sectionEl);
    return sectionEl;
  }

  function renderSplitMode(allVis) {
    let activeIdx = allVis.findIndex((e) => e.postKey === st.splitSelectedKey);
    if (activeIdx < 0) activeIdx = 0;
    st.splitSelectedKey = allVis[activeIdx]?.postKey || "";

    const leftListEl = el("div", { class: "vr-cloud-split-list", role: "listbox", "aria-label": "爆款池速读列表" });
    const rightReaderEl = el("aside", { class: "vr-cloud-split-reader", "aria-live": "polite" });
    const splitWrap = el("div", { class: "vr-cloud-split" }, leftListEl, rightReaderEl);
    const leftRowEls = [];
    let activeSaveBtn = null;

    const selectIdx = (nextIdx, { scrollIntoView = false } = {}) => {
      const clamped = Math.max(0, Math.min(allVis.length - 1, nextIdx));
      activeIdx = clamped;
      const cur = allVis[activeIdx];
      st.splitSelectedKey = cur?.postKey || "";
      if (cur) markPostSeenUI(cur);
      leftRowEls.forEach((r, i) => {
        const isAct = i === activeIdx;
        r.classList.toggle("is-active", isAct);
        r.setAttribute("aria-selected", String(isAct));
        if (isAct && scrollIntoView) r.scrollIntoView({ block: "nearest" });
      });
      paintReader();
    };

    const paintReader = () => {
      clear(rightReaderEl);
      const entry = allVis[activeIdx];
      if (!entry) return;
      const it = entry._normItem;
      const m = it.metrics || {};
      const lf = computeLowFanSignal(it);
      const ext = resolveExternalPostLink(it);
      const saveBtn = buildSaveBtn(entry, { primary: true });
      activeSaveBtn = saveBtn;

      const metricBoxes = [
        { lbl: "阅读 / 播放", val: m.views ? fmtShortNum(m.views) : "—" },
        { lbl: "点赞", val: m.likes ? fmtShortNum(m.likes) : "—" },
        { lbl: "收藏", val: m.collects ? fmtShortNum(m.collects) : "—" },
        { lbl: "评论", val: m.comments ? fmtShortNum(m.comments) : "—" },
        { lbl: "转发", val: m.shares ? fmtShortNum(m.shares) : "—" },
        { lbl: "作者粉丝", val: lf.hasFollowers ? fmtShortNum(lf.followers) : "—" },
      ];
      if (entry.lowFanRatio > 0) {
        metricBoxes.push({ lbl: "赞粉比", val: `${Number(entry.lowFanRatio).toFixed(2)}x`, highlight: entry.lowFanRatio >= 0.25 });
      }

      const summaryText = dedupSummaryText(it.title, it.summary);

      rightReaderEl.append(
        ...[
          el("div", { class: "vr-cloud-split-nav" },
            el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
              el("strong", { style: { fontSize: "12.5px", fontVariantNumeric: "tabular-nums" } }, `${activeIdx + 1} / ${allVis.length}`),
              el("button", { type: "button", class: "btn btn-sm", disabled: activeIdx <= 0, onClick: () => selectIdx(activeIdx - 1, { scrollIntoView: true }) }, "← 上一条"),
              el("button", { type: "button", class: "btn btn-sm", disabled: activeIdx >= allVis.length - 1, onClick: () => selectIdx(activeIdx + 1, { scrollIntoView: true }) }, "下一条 →")
            ),
            el("span", { class: "muted", style: { fontSize: "11.5px" } }, "J/K 切条 · S 收藏 · Enter 详情")
          ),
          buildProvenanceRow(entry),
          el("h3", { class: "vr-cloud-split-title" }, it.title || it.authorName || "未命名"),
          it.coverUrl
            ? el("div", { class: "vr-cloud-split-cover-wrap" },
                el("img", { class: "vr-cloud-split-cover", src: viralCoverImg(it.coverUrl), alt: "", "data-local-fallback": "1" })
              )
            : null,
          summaryText ? el("p", { class: "vr-cloud-split-summary" }, summaryText) : null,
          el("div", { class: "vr-cloud-split-metrics" },
            ...metricBoxes.map((b) => el("div", { class: "vr-cloud-split-metric-box" + (b.highlight ? " is-highlight" : "") },
              el("span", null, b.lbl),
              el("strong", null, b.val)
            ))
          ),
          el("div", { class: "vr-cloud-split-acts" },
            saveBtn,
            el("button", { type: "button", class: "btn btn-sm", onClick: () => openEntryDetail(entry) }, "打开完整详情"),
            entry.latestCacheKey && typeof onJumpToSnapshot === "function"
              ? el("button", {
                  type: "button",
                  class: "btn btn-sm btn-ghost",
                  onClick: () => onJumpToSnapshot({ cacheKey: entry.latestCacheKey }),
                }, "查看所属快照 →")
              : null,
            ext?.url
              ? el("button", { type: "button", class: "btn btn-sm btn-ghost", onClick: () => openURL(ext.url) }, ext.label || "打开原帖 ↗")
              : null
          ),
        ].filter(Boolean)
      );
    };

    allVis.forEach((entry, idx) => {
      const it = entry._normItem;
      const m = it.metrics || {};
      const seen = isCloudItemSeen(it);
      const thumbSrc = it.coverUrl || it.authorAvatar || "";
      const thumbEl = thumbSrc
        ? el("img", {
            class: "vr-cloud-split-thumb vr-ap-recycle-img",
            src: viralCoverImg(thumbSrc, 520),
            alt: "",
            loading: "lazy",
            dataset: { src: viralCoverImg(thumbSrc, 520), sized: "0" },
            "data-local-fallback": "1",
            onLoad: (e) => { e.currentTarget.dataset.sized = "1"; },
            onError: (e) => e.currentTarget.replaceWith(el("span", { class: "vr-cloud-split-thumb-fb" }, `#${idx + 1}`)),
          })
        : el("span", { class: "vr-cloud-split-thumb-fb" }, `#${idx + 1}`);

      const row = el("button", {
        type: "button",
        role: "option",
        class: "vr-cloud-split-item" + (idx === activeIdx ? " is-active" : "") + (seen ? " is-cloud-seen" : " is-cloud-fresh"),
        "aria-selected": String(idx === activeIdx),
        onClick: () => selectIdx(idx),
      },
        buildBatchCheckbox(entry),
        thumbEl,
        el("div", { class: "vr-cloud-split-item-body" },
          el("span", { class: "vr-cloud-split-item-title" }, it.title || it.authorName || `#${idx + 1}`),
          el("div", { class: "vr-cloud-split-item-meta" },
            entry.consecutiveDays >= 2 ? el("span", { class: "vr-ap-mini-tag is-accent" }, `🔥 连榜${entry.consecutiveDays}天`) : null,
            it.authorName ? el("span", null, `@${it.authorName}`) : null,
            m.likes ? el("span", null, `赞 ${fmtShortNum(m.likes)}`) : null
          )
        )
      );
      registerCardNode(entry.postKey, row);
      leftRowEls.push(row);
      leftListEl.append(row);
    });

    splitKeyListener = (e) => {
      if (!splitWrap.isConnected) {
        document.removeEventListener("keydown", splitKeyListener);
        splitKeyListener = null;
        return;
      }
      if (e.isComposing || e.keyCode === 229 || e.ctrlKey || e.metaKey || e.altKey) return;
      if (document.querySelector("dialog[open]")) return;
      const ae = document.activeElement;
      if (ae && (ae.tagName === "INPUT" || ae.tagName === "TEXTAREA" || ae.tagName === "SELECT" || ae.isContentEditable)) return;
      if (e.key === "j" || e.key === "J" || e.key === "ArrowDown") {
        e.preventDefault();
        selectIdx(activeIdx + 1, { scrollIntoView: true });
      } else if (e.key === "k" || e.key === "K" || e.key === "ArrowUp") {
        e.preventDefault();
        selectIdx(activeIdx - 1, { scrollIntoView: true });
      } else if (e.key === "s" || e.key === "S") {
        e.preventDefault();
        if (activeSaveBtn && !activeSaveBtn.disabled) activeSaveBtn.click();
      } else if (e.key === "Enter" && (!ae || !splitWrap.contains(ae) || ae.classList.contains("vr-cloud-split-item"))) {
        e.preventDefault();
        if (allVis[activeIdx]) openEntryDetail(allVis[activeIdx]);
      }
    };
    document.addEventListener("keydown", splitKeyListener);

    paintReader();
    feedHostEl.append(splitWrap);
    observeImagesIn(leftListEl);
  }

  function renderSentinel() {
    if (!sentinelHostEl) return;
    if (bottomSentinelIO) {
      bottomSentinelIO.disconnect();
      bottomSentinelIO = null;
    }
    clear(sentinelHostEl);

    if (st.loading || st.error) return;
    const loadedCount = getAllLoadedEntries().length;
    if (!loadedCount) return;

    if (st.loadMoreError) {
      sentinelHostEl.append(
        el("div", { class: "vr-ap-sentinel-bar is-error" },
          el("span", null, st.loadMoreError),
          el("button", { type: "button", class: "btn btn-sm", onClick: () => void loadPage({ append: true }) }, "↻ 重试加载更多")
        )
      );
      return;
    }

    if (st.loadingMore) {
      sentinelHostEl.append(
        el("div", { class: "vr-ap-sentinel-bar muted" },
          el("span", { class: "vr-ap-loading-dot", "aria-hidden": "true" }),
          el("span", null, `正在加载更多历史爆款（已显示 ${loadedCount} / ${st.total} 条）…`)
        )
      );
      return;
    }

    if (st.hasMore) {
      const sentinel = el("div", { class: "vr-ap-sentinel-bar" },
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => void loadPage({ append: true }),
        }, `加载更多历史爆款（已显示 ${loadedCount} / ${st.total} 条）`)
      );
      sentinelHostEl.append(sentinel);
      if (typeof IntersectionObserver !== "undefined") {
        bottomSentinelIO = new IntersectionObserver((entries) => {
          if (!sentinel.isConnected) {
            bottomSentinelIO?.disconnect();
            return;
          }
          if (entries.some((e) => e.isIntersecting) && st.hasMore && !st.loading && !st.loadingMore && !st.loadMoreError) {
            void loadPage({ append: true });
          }
        }, { root: getScrollRoot(), rootMargin: "600px 0px 600px 0px" });
        bottomSentinelIO.observe(sentinel);
      }
      return;
    }

    sentinelHostEl.append(
      el("div", { class: "vr-ap-sentinel-bar is-end muted" }, `已展示全部 ${st.total || loadedCount} 条历史爆款`)
    );
  }

  function renderFeed() {
    if (!feedHostEl || !feedHostEl.isConnected) return;
    disconnectObservers();
    renderedSections.length = 0;
    saveBtnRegistry.clear();
    cardNodeRegistry.clear();
    clear(feedHostEl);

    if (st.loading) {
      feedHostEl.append(
        el("div", { class: "vr-ap-skeleton-grid" },
          ...Array.from({ length: 8 }, () => el("div", { class: "vr-ap-skeleton-tile" }))
        )
      );
      renderSentinel();
      return;
    }

    if (st.error) {
      feedHostEl.append(
        el("div", { class: "vr-cloud-err row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px" } },
          el("span", null, st.error),
          el("button", { type: "button", class: "btn btn-sm", onClick: () => void loadPage({ append: false }) }, "↻ 重试")
        )
      );
      renderSentinel();
      return;
    }

    const allVis = getVisibleEntries();
    if (!allVis.length) {
      feedHostEl.append(
        el("div", { class: "vr-rank-gate" },
          el("strong", { class: "vr-rank-gate-title" },
            hasActiveFilters() ? "当前筛选条件下暂无匹配爆款" : "你的 180 天全部爆款池还空着"
          ),
          el("p", { class: "vr-rank-gate-desc muted" },
            hasActiveFilters()
              ? "可以放宽时间窗口、赞数门槛或点击下方重置筛选，浏览全部已沉淀的去重爆款。"
              : "在「热门榜单」或「关键词找爆款」查看过的内容会自动去重沉淀到这里，跨多期自动统计连榜天数与历史最高排名。"
          ),
          hasActiveFilters()
            ? el("div", { class: "vr-rank-gate-actions" },
                el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => resetAllFilters() }, "清空筛选查看全部")
              )
            : null
        )
      );
      renderSentinel();
      return;
    }

    setupL2ImageObserver();
    if (st.viewMode === "split") {
      renderSplitMode(allVis);
      renderSentinel();
      return;
    }

    setupL1HibernateObserver();
    let runningIdx = 0;
    for (const p of st.pages) {
      const sec = renderPageSection(p, runningIdx);
      if (sec) {
        feedHostEl.append(sec);
        runningIdx += (st.preset === "unseen_unsaved" ? p.entries.filter(isEntryVisible).length : p.entries.length);
      }
    }
    renderSentinel();
  }

  function appendLatestPageToDOM() {
    if (!feedHostEl || !feedHostEl.isConnected) return;
    if (st.viewMode === "split") {
      renderFeed();
      return;
    }
    const lastPage = st.pages[st.pages.length - 1];
    if (!lastPage) return;
    let baseIdx = 0;
    for (let i = 0; i < st.pages.length - 1; i++) {
      baseIdx += (st.preset === "unseen_unsaved" ? st.pages[i].entries.filter(isEntryVisible).length : st.pages[i].entries.length);
    }
    const sec = renderPageSection(lastPage, baseIdx);
    if (sec) feedHostEl.append(sec);
    renderSentinel();
  }

  async function loadPage({ append = false } = {}) {
    if (append && (st.loading || st.loadingMore || !st.hasMore)) return;
    const seq = ++reqSeq;
    const nextOffset = append ? st.offset : 0;

    if (append) {
      st.loadingMore = true;
      st.loadMoreError = "";
      renderSentinel();
    } else {
      st.loading = true;
      st.error = "";
      st.loadMoreError = "";
      st.pages = [];
      st.offset = 0;
      st.hasMore = false;
      renderFeed();
    }

    try {
      const qs = new URLSearchParams({
        category: st.category || "all",
        days: String(st.days || 0),
        preset: st.preset === "unseen_unsaved" ? "all" : (st.preset || "all"),
        minLikes: String(st.minLikes || 0),
        minRatio: String(st.minRatio || 0),
        sort: st.sort || "latest",
        offset: String(nextOffset),
        limit: String(POOL_PAGE_SIZE),
      });
      if (st.q.trim()) qs.set("q", st.q.trim());
      if (st.platform) qs.set("platform", st.platform);

      const res = await api("GET", `/api/viral/cloud/archive/posts?${qs.toString()}`);
      if (seq !== reqSeq) return;

      const rawList = Array.isArray(res?.items) ? res.items : [];
      const enriched = rawList.map((entry) => ({
        ...entry,
        _normItem: normalizePoolEntryToItem(entry),
      }));

      st.total = Number(res?.total ?? enriched.length) || 0;
      st.offset = nextOffset + enriched.length;
      st.hasMore = typeof res?.hasMore === "boolean" ? res.hasMore : (st.offset < st.total);
      if (res?.facets && typeof res.facets === "object") {
        st.facets = {
          byPlatform: res.facets.byPlatform || {},
          byCategory: res.facets.byCategory || {},
          byPreset: res.facets.byPreset || {},
        };
      }
      if (typeof res?.backfillReady === "boolean") {
        st.backfillReady = res.backfillReady;
      }

      if (append) {
        st.loadingMore = false;
        st.pages.push({ pageIndex: st.pages.length, entries: enriched });
        paintControls();
        appendLatestPageToDOM();
      } else {
        st.loading = false;
        st.pages = enriched.length ? [{ pageIndex: 0, entries: enriched }] : [];
        paintControls();
        renderFeed();
      }
    } catch (err) {
      if (seq !== reqSeq) return;
      if (append) {
        st.loadingMore = false;
        st.loadMoreError = err?.message || "加载下一页失败";
        renderSentinel();
      } else {
        st.loading = false;
        st.error = err?.message || "读取 180 天全部爆款池失败";
        renderFeed();
      }
    }
  }

  return {
    mount(hostEl) {
      activeHost = hostEl;
      if (!ensureShell(hostEl)) return;
      paintControls();
      if (!st.mounted || (!st.pages.length && !st.loading)) {
        st.mounted = true;
        void loadPage({ append: false });
      } else {
        renderFeed();
      }
    },
    refresh() {
      if (activeHost && activeHost.isConnected) {
        void loadPage({ append: false });
      } else {
        st.mounted = false;
      }
    },
    setCardSize(sizeKey) {
      const next = normalizeCardSize(sizeKey);
      st.cardSize = next;
      if (st.viewMode === "grid" && feedHostEl && feedHostEl.isConnected) {
        feedHostEl.querySelectorAll(".vr-cloud-masonry").forEach((g) => {
          g.dataset.cardSize = next;
          g.relayout?.();
        });
      }
    },
    setViewMode(mode) {
      const next = normalizeViewMode(mode);
      if (st.viewMode === next) return;
      st.viewMode = next;
      paintDockRow2Right();
      if (feedHostEl && feedHostEl.isConnected) renderFeed();
    },
    syncSavedState() {
      if (!feedHostEl || !feedHostEl.isConnected) return;
      for (const entry of getAllLoadedEntries()) {
        if (isItemInSavedKeys(entry._normItem, entry.postKey, savedKeys)) {
          const btns = saveBtnRegistry.get(entry.postKey);
          if (btns) {
            for (const b of btns) {
              b.disabled = true;
              b.textContent = "✓ 已收藏";
              b.classList.remove("btn-ghost");
            }
          }
        }
      }
      paintPresetBar();
    },
    destroy() {
      clearTimeout(searchDebounce);
      disconnectObservers();
      closeAnyArchivePopover();
      renderedSections.length = 0;
      saveBtnRegistry.clear();
      cardNodeRegistry.clear();
    },
  };
}
