import { api, clear, closeModal, confirmModal, el, inkFeedback, isLoggedIn, openAuthPromptModal, openURL, pulseAnchor, randomId, showModal, showStackedModal, toast, viralCoverImg } from "../api.js";
import { markExternalWalletOpened, parseEconomy } from "../economy.js";
import { masonry, normalizeCardSize } from "../masonry.js";
import { createArchivePostPoolController, createVersionTimelineBar, openSmartCleanupModal } from "./viral-archive-pool.js";

function openWalletRecharge(openWalletFn) {
  if (typeof openWalletFn === "function") {
    openWalletFn("https://handraw-style.com/?view=wallet");
    return;
  }
  markExternalWalletOpened();
  openURL("https://www.handraw-style.com/?view=wallet");
}

function numOrNull(v) {
  if (v === null || v === undefined || v === "") return null;
  const n = Number(v);
  return Number.isFinite(n) ? n : null;
}

/**
 * Dual-key normalizer for additive viral billing fields from handraw-web / Go proxy (#915).
 * Handles snake_case and camelCase seamlessly so backend evolutions never break UI.
 */
export function normalizeCloudQuoteItem(q, rootRes = null) {
  if (!q || typeof q !== "object") return null;
  const priceCents = Number(q.priceCents ?? q.price_cents ?? 0) || 0;
  const basePriceCents = Number(q.basePriceCents ?? q.base_price_cents ?? priceCents) || priceCents;
  const billingMode = String(q.billingMode ?? q.billing_mode ?? rootRes?.billingMode ?? rootRes?.billing_mode ?? "");
  const freeReason = String(q.freeReason ?? q.free_reason ?? rootRes?.freeReason ?? rootRes?.free_reason ?? "");
  const trialRemaining = numOrNull(q.trialRemaining ?? q.trial_remaining ?? rootRes?.trialRemaining ?? rootRes?.trial_remaining);
  const trialTotal = numOrNull(q.trialTotal ?? q.trial_total ?? rootRes?.trialTotal ?? rootRes?.trial_total);
  const effectiveDate = String(q.effectiveDate ?? q.effective_date ?? rootRes?.effectiveDate ?? rootRes?.effective_date ?? "").trim();
  const dateFallbackNote = String(q.dateFallbackNote ?? q.date_fallback_note ?? rootRes?.dateFallbackNote ?? rootRes?.date_fallback_note ?? "").trim();
  const balanceCents = numOrNull(rootRes?.balanceCents ?? rootRes?.balance_cents ?? q.balanceCents ?? q.balance_cents);
  const freeToday = Boolean(q.freeToday ?? q.free_today ?? rootRes?.freeToday ?? rootRes?.free_today);
  const rawExactMatch = q.freeTodayExactMatch ?? q.free_today_exact_match ?? rootRes?.freeTodayExactMatch ?? rootRes?.free_today_exact_match;
  const freeTodayExactMatch = typeof rawExactMatch === "boolean"
    ? rawExactMatch
    : (billingMode === "free_public_cache" ? true : null);
  const freeTodayScope = q.freeTodayScope ?? q.free_today_scope ?? rootRes?.freeTodayScope ?? rootRes?.free_today_scope ?? null;
  const isTrial = billingMode === "free_trial";
  const isFree = Boolean(
    !isTrial && (
      priceCents === 0
      || q.entitled
      || billingMode === "free_public_cache"
      || billingMode === "free_entitled"
      || freeTodayExactMatch === true
    )
  );
  const cacheHit = Boolean(q.cacheHit ?? q.cache_hit ?? (billingMode === "paid_cache" || billingMode === "free_public_cache"));
  const affordable = Boolean(
    q.affordable !== undefined
      ? q.affordable
      : (isFree || isTrial || (balanceCents !== null && balanceCents >= priceCents))
  );
  return {
    ...q,
    priceCents,
    basePriceCents,
    billingMode,
    freeReason,
    trialRemaining,
    trialTotal,
    effectiveDate,
    dateFallbackNote,
    balanceCents,
    freeToday,
    freeTodayExactMatch,
    freeTodayScope,
    isTrial,
    entitled: isFree,
    isFree,
    cacheHit,
    affordable,
  };
}

export function normalizeCloudQueryMeta(res) {
  const b = (res && typeof res.billing === "object" && res.billing) ? res.billing : {};
  const chargedCents = Number(b.chargedCents ?? b.charged_cents ?? res?.chargedCents ?? res?.charged_cents ?? 0) || 0;
  const balanceCents = numOrNull(b.balanceCents ?? b.balance_cents ?? res?.balanceCents ?? res?.balance_cents);
  const billingMode = String(b.billingMode ?? b.billing_mode ?? b.mode ?? res?.billingMode ?? res?.billing_mode ?? "");
  const freeReason = String(b.freeReason ?? b.free_reason ?? res?.freeReason ?? res?.free_reason ?? "");
  const trialRemaining = numOrNull(b.trialRemaining ?? b.trial_remaining ?? res?.trialRemaining ?? res?.trial_remaining);
  const trialTotal = numOrNull(b.trialTotal ?? b.trial_total ?? res?.trialTotal ?? res?.trial_total);
  const effectiveDate = String(res?.effectiveDate ?? res?.effective_date ?? "").trim();
  const dateFallbackNote = String(res?.dateFallbackNote ?? res?.date_fallback_note ?? "").trim();
  const cacheHit = Boolean(b.cacheHit ?? b.cache_hit ?? (billingMode === "paid_cache" || billingMode === "free_public_cache"));
  return {
    chargedCents,
    balanceCents,
    billingMode,
    freeReason,
    trialRemaining,
    trialTotal,
    effectiveDate,
    dateFallbackNote,
    cacheHit,
  };
}

export function isInsufficientCashError(err) {
  if (!err) return false;
  const code = String(err.code || err.data?.code || "").toLowerCase();
  if (code === "insufficient_cash") return true;
  const st = Number(err.status || 0);
  const msg = String(err.message || err.data?.error || "");
  if ((st === 400 || st === 402) && /insufficient_cash|余额不足/i.test(msg)) return true;
  return /insufficient_cash/i.test(msg);
}

/**
 * Low-pressure universal-wallet top-up modal/card (#915).
 * Uses showStackedModal whenever a parent modal is open so scroll and parent modal are preserved.
 */
export function openInsufficientCashModal({ openWallet, err = null, balanceCents = null, requiredCents = null, contextText = "" } = {}) {
  const errData = err?.data || null;
  const errBal = numOrNull(errData?.balanceCents ?? errData?.balance_cents);
  const errReq = numOrNull(errData?.requiredCents ?? errData?.required_cents ?? errData?.priceCents ?? errData?.price_cents);
  if (errData) {
    syncViralCloudStatusPatch({
      balanceCents: errBal,
      trialRemaining: numOrNull(errData.trialRemaining ?? errData.trial_remaining),
      trialTotal: numOrNull(errData.trialTotal ?? errData.trial_total),
    });
  }
  const effBal = errBal !== null ? errBal : (balanceCents !== null ? balanceCents : viralCloudStatusState.balanceCents);
  const effReq = errReq !== null ? errReq : requiredCents;
  let stackedDlg = null;
  const closeSelf = () => {
    if (stackedDlg) stackedDlg._closeSelf?.();
    else closeModal();
  };

  const detailParts = [];
  if (effBal !== null && Number.isFinite(Number(effBal))) {
    detailParts.push(`当前通用余额 ${fmtYuanCents(effBal)}`);
  }
  if (effReq !== null && Number(effReq) > 0) {
    detailParts.push(`本次定制查询约 ${fmtYuanCents(effReq)}`);
  }

  const body = el("div", { class: "vr-topup-card col", style: { gap: "12px" } },
    contextText ? el("p", { class: "muted", style: { margin: 0, fontSize: "12.5px", lineHeight: "1.6" } }, contextText) : null,
    el("div", { class: "vr-topup-highlight" },
      el("div", { class: "vr-topup-headline" }, "充 ¥5 通用余额：可查约 100 次爆款，也能用来画图，永不过期"),
      el("div", { class: "vr-topup-sub muted" },
        detailParts.length
          ? `${detailParts.join(" · ")} · 每日 5 榜限免与历史数据档案依然免费查看`
          : "单次定制查新仅需几分钱，24 小时内重复查看不扣费；每日 5 榜限免与历史档案永久免费。"
      )
    )
  );

  const cancelBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    onClick: () => closeSelf(),
  }, "暂不充值");

  const rechargeBtn = el("button", {
    type: "button",
    class: "btn btn-primary btn-sm",
    onClick: () => {
      closeSelf();
      openWalletRecharge(openWallet);
    },
  }, "去充 ¥5 通用余额 ↗");

  const hasOpenModal = Boolean(document.querySelector("#app-dialog[open], dialog.modal[open]"));
  if (hasOpenModal) {
    stackedDlg = showStackedModal("通用余额不足", body, [cancelBtn, rechargeBtn], {
      className: "modal-works-dir-migrate",
    });
  } else {
    showModal("通用余额不足", body, [cancelBtn, rechargeBtn], {
      className: "modal-works-dir-migrate",
    });
  }
}

const FIRST_USE_NOTICE_KEY = "hw_viral_first_use_notice_seen_v1";

function hasSeenFirstUseNotice() {
  try {
    return window.localStorage.getItem(FIRST_USE_NOTICE_KEY) === "1";
  } catch {
    return false;
  }
}

function dismissFirstUseNotice() {
  try {
    window.localStorage.setItem(FIRST_USE_NOTICE_KEY, "1");
  } catch {}
}

function buildFirstUseNoticeEl(onDismiss) {
  if (hasSeenFirstUseNotice()) return null;
  const bar = el("div", { class: "vr-first-use-notice" },
    el("span", { class: "vr-first-use-text" },
      "定制云端查询会从通用余额自动扣除几分钱，24 小时内复用缓存不重复扣费，可在右上角余额胶囊随时设置每日上限。"
    ),
    el("button", {
      type: "button",
      class: "btn btn-sm btn-ghost",
      onClick: () => {
        dismissFirstUseNotice();
        bar.remove();
        if (typeof onDismiss === "function") onDismiss();
      },
    }, "知道了")
  );
  return bar;
}

// Shared reactive state for the single calm top-right status capsule (#915, #974)
const viralCloudStatusState = {
  loggedIn: false,
  loaded: false,
  balanceCents: null,
  trialRemaining: null,
  trialTotal: 0,
  dailyFreeCount: 5,
  todaySpendCents: 0,
  dailyBudgetCents: 500,
};
const viralCloudStatusListeners = new Set();

function emitViralCloudStatus() {
  for (const fn of viralCloudStatusListeners) {
    try { fn({ ...viralCloudStatusState }); } catch {}
  }
}

export function getViralCloudStatus() {
  return { ...viralCloudStatusState };
}

export function subscribeViralCloudStatus(fn) {
  if (typeof fn !== "function") return () => {};
  viralCloudStatusListeners.add(fn);
  try { fn({ ...viralCloudStatusState }); } catch {}
  return () => viralCloudStatusListeners.delete(fn);
}

export function syncViralCloudStatusPatch(patch = {}) {
  let changed = false;
  if (typeof patch.loggedIn === "boolean" && patch.loggedIn !== viralCloudStatusState.loggedIn) {
    viralCloudStatusState.loggedIn = patch.loggedIn;
    changed = true;
  }
  const bal = numOrNull(patch.balanceCents ?? patch.balance_cents);
  if (bal !== null && bal !== viralCloudStatusState.balanceCents) {
    viralCloudStatusState.balanceCents = bal;
    viralCloudStatusState.loggedIn = true;
    changed = true;
  }
  const tr = numOrNull(patch.trialRemaining ?? patch.trial_remaining);
  if (tr !== null && tr !== viralCloudStatusState.trialRemaining) {
    viralCloudStatusState.trialRemaining = tr;
    changed = true;
  }
  const tt = numOrNull(patch.trialTotal ?? patch.trial_total);
  if (tt !== null && tt >= 0 && tt !== viralCloudStatusState.trialTotal) {
    viralCloudStatusState.trialTotal = tt;
    changed = true;
  }
  const dfc = numOrNull(patch.dailyFreeCount);
  if (dfc !== null && dfc > 0 && dfc !== viralCloudStatusState.dailyFreeCount) {
    viralCloudStatusState.dailyFreeCount = dfc;
    changed = true;
  }
  const spent = numOrNull(patch.todaySpendCents);
  if (spent !== null && spent !== viralCloudStatusState.todaySpendCents) {
    viralCloudStatusState.todaySpendCents = Math.max(0, spent);
    changed = true;
  }
  const cap = numOrNull(patch.dailyBudgetCents);
  if (cap !== null && cap !== viralCloudStatusState.dailyBudgetCents) {
    viralCloudStatusState.dailyBudgetCents = Math.max(0, cap);
    changed = true;
  }
  const deltaSpent = Number(patch.addSpendCents || 0);
  if (deltaSpent > 0) {
    viralCloudStatusState.todaySpendCents = Math.max(0, Number(viralCloudStatusState.todaySpendCents || 0) + deltaSpent);
    changed = true;
  }
  if (changed) emitViralCloudStatus();
}

export function isWithinDailyCloudBudget(estCents = 0) {
  const cap = Number(viralCloudStatusState.dailyBudgetCents || 0);
  if (cap <= 0 || estCents <= 0) return true;
  const spent = Number(viralCloudStatusState.todaySpendCents || 0);
  return (spent + estCents) <= cap;
}

export async function refreshViralCloudStatus({ force = false } = {}) {
  const loggedInNow = isLoggedIn();
  viralCloudStatusState.loggedIn = loggedInNow;
  const tasks = [
    api("GET", "/api/viral/cloud/budget").catch(() => null),
    api("GET", force ? "/api/account/balance?refresh=1" : "/api/account/balance", null, { silentAuth: true }).catch(() => null),
    loggedInNow ? api("GET", "/api/viral/cloud/balance", null, { silentAuth: true, isPrefetch: true }).catch(() => null) : Promise.resolve(null),
  ];
  const [budgetRes, accBalRes, viralBalRes] = await Promise.all(tasks);
  if (budgetRes) {
    viralCloudStatusState.todaySpendCents = Number(budgetRes.todaySpendCents || 0);
    viralCloudStatusState.dailyBudgetCents = Number(budgetRes.dailyBudgetCents ?? 500);
  }
  if (accBalRes) {
    const eco = parseEconomy(accBalRes);
    viralCloudStatusState.loggedIn = Boolean(eco.loggedIn);
    if (eco.cashBalanceCents !== null) {
      viralCloudStatusState.balanceCents = eco.cashBalanceCents;
    } else if (eco.balanceCents !== null) {
      viralCloudStatusState.balanceCents = eco.balanceCents;
    }
    const vt = accBalRes?.economy?.viralTrial;
    if (vt && typeof vt === "object") {
      const tr = numOrNull(vt.trialRemaining ?? vt.trial_remaining ?? vt.remaining);
      const tt = numOrNull(vt.trialTotal ?? vt.trial_total ?? vt.total);
      if (tr !== null) viralCloudStatusState.trialRemaining = tr;
      if (tt !== null && tt >= 0) viralCloudStatusState.trialTotal = tt;
    }
  }
  if (viralBalRes && typeof viralBalRes === "object") {
    const vb = numOrNull(viralBalRes.balanceCents ?? viralBalRes.balance_cents);
    if (vb !== null) viralCloudStatusState.balanceCents = vb;
    const tr = numOrNull(viralBalRes.trialRemaining ?? viralBalRes.trial_remaining);
    if (tr !== null) viralCloudStatusState.trialRemaining = tr;
    const tt = numOrNull(viralBalRes.trialTotal ?? viralBalRes.trial_total);
    if (tt !== null && tt >= 0) viralCloudStatusState.trialTotal = tt;
  }
  viralCloudStatusState.loaded = true;
  emitViralCloudStatus();
  return getViralCloudStatus();
}

let activeQuotaPopoverCloser = null;

/**
 * Single calm top-right status capsule + expandable popover in #viral header (#915, #974).
 * Consolidates balance, daily 5 free ranks status, optional promo trial count, daily budget cap,
 * auto-unlock toggle, recent billing history, and recharge link into ONE quiet control.
 */
export function createViralStatusCapsule({ openWallet, openBillingHistory, onAutoUnlockChange } = {}) {
  const wrap = el("div", { class: "vr-quota-wrap" });
  const btn = el("button", {
    type: "button",
    class: "vr-quota-capsule",
    title: "查看云端额度、每日 5 榜限免、日预算护栏与使用明细",
    "aria-haspopup": "dialog",
    "aria-expanded": "false",
  });
  const pop = el("div", {
    class: "vr-quota-popover",
    role: "dialog",
    "aria-label": "云端额度与预算设置",
    hidden: true,
  });

  let open = false;
  let savingBudget = false;

  const onDocPointer = (ev) => {
    if (!wrap.isConnected) {
      closePop();
      return;
    }
    if (!wrap.contains(ev.target) && !pop.contains(ev.target)) {
      closePop();
    }
  };
  const onDocKey = (ev) => {
    if (ev.key === "Escape") closePop();
  };
  const onWinResize = () => {
    if (open) positionPop();
  };

  function positionPop() {
    const rect = btn.getBoundingClientRect();
    const vw = window.innerWidth || document.documentElement.clientWidth || 1080;
    const vh = window.innerHeight || document.documentElement.clientHeight || 760;
    const pw = Math.min(312, vw - 16);
    pop.style.width = `${pw}px`;
    const ph = pop.offsetHeight || 290;
    let left = rect.right - pw;
    left = Math.max(8, Math.min(vw - pw - 8, left));
    let top = rect.bottom + 8;
    if (top + ph > vh - 10 && rect.top - ph - 8 > 8) {
      top = rect.top - ph - 8;
    }
    pop.style.left = `${Math.round(left)}px`;
    pop.style.top = `${Math.round(top)}px`;
  }

  function closePop() {
    if (!open) return;
    open = false;
    pop.hidden = true;
    if (pop.parentNode) pop.parentNode.removeChild(pop);
    wrap.classList.remove("is-open");
    btn.setAttribute("aria-expanded", "false");
    document.removeEventListener("pointerdown", onDocPointer, true);
    document.removeEventListener("keydown", onDocKey, true);
    window.removeEventListener("resize", onWinResize);
    if (activeQuotaPopoverCloser === closePop) activeQuotaPopoverCloser = null;
  }

  function openPop() {
    if (open) return;
    if (activeQuotaPopoverCloser && activeQuotaPopoverCloser !== closePop) {
      activeQuotaPopoverCloser();
    }
    open = true;
    activeQuotaPopoverCloser = closePop;
    renderPopover();
    pop.hidden = false;
    document.body.appendChild(pop);
    positionPop();
    wrap.classList.add("is-open");
    btn.setAttribute("aria-expanded", "true");
    document.addEventListener("pointerdown", onDocPointer, true);
    document.addEventListener("keydown", onDocKey, true);
    window.addEventListener("resize", onWinResize);
    void refreshViralCloudStatus();
  }

  function renderCapsuleBtn(st) {
    clear(btn);
    if (!st.loggedIn) {
      btn.classList.remove("is-warn");
      btn.append(el("span", { class: "vr-quota-capsule-lbl" }, "登录云端额度"));
      return;
    }
    const cap = Number(st.dailyBudgetCents || 0);
    const spent = Number(st.todaySpendCents || 0);
    const warn = cap > 0 && spent >= cap * 0.8;
    btn.classList.toggle("is-warn", warn);

    const freeCount = Math.max(1, Number(st.dailyFreeCount || 5));
    const hasActiveTrial = Number(st.trialTotal || 0) > 0 && st.trialRemaining !== null && st.trialRemaining > 0;
    btn.title = hasActiveTrial
      ? "查看云端额度、活动体验次数、日预算护栏与使用明细"
      : `查看云端额度、每日 ${freeCount} 榜限免、日预算护栏与使用明细`;

    const parts = [];
    if (hasActiveTrial) {
      parts.push(`体验剩余 ${st.trialRemaining} 次`);
    } else {
      parts.push(`每日 ${freeCount} 榜限免`);
    }
    if (st.balanceCents !== null) {
      parts.push(`余额 ${fmtYuanCents(st.balanceCents)}`);
    } else if (!parts.length) {
      parts.push("云端额度");
    }
    btn.append(
      el("span", { class: "vr-quota-dot" + (warn ? " is-warn" : ""), "aria-hidden": "true" }),
      el("span", { class: "vr-quota-capsule-lbl" }, parts.join(" · "))
    );
  }

  function renderPopover() {
    const st = getViralCloudStatus();
    clear(pop);

    if (!st.loggedIn) {
      const freeCount = Math.max(1, Number(st.dailyFreeCount || 5));
      pop.append(
        el("div", { class: "vr-quota-sec col", style: { gap: "8px" } },
          el("strong", { style: { fontSize: "13.5px" } }, "登录解锁云端爆款数据"),
          el("p", { class: "muted", style: { margin: 0, fontSize: "12px", lineHeight: "1.6" } },
            `登录后可免费看每日 ${freeCount} 榜限免完整榜单，历史记录 180 天随身同步，细分领域按次仅需几分钱。`
          ),
          el("button", {
            type: "button",
            class: "btn btn-primary btn-sm",
            onClick: async () => {
              closePop();
              const ok = await openAuthPromptModal({ mode: "feature", featureName: "云端爆款数据", allowByok: false });
              if (ok) void refreshViralCloudStatus({ force: true });
            },
          }, "去登录")
        )
      );
      return;
    }

    const balCents = st.balanceCents ?? 0;
    const approxQueries = Math.floor(balCents / 4);
    const cap = Number(st.dailyBudgetCents || 0);
    const spent = Number(st.todaySpendCents || 0);
    const autoOn = readViralAutoUnlock();

    const saveBudgetCents = async (nextCents) => {
      if (savingBudget) return;
      savingBudget = true;
      try {
        const res = await api("PUT", "/api/viral/cloud/budget", { dailyBudgetCents: nextCents });
        syncViralCloudStatusPatch({
          todaySpendCents: res?.todaySpendCents ?? spent,
          dailyBudgetCents: res?.dailyBudgetCents ?? nextCents,
        });
        inkFeedback(nextCents > 0 ? `日上限已设为 ${fmtYuanCents(nextCents)}` : "日上限已设为不限", { tone: "seal" });
      } catch (err) {
        toast(err?.message || "保存预算失败");
      } finally {
        savingBudget = false;
        if (open) renderPopover();
      }
    };

    const budgetPresets = [
      { label: "¥2", cents: 200 },
      { label: "¥5", cents: 500 },
      { label: "¥10", cents: 1000 },
      { label: "不限", cents: 0 },
    ];

    pop.append(
      el("div", { class: "vr-quota-sec col", style: { gap: "6px" } },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "baseline", gap: "8px" } },
          el("span", { class: "muted", style: { fontSize: "12px" } }, "通用余额"),
          el("strong", { style: { fontSize: "18px", fontVariantNumeric: "tabular-nums" } },
            st.balanceCents !== null ? fmtYuanCents(st.balanceCents) : "—"
          )
        ),
        el("div", { class: "muted", style: { fontSize: "11.5px", lineHeight: "1.5" } },
          approxQueries > 0
            ? `约可查 ${approxQueries}+ 次定制爆款 · 与画图共用，永不过期`
            : `每日 ${Math.max(1, Number(st.dailyFreeCount || 5))} 榜限免与 180 天档案免费查看；细分查新约 ¥0.02–¥0.04/次`
        ),
        (Number(st.trialTotal || 0) > 0 && st.trialRemaining !== null && st.trialRemaining > 0)
          ? el("div", { class: "vr-quota-trial-row" },
              el("span", null, `活动体验剩余 ${st.trialRemaining} / ${st.trialTotal} 次`),
              el("span", { class: "muted", style: { fontSize: "11px" } }, "手动确认后使用")
            )
          : el("div", { class: "vr-quota-trial-row" },
              el("span", null, `每日 ${Math.max(1, Number(st.dailyFreeCount || 5))} 榜限免`),
              el("span", { class: "muted", style: { fontSize: "11px" } }, "全站精选完整日榜")
            )
      ),
      el("div", { class: "vr-quota-sep" }),
      el("div", { class: "vr-quota-sec col", style: { gap: "6px" } },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px" } },
          el("span", { style: { fontSize: "12px", fontWeight: "600" } }, "每日预算护栏"),
          el("span", { class: "muted", style: { fontSize: "11.5px", fontVariantNumeric: "tabular-nums" } },
            `今日已用 ${fmtYuanCents(spent)}` + (cap > 0 ? ` / ${fmtYuanCents(cap)}` : " · 不限")
          )
        ),
        el("div", { class: "row", style: { gap: "5px", flexWrap: "wrap" } },
          ...budgetPresets.map((p) => el("button", {
            type: "button",
            class: "vr-sample-chip" + (cap === p.cents ? " is-active" : ""),
            disabled: savingBudget,
            onClick: () => void saveBudgetCents(p.cents),
          }, p.label))
        )
      ),
      el("div", { class: "vr-quota-sep" }),
      el("div", { class: "vr-quota-sec" },
        el("label", { class: "vr-quota-toggle" },
          el("input", {
            type: "checkbox",
            checked: autoOn,
            onChange: (e) => {
              const next = Boolean(e.currentTarget.checked);
              writeViralAutoUnlock(next);
              pulseAnchor(null, next ? "ink" : "muted");
              if (typeof onAutoUnlockChange === "function") onAutoUnlockChange(next);
            },
          }),
          el("span", null, "小额查询（< ¥0.10）直接打开，免反复弹窗")
        )
      ),
      el("div", { class: "vr-quota-sep" }),
      el("div", { class: "vr-quota-foot row", style: { justifyContent: "space-between", gap: "8px" } },
        el("button", {
          type: "button",
          class: "btn btn-sm btn-ghost",
          onClick: () => {
            closePop();
            if (typeof openBillingHistory === "function") openBillingHistory();
            else openCloudBillingHistoryModal();
          },
        }, "使用明细"),
        el("button", {
          type: "button",
          class: "btn btn-primary btn-sm",
          onClick: () => {
            closePop();
            openWalletRecharge(openWallet);
          },
        }, "去充值 ↗")
      )
    );
  }

  btn.addEventListener("click", (ev) => {
    ev.stopPropagation();
    if (open) closePop();
    else openPop();
  });

  const unsubscribe = subscribeViralCloudStatus((st) => {
    if (!wrap.isConnected) {
      closePop();
      return;
    }
    renderCapsuleBtn(st);
    if (open) renderPopover();
  });

  renderCapsuleBtn(getViralCloudStatus());
  wrap.append(btn);
  return {
    el: wrap,
    close: closePop,
    destroy: () => {
      closePop();
      unsubscribe();
    },
  };
}

export const CLOUD_PLATFORM_LABELS = {
  wechat_article: "公众号",
  wechat_channels: "视频号",
  xiaohongshu: "小红书",
  douyin: "抖音",
  weibo: "微博",
  bilibili: "B站",
  zhihu: "知乎",
  toutiao: "头条",
  baidu: "百度",
  kuaishou: "快手",
  hotspot: "热搜",
  hot: "热搜",
  multi: "全网热点",
};

export const ARCHIVE_ACTION_LABELS = {
  "rank.wechat_10w": "公众号 10W+ 爆文榜",
  "rank.wechat_lowfan": "公众号低粉爆文榜",
  "rank.wechat_surge": "公众号飙升榜",
  "rank.wechat_original": "公众号原创爆款榜",
  "rank.wechat_dark_horse": "公众号头条增长黑马",
  "rank.wechat_read_surge": "公众号阅读增长榜",
  "rank.wechat_power": "公众号综合实力榜",
  "rank.xhs_hot": "小红书热门笔记榜",
  "rank.xhs_lowfan": "小红书低粉爆款榜",
  "rank.xhs_surge": "小红书飙升榜",
  "rank.xhs_daily": "小红书每日爆款榜",
  "rank.xhs_7d": "小红书七日爆款榜",
  "rank.xhs_dark_horse": "小红书黑马爆文榜",
  "rank.xhs_topic": "小红书热点话题榜",
  "rank.douyin_hot": "抖音热门视频榜",
  "rank.douyin_hot_works": "抖音每日热门作品榜",
  "rank.douyin_surge": "抖音每日飙升榜",
  "rank.douyin_7d_surge": "抖音七日点赞飙升榜",
  "rank.douyin_lowfan": "抖音低粉爆款榜",
  "rank.channels_hot": "视频号热门榜",
  "rank.hotspot": "全网热搜榜",
  "wechat.search_works": "公众号找选题",
  "wechat.search_account": "公众号搜号",
  "wechat.search_accounts": "公众号搜号",
  "xhs.search_works": "小红书找选题",
  "xhs.viral_insight": "小红书爆款洞察",
  "douyin.search_works": "抖音找选题",
  "channels.search_works": "视频号找选题",
  "channels.search_account": "视频号搜号",
  "channels.search_accounts": "视频号搜号",
};

export function fmtYuanCents(cents) {
  return `¥${(Number(cents || 0) / 100).toFixed(2)}`;
}

let activeViralMoreMenuCloser = null;

/**
 * Compact WebKit-15-safe overflow action menu used across Viral headers and cards (#885)
 * to avoid crowding toolbars and cards with secondary buttons.
 */
export function createViralMoreMenu({
  label = "⋯",
  title = "更多操作",
  btnClass = "btn btn-sm",
  warnDot = false,
  align = "right",
  items = [],
} = {}) {
  const validItems = (items || []).filter(Boolean);
  if (!validItems.length) return null;

  const wrap = el("div", { class: "vr-more-wrap" });
  const pop = el("div", {
    class: "vr-more-popover" + (align === "left" ? " is-left" : ""),
    role: "menu",
    hidden: true,
  });
  const btn = el("button", {
    type: "button",
    class: `${btnClass} vr-more-trigger`,
    title,
    "aria-haspopup": "menu",
    "aria-expanded": "false",
  },
    label,
    warnDot ? el("span", { class: "vr-more-dot", "aria-hidden": "true" }) : null
  );

  let open = false;
  const onDocPointer = (ev) => {
    if (!wrap.isConnected) {
      closeMenu();
      return;
    }
    if (!wrap.contains(ev.target) && !pop.contains(ev.target)) {
      closeMenu();
    }
  };
  const onDocKey = (ev) => {
    if (ev.key === "Escape") closeMenu();
  };
  const onScrollOrResize = () => {
    if (open) closeMenu();
  };

  function positionPopover() {
    const rect = btn.getBoundingClientRect();
    const vw = window.innerWidth || document.documentElement.clientWidth || 1080;
    const vh = window.innerHeight || document.documentElement.clientHeight || 760;
    const popRect = pop.getBoundingClientRect();
    const pw = popRect.width || 240;
    const ph = popRect.height || 180;
    let left = align === "left" ? rect.left : rect.right - pw;
    left = Math.max(8, Math.min(vw - pw - 8, left));
    let top = rect.bottom + 6;
    if (top + ph > vh - 10 && rect.top - ph - 6 > 8) {
      top = rect.top - ph - 6;
    }
    pop.style.left = `${Math.round(left)}px`;
    pop.style.top = `${Math.round(top)}px`;
  }

  function closeMenu() {
    if (!open) return;
    open = false;
    pop.hidden = true;
    if (pop.parentNode) pop.parentNode.removeChild(pop);
    wrap.classList.remove("is-open");
    btn.setAttribute("aria-expanded", "false");
    document.removeEventListener("pointerdown", onDocPointer, true);
    document.removeEventListener("keydown", onDocKey, true);
    window.removeEventListener("scroll", onScrollOrResize, true);
    window.removeEventListener("resize", onScrollOrResize);
    if (activeViralMoreMenuCloser === closeMenu) {
      activeViralMoreMenuCloser = null;
    }
  }

  function openMenu() {
    if (open) return;
    if (activeViralMoreMenuCloser && activeViralMoreMenuCloser !== closeMenu) {
      activeViralMoreMenuCloser();
    }
    open = true;
    activeViralMoreMenuCloser = closeMenu;
    pop.hidden = false;
    document.body.appendChild(pop);
    positionPopover();
    wrap.classList.add("is-open");
    btn.setAttribute("aria-expanded", "true");
    document.addEventListener("pointerdown", onDocPointer, true);
    document.addEventListener("keydown", onDocKey, true);
    window.addEventListener("scroll", onScrollOrResize, true);
    window.addEventListener("resize", onScrollOrResize);
  }

  btn.addEventListener("click", (ev) => {
    ev.stopPropagation();
    if (open) closeMenu();
    else openMenu();
  });

  for (const entry of validItems) {
    if (entry.divider) {
      pop.append(el("div", { class: "vr-more-sep", role: "separator" }));
      continue;
    }
    pop.append(
      el("button", {
        type: "button",
        role: "menuitem",
        class: "vr-more-item" + (entry.danger ? " is-danger" : ""),
        disabled: Boolean(entry.disabled),
        title: entry.title || undefined,
        onClick: (ev) => {
          ev.stopPropagation();
          closeMenu();
          if (typeof entry.onClick === "function") {
            void entry.onClick(ev);
          }
        },
      },
        el("div", { class: "vr-more-item-main" },
          el("span", { class: "vr-more-item-label" }, entry.label || ""),
          entry.badge ? el("span", { class: "vr-more-item-badge" + (entry.badgeWarn ? " is-warn" : "") }, entry.badge) : null
        ),
        entry.sub ? el("span", { class: "vr-more-item-sub" }, entry.sub) : null
      )
    );
  }

  wrap.append(btn);
  return wrap;
}

/**
 * Open unified native desktop billing history modal for Viral Data Relay (#540 / #867),
 * linked directly to the Web Wallet's unified `/?view=wallet&tab=viral-usage` view.
 */
export function openCloudBillingHistoryModal({ siteBase = "https://handraw-style.com", initialCategory = "all", onOpenInArchive = null, onSendToTopicEditor = null, onOpenRankItem = null, onSavedToVault = null } = {}) {
  let page = 1;
  let statusFilter = "all";
  let categoryFilter = initialCategory || "all";
  let dateFilter = "";
  let loading = true;
  let error = "";
  let data = null;

  const fmtLocalDay = (d) => {
    const pad = (n) => String(n).padStart(2, "0");
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
  };
  const todayObj = new Date();
  const minDateObj = new Date(todayObj.getTime() - 180 * 86400 * 1000);
  const maxDateStr = fmtLocalDay(todayObj);
  const minDateStr = fmtLocalDay(minDateObj);

  const openSnapshotReplayModal = (rowMeta) => {
    const wrap = el("div", { class: "col", style: { gap: "10px", maxHeight: "68vh", overflowY: "auto" } },
      el("div", { class: "muted", style: { fontSize: "12.5px", padding: "18px 0", textAlign: "center" } }, "正在读取归档的历史快照…")
    );
    let snapDlg = null;
    let snapData = null;
    const copyBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      disabled: true,
      onClick: async () => {
        if (!snapData) return;
        try {
          await navigator.clipboard.writeText(JSON.stringify(snapData.items || [], null, 2));
          inkFeedback("已复制快照 JSON", { icon: "copy" });
        } catch {
          toast("复制失败，请手动选中复制");
        }
      },
    }, "复制 JSON");
    const openInArchiveBtn = typeof onOpenInArchive === "function"
      ? el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          title: "切到「🗂 历史数据档案」使用完整文章/图文卡片流、低粉筛选与收藏功能",
          onClick: () => {
            snapDlg?._closeSelf?.();
            closeBillingModal();
            onOpenInArchive({
              requestId: rowMeta.id,
              cacheKey: snapData?.cacheKey || "",
              label: rowMeta.label || rowMeta.action || "",
            });
          },
        }, "🗂 在「历史档案」完整打开")
      : null;
    const footBar = el("div", { class: "row", style: { justifyContent: "space-between", width: "100%", gap: "8px", flexWrap: "wrap" } },
      el("div", { class: "row", style: { gap: "6px" } }, copyBtn, openInArchiveBtn),
      el("button", { type: "button", class: "btn btn-sm", onClick: () => snapDlg?._closeSelf?.() }, "关闭")
    );
    const bodyWrap = el("div", { class: "col", style: { gap: "10px" } }, wrap, footBar);
    snapDlg = showStackedModal(`🕘 历史快照 · ${rowMeta.label || rowMeta.action}`, bodyWrap, [], {
      hideFooter: true,
      className: "modal-cloud-billing",
    });
    api("GET", `/api/viral/cloud/history/${encodeURIComponent(rowMeta.id)}/snapshot`)
      .then((res) => {
        snapData = res;
        copyBtn.disabled = false;
        clear(wrap);
        const list = Array.isArray(res?.items) ? res.items : [];
        wrap.append(
          el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center", justifyContent: "space-between" } },
            el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } },
              el("span", { class: "vr-cloud-pill is-free" }, "✓ 历史快照回放"),
              el("span", { class: "vr-cloud-pill" }, `共 ${res?.itemCount ?? list.length} 条`),
              res?.fetchedAt ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, `抓取于 ${fmtTimeShort(res.fetchedAt)}`) : null
            ),
            (list.length > 0 && typeof onSendToTopicEditor === "function")
              ? el("button", {
                  type: "button",
                  class: "btn btn-sm btn-primary",
                  title: "把这批历史快照直接送进「选题主编」漏斗筛料",
                  onClick: () => {
                    const mapped = list.slice(0, 60).map((entry, idx) => ({
                      title: String(entry?.title || entry?.name || entry?.nickname || entry?.keyword || entry?.content || `条目 ${idx + 1}`).slice(0, 120),
                      summary: String(entry?.summary || entry?.desc || "").slice(0, 220),
                      authorName: String(entry?.authorName || entry?.author || entry?.accountName || entry?.nickname || "").trim(),
                      sourceUrl: String(entry?.url || entry?.link || entry?.articleUrl || entry?.noteUrl || entry?.shareUrl || "").trim(),
                      likes: Number(entry?.likeNum || entry?.likes || 0) || 0,
                      collects: Number(entry?.collectNum || entry?.collects || 0) || 0,
                      views: Number(entry?.readNum || entry?.viewNum || entry?.views || 0) || 0,
                    }));
                    snapDlg?._closeSelf?.();
                    closeBillingModal();
                    onSendToTopicEditor(mapped);
                  },
                }, `🎯 送主编筛料 (${Math.min(list.length, 60)})`)
              : null
          )
        );
        if (res?.paramsSummary) {
          wrap.append(el("div", { class: "muted", style: { fontSize: "12px" } }, `查询参数：${res.paramsSummary}`));
        }
        if (!list.length) {
          wrap.append(el("div", { class: "muted", style: { fontSize: "12.5px", padding: "12px 0" } }, "该次历史快照返回为空列表。"));
          return;
        }
        const snapSavedKeys = new Set();
        const normalizedSnapItems = list.slice(0, 100).map((entry, idx) => {
          const m = entry?.metrics && typeof entry.metrics === "object" ? entry.metrics : {};
          const title = String(entry?.title || entry?.name || entry?.nickname || entry?.keyword || entry?.content || `条目 ${idx + 1}`).slice(0, 140);
          const summary = String(entry?.summary || entry?.desc || entry?.content || "").trim();
          const authorName = String(entry?.authorName || entry?.author || entry?.accountName || entry?.nickname || "").trim();
          const sourceUrl = String(entry?.sourceUrl || entry?.url || entry?.link || entry?.articleUrl || entry?.noteUrl || entry?.shareUrl || "").trim();
          const coverUrl = String(entry?.coverUrl || entry?.cover || entry?.image || entry?.img || entry?.thumb || entry?.avatarUrl || entry?.authorAvatar || "").trim();
          const views = Number(m.views ?? entry?.readNum ?? entry?.viewNum ?? entry?.views ?? 0) || 0;
          const likes = Number(m.likes ?? entry?.likeNum ?? entry?.likes ?? 0) || 0;
          const collects = Number(m.collects ?? entry?.collectNum ?? entry?.collects ?? 0) || 0;
          const comments = Number(m.comments ?? entry?.commentNum ?? entry?.comments ?? 0) || 0;
          const shares = Number(m.shares ?? entry?.shareNum ?? entry?.shares ?? 0) || 0;
          const followers = Number(m.followers ?? entry?.fansNum ?? entry?.followers ?? 0) || 0;
          return {
            ...entry,
            id: entry?.id || `snap:${rowMeta.id}:${idx}`,
            rank: entry?.rank || (idx + 1),
            title,
            summary,
            authorName,
            sourceUrl,
            coverUrl,
            platform: entry?.platform || "",
            metrics: { views, likes, collects, comments, shares, followers },
          };
        });

        const openSnapItemPreview = (normItem, idx, syncSaveBtn) => {
          const saveKey = normItem.id;
          if (typeof onOpenRankItem === "function") {
            void onOpenRankItem(normItem, {
              items: normalizedSnapItems,
              index: idx,
              source: "archive",
              onItemSaved: () => {
                snapSavedKeys.add(saveKey);
                if (typeof syncSaveBtn === "function") syncSaveBtn();
              },
            });
            return;
          }
          const ext = resolveExternalPostLink(normItem);
          const m = normItem.metrics || {};
          const previewSaveBtn = el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            disabled: snapSavedKeys.has(saveKey),
            onClick: async () => {
              previewSaveBtn.disabled = true;
              previewSaveBtn.textContent = "收藏中…";
              try {
                const sv = await api("POST", "/api/viral/cloud/save-item", normItem);
                snapSavedKeys.add(saveKey);
                previewSaveBtn.textContent = "✓ 已收藏";
                if (typeof syncSaveBtn === "function") syncSaveBtn();
                inkFeedback("已收藏到爆款库", { icon: "heart", tone: "seal" });
                if (onSavedToVault) await onSavedToVault(sv?.item);
              } catch (err) {
                previewSaveBtn.disabled = false;
                previewSaveBtn.textContent = "★ 收藏";
                toast(err?.message || "收藏失败");
              }
            },
          }, snapSavedKeys.has(saveKey) ? "✓ 已收藏" : "★ 收藏到爆款库");

          const metricSummary = [
            m.views ? `阅读 ${fmtShortNum(m.views)}` : "",
            m.likes ? `赞 ${fmtShortNum(m.likes)}` : "",
            m.collects ? `藏 ${fmtShortNum(m.collects)}` : "",
            m.comments ? `评 ${fmtShortNum(m.comments)}` : "",
            m.shares ? `转 ${fmtShortNum(m.shares)}` : "",
            m.followers ? `粉 ${fmtShortNum(m.followers)}` : "",
          ].filter(Boolean).join(" · ");

          let detailDlg = null;
          const detailBody = el("div", { class: "col", style: { gap: "10px" } },
            normItem.coverUrl
              ? el("div", { class: "vr-cloud-split-cover-wrap" },
                  el("img", {
                    class: "vr-cloud-split-cover",
                    src: viralCoverImg(normItem.coverUrl),
                    alt: "",
                    "data-local-fallback": "1",
                  })
                )
              : null,
            el("strong", { style: { fontSize: "15px", lineHeight: "1.45" } }, normItem.title),
            dedupSummaryText(normItem.title, normItem.summary)
              ? el("p", { class: "muted", style: { margin: 0, fontSize: "13px", lineHeight: "1.6", whiteSpace: "pre-wrap" } }, dedupSummaryText(normItem.title, normItem.summary))
              : null,
            (normItem.authorName || metricSummary)
              ? el("div", { class: "muted", style: { fontSize: "12px" } }, [normItem.authorName ? `@${normItem.authorName}` : "", metricSummary].filter(Boolean).join(" · "))
              : null,
            el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap", justifyContent: "space-between", marginTop: "4px" } },
              el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
                previewSaveBtn,
                ext?.url ? el("button", { type: "button", class: "btn btn-sm", onClick: () => openURL(ext.url) }, ext.label || "打开原帖 ↗") : null
              ),
              el("button", { type: "button", class: "btn btn-sm", onClick: () => detailDlg?._closeSelf?.() }, "关闭")
            )
          );
          detailDlg = showStackedModal(`#${idx + 1} 快照条目预览`, detailBody, [], { hideFooter: true, className: "modal-works-dir-migrate" });
        };

        const rowsEl = el("div", { class: "vr-cloud-acc-list", style: { gap: "6px" } });
        normalizedSnapItems.forEach((normItem, idx) => {
          const m = normItem.metrics || {};
          const ext = resolveExternalPostLink(normItem);
          const saveKey = normItem.id;
          const metricParts = [
            m.views ? `阅读 ${fmtShortNum(m.views)}` : "",
            m.likes ? `赞 ${fmtShortNum(m.likes)}` : "",
            m.collects ? `藏 ${fmtShortNum(m.collects)}` : "",
            m.comments ? `评 ${fmtShortNum(m.comments)}` : "",
            m.shares ? `转 ${fmtShortNum(m.shares)}` : "",
            m.followers ? `粉 ${fmtShortNum(m.followers)}` : "",
          ].filter(Boolean).join(" · ");

          const thumbEl = normItem.coverUrl
            ? el("img", {
                class: "vr-snap-thumb",
                src: viralCoverImg(normItem.coverUrl, 520),
                alt: "",
                loading: "lazy",
                "data-local-fallback": "1",
                onError: (e) => e.currentTarget.replaceWith(el("span", { class: "vr-snap-thumb-fb" }, `#${idx + 1}`)),
              })
            : el("span", { class: "vr-snap-thumb-fb" }, `#${idx + 1}`);

          const saveBtn = el("button", {
            type: "button",
            class: "btn btn-sm btn-ghost",
            disabled: snapSavedKeys.has(saveKey),
            onClick: async (ev) => {
              ev.stopPropagation();
              saveBtn.disabled = true;
              saveBtn.textContent = "收藏中…";
              try {
                const sv = await api("POST", "/api/viral/cloud/save-item", normItem);
                snapSavedKeys.add(saveKey);
                saveBtn.textContent = "✓ 已收藏";
                inkFeedback("已收藏到爆款库", { icon: "heart", tone: "seal" });
                if (onSavedToVault) await onSavedToVault(sv?.item);
              } catch (err) {
                saveBtn.disabled = false;
                saveBtn.textContent = "★ 收藏";
                toast(err?.message || "收藏失败");
              }
            },
          }, snapSavedKeys.has(saveKey) ? "✓ 已收藏" : "★ 收藏");

          const syncSaveBtn = () => {
            saveBtn.disabled = true;
            saveBtn.textContent = "✓ 已收藏";
          };

          rowsEl.append(
            el("div", {
              class: "vr-snap-row",
              onClick: (ev) => {
                if (ev.target.closest("button, a")) return;
                openSnapItemPreview(normItem, idx, syncSaveBtn);
              },
            },
              thumbEl,
              el("div", { class: "col", style: { gap: "3px", minWidth: 0, flex: 1 } },
                el("strong", { style: { fontSize: "12.5px", lineHeight: "1.4" } }, `${idx + 1}. ${normItem.title}`),
                (normItem.authorName || metricParts)
                  ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, [normItem.authorName ? `@${normItem.authorName}` : "", metricParts].filter(Boolean).join(" · "))
                  : null
              ),
              el("div", { class: "row", style: { gap: "5px", flexShrink: 0, alignItems: "center" } },
                saveBtn,
                ext?.url
                  ? el("button", {
                      type: "button",
                      class: "btn btn-sm",
                      onClick: (ev) => {
                        ev.stopPropagation();
                        openURL(ext.url);
                      },
                    }, "原帖 ↗")
                  : null
              )
            )
          );
        });
        wrap.append(rowsEl);
        if (list.length > 100) {
          wrap.append(el("div", { class: "muted", style: { fontSize: "11.5px", textAlign: "center" } }, `仅预览前 100 条，共 ${list.length} 条（可点下方「复制 JSON」获取全部）`));
        }
      })
      .catch((err) => {
        clear(wrap);
        wrap.append(el("div", { class: "vr-cloud-err" }, err?.message || "读取历史快照失败"));
      });
  };

  const cleanBase = String(siteBase || "https://handraw-style.com").replace(/\/+$/, "");
  const webBillingUrl = `${cleanBase}/?view=wallet&tab=viral-usage`;

  const fmtMicrosYuan = (micros) => {
    const v = Number(micros || 0) / 1_000_000;
    if (v <= 0) return "¥0.00";
    const s = v.toFixed(4).replace(/0+$/, "");
    const [i, f = ""] = s.split(".");
    return `¥${i}.${f.padEnd(2, "0")}`;
  };

  let stackedDlg = null;
  const closeBillingModal = () => {
    if (stackedDlg) stackedDlg._closeSelf?.();
    else closeModal();
  };

  const shell = el("div", { class: "vr-billing-shell" });
  const foot = el("div", { class: "vr-add-foot row vr-billing-foot", style: { justifyContent: "space-between", width: "100%" } },
    el("button", { type: "button", class: "btn btn-sm", onClick: () => openURL(webBillingUrl) }, "在网页端查看完整账单与 AI 明细 ↗"),
    el("button", { type: "button", class: "btn btn-sm", onClick: () => closeBillingModal() }, "关闭")
  );

  async function load() {
    loading = true;
    error = "";
    paint();
    try {
      if (categoryFilter === "audio") {
        const sp = new URLSearchParams({
          page: String(page),
          pageSize: "30",
          status: statusFilter,
        });
        data = await api("GET", `/api/viral/audio/history?${sp.toString()}`);
      } else {
        const sp = new URLSearchParams({
          page: String(page),
          pageSize: "30",
          status: statusFilter,
          category: categoryFilter,
        });
        if (dateFilter) sp.set("date", dateFilter);
        data = await api("GET", `/api/viral/cloud/history?${sp.toString()}`);
      }
    } catch (err) {
      data = null;
      error = err?.message || (categoryFilter === "audio" ? "读取语音转写计费明细失败" : "读取爆款数据计费明细失败");
    } finally {
      loading = false;
      paint();
    }
  }

  function paint() {
    clear(shell);
    const isAudio = categoryFilter === "audio";
    const s = data?.summary;
    if (s) {
      if (isAudio) {
        shell.append(
          el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap", flexShrink: 0 } },
            el("span", { class: "vr-cloud-pill" }, `累计转写 ${s.totalCalls || 0} 次`),
            el("span", { class: "vr-cloud-pill" }, `总时长 ${Math.round(s.totalDurationSec || 0)} 秒`),
            el("span", { class: "vr-cloud-pill is-cache" }, `⚡ 缓存半价 ${s.cacheHitCalls || 0} 次`),
            el("span", { class: "vr-cloud-pill is-free" }, `✓ 免费复看 ${s.freeReplayCalls || 0} 次`),
            el("span", { class: "vr-cloud-pill" }, `实付 ${fmtMicrosYuan(s.totalChargedMicros)}`)
          )
        );
      } else {
        shell.append(
          el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap", flexShrink: 0 } },
            el("span", { class: "vr-cloud-pill" }, `累计查询 ${s.totalCalls} 次`),
            el("span", { class: "vr-cloud-pill is-cache" }, `⚡ 缓存半价 ${s.cacheHitCalls} 次`),
            el("span", { class: "vr-cloud-pill is-free" }, `✓ 免费复看 ${s.freeReplayCalls} 次`),
            el("span", { class: "vr-cloud-pill" }, `实付 ${fmtYuanCents(s.totalChargedCents)}`),
            s.savedCents > 0 ? el("span", { class: "vr-cloud-pill is-free" }, `累计省 ${fmtYuanCents(s.savedCents)}`) : null
          )
        );
      }
    }

    const stTabs = [
      ["all", "全部"],
      ["billed", "已扣费"],
      ["refunded", "已退回"],
    ];
    const catTabs = [
      ["all", "全部分类"],
      ["rank", "热门榜单"],
      ["monitor", "公众号/视频号"],
      ["audio", "🎙 语音转写"],
    ];

    shell.append(
      el("div", { class: "row", style: { justifyContent: "space-between", gap: "8px", flexWrap: "wrap", alignItems: "center", flexShrink: 0 } },
        el("div", { class: "vr-seg-tabs" },
          ...stTabs.map(([k, lbl]) => el("button", {
            type: "button",
            class: "vr-seg-tab" + (statusFilter === k ? " is-active" : ""),
            onClick: () => { if (statusFilter !== k) { statusFilter = k; page = 1; void load(); } },
          }, lbl))
        ),
        el("div", { class: "row", style: { gap: "4px", flexWrap: "wrap" } },
          ...catTabs.map(([k, lbl]) => el("button", {
            type: "button",
            class: "vr-sample-chip" + (categoryFilter === k ? " is-active" : ""),
            onClick: () => { if (categoryFilter !== k) { categoryFilter = k; page = 1; void load(); } },
          }, lbl))
        )
      )
    );

    if (!isAudio) {
      const availDates = Array.isArray(data?.availableDates) ? data.availableDates : [];
      const dateIn = el("input", {
        type: "date",
        class: "input input-sm",
        value: dateFilter,
        min: minDateStr,
        max: maxDateStr,
        "aria-label": "按天筛选历史记录（近180天）",
        style: { width: "138px", padding: "3px 6px", fontSize: "12px" },
        onChange: (e) => {
          dateFilter = String(e.currentTarget.value || "").trim();
          page = 1;
          void load();
        },
      });
      shell.append(
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center", flexShrink: 0 } },
          el("span", { class: "muted", style: { fontSize: "11.5px" } }, "按天查（近180天）："),
          dateIn,
          dateFilter
            ? el("button", { type: "button", class: "vr-sample-chip", onClick: () => { dateFilter = ""; page = 1; void load(); } }, "清除日期")
            : null,
          ...availDates.slice(0, 6).map((d) => el("button", {
            type: "button",
            class: "vr-sample-chip" + (dateFilter === d ? " is-active" : ""),
            onClick: () => { dateFilter = d; page = 1; void load(); },
          }, d.slice(5)))
        )
      );
    }

    if (error) {
      shell.append(el("div", { class: "vr-billing-state" }, el("div", { class: "vr-cloud-err" }, error)));
      return;
    }
    if (loading) {
      shell.append(el("div", { class: "vr-billing-state muted" }, "正在读取计费明细…"));
      return;
    }

    const items = Array.isArray(data?.items) ? data.items : [];
    if (!items.length) {
      shell.append(el("div", { class: "vr-billing-state muted" }, "暂无符合条件的爆款数据查询与计费记录"));
      return;
    }

    const listEl = el("div", { class: "vr-cloud-acc-list vr-billing-list" });
    for (const it of items) {
      const cls = it.billingMode === "free_replay"
        ? "is-free"
        : (it.billingMode === "cache_hit" ? "is-cache" : "is-miss");
      const isZero = isAudio ? Number(it.chargedMicros || 0) === 0 : Number(it.chargedCents || 0) === 0;
      const amtText = it.billingMode === "refunded"
        ? "¥0.00（已退回）"
        : (isZero ? "¥0.00（免费）" : (isAudio ? `-${fmtMicrosYuan(it.chargedMicros)}` : `-${fmtYuanCents(it.chargedCents)}`));
      const titleText = isAudio
        ? `${it.modelName || it.model || "豆包语音转文字"} · ${Math.max(1, Math.round(it.durationSec || 0))} 秒`
        : (it.label || it.action);
      const subText = isAudio
        ? [it.model, it.audioFormat ? it.audioFormat.toUpperCase() : "", fmtTimeShort(it.createdAt)].filter(Boolean).join(" · ")
        : [it.paramsSummary, fmtTimeShort(it.createdAt)].filter(Boolean).join(" · ");
      listEl.append(
        el("div", { class: "vr-cloud-acc-row", style: { alignItems: "flex-start", padding: "9px 12px" } },
          el("div", { class: "col", style: { gap: "3px", minWidth: 0, flex: 1 } },
            el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
              el("strong", { style: { fontSize: "13px" } }, titleText),
              el("span", { class: `vr-cloud-pill ${cls}`, style: { fontSize: "10.5px", padding: "1px 7px" } }, it.modeLabel || it.status)
            ),
            el("span", { class: "muted", style: { fontSize: "11.5px" } }, subText)
          ),
          el("div", { class: "col", style: { alignItems: "flex-end", gap: "4px", flexShrink: 0 } },
            el("strong", {
              style: {
                fontSize: "13px",
                whiteSpace: "nowrap",
                color: isZero ? "#176037" : "var(--ink)",
              },
            }, amtText),
            (!isAudio && it.hasSnapshot)
              ? el("button", {
                  type: "button",
                  class: "btn btn-sm",
                  style: { fontSize: "11px", padding: "2px 8px" },
                  title: "回放本次历史快照",
                  onClick: () => openSnapshotReplayModal(it),
                }, it.itemCount > 0 ? `查看快照 (${it.itemCount})` : "查看快照")
              : null
          )
        )
      );
    }
    shell.append(listEl);

    if (data && data.totalPages > 1) {
      shell.append(
        el("div", { class: "row", style: { justifyContent: "center", alignItems: "center", gap: "10px", flexShrink: 0 } },
          el("button", { type: "button", class: "btn btn-sm", disabled: page <= 1, onClick: () => { page = Math.max(1, page - 1); void load(); } }, "上一页"),
          el("span", { class: "muted", style: { fontSize: "12px" } }, `第 ${data.page} / ${data.totalPages} 页（共 ${data.total} 条）`),
          el("button", { type: "button", class: "btn btn-sm", disabled: page >= data.totalPages, onClick: () => { page = Math.min(data.totalPages, page + 1); void load(); } }, "下一页")
        )
      );
    }
  }

  const hasOpenModal = Boolean(document.querySelector("#app-dialog[open], dialog.modal[open]"));
  const billingWrap = el("div", { class: "vr-billing-wrap" }, shell, foot);
  const billingOpts = {
    hideFooter: true,
    className: "modal-cloud-billing",
  };
  if (hasOpenModal) {
    stackedDlg = showStackedModal("云端使用明细", billingWrap, [], billingOpts);
  } else {
    showModal("云端使用明细", billingWrap, [], billingOpts);
  }
  void load();
}

/**
 * On-demand cloud detail fetch (wechat.work_detail / channels.work_detail) with tiered friction (#915).
 * Free or < ¥0.10 single actions within daily budget execute directly; >= ¥0.20 or over-budget confirms.
 */
export async function triggerCloudPostDetailWithConfirm(target, { onUpdated, onStageChange, openWallet, isVideoDownload = false, isVaultItem = false } = {}) {
  if (!target?.id) return;
  const reqKey = isVaultItem ? { itemId: target.id } : { postId: target.id };
  const emitStage = (s) => {
    try { onStageChange?.(s); } catch {}
  };
  if (isVideoDownload) {
    emitStage({ stage: "quoting", step: 0, pct: 18, label: "正在准备云端解析…" });
  }
  let qRes;
  try {
    qRes = await api("POST", "/api/viral/cloud/post-detail", { ...reqKey, quoteOnly: true });
  } catch (err) {
    emitStage({ stage: "idle" });
    if (isInsufficientCashError(err)) {
      openInsufficientCashModal({ openWallet, err });
      return;
    }
    toast(err?.message || "获取云端详情失败");
    return;
  }
  const q = normalizeCloudQuoteItem(qRes?.items?.[0], qRes);
  if (q) {
    syncViralCloudStatusPatch({
      balanceCents: q.balanceCents,
      trialRemaining: q.trialRemaining,
      trialTotal: q.trialTotal,
    });
  }
  if (!qRes?.enabled || !q?.enabled) {
    emitStage({ stage: "idle" });
    toast("云端详情服务暂未开启");
    return;
  }
  if (q.isTrial) {
    emitStage({ stage: "idle" });
    const remTxt = q.trialRemaining !== null ? `（当前剩余 ${q.trialRemaining} 次）` : "";
    const ok = await confirmModal({
      title: isVideoDownload ? "确认使用体验额度解析视频" : "确认使用体验额度获取详情",
      message: `本次操作将消耗 1 次活动体验额度${remTxt}，24 小时内重复查看不重复消耗。`,
      tone: "billing",
      confirmText: "确认使用 1 次体验",
    });
    if (!ok) {
      return;
    }
  } else if (!q.isFree) {
    if (!q.affordable) {
      emitStage({ stage: "idle" });
      openInsufficientCashModal({
        openWallet,
        balanceCents: q.balanceCents,
        requiredCents: q.priceCents,
      });
      return;
    }
    const overBudget = !isWithinDailyCloudBudget(q.priceCents);
    const needConfirm = q.priceCents >= 20 || overBudget;
    if (needConfirm) {
      emitStage({ stage: "idle" });
      const modeLabel = q.cacheHit ? "24h 缓存半价" : "实时拉取";
      const ok = await confirmModal({
        title: isVideoDownload ? "云端解析无水印视频" : "云端获取作品详情",
        message: overBudget
          ? "本次操作将超出今日云端预算上限，确认继续吗？"
          : (isVideoDownload
              ? "提取该视频号的高清无水印原视频，保存后可在电脑离线播放并手动截帧做同款。"
              : "获取该作品的完整详情与最新互动数据。"),
        tone: "billing",
        rows: [
          { label: "本次预计", value: `${fmtYuanCents(q.priceCents)}（${modeLabel}）`, accent: true },
          q.balanceCents !== null ? { label: "当前余额", value: fmtYuanCents(q.balanceCents) } : null,
          { label: "费用保障", value: "24 小时内重复查看不扣费 · 失败自动退回" },
        ].filter(Boolean),
        confirmText: `确认继续 (${fmtYuanCents(q.priceCents)})`,
      });
      if (!ok) {
        return;
      }
    }
  }
  let stageTimer1 = null;
  let stageTimer2 = null;
  if (isVideoDownload) {
    emitStage({ stage: "parsing", step: 1, pct: 46, label: "正在连接解析通道，提取高清无水印视频流…" });
    stageTimer1 = setTimeout(() => {
      emitStage({ stage: "parsing", step: 1, pct: 68, label: "正在去除平台水印并准备高清视频…" });
    }, 1700);
    stageTimer2 = setTimeout(() => {
      emitStage({ stage: "parsing", step: 1, pct: 86, label: "即将就绪，正在保存到电脑并载入播放器…" });
    }, 3600);
  }
  try {
    const res = await api("POST", "/api/viral/cloud/post-detail", reqKey);
    clearTimeout(stageTimer1);
    clearTimeout(stageTimer2);
    const meta = normalizeCloudQueryMeta(res);
    syncViralCloudStatusPatch({
      balanceCents: meta.balanceCents,
      trialRemaining: meta.trialRemaining,
      trialTotal: meta.trialTotal,
      addSpendCents: meta.chargedCents,
    });
    const updatedObj = res?.item || res?.post;
    if (isVideoDownload && (updatedObj?.videoUrl || updatedObj?.videoPath)) {
      emitStage({
        stage: "done",
        step: 2,
        pct: 100,
        label: res?.videoCaching ? "提取完成！正在载入播放器并保存到电脑…" : "提取完成！正在载入高清播放器…",
        videoCaching: Boolean(res?.videoCaching),
      });
      await new Promise((r) => setTimeout(r, 380));
    }
    if (updatedObj) {
      Object.assign(target, updatedObj);
      if (onUpdated) onUpdated(updatedObj, res);
    }
    const charged = meta.chargedCents;
    if (isVideoDownload && (updatedObj?.videoUrl || updatedObj?.videoPath)) {
      const cacheNote = res?.videoCaching ? "，正在后台保存到本机" : (updatedObj?.videoPath ? "（本机已缓存）" : "");
      toast(charged >= 10 ? `✓ 已提取无水印视频（${fmtYuanCents(charged)}）${cacheNote}` : `✓ 已提取无水印视频${cacheNote}`);
    } else {
      toast(charged >= 10 ? `✓ 已获取云端详情（${fmtYuanCents(charged)}）` : "✓ 已获取云端详情");
    }
  } catch (err) {
    clearTimeout(stageTimer1);
    clearTimeout(stageTimer2);
    emitStage({ stage: "idle" });
    if (isInsufficientCashError(err)) {
      openInsufficientCashModal({ openWallet, err });
      return;
    }
    toast(err?.message || "获取云端详情失败");
  }
}

export function fmtShortNum(n) {
  const v = Number(n || 0);
  if (!v) return "";
  if (v >= 100000000) return `${(v / 100000000).toFixed(1)}亿`;
  if (v >= 10000) return `${(v / 10000).toFixed(1)}万`;
  return String(v);
}

function fmtCooldown(sec) {
  const s = Number(sec || 0);
  if (s <= 0) return "";
  const m = Math.ceil(s / 60);
  if (m >= 60) return `${Math.floor(m / 60)}h ${m % 60}m`;
  return `${m} 分钟`;
}

export function fmtTimeShort(iso) {
  if (!iso) return "";
  try {
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return String(iso).slice(0, 16).replace("T", " ");
    return d.toLocaleString("zh-CN", { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit" });
  } catch {
    return String(iso).slice(0, 16);
  }
}

export function fmtRelativeAgo(iso) {
  if (!iso) return "";
  const ms = Date.parse(iso);
  if (!Number.isFinite(ms)) return "";
  const diffSec = Math.max(0, Math.floor((Date.now() - ms) / 1000));
  if (diffSec < 60) return "刚刚";
  const mins = Math.floor(diffSec / 60);
  if (mins < 60) return `${mins} 分钟前`;
  const hrs = Math.floor(mins / 60);
  if (hrs < 24) return `${hrs} 小时前`;
  const days = Math.floor(hrs / 24);
  return `${days} 天前`;
}

function safeExternalHttpURL(raw) {
  const s = String(raw || "").trim();
  if (!s) return "";
  try {
    const u = new URL(s);
    if (u.protocol === "http:" || u.protocol === "https:") return u.href;
  } catch {}
  return "";
}

export function resolveExternalPostLink(item) {
  const safeUrl = safeExternalHttpURL(item?.sourceUrl);
  const plat = String(item?.platform || "").toLowerCase();
  const isXhs = plat === "xiaohongshu" || (safeUrl && /xiaohongshu\.com/i.test(safeUrl));
  if (isXhs) {
    const hasToken = Boolean(safeUrl && /[?&]xsec_token=[^&]+/i.test(safeUrl));
    if (!hasToken) {
      const title = String(item?.title || "").replace(/\s+/g, " ").trim().slice(0, 36);
      const author = String(item?.authorName || "").replace(/\s+/g, " ").trim().slice(0, 20);
      const q = [title, author].filter(Boolean).join(" ").trim();
      if (q) {
        return {
          url: `https://www.xiaohongshu.com/search_result?keyword=${encodeURIComponent(q)}&source=web_search_result_notes`,
          label: "搜原贴 ↗",
          title: "小红书官方限制直接跳转原帖，点击前往小红书站内按标题与作者搜索直达",
          isSearchFallback: true,
        };
      }
    }
  }
  if (!safeUrl) return null;
  return { url: safeUrl, label: "原文 ↗", title: safeUrl, isSearchFallback: false };
}

export function computeLowFanSignal(item) {
  const m = item?.metrics || {};
  const followers = Number(m.followers || 0);
  const likes = Number(m.likes || 0);
  const collects = Number(m.collects || 0);
  if (!Number.isFinite(followers) || followers <= 0) {
    return { hasFollowers: false, followers: 0, likes, collects, ratio: 0, isAmateur: false, isLowFan: false, badge: "" };
  }
  const ratio = likes / followers;
  const isAmateur = followers <= 3000 && (likes >= 100 || collects >= 80 || ratio >= 0.35);
  const isLowFan = followers <= 10000 && (likes >= 200 || collects >= 150 || ratio >= 0.25);
  let badge = "";
  if (isAmateur) {
    badge = ratio >= 0.2 ? `🌱 素人黑马 · ${ratio.toFixed(1)}x` : "🌱 素人黑马";
  } else if (isLowFan) {
    badge = ratio >= 0.2 ? `🔥 低粉爆款 · ${ratio.toFixed(1)}x` : "🔥 低粉爆款";
  } else if (followers <= 50000 && ratio >= 0.5) {
    badge = `⚡ 高赞粉比 ${ratio.toFixed(1)}x`;
  }
  return { hasFollowers: true, followers, likes, collects, ratio, isAmateur, isLowFan, badge };
}

export function viralItemFingerprintJS(it) {
  if (!it || typeof it !== "object") return "";
  const pick = (keys) => {
    for (const k of keys) {
      const v = it[k];
      if (v !== undefined && v !== null) {
        const s = String(v).trim();
        if (s) return s;
      }
    }
    return "";
  };
  const u = pick(["sourceUrl", "url", "articleUrl", "link"]);
  if (u) return "u:" + u.toLowerCase();
  const id = pick(["id", "workUuid", "noteId", "videoId", "awemeId"]);
  if (id) return "id:" + id.toLowerCase();
  const t = pick(["title"]);
  if (t) return "t:" + t.toLowerCase();
  return "";
}

export function markSavedKeyVariants(savedKeys, item, fallbackKey = "") {
  if (!savedKeys || typeof savedKeys.add !== "function") return;
  if (fallbackKey) savedKeys.add(String(fallbackKey));
  if (!item || typeof item !== "object") return;
  if (item.id) savedKeys.add(String(item.id));
  if (item.canonicalKey) savedKeys.add(String(item.canonicalKey).toLowerCase());
  const seenK = cloudSeenKey(item);
  if (seenK) savedKeys.add(seenK);
  const fp = viralItemFingerprintJS(item);
  if (fp) savedKeys.add(fp);
  const src = String(item.sourceUrl || item.url || "").trim().toLowerCase();
  if (src) savedKeys.add("u:" + src);
  const plat = String(item.platform || "").trim().toLowerCase();
  const title = String(item.title || "").trim().toLowerCase();
  if (title) savedKeys.add(`pt:${plat}:${title}`);
}

export function isItemInSavedKeys(item, fallbackKey, savedKeys) {
  if (!savedKeys || savedKeys.size === 0) return false;
  if (fallbackKey && savedKeys.has(String(fallbackKey))) return true;
  if (!item || typeof item !== "object") return false;
  if (item.id && savedKeys.has(String(item.id))) return true;
  if (item.canonicalKey && savedKeys.has(String(item.canonicalKey).toLowerCase())) return true;
  const seenK = cloudSeenKey(item);
  if (seenK && savedKeys.has(seenK)) return true;
  const fp = viralItemFingerprintJS(item);
  if (fp && savedKeys.has(fp)) return true;
  const src = String(item.sourceUrl || item.url || "").trim().toLowerCase();
  if (src && savedKeys.has("u:" + src)) return true;
  const plat = String(item.platform || "").trim().toLowerCase();
  const title = String(item.title || "").trim().toLowerCase();
  if (title && savedKeys.has(`pt:${plat}:${title}`)) return true;
  return false;
}

export async function hydrateVaultSavedKeys(savedKeys) {
  if (!savedKeys || typeof savedKeys.add !== "function") return 0;
  try {
    const res = await api("GET", "/api/viral?limit=500&offset=0");
    const items = Array.isArray(res?.items) ? res.items : [];
    for (const it of items) {
      markSavedKeyVariants(savedKeys, it, it?.id || "");
    }
    return items.length;
  } catch {
    return 0;
  }
}

function fmtArchiveRemainDays(fetchedAt) {
  const ms = Date.parse(fetchedAt || "");
  if (!Number.isFinite(ms)) return "";
  const elapsed = Math.max(0, Math.floor((Date.now() - ms) / 86400000));
  const left = Math.max(0, 180 - elapsed);
  return `保留期剩余 ${left} 天`;
}

export function fmtStorageBytes(bytes) {
  const b = Number(bytes || 0);
  if (!Number.isFinite(b) || b <= 0) return "0 KB";
  if (b < 1024 * 1024) return `${Math.max(1, Math.round(b / 1024))} KB`;
  return `${(b / (1024 * 1024)).toFixed(1)} MB`;
}

function downloadTextFile(filename, content, mime = "text/plain;charset=utf-8") {
  const blob = new Blob([content], { type: mime });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  setTimeout(() => {
    a.remove();
    URL.revokeObjectURL(url);
  }, 500);
}

export function exportArchiveItems(items, format, titleBase = "爆款数据档案") {
  const list = Array.isArray(items) ? items : [];
  if (!list.length) return toast("当前档案暂无可导出的条目");
  const safeName = String(titleBase || "爆款数据档案").replace(/[\\/:*?"<>|]+/g, "_").slice(0, 48);
  const day = new Date().toISOString().slice(0, 10);
  if (format === "titles") {
    const text = list.map((it, i) => `${i + 1}. ${String(it?.title || it?.authorName || "").trim()}`).filter(Boolean).join("\n");
    navigator.clipboard.writeText(text).then(
      () => inkFeedback(`已复制 ${list.length} 条标题`, { icon: "copy" }),
      () => toast("复制失败，请检查剪贴板权限")
    );
    return;
  }
  if (format === "md") {
    const lines = [
      `# ${titleBase}`,
      ``,
      `> 导出时间：${new Date().toLocaleString("zh-CN")} · 共 ${list.length} 条`,
      ``,
      `| # | 标题 | 作者 | 平台 | 播放/阅读 | 点赞 | 收藏 | 转发 | 粉丝 | 链接 |`,
      `| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |`,
    ];
    list.forEach((it, idx) => {
      const m = it?.metrics || {};
      const esc = (s) => String(s || "").replace(/\|/g, "\\|").replace(/\r?\n/g, " ").trim();
      const link = safeExternalHttpURL(it?.sourceUrl || "");
      lines.push(`| ${idx + 1} | ${esc(it?.title)} | ${esc(it?.authorName)} | ${esc(CLOUD_PLATFORM_LABELS[it?.platform] || it?.platform)} | ${m.views || 0} | ${m.likes || 0} | ${m.collects || 0} | ${m.shares || 0} | ${m.followers || 0} | ${link ? `[原文](${link})` : ""} |`);
    });
    downloadTextFile(`${safeName}_${day}.md`, lines.join("\n"), "text/markdown;charset=utf-8");
    inkFeedback(`已导出 Markdown`, { tone: "seal" });
    return;
  }
  if (format === "csv") {
    const csvEsc = (v) => `"${String(v ?? "").replace(/"/g, '""').replace(/\r?\n/g, " ")}"`;
    const rows = [["序号", "标题", "作者", "平台", "播放/阅读", "点赞", "收藏", "评论", "转发", "粉丝", "发布时间", "原文链接"].map(csvEsc).join(",")];
    list.forEach((it, idx) => {
      const m = it?.metrics || {};
      rows.push([
        idx + 1,
        it?.title || "",
        it?.authorName || "",
        CLOUD_PLATFORM_LABELS[it?.platform] || it?.platform || "",
        m.views || 0,
        m.likes || 0,
        m.collects || 0,
        m.comments || 0,
        m.shares || 0,
        m.followers || 0,
        it?.publishedAt || "",
        it?.sourceUrl || "",
      ].map(csvEsc).join(","));
    });
    downloadTextFile(`${safeName}_${day}.csv`, "\uFEFF" + rows.join("\n"), "text/csv;charset=utf-8");
    inkFeedback(`已导出 CSV`, { tone: "seal" });
  }
}

const CLOUD_VIEW_MODES = ["grid", "list", "split"];

export function normalizeViewMode(mode) {
  return CLOUD_VIEW_MODES.includes(mode) ? mode : "grid";
}

function isAbortError(err) {
  if (!err) return false;
  if (err.name === "AbortError") return true;
  return /aborted|abort/i.test(String(err.message || ""));
}

function normalizeMatchText(s) {
  return String(s || "")
    .toLowerCase()
    .replace(/[\s\u3000.,，。!！?？:：;；"'""''【】\[\]()（）#\-—_·•…|~`]+/g, "");
}

export function dedupSummaryText(title, summary) {
  const rawSummary = String(summary || "").trim();
  const ns = normalizeMatchText(rawSummary);
  if (!ns || ns.length <= 2) return "";
  const nt = normalizeMatchText(title);
  if (!nt) return rawSummary;
  if (ns === nt || nt.startsWith(ns)) return "";
  if (ns.startsWith(nt)) {
    let matched = 0;
    let cutPos = 0;
    while (cutPos < rawSummary.length && matched < nt.length) {
      const ch = rawSummary[cutPos];
      if (normalizeMatchText(ch)) matched++;
      cutPos++;
    }
    const rem = rawSummary
      .slice(cutPos)
      .replace(/^[\s\u3000.,，。!！?？:：;；"'""''\-—_·•…|~`]+/, "")
      .trim();
    if (normalizeMatchText(rem).length <= 2) return "";
    return rem;
  }
  return rawSummary;
}

function cardMediaRatioClass(item) {
  const plat = String(item?.platform || "").toLowerCase();
  if (plat === "wechat_article" || plat === "rss" || plat === "youtube" || plat === "bilibili") {
    return "is-ratio-wide";
  }
  if (plat === "xiaohongshu" || plat === "douyin" || plat === "wechat_channels") {
    return "is-ratio-portrait";
  }
  return "is-ratio-std";
}

function withRetryParam(url, attempt) {
  const sep = url.includes("?") ? "&" : "?";
  return `${url}${sep}_retry=${Date.now()}_${attempt}`;
}

const cloudRecycleObservers = new WeakMap();
const cloudSplitKeyListeners = new WeakMap();

function observeCloudImageRecycling(container) {
  if (!container || typeof IntersectionObserver === "undefined") return null;
  const prev = cloudRecycleObservers.get(container);
  if (prev) {
    prev.disconnect();
    cloudRecycleObservers.delete(container);
  }
  const scrollRoot = document.getElementById("main") || null;
  const io = new IntersectionObserver((entries) => {
    if (!container.isConnected) {
      io.disconnect();
      cloudRecycleObservers.delete(container);
      return;
    }
    for (const entry of entries) {
      const img = entry.target;
      const stored = img.dataset.src || "";
      if (!stored) continue;
      if (entry.isIntersecting) {
        if (img.getAttribute("src") !== stored) {
          img.src = stored;
        }
      } else if (img.dataset.sized === "1" && img.getAttribute("src")) {
        img.removeAttribute("src");
      }
    }
  }, { root: scrollRoot, rootMargin: "1400px 0px 1400px 0px" });
  container.querySelectorAll("img.vr-cloud-recycle-img").forEach((img) => io.observe(img));
  cloudRecycleObservers.set(container, io);
  return io;
}

const CLOUD_SEEN_STORAGE_KEY = "handraw_viral_cloud_seen_v1";
const CLOUD_SEEN_MAX_KEYS = 2000;
let cloudSeenCache = null;

function loadCloudSeenMap() {
  if (cloudSeenCache) return cloudSeenCache;
  cloudSeenCache = new Map();
  try {
    const raw = window.localStorage.getItem(CLOUD_SEEN_STORAGE_KEY);
    if (!raw) return cloudSeenCache;
    const parsed = JSON.parse(raw);
    if (parsed && typeof parsed === "object") {
      const entries = Object.entries(parsed)
        .map(([k, v]) => {
          const ts = typeof v === "number" ? v : Number(v?.ts || 0);
          return [k, Number.isFinite(ts) && ts > 0 ? ts : 1];
        })
        .sort((a, b) => a[1] - b[1]);
      const start = Math.max(0, entries.length - CLOUD_SEEN_MAX_KEYS);
      for (let i = start; i < entries.length; i++) {
        cloudSeenCache.set(entries[i][0], { ts: entries[i][1] });
      }
    }
  } catch {
    // Private mode or corrupt payload — keep in-memory fallback
  }
  return cloudSeenCache;
}

function persistCloudSeenMap() {
  if (!cloudSeenCache) return;
  if (cloudSeenCache.size > CLOUD_SEEN_MAX_KEYS) {
    const excess = cloudSeenCache.size - CLOUD_SEEN_MAX_KEYS;
    let removed = 0;
    for (const k of cloudSeenCache.keys()) {
      cloudSeenCache.delete(k);
      removed += 1;
      if (removed >= excess) break;
    }
  }
  const serialize = (limit) => {
    const out = {};
    const skip = Math.max(0, cloudSeenCache.size - limit);
    let idx = 0;
    for (const [k, v] of cloudSeenCache.entries()) {
      if (idx++ < skip) continue;
      out[k] = { ts: Number(v?.ts || Date.now()) };
    }
    return JSON.stringify(out);
  };
  try {
    window.localStorage.setItem(CLOUD_SEEN_STORAGE_KEY, serialize(CLOUD_SEEN_MAX_KEYS));
  } catch {
    try {
      window.localStorage.setItem(CLOUD_SEEN_STORAGE_KEY, serialize(Math.floor(CLOUD_SEEN_MAX_KEYS / 2)));
    } catch {
      // Ignore quota / private storage errors gracefully
    }
  }
}

export function cloudSeenKey(item) {
  if (!item || typeof item !== "object") return "";
  const pick = (keys) => {
    for (const k of keys) {
      const v = item[k];
      if (v !== undefined && v !== null) {
        const s = String(v).trim();
        if (s) return s;
      }
    }
    return "";
  };
  const u = pick(["sourceUrl", "url", "articleUrl", "link"]);
  if (u) return "u:" + u.toLowerCase();
  const id = pick(["id", "workUuid", "noteId", "videoId", "awemeId"]);
  if (id) return "id:" + id.toLowerCase();
  const plat = String(item.platform || "").trim().toLowerCase();
  const t = pick(["title", "authorName", "name"]);
  if (t) return `pt:${plat}:${t.toLowerCase()}`;
  return "";
}

export function isCloudItemSeen(item) {
  const k = cloudSeenKey(item);
  if (!k) return false;
  return loadCloudSeenMap().has(k);
}

export function markCloudItemSeen(item) {
  const k = cloudSeenKey(item);
  if (!k) return false;
  const map = loadCloudSeenMap();
  const wasNew = !map.has(k);
  map.delete(k);
  map.set(k, { ts: Date.now() });
  persistCloudSeenMap();
  return wasNew;
}

export function markCloudItemsSeen(items) {
  const list = Array.isArray(items) ? items : [];
  if (!list.length) return 0;
  const map = loadCloudSeenMap();
  const now = Date.now();
  let newlyMarked = 0;
  for (const it of list) {
    const k = cloudSeenKey(it);
    if (!k) continue;
    if (!map.has(k)) newlyMarked += 1;
    map.delete(k);
    map.set(k, { ts: now });
  }
  if (list.length > 0) persistCloudSeenMap();
  return newlyMarked;
}

function getCloudItemPublishRaw(item) {
  if (!item || typeof item !== "object") return "";
  const raw = item.publishedAt ?? item.publishTime ?? item.publishDate ?? item.createTime ?? "";
  if (raw === null || raw === undefined) return "";
  return raw;
}

function parseCloudPublishMs(item) {
  const raw = getCloudItemPublishRaw(item);
  if (raw === "" || raw === null || raw === undefined) return 0;
  if (typeof raw === "number" && Number.isFinite(raw)) {
    if (raw > 1e12) return raw;
    if (raw > 1e9) return raw * 1000;
    return 0;
  }
  const s = String(raw).trim();
  if (!s) return 0;
  if (/^\d{10,13}$/.test(s)) {
    const n = Number(s);
    if (Number.isFinite(n)) return n > 1e12 ? n : n * 1000;
  }
  // WebKit 15 safe ISO normalization for "YYYY-MM-DD HH:mm(:ss)?" and "YYYY/MM/DD"
  const norm = s.replace(/\//g, "-").replace(/^(\d{4}-\d{1,2}-\d{1,2})\s+(\d{1,2}:\d{2})/, "$1T$2");
  const ms = Date.parse(norm);
  return Number.isFinite(ms) && ms > 0 ? ms : 0;
}

function isCloudItemPublishedWithin24h(item, nowMs = Date.now()) {
  const ms = parseCloudPublishMs(item);
  if (!ms) return false;
  const diff = nowMs - ms;
  return diff >= -3600 * 1000 && diff <= 24 * 3600 * 1000;
}

function toPrevKeySet(prevItemKeys) {
  if (prevItemKeys instanceof Set) return prevItemKeys.size ? prevItemKeys : null;
  if (Array.isArray(prevItemKeys) && prevItemKeys.length) return new Set(prevItemKeys);
  return null;
}

function classifyCloudNewSignal(item, prevKeySet, nowMs = Date.now()) {
  const fp = viralItemFingerprintJS(item);
  const fromPrev = Boolean(item?._isNewOnRank) || Boolean(prevKeySet && prevKeySet.size > 0 && fp && !prevKeySet.has(fp));
  const fromToday = isCloudItemPublishedWithin24h(item, nowMs);
  return {
    isNew: fromPrev || fromToday,
    isRankNew: fromPrev,
    isToday: fromToday,
  };
}

const CLOUD_TIME_BUCKET_LABELS = {
  today: "今天",
  yesterday: "昨天",
  week: "近 7 天",
  earlier: "更早",
  none: "未标发布时间",
};

function fmtCloudTimeBadge(item, nowMs = Date.now()) {
  const raw = getCloudItemPublishRaw(item);
  if (raw === "" || raw === null || raw === undefined) {
    return { text: "", title: "", isFresh: false, bucket: "none", ms: 0 };
  }
  const ms = parseCloudPublishMs(item);
  if (!ms) {
    const fallback = String(raw).trim();
    return {
      text: fallback.length > 16 ? fallback.slice(5, 16) : fallback,
      title: fallback,
      isFresh: false,
      bucket: "earlier",
      ms: 0,
    };
  }
  const d = new Date(ms);
  const nowD = new Date(nowMs);
  const todayStart = new Date(nowD.getFullYear(), nowD.getMonth(), nowD.getDate()).getTime();
  const yesterdayStart = todayStart - 86400000;
  const weekStart = todayStart - 6 * 86400000;
  const bucket = ms >= todayStart
    ? "today"
    : (ms >= yesterdayStart ? "yesterday" : (ms >= weekStart ? "week" : "earlier"));
  const diffSec = Math.floor((nowMs - ms) / 1000);
  const isFresh = bucket === "today" || (diffSec >= -3600 && diffSec <= 24 * 3600);
  const pad2 = (n) => String(n).padStart(2, "0");
  const hhmm = `${pad2(d.getHours())}:${pad2(d.getMinutes())}`;
  let text = "";
  if (diffSec >= -300 && diffSec < 60) {
    text = "刚刚";
  } else if (diffSec >= 60 && diffSec < 3600) {
    text = `${Math.floor(diffSec / 60)}分钟前`;
  } else if (bucket === "today" && diffSec >= 3600) {
    text = diffSec < 12 * 3600 ? `${Math.floor(diffSec / 3600)}小时前` : `今天 ${hhmm}`;
  } else if (bucket === "yesterday") {
    text = `昨天 ${hhmm}`;
  } else if (bucket === "week") {
    text = `${Math.max(2, Math.floor(diffSec / 86400))}天前`;
  } else if (d.getFullYear() === nowD.getFullYear()) {
    text = `${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}`;
  } else {
    text = `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}`;
  }
  const title = `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${hhmm}`;
  return { text, title, isFresh, bucket, ms };
}

function computeCloudToolbarStats(rawItems, prevItemKeys = null) {
  const list = Array.isArray(rawItems) ? rawItems : [];
  const prevSet = toPrevKeySet(prevItemKeys);
  const nowMs = Date.now();
  let hasFollowers = false;
  let hasPublishTime = false;
  let lowFanCount = 0;
  let amateurCount = 0;
  let unseenCount = 0;
  let newCount = 0;
  for (const it of list) {
    if (Number(it?.metrics?.followers || 0) > 0) hasFollowers = true;
    if (!hasPublishTime && parseCloudPublishMs(it) > 0) hasPublishTime = true;
    const lf = computeLowFanSignal(it);
    if (lf.hasFollowers) {
      if (lf.followers <= 10000 && (lf.likes >= 100 || lf.collects >= 80 || lf.ratio >= 0.2)) lowFanCount += 1;
      if (lf.followers <= 3000 && (lf.likes >= 80 || lf.collects >= 60)) amateurCount += 1;
    }
    if (!isCloudItemSeen(it)) unseenCount += 1;
    if (classifyCloudNewSignal(it, prevSet, nowMs).isNew) newCount += 1;
  }
  return {
    totalCount: list.length,
    hasFollowers,
    hasPublishTime,
    lowFanCount,
    amateurCount,
    unseenCount,
    newCount,
  };
}

function withPreservedScroll(fn) {
  const scroller = document.getElementById("main");
  const prevTop = scroller ? scroller.scrollTop : 0;
  const out = fn();
  if (scroller && Math.abs(scroller.scrollTop - prevTop) > 1) {
    scroller.scrollTop = prevTop;
  }
  return out;
}

function filterAndSortCloudItems(rawItems, {
  keyword = "",
  lowFanFilter = "all",
  clientSort = "default",
  onlyUnseen = false,
  onlyNew = false,
  prevItemKeys = null,
} = {}) {
  const list = Array.isArray(rawItems) ? rawItems : [];
  const prevSet = toPrevKeySet(prevItemKeys);
  const nowMs = Date.now();
  const hasAnyFollowers = list.some((it) => Number(it?.metrics?.followers || 0) > 0);
  const hasAnyPublishTime = list.some((it) => parseCloudPublishMs(it) > 0);
  const effLowFan = hasAnyFollowers ? lowFanFilter : "all";
  let effSort = clientSort;
  if (!hasAnyFollowers && effSort === "ratio") effSort = "default";
  if (!hasAnyPublishTime && effSort === "latest") effSort = "default";
  const qLow = String(keyword || "").trim().toLowerCase();
  const filtered = list.filter((it) => {
    if (onlyUnseen && isCloudItemSeen(it)) return false;
    if (onlyNew && !classifyCloudNewSignal(it, prevSet, nowMs).isNew) return false;
    if (effLowFan !== "all") {
      const lf = computeLowFanSignal(it);
      if (!lf.hasFollowers) return false;
      if (effLowFan === "amateur") {
        if (!(lf.followers <= 3000 && (lf.likes >= 80 || lf.collects >= 60))) return false;
      } else if (!(lf.followers <= 10000 && (lf.likes >= 100 || lf.collects >= 80 || lf.ratio >= 0.2))) {
        return false;
      }
    }
    if (qLow) {
      const platLbl = CLOUD_PLATFORM_LABELS[it?.platform] || it?.platform || "";
      const hay = `${it?.title || ""} ${it?.summary || ""} ${it?.authorName || ""} ${it?.category || ""} ${platLbl}`.toLowerCase();
      if (!hay.includes(qLow)) return false;
    }
    return true;
  });

  if (effSort === "latest") {
    return [...filtered].sort((a, b) => parseCloudPublishMs(b) - parseCloudPublishMs(a));
  }
  if (effSort === "ratio") {
    return [...filtered].sort((a, b) => computeLowFanSignal(b).ratio - computeLowFanSignal(a).ratio);
  }
  if (effSort === "likes") {
    return [...filtered].sort((a, b) => Number(b?.metrics?.likes || 0) - Number(a?.metrics?.likes || 0));
  }
  if (effSort === "views") {
    return [...filtered].sort((a, b) => Number(b?.metrics?.views || 0) - Number(a?.metrics?.views || 0));
  }
  return filtered;
}

/**
 * Shared persistent local filter / 1-click segmented sort / freshness / export toolbar (#917, #920)
 * mounted across Hot Ranks, Topic Search, and Archive.
 * Keeps its search <input> permanently mounted with Chinese IME protection.
 */
export function createCloudResultsToolbar({
  initialKeyword = "",
  initialLowFan = "all",
  initialSort = "default",
  initialOnlyUnseen = false,
  initialOnlyNew = false,
  initialViewMode = "grid",
  showViewModeSwitcher = false,
  placeholder = "筛当前结果标题/作者…",
  onChange = null,
  onMarkAllSeen = null,
  onExport = null,
  onSendToEditor = null,
  onViewModeChange = null,
} = {}) {
  const state = {
    keyword: String(initialKeyword || ""),
    lowFanFilter: String(initialLowFan || "all"),
    clientSort: String(initialSort || "default"),
    onlyUnseen: Boolean(initialOnlyUnseen),
    onlyNew: Boolean(initialOnlyNew),
    viewMode: normalizeViewMode(initialViewMode),
  };

  let isComposing = false;
  let latestMeta = {
    totalCount: 0,
    visibleCount: 0,
    lowFanCount: 0,
    amateurCount: 0,
    unseenCount: 0,
    newCount: 0,
    hasFollowers: false,
    hasPublishTime: false,
    exportTitle: "爆款列表",
    visibleItems: [],
  };

  const kwInput = el("input", {
    type: "search",
    class: "input vr-cloud-filter-input",
    value: state.keyword,
    placeholder,
    "aria-label": "筛选当前列表",
  });

  const emitChange = () => {
    if (typeof onChange === "function") onChange({ ...state });
  };

  kwInput.addEventListener("compositionstart", () => { isComposing = true; });
  kwInput.addEventListener("compositionend", () => {
    isComposing = false;
    state.keyword = kwInput.value;
    emitChange();
  });
  kwInput.addEventListener("input", (e) => {
    if (e.isComposing || isComposing) return;
    state.keyword = kwInput.value;
    emitChange();
  });
  kwInput.addEventListener("keydown", (e) => {
    if (e.isComposing || isComposing || e.keyCode === 229) return;
    if (e.key === "Escape" && kwInput.value) {
      e.preventDefault();
      kwInput.value = "";
      state.keyword = "";
      emitChange();
    }
  });

  const sortGroupSlot = el("div", { class: "vr-cloud-sort-group" });
  const filterGroupSlot = el("div", { class: "vr-cloud-filter-groups" });
  const activeSummarySlot = el("div", { class: "vr-cloud-active-summary" });
  const viewSegSlot = showViewModeSwitcher
    ? el("div", { class: "vr-cloud-view-seg", role: "group", "aria-label": "浏览视图切换" })
    : null;
  const exportSlot = el("div", { class: "vr-cloud-export-slot" });

  let unseenBtnRef = null;
  let markAllSeenBtnRef = null;

  const row1 = el("div", { class: "vr-cloud-bar-row1" },
    el("div", { class: "vr-cloud-bar-primary" },
      sortGroupSlot,
      el("span", { class: "vr-cloud-sep", "aria-hidden": "true" }),
      filterGroupSlot
    ),
    activeSummarySlot
  );

  const row2 = el("div", { class: "vr-cloud-bar-row2" },
    el("div", { class: "vr-cloud-search-slot" }, kwInput),
    el("div", { class: "vr-cloud-results-right" },
      viewSegSlot,
      exportSlot
    )
  );

  const root = el("div", { class: "vr-cloud-results-bar" }, row1, row2);

  function hasActiveFilter() {
    return Boolean(
      String(state.keyword || "").trim()
      || state.onlyUnseen
      || state.onlyNew
      || state.lowFanFilter !== "all"
    );
  }

  function resetFilters() {
    state.keyword = "";
    state.onlyUnseen = false;
    state.onlyNew = false;
    state.lowFanFilter = "all";
    if (!isComposing) kwInput.value = "";
    paintControls();
    emitChange();
  }

  function paintControls() {
    // 1. 1-Click Segmented Sort Control
    clear(sortGroupSlot);
    const sortDefs = [
      ["default", "默认"],
      ["likes", "点赞"],
      ["views", "阅读"],
    ];
    if (latestMeta.hasFollowers) sortDefs.push(["ratio", "赞粉比"]);
    if (latestMeta.hasPublishTime) sortDefs.push(["latest", "最新"]);
    if (!sortDefs.some(([k]) => k === state.clientSort)) {
      state.clientSort = "default";
    }
    sortGroupSlot.append(
      el("span", { class: "vr-cloud-group-lbl" }, "排序"),
      el("div", { class: "vr-cloud-seg", role: "group", "aria-label": "结果排序" },
        ...sortDefs.map(([k, lbl]) => el("button", {
          type: "button",
          class: "vr-cloud-seg-btn" + (state.clientSort === k ? " is-active" : ""),
          "aria-pressed": String(state.clientSort === k),
          onClick: () => {
            if (state.clientSort === k) return;
            state.clientSort = k;
            paintControls();
            emitChange();
          },
        }, lbl))
      )
    );

    // 2. Grouped High-Frequency Filters (Freshness + Signal)
    clear(filterGroupSlot);
    const unseenCnt = Math.max(0, Number(latestMeta.unseenCount || 0));
    const newCnt = Math.max(0, Number(latestMeta.newCount || 0));

    const unseenBtn = el("button", {
      type: "button",
      class: "vr-cloud-filter-pill is-fresh-toggle" + (state.onlyUnseen ? " is-active" : ""),
      "aria-pressed": String(state.onlyUnseen),
      title: "只显示尚未点开浏览过的条目",
      onClick: () => {
        state.onlyUnseen = !state.onlyUnseen;
        paintControls();
        emitChange();
      },
    }, `✨ 只看未看 (${unseenCnt})`);
    unseenBtnRef = unseenBtn;

    const newBtn = (newCnt > 0 || state.onlyNew)
      ? el("button", {
          type: "button",
          class: "vr-cloud-filter-pill is-new-toggle" + (state.onlyNew ? " is-active" : ""),
          "aria-pressed": String(state.onlyNew),
          title: "较上期新上榜或 24 小时内新发布",
          onClick: () => {
            state.onlyNew = !state.onlyNew;
            paintControls();
            emitChange();
          },
        }, `🆕 新上榜 (${newCnt})`)
      : null;

    const markSeenBtn = el("button", {
      type: "button",
      class: "vr-cloud-mark-seen-btn",
      disabled: unseenCnt === 0,
      title: unseenCnt > 0 ? "将当前列表全部标为已看" : "当前列表已全部标为已看",
      onClick: () => {
        if (typeof onMarkAllSeen === "function") onMarkAllSeen();
      },
    }, "✓ 全标已看");
    markAllSeenBtnRef = markSeenBtn;

    const freshGroup = el("div", { class: "vr-cloud-pill-group", role: "group", "aria-label": "新旧筛选" },
      unseenBtn,
      newBtn,
      markSeenBtn
    );

    const groupNodes = [freshGroup];
    if (latestMeta.hasFollowers) {
      groupNodes.push(
        el("span", { class: "vr-cloud-sep", "aria-hidden": "true" }),
        el("div", { class: "vr-cloud-pill-group", role: "group", "aria-label": "黑马信号筛选" },
          el("button", {
            type: "button",
            class: "vr-cloud-filter-pill" + (state.lowFanFilter === "lowfan" ? " is-active" : ""),
            "aria-pressed": String(state.lowFanFilter === "lowfan"),
            title: "粉丝 ≤ 1万 且高互动（再次点击取消）",
            onClick: () => {
              state.lowFanFilter = state.lowFanFilter === "lowfan" ? "all" : "lowfan";
              paintControls();
              emitChange();
            },
          }, `🔥 低粉爆款 (${latestMeta.lowFanCount})`),
          el("button", {
            type: "button",
            class: "vr-cloud-filter-pill" + (state.lowFanFilter === "amateur" ? " is-active" : ""),
            "aria-pressed": String(state.lowFanFilter === "amateur"),
            title: "粉丝 ≤ 3000 且高互动（再次点击取消）",
            onClick: () => {
              state.lowFanFilter = state.lowFanFilter === "amateur" ? "all" : "amateur";
              paintControls();
              emitChange();
            },
          }, `🌱 素人黑马 (${latestMeta.amateurCount})`)
        )
      );
    }
    filterGroupSlot.append(...groupNodes);

    // 3. Active filter count + 1-click Reset chip
    clear(activeSummarySlot);
    if (hasActiveFilter()) {
      activeSummarySlot.hidden = false;
      activeSummarySlot.append(
        el("span", { class: "vr-cloud-hit-pill" }, `命中 ${latestMeta.visibleCount} / ${latestMeta.totalCount} 条`),
        el("button", {
          type: "button",
          class: "vr-cloud-reset-btn",
          title: "清空全部筛选条件",
          onClick: () => resetFilters(),
        }, "× 重置")
      );
    } else {
      activeSummarySlot.hidden = true;
    }

    // 4. Optional View Switcher (off by default — pageHead is single source)
    if (viewSegSlot) {
      clear(viewSegSlot);
      const viewDefs = [
        ["grid", "瀑布流"],
        ["list", "列表"],
        ["split", "分栏"],
      ];
      viewSegSlot.append(
        ...viewDefs.map(([m, lbl]) => el("button", {
          type: "button",
          class: "vr-cloud-view-btn" + (state.viewMode === m ? " is-active" : ""),
          "aria-pressed": String(state.viewMode === m),
          onClick: () => {
            if (state.viewMode === m) return;
            state.viewMode = m;
            paintControls();
            if (typeof onViewModeChange === "function") onViewModeChange(m);
          },
        }, lbl))
      );
    }

    // 5. Export & Send-to-Editor Actions
    clear(exportSlot);
    const visItems = Array.isArray(latestMeta.visibleItems) ? latestMeta.visibleItems : [];
    const doExport = (fmt) => {
      if (typeof onExport === "function") onExport(fmt, visItems, latestMeta.exportTitle);
      else exportArchiveItems(visItems, fmt, latestMeta.exportTitle);
    };
    const actNodes = [
      el("button", {
        type: "button",
        class: "btn btn-sm btn-ghost",
        disabled: visItems.length === 0,
        title: "一键复制当前筛出的全部标题",
        onClick: () => doExport("titles"),
      }, "📋 复制标题"),
      el("button", {
        type: "button",
        class: "btn btn-sm btn-ghost",
        disabled: visItems.length === 0,
        title: "导出当前结果为 Markdown 表格",
        onClick: () => doExport("md"),
      }, "⬇ MD"),
      el("button", {
        type: "button",
        class: "btn btn-sm btn-ghost",
        disabled: visItems.length === 0,
        title: "导出当前结果为 CSV",
        onClick: () => doExport("csv"),
      }, "⬇ CSV"),
    ];
    if (typeof onSendToEditor === "function" && visItems.length > 0) {
      actNodes.push(
        el("button", {
          type: "button",
          class: "btn btn-sm btn-accent-soft",
          title: "把当前这批内容一键送入「选题主编」筛选",
          onClick: () => onSendToEditor(visItems.slice(0, 60).map((it) => ({
            id: it.id || "",
            title: it.title || it.authorName || "",
            summary: it.summary || "",
            platform: it.platform || "",
            sourceUrl: it.sourceUrl || it.url || "",
            authorName: it.authorName || "",
            likes: Number(it.metrics?.likes || 0) || 0,
            collects: Number(it.metrics?.collects || 0) || 0,
            views: Number(it.metrics?.views || 0) || 0,
            comments: Number(it.metrics?.comments || 0) || 0,
          }))),
        }, `🎯 送主编 (${Math.min(visItems.length, 60)})`)
      );
    }
    exportSlot.append(...actNodes);
  }

  paintControls();

  return {
    el: root,
    getState: () => ({ ...state }),
    setKeyword(kw) {
      state.keyword = String(kw || "");
      if (!isComposing && document.activeElement !== kwInput) {
        kwInput.value = state.keyword;
      }
    },
    setViewMode(mode) {
      const next = normalizeViewMode(mode);
      if (state.viewMode !== next) {
        state.viewMode = next;
        paintControls();
      }
    },
    setFilterAndSort({ lowFanFilter, clientSort, onlyUnseen, onlyNew } = {}) {
      if (typeof lowFanFilter === "string") state.lowFanFilter = lowFanFilter;
      if (typeof clientSort === "string") state.clientSort = clientSort;
      if (typeof onlyUnseen === "boolean") state.onlyUnseen = onlyUnseen;
      if (typeof onlyNew === "boolean") state.onlyNew = onlyNew;
      paintControls();
    },
    patchUnseenCount(nextUnseen) {
      const n = Math.max(0, Number(nextUnseen || 0));
      latestMeta.unseenCount = n;
      if (unseenBtnRef) unseenBtnRef.textContent = `✨ 只看未看 (${n})`;
      if (markAllSeenBtnRef) {
        markAllSeenBtnRef.disabled = n === 0;
        markAllSeenBtnRef.title = n > 0 ? "将当前列表全部标为已看" : "当前列表已全部标为已看";
      }
    },
    resetFilters,
    update(meta = {}) {
      latestMeta = { ...latestMeta, ...meta };
      if (typeof meta.lowFanFilter === "string") state.lowFanFilter = meta.lowFanFilter;
      if (typeof meta.clientSort === "string") state.clientSort = meta.clientSort;
      if (typeof meta.onlyUnseen === "boolean") state.onlyUnseen = meta.onlyUnseen;
      if (typeof meta.onlyNew === "boolean") state.onlyNew = meta.onlyNew;
      if (typeof meta.viewMode === "string") state.viewMode = normalizeViewMode(meta.viewMode);
      paintControls();
    },
  };
}

function renderCloudCardsGrid(wrap, items, {
  savedKeys,
  keyPrefix = "cloud",
  source = "ranks",
  cardSize = "2x",
  viewMode = "grid",
  clientSort = "default",
  selectedIndex = 0,
  onSelectIndex = null,
  emptyText = "暂无匹配内容",
  showRankSeal = true,
  prevItemKeys = null,
  sourceBadgeRenderer = null,
  onSavedToVault,
  onTrackedAccount,
  onOpenRankItem,
  onSearchTopic,
  onSendToTopicEditor,
  onFeedTopicSample,
  onSeenChanged = null,
  hideTopSendBtn = false,
} = {}) {
  const prevSplitListener = cloudSplitKeyListeners.get(wrap);
  if (prevSplitListener) {
    document.removeEventListener("keydown", prevSplitListener);
    cloudSplitKeyListeners.delete(wrap);
  }

  if (!Array.isArray(items) || !items.length) {
    wrap.append(el("div", { class: "vr-rank-empty muted" }, emptyText));
    return { gridEl: null, setCardSize: () => {}, markAllVisibleSeen: () => {}, destroy: () => {} };
  }

  const effCardSize = normalizeCardSize(cardSize);
  const effViewMode = normalizeViewMode(viewMode);
  const renderNowMs = Date.now();

  if (!hideTopSendBtn && typeof onSendToTopicEditor === "function" && items.length > 0) {
    wrap.append(
      el("div", { class: "row", style: { justifyContent: "flex-end", alignItems: "center", gap: "8px" } },
        el("button", {
          type: "button",
          class: "btn btn-sm",
          title: "把当前这批内容一键送入「选题主编」漏斗筛料，自动去重与挑出今日主推",
          onClick: () => onSendToTopicEditor(items.slice(0, 60).map((it) => ({
            id: it.id || "",
            title: it.title || it.authorName || "",
            summary: it.summary || "",
            platform: it.platform || "",
            sourceUrl: it.sourceUrl || it.url || "",
            authorName: it.authorName || "",
            likes: Number(it.metrics?.likes || 0) || 0,
            collects: Number(it.metrics?.collects || 0) || 0,
            views: Number(it.metrics?.views || 0) || 0,
            comments: Number(it.metrics?.comments || 0) || 0,
          }))),
        }, `🎯 送这 ${Math.min(items.length, 60)} 条给选题主编筛选`)
      )
    );
  }

  const prevKeySet = toPrevKeySet(prevItemKeys);
  const getItemFreshness = (it) => {
    const seen = isCloudItemSeen(it);
    const sig = classifyCloudNewSignal(it, prevKeySet, renderNowMs);
    const time = fmtCloudTimeBadge(it, renderNowMs);
    return {
      seen,
      isFresh: !seen,
      isNew: sig.isNew,
      isRankNew: sig.isRankNew,
      isToday: sig.isToday || time.isFresh,
      time,
    };
  };

  function buildFreshnessPill(info) {
    if (info.seen) {
      return el("span", { class: "vr-cloud-seen-pill", dataset: { cloudStatePill: "1" } }, "已看");
    }
    if (info.isRankNew) {
      return el("span", { class: "vr-fresh-pill is-rank-new", dataset: { cloudStatePill: "1" }, title: "较上期缓存新上榜" }, "新上榜");
    }
    if (info.isToday) {
      return el("span", { class: "vr-fresh-pill is-today", dataset: { cloudStatePill: "1" }, title: "24 小时内发布" }, "今日");
    }
    return el("span", { class: "vr-fresh-pill is-unseen", dataset: { cloudStatePill: "1" }, title: "尚未浏览" }, "新");
  }

  function buildTimeBadge(info) {
    if (!info.time?.text) return null;
    const emphasized = !info.seen && info.time.isFresh;
    return el("span", {
      class: "vr-cloud-time-badge" + (emphasized ? " is-fresh" : ""),
      title: info.time.title || info.time.text,
    }, info.time.text);
  }

  function stateClassesFor(info) {
    if (info.seen) return " is-cloud-seen";
    return " is-cloud-fresh" + (info.isNew ? " is-cloud-new-rank" : "");
  }

  const seenNodeRegistry = new Map();
  function registerSeenNode(it, node) {
    const k = cloudSeenKey(it);
    if (!k || !node) return;
    let set = seenNodeRegistry.get(k);
    if (!set) {
      set = new Set();
      seenNodeRegistry.set(k, set);
    }
    set.add(node);
  }

  function transitionNodeToSeen(node) {
    if (!node) return;
    node.classList.remove("is-cloud-fresh", "is-cloud-new-rank");
    node.classList.add("is-cloud-seen");
    node.querySelectorAll('[data-cloud-state-pill="1"]').forEach((pill) => {
      if (!pill.classList.contains("vr-cloud-seen-pill")) {
        pill.replaceWith(el("span", { class: "vr-cloud-seen-pill", dataset: { cloudStatePill: "1" } }, "已看"));
      }
    });
    node.querySelectorAll(".vr-rank-tag.is-new").forEach((tag) => tag.remove());
    node.querySelectorAll(".vr-cloud-time-badge.is-fresh").forEach((tb) => tb.classList.remove("is-fresh"));
  }

  function markItemSeenInUI(it) {
    if (!it) return;
    const k = cloudSeenKey(it);
    const newlyMarked = markCloudItemSeen(it);
    const nodes = k ? seenNodeRegistry.get(k) : null;
    if (nodes) {
      for (const n of nodes) transitionNodeToSeen(n);
    }
    if (newlyMarked && typeof onSeenChanged === "function") {
      onSeenChanged(it);
    }
  }

  function markAllVisibleSeen() {
    for (const nodes of seenNodeRegistry.values()) {
      for (const n of nodes) transitionNodeToSeen(n);
    }
  }

  function computeTimeBucketCounts(list) {
    const counts = new Map();
    for (const it of list) {
      const b = fmtCloudTimeBadge(it, renderNowMs).bucket || "none";
      counts.set(b, (counts.get(b) || 0) + 1);
    }
    return counts;
  }

  function buildTimeDivider(bucket, count) {
    const lbl = CLOUD_TIME_BUCKET_LABELS[bucket] || "更早";
    return el("div", {
      class: "vr-cloud-time-divider" + (bucket === "today" ? " is-today" : ""),
      role: "separator",
    },
      el("span", { class: "vr-cloud-time-divider-label" }, `${lbl} · ${count} 条`),
      el("span", { class: "vr-cloud-time-divider-line", "aria-hidden": "true" })
    );
  }

  const saveBtnRegistry = new Map();
  const markSavedInUI = (saveKey) => {
    savedKeys?.add(saveKey);
    const set = saveBtnRegistry.get(saveKey);
    if (!set) return;
    for (const btn of set) {
      btn.disabled = true;
      btn.textContent = "✓ 已收藏";
      btn.classList.remove("btn-ghost");
    }
  };

  function registerSaveBtn(saveKey, btn) {
    let set = saveBtnRegistry.get(saveKey);
    if (!set) {
      set = new Set();
      saveBtnRegistry.set(saveKey, set);
    }
    set.add(btn);
  }

  function buildCloudSaveBtn(it, saveKey, { primary = false } = {}) {
    const isSaved = isItemInSavedKeys(it, saveKey, savedKeys);
    const saveBtn = el("button", {
      type: "button",
      class: "btn btn-sm" + (isSaved ? "" : (primary ? " btn-primary" : " btn-ghost")),
      disabled: isSaved,
      onClick: async (ev) => {
        ev.stopPropagation();
        markItemSeenInUI(it);
        if (isItemInSavedKeys(it, saveKey, savedKeys)) return;
        saveBtn.disabled = true;
        saveBtn.textContent = "收藏中…";
        try {
          const res = await api("POST", "/api/viral/cloud/save-item", it);
          markSavedKeyVariants(savedKeys, it, saveKey);
          markSavedInUI(saveKey);
          inkFeedback("已收藏到爆款库", { icon: "heart", tone: "seal" });
          if (onSavedToVault) await onSavedToVault(res?.item);
        } catch (err) {
          saveBtn.disabled = false;
          saveBtn.textContent = "★ 收藏";
          toast(err?.message || "收藏失败");
        }
      },
    }, isSaved ? "✓ 已收藏" : "★ 收藏");
    registerSaveBtn(saveKey, saveBtn);
    return saveBtn;
  }

  function openItemAt(idx) {
    const it = items[idx];
    if (!it) return;
    markItemSeenInUI(it);
    const saveKey = it.id || `${keyPrefix}:${idx}`;
    if (typeof onOpenRankItem === "function") {
      void onOpenRankItem(it, {
        items,
        index: idx,
        source,
        onItemSaved: () => markSavedInUI(saveKey),
      });
    } else {
      const ext = resolveExternalPostLink(it);
      if (ext?.url) openURL(ext.url);
    }
  }

  function resolveTrackableCloudAuthor(it) {
    const accName = it.authorName || it.name || it.nickName || it.wxName || it.title || it.alias || it.account || "";
    const accId = it.authorId || it.account || it.wxId || it.alias || it.biz || "";
    const accAvatar = it.authorAvatar || it.avatarUrl || it.avatar || it.headImg || it.coverUrl || "";
    const canTrackAuthor = Boolean(
      accName && (it.platform === "wechat_article" || it.platform === "wechat_channels" || it.kind === "account" || it.kind === "account_rank")
    );
    if (!canTrackAuthor) return null;
    return {
      accName,
      accId,
      accAvatar,
      track: async () => {
        await api("POST", "/api/viral/cloud/accounts", {
          platform: it.platform || "wechat_article",
          name: accName,
          account: accId,
          avatarUrl: accAvatar,
          group: it.category || "",
        });
        inkFeedback("已加入对标雷达", { tone: "seal" });
        if (onTrackedAccount) await onTrackedAccount();
      },
    };
  }

  function buildCloudTrackBtn(it) {
    const info = resolveTrackableCloudAuthor(it);
    if (!info) return null;
    const trackBtn = el("button", {
      type: "button",
      class: "btn btn-sm btn-ghost",
      title: "加入对标雷达（云端按需追踪）",
      onClick: async (ev) => {
        ev.stopPropagation();
        trackBtn.disabled = true;
        try {
          await info.track();
          trackBtn.textContent = "✓ 已追踪";
        } catch (err) {
          trackBtn.disabled = false;
          toast(err?.message || "追踪失败");
        }
      },
    }, "＋ 追踪");
    return trackBtn;
  }

  function buildUnifiedMetricChips(it, lf) {
    const m = it.metrics || {};
    const chips = [];
    if (m.views) chips.push(el("span", { class: "vr-rank-metric" }, `阅读 ${fmtShortNum(m.views)}`));
    if (m.likes) chips.push(el("span", { class: "vr-rank-metric" }, `赞 ${fmtShortNum(m.likes)}`));
    if (m.collects) chips.push(el("span", { class: "vr-rank-metric" }, `藏 ${fmtShortNum(m.collects)}`));
    if (m.comments) chips.push(el("span", { class: "vr-rank-metric" }, `评 ${fmtShortNum(m.comments)}`));
    if (m.shares) chips.push(el("span", { class: "vr-rank-metric" }, `转 ${fmtShortNum(m.shares)}`));
    if (lf.hasFollowers) {
      chips.push(el("span", { class: "vr-rank-metric" + (lf.isLowFan ? " is-lowfan" : "") }, `粉 ${fmtShortNum(lf.followers)}`));
    }
    if (lf.ratio >= 0.25 && !lf.badge) {
      chips.push(el("span", { class: "vr-rank-metric is-outlier" }, `赞粉比 ${lf.ratio.toFixed(1)}x`));
    }
    return chips;
  }

  function mountResilientCardImage(mediaBox, it, rankNo, { fullRes = false, imgClass = "vr-rank-card-img", onRelayout = null } = {}) {
    let retryAttempt = 0;

    const buildFallback = (canRetry) => {
      const retryBtn = canRetry
        ? el("button", {
            type: "button",
            class: "vr-cover-retry-btn",
            onClick: (ev) => {
              ev.stopPropagation();
              retryAttempt += 1;
              mountImg(retryAttempt);
            },
          }, "↻ 重试封面")
        : null;
      return el("div", { class: "vr-rank-card-textcover" },
        it.authorAvatar
          ? el("img", {
              class: "vr-account-avatar",
              style: { width: "28px", height: "28px", marginBottom: "2px" },
              src: viralCoverImg(it.authorAvatar, 520),
              alt: "",
              "data-local-fallback": "1",
              onError: (e) => { e.currentTarget.style.display = "none"; },
            })
          : null,
        el("span", { class: "vr-rank-card-textcover-q" }, (it.title || it.summary || `#${rankNo}`).slice(0, 68)),
        it.authorName ? el("span", { class: "muted", style: { fontSize: "11px" } }, `@${it.authorName}`) : null,
        retryBtn
      );
    };

    const mountImg = (attempt) => {
      const existing = mediaBox.querySelector(`.${imgClass.split(" ")[0]}, .vr-rank-card-textcover`);
      if (!it.coverUrl) {
        mediaBox.classList.add("is-textcover");
        const fb = buildFallback(false);
        if (existing) existing.replaceWith(fb);
        else mediaBox.append(fb);
        return;
      }
      mediaBox.classList.remove("is-textcover");
      const baseSrc = fullRes ? viralCoverImg(it.coverUrl) : viralCoverImg(it.coverUrl, 520);
      const src = attempt > 0 ? withRetryParam(baseSrc, attempt) : baseSrc;
      const img = el("img", {
        class: `${imgClass} vr-cloud-recycle-img`,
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
          e.currentTarget.replaceWith(buildFallback(true));
          if (typeof onRelayout === "function") onRelayout();
        },
      });
      if (existing) existing.replaceWith(img);
      else mediaBox.append(img);
    };

    mountImg(0);
  }

  // ── VIEW MODE: COMPACT LIST (`list`) ──
  if (effViewMode === "list") {
    const showTimeDividers = clientSort === "latest";
    const bucketCounts = showTimeDividers ? computeTimeBucketCounts(items) : null;
    let lastBucket = "";

    const listWrap = el("div", { class: "vr-cloud-list" },
      el("div", { class: "vr-cloud-list-head" },
        el("span", null, "#"),
        el("span", null, "封面"),
        el("span", null, "标题 / 信号"),
        el("span", null, "作者 / 粉丝"),
        el("span", { class: "is-num" }, "阅读"),
        el("span", { class: "is-num" }, "赞"),
        el("span", { class: "is-num" }, "藏"),
        el("span", { class: "is-num" }, "评"),
        el("span", { class: "is-num" }, "转"),
        el("span", { style: { textAlign: "right" } }, "操作")
      )
    );

    items.forEach((it, idx) => {
      const rankNo = it.rank || (idx + 1);
      const m = it.metrics || {};
      const lf = computeLowFanSignal(it);
      const fresh = getItemFreshness(it);
      const saveKey = it.id || `${keyPrefix}:${idx}`;
      const extLink = resolveExternalPostLink(it);
      const rankTier = rankNo === 1 ? " is-gold" : (rankNo === 2 ? " is-silver" : (rankNo === 3 ? " is-bronze" : ""));

      if (showTimeDividers) {
        const b = fresh.time.bucket || "none";
        if (b !== lastBucket) {
          lastBucket = b;
          listWrap.append(buildTimeDivider(b, bucketCounts.get(b) || 0));
        }
      }

      const thumbSrc = it.coverUrl || it.authorAvatar || "";
      const thumbEl = thumbSrc
        ? el("img", {
            class: "vr-cloud-list-thumb vr-cloud-recycle-img",
            src: viralCoverImg(thumbSrc, 520),
            alt: "",
            loading: "lazy",
            dataset: { src: viralCoverImg(thumbSrc, 520), sized: "0" },
            "data-local-fallback": "1",
            onLoad: (e) => { e.currentTarget.dataset.sized = "1"; },
            onError: (e) => e.currentTarget.replaceWith(el("span", { class: "vr-cloud-list-thumb-fb" }, CLOUD_PLATFORM_LABELS[it.platform] || `#${rankNo}`)),
          })
        : el("span", { class: "vr-cloud-list-thumb-fb" }, CLOUD_PLATFORM_LABELS[it.platform] || `#${rankNo}`);

      const badges = [
        buildFreshnessPill(fresh),
        buildTimeBadge(fresh),
        lf.badge ? el("span", { class: "vr-rank-metric is-outlier" }, lf.badge) : null,
        m.growthPct ? el("span", { class: "vr-rank-metric is-outlier" }, `🔥 ${m.growthPct}`) : null,
        it.platform ? el("span", { class: "vr-hotspot-plat" }, CLOUD_PLATFORM_LABELS[it.platform] || it.platform) : null,
        it.contentType === "video" ? el("span", { class: "vr-rank-metric" }, "▶ 视频") : null,
      ].filter(Boolean);

      const numCell = (val) => el("span", { class: "vr-cloud-list-num" + (val ? "" : " is-muted") }, val ? fmtShortNum(val) : "—");
      const trackInfo = resolveTrackableCloudAuthor(it);

      const rowNode = el("article", {
        class: "vr-cloud-list-row" + (showRankSeal && rankNo <= 3 ? " is-top3" : "") + stateClassesFor(fresh),
        onClick: (ev) => {
          if (ev.target.closest("button, a, input, select, textarea, .vr-more-wrap")) return;
          openItemAt(idx);
        },
      },
        showRankSeal
          ? el("span", { class: `vr-rank-seal is-inline${rankTier}` }, `#${rankNo}`)
          : el("span", { class: "muted", style: { fontSize: "12px", fontVariantNumeric: "tabular-nums" } }, String(idx + 1)),
        thumbEl,
        el("div", { class: "vr-cloud-list-titlebox" },
          el("span", { class: "vr-cloud-list-title", title: it.title || "" }, it.title || it.authorName || `#${rankNo}`),
          badges.length ? el("div", { class: "vr-cloud-list-badges" }, ...badges) : null
        ),
        el("div", { class: "vr-cloud-list-author" },
          el("strong", { title: it.authorName || "" }, it.authorName ? `@${it.authorName}` : (it.category ? `#${it.category}` : "—")),
          el("span", null, lf.hasFollowers ? `粉 ${fmtShortNum(lf.followers)}` : (fresh.time.text || "—"))
        ),
        numCell(m.views),
        numCell(m.likes),
        numCell(m.collects),
        numCell(m.comments),
        numCell(m.shares),
        el("div", { class: "vr-cloud-list-acts" },
          buildCloudSaveBtn(it, saveKey),
          onSearchTopic
            ? el("button", {
                type: "button",
                class: "btn btn-sm btn-ghost",
                title: "携带标题关键词去「关键词找爆款」搜同款",
                onClick: (ev) => { ev.stopPropagation(); onSearchTopic(it); },
              }, "🔍 搜同款")
            : null,
          el("button", {
            type: "button",
            class: "btn btn-sm btn-ghost",
            title: "打开完整详情",
            onClick: (ev) => { ev.stopPropagation(); openItemAt(idx); },
          }, "详情"),
          createViralMoreMenu({
            label: "⋯",
            title: "更多操作",
            btnClass: "btn btn-sm btn-ghost vr-card-more-btn",
            items: [
              trackInfo ? { label: `＋ 追踪作者「${trackInfo.accName.slice(0, 12)}」`, onClick: () => void trackInfo.track().catch((e) => toast(e?.message || "追踪失败")) } : null,
              onFeedTopicSample
                ? {
                    label: "🧪 喂给选题主编当训练样例",
                    onClick: () => onFeedTopicSample({
                      sourceType: "cloud",
                      sourceId: it.id || "",
                      platform: it.platform || "",
                      title: it.title || "",
                      content: it.summary || "",
                      sourceUrl: it.sourceUrl || it.url || "",
                      coverUrl: it.coverUrl || "",
                    }),
                  }
                : null,
              extLink ? { label: extLink.label || "↗ 打开原帖", title: extLink.title, onClick: () => openURL(extLink.url) } : null,
            ],
          })
        )
      );
      registerSeenNode(it, rowNode);
      listWrap.append(rowNode);
    });

    wrap.append(listWrap);
    observeCloudImageRecycling(listWrap);
    return { gridEl: listWrap, setCardSize: () => {}, markAllVisibleSeen };
  }

  // ── VIEW MODE: SPLIT-PANE QUICK READER (`split`) ──
  if (effViewMode === "split") {
    let activeIdx = Math.max(0, Math.min(items.length - 1, Number(selectedIndex || 0)));
    const showTimeDividers = clientSort === "latest";
    const bucketCounts = showTimeDividers ? computeTimeBucketCounts(items) : null;
    let lastBucket = "";
    const leftListEl = el("div", { class: "vr-cloud-split-list", role: "listbox", "aria-label": "爆款条目速读列表" });
    const rightReaderEl = el("aside", { class: "vr-cloud-split-reader", "aria-live": "polite" });
    const splitWrap = el("div", { class: "vr-cloud-split" }, leftListEl, rightReaderEl);
    const leftRowEls = [];

    const selectIndex = (nextIdx, { scrollIntoView = false, markSeen = true, transferFocus = false } = {}) => {
      const clamped = Math.max(0, Math.min(items.length - 1, nextIdx));
      activeIdx = clamped;
      if (typeof onSelectIndex === "function") onSelectIndex(clamped);
      if (markSeen && items[clamped]) {
        markItemSeenInUI(items[clamped]);
      }
      leftRowEls.forEach((rowEl, i) => {
        const isAct = i === activeIdx;
        rowEl.classList.toggle("is-active", isAct);
        rowEl.setAttribute("aria-selected", String(isAct));
        if (isAct && scrollIntoView) {
          rowEl.scrollIntoView({ block: "nearest" });
        }
      });
      const ae = document.activeElement;
      const targetRow = leftRowEls[activeIdx];
      if (ae && leftListEl.contains(ae) && ae !== targetRow) {
        if (transferFocus && targetRow) targetRow.focus({ preventScroll: true });
        else ae.blur();
      }
      renderSplitReader();
    };

    let activeSaveBtn = null;

    function renderSplitReader() {
      clear(rightReaderEl);
      const it = items[activeIdx];
      if (!it) return;
      const rankNo = it.rank || (activeIdx + 1);
      const m = it.metrics || {};
      const lf = computeLowFanSignal(it);
      const fresh = getItemFreshness(it);
      const saveKey = it.id || `${keyPrefix}:${activeIdx}`;
      const extLink = resolveExternalPostLink(it);
      const trackBtn = buildCloudTrackBtn(it);
      const saveBtn = buildCloudSaveBtn(it, saveKey, { primary: true });
      activeSaveBtn = saveBtn;
      const rankTier = rankNo === 1 ? " is-gold" : (rankNo === 2 ? " is-silver" : (rankNo === 3 ? " is-bronze" : ""));

      const navBar = el("div", { class: "vr-cloud-split-nav" },
        el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
          el("strong", { style: { fontSize: "12.5px", fontVariantNumeric: "tabular-nums" } }, `${activeIdx + 1} / ${items.length}`),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            disabled: activeIdx <= 0,
            onClick: () => selectIndex(activeIdx - 1, { scrollIntoView: true }),
          }, "← 上一条"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            disabled: activeIdx >= items.length - 1,
            onClick: () => selectIndex(activeIdx + 1, { scrollIntoView: true }),
          }, "下一条 →")
        ),
        el("span", { class: "muted", style: { fontSize: "11.5px" } }, "J/K 切条 · S 收藏 · Enter 详情")
      );

      let coverWrap = null;
      if (it.coverUrl) {
        coverWrap = el("div", { class: "vr-cloud-split-cover-wrap" });
        mountResilientCardImage(coverWrap, it, rankNo, { fullRes: true, imgClass: "vr-cloud-split-cover" });
      }

      const metaBadges = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } },
        showRankSeal ? el("span", { class: `vr-rank-seal is-inline${rankTier}` }, `#${rankNo}`) : null,
        buildFreshnessPill(fresh),
        it.platform ? el("span", { class: "vr-hotspot-plat" }, CLOUD_PLATFORM_LABELS[it.platform] || it.platform) : null,
        it.category ? el("span", { class: "vr-hotspot-cat" }, `#${it.category}`) : null,
        lf.badge ? el("span", { class: "vr-rank-metric is-outlier" }, lf.badge) : null,
        m.growthPct ? el("span", { class: "vr-rank-metric is-outlier" }, `🔥 爆发 ${m.growthPct}`) : null,
        it.authorName ? el("span", { class: "muted", style: { fontSize: "12px" } }, `@${it.authorName}`) : null,
        buildTimeBadge(fresh)
      );

      const summaryText = dedupSummaryText(it.title, it.summary);

      const metricBoxes = [
        { lbl: "阅读 / 播放", val: m.views ? fmtShortNum(m.views) : "—" },
        { lbl: "点赞", val: m.likes ? fmtShortNum(m.likes) : "—" },
        { lbl: "收藏", val: m.collects ? fmtShortNum(m.collects) : "—" },
        { lbl: "评论", val: m.comments ? fmtShortNum(m.comments) : "—" },
        { lbl: "转发", val: m.shares ? fmtShortNum(m.shares) : "—" },
        { lbl: "作者粉丝", val: lf.hasFollowers ? fmtShortNum(lf.followers) : "—" },
      ];
      if (lf.hasFollowers && lf.ratio > 0) {
        metricBoxes.push({ lbl: "赞粉比", val: `${lf.ratio.toFixed(2)}x`, highlight: lf.ratio >= 0.25 });
      }

      const actsBar = el("div", { class: "vr-cloud-split-acts" },
        saveBtn,
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => openItemAt(activeIdx),
        }, "打开完整详情"),
        onFeedTopicSample
          ? el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => onFeedTopicSample({
                sourceType: "cloud",
                sourceId: it.id || "",
                platform: it.platform || "",
                title: it.title || "",
                content: it.summary || "",
                sourceUrl: it.sourceUrl || it.url || "",
                coverUrl: it.coverUrl || "",
              }),
            }, "🧪 喂主编")
          : null,
        onSearchTopic
          ? el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => onSearchTopic(it),
            }, "🔍 做同款 / 搜同款")
          : null,
        trackBtn,
        extLink?.url
          ? el("button", {
              type: "button",
              class: "btn btn-sm btn-ghost",
              title: extLink.title,
              onClick: () => openURL(extLink.url),
            }, extLink.label || "打开原帖 ↗")
          : null
      );

      rightReaderEl.append(...[
        navBar,
        metaBadges,
        el("h3", { class: "vr-cloud-split-title" }, it.title || it.authorName || `#${rankNo}`),
        coverWrap,
        summaryText ? el("p", { class: "vr-cloud-split-summary" }, summaryText) : null,
        el("div", { class: "vr-cloud-split-metrics" },
          ...metricBoxes.map((b) => el("div", { class: "vr-cloud-split-metric-box" + (b.highlight ? " is-highlight" : "") },
            el("span", null, b.lbl),
            el("strong", null, b.val)
          ))
        ),
        actsBar,
      ].filter(Boolean));
    }

    items.forEach((it, idx) => {
      const rankNo = it.rank || (idx + 1);
      const m = it.metrics || {};
      const lf = computeLowFanSignal(it);
      const fresh = getItemFreshness(it);

      if (showTimeDividers) {
        const b = fresh.time.bucket || "none";
        if (b !== lastBucket) {
          lastBucket = b;
          leftListEl.append(buildTimeDivider(b, bucketCounts.get(b) || 0));
        }
      }

      const thumbSrc = it.coverUrl || it.authorAvatar || "";
      const thumbEl = thumbSrc
        ? el("img", {
            class: "vr-cloud-split-thumb vr-cloud-recycle-img",
            src: viralCoverImg(thumbSrc, 520),
            alt: "",
            loading: "lazy",
            dataset: { src: viralCoverImg(thumbSrc, 520), sized: "0" },
            "data-local-fallback": "1",
            onLoad: (e) => { e.currentTarget.dataset.sized = "1"; },
            onError: (e) => e.currentTarget.replaceWith(el("span", { class: "vr-cloud-split-thumb-fb" }, `#${rankNo}`)),
          })
        : el("span", { class: "vr-cloud-split-thumb-fb" }, `#${rankNo}`);

      const quickMetrics = [
        m.views ? `阅读 ${fmtShortNum(m.views)}` : "",
        m.likes ? `赞 ${fmtShortNum(m.likes)}` : "",
        m.shares ? `转 ${fmtShortNum(m.shares)}` : "",
        lf.hasFollowers ? `粉 ${fmtShortNum(lf.followers)}` : "",
      ].filter(Boolean).slice(0, 3).join(" · ");

      const rowEl = el("button", {
        type: "button",
        role: "option",
        class: "vr-cloud-split-item" + (idx === activeIdx ? " is-active" : "") + stateClassesFor(fresh),
        "aria-selected": String(idx === activeIdx),
        onClick: () => selectIndex(idx),
      },
        thumbEl,
        el("div", { class: "vr-cloud-split-item-body" },
          el("span", { class: "vr-cloud-split-item-title" }, `#${rankNo} ${it.title || it.authorName || ""}`),
          el("div", { class: "vr-cloud-split-item-meta" },
            buildFreshnessPill(fresh),
            buildTimeBadge(fresh),
            it.authorName ? el("span", null, `@${it.authorName}`) : null,
            quickMetrics ? el("span", null, quickMetrics) : null,
            lf.badge ? el("span", { class: "vr-rank-metric is-outlier" }, lf.badge) : null
          )
        )
      );
      registerSeenNode(it, rowEl);
      leftRowEls.push(rowEl);
      leftListEl.append(rowEl);
    });

    const onSplitKeydown = (e) => {
      if (!splitWrap.isConnected) {
        document.removeEventListener("keydown", onSplitKeydown);
        if (cloudSplitKeyListeners.get(wrap) === onSplitKeydown) cloudSplitKeyListeners.delete(wrap);
        return;
      }
      if (e.isComposing || e.keyCode === 229 || e.ctrlKey || e.metaKey || e.altKey) return;
      if (document.querySelector("dialog[open]")) return;
      const ae = document.activeElement;
      if (ae && (ae.tagName === "INPUT" || ae.tagName === "TEXTAREA" || ae.tagName === "SELECT" || ae.isContentEditable)) {
        return;
      }
      if (e.key === "j" || e.key === "J" || e.key === "ArrowDown") {
        e.preventDefault();
        selectIndex(activeIdx + 1, { scrollIntoView: true, transferFocus: true });
      } else if (e.key === "k" || e.key === "K" || e.key === "ArrowUp") {
        e.preventDefault();
        selectIndex(activeIdx - 1, { scrollIntoView: true, transferFocus: true });
      } else if (e.key === "s" || e.key === "S") {
        e.preventDefault();
        if (activeSaveBtn && !activeSaveBtn.disabled) activeSaveBtn.click();
      } else if (e.key === "Enter" && (!ae || !splitWrap.contains(ae) || ae.classList.contains("vr-cloud-split-item"))) {
        e.preventDefault();
        openItemAt(activeIdx);
      }
    };
    document.addEventListener("keydown", onSplitKeydown);
    cloudSplitKeyListeners.set(wrap, onSplitKeydown);

    renderSplitReader();
    wrap.append(splitWrap);
    const splitIO = observeCloudImageRecycling(leftListEl);
    return {
      gridEl: splitWrap,
      setCardSize: () => {},
      markAllVisibleSeen,
      destroy() {
        document.removeEventListener("keydown", onSplitKeydown);
        if (cloudSplitKeyListeners.get(wrap) === onSplitKeydown) cloudSplitKeyListeners.delete(wrap);
        splitIO?.disconnect();
      },
    };
  }

  // ── VIEW MODE: GRID (`grid`) ──
  const coverCount = items.filter((x) => Boolean(x?.coverUrl)).length;
  const accountCount = items.filter((x) => x?.kind === "account_rank" || x?.kind === "account").length;
  const topicCount = items.filter((x) => x?.contentType === "topic").length;
  const isAccountBoard = accountCount >= Math.ceil(items.length * 0.6);
  const isTopicBoard = !isAccountBoard && coverCount === 0 && (topicCount > 0 || items.every((x) => !x?.coverUrl && !x?.authorAvatar));

  if (isTopicBoard) {
    const maxHeat = Math.max(1, ...items.map((x) => Number(x?.metrics?.views || 0)));
    const boardEl = el("div", { class: "vr-hotspot-board" });
    for (let i = 0; i < items.length; i++) {
      const it = items[i];
      const rankNo = it.rank || (i + 1);
      const m = it.metrics || {};
      const fresh = getItemFreshness(it);
      const views = Number(m.views || 0);
      const heatPct = views > 0 ? Math.max(8, Math.min(100, Math.round((views / maxHeat) * 100))) : 0;
      const rankTier = rankNo === 1 ? " is-gold" : (rankNo === 2 ? " is-silver" : (rankNo === 3 ? " is-bronze" : ""));
      const saveKey = it.id || `${keyPrefix}:${i}`;
      const extLink = resolveExternalPostLink(it);
      const summaryText = dedupSummaryText(it.title, it.summary);

      const rowNode = el("article", {
        class: "vr-hotspot-row" + (showRankSeal && rankNo <= 3 ? " is-top3" : "") + stateClassesFor(fresh),
        style: { cursor: "pointer" },
        onClick: (ev) => {
          if (ev.target.closest("button, a, .vr-more-wrap")) return;
          openItemAt(i);
        },
      },
        el("div", { class: "vr-hotspot-head" },
          el("div", { class: "vr-hotspot-head-l" },
            showRankSeal ? el("span", { class: `vr-rank-seal is-inline${rankTier}` }, `#${rankNo}`) : null,
            buildFreshnessPill(fresh),
            it.platform ? el("span", { class: "vr-hotspot-plat" }, CLOUD_PLATFORM_LABELS[it.platform] || it.platform) : null,
            it.category ? el("span", { class: "vr-hotspot-cat" }, `#${it.category}`) : null,
            showRankSeal && rankNo <= 3 ? el("span", { class: "vr-hotspot-hotbadge" }, rankNo === 1 ? "榜首爆点" : "高热") : null
          ),
          buildTimeBadge(fresh)
        ),
        el("button", {
          type: "button",
          class: "vr-hotspot-title",
          title: it.title || "",
          onClick: (ev) => { ev.stopPropagation(); openItemAt(i); },
        }, it.title || `#${rankNo}`),
        heatPct > 0
          ? el("div", { class: "vr-hotspot-heat", title: `平台热度指数 ${fmtShortNum(views)}` },
              el("div", { class: "vr-hotspot-heat-track" },
                el("div", { class: "vr-hotspot-heat-fill", style: { width: `${heatPct}%` } })
              ),
              el("span", { class: "vr-hotspot-heat-val" }, `阅读 ${fmtShortNum(views)}`)
            )
          : null,
        summaryText ? el("p", { class: "vr-hotspot-summary" }, summaryText) : null,
        el("div", { class: "vr-hotspot-acts" },
          onSearchTopic
            ? el("button", {
                type: "button",
                class: "btn btn-sm vr-hotspot-btn-search",
                title: "携带该热点词跳转到「关键词找爆款」，直接检索小红书/抖音低粉爆款",
                onClick: (ev) => { ev.stopPropagation(); onSearchTopic(it); },
              }, "🔍 搜同款")
            : null,
          buildCloudSaveBtn(it, saveKey),
          createViralMoreMenu({
            label: "⋯",
            title: "更多操作",
            btnClass: "btn btn-sm btn-ghost vr-card-more-btn",
            items: [
              onFeedTopicSample
                ? {
                    label: "🧪 喂给选题主编当训练样例",
                    onClick: () => onFeedTopicSample({
                      sourceType: "cloud",
                      sourceId: it.id || "",
                      platform: it.platform || "",
                      title: it.title || "",
                      content: it.summary || "",
                      sourceUrl: it.sourceUrl || it.url || "",
                    }),
                  }
                : null,
              extLink
                ? {
                    label: extLink.label || "↗ 打开原帖",
                    title: extLink.title,
                    onClick: () => openURL(extLink.url),
                  }
                : null,
            ],
          })
        )
      );
      registerSeenNode(it, rowNode);
      boardEl.append(rowNode);
    }
    wrap.append(boardEl);
    return { gridEl: boardEl, setCardSize: () => {}, markAllVisibleSeen };
  }

  if (isAccountBoard) {
    const accGrid = el("div", { class: "vr-account-board" });
    for (let i = 0; i < items.length; i++) {
      const it = items[i];
      const rankNo = it.rank || (i + 1);
      const m = it.metrics || {};
      const fresh = getItemFreshness(it);
      const rankTier = rankNo === 1 ? " is-gold" : (rankNo === 2 ? " is-silver" : (rankNo === 3 ? " is-bronze" : ""));
      const saveKey = it.id || `${keyPrefix}:${i}`;
      const accName = it.authorName || it.name || it.nickName || it.wxName || it.title || it.alias || it.account || `#${rankNo}`;
      const accHandle = it.alias || it.account || it.wxId || it.authorHandle || "";
      const accSummary = it.summary || it.intro || it.bio || it.description || it.desc || "";
      const avatarSrc = it.authorAvatar || it.avatarUrl || it.avatar || it.headImg || it.coverUrl || "";
      const initialChar = String(accName || "号").slice(0, 1);

      const avatarNode = avatarSrc
        ? el("img", {
            class: "vr-account-avatar",
            src: viralCoverImg(avatarSrc, 520),
            alt: accName,
            loading: "lazy",
            "data-local-fallback": "1",
            onError: (e) => {
              e.currentTarget.replaceWith(el("span", { class: "vr-account-avatar-fallback" }, initialChar));
            },
          })
        : el("span", { class: "vr-account-avatar-fallback" }, initialChar);

      const metricChips = [
        m.views ? el("span", { class: "vr-rank-metric" }, `阅读 ${fmtShortNum(m.views)}`) : null,
        m.likes ? el("span", { class: "vr-rank-metric" }, `赞 ${fmtShortNum(m.likes)}`) : null,
        m.collects ? el("span", { class: "vr-rank-metric" }, `藏 ${fmtShortNum(m.collects)}`) : null,
        m.comments ? el("span", { class: "vr-rank-metric" }, `评 ${fmtShortNum(m.comments)}`) : null,
        m.shares ? el("span", { class: "vr-rank-metric" }, `转 ${fmtShortNum(m.shares)}`) : null,
        m.followers ? el("span", { class: "vr-rank-metric" }, `粉 ${fmtShortNum(m.followers)}`) : null,
        m.growthPct ? el("span", { class: "vr-rank-metric is-outlier" }, `🔥 ${m.growthPct}`) : null,
      ].filter(Boolean);

      const accNode = el("article", {
        class: "vr-account-card" + (showRankSeal && rankNo <= 3 ? " is-top3" : "") + stateClassesFor(fresh),
        style: { cursor: "pointer" },
        onClick: (ev) => {
          if (ev.target.closest("button, a, .vr-more-wrap")) return;
          openItemAt(i);
        },
      },
        el("div", { class: "vr-account-head" },
          avatarNode,
          el("div", { class: "vr-account-ident" },
            el("div", { class: "vr-account-name-row" },
              showRankSeal ? el("span", { class: `vr-rank-seal is-inline${rankTier}` }, `#${rankNo}`) : null,
              buildFreshnessPill(fresh),
              el("strong", { class: "vr-account-name" }, accName)
            ),
            el("div", { class: "vr-account-sub" },
              it.platform ? el("span", { class: "vr-hotspot-plat" }, CLOUD_PLATFORM_LABELS[it.platform] || it.platform) : null,
              it.category ? el("span", { class: "vr-hotspot-cat" }, `#${it.category}`) : null,
              accHandle && accHandle !== accName ? el("span", { class: "muted", style: { fontSize: "11px" } }, `@${accHandle}`) : null
            )
          )
        ),
        accSummary ? el("p", { class: "vr-hotspot-summary" }, accSummary) : null,
        metricChips.length ? el("div", { class: "vr-rank-card-metrics" }, ...metricChips) : null,
        el("div", { class: "vr-hotspot-acts" },
          buildCloudTrackBtn({ ...it, authorName: accName }),
          buildCloudSaveBtn({ ...it, title: it.title || accName, authorName: accName }, saveKey),
          onSearchTopic
            ? el("button", {
                type: "button",
                class: "btn btn-sm btn-ghost",
                onClick: (ev) => { ev.stopPropagation(); onSearchTopic({ ...it, title: accName }); },
              }, "🔍 搜同款")
            : null
        )
      );
      registerSeenNode(it, accNode);
      accGrid.append(accNode);
    }
    wrap.append(accGrid);
    return { gridEl: accGrid, setCardSize: () => {}, markAllVisibleSeen };
  }

  // Visual content cards using unified shortest-column masonry()
  const gridEl = masonry({
    class: "vr-cloud-masonry",
    dataset: { cardSize: effCardSize },
  });

  const cardEls = [];
  for (let i = 0; i < items.length; i++) {
    const it = items[i];
    const rankNo = it.rank || (i + 1);
    const m = it.metrics || {};
    const lf = computeLowFanSignal(it);
    const fresh = getItemFreshness(it);
    const saveKey = it.id || `${keyPrefix}:${i}`;
    const extLink = resolveExternalPostLink(it);
    const rankTier = rankNo === 1 ? " is-gold" : (rankNo === 2 ? " is-silver" : (rankNo === 3 ? " is-bronze" : ""));

    const saveBtn = buildCloudSaveBtn(it, saveKey);
    const trackInfo = resolveTrackableCloudAuthor(it);
    const ratioCls = cardMediaRatioClass(it);

    const mediaBox = el("div", {
      class: `vr-rank-card-media ${ratioCls}` + (it.coverUrl ? "" : " is-textcover"),
    },
      showRankSeal ? el("span", { class: `vr-rank-seal${rankTier}` }, `#${rankNo}`) : null,
      el("div", { class: "vr-rank-card-tags" },
        !fresh.seen && fresh.isRankNew ? el("span", { class: "vr-rank-tag is-new" }, "🆕 新上榜") : null,
        lf.badge ? el("span", { class: "vr-rank-tag is-lowfan", title: `作者 ${fmtShortNum(lf.followers)} 粉，点赞 ${fmtShortNum(lf.likes)}` }, lf.badge) : null,
        m.growthPct ? el("span", { class: "vr-rank-tag is-surge" }, `🔥 爆发 ${m.growthPct}`) : null,
        it.contentType === "video" ? el("span", { class: "vr-rank-tag" }, "▶ 视频") : null,
        it.platform ? el("span", { class: "vr-rank-tag" }, CLOUD_PLATFORM_LABELS[it.platform] || it.platform) : null
      )
    );
    mountResilientCardImage(mediaBox, it, rankNo, {
      fullRes: false,
      imgClass: "vr-rank-card-img",
      onRelayout: () => gridEl.relayout?.(),
    });

    const metricChips = buildUnifiedMetricChips(it, lf);
    const summaryText = dedupSummaryText(it.title, it.summary);
    const sourceBar = typeof sourceBadgeRenderer === "function" ? sourceBadgeRenderer(it, i) : null;
    const timeBadge = buildTimeBadge(fresh);

    const cardNode = el("article", {
      class: "vr-rank-card" + (showRankSeal && rankNo <= 3 ? " is-top3" : "") + (lf.isLowFan ? " is-lowfan-hit" : "") + stateClassesFor(fresh),
      tabIndex: 0,
      onClick: (ev) => {
        if (ev.target.closest("button, a, input, select, textarea, .vr-more-wrap")) return;
        openItemAt(i);
      },
      onKeydown: (ev) => {
        if (ev.isComposing || ev.keyCode === 229) return;
        if ((ev.key === "Enter" || ev.key === " ") && ev.target === ev.currentTarget) {
          ev.preventDefault();
          openItemAt(i);
        }
      },
    },
      mediaBox,
      el("div", { class: "vr-rank-card-body col" },
        sourceBar,
        el("div", { class: "vr-cloud-card-statebar" },
          buildFreshnessPill(fresh),
          timeBadge
        ),
        el("strong", {
          class: "vr-rank-card-title",
          title: it.title || "",
        }, it.title || `#${rankNo}`),
        summaryText ? el("p", { class: "vr-rank-card-summary" }, summaryText) : null,
        metricChips.length ? el("div", { class: "vr-rank-card-metrics" }, ...metricChips) : null,
        el("div", { class: "vr-rank-card-foot" },
          el("div", { class: "vr-rank-card-author" },
            it.authorName ? el("span", { title: it.authorName }, `@${it.authorName}`) : el("span", null, it.category ? `#${it.category}` : "爆款内容")
          ),
          el("div", { class: "vr-rank-card-acts" },
            saveBtn,
            createViralMoreMenu({
              label: "⋯",
              title: "更多操作",
              btnClass: "btn btn-sm btn-ghost vr-card-more-btn",
              items: [
                trackInfo
                  ? {
                      label: `＋ 追踪作者「${trackInfo.accName.slice(0, 12)}」`,
                      onClick: async () => {
                        try { await trackInfo.track(); } catch (err) { toast(err?.message || "追踪失败"); }
                      },
                    }
                  : null,
                onSearchTopic
                  ? {
                      label: "🔍 搜同款选题",
                      onClick: () => onSearchTopic(it),
                    }
                  : null,
                onFeedTopicSample
                  ? {
                      label: "🧪 喂给选题主编当训练样例",
                      onClick: () => onFeedTopicSample({
                        sourceType: "cloud",
                        sourceId: it.id || "",
                        platform: it.platform || "",
                        title: it.title || "",
                        content: it.summary || "",
                        sourceUrl: it.sourceUrl || it.url || "",
                        coverUrl: it.coverUrl || "",
                      }),
                    }
                  : null,
                extLink
                  ? {
                      label: extLink.label || "↗ 打开原帖",
                      title: extLink.title,
                      onClick: () => openURL(extLink.url),
                    }
                  : null,
              ],
            })
          )
        )
      )
    );
    registerSeenNode(it, cardNode);
    cardEls.push(cardNode);
  }

  gridEl.append(...cardEls);
  wrap.append(gridEl);
  gridEl.relayout?.();
  const gridIO = observeCloudImageRecycling(gridEl);

  return {
    gridEl,
    setCardSize(nextSize) {
      const normalized = normalizeCardSize(nextSize);
      gridEl.dataset.cardSize = normalized;
      gridEl.relayout?.();
    },
    markAllVisibleSeen,
    destroy() {
      gridIO?.disconnect();
    },
  };
}

function makeIdemKey(prefix = "cli") {
  return `${prefix}-${randomId()}`;
}

function cloudPlatformLabel(plat) {
  switch (plat) {
    case "wechat_channels": return "视频号";
    case "xiaohongshu": return "小红书";
    case "douyin": return "抖音";
    default: return "公众号";
  }
}

const VIRAL_AUTO_UNLOCK_KEY = "hw_viral_auto_unlock_v2";

function readViralAutoUnlock() {
  try {
    const v = window.localStorage.getItem(VIRAL_AUTO_UNLOCK_KEY);
    if (v === "0") return false;
    return true;
  } catch {
    return true;
  }
}

function writeViralAutoUnlock(on) {
  try {
    window.localStorage.setItem(VIRAL_AUTO_UNLOCK_KEY, on ? "1" : "0");
  } catch {
    // ignore
  }
}

function cloudLibraryBadge(acc) {
  const tier = acc?.cloudParams?.libraryTier || (acc?.platform === "xiaohongshu" || acc?.platform === "douyin" ? "premium" : "broad");
  return tier === "premium" ? "精选库·次日更新" : "全量库·次日更新";
}

/**
 * Open a transparent pre-flight quote confirmation modal before syncing cloud accounts.
 * Supports optional user-controlled auto-unlock pay-as-you-go mode (#877).
 */
export async function openCloudSyncConfirmModal(cloudAccounts, { onSynced, openWallet } = {}) {
  if (!Array.isArray(cloudAccounts) || !cloudAccounts.length) return;
  const selectedIds = new Set(cloudAccounts.map((a) => a.id));
  let forceRefresh = false;
  let quoteResp = null;
  let quoteErr = "";
  let loadingQuote = true;
  let syncing = false;
  let autoUnlock = readViralAutoUnlock();

  const shell = el("div", { class: "vr-cloud-confirm col", style: { gap: "12px" } });
  const foot = el("div", { class: "vr-add-foot row" });

  async function refreshQuote() {
    const ids = cloudAccounts.filter((a) => selectedIds.has(a.id)).map((a) => a.id);
    if (!ids.length) {
      quoteResp = { enabled: true, balanceCents: quoteResp?.balanceCents ?? 0, totalCents: 0, sufficient: true, items: [] };
      quoteErr = "";
      loadingQuote = false;
      paint();
      return;
    }
    loadingQuote = true;
    quoteErr = "";
    paint();
    try {
      quoteResp = await api("POST", "/api/viral/cloud/quote", {
        accountIds: ids,
        forceRefresh,
      });
    } catch (err) {
      quoteResp = null;
      quoteErr = err?.message || "获取云端报价失败";
    } finally {
      loadingQuote = false;
      paint();
    }
  }

  function paint() {
    clear(shell);
    clear(foot);

    if (quoteErr) {
      const needLogin = /登录|401/.test(quoteErr);
      shell.append(el("div", { class: "vr-cloud-err" }, quoteErr));
      if (needLogin) {
        shell.append(el("div", { class: "muted", style: { fontSize: "12.5px" } }, "请先点击左下角账号区域登录手绘风账号后再使用云端同步。"));
      }
      foot.append(el("button", { type: "button", class: "btn", onClick: () => closeModal() }, "关闭"));
      return;
    }

    const activeAccounts = cloudAccounts.filter((a) => selectedIds.has(a.id));
    const rawItems = Array.isArray(quoteResp?.items) ? quoteResp.items : [];
    const items = rawItems.map((it) => normalizeCloudQuoteItem(it, quoteResp));
    const quoteByAccId = new Map();
    activeAccounts.forEach((acc, idx) => {
      if (items[idx]) quoteByAccId.set(acc.id, items[idx]);
    });

    const totalCents = Number(quoteResp?.totalCents ?? quoteResp?.total_cents ?? 0);
    const balanceCents = Number(quoteResp?.balanceCents ?? quoteResp?.balance_cents ?? 0);
    if (quoteResp) {
      syncViralCloudStatusPatch({
        balanceCents: numOrNull(quoteResp.balanceCents ?? quoteResp.balance_cents),
        trialRemaining: numOrNull(quoteResp.trialRemaining ?? quoteResp.trial_remaining),
        trialTotal: numOrNull(quoteResp.trialTotal ?? quoteResp.trial_total),
      });
    }
    const sufficient = Boolean(quoteResp?.sufficient ?? (totalCents === 0 || balanceCents >= totalCents));
    const enabled = quoteResp ? Boolean(quoteResp.enabled) : true;

    let freeCnt = 0;
    let trialCnt = 0;
    let cacheCnt = 0;
    let missCnt = 0;
    for (const it of items) {
      if (it?.isTrial) trialCnt++;
      else if (it?.isFree) freeCnt++;
      else if (it?.cacheHit) cacheCnt++;
      else missCnt++;
    }

    if (!loadingQuote && quoteResp && !enabled) {
      shell.append(el("div", { class: "vr-cloud-err" }, "云端爆款数据服务暂未开启，请稍后再试。"));
      foot.append(el("button", { type: "button", class: "btn", onClick: () => closeModal() }, "关闭"));
      return;
    }

    shell.append(
      el("div", { class: "vr-cloud-quote-summary" },
        el("div", { class: "vr-cloud-quote-row" },
          el("span", null, `已选云端对标号（${activeAccounts.length} / ${cloudAccounts.length} 个）`),
          el("strong", { style: { fontSize: "16px", color: loadingQuote ? "var(--ink-muted)" : (totalCents === 0 ? "#176037" : "var(--accent)") } },
            loadingQuote ? "核对中…" : (totalCents === 0 ? "¥0.00" : fmtYuanCents(totalCents))
          )
        ),
        !loadingQuote && activeAccounts.length > 0
          ? el("div", { class: "vr-cloud-quote-pills" },
              freeCnt > 0 ? el("span", { class: "vr-cloud-pill is-free" }, `✓ 24h已解锁 ×${freeCnt}`) : null,
              trialCnt > 0 ? el("span", { class: "vr-cloud-pill is-free" }, `✓ 体验抵扣 ×${trialCnt}`) : null,
              cacheCnt > 0 ? el("span", { class: "vr-cloud-pill is-cache" }, `⚡ 缓存半价 ×${cacheCnt}`) : null,
              missCnt > 0 ? el("span", { class: "vr-cloud-pill is-miss" }, `☁ 实时更新 ×${missCnt}`) : null
            )
          : null,
        el("label", { class: "row", style: { gap: "6px", alignItems: "center", fontSize: "12px", cursor: "pointer", marginTop: "2px" } },
          el("input", {
            type: "checkbox",
            checked: autoUnlock,
            disabled: syncing,
            onChange: (e) => {
              autoUnlock = Boolean(e.currentTarget.checked);
              writeViralAutoUnlock(autoUnlock);
            },
          }),
          el("span", null, "小额查询自动打开，免反复弹窗（可在右上角「云端额度」随时关闭）")
        ),
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap", marginTop: "2px" } },
          el("span", { class: "muted", style: { fontSize: "12px" } },
            quoteResp
              ? `通用余额 ${fmtYuanCents(balanceCents)} · 24 小时内重复查看不扣费，失败自动退回`
              : "正在核对 24 小时内缓存状态…"
          ),
          el("label", { class: "row", style: { gap: "5px", alignItems: "center", fontSize: "12px", cursor: "pointer" } },
            el("input", {
              type: "checkbox",
              checked: forceRefresh,
              disabled: loadingQuote || syncing,
              onChange: (e) => {
                forceRefresh = Boolean(e.currentTarget.checked);
                void refreshQuote();
              },
            }),
            el("span", null, "强制拉取最新")
          )
        )
      ),
      el("div", { class: "vr-cloud-acc-list" },
        ...cloudAccounts.map((acc) => {
          const checked = selectedIds.has(acc.id);
          const q = quoteByAccId.get(acc.id);
          const tagText = !checked
            ? "未选中"
            : (loadingQuote || !q
                ? "核对中…"
                : (q.isTrial
                    ? "体验抵扣"
                    : (q.isFree
                        ? "24h复用"
                        : (q.cacheHit ? `缓存半价 ${fmtYuanCents(q.priceCents)}` : `实时更新 ${fmtYuanCents(q.priceCents)}`))));
          const tagCls = !checked ? "" : ((q?.isFree || q?.isTrial) ? "is-free" : (q?.cacheHit ? "is-cache" : "is-miss"));
          return el("label", { class: "vr-cloud-acc-row", style: { cursor: cloudAccounts.length > 1 ? "pointer" : "default", opacity: checked ? 1 : 0.55 } },
            el("div", { class: "row", style: { gap: "8px", alignItems: "center", minWidth: 0, flex: 1 } },
              cloudAccounts.length > 1
                ? el("input", {
                    type: "checkbox",
                    checked,
                    disabled: syncing,
                    onChange: (e) => {
                      if (e.currentTarget.checked) selectedIds.add(acc.id);
                      else selectedIds.delete(acc.id);
                      void refreshQuote();
                    },
                  })
                : null,
              el("span", { class: "vr-cloud-acc-name" }, `${cloudPlatformLabel(acc.platform)} · ${acc.name}`),
              el("span", { class: "vr-cloud-pill", style: { fontSize: "10.5px", padding: "1px 6px" } }, cloudLibraryBadge(acc))
            ),
            el("span", { class: `vr-cloud-pill ${tagCls}` }, tagText)
          );
        })
      )
    );

    if (!loadingQuote && quoteResp && activeAccounts.length > 0 && !sufficient) {
      shell.append(
        el("div", { class: "vr-topup-highlight" },
          el("div", { class: "vr-topup-headline" }, "充 ¥5 通用余额：可查约 100 次爆款，也能用来画图，永不过期"),
          el("div", { class: "vr-topup-sub muted" },
            `本次需 ${fmtYuanCents(totalCents)}，当前通用余额 ${fmtYuanCents(balanceCents)}，充值后即可同步或减少勾选账号。`
          )
        )
      );
      foot.append(
        el("button", { type: "button", class: "btn", onClick: () => closeModal() }, "暂不充值"),
        el("button", {
          type: "button",
          class: "btn btn-primary",
          onClick: () => {
            closeModal();
            openWalletRecharge(openWallet);
          },
        }, "去充 ¥5 通用余额 ↗")
      );
      return;
    }

    const runBtn = el("button", {
      type: "button",
      class: "btn btn-primary",
      disabled: loadingQuote || syncing || !activeAccounts.length || !quoteResp,
      onClick: async () => {
        if (!activeAccounts.length || syncing) return;
        syncing = true;
        runBtn.disabled = true;
        runBtn.textContent = "正在同步云端数据…";
        try {
          const res = await api("POST", "/api/viral/cloud/sync", {
            accountIds: activeAccounts.map((a) => a.id),
            forceRefresh,
          });
          const synced = Number(res?.synced || 0);
          const failed = Number(res?.failed || 0);
          const charged = Number(res?.totalChargedCents || 0);
          const added = (res?.results || []).reduce((sum, r) => sum + Number(r.added || 0), 0);
          syncViralCloudStatusPatch({
            balanceCents: numOrNull(res?.balanceCents ?? res?.balance_cents),
            addSpendCents: charged,
          });
          closeModal();
          const parts = [`已同步 ${synced} 个云端账号`];
          if (added > 0) parts.push(`新增 ${added} 条动态`);
          if (charged >= 10) parts.push(`实扣 ${fmtYuanCents(charged)}`);
          if (failed > 0) parts.push(`${failed} 个未成功`);
          const failures = (res?.results || []).filter((r) => !r?.ok && r?.error).slice(0, 3);
          if (failures.length) parts.push(`原因：${failures.map((r) => `${r.name || "账号"}：${r.error}`).join("；")}`);
          toast(parts.join(" · "));
          if (onSynced) await onSynced(res);
        } catch (err) {
          syncing = false;
          if (isInsufficientCashError(err)) {
            openInsufficientCashModal({ openWallet, err, balanceCents, requiredCents: totalCents });
          } else {
            toast(err?.message || "云端同步失败");
          }
          paint();
        }
      },
    }, loadingQuote
      ? "核对中…"
      : (!activeAccounts.length
          ? "请至少勾选 1 个账号"
          : (totalCents === 0 ? "立即同步" : `确认同步 (${fmtYuanCents(totalCents)})`)));

    foot.append(
      el("button", { type: "button", class: "btn", disabled: syncing, onClick: () => closeModal() }, "取消"),
      runBtn
    );
  }

  paint();
  showModal("☁ 云端对标同步确认", el("div", { class: "col", style: { gap: "12px" } }, shell, foot), [], {
    hideFooter: true,
    className: "modal-works-dir-migrate",
  });
  void refreshQuote();
}

/**
 * Renders the "全网搜索账号" pane inside the "添加对标号" modal (#915).
 * Quiet, frictionless search with zero fee banners or price stacks.
 */
export function renderCloudAccountSearchPane(container, footContainer, { groupInput, initialPlatform, onAccountAdded, openWallet } = {}) {
  clear(container);
  clear(footContainer);

  const SEARCH_PROFILES = [
    { id: "wechat_premium", platform: "wechat_article", libraryTier: "premium", action: "wechat.search_users_premium", label: "公众号 · 精选库", badge: "精选库·次日更新", ph: "输入公众号名称或微信号（如：少数派、量子位）" },
    { id: "wechat_broad", platform: "wechat_article", libraryTier: "broad", action: "wechat.search_users", label: "公众号 · 全量库", badge: "全量库·次日更新", ph: "输入任意长尾公众号名称或微信号" },
    { id: "xhs_premium", platform: "xiaohongshu", libraryTier: "premium", action: "xhs.search_users", label: "小红书 · 精选库", badge: "精选库·次日更新", ph: "输入小红书博主昵称或小红书号" },
    { id: "douyin_premium", platform: "douyin", libraryTier: "premium", action: "douyin.search_users", label: "抖音 · 精选库", badge: "精选库·次日更新", ph: "输入抖音达人昵称或抖音号" },
    { id: "douyin_broad", platform: "douyin", libraryTier: "broad", action: "douyin.search_users_broad", label: "抖音 · 全量库", badge: "全量库·次日更新", ph: "输入任意抖音博主昵称（大盘全量库）" },
    { id: "channels_broad", platform: "wechat_channels", libraryTier: "broad", action: "channels.search_users", label: "视频号 · 全量库", badge: "全量库·次日更新", ph: "输入视频号博主名称关键词" },
  ];
  let profile = SEARCH_PROFILES.find((p) => p.platform === initialPlatform) || SEARCH_PROFILES[0];
  let lastResults = [];
  let searching = false;

  const kwInput = el("input", {
    type: "search",
    class: "input",
    placeholder: profile.ph,
    style: { flex: "1" },
  });
  const noticeSlot = el("div", { class: "col", style: { gap: "6px" } });
  const resultWrap = el("div", { class: "vr-cloud-search-results" });
  const errLine = el("div", { class: "vr-add-error" });

  const searchBtn = el("button", {
    type: "button",
    class: "btn btn-primary btn-sm",
    onClick: () => void runSearch(),
  }, "搜索");

  function currentAction() {
    return profile.action;
  }

  kwInput.addEventListener("keydown", (e) => {
    if (e.isComposing || e.keyCode === 229) return;
    if (e.key === "Enter") {
      e.preventDefault();
      void runSearch();
    }
  });

  function paintResults() {
    clear(resultWrap);
    if (!lastResults.length) return;
    for (const acc of lastResults) {
      const m = acc.metrics || {};
      const addBtn = el("button", {
        type: "button",
        class: "btn btn-primary btn-sm",
        onClick: async () => {
          addBtn.disabled = true;
          addBtn.textContent = "加入中…";
          try {
            const res = await api("POST", "/api/viral/cloud/accounts", {
              platform: acc.platform || profile.platform,
              libraryTier: profile.libraryTier,
              name: acc.name || acc.title || acc.authorName || "",
              account: acc.account || acc.id || "",
              wxId: acc.wxId || "",
              bizInfo: acc.bizInfo || "",
              userId: acc.userId || acc.id || "",
              secUid: acc.secUid || "",
              avatarUrl: acc.avatarUrl || acc.authorAvatar || "",
              bio: acc.bio || acc.summary || "",
              followers: Number(m.followers || 0),
              group: groupInput ? groupInput.value.trim() : "",
              bindPassSlot: false,
            });
            addBtn.textContent = res?.created ? "✓ 已加入" : "✓ 已更新";
            toast(`已加入对标：${acc.name || acc.title || ""}`);
            if (onAccountAdded) await onAccountAdded(res?.account);
          } catch (err) {
            addBtn.disabled = false;
            addBtn.textContent = "＋ 追踪";
            toast(err?.message || "加入失败");
          }
        },
      }, "＋ 追踪");

      const isChannels = (acc.platform || profile.platform) === "wechat_channels";
      const rawId = String(acc.account || acc.userId || acc.id || "").trim();
      const showId = !isChannels && Boolean(rawId) && !/^v2_[0-9a-f]{16,}/i.test(rawId) && !/@finder$/i.test(rawId);
      const metaLineText = [
        showId ? `ID: ${rawId}` : "",
        m.followers ? `${fmtShortNum(m.followers)} 粉` : "",
        m.works ? `${m.works} 作品` : "",
        acc.verifyInfo || "",
      ].filter(Boolean).join(" · ");
      const bioText = String(acc.bio || acc.summary || "").trim();

      resultWrap.append(
        el("div", { class: "vr-cloud-search-card" },
          (acc.avatarUrl || acc.authorAvatar)
            ? el("img", {
                class: "vr-creator-ava",
                style: { width: "36px", height: "36px" },
                src: viralCoverImg(acc.avatarUrl || acc.authorAvatar, 520),
                alt: "",
                "data-local-fallback": "1",
                onError: (e) => {
                  e.currentTarget.replaceWith(el("span", { class: "vr-plat-badge is-wx", style: { position: "static" } }, cloudPlatformLabel(profile.platform)));
                },
              })
            : el("span", { class: "vr-plat-badge is-wx", style: { position: "static" } }, cloudPlatformLabel(profile.platform)),
          el("div", { class: "col", style: { gap: "3px", minWidth: 0, flex: "1" } },
            el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
              el("strong", { style: { fontSize: "13.5px" } }, acc.name || acc.title || (!isChannels ? acc.account : "") || "未命名账号"),
              el("span", { class: "vr-cloud-pill", style: { fontSize: "10.5px", padding: "1px 6px" } }, profile.badge)
            ),
            metaLineText
              ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, metaLineText)
              : null,
            bioText
              ? el("span", { class: "muted vr-cloud-search-bio" }, bioText)
              : (!metaLineText ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, "暂无简介") : null)
          ),
          addBtn
        )
      );
    }
  }

  let lastSearchRetryKey = "";
  let lastSearchRetrySig = "";
  async function runSearch() {
    const kw = kwInput.value.trim();
    if (!kw || searching) return;
    const act = currentAction();
    const sig = `${act}::${kw}`;
    if (!lastSearchRetryKey || lastSearchRetrySig !== sig) {
      lastSearchRetryKey = makeIdemKey("search");
      lastSearchRetrySig = sig;
    }
    searching = true;
    clear(errLine);
    searchBtn.disabled = true;
    searchBtn.textContent = "搜索中…";
    try {
      const res = await api("POST", "/api/viral/cloud/query", {
        action: act,
        params: { keyword: kw, page: 1 },
        idempotencyKey: lastSearchRetryKey,
      });
      lastSearchRetryKey = "";
      lastSearchRetrySig = "";
      const meta = normalizeCloudQueryMeta(res);
      syncViralCloudStatusPatch({
        balanceCents: meta.balanceCents,
        trialRemaining: meta.trialRemaining,
        trialTotal: meta.trialTotal,
        addSpendCents: meta.chargedCents,
      });
      if (meta.chargedCents > 0 && meta.chargedCents < 10 && !hasSeenFirstUseNotice()) {
        clear(noticeSlot);
        const nEl = buildFirstUseNoticeEl();
        if (nEl) noticeSlot.append(nEl);
      }
      lastResults = Array.isArray(res?.items) ? res.items : [];
      if (!lastResults.length) {
        errLine.textContent = res?.emptyMessage || "未找到匹配账号，可以换个简称再试。";
      } else {
        toast(`找到 ${lastResults.length} 个账号`);
      }
      paintResults();
    } catch (err) {
      clear(errLine);
      if (isInsufficientCashError(err)) {
        openInsufficientCashModal({ openWallet, err });
      } else {
        const rawMsg = String(err?.message || "搜索失败");
        const friendlyMsg = /origin web server|cloudflare|bad gateway|gateway time-?out/i.test(rawMsg)
          ? "云端服务暂时波动，请稍后重试"
          : rawMsg;
        errLine.append(
          el("span", null, friendlyMsg),
          " ",
          el("button", {
            type: "button",
            class: "btn-link",
            style: { fontSize: "12px", marginLeft: "6px" },
            onClick: () => void runSearch(),
          }, "↻ 重试")
        );
      }
    } finally {
      searching = false;
      searchBtn.disabled = false;
      searchBtn.textContent = "搜索";
    }
  }

  const platBar = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } });
  function paintPlatBar() {
    clear(platBar);
    for (const p of SEARCH_PROFILES) {
      platBar.append(el("button", {
        type: "button",
        class: "pp-pack-pill" + (profile.id === p.id ? " is-active" : ""),
        onClick: () => {
          if (profile.id === p.id) return;
          profile = p;
          kwInput.placeholder = p.ph;
          lastResults = [];
          errLine.textContent = "";
          paintPlatBar();
          paintResults();
        },
      }, p.label));
    }
  }
  paintPlatBar();

  container.append(
    ...[
      platBar,
      el("div", { class: "row", style: { gap: "8px", alignItems: "center" } }, kwInput, searchBtn),
      noticeSlot,
      groupInput ? el("div", { class: "col", style: { gap: "4px" } }, groupInput) : null,
      errLine,
      resultWrap,
    ].filter(Boolean)
  );

  footContainer.append(
    el("button", { type: "button", class: "btn", onClick: () => closeModal() }, "完成关闭")
  );
  setTimeout(() => kwInput.focus({ preventScroll: true }), 40);
}

/**
 * Renders TAB 2: 🏆 热门榜单 inside the desktop client Viral view.
 */
const HOT_RANKS_STATE_KEY = "handraw_viral_hot_ranks_state";
const HOT_RANKS_CATALOG_KEY = "handraw_viral_hot_ranks_catalog_v1";
const sharedRankMemCache = new Map();
const sharedCachedKeySet = new Set();
let sharedHotRankSelection = null;
let sharedHotRankCatalog = loadSavedHotRankCatalog();
let sharedHotRankCatalogSynced = false;
let sharedHotRankCatalogSyncedDate = "";
let sharedHotRankCatalogSyncedSlot = "";
let sharedHotRankCatalogLastSyncAt = 0;
let sharedHotRankCatalogSyncInFlight = null;
let sharedHotRankAutoFocusedDate = "";

function getTodayCSTDate() {
  const cstDate = new Date(Date.now() + 8 * 3600 * 1000);
  const pad = (n) => String(n).padStart(2, "0");
  return `${cstDate.getUTCFullYear()}-${pad(cstDate.getUTCMonth() + 1)}-${pad(cstDate.getUTCDate())}`;
}

function getCSTCatalogSlot() {
  const cstDate = new Date(Date.now() + 8 * 3600 * 1000);
  const pad = (n) => String(n).padStart(2, "0");
  const day = `${cstDate.getUTCFullYear()}-${pad(cstDate.getUTCMonth() + 1)}-${pad(cstDate.getUTCDate())}`;
  const slot = cstDate.getUTCHours() >= 19 ? "post19" : "pre19";
  return `${day}:${slot}`;
}

function getCatalogDailyFreeDate(cat) {
  return String(cat?.dailyFreeDate ?? cat?.daily_free_date ?? "").trim();
}

function getCatalogDailyFreeBoards(cat) {
  const raw = cat?.dailyFreeBoards ?? cat?.daily_free_boards;
  if (!Array.isArray(raw)) return [];
  const out = [];
  for (const b of raw) {
    if (!b || typeof b !== "object") continue;
    const action = String(b.action || "").trim();
    if (!action) continue;
    const params = (b.params && typeof b.params === "object") ? b.params : null;
    out.push({
      action,
      label: String(b.label || "").trim(),
      shortLabel: String(b.shortLabel ?? b.short_label ?? "").trim(),
      platformKey: String(b.platformKey ?? b.platform_key ?? "").trim(),
      date: String(b.date || params?.date || "").trim(),
      category: String(b.category ?? params?.category ?? "").trim(),
      platform: b.platform ?? params?.platform ?? null,
      cacheKey: String(b.cacheKey ?? b.cache_key ?? "").trim(),
      params,
    });
  }
  return out;
}

function isRankFreeToday(rank, cat) {
  if (!rank || typeof rank !== "object") return false;
  const rawFlag = rank.freeToday ?? rank.free_today;
  if (typeof rawFlag === "boolean") return rawFlag;
  const action = String(rank.action || "").trim();
  if (!action) return false;
  return getCatalogDailyFreeBoards(cat).some((b) => b.action === action);
}

function getRankFreeTodayScope(rank, cat) {
  if (!rank || typeof rank !== "object") return null;
  const rawScope = rank.freeTodayScope ?? rank.free_today_scope;
  if (rawScope && typeof rawScope === "object") {
    return {
      date: String(rawScope.date || "").trim(),
      category: String(rawScope.category ?? "").trim(),
      platform: rawScope.platform ?? null,
      rankType: String(rawScope.rankType ?? rawScope.rank_type ?? "").trim(),
      sort: String(rawScope.sort ?? "").trim(),
      page: rawScope.page ?? null,
      keyword: String(rawScope.keyword ?? "").trim(),
    };
  }
  const board = getCatalogDailyFreeBoards(cat).find((b) => b.action === rank.action);
  if (!board) return null;
  return {
    date: board.date,
    category: board.category,
    platform: board.platform,
    rankType: String(board.params?.rankType ?? board.params?.rank_type ?? "").trim(),
    sort: String(board.params?.sort ?? "").trim(),
    page: board.params?.page ?? null,
    keyword: String(board.params?.keyword ?? "").trim(),
  };
}

function syncCatalogMetaToStatus(cat) {
  if (!cat || typeof cat !== "object") return;
  const tr = numOrNull(cat.trialRemaining ?? cat.trial_remaining);
  const tt = numOrNull(cat.trialTotal ?? cat.trial_total);
  const boards = getCatalogDailyFreeBoards(cat);
  const patch = {};
  if (tr !== null) patch.trialRemaining = tr;
  if (tt !== null) patch.trialTotal = tt;
  if (boards.length > 0) patch.dailyFreeCount = boards.length;
  if (Object.keys(patch).length > 0) syncViralCloudStatusPatch(patch);
}

if (sharedHotRankCatalog && getCatalogDailyFreeDate(sharedHotRankCatalog) === getTodayCSTDate()) {
  syncCatalogMetaToStatus(sharedHotRankCatalog);
}

function loadSavedHotRankCatalog() {
  try {
    const raw = window.localStorage.getItem(HOT_RANKS_CATALOG_KEY);
    if (raw) {
      const parsed = JSON.parse(raw);
      if (parsed && typeof parsed === "object" && Array.isArray(parsed.ranks) && parsed.ranks.length > 0) {
        return parsed;
      }
    }
  } catch {}
  return null;
}

function saveHotRankCatalog(cat) {
  if (!cat || typeof cat !== "object" || !Array.isArray(cat.ranks) || !cat.ranks.length) return;
  try {
    window.localStorage.setItem(HOT_RANKS_CATALOG_KEY, JSON.stringify(cat));
  } catch {}
}

function loadSavedHotRankState() {
  if (sharedHotRankSelection) return { ...sharedHotRankSelection };
  try {
    const raw = window.localStorage.getItem(HOT_RANKS_STATE_KEY) || window.sessionStorage.getItem(HOT_RANKS_STATE_KEY);
    if (raw) {
      const parsed = JSON.parse(raw);
      if (parsed && typeof parsed === "object") {
        sharedHotRankSelection = parsed;
        return { ...parsed };
      }
    }
  } catch {}
  return {};
}

function saveHotRankState(rs) {
  if (!rs?.action) return;
  const snap = {
    action: String(rs.action || ""),
    category: String(rs.category || ""),
    platformId: rs.platformId ?? 2,
    date: String(rs.date || ""),
  };
  sharedHotRankSelection = snap;
  try {
    window.localStorage.setItem(HOT_RANKS_STATE_KEY, JSON.stringify(snap));
  } catch {}
}

function computeSmartDefaultRankDate(action, cat) {
  const act = String(action || "");
  if (act === "rank.wechat_dark_horse") {
    return cat?.defaultMondayDate || cat?.defaultRankDate || "";
  }
  const nowUtcMs = Date.now();
  const cstMs = nowUtcMs + 8 * 3600 * 1000;
  const cstDate = new Date(cstMs);
  const pad = (n) => String(n).padStart(2, "0");
  const fmtCstDay = (d) => `${d.getUTCFullYear()}-${pad(d.getUTCMonth() + 1)}-${pad(d.getUTCDate())}`;
  const todayCST = fmtCstDay(cstDate);
  if (act === "rank.hotspot" || act === "hotspot.top10") {
    return cat?.todayDate || todayCST;
  }
  const yestCST = fmtCstDay(new Date(cstMs - 86400 * 1000));
  const twoDaysAgoCST = fmtCstDay(new Date(cstMs - 2 * 86400 * 1000));
  const cstHour = cstDate.getUTCHours();
  const cstMin = cstDate.getUTCMinutes();
  const beforePublish = cstHour < 18 || (cstHour === 18 && cstMin < 30);
  const srvDef = String(cat?.defaultRankDate || "").trim();
  if (beforePublish) {
    if (srvDef && srvDef < yestCST) return srvDef;
    return twoDaysAgoCST;
  }
  return srvDef || yestCST;
}

const HOT_RANK_PLATFORM_GROUPS = [
  { id: "wechat", label: "公众号" },
  { id: "xhs", label: "小红书" },
  { id: "douyin", label: "抖音" },
  { id: "channels", label: "视频号" },
  { id: "allnet", label: "全网" },
];

function rankPlatformGroupOf(rank) {
  const act = String(rank?.action || "").toLowerCase();
  const plat = String(rank?.platform || "").toLowerCase();
  if (act.startsWith("rank.wechat_") || plat === "wechat_article") return "wechat";
  if (act.startsWith("rank.xhs_") || plat === "xiaohongshu") return "xhs";
  if (act.startsWith("rank.douyin_") || plat === "douyin") return "douyin";
  if (act.startsWith("rank.channels_") || plat === "wechat_channels") return "channels";
  return "allnet";
}

function shortRankPillLabel(rank, groupId) {
  const raw = String(rank?.label || rank?.action || "").trim();
  const prefixes = {
    wechat: ["公众号 ", "公众号"],
    xhs: ["小红书 ", "小红书"],
    douyin: ["抖音 ", "抖音"],
    channels: ["视频号 ", "视频号"],
    allnet: [],
  }[groupId] || [];
  for (const p of prefixes) {
    if (raw.startsWith(p) && raw.length > p.length + 1) {
      return raw.slice(p.length).trim();
    }
  }
  return raw;
}

export function createHotRanksController({
  onSavedToVault,
  onTrackedAccount,
  onOpenRankItem,
  openWallet,
  onSearchTopic,
  onSendToTopicEditor,
  onFeedTopicSample,
  onOpenArchive,
  initialCardSize = "2x",
  initialViewMode = "grid",
  showViewModeSwitcher = false,
  onViewModeChange = null,
} = {}) {
  let recentRankArchives = [];
  let recentArchivesLoaded = false;
  async function loadRecentRankArchives(hostEl) {
    if (recentArchivesLoaded) return;
    recentArchivesLoaded = true;
    try {
      const res = await api("GET", "/api/viral/cloud/archive?sync=0&limit=30");
      recentRankArchives = (Array.isArray(res?.items) ? res.items : [])
        .filter((x) => x.category === "rank" || String(x.action || "").startsWith("rank."))
        .slice(0, 6);
      if (recentRankArchives.length && hostEl?.isConnected) render(hostEl);
    } catch {
      recentArchivesLoaded = false;
    }
  }
  const localMemCache = sharedRankMemCache;
  const cachedKeySet = sharedCachedKeySet;
  const restored = loadSavedHotRankState();
  let userManuallySelected = false;
  let selectionSeq = 0;
  let querySeq = 0;
  let queryAbortCtrl = null;
  let quoteAbortCtrl = null;
  let previewAbortCtrl = null;
  let cacheAbortCtrl = null;

  function abortInFlightRankRequests() {
    for (const ac of [queryAbortCtrl, quoteAbortCtrl, previewAbortCtrl, cacheAbortCtrl]) {
      try { ac?.abort(); } catch {}
    }
    queryAbortCtrl = null;
    quoteAbortCtrl = null;
    previewAbortCtrl = null;
    cacheAbortCtrl = null;
    rankState.querying = false;
    rankState.quoteLoading = false;
    rankState.previewLoading = false;
  }

  const rankState = {
    catalog: sharedHotRankCatalog,
    catalogLoaded: Boolean(sharedHotRankCatalog),
    catalogError: "",
    action: restored.action || "",
    category: restored.category || "",
    platformId: restored.platformId ?? 2,
    date: restored.date || "",
    catExpanded: false,
    cardSize: normalizeCardSize(initialCardSize),
    viewMode: normalizeViewMode(initialViewMode),
    localKeyword: "",
    lowFanFilter: "all",
    clientSort: "default",
    onlyUnseen: false,
    onlyNew: false,
    splitIndex: 0,
    quote: null,
    balanceCents: null,
    quoteLoading: false,
    quoteError: "",
    previewItems: [],
    previewTotalCount: 0,
    previewLoading: false,
    previewLoadedKey: "",
    effectiveDate: "",
    dateFallbackNote: "",
    showFirstUseNotice: false,
    result: null,
    localCache: null, // { hit, fresh, fetchedAt, expiresAt, fromCloudReplay }
    versions: [],
    activeVersionId: "",
    prevItemKeys: [],
    querying: false,
    error: "",
    notice: "",
    autoLoadedKey: "",
    savedKeys: new Set(),
  };

  // Persistent DOM shell refs so local filter input never drops focus (#917)
  let shellWrap = null;
  let navSlotEl = null;
  let noticeSlotEl = null;
  let statusSlotEl = null;
  let toolbarHostEl = null;
  let resultsToolbar = null;
  let gridSlotEl = null;
  let liveGridHandle = null;

  function ensureShell(hostEl) {
    if (!hostEl || !hostEl.isConnected) return false;
    if (shellWrap && shellWrap.parentElement === hostEl) return true;
    clear(hostEl);
    navSlotEl = el("div", { class: "vr-sticky-subnav vr-sticky-subnav-rank" });
    noticeSlotEl = el("div", { class: "col", style: { gap: "6px" } });
    statusSlotEl = el("div", { class: "col" });
    toolbarHostEl = el("div", { class: "col" });
    resultsToolbar = createCloudResultsToolbar({
      initialKeyword: rankState.localKeyword,
      initialLowFan: rankState.lowFanFilter,
      initialSort: rankState.clientSort,
      initialOnlyUnseen: rankState.onlyUnseen,
      initialOnlyNew: rankState.onlyNew,
      initialViewMode: rankState.viewMode,
      showViewModeSwitcher,
      placeholder: "筛当前榜单标题 / 作者…",
      onChange: (next) => {
        rankState.localKeyword = next.keyword;
        rankState.lowFanFilter = next.lowFanFilter;
        rankState.clientSort = next.clientSort;
        rankState.onlyUnseen = Boolean(next.onlyUnseen);
        rankState.onlyNew = Boolean(next.onlyNew);
        rankState.splitIndex = 0;
        renderResultsOnly();
      },
      onMarkAllSeen: () => {
        const rawItems = Array.isArray(rankState.result?.items) ? rankState.result.items : [];
        const marked = markCloudItemsSeen(rawItems);
        if (rankState.onlyUnseen) {
          renderResultsOnly();
        } else {
          liveGridHandle?.markAllVisibleSeen?.();
          resultsToolbar?.patchUnseenCount(0);
        }
        if (marked > 0) inkFeedback(`已标记 ${marked} 条为已看`, { tone: "muted", icon: "none" });
      },
      onViewModeChange: (mode) => {
        const next = normalizeViewMode(mode);
        rankState.viewMode = next;
        renderResultsOnly();
        onViewModeChange?.(next);
      },
      onSendToEditor: onSendToTopicEditor,
    });
    toolbarHostEl.append(resultsToolbar.el);
    toolbarHostEl.hidden = true;
    gridSlotEl = el("div", { class: "col", style: { gap: "10px" } });

    shellWrap = el("div", { class: "vr-rank-view col", style: { gap: "9px" } },
      navSlotEl,
      noticeSlotEl,
      statusSlotEl,
      toolbarHostEl,
      gridSlotEl
    );
    hostEl.append(shellWrap);
    return true;
  }

  function currentRankMeta() {
    return (rankState.catalog?.ranks || []).find((r) => r.action === rankState.action) || null;
  }

  function currentScope() {
    const meta = currentRankMeta();
    if (!meta) return "";
    if (Array.isArray(meta.categories) && meta.categories.length && rankState.category) {
      return String(rankState.category);
    }
    if (Array.isArray(meta.platforms) && meta.platforms.length) {
      return String(rankState.platformId ?? "");
    }
    return "";
  }

  function buildRankCacheKey(action, scope, date) {
    return `${String(action || "").trim()}|${String(scope || "").trim()}|${String(date || "").trim()}`;
  }

  function isLocalCacheFresh(expiresAt) {
    if (!expiresAt) return false;
    const ms = Date.parse(expiresAt);
    return Number.isFinite(ms) && Date.now() < ms;
  }

  function estimateLocalTTLMs(action, rankDate) {
    const today = rankState.catalog?.todayDate || "";
    if (rankDate && today && rankDate < today) return 30 * 24 * 3600 * 1000;
    const low = String(action || "").toLowerCase();
    if (low.includes("surge") || low.includes("hot_search") || low.includes("realtime")) {
      return 30 * 60 * 1000;
    }
    return 12 * 3600 * 1000;
  }

  async function refreshLocalCacheIndex() {
    try {
      const res = await api("GET", "/api/viral/cloud/rank-cache?list=1");
      cachedKeySet.clear();
      for (const it of (res?.items || [])) {
        if (it?.cacheKey) cachedKeySet.add(it.cacheKey);
      }
    } catch {}
  }

  async function fetchRankPreview(hostEl, seq) {
    if (!rankState.action) return;
    const pKey = buildRankCacheKey(rankState.action, currentScope(), rankState.date);
    if (rankState.previewLoadedKey === pKey && !rankState.previewLoading) return;
    try { previewAbortCtrl?.abort(); } catch {}
    const ac = new AbortController();
    previewAbortCtrl = ac;
    rankState.previewLoading = true;
    rankState.previewLoadedKey = pKey;
    render(hostEl);
    try {
      const res = await api("POST", "/api/viral/cloud/rank-preview", {
        action: rankState.action,
        params: currentParams(),
      }, { silentAuth: true, isPrefetch: true, signal: ac.signal });
      if (seq !== selectionSeq || ac.signal.aborted) return;
      const items = Array.isArray(res?.items) ? res.items : [];
      rankState.previewItems = items.slice(0, 5);
      rankState.previewTotalCount = Number(res?.totalCount ?? res?.total_count ?? res?.itemCount ?? items.length) || items.length;
      const effDate = String(res?.effectiveDate ?? res?.effective_date ?? "").trim();
      const fbNote = String(res?.dateFallbackNote ?? res?.date_fallback_note ?? "").trim();
      if (effDate) rankState.effectiveDate = effDate;
      if (fbNote) rankState.dateFallbackNote = fbNote;
      syncViralCloudStatusPatch({
        trialRemaining: numOrNull(res?.trialRemaining ?? res?.trial_remaining),
        trialTotal: numOrNull(res?.trialTotal ?? res?.trial_total),
      });
    } catch (err) {
      if (seq !== selectionSeq || ac.signal.aborted || isAbortError(err)) return;
      rankState.previewItems = [];
      rankState.previewTotalCount = 0;
    } finally {
      if (seq === selectionSeq && previewAbortCtrl === ac) {
        previewAbortCtrl = null;
        rankState.previewLoading = false;
        render(hostEl);
      }
    }
  }

  async function activateCurrentSelection(hostEl, { versionId = "" } = {}) {
    if (!rankState.action) return;
    saveHotRankState(rankState);
    const seq = ++selectionSeq;
    abortInFlightRankRequests();
    const scope = currentScope();
    const key = buildRankCacheKey(rankState.action, scope, rankState.date);
    rankState.previewItems = [];
    rankState.previewTotalCount = 0;
    rankState.previewLoading = false;
    rankState.previewLoadedKey = "";
    rankState.effectiveDate = "";
    rankState.dateFallbackNote = "";
    rankState.splitIndex = 0;

    // L1: instant in-memory cache hit (0ms) when opening default latest version
    if (!versionId) {
      const mem = localMemCache.get(key);
      if (mem?.result) {
        const freshNow = isLocalCacheFresh(mem.expiresAt);
        rankState.result = mem.result;
        rankState.localCache = {
          hit: true,
          fresh: freshNow,
          fetchedAt: mem.fetchedAt,
          expiresAt: mem.expiresAt,
          fromCloudReplay: Boolean(mem.fromCloudReplay),
        };
        rankState.versions = Array.isArray(mem.versions) ? mem.versions : [];
        rankState.activeVersionId = mem.versionId || (rankState.versions[0]?.id || "");
        rankState.prevItemKeys = Array.isArray(mem.prevItemKeys) ? mem.prevItemKeys : [];
        rankState.quote = null;
        rankState.quoteLoading = false;
        rankState.quoteError = "";
        rankState.error = "";
        rankState.notice = "";
        render(hostEl);
        if (!freshNow) {
          void fetchQuote(hostEl, { allowAutoLoad: false, silent: true });
        }
        return;
      }
    }

    // L2: local SQLite 180-day archive lookup (<2ms, survives app restarts & offline)
    const ac = new AbortController();
    cacheAbortCtrl = ac;
    try {
      const qs = new URLSearchParams({ key });
      if (versionId) qs.set("versionId", versionId);
      const res = await api("GET", `/api/viral/cloud/rank-cache?${qs.toString()}`, undefined, { signal: ac.signal });
      if (seq !== selectionSeq || ac.signal.aborted) return;
      if (res?.hit && res?.result) {
        const freshNow = Boolean(res.fresh) && isLocalCacheFresh(res.expiresAt);
        const entry = {
          result: res.result,
          fetchedAt: res.fetchedAt || "",
          expiresAt: res.expiresAt || "",
          versionId: res.versionId || "",
          versions: Array.isArray(res.versions) ? res.versions : [],
          prevItemKeys: Array.isArray(res.prevItemKeys) ? res.prevItemKeys : [],
          fromCloudReplay: false,
        };
        if (!versionId) localMemCache.set(key, entry);
        cachedKeySet.add(key);
        rankState.result = entry.result;
        rankState.localCache = {
          hit: true,
          fresh: freshNow,
          fetchedAt: entry.fetchedAt,
          expiresAt: entry.expiresAt,
          fromCloudReplay: false,
        };
        rankState.versions = entry.versions;
        rankState.activeVersionId = entry.versionId;
        rankState.prevItemKeys = entry.prevItemKeys;
        rankState.quote = null;
        rankState.quoteLoading = false;
        rankState.quoteError = "";
        rankState.error = "";
        rankState.notice = "";
        render(hostEl);
        if (!freshNow) {
          void fetchQuote(hostEl, { allowAutoLoad: false, silent: true });
        }
        return;
      }
    } catch (err) {
      if (seq !== selectionSeq || ac.signal.aborted || isAbortError(err)) return;
    } finally {
      if (cacheAbortCtrl === ac) cacheAbortCtrl = null;
    }

    if (seq !== selectionSeq) return;
    rankState.localCache = null;
    rankState.versions = [];
    rankState.activeVersionId = "";
    rankState.prevItemKeys = [];
    void fetchQuote(hostEl);
  }

  function currentParams() {
    const meta = currentRankMeta();
    if (!meta) return {};
    const p = {};
    if (rankState.date) p.date = rankState.date;
    if (Array.isArray(meta.categories) && meta.categories.length && rankState.category) {
      p.category = rankState.category;
    }
    if (Array.isArray(meta.platforms) && meta.platforms.length) {
      p.platform = rankState.platformId;
    }
    return p;
  }

  function computeDailyFreeScopeStatus(meta, cat, q, state) {
    const boardFreeToday = Boolean(isRankFreeToday(meta, cat) || q?.freeToday);
    if (!boardFreeToday) {
      return { boardFreeToday: false, isExactMatch: false, scope: null, scopeLabel: "" };
    }
    const rawQScope = q?.freeTodayScope && typeof q.freeTodayScope === "object" ? q.freeTodayScope : null;
    const scope = rawQScope
      ? {
          date: String(rawQScope.date || "").trim(),
          category: String(rawQScope.category ?? "").trim(),
          platform: rawQScope.platform ?? null,
          rankType: String(rawQScope.rankType ?? rawQScope.rank_type ?? "").trim(),
          sort: String(rawQScope.sort ?? "").trim(),
          page: rawQScope.page ?? null,
          keyword: String(rawQScope.keyword ?? "").trim(),
        }
      : getRankFreeTodayScope(meta, cat);

    let scopeLabel = "总榜";
    if (scope?.category) {
      scopeLabel = scope.category;
    } else if (scope?.platform !== null && scope?.platform !== undefined && scope?.platform !== "" && Array.isArray(meta?.platforms)) {
      const matchedPlat = meta.platforms.find((p) => String(p.id) === String(scope.platform) || p.label === String(scope.platform));
      if (matchedPlat?.label) scopeLabel = matchedPlat.label;
    }

    if (q && typeof q.freeTodayExactMatch === "boolean") {
      return {
        boardFreeToday: true,
        isExactMatch: Boolean(q.freeTodayExactMatch || q.billingMode === "free_public_cache"),
        scope,
        scopeLabel,
      };
    }

    let isExactMatch = true;
    if (scope) {
      if (Array.isArray(meta?.categories) && meta.categories.length && scope.category) {
        if (String(state.category || "").trim() !== scope.category) isExactMatch = false;
      }
      if (Array.isArray(meta?.platforms) && meta.platforms.length && scope.platform !== null && scope.platform !== undefined && scope.platform !== "") {
        const matchedScopePlat = meta.platforms.find((p) => String(p.id) === String(scope.platform) || p.label === String(scope.platform));
        const expectedPlatId = matchedScopePlat ? String(matchedScopePlat.id) : String(scope.platform).trim();
        if (String(state.platformId ?? "").trim() !== expectedPlatId) isExactMatch = false;
      }
      const expectedDate = scope.date || computeSmartDefaultRankDate(meta?.action, cat);
      if (expectedDate && state.date && String(state.date).trim() !== expectedDate) {
        isExactMatch = false;
      }
    }
    return { boardFreeToday: true, isExactMatch, scope, scopeLabel };
  }

  function applyDailyFreeBoard(board, cat) {
    if (!board?.action) return false;
    const ranks = Array.isArray(cat?.ranks) ? cat.ranks : [];
    const rank = ranks.find((r) => r.action === board.action);
    if (!rank) return false;
    applyRankDefaults(rank, cat);
    const scope = getRankFreeTodayScope(rank, cat) || {};
    const scopeDate = String(board.date || scope.date || board.params?.date || "").trim();
    const scopeCategory = String(board.category ?? scope.category ?? board.params?.category ?? "").trim();
    const scopePlatform = board.platform ?? scope.platform ?? board.params?.platform ?? null;
    if (scopeDate) rankState.date = scopeDate;
    if (Array.isArray(rank.categories) && rank.categories.length && scopeCategory) {
      rankState.category = scopeCategory;
    }
    if (Array.isArray(rank.platforms) && rank.platforms.length && scopePlatform !== null && scopePlatform !== undefined && scopePlatform !== "") {
      const numPlat = Number(scopePlatform);
      const matched = rank.platforms.find((p) => String(p.id) === String(scopePlatform) || p.id === numPlat || p.label === String(scopePlatform));
      if (matched) rankState.platformId = matched.id;
      else if (Number.isFinite(numPlat)) rankState.platformId = numPlat;
    }
    saveHotRankState(rankState);
    return true;
  }

  function maybeAutoFocusDailyFreeBoard(cat, { allowFreshDefault = false } = {}) {
    if (userManuallySelected) return false;
    const todayCST = getTodayCSTDate();
    if (sharedHotRankAutoFocusedDate === todayCST) return false;
    const boards = getCatalogDailyFreeBoards(cat);
    if (!boards.length) return false;
    const catDate = getCatalogDailyFreeDate(cat);
    if (!allowFreshDefault && catDate && catDate !== todayCST) return false;

    const ranks = Array.isArray(cat?.ranks) ? cat.ranks : [];
    const curMeta = ranks.find((r) => r.action === rankState.action) || null;
    if (curMeta && isRankFreeToday(curMeta, cat)) {
      const curStatus = computeDailyFreeScopeStatus(curMeta, cat, null, rankState);
      if (curStatus.isExactMatch) {
        sharedHotRankAutoFocusedDate = todayCST;
        return false;
      }
      const matchingBoard = boards.find((b) => b.action === curMeta.action)
        || { action: curMeta.action, ...(curStatus.scope || {}) };
      const snapped = applyDailyFreeBoard(matchingBoard, cat);
      if (snapped) sharedHotRankAutoFocusedDate = todayCST;
      return snapped;
    }
    const targetBoard = boards.find((b) => {
      const r = ranks.find((x) => x.action === b.action);
      return Boolean(r && r.enabled);
    }) || boards.find((b) => ranks.some((x) => x.action === b.action));
    if (!targetBoard) return false;
    const switched = applyDailyFreeBoard(targetBoard, cat);
    if (switched) sharedHotRankAutoFocusedDate = todayCST;
    return switched;
  }

  function normalizeSelectionWithCatalog(res, { allowAutoFocus = false } = {}) {
    syncCatalogMetaToStatus(res);
    const ranks = Array.isArray(res?.ranks) ? res.ranks : [];
    const savedRank = rankState.action ? ranks.find((r) => r.action === rankState.action) : null;
    if (savedRank) {
      if (Array.isArray(savedRank.categories) && savedRank.categories.length) {
        if (!rankState.category || !savedRank.categories.includes(rankState.category)) {
          const scope = isRankFreeToday(savedRank, res) ? getRankFreeTodayScope(savedRank, res) : null;
          rankState.category = (scope?.category && savedRank.categories.includes(scope.category))
            ? scope.category
            : (savedRank.defaultCategory || savedRank.categories[0] || "");
        }
      }
      if (Array.isArray(savedRank.platforms) && savedRank.platforms.length) {
        if (!savedRank.platforms.some((p) => p.id === rankState.platformId)) {
          const scope = isRankFreeToday(savedRank, res) ? getRankFreeTodayScope(savedRank, res) : null;
          const matchedPlat = scope?.platform !== null && scope?.platform !== undefined && scope?.platform !== ""
            ? savedRank.platforms.find((p) => String(p.id) === String(scope.platform) || p.label === String(scope.platform))
            : null;
          rankState.platformId = matchedPlat?.id ?? savedRank.defaultPlatform ?? savedRank.platforms[0]?.id ?? 2;
        }
      }
      if (!rankState.date) {
        const scope = isRankFreeToday(savedRank, res) ? getRankFreeTodayScope(savedRank, res) : null;
        rankState.date = scope?.date || computeSmartDefaultRankDate(savedRank.action, res);
      }
    } else {
      const first = ranks.find((r) => r.enabled) || ranks[0];
      if (first) applyRankDefaults(first, res);
    }
    if (allowAutoFocus) {
      maybeAutoFocusDailyFreeBoard(res, { allowFreshDefault: false });
    }
  }

  async function refreshCatalogInBackground(hostEl, { force = false } = {}) {
    const todayCST = getTodayCSTDate();
    const cstSlot = getCSTCatalogSlot();
    const cachedDate = getCatalogDailyFreeDate(rankState.catalog);
    const crossDayOrSlotStale = Boolean(
      force
      || (cachedDate ? cachedDate !== todayCST : sharedHotRankCatalogSyncedDate !== todayCST)
      || sharedHotRankCatalogSyncedSlot !== cstSlot
    );
    const syncedThisSlot = sharedHotRankCatalogSynced && sharedHotRankCatalogSyncedSlot === cstSlot;
    if (!force && syncedThisSlot && !crossDayOrSlotStale) return;
    if (!force && syncedThisSlot && crossDayOrSlotStale && (Date.now() - sharedHotRankCatalogLastSyncAt) < 60000) return;
    if (sharedHotRankCatalogSyncInFlight) return;

    sharedHotRankCatalogSyncInFlight = (async () => {
      try {
        const fresh = await api("GET", "/api/viral/cloud/catalog");
        if (!fresh || !Array.isArray(fresh.ranks) || !fresh.ranks.length) {
          sharedHotRankCatalogSynced = false;
          return;
        }
        const prevSig = JSON.stringify(rankState.catalog || null);
        const nextSig = JSON.stringify(fresh);
        sharedHotRankCatalog = fresh;
        sharedHotRankCatalogSynced = true;
        sharedHotRankCatalogSyncedDate = todayCST;
        sharedHotRankCatalogSyncedSlot = cstSlot;
        sharedHotRankCatalogLastSyncAt = Date.now();
        saveHotRankCatalog(fresh);
        syncCatalogMetaToStatus(fresh);
        rankState.catalog = fresh;
        const autoSwitched = maybeAutoFocusDailyFreeBoard(fresh, { allowFreshDefault: true });
        if (autoSwitched && hostEl?.isConnected) {
          render(hostEl);
          void activateCurrentSelection(hostEl);
          return;
        }
        if (prevSig !== nextSig && hostEl?.isConnected) {
          render(hostEl);
        }
      } catch {
        sharedHotRankCatalogSynced = false;
      } finally {
        sharedHotRankCatalogSyncInFlight = null;
      }
    })();
    await sharedHotRankCatalogSyncInFlight;
  }

  let activeHostEl = null;

  function isCurrentlyInsufficient() {
    const q = rankState.quote;
    return Boolean(q && !q.isFree && !q.isTrial && !q.affordable);
  }

  async function loadCatalog(hostEl, force = false) {
    activeHostEl = hostEl;
    if (rankState.catalogLoaded && rankState.catalog && !force) {
      normalizeSelectionWithCatalog(rankState.catalog, { allowAutoFocus: true });
      render(hostEl);
      const tasks = [];
      if (cachedKeySet.size === 0) {
        tasks.push(
          refreshLocalCacheIndex().then(() => {
            if (cachedKeySet.size > 0 && hostEl?.isConnected) render(hostEl);
          })
        );
      }
      if (rankState.action && !rankState.result && !rankState.quoteLoading) {
        if (!rankState.quote) {
          tasks.push(activateCurrentSelection(hostEl));
        } else if (isCurrentlyInsufficient()) {
          tasks.push(fetchQuote(hostEl));
        }
      }
      void refreshCatalogInBackground(hostEl);
      if (tasks.length) await Promise.all(tasks);
      return;
    }
    rankState.catalogError = "";
    render(hostEl);
    try {
      const [res] = await Promise.all([
        api("GET", "/api/viral/cloud/catalog"),
        refreshLocalCacheIndex(),
      ]);
      sharedHotRankCatalog = res;
      sharedHotRankCatalogSynced = true;
      sharedHotRankCatalogSyncedDate = getTodayCSTDate();
      sharedHotRankCatalogSyncedSlot = getCSTCatalogSlot();
      sharedHotRankCatalogLastSyncAt = Date.now();
      saveHotRankCatalog(res);
      syncCatalogMetaToStatus(res);
      rankState.catalog = res;
      rankState.catalogLoaded = true;
      normalizeSelectionWithCatalog(res, { allowAutoFocus: false });
      maybeAutoFocusDailyFreeBoard(res, { allowFreshDefault: true });
      render(hostEl);
      if (rankState.action) await activateCurrentSelection(hostEl);
    } catch (err) {
      rankState.catalogLoaded = true;
      rankState.catalogError = err?.message || "读取热门榜单目录失败";
      render(hostEl);
    }
  }

  function applyRankDefaults(rank, cat) {
    const scope = isRankFreeToday(rank, cat) ? getRankFreeTodayScope(rank, cat) : null;
    rankState.action = rank.action;
    if (scope?.category && Array.isArray(rank.categories) && rank.categories.includes(scope.category)) {
      rankState.category = scope.category;
    } else {
      rankState.category = rank.defaultCategory || rank.categories?.[0] || "";
    }
    if (scope?.platform !== null && scope?.platform !== undefined && scope?.platform !== "" && Array.isArray(rank.platforms) && rank.platforms.length) {
      const numPlat = Number(scope.platform);
      const matched = rank.platforms.find((p) => String(p.id) === String(scope.platform) || p.id === numPlat || p.label === String(scope.platform));
      rankState.platformId = matched ? matched.id : (Number.isFinite(numPlat) ? numPlat : (rank.defaultPlatform || rank.platforms?.[0]?.id || 2));
    } else {
      rankState.platformId = rank.defaultPlatform || rank.platforms?.[0]?.id || 2;
    }
    rankState.date = scope?.date || computeSmartDefaultRankDate(rank.action, cat);
    rankState.catExpanded = false;
    rankState.result = null;
    rankState.localCache = null;
    rankState.quote = null;
    rankState.previewItems = [];
    rankState.previewTotalCount = 0;
    rankState.previewLoading = false;
    rankState.previewLoadedKey = "";
    rankState.effectiveDate = "";
    rankState.dateFallbackNote = "";
    rankState.error = "";
    rankState.notice = "";
    rankState.autoLoadedKey = "";
    rankState.onlyNew = false;
    rankState.splitIndex = 0;
    saveHotRankState(rankState);
  }

  async function hydrateFromCloudArchive(hostEl, requestId, seq) {
    if (!requestId) return;
    const key = buildRankCacheKey(rankState.action, currentScope(), rankState.date);
    try {
      const rep = await api("GET", `/api/viral/cloud/archive/replay?requestId=${encodeURIComponent(requestId)}&cacheKey=${encodeURIComponent(key)}`);
      if (seq !== selectionSeq || !rep?.hit || !rep?.result) return;
      const freshNow = Boolean(rep.fresh) && isLocalCacheFresh(rep.expiresAt);
      const entry = {
        result: rep.result,
        fetchedAt: rep.fetchedAt || "",
        expiresAt: rep.expiresAt || "",
        versionId: rep.versionId || "",
        versions: Array.isArray(rep.versions) ? rep.versions : [],
        prevItemKeys: Array.isArray(rep.prevItemKeys) ? rep.prevItemKeys : [],
        fromCloudReplay: true,
      };
      localMemCache.set(key, entry);
      cachedKeySet.add(key);
      rankState.result = entry.result;
      rankState.localCache = {
        hit: true,
        fresh: freshNow,
        fetchedAt: entry.fetchedAt,
        expiresAt: entry.expiresAt,
        fromCloudReplay: true,
      };
      rankState.versions = entry.versions;
      rankState.activeVersionId = entry.versionId;
      rankState.prevItemKeys = entry.prevItemKeys;
      render(hostEl);
    } catch {}
  }

  async function fetchQuote(hostEl, { allowAutoLoad = true, silent = false } = {}) {
    if (!rankState.action) return;
    const seq = selectionSeq;
    try { quoteAbortCtrl?.abort(); } catch {}
    const ac = new AbortController();
    quoteAbortCtrl = ac;
    if (!silent) {
      rankState.quoteLoading = true;
      rankState.quoteError = "";
      render(hostEl);
    }
    try {
      const res = await api("POST", "/api/viral/cloud/quote", {
        action: rankState.action,
        params: currentParams(),
      }, { silentAuth: true, signal: ac.signal });
      if (seq !== selectionSeq || ac.signal.aborted) return;
      const q = normalizeCloudQuoteItem(res?.items?.[0], res);
      rankState.quote = q;
      rankState.balanceCents = q?.balanceCents ?? numOrNull(res?.balanceCents ?? res?.balance_cents);
      if (q) {
        syncViralCloudStatusPatch({
          balanceCents: rankState.balanceCents,
          trialRemaining: q.trialRemaining,
          trialTotal: q.trialTotal,
        });
        if (q.effectiveDate) rankState.effectiveDate = q.effectiveDate;
        if (q.dateFallbackNote) rankState.dateFallbackNote = q.dateFallbackNote;
        const liveScopeDate = String(q.freeTodayScope?.date || "").trim();
        const cachedScopeDate = String(getRankFreeTodayScope(currentRankMeta(), rankState.catalog)?.date || "").trim();
        if (liveScopeDate && cachedScopeDate && liveScopeDate !== cachedScopeDate) {
          void refreshCatalogInBackground(hostEl, { force: true });
        }
      }
      rankState.quoteLoading = false;
      render(hostEl);
      if (!rankState.result && q && !q.isFree && q.userArchive?.available && q.userArchive?.latestRequestId) {
        void hydrateFromCloudArchive(hostEl, q.userArchive.latestRequestId, seq);
        return;
      }
      if (!allowAutoLoad) return;
      const autoOn = readViralAutoUnlock();
      const curFreeStatus = computeDailyFreeScopeStatus(currentRankMeta(), rankState.catalog, q, rankState);
      const isFreeBoardScopeExit = Boolean(curFreeStatus.boardFreeToday && !curFreeStatus.isExactMatch);
      const canAutoLoadFree = Boolean(q && q.enabled && q.isFree && !q.isTrial);
      const canAutoLoadMicro = Boolean(
        autoOn
        && !isFreeBoardScopeExit
        && q
        && q.enabled
        && !q.isFree
        && !q.isTrial
        && q.affordable
        && q.priceCents < 10
        && isWithinDailyCloudBudget(q.priceCents)
      );
      if (canAutoLoadFree || canAutoLoadMicro) {
        const loadKey = `${q.cacheKey || rankState.action}:${q.snapshotId || "live"}:${q.isFree ? "free" : "auto"}`;
        if (rankState.autoLoadedKey !== loadKey) {
          rankState.autoLoadedKey = loadKey;
          void runQuery(hostEl, false, true);
        }
      } else if (!rankState.result) {
        void fetchRankPreview(hostEl, seq);
      }
    } catch (err) {
      if (seq !== selectionSeq || ac.signal.aborted || isAbortError(err)) return;
      rankState.quoteLoading = false;
      if (!silent) {
        rankState.quote = null;
        rankState.quoteError = err?.message || "获取榜单状态失败";
      }
      render(hostEl);
      if (!rankState.result) {
        void fetchRankPreview(hostEl, seq);
      }
    } finally {
      if (quoteAbortCtrl === ac) quoteAbortCtrl = null;
    }
  }

  async function runQuery(hostEl, forceRefresh = false, silentNotice = false) {
    if (!rankState.action) return;
    const reqSelSeq = selectionSeq;
    const q = rankState.quote;
    if (!forceRefresh && q && q.isTrial) {
      const remTxt = q.trialRemaining !== null ? `（当前剩余 ${q.trialRemaining} 次）` : "";
      const ok = await confirmModal({
        title: "确认使用体验额度解锁",
        message: `本次查询将消耗 1 次活动体验额度${remTxt}，24 小时内重复查看不重复消耗。`,
        tone: "billing",
        confirmText: "确认使用 1 次体验",
      });
      if (!ok || reqSelSeq !== selectionSeq) return;
    } else if (!forceRefresh && q && !q.isFree) {
      if (!q.affordable) {
        openInsufficientCashModal({
          openWallet,
          balanceCents: rankState.balanceCents,
          requiredCents: q.priceCents,
        });
        return;
      }
      const overBudget = !isWithinDailyCloudBudget(q.priceCents);
      if (q.priceCents >= 20 || overBudget) {
        const ok = await confirmModal({
          title: overBudget ? "已达今日云端预算上限" : "确认解锁榜单",
          message: overBudget
            ? "本次查询将超出今日预算上限，是否仍要继续？"
            : `解锁当前榜单预计 ${fmtYuanCents(q.priceCents)}，24 小时内重复查看不扣费。`,
          tone: "billing",
          confirmText: `确认解锁 (${fmtYuanCents(q.priceCents)})`,
        });
        if (!ok || reqSelSeq !== selectionSeq) return;
      }
    }
    try { queryAbortCtrl?.abort(); } catch {}
    const ac = new AbortController();
    queryAbortCtrl = ac;
    const myQuerySeq = ++querySeq;
    const reqAction = rankState.action;
    const reqScope = currentScope();
    const reqDate = rankState.date;
    const reqParams = currentParams();

    rankState.querying = true;
    rankState.error = "";
    if (!silentNotice) rankState.notice = "";
    render(hostEl);
    try {
      const res = await api("POST", "/api/viral/cloud/query", {
        action: reqAction,
        params: reqParams,
        forceRefresh,
        idempotencyKey: makeIdemKey("rank"),
      }, { signal: ac.signal });
      const meta = normalizeCloudQueryMeta(res);
      // Always keep wallet status fresh even if user switched tabs while request was in flight
      syncViralCloudStatusPatch({
        balanceCents: meta.balanceCents,
        trialRemaining: meta.trialRemaining,
        trialTotal: meta.trialTotal,
        addSpendCents: meta.chargedCents,
      });
      const nowIso = new Date().toISOString();
      const effRankDate = meta.effectiveDate || reqDate;
      const expIso = new Date(Date.now() + estimateLocalTTLMs(reqAction, effRankDate)).toISOString();
      const cacheKey = buildRankCacheKey(reqAction, reqScope, reqDate);
      const effCacheKey = buildRankCacheKey(reqAction, reqScope, effRankDate);
      // Store result into cache under the requested board key so switching back is instant,
      // but NEVER overwrite active UI state if user already switched to another board!
      const isStale = reqSelSeq !== selectionSeq || myQuerySeq !== querySeq || ac.signal.aborted;
      let refreshedVersions = isStale ? [] : rankState.versions;
      let refreshedVid = "";
      let refreshedPrevKeys = [];
      if (!isStale) {
        try {
          const latestMeta = await api("GET", `/api/viral/cloud/rank-cache?key=${encodeURIComponent(effCacheKey)}`, undefined, { signal: ac.signal });
          if (reqSelSeq !== selectionSeq || myQuerySeq !== querySeq || ac.signal.aborted) return;
          if (latestMeta?.hit) {
            refreshedVersions = Array.isArray(latestMeta.versions) ? latestMeta.versions : [];
            refreshedVid = latestMeta.versionId || "";
            refreshedPrevKeys = Array.isArray(latestMeta.prevItemKeys) ? latestMeta.prevItemKeys : [];
          }
        } catch {}
      }
      const memEntry = {
        result: res,
        fetchedAt: nowIso,
        expiresAt: expIso,
        versionId: refreshedVid,
        versions: refreshedVersions,
        prevItemKeys: refreshedPrevKeys,
      };
      localMemCache.set(cacheKey, memEntry);
      if (effCacheKey !== cacheKey) localMemCache.set(effCacheKey, memEntry);
      cachedKeySet.add(cacheKey);
      cachedKeySet.add(effCacheKey);

      if (reqSelSeq !== selectionSeq || myQuerySeq !== querySeq || ac.signal.aborted) return;
      rankState.result = res;
      if (meta.effectiveDate) rankState.effectiveDate = meta.effectiveDate;
      if (meta.dateFallbackNote) rankState.dateFallbackNote = meta.dateFallbackNote;
      rankState.localCache = { hit: true, fresh: true, fetchedAt: nowIso, expiresAt: expIso };
      rankState.versions = refreshedVersions;
      rankState.activeVersionId = refreshedVid;
      rankState.prevItemKeys = refreshedPrevKeys;
      if (meta.balanceCents !== null) {
        rankState.balanceCents = meta.balanceCents;
      }
      if (meta.chargedCents > 0 && meta.chargedCents < 10 && !hasSeenFirstUseNotice()) {
        rankState.showFirstUseNotice = true;
      }
      rankState.querying = false;
      render(hostEl);
      void fetchQuote(hostEl, { allowAutoLoad: false, silent: true });
    } catch (err) {
      if (reqSelSeq !== selectionSeq || myQuerySeq !== querySeq || ac.signal.aborted || isAbortError(err)) return;
      rankState.querying = false;
      if (isInsufficientCashError(err)) {
        openInsufficientCashModal({
          openWallet,
          err,
          balanceCents: rankState.balanceCents,
          requiredCents: rankState.quote?.priceCents ?? null,
        });
      } else {
        rankState.error = err?.message || "榜单拉取失败";
      }
      render(hostEl);
    } finally {
      if (queryAbortCtrl === ac) queryAbortCtrl = null;
    }
  }

  function renderResultsOnly() {
    if (!gridSlotEl || !gridSlotEl.isConnected || !rankState.result) return;
    withPreservedScroll(() => {
      const meta = currentRankMeta();
      const rawItems = Array.isArray(rankState.result?.items) ? rankState.result.items : [];
      const prevSet = toPrevKeySet(rankState.prevItemKeys);
      const stats = computeCloudToolbarStats(rawItems, prevSet);
      if (stats.newCount === 0 && rankState.onlyNew) {
        rankState.onlyNew = false;
      }

      const visibleItems = filterAndSortCloudItems(rawItems, {
        keyword: rankState.localKeyword,
        lowFanFilter: rankState.lowFanFilter,
        clientSort: rankState.clientSort,
        onlyUnseen: rankState.onlyUnseen,
        onlyNew: rankState.onlyNew,
        prevItemKeys: prevSet,
      });
      const exportTitle = [meta?.label || "热门榜单", rankState.category, rankState.date].filter(Boolean).join("_");
      if (resultsToolbar) {
        resultsToolbar.update({
          totalCount: stats.totalCount,
          visibleCount: visibleItems.length,
          lowFanCount: stats.lowFanCount,
          amateurCount: stats.amateurCount,
          unseenCount: stats.unseenCount,
          newCount: stats.newCount,
          hasFollowers: stats.hasFollowers,
          hasPublishTime: stats.hasPublishTime,
          lowFanFilter: rankState.lowFanFilter,
          clientSort: rankState.clientSort,
          onlyUnseen: rankState.onlyUnseen,
          onlyNew: rankState.onlyNew,
          viewMode: rankState.viewMode,
          exportTitle,
          visibleItems,
        });
      }

      clear(gridSlotEl);
      liveGridHandle = renderCloudCardsGrid(gridSlotEl, visibleItems, {
        savedKeys: rankState.savedKeys,
        keyPrefix: rankState.action,
        source: "ranks",
        cardSize: rankState.cardSize,
        viewMode: rankState.viewMode,
        clientSort: rankState.clientSort,
        selectedIndex: rankState.splitIndex,
        onSelectIndex: (idx) => { rankState.splitIndex = idx; },
        emptyText: rawItems.length > 0
          ? "当前本地筛排条件下暂无匹配条目，可点击右上「× 重置」恢复全部。"
          : "该日期 / 分类下暂无上榜数据，可尝试切换日期或分类。",
        showRankSeal: rankState.clientSort === "default",
        prevItemKeys: prevSet,
        hideTopSendBtn: true,
        onSeenChanged: () => {
          const nextUnseen = rawItems.filter((it) => !isCloudItemSeen(it)).length;
          resultsToolbar?.patchUnseenCount(nextUnseen);
        },
        onSavedToVault,
        onTrackedAccount,
        onOpenRankItem,
        onSearchTopic,
        onSendToTopicEditor,
        onFeedTopicSample,
      });
    });
  }

  function render(hostEl) {
    if (!hostEl || !hostEl.isConnected) return;

    if (!rankState.catalogLoaded) {
      shellWrap = null;
      clear(hostEl);
      hostEl.append(el("div", { class: "vr-rank-empty muted" }, "正在读取全网爆款榜单目录…"));
      return;
    }
    if (rankState.catalogError) {
      shellWrap = null;
      clear(hostEl);
      hostEl.append(
        el("div", { class: "vr-cloud-err" }, rankState.catalogError),
        el("button", { type: "button", class: "btn btn-sm", style: { marginTop: "8px" }, onClick: () => void loadCatalog(hostEl, true) }, "重试")
      );
      return;
    }

    const ranks = rankState.catalog?.ranks || [];
    if (!ranks.length) {
      shellWrap = null;
      clear(hostEl);
      hostEl.append(el("div", { class: "vr-rank-empty muted" }, "暂无可用热门榜单"));
      return;
    }

    ensureShell(hostEl);

    const meta = currentRankMeta();
    const q = rankState.quote;
    const serviceReady = Boolean(rankState.catalog?.enabled && meta?.enabled);
    const needLogin = !isLoggedIn() || /登录|401/.test(rankState.quoteError);
    const insufficient = Boolean(q && !q.isFree && !q.isTrial && !q.affordable);
    const activeGroup = rankPlatformGroupOf(meta || ranks[0]);
    const availableGroups = HOT_RANK_PLATFORM_GROUPS.filter((g) => ranks.some((r) => rankPlatformGroupOf(r) === g.id));
    const groupRanks = ranks.filter((r) => rankPlatformGroupOf(r) === activeGroup);
    const dailyFreeBoards = getCatalogDailyFreeBoards(rankState.catalog);
    const freeStatus = computeDailyFreeScopeStatus(meta, rankState.catalog, q, rankState);
    const isExactDailyFreeScope = freeStatus.isExactMatch;

    const lc = rankState.localCache;
    const isArchiveReplay = Boolean(lc?.hit && !lc.fresh && rankState.result);
    let statusPill = null;
    if (!serviceReady) {
      statusPill = el("span", { class: "vr-cloud-pill" }, "服务暂未开启");
    } else if (isArchiveReplay) {
      const ago = fmtRelativeAgo(lc.fetchedAt);
      statusPill = el("span", {
        class: "vr-cloud-pill is-archive",
        title: fmtArchiveRemainDays(lc.fetchedAt),
      }, `历史档案${ago ? ` · ${ago}` : ""}`);
    } else if (isExactDailyFreeScope || q?.billingMode === "free_public_cache") {
      const ago = lc?.hit && lc.fresh ? fmtRelativeAgo(lc.fetchedAt) : "";
      statusPill = el("span", { class: "vr-cloud-pill is-free" }, `今日限免${ago ? ` · ${ago}` : ""}`);
    } else if (lc?.hit && lc.fresh) {
      const ago = fmtRelativeAgo(lc.fetchedAt);
      statusPill = el("span", { class: "vr-cloud-pill is-free" }, `已同步${ago ? ` · ${ago}` : ""}`);
    } else if (q?.billingMode === "free_trial") {
      statusPill = el("span", { class: "vr-cloud-pill is-free" },
        q.trialRemaining !== null ? `活动体验 · 剩 ${q.trialRemaining} 次` : "活动体验"
      );
    }

    function pickNextFreeBoard() {
      if (!dailyFreeBoards.length) return null;
      const curIdx = dailyFreeBoards.findIndex((b) => b.action === rankState.action);
      if (curIdx >= 0) {
        return dailyFreeBoards[(curIdx + 1) % dailyFreeBoards.length];
      }
      return dailyFreeBoards[0];
    }

    function buildNextFreeBoardBtn() {
      const nextBoard = pickNextFreeBoard();
      if (!nextBoard || isExactDailyFreeScope) return null;
      return el("button", {
        type: "button",
        class: "btn btn-sm vr-rank-next-free-btn",
        title: `前往今日限免：${nextBoard.label || nextBoard.shortLabel}`,
        onClick: () => {
          userManuallySelected = true;
          sharedHotRankAutoFocusedDate = getTodayCSTDate();
          if (applyDailyFreeBoard(nextBoard, rankState.catalog)) {
            const mainEl = hostEl.closest("main") || document.getElementById("main");
            if (mainEl) mainEl.scrollTop = 0;
            void activateCurrentSelection(hostEl);
          }
        },
      }, "先逛今日限免榜 →");
    }

    function buildPrimaryBtn(large = false) {
      const sz = large ? "" : " btn-sm";
      if (!serviceReady) {
        return el("span", { class: "muted", style: { fontSize: "12px" } }, "等待服务端开启");
      }
      if (rankState.result && !isArchiveReplay && (isExactDailyFreeScope || q?.billingMode === "free_public_cache")) {
        return null;
      }
      if (needLogin && !rankState.result) {
        return el("button", {
          type: "button",
          class: `btn btn-primary${sz}`,
          onClick: async () => {
            const ok = await openAuthPromptModal({ mode: "feature", featureName: "查看完整热门榜单", allowByok: false });
            if (ok) {
              void refreshViralCloudStatus({ force: true });
              void fetchQuote(hostEl, { allowAutoLoad: true });
            }
          },
        }, "登录查看完整榜单");
      }
      if (insufficient && !rankState.result) {
        return el("button", {
          type: "button",
          class: `btn btn-primary${sz}`,
          onClick: () => openInsufficientCashModal({
            openWallet,
            balanceCents: rankState.balanceCents,
            requiredCents: q?.priceCents ?? null,
          }),
        }, "解锁完整榜单");
      }
      if (isArchiveReplay) {
        if (!q) {
          return el("button", {
            type: "button",
            class: "btn btn-sm",
            disabled: rankState.quoteLoading || rankState.querying,
            onClick: () => void fetchQuote(hostEl, { allowAutoLoad: false }),
          }, rankState.quoteLoading ? "检查中…" : "↻ 获取今日最新");
        }
        return el("button", {
          type: "button",
          class: "btn btn-primary btn-sm",
          disabled: rankState.querying,
          title: "获取今日最新榜单，旧期快照完整保留在历史版本中",
          onClick: () => void runQuery(hostEl, false, false),
        }, rankState.querying ? "更新中…" : "↻ 更新至今日最新");
      }
      if (lc?.hit && rankState.result && !q) {
        return el("button", {
          type: "button",
          class: "btn btn-sm",
          disabled: rankState.quoteLoading || rankState.querying,
          onClick: () => void fetchQuote(hostEl, { allowAutoLoad: false }),
        }, rankState.quoteLoading ? "检查中…" : "↻ 检查更新");
      }
      if (q?.isFree && rankState.result) {
        return el("button", {
          type: "button",
          class: "btn btn-sm",
          disabled: rankState.querying || !q.canRefresh,
          onClick: async () => {
            if (!q.canRefresh) return toast(`冷却中，约 ${fmtCooldown(q.refreshCooldownLeftSec)} 后可刷新`);
            const ok = await confirmModal({
              title: "强制刷新最新榜单",
              message: "强制刷新将跳过缓存重新拉取最新榜单，旧快照仍会保留在历史期数中。",
              tone: "billing",
              rows: [
                { label: "本次费用", value: `${fmtYuanCents(q.basePriceCents)}（强制实时拉取）`, accent: true },
                { label: "费用保障", value: "失败自动退回" },
              ],
              confirmText: `确认刷新 (${fmtYuanCents(q.basePriceCents)})`,
            });
            if (!ok) return;
            void runQuery(hostEl, true, false);
          },
        }, rankState.querying
          ? "刷新中…"
          : (q.canRefresh ? "↻ 刷新" : `↻ ${fmtCooldown(q.refreshCooldownLeftSec)}`));
      }
      return el("button", {
        type: "button",
        class: `btn btn-primary${sz}`,
        disabled: rankState.querying || rankState.quoteLoading || !q,
        onClick: () => void runQuery(hostEl, false, false),
      }, rankState.querying
        ? "加载中…"
        : (q?.isTrial ? "使用体验解锁榜单" : (q?.isFree ? "查看完整榜单" : "解锁完整榜单")));
    }

    // 0. Quick-Access Strip for Today's Free Boards (right above compact nav)
    const freeStripEl = dailyFreeBoards.length > 0
      ? el("div", { class: "vr-free-strip", role: "navigation", "aria-label": "今日限免榜单直达" },
          el("span", { class: "vr-free-strip-label" }, `今日限免 (${dailyFreeBoards.length})`),
          el("div", { class: "vr-free-strip-rail" },
            ...dailyFreeBoards.map((board) => {
              const boardMeta = ranks.find((r) => r.action === board.action);
              const isActiveFree = board.action === rankState.action && isExactDailyFreeScope;
              const pillText = board.shortLabel
                || board.label
                || (boardMeta ? shortRankPillLabel(boardMeta, rankPlatformGroupOf(boardMeta)) : board.action);
              return el("button", {
                type: "button",
                class: "vr-free-strip-pill" + (isActiveFree ? " is-active" : ""),
                "aria-current": isActiveFree ? "true" : "false",
                title: board.label || pillText,
                onClick: () => {
                  if (isActiveFree) return;
                  userManuallySelected = true;
                  sharedHotRankAutoFocusedDate = getTodayCSTDate();
                  if (applyDailyFreeBoard(board, rankState.catalog)) {
                    const mainEl = hostEl.closest("main") || document.getElementById("main");
                    if (mainEl) mainEl.scrollTop = 0;
                    void activateCurrentSelection(hostEl);
                  }
                },
              }, pillText);
            })
          )
        )
      : null;

    // 1. Compact 2-Step Selector (Row 1: Platform segmented bar + active platform's 2-5 boards + Date/Refresh)
    const dateInput = el("input", {
      type: "date",
      class: "input vr-rank-date",
      value: rankState.date,
      max: rankState.catalog?.todayDate || "",
      "aria-label": "选择榜单日期",
      onChange: (e) => {
        userManuallySelected = true;
        rankState.date = e.currentTarget.value;
        rankState.result = null;
        rankState.localCache = null;
        rankState.autoLoadedKey = "";
        void activateCurrentSelection(hostEl);
      },
    });

    const row1 = el("div", { class: "vr-rank-row1" },
      el("div", { class: "vr-rank-row1-left" },
        el("div", { class: "vr-rank-plat-seg", role: "tablist", "aria-label": "选择榜单平台" },
          ...availableGroups.map((g) => {
            const hasFreeInGroup = ranks.some((r) => rankPlatformGroupOf(r) === g.id && isRankFreeToday(r, rankState.catalog));
            return el("button", {
              type: "button",
              role: "tab",
              class: "vr-rank-plat-btn" + (g.id === activeGroup ? " is-active" : "") + (hasFreeInGroup ? " has-free" : ""),
              "aria-selected": String(g.id === activeGroup),
              title: hasFreeInGroup ? `${g.label}（含今日限免榜）` : g.label,
              onClick: () => {
                if (g.id === activeGroup) return;
                userManuallySelected = true;
                const firstInGroup = ranks.find((r) => rankPlatformGroupOf(r) === g.id && isRankFreeToday(r, rankState.catalog) && r.enabled)
                  || ranks.find((r) => rankPlatformGroupOf(r) === g.id && r.enabled)
                  || ranks.find((r) => rankPlatformGroupOf(r) === g.id);
                if (!firstInGroup) return;
                applyRankDefaults(firstInGroup, rankState.catalog);
                const mainEl = hostEl.closest("main") || document.getElementById("main");
                if (mainEl) mainEl.scrollTop = 0;
                void activateCurrentSelection(hostEl);
              },
            },
              g.label,
              hasFreeInGroup ? el("span", { class: "vr-plat-free-dot", "aria-hidden": "true" }) : null
            );
          })
        ),
        el("div", { class: "vr-rank-board-pills", role: "tablist", "aria-label": "选择具体榜单" },
          ...groupRanks.map((r) => {
            const rFreeToday = isRankFreeToday(r, rankState.catalog);
            return el("button", {
              type: "button",
              role: "tab",
              class: "vr-rank-board-pill" + (r.action === rankState.action ? " is-active" : ""),
              title: rFreeToday ? `${r.label}（今日限免）` : r.label,
              onClick: () => {
                if (r.action === rankState.action) return;
                userManuallySelected = true;
                applyRankDefaults(r, rankState.catalog);
                const mainEl = hostEl.closest("main") || document.getElementById("main");
                if (mainEl) mainEl.scrollTop = 0;
                void activateCurrentSelection(hostEl);
              },
            },
              shortRankPillLabel(r, activeGroup),
              rFreeToday ? el("span", { class: "vr-free-badge", "aria-label": "今日限免" }, "免") : null
            );
          })
        )
      ),
      el("div", { class: "vr-rank-row1-right" },
        dateInput,
        rankState.result ? buildPrimaryBtn(false) : null
      )
    );

    // Row 2: Single-line horizontally scrollable / collapsible category strip (only when active rank has categories/platforms)
    let row2 = null;
    const catList = Array.isArray(meta?.categories) ? meta.categories : [];
    const platList = Array.isArray(meta?.platforms) ? meta.platforms : [];
    const totalSubCount = catList.length + platList.length;
    const freeScopeCategory = freeStatus.boardFreeToday ? String(freeStatus.scope?.category || "").trim() : "";
    const freeScopePlatform = freeStatus.boardFreeToday ? freeStatus.scope?.platform : null;
    if (totalSubCount > 0) {
      const catRail = el("div", { class: "vr-rank-cat-rail" + (rankState.catExpanded ? " is-expanded" : "") },
        ...catList.map((cat) => {
          const isCached = cachedKeySet.has(buildRankCacheKey(rankState.action, cat, rankState.date));
          const isFreeChip = Boolean(freeScopeCategory && String(cat).trim() === freeScopeCategory);
          return el("button", {
            type: "button",
            class: "vr-sample-chip" + (cat === rankState.category ? " is-active" : "") + (isCached ? " is-cached" : ""),
            title: isFreeChip ? "今日限免默认分类" : (isCached ? "本地已沉淀，点击秒开" : ""),
            onClick: () => {
              if (cat === rankState.category) return;
              userManuallySelected = true;
              rankState.category = cat;
              rankState.result = null;
              rankState.localCache = null;
              rankState.autoLoadedKey = "";
              const mainEl = hostEl.closest("main") || document.getElementById("main");
              if (mainEl) mainEl.scrollTop = 0;
              void activateCurrentSelection(hostEl);
            },
          },
            cat,
            isFreeChip ? el("span", { class: "vr-free-badge is-xs", "aria-hidden": "true" }, "免") : null
          );
        }),
        ...platList.map((pl) => {
          const isCached = cachedKeySet.has(buildRankCacheKey(rankState.action, pl.id, rankState.date));
          const isFreeChip = Boolean(
            freeScopePlatform !== null
            && freeScopePlatform !== undefined
            && freeScopePlatform !== ""
            && (String(pl.id) === String(freeScopePlatform) || pl.label === String(freeScopePlatform))
          );
          return el("button", {
            type: "button",
            class: "vr-sample-chip" + (pl.id === rankState.platformId ? " is-active" : "") + (isCached ? " is-cached" : ""),
            title: isFreeChip ? "今日限免默认平台" : (isCached ? "本地已沉淀，点击秒开" : ""),
            onClick: () => {
              if (pl.id === rankState.platformId) return;
              userManuallySelected = true;
              rankState.platformId = pl.id;
              rankState.result = null;
              rankState.localCache = null;
              rankState.autoLoadedKey = "";
              const mainEl = hostEl.closest("main") || document.getElementById("main");
              if (mainEl) mainEl.scrollTop = 0;
              void activateCurrentSelection(hostEl);
            },
          },
            pl.label,
            isFreeChip ? el("span", { class: "vr-free-badge is-xs", "aria-hidden": "true" }, "免") : null
          );
        })
      );
      row2 = el("div", { class: "vr-rank-cat-strip" },
        catRail,
        totalSubCount > 8
          ? el("button", {
              type: "button",
              class: "btn btn-sm btn-ghost vr-rank-cat-toggle",
              onClick: () => {
                rankState.catExpanded = !rankState.catExpanded;
                render(hostEl);
              },
            }, rankState.catExpanded ? "收起分类" : `展开全部分类 (${totalSubCount})`)
          : null
      );
    }

    clear(navSlotEl);
    const navNodes = [
      freeStripEl,
      el("div", { class: "vr-rank-compact-nav" }, row1, row2),
    ].filter(Boolean);
    navSlotEl.append(...navNodes);

    // Notices & Errors
    clear(noticeSlotEl);
    const dateNoteText = rankState.dateFallbackNote
      || (rankState.effectiveDate && rankState.date && rankState.effectiveDate !== rankState.date
        ? `所选日期数据尚未出炉，已自动展示最新可用榜单（${rankState.effectiveDate}）`
        : "");
    const formatScopeHintPrice = () => {
      const cacheCents = numOrNull(meta?.cachePriceCents ?? meta?.cache_price_cents);
      const baseCents = numOrNull(meta?.basePriceCents ?? meta?.base_price_cents ?? q?.basePriceCents);
      const qCents = numOrNull(q?.priceCents);
      if (cacheCents !== null && baseCents !== null && cacheCents > 0 && baseCents > 0) {
        const lo = Math.min(cacheCents, baseCents);
        const hi = Math.max(cacheCents, baseCents);
        return lo === hi ? fmtYuanCents(lo) : `${fmtYuanCents(lo)}–${fmtYuanCents(hi)}`;
      }
      if (qCents !== null && qCents > 0) return fmtYuanCents(qCents);
      if (baseCents !== null && baseCents > 0) return fmtYuanCents(baseCents);
      return "¥0.02–¥0.04";
    };
    const freeScopeHintEl = (freeStatus.boardFreeToday && !isExactDailyFreeScope)
      ? el("div", { class: "vr-rank-free-scope-hint" },
          el("span", null, `今日限免为「${freeStatus.scopeLabel || "总榜"}」完整数据 · 细分领域/历史日期按次 ${formatScopeHintPrice()}`),
          el("button", {
            type: "button",
            class: "btn btn-sm btn-ghost vr-rank-free-scope-back",
            onClick: () => {
              const liveScope = (q?.freeTodayScope && typeof q.freeTodayScope === "object") ? q.freeTodayScope : null;
              const cachedBoard = dailyFreeBoards.find((b) => b.action === rankState.action) || null;
              const liveScopeDate = String(liveScope?.date || "").trim();
              const cachedScopeDate = String(cachedBoard?.date || getRankFreeTodayScope(meta, rankState.catalog)?.date || "").trim();
              if (liveScopeDate && cachedScopeDate && liveScopeDate !== cachedScopeDate) {
                void refreshCatalogInBackground(hostEl, { force: true });
              }
              const resetBoard = liveScope
                ? {
                    action: rankState.action,
                    date: liveScopeDate || cachedBoard?.date || "",
                    category: liveScope.category ?? cachedBoard?.category ?? "",
                    platform: liveScope.platform ?? cachedBoard?.platform ?? null,
                  }
                : (cachedBoard || (meta ? { action: meta.action, ...(freeStatus.scope || {}) } : null));
              if (resetBoard && applyDailyFreeBoard(resetBoard, rankState.catalog)) {
                void activateCurrentSelection(hostEl);
              }
            },
          }, "切回限免默认")
        )
      : null;
    const noticeNodes = [
      freeScopeHintEl,
      dateNoteText ? el("div", { class: "vr-rank-date-note" }, dateNoteText) : null,
      rankState.showFirstUseNotice ? buildFirstUseNoticeEl(() => { rankState.showFirstUseNotice = false; }) : null,
      rankState.error ? el("div", { class: "vr-cloud-err" }, rankState.error) : null,
    ].filter(Boolean);
    if (noticeNodes.length) noticeSlotEl.append(...noticeNodes);
    noticeSlotEl.hidden = noticeNodes.length === 0;

    // Slim 1-line status bar when unlocked
    const resultItems = Array.isArray(rankState.result?.items) ? rankState.result.items : [];
    const prevSet = Array.isArray(rankState.prevItemKeys) && rankState.prevItemKeys.length ? new Set(rankState.prevItemKeys) : null;
    const newCount = prevSet ? resultItems.filter((it) => { const fp = viralItemFingerprintJS(it); return fp && !prevSet.has(fp); }).length : 0;
    const versionSel = createVersionTimelineBar(rankState.versions, rankState.activeVersionId, (chosen) => {
      void activateCurrentSelection(hostEl, { versionId: chosen.id });
    }, { compact: true });

    clear(statusSlotEl);
    if (rankState.result) {
      statusSlotEl.hidden = false;
      const updateTimeStr = (lc?.fetchedAt || rankState.result?.fetchedAt) ? fmtTimeShort(lc?.fetchedAt || rankState.result.fetchedAt) : "";
      statusSlotEl.append(
        el("div", { class: "vr-rank-status-bar" },
          el("div", { class: "vr-rank-status-left" },
            el("strong", { style: { fontSize: "13px" } }, meta?.label || "热门榜单"),
            statusPill,
            versionSel,
            newCount > 0 ? el("span", { class: "vr-new-badge" }, `🆕 +${newCount}`) : null,
            el("span", { class: "muted" }, `共 ${resultItems.length} 条${updateTimeStr ? ` · ${updateTimeStr}` : ""}`)
          ),
          el("div", { class: "vr-rank-status-right" },
            meta?.updateHint ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, meta.updateHint) : null
          )
        )
      );
    } else {
      statusSlotEl.hidden = true;
    }

    // 4. Result Cards Grid (with persistent shared toolbar) OR Preview-First Stage OR Calm Fallback Card
    if (rankState.result) {
      toolbarHostEl.hidden = false;
      renderResultsOnly();
    } else {
      toolbarHostEl.hidden = true;
      liveGridHandle = null;
      clear(gridSlotEl);
      if (rankState.querying || (rankState.quoteLoading && !rankState.previewItems.length)) {
        gridSlotEl.append(el("div", { class: "vr-rank-empty muted" }, rankState.querying ? "正在加载完整榜单…" : "正在加载榜单预览…"));
      } else if (rankState.previewItems.length > 0) {
        const catSuffix = (meta?.categories?.length && rankState.category) ? ` · ${rankState.category}` : "";
        const previewGridHost = el("div", { class: "vr-rank-preview-cards" });
        renderCloudCardsGrid(previewGridHost, rankState.previewItems, {
          savedKeys: rankState.savedKeys,
          keyPrefix: `preview:${rankState.action}`,
          source: "ranks",
          cardSize: rankState.cardSize,
          viewMode: "grid",
          showRankSeal: true,
          hideTopSendBtn: true,
          onSavedToVault,
          onTrackedAccount,
          onOpenRankItem,
          onSearchTopic,
          onSendToTopicEditor,
          onFeedTopicSample,
        });
        const totalHint = rankState.previewTotalCount > rankState.previewItems.length
          ? `当前预览 Top ${rankState.previewItems.length}，完整榜单共 ${rankState.previewTotalCount} 条`
          : `${meta?.label || "热门榜单"}${catSuffix}`;
        const subCaption = needLogin
          ? "登录后可查看完整榜单与 180 天历史档案"
          : (insufficient
              ? "每日 5 榜限免与历史档案免费查看；细分榜单充 ¥5 通用余额约可查 100 次"
              : (q?.isTrial
                  ? `本次可使用活动体验额度解锁${q.trialRemaining !== null ? `（剩余 ${q.trialRemaining} 次）` : ""} · 需手动点击确认`
                  : (q && !q.isFree ? `本次约 ${fmtYuanCents(q.priceCents)} · 24 小时内不重复扣费` : "点击即可查看完整榜单")));
        gridSlotEl.append(
          el("div", { class: "vr-rank-preview-stage" },
            previewGridHost,
            el("div", { class: "vr-rank-preview-fade", "aria-hidden": "true" }),
            el("div", { class: "vr-rank-preview-cta" },
              el("div", { class: "col", style: { gap: "3px", alignItems: "center" } },
                el("strong", { style: { fontSize: "14px" } }, totalHint),
                el("span", { class: "muted", style: { fontSize: "12px" } }, subCaption)
              ),
              el("div", { class: "vr-rank-gate-btn-row" },
                buildPrimaryBtn(true),
                buildNextFreeBoardBtn()
              )
            )
          )
        );
      } else {
        const catSuffix = (meta?.categories?.length && rankState.category) ? ` · ${rankState.category}` : "";
        const fallbackSub = needLogin
          ? "登录后可免费查看每日 5 榜限免完整榜单，历史记录 180 天随身同步。"
          : (insufficient
              ? "充 ¥5 通用余额：可查约 100 次爆款，也能用来画图，永不过期。"
              : (q?.isTrial
                  ? `本次可使用活动体验额度解锁${q.trialRemaining !== null ? `（剩余 ${q.trialRemaining} 次）` : ""} · 需手动点击确认`
                  : [
                      meta?.updateHint || "每日自动更新热门榜单",
                      q && !q.isFree ? `本次约 ${fmtYuanCents(q.priceCents)} · 24 小时内不重复扣费` : "24 小时内重复查看不扣费",
                    ].filter(Boolean).join(" · ")));
        gridSlotEl.append(
          el("div", { class: "vr-rank-gate" },
            el("strong", { class: "vr-rank-gate-title" },
              needLogin
                ? `登录查看「${meta?.label || "热门榜单"}${catSuffix}」`
                : `${meta?.label || "热门榜单"}${catSuffix}`
            ),
            el("p", { class: "vr-rank-gate-desc muted" }, fallbackSub),
            el("div", { class: "vr-rank-gate-actions" },
              el("div", { class: "vr-rank-gate-btn-row" },
                buildPrimaryBtn(true),
                buildNextFreeBoardBtn()
              )
            )
          )
        );
        if (!recentArchivesLoaded) void loadRecentRankArchives(hostEl);
        if (recentRankArchives.length > 0) {
          gridSlotEl.append(
            el("div", { class: "vr-rank-recent-archives" },
              el("span", { class: "vr-rank-recent-label" }, "近期历史榜单："),
              ...recentRankArchives.map((ent) => {
                const title = ARCHIVE_ACTION_LABELS[ent.action] || ent.label || ent.action;
                const sub = [ent.scope, ent.rankDate].filter(Boolean).join(" · ");
                return el("button", {
                  type: "button",
                  class: "vr-sample-chip is-archived",
                  title: `${title}${sub ? " · " + sub : ""}`,
                  onClick: () => {
                    if (typeof onOpenArchive === "function") onOpenArchive(ent);
                  },
                }, `${title}${ent.scope ? " · " + ent.scope : ""}`);
              })
            )
          );
        }
      }
    }
  }

  return {
    mount(hostEl) {
      activeHostEl = hostEl;
      void loadCatalog(hostEl, false);
    },
    refresh(hostEl) {
      activeHostEl = hostEl;
      void loadCatalog(hostEl, true);
    },
    setCardSize(sizeKey) {
      const next = normalizeCardSize(sizeKey);
      rankState.cardSize = next;
      if (rankState.viewMode === "grid" && liveGridHandle) {
        liveGridHandle.setCardSize(next);
      }
    },
    setViewMode(mode) {
      const next = normalizeViewMode(mode);
      if (rankState.viewMode === next) return;
      rankState.viewMode = next;
      resultsToolbar?.setViewMode(next);
      if (rankState.result) renderResultsOnly();
    },
    onBalanceRefresh({ force = false } = {}) {
      if (!activeHostEl || !activeHostEl.isConnected) return;
      void refreshCatalogInBackground(activeHostEl);
      if (!rankState.action || rankState.quoteLoading) return;
      if (force || isCurrentlyInsufficient()) {
        void fetchQuote(activeHostEl, { allowAutoLoad: true });
      }
    },
  };
}

/**
 * Renders TAB: 🔍 关键词找爆款 inside the desktop client Viral view (#594).
 * Combines multi-platform keyword search, local SQLite + server 24h dual cache,
 * pinned topic chips, and zero-cost client-side low-follower viral filtering.
 */
const TOPIC_SEARCH_STATE_KEY = "hw_viral_topic_search_state_v1";
const TOPIC_SEARCH_PINS_KEY = "hw_viral_topic_pins_v1";
const sharedTopicMemCache = new Map();
let sharedTopicSelection = null;

const TOPIC_SEARCH_PROFILES = [
  {
    id: "xhs_insight",
    action: "xhs.viral_insight",
    label: "小红书 · 爆款洞察",
    shortLabel: "小红书洞察",
    badge: "含粉丝数 · 可筛低粉爆款",
    supportsFollowers: true,
    sorts: [],
    defaultSort: "",
    supportsExact: false,
    supportsPages: true,
    ph: "输入选题关键词（如：亚马逊广告、AI 提示词、独立开发）",
  },
  {
    id: "xhs_works",
    action: "xhs.search_works",
    label: "小红书 · 全文搜",
    shortLabel: "小红书",
    badge: "支持排序与精准匹配",
    supportsFollowers: false,
    sorts: [
      { value: "_4", label: "最热优先" },
      { value: "_0", label: "综合相关" },
      { value: "_2", label: "最新发布" },
    ],
    defaultSort: "_4",
    supportsExact: true,
    supportsPages: true,
    ph: "输入小红书笔记关键词（如：亚马逊广告）",
  },
  {
    id: "douyin_works",
    action: "douyin.search_works",
    label: "抖音 · 爆款视频",
    shortLabel: "抖音",
    badge: "含粉丝数 · 可筛低粉爆款",
    supportsFollowers: true,
    sorts: [
      { value: "_4", label: "最热优先" },
      { value: "_0", label: "综合相关" },
      { value: "_2", label: "最新发布" },
    ],
    defaultSort: "_4",
    supportsExact: false,
    supportsPages: true,
    ph: "输入抖音视频关键词（如：亚马逊广告）",
  },
  {
    id: "wechat_works",
    action: "wechat.search_works",
    label: "公众号 · 爆文",
    shortLabel: "公众号",
    badge: "阅读/在看排序 · 精准匹配",
    supportsFollowers: false,
    sorts: [
      { value: "_4", label: "阅读最热" },
      { value: "_0", label: "综合相关" },
      { value: "_2", label: "最新发布" },
    ],
    defaultSort: "_4",
    supportsExact: true,
    supportsPages: true,
    ph: "输入公众号文章关键词（如：亚马逊广告）",
  },
  {
    id: "channels_works",
    action: "channels.search_works",
    label: "视频号 · 作品",
    shortLabel: "视频号",
    badge: "最热/最新排序 · 精准匹配",
    supportsFollowers: false,
    sorts: [
      { value: "最热", label: "最热优先" },
      { value: "最新", label: "最新发布" },
    ],
    defaultSort: "最热",
    supportsExact: true,
    supportsPages: true,
    ph: "输入视频号作品关键词（如：亚马逊广告）",
  },
];

function loadSavedTopicState() {
  if (sharedTopicSelection) return { ...sharedTopicSelection };
  try {
    const raw = window.localStorage.getItem(TOPIC_SEARCH_STATE_KEY);
    if (raw) {
      const parsed = JSON.parse(raw);
      if (parsed && typeof parsed === "object") {
        sharedTopicSelection = parsed;
        return { ...parsed };
      }
    }
  } catch {}
  return {};
}

function saveTopicState(st) {
  const snap = {
    profileId: String(st.profileId || "xhs_insight"),
    keyword: String(st.keyword || "").trim(),
    sort: String(st.sort || ""),
    exactMatch: Boolean(st.exactMatch),
    page: Math.max(1, Math.min(5, Number(st.page || 1))),
    lowFanFilter: String(st.lowFanFilter || "all"),
    clientSort: String(st.clientSort || "default"),
  };
  sharedTopicSelection = snap;
  try {
    window.localStorage.setItem(TOPIC_SEARCH_STATE_KEY, JSON.stringify(snap));
  } catch {}
}

function loadTopicPins() {
  try {
    const raw = window.localStorage.getItem(TOPIC_SEARCH_PINS_KEY);
    const list = raw ? JSON.parse(raw) : [];
    if (!Array.isArray(list)) return [];
    return list.filter((x) => x && typeof x.keyword === "string" && x.keyword.trim()).slice(0, 24);
  } catch {
    return [];
  }
}

function saveTopicPins(pins) {
  try {
    window.localStorage.setItem(TOPIC_SEARCH_PINS_KEY, JSON.stringify((pins || []).slice(0, 24)));
  } catch {}
}

function parseTopicScopeMeta(scopeMeta) {
  const out = { sort: "", exactMatch: false, page: 1 };
  for (const part of String(scopeMeta || "").split(";")) {
    const [k, v] = part.split("=");
    if (k === "sort") out.sort = v || "";
    else if (k === "exact") out.exactMatch = v === "1";
    else if (k === "p") out.page = Math.max(1, Math.min(5, Number(v || 1) || 1));
  }
  return out;
}

export function createTopicSearchController({
  onSavedToVault,
  onTrackedAccount,
  onOpenRankItem,
  openWallet,
  onSearchTopic,
  onSendToTopicEditor,
  onFeedTopicSample,
  getSuggestedKeywords,
  initialCardSize = "2x",
  initialViewMode = "grid",
  showViewModeSwitcher = false,
  onViewModeChange = null,
} = {}) {
  const saved = loadSavedTopicState();
  const initialProfile = TOPIC_SEARCH_PROFILES.find((p) => p.id === saved.profileId) || TOPIC_SEARCH_PROFILES[0];

  const st = {
    profileId: initialProfile.id,
    keyword: saved.keyword || "",
    sort: saved.sort || initialProfile.defaultSort || "",
    exactMatch: Boolean(saved.exactMatch),
    page: Math.max(1, Math.min(5, Number(saved.page || 1))),
    localKeyword: "",
    lowFanFilter: saved.lowFanFilter || "all", // all | lowfan | amateur
    clientSort: saved.clientSort || "default", // default | ratio | likes | views | latest
    onlyUnseen: false,
    onlyNew: false,
    cardSize: normalizeCardSize(initialCardSize),
    viewMode: normalizeViewMode(initialViewMode),
    splitIndex: 0,
    pins: loadTopicPins(),
    cachedHistory: [],
    quote: null,
    balanceCents: null,
    quoteLoading: false,
    quoteError: "",
    querying: false,
    result: null,
    localCache: null,
    versions: [],
    activeVersionId: "",
    prevItemKeys: [],
    error: "",
    notice: "",
    savedKeys: new Set(),
  };

  let selectionSeq = 0;
  let querySeq = 0;
  let queryAbortCtrl = null;
  let quoteAbortCtrl = null;
  let cacheAbortCtrl = null;
  let quoteTimer = null;

  function abortInFlightTopicRequests() {
    for (const ac of [queryAbortCtrl, quoteAbortCtrl, cacheAbortCtrl]) {
      try { ac?.abort(); } catch {}
    }
    queryAbortCtrl = null;
    quoteAbortCtrl = null;
    cacheAbortCtrl = null;
    st.querying = false;
    st.quoteLoading = false;
  }

  function currentProfile() {
    return TOPIC_SEARCH_PROFILES.find((p) => p.id === st.profileId) || TOPIC_SEARCH_PROFILES[0];
  }

  function buildTopicParams() {
    const prof = currentProfile();
    const kw = String(st.keyword || "").trim();
    const p = { keyword: kw };
    if (prof.action === "xhs.viral_insight") {
      p.page = st.page;
      p.pageSize = 20;
    } else if (prof.action === "channels.search_works") {
      p.sort = prof.sorts.some((s) => s.value === st.sort) ? st.sort : prof.defaultSort;
      p.page = st.page;
      p.exactMatch = Boolean(st.exactMatch);
    } else {
      const sortVal = prof.sorts.some((s) => s.value === st.sort) ? st.sort : prof.defaultSort;
      if (sortVal) p.sortType = sortVal;
      p.offset = (st.page - 1) * 20;
      if (prof.supportsExact) p.exactMatch = Boolean(st.exactMatch);
    }
    return p;
  }

  function memKeyFor(prof = currentProfile(), params = buildTopicParams()) {
    return JSON.stringify([prof.action, (params.keyword || "").toLowerCase(), params.sortType || params.sort || "", Boolean(params.exactMatch), params.page || 1, params.offset || 0]);
  }

  async function refreshHistoryIndex(hostEl) {
    try {
      const res = await api("GET", "/api/viral/cloud/topic-cache?list=1");
      st.cachedHistory = Array.isArray(res?.items) ? res.items.slice(0, 12) : [];
      if (hostEl?.isConnected) render(hostEl);
    } catch {}
  }

  async function activateTopicSelection(hostEl, { skipQuote = false, versionId = "" } = {}) {
    saveTopicState(st);
    const prof = currentProfile();
    const kw = String(st.keyword || "").trim();
    const seq = ++selectionSeq;
    abortInFlightTopicRequests();
    st.splitIndex = 0;
    if (!kw) {
      st.result = null;
      st.localCache = null;
      st.versions = [];
      st.activeVersionId = "";
      st.prevItemKeys = [];
      st.quote = null;
      st.quoteError = "";
      st.error = "";
      render(hostEl);
      return;
    }

    const params = buildTopicParams();
    const mKey = memKeyFor(prof, params);
    if (!versionId) {
      const mem = sharedTopicMemCache.get(mKey);
      if (mem?.result) {
        const freshNow = Date.now() < Date.parse(mem.expiresAt || "");
        st.result = mem.result;
        st.localCache = { hit: true, fresh: freshNow, fetchedAt: mem.fetchedAt, expiresAt: mem.expiresAt };
        st.versions = Array.isArray(mem.versions) ? mem.versions : [];
        st.activeVersionId = mem.versionId || (st.versions[0]?.id || "");
        st.prevItemKeys = Array.isArray(mem.prevItemKeys) ? mem.prevItemKeys : [];
        st.quote = null;
        st.quoteError = "";
        st.error = "";
        render(hostEl);
        if (!freshNow && !skipQuote) void fetchQuote(hostEl, { silent: true });
        return;
      }
    }

    const ac = new AbortController();
    cacheAbortCtrl = ac;
    try {
      const sp = new URLSearchParams({ action: prof.action, keyword: kw, page: String(st.page) });
      if (params.sortType) sp.set("sortType", params.sortType);
      if (params.sort) sp.set("sort", params.sort);
      if (params.offset) sp.set("offset", String(params.offset));
      if (params.pageSize) sp.set("pageSize", String(params.pageSize));
      if (params.exactMatch) sp.set("exactMatch", "1");
      if (versionId) sp.set("versionId", versionId);
      const res = await api("GET", `/api/viral/cloud/topic-cache?${sp.toString()}`, undefined, { signal: ac.signal });
      if (seq !== selectionSeq || ac.signal.aborted) return;
      if (res?.hit && res?.result) {
        const freshNow = Boolean(res.fresh);
        const entry = {
          result: res.result,
          fetchedAt: res.fetchedAt || "",
          expiresAt: res.expiresAt || "",
          versionId: res.versionId || "",
          versions: Array.isArray(res.versions) ? res.versions : [],
          prevItemKeys: Array.isArray(res.prevItemKeys) ? res.prevItemKeys : [],
        };
        if (!versionId) sharedTopicMemCache.set(mKey, entry);
        st.result = entry.result;
        st.localCache = { hit: true, fresh: freshNow, fetchedAt: entry.fetchedAt, expiresAt: entry.expiresAt };
        st.versions = entry.versions;
        st.activeVersionId = entry.versionId;
        st.prevItemKeys = entry.prevItemKeys;
        st.quote = null;
        st.quoteError = "";
        st.error = "";
        render(hostEl);
        if (!freshNow && !skipQuote) void fetchQuote(hostEl, { silent: true });
        return;
      }
    } catch (err) {
      if (seq !== selectionSeq || ac.signal.aborted || isAbortError(err)) return;
    } finally {
      if (cacheAbortCtrl === ac) cacheAbortCtrl = null;
    }

    if (seq !== selectionSeq) return;
    st.localCache = null;
    st.result = null;
    st.versions = [];
    st.activeVersionId = "";
    st.prevItemKeys = [];
    if (!skipQuote) void fetchQuote(hostEl);
    else render(hostEl);
  }

  async function hydrateTopicFromCloudArchive(hostEl, requestId, seq) {
    if (!requestId) return;
    const prof = currentProfile();
    const params = buildTopicParams();
    const mKey = memKeyFor(prof, params);
    try {
      const rep = await api("GET", `/api/viral/cloud/archive/replay?requestId=${encodeURIComponent(requestId)}`);
      if (seq !== selectionSeq || !rep?.hit || !rep?.result) return;
      const entry = {
        result: rep.result,
        fetchedAt: rep.fetchedAt || "",
        expiresAt: rep.expiresAt || "",
        versionId: rep.versionId || "",
        versions: Array.isArray(rep.versions) ? rep.versions : [],
        prevItemKeys: Array.isArray(rep.prevItemKeys) ? rep.prevItemKeys : [],
      };
      sharedTopicMemCache.set(mKey, entry);
      st.result = entry.result;
      st.localCache = { hit: true, fresh: Boolean(rep.fresh), fetchedAt: entry.fetchedAt, expiresAt: entry.expiresAt };
      st.versions = entry.versions;
      st.activeVersionId = entry.versionId;
      st.prevItemKeys = entry.prevItemKeys;
      render(hostEl);
      void refreshHistoryIndex(hostEl);
    } catch {}
  }

  async function fetchQuote(hostEl, { silent = false } = {}) {
    const kw = String(st.keyword || "").trim();
    if (!kw) return;
    const prof = currentProfile();
    const seq = selectionSeq;
    try { quoteAbortCtrl?.abort(); } catch {}
    const ac = new AbortController();
    quoteAbortCtrl = ac;
    if (!silent) {
      st.quoteLoading = true;
      st.quoteError = "";
    }
    try {
      const res = await api("POST", "/api/viral/cloud/quote", {
        action: prof.action,
        params: buildTopicParams(),
      }, { silentAuth: true, signal: ac.signal });
      if (seq !== selectionSeq || ac.signal.aborted) return;
      const q = normalizeCloudQuoteItem(res?.items?.[0], res);
      st.quote = q;
      st.balanceCents = q?.balanceCents ?? numOrNull(res?.balanceCents ?? res?.balance_cents);
      if (q) {
        syncViralCloudStatusPatch({
          balanceCents: st.balanceCents,
          trialRemaining: q.trialRemaining,
          trialTotal: q.trialTotal,
        });
      }
      st.quoteLoading = false;
      render(hostEl, { quoteOnly: true });
      if (!st.result && q && !q.isFree && q.userArchive?.available && q.userArchive?.latestRequestId) {
        void hydrateTopicFromCloudArchive(hostEl, q.userArchive.latestRequestId, seq);
      }
    } catch (err) {
      if (seq !== selectionSeq || ac.signal.aborted || isAbortError(err)) return;
      st.quoteLoading = false;
      if (!silent) {
        st.quote = null;
        st.quoteError = err?.message || "获取状态失败";
      }
      render(hostEl, { quoteOnly: true });
    } finally {
      if (quoteAbortCtrl === ac) quoteAbortCtrl = null;
    }
  }

  let lastRetryKey = "";
  let lastRetrySig = "";
  let showFirstUseNotice = false;
  async function runTopicSearch(hostEl, forceRefresh = false) {
    const kw = String(st.keyword || "").trim();
    if (!kw) {
      toast("请先输入想检索的爆款选题关键词");
      return;
    }
    const reqSelSeq = selectionSeq;
    if (!isLoggedIn()) {
      const ok = await openAuthPromptModal({ mode: "feature", featureName: "关键词找爆款", allowByok: false });
      if (!ok || reqSelSeq !== selectionSeq) return;
      void refreshViralCloudStatus({ force: true });
    }
    const q = st.quote;
    if (!forceRefresh && q && q.isTrial) {
      const remTxt = q.trialRemaining !== null ? `（当前剩余 ${q.trialRemaining} 次）` : "";
      const ok = await confirmModal({
        title: "确认使用体验额度检索",
        message: `抓取「${kw}」将消耗 1 次活动体验额度${remTxt}，24 小时内重复查看不重复消耗。`,
        tone: "billing",
        confirmText: "确认使用 1 次体验",
      });
      if (!ok || reqSelSeq !== selectionSeq) return;
    } else if (!forceRefresh && q && !q.isFree) {
      if (!q.affordable) {
        openInsufficientCashModal({
          openWallet,
          balanceCents: st.balanceCents,
          requiredCents: q.priceCents,
        });
        return;
      }
      const overBudget = !isWithinDailyCloudBudget(q.priceCents);
      if (q.priceCents >= 20 || overBudget) {
        const ok = await confirmModal({
          title: overBudget ? "已达今日云端预算上限" : "确认抓取关键词爆款",
          message: overBudget
            ? "本次查询将超出今日预算上限，是否仍要继续？"
            : `抓取「${kw}」预计 ${fmtYuanCents(q.priceCents)}，24 小时内重复查看不扣费。`,
          tone: "billing",
          confirmText: `确认继续 (${fmtYuanCents(q.priceCents)})`,
        });
        if (!ok || reqSelSeq !== selectionSeq) return;
      }
    }
    try { queryAbortCtrl?.abort(); } catch {}
    const ac = new AbortController();
    queryAbortCtrl = ac;
    const myQuerySeq = ++querySeq;

    const prof = currentProfile();
    const params = buildTopicParams();
    const reqPage = st.page;
    const mKey = memKeyFor(prof, params);
    const sig = `${mKey}::${forceRefresh ? "refresh" : "normal"}`;
    if (!lastRetryKey || lastRetrySig !== sig) {
      lastRetryKey = makeIdemKey("topic");
      lastRetrySig = sig;
    }
    st.querying = true;
    st.error = "";
    st.notice = "";
    render(hostEl);
    try {
      const res = await api("POST", "/api/viral/cloud/query", {
        action: prof.action,
        params,
        forceRefresh,
        idempotencyKey: lastRetryKey,
      }, { signal: ac.signal });
      lastRetryKey = "";
      lastRetrySig = "";
      const meta = normalizeCloudQueryMeta(res);
      syncViralCloudStatusPatch({
        balanceCents: meta.balanceCents,
        trialRemaining: meta.trialRemaining,
        trialTotal: meta.trialTotal,
        addSpendCents: meta.chargedCents,
      });
      const nowIso = new Date().toISOString();
      const expIso = new Date(Date.now() + 24 * 3600 * 1000).toISOString();
      const isStale = reqSelSeq !== selectionSeq || myQuerySeq !== querySeq || ac.signal.aborted;
      let refVersions = isStale ? [] : st.versions;
      let refVid = "";
      let refPrev = [];
      if (!isStale) {
        try {
          const sp = new URLSearchParams({ action: prof.action, keyword: kw, page: String(reqPage) });
          if (params.sortType) sp.set("sortType", params.sortType);
          if (params.sort) sp.set("sort", params.sort);
          if (params.offset) sp.set("offset", String(params.offset));
          if (params.pageSize) sp.set("pageSize", String(params.pageSize));
          if (params.exactMatch) sp.set("exactMatch", "1");
          const metaRes = await api("GET", `/api/viral/cloud/topic-cache?${sp.toString()}`, undefined, { signal: ac.signal });
          if (reqSelSeq !== selectionSeq || myQuerySeq !== querySeq || ac.signal.aborted) return;
          if (metaRes?.hit) {
            refVersions = Array.isArray(metaRes.versions) ? metaRes.versions : [];
            refVid = metaRes.versionId || "";
            refPrev = Array.isArray(metaRes.prevItemKeys) ? metaRes.prevItemKeys : [];
          }
        } catch {}
      }
      sharedTopicMemCache.set(mKey, {
        result: res,
        fetchedAt: nowIso,
        expiresAt: expIso,
        versionId: refVid,
        versions: refVersions,
        prevItemKeys: refPrev,
      });
      if (reqSelSeq !== selectionSeq || myQuerySeq !== querySeq || ac.signal.aborted) return;
      st.result = res;
      st.localCache = { hit: true, fresh: true, fetchedAt: nowIso, expiresAt: expIso };
      st.versions = refVersions;
      st.activeVersionId = refVid;
      st.prevItemKeys = refPrev;
      if (meta.balanceCents !== null) st.balanceCents = meta.balanceCents;
      if (meta.chargedCents > 0 && meta.chargedCents < 10 && !hasSeenFirstUseNotice()) {
        showFirstUseNotice = true;
      }
      st.querying = false;
      render(hostEl);
      void refreshHistoryIndex(hostEl);
      void fetchQuote(hostEl, { silent: true });
    } catch (err) {
      if (reqSelSeq !== selectionSeq || myQuerySeq !== querySeq || ac.signal.aborted || isAbortError(err)) return;
      st.querying = false;
      if (isInsufficientCashError(err)) {
        openInsufficientCashModal({
          openWallet,
          err,
          balanceCents: st.balanceCents,
          requiredCents: st.quote?.priceCents ?? null,
        });
      } else {
        st.error = err?.message || "关键词找爆款抓取失败";
      }
      render(hostEl);
    } finally {
      if (queryAbortCtrl === ac) queryAbortCtrl = null;
    }
  }

  function isPinnedCurrent() {
    const prof = currentProfile();
    const kw = String(st.keyword || "").trim().toLowerCase();
    return Boolean(kw && st.pins.some((p) => p.profileId === prof.id && p.keyword.toLowerCase() === kw));
  }

  function togglePinCurrent(hostEl) {
    const prof = currentProfile();
    const kw = String(st.keyword || "").trim();
    if (!kw) return toast("输入关键词后即可收藏常用选题词");
    const exists = st.pins.findIndex((p) => p.profileId === prof.id && p.keyword.toLowerCase() === kw.toLowerCase());
    if (exists >= 0) {
      st.pins.splice(exists, 1);
      pulseAnchor(null, "muted");
    } else {
      st.pins.unshift({ profileId: prof.id, action: prof.action, keyword: kw });
      st.pins = st.pins.slice(0, 24);
      inkFeedback("已收藏关键词", { icon: "star", tone: "seal" });
    }
    saveTopicPins(st.pins);
    render(hostEl);
  }

  let activeHost = null;
  let isComposing = false;
  let shellWrap = null;
  let platBarEl = null;
  let kwInputEl = null;
  let controlsSlotEl = null;
  let metaRowEl = null;
  let chipRowSlotEl = null;
  let noticeSlotEl = null;
  let resultsToolbarHostEl = null;
  let resultsToolbar = null;
  let bodySlotEl = null;
  let liveGridHandle = null;

  function ensureShell(hostEl) {
    activeHost = hostEl;
    if (shellWrap && shellWrap.parentElement === hostEl) return;
    clear(hostEl);
    platBarEl = el("div", { class: "pp-pack-pills", role: "tablist", "aria-label": "选择关键词找爆款平台" });
    kwInputEl = el("input", {
      type: "search",
      class: "input vr-topic-kw-input",
      value: st.keyword,
      placeholder: currentProfile().ph,
    });
    const scheduleInputActivate = (delayMs = 340) => {
      clearTimeout(quoteTimer);
      quoteTimer = setTimeout(() => {
        if (activeHost && activeHost.isConnected && !isComposing) {
          void activateTopicSelection(activeHost);
        }
      }, delayMs);
    };
    kwInputEl.addEventListener("compositionstart", () => {
      isComposing = true;
      clearTimeout(quoteTimer);
    });
    kwInputEl.addEventListener("compositionend", () => {
      isComposing = false;
      st.keyword = kwInputEl.value;
      saveTopicState(st);
      scheduleInputActivate(280);
    });
    kwInputEl.addEventListener("input", (e) => {
      if (e.isComposing || isComposing) return;
      st.keyword = kwInputEl.value;
      saveTopicState(st);
      scheduleInputActivate(340);
    });
    kwInputEl.addEventListener("keydown", (e) => {
      if (e.key === "Enter") {
        if (e.isComposing || isComposing || e.keyCode === 229) return;
        e.preventDefault();
        clearTimeout(quoteTimer);
        st.keyword = kwInputEl.value;
        saveTopicState(st);
        if (activeHost) void runTopicSearch(activeHost, false);
      }
    });

    controlsSlotEl = el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } });
    metaRowEl = el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } });
    chipRowSlotEl = el("div", { class: "vr-topic-chips" });
    noticeSlotEl = el("div", { class: "col", style: { gap: "6px" } });
    resultsToolbarHostEl = el("div", { class: "col" });
    resultsToolbar = createCloudResultsToolbar({
      initialKeyword: st.localKeyword,
      initialLowFan: st.lowFanFilter,
      initialSort: st.clientSort,
      initialOnlyUnseen: st.onlyUnseen,
      initialOnlyNew: st.onlyNew,
      initialViewMode: st.viewMode,
      showViewModeSwitcher,
      placeholder: "筛当前结果标题 / 作者…",
      onChange: (next) => {
        st.localKeyword = next.keyword;
        st.lowFanFilter = next.lowFanFilter;
        st.clientSort = next.clientSort;
        st.onlyUnseen = Boolean(next.onlyUnseen);
        st.onlyNew = Boolean(next.onlyNew);
        st.splitIndex = 0;
        saveTopicState(st);
        renderTopicResultsOnly();
      },
      onMarkAllSeen: () => {
        const allItems = Array.isArray(st.result?.items) ? st.result.items : [];
        const marked = markCloudItemsSeen(allItems);
        if (st.onlyUnseen) {
          renderTopicResultsOnly();
        } else {
          liveGridHandle?.markAllVisibleSeen?.();
          resultsToolbar?.patchUnseenCount(0);
        }
        if (marked > 0) inkFeedback(`已标记 ${marked} 条为已看`, { tone: "muted", icon: "none" });
      },
      onViewModeChange: (mode) => {
        const next = normalizeViewMode(mode);
        st.viewMode = next;
        renderTopicResultsOnly();
        onViewModeChange?.(next);
      },
      onSendToEditor: onSendToTopicEditor,
    });
    resultsToolbarHostEl.append(resultsToolbar.el);
    resultsToolbarHostEl.hidden = true;
    bodySlotEl = el("div", { class: "col", style: { gap: "10px" } });

    const searchHeader = el("div", { class: "vr-sticky-subnav vr-sticky-subnav-rank col", style: { gap: "8px" } },
      platBarEl,
      el("div", { class: "vr-topic-searchrow" }, kwInputEl, controlsSlotEl)
    );
    const metaStrip = el("div", { class: "vr-topic-meta-strip" }, metaRowEl, chipRowSlotEl);

    shellWrap = el("div", { class: "vr-rank-view col", style: { gap: "10px" } },
      searchHeader,
      metaStrip,
      noticeSlotEl,
      resultsToolbarHostEl,
      bodySlotEl
    );
    hostEl.append(shellWrap);
  }

  function setKeywordProgrammatically(kw) {
    st.keyword = String(kw || "");
    if (kwInputEl && !isComposing) {
      kwInputEl.value = st.keyword;
    }
  }

  function renderTopicResultsOnly() {
    if (!bodySlotEl || !bodySlotEl.isConnected || !st.result) return;
    withPreservedScroll(() => {
      const prof = currentProfile();
      const allItems = Array.isArray(st.result.items) ? st.result.items : [];
      const topicPrevSet = toPrevKeySet(st.prevItemKeys);
      const stats = computeCloudToolbarStats(allItems, topicPrevSet);
      const hasAnyFollowers = prof.supportsFollowers || stats.hasFollowers;
      if (stats.newCount === 0 && st.onlyNew) {
        st.onlyNew = false;
      }

      const visibleItems = filterAndSortCloudItems(allItems, {
        keyword: st.localKeyword,
        lowFanFilter: st.lowFanFilter,
        clientSort: st.clientSort,
        onlyUnseen: st.onlyUnseen,
        onlyNew: st.onlyNew,
        prevItemKeys: topicPrevSet,
      });
      const exportTitle = `${prof.shortLabel}_${String(st.keyword || "选题").trim()}`;
      if (resultsToolbar) {
        resultsToolbar.update({
          totalCount: stats.totalCount,
          visibleCount: visibleItems.length,
          lowFanCount: stats.lowFanCount,
          amateurCount: stats.amateurCount,
          unseenCount: stats.unseenCount,
          newCount: stats.newCount,
          hasFollowers: hasAnyFollowers,
          hasPublishTime: stats.hasPublishTime,
          lowFanFilter: st.lowFanFilter,
          clientSort: st.clientSort,
          onlyUnseen: st.onlyUnseen,
          onlyNew: st.onlyNew,
          viewMode: st.viewMode,
          exportTitle,
          visibleItems,
        });
      }

      clear(bodySlotEl);
      liveGridHandle = renderCloudCardsGrid(bodySlotEl, visibleItems, {
        savedKeys: st.savedKeys,
        keyPrefix: `${prof.action}:${st.keyword}`,
        source: "topic",
        cardSize: st.cardSize,
        viewMode: st.viewMode,
        clientSort: st.clientSort,
        selectedIndex: st.splitIndex,
        onSelectIndex: (idx) => { st.splitIndex = idx; },
        emptyText: (st.lowFanFilter === "all" && !st.localKeyword.trim() && !st.onlyUnseen && !st.onlyNew)
          ? "未找到匹配的爆款选题，可以换个关键词或关闭精准匹配重试。"
          : "当前本地筛选下暂无匹配作品，可点击右上「× 重置」继续查看。",
        showRankSeal: st.clientSort === "default",
        prevItemKeys: topicPrevSet,
        hideTopSendBtn: true,
        onSeenChanged: () => {
          const nextUnseen = allItems.filter((it) => !isCloudItemSeen(it)).length;
          resultsToolbar?.patchUnseenCount(nextUnseen);
        },
        onSavedToVault,
        onTrackedAccount,
        onOpenRankItem,
        onSearchTopic,
        onSendToTopicEditor,
        onFeedTopicSample,
      });

      if (prof.supportsPages && activeHost) {
        bodySlotEl.append(
          el("div", { class: "vr-topic-pager" },
            el("button", {
              type: "button",
              class: "btn btn-sm",
              disabled: st.page <= 1 || st.querying,
              onClick: () => {
                st.page = Math.max(1, st.page - 1);
                const sh = activeHost.closest("main") || document.getElementById("main");
                if (sh) sh.scrollTop = 0;
                void activateTopicSelection(activeHost);
              },
            }, "← 上一页"),
            el("span", { class: "muted", style: { fontSize: "12.5px" } }, `第 ${st.page} 页`),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              disabled: st.page >= 5 || st.querying,
              onClick: () => {
                st.page = Math.min(5, st.page + 1);
                const sh = activeHost.closest("main") || document.getElementById("main");
                if (sh) sh.scrollTop = 0;
                void activateTopicSelection(activeHost);
              },
            }, "下一页 →")
          )
        );
      }
    });
  }

  function render(hostEl, { quoteOnly = false } = {}) {
    if (!hostEl || !hostEl.isConnected) return;
    ensureShell(hostEl);

    const prof = currentProfile();
    const q = st.quote;
    const lc = st.localCache;
    const needLogin = !isLoggedIn() || /登录|401/.test(st.quoteError);
    const insufficient = Boolean(q && !q.isFree && !q.isTrial && !q.affordable);
    const hasKw = Boolean(String(st.keyword || "").trim());

    if (kwInputEl.placeholder !== prof.ph) kwInputEl.placeholder = prof.ph;
    if (!isComposing && document.activeElement !== kwInputEl && kwInputEl.value !== st.keyword) {
      kwInputEl.value = st.keyword;
    }

    clear(platBarEl);
    platBarEl.append(
      ...TOPIC_SEARCH_PROFILES.map((p) => el("button", {
        type: "button",
        role: "tab",
        class: "pp-pack-pill" + (p.id === st.profileId ? " is-active" : ""),
        onClick: () => {
          if (p.id === st.profileId) return;
          st.profileId = p.id;
          st.sort = p.defaultSort || "";
          if (!p.supportsExact) st.exactMatch = false;
          st.page = 1;
          st.notice = "";
          void activateTopicSelection(hostEl);
        },
      }, p.label))
    );

    const sortControl = prof.sorts.length
      ? el("div", { class: "vr-cloud-seg vr-topic-sort-seg", role: "group", "aria-label": "搜索排序方式" },
          ...prof.sorts.map((s) => el("button", {
            type: "button",
            class: "vr-cloud-seg-btn" + (s.value === st.sort ? " is-active" : ""),
            "aria-pressed": String(s.value === st.sort),
            onClick: () => {
              if (st.sort === s.value) return;
              st.sort = s.value;
              st.page = 1;
              void activateTopicSelection(hostEl);
            },
          }, s.label))
        )
      : null;

    const exactToggle = prof.supportsExact
      ? el("label", { class: "vr-topic-check" },
          el("input", {
            type: "checkbox",
            checked: st.exactMatch,
            onChange: (e) => {
              st.exactMatch = Boolean(e.currentTarget.checked);
              st.page = 1;
              void activateTopicSelection(hostEl);
            },
          }),
          el("span", null, "精准匹配")
        )
      : null;

    const isTopicArchiveReplay = Boolean(lc?.hit && !lc.fresh && st.result);

    function buildActionBtn() {
      if (needLogin && !st.result) {
        return el("button", {
          type: "button",
          class: "btn btn-primary btn-sm",
          disabled: !hasKw,
          onClick: () => void runTopicSearch(hostEl, false),
        }, "搜索爆款");
      }
      if (insufficient && !st.result) {
        return el("button", {
          type: "button",
          class: "btn btn-primary btn-sm",
          disabled: !hasKw,
          onClick: () => openInsufficientCashModal({
            openWallet,
            balanceCents: st.balanceCents,
            requiredCents: q?.priceCents ?? null,
          }),
        }, "搜索爆款");
      }
      if (isTopicArchiveReplay) {
        return el("button", {
          type: "button",
          class: "btn btn-primary btn-sm",
          disabled: st.querying,
          title: "获取今日最新爆款，旧期快照完整保留在历史版本中",
          onClick: () => void runTopicSearch(hostEl, false),
        }, st.querying ? "更新中…" : "↻ 更新至今日最新");
      }
      if (lc?.hit && st.result && !q) {
        return el("button", {
          type: "button",
          class: "btn btn-sm",
          disabled: st.quoteLoading || st.querying,
          onClick: () => void fetchQuote(hostEl),
        }, st.quoteLoading ? "检查中…" : "↻ 检查更新");
      }
      if (q?.isFree && st.result) {
        return el("button", {
          type: "button",
          class: "btn btn-sm",
          disabled: st.querying || !q.canRefresh,
          onClick: async () => {
            if (!q.canRefresh) return toast(`冷却中，约 ${fmtCooldown(q.refreshCooldownLeftSec)} 后可刷新`);
            const ok = await confirmModal({
              title: "强制刷新关键词找爆款",
              message: `强制刷新「${st.keyword.trim()}」将跳过缓存实时拉取最新作品，旧快照仍会保留在历史期数中。`,
              tone: "billing",
              rows: [
                { label: "本次费用", value: `${fmtYuanCents(q.basePriceCents)}（强制实时拉取）`, accent: true },
                { label: "费用保障", value: "失败自动退回" },
              ],
              confirmText: `确认刷新 (${fmtYuanCents(q.basePriceCents)})`,
            });
            if (ok) void runTopicSearch(hostEl, true);
          },
        }, st.querying ? "刷新中…" : (q.canRefresh ? "↻ 强制刷新" : `↻ ${fmtCooldown(q.refreshCooldownLeftSec)}后可刷`));
      }
      return el("button", {
        type: "button",
        class: "btn btn-primary btn-sm",
        disabled: !hasKw || st.querying,
        onClick: () => void runTopicSearch(hostEl, false),
      }, st.querying ? "搜索中…" : "搜索爆款");
    }

    const pinBtn = el("button", {
      type: "button",
      class: "btn btn-sm" + (isPinnedCurrent() ? " btn-primary" : ""),
      title: "收藏常用关键词，一键直达本地缓存",
      onClick: () => togglePinCurrent(hostEl),
    }, isPinnedCurrent() ? "★ 已收藏词" : "☆ 收藏词");

    clear(controlsSlotEl);
    controlsSlotEl.append(...[sortControl, exactToggle, pinBtn, buildActionBtn()].filter(Boolean));

    function buildStatusPill() {
      if (isTopicArchiveReplay) {
        const ago = fmtRelativeAgo(lc.fetchedAt);
        return el("span", {
          class: "vr-cloud-pill is-archive",
          title: fmtArchiveRemainDays(lc.fetchedAt),
        }, `历史档案${ago ? ` · ${ago}` : ""}`);
      }
      if (lc?.hit && lc.fresh) {
        const ago = fmtRelativeAgo(lc.fetchedAt);
        return el("span", { class: "vr-cloud-pill is-free" }, `已存档 180 天${ago ? ` · ${ago}` : ""}`);
      }
      if (q?.billingMode === "free_trial") {
        return el("span", { class: "vr-cloud-pill is-free" },
          q.trialRemaining !== null ? `活动体验 · 剩 ${q.trialRemaining} 次` : "活动体验"
        );
      }
      return el("span", { class: "vr-cloud-pill" }, prof.badge);
    }

    const topicVerSel = createVersionTimelineBar(st.versions, st.activeVersionId, (chosen) => {
      void activateTopicSelection(hostEl, { versionId: chosen.id });
    }, { compact: true });
    const topicPrevSet = Array.isArray(st.prevItemKeys) && st.prevItemKeys.length ? new Set(st.prevItemKeys) : null;
    const topicNewCount = (topicPrevSet && Array.isArray(st.result?.items))
      ? st.result.items.filter((it) => { const fp = viralItemFingerprintJS(it); return fp && !topicPrevSet.has(fp); }).length
      : 0;

    clear(metaRowEl);
    metaRowEl.append(...[
      el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
        buildStatusPill(),
        topicVerSel,
        topicNewCount > 0 ? el("span", { class: "vr-new-badge" }, `🆕 +${topicNewCount}`) : null
      ),
    ].filter(Boolean));

    const normKwKey = (s) => String(s || "").replace(/\s+/g, "").toLowerCase();
    const pinnedOrCached = [];
    const seenChipKey = new Set();
    for (const p of st.pins) {
      const profMatch = TOPIC_SEARCH_PROFILES.find((x) => x.id === p.profileId);
      if (!profMatch) continue;
      const key = `${profMatch.action}::${normKwKey(p.keyword)}`;
      if (seenChipKey.has(key)) continue;
      seenChipKey.add(key);
      const histRow = st.cachedHistory.find((h) => h.action === profMatch.action && normKwKey(h.scope) === normKwKey(p.keyword));
      pinnedOrCached.push({
        profile: profMatch,
        keyword: p.keyword,
        pinned: true,
        cached: Boolean(histRow?.fresh),
        archived: Boolean(histRow && !histRow.fresh),
        fetchedAt: histRow?.fetchedAt || "",
        sort: "",
        exactMatch: false,
        page: 1,
      });
    }
    for (const h of st.cachedHistory) {
      const profMatch = TOPIC_SEARCH_PROFILES.find((x) => x.action === h.action);
      if (!profMatch || !h.scope) continue;
      const key = `${profMatch.action}::${normKwKey(h.scope)}`;
      if (seenChipKey.has(key)) continue;
      seenChipKey.add(key);
      const parsedMeta = parseTopicScopeMeta(h.rankDate);
      pinnedOrCached.push({
        profile: profMatch,
        keyword: h.scope,
        pinned: false,
        cached: Boolean(h.fresh),
        archived: !h.fresh,
        fetchedAt: h.fetchedAt || "",
        sort: parsedMeta.sort,
        exactMatch: parsedMeta.exactMatch,
        page: parsedMeta.page,
      });
    }

    clear(chipRowSlotEl);
    chipRowSlotEl.style.display = pinnedOrCached.length ? "" : "none";
    if (pinnedOrCached.length) {
      chipRowSlotEl.append(
        el("span", { class: "muted", style: { fontSize: "11.5px", flexShrink: 0 } }, "常用 / 已缓存："),
        ...pinnedOrCached.slice(0, 10).map((chip) => {
          const active = chip.profile.id === st.profileId && normKwKey(chip.keyword) === normKwKey(st.keyword);
          const ago = fmtRelativeAgo(chip.fetchedAt);
          const prefixIcon = chip.pinned ? "★ " : (chip.cached ? "✓ " : (chip.archived ? "📦 " : ""));
          const tip = chip.cached
            ? "本地已沉淀，点击秒开"
            : (chip.archived ? `${ago || "近期"}已存档，点击秒开` : `切换到 ${chip.profile.shortLabel}「${chip.keyword}」`);
          return el("button", {
            type: "button",
            class: "vr-sample-chip" + (active ? " is-active" : "") + (chip.cached ? " is-cached" : (chip.archived ? " is-archived" : "")),
            title: tip,
            onClick: () => {
              st.profileId = chip.profile.id;
              setKeywordProgrammatically(chip.keyword);
              if (chip.sort && chip.profile.sorts.some((s) => s.value === chip.sort)) st.sort = chip.sort;
              else st.sort = chip.profile.defaultSort || "";
              st.exactMatch = Boolean(chip.exactMatch);
              st.page = chip.page || 1;
              void activateTopicSelection(hostEl);
            },
          }, `${prefixIcon}${chip.profile.shortLabel} · ${chip.keyword}`);
        })
      );
    }

    if (quoteOnly && bodySlotEl.childElementCount > 0 && (st.result || (Boolean(bodySlotEl.querySelector(".vr-rank-gate-actions")) === hasKw))) {
      const gateTitle = bodySlotEl.querySelector(".vr-rank-gate-title");
      const gateActs = bodySlotEl.querySelector(".vr-rank-gate-actions");
      if (gateTitle) {
        gateTitle.textContent = hasKw ? `${prof.label} ·「${st.keyword.trim()}」` : "按平台 + 关键词直击全网爆款选题";
      }
      if (gateActs && hasKw) {
        clear(gateActs);
        gateActs.append(buildActionBtn());
      }
      return;
    }

    clear(noticeSlotEl);
    const noticeNodes = [
      showFirstUseNotice ? buildFirstUseNoticeEl(() => { showFirstUseNotice = false; }) : null,
      st.error ? el("div", { class: "vr-cloud-err" }, st.error) : null,
    ].filter(Boolean);
    if (noticeNodes.length) noticeSlotEl.append(...noticeNodes);
    noticeSlotEl.hidden = noticeNodes.length === 0;

    if (st.result) {
      resultsToolbarHostEl.hidden = false;
      renderTopicResultsOnly();
    } else {
      resultsToolbarHostEl.hidden = true;
      liveGridHandle = null;
      clear(bodySlotEl);
      bodySlotEl.append(
        el("div", { class: "vr-rank-gate" },
          el("strong", { class: "vr-rank-gate-title" },
            hasKw ? `${prof.label} ·「${st.keyword.trim()}」` : "按平台 + 关键词直击全网爆款选题"
          ),
          el("p", { class: "vr-rank-gate-desc muted" },
            "输入如「亚马逊广告」，一键检索全网高赞笔记、视频与文章；已查结果自动沉淀至 180 天历史档案，「小红书 · 爆款洞察」与「抖音」支持自动标出低粉黑马并按赞粉比筛选。"
          ),
          hasKw
            ? el("div", { class: "vr-rank-gate-actions" }, buildActionBtn())
            : el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", justifyContent: "center" } },
                ...(() => {
                  const dyn = typeof getSuggestedKeywords === "function" ? (getSuggestedKeywords() || []) : [];
                  const merged = [];
                  const seen = new Set();
                  for (const kw of [...dyn, "亚马逊广告", "AI 提示词", "小红书起号", "独立开发"]) {
                    const s = String(kw || "").trim();
                    if (!s || seen.has(s.toLowerCase())) continue;
                    seen.add(s.toLowerCase());
                    merged.push(s);
                    if (merged.length >= 8) break;
                  }
                  return merged;
                })().map((sample) => el("button", {
                  type: "button",
                  class: "vr-sample-chip",
                  onClick: () => {
                    setKeywordProgrammatically(sample);
                    st.page = 1;
                    void activateTopicSelection(hostEl);
                  },
                }, sample))
              )
        )
      );
    }
  }

  let activeHostEl = null;

  function isCurrentlyInsufficient() {
    const q = st.quote;
    return Boolean(q && !q.isFree && !q.isTrial && !q.affordable);
  }

  return {
    mount(hostEl) {
      activeHostEl = hostEl;
      render(hostEl);
      void refreshHistoryIndex(hostEl);
      if (String(st.keyword || "").trim()) {
        if (!st.result) {
          void activateTopicSelection(hostEl);
        } else if (isCurrentlyInsufficient() && !st.quoteLoading) {
          void fetchQuote(hostEl);
        }
      }
    },
    refresh(hostEl) {
      activeHostEl = hostEl;
      void refreshHistoryIndex(hostEl);
      if (String(st.keyword || "").trim()) {
        void fetchQuote(hostEl);
      }
    },
    setCardSize(sizeKey) {
      const next = normalizeCardSize(sizeKey);
      st.cardSize = next;
      if (st.viewMode === "grid" && liveGridHandle) {
        liveGridHandle.setCardSize(next);
      }
    },
    setViewMode(mode) {
      const next = normalizeViewMode(mode);
      if (st.viewMode === next) return;
      st.viewMode = next;
      resultsToolbar?.setViewMode(next);
      if (st.result) renderTopicResultsOnly();
    },
    onBalanceRefresh({ force = false } = {}) {
      if (!activeHostEl || !activeHostEl.isConnected) return;
      if (!String(st.keyword || "").trim() || st.quoteLoading) return;
      if (force || isCurrentlyInsufficient()) {
        void fetchQuote(activeHostEl);
      }
    },
    openWithKeyword(hostEl, keyword, { preferredPlatform } = {}) {
      const kw = String(keyword || "").trim();
      if (!kw) return;
      const platMap = {
        douyin: "douyin_works",
        wechat_article: "wechat_works",
        wechat_channels: "channels_works",
      };
      const targetId = platMap[preferredPlatform] || "xhs_insight";
      const targetProf = TOPIC_SEARCH_PROFILES.find((p) => p.id === targetId) || TOPIC_SEARCH_PROFILES[0];
      st.profileId = targetProf.id;
      st.sort = targetProf.defaultSort || "";
      st.exactMatch = false;
      st.page = 1;
      st.lowFanFilter = "all";
      st.result = null;
      st.localCache = null;
      st.quote = null;
      st.error = "";
      st.notice = "";
      setKeywordProgrammatically(kw);
      saveTopicState(st);
      if (hostEl && hostEl.isConnected) {
        activeHostEl = hostEl;
        void activateTopicSelection(hostEl);
      }
    },
  };
}


/**
 * TAB 5: 🗂 历史数据档案 — 180-Day Dual-Perspective Viral Asset Center (#930).
 * Perspective 1: 🔥 全部爆款池 (deduplicated post-centric pool, zero keyword gate, L1/L2 virtualization)
 * Perspective 2: 🗂 拉取记录 (server-paginated snapshot directory, collapsible month accordion, zero scroll-jump)
 */
export function createCloudArchiveController({
  onSavedToVault,
  onTrackedAccount,
  onOpenRankItem,
  openWallet,
  onSearchTopic,
  onSendToTopicEditor,
  onFeedTopicSample,
  onCountChange,
  initialCardSize = "2x",
  initialViewMode = "grid",
  showViewModeSwitcher = false,
  onViewModeChange = null,
} = {}) {
  const ARCHIVE_PAGE_SIZE = 50;
  const SIDEBAR_PLATFORMS = [
    { id: "", short: "全", title: "全部平台" },
    { id: "xiaohongshu", short: "红", title: "小红书" },
    { id: "wechat_article", short: "公", title: "公众号" },
    { id: "douyin", short: "抖", title: "抖音" },
    { id: "wechat_channels", short: "视", title: "视频号" },
    { id: "hotspot", short: "热", title: "全网热搜" },
  ];
  const SIDEBAR_CATEGORIES = [
    { id: "all", label: "全部" },
    { id: "pinned", label: "★ 置顶" },
    { id: "rank", label: "🏆 榜单" },
    { id: "topic", label: "🔍 选题" },
  ];

  const st = {
    perspective: "pool", // pool | records
    category: "all", // all | pinned | rank | topic
    platform: "", // "" | xiaohongshu | wechat_article | douyin | wechat_channels | hotspot
    query: "",
    items: [],
    totalMatching: 0,
    offset: 0,
    hasMore: false,
    facets: {
      byCategory: {},
      byPlatform: {},
      byMonth: [],
    },
    expandedMonths: new Set(),
    monthExtraItems: new Map(), // monthKey -> ArchiveEntry[]
    monthPaging: new Map(), // monthKey -> { offset, hasMore, total }
    fetchedMonths: new Set(),
    loadingMonths: new Set(),
    recordsLoaded: false,
    summary: {
      totalArchives: 0,
      totalVersions: 0,
      totalItems: 0,
      uniquePosts: 0,
      pinnedCount: 0,
      storageBytes: 0,
      retentionDays: 180,
      expiringSoonCount: 0,
      backfillReady: true,
    },
    cloudSynced: false,
    loadingList: false,
    loadingMoreList: false,
    syncingCloud: false,
    listError: "",
    // Selected archive detail
    selectedKey: "",
    detailLoading: false,
    detailError: "",
    detailData: null,
    detailQuote: null,
    detailBalanceCents: null,
    detailQuoteLoading: false,
    updatingDetail: false,
    localKeyword: "",
    lowFanFilter: "all",
    clientSort: "default",
    onlyUnseen: false,
    onlyNew: false,
    cardSize: normalizeCardSize(initialCardSize),
    viewMode: normalizeViewMode(initialViewMode),
    detailSplitIndex: 0,
    savedKeys: new Set(),
    savedKeysHydrated: false,
    batchUpdating: false,
  };

  let activeHost = null;
  let listSeq = 0;
  let detailSeq = 0;
  let sidebarSearchDebounce = null;
  let sidebarInputComposing = false;

  // Persistent DOM shell refs
  let shellWrap = null;
  let overviewSlotEl = null;
  let perspectiveTabsEl = null;
  let listErrSlotEl = null;
  let poolWrapEl = null;
  let splitLayoutEl = null;
  let leftPlatformBarEl = null;
  let leftFilterBarEl = null;
  let sidebarSearchInputEl = null;
  let listScrollEl = null;
  let leftFootSlotEl = null;
  let rightPaneEl = null;
  let detailHeadSlotEl = null;
  let detailToolbarHostEl = null;
  let detailToolbar = null;
  let detailGridSlotEl = null;
  let liveDetailGridHandle = null;

  const handleSavedToVault = async (savedItem) => {
    if (savedItem) {
      markSavedKeyVariants(st.savedKeys, savedItem, savedItem.id || "");
    }
    poolCtrl?.syncSavedState?.();
    if (typeof onSavedToVault === "function") {
      await onSavedToVault(savedItem);
    }
  };

  const poolCtrl = createArchivePostPoolController({
    savedKeys: st.savedKeys,
    onSavedToVault: handleSavedToVault,
    onTrackedAccount,
    onOpenRankItem,
    onSearchTopic,
    onSendToTopicEditor,
    onFeedTopicSample,
    onJumpToSnapshot: ({ cacheKey, versionId }) => {
      if (!activeHost) return;
      void openSnapshotInternal(activeHost, { cacheKey, versionId });
    },
    onViewModeChange: (mode) => {
      const next = normalizeViewMode(mode);
      st.viewMode = next;
      detailToolbar?.setViewMode(next);
      onViewModeChange?.(next);
    },
    initialCardSize: st.cardSize,
    initialViewMode: st.viewMode,
    showViewModeSwitcher,
  });

  function archiveDisplayTitle(ent) {
    if (!ent) return "未命名档案";
    const act = String(ent.action || "");
    const scope = String(ent.scope || "").trim();
    const rawLabel = String(ent.label || "").trim();
    const mappedLabel = ARCHIVE_ACTION_LABELS[act] || "";
    const label = (rawLabel && !rawLabel.includes(".")) ? rawLabel : (mappedLabel || rawLabel || act);
    if (act.startsWith("rank.")) {
      const parts = [label];
      if (scope) parts.push(scope);
      if (ent.rankDate && !scope.includes(ent.rankDate)) parts.push(ent.rankDate);
      return parts.join(" · ");
    }
    if (scope) {
      const prof = TOPIC_SEARCH_PROFILES.find((p) => p.action === act);
      return `${prof ? prof.shortLabel : label} · ${scope}`;
    }
    return label;
  }

  function archiveShortPlatform(ent) {
    const p = String(ent?.platform || "").toLowerCase();
    const a = String(ent?.action || "").toLowerCase();
    if (p === "xiaohongshu" || a.includes("xhs")) return { label: "小红书", cls: "is-xhs" };
    if (p === "douyin" || a.includes("douyin")) return { label: "抖音", cls: "is-dy" };
    if (p === "wechat_channels" || a.includes("channels")) return { label: "视频号", cls: "is-sph" };
    if (p === "hotspot" || p === "multi" || a.includes("hotspot")) return { label: "热搜", cls: "is-hot" };
    return { label: "公众号", cls: "is-wx" };
  }

  function entryFetchedAt(ent) {
    return ent?.latestFetchedAt || ent?.fetchedAt || "";
  }

  function monthKeyOfArchive(ent) {
    const rawM = String(ent?.month || "").trim();
    if (/^\d{4}-\d{2}$/.test(rawM)) return rawM;
    const iso = entryFetchedAt(ent);
    const m = String(iso).match(/^(\d{4}-\d{2})/);
    if (m) return m[1];
    const ms = Date.parse(iso);
    if (Number.isFinite(ms)) {
      const d = new Date(ms);
      return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}`;
    }
    return "older";
  }

  function formatArchiveMonthTitle(mk) {
    const m = String(mk || "").match(/^(\d{4})-(\d{2})$/);
    if (m) return `${m[1]}年${Number(m[2])}月`;
    return "更早";
  }

  function findKnownArchiveByKey(cacheKey) {
    if (!cacheKey) return null;
    const hit = st.items.find((x) => x.cacheKey === cacheKey);
    if (hit) return hit;
    for (const rows of st.monthExtraItems.values()) {
      const found = rows.find((x) => x.cacheKey === cacheKey);
      if (found) return found;
    }
    return null;
  }

  function buildRefreshParamsForEntry(ent) {
    if (ent?.canonicalParams && typeof ent.canonicalParams === "object" && Object.keys(ent.canonicalParams).length > 0) {
      return ent.canonicalParams;
    }
    const act = String(ent?.action || "");
    if (act.startsWith("rank.")) {
      const p = {};
      if (ent.rankDate) p.date = ent.rankDate;
      if (ent.scope) {
        if (act === "rank.hotspot") p.platform = Number(ent.scope) || 2;
        else p.category = ent.scope;
      }
      return p;
    }
    const p = { keyword: ent?.scope || "" };
    const meta = parseTopicScopeMeta(ent?.rankDate || "");
    if (act === "xhs.viral_insight") {
      p.page = meta.page || 1;
      p.pageSize = 20;
    } else if (act === "channels.search_works") {
      p.sort = meta.sort || "最新";
      p.page = meta.page || 1;
      p.exactMatch = Boolean(meta.exactMatch);
    } else {
      if (meta.sort) p.sortType = meta.sort;
      p.offset = Math.max(0, ((meta.page || 1) - 1) * 20);
      p.exactMatch = Boolean(meta.exactMatch);
    }
    return p;
  }

  async function ensureSavedKeysHydrated() {
    if (st.savedKeysHydrated) return;
    st.savedKeysHydrated = true;
    await hydrateVaultSavedKeys(st.savedKeys);
    poolCtrl?.syncSavedState?.();
    if (st.perspective === "records" && st.detailData?.result) {
      renderDetailItemsOnly();
    }
  }

  async function fetchSummaryOnly() {
    try {
      const res = await api("GET", "/api/viral/cloud/archive/summary");
      if (res && typeof res === "object") {
        st.summary = { ...st.summary, ...res };
        if (typeof onCountChange === "function") {
          onCountChange(Number(st.summary.totalArchives || 0));
        }
        renderOverviewBar();
        renderPerspectiveTabs();
      }
    } catch {
      // Ignore silent summary fetch errors
    }
  }

  function ensureShell(hostEl) {
    if (!hostEl || !hostEl.isConnected) return false;
    if (shellWrap && shellWrap.parentElement === hostEl) return true;
    clear(hostEl);

    overviewSlotEl = el("div", { class: "col" });
    perspectiveTabsEl = el("div", { class: "vr-ap-perspective-bar", role: "tablist", "aria-label": "历史档案视角切换" });
    listErrSlotEl = el("div", { class: "col" });

    // Perspective 1: Post Pool host
    poolWrapEl = el("div", { class: "vr-ap-host col" });

    // Perspective 2: Snapshot Records master-detail
    leftPlatformBarEl = el("div", { class: "vr-archive-plat-pills", role: "group", "aria-label": "按平台筛选档案" });
    leftFilterBarEl = el("div", { class: "vr-archive-cat-pills row", role: "group", "aria-label": "按分类筛选档案" });

    sidebarSearchInputEl = el("input", {
      type: "search",
      class: "input vr-archive-sidebar-search",
      placeholder: "筛档案名称、榜单或搜索词…",
      value: st.query,
      "aria-label": "筛选拉取记录",
    });

    const queueSidebarSearch = (val) => {
      st.query = val;
      clearTimeout(sidebarSearchDebounce);
      sidebarSearchDebounce = setTimeout(() => {
        if (activeHost && activeHost.isConnected && !sidebarInputComposing) {
          void loadArchiveList(activeHost, { syncCloud: false, append: false });
        }
      }, 260);
    };

    sidebarSearchInputEl.addEventListener("compositionstart", () => {
      sidebarInputComposing = true;
      clearTimeout(sidebarSearchDebounce);
    });
    sidebarSearchInputEl.addEventListener("compositionend", () => {
      sidebarInputComposing = false;
      queueSidebarSearch(String(sidebarSearchInputEl.value || ""));
    });
    sidebarSearchInputEl.addEventListener("input", (e) => {
      if (e.isComposing || sidebarInputComposing) return;
      queueSidebarSearch(String(sidebarSearchInputEl.value || ""));
    });
    sidebarSearchInputEl.addEventListener("keydown", (e) => {
      if (e.isComposing || sidebarInputComposing || e.keyCode === 229) return;
      if (e.key === "Enter") {
        e.preventDefault();
        clearTimeout(sidebarSearchDebounce);
        st.query = String(sidebarSearchInputEl.value || "");
        if (activeHost) void loadArchiveList(activeHost, { syncCloud: false, append: false });
      } else if (e.key === "Escape" && sidebarSearchInputEl.value) {
        e.preventDefault();
        sidebarSearchInputEl.value = "";
        st.query = "";
        clearTimeout(sidebarSearchDebounce);
        if (activeHost) void loadArchiveList(activeHost, { syncCloud: false, append: false });
      }
    });

    const sidebarSearchBox = el("div", { class: "vr-archive-sidebar-search-wrap" }, sidebarSearchInputEl);
    listScrollEl = el("div", { class: "vr-archive-list-scroll" });
    leftFootSlotEl = el("div", { class: "col" });
    const leftPane = el("aside", { class: "vr-archive-sidebar col" },
      leftPlatformBarEl,
      leftFilterBarEl,
      sidebarSearchBox,
      listScrollEl,
      leftFootSlotEl
    );

    detailHeadSlotEl = el("div", { class: "col" });
    detailToolbarHostEl = el("div", { class: "col" });
    detailToolbar = createCloudResultsToolbar({
      initialKeyword: st.localKeyword,
      initialLowFan: st.lowFanFilter,
      initialSort: st.clientSort,
      initialOnlyUnseen: st.onlyUnseen,
      initialOnlyNew: st.onlyNew,
      initialViewMode: st.viewMode,
      showViewModeSwitcher,
      placeholder: "筛当前档案标题 / 作者…",
      onChange: (next) => {
        st.localKeyword = next.keyword;
        st.lowFanFilter = next.lowFanFilter;
        st.clientSort = next.clientSort;
        st.onlyUnseen = Boolean(next.onlyUnseen);
        st.onlyNew = Boolean(next.onlyNew);
        st.detailSplitIndex = 0;
        renderDetailItemsOnly();
      },
      onMarkAllSeen: () => {
        const allItems = Array.isArray(st.detailData?.result?.items) ? st.detailData.result.items : [];
        const marked = markCloudItemsSeen(allItems);
        if (st.onlyUnseen) {
          renderDetailItemsOnly();
        } else {
          liveDetailGridHandle?.markAllVisibleSeen?.();
          detailToolbar?.patchUnseenCount(0);
        }
        if (marked > 0) inkFeedback(`已标记 ${marked} 条为已看`, { tone: "muted", icon: "none" });
      },
      onViewModeChange: (mode) => {
        const next = normalizeViewMode(mode);
        st.viewMode = next;
        poolCtrl.setViewMode(next);
        renderDetailItemsOnly();
        onViewModeChange?.(next);
      },
      onSendToEditor: onSendToTopicEditor,
    });
    detailToolbarHostEl.append(detailToolbar.el);
    detailToolbarHostEl.hidden = true;
    detailGridSlotEl = el("div", { class: "col", style: { gap: "10px" } });
    rightPaneEl = el("section", { class: "vr-archive-detail col" },
      detailHeadSlotEl,
      detailToolbarHostEl,
      detailGridSlotEl
    );
    splitLayoutEl = el("div", { class: "vr-archive-split" }, leftPane, rightPaneEl);

    shellWrap = el("div", { class: "vr-archive-view col", style: { gap: "8px" } },
      overviewSlotEl,
      perspectiveTabsEl,
      listErrSlotEl,
      poolWrapEl,
      splitLayoutEl
    );
    hostEl.append(shellWrap);
    return true;
  }

  function updateActiveRowClassesInPlace() {
    if (!listScrollEl || !listScrollEl.isConnected) return;
    listScrollEl.querySelectorAll(".vr-archive-item").forEach((row) => {
      const isAct = row.dataset.cacheKey === st.selectedKey;
      row.classList.toggle("is-active", isAct);
      row.setAttribute("aria-current", isAct ? "true" : "false");
    });
  }

  function selectArchiveInPlace(hostEl, ent, opts = {}) {
    if (!ent) return;
    st.selectedKey = ent.cacheKey;
    // HP-003: update active row highlight in-place, NEVER rebuild listScrollEl
    updateActiveRowClassesInPlace();
    void loadArchiveDetail(hostEl, ent, opts);
  }

  async function loadMonthBucketItems(monthKey, { append = false } = {}) {
    if (!monthKey || st.loadingMonths.has(monthKey)) return;
    const prevMeta = st.monthPaging.get(monthKey) || { offset: 0, hasMore: false, total: 0 };
    const reqOffset = append ? prevMeta.offset : 0;
    st.loadingMonths.add(monthKey);
    const existingBtn = listScrollEl?.querySelector?.(`.vr-archive-month-more-btn[data-month="${CSS.escape(monthKey)}"]`);
    if (append && existingBtn) {
      existingBtn.disabled = true;
      existingBtn.textContent = "正在加载该月更多记录…";
    } else {
      renderLeftListOnly({ preserveScroll: true });
    }
    try {
      const qs = new URLSearchParams({
        sync: "0",
        category: st.category || "all",
        month: monthKey,
        offset: String(reqOffset),
        limit: String(ARCHIVE_PAGE_SIZE),
      });
      if (st.platform) qs.set("platform", st.platform);
      if (st.query.trim()) qs.set("q", st.query.trim());
      const res = await api("GET", `/api/viral/cloud/archive?${qs.toString()}`);
      const rows = Array.isArray(res?.items) ? res.items : [];
      const merged = append ? [...(st.monthExtraItems.get(monthKey) || [])] : [];
      const seen = new Set(merged.map((x) => x.cacheKey));
      for (const r of rows) {
        if (r?.cacheKey && !seen.has(r.cacheKey)) {
          seen.add(r.cacheKey);
          merged.push(r);
        }
      }
      st.monthExtraItems.set(monthKey, merged);
      const nextOffset = reqOffset + rows.length;
      const totalM = Number(res?.totalMatching ?? merged.length) || merged.length;
      const hasMoreM = typeof res?.hasMore === "boolean"
        ? res.hasMore
        : (rows.length >= ARCHIVE_PAGE_SIZE && nextOffset < totalM);
      st.monthPaging.set(monthKey, { offset: nextOffset, hasMore: hasMoreM, total: totalM });
      st.fetchedMonths.add(monthKey);
    } catch (err) {
      toast(err?.message || `加载 ${formatArchiveMonthTitle(monthKey)} 档案失败`);
    } finally {
      st.loadingMonths.delete(monthKey);
      renderLeftListOnly({ preserveScroll: true });
    }
  }

  async function loadArchiveList(hostEl, { syncCloud = false, append = false, selectAfter = null } = {}) {
    activeHost = hostEl || activeHost;
    if (append && (st.loadingList || st.loadingMoreList || !st.hasMore)) return;
    const seq = ++listSeq;
    const reqOffset = append ? st.offset : 0;

    if (syncCloud) st.syncingCloud = true;
    if (append) {
      st.loadingMoreList = true;
      // Update load-more button in-place without wiping listScrollEl (prevents DOM detach mid-click)
      const lmBtn = listScrollEl?.querySelector?.(".vr-archive-loadmore-btn");
      if (lmBtn) {
        lmBtn.disabled = true;
        lmBtn.textContent = "正在加载更多记录…";
      }
    } else {
      st.loadingList = true;
      st.listError = "";
      st.monthExtraItems.clear();
      st.monthPaging.clear();
      st.fetchedMonths.clear();
      st.loadingMonths.clear();
    }
    renderOverviewBar();
    if (!append && st.perspective === "records") {
      renderLeftListOnly({ preserveScroll: false });
    }

    try {
      const qs = new URLSearchParams({
        sync: syncCloud ? "1" : "0",
        category: st.category || "all",
        offset: String(reqOffset),
        limit: String(ARCHIVE_PAGE_SIZE),
      });
      if (st.platform) qs.set("platform", st.platform);
      if (st.query.trim()) qs.set("q", st.query.trim());

      const res = await api("GET", `/api/viral/cloud/archive?${qs.toString()}`);
      if (seq !== listSeq) return;

      const incoming = Array.isArray(res?.items) ? res.items : [];
      if (append) {
        const seen = new Set(st.items.map((x) => x.cacheKey));
        for (const it of incoming) {
          if (it?.cacheKey && !seen.has(it.cacheKey)) {
            seen.add(it.cacheKey);
            st.items.push(it);
          }
        }
      } else {
        st.items = incoming;
      }

      st.totalMatching = Number(res?.totalMatching ?? res?.summary?.totalArchives ?? st.items.length) || st.items.length;
      st.offset = reqOffset + incoming.length;
      st.hasMore = typeof res?.hasMore === "boolean"
        ? res.hasMore
        : (incoming.length >= ARCHIVE_PAGE_SIZE && st.offset < st.totalMatching);

      if (res?.facets && typeof res.facets === "object") {
        st.facets = {
          byCategory: res.facets.byCategory || {},
          byPlatform: res.facets.byPlatform || {},
          byMonth: Array.isArray(res.facets.byMonth) ? res.facets.byMonth : [],
        };
      }
      if (res?.summary && typeof res.summary === "object") {
        st.summary = { ...st.summary, ...res.summary };
      }
      st.cloudSynced = Boolean(res?.cloudSynced || st.cloudSynced);
      st.recordsLoaded = true;
      st.loadingList = false;
      st.loadingMoreList = false;
      st.syncingCloud = false;

      // Expand the latest month by default on initial load
      if (!append && st.expandedMonths.size === 0) {
        const latestMonth = st.facets.byMonth[0]?.month || (st.items[0] ? monthKeyOfArchive(st.items[0]) : "");
        if (latestMonth) st.expandedMonths.add(latestMonth);
      }

      if (typeof onCountChange === "function") {
        onCountChange(Number(st.summary.totalArchives || st.totalMatching || st.items.length || 0));
      }

      renderOverviewBar();
      renderPerspectiveTabs();
      renderErrorBanner();

      if (syncCloud && st.perspective === "pool") {
        poolCtrl.refresh();
      }

      if (selectAfter) {
        const match = st.items.find((x) =>
          (selectAfter.cacheKey && x.cacheKey === selectAfter.cacheKey)
          || (selectAfter.requestId && (x.latestRequestId === selectAfter.requestId || (x.versions || []).some((v) => v.requestId === selectAfter.requestId)))
        );
        if (match) {
          const mk = monthKeyOfArchive(match);
          if (mk) st.expandedMonths.add(mk);
          st.selectedKey = match.cacheKey;
          renderRecordsSidebarControls();
          renderLeftListOnly({ preserveScroll: false });
          await loadArchiveDetail(activeHost, match, {
            versionId: selectAfter.versionId || "",
            requestId: selectAfter.requestId || "",
          });
          return;
        }
        if (selectAfter.cacheKey || selectAfter.requestId) {
          renderRecordsSidebarControls();
          renderLeftListOnly({ preserveScroll: false });
          await loadArchiveDetailDirect(activeHost, selectAfter);
          return;
        }
      }

      if (st.perspective === "records") {
        renderRecordsSidebarControls();
        renderLeftListOnly({ preserveScroll: append });
        renderLeftFoot();
        if (!append) {
          const stillValid = st.selectedKey && Boolean(findKnownArchiveByKey(st.selectedKey));
          if (!stillValid && st.items.length > 0) {
            st.selectedKey = st.items[0].cacheKey;
            updateActiveRowClassesInPlace();
            await loadArchiveDetail(activeHost, st.items[0]);
          } else if (stillValid && !st.detailData) {
            const cur = findKnownArchiveByKey(st.selectedKey);
            if (cur) await loadArchiveDetail(activeHost, cur);
          } else {
            renderDetailPaneOnly();
          }
        }
      }
    } catch (err) {
      if (seq !== listSeq) return;
      st.loadingList = false;
      st.loadingMoreList = false;
      st.syncingCloud = false;
      st.listError = err?.message || "读取 180 天个人档案失败";
      renderOverviewBar();
      renderErrorBanner();
      if (st.perspective === "records") renderLeftListOnly({ preserveScroll: append });
    }
  }

  async function loadArchiveDetailDirect(hostEl, { cacheKey = "", requestId = "", versionId = "" } = {}) {
    const seq = ++detailSeq;
    st.detailLoading = true;
    st.detailError = "";
    st.detailQuote = null;
    st.detailSplitIndex = 0;
    if (cacheKey) {
      st.selectedKey = cacheKey;
      updateActiveRowClassesInPlace();
    }
    renderDetailPaneOnly();
    try {
      const qs = new URLSearchParams();
      if (cacheKey) qs.set("cacheKey", cacheKey);
      if (versionId) qs.set("versionId", versionId);
      if (requestId) qs.set("requestId", requestId);
      const rep = await api("GET", `/api/viral/cloud/archive/replay?${qs.toString()}`);
      if (seq !== detailSeq) return;
      st.detailData = rep;
      st.selectedKey = rep?.cacheKey || st.selectedKey;
      st.detailLoading = false;
      updateActiveRowClassesInPlace();
      if (rep?.fromCloudReplay) {
        toast("✓ 已从云端 180 天归档恢复并缓存至本机");
        void fetchSummaryOnly();
      }
      renderDetailPaneOnly();
      const curEnt = findKnownArchiveByKey(st.selectedKey);
      if (curEnt && !rep?.fresh) {
        void fetchDetailQuote(hostEl, curEnt, seq);
      }
    } catch (err) {
      if (seq !== detailSeq) return;
      st.detailLoading = false;
      st.detailError = err?.message || "读取历史快照失败";
      renderDetailPaneOnly();
    }
  }

  async function loadArchiveDetail(hostEl, ent, { versionId = "", requestId = "" } = {}) {
    if (!ent) return;
    const seq = ++detailSeq;
    st.selectedKey = ent.cacheKey;
    st.detailLoading = true;
    st.detailError = "";
    st.detailQuote = null;
    st.lowFanFilter = "all";
    st.clientSort = "default";
    st.onlyUnseen = false;
    st.onlyNew = false;
    st.localKeyword = "";
    st.detailSplitIndex = 0;
    detailToolbar?.setKeyword("");
    detailToolbar?.setFilterAndSort({ lowFanFilter: "all", clientSort: "default", onlyUnseen: false, onlyNew: false });
    // HP-003: ONLY update right detail pane, NEVER touch listScrollEl
    renderDetailPaneOnly();
    try {
      const qs = new URLSearchParams({ cacheKey: ent.cacheKey });
      if (versionId) qs.set("versionId", versionId);
      const effReqId = requestId || (ent.source === "cloud" ? ent.latestRequestId : "");
      if (effReqId) qs.set("requestId", effReqId);
      const rep = await api("GET", `/api/viral/cloud/archive/replay?${qs.toString()}`);
      if (seq !== detailSeq) return;
      st.detailData = rep;
      st.detailLoading = false;
      if (rep?.fromCloudReplay) {
        ent.source = "synced";
        toast("✓ 已从云端恢复至本机，后续 0ms 秒开");
      }
      renderDetailPaneOnly();
      if (!rep?.fresh) {
        void fetchDetailQuote(hostEl, ent, seq);
      }
    } catch (err) {
      if (seq !== detailSeq) return;
      st.detailLoading = false;
      st.detailError = err?.message || "打开档案快照失败";
      renderDetailPaneOnly();
    }
  }

  async function fetchDetailQuote(hostEl, ent, seq) {
    if (!ent?.action) return;
    st.detailQuoteLoading = true;
    try {
      const res = await api("POST", "/api/viral/cloud/quote", {
        action: ent.action,
        params: buildRefreshParamsForEntry(ent),
      });
      if (seq !== detailSeq) return;
      const q = normalizeCloudQuoteItem(res?.items?.[0], res);
      st.detailQuote = q;
      st.detailBalanceCents = q?.balanceCents ?? numOrNull(res?.balanceCents ?? res?.balance_cents);
      if (q) {
        syncViralCloudStatusPatch({
          balanceCents: st.detailBalanceCents,
          trialRemaining: q.trialRemaining,
          trialTotal: q.trialTotal,
        });
      }
      st.detailQuoteLoading = false;
      renderDetailPaneOnly();
    } catch {
      if (seq !== detailSeq) return;
      st.detailQuoteLoading = false;
      st.detailQuote = null;
      renderDetailPaneOnly();
    }
  }

  async function updateSelectedArchiveToLatest(hostEl, ent) {
    if (!ent || st.updatingDetail) return;
    const dq = st.detailQuote;
    if (dq && dq.isTrial) {
      const remTxt = dq.trialRemaining !== null ? `（当前剩余 ${dq.trialRemaining} 次）` : "";
      const ok = await confirmModal({
        title: "确认使用体验额度更新档案",
        message: `更新「${archiveDisplayTitle(ent)}」将消耗 1 次活动体验额度${remTxt}，旧期快照完整保留。`,
        tone: "billing",
        confirmText: "确认使用 1 次体验",
      });
      if (!ok) return;
    } else if (dq && !dq.isFree) {
      if (!dq.affordable) {
        openInsufficientCashModal({
          openWallet,
          balanceCents: st.detailBalanceCents,
          requiredCents: dq.priceCents,
        });
        return;
      }
      const overBudget = !isWithinDailyCloudBudget(dq.priceCents);
      if (dq.priceCents >= 20 || overBudget) {
        const ok = await confirmModal({
          title: overBudget ? "已达今日云端预算上限" : "确认更新档案至今日最新",
          message: overBudget
            ? "本次更新将超出今日预算上限，是否仍要继续？"
            : `更新「${archiveDisplayTitle(ent)}」预计 ${fmtYuanCents(dq.priceCents)}，旧期快照完整保留。`,
          tone: "billing",
          confirmText: `确认更新 (${fmtYuanCents(dq.priceCents)})`,
        });
        if (!ok) return;
      }
    }
    st.updatingDetail = true;
    renderDetailPaneOnly();
    try {
      const params = buildRefreshParamsForEntry(ent);
      const res = await api("POST", "/api/viral/cloud/query", {
        action: ent.action,
        params,
        forceRefresh: false,
        idempotencyKey: makeIdemKey("arch"),
      });
      const meta = normalizeCloudQueryMeta(res);
      syncViralCloudStatusPatch({
        balanceCents: meta.balanceCents,
        trialRemaining: meta.trialRemaining,
        trialTotal: meta.trialTotal,
        addSpendCents: meta.chargedCents,
      });
      toast(meta.chargedCents >= 10
        ? `✓ 已更新至今日最新（${fmtYuanCents(meta.chargedCents)}，旧期档案完整保留）`
        : "✓ 已更新至今日最新，旧期档案完整保留并自动标出新上榜");
      st.updatingDetail = false;
      poolCtrl.refresh();
      await loadArchiveList(hostEl, { syncCloud: false, selectAfter: { cacheKey: ent.cacheKey } });
    } catch (err) {
      st.updatingDetail = false;
      if (isInsufficientCashError(err)) {
        openInsufficientCashModal({
          openWallet,
          err,
          balanceCents: st.detailBalanceCents,
          requiredCents: dq?.priceCents ?? null,
        });
      } else {
        toast(err?.message || "更新至今日最新失败");
      }
      renderDetailPaneOnly();
    }
  }

  async function togglePin(hostEl, ent) {
    if (!ent) return;
    const next = !ent.pinned;
    try {
      await api("POST", "/api/viral/cloud/archive/pin", { cacheKey: ent.cacheKey, pinned: next });
      ent.pinned = next;
      ent.pinnedAt = next ? new Date().toISOString() : "";
      if (next) inkFeedback("已置顶", { icon: "pin", tone: "seal" });
      else pulseAnchor(null, "muted");
      poolCtrl.refresh();
      await loadArchiveList(hostEl, { syncCloud: false });
      renderDetailPaneOnly();
    } catch (err) {
      toast(err?.message || "置顶操作失败");
    }
  }

  async function deleteLocalArchive(hostEl, ent, versionId = "") {
    if (!ent) return;
    const ok = await confirmModal({
      title: versionId ? "清理本机该期缓存" : "清理本机缓存",
      message: `仅清理「${archiveDisplayTitle(ent)}」在当前电脑的本地缓存以释放磁盘空间。\n\n云端 180 天个人档案依然完整保留，随时可点击「☁ 同步云端档案」恢复。`,
      confirmText: "确认仅清理本机",
    });
    if (!ok) return;
    try {
      const qs = new URLSearchParams({ cacheKey: ent.cacheKey });
      if (versionId) qs.set("versionId", versionId);
      await api("DELETE", `/api/viral/cloud/archive/item?${qs.toString()}`);
      inkFeedback("已清理本机缓存", { tone: "muted", icon: "none" });
      if (!versionId && st.selectedKey === ent.cacheKey) {
        st.selectedKey = "";
        st.detailData = null;
      }
      poolCtrl.refresh();
      await loadArchiveList(hostEl, { syncCloud: false });
    } catch (err) {
      toast(err?.message || "清理失败");
    }
  }

  async function openPinnedBatchUpdateModal(hostEl) {
    const pinnedEntries = st.items.filter((x) => x.pinned && !x.fresh);
    if (!pinnedEntries.length) {
      toast("当前置顶档案均已在 24h 最新状态，无需更新");
      return;
    }
    const batch = pinnedEntries.slice(0, 20);
    toast("正在核对置顶档案更新状态…");
    let quoteRes = null;
    try {
      quoteRes = await api("POST", "/api/viral/cloud/quote", {
        items: batch.map((e) => ({ action: e.action, params: buildRefreshParamsForEntry(e), forceRefresh: false })),
      });
    } catch (err) {
      toast(err?.message || "批量核对失败，请先登录手绘风账号");
      return;
    }
    const qItems = (Array.isArray(quoteRes?.items) ? quoteRes.items : []).map((q) => normalizeCloudQuoteItem(q, quoteRes));
    const totalCents = Number(quoteRes?.totalCents ?? quoteRes?.total_cents ?? 0);
    const balCents = Number(quoteRes?.balanceCents ?? quoteRes?.balance_cents ?? 0);
    const cacheHits = qItems.filter((q) => q && !q.isFree && !q.isTrial && q.cacheHit).length;
    const freeCnt = qItems.filter((q) => q?.isFree || q?.isTrial).length;
    if (totalCents > 0 && balCents < totalCents) {
      openInsufficientCashModal({ openWallet, balanceCents: balCents, requiredCents: totalCents });
      return;
    }
    const ok = await confirmModal({
      title: `⚡ 批量更新 ${batch.length} 份置顶档案`,
      message: `将逐一更新至今日最新，所有旧期快照均会保留在历史版本中，并自动标出「🆕 新上榜」。`,
      tone: "billing",
      rows: [
        { label: "预计合计", value: totalCents === 0 ? "¥0.00（无需扣费）" : fmtYuanCents(totalCents), accent: true },
        { label: "构成", value: `免扣 ${freeCnt} 份 · 缓存半价 ${cacheHits} 份 · 实时 ${Math.max(0, batch.length - freeCnt - cacheHits)} 份` },
        { label: "当前通用余额", value: fmtYuanCents(balCents) },
      ],
      confirmText: totalCents === 0 ? "立即更新" : `确认更新 (${fmtYuanCents(totalCents)})`,
    });
    if (!ok) return;
    st.batchUpdating = true;
    renderLeftFoot();
    let updated = 0;
    let failed = 0;
    let insufficientErr = null;
    for (const ent of batch) {
      try {
        const res = await api("POST", "/api/viral/cloud/query", {
          action: ent.action,
          params: buildRefreshParamsForEntry(ent),
          forceRefresh: false,
          idempotencyKey: makeIdemKey("batcharch"),
        });
        const meta = normalizeCloudQueryMeta(res);
        syncViralCloudStatusPatch({
          balanceCents: meta.balanceCents,
          trialRemaining: meta.trialRemaining,
          trialTotal: meta.trialTotal,
          addSpendCents: meta.chargedCents,
        });
        updated++;
      } catch (err) {
        failed++;
        if (isInsufficientCashError(err)) {
          insufficientErr = err;
          break;
        }
      }
    }
    st.batchUpdating = false;
    void refreshViralCloudStatus({ force: true });
    if (insufficientErr) {
      openInsufficientCashModal({ openWallet, err: insufficientErr });
    } else {
      toast(`✓ 已更新 ${updated} 份置顶档案${failed > 0 ? `（${failed} 份失败未扣费）` : ""}`);
    }
    poolCtrl.refresh();
    await loadArchiveList(hostEl, { syncCloud: false });
  }

  function renderOverviewBar() {
    if (!overviewSlotEl || !overviewSlotEl.isConnected) return;
    const sum = st.summary || {};
    const totalArchives = Number(sum.totalArchives || st.totalMatching || st.items.length || 0);
    const uniquePosts = Number(sum.uniquePosts || sum.totalItems || 0);
    const expiringSoon = Number(sum.expiringSoonCount || 0);

    clear(overviewSlotEl);
    overviewSlotEl.append(
      el("div", { class: "vr-archive-overview" },
        el("div", { class: "vr-archive-stats row" },
          el("span", { class: "vr-cloud-pill is-archive" }, `🗂 已沉淀 ${totalArchives} 份档案`),
          el("span", { class: "vr-cloud-pill" }, `🔥 去重 ${uniquePosts} 条爆款`),
          el("span", { class: "muted", style: { fontSize: "12px" } }, `本机 ${fmtStorageBytes(sum.storageBytes)}`),
          expiringSoon > 0
            ? el("span", { class: "vr-cloud-pill", title: "临近 180 天保留期的归档，置顶或收藏到爆款库可永久保留" }, `⏳ ${expiringSoon} 份临期`)
            : null
        ),
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } },
          el("button", {
            type: "button",
            class: "btn btn-sm",
            disabled: st.syncingCloud,
            title: "拉取当前账号在网页端或其他电脑近 180 天的历史数据档案索引",
            onClick: () => {
              if (!activeHost) return;
              void loadArchiveList(activeHost, { syncCloud: true, append: false });
            },
          }, st.syncingCloud ? "☁ 同步中…" : "☁ 同步云端档案"),
          el("button", {
            type: "button",
            class: "btn btn-sm btn-ghost",
            onClick: () => openSmartCleanupModal({
              summary: st.summary,
              onCleaned: async (res) => {
                if (res?.summary) st.summary = { ...st.summary, ...res.summary };
                st.selectedKey = "";
                st.detailData = null;
                poolCtrl.refresh();
                await fetchSummaryOnly();
                if (activeHost && st.recordsLoaded) {
                  await loadArchiveList(activeHost, { syncCloud: false, append: false });
                }
              },
            }),
          }, "🧹 智能空间管理")
        )
      )
    );
  }

  function renderPerspectiveTabs() {
    if (!perspectiveTabsEl || !perspectiveTabsEl.isConnected) return;
    const sum = st.summary || {};
    const poolCnt = Number(sum.uniquePosts || sum.totalItems || 0);
    const recCnt = Number(sum.totalArchives || st.totalMatching || st.items.length || 0);

    clear(perspectiveTabsEl);
    perspectiveTabsEl.append(
      el("div", { class: "vr-seg-tabs" },
        el("button", {
          type: "button",
          role: "tab",
          "aria-selected": String(st.perspective === "pool"),
          class: "vr-seg-tab" + (st.perspective === "pool" ? " is-active" : ""),
          onClick: () => {
            if (st.perspective === "pool") return;
            st.perspective = "pool";
            syncPerspectiveVisibility();
          },
        },
          "🔥 全部爆款池",
          poolCnt > 0 ? el("span", { class: "vr-ap-tab-cnt" }, String(poolCnt)) : null
        ),
        el("button", {
          type: "button",
          role: "tab",
          "aria-selected": String(st.perspective === "records"),
          class: "vr-seg-tab" + (st.perspective === "records" ? " is-active" : ""),
          onClick: () => {
            if (st.perspective === "records") return;
            st.perspective = "records";
            syncPerspectiveVisibility();
            if (activeHost && !st.recordsLoaded && !st.loadingList) {
              void loadArchiveList(activeHost, { syncCloud: !st.cloudSynced, append: false });
            }
          },
        },
          "🗂 拉取记录",
          recCnt > 0 ? el("span", { class: "vr-ap-tab-cnt" }, String(recCnt)) : null
        )
      ),
      el("span", { class: "muted vr-ap-perspective-hint" },
        st.perspective === "pool"
          ? "跨全部历史榜单与搜索自动去重，直接按维度筛选、看连榜轨迹与批量收藏"
          : "按月份与拉取期次目录浏览完整快照，支持对比多期新上榜与更新至今日最新"
      )
    );
  }

  function renderErrorBanner() {
    if (!listErrSlotEl) return;
    clear(listErrSlotEl);
    if (st.listError) {
      listErrSlotEl.append(el("div", { class: "vr-cloud-err" }, st.listError));
      listErrSlotEl.hidden = false;
    } else {
      listErrSlotEl.hidden = true;
    }
  }

  function renderRecordsSidebarControls() {
    if (!leftPlatformBarEl || !leftFilterBarEl) return;
    const byPlat = st.facets?.byPlatform || {};
    const byCat = st.facets?.byCategory || {};

    clear(leftPlatformBarEl);
    leftPlatformBarEl.append(
      ...SIDEBAR_PLATFORMS.map((p) => {
        const cnt = p.id ? Number(byPlat[p.id] || 0) : null;
        const active = st.platform === p.id;
        return el("button", {
          type: "button",
          class: "vr-archive-plat-pill" + (active ? " is-active" : ""),
          "aria-pressed": String(active),
          title: cnt !== null ? `${p.title} (${cnt})` : p.title,
          onClick: () => {
            if (st.platform === p.id) return;
            st.platform = p.id;
            renderRecordsSidebarControls();
            if (activeHost) void loadArchiveList(activeHost, { syncCloud: false, append: false });
          },
        },
          p.short,
          cnt !== null && cnt > 0 ? el("span", { class: "vr-archive-pill-num" }, String(cnt)) : null
        );
      })
    );

    clear(leftFilterBarEl);
    leftFilterBarEl.append(
      ...SIDEBAR_CATEGORIES.map((c) => {
        const cnt = byCat[c.id] !== undefined ? Number(byCat[c.id] || 0) : null;
        const active = st.category === c.id;
        return el("button", {
          type: "button",
          class: "vr-sample-chip" + (active ? " is-active" : ""),
          "aria-pressed": String(active),
          onClick: () => {
            if (st.category === c.id) return;
            st.category = c.id;
            renderRecordsSidebarControls();
            if (activeHost) void loadArchiveList(activeHost, { syncCloud: false, append: false });
          },
        }, cnt !== null ? `${c.label} (${cnt})` : c.label);
      })
    );
  }

  function buildArchiveSidebarRow(ent) {
    const hostEl = activeHost;
    const active = ent.cacheKey === st.selectedKey;
    const plat = archiveShortPlatform(ent);
    const ago = fmtRelativeAgo(entryFetchedAt(ent));
    const titleStr = archiveDisplayTitle(ent);

    return el("div", {
      class: "vr-archive-item" + (active ? " is-active" : "") + (ent.fresh ? " is-fresh" : ""),
      role: "button",
      tabIndex: 0,
      "aria-current": active ? "true" : "false",
      dataset: { cacheKey: ent.cacheKey },
      onClick: () => {
        if (hostEl) selectArchiveInPlace(hostEl, ent);
      },
      onKeydown: (e) => {
        if (e.isComposing || e.keyCode === 229) return;
        if (e.key === "Enter" || e.key === " ") {
          e.preventDefault();
          if (hostEl) selectArchiveInPlace(hostEl, ent);
        }
      },
    },
      el("div", { class: "vr-archive-item-top row" },
        el("span", { class: `vr-archive-plat-dot ${plat.cls}` }, plat.label),
        el("span", { class: "vr-archive-item-title", title: titleStr }, titleStr),
        el("button", {
          type: "button",
          class: "vr-archive-pin-btn" + (ent.pinned ? " is-pinned" : ""),
          title: ent.pinned ? "取消置顶" : "置顶常用",
          onClick: (e) => {
            e.stopPropagation();
            if (hostEl) void togglePin(hostEl, ent);
          },
        }, ent.pinned ? "★" : "☆")
      ),
      el("div", { class: "vr-archive-item-meta row" },
        el("span", null, `${ent.itemCount || 0} 条`),
        ent.versionCount > 1 ? el("span", { class: "vr-archive-ver-tag" }, `${ent.versionCount} 期`) : null,
        ent.source === "cloud" ? el("span", { class: "vr-archive-cloud-tag", title: "保存在云端，点击即可同步至本机" }, "☁ 云端") : null,
        el("span", { class: "vr-archive-item-ago" }, ent.fresh ? `✓ ${ago || "24h内"}` : (ago || ""))
      )
    );
  }

  function renderLeftListOnly({ preserveScroll = true } = {}) {
    if (!listScrollEl || !listScrollEl.isConnected) return;
    const prevTop = preserveScroll ? listScrollEl.scrollTop : 0;
    clear(listScrollEl);

    if (st.loadingList && !st.items.length) {
      listScrollEl.append(
        el("div", { class: "vr-ap-skeleton-list", style: { padding: "10px 6px" } },
          el("div", { class: "vr-ap-skeleton-line" }),
          el("div", { class: "vr-ap-skeleton-line is-short" }),
          el("div", { class: "vr-ap-skeleton-line" }),
          el("div", { class: "vr-ap-skeleton-line is-short" })
        )
      );
      return;
    }

    const facetMonths = Array.isArray(st.facets?.byMonth) ? st.facets.byMonth : [];
    if (!st.items.length && !facetMonths.length) {
      listScrollEl.append(
        el("div", { class: "muted", style: { padding: "24px 12px", textAlign: "center", fontSize: "12.5px", lineHeight: "1.6" } },
          st.query.trim() || st.platform || st.category !== "all"
            ? "当前筛选条件下暂无匹配档案。"
            : "暂无历史数据档案。\n在「热门榜单」或「关键词找爆款」查看过的数据会自动归档到这里，180 天内随时回看。"
        )
      );
      return;
    }

    const pinnedRows = st.items.filter((x) => x.pinned);
    const nonPinnedRows = st.items.filter((x) => !x.pinned);

    // Count pinned entries per month so monthly buckets exclude them cleanly without empty "(1)" months
    const pinnedCountByMonth = new Map();
    for (const pEnt of pinnedRows) {
      const mk = monthKeyOfArchive(pEnt);
      pinnedCountByMonth.set(mk, (pinnedCountByMonth.get(mk) || 0) + 1);
    }

    // 1. Pinned group (shown across all / pinned / rank / topic so pinned items never vanish)
    if (pinnedRows.length) {
      listScrollEl.append(el("div", { class: "vr-archive-group-hd" }, `★ 置顶常用 (${pinnedRows.length})`));
      for (const ent of pinnedRows) {
        listScrollEl.append(buildArchiveSidebarRow(ent));
      }
    }

    // 2. Collapsible Monthly Accordion
    if (st.category !== "pinned") {
      const monthBuckets = new Map(); // mk -> { month, count, rows: [] }
      for (const fm of facetMonths) {
        if (!fm?.month) continue;
        const pinnedInMonth = pinnedCountByMonth.get(fm.month) || 0;
        const nonPinnedFacetCount = Math.max(0, Number(fm.count || 0) - pinnedInMonth);
        monthBuckets.set(fm.month, { month: fm.month, count: nonPinnedFacetCount, rows: [] });
      }
      const addRowToBucket = (ent) => {
        const mk = monthKeyOfArchive(ent);
        if (!monthBuckets.has(mk)) {
          monthBuckets.set(mk, { month: mk, count: 0, rows: [] });
        }
        const b = monthBuckets.get(mk);
        if (!b.rows.some((r) => r.cacheKey === ent.cacheKey)) {
          b.rows.push(ent);
        }
      };
      for (const ent of nonPinnedRows) addRowToBucket(ent);
      for (const [mk, extraRows] of st.monthExtraItems.entries()) {
        for (const ent of extraRows) {
          if (!ent.pinned) addRowToBucket(ent);
        }
        if (monthBuckets.has(mk)) {
          const b = monthBuckets.get(mk);
          if (b.count < b.rows.length) b.count = b.rows.length;
        }
      }

      const sortedBuckets = Array.from(monthBuckets.values()).sort((a, b) => {
        if (a.month === "older") return 1;
        if (b.month === "older") return -1;
        return b.month.localeCompare(a.month);
      });

      const autoExpandAll = Boolean(st.query.trim());

      for (const bucket of sortedBuckets) {
        const displayCount = Math.max(bucket.count, bucket.rows.length);
        if (displayCount <= 0) continue;
        const expanded = autoExpandAll || st.expandedMonths.has(bucket.month);
        const isLoadingMonth = st.loadingMonths.has(bucket.month);
        const mPage = st.monthPaging.get(bucket.month);

        const hdBtn = el("button", {
          type: "button",
          class: "vr-archive-month-hd" + (expanded ? " is-expanded" : ""),
          "aria-expanded": String(expanded),
          onClick: () => {
            if (st.expandedMonths.has(bucket.month)) {
              st.expandedMonths.delete(bucket.month);
              renderLeftListOnly({ preserveScroll: true });
            } else {
              st.expandedMonths.add(bucket.month);
              const needsFetch = bucket.rows.length < displayCount && !st.fetchedMonths.has(bucket.month);
              if (needsFetch) {
                void loadMonthBucketItems(bucket.month, { append: false });
              } else {
                renderLeftListOnly({ preserveScroll: true });
              }
            }
          },
        },
          el("span", { class: "vr-archive-month-caret", "aria-hidden": "true" }, expanded ? "▾" : "▸"),
          el("span", { class: "vr-archive-month-title" }, formatArchiveMonthTitle(bucket.month)),
          el("span", { class: "vr-archive-month-cnt" }, String(displayCount))
        );
        listScrollEl.append(hdBtn);

        if (expanded) {
          if (isLoadingMonth && !bucket.rows.length) {
            listScrollEl.append(el("div", { class: "vr-archive-month-loading muted" }, "正在加载该月记录…"));
          } else {
            for (const ent of bucket.rows) {
              listScrollEl.append(buildArchiveSidebarRow(ent));
            }
            if (isLoadingMonth) {
              listScrollEl.append(el("div", { class: "vr-archive-month-loading muted" }, "正在补全该月更多记录…"));
            } else if (mPage?.hasMore || (!st.fetchedMonths.has(bucket.month) && bucket.rows.length < displayCount)) {
              listScrollEl.append(
                el("button", {
                  type: "button",
                  class: "btn btn-sm btn-ghost vr-archive-month-more-btn",
                  dataset: { month: bucket.month },
                  onClick: () => void loadMonthBucketItems(bucket.month, { append: Boolean(mPage?.hasMore) }),
                }, `加载该月更多（已显示 ${bucket.rows.length} / ${displayCount}）`)
              );
            }
          }
        }
      }
    }

    // 3. Explicit clickable Load More button (no auto-fetch IntersectionObserver storm on collapsed months)
    if (st.hasMore) {
      listScrollEl.append(
        el("div", { class: "vr-archive-loadmore-row" },
          el("button", {
            type: "button",
            class: "btn btn-sm btn-ghost vr-archive-loadmore-btn",
            disabled: st.loadingMoreList,
            onClick: () => {
              if (activeHost) void loadArchiveList(activeHost, { syncCloud: false, append: true });
            },
          }, st.loadingMoreList
            ? "正在加载更多记录…"
            : `加载更多记录（已显示 ${st.items.length} / ${st.totalMatching}）`
          )
        )
      );
    }

    if (preserveScroll && prevTop > 0) {
      listScrollEl.scrollTop = prevTop;
    }
  }

  function renderLeftFoot() {
    if (!leftFootSlotEl) return;
    const hostEl = activeHost;
    const pinnedUpdateableCount = st.items.filter((x) => x.pinned && !x.fresh).length;
    clear(leftFootSlotEl);
    if (pinnedUpdateableCount > 0) {
      leftFootSlotEl.hidden = false;
      leftFootSlotEl.append(
        el("div", { class: "vr-archive-sidebar-foot" },
          el("button", {
            type: "button",
            class: "btn btn-primary btn-sm",
            style: { width: "100%" },
            disabled: st.batchUpdating,
            onClick: () => { if (hostEl) void openPinnedBatchUpdateModal(hostEl); },
          }, st.batchUpdating ? "批量更新中…" : `⚡ 批量更新置顶 (${pinnedUpdateableCount})`)
        )
      );
    } else {
      leftFootSlotEl.hidden = true;
    }
  }

  function renderDetailItemsOnly() {
    if (!detailGridSlotEl || !detailGridSlotEl.isConnected || !st.detailData?.result) return;
    withPreservedScroll(() => {
      liveDetailGridHandle?.destroy?.();
      liveDetailGridHandle = null;

      const dd = st.detailData;
      const selectedEnt = findKnownArchiveByKey(st.selectedKey);
      const ent = selectedEnt || {
        cacheKey: dd.cacheKey,
        action: dd.action,
        label: dd.label,
        scope: dd.scope,
        rankDate: dd.rankDate,
        canonicalParams: dd.canonicalParams,
        fetchedAt: dd.fetchedAt,
        fresh: dd.fresh,
        pinned: false,
      };
      const allItems = Array.isArray(dd.result.items) ? dd.result.items : [];
      const prevSet = toPrevKeySet(dd.prevItemKeys);
      const stats = computeCloudToolbarStats(allItems, prevSet);
      if (stats.newCount === 0 && st.onlyNew) {
        st.onlyNew = false;
      }

      const visibleDetailItems = filterAndSortCloudItems(allItems, {
        keyword: st.localKeyword,
        lowFanFilter: st.lowFanFilter,
        clientSort: st.clientSort,
        onlyUnseen: st.onlyUnseen,
        onlyNew: st.onlyNew,
        prevItemKeys: prevSet,
      });
      const titleBase = archiveDisplayTitle(ent);

      detailToolbar?.update({
        totalCount: stats.totalCount,
        visibleCount: visibleDetailItems.length,
        lowFanCount: stats.lowFanCount,
        amateurCount: stats.amateurCount,
        unseenCount: stats.unseenCount,
        newCount: stats.newCount,
        hasFollowers: stats.hasFollowers,
        hasPublishTime: stats.hasPublishTime,
        lowFanFilter: st.lowFanFilter,
        clientSort: st.clientSort,
        onlyUnseen: st.onlyUnseen,
        onlyNew: st.onlyNew,
        viewMode: st.viewMode,
        exportTitle: titleBase,
        visibleItems: visibleDetailItems,
      });

      clear(detailGridSlotEl);
      liveDetailGridHandle = renderCloudCardsGrid(detailGridSlotEl, visibleDetailItems, {
        savedKeys: st.savedKeys,
        keyPrefix: `arch:${ent.cacheKey}`,
        source: "archive",
        cardSize: st.cardSize,
        viewMode: st.viewMode,
        clientSort: st.clientSort,
        selectedIndex: st.detailSplitIndex,
        onSelectIndex: (idx) => { st.detailSplitIndex = idx; },
        emptyText: "当前筛选条件下暂无条目，可点击右上「× 重置」恢复全部。",
        showRankSeal: st.clientSort === "default",
        prevItemKeys: prevSet,
        hideTopSendBtn: true,
        onSeenChanged: () => {
          const nextUnseen = allItems.filter((it) => !isCloudItemSeen(it)).length;
          detailToolbar?.patchUnseenCount(nextUnseen);
        },
        onSavedToVault: handleSavedToVault,
        onTrackedAccount,
        onOpenRankItem,
        onSearchTopic,
        onSendToTopicEditor,
        onFeedTopicSample,
      });
    });
  }

  function renderDetailPaneOnly() {
    if (!detailHeadSlotEl || !detailGridSlotEl) return;
    const hostEl = activeHost;
    const selectedEnt = findKnownArchiveByKey(st.selectedKey);
    clear(detailHeadSlotEl);

    if (!selectedEnt && !st.detailData && !st.detailLoading) {
      detailToolbarHostEl.hidden = true;
      liveDetailGridHandle?.destroy?.();
      liveDetailGridHandle = null;
      clear(detailGridSlotEl);
      detailGridSlotEl.append(
        el("div", { class: "vr-rank-gate", style: { marginTop: "24px" } },
          el("strong", { class: "vr-rank-gate-title" }, "🗂 你的 180 天拉取记录档案库"),
          el("p", { class: "vr-rank-gate-desc muted" },
            "点击左侧任意档案即可 0ms 浏览完整文章/图文卡片、切换多期历史版本并对比「🆕 新上榜」增量，或点右上角随时更新至今日最新。"
          )
        )
      );
      return;
    }

    if (st.detailLoading) {
      detailToolbarHostEl.hidden = true;
      liveDetailGridHandle?.destroy?.();
      liveDetailGridHandle = null;
      clear(detailGridSlotEl);
      detailGridSlotEl.append(
        el("div", { class: "vr-ap-skeleton-grid" },
          ...Array.from({ length: 6 }, () => el("div", { class: "vr-ap-skeleton-tile" }))
        )
      );
      return;
    }

    if (st.detailError) {
      detailToolbarHostEl.hidden = true;
      liveDetailGridHandle?.destroy?.();
      liveDetailGridHandle = null;
      clear(detailGridSlotEl);
      detailGridSlotEl.append(el("div", { class: "vr-cloud-err" }, st.detailError));
      return;
    }

    if (st.detailData?.result) {
      const dd = st.detailData;
      const ent = selectedEnt || {
        cacheKey: dd.cacheKey,
        action: dd.action,
        label: dd.label,
        scope: dd.scope,
        rankDate: dd.rankDate,
        canonicalParams: dd.canonicalParams,
        fetchedAt: dd.fetchedAt,
        fresh: dd.fresh,
        pinned: false,
      };
      const allItems = Array.isArray(dd.result.items) ? dd.result.items : [];
      const prevSet = Array.isArray(dd.prevItemKeys) && dd.prevItemKeys.length ? new Set(dd.prevItemKeys) : null;
      const newCount = prevSet ? allItems.filter((it) => { const fp = viralItemFingerprintJS(it); return fp && !prevSet.has(fp); }).length : 0;
      const ago = fmtRelativeAgo(dd.fetchedAt);

      const buildUpdateBtn = () => {
        if (dd.fresh) {
          return el("span", { class: "vr-cloud-pill is-free" }, "✓ 今日已是最新");
        }
        if (st.detailQuoteLoading) {
          return el("button", { type: "button", class: "btn btn-sm", disabled: true }, "检查中…");
        }
        return el("button", {
          type: "button",
          class: "btn btn-primary btn-sm",
          disabled: st.updatingDetail,
          title: "更新至今日最新，旧期快照完整保留在历史版本中",
          onClick: () => { if (hostEl) void updateSelectedArchiveToLatest(hostEl, ent); },
        }, st.updatingDetail ? "更新中…" : "↻ 更新至今日最新");
      };

      const versionTimeline = createVersionTimelineBar(
        dd.versions || ent.versions || [],
        dd.versionId || "",
        (chosen) => {
          const isCloudVer = String(chosen.id || "").startsWith("cloud:") || chosen.source === "cloud";
          if (hostEl) {
            void loadArchiveDetail(hostEl, ent, {
              versionId: isCloudVer ? "" : chosen.id,
              requestId: isCloudVer ? chosen.requestId : "",
            });
          }
        }
      );

      detailHeadSlotEl.append(
        el("div", { class: "vr-rank-quotebar vr-archive-detail-head" },
          el("div", { class: "col", style: { gap: "6px", minWidth: 0, flex: 1 } },
            el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
              el("strong", { style: { fontSize: "15px" } }, archiveDisplayTitle(ent)),
              dd.fresh
                ? el("span", { class: "vr-cloud-pill is-free" }, `已同步${ago ? ` · ${ago}` : ""}`)
                : el("span", { class: "vr-cloud-pill is-archive" }, `历史档案${ago ? ` · ${ago}` : ""}`),
              newCount > 0 ? el("span", { class: "vr-new-badge" }, `🆕 较上期新上榜 +${newCount}`) : null
            ),
            versionTimeline,
            el("span", { class: "muted", style: { fontSize: "12px" } },
              [
                `共 ${allItems.length} 条`,
                dd.fetchedAt ? `抓取于 ${fmtTimeShort(dd.fetchedAt)}` : "",
                fmtArchiveRemainDays(dd.fetchedAt),
              ].filter(Boolean).join(" · ")
            )
          ),
          el("div", { class: "row", style: { gap: "6px", flexShrink: 0, flexWrap: "wrap", alignItems: "center" } },
            el("button", {
              type: "button",
              class: "btn btn-sm" + (ent.pinned ? " vr-archive-pin-toggle is-pinned" : " btn-ghost"),
              onClick: () => { if (hostEl) void togglePin(hostEl, ent); },
            }, ent.pinned ? "★ 已置顶" : "☆ 置顶"),
            ent.source !== "cloud"
              ? el("button", {
                  type: "button",
                  class: "btn btn-sm btn-ghost",
                  title: "仅清理本机缓存，云端 180 天归档仍保留",
                  onClick: () => { if (hostEl) void deleteLocalArchive(hostEl, ent); },
                }, "🗑 清理本地")
              : null,
            buildUpdateBtn()
          )
        )
      );

      detailToolbarHostEl.hidden = false;
      renderDetailItemsOnly();
    }
  }

  function syncPerspectiveVisibility() {
    renderPerspectiveTabs();
    if (!poolWrapEl || !splitLayoutEl) return;
    if (st.perspective === "pool") {
      poolWrapEl.hidden = false;
      splitLayoutEl.hidden = true;
      poolCtrl.mount(poolWrapEl);
    } else {
      poolWrapEl.hidden = true;
      splitLayoutEl.hidden = false;
      renderRecordsSidebarControls();
      renderLeftListOnly({ preserveScroll: true });
      renderLeftFoot();
      renderDetailPaneOnly();
    }
  }

  function render(hostEl) {
    if (!ensureShell(hostEl)) return;
    activeHost = hostEl;
    renderOverviewBar();
    renderErrorBanner();
    syncPerspectiveVisibility();
  }

  async function openSnapshotInternal(hostEl, { cacheKey = "", requestId = "", versionId = "" } = {}) {
    activeHost = hostEl || activeHost;
    st.perspective = "records";
    if (activeHost && activeHost.isConnected) {
      render(activeHost);
      await loadArchiveList(activeHost, {
        syncCloud: !st.cloudSynced,
        append: false,
        selectAfter: { cacheKey, requestId, versionId },
      });
    }
  }

  return {
    mount(hostEl) {
      activeHost = hostEl;
      render(hostEl);
      void ensureSavedKeysHydrated();
      void fetchSummaryOnly();
      if (st.perspective === "records" && !st.recordsLoaded) {
        void loadArchiveList(hostEl, { syncCloud: !st.cloudSynced, append: false });
      }
    },
    refresh(hostEl, { syncCloud = true } = {}) {
      activeHost = hostEl || activeHost;
      void fetchSummaryOnly();
      if (st.perspective === "pool") {
        if (syncCloud) {
          void loadArchiveList(activeHost, { syncCloud: true, append: false });
        } else {
          poolCtrl.refresh();
        }
      } else {
        void loadArchiveList(activeHost, { syncCloud, append: false });
      }
    },
    setCardSize(sizeKey) {
      const next = normalizeCardSize(sizeKey);
      st.cardSize = next;
      poolCtrl.setCardSize(next);
      if (st.viewMode === "grid" && liveDetailGridHandle) {
        liveDetailGridHandle.setCardSize(next);
      }
    },
    setViewMode(mode) {
      const next = normalizeViewMode(mode);
      if (st.viewMode === next) return;
      st.viewMode = next;
      detailToolbar?.setViewMode(next);
      poolCtrl.setViewMode(next);
      if (st.perspective === "records" && st.detailData?.result) {
        renderDetailItemsOnly();
      }
    },
    async preloadCount() {
      try {
        const res = await api("GET", "/api/viral/cloud/archive/summary");
        const cnt = Number(res?.totalArchives || 0);
        if (typeof onCountChange === "function") onCountChange(cnt);
      } catch {}
    },
    openSnapshot(hostEl, { cacheKey = "", requestId = "", versionId = "" } = {}) {
      void openSnapshotInternal(hostEl, { cacheKey, requestId, versionId });
    },
    onBalanceRefresh() {
      if (!activeHost || !activeHost.isConnected) return;
      const ent = findKnownArchiveByKey(st.selectedKey);
      if (st.perspective === "records" && ent && st.detailData && !st.detailData.fresh) {
        void fetchDetailQuote(activeHost, ent, detailSeq);
      }
    },
    destroy() {
      clearTimeout(sidebarSearchDebounce);
      poolCtrl.destroy();
      liveDetailGridHandle?.destroy?.();
      liveDetailGridHandle = null;
    },
  };
}
