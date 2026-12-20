// One chapter uses the same default in the asset grid, preflight and canvas.
// A preferred look set by the author takes precedence over inferred links.
export function chapterLook(character, keys) {
  const looks = character.looks || [];
  const intersects = look => [look.preferredChapters, look.chapterKeys, look.sourceChapterKeys, look.chapters]
    .some(list => Array.isArray(list) && list.some(key => keys.includes(key)));
  // Chapter-scoped looks always win over the character default. Some older scans
  // stored the link on preferredChapters, while newer scans use chapterKeys.
  return looks.find(l => Array.isArray(l.preferredChapters) && intersects(l))
    || looks.find(intersects)
    || looks.find(l => l.id === character.activeLookId)
    || looks[0] || character;
}

export function includedInChapter(item, key) {
  return !item.detachedChapters?.includes(key);
}

export function chapterCast(characters, chapterKey, text) {
  const mentioned = characters.filter(c => includedInChapter(c, chapterKey) &&
    (c.chapterKeys?.includes(chapterKey) || [c.name, ...(c.aliases || [])].some(value => {
      const name = String(value || "").trim();
      return Array.from(name).length >= 2 && text.includes(name);
    })));
  const missing = mentioned.filter(c => {
    const look = chapterLook(c, [chapterKey]);
    const image = look.refSpecs?.[0];
    return look.needsUpdate || !(image?.path || image?.localPath);
  });
  return { mentioned, missing };
}

// Snapshot exact targets before loading model/style options asynchronously.
export function generationTargets(selected, keys, currentLook, failures = null) {
  return selected.flatMap(({ kind, item, hasImg, lookIds }) => {
    const key = kind + ":" + item.id;
    const character = kind === "character";
    const current = character ? currentLook(item) : item;
    const looks = character && item.looks?.length ? item.looks : [item];
    return looks.filter(look => {
      if (Array.isArray(lookIds) && lookIds.length && !lookIds.includes(look.id)) return false;
      if (keys.length && look !== current && !keys.some(k =>
        look.chapterKeys?.includes(k) || look.preferredChapters?.includes(k))) return false;
      return !failures || failures[character && look !== item ? key + ":" + look.id : key];
    }).map(look => ({
      kind, item, lookId: look !== item ? look.id : undefined, lookLabel: look.label,
      draftKey: key + ":" + look.id, extra: !failures && look !== current,
      hasImg: !look.needsUpdate && (look === item ? hasImg :
        Boolean(look.refSpecs?.[0]?.path || look.refSpecs?.[0]?.localPath)),
    }));
  });
}
