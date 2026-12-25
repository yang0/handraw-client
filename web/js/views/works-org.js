// Works Organization UI helpers (#862):
// - Left collapsible sidebar (Smart views, virtual collections with drag-drop, tag cloud)
// - Collection editor modal (name, color dot, icon)
// - Pick collection modal & batch tag modal
// - AI Smart Auto-Organize preview & apply modal
// - Date timeline heading formatter
import { api, clear, closeModal, confirmModal, el, localImg, showModal, showStackedModal, toast } from "../api.js";

export const ORG_COLORS = [
  "#B74227", "#2E6F4E", "#3B5B8A", "#B07D2B", "#7C4A7A", "#5C6670",
];

export const ORG_ICONS = [
  "📁", "🎨", "📖", "🛍️", "✨", "🔥", "👤", "🌿",
];

export const ORG_DRAG_MIME = "application/x-handraw-runs";

export function formatDateGroupHeading(isoStr) {
  if (!isoStr) return "更早作品";
  const dt = new Date(isoStr);
  if (!Number.isFinite(dt.getTime())) return "更早作品";
  const now = new Date();
  const y = dt.getFullYear();
  const m = String(dt.getMonth() + 1).padStart(2, "0");
  const d = String(dt.getDate()).padStart(2, "0");
  const key = `${y}-${m}-${d}`;
  const todayKey = `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, "0")}-${String(now.getDate()).padStart(2, "0")}`;
  const yest = new Date(now.getFullYear(), now.getMonth(), now.getDate() - 1);
  const yestKey = `${yest.getFullYear()}-${String(yest.getMonth() + 1).padStart(2, "0")}-${String(yest.getDate()).padStart(2, "0")}`;
  if (key === todayKey) return `今天 · ${key}`;
  if (key === yestKey) return `昨天 · ${key}`;
  return `${y}年${m}月`;
}

export function dateGroupBucketKey(isoStr) {
  if (!isoStr) return "earlier";
  const dt = new Date(isoStr);
  if (!Number.isFinite(dt.getTime())) return "earlier";
  const now = new Date();
  const y = dt.getFullYear();
  const m = String(dt.getMonth() + 1).padStart(2, "0");
  const d = String(dt.getDate()).padStart(2, "0");
  const key = `${y}-${m}-${d}`;
  const todayKey = `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, "0")}-${String(now.getDate()).padStart(2, "0")}`;
  const yest = new Date(now.getFullYear(), now.getMonth(), now.getDate() - 1);
  const yestKey = `${yest.getFullYear()}-${String(yest.getMonth() + 1).padStart(2, "0")}-${String(yest.getDate()).padStart(2, "0")}`;
  if (key === todayKey) return `today:${key}`;
  if (key === yestKey) return `yest:${key}`;
  return `month:${y}-${m}`;
}

