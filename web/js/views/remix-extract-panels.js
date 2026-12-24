// 灵感复刻 · 模块化定向拆解结果面板（画风卡 / 构图图型卡 / 独立角色与资产卡 / 自定义组合）(#887)
import { api, el, inkFeedback, localImg, toast } from "../api.js";

function editField(obj, key, label, rows = 1, placeholder = "") {
  const input = el(rows === 1 ? "input" : "textarea", {
    class: "input",
    rows,
    placeholder,
    "aria-label": label,
    onInput: (e) => { obj[key] = e.target.value; },
  });
  input.value = obj[key] || "";
  return el("label", { class: "rm-field" }, el("span", null, label), input);
}

function renderCoverPickerStrip(obj, selPaths, onChange) {
  if (!Array.isArray(selPaths) || selPaths.length <= 1) return null;
  const cur = obj.coverImage || selPaths[0] || "";
  return el("div", { class: "rm-ext-cover-strip" },
    el("span", { class: "muted", style: { fontSize: "11.5px", flexShrink: 0 } }, "封面参考图："),
    el("div", { class: "rm-ext-cover-thumbs" },
      ...selPaths.slice(0, 8).map((p, idx) =>
        el("button", {
          type: "button",
          class: "rm-ext-cover-thumb" + (p === cur ? " is-active" : ""),
          title: `使用第 ${idx + 1} 张原图作封面`,
          onClick: () => {
            obj.coverImage = p;
            onChange?.();
          },
        }, el("img", { src: localImg(p, 96), alt: `封面候选 ${idx + 1}` }))
      )
    )
  );
}

async function persistExtractedStyle(st, selPaths) {
  const name = String(st.name || "").trim() || "复刻画风";
  const traits = String(st.traits || st.traitsEn || "").trim();
  if (!traits) throw new Error("请先填写画风特征描述");
  const cover = st.coverImage || selPaths[0] || "";
  const images = cover ? [cover, ...selPaths.filter((p) => p !== cover)].slice(0, 5) : selPaths.slice(0, 5);
  const res = await api("POST", "/api/mine/styles", {
    docId: st._savedDocId || "",
    number: st._savedNumber || "",
    name,
    description: traits,
    traits,
    traitsEn: String(st.traitsEn || traits).trim(),
    tags: Array.isArray(st.tags) ? st.tags : [],
    image: cover,
    images,
  });
  const saved = res?.style || {};
  st._savedDocId = res?.docId || st._savedDocId || "";
  st._savedNumber = saved.number || st._savedNumber || "";
  window.dispatchEvent(new CustomEvent("handraw:custom-resource-saved", { detail: { kind: "style", item: saved } }));
  return { docId: st._savedDocId, number: st._savedNumber, name };
}

async function persistExtractedLayout(ly, selPaths) {
  const name = String(ly.name || "").trim() || "复刻图型";
  const promptZh = String(ly.promptZh || ly.description || "").trim();
  if (!promptZh) throw new Error("请先填写构图版式指令");
  const cover = ly.coverImage || selPaths[0] || "";
  const images = cover ? [cover, ...selPaths.filter((p) => p !== cover)].slice(0, 5) : selPaths.slice(0, 5);
  const res = await api("POST", "/api/mine/layouts", {
    docId: ly._savedDocId || "",
    id: ly._savedId || "",
    name,
    name_en: String(ly.nameEn || "").trim(),
    description: String(ly.description || promptZh).trim(),
    prompt_zh: promptZh,
    prompt_en: String(ly.promptEn || promptZh).trim(),
    keywords: Array.isArray(ly.keywords) ? ly.keywords : [],
    image: cover,
    images,
  });
  const saved = res?.layout || {};
  ly._savedDocId = res?.docId || ly._savedDocId || "";
  ly._savedId = saved.id || saved.number || ly._savedId || "";
  window.dispatchEvent(new CustomEvent("handraw:custom-resource-saved", { detail: { kind: "layout", item: saved } }));
  return { docId: ly._savedDocId, id: ly._savedId, name, ratio: ly.ratio || "3:4" };
}

