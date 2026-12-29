import { api, bindLocalImgFallback, clear, connectEvents, el, inkFeedback, localImg, onEvent, setColorScheme, setToken, toast } from "./api.js";
import { maybeHandleGenerationPermissionError, preflightGeneratePermissions } from "./economy.js";
import { buildGroupedModelSelect } from "./views/create.js";

async function startQuick() {
  const boot = await api("GET", "/api/boot").catch(() => ({}));
  if (boot.token) setToken(boot.token);

  const [settRes, recRes, modRes, stylesRes, layoutsRes] = await Promise.all([
    api("GET", "/api/settings").catch(() => ({ settings: {} })),
    api("GET", "/api/mine/recipes").catch(() => ({ items: [] })),
    api("GET", "/api/models").catch(() => ({ site: [], providers: [] })),
    api("GET", "/api/resources/styles").catch(() => ({ items: [] })),
    api("GET", "/api/resources/layouts").catch(() => ({ items: [] })),
  ]);
  const styles = Array.isArray(stylesRes?.items) ? stylesRes.items : [];
  const layouts = Array.isArray(layoutsRes?.items) ? layoutsRes.items : [];

  if (settRes.settings?.theme) setColorScheme(settRes.settings.theme);

  const recipes = (Array.isArray(recRes.items) && recRes.items.length)
    ? recRes.items
    : [{ id: "default", name: "默认画风", styleIds: ["FA-002"], ratio: "3:4", mode: "graphic-text" }];
  let recipeIdx = 0;
  let activeRunId = "";

  const themeIn = document.getElementById("q-theme");
  const goBtn = document.getElementById("q-go");
  const hideBtn = document.getElementById("q-hide");
  const recBtn = document.getElementById("q-recipe");
  const modelSelEl = document.getElementById("q-model");
  const priceSpan = document.getElementById("q-price");
  const stage = document.getElementById("q-stage");

  const initTheme = new URLSearchParams(location.search).get("theme");
  if (initTheme && themeIn) themeIn.value = initTheme;

  const builtSel = buildGroupedModelSelect(modRes, settRes.settings?.defaultModel || modRes.defaultModel || "site:gpt-image-2.6");
  if (modelSelEl) {
    const initialModel = builtSel.value;
    clear(modelSelEl);
    Array.from(builtSel.children).forEach((child) => modelSelEl.appendChild(child));
    modelSelEl.value = initialModel;
  }

  function updateRecipeBtn() {
    const r = recipes[recipeIdx % recipes.length];
    if (recBtn) recBtn.textContent = `配方：${r.name} (${(r.styleIds || ["FA-002"]).join("+")})`;
  }
  updateRecipeBtn();

  async function refreshQuote() {
    if (!priceSpan || !modelSelEl) return;
    try {
      const q = await api("POST", "/api/quote", { modelRef: modelSelEl.value, resolution: "1k", count: 1 });
      priceSpan.textContent = q.source === "provider" ? "自带接口直出" : (q.freeCount > 0 && q.totalCents === 0 ? "免额" : `¥${((q.totalCents || 0) / 100).toFixed(2)}`);
    } catch {
      priceSpan.textContent = "";
    }
  }
  modelSelEl?.addEventListener("change", refreshQuote);
  refreshQuote();

  const cycleRecipe = (step = 1) => {
    recipeIdx = (recipeIdx + step + recipes.length) % recipes.length;
    updateRecipeBtn();
  };
  if (recBtn && !recBtn.title) {
    recBtn.title = "点击切换生图配方（快捷键 Ctrl+Tab）";
  }
  recBtn?.addEventListener("click", () => cycleRecipe(1));

  const hideWindow = () => api("POST", "/api/quick/hide").catch(() => {});
  hideBtn?.addEventListener("click", hideWindow);

  window.addEventListener("keydown", (e) => {
    if (e.isComposing || e.keyCode === 229) return;
    if (e.key === "Escape") {
      e.preventDefault();
      hideWindow();
    } else if (e.key === "Tab" && e.ctrlKey && !e.altKey && !e.metaKey) {
      e.preventDefault();
      cycleRecipe(e.shiftKey ? -1 : 1);
    }
  });

  async function submit(confirmed = false) {
    const theme = (themeIn?.value || "").trim();
    if (!theme) {
      themeIn?.focus();
      return;
    }
    const r = recipes[recipeIdx % recipes.length];
    const effModelRef = modelSelEl?.value || "";
    const genInput = {
      style: r.styleIds?.[0] || "FA-002",
      style2: r.styleIds?.[1] || "",
      layout: r.layoutId || "",
      color: r.colors?.[0] || "",
      tone: r.tones?.[0] || "",
      ratio: r.ratio || "3:4",
      mode: r.mode || "graphic-text",
      theme,
    };
    if (preflightGeneratePermissions({
      model: effModelRef,
      modelRef: effModelRef,
      items: [genInput],
      styles,
      layouts,
      stacked: true,
      actionLabel: "快速生成",
      onUnlocked: () => { void submit(confirmed); },
    })) {
      return;
    }
    goBtn.disabled = true;
    try {
      const res = await api("POST", "/api/generate", {
        mode: "quick",
        title: theme.slice(0, 28),
        modelRef: effModelRef,
        resolution: "1k",
        count: 1,
        confirmed,
        input: genInput,
        recipe: r,
      });
      if (res.needConfirm) {
        stage.classList.remove("hidden");
        clear(stage);
        stage.appendChild(el("span", { class: "muted" }, `预计费用 ¥${((res.totalCents || 0) / 100).toFixed(2)}，确认生图？`));
        stage.appendChild(el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => submit(true) }, "确认生成"));
        return;
      }
      activeRunId = res.run?.id || "";
      renderStage(res.run, res.images || []);
    } catch (e) {
      if (maybeHandleGenerationPermissionError(e, {
        stacked: true,
        styles,
        layouts,
        resolution: "1k",
        actionLabel: "重新生成",
        onRetry: () => { void submit(confirmed); },
      })) {
        return;
      }
      stage.classList.remove("hidden");
      clear(stage);
      stage.appendChild(el("span", { class: "badge badge-err" }, e.message));
    } finally {
      goBtn.disabled = false;
    }
  }

  function renderStage(run, images) {
    if (!stage) return;
    stage.classList.remove("hidden");
    clear(stage);
    const im = images[0];
    if (!im || im.status === "queued" || im.status === "running") {
      stage.appendChild(el("span", { class: "dot-pulse" }));
      stage.appendChild(el("span", null, "正在快速绘制，请稍候…"));
      stage.appendChild(el("button", { type: "button", class: "btn btn-sm", style: { marginLeft: "auto" }, onClick: () => api("POST", "/api/window/main") }, "切到主窗口"));
      return;
    }
    if (im.status !== "done") {
      stage.appendChild(el("span", { class: "badge badge-err" }, im.error || "生成失败"));
      return;
    }
    stage.appendChild(bindLocalImgFallback(
      el("img", { src: localImg(im.thumb || im.path), alt: run?.title || "", style: { width: "76px", height: "76px", objectFit: "cover", borderRadius: "8px" } }),
      { fallbackSrc: im.thumb && im.path && im.thumb !== im.path ? localImg(im.path) : "", compact: true }
    ));
    stage.appendChild(el("div", { class: "col", style: { flex: "1" } },
      el("strong", null, run?.title || "已完成"),
      el("div", { class: "row" },
        el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => api("POST", `/api/images/${encodeURIComponent(im.id)}/copy`).then(() => inkFeedback("已复制图片", { icon: "copy" })) }, "📋 复制图片"),
        el("button", { type: "button", class: "btn btn-sm", onClick: () => api("POST", `/api/works/${encodeURIComponent(run.id)}/reveal`) }, "📂 目录"),
        el("button", { type: "button", class: "btn btn-sm", onClick: () => api("POST", "/api/window/main") }, "在主窗口打开")
      )
    ));
  }

  themeIn?.addEventListener("keydown", (e) => {
    if (e.isComposing || e.keyCode === 229) return;
    if (e.key === "Enter") {
      e.preventDefault();
      submit(false);
    }
  });
  goBtn?.addEventListener("click", () => submit(false));

  onEvent(async (msg) => {
    const rid = msg.data?.runId || msg.data?.id;
    if ((msg.type === "job" || msg.type === "run") && activeRunId && rid === activeRunId) {
      const d = await api("GET", `/api/works/${encodeURIComponent(activeRunId)}`).catch(() => null);
      if (d?.run) renderStage(d.run, d.run.images || []);
    }
  });
  connectEvents();
}

startQuick();
