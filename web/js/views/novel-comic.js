import { localImg } from "../api.js";
import { chapterLooks, includedInChapter, isBaseModelLook } from "./asset-looks.js";
import { renderProseParagraphs } from "./novel-reader.js";
import { collectReaderMentions, localSceneContext, pickBestViewIndex, readerBinding, stabilizeSceneLookOccurrences } from "./reader-assets.js";

// Use the very same line anchors, aliases, resets and local ranking as the reader,
// with intra-scene hysteresis so stray dialogue words do not flicker looks mid-scene (#831).
function chapterMentions(cd, kit) {
  const host = document.createElement("div");
  host.append(renderProseParagraphs(cd.adaptationText));
  const index = collectReaderMentions(host, kit, cd, "adaptation");
  const hits = new Map();
  const viewsByItem = new Map();
  if (!index) return hits;
  for (const mark of host.querySelectorAll(".nsr-mention")) {
    const { item, views } = index.names.get(mark.textContent).entry;
    const loc = index.locations.get(mark);
    if (!loc) continue;
    const ctx = localSceneContext(mark);
    const binding = item.looks?.length ? readerBinding(cd.readerLooks, loc) : null;
    const look = binding?.lookId ? item.looks?.find(l => l.id === binding.lookId)
      : views[pickBestViewIndex(views, ctx)];
    if (!hits.has(item)) {
      hits.set(item, []);
      viewsByItem.set(item, views);
    }
    hits.get(item).push({ loc, binding, look, ctx });
  }
  for (const [item, occs] of hits.entries()) {
    if (item.looks?.length > 1) {
      stabilizeSceneLookOccurrences(occs, viewsByItem.get(item));
    }
  }
  return hits;
}

function readableImage(path) {
  return new Promise(resolve => {
    const image = new Image();
    const timer = setTimeout(() => finish(false), 10000);
    function finish(ok) {
      clearTimeout(timer);
      image.onload = image.onerror = null;
      resolve(ok);
    }
    image.onload = () => finish(true);
    image.onerror = () => finish(false);
    image.src = localImg(path, 96);
  });
}

export function isEphemeralAssetScope(scope) {
  const s = String(scope || "").trim().toLowerCase();
  return s === "ephemeral" || s === "transient" || s === "once" || s === "龙套" || s === "过场" || s === "临时" || s === "单章" || s === "路人";
}

function bindingDedupKey(b) {
  return JSON.stringify([
    b?.chapter || "",
    b?.adaptation || "",
    b?.path || "",
    b?.kitId || "",
    b?.characterId || "",
    b?.scene || "",
    b?.anchor || "",
    b?.text || "",
    Number(b?.line || 0),
  ]);
}

function collectUniqueBindings(occurrences, predicate) {
  const seen = new Set();
  const out = [];
  for (const occ of occurrences || []) {
    if (!predicate(occ)) continue;
    const b = occ?.binding;
    if (!b || !b.characterId || !b.kitId || !b.scene || !b.text || !(Number(b.line) >= 1)) continue;
    const key = bindingDedupKey(b);
    if (seen.has(key)) continue;
    seen.add(key);
    out.push({
      chapter: b.chapter || "",
      adaptation: b.adaptation || "",
      path: b.path || "",
      kitId: b.kitId || "",
      characterId: b.characterId || "",
      scene: b.scene || "",
      anchor: b.anchor || "",
      text: b.text || "",
      line: Number(b.line),
      lookId: b.lookId || "",
      lookLabel: b.lookLabel || "",
    });
  }
  return out;
}

