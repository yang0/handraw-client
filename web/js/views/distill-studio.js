// 独立「⚗️ 蒸馏工坊」：零门槛 3 步渐进式养成（喂养塑魂 → 试炼 PK 场 → 一键上岗）+ 风格底牌抽屉 + 双栏挑样阅读器 (#892, #895, #897, #900, #909)
import { api, clear, closeModal, confirmModal, copyText, el, getCachedApi, inkFeedback, showModal, toast } from "../api.js";
import { createTextModelPicker } from "../skills-ui.js";
import {
  openSampleCurationWorkbench,
  POS_REASON_TAGS as ED_POS_TAGS,
  NEG_REASON_TAGS as ED_NEG_TAGS,
  WRITER_POS_REASON_TAGS as WRITER_POS_TAGS,
  WRITER_NEG_REASON_TAGS as WRITER_NEG_TAGS,
  fetchSamplePoolForPersona,
  loadFullSampleItemContent,
  fetchUrlArticlePreview,
  extractSampleVideoTranscript,
  screenSampleCandidatesForPersona,
  commitStagedSamplesForPersona,
} from "./topic-editor-samples.js";
import {
  renderPersonaSealAvatar,
  renderPersonaDNACard,
  renderTemplateShowcaseGrid,
  playDistillAlchemyOverlay,
  bindInlineCritiqueSelection,
  renderRuleDiffToastCard,
  renderVisualSamplePicker,
} from "./distill-visuals.js";

const DS_MODEL_KEY = "handraw.distillStudio.modelRef.v1";

const STAGES = [
  { id: "shape", num: "1", label: "喂养塑魂", desc: "定人设 · 喂样稿" },
  { id: "arena", num: "2", label: "试炼 PK 场", desc: "出考题 · 划词调教" },
  { id: "deploy", num: "3", label: "一键上岗", desc: "挂文章 · 审爆款" },
];

const PLATFORM_LABELS = {
  xiaohongshu: "小红书",
  wechat_article: "公众号长文",
  x: "X / 推特",
  douyin: "抖音 / 短视频",
  video_script: "短视频口播",
  general: "通用写作",
};

const GOAL_LABELS = {
  followers: "涨精准粉 · 立人设",
  traffic: "拉爆流量 · 引讨论",
  authority: "专业权威 · 树信任",
  conversion: "商业转化 · 卖产品",
};

const DEFAULT_WRITER_BENCHMARKS = [
  "为什么功能越全的 AI 工具，普通人反而越容易放弃",
  "一个人做内容半年没起色，最该先砍掉什么",
  "大模型每隔几个月就追平一次，真正的护城河到底是什么",
];

const DEFAULT_EDITOR_BENCHMARKS = [
  "普通人做副业到底怎么从 0 起步？",
  "为什么很多 AI 教程收藏几万却没人照着做",
  "小红书图文起号到底要不要追求完美排版",
];

function mapIncomingStep(rawStep) {
  const s = String(rawStep || "").trim();
  if (s === "debug" || s === "arena") return { stage: "arena", openInspector: false };
  if (s === "publish" || s === "deploy") return { stage: "deploy", openInspector: false };
  if (s === "rules") return { stage: "shape", openInspector: true };
  return { stage: "shape", openInspector: false };
}

function lightStatusClass(status) {
  if (status === "green") return "is-green";
  if (status === "red") return "is-red";
  return "is-yellow";
}

function lightDot(status) {
  if (status === "green") return "🟢";
  if (status === "red") return "🔴";
  return "🟡";
}

function loadPref(k, fallback = "") {
  try { return localStorage.getItem(k) || fallback; } catch { return fallback; }
}

function savePref(k, v) {
  try {
    if (v) localStorage.setItem(k, String(v));
    else localStorage.removeItem(k);
  } catch {}
}

function extractDiagnosisFixTips(runResult, isEd) {
  if (!runResult) return [];
  const lights = isEd ? (runResult.primaryPick?.lights || {}) : (runResult.lights || {});
  const orderedKeys = isEd
    ? ["visualizable", "hook3s", "saveWorthy", "infoGap"]
    : ["voiceMatch", "noAISlop", "rhythmFit", "openingHook"];
  const seen = new Set();
  const tips = [];
  for (const k of orderedKeys) {
    const item = lights[k];
    if (!item || item.status === "green") continue;
    const tip = String(item.fixTip || item.reason || "").trim();
    if (!tip || seen.has(tip)) continue;
    seen.add(tip);
    tips.push(tip);
  }
  return tips;
}

function computePersonaReadiness(p, isEd, samplesCount) {
  const fbCnt = Number(p?.feedbackSinceCompile || 0);
  if (fbCnt > 0) {
    return {
      cls: "is-has-feedback",
      text: `💡 有 ${fbCnt} 条实战新反馈待吸收`,
      canQuickAbsorb: true,
    };
  }
  const hasCoreTrait = Boolean(
    String(isEd ? (p?.tasteProfile || "") : (p?.voiceSummary || "")).trim() ||
    (Array.isArray(p?.patterns) && p.patterns.length > 0) ||
    (Array.isArray(p?.skeletons) && p.skeletons.length > 0) ||
    (Array.isArray(p?.customRules) && p.customRules.length > 0)
  );
  const totalSamples = Math.max(
    Number(samplesCount || 0),
    Number(p?.positiveCount || 0) + Number(p?.negativeCount || 0)
  );
  if (hasCoreTrait || totalSamples > 0) {
    return {
      cls: "is-ready",
      text: "🟢 风格已就绪 · 可试炼或上岗",
      canQuickAbsorb: false,
    };
  }
  return {
    cls: "is-needs-feed",
    text: "🟡 建议喂 1~3 篇样稿或一句话定调",
    canQuickAbsorb: false,
  };
}

