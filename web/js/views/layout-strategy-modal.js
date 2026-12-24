import { api, clear, confirmModal, el, inkFeedback, pulseAnchor, showStackedModal, toast } from "../api.js";
import { resourceCategory, resourceId, resourceName, resourceThumbUrl } from "./studio-controls.js";

const MODE_OPTIONS = [
  { id: "pool", label: "① 图型池（AI 择优）", hint: "限定允许使用的图型范围，由 AI 按每页剧情自动挑选" },
  { id: "slots", label: "② 按幕位规则", hint: "分别为开场、留人区、中段、尾页指定不同图型池" },
  { id: "sequence", label: "③ 固定序列（逐页排）", hint: "精确排好 P1→Pn 的每页图型，100% 按你的节奏出图" },
];

const OVERFLOW_OPTIONS = [
  { id: "pin_ending_loop", label: "尾页固定最后一张，中间页循环前段序列（推荐）" },
  { id: "loop", label: "整体按序列循环复用" },
  { id: "ai_pool", label: "超出序列的页面交由 AI 从下方默认池中挑选" },
];

const SLOT_DEFS = [
  { key: "opening", label: "P1 开场", hint: "第一幕抓人镜头" },
  { key: "hook", label: "P2~P3 留人区", hint: "前几页快切留人" },
  { key: "body", label: "中段常规页", hint: "对话推进与转折" },
  { key: "ending", label: "尾页断章", hint: "停在悬念高潮处" },
];

function upperList(raw) {
  if (!Array.isArray(raw)) return [];
  const seen = new Set();
  const out = [];
  for (const item of raw) {
    const code = String(item || "").trim().toUpperCase();
    if (!code || seen.has(code)) continue;
    seen.add(code);
    out.push(code);
  }
  return out;
}

function upperSeq(raw) {
  if (!Array.isArray(raw)) return [];
  const out = [];
  for (const item of raw) {
    const code = String(item || "").trim().toUpperCase();
    if (!code) continue;
    out.push(code);
    if (out.length >= 40) break;
  }
  return out;
}

export function normalizeCustomLayoutStrategy(cs) {
  const src = cs && typeof cs === "object" ? cs : {};
  const mode = ["pool", "slots", "sequence"].includes(src.mode) ? src.mode : "pool";
  const overflow = ["pin_ending_loop", "loop", "ai_pool"].includes(src.overflow) ? src.overflow : "pin_ending_loop";
  const slots = src.slots && typeof src.slots === "object" ? src.slots : {};
  return {
    mode,
    pool: upperList(src.pool),
    exclude: upperList(src.exclude),
    avoidRepeat: Boolean(src.avoidRepeat),
    promptNote: String(src.promptNote || "").trim().slice(0, 300),
    slots: {
      opening: upperList(slots.opening),
      hook: upperList(slots.hook),
      body: upperList(slots.body),
      ending: upperList(slots.ending),
    },
    sequence: upperSeq(src.sequence),
    overflow,
  };
}

