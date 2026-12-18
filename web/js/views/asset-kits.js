import { api, clear, closeModal, confirmModal, copyText, el, getToken, localImg, showModal, toast } from "../api.js";
import { openMediaLightbox } from "../lightbox.js";
import { openResourceDialog } from "./studio-controls.js";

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
  const listRes = await api("GET", "/api/asset-kits").catch(() => ({ items: [] }));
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
  sourceAssetRef = null,
  onSaved = null,
} = {}) {
  const listRes = await api("GET", "/api/asset-kits").catch(() => ({ items: [], defaultKitId: "kit_default" }));
  const kits = Array.isArray(listRes?.items) ? listRes.items : [];
  const isUpdate = Boolean(sourceAssetRef?.kitId && sourceAssetRef?.itemId && kind !== "prompt");

  const kitSel = el("select", { class: "select" },
    ...kits.map((k) => el("option", { value: k.id, selected: k.id === (sourceAssetRef?.kitId || listRes.defaultKitId || "kit_default") }, `${k.isDefaultInbox ? "📌 " : ""}${k.name}`)),
    el("option", { value: "__new__" }, "＋ 新建资产库…")
  );
  const newKitInput = el("input", { class: "input hidden", placeholder: "输入新资产库名称，如：情侣日常 IP" });
  kitSel.addEventListener("change", () => {
    newKitInput.classList.toggle("hidden", kitSel.value !== "__new__");
    if (kitSel.value === "__new__") newKitInput.focus();
  });

  const nameInput = el("input", { class: "input", value: name || "", placeholder: kind === "prompt" ? "提示词标题" : "名称（如：林晚）" });
  const descInput = el("textarea", { class: "textarea", rows: "4", placeholder: kind === "prompt" ? "提示词内容（支持 {{角色名}} 变量占位）" : "自包含外貌/特征描述（40~80字）" });
  descInput.value = description || "";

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
    imagePath ? el("div", { class: "ak-modal-preview" }, el("img", { src: localImg(imagePath), alt: "" })) : null,
    el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "目标资产库"), kitSel, newKitInput),
    (isUpdate && kind === "character") ? el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "回写方式"), lookModeSel, lookLabelInput) : null,
    el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, kind === "prompt" ? "标题" : "名称"), nameInput),
    kind === "prompt" ? el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "分类"), catSel) : null,
    el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, kind === "prompt" ? "提示词内容" : "描述锚点"), descInput)
  );

  const saveBtn = el("button", {
    type: "button",
    class: "btn btn-primary",
    onClick: async () => {
      let targetKitId = kitSel.value;
      saveBtn.disabled = true;
      try {
        if (targetKitId === "__new__") {
          const kn = newKitInput.value.trim();
          if (!kn) { toast("请输入新资产库名称"); saveBtn.disabled = false; return; }
          const created = await api("POST", "/api/asset-kits", { name: kn, defaultStyleId: styleId || "" });
          targetKitId = created?.kit?.id;
        }
        const payload = { kind, styleId: styleId || "", dataUrl: dataUrl || "", imagePath: imagePath || "" };
        const cleanName = nameInput.value.trim() || "未命名";
        const cleanDesc = descInput.value.trim();
        if (kind === "character") {
          payload.lookMode = (isUpdate && targetKitId === sourceAssetRef?.kitId) ? lookModeSel.value : "update";
          payload.lookLabel = lookLabelInput.value.trim();
          payload.character = {
            id: (isUpdate && targetKitId === sourceAssetRef?.kitId) ? sourceAssetRef.itemId : "",
            name: cleanName,
            appearance: cleanDesc,
          };
        } else if (kind === "prop") {
          payload.prop = {
            id: (isUpdate && targetKitId === sourceAssetRef?.kitId) ? sourceAssetRef.itemId : "",
            name: cleanName,
            description: cleanDesc,
            styleId: styleId || "",
          };
        } else if (kind === "scene") {
          payload.scene = {
            id: (isUpdate && targetKitId === sourceAssetRef?.kitId) ? sourceAssetRef.itemId : "",
            name: cleanName,
            description: cleanDesc,
          };
        } else if (kind === "ref") {
          payload.ref = {
            id: (isUpdate && targetKitId === sourceAssetRef?.kitId) ? sourceAssetRef.itemId : "",
            name: cleanName,
            note: cleanDesc,
            category: "other",
          };
        } else if (kind === "prompt") {
          if (!cleanDesc) { toast("提示词内容不能为空"); saveBtn.disabled = false; return; }
          payload.prompt = { title: cleanName, category: catSel.value, content: cleanDesc };
        }
        const res = await api("POST", `/api/asset-kits/${encodeURIComponent(targetKitId)}/items`, payload);
        toast(isUpdate && payload.lookMode === "new_look" ? "✓ 已存为角色新造型" : (isUpdate ? "✓ 已回写更新到资产库" : "✓ 已存入资产库"));
        closeModal();
        if (typeof onSaved === "function") onSaved({ kitId: targetKitId, kind, itemId: res?.itemId, kit: res?.kit });
      } catch (e) {
        toast(e?.message || "保存到资产库失败", { type: "error" });
        saveBtn.disabled = false;
      }
    },
  }, isUpdate ? "确认回写" : "保存");

  showModal(
    kind === "prompt" ? "存为提示词片段" : (isUpdate ? "回写更新到资产库" : "存入资产库"),
    body,
    [el("button", { type: "button", class: "btn", onClick: () => closeModal() }, "取消"), saveBtn]
  );
}

