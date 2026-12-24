import { api, clear, cloneData, closeModal, el, inkFeedback, localImg, onEvent, showModal, toast } from "../api.js";
import { preflightGeneratePermissions } from "../economy.js";
import { openMediaLightbox } from "../lightbox.js";
import { createTextModelPicker } from "../skills-ui.js";
import { openReferencePickerModal } from "./ref-picker.js";
import { openResourceDialog, readModelPref, resourceId, resourceName, resourceThumbUrl, writeModelPref } from "./studio-controls.js";

export const ASSET_STARTER_CARDS = [
  { icon: "💑", title: "情侣/双人日常 IP", desc: "2位独立主角 + 1个家居场景 + 文案模板", prompt: "我想做一个新婚情侣日常小红书漫画 IP，女生温柔有点小俏皮，男生微社恐但很宠妻，配一个温暖的出租屋客厅和 2 条吐槽开场文案模板" },
  { icon: "☕", title: "干货博主 IP", desc: "人设口吻 + 博主形象 + 专属道具", prompt: "我想做一个手冲咖啡干货博主 IP，风格温暖治愈，需要博主口吻设定、1位店主角色、1个木质手冲吧台空镜场景、1把黄铜手冲壶道具和 2 条文案模板" },
  { icon: "🐱", title: "萌宠/Q版表情包", desc: "高辨识度单主角 + 适合系列连载", prompt: "帮我设计一只圆滚滚的胖橘猫打工人 IP 主角，系着歪领带拿着咖啡杯，适合做 Q 版表情包和日常条漫" },
  { icon: "⚔️", title: "原创漫剧世界观", desc: "核心角色 + 关键信物 + 标志场景", prompt: "我想做一个架空古风悬疑漫剧，需要一位清冷聪慧的女主和一位表面散漫实则深沉的男主，配一件关键玉佩信物和一处雨夜客栈场景" },
  { icon: "👗", title: "给角色加新造型", desc: "保留五官骨相，派生换装/新画风", prompt: "给当前库里的主角增加一套冬季驼色大衣造型，再来一套 Q 版表情包造型" },
  { icon: "🖼️", title: "丢一张图反推建档", desc: "从作品库挑图或 Ctrl+V 直接粘贴", action: "pick_image" },
];

const CHAR_VIEW_OPTS = [
  { key: "three_view", label: "三视图 16:9", layout: "IP-002", ratio: "16:9", hint: "" },
  { key: "four_view", label: "四视图 16:9", layout: "IP-002", ratio: "16:9", hint: "四视图（正面/左侧/背面/右侧）" },
  { key: "full_body", label: "全身 3:4", layout: "", ratio: "3:4", hint: "单人全身立绘定妆照" },
  { key: "headshot", label: "头像 1:1", layout: "", ratio: "1:1", hint: "单人正面半身头像特写" },
];

const PROMPT_CAT_LABELS = {
  world: "世界观",
  style_note: "画风补充",
  negative: "负向约束",
  storyboard: "分镜模板",
  copy: "文案/口癖",
};

function findStyle(styles, id) {
  const key = String(id || "").trim().toUpperCase();
  if (!key || !Array.isArray(styles)) return null;
  return styles.find((st) => {
    const rid = String(resourceId(st) || "").trim().toUpperCase();
    const cc = String(st?.communityCode || "").trim().toUpperCase();
    return rid === key || (cc && cc === key);
  }) || null;
}

function readFileAsDataURL(file) {
  return new Promise((resolve, reject) => {
    const fr = new FileReader();
    fr.onload = () => resolve(String(fr.result || ""));
    fr.onerror = () => reject(new Error("读取图片失败"));
    fr.readAsDataURL(file);
  });
}

function renderHighlightedVars(text) {
  const wrap = el("div", { class: "aka-card-desc" });
  String(text || "").split(/(\{\{[^}]+\}\})/g).forEach((p) => {
    if (/^\{\{[^}]+\}\}$/.test(p)) wrap.appendChild(el("span", { class: "ak-prompt-var" }, p));
    else if (p) wrap.appendChild(document.createTextNode(p));
  });
  return wrap;
}