export function presetToCustomLayoutStrategy(presetId, lockedLayout = "SB-002") {
  switch (presetId) {
    case "comic_storyboard":
      return normalizeCustomLayoutStrategy({
        mode: "slots",
        pool: ["SB-002", "SB-003", "SB-006", "SB-007", "SB-008", "SC-025"],
        avoidRepeat: true,
        slots: {
          opening: ["SB-006", "SB-003", "SC-025", "SB-007"],
          hook: ["SB-006", "SB-003", "SB-007", "SC-025"],
          body: ["SB-002", "SB-003", "SB-006", "SB-007", "SB-008", "SC-025"],
          ending: ["SB-005"],
        },
        sequence: ["SB-006", "SB-003", "SB-007", "SB-002", "SB-008", "SB-005"],
        overflow: "pin_ending_loop",
      });
    case "social_story_cards":
      return normalizeCustomLayoutStrategy({
        mode: "slots",
        pool: ["SC-003", "SC-005", "SC-007", "SC-008", "SC-024", "SC-025"],
        avoidRepeat: true,
        slots: {
          opening: ["SC-001", "SC-008"],
          hook: ["SC-008", "SC-005", "SC-025"],
          body: ["SC-003", "SC-005", "SC-007", "SC-008", "SC-024", "SC-025"],
          ending: ["SC-014"],
        },
        sequence: ["SC-008", "SC-005", "SC-003", "SC-024", "SC-007", "SC-014"],
        overflow: "pin_ending_loop",
      });
    case "infographic_decode":
      return normalizeCustomLayoutStrategy({
        mode: "slots",
        pool: ["IG-002", "IG-004", "IG-008", "IG-009", "IP-008", "SB-002", "SB-006"],
        avoidRepeat: true,
        slots: {
          opening: ["SC-001", "IG-005"],
          hook: ["SB-006", "IG-002", "IG-004"],
          body: ["IG-002", "IG-004", "IG-008", "IG-009", "IP-008", "SB-002", "SB-006"],
          ending: ["SC-014", "SB-005"],
        },
        sequence: ["SB-006", "IG-002", "SB-002", "IG-004", "IG-009", "SB-005"],
        overflow: "pin_ending_loop",
      });
    case "single_layout": {
      const code = String(lockedLayout || "SB-002").trim().toUpperCase() || "SB-002";
      return normalizeCustomLayoutStrategy({
        mode: "sequence",
        pool: [code],
        sequence: [code],
        overflow: "loop",
      });
    }
    default: // hybrid_promo
      return normalizeCustomLayoutStrategy({
        mode: "slots",
        pool: ["SB-002", "SB-003", "SB-006", "SB-007", "SB-008", "SC-025", "SC-005", "SC-007", "SC-008", "SC-024"],
        avoidRepeat: true,
        slots: {
          opening: ["SB-006", "SC-025", "SB-003", "SC-005", "SC-008"],
          hook: ["SB-006", "SB-003", "SC-025", "SC-005", "SC-008"],
          body: ["SB-002", "SB-003", "SB-006", "SB-007", "SB-008", "SC-025", "SC-005", "SC-007", "SC-003", "SC-008", "SC-024"],
          ending: ["SB-005", "SC-014"],
        },
        sequence: ["SB-006", "SB-003", "SC-008", "SB-002", "SC-005", "SB-005"],
        overflow: "pin_ending_loop",
      });
  }
}

export function summarizeCustomLayoutStrategy(cs) {
  const n = normalizeCustomLayoutStrategy(cs);
  const parts = [];
  if (n.mode === "sequence") {
    const seqLen = n.sequence.length;
    parts.push(seqLen ? `固定序列 ${seqLen} 步` : "固定序列（未添加）");
    if (n.overflow === "loop") parts.push("循环");
    else if (n.overflow === "ai_pool") parts.push("超出由 AI 选");
    else parts.push("尾页固定");
  } else if (n.mode === "slots") {
    const filled = SLOT_DEFS.filter((d) => n.slots[d.key].length > 0).length;
    parts.push(`幕位规则（${filled}/4 槽）`);
    if (n.pool.length) parts.push(`默认池 ${n.pool.length} 种`);
    if (n.avoidRepeat) parts.push("不连重");
  } else {
    parts.push(n.pool.length ? `图型池 ${n.pool.length} 种` : "图型池（全部可用）");
    if (n.exclude.length) parts.push(`禁用 ${n.exclude.length}`);
    if (n.avoidRepeat) parts.push("不连重");
  }
  return parts.join(" · ");
}

function slotKeyForIndex(idx, total) {
  if (idx <= 0) return "opening";
  if (total >= 2 && idx >= total - 1) return "ending";
  if (idx === 1 || idx === 2) return "hook";
  return "body";
}

function slotLabel(key) {
  return SLOT_DEFS.find((d) => d.key === key)?.label || "中段";
}

export function simulateSequencePreview(cs, total = 8, fallbackCodes = []) {
  const n = normalizeCustomLayoutStrategy(cs);
  const ex = new Set(n.exclude);
  const clean = (arr) => (arr || []).filter((c) => c && !ex.has(c));
  const poolFallback = clean(n.pool).length ? clean(n.pool) : (fallbackCodes.length ? fallbackCodes.filter((c) => !ex.has(c)) : ["SB-006", "SB-003", "SB-002", "SB-005"]);
  const out = [];
  let prev = "";
  for (let i = 0; i < total; i++) {
    const sKey = slotKeyForIndex(i, total);
    let candidates = [];
    let pinned = false;
    if (n.mode === "sequence" && n.sequence.length > 0) {
      let pick = "";
      if (n.overflow === "loop") {
        pick = n.sequence[i % n.sequence.length];
      } else if (n.overflow === "ai_pool") {
        pick = i < n.sequence.length ? n.sequence[i] : "";
      } else {
        if (n.sequence.length === 1) pick = n.sequence[0];
        else if (total >= 2 && i >= total - 1) pick = n.sequence[n.sequence.length - 1];
        else if (i < n.sequence.length - 1) pick = n.sequence[i];
        else pick = n.sequence.slice(0, -1)[i % (n.sequence.length - 1)];
      }
      if (pick) {
        candidates = [pick];
        pinned = true;
      }
    }
    if (!candidates.length && n.mode === "slots") {
      candidates = clean(n.slots[sKey]);
    }
    if (!candidates.length) {
      candidates = poolFallback;
    }
    let chosen = candidates[i % candidates.length] || "";
    if (!pinned && n.avoidRepeat && candidates.length >= 2 && prev && chosen === prev) {
      chosen = candidates.find((c) => c !== prev) || chosen;
    }
    prev = chosen;
    out.push({ index: i, slotKey: sKey, slotLabel: slotLabel(sKey), code: chosen, poolSize: candidates.length, pinned });
  }
  return out;
}

