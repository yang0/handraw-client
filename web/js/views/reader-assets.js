import { api, el, inkFeedback, localImg, pulseAnchor, toast } from "../api.js";
import { openMediaLightbox } from "../lightbox.js";
import { chapterLooks, includedInChapter, isBaseModelLook } from "./asset-looks.js";

function indexAssets(kit, keys) {
  const names = new Map();
  for (const [items, label, color] of [
    [kit.characters, "角色", "#bd5135"],
    [kit.props, "道具", "#a17028"],
    [kit.scenes, "场景", "#377a70"],
  ]) {
    for (const item of items || []) {
      if (!item.name || (keys.length && !keys.some(k => includedInChapter(item, k)))) continue;
      const linked = keys.some(k => item.chapterKeys?.includes(k));
      const views = item.looks?.length
        ? chapterLooks(item, keys)
        : (item.variants?.length
          ? [item.variants.find(v => v.id === item.activeVariantId) || item.variants[0], ...item.variants.filter(v => v.id !== item.activeVariantId)].filter((v, i, a) => v && a.indexOf(v) === i)
          : [item]);
      const entry = { item, label, color, views };
      for (const raw of [item.name, ...(item.aliases || [])]) {
        const name = raw?.trim();
        if (!name || name === "null" || (name !== item.name && Array.from(name).length < 2)) continue;
        const rank = (name === item.name ? 2 : 0) + Number(linked);
        const prev = names.get(name);
        if (!prev || rank > prev.rank) names.set(name, { rank, entry });
        else if (prev.rank === rank && prev.entry !== entry) prev.entry = null;
      }
    }
  }
  return names;
}

// Collect proximity-weighted local context around a hovered mention (#738, #831):
// explicit scene cast line for this character > current block > immediate neighboring lines > scene header/desc.
// Generic across all genres (prose and scripts alike): prevents stray dialogue/flashback words
// from overriding the scene's cast definition, while still allowing explicit mid-scene costume/state changes.
export function localSceneContext(mark) {
  const blockSel = "p, .nsr-scene-desc, .nsr-cast-line, .nsr-shot-line, .nsr-tag-line, .nsr-dial-line, .nsr-action-line";
  const block = mark.closest(blockSel);
  if (!block) return { current: "", near: "", cast: "", scene: "" };
  const current = (block.textContent || "").trim();
  const mentionName = (mark.textContent || "").trim();
  const nearChunks = [];
  const castChunks = [];
  const sceneChunks = [];

  if (block.classList?.contains("nsr-cast-line")) {
    castChunks.push(current);
  }

  let prev = block.previousElementSibling;
  let steps = 0;
  let nearCount = 0;
  while (prev && steps < 120) {
    if (prev.matches?.("hr")) break;
    const cl = prev.classList;
    if (cl?.contains("nsr-scene-head") || cl?.contains("nsr-h")) {
      sceneChunks.unshift((prev.textContent || "").trim());
      break;
    }
    if (cl?.contains("nsr-cast-line")) {
      const txt = (prev.textContent || "").trim();
      if (!mentionName || txt.includes(mentionName)) castChunks.unshift(txt);
      else sceneChunks.unshift(txt);
    } else if (cl?.contains("nsr-scene-desc")) {
      sceneChunks.unshift((prev.textContent || "").trim());
    } else if (nearCount < 2 && prev.matches?.(blockSel)) {
      nearChunks.unshift((prev.textContent || "").trim());
      nearCount += 1;
    }
    prev = prev.previousElementSibling;
    steps += 1;
  }
  const next = block.nextElementSibling;
  if (next && next.matches?.(blockSel) && !next.classList?.contains("nsr-scene-head") && !next.matches?.("hr")) {
    nearChunks.push((next.textContent || "").trim());
  }
  return {
    current,
    near: nearChunks.join("\n"),
    cast: castChunks.join("\n"),
    scene: sceneChunks.join("\n"),
  };
}

