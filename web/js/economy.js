import { api, clear, closeModal, el, getCachedApi, invalidateApiCache, isLoggedIn, openAuthPromptModal, openURL, showModal, showStackedModal, toast } from "./api.js";

export const BALANCE_UPDATED_EVENT = "handraw:balance-updated";
export const RESOURCES_UNLOCKED_EVENT = "handraw:resources-unlocked";
let pendingExternalWalletAt = 0;

function hasOpenModal() {
  if (typeof document === "undefined") return false;
  return Boolean(document.querySelector("dialog[open], .modal-backdrop"));
}

function shouldUseStackedModal(stacked) {
  if (typeof document !== "undefined" && !document.getElementById("app-dialog")) return true;
  return Boolean(stacked === true || (stacked !== false && hasOpenModal()));
}

export function formatYuanCents(cents) {
  const n = Number(cents || 0);
  if (!Number.isFinite(n)) return "¥0.00";
  const neg = n < 0 ? "-" : "";
  return `${neg}¥${(Math.abs(n) / 100).toFixed(2)}`;
}

/**
 * Records that the user opened the external website wallet to recharge (#607).
 * When the desktop window regains focus, app.js bypasses balance caches and
 * broadcasts BALANCE_UPDATED_EVENT so active views (hot ranks, topic search,
 * create, etc.) immediately re-quote with the fresh balance.
 */
export function markExternalWalletOpened() {
  pendingExternalWalletAt = Date.now();
}

export function hasPendingExternalWalletReturn(maxAgeMs = 15 * 60 * 1000) {
  return pendingExternalWalletAt > 0 && (Date.now() - pendingExternalWalletAt) <= maxAgeMs;
}

export function clearPendingExternalWalletReturn() {
  pendingExternalWalletAt = 0;
}

export function notifyBalanceUpdated(detail = {}) {
  invalidateApiCache(["/api/account/balance"]);
  try {
    window.dispatchEvent(new CustomEvent(BALANCE_UPDATED_EVENT, { detail }));
  } catch {}
}

/**
 * Formats micro-yuan (1 CNY = 1,000,000 micros) consistently with handraw-web.
 */
export function formatYuanMicros(micros, minDecimals = 2, maxDecimals = 4) {
  const n = Number(micros || 0);
  if (!Number.isFinite(n)) return "¥0.00";
  const neg = n < 0 ? "-" : "";
  const fixed = (Math.abs(n) / 1000000).toFixed(maxDecimals).replace(/0+$/, "");
  const [w, f = ""] = fixed.split(".");
  return `${neg}¥${w}.${f.padEnd(minDecimals, "0")}`;
}

/**
 * Normalizes /api/account/balance payloads into a uniform view model,
 * supporting both handraw-web's /api/economy schema and legacy flat fields.
 * Cash recharge balance and bonus credit are combined into one unified balance (#158).
 */
export function parseEconomy(balRes) {
  const rawEco = balRes?.economy && typeof balRes.economy === "object" ? balRes.economy : null;
  const hasData = Boolean(rawEco && Object.keys(rawEco).length > 0);
  const cashObj = rawEco?.cash && typeof rawEco.cash === "object" ? rawEco.cash : {};

  const rawBal = cashObj.balanceCents ?? rawEco?.balanceCents ?? rawEco?.walletBalanceCents ?? rawEco?.balance ?? null;
  const cashBalanceCents = rawBal !== null && rawBal !== undefined && rawBal !== "" && Number.isFinite(Number(rawBal))
    ? Number(rawBal)
    : null;
  const rawCashTotalMicros = cashObj.totalMicros !== null && cashObj.totalMicros !== undefined && cashObj.totalMicros !== "" && Number.isFinite(Number(cashObj.totalMicros))
    ? Number(cashObj.totalMicros)
    : (cashBalanceCents !== null ? cashBalanceCents * 10000 : null);
  const cashHeldCentsMicros = (Number(cashObj.heldCents ?? rawEco?.heldCents ?? 0) || 0) * 10000;
  const cashHeldAiMicros = Number(cashObj.heldAiMicros ?? 0) || 0;

  const aiBonusObj = rawEco?.aiBonus && typeof rawEco.aiBonus === "object" ? rawEco.aiBonus : null;
  const bonusHeldMicros = Number(aiBonusObj?.heldMicros ?? 0) || 0;
  const bonusAvailMicros = aiBonusObj?.availableMicros !== null && aiBonusObj?.availableMicros !== undefined && aiBonusObj?.availableMicros !== ""
    ? (Number(aiBonusObj.availableMicros) || 0)
    : Math.max(0, (Number(aiBonusObj?.balanceMicros ?? 0) || 0) - bonusHeldMicros);
  const bonusTotalMicros = aiBonusObj?.balanceMicros !== null && aiBonusObj?.balanceMicros !== undefined && aiBonusObj?.balanceMicros !== ""
    ? (Number(aiBonusObj.balanceMicros) || 0)
    : (bonusAvailMicros + bonusHeldMicros);

  const hasBalance = rawCashTotalMicros !== null || aiBonusObj !== null;
  const balanceMicros = hasBalance ? (rawCashTotalMicros ?? 0) + bonusTotalMicros : null;
  const heldMicros = hasBalance ? cashHeldCentsMicros + cashHeldAiMicros + bonusHeldMicros : 0;
  const availableMicros = hasBalance ? Math.max(0, (rawCashTotalMicros ?? 0) - cashHeldAiMicros) + bonusAvailMicros : null;
  const balanceCents = balanceMicros !== null ? Math.round(balanceMicros / 10000) : null;
  const heldCents = Math.round(heldMicros / 10000);

  const rawPts = rawEco?.points ?? rawEco?.credits ?? rawEco?.communityPoints ?? null;
  const points = rawPts !== null && rawPts !== undefined && rawPts !== "" && Number.isFinite(Number(rawPts))
    ? Math.trunc(Number(rawPts))
    : null;
  const pendingPoints = Number(rawEco?.earnings?.pending ?? 0) || 0;
  const settledPoints = Number(rawEco?.earnings?.settled ?? 0) || 0;

  const quotaTiers = [];
  if (Array.isArray(rawEco?.freeQuota)) {
    for (const q of rawEco.freeQuota) {
      if (!q || !q.resolution) continue;
      quotaTiers.push({
        resolution: String(q.resolution).toUpperCase(),
        remaining: Number(q.remaining ?? 0) || 0,
        total: Number(q.total ?? 0) || 0,
        held: Number(q.held ?? 0) || 0,
        policyUnits: Number(q.policyUnits ?? q.total ?? 0) || 0,
        claimableUnits: Number(q.claimableUnits ?? 0) || 0,
        eligibility: q.eligibility || "",
      });
    }
  } else {
    const legacyFree = rawEco?.freeRemaining ?? rawEco?.dailyFreeRemaining ?? rawEco?.freeQuotaRemaining;
    if (legacyFree !== undefined && legacyFree !== null && Number.isFinite(Number(legacyFree))) {
      const n = Number(legacyFree);
      quotaTiers.push({ resolution: "1K", remaining: n, total: n, held: 0, policyUnits: n, claimableUnits: 0, eligibility: "" });
    }
  }

  const tier1k = quotaTiers.find((q) => q.resolution === "1K") || quotaTiers[0] || null;
  const totalFreeRemaining = quotaTiers.reduce((sum, q) => sum + q.remaining, 0);
  const specs = Array.isArray(rawEco?.specs) ? rawEco.specs : [];

  // #950 / #951: additive freeGeneration expiry & daily check-in 1K fields from GET /api/economy.
  const rawFreeGen = rawEco?.freeGeneration && typeof rawEco.freeGeneration === "object"
    ? rawEco.freeGeneration
    : null;
  const parseExpiringGrant = (g) => {
    if (!g || typeof g !== "object") return null;
    const remaining = Math.max(0, Math.trunc(Number(g.remaining ?? g.remainingUnits ?? 0) || 0));
    const expiresAt = typeof g.expiresAt === "string" && g.expiresAt.trim() ? g.expiresAt.trim() : null;
    let hoursLeft = g.hoursLeft !== undefined && g.hoursLeft !== null && Number.isFinite(Number(g.hoursLeft))
      ? Math.max(0, Math.trunc(Number(g.hoursLeft)))
      : null;
    let daysLeft = g.daysLeft !== undefined && g.daysLeft !== null && Number.isFinite(Number(g.daysLeft))
      ? Math.max(0, Math.trunc(Number(g.daysLeft)))
      : null;
    if ((hoursLeft === null || daysLeft === null) && expiresAt) {
      const ms = Date.parse(expiresAt) - Date.now();
      if (Number.isFinite(ms)) {
        const clampedMs = Math.max(0, ms);
        if (hoursLeft === null) hoursLeft = Math.ceil(clampedMs / 3600000);
        if (daysLeft === null) daysLeft = Math.ceil(clampedMs / 86400000);
      }
    }
    return {
      remaining,
      expiresAt,
      hoursLeft: hoursLeft ?? 0,
      daysLeft: daysLeft ?? 0,
      reason: typeof g.reason === "string" ? g.reason : "",
      resolution: typeof g.resolution === "string" ? g.resolution.toUpperCase() : "1K",
    };
  };
  const expiringGrants = Array.isArray(rawFreeGen?.expiringGrants)
    ? rawFreeGen.expiringGrants.map(parseExpiringGrant).filter((g) => g && g.remaining > 0)
    : [];
  let soonestExpiringGrant = parseExpiringGrant(rawFreeGen?.soonestExpiringGrant);
  if (!soonestExpiringGrant || soonestExpiringGrant.remaining <= 0) {
    soonestExpiringGrant = null;
    const nonCheckin = expiringGrants.filter((g) => g.reason !== "daily_checkin" && g.expiresAt);
    if (nonCheckin.length > 0) {
      nonCheckin.sort((a, b) => Date.parse(a.expiresAt) - Date.parse(b.expiresAt));
      soonestExpiringGrant = nonCheckin[0];
    }
  }
  const dailyCheckinRemaining = Math.max(
    0,
    Math.trunc(Number(rawFreeGen?.dailyCheckinRemaining ?? 0) || 0)
  );
  const dailyCheckinExpiresAt =
    typeof rawFreeGen?.dailyCheckinExpiresAt === "string" && rawFreeGen.dailyCheckinExpiresAt.trim()
      ? rawFreeGen.dailyCheckinExpiresAt.trim()
      : null;
  const freeGeneration = {
    expiringGrants,
    soonestExpiringGrant,
    dailyCheckinRemaining,
    dailyCheckinExpiresAt,
  };

  // #250 / #848 / #951: null when the website predates check-in status (handraw-web#664, #942).
  const rawCheckin = rawEco?.checkin && typeof rawEco.checkin === "object" ? rawEco.checkin : null;
  const checkinMonthCount = rawCheckin ? Math.max(0, Math.trunc(Number(rawCheckin.monthCount) || 0)) : 0;
  const checkinMonthLimit = rawCheckin ? Math.max(0, Math.trunc(Number(rawCheckin.monthLimit) || 0)) : 0;
  const checkinRewardFree1k = rawCheckin
    ? (rawCheckin.checkinRewardFree1k !== undefined && rawCheckin.checkinRewardFree1k !== null
        ? Math.max(0, Math.trunc(Number(rawCheckin.checkinRewardFree1k) || 0))
        : 2)
    : 0;
  const checkinStreak = rawCheckin
    ? Math.max(0, Math.trunc(Number(rawCheckin.checkinStreak) || 0))
    : 0;
  const checkin = rawCheckin ? {
    checkedInToday: Boolean(rawCheckin.checkedInToday),
    units: Math.max(1, Math.trunc(Number(rawCheckin.units) || 1)),
    monthCount: checkinMonthCount,
    monthLimit: checkinMonthLimit,
    monthlyCapReached: Boolean(
      rawCheckin.monthlyCapReached ?? (checkinMonthLimit > 0 && checkinMonthCount >= checkinMonthLimit)
    ),
    checkinRewardFree1k,
    checkinStreak,
  } : null;

  return {
    loggedIn: Boolean(balRes?.loggedIn),
    hasData,
    offline: Boolean(balRes?.offline),
    unavailable: Boolean(balRes?.unavailable),
    scopeDenied: Boolean(balRes?.scopeDenied || balRes?.code === "token_scope_denied"),
    error: balRes?.error || "",
    balanceMicros,
    availableMicros,
    heldMicros,
    balanceCents,
    cashBalanceCents,
    heldCents,
    points,
    pendingPoints,
    settledPoints,
    quotaTiers,
    tier1k,
    totalFreeRemaining,
    expiringGrants,
    soonestExpiringGrant,
    dailyCheckinRemaining,
    dailyCheckinExpiresAt,
    freeGeneration,
    specs,
    checkin,
  };
}

