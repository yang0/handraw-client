import { api, clear, el, showStackedModal, toast } from "../api.js";
import { resourceId, resourceName } from "./studio-controls.js";
import { savePresetHabits } from "./canvas-presets.js";

const TABLE_HABIT_KEY = "handraw:canvas-table-import-habits:v1";

function loadTableImportHabits() {
  try {
    const raw = localStorage.getItem(TABLE_HABIT_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw);
    return parsed && typeof parsed === "object" ? parsed : {};
  } catch {
    return {};
  }
}

function saveTableImportHabits(patch) {
  try {
    const prev = loadTableImportHabits();
    localStorage.setItem(TABLE_HABIT_KEY, JSON.stringify({ ...prev, ...(patch || {}) }));
  } catch {}
}

function readFileAsBase64(file) {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => {
      const res = String(reader.result || "");
      const idx = res.indexOf(",");
      resolve(idx >= 0 ? res.slice(idx + 1) : res);
    };
    reader.onerror = () => reject(reader.error || new Error("读取文件失败"));
    reader.readAsDataURL(file);
  });
}

function readFileAsText(file) {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result || ""));
    reader.onerror = () => reject(reader.error || new Error("读取文件失败"));
    reader.readAsText(file, "utf-8");
  });
}

export function openCanvasTableImportModal({
  node,
  catalog = null,
  modelRef = "",
  onApply = null,
} = {}) {
  const habits = loadTableImportHabits();
  const curLayouts = Array.isArray(node?.fields?.layout)
    ? node.fields.layout.map((x) => String(x || "").trim().toUpperCase()).filter(Boolean)
    : [];
  const curRatio = Array.isArray(node?.fields?.ratio) && node.fields.ratio[0] ? String(node.fields.ratio[0]) : "3:4";
  const presetId = String(node?.presetId || "").trim();

  const layoutNameByCode = new Map();
  for (const l of (catalog?.layouts || [])) {
    const code = String(resourceId(l) || "").toUpperCase();
    if (code) layoutNameByCode.set(code, resourceName(l));
  }

  let importMode = habits.importMode === "append" ? "append" : "overwrite";
  let keepOrder = typeof habits.keepOrder === "boolean" ? habits.keepOrder : (curLayouts.length > 0);
  let instruction = String(habits.lastInstruction || "");
  let uploadedFile = null; // { name, base64 }
  let parsing = false;
  let parsedRows = [];
  let detectedInfo = "";
  let degradedWarn = "";
  let dlg = null;

  const rawTa = el("textarea", {
    class: "textarea cti-raw-ta",
    rows: "6",
    placeholder: "直接从 Excel / WPS / 飞书表格 Ctrl+V 粘贴任意格式表格（列名和顺序不限），或点击上方「上传表格文件」…\n\n示例：\n卖点 | 画面文案 | 背景与人物备注\n316不锈钢内胆 | 食品级316内胆 安心每一口 | 简约原木桌面剖面光影\n12小时保温 | 早八热咖啡 下班依然温热 | 通勤白领在晨光窗边手持喝水",
  });

  const fileInput = el("input", {
    type: "file",
    accept: ".xlsx,.csv,.tsv,.txt,.md,text/csv,text/plain,application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
    style: { display: "none" },
  });
  const fileBadge = el("span", { class: "muted cti-file-badge" });

  fileInput.addEventListener("change", async () => {
    const f = fileInput.files?.[0];
    fileInput.value = "";
    if (!f) return;
    try {
      const lower = f.name.toLowerCase();
      if (lower.endsWith(".xlsx")) {
        const b64 = await readFileAsBase64(f);
        uploadedFile = { name: f.name, base64: b64 };
        fileBadge.textContent = `📎 已加载 Excel：${f.name}（点击「AI 智能解析」自动读取首表）`;
      } else {
        const txt = await readFileAsText(f);
        uploadedFile = null;
        rawTa.value = txt.replace(/^\uFEFF/, "");
        fileBadge.textContent = `📎 已载入文本表格：${f.name}`;
      }
    } catch (e) {
      toast(e?.message || "读取文件失败", { type: "error" });
    }
  });

  const instrIn = el("input", {
    type: "text",
    class: "input",
    maxlength: "200",
    value: instruction,
    placeholder: "选填：给 AI 的补充要求（例如：突出轻奢通勤氛围、适当加入过场人物使用动作）",
  });
  instrIn.value = instruction;
  instrIn.addEventListener("input", () => {
    instruction = instrIn.value;
  });

  const keepOrderChk = el("input", { type: "checkbox", checked: keepOrder });
  keepOrderChk.addEventListener("change", () => {
    keepOrder = keepOrderChk.checked;
  });

  const modeOverwriteRadio = el("input", { type: "radio", name: "cti_import_mode", value: "overwrite", checked: importMode === "overwrite" });
  const modeAppendRadio = el("input", { type: "radio", name: "cti_import_mode", value: "append", checked: importMode === "append" });
  modeOverwriteRadio.addEventListener("change", () => { if (modeOverwriteRadio.checked) importMode = "overwrite"; });
  modeAppendRadio.addEventListener("change", () => { if (modeAppendRadio.checked) importMode = "append"; });

  const parseBtn = el("button", { type: "button", class: "btn btn-primary" }, "✨ AI 智能解析表格");
  const statusBar = el("div", { class: "cti-status" });
  const previewList = el("div", { class: "cti-preview-list" });
  const applyBtn = el("button", { type: "button", class: "btn btn-primary", disabled: true }, "导入到画布");

  const renderPreview = () => {
    clear(statusBar);
    clear(previewList);
    if (degradedWarn) {
      statusBar.appendChild(el("div", { class: "cti-warn-banner" }, `⚠️ ${degradedWarn}`));
    }
    if (detectedInfo) {
      statusBar.appendChild(el("div", { class: "cti-info-line" },
        el("span", { class: "badge" }, `已解析 ${parsedRows.length} 页`),
        el("span", { class: "muted", style: { fontSize: "12px" } }, detectedInfo)
      ));
    }
    applyBtn.disabled = parsing || parsedRows.length === 0;
    applyBtn.textContent = parsedRows.length ? `确认导入（${parsedRows.length} 页）` : "导入到画布";

    if (!parsedRows.length) {
      previewList.appendChild(el("div", { class: "muted cti-empty" },
        parsing
          ? "AI 正在理解你的表格结构并生成每页场景与卖点文案…"
          : "粘贴或上传任意格式的表格，点击「✨ AI 智能解析表格」，AI 会自动识别列含义并在下方生成可微调的预览。"
      ));
      return;
    }

    parsedRows.forEach((row, idx) => {
      const layIn = el("input", {
        type: "text",
        class: "input cti-row-layout mono",
        value: row.layout || "",
        placeholder: "图型编号",
        title: row.layout && layoutNameByCode.get(row.layout) ? `${row.layout} · ${layoutNameByCode.get(row.layout)}` : "图型编号（如 EC-001）",
      });
      layIn.value = row.layout || "";
      layIn.addEventListener("input", () => {
        row.layout = layIn.value.trim().toUpperCase();
      });

      const topicIn = el("textarea", {
        class: "textarea cti-row-ta",
        rows: "2",
        placeholder: "场景背景与过场人物描述…",
      });
      topicIn.value = row.topic || "";
      topicIn.addEventListener("input", () => { row.topic = topicIn.value; });

      const copyIn = el("input", {
        type: "text",
        class: "input cti-row-copy",
        value: row.copy || "",
        placeholder: "画面卖点文案（选填）",
      });
      copyIn.value = row.copy || "";
      copyIn.addEventListener("input", () => { row.copy = copyIn.value; });

      const layName = row.layout ? (layoutNameByCode.get(String(row.layout).toUpperCase()) || "") : "";
      previewList.appendChild(el("div", { class: "cti-row-card" },
        el("div", { class: "row cti-row-head" },
          el("span", { class: "badge mono" }, `P${idx + 1}`),
          layIn,
          layName ? el("span", { class: "muted", style: { fontSize: "11px" } }, layName) : null,
          row.ratio ? el("span", { class: "badge mono" }, row.ratio) : null,
          row.refHint ? el("span", { class: "badge cti-ref-hint", title: row.refHint }, `📎 ${row.refHint.slice(0, 18)}`) : null,
          el("button", {
            type: "button",
            class: "btn btn-sm",
            style: { marginLeft: "auto" },
            onClick: () => {
              parsedRows.splice(idx, 1);
              renderPreview();
            },
          }, "移除")
        ),
        el("label", { class: "col", style: { gap: "3px" } },
          el("span", { class: "cti-field-lbl" }, "场景背景与人物（文生描述）"),
          topicIn
        ),
        el("label", { class: "col", style: { gap: "3px" } },
          el("span", { class: "cti-field-lbl" }, "画面卖点文案"),
          copyIn
        )
      ));
    });
  };

  const runAIParse = async () => {
    const rawText = String(rawTa.value || "").trim();
    if (!rawText && !uploadedFile) {
      toast("请先粘贴表格内容或上传表格文件", { type: "warn" });
      rawTa.focus();
      return;
    }
    parsing = true;
    degradedWarn = "";
    detectedInfo = "";
    parseBtn.disabled = true;
    parseBtn.textContent = "⏳ AI 解析中…";
    renderPreview();
    saveTableImportHabits({ importMode, keepOrder, lastInstruction: instruction.trim() });
    try {
      const res = await api("POST", "/api/canvas/table/parse", {
        rawText,
        fileName: uploadedFile?.name || "",
        fileBase64: uploadedFile?.base64 || "",
        presetId,
        currentLayouts: curLayouts,
        keepOrder,
        ratio: curRatio,
        instruction: instruction.trim(),
        modelRef,
        maxRows: 24,
      });
      parsedRows = Array.isArray(res?.rows) ? res.rows.map((r) => ({
        topic: String(r?.topic || "").trim(),
        copy: String(r?.copy || "").trim(),
        layout: String(r?.layout || "").trim().toUpperCase(),
        ratio: String(r?.ratio || "").trim(),
        refHint: String(r?.refHint || "").trim(),
      })).filter((r) => r.topic || r.copy) : [];
      detectedInfo = String(res?.detectedColumns || "").trim();
      degradedWarn = res?.degraded ? `AI 解析异常（${res.aiError || "请检查文字模型配置"}），已提供基础按行拆分供手工调整或重试` : "";
      if (!parsedRows.length) {
        toast("未从表格中识别出有效数据行，请检查内容后重试", { type: "warn" });
      }
    } catch (e) {
      degradedWarn = e?.message || "表格解析请求失败";
      toast(degradedWarn, { type: "error" });
    } finally {
      parsing = false;
      parseBtn.disabled = false;
      parseBtn.textContent = "✨ 重新解析";
      renderPreview();
    }
  };

  parseBtn.addEventListener("click", () => { void runAIParse(); });

  applyBtn.addEventListener("click", () => {
    if (!parsedRows.length) return;
    saveTableImportHabits({ importMode, keepOrder, lastInstruction: instruction.trim() });
    if (presetId === "ecommerce_batch") {
      const seq = parsedRows.map((r) => r.layout).filter(Boolean);
      if (seq.length) {
        savePresetHabits("ecommerce_batch", { pageCount: parsedRows.length, layouts: seq });
      }
    }
    onApply?.({ rows: parsedRows, importMode });
    dlg?._closeSelf?.();
  });

  const body = el("div", { class: "cti-body" },
    el("div", { class: "cti-top-card" },
      el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap", justifyContent: "space-between" } },
        el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
          el("button", { type: "button", class: "btn btn-sm", onClick: () => fileInput.click() }, "📂 上传 .xlsx / .csv / .tsv"),
          fileInput,
          fileBadge
        ),
        parseBtn
      ),
      rawTa,
      instrIn,
      el("div", { class: "row cti-opts-row" },
        el("label", { class: "row cti-opt-item" },
          keepOrderChk,
          el("span", null, curLayouts.length
            ? `严格沿用当前图型顺序（${curLayouts.slice(0, 4).join(" → ")}${curLayouts.length > 4 ? "…" : ""}）`
            : "优先沿用已有图型顺序")
        ),
        el("div", { class: "row", style: { gap: "10px", alignItems: "center" } },
          el("label", { class: "row cti-opt-item" }, modeOverwriteRadio, el("span", null, "覆盖现有页")),
          el("label", { class: "row cti-opt-item" }, modeAppendRadio, el("span", null, "追加到末尾"))
        )
      )
    ),
    statusBar,
    previewList
  );

  renderPreview();
  dlg = showStackedModal("📊 AI 智能表格导入（任意格式）", body, [
    el("button", { type: "button", class: "btn", onClick: () => dlg?._closeSelf?.() }, "取消"),
    applyBtn,
  ], { className: "cti-modal" });

  return dlg;
}
