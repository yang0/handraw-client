import { api, clear, closeModal, el, inkFeedback, localImg, onEvent, openURL, pulseAnchor, remoteThumb, showModal, toast } from "./api.js";

function isPopoverOpen(popEl) {
  if (!popEl) return false;
  if (popEl.classList.contains("is-open")) return true;
  try {
    return typeof popEl.matches === "function" && popEl.matches(":popover-open");
  } catch {
    return false;
  }
}

export const WORK_PRICE_TIERS = [1, 2, 3, 5, 10, 20];
export const INSP_PRICE_PRESETS = [1, 2, 3, 5, 10, 20];
export const RESOURCE_PRICE_PRESETS = [2, 5, 10, 20, 50];

// Crisp minimalist "publish / broadcast upward" stroke SVG icon (inherits currentColor)
export const AUTO_PUBLISH_SVG =
  '<svg viewBox="0 0 20 20" width="14" height="14" fill="none" stroke="currentColor" stroke-width="1.85" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">' +
  '<path d="M10 13.5V4"/>' +
  '<path d="M6.2 7.6 10 3.8l3.8 3.8"/>' +
  '<path d="M4 13.2v1.6A2.2 2.2 0 0 0 6.2 17h7.6a2.2 2.2 0 0 0 2.2-2.2v-1.6"/>' +
  "</svg>";

export function createPublishIcon(cls = "as-svg-ico") {
  const span = document.createElement("span");
  span.className = cls;
  span.setAttribute("aria-hidden", "true");
  span.innerHTML = AUTO_PUBLISH_SVG;
  return span;
}

export const CATEGORY_META = {
  work: {
    key: "works",
    kind: "work",
    title: "作品",
    desc: "手绘 Skill 配方生图",
    min: 1,
    max: 20,
    tiers: WORK_PRICE_TIERS,
    fixedTiers: true,
    defaultPrice: 2,
    hint: "仅支持 1/2/3/5/10/20 档位",
  },
  inspiration: {
    key: "inspirations",
    kind: "inspiration",
    title: "灵感库",
    desc: "直写提示词出图与收藏灵感",
    min: 1,
    max: 20,
    tiers: INSP_PRICE_PRESETS,
    fixedTiers: false,
    defaultPrice: 2,
    hint: "支持 1~20 积分自定义",
  },
  style: {
    key: "styles",
    kind: "style",
    title: "我的画风",
    desc: "自建带封面画风（提示词黑盒保护）",
    min: 1,
    max: 500,
    tiers: RESOURCE_PRICE_PRESETS,
    fixedTiers: false,
    defaultPrice: 5,
    hint: "提示词服务端黑盒保护 · 1~500 积分",
  },
  layout: {
    key: "layouts",
    kind: "layout",
    title: "我的图型",
    desc: "自建带封面图型（约束规则黑盒保护）",
    min: 1,
    max: 500,
    tiers: RESOURCE_PRICE_PRESETS,
    fixedTiers: false,
    defaultPrice: 5,
    hint: "约束规则服务端黑盒保护 · 1~500 积分",
  },
};

export function normalizeAutoShareConfig(raw) {
  const src = raw && typeof raw === "object" ? raw : {};
  const workP = Number(src.works?.defaultPrice);
  const inspP = Number(src.inspirations?.defaultPrice);
  const styleP = Number(src.styles?.defaultPrice);
  const layoutP = Number(src.layouts?.defaultPrice);
  const works = {
    enabled: Boolean(src.works?.enabled),
    defaultPrice: WORK_PRICE_TIERS.includes(workP) ? workP : 2,
  };
  const inspirations = {
    enabled: Boolean(src.inspirations?.enabled),
    defaultPrice: Number.isFinite(inspP) && inspP >= 1 && inspP <= 20 ? Math.trunc(inspP) : 2,
  };
  const styles = {
    enabled: Boolean(src.styles?.enabled),
    defaultPrice: Number.isFinite(styleP) && styleP >= 1 && styleP <= 500 ? Math.trunc(styleP) : 5,
  };
  const layouts = {
    enabled: Boolean(src.layouts?.enabled),
    defaultPrice: Number.isFinite(layoutP) && layoutP >= 1 && layoutP <= 500 ? Math.trunc(layoutP) : 5,
  };
  return {
    enabled: works.enabled || inspirations.enabled || styles.enabled || layouts.enabled,
    delaySeconds: 30,
    skipWithRefs: true,
    works,
    inspirations,
    styles,
    layouts,
  };
}

export function creatorNetPoints(price) {
  const p = Math.max(1, Number(price) || 1);
  const net = Math.max(1, Math.round(p * 0.8 * 10) / 10);
  return Number.isInteger(net) ? String(net) : net.toFixed(1);
}

export function categoryDefaultPrice(cfg, kind) {
  const c = normalizeAutoShareConfig(cfg);
  const meta = CATEGORY_META[kind];
  if (!meta) return 2;
  return c[meta.key]?.defaultPrice || meta.defaultPrice;
}

export function isCategoryAutoShareActive(cfg, kind) {
  const c = normalizeAutoShareConfig(cfg);
  const meta = CATEGORY_META[kind];
  if (!meta) return false;
  return Boolean(c[meta.key]?.enabled);
}

function appendNodes(parent, ...nodes) {
  for (const n of nodes) {
    if (n !== null && n !== undefined && n !== false) {
      parent.append(n);
    }
  }
}

let cachedSnapshot = {
  config: normalizeAutoShareConfig(null),
  loggedIn: false,
  pendingCount: 0,
  failedCount: 0,
  serverNow: Date.now(),
  clockOffsetMs: 0,
  items: [],
  loaded: false,
};

const listeners = new Set();
let sseBound = false;