export async function prepareComicAssets(cd, kit, checkImage = readableImage) {
  const keys = [cd.key, ...(cd.sourceChapters || [])].filter(Boolean);
  const hits = chapterMentions(cd, kit);
  const relevant = item => hits.has(item) || keys.some(k => includedInChapter(item, k) &&
    (item.chapterKeys?.includes(k) || item.looks?.some(l => l.chapterKeys?.includes(k) || l.preferredChapters?.includes(k))));
  const missing = new Set(), missingItems = [], missingItemKeys = new Set();
  const characterFallbacks = [], sceneFallbacks = [], notes = new Set();
  const refs = new Map(), optionalCharRefs = new Map(), sceneRefs = new Map();
  const characters = [], scenes = [], props = [];
  function recordMissingItem(entry) {
    if (!entry) return;
    const dedupKey = [entry.kind || "", entry.id || "", entry.lookId || "", entry.reason || ""].join(":");
    if (missingItemKeys.has(dedupKey)) return;
    missingItemKeys.add(dedupKey);
    missingItems.push({
      kind: entry.kind || "",
      id: entry.id || "",
      name: entry.name || "",
      lookId: entry.lookId || "",
      lookLabel: entry.lookLabel || "",
      age: entry.age || "",
      reason: entry.reason || "missing_image",
      reasonLabel: entry.reasonLabel || "缺图",
      label: entry.label || "",
      hasImage: Boolean(entry.hasImage),
      canGenerate: Boolean(entry.canGenerate),
      canClearNeedsUpdate: Boolean(entry.canClearNeedsUpdate),
      canUnlink: Boolean(entry.canUnlink),
      unlinkKind: entry.unlinkKind || "",
      unlinkDisabledReason: entry.unlinkDisabledReason || "",
      unlinkBindings: Array.isArray(entry.unlinkBindings) ? entry.unlinkBindings : [],
      unlinkChapterKeys: Array.isArray(entry.unlinkChapterKeys) ? entry.unlinkChapterKeys : [],
    });
  }
  function check(name, item, meta = {}) {
    const ref = item?.refSpecs?.[0];
    const path = ref?.path || ref?.localPath;
    const baseMeta = {
      kind: meta.kind || "",
      id: meta.id || "",
      name: meta.name || "",
      lookId: meta.lookId || "",
      lookLabel: meta.lookLabel || "",
      age: meta.age || "",
      canUnlink: Boolean(meta.canUnlink),
      unlinkKind: meta.unlinkKind || "",
      unlinkDisabledReason: meta.unlinkDisabledReason || "",
      unlinkBindings: Array.isArray(meta.unlinkBindings) ? meta.unlinkBindings : [],
      unlinkChapterKeys: Array.isArray(meta.unlinkChapterKeys) ? meta.unlinkChapterKeys : [],
    };
    if (!path || item.needsUpdate) {
      const isNeedsUpdate = Boolean(path && item?.needsUpdate);
      const reasonLabel = isNeedsUpdate ? "待更新" : "缺图";
      const label = name + (isNeedsUpdate ? "（待更新）" : "（缺图）");
      missing.add(label);
      recordMissingItem({
        ...baseMeta,
        reason: isNeedsUpdate ? "needs_update" : "missing_image",
        reasonLabel,
        label,
        hasImage: isNeedsUpdate,
        canGenerate: Boolean(baseMeta.id && meta.allowGenerate !== false),
        canClearNeedsUpdate: isNeedsUpdate,
      });
    } else {
      if (!refs.has(path)) refs.set(path, []);
      refs.get(path).push({ label: name, meta: baseMeta, allowGenerate: meta.allowGenerate !== false });
    }
  }
  function clearCharacterRefs(item) {
    item.refSpecs = [];
    if (Array.isArray(item.looks)) {
      item.looks = item.looks.map(lk => (lk ? { ...lk, refSpecs: [] } : lk));
    }
  }
  function clearSceneRefs(item) {
    item.refSpecs = [];
    if (Array.isArray(item.variants) && item.variants[0]) {
      item.variants = [{ ...item.variants[0], refSpecs: [] }, ...item.variants.slice(1)];
    }
  }
  function emitShotLookNotes(ch, occurrences, looks) {
    // Emit concise, high-signal shotLookNotes: scene defaults + genuine transition points + all [用户指定] (#831).
    const sceneLastAutoLook = new Map();
    for (const { loc, binding, look } of occurrences) {
      if (!look) continue;
      const scene = loc.scene === "intro" ? "" : JSON.parse(loc.scene).join(" · 第") + "次";
      const [, name, nth] = JSON.parse(loc.anchor);
      if (binding?.lookId) {
        const where = !binding.anchor ? (scene ? scene + " 全场" : "全场")
          : (scene ? scene + " " : "") + "第" + loc.line + "行「" + loc.text.slice(0, 60) + "」第" + nth + "个" + name;
        notes.add(where + "：" + ch.name + "(" + ch.id + ") → " + look.label + "(" + look.id + ") [用户指定]");
        sceneLastAutoLook.set(loc.scene, look.id);
        continue;
      }
      if (looks.length < 2) continue;
      const prevLookId = sceneLastAutoLook.get(loc.scene);
      if (!prevLookId) {
        const where = scene ? scene + " 全场默认" : "开篇默认";
        notes.add(where + "：" + ch.name + "(" + ch.id + ") → " + look.label + "(" + look.id + ") [参考]");
        sceneLastAutoLook.set(loc.scene, look.id);
      } else if (prevLookId !== look.id) {
        const where = (scene ? scene + " " : "") + "第" + loc.line + "行起切换「" + loc.text.slice(0, 48) + "」";
        notes.add(where + "：" + ch.name + "(" + ch.id + ") → " + look.label + "(" + look.id + ") [参考]");
        sceneLastAutoLook.set(loc.scene, look.id);
      }
    }
  }
  for (const ch of (kit.characters || []).filter(relevant)) {
    const isEphemeral = isEphemeralAssetScope(ch.scope);
    const occurrences = hits.get(ch) || [];
    const used = occurrences.length ? occurrences.map(o => o.look) : chapterLooks(ch, keys);
    const looks = [...new Set(used.filter(l => l && l !== ch && !isBaseModelLook(l)))];
    if (isEphemeral) {
      // Ephemeral/passing characters (龙套) never block storyboard creation for missing/stale/unreadable images (#993).
      let resolvedLooks = looks;
      if (!resolvedLooks.length && ch.looks?.length) {
        resolvedLooks = [...new Set(chapterLooks(ch, keys).filter(l => l && l !== ch && !isBaseModelLook(l)))];
      }
      const clonedLooks = resolvedLooks.length
        ? resolvedLooks.map(lk => ({ ...lk, refSpecs: Array.isArray(lk.refSpecs) ? [...lk.refSpecs] : [] }))
        : (Array.isArray(ch.looks)
          ? ch.looks.filter(lk => lk && !isBaseModelLook(lk)).map(lk => ({ ...lk, refSpecs: Array.isArray(lk.refSpecs) ? [...lk.refSpecs] : [] }))
          : []);
      const active = clonedLooks[0] || null;
      const activeHadPath = Boolean(active?.refSpecs?.[0]?.path || active?.refSpecs?.[0]?.localPath);
      const charItem = {
        ...ch,
        scope: "ephemeral",
        age: active?.age || ch.age || "",
        appearance: active?.appearance || ch.appearance || "",
        ...(active ? { activeLookId: active.id } : (ch.activeLookId ? { activeLookId: ch.activeLookId } : {})),
        ...(clonedLooks.length ? { looks: clonedLooks } : {}),
        refSpecs: active?.refSpecs?.length
          ? [...active.refSpecs]
          : (Array.isArray(ch.refSpecs) ? [...ch.refSpecs] : []),
      };
      let recordedFallback = false;
      const recordCharFallback = (reason) => {
        if (recordedFallback) return;
        recordedFallback = true;
        const label = reason === "unreadable"
          ? `龙套 · ${ch.name}（图片无法读取，将改用文字外貌参考）`
          : `龙套 · ${ch.name}（${reason === "no_image" ? "未出图" : "图片待更新"}，将自动使用文字外貌参考）`;
        characterFallbacks.push({
          id: ch.id,
          name: ch.name,
          scope: "ephemeral",
          reason,
          label,
        });
      };

      if (clonedLooks.length > 0) {
        for (const lk of clonedLooks) {
          const lkRef = lk.refSpecs?.[0];
          const lkPath = lkRef?.path || lkRef?.localPath || "";
          const lkNeedsUpdate = Boolean(lk.needsUpdate || ch.needsUpdate);
          if (!lkPath || lkNeedsUpdate) {
            lk.refSpecs = [];
          } else {
            if (!optionalCharRefs.has(lkPath)) optionalCharRefs.set(lkPath, []);
            optionalCharRefs.get(lkPath).push({ charItem, look: lk, isActive: lk === active, recordCharFallback });
          }
        }
        if (active.refSpecs?.length) {
          charItem.refSpecs = [...active.refSpecs];
        } else {
          const chRef = ch.refSpecs?.[0];
          const chPath = chRef?.path || chRef?.localPath || "";
          const chNeedsUpdate = Boolean(active.needsUpdate || ch.needsUpdate);
          if (chPath && !chNeedsUpdate) {
            charItem.refSpecs = [...ch.refSpecs];
            if (!optionalCharRefs.has(chPath)) optionalCharRefs.set(chPath, []);
            optionalCharRefs.get(chPath).push({ charItem, look: null, isActive: true, recordCharFallback });
          } else {
            charItem.refSpecs = [];
            recordCharFallback(!(activeHadPath || chPath) ? "no_image" : "needs_update");
          }
        }
      } else {
        const ref = ch.refSpecs?.[0];
        const path = ref?.path || ref?.localPath || "";
        const needsUpdate = Boolean(ch.needsUpdate);
        if (!path || needsUpdate) {
          clearCharacterRefs(charItem);
          recordCharFallback(!path ? "no_image" : "needs_update");
        } else {
          if (!optionalCharRefs.has(path)) optionalCharRefs.set(path, []);
          optionalCharRefs.get(path).push({ charItem, look: null, isActive: true, recordCharFallback });
        }
      }
      characters.push(charItem);
      if (resolvedLooks.length > 0) emitShotLookNotes(ch, occurrences, resolvedLooks);
      continue;
    }
    if (occurrences.some(o => !o.look)) {
      const staleLabel = ch.name + "（指定造型已失效，请在阅读中重新选择）";
      missing.add(staleLabel);
      const staleBindings = collectUniqueBindings(occurrences, o => !o.look && o.binding?.lookId);
      recordMissingItem({
        kind: "character",
        id: ch.id || "",
        name: ch.name || "",
        lookId: staleBindings[0]?.lookId || "",
        lookLabel: staleBindings[0]?.lookLabel || "",
        age: "",
        reason: "stale_look",
        reasonLabel: "指定造型已失效",
        label: staleLabel,
        hasImage: false,
        canGenerate: false,
        canClearNeedsUpdate: false,
        canUnlink: staleBindings.length > 0,
        unlinkKind: staleBindings.length > 0 ? "reader_binding" : "",
        unlinkDisabledReason: staleBindings.length > 0 ? "" : "请前往阅读页重新指定该角色的造型",
        unlinkBindings: staleBindings,
        unlinkChapterKeys: [],
      });
    }
    if (!ch.looks?.length) {
      check("角色 · " + ch.name, ch, {
        kind: "character",
        id: ch.id || "",
        name: ch.name || "",
        lookId: "",
        lookLabel: "",
        age: ch.age || "",
        unlinkDisabledReason: "该角色为本章出场核心角色，如需移出本章请前往资产定妆处理",
      });
      characters.push(ch);
      continue;
    }
    if (!looks.length && !occurrences.some(o => !o.look)) {
      const noLookLabel = ch.name + "（缺少正式造型）";
      missing.add(noLookLabel);
      recordMissingItem({
        kind: "character",
        id: ch.id || "",
        name: ch.name || "",
        lookId: "",
        lookLabel: "",
        age: ch.age || "",
        reason: "no_formal_look",
        reasonLabel: "缺少正式造型",
        label: noLookLabel,
        hasImage: false,
        canGenerate: false,
        canClearNeedsUpdate: false,
        canUnlink: false,
        unlinkKind: "",
        unlinkDisabledReason: "该角色尚未创建正式造型，请前往资产定妆添加",
        unlinkBindings: [],
        unlinkChapterKeys: [],
      });
    }
    const realLooks = (ch.looks || []).filter(l => l && !isBaseModelLook(l));
    const fallbackLook = realLooks.find(l => l.id === ch.activeLookId) || realLooks[0] || null;
    for (const look of looks) {
      const hasOtherRealLook = realLooks.some(l => l.id !== look.id);
      const lookBindings = collectUniqueBindings(occurrences, o => o.binding?.lookId === look.id);
      const unlinkChapterKeys = keys.filter(k => look.chapterKeys?.includes(k) || look.preferredChapters?.includes(k));
      const hasOtherLinkedLook = realLooks.some(l => l.id !== look.id && keys.some(k => l.chapterKeys?.includes(k) || l.preferredChapters?.includes(k)));
      const canUnlinkLink = unlinkChapterKeys.length > 0 && hasOtherRealLook && (hasOtherLinkedLook || Boolean(fallbackLook && fallbackLook.id !== look.id));
      const canUnlinkBinding = lookBindings.length > 0;
      let canUnlink = false;
      let unlinkKind = "";
      let unlinkDisabledReason = "";
      if (canUnlinkLink) {
        canUnlink = true;
        unlinkKind = canUnlinkBinding ? "both" : "chapter_link";
      } else if (canUnlinkBinding && unlinkChapterKeys.length === 0) {
        canUnlink = true;
        unlinkKind = "reader_binding";
      } else if (!hasOtherRealLook) {
        unlinkDisabledReason = "这是该角色的唯一造型，无法移除关联；请补图或保留当前图";
      } else if (unlinkChapterKeys.length > 0 && fallbackLook?.id === look.id) {
        unlinkDisabledReason = "这是该角色的默认造型，无法直接移除；请先补图或在资产定妆切换默认造型";
      } else {
        unlinkDisabledReason = "该造型由正文语境自动匹配，可在阅读页重新指定其他造型";
      }
      check([ch.name, look.label, look.age].filter(Boolean).join(" · "), look, {
        kind: "character",
        id: ch.id || "",
        name: ch.name || "",
        lookId: look.id || "",
        lookLabel: look.label || "",
        age: look.age || ch.age || "",
        allowGenerate: Boolean(look.id),
        canUnlink,
        unlinkKind,
        unlinkDisabledReason,
        unlinkBindings: lookBindings,
        unlinkChapterKeys,
      });
    }
    const active = looks[0];
    if (!active) continue;
    characters.push({ ...ch, looks, activeLookId: active.id, appearance: active.appearance, refSpecs: active.refSpecs });
    emitShotLookNotes(ch, occurrences, looks);
  }
  for (const prop of (kit.props || []).filter(relevant)) {
    // Passing/ephemeral props never block comic creation for missing images (#833);
    // recurring core/arc props still require reference images.
    if (isEphemeralAssetScope(prop.scope)) {
      const ref = prop.refSpecs?.[0];
      const path = ref?.path || ref?.localPath;
      if (path && !prop.needsUpdate) props.push(prop);
      continue;
    }
    check("道具 · " + prop.name, prop, {
      kind: "prop",
      id: prop.id || "",
      name: prop.name || "",
      lookId: "",
      lookLabel: "",
      age: "",
      unlinkDisabledReason: "该道具为本章必选核心道具，如需移出本章请前往资产定妆处理",
    });
    props.push(prop);
  }
  for (const scene of (kit.scenes || []).filter(relevant)) {
    const active = scene.variants?.find(v => v.id === scene.activeVariantId) || scene.variants?.[0];
    const item = active ? { ...scene, activeVariantId: active.id, variants: [{ ...active }],
      refSpecs: active.refSpecs?.length ? active.refSpecs : scene.refSpecs, needsUpdate: active.needsUpdate || scene.needsUpdate } : { ...scene };
    const ref = item?.refSpecs?.[0];
    const path = ref?.path || ref?.localPath;
    // Scene images are optional: missing/stale/unreadable refs fall back to scene text prompt.
    if (!path) {
      clearSceneRefs(item);
      sceneFallbacks.push({ id: scene.id, name: scene.name, reason: "no_image", label: "场景 · " + scene.name + "（未生成图片，将自动拼接场景文字提示词）" });
    } else if (item.needsUpdate) {
      clearSceneRefs(item);
      sceneFallbacks.push({ id: scene.id, name: scene.name, reason: "needs_update", label: "场景 · " + scene.name + "（图片待更新，将改用最新场景文字提示词）" });
    } else {
      if (!sceneRefs.has(path)) sceneRefs.set(path, []);
      sceneRefs.get(path).push(item);
    }
    scenes.push(item);
  }
  const queue = [
    ...[...refs].map(([path, names]) => ({ path, required: true, kind: "required", targets: names })),
    ...[...optionalCharRefs].map(([path, items]) => ({ path, required: false, kind: "character", targets: items })),
    ...[...sceneRefs].map(([path, items]) => ({ path, required: false, kind: "scene", targets: items })),
  ];
  await Promise.all(Array.from({ length: Math.min(5, queue.length) }, async () => {
    while (queue.length) {
      const entry = queue.pop();
      if (await checkImage(entry.path)) continue;
      if (entry.required) {
        entry.targets.forEach((target) => {
          const n = typeof target === "string" ? target : target.label;
          const label = n + "（图片无法读取）";
          missing.add(label);
          if (target && typeof target === "object" && target.meta) {
            recordMissingItem({
              ...target.meta,
              reason: "unreadable",
              reasonLabel: "图片无法读取",
              label,
              hasImage: true,
              canGenerate: Boolean(target.meta.id && target.allowGenerate !== false),
              canClearNeedsUpdate: false,
            });
          }
        });
      } else if (entry.kind === "character") {
        entry.targets.forEach(({ charItem, look, isActive, recordCharFallback }) => {
          if (look) {
            look.refSpecs = [];
            if (isActive) charItem.refSpecs = [];
          } else {
            clearCharacterRefs(charItem);
          }
          if (isActive || !charItem.refSpecs?.length) {
            recordCharFallback("unreadable");
          }
        });
      } else {
        entry.targets.forEach(sc => {
          clearSceneRefs(sc);
          sceneFallbacks.push({ id: sc.id, name: sc.name, reason: "unreadable", label: "场景 · " + sc.name + "（图片无法读取，将改用场景文字提示词）" });
        });
      }
    }
  }));
  return { missing: [...missing], missingItems, characterFallbacks, sceneFallbacks, characters, props, scenes, shotLookNotes: [...notes] };
}

