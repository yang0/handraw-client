import {
  api as defaultApi,
  clear as defaultClear,
  closeModal as defaultCloseModal,
  copyText,
  el as defaultEl,
  showModal as defaultShowModal,
  toast as defaultToast,
} from "../api.js";

const CUSTOM_NODE_DOC_KIND = "canvas_custom_node";

const VALID_RUNTIMES = new Set(["ai_text", "template"]);
const VALID_OUTPUT_KINDS = new Set(["parameters", "copy", "report"]);
const VALID_FIELD_KINDS = new Set(["text", "textarea", "select", "toggle", "number"]);

const RUNTIME_LABELS = {
  ai_text: "AI 智能处理",
  template: "零成本模板",
};

const OUTPUT_KIND_LABELS = {
  parameters: "结构化参数行",
  copy: "文案内容",
  report: "分析报告",
};

const STARTER_PROMPTS = [
  {
    label: "拆解五端构图参数",
    instruction: "根据输入的画面主题，拆解台式宽屏/笔记本/平板/手机/手表五端壁纸的构图提示词、屏幕比例和规范文件名，输出可直接同步到出图参数节点的列表",
  },
  {
    label: "电商卖点质检官",
    instruction: "作为电商详情页卖点质检官，检查上游商品卖点与分镜文案是否空泛或缺少使用场景与数据支撑，输出逐条评分与可直接替换的改写建议",
  },
  {
    label: "小红书爆款标题与标签器",
    instruction: "根据上游画面主题与内容亮点，结合可选口吻和目标人群，生成 5 个高点击小红书标题、首图钩子文案和 8 个精准搜索标签",
  },
];

function sanitizeField(raw, idx = 0) {
  const f = raw && typeof raw === "object" ? raw : {};
  const kind = VALID_FIELD_KINDS.has(String(f.kind || "").trim())
    ? String(f.kind).trim()
    : "text";
  const key = String(f.key || `field_${idx + 1}`)
    .trim()
    .replace(/[^a-zA-Z0-9_]/g, "_") || `field_${idx + 1}`;
  const label = String(f.label || key).trim() || key;
  const placeholder = String(f.placeholder || "").trim();
  const options = Array.isArray(f.options)
    ? f.options.map((o) => String(o || "").trim()).filter(Boolean)
    : [];

  let value = f.value;
  if (kind === "toggle") {
    value = Boolean(value);
  } else if (kind === "number") {
    const n = Number(value);
    value = Number.isFinite(n) ? n : 1;
  } else if (kind === "select") {
    const strVal = String(value ?? "").trim();
    value = options.includes(strVal) ? strVal : (options[0] || strVal);
  } else {
    value = value === undefined || value === null ? "" : String(value);
  }

  const out = { key, label, kind, placeholder, value };
  if (kind === "select") out.options = options;
  return out;
}

/**
 * Creates a normalized, declarative CustomNodeSpec with safe defaults.
 */
export function createDefaultCustomNodeSpec(overrides = {}) {
  const src = overrides && typeof overrides === "object" ? overrides : {};
  const runtime = VALID_RUNTIMES.has(String(src.runtime || "").trim())
    ? String(src.runtime).trim()
    : "ai_text";
  const outputKind = VALID_OUTPUT_KINDS.has(String(src.outputKind || "").trim())
    ? String(src.outputKind).trim()
    : "report";
  const fields = Array.isArray(src.fields)
    ? src.fields.slice(0, 8).map((f, i) => sanitizeField(f, i))
    : [
        {
          key: "focus",
          label: "处理要求",
          kind: "textarea",
          placeholder: "补充你的具体规则或侧重点…",
          value: "",
        },
      ];

  return {
    title: String(src.title || "AI 自定义节点").trim() || "AI 自定义节点",
    icon: String(src.icon || "✨").trim() || "✨",
    description: String(src.description || "按需配置的智能处理节点，可承接上游内容并输出到下游").trim(),
    runtime,
    outputKind,
    fields,
    promptTemplate: String(src.promptTemplate || "请根据以下输入和参数要求，输出清晰、可直接使用的结果：\n{{input}}").trim(),
  };
}

function extractSpecFromNode(node) {
  return createDefaultCustomNodeSpec({
    title: node?.title,
    icon: node?.icon,
    description: node?.description,
    runtime: node?.runtime,
    outputKind: node?.outputKind,
    fields: node?.fields,
    promptTemplate: node?.promptTemplate,
  });
}

