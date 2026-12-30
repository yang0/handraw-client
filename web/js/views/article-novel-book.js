import { api, clear, el, showModal, showStackedModal, toast } from "../api.js";
import { openAssetArchitect } from "./asset-architect.js";
import { openResourceDialog, resourceId, resourceName, resourceThumbUrl } from "./studio-controls.js";

/**
 * Lightweight flat YAML frontmatter parser matching backend parseSimpleYAMLFrontmatter.
 */
export function parseFrontmatterQuick(md) {
  const norm = String(md || "").replace(/^\uFEFF/, "").replace(/\r\n/g, "\n").replace(/\r/g, "\n");
  const meta = {};
  if (!norm.startsWith("---\n")) return { meta, body: norm };
  const rest = norm.slice(4);
  let endIdx = rest.indexOf("\n---\n");
  let endLen = 5;
  if (endIdx < 0) {
    if (rest.endsWith("\n---")) { endIdx = rest.length - 4; endLen = 4; }
    else if (rest.startsWith("---\n")) return { meta, body: rest.slice(4).replace(/^\n/, "") };
    else return { meta, body: norm };
  }
  const header = rest.slice(0, endIdx);
  const body = rest.slice(endIdx + endLen).replace(/^\n/, "");
  for (const ln of header.split("\n")) {
    const tr = ln.trim();
    if (!tr || tr.startsWith("#")) continue;
    const c = tr.indexOf(":");
    if (c <= 0) continue;
    const k = tr.slice(0, c).trim();
    let v = tr.slice(c + 1).trim();
    if (v.length >= 2 && ((v.startsWith('"') && v.endsWith('"')) || (v.startsWith("'") && v.endsWith("'")))) {
      try { v = JSON.parse(v); } catch { v = v.slice(1, -1); }
    }
    meta[k] = v;
  }
  return { meta, body };
}

export function isNovelBookMarkdown(relPath, content) {
  if (!relPath || !/(?:^|\/)00-目录\.md$/i.test(String(relPath))) return false;
  const { meta } = parseFrontmatterQuick(content);
  return meta.type === "novel_book";
}

function formatRunes(n) {
  const v = Number(n) || 0;
  if (v >= 10000) return `${(v / 10000).toFixed(1)}万字`;
  return `${v} 字`;
}

function findStyle(styles, code) {
  const c = String(code || "").trim();
  if (!c) return null;
  return (styles || []).find((s) => resourceId(s) === c || s.number === c) || null;
}

/**
 * Unified handoff: route an article novel book chapter or standalone Markdown article
 * directly into the standalone 5-step Audio-Comic Studio (`🎬 有声漫`, `#comic`, #989).
 */
