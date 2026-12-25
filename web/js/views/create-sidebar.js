import { studioGalleryButton } from "./studio-gallery.js";
import { clear, el, inkFeedback, pulseAnchor, toast } from "../api.js";
import {
  DEFAULT_MOODS,
  RATIOS,
  SC021_PLAYSTYLES,
  WHITESPACE_OPTIONS,
  choices,
  clampXhsPageCount,
  createInlineResourceBrowser,
  createXhsPageCountControl,
  field,
  isComicStoryboardLayout,
  isLogoLayout,
  resourceId,
  resourceName,
  resourceThumbUrl,
  validRatio,
} from "./studio-controls.js";

const MODE_OPTIONS = [
  ["graphic-text", "图文"],
  ["pure-image", "纯图"],
  ["poster", "海报"],
];

const MODE_LABELS = {
  "graphic-text": "图文",
  "pure-image": "纯图",
  poster: "海报",
};

const WHITESPACE_LABELS = {
  normal: "正常",
  moderate: "适中",
  high: "大量",
};

const RATIO_GLYPH_SIZES = {
  "3:4": [10, 13],
  "1:1": [12, 12],
  "4:3": [13, 10],
  "16:9": [15, 9],
  "9:16": [8, 14],
  "2.35:1": [16, 7],
};

function moodTokens(raw) {
  return String(raw || "")
    .split(/[,，、\s]+/)
    .map((s) => s.trim())
    .filter(Boolean);
}

/**
 * Redesigned Create Studio sidebar & image-linked active-parameter tray (#456, #474):
 * - Left pane: purely global 4-Tab visual gallery (画风 / 图型 / 主题色 / 其他参数)
 *   + bottom pinned default specs (画幅 / 创作模式 / 分辨率)
 * - Right composer top tray: single source of truth for active parameters, automatically
 *   linked to the selected image (per-image ratio / layout / displayCopy / comic toggles)
 *   plus global style / color / other params.
 */
