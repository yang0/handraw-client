// Keep the spoken tracks aligned with scanNovelScript in novel_script_text.go.
// Only the spoken text is copied. The source retains labels for comic lettering.
const scriptMarker = /^\s*(?:##\s*(?:场|EP)\s*\d|\d+-\d+\s+\S+\s+(?:内|外|内外)(?:\s|$)|[△▲]|[\[【](?:场景|画面|旁白|对白|台词|VO|OS|SFX|音效词?|拟声词|画面文字|连续性|转场|字幕|闪回|切至)[\]】]|(?:旁白|画面|对白|台词|SFX|音效词?|拟声词)\s*[:：]|[^\s：:「“（(，。！？；、]{1,16}\s*OS\s*[:：])/im;
const cue = /^(?:[\[【](旁白|对白|台词|VO|OS)[\]】]\s*[:：]?|(旁白|对白|台词)\s*[:：])\s*(.*)$/i;
const triangleHeader = /^\d+-\d+\s+\S+\s+(?:内|外|内外)(?:\s|$)/;
const triangleOS = /^([\p{L}\p{N}·_]{1,16})\s*OS\s*[:：]\s*(.+)$/u;
const speech = /^([\p{L}\p{N}·_]{1,16})(?:[（(][^）)]*[）)])?\s*[:：]\s*(.+)$/u;
const silent = /^(人物|角色|场景|地点|时间|环境|镜头|动作|标题|道具|提示|字幕|转场|造型|人物设定|场次|画面|画面文字|连续性|SFX|音效词?|拟声词|OS)$/i;

export const REWRITE_FORMAT_META = Object.freeze({
  promo_script: {
    id: "promo_script",
    label: "推文剧本",
    hint: "推文剧本：逐镜锁画面 + 第一人称口播，分镜与配音逐字对齐",
    copyLabel: "📋 复制口播稿",
    copyTitle: "自动剥离场头、人物、场景、[画面] 与 [SFX]，复制纯配音口播稿",
  },
  script_md: {
    id: "script_md",
    label: "剧本(MD)",
    hint: "剧本(MD)：分场动作 + 对白/心声，分镜保留台词并自动匹配角色音色",
    copyLabel: "📋 复制台词稿",
    copyTitle: "提取本场对白、[VO] 与 [OS] 台词，自动跳过场头、动作与音效",
  },
  script_triangle: {
    id: "script_triangle",
    label: "片场(△▲)",
    hint: "片场(△▲)：中文片场三角格式，环境/动作/对白清晰分离，直接衔接分镜与配音",
    copyLabel: "📋 复制台词稿",
    copyTitle: "提取本场对白与角色 OS 心声，自动跳过场头、△/▲ 动作与【音效】",
  },
  prose: {
    id: "prose",
    label: "小说体",
    hint: "小说体：保留纯小说叙事，分镜由 AI 编排画面与台词，同样支持配音成片",
    copyLabel: "📋 复制口播稿",
    copyTitle: "复制正文内容",
  },
});

export function normalizeRewriteFormat(fmt) {
  const f = String(fmt || "").trim().toLowerCase();
  return Object.prototype.hasOwnProperty.call(REWRITE_FORMAT_META, f) ? f : "";
}

export function formatMeta(fmt) {
  return REWRITE_FORMAT_META[normalizeRewriteFormat(fmt)] || REWRITE_FORMAT_META.prose;
}

export function isScriptLikeText(text) {
  return scriptMarker.test(text || "");
}

