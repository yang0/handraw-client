import { SAVE_SHORTCUT_HINT, api, el, clear, inkFeedback, localImg, pulseAnchor, registerSaveShortcut, toast, openURL, viralVideoSrc } from "../api.js";
import { createHandrawLoaderOverlay } from "../handraw-loader.js";
import { openMediaLightbox } from "../lightbox.js";
import { createTextModelPicker } from "../skills-ui.js";
import { bindPageImagePaste, importTempReferenceFile } from "./ref-picker.js";
import { renderModularExtractionPanel, renderVisionGroundingStrip } from "./remix-extract-panels.js";
import { ensureYouTubeLocalVideo } from "../yt-ejs-solver.js";

const PRIMARY_REMIX_INTENTS = [
  { id: "note", icon: "📝", label: "复刻图文", short: "套图 / 单图 + 文案", seal: "复", btn: "✨ 读图并生成图文方案", placeholder: "" },
  { id: "style", icon: "🎨", label: "提取画风", short: "提炼笔触 / 配色 / 质感", seal: "风", btn: "🎨 提炼自建画风配方", placeholder: "可选：如「去掉暗角，色调更温暖柔和，适合儿童绘本」…" },
  { id: "layout", icon: "📐", label: "提取构图", short: "抽象版式骨架 / 图型", seal: "构", btn: "📐 拆解构图与图型配方", placeholder: "可选：如「抽象成通用小红书对比干货卡，留足顶部标题区」…" },
  { id: "asset", icon: "👤", label: "提取角色资产", short: "拆解人物 / 道具 / 场景", seal: "角", btn: "👤 提取独立角色与资产", placeholder: "可选：如「只提取穿红衣的女孩和桌上猫头鹰，保留服装细节」…" },
];
const CUSTOM_REMIX_INTENT = {
  id: "custom", icon: "✨", label: "自定义组合", short: "自由组合复刻维度", seal: "炼", btn: "✨ 按自定义要求拆解",
  placeholder: "说清你要学什么、改什么、想拿去做什么（配合上方复选维度更精准）…",
};
const ALL_REMIX_INTENTS = [...PRIMARY_REMIX_INTENTS, CUSTOM_REMIX_INTENT];

const FIDELITY_MODES = [
  {
    id: "exact",
    icon: "🎯",
    label: "原样精仿",
    sub: "1:1 原图直参",
    refMode: "pixel_lock",
    desc: "每页直传对应原图做 1:1 像素级视觉锁定并保持原画幅；留空即高清复刻，填修改项则只改指定处。",
    reqLabel: "仅改这些地方（可选）",
    reqPlaceholder: "留空 = 原样高清复刻；可填如「把图上文字换成『慢慢来，比较快』」「衣服改成浅蓝色」…",
  },
  {
    id: "style_ref",
    icon: "🎨",
    label: "借风重做",
    sub: "参考画风/角色",
    refMode: "style_ref",
    desc: "提炼参考图的画风、笔触与主角形象，生图时携带原图作视觉参考；可换新主题，也可留空做同款变体。",
    reqLabel: "想画什么新主题 / 改写要求",
    reqPlaceholder: "留空 = 沿用原图题材与主角做同款变体；或填新主题，如「换成早起喝咖啡的治愈语录」…",
  },
  {
    id: "inspire",
    icon: "✨",
    label: "自由发挥",
    sub: "纯文字借氛围",
    refMode: "text_only",
    desc: "仅借鉴参考图的氛围与版式节奏，生图时不附带原图，适合彻底换题的自由原创。",
    reqLabel: "新主题与创意方向",
    reqPlaceholder: "建议写清你想画的新主题、受众或风格微调，如「借鉴这种留白节奏，画一套职场复盘干货卡」…",
  },
];

const MULTI_IMAGE_MODES = [
  { id: "shared_ref", label: "🎨 多图共同定调（默认）", hint: "综合全部参考图提取统一画风与角色，创作指定页数" },
  { id: "fuse", label: "🧩 多图要素拼融", hint: "把多张参考图的不同主体与版式元素融合进同一页" },
];

const CUSTOM_DIMENSIONS = [
  { id: "style", label: "🎨 画风笔触" },
  { id: "layout", label: "📐 构图版式" },
  { id: "asset", label: "👤 角色形象" },
  { id: "palette", label: "🌈 配色光影" },
  { id: "copy", label: "📝 图文与文案" },
];

function fidelityToRefMode(fidelityMode) {
  if (fidelityMode === "exact") return "pixel_lock";
  if (fidelityMode === "inspire") return "text_only";
  return "style_ref";
}

function getFidelityMeta(fidelityMode) {
  return FIDELITY_MODES.find((m) => m.id === fidelityMode) || FIDELITY_MODES[1];
}

function getRefModeBadge(refMode) {
  if (refMode === "pixel_lock") return { cls: "is-exact", text: "🎯 1:1 锁定" };
  if (refMode === "text_only") return { cls: "is-text", text: "✨ 纯文字" };
  return { cls: "is-style", text: "🎨 画风参考" };
}

const REMIX_AUTO_SAVE_VIRAL_KEY = "handraw_remix_auto_save_viral";
function getAutoSaveViralPref() {
  try { return localStorage.getItem(REMIX_AUTO_SAVE_VIRAL_KEY) === "1"; } catch { return false; }
}
function setAutoSaveViralPref(v) {
  try { localStorage.setItem(REMIX_AUTO_SAVE_VIRAL_KEY, v ? "1" : "0"); } catch {}
}
function fmtRemixMetric(n) {
  const v = Number(n || 0);
  if (!v) return "";
  if (v >= 10000) return (v / 10000).toFixed(1).replace(/\.0$/, "") + "万";
  if (v >= 1000) return (v / 1000).toFixed(1).replace(/\.0$/, "") + "k";
  return String(v);
}

function suggestRemixStyleName(plan) {
  const dedicated = String(plan?.styleName || plan?.extractedStyle?.name || "").trim();
  if (dedicated) {
    const chars = Array.from(dedicated);
    return chars.length > 14 ? chars.slice(0, 14).join("") : dedicated;
  }
  const now = new Date();
  const mm = String(now.getMonth() + 1).padStart(2, "0");
  const dd = String(now.getDate()).padStart(2, "0");
  return `复刻画风 ${mm}-${dd}`;
}

function fmtVideoTime(sec) {
  const s = Math.max(0, Number(sec) || 0);
  const mins = Math.floor(s / 60);
  const rem = Math.floor(s % 60);
  return `${String(mins).padStart(2, "0")}:${String(rem).padStart(2, "0")}`;
}

const STANDARD_REMIX_RATIOS = [
  ["3:4", 3 / 4],
  ["1:1", 1],
  ["4:3", 4 / 3],
  ["16:9", 16 / 9],
  ["9:16", 9 / 16],
  ["2.35:1", 2.35],
];

function snapAspectRatio(w, h) {
  if (!(w > 0 && h > 0)) return "3:4";
  const aspect = w / h;
  let best = "3:4";
  let bestDiff = Infinity;
  for (const [label, val] of STANDARD_REMIX_RATIOS) {
    const diff = Math.abs(Math.log(aspect / val));
    if (diff < bestDiff) {
      bestDiff = diff;
      best = label;
    }
  }
  return best;
}

function probeLocalImageRatio(path) {
  if (!path) return Promise.resolve("3:4");
  return new Promise((resolve) => {
    let settled = false;
    const finish = (ratio) => {
      if (settled) return;
      settled = true;
      resolve(ratio || "3:4");
    };
    const timer = setTimeout(() => finish("3:4"), 2500);
    const img = new Image();
    img.onload = () => {
      clearTimeout(timer);
      finish(snapAspectRatio(img.naturalWidth, img.naturalHeight));
    };
    img.onerror = () => {
      clearTimeout(timer);
      finish("3:4");
    };
    img.src = localImg(path, 480);
  });
}

let draft;
function newDraft(rawNote) {
  const note = rawNote && typeof rawNote === "object" ? rawNote : {};
  const images = [...new Set(note.refs || [])];
  const rawVideo = String(note.videoPath || note.videoUrl || "").trim();
  const initFidelity = note.fidelityMode || (note.exact ? "exact" : "style_ref");
  return { ...note, images, selected: new Set(images.slice(0,20)),
    fidelityMode: initFidelity,
    exactScope: "all", // "all" (1:1 per selected image) | "first" (only 1st image -> 1 page)
    multiImageMode: note.multiImageMode || "shared_ref",
    intent: note.intent || "note",
    dimensions: Array.isArray(note.dimensions) && note.dimensions.length ? [...note.dimensions] : ["style", "layout"],
    stylePreserve: note.stylePreserve || "faithful",
    layoutCategory: note.layoutCategory || "auto",
    assetScope: note.assetScope || "auto",
    targetAssetKitId: note.targetAssetKitId || "",
    count:Math.min(20,images.length || 1), userCount:Math.min(20,images.length || 1), characters:"auto", request:"", plan:null,
    prevPlan:null, refineText:"", refineStatus:"", refineError:false, refineModelRef:"", refineOpen:false,
    groundingCollapsed:false, visionError:null,
    saveAsStyle:false, styleName:"", savedStyleDocId:"", savedStyleNumber:"",
    savedViralId: note.viralId || "",
    videoSrc: rawVideo ? viralVideoSrc(rawVideo) : "",
    videoName: note.videoName || "",
    videoBlobUrl: "",
    videoCollapsed: false,
    autoFrameCount: 6,
    frameMeta: {},
    ytVideoLoading: false,
    ytVideoStage: "",
    ytVideoError: "",
    ytVideoAutoTried: false };
}
const REFINE_PRESETS = [
  { label:"✍ 文案更口语真诚", prompt:"保持分镜画面和视觉设定不变，把新标题与改写正文改得更口语真诚、有生活温度，去掉说教感和 AI 腔" },
  { label:"✨ 标题更抓人", prompt:"只优化新标题与正文开头两句，增强好奇心或反差感，保留正文核心观点和全部分镜" },
  { label:"🎨 画面更简洁留白", prompt:"保留各页核心主体与叙事，精简全套视觉设定与每页画面描述，增加呼吸感和留白，文案不变" },
  { label:"💬 减少图中文字", prompt:"保留每页画面构图，精简或清空内页「画面文字」，仅保留封面简洁标题文字" },
];
const clonePlan = (p) => (p ? JSON.parse(JSON.stringify(p)) : null);
const button = (label,fn,primary=false) => el("button",{type:"button",class:primary?"btn btn-primary":"btn",onClick:fn},label);
const field = (label,control) => el("label",{class:"rm-field"},el("span",null,label),control);
function edit(obj,key,label,rows=1,changed=()=>{}) {
  const node = el(rows===1?"input":"textarea",{class:"input",rows,"aria-label":label,
    onInput:e=>{obj[key]=e.target.value;changed();}});
  node.value=obj[key] || "";
  return field(label,node);
}
function choice(data,key,label,options,changed) {
  const node=el("select",{class:"input","aria-label":label,onChange:e=>{
    data[key]=typeof data[key]==="number"?Number(e.target.value):e.target.value;
    changed();
  }},...options.map(([v,t])=>el("option",{value:v},t)));
  node.value=String(data[key]);
  return field(label,node);
}