export async function openPickFromAssetKitModal({
  kinds = ["character", "prop", "scene", "ref"],
  initialKitId = "",
  onPick = null,
} = {}) {
  const listRes = await api("GET", "/api/asset-kits").catch(() => ({ items: [] }));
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
        el("span", { class: "ak-kit-btn-name" }, `${k.isDefaultInbox ? "📌 " : ""}${k.name}`),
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
              el("span", { class: "muted", style: { fontSize: "11px" } }, `角色 · ${lk.label}${lk.styleId ? ` · ${lk.styleId}` : ""}`)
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

export async function renderAssetKits(root, ctx, params = {}) {
  const ui = {
    kits: [],
    activeKitId: params?.kitId || "kit_default",
    activeKit: null,
    tab: params?.tab || "all",
    kitQuery: "",
    itemQuery: "",
    promptCat: "all",
    styleFilter: "",
    drawerItem: null, // { kind, itemId, lookId? }
    showTrash: false,
    stylesCatalog: [],
  };

  async function refreshKits(selectId = "") {
    const res = await api("GET", "/api/asset-kits").catch(() => ({ items: [] }));
    ui.kits = Array.isArray(res?.items) ? res.items : [];
    if (selectId) ui.activeKitId = selectId;
    if (!ui.kits.some((k) => k.id === ui.activeKitId)) {
      ui.activeKitId = ui.kits[0]?.id || "kit_default";
    }
    await loadActiveKit();
  }

  async function loadActiveKit() {
    if (!ui.activeKitId) return;
    try {
      const res = await api("GET", `/api/asset-kits/${encodeURIComponent(ui.activeKitId)}`);
      ui.activeKit = res?.kit || null;
    } catch {
      ui.activeKit = null;
    }
    paint();
  }

  async function ensureStylesCatalog() {
    if (ui.stylesCatalog.length) return ui.stylesCatalog;
    const res = await api("GET", "/api/resources/styles").catch(() => ({ items: [] }));
    ui.stylesCatalog = Array.isArray(res?.items) ? res.items : [];
    return ui.stylesCatalog;
  }

  function openNewKitModal() {
    const nameIn = el("input", { class: "input", placeholder: "如：情侣日常 IP、咖啡干货博主" });
    const sumIn = el("input", { class: "input", placeholder: "一句话简介（选填）" });
    const styleIn = el("input", { class: "input", placeholder: "默认画风编号，如 FH-031（选填）" });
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
            defaultStyleId: styleIn.value.trim(),
          });
          closeModal();
          ui.showTrash = false;
          ui.drawerItem = null;
          await refreshKits(res?.kit?.id);
          toast(`✓ 已创建资产库「${name}」`);
        } catch (e) {
          toast(e?.message || "创建失败", { type: "error" });
          btn.disabled = false;
        }
      },
    }, "创建");
    showModal("新建资产库", el("div", { class: "col", style: { gap: "10px" } },
      el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "名称"), nameIn),
      el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "简介"), sumIn),
      el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "默认画风编号"), styleIn)
    ), [el("button", { type: "button", class: "btn", onClick: () => closeModal() }, "取消"), btn]);
    setTimeout(() => nameIn.focus(), 40);
  }

  async function openSwitchStyleModal(kit) {
    const styles = await ensureStylesCatalog();
    let picked = kit.defaultStyleId || "";
    const styleIn = el("input", { class: "input", value: picked, placeholder: "输入画风编号，如 FH-031" });
    const pickBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: () => {
        openResourceDialog("styles", styles, styleIn.value.trim(), (id) => { styleIn.value = id || ""; });
      },
    }, "从画廊挑选");
    const clearCb = el("input", { type: "checkbox" });
    const saveBtn = el("button", {
      type: "button",
      class: "btn btn-primary",
      onClick: async () => {
        const sid = styleIn.value.trim();
        if (!sid) { toast("请输入或选择画风编号"); return; }
        saveBtn.disabled = true;
        try {
          const res = await api("POST", `/api/asset-kits/${encodeURIComponent(kit.id)}/switch-style`, {
            styleId: sid,
            clearRefs: clearCb.checked,
          });
          ui.activeKit = res?.kit || ui.activeKit;
          closeModal();
          await refreshKits(kit.id);
          toast(`✓ 默认画风已切换为 ${sid}`);
        } catch (e) {
          toast(e?.message || "切换画风失败", { type: "error" });
          saveBtn.disabled = false;
        }
      },
    }, "确认切换");
    showModal("切换默认画风", el("div", { class: "col", style: { gap: "10px" } },
      el("div", { class: "row", style: { gap: "8px" } }, styleIn, pickBtn),
      el("label", { class: "row", style: { gap: "6px", alignItems: "center", fontSize: "12.5px" } },
        clearCb,
        "同时清空旧画风的定妆图（不勾选则自动保留为带旧画风标签的历史造型）"
      )
    ), [el("button", { type: "button", class: "btn", onClick: () => closeModal() }, "取消"), saveBtn]);
  }

  function openKitSettingsModal(kit) {
    const nameIn = el("input", { class: "input", value: kit.name || "" });
    const sumIn = el("input", { class: "input", value: kit.summary || "" });
    const eraIn = el("input", { class: "input", value: kit.eraSpec || "", placeholder: "如：现代都市、架空明制" });
    const pName = el("input", { class: "input", value: kit.persona?.name || "", placeholder: "博主名称（选填）" });
    const pNiche = el("input", { class: "input", value: kit.persona?.niche || "", placeholder: "领域定位（选填）" });
    const pTone = el("input", { class: "input", value: kit.persona?.tone || "", placeholder: "口吻风格（如：温暖治愈、犀利干货）" });
    const pTaboos = el("input", { class: "input", value: kit.persona?.taboos || "", placeholder: "禁忌词/避雷（选填）" });
    const saveBtn = el("button", {
      type: "button",
      class: "btn btn-primary",
      onClick: async () => {
        saveBtn.disabled = true;
        try {
          const hasPersona = Boolean(pName.value.trim() || pNiche.value.trim() || pTone.value.trim());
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
          ui.activeKit = res?.kit || ui.activeKit;
          closeModal();
          await refreshKits(kit.id);
          toast("✓ 已保存库设置");
        } catch (e) {
          toast(e?.message || "保存失败", { type: "error" });
          saveBtn.disabled = false;
        }
      },
    }, "保存设置");
    const delBtn = !kit.isDefaultInbox ? el("button", {
      type: "button",
      class: "btn btn-danger",
      onClick: async () => {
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
    showModal("资产库设置与博主口吻", el("div", { class: "col", style: { gap: "10px" } },
      el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "库名称"), nameIn),
      el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "简介 / 世界观摘要"), sumIn),
      el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "时代 / 服制锚点"), eraIn),
      el("hr", { style: { border: "none", borderTop: "1px dashed var(--line)", margin: "4px 0" } }),
      el("strong", { style: { fontSize: "12.5px" } }, "博主身份 / 口吻（可选，小红书批跑复用）"),
      pName, pNiche, pTone, pTaboos
    ), [delBtn, el("button", { type: "button", class: "btn", onClick: () => closeModal() }, "取消"), saveBtn].filter(Boolean));
  }

  function openCreateItemModal(defaultKind) {
    const kit = ui.activeKit;
    if (!kit) return;
    let kind = defaultKind && defaultKind !== "all" ? defaultKind : "character";
    let uploadedDataUrl = "";

    const kindSel = el("select", { class: "select" },
      el("option", { value: "character", selected: kind === "character" }, "👤 角色（支持多造型/多画风）"),
      el("option", { value: "prop", selected: kind === "prop" }, "🗡️ 道具"),
      el("option", { value: "scene", selected: kind === "scene" }, "🏞️ 场景"),
      el("option", { value: "ref", selected: kind === "ref" }, "🖼️ 零散参考图 / Logo"),
      el("option", { value: "prompt", selected: kind === "prompt" }, "📝 提示词片段（纯文本）")
    );
    const nameIn = el("input", { class: "input", placeholder: "名称" });
    const roleIn = el("input", { class: "input", placeholder: "角色标签（如：女主 / 男主 / 配角）" });
    const descIn = el("textarea", { class: "textarea", rows: "4", placeholder: "描述（40~80字自包含外貌与穿搭，或提示词内容）" });
    const catSel = el("select", { class: "select" },
      ...PROMPT_CATEGORIES.map((c) => el("option", { value: c.key }, c.label))
    );
    const previewImg = el("img", { class: "hidden", style: { maxHeight: "140px", borderRadius: "8px", objectFit: "contain" } });
    const fileIn = el("input", { type: "file", accept: "image/*", class: "hidden" });
    fileIn.addEventListener("change", async () => {
      const f = fileIn.files?.[0];
      if (!f) return;
      uploadedDataUrl = await readFileAsDataURL(f);
      previewImg.src = uploadedDataUrl;
      previewImg.classList.remove("hidden");
    });
    const analyzeBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: async () => {
        if (!uploadedDataUrl) { toast("请先上传一张参考图"); return; }
        analyzeBtn.disabled = true;
        analyzeBtn.textContent = "⏳ 反推中…";
        try {
          const res = await api("POST", "/api/mine/analyze", { kind: "style", dataUrls: [uploadedDataUrl], mode: "character" });
          const txt = res?.description || res?.prompt || res?.text || "";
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

    const imgRow = el("div", { class: "col", style: { gap: "6px" } },
      el("div", { class: "row", style: { gap: "8px" } },
        el("button", { type: "button", class: "btn btn-sm", onClick: () => fileIn.click() }, "📤 上传图片"),
        analyzeBtn
      ),
      fileIn,
      previewImg
    );

    const roleWrap = el("div", null, roleIn);
    const catWrap = el("div", null, catSel);
    const syncFields = () => {
      kind = kindSel.value;
      roleWrap.classList.toggle("hidden", kind !== "character");
      catWrap.classList.toggle("hidden", kind !== "prompt");
      imgRow.classList.toggle("hidden", kind === "prompt");
    };
    kindSel.addEventListener("change", syncFields);
    syncFields();

    const saveBtn = el("button", {
      type: "button",
      class: "btn btn-primary",
      onClick: async () => {
        saveBtn.disabled = true;
        try {
          const payload = { kind, dataUrl: uploadedDataUrl, styleId: kit.defaultStyleId || "" };
          const nm = nameIn.value.trim();
          const ds = descIn.value.trim();
          if (kind === "character") payload.character = { name: nm || "未命名角色", roleTag: roleIn.value.trim(), appearance: ds };
          else if (kind === "prop") payload.prop = { name: nm || "未命名道具", description: ds, styleId: kit.defaultStyleId || "" };
          else if (kind === "scene") payload.scene = { name: nm || "未命名场景", description: ds };
          else if (kind === "ref") {
            if (!uploadedDataUrl) { toast("请先上传参考图"); saveBtn.disabled = false; return; }
            payload.ref = { name: nm || "未命名参考图", note: ds, category: "other" };
          } else if (kind === "prompt") {
            if (!ds) { toast("请输入提示词内容"); saveBtn.disabled = false; return; }
            payload.prompt = { title: nm || ds.slice(0, 20), category: catSel.value, content: ds };
          }
          const res = await api("POST", `/api/asset-kits/${encodeURIComponent(kit.id)}/items`, payload);
          ui.activeKit = res?.kit || ui.activeKit;
          closeModal();
          await refreshKits(kit.id);
          toast("✓ 已添加到资产库");
        } catch (e) {
          toast(e?.message || "添加失败", { type: "error" });
          saveBtn.disabled = false;
        }
      },
    }, "保存");

    showModal("新建资产", el("div", { class: "col", style: { gap: "10px" } },
      kindSel, nameIn, roleWrap, catWrap, imgRow, descIn
    ), [el("button", { type: "button", class: "btn", onClick: () => closeModal() }, "取消"), saveBtn]);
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

    const body = el("div", { class: "ak-drawer-body col", style: { gap: "10px" } });
    let onSave = async () => {};

    if (kind === "character") {
      const looks = Array.isArray(item.looks) && item.looks.length
        ? item.looks
        : [{ id: "look_1", label: "默认常态", appearance: item.appearance || "", refSpecs: item.refSpecs || [] }];
      let activeLookId = ui.drawerItem.lookId || item.activeLookId || looks[0].id;
      const activeLook = looks.find((l) => l.id === activeLookId) || looks[0];
      activeLookId = activeLook.id;
      const mainImg = activeLook.refSpecs?.[0]?.path || activeLook.refSpecs?.[0]?.localPath || "";

      const imgBox = mainImg
        ? el("div", { class: "ak-drawer-hero", onClick: () => openMediaLightbox(mainImg, item.name) }, el("img", { src: localImg(mainImg), alt: item.name }))
        : el("div", { class: "ak-drawer-hero is-empty" }, "暂无定妆图（点击下方生成或上传）");

      const filmstrip = el("div", { class: "ak-filmstrip" },
        ...looks.map((lk) => {
          const t = lk.refSpecs?.[0]?.path || lk.refSpecs?.[0]?.localPath || "";
          return el("button", {
            type: "button",
            class: "ak-look-chip" + (lk.id === activeLookId ? " is-active" : ""),
            onClick: () => { ui.drawerItem.lookId = lk.id; paint(); },
          },
            t ? el("img", { src: localImg(t), alt: lk.label }) : el("span", { class: "ak-look-dot" }),
            el("span", null, `${lk.label}${lk.styleId ? ` · ${lk.styleId}` : ""}`)
          );
        }),
        el("button", {
          type: "button",
          class: "ak-look-chip is-add",
          onClick: async () => {
            const lbl = `造型 ${looks.length + 1}`;
            const updated = structuredClone(item);
            updated.looks = [...looks, { id: `look_${Date.now()}`, label: lbl, styleId: kit.defaultStyleId || "", appearance: activeLook.appearance || "", lockBaseRef: true, refSpecs: [] }];
            const res = await api("POST", `/api/asset-kits/${encodeURIComponent(kit.id)}/items`, { kind: "character", character: updated });
            ui.activeKit = res?.kit || ui.activeKit;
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
        const updated = structuredClone(item);
        const ls = Array.isArray(updated.looks) && updated.looks.length ? updated.looks : structuredClone(looks);
        const target = ls.find((l) => l.id === activeLookId) || ls[0];
        target.refSpecs = [{ path: dUrl, role: "角色长相", label: item.name, note: target.appearance }];
        updated.looks = ls;
        updated.activeLookId = target.id;
        const res = await api("POST", `/api/asset-kits/${encodeURIComponent(kit.id)}/items`, { kind: "character", character: updated });
        ui.activeKit = res?.kit || ui.activeKit;
        toast("✓ 已上传造型定妆图");
        paint();
      });

      const genBtn = el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: async () => {
          genBtn.disabled = true;
          genBtn.textContent = "⏳ 生成三视图…";
          try {
            const res = await api("POST", "/api/canvas/novel/asset-image", {
              kind: "character",
              id: item.id,
              name: item.name,
              roleTag: item.roleTag || "",
              baseFeatures: item.baseFeatures || "",
              lookId: activeLook.id,
              description: activeLook.appearance || item.appearance || "",
              style: activeLook.styleId || kit.defaultStyleId || "",
              portraitView: "three_view",
            });
            const p = res?.path || res?.image?.path || "";
            if (p) {
              const updated = structuredClone(item);
              const ls = Array.isArray(updated.looks) && updated.looks.length ? updated.looks : structuredClone(looks);
              const target = ls.find((l) => l.id === activeLookId) || ls[0];
              target.refSpecs = [{ path: p, role: "角色长相", label: item.name, note: target.appearance }];
              updated.looks = ls;
              updated.activeLookId = target.id;
              const saved = await api("POST", `/api/asset-kits/${encodeURIComponent(kit.id)}/items`, { kind: "character", character: updated });
              ui.activeKit = saved?.kit || ui.activeKit;
              toast("✓ 已生成 16:9 三视图并锁定");
              paint();
            } else {
              toast("已提交生图任务，请稍后刷新查看");
            }
          } catch (e) {
            toast(e?.message || "生成定妆图失败", { type: "error" });
          } finally {
            genBtn.disabled = false;
            genBtn.textContent = "✨ 生成 16:9 三视图";
          }
        },
      }, "✨ 生成 16:9 三视图");

      const nameIn = el("input", { class: "input", value: item.name || "" });
      const roleIn = el("input", { class: "input", value: item.roleTag || "", placeholder: "如：女主 / 男主 / 配角" });
      const lookLabelIn = el("input", { class: "input", value: activeLook.label || "", placeholder: "当前造型名称" });
      const lookStyleIn = el("input", { class: "input", value: activeLook.styleId || "", placeholder: `画风编号（留空沿用库默认 ${kit.defaultStyleId || ""}）` });
      const appIn = el("textarea", { class: "textarea", rows: "4" });
      appIn.value = activeLook.appearance || item.appearance || "";

      const baseIn = el("textarea", { class: "textarea", rows: "2", placeholder: "跨造型恒定骨相五官与辨识印记" });
      baseIn.value = item.baseFeatures || "";
      const aliasIn = el("input", { class: "input", value: (item.aliases || []).join("、"), placeholder: "别名，用顿号或逗号分隔" });
      const voicePromptIn = el("input", { class: "input", value: item.voicePrompt || "", placeholder: "配音音色人设描述（漫剧用）" });
      const voiceIdIn = el("input", { class: "input", value: item.voiceId || "", placeholder: "Speaker ID（选填）" });

      body.append(
        imgBox,
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
          el("button", { type: "button", class: "btn btn-sm", onClick: () => uploadIn.click() }, "📤 上传/替换图"),
          genBtn,
          uploadIn
        ),
        filmstrip,
        el("label", { class: "col", style: { gap: "3px" } }, el("span", { class: "muted", style: { fontSize: "11.5px" } }, "角色名称"), nameIn),
        el("label", { class: "col", style: { gap: "3px" } }, el("span", { class: "muted", style: { fontSize: "11.5px" } }, "角色标签"), roleIn),
        el("div", { class: "row", style: { gap: "6px" } },
          el("label", { class: "col", style: { gap: "3px", flex: "1" } }, el("span", { class: "muted", style: { fontSize: "11.5px" } }, "造型名"), lookLabelIn),
          el("label", { class: "col", style: { gap: "3px", flex: "1" } }, el("span", { class: "muted", style: { fontSize: "11.5px" } }, "造型画风"), lookStyleIn)
        ),
        el("label", { class: "col", style: { gap: "3px" } }, el("span", { class: "muted", style: { fontSize: "11.5px" } }, "外貌与穿搭描述（自包含）"), appIn),
        el("details", { class: "ak-adv-details" },
          el("summary", null, "高级设定（骨相 / 别名 / 配音音色）"),
          el("div", { class: "col", style: { gap: "6px", marginTop: "6px" } },
            baseIn, aliasIn, voicePromptIn, voiceIdIn
          )
        )
      );

      onSave = async () => {
        const updated = structuredClone(item);
        updated.name = nameIn.value.trim() || "未命名角色";
        updated.roleTag = roleIn.value.trim();
        updated.baseFeatures = baseIn.value.trim();
        updated.aliases = aliasIn.value.split(/[、,，\s]+/).map((s) => s.trim()).filter(Boolean);
        updated.voicePrompt = voicePromptIn.value.trim();
        updated.voiceId = voiceIdIn.value.trim();
        const ls = Array.isArray(updated.looks) && updated.looks.length ? updated.looks : structuredClone(looks);
        const target = ls.find((l) => l.id === activeLookId) || ls[0];
        target.label = lookLabelIn.value.trim() || "默认常态";
        target.styleId = lookStyleIn.value.trim();
        target.appearance = appIn.value.trim();
        updated.looks = ls;
        updated.activeLookId = target.id;
        updated.appearance = target.appearance;
        updated.refSpecs = target.refSpecs;
        const res = await api("POST", `/api/asset-kits/${encodeURIComponent(kit.id)}/items`, { kind: "character", character: updated });
        ui.activeKit = res?.kit || ui.activeKit;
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
        const res = await api("POST", `/api/asset-kits/${encodeURIComponent(kit.id)}/items`, {
          kind: "prompt",
          prompt: { ...item, title: titleIn.value.trim(), category: catSel.value, content: contentIn.value.trim() },
        });
        ui.activeKit = res?.kit || ui.activeKit;
      };
    } else {
      const img = kind === "prop" ? getPropThumb(item) : (kind === "scene" ? getSceneThumb(item) : item.image);
      const nameIn = el("input", { class: "input", value: item.name || "" });
      const descIn = el("textarea", { class: "textarea", rows: "4" });
      descIn.value = kind === "ref" ? (item.note || "") : (item.description || "");
      const inscIn = kind === "prop" ? el("input", { class: "input", value: item.inscription || "", placeholder: "器物表面真实题字/铭文（留空则无字）" }) : null;
      body.append(
        img ? el("div", { class: "ak-drawer-hero", onClick: () => openMediaLightbox(img, item.name) }, el("img", { src: localImg(img), alt: item.name })) : el("div", { class: "ak-drawer-hero is-empty" }, "暂无图片"),
        el("label", { class: "col", style: { gap: "3px" } }, el("span", { class: "muted", style: { fontSize: "11.5px" } }, "名称"), nameIn),
        el("label", { class: "col", style: { gap: "3px" } }, el("span", { class: "muted", style: { fontSize: "11.5px" } }, "描述"), descIn),
        inscIn ? el("label", { class: "col", style: { gap: "3px" } }, el("span", { class: "muted", style: { fontSize: "11.5px" } }, "铭文/题字"), inscIn) : null
      );
      onSave = async () => {
        const payload = { kind };
        if (kind === "prop") payload.prop = { ...item, name: nameIn.value.trim(), description: descIn.value.trim(), inscription: inscIn?.value?.trim() || "" };
        else if (kind === "scene") payload.scene = { ...item, name: nameIn.value.trim(), description: descIn.value.trim() };
        else payload.ref = { ...item, name: nameIn.value.trim(), note: descIn.value.trim() };
        const res = await api("POST", `/api/asset-kits/${encodeURIComponent(kit.id)}/items`, payload);
        ui.activeKit = res?.kit || ui.activeKit;
      };
    }

    const saveBtn = el("button", {
      type: "button",
      class: "btn btn-primary btn-sm",
      onClick: async () => {
        saveBtn.disabled = true;
        try {
          await onSave();
          await refreshKits(kit.id);
          toast("✓ 已保存");
        } catch (e) {
          toast(e?.message || "保存失败", { type: "error" });
        } finally {
          saveBtn.disabled = false;
        }
      },
    }, "保存修改");

    const foot = el("div", { class: "ak-drawer-foot" },
      saveBtn,
      el("button", { type: "button", class: "btn btn-sm", onClick: () => openTransferModal(kind, itemId, item.name || item.title || "") }, "移动/复制"),
      el("button", {
        type: "button",
        class: "btn btn-sm btn-danger",
        onClick: async () => {
          await api("POST", `/api/asset-kits/${encodeURIComponent(kit.id)}/items/delete`, { kind, itemId });
          ui.drawerItem = null;
          await refreshKits(kit.id);
          toast("已移入回收站（原图片文件保留以防旧画布破图）");
        },
      }, "移入回收站")
    );

    return el("aside", { class: "ak-drawer" }, head, body, foot);
  }

  function paint() {
    clear(root);
    const kit = ui.activeKit;

    // Left rail
    const kitSearch = el("input", { class: "input input-sm", value: ui.kitQuery, placeholder: "搜索资产库…" });
    kitSearch.addEventListener("input", () => { ui.kitQuery = kitSearch.value; paint(); });

    const qk = ui.kitQuery.trim().toLowerCase();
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
        class: "ak-kit-row" + (!ui.showTrash && k.id === ui.activeKitId ? " is-active" : ""),
        onClick: () => { ui.showTrash = false; ui.drawerItem = null; ui.activeKitId = k.id; void loadActiveKit(); },
      },
        el("div", { class: "ak-kit-row-top" },
          el("span", { class: "ak-kit-row-name" }, `${k.isDefaultInbox ? "📌 " : ""}${k.name}`),
          k.linkedNovelProjectId ? el("span", { class: "ak-badge" }, "连载") : null
        ),
        el("span", { class: "muted", style: { fontSize: "11px" } }, stats)
      );
    };

    const trashTotal = ui.kits.reduce((s, k) => s + (k.trashCount || 0), 0);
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

    const leftRail = el("aside", { class: "ak-rail" },
      el("div", { class: "row", style: { gap: "6px" } },
        el("button", { type: "button", class: "btn btn-primary btn-sm", style: { flex: "1" }, onClick: openNewKitModal }, "＋ 新建库"),
        el("button", { type: "button", class: "btn btn-sm", title: "导入 .handraw-kit.zip 资产包", onClick: () => importZipInput.click() }, "📥 导入"),
        importZipInput
      ),
      kitSearch,
      defaultKit ? el("div", { class: "ak-rail-sec" }, el("div", { class: "ak-rail-label" }, "默认收件箱"), makeKitRow(defaultKit)) : null,
      el("div", { class: "ak-rail-sec", style: { flex: "1", overflowY: "auto" } },
        el("div", { class: "ak-rail-label" }, `我的资产库 (${otherKits.length})`),
        ...(otherKits.length ? otherKits.map(makeKitRow) : [el("p", { class: "muted", style: { fontSize: "12px", padding: "6px 8px" } }, "还没有自定义 IP 库")])
      ),
      el("button", {
        type: "button",
        class: "ak-kit-row" + (ui.showTrash ? " is-active" : ""),
        onClick: () => { ui.showTrash = true; ui.drawerItem = null; paint(); },
      }, el("span", null, `🗑 当前库回收站 (${kit?.trash?.length || 0})`))
    );

    // Main area
    const main = el("section", { class: "ak-main" });
    if (!kit) {
      main.appendChild(el("div", { class: "muted", style: { padding: "40px", textAlign: "center" } }, "正在加载资产库…"));
    } else if (ui.showTrash) {
      const trash = Array.isArray(kit.trash) ? kit.trash : [];
      main.appendChild(el("div", { class: "ak-hero" },
        el("div", null,
          el("h2", { style: { margin: 0, fontSize: "18px" } }, `🗑 回收站 · ${kit.name}`),
          el("p", { class: "muted", style: { margin: "4px 0 0", fontSize: "12.5px" } }, "软删除的条目仍保留物理图片文件，防止历史画布破图；点击彻底清空才会删除文件。")
        ),
        trash.length ? el("button", {
          type: "button",
          class: "btn btn-danger btn-sm",
          onClick: async () => {
            const ok = await confirmModal({ title: "彻底清空回收站", message: `确定永久删除这 ${trash.length} 项及其托管图片文件吗？`, tone: "danger", confirmText: "彻底清空" });
            if (!ok) return;
            await api("POST", `/api/asset-kits/${encodeURIComponent(kit.id)}/trash/empty`, {});
            await refreshKits(kit.id);
            toast("✓ 已清空回收站");
          },
        }, "彻底清空") : null
      ));
      const list = el("div", { class: "ak-trash-list" });
      if (!trash.length) {
        list.appendChild(el("p", { class: "muted" }, "回收站为空"));
      } else {
        trash.forEach((tr) => {
          list.appendChild(el("div", { class: "ak-trash-row" },
            el("div", null, el("strong", null, tr.name || tr.itemId), el("span", { class: "muted", style: { marginLeft: "8px", fontSize: "11.5px" } }, `${tr.kind} · ${(tr.deletedAt || "").slice(0, 10)}`)),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: async () => {
                await api("POST", `/api/asset-kits/${encodeURIComponent(kit.id)}/trash/restore`, { trashId: tr.id });
                await refreshKits(kit.id);
                toast(`✓ 已恢复「${tr.name}」`);
              },
            }, "恢复")
          ));
        });
      }
      main.appendChild(list);
    } else {
      const hero = el("div", { class: "ak-hero" },
        el("div", { class: "row", style: { gap: "14px", alignItems: "center", minWidth: 0 } },
          kit.coverImage ? el("img", { class: "ak-hero-cover", src: localImg(kit.coverImage), alt: kit.name }) : el("div", { class: "ak-hero-cover is-empty" }, kit.isDefaultInbox ? "📌" : "📦"),
          el("div", { class: "col", style: { gap: "4px", minWidth: 0 } },
            el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
              el("h2", { style: { margin: 0, fontSize: "18px" } }, kit.name),
              kit.linkedNovelProjectId ? el("span", { class: "ak-badge" }, "📖 连载漫剧") : null,
              el("button", {
                type: "button",
                class: "ak-style-pill",
                onClick: () => void openSwitchStyleModal(kit),
              }, `🎨 ${kit.defaultStyleId || "设置默认画风"} ▾`)
            ),
            el("p", { class: "muted", style: { margin: 0, fontSize: "12.5px", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" } }, kit.summary || kit.eraSpec || "暂无简介")
          )
        ),
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", flexShrink: 0 } },
          el("button", { type: "button", class: "btn btn-sm", onClick: () => openKitSettingsModal(kit) }, "⚙️ 设置/人设"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: async () => {
              const res = await api("POST", `/api/asset-kits/${encodeURIComponent(kit.id)}/duplicate`, {});
              await refreshKits(res?.kit?.id);
              toast("✓ 已复制整套资产库");
            },
          }, "📋 复制"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            title: "导出为单个 .handraw-kit.zip（画风仅存 ID，不含回收站条目）",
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
          }, "📦 导出 .zip"),
          el("button", {
            type: "button",
            class: "btn btn-primary btn-sm",
            onClick: () => ctx?.go?.("canvas", { openAssetKitId: kit.id }),
          }, "✨ 用此库创作")
        )
      );

      const counts = {
        all: (kit.characters?.length || 0) + (kit.props?.length || 0) + (kit.scenes?.length || 0) + (kit.refs?.length || 0) + (kit.prompts?.length || 0),
        character: kit.characters?.length || 0,
        prop: kit.props?.length || 0,
        scene: kit.scenes?.length || 0,
        ref: kit.refs?.length || 0,
        prompt: kit.prompts?.length || 0,
      };
      const tabBar = el("div", { class: "tabs ak-tabs" },
        ...KIND_TABS.map((t) => el("button", {
          type: "button",
          class: "tab" + (ui.tab === t.key ? " active" : ""),
          onClick: () => { ui.tab = t.key; paint(); },
        }, `${t.label} (${counts[t.key] || 0})`))
      );

      const itemSearch = el("input", { class: "input input-sm", style: { width: "220px" }, value: ui.itemQuery, placeholder: "搜索名称或描述…" });
      itemSearch.addEventListener("input", () => { ui.itemQuery = itemSearch.value; paint(); });
      const toolbar = el("div", { class: "row ak-toolbar", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
        el("div", { class: "row", style: { gap: "8px", alignItems: "center" } },
          itemSearch,
          ui.tab === "prompt" ? el("select", {
            class: "select select-sm",
            onChange: (e) => { ui.promptCat = e.target.value; paint(); },
          },
            el("option", { value: "all", selected: ui.promptCat === "all" }, "全部分类"),
            ...PROMPT_CATEGORIES.map((c) => el("option", { value: c.key, selected: ui.promptCat === c.key }, c.label))
          ) : null
        ),
        el("button", { type: "button", class: "btn btn-primary btn-sm", onClick: () => openCreateItemModal(ui.tab) }, `＋ 新建${ui.tab === "all" ? "资产" : KIND_TABS.find((t) => t.key === ui.tab)?.label || "资产"}`)
      );

      const qi = ui.itemQuery.trim().toLowerCase();
      const matchText = (...parts) => !qi || parts.some((p) => String(p || "").toLowerCase().includes(qi));

      const content = el("div", { class: "ak-content" });
      if (ui.tab === "prompt") {
        const prompts = (kit.prompts || []).filter((p) => (ui.promptCat === "all" || p.category === ui.promptCat) && matchText(p.title, p.content, (p.tags || []).join(" ")));
        const pGrid = el("div", { class: "ak-prompt-grid" });
        if (!prompts.length) {
          pGrid.appendChild(el("p", { class: "muted" }, "暂无提示词片段，点击右上「＋ 新建提示词」添加纯文本模板（支持 {{变量}}）。"));
        } else {
          prompts.forEach((pm) => {
            pGrid.appendChild(el("div", {
              class: "ak-prompt-card" + (ui.drawerItem?.kind === "prompt" && ui.drawerItem?.itemId === pm.id ? " is-active" : ""),
              onClick: () => { ui.drawerItem = { kind: "prompt", itemId: pm.id }; paint(); },
            },
              el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px" } },
                el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
                  el("span", { class: "ak-badge" }, promptCategoryLabel(pm.category)),
                  el("strong", null, pm.title)
                ),
                el("button", {
                  type: "button",
                  class: "btn btn-sm",
                  onClick: (e) => { e.stopPropagation(); void copyText(pm.content); toast("✓ 已复制提示词"); },
                }, "复制")
              ),
              renderHighlightedPrompt(pm.content)
            ));
          });
        }
        content.appendChild(pGrid);
      } else {
        const grid = el("div", { class: "ak-grid" });
        const pushCard = (kind, item, img, title, sub, pill) => {
          const isSel = ui.drawerItem?.kind === kind && ui.drawerItem?.itemId === item.id;
          grid.appendChild(el("button", {
            type: "button",
            class: `ak-card is-${kind}${isSel ? " is-active" : ""}`,
            onClick: () => { ui.drawerItem = { kind, itemId: item.id }; paint(); },
          },
            el("div", { class: "ak-card-media" },
              img ? el("img", { src: localImg(img), alt: title }) : el("div", { class: "ak-card-empty" }, kind === "prompt" ? "📝" : "暂无图片"),
              pill ? el("span", { class: "ak-card-pill" }, pill) : null
            ),
            el("div", { class: "ak-card-meta" },
              el("strong", { title }, title),
              el("span", { class: "muted", style: { fontSize: "11.5px" } }, sub)
            )
          ));
        };

        if (ui.tab === "all" || ui.tab === "character") {
          (kit.characters || []).filter((c) => matchText(c.name, c.roleTag, c.appearance, (c.aliases || []).join(" "))).forEach((ch) => {
            const lookCnt = Array.isArray(ch.looks) ? ch.looks.length : 1;
            const voice = (ch.voiceId || ch.voicePrompt) ? " 🎙️" : "";
            pushCard("character", ch, getCharacterThumb(ch), `${ch.name}${voice}`, ch.roleTag || "角色", lookCnt > 1 ? `${lookCnt} 套造型` : "角色");
          });
        }
        if (ui.tab === "all" || ui.tab === "prop") {
          (kit.props || []).filter((p) => matchText(p.name, p.description)).forEach((pr) => {
            pushCard("prop", pr, getPropThumb(pr), pr.name, pr.inscription ? `铭文: ${pr.inscription}` : "道具", "道具");
          });
        }
        if (ui.tab === "all" || ui.tab === "scene") {
          (kit.scenes || []).filter((s) => matchText(s.name, s.description)).forEach((sc) => {
            const vc = Array.isArray(sc.variants) ? sc.variants.length : 0;
            pushCard("scene", sc, getSceneThumb(sc), sc.name, "场景", vc > 1 ? `${vc} 变体` : "场景");
          });
        }
        if (ui.tab === "all" || ui.tab === "ref") {
          (kit.refs || []).filter((r) => matchText(r.name, r.note, r.category, (r.tags || []).join(" "))).forEach((rf) => {
            pushCard("ref", rf, rf.image, rf.name, rf.category && rf.category !== "other" ? rf.category : "参考图", "参考图");
          });
        }
        if (ui.tab === "all") {
          (kit.prompts || []).filter((p) => matchText(p.title, p.content)).forEach((pm) => {
            pushCard("prompt", pm, "", pm.title, promptCategoryLabel(pm.category), "提示词");
          });
        }
        if (!grid.childNodes.length) {
          grid.appendChild(el("div", { class: "ak-empty-state muted" }, "这里还没有资产，点击右上「＋ 新建」开始沉淀，或在画布定妆节点点「⭐ 存入资产库」。"));
        }
        content.appendChild(grid);
      }
      main.append(hero, tabBar, toolbar, content);
    }

    const drawer = renderDrawer();
    const shell = el("div", { class: "ak-shell" + (drawer ? " has-drawer" : "") }, leftRail, main, drawer);
    root.appendChild(shell);
  }

  void trashTotalSafe();
  function trashTotalSafe() { return refreshKits(params?.kitId || ""); }
}
