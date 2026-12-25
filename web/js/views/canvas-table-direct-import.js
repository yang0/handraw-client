import { api, clear, el, showStackedModal, toast } from "../api.js";
import { openCanvasTableImportModal } from "./canvas-table-import.js";

export const MAPPING_ROLES = [
  { key: "prompt", label: "主题 / 提示词" },
  { key: "text", label: "画面文案" },
  { key: "group", label: "分组 / 集数 / 批次" },
  { key: "fileName", label: "自定义文件名" },
  { key: "layout", label: "图型编号" },
  { key: "style1", label: "画风编号" },
  { key: "ratio", label: "画面比例" },
  { key: "refHint", label: "专属参考图提示" },
  { key: "var", label: "🧩 作为 {{变量}} 列" },
  { key: "ignore", label: "忽略此列" },
];

/**
 * Pure RFC4180-tolerant delimited table parser supporting TSV, CSV, and pipe-delimited text,
 * including quoted fields with embedded commas or newlines.
 */
export function parseDelimitedTable(rawText, maxRows = 2001) {
  const text = String(rawText || "").replace(/^\uFEFF/, "").replace(/\r\n/g, "\n").replace(/\r/g, "\n").trim();
  if (!text) return { rows: [], truncated: false };

  const firstLine = text.split("\n", 1)[0] || "";
  const tabs = (firstLine.match(/\t/g) || []).length;
  const commas = (firstLine.match(/,/g) || []).length;
  const pipes = (firstLine.match(/\|/g) || []).length;
  let delim = "";
  if (tabs > 0 && tabs >= commas && tabs >= pipes) delim = "\t";
  else if (commas > 0 && commas >= pipes) delim = ",";
  else if (pipes > 0) delim = "|";

  if (!delim) {
    const lines = text.split("\n").map((s) => s.trim()).filter(Boolean);
    const truncated = lines.length > maxRows;
    return { rows: lines.slice(0, maxRows).map((s) => [s]), truncated };
  }

  const rows = [];
  let row = [];
  let cell = "";
  let inQuotes = false;
  let truncated = false;

  for (let i = 0; i < text.length; i++) {
    const ch = text[i];
    if (inQuotes) {
      if (ch === '"') {
        if (text[i + 1] === '"') {
          cell += '"';
          i++;
        } else {
          inQuotes = false;
        }
      } else {
        cell += ch;
      }
      continue;
    }
    if (ch === '"' && cell.length === 0) {
      inQuotes = true;
    } else if (ch === delim) {
      row.push(cell.trim());
      cell = "";
    } else if (ch === "\n") {
      row.push(cell.trim());
      cell = "";
      if (row.some(Boolean)) {
        if (rows.length >= maxRows) {
          truncated = true;
          break;
        }
        rows.push(row);
      }
      row = [];
    } else {
      cell += ch;
    }
  }
  if (!truncated) {
    row.push(cell.trim());
    if (row.some(Boolean)) {
      if (rows.length >= maxRows) truncated = true;
      else rows.push(row);
    }
  }

  const maxCols = rows.reduce((mx, r) => Math.max(mx, r.length), 0);
  const padded = rows.map((r) => (r.length < maxCols ? [...r, ...Array(maxCols - r.length).fill("")] : r));
  return { rows: padded, truncated };
}

/**
 * Pure heuristic column role guesser from header names (or sample row).
 */