function applySpecToNode(node, spec) {
  const clean = createDefaultCustomNodeSpec(spec);
  node.title = clean.title;
  node.icon = clean.icon;
  node.description = clean.description;
  node.runtime = clean.runtime;
  node.outputKind = clean.outputKind;
  node.fields = clean.fields;
  node.promptTemplate = clean.promptTemplate;
  return clean;
}

function parseDocData(raw) {
  if (!raw) return {};
  if (typeof raw === "string") {
    try {
      const parsed = JSON.parse(raw);
      return parsed && typeof parsed === "object" ? parsed : {};
    } catch {
      return {};
    }
  }
  return typeof raw === "object" ? raw : {};
}

/**
 * Loads all user-saved custom node templates from `/api/docs/canvas_custom_node`.
 */
export async function loadSavedCustomNodes(apiFn = defaultApi) {
  const callApi = typeof apiFn === "function" ? apiFn : defaultApi;
  try {
    const res = await callApi("GET", `/api/docs/${CUSTOM_NODE_DOC_KIND}`);
    const items = Array.isArray(res?.items) ? res.items : [];
    return items.map((doc) => {
      const data = parseDocData(doc?.data);
      const spec = createDefaultCustomNodeSpec({
        ...data,
        title: data.title || doc?.name || "自定义节点",
      });
      return {
        id: String(doc?.id || ""),
        name: String(doc?.name || spec.title),
        updatedAt: String(doc?.updatedAt || ""),
        spec,
      };
    }).filter((it) => it.id);
  } catch {
    return [];
  }
}

/**
 * Saves a custom node (or spec) into `/api/docs/canvas_custom_node/{id}`.
 */
export async function saveCustomNodeTemplate(apiFn = defaultApi, node) {
  const callApi = typeof apiFn === "function" ? apiFn : defaultApi;
  const spec = extractSpecFromNode(node);
  const existingId = String(node?.savedTemplateId || node?.templateDocId || "").trim();
  const targetId = existingId || "new";
  const res = await callApi("PUT", `/api/docs/${CUSTOM_NODE_DOC_KIND}/${encodeURIComponent(targetId)}`, {
    name: spec.title,
    data: spec,
  });
  const doc = res?.doc || {};
  const savedId = String(doc.id || (targetId !== "new" ? targetId : ""));
  if (node && typeof node === "object" && savedId) {
    node.savedTemplateId = savedId;
  }
  return {
    id: savedId,
    name: String(doc.name || spec.title),
    updatedAt: String(doc.updatedAt || ""),
    spec,
    doc,
  };
}

/**
 * Deletes a saved custom node template by id from `/api/docs/canvas_custom_node/{id}`.
 */
export async function deleteCustomNodeTemplate(apiFn = defaultApi, id) {
  const cleanId = String(id || "").trim();
  if (!cleanId) return false;
  const callApi = typeof apiFn === "function" ? apiFn : defaultApi;
  await callApi("DELETE", `/api/docs/${CUSTOM_NODE_DOC_KIND}/${encodeURIComponent(cleanId)}`);
  return true;
}

function normalizeUpstreamContext(raw) {
  const u = raw && typeof raw === "object" ? raw : {};
  return {
    prompts: Array.isArray(u.prompts) ? u.prompts.map((x) => String(x || "").trim()).filter(Boolean) : [],
    texts: Array.isArray(u.texts) ? u.texts.map((x) => String(x || "").trim()).filter(Boolean) : [],
    params: u.params && typeof u.params === "object" && !Array.isArray(u.params) ? u.params : {},
    imageCount: Math.max(0, Number(u.imageCount || 0) || 0),
    rows: Array.isArray(u.rows) ? u.rows.filter((r) => r && typeof r === "object") : [],
  };
}

