// Shared collapsible folder tree picker for local Article Vault notes (#908).
// Used by both the inline sample picker (distill-visuals.js) and the full-screen
// Sample Curation Workbench (topic-editor-samples.js) when source === "article".
// Strictly WebKit 15 safe (no RegExp lookbehind) and honors prefers-reduced-motion.

import { api, clear, el } from "../api.js";

const EXPANDED_STORAGE_KEY = "handraw_sample_picker_tree_exp_v1";
const FOLDER_PAGE_SIZE = 150;
const AUTO_EXPAND_MAX_NOTES = 80;
const AUTO_EXPAND_MAX_TOP_DIRS = 6;
const SVG_NS = "http://www.w3.org/2000/svg";

function prefersReducedMotion() {
  try {
    return Boolean(
      typeof window !== "undefined" &&
      typeof window.matchMedia === "function" &&
      window.matchMedia("(prefers-reduced-motion: reduce)").matches
    );
  } catch {
    return false;
  }
}

function isMarkdownPath(p) {
  const low = String(p || "").toLowerCase();
  return low.endsWith(".md") || low.endsWith(".markdown");
}

function stripMarkdownExt(name) {
  return String(name || "").replace(/\.(md|markdown)$/i, "");
}

function basenameOf(p) {
  const norm = String(p || "").replace(/\\/g, "/");
  const idx = norm.lastIndexOf("/");
  return idx >= 0 ? norm.slice(idx + 1) : norm;
}

function folderOfRelPath(relPath) {
  const norm = String(relPath || "").replace(/\\/g, "/").replace(/^\/+/, "");
  const idx = norm.lastIndexOf("/");
  if (idx <= 0) return "根目录";
  return norm.slice(0, idx);
}

function formatModTimeIso(modTime) {
  if (!modTime) return "";
  if (typeof modTime === "string") return modTime;
  const n = Number(modTime);
  if (!Number.isFinite(n) || n <= 0) return "";
  try {
    const ms = n > 1e11 ? n : n * 1000;
    return new Date(ms).toISOString();
  } catch {
    return "";
  }
}

function pruneMarkdownTreeNodes(nodes) {
  const out = [];
  for (const nd of (Array.isArray(nodes) ? nodes : [])) {
    if (!nd) continue;
    if (nd.kind === "dir") {
      const children = pruneMarkdownTreeNodes(nd.children);
      if (children.length > 0) {
        out.push({ ...nd, children });
      }
    } else if (nd.kind === "file" && isMarkdownPath(nd.path || nd.name)) {
      out.push(nd);
    }
  }
  return out;
}

function countTreeMarkdownNotes(nodes) {
  let total = 0;
  for (const nd of (Array.isArray(nodes) ? nodes : [])) {
    if (!nd) continue;
    if (nd.kind === "dir") total += countTreeMarkdownNotes(nd.children);
    else if (nd.kind === "file") total += 1;
  }
  return total;
}

function collectAllDirPaths(nodes, out = []) {
  for (const nd of (Array.isArray(nodes) ? nodes : [])) {
    if (!nd || nd.kind !== "dir") continue;
    out.push(nd.path);
    collectAllDirPaths(nd.children, out);
  }
  return out;
}

function readExpandedStorageMap() {
  try {
    const raw = JSON.parse(localStorage.getItem(EXPANDED_STORAGE_KEY) || "{}");
    return raw && typeof raw === "object" ? raw : {};
  } catch {
    return {};
  }
}

function writeExpandedStorage(vaultDir, expandedSet) {
  if (!vaultDir) return;
  try {
    const map = readExpandedStorageMap();
    map[String(vaultDir).toLowerCase()] = Array.from(expandedSet);
    localStorage.setItem(EXPANDED_STORAGE_KEY, JSON.stringify(map));
  } catch {}
}

function makeChevronSvg() {
  const svg = document.createElementNS(SVG_NS, "svg");
  svg.setAttribute("viewBox", "0 0 16 16");
  svg.setAttribute("width", "15");
  svg.setAttribute("height", "15");
  svg.setAttribute("fill", "none");
  svg.setAttribute("stroke", "currentColor");
  svg.setAttribute("stroke-width", "1.65");
  svg.setAttribute("stroke-linecap", "round");
  svg.setAttribute("stroke-linejoin", "round");
  const path = document.createElementNS(SVG_NS, "path");
  path.setAttribute("d", "M6 3.75L10.25 8L6 12.25");
  svg.appendChild(path);
  return svg;
}