export function comicAssetKey(input) {
  const describe = item => [item.id, item.name || item.label || "", item.age || "", item.identity || "", item.outfitScene || "",
    item.description || item.appearance || "", item.activeVariantId || "", item.activeLookId || "",
    (item.refSpecs || []).map(r => r.path || r.localPath), (item.looks || []).map(describe)];
  return JSON.stringify([input.characters?.map(describe), input.props?.map(describe),
    input.scenes?.map(describe), input.shotLookNotes || []]);
}

export function comicEpisode(text, title, format = "") {
  const raw = String(text || "");
  const shots = raw.match(/^\s*\[画面\]/gm)?.length || 0;
  let est = shots;
  if (!est) {
    const triBeats = raw.match(/^\s*[△▲]/gm)?.length || 0;
    const mdScenes = raw.match(/^\s*##\s*(?:场|EP)\s*\d/gim)?.length || 0;
    if (triBeats > 0) {
      est = Math.max(1, Math.min(20, triBeats));
    } else if (mdScenes > 0 && format !== "prose") {
      const blocks = raw.split(/\n\s*\n/).map(s => s.trim()).filter(s => s && !/^#{1,3}\s|^人物[：:]|^场景[：:]|^\[(连续性|转场|画面文字)\]/.test(s)).length;
      est = Math.max(mdScenes, Math.min(20, Math.ceil(blocks / 2)));
    }
  }
  const imageCount = Math.min(20, est || Math.max(1, Math.ceil(Array.from(raw).length / 240)));
  return { id: "draft_1", index: 0, topic: title, sourceLabel: title, sourceExcerpt: text,
    imageCount, enabled: true, status: "pending" };
}
