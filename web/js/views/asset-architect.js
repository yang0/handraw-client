import { api, clear, cloneData, closeModal, el, inkFeedback, localImg, onEvent, showModal, toast } from "../api.js";
import { maybeHandleGenerationPermissionError, preflightGeneratePermissions } from "../economy.js";
import { openMediaLightbox } from "../lightbox.js";
import { createTextModelPicker } from "../skills-ui.js";
import { openReferencePickerModal } from "./ref-picker.js";
import { renderCopilotMarkdown } from "./article-diff.js";
import { openResourceDialog, readModelPref, resourceId, resourceName, resourceThumbUrl, writeModelPref } from "./studio-controls.js";
import { loadAllStyles } from "./asset-style-picker.js";

export const ASSET_STARTER_CARDS = [
  { icon: "💑", title: "情侣/双人日常 IP", desc: "2位独立主角 + 1个家居场景", prompt: "我想做一个新婚情侣日常小红书漫画 IP，女生温柔有点小俏皮，男生微社恐但很宠妻，配一个温暖的出租屋客厅场景" },
  { icon: "☕", title: "干货博主 IP", desc: "博主形象 + 专属场景 + 标志道具", prompt: "我想做一个手冲咖啡干货博主 IP，风格温暖治愈，需要1位店主角色、1个木质手冲吧台空镜场景和1把黄铜手冲壶道具" },
  { icon: "🐱", title: "萌宠/Q版表情包", desc: "高辨识度单主角 + 适合系列连载", prompt: "帮我设计一只圆滚滚的胖橘猫打工人 IP 主角，系着歪领带拿着咖啡杯，适合做 Q 版表情包和日常条漫" },
  { icon: "⚔️", title: "原创漫剧世界观", desc: "核心角色 + 关键信物 + 标志场景", prompt: "我想做一个架空古风悬疑漫剧，需要一位清冷聪慧的女主和一位表面散漫实则深沉的男主，配一件关键玉佩信物和一处雨夜客栈场景" },
  { icon: "👗", title: "给角色加新造型", desc: "保留五官骨相，派生换装/新画风", prompt: "给当前库里的主角增加一套冬季驼色大衣造型，再来一套 Q 版表情包造型" },
  { icon: "🖼️", title: "丢一张图反推建档", desc: "点左下角 + 选图、拖图或 Ctrl+V 粘贴", action: "pick_image" },
];

function buildAppendStarterCards(targetKit) {
  const kitName = String(targetKit?.name || "当前资产库").trim();
  const firstChar = String(targetKit?.characters?.[0]?.name || "").trim();
  const charRef = firstChar ? `里的「${firstChar}」` : "里的主角";
  return [
    {
      icon: "👤",
      title: "新增一位角色",
      desc: "生成独立 16:9 三视图，融入当前世界观",
      prompt: `请给「${kitName}」新增一位性格鲜明的新角色，保持与现有资产库统一的世界观与画风，生成完整的外貌与三视图定妆设定`,
    },
    {
      icon: "👗",
      title: "给角色加新造型",
      desc: firstChar ? `为「${firstChar}」派生换装或主题造型` : "保留五官骨相，派生换装或新画风",
      prompt: `给「${kitName}」${charRef}增加一套新场景换装造型，严格保留五官骨相与发色特征`,
    },
    {
      icon: "🗡️",
      title: "新增关键道具",
      desc: "剧情核心信物或标志物件，1:1 精细设定",
      prompt: `请给「${kitName}」设计一件在剧情中反复出现的关键道具，详细描述材质纹理、结构细节与使用状态`,
    },
    {
      icon: "🏞️",
      title: "新增故事场景",
      desc: "16:9 无人空镜，保持光影与年代统一",
      prompt: `请给「${kitName}」新增一处核心故事发生地的 16:9 无人空镜场景，明确空间构图、年代器物与光影氛围`,
    },
    {
      icon: "🎭",
      title: "新增配角 / 对手",
      desc: "一次补齐 2 位互动角色与反差设定",
      prompt: `请给「${kitName}」新增 2 位与主线互动的关键配角（每位独立建卡），在外貌、服饰与气质上形成鲜明区分`,
    },
    {
      icon: "🖼️",
      title: "丢一张图反推建档",
      desc: "本地上传、作品挑图或 Ctrl+V 粘贴",
      action: "pick_image",
    },
  ];
}

function extractKitItemThumb(item) {
  if (!item || typeof item !== "object") return "";
  return String(
    item?.looks?.[0]?.refSpecs?.[0]?.path
    || item?.refSpecs?.[0]?.path
    || item?.imagePath
    || item?.refImage
    || ""
  ).trim();
}

const CHAR_VIEW_OPTS = [
  { key: "three_view", label: "三视图 16:9", layout: "IP-002", ratio: "16:9", hint: "" },
  { key: "four_view", label: "四视图 16:9", layout: "IP-002", ratio: "16:9", hint: "四视图（正面/左侧/背面/右侧）" },
  { key: "full_body", label: "全身 3:4", layout: "", ratio: "3:4", hint: "单人全身立绘定妆照" },
  { key: "headshot", label: "头像 1:1", layout: "", ratio: "1:1", hint: "单人正面半身头像特写" },
];

let cachedArchitectLayouts = null;
window.addEventListener("handraw:custom-resource-saved", () => {
  cachedArchitectLayouts = null;
});

async function loadAllLayouts() {
  if (Array.isArray(cachedArchitectLayouts) && cachedArchitectLayouts.length) {
    return cachedArchitectLayouts;
  }
  const res = await api("GET", "/api/resources/layouts").catch(() => ({ items: [] }));
  cachedArchitectLayouts = Array.isArray(res?.items) ? res.items : [];
  return cachedArchitectLayouts;
}

function findStyle(styles, id) {
  const key = String(id || "").trim().toUpperCase();
  if (!key || !Array.isArray(styles)) return null;
  return styles.find((st) => {
    const rid = String(resourceId(st) || "").trim().toUpperCase();
    const cc = String(st?.communityCode || "").trim().toUpperCase();
    return rid === key || (cc && cc === key);
  }) || null;
}

function isImageFile(file) {
  if (!file) return false;
  if (String(file.type || "").startsWith("image/")) return true;
  return /\.(png|jpe?g|webp|gif|bmp|avif)$/i.test(String(file.name || ""));
}

function hasFileTransfer(ev) {
  const types = ev?.dataTransfer?.types;
  if (!types) return false;
  for (let i = 0; i < types.length; i++) {
    if (types[i] === "Files") return true;
  }
  return false;
}

function readFileAsDataURL(file) {
  return new Promise((resolve, reject) => {
    const fr = new FileReader();
    fr.onload = () => resolve(String(fr.result || ""));
    fr.onerror = () => reject(new Error("读取图片失败"));
    fr.readAsDataURL(file);
  });
}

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

function normalizeBlueprintDraft(raw) {
  const src = raw && typeof raw === "object" ? cloneData(raw) : {};
  const ensureList = (arr, prefix, kind) => {
    if (!Array.isArray(arr)) return [];
    return arr.filter(Boolean).map((it, idx) => {
      const next = { ...it };
      if (!String(next.tempId || "").trim()) next.tempId = `${prefix}_${idx + 1}`;
      if (next.selected === undefined) next.selected = true;
      next.name = String(next.name || "").trim() || (kind === "character" ? `角色 ${idx + 1}` : (kind === "prop" ? `道具 ${idx + 1}` : `场景 ${idx + 1}`));
      next.refImage = String(next.refImage || "").trim();
      if (kind === "character") {
        next.roleTag = String(next.roleTag || "").trim();
        next.baseFeatures = String(next.baseFeatures || "").trim();
        next.appearance = String(next.appearance || "").trim();
        next.portraitView = String(next.portraitView || "three_view").trim() || "three_view";
        next.scope = String(next.scope || "core").trim() || "core";
      } else if (kind === "prop") {
        next.description = String(next.description || "").trim();
        next.inscription = String(next.inscription || "").trim();
      } else if (kind === "scene") {
        next.description = String(next.description || "").trim();
      }
      return next;
    });
  };
  return {
    ...src,
    kitName: String(src.kitName || "").trim() || "未命名资产库",
    summary: String(src.summary || "").trim(),
    eraSpec: String(src.eraSpec || "").trim(),
    genre: String(src.genre || "").trim(),
    defaultStyleId: String(src.defaultStyleId || "").trim(),
    characters: ensureList(src.characters, "ch", "character"),
    props: ensureList(src.props, "pr", "prop"),
    scenes: ensureList(src.scenes, "sc", "scene"),
  };
}

function getDraftSelectedVisualItems(draft) {
  if (!draft) return [];
  const list = [];
  (draft.characters || []).forEach((c) => { if (c.selected !== false) list.push({ kind: "character", item: c }); });
  (draft.props || []).forEach((p) => { if (p.selected !== false) list.push({ kind: "prop", item: p }); });
  (draft.scenes || []).forEach((s) => { if (s.selected !== false) list.push({ kind: "scene", item: s }); });
  return list;
}

function mergeDraftRefImages(prevDraft, nextDraft, attachedImages = []) {
  if (!nextDraft) return nextDraft;
  const prevById = new Map();
  const prevByName = new Map();
  if (prevDraft) {
    for (const [k, arr] of [["c", prevDraft.characters], ["p", prevDraft.props], ["s", prevDraft.scenes]]) {
      (arr || []).forEach((it) => {
        if (!it?.refImage) return;
        if (it.tempId) prevById.set(it.tempId, it.refImage);
        if (it.name) prevByName.set(`${k}:${String(it.name).trim()}`, it.refImage);
      });
    }
  }
  let imgBindCursor = 0;
  const imgs = Array.isArray(attachedImages) ? attachedImages.filter(Boolean) : [];
  for (const [k, arr] of [["c", nextDraft.characters], ["p", nextDraft.props], ["s", nextDraft.scenes]]) {
    (arr || []).forEach((it) => {
      if (!it) return;
      if (it.refImage) return;
      if (it.tempId && prevById.has(it.tempId)) {
        it.refImage = prevById.get(it.tempId);
      } else if (it.name && prevByName.has(`${k}:${String(it.name).trim()}`)) {
        it.refImage = prevByName.get(`${k}:${String(it.name).trim()}`);
      } else if (imgs.length > 0 && imgBindCursor < imgs.length) {
        it.refImage = imgs[imgBindCursor++];
      } else if (imgs.length === 1 && (nextDraft.characters?.length || 0) === 1 && k === "c") {
        it.refImage = imgs[0];
      }
    });
  }
  return nextDraft;
}