function makeExpandAllSvg(anyExpanded) {
  const svg = document.createElementNS(SVG_NS, "svg");
  svg.setAttribute("viewBox", "0 0 16 16");
  svg.setAttribute("width", "13");
  svg.setAttribute("height", "13");
  svg.setAttribute("fill", "none");
  svg.setAttribute("stroke", "currentColor");
  svg.setAttribute("stroke-width", "1.55");
  svg.setAttribute("stroke-linecap", "round");
  svg.setAttribute("stroke-linejoin", "round");
  const p1 = document.createElementNS(SVG_NS, "path");
  const p2 = document.createElementNS(SVG_NS, "path");
  if (anyExpanded) {
    // Collapse chevrons inward
    p1.setAttribute("d", "M4.5 3.5L8 6.5L11.5 3.5");
    p2.setAttribute("d", "M4.5 12.5L8 9.5L11.5 12.5");
  } else {
    // Expand chevrons outward
    p1.setAttribute("d", "M4.5 6.5L8 3.5L11.5 6.5");
    p2.setAttribute("d", "M4.5 9.5L8 12.5L11.5 9.5");
  }
  svg.appendChild(p1);
  svg.appendChild(p2);
  return svg;
}

function makeDocSvg() {
  const svg = document.createElementNS(SVG_NS, "svg");
  svg.setAttribute("viewBox", "0 0 16 16");
  svg.setAttribute("width", "13");
  svg.setAttribute("height", "13");
  svg.setAttribute("fill", "none");
  svg.setAttribute("stroke", "currentColor");
  svg.setAttribute("stroke-width", "1.45");
  svg.setAttribute("stroke-linecap", "round");
  svg.setAttribute("stroke-linejoin", "round");
  const body = document.createElementNS(SVG_NS, "path");
  body.setAttribute("d", "M4 2.25h5.2L12.25 5.3v8.45a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1V3.25a1 1 0 0 1 1-1Z");
  const fold = document.createElementNS(SVG_NS, "path");
  fold.setAttribute("d", "M9 2.5v3h3");
  svg.appendChild(body);
  svg.appendChild(fold);
  return svg;
}

/**
 * Converts a vault file node into a TopicCandidateInput-compatible lightweight item.
 */
export function buildArticleCandidateFromNode(node) {
  const relPath = String(node?.path || "").trim();
  const base = node?.name || basenameOf(relPath);
  const folder = folderOfRelPath(relPath);
  return {
    id: relPath,
    sourceType: "article",
    title: stripMarkdownExt(base) || relPath,
    folder,
    group: folder,
    platform: "wechat_article",
    publishedAt: formatModTimeIso(node?.modTime),
    summary: "",
    fullText: "",
  };
}

/**
 * Fetches the lightweight Markdown-only directory tree of the active Article Vault.
 * Uses pure server directory walk (zero os.ReadFile) so 4,000+ file vaults return in ms.
 */
export async function fetchArticleVaultNotesTree() {
  const res = await api("GET", "/api/article/vault/tree?notesOnly=1");
  const prunedTree = pruneMarkdownTreeNodes(res?.tree || []);
  const noteCount = typeof res?.noteCount === "number" && res.noteCount >= 0
    ? res.noteCount
    : countTreeMarkdownNotes(prunedTree);
  return {
    dir: String(res?.dir || ""),
    name: String(res?.name || "articles"),
    exists: res?.exists !== false,
    tree: prunedTree,
    fileCount: Number(res?.fileCount || noteCount),
    noteCount,
    truncated: Boolean(res?.truncated),
    vaults: Array.isArray(res?.vaults) ? res.vaults : [],
  };
}

/**
 * Creates a reusable collapsible Article Folder Tree picker controller.
 */
