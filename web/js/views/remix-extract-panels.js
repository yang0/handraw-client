// 灵感复刻 · 识图核验条 & 模块化定向拆解结果面板（画风卡 / 构图图型卡 / 复用资产蓝图工作台 / 自定义组合）(#887, #899, #901)
import { api, bindLocalImgFallback, el, inkFeedback, localImg, toast } from "../api.js";
import { openMediaLightbox } from "../lightbox.js";
import { mountAssetBlueprintWorkbench } from "./asset-architect.js";

/**
 * Renders the top #1 "🔍 识图核验（AI 看到了什么）" grounding strip across all remix intents.
 * Gives users instant visual verification of what the vision model actually saw in each image,
 * with amber warning framing when groundingStatus === "warning" and a 1-click model-switch retry CTA.
 */
export function renderVisionGroundingStrip({
  plan,
  selPaths = [],
  d = null,
  onSwitchVisionModel = null,
  onRetry = null,
  onToggleCollapse = null,
}) {
  const obsList = Array.isArray(plan?.observations) ? plan.observations.filter(Boolean) : [];
  const meta = plan?.visionMeta || null;
  if (!obsList.length && !meta) return null;

  const isWarning = meta?.groundingStatus === "warning" || obsList.length === 0;
  const sentCount = Number(meta?.imageCountSent || obsList.length || selPaths.length || 0);
  const collapsed = d ? Boolean(d.groundingCollapsed && !isWarning) : false;

  const lightboxItems = obsList.map((obs, i) => {
    const idx = Number(obs.index || i + 1);
    const src = obs.sourceImage || selPaths[idx - 1] || selPaths[i] || "";
    return {
      path: src,
      thumb: src,
      title: `原图 ${idx}${obs.mainSubject ? " · " + obs.mainSubject : ""}`,
    };
  }).filter((x) => x.path);

  const badgeText = isWarning
    ? "⚠ 请核对识图是否准确"
    : `✓ 已核验 ${Math.max(obsList.length, sentCount)} 张原图`;

  const providerHint = [meta?.provider, meta?.model].filter(Boolean).join(" · ");

  const toggleBtn = !isWarning && obsList.length > 0 && onToggleCollapse
    ? el("button", {
        type: "button",
        class: "rm-grounding-link",
        onClick: () => onToggleCollapse(),
      }, collapsed ? "展开逐图所见 ▾" : "收起 ▴")
    : null;

  const switchBtn = onSwitchVisionModel
    ? el("button", {
        type: "button",
        class: "btn btn-sm rm-grounding-retry-btn",
        title: "若 AI 识别出的画面内容与你的原图不符，点击切换识图模型重新读取",
        onClick: () => onSwitchVisionModel(),
      }, "识图不准？换模型重读")
    : null;

  const retryBtn = isWarning && onRetry
    ? el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => onRetry(),
      }, "↻ 重新读图")
    : null;

  const head = el("div", { class: "rm-grounding-head" },
    el("div", { class: "rm-grounding-title-wrap" },
      el("strong", { class: "rm-grounding-title" }, "🔍 识图核验 · AI 看到了什么"),
      el("span", {
        class: "rm-grounding-badge" + (isWarning ? " is-warn" : " is-ok"),
        title: providerHint || undefined,
      }, badgeText)
    ),
    el("div", { class: "rm-grounding-acts" }, retryBtn, switchBtn, toggleBtn)
  );

  let body = null;
  if (!collapsed) {
    if (obsList.length > 0) {
      const cards = obsList.map((obs, i) => {
        const idx = Number(obs.index || i + 1);
        const src = obs.sourceImage || selPaths[idx - 1] || selPaths[i] || "";
        const lbIdx = lightboxItems.findIndex((x) => x.path === src);
        const chars = Array.isArray(obs.detectedCharacters) ? obs.detectedCharacters.filter(Boolean) : [];
        const palette = Array.isArray(obs.palette) ? obs.palette.filter(Boolean) : [];
        const styleCueList = Array.isArray(obs.styleCues)
          ? obs.styleCues.map((s) => String(s || "").trim()).filter(Boolean)
          : String(obs.styleCues || "").split(/[,，、；;]+/).map((s) => s.trim()).filter(Boolean);
        const visibleText = String(obs.visibleText || "").trim();
        const subject = String(obs.mainSubject || "").trim() || "（未返回明确画面主体，请核对）";

        const thumbNode = src
          ? el("button", {
              type: "button",
              class: "rm-obs-thumb-btn",
              title: `放大查看原图 ${idx}`,
              onClick: () => {
                if (lightboxItems.length) {
                  openMediaLightbox({ items: lightboxItems, index: Math.max(0, lbIdx), title: "识图核验 · 原图对照" });
                }
              },
            }, bindLocalImgFallback(el("img", { src: localImg(src, 120), alt: `原图 ${idx}` }), { compact: true }))
          : null;

        const pills = [];
        chars.slice(0, 3).forEach((ch) => pills.push(el("span", { class: "rm-obs-pill is-char" }, `👤 ${ch}`)));
        palette.slice(0, 4).forEach((c) => pills.push(el("span", { class: "rm-obs-pill is-palette" }, `🎨 ${c}`)));
        styleCueList.slice(0, 4).forEach((cue) => pills.push(el("span", { class: "rm-obs-pill" }, cue)));

        return el("div", { class: "rm-obs-card" },
          thumbNode,
          el("div", { class: "rm-obs-meta" },
            el("div", { class: "rm-obs-subject-row" },
              el("span", { class: "rm-obs-idx" }, `图 ${idx}`),
              el("span", { class: "rm-obs-subject" }, subject)
            ),
            visibleText
              ? el("div", { class: "rm-obs-quote", title: visibleText }, `“${visibleText}”`)
              : null,
            pills.length ? el("div", { class: "rm-obs-tags" }, ...pills) : null
          )
        );
      });
      body = el("div", { class: "rm-obs-list" }, ...cards);
    } else {
      body = el("p", { class: "rm-grounding-warn-note" },
        "当前识图模型未返回逐图观察摘要。请先对照左侧原图核验下方内容是否准确；若发现跑题，请点右上角「识图不准？换模型重读」更换多模态模型。"
      );
    }
  } else if (obsList.length > 0) {
    const previewText = obsList
      .slice(0, 2)
      .map((o, i) => `图${o.index || i + 1}：${o.mainSubject || "已识别"}`)
      .join(" ｜ ");
    body = el("div", { class: "rm-grounding-collapsed-line muted" },
      previewText + (obsList.length > 2 ? ` … 共 ${obsList.length} 张` : "")
    );
  }

  return el("section", {
    class: "rm-grounding" + (isWarning ? " is-warning" : ""),
    "aria-label": "识图核验",
  }, head, body);
}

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
        }, bindLocalImgFallback(el("img", { src: localImg(p, 96), alt: `封面候选 ${idx + 1}` }), { compact: true }))
      )
    )
  );
}