function renderExtractedStyleCard(st, { selPaths, ctx, renderPlan, primary = true }) {
  const cover = st.coverImage || selPaths[0] || "";
  const tags = Array.isArray(st.tags) ? st.tags : [];
  const palette = Array.isArray(st.palette) ? st.palette : [];

  const saveBtn = el("button", {
    type: "button",
    class: "btn" + (primary ? " btn-primary" : ""),
    onClick: async (e) => {
      const btn = e.currentTarget;
      btn.disabled = true;
      btn.textContent = "正在存入我的画风…";
      try {
        const res = await persistExtractedStyle(st, selPaths);
        inkFeedback(`已存入我的画风 ${res.number || ""}`.trim(), { anchor: btn, icon: "spark", tone: "seal" });
        renderPlan();
      } catch (err) {
        toast(err?.message || "存入画风失败", { type: "error" });
        btn.disabled = false;
        btn.textContent = st._savedNumber ? `↻ 更新画风 (${st._savedNumber})` : "🎨 存入「我的画风」";
      }
    },
  }, st._savedNumber ? `✓ 已存入画风 (${st._savedNumber}) · 点此更新` : "🎨 存入「我的画风」");

  const useBtn = el("button", {
    type: "button",
    class: "btn",
    onClick: async (e) => {
      const btn = e.currentTarget;
      btn.disabled = true;
      btn.textContent = "准备中…";
      try {
        const res = st._savedNumber ? { number: st._savedNumber } : await persistExtractedStyle(st, selPaths);
        ctx.go("create", { style: res.number || "" });
      } catch (err) {
        toast(err?.message || "无法带入生图台", { type: "error" });
        btn.disabled = false;
        btn.textContent = "🚀 立刻用此画风去生图";
      }
    },
  }, "🚀 立刻用此画风去生图");

  const gotoBtn = st._savedNumber
    ? el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => ctx.go("gallery", { tab: "styles" }),
      }, "画风库查看 ↗")
    : null;

  return el("section", { class: "rm-ext-card" },
    el("div", { class: "rm-ext-card-head" },
      el("div", { class: "row", style: { gap: "8px", alignItems: "center" } },
        el("span", { class: "rm-ext-badge is-style" }, "🎨 画风配方"),
        st._savedNumber ? el("span", { class: "rm-style-saved-tag" }, `✓ ${st._savedNumber}`) : null
      ),
      gotoBtn
    ),
    el("div", { class: "rm-ext-top-row" },
      cover ? el("img", { class: "rm-ext-lead-thumb", src: localImg(cover, 160), alt: "画风封面" }) : null,
      el("div", { class: "col", style: { flex: 1, gap: "8px", minWidth: 0 } },
        editField(st, "name", "画风名称", 1, "例如：暖宣钢笔水彩手账风"),
        (tags.length || palette.length)
          ? el("div", { class: "rm-ext-chips" },
              ...tags.map((t) => el("span", { class: "rm-ext-chip" }, `# ${t}`)),
              ...palette.map((c) => el("span", { class: "rm-ext-chip is-palette" }, `🎨 ${c}`))
            )
          : null
      )
    ),
    renderCoverPickerStrip(st, selPaths, renderPlan),
    editField(st, "traits", "通用画风特征（中文 · 跨题材可直接复用）", 4, "描述媒介、线条、笔触、色彩与光影质感"),
    el("details", { class: "rm-ext-fold" },
      el("summary", null, "展开 / 编辑英文画风提示词（可选）"),
      el("div", { style: { paddingTop: "8px" } }, editField(st, "traitsEn", "English Style Traits", 3))
    ),
    el("div", { class: "rm-ext-actions" }, saveBtn, useBtn)
  );
}