function applySnapshot(snap) {
  if (!snap || typeof snap !== "object") return cachedSnapshot;
  const now = Date.now();
  const serverNow = Number(snap.serverNow) || now;
  cachedSnapshot = {
    config: normalizeAutoShareConfig(snap.config),
    loggedIn: Boolean(snap.loggedIn),
    pendingCount: Number(snap.pendingCount) || 0,
    failedCount: Number(snap.failedCount) || 0,
    serverNow,
    clockOffsetMs: serverNow - now,
    items: Array.isArray(snap.items) ? snap.items : [],
    loaded: true,
  };
  for (const fn of listeners) {
    try { fn(cachedSnapshot); } catch {}
  }
  return cachedSnapshot;
}

export function getAutoShareSnapshot() {
  return cachedSnapshot;
}

export async function fetchAutoShareSnapshot() {
  try {
    const res = await api("GET", "/api/auto-share");
    return applySnapshot(res);
  } catch {
    return cachedSnapshot;
  }
}

export function subscribeAutoShare(fn) {
  if (!sseBound) {
    sseBound = true;
    onEvent((msg) => {
      if (!msg) return;
      if (msg.type === "auto_share" && msg.data) {
        applySnapshot(msg.data);
      } else if (msg.type === "settings" && msg.data?.autoShare) {
        applySnapshot({ ...cachedSnapshot, config: msg.data.autoShare, serverNow: Date.now() });
      } else if (msg.type === "account") {
        fetchAutoShareSnapshot();
      }
    });
  }
  listeners.add(fn);
  return () => listeners.delete(fn);
}

export function formatRemainingSeconds(scheduledAt, clockOffsetMs = 0) {
  if (!scheduledAt) return 0;
  const approxServerNow = Date.now() + (Number(clockOffsetMs) || 0);
  return Math.max(0, Math.ceil((scheduledAt - approxServerNow) / 1000));
}

export function formatCountdownLabel(sec) {
  const s = Math.max(0, Math.trunc(sec || 0));
  if (s >= 60) {
    const m = Math.floor(s / 60);
    const rem = s % 60;
    return rem > 0 ? `${m}分${rem}秒` : `${m}分钟`;
  }
  return `${s}s`;
}

function relativeTimeLabel(tsMs) {
  if (!tsMs) return "";
  const diff = Math.max(0, Math.floor((Date.now() - tsMs) / 1000));
  if (diff < 60) return "刚刚";
  if (diff < 3600) return `${Math.floor(diff / 60)} 分钟前`;
  if (diff < 86400) return `${Math.floor(diff / 3600)} 小时前`;
  const d = new Date(tsMs);
  return `${d.getMonth() + 1}/${d.getDate()} ${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`;
}

export function renderAutoShareTopbar(btnEl, popEl, snap) {
  if (!btnEl || !popEl) return;
  const cfg = normalizeAutoShareConfig(snap?.config);
  const items = Array.isArray(snap?.items) ? snap.items : [];
  const pendingItems = items.filter((x) => x.status === "pending" || x.status === "publishing");
  const failedItems = items.filter((x) => x.status === "failed");
  const activeCount = pendingItems.length;
  const enabledCats = [cfg.works.enabled, cfg.inspirations.enabled, cfg.styles.enabled, cfg.layouts.enabled].filter(Boolean).length;
  const isAnyAutoOn = enabledCats > 0;

  let label = "自动发布";
  let badgeText = "";
  let badgeClass = "as-top-state";
  let dotClass = "";

  if (activeCount > 0) {
    const firstPending = pendingItems.find((x) => x.status === "pending" && x.scheduledAt);
    if (firstPending) {
      const rem = formatRemainingSeconds(firstPending.scheduledAt, snap.clockOffsetMs);
      label = activeCount > 1 ? `待发布 ${activeCount}` : `${formatCountdownLabel(rem)} 后发布`;
    } else {
      label = `发布中 ${activeCount}`;
    }
    dotClass = "as-top-dot is-pending";
  } else if (failedItems.length > 0) {
    label = `发布异常 ${failedItems.length}`;
    dotClass = "as-top-dot is-failed";
  } else if (isAnyAutoOn) {
    label = "自动发布";
    badgeText = `${enabledCats}类开`;
    badgeClass = "as-top-state is-on";
  } else {
    label = "自动发布";
    badgeText = "关";
  }

  const nextTitle = isAnyAutoOn
    ? `已开启 ${enabledCats} 个栏目的自动发布（点击查看实时队列与历史记录）`
    : "自动发布当前未开启（点击查看队列，可在各栏目页头按需开启并选价）";
  const btnSig = `${activeCount > 0}|${isAnyAutoOn}|${failedItems.length}|${label}|${badgeText}|${dotClass}`;

  btnEl.classList.remove("hidden");
  btnEl.classList.toggle("is-active", activeCount > 0);
  btnEl.classList.toggle("is-on", isAnyAutoOn && activeCount === 0 && failedItems.length === 0);
  btnEl.classList.toggle("has-error", activeCount === 0 && failedItems.length > 0);
  btnEl.classList.toggle("is-idle", !isAnyAutoOn && activeCount === 0 && failedItems.length === 0);
  if (btnEl.title !== nextTitle) btnEl.title = nextTitle;

  // #255: skip rebuilding the topbar button SVG/spans when its visual state is unchanged.
  if (btnEl.dataset.renderSig !== btnSig) {
    btnEl.dataset.renderSig = btnSig;
    clear(btnEl);
    const ico = createPublishIcon("as-top-ico");
    const badgeNode = badgeText ? el("span", { class: badgeClass }, badgeText) : null;
    const dotNode = dotClass ? el("span", { class: dotClass, "aria-hidden": "true" }) : null;
    appendNodes(btnEl, ico, el("span", { class: "as-top-label" }, label), badgeNode, dotNode);
  }

  if (isPopoverOpen(popEl)) {
    renderAutoSharePopoverBody(popEl, snap);
  }
}

