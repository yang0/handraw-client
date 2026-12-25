import { api, copyText, el, openURL, toast, viralCoverImg, viralVideoSrc } from "../api.js";
import { createTextModelPicker } from "../skills-ui.js";

/**
 * Shared Continuous-Browsing Detail Workbench & Reader Utilities (#917)
 * Used across Radar, Vault, Hot Ranks, Topic Search, and Archive detail modals + Split-Pane reader.
 */

export function isTypingOrImeEvent(e) {
  if (!e) return false;
  if (e.isComposing || e.keyCode === 229) return true;
  const targets = [e.target, typeof document !== "undefined" ? document.activeElement : null];
  for (const t of targets) {
    if (!t || !(t instanceof HTMLElement)) continue;
    const tag = (t.tagName || "").toLowerCase();
    if (tag === "input" || tag === "textarea" || tag === "select" || t.isContentEditable) {
      return true;
    }
  }
  return false;
}

export const FRESHNESS_BUCKET_LABELS = {
  today: "今天",
  yesterday: "昨天",
  week: "近 7 天",
  earlier: "更早",
};

/**
 * Unified New vs Old Freshness & Time-Bucket Classifier (#920).
 * Computes:
 * - tier: "fresh" (unread OR <=24h / today when not read/done), "recent" (<=3 days), "old" (>3 days or read/reused/archived)
 * - bucket: "today" | "yesterday" | "week" | "earlier"
 * - bucketLabel: "今天" | "昨天" | "近 7 天" | "更早"
 * - relativeTime: crisp Chinese timestamp ("刚刚", "12分钟前", "2小时前", "今天 18:20", "昨天 14:05", "3天前", "12-18")
 */
export function classifyItemFreshness(dateIso, { isRead, isDone = false, nowMs = Date.now() } = {}) {
  const hasReadFlag = typeof isRead === "boolean";
  const unread = hasReadFlag && !isRead;
  const read = hasReadFlag && isRead;
  const done = Boolean(isDone);

  const parsed = dateIso ? new Date(dateIso) : null;
  const valid = Boolean(parsed && !Number.isNaN(parsed.getTime()));
  if (!valid) {
    const tier = unread ? "fresh" : ((read || done) ? "old" : "recent");
    return {
      tier,
      bucket: "earlier",
      bucketLabel: FRESHNESS_BUCKET_LABELS.earlier,
      relativeTime: "",
      isToday: false,
      isWithin24h: false,
      isRecentTime: false,
      isWithin3d: false,
      isUnread: unread,
      isRead: read,
      isDone: done,
      ageMs: Infinity,
    };
  }

  const now = new Date(nowMs);
  const startOfToday = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  const startOfYesterday = startOfToday - 86400000;
  const startOfWeek = startOfToday - 6 * 86400000;
  const ts = parsed.getTime();
  const diffMs = nowMs - ts;
  const clampedDiffSec = Math.max(0, Math.floor(diffMs / 1000));

  const isToday = ts >= startOfToday;
  const isYesterday = !isToday && ts >= startOfYesterday;
  const isWithin24h = diffMs <= 24 * 3600 * 1000;
  const isRecentTime = isToday || isYesterday || diffMs <= 48 * 3600 * 1000;
  const isWithin3d = diffMs <= 3 * 24 * 3600 * 1000;

  let bucket = "earlier";
  if (isToday) bucket = "today";
  else if (isYesterday) bucket = "yesterday";
  else if (ts >= startOfWeek) bucket = "week";

  const hh = String(parsed.getHours()).padStart(2, "0");
  const mm = String(parsed.getMinutes()).padStart(2, "0");
  const mo = String(parsed.getMonth() + 1).padStart(2, "0");
  const dd = String(parsed.getDate()).padStart(2, "0");

  let relativeTime = "";
  if (clampedDiffSec < 60) {
    relativeTime = "刚刚";
  } else if (clampedDiffSec < 3600) {
    relativeTime = `${Math.floor(clampedDiffSec / 60)}分钟前`;
  } else if (clampedDiffSec < 6 * 3600) {
    relativeTime = `${Math.floor(clampedDiffSec / 3600)}小时前`;
  } else if (isToday) {
    relativeTime = `今天 ${hh}:${mm}`;
  } else if (isYesterday) {
    relativeTime = `昨天 ${hh}:${mm}`;
  } else if (clampedDiffSec < 7 * 86400) {
    relativeTime = `${Math.max(2, Math.floor(clampedDiffSec / 86400))}天前`;
  } else if (parsed.getFullYear() === now.getFullYear()) {
    relativeTime = `${mo}-${dd}`;
  } else {
    relativeTime = `${parsed.getFullYear()}-${mo}-${dd}`;
  }

  let tier = "old";
  if (unread) {
    tier = "fresh";
  } else if (read || done) {
    tier = "old";
  } else if (isToday || isWithin24h) {
    tier = "fresh";
  } else if (isWithin3d) {
    tier = "recent";
  } else {
    tier = "old";
  }

  return {
    tier,
    bucket,
    bucketLabel: FRESHNESS_BUCKET_LABELS[bucket],
    relativeTime,
    isToday,
    isWithin24h,
    isRecentTime,
    isWithin3d,
    isUnread: unread,
    isRead: read,
    isDone: done,
    ageMs: diffMs,
  };
}