function matchEconomySpec(specs, modelRef, resolution, quality) {
  const allowed = (Array.isArray(specs) ? specs : []).filter((s) => s && s.enabled !== false && s.verified !== false);
  if (!allowed.length) return null;
  const rawModel = String(modelRef || "").startsWith("site:")
    ? String(modelRef).slice(5).trim().toLowerCase()
    : String(modelRef || "").trim().toLowerCase();
  const wantRes = String(resolution || "1k").trim().toLowerCase();
  const wantQual = String(quality || "").trim().toLowerCase();
  if (!rawModel) return null;

  const byId = allowed.find((s) => String(s.id || "").trim().toLowerCase() === rawModel);
  if (byId) return byId;

  const sameModel = allowed.filter((s) => String(s.model || "").trim().toLowerCase() === rawModel);
  if (!sameModel.length) return null;
  if (wantRes && wantQual) {
    const exact = sameModel.find(
      (s) => String(s.resolution || "").trim().toLowerCase() === wantRes
        && String(s.quality || "").trim().toLowerCase() === wantQual
    );
    if (exact) return exact;
  }
  if (wantRes) {
    const byRes = sameModel.find((s) => String(s.resolution || "").trim().toLowerCase() === wantRes);
    if (byRes) return byRes;
  }
  return sameModel[0] || null;
}

/**
 * Computes the per-resolution inline hint shown after the 1K/2K/4K pills,
 * aligned with handraw-web (#592):
 *  - Shows "免费剩 N 张" when the active resolution has available free quota.
 *  - Shows "验证邮箱领免费额度，去验证" when unpaid-only spec requires email verification.
 *  - Shows "余额不足，去充值" when no free quota remains and cash balance is below the spec price.
 *  - Returns null when balance is sufficient, user is logged out, or using a third-party provider.
 */
export function computeResolutionHint({
  loggedIn = false,
  modelRef = "",
  resolution = "1k",
  quality = "",
  economy = null,
  siteBase = "https://handraw-style.com",
} = {}) {
  if (!loggedIn || !String(modelRef || "").startsWith("site:")) return null;
  if (!economy || !economy.hasData) return null;

  const spec = matchEconomySpec(economy.specs, modelRef, resolution, quality);
  const resKey = String(spec?.resolution || resolution || "1k").trim().toLowerCase();
  const row = (Array.isArray(economy.quotaTiers) ? economy.quotaTiers : []).find(
    (q) => String(q?.resolution || "").trim().toLowerCase() === resKey
  );
  const remaining = Number(row?.remaining || 0);
  const claimableUnits = Number(row?.claimableUnits || 0);
  const policyUnits = Number(row?.policyUnits ?? row?.total ?? 0);
  const eligibility = String(row?.eligibility || "");
  const freeAvail = remaining + (eligibility === "claim_required" ? claimableUnits : 0);

  if (freeAvail > 0) {
    return {
      kind: "free",
      text: `免费剩 ${freeAvail} 张`,
    };
  }

  const walletUrl = `${String(siteBase || "https://handraw-style.com").replace(/\/+$/, "")}/?view=wallet`;
  if (!spec || spec.priceCents === null || spec.priceCents === undefined) {
    if (eligibility === "verification_required" && policyUnits > 0) {
      return {
        kind: "verify",
        text: "验证邮箱领免费额度，",
        actionText: "去验证",
        actionTitle: "前往钱包验证邮箱（不丢当前内容）",
        actionUrl: walletUrl,
      };
    }
    return null;
  }

  const bal = economy.cashBalanceCents;
  if (!economy.unavailable && typeof bal === "number" && Number.isFinite(bal) && bal < Number(spec.priceCents || 0)) {
    return {
      kind: "insufficient",
      text: "余额不足，",
      actionText: "去充值",
      actionTitle: "前往钱包充值（不丢当前内容）",
      actionUrl: walletUrl,
    };
  }

  return null;
}

/**
 * Formats the expiring-quota countdown notice shown in the economy popover &
 * header tooltip when soonestExpiringGrant has remaining > 0 && daysLeft <= 7 (#950).
 */
export function formatExpiringQuotaText(soonest) {
  if (!soonest || !(Number(soonest.remaining) > 0)) return "";
  const daysLeft = Number(soonest.daysLeft ?? 0);
  const hoursLeft = Number(soonest.hoursLeft ?? 0);
  if (!Number.isFinite(daysLeft) || daysLeft > 7) return "";
  if (hoursLeft > 0 && hoursLeft < 24) {
    return `含 ${soonest.remaining} 张将于 ${hoursLeft} 小时后到期`;
  }
  const d = Math.max(1, Math.trunc(daysLeft));
  return `含 ${soonest.remaining} 张将于 ${d} 天后到期`;
}

export function formatExpiringPillSuffix(soonest) {
  if (!soonest || !(Number(soonest.remaining) > 0)) return "";
  const daysLeft = Number(soonest.daysLeft ?? 0);
  const hoursLeft = Number(soonest.hoursLeft ?? 0);
  if (!Number.isFinite(daysLeft) || daysLeft > 7) return "";
  if (hoursLeft > 0 && hoursLeft < 24) {
    return `${hoursLeft}h到期`;
  }
  return `${Math.max(1, Math.trunc(daysLeft))}天到期`;
}

export function formatEconomyPillText(eco) {
  if (!eco?.loggedIn) return "";
  if (!eco.hasData) {
    return eco.scopeDenied ? "资产待授权" : "资产未同步";
  }
  const parts = [];
  if (eco.balanceMicros !== null && eco.balanceMicros !== undefined) {
    parts.push(formatYuanMicros(eco.balanceMicros, 2, 2));
  } else if (eco.balanceCents !== null && eco.balanceCents !== undefined) {
    parts.push(formatYuanMicros(Number(eco.balanceCents) * 10000, 2, 2));
  }
  if (eco.points !== null) parts.push(`${eco.points} 积分`);
  if (eco.tier1k) {
    const expSuffix = formatExpiringPillSuffix(eco.soonestExpiringGrant);
    parts.push(expSuffix ? `${eco.tier1k.resolution}剩${eco.tier1k.remaining}·${expSuffix}` : `${eco.tier1k.resolution}剩${eco.tier1k.remaining}`);
  }
  if (!parts.length) return "查看资产";
  if (eco.offline) parts.push("离线");
  return parts.join(" · ");
}

export function formatQuotaSummary(eco) {
  if (!eco?.quotaTiers?.length) return "暂无记录";
  return eco.quotaTiers
    .map((q) => `${q.resolution} 剩 ${q.remaining}${q.held > 0 ? `（冻结 ${q.held}）` : ""}`)
    .join(" · ");
}

export function economySyncHint(eco) {
  if (!eco?.loggedIn) return "";
  if (eco.scopeDenied) {
    return "当前登录令牌暂未获得余额与社区积分接口权限（需网站开放 studio 权限后重新登录授权，或先在账号控制台查看）。";
  }
  if (eco.error && !eco.hasData) {
    return `余额与社区积分同步失败：${eco.error}`;
  }
  if (eco.offline && eco.error) {
    return `当前展示离线缓存数据（${eco.error}）`;
  }
  if (!eco.hasData) {
    return "暂未获取到余额与积分数据，请点击「刷新额度」重试。";
  }
  return "";
}

/**
 * Shows a clear, actionable dialog when site generation fails with insufficient
 * cash balance — highlighting when 2K/4K was chosen and offering a one-click
 * switch back to 1K free quota (#190) or stacked wallet recharge-and-resume (#982).
 */