export async function launchChapterToComic({
  ctx,
  chapterPath = "",
  chapterTitle = "",
  rawContent = "",
  bookDir = "",
  vaultDir = "",
  assetKitId = "",
  defaultStyleId = "",
} = {}) {
  const cleanBookDir = String(bookDir || "").trim();
  if (cleanBookDir) {
    try {
      const payload = { articleBookDir: cleanBookDir };
      if (vaultDir) payload.vaultDir = vaultDir;
      const project = await api("POST", "/api/novel-studio/migrate-article-book", payload);
      const fileBase = String(chapterPath || "").replace(/\\/g, "/").split("/").pop() || "";
      const mappedChapterKey = fileBase && !/^00-目录\.md$/i.test(fileBase) && /\.(md|markdown)$/i.test(fileBase)
        ? `01-正文/${fileBase}`
        : "";
      ctx?.go?.("comic", {
        projectDir: project?.dir || "",
        ...(mappedChapterKey ? { chapterKey: mappedChapterKey } : {}),
        tab: "storyboard",
      });
    } catch (e) {
      toast(e?.message || "转入有声漫失败，已打开有声漫工作台", { type: "warn" });
      ctx?.go?.("comic");
    }
    return;
  }

  let content = String(rawContent || "");
  if (!content && chapterPath) {
    const fileRes = await api("GET", `/api/article/vault/file?path=${encodeURIComponent(chapterPath)}`).catch(() => null);
    content = String(fileRes?.content || "");
  }
  if (!content.trim() && !chapterPath) {
    toast("请先保存或选择一个章节文件", { type: "warn" });
    return;
  }
  const { meta, body } = parseFrontmatterQuick(content);
  const metaBookDir = String(meta.bookDir || "").trim();
  if (metaBookDir) {
    return launchChapterToComic({
      ctx,
      chapterPath,
      chapterTitle,
      bookDir: metaBookDir,
      vaultDir,
      assetKitId,
      defaultStyleId,
    });
  }
  const cleanBody = String(body || "").trim();
  if (!cleanBody) {
    toast("文稿正文为空，请先输入内容后再转入有声漫", { type: "warn" });
    return;
  }
  const fallbackName = chapterPath
    ? String(chapterPath).replace(/\\/g, "/").split("/").pop().replace(/\.(md|markdown)$/i, "")
    : "";
  const articleTitle = String(chapterTitle || meta.title || fallbackName || "未命名文章").trim() || "未命名文章";

  try {
    const createPayload = {
      title: articleTitle,
      createSubdir: true,
      createAssetKit: true,
    };
    if (assetKitId) createPayload.assetKitId = String(assetKitId).trim();
    if (defaultStyleId) createPayload.defaultStyleId = String(defaultStyleId).trim();
    const created = await api("POST", "/api/novel-studio/projects/create", createPayload);
    const projectDir = String(created?.dir || "").trim();
    if (!projectDir) {
      throw new Error("创建有声漫项目失败：未返回项目目录");
    }
    const treeRes = await api("GET", `/api/novel-studio/tree?dir=${encodeURIComponent(projectDir)}`).catch(() => null);
    const existingVol = (treeRes?.volumes || []).find((v) => v?.dir === "01-正文") || (treeRes?.volumes || [])[0];
    let volDir = String(existingVol?.dir || "").trim();
    if (!volDir) {
      const volRes = await api("POST", "/api/novel-studio/volumes/create", {
        dir: projectDir,
        title: "正文",
      }).catch(() => ({ volumeDir: "01-正文" }));
      volDir = String(volRes?.volumeDir || "01-正文").trim() || "01-正文";
    }
    const defaultKey = `${volDir}/001-第一章.md`;
    const saved = await api("PUT", "/api/novel-studio/chapter/original", {
      dir: projectDir,
      key: defaultKey,
      title: articleTitle,
      content: cleanBody,
    });
    ctx?.go?.("comic", {
      projectDir,
      chapterKey: saved?.key || defaultKey,
      tab: "rewrite",
    });
  } catch (e) {
    toast(e?.message || "创建有声漫项目失败", { type: "error" });
  }
}

/**
 * Render the Notion/Obsidian-style Book Dashboard for a novel_book 00-目录.md (#657).
 */