function buildStyleCoverRow({ styles, selectedStyleId, recommendedStyles, onSelect, onOpenAll }) {
  const recIds = [];
  const seenRec = new Set();
  const pushRec = (id, reason) => {
    const k = String(id || "").trim().toUpperCase();
    if (!k || seenRec.has(k)) return;
    seenRec.add(k);
    recIds.push({ id, reason });
  };
  if (selectedStyleId) pushRec(selectedStyleId, "当前已选");
  (recommendedStyles || []).forEach((r) => pushRec(r.id, r.reason || "推荐画风"));
  if (recIds.length < 4 && Array.isArray(styles)) {
    for (const s of styles) {
      if (recIds.length >= 4) break;
      if (s?.image && !(s.promptHidden || s.siteModelOnly)) pushRec(resourceId(s), "常用画风");
    }
    if (recIds.length < 3) {
      for (const s of styles) {
        if (recIds.length >= 3) break;
        if (s?.image) pushRec(resourceId(s), "热门画风");
      }
    }
  }
  return el("div", { class: "aka-style-row" },
    ...recIds.slice(0, 4).map(({ id, reason }) => {
      const obj = findStyle(styles, id);
      const isCur = String(id || "").trim().toUpperCase() === String(selectedStyleId || "").trim().toUpperCase();
      const thumb = obj?.image ? resourceThumbUrl(obj) : "";
      const label = obj ? resourceName(obj) : id;
      return el("button", {
        type: "button",
        class: "aka-style-card" + (isCur ? " is-active" : ""),
        onClick: () => onSelect?.(id),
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
      onClick: () => onOpenAll?.(),
    }, el("span", { style: { fontSize: "20px" } }, "🔍"), el("span", { style: { fontSize: "12px", fontWeight: "600" } }, "全部画风"))
  );
}

function renderBlueprintCard(kind, item, {
  committing = false,
  editingIds,
  genEntry = {},
  onChange = null,
  onRepaint = null,
  onRewrite = null,
  onRetry = null,
  onZoom = null,
  onCanvasRefine = null,
  onDropOutsideReset = null,
  onSetShellDropVisible = null,
} = {}) {
  const isVisual = kind !== "prompt";
  const isSel = item.selected !== false;
  const isEdit = Boolean(editingIds?.has(item.tempId));
  const g = genEntry || {};
  const cb = el("input", { type: "checkbox" });
  cb.checked = isSel;
  cb.addEventListener("change", () => {
    item.selected = cb.checked;
    onChange?.();
    onRepaint?.();
  });

  const headerLeft = el("div", { class: "row", style: { gap: "8px", alignItems: "center", minWidth: 0 } },
    cb,
    el("strong", { style: { fontSize: "13.5px" } }, item.name || "未命名"),
    kind === "character" && item.targetCharId ? el("span", { class: "ak-badge" }, `新造型 · ${item.lookLabel || ""}`) : null,
    kind === "character" && item.roleTag && !item.targetCharId ? el("span", { class: "ak-badge" }, item.roleTag) : null
  );

  const viewSel = kind === "character" ? el("select", {
    class: "select select-sm aka-view-sel",
    "aria-label": `${item.name || "角色"}定妆视角`,
    onChange: (e) => {
      item.portraitView = e.target.value;
      onChange?.();
    },
  }, ...CHAR_VIEW_OPTS.map((v) => el("option", { value: v.key, selected: (item.portraitView || "three_view") === v.key }, v.label))) : null;

  const headerRight = el("div", { class: "row", style: { gap: "4px", alignItems: "center", flexShrink: 0 } },
    viewSel,
    !committing && typeof onRewrite === "function" ? el("button", {
      type: "button",
      class: "btn btn-sm",
      title: "让 AI 重写这一张卡片的细节",
      onClick: () => onRewrite(item),
    }, "✨ 换") : null,
    !committing ? el("button", {
      type: "button",
      class: "btn btn-sm",
      title: isEdit ? "收起编辑" : "原地微调文字",
      onClick: () => {
        if (isEdit) editingIds?.delete(item.tempId);
        else editingIds?.add(item.tempId);
        onRepaint?.();
      },
    }, isEdit ? "完成" : "✎") : null
  );

  let bodyEl;
  if (isEdit) {
    const nIn = el("input", { class: "input input-sm", value: item.name || "", placeholder: "名称" });
    nIn.addEventListener("input", () => {
      item.name = nIn.value;
      onChange?.();
    });
    const dIn = el("textarea", { class: "textarea", rows: "3", placeholder: kind === "character" ? "外貌、发型、服饰与核心特征" : "画面细节描述" });
    dIn.value = kind === "character" ? (item.appearance || "") : (item.description || "");
    dIn.addEventListener("input", () => {
      if (kind === "character") item.appearance = dIn.value;
      else item.description = dIn.value;
      onChange?.();
    });
    bodyEl = el("div", { class: "col", style: { gap: "6px", marginTop: "6px" } }, nIn, dIn);
  } else {
    bodyEl = el("div", { class: "aka-card-desc" }, kind === "character" ? (item.appearance || "") : (item.description || ""));
  }

  let mediaEl = null;
  if (isVisual && (g.status === "queued" || g.status === "running" || g.status === "done" || g.status === "error")) {
    if (g.status === "done" && g.path) {
      mediaEl = el("div", { class: "aka-card-media" },
        el("img", {
          src: localImg(g.path),
          alt: item.name,
          title: "点击放大预览",
          onClick: () => onZoom?.(g.path, item.name, g.runId),
        }),
        el("div", { class: "aka-card-media-actions" },
          el("button", {
            type: "button",
            class: "btn btn-sm",
            title: "放大预览原图",
            onClick: () => onZoom?.(g.path, item.name, g.runId),
          }, "🔍 放大"),
          typeof onRetry === "function"
            ? el("button", { type: "button", class: "btn btn-sm", onClick: () => onRetry(kind, item) }, "↻ 重抽")
            : null,
          typeof onCanvasRefine === "function"
            ? el("button", { type: "button", class: "btn btn-sm", onClick: () => onCanvasRefine(kind, item) }, "🧩 画布精修")
            : null
        )
      );
    } else if (g.status === "error") {
      mediaEl = el("div", { class: "aka-card-status is-error" },
        el("span", null, `⚠️ ${g.error || "生成失败"}`),
        typeof onRetry === "function"
          ? el("button", { type: "button", class: "btn btn-sm", onClick: () => onRetry(kind, item) }, "重试")
          : null
      );
    } else {
      mediaEl = el("div", { class: "aka-card-status is-running" },
        g.status === "queued" ? "⏳ 排队等待生成…" : "🎨 正在绘制定妆图…"
      );
    }
  }

  const refRow = isVisual ? el("div", { class: "aka-card-ref-row" },
    item.refImage
      ? el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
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
              onConfirm: (refs) => { if (refs?.[0]) { item.refImage = refs[0]; onChange?.(); onRepaint?.(); } },
            }),
          }, "更换"),
          el("button", {
            type: "button",
            class: "pc-link-btn",
            style: { fontSize: "11px", color: "var(--muted)" },
            onClick: () => { item.refImage = ""; onChange?.(); onRepaint?.(); },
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
            onConfirm: (refs) => { if (refs?.[0]) { item.refImage = refs[0]; onChange?.(); onRepaint?.(); } },
          }),
        }, "📎 添加参考图（作品 / 本地 / 拖放）")
  ) : null;

  const cardEl = el("div", { class: `aka-draft-card${!isSel ? " is-unchecked" : ""}` },
    el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px" } }, headerLeft, headerRight),
    bodyEl,
    refRow,
    mediaEl
  );
  if (isVisual) {
    let cardDragDepth = 0;
    cardEl.addEventListener("dragenter", (ev) => {
      if (!hasFileTransfer(ev)) return;
      ev.preventDefault();
      ev.stopPropagation();
      cardDragDepth++;
      cardEl.classList.add("is-dragover");
      onSetShellDropVisible?.(false);
    });
    cardEl.addEventListener("dragover", (ev) => {
      if (!hasFileTransfer(ev)) return;
      ev.preventDefault();
      ev.stopPropagation();
      if (ev.dataTransfer) ev.dataTransfer.dropEffect = "copy";
      cardEl.classList.add("is-dragover");
      onSetShellDropVisible?.(false);
    });
    cardEl.addEventListener("dragleave", (ev) => {
      if (!hasFileTransfer(ev)) return;
      ev.stopPropagation();
      cardDragDepth = Math.max(0, cardDragDepth - 1);
      if (cardDragDepth === 0) cardEl.classList.remove("is-dragover");
    });
    cardEl.addEventListener("drop", async (ev) => {
      if (!hasFileTransfer(ev)) return;
      ev.preventDefault();
      ev.stopPropagation();
      cardDragDepth = 0;
      cardEl.classList.remove("is-dragover");
      onDropOutsideReset?.();
      const imgFile = Array.from(ev.dataTransfer?.files || []).find(isImageFile);
      if (!imgFile) {
        toast("请拖入图片文件（PNG / JPG / WebP）");
        return;
      }
      try {
        item.refImage = await readFileAsDataURL(imgFile);
        onChange?.();
        onRepaint?.();
        inkFeedback(`已为「${item.name || "该资产"}」绑定参考图`, { tone: "seal" });
      } catch (err) {
        toast(err?.message || "读取图片失败");
      }
    });
  }
  return cardEl;
}

export const ASSET_ARCHITECT_SESSION_EVENT = "handraw:asset-architect-session";
const ARCHITECT_STORAGE_PREFIX = "handraw.assetArchitect.session.v1:";
const LIVE_SESSIONS = new Map();

function architectSessionKey(targetKit) {
  const isAppend = Boolean(targetKit && !targetKit.isDefaultInbox && targetKit.id);
  return isAppend ? `kit:${targetKit.id}` : "new";
}

function hasArchitectContent(st) {
  if (!st) return false;
  return Boolean(
    st.busy ||
    st.committing ||
    (Array.isArray(st.messages) && st.messages.length > 0) ||
    (Array.isArray(st.pendingImages) && st.pendingImages.length > 0) ||
    String(st.inputDraft || "").trim() ||
    st.draft
  );
}

function sanitizeImageForStorage(src) {
  const s = String(src || "").trim();
  if (!s) return "";
  if (s.startsWith("data:") && s.length > 160000) return "";
  return s;
}

function saveArchitectSnapshot(st) {
  if (!st || !st.sessionKey) return;
  const storageKey = ARCHITECT_STORAGE_PREFIX + st.sessionKey;
  if (!hasArchitectContent(st)) {
    try { localStorage.removeItem(storageKey); } catch {}
    return;
  }
  const sanitizeDraft = (d) => {
    if (!d) return null;
    const cloned = cloneData(d);
    for (const arr of [cloned.characters, cloned.props, cloned.scenes]) {
      (arr || []).forEach((it) => {
        if (it?.refImage) it.refImage = sanitizeImageForStorage(it.refImage);
      });
    }
    return cloned;
  };
  const payload = {
    savedAt: Date.now(),
    messages: (st.messages || []).map((m) => ({
      role: m.role,
      content: m.content || "",
      images: (m.images || []).map(sanitizeImageForStorage).filter(Boolean),
      quickOptions: Array.isArray(m.quickOptions) ? m.quickOptions : [],
    })),
    pendingImages: (st.pendingImages || []).map(sanitizeImageForStorage).filter(Boolean),
    inputDraft: String(st.inputDraft || ""),
    draft: sanitizeDraft(st.draft),
    recommendedStyles: Array.isArray(st.recommendedStyles) ? st.recommendedStyles : [],
    selectedStyleId: st.selectedStyleId || "",
    committedKitId: st.committedKitId || "",
    modelRef: st.modelRef || "",
    imageModelRef: st.imageModelRef || "",
    genState: Array.from((st.genState || new Map()).entries()).map(([k, v]) => [k, {
      status: v?.status || "idle",
      kind: v?.kind || "",
      runId: v?.runId || "",
      path: v?.path || "",
      savedItemId: v?.savedItemId || "",
      error: v?.error || "",
    }]),
  };
  try {
    localStorage.setItem(storageKey, JSON.stringify(payload));
  } catch {
    // Retry without inline images if localStorage quota is tight.
    try {
      payload.pendingImages = [];
      payload.messages = payload.messages.map((m) => ({ ...m, images: [] }));
      localStorage.setItem(storageKey, JSON.stringify(payload));
    } catch {}
  }
}

function loadArchitectSnapshot(key) {
  try {
    const raw = localStorage.getItem(ARCHITECT_STORAGE_PREFIX + key);
    if (!raw) return null;
    const parsed = JSON.parse(raw);
    if (!parsed || typeof parsed !== "object") return null;
    return parsed;
  } catch {
    return null;
  }
}