/**
 * Lightweight time-bucket section divider for List & Split views (#920).
 */
export function renderTimeBucketDivider(bucketKey, count = 0) {
  const key = FRESHNESS_BUCKET_LABELS[bucketKey] ? bucketKey : "earlier";
  const label = FRESHNESS_BUCKET_LABELS[key];
  return el("div", {
    class: `vr-time-divider is-${key}`,
    role: "separator",
    dataset: { timeBucket: key },
  },
    el("span", { class: "vr-time-divider-pill" },
      key === "today" ? el("span", { class: "vr-time-divider-dot", "aria-hidden": "true" }) : null,
      el("span", { class: "vr-time-divider-label" }, label),
      el("span", { class: "vr-time-divider-cnt", dataset: { bucketCount: key } }, `${count} 条`)
    ),
    el("span", { class: "vr-time-divider-line", "aria-hidden": "true" })
  );
}

export function fmtCompactNum(n) {
  const v = Number(n || 0);
  if (!Number.isFinite(v) || v <= 0) return "";
  if (v >= 1e8) return (v / 1e8).toFixed(1).replace(/\.0$/, "") + "亿";
  if (v >= 1e4) return (v / 1e4).toFixed(1).replace(/\.0$/, "") + "万";
  if (v >= 1e3) return (v / 1e3).toFixed(1).replace(/\.0$/, "") + "k";
  return String(Math.round(v));
}

