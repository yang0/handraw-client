import { api, clear, el, packImg, toast } from "../api.js";
import { createTextModelPicker } from "../skills-ui.js";
import { randomFreeStyleCode, resourceName } from "./studio-controls.js";

const ARCHITECT_PRESETS = [
  {
    id: "novel_promo",
    icon: "📖",
    badge: "5 节点漫剧",
    title: "小说漫画推文与视频工坊",
    desc: "导入全本小说选段 → AI 拆解分集与设定圣经锁脸锁声 → 漫剧混排出图 → 火山多角色 TTS 与 9:16 分格视频合成",
    mode: "blueprint",
  },
  {
    id: "xhs_batch",
    icon: "📕",
    badge: "3 节点矩阵",
    title: "小红书批量内容工厂",
    desc: "设定博主赛道身份 → AI 批量出选题(.txt) → 分镜打样后一键定量连做多篇",
    mode: "blueprint",
  },
  {
    id: "single_post",
    icon: "📝",
    badge: "配图+文案",
    title: "单篇爆款图文笔记",
    desc: "自动拆解多页视觉分镜主题，同步连好批量出图、平台文案与图文笔记组装",
    mode: "clarify",
    starterReply: "你想围绕什么具体主题做这篇图文笔记？预计出几张图、发在哪个平台？可以直接点选示例，或输入你的主题：",
    quickOptions: [
      "手冲咖啡新手 5 大避坑指南（小红书 6 图 + 文案）",
      "梨形身材秋冬通勤穿搭公式（小红书 6 图 + 文案）",
      "一人公司 AI 提效工具实测清单（公众号配图 + 文案）",
    ],
  },
  {
    id: "role_series",
    icon: "🧑‍🎨",
    badge: "锁脸连载",
    title: "固定角色多场景插画",
    desc: "挂载角色参考图锁定五官发型与穿搭，串联多个连续故事场景统一画风出图",
    mode: "clarify",
    starterReply: "太棒了！请告诉我主角的大致形象，以及你想让 TA 出现在哪几个场景里？（例如春夏秋冬日常、旅行打卡或绘本分镜）",
    quickOptions: [
      "治愈系短发女生与橘猫的春夏秋冬 4 张居家日常",
      "品牌吉祥物小熊的 6 张节气海报系列（带角色参考图）",
      "绘本主角在森林、溪边、木屋、星夜的 4 幕故事插画",
    ],
  },
  {
    id: "style_matrix",
    icon: "🎨",
    badge: "A/B 选风格",
    title: "多画风横评对比矩阵",
    desc: "用同一组画面主题交叉测试 3 款不同手绘画风，一屏直观挑出最出片的视觉风格",
    mode: "clarify",
    starterReply: "想用什么画面主题来测试不同手绘画风的效果？告诉我 1~2 个核心画面描述即可：",
    quickOptions: [
      "街角独立书店与热拿铁午后场景 × 3 种手绘画风对比",
      "国风茶室节气插画 × 3 种东方水墨/彩铅画风横评",
      "极简咖啡馆品牌 Logo 图形 × 多画风纯图测试",
    ],
  },
];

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

