// One chapter uses the same default in the asset grid, preflight and canvas.
// A preferred look set by the author takes precedence over inferred links.
export function isBaseModelLook(look) {
  if (!look) return false;
  if (look.isBaseModel) return true;
  const s = String(look.label || "").trim();
  return ["素模基准", "基准素模", "素模", "白模", "锁头素模", "年龄素模"].includes(s)
    || s.startsWith("素模基准 ·")
    || s.startsWith("年龄素模 ·");
}

function realLookPool(character) {
  const looks = character.looks || [];
  const realLooks = looks.filter(l => !isBaseModelLook(l));
  return realLooks.length ? realLooks : looks;
}

function lookIntersectsKeys(look, keys) {
  return [look.preferredChapters, look.chapterKeys, look.sourceChapterKeys, look.chapters]
    .some(list => Array.isArray(list) && list.some(key => keys.includes(key)));
}

// Returns ALL real looks linked to the given chapter keys (preferred first),
// falling back to the character's active/first real look when none are chapter-scoped.
export function chapterLooks(character, keys = []) {
  const pool = realLookPool(character);
  if (!pool.length) return [character];
  if (Array.isArray(keys) && keys.length) {
    const preferred = pool.filter(l => Array.isArray(l.preferredChapters) && l.preferredChapters.some(k => keys.includes(k)));
    const linked = pool.filter(l => lookIntersectsKeys(l, keys));
    const ordered = [];
    for (const lk of [...preferred, ...linked]) {
      if (!ordered.includes(lk)) ordered.push(lk);
    }
    if (ordered.length) return ordered;
  }
  const fallback = pool.find(l => l.id === character.activeLookId) || pool[0];
  return [fallback || character];
}

export function chapterLook(character, keys) {
  return chapterLooks(character, keys)[0] || character;
}

export function includedInChapter(item, key) {
  return !item.detachedChapters?.includes(key) && !item.blockedChapters?.includes(key);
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
