import { api, clear, closeDialogModal, copyText, el, invalidateApiCache, onEvent, openDialogModal, toast } from "./api.js";

/**
 * Unified Auth-Gate & Friendly Register/Login Onboarding Layer (#375).
 *
 * Guarantees that NO auth-requiring business request is ever sent to the server
 * when the user is signed out. Instead, interactive user actions immediately
 * open a non-destructive inline Register / Device-Login guide modal and
 * seamlessly resume the original action upon authorization.
 */

export const AUTH_CANCELED_MESSAGE = "已取消登录引导";

const authState = {
  initialized: false,
  loggedIn: false,
  siteBase: "https://handraw-style.com",
  authOnboarded: false,
  hasImageProvider: false,
  hasTextProviderOrHarness: false,
  defaultModel: "site:gpt-image-2.6",
  defaultTextModel: "",
  defaultVisionModel: "",
  sceneModels: {},
};

let authRuntimeHooks = {
  onNavigate: null,
  onAuthChanged: null,
};

let sseSubscribed = false;
let activeAuthModalPromise = null;

export function configureAuthGateHooks(hooks = {}) {
  authRuntimeHooks = { ...authRuntimeHooks, ...hooks };
  ensureAuthEventSubscription();
}

export function getAuthSnapshot() {
  return { ...authState, sceneModels: { ...(authState.sceneModels || {}) } };
}

export function isLoggedIn() {
  return Boolean(authState.loggedIn);
}

export function setAuthState(patch = {}) {
  if (!patch || typeof patch !== "object") return;
  if (typeof patch.loggedIn === "boolean") {
    authState.loggedIn = patch.loggedIn;
    authState.initialized = true;
  }
  if (typeof patch.siteBase === "string" && patch.siteBase.trim()) {
    authState.siteBase = patch.siteBase.trim().replace(/\/+$/, "");
  }
  if (typeof patch.authOnboarded === "boolean") {
    authState.authOnboarded = patch.authOnboarded;
  }
  if (typeof patch.hasImageProvider === "boolean") {
    authState.hasImageProvider = patch.hasImageProvider;
  }
  if (typeof patch.hasTextProviderOrHarness === "boolean") {
    authState.hasTextProviderOrHarness = patch.hasTextProviderOrHarness;
  }
  if (typeof patch.defaultModel === "string") {
    authState.defaultModel = patch.defaultModel;
  }
  if (typeof patch.defaultTextModel === "string") {
    authState.defaultTextModel = patch.defaultTextModel;
  }
  if (typeof patch.defaultVisionModel === "string") {
    authState.defaultVisionModel = patch.defaultVisionModel;
  }
  if (patch.sceneModels && typeof patch.sceneModels === "object") {
    authState.sceneModels = { ...patch.sceneModels };
  }
}