export async function renderNovelBookDashboard(host, {
  bookDir,
  ctx,
  styles = [],
  onOpenChapter = null,
  onViewSource = null,
  onTreeChanged = null,
} = {}) {
  clear(host);
  const wrap = el("div", { class: "anb-shell" });
  host.appendChild(wrap);

  const st = {
    loading: true,
    meta: {},
    chapters: [],
    hasSourceIndex: false,
    materializedCount: 0,
    doneChapters: 0,
    kits: [],
    filter: "all", // all | draft | done | unextracted
    q: "",
    extracting: false,
  };

  async function load() {
    st.loading = true;
    paint();
    try {
      const [bookRes, kitsRes] = await Promise.all([
        api("GET", `/api/article/novel/book?dir=${encodeURIComponent(bookDir)}`),
        api("GET", "/api/asset-kits").catch(() => ({ items: [] })),
      ]);
      st.meta = bookRes.meta || {};
      st.chapters = Array.isArray(bookRes.chapters) ? bookRes.chapters : [];
      st.hasSourceIndex = Boolean(bookRes.hasSourceIndex);
      st.materializedCount = bookRes.materializedCount || 0;
      st.doneChapters = bookRes.doneChapters || 0;
      st.kits = (kitsRes?.items || []).filter((k) => k && !k.isDefaultInbox);
    } catch (e) {
      toast(e?.message || "加载书目失败", { type: "error" });
    } finally {
      st.loading = false;
      paint();
    }
  }

  async function updateMeta(patch) {
    try {
      const res = await api("POST", "/api/article/novel/book-meta", { bookDir, ...patch });
      if (res?.meta) st.meta = { ...st.meta, ...res.meta };
      paint();
    } catch (e) {
      toast(e?.message || "更新书目信息失败", { type: "error" });
    }
  }

  async function extractRange(indicesOrOpts) {
    st.extracting = true;
    paint();
    try {
      const res = await api("POST", "/api/article/novel/extract-chapters", { bookDir, ...indicesOrOpts });
      toast(`✓ 已提取 ${res.count || 0} 章到文章目录`);
      onTreeChanged?.();
      await load();
      return res.extracted || [];
    } catch (e) {
      toast(e?.message || "提取章节失败", { type: "error" });
      return [];
    } finally {
      st.extracting = false;
      paint();
    }
  }

  async function handleOpenOrExtract(ch) {
    if (ch.materialized && ch.path) {
      onOpenChapter?.(ch.path);
      return;
    }
    const paths = await extractRange({ indices: [ch.segmentIndex] });
    if (paths?.[0]) onOpenChapter?.(paths[0]);
  }

  async function handleTurnToComic(ch, idxInAll) {
    let chPath = ch.path;
    if (!ch.materialized || !chPath) {
      const paths = await extractRange({ indices: [ch.segmentIndex] });
      chPath = paths?.[0];
      if (!chPath) return;
    }
    const prev = idxInAll > 0 ? st.chapters[idxInAll - 1] : null;
    await launchChapterToComic({
      ctx,
      chapterPath: chPath,
      chapterTitle: ch.title,
      bookDir,
      bookTitle: st.meta.title || bookDir,
      seq: ch.seq,
      assetKitId: st.meta.assetKitId || "",
      defaultStyleId: st.meta.defaultStyleId || "",
      narrativePov: st.meta.narrativePov || "",
      adaptStyle: st.meta.adaptStyle || "",
      canvasId: ch.canvasId || "",
      prevHandoffSummary: prev?.handoffSummary || "",
    });
  }

  async function openAICasting() {
    let kit = st.kits.find((k) => k.id === st.meta.assetKitId) || null;
    if (!kit) {
      try {
        const created = await api("POST", "/api/asset-kits", {
          name: st.meta.title || bookDir,
          summary: `关联小说《${st.meta.title || bookDir}》专属资产库`,
          defaultStyleId: st.meta.defaultStyleId || "",
        });
        kit = created?.kit || created?.item || created;
        if (kit?.id) await updateMeta({ assetKitId: kit.id });
      } catch (e) {
        toast(e?.message || "创建资产库失败", { type: "error" });
        return;
      }
    }
    // Grab up to first 2 materialized chapters as context (<= 4000 chars).
    const firstMats = st.chapters.filter((c) => c.materialized && c.path).slice(0, 2);
    let combined = "";
    for (const c of firstMats) {
      const fr = await api("GET", `/api/article/vault/file?path=${encodeURIComponent(c.path)}`).catch(() => null);
      if (fr?.content) {
        const { body } = parseFrontmatterQuick(fr.content);
        combined += `\n\n【${c.title}】\n` + body.trim();
      }
    }
    const snippet = Array.from(combined.trim()).slice(0, 4000).join("");
    openAssetArchitect({
      ctx,
      targetKit: kit,
      styles,
      initialPrompt: snippet
        ? `请从以下《${st.meta.title || bookDir}》前文原文中，提取主要角色（每人独立建卡，含外貌穿搭与性格）、关键道具和核心场景：\n\n${snippet}`
        : `我要为小说《${st.meta.title || bookDir}》创建角色、道具和场景资产库。`,
      onCommitted: () => void load(),
    });
  }

  function paint() {
    clear(wrap);
    if (st.loading) {
      wrap.appendChild(el("div", { class: "muted", style: { padding: "60px", textAlign: "center" } }, "正在加载书目控制台…"));
      return;
    }
    const total = st.chapters.length || Number(st.meta.totalChapters) || 0;
    const pct = total > 0 ? Math.round((st.doneChapters / total) * 100) : 0;
    const curStyle = findStyle(styles, st.meta.defaultStyleId);
    const curKit = st.kits.find((k) => k.id === st.meta.assetKitId) || null;

    const styleThumb = curStyle?.image ? resourceThumbUrl(curStyle) : "";
    const styleBtn = el("button", {
      type: "button",
      class: "ak-style-cover-btn is-compact",
      title: "点击选择本书默认画风",
      onClick: () => openResourceDialog({
        kind: "style",
        createKind: "style",
        items: styles,
        current: st.meta.defaultStyleId || "",
        title: `选择《${st.meta.title || bookDir}》默认画风`,
        onPick: (picked) => {
          const id = resourceId(picked);
          if (id) void updateMeta({ defaultStyleId: id });
        },
      }),
    },
      styleThumb ? el("img", { class: "ak-style-cover-thumb", src: styleThumb, alt: resourceName(curStyle) }) : el("span", { class: "ak-style-cover-empty" }, "🎨"),
      el("span", { class: "ak-style-cover-name" }, curStyle ? resourceName(curStyle) : "设置默认画风")
    );

    const kitSel = el("select", { class: "select select-sm", "aria-label": "关联资产库" },
      el("option", { value: "", selected: !curKit }, "— 未关联资产库 —"),
      ...st.kits.map((k) => el("option", { value: k.id, selected: curKit?.id === k.id }, `📦 ${k.name}（${k.characters?.length || 0} 角色）`))
    );
    kitSel.addEventListener("change", () => void updateMeta({ assetKitId: kitSel.value }));

    const hero = el("div", { class: "anb-hero" },
      el("div", { class: "col", style: { gap: "8px", flex: "1", minWidth: "240px" } },
        el("div", { class: "row", style: { gap: "10px", alignItems: "center", flexWrap: "wrap" } },
          el("h1", { style: { margin: 0, fontSize: "22px" } }, `📖 ${st.meta.title || bookDir}`),
          el("span", { class: "ak-badge" }, st.hasSourceIndex ? `原书索引 · 已提取 ${st.materializedCount}/${total}` : `共 ${total} 章`),
          st.meta.totalRunes ? el("span", { class: "muted", style: { fontSize: "12.5px" } }, formatRunes(st.meta.totalRunes)) : null
        ),
        el("div", { class: "row", style: { gap: "10px", alignItems: "center", flexWrap: "wrap" } },
          styleBtn,
          el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
            kitSel,
            curKit ? el("button", {
              type: "button",
              class: "pc-link-btn",
              style: { fontSize: "12px" },
              onClick: () => ctx?.go?.("asset-kits", { kitId: curKit.id }),
            }, "打开资产库 →") : null
          )
        ),
        el("div", { class: "anb-progress-row" },
          el("div", { class: "anb-progress-bar" }, el("div", { class: "anb-progress-fill", style: { width: `${pct}%` } })),
          el("span", { class: "muted", style: { fontSize: "12px", whiteSpace: "nowrap" } }, `已完成 ${st.doneChapters} / ${total} 章（${pct}%）`)
        )
      ),
      el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap", alignItems: "flex-start" } },
        el("button", { type: "button", class: "btn btn-primary", onClick: () => void openAICasting() }, "✨ AI 提取/定妆角色"),
        el("button", { type: "button", class: "btn", onClick: () => onViewSource?.() }, "📝 查看源码")
      )
    );

    // Filter + batch extract bar
    const qIn = el("input", {
      class: "input",
      style: { maxWidth: "280px", height: "32px", fontSize: "12.5px" },
      placeholder: "搜索章名或首句摘要…",
      value: st.q,
    });
    qIn.addEventListener("input", () => { st.q = qIn.value; renderRows(); });

    const tabs = [
      ["all", "全部"],
      ["draft", "待制作"],
      ["done", "已完成"],
      ...(st.hasSourceIndex ? [["unextracted", "未提取"]] : []),
    ].map(([id, label]) => el("button", {
      type: "button",
      class: "btn btn-sm" + (st.filter === id ? " btn-primary" : ""),
      onClick: () => { st.filter = id; paint(); },
    }, label));

    const nextUnextracted = st.chapters.findIndex((c) => !c.materialized);
    const extractBtns = st.hasSourceIndex && nextUnextracted >= 0 ? el("div", { class: "row", style: { gap: "6px" } },
      el("button", {
        type: "button",
        class: "btn btn-sm",
        disabled: st.extracting,
        onClick: () => void extractRange({ from: nextUnextracted, to: nextUnextracted + 9 }),
      }, st.extracting ? "提取中…" : `📥 提取下 10 章（第 ${nextUnextracted + 1}–${Math.min(total, nextUnextracted + 10)} 章）`)
    ) : null;

    const toolbar = el("div", { class: "anb-toolbar" },
      el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } }, ...tabs),
      el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap", alignItems: "center" } }, extractBtns, qIn)
    );

    const listEl = el("div", { class: "anb-list" });
    const renderRows = () => {
      clear(listEl);
      const q = st.q.trim().toLowerCase();
      let shown = 0;
      st.chapters.forEach((ch, idx) => {
        if (st.filter === "done" && ch.status !== "done") return;
        if (st.filter === "draft" && (ch.status === "done" || !ch.materialized)) return;
        if (st.filter === "unextracted" && ch.materialized) return;
        if (q && !(ch.title || "").toLowerCase().includes(q) && !(ch.preview || "").toLowerCase().includes(q)) return;
        shown++;

        let statusPill;
        if (!ch.materialized) statusPill = el("span", { class: "anb-st is-unext" }, "未提取");
        else if (ch.status === "done") statusPill = el("span", { class: "anb-st is-done" }, ch.doneImages ? `✓ 已出图 ${ch.doneImages} 页` : "✓ 已完成");
        else if (ch.status === "running" || ch.status === "planned") statusPill = el("span", { class: "anb-st is-prog" }, "制作中");
        else statusPill = el("span", { class: "anb-st is-draft" }, "待制作");

        const row = el("div", { class: "anb-row" + (!ch.materialized ? " is-unext" : "") },
          el("span", { class: "anb-seq mono muted" }, String(ch.seq || idx + 1).padStart(3, "0")),
          el("div", {
            class: "anb-row-main",
            title: ch.materialized ? "点击打开章节编辑" : "点击提取该章为 .md 并打开",
            onClick: () => void handleOpenOrExtract(ch),
          },
            el("strong", { class: "anb-row-title" }, ch.title),
            el("span", { class: "anb-row-prev muted" }, ch.handoffSummary ? `衔接：${ch.handoffSummary}` : (ch.preview || ""))
          ),
          el("span", { class: "muted mono", style: { fontSize: "11.5px", minWidth: "60px", textAlign: "right" } }, formatRunes(ch.runeCount)),
          statusPill,
          el("button", {
            type: "button",
            class: ch.canvasId ? "btn btn-sm" : "btn btn-sm btn-primary",
            onClick: () => void handleTurnToComic(ch, idx),
          }, ch.canvasId ? "继续制作 →" : "🎨 转漫画")
        );
        listEl.appendChild(row);
      });
      if (shown === 0) {
        listEl.appendChild(el("div", { class: "muted", style: { padding: "40px", textAlign: "center" } }, "没有匹配的章节"));
      }
    };
    renderRows();

    wrap.append(hero, toolbar, listEl);
  }

  await load();
}

