// Keep the spoken tracks aligned with scanNovelScript in novel_script_text.go.
// Only the spoken text is copied. The source retains labels for comic lettering.
const scriptMarker = /^\s*(?:##\s*(?:场|EP)\d|\d+-\d+\s+(?:日|夜|昼|傍晚|清晨)\s+(?:内|外)|[△▲]|[\[【](?:场景|画面|旁白|对白|台词|VO|SFX|音效词?|拟声词)[\]】]|(?:旁白|画面|对白|台词|SFX|音效词?|拟声词)\s*[:：])/im;
const cue = /^(?:[\[【](旁白|对白|台词|VO)[\]】]\s*[:：]?|(旁白|对白|台词)\s*[:：])\s*(.*)$/i;
const speech = /^([\p{L}\p{N}·_]{1,20})(?:[（(][^）)]*[）)])?\s*[:：]\s*(.+)$/u;
const silent = /^(人物|角色|场景|地点|时间|环境|镜头|动作|标题|道具|提示|字幕|转场|造型|人物设定|场次|画面|画面文字|连续性|SFX|音效词?|拟声词|OS)$/i;

export function isScriptLikeText(text) {
  return scriptMarker.test(text || "");
}

export function extractVoiceoverScript(text) {
  const out = [];
  for (const raw of String(text || "").split("\n")) {
    const line = raw.trim();
    if (line === "---HANDOFF---") break;
    const tag = line.match(cue);
    const body = tag ? tag[3].trim() : line;
    if (!body) continue;
    if (tag && /^(旁白|VO)$/i.test(tag[1] || tag[2])) {
      out.push(body);
      continue;
    }
    const dialogue = body.match(speech);
    if (dialogue) {
      if (!silent.test(dialogue[1])) out.push(dialogue[2].trim());
    } else if (tag) {
      out.push(body);
    }
  }
  return out.join("\n");
}

export function spokenLength(voiceover) {
  return voiceover.match(/[\p{L}\p{N}]/gu)?.length || 0;
}

export function draftLengthLabel(text, promo = false) {
  if (promo || isScriptLikeText(text)) {
    return "口播 " + spokenLength(extractVoiceoverScript(text)) + " 字";
  }
  return Array.from((text || "").trim()).length + " 字";
}
