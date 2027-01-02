import { openArticleContextMenu } from "./article-links.js";
import { openChapterFilterModal } from "./novel-chapter-picker.js";
import { api, clear, closeModal, copyText, el, pulseAnchor, showModal, showStackedModal, toast } from "../api.js";
import { openNovelImportModal } from "./article-novel-import.js";
import { renderNovelAssetsScan } from "./novel-assets-scan.js";
import { renderNovelReader } from "./novel-reader.js";
import { renderNovelRewrite } from "./novel-rewrite.js";
import { createStyleCoverButton } from "./asset-style-picker.js";
import { ensureComicStudioStyles } from "./comic-studio.js";
import { getChapterStageBadge, renderComicStoryboard } from "./comic-storyboard.js";
import { renderComicVideo } from "./comic-video.js";

function charHasTurnaround(ch) {
  const looks = Array.isArray(ch?.looks) ? ch.looks : [];
  const active = looks.find((l) => l.id === ch?.activeLookId) || looks[0];
  return Boolean(
    active?.refSpecs?.[0]?.path ||
    active?.refSpecs?.[0]?.localPath ||
    ch?.refSpecs?.[0]?.path ||
    ch?.refSpecs?.[0]?.localPath ||
    looks.some((l) => l?.refSpecs?.[0]?.path || l?.refSpecs?.[0]?.localPath)
  );
}

/**
 * Full-lifecycle Audio-Comic & Novel Studio mounted as a first-class workspace (#660-#664, #987).
 */
const NOVEL_STUDIO_STATE_KEY = "handraw.novelStudio.state.v1";

function loadSavedNovelStudioState() {
  try {
    const raw = JSON.parse(localStorage.getItem(NOVEL_STUDIO_STATE_KEY) || "{}");
    return raw && typeof raw === "object" ? raw : {};
  } catch {
    return {};
  }
}