export function createStudioSidebar(state, catalog, opts = {}) {
  const {
    onChange = () => {},
    onColorToggle = () => {},
    onResolutionChange = () => {},
    onDirectCountChange = () => {},
    onXhsPageCountChange = () => {},
    onXhsAnchorChange = () => {},
    recSel = null,
    getRecipes = () => [],
    canShowRedraw = () => false,
    resHintSlot = null,
    getActiveSlotContext = () => null,
    onPickSlotLayout = null,
    onClearSlotLayout = null,
    onSetSlotRatio = null,
    onSetSlotDisplayCopy = null,
    onToggleSlotComic = null,
  } = opts;

  const styles = Array.isArray(catalog?.styles) ? catalog.styles : [];
  const layouts = Array.isArray(catalog?.layouts) ? catalog.layouts : [];
  const colors = Array.isArray(catalog?.colors) ? catalog.colors : [];
  const tones = Array.isArray(catalog?.tones) ? catalog.tones : [];

  state.mode = state.mode === "pure" ? "pure-image" : (state.mode || "graphic-text");
  state.fusion = state.fusion ?? Boolean(state.style2);
  if (state.comicNarration === undefined) state.comicNarration = true;
  if (state.comicBubble === undefined) state.comicBubble = true;
  if (state.colorEnabled === undefined) state.colorEnabled = true;

  const isLogoSelected = () => isLogoLayout(state.layout, layouts);
  if (isLogoSelected()) state.mode = "pure-image";

  const isColorEnabled = () => state.colorEnabled !== false;
  const activeColorId = () => (isColorEnabled() ? (state.color || "") : "");

  let activeTab = "style"; // style | layout | color | other
  let fusionSlot = "primary"; // primary | secondary
  let directMode = false;
  let pixelLockMode = false;
  let xhsMode = Boolean(state.xhsSuite && !state.directPrompt);
  let customRatioOpen = false;
  let recPreview = { style1: "", style2: "", layout: "", layoutHint: "", color: "" };

  const notify = () => {
    sync();
    onChange();
  };

  function flashEl(node) {
    if (!node) return;
    node.classList.remove("is-spec-flash");
    void node.offsetWidth;
    node.classList.add("is-spec-flash");
    setTimeout(() => node.classList.remove("is-spec-flash"), 700);
  }

  // ---------- 1. Top 4-Tab Header ----------
  const TAB_DEFS = [
    { id: "style", label: "画风" },
    { id: "layout", label: "图型" },
    { id: "color", label: "主题色" },
    { id: "other", label: "其他参数" },
  ];

  const tabBtns = new Map();
  const tabBadges = new Map();
  const tabBar = el("div", {
    class: "sc-side-tabs",
    role: "tablist",
    "aria-label": "生图参数分类",
  });

  TAB_DEFS.forEach((def, idx) => {
    const badge = el("span", { class: "sc-side-tab-badge hidden", "aria-hidden": "true" });
    const btn = el("button", {
      type: "button",
      role: "tab",
      id: `sc-side-tab-${def.id}`,
      class: "sc-side-tab",
      "aria-selected": String(def.id === activeTab),
      "aria-controls": `sc-side-panel-${def.id}`,
      tabindex: def.id === activeTab ? "0" : "-1",
      onClick: () => switchTab(def.id),
      onKeydown: (e) => {
        if (e.key === "ArrowRight" || e.key === "ArrowLeft" || e.key === "Home" || e.key === "End") {
          e.preventDefault();
          let nextIdx = idx;
          if (e.key === "ArrowRight") nextIdx = (idx + 1) % TAB_DEFS.length;
          else if (e.key === "ArrowLeft") nextIdx = (idx - 1 + TAB_DEFS.length) % TAB_DEFS.length;
          else if (e.key === "Home") nextIdx = 0;
          else if (e.key === "End") nextIdx = TAB_DEFS.length - 1;
          const targetId = TAB_DEFS[nextIdx].id;
          switchTab(targetId);
          tabBtns.get(targetId)?.focus();
        }
      },
    }, el("span", { class: "sc-side-tab-label" }, def.label), badge);
    tabBtns.set(def.id, btn);
    tabBadges.set(def.id, badge);
    tabBar.appendChild(btn);
  });

  // ---------- 2. Tab Panels ----------
  // 2A. Style Tab (Inline visual gallery + optional Dual-Style Fusion bar)
  const fusionToggleBtn = el("button", {
    type: "button",
    class: "btn btn-sm sc-fusion-toggle",
    title: "开启双画风融合：分别指定角色主画风与场景画风",
    "aria-pressed": String(Boolean(state.fusion)),
    onClick: () => {
      state.fusion = !state.fusion;
      if (!state.fusion) {
        fusionSlot = "primary";
      } else if (state.style && !state.style2) {
        fusionSlot = "secondary";
      }
      notify();
    },
  }, "双画风");

  const slotPrimaryLabel = el("span", { class: "sc-fusion-slot-val" }, "未选");
  const slotSecondaryLabel = el("span", { class: "sc-fusion-slot-val" }, "未选");

  const slotPrimaryBtn = el("button", {
    type: "button",
    class: "sc-fusion-slot-btn is-active",
    onClick: () => {
      fusionSlot = "primary";
      syncFusionBar();
      styleBrowser.syncSelection();
    },
  }, el("small", null, "角色画风"), slotPrimaryLabel);

  const slotSecondaryBtn = el("button", {
    type: "button",
    class: "sc-fusion-slot-btn",
    onClick: () => {
      fusionSlot = "secondary";
      syncFusionBar();
      styleBrowser.syncSelection();
    },
  }, el("small", null, "场景画风"), slotSecondaryLabel);

  const fusionSubHeader = el("div", { class: "sc-fusion-subbar hidden" },
    el("div", { class: "sc-fusion-slots" }, slotPrimaryBtn, slotSecondaryBtn),
    el("span", { class: "sc-fusion-hint muted" }, "点上方槽位，再点击下方画风卡片填入")
  );

  function syncFusionBar() {
    const on = Boolean(state.fusion);
    fusionToggleBtn.classList.toggle("is-active", on);
    fusionToggleBtn.setAttribute("aria-pressed", String(on));
    fusionSubHeader.classList.toggle("hidden", !on);
    if (!on) return;
    slotPrimaryBtn.classList.toggle("is-active", fusionSlot === "primary");
    slotSecondaryBtn.classList.toggle("is-active", fusionSlot === "secondary");
    const s1 = styles.find((x) => resourceId(x) === state.style);
    const s2 = styles.find((x) => resourceId(x) === state.style2);
    slotPrimaryLabel.textContent = s1 ? resourceName(s1) : (state.style || "点击下方选择");
    slotSecondaryLabel.textContent = s2 ? resourceName(s2) : (state.style2 || "点击下方选择");
  }

  const styleBrowser = createInlineResourceBrowser({
    title: "画风",
    kind: "style",
    createKind: "style",
    items: styles,
    allowRandom: true,
    thumbRatio: "3 / 4",
    toolbarExtra: fusionToggleBtn,
    subHeader: fusionSubHeader,
    getSelection: () => ({
      primary: state.style || "",
      secondary: state.fusion ? (state.style2 || "") : "",
      activeSlot: state.fusion ? fusionSlot : "primary",
      fusion: Boolean(state.fusion),
      recommended: recPreview.style1,
      recommended2: state.fusion ? recPreview.style2 : "",
      disabled: pixelLockMode,
      disabledMessage: "🎯 原样精仿已 1:1 锁定原图画风与笔触（如需换画风请在右侧横幅切为「借风重做」或「自由发挥」）",
    }),
    onSelect: (id) => {
      if (pixelLockMode) return;
      if (state.fusion && fusionSlot === "secondary") {
        state.style2 = state.style2 === id ? "" : id;
      } else {
        const next = state.style === id ? "" : id;
        state.style = next;
        if (state.fusion && next && !state.style2) {
          fusionSlot = "secondary";
        }
      }
      notify();
    },
  });

  // 2B. Layout Tab (Inline visual gallery + conditional SC-021 / SC-022 / comic strip)
  const sc021Btns = el("div", { class: "studio-chip-row" });
  SC021_PLAYSTYLES.forEach((play) => {
    sc021Btns.appendChild(el("button", {
      type: "button",
      class: "btn btn-sm",
      dataset: { sc021: play },
      onClick: () => {
        state.sc021Type = play;
        notify();
      },
    }, play));
  });
  const sc021Wrap = el("div", { class: "studio-special-row hidden" },
    el("span", { class: "studio-row-label" }, "SC-021 玩法"),
    sc021Btns
  );

  const sc022NameIn = el("input", { class: "input", value: state.sc022Name || "", placeholder: "如：林小满" });
  const sc022PinyinIn = el("input", { class: "input", value: state.sc022Pinyin || "", placeholder: "如：Lin Xiaoman" });
  sc022NameIn.addEventListener("input", () => { state.sc022Name = sc022NameIn.value; notify(); });
  sc022PinyinIn.addEventListener("input", () => { state.sc022Pinyin = sc022PinyinIn.value; notify(); });
  const sc022Wrap = el("div", { class: "studio-special-row hidden" },
    field("SC-022 姓名", sc022NameIn),
    field("SC-022 拼音", sc022PinyinIn)
  );

  const comicNarrationChk = el("input", { type: "checkbox", checked: state.comicNarration !== false });
  const comicBubbleChk = el("input", { type: "checkbox", checked: state.comicBubble !== false });
  comicNarrationChk.addEventListener("change", () => { state.comicNarration = comicNarrationChk.checked; notify(); });
  comicBubbleChk.addEventListener("change", () => { state.comicBubble = comicBubbleChk.checked; notify(); });
  const comicWrap = el("div", { class: "studio-special-row hidden" },
    el("span", { class: "studio-row-label" }, "漫画分镜"),
    el("div", { class: "studio-chip-row", style: { gap: "12px", alignItems: "center" } },
      el("label", {
        class: "row",
        style: { gap: "5px", alignItems: "center", fontSize: "12px", cursor: "pointer", userSelect: "none" },
        title: "勾选后拼接关键词：【在图片上方或底部有清晰的旁白陈述】",
      }, comicNarrationChk, el("span", null, "旁白陈述")),
      el("label", {
        class: "row",
        style: { gap: "5px", alignItems: "center", fontSize: "12px", cursor: "pointer", userSelect: "none" },
        title: "勾选后拼接关键词：【气泡文字清晰】",
      }, comicBubbleChk, el("span", null, "气泡文字"))
    )
  );

  const layoutSpecialBox = el("div", { class: "sc-layout-special-box hidden" }, sc021Wrap, sc022Wrap, comicWrap);

  function syncSpecialLayoutFields() {
    const is021 = state.layout === "SC-021";
    const is022 = state.layout === "SC-022";
    const isComic = isComicStoryboardLayout(state.layout, layouts);
    sc021Wrap.classList.toggle("hidden", !is021);
    sc022Wrap.classList.toggle("hidden", !is022);
    comicWrap.classList.toggle("hidden", !isComic);
    layoutSpecialBox.classList.toggle("hidden", !(is021 || is022 || isComic));
    if (isComic) {
      comicNarrationChk.checked = state.comicNarration !== false;
      comicBubbleChk.checked = state.comicBubble !== false;
    }
    if (is021) {
      if (!state.sc021Type) state.sc021Type = SC021_PLAYSTYLES[0];
      sc021Btns.querySelectorAll("button").forEach((b) => {
        const on = b.dataset.sc021 === state.sc021Type;
        b.className = "btn btn-sm" + (on ? " btn-primary" : "");
        b.setAttribute("aria-pressed", String(on));
      });
    }
    sc022NameIn.value = state.sc022Name || "";
    sc022PinyinIn.value = state.sc022Pinyin || "";
  }

  const layoutBrowser = createInlineResourceBrowser({
    title: "图型",
    kind: "layout",
    createKind: "layout",
    items: layouts,
    allowRandom: false,
    thumbRatio: "3 / 4",
    subHeader: layoutSpecialBox,
    getSelection: () => ({
      primary: state.layout || "",
      recommended: recPreview.layout,
      disabled: pixelLockMode,
      disabledMessage: "🎯 原样精仿已 1:1 锁定原图构图与版式（如需换图型请在右侧横幅切为「借风重做」或「自由发挥」）",
    }),
    onSelect: (id) => {
      if (pixelLockMode) return;
      const next = state.layout === id ? "" : id;
      state.layout = next;
      if (isLogoLayout(next, layouts) && state.mode !== "pure-image") {
        state.mode = "pure-image";
        inkFeedback("Logo 图型已切纯图", { icon: "spark" });
      }
      notify();
    },
  });

  // 2C. Color Tab (Inline visual gallery + Enable/Disable color toggle)
  const colorToggleBtn = el("button", {
    type: "button",
    class: "sc-color-switch-btn",
    role: "switch",
    "aria-checked": String(isColorEnabled()),
    title: "关闭后 AI 规划将跳过主题色推荐，完全由画风自由发挥",
    onClick: () => {
      state.colorEnabled = !isColorEnabled();
      onColorToggle(state.colorEnabled);
      notify();
    },
  },
    el("span", { class: "sc-color-switch-track" }, el("span", { class: "sc-color-switch-knob" })),
    el("span", { class: "sc-color-switch-label" }, "启用")
  );

  function syncColorSwitch() {
    const on = isColorEnabled();
    colorToggleBtn.classList.toggle("is-on", on);
    colorToggleBtn.setAttribute("aria-checked", String(on));
    const lbl = colorToggleBtn.querySelector(".sc-color-switch-label");
    if (lbl) lbl.textContent = on ? "启用" : "已关闭";
  }

  const colorBrowser = createInlineResourceBrowser({
    title: "主题色",
    kind: "color",
    items: colors,
    allowRandom: true,
    thumbRatio: "auto",
    toolbarExtra: colorToggleBtn,
    getSelection: () => ({
      primary: isColorEnabled() ? (state.color || "") : "",
      recommended: isColorEnabled() ? recPreview.color : "",
      disabled: !isColorEnabled(),
      disabledMessage: "已关闭主题色，AI 规划将跳过配色（点击右上角开关可重新启用）",
    }),
    onSelect: (id) => {
      if (!isColorEnabled()) return;
      state.color = state.color === id ? "" : id;
      notify();
    },
  });

  // 2D. Other Parameters Tab (Clean grouped sections; recipes moved to header, mode moved to footer, redraw moved to composer)
  const xhsPageCountCtrl = createXhsPageCountControl({
    value: state.xhsPageCount || 4,
    compact: true,
    onChange: (nextCount) => {
      state.xhsPageCount = clampXhsPageCount(nextCount);
      onXhsPageCountChange(state.xhsPageCount);
      syncActiveParamsBar();
      syncTabIndicators();
    },
  });

  const xhsAnchorChk = el("input", { type: "checkbox", checked: state.coverVisualAnchor !== false });
  xhsAnchorChk.addEventListener("change", () => {
    state.coverVisualAnchor = xhsAnchorChk.checked;
    onXhsAnchorChange(state.coverVisualAnchor);
    syncActiveParamsBar();
  });
  const xhsSection = el("div", { class: "sc-other-group sc-xhs-group hidden" },
    el("div", { class: "sc-other-group-title" }, "📕 小红书成套图文"),
    field("套图张数（支持 2–18 张）", xhsPageCountCtrl.el),
    el("label", {
      class: "row sc-other-check",
      title: "先渲染 P1 封面成片，再将 P1 实图作为版式与画风锚点自动驱动 P2..Pn，大幅减少多页风格漂移",
    }, xhsAnchorChk, el("span", null, "🔗 首图成片视觉锚定（先出封面再锚定内页）"))
  );

  const toneBrowser = createInlineResourceBrowser({
    title: "影调",
    kind: "tone",
    items: tones,
    compact: true,
    showSearch: false,
    showCategories: false,
    thumbRatio: "4 / 3",
    getSelection: () => ({
      primary: state.tone || "",
    }),
    onSelect: (id) => {
      state.tone = state.tone === id ? "" : id;
      notify();
    },
  });

  const moodInput = el("input", {
    class: "input",
    value: state.mood || "",
    placeholder: "情绪词用中文逗号分隔，如：治愈，诗意",
  });
  const moodChipsWrap = el("div", { class: "studio-chip-row" });
  DEFAULT_MOODS.forEach((m) => {
    moodChipsWrap.appendChild(el("button", {
      type: "button",
      class: "btn btn-sm studio-chip-btn",
      dataset: { mood: m },
      onClick: () => {
        const cur = moodTokens(state.mood);
        const next = cur.includes(m) ? cur.filter((x) => x !== m) : [...cur, m];
        state.mood = next.join("，");
        moodInput.value = state.mood;
        notify();
      },
    }, m));
  });
  moodInput.addEventListener("input", () => {
    state.mood = moodInput.value;
    notify();
  });

  function syncMoodChips() {
    const cur = new Set(moodTokens(state.mood));
    moodChipsWrap.querySelectorAll("button").forEach((b) => {
      const on = cur.has(b.dataset.mood);
      b.className = "btn btn-sm studio-chip-btn" + (on ? " btn-primary" : "");
      b.setAttribute("aria-pressed", String(on));
    });
  }

  const whitespaceChoices = choices("留白", WHITESPACE_OPTIONS, state.whitespace || "", (v) => {
    state.whitespace = v;
    notify();
  }, { inline: true });

  const audienceInput = el("input", { class: "input", value: state.audience || "", placeholder: "例如：手账爱好者、都市白领" });
  const businessInput = el("input", { class: "input", value: state.businessScene || "", placeholder: "例如：小红书图文封面" });
  const extraInput = el("textarea", { class: "textarea", rows: "2", value: state.extra || "", placeholder: "需要保留或避免的画面细节" });
  for (const [inp, key] of [[audienceInput, "audience"], [businessInput, "businessScene"], [extraInput, "extra"]]) {
    inp.addEventListener("input", () => {
      state[key] = inp.value;
      notify();
    });
  }

  const otherPanel = el("div", { class: "sc-other-panel" },
    xhsSection,
    el("div", { class: "sc-other-group" },
      el("div", { class: "sc-other-group-title" }, "影调"),
      toneBrowser.node
    ),
    el("div", { class: "sc-other-group" },
      el("div", { class: "sc-other-group-title" }, "情绪氛围"),
      moodInput,
      moodChipsWrap
    ),
    el("div", { class: "sc-other-group" },
      whitespaceChoices,
      el("div", { class: "studio-more-row" }, el("span", { class: "studio-row-label" }, "目标受众"), audienceInput),
      el("div", { class: "studio-more-row" }, el("span", { class: "studio-row-label" }, "业务场景"), businessInput),
      field("补充要求", extraInput)
    )
  );

  // Wrap each tab panel
  const panels = {
    style: el("div", { id: "sc-side-panel-style", class: "sc-side-panel", role: "tabpanel", "aria-labelledby": "sc-side-tab-style" }, styleBrowser.node),
    layout: el("div", { id: "sc-side-panel-layout", class: "sc-side-panel hidden", role: "tabpanel", "aria-labelledby": "sc-side-tab-layout" }, layoutBrowser.node),
    color: el("div", { id: "sc-side-panel-color", class: "sc-side-panel hidden", role: "tabpanel", "aria-labelledby": "sc-side-tab-color" }, colorBrowser.node),
    other: el("div", { id: "sc-side-panel-other", class: "sc-side-panel hidden", role: "tabpanel", "aria-labelledby": "sc-side-tab-other" }, otherPanel),
  };

  // Direct Prompt Mode pane (replaces 4-tab gallery while keeping pinned footer intact)
  const directCountInput = el("input", {
    type: "number",
    class: "input",
    min: "1",
    max: "20",
    value: String(Math.max(1, Math.min(20, Number(state.directCount) || 1))),
    style: { width: "58px", padding: "3px 6px", fontSize: "12px", textAlign: "center" },
    title: "自由输入生成张数（1~20 张）",
    "aria-label": "自定义生成张数",
  });
  const directCountChoices = choices("生成张数", [["1", "1 张"], ["2", "2 张"], ["4", "4 张"]], String(state.directCount || 1), (v) => {
    state.directCount = Math.max(1, Math.min(20, Number(v) || 1));
    directCountInput.value = String(state.directCount);
    onDirectCountChange(state.directCount);
    syncActiveParamsBar();
  }, { inline: true });
  directCountInput.addEventListener("change", () => {
    state.directCount = Math.max(1, Math.min(20, Math.round(Number(directCountInput.value) || 1)));
    directCountInput.value = String(state.directCount);
    directCountChoices.sync(String(state.directCount));
    onDirectCountChange(state.directCount);
    syncActiveParamsBar();
  });

  const directPanel = el("div", { class: "sc-direct-panel hidden" },
    el("div", { class: "direct-mode-callout" },
      el("strong", null, "⚡ 提示词直出模式"),
      el("span", null, "跳过手绘 Skill 与 AI 规划，将你的完整提示词原样发给生图模型，适合外部采集或 Midjourney / GPT 等通用提示词直接出图。")
    ),
    el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
      directCountChoices,
      el("span", { class: "muted", style: { fontSize: "11.5px" } }, "自填"),
      directCountInput,
      el("span", { class: "muted", style: { fontSize: "11.5px" } }, "张")
    )
  );

  const sideBody = el("div", { class: "sc-side-body" },
    panels.style,
    panels.layout,
    panels.color,
    panels.other,
    directPanel
  );

  const scrollTopBtn = el("button", {
    type: "button",
    class: "sc-side-scroll-top",
    title: "回到顶部",
    "aria-label": "回到左侧栏顶部",
    onClick: () => {
      const reduced = typeof window !== "undefined" && window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
      sideBody.scrollTo({ top: 0, behavior: reduced ? "auto" : "smooth" });
    },
  }, "↑");

  const sideBodyWrap = el("div", { class: "sc-side-body-wrap" }, sideBody, scrollTopBtn);

  let scrollIdleTimer = null;
  function syncSideScrollState() {
    const top = sideBody.scrollTop || 0;
    sideBodyWrap.classList.toggle("has-scroll-top", top > 6);
    scrollTopBtn.classList.toggle("is-visible", top > 320);
  }
  sideBody.addEventListener("scroll", () => {
    sideBody.classList.add("is-scrolling");
    syncSideScrollState();
    clearTimeout(scrollIdleTimer);
    scrollIdleTimer = setTimeout(() => {
      sideBody.classList.remove("is-scrolling");
    }, 750);
  }, { passive: true });

  styleBrowser.setScrollRoot(sideBody);
  layoutBrowser.setScrollRoot(sideBody);
  colorBrowser.setScrollRoot(sideBody);
  toneBrowser.setScrollRoot(sideBody);

  // ---------- 3. Bottom Pinned Spec Footer (Row 1: 画幅, Row 2: 创作模式 + 分辨率) ----------
  const ratioPresetsWrap = el("div", { class: "sc-ratio-pills", role: "group", "aria-label": "常用画幅比例" });
  const customRatioInput = el("input", {
    class: "input sc-ratio-custom-input",
    value: state.ratio || "3:4",
    placeholder: "宽:高 如 3:4",
    pattern: "[0-9]+(?:\\.[0-9]+)?:[0-9]+(?:\\.[0-9]+)?",
    spellcheck: "false",
    "aria-label": "自定义画幅比例",
  });
  const customRatioBox = el("div", { class: "sc-ratio-custom-row hidden" },
    el("span", { class: "muted", style: { fontSize: "11.5px" } }, "自定义比例"),
    customRatioInput
  );

  const customRatioToggleBtn = el("button", {
    type: "button",
    class: "sc-ratio-pill is-custom",
    title: "填写自定义宽:高比例",
    onClick: () => {
      customRatioOpen = !customRatioOpen;
      syncRatioBar();
      if (customRatioOpen) customRatioInput.focus();
    },
  }, "自定义");

  RATIOS.forEach(([val, name]) => {
    const [gw, gh] = RATIO_GLYPH_SIZES[val] || [11, 11];
    const glyph = el("span", {
      class: "sc-ratio-glyph",
      "aria-hidden": "true",
      style: { width: `${gw}px`, height: `${gh}px` },
    });
    const btn = el("button", {
      type: "button",
      class: "sc-ratio-pill",
      dataset: { ratio: val },
      title: `${name} (${val})`,
      "aria-pressed": String(val === (state.ratio || "3:4")),
      onClick: () => {
        state.ratio = val;
        customRatioOpen = false;
        customRatioInput.value = val;
        customRatioInput.setCustomValidity("");
        notify();
      },
    }, glyph, el("span", null, val));
    ratioPresetsWrap.appendChild(btn);
  });
  ratioPresetsWrap.appendChild(customRatioToggleBtn);

  customRatioInput.addEventListener("input", () => {
    customRatioInput.setCustomValidity("");
    const v = customRatioInput.value.trim();
    if (validRatio(v)) {
      state.ratio = v;
      notify();
    }
  });
  const validateRatio = () => {
    const v = String(state.ratio || customRatioInput.value || "").trim();
    const ok = validRatio(v);
    if (!ok) {
      customRatioOpen = true;
      syncRatioBar();
      customRatioInput.setCustomValidity("请填写有效的宽:高，例如 3:4 或 2.35:1");
      customRatioInput.reportValidity();
    } else {
      customRatioInput.setCustomValidity("");
    }
    return ok;
  };
  customRatioInput.addEventListener("blur", () => {
    if (customRatioOpen) validateRatio();
  });

  function syncRatioBar() {
    const cur = state.ratio || "3:4";
    const isPreset = RATIOS.some(([v]) => v === cur);
    ratioPresetsWrap.querySelectorAll("button[data-ratio]").forEach((btn) => {
      const matched = btn.dataset.ratio === cur;
      btn.classList.toggle("is-active", matched);
      btn.setAttribute("aria-pressed", String(matched));
    });
    const showCustom = customRatioOpen || !isPreset;
    customRatioToggleBtn.classList.toggle("is-active", showCustom);
    customRatioToggleBtn.textContent = !isPreset ? cur : "自定义";
    customRatioBox.classList.toggle("hidden", !showCustom);
    if (document.activeElement !== customRatioInput) {
      customRatioInput.value = cur;
    }
  }

  // Row 2 Left: 创作模式 (图文 / 纯图 / 海报, default 图文)
  const modeSegWrap = el("div", { class: "sc-res-seg sc-mode-seg", role: "group", "aria-label": "创作模式" });
  MODE_OPTIONS.forEach(([val, lbl]) => {
    modeSegWrap.appendChild(el("button", {
      type: "button",
      class: "sc-res-btn",
      dataset: { mode: val },
      "aria-pressed": String(val === (state.mode || "graphic-text")),
      onClick: () => {
        if (isLogoSelected() && val !== "pure-image") {
          state.mode = "pure-image";
          syncModeBar();
          inkFeedback("Logo 图型已切纯图", { icon: "spark" });
          notify();
          return;
        }
        state.mode = val;
        if (val === "poster") state.ratio = "9:16";
        else if (state.ratio === "9:16" && val !== "poster") state.ratio = "3:4";
        notify();
      },
    }, lbl));
  });

  function syncModeBar() {
    const cur = state.mode || "graphic-text";
    modeSegWrap.querySelectorAll("button[data-mode]").forEach((btn) => {
      const on = btn.dataset.mode === cur;
      btn.classList.toggle("is-active", on);
      btn.setAttribute("aria-pressed", String(on));
    });
  }

  // Row 2 Right: 分辨率 (1K / 2K / 4K)
  const resSegWrap = el("div", { class: "sc-res-seg", role: "group", "aria-label": "分辨率" });
  const RES_OPTIONS = [["1k", "1K"], ["2k", "2K"], ["4k", "4K"]];
  RES_OPTIONS.forEach(([val, lbl]) => {
    resSegWrap.appendChild(el("button", {
      type: "button",
      class: "sc-res-btn",
      dataset: { res: val },
      "aria-pressed": String(val === (state.resolution || "1k")),
      onClick: () => {
        state.resolution = val;
        syncResBar();
        syncActiveParamsBar();
        onResolutionChange(val);
      },
    }, lbl));
  });

  function syncResBar() {
    const cur = state.resolution || "1k";
    resSegWrap.querySelectorAll("button[data-res]").forEach((btn) => {
      const on = btn.dataset.res === cur;
      btn.classList.toggle("is-active", on);
      btn.setAttribute("aria-pressed", String(on));
    });
  }

  const ratioRowNode = el("div", { class: "sc-spec-row is-ratio" },
    el("span", { class: "sc-spec-label" }, "画幅"),
    el("div", { class: "sc-spec-control" }, ratioPresetsWrap, customRatioBox)
  );
  const modeGroupNode = el("div", { class: "sc-spec-inline-group is-mode" },
    el("span", { class: "sc-spec-label" }, "模式"),
    modeSegWrap
  );
  const resGroupNode = el("div", { class: "sc-spec-inline-group is-res" },
    el("span", { class: "sc-spec-label" }, "分辨"),
    resSegWrap
  );
  const modeResRowNode = el("div", { class: "sc-spec-row is-mode-res" },
    modeGroupNode,
    resGroupNode
  );

  const footerNode = el("div", { class: "sc-side-footer", "aria-label": "画幅、创作模式与分辨率" },
    ratioRowNode,
    modeResRowNode,
    resHintSlot
  );

  // Left pane container (pure global gallery + default specs; per-image overrides live in right bar #474)
  const galleryButton = studioGalleryButton(opts.ctx, catalog, () => {
    const secondary = state.fusion && fusionSlot === "secondary";
    return {
      tab: { style: "styles", layout: "layouts", color: "colors", other: "tones" }[activeTab],
      styleLabel: state.fusion ? (secondary ? "场景画风" : "角色画风") : "画风",
      values: { style: secondary ? state.style2 : state.style, layout: state.layout, color: activeColorId(), tone: state.tone },
      apply(picks, added) {
        const browsers = { style: styleBrowser, layout: layoutBrowser, color: colorBrowser, tone: toneBrowser };
        let lastTab, lastId;
        for (const [key, id] of picks) {
          if (key === "style" && secondary) state.style2 = id;
          else state[key] = id;
          if (key === "color" && !isColorEnabled()) {
            state.colorEnabled = true;
            onColorToggle(true);
          }
          if (added.has(key)) browsers[key].refresh();
          lastTab = key === "tone" ? "other" : key;
          lastId = id;
        }
        notify();
        switchTab(lastTab, lastId);
      },
    };
  });
  const leftNode = el("section", { class: "make-image-properties sc-studio-sidebar", "aria-label": "画面属性" },
    galleryButton,
    tabBar,
    sideBodyWrap,
    footerNode
  );

  // ---------- 4. Right Composer Top Tray: Active & Image-Linked Parameters ----------
  const activeParamsBar = el("div", {
    class: "sc-active-params-bar",
    "aria-label": "当前已选生图参数",
  });

  // Floating single-instance popover for inline per-image edits (ratio / displayCopy) (#474)
  let activePopover = null; // { node, kind, itemId, cleanup }

  function closeParamPopover() {
    if (!activePopover) return;
    try { activePopover.cleanup?.(); } catch {}
    try { activePopover.node?.remove?.(); } catch {}
    activePopover = null;
  }

  function positionParamPopover(popNode, anchorEl) {
    if (!popNode || !anchorEl || typeof window === "undefined") return;
    const rect = anchorEl.getBoundingClientRect();
    const vw = window.innerWidth || 1280;
    const vh = window.innerHeight || 800;
    const popRect = popNode.getBoundingClientRect();
    const w = popRect.width || 280;
    const h = popRect.height || 160;
    let left = Math.round(rect.left);
    if (left + w > vw - 12) left = Math.max(12, vw - w - 12);
    if (left < 12) left = 12;
    let top = Math.round(rect.top - h - 8);
    if (top < 12) {
      top = Math.min(vh - h - 12, Math.round(rect.bottom + 8));
    }
    popNode.style.left = `${left}px`;
    popNode.style.top = `${Math.max(12, top)}px`;
  }

  function openParamPopover(anchorEl, kind, itemId, buildBody) {
    if (activePopover && activePopover.kind === kind && activePopover.itemId === itemId) {
      closeParamPopover();
      return;
    }
    closeParamPopover();
    if (!anchorEl || typeof document === "undefined") return;

    const popNode = el("div", {
      class: "sc-param-popover",
      role: "dialog",
      dataset: { popoverKind: kind },
    });
    buildBody(popNode);
    document.body.appendChild(popNode);
    positionParamPopover(popNode, anchorEl);

    const onDocPointerDown = (ev) => {
      if (popNode.contains(ev.target) || anchorEl.contains(ev.target)) return;
      closeParamPopover();
    };
    const onKeyDown = (ev) => {
      if (ev.key === "Escape") {
        ev.preventDefault();
        closeParamPopover();
      }
    };
    const onResize = () => closeParamPopover();

    const rafId = requestAnimationFrame(() => {
      document.addEventListener("pointerdown", onDocPointerDown, true);
      document.addEventListener("keydown", onKeyDown, true);
      window.addEventListener("resize", onResize);
    });

    activePopover = {
      node: popNode,
      kind,
      itemId,
      cleanup: () => {
        cancelAnimationFrame(rafId);
        document.removeEventListener("pointerdown", onDocPointerDown, true);
        document.removeEventListener("keydown", onKeyDown, true);
        window.removeEventListener("resize", onResize);
      },
    };
  }

  function openRatioPopover(anchorEl, slotCtx) {
    if (!slotCtx || typeof onSetSlotRatio !== "function") return;
    openParamPopover(anchorEl, "ratio", slotCtx.itemId || "", (popNode) => {
      const globalRatio = state.ratio || "3:4";
      const curRatio = slotCtx.effectiveRatio || globalRatio;
      const head = el("div", { class: "sc-param-pop-head" },
        el("strong", null, `${slotCtx.badgeText || "当前图"} · 画幅比例`),
        slotCtx.ratioLocked
          ? el("button", {
              type: "button",
              class: "sc-param-pop-reset",
              onClick: () => {
                onSetSlotRatio("", false);
                closeParamPopover();
              },
            }, `跟随全局 (${globalRatio})`)
          : el("span", { class: "muted", style: { fontSize: "11px" } }, "当前跟随全局")
      );

      const grid = el("div", { class: "sc-param-pop-ratio-grid", role: "group", "aria-label": "单张画幅选择" });
      RATIOS.forEach(([val, name]) => {
        const [gw, gh] = RATIO_GLYPH_SIZES[val] || [11, 11];
        const isAct = curRatio === val;
        grid.appendChild(el("button", {
          type: "button",
          class: "sc-ratio-pill" + (isAct ? " is-active" : ""),
          title: `${name} (${val})`,
          "aria-pressed": String(isAct),
          onClick: () => {
            onSetSlotRatio(val, true);
            closeParamPopover();
          },
        },
          el("span", { class: "sc-ratio-glyph", "aria-hidden": "true", style: { width: `${gw}px`, height: `${gh}px` } }),
          el("span", null, val)
        ));
      });

      const customIn = el("input", {
        type: "text",
        class: "input sc-param-pop-input",
        value: RATIOS.some(([v]) => v === curRatio) ? "" : curRatio,
        placeholder: "自定义宽:高，如 4:5",
        spellcheck: "false",
        "aria-label": "自定义单张画幅",
      });
      const applyCustom = () => {
        const v = customIn.value.trim();
        if (!validRatio(v)) {
          customIn.setCustomValidity("请填写 宽:高 格式（如 3:4 或 2.35:1）");
          customIn.reportValidity?.();
          return;
        }
        customIn.setCustomValidity("");
        onSetSlotRatio(v, true);
        closeParamPopover();
      };
      customIn.addEventListener("keydown", (ev) => {
        if (ev.key === "Enter") {
          ev.preventDefault();
          applyCustom();
        }
      });

      const customRow = el("div", { class: "sc-param-pop-custom" },
        customIn,
        el("button", { type: "button", class: "btn btn-sm", onClick: applyCustom }, "应用")
      );

      popNode.append(head, grid, customRow);
    });
  }

  function openDisplayCopyPopover(anchorEl, slotCtx) {
    if (!slotCtx || typeof onSetSlotDisplayCopy !== "function") return;
    openParamPopover(anchorEl, "displayCopy", slotCtx.itemId || "", (popNode) => {
      const countEl = el("span", { class: "muted", style: { fontSize: "11px" } });
      const syncCount = (val) => {
        const len = Array.from(String(val || "").trim()).length;
        countEl.textContent = `${len} / 18 字`;
        countEl.classList.toggle("sc-param-pop-dense", len > 22);
      };

      const copyIn = el("input", {
        type: "text",
        class: "input sc-param-pop-input",
        value: slotCtx.displayCopy || "",
        placeholder: "画在图片里的大字标题或核心金句（选填）",
        "aria-label": `${slotCtx.badgeText || "当前图"}画面文字`,
      });
      syncCount(copyIn.value);
      copyIn.addEventListener("input", () => {
        syncCount(copyIn.value);
        onSetSlotDisplayCopy(copyIn.value);
      });
      copyIn.addEventListener("keydown", (ev) => {
        if (ev.key === "Enter") {
          ev.preventDefault();
          closeParamPopover();
        }
      });

      const head = el("div", { class: "sc-param-pop-head" },
        el("strong", null, `${slotCtx.badgeText || "当前图"} · 画面文字`),
        countEl
      );
      const foot = el("div", { class: "sc-param-pop-foot" },
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => {
            copyIn.value = "";
            syncCount("");
            onSetSlotDisplayCopy("");
            closeParamPopover();
          },
        }, "清空"),
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          onClick: closeParamPopover,
        }, "完成")
      );

      popNode.append(head, copyIn, foot);
      requestAnimationFrame(() => {
        copyIn.focus();
        copyIn.select?.();
      });
    });
  }

  function makeParamChip({ tabId = "", targetId = "", thumb = "", prefix = "", label = "", title = "", dashed = false, muted = false, spec = false, slotOverride = false, addAction = false, toggleOn = false, onClick = null, onRemove = null }) {
    const bodyBtn = el("button", {
      type: "button",
      class: "sc-param-chip-main",
      title: title || (tabId ? `点击定位到「${TAB_DEFS.find((d) => d.id === tabId)?.label || "左侧"}」` : label),
      onClick: (ev) => {
        if (onClick) {
          onClick(ev);
        } else if (tabId) {
          switchTab(tabId, targetId);
        }
      },
    },
      thumb ? el("img", { class: "sc-param-chip-thumb", src: thumb, alt: "", decoding: "async" }) : null,
      prefix ? el("span", { class: "sc-param-chip-prefix" }, prefix) : null,
      el("span", { class: "sc-param-chip-text" }, label)
    );

    const removeBtn = onRemove
      ? el("button", {
          type: "button",
          class: "sc-param-chip-rm",
          title: `移除 ${label}`,
          "aria-label": `移除 ${label}`,
          onClick: (e) => {
            e.stopPropagation();
            onRemove();
          },
        }, "×")
      : null;

    return el("div", {
      class: "sc-param-chip"
        + (dashed ? " is-ai-rec" : "")
        + (muted ? " is-muted" : "")
        + (spec ? " is-spec" : "")
        + (slotOverride ? " is-slot-override" : "")
        + (addAction ? " is-add-action" : "")
        + (toggleOn ? " is-toggle-on" : ""),
    }, bodyBtn, removeBtn);
  }

  function clearVisualParamsOnly() {
    state.recipeId = "";
    state.style = "";
    state.style2 = "";
    state.fusion = false;
    fusionSlot = "primary";
    state.layout = "";
    state.color = "";
    state.colorEnabled = true;
    onColorToggle(true);
    state.tone = "";
    state.mood = "";
    state.whitespace = "";
    state.audience = "";
    state.businessScene = "";
    state.extra = "";
    state.mode = "graphic-text";
    state.redraw = false;
    state.sc021Type = "";
    state.sc022Name = "";
    state.sc022Pinyin = "";
    state.comicNarration = true;
    state.comicBubble = true;
    if (recSel) recSel.value = "";
    notify();
    pulseAnchor(null, "muted");
  }

  function renderActiveParamsBar() {
    const slotCtx = typeof getActiveSlotContext === "function" ? getActiveSlotContext() : null;
    if (activePopover && activePopover.itemId !== (slotCtx?.itemId || "")) {
      closeParamPopover();
    }
    clear(activeParamsBar);
    activeParamsBar.classList.remove("is-minimal");
    activeParamsBar.classList.toggle("is-slot-linked", Boolean(slotCtx));

    const globalRatio = state.ratio || "3:4";
    const effRatio = slotCtx?.effectiveRatio || globalRatio;
    const ratioName = RATIOS.find(([v]) => v === effRatio)?.[1] || "自定义";
    const curRes = String(state.resolution || "1k").toUpperCase();

    const scopeBadge = slotCtx
      ? el("span", {
          class: "sc-param-scope-badge",
          title: `${slotCtx.badgeText} · 右侧属性栏与当前选中画面实时联动，点击画幅/图型/文字可直接微调本图`,
        }, slotCtx.badgeText)
      : null;

    const ratioChip = slotCtx && typeof onSetSlotRatio === "function"
      ? makeParamChip({
          prefix: slotCtx.ratioLocked ? "本图画幅" : "画幅",
          label: effRatio,
          title: slotCtx.ratioLocked
            ? `${slotCtx.badgeText}已独立锁定画幅：${ratioName} (${effRatio})；点击更改，点 × 恢复跟随全局`
            : `当前画幅：${ratioName} (${effRatio})（跟随全局）；点击可为${slotCtx.badgeText}单独设置画幅`,
          spec: !slotCtx.ratioLocked,
          slotOverride: Boolean(slotCtx.ratioLocked),
          onClick: (ev) => openRatioPopover(ev.currentTarget, slotCtx),
          onRemove: slotCtx.ratioLocked ? () => onSetSlotRatio("", false) : null,
        })
      : makeParamChip({
          prefix: "画幅",
          label: globalRatio,
          title: `当前画幅：${ratioName} (${globalRatio})，点击定位左侧底部画幅栏`,
          spec: true,
          onClick: () => flashEl(ratioRowNode),
        });

    const resChip = makeParamChip({
      prefix: "分辨率",
      label: curRes,
      title: `当前分辨率：${curRes}，点击定位左侧底部分辨率栏`,
      spec: true,
      onClick: () => flashEl(resGroupNode),
    });

    if (directMode) {
      const directChips = [
        scopeBadge,
        makeParamChip({
          prefix: "⚡ 直出",
          label: slotCtx ? "提示词直出" : `${state.directCount || 1} 张`,
          title: "提示词直出模式",
          spec: true,
        }),
        ratioChip,
        resChip,
      ].filter(Boolean);
      const strip = el("div", { class: "sc-active-params-list" }, ...directChips);
      activeParamsBar.appendChild(strip);
      return;
    }

    const chips = [];
    if (scopeBadge) chips.push(scopeBadge);
    let manualCount = 0;

    // Core always-active specs: Mode (default 图文) + Ratio (image-linked) + Resolution
    const curMode = state.mode || "graphic-text";
    chips.push(makeParamChip({
      prefix: "模式",
      label: MODE_LABELS[curMode] || curMode,
      title: `创作模式：${MODE_LABELS[curMode] || curMode}（点击定位左侧底部模式栏）`,
      spec: true,
      onClick: () => flashEl(modeGroupNode),
    }));
    chips.push(ratioChip);
    chips.push(resChip);

    // 1. Style(s)
    const s1Obj = state.style ? styles.find((x) => resourceId(x) === state.style) : null;
    const s2Obj = state.fusion && state.style2 ? styles.find((x) => resourceId(x) === state.style2) : null;
    if (state.style) {
      manualCount += 1;
      chips.push(makeParamChip({
        tabId: "style",
        targetId: state.style,
        thumb: s1Obj ? resourceThumbUrl(s1Obj) : "",
        prefix: state.fusion ? "角色" : "画风",
        label: s1Obj ? resourceName(s1Obj) : state.style,
        title: `画风：${state.style} ${s1Obj ? resourceName(s1Obj) : ""}（点击定位）`,
        onClick: () => {
          fusionSlot = "primary";
          switchTab("style", state.style);
        },
        onRemove: () => {
          state.style = "";
          notify();
        },
      }));
    } else if (recPreview.style1) {
      const recObj = styles.find((x) => resourceId(x) === recPreview.style1);
      chips.push(makeParamChip({
        tabId: "style",
        targetId: recPreview.style1,
        thumb: recObj ? resourceThumbUrl(recObj) : "",
        prefix: "✨ AI",
        label: recObj ? resourceName(recObj) : recPreview.style1,
        title: "本次 AI 自动搭配画风；点击锁定为手选",
        dashed: true,
        onClick: () => {
          state.style = recPreview.style1;
          notify();
          inkFeedback("已锁定画风", { icon: "lock", tone: "seal" });
        },
      }));
    }

    if (state.fusion && state.style2) {
      manualCount += 1;
      chips.push(makeParamChip({
        tabId: "style",
        targetId: state.style2,
        thumb: s2Obj ? resourceThumbUrl(s2Obj) : "",
        prefix: "场景",
        label: s2Obj ? resourceName(s2Obj) : state.style2,
        title: `场景画风：${state.style2} ${s2Obj ? resourceName(s2Obj) : ""}（点击定位）`,
        onClick: () => {
          fusionSlot = "secondary";
          switchTab("style", state.style2);
        },
        onRemove: () => {
          state.style2 = "";
          notify();
        },
      }));
    }

    // 2. Layout (image-linked when a slot is active; global otherwise)
    const allowSlotLayout = !slotCtx || state.mode !== "pure-image" || isLogoLayout(state.layout, layouts) || isLogoLayout(slotCtx.effectiveLayout, layouts);
    if (slotCtx && allowSlotLayout && typeof onPickSlotLayout === "function") {
      const slotLid = slotCtx.effectiveLayout || "";
      const slotLObj = slotLid ? layouts.find((x) => resourceId(x) === slotLid) : null;
      let extraSuffix = "";
      if (slotLid === "SC-021" && state.sc021Type) extraSuffix = ` · ${state.sc021Type}`;
      else if (slotLid === "SC-022" && state.sc022Name?.trim()) extraSuffix = ` · ${state.sc022Name.trim()}`;

      if (slotCtx.layoutLocked && slotLid) {
        chips.push(makeParamChip({
          thumb: slotLObj ? resourceThumbUrl(slotLObj) : "",
          prefix: "本图图型",
          label: `${slotLObj ? resourceName(slotLObj) : slotLid}${extraSuffix}`,
          title: `${slotCtx.badgeText}已单独指定图型：${slotLid} ${slotLObj ? resourceName(slotLObj) : ""}（点击弹窗更换，点 × 恢复跟随全局）`,
          slotOverride: true,
          onClick: () => onPickSlotLayout(),
          onRemove: typeof onClearSlotLayout === "function" ? () => onClearSlotLayout() : null,
        }));
      } else if (state.layout) {
        manualCount += 1;
        const lObj = layouts.find((x) => resourceId(x) === state.layout);
        chips.push(makeParamChip({
          thumb: lObj ? resourceThumbUrl(lObj) : "",
          prefix: "图型",
          label: `${lObj ? resourceName(lObj) : state.layout}${extraSuffix}`,
          title: `当前跟随全局图型：${state.layout} ${lObj ? resourceName(lObj) : ""}；点击可为${slotCtx.badgeText}单独换图型，点 × 清空全局图型`,
          onClick: () => onPickSlotLayout(),
          onRemove: () => {
            state.layout = "";
            notify();
          },
        }));
      } else if (slotLid) {
        chips.push(makeParamChip({
          thumb: slotLObj ? resourceThumbUrl(slotLObj) : "",
          prefix: "✨ 图型",
          label: `${slotLObj ? resourceName(slotLObj) : slotLid}${extraSuffix}`,
          title: `${slotCtx.badgeText} AI 搭配图型；点击可打开图型画廊为本图更换`,
          dashed: true,
          onClick: () => onPickSlotLayout(),
        }));
      } else {
        chips.push(makeParamChip({
          label: "+ 本图图型",
          title: `为${slotCtx.badgeText}单独挑选排版图型`,
          addAction: true,
          onClick: () => onPickSlotLayout(),
        }));
      }
    } else if (state.layout) {
      manualCount += 1;
      const lObj = layouts.find((x) => resourceId(x) === state.layout);
      let extraSuffix = "";
      if (state.layout === "SC-021" && state.sc021Type) extraSuffix = ` · ${state.sc021Type}`;
      else if (state.layout === "SC-022" && state.sc022Name?.trim()) extraSuffix = ` · ${state.sc022Name.trim()}`;
      chips.push(makeParamChip({
        tabId: "layout",
        targetId: state.layout,
        thumb: lObj ? resourceThumbUrl(lObj) : "",
        prefix: "图型",
        label: `${lObj ? resourceName(lObj) : state.layout}${extraSuffix}`,
        title: `图型：${state.layout} ${lObj ? resourceName(lObj) : ""}（点击定位）`,
        onRemove: () => {
          state.layout = "";
          notify();
        },
      }));
    } else if (recPreview.layout) {
      const recL = layouts.find((x) => resourceId(x) === recPreview.layout);
      chips.push(makeParamChip({
        tabId: "layout",
        targetId: recPreview.layout,
        thumb: recL ? resourceThumbUrl(recL) : "",
        prefix: "✨ 图型",
        label: recL ? resourceName(recL) : recPreview.layout,
        title: "本次 AI 自动搭配图型；点击全局锁定",
        dashed: true,
        onClick: () => {
          state.layout = recPreview.layout;
          notify();
          inkFeedback("已锁定图型", { icon: "lock", tone: "seal" });
        },
      }));
    }

    // 2B. Per-image Comic Storyboard toggles (when active image uses comic layout)
    if (slotCtx && slotCtx.isComic && state.mode !== "pure-image" && typeof onToggleSlotComic === "function") {
      chips.push(makeParamChip({
        label: slotCtx.comicNarration ? "✓ 旁白" : "旁白",
        title: `${slotCtx.badgeText}漫画分镜旁白陈述（点击切换）`,
        toggleOn: Boolean(slotCtx.comicNarration),
        muted: !slotCtx.comicNarration,
        onClick: () => onToggleSlotComic("narration"),
      }));
      chips.push(makeParamChip({
        label: slotCtx.comicBubble ? "✓ 气泡" : "气泡",
        title: `${slotCtx.badgeText}漫画分镜气泡文字（点击切换）`,
        toggleOn: Boolean(slotCtx.comicBubble),
        muted: !slotCtx.comicBubble,
        onClick: () => onToggleSlotComic("bubble"),
      }));
    }

    // 2C. Per-image Display Copy (headline text inside image)
    if (slotCtx && state.mode !== "pure-image" && typeof onSetSlotDisplayCopy === "function") {
      const copyTxt = String(slotCtx.displayCopy || "").trim();
      if (copyTxt) {
        chips.push(makeParamChip({
          prefix: "文字",
          label: copyTxt.length > 14 ? `${copyTxt.slice(0, 14)}…` : copyTxt,
          title: `${slotCtx.badgeText}画面文字：${copyTxt}（点击修改，点 × 清空）`,
          slotOverride: true,
          onClick: (ev) => openDisplayCopyPopover(ev.currentTarget, slotCtx),
          onRemove: () => onSetSlotDisplayCopy(""),
        }));
      } else if (slotCtx.viewMode !== "grid") {
        chips.push(makeParamChip({
          label: "+ 画面文字",
          title: `为${slotCtx.badgeText}添加画在图内的大字标题或金句（可选）`,
          addAction: true,
          onClick: (ev) => openDisplayCopyPopover(ev.currentTarget, slotCtx),
        }));
      }
    }

    // 3. Color
    if (!isColorEnabled()) {
      manualCount += 1;
      chips.push(makeParamChip({
        tabId: "color",
        prefix: "主题色",
        label: "已关闭",
        muted: true,
        title: "主题色已关闭，AI 规划将跳过配色；点击 × 重新启用",
        onRemove: () => {
          state.colorEnabled = true;
          onColorToggle(true);
          notify();
        },
      }));
    } else if (state.color) {
      manualCount += 1;
      const cObj = colors.find((x) => resourceId(x) === state.color);
      chips.push(makeParamChip({
        tabId: "color",
        targetId: state.color,
        thumb: cObj ? resourceThumbUrl(cObj) : "",
        prefix: "主题色",
        label: cObj ? resourceName(cObj) : state.color,
        title: `主题色：${state.color} ${cObj ? resourceName(cObj) : ""}（点击定位）`,
        onRemove: () => {
          state.color = "";
          notify();
        },
      }));
    } else if (recPreview.color) {
      const recC = colors.find((x) => resourceId(x) === recPreview.color);
      chips.push(makeParamChip({
        tabId: "color",
        targetId: recPreview.color,
        thumb: recC ? resourceThumbUrl(recC) : "",
        prefix: "✨ 配色",
        label: recC ? resourceName(recC) : recPreview.color,
        title: "本次 AI 自动搭配主题色；点击锁定",
        dashed: true,
        onClick: () => {
          state.color = recPreview.color;
          notify();
          inkFeedback("已锁定主题色", { icon: "lock", tone: "seal" });
        },
      }));
    }

    // 4. Other Parameters
    if (xhsMode && !state.turns?.[state.activeTurnIndex]?.privateRemix) {
      chips.push(makeParamChip({
        tabId: "other",
        prefix: "📕 套图",
        label: `${state.xhsPageCount || 4} 张（可改 2–18）${state.coverVisualAnchor !== false ? " · 首图锚定" : ""}`,
        title: "点击前往「其他参数」自定义 2–18 张套图数量与首图锚定选项",
      }));
    }

    if (state.tone) {
      manualCount += 1;
      const tObj = tones.find((x) => resourceId(x) === state.tone);
      chips.push(makeParamChip({
        tabId: "other",
        targetId: state.tone,
        thumb: tObj ? resourceThumbUrl(tObj) : "",
        prefix: "影调",
        label: tObj ? resourceName(tObj) : state.tone,
        onRemove: () => {
          state.tone = "";
          notify();
        },
      }));
    }

    if (String(state.mood || "").trim()) {
      manualCount += 1;
      const txt = String(state.mood).trim();
      chips.push(makeParamChip({
        tabId: "other",
        prefix: "情绪",
        label: txt.length > 12 ? `${txt.slice(0, 12)}…` : txt,
        title: `情绪：${txt}`,
        onRemove: () => {
          state.mood = "";
          notify();
        },
      }));
    }

    if (state.whitespace) {
      manualCount += 1;
      chips.push(makeParamChip({
        tabId: "other",
        prefix: "留白",
        label: WHITESPACE_LABELS[state.whitespace] || state.whitespace,
        onRemove: () => {
          state.whitespace = "";
          notify();
        },
      }));
    }

    if (String(state.audience || "").trim()) {
      manualCount += 1;
      const txt = String(state.audience).trim();
      chips.push(makeParamChip({
        tabId: "other",
        prefix: "受众",
        label: txt.length > 10 ? `${txt.slice(0, 10)}…` : txt,
        title: `目标受众：${txt}`,
        onRemove: () => {
          state.audience = "";
          notify();
        },
      }));
    }

    if (String(state.businessScene || "").trim()) {
      manualCount += 1;
      const txt = String(state.businessScene).trim();
      chips.push(makeParamChip({
        tabId: "other",
        prefix: "场景",
        label: txt.length > 10 ? `${txt.slice(0, 10)}…` : txt,
        title: `业务场景：${txt}`,
        onRemove: () => {
          state.businessScene = "";
          notify();
        },
      }));
    }

    if (String(state.extra || "").trim()) {
      manualCount += 1;
      const txt = String(state.extra).trim();
      chips.push(makeParamChip({
        tabId: "other",
        prefix: "补充",
        label: txt.length > 10 ? `${txt.slice(0, 10)}…` : txt,
        title: `补充要求：${txt}`,
        onRemove: () => {
          state.extra = "";
          notify();
        },
      }));
    }

    if (state.redraw && canShowRedraw()) {
      manualCount += 1;
      chips.push(makeParamChip({
        label: "🖼 照片重绘",
        title: "已开启照片重绘（参考原图结构重绘）",
        onRemove: () => {
          state.redraw = false;
          notify();
        },
      }));
    }

    if (state.recipeId) {
      const rec = (getRecipes() || []).find((r) => r.id === state.recipeId);
      if (rec) {
        chips.push(makeParamChip({
          prefix: "配方",
          label: rec.name,
          title: `当前套用配方：${rec.name}`,
          onRemove: () => {
            state.recipeId = "";
            if (recSel) recSel.value = "";
            notify();
          },
        }));
      }
    }

    const strip = el("div", { class: "sc-active-params-list" }, ...chips);
    activeParamsBar.appendChild(strip);

    if (manualCount >= 2) {
      activeParamsBar.appendChild(el("button", {
        type: "button",
        class: "sc-active-params-clear",
        title: "一键清空已选画风、图型、主题色及其他参数（保留输入框文字）",
        onClick: clearVisualParamsOnly,
      }, "清空参数"));
    }
  }

  // ---------- 6. Tab Switching & Indicators ----------
  function switchTab(nextTab, scrollTargetId = "") {
    if (!panels[nextTab]) return;
    const changed = nextTab !== activeTab;
    activeTab = nextTab;
    TAB_DEFS.forEach((def) => {
      const isAct = def.id === activeTab;
      const btn = tabBtns.get(def.id);
      if (btn) {
        btn.classList.toggle("is-active", isAct);
        btn.setAttribute("aria-selected", String(isAct));
        btn.setAttribute("tabindex", isAct ? "0" : "-1");
      }
      panels[def.id].classList.toggle("hidden", directMode || !isAct);
    });
    if (changed && !scrollTargetId) {
      sideBody.scrollTop = 0;
    }
    syncSideScrollState();
    if (scrollTargetId) {
      requestAnimationFrame(() => {
        if (nextTab === "style") styleBrowser.scrollToItem(scrollTargetId);
        else if (nextTab === "layout") layoutBrowser.scrollToItem(scrollTargetId);
        else if (nextTab === "color") colorBrowser.scrollToItem(scrollTargetId);
        else if (nextTab === "other") toneBrowser.scrollToItem(scrollTargetId);
      });
    }
  }

  function syncTabIndicators() {
    const styleCnt = (state.style ? 1 : 0) + (state.fusion && state.style2 ? 1 : 0);
    const layoutCnt = state.layout ? 1 : 0;
    const colorActive = Boolean(activeColorId()) || !isColorEnabled();
    const otherCnt = [
      state.tone,
      String(state.mood || "").trim(),
      state.whitespace,
      String(state.audience || "").trim(),
      String(state.businessScene || "").trim(),
      String(state.extra || "").trim(),
    ].filter(Boolean).length;

    const setBadge = (id, count, isMuted = false) => {
      const b = tabBadges.get(id);
      if (!b) return;
      if (!count) {
        b.classList.add("hidden");
        b.textContent = "";
        return;
      }
      b.classList.remove("hidden");
      b.classList.toggle("is-muted", isMuted);
      b.classList.toggle("is-dot", count === 1 && id !== "other");
      b.textContent = (count === 1 && id !== "other") ? "" : String(count);
    };

    setBadge("style", styleCnt);
    setBadge("layout", layoutCnt);
    setBadge("color", colorActive ? 1 : 0, !isColorEnabled());
    setBadge("other", otherCnt);
  }

  function syncActiveParamsBar() {
    renderActiveParamsBar();
  }

  // ---------- 7. Public Sync & Mode API ----------
  function sync() {
    if (!state.mode) state.mode = "graphic-text";
    if (isLogoSelected()) state.mode = "pure-image";
    xhsMode = Boolean(state.xhsSuite && !directMode);

    galleryButton.classList.toggle("hidden", directMode);
    tabBar.classList.toggle("hidden", directMode);
    directPanel.classList.toggle("hidden", !directMode);
    modeGroupNode.classList.toggle("hidden", directMode);
    TAB_DEFS.forEach((def) => {
      panels[def.id].classList.toggle("hidden", directMode || def.id !== activeTab);
    });

    xhsSection.classList.toggle("hidden", !xhsMode || Boolean(state.turns?.[state.activeTurnIndex]?.privateRemix));
    xhsPageCountCtrl.sync(state.xhsPageCount || 4);
    xhsAnchorChk.checked = state.coverVisualAnchor !== false;

    whitespaceChoices.sync(state.whitespace || "");
    directCountChoices.sync(String(state.directCount || 1));
    if (document.activeElement !== directCountInput) directCountInput.value = String(Math.max(1, Math.min(20, Number(state.directCount) || 1)));

    if (document.activeElement !== moodInput) moodInput.value = state.mood || "";
    if (document.activeElement !== audienceInput) audienceInput.value = state.audience || "";
    if (document.activeElement !== businessInput) businessInput.value = state.businessScene || "";
    if (document.activeElement !== extraInput) extraInput.value = state.extra || "";

    syncFusionBar();
    syncSpecialLayoutFields();
    syncColorSwitch();
    syncMoodChips();
    syncRatioBar();
    syncModeBar();
    syncResBar();

    styleBrowser.syncSelection();
    layoutBrowser.syncSelection();
    colorBrowser.syncSelection();
    toneBrowser.syncSelection();

    syncTabIndicators();
    renderActiveParamsBar();
  }

  function setRecommended(next = {}) {
    recPreview = {
      style1: String(next?.style1 || "").trim(),
      style2: String(next?.style2 || "").trim(),
      layout: String(next?.layout || "").trim(),
      layoutHint: String(next?.layoutHint || "").trim(),
      color: String(next?.color || "").trim(),
    };
    styleBrowser.syncSelection();
    layoutBrowser.syncSelection();
    colorBrowser.syncSelection();
    renderActiveParamsBar();
  }

  function setDirectMode(on) {
    directMode = Boolean(on);
    sync();
  }

  function setPixelLockMode(on) {
    const next = Boolean(on);
    if (pixelLockMode === next) return;
    pixelLockMode = next;
    sync();
  }

  function validate() {
    if (!validateRatio()) return false;
    if (!directMode && state.fusion && !(state.style && state.style2)) {
      switchTab("style");
      return false;
    }
    return true;
  }

  function destroy() {
    closeParamPopover();
    clearTimeout(scrollIdleTimer);
    styleBrowser.destroy();
    layoutBrowser.destroy();
    colorBrowser.destroy();
    toneBrowser.destroy();
  }

  // Initial sync
  switchTab("style");
  sync();

  return {
    node: leftNode,
    activeParamsBar,
    sync,
    setRecommended,
    setDirectMode,
    setPixelLockMode,
    switchTab,
    syncActiveParamsBar,
    resetMoreCollapse: () => {},
    validate,
    destroy,
  };
}