function layoutGroupKey(code, item) {
  if (item?.source === "mine") return "mine";
  const c = String(code || "").toUpperCase();
  if (c.startsWith("SB-")) return "SB";
  if (c.startsWith("SC-")) return "SC";
  if (c.startsWith("IG-")) return "IG";
  if (c.startsWith("IP-")) return "IP";
  return "OTHER";
}

function openMultiLayoutPicker({ title, items, selected = [], single = false, allowDuplicates = false, onConfirm }) {
  const layoutMap = new Map();
  for (const it of items || []) {
    const code = String(resourceId(it) || "").toUpperCase();
    if (code) layoutMap.set(code, it);
  }
  const picked = allowDuplicates ? [] : new Set(upperList(selected));
  let searchText = "";
  let activeGroup = "ALL";
  const groups = [
    ["ALL", "全部"],
    ["SB", "漫画分镜 SB"],
    ["SC", "社媒故事卡 SC"],
    ["IG", "信息图 IG"],
    ["IP", "关系/角色 IP"],
    ["mine", "自建图型"],
  ];

  const searchIn = el("input", {
    type: "search",
    class: "input",
    placeholder: "搜索编号或名称（如 SB-006、对角、留白）…",
    style: { flex: "1", minWidth: "200px" },
  });
  const groupBar = el("div", { class: "row cls-picker-groups" });
  const grid = el("div", { class: "cls-picker-grid" });
  const countBadge = el("span", { class: "badge mono" });

  let dlg = null;

  const paintGroups = () => {
    clear(groupBar);
    for (const [key, label] of groups) {
      groupBar.appendChild(el("button", {
        type: "button",
        class: "btn btn-sm cls-group-btn" + (activeGroup === key ? " is-active" : ""),
        onClick: () => {
          activeGroup = key;
          paintGroups();
          paintGrid();
        },
      }, label));
    }
  };

  const paintCount = () => {
    countBadge.textContent = allowDuplicates ? "点击添加（可重复）" : `已选 ${picked.size} 种`;
  };

  const paintGrid = () => {
    clear(grid);
    const q = searchText.trim().toLowerCase();
    const list = (items || []).filter((it) => {
      const code = String(resourceId(it) || "").toUpperCase();
      if (!code) return false;
      if (activeGroup !== "ALL" && layoutGroupKey(code, it) !== activeGroup) return false;
      if (!q) return true;
      const hay = `${code} ${resourceName(it)} ${resourceCategory(it)}`.toLowerCase();
      return hay.includes(q);
    });
    if (!list.length) {
      grid.appendChild(el("div", { class: "muted cls-picker-empty" }, "没有匹配的图型，试试清空筛选条件"));
      return;
    }
    for (const it of list) {
      const code = String(resourceId(it) || "").toUpperCase();
      const thumb = resourceThumbUrl(it);
      const isSelected = !allowDuplicates && picked.has(code);
      const card = el("button", {
        type: "button",
        class: "cls-pick-card" + (isSelected ? " is-selected" : ""),
        title: `${code} · ${resourceName(it)}`,
        onClick: () => {
          if (allowDuplicates) {
            onConfirm([code]);
            dlg?._closeSelf?.();
            return;
          }
          if (single) {
            onConfirm([code]);
            dlg?._closeSelf?.();
            return;
          }
          if (picked.has(code)) picked.delete(code);
          else picked.add(code);
          card.classList.toggle("is-selected", picked.has(code));
          paintCount();
        },
      },
        el("div", { class: "cls-pick-thumb" },
          thumb ? el("img", { src: thumb, alt: code, loading: "lazy" }) : el("span", { class: "muted" }, code),
          isSelected ? el("span", { class: "cls-pick-check" }, "✓") : null
        ),
        el("div", { class: "cls-pick-meta" },
          el("span", { class: "mono cls-pick-code" }, code),
          el("span", { class: "cls-pick-name" }, resourceName(it))
        )
      );
      grid.appendChild(card);
    }
  };

  searchIn.addEventListener("input", () => {
    searchText = searchIn.value || "";
    paintGrid();
  });

  paintGroups();
  paintCount();
  paintGrid();

  const body = el("div", { class: "cls-picker-body" },
    el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap", alignItems: "center" } },
      searchIn,
      countBadge,
      !allowDuplicates && !single ? el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => {
          picked.clear();
          paintCount();
          paintGrid();
        },
      }, "清空") : null
    ),
    groupBar,
    grid
  );

  const footerNodes = allowDuplicates || single
    ? [el("button", { type: "button", class: "btn", onClick: () => dlg?._closeSelf?.() }, "关闭")]
    : [
        el("button", { type: "button", class: "btn", onClick: () => dlg?._closeSelf?.() }, "取消"),
        el("button", {
          type: "button",
          class: "btn btn-primary",
          onClick: () => {
            onConfirm(Array.from(picked));
            dlg?._closeSelf?.();
          },
        }, "确认选择"),
      ];

  dlg = showStackedModal(title || "选择图型", body, footerNodes, { className: "cls-picker-modal" });
}