// Generic removal/negation filter so phrases like "X已卸/脱下X/换下X" do not score positively for X.
function stripNegatedTerms(text) {
  return String(text || "")
    .replace(/[\u4e00-\u9fa5A-Za-z]{1,6}(?:已卸|卸下|卸去|脱下|脱去|换下|换掉|褪下|解下|不再穿)/g, " ")
    .replace(/(?:卸下|卸去|脱下|脱去|换下|换掉|褪下|解下|未穿|没穿|不穿)[\u4e00-\u9fa5A-Za-z]{1,6}/g, " ");
}

// Strip past-tense recollection clauses so flashbacks ("护宫时伤了好几处") do not trigger current-moment damage/outfit switches.
const PAST_RECALL_RE = /(?:那时|当时|彼时|当年|昔日|曾经|从前|以前|那晚|那夜|此前|先前|年幼时|小时候|幼时|[\u4e00-\u9fa5]{1,4}时)[^。！？；\n]{0,14}(?:伤|血|战损|穿着|披着|戴着|负伤|受伤|重伤)/g;
function stripPastRecall(text) {
  return String(text || "").replace(PAST_RECALL_RE, " ");
}

// Extract generic 2-char CJK bigrams and 3+ char words from any look's own label/period/appearance.
const STOP_BIGRAMS = new Set(["时期", "常态", "默认", "造型", "状态", "服饰", "穿着", "身穿", "外穿", "内穿", "配以", "神色", "神情", "气度", "身形", "中国", "古代", "现代", "背景", "人物", "角色", "男性", "女性", "少年", "少女", "青年", "苍白", "小脸", "单薄", "长发", "乌发", "乌黑"]);

function extractLookTerms(text) {
  const out = new Set();
  const s = String(text || "");
  for (const run of s.match(/[\u4e00-\u9fa5]{2,}/g) || []) {
    if (run.length === 2) {
      if (!STOP_BIGRAMS.has(run)) out.add(run);
    } else {
      for (let i = 0; i + 2 <= run.length; i++) {
        const bg = run.slice(i, i + 2);
        if (!STOP_BIGRAMS.has(bg)) out.add(bg);
      }
    }
  }
  for (const w of s.toLowerCase().match(/[a-z0-9]{3,}/g) || []) {
    out.add(w);
  }
  return out;
}

// Minimal genre-agnostic physical-damage indicator used only to disambiguate
// deriveMode="state_variant" looks when prose describes present injury/damage without repeating the exact label.
const GENERIC_DAMAGE_RE = /负伤|受伤|重伤|轻伤|战损|染血|溅血|血污|血迹|血痕|滴血|渗血|鲜血|流血|伤口|包扎|绷带|吐血|破损|撕裂|浑身是血|满身是血|狼狈|虚弱|中毒|淋雨|湿透|昏迷/;

// Explicit mid-scene costume or physical-state transition cues (#831).
const EXPLICIT_LOOK_SWITCH_RE = /换上|换了|换回|换穿|换下|换掉|脱下|脱去|褪下|卸下|卸去|卸甲|穿上|披上|罩上|套上|戴上|摘下|揭下|蒙面|易容|伪装|乔装|变装|变身|化形|染血|溅血|血污|浑身是血|满身是血|负伤|重伤|吐血|撕裂|破损|淋雨|湿透/;

export function hasExplicitLookSwitchCue(text) {
  return EXPLICIT_LOOK_SWITCH_RE.test(stripPastRecall(text));
}