export async function renderNovelStudio(host, {
  ctx,
  modRes = {},
  initialProjectDir = "",
  initialTab = "",
  initialChapterKey = "",
  initialAdaptation = "",
  initialAdaptationPath = "",
  startAtFirst = false,
} = {}) {
  ensureComicStudioStyles();
  clear(host);
  const savedState = loadSavedNovelStudioState();
  const validTabs = new Set(["read", "rewrite", "assets", "storyboard", "video", "overview"]);
  const initDir = initialProjectDir || savedState.activeDir || "";
  const initTab = validTabs.has(initialTab) ? initialTab : (validTabs.has(savedState.tab) ? savedState.tab : "read");
  const initChKey = initialChapterKey || (savedState.activeDir && savedState.activeDir === initDir ? (savedState.selectedKey || "") : "");
  const st = {
    projects: [],
    activeDir: initDir,
    manifest: null,
    adaptation: initialAdaptation || "漫剧主线版",
    adaptations: ["漫剧主线版"],
    recipe: {},
    volumes: [],
    bundles: [],
    flatChapters: [],
    kits: [],
    articleBooks: [],
    collapsedVols: new Set(),
    volRenderLimits: new Map(),
    sidebarCollapsed: Boolean(savedState.sidebarCollapsed),
    searchQ: "",
    tab: initTab, // read | rewrite | assets | overview
    readMode: "original", // original | adaptation | split
    selectedKey: initChKey,
    selectedAdaptationPath: initialAdaptationPath,
    chapterData: null,
    readiness: {
      loaded: false,
      kit: null,
      charCount: 0,
      castCount: 0,
      pendingScanCount: 0,
    },
    loadingChapter: false,
    loadSeq: 0,
    refreshingMeta: false,
    disposeTab: null,
  };

  const scanRanges = new Map();
  let selectScanChapters = null;
  const shell = el("div", { class: "ns-shell" });
  const sidebar = el("aside", { class: "ns-sidebar" });
  const main = el("div", { class: "ns-main" });
  shell.append(sidebar, main);
  host.appendChild(shell);

  function saveStudioState() {
    try {
      localStorage.setItem(NOVEL_STUDIO_STATE_KEY, JSON.stringify({
        activeDir: st.activeDir || "",
        tab: st.tab || "read",
        selectedKey: st.selectedKey || "",
        sidebarCollapsed: Boolean(st.sidebarCollapsed),
      }));
    } catch {}
  }

  let cancelAssetFocusLocator = null;

  function normalizeAssetFocusTarget(target) {
    if (typeof target === "string") {
      return { chapterKey: target, kind: "", id: "", lookId: "", name: "" };
    }
    if (target && typeof target === "object") {
      return {
        chapterKey: String(target.chapterKey || ""),
        kind: String(target.kind || ""),
        id: String(target.id || target.characterId || ""),
        lookId: String(target.lookId || ""),
        name: String(target.name || ""),
      };
    }
    return { chapterKey: "", kind: "", id: "", lookId: "", name: "" };
  }

  function startAssetFocusLocator(stageEl, target) {
    if (!stageEl || !target?.kind || !target?.id) return;
    if (typeof MutationObserver === "undefined" || typeof document === "undefined") return;
    const esc = (v) => (typeof CSS !== "undefined" && typeof CSS.escape === "function"
      ? CSS.escape(String(v))
      : String(v).replace(/["\\]/g, "\\$&"));
    const cardSelector = `[data-ak-key="${esc(`${target.kind}:${target.id}`)}"]`;
    const lookSelector = target.kind === "character" && target.lookId
      ? `[data-ak-look-key="${esc(`character:${target.id}:${target.lookId}`)}"]`
      : "";
    const reducedMotion = typeof window !== "undefined"
      && typeof window.matchMedia === "function"
      && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    const scrollBehavior = reducedMotion ? "auto" : "smooth";

    let done = false;
    let openedCard = false;
    let clickedLook = false;
    let timer = null;
    const restoreTimers = [];

    const flashHighlight = (node) => {
      if (!node || !node.style) return;
      const prevOutline = node.style.outline || "";
      const prevOffset = node.style.outlineOffset || "";
      node.style.outline = "2px solid var(--accent, #ba3e27)";
      node.style.outlineOffset = "2px";
      const t = setTimeout(() => {
        if (!node.isConnected) return;
        node.style.outline = prevOutline;
        node.style.outlineOffset = prevOffset;
      }, 2400);
      restoreTimers.push(t);
    };

    const observer = new MutationObserver(() => { tryLocate(); });

    const cancel = () => {
      if (done) return;
      done = true;
      observer.disconnect();
      if (timer) {
        clearTimeout(timer);
        timer = null;
      }
      stageEl.removeEventListener("pointerdown", onUserInteract, true);
    };

    const onUserInteract = (ev) => {
      if (ev && ev.isTrusted) cancel();
    };

    const tryLocate = () => {
      if (done || !stageEl.isConnected) {
        cancel();
        return;
      }
      if (lookSelector) {
        const lookBtn = stageEl.querySelector(lookSelector);
        if (lookBtn) {
          if (!clickedLook && !lookBtn.classList?.contains("is-active")) {
            clickedLook = true;
            lookBtn.click();
            return;
          }
          lookBtn.scrollIntoView?.({ block: "center", behavior: scrollBehavior });
          flashHighlight(lookBtn);
          cancel();
          return;
        }
      }
      if (!openedCard) {
        const card = stageEl.querySelector(cardSelector);
        if (card) {
          openedCard = true;
          card.scrollIntoView?.({ block: "center", behavior: scrollBehavior });
          flashHighlight(card);
          card.click();
          if (!lookSelector) {
            cancel();
          }
        }
      }
    };

    cancelAssetFocusLocator = () => {
      cancel();
      while (restoreTimers.length) clearTimeout(restoreTimers.pop());
    };
    stageEl.addEventListener("pointerdown", onUserInteract, true);
    observer.observe(stageEl, { childList: true, subtree: true });
    timer = setTimeout(cancel, 6000);
    tryLocate();
  }

  function cleanupTab() {
    cancelAssetFocusLocator?.();
    cancelAssetFocusLocator = null;
    selectScanChapters = null;
    if (typeof st.disposeTab === "function") {
      try { st.disposeTab(); } catch {}
      st.disposeTab = null;
    }
  }

  async function loadProjects(selectDir = "", firstChapter = false) {
    const [pRes, kRes, abRes] = await Promise.all([
      api("GET", "/api/novel-studio/projects").catch(() => ({ items: [] })),
      api("GET", "/api/asset-kits").catch(() => ({ items: [] })),
      api("GET", "/api/article/novel/books?studio=1").catch(() => ({ items: [] })),
    ]);
    st.projects = pRes?.items || [];
    st.kits = (kRes?.items || []).filter((k) => k && !k.isDefaultInbox);
    st.articleBooks = abRes?.items || [];
    const target = selectDir || st.activeDir || pRes?.activeDir || st.projects[0]?.dir || "";
    st.activeDir = target;
    saveStudioState();
    if (st.activeDir) {
      await loadTree(true, firstChapter);
    } else {
      st.manifest = null;
      st.volumes = [];
      st.flatChapters = [];
      st.chapterData = null;
      paintAll();
    }
  }

  async function loadTree(keepSelection = true, firstChapter = false) {
    if (!st.activeDir) return;
    try {
      const q = new URLSearchParams({ dir: st.activeDir });
      if (st.adaptation) q.set("adaptation", st.adaptation);
      const res = await api("GET", `/api/novel-studio/tree?${q.toString()}`);
      st.manifest = res.manifest || {};
      st.adaptation = res.adaptation || st.manifest.activeAdaptation || "漫剧主线版";
      st.adaptations = res.adaptations || [st.adaptation];
      st.recipe = res.recipe || {};
      st.volumes.length = 0;
      (res.volumes || []).forEach((v) => st.volumes.push(v));
      st.bundles.length = 0;
      (res.bundles || []).forEach((b) => st.bundles.push(b));
      st.flatChapters.length = 0;
      st.volumes.forEach((v) => {
        (v.chapters || []).forEach((c) => st.flatChapters.push(c));
      });
      if (firstChapter) {
        st.selectedKey = st.flatChapters[0]?.key || "";
        st.selectedAdaptationPath = "";
        st.readMode = "original";
      } else if (!keepSelection || !st.selectedKey || !st.flatChapters.some((c) => c.key === st.selectedKey)) {
        const lastKey = st.manifest?.lastRead?.chapterKey;
        if (lastKey && st.flatChapters.some((c) => c.key === lastKey)) {
          st.selectedKey = lastKey;
          st.readMode = st.manifest.lastRead.mode || "original";
        } else {
          st.selectedKey = st.flatChapters[0]?.key || "";
        }
        st.selectedAdaptationPath = "";
      }
      if (!st.bundles.some(b => b.path === st.selectedAdaptationPath)) st.selectedAdaptationPath = "";
      if (st.selectedKey) {
        await loadChapter(st.selectedKey, { adaptationPath: st.selectedAdaptationPath, silent: true });
      } else {
        st.chapterData = null;
      }
      paintAll();
      void refreshReadiness();
    } catch (e) {
      toast(e?.message || "加载小说项目失败", { type: "error" });
      paintAll();
    }
  }

  function updateSidebarActive() {
    const prev = sidebar.querySelectorAll(".ns-ch-item.is-active");
    prev.forEach((n) => n.classList.remove("is-active"));
    let target = null;
    if (st.selectedAdaptationPath) {
      target = sidebar.querySelector(`.ns-ch-item[data-adapt-path="${CSS.escape(st.selectedAdaptationPath)}"]`);
    } else if (st.selectedKey) {
      target = sidebar.querySelector(`.ns-ch-item[data-key="${CSS.escape(st.selectedKey)}"]`);
    }
    if (target) {
      target.classList.add("is-active");
    } else if (st.selectedKey && !st.selectedAdaptationPath && !st.searchQ.trim()) {
      paintSidebar();
    }
  }

  function updateSidebarDots() {
    const byKey = new Map();
    st.flatChapters.forEach((c) => byKey.set(c.key, c));
    sidebar.querySelectorAll(".ns-ch-item[data-key]").forEach((row) => {
      const ch = byKey.get(row.dataset.key);
      if (!ch) return;
      const meta = getChapterStageBadge(ch);
      const dot = row.querySelector(".ns-dot");
      if (dot) {
        dot.className = `ns-dot ${meta.dotCls}`;
        dot.title = meta.label;
      }
      const existingTag = row.querySelector(".ns-ch-stage-tag");
      if (meta.key === "draft") {
        if (existingTag) existingTag.remove();
      } else if (existingTag) {
        existingTag.className = `ns-ch-stage-tag ${meta.tagCls}`.trim();
        existingTag.textContent = meta.shortLabel;
      } else {
        const moreBtn = row.querySelector(".ns-ch-more");
        const tagEl = el("span", { class: `ns-ch-stage-tag ${meta.tagCls}`.trim() }, meta.shortLabel);
        if (moreBtn) row.insertBefore(tagEl, moreBtn);
        else row.appendChild(tagEl);
      }
    });
  }

  async function refreshTreeMetadataOnly() {
    if (!st.activeDir || st.refreshingMeta) return;
    st.refreshingMeta = true;
    try {
      const q = new URLSearchParams({ dir: st.activeDir });
      if (st.adaptation) q.set("adaptation", st.adaptation);
      const res = await api("GET", `/api/novel-studio/tree?${q.toString()}`);
      const prevBundlesLen = st.bundles.length;
      st.manifest = res.manifest || {};
      st.adaptation = res.adaptation || st.manifest.activeAdaptation || "漫剧主线版";
      st.adaptations = res.adaptations || [st.adaptation];
      st.recipe = res.recipe || {};
      st.volumes.length = 0;
      (res.volumes || []).forEach((v) => st.volumes.push(v));
      st.bundles.length = 0;
      (res.bundles || []).forEach((b) => st.bundles.push(b));
      st.flatChapters.length = 0;
      st.volumes.forEach((v) => {
        (v.chapters || []).forEach((c) => st.flatChapters.push(c));
      });
      if (st.bundles.length !== prevBundlesLen) {
        paintSidebar();
      } else {
        updateSidebarDots();
      }
    } catch {
      // ignore transient refresh failure
    } finally {
      st.refreshingMeta = false;
    }
  }

  async function loadChapter(key, { adaptationPath = "", silent = false } = {}) {
    if (!st.activeDir || (!key && !adaptationPath)) return;
    const seq = ++st.loadSeq;
    st.selectedKey = key;
    st.selectedAdaptationPath = adaptationPath;
    st.loadingChapter = true;
    if (!silent) updateSidebarActive();
    try {
      const q = new URLSearchParams({ dir: st.activeDir, adaptation: st.adaptation });
      if (key) q.set("key", key);
      if (adaptationPath) q.set("adaptationPath", adaptationPath);
      const res = await api("GET", `/api/novel-studio/chapter/read?${q.toString()}`);
      if (seq !== st.loadSeq) return;
      st.chapterData = res;
      if (key) {
        saveStudioState();
        const ch = st.flatChapters.find((c) => c.key === key);
        void api("POST", "/api/novel-studio/reading-state", {
          dir: st.activeDir,
          lastRead: { volumeDir: ch?.volumeDir || "", chapterKey: key, segmentIndex: ch?.segmentIndex ?? -1, mode: st.readMode },
        }).catch(() => {});
      }
    } catch (e) {
      if (seq !== st.loadSeq) return;
      toast(e?.message || "读取章节失败", { type: "error" });
      st.chapterData = null;
    } finally {
      if (seq === st.loadSeq) {
        st.loadingChapter = false;
        if (!silent) paintMain();
      }
    }
  }

  function stepChapter(delta) {
    const idx = st.flatChapters.findIndex((c) => c.key === st.selectedKey);
    const next = idx + delta;
    if (next >= 0 && next < st.flatChapters.length) {
      void loadChapter(st.flatChapters[next].key);
    }
  }

  function getReturnToNovelPayload(tabOverride = "") {
    return {
      view: "comic",
      projectDir: st.activeDir,
      chapterKey: st.selectedKey || "",
      tab: tabOverride || (st.tab === "assets" ? "rewrite" : st.tab) || "rewrite",
      title: st.manifest?.title || "有声漫",
      chapterTitle: st.chapterData?.title || "",
    };
  }

  function openLinkedAssetKit(kitIdOverride = "", tabOverride = "") {
    const kitId = kitIdOverride || st.manifest?.assetKitId || "";
    if (!kitId) {
      st.tab = "assets";
      paintMain();
      return;
    }
    ctx?.go?.("asset-kits", {
      kitId,
      returnToNovel: getReturnToNovelPayload(tabOverride),
    });
  }

  function syncNavStatus() {
    const rd = st.readiness;
    const rdDot = main.querySelector("[data-ns-dot='read']");
    if (rdDot) {
      rdDot.className = "ns-status-dot" + (st.flatChapters.length > 0 ? " is-ok" : "");
    }
    const rwDot = main.querySelector("[data-ns-dot='rewrite']");
    if (rwDot) {
      const hasAnyRw = st.flatChapters.some((c) => c.hasAdaptation);
      rwDot.className = "ns-status-dot" + (hasAnyRw ? " is-ok" : "");
    }
    const asDot = main.querySelector("[data-ns-dot='assets']");
    if (asDot) {
      if (rd.castCount > 0) asDot.className = "ns-status-dot is-ok";
      else if (rd.charCount > 0 || rd.pendingScanCount > 0) asDot.className = "ns-status-dot is-warn";
      else asDot.className = "ns-status-dot";
    }
    const curFlat = st.flatChapters.find((c) => c.key === st.selectedKey);
    const curMeta = st.chapterData?.adaptationMeta || {};
    const curDoneImages = Number(st.chapterData?.doneImages ?? curMeta.doneImages ?? curFlat?.doneImages ?? 0) || 0;
    const curStatus = String(st.chapterData?.status || curMeta.status || curFlat?.status || "").trim();
    const curBatchId = String(st.chapterData?.batchId || curMeta.batchId || curFlat?.batchId || "").trim();
    const curCanvasId = String(st.chapterData?.canvasId || curMeta.canvasId || curFlat?.canvasId || "").trim();
    const curVideoPath = String(st.chapterData?.videoPath || curMeta.videoPath || curFlat?.videoPath || "").trim();

    const anyStoryboardOk = curDoneImages > 0 || curStatus === "done" || st.flatChapters.some((c) => (Number(c.doneImages) || 0) > 0 || c.status === "done");
    const anyStoryboardWarn = Boolean(curBatchId || curCanvasId || curStatus === "planned") || st.flatChapters.some((c) => Boolean(c.batchId || c.canvasId || c.status === "planned"));
    const sbDot = main.querySelector("[data-ns-dot='storyboard']");
    if (sbDot) {
      if (anyStoryboardOk) sbDot.className = "ns-status-dot is-ok";
      else if (anyStoryboardWarn) sbDot.className = "ns-status-dot is-warn";
      else sbDot.className = "ns-status-dot";
    }
    const vdDot = main.querySelector("[data-ns-dot='video']");
    if (vdDot) {
      const anyVideoOk = Boolean(curVideoPath) || st.flatChapters.some((c) => Boolean(c.videoPath));
      if (anyVideoOk) vdDot.className = "ns-status-dot is-ok";
      else if (anyStoryboardOk) vdDot.className = "ns-status-dot is-warn";
      else vdDot.className = "ns-status-dot";
    }
    const pill = main.querySelector("[data-ns-kit-pill]");
    if (pill) {
      if (!rd.loaded) {
        pill.className = "ns-kit-pill";
        pill.textContent = "📦 检查资产库…";
      } else if (rd.charCount === 0 && rd.pendingScanCount > 0) {
        pill.className = "ns-kit-pill is-warn";
        pill.textContent = `🎭 待入库 ${rd.pendingScanCount} 项`;
        pill.title = "打开角色与资产定妆页，自动导入已有盘点记录";
      } else if (rd.charCount === 0) {
        pill.className = "ns-kit-pill";
        pill.textContent = "📦 资产库 · 0 角色";
        pill.title = "尚未建立角色资产，点击进入角色与资产定妆";
      } else if (rd.castCount === 0) {
        pill.className = "ns-kit-pill is-warn";
        pill.textContent = `📦 ${rd.charCount} 角色 · 0 定妆`;
        pill.title = "已入库但尚未生成定妆照，点击打开关联资产库";
      } else {
        pill.className = "ns-kit-pill is-ok";
        pill.textContent = `✓ ${rd.charCount} 角色 · ${rd.castCount} 定妆`;
        pill.title = "点击打开关联资产库（支持一键返回有声漫）";
      }
    }
  }

  async function refreshReadiness() {
    if (!st.activeDir) return st.readiness;
    const kitId = st.manifest?.assetKitId || "";
    const dir = st.activeDir;
    const [kitRes, scanRes] = await Promise.all([
      kitId ? api("GET", `/api/asset-kits/${encodeURIComponent(kitId)}`).catch(() => null) : Promise.resolve(null),
      api("GET", `/api/novel-studio/assets/scan/last?dir=${encodeURIComponent(st.activeDir)}`).catch(() => null),
    ]);
    if (dir !== st.activeDir || kitId !== (st.manifest?.assetKitId || "")) return st.readiness;
    const kit = kitRes?.kit || null;
    const chars = Array.isArray(kit?.characters) ? kit.characters : [];
    const castCount = chars.filter(charHasTurnaround).length;
    const rep = scanRes?.report || null;
    const pendingScanCount = rep && !rep.importedKitId
      ? ((rep.characters || []).filter((c) => c.scope === "core" || c.scope === "arc").length +
         (rep.props || []).filter((p) => p.scope === "core" || p.scope === "arc").length +
         (rep.scenes || []).filter((s) => s.scope === "core" || s.scope === "arc").length)
      : 0;
    st.readiness = {
      loaded: true,
      kit,
      charCount: chars.length,
      castCount,
      pendingScanCount,
    };
    st.disposeTab?.setKit?.(kit);
    syncNavStatus();
    return st.readiness;
  }

  function goStoryboardInPlace() {
    if (!st.flatChapters.length) {
      openImportIntoProject();
      return;
    }
    st.tab = "storyboard";
    paintMain();
  }

  function openAssetKitPickerModal({ currentValue = "", allowAutoNew = false, onPick }) {
    let q = "";
    let dlg = null;
    const closeSelf = () => { dlg?._closeSelf?.(); };
    const searchIn = el("input", {
      type: "search",
      class: "input",
      placeholder: "搜索资产库名称…",
      "aria-label": "搜索资产库",
    });
    const listEl = el("div", { class: "cs-picker-list" });
    const renderRows = () => {
      clear(listEl);
      const kw = q.trim().toLowerCase();
      const options = [];
      if (allowAutoNew && (!kw || "自动创建同名资产库".includes(kw))) {
        options.push({ id: "__new__", label: "✨ 自动创建同名资产库", sub: "推荐：自动为当前小说建立专属角色与场景资产库" });
      }
      if (!kw || "暂不关联未关联".includes(kw)) {
        options.push({ id: "", label: allowAutoNew ? "暂不关联资产库" : "— 未关联资产库 —", sub: "稍后在角色与资产定妆步骤会自动创建或关联" });
      }
      for (const k of st.kits) {
        const name = String(k.name || "");
        if (kw && !name.toLowerCase().includes(kw)) continue;
        const charCnt = Number(k.characterCount ?? (Array.isArray(k.characters) ? k.characters.length : 0)) || 0;
        options.push({
          id: k.id,
          label: `📦 ${name}`,
          sub: charCnt > 0 ? `含 ${charCnt} 个角色资产` : "已有资产库",
        });
      }
      if (!options.length) {
        listEl.appendChild(el("div", { class: "muted", style: { padding: "18px", textAlign: "center", fontSize: "12.5px" } }, "没有匹配的资产库"));
        return;
      }
      for (const opt of options) {
        const isCur = opt.id === currentValue;
        listEl.appendChild(el("button", {
          type: "button",
          class: "cs-picker-item" + (isCur ? " is-active" : ""),
          onClick: () => {
            closeSelf();
            onPick?.(opt.id);
          },
        },
          el("div", { class: "col", style: { gap: "2px", minWidth: "0", flex: "1" } },
            el("strong", { style: { fontSize: "13px" } }, opt.label),
            opt.sub ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, opt.sub) : null
          ),
          isCur ? el("span", { class: "badge badge-accent" }, "当前选择") : null
        ));
      }
    };
    searchIn.addEventListener("input", () => {
      q = searchIn.value;
      renderRows();
    });
    searchIn.addEventListener("keydown", (e) => {
      if (e.isComposing || e.keyCode === 229) return;
      if (e.key === "Escape") {
        e.stopPropagation();
      }
    });
    renderRows();
    dlg = showStackedModal("📦 选择关联资产库", el("div", { class: "col", style: { gap: "10px", minWidth: "380px" } },
      st.kits.length > 5 ? searchIn : null,
      listEl
    ), [
      el("button", { type: "button", class: "btn btn-sm", onClick: closeSelf }, "关闭"),
    ]);
    if (st.kits.length > 5) setTimeout(() => searchIn.focus({ preventScroll: true }), 30);
  }

  function openCreateProjectModal() {
    const titleIn = el("input", { class: "input", placeholder: "有声漫 / 小说项目名称（如：凡人修仙传）" });
    const dirIn = el("input", { class: "input mono", placeholder: "留空则默认建在 作品目录/小说项目/ 下", style: { flex: "1", fontSize: "12px" } });
    const pickBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: async () => {
        try {
          const r = await api("POST", "/api/host/pick-directory");
          if (r?.path) dirIn.value = r.path;
        } catch (e) {
          toast(e?.message || "无法打开目录选择器", { type: "error" });
        }
      },
    }, "📂 选择目录");
    const subChk = el("input", { type: "checkbox", checked: true });
    let chosenKitVal = "__new__";
    const kitBtnLabel = el("span", { class: "cs-proj-trigger-label" }, "✨ 自动创建同名资产库");
    const syncChosenKitLabel = () => {
      if (chosenKitVal === "__new__") {
        kitBtnLabel.textContent = "✨ 自动创建同名资产库";
      } else if (!chosenKitVal) {
        kitBtnLabel.textContent = "暂不关联资产库";
      } else {
        const hit = st.kits.find((k) => k.id === chosenKitVal);
        kitBtnLabel.textContent = hit ? `📦 ${hit.name}` : "暂不关联资产库";
      }
    };
    const kitTriggerBtn = el("button", {
      type: "button",
      class: "cs-proj-trigger",
      onClick: () => {
        openAssetKitPickerModal({
          currentValue: chosenKitVal,
          allowAutoNew: true,
          onPick: (nextId) => {
            chosenKitVal = nextId;
            syncChosenKitLabel();
          },
        });
      },
    }, kitBtnLabel, el("span", { class: "muted", "aria-hidden": "true" }, "▾"));

    const submitCreate = async () => {
      const title = titleIn.value.trim();
      if (!title) { toast("请输入项目名称", { type: "warn" }); return; }
      createBtn.disabled = true;
      try {
        const res = await api("POST", "/api/novel-studio/projects/create", {
          title,
          dir: dirIn.value.trim(),
          createSubdir: subChk.checked,
          createAssetKit: chosenKitVal === "__new__",
          assetKitId: chosenKitVal !== "__new__" ? chosenKitVal : "",
        });
        closeModal();
        pulseAnchor();
        await loadProjects(res.dir);
      } catch (e) {
        toast(e?.message || "创建失败", { type: "error" });
      } finally {
        createBtn.disabled = false;
      }
    };
    titleIn.addEventListener("keydown", (e) => {
      if (e.isComposing || e.keyCode === 229) return;
      if (e.key === "Enter") {
        e.preventDefault();
        void submitCreate();
      }
    });
    const cancelBtn = el("button", { type: "button", class: "btn btn-sm", onClick: () => closeModal() }, "取消");
    const createBtn = el("button", {
      type: "button",
      class: "btn btn-sm btn-primary",
      onClick: () => void submitCreate(),
    }, "创建项目");
    showModal("🎬 新建有声漫项目", el("div", { class: "col", style: { gap: "12px" } },
      el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "项目名称"), titleIn),
      el("div", { class: "col", style: { gap: "4px" } },
        el("span", { class: "muted", style: { fontSize: "12px" } }, "存放目录（可自由指定任意本地文件夹）"),
        el("div", { class: "row", style: { gap: "6px" } }, dirIn, pickBtn),
        el("label", { class: "row", style: { gap: "5px", alignItems: "center", fontSize: "11.5px" } }, subChk, el("span", { class: "muted" }, "在该目录下自动以项目名新建子文件夹"))
      ),
      el("div", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "关联角色与场景资产库"), kitTriggerBtn)
    ), [cancelBtn, createBtn]);
    setTimeout(() => titleIn.focus({ preventScroll: true }), 30);
  }

  async function openExistingProjectDir() {
    try {
      const r = await api("POST", "/api/host/pick-directory");
      if (!r?.path) return;
      const res = await api("POST", "/api/novel-studio/projects/open", { dir: r.path });
      pulseAnchor();
      await loadProjects(res.dir);
    } catch (e) {
      toast(e?.message || "打开目录失败", { type: "error" });
    }
  }

  function openImportIntoProject() {
    if (!st.activeDir) {
      void openNovelImportModal({
        novelStudioMode: {
          dir: "",
          autoCreate: true,
          volumes: [],
        },
        onImported: async (res) => {
          toast(`✓ 已自动创建有声漫项目并导入 ${res.totalImported || 0} 章（${res.volumeCount || 1} 卷）`);
          await loadProjects(res.projectDir || "", true);
        },
      });
      return;
    }
    void openNovelImportModal({
      novelStudioMode: {
        dir: st.activeDir,
        volumes: st.volumes.map((v) => ({ dir: v.dir, title: v.title })),
      },
      onImported: async (res) => {
        toast(`✓ 已导入 ${res.totalImported || 0} 章（${res.volumeCount || 1} 卷）`);
        await loadTree(false);
      },
    });
  }

  function renderCenteredImportPrompt(subtitle = "") {
    return el("div", { class: "ns-empty-stage" },
      el("div", { class: "ns-empty-import-card" },
        el("div", { style: { fontSize: "42px", lineHeight: "1" } }, "📖"),
        el("h2", { style: { margin: 0, fontSize: "19px" } }, "当前项目还没有导入小说"),
        el("p", { class: "muted", style: { margin: 0, fontSize: "13px", lineHeight: "1.65", maxWidth: "480px", textAlign: "center" } },
          subtitle || "导入整本或单章小说即可自动分卷拆章，随后开展剧本改写、角色定妆、分镜出图与配音成片。支持 TXT / Markdown / DOCX / EPUB 或直接粘贴原文。"
        ),
        el("button", {
          type: "button",
          class: "btn btn-primary ns-import-hero-btn",
          onClick: openImportIntoProject,
        }, "📖 导入小说 / 粘贴原文")
      )
    );
  }

  function openProjectSwitcherModal() {
    let q = "";
    const searchIn = el("input", {
      type: "search",
      class: "input",
      placeholder: "搜索有声漫项目名、书目名或目录路径…",
      "aria-label": "搜索有声漫项目",
    });
    const listEl = el("div", { class: "cs-picker-list" });

    const renderProjectList = () => {
      clear(listEl);
      const kw = q.trim().toLowerCase();
      const matchedProjects = st.projects.filter((p) => {
        if (!kw) return true;
        return `${p.title || ""} ${p.dir || ""}`.toLowerCase().includes(kw);
      });
      const matchedBooks = st.articleBooks.filter((bk) => {
        if (!kw) return true;
        return `${bk.title || ""} ${bk.bookDir || ""}`.toLowerCase().includes(kw);
      });

      if (!matchedProjects.length && !matchedBooks.length) {
        listEl.appendChild(el("div", { class: "muted", style: { padding: "22px 12px", textAlign: "center", fontSize: "12.5px" } },
          kw ? "没有匹配的有声漫项目" : "暂无有声漫项目，点击下方「＋ 新建项目」即可开始"
        ));
        return;
      }

      for (const p of matchedProjects) {
        const isCur = p.dir === st.activeDir;
        listEl.appendChild(el("button", {
          type: "button",
          class: "cs-picker-item" + (isCur ? " is-active" : ""),
          onClick: async () => {
            closeModal();
            if (isCur) return;
            await api("POST", "/api/novel-studio/projects/open", { dir: p.dir }).catch(() => {});
            st.activeDir = p.dir;
            st.selectedKey = "";
            await loadTree(false);
          },
        },
          el("div", { class: "col", style: { gap: "2px", minWidth: "0", flex: "1" } },
            el("strong", { style: { fontSize: "13px", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" } }, `🎬 ${p.title || "未命名项目"}`),
            el("span", { class: "muted mono", style: { fontSize: "11px", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" } }, p.dir || "")
          ),
          isCur ? el("span", { class: "badge badge-accent" }, "当前项目") : null
        ));
      }

      if (matchedBooks.length) {
        listEl.appendChild(el("div", { class: "muted", style: { fontSize: "11.5px", fontWeight: "600", padding: "6px 4px 2px" } },
          "文章库中的小说 · 首次打开将建立独立有声漫项目（保留原稿）"
        ));
        for (const bk of matchedBooks) {
          listEl.appendChild(el("button", {
            type: "button",
            class: "cs-picker-item",
            onClick: async () => {
              closeModal();
              await openArticleBook(bk);
            },
          },
            el("div", { class: "col", style: { gap: "2px", minWidth: "0", flex: "1" } },
              el("strong", { style: { fontSize: "13px" } }, `📖 ${bk.title}`),
              el("span", { class: "muted", style: { fontSize: "11.5px" } }, `共 ${bk.totalChapters || 0} 章 · ${bk.bookDir || ""}`)
            ),
            el("span", { class: "badge" }, "转入有声漫")
          ));
        }
      }
    };

    searchIn.addEventListener("input", () => {
      q = searchIn.value;
      renderProjectList();
    });
    searchIn.addEventListener("keydown", (e) => {
      if (e.isComposing || e.keyCode === 229) return;
      if (e.key === "Escape") e.stopPropagation();
    });

    renderProjectList();
    showModal("🎬 切换有声漫项目", el("div", { class: "col", style: { gap: "10px", minWidth: "420px" } },
      searchIn,
      listEl
    ), [
      el("button", { type: "button", class: "btn btn-sm", onClick: () => { closeModal(); void openExistingProjectDir(); } }, "📂 打开本地目录"),
      el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => { closeModal(); openCreateProjectModal(); } }, "＋ 新建项目"),
      el("button", { type: "button", class: "btn btn-sm", onClick: closeModal }, "关闭"),
    ]);
    setTimeout(() => searchIn.focus({ preventScroll: true }), 30);
  }

  function setChapterScan(keys) {
    if (st.tab === "assets" && selectScanChapters) {
      selectScanChapters(keys);
      return;
    }
    scanRanges.set(st.activeDir, { scope: "range", keys });
    st.tab = "assets";
    paintMain();
  }

  function chapterMenu(event, chapter, adaptationPath = "") {
    const dir = st.activeDir;
    const keys = adaptationPath ? chapter.sourceChapters || [] : [chapter.key];
    const key = keys[0] || "";
    const open = tab => {
      st.tab = tab;
      if (tab === "read") st.readMode = adaptationPath ? "adaptation" : "original";
      void loadChapter(key, { adaptationPath });
    };
    const read = async () => {
      const q = new URLSearchParams({ dir, adaptation: st.adaptation, key, adaptationPath });
      return api("GET", `/api/novel-studio/chapter/read?${q}`);
    };
    const copy = async field => {
      try {
        const value = field === "title" ? chapter.title : (await read())[field];
        if (!value) return toast("本章暂无可复制的内容");
        toast(await copyText(value) ? "已复制" : "复制失败，请重试");
      } catch (err) { toast(err.message, { type: "error" }); }
    };
    const row = event.target.closest(".ns-ch-item");
    row?.classList.add("is-menu-open");
    openArticleContextMenu(event, [
      { header: chapter.title || key },
      { label: adaptationPath ? "阅读合集" : "阅读原文", icon: "阅", onClick: () => open("read") },
      { label: adaptationPath ? "编辑合集" : "改写本章", icon: "✎", onClick: () => open("rewrite") },
      { label: "分镜生图", icon: "▧", onClick: () => open("storyboard") },
      { label: "合成视频", icon: "▶", onClick: () => open("video") },
      { sep: true },
      { label: adaptationPath ? "盘点合集来源章节" : "盘点本章资产", icon: "◎",
        disabled: !keys.length || keys.length > 200, onClick: () => setChapterScan(keys) },
      !adaptationPath && { label: "从本章开始选", icon: "↳", onClick: () => openChapterFilterModal({
        title: "选择要盘点的章节", volumes: st.volumes, flatChapters: st.flatChapters,
        currentChapterKey: key, rangeStartKey: key, scanLimit: 200,
        onApply: selected => { if (dir === st.activeDir) setChapterScan(selected); },
      }) },
      !adaptationPath && { label: "查看本章资产", icon: "▦", onClick: () => {
        st.tab = "assets";
        paintMain(key);
      } },
      { sep: true },
      { label: "复制标题", icon: "⧉", onClick: () => void copy("title") },
      !adaptationPath && { label: "复制原文", onClick: () => void copy("original") },
      (chapter.hasAdaptation || adaptationPath) && { label: "复制改写稿", onClick: () => void copy("adaptationText") },
    ], { onClose: () => row?.classList.remove("is-menu-open") });
  }

  function chapterActions(ch, adaptationPath = "") {
    return el("button", {
      type: "button", class: "ns-ch-more", "aria-label": `${ch.title} 的更多操作`,
      "aria-haspopup": "menu", title: "更多操作（也可右键章节）",
      onClick: event => {
        event.stopPropagation();
        const rect = event.currentTarget.getBoundingClientRect();
        chapterMenu({ target: event.currentTarget, clientX: rect.right, clientY: rect.top }, ch, adaptationPath);
        document.querySelector(".ic-ctx-menu button:not(:disabled)")?.focus();
      },
    }, "•••");
  }

  function resetBookSelection() {
    st.selectedKey = "";
    st.selectedAdaptationPath = "";
    st.adaptation = "";
    st.searchQ = "";
    st.collapsedVols.clear();
    st.volRenderLimits.clear();
    st.readMode = "original";
    st.sidebarCollapsed = false;
  }

  async function openArticleBook(bk) {
    try {
      const res = await api("POST", "/api/novel-studio/migrate-article-book", {
        articleBookDir: bk.bookDir, vaultDir: bk.vaultDir,
      });
      resetBookSelection();
      st.tab = "read";
      await loadProjects(res.dir);
      if (!res.existing) toast("已创建独立小说项目，文章库原件已保留。两边的编辑互不影响。");
    } catch (e) {
      toast(e?.message || "打开小说失败", { type: "error" });
    }
  }

  function paintSidebar() {
    const prevTree = sidebar.querySelector(".ns-tree");
    const prevScroll = prevTree ? prevTree.scrollTop : 0;
    clear(sidebar);
    sidebar.classList.toggle("is-collapsed", st.sidebarCollapsed);
    if (st.sidebarCollapsed) return;

    const activeProj = st.projects.find((p) => p.dir === st.activeDir);
    const projTitleText = activeProj?.title || st.manifest?.title || (st.projects.length || st.articleBooks.length ? "选择有声漫项目" : "暂无有声漫项目");
    const projPickerBtn = el("button", {
      type: "button",
      class: "cs-proj-trigger",
      "aria-label": "切换有声漫项目",
      title: st.activeDir ? `${projTitleText}\n${st.activeDir}（点击搜索或切换项目）` : "点击选择或新建有声漫项目",
      onClick: openProjectSwitcherModal,
    },
      el("span", { class: "cs-proj-trigger-label" }, `🎬 ${projTitleText}`),
      el("span", { class: "muted", style: { fontSize: "11px", flexShrink: "0" }, "aria-hidden": "true" },
        st.projects.length + st.articleBooks.length > 1 ? `(${st.projects.length}) ▾` : "▾"
      )
    );

    const head = el("div", { class: "ns-side-head" },
      el("div", { class: "row", style: { gap: "4px" } },
        projPickerBtn,
        el("button", { type: "button", class: "btn btn-sm", title: "新建有声漫项目（自选目录）", onClick: openCreateProjectModal }, "＋"),
        el("button", { type: "button", class: "btn btn-sm", title: "打开已有本地项目目录", onClick: () => void openExistingProjectDir() }, "📂")
      )
    );

    const qIn = el("input", {
      class: "input",
      style: { height: "28px", fontSize: "12px", margin: "8px 10px 4px", width: "calc(100% - 20px)" },
      placeholder: "搜索章节…",
      value: st.searchQ,
    });
    qIn.addEventListener("input", () => { st.searchQ = qIn.value; renderTreeList(); });

    const treeBox = el("div", { class: "ns-tree" });
    const renderTreeList = () => {
      const savedScroll = treeBox.scrollTop;
      clear(treeBox);
      if (!st.activeDir) return;
      const q = st.searchQ.trim().toLowerCase();
      const showVolHeaders = st.volumes.length > 1 || (st.volumes[0] && st.volumes[0].title !== "正文");
      const frag = document.createDocumentFragment();
      st.volumes.forEach((vol) => {
        const allChs = vol.chapters || [];
        const chs = q ? allChs.filter((c) => (c.title || "").toLowerCase().includes(q)) : allChs;
        if (q && !chs.length) return;
        const isCollapsed = !q && st.collapsedVols.has(vol.dir);
        if (showVolHeaders) {
          frag.appendChild(el("div", {
            class: "ns-vol-row",
            onClick: () => {
              if (st.collapsedVols.has(vol.dir)) st.collapsedVols.delete(vol.dir);
              else st.collapsedVols.add(vol.dir);
              renderTreeList();
            },
          },
            el("span", { style: { fontSize: "10px", width: "12px" } }, isCollapsed ? "▸" : "▾"),
            el("strong", { style: { flex: "1", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" } }, vol.title),
            el("span", { class: "muted mono", style: { fontSize: "10.5px" } }, `${vol.totalChapters}`)
          ));
        }
        if (!isCollapsed) {
          const selIdx = (!q && !st.selectedAdaptationPath) ? chs.findIndex((c) => c.key === st.selectedKey) : -1;
          const storedLim = st.volRenderLimits.get(vol.dir) || 250;
          const limit = Math.max(storedLim, selIdx >= 0 ? selIdx + 60 : 250);
          const slice = chs.slice(0, limit);
          slice.forEach((ch) => {
            const isSel = ch.key === st.selectedKey && !st.selectedAdaptationPath;
            const meta = getChapterStageBadge(ch);
            frag.appendChild(el("div", {
              class: `ns-ch-item${isSel ? " is-active" : ""}${showVolHeaders ? " is-indented" : ""}`,
              dataset: { key: ch.key },
              onContextmenu: e => chapterMenu(e, ch),
              onClick: () => {
                if (st.tab === "assets") scanRanges.set(st.activeDir, { scope: "range", keys: [ch.key] });
                void loadChapter(ch.key);
              },
            },
              el("span", { class: `ns-dot ${meta.dotCls}`, title: meta.label }),
              el("span", { class: "ns-ch-name", title: ch.title }, ch.title),
              meta.key !== "draft" ? el("span", { class: `ns-ch-stage-tag ${meta.tagCls}`.trim() }, meta.shortLabel) : null,
              chapterActions(ch)
            ));
          });
          if (chs.length > limit) {
            const rest = chs.length - limit;
            frag.appendChild(el("div", { class: "ns-tree-more" },
              el("button", { type: "button", class: "pc-link-btn", style: { fontSize: "11.5px" }, onClick: () => { st.volRenderLimits.set(vol.dir, limit + 300); renderTreeList(); } }, `展开更多（剩余 ${rest}）`),
              el("button", { type: "button", class: "pc-link-btn muted", style: { fontSize: "11px" }, onClick: () => { st.volRenderLimits.set(vol.dir, chs.length); renderTreeList(); } }, "全部")
            ));
          }
        }
      });

      if (st.bundles.length > 0 && !q) {
        frag.appendChild(el("div", { class: "ns-vol-row", style: { marginTop: "8px" } },
          el("strong", null, `📦 合集改写 (${st.bundles.length})`)
        ));
        st.bundles.forEach((b) => {
          const isSel = st.selectedAdaptationPath === b.path;
          const bMeta = getChapterStageBadge({ ...b, hasAdaptation: true });
          frag.appendChild(el("div", {
            class: `ns-ch-item is-indented${isSel ? " is-active" : ""}`,
            dataset: { adaptPath: b.path },
            onContextmenu: e => chapterMenu(e, b, b.path),
            onClick: () => void loadChapter(b.sourceChapters?.[0] || "", { adaptationPath: b.path }),
          },
            el("span", { class: `ns-dot ${bMeta.dotCls}`, title: bMeta.label }),
            el("span", { class: "ns-ch-name", title: b.title }, b.title),
            el("span", { class: `ns-ch-stage-tag ${bMeta.tagCls}`.trim() }, bMeta.shortLabel),
            chapterActions(b, b.path)
          ));
        });
      }

      if (!st.flatChapters.length) {
        frag.appendChild(el("div", { class: "muted", style: { padding: "24px 12px", textAlign: "center", fontSize: "12px" } }, "尚未导入章节，点击下方导入小说或新卷"));
      }
      treeBox.appendChild(frag);
      if (savedScroll > 0) treeBox.scrollTop = savedScroll;
    };
    renderTreeList();

    const foot = st.activeDir ? el("div", { class: "ns-side-foot" },
      el("button", { type: "button", class: "btn btn-sm btn-primary", style: { flex: "1" }, onClick: openImportIntoProject }, "＋ 导入小说 / 新卷"),
      el("button", {
        type: "button",
        class: "btn btn-sm",
        title: "在文件管理器中打开项目目录",
        onClick: () => void api("POST", "/api/novel-studio/projects/reveal", { dir: st.activeDir }).catch((e) => toast(e?.message || "打开失败")),
      }, "📂")
    ) : null;

    sidebar.append(...[head, st.activeDir ? qIn : null, treeBox, foot].filter(Boolean));
    if (prevScroll > 0) treeBox.scrollTop = prevScroll;
  }

  function renderOverview(stage) {
    clear(stage);
    const m = st.manifest || {};
    const total = st.flatChapters.length;
    const rwCnt = st.flatChapters.filter((c) => c.hasAdaptation).length;
    const plannedCnt = st.flatChapters.filter((c) => Boolean(c.batchId || c.canvasId || c.status === "planned" || c.status === "done" || (c.doneImages || 0) > 0)).length;
    const doneCnt = st.flatChapters.filter((c) => c.status === "done" || (c.doneImages || 0) > 0).length;
    const videoCnt = st.flatChapters.filter((c) => Boolean(c.videoPath)).length;
    const curKit = st.kits.find((k) => k.id === m.assetKitId);
    const kitPickerBtn = el("button", {
      type: "button",
      class: "cs-proj-trigger",
      style: { flex: "0 1 auto", maxWidth: "280px" },
      onClick: () => {
        openAssetKitPickerModal({
          currentValue: curKit?.id || "",
          allowAutoNew: false,
          onPick: async (nextId) => {
            await api("POST", "/api/novel-studio/projects/meta", { dir: st.activeDir, assetKitId: nextId });
            await loadTree();
          },
        });
      },
    },
      el("span", { class: "cs-proj-trigger-label" }, curKit ? `📦 ${curKit.name}` : "— 未关联资产库（点击选择） —"),
      el("span", { class: "muted", "aria-hidden": "true" }, "▾")
    );

    const curFlat = st.flatChapters.find((c) => c.key === st.selectedKey);
    const curHasImages = Boolean(
      (Number(st.chapterData?.doneImages ?? curFlat?.doneImages ?? 0) || 0) > 0 ||
      curFlat?.status === "done" ||
      st.chapterData?.videoPath ||
      curFlat?.videoPath
    );

    const pipelineCards = el("div", { class: "cs-overview-pipe" },
      el("button", { type: "button", class: "cs-overview-pipe-card", onClick: () => { st.tab = "read"; paintMain(); } },
        el("strong", { style: { fontSize: "12.5px" } }, "① 导入与拆章"),
        el("span", { class: "muted", style: { fontSize: "11.5px" } }, total > 0 ? `已拆 ${st.volumes.length} 卷 · ${total} 章` : "点击导入小说原文")
      ),
      el("button", { type: "button", class: "cs-overview-pipe-card", onClick: () => { st.tab = "rewrite"; paintMain(); } },
        el("strong", { style: { fontSize: "12.5px" } }, "② 剧本改写"),
        el("span", { class: "muted", style: { fontSize: "11.5px" } }, `已改写 ${rwCnt} / ${total} 章`)
      ),
      el("button", { type: "button", class: "cs-overview-pipe-card", onClick: () => { st.tab = "assets"; paintMain(); } },
        el("strong", { style: { fontSize: "12.5px" } }, "③ 角色与资产定妆"),
        el("span", { class: "muted", style: { fontSize: "11.5px" } },
          st.readiness.charCount > 0 ? `${st.readiness.charCount} 角色 · ${st.readiness.castCount} 已定妆` : "提取出场角色与三视图"
        )
      ),
      el("button", { type: "button", class: "cs-overview-pipe-card", onClick: () => { st.tab = "storyboard"; paintMain(); } },
        el("strong", { style: { fontSize: "12.5px" } }, "④ 分镜与批量生图"),
        el("span", { class: "muted", style: { fontSize: "11.5px" } }, plannedCnt > 0 ? `已拆镜 ${plannedCnt} 章 · 已出图 ${doneCnt} 章` : "内联拆解分镜与批量生图")
      ),
      el("button", {
        type: "button",
        class: "cs-overview-pipe-card",
        onClick: () => {
          st.tab = "video";
          paintMain();
        },
      },
        el("strong", { style: { fontSize: "12.5px" } }, "⑤ 配音合成有声漫"),
        el("span", { class: "muted", style: { fontSize: "11.5px" } },
          videoCnt > 0 ? `已成片 ${videoCnt} 章 · 查看或继续合成` : (doneCnt > 0 ? "多角色配音直出 60fps 视频 →" : "先完成分镜出图后合成视频")
        )
      )
    );

    const wrap = el("div", { class: "nsas-shell" },
      el("div", { class: "anb-hero", style: { flexDirection: "column", alignItems: "stretch" } },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "flex-start", gap: "12px", flexWrap: "wrap" } },
          el("div", { class: "col", style: { gap: "8px", flex: "1", minWidth: "240px" } },
            el("h1", { style: { margin: 0, fontSize: "22px" } }, `🎬 ${m.title || "未命名有声漫"}`),
            el("div", { class: "muted mono", style: { fontSize: "11.5px", cursor: "pointer" }, title: "点击打开目录", onClick: () => void api("POST", "/api/novel-studio/projects/reveal", { dir: st.activeDir }) }, `📂 ${st.activeDir}`),
            el("div", { class: "row", style: { gap: "10px", alignItems: "center", flexWrap: "wrap" } },
              kitPickerBtn,
              curKit ? el("button", { type: "button", class: "pc-link-btn", onClick: () => openLinkedAssetKit(curKit.id, "overview") }, "独立打开资产库 →") : null
            ),
            el("div", { class: "muted", style: { fontSize: "12.5px" } },
              `共 ${st.volumes.length} 卷 · ${total} 章 · 已改写 ${rwCnt} 章 · 已出图 ${doneCnt} 章 · 已成片 ${videoCnt} 章`
            )
          ),
          el("div", { class: "row", style: { gap: "8px", alignItems: "flex-start", flexWrap: "wrap" } },
            el("button", { type: "button", class: "btn", onClick: openImportIntoProject }, "＋ 导入小说 / 新卷"),
            el("button", { type: "button", class: "btn", onClick: () => { st.tab = "assets"; paintMain(); } }, "🎭 角色与资产定妆"),
            curHasImages
              ? el("button", { type: "button", class: "btn btn-primary", onClick: () => { st.tab = "video"; paintMain(); } }, "🎞️ 配音成片 →")
              : el("button", { type: "button", class: "btn btn-primary", onClick: () => goStoryboardInPlace() }, "🎬 分镜生图")
          )
        ),
        pipelineCards
      ),
      st.flatChapters.length === 0
        ? renderCenteredImportPrompt("还没有导入小说章节，点击下方按钮即可导入小说或直接粘贴原文并自动拆章。")
        : el("div", { class: "anb-list" },
            ...st.flatChapters.map((ch, idx) => {
              const badge = getChapterStageBadge(ch);
              return el("div", { class: "anb-row" },
                el("span", { class: "anb-seq mono muted" }, String(idx + 1).padStart(3, "0")),
                el("div", { class: "anb-row-main", onClick: () => { st.tab = "read"; void loadChapter(ch.key); } },
                  el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
                    el("strong", { class: "anb-row-title" }, ch.title),
                    ch.hookScore >= 4 ? el("span", { class: "anb-st is-done" }, `${"★".repeat(ch.hookScore)} 名场面`) : null
                  ),
                  el("span", { class: "anb-row-prev muted" }, ch.summary || ch.preview || "")
                ),
                el("span", { class: `anb-st ${badge.badgeCls}` }, badge.label),
                el("button", { type: "button", class: "btn btn-sm", onClick: () => { st.tab = "read"; void loadChapter(ch.key); } }, "读"),
                el("button", { type: "button", class: "btn btn-sm", onClick: () => { st.tab = "rewrite"; void loadChapter(ch.key); } }, "改"),
                el("button", { type: "button", class: "btn btn-sm", onClick: () => { st.tab = "storyboard"; void loadChapter(ch.key); } }, "分镜"),
                el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => { st.tab = "video"; void loadChapter(ch.key); } }, "配音成片")
              );
            })
          )
    );
    stage.appendChild(wrap);
  }

  function paintMain(focusAssetChapter = "") {
    const assetFocus = normalizeAssetFocusTarget(focusAssetChapter);
    saveStudioState();
    cleanupTab();
    clear(main);
    if (!st.activeDir) {
      const migrateBox = st.articleBooks.length > 0 ? el("div", { class: "col", style: { gap: "6px", marginTop: "16px", maxWidth: "560px", width: "100%" } },
        el("div", { class: "muted", style: { fontSize: "12px" } }, "文章库中的小说 · 首次打开自动建立独立有声漫项目，原件保留"),
        ...st.articleBooks.map((bk) => el("div", { class: "pc-art-link-banner" },
          el("span", null, `📖 ${bk.title}（${bk.totalChapters} 章）`),
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            onClick: () => void openArticleBook(bk),
          }, "转入有声漫")
        ))
      ) : null;

      main.appendChild(el("div", { class: "ns-empty-stage" },
        el("div", { style: { fontSize: "42px" } }, "🎬"),
        el("h2", { style: { margin: 0 } }, "欢迎来到有声漫工作台"),
        el("p", { class: "muted", style: { margin: 0, maxWidth: "540px", textAlign: "center", lineHeight: "1.6", fontSize: "13px" } },
          "把整本或单章小说一站式制作成多角色配音有声漫：导入小说自动拆章 → AI 改写漫剧脚本并盘点角色定妆 → 一键进入分镜出图与多角色配音视频合成。"
        ),
        el("div", { class: "cs-empty-steps" },
          el("div", { class: "cs-empty-step-card" },
            el("div", { class: "cs-empty-step-num" }, el("span", { class: "cs-empty-step-badge" }, "1"), el("span", null, "导入小说自动拆章")),
            el("span", { class: "muted", style: { fontSize: "12px", lineHeight: "1.55" } }, "支持 TXT / Markdown / 多卷目录导入，严格隔离原稿与剧本，随时对照阅读。")
          ),
          el("div", { class: "cs-empty-step-card" },
            el("div", { class: "cs-empty-step-num" }, el("span", { class: "cs-empty-step-badge" }, "2"), el("span", null, "AI 改写脚本与角色定妆")),
            el("span", { class: "muted", style: { fontSize: "12px", lineHeight: "1.55" } }, "单章或批量改写漫剧脚本，通盘提取出场角色、道具与场景并生成三视图定妆。")
          ),
          el("div", { class: "cs-empty-step-card" },
            el("div", { class: "cs-empty-step-num" }, el("span", { class: "cs-empty-step-badge" }, "3"), el("span", null, "分镜出图与配音合成")),
            el("span", { class: "muted", style: { fontSize: "12px", lineHeight: "1.55" } }, "一键携带定妆资产进入分镜导演台批量生图，搭配多角色音色直出有声漫视频。")
          )
        ),
        el("div", { class: "ns-empty-cta-stack" },
          el("button", { type: "button", class: "btn btn-primary ns-import-hero-btn", onClick: openImportIntoProject }, "📖 导入小说开始创作"),
          el("div", { class: "muted", style: { fontSize: "12px" } }, "支持 TXT / Markdown / DOCX / EPUB 或直接粘贴原文，自动建项目并智能拆章"),
          el("div", { class: "row", style: { gap: "10px", marginTop: "4px", justifyContent: "center", flexWrap: "wrap" } },
            el("button", { type: "button", class: "btn btn-sm", onClick: openCreateProjectModal }, "＋ 新建空白项目"),
            el("button", { type: "button", class: "btn btn-sm", onClick: () => void openExistingProjectDir() }, "📂 打开已有目录")
          )
        ),
        migrateBox
      ));
      return;
    }

    const makeStepTab = (id, num, lbl, dotKey = "", { title = "", onClick = null } = {}) => el("button", {
      type: "button",
      class: "ns-tab-btn ns-tab-step" + (id && st.tab === id ? " is-active" : ""),
      title: title || lbl,
      onClick: onClick || (() => { st.tab = id; paintMain(); if (id === "read") void refreshReadiness(); }),
    },
      num ? el("span", { class: "ns-step-num" }, String(num)) : null,
      el("span", null, lbl),
      dotKey ? el("span", { class: "ns-status-dot", "data-ns-dot": dotKey, "aria-hidden": "true" }) : null
    );
    const kitPill = el("button", {
      type: "button",
      class: "ns-kit-pill",
      "data-ns-kit-pill": "1",
      onClick: () => {
        if (st.readiness.charCount === 0 && !st.manifest?.assetKitId) {
          st.tab = "assets";
          paintMain();
        } else {
          openLinkedAssetKit();
        }
      },
    }, "📦 检查资产库…");
    // Keep the picker outside the tab body. Changing style must not remount
    // the manuscript editor or discard an in-progress asset edit.
    const projectDir = st.activeDir;
    const linkedKit = () => st.kits.find(k => k.id === st.manifest?.assetKitId);
    let workspace;
    const styleBtn = createStyleCoverButton({
      compact: true, caption: "默认画风",
      value: st.manifest?.defaultStyleId || linkedKit()?.defaultStyleId || "",
      empty: "清除默认画风",
      onChange: async id => {
        if (workspace && !await workspace.flush()) return false;
        if (!styleBtn.isConnected || projectDir !== st.activeDir) return false;
        await api("POST", "/api/novel-studio/projects/meta", { dir: projectDir, defaultStyleId: id });
        if (projectDir !== st.activeDir) return false;
        st.manifest.defaultStyleId = id;
        const kit = linkedKit();
        if (kit) kit.defaultStyleId = id;
        if (styleBtn.isConnected) await workspace?.reload();
        else main.querySelector(".ns-tab-group .ak-style-cover-btn")?.setValue(id);
      },
    });
    const navBar = el("div", { class: "ns-main-tabs" },
      el("div", { class: "ns-tab-group" },
        el("button", {
          type: "button",
          class: "btn btn-sm",
          title: "折叠/展开章节目录",
          onClick: () => { st.sidebarCollapsed = !st.sidebarCollapsed; saveStudioState(); paintSidebar(); },
        }, st.sidebarCollapsed ? "☰ 目录" : "☰"),
        makeStepTab("read", 1, "阅读拆章", "read", { title: "第一步：导入小说分卷拆章并对照阅读" }),
        el("span", { class: "ns-step-sep", "aria-hidden": "true" }, "›"),
        makeStepTab("rewrite", 2, "剧本改写", "rewrite", { title: "第二步：将章节改写为有声漫/漫剧脚本" }),
        el("span", { class: "ns-step-sep", "aria-hidden": "true" }, "›"),
        makeStepTab("assets", 3, "资产定妆", "assets", { title: "第三步：通盘提取角色、道具、场景并生成三视图定妆与配音" }),
        el("span", { class: "ns-step-sep", "aria-hidden": "true" }, "›"),
        makeStepTab("storyboard", 4, "分镜生图", "storyboard", { title: "第四步：在工作台内直接拆解 P1–PN 漫画分镜并批量生图" }),
        el("span", { class: "ns-step-sep", "aria-hidden": "true" }, "›"),
        makeStepTab("video", 5, "合成视频", "video", { title: "第五步：多角色配音演播并合成 60fps 有声漫 MP4" }),
        el("span", { class: "ns-step-divider", "aria-hidden": "true" }),
        makeStepTab("overview", 0, "总览", "", { title: "查看全书章节改写、出图与成片进度总览" }),
        styleBtn
      ),
      kitPill
    );

    const stage = el("div", { class: "ns-stage" });
    main.append(navBar, stage);
    syncNavStatus();

    const curIdx = st.flatChapters.findIndex((c) => c.key === st.selectedKey);
    const prevHandoff = curIdx > 0 ? (st.flatChapters[curIdx - 1]?.handoffSummary || "") : "";

    if (st.flatChapters.length === 0 && st.tab !== "overview") {
      stage.appendChild(renderCenteredImportPrompt());
      return;
    }

    if (st.tab === "read") {
      st.disposeTab = renderNovelReader(stage, {
        assetKit: st.readiness.kit?.id === st.manifest?.assetKitId ? st.readiness.kit : null,
        projectDir: st.activeDir,
        chapterData: st.chapterData,
        chapterIndex: Math.max(0, curIdx),
        totalChapters: st.flatChapters.length,
        mode: st.readMode,
        prefs: st.manifest?.readingPrefs,
        onModeChange: (m) => {
          st.readMode = m;
          void api("POST", "/api/novel-studio/reading-state", {
            dir: st.activeDir,
            lastRead: { chapterKey: st.selectedKey, mode: m },
          }).catch(() => {});
        },
        onPrefsChange: (p) => {
          if (st.manifest) st.manifest.readingPrefs = p;
          void api("POST", "/api/novel-studio/reading-state", { dir: st.activeDir, readingPrefs: p }).catch(() => {});
        },
        onPrev: () => stepChapter(-1),
        onNext: () => stepChapter(1),
        onGoRewrite: () => { st.tab = "rewrite"; paintMain(); },
        onTurnComic: () => goStoryboardInPlace(),
        onOriginalSaved: (res) => { if (res?.key) st.selectedKey = res.key; void loadTree(); },
        onImportNovel: openImportIntoProject,
      });
    } else if (st.tab === "rewrite") {
      st.disposeTab = renderNovelRewrite(stage, {
        projectDir: st.activeDir,
        adaptation: st.adaptation,
        adaptations: st.adaptations,
        recipe: st.recipe,
        volumes: st.volumes,
        flatChapters: st.flatChapters,
        chapterData: st.chapterData,
        prevHandoff,
        modRes,
        onAdaptationSwitch: async (name) => {
          st.adaptation = name;
          st.selectedAdaptationPath = "";
          await api("POST", "/api/novel-studio/projects/meta", { dir: st.activeDir, activeAdaptation: name }).catch(() => {});
          await loadTree();
        },
        onTreeRefresh: () => void refreshTreeMetadataOnly(),
        onOpenChapter: (k, opts) => void loadChapter(k, opts),
        onTurnComic: () => goStoryboardInPlace(),
      });
    } else if (st.tab === "assets") {
      if (!scanRanges.has(st.activeDir)) scanRanges.set(st.activeDir, {});
      st.disposeTab = renderNovelAssetsScan(stage, {
        scanRange: scanRanges.get(st.activeDir),
        onRangeReady: select => { selectScanChapters = select; },
        projectDir: st.activeDir,
        manifest: st.manifest,
        volumes: st.volumes,
        flatChapters: st.flatChapters,
        currentChapterKey: st.selectedKey,
        focusAssetChapter: assetFocus.id ? "" : assetFocus.chapterKey,
        focusAssetTarget: assetFocus.id ? assetFocus : null,
        modRes,
        ctx,
        returnToNovel: getReturnToNovelPayload("assets"),
        onWorkspaceReady: controls => { workspace = controls; },
        onKitLoaded: kit => {
          const summary = linkedKit();
          if (summary) summary.defaultStyleId = kit.defaultStyleId;
          styleBtn.setValue(st.manifest.defaultStyleId || kit.defaultStyleId);
        },
        onApplied: (kitId) => {
          if (st.manifest && kitId) st.manifest.assetKitId = kitId;
          void refreshReadiness();
        },
      });
      if (assetFocus.kind && assetFocus.id) {
        startAssetFocusLocator(stage, assetFocus);
      }
    } else if (st.tab === "storyboard") {
      st.disposeTab = renderComicStoryboard(stage, {
        projectDir: st.activeDir,
        manifest: st.manifest,
        adaptation: st.adaptation,
        recipe: st.recipe,
        chapterData: st.chapterData,
        flatChapters: st.flatChapters,
        assetKit: st.readiness.kit?.id === st.manifest?.assetKitId ? st.readiness.kit : null,
        modRes,
        onGoTab: (nextTab, focusChKey = "") => {
          if (!validTabs.has(nextTab)) return;
          st.tab = nextTab;
          paintMain(focusChKey);
        },
        onKitUpdated: (nextKit) => {
          if (nextKit && nextKit.id && nextKit.id === st.manifest?.assetKitId) {
            const chars = Array.isArray(nextKit.characters) ? nextKit.characters : [];
            st.readiness = {
              ...st.readiness,
              loaded: true,
              kit: nextKit,
              charCount: chars.length,
              castCount: chars.filter(charHasTurnaround).length,
            };
            syncNavStatus();
          } else {
            void refreshReadiness();
          }
        },
        onImportNovel: openImportIntoProject,
        onTreeRefresh: () => void refreshTreeMetadataOnly(),
        onStatusChange: () => {
          updateSidebarDots();
          syncNavStatus();
        },
      });
    } else if (st.tab === "video") {
      st.disposeTab = renderComicVideo(stage, {
        projectDir: st.activeDir,
        manifest: st.manifest,
        adaptation: st.adaptation,
        recipe: st.recipe,
        chapterData: st.chapterData,
        flatChapters: st.flatChapters,
        assetKit: st.readiness.kit?.id === st.manifest?.assetKitId ? st.readiness.kit : null,
        modRes,
        onGoTab: (nextTab, focusChKey = "") => {
          if (!validTabs.has(nextTab)) return;
          st.tab = nextTab;
          paintMain(focusChKey);
        },
        onSelectChapter: (chKey) => {
          if (chKey) void loadChapter(chKey);
        },
        onTreeRefresh: () => void refreshTreeMetadataOnly(),
        onStatusChange: () => {
          updateSidebarDots();
          syncNavStatus();
        },
      });
    } else {
      renderOverview(stage);
    }
  }

  function paintAll() {
    paintSidebar();
    paintMain();
  }

  await loadProjects(initialProjectDir, startAtFirst);
  return {
    refreshArticleBooks: async () => {
      try {
        const res = await api("GET", "/api/article/novel/books?studio=1");
        st.articleBooks = res.items || [];
        paintSidebar();
        if (!st.activeDir) paintMain();
      } catch (e) { toast(e?.message || "刷新文章书目失败", { type: "error" }); }
    },
    openProject: async (dir, tab = "", chapterKey = "", firstChapter = false) => {
      if (firstChapter || (dir && dir !== st.activeDir)) resetBookSelection();
      const prevKey = st.selectedKey;
      if (validTabs.has(tab)) st.tab = tab;
      if (chapterKey) st.selectedKey = chapterKey;
      saveStudioState();
      if (dir && (firstChapter || dir !== st.activeDir)) {
        await loadProjects(dir, firstChapter);
      } else if (chapterKey && chapterKey !== prevKey) {
        await loadChapter(chapterKey);
      } else {
        paintMain();
      }
    },
    dispose: () => cleanupTab(),
  };
}