export function createCanvasArchitectController({
  state,
  catalog,
  recipes,
  modRes,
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
  enterBlankManualCanvas,
  recordEdit,
  renderWorkspace,
  updateStatusAndSummaries,
}) {
  const overlayHost = el("div", {
    class: "pc-architect-backdrop hidden",
    role: "region",
    "aria-label": "新建画布 AI 共创引导",
  });
  const materializeBanner = el("div", {
    class: "pc-materialize-pill hidden",
    role: "status",
    "aria-live": "polite",
  });
  workspaceArea.append(overlayHost, materializeBanner);

  let showSavedDocsView = false;
  let savedDocsQuery = "";
  let animTimers = [];
  const animatingNodeIds = new Set();
  const animatingEdgeIds = new Set();

  function clearAnimTimers() {
    animTimers.forEach((t) => clearTimeout(t));
    animTimers = [];
    animatingNodeIds.clear();
    animatingEdgeIds.clear();
    materializeBanner.classList.add("hidden");
  }

  function ensureArchitectState() {
    if (!Array.isArray(state.architectMessages)) state.architectMessages = [];
    if (typeof state.architectDraft !== "string") state.architectDraft = "";
    if (typeof state.architectBusy !== "boolean") state.architectBusy = false;
  }

  function buildInstantPresetProposal(presetId) {
    const pickedStyle = randomFreeStyleCode(catalog?.styles);
    const styleObj = (catalog?.styles || []).find((s) => String(s.number || "").toUpperCase() === String(pickedStyle || "").toUpperCase());
    const recStyles = pickedStyle
      ? [{ id: pickedStyle, name: styleObj ? resourceName(styleObj) : pickedStyle, reason: "契合当前工作流基调的推荐手绘画风" }]
      : [];

    if (presetId === "novel_promo") {
      const tpl = (builtins || []).find((t) => t.id === "tpl_novel_promo_studio");
      const tplData = tpl ? (typeof tpl.data === "string" ? JSON.parse(tpl.data) : (tpl.data || tpl)) : null;
      const nodes = tplData?.nodes
        ? JSON.parse(JSON.stringify(tplData.nodes))
        : [
            { id: "novel_book1", type: "novel_book", title: "1. 小说导入与管理", x: 24, y: 52 },
            { id: "novel_src1", type: "novel_source", title: "2. 本章原文与分集", x: 412, y: 52, narrativePov: "first_person", adaptStyle: "viral_hook", defaultImageCount: 7 },
            { id: "novel_bible1", type: "novel_bible", title: "3. 设定圣经（人物·道具·场景）", x: 800, y: 52, style: pickedStyle, narrativePov: "first_person" },
            { id: "novel_dir1", type: "novel_director", title: "4. 漫画推文导演台", x: 1196, y: 52, formatStrategy: "hybrid_promo", styleStrategy: "single", style1: pickedStyle, layout: "SB-002", comicNarration: true, comicBubble: true, ratio: "3:4", gateMode: "plan_first" },
            { id: "novel_video1", type: "novel_video", title: "5. 漫剧视频合成", x: 1592, y: 52, narratorVoiceId: "zh_male_dayi_saturn_bigtts", dialogueEnabled: true, bgmMood: "palace_suspense", sfxEnabled: true, atmosphereMode: "auto", subtitleStyle: "cinema_safe" },
          ];
      nodes.forEach((n) => {
        if (n.type === "novel_bible" && pickedStyle) n.style = pickedStyle;
        if (n.type === "novel_director" && pickedStyle) {
          n.style1 = pickedStyle;
          n.comicNarration = true;
          n.comicBubble = true;
        }
      });
      const edges = tplData?.edges
        ? JSON.parse(JSON.stringify(tplData.edges))
        : [
            { id: "e_np0", from: "novel_book1", to: "novel_src1" },
            { id: "e_np1", from: "novel_src1", to: "novel_bible1" },
            { id: "e_np2", from: "novel_src1", to: "novel_dir1" },
            { id: "e_np3", from: "novel_bible1", to: "novel_dir1" },
            { id: "e_np4", from: "novel_dir1", to: "novel_video1" },
          ];
      return {
        title: "小说漫画推文与视频工坊",
        summary: "5 节点连载漫剧流水线：全本导入选段 → 本章分集拆解 → 设定圣经锁脸锁声 → 漫剧导演台 → 火山多角色 TTS + 9:16 分格导览视频合成",
        workflowType: "novel_promo",
        nodePreview: [
          { id: "novel_book1", type: "novel_book", label: "📚 小说导入与管理", detail: "导入 .txt/.md 全本书源、检索名场面与章节管理" },
          { id: "novel_src1", type: "novel_source", label: "📖 本章原文与分集", detail: "AI 拆解高完读分集大纲与开场钩子" },
          { id: "novel_bible1", type: "novel_bible", label: "🎭 设定圣经", detail: `统一锁定人物三视图与专属配音音色 · 画风 ${pickedStyle}` },
          { id: "novel_dir1", type: "novel_director", label: "🎬 漫画推文导演台", detail: "沉浸漫剧混排（旁白✓ 气泡✓）与打样后连做 10 篇" },
          { id: "novel_video1", type: "novel_video", label: "🎞️ 漫剧视频合成", detail: "火山多角色有声演播 + 分格导览 9:16 动态漫成片" },
        ],
        recommendedStyles: recStyles,
        nodes,
        edges,
      };
    }

    const tpl = (builtins || []).find((t) => t.id === "tpl_xhs_batch_factory");
    const tplData = tpl ? (typeof tpl.data === "string" ? JSON.parse(tpl.data) : (tpl.data || tpl)) : null;
    const nodes = tplData?.nodes
      ? JSON.parse(JSON.stringify(tplData.nodes))
      : [
          { id: "persona1", type: "persona", title: "1. 博主身份", x: 40, y: 56, presetId: "preset_fashion", defaultRatio: "3:4", defaultImageCount: 6 },
          { id: "topics1", type: "topics", title: "2. 批量选题", x: 420, y: 56, defaultImageCount: 6, items: [] },
          { id: "runner1", type: "batch_runner", title: "3. 轮询出图+文", x: 820, y: 56, styleStrategy: "single", style1: pickedStyle, ratio: "3:4", gateMode: "plan_first" },
        ];
    nodes.forEach((n) => {
      if (n.type === "batch_runner" && pickedStyle) n.style1 = pickedStyle;
    });
    const edges = tplData?.edges
      ? JSON.parse(JSON.stringify(tplData.edges))
      : [
          { id: "e_xb1", from: "persona1", to: "topics1" },
          { id: "e_xb2", from: "persona1", to: "runner1" },
          { id: "e_xb3", from: "topics1", to: "runner1" },
        ];
    return {
      title: "小红书批量内容工厂",
      summary: "3 节点批量图文流水线：博主身份与 IP → AI 批量出选题(.txt) → 分镜审校与定额连跑 10 篇",
      workflowType: "xhs_batch",
      nodePreview: [
        { id: "persona1", type: "persona", label: "🪪 博主身份", detail: "定义垂直赛道、目标受众与固定 IP 出镜形象" },
        { id: "topics1", type: "topics", label: "📋 批量选题", detail: "AI 批量生成高收藏选题，支持 .txt 导入导出" },
        { id: "runner1", type: "batch_runner", label: "🔁 轮询出图+文", detail: `画风 ${pickedStyle} · 支持前两篇打样后一键连做 10 篇` },
      ],
      recommendedStyles: recStyles,
      nodes,
      edges,
    };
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

  function materializeProposal(proposal) {
    if (!proposal || !Array.isArray(proposal.nodes) || !proposal.nodes.length) {
      toast("当前方案节点为空，请重新生成方案");
      return;
    }
    clearAnimTimers();

    let targetGraph = normalizeGraphData({ nodes: proposal.nodes, edges: proposal.edges || [] }, catalog, recipes);
    const isSpecialBatch = targetGraph.nodes.some((n) => n.type === "novel_director" || n.type === "novel_video" || n.type === "batch_runner");
    if (!isSpecialBatch) {
      targetGraph = ensurePostNode(targetGraph);
    }

    // Ensure clean left-to-right non-overlapping layout for newly materialized AI graphs (#338).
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

    const nextTitle = cleanCanvasTitleCandidate(proposal.title || "", 24) || String(proposal.title || "").trim();
    if (nextTitle && nextTitle !== "未命名画布") {
      state.name = nextTitle;
      state.nameManual = false;
    }
    state.assistantRecommendedStyles = normalizeRecommendedStyles(proposal.recommendedStyles, catalog);
    state.assistantRecBarDismissed = false;
    state.activePanel = "";
    state.selectedId = orderedNodes[0]?.id || "";
    state.selectedEdgeId = "";
    state.connectFrom = "";

    const reducedMotion = Boolean(window.matchMedia?.("(prefers-reduced-motion: reduce)")?.matches);
    if (reducedMotion) {
      state.onboardingActive = false;
      state.materializing = false;
      state.graph = { format: 2, nodes: orderedNodes, edges: allEdges };
      overlayHost.classList.add("hidden");
      recordEdit(true);
      setTimeout(fitView, 20);
      toast(`✨ 已创建「${state.name}」工作流（共 ${orderedNodes.length} 个节点）`);
      return;
    }

    // Smooth choreographed materialization: fade out dialog -> staggered topological nodes -> flowing Bezier wires -> settle!
    state.materializing = true;
    const cardEl = overlayHost.querySelector(".pc-architect-card");
    if (cardEl) cardEl.classList.add("is-closing");
    overlayHost.classList.add("is-closing");

    const tStart = setTimeout(() => {
      state.onboardingActive = false;
      overlayHost.classList.add("hidden");
      overlayHost.classList.remove("is-closing");

      state.graph = { format: 2, nodes: [], edges: [] };
      clear(nodesLayer);
      while (edgeSvg.firstChild) edgeSvg.removeChild(edgeSvg.firstChild);
      frameViewportForNodes(orderedNodes);

      materializeBanner.textContent = `✨ 正在铺设「${state.name}」工作流 (0/${orderedNodes.length})…`;
      materializeBanner.classList.remove("hidden");

      const placedNodeIds = new Set();
      const placedEdgeIds = new Set();
      const stepDelayMs = 175;

      orderedNodes.forEach((node, idx) => {
        const timer = setTimeout(() => {
          materializeBanner.textContent = `✨ 正在铺设节点 (${idx + 1}/${orderedNodes.length})：${nodeShortName(node)}`;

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

          // Connect any edges whose both endpoints are now materialized on stage!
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

      const finishDelay = orderedNodes.length * stepDelayMs + 340;
      const tDone = setTimeout(() => {
        // Ensure any remaining edges whose endpoints were placed are connected cleanly.
        allEdges.forEach((edge) => {
          if (!placedEdgeIds.has(edge.id) && placedNodeIds.has(edge.from) && placedNodeIds.has(edge.to)) {
            placedEdgeIds.add(edge.id);
            state.graph.edges.push(edge);
          }
        });
        state.materializing = false;
        materializeBanner.classList.add("hidden");
        renderWorkspace();
        fitView();

        const firstCard = orderedNodes[0]
          ? Array.from(nodesLayer.children).find((c) => c.dataset?.card === String(orderedNodes[0].id))
          : null;
        if (firstCard) {
          firstCard.classList.add("is-entry-pulse");
          const tPulse = setTimeout(() => firstCard.classList.remove("is-entry-pulse"), 1300);
          animTimers.push(tPulse);
        }

        state.undoStack = [];
        state.redoStack = [];
        state.lastSnapshot = JSON.stringify({ name: state.name, graph: state.graph });
        state.dirty = true;
        updateStatusAndSummaries();
        toast(`✨ 「${state.name}」工作流搭建完成（共 ${orderedNodes.length} 个节点）`);
      }, finishDelay);
      animTimers.push(tDone);
    }, 190);
    animTimers.push(tStart);
  }

  async function submitUserTurn(rawText) {
    ensureArchitectState();
    const text = String(rawText || "").trim();
    if (!text || state.architectBusy) return;

    showSavedDocsView = false;
    state.architectDraft = "";
    state.assistantPrompt = text;
    state.architectMessages.push({
      id: "m_" + Math.random().toString(36).slice(2, 8),
      role: "user",
      content: text,
    });
    state.architectBusy = true;
    paint();

    try {
      const apiMsgs = state.architectMessages.map((m) => ({
        role: m.role,
        content: m.content,
      }));
      const res = await api("POST", "/api/canvas/architect", {
        messages: apiMsgs,
        modelRef: state.assistantModelRef || modRes?.sceneModels?.canvas || modRes?.defaultTextModel || "",
      });
      state.architectMessages.push({
        id: "m_" + Math.random().toString(36).slice(2, 8),
        role: "assistant",
        status: res?.status || (res?.proposal ? "ready" : "clarify"),
        content: String(res?.reply || "").trim() || "我已整理好思路，请查看下方方案：",
        quickOptions: Array.isArray(res?.quickOptions) ? res.quickOptions : [],
        proposal: res?.proposal || null,
      });
    } catch (e) {
      state.architectMessages.push({
        id: "m_" + Math.random().toString(36).slice(2, 8),
        role: "assistant",
        status: "clarify",
        content: `请求 AI 架构师遇到问题（${e?.message || "连接异常"}）。你可以重试、切换下方文字模型，或直接点选预置模板创建。`,
        quickOptions: ["重试刚才的想法"],
        retryText: text,
      });
    } finally {
      state.architectBusy = false;
      paint({ scrollToBottom: true });
    }
  }

  function handlePresetClick(preset) {
    ensureArchitectState();
    showSavedDocsView = false;
    if (preset.mode === "blueprint") {
      const proposal = buildInstantPresetProposal(preset.id);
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
          content: preset.id === "novel_promo"
            ? "已为你准备好 4 节点「小说漫画推文工坊」蓝图！你可以直接点击下方「✨ 确认创建节点与工作流」，也可以先告诉我小说书名、题材和偏好的叙事视角（如第一人称「我」），我帮你预填进节点后再创建。"
            : "已为你准备好 3 节点「小红书批量内容工厂」蓝图！你可以直接点击下方「✨ 确认创建节点与工作流」，或者先告诉我你的博主赛道定位（如手冲咖啡 / 梨形穿搭 / 宠物喂养），我帮你把身份和初始选题一起填好。",
          quickOptions: preset.id === "novel_promo"
            ? ["改为 9:16 竖屏漫剧比例", "改为第三人称电影感叙事", "题材设为悬疑推理解密"]
            : ["帮我定制「手冲咖啡新手避坑」博主身份与选题", "帮我定制「梨形身材通勤穿搭」博主身份与选题"],
          proposal,
        },
      ];
      paint({ scrollToBottom: true });
      return;
    }

    // Conversational clarification starter
    state.architectMessages = [
      {
        id: "m_" + Math.random().toString(36).slice(2, 8),
        role: "user",
        content: `我想做：${preset.title}`,
      },
      {
        id: "m_" + Math.random().toString(36).slice(2, 8),
        role: "assistant",
        status: "clarify",
        content: preset.starterReply,
        quickOptions: preset.quickOptions || [],
        proposal: null,
      },
    ];
    paint({ scrollToBottom: true, focusInput: true });
  }

  function renderProposalBlueprintCard(proposal) {
    const nodes = Array.isArray(proposal.nodes) ? proposal.nodes : [];
    const edges = Array.isArray(proposal.edges) ? proposal.edges : [];
    const previews = Array.isArray(proposal.nodePreview) && proposal.nodePreview.length
      ? proposal.nodePreview
      : nodes.map((n, i) => ({ id: n.id || `n_${i}`, type: n.type, label: nodeShortName(n), detail: "" }));
    const recs = normalizeRecommendedStyles(proposal.recommendedStyles, catalog);

    const wfBadgeLabel = proposal.workflowType === "novel_promo"
      ? "📖 小说推文流水线"
      : (proposal.workflowType === "xhs_batch" ? "📕 批量内容工厂" : "🎛️ 定制节点工作流");

    const chainEl = el("div", { class: "pc-architect-chain", role: "list", "aria-label": "待创建节点链路预览" });
    previews.forEach((np, idx) => {
      if (idx > 0) {
        chainEl.appendChild(el("span", { class: "pc-architect-chain-arrow", "aria-hidden": "true" }, "→"));
      }
      chainEl.appendChild(el("div", { class: "pc-architect-node-pill", role: "listitem" },
        el("div", { class: "row", style: { gap: "5px", alignItems: "center" } },
          el("span", { class: "pc-architect-node-step mono" }, String(idx + 1)),
          el("strong", null, np.label || np.type)
        ),
        np.detail ? el("small", { class: "muted" }, np.detail) : null
      ));
    });

    const stylesRow = recs.length
      ? el("div", { class: "pc-architect-styles-row" },
          el("span", { class: "muted", style: { fontSize: "11.5px", flexShrink: "0" } }, "🎨 预配画风："),
          ...recs.slice(0, 3).map((rc, i) => el("span", {
            class: "pc-architect-style-chip" + (i === 0 ? " is-primary" : ""),
            title: rc.reason || "",
          },
            rc.image ? el("img", { src: packImg(rc.image, 64), alt: "" }) : null,
            el("span", null, `${rc.id} ${rc.name !== rc.id ? rc.name : ""}`.trim())
          ))
        )
      : null;

    return el("div", { class: "pc-architect-blueprint" },
      el("div", { class: "pc-architect-blueprint-head" },
        el("div", { class: "row", style: { gap: "7px", alignItems: "center", flexWrap: "wrap" } },
          el("span", { class: "badge badge-accent" }, wfBadgeLabel),
          el("strong", { style: { fontSize: "14px" } }, proposal.title || "待创建工作流方案")
        ),
        el("span", { class: "muted mono", style: { fontSize: "11.5px" } }, `${nodes.length} 节点 · ${edges.length} 连线`)
      ),
      proposal.summary ? el("div", { class: "pc-architect-blueprint-desc" }, proposal.summary) : null,
      chainEl,
      stylesRow,
      el("div", { class: "pc-architect-blueprint-foot" },
        el("button", {
          type: "button",
          class: "btn btn-primary pc-architect-confirm-btn",
          disabled: state.architectBusy,
          onClick: () => materializeProposal(proposal),
        }, `✨ 确认创建节点与工作流（共 ${nodes.length} 个节点）`),
        el("span", { class: "muted", style: { fontSize: "11.5px" } }, "还可直接在下方继续对话微调比例、画风或增删节点")
      )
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
        listBox.appendChild(el("button", {
          type: "button",
          class: "pc-architect-doc-row",
          onClick: async () => {
            showSavedDocsView = false;
            await openCanvasDocById(d.id);
          },
        },
          el("div", { class: "col", style: { gap: "2px", minWidth: "0", textAlign: "left" } },
            el("strong", { style: { fontSize: "13px", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" } }, `📄 ${d.name || d.id}`),
            el("span", { class: "muted mono", style: { fontSize: "11px" } }, `最近更新：${formatDocRelTime(d.updatedAt)}`)
          ),
          el("span", { class: "btn btn-sm", style: { flexShrink: "0" } }, "打开画布 →")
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
        el("strong", { style: { fontSize: "13.5px" } }, `📂 选择要打开的已有画布（共 ${docs.length} 张）`),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => {
            showSavedDocsView = false;
            paint({ focusInput: true });
          },
        }, "← 返回 AI 创建向导")
      ),
      docs.length > 4 ? searchIn : null,
      listBox
    );
  }

  function paint({ scrollToBottom = false, focusInput = false } = {}) {
    ensureArchitectState();
    if (!state.onboardingActive) {
      overlayHost.classList.add("hidden");
      clear(overlayHost);
      return;
    }
    overlayHost.classList.remove("hidden");
    clear(overlayHost);

    const docs = typeof getDocs === "function" ? (getDocs() || []) : [];
    const hasTurns = state.architectMessages.length > 0;

    const topRightActs = el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
      hasTurns ? el("button", {
        type: "button",
        class: "btn btn-sm",
        disabled: state.architectBusy,
        title: "清空当前对话，回到预置工作流选择页",
        onClick: () => {
          state.architectMessages = [];
          showSavedDocsView = false;
          paint({ focusInput: true });
        },
      }, "↺ 重新选择") : null,
      docs.length > 0 ? el("button", {
        type: "button",
        class: "btn btn-sm" + (showSavedDocsView ? " btn-primary" : ""),
        onClick: () => {
          showSavedDocsView = !showSavedDocsView;
          paint();
        },
      }, `📂 打开已有画布 (${docs.length})`) : null,
      el("button", {
        type: "button",
        class: "btn btn-sm",
        title: "跳过 AI 向导，直接进入空白自由节点画布手动搭建",
        onClick: () => enterBlankManualCanvas(),
      }, "空白自由搭建 →")
    );

    const headEl = el("header", { class: "pc-architect-head" },
      el("div", { class: "col", style: { gap: "3px", minWidth: "0" } },
        el("div", { class: "row", style: { gap: "8px", alignItems: "center" } },
          el("span", { class: "pc-architect-emblem", "aria-hidden": "true" }, "✦"),
          el("h2", { class: "pc-architect-title" }, "你想在这张画布创建什么？")
        ),
        el("p", { class: "pc-architect-sub" },
          "直接描述想法或点选预置方案；需求不明确时 AI 会和你聊几句理清细节，经你确认蓝图后才正式动态铺设节点。"
        )
      ),
      topRightActs
    );

    if (showSavedDocsView) {
      const card = el("div", { class: "pc-architect-card", role: "dialog", "aria-label": "打开已有画布" },
        headEl,
        renderSavedDocsPanel(docs)
      );
      overlayHost.appendChild(card);
      return;
    }

    // Preset cards grid (shown cleanly before conversation starts)
    let presetsSection = null;
    if (!hasTurns) {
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
    }

    // Quick strip for opening recent existing canvases right from the initial screen
    let recentStrip = null;
    if (!hasTurns && docs.length > 0) {
      const topDocs = docs.slice(0, 4);
      recentStrip = el("div", { class: "pc-architect-recent-bar" },
        el("span", { class: "muted", style: { fontSize: "11.5px", flexShrink: "0", fontWeight: "600" } }, "📂 最近画布："),
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", flex: "1", minWidth: "0" } },
          ...topDocs.map((d) => el("button", {
            type: "button",
            class: "pc-architect-recent-pill",
            title: `打开已有画布「${d.name || d.id}」（${formatDocRelTime(d.updatedAt)}）`,
            onClick: () => { void openCanvasDocById(d.id); },
          }, `📄 ${d.name || d.id}`)),
          docs.length > 4 ? el("button", {
            type: "button",
            class: "pc-link-btn",
            onClick: () => {
              showSavedDocsView = true;
              paint();
            },
          }, `查看全部 ${docs.length} 张 ▸`) : null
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
            el("div", { class: "pc-architect-bubble is-user" }, msg.content)
          ));
          return;
        }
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
                  void submitUserTurn(opt);
                },
              }, opt))
            )
          : null;

        threadEl.appendChild(el("div", { class: "pc-architect-msg is-assistant" },
          el("div", { class: "pc-architect-avatar", "aria-hidden": "true" }, "✦"),
          el("div", { class: "col", style: { gap: "8px", flex: "1", minWidth: "0" } },
            el("div", { class: "pc-architect-bubble is-assistant" }, msg.content),
            msg.proposal ? renderProposalBlueprintCard(msg.proposal) : null,
            quickRow
          )
        ));
      });

      if (state.architectBusy) {
        threadEl.appendChild(el("div", { class: "pc-architect-msg is-assistant" },
          el("div", { class: "pc-architect-avatar", "aria-hidden": "true" }, "✦"),
          el("div", { class: "pc-architect-bubble is-assistant is-thinking" },
            el("span", { class: "pc-architect-dots", "aria-hidden": "true" }, el("i"), el("i"), el("i")),
            el("span", { class: "muted", style: { fontSize: "12.5px" } }, "AI 正在为你梳理节点与工作流方案…")
          )
        ));
      }
    }

    // Composer
    const inputTa = el("textarea", {
      class: "textarea pc-architect-input",
      rows: hasTurns ? "2" : "3",
      disabled: state.architectBusy,
      placeholder: hasTurns
        ? "继续补充你的回答或调整要求（回车发送，Shift+回车换行）…"
        : "说说你想创建什么？例如：我想做一部古风仙侠小说漫画推文 / 帮我做小红书图文 / 搭建品牌插画风格对比…（回车发送）",
    });
    inputTa.value = state.architectDraft || "";
    inputTa.addEventListener("input", () => {
      state.architectDraft = inputTa.value;
    });
    inputTa.addEventListener("keydown", (ev) => {
      if (ev.key === "Enter" && !ev.shiftKey && !ev.isComposing) {
        ev.preventDefault();
        void submitUserTurn(inputTa.value);
      }
    });

    const textPicker = createTextModelPicker(
      modRes,
      state.assistantModelRef || modRes?.sceneModels?.canvas || modRes?.defaultTextModel || "",
      "canvas",
      (val) => { state.assistantModelRef = val; }
    );
    textPicker.el.style.maxWidth = "230px";

    const sendBtn = el("button", {
      type: "button",
      class: "btn btn-primary",
      disabled: state.architectBusy,
      onClick: () => { void submitUserTurn(inputTa.value); },
    }, state.architectBusy ? "思考中…" : (hasTurns ? "发送回复 ↵" : "开始共创 ↵"));

    const composerBox = el("div", { class: "pc-architect-composer" },
      inputTa,
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
        el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
          el("span", { class: "muted", style: { fontSize: "11.5px" } }, "对话模型："),
          textPicker.el
        ),
        sendBtn
      )
    );

    const card = el("div", {
      class: "pc-architect-card" + (hasTurns ? " has-thread" : ""),
      role: "dialog",
      "aria-label": "AI 画布工作流共创对话框",
    },
      headEl,
      presetsSection,
      threadEl,
      composerBox,
      recentStrip
    );

    overlayHost.appendChild(card);

    if (scrollToBottom && threadEl) {
      requestAnimationFrame(() => {
        threadEl.scrollTop = threadEl.scrollHeight;
      });
    }
    if (focusInput && !state.architectBusy) {
      requestAnimationFrame(() => {
        inputTa.focus();
      });
    }
  }

  function resetForNewCanvas() {
    clearAnimTimers();
    showSavedDocsView = false;
    savedDocsQuery = "";
    state.onboardingActive = true;
    state.materializing = false;
    state.architectMessages = [];
    state.architectDraft = "";
    state.architectBusy = false;
  }

  return {
    paint,
    resetForNewCanvas,
    clearAnimTimers,
    openOnboardingDialog: () => {
      state.onboardingActive = true;
      state.activePanel = "";
      renderWorkspace();
      paint({ focusInput: true });
    },
  };
}