export function ingestAuthPayload(cleanPath, data) {
  if (!data || typeof data !== "object") return;
  ensureAuthEventSubscription();
  if (cleanPath === "/api/boot") {
    setAuthState({
      loggedIn: Boolean(data.loggedIn),
      siteBase: data.siteBase,
      authOnboarded: Boolean(data.authOnboarded),
      hasImageProvider: Boolean(data.hasImageProvider),
      hasTextProviderOrHarness: Boolean(data.hasTextProviderOrHarness),
      defaultModel: data.defaultModel,
      defaultTextModel: data.defaultTextModel,
      defaultVisionModel: data.defaultVisionModel,
      sceneModels: data.sceneModels,
    });
    return;
  }
  if (cleanPath === "/api/account" || cleanPath === "/api/account/balance") {
    if (typeof data.loggedIn === "boolean") {
      setAuthState({ loggedIn: data.loggedIn, siteBase: data.siteBase });
    }
    return;
  }
  if (cleanPath === "/api/models") {
    const hasImg = Array.isArray(data.providers) && data.providers.some((p) => Array.isArray(p?.models) && p.models.length > 0);
    const hasTxt = (Array.isArray(data.textProviders) && data.textProviders.some((p) => Array.isArray(p?.models) && p.models.length > 0))
      || (Array.isArray(data.harnesses) && data.harnesses.some((h) => h && h.available));
    setAuthState({
      loggedIn: typeof data.loggedIn === "boolean" ? data.loggedIn : authState.loggedIn,
      hasImageProvider: hasImg,
      hasTextProviderOrHarness: hasTxt,
      defaultModel: data.defaultModel ?? authState.defaultModel,
      defaultTextModel: data.defaultTextModel ?? authState.defaultTextModel,
      defaultVisionModel: data.defaultVisionModel ?? authState.defaultVisionModel,
      sceneModels: data.sceneModels ?? authState.sceneModels,
    });
    return;
  }
  if (cleanPath === "/api/settings") {
    const st = data.settings || {};
    const provs = Array.isArray(data.providers) ? data.providers : [];
    let hasImg = false;
    let hasTxt = false;
    for (const p of provs) {
      if (p?.enabled === false) continue;
      for (const m of p?.models || []) {
        const k = String(m?.kind || p?.purpose || "").toLowerCase();
        if (k === "image") hasImg = true;
        else hasTxt = true;
      }
    }
    setAuthState({
      siteBase: st.siteBase || authState.siteBase,
      authOnboarded: Boolean(st.authOnboarded),
      hasImageProvider: provs.length ? hasImg : authState.hasImageProvider,
      hasTextProviderOrHarness: provs.length ? (hasTxt || authState.hasTextProviderOrHarness) : authState.hasTextProviderOrHarness,
      defaultModel: st.defaultModel ?? authState.defaultModel,
      defaultTextModel: st.defaultTextModel ?? authState.defaultTextModel,
      defaultVisionModel: st.defaultVisionModel ?? authState.defaultVisionModel,
      sceneModels: st.sceneModels ?? authState.sceneModels,
    });
  }
}

function ensureAuthEventSubscription() {
  if (sseSubscribed || typeof window === "undefined") return;
  sseSubscribed = true;
  onEvent((msg) => {
    if (!msg) return;
    if (msg.type === "account" && msg.data && typeof msg.data === "object") {
      if (msg.data.status === "ok" || msg.data.loggedIn === true) {
        setAuthState({ loggedIn: true, siteBase: msg.data.siteBase });
      } else if (msg.data.loggedIn === false && !msg.data.active && msg.data.status !== "pending" && msg.data.status !== "syncing") {
        setAuthState({ loggedIn: false, siteBase: msg.data.siteBase });
      }
    }
  });
}

export function createAuthCanceledError() {
  const err = new Error(AUTH_CANCELED_MESSAGE);
  err.authCanceled = true;
  err.code = "auth_canceled";
  err.status = 401;
  return err;
}

export function isAuthCanceledError(err) {
  if (!err) return false;
  if (err === AUTH_CANCELED_MESSAGE) return true;
  if (typeof err === "object" && (err.authCanceled === true || err.code === "auth_canceled")) return true;
  if (typeof err === "string" && err === AUTH_CANCELED_MESSAGE) return true;
  if (typeof err?.message === "string" && err.message === AUTH_CANCELED_MESSAGE) return true;
  return false;
}

export function isSiteImageModelRef(rawRef) {
  const ref = String(rawRef || authState.defaultModel || "site:gpt-image-2.6").trim();
  return !ref || ref.startsWith("site:");
}

function resolveEffectiveTextRef(rawRef, sceneKey = "") {
  const explicit = String(rawRef || "").trim();
  if (explicit) return explicit;
  if (sceneKey && authState.sceneModels?.[sceneKey]) {
    return String(authState.sceneModels[sceneKey]).trim();
  }
  return String(authState.defaultTextModel || "").trim();
}

/**
 * Inspects an outgoing API call BEFORE any HTTP request is made.
 * Returns:
 *   - null: allowed without auth gate
 *   - { kind: "silent", data }: short-circuit locally without network or popup
 *   - { kind: "prompt", featureName, allowByok }: intercept & show friendly Register/Login guide
 */
