import {
  api,
  clear,
  closeModal,
  confirmModal,
  el,
  getCachedApi,
  imgCacheKey,
  inkFeedback,
  isLoggedIn,
  isSiteImageModelRef,
  localImg,
  money,
  registerSaveShortcut,
  showModal,
  toast,
} from "../api.js";
import { maybeHandleGenerationPermissionError, preflightGeneratePermissions } from "../economy.js";
import { openMediaLightbox } from "../lightbox.js";
import { createTextModelPicker } from "../skills-ui.js";
import { chapterNarrator, chapterStyle } from "./chapter-movie.js";
import { DIRECTOR_TEXT_OPTIONS, NOVEL_FORMAT_STRATEGIES } from "./canvas-novel-promo.js";
import { openImageRegionEditorModal } from "./image-region-editor.js";
import {
  normalizeCustomLayoutStrategy,
  openCustomLayoutStrategyModal,
  summarizeCustomLayoutStrategy,
} from "./layout-strategy-modal.js";
import { comicEpisode, isEphemeralAssetScope, prepareComicAssets } from "./novel-comic.js";
import {
  isLogoLayout,
  openResourceDialog,
  ratioToCss,
  readModelPref,
  resourceId,
  resourceName,
  writeModelPref,
} from "./studio-controls.js";

function appendSafe(parent, ...items) {
  for (const item of items) {
    if (item === null || item === undefined || item === false) continue;
    if (Array.isArray(item)) appendSafe(parent, ...item);
    else parent.append(item);
  }
  return parent;
}

function clampInt(val, min, max, fallback) {
  const n = Number(val);
  if (!Number.isFinite(n)) return fallback;
  return Math.max(min, Math.min(max, Math.round(n)));
}

/**
 * Estimates a chapter's initial storyboard page count cleanly from its own structure or prose length,
 * never leaking another chapter's count or capping unestimated prose at 20 (#993).
 */