export function needsChineseTranslation(text) {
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

/**
 * Unified, unambiguous metric chips across Radar, Vault, List, Split, and Detail views.
 * Glyphs: 阅读 / 赞 / 藏 / 评 / 转 / 粉 (+ 赞粉比 when available).
 */
export function renderUnifiedMetricChips(m = {}, { maxChips = 6, showRatio = true, compact = false } = {}) {
  const chips = [];
  const pushChip = (label, title, cls = "vr-metric-chip") => {
    chips.push(el("span", { class: cls, title }, label));
  };
  if (Number(m.views || 0) > 0) pushChip(`阅读 ${fmtCompactNum(m.views)}`, `阅读/播放量 ${m.views}`);
  if (Number(m.likes || 0) > 0) pushChip(`赞 ${fmtCompactNum(m.likes)}`, `点赞数 ${m.likes}`);
  if (Number(m.collects || 0) > 0) pushChip(`藏 ${fmtCompactNum(m.collects)}`, `收藏/在看数 ${m.collects}`);
  if (Number(m.comments || 0) > 0) pushChip(`评 ${fmtCompactNum(m.comments)}`, `评论数 ${m.comments}`);
  if (Number(m.shares || 0) > 0) pushChip(`转 ${fmtCompactNum(m.shares)}`, `转发/分享数 ${m.shares}`);
  if (!compact && Number(m.heat || 0) > 0 && chips.length < 3) {
    pushChip(`热 ${fmtCompactNum(m.heat)}`, `综合热度 ${m.heat}`);
  }
  const followers = Number(m.followers || 0);
  if (followers > 0) {
    pushChip(`粉 ${fmtCompactNum(followers)}`, `作者粉丝数 ${followers}`);
    if (showRatio && Number(m.likes || 0) > 0) {
      const ratio = Number(m.likes) / followers;
      if (ratio >= 0.3) {
        const ratioStr = ratio >= 10 ? `${Math.round(ratio)}×` : `${ratio.toFixed(1).replace(/\.0$/, "")}×`;
        pushChip(
          `赞粉比 ${ratioStr}`,
          `点赞(${m.likes}) ÷ 粉丝(${followers}) = ${ratio.toFixed(2)}×`,
          "vr-metric-chip vr-ratio-pill" + (ratio >= 1.5 ? " is-hot" : "")
        );
      }
    }
  }
  return maxChips > 0 ? chips.slice(0, maxChips) : chips;
}

/**
 * Tiny inline SVG sparkline rendered from RadarPost.metricSnapshots[] (>=2 points).
 */
export function buildMetricSparklineSVG(snapshots) {
  if (!Array.isArray(snapshots) || snapshots.length < 2) return null;
  const pts = [];
  for (const snap of snapshots) {
    if (!snap || typeof snap !== "object") continue;
    const likes = Number(snap.likes || snap.metrics?.likes || 0);
    const collects = Number(snap.collects || snap.metrics?.collects || 0);
    const comments = Number(snap.comments || snap.metrics?.comments || 0);
    const views = Number(snap.views || snap.metrics?.views || 0);
    const score = (likes + collects + comments) > 0 ? (likes + collects + comments) : views;
    pts.push(Math.max(0, score));
  }
  if (pts.length < 2) return null;
  const minV = Math.min(...pts);
  const maxV = Math.max(...pts);
  const span = Math.max(1, maxV - minV);
  const w = 54;
  const h = 18;
  const pad = 2;
  const coords = pts.map((v, idx) => {
    const x = pad + (idx / (pts.length - 1)) * (w - pad * 2);
    const y = h - pad - ((v - minV) / span) * (h - pad * 2);
    return [Number(x.toFixed(1)), Number(y.toFixed(1))];
  });
  const first = pts[0];
  const last = pts[pts.length - 1];
  const delta = last - first;
  const pct = first > 0 ? Math.round((delta / first) * 100) : (last > 0 ? 100 : 0);
  const rising = delta > 0;
  const ns = "http://www.w3.org/2000/svg";
  const svg = document.createElementNS(ns, "svg");
  svg.setAttribute("class", "vr-sparkline-svg" + (rising ? " is-rising" : ""));
  svg.setAttribute("viewBox", `0 0 ${w} ${h}`);
  svg.setAttribute("width", String(w));
  svg.setAttribute("height", String(h));
  svg.setAttribute("aria-hidden", "true");

  const poly = document.createElementNS(ns, "polyline");
  poly.setAttribute("fill", "none");
  poly.setAttribute("stroke", "currentColor");
  poly.setAttribute("stroke-width", "1.6");
  poly.setAttribute("stroke-linecap", "round");
  poly.setAttribute("stroke-linejoin", "round");
  poly.setAttribute("points", coords.map((c) => `${c[0]},${c[1]}`).join(" "));
  svg.appendChild(poly);

  const lastPt = coords[coords.length - 1];
  const dot = document.createElementNS(ns, "circle");
  dot.setAttribute("cx", String(lastPt[0]));
  dot.setAttribute("cy", String(lastPt[1]));
  dot.setAttribute("r", "2.1");
  dot.setAttribute("fill", "currentColor");
  svg.appendChild(dot);

  const tip = delta > 0
    ? `近 ${pts.length} 次采样互动上升 +${fmtCompactNum(delta)}${pct > 0 ? ` (+${pct}%)` : ""}`
    : `近 ${pts.length} 次采样互动平稳`;
  return el("span", { class: "vr-sparkline-pill" + (rising ? " is-rising" : ""), title: tip },
    svg,
    rising && pct >= 10 ? el("span", { class: "vr-sparkline-pct" }, `+${pct > 999 ? "999" : pct}%`) : null
  );
}

/**
 * Clickable retryable broken-cover helper for card thumbnails.
 * Never irreversibly destroys the cover slot on a transient proxy failure.
 */
export function attachRetryableCoverError(imgEl, {
  originalSrc,
  fallbackTitle = "",
  sourceUrl = "",
  onReloadSuccess = null,
  onUnobserve = null,
} = {}) {
  if (!imgEl) return;
  let retryCount = 0;
  let fallbackOverlay = null;

  const ensureOverlay = () => {
    const parent = imgEl.parentElement;
    if (!parent) return null;
    if (fallbackOverlay && fallbackOverlay.parentElement === parent) return fallbackOverlay;
    fallbackOverlay = el("div", { class: "vr-cover-retry-box" },
      fallbackTitle ? el("div", { class: "vr-cover-retry-title" }, fallbackTitle) : null,
      el("div", { class: "vr-cover-retry-acts" },
        el("button", {
          type: "button",
          class: "vr-cover-retry-btn",
          onClick: (e) => {
            e.stopPropagation();
            retryCount++;
            const sep = originalSrc.includes("?") ? "&" : "?";
            const nextSrc = `${originalSrc}${sep}_r=${Date.now()}_${retryCount}`;
            fallbackOverlay.hidden = true;
            imgEl.style.visibility = "";
            imgEl.dataset.src = nextSrc;
            imgEl.src = nextSrc;
          },
        }, "↻ 重试封面"),
        sourceUrl
          ? el("button", {
              type: "button",
              class: "vr-cover-retry-btn is-ghost",
              onClick: (e) => {
                e.stopPropagation();
                openURL(sourceUrl);
              },
            }, "原帖 ↗")
          : null
      )
    );
    parent.appendChild(fallbackOverlay);
    return fallbackOverlay;
  };

  imgEl.addEventListener("load", () => {
    if (fallbackOverlay) fallbackOverlay.hidden = true;
    imgEl.style.visibility = "";
    onReloadSuccess?.(imgEl);
  });

  imgEl.addEventListener("error", () => {
    onUnobserve?.(imgEl);
    imgEl.style.visibility = "hidden";
    const ov = ensureOverlay();
    if (ov) ov.hidden = false;
  });
}

/**
 * Shared Continuous-Browsing Navigation Header Bar for detail modals and split-pane reader.
 */
export function buildDetailNavBar({
  index = 0,
  total = 1,
  sourceLabel = "",
  hintText = "",
  onPrev = null,
  onNext = null,
  onClose = null,
  extraActions = [],
} = {}) {
  const hasSeries = total > 1 && (typeof onPrev === "function" || typeof onNext === "function");
  const prevBtn = hasSeries
    ? el("button", {
        type: "button",
        class: "btn btn-sm vr-detail-nav-btn",
        disabled: index <= 0,
        title: "上一条 (K 或 Shift+←)",
        onClick: () => onPrev?.(),
      }, "← 上一条")
    : null;
  const nextBtn = hasSeries
    ? el("button", {
        type: "button",
        class: "btn btn-sm vr-detail-nav-btn",
        disabled: index >= total - 1,
        title: "下一条 (J 或 Shift+→)",
        onClick: () => onNext?.(),
      }, "下一条 →")
    : null;
  const counterEl = hasSeries
    ? el("span", { class: "vr-detail-nav-counter" }, `第 ${index + 1} / ${total} 条`)
    : null;

  return el("div", { class: "vr-detail-nav-bar" },
    el("div", { class: "vr-detail-nav-left" },
      prevBtn,
      counterEl,
      nextBtn,
      sourceLabel ? el("span", { class: "vr-detail-source-pill" }, sourceLabel) : null
    ),
    el("div", { class: "vr-detail-nav-right" },
      hintText ? el("span", { class: "vr-detail-kbd-hint muted" }, hintText) : null,
      ...extraActions.filter(Boolean),
      typeof onClose === "function"
        ? el("button", {
            type: "button",
            class: "vr-studio-icon-btn",
            "aria-label": "关闭",
            title: "关闭 (Esc)",
            onClick: () => onClose(),
          }, "✕")
        : null
    )
  );
}

/**
 * Keyboard controller for continuous browsing in detail modals.
 * - J / K or Shift+ArrowRight / Shift+ArrowLeft: next / prev post (leaves bare ArrowLeft/ArrowRight for slides!)
 * - S: save/bookmark
 * - F: star/favorite
 * - I: ignore (Radar)
 * - Esc: close
 * Strictly guards against Chinese IME, inputs, and stacked child modals (lightbox/confirm).
 */
export function bindDetailKeyboardController({
  isActive,
  onPrev,
  onNext,
  onSave,
  onStar,
  onIgnore,
  onClose,
} = {}) {
  const onKeyDown = (e) => {
    if (typeof isActive === "function" && !isActive()) return;
    if (isTypingOrImeEvent(e)) return;
    // If a stacked modal (lightbox, confirm, prompt) is open above #app-dialog, do not steal its keys.
    const openDialogs = document.querySelectorAll("dialog.modal[open], html.no-dialog dialog.modal[open]");
    if (openDialogs.length > 1) return;

    if (e.ctrlKey || e.metaKey || e.altKey) return;
    const key = e.key;

    if (key === "Escape" && typeof onClose === "function") {
      e.preventDefault();
      e.stopPropagation();
      onClose();
      return;
    }
    if ((key === "j" || key === "J" || (e.shiftKey && key === "ArrowRight")) && typeof onNext === "function") {
      e.preventDefault();
      e.stopPropagation();
      onNext();
      return;
    }
    if ((key === "k" || key === "K" || (e.shiftKey && key === "ArrowLeft")) && typeof onPrev === "function") {
      e.preventDefault();
      e.stopPropagation();
      onPrev();
      return;
    }
    if (e.shiftKey) return;
    if ((key === "s" || key === "S") && typeof onSave === "function") {
      e.preventDefault();
      e.stopPropagation();
      onSave();
      return;
    }
    if ((key === "f" || key === "F") && typeof onStar === "function") {
      e.preventDefault();
      e.stopPropagation();
      onStar();
      return;
    }
    if ((key === "i" || key === "I") && typeof onIgnore === "function") {
      e.preventDefault();
      e.stopPropagation();
      onIgnore();
    }
  };
  window.addEventListener("keydown", onKeyDown, true);
  return () => window.removeEventListener("keydown", onKeyDown, true);
}

/**
 * Shared foreign-language one-click translate bar for Radar, Cloud, and Vault detail views.
 */
export function renderTranslateBar({
  textToCheck = "",
  title = "",
  body = "",
  models = {},
  translateModelRef = "",
  onModelChange = null,
  showZh = false,
  translatedTitle = "",
  translatedBody = "",
  onTranslated = null,
  onToggleZh = null,
} = {}) {
  if (!needsChineseTranslation(textToCheck)) return null;
  const transPicker = createTextModelPicker(
    models || {},
    translateModelRef || models?.defaultTextModel || "site:auto",
    "text",
    (ref) => onModelChange?.(ref),
    { ariaLabel: "翻译模型", className: "hm-trigger-sm" }
  );
  const trBtn = el("button", {
    type: "button",
    class: "btn btn-sm" + (showZh ? " btn-primary" : ""),
    onClick: async () => {
      if (showZh) {
        onToggleZh?.(false);
        return;
      }
      if (translatedTitle || translatedBody) {
        onToggleZh?.(true);
        return;
      }
      trBtn.disabled = true;
      trBtn.textContent = "翻译中…";
      try {
        const ref = translateModelRef || models?.defaultTextModel || "site:auto";
        const res = await api("POST", "/api/viral/translate", {
          modelRef: ref === "site:auto" ? "site:text" : ref,
          items: [{ key: "one", title: String(title || ""), summary: String(body || "").slice(0, 1600) }],
        });
        const got = res?.translations?.one;
        if (got) {
          onTranslated?.({
            titleZh: got.titleZh || title,
            bodyZh: got.summaryZh || body,
          });
        } else {
          trBtn.disabled = false;
          trBtn.textContent = "一键译中文";
        }
      } catch (err) {
        toast(err?.message || "翻译失败");
        trBtn.disabled = false;
        trBtn.textContent = "一键译中文";
      }
    },
  }, showZh ? "查看原文" : "一键译中文");

  return el("div", { class: "row vr-translate-bar vr-radar-trans-bar", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
    el("span", { class: "muted", style: { fontSize: "12px" } }, "外文内容可一键译中文"),
    el("div", { class: "row", style: { gap: "6px", alignItems: "center" } }, transPicker.el, trBtn)
  );
}

/**
 * Shared Magazine-Style Editorial Article Reader (for WeChat / RSS / Web long-form articles
 * in BOTH Radar/Cloud AND Vault detail views). Eliminates cramped 220px scrollboxes and
 * overlapping copy buttons, and gracefully handles un-fetched articles with cover + summary.
 */
export function renderMagazineArticleBody({
  title = "",
  bodyText = "",
  summaryText = "",
  coverUrl = "",
  mediaUrls = [],
  videoUrl = "",
  sourceUrl = "",
  copyTextValue = "",
  subtitleText = "",
  onRefetchVideo = null,
  compact = false,
} = {}) {
  const renderEditorialVideoBlock = (metaOrPoster, rawUrl) => {
    const u = String(rawUrl || "").trim();
    if (!u) return null;
    if (u.includes("v.qq.com/txp/iframe/player.html") || u.includes("player.bilibili.com") || u.includes("youtube.com/embed")) {
      if (u.includes("vid=wxv_")) {
        return el("div", { class: "vr-ed-videosnap" },
          el("span", null, "🎬 公众号视频需重新抓取以获取高清直链与封面"),
          typeof onRefetchVideo === "function"
            ? el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => onRefetchVideo() }, "↻ 重抓")
            : null
        );
      }
      return el("div", { class: "vr-ed-video" },
        el("iframe", {
          src: u,
          title: metaOrPoster || "嵌入视频",
          allow: "fullscreen; autoplay",
          allowfullscreen: "true",
          referrerpolicy: "no-referrer",
        })
      );
    }
    const posterRaw = /^https?:\/\//i.test(String(metaOrPoster || "").trim())
      ? String(metaOrPoster).trim()
      : (coverUrl || "");
    const srcUrl = viralVideoSrc(u);
    return el("div", { class: "vr-ed-video" },
      el("video", {
        src: posterRaw ? srcUrl : `${srcUrl}#t=0.1`,
        controls: true,
        playsinline: true,
        preload: "metadata",
        poster: posterRaw ? viralCoverImg(posterRaw) : "",
      })
    );
  };

  const wrap = el("div", { class: "vr-ed-reader-wrap" + (compact ? " is-compact" : "") });

  const bodyNodes = [];
  let inlineImgCount = 0;
  let inlineVidCount = 0;
  const effectiveBody = String(bodyText || summaryText || "").trim();
  const blocks = effectiveBody.replace(/^\s*id=["']js_content["'][^>]*>\s*/gim, "").split(/\n{2,}/);
  for (const rawBlk of blocks) {
    const blk = rawBlk.trim();
    if (!blk || blk === title) continue;
    const imgM = blk.match(/^!\[([^\]]*)\]\((https?:\/\/[^)\s]+)\)$/);
    if (imgM) {
      inlineImgCount++;
      const fig = el("figure", { class: "vr-ed-figure" },
        el("img", {
          src: viralCoverImg(imgM[2]),
          alt: imgM[1] || "",
          loading: "lazy",
          "data-local-fallback": "1",
          onError: () => fig.remove(),
        }),
        imgM[1] ? el("figcaption", null, imgM[1]) : null
      );
      bodyNodes.push(fig);
      continue;
    }
    const vidM = blk.match(/^\[VIDEO:([^\]]*)\]\((https?:\/\/[^)\s]+)\)$/);
    if (vidM) {
      inlineVidCount++;
      const vb = renderEditorialVideoBlock(vidM[1], vidM[2]);
      if (vb) bodyNodes.push(vb);
      continue;
    }
    const snapM = blk.match(/^\[VIDEOSNAP:([^\]]*)\]$/);
    if (snapM) {
      inlineVidCount++;
      bodyNodes.push(
        el("div", { class: "vr-ed-videosnap" },
          el("span", null, `🎬 文内嵌入视频号：${snapM[1] || "点击查看原文播放"}`),
          sourceUrl
            ? el("button", { type: "button", class: "btn btn-sm", onClick: () => openURL(sourceUrl) }, "原文观看 ↗")
            : null
        )
      );
      continue;
    }
    if (blk.startsWith("### ")) {
      bodyNodes.push(el("h4", null, blk.slice(4)));
    } else if (blk.startsWith("## ")) {
      bodyNodes.push(el("h3", null, blk.slice(3)));
    } else {
      bodyNodes.push(el("p", null, blk));
    }
  }

  if (inlineVidCount === 0 && videoUrl) {
    const vb = renderEditorialVideoBlock("文章内嵌视频", videoUrl);
    if (vb) bodyNodes.push(vb);
  }
  if (inlineImgCount === 0 && Array.isArray(mediaUrls) && mediaUrls.length > 0) {
    for (const u of mediaUrls) {
      if (!u || u === coverUrl) continue;
      const fig = el("figure", { class: "vr-ed-figure" },
        el("img", { src: viralCoverImg(u), alt: "", loading: "lazy", "data-local-fallback": "1", onError: () => fig.remove() })
      );
      bodyNodes.push(fig);
    }
  }

  // Only show the `正文 · N 字 | 📋 复制全文` toolbar when real article body content exists (not placeholder-only un-fetched posts)
  const effectiveCopy = String(copyTextValue || bodyText || summaryText || "").trim();
  const hasRealBodyText = bodyNodes.length > 0 && Boolean(effectiveBody && effectiveBody !== String(title || "").trim());
  if (hasRealBodyText && effectiveCopy) {
    wrap.append(
      el("div", { class: "vr-ed-reader-toolbar" },
        el("span", { class: "muted", style: { fontSize: "12px" } }, `正文 · ${effectiveCopy.length} 字`),
        el("div", { class: "row", style: { gap: "8px", alignItems: "center" } },
          subtitleText
            ? el("button", {
                type: "button",
                class: "btn-link",
                style: { fontSize: "12px" },
                onClick: async () => toast(await copyText(subtitleText) ? "✓ 已复制视频字幕" : "复制失败"),
              }, "复制字幕")
            : null,
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: async () => toast(await copyText(effectiveCopy) ? "✓ 已复制全文" : "复制失败"),
          }, "📋 复制全文")
        )
      )
    );
  }

  if (bodyNodes.length) {
    wrap.append(el("div", { class: "vr-ed-body" }, ...bodyNodes));
  } else {
    wrap.append(
      el("div", { class: "vr-ed-summary-placeholder" },
        el("p", { class: "muted", style: { margin: 0, lineHeight: "1.7" } },
          summaryText || "当前仅收录了文章标题与封面，尚未拉取完整正文。可点击「深度抓取」或「原帖 ↗」阅读全文。"
        )
      )
    );
  }
  return wrap;
}

