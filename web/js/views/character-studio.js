import { characterVoiceEditor } from "./comic-sound.js";
import { mergeStudioEdits } from "./character-studio-edits.js";
import { api, clear, cloneData, closeModal, confirmModal, copyText, el, hasStackedModalOpen, inkFeedback, localImg, registerSaveShortcut, showModal, showStackedModal, toast } from "../api.js";
import { openMediaLightbox, previewInkIcon } from "../lightbox.js";
import { createTextModelPicker } from "../skills-ui.js";
import { renderCopilotMarkdown, renderInlineWordDiff } from "./article-diff.js";
import { isBaseModelLook } from "./asset-looks.js";
import { openReferencePickerModal } from "./ref-picker.js";
import { createLookStyleButton } from "./asset-style-picker.js";
import { createInkThinking, setElementSketchOverlay } from "./sketch-fx.js";

const CS_MODEL_KEY = "handraw.charStudio.aiModel.v1";
const CS_SKILLS_KEY = "handraw.charStudio.aiSkills.v1";
const CS_CHAT_PREFIX = "handraw.charStudio.chat.v1.";

export const FIELD_LABELS = {
  baseFeatures: "恒定骨相",
  appearance: "外貌与穿搭",
  roleTag: "角色身份",
  wardrobe: "常备衣橱",
  label: "造型名称",
  periodTag: "场合标签（兼容）",
  age: "年龄",
  baseAge: "基准年龄",
  identity: "造型专属身份",
  outfitScene: "着装场景",
  deriveMode: "派生策略",
  sourceLookId: "参考母版",
  lockBaseRef: "锁定参考母版",
  styleId: "画风编号",
};

const DERIVE_MODE_LABELS = {
  lock_face: "锁脸（按描述换装）",
  lock_outfit: "锁衣改头面（面具/头饰）",
  age_shift: "跨龄骨相演变",
  state_variant: "局部状态（战损/淋雨）",
  independent: "独立重绘（无参考）",
};

const QUICK_AI_CHIPS = [
  { label: "强化身份阶层", mode: "edit", prompt: "请结合该角色的身份定位（roleTag）与时代背景，强化面料精粗、功能剪裁、鞋履和体态眼神，避免降级成廉价粗布平民或文弱模板（保留原有素色/克制基调）。" },
  { label: "拉开同龄差异", mode: "edit", prompt: "请横向对比该角色的全部同龄造型，拉开服饰品类、领袖廓形、发式松紧与场合气质的明显区分，避免生成出来长得一样。" },
  { label: "修正年龄感", mode: "edit", prompt: "请精准校准当前目标造型的年龄感（肩宽、身形比例、面部骨相与成熟度），确保与目标年龄严丝合缝，同时保留核心五官辨识度。" },
  { label: "素色去冗饰", mode: "edit", prompt: "请保留高级剪裁和身份质感，但去掉原文未要求的多余花纹、撞色、繁复珠串或过度堆砌的装饰，保持色调克制耐看。" },
  { label: "补状态变体", mode: "edit", prompt: "请基于当前造型新增一套合适的状态变体（如负伤/战损/雨夜湿发等，设为 state_variant 并指向当前造型），保留同一张脸和原服装基础。" },
  { label: "诊断全部造型", mode: "advise", prompt: "请结合原文与时代设定，全面诊断该角色目前所有造型：1）哪些造型身份感不足或像路人模板；2）哪些同龄造型太像；3）年龄素模和参考关系是否合理。给出具体改进建议。" },
];

export function lookImagePath(lk) {
  return lk?.refSpecs?.[0]?.path || lk?.refSpecs?.[0]?.localPath || "";
}

/**
 * Pure helper: groups all base models FIRST (master depth 0 -> age bases depth 1),
 * followed cleanly by all formal looks (top-level formal depth 0 -> derived variants depth 1),
 * so base models never interleave with outfit looks while preserving parentLabel metadata.
 */
export function buildLookTreeOrder(looks = []) {
  const list = Array.isArray(looks) ? looks : [];
  if (!list.length) return [];
  const byId = new Map(list.map((l) => [l.id, l]));
  const isMaster = (l) => isBaseModelLook(l) && (l.baseRole === "master" || String(l.label || "").trim() === "基准素模");
  const makeNode = (node, depth) => {
    const pid = String(node.sourceLookId || "").trim();
    const parent = pid && pid !== node.id ? byId.get(pid) : null;
    const base = isBaseModelLook(node);
    const master = isMaster(node);
    return {
      look: node,
      depth: Math.min(depth, 2),
      isBase: base,
      isMasterBase: master,
      role: master ? "master" : (base ? "age" : "formal"),
      parentLabel: parent?.label || "",
      hasImg: Boolean(lookImagePath(node)),
      needsUpdate: Boolean(node.needsUpdate),
    };
  };

  const bases = list.filter((l) => isBaseModelLook(l));
  const formals = list.filter((l) => !isBaseModelLook(l));
  const out = [];

  // 1) Base models section: master first (depth 0), then age bases (depth 1 if master exists, else 0).
  const hasMaster = bases.some(isMaster);
  for (const lk of bases.filter(isMaster)) out.push(makeNode(lk, 0));
  for (const lk of bases.filter((l) => !isMaster(l))) out.push(makeNode(lk, hasMaster ? 1 : 0));

  // 2) Formal looks section: roots at depth 0, variants referencing another formal look nested underneath.
  const formalIds = new Set(formals.map((l) => l.id));
  const formalChildren = new Map();
  const formalRoots = [];
  for (const lk of formals) {
    const pid = String(lk.sourceLookId || "").trim();
    if (pid && pid !== lk.id && formalIds.has(pid)) {
      if (!formalChildren.has(pid)) formalChildren.set(pid, []);
      formalChildren.get(pid).push(lk);
    } else {
      formalRoots.push(lk);
    }
  }
  const visited = new Set();
  const walkFormal = (node, depth) => {
    if (visited.has(node.id)) return;
    visited.add(node.id);
    out.push(makeNode(node, depth));
    for (const ch of formalChildren.get(node.id) || []) {
      walkFormal(ch, depth + 1);
    }
  };
  for (const r of formalRoots) walkFormal(r, 0);
  for (const lk of formals) {
    if (!visited.has(lk.id)) walkFormal(lk, 0);
  }
  return out;
}

/**
 * Pure helper: recursively collects missing or needsUpdate parent looks (age base -> master base)
 * for any set of target look IDs, returning topological generation order.
 */
export function collectMissingDependencies(allLooks = [], targetLookIds = []) {
  const byId = new Map(allLooks.map((l) => [l.id, l]));
  const selectedIds = [...new Set(targetLookIds.filter((id) => byId.has(id)))];
  const selectedSet = new Set(selectedIds);
  const depSet = new Set();

  const walkParent = (id) => {
    const lk = byId.get(id);
    if (!lk) return;
    const pid = String(lk.sourceLookId || "").trim();
    if (!pid || pid === id || !byId.has(pid)) return;
    const parent = byId.get(pid);
    // Only auto-pull an upstream parent when it truly has NO image yet.
    // Never force-redraw an already-existing base model just because needsUpdate is set (#747).
    if (!lookImagePath(parent) && !selectedSet.has(pid)) {
      depSet.add(pid);
      walkParent(pid);
    }
  };
  for (const id of selectedIds) walkParent(id);

  // Also ensure any multi-age master base is pulled before an age base.
  const allIds = [...new Set([...depSet, ...selectedIds])];
  const allSet = new Set(allIds);
  const rank = (lk) => {
    if (isBaseModelLook(lk)) {
      return (lk.baseRole === "master" || String(lk.label || "").trim() === "基准素模") ? 0 : 1;
    }
    const p = byId.get(String(lk.sourceLookId || "").trim());
    return (p && !isBaseModelLook(p)) ? 3 : 2;
  };
  const ordered = allIds
    .map((id) => byId.get(id))
    .filter(Boolean)
    .sort((a, b) => rank(a) - rank(b));

  return {
    selected: selectedIds.map((id) => byId.get(id)).filter(Boolean),
    missingDeps: [...depSet].map((id) => byId.get(id)).filter(Boolean).sort((a, b) => rank(a) - rank(b)),
    ordered,
    generationIds: ordered.map((l) => l.id).filter((id) => allSet.has(id)),
  };
}

/**
 * Zero-latency local diagnostics for a character card.
 */
export function diagnoseCharacterLocally(item) {
  const issues = [];
  const looks = Array.isArray(item?.looks) ? item.looks : [];
  const formal = looks.filter((l) => !isBaseModelLook(l));
  const missingBases = looks.filter((l) => isBaseModelLook(l) && !lookImagePath(l));
  const missingFormal = formal.filter((l) => !lookImagePath(l));

  if (missingBases.length) {
    issues.push({
      level: "warn",
      text: `${missingBases.length} 张素模缺图（出图前会自动先补）`,
    });
  }
  if (missingFormal.length) {
    issues.push({
      level: "info",
      text: `${missingFormal.length} 套正式造型待出图`,
    });
  }

  const roleTxt = String(item?.roleTag || "").trim();
  const isLowClass = /贫民|平民|农夫|乞丐|苦力|仆役|杂役|丫鬟|小厮|流民|村童|樵夫/.test(roleTxt);
  if (roleTxt && !isLowClass) {
    const coarse = formal.filter((l) => /哑光粗布|素面布履|粗布麻衣/.test(String(l.appearance || "")));
    if (coarse.length) {
      issues.push({
        level: "warn",
        text: `${coarse.length} 套疑似误用粗布/布履模板`,
        fixLabel: "一键修正身份质感",
        fixPrompt: `「${roleTxt}」不是平民角色，请检查「${coarse.map((x) => x.label).join("、")}」中误用的粗布/布履等低阶层用词，在不破坏原有色调克制的前提下升级面料精粗、功能剪裁、鞋履和体态气场。`,
      });
    }
  }

  if (formal.length >= 2) {
    const unaged = formal.filter((l) => !String(l.age || "").trim() && !/\d+岁|[一二三四五六七八九十]+岁|幼年|童年|少年|少女|青年|中年|老年|晚年|成年/.test(`${l.label || ""} ${l.periodTag || ""}`));
    if (unaged.length && unaged.length < formal.length) {
      issues.push({
        level: "info",
        text: `${unaged.length} 套未标年龄`,
        fixLabel: "帮我补全年龄",
        fixPrompt: `请根据角色上下文和各造型描述，为未标年龄的造型（${unaged.map((x) => x.label).join("、")}）补全合理的 age 字段，注意不要编造未出现的年龄段。`,
      });
    }
    const bigramSet = (s) => {
      const out = new Set();
      for (const run of String(s || "").match(/[\u4e00-\u9fa5]{2,}/g) || []) {
        for (let i = 0; i + 2 <= run.length; i++) out.add(run.slice(i, i + 2));
      }
      return out;
    };
    for (let i = 0; i < formal.length; i++) {
      for (let j = i + 1; j < formal.length; j++) {
        const a = bigramSet(formal[i].appearance);
        const b = bigramSet(formal[j].appearance);
        if (a.size < 8 || b.size < 8) continue;
        let hit = 0;
        for (const t of a) if (b.has(t)) hit++;
        const sim = hit / Math.min(a.size, b.size);
        if (sim >= 0.72) {
          issues.push({
            level: "warn",
            text: `「${formal[i].label}」与「${formal[j].label}」描述高度相似`,
            fixLabel: "拉开两套差异",
            fixPrompt: `「${formal[i].label}」和「${formal[j].label}」目前外貌描述过于接近，请在不虚构无关换装的前提下，拉开两者在服饰品类/剪裁层次/发式松紧与场合气质上的区分。`,
          });
          i = formal.length;
          break;
        }
      }
    }
  }
  return issues;
}

