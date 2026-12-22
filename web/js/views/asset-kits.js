import { assetAutosave } from "./asset-autosave.js";
import { designCharacterVoice } from "./comic-sound.js";
import { assetGalleries } from "./asset-galleries.js";
import { chapterLook, generationTargets } from "./asset-looks.js";
import { api, clear, cloneData, closeModal, confirmModal, copyText, el, getToken, localImg, showModal, toast } from "../api.js";
import { openMediaLightbox, previewInkIcon } from "../lightbox.js";
import { openReferencePickerModal } from "./ref-picker.js";
import { openResourceDialog, resourceId, resourceName, resourceThumbUrl } from "./studio-controls.js";
import { ASSET_STARTER_CARDS, openAssetArchitect } from "./asset-architect.js";
import { openChapterFilterModal } from "./novel-chapter-picker.js";

let sharedStylesCache = [];
let sharedStylesPromise = null;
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

async function loadAllStyles(force = false) {
  if (!force && sharedStylesCache.length > 0) return sharedStylesCache;
  if (!force && sharedStylesPromise) return sharedStylesPromise;
  sharedStylesPromise = Promise.all([
    api("GET", "/api/resources/styles").catch(() => ({ items: [] })),
    api("GET", "/api/mine/styles").catch(() => ({ items: [] })),
  ]).then(([pubRes, mineRes]) => {
    const map = new Map();
    for (const st of [...(mineRes?.items || []), ...(pubRes?.items || [])]) {
      const id = String(resourceId(st) || "").trim().toUpperCase();
      if (!id || map.has(id)) continue;
      map.set(id, st);
    }
    sharedStylesCache = Array.from(map.values());
    return sharedStylesCache;
  }).finally(() => {
    sharedStylesPromise = null;
  });
  return sharedStylesPromise;
}

function findStyleObj(styles, id) {
  const key = String(id || "").trim().toUpperCase();
  if (!key || !Array.isArray(styles)) return null;
  return styles.find((st) => {
    const rid = String(resourceId(st) || "").trim().toUpperCase();
    const cc = String(st?.communityCode || "").trim().toUpperCase();
    return rid === key || (cc && cc === key);
  }) || null;
}

function openStylePickerDialog(styles, currentId, onSelect, { allowClear = true, empty = "不指定画风" } = {}) {
  openResourceDialog({
    title: "画风",
    items: Array.isArray(styles) ? styles : [],
    selected: String(currentId || "").trim(),
    onSelect: (pickedId) => {
      if (typeof onSelect === "function") onSelect(String(pickedId || "").trim());
    },
    kind: "style",
    createKind: "style",
    allowRandom: true,
    empty: allowClear ? empty : "",
  });
}

