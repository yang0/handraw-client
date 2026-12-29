import { SAVE_SHORTCUT_HINT, api, clear, closeModal, el, getCachedApi, getToken, inkFeedback, localImg, money, onEvent, packImg, pulseAnchor, randomId, registerSaveShortcut, showModal, toast } from "../api.js";
import { maybeHandleGenerationPermissionError, preflightGeneratePermissions } from "../economy.js";
import { createTextModelPicker, openSharedSkillPickerModal } from "../skills-ui.js";
import { computeParagraphDiff, mergeAcceptedHunks, renderCopilotMarkdown, renderInlineWordDiff } from "./article-diff.js";
import { closeArticleContextMenu, createArticleLinksController, openArticleContextMenu } from "./article-links.js";
import { createArticleLiveEditor } from "./article-live.js";
import { inspectHmarkProjectQuick, looksLikeLocalProjectPath, openHmarkImportModal } from "./article-hmark.js";
import { createArticleTypesetController } from "./article-typeset.js";
import { openPublishModal } from "./publish-modal.js";
import { importTempReferenceFile, openReferencePickerModal } from "./ref-picker.js";
import { createVaultRecallController } from "../vault-recall.js";
import { openNovelImportModal } from "./article-novel-import.js";
import { isNovelBookMarkdown, launchChapterToComic, parseFrontmatterQuick, renderNovelBookDashboard } from "./article-novel-book.js";
import {
  getFileExt,
  inferVaultFileKind,
  isVaultAssetKind,
  isVaultAssetPath,
  renderAssetViewer,
  vaultFileKindIcon,
  vaultFileKindLabel,
} from "./article-asset-viewer.js";
import { buildGroupedModelSelect } from "./create.js";
import {
  choices,
  defaultFreeStyleCode,
  extraInstructions,
  field,
  isComicStoryboardLayout,
  openResourceDialog,
  ratioControl,
  ratioToCss,
  recipeControls,
  resourceId,
  resourceName,
  resourcePicker,
  studioMount,
  studioSession,
  validRatio,
} from "./studio-controls.js";

export async function renderArticle(root, ctx, params = {}) {
  const host = studioMount(root);

  const SHOW_HIDDEN_KEY = "handraw_article_show_hidden";
  let showHiddenFiles = false;
  try {
    const savedHidden = localStorage.getItem(SHOW_HIDDEN_KEY);
    if (savedHidden === "1" || savedHidden === "true") showHiddenFiles = true;
  } catch {}
  const vaultTreeUrl = () => (showHiddenFiles ? "/api/article/vault/tree?hidden=1" : "/api/article/vault/tree");

  const vTreeUrl = vaultTreeUrl();
  const cachedStyles = getCachedApi("/api/resources/styles");
  const cachedColors = getCachedApi("/api/resources/colors");
  const cachedTones = getCachedApi("/api/resources/tones");
  const cachedModels = getCachedApi("/api/models");
  const cachedDrafts = getCachedApi("/api/docs/article");
  const cachedLayouts = getCachedApi("/api/resources/layouts");
  const cachedVault = getCachedApi(vTreeUrl);
  const cachedSkills = getCachedApi("/api/skills");

  const [stylesRes, colorsRes, tonesRes, modRes, draftsRes, layoutsRes, vaultRes, skillsRes] = await Promise.all([
    cachedStyles ? Promise.resolve(cachedStyles) : api("GET", "/api/resources/styles").catch(() => ({ items: [] })),
    cachedColors ? Promise.resolve(cachedColors) : api("GET", "/api/resources/colors").catch(() => ({ items: [] })),
    cachedTones ? Promise.resolve(cachedTones) : api("GET", "/api/resources/tones").catch(() => ({ items: [] })),
    cachedModels ? Promise.resolve(cachedModels) : api("GET", "/api/models").catch(() => ({ site: [], providers: [] })),
    cachedDrafts ? Promise.resolve(cachedDrafts) : api("GET", "/api/docs/article").catch(() => ({ items: [] })),
    cachedLayouts ? Promise.resolve(cachedLayouts) : api("GET", "/api/resources/layouts").catch(() => ({ items: [] })),
    cachedVault ? Promise.resolve(cachedVault) : api("GET", vTreeUrl).catch(() => ({ dir: "", name: "articles", exists: false, tree: [], fileCount: 0 })),
    cachedSkills ? Promise.resolve(cachedSkills) : api("GET", "/api/skills").catch(() => ({ items: [] })),
  ]);
  if (!host.isConnected) return;

  const styles = stylesRes.items || [];
  const colors = colorsRes.items || [];
  const tones = tonesRes.items || [];
  const layouts = layoutsRes.items || [];
  let drafts = draftsRes.items || [];
  let vault = vaultRes || { dir: "", name: "articles", exists: false, tree: [], fileCount: 0, vaults: [] };
  let installedSkills = (skillsRes.items || []).filter((sk) => sk.enabled !== false);

  const ARTICLE_IMAGE_MODEL_KEY = "handraw_article_image_model";
  const ARTICLE_TEXT_MODEL_KEY = "handraw_article_text_model";
  const ARTICLE_TOOL_MODE_KEY = "handraw_article_tool_mode";
  const ARTICLE_REQUIRE_APPROVAL_KEY = "handraw_article_require_approval";
  const ARTICLE_LAST_AI_SESSION_KEY = "handraw_article_last_ai_session_id";
  let savedImageModel = "";
  let savedTextModel = "";
  let savedToolMode = "workspace-write";
  let savedRequireApproval = true;
  try {
    savedImageModel = String(localStorage.getItem(ARTICLE_IMAGE_MODEL_KEY) || "").trim();
    savedTextModel = String(localStorage.getItem(ARTICLE_TEXT_MODEL_KEY) || "").trim();
    const tm = String(localStorage.getItem(ARTICLE_TOOL_MODE_KEY) || "").trim();
    if (tm === "read-only" || tm === "workspace-write" || tm === "full-access") savedToolMode = tm;
    const reqAppr = localStorage.getItem(ARTICLE_REQUIRE_APPROVAL_KEY);
    if (reqAppr === "0") savedRequireApproval = false;
  } catch {}

  const session = studioSession(host, "article", {
    docId: params.docId || "",
    activeFile: "",
    activeAsset: "",
    selectedDir: "",
    treeFocus: "", // "" | "dir" | "file" — ensures only one node is visually highlighted (#453)
    editorActive: Boolean(params.docId || params.draftContent),
    dirty: false,
    title: "",
    content: "",
    style: "",
    styleAuto: true,
    color: "",
    tone: "",
    mode: "graphic-text",
    style2: "",
    layout: "",
    mood: "",
    coverRatio: "2.35:1",
    inlineRatio: "4:3",
    includeCover: true,
    resolution: "1k",
    modelRef: savedImageModel || modRes.defaultModel || "site:gpt-image-2.6",
    textModelRef: savedTextModel || modRes.sceneModels?.articleEdit || modRes.defaultTextModel || "",
    aiSkillIds: [],
    aiDrawerOpen: false,
    rightDrawerTab: "ai", // ai | links
    aiMode: "auto", // auto | write | edit | advise
    aiWriteGenre: "auto", // auto | wechat | xhs | essay | tutorial | story
    aiWriteLength: "auto", // auto | short | medium | long
    aiWriteOutlineOnly: false,
    aiWriteUseRef: false,
    aiIgnoreRules: false,
    aiToolMode: savedToolMode, // read-only | workspace-write | full-access (#435)
    aiRequireApproval: savedRequireApproval, // interactive approval gate (#440)
    aiContextPaths: [],
    aiChatSessionId: "",
    aiChat: [],
    recommendedStyles: [],
    recommendedStyleDetails: [],
    slots: [],
    viewMode: "live", // live | source | preview | graph
    previewKind: "wechat_desktop", // wechat_desktop | wechat_mobile | markdown
    sidebarCollapsed: false,
    graphFullscreen: false,
    openTabs: [],
    activeRuns: [],
    activeRun: null,
    slotMap: [],
  });
  root = session.root;
  const state = session.state;
  if (params.draftContent) {
    state.docId = "";
    state.activeFile = "";
    state.activeAsset = "";
    state.treeFocus = "";
    state.editorActive = true;
    state.title = String(params.draftTitle || "AI 策划草稿").trim();
    state.content = String(params.draftContent || "");
    state.slots = [];
    state.viewMode = "live";
    state.dirty = true;
  }
  if (typeof state.styleAuto !== "boolean") state.styleAuto = !state.style;
  if (!Array.isArray(state.recommendedStyleDetails)) state.recommendedStyleDetails = [];
  if (!state.viewMode || state.viewMode === "editor" || state.viewMode === "source" || state.viewMode === "edgeless" || state.viewMode === "board") state.viewMode = "live";
  if (state.rightDrawerTab === "obsidian") state.rightDrawerTab = "ai";
  let sidebarBeforePreview = null;
  let wasPreviewMode = false;
  if (state.editorActive && state.viewMode === "preview") {
    state.rightDrawerTab = "ai";
    state.aiDrawerOpen = true;
    if (!state.sidebarCollapsed) {
      sidebarBeforePreview = false;
      state.sidebarCollapsed = true;
    }
    wasPreviewMode = true;
  }
  if (state.treeFocus !== "dir" && state.treeFocus !== "file") {
    state.treeFocus = (state.activeFile || state.activeAsset) ? "file" : (state.selectedDir ? "dir" : "");
  }
  if (!Array.isArray(state.openTabs)) state.openTabs = [];
  if (state.activeFile && !state.openTabs.includes(state.activeFile)) state.openTabs.push(state.activeFile);
  if (!Array.isArray(state.activeRuns)) {
    state.activeRuns = state.activeRun?.id
      ? [{ run: state.activeRun, slotMap: Array.isArray(state.slotMap) ? state.slotMap : [] }]
      : [];
  }
  state.activeRun = null;
  state.slotMap = [];
  let lastEditorViewMode = "live";
  let graphMounted = false;
  let activeAssetPreview = null;
  let assetMountedPath = "";
  let novelBookMountedDir = "";
  const submittingSlotIds = new Set();
  let planning = false;
  const AUTOSAVE_DELAY_MS = 1200;
  let editRevision = 0;
  let autoSaveTimer = null;
  let autoSaveBadgeTimer = null;
  let autoSaveStatus = ""; // "" | "saving" | "saved" | "error"
  let saveInFlight = null;
  let keepaliveSentRevision = -1;
  let articleDisposed = false;

  function canAutoSaveCurrent() {
    if (!state.editorActive || !state.dirty) return false;
    if (state.activeFile || state.docId) return true;
    return Boolean((state.title || "").trim() || (state.content || "").trim());
  }

  function collectVaultFilePaths(nodes, out = new Set()) {
    for (const n of (nodes || [])) {
      if (n.kind === "dir") collectVaultFilePaths(n.children || [], out);
      else if (n.path) out.add(String(n.path).toLowerCase());
    }
    return out;
  }

  function resolveNewAutoSavePath(rawTitle) {
    const safe = String(rawTitle || "未命名文章").replace(/[\\/:*?"<>|]/g, "-").trim() || "未命名文章";
    const prefix = state.selectedDir ? `${String(state.selectedDir).replace(/^\/+|\/+$/g, "")}/` : "";
    const existing = collectVaultFilePaths(vault?.tree || []);
    let candidate = `${prefix}${safe}.md`;
    let n = 2;
    while (existing.has(candidate.toLowerCase()) && n < 500) {
      candidate = `${prefix}${safe}-${n}.md`;
      n += 1;
    }
    return candidate;
  }

  function clearAutoSaveTimer() {
    if (autoSaveTimer) {
      clearTimeout(autoSaveTimer);
      autoSaveTimer = null;
    }
  }

  function scheduleAutoSave() {
    clearAutoSaveTimer();
    if (articleDisposed || !canAutoSaveCurrent()) return;
    autoSaveTimer = setTimeout(() => {
      autoSaveTimer = null;
      if (articleDisposed || !canAutoSaveCurrent()) return;
      void persistCurrentArticle({ silent: true, embedImages: false });
    }, AUTOSAVE_DELAY_MS);
  }

  function markDirty({ schedule = true } = {}) {
    state.dirty = true;
    editRevision += 1;
    if (autoSaveStatus === "saved" || autoSaveStatus === "error") {
      autoSaveStatus = "";
    }
    if (autoSaveBadgeTimer) {
      clearTimeout(autoSaveBadgeTimer);
      autoSaveBadgeTimer = null;
    }
    if (schedule) scheduleAutoSave();
  }

  async function flushAutoSave() {
    clearAutoSaveTimer();
    if (saveInFlight) {
      try { await saveInFlight; } catch {}
    }
    for (let attempt = 0; attempt < 2; attempt++) {
      if (!canAutoSaveCurrent()) return true;
      const ok = await persistCurrentArticle({ silent: true, embedImages: false });
      if (!ok) return false;
    }
    return !canAutoSaveCurrent();
  }

  function flushAutoSaveKeepalive() {
    session.persist();
    if (!canAutoSaveCurrent() || keepaliveSentRevision === editRevision) return;
    const tok = getToken();
    const headers = { "Content-Type": "application/json" };
    if (tok) headers["X-Handraw-Token"] = tok;
    keepaliveSentRevision = editRevision;
    try {
      if (state.activeFile || !state.docId) {
        const targetPath = state.activeFile || resolveNewAutoSavePath(state.title);
        fetch("/api/article/vault/file", {
          method: "PUT",
          headers,
          keepalive: true,
          body: JSON.stringify({
            path: targetPath,
            title: state.title || "",
            content: state.content || "",
            embedImages: false,
            slots: (state.slots || []).map((s) => ({
              role: s.role,
              anchor: s.anchor,
              title: s.title,
              imagePath: s.imagePath || "",
            })),
            meta: buildArticleMetaPayload(),
          }),
        }).catch(() => {});
      } else if (state.docId) {
        fetch(`/api/docs/article/${encodeURIComponent(state.docId)}`, {
          method: "PUT",
          headers,
          keepalive: true,
          body: JSON.stringify({
            name: state.title || "未命名文章",
            data: { ...state, activeRuns: [], activeRun: null, slotMap: [] },
          }),
        }).catch(() => {});
      }
    } catch {}
  }

  function isRunActive(run) {
    return Boolean(run?.images?.some((im) => im.status === "queued" || im.status === "running"));
  }
  function slotActiveStatus(slotId) {
    if (!slotId) return "";
    if (submittingSlotIds.has(slotId)) return "running";
    let foundQueued = false;
    for (const entry of (state.activeRuns || [])) {
      const imgs = entry.run?.images || [];
      for (let i = 0; i < imgs.length; i++) {
        if (entry.slotMap?.[i]?.id !== slotId) continue;
        if (imgs[i]?.status === "running") return "running";
        if (imgs[i]?.status === "queued") foundQueued = true;
      }
    }
    return foundQueued ? "queued" : "";
  }
  function isSlotGenerating(slotId) {
    return Boolean(slotActiveStatus(slotId));
  }
  let activeSegTextarea = null;
  let treeQuery = "";
  const EXPANDED_STORAGE_KEY = "article-vault-expanded-v2";
  let expandedDirs = new Set();

  function readExpandedMap() {
    try {
      const raw = JSON.parse(localStorage.getItem(EXPANDED_STORAGE_KEY) || "{}");
      return raw && typeof raw === "object" ? raw : {};
    } catch {
      return {};
    }
  }
  function loadExpandedForVault(dir, tree) {
    const map = readExpandedMap();
    const key = String(dir || "").toLowerCase();
    const saved = map[key];
    expandedDirs = new Set();
    if (Array.isArray(saved)) {
      saved.forEach((p) => expandedDirs.add(p));
    } else if (Array.isArray(tree)) {
      // First visit to this vault: expand top-level folders so .md files are visible immediately.
      tree.forEach((n) => { if (n.kind === "dir") expandedDirs.add(n.path); });
    }
  }
  function persistExpanded() {
    if (!vault?.dir) return;
    try {
      const map = readExpandedMap();
      map[String(vault.dir).toLowerCase()] = Array.from(expandedDirs);
      localStorage.setItem(EXPANDED_STORAGE_KEY, JSON.stringify(map));
    } catch {}
  }
  function collectAllDirPaths(nodes, out = []) {
    (nodes || []).forEach((n) => {
      if (n.kind === "dir") {
        out.push(n.path);
        collectAllDirPaths(n.children || [], out);
      }
    });
    return out;
  }
  loadExpandedForVault(vault.dir, vault.tree);

  const slotSignature = (sl) =>
    JSON.stringify([
      sl.role,
      sl.anchor,
      sl.theme,
      sl.ratio,
      sl.layout,
      state.style,
      state.fusion ? state.style2 : "",
      state.color,
      state.tone,
      state.mood,
      state.mode,
      extraInstructions(state),
    ]);

  // Hidden file input for MD/TXT/DOCX import
  const fileIn = el("input", { type: "file", accept: ".md,.markdown,.txt,.docx", class: "hidden" });
  fileIn.addEventListener("change", async () => {
    const f = fileIn.files?.[0];
    if (!f) return;
    const fd = new FormData();
    fd.append("file", f);
    try {
      if (state.dirty && !(await flushAutoSave())) {
        fileIn.value = "";
        return;
      }
      const res = await api("POST", "/api/article/import", fd);
      state.activeFile = "";
      state.docId = "";
      state.editorActive = true;
      state.viewMode = lastEditorViewMode || "live";
      if (res.title) state.title = res.title;
      state.content = res.content || "";
      state.slots = [];
      markDirty();
      liveEditor.resetEditing();
      renderAll();
      session.persist();
      pulseAnchor();
    } catch (e) {
      toast(e.message);
    }
    fileIn.value = "";
  });

  // Format helper applied to active markdown segment textarea or Live Preview block
  function getEditorTextarea() {
    if (state.viewMode === "live") {
      return liveEditor.getActiveTextarea();
    }
    return activeSegTextarea && activeSegTextarea.isConnected
      ? activeSegTextarea
      : flowBox.querySelector("textarea.ic-art-seg-ta");
  }

  function applyFormat(fmt) {
    if (fmt === "illust") {
      insertSlotAt("");
      return;
    }
    if (state.viewMode === "live") {
      liveEditor.applyFormat(fmt);
      return;
    }
    if (fmt === "wikilink") {
      const ta = getEditorTextarea();
      if (ta) linksCtrl.triggerInsertWikilink(ta);
      return;
    }
    const ta = getEditorTextarea();
    if (!ta) return;
    const start = ta.selectionStart ?? ta.value.length;
    const end = ta.selectionEnd ?? ta.value.length;
    const sel = ta.value.slice(start, end);
    const wrapLine = (prefix) => {
      const ls = ta.value.lastIndexOf("\n", Math.max(0, start - 1)) + 1;
      ta.setRangeText(prefix, ls, ls, "end");
    };
    if (fmt === "h1") wrapLine("# ");
    else if (fmt === "h2") wrapLine("## ");
    else if (fmt === "h3") wrapLine("### ");
    else if (fmt === "quote") wrapLine("> ");
    else if (fmt === "ul") wrapLine("- ");
    else if (fmt === "ol") wrapLine("1. ");
    else if (fmt === "hr") ta.setRangeText("\n---\n", start, end, "end");
    else if (fmt === "bold") ta.setRangeText(`**${sel || "加粗文本"}**`, start, end, "end");
    else if (fmt === "italic") ta.setRangeText(`*${sel || "斜体文本"}*`, start, end, "end");
    else if (fmt === "code") ta.setRangeText(sel.includes("\n") ? `\n\`\`\`\n${sel}\n\`\`\`\n` : `\`${sel || "code"}\``, start, end, "end");
    ta.dispatchEvent(new Event("input", { bubbles: true }));
    ta.focus();
  }

  // 1. Fixed Top Toolbar
  const toolsGroup = el("div", { class: "ic-wechat-tools-group" },
    ...[
      ["h1", "H1"],
      ["h2", "H2"],
      ["h3", "H3"],
    ].map(([k, lbl]) => el("button", { type: "button", class: "ic-wechat-tool-btn", onClick: () => applyFormat(k) }, lbl)),
    el("div", { class: "ic-wechat-tool-sep" }),
    ...[
      ["bold", "B"],
      ["italic", "I"],
      ["quote", "❝"],
      ["hr", "—"],
      ["ul", "•"],
      ["ol", "1."],
      ["code", "</>"],
    ].map(([k, lbl]) => el("button", { type: "button", class: "ic-wechat-tool-btn", title: lbl, onClick: () => applyFormat(k) }, lbl)),
    el("div", { class: "ic-wechat-tool-sep" }),
    el("button", { type: "button", class: "ic-wechat-tool-btn", title: "插入 Obsidian 双链 [[笔记]]", onClick: () => applyFormat("wikilink") }, "[["),
    el("button", { type: "button", class: "ic-wechat-tool-btn", title: "插入 AI 配图位", onClick: () => applyFormat("illust") }, "＋配图")
  );

  // Back / Forward note navigation history (#120)
  const navHistory = [];
  let navIndex = -1;
  const navBackBtn = el("button", {
    type: "button",
    class: "btn btn-sm ic-nav-hist-btn",
    title: "后退到上一篇笔记 (Alt+←)",
    "aria-label": "后退到上一篇笔记",
    disabled: true,
    onClick: () => navigateHistory(-1),
  }, "←");
  const navFwdBtn = el("button", {
    type: "button",
    class: "btn btn-sm ic-nav-hist-btn",
    title: "前进到下一篇笔记 (Alt+→)",
    "aria-label": "前进到下一篇笔记",
    disabled: true,
    onClick: () => navigateHistory(1),
  }, "→");
  function syncNavHistoryButtons() {
    navBackBtn.disabled = navIndex <= 0;
    navFwdBtn.disabled = navIndex < 0 || navIndex >= navHistory.length - 1;
    navBackBtn.title = navIndex > 0 ? `返回：${navHistory[navIndex - 1]} (Alt+←)` : "后退 (Alt+←)";
    navFwdBtn.title = navIndex >= 0 && navIndex < navHistory.length - 1 ? `前进：${navHistory[navIndex + 1]} (Alt+→)` : "前进 (Alt+→)";
  }
  function pushNavHistory(relPath) {
    if (!relPath) return;
    if (navIndex >= 0 && navHistory[navIndex] === relPath) return;
    navHistory.splice(navIndex + 1);
    navHistory.push(relPath);
    if (navHistory.length > 50) navHistory.shift();
    navIndex = navHistory.length - 1;
    syncNavHistoryButtons();
  }
  function navigateHistory(delta) {
    const nextIdx = navIndex + delta;
    if (nextIdx < 0 || nextIdx >= navHistory.length) return;
    const targetPath = navHistory[nextIdx];
    guardDirtyBeforeSwitch(async () => {
      navIndex = nextIdx;
      syncNavHistoryButtons();
      await openVaultFile(targetPath, { fromHistory: true });
    });
  }

  const sidebarToggleBtn = el("button", {
    type: "button",
    class: "btn btn-sm ic-sidebar-toggle-btn",
    title: "折叠或展开左侧文档目录 (Ctrl+\\)",
    "aria-label": "折叠或展开左侧文档目录",
    onClick: () => {
      state.sidebarCollapsed = !state.sidebarCollapsed;
      renderStageMode();
      session.persist();
    },
  }, "◧");

  const liveSwitchBtn = el("button", {
    type: "button",
    class: "ic-article-seg-btn",
    title: "所见即所得文章编辑",
    onClick: () => {
      state.viewMode = "live";
      lastEditorViewMode = "live";
      state.graphFullscreen = false;
      renderFlow();
      renderStageMode();
      session.persist();
    },
  }, "编辑");
  const previewSwitchBtn = el("button", {
    type: "button",
    class: "ic-article-seg-btn",
    title: "公众号桌面 / 手机成品排版预览",
    onClick: () => enterPreviewMode(),
  }, "公众号排版");
  const graphSwitchBtn = el("button", {
    type: "button",
    class: "ic-article-seg-btn",
    title: "全工作区知识库关系图谱",
    onClick: () => {
      linksCtrl.openGraphModal("global");
    },
  }, "🕸 图谱");

  const activeBreadcrumb = el("span", { class: "ic-vault-breadcrumb mono" }, "");
  const aiUndoTopBtn = el("button", {
    type: "button",
    class: "btn btn-sm hidden",
    title: "撤销最近一次应用的 AI 改稿",
    onClick: () => undoLastAiRevision(),
  }, "↩ 撤销改稿");
  const aiDrawerToggleBtn = el("button", {
    type: "button",
    class: "btn btn-sm ic-art-copilot-toggle",
    title: "打开或收起右侧 AI 写作助手 (Ctrl+L)",
    "aria-label": "打开或收起右侧 AI 写作助手",
    "aria-pressed": "false",
    onClick: () => {
      if (!pinnedSelection) {
        const liveSel = captureCurrentEditorSelection();
        if (liveSel?.text) pinnedSelection = liveSel;
      }
      if (state.aiDrawerOpen && state.rightDrawerTab !== "ai") {
        state.rightDrawerTab = "ai";
        renderStageMode();
        renderCopilotPanel();
        session.persist();
      } else {
        state.rightDrawerTab = "ai";
        toggleAiDrawer();
      }
    },
  }, "✨ AI 助手");
  const openVaultBookInComic = async (bookDir, { startAtFirst = false } = {}) => {
    const cleanDir = String(bookDir || "").trim();
    if (!cleanDir) {
      ctx?.go?.("comic");
      return;
    }
    try {
      const project = await api("POST", "/api/novel-studio/migrate-article-book", {
        articleBookDir: cleanDir,
        vaultDir: vault.dir || "",
      });
      ctx?.go?.("comic", {
        projectDir: project?.dir || "",
        tab: "read",
        startAtFirst,
      });
    } catch (e) {
      toast(e?.message || "转入有声漫失败，已打开有声漫工作台", { type: "warn" });
      ctx?.go?.("comic");
    }
  };

  const triggerOpenNovelImport = (parentDir = "") => {
    void openNovelImportModal({
      defaultParentDir: parentDir || "",
      onImported: async (res) => {
        if (res?.bookDir) {
          expandedDirs.add(res.bookDir);
          persistExpanded();
          void refreshVaultTree();
          await openVaultBookInComic(res.bookDir, { startAtFirst: true });
          return;
        }
        if (res?.indexPath) {
          novelBookMountedDir = "";
          await openVaultFile(res.indexPath);
        }
      },
    });
  };
  const triggerTurnArticleToComic = async (targetRelPath = "") => {
    if (!targetRelPath && state.dirty) {
      if (!(await flushAutoSave())) return;
    }
    const relPath = targetRelPath || state.activeFile || "";
    if (!relPath) {
      toast("请先保存或打开一篇文稿", { type: "warn" });
      return;
    }
    let content = (!targetRelPath || targetRelPath === state.activeFile) ? (state.content || "") : "";
    if (!content) {
      const fr = await api("GET", `/api/article/vault/file?path=${encodeURIComponent(relPath)}`).catch(() => null);
      content = fr?.content || "";
    }
    const { meta } = parseFrontmatterQuick(content);
    let bookDir = meta.bookDir || "";
    let bookTitle = "";
    let assetKitId = "";
    let defaultStyleId = state.style || "";
    let narrativePov = "";
    let adaptStyle = "";
    if (bookDir) {
      const br = await api("GET", `/api/article/novel/book?dir=${encodeURIComponent(bookDir)}`).catch(() => null);
      if (br?.meta) {
        bookTitle = br.meta.title || bookDir;
        assetKitId = br.meta.assetKitId || "";
        defaultStyleId = br.meta.defaultStyleId || defaultStyleId;
        narrativePov = br.meta.narrativePov || "";
        adaptStyle = br.meta.adaptStyle || "";
      }
    }
    await launchChapterToComic({
      ctx,
      chapterPath: relPath,
      chapterTitle: meta.title || (relPath === state.activeFile ? state.title : relPath.split("/").pop().replace(/\.md$/i, "")),
      bookDir,
      bookTitle,
      seq: Number(meta.seq) || 0,
      assetKitId,
      defaultStyleId,
      narrativePov,
      adaptStyle,
      canvasId: meta.canvasId || "",
    });
  };
  const openArticleToCanvasModal = async (targetRelPath = "") => {
    if (!targetRelPath && state.dirty) {
      if (!(await flushAutoSave())) return;
    }
    const relPath = targetRelPath || state.activeFile || "";
    let content = (!targetRelPath || targetRelPath === state.activeFile) ? (state.content || "") : "";
    if (!content && relPath) {
      const fr = await api("GET", `/api/article/vault/file?path=${encodeURIComponent(relPath)}`).catch(() => null);
      content = fr?.content || "";
    }
    if (!content.trim() && !relPath) {
      toast("请先保存或打开一篇文稿", { type: "warn" });
      return;
    }
    const { meta, body: cleanBody } = parseFrontmatterQuick(content);
    const articleTitle = String(
      meta.title || (relPath === state.activeFile ? state.title : "") || (relPath ? relPath.split("/").pop().replace(/\.md$/i, "") : "未命名文章")
    ).trim();
    const isNovel = Boolean(meta.bookDir || meta.canvasId);
    const isCurrentStyle = (!targetRelPath || targetRelPath === state.activeFile) && state.style ? [state.style] : [];

    const options = [
      {
        id: "single_post",
        icon: "📕",
        title: "小红书图文套图",
        desc: "3:4 竖版干货套图 + 信息图 + 同步笔记文案与组装",
        rec: !isNovel,
        defaults: { pageCount: 6, ratio: "3:4", platform: "xiaohongshu", characterCount: 0, includeCopy: true },
      },
      {
        id: "role_series",
        icon: "📖",
        title: "漫画型图文笔记",
        desc: "固定 IP 角色 + 手绘漫画故事格 + 图文配文（无封面直入第 1 幕）",
        rec: false,
        defaults: { pageCount: 6, ratio: "3:4", platform: "xiaohongshu", characterCount: 1, includeCopy: true },
      },
      {
        id: "novel_promo",
        icon: "🎬",
        title: "漫剧 / 漫画分镜",
        desc: meta.canvasId ? "续接本章已关联的 3 节点漫剧画布" : "3 节点小说剧本 → 资产定妆 → 漫画导演台",
        rec: isNovel,
        defaults: null,
      },
      {
        id: "single_poster",
        icon: "🖼️",
        title: "单张封面 / 海报",
        desc: "快速提炼核心主题，生成 1 张公众号封面或分享海报",
        rec: false,
        defaults: { pageCount: 1, ratio: "16:9", platform: "wechat", characterCount: 0, includeCopy: false },
      },
    ];

    let selectedId = isNovel ? "novel_promo" : "single_post";
    let cfg = { ...options.find((o) => o.id === selectedId)?.defaults };

    const gridEl = el("div", { class: "art-to-canvas-grid" });
    const optsEl = el("div", { class: "art-to-canvas-opts" });
    const footBtns = [];

    const pageSel = el("select", { class: "select select-sm", "aria-label": "页数" },
      ...[4, 6, 8, 10].map((n) => el("option", { value: String(n) }, `${n} 页`))
    );
    const ratioSel = el("select", { class: "select select-sm", "aria-label": "比例" },
      ...["3:4", "1:1", "9:16", "16:9"].map((r) => el("option", { value: r }, r))
    );
    const platSel = el("select", { class: "select select-sm", "aria-label": "平台" },
      el("option", { value: "xiaohongshu" }, "小红书"),
      el("option", { value: "wechat" }, "公众号"),
      el("option", { value: "douyin" }, "抖音"),
      el("option", { value: "moments" }, "朋友圈")
    );
    const charSel = el("select", { class: "select select-sm", "aria-label": "固定角色数" },
      el("option", { value: "0" }, "无固定角色"),
      el("option", { value: "1" }, "1 个主角"),
      el("option", { value: "2" }, "2 个角色"),
      el("option", { value: "3" }, "3 个角色")
    );

    pageSel.addEventListener("change", () => { cfg.pageCount = Number(pageSel.value) || 6; });
    ratioSel.addEventListener("change", () => { cfg.ratio = ratioSel.value || "3:4"; });
    platSel.addEventListener("change", () => { cfg.platform = platSel.value || "xiaohongshu"; });
    charSel.addEventListener("change", () => { cfg.characterCount = Number(charSel.value) || 0; });

    const cancelBtn = el("button", { type: "button", class: "btn", onClick: closeModal }, "取消");
    const tuneBtn = el("button", {
      type: "button",
      class: "btn",
      onClick: () => goPreset(false),
    }, "先在画布调参数");
    const goBtn = el("button", {
      type: "button",
      class: "btn btn-primary",
      onClick: () => {
        if (selectedId === "novel_promo") {
          closeModal();
          void triggerTurnArticleToComic(relPath);
        } else {
          goPreset(true);
        }
      },
    }, "✨ 送入画布并 AI 拆页");

    const goPreset = (autoFill) => {
      closeModal();
      ctx.go("canvas", {
        fromArticlePreset: {
          presetId: selectedId,
          topic: articleTitle,
          sourceContent: String(cleanBody || content || "").trim(),
          sourceArticleTitle: articleTitle,
          sourceArticlePath: relPath,
          pageCount: selectedId === "single_poster" ? 1 : Number(cfg.pageCount || 6),
          ratio: String(cfg.ratio || "3:4"),
          platform: String(cfg.platform || "xiaohongshu"),
          characterCount: Number(cfg.characterCount || 0),
          includeCopy: selectedId !== "single_poster",
          styleIds: isCurrentStyle,
          autoFill: Boolean(autoFill),
        },
      });
    };

    const syncUI = () => {
      clear(gridEl);
      options.forEach((opt) => {
        const active = selectedId === opt.id;
        gridEl.appendChild(el("button", {
          type: "button",
          class: "art-to-canvas-card" + (active ? " is-selected" : ""),
          onClick: () => {
            selectedId = opt.id;
            if (opt.defaults) cfg = { ...opt.defaults };
            syncUI();
          },
        },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px", width: "100%" } },
            el("strong", { style: { fontSize: "13.5px" } }, `${opt.icon} ${opt.title}`),
            opt.rec ? el("span", { class: "art-to-canvas-badge" }, "推荐") : null
          ),
          el("span", { class: "muted", style: { fontSize: "12px", textAlign: "left", lineHeight: "1.45" } }, opt.desc)
        ));
      });

      const isNovelOpt = selectedId === "novel_promo";
      const isPosterOpt = selectedId === "single_poster";
      optsEl.hidden = isNovelOpt;
      if (!isNovelOpt) {
        clear(optsEl);
        pageSel.value = String(cfg.pageCount || 6);
        ratioSel.value = cfg.ratio || (isPosterOpt ? "16:9" : "3:4");
        platSel.value = cfg.platform || "xiaohongshu";
        charSel.value = String(cfg.characterCount ?? (selectedId === "role_series" ? 1 : 0));
        if (!isPosterOpt) optsEl.appendChild(el("label", { class: "wk-facet-field" }, el("span", null, "页数"), pageSel));
        optsEl.appendChild(el("label", { class: "wk-facet-field" }, el("span", null, "画幅"), ratioSel));
        if (!isPosterOpt) optsEl.appendChild(el("label", { class: "wk-facet-field" }, el("span", null, "平台"), platSel));
        optsEl.appendChild(el("label", { class: "wk-facet-field" }, el("span", null, "角色"), charSel));
      }

      tuneBtn.hidden = isNovelOpt;
      goBtn.textContent = isNovelOpt
        ? (meta.canvasId ? "🎬 续接漫剧画布" : "🎬 进入漫剧画布")
        : "✨ 送入画布并 AI 拆页";
    };

    const body = el("div", { class: "col", style: { gap: "12px" } },
      el("div", { class: "muted", style: { fontSize: "12.5px" } },
        `已选中文章《${articleTitle}》（${String(cleanBody || content || "").trim().length} 字），请选择要转化的画布形态：`
      ),
      gridEl,
      optsEl
    );

    syncUI();
    footBtns.push(cancelBtn, tuneBtn, goBtn);
    showModal("🎨 将文章转为画布", body, footBtns, { className: "modal-article-to-canvas" });
  };
  const turnComicTopBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    title: "将当前文章转为小红书套图、漫画型图文笔记、漫剧分镜或封面海报",
    onClick: () => void openArticleToCanvasModal(),
  }, "🎨 转画布");
  const saveBtn = el("button", { type: "button", class: "btn btn-sm", title: `保存当前文稿（${SAVE_SHORTCUT_HINT}）`, onClick: saveDraft }, "💾 保存");

  const topbar = el("header", { class: "ic-wechat-topbar" },
    el("div", { class: "row", style: { minWidth: "0", gap: "6px" } },
      fileIn,
      sidebarToggleBtn,
      el("div", { class: "ic-nav-hist-group" }, navBackBtn, navFwdBtn),
      activeBreadcrumb,
      el("button", { type: "button", class: "btn btn-sm", title: "导入本地 MD/TXT/DOCX 文档", onClick: () => fileIn.click() }, "📄 导入"),
      el("button", { type: "button", class: "btn btn-sm", title: "导入小说并智能拆章（支持 TXT/MD/DOCX/EPUB/粘贴）", onClick: () => triggerOpenNovelImport(state.selectedDir || "") }, "📖 导入小说"),
      el("button", { type: "button", class: "btn btn-sm", title: "抓取网页正文", onClick: openURLImportDialog }, "🔗 抓取")
    ),
    toolsGroup,
    el("div", { class: "row", style: { gap: "6px" } },
      aiUndoTopBtn,
      el("div", { class: "ic-article-segmented-switch", role: "group", "aria-label": "视图模式切换" },
        liveSwitchBtn,
        previewSwitchBtn,
        graphSwitchBtn
      ),
      turnComicTopBtn,
      aiDrawerToggleBtn,
      saveBtn
    )
  );

  // 2. Left Sidebar: Obsidian-style Local Markdown Vault File Tree + Bottom Vault Switcher (#65, #66, #71)
  function makeIconSvg(d, size = 15) {
    const ns = "http://www.w3.org/2000/svg";
    const svg = document.createElementNS(ns, "svg");
    svg.setAttribute("viewBox", "0 0 16 16");
    svg.setAttribute("width", String(size));
    svg.setAttribute("height", String(size));
    svg.setAttribute("fill", "none");
    svg.setAttribute("stroke", "currentColor");
    svg.setAttribute("stroke-width", "1.45");
    svg.setAttribute("stroke-linecap", "round");
    svg.setAttribute("stroke-linejoin", "round");
    const paths = Array.isArray(d) ? d : [d];
    paths.forEach((pd) => {
      const p = document.createElementNS(ns, "path");
      p.setAttribute("d", pd);
      svg.appendChild(p);
    });
    return svg;
  }

  const ICONS = {
    newNote: ["M9.5 2H4.2A1.2 1.2 0 0 0 3 3.2v9.6A1.2 1.2 0 0 0 4.2 14h7.6a1.2 1.2 0 0 0 1.2-1.2V6.5", "M12.6 2.4a1.1 1.1 0 0 1 1.55 1.55L8.6 9.5l-2.1.55.55-2.1 5.55-5.55Z"],
    newFolder: ["M2 4.2A1.2 1.2 0 0 1 3.2 3h2.9l1.3 1.5h5.4A1.2 1.2 0 0 1 14 5.7v6.1a1.2 1.2 0 0 1-1.2 1.2H3.2A1.2 1.2 0 0 1 2 11.8V4.2Z", "M8 7v3.6", "M6.2 8.8h3.6"],
    collapse: ["M4.5 5.5 8 2.5l3.5 3", "M4.5 10.5 8 13.5l3.5-3"],
    expand: ["M4.5 6.5 8 3.5l3.5 3", "M4.5 9.5 8 12.5l3.5-3"],
    refresh: ["M13 8a5 5 0 1 1-1.35-3.42", "M13 2.5v2.7h-2.7"],
    rename: ["M11.8 2.7a1.2 1.2 0 0 1 1.7 1.7L6 11.9l-2.6.7.7-2.6 7.7-7.3Z"],
    duplicate: ["M5.5 5.5h7a1 1 0 0 1 1 1v7a1 1 0 0 1-1 1h-7a1 1 0 0 1-1-1v-7a1 1 0 0 1 1-1Z", "M10.5 5.5V3.5a1 1 0 0 0-1-1h-6a1 1 0 0 0-1 1v6a1 1 0 0 0 1 1h2"],
    reveal: ["M2.2 4.5A1.2 1.2 0 0 1 3.4 3.3h2.8l1.2 1.4h5.2a1.2 1.2 0 0 1 1.2 1.2v5.8a1.2 1.2 0 0 1-1.2 1.2H3.4a1.2 1.2 0 0 1-1.2-1.2V4.5Z"],
    copy: ["M6 2.8h5.6a1.2 1.2 0 0 1 1.2 1.2v6.6", "M4.4 5.2h5.2a1.2 1.2 0 0 1 1.2 1.2v6a1.2 1.2 0 0 1-1.2 1.2H4.4a1.2 1.2 0 0 1-1.2-1.2v-6a1.2 1.2 0 0 1 1.2-1.2Z"],
    trash: ["M3 4.5h10", "M6 4.5V3.2A1 1 0 0 1 7 2.2h2a1 1 0 0 1 1 1v1.3", "M4.5 4.5l.6 8.3a1.1 1.1 0 0 0 1.1 1h3.6a1.1 1.1 0 0 0 1.1-1l.6-8.3"],
    open: ["M9.5 2.5h4v4", "M13.5 2.5 8 8", "M11.5 9v3.3a1.2 1.2 0 0 1-1.2 1.2H3.7a1.2 1.2 0 0 1-1.2-1.2V5.7a1.2 1.2 0 0 1 1.2-1.2H7"],
  };

  const sidebarCountBadge = el("span", {
    class: "ic-vault-count-pill",
    style: { minWidth: "0", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" },
  });
  const newNoteBtn = el("button", {
    type: "button",
    class: "ic-vault-ico-btn",
    title: "新建 Markdown 文件",
    "aria-label": "新建 Markdown 文件",
    onClick: () => openNewMarkdownModal(state.selectedDir || ""),
  }, makeIconSvg(ICONS.newNote));
  const newFolderBtn = el("button", {
    type: "button",
    class: "ic-vault-ico-btn",
    title: "新建文件夹",
    "aria-label": "新建文件夹",
    onClick: () => openNewFolderModal(state.selectedDir || ""),
  }, makeIconSvg(ICONS.newFolder));
  const toggleHiddenBtn = el("button", {
    type: "button",
    class: "ic-vault-ico-btn ic-vault-hidden-btn" + (showHiddenFiles ? " is-active" : ""),
    title: showHiddenFiles ? "正在显示 . 开头的隐藏目录与文件（点击隐藏）" : "显示 . 开头的隐藏目录（如 .agents / .handraw）",
    "aria-label": "切换显示 . 开头的目录",
    "aria-pressed": String(showHiddenFiles),
    onClick: async () => {
      showHiddenFiles = !showHiddenFiles;
      try { localStorage.setItem(SHOW_HIDDEN_KEY, showHiddenFiles ? "1" : "0"); } catch {}
      toggleHiddenBtn.classList.toggle("is-active", showHiddenFiles);
      toggleHiddenBtn.setAttribute("aria-pressed", String(showHiddenFiles));
      toggleHiddenBtn.title = showHiddenFiles ? "正在显示 . 开头的隐藏目录与文件（点击隐藏）" : "显示 . 开头的隐藏目录（如 .agents / .handraw）";
      await refreshVaultTree();
      pulseAnchor();
    },
  }, ".*");
  const collapseAllBtn = el("button", {
    type: "button",
    class: "ic-vault-ico-btn",
    title: "折叠全部文件夹",
    "aria-label": "折叠或展开全部文件夹",
    onClick: () => {
      const allDirs = collectAllDirPaths(vault.tree || []);
      if (!allDirs.length) return;
      if (expandedDirs.size > 0) expandedDirs.clear();
      else allDirs.forEach((p) => expandedDirs.add(p));
      persistExpanded();
      renderSidebar();
    },
  }, makeIconSvg(ICONS.collapse));

  const vaultFilterIn = el("input", {
    type: "search",
    class: "input ic-vault-search",
    placeholder: "筛选文件（MD / 图片 / 视频 / PDF…）",
    "aria-label": "筛选本地文档与素材文件",
  });
  vaultFilterIn.addEventListener("input", () => {
    treeQuery = vaultFilterIn.value.trim().toLowerCase();
    renderSidebar();
  });

  const selectedDirBar = el("div", { class: "ic-vault-selected-dir hidden" });
  const rootDropZone = el("div", { class: "ic-vault-root-drop hidden", role: "region", "aria-label": "拖到此处移至根目录" },
    "📂 拖到此处移至根目录"
  );
  const treeBox = el("div", { class: "ic-vault-tree", role: "tree", "aria-label": "本地 Markdown 文件树" });
  let draggingVaultNode = null;
  let dragAutoExpandTimer = null;
  let dragAutoExpandPath = "";
  let pointerDragState = null;
  let dragGhostEl = null;
  let suppressVaultClickUntil = 0;

  function canDropVaultNode(src, targetDirPath) {
    if (!src || !src.path || targetDirPath === null || targetDirPath === undefined) return false;
    const dst = String(targetDirPath);
    const curParent = parentDirOf(src.path);
    if (curParent === dst) return false;
    if (src.isDir) {
      if (src.path === dst) return false;
      if (dst.startsWith(src.path + "/")) return false;
    }
    return true;
  }

  function clearVaultDragUI() {
    if (dragAutoExpandTimer) {
      clearTimeout(dragAutoExpandTimer);
      dragAutoExpandTimer = null;
    }
    dragAutoExpandPath = "";
    if (dragGhostEl) {
      dragGhostEl.remove();
      dragGhostEl = null;
    }
    document.body.classList.remove("is-vault-dragging");
    rootDropZone.classList.add("hidden");
    rootDropZone.classList.remove("is-drop-target");
    treeBox.classList.remove("is-root-drop-over");
    treeBox.querySelectorAll(".is-drop-target, .is-dragging").forEach((n) => {
      n.classList.remove("is-drop-target", "is-dragging");
    });
  }

  function highlightDropDir(targetDirPath) {
    treeBox.querySelectorAll(".is-drop-target").forEach((n) => n.classList.remove("is-drop-target"));
    rootDropZone.classList.remove("is-drop-target");
    treeBox.classList.remove("is-root-drop-over");
    if (targetDirPath === null || targetDirPath === undefined) return;
    if (!targetDirPath) {
      rootDropZone.classList.add("is-drop-target");
      treeBox.classList.add("is-root-drop-over");
      return;
    }
    const dirEl = Array.from(treeBox.querySelectorAll(".ic-vault-dir-wrap")).find(
      (n) => n.getAttribute("data-dir-path") === targetDirPath
    );
    if (dirEl) dirEl.classList.add("is-drop-target");
  }

  function scheduleAutoExpandDir(dirPath) {
    if (!dirPath || expandedDirs.has(dirPath)) {
      if (dragAutoExpandTimer) {
        clearTimeout(dragAutoExpandTimer);
        dragAutoExpandTimer = null;
        dragAutoExpandPath = "";
      }
      return;
    }
    if (dragAutoExpandPath === dirPath && dragAutoExpandTimer) return;
    if (dragAutoExpandTimer) clearTimeout(dragAutoExpandTimer);
    dragAutoExpandPath = dirPath;
    dragAutoExpandTimer = setTimeout(() => {
      dragAutoExpandTimer = null;
      dragAutoExpandPath = "";
      if (!draggingVaultNode) return;
      expandedDirs.add(dirPath);
      persistExpanded();
      renderSidebar();
      if (draggingVaultNode) {
        const selAttr = draggingVaultNode.isDir
          ? `.ic-vault-dir-wrap[data-dir-path="${CSS.escape(draggingVaultNode.path)}"]`
          : `.ic-vault-file-wrap[data-file-path="${CSS.escape(draggingVaultNode.path)}"]`;
        const freshSrc = treeBox.querySelector(selAttr);
        if (freshSrc) freshSrc.classList.add("is-dragging");
      }
      highlightDropDir(dirPath);
    }, 550);
  }

  async function moveVaultNodeToDir(src, targetDirPath) {
    if (!canDropVaultNode(src, targetDirPath)) return;
    const dstDir = String(targetDirPath || "");
    const leaf = src.path.split("/").pop();
    const toPath = dstDir ? `${dstDir}/${leaf}` : leaf;
    if (!leaf || toPath === src.path) return;
    try {
      const affectsActive = state.activeFile && (
        state.activeFile === src.path || (src.isDir && state.activeFile.startsWith(src.path + "/"))
      );
      if (affectsActive && state.dirty) {
        const saved = await flushAutoSave();
        if (!saved) return;
      }
      const res = await api("POST", "/api/article/vault/rename", {
        from: src.path,
        to: toPath,
      });
      const nextPath = res.to || toPath;
      if (!src.isDir) {
        if (Array.isArray(state.openTabs)) {
          state.openTabs = state.openTabs.map((p) => (p === src.path ? nextPath : p));
        }
        if (state.activeFile === src.path) {
          state.activeFile = nextPath;
          syncTopbarBreadcrumb();
        }
        if (state.activeAsset === src.path) {
          state.activeAsset = nextPath;
          assetMountedPath = "";
          if (state.viewMode === "asset") await openVaultAsset(nextPath, { fromHistory: true });
        }
      } else {
        const nextExpanded = new Set();
        expandedDirs.forEach((p) => nextExpanded.add(rewritePathPrefix(p, src.path, nextPath)));
        expandedDirs = nextExpanded;
        state.selectedDir = rewritePathPrefix(state.selectedDir, src.path, nextPath);
        if (Array.isArray(state.openTabs)) {
          state.openTabs = state.openTabs.map((p) => rewritePathPrefix(p, src.path, nextPath));
        }
        if (state.activeFile) {
          const rewritten = rewritePathPrefix(state.activeFile, src.path, nextPath);
          if (rewritten !== state.activeFile) {
            state.activeFile = rewritten;
            syncTopbarBreadcrumb();
          }
        }
        if (state.activeAsset) {
          const rewrittenAsset = rewritePathPrefix(state.activeAsset, src.path, nextPath);
          if (rewrittenAsset !== state.activeAsset) {
            state.activeAsset = rewrittenAsset;
            assetMountedPath = "";
            if (state.viewMode === "asset") await openVaultAsset(rewrittenAsset, { fromHistory: true });
          }
        }
      }
      if (dstDir) expandedDirs.add(dstDir);
      persistExpanded();
      await refreshVaultTree();

      // Reload active article content cleanly if it was moved or its relative media/links were rewritten (#448),
      // preserving AI chat history and avoiding broken image URLs.
      const updatedFiles = Array.isArray(res.updatedFiles) ? res.updatedFiles : [];
      const activeWasRewritten = state.activeFile && (
        affectsActive || updatedFiles.includes(state.activeFile) || res.updatedLinkFiles > 0
      );
      if (activeWasRewritten && !state.dirty) {
        try {
          const fresh = await api("GET", `/api/article/vault/file?path=${encodeURIComponent(state.activeFile)}`);
          if (fresh && typeof fresh.content === "string") {
            state.content = fresh.content;
            liveEditor.resetEditing();
            renderFlow();
            if (state.viewMode === "preview") renderPreviewStage();
          }
        } catch {}
        linksCtrl.refresh(state.activeFile || "");
        refreshWorkspaceRules();
        if (Array.isArray(state.aiChat) && state.aiChat.length > 0) {
          saveActiveAiChatSession();
        }
      }
      renderOpenTabsBar();
      renderStageMode();
      session.persist();

      const destLabel = dstDir ? `「${dstDir}」` : "根目录";
      const notes = [];
      if (res.updatedMediaCount > 0) notes.push(`已自动修正 ${res.updatedMediaCount} 处相对图片/媒体路径`);
      if (res.updatedLinkFiles > 0) notes.push(`已同步更新 ${res.updatedLinkFiles} 篇双链`);
      pulseAnchor();
    } catch (e) {
      toast(e.message || "移动失败");
    }
  }

  // Pointer-based drag-and-drop for vault sidebar (#448): immune to <button> drag-swallowing
  // and Wails WebView2 native DnD interception on Windows/macOS.
  function stopVaultPointerDrag(commitDrop) {
    const st = pointerDragState;
    if (!st) return;
    pointerDragState = null;
    window.removeEventListener("pointermove", onVaultPointerMove, true);
    window.removeEventListener("pointerup", onVaultPointerUp, true);
    window.removeEventListener("pointercancel", onVaultPointerCancel, true);
    window.removeEventListener("keydown", onVaultDragKeydown, true);
    const src = st.src;
    const wasActive = st.active;
    const targetDir = st.targetDir;
    const dropToAi = Boolean(st.dropToAi);
    draggingVaultNode = null;
    clearVaultDragUI();
    aiPaneComposer.classList.remove("is-drop-target");
    aiDropHint.classList.add("hidden");
    if (wasActive) {
      suppressVaultClickUntil = Date.now() + 280;
      if (commitDrop && dropToAi && src?.path) {
        addContextPath(src.path);
        aiInput.focus();
        pulseAnchor();
      } else if (commitDrop && targetDir !== null && canDropVaultNode(src, targetDir)) {
        moveVaultNodeToDir(src, targetDir);
      }
    }
  }

  function onVaultDragKeydown(e) {
    if (e.key === "Escape" && pointerDragState) {
      e.preventDefault();
      stopVaultPointerDrag(false);
    }
  }

  function onVaultPointerMove(e) {
    const st = pointerDragState;
    if (!st) return;
    if (!st.active) {
      const dist = Math.hypot(e.clientX - st.startX, e.clientY - st.startY);
      if (dist < 6) return;
      st.active = true;
      draggingVaultNode = st.src;
      document.body.classList.add("is-vault-dragging");
      if (st.sourceEl && st.sourceEl.isConnected) st.sourceEl.classList.add("is-dragging");
      if (parentDirOf(st.src.path) !== "") rootDropZone.classList.remove("hidden");
      const ico = st.src.isDir ? "📁" : vaultFileKindIcon(st.src.kind);
      dragGhostEl = el("div", { class: "ic-vault-drag-ghost" },
        el("span", { class: "ic-vault-drag-ghost-name" }, `${ico} ${st.src.name}`),
        el("span", { class: "ic-vault-drag-ghost-dest" }, "")
      );
      document.body.appendChild(dragGhostEl);
    }
    e.preventDefault();
    if (dragGhostEl) {
      dragGhostEl.style.transform = `translate3d(${Math.round(e.clientX + 14)}px, ${Math.round(e.clientY + 12)}px, 0)`;
    }
    // Gentle edge auto-scroll inside treeBox while dragging.
    const tbRect = treeBox.getBoundingClientRect();
    if (e.clientX >= tbRect.left && e.clientX <= tbRect.right) {
      if (e.clientY >= tbRect.top && e.clientY < tbRect.top + 32) {
        treeBox.scrollTop = Math.max(0, treeBox.scrollTop - 10);
      } else if (e.clientY <= tbRect.bottom && e.clientY > tbRect.bottom - 32) {
        treeBox.scrollTop += 10;
      }
    }
    const hit = document.elementFromPoint(e.clientX, e.clientY);
    const destSpan = dragGhostEl?.querySelector(".ic-vault-drag-ghost-dest");
    const overAiComposer = Boolean(
      hit &&
      state.aiDrawerOpen &&
      (state.rightDrawerTab || "ai") === "ai" &&
      (aiPaneComposer.contains(hit) || aiDrawer.contains(hit))
    );
    if (overAiComposer) {
      st.dropToAi = true;
      st.targetDir = null;
      highlightDropDir(null);
      scheduleAutoExpandDir("");
      aiPaneComposer.classList.add("is-drop-target");
      aiDropHint.classList.remove("hidden");
      if (destSpan) destSpan.textContent = " → 添加为 AI 参考";
      return;
    }
    st.dropToAi = false;
    aiPaneComposer.classList.remove("is-drop-target");
    aiDropHint.classList.add("hidden");

    let candDir = null;
    let directDirHover = false;
    if (hit) {
      if (hit.closest(".ic-vault-root-drop")) {
        candDir = "";
      } else {
        const dirEl = hit.closest(".ic-vault-dir-wrap[data-dir-path]");
        if (dirEl && treeBox.contains(dirEl)) {
          candDir = dirEl.getAttribute("data-dir-path") || "";
          directDirHover = true;
        } else {
          const fileEl = hit.closest(".ic-vault-file-wrap[data-file-path]");
          if (fileEl && treeBox.contains(fileEl)) {
            candDir = parentDirOf(fileEl.getAttribute("data-file-path") || "");
          } else if (hit === treeBox || hit.closest(".ic-vault-tree-empty")) {
            candDir = "";
          }
        }
      }
    }
    if (candDir !== null && canDropVaultNode(st.src, candDir)) {
      st.targetDir = candDir;
      highlightDropDir(candDir);
      if (directDirHover && candDir) scheduleAutoExpandDir(candDir);
      else scheduleAutoExpandDir("");
      if (destSpan) destSpan.textContent = ` → ${candDir || "根目录"}`;
    } else {
      st.targetDir = null;
      highlightDropDir(null);
      scheduleAutoExpandDir("");
      if (destSpan) destSpan.textContent = "";
    }
  }

  function onVaultPointerUp() {
    stopVaultPointerDrag(true);
  }

  function onVaultPointerCancel() {
    stopVaultPointerDrag(false);
  }

  treeBox.addEventListener("pointerdown", (e) => {
    if (e.button !== 0 || e.ctrlKey || e.metaKey || e.altKey || e.shiftKey) return;
    if (e.target.closest(".ic-vault-file-del, .ic-vault-dir-add")) return;
    const fileEl = e.target.closest(".ic-vault-file-wrap[data-file-path]");
    const dirEl = fileEl ? null : e.target.closest(".ic-vault-dir-wrap[data-dir-path]");
    if (!fileEl && !dirEl) return;
    const src = fileEl
      ? {
          path: fileEl.getAttribute("data-file-path") || "",
          kind: fileEl.getAttribute("data-file-kind") || "markdown",
          name: (fileEl.getAttribute("data-file-path") || "").split("/").pop() || "",
          isDir: false,
        }
      : {
          path: dirEl.getAttribute("data-dir-path") || "",
          kind: "dir",
          name: (dirEl.getAttribute("data-dir-path") || "").split("/").pop() || "",
          isDir: true,
        };
    if (!src.path) return;
    pointerDragState = {
      src,
      sourceEl: fileEl || dirEl,
      startX: e.clientX,
      startY: e.clientY,
      active: false,
      targetDir: null,
    };
    window.addEventListener("pointermove", onVaultPointerMove, true);
    window.addEventListener("pointerup", onVaultPointerUp, true);
    window.addEventListener("pointercancel", onVaultPointerCancel, true);
    window.addEventListener("keydown", onVaultDragKeydown, true);
  });

  treeBox.addEventListener("click", (e) => {
    if (Date.now() < suppressVaultClickUntil) {
      e.preventDefault();
      e.stopPropagation();
      return;
    }
  }, true);

  treeBox.addEventListener("click", (e) => {
    if (e.target === treeBox && (state.selectedDir || state.treeFocus === "dir")) {
      state.selectedDir = "";
      state.treeFocus = "";
      renderSidebar();
      session.persist();
    }
  });
  treeBox.addEventListener("contextmenu", (e) => {
    if (e.target === treeBox || e.target.closest(".ic-vault-tree-empty")) {
      openTreeContextMenu(e, { kind: "root", path: "", name: vault.name || "根目录" });
    }
  });
  const legacyDraftsWrap = el("details", { class: "ic-vault-legacy hidden" });

  const vaultSwitcherName = el("span", { class: "ic-vault-switcher-name" }, vault.name || "articles");
  const vaultSwitcherCount = el("span", { class: "ic-vault-switcher-count hidden" }, "");
  const vaultSwitcherBtn = el("button", {
    type: "button",
    class: "ic-vault-switcher-btn",
    title: vault.dir || "切换本地目录",
    "aria-haspopup": "menu",
    "aria-expanded": "false",
    onClick: (e) => {
      e.stopPropagation();
      toggleVaultPopover();
    },
  },
    el("span", { class: "ic-vault-switcher-ico", "aria-hidden": "true" }, "⇅"),
    vaultSwitcherName,
    vaultSwitcherCount
  );

  const sidebarGraphBtn = el("button", {
    type: "button",
    class: "ic-vault-ico-btn",
    title: "打开知识库关系图谱 (Graph View)",
    "aria-label": "打开知识库关系图谱",
    onClick: () => { closeVaultPopover(); linksCtrl.openGraphModal("global"); },
  }, "🕸");

  const vaultFooter = el("div", { class: "ic-vault-footer" },
    vaultSwitcherBtn,
    el("div", { class: "ic-vault-footer-actions" },
      sidebarGraphBtn,
      el("button", {
        type: "button",
        class: "ic-vault-ico-btn",
        title: "添加本地目录",
        "aria-label": "添加本地目录",
        onClick: () => { closeVaultPopover(); openAddVaultDialog(); },
      }, "＋"),
      el("button", {
        type: "button",
        class: "ic-vault-ico-btn",
        title: "管理本地目录",
        "aria-label": "管理本地目录",
        onClick: () => { closeVaultPopover(); openManageVaultsModal(); },
      }, "⚙")
    )
  );

  let articleEditorRoot = null;

  const sidebar = el("aside", { class: "ic-pv-outline ic-vault-sidebar", "aria-label": "本地 Markdown 文件树" },
    el("div", { class: "ic-vault-head", style: { flexWrap: "wrap", rowGap: "4px" } },
      el("div", { class: "ic-vault-head-title", style: { minWidth: "78px" } },
        el("strong", { class: "ic-vault-name", style: { flexShrink: "0", whiteSpace: "nowrap" } }, "本地文档"),
        sidebarCountBadge
      ),
      el("div", { class: "ic-vault-actions" },
        newNoteBtn,
        newFolderBtn,
        toggleHiddenBtn,
        collapseAllBtn,
        el("button", { type: "button", class: "ic-vault-ico-btn", title: "刷新目录树", "aria-label": "刷新目录树", onClick: refreshVaultTree }, makeIconSvg(ICONS.refresh))
      )
    ),
    vaultFilterIn,
    selectedDirBar,
    rootDropZone,
    treeBox,
    legacyDraftsWrap,
    vaultFooter
  );

  // Draggable resizer between left document sidebar and center editor (#524)
  const SIDEBAR_W_KEY = "article-left-sidebar-w";
  const DEFAULT_SIDEBAR_W = 264;
  const MIN_SIDEBAR_W = 190;
  const MAX_SIDEBAR_W = 520;
  function applySidebarWidth(px) {
    const clamped = Math.max(MIN_SIDEBAR_W, Math.min(MAX_SIDEBAR_W, Math.round(px || DEFAULT_SIDEBAR_W)));
    sidebar.style.flexBasis = `${clamped}px`;
    sidebar.style.width = `${clamped}px`;
    try { localStorage.setItem(SIDEBAR_W_KEY, String(clamped)); } catch {}
  }
  try {
    const savedSidebarW = parseInt(localStorage.getItem(SIDEBAR_W_KEY) || "", 10);
    if (savedSidebarW >= MIN_SIDEBAR_W && savedSidebarW <= MAX_SIDEBAR_W) applySidebarWidth(savedSidebarW);
    else applySidebarWidth(DEFAULT_SIDEBAR_W);
  } catch { applySidebarWidth(DEFAULT_SIDEBAR_W); }

  const sidebarResizer = el("div", {
    class: "ic-cop-resizer ic-sidebar-resizer",
    role: "separator",
    "aria-orientation": "vertical",
    "aria-label": "拖动调整左侧文档目录宽度",
    title: "拖动调整左侧宽度，双击恢复默认",
  });
  sidebarResizer.addEventListener("dblclick", () => applySidebarWidth(DEFAULT_SIDEBAR_W));
  sidebarResizer.addEventListener("mousedown", (ev) => {
    if (ev.button !== 0) return;
    ev.preventDefault();
    const startX = ev.clientX;
    const startW = sidebar.getBoundingClientRect().width || DEFAULT_SIDEBAR_W;
    sidebarResizer.classList.add("is-dragging");
    document.body.style.userSelect = "none";
    document.body.style.cursor = "col-resize";
    const onMove = (mEv) => {
      applySidebarWidth(startW + (mEv.clientX - startX));
    };
    const onUp = () => {
      sidebarResizer.classList.remove("is-dragging");
      document.body.style.userSelect = "";
      document.body.style.cursor = "";
      window.removeEventListener("mousemove", onMove);
      window.removeEventListener("mouseup", onUp);
    };
    window.addEventListener("mousemove", onMove);
    window.addEventListener("mouseup", onUp);
  });

  // 3. Center Scroll Area (Vault Empty Welcome / Paper Editor / Preview Sheet)
  const welcomeBox = el("div", { class: "ic-vault-welcome" });
  const titleInput = el("input", {
    type: "text",
    class: "ic-wechat-title-input",
    maxlength: "64",
    value: state.title || "",
    placeholder: "请输入文章主标题（留空则自动使用首行标题）",
  });
  const titleCount = el("span", { class: "ic-wechat-title-count" }, `${(state.title || "").length}/64`);
  const titleBox = el("div", { class: "ic-wechat-title-box" }, titleInput, titleCount);
  const titleDivider = el("div", { class: "ic-wechat-paper-divider" });

  function extractLeadingMarkdownH1(md) {
    let text = String(md || "").replace(/\r\n/g, "\n");
    // Skip optional YAML frontmatter at top of Markdown file
    if (text.startsWith("---\n")) {
      const endIdx = text.indexOf("\n---", 4);
      if (endIdx >= 0) {
        const after = text.indexOf("\n", endIdx + 4);
        text = after >= 0 ? text.slice(after + 1) : "";
      }
    }
    const lines = text.split("\n");
    for (const ln of lines) {
      const trimmed = ln.trim();
      if (!trimmed) continue;
      const m = trimmed.match(/^#\s+(.+)$/);
      return m ? m[1].trim() : "";
    }
    return "";
  }

  function syncTitleHeaderVisibility() {
    const leadingH1 = extractLeadingMarkdownH1(state.content);
    const hasInlineH1 = Boolean(leadingH1);
    titleBox.classList.toggle("hidden", hasInlineH1);
    titleDivider.classList.toggle("hidden", hasInlineH1);
    if (hasInlineH1 && state.title !== leadingH1) {
      state.title = leadingH1;
    }
    titleInput.value = state.title || "";
    titleCount.textContent = `${(state.title || "").length}/64`;
  }

  const articleVaultRecall = createVaultRecallController({
    label: "你的收藏夹有相关旧藏可引用",
    onPick: (h) => {
      const snippet = [h.title ? `《${h.title}》` : "", h.transcriptSnippet || h.hookFormula || h.reuseSummary || ""].filter(Boolean).join("：");
      if (!snippet) return;
      const add = `\n> 参考旧藏 ${snippet}\n`;
      state.content = (state.content || "") + add;
      markDirty();
      session.persist();
      toast("✓ 已将旧藏引用追加到文末");
    },
  });

  titleInput.addEventListener("input", () => {
    state.title = titleInput.value;
    markDirty();
    titleCount.textContent = `${state.title.length}/64`;
    syncTopbarBreadcrumb();
    session.persist();
    articleVaultRecall.update(titleInput.value);
  });

  const recStylesBar = el("div", { class: "row hidden", style: { flexWrap: "wrap" } });
  const planNotice = el("p", { class: "studio-notice", role: "status" });
  const batchSummaryBox = el("div", { class: "hidden" });
  const flowBox = el("div", { id: "art-editor-flow" });

  const paperLinksBar = el("div", { class: "ic-paper-links-bar" });
  const hmarkPasteBanner = el("div", { class: "ic-hmark-paste-bar hidden", role: "status" });
  const paperSheet = el("article", { class: "ic-wechat-paper" },
    paperLinksBar,
    hmarkPasteBanner,
    titleBox,
    titleDivider,
    articleVaultRecall.el,
    recStylesBar,
    planNotice,
    batchSummaryBox,
    flowBox
  );

  const diffReviewBox = el("section", { class: "ic-wechat-paper ic-art-diff-paper hidden", "aria-label": "AI 改稿内联审阅" });
  const previewStageBox = el("div", { class: "col hidden", style: { gap: "12px" } });
  const scrollArea = el("div", { class: "ic-wechat-scroll-area" }, welcomeBox, paperSheet, diffReviewBox, previewStageBox);
  const openTabsBar = el("div", { class: "ic-art-tabs-bar hidden", role: "tablist", "aria-label": "已打开的文档标签页" });
  const graphStageBox = el("div", { class: "ic-ws-graph-stage hidden", "aria-label": "全工作区知识库关系图谱" });
  const typesetStageBox = el("div", { class: "ic-ws-typeset-stage hidden", "aria-label": "多主题公众号排版发布台" });
  const assetStageBox = el("div", { class: "ic-ws-asset-stage hidden", "aria-label": "多格式文件只读预览" });
  const novelBookStageBox = el("div", { class: "ic-ws-novel-book-stage hidden", "aria-label": "小说书目控制台" });
  const centerCol = el("div", { class: "ic-wechat-center-col" }, openTabsBar, scrollArea, graphStageBox, typesetStageBox, assetStageBox, novelBookStageBox);

  // 3.5. Right Collapsible AI Writing Copilot + Inline Paper Diff Review + Selection Bubble (#70, #74)
  let aiEditing = false;
  let aiEditElapsedSec = 0;
  let aiEditTimer = null;
  let activeAiAbort = null;
  let activeAiTraceId = "";
  let liveAiSteps = [];
  let liveAiStreamText = "";
  let liveAiStreamRaf = 0;
  let pendingAiApproval = null;
  let aiCompacting = false;
  let aiHistoryOpen = false;
  let aiHistoryItems = [];
  let aiHistoryLoading = false;
  let aiHistoryQuery = "";
  let aiChatSaveTimer = null;
  let mcpServersCache = [];
  let lastAiUndo = null; // { title, content, msgId }
  let activeDiffReview = null; // { msgId, summary, usedSkills, prevTitle, newTitle, titleAccepted, hunks, isSelection }
  let pinnedSelection = null; // { text, start, end, segIdx }
  let selBubbleEl = null;
  let selBubbleCleanup = null;

  function closeSelectionBubble() {
    if (selBubbleCleanup) {
      selBubbleCleanup();
      selBubbleCleanup = null;
    }
    if (selBubbleEl) {
      selBubbleEl.remove();
      selBubbleEl = null;
    }
  }

  function pinSelectionToCopilot(sel, { openDrawer = true, focusInput = false, mode = null } = {}) {
    if (!sel?.text) return;
    pinnedSelection = { ...sel };
    if (mode === "edit" || mode === "advise") state.aiMode = mode;
    if (openDrawer) state.aiDrawerOpen = true;
    renderStageMode();
    renderCopilotPanel();
    session.persist();
    if (focusInput) setTimeout(() => aiInput.focus(), 40);
  }

  function showSelectionBubble(ta, segIdx, anchorX, anchorY) {
    closeSelectionBubble();
    const start = ta.selectionStart ?? 0;
    const end = ta.selectionEnd ?? 0;
    if (end - start < 2) return;
    const text = ta.value.slice(start, end).trim();
    if (text.length < 2) return;

    const sel = { text, start, end, segIdx };
    const bubble = el("div", { class: "ic-sel-bubble", role: "toolbar", "aria-label": "划词 AI 局部操作" },
      el("button", {
        type: "button",
        class: "ic-sel-bubble-btn is-accent",
        onMouseDown: (e) => e.preventDefault(),
        onClick: () => {
          closeSelectionBubble();
          pinSelectionToCopilot(sel, { openDrawer: true, focusInput: true, mode: "edit" });
        },
      }, "✨ 改写"),
      el("button", {
        type: "button",
        class: "ic-sel-bubble-btn",
        onMouseDown: (e) => e.preventDefault(),
        onClick: () => {
          closeSelectionBubble();
          pinSelectionToCopilot(sel, { openDrawer: true, mode: "edit" });
          runAiArticleEdit({ instructionOverride: "精简压缩这段话，去掉冗余修饰，保留核心意思和节奏感", modeOverride: "edit", selectionOverride: sel });
        },
      }, "精简"),
      el("button", {
        type: "button",
        class: "ic-sel-bubble-btn",
        onMouseDown: (e) => e.preventDefault(),
        onClick: () => {
          closeSelectionBubble();
          pinSelectionToCopilot(sel, { openDrawer: true, mode: "edit" });
          runAiArticleEdit({ instructionOverride: "扩写润色这段话，补充具体画面细节或有说服力的表达", modeOverride: "edit", selectionOverride: sel });
        },
      }, "扩写"),
      el("button", {
        type: "button",
        class: "ic-sel-bubble-btn",
        onMouseDown: (e) => e.preventDefault(),
        onClick: () => {
          closeSelectionBubble();
          pinSelectionToCopilot(sel, { openDrawer: true, mode: "edit" });
          runAiArticleEdit({ instructionOverride: "去掉这段话的 AI 味和书面腔，改得更像真人自然口吻", modeOverride: "edit", selectionOverride: sel });
        },
      }, "去 AI 味"),
      el("span", { class: "ic-sel-bubble-sep", "aria-hidden": "true" }),
      el("button", {
        type: "button",
        class: "ic-sel-bubble-btn",
        onMouseDown: (e) => e.preventDefault(),
        onClick: () => {
          closeSelectionBubble();
          pinSelectionToCopilot(sel, { openDrawer: true, focusInput: true, mode: "advise" });
        },
      }, "💬 问助手")
    );

    bubble.style.left = "0px";
    bubble.style.top = "0px";
    bubble.style.visibility = "hidden";
    document.body.appendChild(bubble);

    const rect = bubble.getBoundingClientRect();
    const taRect = ta.getBoundingClientRect();
    const baseX = typeof anchorX === "number" && anchorX > 0 ? anchorX - rect.width / 2 : taRect.left + taRect.width / 2 - rect.width / 2;
    const baseY = typeof anchorY === "number" && anchorY > 0 ? anchorY - rect.height - 14 : taRect.top - rect.height - 8;
    const left = Math.max(10, Math.min(baseX, window.innerWidth - rect.width - 10));
    const top = baseY < 56 ? Math.min(window.innerHeight - rect.height - 10, (anchorY || taRect.top) + 22) : baseY;
    bubble.style.left = `${Math.round(left)}px`;
    bubble.style.top = `${Math.round(top)}px`;
    bubble.style.visibility = "visible";
    selBubbleEl = bubble;

    const onDocDown = (e) => {
      if (!bubble.contains(e.target)) closeSelectionBubble();
    };
    const onKey = (e) => {
      if (e.isComposing || e.keyCode === 229) return;
      if (e.key === "Escape") closeSelectionBubble();
    };
    const onScroll = () => closeSelectionBubble();
    document.addEventListener("pointerdown", onDocDown, true);
    document.addEventListener("keydown", onKey, true);
    scrollArea.addEventListener("scroll", onScroll, { passive: true });
    selBubbleCleanup = () => {
      document.removeEventListener("pointerdown", onDocDown, true);
      document.removeEventListener("keydown", onKey, true);
      scrollArea.removeEventListener("scroll", onScroll);
    };
  }

  function undoLastAiRevision() {
    if (!lastAiUndo) return;
    state.title = lastAiUndo.title;
    state.content = lastAiUndo.content;
    markDirty();
    if (lastAiUndo.msgId && Array.isArray(state.aiChat)) {
      const m = state.aiChat.find((x) => x.id === lastAiUndo.msgId);
      if (m) m.applied = false;
    }
    lastAiUndo = null;
    activeDiffReview = null;
    renderFlow();
    syncBottomBar();
    syncTopbarBreadcrumb();
    renderStageMode();
    renderCopilotPanel();
    session.persist();
    inkFeedback("已撤销改稿", { tone: "muted", icon: "none" });
  }

  function captureCurrentEditorSelection() {
    if (state.viewMode === "live" && typeof liveEditor?.getSelectionInfo === "function") {
      const info = liveEditor.getSelectionInfo();
      if (info?.text) return { text: info.text, rawText: info.rawText, from: info.from, to: info.to, segIdx: -1 };
    }
    if (activeSegTextarea && activeSegTextarea.isConnected) {
      const start = activeSegTextarea.selectionStart ?? 0;
      const end = activeSegTextarea.selectionEnd ?? 0;
      if (end - start >= 2) {
        const rawText = activeSegTextarea.value.slice(start, end);
        const text = rawText.trim();
        if (text.length >= 2) {
          const segs = Array.from(flowBox.querySelectorAll("textarea.ic-art-seg-ta"));
          let baseOff = 0;
          let found = false;
          for (const ta of segs) {
            if (ta === activeSegTextarea) { found = true; break; }
            baseOff += ta.value.length + 1;
          }
          return {
            text,
            rawText,
            from: found ? baseOff + start : -1,
            to: found ? baseOff + end : -1,
            start,
            end,
          };
        }
      }
    }
    return null;
  }

  function isCurrentArticleBlank() {
    const raw = String(state.content || "").replace(/\r\n/g, "\n").trim();
    if (!raw) return true;
    const nonEmpty = raw.split("\n").map((l) => l.trim()).filter(Boolean);
    return nonEmpty.length === 1 && /^#+\s*/.test(nonEmpty[0]);
  }

  function openInlineDiffReview(msg) {
    if (!msg || !msg.revision) return;
    const rev = msg.revision;
    const isDraft = rev.kind === "write";
    const hunks = isDraft ? [] : computeParagraphDiff(rev.prevContent || "", rev.content || "");
    activeDiffReview = {
      msgId: msg.id,
      summary: rev.summary || (isDraft ? "已完成新文章初稿" : "已完成文章修改"),
      usedSkills: rev.usedSkills || [],
      prevTitle: rev.prevTitle || "",
      newTitle: rev.title ?? rev.prevTitle ?? "",
      newContent: rev.content || "",
      titleAccepted: true,
      hunks,
      isSelection: rev.kind === "selection",
      isDraft,
    };
    state.viewMode = lastEditorViewMode || "live";
    renderStageMode();
    renderInlineDiffReview();
    renderCopilotPanel();
    if (rev.kind === "selection") {
      requestAnimationFrame(() => {
        const firstHunk = diffReviewBox.querySelector(".ic-diff-hunk");
        if (firstHunk) firstHunk.scrollIntoView({ block: "center", behavior: "instant" });
      });
    } else {
      scrollArea.scrollTop = 0;
    }
  }

  function exitInlineDiffReview() {
    if (!activeDiffReview) return;
    activeDiffReview = null;
    renderStageMode();
    renderCopilotPanel();
  }

  function computeRelativeVaultPath(fromDir, targetVaultRel) {
    const tParts = String(targetVaultRel || "").replace(/\\/g, "/").replace(/^\/+/, "").split("/").filter(Boolean);
    if (!tParts.length) return "";
    const fParts = String(fromDir || "").replace(/\\/g, "/").replace(/^\/+|\/+$/g, "").split("/").filter(Boolean);
    let common = 0;
    while (common < fParts.length && common < tParts.length - 1 && fParts[common] === tParts[common]) {
      common++;
    }
    const ups = new Array(fParts.length - common).fill("..");
    return [...ups, ...tParts.slice(common)].join("/");
  }

  function rebaseDraftImagesForTarget(md, destFile, resolvedImages) {
    const text = String(md || "");
    if (!text || !resolvedImages || typeof resolvedImages !== "object") return text;
    if (!Object.keys(resolvedImages).length) return text;
    const destDir = parentDirOf(String(destFile || "").replace(/\\/g, "/").replace(/^\/+/, ""));
    const lines = text.split("\n");
    let inFence = false;
    let fenceChar = "";
    for (let i = 0; i < lines.length; i++) {
      const trimmed = lines[i].trim();
      if (trimmed.length >= 3 && (trimmed.startsWith("```") || trimmed.startsWith("~~~"))) {
        const ch = trimmed[0];
        if (!inFence) {
          inFence = true;
          fenceChar = ch;
        } else if (ch === fenceChar) {
          inFence = false;
        }
        continue;
      }
      if (inFence || !lines[i].includes("![")) continue;
      lines[i] = lines[i]
        .replace(/!\[\[([^\[\]\r\n]+)\]\]/g, (tok, inner) => {
          const pipeIdx = inner.indexOf("|");
          const rawTarget = (pipeIdx >= 0 ? inner.slice(0, pipeIdx) : inner).trim();
          const alias = pipeIdx >= 0 ? inner.slice(pipeIdx + 1) : "";
          const hashIdx = rawTarget.indexOf("#");
          const bare = (hashIdx >= 0 ? rawTarget.slice(0, hashIdx) : rawTarget).trim();
          const suffix = hashIdx >= 0 ? rawTarget.slice(hashIdx) : "";
          const normRel = resolvedImages[bare];
          if (!normRel) return tok;
          const nextTarget = computeRelativeVaultPath(destDir, normRel);
          if (!nextTarget || nextTarget === bare) return tok;
          return alias ? `![[${nextTarget}${suffix}|${alias}]]` : `![[${nextTarget}${suffix}]]`;
        })
        .replace(/!\[([^\]]*)\]\(([^)\r\n]+)\)/g, (tok, alt, rawHref) => {
          const trimmedHref = String(rawHref || "").trim();
          let bare = trimmedHref;
          let titleSuffix = "";
          let wrapped = false;
          if (bare.startsWith("<")) {
            const end = bare.indexOf(">");
            if (end > 1) {
              wrapped = true;
              titleSuffix = bare.slice(end + 1);
              bare = bare.slice(1, end);
            }
          } else {
            const sp = bare.search(/\s/);
            if (sp > 0) {
              titleSuffix = bare.slice(sp);
              bare = bare.slice(0, sp);
            }
          }
          const normRel = resolvedImages[bare];
          if (!normRel) return tok;
          const nextTarget = computeRelativeVaultPath(destDir, normRel);
          if (!nextTarget || nextTarget === bare) return tok;
          const formatted = (wrapped || /\s/.test(nextTarget)) ? `<${nextTarget}>` : nextTarget;
          return `![${alt}](${formatted}${titleSuffix})`;
        });
    }
    return lines.join("\n");
  }

  function applyRevisionDirect(msg, customTitle, customContent) {
    if (!msg?.revision) return;
    const isDraft = msg.revision.kind === "write";
    const nextTitle = customTitle !== undefined ? customTitle : msg.revision.title;
    let nextContent = customContent !== undefined ? customContent : msg.revision.content;
    if (isDraft && msg.revision.resolvedImages && state.activeFile) {
      nextContent = rebaseDraftImagesForTarget(nextContent, state.activeFile, msg.revision.resolvedImages);
    }
    lastAiUndo = { title: state.title || "", content: state.content || "", msgId: msg.id };
    state.title = nextTitle;
    state.content = nextContent;
    if (isDraft) {
      state.aiMode = "edit";
      state.aiWriteUseRef = false;
    }
    markDirty();
    msg.applied = true;
    msg.discarded = false;
    activeDiffReview = null;
    renderFlow();
    syncBottomBar();
    syncTopbarBreadcrumb();
    renderStageMode();
    renderCopilotPanel();
    session.persist();
    saveActiveAiChatSession();
    inkFeedback(isDraft ? "已写入当前页" : "已应用改稿", { tone: "seal" });
  }

  async function saveDraftAsNewArticle(msg, customPathOverride) {
    if (!msg?.revision) return;
    const rev = msg.revision;
    const draftTitle = String(rev.title || "").trim() || "未命名新文章";
    const draftContent = String(rev.content || "").trim();
    if (!draftContent) {
      toast("新稿内容为空，无法保存");
      return;
    }
    try {
      if (state.dirty && !(await flushAutoSave())) return;
      const rawCustom = String(customPathOverride ?? rev.targetPath ?? "").trim().replace(/\\/g, "/").replace(/^\/+/, "");
      let targetPath = rawCustom || resolveNewAutoSavePath(draftTitle);
      if (!/\.(md|markdown)$/i.test(targetPath)) targetPath += ".md";
      const rebasedContent = rev.resolvedImages
        ? rebaseDraftImagesForTarget(draftContent, targetPath, rev.resolvedImages)
        : draftContent;
      const created = await api("PUT", "/api/article/vault/file", {
        path: targetPath,
        title: draftTitle,
        content: rebasedContent,
      });
      const savedPath = created?.path || targetPath;
      rev.targetPath = savedPath;
      msg.savedPath = savedPath;
      msg.applied = true;
      msg.discarded = false;
      activeDiffReview = null;
      saveActiveAiChatSession({ immediate: true });
      const parts = String(savedPath).split("/");
      for (let i = 1; i < parts.length; i++) {
        expandedDirs.add(parts.slice(0, i).join("/"));
      }
      persistExpanded();
      state.selectedDir = parentDirOf(savedPath);
      await refreshVaultTree();
      await openVaultFile(savedPath, { newTab: true });
      await refreshWorkspaceRules();
      toast(rev.isAgentsInit
        ? `已写入 ${savedPath}，文章库写作规则已自动生效`
        : `已存为新文章 ${savedPath}，可继续精修或一键「规划配图」`);
    } catch (e) {
      toast(e.message || "保存新文章失败");
    }
  }

  function renderInlineDiffReview() {
    clear(diffReviewBox);
    const rev = activeDiffReview;
    if (!rev) return;

    const msg = (state.aiChat || []).find((m) => m.id === rev.msgId);

    // Clean full-page editorial preview for 0->1 newly written drafts & /init AGENTS.md (#419, #420)
    if (rev.isDraft) {
      const blankNow = isCurrentArticleBlank();
      const isAgents = Boolean(msg?.revision?.isAgentsInit);
      const charCount = String(rev.newContent || "").replace(/\s+/g, "").length;
      if (msg?.revision && !msg.revision.targetPath) {
        msg.revision.targetPath = isAgents
          ? "AGENTS.md"
          : (msg.revision.suggestedPath || resolveNewAutoSavePath(rev.newTitle || "未命名新文章"));
      }
      const pathIn = el("input", {
        type: "text",
        class: "ic-draft-path-in mono",
        value: msg?.revision?.targetPath || (isAgents ? "AGENTS.md" : resolveNewAutoSavePath(rev.newTitle || "未命名新文章")),
        title: "保存路径（支持子目录，例如 公众号/文章标题.md）",
        "aria-label": "新文章保存路径",
        onInput: () => {
          if (msg?.revision) msg.revision.targetPath = pathIn.value.trim();
        },
      });
      const banner = el("div", { class: "ic-diff-banner" },
        el("div", { class: "ic-diff-banner-info" },
          el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
            el("span", { class: "badge badge-accent" }, isAgents ? "📜 本库写作风格规范预览" : "✨ 新文章预览"),
            el("strong", { style: { fontSize: "13px" } }, `${(isAgents ? "本库写作风格规范" : rev.newTitle) || "未命名新文章"} · 约 ${charCount} 字`),
            ...(rev.usedSkills || []).map((u) => el("span", { class: "badge" }, `⚡ ${u.name || u.id}`))
          ),
          el("p", { class: "muted", style: { margin: 0, fontSize: "12px", lineHeight: "1.45" } }, rev.summary),
          el("div", { class: "ic-draft-path-row" },
            el("span", { class: "muted", style: { fontSize: "11.5px", flexShrink: "0" } }, "保存路径："),
            pathIn
          )
        ),
        el("div", { class: "row", style: { gap: "6px", flexShrink: 0, flexWrap: "wrap" } },
          isAgents
            ? el("button", {
                type: "button",
                class: "btn btn-sm btn-primary",
                onClick: () => msg && saveDraftAsNewArticle(msg, pathIn.value),
              }, "✓ 保存为本库写作风格规范")
            : (blankNow
              ? el("button", {
                  type: "button",
                  class: "btn btn-sm btn-primary",
                  onClick: () => msg && applyRevisionDirect(msg),
                }, "✓ 写入当前页")
              : el("button", {
                  type: "button",
                  class: "btn btn-sm btn-primary",
                  onClick: () => msg && saveDraftAsNewArticle(msg, pathIn.value),
                }, "＋ 存为新文章并打开")),
          !isAgents
            ? (blankNow
              ? el("button", {
                  type: "button",
                  class: "btn btn-sm",
                  onClick: () => msg && saveDraftAsNewArticle(msg, pathIn.value),
                }, "＋ 另存为新文章")
              : el("button", {
                  type: "button",
                  class: "btn btn-sm",
                  onClick: () => msg && applyRevisionDirect(msg),
                }, "覆盖当前页"))
            : null,
          el("button", { type: "button", class: "btn btn-sm", onClick: exitInlineDiffReview }, "退出预览")
        )
      );
      diffReviewBox.appendChild(banner);
      const previewSourceNote = msg?.revision?.targetPath || msg?.revision?.suggestedPath || state.activeFile || "";
      const previewResolvedMap = msg?.revision?.resolvedImages || null;
      const resolveDraftPreviewImg = (rawTarget) => {
        const t = String(rawTarget || "").trim();
        if (!t) return "";
        if (/^https?:\/\/|^data:|^\//i.test(t)) return t;
        const normRel = previewResolvedMap?.[t];
        const q = new URLSearchParams({ path: normRel || t, t: getToken() });
        if (!normRel && previewSourceNote) q.set("from", previewSourceNote);
        return `/files/vault-asset?${q.toString()}`;
      };
      const previewBody = el("div", { class: "ic-draft-preview-body" }, renderCopilotMarkdown(rev.newContent || "", { resolveImageSrc: resolveDraftPreviewImg }));
      diffReviewBox.appendChild(previewBody);
      return;
    }

    const titleChanged = (rev.prevTitle || "") !== (rev.newTitle || "");
    const changedHunks = rev.hunks.filter((h) => h.kind !== "same");
    const totalChanges = changedHunks.length + (titleChanged ? 1 : 0);
    const acceptedCount = changedHunks.filter((h) => h.accepted).length + (titleChanged && rev.titleAccepted ? 1 : 0);

    const applySelected = () => {
      const mergedTitle = titleChanged ? (rev.titleAccepted ? rev.newTitle : rev.prevTitle) : rev.prevTitle;
      const mergedContent = mergeAcceptedHunks(rev.hunks);
      if (msg) {
        applyRevisionDirect(msg, mergedTitle, mergedContent);
      } else {
        lastAiUndo = { title: state.title || "", content: state.content || "", msgId: "" };
        state.title = mergedTitle;
        state.content = mergedContent;
        markDirty();
        activeDiffReview = null;
        renderFlow();
        syncBottomBar();
        syncTopbarBreadcrumb();
        renderStageMode();
        renderCopilotPanel();
        session.persist();
        inkFeedback("已应用改动", { tone: "seal" });
      }
    };

    const banner = el("div", { class: "ic-diff-banner" },
      el("div", { class: "ic-diff-banner-info" },
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
          el("span", { class: "badge badge-accent" }, rev.isSelection ? "局部改写审阅" : "AI 改稿审阅"),
          el("strong", { style: { fontSize: "13px" } }, `共 ${totalChanges} 处改动 · 已勾选 ${acceptedCount} 处`),
          ...(rev.usedSkills || []).map((u) => el("span", { class: "badge" }, `⚡ ${u.name || u.id}`))
        ),
        el("p", { class: "muted", style: { margin: 0, fontSize: "12px", lineHeight: "1.45" } }, rev.summary)
      ),
      el("div", { class: "row", style: { gap: "6px", flexShrink: 0, flexWrap: "wrap" } },
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => {
            const allOn = acceptedCount === totalChanges;
            rev.titleAccepted = !allOn;
            changedHunks.forEach((h) => { h.accepted = !allOn; });
            renderInlineDiffReview();
          },
        }, acceptedCount === totalChanges ? "全部不采纳" : "全部采纳"),
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          disabled: acceptedCount === 0,
          onClick: applySelected,
        }, `✓ 应用已选 (${acceptedCount})`),
        el("button", { type: "button", class: "btn btn-sm", onClick: exitInlineDiffReview }, "退出审阅")
      )
    );
    diffReviewBox.appendChild(banner);

    // Title diff section
    if (titleChanged) {
      const titleHunkEl = el("div", {
        class: "ic-diff-hunk" + (rev.titleAccepted ? " is-accepted" : " is-rejected"),
        dataset: { hunkKind: "title" },
      },
        el("div", { class: "ic-diff-hunk-head" },
          el("span", { class: "ic-diff-hunk-tag" }, "标题改动"),
          el("button", {
            type: "button",
            class: "ic-diff-hunk-toggle" + (rev.titleAccepted ? " is-on" : ""),
            onClick: () => {
              rev.titleAccepted = !rev.titleAccepted;
              renderInlineDiffReview();
            },
          }, rev.titleAccepted ? "✓ 采纳此改动" : "✕ 保留原标题")
        ),
        el("div", { class: "ic-diff-hunk-title" },
          rev.titleAccepted
            ? renderInlineWordDiff(rev.prevTitle, rev.newTitle)
            : el("span", null, rev.prevTitle || "（无标题）")
        )
      );
      diffReviewBox.appendChild(titleHunkEl);
    } else if (rev.prevTitle) {
      diffReviewBox.appendChild(el("h1", { class: "ic-diff-static-title" }, rev.prevTitle));
    }

    diffReviewBox.appendChild(el("div", { class: "ic-wechat-paper-divider" }));

    // Body paragraph hunks
    const bodyFlow = el("div", { class: "ic-diff-body" });
    if (totalChanges === 0) {
      bodyFlow.appendChild(el("p", { class: "muted", style: { textAlign: "center", padding: "24px 0" } }, "AI 改稿结果与原文内容完全一致，没有文本差异。"));
    }
    rev.hunks.forEach((h) => {
      if (h.kind === "same") {
        bodyFlow.appendChild(el("div", { class: "ic-diff-same" }, h.oldText));
        return;
      }
      const kindLabel = h.kind === "add" ? "新增段落" : (h.kind === "del" ? "删除段落" : "修改段落");
      const contentBox = el("div", { class: "ic-diff-hunk-body" });
      if (!h.accepted) {
        contentBox.appendChild(el("span", { class: "ic-diff-kept-orig" }, h.oldText || "（不新增此段）"));
      } else if (h.kind === "change") {
        contentBox.appendChild(renderInlineWordDiff(h.oldText, h.newText));
      } else if (h.kind === "add") {
        contentBox.appendChild(el("ins", { class: "ic-diff-ins" }, h.newText));
      } else {
        contentBox.appendChild(el("del", { class: "ic-diff-del" }, h.oldText));
      }

      bodyFlow.appendChild(el("div", {
        class: "ic-diff-hunk" + (h.accepted ? " is-accepted" : " is-rejected"),
        dataset: { hunkId: h.id, hunkKind: h.kind },
      },
        el("div", { class: "ic-diff-hunk-head" },
          el("span", { class: "ic-diff-hunk-tag" }, kindLabel),
          el("button", {
            type: "button",
            class: "ic-diff-hunk-toggle" + (h.accepted ? " is-on" : ""),
            onClick: () => {
              h.accepted = !h.accepted;
              renderInlineDiffReview();
            },
          }, h.accepted ? "✓ 采纳" : "✕ 保留原文")
        ),
        contentBox
      ));
    });
    diffReviewBox.appendChild(bodyFlow);
  }

  // Copilot Sidebar Controls (#136: per-harness sub-model picker)
  const textModelPicker = createTextModelPicker(modRes, state.textModelRef, "articleEdit", (nextRef) => {
    state.textModelRef = nextRef;
    try { localStorage.setItem(ARTICLE_TEXT_MODEL_KEY, nextRef || ""); } catch {}
    session.persist();
  });
  state.textModelRef = textModelPicker.getValue();
  const newAiChatSessionId = () => `acs_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 7)}`;

  const getAiSessionKey = () => `article:${state.aiChatSessionId || state.activeFile || state.docId || "draft"}`;

  function formatRelativeChatTime(iso) {
    if (!iso) return "";
    const ts = Date.parse(iso);
    if (!Number.isFinite(ts)) return "";
    const diffSec = Math.max(0, Math.floor((Date.now() - ts) / 1000));
    if (diffSec < 60) return "刚刚";
    if (diffSec < 3600) return `${Math.floor(diffSec / 60)} 分钟前`;
    const d = new Date(ts);
    const now = new Date();
    const hh = String(d.getHours()).padStart(2, "0");
    const mm = String(d.getMinutes()).padStart(2, "0");
    if (d.toDateString() === now.toDateString()) return `今天 ${hh}:${mm}`;
    return `${String(d.getMonth() + 1).padStart(2, "0")}/${String(d.getDate()).padStart(2, "0")} ${hh}:${mm}`;
  }

  async function flushAiChatSessionSave(snapshot) {
    const snap = snapshot || {
      id: state.aiChatSessionId,
      activeFile: state.activeFile || "",
      articleTitle: state.title || "",
      mode: state.aiMode || "auto",
      toolMode: state.aiToolMode || "workspace-write",
      messages: Array.isArray(state.aiChat) ? state.aiChat.slice(-60) : [],
    };
    if (!snap.messages || snap.messages.length === 0) return;
    if (!snap.id) {
      snap.id = newAiChatSessionId();
      if (!snapshot) state.aiChatSessionId = snap.id;
    }
    try { localStorage.setItem(ARTICLE_LAST_AI_SESSION_KEY, snap.id); } catch {}
    try {
      await api("PUT", `/api/article/ai-sessions/${encodeURIComponent(snap.id)}`, {
        activeFile: snap.activeFile,
        articleTitle: snap.articleTitle,
        mode: snap.mode,
        toolMode: snap.toolMode,
        messages: snap.messages,
      });
    } catch {}
  }

  function saveActiveAiChatSession({ immediate = false } = {}) {
    if (!Array.isArray(state.aiChat) || state.aiChat.length === 0) return;
    if (!state.aiChatSessionId) state.aiChatSessionId = newAiChatSessionId();
    if (aiChatSaveTimer) {
      clearTimeout(aiChatSaveTimer);
      aiChatSaveTimer = null;
    }
    if (immediate) {
      const snap = {
        id: state.aiChatSessionId,
        activeFile: state.activeFile || "",
        articleTitle: state.title || "",
        mode: state.aiMode || "auto",
        toolMode: state.aiToolMode || "workspace-write",
        messages: state.aiChat.slice(-60),
      };
      flushAiChatSessionSave(snap);
      return;
    }
    aiChatSaveTimer = setTimeout(() => {
      aiChatSaveTimer = null;
      flushAiChatSessionSave();
    }, 350);
  }

  async function refreshAiHistoryList() {
    aiHistoryLoading = true;
    renderAiHistoryPanel();
    try {
      const res = await api("GET", "/api/article/ai-sessions?limit=80");
      aiHistoryItems = Array.isArray(res?.items) ? res.items : [];
    } catch {
      aiHistoryItems = [];
    } finally {
      aiHistoryLoading = false;
      renderAiHistoryPanel();
    }
  }

  async function loadAiChatSessionById(sessionId, { silent = false } = {}) {
    if (!sessionId) return false;
    try {
      const res = await api("GET", `/api/article/ai-sessions/${encodeURIComponent(sessionId)}`);
      const sess = res?.session;
      if (!sess) return false;
      state.aiChatSessionId = sess.id || sessionId;
      state.aiChat = Array.isArray(sess.messages) ? sess.messages : [];
      activeDiffReview = null;
      pinnedSelection = null;
      aiHistoryOpen = false;
      try { localStorage.setItem(ARTICLE_LAST_AI_SESSION_KEY, state.aiChatSessionId); } catch {}
      renderAiHistoryPanel();
      renderStageMode();
      renderCopilotPanel();
      session.persist();
      if (!silent) pulseAnchor();
      return true;
    } catch (e) {
      if (!silent) toast(e.message || "读取历史对话失败");
      return false;
    }
  }

  async function restoreAiChatForContext({ activeFile = "", allowGlobalFallback = false, signal = undefined } = {}) {
    try {
      const res = await api("GET", "/api/article/ai-sessions?limit=50", undefined, signal ? { signal } : {});
      if (signal?.aborted || articleDisposed) return false;
      if (activeFile && state.activeFile !== activeFile) return false;
      const items = Array.isArray(res?.items) ? res.items : [];
      aiHistoryItems = items;
      if (!items.length) return false;
      let target = null;
      if (activeFile) {
        target = items.find((it) => it.activeFile === activeFile) || null;
      }
      if (!target && allowGlobalFallback) {
        let lastId = "";
        try { lastId = String(localStorage.getItem(ARTICLE_LAST_AI_SESSION_KEY) || "").trim(); } catch {}
        if (lastId) target = items.find((it) => it.id === lastId) || null;
        if (!target) target = items[0] || null;
      }
      if (!target) return false;
      // Avoid overwriting if user already started chatting while fetch was in flight.
      if (Array.isArray(state.aiChat) && state.aiChat.length > 0) return false;
      return await loadAiChatSessionById(target.id, { silent: true });
    } catch {
      return false;
    }
  }

  function startNewAiChatSession({ silent = false } = {}) {
    if (aiEditing) {
      if (!silent) toast("请先等待或停止当前 AI 执行");
      return;
    }
    if (Array.isArray(state.aiChat) && state.aiChat.length > 0) {
      saveActiveAiChatSession({ immediate: true });
    }
    state.aiChatSessionId = newAiChatSessionId();
    state.aiChat = [];
    activeDiffReview = null;
    pinnedSelection = null;
    aiHistoryOpen = false;
    api("POST", "/api/harnesses/session/reset", { sessionKey: getAiSessionKey() }).catch(() => {});
    renderAiHistoryPanel();
    renderStageMode();
    renderCopilotPanel();
    session.persist();
    if (!silent) pulseAnchor();
    setTimeout(() => aiInput.focus(), 40);
  }

  // Workspace Harness rules & @-mention / slash-command state (#420)
  let workspaceRules = { vaultDir: "", rules: [], totalChars: 0, hasRootAgents: false, localSkills: [], dirs: [] };
  const aiRulesPillWrap = el("div", { class: "ic-cop-rules-wrap" });
  const aiMcpPillWrap = el("div", { class: "ic-cop-rules-wrap" });

  function renderMcpStatusPill() {
    clear(aiMcpPillWrap);
    const enabled = (mcpServersCache || []).filter((x) => x && x.enabled);
    const totalTools = enabled.reduce((acc, x) => acc + (Number(x.toolCount) || 0), 0);
    const tip = enabled.length
      ? `已启用 MCP 服务（点击查看）：\n${enabled.map((x) => `• ${x.name || x.id}${x.toolCount ? ` (${x.toolCount} 工具)` : ""}`).join("\n")}`
      : "尚未启用 MCP 服务（点击前往「设置 → MCP 服务」配置）";
    aiMcpPillWrap.appendChild(el("button", {
      type: "button",
      class: "ic-cop-rules-pill" + (enabled.length ? "" : " is-muted"),
      title: tip,
      onClick: () => {
        if (!enabled.length) {
          ctx?.go?.("settings");
          toast("请在「设置 → MCP 服务」中添加或扫描导入本机 MCP");
          return;
        }
        const list = el("div", { class: "col", style: { gap: "8px" } },
          ...enabled.map((x) => el("div", { class: "card col", style: { gap: "4px", padding: "10px 12px" } },
            el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
              el("strong", null, `${x.name || x.id}`),
              el("span", { class: "badge badge-ok" }, x.toolCount ? `${x.toolCount} 个工具` : "已启用")
            ),
            el("div", { class: "muted mono", style: { fontSize: "11.5px" } },
              x.transport === "http" ? (x.url || "") : [x.command || "", ...(x.args || [])].join(" ")
            )
          ))
        );
        showModal("当前已启用的 MCP 服务", list, [
          el("button", { type: "button", class: "btn", onClick: () => { closeModal(); ctx?.go?.("settings"); } }, "去设置管理 MCP"),
          el("button", { type: "button", class: "btn btn-primary", onClick: closeModal }, "关闭"),
        ]);
      },
    }, enabled.length ? `🔌 ${enabled.length} MCP${totalTools ? `·${totalTools}` : ""}` : "🔌 MCP"));
  }

  async function refreshMcpStatusPill() {
    try {
      const r = await api("GET", "/api/mcp/servers");
      mcpServersCache = Array.isArray(r?.items) ? r.items : [];
    } catch {
      mcpServersCache = [];
    }
    renderMcpStatusPill();
  }

  function renderWorkspaceRulesBadge() {
    clear(aiRulesPillWrap);
    const rules = Array.isArray(workspaceRules?.rules) ? workspaceRules.rules : [];
    const localSkills = Array.isArray(workspaceRules?.localSkills) ? workspaceRules.localSkills : [];
    const muted = Boolean(state.aiIgnoreRules);

    if (rules.length > 0) {
      const tipLines = rules.map((r) => `• ${r.path} (${r.scope === "root" ? "根目录" : "子目录"} · ${r.chars} 字)`);
      if (localSkills.length > 0) {
        tipLines.push(`• 本库内置 Skill：${localSkills.map((s) => s.name || s.id).join("、")}`);
      }
      tipLines.push("点击打开规则文件编辑");
      const label = rules.length > 1 ? `📜 文风规范 · ${rules.length}份` : "📜 文风规范";
      const openTarget = rules[rules.length - 1]?.path || "AGENTS.md";
      aiRulesPillWrap.append(
        el("button", {
          type: "button",
          class: "ic-cop-rules-pill" + (muted ? " is-muted" : " is-active"),
          title: tipLines.join("\n"),
          onClick: () => {
            openVaultFile(openTarget, { newTab: true });
          },
        }, label),
        el("button", {
          type: "button",
          class: "ic-cop-rules-mute",
          title: muted ? "当前已暂停使用个人文风规范，点击恢复" : "点击临时暂停使用个人文风规范",
          "aria-pressed": String(muted),
          onClick: () => {
            state.aiIgnoreRules = !state.aiIgnoreRules;
            renderWorkspaceRulesBadge();
            session.persist();
            pulseAnchor();
          },
        }, muted ? "已暂停" : "生效中")
      );
    } else {
      aiRulesPillWrap.appendChild(el("button", {
        type: "button",
        class: "ic-cop-rules-pill is-init",
        title: "扫描当前文章库里的代表作，自动提炼本库写作风格规范",
        disabled: aiEditing,
        onClick: () => runInitAgents(""),
      }, "✨ 学习文风"));
    }
  }

  async function refreshWorkspaceRules({ signal = undefined, expectedPath = "" } = {}) {
    try {
      const targetPath = expectedPath || state.activeFile || "";
      const q = targetPath ? `?path=${encodeURIComponent(targetPath)}` : "";
      const res = await api("GET", `/api/article/vault/rules${q}`, undefined, signal ? { signal } : {});
      if (signal?.aborted || articleDisposed) return;
      if (expectedPath && state.activeFile !== expectedPath) return;
      if (res && typeof res === "object") {
        workspaceRules = res;
      }
    } catch {
      if (signal?.aborted) return;
    }
    if (articleDisposed) return;
    if (state.aiDrawerOpen) {
      renderWorkspaceRulesBadge();
      renderAiSkillsBar();
    }
  }

  const aiModeAutoBtn = el("button", {
    type: "button",
    class: "ic-cop-mode-btn",
    title: "自动判断你要写新稿、改当前文章还是聊思路",
    onClick: () => {
      state.aiMode = "auto";
      renderCopilotPanel();
      session.persist();
    },
  }, "自动");
  const aiModeWriteBtn = el("button", {
    type: "button",
    class: "ic-cop-mode-btn",
    title: "从 0 到 1 写一篇新文章或先拟大纲（不覆盖已有文章）",
    onClick: () => {
      state.aiMode = "write";
      pinnedSelection = null;
      renderCopilotPanel();
      session.persist();
      aiInput.focus();
    },
  }, "写新稿");
  const aiModeEditBtn = el("button", {
    type: "button",
    class: "ic-cop-mode-btn",
    title: "修改润色当前文章或选中的局部片段",
    onClick: () => {
      state.aiMode = "edit";
      renderCopilotPanel();
      session.persist();
    },
  }, "改当前稿");
  const aiModeAdviseBtn = el("button", {
    type: "button",
    class: "ic-cop-mode-btn",
    title: "聊选题思路、查资料、诊断文章结构或起标题",
    onClick: () => {
      state.aiMode = "advise";
      renderCopilotPanel();
      session.persist();
    },
  }, "聊思路");

  const aiWriteGenreSel = el("select", {
    class: "ic-cop-mini-sel",
    title: "目标体裁与平台风格（可选）",
    "aria-label": "目标体裁",
    onChange: () => {
      state.aiWriteGenre = aiWriteGenreSel.value || "auto";
      session.persist();
    },
  },
    el("option", { value: "auto" }, "体裁：自动"),
    el("option", { value: "wechat" }, "公众号深文"),
    el("option", { value: "xhs" }, "小红书干货"),
    el("option", { value: "essay" }, "观点随笔"),
    el("option", { value: "tutorial" }, "实操教程"),
    el("option", { value: "story" }, "故事特写")
  );
  aiWriteGenreSel.value = state.aiWriteGenre || "auto";

  const aiWriteLengthSel = el("select", {
    class: "ic-cop-mini-sel",
    title: "期望篇幅（可选）",
    "aria-label": "目标篇幅",
    onChange: () => {
      state.aiWriteLength = aiWriteLengthSel.value || "auto";
      session.persist();
    },
  },
    el("option", { value: "auto" }, "篇幅：自动"),
    el("option", { value: "short" }, "短篇 ~800字"),
    el("option", { value: "medium" }, "中篇 ~1800字"),
    el("option", { value: "long" }, "长文 ~3000字")
  );
  aiWriteLengthSel.value = state.aiWriteLength || "auto";

  const aiWriteOutlineBtn = el("button", {
    type: "button",
    class: "ic-cop-outline-toggle",
    title: "开启后先输出备选标题与结构大纲，确认后再一键生成全文",
    onClick: () => {
      state.aiWriteOutlineOnly = !state.aiWriteOutlineOnly;
      renderCopilotPanel();
      session.persist();
    },
  }, "🧭 先拟大纲");

  const aiWriteBar = el("div", { class: "ic-cop-write-bar hidden" },
    aiWriteGenreSel,
    aiWriteLengthSel,
    aiWriteOutlineBtn
  );
  const aiWriteCtxBar = el("div", { class: "ic-cop-write-ctx hidden" });

  const aiNewChatBtn = el("button", {
    type: "button",
    class: "ic-vault-ico-btn",
    title: "新建对话（当前聊天会自动保存在历史记录中）",
    "aria-label": "新建对话",
    onClick: () => startNewAiChatSession(),
  }, "＋");

  const aiHistoryBtn = el("button", {
    type: "button",
    class: "ic-vault-ico-btn",
    title: "历史对话记录（退出重启自动保留）",
    "aria-label": "历史对话记录",
    onClick: () => {
      aiHistoryOpen = !aiHistoryOpen;
      renderAiHistoryPanel();
      if (aiHistoryOpen) refreshAiHistoryList();
    },
  }, "🕘");

  const aiClearChatBtn = el("button", {
    type: "button",
    class: "ic-vault-ico-btn",
    title: "清空并删除当前这段对话",
    "aria-label": "清空对话记录",
    onClick: () => {
      const oldId = state.aiChatSessionId;
      state.aiChat = [];
      state.aiChatSessionId = newAiChatSessionId();
      activeDiffReview = null;
      pinnedSelection = null;
      if (oldId) {
        api("DELETE", `/api/article/ai-sessions/${encodeURIComponent(oldId)}`).catch(() => {});
        aiHistoryItems = aiHistoryItems.filter((it) => it.id !== oldId);
      }
      api("POST", "/api/harnesses/session/reset", { sessionKey: getAiSessionKey() }).catch(() => {});
      renderAiHistoryPanel();
      renderStageMode();
      renderCopilotPanel();
      session.persist();
    },
  }, makeIconSvg(ICONS.trash, 14));

  const aiCloseDrawerBtn = el("button", {
    type: "button",
    class: "ic-vault-ico-btn",
    title: "收起 AI 写作助手 (Ctrl+L)",
    "aria-label": "收起 AI 写作助手",
    onClick: () => toggleAiDrawer(false),
  }, "×");

  const aiHistoryPanel = el("div", { class: "ic-cop-hist-panel hidden" });

  function renderAiHistoryPanel() {
    aiHistoryBtn.classList.toggle("is-active", aiHistoryOpen);
    aiHistoryBtn.setAttribute("aria-pressed", String(aiHistoryOpen));
    aiHistoryPanel.classList.toggle("hidden", !aiHistoryOpen);
    if (!aiHistoryOpen) return;
    clear(aiHistoryPanel);

    const searchIn = el("input", {
      type: "search",
      class: "ic-cop-hist-search",
      placeholder: "搜索历史对话标题、文章或内容…",
      value: aiHistoryQuery,
      onInput: (e) => {
        aiHistoryQuery = String(e.target.value || "");
        renderHistoryListOnly();
      },
    });
    const listWrap = el("div", { class: "ic-cop-hist-list" });

    const renderHistoryListOnly = () => {
      clear(listWrap);
      if (aiHistoryLoading && aiHistoryItems.length === 0) {
        listWrap.appendChild(el("div", { class: "muted ic-cop-hist-empty" }, "正在读取历史记录…"));
        return;
      }
      const q = aiHistoryQuery.trim().toLowerCase();
      const filtered = (aiHistoryItems || []).filter((it) => {
        if (!q) return true;
        const hay = `${it.title || ""}\n${it.articleTitle || ""}\n${it.activeFile || ""}\n${it.preview || ""}`.toLowerCase();
        return hay.includes(q);
      });
      if (!filtered.length) {
        listWrap.appendChild(el("div", { class: "muted ic-cop-hist-empty" },
          q ? "未找到匹配的历史对话" : "还没有历史对话，开始提问后会自动保存"
        ));
        return;
      }

      const curFile = state.activeFile || "";
      const curGroup = curFile ? filtered.filter((it) => it.activeFile === curFile) : [];
      const otherGroup = curFile ? filtered.filter((it) => it.activeFile !== curFile) : filtered;

      const renderRow = (it) => {
        const isCurrent = Boolean(state.aiChatSessionId && it.id === state.aiChatSessionId);
        const fileShort = it.activeFile ? it.activeFile.split("/").pop() : "";
        return el("div", {
          class: "ic-cop-hist-item" + (isCurrent ? " is-active" : ""),
          onClick: () => {
            if (isCurrent) {
              aiHistoryOpen = false;
              renderAiHistoryPanel();
              return;
            }
            if (Array.isArray(state.aiChat) && state.aiChat.length > 0) {
              saveActiveAiChatSession({ immediate: true });
            }
            loadAiChatSessionById(it.id);
          },
        },
          el("div", { class: "ic-cop-hist-item-top" },
            el("strong", { class: "ic-cop-hist-title", title: it.title || "未命名对话" }, it.title || "未命名对话"),
            el("div", { class: "row", style: { gap: "4px", flexShrink: "0", alignItems: "center" } },
              isCurrent ? el("span", { class: "badge badge-accent", style: { fontSize: "10px", padding: "0 5px" } }, "当前") : null,
              el("button", {
                type: "button",
                class: "ic-cop-hist-del",
                title: "删除这条历史对话",
                onClick: async (e) => {
                  e.stopPropagation();
                  try {
                    await api("DELETE", `/api/article/ai-sessions/${encodeURIComponent(it.id)}`);
                    aiHistoryItems = aiHistoryItems.filter((x) => x.id !== it.id);
                    if (state.aiChatSessionId === it.id) {
                      state.aiChatSessionId = newAiChatSessionId();
                      state.aiChat = [];
                      renderCopilotPanel();
                      session.persist();
                    }
                    renderHistoryListOnly();
                    pulseAnchor(null, "muted");
                  } catch (err) {
                    toast(err.message || "删除失败");
                  }
                },
              }, "✕")
            )
          ),
          el("div", { class: "ic-cop-hist-meta" },
            el("span", null, formatRelativeChatTime(it.updatedAt)),
            el("span", null, `${it.messageCount || 0} 条`),
            fileShort ? el("span", { class: "ic-cop-hist-file mono", title: it.activeFile }, `📄 ${fileShort}`) : null
          ),
          it.preview ? el("div", { class: "ic-cop-hist-preview" }, it.preview) : null
        );
      };

      if (curGroup.length > 0) {
        listWrap.appendChild(el("div", { class: "ic-cop-hist-sec" }, `当前文章 (${curGroup.length})`));
        curGroup.forEach((it) => listWrap.appendChild(renderRow(it)));
      }
      if (otherGroup.length > 0) {
        listWrap.appendChild(el("div", { class: "ic-cop-hist-sec" },
          curGroup.length > 0 ? `其他历史对话 (${otherGroup.length})` : `最近对话 (${otherGroup.length})`
        ));
        otherGroup.forEach((it) => listWrap.appendChild(renderRow(it)));
      }
    };

    renderHistoryListOnly();
    aiHistoryPanel.appendChild(
      el("div", { class: "ic-cop-hist-head" },
        el("strong", null, "🕘 历史对话记录"),
        el("div", { class: "row", style: { gap: "4px" } },
          el("button", { type: "button", class: "btn btn-sm", onClick: () => startNewAiChatSession() }, "＋ 新对话"),
          el("button", {
            type: "button",
            class: "ic-vault-ico-btn",
            title: "关闭历史列表",
            onClick: () => { aiHistoryOpen = false; renderAiHistoryPanel(); },
          }, "×")
        )
      )
    );
    aiHistoryPanel.appendChild(searchIn);
    aiHistoryPanel.appendChild(listWrap);
  }

  const copilotFeed = el("div", { class: "ic-cop-feed", role: "log", "aria-live": "polite" });
  const copilotSelectionChip = el("div", { class: "ic-cop-sel-chip hidden" });
  const aiContextStrip = el("div", { class: "ic-art-ai-skills ic-cop-ctx-strip hidden" });
  const aiSkillsStrip = el("div", { class: "ic-art-ai-skills hidden" });
  const aiMentionMenu = el("div", { class: "ic-cop-mention-menu hidden", role: "listbox", "aria-label": "引用文件或快捷命令" });

  const aiInput = el("textarea", {
    class: "ic-cop-input",
    rows: "2",
    placeholder: "说说你想写什么、或怎么修改当前文章…（Ctrl+Enter 发送）",
    "aria-label": "AI 写作助手指令输入框",
  });
  const resizeAiInput = () => {
    aiInput.style.height = "auto";
    aiInput.style.height = `${Math.min(132, Math.max(52, aiInput.scrollHeight))}px`;
  };

  // @ Vault Context Mentions & / Slash Commands palette (#420)
  let copilotMenuState = null; // { kind: "at" | "slash", query: string, tokenStart: number, tokenEnd: number, items: [], activeIdx: number }

  // Breadth-first collection so every root-level folder & note in the vault
  // appears first before deeper descendants (#545).
  function listVaultRefItemsInDir(nodes, dirPath = "") {
    const target = String(dirPath || "").replace(/^\/+|\/+$/g, "");
    let children = Array.isArray(nodes) ? nodes : [];
    if (target) {
      const findChildren = (list) => {
        for (const n of (Array.isArray(list) ? list : [])) {
          if (!n) continue;
          if (n.kind === "dir" && n.path === target) return Array.isArray(n.children) ? n.children : [];
          if (n.kind === "dir" && Array.isArray(n.children)) {
            const hit = findChildren(n.children);
            if (hit) return hit;
          }
        }
        return null;
      };
      children = findChildren(nodes) || [];
    }
    const dirs = [];
    const files = [];
    const refIconForKind = (k) => {
      if (k === "image") return "🖼";
      if (k === "pdf") return "📕";
      if (k === "video") return "🎬";
      if (k === "audio") return "🎵";
      return "📄";
    };
    const refTypeLabel = (k, inSubdir) => {
      if (k === "image") return "图片";
      if (k === "pdf") return "PDF";
      if (k === "video") return "视频";
      if (k === "audio") return "音频";
      return inSubdir ? "" : "根目录笔记";
    };
    const isRefFileKind = (k) => k === "file" || k === "text" || k === "image" || k === "pdf" || k === "video" || k === "audio";
    for (const n of children) {
      if (!n || !n.path) continue;
      if (n.kind === "dir") {
        if (/^(node_modules|vendor)$/i.test(n.name || "")) continue;
        const cnt = Array.isArray(n.children) ? n.children.filter((c) => c && (c.kind === "dir" || isRefFileKind(c.kind))).length : 0;
        dirs.push({
          kind: "dir",
          path: n.path,
          label: n.name || n.path,
          desc: cnt > 0 ? `${cnt} 项` : "空目录",
        });
      } else if (isRefFileKind(n.kind)) {
        const display = n.kind === "file" ? String(n.name || n.path).replace(/\.(md|markdown)$/i, "") : String(n.name || n.path);
        files.push({
          kind: n.kind,
          icon: refIconForKind(n.kind),
          path: n.path,
          label: display,
          desc: refTypeLabel(n.kind, Boolean(target)),
        });
      }
    }
    return [...dirs, ...files];
  }

  function collectVaultRefCandidates(nodes) {
    const out = [];
    const queue = [];
    const refIconForKind = (k) => {
      if (k === "image") return "🖼";
      if (k === "pdf") return "📕";
      if (k === "video") return "🎬";
      if (k === "audio") return "🎵";
      return "📄";
    };
    const isRefFileKind = (k) => k === "file" || k === "text" || k === "image" || k === "pdf" || k === "video" || k === "audio";
    for (const n of (Array.isArray(nodes) ? nodes : [])) {
      if (n && n.path) queue.push({ node: n, depth: 0 });
    }
    while (queue.length > 0 && out.length < 600) {
      const { node: n, depth } = queue.shift();
      if (n.kind === "dir") {
        if (!/^(node_modules|vendor)$/i.test(n.name || "")) {
          out.push({
            kind: "dir",
            path: n.path,
            depth,
            label: `${n.name || n.path}/`,
            desc: depth === 0 ? "根目录文件夹" : n.path,
          });
          if (Array.isArray(n.children)) {
            for (const ch of n.children) {
              if (ch && ch.path) queue.push({ node: ch, depth: depth + 1 });
            }
          }
        }
      } else if (isRefFileKind(n.kind)) {
        const display = n.kind === "file" ? String(n.name || n.path).replace(/\.(md|markdown)$/i, "") : String(n.name || n.path);
        out.push({
          kind: n.kind,
          icon: refIconForKind(n.kind),
          path: n.path,
          depth,
          label: display,
          desc: depth === 0 ? (n.kind === "file" ? "根目录笔记" : n.path) : n.path,
        });
      }
    }
    return out;
  }

  // Active drag payload when dragging a note/folder from the left vault sidebar
  // into the AI 写作助手 composer (#545).
  let draggingVaultRef = null;

  function addContextPath(p) {
    const clean = String(p || "").trim().replace(/\/+$/, "");
    if (!clean) return;
    if (!Array.isArray(state.aiContextPaths)) state.aiContextPaths = [];
    if (!state.aiContextPaths.some((x) => x.toLowerCase() === clean.toLowerCase())) {
      if (state.aiContextPaths.length >= 8) {
        toast("单次最多挂载 8 个 @ 参考上下文");
        return;
      }
      state.aiContextPaths.push(clean);
    }
    renderAiContextBar();
    session.persist();
  }

  function renderAiContextBar() {
    clear(aiContextStrip);
    const list = Array.isArray(state.aiContextPaths) ? state.aiContextPaths : [];
    aiContextStrip.classList.toggle("hidden", list.length === 0);
    list.forEach((p) => {
      const leaf = p.split("/").pop() || p;
      aiContextStrip.appendChild(el("span", { class: "ic-art-skill-chip ic-cop-ctx-chip", title: `@${p}` },
        el("span", null, `📎 ${leaf}`),
        el("button", {
          type: "button",
          class: "ic-art-skill-chip-x",
          "aria-label": `移除引用 ${p}`,
          onClick: () => {
            state.aiContextPaths = (state.aiContextPaths || []).filter((x) => x !== p);
            renderAiContextBar();
            session.persist();
          },
        }, "×")
      ));
    });
  }

  let copilotMenuOutsideHandler = null;
  function detachCopilotMenuOutsideHandler() {
    if (copilotMenuOutsideHandler) {
      document.removeEventListener("pointerdown", copilotMenuOutsideHandler, true);
      copilotMenuOutsideHandler = null;
    }
  }
  function attachCopilotMenuOutsideHandler() {
    if (copilotMenuOutsideHandler) return;
    copilotMenuOutsideHandler = (ev) => {
      if (!copilotMenuState) {
        detachCopilotMenuOutsideHandler();
        return;
      }
      const t = ev.target;
      if (t && (aiMentionMenu.contains(t) || t === aiInput || aiAtBtn.contains(t))) return;
      closeCopilotMenu();
    };
    document.addEventListener("pointerdown", copilotMenuOutsideHandler, true);
  }

  function closeCopilotMenu() {
    detachCopilotMenuOutsideHandler();
    copilotMenuState = null;
    aiMentionMenu.classList.add("hidden");
    clear(aiMentionMenu);
  }

  function buildSlashCommands(query) {
    const q = String(query || "").toLowerCase();
    const builtins = [
      { id: "init", icon: "📜", label: "/init", desc: "扫描代表作，自动提炼本库写作风格规范", run: () => { aiInput.value = ""; resizeAiInput(); runInitAgents(""); } },
      { id: "editor", icon: "🎯", label: "/editor", desc: "挂载或切换蒸馏好的「选题主编」，用于选题把关与稿件诊断", run: () => { aiInput.value = ""; resizeAiInput(); void openEditorPickerModal(); } },
      { id: "writer", icon: "🎭", label: "/writer", desc: "挂载或切换蒸馏好的「专栏写手」，或前往蒸馏工坊养成专属文风", run: () => { aiInput.value = ""; resizeAiInput(); void openWriterWorkshop(); } },
      { id: "distill", icon: "⚗️", label: "/distill", desc: "前往独立「蒸馏工坊」调教主编与写手（支持沙盒 A/B 对比）", run: () => { aiInput.value = ""; resizeAiInput(); ctx.go?.("distill", { returnToArticle: true }); } },
      { id: "compact", icon: "🗜️", label: "/compact", desc: "将较早对话精简为摘要，让后续回复更聚焦", run: () => { aiInput.value = ""; resizeAiInput(); runAiCompactContext(); } },
      { id: "write", icon: "✍️", label: "/write", desc: "从 0 写一篇新文章（不覆盖当前文档）", run: () => { state.aiMode = "write"; state.aiWriteOutlineOnly = false; aiInput.value = ""; resizeAiInput(); renderCopilotPanel(); aiInput.focus(); } },
      { id: "outline", icon: "🧭", label: "/outline", desc: "先拟选题角度与文章结构大纲 (Plan)", run: () => { state.aiMode = "write"; state.aiWriteOutlineOnly = true; aiInput.value = ""; resizeAiInput(); renderCopilotPanel(); aiInput.focus(); } },
      { id: "polish", icon: "✨", label: "/polish", desc: "按本库写作风格规范去 AI 味通篇润色", run: () => { aiInput.value = ""; resizeAiInput(); runAiArticleEdit({ instructionOverride: "请结合本库写作风格规范去掉文章的 AI 味和套话，保持事实与配图链接不变。", modeOverride: "edit" }); } },
      { id: "title", icon: "🏷️", label: "/title", desc: "生成 5 个不同切入角度的备选标题", run: () => { aiInput.value = ""; resizeAiInput(); runAiArticleEdit({ instructionOverride: "结合文章核心亮点，给出 5 个不同切入角度的备选标题并各附一句话说明。", modeOverride: "advise" }); } },
      { id: "hmark", icon: "📌", label: "/hmark", desc: "导入手绘图注（handraw-mark）的图片或读取画板标注写教程", run: () => { aiInput.value = ""; resizeAiInput(); openHmarkImporter(); } },
      { id: "diagnose", icon: "🔍", label: "/diagnose", desc: "主编视角诊断结构、逻辑与读者流失点", run: () => { aiInput.value = ""; resizeAiInput(); runAiArticleEdit({ instructionOverride: "像资深主编一样逐段诊断这篇文章哪里容易流失读者、哪里论证偏虚，给出修改方向（先诊断不重写）。", modeOverride: "advise" }); } },
    ];
    const localSkills = Array.isArray(workspaceRules?.localSkills) ? workspaceRules.localSkills : [];
    const seenSk = new Set();
    const skillCmds = [];
    for (const ls of localSkills) {
      if (!ls?.id || seenSk.has(ls.id)) continue;
      seenSk.add(ls.id);
      skillCmds.push({
        id: `skill:${ls.id}`,
        icon: "⚡",
        label: `/${ls.id}`,
        desc: `[本库] ${ls.name || ls.id}${ls.description ? " · " + ls.description : ""}`,
        run: () => {
          if (!Array.isArray(state.aiSkillIds)) state.aiSkillIds = [];
          if (!state.aiSkillIds.includes(ls.id)) state.aiSkillIds.push(ls.id);
          aiInput.value = "";
          resizeAiInput();
          renderAiSkillsBar();
          session.persist();
          aiInput.focus();
        },
      });
    }
    for (const sk of (installedSkills || [])) {
      if (!sk?.id || !sk.enabled || seenSk.has(sk.id)) continue;
      seenSk.add(sk.id);
      skillCmds.push({
        id: `skill:${sk.id}`,
        icon: "⚡",
        label: `/${sk.id}`,
        desc: `${sk.name || sk.id}${sk.description ? " · " + sk.description : ""}`,
        run: () => {
          if (!Array.isArray(state.aiSkillIds)) state.aiSkillIds = [];
          if (!state.aiSkillIds.includes(sk.id)) state.aiSkillIds.push(sk.id);
          aiInput.value = "";
          resizeAiInput();
          renderAiSkillsBar();
          session.persist();
          aiInput.focus();
        },
      });
    }
    const all = [...builtins, ...skillCmds];
    if (!q) return all.slice(0, 10);
    return all.filter((it) => it.label.toLowerCase().includes(q) || it.desc.toLowerCase().includes(q)).slice(0, 10);
  }

  function renderCopilotMenu() {
    clear(aiMentionMenu);
    if (!copilotMenuState || (!copilotMenuState.items.length && !copilotMenuState.pickerMode)) {
      aiMentionMenu.classList.add("hidden");
      return;
    }
    const st = copilotMenuState;
    aiMentionMenu.classList.remove("hidden");
    attachCopilotMenuOutsideHandler();
    aiMentionMenu.appendChild(el("div", { class: "ic-cop-mention-head" },
      st.kind === "at"
        ? "📎 选择要引用的笔记或文件夹（也可直接从左侧拖入输入框）"
        : "⚡ 快捷命令与技能（↑↓ 选择，Enter 执行）"
    ));
    let searchIn = null;
    const navWrap = el("div", { class: "ic-cop-mention-nav hidden" });
    const listWrap = el("div", { class: "col", style: { gap: "2px" } });

    const refreshPickerView = () => {
      const q = String(st.query || "").trim().toLowerCase();
      if (q) {
        const all = st.allItems || [];
        st.items = all.filter((c) => c.path.toLowerCase().includes(q) || c.label.toLowerCase().includes(q)).slice(0, 120);
      } else {
        st.items = listVaultRefItemsInDir(vault?.tree || [], st.browseDir || "");
      }
      st.activeIdx = 0;
      renderCopilotMenuNav();
      renderCopilotMenuItemsOnly();
      aiMentionMenu.scrollTop = 0;
    };

    const enterPickerDir = (dirPath) => {
      st.browseDir = String(dirPath || "");
      st.query = "";
      if (searchIn) searchIn.value = "";
      refreshPickerView();
    };

    const renderCopilotMenuNav = () => {
      clear(navWrap);
      if (!(st.kind === "at" && st.pickerMode) || st.query || !st.browseDir) {
        navWrap.classList.add("hidden");
        return;
      }
      navWrap.classList.remove("hidden");
      const parts = st.browseDir.split("/").filter(Boolean);
      const parentDir = parts.slice(0, -1).join("/");
      navWrap.append(
        el("button", {
          type: "button",
          class: "ic-cop-mention-back",
          onMouseDown: (ev) => {
            ev.preventDefault();
            enterPickerDir(parentDir);
          },
        }, "← 上一级"),
        el("span", { class: "ic-cop-mention-crumb", title: st.browseDir }, st.browseDir),
        el("button", {
          type: "button",
          class: "ic-cop-mention-pin-dir",
          title: "引用整个当前文件夹",
          onMouseDown: (ev) => {
            ev.preventDefault();
            applyCopilotMenuItem({ kind: "dir", path: st.browseDir, label: parts[parts.length - 1] || st.browseDir });
          },
        }, "+ 引用此目录")
      );
    };

    if (st.kind === "at" && st.pickerMode) {
      searchIn = el("input", {
        type: "search",
        class: "ic-cop-mention-search",
        placeholder: "搜索笔记或文件夹名称…",
        value: st.query || "",
        onInput: (ev) => {
          st.query = String(ev.target.value || "").trim().toLowerCase();
          refreshPickerView();
        },
        onKeyDown: (ev) => {
          if (ev.key === "Escape") {
            ev.preventDefault();
            closeCopilotMenu();
            aiInput.focus();
          } else if (ev.key === "Backspace" && !searchIn.value && st.browseDir) {
            ev.preventDefault();
            const parts = st.browseDir.split("/").filter(Boolean);
            enterPickerDir(parts.slice(0, -1).join("/"));
          } else if (ev.key === "ArrowDown" && st.items.length) {
            ev.preventDefault();
            st.activeIdx = (st.activeIdx + 1) % st.items.length;
            renderCopilotMenuItemsOnly();
          } else if (ev.key === "ArrowUp" && st.items.length) {
            ev.preventDefault();
            st.activeIdx = (st.activeIdx - 1 + st.items.length) % st.items.length;
            renderCopilotMenuItemsOnly();
          } else if (ev.key === "Enter" && st.items.length) {
            ev.preventDefault();
            const picked = st.items[st.activeIdx] || st.items[0];
            if (picked?.kind === "dir") enterPickerDir(picked.path);
            else applyCopilotMenuItem(picked);
          }
        },
      });
      aiMentionMenu.appendChild(searchIn);
      aiMentionMenu.appendChild(navWrap);
      requestAnimationFrame(() => {
        if (searchIn.isConnected && document.activeElement !== searchIn) searchIn.focus();
      });
    }

    const renderCopilotMenuItemsOnly = () => {
      clear(listWrap);
      if (!st.items.length) {
        listWrap.appendChild(el("div", { class: "muted", style: { fontSize: "12px", padding: "10px 8px", textAlign: "center" } },
          st.query ? "未找到匹配的笔记或文件夹" : "该目录下暂无笔记"
        ));
        return;
      }
      st.items.forEach((it, idx) => {
        const isPickerDir = Boolean(st.kind === "at" && st.pickerMode && it.kind === "dir");
        const row = el("button", {
          type: "button",
          class: "ic-cop-mention-item" + (idx === st.activeIdx ? " is-active" : ""),
          role: "option",
          "aria-selected": String(idx === st.activeIdx),
          onMouseDown: (ev) => {
            ev.preventDefault();
            if (isPickerDir) enterPickerDir(it.path);
            else applyCopilotMenuItem(it);
          },
        },
          el("span", { class: "ic-cop-mention-ico", "aria-hidden": "true" }, it.icon || (it.kind === "dir" ? "📁" : "📄")),
          el("span", { class: "ic-cop-mention-lbl" }, it.label),
          el("span", { class: "ic-cop-mention-desc" }, it.desc || ""),
          isPickerDir ? el("span", {
            class: "ic-cop-mention-pin-dir",
            title: "直接引用整个文件夹",
            onMouseDown: (ev) => {
              ev.preventDefault();
              ev.stopPropagation();
              applyCopilotMenuItem(it);
            },
          }, "引用目录") : null,
          isPickerDir ? el("span", { class: "ic-cop-mention-arrow", "aria-hidden": "true" }, "›") : null
        );
        listWrap.appendChild(row);
      });
    };
    renderCopilotMenuNav();
    renderCopilotMenuItemsOnly();
    aiMentionMenu.appendChild(listWrap);
  }

  function applyCopilotMenuItem(item) {
    if (!item || !copilotMenuState) return;
    const st = copilotMenuState;
    closeCopilotMenu();
    if (st.kind === "slash") {
      item.run?.();
      return;
    }
    // @ mention: remove `@query` token from textarea and pin as clean context chip
    const val = aiInput.value;
    const before = val.slice(0, st.tokenStart);
    const after = val.slice(st.tokenEnd);
    aiInput.value = `${before}${after}`;
    resizeAiInput();
    aiInput.focus();
    aiInput.setSelectionRange(before.length, before.length);
    addContextPath(item.path);
  }

  function syncCopilotInputTriggers(forceKind) {
    const val = aiInput.value;
    const pos = aiInput.selectionStart ?? val.length;
    const before = val.slice(0, pos);
    if (forceKind === "at") {
      if (copilotMenuState?.kind === "at" && copilotMenuState?.pickerMode) {
        closeCopilotMenu();
        return;
      }
      const cands = collectVaultRefCandidates(vault?.tree || []);
      const rootItems = listVaultRefItemsInDir(vault?.tree || [], "");
      if (!cands.length && !rootItems.length) {
        toast("当前文章库暂无可引用的文件");
        return;
      }
      copilotMenuState = { kind: "at", pickerMode: true, browseDir: "", query: "", tokenStart: pos, tokenEnd: pos, allItems: cands, items: rootItems, activeIdx: 0 };
      renderCopilotMenu();
      return;
    }
    // Check leading /command
    const slashMatch = before.match(/^\/([^\s]*)$/);
    if (slashMatch) {
      const items = buildSlashCommands(slashMatch[1]);
      if (items.length) {
        copilotMenuState = { kind: "slash", query: slashMatch[1], tokenStart: 0, tokenEnd: pos, items, activeIdx: 0 };
        renderCopilotMenu();
        return;
      }
    }
    // Check @mention token
    const atMatch = before.match(/(?:^|\s)@([^\s@]*)$/);
    if (atMatch) {
      const q = (atMatch[1] || "").toLowerCase();
      const tokenStart = pos - atMatch[1].length - 1;
      const cands = collectVaultRefCandidates(vault?.tree || []);
      const filtered = q
        ? cands.filter((c) => c.path.toLowerCase().includes(q) || c.label.toLowerCase().includes(q))
        : cands;
      const items = filtered.slice(0, 40);
      if (items.length) {
        copilotMenuState = { kind: "at", query: q, tokenStart, tokenEnd: pos, items, activeIdx: 0 };
        renderCopilotMenu();
        return;
      }
    }
    closeCopilotMenu();
  }

  const aiHmarkBanner = el("div", { class: "ic-hmark-ai-hint hidden" });
  let aiHmarkCheckTimer = 0;
  let aiHmarkLastQuery = "";
  function refreshAiHmarkHint() {
    clearTimeout(aiHmarkCheckTimer);
    const val = String(aiInput.value || "");
    const m = val.match(/(?:"([^"]+)"|'([^']+)'|(?:[a-zA-Z]:\\[^\s"'<>|\r\n]+|\/(?:Users|home|tmp|var|mnt|Volumes|opt)[^\s"'<>|\r\n]+))/);
    const cand = m ? (m[1] || m[2] || m[0] || "").trim() : "";
    if (!cand || !looksLikeLocalProjectPath(cand)) {
      aiHmarkLastQuery = "";
      aiHmarkBanner.classList.add("hidden");
      clear(aiHmarkBanner);
      return;
    }
    if (cand === aiHmarkLastQuery) return;
    aiHmarkCheckTimer = setTimeout(async () => {
      const info = await inspectHmarkProjectQuick(cand);
      if (!info || !root.isConnected) {
        if (aiHmarkLastQuery === cand) aiHmarkLastQuery = "";
        aiHmarkBanner.classList.add("hidden");
        clear(aiHmarkBanner);
        return;
      }
      aiHmarkLastQuery = cand;
      clear(aiHmarkBanner);
      aiHmarkBanner.classList.remove("hidden");
      aiHmarkBanner.append(
        el("span", { class: "ic-hmark-ai-hint-txt" }, `📌 已识别手绘图注「${info.name}」（${(info.items || []).length} 张）· AI 将自动读取标注与便签`),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => openHmarkImporter({ initialPath: info.dir }),
        }, "挑图导入"),
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          onClick: () => {
            const p = info.dir;
            aiInput.value = `请先用 import_hmark_images 把 ${p} 的图片导入当前文章，再结合各画板的标注文案与便签，帮我整理写出一篇结构清晰、图文并茂的完整教程。`;
            resizeAiInput();
            runAiArticleEdit({ modeOverride: state.aiMode === "write" ? "write" : "edit" });
          },
        }, "✨ 一键整理成文")
      );
    }, 180);
  }

  aiInput.addEventListener("input", () => {
    resizeAiInput();
    syncCopilotInputTriggers();
    refreshAiHmarkHint();
  });
  aiInput.addEventListener("blur", () => {
    setTimeout(() => {
      if (!copilotMenuState) return;
      if (copilotMenuState.pickerMode) return;
      const active = document.activeElement;
      if (active && (aiMentionMenu.contains(active) || active === aiInput || active === aiAtBtn)) return;
      closeCopilotMenu();
    }, 120);
  });
  aiInput.addEventListener("keydown", (e) => {
    if (e.isComposing || e.keyCode === 229) return;
    if (copilotMenuState && copilotMenuState.items.length) {
      if (e.key === "ArrowDown") {
        e.preventDefault();
        copilotMenuState.activeIdx = (copilotMenuState.activeIdx + 1) % copilotMenuState.items.length;
        renderCopilotMenu();
        return;
      }
      if (e.key === "ArrowUp") {
        e.preventDefault();
        copilotMenuState.activeIdx = (copilotMenuState.activeIdx - 1 + copilotMenuState.items.length) % copilotMenuState.items.length;
        renderCopilotMenu();
        return;
      }
      if (e.key === "Enter" || e.key === "Tab") {
        e.preventDefault();
        applyCopilotMenuItem(copilotMenuState.items[copilotMenuState.activeIdx]);
        return;
      }
      if (e.key === "Escape") {
        e.preventDefault();
        closeCopilotMenu();
        return;
      }
    }
    if ((e.ctrlKey || e.metaKey) && e.key === "Enter") {
      e.preventDefault();
      closeCopilotMenu();
      runAiArticleEdit();
    }
  });

  const aiAtBtn = el("button", {
    type: "button",
    class: "btn btn-sm ic-art-ai-skill-btn",
    title: "选择文章库里的旧笔记作为参考资料（也可直接输入 @）",
    onMouseDown: (ev) => ev.preventDefault(),
    onClick: () => {
      syncCopilotInputTriggers("at");
    },
  }, "📎 引用笔记");

  const aiPlanFootBtn = el("button", {
    type: "button",
    class: "btn btn-sm ic-art-ai-skill-btn ic-cop-plan-foot-btn",
    title: "开启后先输出选题大纲 (Plan)，确认后再一键生成全文",
    onClick: () => {
      state.aiWriteOutlineOnly = !state.aiWriteOutlineOnly;
      renderCopilotPanel();
      session.persist();
    },
  }, "🧭 先规划");

  const activeWriterSkillId = () => (Array.isArray(state.aiSkillIds) ? state.aiSkillIds.find((id) => String(id || "").startsWith("writer-")) || "" : "");
  const activeEditorSkillId = () => (Array.isArray(state.aiSkillIds) ? state.aiSkillIds.find((id) => String(id || "").startsWith("topic-editor-")) || "" : "");

  const aiEditorBtn = el("button", {
    type: "button",
    class: "btn btn-sm ic-art-ai-skill-btn",
    title: "挂载已蒸馏的「选题主编」（可与写手同时挂载：主编把关选题/诊断，写手负责成稿文风）",
    onClick: () => void openEditorPickerModal(),
  }, "🎯 主编");

  const aiWriterBtn = el("button", {
    type: "button",
    class: "btn btn-sm ic-art-ai-skill-btn",
    title: "打开「写作分身工坊」：多源喂料蒸馏专属写手文风、300 字试写验货与一键切换主笔",
    onClick: () => void openWriterWorkshop(),
  }, "🎭 写手");

  const syncEditorBtnLabel = () => {
    const eid = activeEditorSkillId();
    if (!eid) {
      aiEditorBtn.textContent = "🎯 主编";
      aiEditorBtn.classList.remove("is-has-skills");
      return;
    }
    const sk = (installedSkills || []).find((x) => x.id === eid);
    const shortName = String(sk?.name || eid.replace(/^topic-editor-/, "")).replace(/^选题主编[·\s]*/, "").slice(0, 8);
    aiEditorBtn.textContent = `🎯 ${shortName || "主编"}`;
    aiEditorBtn.classList.add("is-has-skills");
  };

  const syncWriterBtnLabel = () => {
    const wid = activeWriterSkillId();
    if (!wid) {
      aiWriterBtn.textContent = "🎭 写手";
      aiWriterBtn.classList.remove("is-has-skills");
      return;
    }
    const sk = (installedSkills || []).find((x) => x.id === wid);
    const shortName = String(sk?.name || wid.replace(/^writer-/, "")).replace(/^写作分身[·\s]*/, "").slice(0, 8);
    aiWriterBtn.textContent = `🎭 ${shortName || "写手"}`;
    aiWriterBtn.classList.add("is-has-skills");
  };

  let cachedWritersList = null;
  let cachedWritersPromise = null;
  async function loadWritersForFeedback(force = false) {
    if (!force && Array.isArray(cachedWritersList)) return cachedWritersList;
    if (!force && cachedWritersPromise) return cachedWritersPromise;
    cachedWritersPromise = api("GET", "/api/writers")
      .then((res) => {
        cachedWritersList = Array.isArray(res?.items) ? res.items : (Array.isArray(res?.writers) ? res.writers : []);
        return cachedWritersList;
      })
      .catch(() => [])
      .finally(() => { cachedWritersPromise = null; });
    return cachedWritersPromise;
  }

  function findMsgWriterSkillId(msg) {
    const used = [
      ...(Array.isArray(msg?.usedSkills) ? msg.usedSkills : []),
      ...(Array.isArray(msg?.revision?.usedSkills) ? msg.revision.usedSkills : []),
    ];
    const fromMsg = used.find((u) => String(u?.id || "").startsWith("writer-"))?.id || "";
    return fromMsg || activeWriterSkillId();
  }

  async function submitWriterFeedbackSample(msg, isPositive, rawText, titleHint) {
    const wid = findMsgWriterSkillId(msg);
    if (!wid) {
      toast("请先挂载一位写手分身");
      return;
    }
    const cleanText = String(rawText || "").trim();
    if (cleanText.length < 30) {
      toast("该回复字数太短，不适合作为文风样本");
      return;
    }
    const list = await loadWritersForFeedback();
    let writer = list.find((w) => w.skillId === wid);
    if (!writer) {
      const fresh = await loadWritersForFeedback(true);
      writer = fresh.find((w) => w.skillId === wid);
    }
    if (!writer?.id) {
      toast("未找到对应的写手档案，请前往蒸馏工坊查看");
      return;
    }
    msg.writerFeedbackBusy = true;
    renderCopilotPanel();
    try {
      await api("POST", `/api/writers/${encodeURIComponent(writer.id)}/samples`, {
        isPositive: Boolean(isPositive),
        sourceType: "text",
        title: String(titleHint || state.title || "文章工作台实战片段").trim().slice(0, 60),
        content: cleanText.slice(0, 6000),
        reasonTags: [isPositive ? "实战出稿好样本" : "实战出稿偏味"],
        userNote: isPositive
          ? "文章工作台实战点赞回流（保留此文风节奏）"
          : "文章工作台实战踩雷回流（后续写作规避此类表达）",
        modelRef: state.textModelRef || "",
      });
      msg.writerFeedback = isPositive ? "pos" : "neg";
      inkFeedback(
        isPositive
          ? `👍 已收入「${writer.name}」正例样本库`
          : `👎 已记入「${writer.name}」避雷反例库`,
        { icon: "spark" }
      );
      session.persist();
      saveActiveAiChatSession();
    } catch (err) {
      toast(err?.message || "样本回流失败");
    } finally {
      msg.writerFeedbackBusy = false;
      renderCopilotPanel();
    }
  }

  function renderWriterFeedbackBtns(msg, rawText, titleHint = "") {
    const wid = findMsgWriterSkillId(msg);
    const cleanText = String(rawText || "").trim();
    if (!wid || cleanText.length < 40) return [];
    if (msg.writerFeedback === "pos") {
      return [el("span", { class: "badge badge-ok", style: { fontSize: "11px" } }, "👍 已收入写手正例")];
    }
    if (msg.writerFeedback === "neg") {
      return [el("span", { class: "badge", style: { fontSize: "11px" } }, "👎 已记入写手反例")];
    }
    const busy = Boolean(msg.writerFeedbackBusy);
    return [
      el("button", {
        type: "button",
        class: "btn btn-sm",
        disabled: busy,
        title: "把这篇 AI 输出收入当前写手的「正例样本」，下次重编译越写越像",
        onClick: () => void submitWriterFeedbackSample(msg, true, cleanText, titleHint),
      }, busy ? "收录中…" : "👍 收入正例"),
      el("button", {
        type: "button",
        class: "btn btn-sm",
        disabled: busy,
        title: "把这篇 AI 输出记入当前写手的「反例避雷库」，让写手下次避开这种味道",
        onClick: () => void submitWriterFeedbackSample(msg, false, cleanText, titleHint),
      }, "👎 记入反例"),
    ];
  }

  async function openEditorPickerModal() {
    let editors = [];
    try {
      const res = await api("GET", "/api/topic-editors");
      editors = Array.isArray(res?.editors) ? res.editors : [];
    } catch (err) {
      toast(err?.message || "加载选题主编列表失败");
      return;
    }
    const curSkillId = activeEditorSkillId();
    const activeEd = editors.find((e) => e.skillId === curSkillId) || null;
    const body = el("div", { class: "col", style: { gap: "10px", minWidth: "460px", maxWidth: "600px" } });
    body.append(
      el("div", { class: "muted", style: { fontSize: "12.5px", lineHeight: "1.55" } },
        "「🎯 选题主编」可与「🎭 写手」同时挂载：主编负责把关选题角度、诊断文章逻辑与标题；写手负责正文口吻与节奏。"
      )
    );
    if (!editors.length) {
      body.append(
        el("div", { class: "panel", style: { padding: "18px", textAlign: "center" } },
          el("div", { style: { fontWeight: 700, marginBottom: "6px" } }, "还没有已蒸馏的选题主编"),
          el("div", { class: "muted", style: { fontSize: "12.5px", marginBottom: "12px" } }, "前往「⚗️ 蒸馏工坊」喂入 3~5 条爆款/避雷样本，即可蒸馏专属主编。"),
          el("button", {
            type: "button",
            class: "btn btn-primary btn-sm",
            onClick: () => { closeModal(); ctx.go?.("distill", { role: "editor", returnToArticle: true }); },
          }, "⚗️ 去蒸馏工坊创建主编 →")
        )
      );
    } else {
      const listEl = el("div", { class: "col", style: { gap: "8px", maxHeight: "340px", overflowY: "auto" } });
      for (const ed of editors) {
        const isOn = ed.skillId && ed.skillId === curSkillId;
        const sampleCnt = (ed.positiveCount || 0) + (ed.negativeCount || 0);
        listEl.append(
          el("div", {
            class: "panel row",
            style: {
              padding: "10px 12px",
              justifyContent: "space-between",
              alignItems: "center",
              gap: "10px",
              borderColor: isOn ? "var(--accent, #b5452e)" : undefined,
              background: isOn ? "rgba(181,69,46,.05)" : undefined,
            },
          },
            el("div", { class: "col", style: { gap: "2px", minWidth: 0, flex: "1" } },
              el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
                el("strong", { style: { fontSize: "13.5px" } }, `🎯 ${ed.name || "未命名主编"}`),
                el("span", { class: "badge" }, `v${ed.version || 1}`),
                isOn ? el("span", { class: "badge badge-accent" }, "已挂载") : null
              ),
              el("div", { class: "muted", style: { fontSize: "12px", whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" } },
                `${ed.niche || "通用领域"} · ${sampleCnt} 条样本${ed.tasteProfile ? " · " + ed.tasteProfile.slice(0, 32) : ""}`
              )
            ),
            el("div", { class: "row", style: { gap: "6px", flexShrink: "0" } },
              el("button", {
                type: "button",
                class: "btn btn-sm" + (isOn ? "" : " btn-primary"),
                onClick: async () => {
                  const cur = Array.isArray(state.aiSkillIds)
                    ? state.aiSkillIds.filter((id) => !String(id || "").startsWith("topic-editor-"))
                    : [];
                  if (!isOn && ed.skillId) cur.unshift(ed.skillId);
                  state.aiSkillIds = cur;
                  await refreshInstalledSkillsFromServer();
                  session.persist();
                  closeModal();
                  inkFeedback(isOn ? `已卸下主编「${ed.name}」` : `🎯 已挂载主编「${ed.name}」`, { icon: "spark" });
                },
              }, isOn ? "卸下" : "挂载"),
              el("button", {
                type: "button",
                class: "btn btn-sm",
                title: "前往蒸馏工坊调教该主编",
                onClick: () => {
                  closeModal();
                  ctx.go?.("distill", { role: "editor", id: ed.id, step: "debug", returnToArticle: true });
                },
              }, "⚗️ 调教")
            )
          )
        );
      }
      body.append(listEl);
    }
    body.append(
      el("div", { class: "row", style: { justifyContent: "space-between", marginTop: "6px", paddingTop: "10px", borderTop: "1px solid var(--border, #e5dfd2)" } },
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => {
            closeModal();
            ctx.go?.("distill", { role: "editor", id: activeEd?.id || "", returnToArticle: true });
          },
        }, "⚗️ 打开蒸馏工坊管理主编 ↗"),
        el("button", { type: "button", class: "btn btn-sm", onClick: closeModal }, "关闭")
      )
    );
    showModal("🎯 挂载选题主编（双挂协同）", body);
  }

  async function refreshInstalledSkillsFromServer() {
    try {
      const skRes = await api("GET", "/api/skills");
      const rawList = Array.isArray(skRes?.items) ? skRes.items : (Array.isArray(skRes?.skills) ? skRes.skills : null);
      if (rawList) {
        installedSkills = rawList.filter((sk) => sk.enabled !== false);
      }
    } catch {}
    cachedWritersList = null;
    renderAiSkillsBar();
    syncEditorBtnLabel();
    syncWriterBtnLabel();
  }

  async function openWriterWorkshop() {
    let writers = [];
    try {
      const res = await api("GET", "/api/writers");
      writers = Array.isArray(res?.items) ? res.items : (Array.isArray(res?.writers) ? res.writers : []);
    } catch (err) {
      toast(err?.message || "加载写手分身列表失败");
      return;
    }
    const curSkillId = activeWriterSkillId();
    const activeWr = writers.find((w) => w.skillId === curSkillId) || null;
    const body = el("div", { class: "col", style: { gap: "10px", minWidth: "460px", maxWidth: "600px" } });
    body.append(
      el("div", { class: "muted", style: { fontSize: "12.5px", lineHeight: "1.55" } },
        "挂载「🎭 专栏写手」后，AI 起草或改稿会严格遵循该分身的语感节奏与禁词规范；可与「🎯 选题主编」同时挂载协同。"
      )
    );
    if (!writers.length) {
      body.append(
        el("div", { class: "panel", style: { padding: "18px", textAlign: "center" } },
          el("div", { style: { fontWeight: 700, marginBottom: "6px" } }, "还没有已养成的专栏写手"),
          el("div", { class: "muted", style: { fontSize: "12.5px", marginBottom: "12px" } }, "前往「⚗️ 蒸馏工坊」贴一段代表作或一句话描述，30 秒即可养成专属写手分身。"),
          el("button", {
            type: "button",
            class: "btn btn-primary btn-sm",
            onClick: () => { closeModal(); ctx.go?.("distill", { role: "writer", returnToArticle: true }); },
          }, "⚗️ 去蒸馏工坊创建写手 →")
        )
      );
    } else {
      const listEl = el("div", { class: "col", style: { gap: "8px", maxHeight: "340px", overflowY: "auto" } });
      for (const wr of writers) {
        const isOn = wr.skillId && wr.skillId === curSkillId;
        const sampleCnt = (wr.positiveCount || 0) + (wr.negativeCount || 0);
        const summary = wr.bio || wr.voiceSummary || "";
        listEl.append(
          el("div", {
            class: "panel row",
            style: {
              padding: "10px 12px",
              justifyContent: "space-between",
              alignItems: "center",
              gap: "10px",
              borderColor: isOn ? "var(--accent, #b5452e)" : undefined,
              background: isOn ? "rgba(181,69,46,.05)" : undefined,
            },
          },
            el("div", { class: "col", style: { gap: "2px", minWidth: 0, flex: "1" } },
              el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
                el("strong", { style: { fontSize: "13.5px" } }, `🎭 ${wr.name || "未命名写手"}`),
                el("span", { class: "badge" }, `v${wr.version || 1}`),
                isOn ? el("span", { class: "badge badge-accent" }, "已挂载") : null
              ),
              el("div", { class: "muted", style: { fontSize: "12px", whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" } },
                `${sampleCnt} 条样稿${summary ? " · " + summary.slice(0, 36) : ""}`
              )
            ),
            el("div", { class: "row", style: { gap: "6px", flexShrink: "0" } },
              el("button", {
                type: "button",
                class: "btn btn-sm" + (isOn ? "" : " btn-primary"),
                onClick: async () => {
                  const cur = Array.isArray(state.aiSkillIds)
                    ? state.aiSkillIds.filter((id) => !String(id || "").startsWith("writer-"))
                    : [];
                  if (!isOn && wr.skillId) cur.unshift(wr.skillId);
                  state.aiSkillIds = cur;
                  await refreshInstalledSkillsFromServer();
                  session.persist();
                  closeModal();
                  inkFeedback(isOn ? `已卸下写手「${wr.name}」` : `🎭 已挂载写手「${wr.name}」`, { icon: "spark" });
                },
              }, isOn ? "卸下" : "挂载"),
              el("button", {
                type: "button",
                class: "btn btn-sm",
                title: "前往蒸馏工坊试炼或调教该写手",
                onClick: () => {
                  closeModal();
                  ctx.go?.("distill", { role: "writer", id: wr.id, step: "debug", returnToArticle: true });
                },
              }, "⚗️ 调教")
            )
          )
        );
      }
      body.append(listEl);
    }
    body.append(
      el("div", { class: "row", style: { justifyContent: "space-between", marginTop: "6px", paddingTop: "10px", borderTop: "1px solid var(--border, #e5dfd2)" } },
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => {
            closeModal();
            ctx.go?.("distill", { role: "writer", id: activeWr?.id || "", returnToArticle: true });
          },
        }, "⚗️ 打开蒸馏工坊管理写手 ↗"),
        el("button", { type: "button", class: "btn btn-sm", onClick: closeModal }, "关闭")
      )
    );
    showModal("🎭 挂载专栏写手分身", body);
  }

  const aiPickSkillBtn = el("button", {
    type: "button",
    class: "btn btn-sm ic-art-ai-skill-btn",
    onClick: () => {
      openSharedSkillPickerModal({
        title: "选择写作 / 诊断 Skill",
        selectedIds: Array.isArray(state.aiSkillIds) ? state.aiSkillIds : [],
        extraSkills: (workspaceRules?.localSkills || []).map((ls) => ({
          id: ls.id,
          name: ls.name,
          description: ls.description || "",
          sourceName: "当前文章库",
        })),
        onChange: (ids, freshSkills) => {
          state.aiSkillIds = ids;
          if (Array.isArray(freshSkills)) installedSkills = freshSkills;
          renderAiSkillsBar();
          session.persist();
        },
        onSkillsUpdated: (freshSkills) => {
          if (Array.isArray(freshSkills)) installedSkills = freshSkills;
          renderAiSkillsBar();
        },
      });
    },
  }, "⚡ 写作技能");

  const formatTokenCount = (n) => {
    const v = Math.max(0, Math.round(Number(n) || 0));
    if (v >= 10000) return `${(v / 1000).toFixed(0)}k`;
    if (v >= 1000) return `${(v / 1000).toFixed(1)}k`;
    return String(v);
  };

  const estimateClientTokens = (text) => {
    const s = String(text || "");
    if (!s) return 0;
    let cjk = 0;
    let other = 0;
    for (let i = 0; i < s.length; i++) {
      const code = s.charCodeAt(i);
      if ((code >= 0x4e00 && code <= 0x9fff) || (code >= 0x3000 && code <= 0x303f) || (code >= 0xff00 && code <= 0xffef)) {
        cjk++;
      } else {
        other++;
      }
    }
    return Math.max(1, Math.round(cjk * 0.75 + other * 0.28));
  };

  const computeSessionContextStats = () => {
    const chat = Array.isArray(state.aiChat) ? state.aiChat : [];
    let historyTok = 0;
    let lastUsage = null;
    for (const m of chat) {
      if (m.role === "user") historyTok += estimateClientTokens(m.text || "");
      else if (m.kind === "advise" || m.kind === "outline" || m.kind === "compact") historyTok += estimateClientTokens(m.reply || "");
      else if (m.revision) historyTok += estimateClientTokens(m.revision.summary || "");
      if (m.usage && m.usage.totalTokens > 0) lastUsage = m.usage;
    }
    const docTok = estimateClientTokens(state.content || "");
    return { turns: chat.length, historyTok, docTok, totalTok: historyTok + docTok, lastUsage };
  };

  const renderUnifiedDiffBlock = (diffText) => {
    const raw = String(diffText || "").trim();
    if (!raw) return null;
    const lines = raw.split("\n");
    return el("div", { class: "ic-cop-diff-box mono" },
      ...lines.map((ln) => {
        let cls = "ic-cop-diff-line is-ctx";
        if (ln.startsWith("+++") || ln.startsWith("---")) cls = "ic-cop-diff-line is-meta";
        else if (ln.startsWith("@@")) cls = "ic-cop-diff-line is-hunk";
        else if (ln.startsWith("+")) cls = "ic-cop-diff-line is-add";
        else if (ln.startsWith("-")) cls = "ic-cop-diff-line is-del";
        return el("div", { class: cls }, ln || " ");
      })
    );
  };

  const submitAiApproval = async (decision) => {
    if (!pendingAiApproval || pendingAiApproval.busy) return;
    const cur = pendingAiApproval;
    cur.busy = true;
    renderCopilotPanel();
    try {
      await api("POST", "/api/article/ai-approval", {
        approvalId: cur.approvalId,
        decision,
      });
      if (pendingAiApproval?.approvalId === cur.approvalId) {
        pendingAiApproval = null;
      }
      if (decision === "allow_session") toast("已批准，本次会话同类操作将免确认");
      else if (decision === "deny") toast("已拒绝执行该操作");
    } catch (e) {
      toast(e.message || "提交审批失败");
      if (pendingAiApproval?.approvalId === cur.approvalId) {
        pendingAiApproval = null;
      }
    } finally {
      if (aiDrawer.isConnected) renderCopilotPanel();
    }
  };

  const aiCtxMeterBtn = el("button", {
    type: "button",
    class: "btn btn-sm ic-cop-ctx-meter mono",
    title: "点击压缩历史对话上下文（也可直接输入 /compact）",
    onClick: () => runAiCompactContext(),
  }, "🪙 ~0 tok");

  const abortAiArticleEdit = () => {
    if (!aiEditing || !activeAiAbort) return;
    try { activeAiAbort.abort(); } catch {}
  };

  const aiRunBtn = el("button", {
    type: "button",
    class: "btn btn-sm btn-primary",
    onClick: () => (aiEditing ? abortAiArticleEdit() : runAiArticleEdit()),
  }, "发送");

  const copilotBackdrop = el("div", {
    class: "ic-cop-backdrop hidden",
    onClick: () => toggleAiDrawer(false),
  });

  // Bidirectional links controller (#116)
  const drawerTabAiBtn = el("button", {
    type: "button",
    class: "ic-obs-drawer-tab is-active",
    onClick: () => {
      state.rightDrawerTab = "ai";
      renderStageMode();
      session.persist();
    },
  }, "✨ AI 助手");
  const drawerTabLinksBtn = el("button", {
    type: "button",
    class: "ic-obs-drawer-tab",
    onClick: () => {
      state.rightDrawerTab = "links";
      renderStageMode();
      linksCtrl.refresh(state.activeFile || "");
      session.persist();
    },
  }, "🔗 双链");

  const linksCtrl = createArticleLinksController({
    getActivePath: () => state.activeFile || "",
    getActiveContent: () => state.content || "",
    openNote: (relPath, openOpts) => openVaultFile(relPath, openOpts),
    createAndOpenNote: async (targetName) => {
      const clean = String(targetName || "").trim().replace(/\\/g, "/").replace(/^\/+|\/+$/g, "");
      if (!clean) return;
      const baseDir = clean.includes("/") ? "" : parentDirOf(state.activeFile || "");
      const rel = baseDir ? `${baseDir}/${clean}` : clean;
      const mdPath = /\.(md|markdown)$/i.test(rel) ? rel : `${rel}.md`;
      const baseTitle = clean.split("/").pop().replace(/\.(md|markdown)$/i, "");
      try {
        const res = await api("PUT", "/api/article/vault/file", {
          path: mdPath,
          title: baseTitle,
          content: `# ${baseTitle}\n\n`,
        });
        await refreshVaultTree();
        await openVaultFile(res.path || mdPath);
        pulseAnchor();
      } catch (err) {
        toast(err.message || "创建笔记失败");
      }
    },
    onCloseDrawer: () => toggleAiDrawer(false),
    onOpenLinksTab: () => {
      state.rightDrawerTab = "links";
      state.aiDrawerOpen = true;
      renderStageMode();
      linksCtrl.refresh(state.activeFile || "");
      session.persist();
    },
    onOpenGraphView: () => {
      state.editorActive = true;
      state.viewMode = "graph";
      graphMounted = false;
      renderStageMode();
      session.persist();
    },
    onExitGraphView: () => {
      state.graphFullscreen = false;
      if (state.activeFile || state.docId || state.content) {
        state.viewMode = lastEditorViewMode || "live";
      } else {
        state.viewMode = "live";
        state.editorActive = false;
      }
      renderStageMode();
      session.persist();
    },
    isGraphFullscreen: () => Boolean(state.graphFullscreen),
    onToggleGraphFullscreen: () => {
      state.graphFullscreen = !state.graphFullscreen;
      renderStageMode();
      session.persist();
    },
    onTriggerInsertLink: () => {
      if (state.viewMode === "preview" || state.viewMode === "graph") {
        state.viewMode = lastEditorViewMode || "live";
        renderFlow();
        renderStageMode();
      }
      applyFormat("wikilink");
    },
    hasCoverSlot: () => (state.slots || []).some((s) => s.role === "cover"),
    onAddCover: () => openInsertImagePicker(null, "cover", "works"),
    onLinksUpdated: (d) => {
      const cnt = (d.backlinks?.length || 0) + (d.outgoing || []).filter((x) => !x.isImage).length;
      drawerTabLinksBtn.textContent = cnt > 0 ? `🔗 双链 (${cnt})` : "🔗 双链";
      linksCtrl.renderPaperLinksBar(paperLinksBar);
      if (state.viewMode === "preview") renderPreviewStage();
      else if (state.viewMode === "live" && state.editorActive) {
        liveEditor.render(flowBox);
      }
    },
  });

  function extractSelectionToNote(selText) {
    return new Promise((resolve) => {
      const firstLine = String(selText || "").split(/\r?\n/).map((l) => l.trim()).find(Boolean) || "新提取笔记";
      const defaultTitle = firstLine
        .replace(/^#+\s*/, "")
        .replace(/^[-*+>\s]+/, "")
        .replace(/[\\/:*?"<>|[\]]/g, "")
        .trim()
        .slice(0, 28) || "新提取笔记";
      const baseDir = parentDirOf(state.activeFile || "");
      const titleIn = el("input", { class: "input", value: defaultTitle, placeholder: "输入新笔记标题…" });
      let done = false;
      const finish = (val) => {
        if (done) return;
        done = true;
        resolve(val || "");
      };
      const submit = async () => {
        const cleanTitle = titleIn.value.trim().replace(/[\\/:*?"<>|[\]]/g, "-");
        if (!cleanTitle) return toast("请输入新笔记标题");
        const mdPath = baseDir ? `${baseDir}/${cleanTitle}.md` : `${cleanTitle}.md`;
        try {
          await api("PUT", "/api/article/vault/file", {
            path: mdPath,
            title: cleanTitle,
            content: `# ${cleanTitle}\n\n${selText}\n`,
          });
          closeModal();
          await refreshVaultTree();
          inkFeedback("已转为双链笔记", { tone: "seal" });
          finish(cleanTitle);
        } catch (err) {
          toast(err.message || "提取新笔记失败");
        }
      };
      titleIn.addEventListener("keydown", (e) => {
        if (e.isComposing || e.keyCode === 229) return;
        if (e.key === "Enter") { e.preventDefault(); submit(); }
      });
      showModal("提取选中内容为新笔记", el("div", { class: "col", style: { gap: "8px" } },
        el("p", { class: "muted", style: { margin: 0, fontSize: "12.5px" } },
          `将把选中的 ${selText.length} 字写入新笔记${baseDir ? `（目录：${baseDir}/）` : "（根目录）"}，并在当前位置自动替换为 [[新笔记]] 双链。`
        ),
        titleIn
      ), [
        el("button", { type: "button", class: "btn", onClick: () => { closeModal(); finish(""); } }, "取消"),
        el("button", { type: "button", class: "btn btn-primary", onClick: submit }, "提取并替换双链"),
      ]);
      titleIn.focus();
      titleIn.select();
    });
  }

  const liveEditor = createArticleLiveEditor({
    linksCtrl,
    getContent: () => state.content || "",
    setContent: (next) => {
      state.content = String(next ?? "");
      markDirty();
      syncTitleHeaderVisibility();
      charCounter.textContent = `正文字数 ${state.content.length}`;
      syncTopbarBreadcrumb();
      session.persist();
    },
    getActivePath: () => state.activeFile || "",
    getSlots: () => state.slots || [],
    renderSlotCard: (sl, no, desc, orphan) => renderSlotCard(sl, no, desc, orphan),
    renderCoverDeck: (coverSlots) => renderCoverDeck(coverSlots),
    insertSlotAt: (anchor, role) => insertSlotAt(anchor, role),
    insertImageAt: (cursorPos, role) => openInsertImagePicker(cursorPos, role || "inline", "works"),
    insertLocalImageAt: (cursorPos, role) => openInsertLocalImagePicker(cursorPos, role || "inline"),
    importHmarkAt: (cursorPos) => openHmarkImporter({ cursorPos }),
    onPasteOrDropImages: (files, cursorPos, sourceLabel) => handleEditorImageFiles(files, cursorPos, sourceLabel),
    onPastePathCandidate: (trimmedPath, fromPos, toPos, rawText) => checkHmarkPasteCandidate(trimmedPath, fromPos, toPos, rawText),
    onLightboxImage: (src, alt) => openLightbox(src, alt),
    onReplaceInlineImage: (fromPos, toPos, rawLine) => replaceInlineImageLine(fromPos, toPos, rawLine),
    onEditInlineImageCaption: (fromPos, toPos, rawLine) => editInlineImageCaption(fromPos, toPos, rawLine),
    onAskAiSelection: (selArg, mode) => {
      state.rightDrawerTab = "ai";
      const selObj = typeof selArg === "string"
        ? { text: selArg.trim(), rawText: selArg, from: -1, to: -1, segIdx: -1 }
        : {
            text: String(selArg?.text || "").trim(),
            rawText: String(selArg?.rawText ?? selArg?.text ?? ""),
            from: typeof selArg?.from === "number" ? selArg.from : -1,
            to: typeof selArg?.to === "number" ? selArg.to : -1,
            segIdx: -1,
          };
      if (mode === "write") {
        pinnedSelection = null;
        state.aiMode = "write";
        state.aiDrawerOpen = true;
        if (selObj.text) {
          aiInput.value = `请围绕以下想法写一篇完整文章：\n${selObj.text}`;
          resizeAiInput();
        }
        renderStageMode();
        renderCopilotPanel();
        session.persist();
        setTimeout(() => aiInput.focus(), 40);
        return;
      }
      if (!selObj.text) return;
      pinSelectionToCopilot(selObj, {
        openDrawer: true,
        focusInput: true,
        mode: mode || "edit",
      });
    },
    onExtractSelectionToNote: (selText) => extractSelectionToNote(selText),
    onOpenNoteNewTab: (relPath) => openVaultFile(relPath, { newTab: true }),
    tocHostEl: centerCol,
  });

  const typesetCtrl = createArticleTypesetController({
    getTitle: () => state.title || "",
    getContent: () => state.content || "",
    getSlots: () => state.slots || [],
    getActivePath: () => state.activeFile || "",
    getSkills: () => installedSkills,
    setSkills: (next) => {
      if (Array.isArray(next)) {
        installedSkills = next.filter((sk) => sk.enabled !== false);
      }
    },
    getModelsInfo: () => modRes,
    getDefaultTextModel: () => state.textModelRef || "",
    isAiDrawerOpen: () => Boolean(state.aiDrawerOpen && (state.rightDrawerTab || "ai") === "ai"),
    onToggleAiDrawer: (force) => {
      state.rightDrawerTab = "ai";
      toggleAiDrawer(force);
    },
    onApplyMarkdown: (nextContent) => {
      lastAiUndo = { title: state.title || "", content: state.content || "", msgId: "" };
      state.content = String(nextContent || "");
      markDirty();
      renderFlow();
      syncBottomBar();
      syncTopbarBreadcrumb();
      session.persist();
    },
    onPublish: (pubOpts) => openArticlePublishModal(pubOpts),
    onExport: (fmt, copy) => doExport(fmt, copy),
  });

  function ensureOpenTab(relPath) {
    if (!relPath) return;
    if (!Array.isArray(state.openTabs)) state.openTabs = [];
    if (!state.openTabs.includes(relPath)) {
      state.openTabs.push(relPath);
      if (state.openTabs.length > 18) {
        const idx = state.openTabs.findIndex((p) => p !== state.activeFile && p !== relPath);
        if (idx >= 0) state.openTabs.splice(idx, 1);
      }
    }
  }

  function closeOpenTab(relPath) {
    if (!Array.isArray(state.openTabs)) return;
    const idx = state.openTabs.indexOf(relPath);
    if (idx < 0) return;
    const isActiveAssetTab = state.viewMode === "asset" && state.activeAsset === relPath;
    const isActiveNoteTab = state.activeFile === relPath;
    const doClose = async () => {
      state.openTabs.splice(idx, 1);
      if (isActiveAssetTab) {
        state.activeAsset = "";
        activeAssetPreview = null;
        assetMountedPath = "";
        const nextTab = state.openTabs[idx] || state.openTabs[idx - 1] || "";
        if (nextTab) {
          if (nextTab === state.activeFile) {
            state.viewMode = lastEditorViewMode || "live";
            state.treeFocus = "file";
            renderAll();
            session.persist();
          } else {
            await openVaultFile(nextTab);
          }
        } else {
          state.viewMode = lastEditorViewMode || "live";
          state.treeFocus = state.activeFile ? "file" : "";
          if (!state.activeFile) state.editorActive = false;
          renderAll();
          session.persist();
        }
      } else if (isActiveNoteTab) {
        const nextTab = state.openTabs[idx] || state.openTabs[idx - 1] || "";
        if (nextTab) {
          await openVaultFile(nextTab);
        } else {
          state.activeFile = "";
          state.treeFocus = "";
          state.dirty = false;
          if (state.viewMode !== "graph") state.editorActive = false;
          renderAll();
          session.persist();
        }
      } else {
        renderOpenTabsBar();
        session.persist();
      }
    };
    if (isActiveNoteTab && state.dirty && !isActiveAssetTab) {
      flushAutoSave().then((ok) => {
        if (ok) doClose();
        else guardDirtyBeforeSwitch(doClose);
      });
    } else {
      doClose();
    }
  }

  function renderOpenTabsBar() {
    clear(openTabsBar);
    const tabs = Array.isArray(state.openTabs) ? state.openTabs : [];
    const showBar = Boolean(state.editorActive) && !(state.viewMode === "graph" && state.graphFullscreen);
    openTabsBar.classList.toggle("hidden", !showBar);
    if (!showBar) return;

    tabs.forEach((relPath, idx) => {
      const tabKind = inferVaultFileKind(relPath);
      const isAssetTab = isVaultAssetKind(tabKind);
      const leaf = relPath.split("/").pop() || relPath;
      const base = isAssetTab ? leaf : leaf.replace(/\.(md|markdown)$/i, "");
      const isActive = isAssetTab
        ? (state.viewMode === "asset" && state.activeAsset === relPath)
        : (state.viewMode !== "graph" && state.viewMode !== "asset" && state.activeFile === relPath);
      const isDirty = !isAssetTab && state.activeFile === relPath && Boolean(state.dirty);
      const tabEl = el("div", {
        class: "ic-art-tab" + (isActive ? " is-active" : "") + (isAssetTab ? " is-asset" : ""),
        role: "tab",
        "aria-selected": String(isActive),
        title: relPath,
        onClick: () => {
          if (isAssetTab) {
            if (state.viewMode === "asset" && state.activeAsset === relPath) return;
            openVaultAsset(relPath);
            return;
          }
          if (state.activeFile === relPath && (state.viewMode === "graph" || state.viewMode === "asset")) {
            state.viewMode = lastEditorViewMode || "live";
            state.graphFullscreen = false;
            state.treeFocus = "file";
            renderFlow();
            renderStageMode();
            renderSidebar();
            session.persist();
            return;
          }
          if (state.activeFile !== relPath) {
            openVaultFile(relPath);
          } else if (state.treeFocus !== "file") {
            state.treeFocus = "file";
            renderSidebar();
            session.persist();
          }
        },
        onMouseDown: (ev) => {
          if (ev.button === 1) {
            ev.preventDefault();
            closeOpenTab(relPath);
          }
        },
        onContextMenu: (ev) => {
          const commonClose = [
            { header: relPath },
            { icon: "✕", label: "关闭当前标签", onClick: () => closeOpenTab(relPath) },
            tabs.length > 1 ? {
              icon: "⊟",
              label: "关闭其他标签",
              onClick: () => {
                state.openTabs = [relPath];
                if (isAssetTab) {
                  if (state.viewMode !== "asset" || state.activeAsset !== relPath) openVaultAsset(relPath);
                  else { renderOpenTabsBar(); session.persist(); }
                } else if (state.activeFile !== relPath || state.viewMode === "asset") {
                  openVaultFile(relPath);
                } else {
                  renderOpenTabsBar();
                  session.persist();
                }
              },
            } : null,
            idx < tabs.length - 1 ? {
              icon: "⇥",
              label: "关闭右侧标签",
              onClick: () => {
                state.openTabs = tabs.slice(0, idx + 1);
                const curPath = state.viewMode === "asset" ? state.activeAsset : state.activeFile;
                if (curPath && !state.openTabs.includes(curPath)) openVaultFile(relPath);
                else { renderOpenTabsBar(); session.persist(); }
              },
            } : null,
            { sep: true },
          ];
          const extra = isAssetTab ? [
            {
              icon: "📌",
              label: `复制嵌入 ![[${leaf}]]`,
              onClick: () => {
                navigator.clipboard?.writeText(`![[${leaf}]]`).catch(() => {});
                inkFeedback("已复制图片引用", { icon: "copy" });
              },
            },
            {
              icon: "↗",
              label: "用系统程序打开",
              onClick: () => openVaultExternal(relPath),
            },
            {
              icon: "📂",
              label: "在系统文件夹中显示",
              onClick: () => revealVaultPath(relPath),
            },
          ] : [
            {
              icon: "🔗",
              label: `复制双链 [[${base}]]`,
              onClick: () => {
                navigator.clipboard?.writeText(`[[${base}]]`).catch(() => {});
                inkFeedback("已复制双链", { icon: "copy" });
              },
            },
            {
              icon: "📌",
              label: `复制嵌入 ![[${base}]]`,
              onClick: () => {
                navigator.clipboard?.writeText(`![[${base}]]`).catch(() => {});
                inkFeedback("已复制嵌入引用", { icon: "copy" });
              },
            },
            {
              icon: "🕸",
              label: "查看局部关系图谱",
              onClick: () => linksCtrl.openGraphModal("local", relPath),
            },
            {
              icon: "📂",
              label: "在系统文件夹中显示",
              onClick: () => revealVaultPath(relPath),
            },
          ];
          openArticleContextMenu(ev, [
            ...commonClose,
            ...extra,
          ]);
        },
      },
        isAssetTab ? el("span", { class: "ic-art-tab-ico", "aria-hidden": "true" }, vaultFileKindIcon(tabKind)) : null,
        el("span", { class: "ic-art-tab-name" }, base),
        isDirty ? el("span", { class: "ic-art-tab-dot", title: "有未保存修改" }, "●") : null,
        el("button", {
          type: "button",
          class: "ic-art-tab-x",
          title: `关闭 ${base}`,
          "aria-label": `关闭标签 ${base}`,
          onClick: (ev) => {
            ev.stopPropagation();
            closeOpenTab(relPath);
          },
        }, "×")
      );
      openTabsBar.appendChild(tabEl);
    });

    // Quick "+" new note tab button + pinned Graph View tab
    openTabsBar.appendChild(el("button", {
      type: "button",
      class: "ic-art-tab-add",
      title: "新建 Markdown 笔记",
      "aria-label": "新建 Markdown 笔记",
      onClick: () => openNewMarkdownModal(state.selectedDir || ""),
    }, "＋"));

    const graphTabActive = state.viewMode === "graph";
    openTabsBar.appendChild(el("button", {
      type: "button",
      class: "ic-art-tab ic-art-tab-graph" + (graphTabActive ? " is-active" : ""),
      role: "tab",
      "aria-selected": String(graphTabActive),
      title: "在全工作区打开知识库关系图谱",
      onClick: () => {
        if (graphTabActive && (state.activeFile || state.docId)) {
          state.viewMode = lastEditorViewMode || "live";
          state.graphFullscreen = false;
          renderFlow();
          renderStageMode();
          session.persist();
        } else {
          linksCtrl.openGraphModal("global");
        }
      },
    }, "🕸 关系图谱"));
  }

  function computeActiveDocSnapshot() {
    let selStart = 0;
    let selEnd = 0;
    const content = state.content || "";
    if (state.viewMode === "live") {
      const r = liveEditor.getSelectionRange();
      selStart = r.start;
      selEnd = r.end;
    } else if (activeSegTextarea && activeSegTextarea.isConnected) {
      const segs = Array.from(flowBox.querySelectorAll("textarea.ic-art-seg-ta"));
      let baseOff = 0;
      for (const ta of segs) {
        if (ta === activeSegTextarea) {
          selStart = baseOff + (ta.selectionStart ?? 0);
          selEnd = baseOff + (ta.selectionEnd ?? 0);
          break;
        }
        baseOff += ta.value.length + 1;
      }
    }
    return {
      path: state.activeFile || "",
      title: state.title || "",
      content,
      selStart,
      selEnd,
    };
  }

  const aiToolModeRow = (() => {
    const opts = [
      ["read-only", "🔒 只读", "仅允许外部网页检索与读取文章库文件；CLI 保持只读模式"],
      ["workspace-write", "📁 文章库可写", "允许在当前文章库内读写文件；CLI 解锁工作区写入"],
      ["full-access", "⚡ 本地命令", "允许在文章库目录执行本机 CLI/脚本（如 handraw-mark、python、git 等）；CLI 解锁完整执行权限"],
    ];
    const btns = [];
    const syncToolBtns = () => {
      const cur = ["read-only", "workspace-write", "full-access"].includes(state.aiToolMode) ? state.aiToolMode : "workspace-write";
      btns.forEach(({ val, btn }) => {
        btn.classList.toggle("is-active", cur === val);
        btn.classList.toggle("is-danger-active", cur === "full-access" && val === "full-access");
        btn.setAttribute("aria-pressed", String(cur === val));
      });
    };
    const seg = el("div", { class: "ic-cop-mode-seg ic-cop-perm-seg", role: "group", "aria-label": "AI 本地工具执行权限" });
    opts.forEach(([val, label, tip]) => {
      const btn = el("button", {
        type: "button",
        class: "ic-cop-mode-btn",
        title: tip,
        onClick: () => {
          state.aiToolMode = val;
          try { localStorage.setItem(ARTICLE_TOOL_MODE_KEY, val); } catch {}
          syncToolBtns();
          session.persist();
          pulseAnchor();
        },
      }, label);
      btns.push({ val, btn });
      seg.appendChild(btn);
    });
    const apprBtn = el("button", {
      type: "button",
      class: "ic-cop-appr-toggle",
      title: "开启后，AI 执行本地命令、写入/修改文件或更改 MCP 配置前会先弹出确认与 Diff 预览",
      onClick: () => {
        state.aiRequireApproval = state.aiRequireApproval === false;
        try { localStorage.setItem(ARTICLE_REQUIRE_APPROVAL_KEY, state.aiRequireApproval ? "1" : "0"); } catch {}
        syncAll();
        session.persist();
        pulseAnchor();
      },
    }, "🛡 确认");
    const syncAll = () => {
      syncToolBtns();
      const on = state.aiRequireApproval !== false;
      const ro = (state.aiToolMode || "workspace-write") === "read-only";
      apprBtn.classList.toggle("is-active", on && !ro);
      apprBtn.classList.toggle("is-muted", ro);
      apprBtn.setAttribute("aria-pressed", String(on));
      apprBtn.textContent = on ? "🛡 确认" : "⚡ 免确认";
    };
    btns.forEach(({ btn }) => btn.addEventListener("click", () => syncAll()));
    syncAll();
    return el("div", { class: "ic-cop-perm-bar" },
      el("span", { class: "ic-cop-perm-label" }, "工具权限"),
      seg,
      apprBtn
    );
  })();

  let aiAdvOpen = false;
  const aiAdvPanel = el("div", {
    class: "col hidden",
    style: {
      gap: "6px",
      padding: "6px 8px",
      borderRadius: "8px",
      background: "var(--paper)",
      border: "1px solid var(--line)",
    },
  },
    el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
      el("span", { class: "ic-cop-perm-label" }, "外部工具"),
      aiMcpPillWrap
    ),
    aiToolModeRow
  );
  const aiAdvToggleBtn = el("button", {
    type: "button",
    class: "icon-btn",
    title: "高级设置（MCP 工具、文件写入权限、本地命令）",
    "aria-expanded": "false",
    onClick: () => {
      aiAdvOpen = !aiAdvOpen;
      aiAdvPanel.classList.toggle("hidden", !aiAdvOpen);
      aiAdvToggleBtn.setAttribute("aria-expanded", String(aiAdvOpen));
      aiAdvToggleBtn.classList.toggle("is-active", aiAdvOpen);
    },
  }, "⚙");

  const aiPaneHead = el("div", { class: "ic-cop-head" },
    el("div", { class: "ic-cop-head-top" },
      el("div", { class: "row", style: { gap: "6px", minWidth: "0", flex: "1", flexWrap: "wrap" } },
        el("span", { class: "ic-cop-spark", "aria-hidden": "true" }, "✨"),
        el("strong", { class: "ic-cop-title" }, "AI 写作助手"),
        aiRulesPillWrap
      ),
      el("div", { class: "row", style: { gap: "2px", flexShrink: "0" } },
        aiAdvToggleBtn,
        aiNewChatBtn,
        aiHistoryBtn,
        aiClearChatBtn,
        aiCloseDrawerBtn
      )
    ),
    el("div", { class: "ic-cop-controls" },
      el("div", { class: "ic-cop-mode-seg", role: "group", "aria-label": "助手工作模式" },
        aiModeAutoBtn,
        aiModeWriteBtn,
        aiModeEditBtn,
        aiModeAdviseBtn
      )
    ),
    aiAdvPanel,
    aiWriteBar
  );
  const aiDropHint = el("div", { class: "ic-cop-drop-hint hidden" }, "松开即可将文件/图片/文件夹添加为 AI 参考上下文");
  const aiPaneComposer = el("div", { class: "ic-cop-composer-wrap" },
    aiDropHint,
    aiMentionMenu,
    aiHmarkBanner,
    aiWriteCtxBar,
    copilotSelectionChip,
    aiContextStrip,
    aiSkillsStrip,
    el("div", { class: "ic-cop-composer" },
      aiInput,
      el("div", { class: "ic-cop-composer-foot" },
        el("div", { class: "ic-cop-toolbar-left" },
          aiAtBtn,
          aiEditorBtn,
          aiWriterBtn,
          aiPickSkillBtn,
          el("div", { class: "agp-model-slot ic-cop-model-slot" }, textModelPicker.el),
          aiPlanFootBtn
        ),
        el("div", { class: "row", style: { gap: "6px", flexShrink: "0", alignItems: "center" } },
          aiRunBtn
        )
      )
    )
  );
  // Accept dragged notes or folders from the left vault sidebar (#545).
  const hasVaultRefDrag = (ev) => {
    if (draggingVaultRef?.path) return true;
    const types = Array.from(ev.dataTransfer?.types || []);
    return types.includes("application/x-handraw-vault-ref");
  };
  let composerDragDepth = 0;
  aiPaneComposer.addEventListener("dragenter", (ev) => {
    if (!hasVaultRefDrag(ev)) return;
    ev.preventDefault();
    composerDragDepth++;
    aiPaneComposer.classList.add("is-drop-target");
    aiDropHint.classList.remove("hidden");
  });
  aiPaneComposer.addEventListener("dragover", (ev) => {
    if (!hasVaultRefDrag(ev)) return;
    ev.preventDefault();
    if (ev.dataTransfer) ev.dataTransfer.dropEffect = "copy";
    aiPaneComposer.classList.add("is-drop-target");
    aiDropHint.classList.remove("hidden");
  });
  aiPaneComposer.addEventListener("dragleave", (ev) => {
    if (!hasVaultRefDrag(ev)) return;
    composerDragDepth = Math.max(0, composerDragDepth - 1);
    if (composerDragDepth === 0) {
      aiPaneComposer.classList.remove("is-drop-target");
      aiDropHint.classList.add("hidden");
    }
  });
  aiPaneComposer.addEventListener("drop", (ev) => {
    if (!hasVaultRefDrag(ev)) return;
    ev.preventDefault();
    composerDragDepth = 0;
    aiPaneComposer.classList.remove("is-drop-target");
    aiDropHint.classList.add("hidden");
    let ref = draggingVaultRef;
    try {
      const raw = ev.dataTransfer?.getData("application/x-handraw-vault-ref");
      if (raw) ref = JSON.parse(raw);
    } catch {}
    draggingVaultRef = null;
    if (ref?.path) {
      addContextPath(ref.path);
      aiInput.focus();
      pulseAnchor();
    }
  });
  const aiPaneBody = el("div", { class: "ic-obs-drawer-pane" }, aiPaneHead, aiHistoryPanel, copilotFeed, aiPaneComposer);

  const linksPaneBody = el("div", { class: "ic-obs-drawer-pane hidden" }, linksCtrl.panelEl);
  const typesetAiPaneBody = el("div", { class: "ic-obs-drawer-pane ic-ts-ai-drawer-pane hidden", "aria-label": "AI 排版助手" });

  const aiDrawer = el("aside", { class: "ic-art-copilot hidden", "aria-label": "右侧辅助与双链面板" },
    el("div", { class: "ic-obs-drawer-tabs", role: "tablist" },
      drawerTabAiBtn,
      drawerTabLinksBtn
    ),
    aiPaneBody,
    typesetAiPaneBody,
    linksPaneBody
  );

  // Draggable resizer for right drawer (#120)
  const DRAWER_W_KEY = "article-right-drawer-w";
  const DEFAULT_DRAWER_W = 390;
  function applyDrawerWidth(px) {
    const clamped = Math.max(320, Math.min(640, Math.round(px || DEFAULT_DRAWER_W)));
    aiDrawer.style.flexBasis = `${clamped}px`;
    aiDrawer.style.width = `${clamped}px`;
    try { localStorage.setItem(DRAWER_W_KEY, String(clamped)); } catch {}
  }
  try {
    const savedW = parseInt(localStorage.getItem(DRAWER_W_KEY) || "", 10);
    if (savedW >= 320 && savedW <= 640) applyDrawerWidth(savedW);
    else applyDrawerWidth(DEFAULT_DRAWER_W);
  } catch { applyDrawerWidth(DEFAULT_DRAWER_W); }

  const drawerResizer = el("div", {
    class: "ic-cop-resizer hidden",
    role: "separator",
    "aria-orientation": "vertical",
    "aria-label": "拖动调整右侧面板宽度",
    title: "拖动调整宽度，双击恢复默认",
  });
  drawerResizer.addEventListener("dblclick", () => applyDrawerWidth(DEFAULT_DRAWER_W));
  drawerResizer.addEventListener("mousedown", (ev) => {
    ev.preventDefault();
    const startX = ev.clientX;
    const startW = aiDrawer.getBoundingClientRect().width || DEFAULT_DRAWER_W;
    drawerResizer.classList.add("is-dragging");
    document.body.style.userSelect = "none";
    const onMove = (mEv) => {
      applyDrawerWidth(startW + (startX - mEv.clientX));
    };
    const onUp = () => {
      drawerResizer.classList.remove("is-dragging");
      document.body.style.userSelect = "";
      window.removeEventListener("mousemove", onMove);
      window.removeEventListener("mouseup", onUp);
    };
    window.addEventListener("mousemove", onMove);
    window.addEventListener("mouseup", onUp);
  });

  function toggleAiDrawer(force) {
    const next = typeof force === "boolean" ? force : !state.aiDrawerOpen;
    state.aiDrawerOpen = next;
    if (next) {
      refreshWorkspaceRules();
    }
    if (next && (!Array.isArray(state.aiChat) || state.aiChat.length === 0) && isCurrentArticleBlank() && state.aiMode === "edit") {
      state.aiMode = "write";
    }
    renderStageMode();
    renderCopilotPanel();
    session.persist();
    if (next && state.editorActive && state.viewMode !== "preview") {
      setTimeout(() => aiInput.focus(), 40);
    }
  }

  function renderAiSkillsBar() {
    clear(aiSkillsStrip);
    const ids = Array.isArray(state.aiSkillIds) ? state.aiSkillIds : [];
    const byId = new Map();
    for (const sk of (installedSkills || [])) byId.set(sk.id, sk);
    for (const ls of (workspaceRules?.localSkills || [])) {
      if (ls?.id) byId.set(ls.id, { ...ls, isLocal: true });
    }
    const valid = ids.filter((id) => byId.has(id));
    if (valid.length !== ids.length) state.aiSkillIds = valid;
    aiSkillsStrip.classList.toggle("hidden", valid.length === 0);
    aiPickSkillBtn.textContent = valid.length > 0 ? `⚡ Skill (${valid.length})` : "⚡ Skill";
    aiPickSkillBtn.classList.toggle("is-has-skills", valid.length > 0);
    syncEditorBtnLabel();
    syncWriterBtnLabel();
    valid.forEach((id) => {
      const sk = byId.get(id);
      const rolePrefix = String(id).startsWith("topic-editor-")
        ? "🎯 "
        : (String(id).startsWith("writer-") ? "🎭 " : (sk.isLocal ? "⚡ [本库] " : "⚡ "));
      aiSkillsStrip.appendChild(el("span", { class: "ic-art-skill-chip", title: sk.description || sk.id },
        el("span", null, `${rolePrefix}${sk.name || sk.id}`),
        el("button", {
          type: "button",
          class: "ic-art-skill-chip-x",
          "aria-label": `移除 Skill ${sk.name || sk.id}`,
          onClick: () => {
            state.aiSkillIds = (state.aiSkillIds || []).filter((x) => x !== id);
            renderAiSkillsBar();
            session.persist();
          },
        }, "×")
      ));
    });
  }

  const WRITE_PRESETS = [
    {
      tag: "直出",
      label: "✍️ 一句话主题生成完整初稿",
      outline: false,
      template: "帮我写一篇关于【主题】的文章，核心观点是【一句话观点】，语气自然真诚，多用具体生活细节。",
    },
    {
      tag: "大纲",
      label: "🧭 先拟 3 个切入角度与结构大纲",
      outline: true,
      template: "帮我为【主题】规划切入角度、备选标题和文章结构大纲，面向【目标读者】。",
    },
    {
      tag: "素材",
      label: "🧩 把零散笔记 / 素材整理成文",
      outline: false,
      template: "下面是我整理的零散想法和素材，请理顺逻辑并写成一篇完整文章：\n\n",
    },
    {
      tag: "观点",
      label: "🔥 热点 / 现象深度观点拆解",
      outline: false,
      template: "针对【事件或行业现象】写一篇有独立视角的深度分析：先反常识破题，再用 3 个层次递进展开。",
    },
  ];

  function applyWriteTemplate(tpl, { outline, useRef } = {}) {
    state.aiMode = "write";
    if (typeof outline === "boolean") state.aiWriteOutlineOnly = outline;
    if (typeof useRef === "boolean") state.aiWriteUseRef = useRef;
    aiInput.value = tpl;
    resizeAiInput();
    renderCopilotPanel();
    session.persist();
    aiInput.focus();
    const m = tpl.match(/【[^】]+】/);
    if (m && typeof m.index === "number") {
      aiInput.setSelectionRange(m.index, m.index + m[0].length);
    } else {
      aiInput.setSelectionRange(tpl.length, tpl.length);
    }
  }

  const COPILOT_PRESETS = [
    {
      label: "🔍 文章拆解",
      mode: "advise",
      prompt: "请像资深内容主编一样对当前文章做系统「文章拆解」（先拆解分析，不修改原文）：\n1. 核心选题与爆点钩子（为什么吸引目标读者）\n2. 全文结构骨架与起承转合节奏（逐节提炼）\n3. 论据、案例、数据与金句的组织手法\n4. 可直接复用的同款结构模板，以及 3 个可延伸的新选题方向。",
    },
    { label: "去 AI 味", mode: "edit", prompt: "去掉文章里的 AI 味、机器套话和书面腔，改得更像真人自然表达，保留全部事实与配图链接。" },
    { label: "优化开头", mode: "edit", prompt: "重写文章开头两段，用更有画面感或反常识的切入点留住读者，正文其余部分保持不变。" },
    { label: "起 5 个标题", mode: "advise", prompt: "结合文章核心亮点，给出 5 个不同切入角度的公众号/小红书标题，每个附一句话说明适合人群。" },
    { label: "共鸣与逻辑诊断", mode: "advise", prompt: "像资深主编一样逐段诊断这篇文章哪里容易流失读者、哪里论证偏虚，并给出具体修改方向（先诊断不重写）。" },
    { label: "精简 20% 篇幅", mode: "edit", prompt: "删去重复啰嗦的过渡句，压缩约 20% 篇幅，提升信息密度与阅读节奏，保留所有配图链接。" },
  ];

  const SELECTION_PRESETS = [
    { label: "精简这段", mode: "edit", prompt: "只精简压缩这段选中文字，去掉冗余修饰，保留核心意思和节奏感。" },
    { label: "扩写润色", mode: "edit", prompt: "只扩写润色这段选中文字，补充具体画面细节或更有说服力的表达。" },
    { label: "去 AI 味", mode: "edit", prompt: "只去掉这段选中文字的 AI 味和书面腔，改得更像真人自然口吻。" },
    { label: "更有画面感", mode: "edit", prompt: "只重写这段选中文字，把抽象表述换成具象画面与动作细节。" },
  ];

  const SELECTION_QA_PRESETS = [
    { label: "解释概念", mode: "advise", prompt: "用通俗易懂的话解释这段选中内容里的核心概念或专业术语，不要诊断整篇文章。" },
    { label: "通俗举例", mode: "advise", prompt: "结合这段选中内容，举 2 个贴近日常生活的具体例子帮助读者秒懂。" },
    { label: "逻辑挑刺", mode: "advise", prompt: "只针对这段选中内容检查逻辑漏洞、表述歧义或事实风险，不点评文章其他段落。" },
    { label: "延伸背景", mode: "advise", prompt: "补充与这段选中内容相关的关键背景知识或对比维度，帮助我决定要不要展开写。" },
  ];

  function renderCopilotPanel() {
    renderWorkspaceRulesBadge();
    renderAiContextBar();
    renderAiSkillsBar();
    const curMode = state.aiMode || "auto";
    const isAuto = curMode === "auto";
    const isWrite = curMode === "write";
    const isAdvise = curMode === "advise";
    const isOutline = Boolean(state.aiWriteOutlineOnly);
    const blankDoc = isCurrentArticleBlank();
    const hasPinnedSel = !isWrite && Boolean(pinnedSelection?.text);

    aiModeAutoBtn.classList.toggle("is-active", isAuto);
    aiModeWriteBtn.classList.toggle("is-active", isWrite);
    aiModeEditBtn.classList.toggle("is-active", curMode === "edit");
    aiModeAdviseBtn.classList.toggle("is-active", isAdvise);

    aiWriteBar.classList.toggle("hidden", !isWrite);
    if (isWrite) {
      aiWriteGenreSel.value = state.aiWriteGenre || "auto";
      aiWriteLengthSel.value = state.aiWriteLength || "auto";
      aiWriteOutlineBtn.classList.toggle("is-active", isOutline);
      aiWriteOutlineBtn.setAttribute("aria-pressed", String(isOutline));
    }
    aiPlanFootBtn.classList.toggle("hidden", isWrite || isAdvise);
    aiPlanFootBtn.classList.toggle("is-has-skills", isOutline);
    aiPlanFootBtn.setAttribute("aria-pressed", String(isOutline));

    clear(aiWriteCtxBar);
    if (isWrite && !blankDoc) {
      aiWriteCtxBar.classList.remove("hidden");
      const refChk = el("input", {
        type: "checkbox",
        checked: Boolean(state.aiWriteUseRef),
        onChange: () => {
          state.aiWriteUseRef = Boolean(refChk.checked);
          session.persist();
        },
      });
      aiWriteCtxBar.append(
        el("span", { class: "ic-cop-write-ctx-hint" }, "新稿不覆盖当前文章"),
        el("label", { class: "ic-cop-write-ctx-ref", title: "勾选后将当前打开的文章作为背景资料供 AI 参考衍生新篇" },
          refChk,
          el("span", null, "📎 参考当前文章")
        )
      );
    } else {
      aiWriteCtxBar.classList.add("hidden");
    }

    aiInput.placeholder = isWrite
      ? (isOutline
        ? "输入选题或 @引用素材，先生成结构大纲…（Ctrl+Enter）"
        : "描述想写的主题、敲 @ 引用旧笔记或粘贴素材…（Ctrl+Enter）")
      : (hasPinnedSel
        ? (isAdvise
          ? "围绕选中片段自由提问（如「啥是矢量图」「通俗解释一下」）…（Ctrl+Enter）"
          : "告诉 AI 如何改写这段选中片段（仅改此处）…（Ctrl+Enter）")
        : (isAuto
          ? (isOutline
            ? "先规划模式：输入选题或 @引用笔记，先拟结构大纲…（Ctrl+Enter）"
            : (blankDoc
              ? "直接说主题写新稿，敲 @ 引用库内笔记，敲 / 呼出命令…（Ctrl+Enter）"
              : "直接说改稿、写新文章或提问；敲 @ 引用笔记，敲 / 呼出命令…"))
          : (isAdvise
            ? "问任何知识问题，敲 @ 引用笔记，或诊断文章、起标题…（Ctrl+Enter）"
            : (blankDoc
              ? "当前正文为空，直接描述主题即可帮你从 0 写一篇新文章…（Ctrl+Enter）"
              : "告诉 AI 如何修改这篇文章，敲 @ 引用笔记或选 Skill…（Ctrl+Enter）"))));
    aiRunBtn.disabled = false;
    aiRunBtn.className = aiEditing ? "btn btn-sm" : "btn btn-sm btn-primary";
    aiRunBtn.style.color = aiEditing ? "var(--accent)" : "";
    aiRunBtn.style.borderColor = aiEditing ? "var(--accent)" : "";
    aiRunBtn.textContent = aiEditing
      ? "⏹ 停止"
      : (isWrite
        ? (isOutline ? "生成大纲 🧭" : "生成新稿 ✨")
        : (isAdvise
          ? "运行"
          : (hasPinnedSel
            ? "改选中 ✨"
            : (isAuto
              ? (isOutline ? "先拟大纲 🧭" : (blankDoc ? "生成新稿 ✨" : "发送 ✨"))
              : (blankDoc ? "生成新稿 ✨" : "全文改稿 ✨")))));
    aiUndoTopBtn.classList.toggle("hidden", !lastAiUndo);
    aiDrawerToggleBtn.classList.toggle("is-active", Boolean(state.aiDrawerOpen));
    aiDrawerToggleBtn.setAttribute("aria-pressed", String(Boolean(state.aiDrawerOpen)));

    const chat = Array.isArray(state.aiChat) ? state.aiChat : [];
    aiClearChatBtn.disabled = chat.length === 0 && !aiEditing;
    const ctxStats = computeSessionContextStats();
    aiCtxMeterBtn.disabled = aiEditing || aiCompacting || ctxStats.turns < 2;
    aiCtxMeterBtn.classList.toggle("is-high", ctxStats.totalTok >= 24000);
    aiCtxMeterBtn.textContent = aiCompacting
      ? "🗜 压缩中…"
      : (ctxStats.turns >= 2 ? `🗜 ~${formatTokenCount(ctxStats.totalTok)}` : `🪙 ~${formatTokenCount(ctxStats.totalTok)}`);
    aiCtxMeterBtn.title = `当前估算上下文：正文 ~${formatTokenCount(ctxStats.docTok)} + 对话 ~${formatTokenCount(ctxStats.historyTok)} tok（${ctxStats.turns} 条）`
      + (ctxStats.lastUsage ? `\n上轮实耗：↑${formatTokenCount(ctxStats.lastUsage.inputTokens)} ↓${formatTokenCount(ctxStats.lastUsage.outputTokens)}（共 ${formatTokenCount(ctxStats.lastUsage.totalTokens)} tok）` : "")
      + (ctxStats.turns >= 2 ? "\n点击压缩历史对话（或输入 /compact）" : "\n多轮对话后可点击压缩历史上下文");

    // Pinned selection context chip + 1-click local actions (#145, #148)
    clear(copilotSelectionChip);
    if (hasPinnedSel) {
      copilotSelectionChip.classList.remove("hidden");
      const preview = pinnedSelection.text.replace(/\s+/g, " ");
      const chipPresets = isAdvise ? SELECTION_QA_PRESETS : SELECTION_PRESETS;
      const quickBar = el("div", { class: "row", style: { gap: "4px", flexWrap: "wrap", width: "100%", marginTop: "4px" } },
        ...chipPresets.map((p) => el("button", {
          type: "button",
          class: "btn btn-sm",
          style: { fontSize: "11px", padding: "2px 7px", height: "auto", lineHeight: "1.4" },
          disabled: aiEditing,
          onClick: () => runAiArticleEdit({ instructionOverride: p.prompt, modeOverride: p.mode, selectionOverride: pinnedSelection }),
        }, p.label))
      );
      copilotSelectionChip.style.flexDirection = "column";
      copilotSelectionChip.style.alignItems = "stretch";
      copilotSelectionChip.style.gap = "5px";
      const chipHead = el("div", { class: "row", style: { alignItems: "center", gap: "6px", width: "100%", minWidth: "0" } },
        el("span", { class: "ic-cop-sel-chip-ico", style: { flexShrink: "0" }, "aria-hidden": "true" }, "📌"),
        el("span", { class: "ic-cop-sel-chip-text", style: { flex: "1", minWidth: "0" }, title: pinnedSelection.text },
          `${isAdvise ? "围绕选中片段提问" : "仅改选中片段"} (${pinnedSelection.text.length} 字)：${preview.slice(0, 28)}${preview.length > 28 ? "…" : ""}`
        ),
        el("button", {
          type: "button",
          class: "ic-art-skill-chip-x",
          style: { flexShrink: "0" },
          title: isAdvise ? "取消选中，切回自由提问 / 全文建议" : "取消选中，切回全文改稿",
          "aria-label": "取消引用选中片段",
          onClick: () => {
            pinnedSelection = null;
            renderCopilotPanel();
          },
        }, "×")
      );
      copilotSelectionChip.append(chipHead, quickBar);
    } else {
      copilotSelectionChip.classList.add("hidden");
    }

    clear(copilotFeed);
    if (!chat.length && !aiEditing) {
      if (isWrite || (isAuto && blankDoc)) {
        const starters = [...WRITE_PRESETS];
        if (!blankDoc) {
          starters.unshift({
            tag: "拆解",
            label: "🔍 文章拆解：提取爆款结构、钩子与可复用模板",
            mode: "advise",
            autoRun: true,
            template: "请像资深内容主编一样对当前文章做系统「文章拆解」（先拆解分析，不修改原文）：\n1. 核心选题与爆点钩子（为什么吸引目标读者）\n2. 全文结构骨架与起承转合节奏（逐节提炼）\n3. 论据、案例、数据与金句的组织手法\n4. 可直接复用的同款结构模板，以及 3 个可延伸的新选题方向。",
          });
          starters.push({
            tag: "衍生",
            label: "🔄 基于当前文章写衍生 / 跨平台新篇",
            outline: false,
            useRef: true,
            template: "参考当前文章的核心内容，为我另写一篇【例如：小红书干货版 / 续篇 / 面向新手的通俗版】新文章。",
          });
        }
        if (!(workspaceRules?.rules?.length > 0)) {
          starters.push({
            tag: "文风",
            label: "📜 扫描我的旧文章，记住我的写作风格",
            runInit: true,
          });
        }
        copilotFeed.appendChild(el("div", { class: "ic-cop-empty" },
          el("div", { class: "ic-cop-empty-title" }, "从 0 到 1 写一篇新文章"),
          el("p", { class: "muted ic-cop-empty-desc" },
            blankDoc
              ? "直接说出想写的主题，或点击下方模板快速开始；也可以点击下方「引用笔记」参考旧文章。"
              : "放心构思新文章——成稿不会覆盖当前文档，满意后可自定义路径一键「存为新文章并打开」。"
          ),
          el("div", { class: "ic-cop-presets" },
            ...starters.map((p) => el("button", {
              type: "button",
              class: "ic-cop-preset-btn",
              onClick: () => {
                if (p.runInit) {
                  runInitAgents("");
                } else if (p.autoRun) {
                  const targetMode = p.mode || "advise";
                  state.aiMode = targetMode;
                  runAiArticleEdit({
                    instructionOverride: p.template,
                    modeOverride: targetMode,
                  });
                } else {
                  applyWriteTemplate(p.template, { outline: p.outline, useRef: p.useRef });
                }
              },
            },
              el("span", { class: "ic-cop-preset-tag" }, p.tag),
              el("span", null, p.label)
            ))
          )
        ));
        return;
      }

      const presetsToShow = hasPinnedSel
        ? (isAdvise ? SELECTION_QA_PRESETS : SELECTION_PRESETS)
        : COPILOT_PRESETS;
      const emptyTitle = hasPinnedSel
        ? (isAdvise ? "已锁定选中片段 · 划词问 AI" : "已锁定选中片段 · 局部精准改写")
        : (isAuto
          ? "AI 写作与改稿助手"
          : (isAdvise ? "随时问 AI，查概念或聊文章" : "边写边聊，所见即所得改稿"));
      const emptyDesc = hasPinnedSel
        ? (isAdvise
          ? "可直接问概念、查事实、要例子，或只针对这一小段提建议，不会跑去诊断整篇文章。"
          : "本次改写只会替换你选中的这一小段，不会改动文章其他段落；点下方快捷指令或在输入框补充要求即可。")
        : (isAuto
          ? "一句话自动判断改稿、另写新文章或问答；支持 @ 引用库内笔记、/ 呼出命令，自动遵循本库写作风格规范。"
          : (isAdvise
            ? "支持直接问通用知识问题（如「啥是矢量图」），也支持按需起标题、诊断文章结构。"
            : "支持调用已安装的写作 / 排雷 Skill；在左侧正文划选任意段落，还能只改局部不伤全文。"));
      copilotFeed.appendChild(el("div", { class: "ic-cop-empty" },
        el("div", { class: "ic-cop-empty-title" }, emptyTitle),
        el("p", { class: "muted ic-cop-empty-desc" }, emptyDesc),
        el("div", { class: "ic-cop-presets" },
          ...(isAuto && !hasPinnedSel ? [
            el("button", {
              type: "button",
              class: "ic-cop-preset-btn",
              onClick: () => applyWriteTemplate("帮我另写一篇关于【主题】的新文章（不改当前文章），核心观点是【观点】。", { outline: false }),
            },
              el("span", { class: "ic-cop-preset-tag" }, "新稿"),
              el("span", null, "✍️ 不改当前文，另起一篇新文章")
            ),
          ] : []),
          ...presetsToShow.map((p) => el("button", {
            type: "button",
            class: "ic-cop-preset-btn",
            onClick: () => {
              if (!isAuto) state.aiMode = p.mode;
              runAiArticleEdit({
                instructionOverride: p.prompt,
                modeOverride: p.mode,
                selectionOverride: hasPinnedSel ? pinnedSelection : undefined,
              });
            },
          },
            el("span", { class: "ic-cop-preset-tag" }, hasPinnedSel ? (isAdvise ? "问答" : "局部") : (p.mode === "advise" ? "问答" : "改稿")),
            el("span", null, p.label)
          ))
        )
      ));
      return;
    }

    const toolIconOf = (tool) => ({
      run_command: "💻",
      mcp_call: "🔌",
      configure_mcp: "🔌",
      read_file: "📄",
      list_files: "📁",
      search_files: "🔎",
      write_file: "✏️",
      edit_file: "✂️",
      web_search: "🔍",
      fetch_url: "🌐",
      download_file: "📥",
      read_hmark_project: "📌",
      import_hmark_images: "🖼",
    }[tool] || "🛠");

    chat.forEach((msg) => {
      if (msg.role === "user") {
        copilotFeed.appendChild(el("div", { class: "ic-cop-msg is-user" },
          msg.selection ? el("div", { class: "ic-cop-msg-quote" }, `📌 ${msg.selection.slice(0, 60)}${msg.selection.length > 60 ? "…" : ""}`) : null,
          el("div", { class: "ic-cop-msg-text" }, msg.text || ""),
          Array.isArray(msg.skills) && msg.skills.length
            ? el("div", { class: "ic-cop-msg-tags" }, ...msg.skills.map((s) => el("span", { class: "badge badge-accent" }, `⚡ ${s}`)))
            : null
        ));
        return;
      }

      // Assistant advice message
      const formatEngineMeta = (m) => {
        const parts = [];
        if (m.harnessName) parts.push(m.harnessName);
        if (m.model && m.model !== m.harnessName) parts.push(m.model);
        if (m.elapsedMs > 0) parts.push(`${(m.elapsedMs / 1000).toFixed(1)}s`);
        if (m.usage?.totalTokens > 0) {
          parts.push(`${m.usage.estimated ? "~" : ""}${formatTokenCount(m.usage.totalTokens)} tok`);
        }
        if (m.warmSession) parts.push("热会话");
        return parts.join(" · ");
      };

      const renderHarnessMetaBadges = (m) => {
        const out = [];
        if (Array.isArray(m.loadedRules) && m.loadedRules.length) {
          const ruleLabel = (p) => /(?:^|\/)AGENTS\.md$/i.test(String(p || "")) ? "本库写作风格规范" : p;
          out.push(el("span", {
            class: "badge",
            title: `已自动遵循写作风格规范：${m.loadedRules.map((r) => ruleLabel(r.path)).join(" → ")}`,
          }, m.loadedRules.length > 1 ? `📜 风格规范×${m.loadedRules.length}` : `📜 ${ruleLabel(m.loadedRules[0].path)}`));
        }
        if (Array.isArray(m.usedContext) && m.usedContext.length) {
          out.push(el("span", {
            class: "badge",
            title: `已参考上下文：${m.usedContext.map((c) => c.path).join("、")}`,
          }, `📎 ${m.usedContext.length} 篇参考`));
        }
        if (Array.isArray(m.researchSteps) && m.researchSteps.length) {
          const webSteps = m.researchSteps.filter((st) => st.tool === "web_search" || st.tool === "fetch_url");
          if (webSteps.length) {
            out.push(el("span", {
              class: "badge",
              title: webSteps.map((st) => `${st.tool === "web_search" ? "🔍" : "🌐"} ${st.title || st.target}${st.ok ? "" : " (失败)"}`).join("\n"),
            }, `🌐 外部资料×${webSteps.length}`));
          }
          const localSteps = m.researchSteps.filter((st) => ["list_files", "read_file", "search_files", "write_file", "edit_file", "run_command", "read_hmark_project", "import_hmark_images"].includes(st.tool));
          if (localSteps.length) {
            const failCnt = localSteps.filter((st) => !st.ok).length;
            out.push(el("span", {
              class: "badge" + (failCnt === 0 ? " badge-ok" : ""),
              title: localSteps.map((st) => `• ${st.tool}(${st.target || ""})${st.ok ? "" : " [失败]"}${st.note ? ` — ${st.note}` : ""}`).join("\n"),
            }, `🛠 本地工具×${localSteps.length}`));
          }
          const mcpSteps = m.researchSteps.filter((st) => st.tool === "mcp_call");
          if (mcpSteps.length) {
            const failCnt = mcpSteps.filter((st) => !st.ok).length;
            out.push(el("span", {
              class: "badge" + (failCnt === 0 ? " badge-ok" : ""),
              title: mcpSteps.map((st) => `• mcp:${st.target || ""}${st.ok ? "" : " [失败]"}${st.note ? ` — ${st.note}` : ""}`).join("\n"),
            }, `🔌 MCP×${mcpSteps.length}`));
          }
        }
        if (Array.isArray(m.downloadedFiles) && m.downloadedFiles.length) {
          out.push(el("span", {
            class: "badge badge-ok",
            title: `已下载到文章库：\n${m.downloadedFiles.map((f) => `• ${f.path}`).join("\n")}`,
          }, `📥 已下载×${m.downloadedFiles.length}`));
        }
        return out;
      };

      const renderToolTraceDrawer = (m) => {
        const steps = Array.isArray(m?.researchSteps) ? m.researchSteps : [];
        if (!steps.length) return null;
        const failCnt = steps.filter((s) => s.ok === false).length;
        const totalMs = steps.reduce((acc, s) => acc + (Number(s.elapsedMs) || 0), 0);
        const timeStr = totalMs >= 1000 ? `${(totalMs / 1000).toFixed(1)}s` : (totalMs > 0 ? `${totalMs}ms` : "");
        return el("details", { class: "ic-cop-trace" },
          el("summary", { class: "ic-cop-trace-summary" },
            el("span", null, `${failCnt > 0 ? "⚠️" : "✓"} 执行过程 · ${steps.length} 步${timeStr ? ` · ${timeStr}` : ""}`),
            el("span", { class: "muted", style: { fontSize: "11px" } }, "点击展开")
          ),
          el("div", { class: "ic-cop-trace-body" },
            ...steps.map((st) => {
              const msTxt = st.elapsedMs ? (st.elapsedMs >= 1000 ? `${(st.elapsedMs / 1000).toFixed(1)}s` : `${st.elapsedMs}ms`) : "";
              return el("div", { class: "ic-cop-step-row" },
                el("div", { class: "ic-cop-step-head" },
                  el("span", { class: "ic-cop-step-title mono", title: `${st.tool}: ${st.target || ""}` },
                    `${toolIconOf(st.tool)} ${st.tool}${st.target ? ` · ${st.target}` : ""}`
                  ),
                  el("span", { class: "ic-cop-step-meta mono" },
                    `${st.ok ? "✓" : "✗"}${st.note ? ` ${st.note}` : ""}${msTxt ? ` (${msTxt})` : ""}`
                  )
                ),
                st.diff ? renderUnifiedDiffBlock(st.diff) : null,
                !st.diff && st.preview ? el("pre", { class: "ic-cop-step-preview" }, st.preview) : null
              );
            })
          )
        );
      };

      // Compacted context memory card (#441)
      if (msg.kind === "compact") {
        copilotFeed.appendChild(el("div", { class: "ic-cop-msg is-ai ic-cop-compact-card" },
          el("div", { class: "ic-cop-msg-meta" },
            el("span", { class: "badge badge-ok" }, "🧭 上下文摘要"),
            msg.compactedTurns ? el("span", { class: "badge" }, `已压缩 ${msg.compactedTurns} 条`) : null,
            msg.beforeTokens && msg.afterTokens
              ? el("span", { class: "muted mono", style: { fontSize: "11px" } }, `~${formatTokenCount(msg.beforeTokens)} → ~${formatTokenCount(msg.afterTokens)} tok`)
              : null
          ),
          renderCopilotMarkdown(msg.reply || "")
        ));
        return;
      }

      // Assistant outline card (#419)
      if (msg.kind === "outline") {
        const metaText = formatEngineMeta(msg);
        copilotFeed.appendChild(el("div", { class: "ic-cop-msg is-ai ic-cop-outline-card" },
          el("div", { class: "ic-cop-msg-meta" },
            el("span", { class: "badge badge-accent" }, "🧭 结构大纲"),
            ...renderHarnessMetaBadges(msg),
            ...(msg.usedSkills || []).map((u) => el("span", { class: "badge" }, `⚡ ${u.name || u.id}`)),
            metaText ? el("span", { class: "ic-cop-engine-meta mono" }, metaText) : null
          ),
          renderToolTraceDrawer(msg),
          renderCopilotMarkdown(msg.reply || ""),
          el("div", { class: "ic-cop-msg-actions" },
            el("button", {
              type: "button",
              class: "btn btn-sm btn-primary",
              disabled: aiEditing,
              onClick: () => {
                state.aiMode = "write";
                state.aiWriteOutlineOnly = false;
                runAiArticleEdit({
                  instructionOverride: "请严格按照上面确认的这篇文章大纲与核心立意，撰写完整、可直接发布的中文 Markdown 正文。",
                  modeOverride: "write",
                  outlineOverride: false,
                });
              },
            }, "✨ 按此大纲生成全文"),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: async () => {
                try {
                  await navigator.clipboard.writeText(msg.reply || "");
                  inkFeedback("已复制大纲", { icon: "copy" });
                } catch { toast("复制失败"); }
              },
            }, "复制"),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => {
                state.aiMode = "write";
                state.aiWriteOutlineOnly = true;
                aiInput.value = "请调整一下这份大纲：";
                resizeAiInput();
                renderCopilotPanel();
                aiInput.focus();
                aiInput.setSelectionRange(aiInput.value.length, aiInput.value.length);
              },
            }, "继续微调")
          )
        ));
        return;
      }

      if (msg.kind === "advise") {
        const metaText = formatEngineMeta(msg);
        copilotFeed.appendChild(el("div", { class: "ic-cop-msg is-ai" },
          el("div", { class: "ic-cop-msg-meta" },
            el("span", { class: "badge" }, msg.selection ? "划词问答" : "AI 回复"),
            ...renderHarnessMetaBadges(msg),
            ...(msg.usedSkills || []).map((u) => el("span", { class: "badge badge-accent" }, `⚡ ${u.name || u.id}`)),
            metaText ? el("span", { class: "ic-cop-engine-meta mono" }, metaText) : null
          ),
          renderToolTraceDrawer(msg),
          renderCopilotMarkdown(msg.reply || ""),
          el("div", { class: "ic-cop-msg-actions" },
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: async () => {
                try {
                  await navigator.clipboard.writeText(msg.reply || "");
                  inkFeedback("已复制回复", { icon: "copy" });
                } catch { toast("复制失败"); }
              },
            }, "复制"),
            !msg.selection
              ? el("button", {
                  type: "button",
                  class: "btn btn-sm",
                  onClick: () => {
                    state.aiMode = "write";
                    state.aiWriteOutlineOnly = false;
                    aiInput.value = "请结合你刚才的回复与思路，帮我写一篇完整的新文章。";
                    resizeAiInput();
                    renderCopilotPanel();
                    aiInput.focus();
                  },
                }, "按此写新稿 →")
              : null,
            !blankDoc || msg.selection
              ? el("button", {
                  type: "button",
                  class: "btn btn-sm",
                  onClick: () => {
                    state.aiMode = "edit";
                    if (msg.selection) {
                      if (!pinnedSelection?.text) pinnedSelection = { text: msg.selection };
                      aiInput.value = "结合刚才的讨论，帮我优化这段选中内容。";
                    } else {
                      aiInput.value = "请结合你刚才的回复，帮我修改文章相关段落。";
                    }
                    resizeAiInput();
                    renderCopilotPanel();
                    aiInput.focus();
                  },
                }, msg.selection ? "按此改选中片段 →" : "按此改稿 →")
              : null,
            ...renderWriterFeedbackBtns(msg, msg.reply || "", state.title || "AI 助手回复")
          )
        ));
        return;
      }

      // Assistant new article draft card (#419, #420)
      if (msg.revision && msg.revision.kind === "write") {
        const rev = msg.revision;
        const isAgents = Boolean(rev.isAgentsInit);
        const isReviewing = activeDiffReview?.msgId === msg.id;
        const charCount = String(rev.content || "").replace(/\s+/g, "").length;
        const canUndoThis = Boolean(lastAiUndo && lastAiUndo.msgId === msg.id);
        if (!rev.targetPath) {
          rev.targetPath = isAgents
            ? "AGENTS.md"
            : (rev.suggestedPath || resolveNewAutoSavePath(rev.title || "未命名新文章"));
        }
        const excerpt = String(rev.content || "")
          .replace(/^#+\s+.*$/m, "")
          .replace(/\s+/g, " ")
          .trim()
          .slice(0, 140);
        const cardPathIn = el("input", {
          type: "text",
          class: "ic-draft-path-in mono",
          value: rev.targetPath,
          disabled: Boolean(msg.savedPath),
          title: "保存路径（支持子目录，如 公众号/文章标题.md）",
          "aria-label": "保存路径",
          onInput: () => { rev.targetPath = cardPathIn.value.trim(); },
        });

        copilotFeed.appendChild(el("div", {
          class: "ic-cop-msg is-ai ic-cop-rev-card ic-cop-draft-card" + (isReviewing ? " is-reviewing" : "") + (msg.applied ? " is-applied" : ""),
        },
          el("div", { class: "ic-cop-msg-meta" },
            el("span", { class: "badge badge-accent" }, isAgents ? "📜 本库写作风格规范草稿" : "✨ 新文章初稿"),
            ...renderHarnessMetaBadges(msg),
            ...(rev.usedSkills || []).map((u) => el("span", { class: "badge" }, `⚡ ${u.name || u.id}`)),
            el("span", { class: "muted mono", style: { fontSize: "11px" } }, `约 ${charCount} 字`),
            formatEngineMeta(msg) ? el("span", { class: "ic-cop-engine-meta mono" }, formatEngineMeta(msg)) : null,
            msg.savedPath
              ? el("span", { class: "badge badge-ok" }, isAgents ? "✓ 已保存规范" : "✓ 已存为新文")
              : (msg.applied ? el("span", { class: "badge badge-ok" }, "✓ 已写入") : null),
            msg.discarded ? el("span", { class: "badge" }, "已忽略") : null
          ),
          renderToolTraceDrawer(msg),
          el("div", { class: "ic-cop-draft-title" }, isAgents ? "本库写作风格规范" : (rev.title || "未命名新文章")),
          el("p", { class: "ic-cop-rev-summary" }, rev.summary || "已完成新文章初稿"),
          !msg.applied && !msg.discarded
            ? el("div", { class: "ic-draft-path-row" },
                el("span", { class: "muted", style: { fontSize: "11px", flexShrink: "0" } }, "路径："),
                cardPathIn
              )
            : null,
          excerpt ? el("div", { class: "ic-cop-draft-excerpt" }, `${excerpt}${excerpt.length >= 140 ? "…" : ""}`) : null,
          el("div", { class: "ic-cop-msg-actions" },
            el("button", {
              type: "button",
              class: "btn btn-sm" + (isReviewing ? " is-active" : ""),
              onClick: () => (isReviewing ? exitInlineDiffReview() : openInlineDiffReview(msg)),
            }, isReviewing ? "收起预览" : "📄 预览全文"),
            !msg.applied && !msg.discarded
              ? (isAgents
                ? el("button", {
                    type: "button",
                    class: "btn btn-sm btn-primary",
                    onClick: () => saveDraftAsNewArticle(msg, cardPathIn.value),
                  }, "✓ 保存为本库写作风格规范")
                : (blankDoc
                  ? el("button", {
                      type: "button",
                      class: "btn btn-sm btn-primary",
                      onClick: () => applyRevisionDirect(msg),
                    }, "✓ 写入当前页")
                  : el("button", {
                      type: "button",
                      class: "btn btn-sm btn-primary",
                      onClick: () => saveDraftAsNewArticle(msg, cardPathIn.value),
                    }, "＋ 存为新文章")))
              : null,
            !msg.applied && !msg.discarded && !isAgents
              ? (blankDoc
                ? el("button", {
                    type: "button",
                    class: "btn btn-sm",
                    onClick: () => saveDraftAsNewArticle(msg, cardPathIn.value),
                  }, "＋ 另存为新文")
                : el("button", {
                    type: "button",
                    class: "btn btn-sm",
                    onClick: () => applyRevisionDirect(msg),
                  }, "覆盖当前页"))
              : null,
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: async () => {
                try {
                  await navigator.clipboard.writeText(rev.content || "");
                  inkFeedback("已复制全文", { icon: "copy" });
                } catch { toast("复制失败"); }
              },
            }, "复制"),
            canUndoThis
              ? el("button", { type: "button", class: "btn btn-sm", onClick: undoLastAiRevision }, "↩ 撤销写入")
              : null,
            ...renderWriterFeedbackBtns(msg, rev.content || "", rev.title || state.title || "AI 新文章初稿")
          )
        ));
        return;
      }

      // Assistant revision card (edit or selection)
      if (msg.revision) {
        const rev = msg.revision;
        const isReviewing = activeDiffReview?.msgId === msg.id;
        const charDelta = rev.kind === "selection"
          ? `${(rev.selection || "").length} → ${(rev.replacement || "").length} 字`
          : `${(rev.prevContent || "").length} → ${(rev.content || "").length} 字`;
        const canUndoThis = Boolean(lastAiUndo && lastAiUndo.msgId === msg.id);

        copilotFeed.appendChild(el("div", {
          class: "ic-cop-msg is-ai ic-cop-rev-card" + (isReviewing ? " is-reviewing" : "") + (msg.applied ? " is-applied" : ""),
        },
          el("div", { class: "ic-cop-msg-meta" },
            el("span", { class: "badge badge-accent" }, rev.kind === "selection" ? "局部改写" : "全文修订"),
            ...renderHarnessMetaBadges(msg),
            ...(rev.usedSkills || []).map((u) => el("span", { class: "badge" }, `⚡ ${u.name || u.id}`)),
            el("span", { class: "muted mono", style: { fontSize: "11px" } }, charDelta),
            formatEngineMeta(msg) ? el("span", { class: "ic-cop-engine-meta mono" }, formatEngineMeta(msg)) : null,
            msg.applied ? el("span", { class: "badge badge-ok" }, "✓ 已应用") : null,
            msg.discarded ? el("span", { class: "badge" }, "已忽略") : null
          ),
          renderToolTraceDrawer(msg),
          el("p", { class: "ic-cop-rev-summary" }, rev.summary || "已完成文章修改"),
          rev.kind === "selection" && rev.replacement
            ? el("div", { class: "ic-cop-sel-preview" }, renderInlineWordDiff(rev.selection || "", rev.replacement || ""))
            : null,
          el("div", { class: "ic-cop-msg-actions" },
            !msg.applied && !msg.discarded
              ? el("button", {
                  type: "button",
                  class: "btn btn-sm" + (isReviewing ? " is-active" : ""),
                  onClick: () => (isReviewing ? exitInlineDiffReview() : openInlineDiffReview(msg)),
                }, isReviewing ? "收起审阅" : "🔍 审阅改动")
              : null,
            !msg.applied && !msg.discarded
              ? el("button", {
                  type: "button",
                  class: "btn btn-sm btn-primary",
                  onClick: () => applyRevisionDirect(msg),
                }, rev.kind === "selection" ? "✓ 替换选中" : "✓ 应用全部")
              : null,
            !msg.applied && !msg.discarded
              ? el("button", {
                  type: "button",
                  class: "btn btn-sm",
                  onClick: () => {
                    msg.discarded = true;
                    if (activeDiffReview?.msgId === msg.id) activeDiffReview = null;
                    renderStageMode();
                    renderCopilotPanel();
                    session.persist();
                    saveActiveAiChatSession();
                  },
                }, "放弃")
              : null,
            canUndoThis
              ? el("button", { type: "button", class: "btn btn-sm", onClick: undoLastAiRevision }, "↩ 撤销这次改动")
              : null,
            msg.discarded
              ? el("button", {
                  type: "button",
                  class: "btn btn-sm",
                  onClick: () => {
                    msg.discarded = false;
                    openInlineDiffReview(msg);
                  },
                }, "重新查看")
              : null,
            ...renderWriterFeedbackBtns(
              msg,
              rev.kind === "selection" ? (rev.replacement || "") : (rev.content || ""),
              state.title || "AI 改写片段"
            )
          )
        ));
      }
    });

    if (aiEditing) {
      const thinkSpan = el("span", { class: "ic-cop-think-txt" },
        `正在调用 ${textModelPicker.getDisplayLabel()}…${aiEditElapsedSec > 0 ? ` (${aiEditElapsedSec}s)` : ""}`
      );
      const stepNodes = (liveAiSteps || []).slice(-8).map((st) => {
        const icon = st.phase === "tool_start"
          ? "⏳"
          : (st.phase === "thinking" ? "💭" : (st.ok ? "✓" : "✗"));
        const label = st.phase === "thinking"
          ? (st.note || "推理中…")
          : `${st.tool}${st.target ? ` · ${st.target}` : ""}${st.phase === "tool_done" && st.elapsedMs ? ` (${st.elapsedMs}ms)` : ""}`;
        return el("div", { class: "ic-cop-step-row" },
          el("div", { class: "ic-cop-step-head" },
            el("span", { class: "ic-cop-step-title mono", title: label }, `${icon} ${label}`),
            st.phase === "tool_done" && st.note ? el("span", { class: "ic-cop-step-meta mono" }, st.note) : null
          )
        );
      });
      const approvalCard = pendingAiApproval ? (() => {
        const ap = pendingAiApproval;
        const toolName = `${toolIconOf(ap.tool)} ${ap.tool}`;
        return el("div", { class: "ic-cop-approval-card" },
          el("div", { class: "ic-cop-approval-head" },
            el("strong", null, `🛡 待确认执行 · ${toolName}`),
            ap.target ? el("span", { class: "mono ic-cop-approval-target", title: ap.target }, ap.target) : null
          ),
          ap.summary ? el("div", { class: "muted", style: { fontSize: "11.5px" } }, ap.summary) : null,
          ap.command ? el("pre", { class: "ic-cop-step-preview" }, ap.command) : null,
          ap.diff ? renderUnifiedDiffBlock(ap.diff) : null,
          el("div", { class: "ic-cop-approval-actions" },
            el("button", {
              type: "button",
              class: "btn btn-sm btn-primary",
              disabled: Boolean(ap.busy),
              onClick: () => submitAiApproval("allow_once"),
            }, ap.busy ? "提交中…" : "✓ 允许一次"),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              disabled: Boolean(ap.busy),
              onClick: () => submitAiApproval("allow_session"),
            }, "✓ 本次会话免确认"),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              disabled: Boolean(ap.busy),
              onClick: () => submitAiApproval("deny"),
            }, "✕ 拒绝")
          )
        );
      })() : null;
      const streamBox = liveAiStreamText
        ? el("div", { class: "ic-cop-stream-box" },
            renderCopilotMarkdown(liveAiStreamText),
            el("span", { class: "ic-cop-stream-cursor", "aria-hidden": "true" })
          )
        : null;
      copilotFeed.appendChild(el("div", { class: "ic-cop-msg is-ai ic-cop-thinking ic-cop-thinking-col" },
        el("div", { class: "ic-cop-thinking-head" },
          el("span", { class: "ic-cop-dot" }),
          thinkSpan
        ),
        stepNodes.length ? el("div", { class: "ic-cop-live-steps" }, ...stepNodes) : null,
        approvalCard,
        streamBox
      ));
    }

    copilotFeed.scrollTop = copilotFeed.scrollHeight;
    requestAnimationFrame(() => {
      if (copilotFeed.isConnected) {
        copilotFeed.scrollTop = copilotFeed.scrollHeight;
      }
    });
  }

  function replaceSelectionInContent(fullContent, selObj, replacement) {
    const src = String(fullContent || "").replace(/\r\n/g, "\n");
    const rep = String(replacement ?? "").replace(/\r\n/g, "\n");
    const target = String(selObj?.text || "").replace(/\r\n/g, "\n");
    const rawTarget = String(selObj?.rawText ?? "").replace(/\r\n/g, "\n");
    if (!target && !rawTarget) return src;

    // 1. Prefer exact [from, to] offset slice from CodeMirror / textarea when still aligned (#145).
    const from = typeof selObj?.from === "number" ? selObj.from : -1;
    const to = typeof selObj?.to === "number" ? selObj.to : -1;
    if (from >= 0 && to > from && to <= src.length) {
      const slice = src.slice(from, to);
      if ((rawTarget && slice === rawTarget) || slice.trim() === target) {
        const leadWS = slice.match(/^\s*/)?.[0] || "";
        const trailWS = slice.match(/\s*$/)?.[0] || "";
        return src.slice(0, from) + leadWS + rep.trim() + trailWS + src.slice(to);
      }
    }

    // 2. Fallback to exact substring match.
    if (rawTarget) {
      const rIdx = src.indexOf(rawTarget);
      if (rIdx >= 0) {
        const leadWS = rawTarget.match(/^\s*/)?.[0] || "";
        const trailWS = rawTarget.match(/\s*$/)?.[0] || "";
        return src.slice(0, rIdx) + leadWS + rep.trim() + trailWS + src.slice(rIdx + rawTarget.length);
      }
    }
    const idx = src.indexOf(target);
    if (idx >= 0) {
      return src.slice(0, idx) + rep + src.slice(idx + target.length);
    }
    return src;
  }

  async function runInitAgents(extraInstruction = "") {
    if (aiEditing) return;
    if (!Array.isArray(state.aiChat)) state.aiChat = [];
    const labelText = extraInstruction ? `/init ${extraInstruction}` : "/init（扫描代表作提炼本库写作风格规范）";
    state.aiChat.push({
      id: `u_${Date.now()}`,
      role: "user",
      text: labelText,
    });
    state.aiDrawerOpen = true;
    aiEditing = true;
    aiEditElapsedSec = 0;
    if (aiEditTimer) clearInterval(aiEditTimer);
    aiEditTimer = setInterval(() => {
      aiEditElapsedSec += 1;
      const span = copilotFeed.querySelector(".ic-cop-think-txt");
      if (span) span.textContent = `正在扫描代表作并提炼本库写作风格规范… (${aiEditElapsedSec}s)`;
    }, 1000);
    renderStageMode();
    renderCopilotPanel();
    const activeRef = textModelPicker.getValue();
    state.textModelRef = activeRef;
    try {
      const res = await api("POST", "/api/article/vault/init-agents", {
        instruction: extraInstruction,
        textModelRef: activeRef,
      });
      const aiMsg = {
        id: `a_${Date.now()}`,
        role: "assistant",
        kind: "write",
        applied: false,
        discarded: false,
        savedPath: "",
        source: res.source || "",
        harness: res.harness || "",
        harnessName: res.harnessName || "",
        model: res.model || "",
        elapsedMs: Number(res.elapsedMs || 0),
        revision: {
          kind: "write",
          isAgentsInit: true,
          title: "本库写作风格规范",
          suggestedPath: "AGENTS.md",
          targetPath: "AGENTS.md",
          content: res.content || "",
          prevTitle: state.title || "",
          prevContent: state.content || "",
          summary: res.summary || "已提炼本库写作风格规范，确认后点击保存即可生效",
          usedSkills: [],
        },
      };
      state.aiChat.push(aiMsg);
      openInlineDiffReview(aiMsg);
      toast("本库写作风格规范草稿已就绪，预览确认后点击「保存为本库写作风格规范」");
      session.persist();
      saveActiveAiChatSession({ immediate: true });
    } catch (e) {
      state.aiChat.push({
        id: `err_${Date.now()}`,
        role: "assistant",
        kind: "advise",
        reply: `⚠️ 提炼本库写作风格规范失败：${e.message || "请求失败"}`,
      });
      saveActiveAiChatSession({ immediate: true });
      toast(e.message || "提炼本库写作风格规范失败");
    } finally {
      aiEditing = false;
      if (aiEditTimer) { clearInterval(aiEditTimer); aiEditTimer = null; }
      if (aiDrawer.isConnected) {
        renderStageMode();
        renderCopilotPanel();
      }
    }
  }

  async function runAiCompactContext() {
    if (aiEditing || aiCompacting) return;
    const chat = Array.isArray(state.aiChat) ? state.aiChat : [];
    if (chat.length < 2) {
      toast("当前对话轮次较少，无需压缩");
      return;
    }
    const keepTail = chat.length > 3 ? 2 : 0;
    const older = keepTail > 0 ? chat.slice(0, -keepTail) : chat.slice();
    const recent = keepTail > 0 ? chat.slice(-keepTail) : [];
    const history = older.map((m) => ({
      role: m.role === "user" ? "user" : "assistant",
      content: m.role === "user"
        ? (m.text || "")
        : (m.kind === "advise" || m.kind === "outline" || m.kind === "compact"
          ? (m.reply || "")
          : (m.revision?.summary || "已完成改稿")),
    })).filter((h) => h.content);
    if (!history.length) {
      toast("没有可压缩的对话内容");
      return;
    }
    aiCompacting = true;
    renderCopilotPanel();
    try {
      const res = await api("POST", "/api/article/compact", {
        title: state.title || "",
        history,
        textModelRef: textModelPicker.getValue(),
        sessionKey: getAiSessionKey(),
      });
      const summaryMsg = {
        id: `cmp_${Date.now()}`,
        role: "assistant",
        kind: "compact",
        reply: res.summary || "",
        compactedTurns: res.compactedTurns || history.length,
        beforeTokens: res.beforeTokens || 0,
        afterTokens: res.afterTokens || 0,
      };
      state.aiChat = [summaryMsg, ...recent];
      session.persist();
      saveActiveAiChatSession({ immediate: true });
      toast(`已压缩 ${summaryMsg.compactedTurns} 条历史（~${formatTokenCount(summaryMsg.beforeTokens)} → ~${formatTokenCount(summaryMsg.afterTokens)} tok）`);
    } catch (e) {
      toast(e.message || "压缩上下文失败");
    } finally {
      aiCompacting = false;
      if (aiDrawer.isConnected) renderCopilotPanel();
    }
  }

  async function runAiArticleEdit({ instructionOverride, modeOverride, selectionOverride, outlineOverride } = {}) {
    if (aiEditing) return;
    const instruction = (typeof instructionOverride === "string" ? instructionOverride : aiInput.value).trim();
    if (!instruction) {
      toast("请先输入希望 AI 处理或创作的具体要求");
      aiInput.focus();
      return;
    }
    // Built-in /init and /compact slash commands (#420, #441)
    if (/^\/compact\b/i.test(instruction)) {
      if (typeof instructionOverride !== "string") {
        aiInput.value = "";
        resizeAiInput();
      }
      await runAiCompactContext();
      return;
    }
    const initMatch = instruction.match(/^\/init(?:\s+([\s\S]*))?$/i);
    if (initMatch) {
      if (typeof instructionOverride !== "string") {
        aiInput.value = "";
        resizeAiInput();
      }
      await runInitAgents((initMatch[1] || "").trim());
      return;
    }

    let mode = modeOverride || state.aiMode || "auto";
    const blankDoc = isCurrentArticleBlank();
    if (mode === "edit" && blankDoc && !selectionOverride?.text && !pinnedSelection?.text) {
      mode = "write";
      state.aiMode = "write";
    }
    const outlineOnly = (mode === "write" || mode === "auto")
      ? (typeof outlineOverride === "boolean" ? outlineOverride : Boolean(state.aiWriteOutlineOnly))
      : false;
    const selObj = mode === "write" ? null : (selectionOverride || pinnedSelection || captureCurrentEditorSelection());
    const selText = selObj?.text || "";
    const skillIds = Array.isArray(state.aiSkillIds) ? state.aiSkillIds : [];
    const byId = new Map((installedSkills || []).map((sk) => [sk.id, sk]));
    for (const ls of (workspaceRules?.localSkills || [])) {
      if (ls?.id) byId.set(ls.id, ls);
    }
    const skillNames = skillIds.map((id) => byId.get(id)?.name || id);
    const contextPaths = Array.isArray(state.aiContextPaths) ? state.aiContextPaths.filter(Boolean) : [];

    if (!Array.isArray(state.aiChat)) state.aiChat = [];
    const history = state.aiChat.slice(-8).map((m) => ({
      role: m.role === "user" ? "user" : "assistant",
      content: m.role === "user"
        ? (m.text || "")
        : (m.kind === "compact"
          ? `【较早对话摘要】\n${m.reply || ""}`
          : (m.kind === "advise" || m.kind === "outline"
            ? (m.reply || "")
            : (m.kind === "write" && m.revision?.content
              ? `【上一版新稿】\n标题：${m.revision.title || ""}\n\n${String(m.revision.content).slice(0, 2600)}`
              : (m.revision?.summary || "已完成改稿")))),
    })).filter((h) => h.content);

    state.aiChat.push({
      id: `u_${Date.now()}`,
      role: "user",
      text: instruction,
      selection: selText,
      skills: [...contextPaths.map((p) => `@${p.split("/").pop() || p}`), ...skillNames],
    });
    if (!state.aiChatSessionId) state.aiChatSessionId = newAiChatSessionId();
    saveActiveAiChatSession({ immediate: true });
    if (typeof instructionOverride !== "string") {
      aiInput.value = "";
      resizeAiInput();
    }
    state.aiDrawerOpen = true;
    aiEditing = true;
    aiEditElapsedSec = 0;
    if (aiEditTimer) clearInterval(aiEditTimer);
    aiEditTimer = setInterval(() => {
      aiEditElapsedSec += 1;
      const span = copilotFeed.querySelector(".ic-cop-think-txt");
      if (span) span.textContent = `正在调用 ${textModelPicker.getDisplayLabel()}… (${aiEditElapsedSec}s)`;
    }, 1000);
    renderStageMode();
    renderCopilotPanel();

    const prevTitle = state.title || "";
    const prevContent = state.content || "";
    const activeRef = textModelPicker.getValue();
    state.textModelRef = activeRef;
    activeAiAbort = new AbortController();
    activeAiTraceId = `tr_${Date.now()}_${Math.random().toString(36).slice(2, 7)}`;
    liveAiSteps = [];
    liveAiStreamText = "";
    pendingAiApproval = null;
    try {
      const payload = {
        title: prevTitle,
        content: prevContent,
        activeFile: state.activeFile || "",
        contextPaths,
        ignoreRules: Boolean(state.aiIgnoreRules),
        instruction,
        mode,
        selection: selText,
        selectionStart: typeof selObj?.from === "number" ? selObj.from : -1,
        selectionEnd: typeof selObj?.to === "number" ? selObj.to : -1,
        history,
        skillIds,
        textModelRef: activeRef,
        sessionKey: getAiSessionKey(),
        toolMode: state.aiToolMode || "workspace-write",
        traceId: activeAiTraceId,
        requireApproval: state.aiRequireApproval !== false,
      };
      if (mode === "write" || outlineOnly) {
        payload.writeGenre = state.aiWriteGenre || "auto";
        payload.writeLength = state.aiWriteLength || "auto";
        payload.outlineOnly = outlineOnly;
        payload.useCurrentAsRef = Boolean(state.aiWriteUseRef) && !blankDoc;
      }
      const res = await api("POST", "/api/article/edit", payload, { signal: activeAiAbort.signal });

      const metaFields = {
        source: res.source || "",
        harness: res.harness || "",
        harnessName: res.harnessName || "",
        model: res.model || "",
        elapsedMs: Number(res.elapsedMs || 0),
        warmSession: Boolean(res.warmSession),
        loadedRules: Array.isArray(res.loadedRules) ? res.loadedRules : [],
        usedContext: Array.isArray(res.usedContext) ? res.usedContext : [],
        researchSteps: Array.isArray(res.researchSteps) ? res.researchSteps : [],
        downloadedFiles: Array.isArray(res.downloadedFiles) ? res.downloadedFiles : [],
        usage: res.usage || null,
      };
      if (metaFields.downloadedFiles.length > 0 || res.vaultModified) {
        refreshVaultTree();
      }
      if ((metaFields.researchSteps || []).some((s) => s.tool === "mcp_call")) {
        refreshMcpStatusPill();
      }

      if (res.mode === "outline") {
        state.aiChat.push({
          id: `a_${Date.now()}`,
          role: "assistant",
          kind: "outline",
          reply: res.reply || "",
          suggestedTitle: res.suggestedTitle || "",
          usedSkills: res.usedSkills || [],
          ...metaFields,
        });
        toast("文章大纲已生成，可继续微调或一键生成全文");
      } else if (res.mode === "write") {
        const draftTitle = res.title || prevTitle || "未命名新文章";
        const suggestedPath = String(res.suggestedPath || "").trim();
        const aiMsg = {
          id: `a_${Date.now()}`,
          role: "assistant",
          kind: "write",
          applied: false,
          discarded: false,
          savedPath: "",
          ...metaFields,
          revision: {
            kind: "write",
            title: draftTitle,
            suggestedPath,
            targetPath: suggestedPath || resolveNewAutoSavePath(draftTitle),
            content: res.content || "",
            resolvedImages: res.resolvedImages || null,
            prevTitle,
            prevContent,
            summary: res.summary || "已完成新文章初稿",
            usedSkills: res.usedSkills || [],
          },
        };
        state.aiChat.push(aiMsg);
        openInlineDiffReview(aiMsg);
        toast(blankDoc ? "新文章已写好，可在纸面预览并一键写入当前页" : "新文章已写好，可预览并一键「存为新文章」");
      } else if (res.mode === "advise") {
        state.aiChat.push({
          id: `a_${Date.now()}`,
          role: "assistant",
          kind: "advise",
          selection: res.selection || selText || "",
          reply: res.reply || "",
          usedSkills: res.usedSkills || [],
          ...metaFields,
        });
        toast("AI 回复已生成");
      } else if (res.mode === "selection") {
        const replacement = res.replacement ?? selText;
        const nextContent = replaceSelectionInContent(prevContent, selObj, replacement);
        const aiMsg = {
          id: `a_${Date.now()}`,
          role: "assistant",
          kind: "selection",
          applied: false,
          discarded: false,
          ...metaFields,
          revision: {
            kind: "selection",
            title: prevTitle,
            content: nextContent,
            prevTitle,
            prevContent,
            selection: selText,
            replacement,
            summary: res.summary || "已完成局部片段改写",
            usedSkills: res.usedSkills || [],
          },
        };
        state.aiChat.push(aiMsg);
        pinnedSelection = null;
        openInlineDiffReview(aiMsg);
        toast("局部改写已就绪，已在纸面高亮差异");
      } else {
        const aiMsg = {
          id: `a_${Date.now()}`,
          role: "assistant",
          kind: "edit",
          applied: false,
          discarded: false,
          ...metaFields,
          revision: {
            kind: "edit",
            title: res.title ?? prevTitle,
            content: res.content ?? prevContent,
            prevTitle,
            prevContent,
            summary: res.summary || "已完成文章修改",
            usedSkills: res.usedSkills || [],
          },
        };
        state.aiChat.push(aiMsg);
        openInlineDiffReview(aiMsg);
        toast("AI 改稿完成，已在纸面高亮差异供逐段审阅");
      }
      if (state.aiChat.length > 60) state.aiChat = state.aiChat.slice(-60);
      session.persist();
      saveActiveAiChatSession({ immediate: true });
    } catch (e) {
      if (e?.name === "AbortError" || /abort/i.test(String(e?.message || ""))) {
        state.aiChat.push({
          id: `abort_${Date.now()}`,
          role: "assistant",
          kind: "advise",
          reply: "⏹ 已手动停止本次执行。",
          researchSteps: liveAiSteps.filter((s) => s.phase === "tool_done"),
        });
        saveActiveAiChatSession({ immediate: true });
        pulseAnchor(null, "muted");
      } else {
        state.aiChat.push({
          id: `err_${Date.now()}`,
          role: "assistant",
          kind: "advise",
          reply: `⚠️ 请求失败：${e.message || "AI 改稿失败"}`,
        });
        saveActiveAiChatSession({ immediate: true });
        toast(e.message || "AI 处理失败");
      }
    } finally {
      aiEditing = false;
      activeAiAbort = null;
      activeAiTraceId = "";
      liveAiSteps = [];
      liveAiStreamText = "";
      pendingAiApproval = null;
      if (liveAiStreamRaf) { cancelAnimationFrame(liveAiStreamRaf); liveAiStreamRaf = 0; }
      if (aiEditTimer) { clearInterval(aiEditTimer); aiEditTimer = null; }
      if (aiDrawer.isConnected) {
        renderStageMode();
        renderCopilotPanel();
      }
    }
  }

  // 4. Fixed Bottom Bar
  const modelSel = buildGroupedModelSelect(modRes, state.modelRef);
  state.modelRef = modelSel.value;
  modelSel.addEventListener("change", () => {
    state.modelRef = modelSel.value;
    try { localStorage.setItem(ARTICLE_IMAGE_MODEL_KEY, modelSel.value || ""); } catch {}
    session.persist();
  });

  const charCounter = el("span", { style: { fontSize: "12px", color: "var(--ink-muted)", whiteSpace: "nowrap" } });
  const styleBadgeImg = el("img", { class: "ic-wechat-style-thumb", alt: "" });
  const styleBadgeId = el("span", { class: "ic-wechat-style-id" });
  const styleBadgeName = el("span", { class: "ic-wechat-style-name" });
  const styleBadgeBtn = el("button", {
    type: "button",
    class: "ic-wechat-style-badge",
    title: "点击选择手绘画风，或留空按文章内容自动推荐",
    onClick: () => openResourceDialog("画风", styles, state.style, (id) => {
      state.style = id || "";
      state.styleAuto = !id;
      syncBottomBar();
      renderRecommendedStyles();
      session.persist();
      persistArticleMeta();
    }, { empty: "✨ 自动推荐（按文章内容匹配）", kind: "style" }),
  },
    styleBadgeImg,
    el("div", { class: "ic-wechat-style-meta" }, styleBadgeId, styleBadgeName),
    el("span", { class: "muted", style: { fontSize: "10.5px" } }, "更换 ▾")
  );

  const coverRatioMiniIn = el("input", { class: "input", value: state.coverRatio, title: "封面比例", "aria-label": "封面比例" });
  coverRatioMiniIn.addEventListener("input", () => {
    if (validRatio(coverRatioMiniIn.value.trim())) { state.coverRatio = coverRatioMiniIn.value.trim(); session.persist(); }
  });
  const inlineRatioMiniIn = el("input", { class: "input", value: state.inlineRatio, title: "插图比例", "aria-label": "章节插图比例" });
  inlineRatioMiniIn.addEventListener("input", () => {
    if (validRatio(inlineRatioMiniIn.value.trim())) { state.inlineRatio = inlineRatioMiniIn.value.trim(); session.persist(); }
  });

  const moreParamsBtn = el("button", { type: "button", class: "btn btn-sm", onClick: openMoreSettingsModal }, "⚙ 配图参数");

  let planMenuOpen = false;
  const closePlanMenu = () => {
    planMenuOpen = false;
    planMenu.classList.add("hidden");
    planBtn.setAttribute("aria-expanded", "false");
  };
  const planBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    "aria-haspopup": "menu",
    "aria-expanded": "false",
    title: "选择 AI 配图规划范围（封面+插图 / 仅封面 / 仅插图）",
    onClick: (e) => {
      e.stopPropagation();
      if (planning) return;
      planMenuOpen = !planMenuOpen;
      planMenu.classList.toggle("hidden", !planMenuOpen);
      planBtn.setAttribute("aria-expanded", String(planMenuOpen));
    },
  }, "✨ AI 规划配图 ▾");
  const makePlanOption = (scope, label, desc) => el("button", {
    type: "button",
    class: "ic-wechat-plan-opt",
    role: "menuitem",
    onClick: (e) => {
      e.stopPropagation();
      closePlanMenu();
      planArticle(scope);
    },
  },
    el("span", { class: "ic-wechat-plan-opt-title" }, label),
    el("span", { class: "ic-wechat-plan-opt-desc" }, desc)
  );
  const planMenu = el("div", { class: "ic-wechat-plan-menu hidden", role: "menu", "aria-label": "AI 配图规划范围" },
    makePlanOption("both", "封面 + 插图", "规划 1 张文章封面 + 正文章节插图"),
    makePlanOption("cover", "仅配封面", "只规划 1 张带中文标题的文章封面"),
    makePlanOption("inline", "仅配插图", "只规划正文插图，不动当前封面")
  );
  const planWrap = el("div", { class: "ic-wechat-plan-wrap" }, planBtn, planMenu);
  const onPlanDocClick = (e) => {
    if (!root.isConnected) {
      document.removeEventListener("click", onPlanDocClick);
      return;
    }
    if (planMenuOpen && !planWrap.contains(e.target)) closePlanMenu();
  };
  document.addEventListener("click", onPlanDocClick);
  const batchBtn = el("button", { type: "button", class: "btn btn-sm", onClick: () => runGenerate(false, false) }, "生成配图");
  const publishBtn = el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: openArticlePublishModal }, "🚀 发布");
  const exportBtn = el("button", { type: "button", class: "btn btn-sm", onClick: openExportModal }, "导出");

  const bottombar = el("footer", { class: "ic-wechat-bottombar" },
    el("div", { class: "ic-wechat-bottombar-left" },
      modelSel,
      charCounter,
      styleBadgeBtn,
      el("label", { class: "ic-wechat-ratio-mini" }, el("span", null, "封面"), coverRatioMiniIn),
      el("label", { class: "ic-wechat-ratio-mini" }, el("span", null, "插图"), inlineRatioMiniIn),
      moreParamsBtn
    ),
    el("div", { class: "ic-wechat-bottombar-right" },
      planWrap,
      batchBtn,
      publishBtn,
      exportBtn
    )
  );

  articleEditorRoot = el("div", { class: "ic-wechat-editor-root" },
    topbar,
    el("div", { class: "ic-wechat-body" }, sidebar, sidebarResizer, centerCol, copilotBackdrop, drawerResizer, aiDrawer),
    bottombar
  );
  root.appendChild(articleEditorRoot);

  // Intercept right-click cleanly on paperSheet & empty scrollArea outside flowBox when in live edit mode
  // so browser default context menu never flashes on empty margins/padding (#502).
  scrollArea.addEventListener("contextmenu", (ev) => {
    if (!state.editorActive || (state.viewMode !== "live" && state.viewMode)) return;
    if (ev.defaultPrevented) return;
    if (ev.target?.closest?.("input, textarea, select, button, a, .ic-hmark-paste-bar, .ic-paper-links-bar, .ic-ctx-menu")) return;
    ev.preventDefault();
    ev.stopPropagation();
    liveEditor.openContextMenuAt?.(ev);
  });

  const onArticleGlobalKeydown = (e) => {
    if (!root.isConnected) {
      document.removeEventListener("keydown", onArticleGlobalKeydown);
      return;
    }
    if (e.isComposing || e.keyCode === 229) return;
    if (articleEditorRoot?.classList.contains("hidden")) return;
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "l" && state.editorActive) {
      e.preventDefault();
      toggleAiDrawer();
    } else if ((e.ctrlKey || e.metaKey) && e.key === "\\") {
      e.preventDefault();
      state.sidebarCollapsed = !state.sidebarCollapsed;
      renderStageMode();
      session.persist();
    } else if (e.key === "Escape" && planMenuOpen) {
      closePlanMenu();
    } else if (e.key === "Escape" && state.viewMode === "graph" && state.graphFullscreen) {
      state.graphFullscreen = false;
      renderStageMode();
      session.persist();
    } else if (e.altKey && e.key === "ArrowLeft" && state.editorActive) {
      e.preventDefault();
      navigateHistory(-1);
    } else if (e.altKey && e.key === "ArrowRight" && state.editorActive) {
      e.preventDefault();
      navigateHistory(1);
    }
  };
  document.addEventListener("keydown", onArticleGlobalKeydown);

  registerSaveShortcut({
    id: "article-editor",
    element: articleEditorRoot,
    priority: 10,
    when: () => state.editorActive && !document.querySelector("dialog[open]"),
    onSave: () => saveDraft(),
  });

  // Paragraph helpers
  function paragraphBlocks() {
    return (state.content || "").split(/\r?\n/).map((line, lineIdx) => ({ lineIdx, text: line, trimmed: line.trim() })).filter((b) => b.trimmed);
  }

  function syncTopbarBreadcrumb() {
    const saveBtnLabel = (baseLabel) => {
      if (autoSaveStatus === "saving") return "⏳ 自动保存中…";
      if (autoSaveStatus === "error" && state.dirty) return "⚠️ 保存重试 ●";
      if (autoSaveStatus === "saved" && !state.dirty) return "✓ 已自动保存";
      return state.dirty ? `${baseLabel} ●` : baseLabel;
    };
    if (state.viewMode === "asset" && state.activeAsset) {
      activeBreadcrumb.textContent = `${state.activeAsset}（只读）`;
      activeBreadcrumb.title = `${vault.dir}/${state.activeAsset}`;
      saveBtn.classList.add("hidden");
    } else if (state.activeFile) {
      activeBreadcrumb.textContent = state.activeFile + (state.dirty ? " ●" : "");
      activeBreadcrumb.title = `${vault.dir}/${state.activeFile}`;
      saveBtn.textContent = saveBtnLabel("💾 保存 MD");
      saveBtn.classList.remove("hidden");
    } else if (state.docId) {
      activeBreadcrumb.textContent = (state.title || "本地草稿") + (state.dirty ? " ●" : "");
      activeBreadcrumb.title = "本地草稿";
      saveBtn.textContent = saveBtnLabel("💾 保存草稿");
      saveBtn.classList.remove("hidden");
    } else {
      activeBreadcrumb.textContent = state.dirty ? "未保存文稿 ●" : "";
      activeBreadcrumb.title = "";
      saveBtn.textContent = saveBtnLabel("💾 存为 MD");
      saveBtn.classList.remove("hidden");
    }
    renderOpenTabsBar();
  }

  let vaultPopoverEl = null;
  let vaultPopoverCleanup = null;
  let treeCtxMenuEl = null;
  let treeCtxMenuCleanup = null;
  let treeCtxTargetEl = null;

  function parentDirOf(relPath) {
    const clean = String(relPath || "").replace(/\\/g, "/").replace(/^\/+|\/+$/g, "");
    const idx = clean.lastIndexOf("/");
    return idx > 0 ? clean.slice(0, idx) : "";
  }

  function closeTreeContextMenu() {
    if (treeCtxMenuCleanup) {
      treeCtxMenuCleanup();
      treeCtxMenuCleanup = null;
    }
    if (treeCtxMenuEl) {
      treeCtxMenuEl.remove();
      treeCtxMenuEl = null;
    }
    if (treeCtxTargetEl) {
      treeCtxTargetEl.classList.remove("is-ctx-target");
      treeCtxTargetEl = null;
    }
  }

  function closeVaultPopover() {
    if (vaultPopoverCleanup) {
      vaultPopoverCleanup();
      vaultPopoverCleanup = null;
    }
    if (vaultPopoverEl) {
      vaultPopoverEl.remove();
      vaultPopoverEl = null;
    }
    vaultSwitcherBtn.setAttribute("aria-expanded", "false");
    vaultSwitcherBtn.classList.remove("is-open");
  }

  function applyVaultPayload(res, { resetEditor = false } = {}) {
    closeTreeContextMenu();
    closeArticleContextMenu();
    closeSelectionBubble();
    vault = res || vault;
    if (!Array.isArray(vault.vaults)) vault.vaults = [];
    loadExpandedForVault(vault.dir, vault.tree);
    if (resetEditor) {
      state.activeFile = "";
      state.activeAsset = "";
      state.selectedDir = "";
      state.treeFocus = "";
      state.docId = "";
      state.editorActive = false;
      state.dirty = false;
      state.openTabs = [];
      state.graphFullscreen = false;
      if (Array.isArray(state.aiChat) && state.aiChat.length > 0) {
        saveActiveAiChatSession({ immediate: true });
      }
      state.aiChat = [];
      state.aiChatSessionId = "";
      state.aiContextPaths = [];
      activeDiffReview = null;
      pinnedSelection = null;
      lastAiUndo = null;
      activeAssetPreview = null;
      assetMountedPath = "";
      clear(assetStageBox);
      liveEditor.resetEditing();
    }
    renderAll();
    refreshWorkspaceRules();
    session.persist();
  }

  async function guardDirtyBeforeSwitch(proceed) {
    if (!state.editorActive || !state.dirty) {
      proceed();
      return;
    }
    const saved = await flushAutoSave();
    if (saved) {
      proceed();
      return;
    }
    showModal("自动保存失败，仍有未保存修改", el("p", null, "当前文档自动保存未成功，是否重试保存或放弃修改后切换？"), [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
      el("button", {
        type: "button",
        class: "btn",
        onClick: () => {
          closeModal();
          proceed();
        },
      }, "放弃修改并切换"),
      el("button", {
        type: "button",
        class: "btn btn-primary",
        onClick: async () => {
          const ok = await saveDraft();
          if (!ok) return;
          closeModal();
          proceed();
        },
      }, "重试保存并切换"),
    ]);
  }

  async function refreshVaultTree() {
    try {
      const res = await api("GET", vaultTreeUrl());
      vault = res || vault;
      if (!Array.isArray(vault.vaults)) vault.vaults = [];
      renderSidebar();
      if (!state.editorActive) renderWelcome();
      linksCtrl.refresh(state.activeFile || "");
      refreshWorkspaceRules();
    } catch (e) {
      toast(e.message || "刷新目录失败");
    }
  }

  async function switchVaultDir(dir) {
    if (!dir) return;
    const same = String(vault.dir || "").toLowerCase() === String(dir).toLowerCase();
    if (same) {
      closeVaultPopover();
      return;
    }
    guardDirtyBeforeSwitch(async () => {
      try {
        const res = await api("POST", "/api/article/vault/root", { dir, includeHidden: showHiddenFiles });
        treeQuery = "";
        vaultFilterIn.value = "";
        applyVaultPayload(res, { resetEditor: true });
        pulseAnchor();
      } catch (e) {
        toast(e.message || "切换目录失败");
      }
    });
  }

  async function addVaultDir(dir, activate = true) {
    const res = await api("POST", "/api/article/vault/vaults", { dir, activate });
    if (activate) {
      treeQuery = "";
      vaultFilterIn.value = "";
    }
    applyVaultPayload(res, { resetEditor: activate });
    if (showHiddenFiles) await refreshVaultTree();
    pulseAnchor();
  }

  async function removeVaultDir(v, { skipConfirm = false } = {}) {
    if (!v?.dir) return;
    const list = Array.isArray(vault.vaults) ? vault.vaults : [];
    if (list.length <= 1 && v.isDefault) {
      toast("默认文章目录不可移出，可先添加其他目录");
      return;
    }
    const doRemove = async () => {
      try {
        const wasActive = Boolean(v.active);
        const res = await api("DELETE", `/api/article/vault/vaults?dir=${encodeURIComponent(v.dir)}`);
        if (wasActive) {
          treeQuery = "";
          vaultFilterIn.value = "";
        }
        applyVaultPayload(res, { resetEditor: wasActive });
        pulseAnchor(null, "muted");
      } catch (e) {
        toast(e.message || "移出目录失败");
      }
    };
    if (skipConfirm) {
      await doRemove();
      return;
    }
    showModal("从目录列表移出", el("div", { class: "col", style: { gap: "6px" } },
      el("p", { style: { margin: 0 } }, `确定将「${v.name}」从左侧目录列表中移出吗？`),
      el("p", { class: "muted mono", style: { margin: 0, fontSize: "12px", wordBreak: "break-all" } }, v.dir),
      el("p", { class: "muted", style: { margin: 0, fontSize: "12.5px" } }, "仅从手绘风目录列表中移除，不会删除磁盘上的任何文件夹或 Markdown 文件。")
    ), [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
      el("button", {
        type: "button",
        class: "btn btn-danger",
        onClick: async () => {
          closeModal();
          await doRemove();
        },
      }, "移出列表"),
    ]);
  }

  function openManualAddVaultModal() {
    const dirIn = el("input", {
      class: "input mono",
      placeholder: "例如：D:\\ObsidianVault\\知识库 或 /Users/me/Notes",
    });
    showModal("添加本地 Markdown 目录", el("div", { class: "col", style: { gap: "8px" } },
      el("p", { class: "muted", style: { margin: 0, fontSize: "12.5px" } }, "可添加多个 Obsidian 仓库或任意本地 Markdown 文件夹，随时在左侧底部一键切换："),
      dirIn
    ), [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
      el("button", {
        type: "button",
        class: "btn btn-primary",
        onClick: async () => {
          if (!dirIn.value.trim()) return toast("请输入目录路径");
          try {
            await addVaultDir(dirIn.value.trim(), true);
            closeModal();
          } catch (e) { toast(e.message); }
        },
      }, "添加并切换"),
    ]);
    dirIn.focus();
  }

  async function openAddVaultDialog() {
    try {
      const picked = await api("POST", "/api/host/pick-directory", {});
      if (picked && typeof picked.path === "string") {
        if (!picked.path.trim()) return; // user cancelled native dialog
        await addVaultDir(picked.path.trim(), true);
        return;
      }
    } catch {
      // Fall back to manual directory path modal (e.g. browser/web mode).
    }
    openManualAddVaultModal();
  }

  function parentHint(fullPath) {
    const norm = String(fullPath || "").replace(/[\\/]+$/, "");
    const parts = norm.split(/[\\/]/).filter(Boolean);
    if (parts.length <= 1) return "";
    return parts.slice(Math.max(0, parts.length - 3), parts.length - 1).join("/");
  }

  function openManageVaultsModal() {
    const listWrap = el("div", { class: "ic-vault-mgr-list" });
    const renderMgrList = () => {
      clear(listWrap);
      const list = Array.isArray(vault.vaults) ? vault.vaults : [];
      if (!list.length) {
        listWrap.appendChild(el("p", { class: "muted", style: { margin: "8px 0", textAlign: "center" } }, "暂无已添加目录"));
        return;
      }
      list.forEach((v) => {
        const canRemove = list.length > 1 || !v.isDefault;
        listWrap.appendChild(el("div", { class: "ic-vault-mgr-item" + (v.active ? " is-active" : "") },
          el("div", { class: "ic-vault-mgr-meta" },
            el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
              el("strong", { style: { fontSize: "13px" } }, v.name || v.dir),
              v.active ? el("span", { class: "badge badge-accent" }, "当前使用") : null,
              v.isDefault ? el("span", { class: "badge" }, "默认目录") : null,
              !v.exists ? el("span", { class: "badge badge-warn" }, "路径不存在") : null
            ),
            el("div", { class: "ic-vault-mgr-path mono", title: v.dir }, v.dir)
          ),
          el("div", { class: "row", style: { gap: "6px", flexShrink: 0 } },
            !v.active && v.exists
              ? el("button", {
                  type: "button",
                  class: "btn btn-sm",
                  onClick: () => {
                    closeModal();
                    switchVaultDir(v.dir);
                  },
                }, "切换")
              : null,
            el("button", {
              type: "button",
              class: "btn btn-sm btn-danger",
              disabled: !canRemove,
              title: canRemove ? "仅从列表移出，不删除本地文件" : "默认目录不可移出，可先添加其他目录",
              onClick: async () => {
                await removeVaultDir(v, { skipConfirm: true });
                renderMgrList();
              },
            }, "移出")
          )
        ));
      });
    };
    renderMgrList();

    showModal("管理本地 Markdown 目录", el("div", { class: "col", style: { gap: "10px" } },
      el("p", { class: "muted", style: { margin: 0, fontSize: "12.5px" } }, "可添加多个 Obsidian 仓库或本地文章目录；移出目录仅从软件列表中移除，绝不会删除本地文件。"),
      listWrap
    ), [
      el("button", {
        type: "button",
        class: "btn",
        onClick: () => {
          closeModal();
          openManualAddVaultModal();
        },
      }, "手动输入路径"),
      el("button", {
        type: "button",
        class: "btn btn-primary",
        onClick: async () => {
          closeModal();
          await openAddVaultDialog();
        },
      }, "＋ 添加本地目录"),
      el("button", { type: "button", class: "btn", onClick: closeModal }, "关闭"),
    ]);
  }

  function openVaultPopover() {
    closeTreeContextMenu();
    closeVaultPopover();
    const list = Array.isArray(vault.vaults) ? vault.vaults : [];
    const nameCounts = new Map();
    list.forEach((v) => {
      const k = String(v.name || "").toLowerCase();
      nameCounts.set(k, (nameCounts.get(k) || 0) + 1);
    });

    let popQuery = "";
    const popList = el("div", { class: "ic-vault-pop-list", role: "menu" });
    const renderPopItems = () => {
      clear(popList);
      const filtered = popQuery
        ? list.filter((v) => `${v.name} ${v.dir}`.toLowerCase().includes(popQuery))
        : list;
      if (!filtered.length) {
        popList.appendChild(el("div", { class: "ic-vault-pop-empty muted" }, "没有匹配的目录"));
        return;
      }
      filtered.forEach((v) => {
        const dupName = (nameCounts.get(String(v.name || "").toLowerCase()) || 0) > 1;
        const canRemove = list.length > 1 || !v.isDefault;
        const mainBtn = el("button", {
          type: "button",
          class: "ic-vault-pop-item" + (v.active ? " is-active" : ""),
          role: "menuitemradio",
          "aria-checked": String(Boolean(v.active)),
          title: v.dir,
          disabled: !v.exists && !v.active,
          onClick: () => {
            closeVaultPopover();
            switchVaultDir(v.dir);
          },
        },
          el("span", { class: "ic-vault-pop-label" },
            el("span", { class: "ic-vault-pop-name" }, v.name || v.dir),
            dupName ? el("span", { class: "ic-vault-pop-sub mono" }, parentHint(v.dir)) : null,
            !v.exists ? el("span", { class: "ic-vault-pop-missing" }, "失效") : null
          ),
          v.active ? el("span", { class: "ic-vault-pop-check", "aria-hidden": "true" }, "✓") : null
        );
        const delBtn = canRemove
          ? el("button", {
              type: "button",
              class: "ic-vault-pop-del",
              title: `从列表移出「${v.name}」（不删除本地文件）`,
              "aria-label": `移出目录 ${v.name}`,
              onClick: (e) => {
                e.stopPropagation();
                closeVaultPopover();
                removeVaultDir(v);
              },
            }, "×")
          : null;
        popList.appendChild(el("div", { class: "ic-vault-pop-row" + (v.active ? " is-active" : "") }, mainBtn, delBtn));
      });
    };

    const popSearch = list.length >= 6
      ? el("input", {
          type: "search",
          class: "input ic-vault-pop-search",
          placeholder: "快速筛选目录…",
          "aria-label": "筛选本地目录",
        })
      : null;
    if (popSearch) {
      popSearch.addEventListener("input", () => {
        popQuery = popSearch.value.trim().toLowerCase();
        renderPopItems();
      });
    }

    renderPopItems();

    const pop = el("div", { class: "ic-vault-popover", role: "dialog", "aria-label": "切换本地目录" },
      popSearch ? el("div", { class: "ic-vault-pop-search-wrap" }, popSearch) : null,
      popList,
      el("div", { class: "ic-vault-pop-foot" },
        el("button", {
          type: "button",
          class: "ic-vault-pop-action",
          onClick: () => {
            closeVaultPopover();
            openAddVaultDialog();
          },
        },
          el("span", { "aria-hidden": "true" }, "＋"),
          el("span", null, "添加本地目录…")
        ),
        el("button", {
          type: "button",
          class: "ic-vault-pop-action",
          onClick: () => {
            closeVaultPopover();
            openManageVaultsModal();
          },
        },
          el("span", { "aria-hidden": "true" }, "⚙"),
          el("span", null, `管理目录 (${list.length})…`)
        )
      )
    );

    const rect = vaultSwitcherBtn.getBoundingClientRect();
    const popWidth = Math.min(310, Math.max(252, Math.round(rect.width + 64)));
    const left = Math.max(8, Math.min(rect.left, window.innerWidth - popWidth - 8));
    const bottom = Math.max(12, window.innerHeight - rect.top + 6);
    pop.style.left = `${left}px`;
    pop.style.bottom = `${bottom}px`;
    pop.style.width = `${popWidth}px`;

    document.body.appendChild(pop);
    vaultPopoverEl = pop;
    vaultSwitcherBtn.setAttribute("aria-expanded", "true");
    vaultSwitcherBtn.classList.add("is-open");
    if (popSearch) popSearch.focus();

    const onDocDown = (e) => {
      if (!pop.contains(e.target) && !vaultSwitcherBtn.contains(e.target)) {
        closeVaultPopover();
      }
    };
    const onKeyDown = (e) => {
      if (e.isComposing || e.keyCode === 229) return;
      if (e.key === "Escape") closeVaultPopover();
    };
    const onResize = () => closeVaultPopover();
    document.addEventListener("pointerdown", onDocDown, true);
    document.addEventListener("keydown", onKeyDown, true);
    window.addEventListener("resize", onResize);
    vaultPopoverCleanup = () => {
      document.removeEventListener("pointerdown", onDocDown, true);
      document.removeEventListener("keydown", onKeyDown, true);
      window.removeEventListener("resize", onResize);
    };
  }

  function toggleVaultPopover() {
    if (vaultPopoverEl) closeVaultPopover();
    else openVaultPopover();
  }

  function buildTargetDirBanner(initialDir, onChange) {
    let dir = String(initialDir || "").replace(/\\/g, "/").replace(/^\/+|\/+$/g, "");
    const banner = el("div", { class: "ic-vault-modal-target" });
    const render = () => {
      clear(banner);
      banner.appendChild(el("span", { class: "ic-vault-modal-target-label" }, "位置"));
      banner.appendChild(el("span", { class: "ic-vault-modal-target-path mono", title: dir || vault.dir || "" },
        dir ? `${dir}/` : `${vault.name || "根目录"}（根目录）`
      ));
      if (dir) {
        banner.appendChild(el("button", {
          type: "button",
          class: "ic-vault-modal-target-reset",
          onClick: () => {
            dir = "";
            onChange("");
            render();
          },
        }, "切到根目录"));
      }
    };
    render();
    return { el: banner, getDir: () => dir };
  }

  function openNewMarkdownModal(targetDir) {
    const initialDir = typeof targetDir === "string" ? targetDir : (state.selectedDir || "");
    let currentDir = String(initialDir || "").replace(/\\/g, "/").replace(/^\/+|\/+$/g, "");
    const targetBanner = buildTargetDirBanner(currentDir, (next) => { currentDir = next; });
    const pathIn = el("input", {
      class: "input",
      placeholder: currentDir ? "例如：春日手账 或 子目录/咖啡笔记" : "例如：春日手账.md 或 2026/咖啡笔记.md",
    });

    const submit = async () => {
      const raw = pathIn.value.trim().replace(/\\/g, "/").replace(/^\/+/, "");
      if (!raw) return toast("请输入文件名");
      const fullRel = currentDir ? `${currentDir}/${raw}` : raw;
      const baseName = raw.split("/").pop().replace(/\.(md|markdown)$/i, "") || "未命名文章";
      try {
        if (state.dirty && !(await flushAutoSave())) return;
        const created = await api("PUT", "/api/article/vault/file", {
          path: fullRel,
          title: baseName,
          content: `# ${baseName}\n\n`,
        });
        closeModal();
        const parts = String(created.path || "").split("/");
        for (let i = 1; i < parts.length; i++) {
          expandedDirs.add(parts.slice(0, i).join("/"));
        }
        persistExpanded();
        state.selectedDir = parentDirOf(created.path);
        await refreshVaultTree();
        await openVaultFile(created.path);
        pulseAnchor();
      } catch (e) { toast(e.message); }
    };

    pathIn.addEventListener("keydown", (e) => {
      if (e.isComposing || e.keyCode === 229) return;
      if (e.key === "Enter") {
        e.preventDefault();
        submit();
      }
    });

    showModal("新建本地 Markdown 文章", el("div", { class: "col", style: { gap: "10px" } },
      targetBanner.el,
      pathIn,
      el("p", { class: "muted", style: { margin: 0, fontSize: "12px" } }, "自动补全 .md 后缀，也支持用 / 一次创建多级子目录。")
    ), [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
      el("button", { type: "button", class: "btn btn-primary", onClick: submit }, "创建并编辑"),
    ]);
    pathIn.focus();
  }

  function openNewFolderModal(targetDir) {
    const initialDir = typeof targetDir === "string" ? targetDir : (state.selectedDir || "");
    let currentDir = String(initialDir || "").replace(/\\/g, "/").replace(/^\/+|\/+$/g, "");
    const targetBanner = buildTargetDirBanner(currentDir, (next) => { currentDir = next; });
    const nameIn = el("input", {
      class: "input",
      placeholder: currentDir ? "例如：灵感草稿 或 01-素材" : "例如：2026/随笔 或 公众号合集",
    });

    const submit = async () => {
      const raw = nameIn.value.trim().replace(/\\/g, "/").replace(/^\/+|\/+$/g, "");
      if (!raw) return toast("请输入文件夹名称");
      const fullRel = currentDir ? `${currentDir}/${raw}` : raw;
      try {
        const created = await api("POST", "/api/article/vault/mkdir", { path: fullRel });
        closeModal();
        const parts = String(created.path || "").split("/").filter(Boolean);
        for (let i = 1; i <= parts.length; i++) {
          expandedDirs.add(parts.slice(0, i).join("/"));
        }
        persistExpanded();
        state.selectedDir = created.path || fullRel;
        state.treeFocus = "dir";
        await refreshVaultTree();
        session.persist();
        pulseAnchor();
      } catch (e) { toast(e.message); }
    };

    nameIn.addEventListener("keydown", (e) => {
      if (e.isComposing || e.keyCode === 229) return;
      if (e.key === "Enter") {
        e.preventDefault();
        submit();
      }
    });

    showModal("新建文件夹", el("div", { class: "col", style: { gap: "10px" } },
      targetBanner.el,
      nameIn,
      el("p", { class: "muted", style: { margin: 0, fontSize: "12px" } }, "新建后会自动选中该文件夹，随后新建的 Markdown 文件会直接放入其中。")
    ), [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
      el("button", { type: "button", class: "btn btn-primary", onClick: submit }, "创建文件夹"),
    ]);
    nameIn.focus();
  }

  function rewritePathPrefix(value, oldPrefix, newPrefix) {
    if (!value) return value;
    if (value === oldPrefix) return newPrefix;
    if (value.startsWith(`${oldPrefix}/`)) return `${newPrefix}${value.slice(oldPrefix.length)}`;
    return value;
  }

  function openRenameModal(target) {
    if (!target?.path) return;
    const isMdFile = target.kind === "file";
    const isAssetFile = isVaultAssetKind(target.kind);
    const isAnyFile = isMdFile || isAssetFile;
    const parent = parentDirOf(target.path);
    const currentBase = target.name || target.path.split("/").pop() || "";
    const srcExt = isAssetFile ? getFileExt(currentBase) : "";
    const initialVal = isMdFile ? currentBase.replace(/\.(md|markdown)$/i, "") : currentBase;
    const nameIn = el("input", {
      class: "input",
      value: initialVal,
      placeholder: isMdFile
        ? "输入新文件名（自动保留 .md）"
        : (isAssetFile ? `输入新文件名（不写扩展名则保留 .${srcExt}）` : "输入新文件夹名称"),
    });

    const submit = async () => {
      const raw = nameIn.value.trim().replace(/\\/g, "/").replace(/^\/+|\/+$/g, "");
      if (!raw) return toast(isAnyFile ? "请输入新文件名" : "请输入新文件夹名");
      if (raw.includes("/")) return toast("名称不能包含斜杠 /");
      let finalLeaf = raw;
      if (isMdFile && !/\.(md|markdown)$/i.test(raw)) {
        finalLeaf = `${raw}.md`;
      } else if (isAssetFile && !raw.includes(".") && srcExt) {
        finalLeaf = `${raw}.${srcExt}`;
      }
      const toPath = parent ? `${parent}/${finalLeaf}` : finalLeaf;
      if (toPath === target.path) {
        closeModal();
        return;
      }
      try {
        const res = await api("POST", "/api/article/vault/rename", {
          from: target.path,
          to: toPath,
        });
        closeModal();
        const nextPath = res.to || res.path || toPath;
        if (isAnyFile) {
          if (Array.isArray(state.openTabs)) {
            state.openTabs = state.openTabs.map((p) => (p === target.path ? nextPath : p));
          }
          if (state.activeFile === target.path) {
            state.activeFile = nextPath;
            syncTopbarBreadcrumb();
          }
          if (state.activeAsset === target.path) {
            state.activeAsset = nextPath;
            assetMountedPath = "";
            if (state.viewMode === "asset") await openVaultAsset(nextPath, { fromHistory: true });
          }
        } else {
          const nextExpanded = new Set();
          expandedDirs.forEach((p) => nextExpanded.add(rewritePathPrefix(p, target.path, nextPath)));
          expandedDirs = nextExpanded;
          persistExpanded();
          state.selectedDir = rewritePathPrefix(state.selectedDir, target.path, nextPath);
          if (Array.isArray(state.openTabs)) {
            state.openTabs = state.openTabs.map((p) => rewritePathPrefix(p, target.path, nextPath));
          }
          if (state.activeFile) {
            const rewritten = rewritePathPrefix(state.activeFile, target.path, nextPath);
            if (rewritten !== state.activeFile) {
              state.activeFile = rewritten;
              syncTopbarBreadcrumb();
            }
          }
          if (state.activeAsset) {
            const rewrittenAsset = rewritePathPrefix(state.activeAsset, target.path, nextPath);
            if (rewrittenAsset !== state.activeAsset) {
              state.activeAsset = rewrittenAsset;
              assetMountedPath = "";
              if (state.viewMode === "asset") await openVaultAsset(rewrittenAsset, { fromHistory: true });
            }
          }
        }
        await refreshVaultTree();
        if (res.updatedLinkFiles > 0 && state.activeFile && !state.dirty) {
          await openVaultFile(state.activeFile);
        }
        session.persist();
        if (res.updatedLinkFiles > 0) {
          inkFeedback(`已更新 ${res.updatedLinkFiles} 处双链`, { tone: "seal" });
        } else {
          pulseAnchor();
        }
      } catch (e) { toast(e.message); }
    };

    nameIn.addEventListener("keydown", (e) => {
      if (e.isComposing || e.keyCode === 229) return;
      if (e.key === "Enter") {
        e.preventDefault();
        submit();
      }
    });

    const modalTitle = isMdFile ? "重命名 Markdown 文件" : (isAssetFile ? "重命名素材文件" : "重命名文件夹");
    showModal(modalTitle, el("div", { class: "col", style: { gap: "8px" } },
      el("p", { class: "muted mono", style: { margin: 0, fontSize: "12px", wordBreak: "break-all" } }, `当前路径：${target.path}`),
      nameIn
    ), [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
      el("button", { type: "button", class: "btn btn-primary", onClick: submit }, "确认重命名"),
    ]);
    nameIn.focus();
    if (isAssetFile && initialVal.lastIndexOf(".") > 0) {
      nameIn.setSelectionRange(0, initialVal.lastIndexOf("."));
    } else {
      nameIn.select();
    }
  }

  async function duplicateVaultFile(relPath) {
    if (!relPath) return;
    try {
      const res = await api("POST", "/api/article/vault/duplicate", { path: relPath });
      const parts = String(res.path || "").split("/");
      for (let i = 1; i < parts.length; i++) {
        expandedDirs.add(parts.slice(0, i).join("/"));
      }
      persistExpanded();
      await refreshVaultTree();
      if (res.path) await openVaultFile(res.path);
      pulseAnchor();
    } catch (e) {
      toast(e.message || "创建副本失败");
    }
  }

  async function revealVaultPath(relPath) {
    try {
      await api("POST", "/api/article/vault/reveal", { path: relPath || "" });
      pulseAnchor();
    } catch (e) {
      toast(e.message || "打开系统目录失败");
    }
  }

  async function openVaultExternal(relPath) {
    if (!relPath) return;
    try {
      await api("POST", "/api/article/vault/reveal", { path: relPath, openFile: true });
      pulseAnchor();
    } catch (e) {
      toast(e.message || "系统打开文件失败");
    }
  }

  async function copyVaultRelPath(relPath) {
    const text = relPath || vault.dir || "";
    if (!text) return;
    try {
      if (navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(text);
      } else {
        const ta = el("textarea", { value: text, style: { position: "fixed", opacity: "0" } });
        document.body.appendChild(ta);
        ta.select();
        document.execCommand("copy");
        ta.remove();
      }
      inkFeedback("已复制路径", { icon: "copy" });
    } catch {
      toast("复制路径失败");
    }
  }

  function confirmDeleteFile(node) {
    if (!node?.path) return;
    const isAsset = isVaultAssetKind(node.kind || inferVaultFileKind(node.path));
    showModal(isAsset ? "删除本地文件" : "删除本地 Markdown 文件", el("p", null, `确定删除「${node.path}」吗？该操作会直接从本地目录移除文件。`), [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
      el("button", {
        type: "button",
        class: "btn btn-danger",
        onClick: async () => {
          try {
            await api("DELETE", `/api/article/vault/file?path=${encodeURIComponent(node.path)}`);
            closeModal();
            if (Array.isArray(state.openTabs)) {
              state.openTabs = state.openTabs.filter((p) => p !== node.path);
            }
            if (state.activeAsset === node.path) {
              state.activeAsset = "";
              activeAssetPreview = null;
              assetMountedPath = "";
              if (state.viewMode === "asset") {
                state.viewMode = lastEditorViewMode || "live";
                if (!state.activeFile) state.editorActive = false;
              }
            }
            if (state.activeFile === node.path) {
              state.activeFile = "";
              state.editorActive = Boolean(state.activeAsset && state.viewMode === "asset");
              state.dirty = false;
            }
            await refreshVaultTree();
            renderStageMode();
            session.persist();
            pulseAnchor(null, "muted");
          } catch (err) { toast(err.message); }
        },
      }, "确认删除"),
    ]);
  }

  function confirmDeleteDir(node) {
    if (!node?.path) return;
    showModal("删除文件夹", el("div", { class: "col", style: { gap: "6px" } },
      el("p", { style: { margin: 0 } }, `确定删除文件夹「${node.path}」吗？`),
      el("p", { class: "muted", style: { margin: 0, fontSize: "12.5px" } }, "该操作会直接移除磁盘上的该文件夹及其中的全部子文件和子目录，无法撤销。")
    ), [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
      el("button", {
        type: "button",
        class: "btn btn-danger",
        onClick: async () => {
          try {
            await api("DELETE", `/api/article/vault/dir?path=${encodeURIComponent(node.path)}`);
            closeModal();
            const prefix = `${node.path}/`;
            if (Array.isArray(state.openTabs)) {
              state.openTabs = state.openTabs.filter((p) => p !== node.path && !String(p).startsWith(prefix));
            }
            if (state.activeAsset === node.path || String(state.activeAsset || "").startsWith(prefix)) {
              state.activeAsset = "";
              activeAssetPreview = null;
              assetMountedPath = "";
              if (state.viewMode === "asset") state.viewMode = lastEditorViewMode || "live";
            }
            if (state.activeFile === node.path || String(state.activeFile || "").startsWith(prefix)) {
              state.activeFile = "";
              state.editorActive = false;
              state.dirty = false;
            }
            if (state.selectedDir === node.path || String(state.selectedDir || "").startsWith(prefix)) {
              state.selectedDir = parentDirOf(node.path);
              if (state.treeFocus === "dir") {
                state.treeFocus = state.selectedDir ? "dir" : "";
              }
            }
            Array.from(expandedDirs).forEach((p) => {
              if (p === node.path || p.startsWith(prefix)) expandedDirs.delete(p);
            });
            persistExpanded();
            await refreshVaultTree();
            renderStageMode();
            session.persist();
            pulseAnchor(null, "muted");
          } catch (err) { toast(err.message); }
        },
      }, "确认删除"),
    ]);
  }

  function openTreeContextMenu(ev, target, rowEl = null) {
    ev.preventDefault();
    ev.stopPropagation();
    closeVaultPopover();
    closeTreeContextMenu();
    closeArticleContextMenu();

    const kind = target?.kind || "root";
    const relPath = target?.path || "";
    const allDirs = collectAllDirPaths(vault.tree || []);
    const items = [];

    if (kind === "dir") {
      const isExpanded = expandedDirs.has(relPath);
      const looksLikeNovelDir = Array.isArray(target?.children) && target.children.some((c) => /(?:^|\/)00-目录\.md$/i.test(c?.path || c?.name || ""));
      items.push(
        { label: "在此新建 Markdown", icon: ICONS.newNote, run: () => openNewMarkdownModal(relPath) },
        { label: "新建子文件夹", icon: ICONS.newFolder, run: () => openNewFolderModal(relPath) },
        ...(looksLikeNovelDir ? [
          { label: "🎬 转有声漫制作", icon: ICONS.open, run: () => void openVaultBookInComic(relPath) },
        ] : []),
        { sep: true },
        {
          label: isExpanded ? "折叠文件夹" : "展开文件夹",
          icon: isExpanded ? ICONS.collapse : ICONS.expand,
          run: () => {
            if (expandedDirs.has(relPath)) expandedDirs.delete(relPath);
            else expandedDirs.add(relPath);
            persistExpanded();
            renderSidebar();
          },
        },
        { label: "重命名", icon: ICONS.rename, run: () => openRenameModal(target) },
        { sep: true },
        { label: "在文件管理器中打开", icon: ICONS.reveal, run: () => revealVaultPath(relPath) },
        { label: "复制相对路径", icon: ICONS.copy, run: () => copyVaultRelPath(relPath) },
        { sep: true },
        { label: "删除文件夹", icon: ICONS.trash, danger: true, run: () => confirmDeleteDir(target) }
      );
    } else if (kind === "file") {
      const parent = parentDirOf(relPath);
      const base = (target.name || relPath.split("/").pop() || "").replace(/\.(md|markdown)$/i, "");
      const isBookIndex = /(?:^|\/)00-目录\.md$/i.test(relPath);
      items.push(
        { label: "打开编辑", icon: ICONS.open, run: () => openVaultFile(relPath) },
        { label: "在新标签页打开", icon: ICONS.duplicate, run: () => openVaultFile(relPath, { newTab: true }) },
        ...(isBookIndex && parent ? [
          { label: "🎬 转有声漫制作", icon: ICONS.open, run: () => void openVaultBookInComic(parent) },
        ] : []),
        { label: "🎨 转画布（图文 / 漫画）", icon: ICONS.open, run: () => void openArticleToCanvasModal(relPath) },
        ...(!/(?:^|\/)00-目录\.md$/i.test(relPath) ? [
          {
            label: "↑ 合并到上一章",
            icon: ICONS.open,
            run: async () => {
              if (!window.confirm(`确定将「${base}」合并到上一章末尾并删除当前文件吗？`)) return;
              try {
                const mr = await api("POST", "/api/article/novel/merge-chapter", { chapterPath: relPath });
                inkFeedback("已合并到上一章");
                await refreshVaultTree();
                if (mr?.mergedIntoPath) await openVaultFile(mr.mergedIntoPath);
              } catch (e) {
                toast(e?.message || "合并失败", { type: "error" });
              }
            },
          },
          ...(state.activeFile === relPath ? [{
            label: "✂️ 在光标处拆分为下一章",
            icon: ICONS.open,
            run: async () => {
              if (state.dirty && !(await flushAutoSave())) return;
              const info = typeof liveEditor?.getSelectionInfo === "function" ? liveEditor.getSelectionInfo() : null;
              const { body } = parseFrontmatterQuick(state.content || "");
              const offset = Number(info?.from) || Math.floor(Array.from(body).length / 2);
              const newTitle = window.prompt("请输入拆分出的新章名称（留空自动取首句）：", "");
              if (newTitle === null) return;
              try {
                const sr = await api("POST", "/api/article/novel/split-chapter", { chapterPath: relPath, splitOffset: offset, newTitle });
                inkFeedback("已拆分为新章");
                await refreshVaultTree();
                if (sr?.newChapterPath) await openVaultFile(sr.newChapterPath);
              } catch (e) {
                toast(e?.message || "拆分失败", { type: "error" });
              }
            },
          }] : []),
        ] : []),
        { sep: true },
        {
          label: `复制双链 [[${base}]]`,
          icon: ICONS.copy,
          run: () => {
            navigator.clipboard?.writeText(`[[${base}]]`).catch(() => {});
            inkFeedback("已复制双链", { icon: "copy" });
          },
        },
        {
          label: `复制嵌入 ![[${base}]]`,
          icon: ICONS.copy,
          run: () => {
            navigator.clipboard?.writeText(`![[${base}]]`).catch(() => {});
            inkFeedback("已复制嵌入引用", { icon: "copy" });
          },
        },
        {
          label: "查看局部关系图谱",
          icon: ICONS.open,
          run: () => linksCtrl.openGraphModal("local", relPath),
        },
        {
          label: "查看反向链接",
          icon: ICONS.open,
          run: async () => {
            if (state.activeFile !== relPath) await openVaultFile(relPath);
            state.rightDrawerTab = "links";
            state.aiDrawerOpen = true;
            renderStageMode();
            linksCtrl.refresh(relPath);
            session.persist();
          },
        },
        { sep: true },
        { label: "在同目录新建 Markdown", icon: ICONS.newNote, run: () => openNewMarkdownModal(parent) },
        { label: "重命名（同步更新双链）", icon: ICONS.rename, run: () => openRenameModal(target) },
        { label: "创建副本", icon: ICONS.duplicate, run: () => duplicateVaultFile(relPath) },
        { sep: true },
        { label: "在文件管理器中打开", icon: ICONS.reveal, run: () => revealVaultPath(relPath) },
        { label: "复制相对路径", icon: ICONS.copy, run: () => copyVaultRelPath(relPath) },
        { sep: true },
        { label: "删除文件", icon: ICONS.trash, danger: true, run: () => confirmDeleteFile(target) }
      );
    } else if (isVaultAssetKind(kind)) {
      const leaf = target.name || relPath.split("/").pop() || relPath;
      const mdLink = kind === "image" ? `![${leaf.replace(/\.[^.]+$/, "")}](${relPath})` : `[${leaf}](${relPath})`;
      items.push(
        { label: `打开查看 (${vaultFileKindLabel(kind)})`, icon: ICONS.open, run: () => openVaultAsset(relPath) },
        { sep: true },
        {
          label: `复制嵌入 ![[${leaf}]]`,
          icon: ICONS.copy,
          run: () => {
            navigator.clipboard?.writeText(`![[${leaf}]]`).catch(() => {});
            inkFeedback("已复制图片引用", { icon: "copy" });
          },
        },
        {
          label: kind === "image" ? "复制 Markdown 图片语法" : "复制 Markdown 链接",
          icon: ICONS.copy,
          run: () => {
            navigator.clipboard?.writeText(mdLink).catch(() => {});
            inkFeedback("已复制 Markdown 链接", { icon: "copy" });
          },
        },
        { sep: true },
        { label: "重命名", icon: ICONS.rename, run: () => openRenameModal(target) },
        { label: "用系统程序打开", icon: ICONS.open, run: () => openVaultExternal(relPath) },
        { label: "在文件管理器中打开", icon: ICONS.reveal, run: () => revealVaultPath(relPath) },
        { label: "复制相对路径", icon: ICONS.copy, run: () => copyVaultRelPath(relPath) },
        { sep: true },
        { label: "删除文件", icon: ICONS.trash, danger: true, run: () => confirmDeleteFile(target) }
      );
    } else {
      const anyExpanded = expandedDirs.size > 0;
      items.push(
        { label: "在根目录新建 Markdown", icon: ICONS.newNote, run: () => openNewMarkdownModal("") },
        { label: "在根目录新建文件夹", icon: ICONS.newFolder, run: () => openNewFolderModal("") },
        { sep: true },
        { label: "刷新目录树", icon: ICONS.refresh, run: () => refreshVaultTree() },
        ...(allDirs.length > 0 ? [{
          label: anyExpanded ? "折叠全部文件夹" : "展开全部文件夹",
          icon: anyExpanded ? ICONS.collapse : ICONS.expand,
          run: () => {
            if (expandedDirs.size > 0) expandedDirs.clear();
            else allDirs.forEach((p) => expandedDirs.add(p));
            persistExpanded();
            renderSidebar();
          },
        }] : []),
        { sep: true },
        { label: "在文件管理器中打开", icon: ICONS.reveal, run: () => revealVaultPath("") }
      );
    }

    const headerText = kind === "root" ? `${vault.name || "根目录"}（根目录）` : relPath;
    const menuItems = [
      { header: headerText },
      ...items.map((item) => (item.sep
        ? { sep: true }
        : {
          iconNode: makeIconSvg(item.icon, 14),
          label: item.label,
          danger: Boolean(item.danger),
          onClick: item.run,
        })),
    ];

    if (rowEl) {
      rowEl.classList.add("is-ctx-target");
      treeCtxTargetEl = rowEl;
    }
    openArticleContextMenu(ev, menuItems, {
      onClose: () => {
        if (treeCtxTargetEl) {
          treeCtxTargetEl.classList.remove("is-ctx-target");
          treeCtxTargetEl = null;
        }
      },
    });
  }

  // Request cancellation, staleness guard & debounced post-switch sync for rapid article clicks (#525)
  let fileOpenSeq = 0;
  let fileOpenAbort = null;
  let postOpenSyncTimer = null;
  let postOpenSyncAbort = null;

  function cancelPendingPostOpenSync() {
    if (postOpenSyncTimer) {
      clearTimeout(postOpenSyncTimer);
      postOpenSyncTimer = null;
    }
    if (postOpenSyncAbort) {
      try { postOpenSyncAbort.abort(); } catch {}
      postOpenSyncAbort = null;
    }
  }

  function beginFileOpen() {
    const seq = ++fileOpenSeq;
    if (fileOpenAbort) {
      try { fileOpenAbort.abort(); } catch {}
      fileOpenAbort = null;
    }
    cancelPendingPostOpenSync();
    const ctrl = typeof AbortController === "function" ? new AbortController() : null;
    fileOpenAbort = ctrl;
    return { seq, signal: ctrl ? ctrl.signal : undefined };
  }

  function schedulePostFileOpenSync(activePath, { switchedFile = false, seq = 0 } = {}) {
    cancelPendingPostOpenSync();
    postOpenSyncTimer = setTimeout(() => {
      postOpenSyncTimer = null;
      if (articleDisposed || seq !== fileOpenSeq) return;
      const ctrl = typeof AbortController === "function" ? new AbortController() : null;
      postOpenSyncAbort = ctrl;
      const signal = ctrl ? ctrl.signal : undefined;
      linksCtrl.refresh(activePath || "");
      refreshWorkspaceRules({ signal, expectedPath: activePath || "" });
      if (switchedFile) {
        restoreAiChatForContext({ activeFile: activePath || "", allowGlobalFallback: false, signal });
      }
    }, 160);
  }

  async function openVaultAsset(relPath, openOpts = {}) {
    if (!relPath) return;
    const { seq, signal } = beginFileOpen();
    if (state.dirty && !(await flushAutoSave())) return;
    if (seq !== fileOpenSeq || articleDisposed) return;
    try {
      const res = await api("GET", `/api/article/vault/preview?path=${encodeURIComponent(relPath)}`, undefined, signal ? { signal } : {});
      if (seq !== fileOpenSeq || articleDisposed) return;
      if (!openOpts.fromHistory) pushNavHistory(res.path || relPath);
      closeSelectionBubble();
      closeArticleContextMenu();
      ensureOpenTab(res.path);
      activeAssetPreview = res;
      assetMountedPath = "";
      state.activeAsset = res.path;
      state.selectedDir = parentDirOf(res.path);
      state.treeFocus = "file";
      state.editorActive = true;
      state.viewMode = "asset";
      state.graphFullscreen = false;
      syncSidebarActiveState();
      renderStageMode();
      session.persist();
    } catch (e) {
      if (e?.name === "AbortError" || seq !== fileOpenSeq) return;
      toast(e.message || "打开文件预览失败");
    }
  }

  async function openVaultFile(relPath, openOpts = {}) {
    if (!relPath) return;
    const guessedKind = inferVaultFileKind(relPath);
    if (isVaultAssetKind(guessedKind)) {
      await openVaultAsset(relPath, openOpts);
      return;
    }
    if (state.activeFile === relPath && state.dirty) {
      // Clicking the currently active dirty note in the tree should not discard local edits.
      state.viewMode = lastEditorViewMode || "live";
      state.graphFullscreen = false;
      state.treeFocus = "file";
      renderStageMode();
      syncSidebarActiveState();
      session.persist();
      return;
    }
    const { seq, signal } = beginFileOpen();
    // Auto-save any dirty edits to the current document before switching away (#291).
    if (state.dirty && state.activeFile !== relPath) {
      if (!(await flushAutoSave())) return;
      if (seq !== fileOpenSeq || articleDisposed) return;
    }
    // Flush current file's cover/slot metadata before switching away (#281).
    if (state.activeFile && state.activeFile !== relPath && Array.isArray(state.slots) && state.slots.length > 0) {
      await persistArticleMeta();
      if (seq !== fileOpenSeq || articleDisposed) return;
    }
    try {
      const res = await api("GET", `/api/article/vault/file?path=${encodeURIComponent(relPath)}`, undefined, signal ? { signal } : {});
      if (seq !== fileOpenSeq || articleDisposed) return;
      if (!openOpts.fromHistory) pushNavHistory(res.path || relPath);
      let meta = {};
      try {
        meta = typeof res.meta === "string" ? JSON.parse(res.meta) : (res.meta || {});
      } catch {}
      const switchedFile = state.activeFile !== res.path;
      activeDiffReview = null;
      pinnedSelection = null;
      lastAiUndo = null;
      activeAssetPreview = null;
      assetMountedPath = "";
      closeSelectionBubble();
      closeArticleContextMenu();
      liveEditor.resetEditing();
      if (switchedFile) {
        if (Array.isArray(state.aiChat) && state.aiChat.length > 0) {
          saveActiveAiChatSession({ immediate: true });
        }
        state.aiChat = [];
        state.aiChatSessionId = "";
        state.aiWriteUseRef = false;
      }
      ensureOpenTab(res.path);
      Object.assign(state, {
        docId: "",
        activeFile: res.path,
        activeAsset: "",
        selectedDir: parentDirOf(res.path),
        treeFocus: "file",
        editorActive: true,
        dirty: false,
        title: meta.title || res.title || "",
        content: res.content || "",
        style: meta.style && !meta.styleAuto ? meta.style : "",
        styleAuto: !(meta.style && !meta.styleAuto),
        style2: meta.style2 || "",
        fusion: meta.fusion ?? Boolean(meta.style2),
        layout: meta.layout || "",
        color: meta.color || "",
        tone: meta.tone || "",
        mood: meta.mood || "",
        mode: meta.mode || state.mode || "graphic-text",
        coverRatio: meta.coverRatio || state.coverRatio || "2.35:1",
        inlineRatio: meta.inlineRatio || state.inlineRatio || "4:3",
        includeCover: meta.includeCover !== false,
        recommendedStyles: Array.isArray(meta.recommendedStyles) ? meta.recommendedStyles : [],
        recommendedStyleDetails: Array.isArray(meta.recommendedStyleDetails) ? meta.recommendedStyleDetails : [],
        slots: Array.isArray(meta.slots) ? meta.slots : [],
        viewMode: isNovelBookMarkdown(res.path, res.content || "") ? "novel-book" : (lastEditorViewMode || "live"),
        graphFullscreen: false,
        activeRuns: [],
        activeRun: null,
        slotMap: [],
      });
      if (switchedFile) {
        if (isCurrentArticleBlank()) state.aiMode = "write";
        else if (state.aiMode === "write") state.aiMode = "edit";
      }
      submittingSlotIds.clear();
      planNotice.textContent = "";
      renderAll({ skipSidebarRebuild: true });
      session.persist();
      schedulePostFileOpenSync(state.activeFile || "", { switchedFile, seq });
    } catch (e) {
      if (e?.name === "AbortError" || seq !== fileOpenSeq) return;
      toast(e.message || "打开 Markdown 文件失败");
    }
  }

  async function loadDraft(id) {
    if (!id) return;
    if (!state.activeFile && state.docId === id && state.dirty) {
      return;
    }
    const { seq, signal } = beginFileOpen();
    if (state.dirty && (state.activeFile || state.docId !== id)) {
      if (!(await flushAutoSave())) return;
      if (seq !== fileOpenSeq || articleDisposed) return;
    }
    try {
      const r = await api("GET", `/api/docs/article/${encodeURIComponent(id)}`, undefined, signal ? { signal } : {});
      if (seq !== fileOpenSeq || articleDisposed) return;
      const data = typeof r.doc?.data === "string" ? JSON.parse(r.doc.data) : (r.doc?.data || {});
      Object.assign(state, data, {
        docId: r.doc.id,
        activeFile: "",
        activeAsset: "",
        treeFocus: "file",
        editorActive: true,
        dirty: false,
        viewMode: lastEditorViewMode || "live",
        graphFullscreen: false,
        activeRuns: [],
        activeRun: null,
        slotMap: [],
      });
      submittingSlotIds.clear();
      liveEditor.resetEditing();
      state.fusion = data.fusion ?? Boolean(data.style2);
      state.title = data.title || r.doc.name || "";
      state.style = data.style && !data.styleAuto ? data.style : "";
      state.styleAuto = !(data.style && !data.styleAuto);
      state.recommendedStyles = Array.isArray(data.recommendedStyles) ? data.recommendedStyles : [];
      state.recommendedStyleDetails = Array.isArray(data.recommendedStyleDetails) ? data.recommendedStyleDetails : [];
      state.slots = Array.isArray(data.slots) ? data.slots : [];
      renderAll({ skipSidebarRebuild: true });
      session.persist();
      pulseAnchor();
    } catch (e) {
      if (e?.name === "AbortError" || seq !== fileOpenSeq) return;
      toast(e.message);
    }
  }

  function filterTreeNodes(nodes, q) {
    if (!q) return nodes || [];
    const out = [];
    for (const n of (nodes || [])) {
      if (n.kind === "dir") {
        const sub = filterTreeNodes(n.children || [], q);
        if (sub.length > 0 || n.name.toLowerCase().includes(q)) {
          out.push({ ...n, children: sub.length > 0 ? sub : (n.children || []) });
        }
      } else if (`${n.name} ${n.path}`.toLowerCase().includes(q)) {
        out.push(n);
      }
    }
    return out;
  }

  function makeChevronSvg() {
    const ns = "http://www.w3.org/2000/svg";
    const svg = document.createElementNS(ns, "svg");
    svg.setAttribute("viewBox", "0 0 16 16");
    svg.setAttribute("width", "15");
    svg.setAttribute("height", "15");
    svg.setAttribute("fill", "none");
    svg.setAttribute("stroke", "currentColor");
    svg.setAttribute("stroke-width", "1.65");
    svg.setAttribute("stroke-linecap", "round");
    svg.setAttribute("stroke-linejoin", "round");
    const path = document.createElementNS(ns, "path");
    path.setAttribute("d", "M6 3.75L10.25 8L6 12.25");
    svg.appendChild(path);
    return svg;
  }

  function renderTreeBranch(nodes, depth) {
    const frag = document.createDocumentFragment();
    (nodes || []).forEach((node) => {
      if (node.kind === "dir") {
        const isOpen = Boolean(treeQuery) || expandedDirs.has(node.path);
        const isSelected = state.treeFocus === "dir" && Boolean(state.selectedDir && state.selectedDir === node.path);
        const isDotNode = Boolean(node.hidden) || String(node.name || "").startsWith(".");
        const dirWrap = el("div", {
          class: "ic-vault-dir-wrap" + (isSelected ? " is-selected" : "") + (isDotNode ? " is-hidden-dot" : ""),
          "data-dir-path": node.path,
          draggable: "true",
        });
        dirWrap.addEventListener("dragstart", (ev) => {
          const payload = { kind: "dir", path: node.path, name: node.name };
          draggingVaultRef = payload;
          try {
            ev.dataTransfer?.setData("application/x-handraw-vault-ref", JSON.stringify(payload));
            ev.dataTransfer?.setData("text/plain", `@${node.path}`);
            if (ev.dataTransfer) ev.dataTransfer.effectAllowed = "copy";
          } catch {}
        });
        dirWrap.addEventListener("dragend", () => {
          draggingVaultRef = null;
          composerDragDepth = 0;
          aiPaneComposer.classList.remove("is-drop-target");
          aiDropHint.classList.add("hidden");
        });
        const dirBtn = el("button", {
          type: "button",
          class: "ic-vault-row ic-vault-dir" + (isOpen ? " is-open" : "") + (isSelected ? " is-selected" : ""),
          role: "treeitem",
          "aria-expanded": String(isOpen),
          "aria-selected": String(isSelected),
          style: { paddingLeft: `${6 + depth * 16}px` },
          onClick: () => {
            state.selectedDir = node.path;
            state.treeFocus = "dir";
            if (expandedDirs.has(node.path)) expandedDirs.delete(node.path);
            else expandedDirs.add(node.path);
            persistExpanded();
            renderSidebar();
            session.persist();
          },
        },
          el("span", { class: "ic-vault-chevron", "aria-hidden": "true" }, makeChevronSvg()),
          el("span", { class: "ic-vault-node-name", title: node.path }, node.name)
        );
        const quickAddBtn = el("button", {
          type: "button",
          class: "ic-vault-dir-add",
          title: `在「${node.name}」中新建 Markdown`,
          "aria-label": `在 ${node.name} 中新建 Markdown`,
          onClick: (e) => {
            e.stopPropagation();
            state.selectedDir = node.path;
            state.treeFocus = "dir";
            renderSidebar();
            session.persist();
            openNewMarkdownModal(node.path);
          },
        }, "＋");
        dirWrap.append(dirBtn, quickAddBtn);
        dirWrap.addEventListener("contextmenu", (e) => {
          state.selectedDir = node.path;
          state.treeFocus = "dir";
          session.persist();
          renderSidebar();
          const freshWrap = Array.from(treeBox.querySelectorAll(".ic-vault-dir-wrap")).find(
            (elNode) => elNode.getAttribute("data-dir-path") === node.path
          ) || null;
          openTreeContextMenu(e, { kind: "dir", path: node.path, name: node.name }, freshWrap);
        });
        frag.appendChild(dirWrap);
        if (isOpen && node.children?.length) {
          frag.appendChild(renderTreeBranch(node.children, depth + 1));
        }
        return;
      }

      const nodeKind = node.kind || inferVaultFileKind(node.path);
      const isAsset = isVaultAssetKind(nodeKind);
      const isFileMatch = isAsset
        ? Boolean(state.viewMode === "asset" && state.activeAsset === node.path)
        : Boolean(state.viewMode !== "asset" && state.activeFile && state.activeFile === node.path);
      const isActive = state.treeFocus === "file" && isFileMatch;
      const extLabel = isAsset ? (node.ext || getFileExt(node.name) || "").toUpperCase() : "";
      const displayName = !isAsset
        ? node.name.replace(/\.(md|markdown)$/i, "")
        : (extLabel ? node.name.slice(0, Math.max(1, node.name.length - extLabel.length - 1)) : node.name);
      const isDotFile = Boolean(node.hidden) || String(node.name || "").startsWith(".");
      const row = el("div", {
        class: "ic-vault-file-wrap" + (isActive ? " is-active" : "") + (isAsset ? ` is-asset is-asset-${nodeKind}` : "") + (isDotFile ? " is-hidden-dot" : ""),
        "data-file-path": node.path,
        "data-file-kind": nodeKind,
        draggable: "true",
      },
        el("button", {
          type: "button",
          class: "ic-vault-row ic-vault-file",
          role: "treeitem",
          "aria-selected": String(isActive),
          title: node.path,
          style: { paddingLeft: `${22 + depth * 16}px` },
          onClick: () => {
            if (isAsset) {
              openVaultAsset(node.path);
            } else if (state.activeFile === node.path && state.viewMode === "asset") {
              state.viewMode = lastEditorViewMode || "live";
              state.treeFocus = "file";
              renderFlow();
              renderStageMode();
              renderSidebar();
              session.persist();
            } else {
              openVaultFile(node.path);
            }
          },
        },
          el("span", { class: "ic-vault-file-ico", "aria-hidden": "true" }, vaultFileKindIcon(nodeKind)),
          el("span", { class: "ic-vault-node-name" }, displayName),
          extLabel ? el("span", { class: `ic-vault-ext-badge is-${nodeKind}` }, extLabel) : null
        ),
        el("button", {
          type: "button",
          class: "ic-vault-file-del",
          title: `删除 ${node.name}`,
          "aria-label": `删除文件 ${node.name}`,
          onClick: (e) => {
            e.stopPropagation();
            confirmDeleteFile(node);
          },
        }, "×")
      );
      row.addEventListener("dragstart", (ev) => {
        const payload = { kind: nodeKind, path: node.path, name: displayName || node.name };
        draggingVaultRef = payload;
        try {
          ev.dataTransfer?.setData("application/x-handraw-vault-ref", JSON.stringify(payload));
          ev.dataTransfer?.setData("text/plain", `@${node.path}`);
          if (ev.dataTransfer) ev.dataTransfer.effectAllowed = "copy";
        } catch {}
      });
      row.addEventListener("dragend", () => {
        draggingVaultRef = null;
        composerDragDepth = 0;
        aiPaneComposer.classList.remove("is-drop-target");
        aiDropHint.classList.add("hidden");
      });
      row.addEventListener("contextmenu", (e) => {
        openTreeContextMenu(e, { kind: nodeKind, path: node.path, name: node.name }, row);
      });
      frag.appendChild(row);
    });
    return frag;
  }

  // Fast O(1) in-place highlight update for file selection so rapid clicks never rebuild the entire vault tree DOM (#525)
  function syncSidebarActiveState() {
    if (!treeBox.childElementCount) {
      renderSidebar();
      return;
    }
    const activeTargetLabel = state.selectedDir ? `「${state.selectedDir}」` : "根目录";
    newNoteBtn.title = `在${activeTargetLabel}新建 Markdown 文件`;
    newFolderBtn.title = `在${activeTargetLabel}新建文件夹`;
    if (state.treeFocus !== "dir") {
      selectedDirBar.classList.add("hidden");
      treeBox.querySelectorAll(".ic-vault-dir-wrap.is-selected, .ic-vault-dir.is-selected").forEach((n) => {
        n.classList.remove("is-selected");
        if (n.hasAttribute("aria-selected")) n.setAttribute("aria-selected", "false");
      });
    }
    treeBox.querySelectorAll(".ic-vault-file-wrap.is-active").forEach((row) => {
      row.classList.remove("is-active");
      const btn = row.querySelector(".ic-vault-file");
      if (btn) btn.setAttribute("aria-selected", "false");
    });
    if (state.treeFocus === "file") {
      const targetPath = state.viewMode === "asset" ? state.activeAsset : state.activeFile;
      if (targetPath) {
        const wantAsset = state.viewMode === "asset";
        const rows = treeBox.querySelectorAll(".ic-vault-file-wrap");
        for (const row of rows) {
          if (row.getAttribute("data-file-path") === targetPath) {
            const rowIsAsset = row.classList.contains("is-asset");
            if (rowIsAsset === wantAsset) {
              row.classList.add("is-active");
              const btn = row.querySelector(".ic-vault-file");
              if (btn) btn.setAttribute("aria-selected", "true");
              break;
            }
          }
        }
      }
    }
    if (drafts.length > 0) {
      const draftBtns = legacyDraftsWrap.querySelectorAll(".ic-vault-file");
      draftBtns.forEach((btn, idx) => {
        const d = drafts[idx];
        const active = Boolean(d && state.treeFocus === "file" && !state.activeFile && state.docId === d.id);
        btn.classList.toggle("is-active", active);
      });
    }
  }

  function renderSidebar() {
    const prevTreeScrollTop = treeBox.scrollTop;
    clear(treeBox);

    const visible = filterTreeNodes(vault.tree || [], treeQuery);
    const totalCount = Number(vault.fileCount) || 0;
    const noteCount = typeof vault.noteCount === "number" ? vault.noteCount : totalCount;
    const assetCount = Math.max(0, totalCount - noteCount);
    const truncHint = vault.truncated ? "\n（部分超大规模素材文件已省略，Markdown 文档已优先完整展示）" : "";
    sidebarCountBadge.textContent = assetCount > 0 ? `${totalCount} 项` : `${noteCount} 篇`;
    sidebarCountBadge.title = (assetCount > 0
      ? `${vault.dir || ""}\n文档 ${noteCount} 篇 · 其他格式素材 ${assetCount} 个`
      : (vault.dir || "")) + truncHint;

    const allDirs = collectAllDirPaths(vault.tree || []);
    const dirSet = new Set(allDirs);
    if (state.selectedDir && !dirSet.has(state.selectedDir)) {
      state.selectedDir = "";
    }

    const activeTargetLabel = state.selectedDir ? `「${state.selectedDir}」` : "根目录";
    newNoteBtn.title = `在${activeTargetLabel}新建 Markdown 文件`;
    newFolderBtn.title = `在${activeTargetLabel}新建文件夹`;

    clear(selectedDirBar);
    if (state.treeFocus === "dir" && state.selectedDir) {
      selectedDirBar.classList.remove("hidden");
      selectedDirBar.append(
        el("span", { class: "ic-vault-selected-dir-ico", "aria-hidden": "true" }, makeIconSvg(ICONS.reveal, 13)),
        el("span", {
          class: "ic-vault-selected-dir-path mono",
          title: `新建文件与文件夹将放入：${state.selectedDir}`,
        }, state.selectedDir),
        el("button", {
          type: "button",
          class: "ic-vault-selected-dir-clear",
          title: "取消选中（切回根目录）",
          "aria-label": "取消选中文件夹，切回根目录",
          onClick: () => {
            state.selectedDir = "";
            state.treeFocus = "";
            renderSidebar();
            session.persist();
          },
        }, "×")
      );
    } else {
      selectedDirBar.classList.add("hidden");
    }

    collapseAllBtn.disabled = allDirs.length === 0;
    const anyExpanded = expandedDirs.size > 0;
    clear(collapseAllBtn);
    collapseAllBtn.appendChild(makeIconSvg(anyExpanded ? ICONS.collapse : ICONS.expand));
    collapseAllBtn.title = anyExpanded ? "折叠全部文件夹" : "展开全部文件夹";

    // Update Obsidian-style bottom Vault Switcher footer
    const vaultsList = Array.isArray(vault.vaults) ? vault.vaults : [];
    vaultSwitcherName.textContent = vault.name || "本地文章库";
    vaultSwitcherBtn.title = `${vault.dir || "切换本地目录"}（点击切换目录）`;
    if (vaultsList.length > 1) {
      vaultSwitcherCount.textContent = String(vaultsList.length);
      vaultSwitcherCount.classList.remove("hidden");
    } else {
      vaultSwitcherCount.classList.add("hidden");
    }

    if (!visible.length) {
      treeBox.appendChild(el("div", { class: "ic-vault-tree-empty" },
        el("p", { class: "muted", style: { margin: 0, fontSize: "12px", lineHeight: "1.55" } },
          treeQuery ? "没有匹配的文件" : "当前目录下还没有文档或图片/视频等受支持文件，可在左下角切换/添加本地目录，或点击顶部新建文件 / 文件夹。"
        )
      ));
    } else {
      treeBox.appendChild(renderTreeBranch(visible, 0));
    }

    // Preserve left document tree scroll position across clicks/re-renders (#524)
    treeBox.scrollTop = prevTreeScrollTop;
    requestAnimationFrame(() => {
      if (treeBox.isConnected) treeBox.scrollTop = prevTreeScrollTop;
    });

    // Preserve access to any legacy SQLite drafts in a compact collapsible footer
    clear(legacyDraftsWrap);
    if (drafts.length > 0) {
      legacyDraftsWrap.classList.remove("hidden");
      const listEl = el("div", { class: "ic-vault-legacy-list" });
      drafts.forEach((d) => {
        const active = state.treeFocus === "file" && !state.activeFile && state.docId === d.id;
        listEl.appendChild(el("button", {
          type: "button",
          class: "ic-vault-row ic-vault-file" + (active ? " is-active" : ""),
          onClick: () => loadDraft(d.id),
        },
          el("span", { class: "ic-vault-file-ico" }, "📝"),
          el("span", { class: "ic-vault-node-name" }, d.name || "未命名草稿")
        ));
      });
      legacyDraftsWrap.append(
        el("summary", { class: "ic-vault-legacy-sum" }, `历史草稿箱 (${drafts.length})`),
        listEl
      );
    } else {
      legacyDraftsWrap.classList.add("hidden");
    }
  }

  function startQuickBlankArticle({ openAiWrite = false } = {}) {
    state.docId = "";
    state.activeFile = "";
    state.activeAsset = "";
    state.treeFocus = "";
    state.editorActive = true;
    state.title = "";
    state.content = "";
    state.slots = [];
    state.viewMode = "live";
    state.dirty = false;
    if (Array.isArray(state.aiChat) && state.aiChat.length > 0) {
      saveActiveAiChatSession({ immediate: true });
    }
    state.aiChat = [];
    state.aiChatSessionId = "";
    state.aiWriteUseRef = false;
    activeDiffReview = null;
    pinnedSelection = null;
    if (openAiWrite) {
      state.aiMode = "write";
      state.rightDrawerTab = "ai";
      state.aiDrawerOpen = true;
    } else {
      state.aiMode = "write";
    }
    liveEditor.resetEditing();
    renderAll();
    session.persist();
    if (openAiWrite) {
      setTimeout(() => aiInput.focus(), 60);
    }
  }

  function renderWelcome() {
    clear(welcomeBox);
    const vaultsList = Array.isArray(vault.vaults) ? vault.vaults : [];
    const quickVaultChips = vaultsList.length > 1
      ? el("div", { class: "ic-vault-quick-chips" },
          ...vaultsList.slice(0, 8).map((v) => el("button", {
            type: "button",
            class: "ic-vault-quick-chip" + (v.active ? " is-active" : ""),
            title: v.dir,
            onClick: () => switchVaultDir(v.dir),
          }, v.name || v.dir))
        )
      : null;

    welcomeBox.appendChild(el("div", { class: "ic-vault-welcome-card" },
      el("div", { class: "ic-vault-welcome-ico", "aria-hidden": "true" }, "📚"),
      el("h2", { style: { margin: 0, fontSize: "18px" } }, "本地 Markdown 文章库"),
      el("p", { class: "muted", style: { margin: 0, maxWidth: "460px", lineHeight: "1.6", fontSize: "13px" } },
        "点击左侧目录树中的 .md 文件可进入编辑与配图模式，或直接让 AI 从 0 写一篇新文章并保存到知识库。"
      ),
      el("div", { class: "ic-vault-path-pill mono", title: vault.dir || "" }, vault.dir || "未选择目录"),
      quickVaultChips,
      el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap", justifyContent: "center" } },
        el("button", { type: "button", class: "btn btn-primary", onClick: () => startQuickBlankArticle({ openAiWrite: true }) }, "✨ AI 写一篇新文章"),
        el("button", { type: "button", class: "btn", onClick: () => openNewMarkdownModal(state.selectedDir || "") }, "＋ 新建 Markdown"),
        el("button", { type: "button", class: "btn", onClick: openAddVaultDialog }, "＋ 添加本地目录"),
        el("button", { type: "button", class: "btn", onClick: () => linksCtrl.openGraphModal("global") }, "🕸 关系图谱"),
        el("button", { type: "button", class: "btn", onClick: () => fileIn.click() }, "📄 导入文档"),
        el("button", { type: "button", class: "btn", onClick: () => ctx?.go?.("comic") }, "🎬 去有声漫导小说")
      ),
      (() => {
        const slot = el("div", { class: "hidden", style: { marginTop: "6px" } });
        void api("GET", "/api/article/novel/legacy-status").then((lr) => {
          if (!slot.isConnected || !(lr?.pendingCount > 0)) return;
          slot.classList.remove("hidden");
          slot.appendChild(el("div", { class: "pc-art-link-banner is-legacy" },
            el("span", null, `检测到 ${lr.pendingCount} 部历史画布小说项目，可一键迁入文章书目管理（保留关联资产库与画布进度）`),
            el("button", {
              type: "button",
              class: "btn btn-sm btn-primary",
              onClick: async () => {
                try {
                  const mr = await api("POST", "/api/article/novel/migrate-legacy", {});
                  toast(`✓ 已迁移 ${mr?.migratedCount || 0} 部小说`);
                  await refreshVaultTree();
                  if (mr?.firstIndexPath) await openVaultFile(mr.firstIndexPath);
                  else renderWelcome();
                } catch (e) {
                  toast(e?.message || "迁移失败", { type: "error" });
                }
              },
            }, "✨ 一键迁移")
          ));
        }).catch(() => {});
        return slot;
      })()
    ));
  }

  function syncBottomBar() {
    syncTitleHeaderVisibility();
    charCounter.textContent = `正文字数 ${(state.content || "").length}`;
    coverRatioMiniIn.value = state.coverRatio;
    inlineRatioMiniIn.value = state.inlineRatio;
    modelSel.value = state.modelRef;

    const stObj = state.style ? styles.find((s) => s.number === state.style) : null;
    if (stObj?.image) {
      styleBadgeImg.src = packImg(stObj.image);
      styleBadgeImg.classList.remove("hidden");
    } else {
      styleBadgeImg.classList.add("hidden");
    }
    if (!state.style) {
      styleBadgeId.textContent = "✨ 自动推荐";
      styleBadgeName.textContent = "按文章内容匹配";
    } else if (state.styleAuto) {
      styleBadgeId.textContent = `✨ #${state.style}`;
      styleBadgeName.textContent = `${stObj ? resourceName(stObj) : state.style}（自动）`;
    } else {
      styleBadgeId.textContent = `#${state.style}`;
      styleBadgeName.textContent = stObj ? resourceName(stObj) : "选择画风";
    }

    const pendingCount = state.slots.filter((sl) => sl.selected !== false && !sl.imagePath && !isSlotGenerating(sl.id)).length;
    const generatingCount = state.slots.filter((sl) => isSlotGenerating(sl.id)).length;
    const hasDoneCover = state.slots.some((sl) => sl.role === "cover" && Boolean(sl.imagePath));
    const pendingInlineCount = state.slots.filter((sl) => sl.role !== "cover" && sl.selected !== false && !sl.imagePath && !isSlotGenerating(sl.id)).length;
    const hasPending = pendingCount > 0;
    planBtn.className = "btn btn-sm" + (!hasPending ? " btn-primary" : "");

    if (hasDoneCover && pendingInlineCount > 0) {
      batchBtn.className = "btn btn-sm btn-primary";
      batchBtn.textContent = `🚀 按同款生成其余 (${pendingInlineCount})`;
    } else {
      batchBtn.className = "btn btn-sm" + (hasPending ? " btn-primary" : "");
      batchBtn.textContent = hasPending
        ? `生成待出配图 (${pendingCount})`
        : (generatingCount > 0 ? `并发生图中 (${generatingCount})…` : "生成配图");
    }
  }

  function renderRecommendedStyles() {
    clear(recStylesBar);
    const recs = state.recommendedStyles || [];
    recStylesBar.classList.toggle("hidden", !recs.length);
    if (!recs.length) return;
    const details = Array.isArray(state.recommendedStyleDetails) ? state.recommendedStyleDetails : [];
    recStylesBar.appendChild(el("span", { class: "studio-row-label" }, "✨ AI 按文章推荐画风"));
    recs.forEach((sid) => {
      const obj = styles.find((x) => x.number === sid);
      const det = details.find((d) => String(d?.id || "").toUpperCase() === String(sid || "").toUpperCase());
      const label = obj ? `${sid} ${resourceName(obj)}` : (det?.name ? `${sid} ${det.name}` : sid);
      recStylesBar.appendChild(el("button", {
        type: "button",
        class: "btn btn-sm" + (state.style === sid ? " btn-primary" : ""),
        title: det?.reason ? `${label}：${det.reason}` : label,
        onClick: () => {
          state.style = sid;
          state.styleAuto = false;
          syncBottomBar();
          renderRecommendedStyles();
          session.persist();
          persistArticleMeta();
        },
      }, label));
    });
  }

  function renderBatchSummary() {
    clear(batchSummaryBox);
    const runs = Array.isArray(state.activeRuns) ? state.activeRuns : [];
    const allImages = runs.flatMap((entry) => (Array.isArray(entry?.run?.images) ? entry.run.images : []));
    if (!allImages.length) {
      batchSummaryBox.className = "hidden";
      return;
    }
    const total = allImages.length;
    const done = allImages.filter((im) => im.status === "done").length;
    const failed = allImages.filter((im) => im.status === "failed").length;
    const running = allImages.filter((im) => im.status === "running").length;
    const queued = allImages.filter((im) => im.status === "queued").length;
    const active = running + queued;
    if (active === 0 && failed === 0) {
      batchSummaryBox.className = "hidden";
      return;
    }
    const pct = Math.round((100 * (done + failed)) / Math.max(1, total));
    const statusParts = [`${done + failed} / ${total} 已处理`, `成功 ${done}`, `失败 ${failed}`];
    if (running > 0) statusParts.push(`绘制中 ${running}`);
    if (queued > 0) statusParts.push(`排队 ${queued}`);
    const summaryTitle = active > 0
      ? (queued > 0 && running > 0
        ? `正在并发生图（绘制中 ${running} · 自动排队 ${queued}）…`
        : (queued > 0 ? `配图排队等待中（${queued} 张排队）…` : `正在并发生图（${running} 张绘制中）…`))
      : "本批配图结果";
    batchSummaryBox.className = "hw-article-generation-summary";
    batchSummaryBox.append(
      el("div", { class: "hw-article-summary-head" },
        el("strong", null, summaryTitle),
        el("div", { class: "row", style: { gap: "8px", alignItems: "center" } },
          el("span", null, statusParts.join(" · ")),
          active > 0 ? el("button", {
            type: "button",
            class: "btn btn-sm",
            style: { padding: "2px 8px", fontSize: "11px" },
            title: "立即同步最新生图状态",
            onClick: () => void refreshRun(),
          }, "↻ 刷新状态") : null
        )
      ),
      el("div", { class: "hw-article-summary-meter", role: "progressbar", "aria-valuemin": "0", "aria-valuemax": String(total), "aria-valuenow": String(done + failed) },
        el("span", { style: { width: `${pct}%` } })
      )
    );
  }

  function currentCursorAnchor() {
    const view = liveEditor.getEditorView?.();
    if (view) {
      const ln = view.state.doc.lineAt(view.state.selection.main.to).text.trim();
      if (ln) return ln;
    }
    const blocks = paragraphBlocks();
    return blocks.length ? (blocks[blocks.length - 1]?.trimmed || "") : "";
  }

  function readFileAsDataUrl(file) {
    return new Promise((resolve, reject) => {
      const reader = new FileReader();
      reader.onload = () => resolve(String(reader.result || ""));
      reader.onerror = () => reject(new Error("读取图片文件失败"));
      reader.readAsDataURL(file);
    });
  }

  function sanitizeMdAlt(raw, fallback = "插图") {
    const cleaned = String(raw || "")
      .replace(/[\[\]\r\n]/g, " ")
      .replace(/\s+/g, " ")
      .trim();
    return cleaned || fallback;
  }

  // Copy/save an image (from picker sourcePath OR local File) into the active note's
  // Obsidian-compatible ./assets/<slug>/ directory and return standard Markdown (![alt](relPath)).
  // Standalone non-vault drafts fall back cleanly to /api/images/import (#282).
  async function materializeImageForNote({ sourcePath = "", file = null, alt = "" } = {}) {
    const fallbackName = file
      ? String(file.name || "").replace(/\.[^.]+$/, "")
      : String(sourcePath || "").split(/[\\/]/).pop()?.replace(/\.[^.]+$/, "");
    const cleanAlt = sanitizeMdAlt(alt || fallbackName, "插图");

    if (state.activeFile) {
      const payload = { notePath: state.activeFile, alt: cleanAlt };
      if (file) {
        payload.dataUrl = await readFileAsDataUrl(file);
        payload.filename = file.name || "paste.png";
      } else {
        payload.sourcePath = String(sourcePath || "").trim();
      }
      const res = await api("POST", "/api/article/vault/import-image", payload);
      if (!res?.markdown) throw new Error("导入图片到文章素材目录失败");
      return res;
    }

    let finalPath = String(sourcePath || "").trim();
    if (file && !finalPath) {
      finalPath = await importTempReferenceFile(file);
    }
    if (!finalPath) throw new Error("未获取到有效图片路径");
    const url = localImg(finalPath, 0);
    return {
      ok: true,
      relPath: url,
      absPath: finalPath,
      alt: cleanAlt,
      markdown: `![${cleanAlt}](${url})`,
    };
  }

  function setCoverFromPath(imgPath) {
    const clean = String(imgPath || "").trim();
    if (!clean) return;
    let coverSlot = state.slots.find((s) => s.role === "cover");
    if (!coverSlot) {
      coverSlot = {
        id: randomId(),
        role: "cover",
        anchor: "",
        title: "文章封面",
        theme: state.title || "文章封面",
        ratio: state.coverRatio,
        imagePath: "",
        variants: [],
        selected: true,
      };
      state.slots.unshift(coverSlot);
    }
    applyPickedImageToSlot(coverSlot, clean);
    pulseAnchor();
  }

  async function insertMarkdownImagesAt(cursorPos, items) {
    const list = Array.isArray(items) ? items : [];
    if (!list.length) return;
    const mdLines = [];
    let failed = 0;
    for (const item of list) {
      try {
        const res = await materializeImageForNote(item);
        if (res?.markdown) mdLines.push(res.markdown);
      } catch (err) {
        failed++;
        toast(err?.message || "插入图片失败");
      }
    }
    if (!mdLines.length) return;
    liveEditor.insertBlockAtCursor(mdLines.join("\n\n"), cursorPos, true);
    renderPreviewStage();
    syncBottomBar();
    session.persist();
    if (state.activeFile) {
      refreshVaultTree().catch(() => {});
    }
    toast(failed > 0
      ? `已插入 ${mdLines.length} 张图片（${failed} 张失败）`
      : `已插入 ${mdLines.length} 张图片到正文（Ctrl+Z 可撤销）`);
  }

  function dismissHmarkPasteBanner() {
    hmarkPasteBanner.classList.add("hidden");
    clear(hmarkPasteBanner);
  }

  async function applyHmarkImportedResult(res, { insertMode = "insert", includeCaptions = false, replaceRange = null, cursorPos = null } = {}) {
    const items = Array.isArray(res?.items) ? res.items : [];
    if (!items.length) return;
    dismissHmarkPasteBanner();

    if (insertMode !== "vault") {
      const blocks = items.map((im) => {
        const md = String(im.markdown || "").trim();
        if (!md) return "";
        const callouts = Array.isArray(im.calloutTexts) ? im.calloutTexts.filter(Boolean) : [];
        if (includeCaptions) {
          if (callouts.length > 0) {
            const lines = callouts.map((c) => `> - ${c}`).join("\n");
            return `${md}\n\n> **标注文字**（${String(im.title || "").trim() || `图${im.index || ""}`}）：\n${lines}`;
          }
          if (im.title) {
            return `${md}\n\n*${String(im.title).trim()}*`;
          }
        }
        return md;
      }).filter(Boolean);

      const notes = Array.isArray(res?.notes)
        ? res.notes.filter((n) => (String(n?.title || "").trim() || String(n?.text || "").trim()))
        : [];
      if (includeCaptions && notes.length > 0) {
        const noteLines = notes.map((n) => {
          const t = String(n.title || "").trim();
          const b = String(n.text || "").trim().replace(/\r?\n+/g, " ");
          return t ? `> - **${t}**：${b}` : `> - ${b}`;
        }).join("\n");
        blocks.push(`> **画布便签汇总**：\n${noteLines}`);
      }

      if (blocks.length) {
        const payload = blocks.join("\n\n");
        let replaced = false;
        const view = liveEditor.getEditorView?.();
        if (replaceRange && view && typeof replaceRange.from === "number" && typeof replaceRange.to === "number") {
          const curSlice = view.state.doc.sliceString(replaceRange.from, replaceRange.to);
          if (curSlice === replaceRange.rawText) {
            replaced = liveEditor.replaceLineRange(replaceRange.from, replaceRange.to, payload);
          }
        }
        if (!replaced) {
          const pos = typeof cursorPos === "number"
            ? cursorPos
            : (view?.state.selection.main.to ?? null);
          liveEditor.insertBlockAtCursor(payload, pos, true);
        }
        renderPreviewStage();
        syncBottomBar();
        session.persist();
      }
    }

    if (state.activeFile) {
      refreshVaultTree().catch(() => {});
    }
    const baseMsg = insertMode === "vault"
      ? `已将「${res.projectName || "手绘图注"}」${items.length} 张图片收录到本文素材库`
      : `已从「${res.projectName || "手绘图注"}」导入 ${items.length} 张图片到正文（Ctrl+Z 可撤销）`;
    toast(res?.warning ? `${baseMsg}（部分图片已回退导出/原图）` : baseMsg);
  }

  function openHmarkImporter({ initialPath = "", cursorPos = null, replaceRange = null } = {}) {
    if (state.viewMode === "preview" || state.viewMode === "graph") {
      state.viewMode = lastEditorViewMode || "live";
      renderStageMode();
    }
    openHmarkImportModal({
      initialPath,
      notePath: state.activeFile || "",
      defaultMode: "insert",
      onImported: (res) => applyHmarkImportedResult(res, {
        insertMode: res.insertMode,
        includeCaptions: res.includeCaptions,
        replaceRange,
        cursorPos,
      }),
    });
  }

  async function checkHmarkPasteCandidate(trimmedPath, fromPos, toPos, rawText) {
    if (!looksLikeLocalProjectPath(trimmedPath)) return;
    const info = await inspectHmarkProjectQuick(trimmedPath);
    if (!info || !root.isConnected || !Array.isArray(info.items)) return;

    const replaceRange = { from: fromPos, to: toPos, rawText };
    clear(hmarkPasteBanner);
    hmarkPasteBanner.classList.remove("hidden");

    const hasExtractedText = info.items.some((x) => Array.isArray(x.calloutTexts) && x.calloutTexts.length > 0)
      || (Array.isArray(info.notes) && info.notes.some((n) => (n?.title || n?.text || "").trim()));
    const quickBtn = el("button", {
      type: "button",
      class: "btn btn-sm btn-primary",
      onClick: async () => {
        quickBtn.disabled = true;
        quickBtn.textContent = "正在导入…";
        try {
          const res = await api("POST", "/api/article/vault/import-hmark", {
            projectPath: info.dir,
            notePath: state.activeFile || "",
            variant: "rendered",
          });
          await applyHmarkImportedResult(res, {
            insertMode: "insert",
            includeCaptions: hasExtractedText,
            replaceRange,
          });
        } catch (err) {
          quickBtn.disabled = false;
          quickBtn.textContent = hasExtractedText ? `一键导入图与标注 (${info.items.length})` : `一键导入全部 ${info.items.length} 张`;
          toast(err?.message || "导入失败");
        }
      },
    }, hasExtractedText ? `一键导入图与标注 (${info.items.length})` : `一键导入全部 ${info.items.length} 张`);

    hmarkPasteBanner.append(
      el("span", { class: "ic-hmark-paste-msg" },
        `📌 检测到手绘图注项目「${info.name}」（${info.items.length} 张图）`
      ),
      el("div", { class: "ic-hmark-paste-acts" },
        quickBtn,
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => {
            dismissHmarkPasteBanner();
            openHmarkImporter({ initialPath: info.dir, replaceRange });
          },
        }, "预览挑选…"),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          title: "保持刚刚粘贴的路径文本不变",
          onClick: dismissHmarkPasteBanner,
        }, "保留文本 ×")
      )
    );
  }

  async function handleEditorImageFiles(files, cursorPos = null, sourceLabel = "粘贴") {
    const list = Array.from(files || []).filter(Boolean);
    if (!list.length) return;
    toast(`正在${sourceLabel}并保存 ${list.length} 张图片…`);
    await insertMarkdownImagesAt(
      typeof cursorPos === "number" ? cursorPos : null,
      list.map((f, idx) => ({
        file: f,
        alt: String(f.name || "").replace(/\.[^.]+$/, "") || `${sourceLabel}图片${list.length > 1 ? idx + 1 : ""}`,
      }))
    );
  }

  function replaceInlineImageLine(fromPos, toPos, rawLine) {
    const mdMatch = String(rawLine || "").trim().match(/^!\[([^\]]*)\]\(([^)]+)\)$/);
    const existingAlt = mdMatch ? mdMatch[1] : "";
    openReferencePickerModal({
      currentRefs: [],
      maxCount: 1,
      title: "更换正文图片（支持图库 / 本地图片）",
      initialTab: "works",
      confirmLabel: "✓ 替换此图",
      requireSelection: true,
      quickConfirmOnDblClick: true,
      onConfirm: async (paths, metaList) => {
        const picked = Array.isArray(paths) && paths.length ? paths[paths.length - 1] : "";
        if (!picked) return;
        const meta = Array.isArray(metaList) && metaList.length ? metaList[metaList.length - 1] : null;
        try {
          const res = await materializeImageForNote({
            sourcePath: picked,
            alt: existingAlt || meta?.label || "",
          });
          if (res?.markdown) {
            liveEditor.replaceLineRange(fromPos, toPos, res.markdown);
            renderPreviewStage();
            if (state.activeFile) refreshVaultTree().catch(() => {});
            toast("已替换图片（Ctrl+Z 可撤销）");
          }
        } catch (err) {
          toast(err?.message || "替换图片失败");
        }
      },
    });
  }

  function editInlineImageCaption(fromPos, toPos, rawLine) {
    const mdMatch = String(rawLine || "").trim().match(/^!\[([^\]]*)\]\(([^)]+)\)$/);
    if (!mdMatch) return;
    const curAlt = mdMatch[1] || "";
    const href = mdMatch[2] || "";
    const altIn = el("input", { class: "input", value: curAlt, placeholder: "输入图片说明文字…" });
    const submit = () => {
      const nextAlt = sanitizeMdAlt(altIn.value, "");
      liveEditor.replaceLineRange(fromPos, toPos, `![${nextAlt}](${href})`);
      closeModal();
      renderPreviewStage();
      pulseAnchor();
    };
    altIn.addEventListener("keydown", (e) => {
      if (e.isComposing || e.keyCode === 229) return;
      if (e.key === "Enter") { e.preventDefault(); submit(); }
    });
    showModal("编辑图片说明", el("div", { class: "col", style: { gap: "8px" } },
      el("div", { class: "field" }, el("label", null, "图片说明 (Alt 文本)"), altIn),
      el("span", { class: "muted mono", style: { fontSize: "11.5px", wordBreak: "break-all" } }, href)
    ), [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
      el("button", { type: "button", class: "btn btn-primary", onClick: submit }, "确定"),
    ]);
    altIn.focus();
    altIn.select();
  }

  async function embedSlotToMarkdown(sl) {
    if (!sl || !sl.imagePath) return;
    try {
      const res = await materializeImageForNote({
        sourcePath: sl.imagePath,
        alt: sl.title || sl.theme || "插图",
      });
      const anchor = typeof sl.anchor === "string" ? sl.anchor : (sl.anchor?.trimmed || "");
      liveEditor.insertBlockAfterAnchor(anchor, res.markdown);
      state.slots = state.slots.filter((s) => s.id !== sl.id);
      renderFlow();
      renderPreviewStage();
      syncBottomBar();
      session.persist();
      persistArticleMeta();
      if (state.activeFile) refreshVaultTree().catch(() => {});
      toast("已保存 AI 配图并插入正文（Ctrl+Z 可撤销）");
    } catch (err) {
      toast(err?.message || "嵌入正文失败");
    }
  }

  function buildArticleMetaPayload() {
    return {
      title: state.title,
      style: state.style,
      styleAuto: Boolean(state.styleAuto),
      style2: state.style2,
      fusion: state.fusion,
      layout: state.layout,
      color: state.color,
      tone: state.tone,
      mood: state.mood,
      mode: state.mode,
      coverRatio: state.coverRatio,
      inlineRatio: state.inlineRatio,
      includeCover: state.includeCover,
      recommendedStyles: state.recommendedStyles,
      recommendedStyleDetails: state.recommendedStyleDetails,
      slots: state.slots,
    };
  }

  // Persist cover/inline slots and image paths to SQLite immediately without touching
  // the Markdown file on disk, so generated/picked covers survive app restarts (#281).
  async function persistArticleMeta() {
    if (state.activeFile) {
      try {
        await api("PUT", "/api/article/vault/meta", {
          path: state.activeFile,
          meta: buildArticleMetaPayload(),
        });
      } catch {}
      return;
    }
    if (state.docId) {
      try {
        await api("PUT", `/api/docs/article/${encodeURIComponent(state.docId)}`, {
          name: state.title || "未命名文章",
          data: { ...state, activeRuns: [], activeRun: null, slotMap: [] },
        });
      } catch {}
    }
  }

  function applyPickedImageToSlot(sl, imgPath) {
    const clean = String(imgPath || "").trim();
    if (!clean || !sl) return;
    sl.imagePath = clean;
    sl.error = "";
    if (!Array.isArray(sl.variants)) sl.variants = [];
    if (!sl.variants.includes(clean)) sl.variants.push(clean);
    if (!sl.theme) {
      sl.theme = sl.role === "cover" ? (state.title || "文章封面") : (sl.title || "文章插图");
    }
    renderFlow();
    renderPreviewStage();
    syncBottomBar();
    session.persist();
    persistArticleMeta();
  }

  function pickImageForSlot(sl, { stacked = false, initialTab = "works" } = {}) {
    if (!sl) return;
    const isCover = sl.role === "cover";
    openReferencePickerModal({
      currentRefs: sl.imagePath ? [sl.imagePath] : [],
      maxCount: 1,
      title: isCover ? "选择文章封面图（图库 / 本地图片）" : "选择插图（图库 / 本地图片）",
      initialTab,
      stacked,
      confirmLabel: isCover ? "✓ 设为封面" : "✓ 选用此图",
      requireSelection: true,
      quickConfirmOnDblClick: true,
      onConfirm: (paths) => {
        const picked = Array.isArray(paths) && paths.length ? paths[paths.length - 1] : "";
        if (!picked) return;
        applyPickedImageToSlot(sl, picked);
        pulseAnchor();
      },
    });
  }

  function openInsertImagePicker(cursorPos = null, role = "inline", initialTab = "works") {
    const isCover = role === "cover";
    const capturedPos = typeof cursorPos === "number"
      ? cursorPos
      : (liveEditor.getEditorView?.()?.state.selection.main.to ?? null);
    openReferencePickerModal({
      currentRefs: [],
      maxCount: isCover ? 1 : 6,
      title: isCover ? "选择文章封面图（支持图库 / 本地图片）" : "插入图片到正文（图库 / 本地图片 / 粘贴）",
      initialTab,
      confirmLabel: isCover ? "✓ 设为封面" : "✓ 插入图片",
      requireSelection: true,
      quickConfirmOnDblClick: true,
      onConfirm: (paths, metaList) => {
        const valid = (Array.isArray(paths) ? paths : []).map((p) => String(p || "").trim()).filter(Boolean);
        if (!valid.length) return;
        if (isCover) {
          setCoverFromPath(valid[valid.length - 1]);
          return;
        }
        const items = valid.map((p, idx) => ({
          sourcePath: p,
          alt: Array.isArray(metaList) && metaList[idx]?.label ? metaList[idx].label : "",
        }));
        void insertMarkdownImagesAt(capturedPos, items);
      },
    });
  }

  function openInsertLocalImagePicker(cursorPos = null, role = "inline") {
    const isCover = role === "cover";
    const capturedPos = typeof cursorPos === "number"
      ? cursorPos
      : (liveEditor.getEditorView?.()?.state.selection.main.to ?? null);
    const inp = el("input", {
      type: "file",
      accept: "image/*",
      multiple: !isCover,
      class: "hidden",
    });
    inp.addEventListener("change", async () => {
      const files = Array.from(inp.files || []);
      inp.remove();
      if (!files.length) return;
      if (isCover) {
        try {
          const p = await importTempReferenceFile(files[0]);
          if (p) setCoverFromPath(p);
        } catch (err) {
          toast(err?.message || "导入封面图片失败");
        }
        return;
      }
      await handleEditorImageFiles(files, capturedPos, "导入");
    });
    document.body.appendChild(inp);
    inp.click();
  }

  function insertSlotAt(anchorText, role = "inline") {
    const isCover = role === "cover";
    const slot = {
      id: randomId(),
      role: isCover ? "cover" : "inline",
      anchor: isCover ? "" : anchorText,
      title: isCover ? "文章封面" : `插图 ${state.slots.length + 1}`,
      theme: "",
      ratio: isCover ? state.coverRatio : state.inlineRatio,
      imagePath: "",
      variants: [],
      selected: true,
    };
    if (isCover) state.slots.unshift(slot);
    else state.slots.push(slot);
    renderFlow();
    syncBottomBar();
    session.persist();
    openSlotPromptDialog(slot);
  }

  function openLightbox(path, title) {
    const raw = String(path || "").trim();
    const src = /^(https?:|data:|\/files\/|blob:)/i.test(raw) ? raw : localImg(raw);
    showModal(title || "图片预览",
      el("div", { class: "col", style: { alignItems: "center" } },
        el("img", { src, alt: title || "", style: { maxWidth: "100%", maxHeight: "74vh", borderRadius: "8px", objectFit: "contain" } })
      ),
      [el("button", { type: "button", class: "btn btn-primary", onClick: closeModal }, "关闭")]
    );
  }

  function openSlotPromptDialog(sl) {
    const isCoverInit = sl.role === "cover";
    let tempRole = sl.role || "inline";
    let tempLayout = sl.layout || "";
    let tempRatio = sl.ratio || (isCoverInit ? state.coverRatio : state.inlineRatio);
    let tempAnchor = sl.anchor || "";
    let tempSelected = sl.selected !== false;

    const blocks = paragraphBlocks();
    const themeArea = el("textarea", { class: "textarea", rows: "4", value: sl.theme || "", placeholder: "描述这张配图的画面内容与表达重点…" });
    themeArea.value = sl.theme || "";

    const roleCtrl = choices("配图类型", [["cover", "文章封面"], ["inline", "正文插图"]], tempRole, (v) => {
      tempRole = v;
      anchorWrap.classList.toggle("hidden", tempRole === "cover");
      if (tempRole === "cover" && !sl.layout) tempRatio = state.coverRatio;
      ratioCtrl.sync(tempRatio);
    }, { inline: true });

    const layoutPick = resourcePicker("本图图型", layouts, tempLayout, (v) => { tempLayout = v; }, "沿用文章图型", { allowClear: true, kind: "layout" });
    const ratioCtrl = ratioControl("本图比例", tempRatio, (v) => { tempRatio = v; }, { compact: true });

    const anchorIn = el("input", { class: "input", value: tempAnchor, placeholder: "插在这段原文之后…" });
    anchorIn.addEventListener("input", () => { tempAnchor = anchorIn.value; });
    let anchorPickerBox = null;
    if (blocks.length) {
      let paraOpen = false;
      let paraQuery = "";
      const paraToggleBtn = el("button", {
        type: "button",
        class: "btn btn-sm",
        style: { alignSelf: "flex-start" },
        onClick: () => {
          paraOpen = !paraOpen;
          paraPanel.classList.toggle("hidden", !paraOpen);
          paraToggleBtn.textContent = paraOpen ? `▴ 收起正文段落列表` : `📍 从正文段落选择定位（共 ${blocks.length} 段）▾`;
          if (paraOpen && blocks.length > 6) {
            setTimeout(() => paraSearchIn.focus({ preventScroll: true }), 20);
          }
        },
      }, `📍 从正文段落选择定位（共 ${blocks.length} 段）▾`);
      const paraSearchIn = el("input", {
        type: "search",
        class: "input",
        placeholder: "搜索正文段落关键词…",
        "aria-label": "搜索正文段落",
      });
      const paraListEl = el("div", {
        style: {
          maxHeight: "190px",
          overflowY: "auto",
          display: "flex",
          flexDirection: "column",
          gap: "4px",
          padding: "4px",
          border: "1px solid var(--line, #e6dccd)",
          borderRadius: "8px",
          background: "var(--paper, #faf6ef)",
        },
      });
      const renderParaRows = () => {
        clear(paraListEl);
        const kw = paraQuery.trim().toLowerCase();
        const matched = blocks.filter((b) => !kw || b.trimmed.toLowerCase().includes(kw));
        if (!matched.length) {
          paraListEl.appendChild(el("div", { class: "muted", style: { padding: "12px", textAlign: "center", fontSize: "12px" } }, "没有匹配的正文段落"));
          return;
        }
        matched.slice(0, 120).forEach((b, idx) => {
          const isPicked = tempAnchor === b.trimmed;
          paraListEl.appendChild(el("button", {
            type: "button",
            style: {
              width: "100%",
              padding: "6px 9px",
              borderRadius: "6px",
              border: isPicked ? "1px solid var(--accent, #ba3e27)" : "1px solid transparent",
              background: isPicked ? "rgba(186, 62, 39, 0.08)" : "var(--card, #fffdf9)",
              color: "var(--ink, #231f1b)",
              textAlign: "left",
              fontSize: "12px",
              lineHeight: "1.45",
              cursor: "pointer",
              display: "flex",
              gap: "8px",
              alignItems: "flex-start",
            },
            onClick: () => {
              tempAnchor = b.trimmed;
              anchorIn.value = tempAnchor;
              renderParaRows();
            },
          },
            el("span", { class: "mono muted", style: { fontSize: "11px", flexShrink: "0", paddingTop: "1px" } }, `#${String(idx + 1).padStart(2, "0")}`),
            el("span", { style: { flex: "1", display: "-webkit-box", "-webkit-line-clamp": "2", "-webkit-box-orient": "vertical", overflow: "hidden" } }, b.trimmed)
          ));
        });
      };
      paraSearchIn.addEventListener("input", () => {
        paraQuery = paraSearchIn.value;
        renderParaRows();
      });
      paraSearchIn.addEventListener("keydown", (e) => {
        if (e.isComposing || e.keyCode === 229) return;
        if (e.key === "Escape") e.stopPropagation();
      });
      renderParaRows();
      const paraPanel = el("div", { class: "col hidden", style: { gap: "6px" } },
        blocks.length > 6 ? paraSearchIn : null,
        paraListEl
      );
      anchorPickerBox = el("div", { class: "col", style: { gap: "6px" } }, paraToggleBtn, paraPanel);
    }
    const anchorWrap = el("div", { class: "col" + (tempRole === "cover" ? " hidden" : ""), style: { gap: "6px" } },
      field("正文插入位置（紧跟在该段之后）", anchorIn),
      anchorPickerBox
    );

    const selChk = el("input", { type: "checkbox", checked: tempSelected });
    selChk.addEventListener("change", () => { tempSelected = selChk.checked; });

    const variantsBox = Array.isArray(sl.variants) && sl.variants.length > 1
      ? el("div", { class: "col", style: { gap: "6px" } },
          el("span", { class: "studio-row-label" }, `历史版本对比 (${sl.variants.length})`),
          el("div", { class: "ic-art-variants" },
            ...sl.variants.map((vp, i) => el("button", {
              type: "button",
              class: "ic-art-variant-btn" + (vp === sl.imagePath ? " is-active" : ""),
              onClick: () => {
                sl.imagePath = vp;
                closeModal();
                renderFlow();
                renderPreviewStage();
                session.persist();
                persistArticleMeta();
                pulseAnchor();
              },
            }, el("img", { src: localImg(vp), alt: `版本 ${i + 1}` })))
          )
        )
      : null;

    const saveFields = () => {
      if (!ratioCtrl.validate()) return false;
      sl.role = tempRole;
      sl.layout = tempLayout;
      sl.ratio = tempRatio;
      sl.theme = themeArea.value.trim();
      sl.anchor = tempRole === "cover" ? "" : tempAnchor;
      sl.selected = tempSelected;
      return true;
    };

    const body = el("div", { class: "col", style: { gap: "12px" } },
      roleCtrl,
      layoutPick,
      field("画面主题 / 提示词要点", themeArea),
      anchorWrap,
      ratioCtrl,
      el("label", { class: "row", style: { cursor: "pointer" } }, selChk, el("span", null, "加入批量生成队列")),
      variantsBox
    );

    showModal(`调提示词 · ${sl.role === "cover" ? "封面" : (sl.title || "配图")}`, body, [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
      el("button", {
        type: "button",
        class: "btn",
        onClick: () => {
          if (!saveFields()) return;
          closeModal();
          renderFlow();
          renderPreviewStage();
          syncBottomBar();
          session.persist();
          persistArticleMeta();
          runGenerate(sl.id, false);
        },
      }, "保存并生成此图"),
      el("button", {
        type: "button",
        class: "btn btn-primary",
        onClick: () => {
          if (!saveFields()) return;
          closeModal();
          renderFlow();
          renderPreviewStage();
          syncBottomBar();
          session.persist();
          persistArticleMeta();
        },
      }, "确定"),
    ]);
  }

  // ==================== MULTI-PLATFORM COVER DECK (#598) ====================
  const COVER_PLATFORM_META = [
    { id: "weixin", label: "公众号", icon: "💬" },
    { id: "x_article", label: "X 长文", icon: "✍️" },
    { id: "toutiao", label: "头条", icon: "📰" },
    { id: "baijiahao", label: "百家号", icon: "🐾" },
    { id: "zhihu", label: "知乎", icon: "💡" },
    { id: "handraw_web", label: "社区", icon: "🎨" },
    { id: "xiaohongshu", label: "小红书", icon: "📕" },
  ];
  const COVER_PRESETS = [
    { id: "wide_wx", ratio: "2.35:1", glyph: "▬▬", label: "超宽横幅", platforms: ["weixin", "x_article", "handraw_web"] },
    { id: "news_32", ratio: "3:2", glyph: "▭", label: "资讯横图", platforms: ["baijiahao", "zhihu"] },
    { id: "sq_11", ratio: "1:1", glyph: "◻", label: "方形封面", platforms: ["toutiao"] },
    { id: "vert_34", ratio: "3:4", glyph: "▯", label: "竖版封面", platforms: ["xiaohongshu"] },
  ];
  let activeCoverSlotId = "";
  let coverAddMenuOpen = false;

  function ratioGlyphFor(ratio) {
    const r = String(ratio || "").trim();
    const hit = COVER_PRESETS.find((p) => p.ratio === r);
    if (hit) return hit.glyph;
    const parts = r.split(":").map(Number);
    if (parts.length === 2 && parts[0] > 0 && parts[1] > 0) {
      const v = parts[0] / parts[1];
      if (v >= 2.0) return "▬▬";
      if (v > 1.15) return "▭";
      if (v < 0.85) return "▯";
      return "◻";
    }
    return "▭";
  }

  function inferDefaultPlatformsForCover(sl) {
    if (Array.isArray(sl?.platforms)) return sl.platforms;
    const r = String(sl?.ratio || state.coverRatio || "2.35:1").trim();
    const preset = COVER_PRESETS.find((p) => p.ratio === r);
    return preset ? [...preset.platforms] : ["weixin", "x_article", "handraw_web"];
  }

  function formatCoverPlatformSummary(plats) {
    const list = Array.isArray(plats) ? plats : [];
    if (!list.length) return "通用";
    return list
      .map((id) => COVER_PLATFORM_META.find((m) => m.id === id)?.label || id)
      .slice(0, 3)
      .join("·") + (list.length > 3 ? ` +${list.length - 3}` : "");
  }

  function openCoverPlatformsModal(sl) {
    const current = new Set(inferDefaultPlatformsForCover(sl));
    const listEl = el("div", { class: "ic-cover-plat-grid" },
      ...COVER_PLATFORM_META.map((pm) => {
        const chk = el("input", {
          type: "checkbox",
          checked: current.has(pm.id),
          onChange: () => {
            if (chk.checked) current.add(pm.id);
            else current.delete(pm.id);
          },
        });
        return el("label", { class: "ic-cover-plat-opt" }, chk, el("span", null, `${pm.icon} ${pm.label}`));
      })
    );
    const body = el("div", { class: "col", style: { gap: "10px" } },
      el("p", { class: "muted", style: { margin: 0, fontSize: "12.5px", lineHeight: "1.6" } },
        `选择使用这张 ${sl.ratio || state.coverRatio} 封面的平台。发布时系统会自动为对应平台匹配此封面（同一平台仅绑定到一张封面）。`
      ),
      listEl
    );
    showModal(`关联发布平台 · ${sl.ratio || state.coverRatio}`, body, [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
      el("button", {
        type: "button",
        class: "btn btn-primary",
        onClick: () => {
          const picked = Array.from(current);
          sl.platforms = picked;
          const pickedSet = new Set(picked);
          for (const other of state.slots) {
            if (other.role === "cover" && other.id !== sl.id && Array.isArray(other.platforms)) {
              other.platforms = other.platforms.filter((p) => !pickedSet.has(p));
            }
          }
          closeModal();
          renderFlow();
          session.persist();
          persistArticleMeta();
          pulseAnchor();
        },
      }, "保存关联"),
    ]);
  }

  function addCoverPresetSlot(preset) {
    const coverSlots = (state.slots || []).filter((s) => s.role === "cover");
    const existing = coverSlots.find((s) => (s.ratio || state.coverRatio) === preset.ratio);
    if (existing) {
      activeCoverSlotId = existing.id;
      coverAddMenuOpen = false;
      renderFlow();
      return;
    }
    const primary = coverSlots.find((s) => s.imagePath) || coverSlots[0] || null;
    const presetSet = new Set(preset.platforms || []);
    for (const other of coverSlots) {
      if (!Array.isArray(other.platforms)) other.platforms = inferDefaultPlatformsForCover(other);
      other.platforms = other.platforms.filter((p) => !presetSet.has(p));
    }
    const newSlot = {
      id: randomId(),
      role: "cover",
      selected: true,
      title: `文章封面 (${preset.ratio})`,
      theme: (primary?.theme || state.title || "文章封面").trim(),
      layout: primary?.layout || "",
      ratio: preset.ratio,
      platforms: [...(preset.platforms || [])],
      anchor: "",
      imagePath: "",
      variants: [],
      error: "",
    };
    const firstInlineIdx = state.slots.findIndex((s) => s.role !== "cover");
    if (firstInlineIdx >= 0) state.slots.splice(firstInlineIdx, 0, newSlot);
    else state.slots.push(newSlot);
    activeCoverSlotId = newSlot.id;
    coverAddMenuOpen = false;
    renderFlow();
    renderPreviewStage();
    syncBottomBar();
    session.persist();
    persistArticleMeta();
  }

  function renderCoverDeck(coverSlots) {
    if (!coverSlots || !coverSlots.length) return null;
    coverSlots.forEach((sl) => {
      if (!sl.id) sl.id = randomId();
      if (!Array.isArray(sl.platforms)) sl.platforms = inferDefaultPlatformsForCover(sl);
    });
    let activeSlot = coverSlots.find((s) => s.id === activeCoverSlotId) || coverSlots[0];
    activeCoverSlotId = activeSlot.id;

    const existingRatios = new Set(coverSlots.map((s) => String(s.ratio || state.coverRatio).trim()));
    const availablePresets = COVER_PRESETS.filter((p) => !existingRatios.has(p.ratio));

    const deckBar = el("div", { class: "ic-cover-deck-bar" },
      ...coverSlots.map((sl) => {
        const rText = sl.ratio || state.coverRatio;
        const isAct = sl.id === activeSlot.id;
        const isBusy = Boolean(slotActiveStatus(sl.id));
        const hasImg = Boolean(sl.imagePath);
        const platLabel = formatCoverPlatformSummary(sl.platforms);
        return el("button", {
          type: "button",
          class: "ic-cover-tab" + (isAct ? " is-active" : "") + (hasImg ? " is-done" : ""),
          title: `${rText} · 关联：${platLabel}`,
          onClick: () => {
            if (activeCoverSlotId === sl.id) return;
            activeCoverSlotId = sl.id;
            coverAddMenuOpen = false;
            renderFlow();
          },
        },
          el("span", { class: "ic-cover-tab-glyph", "aria-hidden": "true" }, ratioGlyphFor(rText)),
          el("span", { class: "ic-cover-tab-ratio" }, rText),
          el("span", { class: "ic-cover-tab-plats" }, platLabel),
          isBusy
            ? el("span", { class: "ic-cover-tab-dot is-busy", title: "生成中" }, "⏳")
            : (hasImg ? el("span", { class: "ic-cover-tab-dot is-done", "aria-label": "已生成" }) : null)
        );
      })
    );

    if (availablePresets.length > 0) {
      const addWrap = el("div", { class: "ic-cover-add-wrap" },
        el("button", {
          type: "button",
          class: "ic-cover-tab is-add",
          title: "为其他平台添加专属尺寸封面（如百家号/知乎 3:2、头条 1:1、小红书 3:4）",
          onClick: (ev) => {
            ev.stopPropagation();
            coverAddMenuOpen = !coverAddMenuOpen;
            renderFlow();
          },
        }, "＋ 添加尺寸")
      );
      if (coverAddMenuOpen) {
        addWrap.appendChild(
          el("div", { class: "ic-cover-add-menu", onClick: (ev) => ev.stopPropagation() },
            ...availablePresets.map((p) =>
              el("button", {
                type: "button",
                class: "ic-cover-add-item",
                onClick: () => addCoverPresetSlot(p),
              },
                el("span", { class: "ic-cover-tab-glyph" }, p.glyph),
                el("span", { class: "ic-cover-add-ratio" }, p.ratio),
                el("span", { class: "ic-cover-add-desc" }, `${p.label} · ${formatCoverPlatformSummary(p.platforms)}`)
              )
            )
          )
        );
      }
      deckBar.appendChild(addWrap);
    }

    const activeStatus = slotActiveStatus(activeSlot.id);
    const isGenerating = Boolean(activeStatus);
    const ratioText = activeSlot.ratio || state.coverRatio;
    const primaryDoneCover = coverSlots.find((s) => s.id !== activeSlot.id && Boolean(s.imagePath)) || null;

    let stageNode;
    if (activeSlot.imagePath && !isGenerating) {
      stageNode = el("div", {
        class: "ic-art-cover-banner-stage",
        style: { aspectRatio: ratioToCss(ratioText) },
        title: "点击查看大图",
        onClick: () => openLightbox(activeSlot.imagePath, activeSlot.title || state.title || "文章封面"),
      },
        (() => {
          const cImg = el("img", { src: localImg(activeSlot.imagePath), alt: activeSlot.title || state.title || "文章封面", "data-local-fallback": "1" });
          cImg.addEventListener("error", () => {
            cImg.replaceWith(el("div", { class: "muted", style: { display: "grid", placeItems: "center", width: "100%", height: "100%", fontSize: "12px" } }, "本地封面图已移动或删除"));
          });
          return cImg;
        })(),
        el("span", { class: "ic-art-cover-pill" }, `${ratioText} · ${formatCoverPlatformSummary(activeSlot.platforms)}`),
        el("div", { class: "ic-art-cover-actions", onClick: (ev) => ev.stopPropagation() },
          el("button", {
            type: "button",
            class: "ic-art-cover-act",
            title: "设置该尺寸封面关联的发布平台",
            onClick: () => openCoverPlatformsModal(activeSlot),
          }, "🏷 关联平台"),
          el("button", {
            type: "button",
            class: "ic-art-cover-act",
            title: "从作品库、图库或本地换一张封面",
            onClick: () => pickImageForSlot(activeSlot, { initialTab: "works" }),
          }, "🖼 换封面"),
          el("button", {
            type: "button",
            class: "ic-art-cover-act",
            title: primaryDoneCover ? "沿用主封面画风重新绘制此尺寸" : "按当前参数用 AI 重新绘制封面",
            onClick: () => runGenerate(activeSlot.id, false, primaryDoneCover ? { deriveFromCover: primaryDoneCover } : null),
          }, "✨ AI 重绘"),
          el("button", {
            type: "button",
            class: "ic-art-cover-act",
            title: "调整封面提示词、比例或切换历史版本",
            onClick: () => openSlotPromptDialog(activeSlot),
          }, (activeSlot.variants || []).length > 1 ? `调参数 (${activeSlot.variants.length})` : "调参数"),
          el("button", {
            type: "button",
            class: "ic-art-cover-act is-danger",
            title: "移除这张封面",
            onClick: () => {
              state.slots = state.slots.filter((s) => s.id !== activeSlot.id);
              activeCoverSlotId = "";
              renderFlow();
              renderPreviewStage();
              syncBottomBar();
              session.persist();
              persistArticleMeta();
            },
          }, "× 移除")
        )
      );
    } else if (!isGenerating && primaryDoneCover) {
      stageNode = el("div", { class: "ic-cover-derive-stage" },
        el("div", { class: "ic-cover-derive-preview", style: { aspectRatio: ratioToCss(ratioText) } },
          el("span", { class: "ic-cover-derive-badge" }, `${ratioGlyphFor(ratioText)} ${ratioText} · ${formatCoverPlatformSummary(activeSlot.platforms)}`),
          el("span", { class: "muted", style: { fontSize: "12px" } }, "将沿用主封面画风与构图重绘为此比例")
        ),
        el("div", { class: "ic-cover-derive-actions" },
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            onClick: () => runGenerate(activeSlot.id, false, { deriveFromCover: primaryDoneCover }),
          }, `✨ 沿用主封面画风生成 ${ratioText}`),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => pickImageForSlot(activeSlot, { initialTab: "works" }),
          }, "🖼 选图"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => openCoverPlatformsModal(activeSlot),
          }, "🏷 关联平台"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => openSlotPromptDialog(activeSlot),
          }, "调提示词"),
          el("button", {
            type: "button",
            class: "btn btn-sm btn-ghost",
            title: "移除此尺寸封面槽",
            onClick: () => {
              state.slots = state.slots.filter((s) => s.id !== activeSlot.id);
              activeCoverSlotId = "";
              renderFlow();
              syncBottomBar();
              session.persist();
              persistArticleMeta();
            },
          }, "× 移除")
        ),
        activeSlot.error ? el("div", { class: "badge badge-err" }, activeSlot.error) : null
      );
    } else {
      stageNode = renderSlotCard(activeSlot, 0, "固定在文章开头");
    }

    return el("section", { class: "ic-cover-deck", dataset: { role: "cover-deck" } },
      deckBar,
      stageNode
    );
  }

  function renderSlotCard(sl, inlineNo, anchorDesc, isOrphan = false) {
    if (!sl.id) sl.id = randomId();
    if (!Array.isArray(sl.variants)) sl.variants = sl.imagePath ? [sl.imagePath] : [];
    else if (sl.imagePath && !sl.variants.includes(sl.imagePath)) sl.variants.unshift(sl.imagePath);

    const isCover = sl.role === "cover";
    const activeStatus = slotActiveStatus(sl.id);
    const isGenerating = Boolean(activeStatus);
    const status = activeStatus === "running"
      ? "generating"
      : (activeStatus === "queued" ? "queued" : (sl.imagePath ? "done" : (sl.error ? "error" : "idle")));
    const statusLabel = { generating: "生成中…", queued: "排队中…", done: "✓ 已完成", error: "! 生成失败", idle: "待生成" }[status];

    const ratioText = sl.ratio || (isCover ? state.coverRatio : state.inlineRatio);
    const layoutObj = layouts.find((l) => resourceId(l) === sl.layout);
    const specMeta = `${ratioText}${layoutObj ? ` · ${layoutObj.id} ${layoutObj.name}` : ""}`;

    // Completed cover renders as a crisp, editorial Cover Banner instead of a heavy AI slot form (#282).
    if (isCover && sl.imagePath && !isGenerating) {
      return el("section", { class: "ic-art-cover-banner", dataset: { role: "cover", status: "done" } },
        el("div", {
          class: "ic-art-cover-banner-stage",
          style: { aspectRatio: ratioToCss(ratioText) },
          title: "点击查看大图",
          onClick: () => openLightbox(sl.imagePath, sl.title || state.title || "文章封面"),
        },
          (() => {
            const cImg = el("img", { src: localImg(sl.imagePath), alt: sl.title || state.title || "文章封面", "data-local-fallback": "1" });
            cImg.addEventListener("error", () => {
              cImg.replaceWith(el("div", { class: "muted", style: { display: "grid", placeItems: "center", width: "100%", height: "100%", fontSize: "12px" } }, "本地封面图已移动或删除"));
            });
            return cImg;
          })(),
          el("span", { class: "ic-art-cover-pill" }, `文章封面 · ${ratioText}`),
          el("div", {
            class: "ic-art-cover-actions",
            onClick: (ev) => ev.stopPropagation(),
          },
            el("button", {
              type: "button",
              class: "ic-art-cover-act",
              title: "从作品库、图库或本地换一张封面",
              onClick: () => pickImageForSlot(sl, { initialTab: "works" }),
            }, "🖼 换封面"),
            el("button", {
              type: "button",
              class: "ic-art-cover-act",
              title: "按当前参数用 AI 重新绘制封面",
              onClick: () => runGenerate(sl.id, false),
            }, "✨ AI 重绘"),
            el("button", {
              type: "button",
              class: "ic-art-cover-act",
              title: "调整封面提示词、比例或切换历史版本",
              onClick: () => openSlotPromptDialog(sl),
            }, sl.variants.length > 1 ? `调参数 (${sl.variants.length})` : "调参数"),
            el("button", {
              type: "button",
              class: "ic-art-cover-act is-danger",
              title: "移除文章封面",
              onClick: () => {
                state.slots = state.slots.filter((s) => s.id !== sl.id);
                renderFlow();
                renderPreviewStage();
                syncBottomBar();
                session.persist();
                persistArticleMeta();
              },
            }, "× 移除")
          )
        )
      );
    }

    const mediaBox = el("div", {
      class: (isCover ? "ic-art-cover-box" : "ic-art-thumb-box") + (sl.imagePath ? " has-image" : " is-empty"),
      style: { aspectRatio: ratioToCss(ratioText) },
      title: sl.imagePath ? "点击查看大图" : "点击编辑配图主题或生成",
      onClick: () => (sl.imagePath ? openLightbox(sl.imagePath, sl.title || "配图") : openSlotPromptDialog(sl)),
    },
    sl.imagePath
      ? (() => {
          const sImg = el("img", { src: localImg(sl.imagePath), alt: sl.title || "配图", "data-local-fallback": "1" });
          sImg.addEventListener("error", () => {
            sImg.replaceWith(el("div", { class: "muted", style: { display: "grid", placeItems: "center", width: "100%", height: "100%", fontSize: "11.5px", padding: "8px", textAlign: "center" } }, "本地配图已移动或删除"));
          });
          return sImg;
        })()
      : el("div", { class: "col", style: { alignItems: "center", gap: "4px", padding: "10px", textAlign: "center" } },
          el("span", { style: { fontSize: "20px", opacity: "0.45", color: "var(--accent)" } }, status === "generating" ? "⏳" : (status === "queued" ? "🕒" : "🖼")),
          el("span", { class: "muted", style: { fontSize: "11px" } }, status === "generating" ? "正在绘制…" : (status === "queued" ? "排队等待空位…" : `${ratioText} · 点击设提示词`))
        )
    );

    const cardHead = el("div", { class: "ic-art-card-head" },
      el("div", { class: "row" },
        el("span", { class: "ic-art-chip-role", dataset: { role: isCover ? "cover" : "inline" } }, isCover ? "封面" : `插图 ${inlineNo}`),
        el("span", { class: "badge" + (status === "done" ? " badge-ok" : (status === "error" ? " badge-err" : "")) }, statusLabel),
        el("span", { class: "muted", style: { fontSize: "11.5px" } }, specMeta)
      ),
      el("div", { class: "row" },
        !isCover && sl.imagePath && !isGenerating
          ? el("button", {
              type: "button",
              class: "btn btn-sm btn-primary",
              title: "将这张 AI 配图保存到文章 assets 目录并转为正文 Markdown 图片",
              onClick: () => embedSlotToMarkdown(sl),
            }, "📝 嵌入正文")
          : null,
        el("button", {
          type: "button",
          class: "btn btn-sm",
          title: "从参考图弹窗（本地上传/资产库/作品/灵感库）直接选图",
          onClick: () => pickImageForSlot(sl, { initialTab: "works" }),
        }, sl.imagePath ? "🖼 换图" : "🖼 选图"),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          disabled: isGenerating,
          onClick: () => runGenerate(sl.id, false),
        }, sl.imagePath ? "重新生成" : "生成"),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => openSlotPromptDialog(sl),
        }, "调提示词"),
        sl.variants.length > 1
          ? el("button", { type: "button", class: "btn btn-sm", onClick: () => openSlotPromptDialog(sl) }, `版本对比 (${sl.variants.length})`)
          : null,
        el("button", {
          type: "button",
          class: "btn btn-sm btn-danger",
          title: "删除配图位",
          onClick: () => {
            state.slots = state.slots.filter((s) => s.id !== sl.id);
            renderFlow();
            syncBottomBar();
            session.persist();
            persistArticleMeta();
          },
        }, "🗑")
      )
    );

    const metaCol = el("div", { class: "col", style: { gap: "5px", minWidth: "0" } },
      !isCover ? el("div", { class: "row" },
        el("span", { class: "muted", style: { fontSize: "11.5px" } }, anchorDesc),
        isOrphan ? el("span", { class: "badge badge-warn" }, "待重新定位") : null
      ) : null,
      el("div", { style: { fontSize: "13px", lineHeight: "1.5" } },
        el("strong", { style: { color: "var(--ink-muted)" } }, "主题："),
        el("span", null, sl.theme || "未指定主题（点击「调提示词」编辑）")
      ),
      sl.error ? el("div", { class: "badge badge-err" }, sl.error) : null
    );

    return el("section", { class: "ic-art-card", dataset: { status, role: sl.role || "inline" } },
      cardHead,
      isCover
        ? el("div", { class: "col", style: { gap: "10px" } }, mediaBox, metaCol)
        : el("div", { class: "ic-art-inline-grid" }, mediaBox, metaCol)
    );
  }

  function renderFlow() {
    syncTitleHeaderVisibility();
    linksCtrl.renderPaperLinksBar(paperLinksBar);
    liveEditor.render(flowBox);
  }

  function renderPreviewStage() {
    typesetCtrl.render(typesetStageBox);
    typesetCtrl.renderAiPanel(typesetAiPaneBody);
  }

  /** Enter typesetting preview mode and expand the AI typesetting assistant drawer while auto-collapsing the left vault file tree (#455, #987). */
  function enterPreviewMode() {
    if (state.viewMode !== "preview") {
      sidebarBeforePreview = Boolean(state.sidebarCollapsed);
      state.sidebarCollapsed = true;
    }
    state.viewMode = "preview";
    state.graphFullscreen = false;
    state.rightDrawerTab = "ai";
    state.aiDrawerOpen = true;
    renderStageMode();
    session.persist();
  }

  function renderStageMode() {
    const active = Boolean(state.editorActive);
    const isGraph = active && state.viewMode === "graph";
    const isPreview = active && state.viewMode === "preview";
    if (wasPreviewMode && !isPreview && sidebarBeforePreview !== null) {
      state.sidebarCollapsed = sidebarBeforePreview;
      sidebarBeforePreview = null;
    }
    wasPreviewMode = isPreview;
    const isAsset = active && state.viewMode === "asset";
    const isNovelBook = active && state.viewMode === "novel-book";
    const isSpatialStage = isGraph || isPreview || isAsset || isNovelBook;
    const isFocusFs = isGraph && Boolean(state.graphFullscreen);

    const hideSidebar = Boolean(state.sidebarCollapsed) || isFocusFs;
    sidebar.classList.toggle("hidden", hideSidebar);
    sidebarResizer.classList.toggle("hidden", hideSidebar);
    sidebarToggleBtn.classList.toggle("hidden", false);
    graphSwitchBtn.classList.toggle("hidden", false);
    drawerTabLinksBtn.classList.toggle("hidden", false);
    paperLinksBar.classList.toggle("hidden", false);
    sidebarToggleBtn.classList.toggle("is-active", Boolean(state.sidebarCollapsed));
    sidebarToggleBtn.title = state.sidebarCollapsed ? "展开左侧文档目录 (Ctrl+\\)" : "折叠左侧文档目录 (Ctrl+\\)";

    topbar.classList.toggle("hidden", !active || isFocusFs);
    bottombar.classList.toggle("hidden", !active || isSpatialStage);
    welcomeBox.classList.toggle("hidden", active);

    if (!active) {
      if (graphMounted) { linksCtrl.destroyWorkspaceGraph(); graphMounted = false; }
      if (assetMountedPath) { clear(assetStageBox); assetMountedPath = ""; }
      if (novelBookMountedDir) { clear(novelBookStageBox); novelBookMountedDir = ""; }
      openTabsBar.classList.add("hidden");
      graphStageBox.classList.add("hidden");
      typesetStageBox.classList.add("hidden");
      assetStageBox.classList.add("hidden");
      novelBookStageBox.classList.add("hidden");
      scrollArea.classList.remove("hidden");
      paperSheet.classList.add("hidden");
      diffReviewBox.classList.add("hidden");
      previewStageBox.classList.add("hidden");
      aiDrawer.classList.add("hidden");
      drawerResizer.classList.add("hidden");
      copilotBackdrop.classList.add("hidden");
      liveEditor.setTocVisible(false);
      closeSelectionBubble();
      renderWelcome();
      return;
    }

    syncTopbarBreadcrumb();
    const isLive = state.viewMode === "live";
    const isEditor = isLive;
    const isReviewing = isEditor && Boolean(activeDiffReview);
    const drawerOpen = Boolean(state.aiDrawerOpen) && !isFocusFs;

    liveSwitchBtn.classList.toggle("is-active", isLive);
    previewSwitchBtn.classList.toggle("is-active", isPreview);
    graphSwitchBtn.classList.toggle("is-active", isGraph);
    liveEditor.setTocVisible(isLive && !isReviewing);

    toolsGroup.classList.toggle("hidden", !isEditor || isReviewing);
    turnComicTopBtn.classList.toggle("hidden", !isEditor || isReviewing || isNovelBook);
    scrollArea.classList.toggle("hidden", isSpatialStage);
    graphStageBox.classList.toggle("hidden", !isGraph);
    typesetStageBox.classList.toggle("hidden", !isPreview);
    assetStageBox.classList.toggle("hidden", !isAsset);
    novelBookStageBox.classList.toggle("hidden", !isNovelBook);
    paperSheet.classList.toggle("hidden", !isEditor || isReviewing);
    diffReviewBox.classList.toggle("hidden", !isReviewing);
    previewStageBox.classList.add("hidden");

    if (isNovelBook && state.activeFile) {
      const bDir = parentDirOf(state.activeFile);
      if (bDir && novelBookMountedDir !== bDir) {
        novelBookMountedDir = bDir;
        void renderNovelBookDashboard(novelBookStageBox, {
          bookDir: bDir,
          ctx,
          styles,
          onOpenChapter: (p) => void openVaultFile(p),
          onViewSource: () => {
            state.viewMode = "live";
            novelBookMountedDir = "";
            renderStageMode();
          },
          onTreeChanged: () => void refreshVaultTree(),
        });
      }
    } else if (novelBookMountedDir) {
      clear(novelBookStageBox);
      novelBookMountedDir = "";
    }

    if (isAsset) {
      if (activeAssetPreview && assetMountedPath !== activeAssetPreview.path) {
        assetMountedPath = activeAssetPreview.path;
        renderAssetViewer(assetStageBox, activeAssetPreview, {
          onCopyEmbed: (pv) => {
            const leaf = pv.name || pv.path.split("/").pop() || pv.path;
            navigator.clipboard?.writeText(`![[${leaf}]]`).catch(() => {});
            inkFeedback("已复制图片引用", { icon: "copy" });
          },
          onOpenExternal: (p) => openVaultExternal(p),
          onReveal: (p) => revealVaultPath(p),
        });
      }
    } else if (assetMountedPath) {
      clear(assetStageBox);
      assetMountedPath = "";
    }

    if (isGraph) {
      if (!graphMounted) {
        graphMounted = true;
        linksCtrl.renderWorkspaceGraph(graphStageBox);
      }
    } else if (graphMounted) {
      linksCtrl.destroyWorkspaceGraph();
      graphMounted = false;
    }

    aiDrawer.classList.toggle("hidden", !drawerOpen);
    drawerResizer.classList.toggle("hidden", !drawerOpen);
    copilotBackdrop.classList.toggle("hidden", !drawerOpen);
    const tab = state.rightDrawerTab || "ai";
    drawerTabAiBtn.textContent = isPreview ? "✨ AI 排版" : "✨ AI 助手";
    drawerTabAiBtn.classList.toggle("is-active", tab === "ai");
    drawerTabLinksBtn.classList.toggle("is-active", tab === "links");
    aiPaneBody.classList.toggle("hidden", tab !== "ai" || isPreview);
    typesetAiPaneBody.classList.toggle("hidden", tab !== "ai" || !isPreview);
    linksPaneBody.classList.toggle("hidden", tab !== "links");
    if (drawerOpen && tab === "ai" && !isPreview) {
      renderCopilotPanel();
    }
    if (isReviewing) renderInlineDiffReview();
    else if (isPreview) renderPreviewStage();
  }

  function renderAll({ skipSidebarRebuild = false } = {}) {
    if (skipSidebarRebuild) syncSidebarActiveState();
    else renderSidebar();
    syncBottomBar();
    renderRecommendedStyles();
    renderBatchSummary();
    renderFlow();
    renderStageMode();
  }

  function openMoreSettingsModal() {
    let prevStyle = state.style;
    const ctrl = recipeControls(state, { styles, colors, tones, layouts }, () => {
      if (state.style !== prevStyle) {
        state.styleAuto = !state.style;
        prevStyle = state.style;
      }
      syncBottomBar();
      renderRecommendedStyles();
      session.persist();
    }, { article: true, hasDefaultStyle: false });
    const cRatio = ratioControl("封面比例", state.coverRatio, (v) => { state.coverRatio = v; syncBottomBar(); });
    const iRatio = ratioControl("章节插图比例", state.inlineRatio, (v) => { state.inlineRatio = v; syncBottomBar(); });
    const resCtrl = choices("清晰度", [["1k", "1K"], ["2k", "2K"], ["4k", "4K"]], state.resolution, (v) => { state.resolution = v; }, { inline: true });
    const coverChk = el("input", { type: "checkbox", checked: state.includeCover !== false });
    coverChk.addEventListener("change", () => { state.includeCover = coverChk.checked; });

    const body = el("div", { class: "col", style: { gap: "14px" } },
      ctrl.node,
      cRatio,
      iRatio,
      resCtrl,
      el("label", { class: "row", style: { cursor: "pointer" } }, coverChk, el("span", null, "AI 规划包含文章封面"))
    );
    showModal("文章配图参数设置", body, [
      el("button", {
        type: "button",
        class: "btn btn-primary",
        onClick: () => {
          if (!cRatio.validate() || !iRatio.validate()) return;
          closeModal();
          syncBottomBar();
          session.persist();
        },
      }, "完成"),
    ]);
  }

  async function openArticlePublishModal(pubOpts = {}) {
    if (!state.content.trim() && !state.title.trim()) {
      toast("请先输入或打开一篇文章");
      return;
    }
    // Collect generated cover & inline slot images, plus any local markdown image links.
    const media = [];
    const seenPaths = new Set();
    let mdWithSlots = state.content || "";
    const doneSlots = (state.slots || []).filter((sl) => Boolean(sl.imagePath));
    doneSlots.forEach((sl) => {
      if (seenPaths.has(sl.imagePath)) return;
      seenPaths.add(sl.imagePath);
      const idx = media.length;
      const placeholder = `local://${idx}`;
      media.push({
        path: sl.imagePath,
        role: sl.role === "cover" ? "cover" : "inline",
        filename: String(sl.imagePath).split(/[\\/]/).pop() || `slot_${idx}.png`,
        placeholder,
        ...(sl.role === "cover" ? {
          ratio: sl.ratio || state.coverRatio || "2.35:1",
          platforms: inferDefaultPlatformsForCover(sl),
        } : {}),
      });
      if (sl.role !== "cover" && sl.anchor && mdWithSlots.includes(sl.anchor)) {
        const pos = mdWithSlots.indexOf(sl.anchor) + sl.anchor.length;
        const nextNl = mdWithSlots.indexOf("\n", pos);
        const insertAt = nextNl >= 0 ? nextNl : mdWithSlots.length;
        mdWithSlots = mdWithSlots.slice(0, insertAt) + `\n\n![${sl.title || "配图"}](${placeholder})\n` + mdWithSlots.slice(insertAt);
      }
    });
    // Also detect already-embedded local markdown images (![alt](path)) and Obsidian image embeds (![[img.png]])
    // using the same /files/vault-asset?path=...&from=... resolution as preview (#282, #478).
    const activeFileRel = String(state.activeFile || "").trim();
    const registerLocalMediaTarget = (rawTarget) => {
      let cleanPath = String(rawTarget || "").trim().replace(/^<|>$/g, "");
      if (!cleanPath || cleanPath.startsWith("local://") || /^https?:\/\//i.test(cleanPath) || cleanPath.startsWith("data:")) {
        return null;
      }
      let filename = "";
      if (!cleanPath.startsWith("/files/") && !/^[a-zA-Z]:[\\/]/.test(cleanPath) && !cleanPath.startsWith("/")) {
        let decoded = cleanPath;
        try { decoded = decodeURIComponent(cleanPath); } catch {}
        const noFrag = decoded.split(/[|#?]/)[0].trim();
        filename = noFrag.split(/[\\/]/).pop() || "";
        const q = new URLSearchParams({ path: decoded });
        if (activeFileRel) q.set("from", activeFileRel);
        cleanPath = `/files/vault-asset?${q.toString()}`;
      } else {
        let baseSrc = cleanPath;
        if (cleanPath.startsWith("/files/")) {
          try {
            const u = new URL(cleanPath, window.location.origin);
            baseSrc = u.searchParams.get("path") || cleanPath;
          } catch {}
        }
        filename = String(baseSrc).split(/[|#?]/)[0].split(/[\\/]/).pop() || "";
      }
      let idx = media.findIndex((m) => m.path === cleanPath);
      if (idx < 0) {
        idx = media.length;
        media.push({
          path: cleanPath,
          role: idx === 0 ? "cover" : "inline",
          filename: filename || `img_${idx}.png`,
          placeholder: `local://${idx}`,
        });
      }
      return idx;
    };
    mdWithSlots = mdWithSlots.replace(/!\[([^\]]*)\]\(([^)]+)\)/g, (full, alt, rawTarget) => {
      const idx = registerLocalMediaTarget(rawTarget);
      return idx === null ? full : `![${alt}](local://${idx})`;
    });
    mdWithSlots = mdWithSlots.replace(/!\[\[([^\]]+)\]\]/g, (full, inner) => {
      const raw = String(inner || "").trim();
      const targetPart = raw.split("|")[0].split("#")[0].trim();
      if (!/\.(png|jpe?g|webp|gif|bmp|avif)$/i.test(targetPart)) return full;
      const idx = registerLocalMediaTarget(targetPart);
      if (idx === null) return full;
      const alt = targetPart.split(/[\\/]/).pop() || "配图";
      return `![${alt}](local://${idx})`;
    });

    const tsCfg = typesetCtrl.getConfig();
    const aiHtmlMeta = typesetCtrl.getAiHtmlMeta();
    await openPublishModal({
      source: "article",
      activeFile: state.activeFile || "",
      draftKey: state.activeFile || "",
      title: state.title || "未命名文章",
      markdown: mdWithSlots,
      plainText: state.content || "",
      media,
      hasCover: doneSlots.some((sl) => sl.role === "cover"),
      onAddCover: () => {
        state.viewMode = lastEditorViewMode || "live";
        renderStageMode();
        openInsertImagePicker(null, "cover", "works");
      },
      onApplyHumanized: (nextMd) => {
        if (typeof nextMd !== "string" || !nextMd.trim()) return;
        state.content = nextMd;
        liveEditor?.setValue?.(nextMd);
        if (typeof scheduleAutoSave === "function") scheduleAutoSave();
      },
      defaultTargets: ["handraw_web", "weixin", "x_article"],
      wechatTypeset: {
        defaultThemeId: pubOpts?.themeId || tsCfg.themeId,
        preferAiHtml: Boolean(pubOpts?.preferAiHtml),
        aiHtmlMeta,
      },
      buildWechatHtml: ({ mode, themeId, markdownOverride } = {}) => typesetCtrl.buildPublishHtml({
        markdown: markdownOverride || mdWithSlots,
        title: state.title || "未命名文章",
        activeFile: state.activeFile || "",
        media,
        mode,
        themeId,
      }),
      buildWechatPreviewHtml: ({ mode, themeId } = {}) => typesetCtrl.buildPreviewHtml({
        mode,
        themeId,
      }),
      onThemeChange: (themeId) => {
        typesetCtrl.setTheme(themeId);
        if (state.viewMode === "preview") {
          renderPreviewStage();
        }
      },
      onOpenTypeset: () => enterPreviewMode(),
    });
  }

  function openExportModal() {
    const hasDoneImgs = state.slots.some((sl) => Boolean(sl.imagePath));
    showModal("导出与写回 Markdown",
      el("div", { class: "col", style: { gap: "10px" } },
        el("p", { class: "muted", style: { margin: "0" } }, "选择将文章与已生成的本地配图写回本地 Markdown 或导出为其他格式："),
        state.activeFile
          ? el("button", {
              type: "button",
              class: "btn btn-primary",
              disabled: !hasDoneImgs,
              onClick: async () => {
                await saveVaultFile(true);
                closeModal();
              },
            }, hasDoneImgs ? "📝 将已生成配图写入当前 MD（适配 Obsidian）" : "📝 写入当前 MD（尚无已生成配图）")
          : null,
        el("button", { type: "button", class: "btn" + (!state.activeFile ? " btn-primary" : ""), onClick: async () => { await doExport("wechat_html", true); closeModal(); } }, "📋 复制公众号 HTML（含图链接）"),
        el("button", { type: "button", class: "btn", onClick: async () => { await doExport("markdown_zip", false); closeModal(); } }, "📦 导出 Markdown + 配图 ZIP 包"),
        el("button", { type: "button", class: "btn", onClick: async () => { await doExport("images_zip", false); closeModal(); } }, "🖼 仅导出全部配图 ZIP 包")
      ),
      [el("button", { type: "button", class: "btn", onClick: closeModal }, "关闭")]
    );
  }

  function openURLImportDialog() {
    const urlIn = el("input", { class: "input", type: "url", placeholder: "https://mp.weixin.qq.com/s/... 或任意文章链接" });
    const fetchBtn = el("button", {
      type: "button",
      class: "btn btn-primary",
      onClick: async () => {
        const rawUrl = urlIn.value.trim();
        if (!rawUrl) return toast("请输入文章链接");
        fetchBtn.disabled = true;
        fetchBtn.textContent = "抓取中…";
        try {
          if (state.dirty && !(await flushAutoSave())) {
            fetchBtn.disabled = false;
            fetchBtn.textContent = "抓取";
            return;
          }
          const res = await api("POST", "/api/article/import", { url: rawUrl });
          state.activeFile = "";
          state.docId = "";
          state.editorActive = true;
          state.viewMode = lastEditorViewMode || "live";
          if (res.title) state.title = res.title;
          state.content = res.content || "";
          state.slots = [];
          markDirty();
          liveEditor.resetEditing();
          closeModal();
          renderAll();
          session.persist();
          const imgSaved = Number(res.localizedImages || 0);
          toast(imgSaved > 0
            ? `已抓取网页正文与 ${imgSaved} 张配图，将自动保存到本地 Markdown`
            : "已抓取网页正文，将自动保存到本地 Markdown");
        } catch (e) {
          toast(e.message);
          fetchBtn.disabled = false;
          fetchBtn.textContent = "抓取";
        }
      },
    }, "抓取");
    showModal("抓取网页文章正文", el("div", { class: "field" }, el("label", null, "文章 URL（仅支持 http/https）"), urlIn), [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
      fetchBtn,
    ]);
  }

  async function planArticle(planScope = "both") {
    if (planning) return;
    if (!state.content.trim()) {
      toast("请先输入或导入文章正文");
      return;
    }
    if (!validRatio(state.coverRatio) || !validRatio(state.inlineRatio)) {
      toast("请检查封面与插图比例格式");
      return;
    }
    const scope = (planScope === "cover" || planScope === "inline") ? planScope : "both";
    const wantCover = scope !== "inline";
    const scopeText = scope === "cover" ? "封面" : (scope === "inline" ? "正文插图" : "封面与插图");
    planning = true;
    planBtn.disabled = true;
    closePlanMenu();
    const prevPlanText = planBtn.textContent;
    planBtn.textContent = scope === "cover" ? "⏳ 规划封面…" : (scope === "inline" ? "⏳ 规划插图…" : "⏳ AI 规划中…");
    planNotice.textContent = `正在调用 AI 分析文章并规划${scopeText}方案…`;
    const request = {
      title: state.title,
      content: state.content,
      styleId: state.style,
      coverRatio: state.coverRatio,
      inlineRatio: state.inlineRatio,
      includeCover: wantCover,
      planScope: scope,
      modelRef: modRes.sceneModels?.articlePlan || "",
      ...(Array.isArray(state.aiSkillIds) && state.aiSkillIds.length ? { skillIds: state.aiSkillIds } : {}),
    };
    try {
      const res = await api("POST", "/api/article/plan", request);
      if (request.content !== state.content || request.title !== state.title) {
        planNotice.textContent = "文章已修改，请按当前正文重新规划。";
        return;
      }
      const fresh = (res.slots || []).map((sl) => ({ ...sl, id: randomId(), imagePath: "", variants: [], selected: true }));
      const viaModel = res.model ? `（${res.model}）` : (res.source === "harness" ? "（本地写作助手）" : (res.source === "site" ? "（官方智能文字服务）" : (res.source === "provider" ? "（自定义文本模型）" : "")));
      const noticeMsg = res.source === "local"
        ? (res.fallbackReason
            ? `AI 规划暂不可用（${res.fallbackReason}），已降级为本地规则模板。`
            : "已使用本地规则模板（未调用 AI，可登录账号或在底部选择文本模型后重试）。")
        : (scope === "cover"
            ? `AI 封面规划完成${viaModel}，已生成封面提示词（含主标题）。`
            : `AI ${scopeText}规划完成${viaModel}，已生成 ${fresh.length} 个配图位。`);
      const apply = () => {
        const used = new Set();
        const merged = fresh.map((sl) => {
          const matches = state.slots.filter((old) => !used.has(old.id) && old.role === sl.role && (sl.role === "cover" || (sl.anchor && old.anchor === sl.anchor)));
          if (matches.length !== 1) return sl;
          const old = matches[0];
          used.add(old.id);
          // Preserve already-generated images; refresh prompt/spec when the slot has no image yet (#278).
          if (old.imagePath) return old;
          return {
            ...old,
            title: sl.title || old.title,
            theme: sl.theme,
            layout: sl.layout !== undefined ? sl.layout : old.layout,
            ratio: sl.ratio || old.ratio,
            anchor: sl.role === "cover" ? "" : (sl.anchor || old.anchor),
            error: "",
          };
        });
        const untouched = state.slots.filter((sl) => !used.has(sl.id));
        const combined = [...merged, ...untouched];
        // Keep cover slot first for clear reading order.
        state.slots = [
          ...combined.filter((sl) => sl.role === "cover"),
          ...combined.filter((sl) => sl.role !== "cover"),
        ];
        state.recommendedStyles = res.recommendedStyles || [];
        state.recommendedStyleDetails = Array.isArray(res.recommendedStyleDetails) ? res.recommendedStyleDetails : [];
        let styleAutoNote = "";
        if ((!state.style || state.styleAuto) && state.recommendedStyles.length > 0) {
          const topId = state.recommendedStyles[0];
          state.style = topId;
          state.styleAuto = true;
          const topObj = styles.find((x) => x.number === topId);
          const topDet = state.recommendedStyleDetails.find((d) => String(d?.id || "").toUpperCase() === String(topId || "").toUpperCase());
          const topLabel = topObj ? `${topId} ${resourceName(topObj)}` : (topDet?.name ? `${topId} ${topDet.name}` : topId);
          styleAutoNote = `，已按文章内容推荐画风：${topLabel}`;
        }
        planNotice.textContent = noticeMsg + styleAutoNote;
        toast(res.source === "local"
          ? `AI 暂不可用，已降级为本地模板规划${styleAutoNote}`
          : `AI ${scopeText}规划完成${viaModel}${styleAutoNote}`);
        renderAll();
        session.persist();
        persistArticleMeta();
      };
      const hasConflict = state.slots.some((sl) => (scope === "cover" ? sl.role === "cover" : (scope === "inline" ? sl.role !== "cover" : true)));
      if (hasConflict) {
        showModal(`更新${scopeText}规划`, el("div", { class: "col" },
          el("p", { class: "muted", style: { margin: 0, fontSize: "12.5px" } }, noticeMsg),
          el("p", null, "已有成图的图位保留原图，未出图的匹配图位将刷新为新提示词；其他类型图位保持不变。"),
          ...fresh.map((sl) => el("p", null, `${sl.role === "cover" ? "封面" : "正文"}：${sl.theme}`))
        ), [
          el("button", { type: "button", class: "btn", onClick: closeModal }, "保留当前规划"),
          el("button", { type: "button", class: "btn btn-primary", onClick: () => { closeModal(); apply(); } }, "更新规划"),
        ]);
        planNotice.textContent = "新规划已就绪，等待应用。";
      } else apply();
    } catch (e) {
      planNotice.textContent = e.message;
      toast(e.message || "AI 规划配图失败");
    } finally {
      planning = false;
      planBtn.disabled = false;
      planBtn.textContent = prevPlanText;
    }
  }

  async function runGenerate(target, confirmed, genOpts = null) {
    if (state.fusion && (!state.style || !state.style2)) {
      toast("双画风融合请先在「⚙ 配图参数」中选择角色与场景画风");
      return;
    }
    const single = typeof target === "string";
    let slots = [];
    if (single) {
      const targetSlot = state.slots.find((sl) => sl.id === target);
      if (!targetSlot) return;
      if (isSlotGenerating(targetSlot.id)) {
        toast("该配图位正在生成中，请稍候");
        return;
      }
      slots = [targetSlot];
    } else if (target === true) {
      slots = state.slots.filter((sl) => sl.role === "cover" && !sl.imagePath && !isSlotGenerating(sl.id)).slice(0, 1);
      if (!slots.length) {
        const coverBusy = state.slots.some((sl) => sl.role === "cover" && isSlotGenerating(sl.id));
        toast(coverBusy ? "封面正在生成中，请稍候" : "没有待生成的封面，请先规划或添加封面");
        return;
      }
    } else {
      slots = state.slots.filter((sl) => sl.selected !== false && !sl.imagePath && !isSlotGenerating(sl.id));
      if (!slots.length) {
        const anyBusy = state.slots.some((sl) => isSlotGenerating(sl.id));
        toast(anyBusy ? "全部待出配图已在并发生成中" : "没有待生成的配图");
        return;
      }
    }
    if (slots.some((sl) => !sl.theme?.trim())) {
      toast("请先点击「调提示词」为待生成配图填写主题");
      return;
    }
    if (slots.some((sl) => sl.role !== "cover" && (!sl.anchor || !state.content.includes(sl.anchor)))) {
      toast("部分正文插图尚未匹配到正文段落，请点「调提示词」选择插入段落");
      return;
    }
    if (!state.style) {
      let pickedStyle = (state.recommendedStyles || [])[0] || "";
      if (!pickedStyle) {
        try {
          const recRes = await api("POST", "/api/article/recommend-styles", {
            title: state.title || "",
            content: state.content || "",
            theme: slots[0]?.theme || "",
          });
          if (Array.isArray(recRes?.recommendedStyles) && recRes.recommendedStyles.length) {
            state.recommendedStyles = recRes.recommendedStyles;
            state.recommendedStyleDetails = Array.isArray(recRes.recommendedStyleDetails) ? recRes.recommendedStyleDetails : [];
            pickedStyle = recRes.recommendedStyles[0];
          }
        } catch {}
      }
      state.style = pickedStyle || defaultFreeStyleCode(styles);
      state.styleAuto = true;
      syncBottomBar();
      renderRecommendedStyles();
      session.persist();
      persistArticleMeta();
      const autoObj = styles.find((x) => x.number === state.style);
      toast(`未手动选画风，已按文章内容自动推荐：${state.style}${autoObj ? ` ${resourceName(autoObj)}` : ""}`);
    }
    const baseExtra = extraInstructions(state);
    const articleSample = `${state.title || ""}\n${(state.content || "").slice(0, 800)}`;
    const articleHasZh = /[\u3400-\u9fff]/.test(articleSample);
    const tradMatches = (articleSample.match(/[體國學發這時為會實業點萬無與從對進過還關開頭東風長門問間見書車馬鳥魚雲電機應當說語請讓謝買賣貴錢銀鐵鋼銅築護遠來歲經網線繪畫圖寫題]/g) || []).length;
    const simpMatches = (articleSample.match(/[体国学发这时为会实业点万无与从对进过还关开头东风长门问间见书车马鸟鱼云电机应当说语请让谢买卖贵钱银铁钢铜筑护远来岁经网线绘画图写题]/g) || []).length;
    const articleIsTrad = tradMatches >= 3 && tradMatches > simpMatches * 2;
    const genItems = slots.map((sl) => {
      const themeText = sl.theme.trim();
      let itemExtra = baseExtra;
      const needSimplifiedZh = !articleIsTrad && (articleHasZh || /[\u3400-\u9fff]/.test(themeText));
      if (needSimplifiedZh) {
        const combined = `${themeText} ${itemExtra}`;
        if (sl.role === "cover") {
          if (!/严禁.*繁体|禁止.*繁体/.test(combined)) {
            itemExtra = [itemExtra, "封面画面中所有可见文字必须严格使用中国大陆规范简体中文汉字，严禁使用任何繁体字或异体字，主标题醒目突出，严禁擅自翻译成英文或出现任何英文装饰字。"]
              .filter(Boolean)
              .join(" ");
          }
        } else if (state.mode !== "pure-image" || /标题|文字|标注|标签|图文|图解/.test(themeText)) {
          if (!/严禁.*繁体|禁止.*繁体/.test(combined)) {
            itemExtra = [itemExtra, "画面中如出现任何中文文字、标题或标注，必须严格使用中国大陆规范简体中文汉字，严禁使用任何繁体字、异体字或擅自翻译成英文。"]
              .filter(Boolean)
              .join(" ");
          }
        }
      }
      const effLayout = sl.layout || state.layout;
      const isComic = state.mode !== "pure-image" && isComicStoryboardLayout(effLayout, layouts);
      const deriveRefPath = (sl.role === "cover" && genOpts?.deriveFromCover?.imagePath)
        ? String(genOpts.deriveFromCover.imagePath).trim()
        : "";
      if (deriveRefPath) {
        itemExtra = [
          itemExtra,
          `请严格沿用参考封面的整体画风、色彩基调、角色造型与视觉气质，仅按 ${sl.ratio || state.coverRatio} 目标画幅比例重新优雅构图与排版，保持全平台封面风格高度一致。`,
        ].filter(Boolean).join(" ");
      }
      return {
        theme: themeText,
        style: state.style,
        style2: state.fusion ? state.style2 : "",
        layout: effLayout,
        comicNarration: isComic ? (state.comicNarration !== false) : false,
        comicBubble: isComic ? (state.comicBubble !== false) : false,
        color: state.color,
        tone: state.tone,
        mood: state.mood,
        ratio: sl.ratio || (sl.role === "cover" ? state.coverRatio : state.inlineRatio),
        mode: state.mode,
        extra: itemExtra,
        ...(deriveRefPath ? { refs: [deriveRefPath] } : {}),
      };
    });
    if (preflightGeneratePermissions({
      modelRef: state.modelRef,
      items: genItems,
      styles,
      layouts,
      actionLabel: "继续生成",
      onUnlocked: () => runGenerate(target, confirmed),
    })) {
      return;
    }
    const signatures = slots.map(slotSignature);
    slots.forEach((sl) => submittingSlotIds.add(sl.id));
    renderFlow();
    syncBottomBar();
    try {
      const res = await api("POST", "/api/generate", {
        mode: "article",
        title: state.title || "文章配图",
        groupId: state.docId || "",
        groupTitle: state.title || "",
        sourceDocFile: state.activeFile || "",
        modelRef: state.modelRef,
        resolution: state.resolution,
        confirmed,
        items: genItems,
      });
      if (res.needConfirm) {
        showModal("生成费用确认", el("p", null, `本次 ${res.count} 张，预计 ${money(res.totalCents)}，继续生成？`), [
          el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
          el("button", { type: "button", class: "btn btn-primary", onClick: () => { closeModal(); runGenerate(target, true); } }, "确认生成"),
        ]);
        return;
      }
      slots.forEach((sl) => { sl.error = ""; });
      // Keep any still-running concurrent batches and append this new batch (#150)
      const stillActive = (state.activeRuns || []).filter((entry) => isRunActive(entry?.run));
      const newEntry = {
        run: { ...res.run, images: res.images },
        slotMap: slots.map((sl, i) => ({ id: sl.id, signature: signatures[i] })),
      };
      state.activeRuns = [...stillActive, newEntry];
      const totalActive = state.activeRuns
        .flatMap((e) => e.run?.images || [])
        .filter((im) => im.status === "queued" || im.status === "running").length;
      planNotice.textContent = totalActive > slots.length
        ? `已并发提交 ${slots.length} 张配图（当前共 ${totalActive} 张生成中），完成后自动插入正文。`
        : `已提交 ${slots.length} 张配图，完成后自动插入正文。`;
      session.persist();
      syncActiveRunsPoller();
      // Catch any fast SSE "running"/"done" event that fired before POST /api/generate resolved (#515).
      setTimeout(() => {
        if (!articleDisposed && root.isConnected && hasAnyActiveRuns()) {
          void refreshRun(newEntry.run.id);
        }
      }, 450);
    } catch (e) {
      if (!maybeHandleGenerationPermissionError(e, {
        styles,
        layouts,
        resolution: state.resolution,
        actionLabel: "继续生成",
        onRetry: () => runGenerate(target, confirmed),
        onSwitchTo1k: () => {
          state.resolution = "1k";
          syncBottomBar();
          session.persist();
          runGenerate(target, false);
        },
      })) {
        toast(e.message);
      }
    } finally {
      slots.forEach((sl) => submittingSlotIds.delete(sl.id));
      renderBatchSummary();
      renderFlow();
      syncBottomBar();
    }
  }

  async function doExport(format, copyToClipboard) {
    if (state.slots.some((sl) => sl.imagePath && sl.role !== "cover" && (!sl.anchor || !state.content.includes(sl.anchor)))) {
      toast("已有配图需要重新定位，请先点击「调提示词」重新选择正文段落");
      return;
    }
    try {
      const res = await api("POST", "/api/article/export", {
        title: state.title,
        content: state.content,
        format,
        slots: state.slots.map((s) => ({ role: s.role, anchor: s.anchor, title: s.title, imagePath: s.imagePath || "" })),
      });
      if (copyToClipboard && res.html) {
        try { await navigator.clipboard.writeText(res.html); } catch {}
        inkFeedback("已复制公众号 HTML", { icon: "copy", tone: "seal" });
      } else {
        toast("已导出到：" + res.path);
      }
    } catch (e) {
      toast(e.message);
    }
  }

  async function persistCurrentArticle({ silent = false, embedImages = false } = {}) {
    if (!state.editorActive) return true;
    const run = async () => {
      if (!state.editorActive) return true;
      if (!embedImages && !state.dirty && silent) return true;
      clearAutoSaveTimer();
      const snapRev = editRevision;
      const snapActiveFile = state.activeFile || "";
      const snapDocId = state.docId || "";
      const snapTitle = state.title || "";
      const snapContent = state.content || "";
      const isVaultMode = Boolean(snapActiveFile || !snapDocId);

      autoSaveStatus = "saving";
      if (!articleDisposed) syncTopbarBreadcrumb();

      try {
        if (isVaultMode) {
          const targetPath = snapActiveFile || resolveNewAutoSavePath(snapTitle);
          const res = await api("PUT", "/api/article/vault/file", {
            path: targetPath,
            title: snapTitle,
            content: snapContent,
            embedImages,
            slots: (state.slots || []).map((s) => ({
              role: s.role,
              anchor: s.anchor,
              title: s.title,
              imagePath: s.imagePath || "",
            })),
            meta: buildArticleMetaPayload(),
          });
          const stillSameDoc = state.activeFile === snapActiveFile && state.docId === snapDocId;
          if (stillSameDoc) {
            state.activeFile = res.path;
            ensureOpenTab(res.path);
            if (editRevision === snapRev) {
              state.dirty = false;
              keepaliveSentRevision = snapRev;
            }
            if (embedImages && res.content && editRevision === snapRev) {
              state.content = res.content;
              if (!articleDisposed) renderFlow();
            }
          }
          if (!articleDisposed && (!snapActiveFile || !silent)) {
            await refreshVaultTree();
          }
          if (stillSameDoc && editRevision === snapRev) {
            autoSaveStatus = "saved";
            if (autoSaveBadgeTimer) clearTimeout(autoSaveBadgeTimer);
            autoSaveBadgeTimer = setTimeout(() => {
              autoSaveBadgeTimer = null;
              if (autoSaveStatus === "saved") {
                autoSaveStatus = "";
                if (!articleDisposed) syncTopbarBreadcrumb();
              }
            }, 2500);
          } else {
            autoSaveStatus = "";
            if (stillSameDoc && state.dirty) scheduleAutoSave();
          }
          if (!articleDisposed) syncTopbarBreadcrumb();
          session.persist();
          if (!silent) {
            toast(embedImages
              ? `已将 ${res.writtenImages || 0} 张配图写入 ${res.path}`
              : `已保存到 ${res.path}`);
          }
          return true;
        }

        const res = await api("PUT", `/api/docs/article/${encodeURIComponent(snapDocId || "new")}`, {
          name: snapTitle || "未命名文章",
          data: { ...state, title: snapTitle, content: snapContent, activeRuns: [], activeRun: null, slotMap: [] },
        });
        const stillSameDoc = !state.activeFile && state.docId === snapDocId;
        if (stillSameDoc) {
          state.docId = res.doc.id;
          if (editRevision === snapRev) {
            state.dirty = false;
            keepaliveSentRevision = snapRev;
          }
        }
        if (!articleDisposed && (!silent || !snapDocId)) {
          const dRes = await api("GET", "/api/docs/article").catch(() => ({ items: [] }));
          drafts = dRes.items || [];
          renderSidebar();
        }
        if (stillSameDoc && editRevision === snapRev) {
          autoSaveStatus = "saved";
          if (autoSaveBadgeTimer) clearTimeout(autoSaveBadgeTimer);
          autoSaveBadgeTimer = setTimeout(() => {
            autoSaveBadgeTimer = null;
            if (autoSaveStatus === "saved") {
              autoSaveStatus = "";
              if (!articleDisposed) syncTopbarBreadcrumb();
            }
          }, 2500);
        } else {
          autoSaveStatus = "";
          if (stillSameDoc && state.dirty) scheduleAutoSave();
        }
        if (!articleDisposed) syncTopbarBreadcrumb();
        session.persist();
        if (!silent) inkFeedback("已保存", { tone: "seal" });
        return true;
      } catch (e) {
        autoSaveStatus = "error";
        if (!articleDisposed) syncTopbarBreadcrumb();
        toast(silent ? `自动保存失败：${e.message || "写入失败"}` : (e.message || "保存失败"));
        return false;
      }
    };

    const prev = saveInFlight;
    const next = (prev ? prev.catch(() => false).then(run) : run());
    saveInFlight = next;
    try {
      return await next;
    } finally {
      if (saveInFlight === next) saveInFlight = null;
    }
  }

  async function saveVaultFile(embedImages = false) {
    return persistCurrentArticle({ silent: false, embedImages });
  }

  async function saveDraft() {
    if (!state.editorActive) return true;
    return persistCurrentArticle({ silent: false, embedImages: false });
  }

  let activeRunsPollTimer = null;
  let activeRunsRefreshBusy = false;
  let activeRunsRefreshQueued = false;

  function hasAnyActiveRuns() {
    return (state.activeRuns || []).some((entry) => isRunActive(entry?.run));
  }

  function stopActiveRunsPoller() {
    if (activeRunsPollTimer) {
      clearInterval(activeRunsPollTimer);
      activeRunsPollTimer = null;
    }
  }

  function syncActiveRunsPoller() {
    if (articleDisposed || !root.isConnected || !hasAnyActiveRuns()) {
      stopActiveRunsPoller();
      return;
    }
    if (activeRunsPollTimer) return;
    // Fallback polling watchdog so WebView2 SSE drops/throttling never leave cards stuck in "排队中" (#515).
    activeRunsPollTimer = setInterval(() => {
      if (articleDisposed || !root.isConnected || !hasAnyActiveRuns()) {
        stopActiveRunsPoller();
        return;
      }
      if (!document.hidden) {
        void refreshRun();
      }
    }, 2500);
  }

  function isSlotSupersededByNewerActiveRun(runId, slotId) {
    const entries = Array.isArray(state.activeRuns) ? state.activeRuns : [];
    const curIdx = entries.findIndex((e) => e?.run?.id === runId);
    if (curIdx < 0) return false;
    for (let j = curIdx + 1; j < entries.length; j++) {
      const newer = entries[j];
      if (!isRunActive(newer?.run)) continue;
      if ((newer.slotMap || []).some((m) => m?.id === slotId)) return true;
    }
    return false;
  }

  async function refreshRun(targetRunId = "") {
    const entries = Array.isArray(state.activeRuns) ? state.activeRuns : [];
    const targets = targetRunId
      ? entries.filter((e) => e?.run?.id === targetRunId)
      : entries.filter((e) => e?.run?.id);
    if (!targets.length) {
      stopActiveRunsPoller();
      return;
    }
    if (activeRunsRefreshBusy) {
      activeRunsRefreshQueued = true;
      return;
    }
    activeRunsRefreshBusy = true;

    let changed = false;
    try {
      await Promise.allSettled(targets.map(async (entry) => {
        const runId = entry.run.id;
        let detail = null;
        try {
          detail = await api("GET", `/api/works/${encodeURIComponent(runId)}`);
        } catch (err) {
          // If the run was deleted from works, settle its local queued state so UI never spins forever.
          if (err?.status === 404) {
            const stale = (state.activeRuns || []).find((e) => e?.run?.id === runId);
            if (stale?.run?.images) {
              stale.run.images = stale.run.images.map((im) => (
                im.status === "queued" || im.status === "running"
                  ? { ...im, status: "canceled" }
                  : im
              ));
              changed = true;
            }
          }
          return;
        }
        const liveEntry = (state.activeRuns || []).find((e) => e?.run?.id === runId);
        if (!liveEntry || !detail?.run) return;
        liveEntry.run = detail.run;
        (detail.run.images || []).forEach((im, i) => {
          const mapped = liveEntry.slotMap?.[i];
          const slot = state.slots.find((sl) => sl.id === mapped?.id);
          if (!slot || isSlotSupersededByNewerActiveRun(runId, slot.id)) return;
          if (im.status === "queued" || im.status === "running") {
            slot.error = "";
          }
          if (im.status === "done" && im.path) {
            if (!Array.isArray(slot.variants)) slot.variants = [];
            if (!slot.variants.includes(im.path)) slot.variants.push(im.path);
            slot.imagePath = im.path;
            slot.error = "";
          }
          if (im.status === "failed") slot.error = im.error || "生成失败，可重试；已有图片已保留";
        });
        changed = true;
      }));
    } finally {
      activeRunsRefreshBusy = false;
    }
    if (changed && !articleDisposed && root.isConnected) {
      renderBatchSummary();
      renderFlow();
      syncBottomBar();
      if (state.viewMode === "preview") renderPreviewStage();
      session.persist();
      persistArticleMeta();
    }
    syncActiveRunsPoller();
    if (activeRunsRefreshQueued && !articleDisposed && root.isConnected) {
      activeRunsRefreshQueued = false;
      void refreshRun();
    }
  }

  const onWindowBlurFlush = () => {
    if (canAutoSaveCurrent()) void flushAutoSave();
  };
  const onWindowFocusSync = () => {
    if (!articleDisposed && root.isConnected && hasAnyActiveRuns()) {
      void refreshRun();
    }
  };
  const onVisibilityFlush = () => {
    if (document.hidden) {
      if (canAutoSaveCurrent()) void flushAutoSave();
    } else if (!articleDisposed && root.isConnected && hasAnyActiveRuns()) {
      void refreshRun();
    }
  };
  const onBeforeUnloadFlush = () => {
    flushAutoSaveKeepalive();
  };
  window.addEventListener("blur", onWindowBlurFlush);
  window.addEventListener("focus", onWindowFocusSync);
  document.addEventListener("visibilitychange", onVisibilityFlush);
  window.addEventListener("beforeunload", onBeforeUnloadFlush);

  let unsub = () => {};

  function disposeArticle() {
    if (articleDisposed) return;
    articleDisposed = true;
    clearAutoSaveTimer();
    cancelPendingPostOpenSync();
    if (fileOpenAbort) {
      try { fileOpenAbort.abort(); } catch {}
      fileOpenAbort = null;
    }
    stopActiveRunsPoller();
    if (autoSaveBadgeTimer) {
      clearTimeout(autoSaveBadgeTimer);
      autoSaveBadgeTimer = null;
    }
    document.removeEventListener("keydown", onArticleGlobalKeydown);
    window.removeEventListener("blur", onWindowBlurFlush);
    window.removeEventListener("focus", onWindowFocusSync);
    document.removeEventListener("visibilitychange", onVisibilityFlush);
    window.removeEventListener("beforeunload", onBeforeUnloadFlush);
    stopVaultPointerDrag(false);
    closeVaultPopover();
    closeTreeContextMenu();
    closeArticleContextMenu();
    closeSelectionBubble();
    clear(assetStageBox);
    assetMountedPath = "";
    liveEditor.dispose();
    linksCtrl.dispose();
    unsub();
  }

  ctx?.setViewLifecycle?.(root, {
    beforeLeave: () => flushAutoSave(),
    onUnmount: disposeArticle,
  });

  unsub = onEvent(async (msg) => {
    if (!root.isConnected) {
      disposeArticle();
      return;
    }
    if (msg.type === "sse_reconnected" && hasAnyActiveRuns()) {
      try {
        await refreshRun();
      } catch {}
    }
    const rid = msg.data?.runId || msg.data?.id;
    if ((msg.type === "job" || msg.type === "run") && rid && (state.activeRuns || []).some((e) => e?.run?.id === rid)) {
      try {
        await refreshRun(rid);
      } catch {}
    }
    if (msg.type === "article_ai_step" && aiEditing && activeAiTraceId && msg.data?.traceId === activeAiTraceId) {
      const ev = msg.data || {};
      if (ev.phase === "tool_done") {
        let idx = -1;
        for (let i = liveAiSteps.length - 1; i >= 0; i--) {
          const s = liveAiSteps[i];
          if (s.phase === "tool_start" && s.tool === ev.tool && s.target === ev.target) {
            idx = i;
            break;
          }
        }
        if (idx >= 0) liveAiSteps[idx] = ev;
        else liveAiSteps.push(ev);
        if (pendingAiApproval && pendingAiApproval.tool === ev.tool) pendingAiApproval = null;
      } else {
        liveAiSteps.push(ev);
      }
      if (aiDrawer.isConnected) renderCopilotPanel();
    }
    if (msg.type === "article_ai_delta" && aiEditing && activeAiTraceId && msg.data?.traceId === activeAiTraceId) {
      const ev = msg.data || {};
      if (ev.reset) liveAiStreamText = "";
      if (ev.delta) liveAiStreamText += String(ev.delta);
      if (!liveAiStreamRaf && aiDrawer.isConnected) {
        liveAiStreamRaf = requestAnimationFrame(() => {
          liveAiStreamRaf = 0;
          if (aiDrawer.isConnected && aiEditing) renderCopilotPanel();
        });
      }
    }
    if (msg.type === "article_ai_approval" && aiEditing && activeAiTraceId && msg.data?.traceId === activeAiTraceId) {
      pendingAiApproval = { ...(msg.data || {}), busy: false };
      if (aiDrawer.isConnected) renderCopilotPanel();
    }
    if (msg.type === "skills") {
      try {
        const sRes = await api("GET", "/api/skills");
        installedSkills = (sRes.items || []).filter((sk) => sk.enabled !== false);
        renderAiSkillsBar();
      } catch {}
    }
  });

  if (params.mode === "novel" || params.submode === "novel" || params.novelProjectDir || params.openNovel) {
    ctx?.go?.("comic", params);
    return;
  }
  renderAll();
  if (canAutoSaveCurrent()) scheduleAutoSave();
  linksCtrl.refresh(state.activeFile || "");
  refreshWorkspaceRules();
  refreshMcpStatusPill();
  refreshRun().catch(() => {});
  syncActiveRunsPoller();
  if (params.openVaultFile) {
    await openVaultFile(params.openVaultFile);
  } else if (params.docId) {
    await loadDraft(params.docId);
  } else if (state.viewMode === "asset" && state.activeAsset) {
    await openVaultAsset(state.activeAsset, { fromHistory: true }).catch(() => {
      state.activeAsset = "";
      state.viewMode = "live";
      if (!state.activeFile) state.editorActive = false;
      renderAll();
    });
  }
  if (params.activateDistillSkill && params.activateDistillSkill.skillId) {
    const act = params.activateDistillSkill;
    const prefix = act.role === "writer" ? "writer-" : "topic-editor-";
    const cur = Array.isArray(state.aiSkillIds)
      ? state.aiSkillIds.filter((id) => !String(id || "").startsWith(prefix))
      : [];
    cur.unshift(String(act.skillId));
    state.aiSkillIds = cur;
    state.rightDrawerTab = "ai";
    state.aiDrawerOpen = true;
    await refreshInstalledSkillsFromServer();
    toggleAiDrawer(true);
    session.persist();
    const roleTag = act.role === "writer" ? "🎭 写手" : "🎯 主编";
    inkFeedback(`已挂载${roleTag}「${act.name || act.skillId}」`, { icon: "spark" });
  }
  if (params.openAiAssistant || params.aiNewSession || params.aiMode) {
    if (params.aiMode && ["auto", "write", "edit", "advise"].includes(params.aiMode)) {
      state.aiMode = params.aiMode;
    }
    if (params.openAiAssistant) {
      state.rightDrawerTab = "ai";
      state.aiDrawerOpen = true;
    }
    if (params.aiNewSession) {
      cancelPendingPostOpenSync();
      startNewAiChatSession({ silent: true });
      linksCtrl.refresh(state.activeFile || "");
      refreshWorkspaceRules({ expectedPath: state.activeFile || "" });
    }
    if (params.openAiAssistant) {
      toggleAiDrawer(true);
    } else {
      renderCopilotPanel();
      session.persist();
    }
  } else if (!Array.isArray(state.aiChat) || state.aiChat.length === 0) {
    restoreAiChatForContext({ activeFile: state.activeFile || "", allowGlobalFallback: true });
  }

  // Silently revalidate cached bootstrap endpoints after the studio shell is painted
  // so cold/slow vault scans never block entry while keeping tree/skills fresh.
  if (cachedVault && !articleDisposed && host.isConnected) {
    const reqVaultTreeUrl = vTreeUrl;
    const reqVaultDir = String(vault.dir || "");
    const reqShowHidden = !!showHiddenFiles;
    api("GET", reqVaultTreeUrl)
      .then((res) => {
        if (articleDisposed || !host.isConnected || !res) return;
        if (reqShowHidden !== !!showHiddenFiles) return;
        if (reqVaultDir && res.dir && String(res.dir) !== reqVaultDir) return;
        if (String(vault.dir || "") !== reqVaultDir) return;
        const prevSig = JSON.stringify([vault.dir || "", vault.fileCount || 0, vault.tree || [], vault.vaults || []]);
        const nextSig = JSON.stringify([res.dir || "", res.fileCount || 0, res.tree || [], res.vaults || []]);
        vault = res;
        if (!Array.isArray(vault.vaults)) vault.vaults = [];
        if (prevSig !== nextSig) {
          renderSidebar();
          if (!state.editorActive) renderWelcome();
        }
      })
      .catch(() => {});
  }
  if (cachedSkills && !articleDisposed && host.isConnected) {
    api("GET", "/api/skills")
      .then((res) => {
        if (articleDisposed || !host.isConnected || !res) return;
        installedSkills = (res.items || []).filter((sk) => sk.enabled !== false);
      })
      .catch(() => {});
  }
  if (!articleDisposed && host.isConnected) {
    if (cachedStyles) void api("GET", "/api/resources/styles").catch(() => {});
    if (cachedColors) void api("GET", "/api/resources/colors").catch(() => {});
    if (cachedTones) void api("GET", "/api/resources/tones").catch(() => {});
    if (cachedLayouts) void api("GET", "/api/resources/layouts").catch(() => {});
    if (cachedModels) void api("GET", "/api/models").catch(() => {});
    if (cachedDrafts) void api("GET", "/api/docs/article").catch(() => {});
  }
}