// Score all candidate looks against a local context and return detailed scores (#831).
export function scoreViewsForContext(views, contextInput) {
  if (!Array.isArray(views) || views.length <= 1 || !contextInput) {
    return { bestIdx: 0, bestScore: 0, scores: Array.isArray(views) ? views.map(() => 0) : [] };
  }
  const ctxObj = typeof contextInput === "string"
    ? { current: contextInput, near: "", cast: "", scene: "" }
    : contextInput;
  const curClean = stripNegatedTerms(stripPastRecall(ctxObj.current));
  const curHasSwitch = EXPLICIT_LOOK_SWITCH_RE.test(curClean);
  const zones = [
    { text: stripNegatedTerms(ctxObj.cast), weight: curHasSwitch ? 1.5 : 3.8 },
    { text: curClean, weight: curHasSwitch ? 5.0 : 2.8 },
    { text: stripNegatedTerms(stripPastRecall(ctxObj.near)), weight: 1.1 },
    { text: stripNegatedTerms(ctxObj.scene), weight: 0.75 },
  ].filter(z => z.text && z.text.trim());
  if (!zones.length) {
    return { bestIdx: 0, bestScore: 0, scores: views.map(() => 0) };
  }

  const metaSets = views.map(v => extractLookTerms(`${v.label || ""} ${v.periodTag || ""} ${v.outfitScene || ""}`));
  const appSets = views.map(v => extractLookTerms(v.appearance || v.description || ""));
  const df = new Map();
  for (let i = 0; i < views.length; i++) {
    const union = new Set([...metaSets[i], ...appSets[i]]);
    for (const tok of union) df.set(tok, (df.get(tok) || 0) + 1);
  }
  const n = views.length;
  const idf = (tok) => Math.log(1 + n / (df.get(tok) || 1));

  const curDamage = GENERIC_DAMAGE_RE.test(curClean);
  const nearDamage = GENERIC_DAMAGE_RE.test(stripPastRecall(ctxObj.near || ""));

  const scores = new Array(views.length).fill(0);
  let bestIdx = 0;
  let bestScore = -Infinity;
  for (let i = 0; i < views.length; i++) {
    const v = views[i];
    let score = 0;
    const label = String(v.label || "").trim();
    const period = String(v.periodTag || "").trim();
    const isStateLook = v.deriveMode === "state_variant" || GENERIC_DAMAGE_RE.test(`${label} ${period}`);

    if (isStateLook) {
      if (curDamage) score += 18;
      else if (nearDamage) score += 8;
    }

    for (const z of zones) {
      const t = z.text;
      const tLower = t.toLowerCase();
      const w = z.weight;
      if (label.length >= 2 && t.includes(label)) score += 12 * w;
      if (period.length >= 2 && t.includes(period)) score += 6 * w;

      for (const tok of metaSets[i]) {
        if (df.get(tok) >= n) continue;
        if (t.includes(tok) || tLower.includes(tok)) {
          score += 2.5 * idf(tok) * w;
        }
      }
      for (const tok of appSets[i]) {
        if (metaSets[i].has(tok) || df.get(tok) >= n) continue;
        if (t.includes(tok) || tLower.includes(tok)) {
          score += 0.35 * idf(tok) * w;
        }
      }
    }
    scores[i] = score;
    if (score > bestScore) {
      bestScore = score;
      bestIdx = i;
    }
  }
  return { bestIdx: bestScore > 0 ? bestIdx : 0, bestScore: Math.max(0, bestScore), scores };
}

export function pickBestViewIndex(views, contextInput) {
  return scoreViewsForContext(views, contextInput).bestIdx;
}