const AK_BATCH_IMG_MODEL_KEY = "handraw.assetKit.batchImgModel.v1";

function closeDlg(dlg) {
  if (dlg && typeof dlg._closeSelf === "function") dlg._closeSelf();
  else closeModal();
}

/**
 * Shared single-step generation pre-flight review modal with recursive 3-tier dependency resolution.
 * Shows dependency order + quick model/resolution selector, then starts generation immediately on confirm.
 */
export function openGenerationReviewModal({ kit, item, lookIds, onConfirm }) {
  const allLooks = Array.isArray(item?.looks) && item.looks.length
    ? item.looks
    : [{ id: "look_1", label: "默认常态", appearance: item?.appearance || "", refSpecs: item?.refSpecs || [] }];
  const plan = collectMissingDependencies(allLooks, lookIds);
  const roleTagOf = (lk) => {
    if (isBaseModelLook(lk)) {
      return (lk.baseRole === "master" || String(lk.label || "").trim() === "基准素模") ? "全龄基准素模（正视图）" : "年龄素模（四视图）";
    }
    return "正式造型（三视图）";
  };

  let modelRef = "";
  try { modelRef = localStorage.getItem(AK_BATCH_IMG_MODEL_KEY) || ""; } catch {}
  let resolution = "1k";
  const modelSlot = el("div", { class: "ak-cs-review-model" }, el("span", { class: "muted", style: { fontSize: "11.5px" } }, "加载生图模型…"));
  const resSel = el("select", { class: "select select-sm", "aria-label": "清晰度", style: { height: "28px", fontSize: "11.5px" } },
    el("option", { value: "1k", selected: true }, "1K"),
    el("option", { value: "2k" }, "2K")
  );
  resSel.addEventListener("change", () => { resolution = resSel.value; });

  Promise.all([
    api("GET", "/api/models").catch(() => ({})),
    import("./create.js").catch(() => null),
  ]).then(([modRes, createMod]) => {
    clear(modelSlot);
    if (!modelRef) modelRef = modRes?.defaultModel || "";
    if (typeof createMod?.buildGroupedModelSelect === "function") {
      const sel = createMod.buildGroupedModelSelect(modRes, modelRef, { ariaLabel: "生图模型" });
      sel.addEventListener("change", () => {
        modelRef = sel.value;
        try { localStorage.setItem(AK_BATCH_IMG_MODEL_KEY, modelRef); } catch {}
      });
      modelSlot.append(sel);
    } else {
      modelSlot.append(el("span", { class: "muted", style: { fontSize: "11.5px" } }, modelRef || "默认生图模型"));
    }
  }).catch(() => {});

  const body = el("div", { class: "ak-ai-generation-review col" },
    el("p", { class: "ak-ai-review-lead" },
      plan.missingDeps.length
        ? "检测到缺失或待更新的父素模，已自动按三级锁头顺序排在前方，确保五官跨龄/换装一致。"
        : "所有前置素模已就绪，点击确认后直接开始生成。"
    ),
    el("div", { class: "ak-cs-review-opts" },
      el("label", { class: "row", style: { gap: "6px", alignItems: "center", flex: "1 1 200px", minWidth: 0 } },
        el("span", { class: "muted", style: { fontSize: "11.5px", whiteSpace: "nowrap" } }, "生图模型"),
        modelSlot
      ),
      el("label", { class: "row", style: { gap: "6px", alignItems: "center" } },
        el("span", { class: "muted", style: { fontSize: "11.5px", whiteSpace: "nowrap" } }, "清晰度"),
        resSel
      )
    ),
    plan.missingDeps.length ? el("section", { class: "ak-ai-review-section" },
      el("strong", null, `自动补齐前置素模 · ${plan.missingDeps.length} 张`),
      el("div", { class: "ak-ai-review-list" },
        ...plan.missingDeps.map((lk) => el("div", { class: "ak-ai-review-row is-dependency" },
          el("span", null, lk.label || "素模"),
          el("small", null, `${roleTagOf(lk)} · ${lk.needsUpdate ? "待更新" : "缺图"}`)
        ))
      )
    ) : null,
    el("section", { class: "ak-ai-review-section" },
      el("strong", null, `本次生成顺序（共 ${plan.ordered.length} 张）`),
      el("ol", { class: "ak-ai-review-order" },
        ...plan.ordered.map((lk) => el("li", null, `${lk.label || "默认常态"} — ${roleTagOf(lk)}`))
      )
    )
  );
  let dlg = null;
  dlg = showStackedModal("出图前检查", body, [
    el("button", { type: "button", class: "btn", onClick: () => closeDlg(dlg) }, "暂不出图"),
    el("button", {
      type: "button",
      class: "btn btn-primary",
      onClick: () => {
        closeDlg(dlg);
        onConfirm?.(plan.generationIds, {
          modelRef,
          resolution,
        });
      },
    }, `确认并生成 ${plan.ordered.length} 张`),
  ], { className: "ak-ai-generation-confirm" });
}

/**
 * Stacked Skill picker modal reusing GET /api/skills without clobbering the fullscreen Studio modal.
 */
async function openStackedSkillPicker({ selectedIds = [], onChange }) {
  const res = await api("GET", "/api/skills").catch(() => ({ items: [] }));
  const skills = (res?.items || []).filter((sk) => sk && sk.enabled !== false);
  const chosen = new Set(selectedIds);
  const searchIn = el("input", { class: "input", placeholder: "搜索已安装的 Skill…" });
  const listEl = el("div", { class: "col ak-cs-skill-list" });
  const paintList = () => {
    const q = searchIn.value.trim().toLowerCase();
    clear(listEl);
    const filtered = skills.filter((sk) => !q || `${sk.name || ""} ${sk.id || ""} ${sk.description || ""}`.toLowerCase().includes(q));
    if (!filtered.length) {
      listEl.appendChild(el("div", { class: "muted", style: { padding: "16px", textAlign: "center" } }, skills.length ? "没有匹配的 Skill" : "暂未安装可用 Skill，可在「插件 / Skill」中安装后使用。"));
      return;
    }
    filtered.forEach((sk) => {
      const cb = el("input", { type: "checkbox", checked: chosen.has(sk.id) });
      cb.addEventListener("change", () => {
        if (cb.checked) chosen.add(sk.id);
        else chosen.delete(sk.id);
      });
      listEl.appendChild(el("label", { class: "ak-cs-skill-row" },
        cb,
        el("span", { class: "col", style: { gap: "2px", minWidth: 0 } },
          el("strong", null, sk.name || sk.id),
          sk.description ? el("small", { class: "muted" }, sk.description) : null
        )
      ));
    });
  };
  searchIn.addEventListener("input", paintList);
  paintList();
  let skillDlg = null;
  skillDlg = showStackedModal("加载 AI 辅助 Skill", el("div", { class: "col", style: { gap: "10px", minWidth: "min(520px, 84vw)" } },
    el("p", { class: "muted", style: { margin: 0, fontSize: "12px" } }, "勾选的 Skill 指导规则会实时注入本角色的 AI 美术对话与改稿方案中（与文章 AI 助手共享同一 Skill 库）。"),
    searchIn,
    listEl
  ), [
    el("button", { type: "button", class: "btn btn-sm", onClick: () => { chosen.clear(); paintList(); } }, "清空"),
    el("button", { type: "button", class: "btn btn-sm", onClick: () => closeDlg(skillDlg) }, "取消"),
    el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => {
      const ids = [...chosen];
      const names = new Map(skills.map((s) => [s.id, s.name || s.id]));
      closeDlg(skillDlg);
      onChange?.(ids, names);
    } }, "应用 Skill"),
  ]);
}

function loadSavedChat(kitId, charId) {
  try {
    const raw = localStorage.getItem(`${CS_CHAT_PREFIX}${kitId}.${charId}`);
    const parsed = JSON.parse(raw || "[]");
    return Array.isArray(parsed) ? parsed.slice(-24) : [];
  } catch { return []; }
}

function saveChat(kitId, charId, turns) {
  try {
    localStorage.setItem(`${CS_CHAT_PREFIX}${kitId}.${charId}`, JSON.stringify((turns || []).slice(-24)));
  } catch {}
}

/**
 * Unified fullscreen Character Studio combining:
 * - Left: 3-tier base model & look hierarchy tree
 * - Center: Direct look editor (with prompt preview & lightbox) OR fullscreen compare grid OR profile editor
 * - Right (collapsible): Multi-turn + Skill-powered AI Art Director with editable word-level Diff & 1-step Undo
 */
