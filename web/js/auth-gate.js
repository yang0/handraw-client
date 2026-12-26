import { api, clear, closeDialogModal, copyText, el, inkFeedback, invalidateApiCache, onEvent, openDialogModal, toast } from "./api.js";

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
  if (m === "POST" && /^\/api\/site\/activities\/[^/]+\/submit$/.test(p)) {
    return { kind: "prompt", featureName: "向社区活动帖一键投稿" };
  }
  if (p === "/api/site/collections") {
    return { kind: "prompt", featureName: "查看网站云端收藏" };
  }
  if (p === "/api/site/history" || p.startsWith("/api/site/history/")) {
    return { kind: "prompt", featureName: "同步或管理网站生图历史" };
  }
  if (m === "POST" && p === "/api/viral/cloud/query") {
    return { kind: "prompt", featureName: "查询云端爆款数据", allowByok: false };
  }
  if (m === "POST" && p === "/api/viral/cloud/sync") {
    return { kind: "prompt", featureName: "云端同步对标账号动态", allowByok: false };
  }
  if (m === "POST" && p === "/api/viral/cloud/accounts") {
    return { kind: "prompt", featureName: "绑定云端对标账号", allowByok: false };
  }
  if (m === "POST" && p === "/api/viral/cloud/post-detail" && !b.quoteOnly) {
    return { kind: "prompt", featureName: "获取云端作品详情", allowByok: false };
  }
  if (m === "POST" && p === "/api/viral/cloud/quote" && Boolean(opts?.interactive)) {
    return { kind: "prompt", featureName: "查询云端爆款报价", allowByok: false };
  }
  if (
    m === "POST" &&
    (/^\/api\/viral\/[^/]+\/transcript\/extract$/.test(p) || p === "/api/topic-editors/samples/extract-transcript") &&
    (Boolean(b.forceAsr) || String(b.provider || "").trim().toLowerCase() === "site")
  ) {
    return { kind: "prompt", featureName: "云端语音转写提取字幕", allowByok: true };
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
  const checkTextAiRoute = (label, scene = "", hasLocalFallback = false) => {
    const effRef = resolveEffectiveTextRef(b.modelRef || b.textModelRef, scene);
    if (effRef.startsWith("site:")) {
      return { kind: "prompt", featureName: label, allowByok: true };
    }
    if (!effRef && !hasLocalFallback && !authState.hasTextProviderOrHarness) {
      return { kind: "prompt", featureName: label, allowByok: true };
    }
    return null;
  };

  const aiSceneByPath = {
    "/api/studio/chat-plan": { scene: "studioPlan", label: "AI 画面规划", hasLocalFallback: true },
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
    "/api/canvas/sheet/ai-filenames": { scene: "canvas", label: "AI 智能生成表格文件名", hasLocalFallback: false },
    "/api/host/models/chat": { scene: "", label: "官方智能 AI 服务", hasLocalFallback: false },
    "/api/topic-editors/auto-bootstrap": { scene: "", label: "AI 一键创建选题主编", hasLocalFallback: false },
    "/api/writers/ai-bootstrap": { scene: "", label: "AI 一键创建专栏写手", hasLocalFallback: false },
    "/api/viral/ai-organize": { scene: "", label: "AI 智能整理爆款库", hasLocalFallback: false },
    "/api/viral/synthesize": { scene: "", label: "AI 爆款综合提炼", hasLocalFallback: false },
    "/api/viral/translate": { scene: "", label: "AI 翻译爆款内容", hasLocalFallback: false },
    "/api/viral/radar/accounts/ai-group": { scene: "", label: "AI 智能分组对标账号", hasLocalFallback: false },
    "/api/remix/plan": { scene: "studioPlan", label: "AI 灵感复刻识图规划", hasLocalFallback: false },
    "/api/remix/refine": { scene: "studioPlan", label: "AI 精修灵感复刻方案", hasLocalFallback: false },
    "/api/works/ai-organize/plan": { scene: "", label: "AI 智能整理作品集", hasLocalFallback: false },
    "/api/agent/run": { scene: "", label: "AI 智能助手对话", hasLocalFallback: false },
  };
  if (m === "POST" && Object.prototype.hasOwnProperty.call(aiSceneByPath, p)) {
    const meta = aiSceneByPath[p];
    return checkTextAiRoute(meta.label, meta.scene, meta.hasLocalFallback);
  }
  if (m === "POST") {
    if (/^\/api\/topic-editors\/[^/]+\/(?:compile|audition|ai-tune|ai-benchmarks|decide|fix-light)$/.test(p)) {
      return checkTextAiRoute("AI 选题主编蒸馏与试炼");
    }
    if (/^\/api\/topic-editors\/[^/]+\/samples\/ai-recommend$/.test(p)) {
      return checkTextAiRoute("AI 推荐代表样稿");
    }
    if (/^\/api\/topic-editors\/[^/]+\/samples\/batch-import$/.test(p) && !b.skipAi) {
      return checkTextAiRoute("AI 批量拆解样稿基因");
    }
    if (/^\/api\/topic-editors\/[^/]+\/samples$/.test(p) && !b.skipAi) {
      return checkTextAiRoute("AI 拆解样稿爆款基因");
    }
    if (/^\/api\/writers\/[^/]+\/(?:compile|audition|calibrate|ai-benchmarks)$/.test(p)) {
      return checkTextAiRoute("AI 专栏写手蒸馏与试炼");
    }
    if (/^\/api\/writers\/[^/]+\/samples/.test(p) && Boolean(b.autoCompile)) {
      return checkTextAiRoute("AI 蒸馏专栏写手样稿");
    }
    if (/^\/api\/viral\/[^/]+\/analyze$/.test(p)) {
      return checkTextAiRoute("AI 深度拆解爆款");
    }
    if (/^\/api\/viral\/[^/]+\/transcript\/polish$/.test(p)) {
      return checkTextAiRoute("AI 润色整理口播稿");
    }
    if (/^\/api\/asset-kits\/architect(?:\/|$)/.test(p)) {
      return checkTextAiRoute("AI 资产架构师");
    }
    if (/^\/api\/asset-kits\/ai-assist(?:\/|$)/.test(p)) {
      return checkTextAiRoute("AI 资产设计助手");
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
    const registerUrl = `${siteBase}/?view=auth&tab=register`;
    const forgotUrl = `${siteBase}/?view=recovery`;

    let settled = false;
    let pollTimer = null;
    let tickTimer = null;
    let currentSt = { status: "idle", active: false };
    let openedRegisterPage = false;
    let openedForgotPage = false;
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
                  if (ok) inkFeedback("已复制核对码", { icon: "copy" });
                  else toast("复制失败");
                },
              }, "复制核对码") : null
            )
          ),
          el("div", { class: "login-live-row" },
            el("span", { class: st.checking ? "login-spinner" : "login-live-dot", "aria-hidden": "true" }),
            liveHintEl
          ),
          el("div", { class: "row", style: { justifyContent: "space-between", flexWrap: "wrap", gap: "8px", alignItems: "center" } },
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
              }, "重新打开授权页 ↗") : null
            ),
            el("button", {
              type: "button",
              class: "btn btn-sm btn-ghost",
              onClick: async () => {
                stopTimers();
                await api("POST", "/api/account/login/cancel", {}, { skipAuthGate: true }).catch(() => {});
                currentSt = { status: "idle", active: false };
                renderStage(currentSt);
              },
            }, "返回")
          ),
          el("div", { class: "auth-gate-aux-links", style: { paddingTop: "2px" } },
            el("button", {
              type: "button",
              class: "auth-gate-link",
              onClick: () => api("POST", "/api/open", { url: registerUrl }, { skipAuthGate: true }).catch(() => {}),
            }, "还没有账号？去免费注册 ↗"),
            el("span", { class: "auth-gate-sep", "aria-hidden": "true" }, "·"),
            el("button", {
              type: "button",
              class: "auth-gate-link",
              onClick: () => api("POST", "/api/open", { url: forgotUrl }, { skipAuthGate: true }).catch(() => {}),
            }, "忘记密码 ↗")
          )
        );
        liveStage.appendChild(card);
        updateCountdowns();
        return;
      }

      // Idle or Error state: clean Login + Register + Forgot Password CTAs (#416)
      if (st.status === "error" && st.error) {
        liveStage.appendChild(el("div", { class: "auth-gate-err", role: "alert" }, st.error));
      }
      if (openedRegisterPage) {
        liveStage.appendChild(el("div", { class: "auth-gate-reg-banner" },
          el("strong", null, "已在浏览器打开手绘风免费注册页"),
          el("span", { class: "muted" }, "完成注册并登录后，点击下方「我已注册完成，一键连接客户端」即可自动绑定账号。")
        ));
      } else if (openedForgotPage) {
        liveStage.appendChild(el("div", { class: "auth-gate-reg-banner" },
          el("strong", null, "已在浏览器打开密码找回与重设页"),
          el("span", { class: "muted" }, "通过邮箱重设密码并登录后，点击下方「一键登录手绘风账号」即可自动连接客户端。")
        ));
      }

      const primaryLoginBtn = el("button", {
        type: "button",
        class: "btn btn-primary auth-gate-primary-btn",
        dataset: { role: "auth-gate-login" },
        onClick: () => startDeviceFlow(),
      },
        el("span", null, openedRegisterPage
          ? "我已注册完成，一键连接客户端"
          : (openedForgotPage ? "已重设密码，一键登录手绘风" : "一键登录手绘风账号")),
        el("span", { class: "auth-gate-btn-arrow", "aria-hidden": "true" }, "→")
      );

      const registerBtn = el("button", {
        type: "button",
        class: "btn auth-gate-register-btn",
        dataset: { role: "auth-gate-register" },
        onClick: async () => {
          openedForgotPage = false;
          openedRegisterPage = true;
          await api("POST", "/api/open", { url: registerUrl }, { skipAuthGate: true }).catch(() => {});
          renderStage({ status: "idle" });
        },
      }, "免费注册新账号 ↗");

      const forgotBtn = el("button", {
        type: "button",
        class: "auth-gate-link",
        dataset: { role: "auth-gate-forgot" },
        onClick: async () => {
          openedRegisterPage = false;
          openedForgotPage = true;
          await api("POST", "/api/open", { url: forgotUrl }, { skipAuthGate: true }).catch(() => {});
          renderStage({ status: "idle" });
        },
      }, "忘记密码？找回 / 重设 ↗");

      const byokLink = allowByok
        ? el("button", {
            type: "button",
            class: "auth-gate-link",
            dataset: { role: "auth-gate-byok" },
            onClick: () => {
              cleanupAndResolve(false);
              if (typeof onSwitchByok === "function") {
                onSwitchByok();
              } else {
                authRuntimeHooks.onNavigate?.("settings", { tab: "settings-models" });
              }
            },
          }, "配置第三方 API Key")
        : null;

      liveStage.appendChild(el("div", { class: "auth-gate-cta-stack" },
        primaryLoginBtn,
        registerBtn,
        el("div", { class: "auth-gate-aux-links" },
          forgotBtn,
          byokLink ? el("span", { class: "auth-gate-sep", "aria-hidden": "true" }, "·") : null,
          byokLink
        )
      ));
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

    const eyebrowText = isWelcome ? "✦ 欢迎来到手绘风" : "✦ 需要登录账号";
    const titleText = isWelcome
      ? "登录手绘风，开启今日创作"
      : `登录以继续「${featureName || "当前操作"}」`;
    const subText = isWelcome
      ? "注册即赠新人免费生图额度与每日签到积分；通过浏览器无密安全授权，作品原图默认保存在本机。"
      : "通过系统浏览器一键安全授权（客户端不收集密码）；授权完成后自动继续你刚才的操作。";

    const skipBtn = el("button", {
      type: "button",
      class: "auth-gate-skip-btn",
      dataset: { role: "auth-gate-cancel" },
      onClick: async () => {
        if (currentSt?.active || currentSt?.status === "pending") {
          await api("POST", "/api/account/login/cancel", {}, { skipAuthGate: true }).catch(() => {});
        }
        cleanupAndResolve(false);
      },
    }, isWelcome ? "暂不登录，先逛逛画廊 →" : "暂不登录");

    const closeIconBtn = el("button", {
      type: "button",
      class: "icon-btn auth-gate-close",
      "aria-label": "关闭",
      onClick: () => skipBtn.click(),
    }, "✕");

    dlg.addEventListener("cancel", (ev) => {
      ev.preventDefault();
      skipBtn.click();
    });

    dlg.addEventListener("close", () => {
      if (!settled && (currentSt?.active || currentSt?.status === "pending")) {
        api("POST", "/api/account/login/cancel", {}, { skipAuthGate: true }).catch(() => {});
      }
      cleanupAndResolve(false);
    });

    const visualPane = el("aside", { class: "auth-gate-visual", "aria-hidden": "true" },
      el("img", {
        class: "auth-gate-hero-img",
        src: "./img/welcome-hero.webp",
        alt: "",
        decoding: "async",
      }),
      el("div", { class: "auth-gate-brand" },
        el("img", { class: "auth-gate-brand-logo", src: "./img/logo-sm.svg", alt: "" }),
        el("span", null, "手绘风 · 创作工作台")
      ),
      el("div", { class: "auth-gate-visual-caption" },
        el("p", { class: "auth-gate-visual-quote" }, "落笔成画，把灵感装进手绘世界"),
        el("div", { class: "auth-gate-visual-tags" },
          el("span", null, "370+ 手绘画风"),
          el("span", null, "图文 & 漫剧画布"),
          el("span", null, "本地原图留存")
        )
      )
    );

    const mainPane = el("div", { class: "auth-gate-main" },
      closeIconBtn,
      el("div", { class: "auth-gate-main-body" },
        el("div", { class: "auth-gate-head" },
          el("span", { class: "auth-gate-eyebrow" }, eyebrowText),
          el("h2", { id: "auth-gate-title", class: "auth-gate-title" }, titleText),
          el("p", { class: "auth-gate-sub" }, subText)
        ),
        el("div", { class: "auth-gate-highlights" },
          el("div", { class: "auth-gate-hl" },
            el("span", { class: "auth-gate-hl-dot", "aria-hidden": "true" }, "🎁"),
            el("span", null, "新人免费额度 · 每日签到领积分")
          ),
          el("div", { class: "auth-gate-hl" },
            el("span", { class: "auth-gate-hl-dot", "aria-hidden": "true" }, "🎨"),
            el("span", null, "画风配方与灵感多端云同步")
          ),
          el("div", { class: "auth-gate-hl" },
            el("span", { class: "auth-gate-hl-dot", "aria-hidden": "true" }, "🔒"),
            el("span", null, "浏览器无密授权 · 生成原图留本机")
          )
        ),
        liveStage
      ),
      el("div", { class: "auth-gate-foot" },
        el("span", { class: "auth-gate-trust" }, "手绘风官网安全连接"),
        skipBtn
      )
    );

    const content = el("div", { class: "auth-gate-shell" }, visualPane, mainPane);

    dlg.appendChild(content);
    document.body.appendChild(dlg);
    openDialogModal(dlg);
    requestAnimationFrame(() => {
      dlg.querySelector('[data-role="auth-gate-login"]')?.focus();
    });
  });

  return activeAuthModalPromise;
}