// Stabilize automatic look guesses within each scene (#831):
// - Preserves all explicit [用户指定] bindings and genuine mid-scene costume/state transitions.
// - Eliminates noisy single-line A->B->A flickers caused by stray keywords in dialogue/flashbacks.
export function stabilizeSceneLookOccurrences(occurrences, views) {
  if (!Array.isArray(occurrences) || occurrences.length <= 1 || !Array.isArray(views) || views.length <= 1) {
    return occurrences;
  }
  const byScene = new Map();
  for (const occ of occurrences) {
    const sk = occ.loc?.scene || "intro";
    if (!byScene.has(sk)) byScene.set(sk, []);
    byScene.get(sk).push(occ);
  }

  for (const list of byScene.values()) {
    const scored = list.map((occ) => {
      const s = scoreViewsForContext(views, occ.ctx);
      const explicitCue = hasExplicitLookSwitchCue(occ.ctx?.current || "");
      const castScore = occ.ctx?.cast ? scoreViewsForContext(views, { current: occ.ctx.cast, near: "", cast: occ.ctx.cast, scene: "" }) : null;
      return { occ, s, explicitCue, castScore };
    });

    // Pick scene baseline: explicit whole-scene user binding > scene cast line > weighted majority.
    let baseIdx = 0;
    let wholeSceneBind = null;
    for (let i = list.length - 1; i >= 0; i--) {
      const o = list[i];
      if (o.binding?.lookId && !o.binding.anchor) {
        wholeSceneBind = o;
        break;
      }
    }
    if (wholeSceneBind) {
      const bi = views.indexOf(wholeSceneBind.look);
      if (bi >= 0) baseIdx = bi;
    } else {
      const withCast = scored.find((x) => x.castScore && x.castScore.bestScore > 0);
      if (withCast) {
        baseIdx = withCast.castScore.bestIdx;
      } else {
        const totals = new Array(views.length).fill(0);
        for (const x of scored) {
          totals[x.s.bestIdx] += Math.max(1, x.s.bestScore);
        }
        let topV = -1;
        for (let i = 0; i < totals.length; i++) {
          if (totals[i] > topV) { topV = totals[i]; baseIdx = i; }
        }
      }
    }

    // Forward pass with hysteresis: require an explicit switch cue or sustained strong run to change look.
    let curIdx = baseIdx;
    const chosen = new Array(scored.length);
    for (let i = 0; i < scored.length; i++) {
      const { occ, s, explicitCue } = scored[i];
      if (occ.binding?.lookId) {
        const bi = views.indexOf(occ.look);
        chosen[i] = bi >= 0 ? bi : curIdx;
        if (bi >= 0) curIdx = bi;
        continue;
      }
      const cand = s.bestIdx;
      if (cand === curIdx || s.bestScore <= 0) {
        chosen[i] = curIdx;
        continue;
      }
      const margin = (s.scores[cand] || 0) - (s.scores[curIdx] || 0);
      const sustained = i + 1 < scored.length
        && !scored[i + 1].occ.binding?.lookId
        && scored[i + 1].s.bestIdx === cand
        && ((scored[i + 1].s.scores[cand] || 0) - (scored[i + 1].s.scores[curIdx] || 0)) >= 4;
      if ((explicitCue && margin >= 4) || (sustained && margin >= 8)) {
        curIdx = cand;
        chosen[i] = cand;
      } else {
        chosen[i] = curIdx;
      }
    }

    // Second pass: absorb isolated automatic A -> B -> A bounces unless backed by explicit switch cues.
    for (let i = 1; i < scored.length - 1; i++) {
      if (scored[i].occ.binding?.lookId) continue;
      if (chosen[i - 1] === chosen[i + 1] && chosen[i] !== chosen[i - 1] && !scored[i].explicitCue) {
        chosen[i] = chosen[i - 1];
      }
    }

    for (let i = 0; i < scored.length; i++) {
      if (!scored[i].occ.binding?.lookId) {
        scored[i].occ.look = views[chosen[i]];
      }
    }
  }
  return occurrences;
}

function viewImagePath(item, view) {
  const ref = view?.refSpecs?.[0] || (view === item.looks?.[0] || item.variants ? item.refSpecs?.[0] : null);
  return ref?.path || ref?.localPath || "";
}

