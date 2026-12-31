import { api, clear, closeModal, el, packImg, pulseAnchor, showStackedModal, toast } from "../api.js";
import { createTextModelPicker } from "../skills-ui.js";
import {
  applyBookBibleHydration,
  decodeNovelFileBytes,
  parseChapterSeqFromSlice,
  resolveRealBibleForBook,
} from "./canvas-novel-promo.js";
import { openResourceDialog, readModelPref, resourceName, writeModelPref } from "./studio-controls.js";
import {
  CANVAS_PRESETS,
  PLATFORM_OPTIONS,
  applySlotFillToProposal,
  buildPresetProposal,
  clearPresetHabits,
  defaultPresetConfig,
  getPresetDef,
  savePresetHabits,
} from "./canvas-presets.js";

// Legacy alias kept internally for reference; unified 7 core presets live in canvas-presets.js (#643).
const ARCHITECT_PRESETS = CANVAS_PRESETS;

const PROTECTED_CLIENT_NODE_KEYS = [
  "bookId",
  "projectId",
  "batchId",
  "runId",
  "novelText",
  "rawText",
  "episodes",
  "characters",
  "props",
  "scenes",
  "refs",
  "avatarRef",
  "sliceMode",
  "sliceSegmentStart",
  "sliceSegmentEnd",
  "sliceStartRune",
  "sliceEndRune",
  "sliceLabel",
  "bookTotalRunes",
  "bookSegmentCount",
  "bookStructureKind",
  "chaptersMeta",
  "chapterCount",
  "totalRunes",
  "selectedChapterIdx",
  "selectedStartChapter",
  "selectedEndChapter",
  "selectedEpisodeIdx",
  "copyText",
  "copyTitle",
  "copyTags",
  "selectedImages",
  "publishedAt",
  "fields",
  "promptTemplate",
  "runtime",
  "outputKind",
  "icon",
  "description",
  "packPreset",
  "aspect",
  "backdrop",
  "resolutionTier",
  "mockupPath",
  "aiDeskPath",
  "lastOutput",
];

function isFilledVal(v) {
  if (v === null || v === undefined) return false;
  if (typeof v === "string") return v.trim().length > 0;
  if (Array.isArray(v)) return v.length > 0;
  if (typeof v === "object") return Object.keys(v).length > 0;
  return true;
}