export async function renderRemix(root,ctx,params={}) {
  let incomingNote = params.note || undefined;
  if (!incomingNote && params.fromViral) {
    const taken = await api("POST", "/api/remix/take", {}).catch(() => null);
    if (taken?.note) incomingNote = taken.note;
  }
  if (!root.isConnected) return;
  if (incomingNote || !draft) draft = newDraft(incomingNote);
  const d=draft;
  const page=el("section",{class:"rm-page"});
  root.append(page);
  const models = await api("GET", "/api/models").catch(() => ({}));
  if(!root.isConnected)return;
  const left=el("fieldset",{class:"rm-panel"}), right=el("section",{class:"rm-panel rm-result"});
  const grid=el("div",{class:"rm-images"}), counter=el("span",{class:"muted"});
  const status=el("div",{class:"rm-status",role:"status"});
  const analyze=button("读图并生成方案",run,true);
  const picker=createTextModelPicker(models,d.modelRef||models.defaultVisionModel||"site:auto","vision",
    ref=>{d.modelRef=ref;d.visionError=null;syncVisionBadge();invalidate();},{ariaLabel:"识图模型",className:"hm-trigger-sm",purpose:"vision"});
  d.modelRef=picker.value;
  const refinePicker=createTextModelPicker(models,d.refineModelRef||models.defaultTextModel||"site:auto","text",
    ref=>{d.refineModelRef=ref;},{ariaLabel:"精修文本模型",className:"hm-trigger-sm"});
  d.refineModelRef=refinePicker.value;
  let isRefining=false;
  let syncVisionBadge = () => {};
  let activeCleanups = [];
  function disposeMountedWorkbenches() {
    while (activeCleanups.length) {
      const fn = activeCleanups.pop();
      try { fn?.(); } catch {}
    }
  }
  function syncAnalyzeButton() {
    const cur = d.intent || "note";
    const meta = ALL_REMIX_INTENTS.find((x) => x.id === cur) || PRIMARY_REMIX_INTENTS[0];
    if (d.plan) {
      analyze.className = "btn rm-reanalyze-btn";
      analyze.textContent = cur === "note" ? "↻ 重新读图生成" : "↻ 重新读图分析";
    } else {
      analyze.className = "btn btn-primary";
      analyze.textContent = meta.btn;
    }
  }
  const openVisionPickerAndFocus = () => {
    if (picker.el && picker.el.isConnected) {
      picker.el.scrollIntoView({ behavior: "smooth", block: "center" });
    }
    setTimeout(() => {
      picker.open?.();
    }, 60);
  };
  function invalidate(){
    d.revision=(d.revision||0)+1;
    d.visionError=null;
    if(d.plan){ d.plan=null; d.prevPlan=null; d.refineStatus=""; d.refineError=false; d.refineOpen=false; renderPlan(); }
    else { syncAnalyzeButton(); }
    status.textContent="";
  }

  function resolvePageBindings(p, idx, selPaths, fallbackRefMode) {
    const refMode = p.refMode || fallbackRefMode || "style_ref";
    if (refMode === "text_only") {
      return { refMode, sourceImages: [], sourceImageIndices: [] };
    }
    let srcs = Array.isArray(p.sourceImages) ? p.sourceImages.filter(Boolean) : [];
    if (!srcs.length && p.sourceImage) srcs = [p.sourceImage];
    if (!srcs.length && selPaths.length) {
      if (refMode === "pixel_lock") {
        srcs = [selPaths[Math.min(idx, selPaths.length - 1)]];
      } else if (selPaths.length === (d.plan?.pages?.length || 1)) {
        srcs = [selPaths[idx]];
      } else {
        srcs = [...selPaths];
      }
    }
    const indices = srcs.map((sp) => selPaths.indexOf(sp) + 1).filter((n) => n > 0);
    return { refMode, sourceImages: srcs, sourceImageIndices: indices };
  }

  function renderVisionErrorCard(errObj) {
    const code = String(errObj?.code || "").toUpperCase();
    const isUnsupported = code === "VISION_UNSUPPORTED";
    const isUngrounded = code === "VISION_UNGROUNDED";
    const isEncodeFail = code === "VISION_IMAGE_ENCODE_FAILED";
    const title = isUnsupported
      ? "当前所选模型不支持看图，已拦截"
      : isUngrounded
        ? "模型未能真正看到你的参考图，已拦截以防瞎编"
        : isEncodeFail
          ? "部分参考图无法读取或编码"
          : "识图分析未成功";
    const hint = isUnsupported
      ? "为了防止纯文本模型脱离原图凭空编造方案，系统已主动拦截。请切换至标注「✓ 看图」的官网识图服务、支持看图的第三方模型，或 Claude / Codex / OpenCode / DSH。"
      : isUngrounded
        ? "检测到模型返回了无法读图或未基于原图的内容。请切换其他多模态识图模型后重新读图，避免产出跑题方案。"
        : isEncodeFail
          ? "请重新添加或勾选清晰的本地参考图（PNG/JPG/WebP）后再试。"
          : "可先尝试切换识图模型或检查网络/登录状态后重新读图。";
    return el("section", { class: "rm-vision-err-card", role: "alert" },
      el("div", { class: "rm-vision-err-head" },
        el("span", { class: "rm-vision-err-icon", "aria-hidden": "true" }, "⚠"),
        el("strong", null, title)
      ),
      errObj?.message ? el("p", { class: "rm-vision-err-msg" }, errObj.message) : null,
      el("p", { class: "rm-vision-err-hint muted" }, hint),
      el("div", { class: "rm-vision-err-acts" },
        el("button", {
          type: "button",
          class: "btn btn-accent-soft btn-sm",
          onClick: openVisionPickerAndFocus,
        }, "🔄 切换识图模型"),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => run(),
        }, "↻ 重新读图")
      )
    );
  }

  function renderPlan(){
    disposeMountedWorkbenches();
    clear(right);
    syncAnalyzeButton();
    const plan=d.plan;
    const selPaths = d.images.filter(p => d.selected.has(p));
    const curIntent = ALL_REMIX_INTENTS.find((x) => x.id === (d.intent || "note")) || PRIMARY_REMIX_INTENTS[0];
    if(!plan){
      if (d.visionError) {
        right.append(
          el("h2", null, curIntent.id === "note" ? "出图方案" : `${curIntent.icon} 拆解预览`),
          renderVisionErrorCard(d.visionError)
        );
        return;
      }
      const fMeta = getFidelityMeta(d.fidelityMode);
      const emptyTips = {
        note: [
          d.fidelityMode === "exact"
            ? "🎯 原样精仿：1:1 锁定原图构图与细节"
            : d.fidelityMode === "inspire"
              ? "✨ 自由发挥：借原图氛围与节奏重新创作"
              : "🎨 借风重做：先核验 AI 看到了什么，再确认方案",
          d.fidelityMode === "exact"
            ? "点击左侧「读图并生成图文方案」可先核验识图并逐字提取图中文字；若无需改字也可直接点左侧「⚡ 跳过拆解直接 1:1 复刻」。"
            : d.fidelityMode === "inspire"
              ? "填好左侧你想画的新主题后点击读图。AI 会先向你核验它从原图中看到的视觉信息，再生成纯文字重绘方案。"
              : "在左侧选图并点击读图（新主题留空将严格沿用原图题材与主角做同款变体）。读图后可先核验 AI 看到的画面，再调整画风、角色与分镜。",
          `当前复刻方式：${fMeta.icon} ${fMeta.label}（${fMeta.sub}）· 读图完成后右侧顶部将第一时间展示「🔍 识图核验」，杜绝跑题瞎编。`,
        ],
        style: [
          "🎨 提取画风：提炼可跨题材复用的画风配方",
          "AI 会先逐图核验所见内容，再自动过滤具体物体与情节，只抽取出绘画媒介、线条笔触、色彩体系、材质肌理与光影氛围。",
          "完成后可一键存入「我的画风」永久复用，或直接带入生图工作台创作新主题。",
        ],
        layout: [
          "📐 提取构图：抽离具象物体，提炼通用图型骨架",
          "AI 会分析画面分区比例、留白节奏、标题与文字层级、视觉动线，生成一套去具象化的自定义图型配方。",
          "完成后可一键存入「我的图型」，或直接套用该构图进入生图工作台。",
        ],
        asset: [
          "👤 提取角色 / 道具 / 场景，引导至 AI 资产工坊生图",
          "AI 会逐一识别图中的主角、配角、关键道具与场景环境；多位角色严格拆分为独立卡片并生成独立 16:9 三视图定妆描述。",
          "完成后可一键带入全屏「AI 资产构建工坊」批量生成定妆图，或直接带图去生图工作台。",
        ],
        custom: [
          "✨ 自定义组合：只提取你勾选的维度",
          "自由组合画风、构图、角色、配色光影与图文结构，并在要求栏写清意图。",
          "右侧将先展示识图核验，再按你的勾选呈现对应模块卡片。",
        ],
      };
      const [h3, p1, p2] = emptyTips[curIntent.id] || emptyTips.note;
      right.append(el("h2",null, curIntent.id === "note" ? "出图方案" : `${curIntent.icon} 拆解预览`),
        el("div",{class:"rm-empty"},
          el("strong",null,h3),
          el("p",null,p1),
          el("p",{class:"muted"},p2)));
      return;
    }
    const isModularPlan = Boolean(plan.intent && plan.intent !== "note");
    const cast=plan.characters ||= [];
    plan.tagLine ??= (plan.tags||[]).join(" ");
    const planFidelity = plan.fidelityMode || (plan.exact ? "exact" : d.fidelityMode || "style_ref");
    const planRefMode = fidelityToRefMode(planFidelity);
    const isExactPlan = planRefMode === "pixel_lock";

    const undoBtn = d.prevPlan ? el("button",{type:"button",class:"btn btn-sm rm-undo-btn",disabled:isRefining,
      title:"回退到上一次 AI 精修前的方案与文案",onClick:()=>{
        d.plan=clonePlan(d.prevPlan);
        d.prevPlan=null;
        d.refineStatus="已恢复到上次精修前的方案";
        d.refineError=false;
        renderPlan();
      }},"↩ 撤销精修") : null;

    const refinePlaceholder = isModularPlan
      ? ({
          style: "说说想怎么微调画风？如：线条更细、去掉暗角、纸纹更明显…（Ctrl+Enter）",
          layout: "说说想怎么微调构图？如：顶部标题区加大、改成左右三栏对比…（Ctrl+Enter）",
          asset: "说说想怎么微调资产？如：把角色年龄调小一点、衣服改成浅蓝针织…（Ctrl+Enter）",
        }[plan.intent] || "说说想怎么调整当前拆解结果…（Ctrl+Enter 提交）")
      : "说说你想怎么改？如：标题更有悬念、第 2 页换成咖啡桌俯拍、正文去掉说教感…（Ctrl+Enter 提交）";

    const refineInput=el("textarea",{class:"input rm-refine-input",rows:2,disabled:isRefining,
      "aria-label":"AI 修改建议",
      placeholder:refinePlaceholder,
      onInput:e=>{d.refineText=e.target.value;}});
    refineInput.value=d.refineText||"";
    const refineBtn=el("button",{type:"button",class:"btn btn-accent-soft rm-refine-submit",disabled:isRefining,
      onClick:()=>refinePlan()},"✨ 执行精修");
    refineInput.addEventListener("keydown",e=>{
      if((e.ctrlKey||e.metaKey)&&e.key==="Enter"){e.preventDefault();refinePlan();}
    });
    async function refinePlan(){
      const instruction=(refineInput.value||"").trim();
      if(!instruction){refineInput.focus();return toast("请先输入或点选一条修改建议");}
      if(isRefining||!d.plan)return;
      isRefining=true;
      d.refineText=instruction;
      d.refineStatus="";
      d.refineError=false;
      d.refineOpen=true;
      const rev=d.revision;
      const prevObs = clonePlan(d.plan.observations || []);
      const prevMeta = clonePlan(d.plan.visionMeta || null);
      const prevStyleName = d.plan.styleName || d.styleName || "";
      const prevPagesMeta = (d.plan.pages || []).map((p) => ({
        sourceImage: p.sourceImage || "",
        sourceImages: Array.isArray(p.sourceImages) ? [...p.sourceImages] : [],
        sourceImageIndices: Array.isArray(p.sourceImageIndices) ? [...p.sourceImageIndices] : [],
        refMode: p.refMode || "",
        ratio: p.ratio || "",
      }));
      const snapshot = isModularPlan
        ? clonePlan(d.plan)
        : {
            summary:d.plan.summary||"",style:d.plan.style||"",styleName:prevStyleName,
            characters:[...(d.plan.characters||[])],
            exact:isExactPlan,
            fidelityMode:planFidelity,
            multiImageMode:d.plan.multiImageMode || d.multiImageMode || "shared_ref",
            observations:prevObs,
            visionMeta:prevMeta,
            pages:(d.plan.pages||[]).map(p=>({
              title:p.title||"",subject:p.subject||"",copy:p.copy||"",cast:[...(p.cast||[])],
              sourceImage:p.sourceImage||"",
              sourceImages:Array.isArray(p.sourceImages)?[...p.sourceImages]:[],
              sourceImageIndices:Array.isArray(p.sourceImageIndices)?[...p.sourceImageIndices]:[],
              refMode:p.refMode||planRefMode,
              ratio:p.ratio||"",
            })),
            title:d.plan.title||"",content:d.plan.content||"",
            tags:String(d.plan.tagLine ?? (d.plan.tags||[]).join(" ")).split(/[\s,，#＃]+/).filter(Boolean),
          };
      refineBtn.textContent="✨ 精修中…";
      refineBtn.disabled=true;
      refineInput.disabled=true;
      try{
        const next=await api("POST","/api/remix/refine",{
          plan:snapshot,instruction,characters:d.characters||"auto",
          exact:isExactPlan,
          modelRef:d.refineModelRef==="site:auto"?"site:text":d.refineModelRef,
        });
        if(rev!==d.revision||draft!==d)return;
        // Preserve grounding & reference bindings across text-only refinement
        if ((!Array.isArray(next.observations) || !next.observations.length) && prevObs.length) {
          next.observations = prevObs;
        }
        if (!next.visionMeta && prevMeta) next.visionMeta = prevMeta;
        if (!next.fidelityMode) next.fidelityMode = planFidelity;
        if (!next.styleName && prevStyleName) next.styleName = prevStyleName;
        if (!isModularPlan && Array.isArray(next.pages) && next.pages.length === prevPagesMeta.length) {
          next.pages.forEach((pg, idx) => {
            const pm = prevPagesMeta[idx];
            if (!pg.sourceImage && pm.sourceImage) pg.sourceImage = pm.sourceImage;
            if ((!Array.isArray(pg.sourceImages) || !pg.sourceImages.length) && pm.sourceImages.length) pg.sourceImages = pm.sourceImages;
            if ((!Array.isArray(pg.sourceImageIndices) || !pg.sourceImageIndices.length) && pm.sourceImageIndices.length) pg.sourceImageIndices = pm.sourceImageIndices;
            if (!pg.refMode && pm.refMode) pg.refMode = pm.refMode;
            if (!pg.ratio && pm.ratio) pg.ratio = pm.ratio;
          });
        }
        d.prevPlan=clonePlan(snapshot);
        d.plan=next;
        d.refineText="";
        d.refineError=false;
        d.refineStatus=next.summary ? `✓ ${next.summary}` : "✓ 已按建议完成精修";
        renderPlan();
        toast("✓ 已按你的建议完成 AI 精修");
      }catch(e){
        if(rev!==d.revision||draft!==d)return;
        d.refineError=true;
        d.refineStatus=e?.message||"精修失败，请更换模型或稍后重试";
        renderPlan();
      }finally{
        isRefining=false;
      }
    }

    const refineBox=el("section",{class:"rm-refine"+(isRefining?" is-busy":""),"aria-label":"AI 辅助修改方案与文案"},
      el("div",{class:"rm-refine-head"},
        el("div",{class:"rm-refine-title-group"},
          el("strong",null,"✨ AI 辅助精修"),
          el("span",{class:"muted"}, isModularPlan ? "一句话微调当前提炼结果" : "输入建议，智能修正分镜、画风或正文")),
        refinePicker.el),
      !isModularPlan
        ? el("div",{class:"rm-refine-chips"},
            ...REFINE_PRESETS.map(p=>el("button",{type:"button",class:"rm-refine-chip",disabled:isRefining,
              onClick:()=>{
                const cur=(refineInput.value||"").trim();
                refineInput.value=cur?(cur.includes(p.prompt)?cur:`${cur}；${p.prompt}`):p.prompt;
                d.refineText=refineInput.value;
                refineInput.focus();
              }},p.label)))
        : null,
      el("div",{class:"rm-refine-row"},refineInput,refineBtn),
      d.refineStatus?el("div",{class:"rm-refine-note"+(d.refineError?" is-error":""),role:"status"},d.refineStatus):null
    );

    if (isModularPlan) {
      const modularNodes = renderModularExtractionPanel({
        plan,
        d,
        selPaths,
        ctx,
        refineBox,
        undoBtn,
        renderPlan,
        probeLocalImageRatio,
        onSwitchVisionModel: openVisionPickerAndFocus,
        onRetry: () => run(),
        registerCleanup: (fn) => {
          if (typeof fn === "function") activeCleanups.push(fn);
        },
      });
      right.append(...modularNodes);
      return;
    }

    // ---- Note mode right pane (Trust-First Hierarchy) ----
    const leadImg = d.images.find(p => d.selected.has(p)) || d.images[0] || "";
    if (!d.styleName) d.styleName = suggestRemixStyleName(plan);
    const styleNameIn = el("input", {
      type: "text",
      class: "input rm-style-name-in",
      placeholder: "输入自建画风名称（如：暖黄纸感简笔风）",
      "aria-label": "自建画风名称",
      value: d.styleName,
      disabled: !d.saveAsStyle,
      onInput: (e) => { d.styleName = e.target.value; },
    });
    const styleSaveMeta = el("div", { class: "rm-style-save-meta" + (d.saveAsStyle ? "" : " is-off") },
      leadImg ? el("img", { class: "rm-style-save-thumb", src: localImg(leadImg, 96), alt: "临时封面", title: "先以参考图作临时封面，生成首图后自动替换为你的成图" }) : null,
      styleNameIn,
      d.savedStyleNumber ? el("span", { class: "rm-style-saved-tag" }, `✓ ${d.savedStyleNumber}`) : null
    );
    const saveStyleChk = el("input", {
      type: "checkbox",
      checked: Boolean(d.saveAsStyle),
      onChange: (e) => {
        d.saveAsStyle = Boolean(e.target.checked);
        styleNameIn.disabled = !d.saveAsStyle;
        styleSaveMeta.classList.toggle("is-off", !d.saveAsStyle);
      },
    });
    const styleSaveBar = el("div", { class: "rm-style-save" },
      el("label", { class: "rm-style-save-toggle" },
        saveStyleChk,
        el("span", null, "确认时顺便存入「我的画风」")
      ),
      styleSaveMeta
    );

    const fMeta = getFidelityMeta(planFidelity);
    const groundingStrip = renderVisionGroundingStrip({
      plan,
      selPaths,
      d,
      onSwitchVisionModel: openVisionPickerAndFocus,
      onRetry: () => run(),
      onToggleCollapse: () => {
        d.groundingCollapsed = !d.groundingCollapsed;
        renderPlan();
      },
    });

    const contentWrap = el("div", { class: "rm-result-body" });
    contentWrap.append(
      el("div", { class: "rm-head-bar" },
        el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
          el("h2", null, "出图方案 · " + plan.pages.length + " 页"),
          el("span", { class: "rm-mode-pill " + getRefModeBadge(planRefMode).cls }, `${fMeta.icon} ${fMeta.label}`)
        ),
        undoBtn
      ),
      ...(groundingStrip ? [groundingStrip] : []),
      ...(plan.warnings || []).map((text) => el("p", { class: "rm-summary rm-warning-note", role: "alert" }, text)),
      ...(plan.summary ? [el("p", { class: "rm-summary" }, plan.summary)] : []),
      edit(plan, "style", "全套视觉设定", 3),
      styleSaveBar
    );

    function renderCast() {
      if (!cast.length) {
        if (d.characters === "off") return;
        contentWrap.append(
          el("div", { class: "rm-cast-empty-bar" },
            el("span", { class: "muted" }, "未锁定固定角色（每页按画面独立安排主体）"),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => { cast.push(""); renderPlan(); },
            }, "＋ 添加固定角色")
          )
        );
        return;
      }
      const box = el("section", { class: "rm-cast" });
      const toAssetKitBtn = el("button", {
        type: "button",
        class: "btn btn-sm",
        title: "将已识别的独立角色送入「AI 资产构建工坊」生成专属 16:9 三视图定妆图",
        onClick: () => {
          const validChars = cast.map((desc, idx) => String(desc || "").trim()).filter(Boolean);
          if (!validChars.length) return toast("请先填写角色外貌特征");
          const draftChars = validChars.map((desc, idx) => {
            const nameMatch = desc.match(/^([^：:，,（(\s]{1,12})[：:]/);
            const name = nameMatch ? nameMatch[1].trim() : `角色 ${idx + 1}`;
            return {
              tempId: `rm_note_ch_${idx + 1}`,
              name,
              roleTag: idx === 0 ? "主角" : "配角",
              baseFeatures: desc,
              appearance: `16:9 独立角色定妆三视图（正面全身、侧面全身、背面全身），纯浅暖灰干净背景，仅包含单一角色「${name}」，${desc}，比例结构一致、线条清晰干净、无多余文字水印。`,
              portraitView: "three_view",
              refImage: leadImg || "",
              selected: true,
              scope: "core",
            };
          });
          ctx.go("asset-kits", {
            openArchitect: true,
            architectSeed: {
              draft: {
                kitName: (d.styleName || plan.styleName || "灵感复刻") + " · 角色资产",
                summary: plan.summary || "",
                defaultStyleId: d.savedStyleNumber || "",
                characters: draftChars,
                props: [],
                scenes: [],
              },
              images: leadImg ? [leadImg] : [],
              notice: `已从「灵感复刻」带入 ${draftChars.length} 位独立角色（严格单角色独立 16:9 三视图定妆）。点击右下角即可一键入库并批量生成定妆图。`,
            },
          });
        },
      }, "👤 送入资产工坊定妆 ↗");

      box.append(
        el("div", { class: "rm-cast-head" },
          el("div", { class: "col", style: { gap: "2px" } },
            el("strong", null, "固定角色 · " + cast.length + " 位（单角色独立设定）"),
            el("span", { class: "muted", style: { fontSize: "12px" } }, "只在勾选出镜的页面写入对应角色特征，多人严禁混写。")
          ),
          toAssetKitBtn
        )
      );
      cast.forEach((_, i) => {
        box.append(
          el("div", { class: "rm-cast-card" },
            edit(cast, i, "角色 " + (i + 1) + " · 名称与固定外貌服饰", 3),
            el("div", { class: "rm-cast-card-foot" },
              el("button", {
                type: "button",
                class: "btn btn-sm",
                onClick: () => {
                  cast.splice(i, 1);
                  for (const pg of plan.pages) pg.cast = (pg.cast || []).filter((n) => n !== i + 1).map((n) => (n > i + 1 ? n - 1 : n));
                  renderPlan();
                },
              }, "移除此角色")
            )
          )
        );
      });
      if (d.characters !== "off") {
        box.append(el("button", { type: "button", class: "btn btn-sm", onClick: () => { cast.push(""); renderPlan(); } }, "＋ 添加固定角色"));
      }
      contentWrap.append(box);
    }
    renderCast();

    const refLightboxItems = selPaths.map((sp, idx) => ({
      path: sp,
      thumb: sp,
      title: `参考原图 ${idx + 1}`,
    }));

    plan.pages.forEach((p, i) => {
      p.cast ||= [];
      const bound = resolvePageBindings(p, i, selPaths, planRefMode);
      p.refMode = bound.refMode;
      p.sourceImages = bound.sourceImages;
      p.sourceImage = bound.sourceImages[0] || "";
      p.sourceImageIndices = bound.sourceImageIndices;

      const modeBadge = getRefModeBadge(p.refMode);
      const ratioSel = el("select", {
        class: "input rm-slide-ratio-sel",
        "aria-label": `第 ${i + 1} 页画幅比例`,
        title: "本页画幅比例",
        onChange: (e) => { p.ratio = e.target.value; updateStickySummary(); },
      }, ...STANDARD_REMIX_RATIOS.map(([r]) =>
        el("option", { value: r, selected: (p.ratio || "3:4") === r }, r)
      ));
      if (!p.ratio) p.ratio = "3:4";

      const removePageBtn = plan.pages.length > 1
        ? el("button", {
            type: "button",
            class: "btn btn-sm rm-slide-rm-btn",
            title: "从当前出图方案中移除这一页",
            onClick: () => {
              plan.pages.splice(i, 1);
              if (Array.isArray(plan.characters) && plan.characters.length) {
                const used = new Set();
                plan.pages.forEach((pg) => (pg.cast || []).forEach((n) => used.add(n)));
                const remap = new Map();
                const kept = [];
                plan.characters.forEach((desc, idx) => {
                  if (used.has(idx + 1)) {
                    kept.push(desc);
                    remap.set(idx + 1, kept.length);
                  }
                });
                plan.characters = kept;
                plan.pages.forEach((pg) => {
                  pg.cast = [...new Set((pg.cast || []).map((n) => remap.get(n)).filter(Boolean))];
                });
              }
              renderPlan();
            },
          }, "× 移除")
        : null;

      const refChipStrip = p.refMode !== "text_only" && p.sourceImages.length > 0
        ? el("div", { class: "rm-slide-refs" },
            ...p.sourceImages.map((sp) => {
              const origIdx = selPaths.indexOf(sp);
              const labelNum = origIdx >= 0 ? origIdx + 1 : i + 1;
              return el("button", {
                type: "button",
                class: "rm-slide-src-chip " + modeBadge.cls,
                title: p.refMode === "pixel_lock"
                  ? `点击预览原图 ${labelNum}（1:1 像素级直参基准）`
                  : `点击预览原图 ${labelNum}（作为本页画风/角色视觉参考）`,
                onClick: () => {
                  const lbIdx = refLightboxItems.findIndex((x) => x.path === sp);
                  openMediaLightbox({
                    items: lbIdx >= 0 ? refLightboxItems : [{ path: sp, thumb: sp, title: `原图 ${labelNum}` }],
                    index: Math.max(0, lbIdx),
                    title: `第 ${i + 1} 页 · 绑定参考原图`,
                  });
                },
              },
                el("img", { src: localImg(sp, 64), alt: `原图 ${labelNum}` }),
                el("span", null, `原图 ${labelNum}`)
              );
            })
          )
        : null;

      const toggleRefEditBtn = p.refMode !== "text_only" && selPaths.length > 1
        ? el("button", {
            type: "button",
            class: "rm-slide-ref-edit-btn",
            title: "自由勾选绑定到本页的参考原图",
            onClick: () => {
              p._editingRefs = !p._editingRefs;
              renderPlan();
            },
          }, p._editingRefs ? "完成" : "换参考图")
        : null;

      const refPickerStrip = p._editingRefs && p.refMode !== "text_only" && selPaths.length > 1
        ? el("div", { class: "rm-slide-ref-picker" },
            el("span", { class: "muted", style: { fontSize: "11.5px" } },
              p.refMode === "pixel_lock" ? "点选本页 1:1 锁定原图：" : "勾选挂载到本页的参考原图（可多选）："
            ),
            el("div", { class: "rm-slide-ref-opts" },
              ...selPaths.map((sp, sIdx) => {
                const on = p.sourceImages.includes(sp);
                return el("button", {
                  type: "button",
                  class: "rm-slide-ref-opt" + (on ? " is-on" : ""),
                  "aria-pressed": String(on),
                  onClick: () => {
                    if (p.refMode === "pixel_lock") {
                      p.sourceImages = [sp];
                    } else if (on) {
                      if (p.sourceImages.length > 1) {
                        p.sourceImages = p.sourceImages.filter((x) => x !== sp);
                      } else {
                        return toast("至少保留 1 张参考原图（若不需要参考图请切换为「自由发挥」）");
                      }
                    } else {
                      p.sourceImages = [...p.sourceImages, sp];
                    }
                    p.sourceImage = p.sourceImages[0] || "";
                    p.sourceImageIndices = p.sourceImages.map((x) => selPaths.indexOf(x) + 1).filter((n) => n > 0);
                    renderPlan();
                  },
                },
                  el("img", { src: localImg(sp, 64), alt: `图 ${sIdx + 1}` }),
                  el("span", null, (on ? "✓ " : "") + `图 ${sIdx + 1}`)
                );
              })
            )
          )
        : null;

      const slideHead = el("div", { class: "rm-slide-head" },
        el("div", { class: "rm-slide-head-left" },
          el("strong", null, "第 " + (i + 1) + " 页"),
          el("span", { class: "rm-ref-mode-pill " + modeBadge.cls }, modeBadge.text),
          refChipStrip,
          toggleRefEditBtn
        ),
        el("div", { class: "rm-slide-head-right" }, ratioSel, removePageBtn)
      );

      const row = el("section", { class: "rm-slide" },
        slideHead,
        refPickerStrip,
        edit(p, "title", "页标题"),
        edit(p, "subject", "画面描述", 4),
        edit(p, "copy", "画面文字", 2)
      );
      if (cast.length) {
        row.append(el("div", { class: "rm-line" }, "出镜",
          ...cast.map((_, idx) => el("label", null, el("input", {
            type: "checkbox",
            checked: p.cast.includes(idx + 1),
            onChange: (e) => { p.cast = e.target.checked ? [...p.cast, idx + 1] : p.cast.filter((n) => n !== idx + 1); },
          }), " 角色 " + (idx + 1)))));
      }
      contentWrap.append(row);
    });

    plan.tagLine ??= (plan.tags || []).join(" ");
    contentWrap.append(
      el("h2", null, "笔记文案"),
      edit(plan, "title", "新标题"),
      edit(plan, "content", "改写正文", 5),
      edit(plan, "tagLine", "话题 · 空格分隔")
    );

    // ---- Sticky Footer + Collapsible AI Refine Drawer ----
    const stickySummary = el("span", { class: "rm-sticky-summary" });
    const updateStickySummary = () => {
      const ratios = [...new Set(plan.pages.map((p) => p.ratio || "3:4"))];
      const ratioStr = ratios.length === 1 ? ratios[0] : `${ratios[0]} 等`;
      const boundCount = new Set(plan.pages.flatMap((p) => (p.refMode !== "text_only" ? (p.sourceImages || []) : []))).size;
      const refDesc = planRefMode === "text_only"
        ? "纯文字重绘"
        : (boundCount > 0 ? `挂 ${boundCount} 张原图${planRefMode === "pixel_lock" ? " 1:1 锁定" : "参考"}` : "无参考图");
      stickySummary.textContent = `${plan.pages.length} 页 · ${ratioStr} · ${fMeta.label} · ${refDesc}`;
    };
    updateStickySummary();

    const refineOpen = Boolean(d.refineOpen || isRefining || d.refineError);
    const refineToggleBtn = el("button", {
      type: "button",
      class: "btn btn-sm rm-refine-toggle-btn" + (refineOpen ? " is-open" : ""),
      "aria-expanded": String(refineOpen),
      onClick: () => {
        d.refineOpen = !refineOpen;
        renderPlan();
      },
    },
      refineOpen ? "✨ 收起 AI 精修 ▴" : "✨ AI 精修 ▾",
      d.refineStatus && !refineOpen ? el("span", { class: "rm-refine-dot", title: d.refineStatus }) : null
    );

    const confirmBtn = button(
      isExactPlan ? "确认方案，1:1 精确复刻出图 →" : "确认方案，进入生图工作台 →",
      async () => {
        if (!plan.style.trim() || plan.pages.some((p) => !p.subject.trim()) || !plan.title.trim() || !plan.content.trim()) {
          return toast("请补全画面、视觉设定和笔记文案");
        }
        if (d.characters === "fixed" && !cast.length) return toast("请添加固定角色，或切换为不固定");
        if (cast.some((v, i) => !v.trim() || !plan.pages.some((p) => p.cast.includes(i + 1)))) {
          return toast("请补全角色特征，并至少勾选一个出镜页");
        }
        confirmBtn.disabled = true;
        try {
          let savedStyleMeta = null;
          if (d.saveAsStyle) {
            savedStyleMeta = await saveRemixStyleToMine(plan, leadImg);
          }
          if (getAutoSaveViralPref()) {
            await saveCurrentToViral({ silent: true });
          }
          const pages = await Promise.all(plan.pages.map(async (p, idx) => {
            const bound = resolvePageBindings(p, idx, selPaths, planRefMode);
            const leadSrc = bound.sourceImages[0] || "";
            const ratio = p.ratio || (leadSrc ? await probeLocalImageRatio(leadSrc) : "3:4");
            return {
              title: p.title,
              subject: p.subject,
              copy: p.copy,
              sourceImage: leadSrc,
              sourceImages: bound.sourceImages,
              sourceImageIndices: bound.sourceImageIndices,
              refMode: bound.refMode,
              ratio,
              characterGuide: p.cast.map((n) => "角色 " + n + "：" + cast[n - 1]).join("\n"),
            };
          }));
          ctx.go("create", {
            preparedRemix: {
              fidelityMode: planFidelity,
              refMode: planRefMode,
              exact: isExactPlan,
              sourceImages: [...selPaths],
              pages,
              style: plan.style,
              styleName: String(d.styleName || plan.styleName || "").trim(),
              title: plan.title,
              content: plan.content,
              tags: plan.tagLine.split(/[\s,，#＃]+/).filter(Boolean),
              characters: [...cast],
              observations: Array.isArray(plan.observations) ? plan.observations : [],
              visionMeta: plan.visionMeta || null,
              savedStyle: savedStyleMeta,
            },
          });
        } finally {
          confirmBtn.disabled = false;
        }
      },
      true
    );

    const stickyFoot = el("div", { class: "rm-sticky-foot" },
      refineOpen ? el("div", { class: "rm-refine-drawer" }, refineBox) : null,
      el("div", { class: "rm-sticky-bar" },
        el("div", { class: "rm-sticky-left" },
          stickySummary,
          refineToggleBtn
        ),
        confirmBtn
      )
    );

    right.append(contentWrap, stickyFoot);
  }
  async function saveRemixStyleToMine(plan, leadImg) {
    const traits = String(plan?.style || "").trim();
    if (!traits) return null;
    const cover = String(leadImg || "").trim();
    if (!cover) {
      toast("请先选择至少 1 张参考原图作为封面，才能存入「我的画风」");
      return null;
    }
    const name = String(d.styleName || "").trim() || suggestRemixStyleName(plan);
    try {
      const res = await api("POST", "/api/mine/styles", {
        docId: d.savedStyleDocId || "",
        number: d.savedStyleNumber || "",
        name,
        description: traits,
        traits,
        traitsEn: traits,
        image: cover,
        images: [cover],
        requireCover: true,
      });
      const st = res?.style || {};
      if (res?.docId) d.savedStyleDocId = res.docId;
      if (st.number) d.savedStyleNumber = st.number;
      window.dispatchEvent(new CustomEvent("handraw:custom-resource-saved", { detail: { kind: "style", item: st } }));
      toast(`✓ 已存入自建画风「${name}」${st.number ? `（${st.number}）` : ""}，首图生成后将自动替换封面`);
      return {
        docId: res?.docId || d.savedStyleDocId || "",
        number: st.number || d.savedStyleNumber || "",
        name,
        traits,
        coverReplaced: false,
      };
    } catch (e) {
      toast("自建画风保存未成功：" + (e?.message || "可稍后在我的画风中手动添加"));
      return null;
    }
  }
  let savingViral = false;
  let saveViralBtn = null;
  async function saveCurrentToViral({ silent = false } = {}) {
    if (savingViral) return false;
    if (!d.images.length && !String(d.title || "").trim() && !String(d.text || "").trim()) {
      if (!silent) toast("请先导入图片或填写笔记内容再收藏");
      return false;
    }
    savingViral = true;
    if (saveViralBtn) {
      saveViralBtn.disabled = true;
      saveViralBtn.textContent = "收藏中…";
    }
    try {
      const m = d.metrics && typeof d.metrics === "object" ? d.metrics : {};
      const payload = {
        platform: d.platform || "xiaohongshu",
        contentType: d.contentType || (d.videoSrc || d.videoPath || d.videoUrl ? "video" : "note"),
        title: String(d.title || "").trim() || "小红书笔记",
        summary: String(d.text || "").trim().slice(0, 220),
        rawText: String(d.text || "").trim(),
        sourceUrl: String(d.sourceUrl || "").trim(),
        authorName: String(d.authorName || "").trim(),
        authorHandle: String(d.authorHandle || "").trim(),
        localImagePaths: d.images.slice(0, 24),
        ingestMode: "remix",
        metrics: {
          views: Number(m.views || 0),
          likes: Number(m.likes || 0),
          collects: Number(m.collects || 0),
          comments: Number(m.comments || 0),
          shares: Number(m.shares || 0),
          imageCount: Math.max(Number(m.imageCount || 0), d.images.length),
          metricSource: m.metricSource || "clipper",
        },
      };
      if (d.plan) {
        payload.analysis = {
          whyItWorked: d.plan.summary || "",
          visualStyleNotes: d.plan.style || "",
          remixPages: (d.plan.pages || []).map((p, idx) => `第 ${idx + 1} 页 ${p.title || ""}：${p.subject || ""}`.trim()),
          titleTemplates: d.plan.title ? [d.plan.title] : [],
        };
      }
      const res = await api("POST", "/api/viral", payload);
      d.savedViralId = res?.item?.id || d.savedViralId || "saved";
      if (saveViralBtn) saveViralBtn.textContent = d.plan ? "✓ 已更新到爆款库" : "✓ 已收藏到爆款库";
      if (!silent) inkFeedback("已收藏到爆款库", { icon: "heart", tone: "seal" });
      return true;
    } catch (e) {
      if (saveViralBtn) saveViralBtn.textContent = "🔥 收藏到爆款库";
      if (!silent) toast(e?.message || "收藏失败");
      return false;
    } finally {
      savingViral = false;
      if (saveViralBtn) saveViralBtn.disabled = false;
    }
  }
  async function run(){
    const paths=d.images.filter(p=>d.selected.has(p));
    if(!paths.length)return toast("请先选择要分析的图片");
    const vStatus = picker.getVisionStatus ? picker.getVisionStatus() : { supported: true };
    if (!vStatus.supported && vStatus.reason === "no_vision") {
      d.visionError = {
        code: "VISION_UNSUPPORTED",
        message: `当前所选的「${picker.getDisplayLabel()}」不支持看图。`,
      };
      d.plan = null;
      renderPlan();
      toast("当前模型不支持看图，请先切换为支持看图的识图模型");
      return;
    }
    left.disabled=true;
    d.visionError=null;
    const revision=d.revision;
    const intent = d.intent || "note";
    const intentMeta = ALL_REMIX_INTENTS.find((x) => x.id === intent) || PRIMARY_REMIX_INTENTS[0];
    const isExact = intent === "note" && d.fidelityMode === "exact";
    const effPaths = isExact && d.exactScope === "first" && paths.length > 1 ? [paths[0]] : paths;
    const effCount = isExact ? effPaths.length : d.count;
    const fidelityMode = intent === "note" ? (d.fidelityMode || "style_ref") : "style_ref";
    const effStrength = fidelityMode === "exact" ? 100 : (fidelityMode === "style_ref" ? 75 : 35);
    const keepOriginalTopic = intent === "note" && !String(d.request || "").trim() && fidelityMode !== "inspire";
    const multiImageMode = (effPaths.length > 1 && effCount < effPaths.length)
      ? (d.multiImageMode || "shared_ref")
      : (effPaths.length === effCount ? "per_image" : "shared_ref");

    const loaderSteps = {
      note: [
        { label: `精读并核验 ${effPaths.length} 张参考图画面主体与文字`, durationMs: 1800 },
        { label: `按「${getFidelityMeta(fidelityMode).label}」生成 ${effCount} 页分镜与画风`, durationMs: 3600 },
        { label: "整理配套笔记标题、正文与话题", durationMs: 3200 },
      ],
      style: [
        { label: `核验 ${paths.length} 张参考图笔触、材质与光影`, durationMs: 1600 },
        { label: "剥离具体画面物体，抽象通用画风基因", durationMs: 3000 },
        { label: "生成中英双语画风配方与配色标签", durationMs: 2600 },
      ],
      layout: [
        { label: `核验 ${paths.length} 张参考图版面分区与留白`, durationMs: 1600 },
        { label: "抽离具体题材，提炼通用构图骨架", durationMs: 3000 },
        { label: "输出可复用图型指令与画幅建议", durationMs: 2600 },
      ],
      asset: [
        { label: `逐图核验并识别人物、道具与标志性场景`, durationMs: 1800 },
        { label: "按单角色独立成卡原则拆解外貌与服饰", durationMs: 3400 },
        { label: "补全每位角色的独立 16:9 三视图定妆词", durationMs: 3000 },
      ],
      custom: [
        { label: `按勾选维度核验并定向读图 (${paths.length} 张)`, durationMs: 1800 },
        { label: "融合自定义要求，拆解对应模块卡片", durationMs: 3400 },
        { label: "匹配最佳去向并整理输出", durationMs: 2800 },
      ],
    };
    status.textContent="";
    const loader = createHandrawLoaderOverlay(right, {
      title: `AI 正在${intentMeta.label}`,
      subtitle: `正在深度读图并核验所选 ${effPaths.length} 张参考图，请稍候片刻`,
      sealText: intentMeta.seal || "墨",
      steps: loaderSteps[intent] || loaderSteps.note,
    });
    try {
      const plan=await api("POST","/api/remix/plan",{
        paths: effPaths,
        intent,
        fidelityMode: intent === "note" ? fidelityMode : undefined,
        multiImageMode: intent === "note" ? multiImageMode : undefined,
        keepOriginalTopic: intent === "note" ? keepOriginalTopic : undefined,
        dimensions: intent === "custom" ? (d.dimensions || ["style", "layout"]) : undefined,
        stylePreserve: intent === "style" ? (d.stylePreserve || "faithful") : undefined,
        layoutCategory: intent === "layout" ? (d.layoutCategory || "auto") : undefined,
        assetScope: intent === "asset" ? (d.assetScope || "auto") : undefined,
        title:d.title||"",text:d.text||"",
        request:d.request,strength:effStrength,count:effCount,exact:isExact,
        characters:d.characters,modelRef:d.modelRef==="site:auto"?"site:vision":d.modelRef,
      });
      if(revision!==d.revision||draft!==d)return;
      loader.finish("✨ 读图核验完成！");
      await new Promise((r) => setTimeout(r, 220));
      loader.destroy();
      d.plan=plan;
      d.prevPlan=null;
      d.styleName = suggestRemixStyleName(plan);
      d.refineStatus="";
      d.refineError=false;
      d.refineOpen=false;
      d.groundingCollapsed=false;
      d.visionError=null;
      renderPlan();
      if (getAutoSaveViralPref()) {
        void saveCurrentToViral({ silent: true });
      }
      if (intent === "note") {
        status.textContent=plan.warnings?.length ? "已保留可用分镜，请先查看右侧识图核验与提示。" : "已完成 "+plan.pages.length+" 页方案，请先核验识图结果。";
      } else {
        status.textContent = plan.summary || "已完成定向拆解，请在右侧核验后继续生图或保存配方。";
      }
      if (right.isConnected) right.scrollIntoView({block:"start"});
    }catch(e){
      loader.destroy();
      d.visionError = { code: e?.code || "", message: e?.message || "识图失败，请更换模型重试" };
      d.plan = null;
      renderPlan();
      status.textContent=e?.message||"识图失败，请更换模型重试";
    }finally{
      left.disabled=false;
    }
  }
  let syncFidelityControls = () => {};
  function renderImages(){
    clear(grid);
    counter.textContent="已导入 "+d.images.length+(d.total>d.images.length?" / "+d.total:"")+" 张 · 选中 "+d.selected.size+" 张";
    syncFidelityControls();
    const lightboxItems = d.images.map((p, idx) => ({
      path: p,
      thumb: p,
      title: d.frameMeta?.[p] ? `视频帧 ${d.frameMeta[p]} · 第 ${idx + 1} 张` : `原图 ${idx + 1}`,
    }));
    d.images.forEach((path,i)=>{
      const selected=d.selected.has(path);
      const frameTs = d.frameMeta?.[path] || "";
      const thumb=el("button",{type:"button","aria-pressed":String(selected),"aria-label":"选择原图 "+(i+1),
        onClick:()=>{
          if(selected)d.selected.delete(path);
          else if(d.selected.size<20)d.selected.add(path);
          else return toast("一次最多分析 20 张原图");
          const scroll=grid.scrollTop;invalidate();renderImages();grid.scrollTop=scroll;
        }},el("img",{src:localImg(path,240),loading:"lazy",alt:"原图 "+(i+1)}),
        el("span",null,(selected?"✓ ":"")+(i+1)+(frameTs ? ` · ${frameTs}` : "")));
      const delBtn = el("button",{type:"button",class:"rm-thumb-del",title:"移除此图","aria-label":"移除原图 "+(i+1),
        onClick:(e)=>{
          e.stopPropagation();
          d.images = d.images.filter((x)=>x!==path);
          d.selected.delete(path);
          if(d.frameMeta) delete d.frameMeta[path];
          invalidate();renderImages();
        }},"×");
      const zoomBtn = el("button",{type:"button",class:"btn",onClick:()=>{
        openMediaLightbox({ items: lightboxItems, index: i, title: "灵感复刻素材" });
      }},"放大");
      grid.append(el("div",{class:"rm-thumb"},thumb,delBtn,zoomBtn));
    });
  }

  // ---------- Video Frame Capture Workbench (#533) ----------
  const videoHost = el("div", { class: "rm-video-host" });
  let activeVideoEl = null;
  let autoCapturing = false;
  let autoCaptureCancel = false;
  let ownedBlobUrl = "";

  function revokeOwnedBlobUrl() {
    if (ownedBlobUrl) {
      try { URL.revokeObjectURL(ownedBlobUrl); } catch {}
      ownedBlobUrl = "";
    }
  }

  function loadLocalVideoFile(file) {
    if (!file || !file.type.startsWith("video/")) return;
    revokeOwnedBlobUrl();
    const blobUrl = URL.createObjectURL(file);
    ownedBlobUrl = blobUrl;
    d.videoSrc = blobUrl;
    d.videoName = file.name || "本地视频";
    d.contentType = "video";
    d.videoCollapsed = false;
    renderVideoWorkbench();
    toast(`🎬 已载入视频「${d.videoName}」，可手动截帧或一键自动抽帧`);
  }

  async function captureFrameFromVideo(videoEl, tsLabel = "") {
    const vw = videoEl?.videoWidth || 0;
    const vh = videoEl?.videoHeight || 0;
    if (!vw || !vh) throw new Error("视频尚未加载出画面，请稍候或先播放一帧");
    const maxEdge = 1440;
    const scale = Math.min(1, maxEdge / Math.max(vw, vh));
    const canvas = document.createElement("canvas");
    canvas.width = Math.max(1, Math.round(vw * scale));
    canvas.height = Math.max(1, Math.round(vh * scale));
    const ctx2d = canvas.getContext("2d");
    if (!ctx2d) throw new Error("无法创建画布上下文");
    ctx2d.drawImage(videoEl, 0, 0, canvas.width, canvas.height);
    const blob = await new Promise((resolve) => canvas.toBlob(resolve, "image/jpeg", 0.90));
    canvas.width = 0;
    canvas.height = 0;
    if (!blob) throw new Error("视频帧导出失败（可能受跨域限制）");
    const safeTag = (tsLabel || fmtVideoTime(videoEl.currentTime)).replace(/[:\s]+/g, "-");
    const file = new File([blob], `frame_${safeTag}_${Date.now()}.jpg`, { type: "image/jpeg" });
    const savedPath = await importTempReferenceFile(file);
    const wasEmpty = d.images.length === 0;
    if (!d.images.includes(savedPath)) d.images.push(savedPath);
    if (d.selected.size < 20) d.selected.add(savedPath);
    d.frameMeta = d.frameMeta || {};
    d.frameMeta[savedPath] = tsLabel || fmtVideoTime(videoEl.currentTime);
    if (wasEmpty) {
      d.count = Math.max(1, d.selected.size);
      d.userCount = d.count;
      const sel = pageCount.querySelector("select");
      if (sel) sel.value = String(d.count);
    }
    invalidate();
    renderImages();
    return savedPath;
  }

  function seekVideoTo(videoEl, targetSec) {
    return new Promise((resolve, reject) => {
      let settled = false;
      const timer = setTimeout(() => {
        if (settled) return;
        settled = true;
        cleanup();
        resolve();
      }, 3500);
      const onSeeked = () => {
        if (settled) return;
        settled = true;
        cleanup();
        // Wait one animation frame so decoded video frame paints cleanly.
        requestAnimationFrame(() => resolve());
      };
      const onError = () => {
        if (settled) return;
        settled = true;
        cleanup();
        reject(new Error("视频跳转失败"));
      };
      const cleanup = () => {
        clearTimeout(timer);
        videoEl.removeEventListener("seeked", onSeeked);
        videoEl.removeEventListener("error", onError);
      };
      videoEl.addEventListener("seeked", onSeeked, { once: true });
      videoEl.addEventListener("error", onError, { once: true });
      try {
        videoEl.currentTime = Math.max(0, Math.min(targetSec, Math.max(0, (videoEl.duration || 0) - 0.05)));
      } catch (err) {
        settled = true;
        cleanup();
        reject(err);
      }
    });
  }

  async function loadYouTubeVideoIntoWorkbench(forceRetry = false) {
    if (d.videoSrc || d.ytVideoLoading) return;
    if (d.platform !== "youtube" || !d.sourceUrl) return;
    if (!forceRetry && d.ytVideoAutoTried) return;
    d.ytVideoAutoTried = true;
    d.ytVideoLoading = true;
    d.ytVideoError = "";
    d.ytVideoStage = "正在解析 YouTube 视频流…";
    renderVideoWorkbench();
    try {
      const cached = await ensureYouTubeLocalVideo({
        sourceUrl: d.sourceUrl,
        itemId: d.savedViralId || d.viralId || "",
        onStage: (msg) => {
          d.ytVideoStage = msg;
          if (root.isConnected) renderVideoWorkbench();
        },
      });
      if (!root.isConnected) return;
      d.videoPath = cached.videoPath;
      d.videoSrc = viralVideoSrc(cached.videoPath);
      d.videoName = d.videoName || d.title || "YouTube 视频";
      d.contentType = "video";
      d.videoCollapsed = false;
      d.ytVideoLoading = false;
      d.ytVideoError = "";
      d.ytVideoStage = "";
      renderVideoWorkbench();
      toast("🎬 YouTube 视频已载入复刻工作台，可拖动进度条手动选帧");
    } catch (err) {
      if (!root.isConnected) return;
      d.ytVideoLoading = false;
      d.ytVideoError = err?.message || "加载 YouTube 视频失败";
      renderVideoWorkbench();
    }
  }

  function renderVideoWorkbench() {
    clear(videoHost);
    activeVideoEl = null;
    const isPendingYouTube = !d.videoSrc && d.platform === "youtube" && Boolean(d.sourceUrl);
    const hasVideo = Boolean(d.videoSrc);
    if (!hasVideo && !isPendingYouTube) {
      videoHost.hidden = true;
      return;
    }
    videoHost.hidden = false;

    if (isPendingYouTube) {
      const retryBtn = el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        disabled: d.ytVideoLoading,
        onClick: () => void loadYouTubeVideoIntoWorkbench(true),
      }, d.ytVideoLoading ? "加载中…" : "↻ 重试载入视频");
      const localBtn = el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => videoInput.click(),
      }, "导入本地视频");
      videoHost.append(
        el("section", { class: "rm-video-card" },
          el("div", { class: "rm-video-head" },
            el("div", { class: "rm-video-title-wrap" },
              el("span", { class: "rm-video-badge" }, "🎬 视频截帧"),
              el("span", { class: "rm-video-name muted" }, d.title || "YouTube 视频")
            ),
            el("div", { class: "rm-video-head-acts" }, localBtn)
          ),
          el("div", { class: "col", style: { gap: "10px", padding: "18px 14px", alignItems: "center", textAlign: "center" } },
            d.ytVideoLoading
              ? el("div", { class: "row", style: { gap: "8px", alignItems: "center", justifyContent: "center" } },
                  el("span", { class: "vr-caching-dot" }),
                  el("span", { style: { fontSize: "13px", color: "var(--ink)" } }, d.ytVideoStage || "正在准备 YouTube 视频以供手动截帧…")
                )
              : el("div", { style: { fontSize: "13px", color: d.ytVideoError ? "var(--danger, #a73521)" : "var(--ink-soft)" } },
                  d.ytVideoError || "点击下方按钮将 YouTube 视频载入工作台，随后可自由拖动进度条手动截帧"
                ),
            el("div", { class: "row", style: { gap: "8px", justifyContent: "center" } }, retryBtn, localBtn)
          )
        )
      );
      if (!d.ytVideoAutoTried) {
        void loadYouTubeVideoIntoWorkbench(false);
      }
      return;
    }

    const toggleBtn = el("button", {
      type: "button",
      class: "rm-video-link-btn",
      onClick: () => {
        d.videoCollapsed = !d.videoCollapsed;
        renderVideoWorkbench();
      },
    }, d.videoCollapsed ? "展开视频截帧" : "收起");

    const swapBtn = el("button", {
      type: "button",
      class: "rm-video-link-btn",
      title: "选择另一段本地视频文件截帧",
      onClick: () => videoInput.click(),
    }, "更换视频");

    const head = el("div", { class: "rm-video-head" },
      el("div", { class: "rm-video-title-wrap" },
        el("span", { class: "rm-video-badge" }, "🎬 视频截帧"),
        el("span", { class: "rm-video-name muted", title: d.videoName || d.title || "" }, d.videoName || "拖动进度条选关键画面，截取后直接用于读图复刻")
      ),
      el("div", { class: "rm-video-head-acts" }, swapBtn, toggleBtn)
    );

    if (d.videoCollapsed) {
      videoHost.append(el("section", { class: "rm-video-card is-collapsed" }, head));
      return;
    }

    const shutterFlash = el("div", { class: "rm-video-flash", "aria-hidden": "true" });
    const videoEl = el("video", {
      class: "rm-video-player",
      src: d.videoSrc,
      controls: true,
      playsinline: true,
      preload: "metadata",
      crossOrigin: "anonymous",
    });
    activeVideoEl = videoEl;

    const timePill = el("span", { class: "rm-video-time mono" }, "00:00 / --:--");
    const syncTimePill = () => {
      const cur = fmtVideoTime(videoEl.currentTime);
      const dur = Number.isFinite(videoEl.duration) && videoEl.duration > 0 ? fmtVideoTime(videoEl.duration) : "--:--";
      timePill.textContent = `${cur} / ${dur}`;
    };
    videoEl.addEventListener("loadedmetadata", syncTimePill);
    videoEl.addEventListener("timeupdate", syncTimePill);

    const stepBackBtn = el("button", {
      type: "button",
      class: "btn btn-sm rm-video-step",
      title: "后退 0.5 秒精调画面",
      onClick: () => {
        videoEl.pause();
        videoEl.currentTime = Math.max(0, (videoEl.currentTime || 0) - 0.5);
        syncTimePill();
      },
    }, "‹ -0.5s");

    const stepFwdBtn = el("button", {
      type: "button",
      class: "btn btn-sm rm-video-step",
      title: "前进 0.5 秒精调画面",
      onClick: () => {
        videoEl.pause();
        const maxT = Number.isFinite(videoEl.duration) && videoEl.duration > 0 ? videoEl.duration : (videoEl.currentTime || 0) + 10;
        videoEl.currentTime = Math.min(maxT, (videoEl.currentTime || 0) + 0.5);
        syncTimePill();
      },
    }, "+0.5s ›");

    const captureBtn = el("button", {
      type: "button",
      class: "btn btn-sm btn-primary rm-video-capture-btn",
      title: "将当前画面截取为高清参考图并自动勾选",
      onClick: async () => {
        if (autoCapturing) return;
        videoEl.pause();
        captureBtn.disabled = true;
        const prevTxt = captureBtn.textContent;
        captureBtn.textContent = "截帧中…";
        try {
          const ts = fmtVideoTime(videoEl.currentTime);
          shutterFlash.classList.remove("is-flash");
          void shutterFlash.offsetWidth;
          shutterFlash.classList.add("is-flash");
          await captureFrameFromVideo(videoEl, ts);
          inkFeedback(`已截取 ${ts} 帧`);
        } catch (err) {
          toast(err?.message || "截帧失败，请确认视频已加载出画面");
        } finally {
          captureBtn.disabled = false;
          captureBtn.textContent = prevTxt;
        }
      },
    }, "📸 截取当前帧");

    const countSel = el("select", {
      class: "input rm-video-count-sel",
      "aria-label": "自动抽帧数量",
      onChange: (e) => { d.autoFrameCount = Number(e.target.value) || 6; },
    },
      el("option", { value: "4", selected: d.autoFrameCount === 4 }, "4 帧"),
      el("option", { value: "6", selected: d.autoFrameCount === 6 }, "6 帧"),
      el("option", { value: "8", selected: d.autoFrameCount === 8 }, "8 帧")
    );

    const autoBtn = el("button", {
      type: "button",
      class: "btn btn-sm rm-video-auto-btn",
      title: "自动跳过片头片尾，按时长等距抽取关键帧",
      onClick: async () => {
        if (autoCapturing) {
          autoCaptureCancel = true;
          return;
        }
        const dur = Number(videoEl.duration || 0);
        if (!Number.isFinite(dur) || dur <= 0.2) {
          toast("请先等待视频加载完成（获取时长后再自动抽帧）");
          return;
        }
        const n = Math.max(2, Math.min(12, Number(d.autoFrameCount) || 6));
        const slotsLeft = Math.max(0, 20 - d.selected.size);
        if (slotsLeft === 0) {
          toast("已选中满 20 张图，请先取消或移除部分图片");
          return;
        }
        const targetCount = Math.min(n, slotsLeft);
        autoCapturing = true;
        autoCaptureCancel = false;
        videoEl.pause();
        captureBtn.disabled = true;
        countSel.disabled = true;
        let okCount = 0;
        const startT = Math.min(dur * 0.06, 1.5);
        const endT = Math.max(startT + 0.1, dur - Math.min(dur * 0.06, 1.5));
        const span = Math.max(0.1, endT - startT);
        try {
          for (let i = 0; i < targetCount; i++) {
            if (autoCaptureCancel || !videoEl.isConnected) break;
            autoBtn.textContent = `抽帧 ${i + 1}/${targetCount} · 停止`;
            const t = targetCount === 1 ? startT : startT + (span * i) / (targetCount - 1);
            await seekVideoTo(videoEl, t);
            syncTimePill();
            await captureFrameFromVideo(videoEl, fmtVideoTime(t));
            okCount++;
          }
          if (okCount > 0) {
            d.count = Math.min(20, Math.max(1, d.selected.size));
            d.userCount = d.count;
            const sel = pageCount.querySelector("select");
            if (sel) sel.value = String(d.count);
            toast(`✨ 已自动抽取 ${okCount} 张关键帧并勾选，可直接点「读图并生成方案」`);
          }
        } catch (err) {
          toast(err?.message || "自动抽帧中断，已保留已截取的帧");
        } finally {
          autoCapturing = false;
          autoCaptureCancel = false;
          captureBtn.disabled = false;
          countSel.disabled = false;
          autoBtn.textContent = "✨ 自动抽帧";
        }
      },
    }, "✨ 自动抽帧");

    const stage = el("div", { class: "rm-video-stage" }, videoEl, shutterFlash);
    const bar = el("div", { class: "rm-video-bar" },
      el("div", { class: "rm-video-bar-group" }, timePill, stepBackBtn, stepFwdBtn),
      el("div", { class: "rm-video-bar-group" },
        captureBtn,
        el("span", { class: "rm-video-sep", "aria-hidden": "true" }),
        countSel,
        autoBtn
      )
    );
    videoHost.append(el("section", { class: "rm-video-card" }, head, stage, bar));
  }

  async function add(files){
    if(left.disabled)return;
    const empty=!d.images.length;
    let addedImg = false;
    for(const f of files){
      if (f.type.startsWith("video/")) {
        loadLocalVideoFile(f);
        continue;
      }
      if(!f.type.startsWith("image/"))continue;
      try{
        const path=await importTempReferenceFile(f);
        if(!d.images.includes(path))d.images.push(path);
        if(d.selected.size<20)d.selected.add(path);
        addedImg = true;
      }catch(e){toast(e.message);}
    }
    if (addedImg) {
      if(empty){d.count=Math.max(1,d.selected.size);d.userCount=d.count;pageCount.querySelector("select").value=String(d.count);}
      invalidate();renderImages();
    }
  }
  const input=el("input",{type:"file",hidden:true,multiple:true,accept:"image/*,video/*",onChange:()=>{add([...input.files]);input.value="";}});
  const videoInput=el("input",{type:"file",hidden:true,accept:"video/*",onChange:()=>{
    const f = videoInput.files?.[0];
    if (f) loadLocalVideoFile(f);
    videoInput.value="";
  }});
  const unbind=bindPageImagePaste(page,add);
  root._onUnmount=()=>{ disposeMountedWorkbenches(); unbind(); revokeOwnedBlobUrl(); autoCaptureCancel = true; };
  page.ondragover=e=>e.preventDefault();
  page.ondrop=e=>{e.preventDefault();add([...e.dataTransfer.files]);};
  const pageCount=choice(d,"count","生成页数",Array.from({length:20},(_,i)=>[i+1,(i+1)+" 页"]),()=>{
    if (d.fidelityMode !== "exact") d.userCount = d.count;
    invalidate();
    syncFidelityControls();
  });
  const pageCountSel = pageCount.querySelector("select");

  // Unified 3-tier Fidelity Mode selector (replaces conflicting exact switch + similarity slider)
  const fidelitySeg = el("div", { class: "rm-fidelity-seg", role: "radiogroup", "aria-label": "选择复刻方式" });
  const fidelityDesc = el("p", { class: "rm-fidelity-desc muted" }, "");
  const exactScopeRow = el("div", { class: "rm-multi-img-bar" });
  const fastExactBtn = el("button", {
    type: "button",
    class: "btn btn-sm btn-accent-soft rm-fast-exact-btn",
    hidden: true,
    title: "跳过 AI 识图拆解与文案改写，直接将已选原图按真实比例带入生图工作台进行 1:1 像素级复刻",
    onClick: async () => {
      const sel = d.images.filter((p) => d.selected.has(p));
      if (!sel.length) return toast("请先选择要复刻的原图");
      const paths = d.exactScope === "first" && sel.length > 1 ? [sel[0]] : sel;
      fastExactBtn.disabled = true;
      const prevLabel = fastExactBtn.textContent;
      fastExactBtn.textContent = "正在读取原图规格…";
      try {
        if (getAutoSaveViralPref()) {
          await saveCurrentToViral({ silent: true });
        }
        const customReq = String(d.request || "").trim();
        const ratios = await Promise.all(paths.map((p) => probeLocalImageRatio(p)));
        const pages = paths.map((p, idx) => ({
          title: paths.length > 1 ? `第 ${idx + 1} 页` : (String(d.title || "").trim() || "精确复刻"),
          subject: customReq
            ? `严格以所附原图为 1:1 像素级基准完整还原整体构图比例、主体造型姿态、色彩光影、线条笔触与文字排版布局；在此基础上仅应用以下定向调整：${customReq}`
            : "严格以所附原图为 1:1 像素级基准，完整还原原图的画幅构图比例、镜头视角、主体造型姿态与神情服饰、背景环境与道具、精确色彩搭配与明暗光影、线条笔触肌理以及画面原有文字与排版布局，保持与原图几乎完全一致。",
          copy: "",
          sourceImage: p,
          sourceImages: [p],
          sourceImageIndices: [idx + 1],
          refMode: "pixel_lock",
          ratio: ratios[idx] || "3:4",
          characterGuide: "",
        }));
        const rawTitle = String(d.title || "").trim();
        const rawText = String(d.text || "").trim();
        ctx.go("create", {
          preparedRemix: {
            fidelityMode: "exact",
            refMode: "pixel_lock",
            exact: true,
            sourceImages: [...paths],
            hasCopy: Boolean(rawTitle && rawText),
            pages,
            style: "严格继承参考原图的绘画媒介、线条粗细、上色笔触、色彩光影与整体版式质感",
            styleName: "",
            title: rawTitle || "1:1 精确复刻",
            content: rawText,
            tags: [],
            characters: [],
            observations: [],
            visionMeta: null,
            savedStyle: null,
          },
        });
      } finally {
        fastExactBtn.disabled = false;
        fastExactBtn.textContent = prevLabel;
      }
    },
  }, "⚡ 跳过拆解直接 1:1 复刻 →");

  const fidelityCard = el("div", { class: "rm-fidelity-box" },
    el("div", { class: "rm-fidelity-top" },
      el("span", { class: "rm-section-kicker" }, "复刻方式"),
      fastExactBtn
    ),
    fidelitySeg,
    fidelityDesc,
    exactScopeRow
  );

  // Conditional Multi-Image -> Fewer Pages selector
  const multiImageRow = el("div", { class: "rm-multi-img-bar", hidden: true });
  const pageCountWrap = el("div", { class: "rm-count-wrap" }, pageCount);

  const link=el("input",{class:"input",placeholder:"粘贴小红书分享链接","aria-label":"小红书链接"});
  const requestField = edit(d, "request", "想画什么新主题 / 改写要求", 2, () => {
    invalidate();
    syncTopicHint();
  });
  const requestLabelEl = requestField.querySelector("span");
  const requestInput = requestField.querySelector("textarea");
  const topicHint = el("div", { class: "rm-topic-hint", hidden: true });

  const syncTopicHint = () => {
    const isNote = (d.intent || "note") === "note";
    const emptyReq = !String(d.request || "").trim();
    if (isNote && d.fidelityMode === "style_ref" && emptyReq) {
      topicHint.hidden = false;
      topicHint.textContent = "💡 当前留空：AI 将严格沿用原图题材与主角做同款变体，不会擅自跑题";
    } else if (isNote && d.fidelityMode === "inspire" && emptyReq) {
      topicHint.hidden = false;
      topicHint.textContent = "💡 自由发挥模式不传原图，建议填一句你想画的新主题以获得更佳效果";
    } else {
      topicHint.hidden = true;
    }
  };

  // Intent selector (4 primary cards + lightweight custom toggle)
  const intentBar = el("div", { class: "rm-intent-grid", role: "radiogroup", "aria-label": "选择复刻目标" });
  const customToggleBtn = el("button", {
    type: "button",
    class: "rm-custom-toggle-btn",
    onClick: () => {
      d.intent = d.intent === "custom" ? "note" : "custom";
      invalidate();
      syncIntentUI();
      renderPlan();
      pulseAnchor(null, "ink");
    },
  }, "✨ 自定义组合维度…");
  const customDimBar = el("div", { class: "rm-dim-wrap" });

  const stylePreserveField = choice(d, "stylePreserve", "画风还原倾向", [
    ["faithful", "忠实还原原图画风"],
    ["tuned", "保留基因并按要求微调"],
  ], invalidate);
  const layoutCatField = choice(d, "layoutCategory", "目标图型类别", [
    ["auto", "自动判断最适合类型"],
    ["SC", "SC · 社媒封面 / 单图"],
    ["IG", "IG · 信息图 / 对比 / 清单"],
    ["SB", "SB · 漫画 / 多格分镜"],
  ], invalidate);
  const assetScopeField = choice(d, "assetScope", "提取资产范围", [
    ["auto", "自动识别全部可用资产"],
    ["character", "仅提取人物 / IP 角色"],
    ["all", "角色 + 道具 + 场景全提取"],
  ], invalidate);

  const charConsistencyField = choice(d, "characters", "角色一致性（识图后也可调整）", [
    ["auto", "自动判断（推荐）"],
    ["fixed", "强制固定主角"],
    ["off", "不固定角色"],
  ], invalidate);

  const advancedSummary = el("summary", null, "更多设置（角色策略 / 原笔记文字参考）");
  const noteMetaFold = el("details", { class: "rm-meta-fold", open: Boolean(d.title || d.text) },
    advancedSummary,
    el("div", { class: "col", style: { gap: "10px", paddingTop: "8px" } },
      charConsistencyField,
      el("div", { class: "rm-line" }, link, button("打开笔记 ↗", () => {
        const url = link.value.match(/https:\/\/(?:[\w-]+\.)*(?:xiaohongshu\.com|xhslink\.(?:com|cn))\/[^\s，。！）<>"'【】]+/i)?.[0];
        if (!url) return toast("请粘贴小红书笔记链接");
        openURL(url); toast("打开后点击笔记页的「灵感复刻」");
      })),
      edit(d, "title", "原笔记标题", 1, invalidate),
      edit(d, "text", "原笔记描述", 3, invalidate)
    )
  );

  const customCountWrap = el("div", { class: "rm-custom-count-wrap" });
  const visionBadge = el("span", { class: "rm-vision-pill" });
  const bottomNote = el("small", { class: "muted" }, "此步骤仅读图分析与核验，不会扣费生图。");

  syncVisionBadge = () => {
    const st = picker.getVisionStatus ? picker.getVisionStatus() : { supported: true, label: "✓ 支持看图", kind: "ok" };
    visionBadge.className = "rm-vision-pill is-" + (st.kind || "ok");
    visionBadge.textContent = st.label || "✓ 支持看图";
  };
  syncVisionBadge();

  syncFidelityControls = () => {
    const isNote = (d.intent || "note") === "note";
    const selCount = d.images.filter((p) => d.selected.has(p)).length;
    const fm = d.fidelityMode || "style_ref";
    const fMeta = getFidelityMeta(fm);

    clear(fidelitySeg);
    FIDELITY_MODES.forEach((m) => {
      const on = m.id === fm;
      fidelitySeg.append(
        el("button", {
          type: "button",
          role: "radio",
          "aria-checked": String(on),
          class: "rm-fidelity-btn" + (on ? " is-active" : ""),
          onClick: () => {
            if (d.fidelityMode === m.id) return;
            d.fidelityMode = m.id;
            invalidate();
            syncFidelityControls();
            renderPlan();
            pulseAnchor(null, m.id === "exact" ? "seal" : "ink");
          },
        },
          el("span", { class: "rm-fidelity-btn-title" }, `${m.icon} ${m.label}`),
          el("span", { class: "rm-fidelity-btn-sub" }, m.sub)
        )
      );
    });

    fidelityDesc.textContent = fMeta.desc;
    fastExactBtn.hidden = !(isNote && fm === "exact" && selCount > 0);

    // Exact scope chooser when exact mode & multiple images selected
    clear(exactScopeRow);
    if (isNote && fm === "exact" && selCount > 1) {
      exactScopeRow.hidden = false;
      exactScopeRow.append(
        el("span", { class: "rm-multi-img-label" }, `已选 ${selCount} 张图：`),
        el("div", { class: "rm-seg-pills" },
          el("button", {
            type: "button",
            class: "rm-seg-pill" + (d.exactScope !== "first" ? " is-active" : ""),
            onClick: () => { d.exactScope = "all"; d.count = selCount; invalidate(); syncFidelityControls(); },
          }, `逐张 1:1（${selCount} 页）`),
          el("button", {
            type: "button",
            class: "rm-seg-pill" + (d.exactScope === "first" ? " is-active" : ""),
            onClick: () => { d.exactScope = "first"; d.count = 1; invalidate(); syncFidelityControls(); },
          }, "仅复刻第 1 张（1 页）")
        )
      );
    } else {
      exactScopeRow.hidden = true;
    }

    if (isNote && fm === "exact") {
      d.count = d.exactScope === "first" && selCount > 1 ? 1 : Math.max(1, Math.min(20, selCount || 1));
      pageCountWrap.hidden = true;
    } else {
      const restored = Math.max(1, Math.min(20, Number(d.userCount || d.count) || 1));
      d.count = restored;
      if (pageCountSel) {
        pageCountSel.value = String(d.count);
        pageCountSel.disabled = false;
      }
      pageCountWrap.hidden = !isNote;
    }

    // Conditional Multi-Image -> Fewer Pages selector (e.g., 2 images -> 1 page)
    const showMulti = isNote && fm !== "exact" && selCount > 1 && d.count < selCount;
    clear(multiImageRow);
    multiImageRow.hidden = !showMulti;
    if (showMulti) {
      multiImageRow.append(
        el("span", { class: "rm-multi-img-label" }, `已选 ${selCount} 张图 → 生成 ${d.count} 页，怎么用这些图？`),
        el("div", { class: "rm-seg-pills" },
          ...MULTI_IMAGE_MODES.map((mm) => {
            const on = (d.multiImageMode || "shared_ref") === mm.id;
            return el("button", {
              type: "button",
              class: "rm-seg-pill" + (on ? " is-active" : ""),
              title: mm.hint,
              onClick: () => {
                d.multiImageMode = mm.id;
                invalidate();
                syncFidelityControls();
              },
            }, mm.label);
          })
        )
      );
    }

    if (isNote) {
      if (requestLabelEl) requestLabelEl.textContent = fMeta.reqLabel;
      if (requestInput) requestInput.placeholder = fMeta.reqPlaceholder;
    }
    syncTopicHint();
  };

  const renderCustomDims = () => {
    clear(customDimBar);
    const activeSet = new Set(d.dimensions || ["style", "layout"]);
    customDimBar.append(
      el("span", { class: "rm-dim-label" }, "勾选要从原图里复刻的维度（可多选）："),
      el("div", { class: "rm-dim-chips" },
        ...CUSTOM_DIMENSIONS.map((dm) => {
          const on = activeSet.has(dm.id);
          return el("button", {
            type: "button",
            class: "rm-dim-chip" + (on ? " is-on" : ""),
            "aria-pressed": String(on),
            onClick: () => {
              if (activeSet.has(dm.id)) {
                if (activeSet.size > 1) activeSet.delete(dm.id);
              } else {
                activeSet.add(dm.id);
              }
              d.dimensions = Array.from(activeSet);
              invalidate();
              syncIntentUI();
            },
          }, (on ? "✓ " : "") + dm.label);
        })
      )
    );
  };

  const syncIntentUI = () => {
    const cur = d.intent || "note";
    const meta = ALL_REMIX_INTENTS.find((x) => x.id === cur) || PRIMARY_REMIX_INTENTS[0];
    clear(intentBar);
    PRIMARY_REMIX_INTENTS.forEach((it) => {
      const on = it.id === cur;
      intentBar.append(
        el("button", {
          type: "button",
          role: "radio",
          "aria-checked": String(on),
          class: "rm-intent-card" + (on ? " is-active" : ""),
          onClick: () => {
            if (d.intent === it.id) return;
            d.intent = it.id;
            invalidate();
            syncIntentUI();
            renderPlan();
            pulseAnchor(null, "ink");
          },
        },
          el("span", { class: "rm-intent-title" }, `${it.icon} ${it.label}`),
          el("span", { class: "rm-intent-sub" }, it.short)
        )
      );
    });

    const isNote = cur === "note";
    const isStyle = cur === "style";
    const isLayout = cur === "layout";
    const isAsset = cur === "asset";
    const isCustom = cur === "custom";
    const customHasCopy = isCustom && Array.isArray(d.dimensions) && d.dimensions.includes("copy");

    customToggleBtn.classList.toggle("is-active", isCustom);
    customToggleBtn.setAttribute("aria-pressed", String(isCustom));
    customToggleBtn.textContent = isCustom ? "✓ 正在使用：自定义组合维度（点击切回）" : "✨ 自定义组合维度…";

    customDimBar.hidden = !isCustom;
    if (isCustom) renderCustomDims();

    fidelityCard.hidden = !isNote;
    pageCountWrap.hidden = !isNote;
    charConsistencyField.hidden = !isNote;
    advancedSummary.textContent = isNote ? "更多设置（角色策略 / 原笔记文字参考）" : "原笔记链接与文字参考（可选）";

    stylePreserveField.hidden = !isStyle;
    layoutCatField.hidden = !isLayout;
    assetScopeField.hidden = !isAsset;

    clear(customCountWrap);
    customCountWrap.hidden = !customHasCopy;
    if (customHasCopy) {
      customCountWrap.append(
        choice(d, "count", "生成图文页数", Array.from({ length: 20 }, (_, i) => [i + 1, (i + 1) + " 页"]), () => {
          d.userCount = d.count;
          invalidate();
        })
      );
    }

    if (!isNote) {
      if (requestLabelEl) requestLabelEl.textContent = "补充要求（可选）";
      if (requestInput) requestInput.placeholder = meta.placeholder;
    }
    syncAnalyzeButton();
    syncFidelityControls();
  };

  const visionBar = el("div", { class: "rm-vision-bar" },
    el("div", { class: "rm-vision-bar-left" },
      el("span", { class: "rm-vision-label" }, "识图引擎"),
      picker.el
    ),
    visionBadge
  );

  left.append(
    el("div",{class:"rm-line rm-media-head",style:{justifyContent:"space-between",gap:"8px"}},
      el("div",{class:"row",style:{gap:"8px",alignItems:"baseline"}},
        el("h2",null,"原始素材"),
        counter
      ),
      el("div",{class:"row",style:{gap:"6px",alignItems:"center"}},
        input,
        videoInput,
        el("button",{type:"button",class:"btn btn-sm",onClick:()=>input.click()},"＋ 添加图片"),
        el("button",{type:"button",class:"btn btn-sm",title:"导入本地视频进行手动或自动等距截帧",onClick:()=>videoInput.click()},"🎬 视频截帧")
      )
    ),
    videoHost,
    grid,
    el("small",{class:"muted"},d.blocked||d.total>d.images.length||d.truncated?"图片不全时可手动翻看笔记后重新导入，或在此粘贴截图。":"点击勾选要分析的参考图，最多 20 张（支持拖入图片、粘贴截图或视频截帧）。"),
    el("div", { class: "rm-intent-section" },
      el("span", { class: "rm-section-kicker" }, "你想从这些参考图里复刻什么？"),
      intentBar,
      customToggleBtn,
      customDimBar
    ),
    fidelityCard,
    pageCountWrap,
    multiImageRow,
    requestField,
    topicHint,
    stylePreserveField,
    layoutCatField,
    assetScopeField,
    customCountWrap,
    noteMetaFold,
    visionBar,
    analyze,
    bottomNote,
    status);
  syncIntentUI();
  saveViralBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    title: `将当前原图、标题/正文描述、社媒互动数据及读图拆解持久保存到本地「爆款」库（${SAVE_SHORTCUT_HINT}）`,
    onClick: () => saveCurrentToViral(),
  }, d.savedViralId ? "✓ 已收藏到爆款库" : "🔥 收藏到爆款库");

  registerSaveShortcut({
    id: "remix-viral",
    element: page,
    priority: 10,
    when: () => !document.querySelector("dialog[open]"),
    onSave: () => saveCurrentToViral({ silent: false }),
  });

  const autoSaveViralChk = el("input", {
    type: "checkbox",
    checked: getAutoSaveViralPref(),
    onChange: (e) => {
      setAutoSaveViralPref(Boolean(e.target.checked));
      pulseAnchor(null, e.target.checked ? "ink" : "muted");
    },
  });

  const mInfo = d.metrics && typeof d.metrics === "object" ? d.metrics : {};
  const metricBadges = [];
  if (d.authorName) metricBadges.push(el("span", { class: "vr-metric-chip" }, `@${d.authorName}`));
  if (mInfo.likes) metricBadges.push(el("span", { class: "vr-metric-chip" }, `♥ ${fmtRemixMetric(mInfo.likes)}`));
  if (mInfo.collects) metricBadges.push(el("span", { class: "vr-metric-chip" }, `★ ${fmtRemixMetric(mInfo.collects)}`));
  if (mInfo.comments) metricBadges.push(el("span", { class: "vr-metric-chip" }, `💬 ${fmtRemixMetric(mInfo.comments)}`));
  if (d.sourceUrl) {
    metricBadges.push(el("button", { type: "button", class: "btn-link", style: { fontSize: "12px" }, onClick: () => openURL(d.sourceUrl) }, "原笔记 ↗"));
  }
  const socialBar = metricBadges.length
    ? el("div", { class: "row rm-viral-meta-bar", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } },
        el("span", { class: "muted", style: { fontSize: "12px" } }, "已带入社媒数据："),
        ...metricBadges)
    : null;

  page.append(
    el("div", { class: "rm-line", style: { justifyContent: "space-between", flexWrap: "wrap", gap: "8px" } },
      el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
        button("← 返回生图", () => ctx.go("create")),
        el("h1", null, "灵感复刻"),
        button("清空并重新开始", () => { disposeMountedWorkbenches(); ctx.go("remix", { note: {} }); })
      ),
      el("div", { class: "row", style: { gap: "10px", alignItems: "center", flexWrap: "wrap" } },
        el("label", { class: "row muted", style: { gap: "5px", fontSize: "12.5px", cursor: "pointer" } }, autoSaveViralChk, "复刻时顺便收藏"),
        saveViralBtn,
        el("button", { type: "button", class: "btn btn-sm", onClick: () => ctx.go("viral") }, "查看爆款库 →")
      )
    ),
    ...(socialBar ? [socialBar] : []),
    el("div", { class: "rm-columns" }, left, right)
  );
  renderVideoWorkbench();
  renderImages();renderPlan();
}
