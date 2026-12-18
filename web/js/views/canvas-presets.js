import { randomFreeStyleCode, resourceName } from "./studio-controls.js";

export const ADVANCED_TEMPLATE_IDS = new Set(["tpl_multi_ref_fusion"]);

export const SAFE_MULTI_LAYOUTS = [
  "SC-001",
  "IG-007",
  "SC-010",
  "IG-003",
  "SC-020",
  "SC-007",
  "IG-008",
  "SC-025",
  "SC-024",
  "IG-032",
  "SC-005",
  "SC-023",
];

// Comics / role_series start directly on Scene 1 (no SC-001 cover or IG-* infographic, #648).
export const SAFE_STORY_LAYOUTS = [
  "SB-006",
  "SC-025",
  "SB-003",
  "SB-007",
  "SC-005",
  "SB-002",
  "SC-007",
  "SC-024",
];

export const PLATFORM_OPTIONS = [
  { id: "xiaohongshu", label: "小红书" },
  { id: "wechat", label: "公众号" },
  { id: "douyin", label: "抖音" },
  { id: "moments", label: "朋友圈" },
];

export const DEFAULT_STICKER_EMOTIONS = [
  "开心比心",
  "加油打气",
  "谢谢老板",
  "收到没问题",
  "害羞捂脸",
  "委屈巴巴",
  "无语扶额",
  "惊呆了",
  "晚安睡觉",
  "早安问候",
  "哈哈大笑",
  "摸鱼喝茶",
];

/**
 * Single source of truth for the 7 primary Canvas presets (#643).
 * Every preset uses deterministic topology ("blueprint" mode) so weak text
 * models can never break node wiring, repeat counts, or the one-character-per-node
 * casting invariant.
 */