function renderAutoSharePopoverBody(popEl, snap) {
  const cfg = normalizeAutoShareConfig(snap?.config);
  const items = (Array.isArray(snap?.items) ? snap.items : []).slice(0, 30);
  const pendingCount = items.filter((x) => x.status === "pending").length;
  const hasHistory = items.some((x) => x.status !== "pending" && x.status !== "publishing");

  clear(popEl);

  const enabledList = ["work", "inspiration", "style", "layout"]
    .map((k) => ({ meta: CATEGORY_META[k], cat: cfg[CATEGORY_META[k].key] }))
    .filter((x) => x.cat.enabled);
  const isAnyAutoOn = enabledList.length > 0;

  const head = el("div", { class: "as-pop-head" },
    el("div", { class: "as-pop-title-wrap" },
      createPublishIcon("as-pop-ico"),
      el("strong", { class: "as-pop-title" }, "自动发布队列"),
      el("span", { class: `as-status-pill ${isAnyAutoOn ? "is-on" : ""}` },
        isAnyAutoOn ? `${enabledList.length}/4 已开` : "未开启"
      )
    ),
    el("div", { class: "as-pop-head-actions" },
      isAnyAutoOn && pendingCount === 0 ? el("button", {
        type: "button",
        class: "btn btn-sm",
        title: "扫描已开启栏目中尚未发布的历史内容",
        onClick: async (ev) => {
          const btn = ev.currentTarget;
          btn.disabled = true;
          btn.textContent = "扫描中…";
          try {
            const res = await api("POST", "/api/auto-share/scan", {});
            if (res?.snapshot) applySnapshot(res.snapshot);
            const q = Number(res?.queued || 0);
            toast(q > 0 ? `已扫描到 ${q} 条未发布内容，进入 30 秒缓冲队列` : "已开启栏目下的合规内容均已发布");
          } catch (e) {
            toast(e.message || "扫描失败");
            btn.disabled = false;
            btn.textContent = "扫描未发布";
          }
        },
      }, "扫描未发布") : null,
      pendingCount > 1 ? el("button", {
        type: "button",
        class: "btn btn-sm",
        title: "取消当前所有待发布倒计时",
        onClick: async () => {
          try {
            const res = await api("POST", "/api/auto-share/skip-all", {});
            applySnapshot(res);
            pulseAnchor(null, "muted");
          } catch (e) { toast(e.message || "操作失败"); }
        },
      }, "全部跳过") : null,
      hasHistory ? el("button", {
        type: "button",
        class: "btn btn-sm as-link-btn",
        title: "清空已完成与已跳过的历史记录",
        onClick: async () => {
          try {
            const res = await api("DELETE", "/api/auto-share/history");
            applySnapshot(res);
          } catch (e) { toast(e.message || "清空失败"); }
        },
      }, "清空记录") : null
    )
  );

  // Compact read-only status overview for the 4 categories
  const summaryStrip = el("div", { class: "as-pop-summary" },
    ...["work", "inspiration", "style", "layout"].map((k) => {
      const meta = CATEGORY_META[k];
      const cat = cfg[meta.key];
      return el("span", { class: `as-pop-chip ${cat.enabled ? "is-on" : ""}` },
        cat.enabled ? `${meta.title} · ${cat.defaultPrice}分` : `${meta.title} · 关`
      );
    })
  );

  const listWrap = el("div", { class: "as-pop-list" });
  if (!items.length) {
    listWrap.appendChild(el("div", { class: "as-pop-empty" },
      createPublishIcon("as-pop-empty-ico"),
      el("strong", null, isAnyAutoOn ? "暂无发布记录" : "尚未开启自动发布"),
      el("span", { class: "muted" },
        isAnyAutoOn
          ? "新创作及历史未发布内容会自动进入 30 秒缓冲队列，含参考图作品默认跳过。"
          : "可在「作品 / 灵感库 / 我的画风 / 我的图型」各自栏目页头按需开启并设置积分。"
      )
    ));
  } else {
    for (const it of items) {
      listWrap.appendChild(renderAutoShareQueueRow(it, snap.clockOffsetMs));
    }
  }

  appendNodes(popEl, head, summaryStrip, listWrap);
}

