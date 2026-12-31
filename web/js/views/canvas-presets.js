import { randomFreeStyleCode, resourceName } from "./studio-controls.js";
import { getWallpaperPackPresets } from "./canvas-device-mockup.js";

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

// Ordered e-commerce套图 sequence using built-in EC-* layouts (#836).
export const SAFE_ECOMMERCE_LAYOUTS = [
  "EC-001",
  "EC-005",
  "EC-009",
  "EC-010",
  "EC-003",
  "EC-008",
  "EC-006",
  "EC-007",
  "EC-012",
  "EC-013",
  "EC-002",
  "EC-004",
];

const PRESET_HABITS_STORAGE_KEY = "handraw:canvas-preset-habits:v1";

function readAllPresetHabits() {
  try {
    const raw = localStorage.getItem(PRESET_HABITS_STORAGE_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw);
    return parsed && typeof parsed === "object" ? parsed : {};
  } catch {
    return {};
  }
}

export function loadPresetHabits(presetId) {
  if (!presetId) return null;
  const all = readAllPresetHabits();
  const hit = all[presetId];
  return hit && typeof hit === "object" ? hit : null;
}

export function savePresetHabits(presetId, patch) {
  if (!presetId || !patch || typeof patch !== "object") return;
  try {
    const all = readAllPresetHabits();
    const prev = all[presetId] && typeof all[presetId] === "object" ? all[presetId] : {};
    const next = { ...prev };
    for (const k of ["ratio", "pageCount", "characterCount", "portraitView", "includeCopy", "platform", "styleCount", "packPreset", "sampleCount", "finalResolution"]) {
      if (patch[k] !== undefined && patch[k] !== null && patch[k] !== "") next[k] = patch[k];
    }
    if (Array.isArray(patch.styleIds) && patch.styleIds.length) {
      next.styleIds = patch.styleIds.map((x) => String(x || "").trim()).filter(Boolean).slice(0, 8);
    }
    if (Array.isArray(patch.layouts) && patch.layouts.length) {
      next.layouts = patch.layouts.map((x) => String(x || "").trim().toUpperCase()).filter(Boolean).slice(0, 24);
    }
    all[presetId] = next;
    localStorage.setItem(PRESET_HABITS_STORAGE_KEY, JSON.stringify(all));
  } catch {}
}

export function clearPresetHabits(presetId) {
  if (!presetId) return;
  try {
    const all = readAllPresetHabits();
    delete all[presetId];
    localStorage.setItem(PRESET_HABITS_STORAGE_KEY, JSON.stringify(all));
  } catch {}
}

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
    id: "ecommerce_batch",
    templateId: "tpl_ecommerce_batch",
    icon: "🛍️",
    badge: "固定产品图",
    title: "电商套图批量出图",
    desc: "固定产品参考图 + 固定画风 + 按顺序排布 EC-* 电商图型，支持 AI 一键填词或任意表格智能导入，每页可独立调整背景与过场人物",
    topicPlaceholder: "例如：轻量316不锈钢保温杯，一键弹盖，12小时长效保温，主打职场通勤与户外露营",
    controls: {
      topic: true,
      pageCount: [4, 6, 8, 12],
      ratio: ["3:4", "1:1", "9:16", "16:9"],
      includeCopy: false,
      platform: false,
    },
    defaults: {
      topic: "",
      characterCount: 0,
      portraitView: "three_view",
      pageCount: 6,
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
    id: "wallpaper_suite",
    templateId: "tpl_wallpaper_suite",
    icon: "🖼️",
    badge: "同图五端+样机",
    title: "壁纸五件套工作台",
    desc: "先 1K 试样定稿 1 张（或直接拖入成图），再严格保持同一张壁纸画面，无缝延展 PC / 笔记本 / 平板 / 手机 / 手表五端不同尺寸与展示样机（绝不换主题）",
    topicPlaceholder: "例如：秋日窗边打盹的橘猫书房（只填单张主图主题）",
    controls: {
      topic: true,
      packPreset: ["classic", "creator", "ultrawide"],
      sampleCount: [1, 2, 4],
      finalResolution: ["1k", "2k", "4k"],
      includeCopy: true,
    },
    defaults: {
      topic: "",
      packPreset: "classic",
      sampleCount: 2,
      finalResolution: "2k",
      includeCopy: false,
      platform: "xiaohongshu",
    },
  },
  {
    id: "image_fission",
    templateId: "tpl_image_fission",
    icon: "🧬",
    badge: "1图裂变多张",
    title: "图片裂变工作流",
    desc: "输入 1 张源图，按你指定的裂变方向（四季/视角/新场景/光影/自定义指令）批量裂变多张同主题不同画面，还可自由衔接壁纸五件套",
    topicPlaceholder: "补充自定义裂变方向（例如：裂变成春夏秋冬四景，或周一到周五打工日常）",
    controls: {
      fissionDirection: ["seasons", "angles", "scenes", "moods", "ecommerce", "custom"],
      topic: true,
      pageCount: [4, 6, 8],
      ratio: ["16:9", "3:4", "9:16", "1:1"],
      finalResolution: ["1k", "2k", "4k"],
      includeWallpaperChain: true,
      includeCopy: true,
    },
    defaults: {
      fissionDirection: "seasons",
      topic: "",
      pageCount: 4,
      ratio: "16:9",
      finalResolution: "2k",
      includeWallpaperChain: false,
      includeCopy: false,
      platform: "xiaohongshu",
    },
  },
];

// Kept internal for backwards-compatible programmatic buildPresetProposal("novel_promo") calls in tests (#989).
const LEGACY_NOVEL_PROMO_PRESET = {
  id: "novel_promo",
  templateId: "tpl_novel_promo_studio",
  icon: "📖",
  badge: "漫剧与视频",
  title: "小说漫画推文工坊",
  desc: "从「有声漫」选章或粘贴短篇 → AI 分集与资产库定妆锁脸 → 漫画导演台出图 → 漫剧视频合成",
  controls: {
    novelCompact: false,
  },
  defaults: {
    novelCompact: false,
  },
};

