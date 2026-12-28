import { chooseComicContinuation } from "./comic-continuation.js";
import { prepareComicAssets } from "./novel-comic.js";
import { chapterNarrator, chapterStyle } from "./chapter-movie.js";
import { openArticleContextMenu } from "./article-links.js";
import { openChapterFilterModal } from "./novel-chapter-picker.js";
import { api, clear, closeModal, copyText, el, pulseAnchor, showModal, toast } from "../api.js";
import { openNovelImportModal } from "./article-novel-import.js";
import { renderNovelAssetsScan } from "./novel-assets-scan.js";
import { renderNovelReader } from "./novel-reader.js";
import { renderNovelRewrite } from "./novel-rewrite.js";
import { createStyleCoverButton } from "./asset-style-picker.js";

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
 * Full-lifecycle Novel Studio mounted inside the Article view's "📖 小说" sub-mode (#660-#664).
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
  onSwitchToNotes = null,
} = {}) {
  clear(host);
  const savedState = loadSavedNovelStudioState();
  const validTabs = new Set(["read", "rewrite", "assets", "overview"]);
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

  function cleanupTab() {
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
      const dot = row.querySelector(".ns-dot");
      if (!dot) return;
      let dotCls = "is-draft";
      let dotTitle = "未改写";
      if (ch.status === "done") { dotCls = "is-done"; dotTitle = `已出图 ${ch.doneImages || ""} 页`; }
      else if (ch.hasAdaptation) { dotCls = "is-rw"; dotTitle = "已改写"; }
      dot.className = `ns-dot ${dotCls}`;
      dot.title = dotTitle;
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
      projectDir: st.activeDir,
      chapterKey: st.selectedKey || "",
      tab: tabOverride || (st.tab === "assets" ? "rewrite" : st.tab) || "rewrite",
      title: st.manifest?.title || "小说工坊",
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
    const rwDot = main.querySelector("[data-ns-dot='rewrite']");
    if (rwDot) {
      const hasAnyRw = st.flatChapters.some((c) => c.hasAdaptation);
      rwDot.className = "ns-status-dot" + (hasAnyRw ? " is-ok" : "");
    }
    const asDot = main.querySelector("[data-ns-dot='assets']");
    if (asDot) {
      if (rd.charCount > 0) asDot.className = "ns-status-dot is-ok";
      else if (rd.pendingScanCount > 0) asDot.className = "ns-status-dot is-warn";
      else asDot.className = "ns-status-dot";
    }
    const pill = main.querySelector("[data-ns-kit-pill]");
    if (pill) {
      if (!rd.loaded) {
        pill.className = "ns-kit-pill";
        pill.textContent = "📦 检查资产库…";
      } else if (rd.charCount === 0 && rd.pendingScanCount > 0) {
        pill.className = "ns-kit-pill is-warn";
        pill.textContent = `🎭 旧盘点 ${rd.pendingScanCount} 项`;
        pill.title = "打开盘点页，自动导入已有记录";
      } else if (rd.charCount === 0) {
        pill.className = "ns-kit-pill";
        pill.textContent = "📦 资产库 · 0 角色";
        pill.title = "尚未建立角色资产，点击前往通盘资产盘点";
      } else if (rd.castCount === 0) {
        pill.className = "ns-kit-pill is-warn";
        pill.textContent = `📦 ${rd.charCount} 角色 · 0 定妆`;
        pill.title = "已入库但尚未生成定妆照，点击前往资产库定妆";
      } else {
        pill.className = "ns-kit-pill is-ok";
        pill.textContent = `✓ ${rd.charCount} 角色 · ${rd.castCount} 定妆`;
        pill.title = "点击打开关联资产库";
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

  let checkingComic = false;
  async function turnCurrentToComic(current = st.chapterData, stillSaved = () => true, rebuildFor = "") {
    if (checkingComic) return;
    if (!current || st.loadingChapter) return toast("请先打开章节");
    const dir = st.activeDir, adaptation = st.adaptation, tab = st.tab;
    const valid = () => main.isConnected && st.activeDir === dir && st.adaptation === adaptation && st.tab === tab &&
      st.chapterData === current && !st.loadingChapter && stillSaved();
    const action = (label, run, primary = false) => el("button", {
      type: "button", class: "btn btn-sm" + (primary ? " btn-primary" : ""),
      onClick: () => {
        closeModal();
        if (!valid()) return toast("文稿已变化，请重新检查");
        run();
      },
    }, label);
    const cancel = el("button", { type: "button", class: "btn btn-sm", onClick: closeModal }, "取消");
    const showIssues = (title, messages, label, run, optionalNotes = []) => showModal(title,
      el("div", { class: "ns-pf-body" },
        el("div", { class: "ns-pf-sub" }, [adaptation, current.adaptationTitle || current.title].join(" · ")),
        el("div", { class: "ns-pf-list", style: { maxHeight: "48vh", overflowY: "auto" } },
          ...messages.map(msg => el("div", { class: "ns-pf-row is-warn" },
            el("span", { class: "ns-pf-icon" }, "!"), el("span", { class: "ns-pf-title" }, msg))),
          ...(optionalNotes.length ? [
            el("div", { class: "ns-pf-tip", style: { marginTop: "6px" } }, "以下场景图片为可选项（无需补齐也可制作）："),
            ...optionalNotes.map(note => el("div", { class: "ns-pf-row is-info" },
              el("span", { class: "ns-pf-icon" }, "i"), el("span", { class: "ns-pf-detail" }, note.label || String(note)))),
          ] : []))
      ), [cancel, action(label, run, true)], { className: "ns-preflight-modal" });

    checkingComic = true;
    const btn = main.querySelector("[data-make-comic]");
    const originalLabel = btn?.textContent;
    if (btn) { btn.disabled = true; btn.textContent = "检查中…"; }
    try {
      const q = new URLSearchParams({ dir, adaptation });
      if (current.key) q.set("key", current.key);
      if (current.adaptationPath) q.set("adaptationPath", current.adaptationPath);
      const cd = await api("GET", "/api/novel-studio/chapter/read?" + q);
      if (!valid()) return;
      if (!cd.adaptationText?.trim() || !cd.adaptationPath) {
        return showIssues("请先完成改写稿", ["本章还没有可用的改写稿，请先改写或手动填写并保存。"],
          "去改写", () => { st.tab = "rewrite"; paintMain(); });
      }
      const existing = cd.adaptationMeta?.canvasId || "";
      if (rebuildFor && rebuildFor !== existing) return toast("本章的关联画布已变化，请重新打开");
      if (existing && !rebuildFor) {
        const rebuild = () => turnCurrentToComic(current, stillSaved, existing);
        const { items } = await api("GET", "/api/docs/canvas?scope=all");
        if (!valid()) return;
        if (!items?.some(d => d.id === existing)) {
          return showIssues("找不到原画布", ["原画布可能已删除，可以使用当前改写稿与最新资产重新制作。"], "新建画布", rebuild);
        }
        const { doc } = await api("GET", "/api/docs/canvas/" + encodeURIComponent(existing));
        if (!valid()) return;
        const data = typeof doc.data === "string" ? JSON.parse(doc.data) : doc.data;
        const source = data.nodes?.find(n => n.type === "novel_source");
        const ref = source?.novelStudioRef;
        if (ref?.adaptationPath !== cd.adaptationPath || ref?.adaptation !== adaptation || ref?.projectDir !== dir) {
          return showIssues("画布与当前改写稿不匹配", ["新建画布将保留原画布的内容。"], "新建画布", rebuild);
        }
        const resume = () => ctx.go("canvas", { fromNovelStudio: { projectDir: dir, canvasId: existing, preserveSnapshot: true } });
        return chooseComicContinuation({
          title: cd.adaptationTitle || cd.title,
          changed: source.novelText?.trim() !== cd.adaptationText.trim(),
          action, cancel, resume, rebuild,
        });
      }
      if (cd.readerLookError) throw new Error("无法读取造型关联，已暂停制作，避免使用错误造型");
      const project = rebuildFor
        ? (await api("GET", "/api/novel-studio/tree?" + new URLSearchParams({ dir, adaptation }), null, { noCache: true })).manifest
        : st.manifest;
      if (!valid()) return;
      const kitId = project?.assetKitId;
      const kit = kitId ? (await api("GET", "/api/asset-kits/" + encodeURIComponent(kitId), null, { noCache: true })).kit : null;
      const input = kit && await prepareComicAssets(cd, kit);
      if (!valid()) return;
      if (input?.missing.length) {
        const stale = input.missing.some(msg => msg.includes("造型已失效"));
        return showIssues("请先完成本章图片设计", input.missing, stale ? "检查造型关联" : "去完成图片设计", () => {
          if (stale) { st.chapterData = cd; st.readiness.kit = kit; st.readMode = "adaptation"; st.tab = "read"; paintMain(); }
          else { st.tab = "assets"; paintMain(cd.key); }
        }, input.sceneFallbacks || []);
      }
      if (!input || !(input.characters.length || input.scenes.length || input.props.length)) {
        return showIssues("请先盘点本章资产", ["未找到与本稿关联的角色、场景或道具。请先盘点并完成图片设计。"],
          "去盘点", () => { st.tab = "assets"; paintMain(cd.key); });
      }
      const { sceneFallbacks = [], ...preparedAssets } = input;
      if (sceneFallbacks.length) {
        const names = sceneFallbacks.slice(0, 2).map(s => s.name).filter(Boolean).join("、");
        const suffix = sceneFallbacks.length > 2 ? ` 等 ${sceneFallbacks.length} 个场景` : "场景";
        toast(`已进入画布：${names ? `「${names}」` : ""}${suffix}未出参考图，将自动拼接场景文字提示词`);
      }
      const idx = st.flatChapters.findIndex(c => c.key === cd.key);
      const chapterTitle = cd.adaptationTitle || cd.title || "未命名章节";
      const style = chapterStyle(project?.defaultStyleId, kit, preparedAssets.characters);
      const effectivePov = cd.recipeNarrativePov || cd.adaptationMeta?.narrativePov || st.recipe?.narrativePov || project?.narrativePov || kit.narrativePov;
      return ctx.go("canvas", { fromNovelStudio: {
        comicPages: cd.comicPages,
        adaptationFormat: cd.adaptationFormat || "",
        projectDir: dir, bookTitle: project?.title || "未命名小说",
        assetKitId: kitId, defaultStyleId: style, narrativePov: effectivePov,
        adaptation, adaptationPath: cd.adaptationPath, chapterKey: cd.key, chapterTitle,
        seq: st.flatChapters[idx]?.seq || Math.max(1, idx + 1), useAdaptation: true, canvasId: "",
        prevHandoffSummary: st.flatChapters[idx - 1]?.handoffSummary || "",
        expectedCanvasId: cd.adaptationMeta?.canvasId || "",
        prepared: { text: cd.adaptationText.trim(), ...preparedAssets, ...chapterNarrator(kit), defaultStyleId: style, eraSpec: kit.eraSpec, summary: kit.summary },
      } });
    } catch (err) {
      if (valid()) toast(err.message || "制作漫画检查失败，请重试", { type: "error" });
    } finally {
      checkingComic = false;
      if (btn) { btn.disabled = false; btn.textContent = originalLabel; }
    }
  }

  function openCreateProjectModal() {
    const titleIn = el("input", { class: "input", placeholder: "小说项目名称（如：凡人修仙传）" });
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
    const kitSel = el("select", { class: "select select-sm" },
      el("option", { value: "__new__", selected: true }, "✨ 自动创建同名资产库"),
      el("option", { value: "" }, "暂不关联"),
      ...st.kits.map((k) => el("option", { value: k.id }, `📦 ${k.name}`))
    );
    const cancelBtn = el("button", { type: "button", class: "btn btn-sm", onClick: () => closeModal() }, "取消");
    const createBtn = el("button", {
      type: "button",
      class: "btn btn-sm btn-primary",
      onClick: async () => {
        const title = titleIn.value.trim();
        if (!title) { toast("请输入小说名称", { type: "warn" }); return; }
        createBtn.disabled = true;
        try {
          const res = await api("POST", "/api/novel-studio/projects/create", {
            title,
            dir: dirIn.value.trim(),
            createSubdir: subChk.checked,
            createAssetKit: kitSel.value === "__new__",
            assetKitId: kitSel.value !== "__new__" ? kitSel.value : "",
          });
          closeModal();
          pulseAnchor();
          await loadProjects(res.dir);
        } catch (e) {
          createBtn.disabled = false;
          toast(e?.message || "创建失败", { type: "error" });
        }
      },
    }, "创建项目");
    showModal("📖 新建独立小说项目", el("div", { class: "col", style: { gap: "12px" } },
      el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "小说名称"), titleIn),
      el("div", { class: "col", style: { gap: "4px" } },
        el("span", { class: "muted", style: { fontSize: "12px" } }, "存放目录（可自由指定任意本地文件夹）"),
        el("div", { class: "row", style: { gap: "6px" } }, dirIn, pickBtn),
        el("label", { class: "row", style: { gap: "5px", alignItems: "center", fontSize: "11.5px" } }, subChk, el("span", { class: "muted" }, "在该目录下自动以小说名新建子文件夹"))
      ),
      el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "关联资产库"), kitSel)
    ), [cancelBtn, createBtn]);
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
    if (!st.activeDir) { openCreateProjectModal(); return; }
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

  function renderModeSwitcher() {
    return el("div", { class: "ns-mode-switch", role: "tablist" },
      el("button", { type: "button", class: "ns-mode-btn", onClick: () => { cleanupTab(); onSwitchToNotes?.(); } }, "📰 笔记"),
      el("button", { type: "button", class: "ns-mode-btn is-active" }, "📖 小说")
    );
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
      { label: "制作漫画", icon: "▧", onClick: async () => {
        try {
          const data = await read();
          if (dir !== st.activeDir) return;
          st.chapterData = data;
          st.selectedKey = key;
          st.selectedAdaptationPath = adaptationPath;
          updateSidebarActive();
          paintMain();
          await turnCurrentToComic(data);
        } catch (err) { toast(err.message, { type: "error" }); }
      } },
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

    const projSel = el("select", { class: "select select-sm", style: { flex: "1", minWidth: "0" }, "aria-label": "切换小说项目" },
      ...(st.projects.length
        ? st.projects.map((p) => el("option", { value: p.dir, selected: p.dir === st.activeDir }, `📖 ${p.title}`))
        : [el("option", { value: "" }, st.articleBooks.length ? "选择小说" : "— 暂无小说项目 —")]),
      st.articleBooks.length ? el("optgroup", { label: "文章库 · 首次打开创建独立副本" },
        ...st.articleBooks.map((bk, i) => el("option", { value: "article:" + i, title: bk.bookDir }, `${bk.title}（${bk.totalChapters} 章）`))
      ) : null
    );
    projSel.addEventListener("change", async () => {
      if (!projSel.value) return;
      if (projSel.value.startsWith("article:")) {
        const bk = st.articleBooks[Number(projSel.value.slice(8))];
        projSel.value = st.activeDir;
        projSel.disabled = true;
        try { await openArticleBook(bk); } finally { projSel.disabled = false; }
        return;
      }
      await api("POST", "/api/novel-studio/projects/open", { dir: projSel.value }).catch(() => {});
      st.activeDir = projSel.value;
      st.selectedKey = "";
      await loadTree(false);
    });

    const head = el("div", { class: "ns-side-head" },
      renderModeSwitcher(),
      el("div", { class: "row", style: { gap: "4px", marginTop: "8px" } },
        projSel,
        el("button", { type: "button", class: "btn btn-sm", title: "新建小说项目（自选目录）", onClick: openCreateProjectModal }, "＋"),
        el("button", { type: "button", class: "btn btn-sm", title: "打开已有本地小说目录", onClick: () => void openExistingProjectDir() }, "📂")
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
            let dotCls = "is-draft";
            let dotTitle = "未改写";
            if (ch.status === "done") { dotCls = "is-done"; dotTitle = `已出图 ${ch.doneImages || ""} 页`; }
            else if (ch.hasAdaptation) { dotCls = "is-rw"; dotTitle = "已改写"; }
            frag.appendChild(el("div", {
              class: `ns-ch-item${isSel ? " is-active" : ""}${showVolHeaders ? " is-indented" : ""}`,
              dataset: { key: ch.key },
              onContextmenu: e => chapterMenu(e, ch),
              onClick: () => {
                if (st.tab === "assets") scanRanges.set(st.activeDir, { scope: "range", keys: [ch.key] });
                void loadChapter(ch.key);
              },
            },
              el("span", { class: `ns-dot ${dotCls}`, title: dotTitle }),
              el("span", { class: "ns-ch-name", title: ch.title }, ch.title), chapterActions(ch)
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
          frag.appendChild(el("div", {
            class: `ns-ch-item is-indented${isSel ? " is-active" : ""}`,
            dataset: { adaptPath: b.path },
            onContextmenu: e => chapterMenu(e, b, b.path),
            onClick: () => void loadChapter(b.sourceChapters?.[0] || "", { adaptationPath: b.path }),
          },
            el("span", { class: `ns-dot ${b.status === "done" ? "is-done" : "is-rw"}` }),
            el("span", { class: "ns-ch-name", title: b.title }, b.title), chapterActions(b, b.path)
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
    const doneCnt = st.flatChapters.filter((c) => c.status === "done").length;
    const curKit = st.kits.find((k) => k.id === m.assetKitId);
    const kitSel = el("select", { class: "select select-sm" },
      el("option", { value: "", selected: !curKit }, "— 未关联资产库 —"),
      ...st.kits.map((k) => el("option", { value: k.id, selected: curKit?.id === k.id }, `📦 ${k.name}`))
    );
    kitSel.addEventListener("change", async () => {
      await api("POST", "/api/novel-studio/projects/meta", { dir: st.activeDir, assetKitId: kitSel.value });
      await loadTree();
    });

    const wrap = el("div", { class: "nsas-shell" },
      el("div", { class: "anb-hero" },
        el("div", { class: "col", style: { gap: "8px", flex: "1" } },
          el("h1", { style: { margin: 0, fontSize: "22px" } }, `📖 ${m.title || "未命名小说"}`),
          el("div", { class: "muted mono", style: { fontSize: "11.5px", cursor: "pointer" }, title: "点击打开目录", onClick: () => void api("POST", "/api/novel-studio/projects/reveal", { dir: st.activeDir }) }, `📂 ${st.activeDir}`),
          el("div", { class: "row", style: { gap: "10px", alignItems: "center", flexWrap: "wrap" } },
            kitSel,
            curKit ? el("button", { type: "button", class: "pc-link-btn", onClick: () => openLinkedAssetKit(curKit.id, "overview") }, "打开资产库 →") : null
          ),
          el("div", { class: "muted", style: { fontSize: "12.5px" } },
            `共 ${st.volumes.length} 卷 · ${total} 章 · 已改写 ${rwCnt} 章 · 已出图 ${doneCnt} 章`
          )
        ),
        el("div", { class: "row", style: { gap: "8px", alignItems: "flex-start" } },
          el("button", { type: "button", class: "btn", onClick: openImportIntoProject }, "＋ 导入小说 / 新卷"),
          el("button", { type: "button", class: "btn btn-primary", onClick: () => { st.tab = "assets"; paintMain(); } }, "🎭 通盘资产盘点")
        )
      ),
      el("div", { class: "anb-list" },
        ...st.flatChapters.map((ch, idx) => el("div", { class: "anb-row" },
          el("span", { class: "anb-seq mono muted" }, String(idx + 1).padStart(3, "0")),
          el("div", { class: "anb-row-main", onClick: () => { st.tab = "read"; void loadChapter(ch.key); } },
            el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
              el("strong", { class: "anb-row-title" }, ch.title),
              ch.hookScore >= 4 ? el("span", { class: "anb-st is-done" }, `${"★".repeat(ch.hookScore)} 名场面`) : null
            ),
            el("span", { class: "anb-row-prev muted" }, ch.summary || ch.preview || "")
          ),
          ch.status === "done"
            ? el("span", { class: "anb-st is-done" }, `✓ 已出图 ${ch.doneImages || ""}`)
            : (ch.hasAdaptation ? el("span", { class: "anb-st is-prog" }, "已改写") : el("span", { class: "anb-st is-draft" }, "未改写")),
          el("button", { type: "button", class: "btn btn-sm", onClick: () => { st.tab = "read"; void loadChapter(ch.key); } }, "读"),
          el("button", { type: "button", class: "btn btn-sm", onClick: () => { st.tab = "rewrite"; void loadChapter(ch.key); } }, "改"),
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            onClick: async () => {
              await loadChapter(ch.key, { silent: true });
              await turnCurrentToComic();
            },
          }, ch.canvasId && ch.hasAdaptation ? "继续制作" : "制作漫画")
        ))
      )
    );
    stage.appendChild(wrap);
  }

  function paintMain(focusAssetChapter = "") {
    saveStudioState();
    cleanupTab();
    clear(main);
    if (!st.activeDir) {
      const migrateBox = st.articleBooks.length > 0 ? el("div", { class: "col", style: { gap: "6px", marginTop: "16px", maxWidth: "460px", width: "100%" } },
        el("div", { class: "muted", style: { fontSize: "12px" } }, "文章库中的小说 · 首次打开会创建独立副本，原件保留"),
        ...st.articleBooks.map((bk) => el("div", { class: "pc-art-link-banner" },
          el("span", null, `📖 ${bk.title}（${bk.totalChapters} 章）`),
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            onClick: () => void openArticleBook(bk),
          }, "打开小说")
        ))
      ) : null;

      main.appendChild(el("div", { class: "ns-empty-stage" },
        el("div", { style: { fontSize: "42px" } }, "📖"),
        el("h2", { style: { margin: 0 } }, "欢迎来到小说工坊"),
        el("p", { class: "muted", style: { margin: 0, maxWidth: "460px", textAlign: "center", lineHeight: "1.6", fontSize: "13px" } },
          "每部小说拥有你指定的独立本地目录（支持人界篇/灵界篇等多卷结构），严格分离原作与改写稿，支持沉浸阅读、左右对照、批量 AI 改写与整书/按卷通盘资产盘点。"
        ),
        el("div", { class: "row", style: { gap: "10px", marginTop: "8px" } },
          el("button", { type: "button", class: "btn btn-primary", onClick: openCreateProjectModal }, "＋ 新建小说项目"),
          el("button", { type: "button", class: "btn", onClick: () => void openExistingProjectDir() }, "📂 打开已有目录")
        ),
        migrateBox
      ));
      return;
    }

    const makeStepTab = (id, num, lbl, dotKey = "") => el("button", {
      type: "button",
      class: "ns-tab-btn ns-tab-step" + (st.tab === id ? " is-active" : ""),
      onClick: () => { st.tab = id; paintMain(); if (id === "read") void refreshReadiness(); },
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
        if (st.readiness.charCount === 0) {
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
        }, st.sidebarCollapsed ? "☰ 展开目录" : "☰"),
        makeStepTab("read", 1, "阅读"),
        el("span", { class: "ns-step-sep", "aria-hidden": "true" }, "›"),
        makeStepTab("rewrite", 2, "改写", "rewrite"),
        el("span", { class: "ns-step-sep", "aria-hidden": "true" }, "›"),
        makeStepTab("assets", 3, "资产盘点", "assets"),
        el("span", { class: "ns-step-divider", "aria-hidden": "true" }),
        makeStepTab("overview", 0, "总览"),
        styleBtn
      ),
      kitPill
    );

    const stage = el("div", { class: "ns-stage" });
    main.append(navBar, stage);
    syncNavStatus();

    const curIdx = st.flatChapters.findIndex((c) => c.key === st.selectedKey);
    const prevHandoff = curIdx > 0 ? (st.flatChapters[curIdx - 1]?.handoffSummary || "") : "";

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
        onTurnComic: stillSaved => turnCurrentToComic(st.chapterData, stillSaved),
        onOriginalSaved: (res) => { if (res?.key) st.selectedKey = res.key; void loadTree(); },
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
        onTurnComic: stillSaved => turnCurrentToComic(st.chapterData, stillSaved),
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
        focusAssetChapter: typeof focusAssetChapter === "string" ? focusAssetChapter : "",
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