export function detectDraftFormat(text, hint = "") {
  const raw = String(text || "").replace(/\r\n/g, "\n").trim();
  const normHint = normalizeRewriteFormat(hint);
  if (!raw) return normHint || "prose";
  let hasPromo = false;
  let hasTriangle = false;
  let hasScriptMD = false;
  let hasCastLine = false;
  let hasBracketCue = false;
  let dialogueCount = 0;
  for (const ln of raw.split("\n")) {
    const line = ln.trim();
    if (!line) continue;
    if (line === "---HANDOFF---") break;
    if (/^(?:[\[【](?:画面|旁白)[\]】]|(?:画面|旁白)\s*[:：])/.test(line)) {
      hasPromo = true;
      break;
    }
    if (/^[△▲]/.test(line) || /^【(?:音效|字幕|闪回|切至)】/.test(line) || triangleHeader.test(line) || triangleOS.test(line)) {
      hasTriangle = true;
    }
    if (/^##\s*(?:场|EP\s*\d)/i.test(line) || /^\[(?:VO|OS|画面文字|连续性|转场)\]/i.test(line)) {
      hasScriptMD = true;
    }
    if (/^(?:[\[【](?:对白|台词|SFX|音效词?|拟声词)[\]】]|(?:对白|台词|SFX|音效词?|拟声词)\s*[:：])/i.test(line)) {
      hasBracketCue = true;
    }
    if (/^人物\s*[:：]/.test(line)) {
      hasCastLine = true;
      continue;
    }
    const dlg = line.match(speech);
    if (dlg && !silent.test(dlg[1])) {
      dialogueCount++;
    }
  }
  if (hasPromo) return "promo_script";
  if (hasTriangle) return "script_triangle";
  if (hasScriptMD || (hasCastLine && dialogueCount >= 2)) return "script_md";
  if (hasBracketCue) return (normHint === "script_md" || normHint === "script_triangle") ? normHint : "promo_script";
  return normHint || "prose";
}

export function extractVoiceoverScript(text) {
  const out = [];
  let inCastBlock = false;
  for (const raw of String(text || "").replace(/\r\n/g, "\n").split("\n")) {
    const line = raw.trim();
    if (!line) {
      inCastBlock = false;
      continue;
    }
    if (line === "---HANDOFF---") break;
    if (/^#{1,3}\s+/.test(line) || triangleHeader.test(line) || /^---+$/.test(line)) {
      inCastBlock = false;
      continue;
    }
    if (/^人物\s*[:：]\s*$/.test(line)) {
      inCastBlock = true;
      continue;
    }
    if (/^(?:人物|场景)\s*[:：]/.test(line) || /^[\[【](?:场景|画面|SFX|音效词?|拟声词|画面文字|连续性|转场|字幕|闪回|切至)[\]】]/i.test(line) || /^[△▲]/.test(line)) {
      inCastBlock = false;
      continue;
    }
    if (inCastBlock) continue;

    const tag = line.match(cue);
    if (tag) {
      const kind = (tag[1] || tag[2] || "").toUpperCase();
      const body = (tag[3] || "").trim();
      if (!body) continue;
      if (kind === "旁白") {
        out.push(body);
        continue;
      }
      const d = body.match(speech);
      if (d && !silent.test(d[1])) {
        out.push(d[2].trim());
      } else {
        out.push(body);
      }
      continue;
    }

    const triOS = line.match(triangleOS);
    if (triOS && !silent.test(triOS[1])) {
      out.push(triOS[2].trim());
      continue;
    }

    const dialogue = line.match(speech);
    if (dialogue && !silent.test(dialogue[1])) {
      out.push(dialogue[2].trim());
    }
  }
  return out.join("\n");
}

export function spokenLength(voiceover) {
  return voiceover.match(/[\p{L}\p{N}]/gu)?.length || 0;
}

export function draftLengthLabel(text, formatOrPromo = false) {
  const raw = String(text || "").trim();
  const fmt = typeof formatOrPromo === "string" && formatOrPromo
    ? detectDraftFormat(raw, formatOrPromo)
    : (formatOrPromo === true ? "promo_script" : detectDraftFormat(raw));
  if (fmt === "promo_script") {
    return "口播 " + spokenLength(extractVoiceoverScript(raw)) + " 字";
  }
  const total = Array.from(raw).length;
  if (fmt === "script_md" || fmt === "script_triangle") {
    const spoken = spokenLength(extractVoiceoverScript(raw));
    return spoken > 0 ? `共 ${total} 字 · 台词 ${spoken} 字` : `共 ${total} 字`;
  }
  return total + " 字";
}