function createStyleCoverButton({
  styles = [],
  value = "",
  placeholder = "选择画风",
  compact = false,
  block = false,
  allowClear = true,
  empty = "不指定画风",
  onChange = null,
  onClick = null,
} = {}) {
  let cur = String(value || "").trim();
  const btn = el("button", {
    type: "button",
    class: `ak-style-cover-btn${compact ? " is-compact" : ""}${block ? " is-block" : ""}`,
  });
  const render = () => {
    clear(btn);
    const st = findStyleObj(styles, cur);
    const thumb = st?.image ? resourceThumbUrl(st) : "";
    const label = st ? resourceName(st) : (cur ? `未找到画风（${cur}）` : placeholder);
    btn.title = st ? `${resourceName(st)}（点击打开画风库并定位）` : placeholder;
    if (thumb) {
      btn.appendChild(el("img", { class: "ak-style-cover-thumb", src: thumb, alt: label }));
    } else {
      btn.appendChild(el("span", { class: "ak-style-cover-thumb is-empty" }, "🎨"));
    }
    btn.appendChild(el("span", { class: "ak-style-cover-name" }, label));
    btn.appendChild(el("span", { class: "ak-style-cover-caret" }, "▾"));
  };
  btn.addEventListener("click", async () => {
    if (typeof onClick === "function") {
      onClick(cur);
      return;
    }
    const list = styles.length ? styles : await loadAllStyles();
    styles = list;
    openStylePickerDialog(list, cur, (nextId) => {
      cur = nextId;
      render();
      if (typeof onChange === "function") onChange(nextId);
    }, { allowClear, empty });
  });
  btn.setValue = (nextId) => { cur = String(nextId || "").trim(); render(); };
  btn.getValue = () => cur;
  render();
  return btn;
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
    imagePath ? el("div", { class: "ak-modal-preview" }, el("img", {
      src: localImg(imagePath),
      alt: "资产预览",
      title: "点击放大预览",
      style: { cursor: "zoom-in" },
      onClick: () => openMediaLightbox({
        items: [{ path: imagePath, title: nameInput.value.trim() || "资产预览" }],
        title: nameInput.value.trim() || "资产预览",
      }),
    })) : null,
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
        toast(isUpdate && payload.lookMode === "new_look" ? "✓ 已存为角色新造型" : (isUpdate ? "✓ 已回写更新到资产库" : "✓ 已存入资产库"));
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

export async function openPickFromAssetKitModal({
  kinds = ["character", "prop", "scene", "ref"],
  initialKitId = "",
  onPick = null,
} = {}) {
  const [listRes, styles] = await Promise.all([
    api("GET", "/api/asset-kits").catch(() => ({ items: [] })),
    loadAllStyles(),
  ]);
  const kits = Array.isArray(listRes?.items) ? listRes.items : [];
  let activeKitId = initialKitId || kits.find((k) => !k.isDefaultInbox && k.totalCount > 0)?.id || kits[0]?.id || "kit_default";
  let activeKit = null;

  const rail = el("div", { class: "ak-picker-rail" });
  const grid = el("div", { class: "ak-picker-grid" });

  async function loadKit(id) {
    activeKitId = id;
    renderRail();
    clear(grid);
    grid.appendChild(el("p", { class: "muted" }, "加载中…"));
    try {
      const res = await api("GET", `/api/asset-kits/${encodeURIComponent(id)}`);
      activeKit = res?.kit || null;
      renderGrid();
    } catch {
      clear(grid);
      grid.appendChild(el("p", { class: "muted" }, "加载失败"));
    }
  }

  function renderRail() {
    clear(rail);
    kits.forEach((k) => {
      rail.appendChild(el("button", {
        type: "button",
        class: "ak-kit-btn" + (k.id === activeKitId ? " is-active" : ""),
        onClick: () => void loadKit(k.id),
      },
        el("span", { class: "ak-kit-btn-name" }, k.name),
        el("span", { class: "muted", style: { fontSize: "11px" } }, `${k.totalCount || 0}`)
      ));
    });
  }

  function pick(item) {
    closeModal();
    if (typeof onPick === "function") onPick(item);
  }

  function renderGrid() {
    clear(grid);
    if (!activeKit) return;
    const cards = [];
    if (kinds.includes("character")) {
      (activeKit.characters || []).forEach((ch) => {
        const looks = Array.isArray(ch.looks) && ch.looks.length ? ch.looks : [{ id: "look_1", label: "默认常态", appearance: ch.appearance, refSpecs: ch.refSpecs }];
        looks.forEach((lk) => {
          const img = lk.refSpecs?.[0]?.path || lk.refSpecs?.[0]?.localPath || getCharacterThumb(ch);
          cards.push(el("button", {
            type: "button",
            class: "ak-pick-card",
            onClick: () => pick({
              kitId: activeKit.id,
              kind: "character",
              itemId: ch.id,
              lookId: lk.id,
              name: ch.name,
              lookLabel: lk.label,
              styleId: lk.styleId || activeKit.defaultStyleId || "",
              note: lk.appearance || ch.appearance || "",
              role: "角色长相",
              image: img,
            }),
          },
            img ? el("img", { src: localImg(img), alt: ch.name }) : el("div", { class: "ak-pick-empty" }, "无图"),
            el("div", { class: "ak-pick-meta" },
              el("strong", null, ch.name),
              el("span", { class: "muted", style: { fontSize: "11px" } }, (() => {
                const st = findStyleObj(styles, lk.styleId);
                return `角色 · ${lk.label}${st ? ` · ${resourceName(st)}` : ""}`;
              })())
            )
          ));
        });
      });
    }
    if (kinds.includes("prop")) {
      (activeKit.props || []).forEach((pr) => {
        const img = getPropThumb(pr);
        cards.push(el("button", {
          type: "button",
          class: "ak-pick-card",
          onClick: () => pick({ kitId: activeKit.id, kind: "prop", itemId: pr.id, name: pr.name, note: pr.description || "", role: "服装道具", image: img }),
        },
          img ? el("img", { src: localImg(img), alt: pr.name }) : el("div", { class: "ak-pick-empty" }, "无图"),
          el("div", { class: "ak-pick-meta" }, el("strong", null, pr.name), el("span", { class: "muted", style: { fontSize: "11px" } }, "道具"))
        ));
      });
    }
    if (kinds.includes("scene")) {
      (activeKit.scenes || []).forEach((sc) => {
        const img = getSceneThumb(sc);
        cards.push(el("button", {
          type: "button",
          class: "ak-pick-card",
          onClick: () => pick({ kitId: activeKit.id, kind: "scene", itemId: sc.id, name: sc.name, note: sc.description || "", role: "场景氛围", image: img }),
        },
          img ? el("img", { src: localImg(img), alt: sc.name }) : el("div", { class: "ak-pick-empty" }, "无图"),
          el("div", { class: "ak-pick-meta" }, el("strong", null, sc.name), el("span", { class: "muted", style: { fontSize: "11px" } }, "场景"))
        ));
      });
    }
    if (kinds.includes("ref")) {
      (activeKit.refs || []).forEach((rf) => {
        cards.push(el("button", {
          type: "button",
          class: "ak-pick-card",
          onClick: () => pick({ kitId: activeKit.id, kind: "ref", itemId: rf.id, name: rf.name, note: rf.note || "", role: "角色长相", image: rf.image }),
        },
          rf.image ? el("img", { src: localImg(rf.image), alt: rf.name }) : el("div", { class: "ak-pick-empty" }, "无图"),
          el("div", { class: "ak-pick-meta" }, el("strong", null, rf.name), el("span", { class: "muted", style: { fontSize: "11px" } }, "参考图"))
        ));
      });
    }
    if (!cards.length) {
      grid.appendChild(el("p", { class: "muted" }, "该资产库暂无可选资产"));
    } else {
      cards.forEach((c) => grid.appendChild(c));
    }
  }

  const shell = el("div", { class: "ak-picker-shell" }, rail, grid);
  showModal("从资产库选取", shell, [el("button", { type: "button", class: "btn", onClick: () => closeModal() }, "关闭")], { className: "modal-wide" });
  void loadKit(activeKitId);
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
  };

  let disposed = false;
  let batchGenPolling = false;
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
        toast("已终止批量生图（已完成图片已保存）");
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
    el("span", { class: "nsrw-batch-dot", "aria-hidden": "true" }),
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

  function syncCardGeneratingVisuals() {
    root.querySelectorAll("[data-ak-target]").forEach(card => {
      const state = generationState(card.dataset.akTarget);
      card.classList.toggle("is-generating", Boolean(state));
      const media = card.querySelector(".ak-card-media, .ak-text-media");
      const overlay = media.querySelector(".ak-card-gen-overlay");
      if (state && !overlay) {
        media.appendChild(el("div", { class: "ak-card-gen-overlay", role: "status" },
          el("span", { class: "ak-card-gen-badge" },
            el("span", { class: "ak-card-gen-dot", "aria-hidden": "true" }),
            el("span", { class: "ak-gen-state" }, state)
          )
        ));
      } else if (state) {
        const label = overlay.querySelector(".ak-gen-state");
        if (label.textContent !== state) label.textContent = state;
      } else {
        overlay?.remove();
      }
      const button = card.querySelector(".ak-generate-one");
      if (button) button.disabled = Boolean(state) || card.classList.contains("is-designing");
    });
    root.querySelectorAll(".ak-look-chip[data-ak-look-key]").forEach(chip => {
      chip.classList.toggle("is-generating", Boolean(generationState(chip.dataset.akLookKey)));
    });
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
      const [styles, modRes, createMod] = await Promise.all([
        ensureStylesCatalog(),
        api("GET", "/api/models").catch(() => ({})),
        import("./create.js").catch(() => null),
      ]);
    let skipExisting = !failures && !selected.some(it => it.force);
    let styleId = kit.defaultStyleId || "";
    let savedImgModel = "";
    try { savedImgModel = localStorage.getItem(AK_BATCH_IMG_MODEL_KEY) || ""; } catch {}
    let modelRef = savedImgModel || modRes?.defaultModel || "";
    let resolution = "1k";
    let concurrency = running ? ui.batchGenJob.concurrency || 3 : 3;
    let includeExtraLooks = selected.some(it => it.allLooks);
    if (includeExtraLooks) skipExisting = true;

    const startBtn = el("button", { type: "button", class: "btn btn-sm btn-primary" }, "✨ 开始生成");

    const planned = () => allItems.filter(it => (includeExtraLooks || !it.extra) && (!skipExisting || !it.hasImg));
    const plannedLabel = el("div", { class: "muted" });
    const targetLabel = el("div", { class: "muted" });
    const syncSummary = () => {
      const targets = planned();
      const n = targets.length;
      const nLooks = targets.filter(it => it.kind === "character").length;
      targetLabel.textContent = `${failures ? "重试失败项" : "待生图资产"} ${n} 项 · ${targets.slice(0, 5).map(it => [it.item.name, it.lookLabel].filter(Boolean).join(" · ")).join("、")}${n > 5 ? "…" : ""}`;
      plannedLabel.textContent = `本次生成 ${n} 张，包含 ${nLooks} 套角色造型`;
      startBtn.disabled = n === 0;
      startBtn.textContent = n > 0 ? `✨ 开始生成 ${n} 张` : "没有待生成的图片";
    };

    const styleBtn = el("button", { type: "button", class: "ak-style-cover-btn is-compact" });
    const renderStyleBtn = () => {
      clear(styleBtn);
      const stObj = findStyleObj(styles, styleId);
      const thumb = stObj?.image ? resourceThumbUrl(stObj) : "";
      styleBtn.append(
        thumb ? el("img", { class: "ak-style-cover-thumb", src: thumb, alt: resourceName(stObj) }) : el("span", { class: "ak-style-cover-empty" }, "🎨"),
        el("span", { class: "ak-style-cover-name" }, stObj ? resourceName(stObj) : "默认画风")
      );
    };
    renderStyleBtn();
    styleBtn.addEventListener("click", () => openResourceDialog({
      kind: "style",
      createKind: "style",
      items: styles,
      current: styleId,
      title: "选择本次批量生图画风",
      onPick: (p) => { styleId = resourceId(p); renderStyleBtn(); },
    }));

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
    const extraChk = el("input", { type: "checkbox", checked: includeExtraLooks });
    extraChk.addEventListener("change", () => { includeExtraLooks = extraChk.checked; syncSummary(); });

    startBtn.addEventListener("click", async () => {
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
      startBtn.disabled = true;
      startBtn.textContent = "启动中…";
      try {
        const res = await api("POST", `/api/asset-kits/${encodeURIComponent(kit.id)}/batch-generate/start`, {
          items: itemsPayload,
          styleId,
          modelRef,
          resolution,
          concurrency,
          skipExisting,
          includeExtraLooks,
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
        paint();
        void pollBatchGenStatus();
        toast(`已提交 ${itemsPayload.length} 张，可继续选择其他资产`);
      } catch (e) {
        startBtn.disabled = false;
        syncSummary();
        toast(e?.message || "启动批量生图失败", { type: "error" });
      }
    });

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
          ambiguous ? null : el("div", null, "当前：" + source[field]),
          ambiguous ? null : el("div", null, "盘点建议：" + value),
          el("button", { type: "button", class: "btn btn-sm", onClick: () => resolve(false) }, ambiguous ? "保留独立资产" : "保留当前"),
          ambiguous ? null : el("button", { type: "button", class: "btn btn-sm", onClick: () => resolve(true) }, "采纳建议")
        ));
      }
    }
    const candidates = ui.activeKit[entityLists[kind]].filter(other => other.id !== item.id);
    if (candidates.length && (kind === "character" || item.suggestions?.ambiguous)) {
      const select = el("select", { class: "select select-sm", "aria-label": "合并到已有资产" },
        el("option", { value: "" }, "选择合并目标…"),
        ...candidates.map(x => el("option", { value: x.id }, x.name + " · " + (x.appearance || x.description || x.id).slice(0, 16))));
      panel.append(el("div", { class: "row" }, select, el("button", {
        type: "button", class: "btn btn-sm", onClick: async () => {
          const dest = candidates.find(x => x.id === select.value);
          if (!dest || !await confirmModal({ title: "合并资产", message: `将「${item.name}」合并到「${dest.name}」并保留章节关联，合并后无法撤销。`, confirmText: "合并" })) return;
          try {
            const result = await api("POST", `/api/asset-kits/${encodeURIComponent(ui.activeKitId)}/items/merge`, { kind, sourceId: item.id, targetId: dest.id });
            ui.activeKit = result.kit;
            ui.drawerItem = { kind, itemId: dest.id };
            paint();
          } catch (e) { toast(e.message, { type: "error" }); }
        },
      }, "合并")));
    }
    if (target.previousImages?.length) panel.append(el("button", {
      type: "button", class: "pc-link-btn", onClick: () => openMediaLightbox({ items: target.previousImages.map(path => ({ path, title: item.name })), index: target.previousImages.length - 1, title: "历史图片" }),
    }, `历史图片 (${target.previousImages.length})`));
    return panel;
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

  function voiceButton(kit, item) {
    return el("button", {
      type: "button", class: "btn btn-sm cs-launch", title: "设计和试听角色音色",
      onClick: async () => {
        if (!await autosave.flush()) return;
        designCharacterVoice(item, async fields => {
          await persistEdit(kit, "character", item, {
            kind: "character", character: { ...cloneData(item), ...fields },
          });
          if (!disposed && ui.activeKit?.id === kit.id) paint();
        });
      },
    }, item.voiceId ? "音色 ✓" : "音色");
  }

  function textCard(kind, item, target, check, open, key, img, pick) {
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
        kind === "character" ? voiceButton(kit, item) : null,
        el("button", { type: "button", class: "pc-link-btn", onClick: open }, "详情")),
      select, el("div", { class: "ak-text-media" }, edit),
      failed ? el("span", { class: "muted", title: failed }, "上次生成失败，可重试") : null,
      el("div", { class: "row ak-text-head" },
        el("span", { class: "muted" }, `${item.chapterKeys?.length || 0} 章`),
        params.designOneItem ? el("button", {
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
              const result = await params.designOneItem(kind, request);
              if (disposed) return;
              const value = result?.looks?.find(l => l.label === target.label)?.appearance || result?.[field];
              if (value?.trim()) {
                if (kind === "character" && result.voicePrompt && !item.voicePrompt && !item.voiceId) {
                  item.voicePrompt = result.voicePrompt;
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
    if (params.designOneItem) {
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
      toast("已删除");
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
      if (fail === 0) toast(`✓ 已删除 ${done} 项资产`);
      else toast(`已移入 ${done} 项，${fail} 项失败`, { type: "error" });
    } finally {
      ui.batchDeleting = false;
      paint();
    }
  }

  async function refreshKits(selectId = "") {
    const res = await api("GET", "/api/asset-kits").catch(() => ({ items: [] }));
    ui.kits = Array.isArray(res?.items) ? res.items : [];
    if (embedded && !ui.kits.some(k => k.id === params.kitId)) ui.kits.push({ id: params.kitId });
    if (selectId) ui.activeKitId = selectId;
    if (!ui.kits.some((k) => k.id === ui.activeKitId)) {
      ui.activeKitId = ui.kits[0]?.id || "kit_default";
    }
    await loadActiveKit();
  }

  function linkedNovelDirOf(kit) {
    if (!kit) return "";
    if (params.projectDir) return params.projectDir;
    if (kit.linkedNovelStudioDir) return kit.linkedNovelStudioDir;
    if (retNovelCtx?.projectDir) return retNovelCtx.projectDir;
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

  async function loadActiveKit() {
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
      const res = await api("GET", `/api/asset-kits/${encodeURIComponent(id)}`);
      if (disposed || id !== ui.activeKitId) return;
      ui.activeKit = res?.kit || null;
    } catch {
      ui.activeKit = null;
    }
    paint();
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
          toast(`✓ 已创建资产库「${name}」`);
        } catch (e) {
          toast(e?.message || "创建失败", { type: "error" });
          btn.disabled = false;
        }
      },
    }, "创建");
    const switchAIBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      style: { marginRight: "auto" },
      onClick: () => {
        const seed = [nameIn.value.trim(), sumIn.value.trim()].filter(Boolean).join("：");
        closeModal();
        if (typeof onSwitchAI === "function") onSwitchAI(seed);
        else openAssetArchitect({ targetKit: null, styles, ctx, initialPrompt: seed, onCommitted: (id) => void refreshKits(id), onSwitchManual: () => void openNewKitModal() });
      },
    }, "✨ 切换到 AI 构建工坊");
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
          toast(`✓ 默认画风已切换为「${stObj ? resourceName(stObj) : sid}」`);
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
        toast("已删除资产库");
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

  async function generateAssetSheet({ kind, id = "", name = "", roleTag = "", baseFeatures = "", lookId = "", lookLabel = "", baseRefPath = "", deriveMode = "", inscription = "", description = "", styleId = "", layout = "", ratio = "" }) {
    const kit = ui.activeKit;
    const effMode = deriveMode || (baseRefPath ? "lock_face" : "independent");
    const res = await api("POST", "/api/canvas/novel/asset-image", {
      kind,
      id,
      name,
      roleTag,
      baseFeatures,
      lookId,
      lookLabel,
      baseRefPath: effMode === "independent" ? "" : baseRefPath,
      lockBaseRef: effMode !== "independent" && Boolean(baseRefPath),
      deriveMode: effMode,
      inscription,
      description,
      eraSpec: kit?.eraSpec || "",
      worldSummary: kit?.summary || "",
      style: styleId || kit?.defaultStyleId || "",
      layout,
      ratio,
      wait: true,
    });
    return res?.path || res?.image?.path || "";
  }

  async function openCreateItemModal(defaultKind, { onSwitchAI = null } = {}) {
    const kit = ui.activeKit;
    if (!kit) return;
    const styles = await ensureStylesCatalog();
    let kind = defaultKind && defaultKind !== "all" ? defaultKind : "character";
    let sourceMode = kind === "ref" ? "works" : "generate"; // generate | works | upload
    let viewKey = kind === "character" ? "three_view" : (kind === "prop" ? "square" : "wide");
    let pickedStyleId = kit.defaultStyleId || "";
    let pickedImagePath = "";
    let uploadedDataUrl = "";

    const kindSel = el("select", { class: "select" },
      el("option", { value: "character", selected: kind === "character" }, "👤 角色（支持多造型/多画风）"),
      el("option", { value: "prop", selected: kind === "prop" }, "🗡️ 道具"),
      el("option", { value: "scene", selected: kind === "scene" }, "🏞️ 场景"),
      el("option", { value: "ref", selected: kind === "ref" }, "🖼️ 零散参考图 / Logo"),
      el("option", { value: "prompt", selected: kind === "prompt" }, "📝 提示词片段（纯文本）")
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
      placeholder: "选择生成画风（默认沿用本库画风）",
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

    const previewImg = el("img", {
      class: "hidden",
      alt: "图片预览",
      title: "点击放大预览",
      style: { maxHeight: "150px", width: "100%", borderRadius: "8px", objectFit: "contain", background: "var(--card)", cursor: "zoom-in" },
      onClick: () => {
        const src = pickedImagePath || uploadedDataUrl;
        if (src) openMediaLightbox({ items: [{ path: src, title: nameIn.value.trim() || "图片预览" }], title: nameIn.value.trim() || "图片预览" });
      },
    });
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
      if (runAI && sourceMode === "generate" && kind !== "prompt" && kind !== "ref") {
        const opts = kind === "character" ? CHAR_VIEW_OPTIONS : (kind === "prop" ? PROP_VIEW_OPTIONS : SCENE_VIEW_OPTIONS);
        const vOpt = opts.find((o) => o.key === viewKey) || opts[0];
        const fullDesc = vOpt?.hint && ds && !ds.includes(vOpt.hint) ? `${ds}；${vOpt.hint}` : (ds || nm);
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
        });
        if (!finalImagePath) throw new Error("未获取到生成的图片路径，请稍后重试");
      }

      const payload = { kind, dataUrl: uploadedDataUrl, imagePath: finalImagePath, styleId: pickedStyleId || "" };
      if (kind === "character") payload.character = { name: nm || "未命名角色", roleTag: roleIn.value.trim(), appearance: ds };
      else if (kind === "prop") payload.prop = { name: nm || "未命名道具", description: ds, inscription: inscIn.value.trim(), styleId: pickedStyleId || "" };
      else if (kind === "scene") payload.scene = { name: nm || "未命名场景", description: ds };
      else if (kind === "ref") payload.ref = { name: nm || "未命名参考图", note: ds, category: "other" };
      else if (kind === "prompt") payload.prompt = { title: nm || ds.slice(0, 20), category: catSel.value, content: ds };

      const res = await api("POST", `/api/asset-kits/${encodeURIComponent(kit.id)}/items`, payload);
      ui.activeKit = res?.kit || ui.activeKit;
      if (res?.itemId) ui.drawerItem = { kind, itemId: res.itemId };
      closeModal();
      await refreshKits(kit.id);
      toast(runAI ? "✓ 已生成定妆图并存入资产库" : "✓ 已添加到资产库");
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
            styleId: pickedStyleId,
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
        try { await persistItem({ runAI: doAI }); } catch (e) { toast(e?.message || "操作失败", { type: "error" }); primaryBtn.disabled = false; textOnlyBtn.disabled = false; syncFooter(); }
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

    const backToAIBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      title: "切回对话式 AI 资产构建工坊，保留当前已填文字",
      onClick: () => {
        const seed = [nameIn.value.trim(), descIn.value.trim()].filter(Boolean).join("：");
        closeModal();
        if (typeof onSwitchAI === "function") onSwitchAI(seed);
        else openAssetArchitect({
          targetKit: kit.isDefaultInbox ? null : kit,
          styles,
          ctx,
          initialPrompt: seed,
          onCommitted: (id) => void refreshKits(id),
          onSwitchManual: () => void openCreateItemModal(defaultKind),
        });
      },
    }, "✨ 切回 AI 工坊");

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
          toast(modeSel.value === "move" ? `✓ 已移动「${itemName}」` : `✓ 已复制「${itemName}」`);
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

  function similarLook(looks, index) {
    const pairs = text => {
      const str = (text || "").replace(/[\s\p{P}]/gu, "");
      return new Set(Array.from(str, (_, i) => str.slice(i, i + 2)));
    };
    const target = pairs(looks[index].appearance);
    if (!target.size) return;
    return looks.slice(0, index).find(l => {
      const other = pairs(l.appearance);
      const shared = [...target].filter(v => other.has(v)).length;
      return 2 * shared >= 0.88 * (target.size + other.size);
    });
  }

  async function reviewLooks(kit, item, button, dirty) {
    const snapshot = JSON.stringify(item);
    const current = () => !disposed && ui.activeKitId === kit.id && ui.drawerItem?.itemId === item.id &&
      !dirty() && ![...drafts.keys()].some(k => k.startsWith(`${kit.id}:character:${item.id}:`)) &&
      JSON.stringify(findEntity(ui.activeKit, "character", item.id)) === snapshot;
    if (!current()) return toast("角色编辑尚未同步，请稍后重试");
    button.disabled = true;
    button.textContent = "正在对照原文与各套造型…";
    try {
      const result = await api("POST", "/api/novel-studio/assets/scan/design-one", {
        kitId: kit.id, id: item.id, kind: "character", dir: linkedNovelDirOf(kit), optimizeLooks: true,
      });
      if (!current()) return toast("角色或编辑内容已变化，请重新优化");
      const updated = cloneData(item);
      const selected = new Map();
      const apply = el("button", { type: "button", class: "btn btn-primary", disabled: true, onClick: async () => {
        if (!current()) { closeModal(); return toast("角色已变化，请重新优化"); }
        apply.disabled = true;
        for (const look of updated.looks) {
          look.appearance = selected.get(look.id) ?? item.looks.find(l => l.id === look.id).appearance;
        }
        updated.appearance = (updated.looks.find(l => l.id === updated.activeLookId) || updated.looks[0]).appearance;
        if (await updateAsset("character", updated, "已更新所选描述，原图已保留")) closeModal();
        apply.disabled = false;
      } }, "采纳所选");
      const rows = item.looks.map((look, index) => {
        const p = result.looks.find(v => v.id === look.id);
        const reuse = item.looks.find(v => v.id === p.reuseId);
        const changed = !reuse && p.appearance.trim() !== (look.appearance || "").trim();
        const check = changed ? el("input", { type: "checkbox", onChange: e => {
          if (e.target.checked) selected.set(look.id, p.appearance.trim());
          else selected.delete(look.id);
          apply.disabled = !selected.size;
          apply.textContent = `采纳所选（${selected.size}）`;
        } }) : null;
        return el("section", { style: { padding: "12px 0", borderTop: "1px solid var(--line)" } },
          el("label", { class: "row" }, check, el("strong", null, look.label || `造型 ${index + 1}`),
            changed ? "可采纳" : reuse ? `建议复用「${reuse.label}」` : "保留原设定"),
          el("p", { class: "muted" }, p.reason || ""),
          el("div", { style: { display: "grid", gap: "12px", gridTemplateColumns: "repeat(auto-fit,minmax(min(100%,190px),1fr))", lineHeight: "1.65" } },
            el("div", { class: "muted" }, "原设定 · " + (look.appearance || "暂无")),
            changed ? el("div", null, "建议 · " + p.appearance) : null));
      });
      showModal(item.name + " · 造型对照", el("div", null,
        el("p", null, "只修改勾选的描述。原图保留并标记待更新，不自动生图或合并造型。"), ...rows),
        [el("button", { class: "btn", onClick: closeModal }, "取消"), apply]);
    } catch (e) { toast(e?.message || "优化失败"); }
    finally { button.disabled = false; button.textContent = "优化全部造型"; }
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
      el("strong", null, kind === "prompt" ? (item.title || "提示词") : (item.name || "资产详情")),
      el("button", { type: "button", class: "btn btn-sm", onClick: () => { ui.drawerItem = null; paint(); } }, "✕")
    );

    if (kind === "character") head.insertBefore(voiceButton(kit, item), head.lastElementChild);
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
      const mainImg = activeLook.refSpecs?.[0]?.path || activeLook.refSpecs?.[0]?.localPath || "";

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
      const imgBox = mainImg
        ? el("div", { class: "ak-drawer-hero", title: "点击放大预览", onClick: openCharLightbox },
            el("img", { src: localImg(mainImg), alt: item.name }),
            el("button", { type: "button", class: "ak-card-zoom is-always", title: "放大预览原图", onClick: (e) => { e.stopPropagation(); openCharLightbox(); } }, previewInkIcon("zoom"))
          )
        : el("div", { class: "ak-drawer-hero is-empty" }, "暂无定妆图（点击下方生成或上传）");

      const filmstrip = el("div", { class: "ak-filmstrip" },
        ...looks.map((lk, li) => {
          const t = lk.refSpecs?.[0]?.path || lk.refSpecs?.[0]?.localPath || "";
          const lkSt = findStyleObj(ui.stylesCatalog, lk.styleId);
          const lkKey = `character:${item.id}:${lk.id}`;
          const isLkGen = Boolean(generationState(lkKey));
          const dmObj = li > 0 || lk.sourceLookId ? LOOK_DERIVE_MODES.find((x) => x.key === resolveLookDeriveMode(lk, li === 0)) : null;
          return el("button", {
            type: "button",
            "data-ak-look-key": lkKey,
            class: "ak-look-chip" + (lk.id === activeLookId ? " is-active" : "") + (isLkGen ? " is-generating" : ""),
            title: dmObj ? `${lk.label}（${dmObj.label}）` : lk.label,
            onClick: () => { ui.drawerItem.lookId = lk.id; chosenLooks.set(item.id, lk.id); paint(); },
          },
            t ? el("img", { src: localImg(t), alt: lk.label }) : el("span", { class: "ak-look-dot" }),
            el("span", null, isLkGen ? `${lk.label} · 绘制中` : lk.label),
            dmObj ? el("span", { class: "muted", style: { fontSize: "10px" } }, dmObj.short) : null,
            lkSt?.image ? el("img", { class: "ak-look-style-mini", src: resourceThumbUrl(lkSt), alt: resourceName(lkSt), title: resourceName(lkSt) }) : null
          );
        }),
        el("button", {
          type: "button",
          class: "ak-look-chip is-add",
          title: "输入一句换装/风格提示，由 AI 自动生成新造型描述",
          onClick: () => {
            const hintIn = el("input", { class: "input", placeholder: "如：冬季驼色大衣、职场西装、Q版表情包…" });
            const quickHints = ["冬季大衣", "职场通勤", "古风汉服", "Q版表情包", "睡衣居家", "运动休闲"];
            const genLookBtn = el("button", {
              type: "button",
              class: "btn btn-primary",
              onClick: async () => {
                const hint = hintIn.value.trim();
                if (!hint) { toast("请输入或点选一个造型方向"); return; }
                genLookBtn.disabled = true;
                genLookBtn.textContent = "⏳ AI 设计中…";
                try {
                  const res = await api("POST", "/api/asset-kits/ai-assist", {
                    action: "derive_look",
                    name: item.name,
                    baseFeatures: item.baseFeatures || "",
                    description: activeLook.appearance || item.appearance || "",
                    eraSpec: kit.eraSpec || "",
                    hint,
                  });
                  const updated = cloneData(item);
                  const newId = `look_${Date.now()}`;
                  const recStyle = res?.recommendedStyles?.[0]?.id || kit.defaultStyleId || "";
                  updated.looks = [...looks, {
                    id: newId,
                    label: res?.label || hint.slice(0, 8),
                    styleId: recStyle,
                    appearance: res?.description || activeLook.appearance || "",
                    lockBaseRef: true,
                    refSpecs: [],
                  }];
                  updated.activeLookId = newId;
                  const saved = await api("POST", `/api/asset-kits/${encodeURIComponent(kit.id)}/items`, { kind: "character", character: updated });
                  ui.activeKit = saved?.kit || ui.activeKit;
                  ui.drawerItem.lookId = newId;
                  closeModal();
                  paint();
                  toast(`✓ 已派生造型「${res?.label || hint}」，可点「AI 生成三视图」出图`);
                } catch (e) {
                  toast(e?.message || "派生造型失败", { type: "error" });
                  genLookBtn.disabled = false;
                  genLookBtn.textContent = "✨ 生成造型设定";
                }
              },
            }, "✨ 生成造型设定");
            showModal(`AI 派生新造型 · ${item.name}`, el("div", { class: "col", style: { gap: "10px" } },
              el("div", { class: "ak-view-pills" }, ...quickHints.map((h) => el("button", { type: "button", class: "ak-view-pill", onClick: () => { hintIn.value = h; } }, h))),
              hintIn,
              el("span", { class: "muted", style: { fontSize: "11.5px" } }, "默认自动锁定首套主定妆图五官，保持角色一致。")
            ), [el("button", { type: "button", class: "btn", onClick: () => closeModal() }, "取消"), genLookBtn]);
          },
        }, "✨ AI 派生造型"),
        el("button", {
          type: "button",
          class: "ak-look-chip is-add",
          onClick: async () => {
            const lbl = `造型 ${looks.length + 1}`;
            const updated = cloneData(item);
            updated.looks = [...looks, { id: `look_${Date.now()}`, label: lbl, styleId: kit.defaultStyleId || "", appearance: activeLook.appearance || "", lockBaseRef: true, refSpecs: [] }];
            const res = await api("POST", `/api/asset-kits/${encodeURIComponent(kit.id)}/items`, { kind: "character", character: updated });
            if (res?.kit) ui.activeKit = { ...ui.activeKit, ...res.kit };
            ui.drawerItem.lookId = updated.looks[updated.looks.length - 1].id;
            paint();
          },
        }, "＋ 新增造型")
      );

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
        toast("✓ 已上传造型定妆图");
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

      const activeLookIdx = looks.findIndex((l) => l.id === activeLook.id);
      let lookDeriveMode = resolveLookDeriveMode(activeLook, activeLookIdx === 0);
      let lookSourceId = activeLook.sourceLookId || (activeLookIdx > 0 ? looks[0].id : "");
      if (lookSourceId === activeLook.id) lookSourceId = "";

      const missingLooksCnt = looks.filter(lk => lk.needsUpdate || !(lk.refSpecs?.[0]?.path || lk.refSpecs?.[0]?.localPath)).length;
      const openLookSelection = () => {
        const checks = looks.map(lk => el("label", { class: "row ak-look-pick-row", style: { gap: "10px", alignItems: "center" } },
          el("input", { type: "checkbox", checked: Boolean(lk.needsUpdate || !(lk.refSpecs?.[0]?.path || lk.refSpecs?.[0]?.localPath)), "data-look-id": lk.id }),
          el("span", { class: "col ak-look-pick-copy", style: { gap: "2px" } }, el("strong", null, lk.label || "默认常态"), el("small", { class: "ak-look-pick-status" }, lk.needsUpdate ? "待更新" : (lk.refSpecs?.[0]?.path || lk.refSpecs?.[0]?.localPath) ? "已有图片" : "缺少图片"))
        ));
        const list = el("div", { class: "col ak-look-pick-list", style: { gap: 0, maxHeight: "45vh", overflow: "auto" } }, ...checks);
        const pick = () => [...list.querySelectorAll("input[data-look-id]:checked")].map(x => x.dataset.lookId);
        showModal("选择要重绘的造型", el("div", { class: "col ak-look-select-modal", style: { gap: "12px", minWidth: "340px" } },
          el("p", { class: "muted", style: { margin: 0 } }, "只会重绘勾选的造型，未勾选的图片保持不变。"),
          el("div", { class: "row", style: { gap: "6px" } },
            el("button", { type: "button", class: "btn btn-sm", onClick: () => list.querySelectorAll("input").forEach(x => x.checked = true) }, "全选"),
            el("button", { type: "button", class: "btn btn-sm", onClick: () => list.querySelectorAll("input").forEach(x => x.checked = false) }, "清空")
          ), list), [el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"), el("button", { type: "button", class: "btn btn-primary", onClick: () => { const ids = pick(); if (!ids.length) return toast("请至少选择一套造型", { type: "warn" }); closeModal(); void openBatchGenerateModal(kit, [{ kind, item, hasImg: Boolean(mainImg), allLooks: true, lookIds: ids, force: true }]); } }, "开始重绘")]);
      };
      const isKitBatchRunning = looks.some(l => Boolean(generationState(generationKey(kind, item, l.id))));
      const batchLooksBtn = looks.length > 1 ? el("button", {
        type: "button",
        class: "btn btn-sm",
        disabled: isKitBatchRunning,
        title: "选择要重新生成的角色造型",
        onClick: openLookSelection,
      }, isKitBatchRunning ? "批量绘图中…" : "选择造型重绘") : null;

      const genBtn = el("button", {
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
      }, "✨ AI 生成三视图");

      const pickWorkBtn = el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => openReferencePickerModal({
          initialTab: "works",
          maxCount: 1,
          requireSelection: true,
          quickConfirmOnDblClick: true,
          title: `为「${item.name}」从作品库选图`,
          onConfirm: (refs) => { if (refs?.[0]) void applyLookImage(refs[0], "✓ 已更新造型定妆图"); },
        }),
      }, "🎨 作品选图");

      const nameIn = el("input", { class: "input", value: item.name || "" });
      const roleIn = el("input", { class: "input", value: item.roleTag || "", placeholder: "如：女主 / 男主 / 配角" });
      const lookLabelIn = el("input", { class: "input", value: activeLook.label || "", placeholder: "当前造型名称" });
      const periodTagIn = el("input", { class: "input", value: activeLook.periodTag || "", placeholder: "如：朝堂常服、寝宫夜寝、出行仪仗、战场披挂" });
      let lookStyleId = activeLook.styleId || "";
      const defaultKitStyleObj = findStyleObj(ui.stylesCatalog, kit.defaultStyleId);
      const lookStyleBtn = createStyleCoverButton({
        styles: ui.stylesCatalog,
        value: lookStyleId,
        placeholder: defaultKitStyleObj ? `沿用默认：${resourceName(defaultKitStyleObj)}` : "沿用库默认画风",
        compact: false,
        block: true,
        empty: "沿用库默认画风",
        onChange: (v) => { lookStyleId = v; auto.schedule(); },
      });
      const appIn = el("textarea", { class: "textarea", rows: "4" });
      linkEditors(appIn, kind, item, activeLook.id);
      appIn.value = activeLook.appearance || item.appearance || "";

      const baseIn = el("textarea", { class: "textarea", rows: "2", placeholder: "跨造型恒定骨相五官与辨识印记" });
      baseIn.value = item.baseFeatures || "";
      const aliasIn = el("input", { class: "input", value: (item.aliases || []).join("、"), placeholder: "别名，用顿号或逗号分隔" });
      const voicePromptIn = el("input", { class: "input", value: item.voicePrompt || "", placeholder: "配音音色人设描述（漫剧用）" });
      const voiceIdIn = el("input", { class: "input", value: item.voiceId || "", placeholder: "Speaker ID（选填）" });

      const otherLooks = looks.filter((l) => l.id !== activeLook.id);
      let deriveRow = null;
      if (otherLooks.length > 0) {
        const dmSel = el("select", { class: "select select-sm", style: { fontSize: "11.5px" } },
          ...LOOK_DERIVE_MODES.map((m) => el("option", { value: m.key, selected: lookDeriveMode === m.key }, m.label))
        );
        const srcSel = el("select", { class: "select select-sm", style: { fontSize: "11.5px" }, disabled: lookDeriveMode === "independent" },
          el("option", { value: "", selected: !lookSourceId }, "无参考母版"),
          ...otherLooks.map((ol) => el("option", { value: ol.id, selected: lookSourceId === ol.id }, `${ol.label || ol.id}${ol.refSpecs?.[0]?.path ? " ✓" : " (待出图)"}`))
        );
        dmSel.addEventListener("change", () => {
          lookDeriveMode = dmSel.value;
          srcSel.disabled = lookDeriveMode === "independent";
          if (lookDeriveMode !== "independent" && !lookSourceId && otherLooks[0]) {
            lookSourceId = otherLooks[0].id;
            srcSel.value = lookSourceId;
          }
        });
        srcSel.addEventListener("change", () => { lookSourceId = srcSel.value; });
        deriveRow = el("div", { class: "ak-derive-row" },
          el("label", { class: "col", style: { gap: "3px" } },
            el("span", { class: "muted", style: { fontSize: "11px" } }, "派生策略（与母版的关系）"),
            dmSel
          ),
          el("label", { class: "col", style: { gap: "3px" } },
            el("span", { class: "muted", style: { fontSize: "11px" } }, "参考母版造型"),
            srcSel
          )
        );
      }

      body.append(...[
        imgBox,
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
          genBtn,
          batchLooksBtn,
          pickWorkBtn,
          el("button", { type: "button", class: "btn btn-sm", title: "从本地电脑上传图片", onClick: () => uploadIn.click() }, "📤 上传"),
          uploadIn
        ),
        filmstrip,
        looks.length > 1 ? el("div", { class: "row", style: { flexWrap: "wrap" } },
          el("button", { type: "button", class: "btn btn-sm", onClick: e => reviewLooks(kit, item, e.currentTarget, autosave.busy) }, "优化全部造型"),
          el("span", { class: "muted" }, looks.some((_, i) => similarLook(looks, i)) ? "有相近描述，可对照后复用" : "按原文对照，先预览再采纳")) : null,
        deriveRow,
        el("label", { class: "col", style: { gap: "3px" } }, el("span", { class: "muted", style: { fontSize: "11.5px" } }, "角色名称"), nameIn),
        el("label", { class: "col", style: { gap: "3px" } }, el("span", { class: "muted", style: { fontSize: "11.5px" } }, "角色标签"), roleIn),
        el("label", { class: "col", style: { gap: "3px" } }, el("span", { class: "muted", style: { fontSize: "11.5px" } }, "当前造型名称"), lookLabelIn),
        el("label", { class: "col", style: { gap: "3px" } }, el("span", { class: "muted", style: { fontSize: "11.5px" } }, "出场场合 / 身份语境"), periodTagIn),
        el("label", { class: "col", style: { gap: "3px" } }, el("span", { class: "muted", style: { fontSize: "11.5px" } }, "当前造型画风"), lookStyleBtn),
        el("div", { class: "col", style: { gap: "3px" } },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
            el("span", { class: "muted", style: { fontSize: "11.5px" } }, "外貌与穿搭描述（自包含）"),
            el("button", {
              type: "button",
              class: "pc-link-btn",
              style: { fontSize: "11.5px" },
              onClick: async (e) => {
                const b = e.currentTarget;
                b.disabled = true; b.textContent = "⏳ 润色中…";
                try {
                  const res = await api("POST", "/api/asset-kits/ai-assist", { action: "polish", kind: "character", name: nameIn.value.trim(), description: appIn.value.trim(), eraSpec: kit.eraSpec || "" });
                  if (res?.description) { appIn.value = res.description; appIn.dispatchEvent(new Event("input", { bubbles: true })); toast("✓ 已润色为自包含定妆锚点"); }
                } catch (err) { toast(err?.message || "润色失败"); } finally { b.disabled = false; b.textContent = "✨ AI 润色"; }
              },
            }, "✨ AI 润色")
          ),
          appIn
        ),
        el("details", { class: "ak-adv-details" },
          el("summary", null, "高级设定（骨相 / 别名 / 配音音色）"),
          el("div", { class: "col", style: { gap: "6px", marginTop: "6px" } },
            baseIn, aliasIn, voicePromptIn, voiceIdIn
          )
        )
      ].filter(Boolean));

      saveAsLook = () => {
        const name = el("input", { class: "input", value: lookLabelIn.value + " · 新造型", "aria-label": "新造型名称" });
        const keys = [...ui.chapterFilterKeys];
        const submit = el("button", { type: "button", class: "btn btn-primary", onClick: async () => {
          if (!name.value.trim() || looks.some(l => l.label === name.value.trim())) return toast("请填写不同的造型名称");
          const copy = cloneData(item);
          const id = "look_" + Date.now();
          copy.looks.forEach(l => { l.preferredChapters = (l.preferredChapters || []).filter(k => !keys.includes(k)); });
          copy.looks.push({ id, label: name.value.trim(), appearance: appIn.value.trim(), styleId: lookStyleId,
            chapterKeys: keys, preferredChapters: keys, sourceLookId: activeLook.id, deriveMode: "lock_face", lockBaseRef: true, pending: true });
          copy.chapterKeys = [...new Set([...(copy.chapterKeys || []), ...keys])];
          submit.disabled = true;
          if (await updateAsset(kind, copy)) {
            closeModal();
            chosenLooks.set(item.id, id);
            ui.drawerItem = { kind, itemId, lookId: id };
            paint();
          }
          submit.disabled = false;
        } }, "另存");
        showModal("另存为新造型", el("div", { class: "col" }, name, el("p", null,
          keys.length ? "优先用于：" + ui.chapterFilterTitles.join("、") : "未筛选章节，新造型暂不指定章节。")), [
          el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"), submit]);
      };
      onSave = async () => {
        const updated = cloneData(item);
        updated.name = nameIn.value.trim() || "未命名角色";
        updated.roleTag = roleIn.value.trim();
        updated.baseFeatures = baseIn.value.trim();
        updated.aliases = aliasIn.value.split(/[、,，\s]+/).map((s) => s.trim()).filter(Boolean);
        updated.voicePrompt = voicePromptIn.value.trim();
        updated.voiceId = voiceIdIn.value.trim();
        const ls = Array.isArray(updated.looks) && updated.looks.length ? updated.looks : cloneData(looks);
        const target = ls.find((l) => l.id === activeLookId) || ls[0];
        target.label = lookLabelIn.value.trim() || "默认常态";
        target.periodTag = periodTagIn.value.trim();
        target.styleId = lookStyleId;
        target.appearance = appIn.value.trim();
        target.deriveMode = lookDeriveMode;
        target.sourceLookId = lookDeriveMode === "independent" ? "" : lookSourceId;
        target.lockBaseRef = lookDeriveMode !== "independent" && Boolean(target.sourceLookId);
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
      body.append(
        img ? el("div", { class: "ak-drawer-hero", title: "点击放大预览", onClick: openOtherLightbox },
          el("img", { src: localImg(img), alt: item.name }),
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
                  if (res?.description) { descIn.value = res.description; descIn.dispatchEvent(new Event("input", { bubbles: true })); toast("✓ 已润色为自包含设定描述"); }
                } catch (err) { toast(err?.message || "润色失败"); } finally { b.disabled = false; b.textContent = "✨ AI 润色"; }
              },
            }, "✨ AI 润色") : null
          ),
          descIn
        ),
        inscIn ? el("label", { class: "col", style: { gap: "3px" } }, el("span", { class: "muted", style: { fontSize: "11.5px" } }, "铭文/题字"), inscIn) : null
      );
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
    const foot = el("div", { class: "ak-drawer-foot" },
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
    if (galleries?.active) {
      if (!root.contains(galleries.page)) root.replaceChildren(el("div", { class: "ak-shell" }, galleries.rail(), galleries.page));
      return;
    }
    designViews.clear();
    const editor = root.contains(document.activeElement) && document.activeElement.matches(".ak-text-media textarea")
      ? document.activeElement : null;
    const editingKey = editor?.closest("[data-ak-target]")?.dataset.akTarget;
    const scroll = (articlePage || root.querySelector(".ak-content"))?.scrollTop || 0;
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

    const leftRail = galleries?.rail(el("div", { class: "ak-personal" },
      el("div", { class: "row", style: { gap: "6px" } },
        el("button", {
          type: "button",
          class: "btn btn-primary btn-sm",
          style: { flex: "1" },
          onClick: () => void ensureStylesCatalog().then((styles) => openAssetArchitect({
            targetKit: null,
            styles,
            ctx,
            onCommitted: (id) => { ui.drawerItem = null; void refreshKits(id); },
            onSwitchManual: () => void openNewKitModal(),
          })),
        }, "＋ AI 新建库"),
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
          el("input", { class: "input", type: "search", value: ui.kitQuery, placeholder: "搜索我的资产库…", "aria-label": "搜索我的资产库", onInput: e => { if (e.isComposing) return; const pos = e.target.selectionStart; ui.kitQuery = e.target.value; paint(); const next = root.querySelector(".ak-all-assets-search input"); next?.focus({ preventScroll: true }); next?.setSelectionRange(pos, pos); }, onCompositionend: e => { const pos = e.target.selectionStart; ui.kitQuery = e.target.value; paint(); const next = root.querySelector(".ak-all-assets-search input"); next?.focus({ preventScroll: true }); next?.setSelectionRange(pos, pos); }, onKeydown: e => { if (e.key === "Enter") e.preventDefault(); } }),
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
          kit.coverImage ? el("img", {
            class: "ak-hero-cover",
            src: localImg(kit.coverImage),
            alt: kit.name,
            title: "点击放大预览",
            style: { cursor: "zoom-in" },
            onClick: () => openMediaLightbox({ items: [{ path: kit.coverImage, title: kit.name }], title: kit.name }),
          }) : el("div", { class: "ak-hero-cover is-empty" }, kit.isDefaultInbox ? "收" : Array.from(kit.name || "库")[0]),
          el("div", { class: "col", style: { gap: "4px", minWidth: 0 } },
            el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
              el("h2", { style: { margin: 0, fontSize: "18px" } }, kit.name),
              kit.linkedNovelStudioDir ? el("button", {
                type: "button",
                class: "ak-badge",
                style: { cursor: "pointer", border: "1px solid var(--line)" },
                title: `打开小说工坊中的《${kit.linkedNovelStudioTitle || kit.linkedNovelStudioDir}》`,
                onClick: () => ctx?.go?.("article", { mode: "novel", novelProjectDir: kit.linkedNovelStudioDir, novelTab: "overview" }),
              }, `小说 · ${kit.linkedNovelStudioTitle || "查看项目"} →`) : (kit.linkedArticleIndexPath ? el("button", {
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
              if (e.key === "Escape") {
                e.stopPropagation();
                e.currentTarget.open = false;
                e.currentTarget.querySelector("summary").focus();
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
                  toast("✓ 已复制整套资产库");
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
                    toast("✓ 已导出 .handraw-kit.zip");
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
      const tabBar = el("div", { class: "tabs ak-tabs" },
        ...KIND_TABS.map((t) => el("button", {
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
                    onClick: (e) => { e.stopPropagation(); void copyText(pm.content); toast("✓ 已复制提示词"); },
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
          if (statusFilter !== "all" && !status.includes(statusFilter)) return;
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
              img ? el("img", { src: localImg(img), alt: title, onError: e => {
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
              }, previewInkIcon("zoom")) : null,
              el("button", {
                type: "button",
                class: "ak-card-del",
                title: ui.chapterFilterKeys.length ? "从所选章节移除" : "删除",
                "aria-label": `删除 ${title}`,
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
              el("span", { class: "muted", style: { fontSize: "11.5px" } }, sub)
            )
          ));
        };

        if (ui.tab === "all" || ui.tab === "character") {
          visCharsAll.filter((c) => matchText(c.name, c.roleTag, c.appearance, ...(c.looks || []).map(l => [l.label, l.appearance].join(" ")), (c.aliases || []).join(" "))).forEach((ch) => {
            const lookCnt = Array.isArray(ch.looks) ? ch.looks.length : 1;
            const voice = (ch.voiceId || ch.voicePrompt) ? " 🎙️" : "";
            pushCard("character", ch, getCharacterThumb(ch), `${ch.name}${voice}`, ch.roleTag || "角色", lookCnt > 1 ? `${lookCnt} 套造型` : "角色");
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
          const launchAI = (prompt = "") => void ensureStylesCatalog().then((styles) => openAssetArchitect({
            targetKit: kit.isDefaultInbox ? null : kit,
            styles,
            ctx,
            initialPrompt: prompt || inlineIn.value.trim(),
            onCommitted: (id) => void refreshKits(id),
            onSwitchManual: () => void openCreateItemModal(ui.tab),
          }));
          inlineIn.addEventListener("keydown", (e) => { if (e.key === "Enter" && !e.isComposing) launchAI(); });
          grid.appendChild(el("div", { class: "ak-empty-ai" },
            el("h3", { style: { margin: "0 0 6px" } }, "✨ 用一句话，让 AI 帮你构建整套资产"),
            el("p", { class: "muted", style: { margin: "0 0 14px", fontSize: "13px" } }, "无需逐个填表——说出想法或点选下方模板，AI 自动生成人设、角色三视图、场景、道具与画风推荐。"),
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
      const hasLinkedNovel = Boolean(linkedNovelDirOf(kit));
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
              type: "button", class: "tab" + (mode === id ? " active" : ""), "aria-pressed": String(mode === id),
              onClick: () => switchMode(id),
            }, label)))
      );
      const toolbar = el("div", { class: "ak-toolbar" },
        el("div", { class: "ak-filters" },
          itemSearch,
          el("select", { class: "select select-sm", "aria-label": "资产状态", onChange: e => { statusFilter = e.target.value; paint(); } },
            ...["all", "待确认", "待更新", "待核对"].map(value => el("option", { value, selected: value === statusFilter }, value === "all" ? "全部状态" : value))),
          embedded && params.currentChapterKey ? el("button", { type: "button", class: "btn btn-sm", onClick: () => void applyKitChapterFilter(kit, [params.currentChapterKey]) }, "本章") : null,
          el("button", { type: "button", class: "btn btn-sm" + (showExtras ? " btn-primary" : ""), "aria-pressed": String(showExtras), title: showExtras ? "隐藏龙套资产" : "显示龙套资产", onClick: () => { showExtras = !showExtras; ui.selectedKeys.clear(); paint(); } }, showExtras ? "隐藏龙套" : "显示龙套"),
          hasLinkedNovel ? el("button", {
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
          actions.append(
            el("button", {
              type: "button", class: "btn btn-sm", disabled: ui.batchDeleting,
              title: "取消选择 (Esc)", onClick: () => setSelection([]),
            }, "取消选择"),
            el("button", {
              type: "button", class: "btn btn-sm btn-danger", disabled: ui.batchDeleting,
              onClick: () => ui.chapterFilterKeys.length ? void detachChapters(selected) : void batchDeleteSelected(kit),
            }, ui.batchDeleting ? "删除中…" : `${ui.chapterFilterKeys.length ? "从所选章节移除" : "删除"} (${count})`)
          );
          if (selected.length) actions.appendChild(el("button", {
            type: "button", class: "btn btn-sm btn-primary",
            disabled: ui.batchDeleting,
            title: "仅为选中的角色、道具和场景生图",
            onClick: () => void openBatchGenerateModal(kit, selected),
          }, `批量生图 (${selected.length})`)),
            selected.some(it => it.kind === "character" && it.item.looks?.length > 1) ? el("button", {
              type: "button", class: "btn btn-sm",
              disabled: ui.batchDeleting,
              title: "重新生成所选角色的全部造型，包含已有图片的造型",
              onClick: () => void openBatchGenerateModal(kit, selected.map(it => it.kind === "character" ? { ...it, allLooks: true, force: true } : it)),
            }, "重生成全部造型") : null;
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
          actions.append(
              el("button", {
                type: "button",
                class: "btn btn-primary btn-sm",
                onClick: () => void ensureStylesCatalog().then((styles) => openAssetArchitect({
                  targetKit: kit.isDefaultInbox ? null : kit,
                  styles,
                  ctx,
                  onCommitted: (id) => void refreshKits(id),
                  onSwitchManual: () => void openCreateItemModal(ui.tab),
                })),
              }, "AI 构建资产"),
              el("button", { type: "button", class: "btn btn-sm", title: "手动表单 / 直接上传 Logo 或精确粘贴提示词", onClick: () => void openCreateItemModal(ui.tab) }, "＋ 新增")
          );
        }
      }
      main.addEventListener("keydown", event => {
        if (event.key !== "Escape" || event.isComposing || ui.batchDeleting || !ui.selectedKeys.size) return;
        if (event.target.closest("input:not([type=checkbox]), textarea, select, [contenteditable]")) return;
        event.preventDefault();
        setSelection([]);
      });
      syncSelection();
      syncBatchGenBanner();
      if (!embedded) main.appendChild(hero);
      if (articlePage) main.append(el("div", { class: "ak-controls" }, batchGenBanner, viewBar, toolbar), content);
      else main.append(batchGenBanner, viewBar, toolbar, content);
    }

    const drawer = renderDrawer();
    const shell = el("div", { class: "ak-shell" + (embedded ? " is-embedded" : "") + (drawer ? " has-drawer" : "") }, embedded ? null : leftRail, main, drawer);
    root.appendChild(shell);
    const viewport = shell.querySelector(".ak-content");
    const drawerKey = drawer && ui.drawerItem ? ui.drawerItem.kind + ":" + ui.drawerItem.itemId : "";
    const changedDrawer = drawerKey !== previousDrawerKey;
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
  params.onRefreshReady?.(loadActiveKit);
  void Promise.all([
    ensureStylesCatalog(),
    refreshKits(params?.kitId || ""),
  ]).then(() => paint());

  return () => {
    root.removeEventListener("click", autosave.guard, true);
    void autosave.flush();
    disposed = true;
    galleries?.dispose();
    sizeObserver?.disconnect();
    stopBatchGenPoll();
  };
}