export function collectReaderMentions(scroll, kit, chapter, mode) {
  const keys = [chapter.key, ...(chapter.sourceChapters || [])].filter(Boolean);
  const names = indexAssets(kit, keys);
  const terms = [...names.keys()].filter(n => names.get(n).entry).sort((a, b) => b.length - a.length);
  if (!terms.length) return;
  const pattern = new RegExp(terms.map(n => n.replace(/[.*+?^$}{()|[\]\\]/g, "\\$&")).join("|"), "g");
  const originals = [];
  const seen = new Set();
  const locations = new WeakMap();

  for (const [column, prose] of scroll.querySelectorAll(".nsr-prose").entries()) {
    const adapted = mode === "adaptation" || (mode === "split" && column === 1);
    const lines = String((adapted ? chapter.adaptationText : chapter.original) || "").replace(/\r\n/g, "\n").trim().split("\n");
    const sceneTitle = /^(?:#{1,3}\s*)?(?:\d+-\d+\s|第?[一二三四五六七八九十百零〇\d]+场|场(?:景)?\s*[一二三四五六七八九十百零〇\d]+|场景[：:]|scene\s+\d+)/i;
    const hasHeadings = [...prose.querySelectorAll(".nsr-scene-head, .nsr-h")].some(h => sceneTitle.test(h.textContent.trim()));
    const blocks = new Map();
    const repeats = new Map();
    const headings = new Map();
    let scene = "intro";
    let scoped = false;
    let line = 0;
    for (const block of prose.children) {
      line = Number(block.dataset.sourceLine) || line + 1;
      if (block.matches("hr")) { scene = "intro"; scoped = false; continue; }
      const text = lines[line - 1]?.trim() || block.textContent.trim();
      if (block.matches(".nsr-scene-head, .nsr-h") ||
          (block.matches(".nsr-scene-desc") && !hasHeadings)) {
        const nth = (headings.get(text) || 0) + 1;
        headings.set(text, nth);
        scene = JSON.stringify([text, nth]);
        scoped = block.matches(".nsr-scene-desc") || sceneTitle.test(text);
      }
      // Identical lines and repeated names in one line must remain independent.
      const key = JSON.stringify([scene, text]);
      const nth = (repeats.get(key) || 0) + 1;
      repeats.set(key, nth);
      blocks.set(block, { scene, scoped, line, text, nth, mentions: new Map() });
    }
    const walker = document.createTreeWalker(prose, NodeFilter.SHOW_TEXT);
    const nodes = [];
    while (walker.nextNode()) nodes.push(walker.currentNode);
    for (const node of nodes) {
      let block = node.parentElement;
      while (block && block.parentElement !== prose) block = block.parentElement;
      const loc = blocks.get(block);
      const text = node.data;
      let offset = 0;
      const frag = document.createDocumentFragment();
      for (const match of text.matchAll(pattern)) {
        const name = match[0];
        const { item, color } = names.get(name).entry;
        const mark = el("span", { class: "nsr-mention", tabindex: seen.has(item) ? "-1" : "0" }, name);
        if (loc) loc.mentions.set(name, (loc.mentions.get(name) || 0) + 1);
        if (loc) locations.set(mark, {
          chapter: chapter.key || "", kitId: kit.id, characterId: item.id,
          adaptation: adapted ? chapter.adaptation || "" : "",
          path: adapted ? chapter.adaptationPath || "" : "",
          scene: loc.scene, line: loc.line, text: loc.text,
          anchor: JSON.stringify([loc.nth, name, loc.mentions.get(name)]),
          scoped: loc.scoped,
        });
        seen.add(item);
        mark.style.setProperty("--mark-color", color);
        mark.style.setProperty("--mark-bg", color + "20");
        frag.append(text.slice(offset, match.index), mark);
        offset = match.index + name.length;
      }
      if (!offset) continue;
      frag.append(text.slice(offset));
      const holder = el("span");
      holder.append(frag);
      originals.push([holder, node]);
      node.replaceWith(holder);
    }
  }

  return { originals, locations, names };
}

export function readerBinding(edits, loc) {
  if (!Array.isArray(edits)) return undefined;
  for (let i = edits.length - 1; i >= 0; i--) {
    const e = edits[i];
    if (
      e.chapter === loc.chapter && e.kitId === loc.kitId && e.characterId === loc.characterId &&
      (e.adaptation || "") === loc.adaptation && (e.path || "") === loc.path && e.scene === loc.scene &&
      (!e.anchor || (e.text === loc.text && e.anchor === loc.anchor))
    ) {
      return e;
    }
  }
  return undefined;
}

export function markReaderAssets(scroll, kit, chapter, projectDir, mode = "original") {
  const indexed = collectReaderMentions(scroll, kit, chapter, mode);
  if (!indexed) return;
  const { originals, locations, names } = indexed;
  const edits = chapter.readerLooks ||= [];
  if (chapter.readerLookError) toast("造型记录读取失败，暂时只显示自动匹配", { type: "warn" });
  let saving = false;
  let showTimer, hideTimer, card;
  function clearTimers() {
    clearTimeout(showTimer);
    clearTimeout(hideTimer);
  }
  function hide() {
    clearTimers();
    card?.remove();
    card = null;
  }
  function scheduleHide() {
    clearTimeout(hideTimer);
    hideTimer = setTimeout(hide, 180);
  }
  function show(mark) {
    clearTimers();
    card?.remove();
    const hit = names.get(mark.textContent);
    if (!hit?.entry) return;
    const { item, label, color, views: inferred } = hit.entry;
    const loc = locations.get(mark);
    const formal = label === "角色" ? (item.looks || []).filter(l => l.id && !isBaseModelLook(l)) : [];
    const canBind = projectDir && loc && formal.length && !chapter.readerLookError;
    const views = canBind ? [...new Set([...inferred.filter(l => formal.includes(l)), ...formal])] : inferred;
    const autoView = inferred[pickBestViewIndex(inferred, localSceneContext(mark))];
    const automatic = Math.max(0, views.indexOf(autoView));
    let binding = canBind ? readerBinding(edits, loc) : null;
    const indexOfBinding = () => {
      const idx = views.findIndex(v => v.id === binding?.lookId);
      return idx < 0 ? automatic : idx;
    };
    let activeIdx = indexOfBinding();
    const actions = el("div", { class: "nsr-look-actions" });
    async function bind(lookId, wholeScene = false) {
      if (saving) return toast("正在保存上一处造型，请稍后再试");
      saving = true;
      actions.textContent = "正在保存…";
      try {
        const { scoped, ...position } = loc;
        const res = await api("PUT", "/api/novel-studio/chapter/reader-look", {
          dir: projectDir, ...position, anchor: wholeScene && scoped ? "" : loc.anchor, lookId,
        });
        if (!res?.edit) throw new Error("未能确认造型关联");
        edits.push(res.edit);
        binding = res.edit;
        activeIdx = indexOfBinding();
        if (lookId) inkFeedback(wholeScene ? "已统一本场造型" : "已保存造型", { tone: "seal" });
        else pulseAnchor(null, "muted");
      } catch (e) {
        toast(e.message || "保存造型失败", { type: "error" });
      } finally {
        saving = false;
        if (card === box) renderActiveView();
      }
    }

    const metaEl = el("span");
    const contentEl = el("div", { class: "nsr-preview-content" });
    const pillRow = views.length > 1 || canBind
      ? el("div", { class: "nsr-preview-looks", role: "tablist", "aria-label": "切换本章造型" })
      : null;

    const box = el("aside", { class: "nsr-asset-preview", role: "dialog", "aria-label": item.name + " · 资产预览" },
      el("div", { class: "nsr-preview-head" },
        el("small", { style: { background: color } }, label),
        el("strong", null, item.name),
        metaEl
      ),
      pillRow,
      canBind ? actions : null,
      contentEl
    );

    function place() {
      if (card !== box) return;
      const r = mark.getBoundingClientRect();
      const { offsetWidth: w, offsetHeight: h } = box;
      box.style.left = Math.max(12, Math.min(innerWidth - w - 12, r.left + (r.width - w) / 2)) + "px";
      box.style.top = Math.max(12, r.bottom + h + 24 <= innerHeight ? r.bottom + 10 : r.top - h - 10) + "px";
    }

    function renderActiveView() {
      const view = views[activeIdx] || item;
      const path = viewImagePath(item, view);
      metaEl.textContent = [
        views.length > 1 ? `${activeIdx + 1}/${views.length}` : (view.label || item.roleTag),
        view.needsUpdate ? "待更新" : "",
      ].filter(Boolean).join(" · ");

      if (canBind) {
        const manual = Boolean(binding?.lookId);
        const stale = manual && !views.some(v => v.id === binding.lookId);
        const status = stale ? "原造型已失效" : manual ? (binding.anchor ? "此处已指定" : "本场已指定") : "自动匹配";
        actions.replaceChildren(el("small", null, status));
        if (loc.scoped) actions.append(el("button", {
          type: "button", class: "pc-link-btn", title: "统一此场景中该角色的所有称呼，覆盖本场已有指定",
          onClick: () => bind(view.id, true),
        }, "应用到本场"));
        if (manual) actions.append(el("button", {
          type: "button", class: "pc-link-btn", onClick: () => bind("", !binding.anchor),
        }, binding.anchor ? "此处恢复自动" : "本场恢复自动"));
      }
      if (pillRow) {
        pillRow.replaceChildren(...views.map((v, i) => {
          const hasImg = Boolean(viewImagePath(item, v));
          return el("button", {
            type: "button",
            title: canBind ? "点击将此处关联到该造型" : "预览造型",
            role: "tab",
            "aria-selected": String(i === activeIdx),
            class: "nsr-preview-look-pill" + (i === activeIdx ? " is-active" : "") + (hasImg ? "" : " is-text"),
            onClick: (e) => {
              e.stopPropagation();
              if (canBind) {
                if (binding?.lookId !== v.id) void bind(v.id);
              } else {
                activeIdx = i;
                renderActiveView();
              }
            },
          }, [v.label || `造型 ${i + 1}`, v.age].filter(Boolean).join(" · "));
        }));
      }

      contentEl.replaceChildren();
      const describe = () => {
        contentEl.replaceChildren(
          el("p", null, view.appearance || view.description || item.appearance || item.description || item.baseFeatures || "暂无文字设定")
        );
        place();
      };
      if (path) {
        const img = el("img", { alt: `${item.name}${view.label ? " · " + view.label : ""}` });
        img.onload = place;
        img.onerror = () => { img.remove(); describe(); };
        img.className = "nsr-preview-image";
        img.title = "点击放大查看（支持左右切换本章全部造型）";
        img.tabIndex = 0;
        const open = (event) => {
          event.preventDefault();
          event.stopPropagation();
          const gallery = views
            .map((v) => ({ path: viewImagePath(item, v), title: [item.name, v.label].filter(Boolean).join(" · ") }))
            .filter((g) => Boolean(g.path));
          const startIdx = Math.max(0, gallery.findIndex((g) => g.path === path));
          openMediaLightbox({ items: gallery.length ? gallery : [{ path, title: item.name || "资产预览" }], index: startIdx, title: item.name || "资产预览" });
        };
        img.addEventListener("click", open);
        img.addEventListener("keydown", event => { if (event.key === "Enter" || event.key === " ") open(event); });
        contentEl.append(img);
        img.src = localImg(path, 720);
        place();
      } else {
        describe();
      }
    }

    box.addEventListener("pointerenter", () => clearTimeout(hideTimer));
    box.addEventListener("pointerleave", scheduleHide);

    card = box;
    document.body.append(box);
    renderActiveView();
  }

  const controller = new AbortController();
  const { signal } = controller;
  for (const event of ["pointerover", "focusin", "click"]) {
    scroll.addEventListener(event, e => {
      const mark = e.target.closest(".nsr-mention");
      if (!mark) {
        if (event === "click") hide();
        return;
      }
      clearTimers();
      showTimer = setTimeout(() => show(mark), event === "pointerover" ? 120 : 0);
    }, { signal });
  }
  scroll.addEventListener("pointerout", e => {
    const mark = e.target.closest(".nsr-mention");
    if (!mark) return;
    if (card && card.contains(e.relatedTarget)) return;
    scheduleHide();
  }, { signal, capture: true });
  scroll.addEventListener("focusout", e => {
    if (card && card.contains(e.relatedTarget)) return;
    scheduleHide();
  }, { signal, capture: true });
  scroll.addEventListener("scroll", hide, { signal, capture: true });
  window.addEventListener("resize", hide, { signal });
  window.addEventListener("keydown", e => { if (e.key === "Escape") hide(); }, { signal });
  return () => {
    controller.abort();
    hide();
    for (const [holder, node] of originals) holder.replaceWith(node);
  };
}