export function openCharacterStudio({
  kit,
  item: initialItem,
  initialLookId = "",
  initialMode = "edit", // edit | compare | voice | profile
  initialOpenAI = true,
  stylesCatalog = [],
  lookDeriveModes = [],
  projectStyleId = "",
  chapterCatalog = [],
  initialChapterKey = "",
  onKitUpdated = () => {},
  onStartGenerate = () => {},
  onOpenBatchSelect = () => {},
  onOpenRescan = null,
  onDeleteItem = null,
  onSaveAsLook = null,
  onTransferItem = null,
  getGenerationState = () => "",
  registerSync = null,
}) {
  let curKit = kit;
  let item = cloneData(initialItem);
  const ensureLooks = () => {
    if (!Array.isArray(item.looks) || !item.looks.length) {
      item.looks = [{ id: "look_1", label: "默认常态", appearance: item.appearance || "", refSpecs: item.refSpecs || [] }];
    }
    return item.looks;
  };
  ensureLooks();

  let stageMode = initialMode || "edit"; // edit | compare | voice | profile
  let compareSubMode = "both"; // both | image | text
  let showBase = true;
  let aiOpen = initialOpenAI !== false;
  let activeLookId = initialLookId || item.activeLookId || item.looks[0].id;
  if (!item.looks.some((l) => l.id === activeLookId)) activeLookId = item.looks[0].id;
  const rawChapterEntries = [];
  for (const ch of Array.isArray(chapterCatalog) ? chapterCatalog : []) {
    const key = String(ch?.key || ch?.id || "").trim();
    if (key) rawChapterEntries.push([key, String(ch?.title || ch?.name || key).trim() || key]);
  }
  for (const lk of item.looks) {
    for (const key of [...(lk.chapterKeys || []), ...(lk.preferredChapters || []), ...(lk.sourceChapterKeys || []), ...(lk.chapters || [])]) {
      const clean = String(key || "").trim();
      if (clean && !rawChapterEntries.some(([k]) => k === clean)) {
        rawChapterEntries.push([clean, clean]);
      }
    }
  }
  const hasZeroSegKey = rawChapterEntries.some(([k]) => /::seg:0(?:\D|$)/i.test(k));
  const formatChapterSegmentLabel = (label, fallbackKey = "") => {
    const src = String(label || fallbackKey || "").trim();
    if (!src) return "";
    return src.replace(/(?:\.(?:md|txt|markdown))?::seg:(\d+)/gi, (_, d) => {
      const num = hasZeroSegKey ? Number(d) + 1 : (Number(d) === 0 ? 1 : Number(d));
      return ` · 第 ${num} 段`;
    });
  };
  const chapterOptionMap = new Map();
  for (const [key, rawTitle] of rawChapterEntries) {
    chapterOptionMap.set(key, formatChapterSegmentLabel(rawTitle, key));
  }
  let chapterKey = String(initialChapterKey || "").trim();
  if (chapterKey && !chapterOptionMap.has(chapterKey)) chapterKey = "";
  const lookChapterKeys = (lk) => [...(lk?.chapterKeys || []), ...(lk?.preferredChapters || []), ...(lk?.sourceChapterKeys || []), ...(lk?.chapters || [])].map(v => String(v || "").trim()).filter(Boolean);
  const matchesChapter = (lk) => {
    if (!chapterKey || isBaseModelLook(lk)) return true;
    const keys = lookChapterKeys(lk);
    return !keys.length || keys.includes(chapterKey);
  };
  const visibleLookNodes = () => buildLookTreeOrder(ensureLooks()).filter(node => matchesChapter(node.look));
  if (chapterKey && !matchesChapter(item.looks.find(l => l.id === activeLookId))) {
    const firstChapterLook = item.looks.find(matchesChapter);
    if (firstChapterLook) activeLookId = firstChapterLook.id;
  }

  let saveState = "saved"; // saved | dirty | saving | error
  let saveTimer = null;
  let undoSnapshot = null;
  let savedItem = cloneData(item);
  let pendingSave = null;
  let applying = false;
  const optimisticGen = new Map(); // lookId -> state
  const liveGen = new Map(); // lookId -> state
  const getLookGenState = (lookId) => liveGen.get(lookId) || optimisticGen.get(lookId) || getGenerationState(`character:${item.id}:${lookId}`) || "";
  const imageSigOf = (ch) => (ch?.looks || []).map((l) => `${l.id}|${lookImagePath(l)}|${l.needsUpdate ? 1 : 0}`).join(";");
  let lastImageSig = imageSigOf(item);
  let unregisterSync = null;

  const syncGenVisuals = () => {
    leftPane.querySelectorAll(".ak-tree-row[data-look-id]").forEach((row) => {
      const lid = row.dataset.lookId || "";
      const st = getLookGenState(lid);
      row.classList.toggle("is-generating", Boolean(st));
      let stateBadge = row.querySelector(".ak-tree-state");
      if (st) {
        if (!stateBadge) {
          const badges = row.querySelector(".ak-tree-badges");
          if (badges) {
            stateBadge = el("span", { class: "ak-tree-state is-gen" });
            badges.appendChild(stateBadge);
          }
        }
        if (stateBadge) {
          stateBadge.textContent = st === "排队中…" ? "排队" : "绘中";
          stateBadge.className = "ak-tree-state is-gen";
          stateBadge.title = st;
        }
      } else if (stateBadge?.classList.contains("is-gen")) {
        const lk = ensureLooks().find((x) => x.id === lid);
        if (lk?.needsUpdate) {
          stateBadge.textContent = "!";
          stateBadge.className = "ak-tree-state is-warn";
          stateBadge.title = "待更新";
        } else if (lk && lookImagePath(lk)) {
          stateBadge.textContent = "✓";
          stateBadge.className = "ak-tree-state is-ok";
          stateBadge.title = "已出图";
        } else {
          stateBadge.remove();
        }
      }
    });
    const activeLk = getActiveLook();
    const heroEl = centerPane.querySelector(".ak-cs-hero");
    if (heroEl && activeLk) {
      const hState = getLookGenState(activeLk.id);
      setElementSketchOverlay(heroEl, Boolean(hState), {
        title: hState === "排队中…" ? "排队等待绘制…" : "正在手绘定妆图…",
        stage: activeLk.label || "当前造型",
        compact: true,
      });
    }
    const genBtn = centerPane.querySelector(".ak-cs-gen-btn");
    if (genBtn && activeLk) {
      const gState = getLookGenState(activeLk.id);
      genBtn.disabled = Boolean(gState);
      if (gState) genBtn.textContent = `⏳ ${gState}`;
      else {
        const isBaseActive = isBaseModelLook(activeLk);
        const isMasterActive = isBaseActive && (activeLk.baseRole === "master" || String(activeLk.label || "").trim() === "基准素模");
        genBtn.textContent = isMasterActive ? "✨ 生成素模正视图" : (isBaseActive ? "✨ 生成素模四视图" : "✨ 重绘当前造型");
      }
    }
    centerPane.querySelectorAll(".ak-look-compare-card[data-look-id]").forEach((card) => {
      const lid = card.dataset.lookId || "";
      const cState = getLookGenState(lid);
      card.classList.toggle("is-generating", Boolean(cState));
      const media = card.querySelector(".ak-look-compare-image");
      if (media) {
        setElementSketchOverlay(media, Boolean(cState), {
          title: cState || "绘制中…",
          stage: "",
          compact: true,
        });
      }
    });
  };

  const syncFromHost = (nextKit, nextJob) => {
    if (nextKit && nextKit.id === curKit.id) curKit = nextKit;
    liveGen.clear();
    if (nextJob && nextJob.status === "running" && nextJob.kitId === curKit.id) {
      const prefix = `character:${item.id}:`;
      for (const k of [...(nextJob.activeLookKeys || []), ...(nextJob.activeKeys || [])]) {
        if (typeof k === "string" && k.startsWith(prefix)) {
          const lid = k.slice(prefix.length);
          liveGen.set(lid, "绘制中…");
          optimisticGen.delete(lid);
        }
      }
      for (const [k, v] of Object.entries(nextJob.pendingKeys || {})) {
        if (v && k.startsWith(prefix)) {
          const lid = k.slice(prefix.length);
          if (!liveGen.has(lid)) liveGen.set(lid, "排队中…");
          optimisticGen.delete(lid);
        }
      }
    } else if (nextJob && (nextJob.status === "done" || nextJob.status === "error" || nextJob.status === "stopped")) {
      optimisticGen.clear();
    }

    const hostChar = (curKit?.characters || []).find((c) => c.id === item.id);
    if (hostChar) {
      const nextSig = imageSigOf(hostChar);
      if (nextSig !== lastImageSig) {
        // Take the complete image revision, including history and version flags.
        // A save in flight will reconcile with its own response instead.
        if (!pendingSave && hostChar.assetRevision === savedItem.assetRevision) {
          try {
            item = mergeStudioEdits(savedItem, item, hostChar);
            savedItem = cloneData(hostChar);
            lastImageSig = nextSig;
          } catch {
            // Leave the draft intact. The next write still checks server revisions.
            return;
          }
        }
        const activeTag = document.activeElement?.tagName;
        const isTyping = activeTag === "INPUT" || activeTag === "TEXTAREA";
        renderLeft();
        if (!isTyping && stageMode !== "voice") renderCenter();
      }
    }
    syncGenVisuals();
  };

  // AI assistant state (persisted per character)
  let aiMode = "edit"; // edit | advise
  let aiUseNovel = true;
  let aiBusy = false;
  let aiModelRef = (() => { try { return localStorage.getItem(CS_MODEL_KEY) || ""; } catch { return ""; } })();
  let aiSkillIds = (() => { try { return JSON.parse(localStorage.getItem(CS_SKILLS_KEY) || "[]") || []; } catch { return []; } })();
  if (!Array.isArray(aiSkillIds)) aiSkillIds = [];
  let skillNameMap = new Map();
  let modelRes = null;
  let turns = loadSavedChat(curKit.id, item.id);
  let proposal = null; // { changes, newLooks, reply }
  let draftInput = "";

  const root = el("div", { class: "ak-cs-shell" });
  const topbar = el("header", { class: "ak-cs-topbar" });
  const workspace = el("div", { class: "ak-cs-workspace" });
  const leftPane = el("aside", { class: "ak-cs-left" });
  const centerPane = el("main", { class: "ak-cs-center" });
  const rightPane = el("aside", { class: "ak-cs-right" });
  workspace.append(leftPane, centerPane, rightPane);
  root.append(topbar, workspace);

  const getActiveLook = () => ensureLooks().find((l) => l.id === activeLookId) || item.looks[0];
  const deriveShort = (dm) => (lookDeriveModes.find((m) => m.key === dm)?.short || "");

  const writeCharacter = async (nextChar, msg, allowMerge) => {
    const atStart = cloneData(item);
    const path = "/api/asset-kits/" + encodeURIComponent(curKit.id);
    const post = character => api("POST", path + "/items", { kind: "character", character });
    saveState = "saving";
    updateSaveBadge();
    try {
      let res;
      try {
        res = await post(nextChar);
      } catch (e) {
        if (!allowMerge || !e.message?.includes("资产已更新")) throw e;
        const latest = await api("GET", path);
        const fresh = latest.kit?.characters?.find(c => c.id === item.id);
        // One retry only, with field conflict checks and the server's revision.
        res = await post(mergeStudioEdits(savedItem, nextChar, fresh));
      }
      const fresh = res?.kit?.characters?.find(c => c.id === item.id);
      if (!fresh) throw new Error("未能确认角色已保存");
      const typed = saveState === "dirty";
      item = typed ? mergeStudioEdits(atStart, item, fresh, { typing: true }) : cloneData(fresh);
      savedItem = cloneData(fresh);
      curKit = { ...curKit, ...res.kit };
      lastImageSig = imageSigOf(fresh);
      if (!ensureLooks().some(l => l.id === activeLookId)) activeLookId = item.activeLookId || item.looks[0].id;
      saveState = typed ? "dirty" : "saved";
      updateSaveBadge();
      onKitUpdated(curKit, fresh);
      if (msg) toast(msg);
      return true;
    } catch (e) {
      saveState = "error";
      updateSaveBadge();
      toast(e?.message || "保存失败", { type: "error" });
      return false;
    }
  };

  const persistCharacter = (nextChar, msg = "", allowMerge = false) => {
    if (pendingSave) {
      toast("正在保存，请稍后重试");
      return Promise.resolve(false);
    }
    clearTimeout(saveTimer);
    pendingSave = writeCharacter(nextChar, msg, allowMerge).finally(() => { pendingSave = null; });
    return pendingSave;
  };

  let saveBadgeEl = null;
  const updateSaveBadge = () => {
    if (!saveBadgeEl) return;
    const map = {
      saved: ["✓ 已保存", "is-saved"],
      dirty: ["● 未保存", "is-dirty"],
      saving: ["⏳ 保存中…", "is-saving"],
      error: ["! 保存失败", "is-error"],
    };
    const [txt, cls] = map[saveState] || map.saved;
    saveBadgeEl.textContent = txt;
    saveBadgeEl.className = `ak-cs-save-badge ${cls}`;
  };

  const scheduleSave = () => {
    saveState = "dirty";
    updateSaveBadge();
    clearTimeout(saveTimer);
    saveTimer = setTimeout(() => { void flushSave(); }, 650);
  };

  const flushSave = async () => {
    clearTimeout(saveTimer);
    while (pendingSave || saveState === "dirty" || saveState === "error") {
      if (!await (pendingSave || persistCharacter(cloneData(item), "", true))) return false;
    }
    return true;
  };

  const openLightbox = (targetPath) => {
    const gallery = [];
    for (const lk of ensureLooks()) {
      for (const sp of lk.refSpecs || []) {
        const p = sp?.path || sp?.localPath || "";
        if (p) gallery.push({ path: p, title: `${item.name || "角色"} · ${lk.label || "默认常态"}` });
      }
    }
    if (!gallery.length) return;
    const idx = Math.max(0, gallery.findIndex((g) => g.path === targetPath));
    openMediaLightbox({ items: gallery, index: idx, title: `${item.name || "角色"} · 造型图集` });
  };

  const triggerSingleGenerate = async (targetLookIds) => {
    if (!await flushSave()) return;
    openGenerationReviewModal({
      kit: curKit,
      item,
      lookIds: targetLookIds,
      onConfirm: (genIds, opts) => {
        genIds.forEach((lid, i) => optimisticGen.set(lid, i === 0 ? "绘制中…" : "排队中…"));
        syncGenVisuals();
        onStartGenerate(curKit, item, genIds, opts);
      },
    });
  };

  const openPromptPreview = async (lk, btnEl = null) => {
    if (!await flushSave()) return;
    const origTxt = btnEl?.textContent || "";
    if (btnEl) { btnEl.disabled = true; btnEl.textContent = "⏳ 预览中…"; }
    const src = item.looks.find((x) => x.id === lk.sourceLookId);
    const baseRef = lookImagePath(src);
    try {
      const isBasePrev = isBaseModelLook(lk);
      const isMasterPrev = isBasePrev && (lk.baseRole === "master" || String(lk.label || "").trim() === "基准素模");
      const prev = await api("POST", "/api/canvas/novel/asset-image", {
        kind: "character",
        id: item.id,
        name: item.name,
        roleTag: item.roleTag || "",
        baseFeatures: item.baseFeatures || "",
        lookId: lk.id,
        lookLabel: lk.label || "",
        periodTag: lk.periodTag || "",
        age: lk.age || "",
        baseAge: lk.baseAge || "",
        baseRole: lk.baseRole || "",
        identity: lk.identity || "",
        outfitScene: lk.outfitScene || "",
        isBaseModel: Boolean(isBaseModelLook(lk)),
        deriveMode: lk.deriveMode || "lock_face",
        lockBaseRef: Boolean(lk.lockBaseRef && baseRef),
        baseRefPath: baseRef,
        eraSpec: curKit.eraSpec || "",
        worldSummary: curKit.summary || "",
        description: lk.appearance || item.appearance || "",
        style: lk.styleId || projectStyleId || curKit.defaultStyleId || "",
        layout: isMasterPrev ? "" : "IP-002",
        ratio: "16:9",
        previewOnly: true,
      });
      const body = el("div", { class: "col", style: { gap: "10px", minWidth: "min(620px, 84vw)" } },
        el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap", fontSize: "12px" } },
          el("span", { class: "ak-cs-pill" }, `版式：${prev.layout || (isMasterPrev ? "全龄正视图合排" : (isBasePrev ? "四视图（正面/左侧/背面/右侧）" : "纯视觉"))}`),
          el("span", { class: "ak-cs-pill" }, `派生：${DERIVE_MODE_LABELS[prev.deriveMode] || prev.deriveMode || "独立"}`),
          el("span", { class: "ak-cs-pill" }, prev.lockBaseRef ? "已锁定父参考图" : "不使用父参考图")
        ),
        prev.baseRefPath ? el("div", { class: "row", style: { gap: "10px", alignItems: "center", padding: "8px", borderRadius: "10px", background: "#f4eadb" } },
          el("img", { src: localImg(prev.baseRefPath, 240), style: { width: "92px", height: "54px", objectFit: "contain", borderRadius: "6px", background: "#fff" } }),
          el("small", { class: "muted" }, `参考母版：${src?.label || prev.baseRefPath}`)
        ) : null,
        el("pre", { class: "ak-cs-prompt-pre" }, prev.theme || "（无提示词）")
      );
      let prevDlg = null;
      prevDlg = showStackedModal(`生图提示词预览 · ${lk.label || "默认常态"}`, body, [
        el("button", { type: "button", class: "btn btn-sm", onClick: () => copyText(prev.theme || "").then(() => inkFeedback("已复制提示词", { icon: "copy" })).catch(() => toast("复制失败", { type: "error" })) }, "复制提示词"),
        el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => closeDlg(prevDlg) }, "关闭"),
      ]);
    } catch (e) {
      toast(e?.message || "预览提示词失败", { type: "error" });
    } finally {
      if (btnEl) { btnEl.disabled = false; btnEl.textContent = origTxt || "👁 预览提示词"; }
    }
  };

  const renderTopbar = () => {
    clear(topbar);
    saveBadgeEl = el("span", { class: "ak-cs-save-badge" });
    updateSaveBadge();
    const modeSeg = el("div", { class: "ak-lc-seg", role: "group", "aria-label": "工作台视图" },
      ...[["edit", "◫ 单造型精修"], ["compare", "▦ 全部对比"], ["voice", "音色设置"]].map(([k, lbl]) => el("button", {
        type: "button",
        class: "ak-lc-seg-btn" + (stageMode === k ? " is-active" : ""),
        onClick: () => { stageMode = k; renderTopbar(); renderLeft(); renderCenter(); },
      }, lbl))
    );
    topbar.append(
      el("div", { class: "ak-lc-title-group" },
        el("span", { class: "ak-lc-eyebrow" }, "角色工作台"),
        el("h2", { class: "ak-lc-title" }, item.name || "未命名角色"),
        item.roleTag ? el("span", { class: "ak-lc-role" }, item.roleTag) : null,
        saveBadgeEl
      ),
      modeSeg,
      el("div", { class: "ak-lc-actions" },
        undoSnapshot ? el("button", {
          type: "button",
          class: "btn btn-sm",
          title: "撤销上一次 AI 采纳的修改",
          onClick: async () => {
            if (!await flushSave() || !undoSnapshot) return;
            try {
              const snap = mergeStudioEdits(undoSnapshot.after, undoSnapshot.before, item);
              if (await persistCharacter(snap, "↶ 已撤销上次 AI 修改")) {
                undoSnapshot = null;
                renderAll();
              }
            } catch (e) { toast(e.message, { type: "error" }); }
          },
        }, "↶ 撤销 AI 修改") : null,
        el("button", {
          type: "button",
          class: "btn btn-sm ak-lc-toggle" + (aiOpen ? " is-active" : ""),
          onClick: () => { aiOpen = !aiOpen; workspace.classList.toggle("is-ai-collapsed", !aiOpen); renderTopbar(); },
        }, aiOpen ? "收起 AI 助手" : "✦ AI 助手"),
        el("button", {
          type: "button",
          class: "btn btn-sm ak-lc-close",
          onClick: async () => { if (await flushSave()) closeModal(); },
        }, "✕ 关闭")
      )
    );
  };

  const renderLeft = () => {
    clear(leftPane);
    const tree = visibleLookNodes();
    const hasBase = tree.some((t) => t.isBase);
    const visible = showBase ? tree : tree.filter((t) => !t.isBase);
    const chapterOptions = [el("option", { value: "" }, "全部章节")];
    for (const [key, title] of chapterOptionMap) {
      chapterOptions.push(el("option", { value: key, selected: key === chapterKey }, formatChapterSegmentLabel(title, key)));
    }
    const chapterSelect = chapterOptionMap.size ? el("select", {
      class: "select select-sm ak-cs-chapter-select",
      value: chapterKey,
      "aria-label": "按章节选择造型",
      title: "只显示该章节关联的造型，全局造型仍会保留",
      onChange: (e) => {
        chapterKey = String(e.target.value || "").trim();
        const next = visibleLookNodes();
        if (next.length && !next.some(node => node.look.id === activeLookId)) activeLookId = next[0].look.id;
        renderTopbar(); renderLeft(); renderCenter(); renderRight();
      },
    }, chapterOptions) : null;
    const active = getActiveLook();
    const canDeleteLook = (node) => !node.isBase && node.look.id !== item.activeLookId && item.looks.filter((l) => !isBaseModelLook(l)).length > 1;
    const deleteLook = async (lk) => {
      if (!lk || !canDeleteLook({ look: lk, isBase: isBaseModelLook(lk) })) return;
      if (!await confirmModal({ title: "删除造型", message: `确定删除「${lk.label || "未命名造型"}」吗？删除后无法恢复。`, tone: "danger" })) return;
      const copy = cloneData(item);
      copy.looks = (copy.looks || []).filter((x) => x.id !== lk.id);
      const next = copy.looks.find((x) => x.id === activeLookId) || copy.looks.find((x) => !isBaseModelLook(x)) || copy.looks[0];
      if (await persistCharacter(copy, `✓ 已删除造型「${lk.label || "未命名造型"}」`)) {
        activeLookId = next?.id || "";
        stageMode = "edit";
        renderAll();
      }
    };

    const baseNodes = visible.filter((n) => n.isBase);
    const formalNodes = visible.filter((n) => !n.isBase);
    const renderTreeBtn = (node) => {
      const lk = node.look;
      const img = lookImagePath(lk);
      const isAct = stageMode !== "profile" && stageMode !== "voice" && lk.id === activeLookId;
      const isDefault = !node.isBase && lk.id === item.activeLookId;
      const badgeTxt = node.isMasterBase ? "全龄" : (node.isBase ? "素模" : (isDefault ? "默认" : deriveShort(lk.deriveMode)));
      const genSt = getLookGenState(lk.id);
      return el("button", {
        type: "button",
        "data-look-id": lk.id,
        class: "ak-tree-row" + (isAct ? " is-active" : "") + (node.isBase ? " is-base" : "") + (node.isMasterBase ? " is-master" : "") + (genSt ? " is-generating" : ""),
        style: { "--tree-depth": String(node.depth) },
        title: node.parentLabel ? `${lk.label}（参考：${node.parentLabel}）` : (lk.label || "默认常态"),
        onClick: () => {
          activeLookId = lk.id;
          if (stageMode === "profile" || stageMode === "voice") stageMode = "edit";
          renderTopbar(); renderLeft(); renderCenter(); renderRight();
        },
      },
        node.depth > 0 ? el("span", { class: "ak-tree-branch", "aria-hidden": "true" }) : null,
        img
          ? el("img", { class: "ak-tree-thumb", src: localImg(img, 120), alt: lk.label || "" })
          : el("span", { class: "ak-tree-dot" + (node.needsUpdate ? " is-warn" : "") }),
        el("span", { class: "ak-tree-name" }, lk.label || "默认常态"),
        canDeleteLook(node) ? el("span", {
          class: "ak-tree-delete",
          role: "button",
          tabindex: "0",
          title: "删除造型",
          "aria-label": `删除造型 ${lk.label || "未命名造型"}`,
          onClick: (e) => { e.stopPropagation(); void deleteLook(lk); },
          onKeyDown: (e) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); e.stopPropagation(); void deleteLook(lk); } },
        }, "×") : null,
        el("span", { class: "ak-tree-badges" },
          badgeTxt ? el("span", { class: "ak-tree-pill" + (isDefault ? " is-default" : "") + (node.isBase ? " is-base" : "") }, badgeTxt) : null,
          genSt
            ? el("span", { class: "ak-tree-state is-gen", title: genSt }, genSt === "排队中…" ? "排队" : "绘中")
            : (node.needsUpdate ? el("span", { class: "ak-tree-state is-warn", title: "待更新" }, "!") : (node.hasImg ? el("span", { class: "ak-tree-state is-ok", title: "已出图" }, "✓") : null))
        )
      );
    };

    leftPane.append(
      el("div", { class: "ak-cs-pane-head" },
        el("strong", null, `造型列表 (${visible.length})`),
        chapterSelect,
        hasBase ? el("button", {
          type: "button",
          class: "pc-link-btn",
          style: { fontSize: "11.5px" },
          onClick: () => { showBase = !showBase; renderLeft(); if (stageMode === "compare") renderCenter(); },
        }, showBase ? "隐藏素模" : "显示素模") : null
      ),
      el("div", { class: "ak-cs-tree" },
        baseNodes.length ? el("div", { class: "ak-tree-group-label" }, `素模基准 · ${baseNodes.length}`) : null,
        ...baseNodes.map(renderTreeBtn),
        (baseNodes.length && formalNodes.length) ? el("div", { class: "ak-tree-group-label is-second" }, `正式造型 · ${formalNodes.length}`) : null,
        ...formalNodes.map(renderTreeBtn),
        (!visible.length && chapterKey) ? el("div", { class: "muted ak-cs-chapter-empty" }, `「${formatChapterSegmentLabel(chapterOptionMap.get(chapterKey), chapterKey)}」没有专属造型，已保留全局造型供继续编辑。`) : null
      ),
      el("div", { class: "ak-cs-left-actions" },
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: async () => {
            const copy = cloneData(item);
            const newId = `look_${Date.now()}`;
            copy.looks.push({
              id: newId,
              label: `新造型 ${copy.looks.filter((l) => !isBaseModelLook(l)).length + 1}`,
              age: active?.age || "",
              deriveMode: "lock_face",
              sourceLookId: "",
              lockBaseRef: true,
              styleId: "",
              appearance: "",
              refSpecs: [],
            });
            if (await persistCharacter(copy, "✓ 已新增空白造型")) {
              activeLookId = newId;
              stageMode = "edit";
              renderAll();
            }
          },
        }, "+ 新增造型"),
        (!isBaseModelLook(active) && active.id !== item.activeLookId && item.looks.filter((l) => !isBaseModelLook(l)).length > 1)
          ? el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: async () => {
                const copy = cloneData(item);
                copy.activeLookId = active.id;
                copy.appearance = active.appearance || "";
                if (active.refSpecs?.length) copy.refSpecs = active.refSpecs;
                if (await persistCharacter(copy, `✓ 已将「${active.label}」设为默认`)) renderAll();
              },
            }, "设为默认")
          : null
      ),
      el("div", { class: "ak-cs-left-divider" }),
      el("button", {
        type: "button",
        class: "ak-tree-row ak-cs-profile-btn" + (stageMode === "profile" ? " is-active" : ""),
        onClick: () => { stageMode = "profile"; renderTopbar(); renderLeft(); renderCenter(); },
      },
        el("span", { class: "ak-tree-name" }, "角色档案（身份 / 骨相）"),
        el("span", { class: "muted", style: { fontSize: "11px" } }, "→")
      )
    );
  };

  const renderCenterEdit = () => {
    const lk = getActiveLook();
    const img = lookImagePath(lk);
    const isBase = isBaseModelLook(lk);
    const isMaster = isBase && (lk.baseRole === "master" || String(lk.label || "").trim() === "基准素模");
    const otherLooks = ensureLooks().filter((x) => x.id !== lk.id);

    const uploadIn = el("input", { type: "file", accept: "image/*", class: "hidden" });
    uploadIn.addEventListener("change", async () => {
      const f = uploadIn.files?.[0];
      if (!f) return;
      const reader = new FileReader();
      reader.onload = async () => {
        const copy = cloneData(item);
        const target = copy.looks.find((x) => x.id === lk.id);
        if (!target) return;
        target.refSpecs = [{ path: String(reader.result || ""), role: "角色长相", label: item.name, note: target.appearance }];
        target.needsUpdate = false;
        if (copy.activeLookId === target.id) copy.refSpecs = target.refSpecs;
        if (await persistCharacter(copy, "✓ 已上传定妆图")) renderAll();
      };
      reader.readAsDataURL(f);
    });

    const heroBox = img
      ? el("div", { class: "ak-cs-hero", onClick: () => openLightbox(img), title: "点击全屏放大翻页" },
          el("img", { src: localImg(img, 1080), alt: `${item.name} · ${lk.label || ""}` }),
          el("span", { class: "ak-lc-zoom-hint", "aria-hidden": "true" }, "⤢ 放大翻页")
        )
      : el("div", { class: "ak-cs-hero is-empty" },
          el("strong", null, isMaster ? "待生成 · 全龄基准正视图" : (isBase ? "待生成 · 年龄素模四视图" : "暂无定妆图")),
          el("small", { class: "muted" }, isMaster ? "全龄素模严禁三/四视图，自动以纯白打底正视图生成" : (isBase ? "自动以纯白打底四视图（正面/左侧/背面/右侧）生成" : "点击下方「重绘当前造型」或上传图片"))
        );

    const moreActions = () => {
      let menuDlg = null;
      const menu = el("div", { class: "col", style: { gap: "6px", minWidth: "240px" } },
        el("button", { type: "button", class: "btn btn-sm", onClick: () => { closeDlg(menuDlg); onOpenBatchSelect(curKit, item); } }, "▤ 批量勾选重绘造型"),
        onOpenRescan ? el("button", { type: "button", class: "btn btn-sm", onClick: () => {
          closeDlg(menuDlg);
          onOpenRescan(curKit, item, (nextKit, nextChar) => {
            if (nextKit) curKit = nextKit;
            if (nextChar) {
              item = cloneData(nextChar);
              ensureLooks();
              savedItem = cloneData(item);
              activeLookId = item.activeLookId || item.looks[0].id;
              proposal = null;
              undoSnapshot = null;
              saveState = "saved";
              renderAll();
            }
          });
        } }, "🔄 从章节重新盘点该角色") : null,
        onSaveAsLook ? el("button", { type: "button", class: "btn btn-sm", onClick: () => { closeDlg(menuDlg); onSaveAsLook(curKit, item, lk); } }, "＋ 复制为新造型") : null,
        onTransferItem ? el("button", { type: "button", class: "btn btn-sm", onClick: () => { closeDlg(menuDlg); onTransferItem(curKit, item); } }, "⇄ 移动 / 复制到其他库") : null,
        (otherLooks.length > 0 && !isBase) ? el("button", {
          type: "button",
          class: "btn btn-sm btn-danger",
          onClick: async () => {
            closeDlg(menuDlg);
            const copy = cloneData(item);
            copy.looks = copy.looks.filter((x) => x.id !== lk.id);
            if (await persistCharacter(copy, `✓ 已删除造型「${lk.label}」`)) {
              activeLookId = item.activeLookId || item.looks[0].id;
              renderAll();
            }
          },
        }, "🗑 删除当前造型") : null,
        onDeleteItem ? el("button", { type: "button", class: "btn btn-sm btn-danger", onClick: () => { closeDlg(menuDlg); onDeleteItem(curKit, item); } }, "从资产库删除该角色") : null
      );
      menuDlg = showStackedModal("更多操作", menu, [el("button", { type: "button", class: "btn btn-sm", onClick: () => closeDlg(menuDlg) }, "关闭")]);
    };

    const actionBar = el("div", { class: "ak-cs-action-bar" },
      el("button", { type: "button", class: "btn btn-sm btn-primary ak-cs-gen-btn", onClick: () => void triggerSingleGenerate([lk.id]) }, isMaster ? "✨ 生成素模正视图" : (isBase ? "✨ 生成素模四视图" : "✨ 重绘当前造型")),
      el("button", { type: "button", class: "btn btn-sm", onClick: (e) => void openPromptPreview(lk, e.currentTarget) }, "👁 预览提示词"),
      el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => openReferencePickerModal({
          initialTab: "works",
          maxCount: 1,
          requireSelection: true,
          quickConfirmOnDblClick: true,
          title: `为「${item.name} · ${lk.label}」选图`,
          onConfirm: async (refs) => {
            if (!refs?.[0]) return;
            const copy = cloneData(item);
            const target = copy.looks.find((x) => x.id === lk.id);
            if (!target) return;
            target.refSpecs = [{ path: refs[0], role: "角色长相", label: item.name, note: target.appearance }];
            target.needsUpdate = false;
            if (copy.activeLookId === target.id) copy.refSpecs = target.refSpecs;
            if (await persistCharacter(copy, "✓ 已更新造型定妆图")) renderAll();
          },
        }),
      }, "🎨 选图"),
      el("button", { type: "button", class: "btn btn-sm", onClick: () => uploadIn.click() }, "📤 上传"),
      img ? el("button", {
        type: "button",
        class: "btn btn-sm",
        title: "仅删除当前造型图片，保留提示词与外貌描述",
        onClick: async () => {
          if (!await confirmModal({
            title: "删除当前造型图片",
            message: `确定删除「${item.name || "角色"} · ${lk.label || "默认造型"}」的图片吗？仅清除当前图片，外貌描述与提示词将完整保留（旧图仍可在历史图片中查看）。`,
            confirmText: "删除图片",
            danger: true,
          })) return;
          const copy = cloneData(item);
          const target = copy.looks.find((x) => x.id === lk.id);
          if (!target) return;
          target.refSpecs = [];
          target.needsUpdate = false;
          if (copy.activeLookId === target.id) copy.refSpecs = [];
          if (await persistCharacter(copy, "✓ 已删除图片（提示词已保留）")) renderAll();
        },
      }, "🗑 删图") : null,
      uploadIn,
      el("button", { type: "button", class: "btn btn-sm", onClick: moreActions }, "⋯ 更多")
    );

    const bindField = (node, key, onAfter) => {
      node.addEventListener("input", () => {
        const target = item.looks.find((x) => x.id === lk.id);
        if (!target) return;
        target[key] = node.value;
        if (item.activeLookId === target.id && key === "appearance") item.appearance = node.value;
        scheduleSave();
        onAfter?.();
      });
      return node;
    };

    const labelIn = bindField(el("input", { class: "input", value: lk.label || "" }), "label", renderLeft);
    const ageIn = bindField(el("input", { class: "input", value: lk.age || "", placeholder: isMaster ? "如：12岁、20岁" : "如：12岁 / 青年" }), "age");
    const sceneIn = bindField(el("input", { class: "input", value: lk.outfitScene || lk.periodTag || "", placeholder: "如：朝堂听政 / 雨夜街巷 / 会议室" }), "outfitScene");
    const styleSel = createLookStyleButton(
      stylesCatalog, lk, projectStyleId || curKit.defaultStyleId,
      () => item.looks.find(x => x.id === lk.id), scheduleSave,
    );

    const dmSel = el("select", { class: "select", disabled: isMaster },
      ...lookDeriveModes.map((m) => el("option", { value: m.key, selected: (lk.deriveMode || "lock_face") === m.key }, m.label))
    );
    const srcSel = el("select", { class: "select", disabled: isMaster || lk.deriveMode === "independent" },
      el("option", { value: "", selected: !lk.sourceLookId }, "无参考母版"),
      ...otherLooks.map((ol) => el("option", { value: ol.id, selected: lk.sourceLookId === ol.id }, `${ol.label || ol.id}${lookImagePath(ol) ? " ✓" : " (缺图)"}`))
    );
    dmSel.addEventListener("change", () => {
      const target = item.looks.find((x) => x.id === lk.id);
      if (!target) return;
      target.deriveMode = dmSel.value;
      srcSel.disabled = dmSel.value === "independent";
      target.lockBaseRef = dmSel.value !== "independent" && Boolean(target.sourceLookId);
      scheduleSave();
      renderLeft();
    });
    srcSel.addEventListener("change", () => {
      const target = item.looks.find((x) => x.id === lk.id);
      if (!target) return;
      target.sourceLookId = srcSel.value;
      target.lockBaseRef = target.deriveMode !== "independent" && Boolean(target.sourceLookId);
      scheduleSave();
      renderLeft();
    });

    const charCount = el("span", { class: "muted", style: { fontSize: "11.5px" } }, `${Array.from(String(lk.appearance || "")).length} 字`);
    const appIn = bindField(el("textarea", { class: "textarea ak-cs-app-textarea", rows: "6", placeholder: isMaster ? "全龄素模只描述跨龄不变的面部五官骨相与特征印记，严禁服装与三/四视图" : (isBase ? "年龄素模只描述该年龄段的面部骨相、发型轮廓与体型比例，严禁服装与饰品" : "自包含的静态外貌与穿搭描述（建议 70–130 字）") }), "appearance", () => {
      charCount.textContent = `${Array.from(String(appIn.value || "")).length} 字`;
    });
    appIn.value = lk.appearance || "";

    const periodCompatIn = bindField(el("input", { class: "input", value: lk.periodTag || "", placeholder: "兼容旧版原文场合标签" }), "periodTag");
    const identityIn = bindField(el("input", { class: "input", value: lk.identity || "", placeholder: `留空沿用角色主身份：${item.roleTag || "未填"}` }), "identity");

    const roleNote = isMaster
      ? el("div", { class: "ak-cs-callout" }, "全龄基准素模：16:9 纯白底按年龄从小到大横向排列正视图（严禁三视图/侧面/背面），供各年龄素模参考。")
      : (isBase
        ? el("div", { class: "ak-cs-callout" }, "年龄素模：16:9 纯白底全身四视图（正面、左侧、背面、右侧），供同年龄段正式造型锁头与体型参考。")
        : null);

    centerPane.append(...[
      heroBox,
      actionBar,
      roleNote,
      el("div", { class: "ak-cs-form-grid" },
        el("label", { class: "col", style: { gap: "3px" } }, el("span", { class: "ak-cs-label" }, "造型名称"), labelIn),
        el("label", { class: "col", style: { gap: "3px" } }, el("span", { class: "ak-cs-label" }, "年龄"), ageIn),
        el("label", { class: "col", style: { gap: "3px" } }, el("span", { class: "ak-cs-label" }, "着装场景"), sceneIn),
        el("div", { class: "col ak-look-style-field" }, el("span", { class: "ak-cs-label" }, "造型画风"), styleSel),
        el("label", { class: "col", style: { gap: "3px" } }, el("span", { class: "ak-cs-label" }, "派生策略"), dmSel),
        el("label", { class: "col", style: { gap: "3px" } }, el("span", { class: "ak-cs-label" }, "参考母版"), srcSel)
      ),
      el("div", { class: "col", style: { gap: "5px" } },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
          el("span", { class: "ak-cs-label" }, isBase ? "素模骨相与体型特征" : "外貌与穿搭描述（自包含）"),
          charCount
        ),
        appIn
      ),
      el("details", { class: "ak-adv-details" },
        el("summary", null, "兼容与覆盖字段（原文场合标签 / 造型专属身份）"),
        el("div", { class: "ak-cs-form-grid", style: { marginTop: "8px" } },
          el("label", { class: "col", style: { gap: "3px" } }, el("span", { class: "ak-cs-label" }, "原文场合标签（兼容）"), periodCompatIn),
          el("label", { class: "col", style: { gap: "3px" } }, el("span", { class: "ak-cs-label" }, "造型专属身份"), identityIn)
        )
      )
    ].filter(Boolean));
  };

  const renderCenterCompare = () => {
    const tree = visibleLookNodes();
    const visible = showBase ? tree : tree.filter((t) => !t.isBase);
    const subBar = el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
      el("span", { class: "muted", style: { fontSize: "12.5px" } }, `共 ${visible.length} 套 · 点击卡片进入精修，点击图片全屏放大翻页`),
      el("div", { class: "ak-lc-seg" },
        ...[["both", "图文并览"], ["image", "大图对比"], ["text", "设定文字"]].map(([k, lbl]) => el("button", {
          type: "button",
          class: "ak-lc-seg-btn" + (compareSubMode === k ? " is-active" : ""),
          onClick: () => { compareSubMode = k; renderCenter(); },
        }, lbl))
      )
    );
    const baseNodes = visible.filter((n) => n.isBase);
    const formalNodes = visible.filter((n) => !n.isBase);
    const renderCompareCard = (node, idx) => {
      const lk = node.look;
      const img = lookImagePath(lk);
      const isDefault = !node.isBase && lk.id === item.activeLookId;
      const media = compareSubMode !== "text" ? (img
        ? el("button", {
            type: "button",
            class: "ak-look-compare-image is-clickable",
            onClick: (e) => { e.stopPropagation(); openLightbox(img); },
          }, el("img", { src: localImg(img, 960), alt: lk.label || "" }), el("span", { class: "ak-lc-zoom-hint" }, "⤢ 放大"))
        : el("div", { class: "ak-look-compare-image is-empty" }, el("span", null, "暂无定妆图"))) : null;
      return el("article", {
        "data-look-id": lk.id,
        class: "ak-look-compare-card" + (node.isBase ? " is-base" : "") + (isDefault ? " is-default" : "") + (lk.id === activeLookId ? " is-selected" : "") + (getLookGenState(lk.id) ? " is-generating" : ""),
        style: { cursor: "pointer" },
        onClick: () => { activeLookId = lk.id; stageMode = "edit"; renderTopbar(); renderLeft(); renderCenter(); renderRight(); },
      },
        el("div", { class: "ak-look-compare-card-head" },
          el("span", { class: "ak-look-compare-index" }, String(idx + 1).padStart(2, "0")),
          el("div", { class: "ak-lc-card-titles" },
            el("strong", null, lk.label || "默认常态"),
            lk.age ? el("small", null, lk.age) : null
          ),
          el("div", { class: "ak-lc-badges" },
            isDefault ? el("span", { class: "ak-lc-badge is-default" }, "默认") : null,
            node.isBase ? el("span", { class: "ak-lc-badge is-base" }, node.isMasterBase ? "全龄基准" : "年龄素模") : null,
            lk.needsUpdate ? el("span", { class: "ak-lc-badge is-warn" }, "待更新") : null
          )
        ),
        media,
        compareSubMode !== "image" ? el("div", { class: "ak-look-compare-copy" },
          el("div", { class: "ak-look-compare-description" }, lk.appearance || "暂无造型描述")
        ) : null,
        el("div", { class: "ak-look-compare-foot" },
          el("span", null, node.parentLabel ? `参考：${node.parentLabel}` : "独立基准"),
          el("span", null, `${(lk.chapterKeys || []).length} 章`)
        )
      );
    };
    const countAttr = (n) => (n <= 2 ? "few" : (n === 3 ? "three" : "many"));
    centerPane.append(...[
      subBar,
      baseNodes.length ? el("div", { class: "ak-cs-compare-group-label" }, `素模基准 · ${baseNodes.length}`) : null,
      baseNodes.length ? el("div", { class: "ak-look-compare-stream ak-cs-compare-grid", "data-mode": compareSubMode, "data-count": countAttr(baseNodes.length) },
        ...baseNodes.map((n, i) => renderCompareCard(n, i))
      ) : null,
      (baseNodes.length && formalNodes.length) ? el("div", { class: "ak-cs-compare-group-label is-second" }, `正式造型 · ${formalNodes.length}`) : null,
      formalNodes.length ? el("div", { class: "ak-look-compare-stream ak-cs-compare-grid", "data-mode": compareSubMode, "data-count": countAttr(formalNodes.length) },
        ...formalNodes.map((n, i) => renderCompareCard(n, i))
      ) : null,
    ].filter(Boolean));
  };

  const renderCenterProfile = () => {
    const bindChar = (node, key, transform) => {
      node.addEventListener("input", () => {
        item[key] = transform ? transform(node.value) : node.value;
        scheduleSave();
        if (key === "name" || key === "roleTag") renderTopbar();
      });
      return node;
    };
    const nameIn = bindChar(el("input", { class: "input", value: item.name || "" }), "name");
    const roleIn = bindChar(el("input", { class: "input", value: item.roleTag || "", placeholder: "如：少年将军 / 女主 / 医师 / 反派" }), "roleTag");
    const aliasIn = bindChar(el("input", { class: "input", value: (item.aliases || []).join("、"), placeholder: "顿号或逗号分隔" }), "aliases", (v) => v.split(/[、,，\s]+/).map((s) => s.trim()).filter(Boolean));
    const baseIn = bindChar(el("textarea", { class: "textarea", rows: "4", placeholder: "跨时期恒定骨相五官、肤色、疤痕/印记与辨识特征" }), "baseFeatures");
    baseIn.value = item.baseFeatures || "";
    centerPane.append(
      el("h3", { style: { margin: "0 0 4px", fontFamily: "\"Songti SC\",\"KaiTi\",serif" } }, "角色档案（跨造型共享）"),
      el("p", { class: "muted", style: { margin: "0 0 12px", fontSize: "12.5px" } }, "修改后的身份定位（roleTag）与恒定骨相将自动影响后续 AI 辅助设计与定妆出图。"),
      el("div", { class: "ak-cs-form-grid" },
        el("label", { class: "col", style: { gap: "3px" } }, el("span", { class: "ak-cs-label" }, "角色名称"), nameIn),
        el("label", { class: "col", style: { gap: "3px" } }, el("span", { class: "ak-cs-label" }, "角色身份（roleTag）"), roleIn),
        el("label", { class: "col", style: { gap: "3px", gridColumn: "1 / -1" } }, el("span", { class: "ak-cs-label" }, "别名"), aliasIn),
        el("label", { class: "col", style: { gap: "3px", gridColumn: "1 / -1" } }, el("span", { class: "ak-cs-label" }, "跨造型恒定骨相"), baseIn)
      )
    );
  };

  const stopVoice = () => centerPane.querySelector("audio")?.pause();
  const renderCenter = () => {
    stopVoice();
    clear(centerPane);
    if (stageMode === "voice") {
      centerPane.append(characterVoiceEditor(item, fields => {
        Object.assign(item, fields);
        scheduleSave();
      }, async hint => {
        if (!await flushSave()) throw new Error("请先保存角色设定，再设计音色");
        return api("POST", "/api/asset-kits/" + encodeURIComponent(curKit.id) + "/voice-design", {
          characterId: item.id, lookId: activeLookId, hint, modelRef: aiModelRef, useNovelContext: aiUseNovel,
        });
      }, curKit.id));
      centerPane.scrollTop = 0;
      return;
    }
    if (stageMode === "compare") renderCenterCompare();
    else if (stageMode === "profile") renderCenterProfile();
    else renderCenterEdit();
  };

  const sendAIMessage = async (overrideText = "", overrideMode = "") => {
    const text = (overrideText || draftInput).trim();
    if (!text || aiBusy || applying) return;
    const useMode = overrideMode || aiMode;
    draftInput = "";
    turns.push({ role: "user", content: text, mode: useMode });
    saveChat(curKit.id, item.id, turns);
    aiBusy = true;
    renderRight();
    try {
      const res = await api("POST", "/api/asset-kits/ai-assist", {
        action: "chat_refine",
        kitId: curKit.id,
        mode: useMode,
        eraSpec: curKit.eraSpec || "",
        worldSummary: curKit.summary || "",
        modelRef: aiModelRef,
        skillIds: aiSkillIds,
        useNovelContext: aiUseNovel,
        targetLookId: activeLookId,
        character: item,
        messages: turns.slice(-14).map((m) => ({ role: m.role, content: m.content })),
      });
      const replyTxt = res?.reply || "已完成分析。";
      const usedSkillNames = Array.isArray(res?.usedSkills) ? res.usedSkills.map((s) => s.name || s.id).filter(Boolean) : [];
      turns.push({
        role: "assistant",
        content: replyTxt,
        mode: res?.mode || useMode,
        excerptCount: res?.excerptCount || 0,
        usedSkills: usedSkillNames,
      });
      saveChat(curKit.id, item.id, turns);
      if ((res?.changes?.length || 0) > 0 || (res?.newLooks?.length || 0) > 0) {
        proposal = {
          changes: (res.changes || []).map((c) => ({ ...c, checked: true, editValue: c.value })),
          newLooks: (res.newLooks || []).map((lk) => ({ ...lk, checked: true })),
        };
      }
    } catch (e) {
      turns.push({ role: "assistant", content: `处理失败：${e?.message || "请重试"}`, mode: "advise" });
      saveChat(curKit.id, item.id, turns);
    } finally {
      aiBusy = false;
      renderRight();
    }
  };

  const applyProposal = async () => {
    if (!proposal || applying || aiBusy) return;
    applying = true;
    try {
      if (!await flushSave()) return;
      if (proposal) await saveProposal();
    } finally {
      applying = false;
    }
  };

  const saveProposal = async () => {
    const before = cloneData(item);
    const copy = cloneData(item);
    const affectedIds = [];
    for (const c of proposal.changes || []) {
      if (!c.checked) continue;
      const nextVal = c.field === "lockBaseRef" ? Boolean(c.editValue) : c.editValue;
      if (c.scope === "character") {
        copy[c.field] = nextVal;
      } else if (c.scope === "look") {
        const lk = (copy.looks || []).find((x) => x.id === c.lookId);
        if (!lk) continue;
        lk[c.field] = nextVal;
        if (c.field === "appearance" && lk.id === copy.activeLookId) copy.appearance = String(nextVal || "");
        if (!affectedIds.includes(lk.id)) affectedIds.push(lk.id);
      }
    }
    for (let i = 0; i < (proposal.newLooks || []).length; i++) {
      const nl = proposal.newLooks[i];
      if (!nl.checked || !String(nl.appearance || "").trim()) continue;
      const newId = `look_${Date.now()}_${i}`;
      copy.looks.push({
        id: newId,
        label: nl.label || "AI 补充造型",
        periodTag: nl.periodTag || "",
        age: nl.age || "",
        baseAge: nl.baseAge || nl.age || "",
        identity: nl.identity || "",
        outfitScene: nl.outfitScene || "",
        appearance: nl.appearance,
        deriveMode: nl.deriveMode || "lock_face",
        sourceLookId: nl.sourceLookId || "",
        lockBaseRef: nl.lockBaseRef !== false,
        styleId: "",
        refSpecs: [],
        needsUpdate: true,
      });
      affectedIds.push(newId);
    }
    if (!await persistCharacter(copy, "✓ 已采纳 AI 修改方案（可点顶部「撤销 AI 修改」还原）", true)) return;
    undoSnapshot = { before, after: copy };
    proposal = null;
    if (affectedIds.length) activeLookId = affectedIds[0];
    renderAll();
    if (affectedIds.length) {
      openGenerationReviewModal({
        kit: curKit,
        item,
        lookIds: affectedIds,
        onConfirm: (genIds, opts) => {
          genIds.forEach((lid, i) => optimisticGen.set(lid, i === 0 ? "绘制中…" : "排队中…"));
          syncGenVisuals();
          onStartGenerate(curKit, item, genIds, opts);
        },
      });
    }
  };

  const renderRight = () => {
    clear(rightPane);
    const activeLk = getActiveLook();
    const diags = diagnoseCharacterLocally(item);

    // Compact controls: model + skill + novel context + mode
    const modelSlot = el("div", { class: "ak-cs-model-slot" });
    if (modelRes) {
      const mp = createTextModelPicker(modelRes, aiModelRef, "canvas", (v) => {
        aiModelRef = v;
        try { localStorage.setItem(CS_MODEL_KEY, v); } catch {}
      }, { allowEmpty: true, emptyLabel: "跟随默认文字模型" });
      modelSlot.append(mp.el);
    } else {
      modelSlot.append(el("span", { class: "muted", style: { fontSize: "11px" } }, "加载模型中…"));
    }

    const skillBtn = el("button", {
      type: "button",
      class: "btn btn-sm ak-cs-skill-btn" + (aiSkillIds.length ? " is-active" : ""),
      title: "加载已安装的 Skill 指导 AI 设计（与文章 AI 助手共享）",
      onClick: () => void openStackedSkillPicker({
        selectedIds: aiSkillIds,
        onChange: (ids, names) => {
          aiSkillIds = ids;
          skillNameMap = names;
          try { localStorage.setItem(CS_SKILLS_KEY, JSON.stringify(ids)); } catch {}
          renderRight();
        },
      }),
    }, aiSkillIds.length ? `🧩 Skill (${aiSkillIds.length})` : "🧩 Skill");

    const novelToggle = el("label", { class: "ak-cs-check-pill", title: "自动读取关联章节的原文摘录，避免 AI 凭空猜测" },
      el("input", { type: "checkbox", checked: aiUseNovel, onChange: (e) => { aiUseNovel = e.target.checked; } }),
      "读原文"
    );

    const skillPills = aiSkillIds.length ? el("div", { class: "ak-cs-chips" },
      ...aiSkillIds.map((id) => el("span", { class: "ak-cs-active-skill" },
        skillNameMap.get(id) || id,
        el("button", {
          type: "button",
          "aria-label": "移除 Skill",
          onClick: () => {
            aiSkillIds = aiSkillIds.filter((x) => x !== id);
            try { localStorage.setItem(CS_SKILLS_KEY, JSON.stringify(aiSkillIds)); } catch {}
            renderRight();
          },
        }, "×")
      ))
    ) : null;

    const diagBox = diags.length ? el("div", { class: "ak-cs-diag" },
      ...diags.slice(0, 3).map((d) => el("div", { class: `ak-cs-diag-row is-${d.level}` },
        el("span", null, d.text),
        d.fixPrompt ? el("button", {
          type: "button",
          class: "pc-link-btn",
          style: { fontSize: "11px", whiteSpace: "nowrap" },
          onClick: () => void sendAIMessage(d.fixPrompt, "edit"),
        }, d.fixLabel || "修复") : null
      ))
    ) : null;

    const threadEl = el("div", { class: "ak-cs-thread" });
    if (!turns.length) {
      threadEl.append(
        el("div", { class: "ak-cs-ai-empty" },
          el("strong", null, `已锁定「${activeLk.label || "默认常态"}」`),
          el("p", { class: "muted" }, "支持多轮对话、加载 Skill 与自动读取关联章节原文。你可以先选「讨论诊断」聊思路，或点下方芯片直接生成可编辑的修改方案。")
        )
      );
    } else {
      for (const m of turns) {
        const bubble = el("div", { class: `ak-cs-bubble ${m.role === "user" ? "is-user" : "is-assistant"}` });
        if (m.role === "assistant") {
          bubble.append(renderCopilotMarkdown(m.content || ""));
          const meta = [];
          if (m.excerptCount > 0) meta.push(`已读 ${m.excerptCount} 章原文`);
          if (m.usedSkills?.length) meta.push(`Skill: ${m.usedSkills.join("、")}`);
          if (meta.length) bubble.append(el("div", { class: "ak-cs-bubble-meta" }, meta.join(" · ")));
        } else {
          bubble.textContent = m.content;
        }
        threadEl.append(bubble);
      }
      if (aiBusy) {
        threadEl.append(el("div", { class: "ak-cs-bubble is-assistant is-loading" },
          createInkThinking({ text: "正在结合角色档案、世界观与原文思考" })
        ));
      }
    }

    // Editable proposal diff cards inline (only shown when AI returned concrete changes)
    let proposalEl = null;
    if (proposal) {
      const cards = [];
      (proposal.changes || []).forEach((c) => {
        const source = c.scope === "look" ? item.looks.find((x) => x.id === c.lookId) : item;
        const oldVal = String(source?.[c.field] ?? "");
        const newVal = String(c.editValue ?? "");
        const cb = el("input", { type: "checkbox", checked: Boolean(c.checked) });
        cb.addEventListener("change", () => { c.checked = cb.checked; });
        const editBox = c.field === "appearance" || c.field === "baseFeatures"
          ? el("textarea", { class: "textarea ak-cs-diff-edit", rows: "3" })
          : el("input", { class: "input ak-cs-diff-edit", value: newVal });
        editBox.value = newVal;
        editBox.addEventListener("input", () => { c.editValue = editBox.value; });
        cards.push(el("div", { class: "ak-cs-diff-card" },
          el("label", { class: "ak-cs-diff-head" },
            cb,
            el("strong", null, `${c.scope === "look" ? (source?.label || "造型") : "角色"} · ${FIELD_LABELS[c.field] || c.field}`)
          ),
          c.reason ? el("small", { class: "muted" }, c.reason) : null,
          el("div", { class: "ak-cs-word-diff" }, renderInlineWordDiff(oldVal, newVal)),
          editBox
        ));
      });
      (proposal.newLooks || []).forEach((nl) => {
        const cb = el("input", { type: "checkbox", checked: Boolean(nl.checked) });
        cb.addEventListener("change", () => { nl.checked = cb.checked; });
        const editBox = el("textarea", { class: "textarea ak-cs-diff-edit", rows: "3" });
        editBox.value = nl.appearance || "";
        editBox.addEventListener("input", () => { nl.appearance = editBox.value; });
        cards.push(el("div", { class: "ak-cs-diff-card is-new" },
          el("label", { class: "ak-cs-diff-head" }, cb, el("strong", null, `＋ 新增造型 · ${nl.label}${nl.age ? ` (${nl.age})` : ""}`)),
          editBox
        ));
      });
      proposalEl = el("div", { class: "ak-cs-proposal-box" },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
          el("strong", { style: { fontSize: "12.5px" } }, `待确认方案（可先直接改字）`),
          el("button", { type: "button", class: "pc-link-btn", style: { fontSize: "11px" }, onClick: () => { proposal = null; renderRight(); } }, "忽略")
        ),
        ...cards,
        el("button", { type: "button", class: "btn btn-sm btn-primary", style: { width: "100%" }, disabled: aiBusy, onClick: () => void applyProposal() }, "✓ 采纳所选变更并检查出图")
      );
    }

    const inputEl = el("textarea", {
      class: "textarea ak-cs-composer-input",
      rows: "2",
      placeholder: aiMode === "advise" ? "问 AI 任何造型/身份/年龄问题…（Enter 发送）" : "告诉 AI 怎么改当前造型，或要补哪套新造型…（Enter 发送）",
    });
    inputEl.value = draftInput;
    inputEl.addEventListener("input", () => { draftInput = inputEl.value; });
    inputEl.addEventListener("keydown", (e) => {
      if (e.isComposing || e.keyCode === 229) return;
      if (e.key === "Enter" && !e.shiftKey) {
        e.preventDefault();
        void sendAIMessage();
      }
    });

    rightPane.append(...[
      el("div", { class: "ak-cs-pane-head" },
        el("strong", null, "✦ AI 美术助手"),
        turns.length ? el("button", {
          type: "button",
          class: "pc-link-btn",
          style: { fontSize: "11px" },
          onClick: () => { turns = []; proposal = null; saveChat(curKit.id, item.id, turns); renderRight(); },
        }, "清空对话") : null
      ),
      el("div", { class: "ak-cs-ai-toolbar" },
        el("div", { class: "ak-lc-seg ak-cs-ai-mode" },
          ...[["advise", "💬 讨论"], ["edit", "✏️ 改稿"]].map(([k, lbl]) => el("button", {
            type: "button",
            class: "ak-lc-seg-btn" + (aiMode === k ? " is-active" : ""),
            onClick: () => { aiMode = k; renderRight(); },
          }, lbl))
        ),
        skillBtn,
        novelToggle
      ),
      modelSlot,
      skillPills,
      diagBox,
      el("div", { class: "ak-cs-chips" },
        ...QUICK_AI_CHIPS.map((ch) => el("button", {
          type: "button",
          class: "ak-cs-chip",
          disabled: aiBusy,
          onClick: () => void sendAIMessage(ch.prompt, ch.mode),
        }, ch.label))
      ),
      threadEl,
      proposalEl,
      el("div", { class: "ak-cs-composer" },
        inputEl,
        el("button", { type: "button", class: "btn btn-sm btn-primary", disabled: aiBusy, onClick: () => void sendAIMessage() }, aiBusy ? "…" : "发送")
      )
    ].filter(Boolean));
    requestAnimationFrame(() => { threadEl.scrollTop = threadEl.scrollHeight; });
  };

  const renderAll = () => {
    workspace.classList.toggle("is-ai-collapsed", !aiOpen);
    renderTopbar();
    renderLeft();
    renderCenter();
    renderRight();
    syncGenVisuals();
  };

  renderAll();
  const unregStudioSave = registerSaveShortcut({
    id: "character-studio",
    element: root,
    priority: 30,
    when: () => !hasStackedModalOpen(),
    onSave: async () => {
      const ok = await flushSave();
      if (ok) inkFeedback("已保存设定", { tone: "seal" });
    },
  });
  showModal(`${item.name || "角色"} · 角色工作台`, root, [], {
    className: "ak-cs-modal",
    flush: true,
    hideHeader: true,
    hideFooter: true,
    onClose: () => {
      unregStudioSave();
      stopVoice();
      if (saveState === "dirty") void flushSave();
      unregisterSync?.();
      unregisterSync = null;
    },
  });
  if (typeof registerSync === "function") {
    unregisterSync = registerSync(syncFromHost);
  }

  // Load models asynchronously so the text model picker matches Article Copilot
  api("GET", "/api/models").then((res) => {
    modelRes = res || null;
    if (aiOpen) renderRight();
  }).catch(() => {});
  api("GET", "/api/skills").then((res) => {
    if (Array.isArray(res?.items)) {
      res.items.forEach((sk) => skillNameMap.set(sk.id, sk.name || sk.id));
      if (aiSkillIds.length && aiOpen) renderRight();
    }
  }).catch(() => {});
}