function renderExtractedLayoutCard(ly, { selPaths, ctx, renderPlan, primary = true }) {
  const cover = ly.coverImage || selPaths[0] || "";
  const keywords = Array.isArray(ly.keywords) ? ly.keywords : [];

  const ratioSel = el("select", {
    class: "input",
    "aria-label": "推荐画幅比例",
    onChange: (e) => { ly.ratio = e.target.value; },
  }, ...["3:4", "1:1", "4:3", "16:9", "9:16", "2.35:1"].map((r) =>
    el("option", { value: r, selected: (ly.ratio || "3:4") === r }, r)
  ));

  const catSel = el("select", {
    class: "input",
    "aria-label": "图型类别",
    onChange: (e) => { ly.category = e.target.value; },
  },
    el("option", { value: "SC", selected: (ly.category || "SC") === "SC" }, "SC · 社媒封面/单图"),
    el("option", { value: "IG", selected: ly.category === "IG" }, "IG · 信息图/对比/清单"),
    el("option", { value: "SB", selected: ly.category === "SB" }, "SB · 漫画/多格分镜")
  );

  const saveBtn = el("button", {
    type: "button",
    class: "btn" + (primary ? " btn-primary" : ""),
    onClick: async (e) => {
      const btn = e.currentTarget;
      btn.disabled = true;
      btn.textContent = "正在存入我的图型…";
      try {
        const res = await persistExtractedLayout(ly, selPaths);
        inkFeedback(`已存入我的图型 ${res.id || ""}`.trim(), { anchor: btn, icon: "spark", tone: "seal" });
        renderPlan();
      } catch (err) {
        toast(err?.message || "存入图型失败", { type: "error" });
        btn.disabled = false;
        btn.textContent = ly._savedId ? `↻ 更新图型 (${ly._savedId})` : "📐 存入「我的图型」";
      }
    },
  }, ly._savedId ? `✓ 已存入图型 (${ly._savedId}) · 点此更新` : "📐 存入「我的图型」");

  const useBtn = el("button", {
    type: "button",
    class: "btn",
    onClick: async (e) => {
      const btn = e.currentTarget;
      btn.disabled = true;
      btn.textContent = "准备中…";
      try {
        const res = ly._savedId ? { id: ly._savedId, ratio: ly.ratio } : await persistExtractedLayout(ly, selPaths);
        ctx.go("create", { layout: res.id || "", ratio: res.ratio || ly.ratio || "3:4" });
      } catch (err) {
        toast(err?.message || "无法带入生图台", { type: "error" });
        btn.disabled = false;
        btn.textContent = "🚀 立刻用此图型去生图";
      }
    },
  }, "🚀 立刻用此图型去生图");

  const gotoBtn = ly._savedId
    ? el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => ctx.go("gallery", { tab: "layouts" }),
      }, "图型库查看 ↗")
    : null;

  return el("section", { class: "rm-ext-card" },
    el("div", { class: "rm-ext-card-head" },
      el("div", { class: "row", style: { gap: "8px", alignItems: "center" } },
        el("span", { class: "rm-ext-badge is-layout" }, "📐 构图 / 图型配方"),
        ly._savedId ? el("span", { class: "rm-style-saved-tag" }, `✓ ${ly._savedId}`) : null
      ),
      gotoBtn
    ),
    el("div", { class: "rm-ext-top-row" },
      cover ? el("img", { class: "rm-ext-lead-thumb", src: localImg(cover, 160), alt: "构图参考" }) : null,
      el("div", { class: "col", style: { flex: 1, gap: "8px", minWidth: 0 } },
        editField(ly, "name", "图型名称", 1, "例如：左右反差对比干货卡"),
        el("div", { class: "rm-options" },
          el("label", { class: "rm-field" }, el("span", null, "图型类别"), catSel),
          el("label", { class: "rm-field" }, el("span", null, "推荐比例"), ratioSel)
        )
      )
    ),
    renderCoverPickerStrip(ly, selPaths, renderPlan),
    keywords.length
      ? el("div", { class: "rm-ext-chips" }, ...keywords.map((k) => el("span", { class: "rm-ext-chip" }, `# ${k}`)))
      : null,
    editField(ly, "description", "版式大白话说明（适合什么内容）", 2),
    editField(ly, "promptZh", "去具象化构图与排版指令（中文）", 4),
    el("details", { class: "rm-ext-fold" },
      el("summary", null, "展开 / 编辑英文构图蓝图（可选）"),
      el("div", { style: { paddingTop: "8px" } }, editField(ly, "promptEn", "English Layout Blueprint", 3))
    ),
    el("div", { class: "rm-ext-actions" }, saveBtn, useBtn)
  );
}