function formatTimeShort(iso) {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  const pad = (n) => String(n).padStart(2, "0");
  return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

/**
 * Opens the 1-sentence AI Custom Node Designer modal.
 */
export function openDesignCustomNodeModal(ctx = {}, { existingNode = null, onApply = null } = {}) {
  const apiFn = ctx.api || defaultApi;
  const el = ctx.el || defaultEl;
  const clear = ctx.clear || defaultClear;
  const toast = ctx.toast || defaultToast;
  const showModal = ctx.showModal || defaultShowModal;
  const closeModal = ctx.closeModal || defaultCloseModal;

  const isEdit = Boolean(existingNode);
  let designedSpec = isEdit ? extractSpecFromNode(existingNode) : null;
  let fallbackNotice = "";
  let saveToLibrary = false;
  let designing = false;
  let applying = false;

  const root = el("div", { class: "cn-design-modal" });

  const promptInput = el("textarea", {
    class: "textarea cn-design-textarea",
    rows: "3",
    placeholder: isEdit
      ? "描述你想如何调整这个节点，例如：增加一个「目标平台」选项并改为输出结构化参数行…"
      : "一句话告诉 AI 你想造一个什么功能的节点，例如：把一段产品介绍拆成 6 条高转化卖点分镜…",
    "aria-label": "AI 节点设计需求",
  });

  const designBtn = el("button", {
    type: "button",
    class: "btn btn-sm btn-primary cn-design-gen-btn",
    onClick: () => void runDesign(),
  }, isEdit ? "✨ AI 重新设计方案" : "✨ 生成节点方案");

  const applyBtn = el("button", {
    type: "button",
    class: "btn btn-sm btn-primary",
    disabled: !designedSpec,
    onClick: () => void handleApply(),
  }, isEdit ? "应用修改" : "添加到画布");

  const cancelBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    onClick: () => closeModal(),
  }, "取消");

  const previewHost = el("div", { class: "cn-design-preview-host" });

  // Starter chips
  const startersWrap = el("div", { class: "cn-design-starters" },
    el("span", { class: "cn-design-starters-lbl" }, "灵感示例："),
    ...STARTER_PROMPTS.map((sp) =>
      el("button", {
        type: "button",
        class: "cn-custom-chip",
        onClick: () => {
          promptInput.value = sp.instruction;
          promptInput.focus({ preventScroll: true });
        },
      }, sp.label)
    )
  );

  // IME-safe Ctrl/Cmd+Enter shortcut (HP-008)
  promptInput.addEventListener("keydown", (e) => {
    if (e.isComposing || e.keyCode === 229) return;
    if ((e.ctrlKey || e.metaKey) && e.key === "Enter") {
      e.preventDefault();
      void runDesign();
    }
  });

  function paintPreview() {
    clear(previewHost);
    applyBtn.disabled = !designedSpec || applying;

    if (!designedSpec) {
      previewHost.appendChild(
        el("div", { class: "cn-design-placeholder" },
          "输入一句话需求或点选上方示例，点击「生成节点方案」，AI 会自动设计图标、表单控件与执行提示词。"
        )
      );
      return;
    }

    const titleInput = el("input", {
      type: "text",
      class: "input cn-design-title-in",
      value: designedSpec.title,
      placeholder: "节点名称",
      "aria-label": "节点名称",
    });
    titleInput.value = designedSpec.title;
    titleInput.addEventListener("input", (e) => {
      if (e.isComposing) return;
      designedSpec.title = titleInput.value;
    });
    titleInput.addEventListener("compositionend", () => {
      designedSpec.title = titleInput.value;
    });
    titleInput.addEventListener("keydown", (e) => {
      if (e.isComposing || e.keyCode === 229) return;
      if (e.key === "Enter") {
        e.preventDefault();
        titleInput.blur();
      }
    });

    const tplArea = el("textarea", {
      class: "textarea cn-design-tpl-in",
      rows: "3",
      placeholder: "执行提示词模板（支持 {{fieldKey}} 和 {{input}}）",
      "aria-label": "执行提示词模板",
    });
    tplArea.value = designedSpec.promptTemplate || "";
    tplArea.addEventListener("input", (e) => {
      if (e.isComposing) return;
      designedSpec.promptTemplate = tplArea.value;
    });
    tplArea.addEventListener("compositionend", () => {
      designedSpec.promptTemplate = tplArea.value;
    });

    const fieldsPreview = el("div", { class: "cn-design-fields-preview" });
    if (designedSpec.fields.length) {
      const FIELD_KIND_LABELS = { text: "单行", textarea: "多行", select: "单选", toggle: "开关", number: "数字" };
      for (const f of designedSpec.fields) {
        const metaParts = [FIELD_KIND_LABELS[f.kind] || f.kind];
        if (f.kind === "select" && Array.isArray(f.options) && f.options.length) {
          metaParts.push(f.options.join(" / "));
        }
        fieldsPreview.appendChild(
          el("div", { class: "cn-design-field-pill" },
            el("strong", {}, f.label),
            el("span", { class: "cn-design-field-meta" }, metaParts.join(" · "))
          )
        );
      }
    } else {
      fieldsPreview.appendChild(el("span", { class: "cn-custom-muted" }, "无额外表单项，直接承接上游输入运行"));
    }

    const saveChk = el("input", { type: "checkbox" });
    saveChk.checked = saveToLibrary;
    saveChk.addEventListener("change", () => {
      saveToLibrary = saveChk.checked;
    });

    const card = el("div", { class: "cn-design-preview" });
    if (fallbackNotice) {
      card.appendChild(el("div", { class: "cn-design-fallback-tip" }, fallbackNotice));
    }

    card.appendChild(
      el("div", { class: "cn-design-preview-head" },
        el("span", { class: "cn-design-icon-badge" }, designedSpec.icon || "✨"),
        titleInput,
        el("div", { class: "cn-custom-badges" },
          el("span", { class: "cn-custom-badge" }, RUNTIME_LABELS[designedSpec.runtime] || designedSpec.runtime),
          el("span", { class: "cn-custom-badge is-accent" }, OUTPUT_KIND_LABELS[designedSpec.outputKind] || designedSpec.outputKind)
        )
      )
    );

    if (designedSpec.description) {
      card.appendChild(el("p", { class: "cn-design-desc" }, designedSpec.description));
    }

    card.appendChild(
      el("div", { class: "cn-design-section" },
        el("div", { class: "cn-design-section-lbl" }, `表单控件（${designedSpec.fields.length} 项）`),
        fieldsPreview
      )
    );

    card.appendChild(
      el("div", { class: "cn-design-section" },
        el("div", { class: "cn-design-section-lbl" }, "执行指令模板（可微调）"),
        tplArea
      )
    );

    card.appendChild(
      el("label", { class: "cn-design-save-row" },
        saveChk,
        el("span", {}, "同时存为复用自定义节点（下次可直接从「+ 添加节点」调出）")
      )
    );

    previewHost.appendChild(card);
  }

  async function runDesign() {
    if (designing) return;
    const instruction = String(promptInput.value || "").trim();
    if (!instruction) {
      toast("请先输入一句话描述你想设计的节点功能");
      promptInput.focus({ preventScroll: true });
      return;
    }
    designing = true;
    const orig = designBtn.textContent;
    designBtn.disabled = true;
    designBtn.textContent = "⏳ AI 正在设计节点…";
    try {
      const payload = { instruction };
      if (isEdit && designedSpec) {
        payload.context = JSON.stringify({ existingSpec: designedSpec });
      }
      const res = await apiFn("POST", "/api/canvas/custom-node/design", payload);
      if (res?.spec) {
        designedSpec = createDefaultCustomNodeSpec(res.spec);
        fallbackNotice = res.fallback
          ? `提示：当前使用本地离线方案生成（${res.fallbackReason || "未连接文本模型"}），你可以直接编辑标题与指令模板后使用。`
          : "";
        paintPreview();
      } else {
        toast("未能生成有效节点方案，请重试");
      }
    } catch (err) {
      toast(err?.message || "设计自定义节点失败");
    } finally {
      designing = false;
      designBtn.disabled = false;
      designBtn.textContent = orig;
    }
  }

  async function handleApply() {
    if (!designedSpec || applying) return;
    const finalSpec = createDefaultCustomNodeSpec(designedSpec);
    applying = true;
    const orig = applyBtn.textContent;
    applyBtn.disabled = true;
    applyBtn.textContent = "⏳ 保存中…";
    try {
      let savedDoc = null;
      if (saveToLibrary) {
        savedDoc = await saveCustomNodeTemplate(apiFn, finalSpec);
      }
      if (typeof onApply === "function") {
        await onApply(finalSpec, { savedDoc });
      }
      closeModal();
      toast(saveToLibrary ? `已${isEdit ? "更新" : "添加"}节点「${finalSpec.title}」并存入节点库` : `已${isEdit ? "更新" : "添加"}节点「${finalSpec.title}」`);
    } catch (err) {
      toast(err?.message || "应用自定义节点失败");
    } finally {
      applying = false;
      applyBtn.disabled = !designedSpec;
      applyBtn.textContent = orig;
    }
  }

  root.append(
    el("div", { class: "cn-design-prompt-box" },
      promptInput,
      el("div", { class: "cn-design-prompt-bar" },
        startersWrap,
        designBtn
      )
    ),
    previewHost
  );

  paintPreview();
  showModal(isEdit ? "✨ AI 重设计自定义节点" : "✨ AI 设计新节点", root, [cancelBtn, applyBtn]);
}