export function maybeHandleInsufficientCashError(err, { resolution = "", onSwitchTo1k = null, onRetry = null, stacked = undefined } = {}) {
  const code = String(err?.code || err?.lastErrorCode || err?.pauseErrorCode || err?.errorCode || "").toLowerCase();
  const msg = String(err?.message || err?.lastError || err?.pauseReason || err?.error || (typeof err === "string" ? err : ""));
  const status = Number(err?.status || 0);
  if (
    code !== "insufficient_cash"
    && !(status === 402 && !/积分/.test(msg))
    && !msg.includes("生图现金余额不足")
    && !msg.includes("通用人民币余额不足")
    && !/现金余额不足|余额不足/.test(msg)
  ) {
    return false;
  }
  const data = (err?.data && typeof err.data === "object" ? err.data : null)
    || (err?.lastErrorExtra && typeof err.lastErrorExtra === "object" ? err.lastErrorExtra : null)
    || (err?.pauseErrorExtra && typeof err.pauseErrorExtra === "object" ? err.pauseErrorExtra : null)
    || (err?.errorExtra && typeof err.errorExtra === "object" ? err.errorExtra : null)
    || {};
  const effRes = String(data.resolution || resolution || "").toLowerCase();
  const resUpper = effRes ? effRes.toUpperCase() : "";
  const free1k = Number(data.free1kRemaining || 0);
  const free1kKnown = Boolean(data.free1kKnown);
  const canSwitch1k = Boolean(typeof onSwitchTo1k === "function" && effRes && effRes !== "1k");
  const siteBase = String(data.siteBase || "https://handraw-style.com").replace(/\/+$/, "");

  const title = effRes && effRes !== "1k"
    ? `现金余额不足（当前选择了 ${resUpper}）`
    : "生图现金余额不足";

  const body = el("div", { class: "col", style: { gap: "10px" } },
    el("p", { style: { margin: 0, lineHeight: "1.6" } }, msg || "生图现金余额不足，请先充值后再试。"),
    canSwitch1k
      ? el("div", { class: "card", style: { padding: "10px 12px", background: "var(--paper)", fontSize: "12.5px", lineHeight: "1.55" } },
          free1kKnown && free1k > 0
            ? `💡 你的账号还有 ${free1k} 张 1K 免费生图额度，点击下方「切回 1K 免费生成」即可立即免费出图。`
            : "💡 1K 清晰度支持使用 1K 免费生图额度，点击下方「切回 1K 生成」即可改用 1K 清晰度。"
        )
      : null
  );

  let dlg = null;
  const closeSelf = () => {
    if (dlg && typeof dlg._closeSelf === "function") dlg._closeSelf();
    else closeModal();
  };

  const actions = [
    el("button", { type: "button", class: "btn", onClick: closeSelf }, "取消"),
    el("button", {
      type: "button",
      class: canSwitch1k ? "btn" : "btn btn-primary",
      onClick: () => {
        openWallet(`${siteBase}/?view=wallet`, "cash", {
          stacked: true,
          hint: typeof onRetry === "function" ? "充值余额完成后将自动返回继续生图" : "充值余额完成后将自动刷新当前页面",
          onPaid: () => {
            closeSelf();
            if (typeof onRetry === "function") onRetry();
          },
        });
      },
    }, "前往充值"),
  ];
  if (canSwitch1k) {
    actions.push(el("button", {
      type: "button",
      class: "btn btn-primary",
      onClick: () => {
        closeSelf();
        onSwitchTo1k();
      },
    }, free1kKnown && free1k > 0 ? "切回 1K 免费生成" : "切回 1K 生成"));
  }
  const useStacked = shouldUseStackedModal(stacked);
  dlg = useStacked ? showStackedModal(title, body, actions) : showModal(title, body, actions);
  return true;
}

function isProtectedCatalogResource(item) {
  if (!item || typeof item !== "object") return false;
  if (item.isMine) return false;
  if (item.source === "official" && !item.promptHidden && !item.siteModelOnly && Number(item.unlockCost || 0) <= 0) {
    return false;
  }
  return Boolean(
    item.promptHidden
    || item.siteModelOnly
    || item.source === "community"
    || item.source === "exclusive"
    || item.sourceType === "community"
    || item.sourceType === "exclusive"
    || Number(item.unlockCost || 0) > 0
  );
}

/**
 * Returns true when a catalog style/layout requires paid point unlock before generation (#982).
 */
export function isResourceLockedItem(item) {
  if (!item || typeof item !== "object") return false;
  if (item.unlocked || item.isMine) return false;
  return isProtectedCatalogResource(item) && Number(item.unlockCost || 0) > 0;
}