export function createArticleTreePicker(opts = {}) {
  const showQuickJudge = Boolean(opts.showQuickJudge);
  const compact = Boolean(opts.compact);

  let vaultData = {
    dir: "",
    name: "",
    exists: true,
    tree: [],
    noteCount: 0,
    truncated: false,
    vaults: [],
  };
  let loading = false;
  let expandedDirs = new Set();
  let dirPageLimits = new Map(); // dirPath -> max visible direct files
  let bodyMatchPaths = null; // optional Set<string> from debounced full-text search

  // Fast O(1) lookup indices rebuilt only when setData() is called
  let itemByPath = new Map(); // relPath -> candidateItem
  let ancestorDirsByPath = new Map(); // relPath -> string[]
  let directFileIndexInDir = new Map(); // relPath -> { dirPath, idx }

  // Active DOM row maps for O(1) in-place syncActive() & syncBadges() (zero scroll-jump)
  let fileRowByKey = new Map(); // key -> { wrapEl, btnEl, badgeEl, posBtn, negBtn, item }
  let dirRowByPath = new Map(); // dirPath -> { countEl, statusHostEl }
  let lastFilteredRoot = null;
  let lastRenderedKeysSig = "";
  let currentActiveKey = "";
  let hasLoadedVault = false;

  const headSummaryEl = el("span", { class: "atp-head-summary" });
  const toggleAllBtn = el("button", {
    type: "button",
    class: "atp-toggle-all-btn",
    title: "展开或折叠全部文件夹",
    onClick: () => {
      const allDirs = collectAllDirPaths(vaultData.tree);
      if (!allDirs.length) return;
      if (expandedDirs.size > 0) {
        expandedDirs.clear();
      } else {
        allDirs.forEach((p) => expandedDirs.add(p));
      }
      writeExpandedStorage(vaultData.dir, expandedDirs);
      render();
    },
  });

  const headEl = el("div", { class: "atp-head" }, headSummaryEl, toggleAllBtn);
  const scrollEl = el("div", { class: "atp-scroll", role: "tree", "aria-label": "本地文章目录树" });
  const rootEl = el("div", { class: "atp-root" + (compact ? " is-compact" : "") }, headEl, scrollEl);

  function readQuery() {
    return typeof opts.getQuery === "function" ? String(opts.getQuery() || "").trim() : "";
  }
  function readOnlyUnjudged() {
    return typeof opts.getOnlyUnjudged === "function" ? Boolean(opts.getOnlyUnjudged()) : false;
  }
  function readExcludeSampled() {
    return typeof opts.getExcludeSampled === "function" ? Boolean(opts.getExcludeSampled()) : false;
  }
  function readActiveKey() {
    return typeof opts.getActiveKey === "function" ? String(opts.getActiveKey() || "") : currentActiveKey;
  }
  function readStaged(key) {
    return typeof opts.getStaged === "function" ? opts.getStaged(key) : null;
  }
  function readSampledPol(item) {
    return typeof opts.getSampledPolarity === "function" ? String(opts.getSampledPolarity(item) || "") : "";
  }
  function readSkipped(key) {
    return typeof opts.isSkipped === "function" ? Boolean(opts.isSkipped(key)) : false;
  }
  function readAIRec(key) {
    return typeof opts.getAIRec === "function" ? opts.getAIRec(key) : null;
  }
  function readStagedCounts() {
    if (typeof opts.getStagedCounts === "function") return opts.getStagedCounts();
    return { pos: 0, neg: 0, total: 0 };
  }

  function rebuildIndices() {
    itemByPath = new Map();
    ancestorDirsByPath = new Map();
    directFileIndexInDir = new Map();

    const walk = (nodes, ancestors) => {
      const parentDir = ancestors.length ? ancestors[ancestors.length - 1] : "";
      let fileIdx = 0;
      for (const nd of (nodes || [])) {
        if (!nd) continue;
        if (nd.kind === "dir") {
          walk(nd.children || [], [...ancestors, nd.path]);
        } else if (nd.kind === "file" && nd.path) {
          itemByPath.set(nd.path, buildArticleCandidateFromNode(nd));
          ancestorDirsByPath.set(nd.path, ancestors);
          directFileIndexInDir.set(nd.path, { dirPath: parentDir, idx: fileIdx });
          fileIdx += 1;
        }
      }
    };
    walk(vaultData.tree || [], []);
  }

  function loadExpandedStateForVault(dir, tree, noteCount) {
    expandedDirs = new Set();
    const map = readExpandedStorageMap();
    const key = String(dir || "").toLowerCase();
    const saved = key ? map[key] : null;
    if (Array.isArray(saved)) {
      const validDirs = new Set(collectAllDirPaths(tree));
      saved.forEach((p) => {
        if (validDirs.has(p)) expandedDirs.add(p);
      });
      return;
    }
    const topDirs = (tree || []).filter((n) => n && n.kind === "dir");
    if (noteCount <= AUTO_EXPAND_MAX_NOTES && topDirs.length <= AUTO_EXPAND_MAX_TOP_DIRS) {
      topDirs.forEach((n) => expandedDirs.add(n.path));
    }
  }

  function computeFilteredBranch(nodes, qLow, onlyUnjudged, excludeSampled, forceMatchDir) {
    const out = [];
    let visibleTotal = 0;
    let fedTotal = 0;
    let stagedTotal = 0;

    for (const nd of (nodes || [])) {
      if (!nd) continue;
      if (nd.kind === "dir") {
        const dirSelfMatch = Boolean(qLow && String(nd.name || "").toLowerCase().includes(qLow));
        const sub = computeFilteredBranch(
          nd.children || [],
          qLow,
          onlyUnjudged,
          excludeSampled,
          forceMatchDir || dirSelfMatch
        );
        if (sub.visibleTotal > 0) {
          out.push({
            kind: "dir",
            node: nd,
            children: sub.nodes,
            visibleCount: sub.visibleTotal,
            fedCount: sub.fedTotal,
            stagedCount: sub.stagedTotal,
          });
          visibleTotal += sub.visibleTotal;
          fedTotal += sub.fedTotal;
          stagedTotal += sub.stagedTotal;
        }
      } else if (nd.kind === "file" && nd.path) {
        const item = itemByPath.get(nd.path) || buildArticleCandidateFromNode(nd);
        const key = `article:${nd.path}`;
        const sampledPol = readSampledPol(item);
        const staged = readStaged(key);
        const skipped = readSkipped(key);

        if (excludeSampled && sampledPol) continue;
        if (onlyUnjudged && (sampledPol || staged || skipped)) continue;
        if (qLow && !forceMatchDir) {
          const nameLow = String(nd.name || "").toLowerCase();
          const pathLow = String(nd.path || "").toLowerCase();
          const bodyHit = Boolean(bodyMatchPaths && bodyMatchPaths.has(nd.path));
          if (!nameLow.includes(qLow) && !pathLow.includes(qLow) && !bodyHit) {
            continue;
          }
        }

        const isFed = Boolean(sampledPol);
        const isStaged = Boolean(staged);
        out.push({
          kind: "file",
          node: nd,
          item,
          key,
          sampledPol,
          staged,
          skipped,
        });
        visibleTotal += 1;
        if (isFed) fedTotal += 1;
        if (isStaged) stagedTotal += 1;
      }
    }

    return { nodes: out, visibleTotal, fedTotal, stagedTotal };
  }

  function updateHeader(filtered) {
    const { pos, neg } = readStagedCounts();
    const q = readQuery();
    const totalNotes = Number(vaultData.noteCount || itemByPath.size || 0);
    const matched = filtered ? filtered.visibleTotal : 0;

    if (q || readOnlyUnjudged() || readExcludeSampled()) {
      headSummaryEl.textContent = `匹配 ${matched} / ${totalNotes} 篇 · 已挑 👍 ${pos} 🚫 ${neg}`;
    } else {
      headSummaryEl.textContent = `共 ${totalNotes} 篇 · 已挑 👍 ${pos} 🚫 ${neg}`;
    }

    const allDirs = collectAllDirPaths(vaultData.tree);
    const anyExpanded = expandedDirs.size > 0;
    toggleAllBtn.disabled = allDirs.length === 0 || Boolean(q);
    clear(toggleAllBtn);
    toggleAllBtn.append(
      makeExpandAllSvg(anyExpanded),
      el("span", null, anyExpanded ? "折叠全部" : "展开全部")
    );
    toggleAllBtn.title = q
      ? "搜索状态下自动展开匹配目录"
      : (anyExpanded ? "折叠全部文件夹" : "展开全部文件夹");
  }

  function applyFileRowVisualState(entry, activeKey) {
    const { wrapEl, btnEl, badgeEl, posBtn, negBtn, item } = entry;
    const key = `article:${item.id}`;
    const isActive = key === activeKey;
    const staged = readStaged(key);
    const sampledPol = readSampledPol(item);
    const skipped = readSkipped(key);
    const ai = readAIRec(key);

    wrapEl.classList.toggle("is-active", isActive);
    wrapEl.classList.toggle("is-staged-pos", Boolean(staged && staged.isPositive));
    wrapEl.classList.toggle("is-staged-neg", Boolean(staged && !staged.isPositive));
    wrapEl.classList.toggle("is-skipped", Boolean(!staged && skipped));
    wrapEl.classList.toggle("is-sampled", Boolean(!staged && sampledPol));
    wrapEl.classList.toggle("has-ai-pos", Boolean(!staged && !sampledPol && ai && ai.polarity !== "negative"));
    wrapEl.classList.toggle("has-ai-neg", Boolean(!staged && !sampledPol && ai && ai.polarity === "negative"));
    btnEl.setAttribute("aria-selected", String(isActive));

    clear(badgeEl);
    if (staged) {
      badgeEl.appendChild(
        el("span", { class: "atp-status-pill " + (staged.isPositive ? "is-pos" : "is-neg") },
          staged.isPositive ? "👍 待投" : "🚫 避雷")
      );
    } else if (sampledPol) {
      badgeEl.appendChild(
        el("span", { class: "atp-status-pill " + (sampledPol === "negative" ? "is-fed-neg" : "is-fed-pos") },
          sampledPol === "negative" ? "✓ 已避雷" : "✓ 已喂")
      );
    } else if (ai) {
      badgeEl.appendChild(
        el("span", { class: "atp-status-pill " + (ai.polarity === "negative" ? "is-ai-neg" : "is-ai-pos") },
          ai.polarity === "negative" ? "⚠️ AI避雷" : "✨ AI荐")
      );
    } else if (skipped) {
      badgeEl.appendChild(el("span", { class: "atp-status-pill is-skip" }, "跳过"));
    }

    if (posBtn) posBtn.classList.toggle("is-on", Boolean(staged && staged.isPositive === true));
    if (negBtn) negBtn.classList.toggle("is-on", Boolean(staged && staged.isPositive === false));
  }

  function applyDirRowBadges(dirEntry, countEl, statusHostEl) {
    countEl.textContent = String(dirEntry.visibleCount);
    clear(statusHostEl);
    if (dirEntry.stagedCount > 0) {
      statusHostEl.appendChild(
        el("span", { class: "atp-dir-pill is-staged", title: `该目录已加入待投 ${dirEntry.stagedCount} 篇` },
          `待投 ${dirEntry.stagedCount}`)
      );
    }
    if (dirEntry.fedCount > 0) {
      statusHostEl.appendChild(
        el("span", { class: "atp-dir-pill is-fed", title: `该目录已喂入分身 ${dirEntry.fedCount} 篇` },
          `已喂 ${dirEntry.fedCount}`)
      );
    }
  }

  function renderBranchNodes(entries, depth, dirPathKey, activeKey, searchActive, renderedKeysOut) {
    const frag = document.createDocumentFragment();
    const dirs = [];
    const files = [];
    for (const ent of entries) {
      if (ent.kind === "dir") dirs.push(ent);
      else files.push(ent);
    }

    for (const dirEnt of dirs) {
      const nd = dirEnt.node;
      const isOpen = searchActive || expandedDirs.has(nd.path);
      const countEl = el("span", { class: "atp-dir-count", title: `共 ${dirEnt.visibleCount} 篇文稿` });
      const statusHostEl = el("span", { class: "atp-dir-status" });
      applyDirRowBadges(dirEnt, countEl, statusHostEl);
      dirRowByPath.set(nd.path, { countEl, statusHostEl });

      const dirBtn = el("button", {
        type: "button",
        class: "atp-row atp-dir-row" + (isOpen ? " is-open" : ""),
        role: "treeitem",
        "aria-expanded": String(isOpen),
        style: { paddingLeft: `${6 + depth * 16}px` },
        title: nd.path,
        onClick: () => {
          if (expandedDirs.has(nd.path)) expandedDirs.delete(nd.path);
          else expandedDirs.add(nd.path);
          writeExpandedStorage(vaultData.dir, expandedDirs);
          render();
        },
      },
        el("span", { class: "atp-chevron", "aria-hidden": "true" }, makeChevronSvg()),
        el("span", { class: "atp-node-name" }, nd.name),
        statusHostEl,
        countEl
      );

      frag.appendChild(dirBtn);
      if (isOpen && dirEnt.children.length > 0) {
        frag.appendChild(
          renderBranchNodes(dirEnt.children, depth + 1, nd.path, activeKey, searchActive, renderedKeysOut)
        );
      }
    }

    const pageLimit = dirPageLimits.get(dirPathKey) || FOLDER_PAGE_SIZE;
    const shownFiles = files.length > pageLimit ? files.slice(0, pageLimit) : files;

    for (const fileEnt of shownFiles) {
      const { node, item, key } = fileEnt;
      renderedKeysOut.push(key);
      const badgeEl = el("span", { class: "atp-file-badge" });

      const btnEl = el("button", {
        type: "button",
        class: "atp-row atp-file-btn",
        role: "treeitem",
        "aria-selected": String(key === activeKey),
        style: { paddingLeft: `${22 + depth * 16}px` },
        title: node.path,
        onClick: () => {
          syncActive(key);
          if (typeof opts.onSelect === "function") {
            opts.onSelect(item);
          }
        },
      },
        el("span", { class: "atp-file-ico", "aria-hidden": "true" }, makeDocSvg()),
        el("span", { class: "atp-node-name" }, item.title),
        badgeEl
      );

      let posBtn = null;
      let negBtn = null;
      let quickEl = null;
      if (showQuickJudge && typeof opts.onQuickJudge === "function") {
        posBtn = el("button", {
          type: "button",
          class: "atp-qbtn is-pos",
          title: "收入喜欢（快捷键 1）",
          "aria-label": `喜欢 ${item.title}`,
          onClick: (e) => {
            e.stopPropagation();
            opts.onQuickJudge(item, true);
          },
        }, "👍");
        negBtn = el("button", {
          type: "button",
          class: "atp-qbtn is-neg",
          title: "收入避雷（快捷键 2）",
          "aria-label": `避雷 ${item.title}`,
          onClick: (e) => {
            e.stopPropagation();
            opts.onQuickJudge(item, false);
          },
        }, "🚫");
        quickEl = el("div", { class: "atp-file-quick" }, posBtn, negBtn);
      }

      const wrapEl = el("div", {
        class: "atp-file-wrap",
        "data-item-key": key,
        "data-file-path": node.path,
      }, btnEl, quickEl);

      const entry = { wrapEl, btnEl, badgeEl, posBtn, negBtn, item };
      applyFileRowVisualState(entry, activeKey);
      fileRowByKey.set(key, entry);
      frag.appendChild(wrapEl);
    }

    if (files.length > shownFiles.length) {
      const remaining = files.length - shownFiles.length;
      const moreBtn = el("button", {
        type: "button",
        class: "atp-more-btn",
        style: { paddingLeft: `${22 + depth * 16}px` },
        onClick: () => {
          dirPageLimits.set(dirPathKey, pageLimit + FOLDER_PAGE_SIZE);
          render();
        },
      }, `展开剩余 ${remaining} 篇…`);
      frag.appendChild(moreBtn);
    }

    return frag;
  }

  function render() {
    const savedScrollTop = scrollEl.scrollTop;
    const q = readQuery();
    const qLow = q.toLowerCase();
    const onlyUnjudged = readOnlyUnjudged();
    const excludeSampled = readExcludeSampled();
    const activeKey = readActiveKey();
    currentActiveKey = activeKey;

    fileRowByKey = new Map();
    dirRowByPath = new Map();

    if (loading && !vaultData.tree.length) {
      updateHeader(null);
      clear(scrollEl);
      scrollEl.appendChild(
        el("div", { class: "atp-empty muted" }, "正在读取本地文章目录树…")
      );
      lastFilteredRoot = null;
      lastRenderedKeysSig = "";
      return;
    }

    const filtered = computeFilteredBranch(vaultData.tree, qLow, onlyUnjudged, excludeSampled, false);
    lastFilteredRoot = filtered;
    updateHeader(filtered);
    clear(scrollEl);

    if (!vaultData.exists || itemByPath.size === 0) {
      const emptyNodes = [
        el("strong", null, "当前文章库暂无 Markdown 文稿"),
        el("p", { class: "muted" }, "可点击上方「📂 选择项目目录…」切换其他本地文件夹，或直接粘贴文稿。"),
      ];
      if (typeof opts.onPickVaultDir === "function") {
        emptyNodes.push(
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            onClick: () => opts.onPickVaultDir(),
          }, "📂 选择文章库目录")
        );
      }
      scrollEl.appendChild(el("div", { class: "atp-empty" }, ...emptyNodes));
      lastRenderedKeysSig = "";
      return;
    }

    if (filtered.visibleTotal === 0) {
      const emptyNodes = [
        el("strong", null, onlyUnjudged ? "当前目录里的文稿都已经挑完啦" : "没有匹配的文稿"),
        el("p", { class: "muted" },
          q
            ? "试试换个关键词，或清除搜索查看完整目录树。"
            : "可取消「只看未挑 / 隐藏已喂」回看全部文稿。"
        ),
      ];
      if (q && typeof opts.onClearSearch === "function") {
        emptyNodes.push(
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => opts.onClearSearch(),
          }, "清除搜索")
        );
      }
      scrollEl.appendChild(el("div", { class: "atp-empty" }, ...emptyNodes));
      lastRenderedKeysSig = "";
      return;
    }

    const renderedKeys = [];
    const frag = renderBranchNodes(filtered.nodes, 0, "", activeKey, Boolean(qLow), renderedKeys);
    lastRenderedKeysSig = renderedKeys.join("\n");
    scrollEl.appendChild(frag);

    // Preserve scroll position across folder toggles & re-renders (HP-003)
    scrollEl.scrollTop = savedScrollTop;
    if (typeof window !== "undefined" && typeof window.requestAnimationFrame === "function") {
      window.requestAnimationFrame(() => {
        if (scrollEl.isConnected && Math.abs(scrollEl.scrollTop - savedScrollTop) > 2) {
          scrollEl.scrollTop = savedScrollTop;
        }
      });
    }
  }

  /**
   * O(1) in-place active row highlight update — zero tree DOM rebuild, zero scroll-jump.
   */
  function syncActive(nextActiveKey) {
    const prevKey = currentActiveKey;
    currentActiveKey = String(nextActiveKey || "");
    if (prevKey && prevKey !== currentActiveKey) {
      const prevEntry = fileRowByKey.get(prevKey);
      if (prevEntry) applyFileRowVisualState(prevEntry, currentActiveKey);
    }
    scrollEl.querySelectorAll(".atp-file-wrap.is-active").forEach((wrap) => {
      const k = wrap.getAttribute("data-item-key") || "";
      if (k !== currentActiveKey) {
        const stale = fileRowByKey.get(k);
        if (stale) {
          applyFileRowVisualState(stale, currentActiveKey);
        } else {
          wrap.classList.remove("is-active");
          const b = wrap.querySelector(".atp-file-btn");
          if (b) b.setAttribute("aria-selected", "false");
        }
      }
    });
    if (currentActiveKey) {
      const nextEntry = fileRowByKey.get(currentActiveKey);
      if (nextEntry) applyFileRowVisualState(nextEntry, currentActiveKey);
    }
  }

  /**
   * Updates file status pills and folder fed/staged counts in-place without rebuilding DOM
   * unless active filters (`onlyUnjudged` / `excludeSampled`) actually change visible rows.
   */
  function syncBadges() {
    const q = readQuery();
    const qLow = q.toLowerCase();
    const onlyUnjudged = readOnlyUnjudged();
    const excludeSampled = readExcludeSampled();
    const activeKey = readActiveKey();
    currentActiveKey = activeKey;

    const filtered = computeFilteredBranch(vaultData.tree, qLow, onlyUnjudged, excludeSampled, false);
    lastFilteredRoot = filtered;

    // If filter mode hides/unhides rows, do a scroll-preserving render so tree reflects exact filter
    if (onlyUnjudged || excludeSampled) {
      const nextKeys = [];
      const collectVisibleKeys = (entries, dirPathKey, searchActive) => {
        const dirs = [];
        const files = [];
        for (const ent of entries) {
          if (ent.kind === "dir") dirs.push(ent);
          else files.push(ent);
        }
        for (const d of dirs) {
          if (searchActive || expandedDirs.has(d.node.path)) {
            collectVisibleKeys(d.children, d.node.path, searchActive);
          }
        }
        const limit = dirPageLimits.get(dirPathKey) || FOLDER_PAGE_SIZE;
        const shown = files.length > limit ? files.slice(0, limit) : files;
        for (const f of shown) nextKeys.push(f.key);
      };
      collectVisibleKeys(filtered.nodes, "", Boolean(qLow));
      if (nextKeys.join("\n") !== lastRenderedKeysSig) {
        render();
        return;
      }
    }

    updateHeader(filtered);

    const updateDirs = (entries) => {
      for (const ent of entries) {
        if (ent.kind !== "dir") continue;
        const refs = dirRowByPath.get(ent.node.path);
        if (refs) applyDirRowBadges(ent, refs.countEl, refs.statusHostEl);
        updateDirs(ent.children);
      }
    };
    updateDirs(filtered.nodes);

    for (const entry of fileRowByKey.values()) {
      applyFileRowVisualState(entry, activeKey);
    }
  }

  /**
   * Returns flattened array of currently visible .md items in tree order
   * (used for keyboard 1/2/Space/Arrow auto-advance).
   */
  function getVisibleItems() {
    const qLow = readQuery().toLowerCase();
    const searchActive = Boolean(qLow);
    const filtered = lastFilteredRoot || computeFilteredBranch(
      vaultData.tree,
      qLow,
      readOnlyUnjudged(),
      readExcludeSampled(),
      false
    );
    const out = [];
    const walk = (entries, dirPathKey) => {
      const dirs = [];
      const files = [];
      for (const ent of entries) {
        if (ent.kind === "dir") dirs.push(ent);
        else files.push(ent);
      }
      for (const d of dirs) {
        if (searchActive || expandedDirs.has(d.node.path)) {
          walk(d.children, d.node.path);
        }
      }
      const limit = dirPageLimits.get(dirPathKey) || FOLDER_PAGE_SIZE;
      const shown = files.length > limit ? files.slice(0, limit) : files;
      for (const f of shown) out.push(f.item);
    };
    walk(filtered.nodes, "");
    return out;
  }

  /**
   * Returns matching .md items across the entire filtered tree (even inside collapsed folders),
   * up to `maxCount`, for AI pre-screening or initial default selection.
   */
  function getAllMatchingItems(maxCount = 200) {
    const qLow = readQuery().toLowerCase();
    const filtered = lastFilteredRoot || computeFilteredBranch(
      vaultData.tree,
      qLow,
      readOnlyUnjudged(),
      readExcludeSampled(),
      false
    );
    const out = [];
    const walk = (entries) => {
      for (const ent of entries) {
        if (out.length >= maxCount) return;
        if (ent.kind === "dir") {
          walk(ent.children);
        } else {
          out.push(ent.item);
        }
      }
    };
    walk(filtered.nodes);
    return out;
  }

  function revealPaths(relPaths, { scrollFirst = false, persist = true } = {}) {
    const list = Array.isArray(relPaths) ? relPaths : (relPaths ? [relPaths] : []);
    let changed = false;
    for (const rel of list) {
      const norm = String(rel || "").trim();
      if (!norm) continue;
      const ancestors = ancestorDirsByPath.get(norm);
      if (ancestors) {
        for (const dir of ancestors) {
          if (!expandedDirs.has(dir)) {
            expandedDirs.add(dir);
            changed = true;
          }
        }
      }
      const posInfo = directFileIndexInDir.get(norm);
      if (posInfo) {
        const curLimit = dirPageLimits.get(posInfo.dirPath) || FOLDER_PAGE_SIZE;
        if (posInfo.idx >= curLimit) {
          dirPageLimits.set(posInfo.dirPath, posInfo.idx + 20);
          changed = true;
        }
      }
    }
    if (changed) {
      if (persist) writeExpandedStorage(vaultData.dir, expandedDirs);
      render();
    }
    if (scrollFirst && list.length > 0) {
      const key = `article:${list[0]}`;
      const entry = fileRowByKey.get(key);
      if (entry?.wrapEl && typeof entry.wrapEl.scrollIntoView === "function") {
        try {
          entry.wrapEl.scrollIntoView({
            block: "nearest",
            behavior: prefersReducedMotion() ? "auto" : "smooth",
          });
        } catch {
          entry.wrapEl.scrollIntoView();
        }
      }
    }
  }

  function revealItem(relPath) {
    if (!relPath) return;
    revealPaths([relPath], { scrollFirst: true, persist: true });
    syncActive(`article:${relPath}`);
  }

  function setData(nextData) {
    const prevDir = String(vaultData.dir || "").toLowerCase();
    const nextDir = String(nextData?.dir || "").toLowerCase();
    vaultData = {
      dir: String(nextData?.dir || ""),
      name: String(nextData?.name || "articles"),
      exists: nextData?.exists !== false,
      tree: pruneMarkdownTreeNodes(nextData?.tree || []),
      noteCount: Number(nextData?.noteCount || 0),
      truncated: Boolean(nextData?.truncated),
      vaults: Array.isArray(nextData?.vaults) ? nextData.vaults : [],
    };
    rebuildIndices();
    if (!vaultData.noteCount && itemByPath.size > 0) {
      vaultData.noteCount = itemByPath.size;
    }
    if (!hasLoadedVault || nextDir !== prevDir) {
      hasLoadedVault = true;
      dirPageLimits = new Map();
      loadExpandedStateForVault(vaultData.dir, vaultData.tree, vaultData.noteCount);
    }
  }

  function setLoading(isLoading) {
    loading = Boolean(isLoading);
  }

  function setBodyMatchPaths(pathSet) {
    bodyMatchPaths = pathSet instanceof Set && pathSet.size > 0 ? pathSet : null;
  }

  function getItemByPath(relPath) {
    return itemByPath.get(String(relPath || "")) || null;
  }

  function getScrollTop() {
    return scrollEl.scrollTop;
  }

  function setScrollTop(v) {
    const n = Number(v || 0);
    if (n > 0) scrollEl.scrollTop = n;
  }

  return {
    el: rootEl,
    scrollEl,
    setData,
    setLoading,
    setBodyMatchPaths,
    render,
    syncActive,
    syncBadges,
    getVisibleItems,
    getAllMatchingItems,
    getItemByPath,
    revealItem,
    revealPaths,
    getScrollTop,
    setScrollTop,
  };
}