function formatDocRelTime(iso) {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return String(iso).slice(0, 16);
  const diffSec = Math.max(0, Math.floor((Date.now() - d.getTime()) / 1000));
  if (diffSec < 60) return "刚刚";
  if (diffSec < 3600) return `${Math.floor(diffSec / 60)} 分钟前`;
  if (diffSec < 86400) return `${Math.floor(diffSec / 3600)} 小时前`;
  const pad = (n) => String(n).padStart(2, "0");
  return `${d.getMonth() + 1}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

export function sortNodesTopologically(nodes, edges) {
  const list = Array.isArray(nodes) ? [...nodes] : [];
  const edgeList = Array.isArray(edges) ? edges : [];
  const depthMemo = new Map();
  const getDepth = (id, seen = new Set()) => {
    if (depthMemo.has(id)) return depthMemo.get(id);
    if (seen.has(id)) return 0;
    seen.add(id);
    const incoming = edgeList.filter((e) => e.to === id);
    const d = incoming.length
      ? Math.max(...incoming.map((e) => getDepth(e.from, new Set(seen)) + 1))
      : 0;
    depthMemo.set(id, d);
    return d;
  };
  list.forEach((n) => getDepth(n.id));
  return list.sort((a, b) => {
    const da = depthMemo.get(a.id) || 0;
    const db = depthMemo.get(b.id) || 0;
    if (da !== db) return da - db;
    const xa = Number(a.x || 0);
    const xb = Number(b.x || 0);
    if (Math.abs(xa - xb) > 20) return xa - xb;
    return Number(a.y || 0) - Number(b.y || 0);
  });
}

function buildRefactorDiagnosticSuggestions(graph) {
  const nodes = Array.isArray(graph?.nodes) ? graph.nodes : [];
  const types = new Set(nodes.map((n) => n.type));
  const cards = [];

  const isNovel = ["novel_book", "novel_source", "novel_bible", "novel_director", "novel_video"].some((t) => types.has(t));
  const isBatch = ["persona", "topics", "batch_runner"].some((t) => types.has(t));

  if (isNovel) {
    if (!types.has("novel_video")) {
      cards.push({
        icon: "🎞️",
        badge: "强烈推荐升级",
        title: "补接「5. 漫剧视频合成」节点",
        desc: "在漫剧导演台下游接入火山多角色 TTS 配音与 9:16 分格导览视频合成，原有小说/圣经/出图全部保留",
        prompt: "帮我在现有小说推文画布下游接上「5. 漫剧视频合成」节点（支持火山多角色配音与 9:16 分格视频）",
      });
    }
    if (!types.has("novel_book")) {
      cards.push({
        icon: "📚",
        badge: "补齐上游",
        title: "补接「1. 小说导入与管理」书库节点",
        desc: "在上游接入全本 .txt/.md 书库管理、章节目录跳转与名场面检索",
        prompt: "帮我在现有小说推文画布上游补上「1. 小说导入与管理」节点并连好线",
      });
    }
    cards.push({
      icon: "📱",
      badge: "比例适配",
      title: "将分镜出图比例切换为 9:16 竖屏",
      desc: "适合抖音/视频号/快手全屏沉浸漫剧，同步更新导演台画幅设置",
      prompt: "帮我把当前小说推文工作流的出图比例调整为 9:16 竖屏",
    });
    cards.push({
      icon: "🎥",
      badge: "叙事微调",
      title: "切换为第三人称电影感叙事视角",
      desc: "同步更新本章分集与设定圣经的叙事视角，不改动已有正文与角色资产",
      prompt: "把当前小说工作流的叙事视角改为第三人称电影感叙事",
    });
    return cards.slice(0, 4);
  }

  if (isBatch) {
    if (!types.has("reference")) {
      cards.push({
        icon: "🖼️",
        badge: "锁定 IP",
        title: "增加「参考图」节点固定博主出镜形象",
        desc: "挂载角色参考图连入轮询出图节点，确保每篇笔记人物形象统一",
        prompt: "帮我在当前小红书批量工厂中增加一个「参考图」节点，连入轮询出图节点用来固定博主 IP 形象",
      });
    }
    cards.push({
      icon: "📐",
      badge: "画幅调整",
      title: "统一调整默认画幅比例为 9:16",
      desc: "同步修改博主身份与批量出图节点的画幅比例参数",
      prompt: "帮我把当前批量工作流的出图比例统一改为 9:16 竖屏",
    });
    return cards;
  }

  if (!types.has("reference")) {
    cards.push({
      icon: "🖼️",
      badge: "垫图/锁脸",
      title: "增加「参考图」节点锁定角色或构图",
      desc: "新增参考图输入节点并自动并联接入出图与文案节点",
      prompt: "帮我在当前画布增加一个「参考图」节点，并连接到下游出图节点",
    });
  }
  if (!types.has("copy")) {
    cards.push({
      icon: "📝",
      badge: "图文一体",
      title: "补接「文案生成 + 图文笔记」节点",
      desc: "根据画面参数同步生成标题正文标签，并汇总到小红书/公众号笔记预览卡",
      prompt: "帮我在当前画布补接「文案生成」和「图文笔记」节点并连好线",
    });
  }
  cards.push({
    icon: "📐",
    badge: "画幅调整",
    title: "修改画幅比例为 16:9 横版 / 9:16 竖版",
    desc: "保留现有提示词与参考图，统一调整画面输出比例",
    prompt: "帮我把当前画布的出图比例改为 16:9 横版",
  });
  return cards.slice(0, 4);
}

export function createCanvasArchitectController({
  state,
  ctx = null,
  catalog,
  recipes,
  modRes,
  novelPromo = null,
  getDocs,
  builtins,
  workspaceArea,
  scrollBoard,
  nodesLayer,
  edgeSvg,
  renderNodeCard,
  drawEdges,
  updatePortsHighlight,
  applyTransform,
  fitView,
  defaultNodeWidth,
  nodeShortName,
  normalizeGraphData,
  layoutNodesInTopologicalColumns,
  ensurePostNode,
  normalizeRecommendedStyles,
  cleanCanvasTitleCandidate,
  openCanvasDocById,
  loadDocObj,
  hydrateLoadedCanvasRuntime,
  saveCanvas,
  resetCanvasRuntimeScope = null,
  enterBlankManualCanvas,
  recordEdit,
  renderWorkspace,
  updateStatusAndSummaries,
}) {
  const overlayHost = el("div", {
    class: "pc-architect-backdrop hidden",
    role: "region",
    "aria-label": "AI 画布工作流共创与整改窗口",
  });
  const materializeBanner = el("div", {
    class: "pc-materialize-pill hidden",
    role: "status",
    "aria-live": "polite",
  });
  workspaceArea.append(overlayHost, materializeBanner);

  let showSavedDocsView = false;
  let savedDocsQuery = "";
  let targetSavedDoc = null; // { id, name, updatedAt, rawDoc, graph } when refactoring a saved canvas from blank onboarding
  let forceFreshOnOpenCanvas = false; // true only if user explicitly toggles "新建另一套画布" while an existing canvas is open
  let forceFreshNextTurn = false;
  let hasAnimatedOpen = false;
  let animTimers = [];
  const animatingNodeIds = new Set();
  const animatingEdgeIds = new Set();

  // Pre-creation Novel Library + Starting Chapter selector state (#344)
  let novelBooksList = null; // null = not fetched yet
  let novelBooksLoading = false;
  let novelBookImporting = false;
  let selectedNovelBookId = "";
  let selectedNovelSegments = [];
  let selectedNovelSegIndex = -1;
  let selectedNovelSegEndIndex = -1;
  let novelExecutionMode = "step"; // "step" (manual canvas review) | "ai_autopilot" (unattended multi-chapter MP4 output) (#362)
  let selectedNovelSegLoading = false;
  let selectedNovelStyle = ""; // auto-inherited from book's previous chapters or manually picked (#345)
  let selectedNovelStyleSource = ""; // "inherited" | "manual" | ""
  let novelBookSegCache = new Map(); // bookId -> { book, segments, total }

  function findStyleObjById(styleId) {
    const code = String(styleId || "").trim().toUpperCase();
    if (!code) return null;
    return (catalog?.styles || []).find((s) => String(s.number || "").trim().toUpperCase() === code) || null;
  }

  function formatStyleDisplayLabel(styleId) {
    const code = String(styleId || "").trim();
    if (!code) return "";
    const obj = findStyleObjById(code);
    if (!obj) return code;
    const nm = resourceName(obj);
    return nm && nm !== code ? `${code} ${nm}` : code;
  }

  function applyBookHistoryStyleIfAny(bookObj, { notify = false } = {}) {
    const histStyle = String(bookObj?.history?.style || "").trim();
    if (histStyle) {
      selectedNovelStyle = histStyle;
      selectedNovelStyleSource = "inherited";
      if (notify) {
        toast(`🎨 已自动沿用《${bookObj.title || "本书"}》前章画风：${formatStyleDisplayLabel(histStyle)}（可手动调整）`);
      }
    } else if (selectedNovelStyleSource === "inherited") {
      selectedNovelStyle = "";
      selectedNovelStyleSource = "";
    }
  }

  function isNovelWorkflowProposal(proposal) {
    if (!proposal) return false;
    if (proposal.workflowType === "novel_promo") return true;
    const nodes = Array.isArray(proposal.nodes) ? proposal.nodes : [];
    return nodes.some((n) => n.type === "novel_book" || n.type === "novel_source");
  }

  function formatCompactRunes(count) {
    const n = Math.max(0, Number(count) || 0);
    if (!n) return "0 字";
    if (n >= 10000) return `${(n / 10000).toFixed(n >= 100000 ? 1 : 2)}万字`;
    return `${n}字`;
  }

  function pickDefaultStorySegmentIndex(book, segs) {
    if (!Array.isArray(segs) || !segs.length) return -1;
    const startRune = Number(book?.storyStartRune || 0);
    const hit = segs.find((s) => Number(s.runeStart || 0) >= startRune);
    return hit ? Number(hit.index) : Number(segs[0].index || 0);
  }

  async function ensureNovelBooksLoaded({ force = false } = {}) {
    if (novelBooksLoading) return;
    if (novelBooksList !== null && !force) return;
    novelBooksLoading = true;
    try {
      const res = await api("GET", "/api/canvas/novel/books");
      novelBooksList = Array.isArray(res?.items) ? res.items : [];
      if (selectedNovelBookId && !novelBooksList.some((b) => b.id === selectedNovelBookId)) {
        selectedNovelBookId = "";
        selectedNovelSegments = [];
        selectedNovelSegIndex = -1;
      }
    } catch {
      novelBooksList = [];
    } finally {
      novelBooksLoading = false;
      if (state.onboardingActive) paint();
    }
  }

  async function selectNovelBookForInit(bookId) {
    const id = String(bookId || "").trim();
    selectedNovelBookId = id;
    if (!id) {
      selectedNovelSegments = [];
      selectedNovelSegIndex = -1;
      if (selectedNovelStyleSource === "inherited") {
        selectedNovelStyle = "";
        selectedNovelStyleSource = "";
      }
      paint();
      return;
    }
    const listBk = (novelBooksList || []).find((b) => b.id === id) || null;
    if (listBk) {
      applyBookHistoryStyleIfAny(listBk, { notify: Boolean(listBk.history?.style) });
    }
    const cached = novelBookSegCache.get(id);
    if (cached) {
      if (cached.book?.history?.style && !listBk?.history?.style) {
        applyBookHistoryStyleIfAny(cached.book, { notify: true });
      }
      selectedNovelSegments = cached.segments || [];
      selectedNovelSegIndex = pickDefaultStorySegmentIndex(cached.book, selectedNovelSegments);
      selectedNovelSegEndIndex = selectedNovelSegIndex;
      paint();
      return;
    }
    selectedNovelSegLoading = true;
    selectedNovelSegments = [];
    selectedNovelSegIndex = -1;
    selectedNovelSegEndIndex = -1;
    paint();
    try {
      const res = await api("GET", `/api/canvas/novel/books/${encodeURIComponent(id)}?offset=0&limit=80`);
      const entry = {
        book: res?.book || {},
        segments: Array.isArray(res?.segments) ? res.segments : [],
        total: Number(res?.total || 0),
      };
      novelBookSegCache.set(id, entry);
      if (Array.isArray(novelBooksList) && entry.book?.id) {
        novelBooksList = novelBooksList.map((b) => (b.id === entry.book.id ? { ...b, ...entry.book } : b));
      }
      if (selectedNovelBookId === id) {
        if (entry.book?.history?.style && selectedNovelStyle !== entry.book.history.style) {
          applyBookHistoryStyleIfAny(entry.book, { notify: true });
        }
        selectedNovelSegments = entry.segments;
        selectedNovelSegIndex = pickDefaultStorySegmentIndex(entry.book, entry.segments);
        selectedNovelSegEndIndex = selectedNovelSegIndex;
      }
    } catch (e) {
      toast(e?.message || "读取小说章节目录失败");
    } finally {
      selectedNovelSegLoading = false;
      if (state.onboardingActive) paint();
    }
  }

  async function importNovelFileInArchitect(file) {
    if (!file || novelBookImporting) return;
    novelBookImporting = true;
    paint();
    try {
      const buf = await file.arrayBuffer();
      const text = decodeNovelFileBytes(buf);
      if (!text.trim()) {
        toast("所选小说文件内容为空");
        return;
      }
      const baseTitle = String(file.name || "导入小说").replace(/\.(txt|md|markdown)$/i, "").replace(/^[《\s]+|[》\s]+$/g, "").trim() || "导入小说";
      const res = await api("POST", "/api/canvas/novel/books/import", {
        title: baseTitle,
        fileName: file.name,
        text,
      });
      const bk = res?.book;
      if (bk?.id) {
        const segs = Array.isArray(res?.segments) ? res.segments : [];
        novelBookSegCache.set(bk.id, { book: bk, segments: segs, total: Number(bk.segmentCount || segs.length) });
        if (Array.isArray(novelBooksList)) {
          novelBooksList = [bk, ...novelBooksList.filter((x) => x.id !== bk.id)];
        } else {
          novelBooksList = [bk];
        }
        selectedNovelBookId = bk.id;
        selectedNovelSegments = segs;
        selectedNovelSegIndex = pickDefaultStorySegmentIndex(bk, segs);
        selectedNovelSegEndIndex = selectedNovelSegIndex;
        applyBookHistoryStyleIfAny(bk, { notify: false });
        toast(bk.history?.style
          ? `✅ 已导入《${bk.title}》并自动沿用前章画风：${formatStyleDisplayLabel(bk.history.style)}`
          : `✅ 已导入《${bk.title}》（${formatCompactRunes(bk.totalRunes)}）并自动选中起步章`);
      }
    } catch (e) {
      toast(e?.message || "导入小说失败");
    } finally {
      novelBookImporting = false;
      if (state.onboardingActive) paint();
    }
  }

  // Escape returns to current canvas ONLY when current canvas already has nodes (so blank onboarding doesn't close accidentally).
  window.addEventListener("keydown", (ev) => {
    if (ev.key === "Escape" && state.onboardingActive && !state.architectBusy && state.graph?.nodes?.length > 0) {
      ev.stopPropagation();
      closeDialogToCurrentCanvas();
    }
  });

  function clearAnimTimers() {
    animTimers.forEach((t) => clearTimeout(t));
    animTimers = [];
    animatingNodeIds.clear();
    animatingEdgeIds.clear();
    materializeBanner.classList.add("hidden");
  }

  function closeDialogToCurrentCanvas() {
    state.onboardingActive = false;
    showSavedDocsView = false;
    forceFreshOnOpenCanvas = false;
    renderWorkspace();
  }

  function ensureArchitectState() {
    if (!Array.isArray(state.architectMessages)) state.architectMessages = [];
    if (typeof state.architectDraft !== "string") state.architectDraft = "";
    if (typeof state.architectBusy !== "boolean") state.architectBusy = false;
  }

  function getActiveMode() {
    if (targetSavedDoc?.graph?.nodes?.length) return "refactor_saved";
    if (state.graph?.nodes?.length > 0 && !forceFreshOnOpenCanvas) return "refactor_current";
    return "new";
  }

  function getActiveExistingGraphPayload() {
    const mode = getActiveMode();
    if (mode === "refactor_saved" && targetSavedDoc?.graph?.nodes?.length) {
      return {
        docId: targetSavedDoc.id || "",
        name: targetSavedDoc.name || "已有画布",
        nodes: targetSavedDoc.graph.nodes,
        edges: targetSavedDoc.graph.edges || [],
      };
    }
    if (mode === "refactor_current" && state.graph?.nodes?.length) {
      return {
        docId: state.docId || "",
        name: state.name || "当前画布",
        nodes: state.graph.nodes,
        edges: state.graph.edges || [],
      };
    }
    return null;
  }

  async function bindSavedDocById(docId, { autoSubmitPrompt = "" } = {}) {
    const cleanId = String(docId || "").trim();
    if (!cleanId) return false;
    try {
      const r = await api("GET", `/api/docs/canvas/${encodeURIComponent(cleanId)}`);
      const doc = r?.doc;
      if (!doc) {
        toast("未能读取该历史画布");
        return false;
      }
      const rawData = typeof doc.data === "string" ? JSON.parse(doc.data) : (doc.data || {});
      const normGraph = normalizeGraphData(rawData, catalog, recipes);
      targetSavedDoc = {
        id: doc.id,
        name: doc.name || cleanId,
        updatedAt: doc.updatedAt,
        rawDoc: doc,
        graph: normGraph,
      };
      showSavedDocsView = false;
      forceFreshNextTurn = false;
      if (!autoSubmitPrompt) {
        state.architectMessages = [];
        paint({ focusInput: true });
      } else {
        await submitUserTurn(autoSubmitPrompt, { skipPushUserBubble: true });
      }
      return true;
    } catch (err) {
      toast(err?.message || "读取历史画布失败");
      return false;
    }
  }

  function preserveClientExistingNodeAssets(targetNodes, baseNodes) {
    if (!Array.isArray(targetNodes) || !Array.isArray(baseNodes) || !baseNodes.length) return;
    const baseById = new Map(baseNodes.map((n) => [n.id, n]));
    const singletonTypes = new Set([
      "novel_book", "novel_source", "novel_bible", "novel_director", "novel_video",
      "persona", "topics", "batch_runner", "combine", "output", "copy", "post", "device_mockup",
    ]);

    targetNodes.forEach((tn) => {
      let bn = baseById.get(tn.id);
      if (!bn && singletonTypes.has(tn.type)) {
        const sameType = baseNodes.filter((b) => b.type === tn.type);
        if (sameType.length === 1) bn = sameType[0];
      }
      if (!bn) return;
      PROTECTED_CLIENT_NODE_KEYS.forEach((key) => {
        if (isFilledVal(bn[key]) && !isFilledVal(tn[key])) {
          tn[key] = JSON.parse(JSON.stringify(bn[key]));
        }
      });
    });
  }

  function buildInstantPresetProposal(presetId, config = null) {
    return buildPresetProposal(presetId, config || defaultPresetConfig(presetId, catalog), { catalog, builtins });
  }

  function frameViewportForNodes(nodes) {
    if (!nodes.length) return;
    let minX = Infinity;
    let minY = Infinity;
    let maxX = -Infinity;
    let maxY = -Infinity;
    nodes.forEach((n) => {
      const w = defaultNodeWidth(n.type) || 360;
      const h = 300;
      const x = Number(n.x || 0);
      const y = Number(n.y || 0);
      if (x < minX) minX = x;
      if (y < minY) minY = y;
      if (x + w > maxX) maxX = x + w;
      if (y + h > maxY) maxY = y + h;
    });
    const bw = Math.max(360, scrollBoard.clientWidth - 80);
    const bh = Math.max(280, scrollBoard.clientHeight - 110);
    const contentW = Math.max(120, maxX - minX);
    const contentH = Math.max(120, maxY - minY);
    const nextScale = Math.max(0.45, Math.min(1.05, Math.min(bw / contentW, bh / contentH)));
    state.scale = +nextScale.toFixed(2);
    scrollBoard.scrollLeft = 0;
    scrollBoard.scrollTop = 0;
    state.panX = Math.round(42 - minX * state.scale);
    state.panY = Math.round(64 - minY * state.scale);
    applyTransform();
  }

  function animateFreshEdges() {
    if (!animatingEdgeIds.size) return;
    edgeSvg.querySelectorAll("g.pc-wire[data-edge-id]").forEach((gEl) => {
      const eid = gEl.getAttribute("data-edge-id");
      if (!animatingEdgeIds.has(eid)) return;
      animatingEdgeIds.delete(eid);
      const line = gEl.querySelector(".pc-wire-line");
      if (!line) return;
      let totalLen = 320;
      try {
        if (typeof line.getTotalLength === "function") {
          totalLen = Math.max(60, Math.ceil(line.getTotalLength()));
        }
      } catch {}
      line.style.setProperty("--wire-len", `${totalLen}`);
      line.classList.add("is-drawing");
      const t = setTimeout(() => {
        line.classList.remove("is-drawing");
        line.style.removeProperty("--wire-len");
      }, 520);
      animTimers.push(t);
    });
  }

  async function materializeProposal(proposal) {
    if (!proposal || !Array.isArray(proposal.nodes) || !proposal.nodes.length) {
      toast("当前方案节点为空，请重新生成方案");
      return;
    }
    clearAnimTimers();

    const mode = getActiveMode();
    const isRefactor = Boolean(proposal.isRefactor || mode === "refactor_saved" || mode === "refactor_current");

    // If refactoring a saved canvas from the initial onboarding dialog, hydrate that canvas doc first!
    if (isRefactor && (mode === "refactor_saved" || (proposal.targetDocId && !state.docId))) {
      let docToLoad = targetSavedDoc?.rawDoc || null;
      const wantedId = proposal.targetDocId || targetSavedDoc?.id || "";
      if (!docToLoad && wantedId) {
        try {
          const got = await api("GET", `/api/docs/canvas/${encodeURIComponent(wantedId)}`);
          docToLoad = got?.doc || null;
        } catch {}
      }
      if (docToLoad && typeof loadDocObj === "function") {
        loadDocObj(docToLoad);
        if (typeof hydrateLoadedCanvasRuntime === "function") {
          hydrateLoadedCanvasRuntime();
        }
      }
      targetSavedDoc = null;
    } else if (!isRefactor) {
      // Creating a brand-new workflow: archive dirty previous doc if any, then isolate all IDs & batch/run state (#392)!
      if (state.dirty && state.docId && typeof saveCanvas === "function") {
        await saveCanvas({ silent: true, auto: true });
      }
      state.docId = "";
      state.outputRelDir = "";
      state.outputDir = "";
      state.activeBatchId = "";
      state.executed = false;
      if (typeof resetCanvasRuntimeScope === "function") {
        resetCanvasRuntimeScope();
      }
      forceFreshOnOpenCanvas = false;
    }

    const preRefactorNodes = isRefactor && Array.isArray(state.graph?.nodes)
      ? JSON.parse(JSON.stringify(state.graph.nodes))
      : [];
    const preRefactorEdges = isRefactor && Array.isArray(state.graph?.edges)
      ? JSON.parse(JSON.stringify(state.graph.edges))
      : [];
    const preSnapshot = isRefactor && preRefactorNodes.length
      ? JSON.stringify({ name: state.name, graph: { format: 2, nodes: preRefactorNodes, edges: preRefactorEdges } })
      : "";

    let targetGraph = normalizeGraphData({ nodes: proposal.nodes, edges: proposal.edges || [] }, catalog, recipes);
    if (isRefactor && preRefactorNodes.length) {
      preserveClientExistingNodeAssets(targetGraph.nodes, preRefactorNodes);
    }

    // If creating a fresh novel workflow and the user pre-selected a novel (+ starting chapter) or art style,
    // fetch that exact single chapter and pre-populate Node 1 (novel_book), Node 2 (novel_source), Node 3 (novel_bible), and Node 4 (novel_director) (#344, #343, #345)!
    let preboundTitleOverride = "";
    let chosenNovelHistory = null;
    if (!isRefactor && isNovelWorkflowProposal(proposal) && selectedNovelBookId) {
      const chosenBook = (novelBooksList || []).find((b) => b.id === selectedNovelBookId)
        || novelBookSegCache.get(selectedNovelBookId)?.book
        || null;
      chosenNovelHistory = chosenBook?.history || null;
      try {
        const sliceReq = selectedNovelSegIndex >= 0
          ? { mode: "segments", segmentStart: selectedNovelSegIndex, segmentEnd: selectedNovelSegIndex }
          : { mode: "opening" };
        const [sliceRes, hydratedBible] = await Promise.all([
          api("POST", `/api/canvas/novel/books/${encodeURIComponent(selectedNovelBookId)}/slice`, sliceReq),
          resolveRealBibleForBook(selectedNovelBookId, chosenBook?.title || "", chosenNovelHistory),
        ]);
        const bookTitle = String(chosenBook?.title || "").trim();
        const resolvedChapterSeq = parseChapterSeqFromSlice(sliceRes, 1);
        const resolvedProjectId = String(hydratedBible?.projectId || chosenNovelHistory?.projectId || "").trim();
        const resolvedEraSpec = String(hydratedBible?.eraSpec || chosenNovelHistory?.eraSpec || "").trim();
        const resolvedPov = String(hydratedBible?.narrativePov || chosenNovelHistory?.narrativePov || "").trim();

        const applyBookFields = (n) => {
          n.bookId = selectedNovelBookId;
          if (bookTitle) n.novelTitle = bookTitle;
          n.projectId = resolvedProjectId;
          n.chapterSeq = resolvedChapterSeq;
          n.chapterId = `ch_${resolvedChapterSeq}`;
          if (chosenBook) {
            n.bookTotalRunes = Number(chosenBook.totalRunes || 0);
            n.bookSegmentCount = Number(chosenBook.segmentCount || 0);
            n.bookStructureKind = String(chosenBook.structureKind || "");
          }
          if (sliceRes) {
            if (sliceRes.sliceMode) n.sliceMode = String(sliceRes.sliceMode);
            if (Number.isFinite(Number(sliceRes.segmentStart)) && Number(sliceRes.segmentStart) >= 0) {
              n.sliceSegmentStart = Number(sliceRes.segmentStart);
            }
            if (Number.isFinite(Number(sliceRes.segmentEnd)) && Number(sliceRes.segmentEnd) >= 0) {
              n.sliceSegmentEnd = Number(sliceRes.segmentEnd);
            }
            n.sliceStartRune = Number(sliceRes.startRune || 0);
            n.sliceEndRune = Number(sliceRes.endRune || 0);
            n.sliceLabel = String(sliceRes.label || "");
          }
        };
        targetGraph.nodes.forEach((n) => {
          if (n.type === "novel_book") {
            applyBookFields(n);
            n.eraSpec = resolvedEraSpec;
          } else if (n.type === "novel_source") {
            applyBookFields(n);
            if (resolvedPov) n.narrativePov = resolvedPov;
            // Wipe hardcoded demo template episodes (《烬雪断簪录》) completely (#346)!
            n.episodes = [];
            n.aiPacingReason = "";
            n.aiStoryCore = "";
            n.lastAnalyzedTextSig = "";
            n.previousContext = "";
            n.incrementalBible = Boolean(hydratedBible);
            if (sliceRes?.text) {
              n.novelText = String(sliceRes.text);
              n.splitMode = "episodes";
            }
          } else if (n.type === "novel_bible") {
            applyBookBibleHydration(n, bookTitle, hydratedBible, {
              projectId: resolvedProjectId,
              eraSpec: resolvedEraSpec,
              narrativePov: resolvedPov,
              overrideStyle: String(selectedNovelStyle || chosenNovelHistory?.style || "").trim(),
              chapterText: String(sliceRes?.text || ""),
            });
          }
        });
        if (bookTitle) {
          const shortCh = String(sliceRes?.label || "").split("（")[0].trim().slice(0, 12);
          preboundTitleOverride = shortCh ? `${bookTitle}·${shortCh}` : `${bookTitle}·第${resolvedChapterSeq}章`;
        }
      } catch (e) {
        toast(e?.message || "载入所选小说章节失败，已按空模板创建工作流");
      }
    }

    // Apply auto-inherited previous-chapter style OR user's manual style override cleanly to Node 3 & Node 4 (#345)
    const finalNovelStyle = (!isRefactor && isNovelWorkflowProposal(proposal))
      ? String(selectedNovelStyle || chosenNovelHistory?.style || "").trim()
      : "";
    if (finalNovelStyle) {
      targetGraph.nodes.forEach((n) => {
        if (n.type === "novel_bible") {
          n.style = finalNovelStyle;
          n.styleUserPicked = true;
        } else if (n.type === "novel_director") {
          n.style1 = finalNovelStyle;
          n.styleUserPicked = true;
        }
      });
    }

    const isSpecialBatch = targetGraph.nodes.some((n) => n.type === "novel_director" || n.type === "novel_video" || n.type === "batch_runner");
    if (!isSpecialBatch && !isRefactor) {
      targetGraph = ensurePostNode(targetGraph);
    }

    // Ensure clean left-to-right non-overlapping layout (#338).
    if (typeof layoutNodesInTopologicalColumns === "function" && targetGraph.nodes.length > 1) {
      const byId = new Map(targetGraph.nodes.map((n) => [n.id, n]));
      let needsRelayout = false;
      for (let i = 0; i < targetGraph.nodes.length && !needsRelayout; i++) {
        for (let j = i + 1; j < targetGraph.nodes.length; j++) {
          const dx = Math.abs(Number(targetGraph.nodes[i].x || 0) - Number(targetGraph.nodes[j].x || 0));
          const dy = Math.abs(Number(targetGraph.nodes[i].y || 0) - Number(targetGraph.nodes[j].y || 0));
          if (dx < 240 && dy < 160) {
            needsRelayout = true;
            break;
          }
        }
      }
      if (!needsRelayout) {
        for (const e of targetGraph.edges || []) {
          const fn = byId.get(e.from);
          const tn = byId.get(e.to);
          if (fn && tn && Number(fn.x || 0) + 100 > Number(tn.x || 0)) {
            needsRelayout = true;
            break;
          }
        }
      }
      if (needsRelayout) {
        layoutNodesInTopologicalColumns(targetGraph.nodes, targetGraph.edges || []);
      }
    }

    const orderedNodes = sortNodesTopologically(targetGraph.nodes, targetGraph.edges);
    const allEdges = targetGraph.edges || [];

    // Update activeBatchId strictly from nodes on this canvas; clear stale batchId from prior canvases (#392).
    const batchOwner = orderedNodes.find((n) => (n.type === "novel_director" || n.type === "batch_runner") && n.batchId);
    state.activeBatchId = batchOwner?.batchId || "";

    const nextTitle = cleanCanvasTitleCandidate(preboundTitleOverride || proposal.title || "", 26)
      || String(preboundTitleOverride || proposal.title || "").trim();
    if (!isRefactor || !state.name || state.name === "未命名画布") {
      if (nextTitle && nextTitle !== "未命名画布") {
        state.name = nextTitle;
        state.nameManual = false;
      }
    }
    if (finalNovelStyle) {
      const stObj = findStyleObjById(finalNovelStyle);
      const customRec = normalizeRecommendedStyles([{
        id: finalNovelStyle,
        name: stObj ? resourceName(stObj) : finalNovelStyle,
        reason: selectedNovelStyleSource === "inherited" ? "已自动沿用该书前序章节画风" : "用户创建前手动指定画风",
      }], catalog);
      if (customRec.length) {
        state.assistantRecommendedStyles = customRec;
        state.assistantRecBarDismissed = false;
      }
    } else if (proposal.recommendedStyles) {
      const recs = normalizeRecommendedStyles(proposal.recommendedStyles, catalog);
      if (recs.length) {
        state.assistantRecommendedStyles = recs;
        state.assistantRecBarDismissed = false;
      }
    }
    state.activePanel = "";
    state.selectedEdgeId = "";
    state.connectFrom = "";

    const baseNodeIdSet = new Set(preRefactorNodes.map((n) => n.id));
    const baseEdgePairSet = new Set(preRefactorEdges.map((e) => `${e.from}->${e.to}`));
    const newlyAddedNodes = isRefactor
      ? orderedNodes.filter((n) => !baseNodeIdSet.has(n.id))
      : orderedNodes;
    state.selectedId = newlyAddedNodes[0]?.id || orderedNodes[0]?.id || "";

    const commitRefactorHistoryAndAutoSave = () => {
      if (isRefactor && preSnapshot) {
        const finalSnap = JSON.stringify({ name: state.name, graph: state.graph });
        if (finalSnap !== preSnapshot) {
          state.undoStack.push(preSnapshot);
          if (state.undoStack.length > 40) state.undoStack.shift();
          state.redoStack = [];
          state.lastSnapshot = finalSnap;
          state.dirty = true;
        }
        if (state.docId && typeof saveCanvas === "function") {
          void saveCanvas({ silent: true, auto: true });
        }
      } else {
        state.undoStack = [];
        state.redoStack = [];
        state.lastSnapshot = JSON.stringify({ name: state.name, graph: state.graph });
        state.dirty = true;
      }
      updateStatusAndSummaries();
    };

    const reducedMotion = Boolean(window.matchMedia?.("(prefers-reduced-motion: reduce)")?.matches);
    if (reducedMotion || (isRefactor && newlyAddedNodes.length === 0)) {
      state.onboardingActive = false;
      state.materializing = false;
      state.graph = { format: 2, nodes: orderedNodes, edges: allEdges };
      overlayHost.classList.add("hidden");
      renderWorkspace();
      commitRefactorHistoryAndAutoSave();
      setTimeout(() => {
        fitView();
        const highlightIds = Array.isArray(proposal.updatedNodeIds) ? proposal.updatedNodeIds : [];
        highlightIds.forEach((uid) => {
          const card = Array.from(nodesLayer.children).find((c) => c.dataset?.card === String(uid));
          if (card && !reducedMotion) {
            card.classList.add("is-entry-pulse");
            setTimeout(() => card.classList.remove("is-entry-pulse"), 1300);
          }
        });
      }, 20);
      toast(isRefactor
        ? `✨ 已无损更新「${state.name}」工作流（可按 Ctrl+Z 撤回）`
        : `✨ 已创建「${state.name}」工作流（共 ${orderedNodes.length} 个节点）`);
      if (!isRefactor && isNovelWorkflowProposal(proposal) && selectedNovelBookId && novelExecutionMode === "ai_autopilot" && novelPromo?.startNovelMultiChapterAutopilot) {
        const s0 = Math.max(0, selectedNovelSegIndex);
        const s1 = Math.max(s0, selectedNovelSegEndIndex);
        void novelPromo.startNovelMultiChapterAutopilot({
          bookId: selectedNovelBookId,
          segmentStart: s0,
          segmentEnd: s1,
          style: finalNovelStyle,
          autoCharacterRefs: true,
          autoDesignVoices: true,
          openTheater: false,
        });
      }
      return;
    }

    // Choreographed materialization:
    // - For fresh canvas: stagger all nodes & wires left-to-right.
    // - For refactor: keep existing nodes anchored on stage immediately, and smoothly materialize ONLY newly added nodes & wires!
    state.materializing = true;
    const cardEl = overlayHost.querySelector(".pc-architect-card");
    if (cardEl) cardEl.classList.add("is-closing");
    overlayHost.classList.add("is-closing");

    const tStart = setTimeout(() => {
      state.onboardingActive = false;
      overlayHost.classList.add("hidden");
      overlayHost.classList.remove("is-closing");

      const anchoredNodes = isRefactor ? orderedNodes.filter((n) => baseNodeIdSet.has(n.id)) : [];
      const placedNodeIds = new Set(anchoredNodes.map((n) => n.id));
      const anchoredEdges = isRefactor
        ? allEdges.filter((e) => placedNodeIds.has(e.from) && placedNodeIds.has(e.to) && baseEdgePairSet.has(`${e.from}->${e.to}`))
        : [];
      const placedEdgeIds = new Set(anchoredEdges.map((e) => e.id));

      state.graph = { format: 2, nodes: [...anchoredNodes], edges: [...anchoredEdges] };
      clear(nodesLayer);
      while (edgeSvg.firstChild) edgeSvg.removeChild(edgeSvg.firstChild);
      frameViewportForNodes(orderedNodes);

      anchoredNodes.forEach((an) => {
        try {
          const c = renderNodeCard(an, false);
          if (c) nodesLayer.appendChild(c);
        } catch (err) {
          console.error("[architect] render anchored node failed:", an, err);
        }
      });
      if (anchoredEdges.length) {
        drawEdges();
        updatePortsHighlight();
      }

      materializeBanner.textContent = isRefactor
        ? `✨ 正在为「${state.name}」增补节点 (0/${newlyAddedNodes.length})…`
        : `✨ 正在铺设「${state.name}」工作流 (0/${newlyAddedNodes.length})…`;
      materializeBanner.classList.remove("hidden");

      const stepDelayMs = 185;
      newlyAddedNodes.forEach((node, idx) => {
        const timer = setTimeout(() => {
          materializeBanner.textContent = isRefactor
            ? `✨ 正在接入新节点 (${idx + 1}/${newlyAddedNodes.length})：${nodeShortName(node)}`
            : `✨ 正在铺设节点 (${idx + 1}/${newlyAddedNodes.length})：${nodeShortName(node)}`;

          let domCard = null;
          try {
            state.graph.nodes.push(node);
            domCard = renderNodeCard(node, false);
          } catch (err) {
            console.error("[architect] materialize renderNodeCard failed:", node, err);
          }
          if (!domCard) return;

          domCard.classList.add("is-materializing");
          nodesLayer.appendChild(domCard);
          placedNodeIds.add(node.id);
          animatingNodeIds.add(node.id);

          const rmCls = setTimeout(() => {
            domCard.classList.remove("is-materializing");
            animatingNodeIds.delete(node.id);
          }, 520);
          animTimers.push(rmCls);

          let addedWire = false;
          allEdges.forEach((edge) => {
            if (placedEdgeIds.has(edge.id)) return;
            if (placedNodeIds.has(edge.from) && placedNodeIds.has(edge.to)) {
              placedEdgeIds.add(edge.id);
              animatingEdgeIds.add(edge.id);
              state.graph.edges.push(edge);
              addedWire = true;
            }
          });
          if (addedWire) {
            requestAnimationFrame(() => {
              drawEdges();
              animateFreshEdges();
              updatePortsHighlight();
            });
          } else {
            updatePortsHighlight();
          }
        }, idx * stepDelayMs);
        animTimers.push(timer);
      });

      const finishDelay = newlyAddedNodes.length * stepDelayMs + 340;
      const tDone = setTimeout(() => {
        state.graph = { format: 2, nodes: orderedNodes, edges: allEdges };
        state.materializing = false;
        materializeBanner.classList.add("hidden");
        renderWorkspace();
        fitView();

        const focusTargetId = newlyAddedNodes[0]?.id || orderedNodes[0]?.id;
        const focusCard = focusTargetId
          ? Array.from(nodesLayer.children).find((c) => c.dataset?.card === String(focusTargetId))
          : null;
        if (focusCard) {
          focusCard.classList.add("is-entry-pulse");
          const tPulse = setTimeout(() => focusCard.classList.remove("is-entry-pulse"), 1300);
          animTimers.push(tPulse);
        }

        commitRefactorHistoryAndAutoSave();
        toast(isRefactor
          ? `✨ 已为「${state.name}」无损接入 ${newlyAddedNodes.length} 个新节点（按 Ctrl+Z 可撤回）`
          : `✨ 「${state.name}」工作流搭建完成（共 ${orderedNodes.length} 个节点）`);
        if (!isRefactor && isNovelWorkflowProposal(proposal) && selectedNovelBookId && novelExecutionMode === "ai_autopilot" && novelPromo?.startNovelMultiChapterAutopilot) {
          const s0 = Math.max(0, selectedNovelSegIndex);
          const s1 = Math.max(s0, selectedNovelSegEndIndex);
          void novelPromo.startNovelMultiChapterAutopilot({
            bookId: selectedNovelBookId,
            segmentStart: s0,
            segmentEnd: s1,
            style: finalNovelStyle,
            autoCharacterRefs: true,
            autoDesignVoices: true,
            openTheater: false,
          });
        }
      }, finishDelay);
      animTimers.push(tDone);
    }, 190);
    animTimers.push(tStart);
  }

  async function submitUserTurn(rawText, { skipPushUserBubble = false, forceFresh = false } = {}) {
    ensureArchitectState();
    const att = state.architectAttachment && state.architectAttachment.script ? state.architectAttachment : null;
    const text = String(rawText || "").trim();
    if ((!text && !att) || state.architectBusy) return;

    if (text === "不改旧画布，直接新建一套全新工作流") {
      targetSavedDoc = null;
      forceFreshNextTurn = true;
    }

    const displayText = text || "请基于附件中的口播稿，为我策划一套小红书图文流程";
    let apiContent = displayText;
    if (att) {
      const snippet = String(att.script || "").trim().slice(0, 3000);
      const titleLine = att.title ? `原视频标题：${att.title}\n` : "";
      const hookLine = att.hook ? `开场钩子：${att.hook}\n` : "";
      apiContent = `${displayText}\n\n【附件：视频口播稿】\n${titleLine}${hookLine}口播内容：\n${snippet}`;
      state.architectAttachment = null;
      forceFresh = true;
    }

    showSavedDocsView = false;
    state.architectDraft = "";
    state.assistantPrompt = displayText;
    if (!skipPushUserBubble) {
      state.architectMessages.push({
        id: "m_" + Math.random().toString(36).slice(2, 8),
        role: "user",
        content: displayText,
        apiContent,
        attachment: att ? { title: att.title || "视频口播稿", charCount: String(att.script || "").trim().length } : null,
      });
    }
    state.architectBusy = true;
    paint();

    try {
      const apiMsgs = state.architectMessages.map((m) => ({
        role: m.role,
        content: m.apiContent || m.content,
      }));
      const existingGraph = (forceFresh || forceFreshNextTurn) ? null : getActiveExistingGraphPayload();
      const isFreshNew = !existingGraph || !existingGraph.nodes?.length;
      const res = await api("POST", "/api/canvas/architect", {
        messages: apiMsgs,
        modelRef: state.assistantModelRef || modRes?.sceneModels?.canvas || modRes?.defaultTextModel || "",
        existingGraph,
        forceFresh: Boolean(forceFresh || forceFreshNextTurn || forceFreshOnOpenCanvas),
        usePresetRouter: isFreshNew && !att,
      });
      forceFreshNextTurn = false;

      // If backend automatically matched one of the user's saved canvases from natural language,
      // bind `targetSavedDoc` immediately so the banner & confirmation materialize into that saved doc!
      if (res?.matchedSavedDoc?.id && !targetSavedDoc && !(state.graph?.nodes?.length)) {
        try {
          const got = await api("GET", `/api/docs/canvas/${encodeURIComponent(res.matchedSavedDoc.id)}`);
          if (got?.doc) {
            const rawData = typeof got.doc.data === "string" ? JSON.parse(got.doc.data) : (got.doc.data || {});
            targetSavedDoc = {
              id: got.doc.id,
              name: got.doc.name || res.matchedSavedDoc.name || got.doc.id,
              updatedAt: got.doc.updatedAt,
              rawDoc: got.doc,
              graph: normalizeGraphData(rawData, catalog, recipes),
            };
          }
        } catch {}
      }

      const isDegraded = Boolean(res?.degraded);
      const aiError = String(res?.aiError || "").trim();
      if (isDegraded) {
        toast(`⚠️ AI 接口调用失败，已暂用本地基础方案：${(aiError || "请检查模型配置或稍后重试").slice(0, 80)}`);
      }
      let finalProposal = res?.proposal || null;
      if (!finalProposal && res?.routedPreset?.presetId) {
        finalProposal = buildInstantPresetProposal(res.routedPreset.presetId, res.routedPreset.config || {});
        if (res.routedPreset.fill) {
          applySlotFillToProposal(finalProposal, res.routedPreset.fill);
          finalProposal._slotFilled = true;
        }
      }
      state.architectMessages.push({
        id: "m_" + Math.random().toString(36).slice(2, 8),
        role: "assistant",
        status: res?.status || (finalProposal ? "ready" : "clarify"),
        content: String(res?.reply || "").trim() || "我已整理好思路，请查看下方方案：",
        quickOptions: Array.isArray(res?.quickOptions) ? res.quickOptions : [],
        candidateDocs: Array.isArray(res?.candidateDocs) ? res.candidateDocs : [],
        pendingUserPrompt: text,
        proposal: finalProposal,
        degraded: isDegraded,
        aiError,
        fallbackReason: String(res?.fallbackReason || "").trim(),
        retryText: isDegraded ? text : "",
      });
    } catch (e) {
      state.architectMessages.push({
        id: "m_" + Math.random().toString(36).slice(2, 8),
        role: "assistant",
        status: "clarify",
        content: `请求 AI 架构师遇到问题（${e?.message || "连接异常"}）。你可以重试、切换下方文字模型，或直接点选快捷建议。`,
        quickOptions: ["重试刚才的想法"],
        retryText: text,
      });
    } finally {
      state.architectBusy = false;
      paint({ scrollToBottom: true });
    }
  }

  let presetFillBusy = false;
  let assetKitsListCache = null;
  const assetKitDetailsCache = new Map();

  async function loadAssetKitsSummary() {
    if (Array.isArray(assetKitsListCache)) return assetKitsListCache;
    try {
      const res = await api("GET", "/api/asset-kits");
      assetKitsListCache = Array.isArray(res?.items) ? res.items : [];
    } catch {
      assetKitsListCache = [];
    }
    return assetKitsListCache;
  }

  async function loadAssetKitDetail(kitId) {
    if (!kitId) return null;
    if (assetKitDetailsCache.has(kitId)) return assetKitDetailsCache.get(kitId);
    try {
      const res = await api("GET", `/api/asset-kits/${encodeURIComponent(kitId)}`);
      if (res?.kit) assetKitDetailsCache.set(kitId, res.kit);
      return res?.kit || null;
    } catch {
      return null;
    }
  }

  function applyAssetKitToProposal(proposal, cfg) {
    const kitId = String(cfg?.assetKitId || "").trim();
    if (!kitId) return;
    const kit = assetKitDetailsCache.get(kitId);
    if (!kit) return;
    const selIds = Array.isArray(cfg?.selectedCharIds) ? cfg.selectedCharIds : [];
    const chosenChars = (kit.characters || []).filter((c) => selIds.includes(c.id));
    if (kit.defaultStyleId) {
      for (const n of (proposal.nodes || [])) {
        if (n.type === "parameters" && n.fields) {
          n.fields.style1 = [kit.defaultStyleId];
        } else if (n.type === "batch_runner" || n.type === "novel_director") {
          n.style1 = kit.defaultStyleId;
        }
      }
    }
    if (chosenChars.length > 0) {
      const refNodes = (proposal.nodes || []).filter((n) => n.type === "reference");
      chosenChars.forEach((ch, idx) => {
        const rn = refNodes[idx];
        if (!rn) return;
        const looks = Array.isArray(ch.looks) ? ch.looks : [];
        const activeLook = looks.find((l) => l.id === ch.activeLookId) || looks[0];
        const img = activeLook?.refSpecs?.[0]?.path || activeLook?.refSpecs?.[0]?.localPath || ch.refSpecs?.[0]?.path || ch.refSpecs?.[0]?.localPath || "";
        const app = activeLook?.appearance || ch.appearance || "";
        rn.title = `第1步 · ${ch.name} 角色定妆`;
        rn.sourceMode = "generate";
        rn.defaultRole = "角色长相";
        rn.portraitView = "three_view";
        rn.defaultNote = app;
        rn.style = activeLook?.styleId || kit.defaultStyleId || rn.style || "";
        rn.sourceAssetRef = { kitId: kit.id, kind: "character", itemId: ch.id, lookId: activeLook?.id || "" };
        if (img) {
          const refObj = { path: img, thumb: img, label: `${ch.name}定妆照`, role: "角色长相", note: app, source: "local" };
          rn.refs = [refObj];
          rn.candidates = [refObj];
        }
      });
    }
  }

  async function fillAndMaterializePreset(proposal, topicInputEl = null) {
    if (!proposal || presetFillBusy || state.architectBusy) return;
    const cfg = proposal.presetConfig || {};
    const rawTopic = String(cfg.topic || "").trim();
    const fissionDirLabels = {
      seasons: "四季/时辰变换",
      angles: "景别/视角变换",
      scenes: "同系新场景延展",
      moods: "光影/情绪变体",
      ecommerce: "电商多场景卖点",
      custom: "自定义方向",
    };
    const isFissionPreset = proposal.presetId === "image_fission";
    const fissionDirId = String(cfg.fissionDirection || "seasons");
    const fissionDirLabel = fissionDirLabels[fissionDirId] || fissionDirId;
    const topic = rawTopic || (isFissionPreset && fissionDirId !== "custom" ? fissionDirLabel : "");
    if (!topic) {
      toast(isFissionPreset
        ? "请先在上方填写自定义裂变方向，或直接点「铺设空白框架」进入画布配置"
        : "请先在上方填入一个主题，再点「AI 填充」；或直接点「铺设空白框架」自己填写");
      if (topicInputEl && typeof topicInputEl.focus === "function") topicInputEl.focus({ preventScroll: true });
      return;
    }
    if (cfg.assetKitId) await loadAssetKitDetail(cfg.assetKitId);
    const fresh = buildInstantPresetProposal(proposal.presetId, { ...cfg, topic: rawTopic });
    Object.assign(proposal, fresh);
    proposal.presetConfig = {
      ...(proposal.presetConfig || {}),
      assetKitId: cfg.assetKitId || "",
      selectedCharIds: cfg.selectedCharIds || [],
      sourceContent: cfg.sourceContent || "",
      sourceArticleTitle: cfg.sourceArticleTitle || "",
      sourceArticlePath: cfg.sourceArticlePath || "",
    };
    let effectiveTopic = isFissionPreset
      ? (rawTopic ? `裂变方向：${fissionDirLabel}；补充要求：${rawTopic}` : `裂变方向：${fissionDirLabel}`)
      : topic;
    if (cfg.assetKitId && Array.isArray(cfg.selectedCharIds) && cfg.selectedCharIds.length > 0) {
      const kit = assetKitDetailsCache.get(cfg.assetKitId);
      const chosen = (kit?.characters || []).filter((c) => cfg.selectedCharIds.includes(c.id));
      if (chosen.length > 0) {
        const roster = chosen.map((c) => `${c.name}（${c.appearance || c.roleTag || ""}）`).join("；");
        effectiveTopic = `${effectiveTopic}\n【必须使用以下已锁定出场角色（勿改名）】：${roster}`;
      }
    }
    presetFillBusy = true;
    paint();
    try {
      const res = await api("POST", "/api/canvas/architect/fill", {
        presetId: proposal.presetId,
        topic: effectiveTopic,
        sourceContent: String(cfg.sourceContent || "").trim() || undefined,
        characterCount: Number(cfg.characterCount || 0),
        pageCount: proposal.presetId === "wallpaper_suite" ? 1 : Number(cfg.pageCount || 1),
        ratio: String(cfg.ratio || "3:4"),
        platform: String(cfg.platform || "xiaohongshu"),
        layouts: Array.isArray(cfg.layouts) && cfg.layouts.length ? cfg.layouts : undefined,
        modelRef: state.assistantModelRef || modRes?.sceneModels?.canvas || modRes?.defaultTextModel || "",
      });
      if (res?.fill) {
        applySlotFillToProposal(proposal, res.fill);
      }
      applyAssetKitToProposal(proposal, proposal.presetConfig);
      if (res?.degraded) {
        toast("AI 填词暂不可用，已为你铺设完整空白骨架，可直接手动填写");
      } else if (proposal.presetId === "wallpaper_suite") {
        toast("✓ AI 已润色单张主图主题，正在铺设五端同图适配工作流…");
      } else if (isFissionPreset) {
        toast("✓ AI 已规划好裂变分镜，正在铺设图片裂变工作流…");
      } else {
        toast("✓ AI 已填好人设与分镜，正在铺设工作流…");
      }
    } catch (err) {
      applyAssetKitToProposal(proposal, proposal.presetConfig);
      toast(`AI 填词未完成（${(err?.message || "连接异常").slice(0, 50)}），已为你铺设空白骨架`);
    } finally {
      presetFillBusy = false;
      paint();
    }
    await materializeProposal(proposal);
  }

  function handlePresetClick(preset) {
    ensureArchitectState();
    showSavedDocsView = false;
    targetSavedDoc = null;
    if (state.graph?.nodes?.length > 0) {
      forceFreshOnOpenCanvas = true;
    }
    const proposal = buildInstantPresetProposal(preset.id);
    const intro = preset.id === "novel_promo"
      ? "小说导入与拆章已统一迁移到「文章」工作台！推荐直接从文章选章进入精简 3 节点画布，或点下方直接导入新小说。"
      : (preset.id === "wallpaper_suite"
          ? `已为你准备好「${preset.title}」确定性蓝图（当前 ${proposal.nodes.length} 节点）。先 1K 试样定稿 1 张主图，再严格保持同一张壁纸画面无缝延展五端不同尺寸（绝不换主题）。`
          : (preset.id === "image_fission"
              ? `已为你准备好「${preset.title}」确定性蓝图（当前 ${proposal.nodes.length} 节点）。上传 1 张源图并指定裂变方向，即可批量裂变多张同主题不同画面，还能自由衔接壁纸五件套。`
              : `已为你准备好「${preset.title}」确定性蓝图（当前 ${proposal.nodes.length} 节点）。在下方填好主题并微调角色数/页数/比例，点「✨ AI 填充人设与分镜并创建」或直接铺设空白框架即可。`));
    state.architectMessages = [
      {
        id: "m_" + Math.random().toString(36).slice(2, 8),
        role: "user",
        content: `我想创建「${preset.title}」`,
      },
      {
        id: "m_" + Math.random().toString(36).slice(2, 8),
        role: "assistant",
        status: "ready",
        content: intro,
        quickOptions: [],
        proposal,
      },
    ];
    paint({ scrollToBottom: true });
  }

  function renderProposalBlueprintCard(proposal) {
    const nodes = Array.isArray(proposal.nodes) ? proposal.nodes : [];
    const edges = Array.isArray(proposal.edges) ? proposal.edges : [];
    const previews = Array.isArray(proposal.nodePreview) && proposal.nodePreview.length
      ? proposal.nodePreview
      : nodes.map((n, i) => ({ id: n.id || `n_${i}`, type: n.type, label: nodeShortName(n), detail: "" }));
    const recs = normalizeRecommendedStyles(proposal.recommendedStyles, catalog);
    const isRefactor = Boolean(proposal.isRefactor || getActiveMode() !== "new");
    const showNovelPicker = !isRefactor && isNovelWorkflowProposal(proposal);
    const defaultNovelStyleId = String(
      nodes.find((n) => n.type === "novel_bible")?.style
      || nodes.find((n) => n.type === "novel_director")?.style1
      || recs[0]?.id
      || ""
    ).trim();
    const activeNovelStyleId = showNovelPicker ? (selectedNovelStyle || defaultNovelStyleId) : "";

    const wfBadgeLabel = isRefactor
      ? "🛠 无损整改方案"
      : (proposal.workflowType === "novel_promo"
          ? "📖 小说漫剧流水线"
          : (proposal.workflowType === "xhs_batch" ? "📕 批量内容工厂" : "🎛️ 定制节点工作流"));

    const chainEl = el("div", { class: "pc-architect-chain", role: "list", "aria-label": "工作流节点链路预览" });
    previews.forEach((np, idx) => {
      if (idx > 0) {
        chainEl.appendChild(el("span", { class: "pc-architect-chain-arrow", "aria-hidden": "true" }, "→"));
      }
      const diffSt = np.diffStatus || "";
      let diffTag = null;
      if (isRefactor && diffSt) {
        const lbl = diffSt === "added" ? "✦ 新增" : (diffSt === "updated" ? "已调整" : "保留");
        diffTag = el("span", { class: `pc-architect-diff-tag is-${diffSt}` }, lbl);
      }
      let pillDetail = np.detail || "";
      if (showNovelPicker && np.type === "novel_bible" && activeNovelStyleId) {
        pillDetail = `统一锁定人物三视图与专属声线 · 画风 ${formatStyleDisplayLabel(activeNovelStyleId)}`;
      }
      chainEl.appendChild(el("div", {
        class: "pc-architect-node-pill" + (diffSt ? ` is-${diffSt}` : ""),
        role: "listitem",
      },
        el("div", { class: "row", style: { gap: "5px", alignItems: "center", width: "100%" } },
          el("span", { class: "pc-architect-node-step mono" }, String(idx + 1)),
          el("strong", { style: { minWidth: "0", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" } }, np.label || np.type),
          diffTag
        ),
        pillDetail ? el("small", { class: "muted" }, pillDetail) : null
      ));
    });

    const displayRecs = (showNovelPicker && activeNovelStyleId)
      ? normalizeRecommendedStyles([{ id: activeNovelStyleId, name: formatStyleDisplayLabel(activeNovelStyleId) }], catalog)
      : recs;

    const catalogStyles = Array.isArray(catalog?.styles) ? catalog.styles : [];
    const applyProposalStylePick = (pickedId, slotIdx = 0) => {
      const code = String(pickedId || "").trim();
      if (!code) return;
      const stObj = findStyleObjById(code);
      const nextRec = {
        id: code,
        name: stObj ? resourceName(stObj) : code,
        image: stObj?.image || "",
        reason: "用户创建前手动指定画风",
      };
      if (proposal.presetConfig && Array.isArray(proposal.presetConfig.styleIds)) {
        const nextIds = [...proposal.presetConfig.styleIds];
        if (proposal.presetId === "style_matrix") {
          nextIds[slotIdx] = code;
        } else {
          nextIds[0] = code;
        }
        proposal.presetConfig.styleIds = nextIds;
      }
      const prevRecs = Array.isArray(proposal.recommendedStyles) ? proposal.recommendedStyles : [];
      if (proposal.presetId === "style_matrix" && prevRecs.length > slotIdx) {
        const cp = [...prevRecs];
        cp[slotIdx] = nextRec;
        proposal.recommendedStyles = cp;
      } else {
        const restRecs = prevRecs.filter((r) => String(r?.id || r || "").trim().toUpperCase() !== code.toUpperCase());
        proposal.recommendedStyles = [nextRec, ...restRecs];
      }
      nodes.forEach((n) => {
        if (n.type === "batch_runner" || n.type === "generate" || n.type === "novel_director") {
          n.style1 = code;
          n.styleUserPicked = true;
        } else if (n.type === "novel_bible") {
          n.style = code;
          n.styleUserPicked = true;
        } else if (n.type === "parameters" && n.fields) {
          const arr = Array.isArray(n.fields.style1) ? [...n.fields.style1] : [code];
          if (proposal.presetId === "style_matrix") {
            arr[slotIdx] = code;
          } else {
            arr[0] = code;
          }
          n.fields.style1 = arr;
        } else if (n.type === "parameter" && n.parameter === "style1") {
          if (Array.isArray(n.values) && n.values.length) {
            const first = n.values[0];
            if (typeof first === "object" && first) n.values[0] = { ...first, style1: code };
            else n.values[0] = code;
          } else {
            n.values = [code];
          }
        }
      });
      paint();
    };

    const stylesRow = (!isRefactor && !showNovelPicker && displayRecs.length)
      ? el("div", { class: "pc-architect-styles-row" },
          el("span", { class: "muted", style: { fontSize: "11.5px", flexShrink: "0" } }, "🎨 预配画风："),
          ...displayRecs.slice(0, proposal.presetId === "style_matrix" ? Math.max(2, Math.min(8, Number(proposal.presetConfig?.styleCount || displayRecs.length || 3))) : 3).map((rc, i) => el("button", {
            type: "button",
            class: "pc-architect-style-chip" + (i === 0 ? " is-primary" : ""),
            style: { cursor: "pointer" },
            title: `${rc.reason ? rc.reason + " · " : ""}点击打开画风图鉴弹窗切换画风`,
            onClick: () => {
              openResourceDialog({
                title: "选择工作流画风",
                items: catalogStyles,
                selected: rc.id || "",
                allowRandom: true,
                createKind: "style",
                empty: "",
                onPick: (picked) => applyProposalStylePick(picked, i),
              });
            },
          },
            rc.image ? el("img", { src: packImg(rc.image, 64), alt: "" }) : null,
            el("span", null, `${rc.id} ${rc.name !== rc.id ? rc.name : ""}`.trim()),
            i === 0 ? el("span", { class: "muted", style: { fontSize: "10.5px", marginLeft: "2px" } }, "切换 ▾") : null
          ))
        )
      : null;

    if (showNovelPicker && novelBooksList === null && !novelBooksLoading) {
      void ensureNovelBooksLoaded();
    }

    let novelPickerEl = null;
    if (showNovelPicker) {
      const books = Array.isArray(novelBooksList) ? novelBooksList : [];
      const selectedBook = books.find((b) => b.id === selectedNovelBookId) || null;
      const hiddenFileIn = el("input", {
        type: "file",
        accept: ".txt,.md,.markdown",
        hidden: true,
      });
      hiddenFileIn.addEventListener("change", () => {
        const f = hiddenFileIn.files?.[0];
        hiddenFileIn.value = "";
        if (f) void importNovelFileInArchitect(f);
      });

      const booksListEl = el("div", { class: "pc-architect-book-grid" });
      if (novelBooksLoading && !books.length) {
        booksListEl.appendChild(el("span", { class: "muted", style: { fontSize: "12px" } }, "正在读取本地小说书库…"));
      } else {
        books.forEach((bk) => {
          const active = bk.id === selectedNovelBookId;
          const hist = bk.history || null;
          const histMeta = hist?.style
            ? ` · 已做${hist.chapterCount || 1}章 · 画风 ${hist.style}`
            : (hist?.hasPreviousChapters ? ` · 已做${hist.chapterCount || 1}章` : "");
          booksListEl.appendChild(el("button", {
            type: "button",
            class: "pc-architect-book-chip" + (active ? " is-selected" : ""),
            onClick: () => { void selectNovelBookForInit(active ? "" : bk.id); },
          },
            el("strong", { style: { fontSize: "12px" } }, `${active ? "✓ " : "📖 "}《${bk.title}》`),
            el("span", { class: "muted mono", style: { fontSize: "10.5px" } },
              `${formatCompactRunes(bk.totalRunes)} · ${bk.segmentCount || 1}${bk.structureKind === "chapters" ? "章" : "段"}${histMeta}`
            )
          ));
        });
        booksListEl.appendChild(el("button", {
          type: "button",
          class: "pc-architect-book-chip is-skip" + (!selectedNovelBookId ? " is-selected" : ""),
          onClick: () => { void selectNovelBookForInit(""); },
        },
          el("strong", { style: { fontSize: "12px" } }, `${!selectedNovelBookId ? "✓ " : ""}暂不选书`),
          el("span", { class: "muted", style: { fontSize: "10.5px" } }, "先建空模板，进画布后再导入")
        ));
      }

      let chapterRow = null;
      let delegationRow = null;
      if (selectedBook) {
        if (selectedNovelSegLoading) {
          chapterRow = el("div", { class: "muted", style: { fontSize: "11.5px" } }, "正在读取章节目录…");
        } else if (selectedNovelSegments.length > 0) {
          const effEndIdx = selectedNovelSegEndIndex >= selectedNovelSegIndex ? selectedNovelSegEndIndex : selectedNovelSegIndex;
          const chStartSel = el("select", { class: "select select-sm", style: { flex: "1", minWidth: "160px" } },
            ...selectedNovelSegments.map((sg) => el("option", {
              value: String(sg.index),
              selected: Number(sg.index) === Number(selectedNovelSegIndex),
            }, `${sg.title}${sg.runeCount ? `（${sg.runeCount}字）` : ""}`))
          );
          const chEndSel = el("select", { class: "select select-sm", style: { flex: "1", minWidth: "160px" } },
            ...selectedNovelSegments.map((sg) => el("option", {
              value: String(sg.index),
              selected: Number(sg.index) === Number(effEndIdx),
            }, `${sg.title}${sg.runeCount ? `（${sg.runeCount}字）` : ""}`))
          );
          chStartSel.addEventListener("change", () => {
            selectedNovelSegIndex = Number(chStartSel.value);
            if (selectedNovelSegEndIndex < selectedNovelSegIndex) {
              selectedNovelSegEndIndex = selectedNovelSegIndex;
            }
            paint();
          });
          chEndSel.addEventListener("change", () => {
            selectedNovelSegEndIndex = Math.max(selectedNovelSegIndex, Number(chEndSel.value));
            if (selectedNovelSegEndIndex > selectedNovelSegIndex) {
              // Selecting multiple chapters naturally enables AI Full-Autopilot by default (#362)
              novelExecutionMode = "ai_autopilot";
            }
            paint();
          });
          const spanCnt = Math.max(1, effEndIdx - selectedNovelSegIndex + 1);
          chapterRow = el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap", paddingTop: "2px" } },
            el("span", { class: "muted", style: { fontSize: "11.5px", fontWeight: "600", flexShrink: "0" } }, "📖 章节范围："),
            el("span", { class: "muted", style: { fontSize: "11.5px" } }, "从"),
            chStartSel,
            el("span", { class: "muted", style: { fontSize: "11.5px" } }, "至"),
            chEndSel,
            el("span", { class: "badge badge-accent mono", style: { fontSize: "11px" } },
              spanCnt > 1 ? `连续 ${spanCnt} 章` : "单章"
            )
          );

          delegationRow = el("div", { class: "pc-architect-mode-grid" },
            el("button", {
              type: "button",
              class: "pc-architect-mode-card" + (novelExecutionMode !== "ai_autopilot" ? " is-selected" : ""),
              onClick: () => {
                novelExecutionMode = "step";
                paint();
              },
            },
              el("strong", { style: { fontSize: "12px" } }, `${novelExecutionMode !== "ai_autopilot" ? "✓ " : ""}🖐 进入画布分步调优`),
              el("span", { class: "muted", style: { fontSize: "10.5px", lineHeight: "1.45" } }, "适合首章精细捏脸、试听角色专属声线、逐张审校分镜")
            ),
            el("button", {
              type: "button",
              class: "pc-architect-mode-card" + (novelExecutionMode === "ai_autopilot" ? " is-selected" : ""),
              onClick: () => {
                novelExecutionMode = "ai_autopilot";
                paint();
              },
            },
              el("strong", { style: { fontSize: "12px", color: novelExecutionMode === "ai_autopilot" ? "var(--accent)" : "var(--ink)" } },
                `${novelExecutionMode === "ai_autopilot" ? "✓ " : ""}🤖 AI 全托管直出多章视频（放弃中间确认）`
              ),
              el("span", { class: "muted", style: { fontSize: "10.5px", lineHeight: "1.45" } },
                `AI 自动拆集、复用老角色定妆与配音、补新角、绘漫图并压制 ${spanCnt} 章 60fps 视频，最后集中连播检阅`
              )
            )
          );
        }
      }

      // Auto-inherited previous-chapter style bar + unified visual style picker modal (#345, #400)
      const histStyle = String(selectedBook?.history?.style || "").trim();
      const activeRec = displayRecs[0] || null;
      const activeStyleObj = findStyleObjById(activeNovelStyleId);
      const activeStyleThumb = activeStyleObj?.image || activeRec?.image || "";
      const activeStyleLabel = activeNovelStyleId ? formatStyleDisplayLabel(activeNovelStyleId) : "点击选择画风";

      const openNovelStyleModal = () => {
        openResourceDialog({
          title: "选择漫剧统一画风",
          items: catalogStyles,
          selected: activeNovelStyleId,
          allowRandom: true,
          createKind: "style",
          empty: "",
          onPick: (picked) => {
            const nextCode = String(picked || "").trim();
            if (!nextCode) return;
            selectedNovelStyle = nextCode;
            selectedNovelStyleSource = (histStyle && nextCode.toUpperCase() === histStyle.toUpperCase()) ? "inherited" : "manual";
            paint();
          },
        });
      };

      const stylePickerBtn = el("button", {
        type: "button",
        class: "btn btn-sm",
        style: {
          display: "inline-flex",
          alignItems: "center",
          gap: "7px",
          padding: "4px 10px 4px 6px",
          maxWidth: "280px",
          background: "var(--card, #fff)",
          borderColor: "color-mix(in srgb, var(--accent) 42%, var(--line))",
        },
        title: "打开全站画风图鉴弹窗，按缩略图/分类/关键词选择统一画风",
        onClick: openNovelStyleModal,
      },
        activeStyleThumb
          ? el("img", {
              src: packImg(activeStyleThumb, 64),
              alt: "",
              style: { width: "22px", height: "22px", borderRadius: "50%", objectFit: "cover", border: "1px solid var(--line)", flexShrink: "0" },
            })
          : el("span", { style: { fontSize: "13px", flexShrink: "0" } }, "🎨"),
        el("span", { style: { overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", fontWeight: "600", fontSize: "12px" } }, activeStyleLabel),
        el("span", { class: "muted", style: { fontSize: "11px", flexShrink: "0" } }, "切换 ▾")
      );

      const styleRow = el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap", paddingTop: "2px" } },
        el("span", { class: "muted", style: { fontSize: "11.5px", fontWeight: "600", flexShrink: "0" } }, "🎨 漫剧画风："),
        stylePickerBtn,
        (selectedNovelStyleSource === "inherited" && histStyle)
          ? el("span", { class: "badge badge-accent", style: { fontSize: "11px" } }, `✓ 已自动沿用前章画风（可点击切换）`)
          : (selectedNovelStyleSource === "manual"
              ? el("span", { class: "badge", style: { fontSize: "11px" } }, "✏️ 已手动调整")
              : el("span", { class: "muted", style: { fontSize: "11px" } }, "默认推荐画风（点击画风弹窗切换）")),
        (histStyle && activeNovelStyleId.toUpperCase() !== histStyle.toUpperCase())
          ? el("button", {
              type: "button",
              class: "pc-link-btn",
              onClick: () => {
                selectedNovelStyle = histStyle;
                selectedNovelStyleSource = "inherited";
                paint();
              },
            }, `↺ 恢复前章画风 (${histStyle})`)
          : null
      );

      novelPickerEl = el("div", { class: "pc-architect-novel-picker" },
        hiddenFileIn,
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
          el("strong", { style: { fontSize: "12.5px" } },
            selectedBook
              ? `📚 已选小说：《${selectedBook.title}》`
              : "📚 先选择一部小说（或直接导入新小说，创建后自动载入节点）"
          ),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            disabled: novelBookImporting,
            onClick: () => hiddenFileIn.click(),
          }, novelBookImporting ? "⏳ 导入索引中…" : "📂 导入本地小说 (.txt/.md)")
        ),
        booksListEl,
        chapterRow,
        delegationRow,
        styleRow
      );
    }

    const selectedBookForBtn = showNovelPicker && selectedNovelBookId
      ? (novelBooksList || []).find((b) => b.id === selectedNovelBookId)
      : null;

    const effSpanEnd = selectedNovelSegEndIndex >= selectedNovelSegIndex ? selectedNovelSegEndIndex : selectedNovelSegIndex;
    const effSpanChapters = Math.max(1, effSpanEnd - selectedNovelSegIndex + 1);
    const isAiAutopilotLaunch = Boolean(!isRefactor && selectedBookForBtn && novelExecutionMode === "ai_autopilot");

    const addedN = Number(proposal.addedCount || 0);
    const confirmLabel = isRefactor
      ? (addedN > 0
          ? `✨ 确认应用整改（新增 ${addedN} 个节点 · 保留原有数据）`
          : `✨ 确认应用工作流修改（共 ${nodes.length} 个节点 · 保留原有数据）`)
      : (isAiAutopilotLaunch
          ? `🚀 启动 AI 全托管连出《${selectedBookForBtn.title}》${effSpanChapters} 章视频`
          : (selectedBookForBtn
              ? `✨ 确认创建并载入《${selectedBookForBtn.title}》（共 ${nodes.length} 个节点）`
              : `✨ 确认创建节点与工作流（共 ${nodes.length} 个节点）`));

    const presetDef = (!isRefactor && proposal.presetId) ? getPresetDef(proposal.presetId) : null;
    let quickCfgEl = null;
    let quickTopicInput = null;
    if (presetDef) {
      if (!proposal.presetConfig) {
        proposal.presetConfig = defaultPresetConfig(presetDef.id, catalog);
      }
      const cfg = proposal.presetConfig;
      const ctl = presetDef.controls || {};
      const rebuildWith = (patch) => {
        const nextCfg = { ...cfg, ...patch };
        savePresetHabits(presetDef.id, nextCfg);
        const rebuilt = buildInstantPresetProposal(presetDef.id, nextCfg);
        Object.assign(proposal, rebuilt);
        proposal.presetConfig = {
          ...(proposal.presetConfig || {}),
          assetKitId: nextCfg.assetKitId || "",
          selectedCharIds: Array.isArray(nextCfg.selectedCharIds) ? nextCfg.selectedCharIds : [],
          sourceContent: nextCfg.sourceContent || "",
          sourceArticleTitle: nextCfg.sourceArticleTitle || "",
          sourceArticlePath: nextCfg.sourceArticlePath || "",
        };
        applyAssetKitToProposal(proposal, proposal.presetConfig);
        proposal._slotFilled = false;
        proposal._slotDirty = true;
        paint();
      };
      const makePillRow = (label, options, activeVal, onSelect, customNum = null) => {
        let customWrap = null;
        if (customNum) {
          const { min = 1, max = 24, unit = "", title = "自由输入数量" } = customNum;
          const numIn = el("input", {
            type: "number",
            class: "input pc-architect-qcfg-num",
            min: String(min),
            max: String(max),
            value: String(activeVal),
            title,
            "aria-label": `${label}自定义数量`,
          });
          numIn.value = String(activeVal);
          numIn.addEventListener("change", () => {
            const parsed = Math.max(min, Math.min(max, Math.round(Number(numIn.value) || activeVal)));
            numIn.value = String(parsed);
            if (parsed !== activeVal) onSelect(parsed);
          });
          numIn.addEventListener("keydown", (ev) => {
            if (ev.key === "Enter" && !ev.isComposing) {
              ev.preventDefault();
              numIn.blur();
            }
          });
          customWrap = el("span", { class: "pc-architect-qcfg-custom" },
            el("span", { class: "muted", style: { fontSize: "11px" } }, "自填"),
            numIn,
            unit ? el("span", { class: "muted", style: { fontSize: "11px" } }, unit) : null
          );
        }
        return el("div", { class: "pc-architect-qcfg-row" },
          el("span", { class: "pc-architect-qcfg-label" }, label),
          el("div", { class: "pc-architect-qcfg-pills" },
            ...options.map((opt) => {
              const val = typeof opt === "object" ? opt.value : opt;
              const text = typeof opt === "object" ? opt.label : String(opt);
              return el("button", {
                type: "button",
                class: "pc-architect-qcfg-pill" + (activeVal === val ? " is-active" : ""),
                onClick: () => onSelect(val),
              }, text);
            }),
            customWrap
          )
        );
      };

      const qRows = [];
      if (ctl.novelCompact) {
        qRows.push(makePillRow("流程规模", [
          { value: true, label: "精简 3 节点（仅图文 · 推荐）" },
          { value: false, label: "4 节点（含动态漫视频）" },
        ], Boolean(cfg.novelCompact), (v) => rebuildWith({ novelCompact: v })));
        qRows.push(el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap", alignItems: "center", paddingTop: "2px" } },
          el("span", { class: "muted", style: { fontSize: "12px", minWidth: "56px" } }, "小说来源"),
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            onClick: async () => {
              const mod = await import("./article-novel-book.js");
              void mod.openPickArticleChapterModal({
                stacked: true,
                onPick: (picked) => {
                  state.onboardingActive = false;
                  closeModal();
                  void mod.launchChapterToComic({ ctx, ...picked });
                },
              });
            },
          }, "📖 从文章选择已有章节"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: async () => {
              const mod = await import("./article-novel-import.js");
              void mod.openNovelImportModal({
                stacked: true,
                onImported: (res) => {
                  state.onboardingActive = false;
                  closeModal();
                  if (res?.indexPath) ctx?.go?.("article", { openVaultFile: res.indexPath });
                },
              });
            },
          }, "📄 导入新小说并拆章"),
          el("span", { class: "muted", style: { fontSize: "11px" } }, "或直接铺设空白画布粘贴短篇")
        ));
      }
      if (Array.isArray(ctl.fissionDirection) && ctl.fissionDirection.length) {
        const dirLabels = {
          seasons: "四季/时辰变换",
          angles: "景别/视角变换",
          scenes: "同系新场景延展",
          moods: "光影/情绪变体",
          ecommerce: "电商多场景卖点",
          custom: "自定义方向",
        };
        qRows.push(makePillRow("裂变方向", ctl.fissionDirection.map((id) => ({
          value: id,
          label: dirLabels[id] || String(id),
        })), String(cfg.fissionDirection || presetDef.defaults?.fissionDirection || "seasons"), (v) => rebuildWith({ fissionDirection: v })));
      }
      if (ctl.topic) {
        const topicLabel = presetDef.id === "image_fission" ? "裂变补充说明" : (presetDef.id === "wallpaper_suite" ? "单张壁纸主题" : "创作主题");
        quickTopicInput = el("input", {
          type: "text",
          class: "input pc-architect-qcfg-topic",
          value: cfg.topic || "",
          placeholder: presetDef.topicPlaceholder || "输入你想创作的主题…",
          "aria-label": topicLabel,
        });
        quickTopicInput.value = cfg.topic || "";
        quickTopicInput.addEventListener("input", () => {
          cfg.topic = quickTopicInput.value;
          proposal._slotDirty = true;
        });
        quickTopicInput.addEventListener("keydown", (ev) => {
          if (ev.key === "Enter" && !ev.isComposing) {
            ev.preventDefault();
            void fillAndMaterializePreset(proposal, quickTopicInput);
          }
        });
        qRows.push(el("div", { class: "pc-architect-qcfg-row is-full" },
          el("span", { class: "pc-architect-qcfg-label" }, topicLabel),
          quickTopicInput
        ));
      }
      if (Array.isArray(ctl.characterCount)) {
        if (!Array.isArray(assetKitsListCache)) {
          void loadAssetKitsSummary().then(() => paint());
        }
        const kits = Array.isArray(assetKitsListCache) ? assetKitsListCache : [];
        const kitSel = el("select", { class: "select select-sm", style: { maxWidth: "240px" } },
          el("option", { value: "" }, "不关联（本次新定妆）"),
          ...kits.map((k) => el("option", { value: k.id, selected: k.id === (cfg.assetKitId || "") }, `${k.isDefaultInbox ? "📌 " : ""}${k.name} (${k.characterCount || 0}角色)`))
        );
        kitSel.addEventListener("change", async () => {
          const kid = kitSel.value;
          if (!kid) {
            rebuildWith({ assetKitId: "", selectedCharIds: [] });
            return;
          }
          const detail = await loadAssetKitDetail(kid);
          const allChars = (detail?.characters || []).slice(0, 6);
          const ids = allChars.map((c) => c.id);
          const nextCount = ids.length > 0 ? ids.length : Number(cfg.characterCount || 1);
          rebuildWith({ assetKitId: kid, selectedCharIds: ids, characterCount: nextCount });
        });
        const kitWrap = el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } }, kitSel);
        if (cfg.assetKitId) {
          const detail = assetKitDetailsCache.get(cfg.assetKitId);
          if (!detail) {
            void loadAssetKitDetail(cfg.assetKitId).then(() => paint());
          } else if ((detail.characters || []).length > 0) {
            const selSet = new Set(Array.isArray(cfg.selectedCharIds) ? cfg.selectedCharIds : []);
            detail.characters.slice(0, 8).forEach((ch) => {
              const cb = el("input", { type: "checkbox" });
              cb.checked = selSet.has(ch.id);
              cb.addEventListener("change", () => {
                if (cb.checked) selSet.add(ch.id);
                else selSet.delete(ch.id);
                const nextIds = Array.from(selSet).slice(0, 6);
                rebuildWith({ selectedCharIds: nextIds, characterCount: Math.max(ctl.characterCount.includes(0) ? 0 : 1, nextIds.length) });
              });
              kitWrap.appendChild(el("label", { class: "row", style: { gap: "4px", alignItems: "center", fontSize: "12px", cursor: "pointer" } }, cb, ch.name));
            });
          }
        }
        qRows.push(el("div", { class: "pc-architect-qcfg-row is-full" },
          el("span", { class: "pc-architect-qcfg-label" }, "📦 关联资产库"),
          kitWrap
        ));
        const curChar = Number(cfg.characterCount ?? presetDef.defaults.characterCount ?? 0);
        const minChar = ctl.characterCount.includes(0) ? 0 : 1;
        qRows.push(makePillRow("固定角色", ctl.characterCount.map((n) => ({
          value: n,
          label: n === 0 ? "无角色" : (n === 2 ? "2 位（双人独立卡）" : `${n} 位`),
        })), curChar, (v) => rebuildWith({ characterCount: v }), { min: minChar, max: 6, unit: "位", title: `自由输入角色数（${minChar}~6 位，一角一节点）` }));
        if (ctl.portraitView && curChar >= 1) {
          qRows.push(makePillRow("定妆视图", [
            { value: "three_view", label: "三视图 16:9" },
            { value: "four_view", label: "四视图 16:9" },
          ], cfg.portraitView === "four_view" ? "four_view" : "three_view", (v) => rebuildWith({ portraitView: v })));
        }
      }
      if (Array.isArray(ctl.styleCount)) {
        qRows.push(makePillRow("对比画风", ctl.styleCount.map((n) => ({ value: n, label: `${n} 款` })), Number(cfg.styleCount || 3), (v) => rebuildWith({ styleCount: v }), { min: 2, max: 8, unit: "款", title: "自由输入对比画风数量（2~8 款）" }));
      }
      if (Array.isArray(ctl.pageCount)) {
        const unit = presetDef.id === "sticker_pack" ? "个" : (presetDef.id === "style_matrix" ? "题" : (presetDef.id === "image_fission" ? "张" : "页"));
        const lbl = presetDef.id === "xhs_batch" ? "每篇页数" : (presetDef.id === "style_matrix" ? "测试主题" : (presetDef.id === "sticker_pack" ? "表情数量" : (presetDef.id === "image_fission" ? "裂变张数" : "分镜页数")));
        const maxPages = presetDef.id === "style_matrix" ? 10 : (presetDef.id === "image_fission" ? 12 : (presetDef.id === "xhs_batch" ? 20 : 24));
        const curPages = Number(cfg.pageCount || presetDef.defaults.pageCount);
        qRows.push(makePillRow(lbl, ctl.pageCount.map((n) => ({ value: n, label: `${n} ${unit}` })), curPages, (v) => rebuildWith({ pageCount: v }), { min: presetDef.id === "image_fission" ? 2 : 1, max: maxPages, unit, title: `自由输入${lbl}（${presetDef.id === "image_fission" ? 2 : 1}~${maxPages} ${unit}）` }));
      }
      if (Array.isArray(ctl.packPreset) && ctl.packPreset.length) {
        const packLabels = {
          classic: "经典五端 (PC/本/Pad/手机/表)",
          creator: "双手机创作者五件套",
          ultrawide: "带鱼屏五件套 (21:9)",
        };
        qRows.push(makePillRow("设备套件", ctl.packPreset.map((item) => (
          typeof item === "object"
            ? { value: item.value ?? item.id, label: item.label || item.name || String(item.value ?? item.id) }
            : { value: item, label: packLabels[item] || String(item) }
        )), String(cfg.packPreset || presetDef.defaults?.packPreset || "classic"), (v) => rebuildWith({ packPreset: v })));
      }
      if (Array.isArray(ctl.sampleCount) && ctl.sampleCount.length) {
        qRows.push(makePillRow("1K 试样张数", ctl.sampleCount.map((n) => (
          typeof n === "object" ? n : { value: n, label: `${n} 张` }
        )), Number(cfg.sampleCount || presetDef.defaults?.sampleCount || 2), (v) => rebuildWith({ sampleCount: Number(v) })));
      }
      if (Array.isArray(ctl.finalResolution) && ctl.finalResolution.length) {
        qRows.push(makePillRow("成图分辨率", ctl.finalResolution.map((r) => (
          typeof r === "object" ? r : { value: r, label: String(r).toUpperCase() }
        )), String(cfg.finalResolution || presetDef.defaults?.finalResolution || "2k"), (v) => rebuildWith({ finalResolution: String(v) })));
      }
      if (Array.isArray(ctl.ratio) && ctl.ratio.length > 1) {
        qRows.push(makePillRow("画面比例", ctl.ratio, String(cfg.ratio || presetDef.defaults.ratio), (v) => rebuildWith({ ratio: v })));
      }
      if (ctl.includeWallpaperChain) {
        qRows.push(makePillRow("衔接下游", [
          { value: false, label: "单独图片裂变" },
          { value: true, label: "🔗 衔接壁纸五件套" },
        ], Boolean(cfg.includeWallpaperChain), (v) => rebuildWith({ includeWallpaperChain: v })));
      }
      if (ctl.includeCopy) {
        qRows.push(makePillRow("同步配文", [
          { value: true, label: "需要文案 + 笔记" },
          { value: false, label: "只要图片" },
        ], Boolean(cfg.includeCopy), (v) => rebuildWith({ includeCopy: v })));
        if (ctl.platform && cfg.includeCopy) {
          qRows.push(makePillRow("目标平台", PLATFORM_OPTIONS.map((p) => ({ value: p.id, label: p.label })), String(cfg.platform || "xiaohongshu"), (v) => rebuildWith({ platform: v })));
        }
      }
      if (qRows.length) {
        if (cfg._fromHabits) {
          qRows.push(el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", fontSize: "11px" } },
            el("span", { class: "muted" }, "✨ 已按你上次的使用习惯自动带出配置"),
            el("button", {
              type: "button",
              class: "pc-link-btn",
              style: { fontSize: "11px" },
              onClick: () => {
                clearPresetHabits(presetDef.id);
                const freshCfg = defaultPresetConfig(presetDef.id, catalog);
                const rebuilt = buildInstantPresetProposal(presetDef.id, freshCfg);
                Object.assign(proposal, rebuilt);
                proposal._slotFilled = false;
                proposal._slotDirty = true;
                paint();
                pulseAnchor();
              },
            }, "恢复默认")
          ));
        }
        quickCfgEl = el("div", { class: "pc-architect-quick-cfg" }, ...qRows);
      }
    }

    const isSlotFillPreset = Boolean(presetDef && !showNovelPicker);
    const isEcommercePreset = presetDef?.id === "ecommerce_batch";
    const footEl = isSlotFillPreset
      ? el("div", { class: "pc-architect-blueprint-foot" },
          el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap", alignItems: "center" } },
            el("button", {
              type: "button",
              class: "btn btn-primary pc-architect-confirm-btn",
              disabled: state.architectBusy || presetFillBusy,
              onClick: () => {
                savePresetHabits(presetDef.id, proposal.presetConfig || {});
                if (proposal._slotFilled && !proposal._slotDirty) {
                  void materializeProposal(proposal);
                  return;
                }
                void fillAndMaterializePreset(proposal, quickTopicInput);
              },
            }, presetFillBusy
              ? (isEcommercePreset ? "⏳ AI 正在填充电商分镜…" : (presetDef.id === "wallpaper_suite" ? "⏳ AI 正在润色主图壁纸主题…" : (presetDef.id === "image_fission" ? "⏳ AI 正在规划裂变分镜…" : "⏳ AI 正在填充人设与分镜…")))
              : (proposal._slotFilled && !proposal._slotDirty
                  ? "✨ 确认创建节点与工作流"
                  : (isEcommercePreset ? "✨ AI 填充电商分镜并创建" : (presetDef.id === "wallpaper_suite" ? "✨ AI 润色主图并创建五件套" : (presetDef.id === "image_fission" ? "✨ AI 生成裂变方案并创建" : "✨ AI 填充人设与分镜并创建"))))),
            el("button", {
              type: "button",
              class: "btn",
              disabled: state.architectBusy || presetFillBusy,
              title: isEcommercePreset
                ? "不调用 AI，直接铺设电商工作流节点，进画布后可上传产品图并用「📊 表格导入」批量填词"
                : "不调用 AI，直接把当前确定性节点骨架铺设到画布，随后可自行填写",
              onClick: async () => {
                const prevCfg = { ...(proposal.presetConfig || {}) };
                savePresetHabits(presetDef.id, prevCfg);
                if (prevCfg.assetKitId) await loadAssetKitDetail(prevCfg.assetKitId);
                const fresh = buildInstantPresetProposal(presetDef.id, prevCfg);
                Object.assign(proposal, fresh);
                proposal.presetConfig = { ...(proposal.presetConfig || {}), assetKitId: prevCfg.assetKitId || "", selectedCharIds: prevCfg.selectedCharIds || [] };
                applyAssetKitToProposal(proposal, proposal.presetConfig);
                await materializeProposal(proposal);
              },
            }, isEcommercePreset ? "直接铺设框架（稍后表格导入）" : "直接铺设空白框架")
          ),
          el("span", { class: "muted", style: { fontSize: "11.5px" } }, "拓扑由系统锁定，AI 仅填充内容，不改节点与连线")
        )
      : el("div", { class: "pc-architect-blueprint-foot" },
          el("button", {
            type: "button",
            class: "btn btn-primary pc-architect-confirm-btn",
            disabled: state.architectBusy || novelBookImporting,
            onClick: () => { void materializeProposal(proposal); },
          }, confirmLabel),
          el("span", { class: "muted", style: { fontSize: "11.5px" } },
            isRefactor
              ? "应用后随时可按 Ctrl+Z 一键撤回；也可继续在下方对话微调"
              : "还可直接在下方继续对话微调比例、画风或增删节点"
          )
        );

    const articleBannerEl = proposal.presetConfig?.sourceArticleTitle
      ? el("div", { class: "pc-arch-article-banner" },
          `📄 已关联文章《${proposal.presetConfig.sourceArticleTitle}》（${String(proposal.presetConfig.sourceContent || "").length} 字）· AI 填充将严格基于原文观点与结构拆页`
        )
      : null;

    return el("div", { class: "pc-architect-blueprint" },
      el("div", { class: "pc-architect-blueprint-head" },
        el("div", { class: "row", style: { gap: "7px", alignItems: "center", flexWrap: "wrap" } },
          el("span", { class: "badge badge-accent" }, wfBadgeLabel),
          el("strong", { style: { fontSize: "14px" } }, proposal.title || "待应用工作流方案")
        ),
        el("span", { class: "muted mono", style: { fontSize: "11.5px" } }, `${nodes.length} 节点 · ${edges.length} 连线`)
      ),
      proposal.summary ? el("div", { class: "pc-architect-blueprint-desc" }, proposal.summary) : null,
      articleBannerEl,
      chainEl,
      stylesRow,
      quickCfgEl,
      novelPickerEl,
      footEl
    );
  }

  function renderSavedDocsPanel(docs) {
    const searchIn = el("input", {
      type: "search",
      class: "input",
      value: savedDocsQuery,
      placeholder: "搜索已有画布名称…",
    });
    const listBox = el("div", { class: "pc-architect-docs-list" });

    const paintList = () => {
      clear(listBox);
      const q = savedDocsQuery.trim().toLowerCase();
      const filtered = q
        ? docs.filter((d) => String(d.name || d.id || "").toLowerCase().includes(q))
        : docs;
      if (!filtered.length) {
        listBox.appendChild(el("div", { class: "muted", style: { padding: "24px 12px", textAlign: "center", fontSize: "12.5px" } },
          docs.length ? "没有找到匹配的已有画布" : "当前还没有保存过的历史画布"
        ));
        return;
      }
      filtered.forEach((d) => {
        listBox.appendChild(el("div", { class: "pc-architect-doc-row" },
          el("div", {
            class: "col",
            style: { gap: "2px", minWidth: "0", textAlign: "left", flex: "1", cursor: "pointer" },
            onClick: async () => {
              showSavedDocsView = false;
              await openCanvasDocById(d.id);
            },
          },
            el("strong", { style: { fontSize: "13px", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" } }, `📄 ${d.name || d.id}`),
            el("span", { class: "muted mono", style: { fontSize: "11px" } }, `最近更新：${formatDocRelTime(d.updatedAt)}`)
          ),
          el("div", { class: "row", style: { gap: "6px", flexShrink: "0" } },
            el("button", {
              type: "button",
              class: "btn btn-sm",
              style: { color: "var(--accent)", borderColor: "color-mix(in srgb, var(--accent) 40%, var(--line))" },
              title: "在 AI 对话窗口中加载该画布结构，无损补接节点或修改配置",
              onClick: (ev) => {
                ev.stopPropagation();
                void bindSavedDocById(d.id);
              },
            }, "🛠 AI 整改"),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: async (ev) => {
                ev.stopPropagation();
                showSavedDocsView = false;
                await openCanvasDocById(d.id);
              },
            }, "打开画布 →")
          )
        ));
      });
    };

    searchIn.addEventListener("input", () => {
      savedDocsQuery = searchIn.value;
      paintList();
    });
    paintList();

    return el("div", { class: "col", style: { gap: "10px" } },
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px" } },
        el("strong", { style: { fontSize: "13.5px" } }, `📂 选择要打开或交给 AI 整改的已有画布（共 ${docs.length} 张）`),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => {
            showSavedDocsView = false;
            paint({ focusInput: true });
          },
        }, "← 返回 AI 对话窗")
      ),
      docs.length > 4 ? searchIn : null,
      listBox
    );
  }

  function renderRefactorTargetBanner(mode) {
    const graph = mode === "refactor_saved" ? targetSavedDoc?.graph : state.graph;
    const title = mode === "refactor_saved" ? (targetSavedDoc?.name || "已有画布") : (state.name || "当前画布");
    const nodes = Array.isArray(graph?.nodes) ? graph.nodes : [];
    if (!nodes.length) return null;

    const ordered = sortNodesTopologically(nodes, graph?.edges || []);
    const chainStr = ordered.map((n) => nodeShortName(n)).join(" → ");

    return el("div", { class: "pc-architect-target-banner" },
      el("div", { class: "col", style: { gap: "2px", minWidth: "0", flex: "1" } },
        el("div", { class: "row", style: { gap: "7px", alignItems: "center", flexWrap: "wrap" } },
          el("span", { class: "badge badge-accent" }, mode === "refactor_saved" ? "🛠 正在整改历史画布" : "🛠 正在修改当前画布"),
          el("strong", { style: { fontSize: "13px" } }, `📄 ${title}`),
          el("span", { class: "muted mono", style: { fontSize: "11px" } }, `现有 ${nodes.length} 个节点 · 原有正文/角色/出图数据已锁定保护`)
        ),
        el("div", { class: "pc-architect-target-chain" }, `当前链路：${chainStr}`)
      ),
      el("div", { class: "row", style: { gap: "6px", flexShrink: "0" } },
        mode === "refactor_saved" && targetSavedDoc?.id ? el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => {
            const id = targetSavedDoc.id;
            targetSavedDoc = null;
            void openCanvasDocById(id);
          },
        }, "📂 直接打开") : null,
        mode === "refactor_saved" ? el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => {
            targetSavedDoc = null;
            state.architectMessages = [];
            paint({ focusInput: true });
          },
        }, "✕ 取消绑定（改为新建）") : null
      )
    );
  }

  function paint({ scrollToBottom = false, focusInput = false } = {}) {
    ensureArchitectState();
    if (!state.onboardingActive) {
      hasAnimatedOpen = false;
      overlayHost.classList.add("hidden");
      clear(overlayHost);
      return;
    }
    const prevScrollEl = overlayHost.querySelector(".pc-architect-scroll-body");
    const prevScrollTop = prevScrollEl ? prevScrollEl.scrollTop : 0;

    overlayHost.classList.remove("hidden");
    clear(overlayHost);

    const docs = typeof getDocs === "function" ? (getDocs() || []) : [];
    const hasTurns = state.architectMessages.length > 0;
    const mode = getActiveMode(); // "new" | "refactor_saved" | "refactor_current"
    const hasOpenCanvasNodes = Boolean(state.graph?.nodes?.length > 0);

    const topRightActs = el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
      hasTurns ? el("button", {
        type: "button",
        class: "btn btn-sm",
        disabled: state.architectBusy,
        title: "清空当前对话记录，重新选择快捷方案",
        onClick: () => {
          state.architectMessages = [];
          showSavedDocsView = false;
          paint({ focusInput: true });
        },
      }, "↺ 清空对话") : null,
      hasOpenCanvasNodes ? el("button", {
        type: "button",
        class: "btn btn-sm",
        disabled: state.architectBusy,
        title: forceFreshOnOpenCanvas
          ? "切回无损修改当前画布工作流"
          : "不修改当前画布，让 AI 另起炉灶新建一张全新画布",
        onClick: () => {
          forceFreshOnOpenCanvas = !forceFreshOnOpenCanvas;
          state.architectMessages = [];
          paint({ focusInput: true });
        },
      }, forceFreshOnOpenCanvas ? "🛠 切回修改当前画布" : "✨ 另建新画布") : null,
      (!hasOpenCanvasNodes && docs.length > 0) ? el("button", {
        type: "button",
        class: "btn btn-sm" + (showSavedDocsView ? " btn-primary" : ""),
        onClick: () => {
          showSavedDocsView = !showSavedDocsView;
          paint();
        },
      }, `📂 已有画布 / AI 整改 (${docs.length})`) : null,
      hasOpenCanvasNodes ? el("button", {
        type: "button",
        class: "btn btn-sm",
        title: "关闭 AI 窗口，返回当前画布（Esc）",
        onClick: () => closeDialogToCurrentCanvas(),
      }, "✕ 返回当前画布") : el("button", {
        type: "button",
        class: "btn btn-sm",
        title: "跳过 AI 向导，直接进入空白自由节点画布手动搭建",
        onClick: () => enterBlankManualCanvas(),
      }, "空白自由搭建 →")
    );

    const titleText = mode === "refactor_current"
      ? "想让 AI 怎么帮你调整当前工作流？"
      : (mode === "refactor_saved"
          ? `AI 无损整改：「${targetSavedDoc?.name || "已有画布"}」`
          : "你想在这张画布创建什么？");
    const subText = mode === "new"
      ? "描述新想法、点选预置模板，或直接说「帮我给已有商品画布补接文案与笔记节点」对已有画布进行无损升级。"
      : "增补下游节点（如角色参考图 / 文案生成 / 图文笔记）、调整比例或修改参数；确认预览后才增量应用，原有内容与出图 100% 保留。";

    const headEl = el("header", { class: "pc-architect-head" },
      el("div", { class: "col", style: { gap: "3px", minWidth: "0", flex: "1" } },
        el("div", { class: "row", style: { gap: "8px", alignItems: "center" } },
          el("span", { class: "pc-architect-emblem", "aria-hidden": "true" }, mode === "new" ? "✦" : "🛠"),
          el("h2", { class: "pc-architect-title" }, titleText)
        ),
        el("p", { class: "pc-architect-sub" }, subText)
      ),
      topRightActs
    );

    const firstEnter = !hasAnimatedOpen;
    hasAnimatedOpen = true;

    const topBarEl = el("div", { class: "pc-architect-topbar" },
      el("div", { class: "pc-architect-inner" }, headEl)
    );

    if (showSavedDocsView) {
      const scrollBody = el("div", { class: "pc-architect-scroll-body" },
        el("div", { class: "pc-architect-inner pc-architect-body-stack" },
          renderSavedDocsPanel(docs)
        )
      );
      const pageEl = el("div", {
        class: "pc-architect-page" + (firstEnter ? " is-first-enter" : ""),
        role: "region",
        "aria-label": "选择已有画布打开或整改",
      }, topBarEl, scrollBody);
      overlayHost.appendChild(pageEl);
      if (prevScrollTop > 0) scrollBody.scrollTop = prevScrollTop;
      return;
    }

    const targetBanner = mode !== "new" ? renderRefactorTargetBanner(mode) : null;

    // Starter cards: Preset templates in "new" mode, or Smart Diagnostic Refactor Cards in refactor modes!
    let presetsSection = null;
    if (!hasTurns) {
      if (mode === "new") {
        const grid = el("div", { class: "pc-architect-presets" });
        ARCHITECT_PRESETS.forEach((pr) => {
          grid.appendChild(el("button", {
            type: "button",
            class: "pc-architect-preset-card",
            onClick: () => handlePresetClick(pr),
          },
            el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", width: "100%", gap: "6px" } },
              el("span", { class: "pc-architect-preset-icon", "aria-hidden": "true" }, pr.icon),
              el("span", { class: "pc-architect-preset-badge" }, pr.badge)
            ),
            el("strong", { class: "pc-architect-preset-title" }, pr.title),
            el("span", { class: "pc-architect-preset-desc" }, pr.desc)
          ));
        });
        presetsSection = el("div", { class: "col", style: { gap: "7px" } },
          el("span", { class: "muted", style: { fontSize: "11.5px", fontWeight: "600" } }, "⚡ 预置工作流快捷起点（点击预览方案或与 AI 定制）"),
          grid
        );
      } else {
        const activeGraph = mode === "refactor_saved" ? targetSavedDoc?.graph : state.graph;
        const diagCards = buildRefactorDiagnosticSuggestions(activeGraph);
        const grid = el("div", { class: "pc-architect-presets" });
        diagCards.forEach((dc) => {
          grid.appendChild(el("button", {
            type: "button",
            class: "pc-architect-preset-card",
            onClick: () => { void submitUserTurn(dc.prompt); },
          },
            el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", width: "100%", gap: "6px" } },
              el("span", { class: "pc-architect-preset-icon", "aria-hidden": "true" }, dc.icon),
              el("span", { class: "pc-architect-preset-badge" }, dc.badge)
            ),
            el("strong", { class: "pc-architect-preset-title" }, dc.title),
            el("span", { class: "pc-architect-preset-desc" }, dc.desc)
          ));
        });
        presetsSection = el("div", { class: "col", style: { gap: "7px" } },
          el("span", { class: "muted", style: { fontSize: "11.5px", fontWeight: "600" } }, "⚡ 智能诊断快捷升级（点击让 AI 生成无损整改预览，也可在下方自由输入需求）"),
          grid
        );
      }
    }

    // Recent saved canvases strip on the initial blank screen (supports both 1-click Open and 1-click AI Refactor!)
    let recentStrip = null;
    if (!hasTurns && mode === "new" && !hasOpenCanvasNodes && docs.length > 0) {
      const topDocs = docs.slice(0, 4);
      recentStrip = el("div", { class: "pc-architect-recent-bar" },
        el("span", { class: "muted", style: { fontSize: "11.5px", flexShrink: "0", fontWeight: "600" } }, "📂 已有画布（打开或 AI 整改）："),
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", flex: "1", minWidth: "0" } },
          ...topDocs.map((d) => el("div", { class: "pc-architect-recent-item" },
            el("button", {
              type: "button",
              class: "pc-architect-recent-open",
              title: `直接打开画布「${d.name || d.id}」（${formatDocRelTime(d.updatedAt)}）`,
              onClick: () => { void openCanvasDocById(d.id); },
            }, `📄 ${d.name || d.id}`),
            el("button", {
              type: "button",
              class: "pc-architect-recent-refactor",
              title: `让 AI 对「${d.name || d.id}」进行无损升级或增删节点`,
              onClick: () => { void bindSavedDocById(d.id); },
            }, "🛠 整改")
          )),
          docs.length > 4 ? el("button", {
            type: "button",
            class: "pc-link-btn",
            onClick: () => {
              showSavedDocsView = true;
              paint();
            },
          }, `全部 ${docs.length} 张 ▸`) : null
        )
      );
    }

    // Multi-turn chat thread
    let threadEl = null;
    if (hasTurns || state.architectBusy) {
      threadEl = el("div", { class: "pc-architect-thread", "aria-live": "polite" });
      state.architectMessages.forEach((msg, mIdx) => {
        const isLast = mIdx === state.architectMessages.length - 1;
        if (msg.role === "user") {
          threadEl.appendChild(el("div", { class: "pc-architect-msg is-user" },
            el("div", { class: "pc-architect-bubble is-user" },
              msg.attachment
                ? el("div", { class: "pc-architect-msg-attach" },
                    `🎙 附件：口播稿《${msg.attachment.title}》（${msg.attachment.charCount} 字）`
                  )
                : null,
              el("span", null, msg.content)
            )
          ));
          return;
        }

        const candListEl = (Array.isArray(msg.candidateDocs) && msg.candidateDocs.length && !state.architectBusy && isLast)
          ? el("div", { class: "pc-architect-cand-list" },
              ...msg.candidateDocs.map((cd) => el("button", {
                type: "button",
                class: "pc-architect-cand-btn",
                onClick: () => {
                  void bindSavedDocById(cd.id, { autoSubmitPrompt: msg.pendingUserPrompt || "帮我升级并补齐缺失节点" });
                },
              },
                el("div", { class: "col", style: { gap: "2px", minWidth: "0" } },
                  el("strong", { style: { fontSize: "12.5px" } }, `📄 ${cd.name || cd.id}`),
                  el("span", { class: "muted", style: { fontSize: "11px" } }, cd.hint || `${cd.nodeCount || 0} 个节点`)
                ),
                el("span", { class: "badge badge-accent", style: { flexShrink: "0" } }, "点此整改 →")
              ))
            )
          : null;

        const quickRow = (Array.isArray(msg.quickOptions) && msg.quickOptions.length && !state.architectBusy && isLast)
          ? el("div", { class: "pc-architect-quick-opts" },
              ...msg.quickOptions.map((opt) => el("button", {
                type: "button",
                class: "pc-architect-opt-chip",
                onClick: () => {
                  if (msg.retryText && opt === "重试刚才的想法") {
                    state.architectMessages.pop();
                    state.architectMessages.pop();
                    void submitUserTurn(msg.retryText);
                    return;
                  }
                  if (opt === "不改旧画布，直接新建一套全新工作流") {
                    targetSavedDoc = null;
                    void submitUserTurn(msg.pendingUserPrompt || "新建一套完整工作流", { forceFresh: true });
                    return;
                  }
                  void submitUserTurn(opt);
                },
              }, opt))
            )
          : null;

        const degradedBanner = msg.degraded
          ? el("div", { class: "pc-architect-degraded-banner", role: "alert" },
              el("span", { class: "pc-architect-degraded-icon", "aria-hidden": "true" }, "⚠️"),
              el("div", { class: "pc-architect-degraded-copy" },
                el("strong", null, "AI 接口调用失败 · 以下为本地基础兜底方案"),
                el("div", { class: "pc-architect-degraded-reason" }, msg.aiError || "未能连接到可用的文字模型"),
                el("div", { class: "pc-architect-degraded-hint" }, "可点击重试、切换下方文字模型，或在「设置」中检查模型配置。")
              ),
              (!state.architectBusy && isLast && msg.retryText)
                ? el("button", {
                    type: "button",
                    class: "btn btn-sm pc-architect-degraded-retry",
                    onClick: () => {
                      state.architectMessages.pop();
                      state.architectMessages.pop();
                      void submitUserTurn(msg.retryText);
                    },
                  }, "↻ 重试 AI")
                : null
            )
          : null;

        threadEl.appendChild(el("div", { class: "pc-architect-msg is-assistant" + (msg.degraded ? " is-degraded" : "") },
          el("div", { class: "pc-architect-avatar", "aria-hidden": "true" }, msg.degraded ? "!" : (mode === "new" ? "✦" : "🛠")),
          el("div", { class: "col", style: { gap: "8px", flex: "1", minWidth: "0" } },
            degradedBanner,
            el("div", { class: "pc-architect-bubble is-assistant" + (msg.degraded ? " is-degraded" : "") }, msg.content),
            candListEl,
            msg.proposal ? renderProposalBlueprintCard(msg.proposal) : null,
            quickRow
          )
        ));
      });

      if (state.architectBusy) {
        threadEl.appendChild(el("div", { class: "pc-architect-msg is-assistant" },
          el("div", { class: "pc-architect-avatar", "aria-hidden": "true" }, mode === "new" ? "✦" : "🛠"),
          el("div", { class: "pc-architect-bubble is-assistant is-thinking" },
            el("span", { class: "pc-architect-dots", "aria-hidden": "true" }, el("i"), el("i"), el("i")),
            el("span", { class: "muted", style: { fontSize: "12.5px" } },
              mode === "new" ? "AI 正在为你梳理节点与工作流方案…" : "AI 正在结合现有画布结构生成无损整改方案…"
            )
          )
        ));
      }
    }

    // Composer
    const activeAttachment = state.architectAttachment && state.architectAttachment.script ? state.architectAttachment : null;
    const placeholderText = hasTurns
      ? "继续补充你的回答或调整要求（回车发送，Shift+回车换行）…"
      : (activeAttachment
          ? "口播稿已作为附件载入，直接说说你的想法（例如：做成 6 页小红书干货图文、温暖手绘风，回车发送）…"
          : (mode === "new"
              ? "说说你想创建什么，或直接提整改需求（例如：做一套 6 张电商详情页套图 / 对比 3 款手绘画风 / 做一套小红书图文）…"
              : "告诉 AI 你想怎么改（例如：加一个角色参考图节点 / 补接文案与图文笔记节点 / 把画幅改成 9:16）…"));

    const inputTa = el("textarea", {
      class: "textarea pc-architect-input",
      rows: hasTurns ? "2" : "3",
      disabled: state.architectBusy,
      placeholder: placeholderText,
    });
    inputTa.value = state.architectDraft || "";
    inputTa.addEventListener("input", () => {
      state.architectDraft = inputTa.value;
    });
    inputTa.addEventListener("keydown", (ev) => {
      if (ev.isComposing || ev.keyCode === 229) return;
      if (ev.key === "Enter" && !ev.shiftKey) {
        ev.preventDefault();
        void submitUserTurn(inputTa.value);
      }
    });

    const textPicker = createTextModelPicker(
      modRes,
      state.assistantModelRef || readModelPref("canvas", "text") || modRes?.sceneModels?.canvas || modRes?.defaultTextModel || "",
      "canvas",
      (val) => {
        state.assistantModelRef = val;
        writeModelPref("canvas", "text", val);
      }
    );
    textPicker.el.style.maxWidth = "230px";

    const sendBtn = el("button", {
      type: "button",
      class: "btn btn-primary",
      disabled: state.architectBusy,
      onClick: () => { void submitUserTurn(inputTa.value); },
    }, state.architectBusy ? "思考中…" : (hasTurns ? "发送回复 ↵" : (mode === "new" ? "开始共创 ↵" : "生成整改方案 ↵")));

    const attachmentBar = activeAttachment
      ? el("div", { class: "pc-architect-attach-bar" },
          el("div", { class: "pc-architect-attach-chip" },
            el("span", { class: "pc-architect-attach-ico", "aria-hidden": "true" }, "🎙"),
            el("div", { class: "pc-architect-attach-info" },
              el("strong", { class: "pc-architect-attach-title", title: activeAttachment.title || "视频口播稿" },
                `口播稿 · ${activeAttachment.title || "爆款视频口播稿"}`
              ),
              el("span", { class: "pc-architect-attach-meta" },
                `已作为附件载入 · 共 ${String(activeAttachment.script || "").trim().length} 字`
              )
            ),
            el("button", {
              type: "button",
              class: "pc-architect-attach-btn",
              title: "预览已附加的口播稿全文",
              onClick: () => {
                const previewBody = el("div", { class: "col", style: { gap: "10px", maxHeight: "62vh", overflowY: "auto" } },
                  activeAttachment.title
                    ? el("strong", { style: { fontSize: "14px" } }, activeAttachment.title)
                    : null,
                  activeAttachment.hook
                    ? el("div", { class: "vr-tr-hook-card" },
                        el("strong", null, "开场钩子："),
                        el("span", null, activeAttachment.hook)
                      )
                    : null,
                  el("div", { class: "vr-tr-clean-body", style: { maxHeight: "none" } }, String(activeAttachment.script || "").trim())
                );
                let previewDlg = null;
                previewDlg = showStackedModal("🎙 已附加的视频口播稿", previewBody, [
                  el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => previewDlg?._closeSelf?.() }, "知道了"),
                ]);
              },
            }, "查看"),
            el("button", {
              type: "button",
              class: "pc-architect-attach-btn is-remove",
              "aria-label": "移除口播稿附件",
              title: "移除此附件",
              onClick: () => {
                state.architectAttachment = null;
                paint({ focusInput: true });
              },
            }, "✕")
          )
        )
      : null;

    const composerBox = el("div", { class: "pc-architect-composer" },
      attachmentBar,
      inputTa,
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
        el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
          el("span", { class: "muted", style: { fontSize: "11.5px" } }, "对话模型："),
          textPicker.el
        ),
        sendBtn
      )
    );

    const scrollBody = el("div", { class: "pc-architect-scroll-body" },
      el("div", { class: "pc-architect-inner pc-architect-body-stack" },
        targetBanner,
        presetsSection,
        threadEl,
        recentStrip
      )
    );

    const dockEl = el("div", { class: "pc-architect-dock" },
      el("div", { class: "pc-architect-inner" }, composerBox)
    );

    const pageEl = el("div", {
      class: "pc-architect-page" + (hasTurns ? " has-thread" : "") + (firstEnter ? " is-first-enter" : ""),
      role: "region",
      "aria-label": "AI 画布工作流共创与整改工作台",
    },
      topBarEl,
      scrollBody,
      dockEl
    );

    overlayHost.appendChild(pageEl);

    if (scrollToBottom) {
      requestAnimationFrame(() => {
        scrollBody.scrollTop = scrollBody.scrollHeight;
      });
    } else if (prevScrollTop > 0) {
      scrollBody.scrollTop = prevScrollTop;
    }
    if (focusInput && !state.architectBusy) {
      requestAnimationFrame(() => {
        inputTa.focus({ preventScroll: true });
      });
    }
  }

  function resetNovelPickerSelection() {
    selectedNovelBookId = "";
    selectedNovelSegments = [];
    selectedNovelSegIndex = -1;
    selectedNovelSegLoading = false;
    selectedNovelStyle = "";
    selectedNovelStyleSource = "";
  }

  function resetForNewCanvas() {
    clearAnimTimers();
    resetNovelPickerSelection();
    novelBooksList = null;
    showSavedDocsView = false;
    savedDocsQuery = "";
    targetSavedDoc = null;
    forceFreshOnOpenCanvas = false;
    forceFreshNextTurn = false;
    hasAnimatedOpen = false;
    state.onboardingActive = true;
    state.materializing = false;
    state.architectMessages = [];
    state.architectDraft = "";
    state.architectAttachment = null;
    state.architectBusy = false;
  }

  return {
    paint,
    resetForNewCanvas,
    clearAnimTimers,
    openOnboardingDialog: ({ fresh = false, assetKitId = "", fromArticlePreset = null, openPreset = "" } = {}) => {
      resetNovelPickerSelection();
      novelBooksList = null;
      assetKitsListCache = null;
      assetKitDetailsCache.clear();
      targetSavedDoc = null;
      showSavedDocsView = false;
      hasAnimatedOpen = false;
      forceFreshOnOpenCanvas = Boolean(fresh && state.graph?.nodes?.length);
      state.architectMessages = [];
      state.onboardingActive = true;
      state.activePanel = "";
      renderWorkspace();
      paint({ focusInput: !assetKitId && !fromArticlePreset && !openPreset });
      if (openPreset) {
        const targetPreset = CANVAS_PRESETS.find((p) => p.id === openPreset);
        if (targetPreset) {
          handlePresetClick(targetPreset);
          return;
        }
      }
      if (fromArticlePreset) {
        const targetId = String(fromArticlePreset.presetId || "single_post").trim();
        const targetPreset = CANVAS_PRESETS.find((p) => p.id === targetId)
          || CANVAS_PRESETS.find((p) => p.id === "single_post")
          || CANVAS_PRESETS[0];
        if (targetPreset) {
          handlePresetClick(targetPreset);
          const lastMsg = [...(state.architectMessages || [])].reverse().find((m) => m.proposal?.presetId);
          if (lastMsg?.proposal) {
            const baseCfg = lastMsg.proposal.presetConfig || defaultPresetConfig(targetPreset.id, catalog);
            const nextCfg = {
              ...baseCfg,
              topic: String(fromArticlePreset.topic || fromArticlePreset.sourceArticleTitle || baseCfg.topic || "").trim(),
              pageCount: Number(fromArticlePreset.pageCount || baseCfg.pageCount || 6),
              ratio: String(fromArticlePreset.ratio || baseCfg.ratio || "3:4"),
              platform: String(fromArticlePreset.platform || baseCfg.platform || "xiaohongshu"),
              characterCount: fromArticlePreset.characterCount !== undefined ? Number(fromArticlePreset.characterCount) : Number(baseCfg.characterCount || 0),
              includeCopy: fromArticlePreset.includeCopy !== undefined ? Boolean(fromArticlePreset.includeCopy) : Boolean(baseCfg.includeCopy),
              ...(Array.isArray(fromArticlePreset.styleIds) && fromArticlePreset.styleIds.length ? { styleIds: fromArticlePreset.styleIds } : {}),
            };
            const rebuilt = buildInstantPresetProposal(targetPreset.id, nextCfg);
            Object.assign(lastMsg.proposal, rebuilt);
            lastMsg.proposal.presetConfig = {
              ...(lastMsg.proposal.presetConfig || nextCfg),
              sourceContent: String(fromArticlePreset.sourceContent || "").trim(),
              sourceArticleTitle: String(fromArticlePreset.sourceArticleTitle || nextCfg.topic || "").trim(),
              sourceArticlePath: String(fromArticlePreset.sourceArticlePath || "").trim(),
            };
            const artTitle = lastMsg.proposal.presetConfig.sourceArticleTitle;
            const artLen = lastMsg.proposal.presetConfig.sourceContent.length;
            lastMsg.content = artTitle
              ? `已载入文章《${artTitle}》（${artLen} 字）到「${targetPreset.title}」蓝图。可先选画风或角色，点「✨ AI 填充并创建」即可严格基于原文拆页出图。`
              : `已载入文章到「${targetPreset.title}」蓝图。`;
            paint({ scrollToBottom: true });
            if (fromArticlePreset.autoFill) {
              void fillAndMaterializePreset(lastMsg.proposal);
            }
          }
        }
        return;
      }
      if (assetKitId) {
        const rolePreset = CANVAS_PRESETS.find((p) => p.id === "role_series") || CANVAS_PRESETS[0];
        if (rolePreset) {
          void Promise.all([loadAssetKitsSummary(), loadAssetKitDetail(assetKitId)]).then(([, detail]) => {
            handlePresetClick(rolePreset);
            const lastMsg = [...(state.architectMessages || [])].reverse().find((m) => m.proposal?.presetId);
            if (lastMsg?.proposal && detail) {
              const ids = (detail.characters || []).slice(0, 6).map((c) => c.id);
              const nextCfg = {
                ...(lastMsg.proposal.presetConfig || {}),
                assetKitId: detail.id,
                selectedCharIds: ids,
                characterCount: Math.max(1, ids.length),
              };
              const rebuilt = buildInstantPresetProposal(lastMsg.proposal.presetId, nextCfg);
              Object.assign(lastMsg.proposal, rebuilt);
              lastMsg.proposal.presetConfig = { ...(lastMsg.proposal.presetConfig || {}), assetKitId: detail.id, selectedCharIds: ids };
              applyAssetKitToProposal(lastMsg.proposal, lastMsg.proposal.presetConfig);
              paint();
            }
          });
        }
      }
    },
    openRefactorForSavedDoc: (docId) => {
      hasAnimatedOpen = false;
      state.onboardingActive = true;
      state.activePanel = "";
      renderWorkspace();
      void bindSavedDocById(docId);
    },
    attachTranscript: (tr) => {
      const script = String(tr?.script || "").trim();
      if (!script) return;
      resetNovelPickerSelection();
      novelBooksList = null;
      targetSavedDoc = null;
      showSavedDocsView = false;
      hasAnimatedOpen = false;
      forceFreshOnOpenCanvas = Boolean(state.graph?.nodes?.length);
      state.architectMessages = [];
      state.architectDraft = "";
      state.architectAttachment = {
        kind: "transcript",
        title: String(tr?.title || "爆款视频口播稿").trim(),
        script,
        hook: String(tr?.hook || "").trim(),
        platform: String(tr?.platform || "").trim(),
        sourceUrl: String(tr?.sourceUrl || "").trim(),
      };
      state.onboardingActive = true;
      state.activePanel = "";
      renderWorkspace();
      paint({ focusInput: true });
    },
    materializeProposal: (proposal) => materializeProposal(proposal),
  };
}