function ensureAssetSelectionFlags(ea) {
  (ea.characters || []).forEach((c) => {
    if (c._checked === undefined) c._checked = true;
    if (c._withRef === undefined) c._withRef = Boolean(c.sourceImage);
  });
  (ea.props || []).forEach((p) => {
    if (p._checked === undefined) p._checked = true;
    if (p._withRef === undefined) p._withRef = Boolean(p.sourceImage);
  });
  (ea.scenes || []).forEach((s) => {
    if (s._checked === undefined) s._checked = true;
    if (s._withRef === undefined) s._withRef = Boolean(s.sourceImage);
  });
}

function renderExtractedAssetsCard(ea, { selPaths, ctx, d, plan, renderPlan, primary = true }) {
  ensureAssetSelectionFlags(ea);
  const chars = Array.isArray(ea.characters) ? ea.characters : [];
  const props = Array.isArray(ea.props) ? ea.props : [];
  const scenes = Array.isArray(ea.scenes) ? ea.scenes : [];

  const countChecked = () =>
    chars.filter((c) => c._checked).length +
    props.filter((p) => p._checked).length +
    scenes.filter((s) => s._checked).length;

  function buildArchitectSeed() {
    const pickedChars = chars.filter((c) => c._checked);
    const pickedProps = props.filter((p) => p._checked);
    const pickedScenes = scenes.filter((s) => s._checked);
    const total = pickedChars.length + pickedProps.length + pickedScenes.length;
    if (total === 0) throw new Error("请至少勾选 1 项要创建的角色、道具或场景");

    const cleanTitle = String(d.title || "").trim()
      .replace(/#[^\s#]+/g, "")
      .replace(/^[\s【\[「『（(《]+|[\s】\]」』）)》!！?？。.,，:：-]+$/g, "")
      .slice(0, 18);
    const leadName = pickedChars[0]?.name || pickedScenes[0]?.name || pickedProps[0]?.name || "";
    const kitName = cleanTitle || (leadName ? `${leadName} · 复刻资产库` : "灵感复刻资产库");

    const draftChars = pickedChars.map((c, idx) => {
      const baseFeatures = [
        c.ageGender ? `年龄/性别：${c.ageGender}` : "",
        c.appearance || "",
        Array.isArray(c.signatureItems) && c.signatureItems.length ? `标志物：${c.signatureItems.join("、")}` : "",
      ].filter(Boolean).join("；");
      const fullAppearance = String(c.turnaroundPrompt || "").trim() || [
        baseFeatures,
        c.outfit ? `服饰：${c.outfit}` : "",
      ].filter(Boolean).join("；");
      return {
        tempId: `rm_ch_${idx + 1}`,
        name: String(c.name || "").trim() || `角色 ${idx + 1}`,
        roleTag: String(c.role || c.ageGender || "主角").trim(),
        baseFeatures,
        appearance: fullAppearance,
        viewPreset: "three_view",
        refImage: c._withRef ? (c.sourceImage || "") : "",
        selected: true,
        scope: "core",
      };
    });

    const draftProps = pickedProps.map((pr, idx) => ({
      tempId: `rm_pr_${idx + 1}`,
      name: String(pr.name || "").trim() || `道具 ${idx + 1}`,
      description: [
        pr.category ? `分类：${pr.category}` : "",
        String(pr.appearance || "").trim(),
      ].filter(Boolean).join("；"),
      ratio: "1:1",
      refImage: pr._withRef ? (pr.sourceImage || "") : "",
      selected: true,
    }));

    const draftScenes = pickedScenes.map((sc, idx) => ({
      tempId: `rm_sc_${idx + 1}`,
      name: String(sc.name || "").trim() || `场景 ${idx + 1}`,
      description: [
        sc.timeOfDay ? `光线：${sc.timeOfDay}` : "",
        sc.mood ? `氛围：${sc.mood}` : "",
        String(sc.appearance || "").trim(),
      ].filter(Boolean).join("；"),
      ratio: "16:9",
      refImage: sc._withRef ? (sc.sourceImage || "") : "",
      selected: true,
    }));

    const refImages = [];
    const seenImg = new Set();
    [...draftChars, ...draftProps, ...draftScenes].forEach((it) => {
      if (it.refImage && !seenImg.has(it.refImage)) {
        seenImg.add(it.refImage);
        refImages.push(it.refImage);
      }
    });

    const parts = [];
    if (draftChars.length) parts.push(`${draftChars.length} 位独立角色`);
    if (draftProps.length) parts.push(`${draftProps.length} 件道具`);
    if (draftScenes.length) parts.push(`${draftScenes.length} 个场景`);
    const notice = `已从「灵感复刻」带入 ${parts.join("、")} 的拆解蓝图${refImages.length ? `（已绑定 ${refImages.length} 张参考图）` : ""}。\n\n你可以在右侧直接切换画风或微调任意卡片，也可以在下方继续对话调整设定；确认后点击右下角「✨ 一键入库并批量生成」，通过生图生成正式 16:9 定妆图与资产图。`;

    return {
      draft: {
        kitName,
        summary: String(plan?.summary || "").trim(),
        defaultStyleId: String(plan?.extractedStyle?._savedNumber || "").trim(),
        characters: draftChars,
        props: draftProps,
        scenes: draftScenes,
      },
      images: refImages.slice(0, 4),
      notice,
    };
  }

  const totalChecked = countChecked();
  const toArchitectBtn = el("button", {
    type: "button",
    class: "btn" + (primary ? " btn-primary" : ""),
    disabled: totalChecked === 0,
    title: "携带已勾选的角色/道具/场景拆解与参考图，进入全屏「AI 资产构建工坊」重新生成定妆图并入库",
    onClick: () => {
      try {
        const architectSeed = buildArchitectSeed();
        ctx.go("asset-kits", { openArchitect: true, architectSeed });
      } catch (err) {
        toast(err?.message || "请先勾选至少 1 项资产");
      }
    },
  }, `✨ 去 AI 资产工坊生成定妆图 (共 ${totalChecked} 项) →`);

  const toCreateBtn = el("button", {
    type: "button",
    class: "btn",
    onClick: () => {
      const firstChar = chars.find((c) => c._checked) || chars[0];
      const firstScene = scenes.find((s) => s._checked) || scenes[0];
      const firstProp = props.find((p) => p._checked) || props[0];
      const theme = firstChar
        ? (firstChar.turnaroundPrompt || `${firstChar.name}：${firstChar.appearance}`)
        : (firstScene
            ? `${firstScene.name}：${firstScene.appearance}`
            : (firstProp ? `${firstProp.name}：${firstProp.appearance}` : ""));
      const ref = firstChar?.sourceImage || firstScene?.sourceImage || firstProp?.sourceImage || selPaths[0] || "";
      ctx.go("create", { ...(ref ? { refs: [ref] } : {}), ...(theme ? { theme } : {}) });
    },
  }, "🚀 带图去生图工作台");

  const listWrap = el("div", { class: "col", style: { gap: "10px" } });

  chars.forEach((c, idx) => {
    const chk = el("input", {
      type: "checkbox",
      checked: Boolean(c._checked),
      onChange: (e) => { c._checked = e.target.checked; renderPlan(); },
    });
    const refChk = c.sourceImage
      ? el("label", { class: "row muted", style: { gap: "4px", fontSize: "11.5px", cursor: "pointer" } },
          el("input", {
            type: "checkbox",
            checked: Boolean(c._withRef),
            onChange: (e) => { c._withRef = e.target.checked; },
          }),
          "附带原图作视觉参考"
        )
      : null;
    listWrap.append(
      el("div", { class: "rm-asset-item" + (c._checked ? "" : " is-unchecked") },
        el("div", { class: "rm-asset-item-head" },
          el("label", { class: "row", style: { gap: "6px", alignItems: "center", cursor: "pointer", fontWeight: 700 } },
            chk,
            el("span", { class: "rm-ext-badge is-char" }, `👤 独立角色 ${idx + 1}`),
            c._savedId ? el("span", { class: "rm-style-saved-tag" }, "✓ 已入库") : null
          ),
          refChk
        ),
        el("div", { class: "rm-ext-top-row" },
          c.sourceImage ? el("img", { class: "rm-ext-lead-thumb is-sm", src: localImg(c.sourceImage, 120), alt: c.name || "角色参考" }) : null,
          el("div", { class: "rm-options", style: { flex: 1 } },
            editField(c, "name", "角色名称", 1),
            editField(c, "ageGender", "年龄与定位", 1)
          )
        ),
        editField(c, "appearance", "外貌特征（五官/发型/体态）", 2),
        editField(c, "outfit", "服饰与配色", 2),
        editField(c, "turnaroundPrompt", "独立 16:9 三视图定妆提示词（仅此单一角色）", 3)
      )
    );
  });

  props.forEach((pr, idx) => {
    const chk = el("input", {
      type: "checkbox",
      checked: Boolean(pr._checked),
      onChange: (e) => { pr._checked = e.target.checked; renderPlan(); },
    });
    listWrap.append(
      el("div", { class: "rm-asset-item" + (pr._checked ? "" : " is-unchecked") },
        el("div", { class: "rm-asset-item-head" },
          el("label", { class: "row", style: { gap: "6px", alignItems: "center", cursor: "pointer", fontWeight: 700 } },
            chk,
            el("span", { class: "rm-ext-badge is-prop" }, `🔧 道具 ${idx + 1}`),
            pr._savedId ? el("span", { class: "rm-style-saved-tag" }, "✓ 已入库") : null
          )
        ),
        el("div", { class: "rm-options" },
          editField(pr, "name", "道具名称", 1),
          editField(pr, "category", "分类", 1)
        ),
        editField(pr, "appearance", "外观结构与材质描述", 2)
      )
    );
  });

  scenes.forEach((sc, idx) => {
    const chk = el("input", {
      type: "checkbox",
      checked: Boolean(sc._checked),
      onChange: (e) => { sc._checked = e.target.checked; renderPlan(); },
    });
    listWrap.append(
      el("div", { class: "rm-asset-item" + (sc._checked ? "" : " is-unchecked") },
        el("div", { class: "rm-asset-item-head" },
          el("label", { class: "row", style: { gap: "6px", alignItems: "center", cursor: "pointer", fontWeight: 700 } },
            chk,
            el("span", { class: "rm-ext-badge is-scene" }, `🏞 场景 ${idx + 1}`),
            sc._savedId ? el("span", { class: "rm-style-saved-tag" }, "✓ 已入库") : null
          )
        ),
        el("div", { class: "rm-options" },
          editField(sc, "name", "场景名称", 1),
          editField(sc, "timeOfDay", "光线与氛围", 1)
        ),
        editField(sc, "appearance", "空间布局与光影细节", 2)
      )
    );
  });

  return el("section", { class: "rm-ext-card" },
    el("div", { class: "rm-ext-card-head" },
      el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
        el("span", { class: "rm-ext-badge is-asset" }, "👤 角色与资产蓝图"),
        el("span", { class: "muted", style: { fontSize: "12px" } }, `角色 ${chars.length} · 道具 ${props.length} · 场景 ${scenes.length}`)
      )
    ),
    el("p", { class: "muted", style: { fontSize: "12px", margin: 0, lineHeight: "1.55" } },
      chars.length > 1
        ? "✓ 已按多角色独立定妆原则拆分为独立卡片。点击下方按钮将直接进入全屏「AI 资产构建工坊」，通过生图生成专属 16:9 定妆图并沉淀到资产库。"
        : "💡 资产复刻通过重新生图完成：点击下方按钮将携带已选设定与参考图，直接进入全屏「AI 资产构建工坊」生成定妆图并入库。"
    ),
    listWrap,
    el("div", { class: "rm-ext-actions" }, toArchitectBtn, toCreateBtn)
  );
}