export function parseTagInput(raw) {
  const seen = new Set();
  const out = [];
  String(raw || "")
    .split(/[,，\s;；]+/)
    .forEach((p) => {
      const clean = p.replace(/^[#＃]+/, "").trim();
      if (!clean) return;
      const low = clean.toLowerCase();
      if (seen.has(low)) return;
      seen.add(low);
      out.push(clean.slice(0, 28));
    });
  return out;
}

function closeModalHandle(handle, stacked) {
  if (stacked) {
    if (handle && typeof handle._closeSelf === "function") handle._closeSelf();
    else if (handle && typeof handle.close === "function") handle.close();
  } else {
    closeModal();
  }
}

export function openCollectionEditorModal({ collection = null, stacked = false, onSaved = null } = {}) {
  const isEdit = Boolean(collection?.id);
  let color = collection?.color || ORG_COLORS[0];
  let icon = collection?.icon || ORG_ICONS[0];
  const nameIn = el("input", {
    class: "input",
    value: collection?.name || "",
    placeholder: "如：小红书爆款封面、角色定妆、客户A项目…",
    maxlength: "40",
  });

  const colorRow = el("div", { class: "wk-swatch-row" });
  const renderSwatches = () => {
    clear(colorRow);
    ORG_COLORS.forEach((hex) => {
      colorRow.appendChild(el("button", {
        type: "button",
        class: "wk-color-swatch" + (color === hex ? " is-active" : ""),
        style: { background: hex },
        title: hex,
        onClick: () => { color = hex; renderSwatches(); },
      }));
    });
  };
  renderSwatches();

  const iconRow = el("div", { class: "wk-swatch-row" });
  const renderIcons = () => {
    clear(iconRow);
    ORG_ICONS.forEach((ic) => {
      iconRow.appendChild(el("button", {
        type: "button",
        class: "wk-icon-swatch" + (icon === ic ? " is-active" : ""),
        onClick: () => { icon = ic; renderIcons(); },
      }, ic));
    });
  };
  renderIcons();

  const body = el("div", { class: "col", style: { gap: "12px" } },
    el("label", { class: "col", style: { gap: "5px" } },
      el("span", { class: "muted", style: { fontSize: "12px" } }, "作品集名称（虚拟分组，不搬动硬盘原图）"),
      nameIn
    ),
    el("div", { class: "col", style: { gap: "5px" } },
      el("span", { class: "muted", style: { fontSize: "12px" } }, "色标"),
      colorRow
    ),
    el("div", { class: "col", style: { gap: "5px" } },
      el("span", { class: "muted", style: { fontSize: "12px" } }, "图标"),
      iconRow
    )
  );

  const modalFn = stacked ? showStackedModal : showModal;
  let handle = null;
  const closeSelf = () => closeModalHandle(handle, stacked);

  const submit = async () => {
    const name = nameIn.value.trim();
    if (!name) {
      toast("请输入作品集名称", { type: "warn" });
      nameIn.focus();
      return;
    }
    try {
      const res = isEdit
        ? await api("PATCH", `/api/works/collections/${encodeURIComponent(collection.id)}`, { name, color, icon })
        : await api("POST", "/api/works/collections", { name, color, icon });
      closeSelf();
      toast(isEdit ? `✓ 已更新作品集「${name}」` : `✓ 已创建作品集「${name}」`);
      if (typeof onSaved === "function") await onSaved(res?.collection || null);
    } catch (e) {
      toast(e?.message || "保存作品集失败", { type: "error" });
    }
  };

  nameIn.addEventListener("keydown", (e) => {
    if (e.key === "Enter" && !e.isComposing) {
      e.preventDefault();
      void submit();
    }
  });

  const footer = [
    el("button", { type: "button", class: "btn", onClick: closeSelf }, "取消"),
    el("button", { type: "button", class: "btn btn-primary", onClick: () => void submit() }, isEdit ? "保存修改" : "创建作品集"),
  ];
  handle = modalFn(isEdit ? "编辑作品集" : "新建作品集", body, footer, { className: "modal-wk-compact" });
  setTimeout(() => nameIn.focus(), 40);
}

export function openPickCollectionModal({ collections = [], runIds = [], initialSelectedIds = [], suggestedName = "", stacked = false, onDone = null } = {}) {
  const ids = Array.from(new Set((runIds || []).filter(Boolean)));
  if (!ids.length) return;
  const checked = new Set(initialSelectedIds || []);
  const cleanSuggest = String(suggestedName || "").trim();
  const newNameIn = el("input", {
    class: "input input-sm",
    placeholder: cleanSuggest ? `或新建作品集（如：${cleanSuggest}）…` : "或直接新建作品集名称…",
    style: { flex: "1" },
  });
  const localCols = [...collections];
  const hasSameName = cleanSuggest && localCols.some((c) => String(c.name || "").trim().toLowerCase() === cleanSuggest.toLowerCase());
  const filterIn = localCols.length > 8
    ? el("input", { class: "input input-sm", type: "search", autocomplete: "off", placeholder: "筛选作品集…" })
    : null;

  const listWrap = el("div", { class: "wk-pick-list" });

  const renderList = () => {
    clear(listWrap);
    const q = filterIn ? filterIn.value.trim().toLowerCase() : "";
    const shown = q ? localCols.filter((c) => String(c.name || "").toLowerCase().includes(q)) : localCols;
    if (!localCols.length) {
      listWrap.appendChild(el("div", { class: "muted", style: { padding: "12px", textAlign: "center", fontSize: "12px" } }, "还没有作品集，在下方输入名称直接新建"));
      return;
    }
    if (!shown.length) {
      listWrap.appendChild(el("div", { class: "muted", style: { padding: "12px", textAlign: "center", fontSize: "12px" } }, "没有匹配的作品集"));
      return;
    }
    shown.forEach((c) => {
      const cb = el("input", { type: "checkbox" });
      cb.checked = checked.has(c.id);
      cb.addEventListener("change", () => {
        if (cb.checked) checked.add(c.id);
        else checked.delete(c.id);
      });
      listWrap.appendChild(el("label", { class: "wk-pick-row" },
        cb,
        el("span", { class: "wk-col-dot", style: { background: c.color || "#B74227" } }),
        el("span", { class: "wk-pick-name" }, `${c.icon || "📁"} ${c.name}`),
        el("span", { class: "muted", style: { fontSize: "11px" } }, String(c.runCount || 0))
      ));
    });
  };
  if (filterIn) {
    filterIn.addEventListener("input", renderList);
  }
  renderList();

  let handle = null;
  const closeSelf = () => closeModalHandle(handle, stacked);
  const modalFn = stacked ? showStackedModal : showModal;

  const quickCreateBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    onClick: async () => {
      const name = newNameIn.value.trim();
      if (!name) return;
      try {
        const res = await api("POST", "/api/works/collections", {
          name,
          color: ORG_COLORS[localCols.length % ORG_COLORS.length],
          icon: "📁",
        });
        if (res?.collection?.id) {
          localCols.push(res.collection);
          checked.add(res.collection.id);
          newNameIn.value = "";
          if (filterIn) filterIn.value = "";
          renderList();
        }
      } catch (e) {
        toast(e?.message || "创建失败", { type: "error" });
      }
    },
  }, "＋ 新建");

  const suggestCreateBtn = (cleanSuggest && !hasSameName)
    ? el("button", {
        type: "button",
        class: "wk-suggest-create-btn",
        onClick: async () => {
          suggestCreateBtn.disabled = true;
          try {
            const res = await api("POST", "/api/works/collections", {
              name: cleanSuggest,
              color: ORG_COLORS[localCols.length % ORG_COLORS.length],
              icon: "📁",
            });
            const cid = res?.collection?.id;
            if (!cid) throw new Error("创建作品集失败");
            await api("POST", `/api/works/collections/${encodeURIComponent(cid)}/items`, { runIds: ids, action: "add" });
            closeSelf();
            toast(`✓ 已新建「${cleanSuggest}」并归入 ${ids.length} 组作品`);
            if (typeof onDone === "function") await onDone();
          } catch (e) {
            suggestCreateBtn.disabled = false;
            toast(e?.message || "创建并归入失败", { type: "error" });
          }
        },
      }, `✨ 直接按「${cleanSuggest}」新建并归入 (${ids.length} 组)`)
    : null;

  const body = el("div", { class: "col", style: { gap: "10px" } },
    el("div", { class: "muted", style: { fontSize: "12px" } }, `将选中的 ${ids.length} 组作品加入以下作品集（支持多选，不移动磁盘原图）：`),
    filterIn,
    listWrap,
    el("div", { class: "row", style: { gap: "6px" } }, newNameIn, quickCreateBtn),
    suggestCreateBtn
  );

  const submit = async () => {
    try {
      // Allow inline create on confirm if user typed a name without clicking "＋ 新建"
      const pendingName = newNameIn.value.trim();
      if (pendingName) {
        const res = await api("POST", "/api/works/collections", {
          name: pendingName,
          color: ORG_COLORS[localCols.length % ORG_COLORS.length],
          icon: "📁",
        });
        if (res?.collection?.id) checked.add(res.collection.id);
      }
      const addCols = Array.from(checked);
      if (!addCols.length && !initialSelectedIds.length) {
        toast("请至少勾选或新建一个作品集", { type: "warn" });
        return;
      }
      for (const cid of addCols) {
        if (!initialSelectedIds.includes(cid) || ids.length > 1) {
          await api("POST", `/api/works/collections/${encodeURIComponent(cid)}/items`, { runIds: ids, action: "add" });
        }
      }
      if (ids.length === 1 && initialSelectedIds.length) {
        for (const oldId of initialSelectedIds) {
          if (!checked.has(oldId)) {
            await api("POST", `/api/works/collections/${encodeURIComponent(oldId)}/items`, { runIds: ids, action: "remove" });
          }
        }
      }
      closeSelf();
      toast(`✓ 已更新 ${ids.length} 组作品的作品集归属`);
      if (typeof onDone === "function") await onDone();
    } catch (e) {
      toast(e?.message || "更新作品集失败", { type: "error" });
    }
  };

  handle = modalFn("加入作品集", body, [
    el("button", { type: "button", class: "btn", onClick: closeSelf }, "取消"),
    el("button", { type: "button", class: "btn btn-primary", onClick: () => void submit() }, "确认保存"),
  ], { className: "modal-wk-compact" });
}

