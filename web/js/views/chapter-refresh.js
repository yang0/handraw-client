import { api, confirmModal, el, toast } from "../api.js";
import { chapterNarrator, chapterStyle, invalidateChapterTakes } from "./chapter-movie.js";

const read = path => api("GET", path, null, { noCache: true });

// Use actual wires. Falling back to the first node on a multi-chain canvas can
// silently update a different chapter's batch.
function linked(graph, node, type, forward) {
  const hits = graph.edges.filter(e => (forward ? e.from : e.to) === node.id)
    .map(e => graph.nodes.find(n => n.id === (forward ? e.to : e.from)))
    .filter(n => n?.type === type);
  if (hits.length !== 1) throw new Error("请检查改写稿、画风与角色、分镜节点之间的连线");
  return hits[0];
}

async function readChapter(ref) {
  const q = new URLSearchParams({ dir: ref.projectDir, adaptation: ref.adaptation, key: ref.chapterKey || "" });
  if (ref.adaptationPath) q.set("adaptationPath", ref.adaptationPath);
  const cd = await read("/api/novel-studio/chapter/read?" + q);
  if (cd?.adaptation !== ref.adaptation || (ref.chapterKey && cd.key !== ref.chapterKey) ||
      (ref.adaptationPath && cd.adaptationPath !== ref.adaptationPath)) {
    throw new Error("原改写稿已移动或关联有变，请先回有声漫核对版本");
  }
  return cd;
}

// Existing storyboard pages can still refer to a costume or prop no longer in
// the manuscript. Retain only those extra bindings, never discard a page.
function retainBindings(data, previous, slides) {
  const keep = (list, old, id) => {
    if (!id || list.some(a => a.id === id)) return;
    const saved = old?.find(a => a.id === id);
    if (saved) list.push(saved);
  };
  for (const slide of slides) {
    for (const id of slide.characterIds || []) keep(data.characters, previous.characters, id);
    for (const [id, look] of Object.entries(slide.characterLooks || {})) {
      keep(data.characters, previous.characters, id);
      const ch = data.characters.find(c => c.id === id);
      if (ch) keep(ch.looks ||= [], previous.characters.find(c => c.id === id)?.looks, look);
    }
    for (const id of slide.propIds || []) keep(data.props, previous.props, id);
    keep(data.scenes, previous.scenes, slide.sceneId);
  }
}

async function loadAssets(source, bible, director, cd, slides) {
  const ref = source.novelStudioRef;
  const q = new URLSearchParams({ dir: ref.projectDir, adaptation: ref.adaptation });
  const [{ manifest }, { kit }] = await Promise.all([
    read("/api/novel-studio/tree?" + q), read("/api/asset-kits/" + encodeURIComponent(bible.assetKitId)),
  ]);
  if (kit?.id !== bible.assetKitId || manifest?.assetKitId !== bible.assetKitId)
    throw new Error("项目关联的资产库已变化，请先在资产盘点中核对");
  if (cd.readerLookError) throw new Error("未能读取本章造型关联，请在阅读页检查后再刷新");
  const { prepareComicAssets } = await import("./novel-comic.js");
  const { missing, sceneFallbacks = [], characterFallbacks = [], ...data } = await prepareComicAssets({ ...cd, adaptationText: source.novelText }, kit);
  if (missing.length) throw new Error("已保留原资产，请先在资产盘点补齐 " + missing.slice(0, 3).join("、") +
    (missing.length > 3 ? " 等 " + missing.length + " 项" : ""));
  if (!data.characters.length && !data.props.length && !data.scenes.length)
    throw new Error("未找到本章资产，已保留原内容");
  const style = bible.styleUserPicked || director.styleUserPicked
    ? bible.style || director.style1 : chapterStyle(manifest.defaultStyleId, kit, data.characters) || bible.style;
  retainBindings(data, bible, slides);
  return {
    ...data,
    ...chapterNarrator(kit),
    style,
    eraSpec: kit.eraSpec || "",
    worldSummary: kit.summary || "",
    characterFallbackCount: characterFallbacks.length,
    sceneFallbackCount: sceneFallbacks.length,
  };
}