/**
 * Renders a declarative `custom_node` Canvas card body.
 */
export function renderCustomNode(node, body, ctx = {}) {
  const apiFn = ctx.api || defaultApi;
  const el = ctx.el || defaultEl;
  const clear = ctx.clear || defaultClear;
  const toast = ctx.toast || defaultToast;

  // Ensure node carries valid normalized spec fields
  if (!Array.isArray(node.fields) || !node.runtime || !node.outputKind) {
    applySpecToNode(node, node);
  }

  let saveTimer = null;
  function scheduleSave() {
    if (saveTimer) clearTimeout(saveTimer);
    saveTimer = setTimeout(() => {
      saveTimer = null;
      ctx.save?.();
    }, 260);
  }

  clear(body);
  const root = el("div", { class: "cn-custom-root" });

  // Compact header actions & badges
  const redesignBtn = el("button", {
    type: "button",
    class: "cn-custom-mini-btn",
    title: "用一句话让 AI 重新设计此节点的控件与指令",
    onClick: () => {
      openDesignCustomNodeModal(ctx, {
        existingNode: node,
        onApply: (nextSpec, meta) => {
          applySpecToNode(node, nextSpec);
          if (meta?.savedDoc?.id) node.savedTemplateId = meta.savedDoc.id;
          ctx.save?.();
          if (typeof ctx.redraw === "function") ctx.redraw();
          else renderCustomNode(node, body, ctx);
        },
      });
    },
  }, "✨ AI 重设计");

  const saveLibBtn = el("button", {
    type: "button",
    class: "cn-custom-mini-btn",
    title: "将此节点结构保存到自定义节点库以便在其他画布复用",
    onClick: async () => {
      const orig = saveLibBtn.textContent;
      saveLibBtn.disabled = true;
      saveLibBtn.textContent = "⏳ 保存中…";
      try {
        const saved = await saveCustomNodeTemplate(apiFn, node);
        if (saved?.id) node.savedTemplateId = saved.id;
        ctx.save?.();
        toast(`已将「${node.title || "自定义节点"}」存入节点库`);
      } catch (err) {
        toast(err?.message || "存入节点库失败");
      } finally {
        saveLibBtn.disabled = false;
        saveLibBtn.textContent = orig;
      }
    },
  }, "💾 存到节点库");

  const metaBar = el("div", { class: "cn-custom-meta" },
    el("div", { class: "cn-custom-badges" },
      el("span", { class: "cn-custom-badge" }, RUNTIME_LABELS[node.runtime] || node.runtime),
      el("span", { class: "cn-custom-badge is-accent" }, OUTPUT_KIND_LABELS[node.outputKind] || node.outputKind)
    ),
    el("div", { class: "cn-custom-head-actions" }, redesignBtn, saveLibBtn)
  );
  root.appendChild(metaBar);

  if (node.description) {
    root.appendChild(el("p", { class: "cn-custom-desc" }, String(node.description)));
  }

  // Declarative fields renderer
  const fields = Array.isArray(node.fields) ? node.fields : [];
  if (fields.length > 0) {
    const fieldsWrap = el("div", { class: "cn-custom-fields" });
    for (const field of fields) {
      const row = el("div", { class: "cn-custom-field" });
      row.appendChild(el("label", { class: "cn-custom-field-lbl" }, field.label || field.key));

      if (field.kind === "textarea") {
        const ta = el("textarea", {
          class: "textarea cn-custom-input",
          rows: "2",
          placeholder: field.placeholder || "",
          "aria-label": field.label || field.key,
        });
        ta.value = String(field.value ?? "");
        ta.addEventListener("input", (e) => {
          if (e.isComposing) return;
          field.value = ta.value;
          scheduleSave();
        });
        ta.addEventListener("compositionend", () => {
          field.value = ta.value;
          scheduleSave();
        });
        ta.addEventListener("keydown", (e) => {
          if (e.isComposing || e.keyCode === 229) return;
          e.stopPropagation();
        });
        row.appendChild(ta);
      } else if (field.kind === "number") {
        const numIn = el("input", {
          type: "number",
          class: "input cn-custom-input",
          placeholder: field.placeholder || "",
          "aria-label": field.label || field.key,
        });
        numIn.value = String(field.value ?? "");
        numIn.addEventListener("input", () => {
          const n = Number(numIn.value);
          field.value = Number.isFinite(n) ? n : 0;
          scheduleSave();
        });
        numIn.addEventListener("keydown", (e) => {
          if (e.isComposing || e.keyCode === 229) return;
          e.stopPropagation();
        });
        row.appendChild(numIn);
      } else if (field.kind === "toggle") {
        const on = Boolean(field.value);
        const toggleBtn = el("button", {
          type: "button",
          class: "cn-custom-chip cn-custom-toggle" + (on ? " is-active" : ""),
          "aria-pressed": on ? "true" : "false",
          onClick: () => {
            field.value = !Boolean(field.value);
            const active = Boolean(field.value);
            toggleBtn.classList.toggle("is-active", active);
            toggleBtn.setAttribute("aria-pressed", active ? "true" : "false");
            toggleBtn.textContent = active ? "已开启" : "已关闭";
            ctx.save?.();
          },
        }, on ? "已开启" : "已关闭");
        row.appendChild(toggleBtn);
      } else if (field.kind === "select") {
        const opts = Array.isArray(field.options) ? field.options : [];
        if (opts.length <= 6) {
          // HP-001: <=6 options rendered as clean button chips
          const chipsWrap = el("div", { class: "cn-custom-chips" });
          const renderSelectChips = () => {
            clear(chipsWrap);
            for (const opt of opts) {
              const active = String(field.value ?? "") === String(opt);
              chipsWrap.appendChild(
                el("button", {
                  type: "button",
                  class: "cn-custom-chip" + (active ? " is-active" : ""),
                  "aria-pressed": active ? "true" : "false",
                  onClick: () => {
                    field.value = opt;
                    ctx.save?.();
                    renderSelectChips();
                  },
                }, String(opt))
              );
            }
          };
          renderSelectChips();
          row.appendChild(chipsWrap);
        } else {
          const sel = el("select", {
            class: "select select-sm cn-custom-select",
            "aria-label": field.label || field.key,
          },
            ...opts.map((opt) =>
              el("option", { value: opt, selected: String(field.value ?? "") === String(opt) }, String(opt))
            )
          );
          sel.value = String(field.value ?? opts[0] ?? "");
          sel.addEventListener("change", () => {
            field.value = sel.value;
            ctx.save?.();
          });
          row.appendChild(sel);
        }
      } else {
        const inp = el("input", {
          type: "text",
          class: "input cn-custom-input",
          placeholder: field.placeholder || "",
          "aria-label": field.label || field.key,
        });
        inp.value = String(field.value ?? "");
        inp.addEventListener("input", (e) => {
          if (e.isComposing) return;
          field.value = inp.value;
          scheduleSave();
        });
        inp.addEventListener("compositionend", () => {
          field.value = inp.value;
          scheduleSave();
        });
        inp.addEventListener("keydown", (e) => {
          if (e.isComposing || e.keyCode === 229) return;
          e.stopPropagation();
        });
        row.appendChild(inp);
      }

      fieldsWrap.appendChild(row);
    }
    root.appendChild(fieldsWrap);
  }

  // Output area container
  const outputHost = el("div", { class: "cn-custom-output-host" });

  function paintOutput() {
    clear(outputHost);
    const out = node.lastOutput;
    if (!out || (!out.text && (!Array.isArray(out.rows) || out.rows.length === 0))) {
      return;
    }

    const rows = Array.isArray(out.rows) ? out.rows : [];
    const text = String(out.text || "").trim();
    const box = el("div", { class: "cn-custom-output" });

    const outActs = el("div", { class: "cn-custom-out-acts" });
    if (rows.length > 0) {
      const syncBtn = el("button", {
        type: "button",
        class: "cn-custom-mini-btn is-primary",
        onClick: () => {
          if (typeof ctx.syncRowsToDownstreamParams === "function") {
            const synced = ctx.syncRowsToDownstreamParams(node.id, rows);
            if (synced === false) {
              toast("请先将此节点连线到下游「出图参数」节点");
            } else if (typeof synced !== "number") {
              toast(`已同步 ${rows.length} 条参数到下游节点`);
            }
          } else {
            toast("请连线到下游参数节点以同步");
          }
        },
      }, "↻ 同步到下游参数");
      outActs.appendChild(syncBtn);
    } else if (text) {
      const copyBtn = el("button", {
        type: "button",
        class: "cn-custom-mini-btn",
        onClick: async () => {
          try {
            if (typeof copyText === "function") {
              await copyText(text, "已复制结果");
            } else if (navigator?.clipboard?.writeText) {
              await navigator.clipboard.writeText(text);
              toast("已复制结果");
            }
          } catch {
            toast("复制失败，请手动选中复制");
          }
        },
      }, "📋 复制结果");
      outActs.appendChild(copyBtn);
    }

    const timeStr = formatTimeShort(out.updatedAt);
    box.appendChild(
      el("div", { class: "cn-custom-out-head" },
        el("span", { class: "cn-custom-out-title" },
          rows.length > 0 ? `输出结果 · ${rows.length} 条` : "输出结果",
          timeStr ? el("span", { class: "cn-custom-muted" }, ` · ${timeStr}`) : null
        ),
        outActs
      )
    );

    if (rows.length > 0) {
      const list = el("div", { class: "cn-custom-row-list" });
      rows.forEach((r, idx) => {
        const prompt = String(r?.prompt || r?.theme || r?.text || "").trim();
        const tags = [];
        if (r?.ratio) tags.push(String(r.ratio));
        if (r?.fileName) tags.push(String(r.fileName));
        if (r?.note) tags.push(String(r.note));
        const card = el("div", { class: "cn-custom-row-card pc-selectable" },
          el("div", { class: "cn-custom-row-top" },
            el("span", { class: "cn-custom-row-idx" }, `#${idx + 1}`),
            ...tags.map((t) => el("span", { class: "cn-custom-row-tag" }, t))
          ),
          el("div", { class: "cn-custom-row-prompt" }, prompt || "（空内容）")
        );
        list.appendChild(card);
      });
      box.appendChild(list);
      if (text) {
        box.appendChild(el("div", { class: "cn-custom-text-summary pc-selectable" }, text));
      }
    } else if (text) {
      box.appendChild(el("div", { class: "cn-custom-text-out pc-selectable" }, text));
    }

    outputHost.appendChild(box);
  }

  // Run button (HP-007: loading state + try/finally reset)
  let running = false;
  const runBtn = el("button", {
    type: "button",
    class: "btn btn-sm btn-primary cn-custom-run-btn",
    onClick: async () => {
      if (running) return;
      running = true;
      const orig = runBtn.textContent;
      runBtn.disabled = true;
      runBtn.textContent = "⏳ 运行中…";
      try {
        const upstreamRaw = typeof ctx.getUpstreamContext === "function"
          ? ctx.getUpstreamContext(node.id)
          : {};
        const payload = {
          spec: extractSpecFromNode(node),
          upstream: normalizeUpstreamContext(upstreamRaw),
        };
        const res = await apiFn("POST", "/api/canvas/custom-node/run", payload);
        node.lastOutput = {
          text: String(res?.text || "").trim(),
          rows: Array.isArray(res?.rows) ? res.rows : [],
          runtime: String(res?.runtime || node.runtime || "ai_text"),
          fallback: Boolean(res?.fallback),
          updatedAt: new Date().toISOString(),
        };
        ctx.save?.();
        paintOutput();
        if (typeof ctx.redraw === "function") {
          ctx.redraw();
        }
        toast(node.lastOutput.rows.length > 0
          ? `运行完成，生成 ${node.lastOutput.rows.length} 条结构化结果`
          : "运行完成");
      } catch (err) {
        toast(err?.message || "自定义节点运行失败");
      } finally {
        running = false;
        runBtn.disabled = false;
        runBtn.textContent = orig;
      }
    },
  }, "▶ 运行此节点");

  root.append(
    el("div", { class: "cn-custom-run-bar" }, runBtn),
    outputHost
  );

  paintOutput();
  body.appendChild(root);
}