export const CANVAS_PRESETS = [
  {
    id: "single_poster",
    templateId: "tpl_single_poster",
    icon: "🖼️",
    badge: "零门槛单图",
    title: "单张精绘 / 封面海报",
    desc: "快速画 1 张公众号封面、海报或单张插画，可选附带 1 张参考图或固定主角，简单直接不乱拆页",
    topicPlaceholder: "例如：秋日独立书店午后手冲咖啡主题活动海报",
    controls: {
      topic: true,
      characterCount: [0, 1],
      portraitView: true,
      ratio: ["16:9", "3:4", "1:1", "9:16"],
    },
    defaults: {
      topic: "",
      characterCount: 0,
      portraitView: "three_view",
      pageCount: 1,
      ratio: "16:9",
      includeCopy: false,
      platform: "wechat",
    },
  },
  {
    id: "single_post",
    templateId: "tpl_xhs_full",
    icon: "📝",
    badge: "配图+文案",
    title: "单篇图文笔记",
    desc: "1 篇多页小红书/公众号图文，可自由开关固定角色锁脸与同步配文，自动按页配对不重复出图",
    topicPlaceholder: "例如：新手手冲咖啡 5 大翻车避坑指南",
    controls: {
      topic: true,
      characterCount: [0, 1, 2, 3],
      portraitView: true,
      pageCount: [1, 4, 6, 8],
      ratio: ["3:4", "1:1", "9:16", "16:9"],
      includeCopy: true,
      platform: true,
    },
    defaults: {
      topic: "",
      characterCount: 0,
      portraitView: "three_view",
      pageCount: 6,
      ratio: "3:4",
      includeCopy: true,
      platform: "xiaohongshu",
    },
  },
  {
    id: "role_series",
    templateId: "tpl_char_scenes",
    icon: "🧑‍🎨",
    badge: "锁脸连载",
    title: "固定角色多场景连载",
    desc: "支持单人/双人情侣/多人主角，一角一卡各自生成 16:9 三/四视图并并行出图，串联连续故事场景",
    topicPlaceholder: "例如：结婚第 7 天，我还是没喊出「老公」",
    controls: {
      topic: true,
      characterCount: [1, 2, 3, 4],
      portraitView: true,
      pageCount: [4, 6, 8, 10],
      ratio: ["3:4", "1:1", "16:9", "9:16"],
      includeCopy: true,
      platform: true,
    },
    defaults: {
      topic: "",
      characterCount: 1,
      portraitView: "three_view",
      pageCount: 6,
      ratio: "3:4",
      includeCopy: true,
      platform: "xiaohongshu",
    },
  },
  {
    id: "sticker_pack",
    templateId: "tpl_sticker_pack",
    icon: "😄",
    badge: "1:1 表情包",
    title: "角色表情包一套",
    desc: "先锁定 1 位角色的三/四视图形象，再批量生成一套统一画风的 1:1 高萌日常表情包",
    topicPlaceholder: "例如：一只爱喝冰美式、每天想下班的打工人橘猫",
    controls: {
      topic: true,
      characterCount: [1, 2],
      portraitView: true,
      pageCount: [6, 8, 12],
      ratio: ["1:1"],
    },
    defaults: {
      topic: "",
      characterCount: 1,
      portraitView: "three_view",
      pageCount: 8,
      ratio: "1:1",
      includeCopy: false,
      platform: "xiaohongshu",
    },
  },
  {
    id: "style_matrix",
    templateId: "tpl_style_matrix",
    icon: "🎨",
    badge: "多画风横评",
    title: "多画风横评对比",
    desc: "用同一组测试主题交叉对比 2~4 款不同手绘画风（可选锁脸），一屏直观挑出最出片的风格",
    topicPlaceholder: "例如：雨夜街角亮着暖灯的独立书店窗边看书",
    controls: {
      topic: true,
      characterCount: [0, 1],
      portraitView: true,
      styleCount: [2, 3, 4],
      pageCount: [1, 2],
      ratio: ["3:4", "1:1", "16:9"],
    },
    defaults: {
      topic: "",
      characterCount: 1,
      portraitView: "three_view",
      styleCount: 3,
      pageCount: 1,
      ratio: "3:4",
      includeCopy: false,
      platform: "xiaohongshu",
    },
  },
  {
    id: "xhs_batch",
    templateId: "tpl_xhs_batch_factory",
    icon: "📕",
    badge: "批量矩阵",
    title: "批量内容工厂",
    desc: "设定博主身份 + 可选多角色 IP 锁脸 → AI 批量出选题(.txt) → 跨篇保持一致，一键定量连做多篇",
    topicPlaceholder: "例如：梨形身材秋冬通勤穿搭与一衣多穿",
    controls: {
      topic: true,
      characterCount: [0, 1, 2],
      portraitView: true,
      pageCount: [4, 6, 8],
    },
    defaults: {
      topic: "",
      characterCount: 1,
      portraitView: "three_view",
      pageCount: 6,
      ratio: "3:4",
      includeCopy: true,
      platform: "xiaohongshu",
    },
  },
  {
    id: "novel_promo",
    templateId: "tpl_novel_promo_studio",
    icon: "📖",
    badge: "漫剧与视频",
    title: "小说漫画推文工坊",
    desc: "导入全本小说或粘贴短篇 → AI 拆解分集与设定圣经锁脸锁声 → 漫剧出图 → 多角色配音视频合成",
    controls: {
      novelCompact: true,
    },
    defaults: {
      novelCompact: false,
    },
  },
];

export function getPresetDef(presetId) {
  return CANVAS_PRESETS.find((p) => p.id === presetId) || null;
}

function isStyleUnlockedFree(st) {
  if (!st || !st.number) return false;
  if (st.locked === true || st.requiresUnlock === true) return false;
  if (Number(st.priceCents || st.price || 0) > 0 && st.unlocked !== true && st.owned !== true && st.isCustom !== true) {
    return false;
  }
  return true;
}