function resolveQueueThumbSrc(raw) {
  let s = String(raw || "").trim();
  if (!s) return "";
  if (s.startsWith("/files/local?path=")) {
    try {
      const q = new URL(s, location.origin).searchParams.get("path");
      if (q) s = q;
    } catch {}
  }
  if (/^https?:\/\//i.test(s)) return remoteThumb(s);
  return localImg(s);
}

function renderAutoShareQueueRow(it, clockOffsetMs) {
  const meta = CATEGORY_META[it.kind] || { title: "资源" };
  const thumbSrc = resolveQueueThumbSrc(it.thumb);
  let thumbNode;
  if (thumbSrc) {
    const imgEl = el("img", {
      class: "as-row-thumb",
      src: thumbSrc,
      alt: "",
      loading: "lazy",
      "data-local-fallback": "1",
      onError: () => {
        const ph = el("div", { class: "as-row-thumb as-row-thumb-ph", "aria-hidden": "true" }, createPublishIcon("as-svg-ico"));
        imgEl.replaceWith(ph);
      },
    });
    thumbNode = imgEl;
  } else {
    thumbNode = el("div", { class: "as-row-thumb as-row-thumb-ph", "aria-hidden": "true" }, createPublishIcon("as-svg-ico"));
  }

  let statusLine;
  const actions = [];

  if (it.status === "pending") {
    const rem = formatRemainingSeconds(it.scheduledAt, clockOffsetMs);
    statusLine = el("span", { class: "as-row-status is-pending", "data-as-countdown": String(it.scheduledAt || 0) },
      rem > 0 ? `⏳ ${formatCountdownLabel(rem)} 后以 ${it.price} 积分发布` : `⏳ 即将以 ${it.price} 积分发布`
    );
    actions.push(
      el("button", {
        type: "button",
        class: "btn btn-sm btn-primary as-mini-btn",
        onClick: async (ev) => {
          ev.currentTarget.disabled = true;
          try {
            const res = await api("POST", `/api/auto-share/${encodeURIComponent(it.id)}/now`, {});
            applySnapshot(res);
          } catch (e) {
            toast(e.message || "立即发布失败");
            fetchAutoShareSnapshot();
          }
        },
      }, "立即发"),
      el("button", {
        type: "button",
        class: "btn btn-sm as-mini-btn",
        onClick: async (ev) => {
          ev.currentTarget.disabled = true;
          try {
            const res = await api("POST", `/api/auto-share/${encodeURIComponent(it.id)}/skip`, {});
            applySnapshot(res);
          } catch (e) {
            toast(e.message || "跳过失败");
          }
        },
      }, "跳过")
    );
  } else if (it.status === "publishing") {
    statusLine = el("span", { class: "as-row-status is-pending" }, `正在以 ${it.price} 积分发布到社区…`);
  } else if (it.status === "published") {
    statusLine = el("span", { class: "as-row-status is-ok" },
      `✓ 已发布 · ${it.price} 积分${it.publishedAt ? ` · ${relativeTimeLabel(it.publishedAt)}` : ""}`
    );
    if (it.url) {
      actions.push(el("button", {
        type: "button",
        class: "btn btn-sm as-mini-btn",
        onClick: () => openURL(it.url),
      }, "查看 ↗"));
    }
  } else if (it.status === "failed") {
    statusLine = el("span", { class: "as-row-status is-err", title: it.reason || "发布失败" },
      `✕ ${it.reason || "发布失败"}`
    );
    actions.push(el("button", {
      type: "button",
      class: "btn btn-sm btn-primary as-mini-btn",
      onClick: async (ev) => {
        ev.currentTarget.disabled = true;
        try {
          const res = await api("POST", `/api/auto-share/${encodeURIComponent(it.id)}/retry`, {});
          applySnapshot(res);
          inkFeedback("已重新发布", { tone: "seal" });
        } catch (e) {
          toast(e.message || "重试失败");
          fetchAutoShareSnapshot();
        }
      },
    }, "重试"));
  } else {
    statusLine = el("span", { class: "as-row-status is-muted", title: it.reason || "已跳过" },
      `• ${it.reason || (it.status === "canceled" ? "已跳过" : "已跳过")}`
    );
    if (it.status === "canceled" || (it.status === "skipped" && !String(it.reason || "").includes("缺少"))) {
      actions.push(el("button", {
        type: "button",
        class: "btn btn-sm as-mini-btn",
        title: `以 ${it.price} 积分手动发布这一条`,
        onClick: async (ev) => {
          ev.currentTarget.disabled = true;
          try {
            const res = await api("POST", `/api/auto-share/${encodeURIComponent(it.id)}/retry`, {});
            applySnapshot(res);
            inkFeedback("已发布", { tone: "seal" });
          } catch (e) {
            toast(e.message || "发布失败");
            fetchAutoShareSnapshot();
          }
        },
      }, "改为发布"));
    }
  }

  const canDeleteRow = it.status !== "publishing";
  const delBtn = canDeleteRow
    ? el("button", {
        type: "button",
        class: "as-row-del-btn",
        title: "删除这条记录",
        "aria-label": `删除「${it.title || "未命名"}」记录`,
        onClick: async (ev) => {
          ev.stopPropagation();
          ev.currentTarget.disabled = true;
          try {
            const res = await api("DELETE", `/api/auto-share/${encodeURIComponent(it.id)}`);
            applySnapshot(res);
          } catch (e) {
            toast(e.message || "删除记录失败");
            ev.currentTarget.disabled = false;
          }
        },
      }, "✕")
    : null;

  return el("div", { class: `as-pop-row is-${it.status}` },
    thumbNode,
    el("div", { class: "as-row-main" },
      el("div", { class: "as-row-top" },
        el("span", { class: "as-kind-tag" }, meta.title),
        it.historical ? el("span", { class: "as-hist-tag" }, "历史") : null,
        el("span", { class: "as-row-title", title: it.title || "未命名" }, it.title || "未命名")
      ),
      statusLine
    ),
    (actions.length || delBtn) ? el("div", { class: "as-row-actions" }, ...actions, delBtn) : null
  );
}

/**
 * Installs a lightweight 1-second ticker that updates topbar countdown text
 * and visible inline countdown ribbons ONLY while there are pending items.
 */
export function startAutoShareTopbarSync() {
  const btn = document.getElementById("btn-autoshare");
  const pop = document.getElementById("autoshare-popover");
  if (!btn || !pop) return () => {};

  let tickTimer = null;
  const ensureTicker = (snap) => {
    const hasPending = (snap?.items || []).some((x) => x.status === "pending" && x.scheduledAt);
    if (hasPending && !tickTimer) {
      tickTimer = window.setInterval(() => {
        const cur = getAutoShareSnapshot();
        const stillPending = (cur.items || []).some((x) => x.status === "pending" && x.scheduledAt);
        if (!stillPending) {
          window.clearInterval(tickTimer);
          tickTimer = null;
          return;
        }
        renderAutoShareTopbar(btn, pop, cur);
        document.querySelectorAll("[data-as-banner-countdown]").forEach((node) => {
          const sched = Number(node.dataset.asBannerCountdown || 0);
          const price = Number(node.dataset.asBannerPrice || 2);
          if (!sched) return;
          const rem = formatRemainingSeconds(sched, cur.clockOffsetMs);
          node.textContent = rem > 0
            ? `⏳ ${formatCountdownLabel(rem)} 后以 ${price} 积分自动发布`
            : `⏳ 即将以 ${price} 积分自动发布…`;
        });
      }, 1000);
    } else if (!hasPending && tickTimer) {
      window.clearInterval(tickTimer);
      tickTimer = null;
    }
  };

  const render = (snap) => {
    renderAutoShareTopbar(btn, pop, snap);
    ensureTicker(snap);
  };

  // Lazily populate popover thumbnails only when opened so cold startup does not
  // fetch/decode 30 hidden queue thumbnails in the background (#414).
  const onPopoverBeforeToggle = (ev) => {
    if (ev?.newState === "open") {
      renderAutoSharePopoverBody(pop, getAutoShareSnapshot());
    }
  };
  const onBtnClick = () => {
    renderAutoSharePopoverBody(pop, getAutoShareSnapshot());
  };
  pop.addEventListener("beforetoggle", onPopoverBeforeToggle);
  btn.addEventListener("click", onBtnClick);

  const unsub = subscribeAutoShare(render);
  fetchAutoShareSnapshot().then(render);
  return () => {
    unsub();
    pop.removeEventListener("beforetoggle", onPopoverBeforeToggle);
    btn.removeEventListener("click", onBtnClick);
    if (tickTimer) {
      window.clearInterval(tickTimer);
      tickTimer = null;
    }
  };
}

/**
 * Compact creation-point micro-pill (Studio / Collect Inspiration / Style & Layout modals).
 * Appears ONLY when auto-publish is enabled for the given category; clicking toggles
 * "仅本次私有" without opening any modal!
 */
export function createAutoShareMicroPill({
  kind,
  getKind,
  skip = false,
  price = 0,
  onChange,
} = {}) {
  let localSkip = Boolean(skip);
  let localPrice = Number(price) || 0;

  const resolveKind = () => (typeof getKind === "function" ? getKind() : kind) || "work";
  const wrap = el("div", { class: "as-micro-wrap hidden" });
  let wasConnected = false;
  let unsub = () => {};

  const render = (snap) => {
    if (wrap.isConnected) wasConnected = true;
    else if (wasConnected) {
      unsub();
      return;
    }
    const k = resolveKind();
    const cfg = normalizeAutoShareConfig(snap?.config);
    const active = isCategoryAutoShareActive(cfg, k);
    wrap.classList.toggle("hidden", !active);
    if (!active) {
      clear(wrap);
      return;
    }
    const meta = CATEGORY_META[k] || CATEGORY_META.work;
    const effPrice = localPrice > 0 ? localPrice : categoryDefaultPrice(cfg, k);

    clear(wrap);
    const toggleBtn = el("button", {
      type: "button",
      class: `as-micro-pill ${localSkip ? "is-private" : "is-auto"}`,
      title: localSkip
        ? "本次保持私有，不会自动发布到社区（点击恢复自动发布）"
        : `完成后 30 秒缓冲后以 ${effPrice} 积分自动发布至${meta.title}（点击切换为仅本次私有）`,
      onClick: () => {
        localSkip = !localSkip;
        onChange?.({ skip: localSkip, price: localPrice });
        render(getAutoShareSnapshot());
      },
    },
      localSkip ? el("span", { class: "as-micro-ico", "aria-hidden": "true" }, "🔒") : createPublishIcon("as-micro-ico"),
      el("span", null, localSkip ? "仅本次私有" : `30s 后 · ${effPrice}分自动发`)
    );

    wrap.appendChild(toggleBtn);
  };

  unsub = subscribeAutoShare(render);
  if (!getAutoShareSnapshot().loaded) {
    fetchAutoShareSnapshot().then(render);
  } else {
    render(getAutoShareSnapshot());
  }

  return {
    el: wrap,
    refresh: () => render(getAutoShareSnapshot()),
    getValue: () => ({ skip: localSkip, price: localPrice }),
    reset: () => {
      localSkip = false;
      localPrice = 0;
      onChange?.({ skip: localSkip, price: localPrice });
      render(getAutoShareSnapshot());
    },
    destroy: unsub,
  };
}

/**
 * Non-blocking inline status ribbon for a specific run/target (Studio & Works details).
 */
export function createAutoShareTargetRibbon(targetId) {
  const wrap = el("div", { class: "as-inline-ribbon hidden" });
  let wasConnected = false;
  let unsub = () => {};

  const render = (snap) => {
    if (wrap.isConnected) wasConnected = true;
    else if (wasConnected) {
      unsub();
      return;
    }
    if (!targetId) {
      wrap.classList.add("hidden");
      clear(wrap);
      return;
    }
    const items = Array.isArray(snap?.items) ? snap.items : [];
    const it = items.find((x) => x.targetId === targetId);
    if (!it) {
      wrap.classList.add("hidden");
      clear(wrap);
      return;
    }
    wrap.classList.remove("hidden");
    wrap.className = `as-inline-ribbon is-${it.status}`;
    clear(wrap);

    if (it.status === "pending") {
      const rem = formatRemainingSeconds(it.scheduledAt, snap.clockOffsetMs);
      const txt = el("span", {
        class: "as-inline-text",
        "data-as-banner-countdown": String(it.scheduledAt || 0),
        "data-as-banner-price": String(it.price || 2),
      }, rem > 0
        ? `⏳ ${formatCountdownLabel(rem)} 后以 ${it.price} 积分自动发布`
        : `⏳ 即将以 ${it.price} 积分自动发布…`
      );
      appendNodes(
        wrap,
        txt,
        el("div", { class: "as-inline-actions" },
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary as-mini-btn",
            onClick: async (ev) => {
              ev.currentTarget.disabled = true;
              try {
                const res = await api("POST", `/api/auto-share/${encodeURIComponent(it.id)}/now`, {});
                applySnapshot(res);
              } catch (e) { toast(e.message || "发布失败"); }
            },
          }, "立即发"),
          el("button", {
            type: "button",
            class: "btn btn-sm as-mini-btn",
            onClick: async (ev) => {
              ev.currentTarget.disabled = true;
              try {
                const res = await api("POST", `/api/auto-share/${encodeURIComponent(it.id)}/skip`, {});
                applySnapshot(res);
              } catch (e) { toast(e.message || "跳过失败"); }
            },
          }, "跳过")
        )
      );
    } else if (it.status === "publishing") {
      wrap.appendChild(el("span", { class: "as-inline-text" }, `正在以 ${it.price} 积分自动发布…`));
    } else if (it.status === "published") {
      appendNodes(
        wrap,
        el("span", { class: "as-inline-text" }, `✓ 已自动发布至社区（${it.price} 积分）`),
        it.url ? el("button", {
          type: "button",
          class: "btn btn-sm as-mini-btn",
          onClick: () => openURL(it.url),
        }, "官网查看 ↗") : null
      );
    } else if (it.status === "failed") {
      appendNodes(
        wrap,
        el("span", { class: "as-inline-text" }, `✕ 自动发布失败：${it.reason || "请重试"}`),
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary as-mini-btn",
          onClick: async (ev) => {
            ev.currentTarget.disabled = true;
            try {
              const res = await api("POST", `/api/auto-share/${encodeURIComponent(it.id)}/retry`, {});
              applySnapshot(res);
            } catch (e) { toast(e.message || "重试失败"); }
          },
        }, "重试")
      );
    } else {
      wrap.appendChild(el("span", { class: "as-inline-text" }, `• 已跳过自动发布：${it.reason || "保持私有"}`));
    }
  };

  unsub = subscribeAutoShare(render);
  render(getAutoShareSnapshot());
  return { el: wrap, destroy: unsub };
}