export const FISSION_DIRECTIONS = [
  {
    id: "seasons",
    label: "四季/时辰变换",
    hint: "保持原图主题与画风基因，裂变春夏秋冬或晨/午/暮/夜不同时间光影",
    seeds: [
      "裂变方向：春日清晨柔光——薄雾初散、嫩绿新芽与柔和晨光衬托同主题画面，保持源图画风与配色基因，纯净无文字",
      "裂变方向：盛夏午后晴空——通透明亮日光、浓郁绿荫与斑驳光影展现活力氛围，保持源图画风与核心主题，纯净无文字",
      "裂变方向：金秋黄昏暖阳——斜阳长影、琥珀枫叶与温暖晚霞营造治愈故事感，保持源图画风与核心主题，纯净无文字",
      "裂变方向：冬夜静谧微光——轻雪飘落、静谧蓝调夜色与温暖室内灯火交织，保持源图画风与核心主题，纯净无文字",
      "裂变方向：雨后初霁微光——湿润空气、地面倒影与云缝透出的丁达尔光线，保持源图画风与核心主题，纯净无文字",
      "裂变方向：深夜星河微光——深邃夜空星点与柔和月光轻拂主体轮廓，保持源图画风与核心主题，纯净无文字",
    ],
  },
  {
    id: "angles",
    label: "景别/视角变换",
    hint: "同主题不同镜头语言：远景全景 / 中景 / 特写 / 俯拍 / 仰拍",
    seeds: [
      "裂变方向：宏大远景全景视角——拉远机位呈现完整空间环境与纵深层次，保持源图画风与主题，纯净无文字",
      "裂变方向：沉浸中景叙事视角——黄金分割中景突出主体与周围环境细节互动，保持源图画风与主题，纯净无文字",
      "裂变方向：细腻微距特写视角——近景聚焦核心元素材质纹理与光影细节，浅景深虚化背景，保持源图画风，纯净无文字",
      "裂变方向：高空微俯拍视角——从斜上方俯瞰整体构图秩序与场景几何美感，保持源图画风与主题，纯净无文字",
      "裂变方向：低机位仰拍视角——低角度仰视增强画面张力与天空留白空间感，保持源图画风与主题，纯净无文字",
      "裂变方向：侧逆光剪影视角——从侧面切入捕捉轮廓光与空气透视感，保持源图画风与主题，纯净无文字",
    ],
  },
  {
    id: "scenes",
    label: "同系新场景延展",
    hint: "保留源图画风与核心主角/物件，延展到不同地点与剧情瞬间",
    seeds: [
      "裂变方向：同系场景延展 1（静谧窗边角落）——保持源图画风与核心元素，置于温暖自然光洒落的室内窗边新场景，纯净无文字",
      "裂变方向：同系场景延展 2（林间小径漫步）——保持源图画风与核心元素，置于微风拂过树影婆娑的户外自然场景，纯净无文字",
      "裂变方向：同系场景延展 3（街角咖啡馆/市集）——保持源图画风与核心元素，融入富有生活烟火气的街角空间，纯净无文字",
      "裂变方向：同系场景延展 4（海边/山巅眺望）——保持源图画风与核心元素，置于开阔治愈的海岸或山巅远眺画面，纯净无文字",
      "裂变方向：同系场景延展 5（雨夜暖灯小屋）——保持源图画风与核心元素，置于窗外细雨、屋内暖灯的温馨夜晚场景，纯净无文字",
      "裂变方向：同系场景延展 6（花海/草坪野餐）——保持源图画风与核心元素，置于开阔明媚的户外花海草坪场景，纯净无文字",
    ],
  },
  {
    id: "moods",
    label: "光影/情绪变体",
    hint: "同主题切换不同色彩情绪：暖阳治愈 / 蓝调静谧 / 霓虹梦幻 / 复古胶片",
    seeds: [
      "裂变方向：暖阳治愈奶油色调——柔光漫射、温暖米黄与低饱和柔和氛围，保持源图画风与核心主题，纯净无文字",
      "裂变方向：清冷静谧莫兰迪蓝调——静谧冷雾、清澈水光与克制高级感，保持源图画风与核心主题，纯净无文字",
      "裂变方向：梦幻霓虹暮色光晕——晚霞紫粉与柔和荧光点缀出奇幻浪漫氛围，保持源图画风与核心主题，纯净无文字",
      "裂变方向：复古胶片暖褐质感——轻微颗粒、怀旧暖棕光影与故事电影感，保持源图画风与核心主题，纯净无文字",
      "裂变方向：高对比戏剧光影——明暗交错的斜射光柱突出立体感与层次，保持源图画风与核心主题，纯净无文字",
      "裂变方向：清新水彩春日明调——轻盈通透的淡彩与干净呼吸感，保持源图画风与核心主题，纯净无文字",
    ],
  },
  {
    id: "ecommerce",
    label: "电商多场景卖点",
    hint: "保持同一产品外观，裂变居家 / 办公 / 户外 / 细节特写 / 礼盒场景",
    seeds: [
      "裂变方向：简约棚拍高级主图——严格保持源图产品外观材质，干净柔和渐变背景与精准高光布光，纯净无文字",
      "裂变方向：温馨居家使用场景——严格保持源图产品外观，置于原木桌面与自然窗光的真实生活空间，纯净无文字",
      "裂变方向：高效办公桌搭场景——严格保持源图产品外观，搭配清爽桌面物件展现现代质感，纯净无文字",
      "裂变方向：户外阳光便携场景——严格保持源图产品外观，置于户外露营或咖啡桌自然日光下，纯净无文字",
      "裂变方向：材质工艺微距特写——严格保持源图产品外观，近景聚焦核心纹理质感与精致做工细节，纯净无文字",
      "裂变方向：礼盒氛围陈列场景——严格保持源图产品外观，搭配精致礼盒与温暖氛围布景，纯净无文字",
    ],
  },
  {
    id: "custom",
    label: "自定义方向",
    hint: "完全由你用一句话指定裂变方式与方向",
    seeds: [
      "裂变变体 1：保留源图画风、主色调与核心主题基因，按自定义裂变方向创作第 1 个差异化新画面，构图完整，纯净无文字",
      "裂变变体 2：保留源图画风、主色调与核心主题基因，按自定义裂变方向创作第 2 个差异化新画面，构图完整，纯净无文字",
      "裂变变体 3：保留源图画风、主色调与核心主题基因，按自定义裂变方向创作第 3 个差异化新画面，构图完整，纯净无文字",
      "裂变变体 4：保留源图画风、主色调与核心主题基因，按自定义裂变方向创作第 4 个差异化新画面，构图完整，纯净无文字",
    ],
  },
];