async function persistExtractedStyle(st, selPaths) {
  const name = String(st.name || "").trim() || "复刻画风";
  const traits = String(st.traits || st.traitsEn || "").trim();
  if (!traits) throw new Error("请先填写画风特征描述");
  const cover = String(st.coverImage || selPaths[0] || "").trim();
  if (!cover) throw new Error("请先选择至少 1 张原图作为画风封面，再存入「我的画风」");
  const images = [cover, ...selPaths.filter((p) => p && p !== cover)].slice(0, 5);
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
    requireCover: true,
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
        onClick: () => ctx.go("atlas", { tab: "styles", group: "__mine" }),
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
      cover ? bindLocalImgFallback(el("img", { class: "rm-ext-lead-thumb", src: localImg(cover, 160), alt: "画风封面" }), { compact: true }) : null,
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
        onClick: () => ctx.go("atlas", { tab: "layouts", group: "mine" }),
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
      cover ? bindLocalImgFallback(el("img", { class: "rm-ext-lead-thumb", src: localImg(cover, 160), alt: "构图参考" }), { compact: true }) : null,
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

function buildInitialAssetDraft(ea, { d, plan }) {
  const chars = Array.isArray(ea?.characters) ? ea.characters : [];
  const props = Array.isArray(ea?.props) ? ea.props : [];
  const scenes = Array.isArray(ea?.scenes) ? ea.scenes : [];

  const cleanTitle = String(d?.title || "").trim()
    .replace(/#[^\s#]+/g, "")
    .replace(/^[\s【\[「『（(《]+|[\s】\]」』）)》!！?？。.,，:：-]+$/g, "")
    .slice(0, 18);
  const leadName = chars[0]?.name || scenes[0]?.name || props[0]?.name || "";
  const kitName = cleanTitle || (leadName ? `${leadName} · 复刻资产库` : "灵感复刻资产库");

  const draftChars = chars.map((c, idx) => {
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
      portraitView: "three_view",
      refImage: String(c.sourceImage || "").trim(),
      selected: true,
      scope: "core",
    };
  });

  const draftProps = props.map((pr, idx) => ({
    tempId: `rm_pr_${idx + 1}`,
    name: String(pr.name || "").trim() || `道具 ${idx + 1}`,
    description: [
      pr.category ? `分类：${pr.category}` : "",
      String(pr.appearance || "").trim(),
    ].filter(Boolean).join("；"),
    ratio: "1:1",
    refImage: String(pr.sourceImage || "").trim(),
    selected: true,
  }));

  const draftScenes = scenes.map((sc, idx) => ({
    tempId: `rm_sc_${idx + 1}`,
    name: String(sc.name || "").trim() || `场景 ${idx + 1}`,
    description: [
      sc.timeOfDay ? `光线：${sc.timeOfDay}` : "",
      sc.mood ? `氛围：${sc.mood}` : "",
      String(sc.appearance || "").trim(),
    ].filter(Boolean).join("；"),
    ratio: "16:9",
    refImage: String(sc.sourceImage || "").trim(),
    selected: true,
  }));

  return {
    kitName,
    summary: String(plan?.summary || "").trim(),
    defaultStyleId: String(plan?.extractedStyle?._savedNumber || "").trim(),
    characters: draftChars,
    props: draftProps,
    scenes: draftScenes,
  };
}

function resolveModularPrimaryTarget(plan) {
  const intent = plan?.intent || "custom";
  if (intent === "asset" && plan?.extractedAssets) return "asset";
  if (intent === "style" && plan?.extractedStyle) return "style";
  if (intent === "layout" && plan?.extractedLayout) return "layout";
  const hasPages = Array.isArray(plan?.pages) && plan.pages.length > 0;
  const rec = plan?.recommendedTarget || "";
  if (rec === "create" && hasPages) return "create";
  if (rec === "asset" && plan?.extractedAssets) return "asset";
  if (rec === "style" && plan?.extractedStyle) return "style";
  if (rec === "layout" && plan?.extractedLayout) return "layout";
  if (hasPages) return "create";
  if (plan?.extractedAssets) return "asset";
  if (plan?.extractedStyle) return "style";
  if (plan?.extractedLayout) return "layout";
  return "";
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
  onSwitchVisionModel,
  onRetry,
  registerCleanup,
}) {
  const intentTitles = {
    style: "🎨 提炼结果 · 自建画风配方",
    layout: "📐 提炼结果 · 构图与图型配方",
    asset: "👤 提炼结果 · 角色与场景资产",
    custom: "✨ 自定义定向拆解结果",
  };
  const groundingStrip = renderVisionGroundingStrip({
    plan,
    selPaths,
    d,
    onSwitchVisionModel,
    onRetry,
    onToggleCollapse: () => {
      d.groundingCollapsed = !d.groundingCollapsed;
      renderPlan();
    },
  });
  const nodes = [
    el("div", { class: "rm-head-bar" },
      el("h2", null, intentTitles[plan.intent] || "✨ 拆解结果"),
      undoBtn
    ),
    groundingStrip,
    ...(plan.warnings || []).map((text) => el("p", { class: "rm-summary rm-warning-note", role: "alert" }, text)),
    plan.summary ? el("p", { class: "rm-summary" }, plan.summary) : null,
  ].filter(Boolean);

  const primaryTarget = resolveModularPrimaryTarget(plan);

  if (plan.extractedStyle) {
    nodes.push(renderExtractedStyleCard(plan.extractedStyle, {
      selPaths, ctx, renderPlan, primary: primaryTarget === "style",
    }));
  }
  if (plan.extractedLayout) {
    nodes.push(renderExtractedLayoutCard(plan.extractedLayout, {
      selPaths, ctx, renderPlan, primary: primaryTarget === "layout",
    }));
  }
  if (plan.extractedAssets) {
    const initialDraft = plan._assetWorkbenchDraft || buildInitialAssetDraft(plan.extractedAssets, { d, plan });
    if (plan.extractedStyle?._savedNumber && !initialDraft.defaultStyleId) {
      initialDraft.defaultStyleId = plan.extractedStyle._savedNumber;
    }
    const wbHost = el("div", { class: "rm-abw-host" });
    const wbHandle = mountAssetBlueprintWorkbench(wbHost, {
      initialDraft,
      ctx,
      styles: null,
      primary: primaryTarget === "asset",
      onDraftChange: (nextDraft) => {
        if (nextDraft) plan._assetWorkbenchDraft = nextDraft;
      },
      onFallbackCreate: () => {
        const curDraft = wbHandle?.getDraft?.() || plan._assetWorkbenchDraft || initialDraft;
        const chars = Array.isArray(curDraft?.characters) ? curDraft.characters : [];
        const scenes = Array.isArray(curDraft?.scenes) ? curDraft.scenes : [];
        const props = Array.isArray(curDraft?.props) ? curDraft.props : [];
        const firstChar = chars.find((c) => c.selected !== false) || chars[0];
        const firstScene = scenes.find((s) => s.selected !== false) || scenes[0];
        const firstProp = props.find((p) => p.selected !== false) || props[0];
        const theme = firstChar
          ? (firstChar.appearance || `${firstChar.name}：${firstChar.baseFeatures || ""}`)
          : (firstScene
              ? `${firstScene.name}：${firstScene.description || ""}`
              : (firstProp ? `${firstProp.name}：${firstProp.description || ""}` : ""));
        const ref = firstChar?.refImage || firstScene?.refImage || firstProp?.refImage || selPaths[0] || "";
        ctx.go("create", { ...(ref ? { refs: [ref] } : {}), ...(theme ? { theme } : {}) });
      },
    });
    if (typeof registerCleanup === "function") {
      registerCleanup(() => wbHandle?.dispose?.());
    }
    nodes.push(wbHost);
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
          class: "btn" + (primaryTarget === "create" ? " btn-primary" : ""),
          onClick: async (e) => {
            const btn = e.currentTarget;
            btn.disabled = true;
            try {
              const ratio = plan.extractedLayout?.ratio || (selPaths[0] ? await probeLocalImageRatio(selPaths[0]) : "3:4");
              const pages = plan.pages.map((p) => {
                const srcs = Array.isArray(p.sourceImages) && p.sourceImages.length
                  ? p.sourceImages
                  : (p.sourceImage ? [p.sourceImage] : (selPaths.length ? [...selPaths] : []));
                const refMode = p.refMode || (srcs.length ? "style_ref" : "text_only");
                const srcIndices = Array.isArray(p.sourceImageIndices) && p.sourceImageIndices.length
                  ? p.sourceImageIndices
                  : srcs.map((sp) => selPaths.indexOf(sp) + 1).filter((n) => n > 0);
                return {
                  title: p.title || "",
                  subject: p.subject || "",
                  copy: p.copy || "",
                  sourceImage: srcs[0] || "",
                  sourceImages: srcs,
                  sourceImageIndices: srcIndices,
                  refMode,
                  ratio: p.ratio || ratio,
                  characterGuide: "",
                };
              });
              const hasRefs = pages.some((p) => p.refMode !== "text_only" && p.sourceImages.length > 0);
              const fidelityMode = hasRefs ? "style_ref" : "inspire";
              const refMode = hasRefs ? "style_ref" : "text_only";
              ctx.go("create", {
                preparedRemix: {
                  fidelityMode,
                  refMode,
                  exact: false,
                  sourceImages: [...selPaths],
                  pages,
                  style: plan.extractedStyle?.traits || plan.style || "",
                  styleName: plan.extractedStyle?.name || plan.styleName || "",
                  title: plan.title || "自定义复刻",
                  content: plan.content || "",
                  tags: Array.isArray(plan.tags) ? plan.tags : [],
                  characters: Array.isArray(plan.characters) ? plan.characters : [],
                  observations: Array.isArray(plan.observations) ? plan.observations : [],
                  visionMeta: plan.visionMeta || null,
                  savedStyle: plan.extractedStyle?._savedNumber
                    ? {
                        docId: plan.extractedStyle._savedDocId || "",
                        number: plan.extractedStyle._savedNumber,
                        name: plan.extractedStyle.name || "",
                        traits: plan.extractedStyle.traits || "",
                        traitsEn: plan.extractedStyle.traitsEn || plan.extractedStyle.traits || "",
                        tags: Array.isArray(plan.extractedStyle.tags) ? [...plan.extractedStyle.tags] : [],
                      }
                    : null,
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

  // Collapsible AI Refine footer dock (skipped in standalone asset mode where workbench embeds its own AI tweak drawer)
  if (refineBox && plan.intent !== "asset") {
    let refineOpen = Boolean(d.refineOpen || d.refineStatus || d.refineError);
    const refineWrap = el("div", { class: "rm-mod-refine-body", hidden: !refineOpen }, refineBox);
    const toggleBtn = el("button", {
      type: "button",
      class: "btn btn-sm rm-refine-toggle-btn" + (refineOpen ? " is-open" : ""),
      "aria-expanded": String(refineOpen),
      onClick: () => {
        refineOpen = !refineOpen;
        d.refineOpen = refineOpen;
        refineWrap.hidden = !refineOpen;
        toggleBtn.classList.toggle("is-open", refineOpen);
        toggleBtn.setAttribute("aria-expanded", String(refineOpen));
        toggleBtn.textContent = refineOpen ? "✨ 收起 AI 精修 ▴" : "✨ AI 辅助精修 ▾";
      },
    }, refineOpen ? "✨ 收起 AI 精修 ▴" : "✨ AI 辅助精修 ▾");
    nodes.push(
      el("div", { class: "rm-mod-refine-dock" },
        toggleBtn,
        refineWrap
      )
    );
  }

  return nodes;
}
