import { api, el } from "../api.js";

export const voiceFilters = ["待设计音色", "无对白", "已设音色", "对白待核对"];

const voiced = item => !!(item?.voicePrompt?.trim() || item?.voiceId?.trim());

export function voiceState(evidence, character, look) {
  const ready = voiced(look) || voiced(character);
  if (evidence === "silent") return { key: "silent", label: "无对白", filter: "无对白", ready };
  if (evidence !== "spoken") return { key: "unknown", label: ready ? "已设音色 · 对白待核对" : "对白待核对", filter: "对白待核对", ready };
  return ready
    ? { key: "ready", label: "有对白 · 已设音色", filter: "已设音色", ready }
    : { key: "missing", label: "有对白 · 待设计音色", filter: "待设计音色", ready };
}

// Share a single local scan across all cards. Update the badge alone when
// it completes, so typing, open details and scroll positions are preserved.
export function dialogueIndex(request) {
  const scope = request?.text != null ? "当前画布稿件" : "关联章节的原文与改写稿";
  let states = request ? null : {};
  const done = request ? api("POST", "/api/asset-kits/dialogue-status", request)
    .then(res => { states = res?.statuses || {}; })
    .catch(() => { states = {}; }) : Promise.resolve();
  const get = (ch, look) => voiceState(states?.[ch.id], ch, look);
  function badge(ch, look, edit) {
    const mark = el(edit ? "button" : "span", edit ? {
      type: "button",
      onClick: e => { e.stopPropagation(); edit(); },
    } : {});
    function paint() {
      const s = get(ch, look);
      mark.className = "voice-status is-" + (states ? s.key : "checking");
      mark.textContent = states ? s.label : "核对对白…";
      const hint = s.key === "unknown" ? "缺少可核对的稿件或对白归属不明确"
        : s.key === "silent" ? "未识别到该角色的直接对白，旁白另计"
        : s.ready ? (voiced(look) ? "使用造型专属音色" : "使用角色音色") : "已有台词，请补充声音描述";
      mark.title = [scope, states ? hint : "正在核对", edit ? "点击打开角色音色设置" : ""].filter(Boolean).join(" · ");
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