function notifySessionChanged(st) {
  saveArchitectSnapshot(st);
  try {
    window.dispatchEvent(new CustomEvent(ASSET_ARCHITECT_SESSION_EVENT, {
      detail: { key: st?.sessionKey || "" },
    }));
  } catch {}
}

function stopSessionPolling(st) {
  if (!st) return;
  if (st.pollTimer) { clearInterval(st.pollTimer); st.pollTimer = null; }
  if (typeof st.unsubSSE === "function") { st.unsubSSE(); st.unsubSSE = null; }
}

function clearArchitectSession(st) {
  if (!st) return;
  st.epoch = (st.epoch || 0) + 1;
  stopSessionPolling(st);
  st.busy = false;
  st.committing = false;
  st.messages = [];
  st.pendingImages = [];
  st.inputDraft = "";
  st.draft = null;
  st.recommendedStyles = [];
  st.editingIds = new Set();
  st.genState = new Map();
  st.committedKit = null;
  st.committedKitId = st.isAppend ? (st.targetKit?.id || "") : "";
  st.selectedTargetKitId = "";
  LIVE_SESSIONS.delete(st.sessionKey);
  try { localStorage.removeItem(ARCHITECT_STORAGE_PREFIX + st.sessionKey); } catch {}
  try {
    window.dispatchEvent(new CustomEvent(ASSET_ARCHITECT_SESSION_EVENT, {
      detail: { key: st.sessionKey },
    }));
  } catch {}
}

export function getAssetArchitectSessionSummary(targetKitId = "") {
  const key = String(targetKitId || "").trim() ? `kit:${String(targetKitId).trim()}` : "new";
  const live = LIVE_SESSIONS.get(key);
  if (live && hasArchitectContent(live)) {
    const entries = Array.from((live.genState || new Map()).values());
    const runningCount = entries.filter((g) => g?.status === "running" || g?.status === "queued").length;
    const doneCount = entries.filter((g) => g?.status === "done").length;
    return {
      key,
      hasContent: true,
      busy: Boolean(live.busy),
      committing: Boolean(live.committing || runningCount > 0),
      hasDraft: Boolean(live.draft),
      kitName: live.draft?.kitName || "",
      doneCount,
      runningCount,
    };
  }
  const snap = loadArchitectSnapshot(key);
  if (snap && (snap.draft || (snap.messages && snap.messages.length) || (snap.pendingImages && snap.pendingImages.length) || String(snap.inputDraft || "").trim())) {
    return {
      key,
      hasContent: true,
      busy: false,
      committing: false,
      hasDraft: Boolean(snap.draft),
      kitName: snap.draft?.kitName || "",
      doneCount: 0,
      runningCount: 0,
    };
  }
  return null;
}

function hydrateSessionState(sessionKey, { isAppend, targetKit, modRes, savedImgModel }) {
  const existing = LIVE_SESSIONS.get(sessionKey);
  if (existing) {
    existing.isAppend = isAppend;
    existing.targetKit = targetKit;
    if (!existing.modelRef) existing.modelRef = modRes?.sceneModels?.canvas || modRes?.defaultTextModel || "";
    if (!existing.imageModelRef) existing.imageModelRef = savedImgModel || modRes?.defaultModel || "";
    return { st: existing, restored: hasArchitectContent(existing) };
  }
  const snap = loadArchitectSnapshot(sessionKey);
  const st = {
    sessionKey,
    isAppend,
    targetKit,
    epoch: 0,
    messages: Array.isArray(snap?.messages) ? snap.messages : [],
    pendingImages: Array.isArray(snap?.pendingImages) ? snap.pendingImages : [],
    inputDraft: String(snap?.inputDraft || ""),
    draft: snap?.draft || null,
    recommendedStyles: Array.isArray(snap?.recommendedStyles) ? snap.recommendedStyles : [],
    selectedStyleId: snap?.selectedStyleId || targetKit?.defaultStyleId || "",
    busy: false,
    committing: false,
    committedKitId: snap?.committedKitId || (isAppend ? targetKit.id : ""),
    committedKit: null,
    editingIds: new Set(),
    modelRef: snap?.modelRef || modRes?.sceneModels?.canvas || modRes?.defaultTextModel || "",
    imageModelRef: snap?.imageModelRef || savedImgModel || modRes?.defaultModel || "",
    genState: new Map(),
    pollTimer: null,
    unsubSSE: null,
    checkingStatus: false,
    viewPaint: null,
    viewScrollBottom: null,
    viewPending: null,
    viewOnCommitted: null,
  };
  if (Array.isArray(snap?.genState) && st.draft) {
    const itemById = new Map();
    for (const [kind, arr] of [["character", st.draft.characters], ["prop", st.draft.props], ["scene", st.draft.scenes]]) {
      (arr || []).forEach((it) => { if (it?.tempId) itemById.set(it.tempId, { kind, item: it }); });
    }
    for (const [tempId, g] of snap.genState) {
      if (!tempId || !g) continue;
      const found = itemById.get(tempId);
      st.genState.set(tempId, {
        ...g,
        kind: g.kind || found?.kind || "",
        item: found?.item || null,
      });
    }
  }
  LIVE_SESSIONS.set(sessionKey, st);
  return { st, restored: hasArchitectContent(st) };
}