/**
 * Renders the modular extraction result panel when plan.intent !== "note".
 */
export function renderModularExtractionPanel({
  plan,
  d,
  selPaths,
  ctx,
  refineBox,
  undoBtn,
  renderPlan,
  probeLocalImageRatio,
}) {
  const intentTitles = {
    style: "🎨 提炼结果 · 自建画风配方",
    layout: "📐 提炼结果 · 构图与图型配方",
    asset: "👤 提炼结果 · 角色与场景资产",
    custom: "✨ 自定义定向拆解结果",
  };
  const nodes = [
    el("div", { class: "rm-head-bar" },
      el("h2", null, intentTitles[plan.intent] || "✨ 拆解结果"),
      undoBtn
    ),
    refineBox,
    ...(plan.warnings || []).map((text) => el("p", { class: "rm-summary", role: "alert", style: { color: "var(--accent)" } }, text)),
    plan.summary ? el("p", { class: "rm-summary" }, plan.summary) : null,
  ].filter(Boolean);

  const rec = plan.recommendedTarget || plan.intent;

  if (plan.extractedStyle) {
    nodes.push(renderExtractedStyleCard(plan.extractedStyle, {
      selPaths, ctx, renderPlan, primary: rec === "style" || plan.intent === "style",
    }));
  }
  if (plan.extractedLayout) {
    nodes.push(renderExtractedLayoutCard(plan.extractedLayout, {
      selPaths, ctx, renderPlan, primary: rec === "layout" || plan.intent === "layout",
    }));
  }
  if (plan.extractedAssets) {
    nodes.push(renderExtractedAssetsCard(plan.extractedAssets, {
      selPaths, ctx, d, plan, renderPlan, primary: rec === "asset" || plan.intent === "asset",
    }));
  }

  // If custom mode also generated pages/copy, render them cleanly with 1-click Create handoff
  if (Array.isArray(plan.pages) && plan.pages.length > 0) {
    const pagesBox = el("section", { class: "rm-ext-card" },
      el("div", { class: "rm-ext-card-head" },
        el("span", { class: "rm-ext-badge is-note" }, `📝 图文分镜 · ${plan.pages.length} 页`)
      ),
      ...plan.pages.map((p, idx) =>
        el("div", { class: "rm-asset-item" },
          el("div", { class: "rm-slide-head" },
            el("strong", null, `第 ${idx + 1} 页`),
            plan.pages.length > 1
              ? el("button", {
                  type: "button",
                  class: "btn btn-sm",
                  style: { padding: "2px 8px", fontSize: "11.5px" },
                  onClick: () => { plan.pages.splice(idx, 1); renderPlan(); },
                }, "× 移除此页")
              : null
          ),
          editField(p, "title", "页标题", 1),
          editField(p, "subject", "画面描述", 3),
          editField(p, "copy", "画面文字", 2)
        )
      ),
      plan.title !== undefined ? editField(plan, "title", "新标题", 1) : null,
      plan.content !== undefined ? editField(plan, "content", "改写正文", 4) : null,
      el("div", { class: "rm-ext-actions" },
        el("button", {
          type: "button",
          class: "btn btn-primary",
          onClick: async (e) => {
            const btn = e.currentTarget;
            btn.disabled = true;
            try {
              const ratio = plan.extractedLayout?.ratio || (selPaths[0] ? await probeLocalImageRatio(selPaths[0]) : "3:4");
              const pages = plan.pages.map((p) => ({
                title: p.title || "",
                subject: p.subject || "",
                copy: p.copy || "",
                sourceImage: "",
                ratio: p.ratio || ratio,
                characterGuide: "",
              }));
              ctx.go("create", {
                preparedRemix: {
                  exact: false,
                  pages,
                  style: plan.extractedStyle?.traits || plan.style || "",
                  title: plan.title || "自定义复刻",
                  content: plan.content || "",
                  tags: Array.isArray(plan.tags) ? plan.tags : [],
                },
              });
            } finally {
              btn.disabled = false;
            }
          },
        }, "🚀 进入生图工作台 →")
      )
    );
    nodes.push(pagesBox);
  }

  return nodes;
}