export function openBatchTagModal({ existingTags = [], runIds = [], currentTags = [], suggestedTags = [], stacked = false, onDone = null } = {}) {
  const ids = Array.from(new Set((runIds || []).filter(Boolean)));
  if (!ids.length) return;
  const modeAdd = ids.length > 1;
  const pendingAdd = [];
  const toRemove = new Set();
  const hasLower = (arr, t) => arr.some((x) => x.toLowerCase() === t.toLowerCase());

  const chipInputBox = el("div", { class: "wk-chip-input-box" });
  const tagIn = el("input", {
    class: "wk-chip-input-field",
    placeholder: "输入标签后按回车或逗号…",
  });
  const quickWrap = el("div", { class: "wk-tag-cloud" });
  const saveBtn = el("button", { type: "button", class: "btn btn-primary" }, "保存标签");

  const syncSaveLabel = () => {
    const addN = pendingAdd.length;
    const rmN = toRemove.size;
    if (addN && rmN) saveBtn.textContent = `保存标签（+${addN} / -${rmN}）`;
    else if (addN) saveBtn.textContent = `保存标签（+${addN}）`;
    else if (rmN) saveBtn.textContent = `保存标签（-${rmN}）`;
    else saveBtn.textContent = "保存标签";
  };

  const renderPendingChips = () => {
    clear(chipInputBox);
    pendingAdd.forEach((tag, idx) => {
      const rmBtn = el("button", {
        type: "button",
        class: "wk-chip-rm",
        "aria-label": `移除 ${tag}`,
        onClick: (e) => {
          e.stopPropagation();
          pendingAdd.splice(idx, 1);
          renderPendingChips();
          renderQuickTags();
          syncSaveLabel();
          tagIn.focus();
        },
      }, "×");
      chipInputBox.appendChild(el("span", { class: "wk-tag-chip is-active is-static" }, `#${tag}`, rmBtn));
    });
    chipInputBox.appendChild(tagIn);
  };

  chipInputBox.addEventListener("click", (e) => {
    if (e.target === chipInputBox) tagIn.focus();
  });

  const pushTokens = (raw) => {
    const parsed = parseTagInput(raw);
    let changed = false;
    parsed.forEach((t) => {
      if (!hasLower(pendingAdd, t) && !hasLower(currentTags, t)) {
        pendingAdd.push(t);
        changed = true;
      } else if (hasLower(currentTags, t)) {
        const existing = currentTags.find((x) => x.toLowerCase() === t.toLowerCase());
        if (existing && toRemove.has(existing)) {
          toRemove.delete(existing);
          changed = true;
        }
      }
    });
    if (changed) {
      renderPendingChips();
      renderQuickTags();
      syncSaveLabel();
    }
    return changed;
  };

  const renderQuickTags = () => {
    clear(quickWrap);
    const orderedQuick = [];
    const seenQuick = new Set();
    (suggestedTags || []).forEach((st) => {
      const clean = String(st || "").replace(/^[#＃]+/, "").trim();
      if (!clean || seenQuick.has(clean.toLowerCase())) return;
      seenQuick.add(clean.toLowerCase());
      orderedQuick.push(clean);
    });
    (existingTags || []).forEach((tc) => {
      const clean = String(typeof tc === "string" ? tc : tc.tag || "").trim();
      if (!clean || seenQuick.has(clean.toLowerCase())) return;
      seenQuick.add(clean.toLowerCase());
      orderedQuick.push(clean);
    });
    orderedQuick.slice(0, 20).forEach((tag) => {
      const isPicked = hasLower(pendingAdd, tag);
      const isCurrent = hasLower(currentTags, tag) && !Array.from(toRemove).some((x) => x.toLowerCase() === tag.toLowerCase());
      quickWrap.appendChild(el("button", {
        type: "button",
        class: "wk-tag-chip" + (isPicked ? " is-active" : ""),
        title: isCurrent ? "当前作品已有此标签" : (isPicked ? "点击取消添加" : "点击加入待添加列表"),
        onClick: () => {
          if (isPicked) {
            const idx = pendingAdd.findIndex((x) => x.toLowerCase() === tag.toLowerCase());
            if (idx >= 0) pendingAdd.splice(idx, 1);
          } else if (isCurrent) {
            return;
          } else {
            const existing = currentTags.find((x) => x.toLowerCase() === tag.toLowerCase());
            if (existing && toRemove.has(existing)) toRemove.delete(existing);
            else pendingAdd.push(tag);
          }
          renderPendingChips();
          renderQuickTags();
          syncSaveLabel();
          tagIn.focus();
        },
      }, isPicked ? `✓ ${tag}` : `#${tag}`));
    });
  };

  renderPendingChips();
  renderQuickTags();
  syncSaveLabel();

  const curWrap = currentTags.length ? el("div", { class: "col", style: { gap: "5px" } },
    el("span", { class: "muted", style: { fontSize: "12px" } }, "已有标签（点击标记移除）："),
    el("div", { class: "wk-tag-cloud" },
      ...currentTags.map((t) => {
        const btn = el("button", {
          type: "button",
          class: "wk-tag-chip is-active",
          onClick: () => {
            if (toRemove.has(t)) {
              toRemove.delete(t);
              btn.classList.remove("is-removing");
              btn.textContent = `#${t} ×`;
            } else {
              toRemove.add(t);
              btn.classList.add("is-removing");
              btn.textContent = `已标删 ${t}`;
            }
            renderQuickTags();
            syncSaveLabel();
          },
        }, `#${t} ×`);
        return btn;
      })
    )
  ) : null;

  const body = el("div", { class: "col", style: { gap: "11px" } },
    el("div", { class: "muted", style: { fontSize: "12px" } },
      modeAdd ? `为选中的 ${ids.length} 组作品批量添加标签：` : "管理本组作品的标签："
    ),
    chipInputBox,
    curWrap,
    existingTags.length ? el("div", { class: "col", style: { gap: "5px" } },
      el("span", { class: "muted", style: { fontSize: "12px" } }, "常用标签（点击切换加入）："),
      quickWrap
    ) : null
  );

  let handle = null;
  const closeSelf = () => closeModalHandle(handle, stacked);
  const modalFn = stacked ? showStackedModal : showModal;

  const submit = async () => {
    const tail = tagIn.value.trim();
    if (tail) {
      pushTokens(tail);
      tagIn.value = "";
    }
    const addList = [...pendingAdd];
    const removeList = Array.from(toRemove);
    if (!addList.length && !removeList.length) {
      closeSelf();
      return;
    }
    saveBtn.disabled = true;
    try {
      await api("POST", "/api/works/batch-tags", { runIds: ids, add: addList, remove: removeList });
      closeSelf();
      toast("✓ 标签已更新");
      if (typeof onDone === "function") await onDone();
    } catch (e) {
      saveBtn.disabled = false;
      toast(e?.message || "更新标签失败", { type: "error" });
    }
  };

  saveBtn.addEventListener("click", () => void submit());
  tagIn.addEventListener("input", () => {
    if (/[,，;；]/.test(tagIn.value)) {
      pushTokens(tagIn.value);
      tagIn.value = "";
    }
  });
  tagIn.addEventListener("keydown", (e) => {
    if (e.isComposing) return;
    if (e.key === "Enter") {
      e.preventDefault();
      if (tagIn.value.trim()) {
        pushTokens(tagIn.value);
        tagIn.value = "";
      } else {
        void submit();
      }
    } else if (e.key === "Backspace" && !tagIn.value && pendingAdd.length) {
      pendingAdd.pop();
      renderPendingChips();
      renderQuickTags();
      syncSaveLabel();
    }
  });

  handle = modalFn(modeAdd ? `批量打标签 (${ids.length} 组)` : "编辑作品标签", body, [
    el("button", { type: "button", class: "btn", onClick: closeSelf }, "取消"),
    saveBtn,
  ], { className: "modal-wk-compact" });
  setTimeout(() => tagIn.focus(), 40);
}

export function openAIOrganizeModal({ scope = "unorganized", onApplied = null } = {}) {
  const container = el("div", { class: "col wk-ai-org-modal" });
  const footHost = [];

  const applyBtn = el("button", { type: "button", class: "btn btn-primary", disabled: true }, "应用所选方案");
  const cancelBtn = el("button", { type: "button", class: "btn", onClick: closeModal }, "关闭");
  footHost.push(cancelBtn, applyBtn);

  showModal("✨ AI 一键智能归类", container, footHost, { className: "modal-wk-ai" });

  let proposalRows = [];
  let currentScope = scope || "unorganized";
  let hasPlanned = false;
  let isLoading = false;

  const quickChips = [
    "按题材与用途分组",
    "按画风分组",
    "按项目/角色拆开",
    "按发布平台分类",
    "按月份归档",
    "按生图模型分组",
  ];

  const reqBox = el("div", { class: "wk-ai-req-box" });
  const resultHost = el("div", { class: "col wk-ai-result-host" });

  const scopeUnorgBtn = el("button", { type: "button", class: "btn btn-sm" }, "仅未归类");
  const scopeAllBtn = el("button", { type: "button", class: "btn btn-sm" }, "全部近期作品");
  const syncScopeButtons = () => {
    scopeUnorgBtn.classList.toggle("btn-primary", currentScope === "unorganized");
    scopeAllBtn.classList.toggle("btn-primary", currentScope === "all");
  };
  scopeUnorgBtn.addEventListener("click", () => {
    currentScope = "unorganized";
    syncScopeButtons();
  });
  scopeAllBtn.addEventListener("click", () => {
    currentScope = "all";
    syncScopeButtons();
  });
  syncScopeButtons();

  const instInput = el("textarea", {
    class: "input",
    rows: "2",
    placeholder: "可选：输入你的归类需求，例如“按小红书选题和角色设定分开，名称简短好记”或“按画风分组，并打上对应风格标签”",
    style: { resize: "vertical", minHeight: "56px", fontSize: "13px", lineHeight: "1.45" },
  });

  const planBtn = el("button", { type: "button", class: "btn btn-primary btn-sm" }, "✨ 开始 AI 归类");
  const syncPlanBtn = () => {
    planBtn.disabled = isLoading;
    if (isLoading) {
      planBtn.textContent = "规划中…";
    } else {
      planBtn.textContent = hasPlanned ? "🔄 按新需求重新规划" : "✨ 开始 AI 归类";
    }
  };

  const chipRow = el("div", { class: "wk-ai-req-chips" },
    ...quickChips.map((label) =>
      el("button", {
        type: "button",
        class: "wk-tag-chip",
        onClick: () => {
          instInput.value = label;
          instInput.focus();
        },
      }, label)
    )
  );

  reqBox.append(
    el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
      el("span", { style: { fontWeight: "700", fontSize: "13px" } }, "归类范围与自定义需求"),
      el("div", { class: "row", style: { gap: "4px" } }, scopeUnorgBtn, scopeAllBtn)
    ),
    instInput,
    el("div", { class: "wk-ai-req-foot" },
      chipRow,
      planBtn
    )
  );

  const renderIdle = () => {
    clear(resultHost);
    resultHost.appendChild(el("div", { class: "wk-ai-idle" },
      el("div", { style: { fontWeight: "600", fontSize: "13px" } }, "输入需求或直接点「✨ 开始 AI 归类」"),
      el("div", { class: "muted", style: { fontSize: "12px" } }, "支持 Ctrl+Enter 快速启动 · 仅生成逻辑作品集方案，不会移动或删除本地原图")
    ));
  };

  const loadPlan = async () => {
    if (isLoading) return;
    isLoading = true;
    syncPlanBtn();
    applyBtn.disabled = true;
    applyBtn.textContent = "应用所选方案";
    proposalRows = [];

    clear(resultHost);
    resultHost.appendChild(el("div", { class: "wk-ai-loading" },
      el("span", { class: "agp-uiguide-spin", "aria-hidden": "true" }),
      el("div", { class: "col", style: { gap: "3px" } },
        el("strong", null, "正在根据你的需求分析作品标题、提示词、画风与来源…"),
        el("span", { class: "muted", style: { fontSize: "12px" } }, "纯逻辑归类，绝不移动或删除你的本地原图")
      )
    ));

    try {
      const instruction = instInput.value.trim();
      const res = await api("POST", "/api/works/ai-organize/plan", {
        scope: currentScope,
        limit: 120,
        instruction,
      });
      hasPlanned = true;
      clear(resultHost);

      resultHost.appendChild(el("div", { class: "muted", style: { fontSize: "12.5px" } },
        res?.summary || `已分析 ${res?.totalRuns || 0} 组作品`
      ));

      const cols = Array.isArray(res?.collections) ? res.collections : [];
      if (!cols.length) {
        resultHost.appendChild(el("div", { class: "card muted", style: { textAlign: "center", padding: "24px" } },
          "当前范围没有需要整理的作品。"
        ));
        return;
      }

      if (res?.degraded) {
        resultHost.appendChild(el("div", { class: "wk-ai-hint" },
          "提示：当前未配置可用文本大模型，已使用本地智能规则生成归类方案（支持按月份、画风、模型或题材），你仍可自由修改名称或取消勾选。"
        ));
      }

      proposalRows = cols.map((c) => ({ ...c, selected: true, editName: c.name }));
      const listEl = el("div", { class: "wk-ai-plan-list" });
      proposalRows.forEach((row) => {
        const cb = el("input", { type: "checkbox", checked: true });
        const nameIn = el("input", { class: "input input-sm", value: row.editName, style: { fontWeight: "700", maxWidth: "220px" } });
        nameIn.addEventListener("input", () => { row.editName = nameIn.value; });
        cb.addEventListener("change", () => {
          row.selected = cb.checked;
          card.classList.toggle("is-dimmed", !row.selected);
          syncApplyLabel();
        });

        const thumbs = Array.isArray(row.sampleThumbs) && row.sampleThumbs.length
          ? el("div", { class: "wk-ai-plan-thumbs" },
            ...row.sampleThumbs.map((p) => el("img", { src: localImg(p, 160), alt: "", loading: "lazy" }))
          )
          : null;

        const tagsEl = Array.isArray(row.tags) && row.tags.length
          ? el("div", { class: "wk-tag-cloud" },
            ...row.tags.map((t) => el("span", { class: "wk-tag-chip is-static" }, `#${t}`))
          )
          : null;

        const card = el("div", { class: "wk-ai-plan-card" },
          el("div", { class: "wk-ai-plan-head" },
            cb,
            el("span", { class: "wk-col-dot", style: { background: row.color || "#B74227" } }),
            el("span", null, row.icon || "📁"),
            nameIn,
            el("span", { class: "badge" }, `${row.runIds?.length || 0} 组`)
          ),
          row.reason ? el("div", { class: "muted", style: { fontSize: "12px" } }, row.reason) : null,
          tagsEl,
          thumbs
        );
        listEl.appendChild(card);
      });
      resultHost.appendChild(listEl);

      const syncApplyLabel = () => {
        const picked = proposalRows.filter((r) => r.selected);
        const totalRuns = picked.reduce((acc, r) => acc + (r.runIds?.length || 0), 0);
        applyBtn.disabled = picked.length === 0;
        applyBtn.textContent = picked.length ? `应用 ${picked.length} 个作品集（${totalRuns} 组）` : "请至少勾选 1 个分组";
      };
      syncApplyLabel();
    } catch (e) {
      clear(resultHost);
      resultHost.appendChild(el("div", { class: "card muted" }, `生成归类方案失败：${e?.message || "请重试"}`));
    } finally {
      isLoading = false;
      syncPlanBtn();
    }
  };

  planBtn.addEventListener("click", () => void loadPlan());
  instInput.addEventListener("keydown", (e) => {
    if ((e.ctrlKey || e.metaKey) && e.key === "Enter" && !e.isComposing) {
      e.preventDefault();
      void loadPlan();
    }
  });

  applyBtn.addEventListener("click", async () => {
    const picked = proposalRows
      .filter((r) => r.selected && (r.editName || r.name).trim())
      .map((r) => ({
        name: (r.editName || r.name).trim(),
        color: r.color,
        icon: r.icon,
        tags: r.tags || [],
        runIds: r.runIds || [],
      }));
    if (!picked.length) return;
    applyBtn.disabled = true;
    applyBtn.textContent = "归档中…";
    try {
      const res = await api("POST", "/api/works/ai-organize/apply", { collections: picked });
      closeModal();
      toast(`✓ 已归档 ${res?.assignedRuns || 0} 组作品（新建 ${res?.collectionsCreated || 0} 个作品集）`);
      if (typeof onApplied === "function") await onApplied(res);
    } catch (e) {
      applyBtn.disabled = false;
      toast(e?.message || "应用归类失败", { type: "error" });
    }
  });

  container.append(reqBox, resultHost);
  renderIdle();
  setTimeout(() => instInput.focus(), 40);
}

const sidebarUiState = {
  colsCollapsed: false,
  tagsCollapsed: false,
  tagsExpanded: false,
};

export function openTrashModal({ onRestored = null } = {}) {
  const container = el("div", { class: "col wk-ai-org-modal" });
  const selectedIds = new Set();
  let items = [];
  let handle = null;

  const summaryEl = el("span", { class: "muted", style: { fontSize: "12.5px" } }, "加载回收站…");
  const selAllBtn = el("button", { type: "button", class: "btn btn-sm", disabled: true }, "全选");
  const restoreBatchBtn = el("button", { type: "button", class: "btn btn-sm btn-primary", disabled: true }, "♻ 批量还原");
  const purgeAllBtn = el("button", { type: "button", class: "btn btn-sm btn-danger", disabled: true }, "🗑 清空回收站");
  const openDirBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    onClick: async () => {
      try {
        const res = await api("POST", "/api/works/open-trash", {});
        if (res?.opened === false && res?.path) toast(`回收站目录：${res.path}`);
      } catch (e) { toast(e?.message || "打开回收站目录失败", { type: "error" }); }
    },
  }, "📂 打开目录");

  const topBar = el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap", flexShrink: "0" } },
    summaryEl,
    el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } }, selAllBtn, restoreBatchBtn, purgeAllBtn, openDirBtn)
  );
  const listHost = el("div", { class: "wk-ai-plan-list" });
  container.append(topBar, listHost);

  const syncButtons = () => {
    const hasItems = items.length > 0;
    const selCount = selectedIds.size;
    summaryEl.textContent = hasItems
      ? `回收站共 ${items.length} 组软删除作品${selCount ? ` · 已选 ${selCount} 组` : ""}`
      : "回收站为空";
    selAllBtn.disabled = !hasItems;
    selAllBtn.textContent = hasItems && selCount === items.length ? "取消全选" : "全选";
    restoreBatchBtn.disabled = selCount === 0;
    restoreBatchBtn.textContent = selCount ? `♻ 还原所选 (${selCount})` : "♻ 批量还原";
    purgeAllBtn.disabled = !hasItems;
  };

  const renderList = () => {
    clear(listHost);
    if (!items.length) {
      listHost.appendChild(el("div", { class: "wk-ai-idle", style: { gridColumn: "1 / -1" } },
        el("strong", { style: { fontSize: "13px" } }, "回收站里干干净净"),
        el("span", { class: "muted", style: { fontSize: "12px" } }, "误删的作品会暂存在这里，随时可以一键还原到原位置。")
      ));
      syncButtons();
      return;
    }
    items.forEach((run) => {
      const doneImgs = (run.images || []).filter((im) => im.status === "done" && im.path);
      const firstIm = doneImgs[0];
      const cb = el("input", { type: "checkbox" });
      cb.checked = selectedIds.has(run.id);
      cb.addEventListener("change", () => {
        if (cb.checked) selectedIds.add(run.id);
        else selectedIds.delete(run.id);
        syncButtons();
      });
      const delAt = run.deletedAt ? String(run.deletedAt).slice(0, 16).replace("T", " ") : "";
      const card = el("div", { class: "wk-ai-plan-card" },
        el("div", { class: "wk-ai-plan-head" },
          cb,
          el("strong", { class: "wk-pick-name", style: { fontSize: "13px" } }, run.title || "未命名作品"),
          el("span", { class: "badge" }, `${doneImgs.length} 张`)
        ),
        firstIm ? el("div", { class: "wk-ai-plan-thumbs", style: { gridTemplateColumns: "1fr" } },
          el("img", { src: localImg(firstIm.thumb || firstIm.path, 320), alt: "", loading: "lazy", style: { aspectRatio: "16 / 9" } })
        ) : null,
        delAt ? el("span", { class: "muted", style: { fontSize: "11px" } }, `删除时间：${delAt}`) : null,
        el("div", { class: "row", style: { justifyContent: "flex-end", gap: "6px" } },
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            onClick: async () => {
              try {
                await api("POST", "/api/works/restore", { ids: [run.id] });
                toast(`✓ 已还原「${run.title || "作品"}」`);
                selectedIds.delete(run.id);
                await loadTrash();
                if (typeof onRestored === "function") await onRestored();
              } catch (e) { toast(e?.message || "还原失败", { type: "error" }); }
            },
          }, "♻ 还原"),
          el("button", {
            type: "button",
            class: "btn btn-sm btn-danger",
            onClick: async () => {
              const ok = await confirmModal({
                title: "彻底删除作品",
                message: `确定永久删除「${run.title || "未命名作品"}」吗？\n\n将同时删除 .trash 内的本地图片文件，无法恢复。`,
                tone: "danger",
                confirmText: "彻底删除",
              });
              if (!ok) return;
              try {
                await api("POST", "/api/works/trash/purge", { ids: [run.id] });
                toast("✓ 已永久删除");
                selectedIds.delete(run.id);
                await loadTrash();
                if (typeof onRestored === "function") await onRestored();
              } catch (e) { toast(e?.message || "彻底删除失败", { type: "error" }); }
            },
          }, "彻底删除")
        )
      );
      listHost.appendChild(card);
    });
    syncButtons();
  };

  const loadTrash = async () => {
    clear(listHost);
    listHost.appendChild(el("div", { class: "wk-ai-loading", style: { gridColumn: "1 / -1" } },
      el("span", { class: "agp-uiguide-spin", "aria-hidden": "true" }),
      el("span", null, "正在读取回收站…")
    ));
    try {
      const res = await api("GET", "/api/works/trash?limit=200");
      items = Array.isArray(res?.items) ? res.items : [];
      const valid = new Set(items.map((r) => r.id));
      Array.from(selectedIds).forEach((id) => { if (!valid.has(id)) selectedIds.delete(id); });
      renderList();
    } catch (e) {
      clear(listHost);
      listHost.appendChild(el("div", { class: "card muted", style: { gridColumn: "1 / -1" } }, `加载回收站失败：${e?.message || "请重试"}`));
    }
  };

  selAllBtn.addEventListener("click", () => {
    if (selectedIds.size === items.length) selectedIds.clear();
    else items.forEach((r) => selectedIds.add(r.id));
    renderList();
  });

  restoreBatchBtn.addEventListener("click", async () => {
    const ids = Array.from(selectedIds);
    if (!ids.length) return;
    restoreBatchBtn.disabled = true;
    try {
      const res = await api("POST", "/api/works/restore", { ids });
      toast(`✓ 已还原 ${res?.restored ?? ids.length} 组作品`);
      selectedIds.clear();
      await loadTrash();
      if (typeof onRestored === "function") await onRestored();
    } catch (e) {
      toast(e?.message || "批量还原失败", { type: "error" });
      syncButtons();
    }
  });

  purgeAllBtn.addEventListener("click", async () => {
    const ok = await confirmModal({
      title: "清空回收站",
      message: `确定永久清空回收站中的全部 ${items.length} 组作品吗？\n\n将永久删除 .trash 内的本地文件，不可恢复。`,
      tone: "danger",
      confirmText: "确认清空",
    });
    if (!ok) return;
    purgeAllBtn.disabled = true;
    try {
      const res = await api("POST", "/api/works/trash/purge", { all: true });
      toast(`✓ 已清空 ${res?.purged ?? 0} 组回收站作品`);
      selectedIds.clear();
      await loadTrash();
      if (typeof onRestored === "function") await onRestored();
    } catch (e) {
      toast(e?.message || "清空回收站失败", { type: "error" });
      syncButtons();
    }
  });

  handle = showModal("🗂 作品回收站", container, [
    el("button", { type: "button", class: "btn", onClick: () => closeModalHandle(handle, false) }, "关闭"),
  ], { className: "modal-wk-ai" });
  void loadTrash();
}