export async function openAssetArchitect({
  targetKit = null,
  styles = [],
  ctx = null,
  initialPrompt = "",
  initialDraft = null,
  initialImages = [],
  initialNotice = "",
  replaceSession = false,
  hostEl = null,
  onCloseView = null,
  backLabel = "← 返回资产库",
  onCommitted = null,
  onProceedCanvas = null,
  onSwitchManual = null,
  onSkip = null,
  skipLabel = "跳过，直接进画布 →",
} = {}) {
  const isInline = Boolean(hostEl);
  const isAppend = Boolean(targetKit && !targetKit.isDefaultInbox);
  const sessionKey = architectSessionKey(targetKit);
  const [modRes, createMod, kitsRes, layouts] = await Promise.all([
    api("GET", "/api/models").catch(() => ({})),
    import("./create.js").catch(() => ({})),
    isAppend ? Promise.resolve({ items: [] }) : api("GET", "/api/asset-kits").catch(() => ({ items: [] })),
    loadAllLayouts().catch(() => []),
  ]);
  const userKits = (Array.isArray(kitsRes?.items) ? kitsRes.items : []).filter((k) => k && !k.isDefaultInbox && k.id);
  const savedImgModel = readModelPref("asset_architect", "image") || readModelPref("studio", "image") || "";
  let { st, restored } = hydrateSessionState(sessionKey, { isAppend, targetKit, modRes, savedImgModel });
  if (st.selectedTargetKitId === undefined) st.selectedTargetKitId = "";
  st.viewOnCommitted = typeof onCommitted === "function" ? onCommitted : st.viewOnCommitted;

  if (initialDraft && typeof initialDraft === "object") {
    if (replaceSession && !st.committing && !st.busy) {
      clearArchitectSession(st);
      LIVE_SESSIONS.set(sessionKey, st);
      restored = false;
    }
    if (!st.committing && !st.busy && (!restored || replaceSession)) {
      st.draft = normalizeBlueprintDraft(initialDraft);
      if (initialDraft.defaultStyleId && (!st.selectedStyleId || !isAppend)) {
        st.selectedStyleId = initialDraft.defaultStyleId;
      }
      const hasCardRefs = [
        ...(initialDraft.characters || []),
        ...(initialDraft.props || []),
        ...(initialDraft.scenes || []),
      ].some((it) => Boolean(it?.refImage));
      if (Array.isArray(initialImages) && initialImages.length && !hasCardRefs) {
        st.pendingImages = initialImages.filter(Boolean).slice(0, 4);
      }
      if (initialNotice) {
        st.messages = [{
          role: "assistant",
          content: initialNotice,
          images: [],
          quickOptions: ["按当前设定补全细节", "统一换成温暖手绘水彩风", "给主角增加一套日常换装"],
        }];
      }
      restored = true;
      notifySessionChanged(st);
    }
  } else if (Array.isArray(initialImages) && initialImages.length && !restored) {
    st.pendingImages = initialImages.filter(Boolean).slice(0, 4);
  }

  let suppressCloseToast = false;
  let cleanedUp = false;
  let cleanupModal = () => {};
  function closeArchitectView({ silent = false } = {}) {
    if (silent) suppressCloseToast = true;
    if (isInline) {
      cleanupModal();
      if (hostEl) clear(hostEl);
      if (typeof onCloseView === "function") onCloseView();
    } else {
      closeModal();
    }
  }

  function triggerPaint({ scrollBottom = false } = {}) {
    notifySessionChanged(st);
    try { st.viewPaint?.(); } catch {}
    if (scrollBottom) {
      try { st.viewScrollBottom?.(); } catch {}
    }
  }

  function triggerPending() {
    notifySessionChanged(st);
    try { st.viewPending?.(); } catch {}
  }

  function stopPolling() {
    stopSessionPolling(st);
  }

  function getSelectedVisualItems() {
    return getDraftSelectedVisualItems(st.draft);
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
    const myEpoch = st.epoch;
    const rawText = String(textOverride !== null ? textOverride : inputTa.value).trim();
    const imgs = st.pendingImages.slice(0, 4);
    if (!rawText && !imgs.length) return;

    const userDisplay = rawText || `（附带 ${imgs.length} 张参考图）`;
    st.messages.push({ role: "user", content: userDisplay, images: imgs });
    if (textOverride === null) {
      inputTa.value = "";
      st.inputDraft = "";
      autoResizeInput();
    }
    st.pendingImages = [];
    st.busy = true;
    triggerPending();
    triggerPaint({ scrollBottom: true });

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
      if (myEpoch !== st.epoch) return;
      st.messages.push({
        role: "assistant",
        content: res?.reply || "已更新蓝图，请在右侧查看。",
        quickOptions: Array.isArray(res?.quickOptions) ? res.quickOptions : [],
      });
      if (res?.draft) {
        const merged = mergeDraftRefImages(st.draft, normalizeBlueprintDraft(res.draft), imgs);
        st.draft = merged;
        if (merged.defaultStyleId && (!st.selectedStyleId || !isAppend)) {
          st.selectedStyleId = merged.defaultStyleId;
        }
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
      } else if (!st.viewPaint) {
        toast("✨ AI 资产蓝图已生成，点击「继续 AI 工坊」即可查看");
      }
    } catch (e) {
      if (myEpoch !== st.epoch) return;
      st.messages.push({
        role: "assistant",
        content: `抱歉，刚才遇到一点问题：${e?.message || "请求失败"}。你可以点击重试或换一句话说说。`,
        quickOptions: ["重试上一步"],
      });
    } finally {
      if (myEpoch !== st.epoch) return;
      st.busy = false;
      triggerPaint({ scrollBottom: true });
    }
  }

  async function saveDraftMetadataFirst() {
    const draft = st.draft;
    if (!draft) throw new Error("当前没有可保存的蓝图");
    let kitId = st.committedKitId || (!isAppend ? String(st.selectedTargetKitId || "").trim() : "");
    const styleId = st.selectedStyleId || draft.defaultStyleId || "";
    if (!kitId) {
      const created = await api("POST", "/api/asset-kits", {
        name: String(draft.kitName || "").trim() || "未命名资产库",
        summary: draft.summary || "",
        eraSpec: draft.eraSpec || "",
        genre: draft.genre || "",
        defaultStyleId: styleId,
      });
      kitId = created?.kit?.id;
      st.committedKitId = kitId;
      st.committedKit = created?.kit || null;
    } else if (!st.committedKitId) {
      st.committedKitId = kitId;
    }

    // Save selected visual assets (characters, props, scenes).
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
    const myEpoch = st.epoch;
    st.genState.set(item.tempId, { ...g, kind, item, status: "running", runId: "", error: "" });
    triggerPaint();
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
      if (myEpoch !== st.epoch) return;
      if (res?.path) {
        await persistFinishedImage(kitId, kind, item, res.path);
      } else if (res?.runId) {
        st.genState.set(item.tempId, { ...st.genState.get(item.tempId), kind, item, status: "running", runId: res.runId });
        ensureStatusWatcher(kitId);
        triggerPaint();
      } else {
        throw new Error("未返回生成任务 ID");
      }
    } catch (e) {
      if (myEpoch !== st.epoch) return;
      st.genState.set(item.tempId, { ...st.genState.get(item.tempId), kind, item, status: "error", error: e?.message || "生成失败" });
      triggerPaint();
      if (!st._permHandledEpoch || st._permHandledEpoch !== myEpoch) {
        if (maybeHandleGenerationPermissionError(e, {
          stacked: true,
          styles,
          layouts,
          actionLabel: "解锁并重新生成定妆图",
          onRetry: () => { void submitOneVisualItem(kitId, { kind, item }); },
        })) {
          st._permHandledEpoch = myEpoch;
        }
      }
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
    triggerPaint();
  }

  function ensureStatusWatcher(kitId) {
    if (st.pollTimer && st.unsubSSE) return;
    const myEpoch = st.epoch;
    stopPolling();
    const check = async () => {
      if (myEpoch !== st.epoch || st.checkingStatus) return;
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
              triggerPaint();
            }
            const doneKitId = kitId || st.committedKitId;
            if (doneKitId && typeof st.viewOnCommitted === "function") st.viewOnCommitted(doneKitId, { silent: true });
          }
          return;
        }
        const res = await api("POST", "/api/canvas/novel/asset-status", { runIds: pending });
        if (myEpoch !== st.epoch) return;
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
            triggerPaint();
          }
        }
        const stillBusy = Array.from(st.genState.values()).some((g) => g?.status === "running" || g?.status === "queued");
        if (!stillBusy) {
          stopPolling();
          const wasCommitting = st.committing;
          st.committing = false;
          triggerPaint();
          const doneKitId = kitId || st.committedKitId;
          if (doneKitId && typeof st.viewOnCommitted === "function") st.viewOnCommitted(doneKitId, { silent: true });
          if (wasCommitting && !st.viewPaint) {
            toast("✓ AI 资产工坊的全部定妆图已生成并入库");
          }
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
    const myEpoch = st.epoch;
    const visuals = getSelectedVisualItems();
    const styleId = st.selectedStyleId || st.draft.defaultStyleId || "";
    if (generateImages && visuals.length > 0) {
      const checkItems = visuals.map(({ kind, item }) => ({
        style: (kind === "character" && item.styleId) ? item.styleId : styleId,
        layout: kind === "character" && (!item.portraitView || item.portraitView === "three_view" || item.portraitView === "four_view") ? "IP-002" : "",
      }));
      if (preflightGeneratePermissions({
        model: st.imageModelRef || modRes?.defaultModel || "",
        modelRef: st.imageModelRef || modRes?.defaultModel || "",
        items: checkItems,
        styles,
        layouts,
        stacked: true,
        imageCount: visuals.length,
        actionLabel: `解锁并批量生成 ${visuals.length} 张定妆图`,
        onUnlocked: () => { void commitDraft({ generateImages: true }); },
      })) {
        return;
      }
    }

    st.committing = true;
    triggerPaint();
    try {
      const kitId = await saveDraftMetadataFirst();
      if (myEpoch !== st.epoch) return;
      if (!generateImages || visuals.length === 0) {
        st.committing = false;
        inkFeedback("已保存到资产库", { tone: "seal" });
        const cb = st.viewOnCommitted;
        clearArchitectSession(st);
        closeArchitectView({ silent: true });
        if (typeof cb === "function") cb(kitId);
        return;
      }
      // Queue with concurrency = 3.
      const todo = visuals.filter(({ item }) => st.genState.get(item.tempId)?.status !== "done");
      todo.forEach(({ kind, item }) => {
        st.genState.set(item.tempId, { ...st.genState.get(item.tempId), kind, item, status: "queued" });
      });
      triggerPaint();
      ensureStatusWatcher(kitId);
      let cursor = 0;
      const worker = async () => {
        while (cursor < todo.length && myEpoch === st.epoch) {
          const entry = todo[cursor++];
          await submitOneVisualItem(kitId, entry);
        }
      };
      await Promise.all([worker(), worker(), worker()]);
      if (myEpoch !== st.epoch) return;
      // Check if all resolved synchronously.
      const stillRunning = visuals.some(({ item }) => st.genState.get(item.tempId)?.status === "running");
      if (!stillRunning) {
        stopPolling();
        st.committing = false;
        triggerPaint();
        toast("✓ 全部定妆图已生成并锁定到资产库");
        if (typeof st.viewOnCommitted === "function") st.viewOnCommitted(kitId, { silent: true });
      }
    } catch (e) {
      if (myEpoch !== st.epoch) return;
      st.committing = false;
      triggerPaint();
      if (maybeHandleGenerationPermissionError(e, {
        stacked: true,
        styles,
        layouts,
        actionLabel: `解锁并批量生成 ${visuals.length} 张定妆图`,
        onRetry: () => { void commitDraft({ generateImages: true }); },
      })) {
        return;
      }
      toast(e?.message || "保存资产失败", { type: "error" });
    }
  }

  // Persistent composer elements so focus & typing are never lost across repaints.
  const chatScroll = el("div", { class: "aka-chat-scroll" });
  const scrollChatBottom = () => requestAnimationFrame(() => { chatScroll.scrollTop = chatScroll.scrollHeight; });
  const pendingStrip = el("div", { class: "make-image-composer-attachments hidden" });
  const composerHint = el("span", { class: "aka-composer-hint muted" }, "支持拖图或 Ctrl+V 粘贴参考图");
  const inputTa = el("textarea", {
    class: "make-image-composer-subject",
    rows: "2",
    "aria-label": "资产构建描述",
    placeholder: isAppend
      ? `说说想给「${targetKit.name}」补充什么，点左下角 + 添加参考图或直接 Ctrl+V 贴图…`
      : "说说你想创建的 IP 或角色（如：新婚情侣日常漫画），点左下角 + 添加参考图…",
  });
  const supportsFieldSizing = typeof CSS !== "undefined" && typeof CSS.supports === "function" && CSS.supports("field-sizing", "content");
  function autoResizeInput() {
    if (supportsFieldSizing) {
      inputTa.style.height = "";
      return;
    }
    inputTa.style.height = "auto";
    const next = Math.min(160, Math.max(54, inputTa.scrollHeight));
    inputTa.style.height = `${next}px`;
  }
  inputTa.value = st.inputDraft || "";
  autoResizeInput();
  inputTa.addEventListener("input", () => {
    st.inputDraft = inputTa.value;
    autoResizeInput();
    saveArchitectSnapshot(st);
  });
  inputTa.addEventListener("keydown", (e) => {
    if (e.isComposing || e.keyCode === 229) return;
    if (e.key === "Enter" && !e.shiftKey) {
      e.preventDefault();
      void sendMessage();
    }
  });
  async function addPendingImageFiles(fileList) {
    const files = Array.from(fileList || []).filter(isImageFile);
    if (!files.length) {
      toast("请拖入或粘贴图片文件（PNG / JPG / WebP）");
      return 0;
    }
    const room = Math.max(0, 4 - st.pendingImages.length);
    if (room === 0) {
      toast("单轮最多附带 4 张参考图，可先发送或移除后再添加");
      return 0;
    }
    let added = 0;
    for (const f of files.slice(0, room)) {
      try {
        st.pendingImages.push(await readFileAsDataURL(f));
        added++;
      } catch {}
    }
    if (added > 0) {
      renderPendingStrip();
      inputTa.focus({ preventScroll: true });
      if (files.length > room) {
        toast(`已添加 ${added} 张参考图（单轮最多 4 张，已忽略多余图片）`);
      } else {
        inkFeedback(added > 1 ? `已添加 ${added} 张参考图` : "已添加参考图", { tone: "seal" });
      }
    }
    return added;
  }
  function pickReferenceImages() {
    const inlineDataUrls = st.pendingImages.filter((r) => String(r || "").startsWith("data:"));
    const pathRefs = st.pendingImages.filter((r) => r && !String(r).startsWith("data:"));
    const maxPick = Math.max(1, 4 - inlineDataUrls.length);
    if (inlineDataUrls.length >= 4) {
      toast("单轮最多附带 4 张参考图，请先移除一张后再添加");
      return;
    }
    openReferencePickerModal({
      stacked: true,
      currentRefs: pathRefs,
      maxCount: maxPick,
      title: "选择参考图",
      onConfirm: (nextRefs) => {
        st.pendingImages = [...inlineDataUrls, ...(nextRefs || [])].slice(0, 4);
        renderPendingStrip();
        inputTa.focus({ preventScroll: true });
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
    composerHint.textContent = st.pendingImages.length > 0
      ? `已附 ${st.pendingImages.length}/4 张参考图`
      : "支持拖图或 Ctrl+V 粘贴参考图";
    saveArchitectSnapshot(st);
    st.pendingImages.forEach((src, idx) => {
      pendingStrip.appendChild(el("div", { class: "make-image-ref-thumb" },
        el("img", {
          src: src.startsWith("data:") ? src : localImg(src),
          alt: `待发送参考图 ${idx + 1}`,
          title: "点击放大预览",
          style: { cursor: "zoom-in" },
          onClick: () => openMediaLightbox({
            items: st.pendingImages.map((s, i) => ({ path: s, title: `待发送参考图 ${i + 1}` })),
            index: idx,
            title: "待发送参考图",
          }),
        }),
        el("button", {
          type: "button",
          "aria-label": `移除参考图 ${idx + 1}`,
          title: "移除参考图",
          onClick: () => { st.pendingImages.splice(idx, 1); renderPendingStrip(); },
        }, "×")
      ));
    });
  }
  const sendBtn = el("button", { type: "button", class: "btn btn-primary make-image-submit-btn", onClick: () => void sendMessage() }, "发送");
  const modelPickerWrap = el("div", { class: "aka-model-wrap row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } });
  try {
    const mp = createTextModelPicker(modRes, st.modelRef, "canvas", (v) => { st.modelRef = v; }, {
      allowEmpty: true,
      className: "hm-trigger-sm",
      ariaLabel: "资产规划文字模型",
    });
    if (mp?.el) {
      modelPickerWrap.append(el("div", { class: "studio-model-pill is-plan", title: "对话构思与设定规划模型" },
        el("span", { class: "studio-model-pill-tag" }, "文字"),
        mp.el
      ));
    }
  } catch {}
  try {
    if (typeof createMod?.buildGroupedModelSelect === "function") {
      const imgSel = createMod.buildGroupedModelSelect(modRes, st.imageModelRef, {
        className: "studio-model-select",
        ariaLabel: "生图模型",
      });
      imgSel.addEventListener("change", () => {
        st.imageModelRef = imgSel.value;
        writeModelPref("asset_architect", "image", st.imageModelRef);
      });
      modelPickerWrap.append(el("label", { class: "studio-model-pill is-image", title: "定妆图出图渲染模型" },
        el("span", { class: "studio-model-pill-tag" }, "生图"),
        imgSel
      ));
    }
  } catch {}

  const addRefBtn = el("button", {
    type: "button",
    class: "make-image-add-reference",
    title: "选择本地图片、资产库、作品或粘贴参考图（也支持直接 Ctrl/⌘ + V 粘贴）",
    "aria-label": "添加参考图",
    onClick: pickReferenceImages,
  }, "+");

  const composerCard = el("div", { class: "make-image-composer aka-composer-card" },
    pendingStrip,
    inputTa,
    el("div", { class: "make-image-composer-bottom" },
      el("div", { class: "make-image-composer-tools" },
        addRefBtn,
        composerHint
      ),
      el("div", { class: "make-image-composer-actions" }, sendBtn)
    )
  );
  const composer = el("div", { class: "aka-composer-wrap" }, composerCard);

  const rightBody = el("div", { class: "aka-right-body" });
  const rightFoot = el("div", { class: "aka-right-foot" });

  function renderChat() {
    clear(chatScroll);
    const hasDraft = Boolean(st.draft);
    sendBtn.className = hasDraft ? "btn make-image-submit-btn" : "btn btn-primary make-image-submit-btn";
    sendBtn.disabled = st.busy || st.committing;
    sendBtn.textContent = st.busy ? (hasDraft ? "微调中…" : "思考中…") : (hasDraft ? "发送微调" : "发送");

    if (st.messages.length === 0) {
      const starterCards = isAppend ? buildAppendStarterCards(targetKit) : ASSET_STARTER_CARDS;
      chatScroll.appendChild(el("div", { class: "aka-welcome" },
        el("p", { class: "aka-welcome-lead" },
          isAppend
            ? `告诉我你想给「${targetKit.name}」补充什么（新角色、新造型、道具或场景），或直接点下方快捷入口：`
            : "告诉我你想做什么 IP 或资产，我会帮你设计角色外貌、场景、道具并推荐带封面的画风："
        ),
        el("div", { class: "aka-starter-grid" },
          ...starterCards.map((card) => el("button", {
            type: "button",
            class: "aka-starter-card",
            onClick: () => {
              if (card.action === "pick_image") { pickReferenceImages(); return; }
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
        m.role === "assistant"
          ? el("div", { class: "aka-msg-text" }, renderCopilotMarkdown(m.content || ""))
          : el("div", { class: "aka-msg-text" }, m.content)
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

  function renderDraftCard(kind, item) {
    return renderBlueprintCard(kind, item, {
      committing: st.committing,
      editingIds: st.editingIds,
      genEntry: st.genState.get(item.tempId) || {},
      onChange: () => saveArchitectSnapshot(st),
      onRepaint: paintRight,
      onRewrite: (targetItem) => void sendMessage(`请重新设计「${targetItem.name || targetItem.title}」，换一种更有辨识度的方案，其他卡片保持不变`),
      onRetry: (k, targetItem) => void submitOneVisualItem(st.committedKitId, { kind: k, item: targetItem }),
      onZoom: (path, title, runId) => openGeneratedLightbox(path, title, runId),
      onCanvasRefine: (k, targetItem) => {
        stopPolling();
        st.closed = true;
        closeArchitectView({ silent: true });
        ctx?.go?.("canvas", { createAssetForKit: { kitId: st.committedKitId, kind: k, name: targetItem.name, description: targetItem.appearance || targetItem.description, styleId: st.selectedStyleId } });
      },
      onDropOutsideReset: resetModalDragState,
      onSetShellDropVisible: setShellDropVisible,
    });
  }

  function paintRight() {
    clear(rightBody);
    clear(rightFoot);

    if (!st.draft) {
      const emptyWrap = el("div", { class: "aka-right-empty-wrap" });

      if (isAppend && targetKit) {
        const chars = Array.isArray(targetKit.characters) ? targetKit.characters : [];
        const props = Array.isArray(targetKit.props) ? targetKit.props : [];
        const scenes = Array.isArray(targetKit.scenes) ? targetKit.scenes : [];
        const totalExisting = chars.length + props.length + scenes.length;
        const previewItems = [
          ...chars.map((it) => ({ kindLabel: "角色", icon: "👤", name: it.name || "未命名角色", thumb: extractKitItemThumb(it) })),
          ...props.map((it) => ({ kindLabel: "道具", icon: "🗡️", name: it.name || "未命名道具", thumb: extractKitItemThumb(it) })),
          ...scenes.map((it) => ({ kindLabel: "场景", icon: "🏞️", name: it.name || "未命名场景", thumb: extractKitItemThumb(it) })),
        ].slice(0, 6);
        const kitMetaLine = [targetKit.eraSpec, targetKit.summary].filter(Boolean).join(" · ");

        emptyWrap.appendChild(el("div", { class: "aka-kit-overview" },
          el("div", { class: "aka-kit-overview-head" },
            el("div", { class: "aka-kit-overview-title-row" },
              el("span", { class: "aka-kit-overview-badge" }, "当前目标库"),
              el("strong", { class: "aka-kit-overview-name" }, targetKit.name || "未命名资产库")
            ),
            el("div", { class: "aka-kit-overview-stats" },
              el("span", { class: "aka-stat-chip" }, `${chars.length} 角色`),
              el("span", { class: "aka-stat-chip" }, `${props.length} 道具`),
              el("span", { class: "aka-stat-chip" }, `${scenes.length} 场景`)
            )
          ),
          kitMetaLine ? el("p", { class: "aka-kit-overview-meta muted" }, kitMetaLine) : null,
          previewItems.length > 0
            ? el("div", { class: "aka-kit-preview-grid" },
                ...previewItems.map((it) => el("div", { class: "aka-kit-preview-item" },
                  it.thumb
                    ? el("img", { src: localImg(it.thumb), alt: it.name, class: "aka-kit-preview-thumb" })
                    : el("div", { class: "aka-kit-preview-thumb is-placeholder" }, it.icon),
                  el("div", { class: "aka-kit-preview-info" },
                    el("span", { class: "aka-kit-preview-name" }, it.name),
                    el("span", { class: "aka-kit-preview-kind muted" }, it.kindLabel)
                  )
                )),
                totalExisting > previewItems.length
                  ? el("div", { class: "aka-kit-preview-more muted" }, `还有 ${totalExisting - previewItems.length} 项已有设定`)
                  : null
              )
            : el("p", { class: "aka-kit-overview-empty muted" }, "该资产库目前还没有角色、道具或场景设定，从左侧任一快捷入口即可开始补充。")
        ));
      }

      const steps = isAppend
        ? [
            { num: "1", title: "说明要补充的设定", desc: "在左侧选快捷卡、输入需求，或点 + 挂载参考图" },
            { num: "2", title: "预览并微调新增卡片", desc: "确认角色三视图、道具材质或场景空镜，随时增删" },
            { num: "3", title: "批量生成并追加入库", desc: "自动沿用当前库画风，一键并行出图并归档" },
          ]
        : [
            { num: "1", title: "一句话描述或传参考图", desc: "点左侧模板卡、输入设定，或点 + 挂载已有参考图" },
            { num: "2", title: "挑选画风封面并微调蓝图", desc: "角色、道具、场景逐卡拆解，支持勾选与轻点改写" },
            { num: "3", title: "一键批量生成全部定妆图", desc: "后台并行出图并自动建库，随时可进画布开始创作" },
          ];

      emptyWrap.appendChild(el("div", { class: "aka-right-empty" },
        el("div", { class: "aka-empty-head" },
          el("span", { class: "aka-empty-icon", "aria-hidden": "true" }, "🎨"),
          el("div", { class: "aka-empty-title-wrap" },
            el("h3", { class: "aka-empty-title" }, isAppend ? "新增资产蓝图将在这里生成" : "实时资产蓝图将在这里生成"),
            el("p", { class: "aka-empty-sub muted" }, isAppend ? "生成的角色、道具或场景将直接追加到当前资产库，不会覆盖已有设定" : "一角一卡、画风统一，确认后再消耗算力批量出图")
          )
        ),
        el("div", { class: "aka-empty-steps" },
          ...steps.map((s) => el("div", { class: "aka-empty-step" },
            el("span", { class: "aka-empty-step-num" }, s.num),
            el("div", { class: "aka-empty-step-body" },
              el("strong", null, s.title),
              el("span", { class: "muted" }, s.desc)
            )
          ))
        ),
        !isAppend ? el("div", { class: "aka-empty-blueprint-preview", "aria-hidden": "true" },
          el("div", { class: "aka-bp-ghost-card" },
            el("span", { class: "aka-bp-ghost-tag" }, "👤 角色三视图 · 16:9"),
            el("span", { class: "aka-bp-ghost-line" }),
            el("span", { class: "aka-bp-ghost-line is-short" })
          ),
          el("div", { class: "aka-bp-ghost-card" },
            el("span", { class: "aka-bp-ghost-tag" }, "🗡️ 核心道具 · 1:1"),
            el("span", { class: "aka-bp-ghost-line" }),
            el("span", { class: "aka-bp-ghost-line is-short" })
          ),
          el("div", { class: "aka-bp-ghost-card" },
            el("span", { class: "aka-bp-ghost-tag" }, "🏞️ 无人空镜 · 16:9"),
            el("span", { class: "aka-bp-ghost-line" }),
            el("span", { class: "aka-bp-ghost-line is-short" })
          )
        ) : null
      ));

      rightBody.appendChild(emptyWrap);
      return;
    }

    // 1. Visual Style Cover Recommendation Row (zero raw IDs!).
    const styleRow = buildStyleCoverRow({
      styles,
      selectedStyleId: st.selectedStyleId,
      recommendedStyles: st.recommendedStyles,
      onSelect: (id) => {
        st.selectedStyleId = id;
        st.draft.defaultStyleId = id;
        paintRight();
      },
      onOpenAll: openAllStylesPicker,
    });

    rightBody.appendChild(el("div", { class: "aka-sec" },
      el("div", { class: "aka-sec-title" }, "🎨 选择画风（点封面即切换）"),
      styleRow
    ));

    // 2. Kit destination & inline editable kit name (for new kit mode).
    if (!isAppend) {
      const targetLocked = Boolean(st.committedKitId || st.committing);
      const isAppendingExisting = Boolean(st.selectedTargetKitId);
      const destSel = userKits.length > 0 ? el("select", {
        class: "select select-sm abw-target-sel",
        disabled: targetLocked,
        "aria-label": "保存目标资产库",
        onChange: (e) => {
          st.selectedTargetKitId = e.target.value;
          paintRight();
        },
      },
        el("option", { value: "", selected: !isAppendingExisting }, "✨ 新建整套资产库"),
        ...userKits.map((k) => el("option", { value: k.id, selected: st.selectedTargetKitId === k.id }, `📦 追加到「${k.name}」`))
      ) : null;

      const nameInput = !isAppendingExisting ? el("input", {
        class: "input input-sm abw-kit-name-input",
        value: st.draft.kitName || "",
        disabled: targetLocked,
        placeholder: "输入新资产库名称",
        "aria-label": "资产库名称",
      }) : null;
      if (nameInput) {
        nameInput.addEventListener("input", () => {
          st.draft.kitName = nameInput.value;
          saveArchitectSnapshot(st);
        });
      }

      const subLine = [st.draft.summary, st.draft.eraSpec].filter(Boolean).join(" · ");
      rightBody.appendChild(el("div", { class: "aka-kit-banner abw-kit-banner" },
        el("div", { class: "abw-kit-row" },
          destSel,
          nameInput || el("strong", { style: { fontSize: "13.5px" } }, `📦 追加到「${userKits.find((k) => k.id === st.selectedTargetKitId)?.name || "已有资产库"}」`)
        ),
        subLine ? el("span", { class: "muted", style: { fontSize: "12px" } }, subLine) : null
      ));
    }

    // 3. Visual asset sections only (#859).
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

    // 4. Footer actions.
    const visuals = getSelectedVisualItems();
    const doneCnt = visuals.filter(({ item }) => st.genState.get(item.tempId)?.status === "done").length;
    const allVisualsDone = visuals.length > 0 && doneCnt === visuals.length && Boolean(st.committedKitId) && !st.committing;

    const summaryTxt = `已选 ${(st.draft.characters || []).filter((c) => c.selected !== false).length} 角色 · ${(st.draft.props || []).filter((p) => p.selected !== false).length} 道具 · ${(st.draft.scenes || []).filter((s) => s.selected !== false).length} 场景`;

    rightFoot.appendChild(el("span", { class: "muted", style: { fontSize: "12px" } },
      st.committing ? `⏳ 正在并行生成定妆图 (${doneCnt}/${visuals.length})…` : summaryTxt
    ));

    if (allVisualsDone) {
      const doneKitId = st.committedKitId;
      rightFoot.appendChild(el("div", { class: "row", style: { gap: "8px" } },
        el("button", { type: "button", class: "btn btn-sm", onClick: () => {
          clearArchitectSession(st);
          closeArchitectView({ silent: true });
          if (typeof onCommitted === "function") onCommitted(doneKitId);
        } }, "查看资产库"),
        el("button", {
          type: "button",
          class: "btn btn-primary btn-sm",
          onClick: () => {
            clearArchitectSession(st);
            closeArchitectView({ silent: true });
            if (typeof onProceedCanvas === "function") onProceedCanvas(doneKitId);
            else ctx?.go?.("canvas", { openAssetKitId: doneKitId });
          },
        }, typeof onProceedCanvas === "function" ? "✨ 进入画布转漫画 →" : "✨ 去画布创作")
      ));
    } else {
      rightFoot.appendChild(el("div", { class: "row", style: { gap: "8px" } },
        el("button", {
          type: "button",
          class: "btn btn-sm",
          disabled: st.committing || st.busy || visuals.length === 0,
          onClick: () => void commitDraft({ generateImages: false }),
        }, "先只存设定"),
        el("button", {
          type: "button",
          class: "btn btn-primary",
          disabled: st.committing || st.busy || visuals.length === 0,
          onClick: () => void commitDraft({ generateImages: true }),
        }, st.committing ? `⏳ 生成中 (${doneCnt}/${visuals.length})…` : `✨ 一键入库并批量生成 (${visuals.length})`)
      ));
    }
  }

  const topRightActions = el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } });
  function renderTopRightActions() {
    clear(topRightActions);
    if (st.committing) {
      topRightActions.appendChild(el("span", {
        class: "muted",
        style: { fontSize: "11.5px" },
        title: "关闭弹窗后定妆图会在后台继续生成并入库，可随时重新打开工坊查看进度",
      }, "⚡ 可安全关闭，后台继续生成"));
    } else if (hasArchitectContent(st) && !st.busy) {
      topRightActions.appendChild(el("button", {
        type: "button",
        class: "btn btn-sm",
        title: "清空当前对话与蓝图草稿，重新开始构建",
        onClick: () => {
          clearArchitectSession(st);
          LIVE_SESSIONS.set(sessionKey, st);
          inputTa.value = "";
          autoResizeInput();
          renderPendingStrip();
          paint();
          inputTa.focus({ preventScroll: true });
          inkFeedback("已清空当前工坊草稿", { tone: "ink" });
        },
      }, "清空重来"));
    }
    if (typeof onSkip === "function") {
      topRightActions.appendChild(el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => {
          closeArchitectView({ silent: true });
          onSkip();
        },
      }, skipLabel));
    }
    if (typeof onSwitchManual === "function") {
      topRightActions.appendChild(el("button", {
        type: "button",
        class: "btn btn-sm",
        disabled: st.committing,
        title: st.committing
          ? "定妆图正在生成中，可直接返回资产库让后台继续完成"
          : "切到手动表单（会自动保留当前工坊进度，随时可点「切回 AI 工坊」恢复）",
        onClick: () => {
          st.inputDraft = inputTa.value;
          notifySessionChanged(st);
          closeArchitectView({ silent: true });
          onSwitchManual();
        },
      }, "切换到手动表单"));
    }
  }

  function paint() {
    renderChat();
    paintRight();
    renderTopRightActions();
  }

  const topBar = el("div", { class: "aka-topbar" },
    el("div", { class: "row", style: { gap: "10px", alignItems: "center", flexWrap: "wrap" } },
      isInline
        ? el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => closeArchitectView(),
          }, backLabel)
        : null,
      isInline ? el("strong", { style: { fontSize: "14.5px" } }, "✨ AI 资产构建工坊") : null,
      el("span", { class: "ak-badge" }, isAppend ? `追加到「${targetKit.name}」` : "新建整套资产库"),
      modelPickerWrap
    ),
    topRightActions
  );

  const dropOverlay = el("div", { class: "aka-drop-overlay", hidden: true, "aria-hidden": "true" },
    el("div", { class: "aka-drop-overlay-card" },
      el("span", { class: "aka-drop-overlay-ico" }, "🖼️"),
      el("strong", null, "松开鼠标，将图片添加为资产参考图"),
      el("span", { class: "muted", style: { fontSize: "12px" } }, "支持单轮最多 4 张；直接拖到右侧具体卡片上可为该资产单独绑图")
    )
  );
  let modalDragDepth = 0;
  function setShellDropVisible(show) {
    dropOverlay.hidden = !show;
    shell.classList.toggle("is-dragover", Boolean(show));
  }
  function resetModalDragState() {
    modalDragDepth = 0;
    setShellDropVisible(false);
  }

  const shell = el("div", { class: "aka-shell" + (isInline ? " is-fullscreen" : "") },
    topBar,
    el("div", { class: "aka-split" },
      el("div", { class: "aka-left" }, chatScroll, composer),
      el("div", { class: "aka-right" }, rightBody, rightFoot)
    ),
    dropOverlay
  );

  const dropAc = new AbortController();
  cleanupModal = () => {
    if (cleanedUp) return;
    cleanedUp = true;
    st.inputDraft = inputTa.value;
    st.viewPaint = null;
    st.viewScrollBottom = null;
    st.viewPending = null;
    resetModalDragState();
    dropAc.abort();
    notifySessionChanged(st);
    if (!suppressCloseToast) {
      if (st.busy || st.committing) {
        toast("AI 资产构建工坊已转入后台继续运行，点击「回到 AI 工坊」可随时查看进度");
      } else if (hasArchitectContent(st)) {
        toast("已自动暂存当前对话与资产蓝图，重新打开工坊即可继续");
      }
    }
  };

  st.viewPaint = paint;
  st.viewScrollBottom = scrollChatBottom;
  st.viewPending = renderPendingStrip;

  let dropHost = shell;
  if (isInline) {
    clear(hostEl);
    hostEl.appendChild(shell);
    dropHost = hostEl;
  } else {
    const dlg = showModal("✨ AI 资产构建工坊", shell, [], {
      className: "modal-asset-architect",
      onClose: cleanupModal,
    });
    dropHost = dlg || shell;
  }
  const sig = { signal: dropAc.signal };
  dropHost.addEventListener("dragenter", (ev) => {
    if (!hasFileTransfer(ev)) return;
    ev.preventDefault();
    ev.stopPropagation();
    modalDragDepth++;
    setShellDropVisible(true);
  }, sig);
  dropHost.addEventListener("dragover", (ev) => {
    if (!hasFileTransfer(ev)) return;
    ev.preventDefault();
    ev.stopPropagation();
    if (ev.dataTransfer) ev.dataTransfer.dropEffect = "copy";
    if (modalDragDepth === 0) modalDragDepth = 1;
    setShellDropVisible(true);
  }, sig);
  dropHost.addEventListener("dragleave", (ev) => {
    if (!hasFileTransfer(ev)) return;
    ev.stopPropagation();
    modalDragDepth = Math.max(0, modalDragDepth - 1);
    if (modalDragDepth === 0) setShellDropVisible(false);
  }, sig);
  dropHost.addEventListener("drop", (ev) => {
    if (!hasFileTransfer(ev)) return;
    ev.preventDefault();
    ev.stopPropagation();
    resetModalDragState();
    const files = ev.dataTransfer?.files;
    if (files && files.length) void addPendingImageFiles(files);
  }, sig);
  dropHost.addEventListener("paste", (ev) => {
    const items = Array.from(ev.clipboardData?.items || []);
    const imgFiles = items
      .filter((it) => it.type && it.type.startsWith("image/"))
      .map((it) => it.getAsFile())
      .filter(Boolean);
    if (!imgFiles.length) return;
    ev.preventDefault();
    void addPendingImageFiles(imgFiles);
  }, sig);

  // Resume status watcher if any generation task is still active from a previous modal view.
  const hasRunningGen = Array.from(st.genState.values()).some((g) => g?.status === "running" || g?.status === "queued");
  if ((st.committing || hasRunningGen) && st.committedKitId) {
    ensureStatusWatcher(st.committedKitId);
  }

  renderPendingStrip();
  paint();
  const seedPrompt = String(initialPrompt || "").trim();
  if (seedPrompt && !restored) {
    void sendMessage(seedPrompt);
  } else {
    if (seedPrompt && restored && !st.inputDraft.trim()) {
      const alreadyFirst = st.messages?.[0]?.role === "user" && st.messages[0].content === seedPrompt;
      if (!alreadyFirst) {
        inputTa.value = seedPrompt;
        st.inputDraft = seedPrompt;
        autoResizeInput();
      }
    }
    if (restored) {
      scrollChatBottom();
    }
    setTimeout(() => inputTa.focus({ preventScroll: true }), 60);
  }

  return {
    dispose: () => {
      suppressCloseToast = true;
      cleanupModal();
    },
  };
}

/**
 * Reusable embedded Asset Blueprint Workbench (#901).
 * Shared by Inspiration Remix ("提取角色资产") and any host panel that already has an extracted draft.
 * Synchronous return `{ dispose(), getDraft() }`; hydrates kits/styles/models asynchronously.
 */
export function mountAssetBlueprintWorkbench(hostEl, {
  initialDraft,
  ctx = null,
  styles = null,
  primary = true,
  onDraftChange = null,
  onCommitted = null,
  onFallbackCreate = null,
} = {}) {
  let disposed = false;
  const draft = normalizeBlueprintDraft(initialDraft);
  const st = {
    epoch: 0,
    draft,
    styles: Array.isArray(styles) && styles.length ? [...styles] : [],
    layouts: Array.isArray(cachedArchitectLayouts) ? [...cachedArchitectLayouts] : [],
    userKits: [],
    targetKitId: "",
    selectedStyleId: draft.defaultStyleId || "",
    recommendedStyles: [],
    modRes: {},
    createMod: null,
    modelRef: "",
    imageModelRef: readModelPref("asset_architect", "image") || readModelPref("studio", "image") || "",
    editingIds: new Set(),
    genState: new Map(),
    committedKitId: "",
    committedKit: null,
    savedMetadataOnly: false,
    notifiedGeneratedDone: false,
    committing: false,
    refining: false,
    refineOpen: false,
    refineReply: "",
    refineHistory: [],
    pollTimer: null,
    unsubSSE: null,
    checkingStatus: false,
  };

  function emitDraftChange() {
    if (disposed) return;
    if (typeof onDraftChange === "function") {
      try { onDraftChange(st.draft); } catch {}
    }
  }

  function stopPolling() {
    if (st.pollTimer) { clearInterval(st.pollTimer); st.pollTimer = null; }
    if (typeof st.unsubSSE === "function") { st.unsubSSE(); st.unsubSSE = null; }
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

  function openAllStylesPicker() {
    openResourceDialog({
      title: "画风",
      items: st.styles,
      selected: st.selectedStyleId,
      onSelect: (id) => {
        st.selectedStyleId = String(id || "").trim();
        if (st.draft) st.draft.defaultStyleId = st.selectedStyleId;
        emitDraftChange();
        paint();
      },
      kind: "style",
      createKind: "style",
      allowRandom: true,
      empty: "",
    });
  }

  async function runAiRefine(instructionText) {
    const text = String(instructionText || "").trim();
    if (!text || st.refining || st.committing || disposed) return;
    const myEpoch = st.epoch;
    st.refining = true;
    st.refineReply = "";
    paint();
    try {
      const nextHistory = [...st.refineHistory, { role: "user", content: text }].slice(-8);
      if (st.draft && st.selectedStyleId) st.draft.defaultStyleId = st.selectedStyleId;
      const res = await api("POST", "/api/asset-kits/architect", {
        messages: nextHistory,
        images: [],
        targetKitId: st.targetKitId || "",
        currentDraft: st.draft,
        modelRef: st.modelRef || "",
      });
      if (disposed || myEpoch !== st.epoch) return;
      st.refineHistory = [...nextHistory, { role: "assistant", content: res?.reply || "已按你的要求更新蓝图。" }].slice(-8);
      st.refineReply = res?.reply || "已按你的要求更新蓝图设定。";
      if (res?.draft) {
        const merged = mergeDraftRefImages(st.draft, normalizeBlueprintDraft(res.draft), []);
        st.draft = merged;
        if (merged.defaultStyleId && !st.selectedStyleId) {
          st.selectedStyleId = merged.defaultStyleId;
        }
        emitDraftChange();
      }
      if (Array.isArray(res?.recommendedStyles) && res.recommendedStyles.length) {
        st.recommendedStyles = res.recommendedStyles;
      }
      if (res?.degraded) {
        toast("AI 暂不可用，请直接点卡片上的 ✎ 手动微调", { type: "warn" });
      } else {
        inkFeedback("已应用 AI 微调", { tone: "seal" });
      }
    } catch (e) {
      if (disposed || myEpoch !== st.epoch) return;
      st.refineReply = `微调失败：${e?.message || "请求失败"}`;
      toast(e?.message || "AI 微调失败", { type: "error" });
    } finally {
      if (!disposed && myEpoch === st.epoch) {
        st.refining = false;
        paint();
      }
    }
  }

  async function saveDraftMetadataFirst() {
    const curDraft = st.draft;
    if (!curDraft) throw new Error("当前没有可保存的资产蓝图");
    let kitId = st.committedKitId || String(st.targetKitId || "").trim();
    const styleId = st.selectedStyleId || curDraft.defaultStyleId || "";
    if (!kitId) {
      const created = await api("POST", "/api/asset-kits", {
        name: String(curDraft.kitName || "").trim() || "未命名资产库",
        summary: curDraft.summary || "",
        eraSpec: curDraft.eraSpec || "",
        genre: curDraft.genre || "",
        defaultStyleId: styleId,
      });
      kitId = created?.kit?.id;
      st.committedKitId = kitId;
      st.committedKit = created?.kit || null;
    } else if (!st.committedKitId) {
      st.committedKitId = kitId;
    }

    for (const ch of (curDraft.characters || [])) {
      if (ch.selected === false) continue;
      const g = st.genState.get(ch.tempId) || {};
      if (g.savedItemId) continue;
      const res = await api("POST", `/api/asset-kits/${encodeURIComponent(kitId)}/items`, {
        kind: "character",
        lookMode: "update",
        lookLabel: ch.lookLabel || "",
        styleId: ch.styleId || styleId,
        character: {
          id: "",
          name: ch.name,
          roleTag: ch.roleTag || "",
          baseFeatures: ch.baseFeatures || "",
          appearance: ch.appearance || "",
          scope: ch.scope || "core",
        },
      });
      st.committedKit = res?.kit || st.committedKit;
      st.genState.set(ch.tempId, { ...g, status: g.status || "idle", savedItemId: res?.itemId || "" });
    }
    for (const pr of (curDraft.props || [])) {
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
    for (const sc of (curDraft.scenes || [])) {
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
    return kitId;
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
    } catch {
      st.genState.set(item.tempId, { ...g, status: "done", path: imgPath });
    }
    if (!disposed) paint();
  }

  async function submitOneVisualItem(kitId, { kind, item }) {
    if (disposed) return;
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
    }
    const myEpoch = st.epoch;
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
        eraSpec: st.draft?.eraSpec || "",
        worldSummary: st.draft?.summary || "",
        style: styleId,
        layout,
        ratio,
        modelRef: st.imageModelRef || "",
        wait: false,
      });
      if (disposed || myEpoch !== st.epoch) return;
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
      if (disposed || myEpoch !== st.epoch) return;
      st.genState.set(item.tempId, { ...st.genState.get(item.tempId), kind, item, status: "error", error: e?.message || "生成失败" });
      paint();
      if (!st._permHandledEpoch || st._permHandledEpoch !== myEpoch) {
        if (maybeHandleGenerationPermissionError(e, {
          stacked: true,
          styles: st.styles,
          layouts: st.layouts,
          actionLabel: "解锁并重新生成定妆图",
          onRetry: () => { void submitOneVisualItem(kitId, { kind, item }); },
        })) {
          st._permHandledEpoch = myEpoch;
        }
      }
    }
  }

  function notifyGeneratedComplete(kitId) {
    if (st.notifiedGeneratedDone || !kitId) return;
    st.notifiedGeneratedDone = true;
    toast("✓ 全部定妆图已生成并锁定到资产库");
    if (typeof onCommitted === "function") {
      try { onCommitted(kitId, { generated: true }); } catch {}
    }
  }

  function ensureStatusWatcher(kitId) {
    if (disposed || (st.pollTimer && st.unsubSSE)) return;
    const myEpoch = st.epoch;
    stopPolling();
    const check = async () => {
      if (disposed || myEpoch !== st.epoch || st.checkingStatus) return;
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
            const visuals = getDraftSelectedVisualItems(st.draft);
            const allDone = visuals.length > 0 && visuals.every(({ item }) => st.genState.get(item.tempId)?.status === "done");
            if (allDone) notifyGeneratedComplete(kitId || st.committedKitId);
          }
          return;
        }
        const res = await api("POST", "/api/canvas/novel/asset-status", { runIds: pending });
        if (disposed || myEpoch !== st.epoch) return;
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
          st.committing = false;
          paint();
          const visuals = getDraftSelectedVisualItems(st.draft);
          const allDone = visuals.length > 0 && visuals.every(({ item }) => st.genState.get(item.tempId)?.status === "done");
          if (allDone) notifyGeneratedComplete(kitId || st.committedKitId);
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
    if (!st.draft || st.committing || st.refining || disposed) return;
    const myEpoch = st.epoch;
    const visuals = getDraftSelectedVisualItems(st.draft);
    if (!visuals.length) {
      toast("请至少勾选 1 个角色、道具或场景");
      return;
    }
    const styleId = st.selectedStyleId || st.draft.defaultStyleId || "";
    if (generateImages && visuals.length > 0) {
      if (!st.layouts.length) {
        st.layouts = await loadAllLayouts().catch(() => []);
      }
      const checkItems = visuals.map(({ kind, item }) => ({
        style: (kind === "character" && item.styleId) ? item.styleId : styleId,
        layout: kind === "character" && (!item.portraitView || item.portraitView === "three_view" || item.portraitView === "four_view") ? "IP-002" : "",
      }));
      if (preflightGeneratePermissions({
        model: st.imageModelRef || st.modRes?.defaultModel || "",
        modelRef: st.imageModelRef || st.modRes?.defaultModel || "",
        items: checkItems,
        styles: st.styles,
        layouts: st.layouts,
        stacked: true,
        imageCount: visuals.length,
        actionLabel: `解锁并批量生成 ${visuals.length} 张定妆图`,
        onUnlocked: () => { void commitDraft({ generateImages: true }); },
      })) {
        return;
      }
    }

    st.committing = true;
    st.notifiedGeneratedDone = false;
    paint();
    try {
      const kitId = await saveDraftMetadataFirst();
      if (disposed || myEpoch !== st.epoch) return;
      if (!generateImages) {
        st.committing = false;
        st.savedMetadataOnly = true;
        inkFeedback("已保存设定到资产库", { tone: "seal" });
        paint();
        if (typeof onCommitted === "function") {
          try { onCommitted(kitId, { generated: false }); } catch {}
        }
        return;
      }
      const todo = visuals.filter(({ item }) => st.genState.get(item.tempId)?.status !== "done");
      todo.forEach(({ kind, item }) => {
        st.genState.set(item.tempId, { ...st.genState.get(item.tempId), kind, item, status: "queued" });
      });
      paint();
      ensureStatusWatcher(kitId);
      let cursor = 0;
      const worker = async () => {
        while (cursor < todo.length && !disposed && myEpoch === st.epoch) {
          const entry = todo[cursor++];
          await submitOneVisualItem(kitId, entry);
        }
      };
      await Promise.all([worker(), worker(), worker()]);
      if (disposed || myEpoch !== st.epoch) return;
      const stillRunning = visuals.some(({ item }) => {
        const s = st.genState.get(item.tempId)?.status;
        return s === "running" || s === "queued";
      });
      if (!stillRunning) {
        stopPolling();
        st.committing = false;
        paint();
        const allDone = visuals.every(({ item }) => st.genState.get(item.tempId)?.status === "done");
        if (allDone) notifyGeneratedComplete(kitId);
      }
    } catch (e) {
      if (disposed || myEpoch !== st.epoch) return;
      st.committing = false;
      paint();
      if (maybeHandleGenerationPermissionError(e, {
        stacked: true,
        styles: st.styles,
        layouts: st.layouts,
        actionLabel: `解锁并批量生成 ${visuals.length} 张定妆图`,
        onRetry: () => { void commitDraft({ generateImages: true }); },
      })) {
        return;
      }
      toast(e?.message || "保存资产失败", { type: "error" });
    }
  }

  // Persistent refine textarea so typing isn't interrupted across repaints.
  const refineTa = el("textarea", {
    class: "textarea abw-refine-input",
    rows: "2",
    placeholder: "一句话微调蓝图，如：把主角发型改成马尾 / 再加一个古风茶壶道具（Enter 发送）",
  });
  refineTa.addEventListener("keydown", (e) => {
    if (e.isComposing || e.keyCode === 229) return;
    if (e.key === "Enter" && !e.shiftKey) {
      e.preventDefault();
      const val = refineTa.value.trim();
      if (!val) return;
      refineTa.value = "";
      void runAiRefine(val);
    }
  });

  const shell = el("div", { class: "abw-shell" });
  const bodyWrap = el("div", { class: "abw-body" });
  const refineDrawer = el("div", { class: "abw-refine-drawer hidden" });
  const footWrap = el("div", { class: "abw-footer" });
  const stickyFoot = el("div", { class: "abw-sticky-foot" }, refineDrawer, footWrap);
  shell.append(bodyWrap, stickyFoot);
  if (hostEl) {
    clear(hostEl);
    hostEl.appendChild(shell);
  }

  function renderRefineDrawer() {
    clear(refineDrawer);
    refineDrawer.classList.toggle("hidden", !st.refineOpen);
    if (!st.refineOpen) return;

    const quickChips = ["补全外貌与服饰细节", "给主角增加一套日常换装", "补充一个匹配场景"];
    const sendRefineBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      disabled: st.refining || st.committing,
      onClick: () => {
        const val = refineTa.value.trim();
        if (!val) { refineTa.focus(); return; }
        refineTa.value = "";
        void runAiRefine(val);
      },
    }, st.refining ? "微调中…" : "应用微调");

    const topHead = el("div", { class: "abw-refine-head" },
      el("span", { class: "abw-refine-title" }, "✨ AI 微调设定（不离开当前页）"),
      el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => { st.refineOpen = false; renderRefineDrawer(); renderFooter(); },
      }, "收起")
    );

    const chipsRow = el("div", { class: "abw-refine-chips" },
      ...quickChips.map((chip) => el("button", {
        type: "button",
        class: "aka-quick-opt",
        disabled: st.refining || st.committing,
        onClick: () => void runAiRefine(chip),
      }, chip))
    );

    const actionRow = el("div", { class: "abw-refine-actions" },
      st.refineReply
        ? el("span", { class: "abw-refine-reply muted" }, st.refineReply)
        : el("span", { class: "muted", style: { fontSize: "11.5px" } }, "支持增删角色、道具、场景或修改外貌与画风"),
      sendRefineBtn
    );

    refineDrawer.append(topHead, chipsRow, refineTa, actionRow);
  }

  function renderFooter() {
    clear(footWrap);
    const visuals = getDraftSelectedVisualItems(st.draft);
    const doneCnt = visuals.filter(({ item }) => st.genState.get(item.tempId)?.status === "done").length;
    const allVisualsDone = visuals.length > 0 && doneCnt === visuals.length && Boolean(st.committedKitId) && !st.committing;
    const charCnt = (st.draft.characters || []).filter((c) => c.selected !== false).length;
    const propCnt = (st.draft.props || []).filter((p) => p.selected !== false).length;
    const sceneCnt = (st.draft.scenes || []).filter((s) => s.selected !== false).length;
    const summaryTxt = st.committing
      ? `⏳ 正在并行生成定妆图 (${doneCnt}/${visuals.length})…`
      : `已选 ${charCnt} 角色 · ${propCnt} 道具 · ${sceneCnt} 场景`;

    const leftSide = el("div", { class: "abw-foot-left" },
      el("span", { class: "abw-foot-summary muted" }, summaryTxt),
      el("button", {
        type: "button",
        class: "btn btn-sm" + (st.refineOpen ? " btn-accent-soft" : ""),
        disabled: st.committing,
        onClick: () => {
          st.refineOpen = !st.refineOpen;
          renderRefineDrawer();
          renderFooter();
          if (st.refineOpen) setTimeout(() => refineTa.focus(), 30);
        },
      }, st.refineOpen ? "✨ 收起微调" : "✨ AI 微调"),
      typeof onFallbackCreate === "function"
        ? el("button", {
            type: "button",
            class: "btn btn-sm",
            disabled: st.committing,
            title: "携带角色描述与参考图直接前往生图工作台",
            onClick: () => onFallbackCreate(),
          }, "🚀 去生图台")
        : null
    );

    const rightSide = el("div", { class: "abw-foot-right" });
    const primaryClass = primary ? "btn btn-primary" : "btn btn-accent-soft";
    if (allVisualsDone) {
      const doneKitId = st.committedKitId;
      rightSide.append(
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => ctx?.go?.("asset-kits", { kitId: doneKitId }),
        }, "查看资产库"),
        el("button", {
          type: "button",
          class: primary ? "btn btn-primary btn-sm" : "btn btn-accent-soft btn-sm",
          onClick: () => ctx?.go?.("canvas", { openAssetKitId: doneKitId }),
        }, "✨ 去画布创作")
      );
    } else {
      if (st.savedMetadataOnly && st.committedKitId) {
        rightSide.append(
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => ctx?.go?.("asset-kits", { kitId: st.committedKitId }),
          }, "✓ 查看已存资产库")
        );
      } else {
        rightSide.append(
          el("button", {
            type: "button",
            class: "btn btn-sm",
            disabled: st.committing || st.refining || visuals.length === 0,
            onClick: () => void commitDraft({ generateImages: false }),
          }, "先只存设定")
        );
      }
      rightSide.append(
        el("button", {
          type: "button",
          class: primaryClass,
          disabled: st.committing || st.refining || visuals.length === 0,
          onClick: () => void commitDraft({ generateImages: true }),
        }, st.committing ? `⏳ 生成中 (${doneCnt}/${visuals.length})…` : `✨ 一键入库并批量生成 (${visuals.length})`)
      );
    }

    footWrap.append(leftSide, rightSide);
  }

  function paint() {
    if (disposed) return;
    clear(bodyWrap);

    // 1. Target Asset Kit Selector + Inline Editable Kit Name
    const targetLocked = Boolean(st.committedKitId || st.committing);
    const isAppendingExisting = Boolean(st.targetKitId);
    const targetSel = el("select", {
      class: "select select-sm abw-target-sel",
      disabled: targetLocked,
      "aria-label": "保存目标资产库",
      onChange: (e) => {
        st.targetKitId = e.target.value;
        paint();
      },
    },
      el("option", { value: "", selected: !isAppendingExisting }, "✨ 新建整套资产库"),
      ...st.userKits.map((k) => el("option", { value: k.id, selected: st.targetKitId === k.id }, `📦 追加到「${k.name}」`))
    );

    const nameIn = !isAppendingExisting ? el("input", {
      class: "input input-sm abw-kit-name-input",
      value: st.draft.kitName || "",
      disabled: targetLocked,
      placeholder: "输入新资产库名称",
      "aria-label": "资产库名称",
    }) : null;
    if (nameIn) {
      nameIn.addEventListener("input", () => {
        st.draft.kitName = nameIn.value;
        emitDraftChange();
      });
    }

    const subLine = [st.draft.summary, st.draft.eraSpec].filter(Boolean).join(" · ");
    bodyWrap.appendChild(el("div", { class: "aka-kit-banner abw-kit-banner" },
      el("div", { class: "abw-kit-row" },
        targetSel,
        nameIn || el("span", { class: "abw-append-hint muted" }, `将追加到「${st.userKits.find((k) => k.id === st.targetKitId)?.name || "已选资产库"}」`)
      ),
      subLine ? el("span", { class: "muted", style: { fontSize: "12px" } }, subLine) : null
    ));

    // 2. Visual Style Cover Row + Image Model Selector
    let imgModelNode = null;
    if (typeof st.createMod?.buildGroupedModelSelect === "function") {
      try {
        const imgSel = st.createMod.buildGroupedModelSelect(st.modRes, st.imageModelRef, { ariaLabel: "生图模型" });
        imgSel.classList.add("select-sm", "abw-img-model-sel");
        imgSel.disabled = st.committing;
        imgSel.addEventListener("change", () => {
          st.imageModelRef = imgSel.value;
          writeModelPref("asset_architect", "image", st.imageModelRef);
        });
        imgModelNode = el("div", { class: "abw-model-box" },
          el("span", { class: "muted", style: { fontSize: "11px" } }, "生图模型"),
          imgSel
        );
      } catch {}
    }

    const styleRow = buildStyleCoverRow({
      styles: st.styles,
      selectedStyleId: st.selectedStyleId,
      recommendedStyles: st.recommendedStyles,
      onSelect: (id) => {
        st.selectedStyleId = id;
        st.draft.defaultStyleId = id;
        emitDraftChange();
        paint();
      },
      onOpenAll: openAllStylesPicker,
    });

    bodyWrap.appendChild(el("div", { class: "aka-sec" },
      el("div", { class: "abw-sec-head" },
        el("span", { class: "aka-sec-title" }, "🎨 选择画风（点封面即切换）"),
        imgModelNode
      ),
      styleRow
    ));

    // 3. Multi-character independent cards + Props + Scenes
    const addSec = (title, kind, list) => {
      if (!Array.isArray(list) || list.length === 0) return;
      bodyWrap.appendChild(el("div", { class: "aka-sec" },
        el("div", { class: "aka-sec-title" }, `${title} (${list.length})`),
        el("div", { class: "col", style: { gap: "8px" } }, ...list.map((it) => renderBlueprintCard(kind, it, {
          committing: st.committing,
          editingIds: st.editingIds,
          genEntry: st.genState.get(it.tempId) || {},
          onChange: emitDraftChange,
          onRepaint: paint,
          onRewrite: (targetItem) => {
            st.refineOpen = true;
            void runAiRefine(`请重新设计「${targetItem.name}」，补充更鲜明的外貌与细节特征，其他卡片保持不变`);
          },
          onRetry: (k, targetItem) => void submitOneVisualItem(st.committedKitId, { kind: k, item: targetItem }),
          onZoom: (path, titleText, runId) => openGeneratedLightbox(path, titleText, runId),
          onCanvasRefine: (k, targetItem) => {
            stopPolling();
            ctx?.go?.("canvas", {
              createAssetForKit: {
                kitId: st.committedKitId,
                kind: k,
                name: targetItem.name,
                description: targetItem.appearance || targetItem.description,
                styleId: st.selectedStyleId,
              },
            });
          },
        })))
      ));
    };
    addSec("👤 角色（一角一卡）", "character", st.draft.characters);
    addSec("🗡️ 道具", "prop", st.draft.props);
    addSec("🏞️ 场景（无人空镜）", "scene", st.draft.scenes);

    const totalCards = (st.draft.characters?.length || 0) + (st.draft.props?.length || 0) + (st.draft.scenes?.length || 0);
    if (totalCards === 0) {
      bodyWrap.appendChild(el("div", { class: "abw-empty-cards muted" },
        "当前蓝图暂无角色、道具或场景卡片，可点击下方「✨ AI 微调」快速补充。"
      ));
    }

    renderRefineDrawer();
    renderFooter();
  }

  // Initial synchronous render
  paint();

  // Async hydrate: kits, styles (if missing or missing selectedStyleId), layouts, models, and grouped image model picker.
  Promise.all([
    api("GET", "/api/asset-kits").catch(() => ({ items: [] })),
    api("GET", "/api/models").catch(() => ({})),
    import("./create.js").catch(() => ({})),
    st.styles.length ? Promise.resolve(st.styles) : loadAllStyles().catch(() => []),
    st.layouts.length ? Promise.resolve(st.layouts) : loadAllLayouts().catch(() => []),
  ]).then(async ([kitsRes, modRes, createMod, loadedStyles, loadedLayouts]) => {
    if (disposed) return;
    st.userKits = (Array.isArray(kitsRes?.items) ? kitsRes.items : []).filter((k) => k && !k.isDefaultInbox && k.id);
    st.modRes = modRes || {};
    st.createMod = createMod || null;
    if (!st.modelRef) st.modelRef = st.modRes?.sceneModels?.canvas || st.modRes?.defaultTextModel || "";
    if (!st.imageModelRef) st.imageModelRef = st.modRes?.defaultModel || "";
    if (Array.isArray(loadedLayouts) && loadedLayouts.length) st.layouts = loadedLayouts;
    if (Array.isArray(loadedStyles) && loadedStyles.length) {
      st.styles = loadedStyles;
      if (st.selectedStyleId && !findStyle(st.styles, st.selectedStyleId)) {
        const refreshed = await loadAllStyles(true).catch(() => []);
        if (!disposed && Array.isArray(refreshed) && refreshed.length) st.styles = refreshed;
      }
    }
    if (!disposed) paint();
  });

  return {
    dispose: () => {
      if (disposed) return;
      disposed = true;
      st.epoch++;
      stopPolling();
    },
    getDraft: () => st.draft,
  };
}