export function evaluateRequestAuth(method, cleanPath, body, opts = {}) {
  if (opts?.skipAuthGate || authState.loggedIn || !authState.initialized) {
    return null;
  }
  const m = String(method || "GET").toUpperCase();
  const p = String(cleanPath || "").split("?")[0];
  const b = body && typeof body === "object" && !(body instanceof FormData) ? body : {};

  // 1. Passive background checks: short-circuit locally, zero server traffic, zero popup noise.
  if (m === "POST" && p === "/api/quote" && !opts?.interactive) {
    if (isSiteImageModelRef(b.modelRef)) {
      return {
        kind: "silent",
        data: { source: "site", loginRequired: true, freeCount: 0, totalCents: 0, limitCents: 200 },
      };
    }
    return null;
  }
  if (m === "GET" && p === "/api/account/balance" && !opts?.interactive) {
    return { kind: "silent", data: { loggedIn: false, siteBase: authState.siteBase } };
  }
  if (m === "GET" && p === "/api/account/level" && !opts?.interactive) {
    return { kind: "silent", data: { available: false, loggedIn: false, siteBase: authState.siteBase } };
  }
  if (m === "GET" && p === "/api/extensions/submissions/mine" && !opts?.interactive) {
    return { kind: "silent", data: { loggedIn: false, items: [], siteBase: authState.siteBase } };
  }

  if (opts?.silentAuth) {
    return {
      kind: "reject_silent",
    };
  }

  // 2. Always-Auth interactive routes
  if (m === "POST" && p === "/api/account/checkin") {
    return { kind: "prompt", featureName: "每日签到领积分" };
  }
  if (m === "POST" && /^\/api\/resources\/community\/[^/]+\/unlock$/.test(p)) {
    return { kind: "prompt", featureName: "解锁社区收费画风/图型" };
  }
  if (m === "POST" && /^\/api\/works\/[^/]+\/publish$/.test(p)) {
    return { kind: "prompt", featureName: "发布作品到社区" };
  }
  if (m === "POST" && /^\/api\/mine\/[^/]+\/[^/]+\/publish$/.test(p)) {
    return { kind: "prompt", featureName: "发布自建画风/图型" };
  }
  if (m === "POST" && p === "/api/mine/sync") {
    return { kind: "prompt", featureName: "云端同步个人画风与图型" };
  }
  if (m === "POST" && p === "/api/mine/recipes/sync") {
    return { kind: "prompt", featureName: "云端同步生图配方" };
  }
  if (m === "POST" && p === "/api/canvas/sync") {
    return { kind: "prompt", featureName: "云端同步画布工程" };
  }
  if (m === "POST" && /^\/api\/inspirations\/[^/]+\/unlock$/.test(p)) {
    return { kind: "prompt", featureName: "解锁社区灵感提示词" };
  }
  if (m === "POST" && /^\/api\/inspirations\/[^/]+\/comments$/.test(p)) {
    return { kind: "prompt", featureName: "发表灵感评论" };
  }
  if (m === "POST" && p === "/api/inspirations/like") {
    return { kind: "prompt", featureName: "点赞社区灵感" };
  }
  if (m === "POST" && p === "/api/inspirations/collect") {
    return { kind: "prompt", featureName: "收藏到云端收藏夹" };
  }
  if (m === "POST" && p === "/api/inspirations" && Boolean(b.syncCollection && b.workId)) {
    return { kind: "prompt", featureName: "收藏社区作品" };
  }
  if (m === "POST" && (/^\/api\/inspirations\/[^/]+\/share$/.test(p) || p === "/api/inspirations/batch-share")) {
    return { kind: "prompt", featureName: "发布灵感到社区广场" };
  }
  if (m === "GET" && p === "/api/inspirations/earnings") {
    return { kind: "prompt", featureName: "查看创作者积分收益" };
  }
  if (m === "POST" && p === "/api/extensions/submissions") {
    return { kind: "prompt", featureName: "推荐或提交扩展插件" };
  }
  if (m === "POST" && /^\/api\/publisher\/forum/.test(p)) {
    return { kind: "prompt", featureName: "发布内容到社区论坛" };
  }
  if (p === "/api/site/collections") {
    return { kind: "prompt", featureName: "查看网站云端收藏" };
  }
  if (p === "/api/site/history" || p.startsWith("/api/site/history/")) {
    return { kind: "prompt", featureName: "同步或管理网站生图历史" };
  }

  // 3. Model-conditional image generation routes
  if (
    m === "POST" && (
      p === "/api/generate" ||
      p === "/api/canvas/batch/start" ||
      p === "/api/canvas/batch/autopilot" ||
      /^\/api\/canvas\/batch\/[^/]+\/items\/[^/]+\/(?:run|retry)$/.test(p) ||
      /^\/api\/canvas\/batch\/[^/]+\/items\/[^/]+\/slides\/[^/]+\/generate$/.test(p) ||
      p === "/api/canvas/novel/asset-image" ||
      p === "/api/canvas/novel/autopilot/start"
    )
  ) {
    const imgRef = b.modelRef || b.visualConfig?.modelRef || b.imageModelRef || "";
    if (isSiteImageModelRef(imgRef)) {
      return { kind: "prompt", featureName: "使用手绘风网站模型生图", allowByok: true };
    }
    return null;
  }

  // 4. Model-conditional AI text / vision routes
  const aiSceneByPath = {
    "/api/studio/chat-plan": { scene: "studioPlan", label: "AI 画面规划", hasLocalFallback: true },
    "/api/chat/turn": { scene: "chat", label: "AI 助手对话", hasLocalFallback: false },
    "/api/article/plan": { scene: "articlePlan", label: "AI 文章配图规划", hasLocalFallback: true },
    "/api/article/edit": { scene: "articleEdit", label: "AI 改稿与写作建议", hasLocalFallback: false },
    "/api/series/plan": { scene: "studioPlan", label: "系列分镜规划", hasLocalFallback: true },
    "/api/prompt/expand": { scene: "studioPlan", label: "AI 扩写提示词", hasLocalFallback: true },
    "/api/create/inspiration-themes": { scene: "studioPlan", label: "AI 灵感主题发散", hasLocalFallback: false },
    "/api/mine/analyze": { scene: "", label: "AI 视觉提取画风/以图搜画风", hasLocalFallback: false },
    "/api/mine/suggest-name": { scene: "", label: "AI 推荐资源名称", hasLocalFallback: false },
    "/api/canvas/assistant": { scene: "canvas", label: "AI 画布工作流搭建", hasLocalFallback: true },
    "/api/canvas/architect": { scene: "canvas", label: "AI 画布架构师", hasLocalFallback: true },
    "/api/canvas/copy": { scene: "canvas", label: "AI 社媒文案生成", hasLocalFallback: true },
    "/api/canvas/topics/generate": { scene: "canvas", label: "AI 批量选题生成", hasLocalFallback: true },
    "/api/canvas/novel/analyze": { scene: "canvas", label: "AI 小说分镜拆解", hasLocalFallback: false },
    "/api/host/models/chat": { scene: "", label: "官方智能 AI 服务", hasLocalFallback: false },
  };
  if (m === "POST" && Object.prototype.hasOwnProperty.call(aiSceneByPath, p)) {
    const meta = aiSceneByPath[p];
    const effRef = resolveEffectiveTextRef(b.modelRef || b.textModelRef, meta.scene);
    if (effRef.startsWith("site:")) {
      return { kind: "prompt", featureName: meta.label, allowByok: true };
    }
    if (!effRef && !meta.hasLocalFallback && !authState.hasTextProviderOrHarness) {
      return { kind: "prompt", featureName: meta.label, allowByok: true };
    }
  }

  return null;
}