export async function renderDistillStudio(root, ctx, params = {}) {
  clear(root);

  const initRoute = mapIncomingStep(params.step);
  const hasExplicitRole = params.role === "editor" || params.role === "writer";

  const st = {
    role: params.role === "writer" ? "writer" : "editor", // editor | writer
    stage: initRoute.stage, // shape | arena | deploy
    editors: [],
    editorTemplates: [],
    writers: [],
    writerTemplates: [],
    selectedEditorId: params.role !== "writer" && params.id ? String(params.id) : "",
    selectedWriterId: params.role === "writer" && params.id ? String(params.id) : "",
    samples: [],
    modelsInfo: null,
    modelRef: loadPref(DS_MODEL_KEY, ""),
    busy: false,
    busyText: "",
    // Onboarding draft text so switching chips doesn't lose user typing unexpectedly
    onboardDraft: "",
    // Visual sample picker state
    pickerSource: "",
    // Arena / PK state
    debugMode: "rewrite", // editor: rewrite | generate
    debugInput: "",
    debugCompareVersion: 0, // 0 = auto previous version
    debugRunA: null, // historical version result
    debugRunB: null, // current version result
    debugRunning: false,
    debugCalibrating: false,
    abWinner: "", // "" | "A" | "B"
    savedAnchorIds: new Set(),
    lastRuleDiff: null,
    // White-box inspector drawer state
    inspectorOpen: false,
  };

  let disposed = false;
  let stageCleanups = [];
  let activeOverlays = new Set();
  const sampleContentCache = new Map();
  let drawerBackdropEl = null;
  let drawerEscHandler = null;

  const pageHead = el("div", { class: "page-head ds-head" });
  const layout = el("div", { class: "ds-layout" });
  const railEl = el("aside", { class: "ds-rail" });
  const stageEl = el("section", { class: "ds-stage" });
  layout.append(railEl, stageEl);
  root.append(pageHead, layout);

  function flushStageCleanups() {
    while (stageCleanups.length) {
      const fn = stageCleanups.pop();
      try { if (typeof fn === "function") fn(); } catch {}
    }
  }

  function destroyAllOverlays() {
    for (const ov of Array.from(activeOverlays)) {
      try { ov.destroy(); } catch {}
    }
    activeOverlays.clear();
  }

  function mountAlchemy(hostNode, opts = {}) {
    if (disposed || !hostNode) return null;
    let ov = null;
    try {
      ov = playDistillAlchemyOverlay(hostNode, opts);
      if (ov) activeOverlays.add(ov);
    } catch {}
    return {
      setMessage(msg) {
        try { ov?.setMessage?.(msg); } catch {}
      },
      finish(msg) {
        try { ov?.finish?.(msg); } catch {}
      },
      destroy() {
        if (!ov) return;
        activeOverlays.delete(ov);
        try { ov.destroy(); } catch {}
        ov = null;
      },
    };
  }

  const curEditor = () => st.editors.find((x) => x.id === st.selectedEditorId) || null;
  const curWriter = () => st.writers.find((x) => x.id === st.selectedWriterId) || null;
  const curPersona = () => (st.role === "editor" ? curEditor() : curWriter());

  const getVersionSummary = (p) => {
    const cur = Number(p?.version || 1) || 1;
    const verSet = new Set([cur]);
    for (const v of (Array.isArray(p?.versions) ? p.versions : [])) {
      const vn = Number(v?.version || 0);
      if (vn > 0) verSet.add(vn);
    }
    const allVers = Array.from(verSet).sort((a, b) => b - a);
    const total = allVers.length;
    const maxVer = allVers[0] || cur;
    return {
      cur,
      total,
      maxVer,
      isOlder: total > 1 && cur < maxVer,
      shortLabel: total > 1 ? `v${cur} · 共${total}版` : `v${cur}`,
      fullLabel: total > 1 ? `共 ${total} 个版本 · 正在使用 v${cur}` : `v${cur}`,
    };
  };

  const prevAvailableVersions = (p) => {
    const curVer = Number(p?.version || 1);
    return (Array.isArray(p?.versions) ? p.versions : []).filter((v) => v && Number(v.version) !== curVer);
  };

  const resetDebugView = () => {
    st.debugRunA = null;
    st.debugRunB = null;
    st.abWinner = "";
    st.lastRuleDiff = null;
    const p = curPersona();
    const bms = st.role === "editor"
      ? (p?.benchmarkInputs?.length ? p.benchmarkInputs : DEFAULT_EDITOR_BENCHMARKS)
      : (p?.benchmarkTopics?.length ? p.benchmarkTopics : DEFAULT_WRITER_BENCHMARKS);
    st.debugInput = bms[0] || "";
    const prevs = prevAvailableVersions(p);
    st.debugCompareVersion = prevs[0]?.version || 0;
  };

  async function ensureModels({ preferCache = false } = {}) {
    if (st.modelsInfo && !preferCache) return st.modelsInfo;
    if (preferCache) {
      const cached = getCachedApi("/api/models");
      if (cached && !st.modelsInfo) st.modelsInfo = cached;
    }
    const fresh = await api("GET", "/api/models").catch(() => null);
    if (disposed) return st.modelsInfo || {};
    if (fresh) st.modelsInfo = fresh;
    else if (!st.modelsInfo) st.modelsInfo = {};
    return st.modelsInfo;
  }

  function applyListsData(edRes, wrRes, { keepSelection = true } = {}) {
    st.editors = Array.isArray(edRes?.editors) ? edRes.editors : (Array.isArray(edRes?.items) ? edRes.items : []);
    st.editorTemplates = Array.isArray(edRes?.templates) ? edRes.templates : [];
    st.writers = Array.isArray(wrRes?.items) ? wrRes.items : (Array.isArray(wrRes?.writers) ? wrRes.writers : []);
    st.writerTemplates = Array.isArray(wrRes?.templates) ? wrRes.templates : [];

    // If caller passed params.id without params.role and it matches a writer, auto-select writer role
    if (!hasExplicitRole && params.id && !st.editors.some((x) => x.id === String(params.id))) {
      if (st.writers.some((x) => x.id === String(params.id))) {
        st.role = "writer";
        st.selectedWriterId = String(params.id);
      }
    }

    if (!keepSelection || !st.editors.some((x) => x.id === st.selectedEditorId)) {
      st.selectedEditorId = st.editors[0]?.id || "";
    }
    if (!keepSelection || !st.writers.some((x) => x.id === st.selectedWriterId)) {
      st.selectedWriterId = st.writers[0]?.id || "";
    }
  }

  async function loadAllLists({ keepSelection = true } = {}) {
    const [edRes, wrRes] = await Promise.all([
      api("GET", "/api/topic-editors").catch(() => ({})),
      api("GET", "/api/writers").catch(() => ({})),
    ]);
    if (disposed) return;
    applyListsData(edRes, wrRes, { keepSelection });
    await loadCurrentDetail();
  }

  async function loadCurrentDetail() {
    const p = curPersona();
    if (!p) {
      st.samples = [];
      return;
    }
    try {
      if (st.role === "editor") {
        const dRes = await api("GET", `/api/topic-editors/${encodeURIComponent(p.id)}`);
        if (disposed) return;
        if (dRes?.editor) {
          const i = st.editors.findIndex((x) => x.id === dRes.editor.id);
          if (i >= 0) st.editors[i] = dRes.editor;
        }
        st.samples = Array.isArray(dRes?.samples) ? dRes.samples : [];
      } else {
        const res = await api("GET", `/api/writers/${encodeURIComponent(p.id)}`);
        if (disposed) return;
        if (res?.writer) {
          const i = st.writers.findIndex((x) => x.id === res.writer.id);
          if (i >= 0) st.writers[i] = res.writer;
        }
        st.samples = Array.isArray(res?.samples) ? res.samples : [];
      }
    } catch (e) {
      toast(e?.message || "加载分身详情失败");
    }
  }

  // ==================== Core Persona Mutations & Rituals ====================

  async function savePersonaPatch(patch, okMsg = "已保存并更新风格底牌") {
    const p = curPersona();
    if (!p) return null;
    try {
      const url = st.role === "editor"
        ? `/api/topic-editors/${encodeURIComponent(p.id)}`
        : `/api/writers/${encodeURIComponent(p.id)}`;
      const res = await api("PATCH", url, patch);
      const updated = st.role === "editor" ? res?.editor : res?.writer;
      if (updated) {
        const arr = st.role === "editor" ? st.editors : st.writers;
        const idx = arr.findIndex((x) => x.id === updated.id);
        if (idx >= 0) arr[idx] = updated;
        inkFeedback(okMsg, { tone: "seal" });
        renderAll();
        if (st.inspectorOpen) refreshInspectorDrawer();
        return updated;
      }
    } catch (e) {
      toast(e?.message || "保存失败");
    }
    return null;
  }

  async function runBootstrapFromAI({ rawText = "", fromVault = false, hostEl = null, closeOpenModal = false } = {}) {
    const isEd = st.role === "editor";
    const clean = String(rawText || "").trim();
    if (!fromVault && !clean) {
      toast("请先写一句话描述或贴一段喜欢的代表作，也可以直接点右侧「通读本地素材库一键生成」");
      return false;
    }
    if (st.busy) return false;
    st.busy = true;
    const ov = mountAlchemy(hostEl || stageEl, {
      mode: "bootstrap",
      role: st.role,
      title: fromVault
        ? (isEd ? "正在翻阅本地爆款与文章库，捏出专属主编…" : "正在品读你的本地文章库，提炼专属文风…")
        : (isEd ? "正在按你的描述塑造专属「选题主编」…" : "正在按你的喜好塑造专属「专栏写手」…"),
      subtitle: "自动设定口味偏好、避雷护栏与 3 道试炼考题",
    });
    try {
      if (isEd) {
        const res = await api("POST", "/api/topic-editors/auto-bootstrap", {
          hint: clean,
          modelRef: st.modelRef || "",
        });
        ov?.finish("✨ 专属主编已就位！");
        if (closeOpenModal) closeModal();
        await loadAllLists({ keepSelection: false });
        if (res?.editor?.id) st.selectedEditorId = res.editor.id;
      } else {
        const looksLikeSample = !fromVault && clean.length >= 160;
        const res = await api("POST", "/api/writers/ai-bootstrap", {
          hint: looksLikeSample ? "" : clean,
          sampleText: looksLikeSample ? clean : "",
          fromVault: Boolean(fromVault),
          modelRef: st.modelRef || "",
        });
        ov?.finish("✨ 专属写手已就位！");
        if (closeOpenModal) closeModal();
        await loadAllLists({ keepSelection: false });
        if (res?.writer?.id) st.selectedWriterId = res.writer.id;
      }
      st.onboardDraft = "";
      await loadCurrentDetail();
      st.stage = "arena";
      resetDebugView();
      inkFeedback(fromVault ? "📚 已从本地素材库捏出专属分身，直接开测！" : "✨ 分身已生成，来试炼场验验成色！", { tone: "seal" });
      return true;
    } catch (e) {
      toast(e?.message || "AI 生成分身失败");
      return false;
    } finally {
      ov?.destroy();
      st.busy = false;
      st.busyText = "";
      renderAll();
    }
  }

  async function runActivateTemplate(tpl, { hostEl = null, closeOpenModal = false } = {}) {
    if (!tpl?.id || st.busy) return;
    const isEd = st.role === "editor";
    st.busy = true;
    const ov = mountAlchemy(hostEl || stageEl, {
      mode: "bootstrap",
      role: st.role,
      title: `正在请出「${tpl.name}」…`,
      subtitle: "载入精选风格底牌与试炼考题",
    });
    try {
      if (isEd) {
        const res = await api("POST", "/api/topic-editors", { templateId: tpl.id });
        ov?.finish(`✨ 已启用「${tpl.name}」`);
        if (closeOpenModal) closeModal();
        await loadAllLists({ keepSelection: false });
        if (res?.editor?.id) st.selectedEditorId = res.editor.id;
      } else {
        const res = await api("POST", "/api/writers", { templateId: tpl.id });
        ov?.finish(`✨ 已启用「${tpl.name}」`);
        if (closeOpenModal) closeModal();
        await loadAllLists({ keepSelection: false });
        if (res?.writer?.id) st.selectedWriterId = res.writer.id;
      }
      await loadCurrentDetail();
      st.stage = "arena";
      resetDebugView();
      inkFeedback(`🚀 已启用「${tpl.name}」，可直接出题试炼`, { tone: "seal" });
    } catch (e) {
      toast(e?.message || "启用模板失败");
    } finally {
      ov?.destroy();
      st.busy = false;
      renderAll();
    }
  }

  async function runCompile(hostNode = null) {
    const p = curPersona();
    if (!p || st.busy) return;
    st.busy = true;
    st.busyText = "正在对比喜欢样稿与避雷样稿，提炼风格基因…";
    const ov = mountAlchemy(hostNode || stageEl, {
      mode: "distill",
      role: st.role,
      title: `正在为「${p.name}」提炼风格基因…`,
      subtitle: "对比喜欢的感觉与讨厌的套路，升级专属底牌",
    });
    try {
      const url = st.role === "editor"
        ? `/api/topic-editors/${encodeURIComponent(p.id)}/compile`
        : `/api/writers/${encodeURIComponent(p.id)}/compile`;
      const res = await api("POST", url, { modelRef: st.modelRef || "" });
      const updated = st.role === "editor" ? res?.editor : res?.writer;
      if (updated) {
        const arr = st.role === "editor" ? st.editors : st.writers;
        const idx = arr.findIndex((x) => x.id === updated.id);
        if (idx >= 0) arr[idx] = updated;
      }
      const nextVer = updated?.version || ((p.version || 1) + 1);
      ov?.finish(`✨ 已升级至 v${nextVer}！`);
      st.stage = "arena";
      resetDebugView();
      toast(`✨ 风格基因提炼完成，已升级至 v${nextVer}！来试炼 PK 场看看效果`);
    } catch (e) {
      toast(e?.message || "提炼风格基因失败");
    } finally {
      ov?.destroy();
      st.busy = false;
      st.busyText = "";
      renderAll();
      if (st.inspectorOpen) refreshInspectorDrawer();
    }
  }

  async function rollbackVersion(targetVer) {
    const p = curPersona();
    if (!p || !targetVer) return;
    try {
      const url = st.role === "editor"
        ? `/api/topic-editors/${encodeURIComponent(p.id)}/rollback`
        : `/api/writers/${encodeURIComponent(p.id)}/rollback`;
      const res = await api("POST", url, { version: Number(targetVer) });
      const updated = st.role === "editor" ? res?.editor : res?.writer;
      if (updated) {
        const arr = st.role === "editor" ? st.editors : st.writers;
        const idx = arr.findIndex((x) => x.id === updated.id);
        if (idx >= 0) arr[idx] = updated;
        const vs = getVersionSummary(updated);
        st.lastRuleDiff = null;
        st.abWinner = "";
        inkFeedback(`✓ 已切换使用 v${vs.cur}（共 ${vs.total} 个版本，未产生新版本）`, { tone: "seal" });
        renderAll();
        if (st.inspectorOpen) refreshInspectorDrawer();
      }
    } catch (e) {
      toast(e?.message || "回退版本失败");
    }
  }

  async function runOneSentenceTune(p, instruction, opts = {}) {
    const fb = String(instruction || "").trim();
    if (!fb) {
      toast("请先写一句你想怎么调整");
      return false;
    }
    if (!p || st.debugCalibrating) return false;
    const isEd = st.role === "editor";
    st.debugCalibrating = true;
    const ov = mountAlchemy(opts.hostEl || stageEl, {
      mode: "tune",
      role: st.role,
      title: "AI 正在按你的批注修订风格底牌…",
      subtitle: fb.length > 44 ? `${fb.slice(0, 44)}…` : fb,
    });
    try {
      if (isEd) {
        const res = await api("POST", `/api/topic-editors/${encodeURIComponent(p.id)}/ai-tune`, {
          instruction: fb,
          modelRef: st.modelRef || "",
        });
        if (res?.editor) {
          const idx = st.editors.findIndex((x) => x.id === res.editor.id);
          if (idx >= 0) st.editors[idx] = res.editor;
        }
        st.lastRuleDiff = res?.ruleDiff || {
          prevVersion: p.version,
          nextVersion: res?.editor?.version,
          changelog: res?.changelog || fb,
        };
        st.debugCompareVersion = st.lastRuleDiff.prevVersion || p.version;
      } else {
        const res = await api("POST", `/api/writers/${encodeURIComponent(p.id)}/calibrate`, {
          feedback: fb,
          sampleText: opts.sampleText || st.debugRunB?.sampleText || "",
          modelRef: st.modelRef || "",
        });
        if (res?.writer) {
          const idx = st.writers.findIndex((x) => x.id === res.writer.id);
          if (idx >= 0) st.writers[idx] = res.writer;
        }
        st.lastRuleDiff = res?.ruleDiff || {
          prevVersion: p.version,
          nextVersion: res?.writer?.version,
          changelog: fb,
        };
        st.debugCompareVersion = st.lastRuleDiff.prevVersion || p.version;
      }
      st.abWinner = "";
      ov?.finish("✨ 底牌已更新！");
      inkFeedback("✨ 已按你的意思更新底牌，可一键同题 PK 验效", { tone: "seal" });
      return true;
    } catch (e) {
      toast(e?.message || "AI 调教失败");
      return false;
    } finally {
      ov?.destroy();
      st.debugCalibrating = false;
      renderAll();
      if (st.inspectorOpen) refreshInspectorDrawer();
    }
  }

  async function runGenerateAIBenchmarks(p, hostNode = null) {
    if (!p || st.busy) return;
    const isEd = st.role === "editor";
    st.busy = true;
    st.busyText = "AI 正在结合当前人设出 3 道针对性考题…";
    const ov = mountAlchemy(hostNode || stageEl, {
      mode: "audition",
      role: st.role,
      title: "正在量身定制 3 道试炼考题…",
      subtitle: "结合赛道定位与读者痛点生成测试题",
    });
    try {
      const url = isEd
        ? `/api/topic-editors/${encodeURIComponent(p.id)}/ai-benchmarks`
        : `/api/writers/${encodeURIComponent(p.id)}/ai-benchmarks`;
      const res = await api("POST", url, { modelRef: st.modelRef || "" });
      const updated = isEd ? res?.editor : res?.writer;
      if (updated) {
        const arr = isEd ? st.editors : st.writers;
        const idx = arr.findIndex((x) => x.id === updated.id);
        if (idx >= 0) arr[idx] = updated;
      }
      const bms = Array.isArray(res?.benchmarks) ? res.benchmarks : [];
      if (bms.length) st.debugInput = bms[0];
      ov?.finish(`✨ 已出好 ${bms.length || 3} 道新考题`);
      inkFeedback(`✨ 已生成 ${bms.length || 3} 道专属考题`, { tone: "seal" });
    } catch (e) {
      toast(e?.message || "AI 出题失败");
    } finally {
      ov?.destroy();
      st.busy = false;
      st.busyText = "";
      renderAll();
    }
  }

  async function saveAuditionAsPositiveSample(p, runResult) {
    if (!p || !runResult) return;
    const isEd = st.role === "editor";
    const key = `${p.id}:v${runResult.version || p.version}:${st.debugInput.trim().slice(0, 32)}`;
    if (st.savedAnchorIds.has(key)) {
      toast("这版试炼结果已收入喜欢样稿啦");
      return;
    }
    try {
      if (isEd) {
        const pick = runResult.primaryPick || {};
        const title = String(pick.coverTitle || st.debugInput || "试炼优选选题").trim();
        const content = [
          pick.coverTitle,
          pick.coverSubtitle,
          pick.visualScene ? `画面构想：${pick.visualScene}` : "",
          pick.hardReason ? `拍板理由：${pick.hardReason}` : "",
        ].filter(Boolean).join("\n");
        await api("POST", `/api/topic-editors/${encodeURIComponent(p.id)}/samples`, {
          isPositive: true,
          sourceType: "manual",
          title,
          content,
          reasonTags: ["极度贴合我人设"],
          userNote: "从试炼 PK 场一键锁定的满意范本",
          modelRef: st.modelRef || "",
          skipAi: true,
        });
      } else {
        const text = String(runResult.sampleText || "").trim();
        if (!text) return;
        await api("POST", `/api/writers/${encodeURIComponent(p.id)}/samples`, {
          isPositive: true,
          sourceType: "text",
          title: String(st.debugInput || text.slice(0, 24)).trim(),
          content: text,
          reasonTags: ["开篇抓人"],
          userNote: "从试炼 PK 场一键锁定的满意样段",
          modelRef: st.modelRef || "",
        });
      }
      st.savedAnchorIds.add(key);
      await loadCurrentDetail();
      renderAll();
      inkFeedback("⭐ 已收入喜欢样稿，后续升级会牢记这种感觉", { tone: "seal" });
    } catch (e) {
      toast(e?.message || "存为代表样稿失败");
    }
  }

  async function confirmDeletePersona(p) {
    if (!p) return;
    const isEd = st.role === "editor";
    const ok = await confirmModal({
      title: "删除分身",
      message: `确定永久删除「${p.name}」以及它学过的全部样稿吗？`,
      tone: "danger",
      confirmText: "确认删除",
    });
    if (!ok) return;
    try {
      const url = isEd
        ? `/api/topic-editors/${encodeURIComponent(p.id)}?removeSkill=1`
        : `/api/writers/${encodeURIComponent(p.id)}`;
      await api("DELETE", url);
      if (st.inspectorOpen) closeInspectorDrawer();
      await loadAllLists({ keepSelection: false });
      resetDebugView();
      renderAll();
      toast("已删除分身");
    } catch (e) {
      toast(e?.message || "删除失败");
    }
  }

  // ==================== White-Box Inspector Slide-Over Drawer ====================

  function closeInspectorDrawer() {
    st.inspectorOpen = false;
    if (drawerEscHandler) {
      window.removeEventListener("keydown", drawerEscHandler);
      drawerEscHandler = null;
    }
    if (drawerBackdropEl) {
      drawerBackdropEl.remove();
      drawerBackdropEl = null;
    }
  }

  function buildInspectorDrawerBody(p, hostDrawerEl) {
    const isEd = st.role === "editor";
    const aiRuleIn = el("input", {
      class: "input",
      placeholder: isEd
        ? "用大白话改底牌（如：以后每个选题必须带对比画面、绝不用鸡汤标题）…"
        : "用大白话改底牌（如：禁用「本质上」「赋能」、段首多用短句、结尾别升华）…",
      onKeydown: (e) => {
        if (e.isComposing || e.keyCode === 229) return;
        if (e.key === "Enter") {
          e.preventDefault();
          void runOneSentenceTune(p, aiRuleIn.value, { hostEl: hostDrawerEl }).then((ok) => { if (ok) aiRuleIn.value = ""; });
        }
      },
    });
    const quickRuleChips = isEd
      ? ["拒绝营销号标题党", "每条选题必须带具体画面", "加强反常识与数字对比"]
      : ["绝不说 AI 套话与官腔", "关键观点改用 15 字内短句", "每篇至少带 1 个具体数字或场景"];

    const uniqList = (arr) => Array.from(new Set((Array.isArray(arr) ? arr : []).map((s) => String(s || "").trim()).filter(Boolean)));
    const antiList = uniqList(p.antiPatterns);
    const bannedList = uniqList(p.bannedWords);
    const customList = uniqList(p.customRules);

    const primaryTa = el("textarea", { class: "textarea", rows: "3" });
    primaryTa.value = isEd ? (p.tasteProfile || "") : (p.voiceSummary || "");

    const secondaryTa = el("textarea", { class: "textarea", rows: "2" });
    secondaryTa.value = isEd ? antiList.join("\n") : (p.readerStance || "");

    const bannedIn = !isEd
      ? el("input", { class: "input", value: bannedList.join("、"), placeholder: "用顿号或逗号分隔，如：本质上、赋能、抓手" })
      : null;
    const customTa = el("textarea", { class: "textarea", rows: "3", placeholder: "每行一条必须遵守的专属习惯…" });
    customTa.value = customList.join("\n");

    const versions = Array.isArray(p.versions) ? p.versions : [];
    const pastVersions = versions.filter((v) => v && Number(v.version) !== Number(p.version || 1));

    return el("div", { class: "ds-drawer-body" },
      // Section 1: 1-sentence AI rule shaper
      el("section", { class: "ds-inspector-section" },
        el("div", { class: "ds-ai-bar col", style: { gap: "8px" } },
          el("strong", { style: { fontSize: "13px" } }, "✨ 一句话改风格底牌（AI 自动写入并升版）"),
          el("div", { class: "row", style: { gap: "8px", alignItems: "center" } },
            el("div", { style: { flex: "1" } }, aiRuleIn),
            el("button", {
              type: "button",
              class: "btn btn-sm btn-primary",
              disabled: st.debugCalibrating,
              onClick: async () => {
                const ok = await runOneSentenceTune(p, aiRuleIn.value, { hostEl: hostDrawerEl });
                if (ok) aiRuleIn.value = "";
              },
            }, st.debugCalibrating ? "⏳ 修订中…" : "✨ AI 改底牌")
          ),
          el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
            ...quickRuleChips.map((chip) => el("button", {
              type: "button",
              class: "ds-chip",
              disabled: st.debugCalibrating,
              onClick: () => void runOneSentenceTune(p, chip, { hostEl: hostDrawerEl }),
            }, `+ ${chip}`))
          )
        )
      ),

      // Section 2: Plain-Chinese white-box rule cards
      el("section", { class: "ds-inspector-section" },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", marginBottom: "8px", gap: "8px" } },
          el("strong", { style: { fontSize: "13.5px" } }, `📋 当前生效的风格底牌（v${p.version || 1}）`),
          st.samples.length > 0
            ? el("button", {
                type: "button",
                class: "btn btn-sm",
                disabled: st.busy,
                onClick: () => void runCompile(hostDrawerEl),
              }, "⚗️ 从样稿重新提炼")
            : null
        ),
        p.lastChangelog
          ? el("div", { class: "muted", style: { fontSize: "12px", marginBottom: "8px" } }, `最近变更：${p.lastChangelog}`)
          : null,
        el("div", { class: "ds-rule-preview col", style: { gap: "10px" } },
          el("div", { class: "ds-kv-item" },
            el("span", { class: "muted" }, isEd ? "核心口味与把关标准" : "核心语感与行文腔调"),
            el("div", { style: { fontSize: "13px", lineHeight: "1.6" } },
              (isEd ? p.tasteProfile : p.voiceSummary) || "（暂未提炼，喂几篇样稿或用上方一句话就能自动生成）"
            )
          ),
          !isEd && p.readerStance
            ? el("div", { class: "ds-kv-item" },
                el("span", { class: "muted" }, "与读者的对话关系"),
                el("div", { style: { fontSize: "13px" } }, p.readerStance)
              )
            : null,
          antiList.length
            ? el("div", { class: "col", style: { gap: "6px" } },
                el("span", { class: "muted", style: { fontSize: "12px", fontWeight: "600" } }, "🚫 坚决不碰的雷区"),
                el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
                  ...antiList.map((a) => el("span", { class: "ds-tag-pill is-neg" }, a))
                )
              )
            : null,
          !isEd && bannedList.length
            ? el("div", { class: "col", style: { gap: "6px" } },
                el("span", { class: "muted", style: { fontSize: "12px", fontWeight: "600" } }, "🔇 绝不许说的 AI 套话"),
                el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
                  ...bannedList.map((w) => el("span", { class: "ds-tag-pill is-warn" }, w))
                )
              )
            : null,
          customList.length
            ? el("div", { class: "col", style: { gap: "6px" } },
                el("span", { class: "muted", style: { fontSize: "12px", fontWeight: "600" } }, "📌 必须遵守的专属习惯"),
                el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
                  ...customList.map((r) => el("span", { class: "ds-tag-pill is-pos" }, r))
                )
              )
            : null,
          isEd && (p.patterns || []).length
            ? el("div", { class: "col", style: { gap: "6px" } },
                el("span", { class: "muted", style: { fontSize: "12px", fontWeight: "600" } }, `🎯 已提炼的爆款公式（${p.patterns.length}）`),
                ...p.patterns.map((pt) => el("div", { class: "ds-rule-chip-row" },
                  el("strong", null, pt.name),
                  el("span", { class: "muted", style: { fontSize: "12px" } }, pt.formula || "")
                ))
              )
            : null,
          !isEd && (p.skeletons || []).length
            ? el("div", { class: "col", style: { gap: "6px" } },
                el("span", { class: "muted", style: { fontSize: "12px", fontWeight: "600" } }, `📐 已提炼的叙事骨架（${p.skeletons.length}）`),
                ...p.skeletons.map((sk) => el("div", { class: "ds-rule-chip-row" },
                  el("strong", null, sk.name),
                  el("span", { class: "muted", style: { fontSize: "12px" } }, sk.steps || "")
                ))
              )
            : null
        ),
        el("details", { class: "ds-fold-card", style: { marginTop: "10px" } },
          el("summary", { class: "muted", style: { cursor: "pointer", fontSize: "12px" } }, "✏️ 高级：手动逐行修改底牌文字"),
          el("div", { class: "col", style: { gap: "10px", marginTop: "10px" } },
            el("label", { class: "ds-field" }, el("span", null, isEd ? "核心口味与把关标准" : "核心语感与行文腔调"), primaryTa),
            el("label", { class: "ds-field" }, el("span", null, isEd ? "坚决不碰的雷区（每行一条）" : "与读者的对话关系"), secondaryTa),
            bannedIn ? el("label", { class: "ds-field" }, el("span", null, "绝不许说的 AI 套话（顿号或逗号分隔）"), bannedIn) : null,
            el("label", { class: "ds-field" }, el("span", null, "必须遵守的专属习惯（每行一条）"), customTa),
            el("div", { class: "row", style: { justifyContent: "flex-end" } },
              el("button", {
                type: "button",
                class: "btn btn-sm btn-primary",
                onClick: () => {
                  const customRules = uniqList(customTa.value.split("\n"));
                  if (isEd) {
                    const antiPatterns = uniqList(secondaryTa.value.split("\n"));
                    void savePersonaPatch({ tasteProfile: primaryTa.value.trim(), antiPatterns, customRules });
                  } else {
                    const bannedWords = uniqList(bannedIn.value.split(/[,，、;\n]+/));
                    void savePersonaPatch({ voiceSummary: primaryTa.value.trim(), readerStance: secondaryTa.value.trim(), bannedWords, customRules });
                  }
                },
              }, "💾 保存手动修改")
            )
          )
        )
      ),

      // Section 3: Version switcher & PK (switching versions never bumps version count #905)
      (() => {
        const vs = getVersionSummary(p);
        const byVer = new Map();
        for (const v of (Array.isArray(p.versions) ? p.versions : [])) {
          const vn = Number(v?.version || 0);
          if (vn > 0 && !byVer.has(vn)) byVer.set(vn, v);
        }
        if (!byVer.has(vs.cur)) {
          byVer.set(vs.cur, { version: vs.cur, changelog: p.lastChangelog || "" });
        }
        const sortedEntries = Array.from(byVer.values()).sort((a, b) => Number(b.version) - Number(a.version));
        return el("section", { class: "ds-inspector-section" },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", marginBottom: "4px", flexWrap: "wrap" } },
            el("strong", { style: { fontSize: "13.5px" } }, `🕒 版本管理（共 ${vs.total} 个版本 · 当前使用 v${vs.cur}）`),
            vs.isOlder ? el("span", { class: "badge" }, `最新为 v${vs.maxVer}`) : null
          ),
          el("p", { class: "muted", style: { fontSize: "11.5px", margin: "0 0 8px" } },
            "切换使用历史版本不会升级或新增版本，随时可自由来回切换；仅在重新提炼基因或 AI 调教时才生成新版本。"
          ),
          el("div", { class: "ds-version-list" },
            ...sortedEntries.slice(0, 12).map((v) => {
              const isCur = Number(v.version) === vs.cur;
              const isLatest = Number(v.version) === vs.maxVer && vs.total > 1;
              return el("div", { class: "ds-version-item" + (isCur ? " is-current" : "") },
                el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
                  el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
                    el("span", { class: "badge" + (isCur ? " badge-accent" : "") }, `v${v.version}`),
                    isCur ? el("strong", { style: { fontSize: "12.5px" } }, "正在使用") : null,
                    isLatest && !isCur ? el("span", { class: "badge" }, "最新") : null
                  ),
                  isCur
                    ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, "✓ 当前生效")
                    : el("div", { class: "row", style: { gap: "6px" } },
                        el("button", {
                          type: "button",
                          class: "btn btn-sm btn-ghost",
                          onClick: () => {
                            st.debugCompareVersion = Number(v.version);
                            st.stage = "arena";
                            closeInspectorDrawer();
                            renderStage();
                            void triggerArenaABCompare(Number(v.version));
                          },
                        }, `⚔️ 与 v${vs.cur} PK`),
                        el("button", {
                          type: "button",
                          class: "btn btn-sm btn-primary",
                          onClick: () => void rollbackVersion(v.version),
                        }, `启用 v${v.version}`)
                      )
                ),
                (isCur ? (p.lastChangelog || v.changelog) : v.changelog)
                  ? el("div", { class: "muted", style: { fontSize: "12px" } }, isCur ? (p.lastChangelog || v.changelog) : v.changelog)
                  : null
              );
            }),
            vs.total <= 1
              ? el("div", { class: "muted", style: { fontSize: "12px", padding: "6px 2px" } }, "目前共有 1 个版本（v1）。每次一句话调教或提炼基因都会自动存档新版本，随时可无损切换。")
              : null
          )
        );
      })(),

      // Section 4: Raw compiled SKILL.md for power users
      el("section", { class: "ds-inspector-section" },
        el("details", { class: "ds-skill-details" },
          el("summary", { style: { cursor: "pointer", fontWeight: "600", fontSize: "12.5px" } },
            `📄 查看底层指令全文 (SKILL.md · ${p.skillId || "自动同步"})`
          ),
          el("div", { class: "row", style: { justifyContent: "flex-end", margin: "8px 0 6px" } },
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: async () => toast(await copyText(p.compiledMd || "") ? "已复制底层指令全文" : "复制失败"),
            }, "📋 复制全文")
          ),
          el("pre", { class: "ds-skill-pre mono" }, p.compiledMd || "（尚未生成底层指令）")
        )
      )
    );
  }

  function refreshInspectorDrawer() {
    const p = curPersona();
    if (!p || !drawerBackdropEl) {
      closeInspectorDrawer();
      return;
    }
    const drawerEl = drawerBackdropEl.querySelector(".ds-drawer");
    if (!drawerEl) return;
    clear(drawerEl);
    drawerEl.append(
      el("header", { class: "ds-drawer-head" },
        el("div", { class: "row", style: { gap: "10px", alignItems: "center" } },
          renderPersonaSealAvatar(p, st.role, { size: "sm", active: true }),
          el("div", { class: "col", style: { gap: "2px" } },
            el("strong", { style: { fontSize: "14.5px" } }, `🔍 ${p.name || "分身"} · 风格底牌与历史版本`),
            el("span", { class: "muted", style: { fontSize: "12px" } }, "完全透明可改、每次调教自动留档，随时回退不翻车")
          )
        ),
        el("button", {
          type: "button",
          class: "btn btn-sm btn-ghost",
          "aria-label": "关闭风格底牌抽屉",
          onClick: closeInspectorDrawer,
        }, "✕ 关闭")
      ),
      buildInspectorDrawerBody(p, drawerEl)
    );
  }

  function openInspectorDrawer() {
    const p = curPersona();
    if (!p) return;
    if (drawerBackdropEl) {
      refreshInspectorDrawer();
      return;
    }
    st.inspectorOpen = true;
    const drawerEl = el("aside", {
      class: "ds-drawer",
      role: "dialog",
      "aria-modal": "true",
      "aria-label": "风格底牌与历史版本",
      onClick: (e) => e.stopPropagation(),
    });
    drawerBackdropEl = el("div", {
      class: "ds-drawer-backdrop",
      onClick: closeInspectorDrawer,
    }, drawerEl);
    document.body.appendChild(drawerBackdropEl);
    refreshInspectorDrawer();

    drawerEscHandler = (e) => {
      if (e.isComposing || e.keyCode === 229) return;
      if (e.key === "Escape" && !document.querySelector("dialog[open]")) {
        e.preventDefault();
        closeInspectorDrawer();
      }
    };
    window.addEventListener("keydown", drawerEscHandler);
  }

  // ==================== 30-Second Onboarding & Create / Template Modal ====================

  function buildOnboardingComposerNode({ inModal = false } = {}) {
    const isEd = st.role === "editor";
    const tpls = isEd ? st.editorTemplates : st.writerTemplates;
    const hostWrap = el("div", { class: "ds-onboard-wrap" });

    const aiInput = el("textarea", {
      class: "textarea",
      rows: "3",
      placeholder: isEd
        ? "随便聊一句你想做的内容方向（例如：给职场人和一人公司看的小红书 AI 提效主编，偏爱反常识实测、一眼能画出来的对比图，拒绝打鸡血）…"
        : "用大白话形容想要的文风，或直接贴一段你最满意的代表作（例如：克制锋利的商业观察，多用短句和真实数字，像老朋友夜聊，零 AI 腔）…",
      onInput: (e) => { st.onboardDraft = e.target.value; },
    });
    aiInput.value = st.onboardDraft || "";

    const quickExamples = isEd
      ? [
          "小红书 AI 提效主编：给职场人看，重前后对比画面与收藏清单",
          "公众号深度拆解主编：独立开发与一人公司方向，反常识、重真实案例",
          "X / 推特热点评论主编：犀利克制，3 秒钩子直击行业痛点",
        ]
      : [
          "克制锋利专栏主笔：短句定调、重底层逻辑、绝不端着说教",
          "朋友夜聊口语风格：像面对面吐槽分享，真实有呼吸感、零书面套话",
          "高密度干货拆解写手：先给结论再给步骤与数字，禁止结尾强行升华",
        ];

    const nameIn = el("input", {
      class: "input",
      placeholder: isEd ? "如：小红书 AI 效率把关主编" : "如：克制锋利商业专栏主笔",
    });
    const platSel = el("select", { class: "select" },
      ...(isEd
        ? [["xiaohongshu", "小红书"], ["wechat_article", "公众号"], ["x", "X / 推特"], ["douyin", "抖音 / 短视频"]]
        : [["wechat_article", "公众号长文"], ["xiaohongshu", "小红书图文"], ["x", "X / 推特"], ["video_script", "短视频口播"], ["general", "通用写作"]]
      ).map(([v, l]) => el("option", { value: v }, l))
    );
    const nicheIn = el("input", {
      class: "input",
      placeholder: isEd ? "主攻内容方向（选填）" : "一句话风格简介（选填）",
    });

    const heroCard = el("div", { class: "ds-onboard-hero" },
      el("span", { class: "ds-onboard-badge" }, "✨ 30 秒零门槛养成"),
      el("h3", { class: "ds-onboard-title" },
        isEd ? "捏一位懂你爆款网感的专属「选题主编」" : "养一位完全像你本人文风的专属「专栏写手」"
      ),
      el("p", { class: "ds-onboard-sub" },
        isEd
          ? "不用填复杂配置表：说一句话、挑个官方精选模板，或者让 AI 直接翻看你的本地素材库，30 秒就能进试炼场审题拍板。"
          : "不用懂提示词规则：贴一段你最喜欢的代表作或聊一句理想语感，AI 自动帮你提炼句长呼吸感与防 AI 味底牌。"
      ),
      el("div", { class: "ds-onboard-composer" },
        aiInput,
        el("div", { class: "ds-onboard-chips" },
          el("span", { class: "muted", style: { fontSize: "12px" } }, "灵感点选："),
          ...quickExamples.map((ex) => el("button", {
            type: "button",
            class: "ds-chip",
            onClick: () => {
              st.onboardDraft = ex;
              aiInput.value = ex;
              aiInput.focus();
            },
          }, ex.length > 26 ? `${ex.slice(0, 26)}…` : ex))
        ),
        el("div", { class: "ds-onboard-actions" },
          el("button", {
            type: "button",
            class: "btn btn-primary",
            disabled: st.busy,
            onClick: () => void runBootstrapFromAI({
              rawText: aiInput.value,
              fromVault: false,
              hostEl: hostWrap,
              closeOpenModal: inModal,
            }),
          }, "✨ AI 一句话生成分身"),
          el("button", {
            type: "button",
            class: "btn btn-accent-soft",
            disabled: st.busy,
            onClick: () => void runBootstrapFromAI({
              rawText: aiInput.value,
              fromVault: true,
              hostEl: hostWrap,
              closeOpenModal: inModal,
            }),
          }, isEd ? "📚 翻阅本地爆款/文章一键生成" : "📚 翻阅本地文章库一键生成")
        ),
        el("details", { class: "ds-fold-card" },
          el("summary", { class: "muted", style: { cursor: "pointer", fontSize: "12px" } }, "⚙️ 我想自己起名字空白创建（不用 AI 初始化）"),
          el("div", { class: "col", style: { gap: "10px", marginTop: "10px" } },
            el("div", { class: "ds-form-grid" },
              el("label", { class: "ds-field" }, el("span", null, "分身名字"), nameIn),
              el("label", { class: "ds-field" }, el("span", null, "主要发布平台"), platSel),
              el("label", { class: "ds-field" }, el("span", null, isEd ? "主攻方向" : "一句话简介"), nicheIn)
            ),
            el("div", { class: "row", style: { justifyContent: "flex-end" } },
              el("button", {
                type: "button",
                class: "btn btn-sm",
                onClick: async (ev) => {
                  const name = nameIn.value.trim();
                  if (!name) {
                    toast("请先给分身起个名字");
                    nameIn.focus();
                    return;
                  }
                  const btn = ev.currentTarget;
                  btn.disabled = true;
                  try {
                    if (isEd) {
                      const res = await api("POST", "/api/topic-editors", {
                        name,
                        platform: platSel.value,
                        niche: nicheIn.value.trim(),
                      });
                      if (inModal) closeModal();
                      await loadAllLists({ keepSelection: false });
                      if (res?.editor?.id) st.selectedEditorId = res.editor.id;
                    } else {
                      const res = await api("POST", "/api/writers", {
                        name,
                        platform: platSel.value,
                        bio: nicheIn.value.trim(),
                      });
                      if (inModal) closeModal();
                      await loadAllLists({ keepSelection: false });
                      if (res?.writer?.id) st.selectedWriterId = res.writer.id;
                    }
                    await loadCurrentDetail();
                    st.stage = "shape";
                    resetDebugView();
                    renderAll();
                    inkFeedback("已创建空白分身，先喂几篇喜欢的样稿吧", { tone: "seal" });
                  } catch (e) {
                    toast(e?.message || "创建失败");
                  } finally {
                    btn.disabled = false;
                  }
                },
              }, "创建空白分身")
            )
          )
        )
      )
    );

    const showcaseEl = renderTemplateShowcaseGrid(tpls, st.role, {
      busy: st.busy,
      onSelectTemplate: (tpl) => runActivateTemplate(tpl, {
        hostEl: hostWrap,
        closeOpenModal: inModal,
      }),
    });

    hostWrap.append(heroCard, showcaseEl);
    return { node: hostWrap, focusInput: () => aiInput.focus() };
  }

  function openCreateOrTemplateModal({ templatesOnly = false } = {}) {
    const isEd = st.role === "editor";
    if (templatesOnly) {
      const tpls = isEd ? st.editorTemplates : st.writerTemplates;
      const modalWrap = el("div", { class: "col", style: { gap: "12px" } });
      const grid = renderTemplateShowcaseGrid(tpls, st.role, {
        busy: st.busy,
        onAutoDistillVault: () => runBootstrapFromAI({
          rawText: "",
          fromVault: true,
          hostEl: modalWrap,
          closeOpenModal: true,
        }),
        onSelectTemplate: (tpl) => runActivateTemplate(tpl, {
          hostEl: modalWrap,
          closeOpenModal: true,
        }),
      });
      modalWrap.append(grid);
      showModal(
        isEd ? "✨ 挑一位官方精选「选题主编」直接开练" : "✨ 挑一位官方精选「专栏写手」直接开练",
        modalWrap,
        [el("button", { type: "button", class: "btn", onClick: closeModal }, "关闭")],
        { className: "modal-lg" }
      );
      return;
    }

    const built = buildOnboardingComposerNode({ inModal: true });
    showModal(
      isEd ? "✨ 新建专属「选题主编」" : "✨ 新建专属「专栏写手」",
      built.node,
      [el("button", { type: "button", class: "btn", onClick: closeModal }, "关闭")],
      { className: "modal-lg" }
    );
    setTimeout(() => built.focusInput(), 40);
  }

  // ==================== Header & Left Persona Rail ====================

  function renderHeader() {
    clear(pageHead);
    const picker = createTextModelPicker(
      st.modelsInfo || {},
      st.modelRef || st.modelsInfo?.defaultTextModel || "site:auto",
      "text",
      (v) => {
        st.modelRef = v;
        savePref(DS_MODEL_KEY, v);
      },
      { ariaLabel: "养成与试炼模型", className: "hm-trigger-sm" }
    );

    pageHead.append(
      el("div", { class: "row", style: { gap: "12px", alignItems: "center", flexWrap: "wrap" } },
        params?.returnToArticle
          ? el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => ctx?.go?.("article"),
            }, "← 返回文章工作台")
          : null,
        el("h2", { class: "ds-head-title", style: { margin: 0 } }, "⚗️ 蒸馏工坊"),
        el("span", { class: "ds-head-sub muted" }, "把你偏爱的爆款眼光与代表作文风，喂养成随时听命的专属「选题主编」与「专栏写手」")
      ),
      el("div", { class: "ds-head-tools row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
        el("span", { class: "muted", style: { fontSize: "12px" } }, "驱动模型"),
        picker.el,
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => void loadAllLists({ keepSelection: true }).then(() => renderAll()),
        }, "↻ 刷新")
      )
    );
  }

  function renderRail() {
    clear(railEl);
    const list = st.role === "editor" ? st.editors : st.writers;
    const activeId = st.role === "editor" ? st.selectedEditorId : st.selectedWriterId;

    railEl.append(
      el("div", { class: "ds-role-tabs", role: "tablist", "aria-label": "选择分身角色类型" },
        el("button", {
          type: "button",
          role: "tab",
          class: "ds-role-tab" + (st.role === "editor" ? " is-active" : ""),
          "aria-selected": String(st.role === "editor"),
          onClick: async () => {
            if (st.role === "editor") return;
            st.role = "editor";
            if (st.inspectorOpen) closeInspectorDrawer();
            await loadCurrentDetail();
            resetDebugView();
            renderAll();
          },
        }, "🎯 选题主编", el("span", { class: "ds-cnt" }, String(st.editors.length))),
        el("button", {
          type: "button",
          role: "tab",
          class: "ds-role-tab" + (st.role === "writer" ? " is-active" : ""),
          "aria-selected": String(st.role === "writer"),
          onClick: async () => {
            if (st.role === "writer") return;
            st.role = "writer";
            if (st.inspectorOpen) closeInspectorDrawer();
            await loadCurrentDetail();
            resetDebugView();
            renderAll();
          },
        }, "✍️ 专栏写手", el("span", { class: "ds-cnt" }, String(st.writers.length)))
      ),
      el("div", { class: "ds-rail-actions" },
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          style: { flex: "1" },
          onClick: () => {
            if (!list.length) {
              const ta = stageEl.querySelector(".ds-onboard-composer textarea");
              if (ta) {
                ta.focus();
                return;
              }
            }
            openCreateOrTemplateModal({ templatesOnly: false });
          },
        }, st.role === "editor" ? "＋ 新建主编" : "＋ 新建写手"),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => openCreateOrTemplateModal({ templatesOnly: true }),
        }, "✨ 模板")
      ),
      el("div", { class: "ds-persona-list" },
        ...(list.length
          ? list.map((p) => {
              const isAct = p.id === activeId;
              const fbCnt = Number(p.feedbackSinceCompile || 0);
              return el("button", {
                type: "button",
                class: "ds-persona-card" + (isAct ? " is-active" : ""),
                onClick: async () => {
                  if (st.role === "editor") st.selectedEditorId = p.id;
                  else st.selectedWriterId = p.id;
                  await loadCurrentDetail();
                  resetDebugView();
                  renderAll();
                  if (st.inspectorOpen) refreshInspectorDrawer();
                },
              },
                renderPersonaSealAvatar(p, st.role, { size: "sm", active: isAct }),
                el("div", { class: "ds-persona-card-body" },
                  el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px" } },
                    el("strong", { class: "ds-persona-name" }, p.name || "未命名分身"),
                    (() => {
                      const vs = getVersionSummary(p);
                      return el("span", { class: "ds-ver-pill", title: vs.fullLabel }, vs.shortLabel);
                    })()
                  ),
                  el("div", { class: "ds-persona-meta muted" },
                    `${PLATFORM_LABELS[p.platform] || p.platform || "通用"} · 👍${p.positiveCount || 0} 🚫${p.negativeCount || 0}`,
                    fbCnt > 0 ? el("span", { class: "ds-fb-dot", title: `有 ${fbCnt} 条实战新反馈待吸收` }, ` · 💡+${fbCnt}`) : null
                  )
                )
              );
            })
          : [el("div", { class: "ds-rail-empty muted" },
              st.role === "editor"
                ? "右侧可直接一句话生成，或挑一位官方精选主编开练 →"
                : "右侧可直接贴代表作生成，或挑一位官方精选写手开练 →"
            )])
      )
    );
  }

  // ==================== Stage ①: 喂养塑魂 (Shape & Feed) ====================

  function renderShapeStage(p) {
    const isEd = st.role === "editor";
    const fbCnt = Number(p.feedbackSinceCompile || 0);

    // 1) Compact Identity + AI 1-Sentence Shaper Card
    const aiTuneIn = el("input", {
      class: "input",
      placeholder: isEd
        ? "一句话让 AI 调方向（如：转向一人公司与 AI 提效，读者偏向 28-40 岁职场骨干）…"
        : "一句话让 AI 调气质（如：更偏冷峻短句、多举真实商业数据、像老同行平视交流）…",
      onKeydown: (e) => {
        if (e.isComposing || e.keyCode === 229) return;
        if (e.key === "Enter") {
          e.preventDefault();
          void runOneSentenceTune(p, aiTuneIn.value).then((ok) => { if (ok) aiTuneIn.value = ""; });
        }
      },
    });
    const quickProfileChips = isEd
      ? ["更偏反常识与强对比画面", "聚焦职场与效率实操干货", "增强专业信任感、少一点娱乐腔"]
      : ["更口语有呼吸感、少书面腔", "更犀利克制、拒绝正确废话", "面向实战同行、平视不端着"];

    const nameIn = el("input", { class: "input", value: p.name || "" });
    const platSel = el("select", { class: "select" },
      ...(isEd
        ? [["xiaohongshu", "小红书"], ["wechat_article", "公众号"], ["x", "X / 推特"], ["douyin", "抖音 / 短视频"]]
        : [["wechat_article", "公众号长文"], ["xiaohongshu", "小红书图文"], ["x", "X / 推特"], ["video_script", "短视频口播"], ["general", "通用写作"]]
      ).map(([v, l]) => el("option", { value: v, selected: p.platform === v }, l))
    );
    const nicheIn = el("input", {
      class: "input",
      value: isEd ? (p.niche || "") : (p.bio || ""),
      placeholder: isEd ? "主攻内容赛道" : "一句话风格简介",
    });
    const audIn = el("input", { class: "input", value: p.audience || "", placeholder: "写给谁看（目标读者）" });
    const goalSel = isEd
      ? el("select", { class: "select" },
          ...[["followers", "涨精准粉 · 立人设"], ["traffic", "拉爆流量 · 引讨论"], ["authority", "专业权威 · 树信任"], ["conversion", "商业转化 · 卖产品"]].map(([v, l]) =>
            el("option", { value: v, selected: (p.goal || "followers") === v }, l)
          )
        )
      : null;

    const diffBannerOnShape = renderRuleDiffToastCard(st.lastRuleDiff, st.role, {
      busy: st.debugCalibrating,
      onRetestAB: (prevVer) => {
        if (prevVer) st.debugCompareVersion = Number(prevVer);
        st.stage = "arena";
        renderStage();
        void triggerArenaABCompare(prevVer || st.debugCompareVersion);
      },
      onUndo: (prevVer) => void rollbackVersion(prevVer),
      onDismiss: () => { st.lastRuleDiff = null; renderStage(); },
    });

    const shaperCard = el("div", { class: "ds-card col", style: { gap: "12px" } },
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
        el("strong", { style: { fontSize: "14px" } }, "✨ 一句话微调人设方向（免填表）"),
        el("span", { class: "muted", style: { fontSize: "12px" } }, "用日常大白话描述喜好，AI 自动翻译成风格底牌")
      ),
      el("div", { class: "ds-summary-kv" },
        el("div", { class: "ds-kv-item" },
          el("span", { class: "muted" }, isEd ? "主攻赛道" : "风格简介"),
          el("strong", null, (isEd ? p.niche : p.bio) || "待一句话设定")
        ),
        el("div", { class: "ds-kv-item" },
          el("span", { class: "muted" }, "目标读者"),
          el("strong", null, p.audience || "待一句话设定")
        ),
        isEd
          ? el("div", { class: "ds-kv-item" },
              el("span", { class: "muted" }, "内容目标"),
              el("strong", null, GOAL_LABELS[p.goal] || "涨精准粉 · 立人设")
            )
          : null
      ),
      el("div", { class: "ds-ai-bar col", style: { gap: "8px" } },
        el("div", { class: "row", style: { gap: "8px", alignItems: "center" } },
          el("div", { style: { flex: "1" } }, aiTuneIn),
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            disabled: st.debugCalibrating,
            onClick: async () => {
              const ok = await runOneSentenceTune(p, aiTuneIn.value);
              if (ok) aiTuneIn.value = "";
            },
          }, st.debugCalibrating ? "⏳ AI 调整中…" : "✨ 让 AI 更新人设")
        ),
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
          ...quickProfileChips.map((chip) => el("button", {
            type: "button",
            class: "ds-chip",
            disabled: st.debugCalibrating,
            onClick: () => void runOneSentenceTune(p, chip),
          }, `+ ${chip}`))
        )
      ),
      diffBannerOnShape,
      el("details", { class: "ds-fold-card" },
        el("summary", { class: "muted", style: { cursor: "pointer", fontSize: "12px" } }, "✏️ 手动修改名称、平台与目标读者"),
        el("div", { class: "col", style: { gap: "10px", marginTop: "10px" } },
          el("div", { class: "ds-form-grid" },
            el("label", { class: "ds-field" }, el("span", null, "分身名字"), nameIn),
            el("label", { class: "ds-field" }, el("span", null, "主要发布平台"), platSel),
            el("label", { class: "ds-field" }, el("span", null, isEd ? "主攻赛道" : "一句话简介"), nicheIn),
            el("label", { class: "ds-field" }, el("span", null, "目标读者"), audIn),
            goalSel ? el("label", { class: "ds-field" }, el("span", null, "内容目标"), goalSel) : null
          ),
          el("div", { class: "row", style: { justifyContent: "flex-end" } },
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => void savePersonaPatch(isEd
                ? { name: nameIn.value.trim(), platform: platSel.value, niche: nicheIn.value.trim(), audience: audIn.value.trim(), goal: goalSel.value }
                : { name: nameIn.value.trim(), platform: platSel.value, bio: nicheIn.value.trim(), audience: audIn.value.trim() }
              ),
            }, "💾 保存基础信息")
          )
        )
      )
    );

    // 2) Full-Width Split-Pane Visual Sample Reader & Lightroom Culling Picker
    const feederFullWrap = el("div", { class: "ds-shape-feeder-full col", style: { gap: "12px" } });

    const openFullscreenWorkbench = ({ stagedEntries = [], currentSource = "" } = {}) => {
      openSampleCurationWorkbench({
        role: st.role,
        editor: isEd ? p : null,
        writer: !isEd ? p : null,
        persona: p,
        existingSamples: st.samples,
        initialStaged: stagedEntries,
        initialSource: currentSource || st.pickerSource || (isEd ? "all" : "article"),
        modelRef: st.modelRef || "",
        onCompleted: async (res) => {
          await loadAllLists({ keepSelection: true });
          if (res?.compiled) {
            st.stage = "arena";
            resetDebugView();
          }
          renderAll();
        },
      });
    };

    const pickerEl = renderVisualSamplePicker({
      role: st.role,
      persona: p,
      existingSamples: st.samples,
      positiveTags: isEd ? ED_POS_TAGS : WRITER_POS_TAGS,
      negativeTags: isEd ? ED_NEG_TAGS : WRITER_NEG_TAGS,
      initialSource: st.pickerSource || (isEd ? "all" : "article"),
      onFetchPool: async ({ source, query, platform, folder, accountId, onlyHot, excludeSampled } = {}) => {
        if (source) st.pickerSource = source;
        return fetchSamplePoolForPersona({
          role: st.role,
          personaId: p.id,
          existingSamples: st.samples,
          source: source || "all",
          query: query || "",
          platform: platform || "all",
          folder: folder || "all",
          accountId: accountId || "all",
          onlyHot: Boolean(onlyHot),
          excludeSampled: Boolean(excludeSampled),
          sort: isEd ? "recommended" : "newest",
          limit: source && source !== "all" ? 120 : 60,
        });
      },
      onLoadFullContent: (item) => loadFullSampleItemContent(item, sampleContentCache),
      onFetchUrlPreview: (url) => fetchUrlArticlePreview(url),
      onExtractTranscript: (item, opts) => extractSampleVideoTranscript(item, { ...(opts || {}), contentCache: sampleContentCache }),
      onAIScreen: (candidates) => screenSampleCandidatesForPersona({
        role: st.role,
        persona: p,
        candidates,
        modelRef: st.modelRef || "",
      }),
      onCommitBatch: async (entries, { autoCompile = true } = {}) => {
        const ov = mountAlchemy(feederFullWrap, {
          mode: "distill",
          role: st.role,
          title: autoCompile
            ? `正在批量投喂 ${entries.length} 篇样稿并提炼风格基因…`
            : `正在批量收录 ${entries.length} 篇样稿并拆解特征…`,
          subtitle: "对比喜欢的感觉与讨厌的套路，固化到分身底牌",
        });
        try {
          const res = await commitStagedSamplesForPersona({
            role: st.role,
            persona: p,
            entries,
            autoCompile,
            modelRef: st.modelRef || "",
            contentCache: sampleContentCache,
            onStep: (msg) => ov?.setMessage(msg),
          });
          const nextVer = res?.editor?.version || res?.writer?.version || ((p.version || 1) + (res?.compiled ? 1 : 0));
          ov?.finish(res?.compiled ? `✨ 已吸收 ${res.added} 篇样稿并升级至 v${nextVer}` : `✨ 已收录 ${res.added} 篇样稿`);
          await loadAllLists({ keepSelection: true });
          const skipHint = res?.skippedShort > 0 ? `（${res.skippedShort} 篇短内容已跳过）` : "";
          if (res?.compiled) {
            st.stage = "arena";
            resetDebugView();
            inkFeedback(`✨ 已投喂 ${res.added} 篇样稿并升级至 v${nextVer}，直接来试炼场验效！`, { tone: "seal" });
          } else {
            inkFeedback(`👍 已投喂 ${res.added} 篇样稿${skipHint}`, { tone: "seal" });
          }
          renderAll();
        } catch (err) {
          toast(err?.message || "投喂样稿失败");
          throw err;
        } finally {
          ov?.destroy();
        }
      },
      onOpenFullscreen: (ctxState) => openFullscreenWorkbench(ctxState || {}),
    });

    if (typeof pickerEl?.destroy === "function") {
      stageCleanups.push(() => pickerEl.destroy());
    }
    feederFullWrap.append(pickerEl);

    // 3) Already-Fed Sample Cards Archive
    const fedArchiveCard = el("div", { class: "ds-card col", style: { gap: "10px" } },
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", flexWrap: "wrap", gap: "8px" } },
        el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
          el("strong", { style: { fontSize: "14px" } }, "📦 已喂入分身的样稿档案"),
          el("span", { class: "badge" }, `👍 喜欢 ${p.positiveCount || 0} 篇 · 🚫 避雷 ${p.negativeCount || 0} 篇`)
        ),
        el("button", {
          type: "button",
          class: "btn btn-sm btn-accent-soft",
          onClick: () => openFullscreenWorkbench({
            stagedEntries: typeof pickerEl?.getStagedEntries === "function" ? pickerEl.getStagedEntries() : [],
            currentSource: st.pickerSource,
          }),
        }, "⤢ 打开全屏样稿挑拣台")
      )
    );

    const sampleListEl = el("div", { class: "ds-sample-list" });
    if (!st.samples.length) {
      sampleListEl.append(
        el("div", { class: "ds-empty muted" },
          "上方阅读器里点选任意文稿即可先看全文再决定「👍 喜欢」或「🚫 避雷」（支持键盘 1 / 2 / Space 快速精挑）。"
        )
      );
    } else {
      st.samples.forEach((sm) => {
        const g = sm.gene || {};
        sampleListEl.append(
          el("div", { class: "ds-sample-item" + (sm.isPositive ? " is-pos" : " is-neg") },
            el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px" } },
              el("div", { class: "row", style: { gap: "6px", alignItems: "center", minWidth: 0, flexWrap: "wrap" } },
                el("span", { class: "badge" }, sm.isPositive ? "👍 喜欢样稿" : "🚫 避雷样稿"),
                el("strong", { style: { fontSize: "13px" } }, sm.title || "未命名样稿"),
                sm.metrics?.avgSentenceLen
                  ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, `均句 ${Math.round(sm.metrics.avgSentenceLen)} 字`)
                  : null
              ),
              el("button", {
                type: "button",
                class: "btn btn-sm btn-ghost",
                onClick: async () => {
                  try {
                    const delUrl = isEd
                      ? `/api/topic-editors/${encodeURIComponent(p.id)}/samples/${encodeURIComponent(sm.id)}`
                      : `/api/writers/${encodeURIComponent(p.id)}/samples/${encodeURIComponent(sm.id)}`;
                    await api("DELETE", delUrl);
                    await loadCurrentDetail();
                    renderAll();
                  } catch (e) {
                    toast(e?.message || "移除样稿失败");
                  }
                },
              }, "移除")
            ),
            sm.driftWarning ? el("div", { class: "ds-drift-warn" }, `⚠️ 风格冲突提醒：${sm.driftWarning}`) : null,
            el("div", { class: "ds-gene-lines muted" },
              ...[
                g.hookPattern && `抓人钩子：${g.hookPattern}`,
                g.openingHook && `开篇切入：${g.openingHook}`,
                g.structureSkeleton && `行文骨架：${g.structureSkeleton}`,
                g.voiceTraits && `语感特征：${g.voiceTraits}`,
                g.visualFit && `出图画面：${g.visualFit}`,
              ].filter(Boolean).map((line) => el("div", null, line))
            ),
            sm.reasonTags?.length
              ? el("div", { class: "row", style: { gap: "5px", flexWrap: "wrap" } },
                  ...sm.reasonTags.map((t) => el("span", { class: "badge" }, t))
                )
              : null
          )
        );
      });
    }
    fedArchiveCard.append(sampleListEl);
    feederFullWrap.append(fedArchiveCard);

    // Side Column: 4-Axis DNA Radar + Distill Ritual CTA Card
    const dnaCard = renderPersonaDNACard(p, st.role, st.samples, {
      compact: true,
      onOpenInspector: () => openInspectorDrawer(),
    });

    const distillCtaCard = el("div", { class: "ds-distill-cta-card" },
      el("strong", { style: { fontSize: "14px" } }, "⚗️ 吸收样稿，升级风格基因"),
      el("p", { class: "muted", style: { margin: "4px 0 10px", fontSize: "12.5px", lineHeight: "1.6" } },
        st.samples.length > 0
          ? `当前已收录 ${st.samples.length} 篇参考样稿${fbCnt > 0 ? `及 ${fbCnt} 条实战新反馈` : ""}。点击下方按钮融合提炼，升级至 v${(p.version || 1) + 1} 并自动进入试炼 PK 场！`
          : "在下方阅读器挑 1~5 篇样稿投喂即可提炼专属基因；若已用 AI 定好人设，也可直接跳过先去试炼场开测。"
      ),
      el("button", {
        type: "button",
        class: "btn btn-primary ds-distill-cta-btn",
        disabled: st.busy || (st.samples.length === 0 && fbCnt === 0),
        onClick: () => void runCompile(stageEl),
      }, st.busy ? "⏳ 正在提炼风格基因…" : `⚗️ 提炼风格基因（升级 v${(p.version || 1) + 1}）`),
      el("button", {
        type: "button",
        class: "btn btn-sm",
        style: { width: "100%", marginTop: "6px" },
        onClick: () => {
          st.stage = "arena";
          renderStage();
        },
      }, "直接去 ② 试炼 PK 场验效 →")
    );

    return el("div", { class: "col", style: { gap: "14px" } },
      el("div", { class: "ds-shape-grid" },
        el("div", { class: "ds-shape-main" }, shaperCard),
        el("aside", { class: "ds-shape-side" }, dnaCard, distillCtaCard)
      ),
      feederFullWrap
    );
  }

  // ==================== Stage ②: 试炼 PK 场 (Live A/B Arena & Inline Critique) ====================

  async function executeAuditionSingle(p, version = 0) {
    const isEd = st.role === "editor";
    const benchmarks = isEd
      ? (p.benchmarkInputs?.length ? p.benchmarkInputs : DEFAULT_EDITOR_BENCHMARKS)
      : (p.benchmarkTopics?.length ? p.benchmarkTopics : DEFAULT_WRITER_BENCHMARKS);
    const q = st.debugInput.trim() || benchmarks[0] || "";
    if (isEd) {
      const res = await api("POST", `/api/topic-editors/${encodeURIComponent(p.id)}/audition`, {
        mode: st.debugMode,
        input: q,
        version,
        modelRef: st.modelRef || "",
      });
      return res?.audition || null;
    }
    const res = await api("POST", `/api/writers/${encodeURIComponent(p.id)}/audition`, {
      topic: q,
      version,
      modelRef: st.modelRef || "",
    });
    return res?.audition || null;
  }

  async function triggerArenaSingleRun(hostEl = null) {
    const p = curPersona();
    if (!p || st.debugRunning) return;
    const isEd = st.role === "editor";
    st.debugRunning = true;
    st.abWinner = "";
    renderStage();
    const targetHost = (hostEl && hostEl.isConnected)
      ? hostEl
      : (stageEl.querySelector('[data-arena-host="1"]') || stageEl);
    const ov = mountAlchemy(targetHost, {
      mode: "audition",
      role: st.role,
      title: isEd ? `「${p.name}」正在现场审题拍板…` : `「${p.name}」正在现场试写开篇…`,
      subtitle: "同时对 4 项关键指标做信号灯自检",
    });
    try {
      st.debugRunA = null;
      st.debugRunB = await executeAuditionSingle(p, 0);
      ov?.finish("✨ 试炼出炉！");
    } catch (e) {
      toast(e?.message || "现场试炼失败");
    } finally {
      ov?.destroy();
      st.debugRunning = false;
      renderStage();
    }
  }

  async function triggerArenaABCompare(compareVer = st.debugCompareVersion, hostEl = null) {
    const p = curPersona();
    const verA = Number(compareVer || st.debugCompareVersion || 0);
    if (!p || st.debugRunning || !verA) return;
    st.debugRunning = true;
    st.abWinner = "";
    renderStage();
    const targetHost = (hostEl && hostEl.isConnected)
      ? hostEl
      : (stageEl.querySelector('[data-arena-host="1"]') || stageEl);
    const ov = mountAlchemy(targetHost, {
      mode: "audition",
      role: st.role,
      title: `正在同题盲测 PK：旧版 v${verA} vs 当前 v${p.version || 1}…`,
      subtitle: "同一道考题双栏并行出稿，哪版对味你说了算",
    });
    try {
      const [resA, resB] = await Promise.all([
        executeAuditionSingle(p, verA),
        executeAuditionSingle(p, 0),
      ]);
      st.debugRunA = resA;
      st.debugRunB = resB;
      ov?.finish("⚔️ 双栏 PK 出炉！");
    } catch (e) {
      toast(e?.message || "同题 PK 运行失败");
    } finally {
      ov?.destroy();
      st.debugRunning = false;
      renderStage();
    }
  }

  function renderAuditionColumn(p, res, { side = "B", isCompare = false } = {}) {
    if (!res) {
      return el("div", { class: "ds-ab-col is-empty muted" }, "点击上方按钮开始现场试炼…");
    }
    const isEd = st.role === "editor";
    const isCurrent = side === "B";
    const isWinner = st.abWinner === side;
    const prevVers = prevAvailableVersions(p);
    const label = isCompare ? (isCurrent ? "调教后 · 当前版本" : "调教前 · 历史版本") : "当前版本试炼结果";

    let colClass = "ds-ab-col";
    if (isCurrent) colClass += " is-current";
    if (isWinner) colClass += " is-winner";

    const headRightNodes = [];
    if (!isEd && res.metrics?.avgSentenceLen) {
      headRightNodes.push(el("span", { class: "muted", style: { fontSize: "11.5px" } }, `均句 ${Math.round(res.metrics.avgSentenceLen)} 字`));
    }
    if (isEd && res.primaryPick?.matchedPattern) {
      headRightNodes.push(el("span", { class: "badge" }, res.primaryPick.matchedPattern));
    }
    if (!isCompare && isCurrent && prevVers.length > 0 && st.debugCompareVersion) {
      headRightNodes.push(
        el("button", {
          type: "button",
          class: "btn btn-sm btn-ghost",
          disabled: st.debugRunning,
          onClick: () => void triggerArenaABCompare(st.debugCompareVersion),
        }, `⚔️ 拉出旧版 v${st.debugCompareVersion} 同题 PK`)
      );
    }

    const headEl = el("div", { class: "ds-ab-col-head" },
      el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
        el("strong", null, label),
        el("span", { class: "ds-ab-ver-tag" }, `v${res.version || p.version || 1}`)
      ),
      el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } }, ...headRightNodes)
    );

    // 4D Traffic Lights
    const lightDefs = isEd
      ? [
          ["一眼可画", res.primaryPick?.lights?.visualizable],
          ["3 秒钩子", res.primaryPick?.lights?.hook3s],
          ["干货收藏欲", res.primaryPick?.lights?.saveWorthy],
          ["反常识信息差", res.primaryPick?.lights?.infoGap],
        ]
      : [
          ["语感贴合", res.lights?.voiceMatch],
          ["零 AI 味", res.lights?.noAISlop],
          ["呼吸节奏", res.lights?.rhythmFit],
          ["开篇抓人", res.lights?.openingHook],
        ];

    const lightsEl = el("div", { class: "ds-ab-lights" },
      ...lightDefs.map(([name, item]) => el("span", {
        class: `ds-light-pill ${lightStatusClass(item?.status)}`,
        title: [item?.reason, item?.fixTip ? `建议：${item.fixTip}` : ""].filter(Boolean).join(" · "),
      }, `${lightDot(item?.status)} ${name}`))
    );

    // Main prose or editor pick box (with inline selection critique on current version!)
    let contentNode;
    let critiqueTarget = null;
    if (!isEd) {
      contentNode = el("div", { class: "ds-audition-prose" }, res.sampleText || "");
      critiqueTarget = contentNode;
    } else {
      const pick = res.primaryPick || {};
      const pickBox = el("div", { class: "ds-ed-pick-box" },
        el("div", { class: "ds-ed-pick-title" }, pick.coverTitle || "（未生成标题）"),
        pick.coverSubtitle ? el("div", { class: "muted", style: { fontSize: "12px" } }, pick.coverSubtitle) : null,
        pick.visualScene ? el("div", { class: "ds-ed-pick-scene" }, `🎨 建议画面：${pick.visualScene}`) : null,
        pick.hardReason ? el("div", { class: "ds-ed-pick-reason" }, `💡 拍板理由：${pick.hardReason}`) : null
      );
      critiqueTarget = pickBox;
      contentNode = el("div", { class: "col", style: { gap: "8px" } },
        pickBox,
        Array.isArray(res.rejected) && res.rejected.length
          ? el("div", { class: "ds-ed-rej-list" },
              el("span", { class: "muted", style: { fontSize: "11.5px", fontWeight: "600" } }, "🚫 主编当场毙掉的平庸切角："),
              ...res.rejected.slice(0, 3).map((rj) =>
                el("div", { class: "ds-ed-rej-item" }, `❌ ${rj.title || "平庸写法"} — ${rj.reason || ""}`)
              )
            )
          : null
      );
    }

    if (isCurrent && critiqueTarget) {
      const cleanup = bindInlineCritiqueSelection(
        critiqueTarget,
        ({ instruction }) => runOneSentenceTune(p, instruction, { sampleText: res.sampleText || "" }),
        { role: st.role, disabled: st.debugCalibrating }
      );
      if (typeof cleanup === "function") stageCleanups.push(cleanup);
    }

    const critiqueHintNode = isCurrent
      ? el("div", { class: "ds-critique-hint" },
          "💡 觉得哪句不对味或特别传神？直接用鼠标划选上方任意词句，一键点「🚫 以后别这么写」或「👍 保持这句感觉」"
        )
      : null;

    // 1-Click PK Verdict / Preference Action Bar
    let verdictBar = null;
    if (isCompare) {
      if (!isCurrent) {
        const oldVer = Number(res.version || st.debugCompareVersion || 1);
        verdictBar = el("div", { class: "ds-pk-verdict-bar" },
          el("button", {
            type: "button",
            class: "ds-pk-win-btn" + (isWinner ? " is-selected" : ""),
            onClick: async () => {
              st.abWinner = "A";
              renderStage();
              const ok = await confirmModal({
                title: `切换使用 v${oldVer} 风格？`,
                message: `确认直接切换为 v${oldVer} 吗？不会新增版本，当前 v${p.version || 1} 也会继续保留在版本列表中随时可切回。`,
                confirmText: `✓ 立即启用 v${oldVer}`,
                cancelText: "先只标记，暂不切换",
              });
              if (ok) {
                await rollbackVersion(oldVer);
              }
            },
          }, isWinner ? `🏆 已选 v${oldVer} 更对味` : "🏆 这版更对味"),
          isWinner
            ? el("button", {
                type: "button",
                class: "btn btn-sm btn-primary",
                onClick: () => void rollbackVersion(oldVer),
              }, `↺ 一键回退至 v${oldVer}`)
            : null
        );
      } else {
        verdictBar = el("div", { class: "ds-pk-verdict-bar" },
          el("button", {
            type: "button",
            class: "ds-pk-win-btn" + (isWinner ? " is-selected" : ""),
            onClick: () => {
              st.abWinner = "B";
              inkFeedback("🏆 已确认新版更对味！可存为代表样稿或直接一键上岗", { tone: "seal" });
              renderStage();
            },
          }, isWinner ? "🏆 已选新版更对味！" : "🏆 这版更对味"),
          isWinner
            ? el("button", {
                type: "button",
                class: "btn btn-sm",
                onClick: () => void saveAuditionAsPositiveSample(p, res),
              }, "⭐ 存为喜欢样稿")
            : null,
          isWinner
            ? el("button", {
                type: "button",
                class: "btn btn-sm btn-primary",
                onClick: () => { st.stage = "deploy"; renderStage(); },
              }, "🚀 去一键上岗 →")
            : null
        );
      }
    } else if (isCurrent) {
      verdictBar = el("div", { class: "ds-pk-verdict-bar" },
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => void saveAuditionAsPositiveSample(p, res),
        }, "⭐ 这版很对味，存为喜欢样稿"),
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          onClick: () => { st.stage = "deploy"; renderStage(); },
        }, "🚀 效果满意，去一键上岗 →")
      );
    }

    return el("div", { class: colClass },
      headEl,
      lightsEl,
      contentNode,
      critiqueHintNode,
      verdictBar
    );
  }

  function renderArenaStage(p) {
    const isEd = st.role === "editor";
    const benchmarks = isEd
      ? (p.benchmarkInputs?.length ? p.benchmarkInputs : DEFAULT_EDITOR_BENCHMARKS)
      : (p.benchmarkTopics?.length ? p.benchmarkTopics : DEFAULT_WRITER_BENCHMARKS);
    const prevVers = prevAvailableVersions(p);

    if (!st.debugInput) st.debugInput = benchmarks[0] || "";
    if (!prevVers.some((v) => Number(v.version) === Number(st.debugCompareVersion))) {
      st.debugCompareVersion = prevVers[0]?.version || 0;
    }

    const arenaWrap = el("div", { class: "col", style: { gap: "12px" } });
    const arenaResultHost = el("div", { dataset: { arenaHost: "1" }, style: { minHeight: "180px" } });

    const inputEl = el("textarea", {
      class: "textarea",
      rows: "2",
      placeholder: isEd
        ? "输入一个粗糙想法或平庸标题，看这位主编怎么毒舌毙稿、改成抓人爆款题…"
        : "随便出一个话题，让这位写手现场盲写一段 300 字开篇验验味道…",
      onInput: (e) => { st.debugInput = e.target.value; },
    });
    inputEl.value = st.debugInput;

    const compareSel = prevVers.length
      ? el("select", {
          class: "select select-sm",
          "aria-label": "选择要同题 PK 的历史版本",
          onChange: (e) => {
            st.debugCompareVersion = Number(e.target.value) || 0;
            renderStage();
          },
        }, ...prevVers.slice(0, 8).map((v) =>
          el("option", { value: String(v.version), selected: Number(v.version) === Number(st.debugCompareVersion) }, `对比 v${v.version}`)
        ))
      : null;

    // 1) Benchmark & Run Controls Card
    const benchCard = el("div", { class: "ds-card ds-arena-bench col", style: { gap: "10px" } },
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", flexWrap: "wrap", gap: "8px" } },
        el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
          el("strong", { style: { fontSize: "14px" } }, "🎯 试炼考题"),
          el("span", { class: "muted", style: { fontSize: "12px" } }, "点选考题或自己出一道，同题对比调教前后的真实差距")
        ),
        isEd
          ? el("div", { class: "row", style: { gap: "6px" } },
              ...[["rewrite", "平庸选题整容"], ["generate", "按公式主动出题"]].map(([m, lbl]) => el("button", {
                type: "button",
                class: "ds-chip" + (st.debugMode === m ? " is-active" : ""),
                onClick: () => { st.debugMode = m; renderStage(); },
              }, lbl))
            )
          : null
      ),
      el("div", { class: "ds-bench-pills" },
        ...benchmarks.map((bm) => el("button", {
          type: "button",
          class: "ds-bench-pill" + (st.debugInput.trim() === bm ? " is-active" : ""),
          title: bm,
          onClick: () => {
            st.debugInput = bm;
            inputEl.value = bm;
            renderStage();
          },
        }, bm.length > 24 ? `${bm.slice(0, 24)}…` : bm)),
        el("button", {
          type: "button",
          class: "btn btn-sm btn-accent-soft",
          disabled: st.busy,
          onClick: () => void runGenerateAIBenchmarks(p, arenaWrap),
        }, st.busy ? "⏳ 出题中…" : "✨ AI 出 3 道考题"),
        el("button", {
          type: "button",
          class: "btn btn-sm btn-ghost",
          title: "把下方输入框里的题目存为常用考题，方便以后跨版本反复对比",
          onClick: () => {
            const curTxt = st.debugInput.trim();
            if (!curTxt) return toast("请先在输入框里写一道考题");
            const nextList = [curTxt, ...benchmarks.filter((x) => x !== curTxt)].slice(0, 6);
            void savePersonaPatch(isEd ? { benchmarkInputs: nextList } : { benchmarkTopics: nextList }, "📌 已存为常用考题");
          },
        }, "📌 存为常用考题")
      ),
      inputEl,
      el("div", { class: "ds-arena-controls" },
        el("span", { class: "muted", style: { fontSize: "12px" } }, "试炼草稿不写入正式作品库，尽管大胆PK调教"),
        el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
          compareSel,
          prevVers.length && st.debugCompareVersion
            ? el("button", {
                type: "button",
                class: "btn btn-sm btn-accent-soft",
                disabled: st.debugRunning,
                onClick: () => void triggerArenaABCompare(st.debugCompareVersion, arenaResultHost),
              }, st.debugRunning ? "⏳ 双栏 PK 中…" : `⚔️ 调教前后同题 PK（v${st.debugCompareVersion} vs v${p.version || 1}）`)
            : null,
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            disabled: st.debugRunning,
            onClick: () => void triggerArenaSingleRun(arenaResultHost),
          }, st.debugRunning ? "⏳ 现场试炼中…" : (isEd ? `▶️ 现场试审（v${p.version || 1}）` : `▶️ 现场试写（v${p.version || 1}）`))
        )
      )
    );
    arenaWrap.append(benchCard);

    // 2) Tactile Rule Diff Toast Card (if user just tuned rules)
    const diffCardNode = renderRuleDiffToastCard(st.lastRuleDiff, st.role, {
      busy: st.debugRunning || st.debugCalibrating,
      onRetestAB: (prevVer) => void triggerArenaABCompare(prevVer || st.debugCompareVersion, arenaResultHost),
      onUndo: (prevVer) => void rollbackVersion(prevVer),
      onDismiss: () => { st.lastRuleDiff = null; renderStage(); },
    });
    if (diffCardNode) {
      arenaWrap.append(diffCardNode);
    }

    // 3) Live A/B Duel or Single Output Stage
    const isComparing = Boolean(st.debugRunA && st.debugRunB);
    if (st.debugRunA || st.debugRunB) {
      arenaResultHost.append(
        el("div", { class: "ds-ab-grid" + (isComparing ? " is-compare" : "") },
          isComparing ? renderAuditionColumn(p, st.debugRunA, { side: "A", isCompare: true }) : null,
          renderAuditionColumn(p, st.debugRunB, { side: "B", isCompare: isComparing })
        )
      );
    } else {
      arenaResultHost.append(
        el("div", { class: "ds-card ds-empty muted" },
          isEd
            ? `点上方「▶️ 现场试审」${prevVers.length ? "或「⚔️ 调教前后同题 PK」" : ""}，看看这位主编怎么把平庸题改成爆款封面与构图！`
            : `点上方「▶️ 现场试写」${prevVers.length ? "或「⚔️ 调教前后同题 PK」" : ""}，先读一段 300 字盲测样稿，不满意直接划词调教！`
        )
      );
    }
    arenaWrap.append(arenaResultHost);

    // 4) Smart Diagnosis Fix Chips + 1-Sentence Calibration Bar
    const diagnosisTips = extractDiagnosisFixTips(st.debugRunB, isEd);
    const presetChips = isEd
      ? ["标题更反常识更抓人", "画面感要一眼能画出来", "去掉营销号套路与鸡汤", "多挖具体痛点与信息差"]
      : ["更口语短句、多点呼吸感", "彻底去掉 AI 味和套话", "开头前两句更狠更直接", "多举具体数字与生活场景", "结尾克制、禁止强行升华"];

    const feedbackIn = el("input", {
      class: "input",
      placeholder: isEd
        ? "哪里还不够对味？直接说人话调教（如：标题太温和了、少用感叹号、画面要有人物动作对比）…"
        : "哪里还不够像你？直接说人话调教（如：别用「本质上」、句子再短一点、像朋友夜聊别说教）…",
      onKeydown: (e) => {
        if (e.isComposing || e.keyCode === 229) return;
        if (e.key === "Enter") {
          e.preventDefault();
          const fb = feedbackIn.value.trim();
          if (!fb) return;
          void runOneSentenceTune(p, fb, {
            sampleText: st.debugRunB?.sampleText || "",
            hostEl: arenaWrap,
          }).then((ok) => { if (ok) feedbackIn.value = ""; });
        }
      },
    });

    const calibrateCard = el("div", { class: "ds-card ds-calibrate-bar col", style: { gap: "10px" } },
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", flexWrap: "wrap", gap: "6px" } },
        el("strong", { style: { fontSize: "13.5px" } },
          diagnosisTips.length > 0
            ? "🔧 智能体检发现可优化项（点橙色建议或写一句话，立即升级底牌）"
            : "💬 一句话批注调教（点快捷口令或随手写一句，AI 自动改底牌并升版）"
        ),
        el("span", { class: "muted", style: { fontSize: "12px" } }, "调完可立刻点「⚔️ 同题 PK」验证有没有变好")
      ),
      el("div", { class: "ds-fix-chips" },
        ...diagnosisTips.map((tip) => el("button", {
          type: "button",
          class: "ds-chip is-warn",
          disabled: st.debugCalibrating,
          title: "信号灯自动诊断建议，点击一键修复",
          onClick: () => void runOneSentenceTune(p, tip, {
            sampleText: st.debugRunB?.sampleText || "",
            hostEl: arenaWrap,
          }),
        }, `🔧 ${tip.length > 34 ? `${tip.slice(0, 34)}…` : tip}`)),
        ...presetChips.map((chip) => el("button", {
          type: "button",
          class: "ds-chip",
          disabled: st.debugCalibrating,
          onClick: () => void runOneSentenceTune(p, chip, {
            sampleText: st.debugRunB?.sampleText || "",
            hostEl: arenaWrap,
          }),
        }, `✨ ${chip}`))
      ),
      el("div", { class: "row", style: { gap: "8px", alignItems: "center" } },
        el("div", { style: { flex: "1" } }, feedbackIn),
        el("button", {
          type: "button",
          class: "btn btn-primary btn-sm",
          disabled: st.debugCalibrating,
          onClick: async () => {
            const fb = feedbackIn.value.trim();
            if (!fb) {
              feedbackIn.focus();
              toast("请先写一句调教意见，或直接点上方快捷建议");
              return;
            }
            const ok = await runOneSentenceTune(p, fb, {
              sampleText: st.debugRunB?.sampleText || "",
              hostEl: arenaWrap,
            });
            if (ok) feedbackIn.value = "";
          },
        }, st.debugCalibrating ? "⏳ 修订底牌中…" : "✨ 一句话调教并升版")
      )
    );

    arenaWrap.append(calibrateCard);
    return arenaWrap;
  }

  // ==================== Stage ③: 一键上岗 (Deploy & Launch) ====================

  function renderDeployStage(p) {
    const isEd = st.role === "editor";
    return el("div", { class: "col", style: { gap: "14px" } },
      el("div", { class: "ds-card ds-deploy-hero" },
        el("div", { class: "row", style: { gap: "14px", alignItems: "center", flexWrap: "wrap", flex: "1" } },
          renderPersonaSealAvatar(p, st.role, { size: "lg", active: true }),
          el("div", { class: "col", style: { gap: "4px" } },
            el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
              el("h3", { style: { margin: 0 } }, `🎉 「${p.name}」已就绪上岗`),
              el("span", { class: "badge badge-accent" }, `v${p.version || 1} 正式生效中`)
            ),
            el("span", { class: "muted", style: { fontSize: "13px", lineHeight: "1.6" } },
              "它的全套风格底牌已自动同步到创作工作台，无需任何额外安装，点击下方卡片即可直接点名干活。"
            )
          )
        ),
        el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap" } },
          el("button", {
            type: "button",
            class: "btn btn-sm ds-inspector-btn",
            onClick: openInspectorDrawer,
          }, "🔍 查看风格底牌"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: async () => toast(await copyText(p.compiledMd || "") ? "已复制底层指令全文" : "复制失败"),
          }, "📋 复制底层指令")
        )
      ),
      el("div", { class: "ds-launch-grid" },
        el("div", { class: "ds-launch-card" },
          el("div", { class: "ds-launch-icon" }, "📰"),
          el("strong", { class: "ds-launch-title" }, "去「文章工作台」点名干活"),
          el("p", { class: "ds-launch-desc muted" },
            isEd
              ? "在文章 AI 助手中挂载这位「🎯 选题主编」，帮你拆解素材、打磨爆款标题、做逐段毒舌把关。"
              : "在文章 AI 助手中挂载这位「✍️ 专栏写手」，严格按你的呼吸节奏、语感与禁词底牌起草或改写文章。"
          ),
          el("button", {
            type: "button",
            class: "btn btn-primary btn-sm",
            onClick: () => ctx.go("article", { activateDistillSkill: { role: st.role, id: p.id, skillId: p.skillId, name: p.name } }),
          }, "去文章工作台立即启用 →")
        ),
        isEd
          ? el("div", { class: "ds-launch-card" },
              el("div", { class: "ds-launch-icon" }, "🔥"),
              el("strong", { class: "ds-launch-title" }, "去「爆款选题决策」坐镇拍板"),
              el("p", { class: "ds-launch-desc muted" },
                "把对标雷达、关键词找爆款、热门榜单和爆款库的内容直接交给这位主编筛选，一键出封面试水方案。"
              ),
              el("button", {
                type: "button",
                class: "btn btn-accent-soft btn-sm",
                onClick: () => ctx.go("viral", { tab: "editor", editorId: p.id }),
              }, "去爆款选题决策使用 →")
            )
          : el("div", { class: "ds-launch-card" },
              el("div", { class: "ds-launch-icon" }, "⚔️"),
              el("strong", { class: "ds-launch-title" }, "随时回试炼场继续精修"),
              el("p", { class: "ds-launch-desc muted" },
                "平时写出了更满意的新代表作，或者发现某句口头禅想改掉？随时回来喂一篇或划词微调。"
              ),
              el("button", {
                type: "button",
                class: "btn btn-sm",
                onClick: () => { st.stage = "arena"; renderStage(); },
              }, "返回试炼 PK 场 →")
            )
      ),
      renderPersonaDNACard(p, st.role, st.samples, {
        compact: true,
        onOpenInspector: () => openInspectorDrawer(),
      })
    );
  }

  // ==================== Main Stage Assembler ====================

  function renderStage() {
    flushStageCleanups();
    clear(stageEl);
    const p = curPersona();

    // 30-second zero-threshold onboarding when user has no persona for current role
    if (!p) {
      const built = buildOnboardingComposerNode({ inModal: false });
      stageEl.append(built.node);
      return;
    }

    const isEd = st.role === "editor";
    const readiness = computePersonaReadiness(p, isEd, st.samples.length);
    const fbCnt = Number(p.feedbackSinceCompile || 0);
    const summaryText = String(isEd ? (p.niche || p.tasteProfile || "") : (p.bio || p.voiceSummary || "")).trim()
      || (isEd ? "等待喂入参考样稿或一句话设定把关偏好" : "等待喂入代表作样稿或一句话设定行文语感");

    // Live Persona Hero Bar
    const heroBar = el("header", { class: "ds-hero-bar" },
      el("div", { class: "ds-hero-main" },
        renderPersonaSealAvatar(p, st.role, { size: "md", active: true }),
        el("div", { class: "col", style: { gap: "4px", minWidth: 0 } },
          el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
            el("h3", { style: { margin: 0, fontSize: "16px" } }, p.name || "未命名分身"),
            el("span", { class: "badge badge-accent" }, PLATFORM_LABELS[p.platform] || p.platform || "通用"),
            (() => {
              const vs = getVersionSummary(p);
              return el("button", {
                type: "button",
                class: "badge" + (vs.isOlder ? " badge-accent" : ""),
                style: { cursor: "pointer", border: "none" },
                title: `${vs.fullLabel}（点击打开版本管理切换版本）`,
                onClick: () => openInspectorDrawer(),
              }, vs.fullLabel);
            })(),
            el("span", { class: `ds-readiness-pill ${readiness.cls}` }, readiness.text)
          ),
          el("div", { class: "ds-hero-meta muted" },
            summaryText.length > 96 ? `${summaryText.slice(0, 96)}…` : summaryText
          )
        )
      ),
      el("div", { class: "ds-hero-actions" },
        readiness.canQuickAbsorb
          ? el("button", {
              type: "button",
              class: "btn btn-sm btn-accent-soft",
              disabled: st.busy,
              onClick: () => void runCompile(stageEl),
            }, `✨ 吸收 ${fbCnt} 条新反馈`)
          : null,
        el("button", {
          type: "button",
          class: "btn btn-sm ds-inspector-btn",
          onClick: openInspectorDrawer,
        }, "🔍 风格底牌与历史版本"),
        el("button", {
          type: "button",
          class: "btn btn-sm btn-ghost",
          style: { color: "var(--danger, #a73521)" },
          title: "删除当前分身",
          onClick: () => void confirmDeletePersona(p),
        }, "🗑 删除")
      )
    );

    // 3-Stage Progressive Stepper
    const stepper = el("nav", { class: "ds-stepper", "aria-label": "分身养成三步曲" },
      ...STAGES.map((s) => el("button", {
        type: "button",
        class: "ds-step-btn" + (st.stage === s.id ? " is-active" : ""),
        "aria-current": st.stage === s.id ? "step" : "false",
        onClick: () => {
          st.stage = s.id;
          renderStage();
        },
      },
        el("span", { class: "ds-step-num" }, s.num),
        el("span", null, s.label),
        el("span", { class: "ds-step-desc muted" }, s.desc)
      ))
    );

    stageEl.append(heroBar, stepper);

    if (st.busy && st.busyText) {
      stageEl.append(
        el("div", { class: "ds-busy-bar" },
          el("span", { class: "dot-pulse" }),
          el("span", null, st.busyText)
        )
      );
    }

    let stageBody;
    if (st.stage === "arena") stageBody = renderArenaStage(p);
    else if (st.stage === "deploy") stageBody = renderDeployStage(p);
    else stageBody = renderShapeStage(p);

    if (stageBody) {
      stageEl.append(stageBody);
    }
  }

  function renderAll() {
    if (disposed) return;
    renderHeader();
    renderRail();
    renderStage();
  }

  // Hydrate immediately from warm GET cache so frame 0 renders without blank flash (#949).
  const cachedModels = typeof getCachedApi === "function" ? getCachedApi("/api/models") : null;
  const cachedEd = typeof getCachedApi === "function" ? getCachedApi("/api/topic-editors") : null;
  const cachedWr = typeof getCachedApi === "function" ? getCachedApi("/api/writers") : null;
  if (cachedModels) st.modelsInfo = cachedModels;
  const hasWarmLists = Boolean(cachedEd || cachedWr);
  if (hasWarmLists) {
    applyListsData(cachedEd || {}, cachedWr || {}, { keepSelection: Boolean(params.id) });
    const pWarm = curPersona();
    if (pWarm && typeof getCachedApi === "function") {
      const detailPath = st.role === "editor"
        ? `/api/topic-editors/${encodeURIComponent(pWarm.id)}`
        : `/api/writers/${encodeURIComponent(pWarm.id)}`;
      const cachedDetail = getCachedApi(detailPath);
      if (cachedDetail) {
        if (st.role === "editor" && cachedDetail.editor) {
          const i = st.editors.findIndex((x) => x.id === cachedDetail.editor.id);
          if (i >= 0) st.editors[i] = cachedDetail.editor;
        } else if (st.role === "writer" && cachedDetail.writer) {
          const i = st.writers.findIndex((x) => x.id === cachedDetail.writer.id);
          if (i >= 0) st.writers[i] = cachedDetail.writer;
        }
        if (Array.isArray(cachedDetail.samples)) st.samples = cachedDetail.samples;
      }
    }
    resetDebugView();
  }
  renderAll();
  const prevDebugInput = st.debugInput;
  const prevPersonaId = curPersona()?.id || "";

  await Promise.all([
    ensureModels({ preferCache: Boolean(cachedModels) }),
    loadAllLists({ keepSelection: Boolean(params.id) }),
  ]);
  if (!disposed) {
    const nextPersonaId = curPersona()?.id || "";
    const keepUserInput = Boolean(hasWarmLists && prevPersonaId && prevPersonaId === nextPersonaId && st.debugInput !== prevDebugInput);
    if (!keepUserInput) resetDebugView();
    renderAll();
  }

  if (!disposed && initRoute.openInspector && curPersona()) {
    openInspectorDrawer();
  }

  return () => {
    disposed = true;
    flushStageCleanups();
    destroyAllOverlays();
    closeInspectorDrawer();
  };
}