/**
 * Reusable modal to pick an existing novel chapter (or any book chapter) from Articles (#658).
 */
export async function openPickArticleChapterModal({ stacked = false, onPick = null } = {}) {
  const res = await api("GET", "/api/article/novel/books").catch(() => ({ items: [] }));
  const books = res?.items || [];
  let selectedBookDir = books[0]?.bookDir || "";
  let chapters = [];
  let bookMeta = {};
  let closeSelf = () => {};

  const body = el("div", { class: "apcm-shell" });
  const rail = el("div", { class: "apcm-rail" });
  const list = el("div", { class: "apcm-list" });
  body.append(rail, list);

  async function loadBook(dir) {
    selectedBookDir = dir;
    renderRail();
    clear(list);
    if (!dir) {
      list.appendChild(el("div", { class: "muted", style: { padding: "36px", textAlign: "center" } }, "文章库中暂无已导入的小说，请先点击「📖 导入新小说」。"));
      return;
    }
    list.appendChild(el("div", { class: "muted", style: { padding: "36px", textAlign: "center" } }, "正在加载章节…"));
    const br = await api("GET", `/api/article/novel/book?dir=${encodeURIComponent(dir)}`).catch(() => null);
    bookMeta = br?.meta || {};
    chapters = br?.chapters || [];
    renderList();
  }

  function renderRail() {
    clear(rail);
    if (!books.length) {
      rail.appendChild(el("div", { class: "muted", style: { fontSize: "12px", padding: "12px" } }, "暂无书目"));
      return;
    }
    books.forEach((b) => {
      rail.appendChild(el("button", {
        type: "button",
        class: "apcm-book-btn" + (b.bookDir === selectedBookDir ? " is-active" : ""),
        onClick: () => void loadBook(b.bookDir),
      },
        el("strong", null, `📖 ${b.title}`),
        el("span", { class: "muted", style: { fontSize: "11px" } }, `${b.doneChapters}/${b.totalChapters} 章已完成`)
      ));
    });
  }

  function renderList() {
    clear(list);
    if (!chapters.length) {
      list.appendChild(el("div", { class: "muted", style: { padding: "36px", textAlign: "center" } }, "该书暂无章节"));
      return;
    }
    chapters.forEach((ch, idx) => {
      list.appendChild(el("button", {
        type: "button",
        class: "apcm-ch-btn",
        onClick: async () => {
          let chPath = ch.path;
          if (!ch.materialized || !chPath) {
            try {
              const er = await api("POST", "/api/article/novel/extract-chapters", { bookDir: selectedBookDir, indices: [ch.segmentIndex] });
              chPath = er?.extracted?.[0];
            } catch (e) {
              toast(e?.message || "提取章节失败", { type: "error" });
              return;
            }
          }
          if (!chPath) return;
          const prev = idx > 0 ? chapters[idx - 1] : null;
          closeSelf();
          onPick?.({
            chapterPath: chPath,
            chapterTitle: ch.title,
            bookDir: selectedBookDir,
            bookTitle: bookMeta.title || selectedBookDir,
            seq: ch.seq,
            assetKitId: bookMeta.assetKitId || "",
            defaultStyleId: bookMeta.defaultStyleId || "",
            narrativePov: bookMeta.narrativePov || "",
            adaptStyle: bookMeta.adaptStyle || "",
            canvasId: ch.canvasId || "",
            prevHandoffSummary: prev?.handoffSummary || "",
          });
        },
      },
        el("span", { class: "mono muted", style: { fontSize: "11.5px", minWidth: "34px" } }, String(ch.seq || idx + 1).padStart(3, "0")),
        el("span", { style: { flex: "1", textAlign: "left", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" } }, ch.title),
        el("span", { class: "muted mono", style: { fontSize: "11px" } }, formatRunes(ch.runeCount)),
        ch.status === "done" ? el("span", { class: "anb-st is-done" }, "已完成") : (!ch.materialized ? el("span", { class: "anb-st is-unext" }, "自动提取") : null)
      ));
    });
  }

  const opener = stacked ? showStackedModal : showModal;
  const dlg = opener("📖 从文章选择小说章节", body, [
    { label: "取消", onClick: () => closeSelf() },
  ], { className: "modal-pick-chapter" });
  closeSelf = dlg?._closeSelf || (() => dlg?.close?.());
  await loadBook(selectedBookDir);
  return dlg;
}