/**
 * Compact warm-paper dialog to pick default points when turning ON a single
 * category's auto-publish (or adjusting its default price while already ON).
 * Only touches that single category — never flips other categories!
 */
export function openCategoryPriceDialog(kind, { mode = "enable" } = {}) {
  const meta = CATEGORY_META[kind];
  if (!meta) return;
  const snap = getAutoShareSnapshot();
  const cfg = normalizeAutoShareConfig(snap.config);
  let selectedPrice = categoryDefaultPrice(cfg, kind);

  const earnEl = el("span", { class: "as-cat-earn" }, "");
  const pillsWrap = el("div", { class: "as-price-pills as-dialog-pills" });
  const submitBtn = el("button", { type: "button", class: "btn btn-primary" }, "");
  const histNotice = mode === "enable"
    ? el("div", { class: "as-dialog-hist hidden" }, "")
    : null;

  if (histNotice) {
    api("GET", `/api/auto-share/scan-preview?kind=${encodeURIComponent(kind)}`)
      .then((res) => {
        const cnt = Number(res?.eligibleCount || 0);
        if (cnt > 0 && histNotice.isConnected) {
          histNotice.textContent = `📦 检测到本地有 ${cnt} 条未发布的历史「${meta.title}」，开启后将一同进入 30 秒缓冲队列（含参考图已自动排除）`;
          histNotice.classList.remove("hidden");
        }
      })
      .catch(() => {});
  }

  let customIn = null;
  const syncUI = () => {
    earnEl.textContent = `售出约得 +${creatorNetPoints(selectedPrice)} 积分 (80%)`;
    pillsWrap.querySelectorAll("button").forEach((b) => {
      b.classList.toggle("is-active", Number(b.dataset.price) === selectedPrice);
    });
    if (customIn && Number(customIn.value) !== selectedPrice) {
      customIn.value = String(selectedPrice);
    }
    submitBtn.textContent = mode === "reprice"
      ? `保存默认价（${selectedPrice} 积分）`
      : `开启自动发布（${selectedPrice} 积分）`;
  };

  for (const tier of meta.tiers) {
    const label = tier === meta.defaultPrice ? `${tier} 积分 (推荐)` : `${tier} 积分`;
    pillsWrap.appendChild(el("button", {
      type: "button",
      class: "as-price-pill as-dialog-pill",
      dataset: { price: String(tier) },
      onClick: () => {
        selectedPrice = tier;
        syncUI();
      },
    }, label));
  }

  let customRow = null;
  if (!meta.fixedTiers) {
    customIn = el("input", {
      type: "number",
      class: "input as-price-custom",
      min: String(meta.min),
      max: String(meta.max),
      step: "1",
      value: String(selectedPrice),
      "aria-label": `${meta.title}自定义默认积分`,
    });
    customIn.addEventListener("input", () => {
      const v = Math.trunc(Number(customIn.value));
      if (Number.isFinite(v) && v >= meta.min && v <= meta.max) {
        selectedPrice = v;
        syncUI();
      }
    });
    customRow = el("label", { class: "as-custom-wrap" },
      el("span", { class: "muted" }, `自定义 (${meta.min}~${meta.max})：`),
      customIn,
      el("span", { class: "muted" }, "积分")
    );
  }

  submitBtn.addEventListener("click", async () => {
    if (!meta.fixedTiers && customIn) {
      const v = Math.trunc(Number(customIn.value));
      if (!Number.isFinite(v) || v < meta.min || v > meta.max) {
        return toast(`${meta.title}积分须在 ${meta.min}~${meta.max} 之间`);
      }
      selectedPrice = v;
    }
    submitBtn.disabled = true;
    const prev = submitBtn.textContent;
    submitBtn.textContent = "保存中…";
    try {
      // ONLY touch this single category!
      const patch = {
        [meta.key]: { enabled: true, defaultPrice: selectedPrice },
      };
      const res = await api("PATCH", "/api/settings", { autoShare: patch });
      if (res?.settings?.autoShare) {
        applySnapshot({ ...getAutoShareSnapshot(), config: res.settings.autoShare, serverNow: Date.now() });
      }
      await fetchAutoShareSnapshot();
      closeModal();
      inkFeedback(mode === "reprice" ? `默认 ${selectedPrice} 积分` : "已开启自动发布", { tone: "seal" });
    } catch (e) {
      toast(e.message || "保存失败");
      submitBtn.disabled = false;
      submitBtn.textContent = prev;
    }
  });

  syncUI();

  const safetyNote = el("div", { class: "as-dialog-safety" },
    el("span", null,
      kind === "work" || kind === "inspiration"
        ? "🛡 内置安全保障：每条均有 30 秒缓冲可随时跳过 · 含上传参考图或改图自动保持私有"
        : "🛡 内置安全保障：每条均有 30 秒缓冲可随时跳过 · 特征提示词全程服务端黑盒保护"
    )
  );

  const body = el("div", { class: "col as-price-dialog-body" },
    el("p", { class: "muted", style: { margin: 0, fontSize: "12.5px" } },
      mode === "reprice"
        ? `调整「${meta.title}」自动发布到社区的默认解锁积分：`
        : `开启后，「${meta.title}」会按以下积分自动上架社区，他人解锁你得 80% 积分分成：`
    ),
    el("div", { class: "as-dialog-price-head" },
      el("strong", null, "选择默认解锁积分"),
      earnEl
    ),
    pillsWrap,
    customRow,
    histNotice,
    safetyNote
  );

  showModal(
    mode === "reprice" ? `调整「${meta.title}」默认发布价` : `开启「${meta.title}」自动发布`,
    body,
    [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
      submitBtn,
    ]
  );
}

