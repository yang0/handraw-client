import { localImg } from "../api.js";
import { chapterLooks, includedInChapter, isBaseModelLook } from "./asset-looks.js";
import { renderProseParagraphs } from "./novel-reader.js";
import { collectReaderMentions, localSceneContext, pickBestViewIndex, readerBinding } from "./reader-assets.js";

// Use the very same line anchors, aliases, resets and local ranking as the reader.
function chapterMentions(cd, kit) {
  const host = document.createElement("div");
  host.append(renderProseParagraphs(cd.adaptationText));
  const index = collectReaderMentions(host, kit, cd, "adaptation");
  const hits = new Map();
  if (!index) return hits;
  for (const mark of host.querySelectorAll(".nsr-mention")) {
    const { item, views } = index.names.get(mark.textContent).entry;
    const loc = index.locations.get(mark);
    if (!loc) continue;
    const binding = item.looks?.length ? readerBinding(cd.readerLooks, loc) : null;
    const look = binding?.lookId ? item.looks?.find(l => l.id === binding.lookId)
      : views[pickBestViewIndex(views, localSceneContext(mark))];
    if (!hits.has(item)) hits.set(item, []);
    hits.get(item).push({ loc, binding, look });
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

export async function prepareComicAssets(cd, kit, checkImage = readableImage) {
  const keys = [cd.key, ...(cd.sourceChapters || [])].filter(Boolean);
  const hits = chapterMentions(cd, kit);
  const relevant = item => hits.has(item) || keys.some(k => includedInChapter(item, k) &&
    (item.chapterKeys?.includes(k) || item.looks?.some(l => l.chapterKeys?.includes(k) || l.preferredChapters?.includes(k))));
  const missing = new Set(), notes = new Set(), refs = new Map();
  const characters = [], scenes = [], props = [];
  function check(name, item) {
    const ref = item?.refSpecs?.[0];
    const path = ref?.path || ref?.localPath;
    if (!path || item.needsUpdate) missing.add(name + (item?.needsUpdate ? "（待更新）" : "（缺图）"));
    else {
      if (!refs.has(path)) refs.set(path, []);
      refs.get(path).push(name);
    }
  }
  for (const ch of (kit.characters || []).filter(relevant)) {
    const occurrences = hits.get(ch) || [];
    const used = occurrences.length ? occurrences.map(o => o.look) : chapterLooks(ch, keys);
    const looks = [...new Set(used.filter(l => l && l !== ch && !isBaseModelLook(l)))];
    if (occurrences.some(o => !o.look)) missing.add(ch.name + "（指定造型已失效，请在阅读中重新选择）");
    if (!ch.looks?.length) {
      check("角色 · " + ch.name, ch);
      characters.push(ch);
      continue;
    }
    if (!looks.length && !occurrences.some(o => !o.look)) missing.add(ch.name + "（缺少正式造型）");
    for (const look of looks) check([ch.name, look.label, look.age].filter(Boolean).join(" · "), look);
    const active = looks[0];
    if (!active) continue;
    characters.push({ ...ch, looks, activeLookId: active.id, appearance: active.appearance, refSpecs: active.refSpecs });
    for (const { loc, binding, look } of occurrences) {
      if (!look || (!binding?.lookId && looks.length < 2)) continue;
      const scene = loc.scene === "intro" ? "" : JSON.parse(loc.scene).join(" · 第") + "次";
      const [, name, nth] = JSON.parse(loc.anchor);
      const where = binding?.lookId && !binding.anchor ? scene + " 全场"
        : scene + " 第" + loc.line + "行「" + loc.text.slice(0, 60) + "」第" + nth + "个" + name;
      notes.add(where + "：" + ch.name + "(" + ch.id + ") → " + look.label + "(" + look.id + ")" + (binding?.lookId ? " [用户指定]" : " [参考]"));
    }
  }
  for (const prop of (kit.props || []).filter(relevant)) {
    check("道具 · " + prop.name, prop);
    props.push(prop);
  }
  for (const scene of (kit.scenes || []).filter(relevant)) {
    const active = scene.variants?.find(v => v.id === scene.activeVariantId) || scene.variants?.[0];
    const item = active ? { ...scene, activeVariantId: active.id, variants: [active],
      refSpecs: active.refSpecs?.length ? active.refSpecs : scene.refSpecs, needsUpdate: active.needsUpdate || scene.needsUpdate } : scene;
    check("场景 · " + scene.name, item);
    scenes.push(item);
  }
  const queue = [...refs];
  await Promise.all(Array.from({ length: Math.min(5, queue.length) }, async () => {
    while (queue.length) {
      const [path, names] = queue.pop();
      if (!await checkImage(path)) names.forEach(n => missing.add(n + "（图片无法读取）"));
    }
  }));
  return { missing: [...missing], characters, props, scenes, shotLookNotes: [...notes] };
}

export function comicAssetKey(input) {
  const describe = item => [item.id, item.name || item.label || "", item.age || "", item.identity || "", item.outfitScene || "",
    item.description || item.appearance || "", item.activeVariantId || "", item.activeLookId || "",
    (item.refSpecs || []).map(r => r.path || r.localPath), (item.looks || []).map(describe)];
  return JSON.stringify([input.characters?.map(describe), input.props?.map(describe),
    input.scenes?.map(describe), input.shotLookNotes || []]);
}

export function comicEpisode(text, title) {
  const shots = text.match(/^\s*\[画面\]/gm)?.length;
  const imageCount = Math.min(20, shots || Math.max(1, Math.ceil(Array.from(text).length / 240)));
  return { id: "draft_1", index: 0, topic: title, sourceLabel: title, sourceExcerpt: text,
    imageCount, enabled: true, status: "pending" };
}