function buildSameImageWallpaperPrompts(pack) {
  return (pack?.slots || []).map((slot) =>
    `严格保持参考定稿图的同一张壁纸画面、同一核心主体、场景与光影细节（严禁更换主题、严禁重画新场景或新增无关元素），仅按「${slot.label}（${slot.ratio}）」屏幕比例做边缘背景自然无缝外扩延展与安全区适配：${slot.hint}；纯净壁纸画面，严禁出现任何文字、水印、LOGO、时间数字或设备屏幕边框`
  );
}

const SAME_IMAGE_MASTER_REF_NOTE =
  "【严禁换主题！严格保持同一张壁纸画面】完整保留参考定稿图的同一场景、同一主体、同一构图元素、笔触与光影细节；绝不更换主题、绝不改画新物件，仅按目标屏幕比例对边缘背景做自然无缝外扩延展（outpainting）与安全区微调，禁止变形拉伸，画面中严禁出现设备边框、文字或水印";

export function buildWallpaperAdapterSubflow({
  packPreset = "classic",
  finalResolution = "2k",
  primaryStyle = "FA-002",
  originX = 840,
  originY = 56,
  idPrefix = "",
} = {}) {
  const packs = getWallpaperPackPresets();
  const safePackId = packs[packPreset] ? packPreset : "classic";
  const pack = packs[safePackId];
  const res = ["1k", "2k", "4k"].includes(finalResolution) ? finalResolution : "2k";
  const p = idPrefix ? `${idPrefix}_` : "";
  const refId = `${p}ref_master`;
  const paramsId = `${p}params_suite`;
  const outId = `${p}out_suite`;
  const mockupId = `${p}mockup1`;

  const nodes = [
    {
      id: refId,
      type: "reference",
      title: "定稿锁定（选 1 张图，同图适配五端）",
      sourceMode: "upload",
      refMode: "bundle",
      defaultRole: "垫图重绘",
      defaultNote: SAME_IMAGE_MASTER_REF_NOTE,
      refs: [],
      x: originX,
      y: originY,
    },
    {
      id: paramsId,
      type: "parameters",
      title: `五端同图尺寸适配模板（${pack.label}）`,
      presetId: "wallpaper_suite",
      mode: "zip",
      x: originX,
      y: originY + 504,
      fieldOrder: ["prompt", "style1", "ratio", "mode", "fileName"],
      fields: {
        prompt: buildSameImageWallpaperPrompts(pack),
        style1: [primaryStyle],
        ratio: pack.slots.map((s) => s.ratio),
        mode: ["pure-image"],
        fileName: pack.slots.map((s) => s.fileName),
      },
      themeRefHints: pack.slots.map(() => ""),
    },
    {
      id: outId,
      type: "output",
      title: "五端同图高清批量出图",
      mode: "cartesian",
      resolution: res,
      repeat: 1,
      x: originX + 440,
      y: originY + 164,
    },
    {
      id: mockupId,
      type: "device_mockup",
      title: "多设备样机首图与像素打包",
      packPreset: safePackId,
      resolutionTier: res,
      aspect: "4:3",
      backdrop: "auto",
      x: originX + 820,
      y: originY + 164,
    },
  ];
  const edges = [
    { id: `e_${p}wp_ref_out`, from: refId, to: outId },
    { id: `e_${p}wp_par_out`, from: paramsId, to: outId },
    { id: `e_${p}wp_out_mk`, from: outId, to: mockupId },
    { id: `e_${p}wp_ref_mk`, from: refId, to: mockupId },
  ];
  return { nodes, edges, entryNodeId: refId, outputNodeId: outId, mockupNodeId: mockupId, pack };
}