/**
 * Per-section independent Auto-Publish switch for Works / Inspirations / Atlas headers (#220).
 * - OFF -> click opens compact price picker to enable ONLY this category (+ scan history).
 * - ON  -> click switch knob turns OFF ONLY this category in 1 click; click price badge adjusts price.
 */
export function createSectionAutoShareToggle({ kind, label = "自动发布" } = {}) {
  const meta = CATEGORY_META[kind];
  const wrap = el("div", { class: "as-sec-toggle-wrap" });
  if (!meta) return { el: wrap, destroy: () => {} };

  let busy = false;
  let wasConnected = false;
  let unsub = () => {};

  const turnOffOneClick = async () => {
    if (busy) return;
    busy = true;
    try {
      const patch = { [meta.key]: { enabled: false } };
      const res = await api("PATCH", "/api/settings", { autoShare: patch });
      if (res?.settings?.autoShare) {
        applySnapshot({ ...getAutoShareSnapshot(), config: res.settings.autoShare, serverNow: Date.now() });
      }
      await fetchAutoShareSnapshot();
      pulseAnchor(null, "muted");
    } catch (e) {
      toast(e.message || "关闭失败");
    } finally {
      busy = false;
    }
  };

  const render = (snap) => {
    if (wrap.isConnected) wasConnected = true;
    else if (wasConnected) {
      unsub();
      return;
    }
    const cfg = normalizeAutoShareConfig(snap?.config);
    const active = isCategoryAutoShareActive(cfg, kind);
    const price = categoryDefaultPrice(cfg, kind);
    clear(wrap);

    if (!active) {
      wrap.appendChild(el("button", {
        type: "button",
        class: "as-sec-toggle is-off",
        title: `开启「${meta.title}」自动发布（点击选择默认积分）`,
        "aria-pressed": "false",
        onClick: () => openCategoryPriceDialog(kind, { mode: "enable" }),
      },
        createPublishIcon("as-sec-ico"),
        el("span", { class: "as-sec-label" }, label),
        el("span", { class: "as-sec-knob", "aria-hidden": "true" })
      ));
    } else {
      wrap.appendChild(el("div", { class: "as-sec-toggle is-on" },
        el("button", {
          type: "button",
          class: "as-sec-price-btn",
          title: `当前默认价 ${price} 积分（点击调整价格）`,
          onClick: () => openCategoryPriceDialog(kind, { mode: "reprice" }),
        },
          createPublishIcon("as-sec-ico"),
          el("span", { class: "as-sec-label" }, `${label} · ${price}分 ▾`)
        ),
        el("button", {
          type: "button",
          class: "as-sec-off-btn",
          title: `点击一键关闭「${meta.title}」自动发布`,
          "aria-label": `关闭${meta.title}自动发布`,
          "aria-pressed": "true",
          onClick: () => turnOffOneClick(),
        }, el("span", { class: "as-sec-knob is-on", "aria-hidden": "true" }))
      ));
    }
  };

  unsub = subscribeAutoShare(render);
  if (!getAutoShareSnapshot().loaded) {
    fetchAutoShareSnapshot().then(render);
  } else {
    render(getAutoShareSnapshot());
  }

  return { el: wrap, destroy: unsub };
}