export function createChapterRefresh({ state, xhsBatch, recordEdit, renderWorkspace, saveCanvas, signature, buildBible }) {
  let busy = false;
  async function refresh(node, assets) {
    const { graph, docId } = state;
    const bible = assets ? node : linked(graph, node, "novel_bible", true);
    const source = linked(graph, bible, "novel_source", false);
    const director = linked(graph, bible, "novel_director", true);
    const ref = source.novelStudioRef, ep = source.episodes?.[0];
    if (!ref?.projectDir || !ref.adaptation || !ep || source.episodes.length !== 1 ||
        source.sourceMode !== "script" || bible.assetMode !== "snapshot" || (!assets && source !== node))
      throw new Error("请检查当前画布关联的章节与改写稿");
    const batchId = director.batchId, original = source.novelText;
    const valid = () => {
      if (graph !== state.graph || docId !== state.docId || batchId !== director.batchId ||
          original !== source.novelText || ![source, bible, director].every(n => graph.nodes.includes(n)))
        throw new Error("画布已变化，请在当前画布重新刷新");
    };
    const [cd, detail] = await Promise.all([
      readChapter(ref), batchId ? read("/api/canvas/batch/" + encodeURIComponent(batchId)) : null,
    ]);
    const batch = detail?.batch;
    if (batchId && (!batch?.updatedAt || batch.items?.length !== 1 || batch.items[0].id !== ep.id))
      throw new Error("分镜与当前章节不匹配，已保留原内容");
    const slides = batch?.items[0].planSlides || [];
    const patch = { canvasId: docId, nodeId: director.id, topicId: ep.id, updatedAt: batch?.updatedAt };
    let changes;
    valid();
    if (assets) {
      changes = await loadAssets(source, bible, director, cd, slides);
      changes.chapterScopedTextSig = signature(original);
      patch.bible = buildBible({ ...bible, ...changes }, source, director);
    } else {
      const text = cd.adaptationText?.trim();
      if (!text) throw new Error("已保存的改写稿为空，已保留画布内容");
      if (original === text && ep.sourceExcerpt === text && (!batch || batch.items[0].sourceExcerpt === text))
        return toast("改写稿已是最新");
      if ((source.lastAnalyzedTextSig && signature(original) !== source.lastAnalyzedTextSig ||
           original !== ep.sourceExcerpt || batch && ![original, text].includes(batch.items[0].sourceExcerpt)) &&
          !await confirmModal({ title: "更新画布中的改写稿？", message: "画布中有不同版本的文稿。刷新将采用有声漫已保存的版本，保留手改提示词和成图。", confirmText: "使用已保存稿" })) return;
      patch.source = text;
    }
    valid();
    const result = batchId ? await xhsBatch.refreshChapter(batchId, patch, detail) : null;
    valid();
    let note;
    if (assets) {
      const { characterFallbackCount = 0, sceneFallbackCount = 0, ...assetChanges } = changes;
      Object.assign(bible, assetChanges, { assetRefreshVersion: Date.now() });
      invalidateChapterTakes(bible);
      director.style1 = bible.style;
      source.allowNoCharacters = !bible.characters.length;
      note = "本章资产已刷新" + (slides.length ? "，已有成图保持不变" : "") +
        (characterFallbackCount ? `；${characterFallbackCount} 位龙套将按文字外貌参考参与生图` : "") +
        (sceneFallbackCount ? `；${sceneFallbackCount} 个场景无图，将自动拼接场景文字提示词` : "");
    } else {
      ep.sourceExcerpt = source.novelText = patch.source;
      if (cd.adaptationFormat) {
        source.adaptationFormat = cd.adaptationFormat;
        if (source.novelStudioRef) source.novelStudioRef.adaptationFormat = cd.adaptationFormat;
      }
      source.lastAnalyzedTextSig = signature(patch.source);
      bible.shotLookNotes = [];
      bible.chapterScopedTextSig = "";
      const pages = result?.changedPages || [];
      note = result?.needsReplan
        ? "改写稿已刷新，已有成图保持不变；如需按新文稿重排分镜，可在导演台重新规划"
        : (pages.length ? "第 " + pages.join("、") + " 页配字有变化，可在审片台按需重出" : "改写稿已刷新，页数保持不变");
    }
    recordEdit(false);
    renderWorkspace();
    const saved = await saveCanvas({ silent: true, auto: true });
    if (!saved) throw new Error("节点已更新，画布保存失败，请手动保存");
    toast(note);
  }

  return node => {
    const assets = node.type === "novel_bible";
    const label = assets ? "刷新资产" : "刷新改写稿";
    const button = el("button", {
      type: "button", class: "pc-chapter-refresh",
      title: assets ? "同步本章图片、音色和试听，保留手选画风与已有成图"
        : "读取有声漫已保存的改写稿，保留页数、手改提示词和成图",
      onClick: async e => {
        e.stopPropagation();
        if (busy) return toast("正在刷新，请稍候");
        busy = button.disabled = true;
        button.setAttribute("aria-busy", "true");
        try { await refresh(node, assets); }
        catch (err) { toast(err.message || "刷新失败，请重试", { type: "error" }); }
        finally { busy = button.disabled = false; button.removeAttribute("aria-busy"); }
      },
    }, el("span", { "aria-hidden": "true" }, "↻"), label);
    return button;
  };
}