export function openCustomLayoutStrategyModal({
  value = null,
  basePreset = "hybrid_promo",
  lockedLayout = "SB-002",
  catalog = null,
  onApply = null,
  onResetPreset = null,
} = {}) {
  const layouts = Array.isArray(catalog?.layouts) ? catalog.layouts : [];
  const layoutMap = new Map();
  for (const it of layouts) {
    const code = String(resourceId(it) || "").toUpperCase();
    if (code) layoutMap.set(code, it);
  }
  const availableCodes = Array.from(layoutMap.keys()).filter((c) => c !== "SC-001");

  let draft = value
    ? normalizeCustomLayoutStrategy(value)
    : presetToCustomLayoutStrategy(basePreset === "custom" ? "hybrid_promo" : basePreset, lockedLayout);
  let savedPresets = [];
  let previewCount = 8;
  let dragFromIdx = -1;
  let dlg = null;

  const presetBar = el("div", { class: "cls-preset-bar" });
  const invalidBanner = el("div", { class: "cls-invalid-banner" });
  const modeTabs = el("div", { class: "cls-mode-tabs" });
  const editorPane = el("div", { class: "cls-editor-pane" });
  const previewPane = el("aside", { class: "cls-preview-pane" });

  const allReferencedCodes = () => {
    const set = new Set([
      ...draft.pool,
      ...draft.exclude,
      ...draft.slots.opening,
      ...draft.slots.hook,
      ...draft.slots.body,
      ...draft.slots.ending,
      ...draft.sequence,
    ]);
    return Array.from(set);
  };

  const invalidCodes = () => {
    if (!layoutMap.size) return [];
    return allReferencedCodes().filter((c) => !layoutMap.has(c));
  };

  const stripInvalidCodes = () => {
    if (!layoutMap.size) return;
    const keep = (arr) => arr.filter((c) => layoutMap.has(c));
    draft.pool = keep(draft.pool);
    draft.exclude = keep(draft.exclude);
    draft.slots.opening = keep(draft.slots.opening);
    draft.slots.hook = keep(draft.slots.hook);
    draft.slots.body = keep(draft.slots.body);
    draft.slots.ending = keep(draft.slots.ending);
    draft.sequence = keep(draft.sequence);
    renderAll();
    pulseAnchor(null, "muted");
  };

  const renderChipList = (codes, onRemove, emptyText = "未限制（继承默认）", allowRepeatIndex = false) => {
    if (!codes.length) {
      return el("span", { class: "muted", style: { fontSize: "12px" } }, emptyText);
    }
    return el("div", { class: "cls-chip-list" },
      ...codes.map((code, i) => {
        const it = layoutMap.get(code);
        const missing = layoutMap.size > 0 && !it;
        const thumb = it ? resourceThumbUrl(it) : "";
        return el("span", {
          class: "cls-chip" + (missing ? " is-invalid" : ""),
          title: missing ? `${code} 不在当前图型库中，规划时会自动跳过` : `${code} · ${resourceName(it)}`,
        },
          thumb ? el("img", { src: thumb, alt: code, class: "cls-chip-thumb" }) : null,
          el("span", { class: "mono cls-chip-code" }, code),
          it ? el("span", { class: "cls-chip-name" }, resourceName(it)) : (missing ? el("span", { class: "cls-chip-name" }, "已失效") : null),
          el("button", {
            type: "button",
            class: "cls-chip-del",
            "aria-label": `移除 ${code}`,
            onClick: () => onRemove(allowRepeatIndex ? i : code),
          }, "×")
        );
      })
    );
  };

  const renderPresetBar = () => {
    clear(presetBar);
    const savedSel = el("select", { class: "select select-sm cls-preset-sel" },
      el("option", { value: "" }, savedPresets.length ? "选择我的编排策略…" : "暂无已保存策略"),
      ...savedPresets.map((p) => el("option", { value: p.id }, `${p.name}（${summarizeCustomLayoutStrategy(p.strategy)}）`))
    );
    const loadBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      disabled: !savedPresets.length,
      onClick: () => {
        const found = savedPresets.find((p) => p.id === savedSel.value);
        if (!found) {
          toast("请先在下拉框中选择一条已保存策略", { type: "warn" });
          return;
        }
        draft = normalizeCustomLayoutStrategy(found.strategy);
        renderAll();
        pulseAnchor();
      },
    }, "套用");
    const delBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      disabled: !savedPresets.length,
      title: "删除当前选中的已保存策略",
      onClick: async () => {
        const found = savedPresets.find((p) => p.id === savedSel.value);
        if (!found) {
          toast("请先选择要删除的策略", { type: "warn" });
          return;
        }
        const ok = await confirmModal({
          title: `删除策略「${found.name}」？`,
          message: "删除后不影响已生成或已绑定快照的历史画布。",
          confirmText: "删除",
          danger: true,
        });
        if (!ok) return;
        try {
          const res = await api("DELETE", `/api/mine/layout-strategies/${encodeURIComponent(found.id)}`);
          savedPresets = Array.isArray(res?.strategies) ? res.strategies : [];
          renderPresetBar();
          pulseAnchor(null, "muted");
        } catch (e) {
          toast(e?.message || "删除失败", { type: "error" });
        }
      },
    }, "删除");
    const savePresetBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: () => {
        const nameIn = el("input", {
          type: "text",
          class: "input",
          maxlength: "40",
          placeholder: "例如：爽文节奏 6 页、悬疑线索交替…",
        });
        const descIn = el("input", {
          type: "text",
          class: "input",
          maxlength: "120",
          placeholder: "可选：适用题材或说明",
        });
        const form = el("div", { class: "col", style: { gap: "10px", minWidth: "min(420px, 84vw)" } },
          el("label", { class: "col", style: { gap: "4px" } }, el("span", null, "策略名称"), nameIn),
          el("label", { class: "col", style: { gap: "4px" } }, el("span", null, "说明（选填）"), descIn),
          el("div", { class: "muted", style: { fontSize: "12px" } }, `将保存：${summarizeCustomLayoutStrategy(draft)}`)
        );
        let saveDlg = null;
        const doSave = async () => {
          const name = String(nameIn.value || "").trim();
          if (!name) {
            toast("请填写策略名称", { type: "warn" });
            nameIn.focus();
            return;
          }
          try {
            const res = await api("POST", "/api/mine/layout-strategies", {
              name,
              description: String(descIn.value || "").trim(),
              strategy: draft,
            });
            savedPresets = Array.isArray(res?.strategies) ? res.strategies : [];
            renderPresetBar();
            inkFeedback("已保存策略", { tone: "seal" });
            saveDlg?._closeSelf?.();
          } catch (e) {
            toast(e?.message || "保存失败", { type: "error" });
          }
        };
        saveDlg = showStackedModal("保存为我的编排策略", form, [
          el("button", { type: "button", class: "btn", onClick: () => saveDlg?._closeSelf?.() }, "取消"),
          el("button", { type: "button", class: "btn btn-primary", onClick: () => { void doSave(); } }, "保存模板"),
        ]);
        setTimeout(() => nameIn.focus(), 40);
      },
    }, "💾 存为模板");

    presetBar.append(
      el("div", { class: "cls-preset-row" },
        el("span", { class: "cls-section-label" }, "我的策略"),
        savedSel,
        loadBtn,
        delBtn,
        savePresetBtn
      ),
      el("div", { class: "cls-preset-row" },
        el("span", { class: "cls-section-label" }, "从预置展开"),
        ...[
          ["hybrid_promo", "沉浸漫剧混排"],
          ["comic_storyboard", "纯漫画分镜"],
          ["social_story_cards", "社媒故事卡"],
          ["infographic_decode", "解密信息图"],
        ].map(([id, label]) => el("button", {
          type: "button",
          class: "btn btn-sm cls-import-btn",
          onClick: () => {
            draft = presetToCustomLayoutStrategy(id, lockedLayout);
            renderAll();
            pulseAnchor();
          },
        }, label))
      )
    );
  };

  const renderInvalidBanner = () => {
    clear(invalidBanner);
    const missing = invalidCodes();
    if (!missing.length) {
      invalidBanner.hidden = true;
      return;
    }
    invalidBanner.hidden = false;
    invalidBanner.appendChild(
      el("div", { class: "cls-invalid-inner" },
        el("span", null, `发现 ${missing.length} 个不在当前图型库中的编号：${missing.join("、")}（规划时会自动跳过）`),
        el("button", { type: "button", class: "btn btn-sm", onClick: stripInvalidCodes }, "一键清理")
      )
    );
  };

  const renderModeTabs = () => {
    clear(modeTabs);
    for (const m of MODE_OPTIONS) {
      modeTabs.appendChild(el("button", {
        type: "button",
        class: "cls-mode-tab" + (draft.mode === m.id ? " is-active" : ""),
        onClick: () => {
          draft.mode = m.id;
          renderAll();
        },
      },
        el("strong", null, m.label),
        el("span", null, m.hint)
      ));
    }
  };

  const buildCommonOptions = () => {
    const avoidChk = el("input", { type: "checkbox", checked: draft.avoidRepeat });
    avoidChk.addEventListener("change", () => {
      draft.avoidRepeat = avoidChk.checked;
      renderPreview();
    });
    const noteTa = el("textarea", {
      class: "textarea cls-note-ta",
      rows: "2",
      maxlength: "300",
      placeholder: "选填：写给 AI 的节奏偏好，例如「高潮冲突优先中央大格爆发，内心独白优先留白卡」",
    }, draft.promptNote);
    noteTa.value = draft.promptNote;
    noteTa.addEventListener("input", () => {
      draft.promptNote = noteTa.value.slice(0, 300);
    });

    return el("div", { class: "cls-card cls-common-card" },
      draft.mode !== "sequence" ? el("label", { class: "row cls-check-row" },
        avoidChk,
        el("span", null, "尽量避免相邻两页使用同一个图型（候选 ≥ 2 种时生效）")
      ) : null,
      draft.mode !== "sequence" ? el("div", { class: "col", style: { gap: "6px" } },
        el("div", { class: "row cls-card-head" },
          el("span", { class: "cls-card-title" }, "禁用图型（硬排除，选填）"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => openMultiLayoutPicker({
              title: "选择硬禁用的图型（绝不会出现在分镜中）",
              items: layouts,
              selected: draft.exclude,
              onConfirm: (codes) => {
                draft.exclude = codes;
                renderAll();
              },
            }),
          }, "管理禁用项")
        ),
        renderChipList(draft.exclude, (code) => {
          draft.exclude = draft.exclude.filter((c) => c !== code);
          renderAll();
        }, "未禁用任何图型")
      ) : null,
      el("label", { class: "col", style: { gap: "5px" } },
        el("span", { class: "cls-card-title" }, "节奏偏好备注（选填）"),
        noteTa
      )
    );
  };

  const renderPoolSection = (title, hint, codes, onChange, emptyText) => el("div", { class: "cls-card" },
    el("div", { class: "row cls-card-head" },
      el("div", { class: "col", style: { gap: "2px" } },
        el("span", { class: "cls-card-title" }, title),
        hint ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, hint) : null
      ),
      el("div", { class: "row", style: { gap: "6px" } },
        codes.length ? el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => {
            onChange([]);
            renderAll();
          },
        }, "清空") : null,
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          onClick: () => openMultiLayoutPicker({
            title: `选择「${title}」图型`,
            items: layouts,
            selected: codes,
            onConfirm: (picked) => {
              onChange(picked);
              renderAll();
            },
          }),
        }, "➕ 选择图型")
      )
    ),
    renderChipList(codes, (code) => {
      onChange(codes.filter((c) => c !== code));
      renderAll();
    }, emptyText)
  );

  const renderEditor = () => {
    clear(editorPane);
    if (draft.mode === "pool") {
      editorPane.append(
        renderPoolSection(
          "允许使用的图型池",
          "AI 规划与重规划时只会从这里挑选图型；留空则允许全部未禁用图型。",
          draft.pool,
          (v) => { draft.pool = v; },
          "当前未限定（默认允许图型库全部未禁用图型）"
        ),
        buildCommonOptions()
      );
      return;
    }

    if (draft.mode === "slots") {
      for (const sd of SLOT_DEFS) {
        editorPane.appendChild(
          renderPoolSection(
            sd.label,
            `${sd.hint} · 仅选 1 张即固定该幕位；留空则继承下方默认池。`,
            draft.slots[sd.key],
            (v) => { draft.slots[sd.key] = v; },
            "留空（继承默认允许池）"
          )
        );
      }
      editorPane.append(
        renderPoolSection(
          "默认允许池（兜底）",
          "上方留空的幕位会从这里挑选图型。",
          draft.pool,
          (v) => { draft.pool = v; },
          "留空（允许图型库全部未禁用图型）"
        ),
        buildCommonOptions()
      );
      return;
    }

    // sequence mode
    const seqList = el("div", { class: "cls-seq-list" });
    if (!draft.sequence.length) {
      seqList.appendChild(el("div", { class: "muted cls-seq-empty" }, "还没有添加序列步骤，点击右上角「➕ 添加一页」开始编排，或从上方预置一键展开。"));
    } else {
      draft.sequence.forEach((code, i) => {
        const it = layoutMap.get(code);
        const missing = layoutMap.size > 0 && !it;
        const thumb = it ? resourceThumbUrl(it) : "";
        const row = el("div", {
          class: "cls-seq-row" + (missing ? " is-invalid" : ""),
          draggable: "true",
        },
          el("span", { class: "cls-seq-handle", title: "拖动排序" }, "⋮⋮"),
          el("span", { class: "badge mono cls-seq-idx" }, `第 ${i + 1} 步`),
          thumb ? el("img", { src: thumb, alt: code, class: "cls-seq-thumb" }) : el("span", { class: "cls-seq-thumb is-empty" }, code),
          el("div", { class: "col", style: { flex: "1", minWidth: "0", gap: "1px" } },
            el("span", { class: "mono", style: { fontSize: "12.5px", fontWeight: "700" } }, code),
            el("span", { class: "muted", style: { fontSize: "11.5px", whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" } }, missing ? "当前图型库不存在" : resourceName(it))
          ),
          el("div", { class: "row", style: { gap: "4px", flexShrink: "0" } },
            el("button", {
              type: "button",
              class: "btn btn-sm",
              disabled: i === 0,
              title: "上移",
              onClick: () => {
                const next = draft.sequence.slice();
                [next[i - 1], next[i]] = [next[i], next[i - 1]];
                draft.sequence = next;
                renderAll();
              },
            }, "↑"),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              disabled: i === draft.sequence.length - 1,
              title: "下移",
              onClick: () => {
                const next = draft.sequence.slice();
                [next[i], next[i + 1]] = [next[i + 1], next[i]];
                draft.sequence = next;
                renderAll();
              },
            }, "↓"),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              title: "更换这一步图型",
              onClick: () => openMultiLayoutPicker({
                title: `更换第 ${i + 1} 步图型`,
                items: layouts,
                single: true,
                onConfirm: ([picked]) => {
                  if (!picked) return;
                  draft.sequence[i] = picked;
                  renderAll();
                },
              }),
            }, "换"),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              title: "删除这一步",
              onClick: () => {
                draft.sequence.splice(i, 1);
                renderAll();
              },
            }, "×")
          )
        );
        row.addEventListener("dragstart", () => {
          dragFromIdx = i;
          row.classList.add("is-dragging");
        });
        row.addEventListener("dragend", () => {
          dragFromIdx = -1;
          row.classList.remove("is-dragging");
        });
        row.addEventListener("dragover", (e) => {
          e.preventDefault();
          row.classList.add("is-drag-over");
        });
        row.addEventListener("dragleave", () => {
          row.classList.remove("is-drag-over");
        });
        row.addEventListener("drop", (e) => {
          e.preventDefault();
          row.classList.remove("is-drag-over");
          if (dragFromIdx < 0 || dragFromIdx === i) return;
          const next = draft.sequence.slice();
          const [moved] = next.splice(dragFromIdx, 1);
          next.splice(i, 0, moved);
          draft.sequence = next;
          renderAll();
        });
        seqList.appendChild(row);
      });
    }

    const overflowSel = el("select", { class: "select select-sm" },
      ...OVERFLOW_OPTIONS.map((o) => el("option", { value: o.id, selected: draft.overflow === o.id }, o.label))
    );
    overflowSel.addEventListener("change", () => {
      draft.overflow = overflowSel.value;
      renderAll();
    });

    const nodes = [
      el("div", { class: "cls-card" },
        el("div", { class: "row cls-card-head" },
          el("div", { class: "col", style: { gap: "2px" } },
            el("span", { class: "cls-card-title" }, "逐页图型序列"),
            el("span", { class: "muted", style: { fontSize: "11.5px" } }, "可拖拽或用上下箭头调整顺序，最多 40 步。")
          ),
          el("div", { class: "row", style: { gap: "6px" } },
            draft.sequence.length ? el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => {
                draft.sequence = [];
                renderAll();
              },
            }, "清空") : null,
            el("button", {
              type: "button",
              class: "btn btn-sm btn-primary",
              disabled: draft.sequence.length >= 40,
              onClick: () => openMultiLayoutPicker({
                title: "添加一页图型到序列末尾",
                items: layouts,
                allowDuplicates: true,
                onConfirm: ([picked]) => {
                  if (!picked) return;
                  draft.sequence.push(picked);
                  renderAll();
                },
              }),
            }, "➕ 添加一页")
          )
        ),
        seqList,
        el("label", { class: "col", style: { gap: "5px", marginTop: "6px" } },
          el("span", { class: "cls-card-title" }, "当总页数超出序列长度时"),
          overflowSel
        )
      ),
      draft.overflow === "ai_pool" ? renderPoolSection(
        "超出序列后的 AI 候选池",
        "序列用完后的剩余页面会从这里挑选图型。",
        draft.pool,
        (v) => { draft.pool = v; },
        "留空（允许图型库全部未禁用图型）"
      ) : null,
      buildCommonOptions(),
    ].filter(Boolean);
    editorPane.append(...nodes);
  };

  const renderPreview = () => {
    clear(previewPane);
    const items = simulateSequencePreview(draft, previewCount, availableCodes);
    previewPane.append(
      el("div", { class: "row cls-preview-head" },
        el("strong", { style: { fontSize: "13px" } }, `编排示意 · ${previewCount} 页`),
        el("div", { class: "row", style: { gap: "4px" } },
          ...[6, 8, 12].map((cnt) => el("button", {
            type: "button",
            class: "btn btn-sm cls-cnt-btn" + (previewCount === cnt ? " is-active" : ""),
            onClick: () => {
              previewCount = cnt;
              renderPreview();
            },
          }, `${cnt}P`))
        )
      ),
      el("div", { class: "muted", style: { fontSize: "11px", lineHeight: "1.45" } },
        draft.mode === "sequence"
          ? "按你的固定序列精确排布，实际规划会 100% 锁定下方每页图型。"
          : "示意一种合法分配结果；实际规划时 AI 会在各页允许池内按剧情择优。"
      ),
      el("div", { class: "cls-preview-list" },
        ...items.map((p) => {
          const it = layoutMap.get(p.code);
          const thumb = it ? resourceThumbUrl(it) : "";
          return el("div", { class: "cls-prev-card" },
            el("div", { class: "cls-prev-thumb" },
              thumb ? el("img", { src: thumb, alt: p.code }) : el("span", { class: "muted mono" }, p.code || "AI")
            ),
            el("div", { class: "col", style: { flex: "1", minWidth: "0", gap: "2px" } },
              el("div", { class: "row", style: { gap: "5px", alignItems: "center" } },
                el("span", { class: "badge mono cls-prev-page" }, `P${p.index + 1}`),
                el("span", { class: "cls-prev-slot" }, p.slotLabel),
                p.pinned ? el("span", { class: "badge cls-prev-pin" }, "固定") : (p.poolSize > 1 ? el("span", { class: "muted", style: { fontSize: "10.5px" } }, `${p.poolSize}选1`) : el("span", { class: "badge cls-prev-pin" }, "唯一"))
              ),
              el("div", { class: "mono cls-prev-code" }, p.code || "自动选择"),
              it ? el("div", { class: "muted cls-prev-name" }, resourceName(it)) : null
            )
          );
        })
      )
    );
  };

  const renderAll = () => {
    renderInvalidBanner();
    renderModeTabs();
    renderEditor();
    renderPreview();
  };

  const body = el("div", { class: "cls-body" },
    presetBar,
    invalidBanner,
    modeTabs,
    el("div", { class: "cls-layout" }, editorPane, previewPane)
  );

  renderPresetBar();
  renderAll();

  const footerNodes = [];
  if (typeof onResetPreset === "function") {
    footerNodes.push(el("button", {
      type: "button",
      class: "btn",
      onClick: () => {
        onResetPreset();
        dlg?._closeSelf?.();
      },
    }, "切回预置"));
  }
  footerNodes.push(
    el("button", { type: "button", class: "btn", onClick: () => dlg?._closeSelf?.() }, "取消"),
    el("button", {
      type: "button",
      class: "btn btn-primary",
      onClick: () => {
        if (draft.mode === "sequence" && draft.sequence.length === 0) {
          toast("固定序列模式下请至少添加 1 个图型", { type: "warn" });
          return;
        }
        onApply?.(normalizeCustomLayoutStrategy(draft));
        dlg?._closeSelf?.();
      },
    }, "应用自定义策略")
  );

  dlg = showStackedModal("🎛️ 自定义图型编排策略", body, footerNodes, { className: "cls-modal" });

  // Load user-saved presets asynchronously.
  api("GET", "/api/mine/layout-strategies")
    .then((res) => {
      savedPresets = Array.isArray(res?.strategies) ? res.strategies : [];
      renderPresetBar();
    })
    .catch(() => {});

  return dlg;
}