export function estimateChapterAutoPages(chapterData) {
  const explicitPages = Number(chapterData?.comicPages || 0);
  if (Number.isFinite(explicitPages) && explicitPages > 0) {
    return {
      pages: clampInt(explicitPages, 1, 20, 7),
      hasStructuredEstimate: true,
    };
  }
  const raw = String(chapterData?.adaptationText || "").trim();
  const format = String(chapterData?.adaptationFormat || "").trim().toLowerCase();
  if (raw) {
    const shots = raw.match(/^\s*\[画面\]/gm)?.length || 0;
    if (shots > 0) {
      return { pages: clampInt(shots, 1, 20, 7), hasStructuredEstimate: true };
    }
    const triBeats = raw.match(/^\s*[△▲]/gm)?.length || 0;
    if (triBeats > 0) {
      return { pages: clampInt(triBeats, 1, 20, 7), hasStructuredEstimate: true };
    }
    const mdScenes = raw.match(/^\s*##\s*(?:场|EP)\s*\d/gim)?.length || 0;
    if (mdScenes > 0 && format !== "prose") {
      const blocks = raw
        .split(/\n\s*\n/)
        .map((s) => s.trim())
        .filter((s) => s && !/^#{1,3}\s|^人物[：:]|^场景[：:]|^\[(连续性|转场|画面文字)\]/.test(s)).length;
      return {
        pages: clampInt(Math.max(mdScenes, Math.ceil(blocks / 2)), 1, 20, 7),
        hasStructuredEstimate: true,
      };
    }
    const charLen = Array.from(raw).length;
    return {
      pages: clampInt(Math.round(charLen / 350), 4, 12, 8),
      hasStructuredEstimate: false,
    };
  }
  return { pages: 8, hasStructuredEstimate: false };
}

/**
 * Restores pageCountMode & pageCount when adopting an existing batch item (#993).
 * Auto items explicitly carry `imageCountAuto: true`; custom or legacy fixed-count items
 * carry `imageCount > 0` without `imageCountAuto: true`.
 */
export function resolveAdoptedPageCountState(target, fallbackPageCount = 8) {
  const fb = clampInt(fallbackPageCount, 1, 20, 8);
  if (!target || typeof target !== "object") {
    return { pageCountMode: "auto", pageCount: fb };
  }
  if (target.imageCountAuto === true) {
    const synced = Array.isArray(target.planSlides) && target.planSlides.length > 0
      ? target.planSlides.length
      : (target.imageCount > 0 ? target.imageCount : fb);
    return {
      pageCountMode: "auto",
      pageCount: clampInt(synced, 1, 20, fb),
    };
  }
  if (target.imageCount > 0) {
    return {
      pageCountMode: "custom",
      pageCount: clampInt(target.imageCount, 1, 20, fb),
    };
  }
  return {
    pageCountMode: "auto",
    pageCount: clampInt(target.planSlides?.length || fb, 1, 20, fb),
  };
}

/**
 * Deterministic stage badge & dot classifier shared by sidebar tree, overview table, and tests (#989).
 */
export function getChapterStageBadge(ch) {
  const videoPath = String(ch?.videoPath || ch?.adaptationMeta?.videoPath || "").trim();
  const doneImages = Number(ch?.doneImages ?? ch?.adaptationMeta?.doneImages ?? 0) || 0;
  const status = String(ch?.status || ch?.adaptationMeta?.status || "").trim();
  const batchId = String(ch?.batchId || ch?.adaptationMeta?.batchId || "").trim();
  const canvasId = String(ch?.canvasId || ch?.adaptationMeta?.canvasId || "").trim();
  const hasAdaptation = Boolean(ch?.hasAdaptation || (ch?.adaptationText || "").trim() || status === "rewritten");

  if (videoPath) {
    return {
      key: "video",
      label: "🎞 已成片",
      shortLabel: "已成片",
      badgeCls: "is-done",
      dotCls: "is-video",
      tagCls: "is-video",
    };
  }
  if (doneImages > 0 || status === "done") {
    return {
      key: "images",
      label: doneImages > 0 ? `✓ 已出图 ${doneImages}` : "✓ 已出图",
      shortLabel: doneImages > 0 ? `已出图 ${doneImages}` : "已出图",
      badgeCls: "is-done",
      dotCls: "is-done",
      tagCls: "is-images",
    };
  }
  if (status === "planned" || status === "running" || batchId || canvasId) {
    return {
      key: "planned",
      label: "已拆镜",
      shortLabel: "已拆镜",
      badgeCls: "is-prog",
      dotCls: "is-planned",
      tagCls: "is-planned",
    };
  }
  if (hasAdaptation) {
    return {
      key: "rewritten",
      label: "已改写",
      shortLabel: "已改写",
      badgeCls: "is-prog",
      dotCls: "is-rw",
      tagCls: "is-rewritten",
    };
  }
  return {
    key: "draft",
    label: "未改写",
    shortLabel: "未改写",
    badgeCls: "is-draft",
    dotCls: "is-draft",
    tagCls: "",
  };
}

/**
 * Resolves chapter batch metadata from `chapterData` / `adaptationMeta` / `flatChapter`,
 * with defensive legacy fallback that reads `novel_director.batchId` from a legacy saved canvas doc (#989).
 */
export async function resolveChapterBatchInfo(chapterData, flatChapter, fetchApi = api) {
  const meta = chapterData?.adaptationMeta || {};
  let batchId = String(chapterData?.batchId || meta.batchId || flatChapter?.batchId || "").trim();
  let topicId = String(chapterData?.topicId || meta.topicId || flatChapter?.topicId || "").trim();
  const videoPath = String(chapterData?.videoPath || meta.videoPath || flatChapter?.videoPath || "").trim();
  const doneImages = Number(chapterData?.doneImages ?? meta.doneImages ?? flatChapter?.doneImages ?? 0) || 0;
  const status = String(chapterData?.status || meta.status || flatChapter?.status || "").trim();
  const canvasId = String(chapterData?.canvasId || meta.canvasId || flatChapter?.canvasId || "").trim();

  if (!batchId && canvasId && typeof fetchApi === "function") {
    try {
      const res = await fetchApi("GET", `/api/docs/canvas/${encodeURIComponent(canvasId)}`);
      const rawData = res?.doc?.data;
      const parsed = typeof rawData === "string" ? JSON.parse(rawData) : rawData;
      const nodes = Array.isArray(parsed?.nodes) ? parsed.nodes : [];
      const director = nodes.find((n) => n?.type === "novel_director");
      if (director?.batchId) {
        batchId = String(director.batchId).trim();
      }
      if (!topicId) {
        const vNode = nodes.find((n) => n?.type === "novel_video");
        if (vNode?.selectedTopicId) {
          topicId = String(vNode.selectedTopicId).trim();
        }
      }
    } catch {
      // Defensive fallback: ignore missing/deleted legacy canvas doc
    }
  }

  return {
    batchId,
    topicId,
    videoPath,
    doneImages,
    status,
    canvasId,
  };
}

/**
 * Resolves the generated image record for a storyboard slide from `GET /api/canvas/batch/{id}` detail.
 */
export function resolveSlideImageRecord(topicItem, slide, slideIdx, runs = {}, imagesMap = {}) {
  if (slide?.imageId) {
    if (imagesMap && imagesMap[slide.imageId]) return imagesMap[slide.imageId];
    if (slide.imageRunId && runs?.[slide.imageRunId]?.images) {
      const hit = runs[slide.imageRunId].images.find((im) => im.id === slide.imageId);
      if (hit) return hit;
    }
    for (const runObj of Object.values(runs || {})) {
      const hit = (runObj?.images || []).find((im) => im.id === slide.imageId);
      if (hit) return hit;
    }
  }
  const runImgs = topicItem?.runId ? (runs?.[topicItem.runId]?.images || []) : [];
  if (runImgs.length) {
    return runImgs.find((im) => im.idx === slideIdx) || runImgs[slideIdx] || null;
  }
  return null;
}

function extractRefPaths(refSpecs) {
  const list = Array.isArray(refSpecs) ? refSpecs : [];
  return list
    .map((r) => String(r?.path || r?.localPath || "").trim())
    .filter(Boolean);
}

/**
 * Builds a multi-character-safe `NovelBible` payload where EVERY persistent character
 * has its own independent entry and primary turnaround image (`AGENTS.md` invariant).
 */
export function buildComicNovelBible({
  manifest = null,
  chapterData = null,
  recipe = {},
  kit = null,
  preparedAssets = null,
} = {}) {
  const prep = preparedAssets || { characters: [], props: [], scenes: [], shotLookNotes: [] };
  const rawChars = Array.isArray(prep.characters) && prep.characters.length
    ? prep.characters
    : (Array.isArray(kit?.characters) ? kit.characters : []);
  const rawProps = Array.isArray(prep.props) ? prep.props : [];
  const rawScenes = Array.isArray(prep.scenes) ? prep.scenes : [];

  const defaultStyleId = chapterStyle(manifest?.defaultStyleId, kit, rawChars);
  const narrator = chapterNarrator(kit);
  const rawPov = String(
    chapterData?.recipeNarrativePov ||
      chapterData?.adaptationMeta?.narrativePov ||
      recipe?.narrativePov ||
      manifest?.narrativePov ||
      kit?.narrativePov ||
      "third_person"
  ).trim();
  const narrativePov = rawPov === "first_person" || rawPov === "dialogue" ? rawPov : "third_person";

  const characters = rawChars.map((ch, idx) => {
    const looks = Array.isArray(ch?.looks) ? ch.looks : [];
    const activeLook = looks.find((lk) => lk.id === ch?.activeLookId) || looks[0] || null;
    const effectiveSpecs = Array.isArray(activeLook?.refSpecs) && activeLook.refSpecs.length
      ? activeLook.refSpecs
      : (Array.isArray(ch?.refSpecs) ? ch.refSpecs : []);
    const allPaths = extractRefPaths(effectiveSpecs);
    const primaryPath = allPaths[0] || "";
    const extraPaths = allPaths.slice(1);
    const aliases = Array.isArray(ch?.aliases)
      ? ch.aliases.map((a) => String(a || "").trim()).filter(Boolean)
      : [];

    return {
      id: String(ch?.id || `char_${idx + 1}`),
      name: String(ch?.name || `角色${idx + 1}`),
      aliases,
      roleTag: String(ch?.roleTag || ""),
      scope: isEphemeralAssetScope(ch?.scope) ? "ephemeral" : String(ch?.scope || "arc"),
      gender: String(ch?.gender || ""),
      age: String(activeLook?.age || ch?.age || ""),
      baseFeatures: String(ch?.baseFeatures || ""),
      appearance: String(activeLook?.appearance || ch?.appearance || ""),
      wardrobe: String(activeLook?.wardrobe || ch?.wardrobe || activeLook?.outfitScene || ""),
      clothing: String(activeLook?.clothing || ch?.clothing || activeLook?.wardrobe || ch?.wardrobe || activeLook?.outfitScene || ""),
      personality: String(ch?.personality || ""),
      voiceId: String(activeLook?.voiceId || ch?.voiceId || ""),
      voicePrompt: String(activeLook?.voicePrompt || ch?.voicePrompt || ""),
      auditionLine: String(activeLook?.auditionLine || ch?.auditionLine || ""),
      imagePath: primaryPath,
      extraRefPaths: extraPaths,
      refSpecs: effectiveSpecs,
      activeLookId: String(activeLook?.id || ch?.activeLookId || ""),
      looks,
    };
  });

  const props = rawProps.map((pr, idx) => {
    const specs = Array.isArray(pr?.refSpecs) ? pr.refSpecs : [];
    const paths = extractRefPaths(specs);
    return {
      id: String(pr?.id || `prop_${idx + 1}`),
      name: String(pr?.name || `道具${idx + 1}`),
      aliases: Array.isArray(pr?.aliases) ? pr.aliases.filter(Boolean) : [],
      inscription: String(pr?.inscription || ""),
      scope: String(pr?.scope || "arc"),
      description: String(pr?.description || ""),
      styleId: String(pr?.styleId || ""),
      imagePath: paths[0] || "",
      refSpecs: specs,
    };
  });

  const scenes = rawScenes.map((sc, idx) => {
    const specs = Array.isArray(sc?.refSpecs) ? sc.refSpecs : [];
    const paths = extractRefPaths(specs);
    return {
      id: String(sc?.id || `scene_${idx + 1}`),
      name: String(sc?.name || `场景${idx + 1}`),
      scope: String(sc?.scope || "arc"),
      activeVariantId: String(sc?.activeVariantId || ""),
      variants: Array.isArray(sc?.variants) ? sc.variants : [],
      description: String(sc?.description || ""),
      imagePath: paths[0] || "",
      refSpecs: specs,
    };
  });

  return {
    title: String(manifest?.title || kit?.name || chapterData?.title || "未命名有声漫").trim(),
    genre: String(manifest?.genre || kit?.genre || "").trim(),
    eraSpec: String(manifest?.eraSpec || kit?.eraSpec || "").trim(),
    worldSummary: String(manifest?.worldSetting || manifest?.summary || kit?.summary || "").trim(),
    style: defaultStyleId,
    narrativePov,
    ...narrator,
    shotLookNotes: Array.isArray(prep.shotLookNotes) ? prep.shotLookNotes : [],
    characters,
    props,
    scenes,
  };
}

/**
 * Builds the `POST /api/canvas/batch/start` payload for native `#comic` Stage ④ (`canvasId: ""`).
 * Honors `AGENTS.md` No-Cover-Page invariant for comics/story series (`SB-006` default layout, never `SC-001`).
 */
export function buildComicBatchStartPayload({
  manifest = null,
  chapterData = null,
  recipe = {},
  kit = null,
  preparedAssets = null,
  formatStrategy = "hybrid_promo",
  customLayoutStrategy = null,
  lockedLayout = "SB-006",
  pageCountMode = "auto",
  imageCountAuto = undefined,
  pageCount = 7,
  ratio = "3:4",
  resolution = "1k",
  imgModelRef = "",
  textModelRef = "",
  gateMode = "plan_first",
} = {}) {
  const novelBible = buildComicNovelBible({
    manifest,
    chapterData,
    recipe,
    kit,
    preparedAssets,
  });
  const activeStyleId = novelBible.style || String(manifest?.defaultStyleId || kit?.defaultStyleId || "").trim();
  const chapterTitle = String(chapterData?.adaptationTitle || chapterData?.title || "未命名章节").trim();
  const rawScript = String(chapterData?.adaptationText || "").trim();
  const ep = comicEpisode(rawScript, chapterTitle, chapterData?.adaptationFormat || "");
  const isAuto = typeof imageCountAuto === "boolean" ? imageCountAuto : pageCountMode !== "custom";
  const count = clampInt(pageCount, 1, 20, ep.imageCount || 7);
  const safeLockedLayout = !lockedLayout || String(lockedLayout).toUpperCase() === "SC-001"
    ? "SB-006"
    : String(lockedLayout).trim().toUpperCase();

  const episodeItem = {
    ...ep,
    imageCountAuto: isAuto,
    imageCount: isAuto ? 0 : count,
    shotLookNotes: Array.isArray(preparedAssets?.shotLookNotes) ? preparedAssets.shotLookNotes : [],
  };

  const resNorm = String(resolution || "1k").trim().toLowerCase() === "2k" ? "2k" : "1k";

  return {
    title: `${novelBible.title} · ${chapterTitle}`.slice(0, 48),
    workflowKind: "novel_promo",
    canvasId: "",
    formatStrategy: formatStrategy || "hybrid_promo",
    ...(formatStrategy === "custom" && customLayoutStrategy
      ? { customLayoutStrategy: normalizeCustomLayoutStrategy(customLayoutStrategy) }
      : {}),
    gateMode: gateMode === "auto" ? "auto" : "plan_first",
    styleStrategy: "single",
    stylePool: [],
    onError: "pause",
    novelBible,
    persona: {
      name: novelBible.title || "有声漫剧组",
      niche: novelBible.genre ? `有声漫剧（${novelBible.genre}）` : "有声漫剧",
      audience: "小说与漫剧读者",
      tone: "悬念沉浸",
      pillars: novelBible.worldSummary || "",
      taboos: "严禁人物串脸、设定前后矛盾或首镜海报封面化",
      defaultStyle: activeStyleId,
      defaultLayout: formatStrategy === "single_layout" ? safeLockedLayout : "SB-006",
      defaultRatio: ratio || "3:4",
      defaultImageCount: isAuto ? (ep.imageCount || 7) : episodeItem.imageCount,
    },
    visualConfig: {
      ...DIRECTOR_TEXT_OPTIONS,
      mode: "graphic-text",
      style1: activeStyleId,
      layout: formatStrategy === "single_layout" ? safeLockedLayout : "",
      ratio: ratio || "3:4",
      resolution: resNorm,
      modelRef: String(imgModelRef || "").trim(),
    },
    copyConfig: {
      platform: "xiaohongshu",
      tone: "悬念沉浸",
      modelRef: String(textModelRef || "").trim(),
    },
    items: [episodeItem],
  };
}

/**
 * Formats `slide.onScreenDialogues` + `slide.onScreenSfx` for the inline "旁白与对白气泡" editor.
 */
export function formatSlideDialogueText(slide) {
  const lines = [];
  const dlgs = Array.isArray(slide?.onScreenDialogues) ? slide.onScreenDialogues : [];
  for (const d of dlgs) {
    const line = String(d?.line || "").trim();
    if (!line) continue;
    const spk = String(d?.characterName || "").trim();
    lines.push(spk ? `${spk}：${line}` : line);
  }
  const sfx = Array.isArray(slide?.onScreenSfx) ? slide.onScreenSfx.map((s) => String(s || "").trim()).filter(Boolean) : [];
  if (sfx.length) {
    lines.push(`[音效] ${sfx.join(" / ")}`);
  }
  return lines.join("\n");
}

/**
 * Parses lines from the inline "旁白与对白气泡" editor back onto `slide.onScreenDialogues` & `slide.onScreenSfx`.
 */
export function applySlideDialogueText(slide, rawText, characters = []) {
  if (!slide || typeof slide !== "object") return slide;
  const charList = Array.isArray(characters) ? characters : [];
  const findChar = (speaker) => {
    const clean = String(speaker || "").trim().toLowerCase();
    if (!clean || clean === "旁白" || clean === "vo" || clean === "os") return null;
    return charList.find((c) => {
      if (String(c?.name || "").trim().toLowerCase() === clean) return true;
      return Array.isArray(c?.aliases) && c.aliases.some((a) => String(a || "").trim().toLowerCase() === clean);
    }) || null;
  };

  const nextDlgs = [];
  const nextSfx = [];
  const rows = String(rawText || "").replace(/\r\n/g, "\n").split("\n");
  for (const row of rows) {
    const tr = row.trim();
    if (!tr) continue;
    const sfxMatch = tr.match(/^(?:\[音效\]|【音效】|\[SFX\]|音效[：:])\s*(.+)$/i);
    if (sfxMatch) {
      const parts = sfxMatch[1].split(/[/｜|、,，]+/).map((s) => s.trim()).filter(Boolean);
      nextSfx.push(...parts);
      continue;
    }
    const spkMatch = tr.match(/^([^：:\s]{1,16})[：:]\s*(.+)$/);
    if (spkMatch) {
      const spk = spkMatch[1].trim();
      const content = spkMatch[2].trim();
      if (!content) continue;
      const hit = findChar(spk);
      nextDlgs.push({
        ...(hit?.id ? { characterId: hit.id } : {}),
        characterName: hit?.name || spk,
        line: content,
      });
    } else {
      nextDlgs.push({
        line: tr,
      });
    }
  }
  slide.onScreenDialogues = nextDlgs;
  slide.onScreenSfx = nextSfx;
  return slide;
}

/**
 * Merges the edited `workingItem` back into the full `batch.items` array so `PATCH /api/canvas/batch/{id}/items`
 * never drops or reorders non-`done` sibling episodes on legacy multi-episode batches (#989).
 */
export function mergeWorkingItemIntoBatchItems(batchItems, workingItem) {
  if (!workingItem) return Array.isArray(batchItems) ? batchItems : [];
  const all = Array.isArray(batchItems) ? batchItems : [];
  if (all.some((it) => it?.id === workingItem.id)) {
    return all.map((it) => (it?.id === workingItem.id ? workingItem : it));
  }
  return [...all, workingItem];
}

/**
 * Builds the `POST /api/images/save-batch` payload preserving native lossless aspect ratios
 * (`3:4` / `9:16` / `16:9`) across both `plan_first` single-slide and `auto` batch flows (#989).
 */
export function buildSlidePackExportPayload({
  slides = [],
  workingItem = null,
  runs = {},
  imagesMap = {},
  chapterTitle = "本章",
  mode = "downloads",
} = {}) {
  const list = Array.isArray(slides) ? slides : [];
  const items = [];
  list.forEach((sl, idx) => {
    const im = resolveSlideImageRecord(workingItem, sl, idx, runs, imagesMap);
    if (im?.status === "done" && (im.path || im.id)) {
      items.push({
        imageId: String(im.id || ""),
        path: String(im.path || ""),
        title: `P${String(idx + 1).padStart(2, "0")}`,
      });
    }
  });
  const cleanTitle = String(chapterTitle || "本章").trim() || "本章";
  return {
    items,
    mode,
    subfolder: `${cleanTitle}_漫画分镜`,
    reveal: true,
  };
}

function collectImageModelOptions(modRes) {
  const groups = [];
  const rawSite = modRes?.site;
  const siteList = Array.isArray(rawSite)
    ? rawSite
    : (rawSite?.specifications || rawSite?.models || rawSite?.items || []);
  const siteItems = [];
  for (const m of siteList) {
    const id = String(m?.model || m?.id || "").trim();
    if (!id) continue;
    const caps = Array.isArray(m?.capabilities) ? m.capabilities : [];
    if (caps.length && !caps.includes("image") && !id.includes("image")) continue;
    siteItems.push({
      ref: id.startsWith("site:") ? id : `site:${id}`,
      label: String(m?.label || m?.name || id).trim(),
      sub: String(m?.description || m?.tier || "官方生图引擎").trim(),
    });
  }
  if (siteItems.length) {
    groups.push({ title: "官方聚合生图引擎", items: siteItems });
  }
  for (const p of modRes?.providers || []) {
    if (!p?.id || p?.enabled === false) continue;
    const pItems = [];
    for (const m of p?.models || []) {
      const mid = String(m?.id || m?.model || "").trim();
      if (!mid) continue;
      const cap = String(m?.capability || m?.type || "").toLowerCase();
      const caps = Array.isArray(m?.capabilities) ? m.capabilities.map((x) => String(x).toLowerCase()) : [];
      const looksImage = cap === "image" || caps.includes("image") || (!cap && !caps.length && /image|flux|dall|sd|imagen|seedream|jimeng|wanx|kolors/i.test(mid));
      if (!looksImage) continue;
      pItems.push({
        ref: `${p.id}:${mid}`,
        label: String(m?.label || m?.name || mid).trim(),
        sub: String(p?.name || p?.id || "自定义接口").trim(),
      });
    }
    if (pItems.length) {
      groups.push({ title: `自带接口 · ${p.name || p.id}`, items: pItems });
    }
  }
  if (!groups.length) {
    groups.push({
      title: "默认生图引擎",
      items: [{ ref: "site:gpt-image-2.6", label: "GPT Image 2.6", sub: "官方默认生图模型" }],
    });
  }
  return groups;
}

function resolveImageModelLabel(modelRef, modRes) {
  const ref = String(modelRef || "").trim();
  if (!ref) return "默认生图模型";
  for (const g of collectImageModelOptions(modRes)) {
    const hit = g.items.find((it) => it.ref === ref);
    if (hit) return hit.label;
  }
  return ref.replace(/^site:/, "");
}

const FORMAT_STRATEGY_ICONS = {
  hybrid_promo: "🔥",
  comic_storyboard: "🎞️",
  social_story_cards: "🃏",
  infographic_decode: "🧩",
  single_layout: "🎯",
  custom: "🎛️",
};

/**
 * Native Stage `④ 分镜生图` mounted directly inside `#comic` (`web/js/views/comic-storyboard.js`, #989).
 */
export function renderComicStoryboard(host, {
  projectDir = "",
  manifest = null,
  adaptation = "漫剧主线版",
  recipe = {},
  chapterData = null,
  flatChapters = [],
  assetKit = null,
  modRes = {},
  onGoTab = null,
  onKitUpdated = null,
  onImportNovel = null,
  onTreeRefresh = null,
  onStatusChange = null,
} = {}) {
  clear(host);
  let disposed = false;

  if (!chapterData) {
    const emptyWrap = el("div", { class: "csb-shell" },
      el("div", { class: "csb-guided-card" },
        el("div", { style: { fontSize: "36px" } }, "🎬"),
        el("strong", { style: { fontSize: "16px" } }, flatChapters.length ? "请先从左侧目录选择一章制作分镜" : "当前项目尚未导入小说章节"),
        el("span", { class: "muted", style: { fontSize: "12.5px", lineHeight: "1.6" } },
          flatChapters.length
            ? "选中章节后，可在此一键将改写剧本拆解为 P1–PN 漫画分镜卡、审校对白气泡并批量出图。"
            : "导入 TXT / Markdown 小说自动拆章后，即可按「剧本改写 → 资产定妆 → 分镜生图 → 合成视频」一站式出片。"
        ),
        !flatChapters.length && onImportNovel
          ? el("button", { type: "button", class: "btn btn-primary", onClick: () => onImportNovel() }, "＋ 导入小说 / 新卷")
          : null
      )
    );
    host.appendChild(emptyWrap);
    const noop = () => { disposed = true; };
    noop.setKit = () => {};
    return noop;
  }

  const curFlat = flatChapters.find((c) => c.key === chapterData.key) || null;
  const chapterPageEst = estimateChapterAutoPages(chapterData);
  const initEstPages = chapterPageEst.pages;
  const hasStructuredEstimate = chapterPageEst.hasStructuredEstimate;

  const st = {
    kit: assetKit || null,
    prepared: null,
    catalog: {
      styles: getCachedApi("/api/resources/styles")?.items || [],
      layouts: getCachedApi("/api/resources/layouts")?.items || [],
    },
    loadingInit: true,
    batchId: "",
    topicId: "",
    detail: null, // { batch, runs, images, stats, running }
    workingItem: null,
    dirtySlides: false,
    savingSlides: false,
    startingBatch: false,
    generatingSlides: new Set(),
    formatStrategy: "hybrid_promo",
    customLayoutStrategy: null,
    lockedLayout: "SB-006",
    pageCountMode: "auto",
    pageCount: clampInt(initEstPages, 1, 20, 8),
    ratio: "3:4",
    resolution: "1k",
    textModelRef: readModelPref("canvas", "text") || modRes?.sceneModels?.canvas || modRes?.defaultTextModel || "",
    imgModelRef: readModelPref("canvas", "image") || modRes?.defaultModel || "site:gpt-image-2.6",
    viewMode: "grid", // grid | wide
    quote: null,
    quoteSeq: 0,
    pollTimer: null,
    autoSaveTimer: null,
    fixingAssets: new Set(),
    activeAssetGenKeys: new Map(),
    assetGenPollTimer: null,
  };

  const root = el("div", { class: "csb-shell" });
  host.appendChild(root);

  let saveBtnEl = null;
  let quoteBadgeEl = null;

  function stopPoll() {
    if (st.pollTimer) {
      clearInterval(st.pollTimer);
      st.pollTimer = null;
    }
  }

  function clearAutoSaveTimer() {
    if (st.autoSaveTimer) {
      clearTimeout(st.autoSaveTimer);
      st.autoSaveTimer = null;
    }
  }

  function getSlides() {
    return Array.isArray(st.workingItem?.planSlides) ? st.workingItem.planSlides : [];
  }

  function getRuns() {
    return st.detail?.runs || {};
  }

  function getImagesMap() {
    return st.detail?.images || {};
  }

  function countSlideProgress() {
    const slides = getSlides();
    const runs = getRuns();
    const imagesMap = getImagesMap();
    let done = 0;
    let failed = 0;
    let running = 0;
    slides.forEach((sl, idx) => {
      const im = resolveSlideImageRecord(st.workingItem, sl, idx, runs, imagesMap);
      if (im?.status === "done" && (im.path || im.thumb)) done++;
      else if (im?.status === "failed" || im?.status === "canceled") failed++;
      else if (im?.status === "running" || im?.status === "queued" || st.generatingSlides.has(idx)) running++;
    });
    return {
      total: slides.length,
      done,
      failed,
      running,
      remaining: Math.max(0, slides.length - done),
    };
  }

  function isBatchActive() {
    const bStatus = st.detail?.batch?.status || "";
    const tStatus = st.workingItem?.status || "";
    return Boolean(
      st.detail?.running ||
      bStatus === "running" ||
      bStatus === "planning" ||
      tStatus === "planning" ||
      tStatus === "generating" ||
      st.generatingSlides.size > 0
    );
  }

  async function syncChapterMetaToServer({ batchId = st.batchId, topicId = st.topicId, status = "", doneImages = undefined } = {}) {
    if (!projectDir) return;
    const prog = countSlideProgress();
    const effDone = typeof doneImages === "number" ? doneImages : prog.done;
    const effStatus = status || (effDone > 0 && effDone >= prog.total && prog.total > 0
      ? "done"
      : (effDone > 0 ? "done" : (prog.total > 0 || batchId ? "planned" : "")));

    if (chapterData) {
      if (batchId) chapterData.batchId = batchId;
      if (topicId) chapterData.topicId = topicId;
      chapterData.doneImages = effDone;
      if (effStatus) chapterData.status = effStatus;
      if (!chapterData.adaptationMeta) chapterData.adaptationMeta = {};
      if (batchId) chapterData.adaptationMeta.batchId = batchId;
      if (topicId) chapterData.adaptationMeta.topicId = topicId;
      chapterData.adaptationMeta.doneImages = String(effDone);
      if (effStatus) chapterData.adaptationMeta.status = effStatus;
    }
    if (curFlat) {
      if (batchId) curFlat.batchId = batchId;
      if (topicId) curFlat.topicId = topicId;
      curFlat.doneImages = effDone;
      if (effStatus) curFlat.status = effStatus;
    }
    onStatusChange?.();

    try {
      await api("POST", "/api/novel-studio/chapter/sync-status", {
        dir: projectDir,
        adaptation,
        adaptationPath: chapterData?.adaptationPath || curFlat?.adaptationPath || "",
        chapterKey: chapterData?.key || curFlat?.key || "",
        ...(effStatus ? { status: effStatus } : {}),
        ...(batchId ? { batchId } : {}),
        ...(topicId ? { topicId } : {}),
        doneImages: effDone,
      });
      onTreeRefresh?.();
    } catch {
      // ignore transient frontmatter write contention
    }
  }

  function adoptBatchDetail(res, { preserveDirty = true } = {}) {
    if (!res?.batch) return;
    const prevDone = countSlideProgress().done;
    const prevTotal = getSlides().length;
    st.detail = res;
    st.batchId = res.batch.id || st.batchId;
    const items = Array.isArray(res.batch.items) ? res.batch.items : [];
    const target = (st.topicId && items.find((it) => it.id === st.topicId)) || items[0] || null;
    if (target) {
      st.topicId = target.id;
      if (preserveDirty && st.dirtySlides && st.workingItem && st.workingItem.id === target.id) {
        // Merge only newly generated image bindings without clobbering user's in-progress textarea edits!
        const incomingSlides = Array.isArray(target.planSlides) ? target.planSlides : [];
        const localSlides = Array.isArray(st.workingItem.planSlides) ? st.workingItem.planSlides : [];
        if (incomingSlides.length === localSlides.length) {
          localSlides.forEach((loc, i) => {
            const inc = incomingSlides[i];
            if (inc?.imageId) loc.imageId = inc.imageId;
            if (inc?.imageRunId) loc.imageRunId = inc.imageRunId;
          });
          st.workingItem.status = target.status;
          st.workingItem.runId = target.runId;
          st.workingItem.postId = target.postId;
        }
      } else {
        st.workingItem = JSON.parse(JSON.stringify(target));
      }
      const adoptedPages = resolveAdoptedPageCountState(target, initEstPages);
      st.pageCountMode = adoptedPages.pageCountMode;
      st.pageCount = adoptedPages.pageCount;
    }
    const b = res.batch;
    if (b.formatStrategy) st.formatStrategy = b.formatStrategy;
    if (b.customLayoutStrategy) st.customLayoutStrategy = b.customLayoutStrategy;
    if (b.visualConfig?.layout && b.visualConfig.layout.toUpperCase() !== "SC-001") {
      st.lockedLayout = b.visualConfig.layout;
    }
    if (b.visualConfig?.ratio) st.ratio = b.visualConfig.ratio;
    if (b.visualConfig?.resolution) st.resolution = String(b.visualConfig.resolution).toLowerCase() === "2k" ? "2k" : "1k";
    if (b.visualConfig?.modelRef) st.imgModelRef = b.visualConfig.modelRef;
    if (b.copyConfig?.modelRef) st.textModelRef = b.copyConfig.modelRef;

    const nextProg = countSlideProgress();
    if (nextProg.done !== prevDone || nextProg.total !== prevTotal) {
      void syncChapterMetaToServer({
        batchId: st.batchId,
        topicId: st.topicId,
        doneImages: nextProg.done,
      });
    }
  }

  function ensurePollingState() {
    if (disposed || !st.batchId) {
      stopPoll();
      return;
    }
    if (isBatchActive()) {
      if (!st.pollTimer) {
        st.pollTimer = setInterval(() => {
          void pollBatchOnce();
        }, 1800);
      }
    } else {
      stopPoll();
    }
  }

  let pollInFlight = false;
  async function pollBatchOnce() {
    if (disposed || !st.batchId || pollInFlight) return;
    pollInFlight = true;
    try {
      const prevActive = isBatchActive();
      const prevSnap = JSON.stringify(
        getSlides().map((sl, idx) => {
          const im = resolveSlideImageRecord(st.workingItem, sl, idx, getRuns(), getImagesMap());
          return [sl.layout, im?.id || "", im?.status || "", im?.error || ""];
        })
      );
      const prevTotal = getSlides().length;
      const res = await api("GET", `/api/canvas/batch/${encodeURIComponent(st.batchId)}`);
      if (disposed) return;
      adoptBatchDetail(res, { preserveDirty: true });
      const nextActive = isBatchActive();
      const nextSnap = JSON.stringify(
        getSlides().map((sl, idx) => {
          const im = resolveSlideImageRecord(st.workingItem, sl, idx, getRuns(), getImagesMap());
          return [sl.layout, im?.id || "", im?.status || "", im?.error || ""];
        })
      );
      ensurePollingState();
      // Only repaint DOM when slide count, image statuses, or active state actually changed,
      // and never wipe focus while an inline textarea is actively focused!
      const activeTag = typeof document !== "undefined" ? document.activeElement?.tagName : "";
      const typingInline = activeTag === "TEXTAREA" && root.contains(document.activeElement);
      if (!typingInline && (prevActive !== nextActive || prevSnap !== nextSnap || prevTotal !== getSlides().length)) {
        paint();
      }
    } catch {
      stopPoll();
    } finally {
      pollInFlight = false;
    }
  }

  function syncSaveButtonUI() {
    if (!saveBtnEl) return;
    saveBtnEl.disabled = st.savingSlides || !st.dirtySlides || isBatchActive();
    saveBtnEl.textContent = st.savingSlides
      ? "⏳ 保存中…"
      : (st.dirtySlides ? "💾 保存分镜词 ●" : "💾 已保存");
  }

  function scheduleSlideAutoSave() {
    st.dirtySlides = true;
    syncSaveButtonUI();
    clearAutoSaveTimer();
    st.autoSaveTimer = setTimeout(() => {
      if (!disposed && st.dirtySlides && !isBatchActive()) {
        void saveSlideEdits({ silent: true });
      }
    }, 1400);
  }

  async function saveSlideEdits({ silent = false } = {}) {
    clearAutoSaveTimer();
    if (!st.batchId || !st.workingItem || st.savingSlides) return true;
    st.savingSlides = true;
    syncSaveButtonUI();
    try {
      const slides = getSlides();
      slides.forEach((sl, i) => {
        sl.index = i;
        sl.text = "";
      });
      st.workingItem.imageCount = Math.max(1, slides.length);
      const mergedItems = mergeWorkingItemIntoBatchItems(st.detail?.batch?.items, st.workingItem);
      const res = await api("PATCH", `/api/canvas/batch/${encodeURIComponent(st.batchId)}/items`, {
        items: mergedItems,
      });
      if (disposed) return false;
      st.dirtySlides = false;
      if (res?.batch) {
        adoptBatchDetail({ ...st.detail, ...res }, { preserveDirty: false });
      }
      if (!silent) {
        inkFeedback("已保存分镜词", { tone: "seal" });
      }
      syncSaveButtonUI();
      return true;
    } catch (e) {
      if (!disposed) toast(e?.message || "保存分镜词失败", { type: "error" });
      syncSaveButtonUI();
      return false;
    } finally {
      st.savingSlides = false;
      syncSaveButtonUI();
    }
  }

  function getQuoteTargetCount() {
    const prog = countSlideProgress();
    if (prog.total > 0) return { count: Math.max(1, prog.remaining), isAutoEst: false, isAdaptive: false };
    if (st.pageCountMode === "auto") {
      return { count: clampInt(initEstPages, 1, 20, 8), isAutoEst: true, isAdaptive: !hasStructuredEstimate };
    }
    return { count: st.pageCount, isAutoEst: false, isAdaptive: false };
  }

  function formatQuoteText() {
    const { count, isAutoEst, isAdaptive } = getQuoteTargetCount();
    const adaptivePrefix = `自动页数 · 按剧本自适应（按实际出图计费，估约 ${count} 张`;
    if (!isSiteImageModelRef(st.imgModelRef)) {
      if (isAutoEst && isAdaptive) return `${adaptivePrefix} · 自带接口）`;
      return isAutoEst ? `自动页数 · 约 ${count} 张` : `自带接口 · ${count} 张`;
    }
    if (!isLoggedIn()) {
      if (isAutoEst && isAdaptive) return `${adaptivePrefix}）`;
      return isAutoEst ? `自动页数 · 约 ${count} 张` : `登录后可用免额 · ${count} 张`;
    }
    const q = st.quote;
    if (!q) {
      if (isAutoEst && isAdaptive) return `${adaptivePrefix}）`;
      return isAutoEst ? `自动页数 · 约 ${count} 张` : `${st.resolution.toUpperCase()} · ${count} 张`;
    }
    const disp = String(q.display || q.priceText || "").trim();
    if (disp) {
      if (isAutoEst && isAdaptive) return `${adaptivePrefix} · ${disp}）`;
      return isAutoEst ? `自动页数 · 约 ${disp}` : disp;
    }
    const freeCnt = Number(q.freeCount ?? 0);
    const totalCents = Number(q.totalCents ?? 0);
    if (freeCnt > 0 && totalCents <= 0) {
      if (isAutoEst && isAdaptive) return `${adaptivePrefix} · 免额抵扣）`;
      return isAutoEst ? `自动页数 · 约 ${count} 张（免额抵扣）` : `免额抵扣 ${count} 张`;
    }
    if (totalCents > 0) {
      if (isAutoEst && isAdaptive) {
        return freeCnt > 0
          ? `${adaptivePrefix} · ${money(totalCents)}，免额 ${freeCnt} 张）`
          : `${adaptivePrefix} · ${money(totalCents)}）`;
      }
      if (isAutoEst) {
        return freeCnt > 0
          ? `自动页数 · 约 ${money(totalCents)}（免额 ${freeCnt} 张）`
          : `自动页数 · 约 ${money(totalCents)}`;
      }
      return freeCnt > 0
        ? `预计 ${money(totalCents)}（免额 ${freeCnt} 张）`
        : `预计 ${money(totalCents)}`;
    }
    if (isAutoEst && isAdaptive) return `${adaptivePrefix}）`;
    return isAutoEst ? `自动页数 · 约 ${count} 张` : `${st.resolution.toUpperCase()} · ${count} 张`;
  }

  async function refreshQuote() {
    if (quoteBadgeEl) quoteBadgeEl.textContent = formatQuoteText();
    if (!isSiteImageModelRef(st.imgModelRef) || !isLoggedIn()) return;
    const { count } = getQuoteTargetCount();
    const seq = ++st.quoteSeq;
    try {
      const q = await api("POST", "/api/quote", {
        modelRef: st.imgModelRef,
        resolution: st.resolution.toLowerCase(),
        quality: "standard",
        count,
      });
      if (disposed || seq !== st.quoteSeq) return;
      st.quote = q || null;
      if (quoteBadgeEl) quoteBadgeEl.textContent = formatQuoteText();
    } catch {
      if (!disposed && seq === st.quoteSeq && quoteBadgeEl) {
        quoteBadgeEl.textContent = formatQuoteText();
      }
    }
  }

  function getReadinessStatus() {
    const issues = [];
    let staleLook = false;
    let missingItems = [];
    if (chapterData?.readerLookError) {
      issues.push("无法读取本章造型关联，请先在阅读页检查角色造型设置");
      staleLook = true;
    }
    const prep = st.prepared;
    if (!st.kit) {
      issues.push("当前项目尚未关联或创建角色资产库");
    } else if (prep) {
      if (Array.isArray(prep.missingItems)) {
        missingItems = prep.missingItems;
      }
      if (Array.isArray(prep.missing) && prep.missing.length > 0) {
        issues.push(...prep.missing);
        if (prep.missing.some((m) => String(m).includes("造型已失效")) || missingItems.some((m) => m.reason === "stale_look")) {
          staleLook = true;
        }
      } else if (!prep.characters.length && !prep.props.length && !prep.scenes.length) {
        issues.push("未在本章改写稿中匹配到关联的角色、道具或场景定妆");
      }
    }
    return {
      blocked: issues.length > 0,
      issues,
      missingItems,
      staleLook,
      characterFallbacks: Array.isArray(prep?.characterFallbacks) ? prep.characterFallbacks : [],
      sceneFallbacks: Array.isArray(prep?.sceneFallbacks) ? prep.sceneFallbacks : [],
    };
  }

  function blockingItemKey(item) {
    return [item?.kind || "", item?.id || "", item?.lookId || "", item?.reason || ""].join(":");
  }

  function blockingItemDisplayName(item) {
    const parts = [item?.name, item?.lookLabel, item?.age].map((s) => String(s || "").trim()).filter(Boolean);
    return parts.join(" · ") || String(item?.label || "未命名资产");
  }

  function blockingAssetTargetKey(item) {
    if (item?.kind === "character" && item?.lookId) return `character:${item.id}:${item.lookId}`;
    return `${item?.kind || ""}:${item?.id || ""}`;
  }

  function scrollToReadinessWarn() {
    const warn = root.querySelector(".csb-readiness-warn");
    if (!warn || typeof warn.scrollIntoView !== "function") return;
    const reduced = typeof window !== "undefined"
      && typeof window.matchMedia === "function"
      && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    warn.scrollIntoView({ block: "nearest", behavior: reduced ? "auto" : "smooth" });
  }

  function stopAssetGenPoll() {
    if (st.assetGenPollTimer) {
      clearInterval(st.assetGenPollTimer);
      st.assetGenPollTimer = null;
    }
  }

  function repaintIfSafe() {
    if (disposed) return;
    const activeTag = typeof document !== "undefined" ? document.activeElement?.tagName : "";
    if (!(activeTag === "TEXTAREA" && root.contains(document.activeElement))) {
      paint();
    }
  }

  async function refreshKitAndPrepared(nextKit = null) {
    const kitId = st.kit?.id || manifest?.assetKitId || "";
    if (nextKit) {
      st.kit = nextKit;
    } else if (kitId) {
      const kRes = await api("GET", `/api/asset-kits/${encodeURIComponent(kitId)}`).catch(() => null);
      if (disposed) return;
      if (kRes?.kit) st.kit = kRes.kit;
    }
    if (st.kit) onKitUpdated?.(st.kit);
    if (st.kit && (chapterData?.adaptationText || "").trim()) {
      st.prepared = await prepareComicAssets(chapterData, st.kit).catch(() => null);
    } else {
      st.prepared = null;
    }
    repaintIfSafe();
  }

  let assetPollInFlight = false;
  async function pollAssetGenOnce() {
    if (disposed || assetPollInFlight || st.activeAssetGenKeys.size === 0) {
      if (st.activeAssetGenKeys.size === 0) stopAssetGenPoll();
      return;
    }
    const kitId = st.kit?.id || manifest?.assetKitId || "";
    if (!kitId) {
      st.activeAssetGenKeys.clear();
      stopAssetGenPoll();
      return;
    }
    assetPollInFlight = true;
    try {
      const res = await api("GET", `/api/asset-kits/${encodeURIComponent(kitId)}/batch-generate/status`);
      if (disposed) return;
      const job = res?.job || null;
      const pendingKeys = job?.pendingKeys || {};
      const failedKeys = job?.failedKeys || {};
      const allPending = Object.keys(pendingKeys).filter((k) => pendingKeys[k]);
      const allFailed = Object.keys(failedKeys);
      const finishedOk = [];
      let shouldRefresh = false;

      for (const [targetKey, meta] of [...st.activeAssetGenKeys.entries()]) {
        const stillPending = job?.status === "running" && (
          Boolean(pendingKeys[targetKey]) ||
          (meta.matchPrefix && allPending.some((k) => k.startsWith(meta.matchPrefix)))
        );
        if (stillPending) continue;
        st.activeAssetGenKeys.delete(targetKey);
        shouldRefresh = true;
        const matchedFailKey = failedKeys[targetKey]
          ? targetKey
          : (meta.matchPrefix ? allFailed.find((k) => k.startsWith(meta.matchPrefix)) : "");
        if (matchedFailKey) {
          toast(`单张补图失败（${meta.displayName}）：${failedKeys[matchedFailKey]}`, { type: "error" });
        } else if (job?.status === "stopped") {
          toast(`已停止补图：${meta.displayName}`, { type: "warn" });
        } else if (job?.status === "error" && job?.lastError) {
          toast(`单张补图失败（${meta.displayName}）：${job.lastError}`, { type: "error" });
        } else {
          finishedOk.push(meta.displayName);
        }
      }

      if (st.activeAssetGenKeys.size === 0) stopAssetGenPoll();
      if (shouldRefresh) {
        await refreshKitAndPrepared();
        if (finishedOk.length > 0 && !disposed) {
          toast(`✓ 已完成「${finishedOk.join("、")}」定妆补图`);
        }
      }
    } catch {
      // keep polling on transient local hiccup unless disposed
    } finally {
      assetPollInFlight = false;
    }
  }

  function ensureAssetGenPoll() {
    if (disposed || st.activeAssetGenKeys.size === 0) {
      stopAssetGenPoll();
      return;
    }
    if (!st.assetGenPollTimer) {
      st.assetGenPollTimer = setInterval(() => { void pollAssetGenOnce(); }, 2000);
    }
  }

  function locateBlockingItem(item) {
    onGoTab?.("assets", {
      chapterKey: chapterData?.key || "",
      kind: item?.kind || "",
      id: item?.id || "",
      lookId: item?.lookId || "",
      name: item?.name || "",
    });
  }

  async function generateBlockingItem(item) {
    const kitId = st.kit?.id || manifest?.assetKitId || "";
    if (!kitId || !item?.id || !item?.kind) {
      toast("未找到关联资产库，请前往 ③ 资产定妆补齐", { type: "warn" });
      return;
    }
    const targetKey = blockingAssetTargetKey(item);
    const itemKey = blockingItemKey(item);
    if (st.activeAssetGenKeys.has(targetKey) || st.fixingAssets.has(itemKey)) return;
    const displayName = blockingItemDisplayName(item);
    const styleId = manifest?.defaultStyleId || st.kit?.defaultStyleId || "";
    const modelRef = st.imgModelRef || "";
    if (preflightGeneratePermissions({
      model: modelRef,
      modelRef,
      styles: st.catalog.styles,
      styleIds: styleId ? [styleId] : [],
      imageCount: 1,
      actionLabel: `解锁并补图「${displayName}」`,
      onUnlocked: () => { void generateBlockingItem(item); },
    })) {
      return;
    }
    const targetPayload = {
      kind: item.kind,
      itemId: item.id,
      ...(item.kind === "character" && item.lookId ? { lookId: item.lookId } : {}),
    };
    const matchPrefix = item.kind === "character" && !item.lookId ? `character:${item.id}:` : "";
    st.fixingAssets.add(itemKey);
    repaintIfSafe();
    try {
      const res = await api("POST", `/api/asset-kits/${encodeURIComponent(kitId)}/batch-generate/start`, {
        items: [targetPayload],
        styleId,
        projectStyleId: manifest?.defaultStyleId || "",
        modelRef,
        resolution: st.resolution || "1k",
        concurrency: 1,
        skipExisting: item.reason === "unreadable" ? false : true,
        includeExtraLooks: Boolean(item.lookId),
      });
      if (disposed) return;
      if (res?.kit) st.kit = res.kit;
      st.activeAssetGenKeys.set(targetKey, { itemKey, displayName, matchPrefix });
      ensureAssetGenPoll();
      toast(`⏳ 已提交「${displayName}」单张补图，完成后将自动刷新`);
    } catch (e) {
      if (!disposed) {
        const msg = String(e?.message || "");
        if (msg.includes("已在生图队列中")) {
          st.activeAssetGenKeys.set(targetKey, { itemKey, displayName, matchPrefix });
          ensureAssetGenPoll();
          toast(`「${displayName}」已在补图队列中，完成后将自动刷新`);
        } else {
          const handled = maybeHandleGenerationPermissionError(e, {
            styles: st.catalog.styles,
            layouts: st.catalog.layouts,
            resolution: st.resolution,
            actionLabel: `解锁并补图「${displayName}」`,
            onRetry: () => { void generateBlockingItem(item); },
          });
          if (!handled) toast(msg || `提交「${displayName}」补图失败`, { type: "error" });
        }
      }
    } finally {
      st.fixingAssets.delete(itemKey);
      repaintIfSafe();
    }
  }

  async function keepCurrentBlockingImage(item) {
    const kitId = st.kit?.id || manifest?.assetKitId || "";
    if (!kitId || !item?.id || !item?.canClearNeedsUpdate || !item?.hasImage) return;
    const itemKey = blockingItemKey(item);
    if (st.fixingAssets.has(itemKey)) return;
    const displayName = blockingItemDisplayName(item);
    const ok = await confirmModal({
      title: "保留当前定妆图",
      message: `确认保留「${displayName}」当前的定妆图并取消「待更新」标记吗？保留后不会覆盖现有图片。`,
      confirmText: "保留当前图",
    });
    if (!ok || disposed) return;
    st.fixingAssets.add(itemKey);
    repaintIfSafe();
    try {
      const freshRes = await api("GET", `/api/asset-kits/${encodeURIComponent(kitId)}`);
      if (disposed) return;
      const freshKit = freshRes?.kit;
      if (!freshKit) throw new Error("无法读取最新资产库");
      let payload = null;
      if (item.kind === "character") {
        const ch = (freshKit.characters || []).find((c) => c.id === item.id);
        if (!ch) throw new Error("未在资产库中找到该角色");
        const copy = JSON.parse(JSON.stringify(ch));
        if (item.lookId) {
          const lk = (copy.looks || []).find((l) => l.id === item.lookId);
          if (!lk) throw new Error("未找到对应造型，请刷新后重试");
          lk.needsUpdate = false;
        } else {
          copy.needsUpdate = false;
        }
        payload = { kind: "character", character: copy };
      } else if (item.kind === "prop") {
        const pr = (freshKit.props || []).find((p) => p.id === item.id);
        if (!pr) throw new Error("未在资产库中找到该道具");
        const copy = JSON.parse(JSON.stringify(pr));
        copy.needsUpdate = false;
        payload = { kind: "prop", prop: copy };
      } else {
        throw new Error("当前资产类型不支持该操作");
      }
      const saved = await api("POST", `/api/asset-kits/${encodeURIComponent(kitId)}/items`, payload);
      if (disposed) return;
      await refreshKitAndPrepared(saved?.kit || null);
      toast(`✓ 已保留「${displayName}」当前定妆图`);
    } catch (e) {
      if (!disposed) toast(e?.message || `保留「${displayName}」当前图失败`, { type: "error" });
    } finally {
      st.fixingAssets.delete(itemKey);
      repaintIfSafe();
    }
  }

  async function unlinkBlockingItem(item) {
    if (!item?.canUnlink || !item?.unlinkKind) return;
    const kitId = st.kit?.id || manifest?.assetKitId || "";
    const itemKey = blockingItemKey(item);
    if (st.fixingAssets.has(itemKey)) return;
    const displayName = blockingItemDisplayName(item);
    const msg = item.unlinkKind === "reader_binding"
      ? `确定清除「${displayName}」在本章阅读中的手动指定造型吗？清除后将恢复自动匹配，不会删除资产库中的图片或造型。`
      : item.unlinkKind === "both"
        ? `确定移除「${displayName}」在本章的关联与手动指定吗？其他章节和原图将完整保留。`
        : `确定将「${displayName}」从本章关联章节中移除吗？其他章节和原图将完整保留。`;
    const ok = await confirmModal({
      title: "移除本章造型关联",
      message: msg,
      confirmText: "确认移除",
    });
    if (!ok || disposed) return;
    st.fixingAssets.add(itemKey);
    repaintIfSafe();
    try {
      let nextKit = null;
      if (item.unlinkKind === "chapter_link" || item.unlinkKind === "both") {
        if (!kitId) throw new Error("未找到关联资产库");
        const freshRes = await api("GET", `/api/asset-kits/${encodeURIComponent(kitId)}`);
        if (disposed) return;
        const freshKit = freshRes?.kit;
        const ch = (freshKit?.characters || []).find((c) => c.id === item.id);
        if (!ch) throw new Error("未在资产库中找到该角色");
        const copy = JSON.parse(JSON.stringify(ch));
        const lk = (copy.looks || []).find((l) => l.id === item.lookId);
        if (!lk) throw new Error("未找到对应造型，请刷新后重试");
        const dropKeys = new Set(
          (Array.isArray(item.unlinkChapterKeys) && item.unlinkChapterKeys.length
            ? item.unlinkChapterKeys
            : [chapterData?.key, ...(chapterData?.sourceChapters || [])]
          ).filter(Boolean)
        );
        lk.chapterKeys = (lk.chapterKeys || []).filter((k) => !dropKeys.has(k));
        lk.preferredChapters = (lk.preferredChapters || []).filter((k) => !dropKeys.has(k));
        const saved = await api("POST", `/api/asset-kits/${encodeURIComponent(kitId)}/items`, {
          kind: "character",
          character: copy,
        });
        if (disposed) return;
        nextKit = saved?.kit || null;
      }
      if (item.unlinkKind === "reader_binding" || item.unlinkKind === "both") {
        const bindings = Array.isArray(item.unlinkBindings) ? item.unlinkBindings : [];
        if (!projectDir) throw new Error("缺少项目目录，无法更新本章造型关联");
        for (const b of bindings) {
          const res = await api("PUT", "/api/novel-studio/chapter/reader-look", {
            dir: projectDir,
            chapter: b.chapter || "",
            adaptation: b.adaptation || "",
            path: b.path || "",
            kitId: b.kitId || kitId,
            characterId: b.characterId || item.id,
            scene: b.scene || "",
            anchor: b.anchor || "",
            text: b.text || "",
            line: Number(b.line || 1),
            lookId: "",
          });
          if (disposed) return;
          if (res?.edit) {
            if (!Array.isArray(chapterData.readerLooks)) chapterData.readerLooks = [];
            chapterData.readerLooks.push(res.edit);
          }
        }
      }
      await refreshKitAndPrepared(nextKit);
      toast(`✓ 已移除「${displayName}」的本章关联`);
    } catch (e) {
      if (!disposed) toast(e?.message || `移除「${displayName}」关联失败`, { type: "error" });
    } finally {
      st.fixingAssets.delete(itemKey);
      repaintIfSafe();
    }
  }

  async function startNewStoryboardBatch(gateMode = "plan_first") {
    if (st.startingBatch || isBatchActive()) return;
    if (!(chapterData?.adaptationText || "").trim()) {
      toast("请先完成本章剧本改写", { type: "warn" });
      onGoTab?.("rewrite");
      return;
    }
    const readiness = getReadinessStatus();
    if (readiness.blocked) {
      scrollToReadinessWarn();
      toast(`请先处理阻断定妆：${readiness.issues[0]}（可在上方「本章出场资产」一键定位或补图）`, { type: "warn" });
      return;
    }
    const payload = buildComicBatchStartPayload({
      manifest,
      chapterData,
      recipe,
      kit: st.kit,
      preparedAssets: st.prepared,
      formatStrategy: st.formatStrategy,
      customLayoutStrategy: st.customLayoutStrategy,
      lockedLayout: st.lockedLayout,
      pageCountMode: st.pageCountMode,
      pageCount: st.pageCount,
      ratio: st.ratio,
      resolution: st.resolution,
      imgModelRef: st.imgModelRef,
      textModelRef: st.textModelRef,
      gateMode,
    });

    if (gateMode === "auto" && preflightGeneratePermissions({
      modelRef: payload.visualConfig.modelRef,
      items: [{ style: payload.visualConfig.style1, layout: payload.visualConfig.layout }],
      styles: st.catalog.styles,
      layouts: st.catalog.layouts,
      actionLabel: "解锁并开始分镜生图",
      onUnlocked: () => { void startNewStoryboardBatch(gateMode); },
    })) {
      return;
    }

    st.startingBatch = true;
    paint();
    try {
      const res = await api("POST", "/api/canvas/batch/start", payload);
      if (disposed) return;
      if (res?.batch?.id) {
        st.dirtySlides = false;
        const full = await api("GET", `/api/canvas/batch/${encodeURIComponent(res.batch.id)}`).catch(() => res);
        if (disposed) return;
        adoptBatchDetail(full, { preserveDirty: false });
        await syncChapterMetaToServer({
          batchId: res.batch.id,
          topicId: res.batch.items?.[0]?.id || "",
          status: "planned",
          doneImages: 0,
        });
        toast(gateMode === "auto" ? "⚡ 已启动本章分镜拆解与自动生图" : "✨ 正在拆解本章漫画分镜…");
        ensurePollingState();
      }
    } catch (e) {
      if (!disposed) {
        const handled = maybeHandleGenerationPermissionError(e, {
          styles: st.catalog.styles,
          layouts: st.catalog.layouts,
          resolution: st.resolution,
          actionLabel: "解锁并继续",
          onRetry: () => { void startNewStoryboardBatch(gateMode); },
        });
        if (!handled) toast(e?.message || "拆解分镜失败", { type: "error" });
      }
    } finally {
      st.startingBatch = false;
      if (!disposed) paint();
    }
  }

  async function confirmAndReplanAll() {
    if (isBatchActive() || st.startingBatch) return;
    const readiness = getReadinessStatus();
    if (readiness.blocked) {
      scrollToReadinessWarn();
      toast(`请先处理阻断定妆：${readiness.issues[0]}（可在上方「本章出场资产」一键定位或补图）`, { type: "warn" });
      return;
    }
    const prog = countSlideProgress();
    const ok = await confirmModal({
      title: "重新拆解本章分镜",
      message: prog.done > 0
        ? (st.pageCountMode === "auto"
          ? `当前已有 ${prog.done} 镜完成出图。重新拆解将按最新改写稿自动决定页数与所选版式策略生成全新分镜列表（原已保存至作品库的图片不会丢失）。确定继续吗？`
          : `当前已有 ${prog.done} 镜完成出图。重新拆解将按最新改写稿、${st.pageCount} 页篇幅与所选版式策略生成全新分镜列表（原已保存至作品库的图片不会丢失）。确定继续吗？`)
        : (st.pageCountMode === "auto"
          ? `将按最新改写稿自动决定页数与所选版式策略（${st.ratio}）重新拆解本章分镜。确定继续吗？`
          : `将按当前参数（${st.pageCount} 页 · ${st.ratio}）重新拆解本章分镜。确定继续吗？`),
      confirmText: "确认重新拆解",
    });
    if (!ok || disposed) return;
    await startNewStoryboardBatch("plan_first");
  }

  async function syncDirectorConfigToExistingBatch() {
    if (!st.batchId || !st.detail?.batch) return;
    const novelBible = buildComicNovelBible({
      manifest,
      chapterData,
      recipe,
      kit: st.kit,
      preparedAssets: st.prepared,
    });
    const prevVC = st.detail.batch.visualConfig || {};
    const safeLockedLayout = !st.lockedLayout || st.lockedLayout.toUpperCase() === "SC-001" ? "SB-006" : st.lockedLayout;
    const visualConfig = {
      ...prevVC,
      ...DIRECTOR_TEXT_OPTIONS,
      mode: "graphic-text",
      style1: novelBible.style || prevVC.style1 || "",
      layout: st.formatStrategy === "single_layout" ? safeLockedLayout : (prevVC.layout || ""),
      ratio: st.ratio,
      resolution: st.resolution.toLowerCase(),
      modelRef: st.imgModelRef,
    };
    const copyConfig = {
      ...(st.detail.batch.copyConfig || {}),
      platform: "xiaohongshu",
      tone: "悬念沉浸",
      modelRef: st.textModelRef,
    };
    await api("PATCH", `/api/canvas/batch/${encodeURIComponent(st.batchId)}/items`, {
      formatStrategy: st.formatStrategy,
      ...(st.formatStrategy === "custom" && st.customLayoutStrategy
        ? { customLayoutStrategy: normalizeCustomLayoutStrategy(st.customLayoutStrategy) }
        : {}),
      novelBible,
      visualConfig,
      copyConfig,
      ...(st.dirtySlides && st.workingItem
        ? { items: mergeWorkingItemIntoBatchItems(st.detail?.batch?.items, st.workingItem) }
        : {}),
    });
    st.dirtySlides = false;
  }

  async function resumeRemainingSlides() {
    if (!st.batchId || isBatchActive()) return;
    const readiness = getReadinessStatus();
    if (readiness.blocked) {
      scrollToReadinessWarn();
      toast(`请先处理阻断定妆：${readiness.issues[0]}（可在上方「本章出场资产」一键定位或补图）`, { type: "warn" });
      return;
    }
    const slides = getSlides();
    if (preflightGeneratePermissions({
      modelRef: st.imgModelRef,
      items: slides.map((sl) => ({
        style: st.detail?.batch?.visualConfig?.style1 || manifest?.defaultStyleId || "",
        layout: sl.layout || "SB-006",
      })),
      styles: st.catalog.styles,
      layouts: st.catalog.layouts,
      actionLabel: "解锁并批量生成",
      onUnlocked: () => { void resumeRemainingSlides(); },
    })) {
      return;
    }
    try {
      await syncDirectorConfigToExistingBatch();
      const bStatus = st.detail?.batch?.status || "";
      let res;
      if (bStatus === "completed" && st.topicId) {
        res = await api("POST", `/api/canvas/batch/${encodeURIComponent(st.batchId)}/items/${encodeURIComponent(st.topicId)}/run`, {
          redraw: false,
        });
      } else {
        res = await api("POST", `/api/canvas/batch/${encodeURIComponent(st.batchId)}/resume`, {});
      }
      if (disposed) return;
      if (res?.batch) adoptBatchDetail({ ...st.detail, ...res, running: true });
      toast("🚀 已开始批量生成剩余漫画分镜");
      ensurePollingState();
      paint();
    } catch (e) {
      if (!disposed) {
        const handled = maybeHandleGenerationPermissionError(e, {
          styles: st.catalog.styles,
          layouts: st.catalog.layouts,
          resolution: st.resolution,
          actionLabel: "解锁并批量生成",
          onRetry: () => { void resumeRemainingSlides(); },
        });
        if (!handled) toast(e?.message || "启动批量生图失败", { type: "error" });
      }
    }
  }

  async function pauseRunningBatch() {
    if (!st.batchId) return;
    try {
      const res = await api("POST", `/api/canvas/batch/${encodeURIComponent(st.batchId)}/pause`, {});
      if (disposed) return;
      if (res?.batch) adoptBatchDetail({ ...st.detail, ...res, running: false });
      stopPoll();
      toast("⏸ 已暂停批量出图");
      paint();
    } catch (e) {
      if (!disposed) toast(e?.message || "暂停失败", { type: "error" });
    }
  }

  async function generateOneSlide(slideIdx) {
    if (!st.batchId || !st.topicId || st.generatingSlides.has(slideIdx)) return;
    const readiness = getReadinessStatus();
    if (readiness.blocked) {
      scrollToReadinessWarn();
      toast(`请先处理阻断定妆：${readiness.issues[0]}（可在上方「本章出场资产」一键定位或补图）`, { type: "warn" });
      return;
    }
    const sl = getSlides()[slideIdx];
    if (!sl || !(sl.theme || "").trim()) {
      toast(`请先填写 P${slideIdx + 1} 的画面描述`, { type: "warn" });
      return;
    }
    if (preflightGeneratePermissions({
      modelRef: st.imgModelRef,
      items: [{
        style: st.detail?.batch?.visualConfig?.style1 || manifest?.defaultStyleId || "",
        layout: sl.layout || "SB-006",
      }],
      styles: st.catalog.styles,
      layouts: st.catalog.layouts,
      actionLabel: `解锁并生成 P${slideIdx + 1}`,
      onUnlocked: () => { void generateOneSlide(slideIdx); },
    })) {
      return;
    }

    st.generatingSlides.add(slideIdx);
    paint();
    try {
      await syncDirectorConfigToExistingBatch();
      ensurePollingState();
      const res = await api(
        "POST",
        `/api/canvas/batch/${encodeURIComponent(st.batchId)}/items/${encodeURIComponent(st.topicId)}/slides/${slideIdx}/generate`,
        {}
      );
      if (disposed) return;
      if (res?.batch) {
        const nextRuns = { ...getRuns(), ...(res.run?.id ? { [res.run.id]: res.run } : {}) };
        const nextImages = { ...getImagesMap(), ...(res.image?.id ? { [res.image.id]: res.image } : {}) };
        adoptBatchDetail({
          ...st.detail,
          batch: res.batch,
          stats: res.stats || st.detail?.stats,
          runs: nextRuns,
          images: nextImages,
        }, { preserveDirty: true });
      }
      const prog = countSlideProgress();
      await syncChapterMetaToServer({ doneImages: prog.done });
      inkFeedback(`P${slideIdx + 1} 已生成`, { tone: "seal" });
    } catch (e) {
      if (!disposed) {
        const handled = maybeHandleGenerationPermissionError(e, {
          styles: st.catalog.styles,
          layouts: st.catalog.layouts,
          resolution: st.resolution,
          actionLabel: `解锁并生成 P${slideIdx + 1}`,
          onRetry: () => { void generateOneSlide(slideIdx); },
        });
        if (!handled) toast(e?.message || `生成 P${slideIdx + 1} 失败`, { type: "error" });
      }
    } finally {
      st.generatingSlides.delete(slideIdx);
      if (!disposed) {
        ensurePollingState();
        paint();
      }
    }
  }

  function openRegionEditForSlide(slideIdx, im) {
    const refPath = im?.path || im?.thumb || "";
    if (!refPath) {
      toast("未找到该分镜的本地原图路径", { type: "warn" });
      return;
    }
    void openImageRegionEditorModal({
      imageUrl: localImg(refPath, 1440, imgCacheKey(im)),
      refPath,
      ratio: st.ratio || "3:4",
      parentRunId: im?.runId || st.workingItem?.runId || "",
      defaultModelRef: st.imgModelRef,
      defaultResolution: st.resolution,
      title: `${chapterData.adaptationTitle || chapterData.title || "本章"} · P${slideIdx + 1}`,
      onCompleted: async (result) => {
        if (disposed || !result?.imageId || !st.workingItem) return;
        const targetSlide = getSlides()[slideIdx];
        if (!targetSlide) return;
        targetSlide.imageId = result.imageId;
        if (result.runId) targetSlide.imageRunId = result.runId;
        if (result.image) {
          if (!st.detail.images) st.detail.images = {};
          st.detail.images[result.imageId] = result.image;
        }
        st.dirtySlides = true;
        await saveSlideEdits({ silent: true });
        await pollBatchOnce();
        if (!disposed) paint();
      },
    });
  }

  function openImageModelModal() {
    let q = "";
    const groups = collectImageModelOptions(modRes);
    const searchIn = el("input", {
      type: "search",
      class: "input",
      placeholder: "搜索生图模型名称…",
      "aria-label": "搜索生图模型",
    });
    const listEl = el("div", { class: "cs-picker-list" });
    const renderList = () => {
      clear(listEl);
      const kw = q.trim().toLowerCase();
      let count = 0;
      for (const g of groups) {
        const matched = g.items.filter((it) => !kw || `${it.label} ${it.ref} ${it.sub}`.toLowerCase().includes(kw));
        if (!matched.length) continue;
        listEl.appendChild(el("div", { class: "muted", style: { fontSize: "11.5px", fontWeight: "600", padding: "4px 4px 2px" } }, g.title));
        for (const it of matched) {
          count++;
          const isCur = it.ref === st.imgModelRef;
          listEl.appendChild(el("button", {
            type: "button",
            class: "cs-picker-item" + (isCur ? " is-active" : ""),
            onClick: () => {
              st.imgModelRef = it.ref;
              writeModelPref("canvas", "image", it.ref);
              closeModal();
              paint();
              void refreshQuote();
            },
          },
            el("div", { class: "col", style: { gap: "2px", minWidth: "0", flex: "1" } },
              el("strong", { style: { fontSize: "13px" } }, it.label),
              el("span", { class: "muted", style: { fontSize: "11.5px" } }, it.sub)
            ),
            isCur ? el("span", { class: "badge badge-accent" }, "当前选择") : null
          ));
        }
      }
      if (!count) {
        listEl.appendChild(el("div", { class: "muted", style: { padding: "18px", textAlign: "center", fontSize: "12.5px" } }, "没有匹配的生图模型"));
      }
    };
    searchIn.addEventListener("input", () => {
      q = searchIn.value;
      renderList();
    });
    searchIn.addEventListener("keydown", (e) => {
      if (e.isComposing || e.keyCode === 229) return;
      if (e.key === "Escape") e.stopPropagation();
    });
    renderList();
    showModal("🎨 选择分镜生图模型", el("div", { class: "col", style: { gap: "10px", minWidth: "380px" } },
      searchIn,
      listEl
    ), [
      el("button", { type: "button", class: "btn btn-sm", onClick: closeModal }, "关闭"),
    ]);
    setTimeout(() => searchIn.focus({ preventScroll: true }), 30);
  }

  function openSingleLayoutPicker(currentCode, onPicked) {
    const nonLogo = (st.catalog.layouts || []).filter((l) => !isLogoLayout(l) && String(resourceId(l) || "").toUpperCase() !== "SC-001");
    openResourceDialog({
      title: "漫画分镜图型",
      items: nonLogo,
      selected: currentCode || "SB-006",
      allowEmpty: false,
      kind: "layout",
      onPick: (pickedId) => {
        if (!pickedId) return;
        onPicked(pickedId);
      },
    });
  }

  function openBatchPatchPromptsModal() {
    if (!st.batchId || !st.topicId || isBatchActive()) return;
    const slides = getSlides();
    if (!slides.length) return;
    const instrTa = el("textarea", {
      class: "csb-textarea",
      rows: "3",
      placeholder: "例如：统一改为雨夜冷调电影逆光；或把所有对白气泡精简到 14 字以内",
    });
    let busy = false;
    const okBtn = el("button", { type: "button", class: "btn btn-sm btn-primary" }, "✨ AI 批量微调");
    const cancelBtn = el("button", { type: "button", class: "btn btn-sm", onClick: () => { if (!busy) closeModal(); } }, "取消");
    okBtn.addEventListener("click", async () => {
      if (busy) return;
      const instruction = instrTa.value.trim();
      if (!instruction) {
        toast("请输入微调要求", { type: "warn" });
        return;
      }
      busy = true;
      okBtn.disabled = cancelBtn.disabled = true;
      okBtn.textContent = "⏳ 正在微调…";
      try {
        if (st.dirtySlides) await saveSlideEdits({ silent: true });
        const slideIndices = slides.map((_, idx) => idx);
        const res = await api(
          "POST",
          `/api/canvas/batch/${encodeURIComponent(st.batchId)}/items/${encodeURIComponent(st.topicId)}/slides/batch-patch`,
          {
            slideIndices,
            instruction,
            target: "auto",
            skipLocked: true,
          }
        );
        if (disposed) return;
        if (res?.batch) adoptBatchDetail({ ...st.detail, ...res }, { preserveDirty: false });
        closeModal();
        inkFeedback("已完成分镜词微调", { tone: "seal" });
        paint();
      } catch (e) {
        busy = false;
        okBtn.disabled = cancelBtn.disabled = false;
        okBtn.textContent = "✨ AI 批量微调";
        toast(e?.message || "批量微调失败", { type: "error" });
      }
    });
    showModal("✨ AI 批量微调本章分镜词", el("div", { class: "col", style: { gap: "10px", minWidth: "420px" } },
      el("span", { class: "muted", style: { fontSize: "12.5px" } }, `将对本章 ${slides.length} 镜的画面描述与台词进行统一微调，已生成的图片绑定保持不变。`),
      instrTa
    ), [cancelBtn, okBtn]);
    setTimeout(() => instrTa.focus({ preventScroll: true }), 30);
  }

  async function insertSlideAfter(afterIndex) {
    if (!st.batchId || !st.topicId || isBatchActive()) return;
    if (getSlides().length >= 20) {
      toast("单章最多支持 20 镜", { type: "warn" });
      return;
    }
    let mode = "ai";
    let busy = false;
    const instrTa = el("textarea", {
      class: "csb-textarea",
      rows: "3",
      placeholder: "选填：补充新插入镜头要表现的过渡动作或特写细节",
    });
    const modeWrap = el("div", { class: "csb-param-group" });
    const renderModes = () => {
      clear(modeWrap);
      for (const [id, lbl] of [["ai", "✨ AI 按上下文补镜"], ["blank", "📝 空白镜手写"]]) {
        modeWrap.appendChild(el("button", {
          type: "button",
          class: "csb-pill-btn" + (mode === id ? " is-active" : ""),
          onClick: () => { mode = id; renderModes(); },
        }, lbl));
      }
    };
    renderModes();
    const okBtn = el("button", { type: "button", class: "btn btn-sm btn-primary" }, "＋ 确认插入");
    const cancelBtn = el("button", { type: "button", class: "btn btn-sm", onClick: () => { if (!busy) closeModal(); } }, "取消");
    okBtn.addEventListener("click", async () => {
      if (busy) return;
      busy = true;
      okBtn.disabled = cancelBtn.disabled = true;
      okBtn.textContent = "⏳ 正在插入…";
      try {
        if (st.dirtySlides) await saveSlideEdits({ silent: true });
        const res = await api(
          "POST",
          `/api/canvas/batch/${encodeURIComponent(st.batchId)}/items/${encodeURIComponent(st.topicId)}/slides/insert`,
          {
            afterIndex,
            mode,
            instruction: instrTa.value.trim(),
          }
        );
        if (disposed) return;
        if (res?.batch) adoptBatchDetail({ ...st.detail, ...res }, { preserveDirty: false });
        closeModal();
        inkFeedback("已插入 1 镜");
        paint();
      } catch (e) {
        busy = false;
        okBtn.disabled = cancelBtn.disabled = false;
        okBtn.textContent = "＋ 确认插入";
        toast(e?.message || "插入分镜失败", { type: "error" });
      }
    });
    showModal(`＋ 在 P${afterIndex + 1} 后插入一镜`, el("div", { class: "col", style: { gap: "10px", minWidth: "400px" } },
      modeWrap,
      instrTa
    ), [cancelBtn, okBtn]);
  }

  async function splitSlideAt(slideIdx) {
    if (!st.batchId || !st.topicId || isBatchActive()) return;
    if (getSlides().length >= 20) {
      toast("单章最多支持 20 镜", { type: "warn" });
      return;
    }
    const instrIn = el("input", {
      type: "text",
      class: "input",
      placeholder: "选填：例如「前半镜远景推进，后半镜眼神特写」",
    });
    let busy = false;
    const okBtn = el("button", { type: "button", class: "btn btn-sm btn-primary" }, "✂ 拆为两镜");
    const cancelBtn = el("button", { type: "button", class: "btn btn-sm", onClick: () => { if (!busy) closeModal(); } }, "取消");
    okBtn.addEventListener("click", async () => {
      if (busy) return;
      busy = true;
      okBtn.disabled = cancelBtn.disabled = true;
      okBtn.textContent = "⏳ 正在拆分…";
      try {
        if (st.dirtySlides) await saveSlideEdits({ silent: true });
        const res = await api(
          "POST",
          `/api/canvas/batch/${encodeURIComponent(st.batchId)}/items/${encodeURIComponent(st.topicId)}/slides/${slideIdx}/split`,
          { instruction: instrIn.value.trim() }
        );
        if (disposed) return;
        if (res?.batch) adoptBatchDetail({ ...st.detail, ...res }, { preserveDirty: false });
        closeModal();
        inkFeedback(`已将 P${slideIdx + 1} 拆为两镜`);
        paint();
      } catch (e) {
        busy = false;
        okBtn.disabled = cancelBtn.disabled = false;
        okBtn.textContent = "✂ 拆为两镜";
        toast(e?.message || "拆分分镜失败", { type: "error" });
      }
    });
    showModal(`✂ 将 P${slideIdx + 1} 拆为两镜`, el("div", { class: "col", style: { gap: "10px", minWidth: "400px" } },
      el("span", { class: "muted", style: { fontSize: "12.5px" } }, `AI 将把 P${slideIdx + 1} 拆分为前后连贯的两镜，自动继承出场角色与场景绑定。`),
      instrIn
    ), [cancelBtn, okBtn]);
  }

  async function exportLongstrip() {
    if (!st.batchId) return;
    try {
      const res = await api("POST", `/api/canvas/batch/${encodeURIComponent(st.batchId)}/export-longstrip`, {
        topicId: st.topicId || "",
        reveal: true,
      });
      toast(res?.dir ? `✓ 已导出高清条漫长图：${res.dir}` : "✓ 已导出条漫长图");
    } catch (e) {
      toast(e?.message || "导出条漫长图失败", { type: "error" });
    }
  }

  async function exportSlidePack() {
    const chapterTitle = chapterData?.adaptationTitle || chapterData?.title || "本章";
    const dlPayload = buildSlidePackExportPayload({
      slides: getSlides(),
      workingItem: st.workingItem,
      runs: getRuns(),
      imagesMap: getImagesMap(),
      chapterTitle,
      mode: "downloads",
    });
    if (!dlPayload.items.length) {
      toast("当前章节尚无已生成的分镜图片", { type: "warn" });
      return;
    }
    try {
      const res = await api("POST", "/api/images/save-batch", dlPayload);
      toast(res?.dir ? `✓ 已导出本章套图（${res.saved || dlPayload.items.length} 张）：${res.dir}` : `✓ 已导出本章套图（${dlPayload.items.length} 张）`);
    } catch {
      try {
        const zipPayload = { ...dlPayload, mode: "zip" };
        const zipRes = await api("POST", "/api/images/save-batch", zipPayload);
        if (zipRes?.downloadUrl && !zipRes?.revealed && typeof document !== "undefined") {
          const a = el("a", { href: zipRes.downloadUrl, download: zipRes.fileName || "comic_slides.zip" });
          document.body.appendChild(a);
          a.click();
          a.remove();
        }
        toast(zipRes?.path ? `✓ 已打包导出本章套图：${zipRes.path}` : "✓ 已打包导出本章套图");
      } catch (err) {
        toast(err?.message || "导出套图失败", { type: "error" });
      }
    }
  }

  function findLayoutLabel(code) {
    if (!code) return "SB-006";
    const upper = String(code).trim().toUpperCase();
    const hit = (st.catalog.layouts || []).find((l) => String(resourceId(l) || "").toUpperCase() === upper);
    const name = hit ? resourceName(hit) : "";
    return name ? `${upper} · ${name}` : upper;
  }

  function renderCastStrip() {
    const prep = st.prepared;
    const chars = prep?.characters || [];
    const props = prep?.props || [];
    const scenes = prep?.scenes || [];
    const readiness = getReadinessStatus();

    const strip = el("section", { class: "csb-cast-strip" });
    const head = el("div", { class: "csb-cast-head" },
      el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
        el("strong", { style: { fontSize: "13px" } }, "🎭 本章出场资产"),
        el("span", { class: "muted", style: { fontSize: "12px" } },
          `角色 ${chars.length} · 道具 ${props.length} · 场景 ${scenes.length}`
        )
      ),
      el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => onGoTab?.("assets", chapterData.key || ""),
      }, "🎭 调整角色定妆")
    );
    strip.appendChild(head);

    if (chars.length || props.length || scenes.length) {
      const chipsRow = el("div", { class: "csb-cast-items" });
      for (const ch of chars) {
        const looks = Array.isArray(ch?.looks) ? ch.looks : [];
        const activeLook = looks.find((lk) => lk.id === ch?.activeLookId) || looks[0] || null;
        const refPath = activeLook?.refSpecs?.[0]?.path || activeLook?.refSpecs?.[0]?.localPath || ch?.refSpecs?.[0]?.path || ch?.refSpecs?.[0]?.localPath || "";
        const isTextRefEphemeral = !refPath && isEphemeralAssetScope(ch?.scope);
        const avatar = refPath
          ? el("img", { class: "csb-cast-avatar", src: localImg(refPath, 120), alt: ch.name || "" })
          : el("span", { class: "csb-cast-avatar" }, String(ch.name || "角").slice(0, 1));
        const chip = el("div", { class: "csb-cast-chip", title: `${ch.name}｜${activeLook?.appearance || ch.appearance || ""}` });
        appendSafe(chip,
          avatar,
          el("strong", { style: { overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" } }, ch.name || "未命名角色"),
          isTextRefEphemeral
            ? el("span", {
                class: "csb-cast-look is-text-ref",
                title: "龙套无需强制出图，将自动使用文字外貌参考参与分镜与生图",
              }, "龙套·文字参考")
            : (activeLook?.label ? el("span", { class: "csb-cast-look" }, activeLook.label) : null)
        );
        chipsRow.appendChild(chip);
      }
      for (const pr of props) {
        const refPath = pr?.refSpecs?.[0]?.path || pr?.refSpecs?.[0]?.localPath || "";
        const chip = el("div", { class: "csb-cast-chip", title: `${pr.name}｜${pr.description || ""}` });
        appendSafe(chip,
          refPath
            ? el("img", { class: "csb-cast-avatar", src: localImg(refPath, 120), alt: pr.name || "" })
            : el("span", { class: "csb-cast-avatar" }, "🗡"),
          el("span", null, pr.name || "道具")
        );
        chipsRow.appendChild(chip);
      }
      for (const sc of scenes) {
        chipsRow.appendChild(el("div", { class: "csb-cast-chip", title: `${sc.name}｜${sc.description || ""}` },
          el("span", { class: "csb-cast-avatar" }, "🏯"),
          el("span", null, sc.name || "场景")
        ));
      }
      strip.appendChild(chipsRow);
    }

    if (readiness.blocked) {
      const warnTopActions = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } });
      if (readiness.staleLook) {
        warnTopActions.appendChild(el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => onGoTab?.("read"),
        }, "📖 检查阅读造型"));
      }
      warnTopActions.appendChild(el("button", {
        type: "button",
        class: "btn btn-sm" + (readiness.missingItems.length ? "" : " btn-primary"),
        onClick: () => onGoTab?.("assets", chapterData.key || ""),
      }, "🎭 前往 ③ 资产定妆补齐"));

      if (readiness.missingItems.length > 0) {
        const rowsHost = el("div", { class: "col", style: { gap: "6px", width: "100%" } });
        for (const item of readiness.missingItems) {
          const itemKey = blockingItemKey(item);
          const targetKey = blockingAssetTargetKey(item);
          const isGen = st.activeAssetGenKeys.has(targetKey);
          const isBusy = st.fixingAssets.has(itemKey) || isGen;
          const kindLabel = item.kind === "prop" ? "道具" : (item.kind === "scene" ? "场景" : "角色");
          const isErr = item.reason === "missing_image" || item.reason === "unreadable" || item.reason === "stale_look";
          const badgeStyle = {
            padding: "1px 7px",
            borderRadius: "999px",
            fontSize: "11px",
            fontWeight: "600",
            whiteSpace: "nowrap",
            background: isErr ? "rgba(220, 38, 38, 0.12)" : "rgba(217, 119, 6, 0.16)",
            color: isErr ? "#b91c1c" : "#92400e",
            border: isErr ? "1px solid rgba(220, 38, 38, 0.25)" : "1px solid rgba(217, 119, 6, 0.3)",
          };

          const rowMeta = el("div", {
            class: "row",
            style: { gap: "6px", alignItems: "center", flexWrap: "wrap", minWidth: "0", flex: "1 1 220px" },
          });
          appendSafe(rowMeta,
            el("span", {
              style: {
                padding: "1px 6px",
                borderRadius: "5px",
                fontSize: "11px",
                background: "rgba(35, 31, 27, 0.06)",
                color: "#574d42",
                whiteSpace: "nowrap",
              },
            }, kindLabel),
            el("strong", { style: { fontSize: "12.5px", color: "#231f1b" } }, item.name || "未命名资产"),
            item.lookLabel
              ? el("span", { style: { fontSize: "12px", color: "#6b5842" } }, item.age ? `${item.lookLabel} · ${item.age}` : item.lookLabel)
              : (item.age ? el("span", { style: { fontSize: "12px", color: "#6b5842" } }, item.age) : null),
            el("span", { style: badgeStyle }, item.reasonLabel || "待处理")
          );

          const rowBtns = el("div", {
            class: "row",
            style: { gap: "5px", alignItems: "center", flexWrap: "wrap" },
          });
          appendSafe(rowBtns,
            el("button", {
              type: "button",
              class: "btn btn-sm",
              title: "跳转到资产定妆并定位该角色或造型",
              onClick: () => locateBlockingItem(item),
            }, "去定位该造型"),
            item.canGenerate
              ? el("button", {
                  type: "button",
                  class: "btn btn-sm btn-primary",
                  disabled: isBusy,
                  title: isGen ? "正在后台生成定妆图，完成后将自动刷新" : "直接触发该条资产的单张定妆补图",
                  onClick: () => { void generateBlockingItem(item); },
                }, isGen ? "⏳ 补图中…" : "单张补图")
              : null,
            (item.canClearNeedsUpdate && item.hasImage)
              ? el("button", {
                  type: "button",
                  class: "btn btn-sm",
                  disabled: isBusy,
                  title: "保留现有定妆图并取消待更新标记",
                  onClick: () => { void keepCurrentBlockingImage(item); },
                }, "保留当前图")
              : null,
            item.canUnlink
              ? el("button", {
                  type: "button",
                  class: "btn btn-sm",
                  disabled: isBusy,
                  title: item.unlinkKind === "reader_binding"
                    ? "清除本章阅读中的手动指定造型并恢复自动匹配"
                    : "移除该造型与本章的关联（不影响其他章节和原图）",
                  onClick: () => { void unlinkBlockingItem(item); },
                }, "移除关联")
              : (item.unlinkDisabledReason
                ? el("button", {
                    type: "button",
                    class: "btn btn-sm",
                    disabled: true,
                    title: item.unlinkDisabledReason,
                  }, "移除关联")
                : null)
          );

          rowsHost.appendChild(el("div", {
            class: "row",
            style: {
              gap: "8px 12px",
              alignItems: "center",
              justifyContent: "space-between",
              flexWrap: "wrap",
              padding: "7px 10px",
              borderRadius: "8px",
              background: "#fffdf9",
              border: "1px solid rgba(217, 119, 6, 0.25)",
            },
          }, rowMeta, rowBtns));
        }

        const extraIssues = readiness.issues.filter((msg) => !readiness.missingItems.some((m) => m.label === msg));
        const warnBox = el("div", {
          class: "csb-readiness-warn",
          style: { flexDirection: "column", alignItems: "stretch", gap: "8px" },
        });
        appendSafe(warnBox,
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap", width: "100%" } },
            el("strong", null, `⚠ 需先处理以下 ${readiness.missingItems.length} 项资产定妆问题，才可启动分镜生图：`),
            warnTopActions
          ),
          extraIssues.length > 0
            ? el("span", { style: { fontSize: "12px" } }, extraIssues.join("；"))
            : null,
          rowsHost
        );
        strip.appendChild(warnBox);
      } else {
        strip.appendChild(el("div", { class: "csb-readiness-warn" },
          el("div", { class: "col", style: { gap: "3px", flex: "1", minWidth: "220px" } },
            el("strong", null, "⚠ 需先补齐以下资产定妆图，才可启动新分镜生图："),
            el("span", null, readiness.issues.join("；"))
          ),
          warnTopActions
        ));
      }
    } else if (readiness.characterFallbacks.length > 0 || readiness.sceneFallbacks.length > 0) {
      const infoParts = [];
      if (readiness.characterFallbacks.length > 0) {
        const charNames = readiness.characterFallbacks.slice(0, 4).map((c) => c.name).filter(Boolean).join("、");
        const suffix = readiness.characterFallbacks.length > 4 ? ` 等 ${readiness.characterFallbacks.length} 人` : "";
        infoParts.push(`龙套无需强制出图：「${charNames}${suffix}」将自动使用文字外貌参考参与分镜与生图。`);
      }
      if (readiness.sceneFallbacks.length > 0) {
        const sceneNames = readiness.sceneFallbacks.slice(0, 3).map((s) => s.name).filter(Boolean).join("、");
        const suffix = readiness.sceneFallbacks.length > 3 ? ` 等 ${readiness.sceneFallbacks.length} 处` : "";
        infoParts.push(`场景空镜图为可选项：「${sceneNames}${suffix}」将自动拼接环境描述。`);
      }
      strip.appendChild(el("div", { class: "csb-readiness-info" }, infoParts.join(" ")));
    }

    return strip;
  }

  function renderDirectorPanel() {
    const slides = getSlides();
    const prog = countSlideProgress();
    const active = isBatchActive();
    const readiness = getReadinessStatus();

    // 1. Format Strategy 6 cards
    const stratGrid = el("div", { class: "csb-strategy-grid", role: "group", "aria-label": "漫画分镜版式策略" });
    for (const s of NOVEL_FORMAT_STRATEGIES) {
      const isCur = st.formatStrategy === s.id;
      const icon = FORMAT_STRATEGY_ICONS[s.id] || "🎬";
      let subText = s.desc;
      if (s.id === "single_layout") {
        subText = `当前固定：${findLayoutLabel(st.lockedLayout)}（点击可换图型）`;
      } else if (s.id === "custom" && st.customLayoutStrategy) {
        subText = summarizeCustomLayoutStrategy(st.customLayoutStrategy) || s.desc;
      }
      stratGrid.appendChild(el("button", {
        type: "button",
        class: "csb-strategy-btn" + (isCur ? " is-active" : ""),
        disabled: active,
        title: s.desc,
        onClick: () => {
          if (s.id === "single_layout") {
            st.formatStrategy = "single_layout";
            paint();
            openSingleLayoutPicker(st.lockedLayout, (code) => {
              st.lockedLayout = code;
              paint();
            });
            return;
          }
          if (s.id === "custom") {
            openCustomLayoutStrategyModal({
              value: st.customLayoutStrategy,
              basePreset: st.formatStrategy === "custom" ? "hybrid_promo" : st.formatStrategy,
              lockedLayout: st.lockedLayout || "SB-006",
              catalog: st.catalog,
              onApply: (nextVal) => {
                st.formatStrategy = "custom";
                st.customLayoutStrategy = nextVal;
                paint();
              },
            });
            return;
          }
          st.formatStrategy = s.id;
          paint();
        },
      },
        el("div", { class: "csb-strategy-title" },
          el("span", null, `${icon} ${s.short || s.label}`),
          isCur ? el("span", { style: { color: "var(--accent, #ba3e27)", fontSize: "11px" } }, "●") : null
        ),
        el("div", { class: "csb-strategy-sub" }, subText)
      ));
    }

    // 2. Parameters Row: Page count (Auto / Custom), Ratio pills, Resolution pills, Text Model, Image Model, Quote badge
    const pageCountGroup = el("div", { class: "csb-param-group", role: "group", "aria-label": "分镜页数" },
      el("button", {
        type: "button",
        class: "csb-pill-btn" + (st.pageCountMode === "auto" ? " is-active" : ""),
        "aria-pressed": st.pageCountMode === "auto" ? "true" : "false",
        disabled: active,
        title: "默认由剧本结构或 AI 剧情节奏自动决定最合适的分镜页数",
        onClick: () => {
          if (st.pageCountMode === "auto") return;
          st.pageCountMode = "auto";
          paint();
          void refreshQuote();
        },
      }, "✨ 自动"),
      el("button", {
        type: "button",
        class: "csb-pill-btn" + (st.pageCountMode === "custom" ? " is-active" : ""),
        "aria-pressed": st.pageCountMode === "custom" ? "true" : "false",
        disabled: active,
        title: "手动指定分镜页数（1–20 页）",
        onClick: () => {
          if (st.pageCountMode === "custom") return;
          st.pageCountMode = "custom";
          paint();
          void refreshQuote();
        },
      }, "指定")
    );
    if (st.pageCountMode === "auto") {
      const autoHint = hasStructuredEstimate
        ? `约 ${initEstPages} 页`
        : "按剧本自适应";
      pageCountGroup.appendChild(el("span", { class: "csb-auto-page-hint" }, autoHint));
    } else {
      appendSafe(pageCountGroup,
        el("span", { class: "csb-param-sep", "aria-hidden": "true" }),
        el("button", {
          type: "button",
          class: "csb-pill-btn",
          disabled: active || st.pageCount <= 1,
          "aria-label": "减少页数",
          onClick: () => {
            st.pageCount = clampInt(st.pageCount - 1, 1, 20, 8);
            paint();
            void refreshQuote();
          },
        }, "−"),
        el("span", { class: "csb-stepper-val" }, `${st.pageCount} 页`),
        el("button", {
          type: "button",
          class: "csb-pill-btn",
          disabled: active || st.pageCount >= 20,
          "aria-label": "增加页数",
          onClick: () => {
            st.pageCount = clampInt(st.pageCount + 1, 1, 20, 8);
            paint();
            void refreshQuote();
          },
        }, "+")
      );
    }

    const ratioGroup = el("div", { class: "csb-param-group", role: "group", "aria-label": "画幅比例" });
    for (const [val, lbl] of [["3:4", "3:4 竖漫"], ["9:16", "9:16 条漫"], ["16:9", "16:9 横屏"]]) {
      ratioGroup.appendChild(el("button", {
        type: "button",
        class: "csb-pill-btn" + (st.ratio === val ? " is-active" : ""),
        "aria-pressed": st.ratio === val ? "true" : "false",
        disabled: active,
        onClick: () => {
          st.ratio = val;
          paint();
        },
      }, lbl));
    }

    const resGroup = el("div", { class: "csb-param-group", role: "group", "aria-label": "清晰度" });
    for (const [val, lbl] of [["1k", "1K"], ["2k", "2K"]]) {
      resGroup.appendChild(el("button", {
        type: "button",
        class: "csb-pill-btn" + (st.resolution === val ? " is-active" : ""),
        "aria-pressed": st.resolution === val ? "true" : "false",
        disabled: active,
        onClick: () => {
          st.resolution = val;
          paint();
          void refreshQuote();
        },
      }, lbl));
    }

    const textModelHost = el("div", { class: "row", style: { alignItems: "center", gap: "4px" } });
    try {
      const tp = createTextModelPicker(modRes, st.textModelRef, "canvas", (v) => {
        st.textModelRef = v;
        writeModelPref("canvas", "text", v);
      }, { allowEmpty: true });
      if (tp?.el) textModelHost.appendChild(tp.el);
    } catch {}

    const imgModelBtn = el("button", {
      type: "button",
      class: "csb-model-trigger",
      disabled: active,
      title: "选择漫画分镜生图模型",
      onClick: openImageModelModal,
    },
      el("span", { style: { overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" } },
        `🎨 ${resolveImageModelLabel(st.imgModelRef, modRes)}`
      ),
      el("span", { class: "muted", "aria-hidden": "true" }, "▾")
    );

    quoteBadgeEl = el("span", { class: "csb-quote-badge" }, formatQuoteText());

    const paramsRow = el("div", { class: "csb-params-row" });
    appendSafe(paramsRow,
      pageCountGroup,
      ratioGroup,
      resGroup,
      textModelHost,
      imgModelBtn,
      quoteBadgeEl
    );

    // 3. Primary Action Toolbar
    const leftActions = el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } });
    const rightActions = el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } });

    if (slides.length === 0 && !active && !st.startingBatch) {
      const disableReason = readiness.blocked ? `请先补齐定妆：${readiness.issues[0]}` : "";
      appendSafe(leftActions,
        el("button", {
          type: "button",
          class: "btn btn-primary",
          disabled: readiness.blocked,
          title: disableReason || "先由 AI 将改写剧本拆解为 P1..PN 分镜卡片，审改满意后再批量生图",
          onClick: () => { void startNewStoryboardBatch("plan_first"); },
        }, "✨ AI 拆解本章分镜"),
        el("button", {
          type: "button",
          class: "btn",
          disabled: readiness.blocked,
          title: disableReason || "AI 拆解分镜后无需人工停顿，直接自动批量出图",
          onClick: () => { void startNewStoryboardBatch("auto"); },
        }, "⚡ 拆解并直接出图")
      );
    } else {
      const pct = prog.total > 0 ? Math.round((prog.done / prog.total) * 100) : (active || st.startingBatch ? 25 : 0);
      appendSafe(leftActions,
        el("span", { class: "badge badge-accent", style: { fontSize: "12px", padding: "3px 10px" } },
          prog.total > 0
            ? `共 ${prog.total} 镜 · 已出图 ${prog.done} 镜${prog.failed > 0 ? ` · 失败 ${prog.failed}` : ""}`
            : "✨ 正在拆解本章分镜…"
        ),
        (active || st.startingBatch) ? el("div", { class: "csb-progress-wrap" },
          el("div", { class: "csb-progress-track" },
            el("div", { class: "csb-progress-fill", style: { width: `${Math.max(12, pct)}%` } })
          ),
          el("span", { class: "muted mono", style: { fontSize: "11.5px" } }, prog.total > 0 ? `${pct}%` : "规划中")
        ) : null
      );

      if (active) {
        leftActions.appendChild(el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => { void pauseRunningBatch(); },
        }, "⏸ 暂停"));
      } else if (prog.remaining > 0 && prog.total > 0) {
        leftActions.appendChild(el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          disabled: readiness.blocked,
          title: readiness.blocked ? `请先补齐定妆：${readiness.issues[0]}` : "",
          onClick: () => { void resumeRemainingSlides(); },
        }, `🚀 批量生成剩余漫画 (${prog.remaining} 张)`));
      }

      if (prog.total > 0 && !active) {
        saveBtnEl = el("button", {
          type: "button",
          class: "btn btn-sm",
          disabled: !st.dirtySlides || st.savingSlides,
          onClick: () => { void saveSlideEdits({ silent: false }); },
        }, st.dirtySlides ? "💾 保存分镜词 ●" : "💾 已保存");
        appendSafe(leftActions,
          saveBtnEl,
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: openBatchPatchPromptsModal,
          }, "✨ 批量微调分镜词"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            disabled: readiness.blocked,
            onClick: () => { void confirmAndReplanAll(); },
          }, "↻ 重新拆解分镜")
        );
      }

      // Right toolbar: view mode + exports + Next Stage 5 CTA
      if (prog.total > 0) {
        const viewToggle = el("div", { class: "csb-param-group" },
          el("button", {
            type: "button",
            class: "csb-pill-btn" + (st.viewMode === "grid" ? " is-active" : ""),
            "aria-pressed": st.viewMode === "grid" ? "true" : "false",
            onClick: () => { st.viewMode = "grid"; paint(); },
          }, "⊞ 网格审校"),
          el("button", {
            type: "button",
            class: "csb-pill-btn" + (st.viewMode === "wide" ? " is-active" : ""),
            "aria-pressed": st.viewMode === "wide" ? "true" : "false",
            onClick: () => { st.viewMode = "wide"; paint(); },
          }, "☰ 宽栏细编")
        );
        rightActions.appendChild(viewToggle);
      }
      if (prog.done > 0) {
        appendSafe(rightActions,
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => { void exportLongstrip(); },
          }, "📜 导出条漫长图"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => { void exportSlidePack(); },
          }, "📥 导出本章套图"),
          el("button", {
            type: "button",
            class: "btn btn-sm" + (prog.remaining === 0 ? " btn-primary" : ""),
            onClick: () => onGoTab?.("video"),
          }, "下一步：⑤ 合成视频 →")
        );
      }
    }

    const actionBar = el("div", { class: "csb-action-bar" }, leftActions, rightActions);

    return el("section", { class: "csb-director-panel" },
      stratGrid,
      paramsRow,
      actionBar
    );
  }

  function renderSlideCard(slide, idx, allSlides) {
    const runs = getRuns();
    const imagesMap = getImagesMap();
    const im = resolveSlideImageRecord(st.workingItem, slide, idx, runs, imagesMap);
    const isDone = Boolean(im?.status === "done" && (im.path || im.thumb));
    const isFailed = Boolean(im && (im.status === "failed" || im.status === "canceled"));
    const isGenerating = Boolean(st.generatingSlides.has(idx) || im?.status === "running" || im?.status === "queued");
    const active = isBatchActive();
    const readiness = getReadinessStatus();

    let statusBadge;
    if (isGenerating) statusBadge = el("span", { class: "badge badge-accent" }, "⏳ 生成中");
    else if (isDone) statusBadge = el("span", { class: "badge badge-ok" }, "✓ 已出图");
    else if (isFailed) statusBadge = el("span", { class: "badge badge-err" }, "⚠ 失败");
    else statusBadge = el("span", { class: "badge" }, "待出图");

    const curLayout = slide.layout || (st.formatStrategy === "single_layout" ? st.lockedLayout : "SB-006") || "SB-006";
    const layoutBtn = el("button", {
      type: "button",
      class: "csb-layout-btn",
      disabled: active,
      title: "点击打开图型画廊更换本镜排版",
      onClick: () => {
        openSingleLayoutPicker(curLayout, (nextCode) => {
          slide.layout = nextCode;
          st.dirtySlides = true;
          void saveSlideEdits({ silent: true });
          paint();
        });
      },
    },
      el("span", { style: { overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" } }, `📐 ${findLayoutLabel(curLayout)}`)
    );

    const cardHead = el("div", { class: "csb-card-head" },
      el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
        el("span", { class: "csb-p-badge" }, `P${idx + 1}`),
        statusBadge
      ),
      layoutBtn
    );

    // Visual preview box matching chosen aspect ratio cleanly without clipping (HP-006)
    const previewBox = el("div", {
      class: "csb-preview-box" + (isDone ? " has-image" : ""),
      style: { aspectRatio: ratioToCss(st.ratio || "3:4") },
    });

    let imgActionsBar = null;
    if (isDone) {
      const doneItems = allSlides
        .map((s, k) => ({ s, k, rec: resolveSlideImageRecord(st.workingItem, s, k, runs, imagesMap) }))
        .filter((x) => x.rec?.status === "done" && (x.rec.path || x.rec.thumb));
      const lbIdx = Math.max(0, doneItems.findIndex((x) => x.k === idx));
      previewBox.title = "点击全屏预览高清分镜大图";
      previewBox.addEventListener("click", () => {
        openMediaLightbox({
          items: doneItems.map((x) => ({
            path: x.rec.path || x.rec.thumb,
            thumb: x.rec.thumb || x.rec.path,
            title: `${chapterData.adaptationTitle || chapterData.title || "本章"} · P${x.k + 1}`,
            width: x.rec.width || 0,
            height: x.rec.height || 0,
            imageId: x.rec.id || "",
            runId: x.rec.runId || st.workingItem?.runId || "",
            raw: x.rec,
          })),
          index: lbIdx,
          title: chapterData.adaptationTitle || chapterData.title || "本章分镜",
        });
      });
      previewBox.appendChild(
        el("img", {
          src: localImg(im.thumb || im.path, 640, imgCacheKey(im)),
          alt: `P${idx + 1}`,
          loading: "lazy",
        })
      );
      imgActionsBar = el("div", { class: "csb-img-actions" },
        el("button", {
          type: "button",
          class: "btn btn-sm",
          disabled: active,
          onClick: () => openRegionEditForSlide(idx, im),
        }, "🖌 局部改图 / 改字"),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          disabled: active || readiness.blocked,
          title: readiness.blocked ? `请先补齐定妆：${readiness.issues[0]}` : "按下方画面描述与台词重新绘制此镜",
          onClick: () => { void generateOneSlide(idx); },
        }, "↻ 重绘此镜")
      );
    } else if (isGenerating) {
      previewBox.appendChild(el("div", { class: "csb-preview-empty" },
        el("div", { style: { fontSize: "24px" } }, "🎨"),
        el("strong", null, `正在绘制 P${idx + 1}…`),
        el("span", null, "生成完成后将自动嵌入此卡片")
      ));
    } else if (isFailed) {
      previewBox.appendChild(el("div", { class: "csb-preview-empty" },
        el("strong", { style: { color: "#dc2626" } }, im?.status === "canceled" ? "已取消生成" : "⚠ 本镜生成失败"),
        im?.error ? el("span", { style: { fontSize: "11.5px", maxWidth: "240px" } }, im.error) : null,
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          disabled: active || readiness.blocked,
          onClick: () => { void generateOneSlide(idx); },
        }, "↻ 修改提示词后重试")
      ));
    } else {
      previewBox.appendChild(el("div", { class: "csb-preview-empty" },
        el("span", { class: "mono", style: { fontSize: "12px", fontWeight: "700" } }, curLayout),
        el("span", null, "核对下方画面描述与气泡台词后即可出图"),
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          disabled: active || readiness.blocked,
          title: readiness.blocked ? `请先补齐定妆：${readiness.issues[0]}` : "",
          onClick: () => { void generateOneSlide(idx); },
        }, "🎨 生成此镜")
      ));
    }

    // Inline Editor 1: 画面描述 (IME-safe, zero full-page re-render on typing HP-003)
    const themeCountEl = el("span", { class: "mono", style: { fontSize: "11px" } }, `${Array.from(slide.theme || "").length} 字`);
    const themeTa = el("textarea", {
      class: "csb-textarea",
      rows: "3",
      placeholder: "输入自包含画面动作描述（点明角色姓名与衣着、具体时间地点、可见动作神态与关键道具）…",
    }, slide.theme || "");
    let themeComposing = false;
    themeTa.addEventListener("compositionstart", () => { themeComposing = true; });
    themeTa.addEventListener("compositionend", () => {
      themeComposing = false;
      slide.theme = themeTa.value;
      slide.themeEdited = true;
      slide.text = "";
      themeCountEl.textContent = `${Array.from(slide.theme).length} 字`;
      scheduleSlideAutoSave();
    });
    themeTa.addEventListener("input", (e) => {
      slide.theme = themeTa.value;
      slide.themeEdited = true;
      slide.text = "";
      themeCountEl.textContent = `${Array.from(slide.theme).length} 字`;
      if (e.isComposing || themeComposing) {
        st.dirtySlides = true;
        syncSaveButtonUI();
        return;
      }
      scheduleSlideAutoSave();
    });
    themeTa.addEventListener("keydown", (e) => {
      if (e.isComposing || e.keyCode === 229 || themeComposing) return;
      if ((e.ctrlKey || e.metaKey) && e.key === "Enter") {
        e.preventDefault();
        void generateOneSlide(idx);
      }
    });

    // Inline Editor 2: 旁白与对白气泡 (IME-safe, zero full-page re-render on typing HP-003)
    const dlgTa = el("textarea", {
      class: "csb-textarea is-dialogue",
      rows: "2",
      placeholder: "每行一句，如：林遥：船已经开了！ 或 旁白：夜雨砸在青石阶上",
    }, formatSlideDialogueText(slide));
    let dlgComposing = false;
    const syncDlgModel = () => {
      const chars = st.prepared?.characters || st.kit?.characters || [];
      applySlideDialogueText(slide, dlgTa.value, chars);
    };
    dlgTa.addEventListener("compositionstart", () => { dlgComposing = true; });
    dlgTa.addEventListener("compositionend", () => {
      dlgComposing = false;
      syncDlgModel();
      scheduleSlideAutoSave();
    });
    dlgTa.addEventListener("input", (e) => {
      syncDlgModel();
      if (e.isComposing || dlgComposing) {
        st.dirtySlides = true;
        syncSaveButtonUI();
        return;
      }
      scheduleSlideAutoSave();
    });
    dlgTa.addEventListener("keydown", (e) => {
      if (e.isComposing || e.keyCode === 229 || dlgComposing) return;
      if ((e.ctrlKey || e.metaKey) && e.key === "Enter") {
        e.preventDefault();
        void generateOneSlide(idx);
      }
    });

    const cardFoot = el("div", { class: "csb-card-foot" },
      el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
        el("button", {
          type: "button",
          class: "btn btn-sm",
          disabled: active || allSlides.length >= 20,
          onClick: () => { void insertSlideAfter(idx); },
        }, "＋ 后插一镜"),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          disabled: active || allSlides.length >= 20,
          onClick: () => { void splitSlideAt(idx); },
        }, "✂ 拆为两镜")
      ),
      !isDone && !isGenerating
        ? el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            disabled: active || readiness.blocked,
            onClick: () => { void generateOneSlide(idx); },
          }, "🎨 生成此镜")
        : null
    );

    const card = el("article", {
      class: "csb-card" + (isDone ? " is-done" : "") + (isFailed ? " is-failed" : ""),
    });
    appendSafe(card,
      cardHead,
      previewBox,
      imgActionsBar,
      el("label", { class: "csb-field" },
        el("span", { class: "csb-field-label" },
          el("span", null, "画面描述"),
          themeCountEl
        ),
        themeTa
      ),
      el("label", { class: "csb-field" },
        el("span", { class: "csb-field-label" }, "旁白与对白气泡"),
        dlgTa
      ),
      cardFoot
    );
    return card;
  }

  function paint() {
    const prevScroll = root.scrollTop;
    clear(root);

    if (st.loadingInit) {
      root.appendChild(el("div", { class: "csb-guided-card" },
        el("div", { style: { fontSize: "30px" } }, "⏳"),
        el("strong", null, "正在加载本章分镜与出场资产…")
      ));
      return;
    }

    const slides = getSlides();
    const hasAdapt = Boolean((chapterData.adaptationText || "").trim());

    if (!hasAdapt && slides.length === 0) {
      root.appendChild(el("div", { class: "csb-guided-card" },
        el("div", { style: { fontSize: "36px" } }, "✍️"),
        el("strong", { style: { fontSize: "16px" } }, "本章还没有漫剧改写稿"),
        el("span", { class: "muted", style: { fontSize: "12.5px", lineHeight: "1.6" } },
          `请先在「② 剧本改写」将《${chapterData.title || "本章"}》改写为动作清晰、对白紧凑的有声漫脚本，再进入分镜生图。`
        ),
        el("button", {
          type: "button",
          class: "btn btn-primary",
          onClick: () => onGoTab?.("rewrite"),
        }, "✍️ 前往 ② 剧本改写")
      ));
      return;
    }

    appendSafe(root,
      renderCastStrip(),
      renderDirectorPanel()
    );

    if (slides.length > 0) {
      const grid = el("div", { class: "csb-grid" + (st.viewMode === "wide" ? " is-wide" : "") });
      slides.forEach((sl, idx) => {
        grid.appendChild(renderSlideCard(sl, idx, slides));
      });
      root.appendChild(grid);
    } else if (!isBatchActive() && !st.startingBatch) {
      root.appendChild(el("div", { class: "csb-guided-card", style: { margin: "12px auto" } },
        el("div", { style: { fontSize: "32px" } }, "🎞️"),
        el("strong", null, `准备拆解《${chapterData.adaptationTitle || chapterData.title || "本章"}》`),
        el("span", { class: "muted", style: { fontSize: "12.5px", lineHeight: "1.6" } },
          "上方选好版式策略与页数后，点击「✨ AI 拆解本章分镜」即可生成 P1–PN 分镜卡片供逐镜审改，或点「⚡ 拆解并直接出图」一键成图。"
        )
      ));
    }

    if (prevScroll > 0) root.scrollTop = prevScroll;
  }

  async function initLoad() {
    try {
      const kitId = st.kit?.id || manifest?.assetKitId || "";
      const [kitRes, stylesRes, layoutsRes, batchInfo] = await Promise.all([
        !st.kit && kitId
          ? api("GET", `/api/asset-kits/${encodeURIComponent(kitId)}`).catch(() => null)
          : Promise.resolve(null),
        st.catalog.styles.length
          ? Promise.resolve(null)
          : api("GET", "/api/resources/styles").catch(() => null),
        st.catalog.layouts.length
          ? Promise.resolve(null)
          : api("GET", "/api/resources/layouts").catch(() => null),
        resolveChapterBatchInfo(chapterData, curFlat),
      ]);
      if (disposed) return;

      if (kitRes?.kit) st.kit = kitRes.kit;
      if (Array.isArray(stylesRes?.items)) st.catalog.styles = stylesRes.items;
      if (Array.isArray(layoutsRes?.items)) st.catalog.layouts = layoutsRes.items;

      if (st.kit && (chapterData?.adaptationText || "").trim()) {
        st.prepared = await prepareComicAssets(chapterData, st.kit).catch(() => null);
      }
      if (disposed) return;

      if (batchInfo.batchId) {
        st.batchId = batchInfo.batchId;
        st.topicId = batchInfo.topicId || "";
        const bDetail = await api("GET", `/api/canvas/batch/${encodeURIComponent(batchInfo.batchId)}`).catch(() => null);
        if (disposed) return;
        if (bDetail?.batch) {
          adoptBatchDetail(bDetail, { preserveDirty: false });
          if (!chapterData?.batchId && !chapterData?.adaptationMeta?.batchId) {
            // Persist migrated legacy canvas batchId onto chapter metadata automatically!
            void syncChapterMetaToServer({
              batchId: st.batchId,
              topicId: st.topicId,
            });
          }
        }
      }
    } finally {
      if (!disposed) {
        st.loadingInit = false;
        ensurePollingState();
        paint();
        void refreshQuote();
      }
    }
  }

  const unregSave = registerSaveShortcut({
    id: "comic-storyboard",
    element: root,
    priority: 22,
    when: () => !disposed && Boolean(st.batchId) && !document.querySelector("dialog[open]"),
    onSave: () => {
      if (!st.dirtySlides) {
        inkFeedback("分镜词已是最新");
        return;
      }
      return saveSlideEdits({ silent: false });
    },
  });

  paint();
  void initLoad();

  const dispose = () => {
    disposed = true;
    unregSave();
    stopPoll();
    stopAssetGenPoll();
    clearAutoSaveTimer();
    if (st.dirtySlides && st.batchId && st.workingItem) {
      const mergedItems = mergeWorkingItemIntoBatchItems(st.detail?.batch?.items, st.workingItem);
      void api("PATCH", `/api/canvas/batch/${encodeURIComponent(st.batchId)}/items`, {
        items: mergedItems,
      }).catch(() => {});
    }
  };
  dispose.setKit = async (nextKit) => {
    if (disposed) return;
    st.kit = nextKit || null;
    if (st.kit && (chapterData?.adaptationText || "").trim()) {
      st.prepared = await prepareComicAssets(chapterData, st.kit).catch(() => null);
    } else {
      st.prepared = null;
    }
    if (!disposed && !st.loadingInit) {
      const activeTag = typeof document !== "undefined" ? document.activeElement?.tagName : "";
      if (!(activeTag === "TEXTAREA" && root.contains(document.activeElement))) {
        paint();
      }
    }
  };
  return dispose;
}