function formatMMSS(sec) {
  const s = Math.max(0, Math.ceil(sec));
  const mins = Math.floor(s / 60);
  const rem = s % 60;
  return `${String(mins).padStart(2, "0")}:${String(rem).padStart(2, "0")}`;
}

/**
 * Ensures the user is logged in before executing an interactive flow.
 * Resolves true if already logged in or after the user logs in via the modal;
 * resolves false if dismissed.
 */
export async function ensureLoggedIn(opts = {}) {
  if (authState.loggedIn) return true;
  return openAuthPromptModal(opts);
}

/**
 * Opens the unified non-destructive Register / Device-Login guide modal.
 * Resolves `true` once authorized, or `false` if dismissed/switched to BYOK.
 */
export function openAuthPromptModal({
  mode = "feature", // "welcome" | "feature"
  featureName = "",
  allowByok = true,
  onSwitchByok = null,
} = {}) {
  if (authState.loggedIn) return Promise.resolve(true);
  if (activeAuthModalPromise) return activeAuthModalPromise;

  // Quick-shot compact window: pop open the main window and start device login cleanly.
  if (typeof location !== "undefined" && location.pathname.endsWith("quick.html")) {
    activeAuthModalPromise = (async () => {
      try {
        await api("POST", "/api/window/main", {}, { skipAuthGate: true });
        await api("POST", "/api/account/login", {}, { skipAuthGate: true });
      } catch {}
      activeAuthModalPromise = null;
      return false;
    })();
    return activeAuthModalPromise;
  }

  activeAuthModalPromise = new Promise((resolve) => {
    const existing = document.getElementById("auth-gate-dialog");
    if (existing) {
      try { closeDialogModal(existing, ""); } catch {}
      existing.remove();
    }

    const isWelcome = mode === "welcome";
    const siteBase = String(authState.siteBase || "https://handraw-style.com").replace(/\/+$/, "");
    const registerUrl = `${siteBase}/?auth=register`;

    let settled = false;
    let pollTimer = null;
    let tickTimer = null;
    let currentSt = { status: "idle", active: false };
    let openedRegisterPage = false;
    let lastFocusCheck = 0;

    const dlg = el("dialog", {
      id: "auth-gate-dialog",
      class: "modal modal-auth-gate",
      closedby: "any",
      "aria-labelledby": "auth-gate-title",
    });

    const stopTimers = () => {
      if (pollTimer) { clearInterval(pollTimer); pollTimer = null; }
      if (tickTimer) { clearInterval(tickTimer); tickTimer = null; }
    };

    const markWelcomeSeen = () => {
      if (isWelcome && !authState.authOnboarded) {
        authState.authOnboarded = true;
        api("PATCH", "/api/settings", { authOnboarded: true }, { skipAuthGate: true }).catch(() => {});
      }
    };

    const cleanupAndResolve = (ok) => {
      if (settled) return;
      settled = true;
      stopTimers();
      unsubSSE();
      window.removeEventListener("focus", onWindowFocus);
      document.removeEventListener("visibilitychange", onWindowFocus);
      markWelcomeSeen();
      try { closeDialogModal(dlg, ok ? "ok" : "cancel"); } catch {}
      dlg.remove();
      activeAuthModalPromise = null;
      resolve(Boolean(ok));
    };

    const liveStage = el("div", { class: "auth-gate-stage" });

    let expiryEl = null;
    let liveHintEl = null;

    const updateCountdowns = () => {
      if (!currentSt || currentSt.status !== "pending") return;
      if (expiryEl) {
        if (currentSt.expiresAt) {
          const rem = Math.max(0, (Date.parse(currentSt.expiresAt) - Date.now()) / 1000);
          expiryEl.textContent = rem > 0 ? `有效 ${formatMMSS(rem)}` : "即将过期";
        } else {
          expiryEl.textContent = "";
        }
      }
      if (liveHintEl) {
        if (currentSt.checking) {
          liveHintEl.textContent = "正在向官网核对授权结果…";
        } else if (currentSt.nextCheckAt) {
          const nextSec = Math.max(0, Math.ceil((Date.parse(currentSt.nextCheckAt) - Date.now()) / 1000));
          liveHintEl.textContent = nextSec > 0
            ? `请在浏览器页面点击「批准授权」（若尚无账号可在同一页面先免费注册），${nextSec} 秒后自动连接…`
            : "正在等待浏览器授权确认…";
        } else {
          liveHintEl.textContent = "已在浏览器打开授权页，点击「批准授权」后将自动连接客户端…";
        }
      }
    };

    const completeSuccess = async (userObj) => {
      stopTimers();
      setAuthState({ loggedIn: true });
      invalidateApiCache();
      renderStage({ status: "ok", user: userObj });
      try {
        await authRuntimeHooks.onAuthChanged?.();
      } catch {}
      const delay = window.matchMedia?.("(prefers-reduced-motion: reduce)")?.matches ? 80 : 320;
      setTimeout(() => {
        const who = userObj?.displayName || userObj?.username || "";
        toast(who ? `登录成功，欢迎 ${who}` : "账号授权成功");
        cleanupAndResolve(true);
      }, delay);
    };

    const triggerCheckNow = (manual = false) => {
      if (!currentSt?.active && currentSt?.status !== "pending") return;
      const now = Date.now();
      if (!manual && now - lastFocusCheck < 900) return;
      lastFocusCheck = now;
      api("GET", "/api/account/login?check=1", undefined, { skipAuthGate: true })
        .then((st) => {
          if (settled || !st) return;
          applyState(st);
        })
        .catch(() => {});
    };

    const startDeviceFlow = async () => {
      stopTimers();
      renderStage({ status: "starting", active: true });
      try {
        const st = await api("POST", "/api/account/login", {}, { skipAuthGate: true });
        if (!settled) applyState(st);
      } catch (err) {
        if (!settled) {
          renderStage({ status: "error", error: err?.message || "无法连接手绘风官网，请检查网络或代理设置" });
        }
      }
    };

    const applyState = (st) => {
      if (!st || settled) return;
      currentSt = st;
      if (st.status === "ok" || (st.loggedIn && st.status !== "syncing")) {
        void completeSuccess(st.user);
        return;
      }
      if (st.status === "syncing") {
        stopTimers();
        renderStage(st);
        pollTimer = setInterval(async () => {
          if (settled) { stopTimers(); return; }
          const p = await api("GET", "/api/account/login", undefined, { skipAuthGate: true }).catch(() => null);
          if (p?.status === "ok" || (p?.loggedIn && p?.status !== "syncing")) {
            void completeSuccess(p.user);
          }
        }, 600);
        return;
      }
      if (st.status === "pending" || st.active) {
        renderStage(st);
        if (!tickTimer) tickTimer = setInterval(updateCountdowns, 500);
        if (!pollTimer) {
          pollTimer = setInterval(async () => {
            if (settled) { stopTimers(); return; }
            const p = await api("GET", "/api/account/login", undefined, { skipAuthGate: true }).catch(() => null);
            if (p) applyState(p);
          }, 2200);
        }
        return;
      }
      stopTimers();
      renderStage(st);
    };

    const renderStage = (st) => {
      clear(liveStage);
      expiryEl = null;
      liveHintEl = null;

      if (st.status === "starting") {
        liveStage.appendChild(el("div", { class: "login-flow-card", role: "status" },
          el("div", { class: "login-live-row" },
            el("span", { class: "login-spinner", style: { color: "var(--accent)" }, "aria-hidden": "true" }),
            el("span", null, "正在获取安全设备授权码并打开浏览器…")
          )
        ));
        return;
      }

      if (st.status === "syncing" || st.status === "ok") {
        const who = st.user?.displayName || st.user?.username || "";
        liveStage.appendChild(el("div", { class: "login-flow-card", role: "status" },
          el("div", { class: "login-success-banner" },
            el("span", { class: "login-success-check", "aria-hidden": "true" }, "✓"),
            el("div", { class: "col", style: { gap: "2px" } },
              el("strong", null, who ? `连接成功，欢迎回来 ${who}！` : "账号授权已通过！"),
              el("span", { class: "muted" }, featureName ? `正在自动继续「${featureName}」…` : "正在同步免费生图额度与个人资产…")
            )
          )
        ));
        return;
      }

      if (st.status === "pending") {
        expiryEl = el("span", { class: "muted mono", style: { fontSize: "12px" } }, "");
        liveHintEl = el("span", null, "");
        const card = el("div", { class: "login-flow-card", role: "status", "aria-live": "polite" },
          el("div", { class: "login-code-strip" },
            el("div", { class: "col", style: { gap: "2px" } },
              el("span", { class: "muted", style: { fontSize: "12px" } }, "浏览器授权核对码"),
              el("div", { class: "login-code-value mono" }, st.userCode || "----")
            ),
            el("div", { class: "row", style: { gap: "8px" } },
              expiryEl,
              st.userCode ? el("button", {
                type: "button",
                class: "btn btn-sm",
                onClick: async () => {
                  const ok = await copyText(st.userCode);
                  toast(ok ? "已复制核对码" : "复制失败");
                },
              }, "复制核对码") : null
            )
          ),
          el("div", { class: "login-live-row" },
            el("span", { class: st.checking ? "login-spinner" : "login-live-dot", "aria-hidden": "true" }),
            liveHintEl
          ),
          el("div", { class: "row", style: { justifyContent: "space-between", flexWrap: "wrap", gap: "8px" } },
            el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
              el("button", {
                type: "button",
                class: "btn btn-sm btn-primary",
                disabled: Boolean(st.checking),
                onClick: () => triggerCheckNow(true),
              }, st.checking ? "检测中…" : "我已在网页批准，立即连接"),
              st.verificationUrl ? el("button", {
                type: "button",
                class: "btn btn-sm",
                onClick: () => api("POST", "/api/open", { url: st.verificationUrl }, { skipAuthGate: true }).catch(() => {}),
              }, "重新打开授权页 ↗") : null,
              el("button", {
                type: "button",
                class: "btn btn-sm",
                onClick: () => api("POST", "/api/open", { url: registerUrl }, { skipAuthGate: true }).catch(() => {}),
              }, "去注册新账号 ↗")
            ),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: async () => {
                stopTimers();
                await api("POST", "/api/account/login/cancel", {}, { skipAuthGate: true }).catch(() => {});
                currentSt = { status: "idle", active: false };
                renderStage(currentSt);
              },
            }, "返回")
          )
        );
        liveStage.appendChild(card);
        updateCountdowns();
        return;
      }

      // Idle or Error state: show clean primary Login + Register CTAs
      if (st.status === "error" && st.error) {
        liveStage.appendChild(el("div", { class: "auth-gate-err", role: "alert" }, st.error));
      }
      if (openedRegisterPage) {
        liveStage.appendChild(el("div", { class: "auth-gate-reg-banner" },
          el("strong", null, "已在浏览器打开手绘风免费注册页"),
          el("span", { class: "muted" }, "完成邮箱注册并登录后，点击下方「一键登录并连接客户端」即可自动绑定账号。")
        ));
      }

      const primaryLoginBtn = el("button", {
        type: "button",
        class: "btn btn-primary auth-gate-primary-btn",
        dataset: { role: "auth-gate-login" },
        onClick: () => startDeviceFlow(),
      }, openedRegisterPage ? "🚀 我已完成注册，一键连接客户端" : "🚀 一键登录手绘风账号");

      const registerBtn = el("button", {
        type: "button",
        class: "btn auth-gate-register-btn",
        dataset: { role: "auth-gate-register" },
        onClick: async () => {
          openedRegisterPage = true;
          await api("POST", "/api/open", { url: registerUrl }, { skipAuthGate: true }).catch(() => {});
          renderStage({ status: "idle" });
        },
      }, "✨ 免费注册新账号 ↗");

      liveStage.appendChild(el("div", { class: "auth-gate-cta-row" }, primaryLoginBtn, registerBtn));
    };

    renderStage(currentSt);

    const onWindowFocus = () => {
      if (document.visibilityState === "hidden") return;
      triggerCheckNow(false);
    };
    window.addEventListener("focus", onWindowFocus);
    document.addEventListener("visibilitychange", onWindowFocus);

    const unsubSSE = onEvent((msg) => {
      if (settled || !msg) return;
      if (msg.type === "account" && msg.data) {
        applyState(msg.data);
      }
    });

    // Resume any already-active device login started earlier in this session
    api("GET", "/api/account/login", undefined, { skipAuthGate: true })
      .then((st) => {
        if (!settled && st && (st.active || st.status === "pending" || st.status === "syncing")) {
          applyState(st);
        }
      })
      .catch(() => {});

    const titleText = isWelcome
      ? "欢迎使用手绘风 · 免费注册或登录账号"
      : `登录手绘风账号以继续「${featureName || "当前操作"}」`;
    const subText = isWelcome
      ? "连接账号即可领取新用户免费生图体验额度、每日签到积分，并解锁云端配方与社区画风同步。"
      : "通过系统浏览器一键安全授权（客户端不收集密码）；授权完成后将自动继续你刚才的操作。";

    const byokBtn = allowByok
      ? el("button", {
          type: "button",
          class: "btn btn-ghost btn-sm",
          dataset: { role: "auth-gate-byok" },
          onClick: () => {
            cleanupAndResolve(false);
            if (typeof onSwitchByok === "function") {
              onSwitchByok();
            } else {
              authRuntimeHooks.onNavigate?.("settings", { tab: "settings-models" });
            }
          },
        }, "⚙ 我有 API Key，去配置第三方接口")
      : null;

    const skipBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      dataset: { role: "auth-gate-cancel" },
      onClick: async () => {
        if (currentSt?.active || currentSt?.status === "pending") {
          await api("POST", "/api/account/login/cancel", {}, { skipAuthGate: true }).catch(() => {});
        }
        cleanupAndResolve(false);
      },
    }, isWelcome ? "先离线逛逛画廊，稍后登录" : "暂不登录");

    const closeIconBtn = el("button", {
      type: "button",
      class: "icon-btn",
      "aria-label": "关闭",
      onClick: () => skipBtn.click(),
    }, "✕");

    dlg.addEventListener("cancel", (ev) => {
      ev.preventDefault();
      skipBtn.click();
    });

    const content = el("div", { class: "modal-inner auth-gate-inner" },
      el("div", { class: "modal-head" },
        el("h2", { id: "auth-gate-title", class: "modal-title" }, titleText),
        closeIconBtn
      ),
      el("div", { class: "modal-body col", style: { gap: "14px" } },
        el("p", { class: "muted", style: { margin: 0, lineHeight: "1.6" } }, subText),
        el("div", { class: "auth-gate-perks" },
          el("div", { class: "auth-gate-perk" },
            el("span", { class: "auth-gate-perk-ico", "aria-hidden": "true" }, "🎁"),
            el("div", { class: "col", style: { gap: "1px" } },
              el("strong", null, "注册即享免费额度"),
              el("span", { class: "muted" }, "每日签到领社区积分，免费体验手绘生图")
            )
          ),
          el("div", { class: "auth-gate-perk" },
            el("span", { class: "auth-gate-perk-ico", "aria-hidden": "true" }, "🎨"),
            el("div", { class: "col", style: { gap: "1px" } },
              el("strong", null, "370+ 画风与云同步"),
              el("span", { class: "muted" }, "多端同步自建画风、生图配方与灵感收藏")
            )
          ),
          el("div", { class: "auth-gate-perk" },
            el("span", { class: "auth-gate-perk-ico", "aria-hidden": "true" }, "🔒"),
            el("div", { class: "col", style: { gap: "1px" } },
              el("strong", null, "作品默认存本机"),
              el("span", { class: "muted" }, "设备码无密授权，生成的原图留在你电脑里")
            )
          )
        ),
        liveStage
      ),
      el("div", { class: "modal-foot auth-gate-foot" },
        el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap" } }, byokBtn),
        el("div", { class: "row", style: { gap: "8px", marginLeft: "auto" } }, skipBtn)
      )
    );

    dlg.appendChild(content);
    document.body.appendChild(dlg);
    openDialogModal(dlg);
    requestAnimationFrame(() => {
      dlg.querySelector('[data-role="auth-gate-login"]')?.focus();
    });
  });

  return activeAuthModalPromise;
}