export function buildImageFissionSubflow({
  fissionDirection = "seasons",
  topic = "",
  pageCount = 4,
  ratio = "16:9",
  finalResolution = "2k",
  primaryStyle = "FA-002",
  originX = 40,
  originY = 56,
  idPrefix = "",
} = {}) {
  const dirObj = FISSION_DIRECTIONS.find((d) => d.id === fissionDirection) || FISSION_DIRECTIONS[0];
  const cnt = Math.max(2, Math.min(12, Number(pageCount) || 4));
  const res = ["1k", "2k", "4k"].includes(finalResolution) ? finalResolution : "2k";
  const safeRatio = String(ratio || "16:9").trim() || "16:9";
  const cleanTopic = String(topic || "").trim();
  const p = idPrefix ? `${idPrefix}_` : "";
  const refId = `${p}ref_source`;
  const planId = `${p}fission_plan`;
  const paramsId = `${p}params_fission`;
  const outId = `${p}out_fission`;

  const starterPrompts = Array.from({ length: cnt }, (_, idx) => {
    const base = dirObj.seeds[idx % dirObj.seeds.length];
    return cleanTopic
      ? `基于源图风格与主题，围绕「${cleanTopic}」进行裂变（变体 ${idx + 1}）——${base}`
      : base;
  });

  const nodes = [
    {
      id: refId,
      type: "reference",
      title: "1. 源图输入（上传或接上游出图）",
      sourceMode: "upload",
      refMode: "bundle",
      defaultRole: "画风参考",
      defaultNote: "保留源图的画风、笔触、主色调与核心视觉基因，按裂变指令创作同主题但不同画面内容的新衍生图",
      refs: [],
      x: originX,
      y: originY,
    },
    {
      id: planId,
      type: "custom_node",
      title: "2. 裂变方向规划器",
      icon: "🧬",
      description: "按你指定的裂变方向与保持度，将 1 张源图拆解为多条同主题但画面各异的衍生分镜",
      runtime: "ai_text",
      outputKind: "parameters",
      x: originX + 420,
      y: originY,
      fields: [
        {
          key: "direction",
          label: "裂变方向",
          kind: "select",
          options: FISSION_DIRECTIONS.map((d) => d.label),
          value: dirObj.label,
        },
        {
          key: "customRule",
          label: "自定义裂变指令（可选）",
          kind: "textarea",
          placeholder: "例如：把这只橘猫裂变成周一到周五打工状态，或按五大传统节日裂变",
          value: cleanTopic,
        },
        {
          key: "count",
          label: "裂变张数",
          kind: "number",
          value: cnt,
        },
        {
          key: "preserveLevel",
          label: "原图元素保持度",
          kind: "select",
          options: ["仅借画风与主色", "保持主角换新场景", "保持构图换光影季节"],
          value: "保持主角换新场景",
        },
      ],
      promptTemplate:
        "请根据用户指定的裂变方向（{{direction}}）、自定义裂变指令（{{customRule}}）以及原图元素保持度（{{preserveLevel}}），结合源图或上游主题（{{input}}），输出 {{count}} 条彼此画面内容明确不同、但严格保持源图画风与主题基因的衍生生图提示词。每条 45~85 字，具体描述新时间/新场景/新视角/新光影与可见细节，绝不重复。",
    },
    {
      id: paramsId,
      type: "parameters",
      title: "3. 裂变分镜参数",
      presetId: "image_fission",
      mode: "zip",
      x: originX + 840,
      y: originY,
      fieldOrder: ["prompt", "style1", "ratio", "mode"],
      fields: {
        prompt: starterPrompts,
        style1: [primaryStyle],
        ratio: [safeRatio],
        mode: ["pure-image"],
      },
      themeRefHints: starterPrompts.map(() => ""),
    },
    {
      id: outId,
      type: "output",
      title: "4. 批量裂变出图",
      mode: "cartesian",
      resolution: res,
      repeat: 1,
      x: originX + 1280,
      y: originY,
    },
  ];
  const edges = [
    { id: `e_${p}fs_ref_plan`, from: refId, to: planId },
    { id: `e_${p}fs_plan_par`, from: planId, to: paramsId },
    { id: `e_${p}fs_par_out`, from: paramsId, to: outId },
    { id: `e_${p}fs_ref_out`, from: refId, to: outId },
  ];
  return { nodes, edges, entryNodeId: refId, outputNodeId: outId, planNodeId: planId, paramsNodeId: paramsId, dirObj };
}

export function getPresetDef(presetId) {
  return CANVAS_PRESETS.find((p) => p.id === presetId) || null;
}

function resolvePresetDefOrLegacy(presetIdOrDef) {
  if (presetIdOrDef && typeof presetIdOrDef === "object" && presetIdOrDef.id) {
    if (presetIdOrDef.id === "novel_promo") {
      return {
        ...LEGACY_NOVEL_PROMO_PRESET,
        ...presetIdOrDef,
        controls: { ...LEGACY_NOVEL_PROMO_PRESET.controls, ...(presetIdOrDef.controls || {}) },
        defaults: { ...LEGACY_NOVEL_PROMO_PRESET.defaults, ...(presetIdOrDef.defaults || {}) },
      };
    }
    return getPresetDef(presetIdOrDef.id) || presetIdOrDef;
  }
  if (presetIdOrDef === "novel_promo") return LEGACY_NOVEL_PROMO_PRESET;
  return getPresetDef(presetIdOrDef);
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
  const def = resolvePresetDefOrLegacy(presetId);
  const resolvedId = def?.id || (typeof presetId === "string" ? presetId : "");
  const base = { ...(def?.defaults || {}) };
  const habits = loadPresetHabits(resolvedId);
  if (habits) {
    if (habits.ratio && (!Array.isArray(def?.controls?.ratio) || def.controls.ratio.includes(habits.ratio))) {
      base.ratio = habits.ratio;
    }
    if (Number.isFinite(Number(habits.pageCount)) && Number(habits.pageCount) >= 1) {
      base.pageCount = Math.min(24, Math.max(1, Math.round(Number(habits.pageCount))));
    }
    if (Number.isFinite(Number(habits.characterCount)) && Array.isArray(def?.controls?.characterCount)) {
      base.characterCount = Math.max(0, Math.min(6, Math.round(Number(habits.characterCount))));
    }
    if (habits.portraitView === "four_view" || habits.portraitView === "three_view") {
      base.portraitView = habits.portraitView;
    }
    if (typeof habits.includeCopy === "boolean" && def?.controls?.includeCopy) {
      base.includeCopy = habits.includeCopy;
    }
    if (habits.platform && def?.controls?.platform) {
      base.platform = habits.platform;
    }
    if (Number.isFinite(Number(habits.styleCount)) && Array.isArray(def?.controls?.styleCount)) {
      base.styleCount = Math.max(2, Math.min(8, Math.round(Number(habits.styleCount))));
    }
    if (habits.packPreset && Array.isArray(def?.controls?.packPreset) && def.controls.packPreset.includes(habits.packPreset)) {
      base.packPreset = habits.packPreset;
    }
    if (Number.isFinite(Number(habits.sampleCount)) && Array.isArray(def?.controls?.sampleCount)) {
      const sc = Math.round(Number(habits.sampleCount));
      if (def.controls.sampleCount.includes(sc)) base.sampleCount = sc;
    }
    if (habits.finalResolution && Array.isArray(def?.controls?.finalResolution) && def.controls.finalResolution.includes(habits.finalResolution)) {
      base.finalResolution = habits.finalResolution;
    }
    if (Array.isArray(habits.layouts) && habits.layouts.length) {
      base.layouts = habits.layouts.slice();
    }
    base._fromHabits = true;
  }
  const styleCnt = resolvedId === "style_matrix" ? (base.styleCount || 3) : 1;
  base.styleIds = pickDistinctFreeStyles(catalog, styleCnt, habits?.styleIds || []);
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

function makeCharacterRefNodes(count, view, startY = 48) {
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
    x: 40,
    y: startY + i * 390,
  }));
}

