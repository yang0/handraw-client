// Infinite scroll + Two-level offscreen cleanup (L1 section hibernation + L2 card image unload)
// + Floating Progress Capsule HUD with Back-to-Top & Month Quick-Jump (#876).
import { clear, el } from "../api.js";

/**
 * Pre-locks aspect-ratio on a thumbnail <img> using stored image dimensions
 * so cards never jump vertically while loading or after L2 image unloading.
 */
export function applyThumbAspectRatio(imgEl, width, height) {
  if (!imgEl) return imgEl;
  const w = Number(width) || 0;
  const h = Number(height) || 0;
  if (w > 0 && h > 0) {
    const ratio = w / h;
    const clamped = Math.max(0.45, Math.min(2.4, ratio));
    imgEl.style.aspectRatio = `${Math.round(clamped * 1000)} / 1000`;
  } else {
    imgEl.style.aspectRatio = "4 / 3";
  }
  return imgEl;
}

/**
 * Tag a card's thumbnail(s) with data-src so L2 offscreen cleanup can unload
 * decoded bitmap memory and cleanly restore when the card returns near viewport.
 */
export function prepareCardForVirtualMedia(cardEl) {
  if (!cardEl) return cardEl;
  cardEl.querySelectorAll("img.style-thumb, .wk-stack-peeks img").forEach((img) => {
    const src = img.getAttribute("src");
    if (src && !img.dataset.vSrc) img.dataset.vSrc = src;
  });
  return cardEl;
}