export function renderOrgSidebar({
  facets,
  state,
  onSelectSmart,
  onSelectCollection,
  onToggleTag,
  onCreateCollection,
  onEditCollection,
  onDeleteCollection,
  onDropRunsOnCollection,
  onOpenTrash = null,
  onQuickOrganize = null,
}) {
  const f = facets || { smart: {}, collections: [], tags: [] };
  const smart = f.smart || {};
  const cols = Array.isArray(f.collections) ? f.collections : [];
  const tags = Array.isArray(f.tags) ? f.tags : [];

  const isMissing = Boolean(state.missingOnly);
  const isAll = !isMissing && !state.collectionId && !state.starred && state.outcome !== "hot" && state.days !== 7;
  const isUnorg = !isMissing && state.collectionId === "__unorganized__";
  const isStar = !isMissing && Boolean(state.starred) && !state.collectionId;
  const isHot = !isMissing && state.outcome === "hot" && !state.collectionId;
  const isRecent7 = !isMissing && Number(state.days) === 7 && !state.collectionId;

  const mkSmartBtn = (key, icon, label, count, active) => el("button", {
    type: "button",
    class: "wk-nav-item" + (active ? " is-active" : ""),
    onClick: () => onSelectSmart(key),
  },
    el("span", { class: "wk-nav-ico" }, icon),
    el("span", { class: "wk-nav-label" }, label),
    el("span", { class: "wk-nav-count" }, String(count ?? 0))
  );

  const colNodes = cols.map((c) => {
    const active = state.collectionId === c.id;
    const item = el("div", {
      class: "wk-nav-item wk-col-item" + (active ? " is-active" : ""),
      role: "button",
      tabIndex: "0",
      title: `${c.name}（可直接拖入作品卡片归档）`,
      onClick: () => onSelectCollection(c.id),
      onKeydown: (e) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); onSelectCollection(c.id); } },
    },
      el("span", { class: "wk-col-dot", style: { background: c.color || "#B74227" } }),
      el("span", { class: "wk-nav-label" }, c.name),
      el("span", { class: "wk-nav-count" }, String(c.runCount ?? 0)),
      el("span", { class: "wk-col-acts" },
        el("button", {
          type: "button",
          class: "wk-col-act-btn",
          title: "编辑作品集",
          onClick: (e) => { e.stopPropagation(); onEditCollection(c); },
        }, "✎"),
        el("button", {
          type: "button",
          class: "wk-col-act-btn is-danger",
          title: "删除作品集（仅删分组，不删硬盘原图）",
          onClick: (e) => { e.stopPropagation(); onDeleteCollection(c); },
        }, "×")
      )
    );

    // Drag & drop target (like Eagle / Allusion)
    item.addEventListener("dragover", (e) => {
      if (e.dataTransfer?.types?.includes(ORG_DRAG_MIME)) {
        e.preventDefault();
        e.dataTransfer.dropEffect = "copy";
        item.classList.add("is-drop-target");
      }
    });
    item.addEventListener("dragleave", () => {
      item.classList.remove("is-drop-target");
    });
    item.addEventListener("drop", (e) => {
      item.classList.remove("is-drop-target");
      const raw = e.dataTransfer?.getData(ORG_DRAG_MIME);
      if (!raw) return;
      e.preventDefault();
      try {
        const runIds = JSON.parse(raw);
        if (Array.isArray(runIds) && runIds.length) {
          void onDropRunsOnCollection(c, runIds);
        }
      } catch {}
    });
    return item;
  });

  const SIDEBAR_TAG_LIMIT = 10;
  const activeTagSet = new Set(state.tags || []);
  const allOrderedTags = [
    ...tags.filter((t) => activeTagSet.has(t.tag)),
    ...tags.filter((t) => !activeTagSet.has(t.tag)),
  ];
  const visibleTags = sidebarUiState.tagsExpanded ? allOrderedTags : allOrderedTags.slice(0, SIDEBAR_TAG_LIMIT);
  const hiddenTagCount = Math.max(0, allOrderedTags.length - visibleTags.length);

  const tagNodes = visibleTags.map((t) => {
    const active = activeTagSet.has(t.tag);
    return el("button", {
      type: "button",
      class: "wk-tag-chip" + (active ? " is-active" : ""),
      title: `点击按标签筛选（支持多选交集）· 共 ${t.count} 组`,
      onClick: () => onToggleTag(t.tag),
    }, `#${t.tag} `, el("span", { class: "wk-tag-cnt" }, String(t.count)));
  });

  const sidebarRoot = el("aside", { class: "wk-org-sidebar", "aria-label": "作品组织边栏" });
  const rerenderSidebar = () => {
    const next = renderOrgSidebar({
      facets,
      state,
      onSelectSmart,
      onSelectCollection,
      onToggleTag,
      onCreateCollection,
      onEditCollection,
      onDeleteCollection,
      onDropRunsOnCollection,
      onOpenTrash,
      onQuickOrganize,
    });
    sidebarRoot.replaceWith(next);
  };

  if (allOrderedTags.length > SIDEBAR_TAG_LIMIT) {
    tagNodes.push(el("button", {
      type: "button",
      class: "wk-tag-more-btn",
      onClick: () => {
        sidebarUiState.tagsExpanded = !sidebarUiState.tagsExpanded;
        rerenderSidebar();
      },
    }, sidebarUiState.tagsExpanded ? "收起" : `展开全部 (${allOrderedTags.length})`));
  }

  sidebarRoot.append(
    el("div", { class: "wk-org-sec" },
      el("div", { class: "wk-org-sec-head" }, el("span", null, "智能视图")),
      mkSmartBtn("all", "🖼️", "全部作品", smart.all, isAll),
      el("div", { class: "wk-nav-row-wrap" },
        mkSmartBtn("unorganized", "📥", "未归类", smart.unorganized, isUnorg),
        (Number(smart.unorganized || 0) > 0 && typeof onQuickOrganize === "function")
          ? el("button", {
              type: "button",
              class: "wk-nav-quick-org",
              title: "AI 一键整理未归类作品",
              onClick: (e) => { e.stopPropagation(); onQuickOrganize(); },
            }, "✨整理")
          : null
      ),
      mkSmartBtn("starred", "★", "星标精选", smart.starred, isStar),
      mkSmartBtn("hot", "🔥", "实战小爆", smart.hot, isHot),
      mkSmartBtn("recent7d", "📆", "近 7 天", smart.recent7d, isRecent7),
      (Number(smart.missing || 0) > 0 || isMissing) ? el("button", {
        type: "button",
        class: "wk-nav-item is-warn" + (isMissing ? " is-active" : ""),
        title: "查看本地原图已移动或删除的作品（可重新定位目录、云端找回或清理）",
        onClick: () => onSelectSmart("missing"),
      },
        el("span", { class: "wk-nav-ico" }, "⚠"),
        el("span", { class: "wk-nav-label" }, "缺失原图"),
        el("span", { class: "wk-nav-count" }, String(smart.missing ?? 0))
      ) : null,
      onOpenTrash ? el("button", {
        type: "button",
        class: "wk-nav-item",
        onClick: onOpenTrash,
      },
        el("span", { class: "wk-nav-ico" }, "🗂"),
        el("span", { class: "wk-nav-label" }, "回收站"),
        el("span", { class: "wk-nav-count" }, String(smart.trash ?? 0))
      ) : null
    ),
    el("div", { class: "wk-org-sec" },
      el("div", { class: "wk-org-sec-head" },
        el("button", {
          type: "button",
          class: "wk-org-sec-toggle",
          onClick: () => {
            sidebarUiState.colsCollapsed = !sidebarUiState.colsCollapsed;
            rerenderSidebar();
          },
        },
          el("span", { class: "wk-org-sec-caret" }, sidebarUiState.colsCollapsed ? "▸" : "▾"),
          el("span", null, "我的作品集"),
          cols.length ? el("span", { class: "wk-org-sec-num" }, String(cols.length)) : null
        ),
        el("button", {
          type: "button",
          class: "wk-org-add-btn",
          title: "新建虚拟作品集（不搬动原图）",
          onClick: onCreateCollection,
        }, "＋")
      ),
      sidebarUiState.colsCollapsed
        ? null
        : (colNodes.length
            ? el("div", { class: "wk-col-list" }, ...colNodes)
            : el("div", { class: "wk-org-empty" }, "暂无作品集，点右上「＋」新建，或拖卡片进来归档"))
    ),
    el("div", { class: "wk-org-sec" },
      el("div", { class: "wk-org-sec-head" },
        el("button", {
          type: "button",
          class: "wk-org-sec-toggle",
          onClick: () => {
            sidebarUiState.tagsCollapsed = !sidebarUiState.tagsCollapsed;
            rerenderSidebar();
          },
        },
          el("span", { class: "wk-org-sec-caret" }, sidebarUiState.tagsCollapsed ? "▸" : "▾"),
          el("span", null, "标签云"),
          allOrderedTags.length ? el("span", { class: "wk-org-sec-num" }, String(allOrderedTags.length)) : null
        )
      ),
      sidebarUiState.tagsCollapsed
        ? null
        : (tagNodes.length
            ? el("div", { class: "wk-tag-cloud" }, ...tagNodes)
            : el("div", { class: "wk-org-empty" }, "勾选作品打标签，或用 AI 一键归类自动生成"))
    )
  );
  return sidebarRoot;
}