/**
 * First-run welcoming dialog encouraging users to share & earn points so they can
 * unlock others' styles and prompts, letting them configure the 4 independent switches (#220).
 */
export async function openAutoPublishOnboardingDialog(currentSettings = {}) {
  const existing = normalizeAutoShareConfig(currentSettings?.autoShare);
  const draft = {
    works: { enabled: true, defaultPrice: existing.works.defaultPrice },
    inspirations: { enabled: true, defaultPrice: existing.inspirations.defaultPrice },
    styles: { enabled: existing.styles.enabled, defaultPrice: existing.styles.defaultPrice },
    layouts: { enabled: existing.layouts.enabled, defaultPrice: existing.layouts.defaultPrice },
  };

  let counts = { work: 0, inspiration: 0, style: 0, layout: 0 };
  try {
    const prev = await api("GET", "/api/auto-share/scan-preview");
    if (prev?.counts) counts = prev.counts;
  } catch {}

  const grid = el("div", { class: "as-onboard-grid" });
  const confirmBtn = el("button", { type: "button", class: "btn btn-primary" }, "");

  const renderGrid = () => {
    clear(grid);
    let selectedCount = 0;
    for (const kind of ["work", "inspiration", "style", "layout"]) {
      const meta = CATEGORY_META[kind];
      const cat = draft[meta.key];
      if (cat.enabled) selectedCount++;

      const chk = el("input", {
        type: "checkbox",
        class: "as-switch-input",
        checked: Boolean(cat.enabled),
        "aria-label": `开启${meta.title}自动发布`,
        onChange: () => {
          cat.enabled = chk.checked;
          renderGrid();
        },
      });

      const pills = el("div", { class: "as-price-pills" });
      for (const tier of meta.tiers.slice(0, 5)) {
        pills.appendChild(el("button", {
          type: "button",
          class: `as-price-pill ${cat.defaultPrice === tier ? "is-active" : ""}`,
          onClick: () => {
            cat.defaultPrice = tier;
            renderGrid();
          },
        }, `${tier}分`));
      }

      const histCnt = Number(counts[kind] || 0);
      grid.appendChild(el("div", { class: `as-onboard-tile ${cat.enabled ? "is-enabled" : ""}` },
        el("div", { class: "as-cat-head" },
          el("div", { class: "col", style: { gap: "2px" } },
            el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
              el("strong", { class: "as-cat-name" }, meta.title),
              histCnt > 0 ? el("span", { class: "as-hist-badge" }, `待扫 ${histCnt} 条`) : null
            ),
            el("span", { class: "as-cat-desc" }, meta.desc)
          ),
          el("label", { class: "as-switch" }, chk, el("span", { class: "as-switch-track", "aria-hidden": "true" }))
        ),
        el("div", { class: "as-cat-price-block" },
          el("div", { class: "as-cat-price-meta" },
            el("span", { class: "as-cat-price-label" }, "默认解锁价"),
            el("span", { class: "as-cat-earn" }, `每次被解锁得 +${creatorNetPoints(cat.defaultPrice)} 积分`)
          ),
          pills
        )
      ));
    }
    confirmBtn.textContent = selectedCount > 0
      ? `开启已选（${selectedCount} 类）并开始创作`
      : "保持全部关闭，直接开始";
  };

  renderGrid();

  const markDismissed = async () => {
    try {
      await api("PATCH", "/api/settings", { autoShareOnboarded: true });
    } catch {}
    closeModal();
  };

  confirmBtn.addEventListener("click", async () => {
    confirmBtn.disabled = true;
    confirmBtn.textContent = "正在保存…";
    try {
      const res = await api("PATCH", "/api/settings", {
        autoShareOnboarded: true,
        autoShare: {
          works: { enabled: draft.works.enabled, defaultPrice: draft.works.defaultPrice },
          inspirations: { enabled: draft.inspirations.enabled, defaultPrice: draft.inspirations.defaultPrice },
          styles: { enabled: draft.styles.enabled, defaultPrice: draft.styles.defaultPrice },
          layouts: { enabled: draft.layouts.enabled, defaultPrice: draft.layouts.defaultPrice },
        },
      });
      if (res?.settings?.autoShare) {
        applySnapshot({ ...getAutoShareSnapshot(), config: res.settings.autoShare, serverNow: Date.now() });
      }
      await fetchAutoShareSnapshot();
      closeModal();
      const onNames = ["work", "inspiration", "style", "layout"]
        .filter((k) => draft[CATEGORY_META[k].key].enabled)
        .map((k) => CATEGORY_META[k].title);
      if (onNames.length) {
        toast(`已开启「${onNames.join("、")}」自动发布，随时可在各栏目页头一键关闭`);
      }
    } catch (e) {
      toast(e.message || "保存失败");
      confirmBtn.disabled = false;
      renderGrid();
    }
  });

  const body = el("div", { class: "col as-onboard-body" },
    el("div", { class: "as-onboard-hero" },
      el("strong", { class: "as-onboard-lead" }, "分享你的好作品，换取社区更多好画风与提示词"),
      el("p", { class: "as-onboard-copy" },
        "手绘风是一个创作者互助社区：开启「自动发布」后，你创作的作品、灵感和自建画风会按你设定的积分自动上架，他人每次解锁你可获得 ",
        el("strong", null, "80% 积分分成"),
        "——用赚来的积分，就能持续解锁更多大神的精选画风与提示词。"
      )
    ),
    grid,
    el("div", { class: "as-dialog-safety" },
      el("span", null, "🛡 每次发布前均有 30 秒缓冲可随时跳过 · 含上传参考图或改图自动保持私有 · 日后可在各栏目页头随时一键关闭")
    )
  );

  return new Promise((resolve) => {
    let settled = false;
    const finish = () => {
      if (!settled) {
        settled = true;
        resolve();
      }
    };
    showModal("开启自动发布，分享赚积分", body, [
      el("button", {
        type: "button",
        class: "btn",
        onClick: async () => {
          await markDismissed();
          finish();
        },
      }, "暂不开启"),
      confirmBtn,
    ], {
      className: "modal-auto-publish-onboard",
      onClose: () => {
        // Persist dismissed flag if closed via Esc/backdrop so it never nags twice
        api("PATCH", "/api/settings", { autoShareOnboarded: true }).catch(() => {});
        finish();
      },
    });
  });
}