/**
 * Builds a guaranteed-valid workflow proposal for any of the 7 core presets.
 */
export function buildPresetProposal(presetId, rawConfig, { catalog, builtins } = {}) {
  const def = resolvePresetDefOrLegacy(presetId) || CANVAS_PRESETS[1];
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
          { id: "novel_dir1", type: "novel_director", title: "4. 分镜审稿与出图", x: 1196, y: 52, formatStrategy: "hybrid_promo", styleStrategy: "single", style1: primaryStyle, layout: "SB-002", comicNarration: true, comicBubble: true, comicGraphicText: true, ratio: "3:4", gateMode: "plan_first" },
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
    } else {
      // Novel import & chapter splitting now live in Articles (#658); canvas no longer embeds novel_book.
      nodes = nodes.filter((n) => n.type !== "novel_book");
    }
    const keep = new Set(nodes.map((n) => n.id));
    edges = edges.filter((e) => keep.has(e.from) && keep.has(e.to));
    nodes.forEach((n, i) => {
      n.x = 36 + i * 400;
      if (n.type === "novel_source") n.title = "1. 剧本文稿与分集";
      if (n.type === "novel_bible") n.title = "2. 资产定妆与设定";
      if (n.type === "novel_director") n.title = "3. 漫画导演台";
      if (n.type === "novel_video") n.title = "4. 漫剧视频合成";
    });
    nodes.forEach((n) => {
      if (n.type === "novel_bible" && primaryStyle) n.style = primaryStyle;
      if (n.type === "novel_director" && primaryStyle) {
        n.style1 = primaryStyle;
        n.comicNarration = true;
        n.comicGraphicText = true;
        n.comicBubble = true;
      }
    });
    const nodePreview = [
      { id: "novel_src1", type: "novel_source", label: "📖 剧本文稿与分集", detail: "绑定有声漫章节或粘贴短篇，AI 拆解高完读分集大纲" },
      { id: "novel_bible1", type: "novel_bible", label: "🎭 资产定妆与设定", detail: "关联资产库复用角色三视图、道具与场景" },
      { id: "novel_dir1", type: "novel_director", label: "🎬 漫画导演台", detail: "沉浸漫剧出图，完成后自动回写有声漫进度并接力下一章" },
      ...(compact ? [] : [{ id: "novel_video1", type: "novel_video", label: "🎞️ 漫剧视频合成", detail: "火山多角色有声演播 + 9:16 动态漫成片" }]),
    ];
    return {
      presetId: def.id,
      presetConfig: cfg,
      title: compact ? "小说漫剧工坊（3 节点）" : "小说漫剧与视频工坊（4 节点）",
      summary: compact
        ? "3 节点精简单章流水线：剧本文稿 → 资产定妆 → 漫画导演台（整本小说导入与拆章推荐在「🎬 有声漫」完成）"
        : "4 节点单章漫剧+视频流水线：剧本文稿 → 资产定妆 → 漫画导演台 → 动态漫视频合成",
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

  // Deterministic 6-node (or 8-node with copy+post) Wallpaper Suite workflow (#996)
  if (def.id === "wallpaper_suite") {
    const packs = getWallpaperPackPresets();
    const packPreset = packs[cfg.packPreset] ? cfg.packPreset : "classic";
    const pack = packs[packPreset] || packs.classic;
    const rawSample = Number(cfg.sampleCount ?? def.defaults.sampleCount ?? 2);
    const sampleCount = [1, 2, 4].includes(rawSample) ? rawSample : 2;
    const rawRes = String(cfg.finalResolution || def.defaults.finalResolution || "2k").trim().toLowerCase();
    const finalResolution = (rawRes === "1k" || rawRes === "2k" || rawRes === "4k") ? rawRes : "2k";
    const resUpper = finalResolution.toUpperCase();
    const draftPrompt = topic
      ? `${topic}，高清艺术壁纸构图，画面干净舒展，严禁出现任何文字、水印、LOGO 或设备边框`
      : "秋日窗边打盹的橘猫书房，暖阳透过木窗洒落，高清艺术壁纸构图，严禁出现任何文字、水印、LOGO 或设备边框";

    const adapter = buildWallpaperAdapterSubflow({
      packPreset,
      finalResolution,
      primaryStyle,
      originX: 840,
      originY: 56,
    });
    // Keep numbered step titles aligned with 0..5 flow
    adapter.nodes[0].title = "2. 定稿锁定（选 1 张图，同图适配五端）";
    adapter.nodes[1].title = `3. 五端同图尺寸适配模板（${pack.label}）`;
    adapter.nodes[2].title = "4. 五端同图高清批量出图";
    adapter.nodes[3].title = "5. 多设备样机首图与像素打包";

    const nodes = [
      {
        id: "params_draft",
        type: "parameters",
        title: "0. 单张壁纸主题与试样参数",
        presetId: "wallpaper_suite",
        mode: "cartesian",
        x: 40,
        y: 56,
        fieldOrder: ["prompt", "style1", "ratio", "mode"],
        fields: {
          prompt: [draftPrompt],
          style1: [primaryStyle],
          ratio: ["16:9"],
          mode: ["pure-image"],
        },
        themeRefHints: [""],
      },
      {
        id: "out_draft",
        type: "output",
        title: "1. 1K 试样出图",
        mode: "cartesian",
        resolution: "1k",
        repeat: sampleCount,
        x: 460,
        y: 56,
      },
      ...adapter.nodes,
    ];

    const edges = [
      { id: "e_wp_1", from: "params_draft", to: "out_draft" },
      { id: "e_wp_2", from: "out_draft", to: "ref_master" },
      ...adapter.edges,
    ];

    if (includeCopy) {
      nodes.push(
        {
          id: "copy1",
          type: "copy",
          title: "小红书种草文案",
          platform: "xiaohongshu",
          tone: "干货种草",
          requirement: "围绕这套同一张壁纸适配五端的高清五件套，突出一图无缝延展五端、锁屏不挡时间、精准像素无压缩，生成高互动种草标题、正文与标签",
          x: 1660,
          y: 840,
        },
        {
          id: "post1",
          type: "post",
          title: "小红书壁纸笔记",
          platform: "xiaohongshu",
          x: 2080,
          y: 420,
        }
      );
      edges.push(
        { id: "e_wp_7", from: "params_draft", to: "copy1" },
        { id: "e_wp_8", from: "out_suite", to: "copy1" },
        { id: "e_wp_9", from: "mockup1", to: "post1" },
        { id: "e_wp_10", from: "copy1", to: "post1" }
      );
    }

    const nodePreview = [
      { id: "params_draft", type: "parameters", label: "🎛️ 单张壁纸主题与试样", detail: `16:9 纯图 · 画风 ${primaryStyle}` },
      { id: "out_draft", type: "output", label: "🧪 1K 试样出图", detail: `先出 ${sampleCount} 张 1K 低成本试样` },
      { id: "ref_master", type: "reference", label: "📌 定稿锁定（1 张主图）", detail: "点选满意样图或拖入本地图，严格锁死同一画面" },
      { id: "params_suite", type: "parameters", label: `📐 ${pack.label}同图尺寸模板`, detail: `${pack.slots.map((s) => s.ratio).join(" / ")} 纯边缘外扩，绝不换主题` },
      { id: "out_suite", type: "output", label: "🚀 五端同图高清批量出图", detail: `${pack.slots.length} 张同图适配 · ${resUpper} 清晰度` },
      { id: "mockup1", type: "device_mockup", label: "📱 多设备样机与打包", detail: `0 成本 5 端展示首图 + ${resUpper} 精准像素 ZIP` },
      ...(includeCopy
        ? [
            { id: "copy1", type: "copy", label: "📝 小红书种草文案", detail: "自动提炼壁纸主题与五端卖点" },
            { id: "post1", type: "post", label: "📕 小红书壁纸笔记", detail: "样机首图自动作为封面 #1" },
          ]
        : []),
    ];

    return {
      presetId: def.id,
      presetConfig: { ...cfg, packPreset, sampleCount, finalResolution, includeCopy },
      title: topic ? `${topic.slice(0, 14)} · 壁纸五件套` : `壁纸五件套 · ${pack.label}`,
      summary: `1K 试样 ${sampleCount} 张定稿 1 张 → 同一张壁纸无缝延展 ${pack.label}（${pack.slots.length} 端 ${resUpper}）→ 0 成本多设备样机与像素打包${includeCopy ? " + 小红书种草笔记" : ""}`,
      workflowType: "custom_graph",
      nodePreview,
      recommendedStyles: recStyles,
      nodes,
      edges,
    };
  }

  if (def.id === "image_fission") {
    const fissionDirection = FISSION_DIRECTIONS.some((d) => d.id === cfg.fissionDirection)
      ? cfg.fissionDirection
      : "seasons";
    const fissionCount = Math.max(2, Math.min(12, Number(cfg.pageCount || def.defaults.pageCount || 4)));
    const finalResolution = ["1k", "2k", "4k"].includes(cfg.finalResolution)
      ? cfg.finalResolution
      : "2k";
    const resUpper = finalResolution.toUpperCase();
    const includeWallpaperChain = Boolean(cfg.includeWallpaperChain);
    const includeCopy = Boolean(cfg.includeCopy);
    const fissionRatio = String(cfg.ratio || def.defaults.ratio || "16:9");

    const fission = buildImageFissionSubflow({
      fissionDirection,
      topic,
      pageCount: fissionCount,
      ratio: fissionRatio,
      finalResolution,
      primaryStyle,
      originX: 40,
      originY: 56,
    });
    const nodes = [...fission.nodes];
    const edges = [...fission.edges];
    const nodePreview = [
      { id: "ref_source", type: "reference", label: "🖼️ 源图输入", detail: "上传 1 张源图或连上游出图节点" },
      { id: "fission_plan", type: "custom_node", label: "🧬 裂变方向规划器", detail: `${fission.dirObj.label} · 拆解 ${fissionCount} 条新画面` },
      { id: "params_fission", type: "parameters", label: "🎛️ 裂变分镜参数", detail: `${fissionCount} 张同主题不同画面 · ${fissionRatio}` },
      { id: "out_fission", type: "output", label: "🚀 批量裂变出图", detail: `${fissionCount} 张 · ${resUpper} 清晰度` },
    ];

    let tailOutId = fission.outputNodeId;
    let tailX = 1700;
    if (includeWallpaperChain) {
      const adapter = buildWallpaperAdapterSubflow({
        packPreset: "classic",
        finalResolution,
        primaryStyle,
        originX: 1700,
        originY: 56,
      });
      nodes.push(...adapter.nodes);
      edges.push(
        { id: "e_fs_chain_wp", from: fission.outputNodeId, to: adapter.entryNodeId },
        ...adapter.edges
      );
      nodePreview.push(
        { id: adapter.entryNodeId, type: "reference", label: "📌 衔接定稿锁定", detail: "从裂变图中挑 1 张点「✓ 设为定稿」" },
        { id: adapter.outputNodeId, type: "output", label: "🖼️ 衔接五端壁纸适配", detail: `同图延展 5 端尺寸 · ${resUpper}` },
        { id: adapter.mockupNodeId, type: "device_mockup", label: "📱 五端样机与打包", detail: "0 成本多设备首图 + 像素 ZIP" }
      );
      tailOutId = adapter.mockupNodeId;
      tailX = 2520;
    }

    if (includeCopy) {
      nodes.push(
        {
          id: "copy1",
          type: "copy",
          title: "小红书裂变组图文案",
          platform: "xiaohongshu",
          tone: "干货种草",
          requirement: `围绕这组「${fission.dirObj.label}」一图裂变出来的 ${fissionCount} 张同风格衍生作品，撰写高吸引力的标题、正文与话题标签`,
          x: includeWallpaperChain ? 2520 : 1700,
          y: includeWallpaperChain ? 840 : 56,
        },
        {
          id: "post1",
          type: "post",
          title: "小红书裂变笔记",
          platform: "xiaohongshu",
          x: includeWallpaperChain ? 2940 : 2100,
          y: includeWallpaperChain ? 420 : 56,
        }
      );
      edges.push(
        { id: "e_fs_copy_par", from: fission.paramsNodeId, to: "copy1" },
        { id: "e_fs_copy_out", from: fission.outputNodeId, to: "copy1" },
        { id: "e_fs_post_img", from: tailOutId, to: "post1" },
        { id: "e_fs_post_copy", from: "copy1", to: "post1" }
      );
      nodePreview.push(
        { id: "copy1", type: "copy", label: "📝 小红书组图文案", detail: "同步生成爆款标题与标签" },
        { id: "post1", type: "post", label: "📕 小红书笔记", detail: "汇总成图与文案一键预览发布" }
      );
    }

    return {
      presetId: def.id,
      presetConfig: { ...cfg, fissionDirection, pageCount: fissionCount, ratio: fissionRatio, finalResolution, includeWallpaperChain, includeCopy },
      title: topic ? `${topic.slice(0, 14)} · 图片裂变` : `图片裂变 · ${fission.dirObj.label}`,
      summary: `1 张源图 → 按「${fission.dirObj.label}」裂变 ${fissionCount} 张同主题不同画面（${fissionRatio} · ${resUpper}）${includeWallpaperChain ? " → 自由衔接壁纸五件套同图多端适配" : ""}${includeCopy ? " + 小红书笔记" : ""}`,
      workflowType: "custom_graph",
      nodePreview,
      recommendedStyles: recStyles,
      nodes,
      edges,
    };
  }

  // Custom graph deterministic presets: single_poster, single_post, role_series, sticker_pack, style_matrix, ecommerce_batch
  if (def.id === "ecommerce_batch") {
    const savedLayouts = Array.isArray(cfg.layouts) && cfg.layouts.length ? cfg.layouts : SAFE_ECOMMERCE_LAYOUTS;
    const seqLayouts = Array.from({ length: pageCount }, (_, i) => savedLayouts[i % savedLayouts.length]);
    const ecomSeed = cfg.ecomSeed && typeof cfg.ecomSeed === "object" ? cfg.ecomSeed : null;
    const seedRefPaths = ecomSeed && Array.isArray(ecomSeed.refPaths)
      ? [...new Set(ecomSeed.refPaths.map((p) => String(p || "").trim()).filter(Boolean))].slice(0, 6)
      : [];
    const seedTitle = ecomSeed ? String(ecomSeed.title || topic || "").trim() : topic;
    const seedBullets = ecomSeed && Array.isArray(ecomSeed.bullets)
      ? ecomSeed.bullets.map((b) => String(b || "").trim()).filter(Boolean)
      : [];
    const seedVariants = ecomSeed && Array.isArray(ecomSeed.variants)
      ? ecomSeed.variants.map((v) => String(v || "").trim()).filter(Boolean).slice(0, 6)
      : [];
    const rawPrice = ecomSeed ? String(ecomSeed.price || "").trim() : "";
    const rawCur = ecomSeed ? String(ecomSeed.currency || "").trim() : "";
    const priceLabel = rawPrice
      ? (!rawCur || rawPrice.toLowerCase().startsWith(rawCur.toLowerCase()) || /^[$¥￥€£₹₩]/.test(rawPrice) ? rawPrice : `${rawCur}${rawPrice}`)
      : "";
    const seedMetaHint = ecomSeed
      ? [
          ecomSeed.brand ? `品牌/店铺：${String(ecomSeed.brand).trim()}` : "",
          priceLabel ? `参考价：${priceLabel}` : "",
          seedVariants.length ? `规格：${seedVariants.join(" / ")}` : "",
        ].filter(Boolean).join(" · ")
      : "";
    const prompts = seqLayouts.map((code, i) => {
      if (ecomSeed && (seedTitle || seedBullets.length)) {
        const bullet = seedBullets.length ? seedBullets[i % seedBullets.length] : "";
        const subj = [
          seedTitle ? seedTitle.slice(0, 48) : "该商品",
          `第 ${i + 1} 张 · ${code}，保留产品主体外观`,
          bullet ? `重点展示卖点：${bullet.slice(0, 90)}` : "自由描述本页背景环境或使用场景",
        ].join("，");
        return `主题：${subj}\n文案：${bullet ? bullet.slice(0, 60) : (seedMetaHint || "补充本页卖点文案")}`;
      }
      if (topic) {
        return `主题：${topic}（第 ${i + 1} 张 · ${code}，保留产品主体外观，自由描述本页背景环境或过场人物动作）\n文案：补充本页卖点文案`;
      }
      return `主题：第 ${i + 1} 张电商图（${code}，描述产品摆放背景、光影氛围与可选过场人物）\n文案：本页核心卖点文案`;
    });
    const productRefNode = {
      id: "ref_product_1",
      type: "reference",
      title: "第1步 · 固定产品参考图",
      sourceMode: "upload",
      refMode: "bundle",
      defaultRole: "产品主体",
      defaultNote: "保持商品主体外观、配色、材质、Logo与比例高度一致",
      refs: seedRefPaths.map((p, idx) => ({
        path: p,
        label: seedTitle ? `${seedTitle.slice(0, 14)} · 参考图 ${idx + 1}` : `产品参考图 ${idx + 1}`,
        role: "产品主体",
        note: "保持商品主体外观、配色、材质、Logo与比例高度一致",
        source: "upload",
      })),
      x: 40,
      y: 48,
    };
    const paramsNode = {
      id: "params",
      type: "parameters",
      title: `第2步 · 电商套图参数（${pageCount} 张按序）`,
      presetId: "ecommerce_batch",
      mode: "zip",
      x: 430,
      y: 48,
      fieldOrder: ["prompt", "style1", "layout", "ratio", "mode"],
      fields: {
        prompt: prompts,
        style1: [primaryStyle],
        layout: seqLayouts,
        ratio: [ratio],
        mode: ["graphic-text"],
      },
      themeRefHints: prompts.map(() => "可选：为这一页单独上传背景图或过场人物图，不传则直接文生"),
    };
    const outNode = {
      id: "output",
      type: "output",
      title: "第3步 · 批量出图",
      mode: "cartesian",
      repeat: 1,
      resolution: "1k",
      x: 880,
      y: 48,
    };
    const nodes = [productRefNode, paramsNode, outNode];
    const edges = [
      { id: "e_ec_ref_out", from: "ref_product_1", to: "output" },
      { id: "e_ec_param_out", from: "params", to: "output" },
    ];
    const nodePreview = [
      {
        id: "ref_product_1",
        type: "reference",
        label: "🛍️ 固定产品参考图",
        detail: seedRefPaths.length ? `已带入 ${seedRefPaths.length} 张商品参考图，全套锁定商品外观` : "上传 1~3 张产品实拍/白底图，全套锁定商品外观",
      },
      { id: "params", type: "parameters", label: `🎛️ ${pageCount} 张电商按序分镜`, detail: `画风 ${primaryStyle} · ${ratio} · ${seqLayouts.slice(0, 3).join("→")}… · 支持表格导入` },
      { id: "output", type: "output", label: "🚀 批量出图", detail: `按顺序一一配对 · 预计 ${pageCount} 张` },
    ];
    return {
      presetId: def.id,
      presetConfig: { ...cfg, layouts: seqLayouts },
      title: seedTitle ? `${seedTitle.slice(0, 14)} · 电商套图` : "电商套图批量出图",
      summary: `固定产品主图${seedRefPaths.length ? `（已带入 ${seedRefPaths.length} 张）` : ""} + 固定画风 ${primaryStyle} → ${pageCount} 张 ${ratio} 按序电商图（支持 AI 填词与任意表格智能导入，单页可独立换背景/过场人物）`,
      workflowType: "custom_graph",
      nodePreview,
      recommendedStyles: recStyles,
      nodes,
      edges,
    };
  }

  const nodes = [];
  const edges = [];
  const refNodes = makeCharacterRefNodes(charCount, portraitView, 48);
  refNodes.forEach((rn) => nodes.push(rn));

  const hasRefCol = refNodes.length > 0;
  const paramX = hasRefCol ? 430 : 40;
  const paramY = 48;
  const outputX = hasRefCol ? 880 : 500;
  const postX = hasRefCol ? 1320 : 940;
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
    x: paramX,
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
    x: outputX,
    y: 48,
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
      x: outputX,
      y: 380,
    });
    nodes.push({
      id: "post1",
      type: "post",
      title: `${platName}笔记`,
      platform,
      x: postX,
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

  if (proposal.presetId === "wallpaper_suite") {
    // Only polish the single master draft prompt (`params_draft`) — NEVER replace `params_suite`
    // with 5 different scenes/themes; Stage 2 strictly adapts the ONE locked master image (#997).
    const pages = Array.isArray(fill.pages) ? fill.pages : [];
    const singleMasterTopic = String(pages[0]?.topic || proposal.presetConfig?.topic || fill.title || "").trim();
    const draftNode = nodes.find((n) => n.id === "params_draft");
    if (singleMasterTopic && draftNode?.fields) {
      draftNode.fields.prompt = [
        singleMasterTopic.includes("严禁出现任何文字")
          ? singleMasterTopic
          : `${singleMasterTopic}，高清艺术壁纸单张主图，画面干净舒展，严禁出现任何文字、水印、LOGO 或设备边框`,
      ];
    }
    const copyNode = nodes.find((n) => n.type === "copy");
    if (copyNode && typeof fill.copyRequirement === "string" && fill.copyRequirement.trim()) {
      copyNode.requirement = fill.copyRequirement.trim();
    }
    return proposal;
  }

  if (proposal.presetId === "image_fission") {
    const pages = Array.isArray(fill.pages) ? fill.pages : [];
    const paramsFission = nodes.find((n) => n.id === "params_fission");
    if (paramsFission?.fields && pages.length) {
      paramsFission.fields.prompt = pages
        .map((pg) => String(pg?.topic || "").trim())
        .filter(Boolean);
    }
    const planNode = nodes.find((n) => n.id === "fission_plan");
    const customRule = String(proposal.presetConfig?.topic || "").trim();
    if (planNode && Array.isArray(planNode.fields) && customRule) {
      const rf = planNode.fields.find((f) => f.key === "customRule");
      if (rf) rf.value = customRule;
    }
    const copyNode = nodes.find((n) => n.type === "copy");
    if (copyNode && typeof fill.copyRequirement === "string" && fill.copyRequirement.trim()) {
      copyNode.requirement = fill.copyRequirement.trim();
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
    paramsNode.themeRefHints = formattedPrompts.map(() =>
      proposal.presetId === "ecommerce_batch" ? "可选：为这一页单独上传背景图或过场人物图，不传则直接文生" : ""
    );
    if (Array.isArray(paramsNode.fields.layout) && proposal.presetId !== "sticker_pack" && proposal.presetId !== "style_matrix") {
      const pool = proposal.presetId === "ecommerce_batch"
        ? (Array.isArray(proposal.presetConfig?.layouts) && proposal.presetConfig.layouts.length ? proposal.presetConfig.layouts : SAFE_ECOMMERCE_LAYOUTS)
        : (proposal.presetId === "role_series" ? SAFE_STORY_LAYOUTS : SAFE_MULTI_LAYOUTS);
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
