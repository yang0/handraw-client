import { dialogueIndex, voiceFilters } from "./dialogue-status.js";
import { assetAutosave } from "./asset-autosave.js";
import { assetGalleries } from "./asset-galleries.js";
import { chapterLook, generationTargets, isBaseModelLook } from "./asset-looks.js";
import { api, bindLocalImgFallback, clear, cloneData, closeModal, confirmModal, copyText, el, getCachedApi, getToken, inkFeedback, localImg, pulseAnchor, registerSaveShortcut, showModal, showStackedModal, toast } from "../api.js";
import { openMediaLightbox, previewInkIcon } from "../lightbox.js";
import { maybeHandleGenerationPermissionError, preflightGeneratePermissions } from "../economy.js";
import { openReferencePickerModal } from "./ref-picker.js";
import { resourceName, resourceThumbUrl } from "./studio-controls.js";
import { loadAllStyles, findStyleObj, createStyleCoverButton } from "./asset-style-picker.js";
import { ASSET_ARCHITECT_SESSION_EVENT, ASSET_STARTER_CARDS, getAssetArchitectSessionSummary, openAssetArchitect } from "./asset-architect.js";
import { openChapterFilterModal } from "./novel-chapter-picker.js";
import { buildLookTreeOrder, lookImagePath, openCharacterStudio, openGenerationReviewModal } from "./character-studio.js";
import { createSketchOverlay, createSketchSpinnerSvg, setElementSketchOverlay } from "./sketch-fx.js";
import { dismissActiveCoachmark, showHandrawCoachmark } from "../handraw-coachmark.js";

const _notifiedKitBatchJobs = new Set();
const AK_BATCH_IMG_MODEL_KEY = "handraw.assetKit.batchImgModel.v1";
const LOOK_DERIVE_MODES = [
  { key: "lock_face", label: "🔒 锁脸（按描述保留或更换衣饰）", short: "锁脸" },
  { key: "lock_outfit", label: "🎭 锁衣改头面（面具/蒙面/头饰）", short: "锁衣" },
  { key: "age_shift", label: "⏳ 跨年龄演变（留骨相变年龄）", short: "跨龄" },
  { key: "state_variant", label: "⚡ 局部状态（战损/淋雨/爆发）", short: "状态" },
  { key: "independent", label: "🆕 独立重绘（易容/变身/无参考）", short: "独立" },
];
function resolveLookDeriveMode(lk, isFirst) {
  const m = String(lk?.deriveMode || "").trim();
  if (LOOK_DERIVE_MODES.some((x) => x.key === m)) return m;
  if (isFirst && !lk?.sourceLookId) return "independent";
  return lk?.lockBaseRef === false ? "independent" : "lock_face";
}

const CHAR_VIEW_OPTIONS = [
  { key: "three_view", label: "三视图 16:9", layout: "IP-002", ratio: "16:9", hint: "" },
  { key: "four_view", label: "四视图 16:9", layout: "IP-002", ratio: "16:9", hint: "四视图（正面/左侧/背面/右侧）" },
  { key: "full_body", label: "全身 3:4", layout: "", ratio: "3:4", hint: "单人全身立绘定妆照" },
  { key: "headshot", label: "头像 1:1", layout: "", ratio: "1:1", hint: "单人正面半身头像特写" },
];

const PROP_VIEW_OPTIONS = [
  { key: "square", label: "1:1 基准图", layout: "", ratio: "1:1" },
  { key: "wide", label: "16:9 横版", layout: "", ratio: "16:9" },
];

const SCENE_VIEW_OPTIONS = [
  { key: "wide", label: "16:9 无人空镜", layout: "", ratio: "16:9" },
  { key: "tall", label: "3:4 竖版空镜", layout: "", ratio: "3:4" },
];

const PROMPT_CATEGORIES = [
  { key: "world", label: "世界观" },
  { key: "style_note", label: "画风补充" },
  { key: "negative", label: "负向约束" },
  { key: "storyboard", label: "分镜模板" },
  { key: "copy", label: "文案/口癖" },
];

const KIND_TABS = [
  { key: "all", label: "全部" },
  { key: "character", label: "角色" },
  { key: "prop", label: "道具" },
  { key: "scene", label: "场景" },
  { key: "ref", label: "参考图" },
  { key: "prompt", label: "提示词" },
];

function promptCategoryLabel(key) {
  return PROMPT_CATEGORIES.find((c) => c.key === key)?.label || "世界观";
}

function getCharacterThumb(ch) {
  const looks = Array.isArray(ch?.looks) ? ch.looks : [];
  const active = looks.find((l) => l.id === ch?.activeLookId) || looks[0];
  return active?.refSpecs?.[0]?.path || active?.refSpecs?.[0]?.localPath || ch?.refSpecs?.[0]?.path || ch?.refSpecs?.[0]?.localPath || "";
}

function getSceneThumb(sc) {
  const vars = Array.isArray(sc?.variants) ? sc.variants : [];
  const active = vars.find((v) => v.id === sc?.activeVariantId) || vars[0];
  return active?.refSpecs?.[0]?.path || active?.refSpecs?.[0]?.localPath || sc?.refSpecs?.[0]?.path || sc?.refSpecs?.[0]?.localPath || "";
}

function getPropThumb(pr) {
  return pr?.refSpecs?.[0]?.path || pr?.refSpecs?.[0]?.localPath || "";
}

function readFileAsDataURL(file) {
  return new Promise((resolve, reject) => {
    const fr = new FileReader();
    fr.onload = () => resolve(String(fr.result || ""));
    fr.onerror = () => reject(new Error("读取图片失败"));
    fr.readAsDataURL(file);
  });
}

function renderHighlightedPrompt(text) {
  const wrap = el("div", { class: "ak-prompt-body" });
  const parts = String(text || "").split(/(\{\{[^}]+\}\})/g);
  parts.forEach((p) => {
    if (/^\{\{[^}]+\}\}$/.test(p)) {
      wrap.appendChild(el("span", { class: "ak-prompt-var" }, p));
    } else if (p) {
      wrap.appendChild(document.createTextNode(p));
    }
  });
  return wrap;
}

export function extractPromptVars(text) {
  const out = [];
  const seen = new Set();
  const re = /\{\{([^}]+)\}\}/g;
  let m;
  while ((m = re.exec(String(text || ""))) !== null) {
    const k = m[1].trim();
    if (k && !seen.has(k)) {
      seen.add(k);
      out.push(k);
    }
  }
  return out;
}

export async function openInsertPromptSnippetModal({ onInsert = null } = {}) {
  const [listRes, styles] = await Promise.all([
    api("GET", "/api/asset-kits").catch(() => ({ items: [] })),
    loadAllStyles(),
  ]);
  const kits = Array.isArray(listRes?.items) ? listRes.items : [];
  const details = await Promise.all(kits.map((k) => api("GET", `/api/asset-kits/${encodeURIComponent(k.id)}`).catch(() => null)));
  const allPrompts = [];
  for (const d of details) {
    const kit = d?.kit;
    if (!kit) continue;
    for (const pm of (kit.prompts || [])) {
      allPrompts.push({ ...pm, kitId: kit.id, kitName: kit.name });
    }
  }

  let q = "";
  let cat = "all";
  let kitFilter = "all";
  const listEl = el("div", { class: "col", style: { gap: "8px", maxHeight: "52vh", overflowY: "auto" } });

  function finishInsert(pm) {
    const vars = extractPromptVars(pm.content);
    if (!vars.length) {
      closeModal();
      if (typeof onInsert === "function") onInsert(pm.content);
      return;
    }
    const inputs = new Map();
    const form = el("div", { class: "col", style: { gap: "8px" } },
      el("p", { class: "muted", style: { fontSize: "12px", margin: 0 } }, "填写提示词中的变量（留空则保留原占位符）："),
      ...vars.map((v) => {
        const inp = el("input", { class: "input", placeholder: `输入 ${v}…` });
        inputs.set(v, inp);
        return el("label", { class: "col", style: { gap: "3px" } }, el("span", { style: { fontSize: "12px", fontWeight: "600" } }, v), inp);
      })
    );
    showModal(`填充变量 · ${pm.title}`, form, [
      el("button", { type: "button", class: "btn", onClick: () => closeModal() }, "取消"),
      el("button", {
        type: "button",
        class: "btn btn-primary",
        onClick: () => {
          let text = pm.content;
          for (const [k, inp] of inputs.entries()) {
            const val = inp.value.trim();
            if (val) text = text.replaceAll(`{{${k}}}`, val);
          }
          closeModal();
          if (typeof onInsert === "function") onInsert(text);
        },
      }, "插入"),
    ]);
  }

  function renderList() {
    clear(listEl);
    const ql = q.trim().toLowerCase();
    const visible = allPrompts.filter((p) =>
      (cat === "all" || p.category === cat)
      && (kitFilter === "all" || p.kitId === kitFilter)
      && (!ql || `${p.title} ${p.content} ${p.kitName}`.toLowerCase().includes(ql))
    );
    if (!visible.length) {
      listEl.appendChild(el("p", { class: "muted", style: { textAlign: "center", padding: "24px 0" } }, "没有匹配的提示词片段"));
      return;
    }
    visible.forEach((pm) => {
      listEl.appendChild(el("button", {
        type: "button",
        class: "ak-prompt-card",
        style: { textAlign: "left" },
        onClick: () => finishInsert(pm),
      },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px" } },
          el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
            el("span", { class: "ak-badge" }, promptCategoryLabel(pm.category)),
            el("strong", null, pm.title)
          ),
          el("span", { class: "muted", style: { fontSize: "11px" } }, pm.kitName)
        ),
        renderHighlightedPrompt(pm.content)
      ));
    });
  }

  const searchIn = el("input", { class: "input input-sm", style: { flex: "1" }, placeholder: "搜索提示词标题或内容…" });
  searchIn.addEventListener("input", () => { q = searchIn.value; renderList(); });
  const kitSel = el("select", { class: "select select-sm", onChange: (e) => { kitFilter = e.target.value; renderList(); } },
    el("option", { value: "all" }, "全部资产库"),
    ...kits.map((k) => el("option", { value: k.id }, k.name))
  );
  const catSel = el("select", { class: "select select-sm", onChange: (e) => { cat = e.target.value; renderList(); } },
    el("option", { value: "all" }, "全部分类"),
    ...PROMPT_CATEGORIES.map((c) => el("option", { value: c.key }, c.label))
  );

  renderList();
  showModal("插入提示词片段", el("div", { class: "col", style: { gap: "10px" } },
    el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } }, searchIn, kitSel, catSel),
    listEl
  ), [el("button", { type: "button", class: "btn", onClick: () => closeModal() }, "关闭")], { className: "modal-wide" });
}

export async function openSaveToAssetKitModal({
  kind = "character",
  name = "",
  description = "",
  imagePath = "",
  dataUrl = "",
  styleId = "",
  category = "world",
  targetKitId = "",
  sourceAssetRef = null,
  onSaved = null,
} = {}) {
  const [listRes, styles] = await Promise.all([
    api("GET", "/api/asset-kits").catch(() => ({ items: [], defaultKitId: "kit_default" })),
    loadAllStyles(),
  ]);
  const kits = Array.isArray(listRes?.items) ? listRes.items : [];
  let chosenKind = kind;
  const isUpdate = Boolean(sourceAssetRef?.kitId && sourceAssetRef?.itemId && chosenKind !== "prompt");
  const defaultTarget = sourceAssetRef?.kitId || targetKitId || listRes.defaultKitId || "kit_default";

  const kitSel = el("select", { class: "select" },
    ...kits.map((k) => el("option", { value: k.id, selected: k.id === defaultTarget }, k.name)),
    el("option", { value: "__new__" }, "＋ 新建资产库…")
  );
  const newKitInput = el("input", { class: "input hidden", placeholder: "输入新资产库名称，如：情侣日常 IP" });
  kitSel.addEventListener("change", () => {
    newKitInput.classList.toggle("hidden", kitSel.value !== "__new__");
    if (kitSel.value === "__new__") newKitInput.focus();
  });

  const kindSel = el("select", { class: "select" },
    el("option", { value: "character", selected: chosenKind === "character" }, "👤 角色"),
    el("option", { value: "prop", selected: chosenKind === "prop" }, "🗡️ 道具"),
    el("option", { value: "scene", selected: chosenKind === "scene" }, "🏞️ 场景"),
    el("option", { value: "ref", selected: chosenKind === "ref" }, "🖼️ 零散参考图 / Logo")
  );
  kindSel.addEventListener("change", () => { chosenKind = kindSel.value; });

  const nameInput = el("input", { class: "input", value: name || "", placeholder: chosenKind === "prompt" ? "提示词标题" : "名称（如：林晚）" });
  const descInput = el("textarea", { class: "textarea", rows: "4", placeholder: chosenKind === "prompt" ? "提示词内容（支持 {{角色名}} 变量占位）" : "自包含外貌/特征描述（40~80字）" });
  descInput.value = description || "";

  let chosenStyleId = String(styleId || "").trim();
  const styleBtn = (chosenKind !== "prompt" && chosenKind !== "ref")
    ? createStyleCoverButton({ styles, value: chosenStyleId, placeholder: "选择关联画风（选填）", block: true, onChange: (v) => { chosenStyleId = v; } })
    : null;

  const catSel = el("select", { class: "select" },
    ...PROMPT_CATEGORIES.map((c) => el("option", { value: c.key, selected: c.key === category }, c.label))
  );

  const lookModeSel = el("select", { class: "select" },
    el("option", { value: "update", selected: true }, "覆盖更新当前角色"),
    el("option", { value: "new_look" }, "保留原图，另存为一套新造型")
  );
  const lookLabelInput = el("input", { class: "input hidden", placeholder: "新造型名称（如：Q版表情包 / 冬季大衣）" });
  lookModeSel.addEventListener("change", () => {
    lookLabelInput.classList.toggle("hidden", lookModeSel.value !== "new_look");
  });

  const body = el("div", { class: "col", style: { gap: "10px" } },
    imagePath ? el("div", { class: "ak-modal-preview" }, bindLocalImgFallback(el("img", {
      src: localImg(imagePath),
      alt: "资产预览",
      title: "点击放大预览",
      style: { cursor: "zoom-in" },
      onClick: () => openMediaLightbox({
        items: [{ path: imagePath, title: nameInput.value.trim() || "资产预览" }],
        title: nameInput.value.trim() || "资产预览",
      }),
    }), { placeholderText: "图片加载失败" })) : null,
    el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "目标资产库"), kitSel, newKitInput),
    (chosenKind !== "prompt" && !isUpdate) ? el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "资产类型"), kindSel) : null,
    (isUpdate && chosenKind === "character") ? el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "回写方式"), lookModeSel, lookLabelInput) : null,
    styleBtn ? el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "关联画风"), styleBtn) : null,
    el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, chosenKind === "prompt" ? "标题" : "名称"), nameInput),
    chosenKind === "prompt" ? el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "分类"), catSel) : null,
    el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, chosenKind === "prompt" ? "提示词内容" : "描述锚点"), descInput)
  );

  const saveBtn = el("button", {
    type: "button",
    class: "btn btn-primary",
    onClick: async () => {
      let destKitId = kitSel.value;
      saveBtn.disabled = true;
      try {
        if (destKitId === "__new__") {
          const kn = newKitInput.value.trim();
          if (!kn) { toast("请输入新资产库名称"); saveBtn.disabled = false; return; }
          const created = await api("POST", "/api/asset-kits", { name: kn, defaultStyleId: chosenStyleId || "" });
          destKitId = created?.kit?.id;
        }
        const payload = { kind: chosenKind, styleId: chosenStyleId || "", dataUrl: dataUrl || "", imagePath: imagePath || "" };
        const cleanName = nameInput.value.trim() || "未命名";
        const cleanDesc = descInput.value.trim();
        if (chosenKind === "character") {
          payload.lookMode = (isUpdate && destKitId === sourceAssetRef?.kitId) ? lookModeSel.value : "update";
          payload.lookLabel = lookLabelInput.value.trim();
          payload.character = {
            id: (isUpdate && destKitId === sourceAssetRef?.kitId) ? sourceAssetRef.itemId : "",
            name: cleanName,
            appearance: cleanDesc,
          };
        } else if (chosenKind === "prop") {
          payload.prop = {
            id: (isUpdate && destKitId === sourceAssetRef?.kitId) ? sourceAssetRef.itemId : "",
            name: cleanName,
            description: cleanDesc,
            styleId: chosenStyleId || "",
          };
        } else if (chosenKind === "scene") {
          payload.scene = {
            id: (isUpdate && destKitId === sourceAssetRef?.kitId) ? sourceAssetRef.itemId : "",
            name: cleanName,
            description: cleanDesc,
          };
        } else if (chosenKind === "ref") {
          payload.ref = {
            id: (isUpdate && destKitId === sourceAssetRef?.kitId) ? sourceAssetRef.itemId : "",
            name: cleanName,
            note: cleanDesc,
            category: "other",
          };
        } else if (chosenKind === "prompt") {
          if (!cleanDesc) { toast("提示词内容不能为空"); saveBtn.disabled = false; return; }
          payload.prompt = { title: cleanName, category: catSel.value, content: cleanDesc };
        }
        const res = await api("POST", `/api/asset-kits/${encodeURIComponent(destKitId)}/items`, payload);
        inkFeedback(isUpdate && payload.lookMode === "new_look" ? "已存为新造型" : (isUpdate ? "已更新到资产库" : "已存入资产库"), { tone: "seal" });
        closeModal();
        if (typeof onSaved === "function") onSaved({ kitId: destKitId, kind: chosenKind, itemId: res?.itemId, kit: res?.kit });
      } catch (e) {
        toast(e?.message || "保存到资产库失败", { type: "error" });
        saveBtn.disabled = false;
      }
    },
  }, isUpdate ? "确认回写" : "保存");

  showModal(
    chosenKind === "prompt" ? "存为提示词片段" : (isUpdate ? "回写更新到资产库" : "存入资产库"),
    body,
    [el("button", { type: "button", class: "btn", onClick: () => closeModal() }, "取消"), saveBtn]
  );
}

