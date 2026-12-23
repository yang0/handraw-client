import { cloneData } from "../api.js";

// Reapply only user-edited fields. Revisions, generated images and review
// metadata always come from the server, never from an old editor snapshot.
const characterFields = ["name", "aliases", "baseFeatures", "appearance", "roleTag", "wardrobe", "voiceId", "voicePrompt", "auditionLine"];
const lookFields = ["label", "periodTag", "age", "baseAge", "identity", "outfitScene", "appearance", "deriveMode", "sourceLookId", "lockBaseRef", "styleId", "stylePinned"];
const equal = (a, b) => JSON.stringify(a) === JSON.stringify(b);

export function mergeStudioEdits(base, draft, latest, { typing = false } = {}) {
  if (!latest || base.id !== latest.id || draft.id !== base.id) throw new Error("角色已变更，请重新打开工作台");
  const result = cloneData(latest);
  function applyFields(before, after, target, keys) {
    for (const key of keys) {
      if (equal(before[key], after[key])) continue;
      if (!target) throw new Error("造型已被移除，请重新核对方案");
      if (!typing && !equal(target[key], before[key]) && !equal(target[key], after[key])) {
        throw new Error("「" + (target.label || target.name) + "」的同一字段已被修改，未覆盖新内容，请重新核对");
      }
      if (after[key] === undefined) delete target[key];
      else target[key] = after[key];
    }
  }
  applyFields(base, draft, result, characterFields);
  const byId = new Map((result.looks || []).map(l => [l.id, l]));
  const originals = new Map(base.looks.map(l => [l.id, l]));
  for (const look of draft.looks) {
    const before = originals.get(look.id);
    const target = byId.get(look.id);
    if (!before) {
      if (target) throw new Error("新增造型已存在，请重新核对方案");
      (result.looks ||= []).push(cloneData(look));
    } else {
      applyFields(before, look, target, lookFields);
      originals.delete(look.id);
    }
  }
  for (const [id, before] of originals) {
    if (!equal(before, byId.get(id))) throw new Error("造型已更新，未执行删除");
    result.looks = result.looks.filter(l => l.id !== id);
  }
  return result;
}