function normalizeLockedAssetItem(a, fallbackKind = "") {
  if (!a || typeof a !== "object") return null;
  const code = String(a.code || a.number || a.communityCode || a.id || "").trim().replace(/^#/, "");
  if (!code) return null;
  const inferredKind = a.kind === "layout"
    || fallbackKind === "layout"
    || a.prompt_zh !== undefined
    || /^(?:USR-L|CL|LX|SC|IG|SB|IP|EC|LG)-/i.test(code)
    ? "layout"
    : "style";
  const name = String(a.name || a.nameZh || a.name_zh || a.generation_name || a.generationName || code).trim();
  const cost = Math.max(1, Math.round(Number(a.unlockCost || a.price || 5)));
  const source = String(a.source || a.sourceType || "community").trim().toLowerCase();
  return { code, name, kind: inferredKind, unlockCost: cost, source };
}

/**
 * Inspects generation items against local catalog styles/layouts and returns
 * deduplicated protected resources that require a website image model (#262).
 */
export function findSiteModelOnlyAssets(items, styles = [], layouts = []) {
  const styleMap = new Map();
  for (const s of Array.isArray(styles) ? styles : []) {
    for (const raw of [s?.number, s?.code, s?.communityCode, s?.id]) {
      const k = String(raw || "").trim().toUpperCase();
      if (k && !styleMap.has(k)) styleMap.set(k, s);
    }
  }
  const layoutMap = new Map();
  for (const l of Array.isArray(layouts) ? layouts : []) {
    for (const raw of [l?.code, l?.number, l?.communityCode, l?.id]) {
      const k = String(raw || "").trim().toUpperCase();
      if (k && !layoutMap.has(k)) layoutMap.set(k, l);
    }
  }
  const seen = new Set();
  const list = [];
  const check = (rawCode, kind) => {
    const code = String(rawCode || "").trim().replace(/^#/, "");
    const key = code.toUpperCase();
    if (!key || seen.has(key)) return;
    const item = kind === "layout" ? layoutMap.get(key) : styleMap.get(key);
    if (!item || !isProtectedCatalogResource(item)) return;
    seen.add(key);
    const src = item.source || item.sourceType || "community";
    list.push({
      code: item.number || item.code || item.id || code,
      name: item.nameZh || item.name_zh || item.name || item.generationName || code,
      kind,
      source: src,
      scopeLabel: src === "exclusive" ? "官网独占" : "社区受保护",
    });
  };
  for (const it of Array.isArray(items) ? items : []) {
    if (!it || typeof it !== "object") continue;
    check(it.style || it.style1, "style");
    check(it.style2, "style");
    check(it.layout, "layout");
  }
  return list;
}

function buildPreflightItems(items, styleIds, layoutIds) {
  const out = [];
  if (Array.isArray(items)) {
    for (const it of items) {
      if (it && typeof it === "object") out.push(it);
    }
  }
  if (Array.isArray(styleIds)) {
    for (const sid of styleIds) {
      const code = String(sid || "").trim();
      if (code) out.push({ style: code });
    }
  }
  if (Array.isArray(layoutIds)) {
    for (const lid of layoutIds) {
      const code = String(lid || "").trim();
      if (code) out.push({ layout: code });
    }
  }
  return out;
}

function openPreflightCashNoticeModal({
  cashBalanceCents,
  estCashCents,
  imageCount = 0,
  siteBase = "https://handraw-style.com",
  stacked = undefined,
  onProceed = null,
} = {}) {
  const cleanSiteBase = String(siteBase || "https://handraw-style.com").replace(/\/+$/, "");
  const countLabel = Number(imageCount) > 1 ? `（约 ${Math.round(Number(imageCount))} 张）` : "";
  const body = el("div", { class: "col", style: { gap: "10px" } },
    el("p", { style: { margin: 0, lineHeight: "1.6", fontSize: "13px" } },
      "当前余额不足以完成本次生图，建议先充值后再开始。"
    ),
    el("div", { class: "econ-unlock-balance is-short" },
      el("span", null, `当前现金余额：${formatYuanCents(cashBalanceCents)}`),
      el("span", null, `本次预计：${formatYuanCents(estCashCents)}${countLabel}`)
    )
  );
  let dlg = null;
  const closeSelf = () => {
    if (dlg && typeof dlg._closeSelf === "function") dlg._closeSelf();
    else closeModal();
  };
  const cancelBtn = el("button", { type: "button", class: "btn", onClick: closeSelf }, "取消");
  const tryBtn = el("button", {
    type: "button",
    class: "btn",
    onClick: () => {
      closeSelf();
      if (typeof onProceed === "function") onProceed({ bypassCashNotice: true });
    },
  }, "先试试看");
  const topupBtn = el("button", {
    type: "button",
    class: "btn btn-primary",
    onClick: () => {
      openWallet(`${cleanSiteBase}/?view=wallet`, "cash", {
        stacked: true,
        hint: "充值余额完成后将自动返回继续生图",
        onPaid: () => {
          closeSelf();
          if (typeof onProceed === "function") onProceed({ bypassCashNotice: true });
        },
      });
    },
  }, "去充值余额");

  const useStacked = shouldUseStackedModal(stacked);
  dlg = useStacked
    ? showStackedModal("余额提醒", body, [cancelBtn, tryBtn, topupBtn])
    : showModal("余额提醒", body, [cancelBtn, tryBtn, topupBtn]);
  return true;
}

/**
 * Client-side pre-flight permission guard before calling /api/generate or batch start (#262, #982).
 * Synchronous return: `true` if blocked locally (modal opened; caller must return), `false` if clear to proceed.
 * Preserves 100% backward compatibility with legacy ({ modelRef, items, onUnlocked }) and new
 * ({ model, styleIds, layoutIds, onReady, stacked, estCashCents, imageCount }) callers.
 */
export function preflightGeneratePermissions(opts = {}) {
  const {
    modelRef = "",
    model = "",
    items = [],
    styleIds = [],
    layoutIds = [],
    styles = [],
    layouts = [],
    loggedIn = undefined,
    actionLabel = "继续生成",
    onUnlocked = null,
    onReady = null,
    stacked = undefined,
    estCashCents = 0,
    imageCount = 0,
    resolution = "",
    bypassCashNotice = false,
    siteBase = "https://handraw-style.com",
  } = opts || {};

  const effectiveModel = String(modelRef || model || "").trim();
  const resumeCb = typeof onUnlocked === "function"
    ? onUnlocked
    : (typeof onReady === "function" ? onReady : null);
  const checkItems = buildPreflightItems(items, styleIds, layoutIds);
  // Empty modelRef resolves to the server's default website model (#982 P0-2).
  const explicitSite = effectiveModel.startsWith("site:");
  const explicitThirdParty = Boolean(effectiveModel && !explicitSite);

  if (explicitThirdParty) {
    const siteOnly = findSiteModelOnlyAssets(checkItems, styles, layouts);
    if (siteOnly.length > 0) {
      const first = siteOnly[0];
      const names = siteOnly.slice(0, 4).map((a) => `${a.code}《${a.name}》`).join("、") + (siteOnly.length > 4 ? ` 等 ${siteOnly.length} 项` : "");
      let dlg = null;
      const closeSelf = () => {
        if (dlg && typeof dlg._closeSelf === "function") dlg._closeSelf();
        else closeModal();
      };
      const body = el("div", { class: "col", style: { gap: "8px" } },
        el("p", { style: { margin: 0, lineHeight: "1.6" } },
          `${first.scopeLabel}资源 ${names} 已隐藏提示词，仅支持通过网站生图模型生成，无法使用第三方/自带接口直接调用。`
        ),
        el("p", { class: "muted", style: { margin: 0, fontSize: "12.5px", lineHeight: "1.5" } },
          "请将生图模型切换为「网站模型」，或改选免费官方/自建画风后再生成。"
        )
      );
      const okBtn = el("button", { type: "button", class: "btn btn-primary", onClick: closeSelf }, "我知道了");
      const useStacked = shouldUseStackedModal(stacked);
      dlg = useStacked
        ? showStackedModal("需切换为网站生图模型", body, [okBtn])
        : showModal("需切换为网站生图模型", body, [okBtn]);
      return true;
    }
    return false;
  }

  const effectiveLoggedIn = typeof loggedIn === "boolean" ? loggedIn : isLoggedIn();
  const protectedAssets = explicitSite ? [] : findSiteModelOnlyAssets(checkItems, styles, layouts);
  if (!effectiveLoggedIn && (explicitSite || protectedAssets.length > 0)) {
    void openAuthPromptModal({
      mode: "feature",
      featureName: "使用手绘风网站模型生图",
      allowByok: true,
    }).then((ok) => {
      if (ok && typeof resumeCb === "function") {
        resumeCb([]);
      }
    });
    return true;
  }

  const lockedAssets = findLockedPaidAssets(checkItems, styles, layouts);
  if (lockedAssets.length > 0) {
    openBatchUnlockModal(lockedAssets, {
      styles,
      layouts,
      siteBase,
      actionLabel,
      stacked: stacked ?? true,
      onUnlocked: resumeCb,
    });
    return true;
  }

  const needCashCents = Math.round(Number(estCashCents || 0));
  if (needCashCents > 0 && !bypassCashNotice) {
    const cachedBal = getCachedApi("/api/account/balance");
    const eco = cachedBal ? parseEconomy(cachedBal) : null;
    if (eco && eco.hasData && !eco.offline && !eco.unavailable) {
      const resKey = String(resolution || "").trim().toLowerCase();
      let freeQuotaRemaining = Number(eco.totalFreeRemaining || 0);
      if (resKey) {
        const tier = (eco.quotaTiers || []).find((q) => String(q?.resolution || "").trim().toLowerCase() === resKey);
        freeQuotaRemaining = tier ? Number(tier.remaining || 0) : 0;
      }
      if (
        freeQuotaRemaining === 0
        && typeof eco.cashBalanceCents === "number"
        && Number.isFinite(eco.cashBalanceCents)
        && eco.cashBalanceCents < needCashCents
      ) {
        openPreflightCashNoticeModal({
          cashBalanceCents: eco.cashBalanceCents,
          estCashCents: needCashCents,
          imageCount,
          siteBase,
          stacked: stacked ?? true,
          onProceed: resumeCb,
        });
        return true;
      }
    }
  }

  return false;
}

/**
 * Inspects an array of generation items against local catalog styles/layouts
 * and returns deduplicated locked paid resources (#231).
 */
export function findLockedPaidAssets(items, styles = [], layouts = []) {
  const styleMap = new Map();
  for (const s of Array.isArray(styles) ? styles : []) {
    for (const raw of [s?.number, s?.code, s?.communityCode, s?.id]) {
      const k = String(raw || "").trim().toUpperCase();
      if (k && !styleMap.has(k)) styleMap.set(k, s);
    }
  }
  const layoutMap = new Map();
  for (const l of Array.isArray(layouts) ? layouts : []) {
    for (const raw of [l?.code, l?.number, l?.communityCode, l?.id]) {
      const k = String(raw || "").trim().toUpperCase();
      if (k && !layoutMap.has(k)) layoutMap.set(k, l);
    }
  }
  const seen = new Set();
  const locked = [];
  const check = (rawCode, kind) => {
    const code = String(rawCode || "").trim().replace(/^#/, "");
    const key = code.toUpperCase();
    if (!key || seen.has(key)) return;
    const item = kind === "layout" ? layoutMap.get(key) : styleMap.get(key);
    if (!item) return;
    const isProtected = isProtectedCatalogResource(item);
    const cost = Number(item.unlockCost || 0);
    if (isProtected && cost > 0 && !item.unlocked && !item.isMine) {
      seen.add(key);
      locked.push({
        code: item.number || item.code || item.id || code,
        name: item.nameZh || item.name_zh || item.name || item.generationName || code,
        kind,
        unlockCost: Math.max(1, Math.round(cost)),
        source: item.source || item.sourceType || "community",
      });
    }
  };
  for (const it of Array.isArray(items) ? items : []) {
    if (!it || typeof it !== "object") continue;
    check(it.style || it.style1, "style");
    check(it.style2, "style");
    check(it.layout, "layout");
  }
  return locked;
}

function markLocalAssetsUnlocked(unlockedCodes, styles = [], layouts = []) {
  const set = new Set((unlockedCodes || []).map((c) => String(c || "").trim().replace(/^#/, "").toUpperCase()));
  if (!set.size) return;
  for (const list of [styles, layouts]) {
    if (!Array.isArray(list)) continue;
    for (const item of list) {
      for (const raw of [item?.number, item?.code, item?.communityCode, item?.id]) {
        const k = String(raw || "").trim().replace(/^#/, "").toUpperCase();
        if (k && set.has(k)) {
          item.unlocked = true;
          break;
        }
      }
    }
  }
  try {
    window.dispatchEvent(new CustomEvent(RESOURCES_UNLOCKED_EVENT, { detail: { codes: Array.from(set) } }));
  } catch {}
}

function extractBalanceFromInitial(initialBalance) {
  if (!initialBalance || typeof initialBalance !== "object") return null;
  if (initialBalance.economy && typeof initialBalance.economy === "object") {
    const eco = parseEconomy(initialBalance);
    if (eco.points !== null || eco.cashBalanceCents !== null) {
      return { points: eco.points, cashBalanceCents: eco.cashBalanceCents, loading: false };
    }
  }
  const rawPts = initialBalance.points ?? initialBalance.balanceCredits ?? initialBalance.credits ?? null;
  const pts = rawPts !== null && rawPts !== undefined && rawPts !== "" && Number.isFinite(Number(rawPts))
    ? Math.trunc(Number(rawPts))
    : null;
  const rawCash = initialBalance.cashBalanceCents ?? initialBalance.balanceCents ?? null;
  const cash = rawCash !== null && rawCash !== undefined && rawCash !== "" && Number.isFinite(Number(rawCash))
    ? Math.round(Number(rawCash))
    : null;
  if (pts === null && cash === null) return null;
  return { points: pts, cashBalanceCents: cash, loading: false };
}

/**
 * Opens a live balance-aware confirmation dialog to unlock one or more paid
 * styles/layouts with points, explicit cash-cover consent, or stacked points
 * recharge-and-resume (#231, #982).
 * Accepts BOTH `(lockedAssets, opts)` and legacy `({ lockedAssets, ... })`.
 */
export function openBatchUnlockModal(arg1 = {}, arg2 = {}) {
  const cfg = Array.isArray(arg1)
    ? { ...(arg2 && typeof arg2 === "object" ? arg2 : {}), lockedAssets: arg1 }
    : (arg1 && typeof arg1 === "object" ? arg1 : {});
  const {
    lockedAssets = [],
    siteBase = "https://handraw-style.com",
    styles = [],
    layouts = [],
    actionLabel = "继续生成",
    onUnlocked = null,
    onReady = null,
    onRetry = null,
    stacked = undefined,
    initialBalance = null,
  } = cfg;

  const finishCallback = typeof onUnlocked === "function"
    ? onUnlocked
    : (typeof onReady === "function" ? onReady : (typeof onRetry === "function" ? onRetry : null));
  const cleanActionLabel = String(actionLabel || "继续生成")
    .trim()
    .replace(/^解锁并\s*/, "")
    .replace(/^解锁$/, "继续") || "继续生成";

  const seenCodes = new Set();
  const list = [];
  for (const raw of Array.isArray(lockedAssets) ? lockedAssets : []) {
    const norm = normalizeLockedAssetItem(raw);
    if (!norm) continue;
    const key = norm.code.toUpperCase();
    if (seenCodes.has(key)) continue;
    seenCodes.add(key);
    list.push(norm);
  }
  if (!list.length) return false;

  const cleanSiteBase = String(siteBase || "https://handraw-style.com").replace(/\/+$/, "");
  const single = list.length === 1 ? list[0] : null;
  const title = single
    ? `🔓 解锁收费${single.kind === "layout" ? "图型" : "画风"}`
    : `🔓 解锁 ${list.length} 项收费资源`;

  const unlockedSet = new Set();
  const getRemainingList = () => list.filter((a) => !unlockedSet.has(a.code.toUpperCase()));
  const getRemainingCost = () => getRemainingList().reduce((sum, a) => sum + a.unlockCost, 0);

  const cachedBal = getCachedApi("/api/account/balance");
  const initialSnap = extractBalanceFromInitial(initialBalance) || extractBalanceFromInitial(cachedBal);
  const balState = {
    points: initialSnap ? initialSnap.points : null,
    cashBalanceCents: initialSnap ? initialSnap.cashBalanceCents : null,
    loading: !initialSnap,
    refreshing: false,
    busy: false,
    notice: "",
    noticeTone: "info", // "info" | "warn"
  };

  let closed = false;
  let dlg = null;
  const closeSelf = () => {
    if (dlg && typeof dlg._closeSelf === "function") dlg._closeSelf();
    else closeModal();
  };

  const introEl = el("p", { style: { margin: 0, lineHeight: "1.6", fontSize: "13px" } }, "");
  const balanceStrip = el("div", { class: "econ-unlock-balance", role: "status" });
  const rowsHost = el("div", { class: "col", style: { gap: "6px", maxHeight: "220px", overflowY: "auto" } });
  const noticeBox = el("div", { class: "econ-unlock-notice hidden", role: "status" });
  const body = el("div", { class: "col", style: { gap: "10px" } }, introEl, balanceStrip, rowsHost, noticeBox);

  const cancelBtn = el("button", { type: "button", class: "btn", onClick: closeSelf }, "取消");
  const secondaryBtn = el("button", { type: "button", class: "btn hidden" }, "");
  const primaryBtn = el("button", {
    type: "button",
    class: "btn btn-primary",
    dataset: { role: "confirm-batch-unlock" },
  }, "");

  const renderRows = () => {
    clear(rowsHost);
    for (const a of list) {
      const done = unlockedSet.has(a.code.toUpperCase());
      const scope = a.source === "exclusive" ? "官网独占" : "社区收费";
      const kindLbl = a.kind === "layout" ? "图型" : "画风";
      rowsHost.appendChild(el("div", {
        class: "econ-unlock-item" + (done ? " is-done" : ""),
      },
        el("div", { class: "col", style: { gap: "2px", minWidth: 0 } },
          el("strong", { style: { fontSize: "13px" } }, `${a.code}《${a.name}》`),
          el("span", { class: "muted", style: { fontSize: "11.5px" } },
            done ? "本次已完成解锁" : `${scope}${kindLbl} · 永久解锁，后续重复使用不重复扣分`
          )
        ),
        el("span", { class: "badge " + (done ? "badge-ok" : "badge-accent"), style: { flexShrink: 0 } },
          done ? "✓ 已解锁" : `🔒 ${a.unlockCost} 积分`
        )
      ));
    }
  };

  const renderNotice = () => {
    if (!balState.notice) {
      noticeBox.classList.add("hidden");
      noticeBox.textContent = "";
      return;
    }
    noticeBox.classList.remove("hidden");
    noticeBox.classList.toggle("is-warn", balState.noticeTone === "warn");
    noticeBox.textContent = balState.notice;
  };

  const getCaseMode = () => {
    const totalCost = getRemainingCost();
    const pts = balState.points;
    const cash = balState.cashBalanceCents;
    if (pts === null || pts === undefined) {
      return { mode: balState.loading ? "loading" : "unknown", totalCost, pts: null, shortfallPoints: 0, shortfallCents: 0, cash };
    }
    if (pts >= totalCost) {
      return { mode: "caseA", totalCost, pts, shortfallPoints: 0, shortfallCents: 0, cash };
    }
    const shortfallPoints = Math.max(1, totalCost - pts);
    const shortfallCents = shortfallPoints * 10;
    if (cash !== null && cash !== undefined && cash >= shortfallCents) {
      return { mode: "caseB", totalCost, pts, shortfallPoints, shortfallCents, cash };
    }
    return { mode: "caseC", totalCost, pts, shortfallPoints, shortfallCents, cash };
  };

  const syncBalanceAndUi = async ({ autoAdvanceOnSufficient = false, userClickedRefresh = false } = {}) => {
    balState.refreshing = true;
    renderAll();
    try {
      const res = await api("GET", "/api/account/balance?refresh=1", undefined, {
        skipAuthGate: true,
        silentAuth: true,
        noCache: true,
      });
      if (closed) return null;
      const eco = parseEconomy(res);
      if (eco.points !== null) balState.points = eco.points;
      if (eco.cashBalanceCents !== null) balState.cashBalanceCents = eco.cashBalanceCents;
      balState.loading = false;
      balState.refreshing = false;
      const info = getCaseMode();
      if (info.mode === "caseA" && autoAdvanceOnSufficient) {
        balState.notice = "";
        renderAll();
        await runUnlock(false);
        return eco;
      }
      if (userClickedRefresh) {
        if (info.mode === "caseA") {
          balState.notice = "";
          renderAll();
          await runUnlock(false);
          return eco;
        }
        if (info.mode === "caseB") {
          balState.noticeTone = "info";
          balState.notice = `余额已刷新：当前 ${info.pts} 积分，可使用现金余额补足 ${formatYuanCents(info.shortfallCents)} 完成解锁。`;
        } else if (info.mode === "caseC") {
          balState.noticeTone = "info";
          balState.notice = `已刷新：当前 ${info.pts} 积分，仍差 ${info.shortfallPoints} 积分；若刚在网页完成支付，请稍等 2 秒再点刷新。`;
        }
      }
      renderAll();
      return eco;
    } catch {
      if (closed) return null;
      balState.loading = false;
      balState.refreshing = false;
      if (userClickedRefresh) {
        balState.noticeTone = "warn";
        balState.notice = "暂未获取到最新余额，请检查网络后重试。";
      }
      renderAll();
      return null;
    }
  };

  const openPointsRecharge = (info) => {
    const shortfall = Math.max(1, info.shortfallPoints || info.totalCost);
    openWallet(`${cleanSiteBase}/?view=wallet`, "points", {
      stacked: true,
      shortfallPoints: shortfall,
      targetPoints: info.totalCost,
      hint: `解锁还差 ${shortfall} 积分，充值完成后将自动返回继续`,
      onPaid: async (freshBal) => {
        if (closed) return;
        const snap = extractBalanceFromInitial(freshBal);
        if (snap) {
          if (snap.points !== null) balState.points = snap.points;
          if (snap.cashBalanceCents !== null) balState.cashBalanceCents = snap.cashBalanceCents;
          balState.loading = false;
        }
        await syncBalanceAndUi({ autoAdvanceOnSufficient: true });
      },
    });
  };

  const runUnlock = async (allowCashCover = false) => {
    if (balState.busy || closed) return;
    const targets = getRemainingList();
    if (!targets.length) {
      closeSelf();
      if (typeof finishCallback === "function") finishCallback(list.map((x) => x.code));
      return;
    }
    balState.busy = true;
    balState.notice = "";
    renderAll();

    const newlyUnlocked = [];
    try {
      for (let i = 0; i < targets.length; i++) {
        const item = targets[i];
        primaryBtn.textContent = targets.length > 1 ? `正在解锁 (${i + 1}/${targets.length})…` : "正在解锁…";
        const payload = allowCashCover ? { allowCashCover: true } : {};
        await api("POST", `/api/resources/community/${encodeURIComponent(item.code)}/unlock`, payload);
        unlockedSet.add(item.code.toUpperCase());
        newlyUnlocked.push(item.code);
      }
      const allCodes = list.map((x) => x.code);
      markLocalAssetsUnlocked(allCodes, styles, layouts);
      invalidateApiCache(["/api/resources/", "/api/mine/", "/api/account/balance"]);
      notifyBalanceUpdated({ source: "asset_unlock", unlockedCodes: allCodes });
      if (!closed) closeSelf();
      toast(
        list.length > 1
          ? `已解锁 ${list.length} 项收费资源，正在自动${cleanActionLabel}…`
          : `已解锁《${list[0].name}》，正在自动${cleanActionLabel}…`
      );
      if (typeof finishCallback === "function") {
        finishCallback(allCodes);
      }
    } catch (err) {
      if (newlyUnlocked.length > 0) {
        markLocalAssetsUnlocked(newlyUnlocked, styles, layouts);
        invalidateApiCache(["/api/resources/", "/api/mine/", "/api/account/balance"]);
        notifyBalanceUpdated({ source: "asset_unlock_partial", unlockedCodes: newlyUnlocked });
      }
      if (closed) return;
      const errData = err?.data && typeof err.data === "object" ? err.data : {};
      const errMsg = String(err?.message || "解锁未完成，请稍后重试");
      const isCreditShort = err?.status === 402 || err?.code === "insufficient_credits" || /积分不足/.test(errMsg);
      if (isCreditShort) {
        const snap = extractBalanceFromInitial(errData);
        if (snap) {
          if (snap.points !== null) balState.points = snap.points;
          if (snap.cashBalanceCents !== null) balState.cashBalanceCents = snap.cashBalanceCents;
          balState.loading = false;
        }
        balState.noticeTone = "info";
        balState.notice = "当前积分不足，请选择下方方式补足后继续。";
        balState.busy = false;
        renderAll();
        if (!snap) void syncBalanceAndUi({ autoAdvanceOnSufficient: false });
        return;
      }
      balState.noticeTone = "warn";
      balState.notice = errMsg;
      balState.busy = false;
      renderAll();
    }
  };

  const renderAll = () => {
    const remaining = getRemainingList();
    const info = getCaseMode();

    introEl.textContent = single
      ? `当前使用了需积分解锁的${single.kind === "layout" ? "图型" : "画风"}，解锁后可立即${cleanActionLabel}：`
      : `当前包含 ${remaining.length} 项尚未解锁的收费资源，共需 ${info.totalCost} 积分，解锁后可立即${cleanActionLabel}：`;

    renderRows();
    renderNotice();

    clear(balanceStrip);
    balanceStrip.className = "econ-unlock-balance";

    cancelBtn.disabled = balState.busy;
    secondaryBtn.classList.add("hidden");
    secondaryBtn.disabled = balState.busy;
    secondaryBtn.onclick = null;
    primaryBtn.disabled = balState.busy;
    primaryBtn.onclick = null;

    if (info.mode === "loading") {
      balanceStrip.classList.add("is-loading");
      balanceStrip.appendChild(el("span", null, `正在核对当前积分余额… · 本次解锁：${info.totalCost} 积分`));
      primaryBtn.disabled = true;
      primaryBtn.textContent = "核对余额中…";
    } else if (info.mode === "caseA") {
      balanceStrip.classList.add("is-ok");
      const afterPts = Math.max(0, info.pts - info.totalCost);
      balanceStrip.appendChild(
        el("span", null, `当前积分：${info.pts} · 本次解锁：${info.totalCost} 积分 · 解锁后余：${afterPts} 积分`)
      );
      primaryBtn.textContent = `🔓 一键用 ${info.totalCost} 积分解锁并继续`;
      primaryBtn.onclick = () => { void runUnlock(false); };
    } else if (info.mode === "caseB") {
      balanceStrip.classList.add("is-cash");
      balanceStrip.appendChild(
        el("span", null, `当前 ${info.pts} 积分，还差 ${info.shortfallPoints} 积分 · 现金余额 ${formatYuanCents(info.cash)} 可直接补足 ${formatYuanCents(info.shortfallCents)}`)
      );
      secondaryBtn.classList.remove("hidden");
      secondaryBtn.textContent = "去充值积分";
      secondaryBtn.onclick = () => openPointsRecharge(info);
      primaryBtn.textContent = `💳 现金余额补足 ${formatYuanCents(info.shortfallCents)} 并解锁继续`;
      primaryBtn.onclick = () => { void runUnlock(true); };
    } else if (info.mode === "caseC") {
      balanceStrip.classList.add("is-short");
      balanceStrip.appendChild(
        el("span", null, `积分不足：当前 ${info.pts} 积分，需 ${info.totalCost} 积分，还差 ${info.shortfallPoints} 积分`)
      );
      secondaryBtn.classList.remove("hidden");
      secondaryBtn.disabled = balState.busy || balState.refreshing;
      secondaryBtn.textContent = balState.refreshing ? "正在刷新余额…" : "🔄 我已充值，刷新并继续";
      secondaryBtn.onclick = () => { void syncBalanceAndUi({ userClickedRefresh: true }); };
      primaryBtn.textContent = "💎 去充值积分";
      primaryBtn.onclick = () => openPointsRecharge(info);
    } else {
      balanceStrip.appendChild(el("span", null, `本次解锁需 ${info.totalCost} 积分（暂未同步最新余额）`));
      secondaryBtn.classList.remove("hidden");
      secondaryBtn.textContent = "💎 去充值积分";
      secondaryBtn.onclick = () => openPointsRecharge(info);
      primaryBtn.textContent = `🔓 一键用 ${info.totalCost} 积分解锁并继续`;
      primaryBtn.onclick = () => { void runUnlock(false); };
    }
  };

  renderAll();
  const useStacked = shouldUseStackedModal(stacked);
  const modalOpts = {
    className: "modal-econ-unlock",
    onClose: () => { closed = true; },
  };
  dlg = useStacked
    ? showStackedModal(title, body, [cancelBtn, secondaryBtn, primaryBtn], modalOpts)
    : showModal(title, body, [cancelBtn, secondaryBtn, primaryBtn], modalOpts);

  void syncBalanceAndUi({ autoAdvanceOnSufficient: false });
  return true;
}

/**
 * Convenience wrapper around openBatchUnlockModal for 1-click unlocks from
 * pickers, Atlas cards, and Work/Inspiration modals (#982).
 */
export function unlockSingleAssetWithGuide(asset, opts = {}) {
  const norm = normalizeLockedAssetItem(asset, opts?.kind || "");
  if (!norm) return false;
  return openBatchUnlockModal([norm], {
    stacked: opts?.stacked ?? true,
    actionLabel: opts?.actionLabel || "继续",
    ...opts,
  });
}

function normalizePermissionErrorInput(errOrJob) {
  if (!errOrJob) return { code: "", message: "", data: {}, status: 0 };
  if (typeof errOrJob === "string") {
    return { code: "", message: errOrJob.trim(), data: {}, status: 0 };
  }
  const code = String(
    errOrJob.code
    || errOrJob.lastErrorCode
    || errOrJob.pauseErrorCode
    || errOrJob.errorCode
    || errOrJob.data?.code
    || ""
  ).trim().toLowerCase();
  const message = String(
    errOrJob.message
    || errOrJob.lastError
    || errOrJob.pauseReason
    || errOrJob.error
    || errOrJob.data?.error
    || ""
  ).trim();
  const data = (errOrJob.data && typeof errOrJob.data === "object" ? errOrJob.data : null)
    || (errOrJob.lastErrorExtra && typeof errOrJob.lastErrorExtra === "object" ? errOrJob.lastErrorExtra : null)
    || (errOrJob.pauseErrorExtra && typeof errOrJob.pauseErrorExtra === "object" ? errOrJob.pauseErrorExtra : null)
    || (errOrJob.errorExtra && typeof errOrJob.errorExtra === "object" ? errOrJob.errorExtra : null)
    || {};
  const status = Number(errOrJob.status || data.status || 0);
  return { code, message, data, status };
}

function parseLockedAssetsFromMessage(msg) {
  const text = String(msg || "");
  if (!text) return [];
  const patterns = [
    /尚未解锁[^A-Za-z0-9]*((?:USR|CS|CL|FX|LX)-[A-Za-z0-9_-]+)[^《]*《([^》]+)》[^0-9]*需\s*(\d+)\s*积分/,
    /((?:USR|CS|CL|FX|LX)-[A-Za-z0-9_-]+)[^《]*《([^》]+)》[^0-9]*(\d+)\s*积分/,
    /([A-Za-z0-9_-]{3,24})《([^》]+)》[^0-9]*(\d+)\s*积分/,
  ];
  for (const re of patterns) {
    const m = text.match(re);
    if (m) {
      const code = m[1];
      return [{
        code,
        name: m[2],
        kind: (text.includes("图型") || /^(?:USR-L|CL|LX)-/i.test(code)) ? "layout" : "style",
        unlockCost: Math.max(1, Number(m[3]) || 5),
        source: text.includes("官网独占") || text.includes("官网限定") ? "exclusive" : "community",
      }];
    }
  }
  return [];
}

/**
 * Intercepts 403 `asset_locked` / `resource_locked` errors (from API Error,
 * async job object, or raw error string) and opens the balance-aware
 * confirm-to-unlock-and-continue modal (#231, #982).
 */
export function maybeHandleAssetLockedError(errOrJob, opts = {}) {
  const {
    styles = [],
    layouts = [],
    actionLabel = "继续生成",
    onUnlocked = null,
    onRetry = null,
    stacked = undefined,
  } = opts || {};

  const { code, message, data } = normalizePermissionErrorInput(errOrJob);
  let lockedAssets = Array.isArray(data.lockedAssets) ? data.lockedAssets : [];
  if (!lockedAssets.length && Array.isArray(data.lockedResources)) {
    lockedAssets = data.lockedResources;
  }
  if (!lockedAssets.length && (code === "asset_locked" || code === "resource_locked" || message.includes("尚未解锁"))) {
    lockedAssets = parseLockedAssetsFromMessage(message);
  }
  if (!lockedAssets.length && code !== "asset_locked" && code !== "resource_locked") {
    return false;
  }
  if (!lockedAssets.length && data.resourceId) {
    lockedAssets = [{
      code: data.resourceId,
      name: data.resourceName || data.resourceId,
      kind: data.resourceKind === "layout" ? "layout" : "style",
      unlockCost: Number(data.priceCredits || data.unlockCost || 5),
      source: data.source || "community",
    }];
  }
  if (!lockedAssets.length) return false;

  const resumeCb = typeof onRetry === "function" ? onRetry : onUnlocked;
  return openBatchUnlockModal(lockedAssets, {
    siteBase: data.siteBase || "https://handraw-style.com",
    styles,
    layouts,
    actionLabel,
    stacked: stacked ?? true,
    initialBalance: data,
    onUnlocked: resumeCb,
  });
}

/**
 * Unified runtime permission/unlock/credit/cash error handler for ALL sync &
 * async generation flows (#982).
 * Accepts API Error, async job object ({ lastErrorCode, lastErrorExtra, lastError }),
 * or raw error string. Returns `true` when handled gracefully so callers skip
 * raw red error toasts.
 */
export function maybeHandleGenerationPermissionError(errOrJob, opts = {}) {
  const {
    onRetry = null,
    onUnlocked = null,
    stacked = undefined,
    styles = [],
    layouts = [],
    actionLabel = "继续生成",
    resolution = "",
    onSwitchTo1k = null,
  } = opts || {};

  const resumeCb = typeof onRetry === "function" ? onRetry : onUnlocked;

  if (maybeHandleAssetLockedError(errOrJob, {
    styles,
    layouts,
    actionLabel,
    stacked: stacked ?? true,
    onRetry: resumeCb,
    onUnlocked: resumeCb,
  })) {
    return true;
  }

  const { code, message, data, status } = normalizePermissionErrorInput(errOrJob);
  const siteBase = String(data.siteBase || "https://handraw-style.com").replace(/\/+$/, "");

  if (
    code === "insufficient_credits"
    || (status === 402 && /积分/.test(message))
    || /积分不足/.test(message)
  ) {
    const shortfall = Number(data.shortfallPoints || 0);
    const targetPoints = Number(data.cost || data.totalUnlockCost || 0);
    const hint = shortfall > 0
      ? `当前积分不足，还差 ${shortfall} 积分，充值完成后将自动返回继续`
      : "当前积分不足，充值完成后将自动返回继续";
    openWallet(`${siteBase}/?view=wallet`, "points", {
      stacked: stacked ?? true,
      shortfallPoints: shortfall > 0 ? shortfall : undefined,
      targetPoints: targetPoints > 0 ? targetPoints : undefined,
      hint,
      onPaid: () => {
        if (typeof resumeCb === "function") resumeCb();
      },
    });
    return true;
  }

  if (
    code === "insufficient_cash"
    || (status === 402 && !/积分/.test(message))
    || /生图现金余额不足|通用人民币余额不足|余额不足/.test(message)
  ) {
    return maybeHandleInsufficientCashError(
      { code: code || "insufficient_cash", message, data, status },
      {
        resolution,
        onSwitchTo1k,
        onRetry: resumeCb,
        stacked: stacked ?? true,
      }
    );
  }

  return false;
}

function walletSvgIcon(kind) {
  const ns = "http://www.w3.org/2000/svg";
  const svg = document.createElementNS(ns, "svg");
  svg.setAttribute("viewBox", "0 0 20 20");
  svg.setAttribute("fill", "none");
  svg.setAttribute("aria-hidden", "true");
  svg.classList.add("wl-ico");
  const add = (tag, attrs) => {
    const n = document.createElementNS(ns, tag);
    for (const [k, v] of Object.entries(attrs)) n.setAttribute(k, v);
    svg.appendChild(n);
  };
  if (kind === "shield") {
    add("path", { d: "M10 2.2 16.5 4.8v4.7c0 4.1-2.8 7.1-6.5 8.3-3.7-1.2-6.5-4.2-6.5-8.3V4.8L10 2.2Z", stroke: "currentColor", "stroke-width": "1.6", "stroke-linejoin": "round" });
    add("path", { d: "M7.2 10.1 9.1 12l3.8-4", stroke: "currentColor", "stroke-width": "1.6", "stroke-linecap": "round", "stroke-linejoin": "round" });
  } else if (kind === "check") {
    add("circle", { cx: "10", cy: "10", r: "8", stroke: "currentColor", "stroke-width": "1.6" });
    add("path", { d: "M6.5 10.2 8.9 12.6 13.7 7.6", stroke: "currentColor", "stroke-width": "1.8", "stroke-linecap": "round", "stroke-linejoin": "round" });
  } else if (kind === "lock") {
    add("rect", { x: "4.2", y: "8.8", width: "11.6", height: "8.2", rx: "2.2", stroke: "currentColor", "stroke-width": "1.5" });
    add("path", { d: "M6.8 8.8V6.4a3.2 3.2 0 0 1 6.4 0v2.4", stroke: "currentColor", "stroke-width": "1.5", "stroke-linecap": "round" });
  }
  return svg;
}

function paymentMethodTone(method) {
  const s = `${method?.id || ""} ${method?.label || ""}`.toLowerCase();
  if (s.includes("wechat") || s.includes("wx") || s.includes("微信")) return "wechat";
  if (s.includes("alipay") || s.includes("ali") || s.includes("支付宝")) return "alipay";
  return "default";
}

function paymentMethodIcon(tone, size = 20) {
  const ns = "http://www.w3.org/2000/svg";
  const svg = document.createElementNS(ns, "svg");
  svg.setAttribute("width", String(size));
  svg.setAttribute("height", String(size));
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("fill", "none");
  svg.setAttribute("aria-hidden", "true");
  svg.classList.add("wl-method-icon", `is-${tone}`);
  const add = (tag, attrs) => {
    const n = document.createElementNS(ns, tag);
    for (const [k, v] of Object.entries(attrs)) n.setAttribute(k, v);
    svg.appendChild(n);
  };
  if (tone === "wechat") {
    add("rect", { width: "24", height: "24", rx: "6", fill: "currentColor", "fill-opacity": "0.14" });
    add("path", {
      d: "M9.6 6.2C6.4 6.2 3.8 8.38 3.8 11.08c0 1.54.85 2.9 2.18 3.8l-.55 1.98 2.08-1.08c.66.19 1.36.3 2.09.3.22 0 .44-.01.65-.03a4.36 4.36 0 0 1-.23-1.4c0-2.55 2.4-4.62 5.36-4.62.27 0 .54.02.8.06C15.65 7.82 12.92 6.2 9.6 6.2Zm-2.02 3.8a.86.86 0 1 1 0-1.72.86.86 0 0 1 0 1.72Zm4.04 0a.86.86 0 1 1 0-1.72.86.86 0 0 1 0 1.72Z",
      fill: "currentColor",
    });
    add("path", {
      d: "M15.46 11.1c-2.58 0-4.68 1.74-4.68 3.9 0 2.15 2.1 3.9 4.68 3.9.58 0 1.13-.09 1.65-.25l1.68.88-.44-1.6c1.09-.74 1.79-1.88 1.79-3.18 0-2.01-2.1-3.65-4.68-3.65Zm-1.56 3.18a.72.72 0 1 1 0-1.44.72.72 0 0 1 0 1.44Zm3.12 0a.72.72 0 1 1 0-1.44.72.72 0 0 1 0 1.44Z",
      fill: "currentColor",
    });
  } else if (tone === "alipay") {
    add("rect", { width: "24", height: "24", rx: "6", fill: "currentColor" });
    add("path", {
      d: "M18.92 15.17c-1.56-.56-3.42-1.28-4.53-1.74.59-1.17 1.04-2.46 1.32-3.79h-3.04V8.36h3.74V7.3h-3.74V5.35h-1.63c-.28 0-.31.26-.31.26v1.7H7.06v1.05h3.67v1.28H7.78v1h5.87c-.21.84-.53 1.66-.93 2.41-1.3-.47-2.66-.86-3.95-.86-1.85 0-3.18.94-3.18 2.42 0 1.44 1.18 2.4 3.03 2.4 1.62 0 3.09-.82 4.24-2.14 1.38.68 3.63 1.72 5.38 2.46.37-.66.62-1.39.68-2.06Zm-9.97.86c-1.15 0-1.92-.49-1.92-1.28 0-.77.79-1.33 1.98-1.33 1.07 0 2.13.34 3.12.78-.93 1.16-2.06 1.83-3.18 1.83Z",
      fill: "#FFFFFF",
    });
  } else {
    add("rect", { width: "24", height: "24", rx: "6", fill: "currentColor", "fill-opacity": "0.14" });
    add("rect", { x: "5", y: "7.5", width: "14", height: "9", rx: "2", stroke: "currentColor", "stroke-width": "1.6" });
    add("path", { d: "M5 10.5h14", stroke: "currentColor", "stroke-width": "1.6" });
  }
  return svg;
}

// A scoped device token can request a QR code, never a browser login.
// Supports both legacy `openWallet(walletUrl, initialPurpose, opts)` and new
// `openWallet(initialTab, opts)` with stacked mode, contextual hint & onPaid callback (#982).
export async function openWallet(arg1 = "https://handraw-style.com/?view=wallet", arg2 = undefined, arg3 = undefined) {
  let targetUrl = "https://handraw-style.com/?view=wallet";
  let initialPurpose = "cash";
  let opts = {};

  if (arg1 && typeof arg1 === "object") {
    opts = arg1;
    if (opts.walletUrl) targetUrl = String(opts.walletUrl);
    if (opts.tab || opts.purpose || opts.initialPurpose || opts.initialTab) {
      initialPurpose = String(opts.tab || opts.purpose || opts.initialPurpose || opts.initialTab);
    }
  } else {
    const s1 = String(arg1 || "").trim();
    if (s1 === "points" || s1 === "cash") {
      initialPurpose = s1;
      if (arg2 && typeof arg2 === "object") opts = arg2;
      else if (typeof arg2 === "string" && /^https?:\/\//i.test(arg2)) targetUrl = arg2;
    } else {
      if (s1) targetUrl = s1;
      if (typeof arg2 === "string") {
        initialPurpose = arg2;
        if (arg3 && typeof arg3 === "object") opts = arg3;
      } else if (arg2 && typeof arg2 === "object") {
        opts = arg2;
        if (opts.tab || opts.purpose || opts.initialPurpose || opts.initialTab) {
          initialPurpose = String(opts.tab || opts.purpose || opts.initialPurpose || opts.initialTab);
        }
      }
    }
  }
  if (opts.walletUrl) targetUrl = String(opts.walletUrl);
  if (opts.siteBase && !opts.walletUrl && targetUrl === "https://handraw-style.com/?view=wallet") {
    targetUrl = `${String(opts.siteBase).replace(/\/+$/, "")}/?view=wallet`;
  }
  initialPurpose = initialPurpose === "points" ? "points" : "cash";

  const shortfallPoints = Math.max(0, Math.ceil(Number(opts.shortfallPoints || 0)));
  const targetPoints = Math.max(0, Math.ceil(Number(opts.targetPoints || 0)));
  const hintText = String(
    opts.hint
    || (initialPurpose === "points" && shortfallPoints > 0
      ? `解锁还差 ${shortfallPoints} 积分，充值完成后将自动返回继续`
      : "")
  ).trim();
  const onPaidCb = typeof opts.onPaid === "function" ? opts.onPaid : null;

  const request = (action, fields = {}) => api("POST", "/api/account/wallet", { action, ...fields });
  const root = el("div", { class: "wl-shell" });
  const submit = el("button", { type: "button", class: "btn btn-primary wl-submit-btn", disabled: true }, "充值");
  const fallback = el("button", {
    type: "button",
    class: "btn wl-web-btn",
    onClick: () => {
      markExternalWalletOpened();
      openURL(targetUrl);
    },
  }, "网页钱包与账单 ↗");
  let stopped = false;
  let timer;
  let dlg = null;
  const closeWallet = () => {
    if (dlg && typeof dlg._closeSelf === "function") dlg._closeSelf();
    else closeModal();
  };

  const loadingView = el("div", { class: "wl-loading" },
    el("span", { class: "wl-pulse-dot", "aria-hidden": "true" }),
    el("span", { role: "status" }, "正在核对官方充值通道与当前账号…")
  );
  root.append(loadingView);

  const useStacked = shouldUseStackedModal(opts.stacked);
  const modalOpts = {
    className: "modal-wallet-recharge",
    onClose() {
      stopped = true;
      clearTimeout(timer);
    },
  };
  dlg = useStacked
    ? showStackedModal("钱包充值", root, [fallback, submit], modalOpts)
    : showModal("钱包充值", root, [fallback, submit], modalOpts);

  try {
    const { username, userId, methods } = await request("options");
    if (stopped) return;
    const methodList = Array.isArray(methods) && methods.length ? methods : [{ id: "wechat", label: "微信支付" }];
    let selectedPurpose = initialPurpose;
    let selectedMethodId = methodList[0].id;
    const neededPts = shortfallPoints || targetPoints;
    let currentYuan = (selectedPurpose === "points" && neededPts > 0)
      ? Math.max(1, Math.min(10000, Math.ceil(neededPts / 10)))
      : 10;

    const buildAccountBanner = () => el("div", { class: "wl-account-card" },
      el("div", { class: "wl-account-left" },
        el("span", { class: "wl-seal-badge", "aria-hidden": "true" }, walletSvgIcon("shield")),
        el("div", { class: "wl-account-meta" },
          el("span", { class: "wl-account-kicker" }, "手绘风官方直充账户"),
          el("strong", { class: "wl-account-name" }, "@" + username)
        )
      ),
      el("span", { class: "wl-verified-pill" }, "实时到账")
    );

    const buildContextHint = () => (hintText
      ? el("div", { class: "wl-context-hint", role: "status" }, hintText)
      : null);

    const renderFormStage = (errMsg = "") => {
      clearTimeout(timer);
      const formWrap = el("div", { class: "wl-form" });

      // 1. Purpose segmented cards
      const purposeDefs = [
        { id: "cash", title: "现金余额", sub: "用于生图、热榜与云端数据" },
        { id: "points", title: "社区积分", sub: "1 元 = 10 积分 · 解锁画风" },
      ];
      const purposeGrid = el("div", { class: "wl-purpose-grid", role: "radiogroup", "aria-label": "充值用途" });
      const pointsPreview = el("span", { class: "wl-amount-preview" });
      const syncPreview = () => {
        const y = Number(amountInput.value);
        if (selectedPurpose === "points" && Number.isInteger(y) && y >= 1 && y <= 10000) {
          pointsPreview.textContent = `预计到账 ${y * 10} 积分`;
          pointsPreview.hidden = false;
        } else {
          pointsPreview.textContent = "";
          pointsPreview.hidden = true;
        }
      };

      const purposeBtns = [];
      for (const def of purposeDefs) {
        const btn = el("button", {
          type: "button",
          class: "wl-purpose-card" + (selectedPurpose === def.id ? " is-active" : ""),
          role: "radio",
          "aria-checked": String(selectedPurpose === def.id),
          onClick: () => {
            selectedPurpose = def.id;
            purposeBtns.forEach(({ id, node }) => {
              const on = id === selectedPurpose;
              node.classList.toggle("is-active", on);
              node.setAttribute("aria-checked", String(on));
            });
            syncPreview();
          },
        },
          el("div", { class: "wl-purpose-head" },
            el("strong", { class: "wl-purpose-title" }, def.title),
            el("span", { class: "wl-radio-dot", "aria-hidden": "true" })
          ),
          el("span", { class: "wl-purpose-sub" }, def.sub)
        );
        purposeBtns.push({ id: def.id, node: btn });
        purposeGrid.append(btn);
      }

      // 2. Quick amount presets + custom input
      const presets = (selectedPurpose === "points" && currentYuan < 10)
        ? Array.from(new Set([currentYuan, 5, 10, 30])).sort((a, b) => a - b).slice(0, 4)
        : [10, 30, 50, 100];
      const presetRow = el("div", { class: "wl-preset-row", role: "group", "aria-label": "常用充值金额" });
      const amountInput = el("input", {
        class: "wl-amount-input",
        type: "number",
        inputmode: "numeric",
        min: 1,
        max: 10000,
        step: 1,
        value: String(currentYuan),
        placeholder: "输入 1–10000 整数金额",
        "aria-label": "充值金额（元）",
      });

      const presetBtns = presets.map((val) => {
        const b = el("button", {
          type: "button",
          class: "wl-preset-chip" + (currentYuan === val ? " is-active" : ""),
          onClick: () => {
            currentYuan = val;
            amountInput.value = String(val);
            syncPresets();
            syncPreview();
            statusNote.classList.remove("is-err");
            statusNote.textContent = "";
          },
        }, `¥${val}`);
        presetRow.append(b);
        return { val, node: b };
      });

      const syncPresets = () => {
        const v = Number(amountInput.value);
        presetBtns.forEach(({ val, node }) => node.classList.toggle("is-active", v === val));
      };

      amountInput.addEventListener("input", () => {
        const v = Number(amountInput.value);
        if (Number.isFinite(v)) currentYuan = v;
        syncPresets();
        syncPreview();
      });
      amountInput.addEventListener("keydown", (e) => {
        if (e.key === "Enter" && !submit.disabled) {
          e.preventDefault();
          submit.click();
        }
      });

      const amountBox = el("div", { class: "wl-amount-box" },
        el("span", { class: "wl-yen-sign", "aria-hidden": "true" }, "¥"),
        amountInput,
        pointsPreview
      );

      // 3. Payment methods
      const methodGrid = el("div", { class: "wl-method-grid", role: "radiogroup", "aria-label": "支付方式" });
      const methodBtns = [];
      for (const m of methodList) {
        const tone = paymentMethodTone(m);
        const btn = el("button", {
          type: "button",
          class: `wl-method-card is-${tone}` + (selectedMethodId === m.id ? " is-active" : ""),
          role: "radio",
          "aria-checked": String(selectedMethodId === m.id),
          onClick: () => {
            selectedMethodId = m.id;
            methodBtns.forEach(({ id, node }) => {
              const on = id === selectedMethodId;
              node.classList.toggle("is-active", on);
              node.setAttribute("aria-checked", String(on));
            });
          },
        },
          paymentMethodIcon(tone, 20),
          el("span", { class: "wl-method-label" }, m.label)
        );
        methodBtns.push({ id: m.id, node: btn });
        methodGrid.append(btn);
      }

      const statusNote = el("div", { role: "status", class: "wl-status-note" + (errMsg ? " is-err" : "") }, errMsg);

      const trustStrip = el("div", { class: "wl-trust-strip" },
        walletSvgIcon("lock"),
        el("span", null, "官方加密直连 · 支付成功后自动刷新余额 · 账单可在网页端查询")
      );

      const formNodes = [
        buildContextHint(),
        buildAccountBanner(),
        el("div", { class: "wl-section" },
          el("div", { class: "wl-section-label" }, "充值用途"),
          purposeGrid
        ),
        el("div", { class: "wl-section" },
          el("div", { class: "wl-section-label" }, "充值金额（元）"),
          presetRow,
          amountBox
        ),
        el("div", { class: "wl-section" },
          el("div", { class: "wl-section-label" }, "支付方式"),
          methodGrid
        ),
        statusNote,
        trustStrip,
      ].filter(Boolean);
      formWrap.append(...formNodes);

      root.replaceChildren(formWrap);
      syncPreview();

      submit.hidden = false;
      submit.disabled = false;
      submit.textContent = "充值";
      submit.onclick = async () => {
        const yuan = amountInput.valueAsNumber;
        if (!Number.isInteger(yuan) || yuan < 1 || yuan > 10000) {
          statusNote.classList.add("is-err");
          statusNote.textContent = "请输入 1 至 10000 之间的整数金额。";
          amountInput.focus();
          return;
        }
        currentYuan = yuan;
        const disableAll = (flag) => {
          submit.disabled = flag;
          amountInput.disabled = flag;
          purposeBtns.forEach(({ node }) => { node.disabled = flag; });
          presetBtns.forEach(({ node }) => { node.disabled = flag; });
          methodBtns.forEach(({ node }) => { node.disabled = flag; });
        };
        disableAll(true);
        submit.textContent = "正在发起充值…";
        statusNote.classList.remove("is-err");
        statusNote.textContent = "正在向官方收银台安全创建订单…";
        try {
          const order = await request("create", {
            userId,
            purpose: selectedPurpose,
            amountYuan: yuan,
            paymentMethod: selectedMethodId,
          });
          if (stopped) return;
          if (order.amountCents !== yuan * 100 || !order.qrImageUrl?.startsWith("data:image/png;base64,")) {
            throw new Error("订单校验未通过，请在网页钱包核对订单。");
          }
          const methodObj = methodList.find((m) => m.id === selectedMethodId) || methodList[0];
          renderQrStage(order, yuan, selectedPurpose, methodObj);
        } catch (err) {
          if (stopped) return;
          disableAll(false);
          submit.textContent = "充值";
          statusNote.classList.add("is-err");
          statusNote.textContent = err.message || "发起充值失败，可前往网页钱包核对。";
        }
      };
    };

    const renderQrStage = (order, yuan, purposeVal, methodObj) => {
      const purposeText = purposeVal === "points" ? `社区积分（${yuan * 10} 积分）` : "现金余额";
      const methodLabel = methodObj?.label || "扫码支付";
      const tone = paymentMethodTone(methodObj);
      const pollStatusText = el("span", { role: "status" }, `请使用${methodLabel}扫码，到账后自动刷新`);
      const pollRow = el("div", { class: "wl-poll-row" },
        el("span", { class: "wl-pulse-dot", "aria-hidden": "true" }),
        pollStatusText
      );

      const backBtn = el("button", {
        type: "button",
        class: "wl-link-btn",
        onClick: () => renderFormStage(),
      }, "← 返回修改金额");

      const qrWrap = el("div", { class: "wl-qr-stage" },
        buildContextHint(),
        buildAccountBanner(),
        el("div", { class: "wl-order-ticket" },
          el("div", { class: "wl-ticket-row" },
            el("span", { class: "wl-ticket-k" }, purposeText),
            el("strong", { class: "wl-ticket-amt" }, `¥${yuan}`)
          ),
          el("div", { class: "wl-ticket-sub" },
            paymentMethodIcon(tone, 16),
            el("span", null, methodLabel),
            backBtn
          )
        ),
        el("div", { class: "wl-qr-frame" },
          el("span", { class: "wl-qr-corner is-tl", "aria-hidden": "true" }),
          el("span", { class: "wl-qr-corner is-tr", "aria-hidden": "true" }),
          el("span", { class: "wl-qr-corner is-bl", "aria-hidden": "true" }),
          el("span", { class: "wl-qr-corner is-br", "aria-hidden": "true" }),
          el("img", { class: "wl-qr-img", src: order.qrImageUrl, alt: `${methodLabel}扫码支付` })
        ),
        pollRow,
        el("div", { class: "wl-trust-strip" },
          walletSvgIcon("lock"),
          el("span", null, "单笔订单安全校验 · 请勿重复支付 · 支付完成后自动入账")
        )
      );

      root.replaceChildren(qrWrap);
      submit.textContent = "已支付，核对结果";
      submit.disabled = false;

      const until = Date.now() + 300000;
      async function poll() {
        clearTimeout(timer);
        submit.disabled = true;
        try {
          const result = await request("status", { orderId: order.orderId });
          if (stopped) return;
          if (result.status === "paid") {
            notifyBalanceUpdated({ source: "wallet_qr", yuan, purpose: purposeVal });
            const freshBalance = await api("GET", "/api/account/balance?refresh=1", undefined, {
              skipAuthGate: true,
              silentAuth: true,
              noCache: true,
            }).catch(() => null);
            if (stopped) return;
            if (onPaidCb) {
              closeWallet();
              toast(purposeVal === "points" ? `已到账 +${yuan * 10} 积分，正在继续…` : `已到账 ¥${yuan}.00，正在继续…`);
              onPaidCb(freshBalance);
              return;
            }
            renderPaidStage(yuan, purposeVal);
            return;
          }
          if (result.status !== "pending") {
            pollRow.classList.add("is-warn");
            pollStatusText.textContent = "订单状态已变化，请在网页钱包核对账单。";
            submit.textContent = "返回重试";
            submit.onclick = () => renderFormStage();
            submit.disabled = false;
            return;
          }
          pollStatusText.textContent = "暂未确认到账，请稍候（请勿重复支付）";
        } catch {
          pollStatusText.textContent = "暂时无法查询，请稍后重试（请勿重复支付）";
        }
        if (stopped) return;
        submit.disabled = false;
        if (Date.now() < until) {
          timer = setTimeout(poll, 4000);
        } else {
          pollStatusText.textContent = "已停止自动查询，支付后可点右下角手动核对。";
        }
      }
      submit.onclick = poll;
      timer = setTimeout(poll, 4000);
    };

    const renderPaidStage = (yuan, purposeVal) => {
      clearTimeout(timer);
      const detailText = purposeVal === "points"
        ? `+${yuan * 10} 积分（实付 ¥${yuan}）`
        : `+¥${yuan}.00 现金余额`;
      const paidView = el("div", { class: "wl-paid-stage" },
        el("div", { class: "wl-paid-emblem", "aria-hidden": "true" }, walletSvgIcon("check")),
        el("strong", { class: "wl-paid-title" }, "充值已到账"),
        el("div", { class: "wl-paid-amount" }, detailText),
        el("div", { class: "wl-paid-meta" }, `账户 @${username} · 余额已自动刷新至当前页面`)
      );
      root.replaceChildren(paidView);
      submit.textContent = "完成";
      submit.onclick = closeWallet;
      submit.disabled = false;
    };

    renderFormStage();
  } catch (err) {
    if (stopped) return;
    root.replaceChildren(
      el("div", { class: "wl-error-stage" },
        el("div", { class: "wl-error-title" }, "客户端直充暂不可用"),
        el("p", { class: "wl-error-desc" }, (err?.message || "暂时无法连接官方收银台") + "，请点击下方「网页钱包与账单 ↗」完成充值，切回客户端后余额会自动同步。")
      )
    );
    submit.hidden = true;
  }
}