export function createVirtualWorksController({
  scrollEl = null,
  mainCol = null,
  loadMoreHost = null,
  onLoadMore = null,
  onRetryLoadMore = null,
  onSelectMonth = null,
  getStateSnapshot = null,
} = {}) {
  const sections = []; // { key, heading, sectionEl, bodyEl, mountGrid, hibernated, lockedHeight, heightDirty, observedCards }
  let destroyed = false;
  let sentinelEl = null;
  let hudOpen = false;
  let scrollRaf = 0;

  // ---------- L2 Card Image Unload Observer (inside large sections) ----------
  const unloadCardMedia = (card) => {
    if (!card || card.dataset.imgUnloaded === "1") return;
    const rectH = Math.ceil(card.getBoundingClientRect().height);
    if (rectH < 40) return;
    card.style.minHeight = `${rectH}px`;
    card.dataset.imgUnloaded = "1";
    card.classList.add("is-img-unloaded");
    card.querySelectorAll("img.style-thumb, .wk-stack-peeks img").forEach((img) => {
      const cur = img.getAttribute("src");
      if (cur && !img.dataset.vSrc) img.dataset.vSrc = cur;
      if (img.dataset.vSrc) {
        img.removeAttribute("src");
      }
    });
  };

  const restoreCardMedia = (card) => {
    if (!card || card.dataset.imgUnloaded !== "1") return;
    delete card.dataset.imgUnloaded;
    card.classList.remove("is-img-unloaded");
    card.classList.add("is-img-restoring");
    const imgs = Array.from(card.querySelectorAll("img.style-thumb, .wk-stack-peeks img"));
    let pending = 0;
    const doneOne = () => {
      pending--;
      if (pending <= 0) {
        card.style.minHeight = "";
        setTimeout(() => card.classList.remove("is-img-restoring"), 160);
      }
    };
    imgs.forEach((img) => {
      const saved = img.dataset.vSrc;
      if (!saved) return;
      pending++;
      img.addEventListener("load", doneOne, { once: true });
      img.addEventListener("error", doneOne, { once: true });
      img.setAttribute("src", saved);
    });
    if (pending === 0) {
      card.style.minHeight = "";
      card.classList.remove("is-img-restoring");
    }
  };

  const cardObs = typeof IntersectionObserver !== "undefined"
    ? new IntersectionObserver((entries) => {
        if (destroyed) return;
        for (const entry of entries) {
          const card = entry.target;
          if (!card.isConnected) {
            cardObs.unobserve(card);
            continue;
          }
          if (entry.isIntersecting) {
            restoreCardMedia(card);
          } else {
            unloadCardMedia(card);
          }
        }
      }, { root: scrollEl || null, rootMargin: "1500px 0px" })
    : null;

  const observeCard = (card, secRec = null) => {
    if (!card || !cardObs) return;
    prepareCardForVirtualMedia(card);
    cardObs.observe(card);
    if (secRec) secRec.observedCards.add(card);
  };

  const unobserveSectionCards = (secRec) => {
    if (!secRec || !cardObs) return;
    secRec.observedCards.forEach((c) => cardObs.unobserve(c));
    secRec.observedCards.clear();
  };

  // ---------- L1 Section Hibernation Observer ----------
  const hibernateSection = (sec) => {
    if (!sec || sec.hibernated || !sec.bodyEl?.isConnected) return;
    const h = Math.ceil(sec.bodyEl.getBoundingClientRect().height);
    if (h < 120) return;
    sec.lockedHeight = h;
    sec.hibernated = true;
    sec.bodyEl.style.minHeight = `${h}px`;
    sec.sectionEl.dataset.hibernated = "1";
    sec.sectionEl.classList.add("is-hibernated");
    unobserveSectionCards(sec);
    clear(sec.bodyEl);
    sec.gridEl = null;
  };

  const wakeSection = (sec) => {
    if (!sec || !sec.hibernated || !sec.bodyEl?.isConnected) return;
    sec.hibernated = false;
    sec.sectionEl.dataset.hibernated = "0";
    sec.sectionEl.classList.remove("is-hibernated");
    const gridEl = sec.mountGrid?.(sec.bodyEl, sec) || null;
    sec.gridEl = gridEl;
    const releaseLock = () => {
      if (!sec.hibernated && sec.bodyEl) {
        sec.bodyEl.style.minHeight = "";
        sec.heightDirty = false;
      }
    };
    if (gridEl) {
      const prevOnLayout = gridEl.onLayout;
      gridEl.onLayout = () => {
        prevOnLayout?.();
        releaseLock();
      };
      requestAnimationFrame(() => gridEl.relayout?.());
    } else {
      requestAnimationFrame(releaseLock);
    }
  };

  const sectionObs = typeof IntersectionObserver !== "undefined"
    ? new IntersectionObserver((entries) => {
        if (destroyed) return;
        for (const entry of entries) {
          const sec = entry.target._wkVirtualSec;
          if (!sec) continue;
          if (entry.isIntersecting) {
            if (sec.hibernated) wakeSection(sec);
          } else {
            // Only hibernate once enough total sections/height exist offscreen
            if (!sec.hibernated && sections.length >= 2) {
              hibernateSection(sec);
            }
          }
        }
      }, { root: scrollEl || null, rootMargin: "2200px 0px" })
    : null;

  const registerSection = (sec) => {
    sec.hibernated = false;
    sec.lockedHeight = 0;
    sec.heightDirty = false;
    sec.observedCards = new Set();
    sec.sectionEl.dataset.hibernated = "0";
    sec.sectionEl._wkVirtualSec = sec;
    sections.push(sec);
    sectionObs?.observe(sec.sectionEl);
    return sec;
  };

  const resetSections = () => {
    sections.forEach((sec) => {
      sectionObs?.unobserve(sec.sectionEl);
      unobserveSectionCards(sec);
      if (sec.sectionEl) delete sec.sectionEl._wkVirtualSec;
    });
    sections.length = 0;
  };

  const invalidateHibernatedHeights = () => {
    sections.forEach((sec) => {
      if (sec.hibernated) {
        sec.heightDirty = true;
      } else if (sec.gridEl) {
        sec.gridEl.relayout?.();
      }
    });
  };

  // ---------- Infinite Scroll Sentinel ----------
  const sentinelObs = typeof IntersectionObserver !== "undefined"
    ? new IntersectionObserver((entries) => {
        if (destroyed) return;
        for (const entry of entries) {
          if (!entry.isIntersecting) continue;
          const snap = getStateSnapshot?.() || {};
          if (snap.hasMore && !snap.loading && !snap.loadFailed) {
            onLoadMore?.();
          }
        }
      }, { root: scrollEl || null, rootMargin: "900px 0px" })
    : null;

  const renderFooter = ({ loaded = 0, total = 0, hasMore = false, loading = false, loadFailed = false } = {}) => {
    if (!loadMoreHost) return;
    if (sentinelEl && sentinelObs) sentinelObs.unobserve(sentinelEl);
    sentinelEl = null;
    clear(loadMoreHost);
    if (!loaded && !loading) return;

    if (loading) {
      const skelRow = el("div", { class: "wk-skel-row", "aria-hidden": "true" },
        ...Array.from({ length: 4 }, () => el("div", { class: "wk-skel-card" },
          el("div", { class: "wk-skel-thumb" }),
          el("div", { class: "wk-skel-line is-w70" }),
          el("div", { class: "wk-skel-line is-w45" })
        ))
      );
      loadMoreHost.append(
        skelRow,
        el("div", { class: "wk-foot-status muted" }, "正在加载更早作品…")
      );
      return;
    }

    if (loadFailed) {
      loadMoreHost.append(
        el("div", { class: "wk-foot-status" },
          el("span", { class: "muted" }, `已显示 ${loaded} / 共 ${total} 组 · 加载中断`),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => onRetryLoadMore?.(),
          }, "🔄 重试加载")
        )
      );
      return;
    }

    if (hasMore) {
      sentinelEl = el("div", { class: "wk-scroll-sentinel", "aria-hidden": "true" });
      loadMoreHost.append(
        sentinelEl,
        el("div", { class: "wk-foot-status muted" },
          el("span", null, `已加载 ${loaded} / 共 ${total} 组 · 下滑自动加载`),
          el("button", {
            type: "button",
            class: "btn-link",
            style: { fontSize: "12px" },
            onClick: () => onLoadMore?.(),
          }, "立即加载下一批")
        )
      );
      sentinelObs?.observe(sentinelEl);
    } else if (total > 0) {
      loadMoreHost.append(
        el("div", { class: "wk-foot-end muted" }, `—— 已显示全部 ${total} 组作品 ——`)
      );
    }
  };

  // ---------- Floating Scroll HUD (Progress Capsule + Month Quick-Jump + Back-to-Top) ----------
  const hudLabelEl = el("span", { class: "wk-hud-label" }, "");
  const hudCaretEl = el("span", { class: "wk-hud-caret", hidden: true }, "▾");
  const hudPopoverEl = el("div", { class: "wk-hud-months", hidden: true });
  const hudPillBtn = el("button", {
    type: "button",
    class: "wk-hud-pill",
    title: "查看当前时间位置，点击可按月份快速跳转",
    onClick: (e) => {
      e.stopPropagation();
      const snap = getStateSnapshot?.() || {};
      const months = Array.isArray(snap.months) ? snap.months : [];
      if (months.length < 2) return;
      hudOpen = !hudOpen;
      renderMonthPopover(months, snap.activeMonth || "");
      hudPopoverEl.hidden = !hudOpen;
    },
  }, hudLabelEl, hudCaretEl);

  const hudTopBtn = el("button", {
    type: "button",
    class: "wk-hud-top-btn",
    title: "回到顶部",
    "aria-label": "回到顶部",
    onClick: () => {
      hudOpen = false;
      hudPopoverEl.hidden = true;
      const curTop = scrollEl ? scrollEl.scrollTop : window.scrollY;
      // Teleport instantly when very deep (> 3200px) so intermediate hibernated
      // sections aren't woken unnecessarily during a long smooth animation (#876).
      const behavior = curTop > 3200 ? "auto" : "smooth";
      if (scrollEl) scrollEl.scrollTo({ top: 0, behavior });
      else window.scrollTo({ top: 0, behavior });
    },
  }, "↑");

  const hudEl = el("div", { class: "wk-scroll-hud", hidden: true },
    hudPopoverEl,
    el("div", { class: "wk-hud-bar" }, hudPillBtn, hudTopBtn)
  );
  if (mainCol) mainCol.appendChild(hudEl);

  const renderMonthPopover = (months, activeMonth) => {
    clear(hudPopoverEl);
    hudPopoverEl.appendChild(el("div", { class: "wk-hud-months-title" }, "按月份快跳"));
    hudPopoverEl.appendChild(el("button", {
      type: "button",
      class: "wk-hud-month-item" + (!activeMonth ? " is-active" : ""),
      onClick: () => {
        hudOpen = false;
        hudPopoverEl.hidden = true;
        onSelectMonth?.("");
      },
    }, el("span", null, "全部时间"), el("span", { class: "muted" }, "↺")));
    months.slice(0, 18).forEach((mo) => {
      hudPopoverEl.appendChild(el("button", {
        type: "button",
        class: "wk-hud-month-item" + (activeMonth === mo.key ? " is-active" : ""),
        onClick: () => {
          hudOpen = false;
          hudPopoverEl.hidden = true;
          onSelectMonth?.(mo.key);
        },
      }, el("span", null, mo.key), el("span", { class: "muted" }, String(mo.count || 0))));
    });
  };

  const onDocClickCloseHud = (e) => {
    if (!hudOpen) return;
    if (!hudEl.contains(e.target)) {
      hudOpen = false;
      hudPopoverEl.hidden = true;
    }
  };
  document.addEventListener("click", onDocClickCloseHud);

  const syncHud = () => {
    if (destroyed) return;
    const st = scrollEl ? scrollEl.scrollTop : window.scrollY;
    const snap = getStateSnapshot?.() || {};
    const hasBulk = Boolean(snap.hasBulkSelection);
    hudEl.classList.toggle("is-above-bulk", hasBulk);
    if (st < 360 || !snap.total) {
      hudEl.hidden = true;
      hudOpen = false;
      hudPopoverEl.hidden = true;
      return;
    }
    hudEl.hidden = false;
    const rootTop = scrollEl ? scrollEl.getBoundingClientRect().top : 0;
    let activeHeading = "";
    for (const sec of sections) {
      if (!sec.sectionEl?.isConnected) continue;
      const top = sec.sectionEl.getBoundingClientRect().top - rootTop;
      if (top <= 160) activeHeading = sec.shortHeading || sec.heading || "";
      else break;
    }
    if (!activeHeading && sections.length) activeHeading = sections[0].shortHeading || sections[0].heading || "";
    const shortLabel = activeHeading ? activeHeading.replace(/^今天\s*·\s*/, "今天 ").replace(/^昨天\s*·\s*/, "昨天 ") : "";
    const progressTxt = `${snap.loaded || 0} / ${snap.total || 0}`;
    hudLabelEl.textContent = shortLabel ? `${shortLabel} · ${progressTxt}` : progressTxt;
    const months = Array.isArray(snap.months) ? snap.months : [];
    hudCaretEl.hidden = months.length < 2;
  };

  const onScroll = () => {
    if (scrollRaf) return;
    scrollRaf = requestAnimationFrame(() => {
      scrollRaf = 0;
      syncHud();
    });
  };
  const scrollTarget = scrollEl || window;
  scrollTarget.addEventListener("scroll", onScroll, { passive: true });

  const destroy = () => {
    destroyed = true;
    cancelAnimationFrame(scrollRaf);
    scrollTarget.removeEventListener("scroll", onScroll);
    document.removeEventListener("click", onDocClickCloseHud);
    resetSections();
    if (sentinelEl && sentinelObs) sentinelObs.unobserve(sentinelEl);
    sentinelObs?.disconnect();
    sectionObs?.disconnect();
    cardObs?.disconnect();
    hudEl.remove();
  };

  return {
    registerSection,
    resetSections,
    observeCard,
    invalidateHibernatedHeights,
    renderFooter,
    syncHud,
    getSections: () => sections,
    destroy,
  };
}
