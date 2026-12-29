import { api, el } from "../api.js";

export const voiceFilters = ["待设计音色", "无对白", "已设音色", "对白待核对"];

const voiced = item => !!(item?.voicePrompt?.trim() || item?.voiceId?.trim());
const flaggedDialogue = item => Boolean(item?.hasDialogue || item?.dialogueFlag);

export function voiceState(evidence, character, look, { hasContext = true } = {}) {
  const ready = voiced(look) || voiced(character);
  if (evidence === "silent") return { key: "silent", label: "无对白", filter: "无对白", ready };
  if (evidence === "spoken") {
    return ready
      ? { key: "ready", label: "有对白 · 已设音色", filter: "已设音色", ready }
      : { key: "missing", label: "有对白 · 待设计音色", filter: "待设计音色", ready };
  }
  if (!hasContext && !flaggedDialogue(character) && !flaggedDialogue(look)) {
    if (ready) return { key: "ready", label: "已设音色", filter: "已设音色", ready };
    return { key: "none", label: "", filter: "", ready: false };
  }
  return { key: "unknown", label: ready ? "已设音色 · 对白待核对" : "对白待核对", filter: "对白待核对", ready };
}

// Share a single local scan across all cards. Update the badge alone when
// it completes, so typing, open details and scroll positions are preserved.
export function dialogueIndex(request) {
  const hasExplicitSource = Boolean(
    request && (
      request.text != null
      || String(request.dir || "").trim()
      || request.hasLinkedNovel
    )
  );
  const scope = request?.text != null ? "当前画布稿件" : "关联章节的原文与改写稿";
  let states = request ? null : {};
  let hasResolvedEvidence = hasExplicitSource;
  const done = request ? api("POST", "/api/asset-kits/dialogue-status", request)
    .then(res => {
      states = res?.statuses || {};
      const keys = Object.keys(states);
      hasResolvedEvidence = keys.length > 0 && (
        hasExplicitSource || Object.values(states).some(v => v === "spoken" || v === "silent")
      );
    })
    .catch(() => {
      states = {};
      hasResolvedEvidence = false;
    }) : Promise.resolve();
  const get = (ch, look) => voiceState(states?.[ch.id], ch, look, { hasContext: Boolean(request && hasResolvedEvidence) });
  function badge(ch, look, edit) {
    if (!request && !voiced(look) && !voiced(ch) && !flaggedDialogue(ch) && !flaggedDialogue(look)) {
      return null;
    }
    const mark = el(edit ? "button" : "span", edit ? {
      type: "button",
      onClick: e => { e.stopPropagation(); edit(); },
    } : {});
    function paint() {
      if (!states && !hasExplicitSource && !voiced(look) && !voiced(ch)) {
        mark.hidden = true;
        mark.className = "voice-status";
        mark.textContent = "";
        return;
      }
      const s = get(ch, look);
      if (s.key === "none") {
        mark.hidden = true;
        mark.className = "";
        mark.textContent = "";
        mark.title = "";
        return;
      }
      mark.hidden = false;
      mark.className = "voice-status is-" + (states ? s.key : "checking");
      mark.textContent = states ? s.label : "核对对白…";
      const hint = s.key === "unknown" ? "缺少可核对的稿件或对白归属不明确"
        : s.key === "silent" ? "未识别到该角色的直接对白，旁白另计"
        : s.ready ? (voiced(look) ? "使用造型专属音色" : "使用角色音色") : "已有台词，请补充声音描述";
      mark.title = [hasResolvedEvidence ? scope : "", states ? hint : "正在核对", edit ? "点击打开角色音色设置" : ""].filter(Boolean).join(" · ");
    }
    paint();
    if (!states) done.then(paint);
    return mark;
  }
  return { badge, get, done };
}

const byBible = new WeakMap();
export function scriptDialogue(bible, text) {
  const characters = (bible.characters || []).map(({ id, name, aliases }) => ({ id, name, aliases }));
  const cast = JSON.stringify(characters);
  const cached = byBible.get(bible);
  if (cached && cached.text === text && cached.cast === cast) return cached.index;
  const index = dialogueIndex(text?.trim() && characters.length ? { text, characters } : null);
  byBible.set(bible, { text, cast, index });
  return index;
}