export function pickDistinctFreeStyles(catalog, count = 1, preferred = []) {
  const styles = Array.isArray(catalog?.styles) ? catalog.styles : [];
  const out = [];
  const seen = new Set();
  const pushCode = (code) => {
    const c = String(code || "").trim();
    if (!c || seen.has(c.toUpperCase())) return;
    seen.add(c.toUpperCase());
    out.push(c);
  };
  for (const p of Array.isArray(preferred) ? preferred : []) {
    if (out.length >= count) break;
    pushCode(p);
  }
  const pool = styles.filter(isStyleUnlockedFree);
  const fallbackPool = pool.length ? pool : styles;
  const firstRand = randomFreeStyleCode(catalog?.styles);
  if (firstRand && out.length < count) pushCode(firstRand);
  for (const st of fallbackPool) {
    if (out.length >= count) break;
    pushCode(st.number);
  }
  if (!out.length) pushCode("FA-002");
  return out;
}

export function defaultPresetConfig(presetId, catalog) {
  const def = getPresetDef(presetId);
  const base = { ...(def?.defaults || {}) };
  const styleCnt = presetId === "style_matrix" ? (base.styleCount || 3) : 1;
  base.styleIds = pickDistinctFreeStyles(catalog, styleCnt);
  return base;
}

function platformLabel(id) {
  return PLATFORM_OPTIONS.find((p) => p.id === id)?.label || "小红书";
}

function defaultCharacterLabels(count) {
  if (count === 1) return ["主角"];
  if (count === 2) return ["角色 A", "角色 B"];
  return Array.from({ length: count }, (_, i) => `角色 ${i + 1}`);
}

function styleRecsFromIds(ids, catalog) {
  const styles = Array.isArray(catalog?.styles) ? catalog.styles : [];
  return ids.map((id) => {
    const obj = styles.find((s) => String(s.number || "").toUpperCase() === String(id || "").toUpperCase());
    return {
      id,
      name: obj ? resourceName(obj) : id,
      image: obj?.image || "",
      reason: "免费/已解锁推荐手绘画风",
    };
  });
}

function makeCharacterRefNodes(count, view, startY = 36) {
  const safeView = view === "four_view" ? "four_view" : "three_view";
  const labels = defaultCharacterLabels(count);
  return labels.map((label, i) => ({
    id: count === 1 ? "ref_char_1" : `ref_char_${i + 1}`,
    type: "reference",
    title: `第1步 · 「${label}」角色定妆`,
    sourceMode: "generate",
    portraitRatio: "16:9",
    portraitView: safeView,
    portraitCount: 1,
    refMode: "bundle",
    defaultRole: "角色长相",
    defaultNote: "",
    refs: [],
    x: 36,
    y: startY + i * 390,
  }));
}

/**
 * Builds a guaranteed-valid workflow proposal for any of the 7 core presets.
 */