/**
 * Normalize a cloud item (from Hot Ranks, Topic Search, or Archive) into a detail-ready post object
 * WITHOUT discarding followers, shares, rank, growthPct, or mediaUrls.
 */
export function normalizeCloudItemToModalPost(item, source = "ranks") {
  if (!item || typeof item !== "object") return null;
  if (item._isNormalizedCloudPost) return item;
  const rawMetrics = item.metrics && typeof item.metrics === "object" ? item.metrics : {};
  const followers = Number(rawMetrics.followers ?? item.followers ?? item.authorFollowers ?? 0) || 0;
  const likes = Number(rawMetrics.likes ?? item.likes ?? 0) || 0;
  const views = Number(rawMetrics.views ?? item.views ?? item.readNum ?? 0) || 0;
  const collects = Number(rawMetrics.collects ?? item.collects ?? item.lookingNum ?? 0) || 0;
  const comments = Number(rawMetrics.comments ?? item.comments ?? 0) || 0;
  const shares = Number(rawMetrics.shares ?? item.shares ?? 0) || 0;
  const heat = Number(rawMetrics.heat ?? item.heat ?? item.hotValue ?? 0) || 0;
  const durationSec = Number(rawMetrics.durationSec ?? item.durationSec ?? 0) || 0;

  const mediaUrls = [];
  const seen = new Set();
  const pushUrl = (u) => {
    const s = String(u || "").trim();
    if (!s || seen.has(s)) return;
    seen.add(s);
    mediaUrls.push(s);
  };
  if (Array.isArray(item.mediaUrls)) item.mediaUrls.forEach(pushUrl);
  if (Array.isArray(item.images)) item.images.forEach(pushUrl);
  if (item.coverUrl) pushUrl(item.coverUrl);

  const sourceLabels = {
    ranks: "热门榜单",
    topic: "关键词选题",
    archive: "历史数据档案",
  };
  return {
    ...item,
    id: item.postId || item.id || `cloud_${source}_${item.sourceUrl || item.title || Math.random().toString(36).slice(2, 8)}`,
    accountId: item.accountId || "rank_feed",
    platform: item.platform || "web",
    contentType: item.contentType || (durationSec > 0 ? "video" : "article"),
    title: String(item.title || "").trim(),
    summary: String(item.summary || item.desc || item.excerpt || "").trim(),
    fullText: String(item.fullText || "").trim(),
    authorName: String(item.authorName || item.author || item.nickname || "").trim(),
    authorHandle: String(item.authorHandle || "").trim(),
    authorAvatar: String(item.authorAvatar || item.avatarUrl || "").trim(),
    coverUrl: String(item.coverUrl || mediaUrls[0] || "").trim(),
    mediaUrls,
    sourceUrl: String(item.sourceUrl || item.url || "").trim(),
    publishedAt: item.publishedAt || item.publishTime || "",
    fetchedAt: item.fetchedAt || "",
    rank: Number(item.rank || 0) || 0,
    growthPct: Number(item.growthPct || 0) || 0,
    outlierRatio: Number(item.outlierRatio || 0) || 0,
    isRead: true,
    metrics: {
      views,
      likes,
      collects,
      comments,
      shares,
      heat,
      followers,
      durationSec,
    },
    _isNormalizedCloudPost: true,
    _cloudSource: source,
    _cloudSourceLabel: sourceLabels[source] || "云端爆款",
    _rawCloudItem: item,
  };
}