export async function openAssetArchitect({
  targetKit = null,
  styles = [],
  ctx = null,
  initialPrompt = "",
  onCommitted = null,
  onProceedCanvas = null,
  onSwitchManual = null,
  onSkip = null,
  skipLabel = "跳过，直接进画布 →",
} = {}) {
  const isAppend = Boolean(targetKit && !targetKit.isDefaultInbox);
  const [modRes, createMod] = await Promise.all([
    api("GET", "/api/models").catch(() => ({})),
    import("./create.js").catch(() => ({})),
  ]);
  const savedImgModel = readModelPref("asset_architect", "image") || readModelPref("studio", "image") || "";

  const st = {
    messages: [], // { role, content, images?, quickOptions? }
    pendingImages: [], // dataURL or localPath
    draft: null,
    recommendedStyles: [],
    selectedStyleId: targetKit?.defaultStyleId || "",
    includePersona: true,
    busy: false,
    committing: false,
    committedKitId: isAppend ? targetKit.id : "",
    committedKit: null,
    editingIds: new Set(),
    modelRef: modRes?.sceneModels?.canvas || modRes?.defaultTextModel || "",
    imageModelRef: savedImgModel || modRes?.defaultModel || "",
    // tempId -> { status: "idle"|"queued"|"running"|"done"|"error", kind, item, runId, path, savedItemId, error }
    genState: new Map(),
    pollTimer: null,
    unsubSSE: null,
    checkingStatus: false,
    closed: false,
  };

  async function ensureLocalRefPath(src, label = "ref") {
    const s = String(src || "").trim();
    if (!s) return "";
    if (!s.startsWith("data:")) return s;
    try {
      const up = await api("POST", "/api/mine/upload", { name: `${label}.png`, dataUrl: s });
      return up?.path || "";
    } catch {
      return "";
    }
  }

  function stopPolling() {
    if (st.pollTimer) { clearInterval(st.pollTimer); st.pollTimer = null; }
    if (typeof st.unsubSSE === "function") { st.unsubSSE(); st.unsubSSE = null; }
  }

  function getSelectedVisualItems() {
    if (!st.draft) return [];
    const list = [];
    (st.draft.characters || []).forEach((c) => { if (c.selected !== false) list.push({ kind: "character", item: c }); });
    (st.draft.props || []).forEach((p) => { if (p.selected !== false) list.push({ kind: "prop", item: p }); });
    (st.draft.scenes || []).forEach((s) => { if (s.selected !== false) list.push({ kind: "scene", item: s }); });
    return list;
  }

  function openAllStylesPicker() {
    openResourceDialog({
      title: "画风",
      items: styles,
      selected: st.selectedStyleId,
      onSelect: (id) => {
        st.selectedStyleId = String(id || "").trim();
        if (st.draft) st.draft.defaultStyleId = st.selectedStyleId;
        paint();
      },
      kind: "style",
      createKind: "style",
      allowRandom: true,
      empty: "",
    });
  }

  async function sendMessage(textOverride = null) {
    if (st.busy || st.committing) return;
    const rawText = String(textOverride !== null ? textOverride : inputTa.value).trim();
    const imgs = st.pendingImages.slice(0, 4);
    if (!rawText && !imgs.length) return;

    const userDisplay = rawText || `（附带 ${imgs.length} 张参考图）`;
    st.messages.push({ role: "user", content: userDisplay, images: imgs });
    if (textOverride === null) inputTa.value = "";
    st.pendingImages = [];
    st.busy = true;
    paint();
    scrollChatBottom();

    try {
      const apiMsgs = st.messages.map((m) => ({ role: m.role, content: m.content }));
      if (st.draft && st.selectedStyleId) st.draft.defaultStyleId = st.selectedStyleId;
      const res = await api("POST", "/api/asset-kits/architect", {
        messages: apiMsgs,
        images: imgs,
        targetKitId: isAppend ? targetKit.id : "",
        currentDraft: st.draft || null,
        modelRef: st.modelRef || "",
      });
      st.messages.push({
        role: "assistant",
        content: res?.reply || "已更新蓝图，请在右侧查看。",
        quickOptions: Array.isArray(res?.quickOptions) ? res.quickOptions : [],
      });
      if (res?.draft) {
        // Preserve any user-attached refImage on existing tempIds, and bind newly attached chat images to new visual items.
        const prevRefById = new Map();
        if (st.draft) {
          for (const arr of [st.draft.characters, st.draft.props, st.draft.scenes]) {
            (arr || []).forEach((it) => { if (it?.tempId && it?.refImage) prevRefById.set(it.tempId, it.refImage); });
          }
        }
        let imgBindCursor = 0;
        for (const arr of [res.draft.characters, res.draft.props, res.draft.scenes]) {
          (arr || []).forEach((it) => {
            if (!it) return;
            if (prevRefById.has(it.tempId)) {
              it.refImage = prevRefById.get(it.tempId);
            } else if (imgs.length > 0 && !it.refImage && imgBindCursor < imgs.length) {
              it.refImage = imgs[imgBindCursor++];
            } else if (imgs.length === 1 && !it.refImage && (res.draft.characters?.length || 0) === 1 && arr === res.draft.characters) {
              it.refImage = imgs[0];
            }
          });
        }
        st.draft = res.draft;
        if (res.draft.defaultStyleId && (!st.selectedStyleId || !isAppend)) {
          st.selectedStyleId = res.draft.defaultStyleId;
        }
        if (res.draft.persona && st.includePersona === undefined) st.includePersona = true;
      }
      if (Array.isArray(res?.recommendedStyles) && res.recommendedStyles.length) {
        st.recommendedStyles = res.recommendedStyles;
        if (!st.selectedStyleId) {
          st.selectedStyleId = res.recommendedStyles[0].id || "";
          if (st.draft) st.draft.defaultStyleId = st.selectedStyleId;
        }
      }
      if (res?.degraded) {
        toast("AI 暂不可用，已生成起步草案供你直接编辑", { type: "warn" });
      }
    } catch (e) {
      st.messages.push({
        role: "assistant",
        content: `抱歉，刚才遇到一点问题：${e?.message || "请求失败"}。你可以点击重试或换一句话说说。`,
        quickOptions: ["重试上一步"],
      });
    } finally {
      st.busy = false;
      paint();
      scrollChatBottom();
    }
  }

  async function saveDraftMetadataFirst() {
    const draft = st.draft;
    if (!draft) throw new Error("当前没有可保存的蓝图");
    let kitId = st.committedKitId;
    const styleId = st.selectedStyleId || draft.defaultStyleId || "";
    if (!kitId) {
      const created = await api("POST", "/api/asset-kits", {
        name: draft.kitName || "未命名资产库",
        summary: draft.summary || "",
        eraSpec: draft.eraSpec || "",
        genre: draft.genre || "",
        defaultStyleId: styleId,
        persona: st.includePersona && draft.persona ? draft.persona : null,
      });
      kitId = created?.kit?.id;
      st.committedKitId = kitId;
      st.committedKit = created?.kit || null;
    }

    // Save selected characters, props, scenes, prompts.
    for (const ch of (draft.characters || [])) {
      if (ch.selected === false) continue;
      const g = st.genState.get(ch.tempId) || {};
      if (g.savedItemId) continue;
      const isDerive = Boolean(ch.targetCharId && isAppend);
      const res = await api("POST", `/api/asset-kits/${encodeURIComponent(kitId)}/items`, {
        kind: "character",
        lookMode: isDerive ? "new_look" : "update",
        lookLabel: ch.lookLabel || "",
        styleId: ch.styleId || styleId,
        character: {
          id: isDerive ? ch.targetCharId : "",
          name: ch.name,
          roleTag: ch.roleTag || "",
          baseFeatures: ch.baseFeatures || "",
          appearance: ch.appearance || "",
          scope: ch.scope || "core",
        },
      });
      st.committedKit = res?.kit || st.committedKit;
      st.genState.set(ch.tempId, { ...g, status: g.status || "idle", savedItemId: res?.itemId || ch.targetCharId || "" });
    }
    for (const pr of (draft.props || [])) {
      if (pr.selected === false) continue;
      const g = st.genState.get(pr.tempId) || {};
      if (g.savedItemId) continue;
      const res = await api("POST", `/api/asset-kits/${encodeURIComponent(kitId)}/items`, {
        kind: "prop",
        styleId,
        prop: { name: pr.name, description: pr.description || "", inscription: pr.inscription || "", styleId },
      });
      st.committedKit = res?.kit || st.committedKit;
      st.genState.set(pr.tempId, { ...g, status: g.status || "idle", savedItemId: res?.itemId || "" });
    }
    for (const sc of (draft.scenes || [])) {
      if (sc.selected === false) continue;
      const g = st.genState.get(sc.tempId) || {};
      if (g.savedItemId) continue;
      const res = await api("POST", `/api/asset-kits/${encodeURIComponent(kitId)}/items`, {
        kind: "scene",
        scene: { name: sc.name, description: sc.description || "" },
      });
      st.committedKit = res?.kit || st.committedKit;
      st.genState.set(sc.tempId, { ...g, status: g.status || "idle", savedItemId: res?.itemId || "" });
    }
    for (const pm of (draft.prompts || [])) {
      if (pm.selected === false) continue;
      const g = st.genState.get(pm.tempId) || {};
      if (g.savedItemId) continue;
      const res = await api("POST", `/api/asset-kits/${encodeURIComponent(kitId)}/items`, {
        kind: "prompt",
        prompt: { category: pm.category || "world", title: pm.title || "", content: pm.content || "" },
      });
      st.committedKit = res?.kit || st.committedKit;
      st.genState.set(pm.tempId, { ...g, status: "done", savedItemId: res?.itemId || "" });
    }
    return kitId;
  }

  async function submitOneVisualItem(kitId, { kind, item }) {
    const g = st.genState.get(item.tempId) || {};
    const styleId = (kind === "character" && item.styleId) ? item.styleId : (st.selectedStyleId || st.draft?.defaultStyleId || "");
    let layout = "";
    let ratio = kind === "prop" ? (item.ratio || "1:1") : (kind === "scene" ? (item.ratio || "16:9") : "16:9");
    let desc = kind === "character" ? (item.appearance || "") : (item.description || "");
    let baseRefPath = "";
    if (item.refImage) {
      baseRefPath = await ensureLocalRefPath(item.refImage, item.name || kind);
    }
    if (kind === "character") {
      const vOpt = CHAR_VIEW_OPTS.find((v) => v.key === (item.portraitView || "three_view")) || CHAR_VIEW_OPTS[0];
      layout = vOpt.layout;
      ratio = vOpt.ratio;
      if (vOpt.hint && desc && !desc.includes(vOpt.hint)) desc = `${desc}；${vOpt.hint}`;
      if (!baseRefPath && item.targetCharId && targetKit?.characters) {
        const orig = targetKit.characters.find((c) => c.id === item.targetCharId);
        baseRefPath = orig?.looks?.[0]?.refSpecs?.[0]?.path || orig?.refSpecs?.[0]?.path || "";
      }
    }
    // Clear stale runId so the watcher never reads an older finished run on redraw (#655).
    st.genState.set(item.tempId, { ...g, kind, item, status: "running", runId: "", error: "" });
    paint();
    try {
      const res = await api("POST", "/api/canvas/novel/asset-image", {
        kind,
        id: g.savedItemId || item.tempId,
        name: item.name,
        roleTag: item.roleTag || "",
        baseFeatures: item.baseFeatures || "",
        baseRefPath,
        lockBaseRef: Boolean(baseRefPath),
        inscription: item.inscription || "",
        description: desc || item.name,
        eraSpec: st.draft?.eraSpec || targetKit?.eraSpec || "",
        worldSummary: st.draft?.summary || targetKit?.summary || "",
        style: styleId,
        layout,
        ratio,
        modelRef: st.imageModelRef || "",
        wait: false,
      });
      if (res?.path) {
        await persistFinishedImage(kitId, kind, item, res.path);
      } else if (res?.runId) {
        st.genState.set(item.tempId, { ...st.genState.get(item.tempId), kind, item, status: "running", runId: res.runId });
        ensureStatusWatcher(kitId);
        paint();
      } else {
        throw new Error("未返回生成任务 ID");
      }
    } catch (e) {
      st.genState.set(item.tempId, { ...st.genState.get(item.tempId), kind, item, status: "error", error: e?.message || "生成失败" });
      paint();
    }
  }

  async function persistFinishedImage(kitId, kind, item, imgPath) {
    const g = st.genState.get(item.tempId) || {};
    const styleId = (kind === "character" && item.styleId) ? item.styleId : (st.selectedStyleId || st.draft?.defaultStyleId || "");
    const payload = { kind, imagePath: imgPath, styleId };
    if (kind === "character") {
      const existingChar = (st.committedKit?.characters || []).find((c) => c.id === g.savedItemId);
      if (existingChar) {
        const cloned = cloneData(existingChar);
        const ls = Array.isArray(cloned.looks) ? cloned.looks : [];
        const targetLook = ls.find((l) => l.id === cloned.activeLookId) || ls[ls.length - 1];
        const rs = { path: imgPath, role: "角色长相", label: cloned.name, note: targetLook?.appearance || cloned.appearance || "" };
        if (targetLook) {
          targetLook.refSpecs = [rs];
          cloned.looks = ls;
        }
        cloned.refSpecs = [rs];
        payload.character = cloned;
        payload.imagePath = "";
      } else {
        payload.character = { id: g.savedItemId || "", name: item.name, roleTag: item.roleTag || "", appearance: item.appearance || "" };
      }
    } else if (kind === "prop") {
      payload.prop = { id: g.savedItemId || "", name: item.name, description: item.description || "", inscription: item.inscription || "", styleId };
    } else if (kind === "scene") {
      payload.scene = { id: g.savedItemId || "", name: item.name, description: item.description || "" };
    }
    try {
      const res = await api("POST", `/api/asset-kits/${encodeURIComponent(kitId)}/items`, payload);
      st.committedKit = res?.kit || st.committedKit;
      st.genState.set(item.tempId, { ...g, status: "done", path: imgPath, savedItemId: res?.itemId || g.savedItemId });
    } catch (e) {
      st.genState.set(item.tempId, { ...g, status: "done", path: imgPath });
    }
    paint();
  }

  function ensureStatusWatcher(kitId) {
    if (st.closed || (st.pollTimer && st.unsubSSE)) return;
    stopPolling();
    const check = async () => {
      if (st.closed || st.checkingStatus) return;
      st.checkingStatus = true;
      try {
        const pending = [];
        const byRun = new Map();
        let hasQueued = false;
        for (const [tempId, g] of st.genState.entries()) {
          if (g?.status === "queued") hasQueued = true;
          if (g?.status === "running" && g.runId) {
            pending.push(g.runId);
            byRun.set(g.runId, { tempId, kind: g.kind, item: g.item });
          }
        }
        if (!pending.length) {
          if (!hasQueued) {
            stopPolling();
            if (st.committing) {
              st.committing = false;
              paint();
            }
            if (kitId && typeof onCommitted === "function") onCommitted(kitId, { silent: true });
          }
          return;
        }
        const res = await api("POST", "/api/canvas/novel/asset-status", { runIds: pending });
        const runs = res?.runs || {};
        for (const [rid, entry] of byRun.entries()) {
          const run = runs[rid];
          const im = run?.images?.[0];
          const cur = st.genState.get(entry.tempId);
          if (!cur || cur.runId !== rid) continue;
          if (im?.status === "done" && im?.path) {
            await persistFinishedImage(kitId || st.committedKitId, entry.kind, entry.item, im.path);
          } else if (im?.status === "failed" || im?.status === "canceled" || run?.status === "failed") {
            st.genState.set(entry.tempId, { ...cur, status: "error", error: im?.error || "生成失败" });
            paint();
          }
        }
        const stillBusy = Array.from(st.genState.values()).some((g) => g?.status === "running" || g?.status === "queued");
        if (!stillBusy) {
          stopPolling();
          if (st.committing) st.committing = false;
          paint();
          if ((kitId || st.committedKitId) && typeof onCommitted === "function") onCommitted(kitId || st.committedKitId, { silent: true });
        }
      } catch {} finally {
        st.checkingStatus = false;
      }
    };
    st.unsubSSE = onEvent((msg) => {
      if (msg?.type === "image" || msg?.type === "job" || msg?.type === "run") {
        void check();
      }
    });
    st.pollTimer = setInterval(() => { void check(); }, 1500);
    setTimeout(() => { void check(); }, 400);
  }

  async function commitDraft({ generateImages = true } = {}) {
    if (!st.draft || st.committing || st.busy) return;
    const visuals = getSelectedVisualItems();
    const styleId = st.selectedStyleId || st.draft.defaultStyleId || "";
    if (generateImages && visuals.length > 0) {
      const checkItems = visuals.map(({ kind, item }) => ({
        style: (kind === "character" && item.styleId) ? item.styleId : styleId,
        layout: kind === "character" && (!item.portraitView || item.portraitView === "three_view" || item.portraitView === "four_view") ? "IP-002" : "",
      }));
      if (preflightGeneratePermissions({
        modelRef: st.imageModelRef || modRes?.defaultModel || "",
        items: checkItems,
        styles,
        layouts: [],
        actionLabel: `解锁并批量生成 ${visuals.length} 张定妆图`,
        onUnlocked: () => { void commitDraft({ generateImages: true }); },
      })) {
        return;
      }
    }

    st.committing = true;
    paint();
    try {
      const kitId = await saveDraftMetadataFirst();
      if (!generateImages || visuals.length === 0) {
        st.committing = false;
        inkFeedback("已保存到资产库", { tone: "seal" });
        closeModal();
        if (typeof onCommitted === "function") onCommitted(kitId);
        return;
      }
      // Queue with concurrency = 3.
      const todo = visuals.filter(({ item }) => st.genState.get(item.tempId)?.status !== "done");
      todo.forEach(({ kind, item }) => {
        st.genState.set(item.tempId, { ...st.genState.get(item.tempId), kind, item, status: "queued" });
      });
      paint();
      ensureStatusWatcher(kitId);
      let cursor = 0;
      const worker = async () => {
        while (cursor < todo.length && !st.closed) {
          const entry = todo[cursor++];
          await submitOneVisualItem(kitId, entry);
        }
      };
      await Promise.all([worker(), worker(), worker()]);
      // Check if all resolved synchronously.
      const stillRunning = visuals.some(({ item }) => st.genState.get(item.tempId)?.status === "running");
      if (!stillRunning) {
        stopPolling();
        st.committing = false;
        paint();
        toast("✓ 全部定妆图已生成并锁定到资产库");
        if (typeof onCommitted === "function") onCommitted(kitId, { silent: true });
      }
    } catch (e) {
      st.committing = false;
      toast(e?.message || "保存资产失败", { type: "error" });
      paint();
    }
  }

  // Persistent composer elements so focus & typing are never lost across repaints.
  const chatScroll = el("div", { class: "aka-chat-scroll" });
  const scrollChatBottom = () => requestAnimationFrame(() => { chatScroll.scrollTop = chatScroll.scrollHeight; });
  const pendingStrip = el("div", { class: "aka-pending-strip" });
  const inputTa = el("textarea", {
    class: "aka-input",
    rows: "2",
    placeholder: isAppend
      ? `说说想给「${targetKit.name}」加什么，或 Ctrl+V 贴图…`
      : "说说你想创建的 IP 或角色（如：新婚情侣日常漫画），或 Ctrl+V 贴图…",
  });
  inputTa.addEventListener("keydown", (e) => {
    if (e.key === "Enter" && !e.shiftKey && !e.isComposing) {
      e.preventDefault();
      void sendMessage();
    }
  });
  inputTa.addEventListener("paste", async (e) => {
    const items = Array.from(e.clipboardData?.items || []);
    for (const it of items) {
      if (it.type.startsWith("image/")) {
        const f = it.getAsFile();
        if (f && st.pendingImages.length < 4) {
          st.pendingImages.push(await readFileAsDataURL(f));
          renderPendingStrip();
        }
      }
    }
  });
  const fileIn = el("input", { type: "file", accept: "image/*", multiple: true, class: "hidden" });
  fileIn.addEventListener("change", async () => {
    for (const f of Array.from(fileIn.files || [])) {
      if (st.pendingImages.length < 4) st.pendingImages.push(await readFileAsDataURL(f));
    }
    fileIn.value = "";
    renderPendingStrip();
  });
  function pickWorkImages() {
    openReferencePickerModal({
      stacked: true,
      initialTab: "works",
      maxCount: Math.max(1, 4 - st.pendingImages.length),
      requireSelection: true,
      title: "从本软件作品库挑选参考图",
      onConfirm: (refs) => {
        for (const r of (refs || [])) {
          if (st.pendingImages.length < 4) st.pendingImages.push(r);
        }
        renderPendingStrip();
      },
    });
  }
  function openGeneratedLightbox(targetPath, targetTitle, runId = "") {
    if (!targetPath) return;
    const allItems = [];
    for (const entry of st.genState.values()) {
      if (entry?.status === "done" && entry?.path) {
        allItems.push({ path: entry.path, title: entry.item?.name || "资产定妆图", runId: entry.runId || "" });
      }
    }
    let idx = allItems.findIndex((it) => it.path === targetPath);
    if (idx < 0) {
      allItems.push({ path: targetPath, title: targetTitle || "资产定妆图", runId });
      idx = allItems.length - 1;
    }
    openMediaLightbox({ items: allItems, index: idx, title: targetTitle || "资产定妆图" });
  }
  function renderPendingStrip() {
    clear(pendingStrip);
    pendingStrip.classList.toggle("hidden", st.pendingImages.length === 0);
    st.pendingImages.forEach((src, idx) => {
      pendingStrip.appendChild(el("div", { class: "aka-pending-thumb" },
        el("img", {
          src: src.startsWith("data:") ? src : localImg(src),
          alt: "待发送参考图",
          title: "点击放大预览",
          onClick: () => openMediaLightbox({
            items: st.pendingImages.map((s, i) => ({ path: s, title: `待发送参考图 ${i + 1}` })),
            index: idx,
            title: "待发送参考图",
          }),
        }),
        el("button", { type: "button", class: "aka-pending-rm", onClick: () => { st.pendingImages.splice(idx, 1); renderPendingStrip(); } }, "×")
      ));
    });
  }
  const sendBtn = el("button", { type: "button", class: "btn btn-primary btn-sm", onClick: () => void sendMessage() }, "发送");
  const modelPickerWrap = el("div", { class: "aka-model-wrap row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } });
  try {
    const mp = createTextModelPicker(modRes, st.modelRef, "canvas", (v) => { st.modelRef = v; }, { allowEmpty: true });
    if (mp?.el) {
      modelPickerWrap.append(el("span", { class: "muted", style: { fontSize: "11px" } }, "文字"), mp.el);
    }
  } catch {}
  try {
    if (typeof createMod?.buildGroupedModelSelect === "function") {
      const imgSel = createMod.buildGroupedModelSelect(modRes, st.imageModelRef, { ariaLabel: "生图模型" });
      imgSel.addEventListener("change", () => {
        st.imageModelRef = imgSel.value;
        writeModelPref("asset_architect", "image", st.imageModelRef);
      });
      modelPickerWrap.append(el("span", { class: "muted", style: { fontSize: "11px", marginLeft: "4px" } }, "生图"), imgSel);
    }
  } catch {}

  const composer = el("div", { class: "aka-composer" },
    pendingStrip,
    inputTa,
    el("div", { class: "aka-composer-bar" },
      el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
        el("button", { type: "button", class: "btn btn-sm", title: "从本软件作品库挑图", onClick: pickWorkImages }, "🎨 作品图"),
        el("button", { type: "button", class: "btn btn-sm", title: "从本地电脑上传图片", onClick: () => fileIn.click() }, "📤 上传"),
        fileIn
      ),
      sendBtn
    )
  );

  const rightBody = el("div", { class: "aka-right-body" });
  const rightFoot = el("div", { class: "aka-right-foot" });

  function renderChat() {
    clear(chatScroll);
    sendBtn.disabled = st.busy || st.committing;
    sendBtn.textContent = st.busy ? "思考中…" : "发送";

    if (st.messages.length === 0) {
      chatScroll.appendChild(el("div", { class: "aka-welcome" },
        el("p", { style: { margin: "0 0 10px", fontSize: "13px", lineHeight: "1.6" } },
          isAppend
            ? `告诉我你想给「${targetKit.name}」补充什么（新角色、新造型、道具、场景或文案模板），或直接点下方快捷入口：`
            : "告诉我你想做什么 IP 或资产，我会帮你补齐整套人设、角色外貌、场景道具、提示词并推荐带封面的画风："
        ),
        el("div", { class: "aka-starter-grid" },
          ...ASSET_STARTER_CARDS.map((card) => el("button", {
            type: "button",
            class: "aka-starter-card",
            onClick: () => {
              if (card.action === "pick_image") { pickWorkImages(); return; }
              void sendMessage(card.prompt);
            },
          },
            el("span", { class: "aka-starter-ico" }, card.icon),
            el("div", { class: "col", style: { gap: "2px", minWidth: 0 } },
              el("strong", { style: { fontSize: "12.5px" } }, card.title),
              el("span", { class: "muted", style: { fontSize: "11px" } }, card.desc)
            )
          ))
        )
      ));
      return;
    }

    st.messages.forEach((m, idx) => {
      const bubble = el("div", { class: `aka-msg is-${m.role}` },
        m.images?.length ? el("div", { class: "aka-msg-imgs" }, ...m.images.map((s, imgIdx) => el("img", {
          src: s.startsWith("data:") ? s : localImg(s),
          alt: "参考图",
          title: "点击放大预览",
          onClick: () => openMediaLightbox({
            items: m.images.map((p, i) => ({ path: p, title: `参考图 ${i + 1}` })),
            index: imgIdx,
            title: "对话参考图",
          }),
        }))) : null,
        el("div", { class: "aka-msg-text" }, m.content)
      );
      chatScroll.appendChild(bubble);
      if (m.role === "assistant" && idx === st.messages.length - 1 && Array.isArray(m.quickOptions) && m.quickOptions.length && !st.busy) {
        chatScroll.appendChild(el("div", { class: "aka-quick-opts" },
          ...m.quickOptions.map((opt) => el("button", {
            type: "button",
            class: "aka-quick-opt",
            onClick: () => {
              if (opt === "重试上一步") {
                const lastUser = [...st.messages].reverse().find((x) => x.role === "user");
                if (lastUser) void sendMessage(lastUser.content);
              } else {
                void sendMessage(opt);
              }
            },
          }, opt))
        ));
      }
    });
    if (st.busy) {
      chatScroll.appendChild(el("div", { class: "aka-msg is-assistant is-thinking" }, "✨ AI 正在构思设定与匹配画风…"));
    }
  }

  function renderDraftCard(kind, item, idx) {
    const isSel = item.selected !== false;
    const isEdit = st.editingIds.has(item.tempId);
    const g = st.genState.get(item.tempId) || {};
    const cb = el("input", { type: "checkbox" });
    cb.checked = isSel;
    cb.addEventListener("change", () => { item.selected = cb.checked; paintRight(); });

    const headerLeft = el("div", { class: "row", style: { gap: "8px", alignItems: "center", minWidth: 0 } },
      cb,
      el("strong", { style: { fontSize: "13.5px" } }, kind === "prompt" ? (item.title || "提示词") : (item.name || "未命名")),
      kind === "character" && item.targetCharId ? el("span", { class: "ak-badge" }, `新造型 · ${item.lookLabel || ""}`) : null,
      kind === "character" && item.roleTag && !item.targetCharId ? el("span", { class: "ak-badge" }, item.roleTag) : null,
      kind === "prompt" ? el("span", { class: "ak-badge" }, PROMPT_CAT_LABELS[item.category] || "世界观") : null
    );

    const viewSel = kind === "character" ? el("select", {
      class: "select select-sm aka-view-sel",
      onChange: (e) => { item.portraitView = e.target.value; },
    }, ...CHAR_VIEW_OPTS.map((v) => el("option", { value: v.key, selected: (item.portraitView || "three_view") === v.key }, v.label))) : null;

    const headerRight = el("div", { class: "row", style: { gap: "4px", alignItems: "center", flexShrink: 0 } },
      viewSel,
      !st.committing ? el("button", {
        type: "button",
        class: "btn btn-sm",
        title: "让 AI 重写这一张卡片的细节",
        onClick: () => void sendMessage(`请重新设计「${item.name || item.title}」，换一种更有辨识度的方案，其他卡片保持不变`),
      }, "✨ 换") : null,
      !st.committing ? el("button", {
        type: "button",
        class: "btn btn-sm",
        title: isEdit ? "收起编辑" : "原地微调文字",
        onClick: () => {
          if (isEdit) st.editingIds.delete(item.tempId);
          else st.editingIds.add(item.tempId);
          paintRight();
        },
      }, isEdit ? "完成" : "✎") : null
    );

    let bodyEl;
    if (isEdit) {
      const nIn = el("input", { class: "input input-sm", value: kind === "prompt" ? (item.title || "") : (item.name || "") });
      nIn.addEventListener("input", () => { if (kind === "prompt") item.title = nIn.value; else item.name = nIn.value; });
      const dIn = el("textarea", { class: "textarea", rows: "3" });
      dIn.value = kind === "character" ? (item.appearance || "") : (kind === "prompt" ? (item.content || "") : (item.description || ""));
      dIn.addEventListener("input", () => {
        if (kind === "character") item.appearance = dIn.value;
        else if (kind === "prompt") item.content = dIn.value;
        else item.description = dIn.value;
      });
      bodyEl = el("div", { class: "col", style: { gap: "6px", marginTop: "6px" } }, nIn, dIn);
    } else if (kind === "prompt") {
      bodyEl = renderHighlightedVars(item.content);
    } else {
      bodyEl = el("div", { class: "aka-card-desc" }, kind === "character" ? (item.appearance || "") : (item.description || ""));
    }

    let mediaEl = null;
    if (kind !== "prompt" && (g.status === "queued" || g.status === "running" || g.status === "done" || g.status === "error")) {
      if (g.status === "done" && g.path) {
        mediaEl = el("div", { class: "aka-card-media" },
          el("img", {
            src: localImg(g.path),
            alt: item.name,
            title: "点击放大预览",
            onClick: () => openGeneratedLightbox(g.path, item.name, g.runId),
          }),
          el("div", { class: "aka-card-media-actions" },
            el("button", {
              type: "button",
              class: "btn btn-sm",
              title: "放大预览原图",
              onClick: () => openGeneratedLightbox(g.path, item.name, g.runId),
            }, "🔍 放大"),
            el("button", { type: "button", class: "btn btn-sm", onClick: () => void submitOneVisualItem(st.committedKitId, { kind, item }) }, "↻ 重抽"),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => {
                stopPolling();
                st.closed = true;
                closeModal();
                ctx?.go?.("canvas", { createAssetForKit: { kitId: st.committedKitId, kind, name: item.name, description: item.appearance || item.description, styleId: st.selectedStyleId } });
              },
            }, "🧩 画布精修")
          )
        );
      } else if (g.status === "error") {
        mediaEl = el("div", { class: "aka-card-status is-error" },
          el("span", null, `⚠️ ${g.error || "生成失败"}`),
          el("button", { type: "button", class: "btn btn-sm", onClick: () => void submitOneVisualItem(st.committedKitId, { kind, item }) }, "重试")
        );
      } else {
        mediaEl = el("div", { class: "aka-card-status is-running" },
          g.status === "queued" ? "⏳ 排队等待生成…" : "🎨 正在绘制定妆图…"
        );
      }
    }

    const refRow = kind !== "prompt" ? el("div", { class: "aka-card-ref-row" },
      item.refImage
        ? el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
            el("img", {
              class: "aka-card-ref-thumb",
              src: item.refImage.startsWith("data:") ? item.refImage : localImg(item.refImage),
              alt: "参考图",
              title: "点击放大预览",
              onClick: () => openMediaLightbox({
                items: [{ path: item.refImage, title: `${item.name || ""}参考图` }],
                title: `${item.name || ""}参考图`,
              }),
            }),
            el("span", { class: "muted", style: { fontSize: "11px" } }, "已挂参考图（生图将参考此图）"),
            el("button", {
              type: "button",
              class: "pc-link-btn",
              style: { fontSize: "11px" },
              onClick: () => openReferencePickerModal({
                stacked: true,
                initialTab: "works",
                maxCount: 1,
                requireSelection: true,
                quickConfirmOnDblClick: true,
                title: `更换「${item.name || ""}」参考图`,
                onConfirm: (refs) => { if (refs?.[0]) { item.refImage = refs[0]; paintRight(); } },
              }),
            }, "更换"),
            el("button", {
              type: "button",
              class: "pc-link-btn",
              style: { fontSize: "11px", color: "var(--muted)" },
              onClick: () => { item.refImage = ""; paintRight(); },
            }, "移除")
          )
        : el("button", {
            type: "button",
            class: "pc-link-btn",
            style: { fontSize: "11.5px", color: "var(--muted)" },
            title: "从本软件作品库或本地电脑为该卡片附带 1 张参考图",
            onClick: () => openReferencePickerModal({
              stacked: true,
              initialTab: "works",
              maxCount: 1,
              requireSelection: true,
              quickConfirmOnDblClick: true,
              title: `为「${item.name || ""}」添加参考图`,
              onConfirm: (refs) => { if (refs?.[0]) { item.refImage = refs[0]; paintRight(); } },
            }),
          }, "📎 添加参考图（作品 / 本地 / 粘贴）")
    ) : null;

    return el("div", { class: `aka-draft-card${!isSel ? " is-unchecked" : ""}` },
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px" } }, headerLeft, headerRight),
      bodyEl,
      refRow,
      mediaEl
    );
  }

  function paintRight() {
    clear(rightBody);
    clear(rightFoot);

    if (!st.draft) {
      rightBody.appendChild(el("div", { class: "aka-right-empty" },
        el("div", { style: { fontSize: "34px", marginBottom: "8px" } }, "🎨"),
        el("h3", { style: { margin: "0 0 6px" } }, "实时资产蓝图将在这里生成"),
        el("p", { class: "muted", style: { margin: 0, fontSize: "13px", maxWidth: "340px", lineHeight: "1.6" } },
          "1. 在左侧说一句话、点模板卡或粘贴参考图\n2. 在这里点选画风封面、勾选或轻点微调卡片\n3. 一键批量生成全部定妆图并入库"
        )
      ));
      return;
    }

    // 1. Visual Style Cover Recommendation Row (zero raw IDs!).
    const recIds = [];
    const seenRec = new Set();
    const pushRec = (id, reason) => {
      const k = String(id || "").trim().toUpperCase();
      if (!k || seenRec.has(k)) return;
      seenRec.add(k);
      recIds.push({ id, reason });
    };
    if (st.selectedStyleId) pushRec(st.selectedStyleId, "当前已选");
    (st.recommendedStyles || []).forEach((r) => pushRec(r.id, r.reason || "推荐画风"));
    // Fill up to 4 if recommendations came back empty.
    if (recIds.length < 3) {
      for (const s of styles.slice(0, 6)) {
        if (recIds.length >= 3) break;
        if (s.image && !(s.promptHidden || s.siteModelOnly)) pushRec(resourceId(s), "常用画风");
      }
    }

    const styleRow = el("div", { class: "aka-style-row" },
      ...recIds.slice(0, 4).map(({ id, reason }) => {
        const obj = findStyle(styles, id);
        const isCur = String(id || "").trim().toUpperCase() === String(st.selectedStyleId || "").trim().toUpperCase();
        const thumb = obj?.image ? resourceThumbUrl(obj) : "";
        const label = obj ? resourceName(obj) : id;
        return el("button", {
          type: "button",
          class: "aka-style-card" + (isCur ? " is-active" : ""),
          onClick: () => {
            st.selectedStyleId = id;
            st.draft.defaultStyleId = id;
            paintRight();
          },
        },
          thumb ? el("img", { src: thumb, alt: label }) : el("div", { class: "aka-style-empty" }, "🎨"),
          isCur ? el("span", { class: "aka-style-check" }, "✓") : null,
          el("div", { class: "aka-style-name", title: label }, label),
          reason ? el("div", { class: "aka-style-reason muted" }, reason) : null
        );
      }),
      el("button", {
        type: "button",
        class: "aka-style-card is-more",
        onClick: openAllStylesPicker,
      }, el("span", { style: { fontSize: "20px" } }, "🔍"), el("span", { style: { fontSize: "12px", fontWeight: "600" } }, "全部画风"))
    );

    rightBody.appendChild(el("div", { class: "aka-sec" },
      el("div", { class: "aka-sec-title" }, "🎨 选择画风（点封面即切换）"),
      styleRow
    ));

    // 2. Kit summary card (for new kit).
    if (!isAppend) {
      rightBody.appendChild(el("div", { class: "aka-kit-banner" },
        el("div", { class: "col", style: { gap: "2px" } },
          el("strong", { style: { fontSize: "15px" } }, `📦 ${st.draft.kitName || "未命名资产库"}`),
          el("span", { class: "muted", style: { fontSize: "12px" } }, [st.draft.summary, st.draft.eraSpec].filter(Boolean).join(" · "))
        ),
        st.draft.persona ? el("label", { class: "row", style: { gap: "5px", fontSize: "12px", cursor: "pointer" } },
          (() => {
            const pcb = el("input", { type: "checkbox" });
            pcb.checked = st.includePersona;
            pcb.addEventListener("change", () => { st.includePersona = pcb.checked; });
            return pcb;
          })(),
          `附带博主口吻「${st.draft.persona.name}」`
        ) : null
      ));
    }

    // 3. Asset sections.
    const addSec = (title, kind, list) => {
      if (!Array.isArray(list) || list.length === 0) return;
      rightBody.appendChild(el("div", { class: "aka-sec" },
        el("div", { class: "aka-sec-title" }, `${title} (${list.length})`),
        el("div", { class: "col", style: { gap: "8px" } }, ...list.map((it, i) => renderDraftCard(kind, it, i)))
      ));
    };
    addSec("👤 角色（一角一卡）", "character", st.draft.characters);
    addSec("🗡️ 道具", "prop", st.draft.props);
    addSec("🏞️ 场景（无人空镜）", "scene", st.draft.scenes);
    addSec("📝 提示词片段", "prompt", st.draft.prompts);

    // 4. Footer actions.
    const visuals = getSelectedVisualItems();
    const promptCnt = (st.draft.prompts || []).filter((p) => p.selected !== false).length;
    const doneCnt = visuals.filter(({ item }) => st.genState.get(item.tempId)?.status === "done").length;
    const allVisualsDone = visuals.length > 0 && doneCnt === visuals.length && Boolean(st.committedKitId) && !st.committing;

    const summaryTxt = `已选 ${(st.draft.characters || []).filter((c) => c.selected !== false).length} 角色 · ${(st.draft.props || []).filter((p) => p.selected !== false).length} 道具 · ${(st.draft.scenes || []).filter((s) => s.selected !== false).length} 场景 · ${promptCnt} 提示词`;

    rightFoot.appendChild(el("span", { class: "muted", style: { fontSize: "12px" } },
      st.committing ? `⏳ 正在并行生成定妆图 (${doneCnt}/${visuals.length})…` : summaryTxt
    ));

    if (allVisualsDone) {
      rightFoot.appendChild(el("div", { class: "row", style: { gap: "8px" } },
        el("button", { type: "button", class: "btn btn-sm", onClick: () => { stopPolling(); st.closed = true; closeModal(); if (typeof onCommitted === "function") onCommitted(st.committedKitId); } }, "查看资产库"),
        el("button", {
          type: "button",
          class: "btn btn-primary btn-sm",
          onClick: () => {
            stopPolling();
            st.closed = true;
            closeModal();
            if (typeof onProceedCanvas === "function") onProceedCanvas(st.committedKitId);
            else ctx?.go?.("canvas", { openAssetKitId: st.committedKitId });
          },
        }, typeof onProceedCanvas === "function" ? "✨ 进入画布转漫画 →" : "✨ 去画布创作")
      ));
    } else {
      rightFoot.appendChild(el("div", { class: "row", style: { gap: "8px" } },
        el("button", {
          type: "button",
          class: "btn btn-sm",
          disabled: st.committing || st.busy || (visuals.length === 0 && promptCnt === 0),
          onClick: () => void commitDraft({ generateImages: false }),
        }, "先只存文字"),
        el("button", {
          type: "button",
          class: "btn btn-primary",
          disabled: st.committing || st.busy || visuals.length === 0,
          onClick: () => void commitDraft({ generateImages: true }),
        }, st.committing ? `⏳ 生成中 (${doneCnt}/${visuals.length})…` : `✨ 一键入库并批量生成 (${visuals.length})`)
      ));
    }
  }

  function paint() {
    renderChat();
    paintRight();
  }

  const topBar = el("div", { class: "aka-topbar" },
    el("div", { class: "row", style: { gap: "8px", alignItems: "center" } },
      el("span", { class: "ak-badge" }, isAppend ? `追加到「${targetKit.name}」` : "新建整套资产库"),
      modelPickerWrap
    ),
    el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
      typeof onSkip === "function" ? el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => { stopPolling(); st.closed = true; closeModal(); onSkip(); },
      }, skipLabel) : null,
      typeof onSwitchManual === "function" ? el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => { stopPolling(); st.closed = true; closeModal(); onSwitchManual(); },
      }, "切换到手动表单") : null
    )
  );

  const shell = el("div", { class: "aka-shell" },
    topBar,
    el("div", { class: "aka-split" },
      el("div", { class: "aka-left" }, chatScroll, composer),
      el("div", { class: "aka-right" }, rightBody, rightFoot)
    )
  );

  const dlg = showModal("✨ AI 资产构建工坊", shell, [], {
    className: "modal-asset-architect",
    onClose: () => { st.closed = true; stopPolling(); },
  });
  dlg?.addEventListener?.("close", () => { st.closed = true; stopPolling(); }, { once: true });

  renderPendingStrip();
  paint();
  if (String(initialPrompt || "").trim()) {
    void sendMessage(String(initialPrompt).trim());
  } else {
    setTimeout(() => inputTa.focus(), 60);
  }
}