export function buildPresetProposal(presetId, rawConfig, { catalog, builtins } = {}) {
  const def = getPresetDef(presetId) || CANVAS_PRESETS[1];
  const cfg = {
    ...defaultPresetConfig(def.id, catalog),
    ...(rawConfig || {}),
  };
  const topic = String(cfg.topic || "").trim();
  const charCount = Math.max(0, Math.min(6, Number(cfg.characterCount ?? def.defaults.characterCount ?? 0) || 0));
  const portraitView = cfg.portraitView === "four_view" ? "four_view" : "three_view";
  const viewLabel = portraitView === "four_view" ? "四视图" : "三视图";
  const maxPages = def.id === "style_matrix" ? 10 : (def.id === "xhs_batch" ? 20 : 24);
  const pageCount = Math.max(1, Math.min(maxPages, Number(cfg.pageCount ?? def.defaults.pageCount ?? 1) || 1));
  const ratio = String(cfg.ratio || def.defaults.ratio || "3:4");
  const includeCopy = Boolean(cfg.includeCopy);
  const platform = String(cfg.platform || def.defaults.platform || "xiaohongshu");
  const platName = platformLabel(platform);

  const neededStyles = def.id === "style_matrix" ? Math.max(2, Math.min(8, Number(cfg.styleCount || 3))) : 1;
  const styleIds = pickDistinctFreeStyles(catalog, neededStyles, cfg.styleIds);
  cfg.styleIds = styleIds;
  const primaryStyle = styleIds[0] || "FA-002";
  const recStyles = styleRecsFromIds(styleIds, catalog);

  if (def.id === "novel_promo") {
    const compact = Boolean(cfg.novelCompact);
    const tpl = (builtins || []).find((t) => t.id === "tpl_novel_promo_studio");
    const tplData = tpl ? (typeof tpl.data === "string" ? JSON.parse(tpl.data) : (tpl.data || tpl)) : null;
    let nodes = tplData?.nodes
      ? JSON.parse(JSON.stringify(tplData.nodes))
      : [
          { id: "novel_book1", type: "novel_book", title: "1. 小说导入与管理", x: 24, y: 52 },
          { id: "novel_src1", type: "novel_source", title: "2. 本章原文与分集", x: 412, y: 52, narrativePov: "first_person", adaptStyle: "viral_hook", defaultImageCount: 7 },
          { id: "novel_bible1", type: "novel_bible", title: "3. 角色与场景设定", x: 800, y: 52, style: primaryStyle, narrativePov: "first_person" },
          { id: "novel_dir1", type: "novel_director", title: "4. 漫画推文导演台", x: 1196, y: 52, formatStrategy: "hybrid_promo", styleStrategy: "single", style1: primaryStyle, layout: "SB-002", comicNarration: false, comicBubble: true, ratio: "3:4", gateMode: "plan_first" },
          { id: "novel_video1", type: "novel_video", title: "5. 漫剧视频合成", x: 1592, y: 52, narratorVoiceId: "zh_male_dayi_saturn_bigtts", dialogueEnabled: true, bgmMood: "auto", sfxEnabled: true, atmosphereMode: "auto", subtitleStyle: "none" },
        ];
    let edges = tplData?.edges
      ? JSON.parse(JSON.stringify(tplData.edges))
      : [
          { id: "e_np0", from: "novel_book1", to: "novel_src1" },
          { id: "e_np1", from: "novel_src1", to: "novel_bible1" },
          { id: "e_np2", from: "novel_src1", to: "novel_dir1" },
          { id: "e_np3", from: "novel_bible1", to: "novel_dir1" },
          { id: "e_np4", from: "novel_dir1", to: "novel_video1" },
        ];
    if (compact) {
      nodes = nodes.filter((n) => n.type !== "novel_book" && n.type !== "novel_video");
      const keep = new Set(nodes.map((n) => n.id));
      edges = edges.filter((e) => keep.has(e.from) && keep.has(e.to));
      nodes.forEach((n, i) => {
        n.x = 36 + i * 400;
        if (n.type === "novel_source") n.title = "1. 故事原文与分集";
        if (n.type === "novel_bible") n.title = "2. 角色与场景设定";
        if (n.type === "novel_director") n.title = "3. 漫画推文导演台";
      });
    }
    nodes.forEach((n) => {
      if (n.type === "novel_bible" && primaryStyle) n.style = primaryStyle;
      if (n.type === "novel_director" && primaryStyle) {
        n.style1 = primaryStyle;
        n.comicNarration = false;
        n.comicBubble = true;
      }
    });
    const nodePreview = compact
      ? [
          { id: "novel_src1", type: "novel_source", label: "📖 故事原文与分集", detail: "粘贴短篇或章节，AI 拆解高完读分集大纲" },
          { id: "novel_bible1", type: "novel_bible", label: "🎭 角色与场景设定", detail: `每位角色独立三视图定妆 · 画风 ${primaryStyle}` },
          { id: "novel_dir1", type: "novel_director", label: "🎬 漫画推文导演台", detail: "沉浸漫剧混排出图（随时可再接视频节点）" },
        ]
      : [
          { id: "novel_book1", type: "novel_book", label: "📚 小说导入与管理", detail: "导入 .txt/.md 全本书源、检索名场面与章节管理" },
          { id: "novel_src1", type: "novel_source", label: "📖 本章原文与分集", detail: "AI 拆解高完读分集大纲与开场钩子" },
          { id: "novel_bible1", type: "novel_bible", label: "🎭 角色与场景设定", detail: `每位角色独立三视图与专属配音音色 · 画风 ${primaryStyle}` },
          { id: "novel_dir1", type: "novel_director", label: "🎬 漫画推文导演台", detail: "沉浸漫剧混排与打样后连做 10 篇" },
          { id: "novel_video1", type: "novel_video", label: "🎞️ 漫剧视频合成", detail: "火山多角色有声演播 + 9:16 动态漫成片" },
        ];
    return {
      presetId: def.id,
      presetConfig: cfg,
      title: compact ? "漫剧图文工坊（精简版）" : "小说漫画推文与视频工坊",
      summary: compact
        ? "3 节点精简漫剧图文流水线：粘贴原文 → 角色与场景独立三视图 → 漫剧导演台出图"
        : "5 节点连载漫剧流水线：全本导入选段 → 本章分集拆解 → 角色与场景设定 → 漫剧导演台 → 9:16 动态漫视频合成",
      workflowType: "novel_promo",
      nodePreview,
      recommendedStyles: recStyles,
      nodes,
      edges,
    };
  }

  if (def.id === "xhs_batch") {
    const nodes = [
      {
        id: "persona1",
        type: "persona",
        title: "1. 博主身份",
        x: 40,
        y: 56,
        presetId: "__custom__",
        name: topic ? `${topic.slice(0, 12)}博主` : "垂直赛道博主",
        niche: topic || "",
        audience: "",
        tone: "干货种草",
        pillars: "",
        taboos: "",
        ipDescription: "",
        ipRefMode: charCount > 0 ? "auto" : "none",
        defaultRatio: "3:4",
        defaultImageCount: pageCount,
      },
      {
        id: "topics1",
        type: "topics",
        title: "2. 批量选题清单",
        x: 440,
        y: 56,
        defaultImageCount: pageCount,
        generateCount: 6,
        direction: topic || "",
        items: [],
      },
      {
        id: "batch1",
        type: "batch_runner",
        title: "3. 轮询出图 + 文案工厂",
        x: 840,
        y: 56,
        gateMode: "canary",
        styleStrategy: "single",
        style1: primaryStyle,
        layout: "",
        ratio: "3:4",
        ipRefMode: charCount > 0 ? "auto" : "none",
        onError: "pause",
        resolution: "1k",
        platform: "xiaohongshu",
        tone: "干货种草",
      },
    ];
    const edges = [
      { id: "e_xb1", from: "persona1", to: "topics1" },
      { id: "e_xb2", from: "persona1", to: "batch1" },
      { id: "e_xb3", from: "topics1", to: "batch1" },
    ];
    const refNodes = makeCharacterRefNodes(charCount, portraitView, 470);
    refNodes.forEach((rn, i) => {
      nodes.push(rn);
      edges.push({ id: `e_xb_ref_${i + 1}`, from: rn.id, to: "batch1" });
    });
    const nodePreview = [
      { id: "persona1", type: "persona", label: "🪪 博主身份", detail: topic ? `定位：${topic.slice(0, 18)}` : "定义垂直赛道、目标受众与口吻" },
      ...refNodes.map((rn) => ({
        id: rn.id,
        type: "reference",
        label: `🧑‍🎨 ${rn.title.replace(/^第1步 · /, "")}`,
        detail: `独立 16:9 ${viewLabel}定妆锁脸`,
      })),
      { id: "topics1", type: "topics", label: "📋 批量选题", detail: `每篇 ${pageCount} 图 · AI 批量出题并支持 .txt` },
      { id: "batch1", type: "batch_runner", label: "🔁 轮询出图+文", detail: `画风 ${primaryStyle} · 逐篇出图+配文+组装笔记` },
    ];
    return {
      presetId: def.id,
      presetConfig: cfg,
      title: topic ? `${topic.slice(0, 14)} · 批量工厂` : "批量内容工厂",
      summary: `${nodes.length} 节点批量流水线：博主身份${charCount > 0 ? ` + ${charCount} 位独立角色定妆` : ""} → 批量选题（每篇 ${pageCount} 图）→ 轮询出图与配文`,
      workflowType: "xhs_batch",
      nodePreview,
      recommendedStyles: recStyles,
      nodes,
      edges,
    };
  }

  // Custom graph deterministic presets: single_poster, single_post, role_series, sticker_pack, style_matrix
  const nodes = [];
  const edges = [];
  const refNodes = makeCharacterRefNodes(charCount, portraitView, 36);
  refNodes.forEach((rn) => nodes.push(rn));

  const paramY = refNodes.length > 0 ? 36 + refNodes.length * 390 : 36;
  const isMatrix = def.id === "style_matrix";
  const isSticker = def.id === "sticker_pack";
  const isPoster = def.id === "single_poster";
  const isPureImage = isSticker || isMatrix;

  let prompts = [];
  let layouts = [];
  if (isPoster) {
    prompts = [topic || ""];
    layouts = ["SC-001"];
  } else if (isSticker) {
    prompts = Array.from({ length: pageCount }, (_, i) => {
      const emo = DEFAULT_STICKER_EMOTIONS[i % DEFAULT_STICKER_EMOTIONS.length];
      return topic ? `主题：${topic}，表情动作「${emo}」，纯白或浅色干净背景\n文案：${emo}` : `主题：主角表情包「${emo}」，纯白或浅色干净背景\n文案：${emo}`;
    });
    layouts = [""];
  } else if (isMatrix) {
    prompts = Array.from({ length: pageCount }, (_, i) =>
      i === 0 ? (topic || "") : ""
    );
    layouts = [""];
  } else {
    prompts = Array.from({ length: pageCount }, (_, i) => {
      if (pageCount === 1) return topic || "";
      return topic ? `主题：${topic}（第 ${i + 1} 页分镜）` : "";
    });
    const pool = def.id === "role_series" ? SAFE_STORY_LAYOUTS : SAFE_MULTI_LAYOUTS;
    layouts = Array.from({ length: pageCount }, (_, i) => pool[i % pool.length]);
  }

  const paramMode = isMatrix ? "cartesian" : (pageCount > 1 ? "zip" : "cartesian");
  const fieldOrder = isPureImage
    ? ["prompt", "style1", "ratio", "mode"]
    : ["prompt", "style1", "layout", "ratio", "mode"];
  const fields = {
    prompt: prompts,
    style1: isMatrix ? styleIds : [primaryStyle],
    ratio: [ratio],
    mode: [isPureImage ? "pure-image" : "graphic-text"],
  };
  if (!isPureImage) {
    fields.layout = pageCount === 1 ? [layouts[0] || "SC-001"] : layouts;
  }

  const stepOffset = refNodes.length > 0 ? 1 : 0;
  const paramTitle = isPoster
    ? `第${1 + stepOffset}步 · 画面参数`
    : (isMatrix
        ? `第${1 + stepOffset}步 · 主题 × 画风矩阵`
        : (isSticker
            ? `第${1 + stepOffset}步 · ${pageCount} 个表情词`
            : `第${1 + stepOffset}步 · ${pageCount} 页分镜参数`));
  nodes.push({
    id: "params",
    type: "parameters",
    title: paramTitle,
    mode: paramMode,
    x: 36,
    y: paramY,
    fieldOrder,
    fields,
    themeRefHints: prompts.map(() => ""),
  });

  const outCount = isMatrix ? pageCount * styleIds.length : pageCount;
  nodes.push({
    id: "output",
    type: "output",
    title: `第${2 + stepOffset}步 · 批量出图`,
    mode: "cartesian",
    repeat: 1,
    resolution: "1k",
    x: 500,
    y: 52,
  });

  refNodes.forEach((rn, i) => {
    edges.push({ id: `e_ref_${i + 1}_out`, from: rn.id, to: "output" });
  });
  edges.push({ id: "e_param_out", from: "params", to: "output" });

  if (includeCopy && !isPoster && !isSticker && !isMatrix) {
    nodes.push({
      id: "copy1",
      type: "copy",
      title: `${platName}文案`,
      platform,
      tone: def.id === "role_series" ? "温暖治愈" : "干货种草",
      requirement: "",
      x: 500,
      y: 380,
    });
    nodes.push({
      id: "post1",
      type: "post",
      title: `${platName}笔记`,
      platform,
      x: 940,
      y: 196,
    });
    refNodes.forEach((rn, i) => {
      edges.push({ id: `e_ref_${i + 1}_copy`, from: rn.id, to: "copy1" });
    });
    edges.push({ id: "e_param_copy", from: "params", to: "copy1" });
    edges.push({ id: "e_out_post", from: "output", to: "post1" });
    edges.push({ id: "e_copy_post", from: "copy1", to: "post1" });
  }

  const nodePreview = [
    ...refNodes.map((rn) => ({
      id: rn.id,
      type: "reference",
      label: `🧑‍🎨 ${rn.title.replace(/^第1步 · /, "")}`,
      detail: `独立 16:9 ${viewLabel}定妆`,
    })),
    {
      id: "params",
      type: "parameters",
      label: `🎛️ ${paramTitle.replace(/^第\d+步 · /, "")}`,
      detail: isMatrix
        ? `${pageCount} 主题 × ${styleIds.length} 画风 · ${ratio}`
        : `${pageCount} 页 · ${ratio} · 画风 ${primaryStyle}`,
    },
    {
      id: "output",
      type: "output",
      label: "🚀 批量出图",
      detail: `预计 ${outCount} 张 · 每题重复 1`,
    },
    ...(includeCopy && !isPoster && !isSticker && !isMatrix
      ? [
          { id: "copy1", type: "copy", label: `📝 ${platName}文案`, detail: "同步生成标题、正文与标签" },
          { id: "post1", type: "post", label: `📕 ${platName}笔记`, detail: "自动汇聚成图与文案预览" },
        ]
      : []),
  ];

  const title = topic
    ? `${topic.slice(0, 16)}`
    : def.title;
  const summary = isMatrix
    ? `${charCount > 0 ? "1 位主角锁脸 × " : ""}${pageCount} 主题 × ${styleIds.length} 款画风（共 ${outCount} 张）`
    : `${charCount > 0 ? `${charCount} 位独立角色 ${viewLabel}定妆${charCount > 1 ? "（并行）" : ""} → ` : ""}${pageCount} 张 ${ratio} 出图${includeCopy && !isPoster && !isSticker ? ` + ${platName}文案笔记` : ""}`;

  return {
    presetId: def.id,
    presetConfig: cfg,
    title,
    summary,
    workflowType: "custom_graph",
    nodePreview,
    recommendedStyles: recStyles,
    nodes,
    edges,
  };
}