export function renderAssetKits(root, ctx, params = {}) {
  const embedded = Boolean(params.embedded);
  const modeKey = "handraw.assetView." + (embedded ? "article" : "library");
  let mode = embedded ? "text" : "image";
  try { const saved = localStorage.getItem(modeKey); if (["image", "text"].includes(saved)) mode = saved; } catch {}
  const chosenLooks = new Map();
  const drafts = new Map();
  const autosave = assetAutosave(message => toast(message, { type: "error" }));
  root.addEventListener("click", autosave.guard, true);
  async function persistEdit(kit, kind, item, payload) {
    const res = await api("POST", `/api/asset-kits/${encodeURIComponent(kit.id)}/items`, payload);
    const list = entityLists[kind] || kind + "s";
    const saved = res?.kit?.[list]?.find(x => x.id === item.id);
    if (!saved) throw new Error("未能确认资产已保存");
    // Keep live editor references, including the active look, across saves.
    const current = ui.activeKit?.id === kit.id && ui.activeKit[list]?.find(x => x.id === item.id);
    for (const obj of new Set([item, current])) {
      if (!obj) continue;
      const looks = obj.looks;
      for (const key of Object.keys(obj)) if (!(key in saved)) delete obj[key];
      Object.assign(obj, saved);
      if (looks && saved.looks) obj.looks = saved.looks.map(l => {
        const old = looks.find(x => x.id === l.id);
        if (!old) return l;
        for (const key of Object.keys(old)) if (!(key in l)) delete old[key];
        return Object.assign(old, l);
      });
    }
  }
  const designing = new Set();
  const designFailed = new Set();
  const designViews = new Map();
  let statusFilter = "all";
  let dialogue = dialogueIndex(null);
  let focusVoice = params.voiceCharacterId;
  function voiceBadge(kit, item, target) {
    return dialogue.badge(item, target, async () => {
      if (await autosave.flush()) launchCharacterStudio(kit, item, { lookId: target.id, initialMode: "voice", initialOpenAI: false });
    });
  }
  let showExtras = false;
  let selectionAnchor = "";
  let initialChapter = params.focusAssetChapter;
  const ui = {
    kits: [],
    activeKitId: params?.kitId || params?.openKitId || "kit_default",
    activeKit: null,
    tab: params?.tab || "all",
    kitQuery: "",
    itemQuery: "",
    promptCat: "all",
    styleFilter: "",
    drawerItem: null, // { kind, itemId, lookId? }
    selectedKeys: new Set(),
    batchDeleting: false,
    batchGenJob: null,
    lastBatchGenCompleted: 0,
    batchGenPollTimer: null,
    batchDesignJob: null,
    lastBatchDesignCompleted: 0,
    batchDesignPollTimer: null,
    chapterFilterKeys: [],
    allAssetsView: false,
    allAssetKitFilter: "all",
    allAssets: [],
    allAssetsLoading: false,
    chapterFilterTitles: [],
    chapterMatch: null, // { charIds: Set, propIds: Set, sceneIds: Set }
    chapterFiltering: false,
    novelTreeCache: new Map(), // projectDir -> { volumes, flatChapters, lastReadKey }
    stylesCatalog: [],
    architectOpen: false,
  };

  let architectHost = null;
  let architectHandle = null;

  async function launchArchitectView(opts = {}) {
    if (disposed) return;
    if (embedded) {
      await openAssetArchitect(opts);
      return;
    }
    if (architectHandle) {
      try { architectHandle.dispose?.(); } catch {}
      architectHandle = null;
    }
    const host = el("div", { class: "aka-fullscreen-host" });
    architectHost = host;
    ui.architectOpen = true;
    clear(root);
    root.appendChild(host);
    const handle = await openAssetArchitect({
      ...opts,
      hostEl: host,
      onCloseView: () => {
        ui.architectOpen = false;
        architectHandle = null;
        architectHost = null;
        if (typeof opts.onCloseView === "function") opts.onCloseView();
        paint();
      },
    });
    if (disposed || architectHost !== host) {
      try { handle?.dispose?.(); } catch {}
      return;
    }
    architectHandle = handle;
  }

  let disposed = false;
  let batchGenPolling = false;
  let batchDesignPolling = false;
  let designEpoch = 0;
  let generationEpoch = 0;
  const retNovelCtx = params?.returnToNovel && params.returnToNovel.projectDir ? params.returnToNovel : null;

  // Persistent smooth batch-generate progress banner updated in-place (#680).
  const bgLabelEl = el("span", { style: { fontWeight: "600", fontSize: "12.5px" } });
  const bgTitleEl = el("span", { class: "muted", style: { fontSize: "12px", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", maxWidth: "300px" } });
  const bgCountEl = el("span", { class: "mono muted", style: { fontSize: "11.5px", fontVariantNumeric: "tabular-nums", marginLeft: "auto" } });
  const bgFillEl = el("div", { class: "nsrw-batch-fill", style: { width: "0%" } });
  const bgStopBtn = el("button", {
    type: "button",
    class: "btn btn-sm btn-danger",
    style: { height: "24px", padding: "0 10px", fontSize: "11.5px", flexShrink: 0 },
    onClick: async () => {
      if (!ui.activeKitId) return;
      bgStopBtn.disabled = true;
      bgStopBtn.textContent = "终止中…";
      try {
        await api("POST", `/api/asset-kits/${encodeURIComponent(ui.activeKitId)}/batch-generate/stop`, {});
        generationEpoch++;
        if (ui.batchGenJob) ui.batchGenJob.status = "stopped";
        if (ui.batchGenJob?.id) _notifiedKitBatchJobs.add(ui.batchGenJob.id);
        stopBatchGenPoll();
        pulseAnchor(null, "muted");
        await loadActiveKit();
      } catch (e) {
        toast(e?.message || "终止失败", { type: "error" });
      } finally {
        bgStopBtn.disabled = false;
        bgStopBtn.textContent = "⏹ 终止";
      }
    },
  }, "⏹ 终止");
  const batchGenBanner = el("div", { class: "ak-batch-banner", hidden: true },
    createSketchSpinnerSvg({ size: 22, className: "ak-banner-sketch" }),
    el("div", { class: "col", style: { flex: "1", minWidth: "0", gap: "5px" } },
      el("div", { class: "row", style: { alignItems: "center", gap: "8px", flexWrap: "wrap" } },
        bgLabelEl,
        bgTitleEl,
        bgCountEl
      ),
      el("div", { class: "nsrw-batch-bar" }, bgFillEl)
    ),
    bgStopBtn
  );

  // Persistent batch-design progress banner (#697).
  const bdLabelEl = el("span", { style: { fontWeight: "600", fontSize: "12.5px" } });
  const bdTitleEl = el("span", { class: "muted", style: { fontSize: "12px", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", maxWidth: "300px" } });
  const bdCountEl = el("span", { class: "mono muted", style: { fontSize: "11.5px", fontVariantNumeric: "tabular-nums", marginLeft: "auto" } });
  const bdFillEl = el("div", { class: "nsrw-batch-fill", style: { width: "0%" } });
  const bdStopBtn = el("button", {
    type: "button",
    class: "btn btn-sm btn-danger",
    style: { height: "24px", padding: "0 10px", fontSize: "11.5px", flexShrink: 0 },
    onClick: async () => {
      if (!ui.activeKitId) return;
      bdStopBtn.disabled = true;
      bdStopBtn.textContent = "终止中…";
      try {
        await api("POST", `/api/asset-kits/${encodeURIComponent(ui.activeKitId)}/batch-design/stop`, {});
        designEpoch++;
        if (ui.batchDesignJob) ui.batchDesignJob.status = "stopped";
        stopBatchDesignPoll();
        pulseAnchor(null, "muted");
        await loadActiveKit();
      } catch (e) {
        toast(e?.message || "终止失败", { type: "error" });
      } finally {
        bdStopBtn.disabled = false;
        bdStopBtn.textContent = "⏹ 终止";
      }
    },
  }, "⏹ 终止");
  const batchDesignBanner = el("div", { class: "ak-batch-banner", hidden: true },
    createSketchSpinnerSvg({ size: 22, className: "ak-banner-sketch" }),
    el("div", { class: "col", style: { flex: "1", minWidth: "0", gap: "5px" } },
      el("div", { class: "row", style: { alignItems: "center", gap: "8px", flexWrap: "wrap" } },
        bdLabelEl,
        bdTitleEl,
        bdCountEl
      ),
      el("div", { class: "nsrw-batch-bar" }, bdFillEl)
    ),
    bdStopBtn
  );

  function stopBatchDesignPoll() {
    if (ui.batchDesignPollTimer) { clearInterval(ui.batchDesignPollTimer); ui.batchDesignPollTimer = null; }
  }

  function syncBatchDesignBanner() {
    const job = ui.batchDesignJob;
    if (!job || job.status !== "running" || job.kitId !== ui.activeKitId) {
      batchDesignBanner.hidden = true;
      return;
    }
    const done = (job.completed || 0) + (job.failed || 0);
    const tot = Math.max(1, job.total || 1);
    const pct = Math.min(100, Math.round((done / tot) * 100));
    const conc = job.concurrency || 1;
    bdLabelEl.textContent = conc > 1 ? `批量补全设计中 · ${conc} 路并发` : "批量补全设计中";
    bdTitleEl.textContent = job.currentLabel || "正在构思概念设定…";
    const failTxt = job.failed > 0 ? ` · 失败 ${job.failed}` : "";
    bdCountEl.textContent = `${job.completed || 0} / ${job.total || 0}${failTxt} · ${pct}%`;
    bdFillEl.classList.toggle("is-indeterminate", done === 0);
    bdFillEl.style.width = done === 0 ? "28%" : `${pct}%`;
    batchDesignBanner.hidden = false;
  }

  function designJobState(cKey) {
    const job = ui.batchDesignJob;
    if (job?.status !== "running" || job.kitId !== ui.activeKitId || !cKey) return "";
    if (job.activeKeys?.includes(cKey)) return "设计中…";
    return job.pendingKeys?.[cKey] ? "排队中…" : "";
  }

  function stopBatchGenPoll() {
    if (ui.batchGenPollTimer) { clearInterval(ui.batchGenPollTimer); ui.batchGenPollTimer = null; }
  }

  function syncBatchGenBanner() {
    const job = ui.batchGenJob;
    if (!job || job.status !== "running" || job.kitId !== ui.activeKitId) {
      batchGenBanner.hidden = true;
      return;
    }
    const done = (job.completed || 0) + (job.failed || 0);
    const tot = Math.max(1, job.total || 1);
    const pct = Math.min(100, Math.round((done / tot) * 100));
    const conc = job.concurrency || 1;
    bgLabelEl.textContent = conc > 1 ? `批量生图中 · ${conc} 路并发` : "批量生图中";
    bgTitleEl.textContent = job.currentLabel || "准备绘制…";
    const failTxt = job.failed > 0 ? ` · 失败 ${job.failed}` : "";
    bgCountEl.textContent = `${job.completed || 0} / ${job.total || 0}${failTxt} · ${pct}%`;
    bgFillEl.classList.toggle("is-indeterminate", done === 0);
    bgFillEl.style.width = done === 0 ? "28%" : `${pct}%`;
    batchGenBanner.hidden = false;
  }

  function generationKey(kind, item, lookId) {
    return kind + ":" + item.id + (kind === "character" && lookId ? ":" + lookId : "");
  }

  function generationState(key) {
    const job = ui.batchGenJob;
    if (job?.status !== "running" || job.kitId !== ui.activeKitId) return "";
    if (job.activeLookKeys?.includes(key) || job.activeKeys?.includes(key)) return "绘制中…";
    return job.pendingKeys?.[key] ? "排队中…" : "";
  }

  let activeStudioSync = null;

  function syncCardGeneratingVisuals() {
    root.querySelectorAll("[data-ak-target]").forEach(card => {
      const genState = generationState(card.dataset.akTarget);
      const desState = designJobState(card.dataset.akKey);
      const state = genState || desState;
      card.classList.toggle("is-generating", Boolean(genState));
      card.classList.toggle("is-designing", Boolean(desState));
      const media = card.querySelector(".ak-card-media, .ak-text-media");
      if (!media) return;
      const overlay = media.querySelector(".ak-card-gen-overlay");
      if (state && !overlay) {
        media.appendChild(el("div", { class: "ak-card-gen-overlay", role: "status" },
          createSketchSpinnerSvg({ size: 32, className: "ak-card-gen-sketch" }),
          el("span", { class: "ak-card-gen-badge" },
            el("span", { class: "ak-card-gen-dot", "aria-hidden": "true" }),
            el("span", { class: "ak-gen-state" }, state)
          )
        ));
      } else if (state) {
        const label = overlay.querySelector(".ak-gen-state");
        if (label && label.textContent !== state) label.textContent = state;
      } else {
        overlay?.remove();
      }
      const button = card.querySelector(".ak-generate-one, .ak-card-gen");
      if (button) button.disabled = Boolean(genState) || Boolean(desState) || card.classList.contains("is-designing");
    });
    root.querySelectorAll(".ak-look-chip[data-ak-look-key], .ak-tree-row[data-ak-look-key]").forEach(chip => {
      const key = chip.dataset.akLookKey;
      chip.classList.toggle("is-generating", Boolean(generationState(key)));
    });
    const drawerHero = root.querySelector(".ak-drawer-hero[data-ak-look-key]");
    if (drawerHero) {
      const dKey = drawerHero.dataset.akLookKey;
      const dState = generationState(dKey);
      setElementSketchOverlay(drawerHero, Boolean(dState), {
        title: dState === "排队中…" ? "排队等待绘制…" : "正在手绘定妆图…",
        stage: drawerHero.dataset.akLookLabel || "",
        compact: true,
      });
    }
    activeStudioSync?.(ui.activeKit, ui.batchGenJob);
  }

  async function pollBatchDesignStatus() {
    if (disposed || !root.isConnected) { stopBatchDesignPoll(); return; }
    if (batchDesignPolling || !ui.activeKitId) return;
    batchDesignPolling = true;
    const pollKitId = ui.activeKitId;
    const epoch = designEpoch;
    try {
      const res = await api("GET", `/api/asset-kits/${encodeURIComponent(pollKitId)}/batch-design/status`);
      if (disposed || epoch !== designEpoch || pollKitId !== ui.activeKitId) return;
      const job = res?.job || null;
      const wasRunning = ui.batchDesignJob?.status === "running";
      const firstRunning = job?.status === "running" && !wasRunning;
      ui.batchDesignJob = job;
      if (firstRunning) paint();
      if (job?.status === "running") {
        syncBatchDesignBanner();
        if ((job.completed || 0) > ui.lastBatchDesignCompleted) {
          ui.lastBatchDesignCompleted = job.completed || 0;
          const kRes = await api("GET", `/api/asset-kits/${encodeURIComponent(pollKitId)}`).catch(() => null);
          if (disposed || epoch !== designEpoch || pollKitId !== ui.activeKitId) return;
          if (kRes?.kit) {
            ui.activeKit = kRes.kit;
            paint();
            return;
          }
        }
        syncCardGeneratingVisuals();
      } else {
        stopBatchDesignPoll();
        syncBatchDesignBanner();
        if (wasRunning && job && (job.status === "done" || job.status === "error" || job.status === "stopped")) {
          if (job.status === "done") {
            const dur = job.durationMs > 0 ? `，耗时 ${Math.max(1, Math.round(job.durationMs / 1000))} 秒` : "";
            const failNote = job.failed > 0 ? `，失败 ${job.failed} 项${job.lastError ? `（${job.lastError}）` : ""}` : "";
            toast(`✓ 批量补全设计完成（成功 ${job.completed || 0} 项${dur}${failNote}）`, job.failed > 0 ? { type: "warn" } : undefined);
          } else if (job.status === "error") {
            toast(`批量补全设计失败（${job.lastError || "请检查模型配置"}）`, { type: "error" });
          } else if (job.status === "stopped") {
            toast(`批量补全设计已停止（已完成 ${job.completed || 0} 项）`, { type: "warn" });
          }
          ui.lastBatchDesignCompleted = 0;
          const kRes = await api("GET", `/api/asset-kits/${encodeURIComponent(pollKitId)}`).catch(() => null);
          if (disposed || epoch !== designEpoch || pollKitId !== ui.activeKitId) return;
          if (kRes?.kit) ui.activeKit = kRes.kit;
          paint();
        }
      }
    } catch {
      // Transient polling error; keep existing state
    } finally {
      batchDesignPolling = false;
    }
  }

  async function startBatchDesign(kit, selectedEntries) {
    const entries = (selectedEntries || []).filter(s => ["character", "prop", "scene"].includes(s?.kind) && s?.item?.id);
    if (!entries.length) {
      toast("请先选择角色、道具或场景卡片");
      return;
    }
    try {
      // Drop stale inline drafts for selected items so freshly designed copy renders cleanly.
      entries.forEach(({ kind, item }) => {
        for (const k of Array.from(drafts.keys())) {
          if (k === `${kind}:${item.id}` || k.startsWith(`${kind}:${item.id}:`)) drafts.delete(k);
        }
      });
      const res = await api("POST", `/api/asset-kits/${encodeURIComponent(kit.id)}/batch-design/start`, {
        items: entries.map(({ kind, item }) => ({ kind, itemId: item.id })),
      });
      designEpoch++;
      ui.batchDesignJob = res?.job || null;
      ui.lastBatchDesignCompleted = 0;
      stopBatchDesignPoll();
      ui.batchDesignPollTimer = setInterval(() => void pollBatchDesignStatus(), 1200);
      paint();
      void pollBatchDesignStatus();
    } catch (e) {
      toast(e?.message || "启动批量补全设计失败", { type: "error" });
    }
  }

  let lastBatchGenRetry = null;
  let cachedLayoutsCatalog = null;

  async function ensureLayoutsCatalog() {
    if (Array.isArray(cachedLayoutsCatalog) && cachedLayoutsCatalog.length) {
      return cachedLayoutsCatalog;
    }
    const res = await api("GET", "/api/resources/layouts").catch(() => ({ items: [] }));
    cachedLayoutsCatalog = Array.isArray(res?.items) ? res.items : [];
    return cachedLayoutsCatalog;
  }

  function collectEffectiveStyleIds(kit, targets = [], explicitStyleId = "") {
    const explicit = String(explicitStyleId || "").trim();
    if (explicit) return [explicit];
    const fallbackStyle = String(params.projectStyle?.() || "").trim() || String(kit?.defaultStyleId || "").trim();
    const list = Array.isArray(targets) ? targets : [];
    if (!list.length) {
      return fallbackStyle ? [fallbackStyle] : [];
    }
    const seen = new Set();
    const out = [];
    const add = (raw) => {
      const id = String(raw || "").trim();
      const key = id.toUpperCase();
      if (!key || seen.has(key)) return;
      seen.add(key);
      out.push(id);
    };
    for (const entry of list) {
      const item = entry?.item || entry;
      if (!item || typeof item !== "object") {
        add(fallbackStyle);
        continue;
      }
      const looks = Array.isArray(item.looks) ? item.looks : [];
      let lookStyle = "";
      if (entry?.lookId) {
        const lk = looks.find((l) => l && l.id === entry.lookId);
        lookStyle = String(lk?.styleId || "").trim();
      } else if (looks.length) {
        const lk = looks.find((l) => l && l.id === item.activeLookId) || looks[0];
        lookStyle = String(lk?.styleId || "").trim();
      }
      const eff = lookStyle || String(item.styleId || "").trim() || fallbackStyle;
      add(eff);
    }
    return out;
  }

  async function resolveDefaultImageModelRef(explicitModelRef = "") {
    const direct = String(explicitModelRef || "").trim();
    if (direct) return direct;
    let saved = "";
    try { saved = localStorage.getItem(AK_BATCH_IMG_MODEL_KEY) || ""; } catch {}
    if (saved) return saved;
    const cached = getCachedApi("/api/models");
    if (cached?.defaultModel) return cached.defaultModel;
    const modRes = await api("GET", "/api/models").catch(() => ({}));
    return modRes?.defaultModel || "";
  }

  async function pollBatchGenStatus() {
    if (disposed || !root.isConnected) { stopBatchGenPoll(); return; }
    if (batchGenPolling || !ui.activeKitId) return;
    batchGenPolling = true;
    const pollKitId = ui.activeKitId;
    const epoch = generationEpoch;
    try {
      const res = await api("GET", `/api/asset-kits/${encodeURIComponent(pollKitId)}/batch-generate/status`);
      if (disposed || epoch !== generationEpoch || pollKitId !== ui.activeKitId) return;
      const job = res?.job || null;
      const changedJob = job?.id !== ui.batchGenJob?.id;
      const firstRunning = job?.status === "running" && ui.batchGenJob?.id !== job.id;
      ui.batchGenJob = job;
      if (firstRunning) paint();
      if (job?.status === "running") {
        syncBatchGenBanner();
        if ((job.completed || 0) > ui.lastBatchGenCompleted) {
          ui.lastBatchGenCompleted = job.completed || 0;
          const kRes = await api("GET", `/api/asset-kits/${encodeURIComponent(pollKitId)}`).catch(() => null);
          if (disposed || epoch !== generationEpoch || pollKitId !== ui.activeKitId) return;
          if (kRes?.kit) {
            ui.activeKit = kRes.kit;
            paint();
            return;
          }
        }
        syncCardGeneratingVisuals();
      } else {
        stopBatchGenPoll();
        syncBatchGenBanner();
        if (job?.id && !_notifiedKitBatchJobs.has(job.id) && (job.status === "done" || job.status === "error" || job.status === "stopped")) {
          _notifiedKitBatchJobs.add(job.id);
          const hasPermErr = Boolean(job.lastErrorCode || job.lastError) && (job.status === "error" || job.status === "stopped" || job.failed > 0);
          const permHandled = hasPermErr && maybeHandleGenerationPermissionError(job, {
            stacked: true,
            styles: ui.stylesCatalog,
            actionLabel: "解锁并重新批量生图",
            onRetry: typeof lastBatchGenRetry === "function" ? () => { void lastBatchGenRetry(); } : null,
          });
          if (!permHandled) {
            if (job.status === "done") {
              const dur = job.durationMs > 0 ? `，耗时 ${Math.max(1, Math.round(job.durationMs / 1000))} 秒` : "";
              const failNote = job.failed > 0 ? `，失败 ${job.failed} 张${job.lastError ? `（${job.lastError}）` : ""}` : "";
              toast(`✓ 批量生图完成（成功 ${job.completed || 0} 张${dur}${failNote}）`, job.failed > 0 ? { type: "warn" } : undefined);
            } else if (job.status === "error") {
              toast(`批量生图失败（${job.lastError || "请检查模型或余额"}）`, { type: "error" });
            } else if (job.status === "stopped") {
              const errHint = job.lastError ? `：${job.lastError}` : "";
              toast(`批量生图已停止（已完成 ${job.completed || 0} 张${errHint}）`, job.lastError ? { type: "warn" } : undefined);
            }
          }
          ui.lastBatchGenCompleted = 0;
          const kRes = await api("GET", `/api/asset-kits/${encodeURIComponent(pollKitId)}`).catch(() => null);
          if (disposed || epoch !== generationEpoch || pollKitId !== ui.activeKitId) return;
          if (kRes?.kit) {
            ui.activeKit = kRes.kit;
          }
          paint();
        } else if (changedJob) {
          paint();
        } else {
          syncCardGeneratingVisuals();
        }
      }
    } catch {
      // A transient failure must not leave a card permanently disabled.
      if (ui.batchGenJob?.status !== "running") stopBatchGenPoll();
    } finally {
      batchGenPolling = false;
    }
  }

  async function openBatchGenerateModal(kit, selected, failures = null) {
    if (!kit) return;
    const allItems = generationTargets(selected, ui.chapterFilterKeys, currentLook, failures)
      .filter(it => !generationState(generationKey(it.kind, it.item, it.lookId)));
    if (!allItems.length) return toast("所选目标已在生图队列中");
    const running = ui.batchGenJob?.kitId === kit.id && ui.batchGenJob.status === "running";
    try {
      const novelDir = linkedNovelDirOf(kit);
      const resolveChapterScope = async () => {
        if (ui.chapterFilterKeys.length > 0 && ui.chapterMatch) {
          return {
            keys: [...ui.chapterFilterKeys],
            titles: [...ui.chapterFilterTitles],
            match: ui.chapterMatch,
          };
        }
        if (!novelDir) return { keys: [], titles: [], match: null };
        const treeInfo = await ensureNovelTreeForKit(kit);
        const fallbackKey = params.currentChapterKey
          || (retNovelCtx && retNovelCtx.projectDir === novelDir ? retNovelCtx.chapterKey : "")
          || treeInfo?.lastReadKey
          || "";
        if (!fallbackKey) return { keys: [], titles: [], match: null };
        const fallbackTitle = treeInfo?.flatChapters?.find(c => c.key === fallbackKey)?.title || fallbackKey;
        try {
          const res = await api("POST", "/api/novel-studio/chapters/match-assets", {
            dir: novelDir,
            adaptation: treeInfo?.adaptation || "",
            assetKitId: kit.id,
            chapterKeys: [fallbackKey],
          });
          return {
            keys: res?.chapterKeys?.length ? res.chapterKeys : [fallbackKey],
            titles: res?.chapterTitles?.length ? res.chapterTitles : [fallbackTitle],
            match: {
              charIds: new Set(res?.kit?.charIds || []),
              propIds: new Set(res?.kit?.propIds || []),
              sceneIds: new Set(res?.kit?.sceneIds || []),
            },
          };
        } catch {
          return { keys: [fallbackKey], titles: [fallbackTitle], match: null };
        }
      };
      const [styles, modRes, createMod, chapterScope] = await Promise.all([
        ensureStylesCatalog(),
        api("GET", "/api/models").catch(() => ({})),
        import("./create.js").catch(() => null),
        resolveChapterScope(),
      ]);
    const scopeKeys = chapterScope.keys || [];
    const scopeTitles = chapterScope.titles || [];
    const scopeMatch = chapterScope.match || null;
    const isTargetNeededForChapter = (it) => {
      if (!scopeKeys.length) return true;
      const { kind, item, lookId } = it;
      if (scopeKeys.every(k => item?.detachedChapters?.includes(k) || item?.blockedChapters?.includes(k))) {
        return false;
      }
      const linkedByKey = Array.isArray(item?.chapterKeys) && item.chapterKeys.some(k => scopeKeys.includes(k));
      const linkedByMatch = scopeMatch
        ? (kind === "character" ? scopeMatch.charIds.has(item.id)
          : kind === "prop" ? scopeMatch.propIds.has(item.id)
          : kind === "scene" ? scopeMatch.sceneIds.has(item.id) : false)
        : false;
      if (!linkedByKey && !linkedByMatch) return false;
      if (kind !== "character" || !lookId || !Array.isArray(item?.looks) || !item.looks.length) return true;
      const lk = item.looks.find(l => l.id === lookId);
      if (!lk) return false;
      const base = chapterLook(item, scopeKeys);
      if (lk === base) return true;
      return [lk.preferredChapters, lk.chapterKeys, lk.sourceChapterKeys, lk.chapters]
        .some(list => Array.isArray(list) && list.some(k => scopeKeys.includes(k)));
    };

    let skipExisting = !failures && !selected.some(it => it.force);
    let onlyCurrentChapter = false;
    let styleId = "";
    let savedImgModel = "";
    try { savedImgModel = localStorage.getItem(AK_BATCH_IMG_MODEL_KEY) || ""; } catch {}
    let modelRef = savedImgModel || modRes?.defaultModel || "";
    let resolution = "1k";
    let concurrency = running ? ui.batchGenJob.concurrency || 3 : 3;
    let includeExtraLooks = selected.some(it => it.allLooks);
    if (includeExtraLooks && !selected.some(it => it.force)) skipExisting = true;

    const startBtn = el("button", { type: "button", class: "btn btn-sm btn-primary" }, "✨ 开始生成");

    const planned = () => allItems.filter(it => {
      if (skipExisting && it.hasImg) return false;
      if (onlyCurrentChapter) return isTargetNeededForChapter(it);
      return includeExtraLooks || !it.extra;
    });
    const plannedLabel = el("div", { class: "muted" });
    const targetLabel = el("div", { class: "muted" });
    const chapterChkText = el("span", null, "");
    const refreshChapterChkText = () => {
      if (!scopeKeys.length) {
        chapterChkText.textContent = "仅补齐本章所需的资产图片（请先选定章节）";
        return;
      }
      const nMatch = allItems.filter(it => (!skipExisting || !it.hasImg) && isTargetNeededForChapter(it)).length;
      if (scopeKeys.length === 1) {
        const shortTitle = scopeTitles[0] ? String(scopeTitles[0]).slice(0, 12) : "当前章";
        chapterChkText.textContent = `仅补齐本章所需的资产图片（${shortTitle} · ${nMatch} 张）`;
      } else {
        chapterChkText.textContent = `仅补齐所选 ${scopeKeys.length} 章所需的资产图片（${nMatch} 张）`;
      }
    };
    const syncSummary = () => {
      const targets = planned();
      const n = targets.length;
      const nLooks = targets.filter(it => it.kind === "character").length;
      targetLabel.textContent = `${failures ? "重试失败项" : "待生图资产"} ${n} 项 · ${targets.slice(0, 5).map(it => [it.item.name, it.lookLabel].filter(Boolean).join(" · ")).join("、")}${n > 5 ? "…" : ""}`;
      plannedLabel.textContent = `本次生成 ${n} 张，包含 ${nLooks} 套角色造型`;
      refreshChapterChkText();
      startBtn.disabled = n === 0;
      startBtn.textContent = n > 0 ? `✨ 开始生成 ${n} 张` : "没有待生成的图片";
    };

    const styleBtn = createStyleCoverButton({
      styles, compact: true,
      placeholder: "沿用各造型设置", empty: "沿用各造型设置",
      onChange: id => { styleId = id; },
    });

    const modelWrap = el("div", { class: "row", style: { alignItems: "center", gap: "4px" } });
    try {
      if (typeof createMod?.buildGroupedModelSelect === "function") {
        const imgSel = createMod.buildGroupedModelSelect(modRes, modelRef, { ariaLabel: "批量生图模型" });
        imgSel.addEventListener("change", () => {
          modelRef = imgSel.value;
          try { localStorage.setItem(AK_BATCH_IMG_MODEL_KEY, modelRef); } catch {}
        });
        modelWrap.append(el("span", { class: "muted", style: { fontSize: "11.5px" } }, "模型"), imgSel);
      }
    } catch {}

    const resSel = el("select", { class: "select select-sm", style: { height: "28px", fontSize: "11.5px" } },
      el("option", { value: "1k", selected: resolution === "1k" }, "1K"),
      el("option", { value: "2k", selected: resolution === "2k" }, "2K")
    );
    resSel.addEventListener("change", () => { resolution = resSel.value; });

    const concSel = el("select", { class: "select select-sm", "aria-label": "生图并发数", style: { height: "28px", fontSize: "11.5px" } },
      ...Array.from({ length: 15 }, (_, index) => {
        const n = index + 1;
        return el("option", { value: String(n), selected: concurrency === n },
          n === 1 ? "1 路串行" : n === 3 ? "3 路并发（推荐）" : `${n} 路并发`);
      })
    );
    concSel.disabled = running;
    if (running) concSel.title = "沿用当前队列的并发数";
    concSel.addEventListener("change", () => { concurrency = Number(concSel.value) || 3; });

    const skipChk = el("input", { type: "checkbox", checked: skipExisting });
    skipChk.addEventListener("change", () => { skipExisting = skipChk.checked; syncSummary(); });
    const chapterChk = el("input", { type: "checkbox", checked: onlyCurrentChapter, disabled: !scopeKeys.length });
    chapterChk.addEventListener("change", () => {
      onlyCurrentChapter = chapterChk.checked;
      if (onlyCurrentChapter && !skipExisting) {
        skipExisting = true;
        skipChk.checked = true;
      }
      syncSummary();
    });
    const extraChk = el("input", { type: "checkbox", checked: includeExtraLooks });
    extraChk.addEventListener("change", () => { includeExtraLooks = extraChk.checked; syncSummary(); });

    const runBatchStart = async () => {
      const targets = planned();
      if (targets.some(it => designing.has(kit.id + ":" + it.kind + ":" + it.item.id))) {
        toast("正在补全设计，请稍后再生图");
        return;
      }
      if (!await autosave.flush()) {
        toast("自动保存失败，请重试后再生图", { type: "warn" });
        return;
      }
      const itemsPayload = targets.map(({ kind, item, lookId }) => ({ kind, itemId: item.id, lookId }));
      if (!itemsPayload.length) return;
      const effStyleIds = collectEffectiveStyleIds(kit, targets, styleId);
      if (preflightGeneratePermissions({
        model: modelRef,
        modelRef,
        styles,
        styleIds: effStyleIds,
        stacked: true,
        imageCount: itemsPayload.length,
        actionLabel: `解锁并生成 ${itemsPayload.length} 张`,
        onUnlocked: () => { void runBatchStart(); },
      })) {
        return;
      }
      lastBatchGenRetry = () => { void runBatchStart(); };
      startBtn.disabled = true;
      startBtn.textContent = "启动中…";
      try {
        const res = await api("POST", `/api/asset-kits/${encodeURIComponent(kit.id)}/batch-generate/start`, {
          items: itemsPayload,
          styleId,
          projectStyleId: params.projectStyle?.() || "",
          modelRef,
          resolution,
          concurrency,
          skipExisting,
          includeExtraLooks: includeExtraLooks || onlyCurrentChapter,
        });
        generationEpoch++;
        ui.batchGenJob = res?.job || null;
        if (ui.batchGenJob?.id) _notifiedKitBatchJobs.delete(ui.batchGenJob.id);
        ui.lastBatchGenCompleted = 0;
        clearSelection();
        closeModal();
        if (res?.kit && ui.activeKitId === kit.id) ui.activeKit = { ...ui.activeKit, ...res.kit };
        stopBatchGenPoll();
        ui.batchGenPollTimer = setInterval(() => void pollBatchGenStatus(), 2000);
        if (!switchToImageWithCoachmark()) paint();
        void pollBatchGenStatus();
        toast(`已提交 ${itemsPayload.length} 张，可继续选择其他资产`);
      } catch (e) {
        startBtn.disabled = false;
        syncSummary();
        if (maybeHandleGenerationPermissionError(e, {
          stacked: true,
          styles,
          resolution,
          actionLabel: `解锁并生成 ${itemsPayload.length} 张`,
          onRetry: () => { void runBatchStart(); },
        })) {
          return;
        }
        toast(e?.message || "启动批量生图失败", { type: "error" });
      }
    };
    startBtn.addEventListener("click", () => { void runBatchStart(); });

    const chapterTooltip = scopeKeys.length
      ? `当前范围：${scopeTitles.join("、") || scopeKeys.join("、")}。勾选后仅补齐该章节涉及的角色造型、道具与场景缺图（场景图仍为可选，未出图时会自动拼接文字提示词；后端仍会自动补齐缺失的父素模依赖）`
      : "当前资产库未识别到关联小说章节，请先在上方选定章节";

    const body = el("div", { class: "col", style: { gap: "10px" } },
      el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap", padding: "8px 10px", borderRadius: "8px", background: "rgba(35,31,27,0.03)", border: "1px solid var(--line)" } },
        styleBtn,
        modelWrap,
        el("label", { class: "row", style: { gap: "4px", alignItems: "center", fontSize: "11.5px" } }, el("span", { class: "muted" }, "清晰度"), resSel),
        el("label", { class: "row", style: { gap: "4px", alignItems: "center", fontSize: "11.5px" } }, el("span", { class: "muted" }, "并发"), concSel)
      ),
      plannedLabel,
      targetLabel,
      el("div", { class: "row", style: { gap: "14px", alignItems: "center", flexWrap: "wrap", fontSize: "12px" } },
        el("label", { class: "row", style: { gap: "5px", alignItems: "center", cursor: "pointer" } }, skipChk, el("span", null, "跳过已有且有效的图片")),
        novelDir ? el("label", {
          class: "row",
          style: { gap: "5px", alignItems: "center", cursor: scopeKeys.length ? "pointer" : "not-allowed", opacity: scopeKeys.length ? "1" : "0.6" },
          title: chapterTooltip,
        }, chapterChk, chapterChkText) : null,
        allItems.some(it => it.extra) ? el("label", { class: "row", style: { gap: "5px", alignItems: "center", cursor: "pointer" }, title: "默认只生成每个角色的当前造型三视图；勾选后额外生成其余造型并自动锁脸" }, extraChk, el("span", null, "同时生成当前范围内的附加造型（自动锁脸）")) : null
      )
    );
    syncSummary();
    showModal(`✨ 批量生图 · ${kit.name}`, body, [
      el("button", { type: "button", class: "btn btn-sm", onClick: () => closeModal() }, "取消"),
      startBtn,
    ]);
    } catch (e) {
      toast(`打开批量生图弹窗失败：${e?.message || "请重试"}`, { type: "error" });
    }
  }

  function clearSelection() {
    selectionAnchor = "";
    ui.selectedKeys.clear();
  }

  const entityLists = { character: "characters", prop: "props", scene: "scenes" };
  const findEntity = (kit, kind, id) => kit?.[entityLists[kind]]?.find(x => x.id === id);
  const intersects = keys => keys?.some(key => ui.chapterFilterKeys.includes(key));

  function currentLook(item) {
    const looks = item.looks || [];
    const base = chapterLook(item, ui.chapterFilterKeys);
    const eligible = looks.filter(l => !ui.chapterFilterKeys.length || l === base || intersects(l.chapterKeys) || intersects(l.preferredChapters));
    const preferred = looks.find(l => l.id === chosenLooks.get(item.id));
    if (["待确认", "待更新", "待核对"].includes(statusFilter) && !(preferred && reviewLabel(item, preferred).includes(statusFilter))) {
      const matching = eligible.find(l => reviewLabel(item, l).includes(statusFilter));
      if (matching) return matching;
    }
    return preferred || base;
  }

  function reviewLabel(item, target) {
    return [target.pending || item.pending ? "待确认" : "", target.needsUpdate ? "待更新" : "",
      Object.keys(item.suggestions || {}).length || Object.keys(target.suggestions || {}).length ? "待核对" : ""].filter(Boolean).join(" · ");
  }

  async function updateAsset(kind, item, message = "已保存") {
    const id = ui.activeKitId;
    try {
      const res = await api("POST", `/api/asset-kits/${encodeURIComponent(id)}/items`, { kind, [kind]: item });
      if (disposed || ui.activeKitId !== id) return;
      ui.activeKit = { ...ui.activeKit, ...res.kit };
      if (message) toast(message);
      paint();
      return findEntity(res.kit, kind, item.id);
    } catch (e) {
      toast(e?.message || "保存失败", { type: "error" });
    }
  }

  async function detachChapters(entities) {
    const keys = [...ui.chapterFilterKeys];
    const kitId = ui.activeKitId;
    if (!keys.length || !entities.length) return;
    const label = "从所选章节移除";
    const range = ui.chapterFilterTitles.join("、") || keys.join("、");
    if (!await confirmModal({ title: label, message: `${entities.length} 项资产将从以下 ${keys.length} 章移除：${range}。其他章节和原图保留，重新盘点可再次关联。`, confirmText: label })) return;
    const remove = list => (list || []).filter(k => !keys.includes(k));
    ui.drawerItem = null;
    ui.batchDeleting = true;
    try {
      for (const { kind, item } of entities) {
        if (ui.activeKitId !== kitId || disposed) break;
        const copy = cloneData(item);
        copy.chapterKeys = remove(copy.chapterKeys);
        copy.detachedChapters = [...new Set([...(item.detachedChapters || []), ...keys])];
        for (const l of copy.looks || []) {
          l.chapterKeys = remove(l.chapterKeys);
          l.preferredChapters = remove(l.preferredChapters);
        }
        if (!await updateAsset(kind, copy, "")) return;
      }
      toast(label);
    } finally { ui.batchDeleting = false; paint(); }
  }

  function chapterActions(kind, item) {
    const buttons = [];
    if (!entityLists[kind]) return buttons;
    if (ui.chapterFilterKeys.length) {
      buttons.push(el("button", {
        type: "button", class: "btn btn-sm", onClick: () => void detachChapters([{ kind, item }]),
      }, "从所选章节移除"));
    }
    return buttons;
  }

  function openMergeAssetModal(kind, item) {
    const listName = entityLists[kind];
    if (!listName || !ui.activeKit) return;
    const candidates = (ui.activeKit[listName] || []).filter((other) => other.id !== item.id);
    if (!candidates.length) {
      toast("当前资产库暂无可合并的其他同类资产");
      return;
    }
    const kindLabel = kind === "character" ? "角色" : (kind === "prop" ? "道具" : "场景");
    let query = "";
    let pickedId = "";
    let composing = false;

    const searchIn = el("input", {
      type: "search",
      class: "input",
      placeholder: `搜索要合并到的目标${kindLabel}（名称、身份或特征）…`,
      "aria-label": `搜索目标${kindLabel}`,
    });
    const listBox = el("div", {
      class: "col",
      style: { gap: "6px", maxHeight: "min(420px, 52vh)", overflowY: "auto", paddingRight: "2px" },
    });
    const confirmBtn = el("button", {
      type: "button",
      class: "btn btn-primary",
      disabled: true,
    }, `合并到所选${kindLabel}`);

    let dlg = null;
    const hasOpenParentModal = Boolean(document.querySelector("#app-dialog[open]"));
    const dismiss = () => {
      if (hasOpenParentModal && dlg?._closeSelf) dlg._closeSelf();
      else closeModal();
    };

    const getThumb = (cand) => {
      if (kind === "character") return getCharacterThumb(cand);
      if (kind === "prop") return getPropThumb(cand);
      if (kind === "scene") return getSceneThumb(cand);
      return "";
    };

    const renderList = () => {
      clear(listBox);
      const q = query.trim().toLowerCase();
      const filtered = candidates.filter((cand) => {
        if (!q) return true;
        const hay = [
          cand.name,
          cand.roleTag,
          ...(Array.isArray(cand.aliases) ? cand.aliases : []),
          cand.appearance,
          cand.description,
          cand.id,
        ].filter(Boolean).join(" ").toLowerCase();
        return hay.includes(q);
      });
      if (!filtered.length) {
        listBox.appendChild(el("div", { class: "muted", style: { padding: "20px 12px", textAlign: "center" } }, `没有找到匹配的${kindLabel}`));
        return;
      }
      filtered.forEach((cand) => {
        const isSelected = cand.id === pickedId;
        const thumb = getThumb(cand);
        const desc = String(cand.appearance || cand.description || cand.baseFeatures || "").trim();
        const chCnt = Array.isArray(cand.chapterKeys) ? cand.chapterKeys.length : 0;
        const thumbNode = thumb
          ? bindLocalImgFallback(
              el("img", {
                src: localImg(thumb, 120),
                alt: cand.name || kindLabel,
                style: { width: "44px", height: "44px", objectFit: "cover", borderRadius: "8px", flexShrink: "0", background: "var(--paper)" },
              }),
              { compact: true }
            )
          : el("div", {
              style: {
                width: "44px",
                height: "44px",
                borderRadius: "8px",
                flexShrink: "0",
                display: "flex",
                alignItems: "center",
                justifyContent: "center",
                background: "var(--paper, #f6f3ec)",
                border: "1px solid var(--line, #e3dcd0)",
                color: "var(--ink-muted, #766d62)",
                fontWeight: "700",
                fontSize: "14px",
              },
            }, Array.from(cand.name || kindLabel)[0]);

        listBox.appendChild(el("button", {
          type: "button",
          class: "card row",
          "aria-pressed": String(isSelected),
          style: {
            gap: "10px",
            padding: "8px 10px",
            alignItems: "center",
            textAlign: "left",
            cursor: "pointer",
            borderColor: isSelected ? "var(--accent, #b74227)" : "var(--line, #e3dcd0)",
            background: isSelected ? "#fdf6f2" : "var(--surface, #fffdf9)",
          },
          onClick: () => {
            pickedId = cand.id;
            confirmBtn.disabled = false;
            confirmBtn.textContent = `合并到「${cand.name || cand.id}」`;
            renderList();
          },
        },
          thumbNode,
          el("div", { class: "col", style: { gap: "2px", flex: "1", minWidth: "0" } },
            el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
              el("strong", { style: { fontSize: "13px" } }, cand.name || cand.id),
              cand.roleTag ? el("span", { class: "ani-info-chip" }, cand.roleTag) : null,
              chCnt > 0 ? el("span", { class: "muted", style: { fontSize: "11px" } }, `${chCnt} 章`) : null
            ),
            desc ? el("span", {
              class: "muted",
              style: { fontSize: "11.5px", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" },
            }, desc.slice(0, 56)) : null
          ),
          isSelected ? el("span", { class: "badge badge-accent" }, "✓ 已选") : null
        ));
      });
    };

    searchIn.addEventListener("compositionstart", () => { composing = true; });
    searchIn.addEventListener("compositionend", () => {
      composing = false;
      query = searchIn.value;
      renderList();
    });
    searchIn.addEventListener("input", (e) => {
      if (composing || e.isComposing) return;
      query = searchIn.value;
      renderList();
    });
    searchIn.addEventListener("keydown", (e) => {
      if (composing || e.isComposing || e.keyCode === 229) return;
      if (e.key === "Enter") e.preventDefault();
    });

    confirmBtn.addEventListener("click", async () => {
      const dest = candidates.find((x) => x.id === pickedId);
      if (!dest) return;
      if (!await confirmModal({
        title: `合并${kindLabel}`,
        message: `将「${item.name}」合并到「${dest.name}」并保留全部章节关联与造型信息，合并后无法撤销。`,
        confirmText: "确认合并",
      })) return;
      confirmBtn.disabled = true;
      confirmBtn.textContent = "合并中…";
      try {
        const result = await api("POST", `/api/asset-kits/${encodeURIComponent(ui.activeKitId)}/items/merge`, {
          kind,
          sourceId: item.id,
          targetId: dest.id,
        });
        ui.activeKit = result.kit;
        ui.drawerItem = { kind, itemId: dest.id };
        dismiss();
        toast(`已将「${item.name}」合并到「${dest.name}」`);
        paint();
      } catch (e) {
        confirmBtn.disabled = false;
        confirmBtn.textContent = `合并到「${dest.name || dest.id}」`;
        toast(e?.message || "合并失败", { type: "error" });
      }
    });

    renderList();
    const body = el("div", { class: "col", style: { gap: "10px", minWidth: "min(460px, 84vw)" } },
      el("p", { class: "muted", style: { margin: 0, fontSize: "12px" } },
        `把「${item.name}」的关联章节与记录归并到另一个已有${kindLabel}名下（支持输入关键词快速筛选）：`
      ),
      searchIn,
      listBox
    );
    dlg = (hasOpenParentModal ? showStackedModal : showModal)(
      `合并${kindLabel} · ${item.name}`,
      body,
      [
        el("button", { type: "button", class: "btn btn-sm", onClick: dismiss }, "取消"),
        confirmBtn,
      ]
    );
    requestAnimationFrame(() => searchIn.focus({ preventScroll: true }));
  }

  function reviewPanel(kind, item, target) {
    const panel = el("div", { class: "col ak-review" });
    const keys = target.chapterKeys || item.chapterKeys || [];
    panel.append(el("span", { class: "muted" }, `共用 ${keys.length} 章 · 编辑自动同步${reviewLabel(item, target) ? " · " + reviewLabel(item, target) : ""}`));
    for (const source of new Set([item, target])) {
      for (const [field, value] of Object.entries(source.suggestions || {})) {
        const resolve = use => {
          const copy = cloneData(item);
          const dest = source === item ? copy : copy.looks.find(l => l.id === target.id);
          delete dest.suggestions[field];
          if (use) dest[field] = value;
          void updateAsset(kind, copy);
        };
        const ambiguous = field === "ambiguous";
        panel.append(el("div", { class: "ak-suggestion" },
          el("strong", null, ambiguous ? "同名资产，请核对" : field === "baseFeatures" ? "基础特征差异" : "提示词差异"),
          ambiguous ? null : el("div", null, "当前：" + (source[field] ?? "")),
          ambiguous ? null : el("div", null, "盘点建议：" + (value ?? "")),
          el("button", { type: "button", class: "btn btn-sm", onClick: () => resolve(false) }, ambiguous ? "保留独立资产" : "保留当前"),
          ambiguous ? null : el("button", { type: "button", class: "btn btn-sm", onClick: () => resolve(true) }, "采纳建议")
        ));
      }
    }
    const candidates = ui.activeKit[entityLists[kind]].filter(other => other.id !== item.id);
    if (candidates.length && item.suggestions?.ambiguous) {
      panel.append(el("div", { class: "row" },
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => openMergeAssetModal(kind, item),
        }, kind === "character" ? "合并到其他角色…" : "合并到已有资产…")
      ));
    }
    if (target.previousImages?.length) panel.append(el("button", {
      type: "button", class: "pc-link-btn", onClick: () => openMediaLightbox({ items: target.previousImages.map(path => ({ path, title: item.name })), index: target.previousImages.length - 1, title: "历史图片" }),
    }, `历史图片 (${target.previousImages.length})`));
    return panel;
  }

  async function fallbackDesignOneItem(kind, item) {
    const kit = ui.activeKit || {};
    try {
      const payload = {
        dir: kit.linkedNovelStudioDir || "",
        kitId: kit.id || "",
        kind,
        id: item.id || "",
        name: item.name || "",
        roleTag: item.roleTag || "",
        identity: item.identity || item.roleTag || "",
        outfitScene: item.outfitScene || "",
        aliases: item.aliases || [],
        clues: kind === "character" ? (item.appearance || "") : (item.description || ""),
        looks: (item.looks || []).map((lk) => ({ label: lk.label || "", periodTag: lk.periodTag || "", identity: lk.identity || item.roleTag || "", outfitScene: lk.outfitScene || lk.periodTag || "", clues: lk.appearance || "" })),
        genre: kit.genre || "",
        eraSpec: kit.eraSpec || "",
        worldSetting: kit.worldSetting || kit.summary || "",
      };
      const res = await api("POST", "/api/novel-studio/assets/scan/design-one", payload);
      return res?.item || null;
    } catch (e) {
      toast(`「${item.name}」补全失败：${e?.message || "请重试"}`, { type: "error" });
      return null;
    }
  }

  // A card and its detail pane may be editable at the same time.
  function linkEditors(input, kind, item, targetId) {
    input.dataset.assetEditor = JSON.stringify([kind, item.id, targetId]);
    input.addEventListener("input", () => {
      if (!input.isConnected) return;
      for (const peer of root.querySelectorAll("textarea[data-asset-editor]")) {
        if (peer !== input && peer.dataset.assetEditor === input.dataset.assetEditor) peer.value = input.value;
      }
    });
  }

  function characterStudioButton(kit, item, lookId, primary = false) {
    return el("button", {
      type: "button", class: "btn btn-sm " + (primary ? "btn-primary" : "cs-launch"),
      title: "编辑角色造型、档案和音色",
      onClick: async () => {
        if (await autosave.flush()) launchCharacterStudio(kit, item, { lookId });
      },
    }, "角色工作台");
  }

  function textCard(kind, item, target, check, open, key, img, pick) {
    const designOne = params.designOneItem || fallbackDesignOneItem;
    const draftKey = [ui.activeKitId, key, target.id].join(":");
    const designKey = ui.activeKitId + ":" + key;
    const field = kind === "character" ? "appearance" : "description";
    const edit = el("textarea", { class: "textarea", rows: 4, "aria-label": item.name + "提示词",
      placeholder: "填写静态视觉描述…", onInput: e => drafts.set(draftKey, e.target.value) });
    edit.value = drafts.get(draftKey) ?? target[field] ?? "";
    linkEditors(edit, kind, item, target.id);
    const kit = ui.activeKit;
    const auto = autosave.bind(edit, async () => {
      const value = edit.value;
      const copy = cloneData(item);
      const dest = kind === "character" ? copy.looks.find(l => l.id === target.id) : copy;
      dest[field] = value.trim();
      if (kind === "character" && copy.activeLookId === target.id) copy.appearance = dest.appearance;
      await persistEdit(kit, kind, item, { kind, [kind]: copy });
      if (drafts.get(draftKey) === value) drafts.delete(draftKey);
      designFailed.delete(draftKey);
    });
    const select = item.looks?.length > 1 ? el("select", { class: "select select-sm", "aria-label": "当前造型", onChange: e => {
      chosenLooks.set(item.id, e.target.value);
      if (ui.drawerItem?.itemId === item.id) ui.drawerItem.lookId = e.target.value;
      paint();
    } }, ...item.looks.map(l => el("option", { value: l.id, selected: target.id === l.id }, l.label))) : null;
    const label = reviewLabel(item, target);
    const job = ui.batchGenJob?.kitId === ui.activeKitId ? ui.batchGenJob : null;
    const failed = job?.failedKeys?.[kind === "character" ? key + ":" + target.id : key];
    const genKey = generationKey(kind, item, target !== item ? target.id : "");
    const vBadge = kind === "character" ? voiceBadge(kit, item, target) : null;
    const card = el("div", { class: "nsas-item" + (check.checked ? " is-checked" : ""), "data-ak-key": key, "data-ak-target": genKey,
      onClick: e => {
        if (e.target.closest("button, input, textarea, select, label")) return;
        if (ui.selectedKeys.size || e.ctrlKey || e.metaKey || e.shiftKey) { check.focus({ preventScroll: true }); pick(e); }
        else if (autosave.busy()) autosave.flush().then(ok => { if (ok && card.isConnected) open(); });
        else open();
      } },
      el("div", { class: "row ak-text-head" }, check, el("strong", null, item.name),
        el("span", { class: "ani-info-chip" }, item.roleTag || ({ character: "角色", prop: "道具", scene: "场景" })[kind]),
        item.scope ? el("span", { class: "ani-info-chip" }, ({ core: "核心", arc: "本篇", ephemeral: "龙套" })[item.scope] || item.scope) : null,
        label ? el("span", { class: "ak-status" }, label) : null,
        kind === "character" ? characterStudioButton(kit, item, target.id) : null,
        el("button", { type: "button", class: "pc-link-btn", onClick: open }, "详情")),
      (select || vBadge) ? el("div", { class: "ak-look-voice" }, select, vBadge) : null,
      el("div", { class: "ak-text-media" }, edit),
      failed ? el("span", { class: "muted", title: failed }, "上次生成失败，可重试") : null,
      el("div", { class: "row ak-text-head" },
        el("span", { class: "muted" }, `${item.chapterKeys?.length || 0} 章`),
        designOne ? el("button", {
          type: "button", class: "ak-design-btn", "aria-live": "polite",
          onClick: async () => {
            if (designing.has(designKey)) return;
            designing.add(designKey);
            const request = cloneData(item);
            request[field] = edit.value;
            const look = request.looks?.find(l => l.id === target.id);
            if (look) look.appearance = edit.value;
            designViews.get(designKey)?.();
            try {
              const result = await designOne(kind, request);
              if (disposed) return;
              const value = result?.looks?.find(l => l.label === target.label)?.appearance || result?.[field];
              if (value?.trim()) {
                if (kind === "character" && result.voicePrompt && !item.voicePrompt && !item.voiceId) {
                  item.voicePrompt = result.voicePrompt;
                  const oldVoiceEl = card.querySelector(".voice-status");
                  if (oldVoiceEl) {
                    const nextVoiceEl = voiceBadge(kit, item, target);
                    if (nextVoiceEl) oldVoiceEl.replaceWith(nextVoiceEl);
                    else oldVoiceEl.remove();
                  }
                }
                drafts.set(draftKey, value);
                designFailed.delete(draftKey);
                edit.value = value;
                edit.dispatchEvent(new Event("input", { bubbles: true }));
                if (!edit.isConnected) auto.schedule();
              } else {
                designFailed.add(draftKey);
              }
            } finally {
              designing.delete(designKey);
              if (!disposed) designViews.get(designKey)?.();
            }
          },
        }) : null,
        auto.status,
        el("button", { type: "button", class: "btn btn-sm btn-primary ak-generate-one", onClick: async () => {
          const saved = await autosave.flush() && item;
          if (saved) void openBatchGenerateModal(ui.activeKit, [{ kind, item: saved, hasImg: Boolean(img), force: true }]);
        } }, failed ? "重试" : img ? "重新生图" : "生图")
      )
    );
    if (designOne) {
      // Update just this card so another card's editor keeps its caret and focus.
      const button = card.querySelector(".ak-design-btn");
      const syncDesign = () => {
        const busy = designing.has(designKey);
        const label = busy ? "设计中…" : designFailed.has(draftKey) ? "重试设计" : "补全设计";
        card.classList.toggle("is-designing", busy);
        card.setAttribute("aria-busy", String(busy));
        button.textContent = label;
        button.setAttribute("aria-label", label);
        button.disabled = edit.readOnly = busy;
        if (select) select.disabled = busy;
        if (!busy && drafts.has(draftKey)) edit.value = drafts.get(draftKey);
        for (const action of card.querySelectorAll(".btn")) {
          action.disabled = busy || (action.classList.contains("ak-generate-one") && Boolean(generationState(genKey)));
        }
      };
      designViews.set(designKey, syncDesign);
      syncDesign();
    }
    return card;
  }

  async function quickDeleteItem(kit, kind, itemId, label) {
    const ok = await confirmModal({
      title: "删除",
      message: `确定将「${label || itemId}」从整个资产库删除吗？关联章节 ${findEntity(kit, kind, itemId)?.chapterKeys?.length || 0} 个。删除后无法撤销，重新盘点可再次识别。`,
      tone: "danger",
      confirmText: "删除",
    });
    if (!ok) return;
    try {
      await api("POST", `/api/asset-kits/${encodeURIComponent(kit.id)}/items/delete`, { kind, itemId });
      if (ui.drawerItem?.kind === kind && ui.drawerItem?.itemId === itemId) ui.drawerItem = null;
      ui.selectedKeys.delete(`${kind}:${itemId}`);
      await refreshKits(kit.id);
      pulseAnchor(null, "muted");
    } catch (e) {
      toast(e?.message || "删除失败", { type: "error" });
    }
  }

  async function batchDeleteSelected(kit) {
    const entries = Array.from(ui.selectedKeys).map((k) => {
      const idx = k.indexOf(":");
      return idx > 0 ? { kind: k.slice(0, idx), itemId: k.slice(idx + 1) } : null;
    }).filter(Boolean);
    if (!entries.length || ui.batchDeleting) return;
    const ok = await confirmModal({
      title: `批量删除（${entries.length} 项）`,
      message: `确定将选中的 ${entries.length} 项资产从整个资产库删除吗？涉及 ${new Set(entries.flatMap(e => findEntity(kit, e.kind, e.itemId)?.chapterKeys || [])).size} 章。删除后无法撤销，重新盘点可再次识别。`,
      tone: "danger",
      confirmText: `删除 (${entries.length})`,
    });
    if (!ok) return;
    ui.batchDeleting = true;
    paint();
    let done = 0;
    let fail = 0;
    try {
      for (const { kind, itemId } of entries) {
        try {
          await api("POST", `/api/asset-kits/${encodeURIComponent(kit.id)}/items/delete`, { kind, itemId });
          if (ui.drawerItem?.kind === kind && ui.drawerItem?.itemId === itemId) ui.drawerItem = null;
          done++;
        } catch {
          fail++;
        }
      }
      clearSelection();
      await refreshKits(kit.id);
      if (fail === 0) pulseAnchor(null, "muted");
      else toast(`已移入 ${done} 项，${fail} 项失败`, { type: "error" });
    } finally {
      ui.batchDeleting = false;
      paint();
    }
  }

  async function refreshKits(selectId = "", { parallelKnownKit = false } = {}) {
    const requestedId = String(selectId || "").trim();
    const knownKitId = parallelKnownKit ? (requestedId || String(ui.activeKitId || "").trim()) : "";
    let prefetchedKitRes = null;
    if (knownKitId) {
      const [listRes, kitRes] = await Promise.all([
        api("GET", "/api/asset-kits").catch(() => ({ items: [] })),
        api("GET", `/api/asset-kits/${encodeURIComponent(knownKitId)}`).catch(() => null),
      ]);
      if (disposed) return;
      ui.kits = Array.isArray(listRes?.items) ? listRes.items : [];
      prefetchedKitRes = kitRes;
    } else {
      const res = await api("GET", "/api/asset-kits").catch(() => ({ items: [] }));
      if (disposed) return;
      ui.kits = Array.isArray(res?.items) ? res.items : [];
    }
    if (embedded && !ui.kits.some(k => k.id === params.kitId)) ui.kits.push({ id: params.kitId });
    if (requestedId) ui.activeKitId = requestedId;
    if (!ui.kits.some((k) => k.id === ui.activeKitId)) {
      ui.activeKitId = ui.kits[0]?.id || "kit_default";
    }
    await loadActiveKit(prefetchedKitRes && ui.activeKitId === knownKitId ? prefetchedKitRes : undefined);
  }

  function linkedNovelDirOf(kit) {
    if (!kit) return "";
    if (params.projectDir) return params.projectDir;
    if (kit.linkedNovelStudioDir) return kit.linkedNovelStudioDir;
    if (retNovelCtx?.projectDir && (!params.kitId || kit.id === params.kitId)) return retNovelCtx.projectDir;
    return "";
  }

  async function ensureNovelTreeForKit(kit) {
    const dir = linkedNovelDirOf(kit);
    if (!dir) return null;
    if (ui.novelTreeCache.has(dir)) return ui.novelTreeCache.get(dir);
    try {
      const res = await api("GET", `/api/novel-studio/tree?dir=${encodeURIComponent(dir)}`);
      const volumes = res?.volumes || [];
      const flatChapters = [];
      volumes.forEach((v) => (v.chapters || []).forEach((c) => flatChapters.push({ ...c, volumeDir: v.dir || "" })));
      const info = {
        dir,
        volumes,
        flatChapters,
        lastReadKey: res?.manifest?.lastRead?.chapterKey || "",
        adaptation: res?.adaptation || res?.manifest?.activeAdaptation || "",
      };
      ui.novelTreeCache.set(dir, info);
      return info;
    } catch {
      return null;
    }
  }

  async function applyKitChapterFilter(kit, keys) {
    const clean = Array.isArray(keys) ? keys.filter(Boolean) : [];
    if (!clean.length) {
      ui.drawerItem = null;
      chosenLooks.clear();
      ui.chapterFilterKeys = [];
      ui.chapterFilterTitles = [];
      ui.chapterMatch = null;
      ui.selectedKeys.clear();
      paint();
      return;
    }
    const dir = linkedNovelDirOf(kit);
    if (!dir) return;
    ui.chapterFiltering = true;
    paint();
    try {
      const treeInfo = await ensureNovelTreeForKit(kit);
      const res = await api("POST", "/api/novel-studio/chapters/match-assets", {
        dir,
        adaptation: treeInfo?.adaptation || "",
        assetKitId: kit.id,
        chapterKeys: clean,
      });
      if (disposed || ui.activeKitId !== kit.id) return;
      ui.drawerItem = null;
      chosenLooks.clear();
      ui.chapterFilterKeys = res?.chapterKeys || clean;
      ui.chapterFilterTitles = res?.chapterTitles || [];
      ui.chapterMatch = {
        charIds: new Set(res?.kit?.charIds || []),
        propIds: new Set(res?.kit?.propIds || []),
        sceneIds: new Set(res?.kit?.sceneIds || []),
      };
      ui.selectedKeys.clear();
    } catch (e) {
      toast(e?.message || "章节资产匹配失败", { type: "error" });
    } finally {
      ui.chapterFiltering = false;
      if (!disposed) paint();
    }
  }

  async function openKitChapterPicker(kit) {
    const info = await ensureNovelTreeForKit(kit);
    if (!info || !info.flatChapters.length) {
      toast("未找到关联小说章节目录", { type: "warn" });
      return;
    }
    const curKey = (retNovelCtx && retNovelCtx.projectDir === info.dir && retNovelCtx.chapterKey) || info.lastReadKey || "";
    openChapterFilterModal({
      title: `📖 按章节筛选 · ${kit.name}`,
      subtitle: "筛选后仅浏览选定章节涉及的角色、道具与场景，可直接对当前视图全选或批量生图。",
      volumes: info.volumes,
      flatChapters: info.flatChapters,
      selectedKeys: ui.chapterFilterKeys,
      currentChapterKey: curKey,
      onApply: (keys) => void applyKitChapterFilter(kit, keys),
    });
  }

  function isKitItemInChapterFilter(kind, item) {
    if (!ui.chapterMatch) return true;
    if (ui.chapterFilterKeys.every(key => item.detachedChapters?.includes(key))) return false;
    if (ui.chapterFilterKeys.length > 0 && Array.isArray(item?.chapterKeys)) {
      if (item.chapterKeys.some((k) => ui.chapterFilterKeys.includes(k))) return true;
    }
    if (kind === "character") return ui.chapterMatch.charIds.has(item.id);
    if (kind === "prop") return ui.chapterMatch.propIds.has(item.id);
    if (kind === "scene") return ui.chapterMatch.sceneIds.has(item.id);
    return false; // when filtering by novel chapters, hide unrelated refs/prompts unless searching
  }

  async function loadActiveKit(prefetchedRes) {
    if (!ui.activeKitId) return;
    if (ui.activeKit?.id !== ui.activeKitId) {
      statusFilter = "all";
      ui.drawerItem = null;
      chosenLooks.clear();
      ui.chapterFilterKeys = [];
      ui.chapterFilterTitles = [];
      ui.chapterMatch = null;
      clearSelection();
    }
    try {
      const id = ui.activeKitId;
      const res = prefetchedRes !== undefined
        ? prefetchedRes
        : await api("GET", `/api/asset-kits/${encodeURIComponent(id)}`);
      if (disposed || id !== ui.activeKitId) return;
      ui.activeKit = res?.kit || null;
      if (ui.activeKit) {
        params.onKitLoaded?.(ui.activeKit);
        const dir = linkedNovelDirOf(ui.activeKit);
        const hasLinkedNovel = Boolean(dir || ui.activeKit.linkedNovelProjectId || ui.activeKit.linkedArticleIndexPath);
        dialogue = dialogueIndex(((hasLinkedNovel || focusVoice) && ui.activeKit.characters?.length) ? { kitId: id, dir, hasLinkedNovel } : null);
        const current = dialogue;
        if (voiceFilters.includes(statusFilter)) {
          await current.done;
          if (disposed || current !== dialogue || id !== ui.activeKitId) return;
        }
      }
    } catch {
      ui.activeKit = null;
    }
    paint();
    if (focusVoice && ui.activeKit?.id === params.kitId) {
      const ch = ui.activeKit.characters?.find(c => c.id === focusVoice);
      focusVoice = "";
      if (ch) launchCharacterStudio(ui.activeKit, ch, { initialMode: "voice", initialOpenAI: false });
      else pulseAnchor(null, "muted");
    }
    if (ui.activeKit && linkedNovelDirOf(ui.activeKit)) {
      if (initialChapter) {
        const key = initialChapter;
        initialChapter = "";
        await applyKitChapterFilter(ui.activeKit, [key]);
        if (!disposed) root.scrollIntoView({ block: "nearest" });
      } else {
        void ensureNovelTreeForKit(ui.activeKit);
      }
    }
    void pollBatchGenStatus().then(() => {
      if (ui.batchGenJob?.status === "running" && ui.batchGenJob.kitId === ui.activeKitId && !ui.batchGenPollTimer) {
        ui.batchGenPollTimer = setInterval(() => void pollBatchGenStatus(), 2000);
      }
    });
    void pollBatchDesignStatus().then(() => {
      if (ui.batchDesignJob?.status === "running" && ui.batchDesignJob.kitId === ui.activeKitId && !ui.batchDesignPollTimer) {
        ui.batchDesignPollTimer = setInterval(() => void pollBatchDesignStatus(), 1200);
      }
    });
  }

  async function ensureStylesCatalog() {
    if (ui.stylesCatalog.length) return ui.stylesCatalog;
    ui.stylesCatalog = await loadAllStyles();
    return ui.stylesCatalog;
  }

  async function openNewKitModal({ onSwitchAI = null } = {}) {
    const styles = await ensureStylesCatalog();
    const nameIn = el("input", { class: "input", placeholder: "如：情侣日常 IP、咖啡干货博主" });
    const sumIn = el("input", { class: "input", placeholder: "一句话简介（选填）" });
    let pickedStyleId = "";
    const styleBtn = createStyleCoverButton({
      styles,
      value: pickedStyleId,
      placeholder: "点击选择默认画风（选填）",
      block: true,
      onChange: (v) => { pickedStyleId = v; },
    });
    const btn = el("button", {
      type: "button",
      class: "btn btn-primary",
      onClick: async () => {
        const name = nameIn.value.trim();
        if (!name) { toast("请输入资产库名称"); return; }
        btn.disabled = true;
        try {
          const res = await api("POST", "/api/asset-kits", {
            name,
            summary: sumIn.value.trim(),
            defaultStyleId: pickedStyleId,
          });
          closeModal();
          ui.drawerItem = null;
          await refreshKits(res?.kit?.id);
          pulseAnchor();
        } catch (e) {
          toast(e?.message || "创建失败", { type: "error" });
          btn.disabled = false;
        }
      },
    }, "创建");
    const newKitSession = getAssetArchitectSessionSummary("");
    const switchAIBtn = el("button", {
      type: "button",
      class: "btn btn-sm" + (newKitSession ? " btn-accent-soft" : ""),
      style: { marginRight: "auto" },
      title: newKitSession ? "切回 AI 资产构建工坊并恢复刚才的对话与蓝图进度" : "切换到对话式 AI 资产构建工坊",
      onClick: () => {
        const seed = [nameIn.value.trim(), sumIn.value.trim()].filter(Boolean).join("：");
        closeModal();
        if (typeof onSwitchAI === "function") onSwitchAI(seed);
        else void launchArchitectView({ targetKit: null, styles, ctx, initialPrompt: seed, onCommitted: (id) => void refreshKits(id), onSwitchManual: () => void openNewKitModal() });
      },
    }, newKitSession?.committing || newKitSession?.busy ? "⏳ 切回 AI 工坊（生成中）" : (newKitSession ? "✨ 切回 AI 工坊（恢复进度）" : "✨ 切换到 AI 构建工坊"));
    showModal("新建资产库（手动）", el("div", { class: "col", style: { gap: "10px" } },
      el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "名称"), nameIn),
      el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "简介"), sumIn),
      el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "默认画风"), styleBtn)
    ), [switchAIBtn, el("button", { type: "button", class: "btn", onClick: () => closeModal() }, "取消"), btn]);
    setTimeout(() => nameIn.focus(), 40);
  }

  async function openSwitchStyleModal(kit, { openPickerImmediately = false } = {}) {
    const styles = await ensureStylesCatalog();
    let picked = kit.defaultStyleId || "";
    const styleBtn = createStyleCoverButton({
      styles,
      value: picked,
      placeholder: "点击从画风库挑选",
      block: true,
      allowClear: false,
      onChange: (v) => { picked = v; },
    });
    const clearCb = el("input", { type: "checkbox" });
    const saveBtn = el("button", {
      type: "button",
      class: "btn btn-primary",
      onClick: async () => {
        const sid = String(picked || "").trim();
        if (!sid) { toast("请先选择一个画风"); return; }
        saveBtn.disabled = true;
        try {
          const res = await api("POST", `/api/asset-kits/${encodeURIComponent(kit.id)}/switch-style`, {
            styleId: sid,
            clearRefs: clearCb.checked,
          });
          if (res?.kit) ui.activeKit = { ...ui.activeKit, ...res.kit };
          closeModal();
          await refreshKits(kit.id);
          const stObj = findStyleObj(styles, sid);
          pulseAnchor();
        } catch (e) {
          toast(e?.message || "切换画风失败", { type: "error" });
          saveBtn.disabled = false;
        }
      },
    }, "确认切换");
    showModal("切换默认画风", el("div", { class: "col", style: { gap: "10px" } },
      styleBtn,
      el("label", { class: "row", style: { gap: "6px", alignItems: "center", fontSize: "12.5px", cursor: "pointer" } },
        clearCb,
        "同时清空旧画风的定妆图（不勾选则自动保留为带旧画风标签的历史造型）"
      )
    ), [el("button", { type: "button", class: "btn", onClick: () => closeModal() }, "取消"), saveBtn]);
    if (openPickerImmediately) {
      setTimeout(() => styleBtn.click(), 40);
    }
  }

  function openKitSettingsModal(kit) {
    const nameIn = el("input", { class: "input", value: kit.name || "" });
    const sumIn = el("input", { class: "input", value: kit.summary || "" });
    const eraIn = el("input", { class: "input", value: kit.eraSpec || "", placeholder: "如：现代都市、架空明制" });
    const pName = el("input", { class: "input", value: kit.persona?.name || "", placeholder: "博主名称（选填）" });
    const pNiche = el("input", { class: "input", value: kit.persona?.niche || "", placeholder: "领域定位（选填）" });
    const pTone = el("input", { class: "input", value: kit.persona?.tone || "", placeholder: "口吻风格（如：温暖治愈、犀利干货）" });
    const pTaboos = el("input", { class: "input", value: kit.persona?.taboos || "", placeholder: "禁忌词/避雷（选填）" });
    const form = el("div", { class: "col", style: { gap: "10px" } });
    const auto = autosave.bind(form, async () => {
      const hasPersona = Boolean(pName.value.trim() || pNiche.value.trim() || pTone.value.trim() || pTaboos.value.trim());
      const res = await api("POST", "/api/asset-kits", {
        id: kit.id,
        name: nameIn.value.trim(),
        summary: sumIn.value.trim(),
        eraSpec: eraIn.value.trim(),
        clearPersona: !hasPersona,
        persona: hasPersona ? {
          ...(kit.persona || {}),
          name: pName.value.trim() || nameIn.value.trim(),
          niche: pNiche.value.trim(),
          tone: pTone.value.trim(),
          taboos: pTaboos.value.trim(),
        } : null,
      });
      if (res?.kit) {
        Object.assign(kit, res.kit);
        const summary = ui.kits.find(k => k.id === kit.id);
        if (summary) Object.assign(summary, res.kit);
        if (!disposed) paint();
      }
    });
    const delBtn = !kit.isDefaultInbox ? el("button", {
      type: "button",
      class: "btn btn-danger",
      onClick: async () => {
        if (!await autosave.flush()) return;
        const ok = await confirmModal({
          title: `删除资产库「${kit.name}」`,
          message: "删除后库列表将不再显示该资产库（托管图片文件会保留，避免影响历史画布）。",
          tone: "danger",
          confirmText: "确认删除",
        });
        if (!ok) return;
        await api("DELETE", `/api/asset-kits/${encodeURIComponent(kit.id)}`);
        closeModal();
        ui.drawerItem = null;
        await refreshKits("kit_default");
        pulseAnchor(null, "muted");
      },
    }, "删除此库") : null;
    form.append(
      el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "库名称"), nameIn),
      el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "简介 / 世界观摘要"), sumIn),
      el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "时代 / 服制锚点"), eraIn),
      el("hr", { style: { border: "none", borderTop: "1px dashed var(--line)", margin: "4px 0" } }),
      el("strong", { style: { fontSize: "12.5px" } }, "博主身份 / 口吻（可选，小红书批跑复用）"),
      pName, pNiche, pTone, pTaboos
    );
    showModal("资产库设置与博主口吻", form, [delBtn, auto.status,
      el("button", { type: "button", class: "btn", onClick: async () => {
        if (await autosave.flush()) closeModal();
      } }, "完成")].filter(Boolean));
  }

  async function generateAssetSheet({ kind, id = "", name = "", roleTag = "", baseFeatures = "", lookId = "", lookLabel = "", periodTag = "", age = "", identity = "", outfitScene = "", baseRefPath = "", deriveMode = "", inscription = "", description = "", styleId = "", layout = "", ratio = "", onUnlocked = null }) {
    const kit = ui.activeKit;
    const effMode = deriveMode || (baseRefPath ? "lock_face" : "independent");
    const effStyle = styleId || params.projectStyle?.() || kit?.defaultStyleId || "";
    const [styles, layouts, effModelRef] = await Promise.all([
      ensureStylesCatalog(),
      layout ? ensureLayoutsCatalog() : Promise.resolve([]),
      resolveDefaultImageModelRef(""),
    ]);
    const effStyleIds = collectEffectiveStyleIds(kit, [], effStyle);
    if (preflightGeneratePermissions({
      model: effModelRef,
      modelRef: effModelRef,
      styles,
      layouts,
      styleIds: effStyleIds,
      layoutIds: layout ? [layout] : [],
      stacked: true,
      actionLabel: "绘制定妆图",
      onUnlocked,
    })) {
      const blocked = new Error("");
      blocked._permissionHandled = true;
      throw blocked;
    }
    try {
      const res = await api("POST", "/api/canvas/novel/asset-image", {
        kind,
        id,
        name,
        roleTag,
        baseFeatures,
        lookId,
        lookLabel,
        periodTag,
        identity,
        outfitScene,
        baseRefPath: effMode === "independent" ? "" : baseRefPath,
        lockBaseRef: effMode !== "independent" && Boolean(baseRefPath),
        deriveMode: effMode,
        inscription,
        description,
        eraSpec: kit?.eraSpec || "",
        worldSummary: kit?.summary || "",
        style: effStyle,
        layout,
        ratio,
        wait: true,
      });
      return res?.path || res?.image?.path || "";
    } catch (e) {
      if (maybeHandleGenerationPermissionError(e, {
        stacked: true,
        styles,
        layouts,
        actionLabel: "重新绘制定妆图",
        onRetry: onUnlocked,
      })) {
        const handled = new Error("");
        handled._permissionHandled = true;
        throw handled;
      }
      throw e;
    }
  }

  async function openCreateItemModal(defaultKind, { onSwitchAI = null } = {}) {
    const kit = ui.activeKit;
    if (!kit) return;
    const styles = await ensureStylesCatalog();
    let kind = defaultKind && defaultKind !== "all" && defaultKind !== "prompt" ? defaultKind : "character";
    let sourceMode = kind === "ref" ? "works" : "generate"; // generate | works | upload
    let viewKey = kind === "character" ? "three_view" : (kind === "prop" ? "square" : "wide");
    let pickedStyleId = "";
    let pickedImagePath = "";
    let uploadedDataUrl = "";

    const kindSel = el("select", { class: "select" },
      el("option", { value: "character", selected: kind === "character" }, "👤 角色（支持多造型/多画风）"),
      el("option", { value: "prop", selected: kind === "prop" }, "🗡️ 道具"),
      el("option", { value: "scene", selected: kind === "scene" }, "🏞️ 场景"),
      el("option", { value: "ref", selected: kind === "ref" }, "🖼️ 零散参考图 / Logo")
    );
    const nameIn = el("input", { class: "input", placeholder: "名称（如：林晚）" });
    const roleIn = el("input", { class: "input", placeholder: "角色标签（如：女主 / 男主 / 配角）" });
    const inscIn = el("input", { class: "input", placeholder: "表面真实铭文/题字（留空则无字）" });
    const descIn = el("textarea", { class: "textarea", rows: "4", placeholder: "描述（40~80字自包含外貌与穿搭，AI 将据此直接生成定妆图）" });
    const catSel = el("select", { class: "select" },
      ...PROMPT_CATEGORIES.map((c) => el("option", { value: c.key }, c.label))
    );

    const styleBtn = createStyleCoverButton({
      styles,
      value: pickedStyleId,
      inherit: params.projectStyle?.() || kit.defaultStyleId || "",
      placeholder: "选择画风",
      empty: "跟随默认画风",
      block: true,
      onChange: (v) => { pickedStyleId = v; },
    });

    const viewPillsHost = el("div", { class: "ak-view-pills" });
    const renderViewPills = () => {
      clear(viewPillsHost);
      const opts = kind === "character" ? CHAR_VIEW_OPTIONS : (kind === "prop" ? PROP_VIEW_OPTIONS : SCENE_VIEW_OPTIONS);
      if (!opts.some((o) => o.key === viewKey)) viewKey = opts[0].key;
      opts.forEach((o) => {
        viewPillsHost.appendChild(el("button", {
          type: "button",
          class: "ak-view-pill" + (viewKey === o.key ? " is-active" : ""),
          onClick: () => { viewKey = o.key; renderViewPills(); },
        }, o.label));
      });
    };

    const previewImg = bindLocalImgFallback(el("img", {
      class: "hidden",
      alt: "图片预览",
      title: "点击放大预览",
      style: { maxHeight: "150px", width: "100%", borderRadius: "8px", objectFit: "contain", background: "var(--card)", cursor: "zoom-in" },
      onClick: () => {
        const src = pickedImagePath || uploadedDataUrl;
        if (src) openMediaLightbox({ items: [{ path: src, title: nameIn.value.trim() || "图片预览" }], title: nameIn.value.trim() || "图片预览" });
      },
    }), { compact: true });
    const fileIn = el("input", { type: "file", accept: "image/*", class: "hidden" });
    fileIn.addEventListener("change", async () => {
      const f = fileIn.files?.[0];
      if (!f) return;
      uploadedDataUrl = await readFileAsDataURL(f);
      pickedImagePath = "";
      previewImg.src = uploadedDataUrl;
      previewImg.classList.remove("hidden");
    });

    const analyzeBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: async () => {
        if (!uploadedDataUrl && !pickedImagePath) { toast("请先选择一张参考图"); return; }
        analyzeBtn.disabled = true;
        analyzeBtn.textContent = "⏳ 反推中…";
        try {
          const res = await api("POST", "/api/asset-kits/ai-assist", {
            action: "extract_image",
            kind: kind === "ref" ? "character" : kind,
            images: [uploadedDataUrl || pickedImagePath],
          });
          const txt = res?.description || "";
          if (txt) descIn.value = txt;
          else toast("未提取到描述，请手动补充");
        } catch (e) {
          toast(e?.message || "AI 反推失败");
        } finally {
          analyzeBtn.disabled = false;
          analyzeBtn.textContent = "✨ AI 反推描述";
        }
      },
    }, "✨ AI 反推描述");

    const sourceTabsHost = el("div", { class: "ak-source-tabs" });
    const sourcePanel = el("div", { class: "ak-create-panel" });

    const renderSourceSection = () => {
      clear(sourceTabsHost);
      clear(sourcePanel);
      const tabs = kind === "ref"
        ? [["works", "🎨 从作品选图"], ["upload", "📤 本地上传"]]
        : [["generate", "✨ AI 生成"], ["works", "🎨 从作品选图"], ["upload", "📤 本地上传"]];
      sourceTabsHost.style.gridTemplateColumns = `repeat(${tabs.length}, minmax(0, 1fr))`;
      if (!tabs.some(([k]) => k === sourceMode)) sourceMode = tabs[0][0];
      tabs.forEach(([k, label]) => {
        sourceTabsHost.appendChild(el("button", {
          type: "button",
          class: `ak-source-tab${sourceMode === k ? " is-active" : ""}${k === "upload" ? " is-secondary" : ""}`,
          onClick: () => { sourceMode = k; renderSourceSection(); syncFooter(); },
        }, label));
      });

      if (sourceMode === "generate") {
        renderViewPills();
        sourcePanel.append(
          el("div", { class: "col", style: { gap: "4px" } },
            el("span", { class: "muted", style: { fontSize: "11.5px" } }, "生成视图 / 比例"),
            viewPillsHost
          ),
          el("div", { class: "col", style: { gap: "4px" } },
            el("span", { class: "muted", style: { fontSize: "11.5px" } }, "生成画风（点击打开画风库）"),
            styleBtn
          ),
          el("span", { class: "muted", style: { fontSize: "11.5px" } }, "💡 填好下方名称与外貌描述后，点「AI 生成并入库」将直接绘制并自动锁定。")
        );
      } else if (sourceMode === "works") {
        sourcePanel.append(
          el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap" } },
            el("button", {
              type: "button",
              class: "btn btn-sm btn-primary",
              onClick: () => {
                openReferencePickerModal({
                  stacked: true,
                  initialTab: "works",
                  maxCount: 1,
                  requireSelection: true,
                  quickConfirmOnDblClick: true,
                  title: "从本软件作品 / 灵感库选图",
                  onConfirm: (refs) => {
                    if (refs?.[0]) {
                      pickedImagePath = refs[0];
                      uploadedDataUrl = "";
                      previewImg.src = localImg(pickedImagePath);
                      previewImg.classList.remove("hidden");
                    }
                  },
                });
              },
            }, "🎨 打开作品库挑图"),
            analyzeBtn
          ),
          previewImg
        );
      } else {
        sourcePanel.append(
          el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap" } },
            el("button", { type: "button", class: "btn btn-sm", onClick: () => fileIn.click() }, "📤 选择本地图片"),
            analyzeBtn
          ),
          fileIn,
          previewImg
        );
      }
    };

    const roleWrap = el("div", null, roleIn);
    const inscWrap = el("div", null, inscIn);
    const catWrap = el("div", null, catSel);
    const mediaWrap = el("div", { class: "col", style: { gap: "6px" } }, sourceTabsHost, sourcePanel);

    const persistItem = async ({ runAI = false } = {}) => {
      const nm = nameIn.value.trim();
      const ds = descIn.value.trim();
      if (kind === "prompt" && !ds) { toast("请输入提示词内容"); return; }
      if (runAI && !nm && !ds) { toast("请先填写名称或外貌描述"); return; }
      if (kind === "ref" && !uploadedDataUrl && !pickedImagePath) { toast("请先从作品库选图或上传参考图"); return; }

      let finalImagePath = pickedImagePath;
      let appearance = ds;
      if (runAI && sourceMode === "generate" && kind !== "prompt" && kind !== "ref") {
        const opts = kind === "character" ? CHAR_VIEW_OPTIONS : (kind === "prop" ? PROP_VIEW_OPTIONS : SCENE_VIEW_OPTIONS);
        const vOpt = opts.find((o) => o.key === viewKey) || opts[0];
        if (kind === "character" && viewKey === "four_view" && !nm) {
          toast("请先填写角色名称，四视图会在底部标注姓名");
          nameIn.focus();
          return;
        }
        const fullDesc = vOpt?.hint && (ds || viewKey === "four_view") && !ds.includes(vOpt.hint)
          ? [ds, vOpt.hint].filter(Boolean).join("；") : (ds || nm);
        // Repainting a saved look uses its appearance as the sheet description.
        if (kind === "character" && viewKey === "four_view") appearance = fullDesc;
        primaryBtn.textContent = "⏳ AI 正在绘制定妆图…";
        finalImagePath = await generateAssetSheet({
          kind,
          name: nm || (kind === "character" ? "未命名角色" : (kind === "prop" ? "未命名道具" : "未命名场景")),
          roleTag: roleIn.value.trim(),
          inscription: inscIn.value.trim(),
          description: fullDesc,
          styleId: pickedStyleId,
          layout: vOpt?.layout || "",
          ratio: vOpt?.ratio || "16:9",
          onUnlocked: () => { primaryBtn.click(); },
        });
        if (!finalImagePath) throw new Error("未获取到生成的图片路径，请稍后重试");
      }

      const payload = { kind, dataUrl: uploadedDataUrl, imagePath: finalImagePath, styleId: pickedStyleId || "" };
      if (kind === "character") payload.character = { name: nm || "未命名角色", roleTag: roleIn.value.trim(), appearance };
      else if (kind === "prop") payload.prop = { name: nm || "未命名道具", description: ds, inscription: inscIn.value.trim(), styleId: pickedStyleId || "" };
      else if (kind === "scene") payload.scene = { name: nm || "未命名场景", description: ds };
      else if (kind === "ref") payload.ref = { name: nm || "未命名参考图", note: ds, category: "other" };
      else if (kind === "prompt") payload.prompt = { title: nm || ds.slice(0, 20), category: catSel.value, content: ds };

      const res = await api("POST", `/api/asset-kits/${encodeURIComponent(kit.id)}/items`, payload);
      ui.activeKit = res?.kit || ui.activeKit;
      if (res?.itemId) ui.drawerItem = { kind, itemId: res.itemId };
      closeModal();
      await refreshKits(kit.id);
      inkFeedback(runAI ? "已生成并存入" : "已添加到资产库", { tone: "seal" });
    };

    const canvasBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      style: { marginRight: "auto" },
      title: "在画布中打开独立定妆节点，可多图抽卡对比后再一键存回本库",
      onClick: () => {
        closeModal();
        ctx?.go?.("canvas", {
          createAssetForKit: {
            kitId: kit.id,
            kind: kind === "prompt" || kind === "ref" ? "character" : kind,
            name: nameIn.value.trim(),
            description: descIn.value.trim(),
            styleId: pickedStyleId || params.projectStyle?.() || kit.defaultStyleId || "",
          },
        });
      },
    }, "🧩 去画布精修定妆 →");

    const textOnlyBtn = el("button", {
      type: "button",
      class: "btn",
      onClick: async () => {
        textOnlyBtn.disabled = true;
        primaryBtn.disabled = true;
        try { await persistItem({ runAI: false }); } catch (e) { toast(e?.message || "保存失败", { type: "error" }); textOnlyBtn.disabled = false; primaryBtn.disabled = false; }
      },
    }, "仅存文字设定");

    const primaryBtn = el("button", {
      type: "button",
      class: "btn btn-primary",
      onClick: async () => {
        primaryBtn.disabled = true;
        textOnlyBtn.disabled = true;
        const doAI = sourceMode === "generate" && kind !== "prompt" && kind !== "ref";
        try {
          await persistItem({ runAI: doAI });
        } catch (e) {
          primaryBtn.disabled = false;
          textOnlyBtn.disabled = false;
          syncFooter();
          if (e?._permissionHandled) return;
          if (maybeHandleGenerationPermissionError(e, {
            stacked: true,
            styles,
            actionLabel: "解锁并生成入库",
            onRetry: () => { primaryBtn.click(); },
          })) {
            return;
          }
          toast(e?.message || "操作失败", { type: "error" });
        }
      },
    }, "✨ AI 生成并入库");

    const syncFooter = () => {
      const isAI = sourceMode === "generate" && kind !== "prompt" && kind !== "ref";
      primaryBtn.textContent = isAI ? "✨ AI 生成并入库" : "保存到资产库";
      textOnlyBtn.classList.toggle("hidden", !isAI);
      canvasBtn.classList.toggle("hidden", kind === "prompt" || kind === "ref");
    };

    const syncFields = () => {
      kind = kindSel.value;
      roleWrap.classList.toggle("hidden", kind !== "character");
      inscWrap.classList.toggle("hidden", kind !== "prop");
      catWrap.classList.toggle("hidden", kind !== "prompt");
      mediaWrap.classList.toggle("hidden", kind === "prompt");
      descIn.placeholder = kind === "prompt"
        ? "输入纯文本提示词模板（支持 {{角色名}}、{{主题}} 变量占位）"
        : "描述（40~80字自包含外貌/材质/环境特征，AI 将据此直接生成定妆图）";
      if (kind === "character") viewKey = "three_view";
      else if (kind === "prop") viewKey = "square";
      else if (kind === "scene") viewKey = "wide";
      renderSourceSection();
      syncFooter();
    };
    kindSel.addEventListener("change", syncFields);
    syncFields();

    const curKitSession = getAssetArchitectSessionSummary(kit.isDefaultInbox ? "" : kit.id);
    const backToAIBtn = el("button", {
      type: "button",
      class: "btn btn-sm" + (curKitSession ? " btn-accent-soft" : ""),
      title: curKitSession ? "切回对话式 AI 资产构建工坊并恢复刚才的进度" : "切回对话式 AI 资产构建工坊，保留当前已填文字",
      onClick: () => {
        const seed = [nameIn.value.trim(), descIn.value.trim()].filter(Boolean).join("：");
        closeModal();
        if (typeof onSwitchAI === "function") onSwitchAI(seed);
        else void launchArchitectView({
          targetKit: kit.isDefaultInbox ? null : kit,
          styles,
          ctx,
          initialPrompt: seed,
          onCommitted: (id) => void refreshKits(id),
          onSwitchManual: () => void openCreateItemModal(defaultKind),
        });
      },
    }, curKitSession?.committing || curKitSession?.busy ? "⏳ 切回 AI 工坊（生成中）" : (curKitSession ? "✨ 切回 AI 工坊（恢复进度）" : "✨ 切回 AI 工坊"));

    showModal("新建资产（手动）", el("div", { class: "col", style: { gap: "10px" } },
      kindSel, mediaWrap, nameIn, roleWrap, inscWrap, catWrap, descIn
    ), [backToAIBtn, canvasBtn, el("button", { type: "button", class: "btn", onClick: () => closeModal() }, "取消"), textOnlyBtn, primaryBtn]);
  }

  function openTransferModal(kind, itemId, itemName) {
    const others = ui.kits.filter((k) => k.id !== ui.activeKitId);
    const targetSel = el("select", { class: "select" },
      ...ui.kits.map((k) => el("option", { value: k.id, selected: others[0]?.id === k.id }, `${k.isDefaultInbox ? "📌 " : ""}${k.name}${k.id === ui.activeKitId ? "（当前库）" : ""}`))
    );
    const modeSel = el("select", { class: "select" },
      el("option", { value: "copy" }, "复制一份到目标库（彼此独立修改）"),
      el("option", { value: "move", disabled: others.length === 0 }, "移动到目标库（从当前库移除）")
    );
    const btn = el("button", {
      type: "button",
      class: "btn btn-primary",
      onClick: async () => {
        btn.disabled = true;
        try {
          await api("POST", `/api/asset-kits/${encodeURIComponent(ui.activeKitId)}/items/transfer`, {
            mode: modeSel.value,
            targetKitId: targetSel.value,
            kind,
            itemId,
          });
          closeModal();
          if (modeSel.value === "move") ui.drawerItem = null;
          await refreshKits(ui.activeKitId);
          pulseAnchor();
        } catch (e) {
          toast(e?.message || "操作失败", { type: "error" });
          btn.disabled = false;
        }
      },
    }, "确定");
    showModal(`移动 / 复制「${itemName}」`, el("div", { class: "col", style: { gap: "10px" } },
      el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "操作方式"), modeSel),
      el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "目标资产库"), targetSel)
    ), [el("button", { type: "button", class: "btn", onClick: () => closeModal() }, "取消"), btn]);
  }

  async function startDirectCharacterGenerate(kit, item, genIds, opts = {}) {
    if (!kit || !item) return;
    const ids = [...new Set((Array.isArray(genIds) ? genIds : []).filter(Boolean))];
    if (!ids.length) return toast("没有可生成的造型", { type: "warn" });
    if (designing.has(kit.id + ":character:" + item.id)) {
      return toast("正在补全设计，请稍后再生图");
    }
    if (!await autosave.flush()) {
      return toast("自动保存失败，请重试后再生图", { type: "warn" });
    }
    const itemsPayload = ids.map((lookId) => ({ kind: "character", itemId: item.id, lookId }));
    const [styles, effModelRef] = await Promise.all([
      ensureStylesCatalog(),
      resolveDefaultImageModelRef(opts.modelRef || ""),
    ]);
    const effStyleIds = collectEffectiveStyleIds(
      kit,
      ids.map((lookId) => ({ kind: "character", item, lookId })),
      opts.styleId || ""
    );
    if (preflightGeneratePermissions({
      model: effModelRef,
      modelRef: effModelRef,
      styles,
      styleIds: effStyleIds,
      stacked: true,
      imageCount: itemsPayload.length,
      actionLabel: `解锁并生成 ${itemsPayload.length} 张`,
      onUnlocked: () => { void startDirectCharacterGenerate(kit, item, genIds, opts); },
    })) {
      return;
    }
    lastBatchGenRetry = () => { void startDirectCharacterGenerate(kit, item, genIds, opts); };
    try {
      const res = await api("POST", `/api/asset-kits/${encodeURIComponent(kit.id)}/batch-generate/start`, {
        items: itemsPayload,
        styleId: opts.styleId || "",
        projectStyleId: params.projectStyle?.() || "",
        modelRef: effModelRef,
        resolution: opts.resolution || "1k",
        concurrency: 3,
        skipExisting: false,
        includeExtraLooks: true,
      });
      generationEpoch++;
      ui.batchGenJob = res?.job || null;
      if (ui.batchGenJob?.id) _notifiedKitBatchJobs.delete(ui.batchGenJob.id);
      ui.lastBatchGenCompleted = 0;
      if (res?.kit && ui.activeKitId === kit.id) ui.activeKit = { ...ui.activeKit, ...res.kit };
      stopBatchGenPoll();
      ui.batchGenPollTimer = setInterval(() => void pollBatchGenStatus(), 2000);
      if (!switchToImageWithCoachmark()) paint();
      void pollBatchGenStatus();
      toast(`✓ 已提交 ${itemsPayload.length} 张生图任务`);
    } catch (e) {
      if (maybeHandleGenerationPermissionError(e, {
        stacked: true,
        styles,
        resolution: opts.resolution || "1k",
        actionLabel: `解锁并生成 ${itemsPayload.length} 张`,
        onRetry: () => { void startDirectCharacterGenerate(kit, item, genIds, opts); },
      })) {
        return;
      }
      toast(e?.message || "启动生图失败", { type: "error" });
    }
  }

  function openLookSelectionModal(kit, item, { stacked = false } = {}) {
    const looks = Array.isArray(item.looks) && item.looks.length
      ? item.looks
      : [{ id: "look_1", label: "默认常态", appearance: item.appearance || "", refSpecs: item.refSpecs || [] }];
    const orderedNodes = buildLookTreeOrder(looks);
    const basePickNodes = orderedNodes.filter((n) => n.isBase);
    const formalPickNodes = orderedNodes.filter((n) => !n.isBase);
    const renderPickRow = (node) => {
      const lk = node.look;
      const hasImg = Boolean(lookImagePath(lk));
      return el("label", { class: "row ak-look-pick-row", style: { gap: "10px", alignItems: "center" } },
        el("input", { type: "checkbox", checked: Boolean(lk.needsUpdate || !hasImg), "data-look-id": lk.id }),
        el("span", { class: "col ak-look-pick-copy", style: { gap: "2px" } },
          el("strong", null, lk.label || "默认常态"),
          el("small", { class: "ak-look-pick-status" }, lk.needsUpdate ? "待更新" : hasImg ? "已有图片" : "缺少图片")
        )
      );
    };
    const list = el("div", { class: "col ak-look-pick-list", style: { gap: 0, maxHeight: "45vh", overflow: "auto" } },
      ...[
        basePickNodes.length ? el("div", { class: "ak-tree-group-label" }, `素模基准 · ${basePickNodes.length}`) : null,
        ...basePickNodes.map(renderPickRow),
        (basePickNodes.length && formalPickNodes.length) ? el("div", { class: "ak-tree-group-label is-second" }, `正式造型 · ${formalPickNodes.length}`) : null,
        ...formalPickNodes.map(renderPickRow),
      ].filter(Boolean)
    );
    const pick = () => [...list.querySelectorAll("input[data-look-id]:checked")].map((x) => x.dataset.lookId);
    const openFn = stacked ? showStackedModal : showModal;
    let dlg = null;
    const dismiss = () => { if (stacked && dlg?._closeSelf) dlg._closeSelf(); else closeModal(); };
    dlg = openFn("选择要重绘的造型", el("div", { class: "col ak-look-select-modal", style: { gap: "12px", minWidth: "340px" } },
      el("p", { class: "muted", style: { margin: 0 } }, "只会重绘勾选的造型，未勾选的图片保持不变。素模依赖会自动按层级优先生成。"),
      el("div", { class: "row", style: { gap: "6px" } },
        el("button", { type: "button", class: "btn btn-sm", onClick: () => list.querySelectorAll("input").forEach((x) => { x.checked = true; }) }, "全选"),
        el("button", { type: "button", class: "btn btn-sm", onClick: () => list.querySelectorAll("input").forEach((x) => { x.checked = false; }) }, "清空")
      ),
      list
    ), [
      el("button", { type: "button", class: "btn", onClick: dismiss }, "取消"),
      el("button", {
        type: "button",
        class: "btn btn-primary",
        onClick: () => {
          const ids = pick();
          if (!ids.length) return toast("请至少选择一套造型", { type: "warn" });
          dismiss();
          openGenerationReviewModal({
            kit,
            item,
            lookIds: ids,
            onConfirm: (genIds, opts) => {
              void startDirectCharacterGenerate(kit, item, genIds, opts);
            },
          });
        },
      }, "下一步 · 出图检查"),
    ]);
  }

  async function openRescanCharModal(kit, item, { triggerBtn = null, stacked = false, onDone = null } = {}) {
    const savedModelRef = (() => {
      try { return localStorage.getItem("handraw.novelAssetScan.model.v1") || ""; } catch { return ""; }
    })();
    const savedFastModelRef = (() => {
      try { return localStorage.getItem("handraw.novelAssetScan.fastModel.v1") || ""; } catch { return ""; }
    })();
    const savedSource = (() => {
      try { return localStorage.getItem("handraw.assetKit.rescanSource.v1") || "adaptation_first"; } catch { return "adaptation_first"; }
    })();
    const filterKeys = Array.isArray(ui.chapterFilterKeys) ? ui.chapterFilterKeys.filter(Boolean) : [];
    const filterLabel = (ui.chapterFilterTitles?.length ? ui.chapterFilterTitles.slice(0, 2).join("、") + (ui.chapterFilterTitles.length > 2 ? ` 等 ${ui.chapterFilterTitles.length} 章` : "") : `${filterKeys.length} 章`);
    const linkedKeySet = new Set([...(item.chapterKeys || []), ...(item.looks || []).flatMap((l) => l.chapterKeys || [])].filter(Boolean));
    const linkedCount = linkedKeySet.size;
    const openFn = stacked ? showStackedModal : showModal;
    const chosen = await new Promise((resolve) => {
      let textSource = savedSource === "original_only" ? "original_only" : "adaptation_first";
      let scopeMode = filterKeys.length > 0 ? "filtered" : (linkedCount > 0 ? "linked" : "full_book");
      let settled = false;
      const finish = (val) => {
        if (settled) return;
        settled = true;
        resolve(val);
      };
      const scopeSel = el("select", { class: "select select-sm", "aria-label": "重盘点章节范围" },
        filterKeys.length > 0
          ? el("option", { value: "filtered", selected: scopeMode === "filtered" }, `仅当前筛选章节（${filterLabel}）`)
          : null,
        linkedCount > 0
          ? el("option", { value: "linked", selected: scopeMode === "linked" }, `仅该角色已关联章节（${linkedCount} 章）`)
          : null,
        el("option", { value: "full_book", selected: scopeMode === "full_book" }, "扩展扫描全书提及章节")
      );
      scopeSel.addEventListener("change", () => { scopeMode = scopeSel.value; });
      const srcSel = el("select", { class: "select select-sm", "aria-label": "重盘点稿件来源" },
        el("option", { value: "adaptation_first", selected: textSource === "adaptation_first" }, "优先改写稿"),
        el("option", { value: "original_only", selected: textSource === "original_only" }, "仅用原作")
      );
      srcSel.addEventListener("change", () => {
        textSource = srcSel.value;
        try { localStorage.setItem("handraw.assetKit.rescanSource.v1", textSource); } catch {}
      });
      const body = el("div", { class: "col", style: { gap: "12px" } },
        el("p", { style: { margin: 0, lineHeight: 1.6, fontSize: "13px" } },
          `将清空「${item.name}」现有的所有造型提示词与定妆图，改用与主窗口一致的整章上下文与同章场景氛围重新盘点。（角色名、别名、配音和章节关联会保留；旧图片文件保留在磁盘以防历史画布破图）`
        ),
        el("label", { class: "row", style: { gap: "8px", alignItems: "center", fontSize: "12.5px" } },
          el("span", { class: "muted" }, "扫描范围："),
          scopeSel
        ),
        el("label", { class: "row", style: { gap: "8px", alignItems: "center", fontSize: "12.5px" } },
          el("span", { class: "muted" }, "读取稿件："),
          srcSel
        ),
        savedModelRef || savedFastModelRef
          ? el("div", { class: "muted", style: { fontSize: "11.5px" } }, `模型：复用主窗口 Map-Reduce（快扫：${savedFastModelRef || "跟随设计"} / 设计：${savedModelRef || "默认"}）`)
          : el("div", { class: "muted", style: { fontSize: "11.5px" } }, "模型：使用默认文本模型（可在主窗口资产盘点中指定）")
      );
      let dlg = null;
      const dismiss = () => { if (stacked && dlg?._closeSelf) dlg._closeSelf(); else closeModal(); };
      const footer = [
        el("button", { type: "button", class: "btn btn-sm", onClick: () => { finish(null); dismiss(); } }, "取消"),
        el("button", {
          type: "button",
          class: "btn btn-sm btn-danger",
          onClick: () => {
            finish({
              textSource,
              modelRef: savedModelRef,
              fastModelRef: savedFastModelRef,
              scope: scopeMode === "full_book" ? "full_book" : "linked",
              chapterKeys: scopeMode === "filtered" ? filterKeys : [],
            });
            dismiss();
          },
        }, "清空并重新盘点"),
      ];
      dlg = openFn("完全重新盘点角色", body, footer, { onClose: () => finish(null) });
    });
    if (!chosen) return;
    const origTxt = triggerBtn?.textContent || "";
    if (triggerBtn) {
      triggerBtn.disabled = true;
      triggerBtn.textContent = "⏳ 盘点中…";
    }
    const studioShell = stacked ? document.querySelector("dialog.modal.ak-cs-modal[open] .ak-cs-shell") : null;
    const drawerEl = studioShell || triggerBtn?.closest(".ak-drawer") || root.querySelector(".ak-drawer") || root;
    const stages = [
      "正在读取完整关联章节与同章场景…",
      "正在顺序提取特征与场合氛围并归并造型…",
      "正在重构克制且贴合场景的静态定妆…",
      "正在整理素模锁头锚点…",
    ];
    const sketchOv = createSketchOverlay({
      title: `正在重绘「${item.name}」设定`,
      stages,
    });
    drawerEl?.appendChild(sketchOv.el);
    try {
      const res = await api("POST", `/api/asset-kits/${encodeURIComponent(kit.id)}/characters/${encodeURIComponent(item.id)}/rescan`, {
        dir: kit.linkedNovelStudioDir || "",
        modelRef: chosen.modelRef,
        fastModelRef: chosen.fastModelRef,
        textSource: chosen.textSource,
        scope: chosen.scope,
        chapterKeys: chosen.chapterKeys,
      });
      if (res?.kit) ui.activeKit = { ...ui.activeKit, ...res.kit };
      const nextChar = res?.character || (ui.activeKit?.characters || []).find((x) => x.id === item.id);
      const nextLookId = nextChar?.activeLookId || nextChar?.looks?.[0]?.id || "";
      if (ui.drawerItem && ui.drawerItem.itemId === item.id) {
        ui.drawerItem.lookId = nextLookId;
        chosenLooks.set(item.id, nextLookId);
      }
      for (const k of Array.from(drafts.keys())) {
        if (k === `character:${item.id}` || k.startsWith(`character:${item.id}:`)) drafts.delete(k);
      }
      paint();
      onDone?.(ui.activeKit, nextChar);
      const srcNote = res?.textSource === "original_only" ? "仅原作" : (res?.adaptHitCount > 0 ? `命中改写 ${res.adaptHitCount} 章` : "优先改写稿(回落原作)");
      const winNote = res?.windowCount > 0 ? ` · ${res.windowCount} 窗口 Map-Reduce` : "";
      const evNote = !res?.hasNovelLink
        ? "（未找到关联小说目录，已按设定重绘）"
        : res?.evidenceCount > 0
          ? `（${srcNote} · 读 ${res.evidenceCount}/${res.totalHitsCount || res.evidenceCount} 整章${winNote} · ${res.clueCount || 0} 条线索）`
          : "（关联章未检索到新线索，已按设定重绘）";
      toast(`✓ 已完全重新盘点「${item.name}」：共 ${res?.lookCount || 1} 套正式造型${evNote}`);
    } catch (err) {
      toast(`重新盘点失败：${err?.message || "请重试"}`, { type: "error" });
    } finally {
      sketchOv.destroy();
      if (triggerBtn) {
        triggerBtn.disabled = false;
        triggerBtn.textContent = origTxt;
      }
    }
  }

  function openSaveAsLookModal(kit, item, baseLook, { stacked = false, onDone = null } = {}) {
    const looks = Array.isArray(item.looks) ? item.looks : [];
    const baseLabel = baseLook?.label || item.name || "默认";
    const name = el("input", { class: "input", value: `${baseLabel} · 新造型`, "aria-label": "新造型名称" });
    const keys = [...ui.chapterFilterKeys];
    const openFn = stacked ? showStackedModal : showModal;
    let dlg = null;
    const dismiss = () => { if (stacked && dlg?._closeSelf) dlg._closeSelf(); else closeModal(); };
    const submit = el("button", {
      type: "button",
      class: "btn btn-primary",
      onClick: async () => {
        if (!name.value.trim() || looks.some((l) => l.label === name.value.trim())) return toast("请填写不同的造型名称");
        const copy = cloneData(item);
        const id = "look_" + Date.now();
        copy.looks = Array.isArray(copy.looks) ? copy.looks : [];
        copy.looks.forEach((l) => { l.preferredChapters = (l.preferredChapters || []).filter((k) => !keys.includes(k)); });
        copy.looks.push({
          id,
          label: name.value.trim(),
          age: baseLook?.age || "",
          baseAge: baseLook?.baseAge || baseLook?.age || "",
          identity: baseLook?.identity || item.roleTag || "",
          outfitScene: baseLook?.outfitScene || "",
          appearance: baseLook?.appearance || item.appearance || "",
          styleId: "",
          chapterKeys: keys,
          preferredChapters: keys,
          sourceLookId: baseLook?.id || "",
          deriveMode: "lock_face",
          lockBaseRef: Boolean(baseLook?.id),
          pending: true,
        });
        copy.chapterKeys = [...new Set([...(copy.chapterKeys || []), ...keys])];
        submit.disabled = true;
        if (await updateAsset("character", copy)) {
          dismiss();
          chosenLooks.set(item.id, id);
          if (ui.drawerItem?.itemId === item.id) ui.drawerItem.lookId = id;
          paint();
          onDone?.(ui.activeKit, findEntity(ui.activeKit, "character", item.id) || copy, id);
        }
        submit.disabled = false;
      },
    }, "另存");
    dlg = openFn("另存为新造型", el("div", { class: "col", style: { gap: "8px" } },
      name,
      el("p", { class: "muted", style: { margin: 0, fontSize: "12px" } },
        keys.length ? "优先用于：" + ui.chapterFilterTitles.join("、") : "未筛选章节，新造型暂不指定章节。"
      )
    ), [el("button", { type: "button", class: "btn", onClick: dismiss }, "取消"), submit]);
  }

  async function launchCharacterStudio(kit, item, { lookId = "", initialMode = "edit", initialOpenAI = true } = {}) {
    const linkedDir = linkedNovelDirOf(kit);
    const chapterInfo = (linkedDir && ui.novelTreeCache.get(linkedDir)) || await ensureNovelTreeForKit(kit);
    openCharacterStudio({
      kit: ui.activeKit || kit,
      item: findEntity(ui.activeKit || kit, "character", item.id) || item,
      initialLookId: lookId || ui.drawerItem?.lookId || item.activeLookId || "",
      initialChapterKey: ui.chapterFilterKeys.length === 1 ? ui.chapterFilterKeys[0] : "",
      chapterCatalog: chapterInfo?.flatChapters || [],
      initialMode,
      initialOpenAI,
      stylesCatalog: ui.stylesCatalog,
      lookDeriveModes: LOOK_DERIVE_MODES,
      projectStyleId: params.projectStyle?.() || "",
      onKitUpdated: (nextKit, nextChar) => {
        if (nextKit) ui.activeKit = { ...ui.activeKit, ...nextKit };
        if (nextChar && ui.drawerItem?.itemId === nextChar.id) {
          chosenLooks.set(nextChar.id, nextChar.activeLookId || ui.drawerItem.lookId || "");
        }
        paint();
      },
      onStartGenerate: (curKit, curItem, genIds, opts) => {
        void startDirectCharacterGenerate(curKit, curItem, genIds, opts);
      },
      onOpenBatchSelect: (curKit, curItem) => {
        openLookSelectionModal(curKit, curItem, { stacked: true });
      },
      onOpenRescan: (curKit, curItem, onRescanDone) => {
        void openRescanCharModal(curKit, curItem, { stacked: true, onDone: onRescanDone });
      },
      onDeleteItem: (curKit, curItem) => {
        closeModal();
        void quickDeleteItem(curKit, "character", curItem.id, curItem.name);
      },
      onSaveAsLook: (curKit, curItem, baseLook) => {
        openSaveAsLookModal(curKit, curItem, baseLook, { stacked: true });
      },
      onTransferItem: embedded ? null : (curKit, curItem) => {
        closeModal();
        openTransferModal("character", curItem.id, curItem.name || "");
      },
      getGenerationState: (key) => generationState(key),
      registerSync: (fn) => {
        activeStudioSync = fn;
        return () => { if (activeStudioSync === fn) activeStudioSync = null; };
      },
    });
  }

  function renderDrawer() {
    const kit = ui.activeKit;
    if (!kit || !ui.drawerItem) return null;
    const { kind, itemId } = ui.drawerItem;
    let item = null;
    if (kind === "character") item = (kit.characters || []).find((c) => c.id === itemId);
    else if (kind === "prop") item = (kit.props || []).find((p) => p.id === itemId);
    else if (kind === "scene") item = (kit.scenes || []).find((s) => s.id === itemId);
    else if (kind === "ref") item = (kit.refs || []).find((r) => r.id === itemId);
    else if (kind === "prompt") item = (kit.prompts || []).find((p) => p.id === itemId);
    if (!item) return null;

    const head = el("div", { class: "ak-drawer-head" },
      el("div", { class: "col", style: { gap: "2px", minWidth: 0, flex: "1" } },
        el("strong", { style: { overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" } }, kind === "prompt" ? (item.title || "提示词") : (item.name || "资产详情")),
        kind === "character" && item.roleTag ? el("span", { class: "muted", style: { fontSize: "11px" } }, item.roleTag) : null
      ),
      kind === "character"
        ? characterStudioButton(kit, item, ui.drawerItem.lookId || item.activeLookId, true)
        : null,
      el("button", { type: "button", class: "btn btn-sm", onClick: () => { ui.drawerItem = null; paint(); } }, "✕")
    );

    const body = el("div", { class: "ak-drawer-body col", style: { gap: "10px" } });
    let onSave = async () => {};
    const auto = autosave.bind(body, () => onSave());
    let saveAsLook = null;

    if (kind === "character") {
      const looks = Array.isArray(item.looks) && item.looks.length
        ? item.looks
        : [{ id: "look_1", label: "默认常态", appearance: item.appearance || "", refSpecs: item.refSpecs || [] }];
      let activeLookId = ui.drawerItem.lookId || item.activeLookId || looks[0].id;
      const activeLook = looks.find((l) => l.id === activeLookId) || looks[0];
      activeLookId = activeLook.id;
      chosenLooks.set(item.id, activeLookId);
      const mainImg = lookImagePath(activeLook);
      const isActiveLookBase = isBaseModelLook(activeLook);
      const isActiveLookDefault = activeLook.id === item.activeLookId;

      const openCharLightbox = () => {
        const lbItems = [];
        looks.forEach((lk) => {
          (lk.refSpecs || []).forEach((sp, si) => {
            const p = sp?.path || sp?.localPath || "";
            if (p) lbItems.push({ path: p, title: `${item.name} · ${lk.label || "默认"}${(lk.refSpecs?.length || 0) > 1 ? ` #${si + 1}` : ""}` });
          });
        });
        let idx = lbItems.findIndex((it) => it.path === mainImg);
        if (idx < 0) {
          lbItems.unshift({ path: mainImg, title: item.name });
          idx = 0;
        }
        openMediaLightbox({ items: lbItems, index: idx, title: item.name });
      };
      const heroLookKey = generationKey(kind, item, activeLook.id);
      const isActiveLookMaster = isActiveLookBase && (activeLook.baseRole === "master" || String(activeLook.label || "").trim() === "基准素模");
      const imgBox = mainImg
        ? el("div", { class: "ak-drawer-hero", "data-ak-look-key": heroLookKey, "data-ak-look-label": activeLook.label || "", title: "点击放大预览", onClick: openCharLightbox },
            bindLocalImgFallback(el("img", { src: localImg(mainImg), alt: item.name }), { placeholderText: "图片加载失败" }),
            el("button", { type: "button", class: "ak-card-zoom is-always", title: "放大预览原图", onClick: (e) => { e.stopPropagation(); openCharLightbox(); } }, previewInkIcon("zoom"))
          )
        : el("div", { class: "ak-drawer-hero is-empty", "data-ak-look-key": heroLookKey, "data-ak-look-label": activeLook.label || "" }, isActiveLookMaster ? "全龄素模待生成（正视图合排锁头）" : (isActiveLookBase ? "年龄素模待生成（四视图锁头）" : "暂无定妆图（点击下方重绘或进入角色工作台）"));

      const uploadIn = el("input", { type: "file", accept: "image/*", class: "hidden" });
      uploadIn.addEventListener("change", async () => {
        const f = uploadIn.files?.[0];
        if (!f) return;
        const dUrl = await readFileAsDataURL(f);
        const updated = cloneData(item);
        const ls = Array.isArray(updated.looks) && updated.looks.length ? updated.looks : cloneData(looks);
        const target = ls.find((l) => l.id === activeLookId) || ls[0];
        target.refSpecs = [{ path: dUrl, role: "角色长相", label: item.name, note: target.appearance }];
        updated.looks = ls;
        if (!ui.chapterFilterKeys.length) updated.activeLookId = target.id;
        const res = await api("POST", `/api/asset-kits/${encodeURIComponent(kit.id)}/items`, { kind: "character", character: updated });
        if (res?.kit) ui.activeKit = { ...ui.activeKit, ...res.kit };
        pulseAnchor();
        paint();
      });

      const applyLookImage = async (imgSrc, msg) => {
        const updated = cloneData(item);
        const ls = Array.isArray(updated.looks) && updated.looks.length ? updated.looks : cloneData(looks);
        const target = ls.find((l) => l.id === activeLookId) || ls[0];
        target.refSpecs = [{ path: imgSrc, role: "角色长相", label: item.name, note: target.appearance }];
        updated.looks = ls;
        if (!ui.chapterFilterKeys.length) updated.activeLookId = target.id;
        updated.refSpecs = target.refSpecs;
        const saved = await api("POST", `/api/asset-kits/${encodeURIComponent(kit.id)}/items`, { kind: "character", character: updated });
        ui.activeKit = saved?.kit || ui.activeKit;
        toast(msg);
        paint();
      };

      const clearLookImage = async () => {
        if (!await confirmModal({
          title: "删除当前造型图片",
          message: `确定删除「${item.name || "角色"} · ${activeLook.label || "默认造型"}」的图片吗？仅清除当前图片，外貌描述与提示词将完整保留（旧图仍可在历史图片中查看）。`,
          confirmText: "删除图片",
          danger: true,
        })) return;
        const updated = cloneData(item);
        const ls = Array.isArray(updated.looks) && updated.looks.length ? updated.looks : cloneData(looks);
        const target = ls.find((l) => l.id === activeLookId) || ls[0];
        target.refSpecs = [];
        target.needsUpdate = false;
        updated.looks = ls;
        if (updated.activeLookId === target.id) {
          updated.refSpecs = [];
        }
        try {
          const saved = await api("POST", `/api/asset-kits/${encodeURIComponent(kit.id)}/items`, { kind: "character", character: updated });
          if (saved?.kit) ui.activeKit = { ...ui.activeKit, ...saved.kit };
          pulseAnchor(null, "muted");
          paint();
        } catch (err) {
          toast(err?.message || "删除图片失败", { type: "error" });
        }
      };

      const isActiveGen = Boolean(generationState(generationKey(kind, item, activeLook.id)));
      const redrawBtn = el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        disabled: isActiveGen,
        title: "先检查缺少的素模依赖并确认顺序，再提交出图",
        onClick: async () => {
          try {
            if (!await autosave.flush()) return;
            const saved = findEntity(ui.activeKit, kind, item.id) || item;
            openGenerationReviewModal({
              kit: ui.activeKit,
              item: saved,
              lookIds: [activeLook.id],
              onConfirm: (genIds, opts) => {
                void startDirectCharacterGenerate(ui.activeKit, saved, genIds, opts);
              },
            });
          } catch (e) { toast(e?.message || "启动失败", { type: "error" }); }
        },
      }, isActiveGen ? "绘制中…" : "✨ 重绘当前");

      const compareBtn = el("button", {
        type: "button",
        class: "btn btn-sm",
        title: "全屏横向对比该角色全部造型",
        onClick: () => launchCharacterStudio(kit, item, { lookId: activeLook.id, initialMode: "compare", initialOpenAI: false }),
      }, "▤ 对比");

      const openMoreMenu = () => {
        const menuItems = [
          (!isActiveLookBase && looks.length > 1 && !isActiveLookDefault)
            ? el("button", {
                type: "button",
                class: "btn btn-sm",
                onClick: async () => {
                  closeModal();
                  const updated = cloneData(item);
                  updated.activeLookId = activeLook.id;
                  updated.appearance = activeLook.appearance || item.appearance || "";
                  if (activeLook.refSpecs?.length) updated.refSpecs = activeLook.refSpecs;
                  try {
                    const res = await api("POST", `/api/asset-kits/${encodeURIComponent(kit.id)}/items`, { kind: "character", character: updated });
                    if (res?.kit) ui.activeKit = { ...ui.activeKit, ...res.kit };
                    paint();
                    inkFeedback("已设为默认造型", { icon: "star", tone: "seal" });
                  } catch (err) { toast(err?.message || "设置默认造型失败", { type: "error" }); }
                },
              }, `★ 将「${activeLook.label || "当前造型"}」设为默认`)
            : null,
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => {
              openReferencePickerModal({
                initialTab: "works",
                maxCount: 1,
                requireSelection: true,
                quickConfirmOnDblClick: true,
                title: `为「${item.name}」从作品库选图`,
                onConfirm: (refs) => { if (refs?.[0]) void applyLookImage(refs[0], "✓ 已更新造型定妆图"); },
              });
            },
          }, "🎨 从作品库选图"),
          el("button", { type: "button", class: "btn btn-sm", onClick: () => { closeModal(); uploadIn.click(); } }, "📤 上传本地图片"),
          mainImg ? el("button", { type: "button", class: "btn btn-sm", onClick: () => { closeModal(); void clearLookImage(); } }, "🗑 删除图片（保留提示词）") : null,
          looks.length > 1
            ? el("button", { type: "button", class: "btn btn-sm", onClick: () => { openLookSelectionModal(kit, item); } }, "▤ 批量勾选绘制造型")
            : null,
          el("button", { type: "button", class: "btn btn-sm", onClick: () => { void openRescanCharModal(kit, item); } }, "🔄 从章节重新盘点"),
          el("button", { type: "button", class: "btn btn-sm", onClick: () => { openSaveAsLookModal(kit, item, activeLook); } }, "＋ 另存为新造型"),
          (kit.characters || []).length > 1
            ? el("button", { type: "button", class: "btn btn-sm", onClick: () => { closeModal(); openMergeAssetModal("character", item); } }, "合并到其他角色…")
            : null,
          embedded ? null : el("button", { type: "button", class: "btn btn-sm", onClick: () => { openTransferModal("character", itemId, item.name || ""); } }, "⇄ 移动 / 复制到其他库"),
          el("button", { type: "button", class: "btn btn-sm btn-danger", onClick: () => { void quickDeleteItem(kit, "character", itemId, item.name); } }, "从资产库删除该角色"),
        ].filter(Boolean);
        showModal(`更多操作 · ${item.name || "角色"}`, el("div", { class: "col", style: { gap: "6px", minWidth: "240px" } }, ...menuItems), [
          el("button", { type: "button", class: "btn btn-sm", onClick: closeModal }, "关闭"),
        ]);
      };

      const treeNodes = buildLookTreeOrder(looks);
      const baseDrawerNodes = treeNodes.filter((n) => n.isBase);
      const formalDrawerNodes = treeNodes.filter((n) => !n.isBase);
      const renderDrawerTreeRow = (node) => {
        const lk = node.look;
        const t = lookImagePath(lk);
        const lkKey = `character:${item.id}:${lk.id}`;
        const isLkGen = Boolean(generationState(lkKey));
        const isDefault = !node.isBase && lk.id === item.activeLookId;
        const lkSt = findStyleObj(ui.stylesCatalog, lk.styleId || params.projectStyle?.() || kit.defaultStyleId);
        return el("button", {
          type: "button",
          "data-ak-look-key": lkKey,
          class: "ak-tree-row" + (lk.id === activeLookId ? " is-active" : "") + (node.isBase ? " is-base" : "") + (isLkGen ? " is-generating" : ""),
          style: { "--tree-depth": String(node.depth) },
          title: node.isMasterBase
            ? "全龄基准素模：横向排列所有年龄段正视图（严禁三视图）"
            : (node.isBase ? "年龄素模：单一年龄段四视图（正面/左侧/背面/右侧），供同龄造型锁头参考" : (node.parentLabel ? `${lk.label}（参考：${node.parentLabel}）` : (lk.label || "造型"))),
          onClick: () => { ui.drawerItem.lookId = lk.id; chosenLooks.set(item.id, lk.id); paint(); },
        },
          node.depth > 0 ? el("span", { class: "ak-tree-branch", "aria-hidden": "true" }) : null,
          t ? bindLocalImgFallback(el("img", { class: "ak-tree-thumb", src: localImg(t, 120), alt: lk.label || "" }), { compact: true }) : el("span", { class: "ak-tree-dot" }),
          el("span", { class: "ak-tree-main" },
            el("span", { class: "ak-tree-name" }, isLkGen ? `${lk.label} · 绘制中` : (lk.label || "默认常态")),
            el("span", { class: "ak-tree-badges" },
              node.isMasterBase ? el("span", { class: "ak-lc-badge is-base" }, "全龄") : null,
              !node.isMasterBase && node.isBase ? el("span", { class: "ak-lc-badge is-base" }, "素模") : null,
              isDefault ? el("span", { class: "ak-lc-badge is-default" }, "默认") : null,
              lk.needsUpdate ? el("span", { class: "ak-lc-badge is-warn" }, "待绘") : null,
              lkSt?.image ? el("img", { class: "ak-look-style-mini", src: resourceThumbUrl(lkSt), alt: resourceName(lkSt), title: resourceName(lkSt) }) : null
            )
          )
        );
      };
      const lookTreeEl = el("div", { class: "ak-cs-tree ak-drawer-tree" },
        baseDrawerNodes.length ? el("div", { class: "ak-tree-group-label" }, `素模基准 · ${baseDrawerNodes.length}`) : null,
        ...baseDrawerNodes.map(renderDrawerTreeRow),
        (baseDrawerNodes.length && formalDrawerNodes.length) ? el("div", { class: "ak-tree-group-label is-second" }, `正式造型 · ${formalDrawerNodes.length}`) : null,
        ...formalDrawerNodes.map(renderDrawerTreeRow)
      );

      const appIn = el("textarea", { class: "textarea", rows: "4", placeholder: "描述该造型的五官神态、发式、服饰剪裁与材质…" });
      linkEditors(appIn, kind, item, activeLook.id);
      appIn.value = activeLook.appearance || item.appearance || "";

      body.append(
        imgBox,
        el("div", { class: "row ak-drawer-action-row", style: { gap: "6px", flexWrap: "nowrap", alignItems: "center" } },
          redrawBtn,
          compareBtn,
          mainImg ? el("button", { type: "button", class: "btn btn-sm", title: "仅删除当前图片，保留外貌描述与提示词", onClick: () => void clearLookImage() }, "🗑 删图") : null,
          el("button", { type: "button", class: "btn btn-sm", style: { marginLeft: "auto" }, title: "更多操作（默认造型/选图/上传/批量绘制/重盘点/删除）", onClick: openMoreMenu }, "⋯ 更多"),
          uploadIn
        ),
        el("div", { class: "col", style: { gap: "4px" } },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
            el("span", { class: "muted", style: { fontSize: "11px", fontWeight: "600" } }, `造型层级树（${looks.length}）`),
            !isActiveLookBase && isActiveLookDefault && looks.length > 1
              ? el("span", { class: "ak-status", style: { fontSize: "10.5px" } }, "当前为默认")
              : null
          ),
          lookTreeEl
        ),
        el("div", { class: "col", style: { gap: "4px" } },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
            el("span", { class: "muted", style: { fontSize: "11.5px" } }, `${activeLook.label || "当前造型"} · 外貌与穿搭`),
            el("button", {
              type: "button",
              class: "ak-inline-link-btn",
              onClick: () => launchCharacterStudio(kit, item, { lookId: activeLook.id, initialMode: "edit", initialOpenAI: true }),
            }, "完整表单与 AI 精修 →")
          ),
          appIn
        )
      );

      saveAsLook = () => openSaveAsLookModal(kit, item, activeLook);
      onSave = async () => {
        const updated = cloneData(item);
        const ls = Array.isArray(updated.looks) && updated.looks.length ? updated.looks : cloneData(looks);
        const target = ls.find((l) => l.id === activeLookId) || ls[0];
        target.appearance = appIn.value.trim();
        updated.looks = ls;
        // A chapter-specific look must not become the default in unrelated chapters.
        if (!ui.chapterFilterKeys.length) updated.activeLookId = target.id;
        if (updated.activeLookId === target.id) {
          updated.appearance = target.appearance;
          updated.refSpecs = target.refSpecs;
        }
        await persistEdit(kit, kind, item, { kind: "character", character: updated });
      };
    } else if (kind === "prompt") {
      const titleIn = el("input", { class: "input", value: item.title || "" });
      const catSel = el("select", { class: "select" }, ...PROMPT_CATEGORIES.map((c) => el("option", { value: c.key, selected: c.key === item.category }, c.label)));
      const contentIn = el("textarea", { class: "textarea", rows: "8" });
      contentIn.value = item.content || "";
      body.append(
        el("label", { class: "col", style: { gap: "3px" } }, el("span", { class: "muted", style: { fontSize: "11.5px" } }, "标题"), titleIn),
        el("label", { class: "col", style: { gap: "3px" } }, el("span", { class: "muted", style: { fontSize: "11.5px" } }, "分类"), catSel),
        el("label", { class: "col", style: { gap: "3px" } }, el("span", { class: "muted", style: { fontSize: "11.5px" } }, "内容（支持 {{变量}}）"), contentIn)
      );
      onSave = async () => {
        await persistEdit(kit, kind, item, {
          kind: "prompt",
          prompt: { ...item, title: titleIn.value.trim(), category: catSel.value, content: contentIn.value.trim() },
        });
      };
    } else {
      const img = kind === "prop" ? getPropThumb(item) : (kind === "scene" ? getSceneThumb(item) : item.image);
      const nameIn = el("input", { class: "input", value: item.name || "" });
      const descIn = el("textarea", { class: "textarea", rows: "4" });
      linkEditors(descIn, kind, item, item.id);
      descIn.value = kind === "ref" ? (item.note || "") : (item.description || "");
      const inscIn = kind === "prop" ? el("input", { class: "input", value: item.inscription || "", placeholder: "器物表面真实题字/铭文（留空则无字）" }) : null;
      const applyOtherImage = async (imgSrc, msg) => {
        const payload = { kind, imagePath: imgSrc };
        if (kind === "prop") payload.prop = { ...item, name: nameIn.value.trim(), description: descIn.value.trim() };
        else if (kind === "scene") payload.scene = { ...item, name: nameIn.value.trim(), description: descIn.value.trim() };
        else payload.ref = { ...item, name: nameIn.value.trim(), note: descIn.value.trim() };
        await persistEdit(kit, kind, item, payload);
        toast(msg);
        paint();
      };
      const otherUploadIn = el("input", { type: "file", accept: "image/*", class: "hidden" });
      otherUploadIn.addEventListener("change", async () => {
        const f = otherUploadIn.files?.[0];
        if (!f) return;
        await applyOtherImage(await readFileAsDataURL(f), "✓ 已更新图片");
      });
      const otherGenBtn = (kind === "prop" || kind === "scene") ? el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        onClick: async () => {
          try {
            if (!await autosave.flush()) return;
            const saved = findEntity(ui.activeKit, kind, item.id);
            paint();
            if (saved) await openBatchGenerateModal(ui.activeKit, [{ kind, item: saved, hasImg: Boolean(kind === "character" ? getCharacterThumb(saved) : kind === "scene" ? getSceneThumb(saved) : getPropThumb(saved)), force: true }]);
          } catch (e) { toast(e.message, { type: "error" }); }
        },
      }, kind === "scene" ? "✨ AI 生成空镜" : "✨ AI 生成设定图") : null;
      const openOtherLightbox = () => {
        const lbItems = [];
        if (kind === "scene" && Array.isArray(item.variants) && item.variants.length) {
          item.variants.forEach((vr) => {
            (vr.refSpecs || []).forEach((sp) => {
              const p = sp?.path || sp?.localPath || "";
              if (p) lbItems.push({ path: p, title: `${item.name}${vr.label ? ` · ${vr.label}` : ""}` });
            });
          });
        } else if (kind === "prop" && Array.isArray(item.refSpecs) && item.refSpecs.length) {
          item.refSpecs.forEach((sp) => {
            const p = sp?.path || sp?.localPath || "";
            if (p) lbItems.push({ path: p, title: item.name });
          });
        }
        let idx = lbItems.findIndex((it) => it.path === img);
        if (idx < 0) {
          lbItems.unshift({ path: img, title: item.name });
          idx = 0;
        }
        openMediaLightbox({ items: lbItems, index: idx, title: item.name });
      };
      const clearOtherImage = async () => {
        if (!await confirmModal({
          title: "删除图片",
          message: `确定删除「${item.name || "资产"}」的图片吗？仅清除当前图片，描述与提示词将完整保留（旧图仍可在历史图片中查看）。`,
          confirmText: "删除图片",
          danger: true,
        })) return;
        const payload = { kind };
        if (kind === "prop") {
          payload.prop = {
            ...item,
            name: nameIn.value.trim(),
            description: descIn.value.trim(),
            inscription: inscIn?.value?.trim() || "",
            refSpecs: [],
          };
        } else if (kind === "scene") {
          const updatedScene = {
            ...item,
            name: nameIn.value.trim(),
            description: descIn.value.trim(),
            refSpecs: [],
          };
          if (Array.isArray(item.variants) && item.variants.length) {
            const activeIdx = Math.max(0, item.variants.findIndex((v) => v.id === item.activeVariantId));
            updatedScene.variants = item.variants.map((v, i) => (i === activeIdx ? { ...v, refSpecs: [] } : v));
          }
          payload.scene = updatedScene;
        } else {
          payload.ref = { ...item, name: nameIn.value.trim(), note: descIn.value.trim(), image: "" };
        }
        try {
          await persistEdit(kit, kind, item, payload);
          pulseAnchor(null, "muted");
          paint();
        } catch (err) {
          toast(err?.message || "删除图片失败", { type: "error" });
        }
      };
      body.append(
        img ? el("div", { class: "ak-drawer-hero", title: "点击放大预览", onClick: openOtherLightbox },
          bindLocalImgFallback(el("img", { src: localImg(img), alt: item.name }), { placeholderText: "图片加载失败" }),
          el("button", { type: "button", class: "ak-card-zoom is-always", title: "放大预览原图", onClick: (e) => { e.stopPropagation(); openOtherLightbox(); } }, previewInkIcon("zoom"))
        ) : el("div", { class: "ak-drawer-hero is-empty" }, "暂无图片"),
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
          otherGenBtn,
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => openReferencePickerModal({
              initialTab: "works",
              maxCount: 1,
              requireSelection: true,
              quickConfirmOnDblClick: true,
              title: "从作品库选图",
              onConfirm: (refs) => { if (refs?.[0]) void applyOtherImage(refs[0], "✓ 已更新图片"); },
            }),
          }, "🎨 作品选图"),
          el("button", { type: "button", class: "btn btn-sm", onClick: () => otherUploadIn.click() }, "📤 上传"),
          img ? el("button", { type: "button", class: "btn btn-sm", title: "仅删除图片，保留名称与描述/提示词", onClick: () => void clearOtherImage() }, "🗑 删除图片") : null,
          otherUploadIn
        ),
        el("label", { class: "col", style: { gap: "3px" } }, el("span", { class: "muted", style: { fontSize: "11.5px" } }, "名称"), nameIn),
        el("div", { class: "col", style: { gap: "3px" } },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
            el("span", { class: "muted", style: { fontSize: "11.5px" } }, "描述"),
            (kind === "prop" || kind === "scene") ? el("button", {
              type: "button",
              class: "pc-link-btn",
              style: { fontSize: "11.5px" },
              onClick: async (e) => {
                const b = e.currentTarget;
                b.disabled = true; b.textContent = "⏳ 润色中…";
                try {
                  const res = await api("POST", "/api/asset-kits/ai-assist", { action: "polish", kind, name: nameIn.value.trim(), description: descIn.value.trim(), eraSpec: kit.eraSpec || "" });
                  if (res?.description) { descIn.value = res.description; descIn.dispatchEvent(new Event("input", { bubbles: true })); inkFeedback("已润色描述", { icon: "spark" }); }
                } catch (err) { toast(err?.message || "润色失败"); } finally { b.disabled = false; b.textContent = "✨ AI 润色"; }
              },
            }, "✨ AI 润色") : null
          ),
          descIn
        ),
      );
      if (inscIn) {
        body.append(el("label", { class: "col", style: { gap: "3px" } }, el("span", { class: "muted", style: { fontSize: "11.5px" } }, "铭文/题字"), inscIn));
      }
      onSave = async () => {
        const payload = { kind };
        if (kind === "prop") payload.prop = { ...item, name: nameIn.value.trim(), description: descIn.value.trim(), inscription: inscIn?.value?.trim() || "" };
        else if (kind === "scene") payload.scene = { ...item, name: nameIn.value.trim(), description: descIn.value.trim() };
        else payload.ref = { ...item, name: nameIn.value.trim(), note: descIn.value.trim() };
        await persistEdit(kit, kind, item, payload);
      };
    }

    if (entityLists[kind]) {
      body.prepend(reviewPanel(kind, item, kind === "character" ? currentLook(item) : item));
    }
    const foot = kind === "character"
      ? el("div", { class: "ak-drawer-foot" },
          auto.status,
          ...chapterActions(kind, item),
          (kit.characters || []).length > 1
            ? el("button", {
                type: "button",
                class: "btn btn-sm",
                title: "将该角色及其关联章节归并到另一个已有角色",
                onClick: () => openMergeAssetModal("character", item),
              }, "合并到其他角色…")
            : null
        )
      : el("div", { class: "ak-drawer-foot" },
          auto.status,
          saveAsLook ? el("button", { type: "button", class: "btn btn-sm", onClick: saveAsLook }, "另存为新造型") : null,
          ...chapterActions(kind, item),
          embedded ? null : el("button", { type: "button", class: "btn btn-sm", onClick: () => openTransferModal(kind, itemId, item.name || item.title || "") }, "移动/复制"),
          el("button", { type: "button", class: "btn btn-sm btn-danger",
            onClick: () => void quickDeleteItem(kit, kind, itemId, item.name || item.title) }, "从资产库删除")
        );

    return el("aside", { class: "ak-drawer" }, head, body, foot);
  }

  // The article uses one page scroller. The standalone library scrolls its grid.
  const articlePage = embedded ? root.closest(".nsas-shell") : null;
  const sizeObserver = articlePage ? new ResizeObserver(() => {
    root.style.setProperty("--ak-page-height", `${articlePage.clientHeight}px`);
  }) : null;
  if (articlePage) sizeObserver.observe(articlePage);
  function visibleGridCenter(viewport) {
    const bounds = viewport.getBoundingClientRect();
    const panel = viewport.closest(".nsas-shell")?.getBoundingClientRect();
    const controls = root.querySelector(".ak-controls")?.getBoundingClientRect();
    const top = Math.max(bounds.top, panel?.top || 0, controls?.bottom || 0, 0);
    const bottom = Math.min(bounds.bottom, panel?.bottom ?? innerHeight, innerHeight);
    return { top, bottom, x: bounds.left + viewport.clientWidth / 2, y: (top + bottom) / 2 };
  }

  let locatedKey = "";
  let previousDrawerKey = "";
  function centerCard(grid, key) {
    const target = Array.from(grid.querySelectorAll("[data-ak-key]")).find(c => c.dataset.akKey === key);
    if (!target) return;
    const rect = target.getBoundingClientRect();
    const scroller = articlePage || grid;
    scroller.scrollTop += rect.top + rect.height / 2 - visibleGridCenter(grid).y;
    target.classList.add("ak-located");
    setTimeout(() => target.classList.remove("ak-located"), 1600);
  }

  function switchMode(next) {
    if (next === mode) return;
    const viewport = root.querySelector(".ak-content");
    const center = visibleGridCenter(viewport);
    let anchor = "", best = Infinity;
    for (const card of viewport.querySelectorAll("[data-ak-key]")) {
      const rect = card.getBoundingClientRect();
      if (rect.bottom <= center.top || rect.top >= center.bottom) continue;
      // When columns change, the previous anchor can move sideways within
      // the centered row. Keep it on an immediate trip back to the other view.
      const sameRow = rect.top <= center.y && rect.bottom >= center.y;
      const distance = sameRow && locatedKey === card.dataset.akKey ? -1
        : Math.hypot(rect.left + rect.width / 2 - center.x, rect.top + rect.height / 2 - center.y);
      if (distance < best) {
        best = distance;
        anchor = card.dataset.akKey;
      }
    }
    locatedKey = anchor;
    mode = next;
    try { localStorage.setItem(modeKey, next); } catch {}
    paint();
    if (anchor) centerCard(root.querySelector(".ak-content"), anchor);
    root.querySelector(".ak-mode .active")?.focus({ preventScroll: true });
  }

  function switchToImageWithCoachmark() {
    if (mode !== "text") return false;
    switchMode("image");
    requestAnimationFrame(() => requestAnimationFrame(() => {
      if (disposed || !root.isConnected || mode !== "image") return;
      showHandrawCoachmark({
        target: () => root.querySelector('.ak-mode [data-ak-mode="text"]'),
        title: "已为你切换到图片模式",
        text: "生图期间这里会实时显示绘制进度与成图；\n点击「文字」按钮可随时切回文字模式。",
        placement: "bottom",
        closeLabel: "知道了",
        onceKey: "handraw.coach.akModeBackToText.v1",
      });
    }));
    return true;
  }

  const galleries = embedded ? null : assetGalleries(ctx, paint, params.galleryId, () => { ui.allAssetsView = true; void loadAllPersonalAssets(); });

  async function loadAllPersonalAssets() {
    if (ui.allAssetsLoading) return;
    ui.allAssetsLoading = true;
    paint();
    try {
      const personal = ui.kits.filter(k => !k.isOfficial && !k.isExtension && !k.isBuiltin);
      const results = await Promise.all(personal.map(async summary => {
        try { return { summary, kit: (await api("GET", `/api/asset-kits/${encodeURIComponent(summary.id)}`))?.kit }; }
        catch { return { summary, kit: null }; }
      }));
      const out = [];
      for (const { summary, kit } of results) {
        if (!kit) continue;
        for (const [kind, field] of [["character", "characters"], ["prop", "props"], ["scene", "scenes"], ["ref", "refs"], ["prompt", "prompts"]]) {
          for (const item of (kit[field] || [])) out.push({ kind, item, kitId: kit.id, kitName: kit.name || summary.name, usedAt: item.lastUsedAt || item.updatedAt || item.createdAt || kit.updatedAt || kit.createdAt || "" });
        }
      }
      ui.allAssets = out.sort((a, b) => String(b.usedAt).localeCompare(String(a.usedAt)));
    } finally { ui.allAssetsLoading = false; paint(); }
  }

  function paint() {
    if (disposed) return;
    if (ui.architectOpen && architectHost && root.contains(architectHost)) return;
    if (galleries?.active) {
      if (!root.contains(galleries.page)) root.replaceChildren(el("div", { class: "ak-shell" }, galleries.rail(), galleries.page));
      return;
    }
    designViews.clear();
    const editor = root.contains(document.activeElement) && document.activeElement.matches(".ak-text-media textarea")
      ? document.activeElement : null;
    const editingKey = editor?.closest("[data-ak-target]")?.dataset.akTarget;
    const scroll = (articlePage || root.querySelector(".ak-content"))?.scrollTop || 0;
    // Switching looks rebuilds both nested scroll containers in the drawer.
    const drawerScroll = root.querySelector(".ak-drawer-body")?.scrollTop || 0;
    const treeScroll = root.querySelector(".ak-drawer-tree")?.scrollTop || 0;
    clear(root);
    const kit = ui.activeKit;

    // Left rail
    const qk = "";
    const filteredKits = ui.kits.filter((k) => !qk || String(k.name || "").toLowerCase().includes(qk));
    const defaultKit = filteredKits.find((k) => k.isDefaultInbox);
    const otherKits = filteredKits.filter((k) => !k.isDefaultInbox);

    const makeKitRow = (k) => {
      const stats = [
        k.characterCount ? `${k.characterCount}角` : "",
        k.propCount ? `${k.propCount}道` : "",
        k.sceneCount ? `${k.sceneCount}场` : "",
        k.refCount ? `${k.refCount}图` : "",
        k.promptCount ? `${k.promptCount}词` : "",
      ].filter(Boolean).join(" · ") || "空库";
      return el("button", {
        type: "button",
        class: "ak-kit-row" + (k.id === ui.activeKitId ? " is-active" : ""),
        onClick: () => { ui.allAssetsView = false; ui.drawerItem = null; clearSelection(); ui.activeKitId = k.id; void loadActiveKit(); },
      },
        el("div", { class: "ak-kit-row-top" },
          el("span", { class: "ak-kit-row-name" }, k.name),
          k.linkedNovelProjectId ? el("span", { class: "ak-badge" }, "连载") : null
        ),
        el("span", { class: "muted", style: { fontSize: "11px" } }, stats)
      );
    };

    const importZipInput = el("input", { type: "file", accept: ".zip,.handraw-kit.zip", class: "hidden" });
    importZipInput.addEventListener("change", async () => {
      const f = importZipInput.files?.[0];
      if (!f) return;
      const fd = new FormData();
      fd.append("file", f);
      try {
        const resp = await fetch("/api/asset-kits/import", {
          method: "POST",
          headers: { "X-Handraw-Token": getToken() },
          body: fd,
        });
        const data = await resp.json();
        if (!resp.ok) throw new Error(data?.error || "导入失败");
        await refreshKits(data?.kit?.id);
        toast(`✓ 已导入资产库「${data?.kit?.name}」（${data?.importedImages || 0} 张图片）`);
        if (Array.isArray(data?.missingStyles) && data.missingStyles.length > 0 && data?.kit) {
          showModal("导入完成 · 检测到缺失画风", el("div", { class: "col", style: { gap: "8px" } },
            el("p", { style: { margin: 0, fontSize: "13px" } }, `本机未找到以下画风编号（导出包仅含 ID，不含官方收费画风源码）：`),
            el("div", { class: "mono", style: { padding: "8px 10px", borderRadius: "8px", background: "var(--paper)", fontSize: "12px" } }, data.missingStyles.join("、"))
          ), [
            el("button", { type: "button", class: "btn", onClick: () => closeModal() }, "稍后处理"),
            el("button", { type: "button", class: "btn btn-primary", onClick: () => { closeModal(); void openSwitchStyleModal(data.kit); } }, "去替换默认画风"),
          ]);
        }
      } catch (e) {
        toast(e?.message || "导入资产包失败", { type: "error" });
      } finally {
        importZipInput.value = "";
      }
    });

    const newKitAiSess = getAssetArchitectSessionSummary("");
    const newKitAiLabel = newKitAiSess?.committing || newKitAiSess?.busy
      ? "⏳ 回到 AI 新建库"
      : (newKitAiSess ? "✨ 继续 AI 新建库" : "＋ AI 新建库");
    const leftRail = galleries?.rail(el("div", { class: "ak-personal" },
      el("div", { class: "row", style: { gap: "6px" } },
        el("button", {
          type: "button",
          class: "btn btn-primary btn-sm",
          style: { flex: "1" },
          title: newKitAiSess ? "继续上次未完成的 AI 资产构建工坊进度" : "打开全屏 AI 资产构建工坊创建整套资产库",
          onClick: () => void ensureStylesCatalog().then((styles) => launchArchitectView({
            targetKit: null,
            styles,
            ctx,
            onCommitted: (id) => { ui.drawerItem = null; void refreshKits(id); },
            onSwitchManual: () => void openNewKitModal(),
          })),
        }, newKitAiLabel),
        el("button", { type: "button", class: "btn btn-sm", title: "导入 .handraw-kit.zip 资产包", onClick: () => importZipInput.click() }, "导入"),
        importZipInput
      ),
      el("div", { class: "ak-rail-sec ak-personal-list" },
        defaultKit ? makeKitRow(defaultKit) : null,
        ...otherKits.slice(0, 10 - (defaultKit ? 1 : 0)).map(makeKitRow),
        otherKits.length > 10 - (defaultKit ? 1 : 0) ? el("button", { type: "button", class: "ak-more-kits-btn", onClick: () => { ui.allAssetsView = true; void loadAllPersonalAssets(); } }, "⌄ 查看更多资产库") : null,
        filteredKits.length ? null : el("p", { class: "muted" }, qk ? "没有匹配的资料库" : "正在加载…")
      ),
    ));

    // Main area
    const main = el("section", { class: "ak-main" });
    if (ui.allAssetsView) {
      const personal = ui.kits.filter(k => !k.isOfficial && !k.isExtension && !k.isBuiltin);
      const allQuery = ui.kitQuery.trim().toLowerCase();
      const filteredPersonal = personal.filter(k => !allQuery || String(k.name || "").toLowerCase().includes(allQuery));
      const shown = ui.allAssetKitFilter === "all" ? filteredPersonal : filteredPersonal.filter(k => k.id === ui.allAssetKitFilter);
      const head = el("div", { class: "ak-all-assets-head" },
        el("div", null, el("h2", null, "全部我的资产库"), el("span", { class: "muted" }, `${shown.length} 个资料库`)),
        el("div", { class: "ak-all-assets-search row" },
          el("input", { class: "input", type: "search", value: ui.kitQuery, placeholder: "搜索我的资产库…", "aria-label": "搜索我的资产库", onInput: e => { if (e.isComposing) return; const pos = e.target.selectionStart; ui.kitQuery = e.target.value; paint(); const next = root.querySelector(".ak-all-assets-search input"); next?.focus({ preventScroll: true }); next?.setSelectionRange(pos, pos); }, onCompositionend: e => { const pos = e.target.selectionStart; ui.kitQuery = e.target.value; paint(); const next = root.querySelector(".ak-all-assets-search input"); next?.focus({ preventScroll: true }); next?.setSelectionRange(pos, pos); }, onKeydown: e => { if (e.isComposing || e.keyCode === 229) return; if (e.key === "Enter") e.preventDefault(); } }),
          el("select", { class: "select select-sm", value: ui.allAssetKitFilter, onChange: e => { ui.allAssetKitFilter = e.target.value; paint(); } },
            el("option", { value: "all" }, "全部资料库"), ...personal.map(k => el("option", { value: k.id }, k.name))),
          el("button", { type: "button", class: "btn btn-sm", onClick: () => { ui.allAssetsView = false; void loadActiveKit(); } }, "返回当前库")
        )
      );
      const grid = el("div", { class: "ak-grid ak-all-assets-grid" });
      for (const k of shown) {
        const stats = [k.characterCount ? `${k.characterCount}角` : "", k.propCount ? `${k.propCount}道` : "", k.sceneCount ? `${k.sceneCount}场` : ""].filter(Boolean).join(" · ") || "空库";
        grid.append(el("button", { type: "button", class: "ak-kit-card", onClick: () => { ui.allAssetsView = false; ui.activeKitId = k.id; void loadActiveKit(); } },
          el("span", { class: "ak-kit-card-icon" }, "▦"), el("strong", null, k.name), el("span", { class: "muted" }, stats)
        ));
      }
      if (!shown.length) grid.append(el("p", { class: "muted" }, "我的资产库还没有资料库"));
      main.append(head, grid);
    } else if (!kit) {
      main.appendChild(el("div", { class: "muted", style: { padding: "40px", textAlign: "center" } }, "正在加载资产库…"));
    } else {
      const hero = el("div", { class: "ak-hero" },
        el("div", { class: "row ak-library-title", style: { gap: "14px", alignItems: "center", minWidth: 0 } },
          kit.coverImage ? bindLocalImgFallback(el("img", {
            class: "ak-hero-cover",
            src: localImg(kit.coverImage),
            alt: kit.name,
            title: "点击放大预览",
            style: { cursor: "zoom-in" },
            onClick: () => openMediaLightbox({ items: [{ path: kit.coverImage, title: kit.name }], title: kit.name }),
          }), { compact: true }) : el("div", { class: "ak-hero-cover is-empty" }, kit.isDefaultInbox ? "收" : Array.from(kit.name || "库")[0]),
          el("div", { class: "col", style: { gap: "4px", minWidth: 0 } },
            el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
              el("h2", { style: { margin: 0, fontSize: "18px" } }, kit.name),
              retNovelCtx ? el("button", {
                type: "button",
                class: "btn btn-sm",
                style: { whiteSpace: "nowrap" },
                title: `返回有声漫工作台 · ${retNovelCtx.title || kit.linkedNovelStudioTitle || "当前项目"}`,
                onClick: () => ctx?.go?.(retNovelCtx.view || "comic", {
                  projectDir: retNovelCtx.projectDir,
                  tab: retNovelCtx.tab,
                  chapterKey: retNovelCtx.chapterKey,
                }),
              }, `← 返回有声漫 · ${retNovelCtx.title || kit.linkedNovelStudioTitle || "当前项目"}`) : null,
              (kit.linkedNovelStudioDir && (!retNovelCtx || retNovelCtx.projectDir !== kit.linkedNovelStudioDir)) ? el("button", {
                type: "button",
                class: "ak-badge",
                style: { cursor: "pointer", border: "1px solid var(--line)" },
                title: `打开有声漫工作台中的《${kit.linkedNovelStudioTitle || kit.linkedNovelStudioDir}》`,
                onClick: () => ctx?.go?.("comic", { projectDir: kit.linkedNovelStudioDir, tab: "overview" }),
              }, `🎬 有声漫 · ${kit.linkedNovelStudioTitle || "查看项目"} →`) : (kit.linkedArticleIndexPath ? el("button", {
                type: "button",
                class: "ak-badge",
                style: { cursor: "pointer", border: "1px solid var(--line)" },
                title: `打开文章工作台中的《${kit.linkedArticleBookTitle || kit.linkedArticleBookDir}》书目控制台`,
                onClick: () => ctx?.go?.("article", { openVaultFile: kit.linkedArticleIndexPath }),
              }, `📖 书目：${kit.linkedArticleBookTitle || kit.linkedArticleBookDir} →`) : (kit.linkedNovelProjectId ? el("span", { class: "ak-badge" }, "📖 连载漫剧") : null)),
              createStyleCoverButton({
                styles: ui.stylesCatalog,
                value: kit.defaultStyleId || "",
                placeholder: "设置默认画风",
                compact: true,
                onClick: () => void openSwitchStyleModal(kit, { openPickerImmediately: true }),
              })
            ),
            el("p", { class: "muted", style: { margin: 0, fontSize: "12.5px", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" } }, kit.summary || kit.eraSpec || `${kit.characters?.length || 0} 位角色 · ${kit.props?.length || 0} 件道具 · ${kit.scenes?.length || 0} 个场景`)
          )
        ),
        el("div", { class: "row ak-hero-actions" },
          el("details", { class: "ak-library-menu",
            onMousedown: e => { if (e.target.closest("button")) e.preventDefault(); },
            onKeydown: e => {
              if (e.isComposing || e.keyCode === 229) return;
              if (e.key === "Escape") {
                e.stopPropagation();
                e.currentTarget.open = false;
                e.currentTarget.querySelector("summary")?.focus({ preventScroll: true });
              }
            },
            onFocusout: e => {
              const menu = e.currentTarget;
              // Safari may report a null relatedTarget when clicking a button.
              setTimeout(() => { if (!menu.contains(document.activeElement)) menu.open = false; }, 0);
            },
          },
            el("summary", { class: "btn btn-sm" }, "管理库"),
            el("div", { class: "ak-library-options", onClick: e => { e.currentTarget.parentElement.open = false; } },
              el("button", { type: "button", class: "btn btn-sm", onClick: () => openKitSettingsModal(kit) }, "设置与人设"),
              el("button", {
                type: "button",
                class: "btn btn-sm",
                onClick: async () => {
                  const res = await api("POST", `/api/asset-kits/${encodeURIComponent(kit.id)}/duplicate`, {});
                  await refreshKits(res?.kit?.id);
                  inkFeedback("已复制资产库", { icon: "copy" });
                },
              }, "复制库"),
              el("button", {
                type: "button",
                class: "btn btn-sm",
                title: "导出为单个 .handraw-kit.zip（画风仅存 ID）",
                onClick: async () => {
                  try {
                    const resp = await fetch(`/api/asset-kits/${encodeURIComponent(kit.id)}/export`, {
                      headers: { "X-Handraw-Token": getToken() },
                    });
                    if (!resp.ok) throw new Error("导出失败");
                    const blob = await resp.blob();
                    const a = document.createElement("a");
                    a.href = URL.createObjectURL(blob);
                    a.download = `${kit.name || kit.id}.handraw-kit.zip`;
                    a.click();
                    setTimeout(() => URL.revokeObjectURL(a.href), 2000);
                    inkFeedback("已导出资产包", { tone: "seal" });
                  } catch (e) {
                    toast(e?.message || "导出失败", { type: "error" });
                  }
                },
              }, "导出资产包"),
            )
          ),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            title: "携带本库默认画风与角色参考图前往生图工作台",
            onClick: () => {
              const refs = [];
              const refMeta = [];
              for (const ch of (kit.characters || [])) {
                const img = getCharacterThumb(ch);
                if (img && refs.length < 6) {
                  refs.push(img);
                  refMeta.push({ index: refs.length, source: "asset", localPath: img, label: ch.name, role: "角色长相", note: ch.appearance || "" });
                }
              }
              ctx?.go?.("create", { style: kit.defaultStyleId || "", refs, refMeta });
            },
          }, "去生图"),
          el("button", {
            type: "button",
            class: "btn btn-primary btn-sm",
            onClick: () => ctx?.go?.("canvas", { openAssetKitId: kit.id }),
          }, "画布创作 →")
        )
      );

      const visCharsAll = (kit.characters || []).filter((c) => isKitItemInChapterFilter("character", c));
      const visPropsAll = (kit.props || []).filter((p) => isKitItemInChapterFilter("prop", p));
      const visScenesAll = (kit.scenes || []).filter((s) => isKitItemInChapterFilter("scene", s));
      const visRefsAll = ui.chapterMatch ? [] : (kit.refs || []);
      const visPromptsAll = ui.chapterMatch ? [] : (kit.prompts || []);

      const counts = {
        all: visCharsAll.length + visPropsAll.length + visScenesAll.length + visRefsAll.length + visPromptsAll.length,
        character: visCharsAll.length,
        prop: visPropsAll.length,
        scene: visScenesAll.length,
        ref: visRefsAll.length,
        prompt: visPromptsAll.length,
      };
      const visibleKindTabs = KIND_TABS.filter((t) => t.key !== "prompt" || counts.prompt > 0);
      if (ui.tab === "prompt" && counts.prompt === 0) ui.tab = "all";
      const tabBar = el("div", { class: "tabs ak-tabs" },
        ...visibleKindTabs.map((t) => el("button", {
          type: "button",
          class: "tab" + (ui.tab === t.key ? " active" : ""),
          onClick: () => { ui.tab = t.key; statusFilter = "all"; ui.selectedKeys.clear(); paint(); },
        }, t.label, el("span", { class: "ak-tab-total" }, String(counts[t.key] || 0))))
      );

      const itemSearch = el("input", { class: "input input-sm ak-item-search", type: "search", "aria-label": "搜索资产", value: ui.itemQuery, placeholder: "搜索资产…" });
      itemSearch.addEventListener("input", (event) => {
        if (event.isComposing) return;
        const caret = itemSearch.selectionStart;
        ui.itemQuery = itemSearch.value;
        paint();
        const next = root.querySelector(".ak-item-search");
        if (next) { next.focus({ preventScroll: true }); next.setSelectionRange(caret, caret); }
      });
      itemSearch.addEventListener("compositionend", () => { ui.itemQuery = itemSearch.value; paint(); });

      const qi = ui.itemQuery.trim().toLowerCase();
      const matchText = (...parts) => !qi || parts.some((p) => String(p || "").toLowerCase().includes(qi));
      const checks = new Map();
      const generatable = new Map();
      function selectionCheck(key, title, className) {
        const check = el("input", {
          type: "checkbox", class: className, checked: ui.selectedKeys.has(key),
          disabled: ui.batchDeleting, "aria-label": `选择 ${title}`,
          title: "选择此项，按住 Shift 可连续选择",
          onClick: e => { e.stopPropagation(); togglePick(key, e); },
        });
        checks.set(key, check);
        return check;
      }
      function updateCheck(key, checked) {
        const check = checks.get(key);
        check.checked = checked;
        check.closest(".ak-card, .ak-prompt-card, .nsas-item").classList.toggle("is-checked", checked);
      }
      function togglePick(key, event) {
        if (ui.batchDeleting) return;
        if (event?.shiftKey && ui.selectedKeys.size && checks.has(selectionAnchor) && selectionAnchor !== key) {
          const keys = [...checks.keys()];
          const a = keys.indexOf(selectionAnchor), b = keys.indexOf(key);
          const select = ui.selectedKeys.has(selectionAnchor);
          for (const k of keys.slice(Math.min(a, b), Math.max(a, b) + 1)) {
            if (select) ui.selectedKeys.add(k);
            else ui.selectedKeys.delete(k);
            updateCheck(k, select);
          }
          syncSelection();
          return;
        }
        selectionAnchor = key;
        if (!ui.selectedKeys.delete(key)) ui.selectedKeys.add(key);
        updateCheck(key, ui.selectedKeys.has(key));
        syncSelection();
      }
      function setSelection(keys) {
        selectionAnchor = "";
        ui.selectedKeys = new Set(keys);
        checks.forEach((_, key) => updateCheck(key, ui.selectedKeys.has(key)));
        syncSelection();
      }

      const content = el("div", { class: "ak-content" });
      if (ui.tab === "prompt") {
        const prompts = visPromptsAll.filter((p) => (ui.promptCat === "all" || p.category === ui.promptCat) && matchText(p.title, p.content, (p.tags || []).join(" ")));
        const pGrid = el("div", { class: "ak-prompt-grid" });
        if (!prompts.length) {
          pGrid.appendChild(el("p", { class: "muted" }, "暂无提示词片段，点击右上「＋ 新建提示词」添加纯文本模板（支持 {{变量}}）。"));
        } else {
          prompts.forEach((pm) => {
            const pKey = `prompt:${pm.id}`;
            const isChecked = ui.selectedKeys.has(pKey);
            pGrid.appendChild(el("div", {
              "data-ak-key": pKey,
              class: "ak-prompt-card" + (ui.drawerItem?.kind === "prompt" && ui.drawerItem?.itemId === pm.id ? " is-active" : "") + (isChecked ? " is-checked" : ""),
              onClick: (event) => {
                if (ui.selectedKeys.size || event.ctrlKey || event.metaKey || event.shiftKey) return togglePick(pKey, event);
                ui.drawerItem = { kind: "prompt", itemId: pm.id }; paint();
              },
            },
              el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px" } },
                el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
                  selectionCheck(pKey, pm.title, "ak-prompt-check"),
                  el("span", { class: "ak-badge" }, promptCategoryLabel(pm.category)),
                  el("strong", null, pm.title)
                ),
                el("div", { class: "row ak-prompt-actions", style: { gap: "4px", alignItems: "center" } },
                  el("button", {
                    type: "button",
                    class: "btn btn-sm",
                    onClick: (e) => { e.stopPropagation(); void copyText(pm.content); inkFeedback("已复制提示词", { anchor: e.currentTarget, icon: "copy" }); },
                  }, "复制"),
                  el("button", {
                    type: "button",
                    class: "icon-btn",
                    title: "删除",
                    style: { width: "26px", height: "26px", fontSize: "12px" },
                    onClick: (e) => { e.stopPropagation(); void quickDeleteItem(kit, "prompt", pm.id, pm.title); },
                  }, "🗑")
                )
              ),
              renderHighlightedPrompt(pm.content)
            ));
          });
        }
        content.appendChild(pGrid);
      } else {
        const grid = el("div", { class: mode === "text" ? "nsas-grid" : "ak-grid" });
        const galleryItems = [];
        const pushCard = (kind, item, img, title, sub, pill) => {
          if (!showExtras && item.scope === "ephemeral") return;
          const cKey = `${kind}:${item.id}`;
          const target = kind === "character" ? currentLook(item) : item;
          const status = reviewLabel(item, target);
          if (voiceFilters.includes(statusFilter)) {
            if (kind !== "character" || dialogue.get(item, target).filter !== statusFilter) return;
          } else if (statusFilter !== "all" && !status.includes(statusFilter)) return;
          if (kind === "character") img = target.refSpecs?.[0]?.path || target.refSpecs?.[0]?.localPath || "";
          const isSel = ui.drawerItem?.kind === kind && ui.drawerItem?.itemId === item.id;
          const isChecked = ui.selectedKeys.has(cKey);
          let galleryIdx = -1;
          if (img) {
            galleryIdx = galleryItems.length;
            galleryItems.push({ path: img, title: title || item.name || "" });
          }
          if (["character", "prop", "scene"].includes(kind)) generatable.set(cKey, { kind, item, hasImg: Boolean(img) });
          const openDrawer = (event) => {
            if (ui.selectedKeys.size || event.ctrlKey || event.metaKey || event.shiftKey) return togglePick(cKey, event);
            ui.drawerItem = { kind, itemId: item.id, lookId: target.id }; paint();
          };
          if (mode === "text" && entityLists[kind]) {
            grid.appendChild(textCard(kind, item, target, selectionCheck(cKey, title, "ak-prompt-check"),
              () => { ui.drawerItem = { kind, itemId: item.id, lookId: target.id }; paint(); }, cKey, img, e => togglePick(cKey, e)));
            return;
          }
          const failErr = (ui.batchGenJob?.kitId === kit.id && ui.batchGenJob?.failedKeys?.[kind === "character" ? cKey + ":" + target.id : cKey]) || "";
          grid.appendChild(el("div", {
            role: "button",
            tabindex: "0",
            "data-ak-key": cKey,
            "data-ak-target": generationKey(kind, item, target !== item ? target.id : ""),
            class: `ak-card is-${kind}${isSel ? " is-active" : ""}${isChecked ? " is-checked" : ""}`,
            onClick: openDrawer,
            onKeydown: (e) => {
              if (e.target === e.currentTarget && (e.key === "Enter" || e.key === " ")) {
                e.preventDefault();
                openDrawer(e);
              }
            },
          },
            el("div", { class: "ak-card-media" },
              img ? el("img", { src: localImg(img, 420), alt: title, loading: "lazy", decoding: "async", "data-local-fallback": "1", onError: e => {
                e.currentTarget.replaceWith(el("div", { class: "ak-card-empty" }, "图片加载失败"));
              } }) : el("div", { class: "ak-card-empty" }, kind === "prompt" ? "提示词" : "暂无图片"),
              failErr ? el("span", { class: "ak-card-fail-badge", title: failErr }, "⚠ 生图失败") : null,
              selectionCheck(cKey, title, "ak-card-check"),
              img ? el("button", {
                type: "button",
                class: "ak-card-zoom",
                title: "放大预览原图",
                "aria-label": `放大预览 ${title}`,
                onClick: (e) => {
                  e.stopPropagation();
                  openMediaLightbox({ items: galleryItems, index: galleryIdx, title: kit.name || title });
                },
              }, previewInkIcon("zoom")) : (["character", "prop", "scene"].includes(kind) ? el("button", {
                type: "button",
                class: "ak-card-gen",
                title: failErr ? `重试生图（上次失败：${failErr}）` : "生成图片",
                "aria-label": `为 ${title} 生成图片`,
                disabled: Boolean(generationState(generationKey(kind, item, target !== item ? target.id : ""))),
                onClick: (e) => {
                  e.stopPropagation();
                  void openBatchGenerateModal(kit, [{ kind, item, hasImg: false, force: true }]);
                },
              }, (() => {
                const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
                svg.setAttribute("viewBox", "0 0 24 24");
                svg.setAttribute("aria-hidden", "true");
                svg.setAttribute("fill", "none");
                svg.setAttribute("stroke", "currentColor");
                svg.setAttribute("stroke-linecap", "round");
                svg.setAttribute("stroke-linejoin", "round");
                [
                  ["M11.5 3.5Q12.2 9.4 17.8 10.2Q12.1 11 11.4 17Q10.6 11 5 10.1Q10.7 9.4 11.5 3.5Z", "1.75"],
                  ["M18.6 14.4L18.8 18.8M16.4 16.6L20.8 16.5", "1.65"],
                  ["M5.4 16.8L5.5 19.6M4.1 18.2L6.9 18.1", "1.45"],
                ].forEach(([d, w]) => {
                  const p = document.createElementNS(svg.namespaceURI, "path");
                  p.setAttribute("d", d);
                  p.setAttribute("stroke-width", w);
                  svg.appendChild(p);
                });
                return svg;
              })()) : null),
              el("button", {
                type: "button",
                class: "ak-card-del",
                title: ui.chapterFilterKeys.length ? "从所选章节移除（如需彻底删除，请勾选后点击「彻底删除」或打开详情）" : "删除",
                "aria-label": ui.chapterFilterKeys.length ? `从所选章节移除 ${title}` : `删除 ${title}`,
                onClick: (e) => {
                  e.stopPropagation();
                  if (ui.chapterFilterKeys.length) void detachChapters([{ kind, item }]);
                  else void quickDeleteItem(kit, kind, item.id, item.name || item.title || title);
                },
              }, "🗑"),
              pill && pill !== sub ? el("span", { class: "ak-card-pill" }, pill) : null
            ),
            el("div", { class: "ak-card-meta" },
              el("div", { class: "ak-meta-title" }, el("strong", { title }, title),
                status ? el("span", { class: "ak-status" }, status) : null),
              el("span", { class: "muted", style: { fontSize: "11.5px" } }, sub),
              kind === "character" ? voiceBadge(kit, item, target) : null
            )
          ));
        };

        if (ui.tab === "all" || ui.tab === "character") {
          visCharsAll.filter((c) => matchText(c.name, c.roleTag, c.appearance, ...(c.looks || []).map(l => [l.label, l.appearance].join(" ")), (c.aliases || []).join(" "))).forEach((ch) => {
            const lookCnt = Array.isArray(ch.looks) ? ch.looks.length : 1;
            pushCard("character", ch, getCharacterThumb(ch), ch.name, ch.roleTag || "角色", lookCnt > 1 ? `${lookCnt} 套造型` : "角色");
          });
        }
        if (ui.tab === "all" || ui.tab === "prop") {
          visPropsAll.filter((p) => matchText(p.name, p.description)).forEach((pr) => {
            pushCard("prop", pr, getPropThumb(pr), pr.name, pr.inscription ? `铭文: ${pr.inscription}` : "道具", "道具");
          });
        }
        if (ui.tab === "all" || ui.tab === "scene") {
          visScenesAll.filter((s) => matchText(s.name, s.description)).forEach((sc) => {
            const vc = Array.isArray(sc.variants) ? sc.variants.length : 0;
            pushCard("scene", sc, getSceneThumb(sc), sc.name, "场景", vc > 1 ? `${vc} 变体` : "场景");
          });
        }
        if (ui.tab === "all" || ui.tab === "ref") {
          visRefsAll.filter((r) => matchText(r.name, r.note, r.category, (r.tags || []).join(" "))).forEach((rf) => {
            pushCard("ref", rf, rf.image, rf.name, rf.category && rf.category !== "other" ? rf.category : "参考图", "参考图");
          });
        }
        if (ui.tab === "all") {
          visPromptsAll.filter((p) => matchText(p.title, p.content)).forEach((pm) => {
            pushCard("prompt", pm, "", pm.title, promptCategoryLabel(pm.category), "提示词");
          });
        }
        if (!grid.childNodes.length && (statusFilter !== "all" || ui.itemQuery || ui.chapterMatch)) {
          grid.appendChild(el("p", { class: "muted" }, "当前筛选下没有资产"));
        } else if (!grid.childNodes.length) {
          const inlineIn = el("input", {
            class: "input",
            style: { flex: "1" },
            placeholder: "说一句你想创建的 IP、角色、场景或道具（如：新婚情侣日常漫画）…",
          });
          const launchAI = (prompt = "") => void ensureStylesCatalog().then((styles) => launchArchitectView({
            targetKit: kit.isDefaultInbox ? null : kit,
            styles,
            ctx,
            initialPrompt: prompt || inlineIn.value.trim(),
            onCommitted: (id) => void refreshKits(id),
            onSwitchManual: () => void openCreateItemModal(ui.tab),
          }));
          inlineIn.addEventListener("keydown", (e) => {
            if (e.isComposing || e.keyCode === 229) return;
            if (e.key === "Enter") launchAI();
          });
          grid.appendChild(el("div", { class: "ak-empty-ai" },
            el("h3", { style: { margin: "0 0 6px" } }, "✨ 用一句话，让 AI 帮你构建整套资产"),
            el("p", { class: "muted", style: { margin: "0 0 14px", fontSize: "13px" } }, "无需逐个填表——说出想法或点选下方模板，AI 自动生成角色三视图、场景、道具与画风推荐。"),
            el("div", { class: "row", style: { gap: "8px", width: "100%", maxWidth: "560px" } },
              inlineIn,
              el("button", { type: "button", class: "btn btn-primary", onClick: () => launchAI() }, "✨ 开始构建")
            ),
            el("div", { class: "ak-empty-starters" },
              ...ASSET_STARTER_CARDS.slice(0, 4).map((c) => el("button", {
                type: "button",
                class: "aka-starter-card",
                onClick: () => launchAI(c.prompt),
              }, el("span", { class: "aka-starter-ico" }, c.icon), el("div", { class: "col", style: { gap: "2px" } }, el("strong", { style: { fontSize: "12.5px" } }, c.title), el("span", { class: "muted", style: { fontSize: "11px" } }, c.desc))))
            )
          ));
        }
        content.appendChild(grid);
      }
      for (const key of ui.selectedKeys) {
        if (!checks.has(key)) ui.selectedKeys.delete(key);
      }
      const missing = Array.from(generatable).filter(([, asset]) => !asset.hasImg).map(([key]) => key);
      const selectAllCheck = el("input", {
        type: "checkbox", disabled: ui.batchDeleting || !checks.size,
        onChange: () => setSelection(selectAllCheck.checked ? checks.keys() : []),
      });
      const selectAll = el("label", { class: "ak-select-all", title: `选择当前可见的 ${checks.size} 项` }, selectAllCheck, "全选");
      const countLabel = el("span", { class: "ak-selection-count", "aria-live": "polite" });
      const actions = el("div", { class: "row ak-actions" });
      const isBatchGenRunning = ui.batchGenJob?.status === "running" && ui.batchGenJob.kitId === kit.id;
      const linkedNovelDir = linkedNovelDirOf(kit);
      const hasLinkedNovel = Boolean(linkedNovelDir || kit.linkedNovelProjectId || kit.linkedArticleIndexPath);
      if (!hasLinkedNovel && statusFilter === "对白待核对") statusFilter = "all";
      const visibleVoiceFilters = hasLinkedNovel ? voiceFilters : voiceFilters.filter(v => v !== "对白待核对");
      const kitChChip = ui.chapterFilterKeys.length > 0 ? el("span", {
        class: "ak-ch-filter-chip",
        title: ui.chapterFilterTitles.join("、"),
      },
        el("span", null, `仅看 ${ui.chapterFilterKeys.length} 章${ui.chapterFilterKeys.length === 1 && ui.chapterFilterTitles[0] ? `（${ui.chapterFilterTitles[0].slice(0, 12)}）` : ""}`),
        el("button", {
          type: "button",
          class: "pc-link-btn",
          style: { fontSize: "11px", lineHeight: 1, padding: "0 2px" },
          title: "清除章节筛选，查看整库全部资产",
          onClick: () => void applyKitChapterFilter(kit, []),
        }, "✕")
      ) : null;
      const viewBar = el("div", { class: "ak-view-bar" }, tabBar,
          el("div", { class: "tabs ak-mode", "aria-label": "资产显示模式" },
            ...[["text", "文字"], ["image", "图片"]].map(([id, label]) => el("button", {
              type: "button", "data-ak-mode": id, class: "tab" + (mode === id ? " active" : ""), "aria-pressed": String(mode === id),
              onClick: () => switchMode(id),
            }, label)))
      );
      const toolbar = el("div", { class: "ak-toolbar" },
        el("div", { class: "ak-filters" },
          itemSearch,
          el("select", { class: "select select-sm", "aria-label": "资产状态", onChange: async e => {
            const filter = e.target.value;
            if (voiceFilters.includes(filter)) await dialogue.done;
            if (!e.target.isConnected || e.target.value !== filter) return;
            statusFilter = filter;
            ui.selectedKeys.clear();
            paint();
          } },
            ...["all", "待确认", "待更新", "待核对", ...(["all", "character"].includes(ui.tab) ? visibleVoiceFilters : [])].map(value => el("option", { value, selected: value === statusFilter }, value === "all" ? "全部状态" : value))),
          embedded && params.currentChapterKey ? el("button", { type: "button", class: "btn btn-sm", onClick: () => void applyKitChapterFilter(kit, [params.currentChapterKey]) }, "本章") : null,
          el("button", { type: "button", class: "btn btn-sm" + (showExtras ? " btn-primary" : ""), "aria-pressed": String(showExtras), title: showExtras ? "隐藏龙套资产" : "显示龙套资产", onClick: () => { showExtras = !showExtras; ui.selectedKeys.clear(); paint(); } }, showExtras ? "隐藏龙套" : "显示龙套"),
          linkedNovelDir ? el("button", {
            type: "button",
            class: "btn btn-sm",
            disabled: ui.chapterFiltering,
            title: "仅浏览所选小说章节（可多选）涉及的角色、道具与场景",
            onClick: () => void openKitChapterPicker(kit),
          }, ui.chapterFiltering ? "筛选中…" : (ui.chapterFilterKeys.length > 0 ? "改选章节" : "选章节")) : null,
          kitChChip,
          ui.tab === "prompt" ? el("select", {
            class: "select select-sm",
            onChange: (e) => { ui.promptCat = e.target.value; paint(); },
          },
            el("option", { value: "all", selected: ui.promptCat === "all" }, "全部分类"),
            ...PROMPT_CATEGORIES.map((c) => el("option", { value: c.key, selected: ui.promptCat === c.key }, c.label))
          ) : null,
        ),
        el("div", { class: "ak-picks" }, selectAll,
          missing.length ? el("button", {
            type: "button", class: "pc-link-btn", disabled: ui.batchDeleting,
            title: "仅选择当前结果中还没有图片的角色、道具和场景",
            onClick: () => setSelection(missing),
          }, `选无图项 (${missing.length})`) : null,
          countLabel
        ),
        actions
      );
      function syncSelection() {
        const count = ui.selectedKeys.size;
        content.classList.toggle("has-selection", count > 0);
        toolbar.classList.toggle("has-selection", count > 0);
        selectAllCheck.checked = count > 0 && count === checks.size;
        selectAllCheck.indeterminate = count > 0 && count < checks.size;
        countLabel.textContent = count ? `已选 ${count} 项` : "";
        clear(actions);
        if (count) {
          const selected = Array.from(ui.selectedKeys, key => generatable.get(key)).filter(Boolean);
          const selBtns = [
            el("button", {
              type: "button", class: "btn btn-sm", disabled: ui.batchDeleting,
              title: "取消选择 (Esc)", onClick: () => setSelection([]),
            }, "取消选择"),
            ui.chapterFilterKeys.length ? el("button", {
              type: "button", class: "btn btn-sm", disabled: ui.batchDeleting,
              title: "仅移除与所选章节的关联，保留其他章节和原图",
              onClick: () => void detachChapters(selected),
            }, ui.batchDeleting ? "处理中…" : `从所选章节移除 (${count})`) : null,
            el("button", {
              type: "button", class: "btn btn-sm btn-danger", disabled: ui.batchDeleting,
              title: ui.chapterFilterKeys.length ? "从整个资产库永久删除选中资产" : "从资产库删除选中资产",
              onClick: () => void batchDeleteSelected(kit),
            }, ui.batchDeleting ? "删除中…" : `${ui.chapterFilterKeys.length ? "彻底删除" : "删除"} (${count})`),
          ];
          if (selected.length) {
            selBtns.push(
              el("button", {
                type: "button", class: "btn btn-sm",
                disabled: ui.batchDeleting || ui.batchDesignJob?.status === "running",
                title: "并发批量补全选中角色、道具与场景的概念美术设计",
                onClick: () => void startBatchDesign(kit, selected),
              }, ui.batchDesignJob?.status === "running" ? "补全中…" : `✨ 补全设计 (${selected.length})`),
              el("button", {
                type: "button", class: "btn btn-sm btn-primary",
                disabled: ui.batchDeleting,
                title: "仅为选中的角色、道具和场景生图",
                onClick: () => void openBatchGenerateModal(kit, selected),
              }, `批量生图 (${selected.length})`),
              selected.some(it => it.kind === "character" && it.item.looks?.length > 1) ? el("button", {
                type: "button", class: "btn btn-sm",
                disabled: ui.batchDeleting,
                title: "重新生成所选角色的全部造型，包含已有图片的造型",
                onClick: () => void openBatchGenerateModal(kit, selected.map(it => it.kind === "character" ? { ...it, allLooks: true, force: true } : it)),
              }, "重生成全部造型") : null
            );
          }
          actions.append(...selBtns.filter(Boolean));
        } else {
          const failures = ui.batchGenJob?.kitId === kit.id && ui.batchGenJob.failedKeys;
          if (!isBatchGenRunning && failures && Object.keys(failures).length) {
            const visible = Array.from(generatable.values());
            const failedCount = generationTargets(visible, ui.chapterFilterKeys, currentLook, failures).length;
            if (failedCount) actions.appendChild(el("button", {
              type: "button", class: "btn btn-sm",
              onClick: () => void openBatchGenerateModal(kit, visible, failures),
            }, `重试失败项 (${failedCount})`));
          }
          const kitAiSess = getAssetArchitectSessionSummary(kit.isDefaultInbox ? "" : kit.id);
          const kitAiLabel = kitAiSess?.committing || kitAiSess?.busy
            ? "⏳ 回到 AI 工坊"
            : (kitAiSess ? "✨ 继续 AI 工坊" : "AI 构建资产");
          actions.append(
              el("button", {
                type: "button",
                class: "btn btn-primary btn-sm",
                title: kitAiSess ? "恢复上次未完成的 AI 资产构建工坊会话与蓝图" : "打开全屏 AI 资产构建工坊",
                onClick: () => void ensureStylesCatalog().then((styles) => launchArchitectView({
                  targetKit: kit.isDefaultInbox ? null : kit,
                  styles,
                  ctx,
                  onCommitted: (id) => void refreshKits(id),
                  onSwitchManual: () => void openCreateItemModal(ui.tab),
                })),
              }, kitAiLabel),
              el("button", { type: "button", class: "btn btn-sm", title: "手动表单 / 直接上传 Logo 或精确粘贴提示词", onClick: () => void openCreateItemModal(ui.tab) }, "＋ 新增")
          );
        }
      }
      main.addEventListener("keydown", event => {
        if (event.key !== "Escape" || event.isComposing || event.keyCode === 229 || ui.batchDeleting || !ui.selectedKeys.size) return;
        if (event.target.closest("input:not([type=checkbox]), textarea, select, [contenteditable]")) return;
        event.preventDefault();
        setSelection([]);
      });
      syncSelection();
      syncBatchGenBanner();
      syncBatchDesignBanner();
      if (!embedded) main.appendChild(hero);
      if (articlePage) main.append(el("div", { class: "ak-controls" }, batchGenBanner, batchDesignBanner, viewBar, toolbar), content);
      else main.append(batchGenBanner, batchDesignBanner, viewBar, toolbar, content);
    }

    const drawer = renderDrawer();
    const shell = el("div", { class: "ak-shell" + (embedded ? " is-embedded" : "") + (drawer ? " has-drawer" : "") }, embedded ? null : leftRail, main, drawer);
    root.appendChild(shell);
    const viewport = shell.querySelector(".ak-content");
    const drawerKey = drawer && ui.drawerItem ? ui.drawerItem.kind + ":" + ui.drawerItem.itemId : "";
    const changedDrawer = drawerKey !== previousDrawerKey;
    if (drawer && !changedDrawer) {
      if (drawerScroll) drawer.querySelector(".ak-drawer-body").scrollTop = drawerScroll;
      const tree = drawer.querySelector(".ak-drawer-tree");
      if (tree && treeScroll) tree.scrollTop = treeScroll;
    }
    const anchor = drawerKey || previousDrawerKey;
    previousDrawerKey = drawerKey;
    if (viewport) {
      (articlePage || viewport).scrollTop = scroll;
      if (changedDrawer && anchor && scroll > 0) centerCard(viewport, anchor);
      if (editingKey) {
        const card = Array.from(viewport.querySelectorAll("[data-ak-target]")).find(c => c.dataset.akTarget === editingKey);
        const next = card?.querySelector(".ak-text-media textarea");
        if (next) {
          next.focus({ preventScroll: true });
          next.setSelectionRange(editor.selectionStart, editor.selectionEnd);
          next.scrollTop = editor.scrollTop;
        }
      }
      viewport.addEventListener("pointerdown", e => {
        const card = e.target.closest("[data-ak-key]");
        if (card) locatedKey = card.dataset.akKey;
      });
    }
    syncCardGeneratingVisuals();
  }

  galleries?.start();
  params.onRefreshReady?.(() => loadActiveKit(), () => autosave.flush());
  // Paint cached kits & active kit immediately when warm, then revalidate in parallel (#949).
  const initialKitId = String(params?.kitId || ui.activeKitId || "").trim();
  const cachedKitsRes = typeof getCachedApi === "function" ? getCachedApi("/api/asset-kits") : null;
  if (Array.isArray(cachedKitsRes?.items)) {
    ui.kits = cachedKitsRes.items;
    if (embedded && params?.kitId && !ui.kits.some((k) => k.id === params.kitId)) ui.kits.push({ id: params.kitId });
    if (initialKitId) ui.activeKitId = initialKitId;
    if (!ui.kits.some((k) => k.id === ui.activeKitId)) ui.activeKitId = ui.kits[0]?.id || "kit_default";
  }
  const warmKitId = String(ui.activeKitId || initialKitId || "").trim();
  const cachedActiveRes = (warmKitId && typeof getCachedApi === "function")
    ? getCachedApi(`/api/asset-kits/${encodeURIComponent(warmKitId)}`)
    : null;
  if (cachedActiveRes?.kit) {
    ui.activeKit = cachedActiveRes.kit;
  }
  if (!params?.openArchitect) paint();
  void Promise.all([
    ensureStylesCatalog(),
    refreshKits(params?.kitId || "", { parallelKnownKit: Boolean(initialKitId || warmKitId) }),
  ]).then(() => {
    if (disposed) return;
    if (params?.openArchitect) {
      const seed = params.architectSeed || {};
      const explicitKitId = String(seed.targetKitId || params.targetKitId || "").trim();
      const targetKit = explicitKitId
        ? (ui.kits.find((k) => k.id === explicitKitId && !k.isDefaultInbox) || null)
        : null;
      void launchArchitectView({
        targetKit,
        styles: ui.stylesCatalog,
        ctx,
        initialPrompt: seed.prompt || "",
        initialDraft: seed.draft || null,
        initialImages: Array.isArray(seed.images) ? seed.images : [],
        initialNotice: seed.notice || "",
        replaceSession: Boolean(seed.draft),
        onCommitted: (id) => { ui.drawerItem = null; void refreshKits(id); },
        onSwitchManual: () => void openNewKitModal(),
      });
      return;
    }
    paint();
  });

  const unregAssetSave = registerSaveShortcut({
    id: "asset-kits",
    element: root,
    priority: 10,
    when: () => !disposed && !document.querySelector("dialog[open]"),
    onSave: async () => {
      if (autosave.busy()) {
        const ok = await autosave.flush();
        if (ok) inkFeedback("已保存", { tone: "seal" });
      } else {
        inkFeedback("已保存", { tone: "seal" });
      }
    },
  });

  const readArchitectSummaryKey = () => {
    const sNew = getAssetArchitectSessionSummary("");
    const activeKitId = ui.activeKit && !ui.activeKit.isDefaultInbox ? ui.activeKit.id : "";
    const sCur = activeKitId ? getAssetArchitectSessionSummary(activeKitId) : null;
    const fmt = (s) => (s ? `${s.hasContent ? 1 : 0}:${s.busy ? 1 : 0}:${s.committing ? 1 : 0}` : "0");
    return `${fmt(sNew)}|${activeKitId}:${fmt(sCur)}`;
  };
  let lastArchitectSummaryKey = readArchitectSummaryKey();
  const onArchitectSessionChanged = () => {
    if (disposed) return;
    const nextKey = readArchitectSummaryKey();
    if (nextKey === lastArchitectSummaryKey) return;
    lastArchitectSummaryKey = nextKey;
    paint();
  };
  window.addEventListener(ASSET_ARCHITECT_SESSION_EVENT, onArchitectSessionChanged);

  return () => {
    window.removeEventListener(ASSET_ARCHITECT_SESSION_EVENT, onArchitectSessionChanged);
    if (architectHandle) {
      try { architectHandle.dispose?.(); } catch {}
      architectHandle = null;
    }
    architectHost = null;
    unregAssetSave();
    root.removeEventListener("click", autosave.guard, true);
    void autosave.flush();
    disposed = true;
    dismissActiveCoachmark("dispose");
    galleries?.dispose();
    sizeObserver?.disconnect();
    stopBatchGenPoll();
    stopBatchDesignPoll();
  };
}