export function guessColumnMapping(headers = []) {
  const usedSingle = new Set();
  const pickOnce = (role) => {
    if (usedSingle.has(role)) return "var";
    usedSingle.add(role);
    return role;
  };
  return headers.map((raw, idx) => {
    const h = String(raw || "").trim().toLowerCase();
    if (!h) return idx === 0 ? pickOnce("prompt") : "var";
    if (/^(序号|id|no\.?|index|#)$/.test(h)) return "ignore";
    if (/(文件名|文件名称|输出名|输出文件名|图片名|图片名称|filename|file_name|output_name|outputname)/.test(h)) return pickOnce("fileName");
    if (/^(编号)$/.test(h)) return "ignore";
    if (/(主题|提示词|画面|场景|分镜|prompt|theme|scene|描述|卖点)/.test(h)) return pickOnce("prompt");
    if (/(文案|标题|文字|标语|副标题|copy|text|caption|title)/.test(h)) return pickOnce("text");
    if (/(分组|批次|集数|章节|系列|品类|sku|group|batch|episode|category)/.test(h)) return pickOnce("group");
    if (/(图型|版式|布局|layout)/.test(h)) return pickOnce("layout");
    if (/(画风|风格|style)/.test(h)) return pickOnce("style1");
    if (/(比例|尺寸|ratio|aspect)/.test(h)) return pickOnce("ratio");
    if (/(参考|角色|素材|配图|人物|ref|character)/.test(h)) return pickOnce("refHint");
    if (headers.length === 1) return pickOnce("prompt");
    return "var";
  });
}

export function looksLikeHeaderRow(rows = []) {
  if (rows.length < 2) return false;
  const first = rows[0] || [];
  const joined = first.join(" ").toLowerCase();
  if (/(主题|提示词|画面|文案|卖点|分组|文件名|图型|画风|比例|序号|城市|名称|角色|prompt|title|group|filename|layout|style|ratio|sku)/.test(joined)) {
    return true;
  }
  // If every cell in row 0 is short (<=12 chars) and row 1 is longer, treat row 0 as header.
  const avg0 = first.reduce((a, s) => a + s.length, 0) / Math.max(1, first.length);
  const avg1 = (rows[1] || []).reduce((a, s) => a + s.length, 0) / Math.max(1, (rows[1] || []).length);
  return avg0 > 0 && avg0 <= 10 && avg1 > avg0 * 1.4;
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

/**
 * Builds structured sheet rows + variable columns from a 2D cell grid & user column mapping.
 */
export function buildSheetRowsFromGrid(rawRows, { hasHeader = true, headers = [], mapping = [] } = {}) {
  const dataRows = hasHeader ? rawRows.slice(1) : rawRows;
  const colNames = headers.map((h, i) => String(h || "").trim() || `列${i + 1}`);
  const varColumns = [];
  mapping.forEach((role, i) => {
    if (role === "var") {
      const key = colNames[i];
      if (key && !varColumns.includes(key)) varColumns.push(key);
    }
  });

  const outRows = [];
  for (const cells of dataRows) {
    const rec = {
      enabled: true,
      group: "",
      fileName: "",
      prompt: "",
      text: "",
      layout: "",
      style1: "",
      ratio: "",
      refHint: "",
      vars: {},
    };
    mapping.forEach((role, ci) => {
      const val = String(cells[ci] ?? "").trim();
      if (!val || role === "ignore") return;
      if (role === "var") {
        rec.vars[colNames[ci]] = val;
      } else if (role === "layout" || role === "style1") {
        rec[role] = val.toUpperCase();
      } else if (role === "prompt" && rec.prompt) {
        rec.prompt += "\n" + val;
      } else if (role === "text" && rec.text) {
        rec.text += "\n" + val;
      } else {
        rec[role] = val;
      }
    });
    const hasContent = Boolean(rec.prompt || rec.text || Object.keys(rec.vars).length > 0);
    if (hasContent) outRows.push(rec);
  }
  return { rows: outRows, varColumns };
}

/**
 * Dual-channel table import modal:
 * 1) Fast zero-LLM direct column mapping (.xlsx/.csv/.tsv/paste up to 2,000 rows)
 * 2) One-click switch to legacy AI Smart Parse for unstructured short tables
 */
export function openCanvasDirectTableImportModal({
  node,
  catalog = null,
  modelRef = "",
  onApplyDirect = null,
  onApplyAI = null,
} = {}) {
  let rawRows = [];
  let truncated = false;
  let hasHeader = true;
  let headers = [];
  let mapping = [];
  let importMode = "append"; // append | overwrite
  let loadingFile = false;
  let fileInfo = "";
  let dlg = null;

  const rawTa = el("textarea", {
    class: "textarea cti-raw-ta",
    rows: "5",
    placeholder: "直接从 Excel / WPS / 飞书表格 Ctrl+V 粘贴（支持 500～2000 行，秒级无损导入），或点击上方「上传 .xlsx / .csv / .tsv」…",
  });
  const fileInput = el("input", {
    type: "file",
    accept: ".xlsx,.csv,.tsv,.txt,text/csv,text/plain,application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
    class: "hidden",
  });
  const fileBadge = el("span", { class: "muted", style: { fontSize: "12px" } });
  const mapHost = el("div", { class: "col", style: { gap: "8px" } });
  const previewHost = el("div", { class: "col", style: { gap: "6px" } });
  const applyBtn = el("button", { type: "button", class: "btn btn-primary", disabled: true }, "导入到数据表");

  const headerChk = el("input", { type: "checkbox", checked: true });
  headerChk.addEventListener("change", () => {
    hasHeader = headerChk.checked;
    headers = hasHeader && rawRows.length
      ? rawRows[0].map((c, i) => String(c || "").trim() || `列${i + 1}`)
      : (rawRows[0] || []).map((_, i) => `列${i + 1}`);
    mapping = guessColumnMapping(headers);
    renderMappingAndPreview();
  });

  const ingestGrid = (grid, isTruncated = false, label = "") => {
    rawRows = Array.isArray(grid) ? grid : [];
    truncated = Boolean(isTruncated);
    if (label) fileInfo = label;
    if (rawRows.length) {
      hasHeader = looksLikeHeaderRow(rawRows);
      headerChk.checked = hasHeader;
      headers = hasHeader
        ? rawRows[0].map((c, i) => String(c || "").trim() || `列${i + 1}`)
        : rawRows[0].map((_, i) => `列${i + 1}`);
      mapping = guessColumnMapping(headers);
    } else {
      headers = [];
      mapping = [];
    }
    renderMappingAndPreview();
  };

  let parseTimer = null;
  rawTa.addEventListener("input", () => {
    clearTimeout(parseTimer);
    parseTimer = setTimeout(() => {
      const parsed = parseDelimitedTable(rawTa.value, 2001);
      ingestGrid(parsed.rows, parsed.truncated, parsed.rows.length ? `已从粘贴文本识别 ${parsed.rows.length} 行` : "");
    }, 180);
  });

  fileInput.addEventListener("change", async () => {
    const f = fileInput.files?.[0];
    fileInput.value = "";
    if (!f) return;
    loadingFile = true;
    fileBadge.textContent = `⏳ 正在高速读取 ${f.name}…`;
    applyBtn.disabled = true;
    try {
      const lower = f.name.toLowerCase();
      if (lower.endsWith(".xlsx")) {
        const b64 = await readFileAsBase64(f);
        const res = await api("POST", "/api/canvas/table/extract", {
          fileName: f.name,
          fileBase64: b64,
          maxRows: 2000,
        });
        rawTa.value = "";
        ingestGrid(res?.rows || [], Boolean(res?.truncated), `📎 ${f.name} · 共 ${res?.totalRows || 0} 行 × ${res?.colCount || 0} 列`);
      } else {
        const txt = await readFileAsText(f);
        rawTa.value = txt.length > 60000 ? txt.slice(0, 60000) + "\n…（完整文件已加载至内存）" : txt;
        const parsed = parseDelimitedTable(txt, 2001);
        ingestGrid(parsed.rows, parsed.truncated, `📎 ${f.name} · 共 ${parsed.rows.length} 行`);
      }
    } catch (e) {
      fileBadge.textContent = "";
      toast(e?.message || "读取表格文件失败", { type: "error" });
    } finally {
      loadingFile = false;
      renderMappingAndPreview();
    }
  });

  const renderMappingAndPreview = () => {
    clear(mapHost);
    clear(previewHost);
    fileBadge.textContent = fileInfo;

    const dataCount = hasHeader ? Math.max(0, rawRows.length - 1) : rawRows.length;
    if (!rawRows.length) {
      applyBtn.disabled = true;
      applyBtn.textContent = "导入到数据表";
      previewHost.appendChild(el("div", { class: "muted", style: { padding: "14px", textAlign: "center", fontSize: "12.5px" } },
        "粘贴任意表格或上传 .xlsx / .csv / .tsv，即可自动识别列并秒级导入最多 2000 行（不消耗 AI 额度）。"
      ));
      return;
    }

    // Column mapping bar
    const mapGrid = el("div", { class: "pc-dimp-map-grid" },
      ...headers.map((h, ci) => {
        const sample = String((hasHeader ? rawRows[1] : rawRows[0])?.[ci] || "").slice(0, 26);
        const sel = el("select", { class: "select select-sm", "aria-label": `列 ${h} 映射` },
          ...MAPPING_ROLES.map((r) => el("option", { value: r.key, selected: mapping[ci] === r.key }, r.label))
        );
        sel.addEventListener("change", () => {
          mapping[ci] = sel.value;
          renderMappingAndPreview();
        });
        return el("div", { class: "pc-dimp-col-card" },
          el("div", { class: "row", style: { justifyContent: "space-between", gap: "6px", alignItems: "center" } },
            el("strong", { style: { fontSize: "12px" } }, h),
            el("span", { class: "muted mono", style: { fontSize: "10.5px" } }, `第 ${ci + 1} 列`)
          ),
          sel,
          el("small", { class: "muted", style: { fontSize: "11px", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" } }, sample ? `示例：${sample}` : "示例：（空）")
        );
      })
    );

    const built = buildSheetRowsFromGrid(rawRows, { hasHeader, headers, mapping });
    mapHost.append(
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", flexWrap: "wrap", gap: "8px" } },
        el("strong", { style: { fontSize: "12.5px" } }, `列映射设置（共 ${dataCount} 行数据，有效 ${built.rows.length} 行${truncated ? " · 已按 2000 行上限截断" : ""}）`),
        el("label", { class: "row", style: { gap: "5px", alignItems: "center", fontSize: "12px", cursor: "pointer" } },
          headerChk,
          el("span", null, "首行作为表头")
        )
      ),
      mapGrid
    );

    if (built.varColumns.length) {
      mapHost.append(el("div", { class: "pc-dimp-var-hint" },
        `🧩 检测到 ${built.varColumns.length} 个变量列（${built.varColumns.map((v) => `{{${v}}}`).join("、")}），导入后自动开启模板变量列，可在数据表顶部编写公共模板。`
      ));
    }

    // Preview table (first 6 mapped rows)
    const sampleRows = built.rows.slice(0, 6);
    if (sampleRows.length) {
      const tbl = el("table", { class: "pc-dimp-preview-table" },
        el("thead", null, el("tr", null,
          el("th", null, "#"),
          el("th", null, "分组"),
          el("th", null, "主题 / 提示词"),
          el("th", null, "画面文案"),
          el("th", null, "图型/画风/比例"),
          built.varColumns.length ? el("th", null, "变量值") : null
        )),
        el("tbody", null, ...sampleRows.map((r, i) => el("tr", null,
          el("td", { class: "mono muted" }, String(i + 1)),
          el("td", null, r.group || "—"),
          el("td", null, (r.prompt || "").slice(0, 60) || "（用模板渲染）"),
          el("td", null, (r.text || "").slice(0, 36) || "—"),
          el("td", { class: "mono" }, [r.layout, r.style1, r.ratio].filter(Boolean).join(" · ") || "沿用全局"),
          built.varColumns.length ? el("td", null, Object.entries(r.vars || {}).map(([k, v]) => `${k}=${v}`).join("；").slice(0, 48)) : null
        )))
      );
      previewHost.append(
        el("div", { class: "muted", style: { fontSize: "11.5px" } }, `前 ${sampleRows.length} 行预览${built.rows.length > 6 ? `（共 ${built.rows.length} 行）` : ""}：`),
        el("div", { style: { overflowX: "auto" } }, tbl)
      );
    }

    applyBtn.disabled = loadingFile || built.rows.length === 0;
    applyBtn.textContent = built.rows.length ? `确认导入 ${built.rows.length} 行` : "请至少映射 1 列有效内容";
  };

  const modeAppend = el("input", { type: "radio", name: "pc_dimp_mode", value: "append", checked: true });
  const modeOverwrite = el("input", { type: "radio", name: "pc_dimp_mode", value: "overwrite" });
  modeAppend.addEventListener("change", () => { if (modeAppend.checked) importMode = "append"; });
  modeOverwrite.addEventListener("change", () => { if (modeOverwrite.checked) importMode = "overwrite"; });

  applyBtn.addEventListener("click", () => {
    const built = buildSheetRowsFromGrid(rawRows, { hasHeader, headers, mapping });
    if (!built.rows.length) return toast("没有可导入的有效行", { type: "warn" });
    onApplyDirect?.({ rows: built.rows, varColumns: built.varColumns, importMode });
    dlg?._closeSelf?.();
  });

  const body = el("div", { class: "col pc-dimp-body", style: { gap: "12px", minWidth: "min(760px, 88vw)" } },
    el("div", { class: "row", style: { gap: "8px", alignItems: "center", justifyContent: "space-between", flexWrap: "wrap" } },
      el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
        el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => fileInput.click() }, "📂 上传 .xlsx / .csv / .tsv"),
        fileInput,
        fileBadge
      ),
      onApplyAI ? el("button", {
        type: "button",
        class: "btn btn-sm",
        title: "如果你的表格是杂乱卖点需要 AI 改写成场景提示词（≤24行），可切到 AI 智能解析",
        onClick: () => {
          dlg?._closeSelf?.();
          openCanvasTableImportModal({ node, catalog, modelRef, onApply: onApplyAI });
        },
      }, "✨ 改用 AI 智能解析（≤24行）") : null
    ),
    rawTa,
    el("div", { class: "row", style: { gap: "14px", alignItems: "center", fontSize: "12px" } },
      el("span", { class: "muted" }, "导入方式："),
      el("label", { class: "row", style: { gap: "4px", alignItems: "center", cursor: "pointer" } }, modeAppend, el("span", null, "追加到末尾")),
      el("label", { class: "row", style: { gap: "4px", alignItems: "center", cursor: "pointer" } }, modeOverwrite, el("span", null, "覆盖现有全部行"))
    ),
    mapHost,
    previewHost
  );

  renderMappingAndPreview();
  dlg = showStackedModal("📊 批量表格导入（直通列映射 · 支持 2000 行）", body, [
    el("button", { type: "button", class: "btn", onClick: () => dlg?._closeSelf?.() }, "取消"),
    applyBtn,
  ], { className: "pc-dimp-modal" });

  return dlg;
}