/**
 * Injects lightweight Slot-Fill JSON returned by POST /api/canvas/architect/fill
 * directly into a deterministic blueprint proposal without altering topology.
 */
export function applySlotFillToProposal(proposal, fill) {
  if (!proposal || !fill || typeof fill !== "object") return proposal;
  if (typeof fill.title === "string" && fill.title.trim()) {
    proposal.title = fill.title.trim().slice(0, 24);
  }
  const nodes = Array.isArray(proposal.nodes) ? proposal.nodes : [];
  const refNodes = nodes.filter((n) => n.type === "reference");
  const chars = Array.isArray(fill.characters) ? fill.characters : [];
  refNodes.forEach((rn, i) => {
    const ch = chars[i];
    if (!ch || typeof ch !== "object") return;
    const name = String(ch.name || "").trim();
    const app = String(ch.appearance || "").trim();
    if (name) rn.title = `第1步 · 「${name}」角色定妆`;
    if (app) rn.defaultNote = app;
  });

  if (proposal.workflowType === "xhs_batch") {
    const persona = nodes.find((n) => n.type === "persona");
    if (persona && fill.persona && typeof fill.persona === "object") {
      if (fill.persona.name) persona.name = String(fill.persona.name).trim();
      if (fill.persona.niche) persona.niche = String(fill.persona.niche).trim();
      if (fill.persona.audience) persona.audience = String(fill.persona.audience).trim();
      if (fill.persona.tone) persona.tone = String(fill.persona.tone).trim();
      if (fill.persona.pillars) persona.pillars = String(fill.persona.pillars).trim();
      if (fill.persona.taboos) persona.taboos = String(fill.persona.taboos).trim();
      if (chars[0]?.appearance) persona.ipDescription = String(chars[0].appearance).trim();
    }
    const topics = nodes.find((n) => n.type === "topics");
    const pages = Array.isArray(fill.pages) ? fill.pages : [];
    if (topics && pages.length) {
      const defImgCnt = Number(topics.defaultImageCount || proposal.presetConfig?.pageCount || 6);
      topics.items = pages.slice(0, 6).map((pg, i) => ({
        id: `tp_fill_${i + 1}`,
        topic: String(pg.topic || "").trim(),
        angle: String(pg.copy || "").trim(),
        imageCount: defImgCnt,
        enabled: true,
        status: "pending",
      })).filter((it) => it.topic);
    }
    return proposal;
  }

  const paramsNode = nodes.find((n) => n.type === "parameters");
  const pages = Array.isArray(fill.pages) ? fill.pages : [];
  if (paramsNode && paramsNode.fields && pages.length) {
    const formattedPrompts = pages.map((pg) => {
      const t = String(pg?.topic || "").trim();
      const c = String(pg?.copy || "").trim();
      if (!t && !c) return "";
      if (proposal.presetId === "style_matrix") return t || c;
      if (t && c) return `主题：${t}\n文案：${c}`;
      return t || c;
    });
    paramsNode.fields.prompt = formattedPrompts;
    paramsNode.themeRefHints = formattedPrompts.map(() => "");
    if (Array.isArray(paramsNode.fields.layout) && proposal.presetId !== "sticker_pack" && proposal.presetId !== "style_matrix") {
      const pool = proposal.presetId === "role_series" ? SAFE_STORY_LAYOUTS : SAFE_MULTI_LAYOUTS;
      paramsNode.fields.layout = pages.map((pg, i) => String(pg?.layout || "").trim() || pool[i % pool.length]);
    }
    if (proposal.presetId !== "style_matrix" && formattedPrompts.length > 1) {
      paramsNode.mode = "zip";
    }
  }
  const copyNode = nodes.find((n) => n.type === "copy");
  if (copyNode && typeof fill.copyRequirement === "string" && fill.copyRequirement.trim()) {
    copyNode.requirement = fill.copyRequirement.trim();
  }
  if (Array.isArray(proposal.nodePreview)) {
    proposal.nodePreview.forEach((np) => {
      const rn = refNodes.find((r) => r.id === np.id);
      if (rn) np.label = `🧑‍🎨 ${rn.title.replace(/^第1步 · /, "")}`;
    });
  }
  return proposal;
}
