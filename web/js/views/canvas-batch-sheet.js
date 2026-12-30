import { SAVE_SHORTCUT_HINT, api, clear, closeModal, copyText, el, hasStackedModalOpen, inkFeedback, localImg, pulseAnchor, registerSaveShortcut, showModal, showStackedModal, toast } from "../api.js";
import { extractFileNameParts, openMediaLightbox, openRenameImageFileModal, sanitizeClientFileName } from "../lightbox.js";
import { openResourceDialog, resourceDisplayCode, resourceId, resourceName, resourceThumbUrl } from "./studio-controls.js";
import { createSketchSpinnerSvg } from "./sketch-fx.js";
import { openCanvasDirectTableImportModal, parseDelimitedTable, buildSheetRowsFromGrid, guessColumnMapping, looksLikeHeaderRow } from "./canvas-table-direct-import.js";

export const SHEET_AUTO_THRESHOLD = 9;
const SHEET_OVERSCAN = 8;
const SHEET_RATIOS = ["3:4", "4:3", "1:1", "9:16", "16:9", "2:3", "3:2", "4:5", "21:9"];
const SHEET_RATIO_LABELS = {
  "3:4": "小红书",
  "4:3": "横版",
  "1:1": "方图",
  "9:16": "手机竖屏",
  "16:9": "横屏",
  "2:3": "竖版海报",
  "3:2": "笔记本",
  "4:5": "手表",
  "21:9": "带鱼屏",
};

export const DEFAULT_SHEET_COL_WIDTHS = {
  group: 112,
  fileName: 148,
  prompt: 360,
  text: 200,
  override: 184,
  status: 124,
};
const DEFAULT_VAR_COL_WIDTH = 138;
const SHEET_COL_MIN_WIDTH = 72;
const SHEET_COL_MAX_WIDTH = 1400;
const SHEET_ROW_MIN_HEIGHT = 36;
const SHEET_ROW_MAX_HEIGHT = 420;
const SHEET_DEFAULT_ROW_HEIGHT = 56;

function newRowId() {
  return `sr_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 7)}`;
}

export function createSheetRow(partial = {}) {
  return {
    id: String(partial.id || "").trim() || newRowId(),
    enabled: partial.enabled !== false,
    group: String(partial.group || "").trim(),
    fileName: String(partial.fileName || "").trim(),
    prompt: String(partial.prompt ?? ""),
    text: String(partial.text ?? ""),
    vars: partial.vars && typeof partial.vars === "object" && !Array.isArray(partial.vars) ? { ...partial.vars } : {},
    layout: String(partial.layout || "").trim().toUpperCase(),
    style1: String(partial.style1 || "").trim(),
    ratio: String(partial.ratio || "").trim(),
    refs: Array.isArray(partial.refs) ? partial.refs.map((r) => ({ ...r })) : [],
    refHint: String(partial.refHint || "").trim(),
    status: ["pending", "queued", "running", "done", "failed"].includes(partial.status) ? partial.status : "pending",
    error: String(partial.error || ""),
    activeImagePath: String(partial.activeImagePath || ""),
    activeThumbPath: String(partial.activeThumbPath || ""),
    history: Array.isArray(partial.history) ? partial.history.map((h) => ({ ...h })) : [],
    starred: Boolean(partial.starred),
    needsRedraw: Boolean(partial.needsRedraw),
  };
}

export function extractTemplateVars(tpl = "") {
  const out = [];
  const re = /\{\{\s*([^{}]+?)\s*\}\}/g;
  let m;
  while ((m = re.exec(String(tpl || ""))) !== null) {
    const key = m[1].trim();
    if (key && !out.includes(key)) out.push(key);
  }
  return out;
}

export function renderTemplateText(tpl = "", vars = {}) {
  const src = String(tpl || "");
  if (!src) return "";
  return src.replace(/\{\{\s*([^{}]+?)\s*\}\}/g, (_, rawKey) => {
    const k = String(rawKey || "").trim();
    const v = vars && Object.prototype.hasOwnProperty.call(vars, k) ? vars[k] : "";
    return String(v ?? "").trim();
  }).trim();
}

export function formatDurationCN(ms) {
  const n = Math.max(0, Number(ms) || 0);
  if (n < 1000) return "0s";
  const sec = n / 1000;
  if (sec < 60) return `${sec < 10 ? sec.toFixed(1) : Math.round(sec)}s`;
  const totalSec = Math.round(sec);
  const mins = Math.floor(totalSec / 60);
  const remSec = totalSec % 60;
  if (mins < 60) return remSec > 0 ? `${mins}分${remSec}秒` : `${mins}分`;
  const hrs = Math.floor(mins / 60);
  const remMin = mins % 60;
  return remMin > 0 ? `${hrs}小时${remMin}分` : `${hrs}小时`;
}

export function normalizeSheetView(rawView) {
  const src = rawView && typeof rawView === "object" ? rawView : {};
  const colWidths = {};
  if (src.colWidths && typeof src.colWidths === "object") {
    for (const [k, v] of Object.entries(src.colWidths)) {
      const n = Math.round(Number(v));
      if (k && Number.isFinite(n) && n >= SHEET_COL_MIN_WIDTH) {
        colWidths[k] = Math.min(SHEET_COL_MAX_WIDTH, n);
      }
    }
  }
  const rowHeights = {};
  if (src.rowHeights && typeof src.rowHeights === "object") {
    for (const [k, v] of Object.entries(src.rowHeights)) {
      const n = Math.round(Number(v));
      if (k && Number.isFinite(n) && n >= SHEET_ROW_MIN_HEIGHT) {
        rowHeights[k] = Math.min(SHEET_ROW_MAX_HEIGHT, n);
      }
    }
  }
  const defH = Math.round(Number(src.defaultRowHeight));
  const defaultRowHeight = Number.isFinite(defH) && defH >= SHEET_ROW_MIN_HEIGHT
    ? Math.min(200, defH)
    : SHEET_DEFAULT_ROW_HEIGHT;
  const hiddenCols = Array.isArray(src.hiddenCols)
    ? [...new Set(src.hiddenCols.map((c) => String(c || "").trim()).filter((c) => c && c !== "chk" && c !== "idx" && c !== "prompt" && c !== "status"))]
    : [];
  return {
    wrapText: src.wrapText !== false,
    autoRowHeight: src.autoRowHeight !== false,
    defaultRowHeight,
    colWidths,
    rowHeights,
    hiddenCols,
  };
}

export function getSheetColWidth(colKey, view) {
  const custom = Number(view?.colWidths?.[colKey]);
  if (Number.isFinite(custom) && custom >= SHEET_COL_MIN_WIDTH) {
    return Math.min(SHEET_COL_MAX_WIDTH, Math.round(custom));
  }
  if (Object.prototype.hasOwnProperty.call(DEFAULT_SHEET_COL_WIDTHS, colKey)) {
    return DEFAULT_SHEET_COL_WIDTHS[colKey];
  }
  return DEFAULT_VAR_COL_WIDTH;
}

export function estimateTextDisplayUnits(str = "") {
  const s = String(str ?? "");
  let units = 0;
  for (let i = 0; i < s.length; i++) {
    const code = s.charCodeAt(i);
    if (code > 0x2e7f) units += 1.0;
    else if (code === 32 || code === 9) units += 0.36;
    else units += 0.56;
  }
  return units;
}

export function computeRowHeight(row, sheet, view, widthOverrides = null) {
  const v = view || normalizeSheetView();
  const manual = Number(v.rowHeights?.[row?.id]);
  if (Number.isFinite(manual) && manual >= SHEET_ROW_MIN_HEIGHT) {
    return Math.min(SHEET_ROW_MAX_HEIGHT, Math.round(manual));
  }
  const base = Math.max(SHEET_ROW_MIN_HEIGHT, Number(v.defaultRowHeight) || SHEET_DEFAULT_ROW_HEIGHT);
  if (!v.wrapText || !v.autoRowHeight) {
    return row?.activeImagePath ? Math.max(base, 54) : base;
  }
  const colWOf = (k) => Number(widthOverrides?.[k]) || getSheetColWidth(k, v);
  const hidden = new Set(v.hiddenCols || []);
  const checks = [];
  if (!hidden.has("group") && row?.group) {
    checks.push([row.group, colWOf("group")]);
  }
  if (!hidden.has("fileName") && row?.fileName) {
    checks.push([row.fileName, colWOf("fileName")]);
  }
  for (const vc of sheet?.varColumns || []) {
    const ck = `var:${vc}`;
    if (!hidden.has(ck) && row?.vars?.[vc]) {
      checks.push([String(row.vars[vc]), colWOf(ck)]);
    }
  }
  const promptText = sheet?.template ? resolveRowPrompt(row, sheet) : String(row?.prompt || "");
  if (promptText) checks.push([promptText, colWOf("prompt")]);
  if (!hidden.has("text") && row?.text) {
    checks.push([String(row.text), colWOf("text")]);
  }

  let maxLines = 1;
  for (const [txt, colW] of checks) {
    const innerPx = Math.max(44, colW - 22);
    const unitsPerLine = Math.max(4, innerPx / 12.6);
    const parts = String(txt).split(/\r?\n/);
    let lines = 0;
    for (const part of parts) {
      const u = estimateTextDisplayUnits(part);
      lines += Math.max(1, Math.ceil(u / unitsPerLine));
    }
    if (lines > maxLines) maxLines = lines;
  }
  const needed = Math.ceil(maxLines * 19.5 + 20);
  const withThumb = row?.activeImagePath ? Math.max(needed, 54) : needed;
  return Math.min(SHEET_ROW_MAX_HEIGHT, Math.max(base, withThumb));
}

export function computeAutoFitColWidth(colKey, rows = [], sheet = null) {
  const list = Array.isArray(rows) ? rows : [];
  const sampleStep = list.length > 250 ? Math.ceil(list.length / 250) : 1;
  let headerUnits = 4;
  if (colKey === "group") headerUnits = 4;
  else if (colKey === "fileName") headerUnits = 6;
  else if (colKey === "prompt") headerUnits = 10;
  else if (colKey === "text") headerUnits = 6;
  else if (colKey === "override") headerUnits = 10;
  else if (colKey === "status") headerUnits = 7;
  else if (colKey.startsWith("var:")) headerUnits = estimateTextDisplayUnits(colKey.slice(4)) + 3;

  let maxUnits = headerUnits;
  for (let i = 0; i < list.length; i += sampleStep) {
    const r = list[i];
    if (!r) continue;
    let val = "";
    if (colKey === "group") val = r.group || "";
    else if (colKey === "fileName") val = r.fileName || "";
    else if (colKey === "prompt") val = sheet?.template ? resolveRowPrompt(r, sheet) : (r.prompt || "");
    else if (colKey === "text") val = r.text || "";
    else if (colKey === "override") val = [r.layout, r.style1, r.ratio].filter(Boolean).join(" · ") || "沿用全局";
    else if (colKey === "status") val = r.status === "failed" ? "✕ 失败" : (r.activeImagePath ? "已完成" : "待出图");
    else if (colKey.startsWith("var:")) val = String(r.vars?.[colKey.slice(4)] || "");
    const lines = String(val).split(/\r?\n/);
    for (const ln of lines) {
      const u = estimateTextDisplayUnits(ln);
      if (u > maxUnits) maxUnits = u;
    }
  }
  const cap = colKey === "prompt" ? 560 : (colKey === "text" ? 420 : 340);
  const minW = colKey === "prompt" ? 200 : (colKey === "status" ? 108 : 88);
  const px = Math.ceil(maxUnits * 12.8 + 34);
  return Math.max(minW, Math.min(cap, px));
}

export function buildRowOffsets(rows = [], sheet = null, view = null, widthOverrides = null) {
  const n = rows.length;
  const heights = new Array(n);
  const offsets = new Array(n + 1);
  let y = 0;
  offsets[0] = 0;
  for (let i = 0; i < n; i++) {
    const h = computeRowHeight(rows[i], sheet, view, widthOverrides);
    heights[i] = h;
    y += h;
    offsets[i + 1] = y;
  }
  return { offsets, heights, totalHeight: y };
}

export function findRowIndexByOffset(offsets, y) {
  const n = (offsets?.length || 1) - 1;
  if (n <= 0 || y <= 0) return 0;
  if (y >= offsets[n]) return n - 1;
  let lo = 0;
  let hi = n - 1;
  while (lo <= hi) {
    const mid = (lo + hi) >> 1;
    if (offsets[mid + 1] <= y) lo = mid + 1;
    else if (offsets[mid] > y) hi = mid - 1;
    else return mid;
  }
  return Math.max(0, Math.min(n - 1, lo));
}

export function insertSheetRowAt(rows, index, partial = {}) {
  const nr = createSheetRow(partial);
  const idx = Math.max(0, Math.min(rows.length, Number(index) || 0));
  rows.splice(idx, 0, nr);
  return nr;
}

export function duplicateSheetRowAt(rows, index) {
  const src = rows[index];
  if (!src) return null;
  const clone = createSheetRow({
    enabled: src.enabled,
    group: src.group,
    prompt: src.prompt,
    text: src.text,
    vars: { ...(src.vars || {}) },
    layout: src.layout,
    style1: src.style1,
    ratio: src.ratio,
    refs: Array.isArray(src.refs) ? src.refs.map((r) => ({ ...r })) : [],
    refHint: src.refHint,
  });
  rows.splice(index + 1, 0, clone);
  return clone;
}

export function sortSheetRowsByColumn(rows, colKey, dir = "asc", sheet = null) {
  const sign = dir === "desc" ? -1 : 1;
  const valOf = (r) => {
    if (colKey === "group") return String(r?.group || "");
    if (colKey === "fileName") return String(r?.fileName || "");
    if (colKey === "prompt") return String(sheet?.template ? resolveRowPrompt(r, sheet) : (r?.prompt || ""));
    if (colKey === "text") return String(r?.text || "");
    if (colKey === "override") return [r?.layout, r?.style1, r?.ratio].filter(Boolean).join(" ");
    if (colKey === "status") return String(r?.status || "pending");
    if (colKey.startsWith("var:")) return String(r?.vars?.[colKey.slice(4)] || "");
    return "";
  };
  rows.sort((a, b) => {
    const va = valOf(a);
    const vb = valOf(b);
    if (!va && !vb) return 0;
    if (!va) return 1;
    if (!vb) return -1;
    return va.localeCompare(vb, "zh-Hans-CN", { numeric: true, sensitivity: "base" }) * sign;
  });
  return rows;
}

/**
 * Ensures node.sheet has a valid, normalized structure while preserving existing row states.
 */
export function normalizeSheetState(rawSheet, node) {
  const base = rawSheet && typeof rawSheet === "object" ? rawSheet : {};
  const rows = Array.isArray(base.rows) ? base.rows.map((r) => createSheetRow(r)) : [];
  const varColumns = Array.isArray(base.varColumns)
    ? [...new Set(base.varColumns.map((v) => String(v || "").trim()).filter(Boolean))]
    : [];
  const template = String(base.template || "");
  const textTemplate = String(base.textTemplate || "");
  for (const v of [...extractTemplateVars(template), ...extractTemplateVars(textTemplate)]) {
    if (!varColumns.includes(v)) varColumns.push(v);
  }
  const enabled = Boolean(base.enabled) || rows.length >= SHEET_AUTO_THRESHOLD;
  return {
    enabled,
    template,
    textTemplate,
    varColumns,
    activeJobId: String(base.activeJobId || "").trim(),
    view: normalizeSheetView(base.view),
    rows,
  };
}

/**
 * Losslessly promotes a legacy parameters node's parallel fields arrays into node.sheet.rows.
 * Safe to call repeatedly: if node.sheet already holds rows, returns it unchanged.
 */
export function promoteFieldsToSheet(node) {
  if (!node || node.type !== "parameters") return null;
  if (node.sheet && Array.isArray(node.sheet.rows) && node.sheet.rows.length > 0) {
    node.sheet = normalizeSheetState(node.sheet, node);
    node.sheet.enabled = true;
    return node.sheet;
  }
  const fields = node.fields && typeof node.fields === "object" ? node.fields : {};
  const prompts = Array.isArray(fields.prompt) ? fields.prompt : [];
  const texts = Array.isArray(fields.text) ? fields.text : [];
  const layouts = Array.isArray(fields.layout) ? fields.layout : [];
  const styles = Array.isArray(fields.style1) ? fields.style1 : [];
  const ratios = Array.isArray(fields.ratio) ? fields.ratio : [];
  const fileNames = Array.isArray(fields.fileName) ? fields.fileName : [];
  const themeRefs = Array.isArray(node.themeRefs) ? node.themeRefs : [];
  const themeHints = Array.isArray(node.themeRefHints) ? node.themeRefHints : [];

  const count = Math.max(1, prompts.length);
  const rows = [];
  for (let i = 0; i < count; i++) {
    const styleVal = styles.length > 1 ? styles[i] : "";
    const styleStr = typeof styleVal === "object" && styleVal ? String(styleVal.style1 || "") : String(styleVal || "");
    const layoutVal = layouts.length > 1 ? String(layouts[i] || "").trim().toUpperCase() : "";
    const ratioVal = ratios.length > 1 ? String(ratios[i] || "").trim() : "";
    const textVal = texts.length > 1 ? String(texts[i] || "") : (i === 0 && texts.length === 1 && count === 1 ? String(texts[0] || "") : "");
    const fileNameVal = String(fileNames[i] || "").trim();
    rows.push(createSheetRow({
      fileName: fileNameVal,
      prompt: String(prompts[i] || ""),
      text: textVal,
      layout: layoutVal,
      style1: styleStr,
      ratio: ratioVal,
      refs: Array.isArray(themeRefs[i]) ? themeRefs[i] : [],
      refHint: String(themeHints[i] || ""),
    }));
  }
  node.sheet = normalizeSheetState({
    enabled: true,
    template: "",
    textTemplate: "",
    varColumns: [],
    activeJobId: node.sheet?.activeJobId || "",
    rows,
  }, node);
  // Keep global single defaults in fields so canvas-level changes propagate cleanly.
  if (styles.length > 1) node.fields.style1 = [styles[0]];
  if (layouts.length > 1) node.fields.layout = [layouts[0]];
  if (ratios.length > 1) node.fields.ratio = [ratios[0]];
  if (texts.length > 1) node.fields.text = [texts[0]];
  return node.sheet;
}

/**
 * Demotes a small sheet (<= 12 rows) back to standard card editing if the user prefers.
 */
export function demoteSheetToFields(node) {
  if (!node?.sheet || !Array.isArray(node.sheet.rows)) return;
  const rows = node.sheet.rows.filter((r) => r.enabled !== false);
  const list = rows.length ? rows : [createSheetRow()];
  if (!node.fields || typeof node.fields !== "object") node.fields = {};
  node.fields.prompt = list.map((r) => resolveRowPrompt(r, node.sheet));
  const texts = list.map((r) => resolveRowText(r, node.sheet));
  if (texts.some(Boolean)) {
    node.fields.text = texts;
    if (!node.fieldOrder.includes("text")) node.fieldOrder.push("text");
  }
  if (list.some((r) => r.layout)) {
    const defL = String(node.fields.layout?.[0] || "");
    node.fields.layout = list.map((r) => r.layout || defL);
    if (!node.fieldOrder.includes("layout")) node.fieldOrder.push("layout");
  }
  if (list.some((r) => r.fileName)) {
    node.fields.fileName = list.map((r) => String(r.fileName || "").trim());
  } else {
    delete node.fields.fileName;
  }
  node.themeRefs = list.map((r) => Array.isArray(r.refs) ? r.refs : []);
  node.themeRefHints = list.map((r) => r.refHint || "");
  node.mode = list.length > 1 ? "zip" : "cartesian";
  node.sheet.enabled = false;
}

function trimOuterBlankLinesOnly(raw) {
  const s = String(raw ?? "").replace(/\r\n?/g, "\n");
  if (!s.trim()) return "";
  const lines = s.split("\n");
  if (!lines.some((ln) => /^[ \t\u3000]+\S/.test(ln) || /\S[ \t\u3000]{2,}\S/.test(ln))) return s.trim();
  let a = 0;
  let b = lines.length;
  while (a < b && !lines[a].trim()) a++;
  while (b > a && !lines[b - 1].trim()) b--;
  return lines.slice(a, b).map((ln) => ln.replace(/[ \t\u3000]+$/g, "")).join("\n");
}

export function resolveRowPrompt(row, sheet) {
  const tpl = trimOuterBlankLinesOnly(sheet?.template || "");
  const base = trimOuterBlankLinesOnly(row?.prompt || "");
  if (!tpl) return base;
  const rendered = renderTemplateText(tpl, row?.vars || {});
  if (rendered && base) return `${rendered}\n${base}`;
  return rendered || base;
}

export function resolveRowText(row, sheet) {
  const tpl = trimOuterBlankLinesOnly(sheet?.textTemplate || "");
  const base = trimOuterBlankLinesOnly(row?.text || "");
  if (!tpl) return base;
  const rendered = renderTemplateText(tpl, row?.vars || {});
  if (rendered && base) return `${rendered}\n${base}`;
  return rendered || base;
}

/**
 * Resolves a row's custom filename (supporting {{var}}, {index}, {group}),
 * returning a sanitized base name without extension, or "" when left blank (#850).
 */
export function resolveRowFileName(row, sheet, rowIndex = 1) {
  const raw = String(row?.fileName || "").trim();
  if (!raw) return "";
  let s = renderTemplateText(raw, row?.vars || {});
  const idxPad = String(Math.max(1, Number(rowIndex) || 1)).padStart(3, "0");
  s = s.replace(/\{index\}/gi, idxPad).replace(/\{group\}/gi, String(row?.group || "").trim());
  return sanitizeClientFileName(s);
}

/**
 * Computes the export filename preview matching backend canvasSheetExport (#850).
 */
export function buildExportFilenamePreview(row, rowIndex, sheet, nameTemplate = "{index}_{group}_{title}") {
  const idx = Math.max(1, Number(rowIndex) || 1);
  const idxPad = String(idx).padStart(3, "0");
  const ext = extractFileNameParts(row?.activeImagePath || "").ext || ".png";
  const grpSeg = sanitizeClientFileName(row?.group || "").slice(0, 20);
  const titleSrc = (resolveRowPrompt(row, sheet) || resolveRowText(row, sheet) || `item_${idx}`).slice(0, 24);
  const titleSeg = sanitizeClientFileName(titleSrc) || `item_${idxPad}`;
  const customSeg = resolveRowFileName(row, sheet, idx);
  const rawTpl = String(nameTemplate || "").trim();
  const isDefaultTpl = !rawTpl || rawTpl === "{index}_{group}_{title}";
  let base = "";
  if (customSeg && isDefaultTpl) {
    base = customSeg;
  } else {
    base = (rawTpl || "{index}_{group}_{title}")
      .replace(/\{filename\}/gi, customSeg || titleSeg)
      .replace(/\{index\}/gi, idxPad)
      .replace(/\{group\}/gi, grpSeg)
      .replace(/\{title\}/gi, titleSeg)
      .replace(/__+/g, "_");
    base = sanitizeClientFileName(base);
  }
  if (!base) base = `${idxPad}_${titleSeg}`;
  return base + ext;
}

export function sheetSummaryStats(node) {
  const rows = Array.isArray(node?.sheet?.rows) ? node.sheet.rows : [];
  let enabled = 0;
  let done = 0;
  let failed = 0;
  let running = 0;
  let starred = 0;
  let needsRedraw = 0;
  for (const r of rows) {
    if (r.enabled !== false) enabled++;
    if (r.status === "done" && r.activeImagePath) done++;
    else if (r.status === "failed") failed++;
    else if (r.status === "running" || r.status === "queued") running++;
    if (r.starred) starred++;
    if (r.needsRedraw) needsRedraw++;
  }
  return {
    total: rows.length,
    enabled,
    done,
    failed,
    running,
    pending: Math.max(0, enabled - done - failed - running),
    starred,
    needsRedraw,
  };
}

/**
 * Expands an enabled parameters node's sheet into combinedRows compatible with canvas.js expandRowsFromSources.
 */
export function expandSheetRows(node) {
  const sheet = node?.sheet;
  if (!sheet || !sheet.enabled || !Array.isArray(sheet.rows)) {
    return null;
  }
  const f = node.fields || {};
  const defStyle = Array.isArray(f.style1) ? f.style1[0] : "";
  const defLayout = Array.isArray(f.layout) ? String(f.layout[0] || "") : "";
  const defRatio = Array.isArray(f.ratio) && f.ratio[0] ? String(f.ratio[0]) : "3:4";
  const defMode = Array.isArray(f.mode) && f.mode[0] ? String(f.mode[0]) : "graphic-text";
  const defText = Array.isArray(f.text) && f.text[0] ? String(f.text[0]) : "";
  const defColor = Array.isArray(f.colors) ? f.colors[0] : "";
  const defTone = Array.isArray(f.tones) ? f.tones[0] : "";
  const defMood = Array.isArray(f.moods) ? f.moods[0] : "";
  const defWs = Array.isArray(f.whitespace) ? f.whitespace[0] : "";

  const expanded = [];
  sheet.rows.forEach((row, idx) => {
    if (row.enabled === false) return;
    const promptVal = resolveRowPrompt(row, sheet);
    const textVal = resolveRowText(row, sheet) || defText;
    const styleVal = row.style1 || defStyle;
    const layoutVal = row.layout || defLayout;
    const ratioVal = row.ratio || defRatio;
    const fileNameVal = resolveRowFileName(row, sheet, idx + 1);
    const rec = {
      prompt: promptVal,
      text: textVal,
      fileName: fileNameVal,
      style1: styleVal,
      layout: layoutVal,
      ratio: ratioVal,
      mode: defMode,
      comicNarration: node.comicNarration !== false,
      comicBubble: node.comicBubble !== false,
      _sheetRowId: row.id,
      _sheetRowIndex: idx + 1,
      _sheetGroup: row.group || "",
      _sheetFileName: fileNameVal,
      _sheetTitle: (row.group ? `${row.group} · ` : "") + (fileNameVal || promptVal || textVal || `第 ${idx + 1} 行`).slice(0, 20),
    };
    if (defColor) rec.colors = defColor;
    if (defTone) rec.tones = defTone;
    if (defMood) rec.moods = defMood;
    if (defWs) rec.whitespace = defWs;
    if (Array.isArray(row.refs) && row.refs.length) {
      rec.refs = row.refs;
    }
    expanded.push(rec);
  });

  return {
    combinedRows: expanded,
    count: expanded.length,
    name: node.title || "批量数据表",
    error: expanded.length ? "" : "批量数据表中没有已勾选的行，请先勾选或添加至少 1 行",
    mode: "sheet",
    isSheet: true,
    fieldCountSummary: [`${expanded.length} 行数据表`],
  };
}

/**
 * Pure bulk row mutator supporting column overrides, enable/disable, and find-replace.
 */
export function applyBulkRowPatch(rows, selectedIds, patch = {}) {
  const sel = selectedIds instanceof Set ? selectedIds : new Set(selectedIds || []);
  let changed = 0;
  rows.forEach((r, idx) => {
    if (!sel.has(r.id)) return;
    if (patch.style1 !== undefined) { r.style1 = String(patch.style1 || "").trim(); changed++; }
    if (patch.layout !== undefined) { r.layout = String(patch.layout || "").trim().toUpperCase(); changed++; }
    if (patch.ratio !== undefined) { r.ratio = String(patch.ratio || "").trim(); changed++; }
    if (patch.group !== undefined) { r.group = String(patch.group || "").trim(); changed++; }
    if (patch.fileName !== undefined) { r.fileName = String(patch.fileName || "").trim(); changed++; }
    if (patch.fileNameTemplate !== undefined) {
      const tpl = String(patch.fileNameTemplate || "").trim();
      if (!tpl) {
        r.fileName = "";
      } else {
        const idxPad = String(idx + 1).padStart(3, "0");
        const rendered = renderTemplateText(tpl, r.vars || {})
          .replace(/\{index\}/gi, idxPad)
          .replace(/\{group\}/gi, String(r.group || "").trim())
          .replace(/\{title\}/gi, sanitizeClientFileName(String(r.prompt || r.text || "").slice(0, 16)));
        r.fileName = sanitizeClientFileName(rendered);
      }
      changed++;
    }
    if (patch.enabled !== undefined) { r.enabled = Boolean(patch.enabled); changed++; }
    if (patch.findReplace && patch.findReplace.find) {
      const { find, replace = "", field = "prompt" } = patch.findReplace;
      if (field === "prompt" && r.prompt.includes(find)) {
        r.prompt = r.prompt.split(find).join(replace);
        changed++;
      } else if (field === "text" && r.text.includes(find)) {
        r.text = r.text.split(find).join(replace);
        changed++;
      } else if (field === "fileName" && String(r.fileName || "").includes(find)) {
        r.fileName = String(r.fileName || "").split(find).join(replace);
        changed++;
      }
    }
  });
  return changed;
}

/**
 * Merges live backend sheet job status into node.sheet.rows (updating active image, status, error, and history).
 */
export function mergeJobSnapshotIntoSheet(node, job) {
  if (!node?.sheet || !Array.isArray(node.sheet.rows) || !job || !Array.isArray(job.items)) return false;
  const byId = new Map(node.sheet.rows.map((r) => [r.id, r]));
  let changed = false;
  for (const ji of job.items) {
    const row = byId.get(ji.rowId);
    if (!row) continue;
    if (row.status !== ji.status) { row.status = ji.status; changed = true; }
    if ((row.error || "") !== (ji.error || "")) { row.error = ji.error || ""; changed = true; }
    if (ji.imagePath && row.activeImagePath !== ji.imagePath) {
      row.activeImagePath = ji.imagePath;
      row.activeThumbPath = ji.thumbPath || ji.imagePath;
      row.needsRedraw = false;
      row.history = Array.isArray(row.history) ? row.history : [];
      if (!row.history.some((h) => h.path === ji.imagePath)) {
        row.history.unshift({
          path: ji.imagePath,
          thumb: ji.thumbPath || ji.imagePath,
          runId: ji.runId || "",
          imageId: ji.imageId || "",
          createdAt: ji.updatedAt || new Date().toISOString(),
        });
        if (row.history.length > 12) row.history.length = 12;
      }
      changed = true;
    }
  }
  return changed;
}

/**
 * Reusable hand-drawn live execution telemetry HUD (for both fullscreen Batch Sheet & Canvas Output/Summary cards).
 */
export function buildSheetTelemetryHud(job, {
  compact = false,
  onPause = null,
  onResume = null,
  onRetryFailed = null,
  onStop = null,
  onOpenSheet = null,
} = {}) {
  if (!job) return null;
  const isRunning = job.status === "running";
  const isPaused = job.status === "paused";
  const isDone = job.status === "done" || job.status === "error" || job.status === "stopped";
  const total = Math.max(1, Number(job.total) || 1);
  const finished = (Number(job.completed) || 0) + (Number(job.failed) || 0);
  const pct = Math.min(100, Math.round((finished / total) * 100));

  const statusText = isRunning
    ? `手绘批量绘制中 · ${job.concurrency || 3} 路并发`
    : isPaused
      ? "已暂停 · 可随时断点续跑"
      : job.status === "stopped"
        ? "已终止 · 已完成图片已保存"
        : (job.failed > 0 ? `本批已结束（含 ${job.failed} 张失败）` : "本批全部绘制完成");

  const statsPills = [
    el("span", { class: "pc-hud-stat is-primary" }, `${job.completed || 0} / ${job.total || 0} (${pct}%)`),
    isRunning && job.running > 0 ? el("span", { class: "pc-hud-stat is-active" }, `⚡ 绘制中 ${job.running}`) : null,
    job.pending > 0 ? el("span", { class: "pc-hud-stat" }, `排队 ${job.pending}`) : null,
    job.failed > 0 ? el("span", { class: "pc-hud-stat is-fail" }, `失败 ${job.failed}`) : null,
    job.avgItemMs > 0 ? el("span", { class: "pc-hud-stat" }, `均速 ${(job.avgItemMs / 1000).toFixed(1)}s/张`) : null,
    job.throughputPerMin > 0 ? el("span", { class: "pc-hud-stat" }, `${job.throughputPerMin} 张/分`) : null,
    isRunning && job.etaMs > 0 ? el("span", { class: "pc-hud-stat is-eta" }, `预计剩余 ${formatDurationCN(job.etaMs)}`) : null,
    job.elapsedMs > 0 ? el("span", { class: "pc-hud-stat" }, `已用时 ${formatDurationCN(job.elapsedMs)}`) : null,
  ].filter(Boolean);

  const activeStrip = !compact && isRunning && Array.isArray(job.activeLabels) && job.activeLabels.length
    ? el("div", { class: "pc-hud-active-strip" },
        el("span", { class: "muted", style: { fontSize: "11px" } }, "正在画："),
        ...job.activeLabels.slice(0, 6).map((lbl) => el("span", { class: "pc-hud-worker-chip" },
          el("i", { class: "pc-hud-ink-dot", "aria-hidden": "true" }),
          lbl
        ))
      )
    : null;

  const events = Array.isArray(job.recentEvents) ? job.recentEvents.slice(-3).reverse() : [];
  const ticker = !compact && events.length
    ? el("div", { class: "pc-hud-ticker" },
        ...events.map((ev) => el("span", { class: `pc-hud-event is-${ev.kind || "info"}` },
          el("span", { class: "mono muted" }, ev.at || ""),
          " ",
          ev.message || ""
        ))
      )
    : null;

  const actions = el("div", { class: "row pc-hud-actions", style: { gap: "6px", flexShrink: 0, flexWrap: "wrap" } },
    ...[
      isRunning && onPause ? el("button", { type: "button", class: "btn btn-sm", onClick: onPause }, "⏸ 暂停") : null,
      isRunning && onStop ? el("button", { type: "button", class: "btn btn-sm btn-danger", onClick: onStop }, "⏹ 终止") : null,
      (isPaused || job.status === "stopped") && job.pending > 0 && onResume
        ? el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => onResume(false) }, `▶ 断点续跑 (${job.pending})`)
        : null,
      !isRunning && job.failed > 0 && onRetryFailed
        ? el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: onRetryFailed }, `↻ 重跑失败 (${job.failed})`)
        : null,
      onOpenSheet ? el("button", { type: "button", class: "btn btn-sm", onClick: onOpenSheet }, "⤢ 打开数据表") : null,
    ].filter(Boolean)
  );

  const iconEl = isRunning
    ? createSketchSpinnerSvg({ size: compact ? 28 : 40, className: "pc-hud-sketch" })
    : el("span", { class: "pc-hud-state-icon" }, isPaused ? "⏸" : (job.failed > 0 && isDone ? "⚠" : "✓"));

  return el("div", { class: `pc-sheet-hud is-${job.status || "idle"}${compact ? " is-compact" : ""}` },
    el("div", { class: "pc-hud-top" },
      iconEl,
      el("div", { class: "pc-hud-meta" },
        el("div", { class: "pc-hud-title-row" },
          el("strong", null, statusText),
          el("div", { class: "pc-hud-stats" }, ...statsPills)
        ),
        el("div", { class: "pc-hud-bar" },
          el("div", {
            class: "pc-hud-fill" + (isRunning && finished === 0 ? " is-indeterminate" : "") + (isRunning ? " is-live" : ""),
            style: { width: isRunning && finished === 0 ? "22%" : `${pct}%` },
          })
        )
      ),
      actions
    ),
    activeStrip,
    ticker
  );
}

/**
 * Stacked launch modal with Trial-first-3 recommendation + model/resolution/concurrency controls.
 */
export async function openSheetLaunchModal({
  title = "画布批量出图",
  totalCount = 0,
  selectedCount = 0,
  failedCount = 0,
  defaultModelRef = "",
  defaultResolution = "1k",
  onLaunch = null,
} = {}) {
  let modelRef = defaultModelRef || "";
  let resolution = defaultResolution || "1k";
  let concurrency = totalCount >= 20 ? 5 : 3;
  let trialCount = Math.min(3, Math.max(1, totalCount));
  let dlg = null;

  const modelSlot = el("div", { class: "ak-cs-review-model" }, el("span", { class: "muted", style: { fontSize: "12px" } }, "加载生图模型…"));
  Promise.all([
    api("GET", "/api/models").catch(() => ({})),
    import("./create.js").catch(() => null),
  ]).then(([modRes, createMod]) => {
    clear(modelSlot);
    if (!modelRef) modelRef = modRes?.defaultModel || "";
    if (typeof createMod?.buildGroupedModelSelect === "function") {
      const sel = createMod.buildGroupedModelSelect(modRes, modelRef, { ariaLabel: "批量生图模型" });
      sel.addEventListener("change", () => { modelRef = sel.value; });
      modelSlot.append(sel);
    } else {
      modelSlot.append(el("span", { class: "muted", style: { fontSize: "12px" } }, modelRef || "默认生图模型"));
    }
  }).catch(() => {});

  const resSel = el("select", { class: "select select-sm", "aria-label": "清晰度" },
    ...["1k", "2k", "4k"].map((r) => el("option", { value: r, selected: r === resolution }, r.toUpperCase()))
  );
  resSel.addEventListener("change", () => { resolution = resSel.value; });

  const concSel = el("select", { class: "select select-sm", "aria-label": "并发数" },
    ...[1, 2, 3, 5, 8, 10].map((c) => el("option", { value: String(c), selected: c === concurrency },
      c === 1 ? "1 路串行" : c === 3 ? "3 路并发（稳妥）" : c === 5 ? "5 路并发（高效）" : `${c} 路并发`
    ))
  );
  concSel.addEventListener("change", () => { concurrency = Number(concSel.value) || 3; });

  const leadText = totalCount > 10
    ? `本次共有 ${totalCount} 张待生成图片。建议先「试跑前 ${trialCount} 张」确认画风与版式无误，再一键续跑全量（支持随时暂停、断网重连与断点续跑）。`
    : `本次将提交 ${totalCount} 张进入持久化批量队列，过程进度、均速与预计剩余时间实时可见。`;

  const body = el("div", { class: "col", style: { gap: "12px", minWidth: "min(480px, 86vw)" } },
    el("p", { style: { margin: 0, lineHeight: 1.6, fontSize: "13px" } }, leadText),
    el("div", { class: "ak-cs-review-opts" },
      el("label", { class: "row", style: { gap: "6px", alignItems: "center", flex: "1 1 200px", minWidth: 0 } },
        el("span", { class: "muted", style: { fontSize: "12px", whiteSpace: "nowrap" } }, "生图模型"),
        modelSlot
      ),
      el("label", { class: "row", style: { gap: "6px", alignItems: "center" } },
        el("span", { class: "muted", style: { fontSize: "12px", whiteSpace: "nowrap" } }, "分辨率"),
        resSel
      ),
      el("label", { class: "row", style: { gap: "6px", alignItems: "center" } },
        el("span", { class: "muted", style: { fontSize: "12px", whiteSpace: "nowrap" } }, "并发"),
        concSel
      )
    ),
    el("div", { class: "muted", style: { fontSize: "11.5px", lineHeight: 1.5 } },
      "提示：作业按行逐条调度并实时落盘，单行限流自动退避重试，不会因中途失败或关闭窗口而丢失已出成图。"
    )
  );

  const fire = (runMode) => {
    dlg?._closeSelf?.();
    onLaunch?.({ runMode, trialCount, modelRef, resolution, concurrency });
  };

  const footer = [
    el("button", { type: "button", class: "btn btn-sm", onClick: () => dlg?._closeSelf?.() }, "取消"),
    failedCount > 0
      ? el("button", { type: "button", class: "btn btn-sm", onClick: () => fire("failed") }, `↻ 仅重跑失败 (${failedCount})`)
      : null,
    selectedCount > 0 && selectedCount < totalCount
      ? el("button", { type: "button", class: "btn btn-sm", onClick: () => fire("selected") }, `仅跑选中 (${selectedCount})`)
      : null,
    totalCount > 4
      ? el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => fire("trial") }, `🧪 先试跑前 ${trialCount} 张（推荐）`)
      : null,
    el("button", { type: "button", class: "btn btn-sm" + (totalCount <= 4 ? " btn-primary" : ""), onClick: () => fire("all") }, `🚀 启动全量 (${totalCount} 张)`),
  ].filter(Boolean);

  dlg = showStackedModal(`🚀 启动大批量出图 · ${title}`, body, footer, { className: "pc-sheet-launch-modal" });
  return dlg;
}

/**
 * Fullscreen Virtualized Batch Sheet Workspace + Rapid Review Wall.
 */
export function openCanvasBatchSheetModal({
  node,
  catalog = null,
  modelRef = "",
  defaultImageModel = "",
  defaultResolution = "1k",
  activeJob = null,
  onChanged = () => {},
  onSave = null,
  onStartSheetJob = null,
  onPauseJob = null,
  onResumeJob = null,
  onStopJob = null,
  onPickRefs = null,
  onApplyAIImport = null,
  onImageRenamed = null,
  registerJobSync = null,
  onClosed = null,
} = {}) {
  const sheet = promoteFieldsToSheet(node);
  if (!sheet) return;
  sheet.view = normalizeSheetView(sheet.view);
  const view = sheet.view;

  let viewMode = "table"; // table | review
  let searchQuery = "";
  let statusFilter = "all"; // all | enabled | pending | done | failed | starred | redraw
  let groupFilter = "";
  let showTemplateBar = Boolean(sheet.template || sheet.textTemplate || sheet.varColumns.length);
  let activeRowId = sheet.rows[0]?.id || "";
  const selectedIds = new Set();
  let curJob = activeJob || null;
  let unregisterSync = null;
  let lastScrollTop = 0;
  let lastScrollLeft = 0;
  let activeCtxMenu = null;
  let cleanupCtxListeners = null;

  const catalogStyles = Array.isArray(catalog?.styles) ? catalog.styles : [];
  const catalogLayouts = Array.isArray(catalog?.layouts) ? catalog.layouts : [];

  const findResourceObj = (list, rawId) => {
    const key = String(rawId || "").trim().toUpperCase();
    if (!key || !Array.isArray(list)) return null;
    return list.find((it) => {
      const rid = String(resourceId(it) || it?.id || "").trim().toUpperCase();
      const cc = String(it?.communityCode || "").trim().toUpperCase();
      return rid === key || (cc && cc === key);
    }) || null;
  };

  const openStylePicker = ({ title = "画风", currentId = "", empty = "沿用画布默认", onPick }) => {
    openResourceDialog({
      title,
      items: catalogStyles,
      selected: String(currentId || "").trim(),
      kind: "style",
      createKind: "style",
      allowRandom: true,
      empty,
      onSelect: (pickedId) => {
        onPick?.(String(pickedId || "").trim());
      },
    });
  };

  const openLayoutPicker = ({ title = "图型", currentId = "", empty = "沿用画布默认", onPick }) => {
    openResourceDialog({
      title,
      items: catalogLayouts,
      selected: String(currentId || "").trim().toUpperCase(),
      kind: "layout",
      createKind: "layout",
      allowRandom: true,
      empty,
      onSelect: (pickedId) => {
        onPick?.(String(pickedId || "").trim().toUpperCase());
      },
    });
  };

  const buildMiniResourceThumbBtn = ({ kind, rowValue, fallbackValue, onPick }) => {
    const isStyle = kind === "style";
    const list = isStyle ? catalogStyles : catalogLayouts;
    const isCustom = Boolean(String(rowValue || "").trim());
    const effId = String(rowValue || fallbackValue || "").trim();
    const obj = findResourceObj(list, effId);
    const thumb = obj?.image ? resourceThumbUrl(obj) : "";
    const label = obj ? `${resourceDisplayCode(obj)} ${resourceName(obj)}` : (effId || (isStyle ? "未设画风" : "未设图型"));
    const btn = el("button", {
      type: "button",
      class: `pc-sh-res-chip${isCustom ? " is-custom" : " is-inherit"}${thumb ? "" : " is-empty"}`,
      title: `${isStyle ? "画风" : "图型"}：${label}（${isCustom ? "本行单独覆盖" : "沿用画布默认"} · 点击切换）`,
      onClick: (e) => {
        e.stopPropagation();
        onPick();
      },
    },
      thumb
        ? el("img", { src: thumb, alt: label, loading: "lazy", decoding: "async" })
        : el("span", { class: "pc-sh-res-chip-ph" }, isStyle ? "画风" : "图型"),
      isCustom ? el("span", { class: "pc-sh-res-chip-dot", title: "本行已单独覆盖" }) : null
    );
    return btn;
  };

  const buildInspectorResourceCard = ({ kind, value, fallback, onPick, onClear }) => {
    const isStyle = kind === "style";
    const list = isStyle ? catalogStyles : catalogLayouts;
    const isCustom = Boolean(String(value || "").trim());
    const effId = String(value || fallback || "").trim();
    const obj = findResourceObj(list, effId);
    const thumb = obj?.image ? resourceThumbUrl(obj) : "";
    const name = obj ? resourceName(obj) : (effId || (isStyle ? "未指定画风" : "未指定图型"));
    const code = obj ? resourceDisplayCode(obj) : effId;
    const mainBtn = el("button", {
      type: "button",
      class: `pc-sh-res-card${isCustom ? " is-custom" : ""}`,
      title: `点击打开通用${isStyle ? "画风" : "图型"}选择弹窗`,
      onClick: onPick,
    },
      thumb
        ? el("img", { class: "pc-sh-res-card-img", src: thumb, alt: name })
        : el("span", { class: "pc-sh-res-card-img is-empty" }, isStyle ? "🎨" : "🧩"),
      el("span", { class: "pc-sh-res-card-meta" },
        el("span", { class: "pc-sh-res-card-row" },
          el("span", { class: `pc-sh-res-mode${isCustom ? " is-custom" : ""}` }, isCustom ? "本行覆盖" : "沿用全局"),
          code ? el("span", { class: "mono muted", style: { fontSize: "10.5px" } }, code) : null
        ),
        el("strong", { class: "pc-sh-res-card-name" }, name)
      ),
      el("span", { class: "pc-sh-res-card-caret" }, "▾")
    );
    if (!isCustom) return mainBtn;
    return el("div", { class: "pc-sh-res-card-wrap" },
      mainBtn,
      el("button", {
        type: "button",
        class: "pc-sh-res-clear",
        title: `清除本行${isStyle ? "画风" : "图型"}覆盖，恢复沿用画布默认`,
        onClick: (e) => { e.stopPropagation(); onClear(); },
      }, "×")
    );
  };

  const autoGrowTextarea = (ta, minH = 180, maxH = 440) => {
    if (!ta) return;
    ta.style.height = "auto";
    const h = Math.max(minH, Math.min(maxH, (ta.scrollHeight || minH) + 4));
    ta.style.height = `${h}px`;
  };

  const defStyle = String(typeof node.fields?.style1?.[0] === "object" ? (node.fields.style1[0]?.style1 || "") : (node.fields?.style1?.[0] || ""));
  const defLayout = String(node.fields?.layout?.[0] || "").toUpperCase();
  const defRatio = String(node.fields?.ratio?.[0] || "3:4");

  const root = el("div", { class: "pc-sheet-shell" });
  const topbar = el("header", { class: "pc-sheet-topbar" });
  const hudHost = el("div", { class: "pc-sheet-hud-host" });
  const tplHost = el("div", { class: "pc-sheet-tpl-host" });
  const filterBar = el("div", { class: "pc-sheet-filterbar" });
  const bulkBar = el("div", { class: "pc-sheet-bulkbar" });
  const mainArea = el("div", { class: "pc-sheet-main" });
  const leftStage = el("div", { class: "pc-sheet-stage" });
  const inspector = el("aside", { class: "pc-sheet-inspector" });
  mainArea.append(leftStage, inspector);
  root.append(topbar, hudHost, tplHost, filterBar, bulkBar, mainArea);

  const closeContextMenu = () => {
    if (cleanupCtxListeners) {
      cleanupCtxListeners();
      cleanupCtxListeners = null;
    }
    if (activeCtxMenu) {
      activeCtxMenu.remove();
      activeCtxMenu = null;
    }
  };

  const openContextMenu = (clientX, clientY, entries) => {
    closeContextMenu();
    const menu = el("div", { class: "pc-sheet-ctxmenu", role: "menu" });
    for (const item of entries) {
      if (!item) continue;
      if (item.divider) {
        menu.appendChild(el("div", { class: "pc-sheet-ctxsep", role: "separator" }));
        continue;
      }
      const btn = el("button", {
        type: "button",
        role: "menuitem",
        class: "pc-sheet-ctxitem" + (item.danger ? " is-danger" : "") + (item.checked ? " is-checked" : ""),
        disabled: Boolean(item.disabled),
        onClick: (e) => {
          e.stopPropagation();
          closeContextMenu();
          item.onClick?.();
        },
      },
        el("span", { class: "pc-sheet-ctx-ico" }, item.icon || ""),
        el("span", { class: "pc-sheet-ctx-lbl" }, item.label || ""),
        item.hint ? el("span", { class: "pc-sheet-ctx-hint" }, item.hint) : null
      );
      menu.appendChild(btn);
    }
    root.appendChild(menu);
    activeCtxMenu = menu;
    const rootRect = root.getBoundingClientRect();
    const menuRect = menu.getBoundingClientRect();
    let x = clientX - rootRect.left;
    let y = clientY - rootRect.top;
    if (x + menuRect.width > rootRect.width - 8) x = Math.max(8, rootRect.width - menuRect.width - 8);
    if (y + menuRect.height > rootRect.height - 8) y = Math.max(8, rootRect.height - menuRect.height - 8);
    menu.style.left = `${Math.max(8, Math.round(x))}px`;
    menu.style.top = `${Math.max(8, Math.round(y))}px`;

    const onDown = (ev) => {
      if (!menu.contains(ev.target)) closeContextMenu();
    };
    const onEsc = (ev) => {
      if (ev.key === "Escape") closeContextMenu();
    };
    const onBlur = () => closeContextMenu();
    window.addEventListener("pointerdown", onDown, true);
    window.addEventListener("keydown", onEsc, true);
    window.addEventListener("resize", onBlur);
    cleanupCtxListeners = () => {
      window.removeEventListener("pointerdown", onDown, true);
      window.removeEventListener("keydown", onEsc, true);
      window.removeEventListener("resize", onBlur);
    };
  };

  const getVisibleColumns = () => {
    const hidden = new Set(view.hiddenCols || []);
    const cols = [
      { key: "chk", label: "", width: 36, sticky: true, stickyLeft: 0, resizable: false, hideable: false, sortable: false },
      { key: "idx", label: "#", width: 48, sticky: true, stickyLeft: 36, resizable: false, hideable: false, sortable: false },
    ];
    if (!hidden.has("group")) {
      cols.push({ key: "group", label: "分组", width: getSheetColWidth("group", view), resizable: true, hideable: true, sortable: true, fillable: true });
    }
    if (!hidden.has("fileName")) {
      cols.push({ key: "fileName", label: "文件名", width: getSheetColWidth("fileName", view), resizable: true, hideable: true, sortable: true, fillable: true });
    }
    for (const vc of sheet.varColumns || []) {
      const ck = `var:${vc}`;
      if (!hidden.has(ck)) {
        cols.push({ key: ck, varName: vc, label: `{{${vc}}}`, width: getSheetColWidth(ck, view), resizable: true, hideable: true, sortable: true, fillable: true });
      }
    }
    cols.push({
      key: "prompt",
      label: sheet.template ? "变量预览 / 提示词" : "主题 / 提示词",
      width: getSheetColWidth("prompt", view),
      flex: true,
      resizable: true,
      hideable: false,
      sortable: true,
      fillable: false,
    });
    if (!hidden.has("text")) {
      cols.push({ key: "text", label: "画面文案", width: getSheetColWidth("text", view), resizable: true, hideable: true, sortable: true, fillable: true });
    }
    if (!hidden.has("override")) {
      cols.push({
        key: "override",
        label: "画风 / 图型 / 比例",
        width: getSheetColWidth("override", view),
        resizable: true,
        hideable: true,
        sortable: true,
        fillable: false,
      });
    }
    cols.push({ key: "status", label: "状态 / 成图", width: getSheetColWidth("status", view), resizable: true, hideable: false, sortable: true, fillable: false });
    return cols;
  };

  const getCellTextValue = (row, col) => {
    if (!row || !col) return "";
    if (col.key === "group") return row.group || "";
    if (col.key === "fileName") return row.fileName || "";
    if (col.key === "prompt") return sheet.template ? resolveRowPrompt(row, sheet) : (row.prompt || "");
    if (col.key === "text") return row.text || "";
    if (col.key === "override") return [row.layout, row.style1, row.ratio].filter(Boolean).join(" · ");
    if (col.key === "status") return row.activeImagePath || row.status || "";
    if (col.varName) return String(row.vars?.[col.varName] || "");
    return "";
  };

  const setCellTextValue = (row, col, val) => {
    if (!row || !col) return false;
    const str = String(val ?? "");
    if (col.key === "group") { row.group = str.trim(); return true; }
    if (col.key === "fileName") { row.fileName = str.trim(); return true; }
    if (col.key === "prompt") { row.prompt = str; return true; }
    if (col.key === "text") { row.text = str; return true; }
    if (col.varName) { row.vars = row.vars || {}; row.vars[col.varName] = str; return true; }
    return false;
  };

  const getFilteredRows = () => {
    const q = searchQuery.trim().toLowerCase();
    return sheet.rows.filter((r) => {
      if (groupFilter && r.group !== groupFilter) return false;
      if (statusFilter === "enabled" && r.enabled === false) return false;
      if (statusFilter === "pending" && (r.status === "done" || r.status === "failed")) return false;
      if (statusFilter === "done" && r.status !== "done") return false;
      if (statusFilter === "failed" && r.status !== "failed") return false;
      if (statusFilter === "starred" && !r.starred) return false;
      if (statusFilter === "redraw" && !r.needsRedraw) return false;
      if (q) {
        const hay = `${r.group} ${r.fileName || ""} ${r.prompt} ${r.text} ${r.layout} ${r.style1} ${r.refHint} ${Object.values(r.vars || {}).join(" ")}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });
  };

  const notifyEdit = () => {
    onChanged?.(node);
  };

  const syncRenamedImageInSheet = (res) => {
    if (!res?.oldPath || !res?.newPath) return;
    const oldLow = String(res.oldPath).toLowerCase();
    for (const r of sheet.rows) {
      if (String(r.activeImagePath || "").toLowerCase() === oldLow) {
        r.activeImagePath = res.newPath;
        if (res.newThumbPath) r.activeThumbPath = res.newThumbPath;
        else if (String(r.activeThumbPath || "").toLowerCase() === oldLow) r.activeThumbPath = res.newPath;
        if (res.baseName) r.fileName = res.baseName;
      }
      if (Array.isArray(r.history)) {
        for (const h of r.history) {
          if (String(h.path || "").toLowerCase() === oldLow) {
            h.path = res.newPath;
            if (res.newThumbPath) h.thumb = res.newThumbPath;
            else if (String(h.thumb || "").toLowerCase() === oldLow) h.thumb = res.newPath;
          }
        }
      }
    }
    notifyEdit();
    onImageRenamed?.(res);
    renderStage();
    renderInspector();
  };

  const createSparkleIconEl = () => {
    const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    svg.setAttribute("viewBox", "0 0 20 20");
    svg.setAttribute("width", "14");
    svg.setAttribute("height", "14");
    svg.setAttribute("fill", "none");
    svg.setAttribute("aria-hidden", "true");
    const p1 = document.createElementNS("http://www.w3.org/2000/svg", "path");
    p1.setAttribute("d", "M10 2.2c.6 3.5 1.8 5.2 5.4 5.8-3.6.6-4.8 2.3-5.4 5.8-.6-3.5-1.8-5.2-5.4-5.8 3.6-.6 4.8-2.3 5.4-5.8Z");
    p1.setAttribute("stroke", "currentColor");
    p1.setAttribute("stroke-width", "1.6");
    p1.setAttribute("stroke-linejoin", "round");
    const p2 = document.createElementNS("http://www.w3.org/2000/svg", "path");
    p2.setAttribute("d", "M15.4 13.1c.3 1.4.8 2 2.2 2.3-1.4.3-1.9.9-2.2 2.3-.3-1.4-.8-2-2.2-2.3 1.4-.3 1.9-.9 2.2-2.3Z");
    p2.setAttribute("fill", "currentColor");
    svg.append(p1, p2);
    return svg;
  };

  const openAIFileNameDialog = (targetSet = null) => {
    const rawIds = targetSet instanceof Set && targetSet.size > 0
      ? targetSet
      : (selectedIds.size > 0 ? new Set(selectedIds) : new Set(getFilteredRows().map((r) => r.id)));
    if (!rawIds.size) {
      toast("当前没有可命名的数据行", { type: "warn" });
      return;
    }
    const targetEntries = sheet.rows
      .map((r, i) => ({ row: r, idx: i + 1 }))
      .filter(({ row }) => rawIds.has(row.id));
    if (!targetEntries.length) return;

    const existingNamedCount = targetEntries.filter(({ row }) => Boolean(String(row.fileName || "").trim())).length;
    const ruleIn = el("textarea", {
      class: "textarea",
      rows: "3",
      placeholder: "说人话描述命名方式，留空则按提示词提炼简洁短名。\n例如：今天日期 + 提示词核心关键词、分组 + 英文短名 + 两位序号、提取产品型号 + 卖点…",
    });
    const onlyEmptyChk = el("input", { type: "checkbox", checked: existingNamedCount > 0 && existingNamedCount < targetEntries.length });
    const statusLine = el("div", { class: "muted", style: { fontSize: "12px", minHeight: "18px" } },
      existingNamedCount > 0
        ? `当前目标 ${targetEntries.length} 行（其中 ${existingNamedCount} 行已有文件名），生成后可在表格中随时微调。`
        : `将为 ${targetEntries.length} 行自动生成统一风格的文件名，生成后可在表格单元格内随时微调。`
    );

    const presets = [
      ["📝 提示词提炼短名", "根据每行提示词提炼简洁清晰的中文短名（6~14字），同类风格一致"],
      ["📅 日期 + 提示词", "以今天日期(YYYYMMDD)开头，下划线连接每行提示词核心关键词和两位序号"],
      ["🏷️ 分组 + 主体", "按 分组_提示词核心主体_两位序号 的格式命名（无分组时省略分组）"],
      ["🔤 英文短名 + 序号", "将每行提示词提炼为简洁小写英文短名（用下划线连接）并附两位序号"],
    ];

    let dlg = null;
    let busy = false;
    const runBtn = el("button", { type: "button", class: "btn btn-sm btn-primary" }, "✨ 开始 AI 取名");
    const cancelBtn = el("button", { type: "button", class: "btn btn-sm", onClick: () => { if (!busy) dlg?._closeSelf?.(); } }, "取消");
    const clearBtn = existingNamedCount > 0
      ? el("button", {
          type: "button",
          class: "btn btn-sm",
          style: { marginRight: "auto" },
          onClick: () => {
            if (busy) return;
            for (const { row } of targetEntries) row.fileName = "";
            notifyEdit();
            dlg?._closeSelf?.();
            renderAll();
            inkFeedback("已清空文件名，恢复默认命名", { icon: "check", tone: "muted" });
          },
        }, "🧹 清空已有文件名")
      : null;

    runBtn.addEventListener("click", async () => {
      if (busy) return;
      busy = true;
      runBtn.disabled = true;
      cancelBtn.disabled = true;
      if (clearBtn) clearBtn.disabled = true;
      runBtn.textContent = "⏳ AI 正在取名…";
      statusLine.textContent = `正在为 ${targetEntries.length} 行生成文件名，请稍候…`;
      try {
        const now = new Date();
        const today = `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, "0")}-${String(now.getDate()).padStart(2, "0")}`;
        const payload = {
          rule: ruleIn.value.trim(),
          modelRef: modelRef || "",
          today,
          onlyEmpty: Boolean(onlyEmptyChk.checked),
          keepUnique: true,
          rows: targetEntries.map(({ row, idx }) => ({
            id: row.id,
            index: idx,
            group: row.group || "",
            prompt: sheet.template ? resolveRowPrompt(row, sheet) : (row.prompt || ""),
            text: sheet.textTemplate ? renderTemplateText(sheet.textTemplate, row.vars || {}) : (row.text || ""),
            vars: row.vars || {},
            currentFileName: row.fileName || "",
          })),
        };
        const res = await api("POST", "/api/canvas/sheet/ai-filenames", payload);
        const list = Array.isArray(res?.items) ? res.items : [];
        const byId = new Map(list.map((it) => [String(it.id || ""), String(it.fileName || "").trim()]));
        let applied = 0;
        for (const { row } of targetEntries) {
          const nextName = byId.get(row.id);
          if (nextName) {
            row.fileName = nextName;
            applied++;
          }
        }
        if (applied === 0 && res?.skipped > 0) {
          toast("目标行均已有文件名，如需覆盖请取消勾选「仅填充空白文件名」", { type: "warn" });
        } else {
          notifyEdit();
          dlg?._closeSelf?.();
          renderAll();
          inkFeedback(`已为 ${applied} 行生成文件名，可直接点击单元格微调`, { icon: "check" });
          return;
        }
      } catch (err) {
        statusLine.textContent = err?.message || "AI 取文件名失败，请重试";
        toast(err?.message || "AI 取文件名失败，请重试", { type: "error" });
      } finally {
        busy = false;
        runBtn.disabled = false;
        cancelBtn.disabled = false;
        if (clearBtn) clearBtn.disabled = false;
        runBtn.textContent = "✨ 开始 AI 取名";
      }
    });

    const body = el("div", { class: "col", style: { gap: "10px", minWidth: "min(480px, 88vw)" } },
      el("label", { class: "col", style: { gap: "5px" } },
        el("span", { class: "muted", style: { fontSize: "12px" } }, "告诉 AI 你想怎么取文件名（提示词、日期、分组、英文、序号等任意组合均可）"),
        ruleIn
      ),
      el("div", { class: "pc-sh-ai-fn-chips" },
        ...presets.map(([lbl, text]) => el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => { ruleIn.value = text; ruleIn.focus(); },
        }, lbl))
      ),
      el("label", { class: "row", style: { gap: "6px", alignItems: "center", fontSize: "12px", cursor: "pointer" } },
        onlyEmptyChk,
        "仅填充空白文件名（保留我已微调过的）"
      ),
      statusLine
    );

    dlg = showStackedModal(`✨ AI 智能取文件名（目标 ${targetEntries.length} 行）`, body, [
      clearBtn,
      cancelBtn,
      runBtn,
    ].filter(Boolean));
    setTimeout(() => ruleIn.focus(), 40);
  };

  const openBulkFileNameDialog = (targetSet = selectedIds) => {
    const ids = targetSet instanceof Set ? targetSet : new Set(targetSet || []);
    if (!ids.size) return;
    const targetRows = sheet.rows.map((r, i) => ({ row: r, idx: i + 1 })).filter(({ row }) => ids.has(row.id));
    const varHint = sheet.varColumns.length ? ` / ${sheet.varColumns.map((v) => `{{${v}}}`).join(" / ")}` : "";
    const tplIn = el("input", {
      class: "input mono",
      value: "{group}_{index}",
      placeholder: `例如：SKU_{index} 或 {group}_{index}${varHint}（留空则清空自定义文件名）`,
    });
    const prevHost = el("div", { class: "col", style: { gap: "4px", padding: "8px 10px", borderRadius: "8px", background: "var(--paper-soft, #f7f3eb)", border: "1px solid var(--line)" } });
    const renderPrev = () => {
      clear(prevHost);
      const tpl = tplIn.value.trim();
      prevHost.appendChild(el("span", { class: "muted", style: { fontSize: "11.5px" } }, "前 3 行命名预览："));
      targetRows.slice(0, 3).forEach(({ row, idx }) => {
        if (!tpl) {
          prevHost.appendChild(el("div", { class: "mono muted", style: { fontSize: "12px" } }, `#${idx} → （清空，恢复自动命名）`));
          return;
        }
        const idxPad = String(idx).padStart(3, "0");
        const rendered = renderTemplateText(tpl, row.vars || {})
          .replace(/\{index\}/gi, idxPad)
          .replace(/\{group\}/gi, String(row.group || "").trim())
          .replace(/\{title\}/gi, sanitizeClientFileName(String(row.prompt || row.text || "").slice(0, 16)));
        const clean = sanitizeClientFileName(rendered) || "(无效命名)";
        prevHost.appendChild(el("div", { class: "mono", style: { fontSize: "12px" } }, `#${idx} → ${clean}.png`));
      });
    };
    tplIn.addEventListener("input", renderPrev);
    renderPrev();

    let dlg = null;
    dlg = showStackedModal(`📝 批量按模板命名（目标 ${ids.size} 行）`, el("div", { class: "col", style: { gap: "10px", minWidth: "min(440px, 86vw)" } },
      el("label", { class: "col", style: { gap: "4px" } },
        el("span", { class: "muted", style: { fontSize: "12px" } }, `命名模板（支持 {index} / {group} / {title}${varHint}）`),
        tplIn
      ),
      el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
        ...["{index}_{group}", "主图_{index}", "{group}_{title}", ""].map((preset) => el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => { tplIn.value = preset; renderPrev(); },
        }, preset || "清空自定义名"))
      ),
      prevHost
    ), [
      el("button", { type: "button", class: "btn btn-sm", onClick: () => dlg?._closeSelf?.() }, "取消"),
      el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        onClick: () => {
          applyBulkRowPatch(sheet.rows, ids, { fileNameTemplate: tplIn.value });
          notifyEdit();
          dlg?._closeSelf?.();
          renderAll();
          pulseAnchor();
        },
      }, "应用到所选行"),
    ]);
  };

  const openBulkValueDialog = (field, label, targetSet = selectedIds) => {
    const ids = targetSet instanceof Set ? targetSet : new Set(targetSet || []);
    if (!ids.size) return;
    const firstRow = sheet.rows.find((r) => ids.has(r.id));
    if (field === "style1") {
      openStylePicker({
        title: `画风（应用至 ${ids.size} 行）`,
        currentId: ids.size === 1 ? (firstRow?.style1 || defStyle) : "",
        empty: "恢复沿用画布默认",
        onPick: (pickedId) => {
          applyBulkRowPatch(sheet.rows, ids, { style1: pickedId });
          notifyEdit();
          renderAll();
          pulseAnchor();
        },
      });
      return;
    }
    if (field === "layout") {
      openLayoutPicker({
        title: `图型（应用至 ${ids.size} 行）`,
        currentId: ids.size === 1 ? (firstRow?.layout || defLayout) : "",
        empty: "恢复沿用画布默认",
        onPick: (pickedId) => {
          applyBulkRowPatch(sheet.rows, ids, { layout: pickedId });
          notifyEdit();
          renderAll();
          pulseAnchor();
        },
      });
      return;
    }
    let ctrl;
    let getVal;
    if (field === "ratio") {
      let pickedRatio = "";
      const customIn = el("input", {
        class: "input",
        style: { fontSize: "12px", fontFamily: "var(--font-mono)" },
        placeholder: `自定义比例（如 3:2、4:5、21:9；留空沿用默认 ${defRatio}）`,
        value: "",
      });
      const chipsWrap = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" }, role: "group", "aria-label": "选择画面比例" });
      const syncChips = () => {
        chipsWrap.querySelectorAll("button[data-ratio-opt]").forEach((b) => {
          const active = b.dataset.ratioOpt === pickedRatio;
          b.className = "btn btn-sm" + (active ? " btn-primary" : "");
          b.setAttribute("aria-pressed", String(active));
        });
      };
      const addChip = (val, text) => {
        chipsWrap.appendChild(el("button", {
          type: "button",
          class: "btn btn-sm" + (pickedRatio === val ? " btn-primary" : ""),
          dataset: { ratioOpt: val },
          "aria-pressed": String(pickedRatio === val),
          onClick: () => {
            pickedRatio = val;
            customIn.value = val;
            syncChips();
          },
        }, text));
      };
      addChip("", `沿用默认 (${defRatio})`);
      for (const r of SHEET_RATIOS) {
        const lbl = SHEET_RATIO_LABELS[r];
        addChip(r, lbl ? `${lbl} ${r}` : r);
      }
      customIn.addEventListener("input", () => {
        pickedRatio = customIn.value.trim();
        syncChips();
      });
      ctrl = el("div", { class: "col", style: { gap: "8px" } }, chipsWrap, customIn);
      getVal = () => customIn.value.trim();
    } else {
      ctrl = el("input", { class: "input", placeholder: `输入统一的${label}（留空则清空）` });
      getVal = () => ctrl.value;
    }
    let dlg = null;
    dlg = showStackedModal(`批量设置${label}（目标 ${ids.size} 行）`, el("div", { class: "col", style: { gap: "10px", minWidth: "340px" } },
      el("div", { class: "col", style: { gap: "6px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, label), ctrl)
    ), [
      el("button", { type: "button", class: "btn btn-sm", onClick: () => dlg?._closeSelf?.() }, "取消"),
      el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        onClick: () => {
          applyBulkRowPatch(sheet.rows, ids, { [field]: getVal() });
          notifyEdit();
          dlg?._closeSelf?.();
          renderAll();
          pulseAnchor();
        },
      }, "应用"),
    ]);
  };

  const openRowHeightDialog = (targetRows, scopeLabel) => {
    const sampleH = targetRows.length ? computeRowHeight(targetRows[0], sheet, view) : view.defaultRowHeight;
    const pxIn = el("input", { class: "input", type: "number", min: String(SHEET_ROW_MIN_HEIGHT), max: String(SHEET_ROW_MAX_HEIGHT), value: String(sampleH) });
    const applyAllChk = el("input", { type: "checkbox", checked: false });
    let dlg = null;
    dlg = showStackedModal(`设置行高（${scopeLabel}）`, el("div", { class: "col", style: { gap: "10px", minWidth: "320px" } },
      el("label", { class: "col", style: { gap: "4px" } },
        el("span", { class: "muted", style: { fontSize: "12px" } }, `行高（像素，范围 ${SHEET_ROW_MIN_HEIGHT}–${SHEET_ROW_MAX_HEIGHT}px）`),
        pxIn
      ),
      el("label", { class: "row", style: { gap: "6px", alignItems: "center", fontSize: "12px", cursor: "pointer" } },
        applyAllChk,
        el("span", null, "同时设为全表默认行高并应用到所有行")
      )
    ), [
      el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => {
          for (const r of targetRows) delete view.rowHeights[r.id];
          view.autoRowHeight = true;
          notifyEdit();
          dlg?._closeSelf?.();
          renderFilterBar();
          renderStage();
          pulseAnchor();
        },
      }, "恢复自适应"),
      el("button", { type: "button", class: "btn btn-sm", onClick: () => dlg?._closeSelf?.() }, "取消"),
      el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        onClick: () => {
          const val = Math.max(SHEET_ROW_MIN_HEIGHT, Math.min(SHEET_ROW_MAX_HEIGHT, Math.round(Number(pxIn.value) || sampleH)));
          if (applyAllChk.checked) {
            view.defaultRowHeight = Math.min(200, val);
            view.rowHeights = {};
            view.autoRowHeight = false;
          } else {
            for (const r of targetRows) view.rowHeights[r.id] = val;
          }
          notifyEdit();
          dlg?._closeSelf?.();
          renderFilterBar();
          renderStage();
          pulseAnchor();
        },
      }, "应用"),
    ]);
  };

  const openColWidthDialog = (col) => {
    const curW = getSheetColWidth(col.key, view);
    const pxIn = el("input", { class: "input", type: "number", min: String(SHEET_COL_MIN_WIDTH), max: String(SHEET_COL_MAX_WIDTH), value: String(curW) });
    let dlg = null;
    dlg = showStackedModal(`设置「${col.label}」列宽`, el("div", { class: "col", style: { gap: "10px", minWidth: "320px" } },
      el("label", { class: "col", style: { gap: "4px" } },
        el("span", { class: "muted", style: { fontSize: "12px" } }, `列宽（像素，范围 ${SHEET_COL_MIN_WIDTH}–${SHEET_COL_MAX_WIDTH}px）`),
        pxIn
      )
    ), [
      el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => {
          const fit = computeAutoFitColWidth(col.key, getFilteredRows(), sheet);
          view.colWidths[col.key] = fit;
          notifyEdit();
          dlg?._closeSelf?.();
          renderStage();
          pulseAnchor();
        },
      }, "自适应内容"),
      el("button", { type: "button", class: "btn btn-sm", onClick: () => dlg?._closeSelf?.() }, "取消"),
      el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        onClick: () => {
          const val = Math.max(SHEET_COL_MIN_WIDTH, Math.min(SHEET_COL_MAX_WIDTH, Math.round(Number(pxIn.value) || curW)));
          view.colWidths[col.key] = val;
          notifyEdit();
          dlg?._closeSelf?.();
          renderStage();
          pulseAnchor();
        },
      }, "应用"),
    ]);
  };

  const openFillColumnDialog = (col) => {
    const targets = selectedIds.size > 0 ? sheet.rows.filter((r) => selectedIds.has(r.id)) : getFilteredRows();
    const valIn = el("textarea", { class: "textarea", rows: "3", placeholder: `输入要填充到「${col.label}」列的内容（留空则清空）…` });
    let dlg = null;
    dlg = showStackedModal(`整列填充「${col.label}」（${targets.length} 行）`, el("div", { class: "col", style: { gap: "8px", minWidth: "360px" } },
      el("span", { class: "muted", style: { fontSize: "12px" } }, selectedIds.size > 0 ? `将填充当前选中的 ${targets.length} 行：` : `将填充当前筛选显示的 ${targets.length} 行：`),
      valIn
    ), [
      el("button", { type: "button", class: "btn btn-sm", onClick: () => dlg?._closeSelf?.() }, "取消"),
      el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        onClick: () => {
          for (const r of targets) setCellTextValue(r, col, valIn.value);
          notifyEdit();
          dlg?._closeSelf?.();
          renderAll();
          pulseAnchor();
        },
      }, "执行填充"),
    ]);
  };

  const pasteIntoCell = async (row, col) => {
    if (!row || !col || (!col.varName && !["group", "prompt", "text"].includes(col.key))) {
      return toast("当前列不支持直接粘贴文本", { type: "warn" });
    }
    try {
      const clip = await navigator.clipboard?.readText?.();
      if (typeof clip === "string") {
        setCellTextValue(row, col, clip);
        notifyEdit();
        renderStage();
        renderInspector();
        pulseAnchor();
        return;
      }
    } catch (_) {
      // Fallback to manual paste modal when WebView restricts clipboard read
    }
    const ta = el("textarea", { class: "textarea", rows: "4", placeholder: "按 Ctrl+V 粘贴内容…" });
    let dlg = null;
    dlg = showStackedModal(`粘贴到「${col.label}」`, el("div", { class: "col", style: { gap: "8px", minWidth: "360px" } }, ta), [
      el("button", { type: "button", class: "btn btn-sm", onClick: () => dlg?._closeSelf?.() }, "取消"),
      el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        onClick: () => {
          setCellTextValue(row, col, ta.value);
          notifyEdit();
          dlg?._closeSelf?.();
          renderStage();
          renderInspector();
          pulseAnchor();
        },
      }, "确定"),
    ]);
    setTimeout(() => ta.focus(), 30);
  };

  const autoFitAllColumnsAndRows = () => {
    const filtered = getFilteredRows();
    const cols = getVisibleColumns();
    for (const c of cols) {
      if (c.resizable) view.colWidths[c.key] = computeAutoFitColWidth(c.key, filtered, sheet);
    }
    view.rowHeights = {};
    view.wrapText = true;
    view.autoRowHeight = true;
    notifyEdit();
    renderFilterBar();
    renderStage();
    pulseAnchor();
  };

  const resetTableLayout = () => {
    view.colWidths = {};
    view.rowHeights = {};
    view.hiddenCols = [];
    view.wrapText = true;
    view.autoRowHeight = true;
    view.defaultRowHeight = SHEET_DEFAULT_ROW_HEIGHT;
    notifyEdit();
    renderFilterBar();
    renderStage();
    pulseAnchor();
  };

  const openFindReplaceDialog = () => {
    if (!selectedIds.size) return;
    const findIn = el("input", { class: "input", placeholder: "查找关键词…" });
    const repIn = el("input", { class: "input", placeholder: "替换为（留空即删除）…" });
    const fieldSel = el("select", { class: "select select-sm" },
      el("option", { value: "prompt" }, "主题 / 提示词"),
      el("option", { value: "text" }, "画面文案")
    );
    let dlg = null;
    dlg = showStackedModal(`批量查找替换（已选 ${selectedIds.size} 行）`, el("div", { class: "col", style: { gap: "10px", minWidth: "360px" } },
      el("label", { class: "col", style: { gap: "3px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "目标字段"), fieldSel),
      el("label", { class: "col", style: { gap: "3px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "查找"), findIn),
      el("label", { class: "col", style: { gap: "3px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "替换为"), repIn)
    ), [
      el("button", { type: "button", class: "btn btn-sm", onClick: () => dlg?._closeSelf?.() }, "取消"),
      el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        onClick: () => {
          const f = findIn.value;
          if (!f) return toast("请输入要查找的内容", { type: "warn" });
          const n = applyBulkRowPatch(sheet.rows, selectedIds, {
            findReplace: { find: f, replace: repIn.value, field: fieldSel.value },
          });
          notifyEdit();
          dlg?._closeSelf?.();
          renderAll();
          inkFeedback(`已替换 ${n} 行`);
        },
      }, "执行替换"),
    ]);
  };

  const openExportDialog = () => {
    const stats = sheetSummaryStats(node);
    if (!stats.done) return toast("当前还没有已生成的图片可供导出", { type: "warn" });
    let groupSubdirs = true;
    let onlyStarred = false;
    let nameTemplate = "{index}_{group}_{title}";
    let exporting = false;
    let dlg = null;

    const grpChk = el("input", { type: "checkbox", checked: true });
    grpChk.addEventListener("change", () => { groupSubdirs = grpChk.checked; });
    const starChk = el("input", { type: "checkbox", checked: false, disabled: stats.starred === 0 });
    const tplIn = el("input", { class: "input mono", value: nameTemplate });
    const previewBox = el("div", { class: "col", style: { gap: "3px", padding: "8px 10px", borderRadius: "8px", background: "var(--paper-soft, #f7f3eb)", border: "1px solid var(--line)" } });
    const updateExportPreview = () => {
      clear(previewBox);
      const cand = sheet.rows
        .map((r, i) => ({ row: r, idx: i + 1 }))
        .filter(({ row }) => row.activeImagePath && (!onlyStarred || row.starred))
        .slice(0, 3);
      previewBox.appendChild(el("span", { class: "muted", style: { fontSize: "11.5px" } }, `导出文件名预览（前 ${cand.length} 张）：`));
      if (!cand.length) {
        previewBox.appendChild(el("span", { class: "muted", style: { fontSize: "12px" } }, "当前筛选范围内暂无已生成图片"));
        return;
      }
      cand.forEach(({ row, idx }) => {
        const sub = groupSubdirs && row.group ? `${sanitizeClientFileName(row.group)}/` : "";
        const fn = buildExportFilenamePreview(row, idx, sheet, nameTemplate);
        previewBox.appendChild(el("div", { class: "mono", style: { fontSize: "12px" } }, `#${idx} → ${sub}${fn}`));
      });
    };
    grpChk.addEventListener("change", updateExportPreview);
    starChk.addEventListener("change", () => { onlyStarred = starChk.checked; updateExportPreview(); });
    tplIn.addEventListener("input", () => { nameTemplate = tplIn.value; updateExportPreview(); });
    updateExportPreview();
    const resultHost = el("div", { class: "col", style: { gap: "6px" } });
    const expBtn = el("button", { type: "button", class: "btn btn-sm btn-primary" }, `📦 导出图片与 CSV 清单 (${stats.done} 张)`);

    expBtn.addEventListener("click", async () => {
      if (exporting) return;
      exporting = true;
      expBtn.disabled = true;
      expBtn.textContent = "⏳ 导出中…";
      try {
        const res = await api("POST", "/api/canvas/sheet/export", {
          title: node.title || "画布批量导出",
          groupSubdirs,
          onlyStarred,
          nameTemplate,
          rows: sheet.rows.map((r, i) => ({
            rowId: r.id,
            rowIndex: i + 1,
            group: r.group || "",
            fileName: resolveRowFileName(r, sheet, i + 1),
            title: (resolveRowPrompt(r, sheet) || r.text || `item_${i + 1}`).slice(0, 24),
            prompt: resolveRowPrompt(r, sheet),
            text: resolveRowText(r, sheet),
            status: r.status || "",
            starred: Boolean(r.starred),
            imagePath: r.activeImagePath || "",
          })),
        });
        clear(resultHost);
        resultHost.append(
          el("div", { class: "pc-dimp-var-hint" }, `✓ 已成功导出 ${res?.exported || 0} 张图片及 manifest.csv 到：${res?.dir || ""}`)
        );
        if (res?.dir) {
          resultHost.append(el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            onClick: () => void api("POST", "/api/open", { path: res.dir }).catch((e) => toast(e?.message || "打开目录失败", { type: "error" })),
          }, "📂 打开导出目录"));
        }
        toast(`✓ 已导出 ${res?.exported || 0} 张图片`);
      } catch (e) {
        toast(e?.message || "导出失败", { type: "error" });
      } finally {
        exporting = false;
        expBtn.disabled = false;
        expBtn.textContent = "重新导出";
      }
    });

    dlg = showStackedModal("📦 规则化批量导出与 CSV 回执", el("div", { class: "col", style: { gap: "10px", minWidth: "min(480px, 86vw)" } },
      el("label", { class: "row", style: { gap: "6px", alignItems: "center", fontSize: "12.5px", cursor: "pointer" } },
        grpChk,
        el("span", null, "按「分组」列自动创建子文件夹")
      ),
      el("label", { class: "row", style: { gap: "6px", alignItems: "center", fontSize: "12.5px", cursor: "pointer" } },
        starChk,
        el("span", null, `仅导出已标星通过的图片（当前 ${stats.starred} 张）`)
      ),
      el("label", { class: "col", style: { gap: "4px" } },
        el("span", { class: "muted", style: { fontSize: "12px" } }, "文件命名模板（支持 {filename} / {index} / {group} / {title}；已填「文件名」列时默认优先以干净文件名导出）"),
        tplIn
      ),
      previewBox,
      resultHost
    ), [
      el("button", { type: "button", class: "btn btn-sm", onClick: () => dlg?._closeSelf?.() }, "关闭"),
      expBtn,
    ]);
  };

  const downloadLocalCSV = () => {
    const cols = ["序号", "启用", "分组", "文件名", "主题提示词", "画面文案", "图型", "画风", "比例", ...sheet.varColumns, "状态", "成图路径"];
    const esc = (v) => `"${String(v ?? "").replace(/"/g, '""')}"`;
    const lines = [cols.map(esc).join(",")];
    sheet.rows.forEach((r, i) => {
      const cells = [
        i + 1,
        r.enabled !== false ? "1" : "0",
        r.group,
        r.fileName || "",
        r.prompt,
        r.text,
        r.layout,
        r.style1,
        r.ratio,
        ...sheet.varColumns.map((vc) => r.vars?.[vc] || ""),
        r.status,
        r.activeImagePath,
      ];
      lines.push(cells.map(esc).join(","));
    });
    const blob = new Blob(["\uFEFF" + lines.join("\n")], { type: "text/csv;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const a = el("a", { href: url, download: `${(node.title || "批量数据表").replace(/[<>:"/\\|?*]/g, "_")}.csv` });
    a.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
    inkFeedback("已导出 CSV", { tone: "seal" });
  };

  const triggerLaunch = () => {
    if (typeof onStartSheetJob !== "function") return toast("请先在画布中连接「🚀 批量出图」节点", { type: "warn" });
    const stats = sheetSummaryStats(node);
    const pendingTotal = sheet.rows.filter((r) => r.enabled !== false && r.status !== "done").length;
    const totalToRun = pendingTotal > 0 ? pendingTotal : stats.enabled;
    if (!totalToRun) return toast("没有已勾选的有效行，请先勾选至少 1 行", { type: "warn" });
    void openSheetLaunchModal({
      title: node.title || "批量数据表",
      totalCount: totalToRun,
      selectedCount: selectedIds.size,
      failedCount: stats.failed,
      defaultModelRef: defaultImageModel,
      defaultResolution,
      onLaunch: ({ runMode, trialCount, modelRef: mRef, resolution: resVal, concurrency }) => {
        let targetIds = null;
        if (runMode === "selected") targetIds = [...selectedIds];
        else if (runMode === "failed") targetIds = sheet.rows.filter((r) => r.status === "failed" || r.needsRedraw).map((r) => r.id);
        else if (runMode === "all" && pendingTotal > 0) targetIds = sheet.rows.filter((r) => r.enabled !== false && r.status !== "done").map((r) => r.id);
        onStartSheetJob({
          node,
          runMode,
          trialCount,
          rowIds: targetIds,
          modelRef: mRef,
          resolution: resVal,
          concurrency,
        });
      },
    });
  };

  const triggerImport = () => {
    openCanvasDirectTableImportModal({
      node,
      catalog,
      modelRef,
      onApplyDirect: ({ rows: imported, varColumns, importMode }) => {
        const newRows = imported.map((r) => createSheetRow(r));
        if (importMode === "overwrite") {
          sheet.rows = newRows;
          sheet.varColumns = [...varColumns];
        } else {
          // Drop single blank placeholder row when appending to a fresh sheet
          if (sheet.rows.length === 1 && !sheet.rows[0].prompt && !sheet.rows[0].text && !Object.keys(sheet.rows[0].vars || {}).length) {
            sheet.rows = newRows;
          } else {
            sheet.rows = [...sheet.rows, ...newRows];
          }
          for (const vc of varColumns) {
            if (!sheet.varColumns.includes(vc)) sheet.varColumns.push(vc);
          }
        }
        if (varColumns.length) showTemplateBar = true;
        activeRowId = sheet.rows[0]?.id || "";
        selectedIds.clear();
        notifyEdit();
        renderAll();
        inkFeedback(`已导入 ${newRows.length} 行`);
      },
      onApplyAI: onApplyAIImport
        ? (payload) => {
            onApplyAIImport(payload);
            promoteFieldsToSheet(node);
            activeRowId = sheet.rows[0]?.id || "";
            renderAll();
          }
        : null,
    });
  };

  const openLightboxForRow = (row) => {
    const doneRows = getFilteredRows().filter((r) => r.activeImagePath);
    if (!doneRows.length) return;
    const lbItems = doneRows.map((r) => ({
      path: r.activeImagePath,
      thumb: r.activeThumbPath || r.activeImagePath,
      title: `${r.fileName ? `${r.fileName} · ` : ""}${r.group ? `[${r.group}] ` : ""}${(resolveRowPrompt(r, sheet) || r.text || "成品图").slice(0, 32)}`,
    }));
    const idx = Math.max(0, doneRows.findIndex((r) => r.id === row.id));
    openMediaLightbox({
      items: lbItems,
      index: idx,
      title: `${node.title || "批量数据表"} · 成图预览`,
      onRenamed: (res) => syncRenamedImageInSheet(res),
    });
  };

  const renderTopbar = () => {
    clear(topbar);
    const stats = sheetSummaryStats(node);
    const seg = el("div", { class: "ak-lc-seg", role: "group", "aria-label": "数据表视图" },
      ...[["table", "▤ 批量数据表"], ["review", `▦ 审图墙 (${stats.done})`]].map(([k, lbl]) => el("button", {
        type: "button",
        class: "ak-lc-seg-btn" + (viewMode === k ? " is-active" : ""),
        onClick: () => { viewMode = k; closeContextMenu(); renderTopbar(); renderFilterBar(); renderStage(); renderInspector(); },
      }, lbl))
    );
    topbar.append(
      el("div", { class: "ak-lc-title-group" },
        el("span", { class: "ak-lc-eyebrow" }, "画布大批量工作台"),
        el("h2", { class: "ak-lc-title" }, node.title || "出图参数数据表"),
        el("span", { class: "ak-cs-save-badge" }, `共 ${stats.total} 行 · 勾选 ${stats.enabled} · 已出图 ${stats.done}${stats.failed ? ` · 失败 ${stats.failed}` : ""}`)
      ),
      seg,
      el("div", { class: "ak-lc-actions" },
        el("button", {
          type: "button",
          class: "btn btn-sm" + (showTemplateBar ? " is-active" : ""),
          title: "使用 {{变量}} 公共模板配合结构化变量列批量生成海报/卖点图",
          onClick: () => { showTemplateBar = !showTemplateBar; renderTopbar(); renderTemplateBar(); renderStage(); },
        }, "🧩 模板变量"),
        el("button", { type: "button", class: "btn btn-sm", onClick: triggerImport }, "📊 导入表格"),
        el("button", { type: "button", class: "btn btn-sm", onClick: openExportDialog }, "📦 规则导出"),
        el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: triggerLaunch }, "🚀 试跑 / 批量出图"),
        el("button", { type: "button", class: "btn btn-sm ak-lc-close", onClick: () => closeModal() }, "✕ 关闭")
      )
    );
  };

  const renderHud = () => {
    clear(hudHost);
    if (!curJob) return;
    const hud = buildSheetTelemetryHud(curJob, {
      onPause: onPauseJob ? () => onPauseJob(curJob.id) : null,
      onResume: onResumeJob ? (retryFailed) => onResumeJob(curJob.id, { retryFailed }) : null,
      onRetryFailed: onResumeJob ? () => onResumeJob(curJob.id, { retryFailed: true }) : null,
      onStop: onStopJob ? () => onStopJob(curJob.id) : null,
    });
    if (hud) hudHost.appendChild(hud);
  };

  const renderTemplateBar = () => {
    clear(tplHost);
    if (!showTemplateBar) return;
    const tplIn = el("input", {
      class: "input",
      value: sheet.template || "",
      placeholder: "公共提示词模板（留空则直接用各行提示词），例：{{城市}}手绘旅行海报，画面突出{{地标}}，温暖怀旧色调",
    });
    tplIn.addEventListener("input", () => {
      sheet.template = tplIn.value;
      for (const v of extractTemplateVars(sheet.template)) {
        if (!sheet.varColumns.includes(v)) sheet.varColumns.push(v);
      }
      notifyEdit();
      renderStage();
      renderInspector();
    });
    const textTplIn = el("input", {
      class: "input",
      value: sheet.textTemplate || "",
      placeholder: "选填：公共画面文案模板，例：{{主标题}} · {{副标题}}",
    });
    textTplIn.addEventListener("input", () => {
      sheet.textTemplate = textTplIn.value;
      for (const v of extractTemplateVars(sheet.textTemplate)) {
        if (!sheet.varColumns.includes(v)) sheet.varColumns.push(v);
      }
      notifyEdit();
      renderStage();
    });
    const addVarBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: () => {
        const nameIn = el("input", { class: "input", placeholder: "输入变量列名，如：城市 / 卖点 / 价格" });
        let dlg = null;
        dlg = showStackedModal("新增 {{变量}} 列", el("div", { class: "col", style: { gap: "8px", minWidth: "320px" } }, nameIn), [
          el("button", { type: "button", class: "btn btn-sm", onClick: () => dlg?._closeSelf?.() }, "取消"),
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            onClick: () => {
              const k = nameIn.value.trim();
              if (!k) return toast("请输入列名", { type: "warn" });
              if (!sheet.varColumns.includes(k)) sheet.varColumns.push(k);
              notifyEdit();
              dlg?._closeSelf?.();
              renderTemplateBar();
              renderStage();
              renderInspector();
            },
          }, "添加"),
        ]);
      },
    }, "＋ 新增变量列");

    const varChips = sheet.varColumns.map((vc) => el("button", {
      type: "button",
      class: "ak-cs-chip",
      title: `点击插入 {{${vc}}} 到提示词模板`,
      onClick: () => {
        sheet.template = (sheet.template || "") + `{{${vc}}}`;
        tplIn.value = sheet.template;
        notifyEdit();
        renderStage();
      },
    }, `{{${vc}}}`));

    tplHost.appendChild(el("div", { class: "pc-sheet-tpl-box" },
      el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
        el("strong", { style: { fontSize: "12px" } }, "🧩 模板变量模式"),
        el("span", { class: "muted", style: { fontSize: "11.5px" } }, "点击变量芯片插入模板，改一次模板即更新全部行："),
        ...varChips,
        addVarBtn
      ),
      el("div", { class: "pc-sheet-tpl-inputs" },
        el("label", { class: "col", style: { gap: "3px" } }, el("span", { class: "ak-cs-label" }, "公共提示词模板"), tplIn),
        el("label", { class: "col", style: { gap: "3px" } }, el("span", { class: "ak-cs-label" }, "公共画面文案模板（选填）"), textTplIn)
      )
    ));
  };

  const renderFilterBar = () => {
    clear(filterBar);
    const groups = [...new Set(sheet.rows.map((r) => r.group).filter(Boolean))];
    const searchIn = el("input", {
      class: "input input-sm pc-sheet-search",
      value: searchQuery,
      placeholder: "搜索提示词、文案、分组或变量…",
    });
    searchIn.addEventListener("input", () => {
      searchQuery = searchIn.value;
      renderStage();
    });

    const grpSel = el("select", { class: "select select-sm", "aria-label": "按分组筛选", style: { maxWidth: "150px" } },
      el("option", { value: "", selected: !groupFilter }, `全部分组 (${groups.length})`),
      ...groups.map((g) => el("option", { value: g, selected: groupFilter === g }, g))
    );
    grpSel.addEventListener("change", () => { groupFilter = grpSel.value; renderStage(); });

    const stats = sheetSummaryStats(node);
    const pills = [
      ["all", `全部 ${stats.total}`],
      ["enabled", `已勾选 ${stats.enabled}`],
      ["pending", `待出图 ${stats.pending}`],
      ["done", `已完成 ${stats.done}`],
      ["failed", `失败 ${stats.failed}`],
      ["starred", `★ 标星 ${stats.starred}`],
      ["redraw", `⚑ 待重绘 ${stats.needsRedraw}`],
    ].map(([k, lbl]) => el("button", {
      type: "button",
      class: "pc-sheet-pill" + (statusFilter === k ? " is-active" : "") + (k === "failed" && stats.failed > 0 ? " is-warn" : ""),
      onClick: () => { statusFilter = k; renderFilterBar(); renderStage(); },
    }, lbl));

    const densitySel = el("select", { class: "select select-sm pc-sheet-density", title: "基础行高密度（自适应开启时作为最小行高）", "aria-label": "行高密度" },
      el("option", { value: "44", selected: view.defaultRowHeight <= 48 }, "紧凑 44px"),
      el("option", { value: "56", selected: view.defaultRowHeight > 48 && view.defaultRowHeight <= 76 }, "适中 56px"),
      el("option", { value: "96", selected: view.defaultRowHeight > 76 }, "宽松 96px")
    );
    densitySel.addEventListener("change", () => {
      view.defaultRowHeight = Number(densitySel.value) || SHEET_DEFAULT_ROW_HEIGHT;
      notifyEdit();
      renderStage();
    });

    const viewCtrls = viewMode === "table"
      ? [
          el("button", {
            type: "button",
            class: "pc-sheet-pill" + (view.wrapText ? " is-active" : ""),
            title: "开启/关闭单元格自动换行",
            onClick: () => {
              view.wrapText = !view.wrapText;
              notifyEdit();
              renderFilterBar();
              renderStage();
            },
          }, "↩️ 自动换行"),
          el("button", {
            type: "button",
            class: "pc-sheet-pill" + (view.autoRowHeight ? " is-active" : ""),
            title: "根据文本行数自动撑开行高（拖动单行底边可手动固定行高）",
            onClick: () => {
              view.autoRowHeight = !view.autoRowHeight;
              if (view.autoRowHeight) view.rowHeights = {};
              notifyEdit();
              renderFilterBar();
              renderStage();
            },
          }, "↕️ 自适应行高"),
          densitySel,
          el("button", {
            type: "button",
            class: "btn btn-sm",
            title: "按内容自动调整所有列宽并恢复自适应行高（也支持双击列缝/行缝或右键单元格）",
            onClick: autoFitAllColumnsAndRows,
          }, "✨ 自适应行列"),
          view.hiddenCols.length > 0
            ? el("button", {
                type: "button",
                class: "btn btn-sm",
                onClick: () => {
                  view.hiddenCols = [];
                  notifyEdit();
                  renderFilterBar();
                  renderStage();
                  pulseAnchor();
                },
              }, `👁️ 显示隐藏列 (${view.hiddenCols.length})`)
            : null,
        ].filter(Boolean)
      : [];

    filterBar.append(
      searchIn,
      grpSel,
      el("div", { class: "pc-sheet-pills" }, ...pills),
      el("div", { class: "row", style: { gap: "6px", marginLeft: "auto", flexWrap: "wrap", alignItems: "center" } },
        ...viewCtrls,
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => {
            const nr = createSheetRow({ group: groupFilter || "" });
            sheet.rows.push(nr);
            activeRowId = nr.id;
            notifyEdit();
            renderAll();
          },
        }, "＋ 添加行"),
        el("button", { type: "button", class: "btn btn-sm", onClick: downloadLocalCSV, title: "将当前表格导出为 CSV 文件备份或用 Excel 编辑" }, "⬇ 存 CSV")
      )
    );
  };

  const renderBulkBar = () => {
    clear(bulkBar);
    bulkBar.hidden = selectedIds.size === 0;
    if (!selectedIds.size) return;
    bulkBar.append(...[
      el("strong", { style: { fontSize: "12px", color: "var(--accent, #bd5135)" } }, `已选 ${selectedIds.size} 行`),
      el("button", { type: "button", class: "btn btn-sm", onClick: () => openBulkValueDialog("style1", "画风") }, "批量换画风"),
      el("button", { type: "button", class: "btn btn-sm", onClick: () => openBulkValueDialog("layout", "图型") }, "批量设图型"),
      el("button", { type: "button", class: "btn btn-sm", onClick: () => openBulkValueDialog("ratio", "比例") }, "批量设比例"),
      el("button", { type: "button", class: "btn btn-sm", onClick: () => openBulkValueDialog("group", "分组") }, "批量设分组"),
      el("button", { type: "button", class: "btn btn-sm", onClick: () => openAIFileNameDialog(selectedIds) }, "✨ AI 取名"),
      el("button", { type: "button", class: "btn btn-sm", onClick: () => openBulkFileNameDialog(selectedIds) }, "📝 模板命名"),
      el("button", { type: "button", class: "btn btn-sm", onClick: openFindReplaceDialog }, "查找替换"),
      el("button", { type: "button", class: "btn btn-sm", onClick: () => { applyBulkRowPatch(sheet.rows, selectedIds, { enabled: true }); notifyEdit(); renderAll(); } }, "批量启用"),
      el("button", { type: "button", class: "btn btn-sm", onClick: () => { applyBulkRowPatch(sheet.rows, selectedIds, { enabled: false }); notifyEdit(); renderAll(); } }, "批量停用"),
      onStartSheetJob ? el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        onClick: () => {
          onStartSheetJob({
            node,
            runMode: "selected",
            rowIds: [...selectedIds],
            modelRef: defaultImageModel,
            resolution: defaultResolution,
            concurrency: Math.min(5, Math.max(1, selectedIds.size)),
          });
        },
      }, `▶ 仅跑选中 (${selectedIds.size})`) : null,
      el("button", {
        type: "button",
        class: "btn btn-sm btn-danger",
        onClick: () => {
          sheet.rows = sheet.rows.filter((r) => !selectedIds.has(r.id));
          if (!sheet.rows.length) sheet.rows.push(createSheetRow());
          selectedIds.clear();
          if (!sheet.rows.some((r) => r.id === activeRowId)) activeRowId = sheet.rows[0].id;
          notifyEdit();
          renderAll();
        },
      }, "删除选中"),
      el("button", { type: "button", class: "pc-link-btn", style: { marginLeft: "auto", fontSize: "11.5px" }, onClick: () => { selectedIds.clear(); renderBulkBar(); renderStage(); } }, "取消选择"),
    ].filter(Boolean));
  };

  const renderTableStage = (filtered) => {
    const cols = getVisibleColumns();
    const buildGridTemplate = () => cols.map((c) => `${c.width}px`).join(" ");
    const calcTotalWidth = () => cols.reduce((acc, c) => acc + c.width, 0);
    const getEffectiveWidthMap = () => {
      const m = {};
      for (const c of cols) m[c.key] = c.width;
      return m;
    };

    const fitColumnsToStage = (excludeKey = "") => {
      const stageW = Math.floor(scroller.clientWidth || leftStage.clientWidth || 0);
      if (stageW <= 0) return false;
      const slack = stageW - calcTotalWidth();
      if (slack <= 1) return false;
      const promptCol = cols.find((c) => c.key === "prompt" && c.key !== excludeKey);
      const textCol = cols.find((c) => c.key === "text" && c.key !== excludeKey);
      if (promptCol && textCol) {
        const addP = Math.round(slack * 0.72);
        promptCol.width += addP;
        textCol.width += (slack - addP);
      } else if (promptCol) {
        promptCol.width += slack;
      } else if (textCol) {
        textCol.width += slack;
      } else {
        const fallback = [...cols].reverse().find((c) => c.resizable && c.key !== excludeKey) || cols[cols.length - 1];
        if (fallback) fallback.width += slack;
      }
      return true;
    };

    const scroller = el("div", { class: "pc-sheet-vscroll" });
    fitColumnsToStage();

    let gridTemplate = buildGridTemplate();
    let totalWidth = calcTotalWidth();
    let layout = buildRowOffsets(filtered, sheet, view, getEffectiveWidthMap());

    const inner = el("div", { class: "pc-sheet-vinner", style: { width: `${totalWidth}px` } });

    const allSelected = filtered.length > 0 && filtered.every((r) => selectedIds.has(r.id));
    const headChk = el("input", { type: "checkbox", checked: allSelected, title: "全选/取消全选当前筛选行" });
    headChk.addEventListener("change", () => {
      if (headChk.checked) filtered.forEach((r) => selectedIds.add(r.id));
      else filtered.forEach((r) => selectedIds.delete(r.id));
      renderBulkBar();
      renderStage();
    });

    const headerRow = el("div", {
      class: "pc-sheet-vhead",
      style: { gridTemplateColumns: gridTemplate },
    });
    const spacer = el("div", {
      class: "pc-sheet-vspacer",
      style: { height: `${Math.max(layout.totalHeight, 120)}px` },
    });
    const sliceHost = el("div", { class: "pc-sheet-vslice" });
    spacer.appendChild(sliceHost);
    inner.append(headerRow, spacer);
    scroller.appendChild(inner);

    const applyGridMetricsLive = (excludeKey = "") => {
      fitColumnsToStage(excludeKey);
      gridTemplate = buildGridTemplate();
      totalWidth = calcTotalWidth();
      inner.style.width = `${totalWidth}px`;
      headerRow.style.gridTemplateColumns = gridTemplate;
      for (const rowEl of sliceHost.children) {
        if (rowEl.classList?.contains("pc-sheet-vrow")) {
          rowEl.style.gridTemplateColumns = gridTemplate;
        }
      }
    };

    const syncMountedRowPositions = () => {
      layout = buildRowOffsets(filtered, sheet, view, getEffectiveWidthMap());
      spacer.style.height = `${Math.max(layout.totalHeight, 120)}px`;
      for (const rowEl of sliceHost.children) {
        const vi = Number(rowEl.dataset?.visIdx);
        if (Number.isFinite(vi) && vi >= 0 && vi < filtered.length) {
          rowEl.style.top = `${layout.offsets[vi]}px`;
          rowEl.style.height = `${layout.heights[vi]}px`;
        }
      }
    };

    const openHeaderContextMenu = (ev, col) => {
      ev.preventDefault();
      ev.stopPropagation();
      const entries = [];
      if (col.resizable) {
        entries.push(
          {
            icon: "↔️",
            label: `自适应「${col.label}」列宽`,
            hint: "双击列缝",
            onClick: () => {
              const fit = computeAutoFitColWidth(col.key, filtered, sheet);
              view.colWidths[col.key] = fit;
              col.width = fit;
              notifyEdit();
              applyGridMetricsLive();
              syncMountedRowPositions();
              pulseAnchor();
            },
          },
          { icon: "📐", label: "设置列宽…", hint: `${col.width}px`, onClick: () => openColWidthDialog(col) }
        );
      }
      entries.push({
        icon: "↩️",
        label: "自动换行",
        hint: view.wrapText ? "已开启" : "已关闭",
        checked: view.wrapText,
        onClick: () => {
          view.wrapText = !view.wrapText;
          notifyEdit();
          renderFilterBar();
          renderStage();
        },
      });
      if (col.sortable) {
        entries.push(
          { divider: true },
          {
            icon: "🔼",
            label: `按「${col.label}」升序排序`,
            onClick: () => {
              sortSheetRowsByColumn(sheet.rows, col.key, "asc", sheet);
              notifyEdit();
              renderStage();
              pulseAnchor();
            },
          },
          {
            icon: "🔽",
            label: `按「${col.label}」降序排序`,
            onClick: () => {
              sortSheetRowsByColumn(sheet.rows, col.key, "desc", sheet);
              notifyEdit();
              renderStage();
              pulseAnchor();
            },
          }
        );
      }
      if (col.key === "fileName") {
        entries.push(
          { divider: true },
          {
            icon: "✨",
            label: "AI 智能取文件名…",
            hint: selectedIds.size > 0 ? `已选 ${selectedIds.size} 行` : `全部 ${filtered.length} 行`,
            onClick: () => openAIFileNameDialog(selectedIds.size > 0 ? selectedIds : new Set(filtered.map((r) => r.id))),
          }
        );
      }
      if (col.fillable) {
        entries.push(
          { divider: true },
          { icon: "🪄", label: `整列统一填充「${col.label}」…`, onClick: () => openFillColumnDialog(col) },
          {
            icon: "🧹",
            label: `清空「${col.label}」列内容`,
            danger: true,
            onClick: () => {
              const targets = selectedIds.size > 0 ? sheet.rows.filter((r) => selectedIds.has(r.id)) : filtered;
              for (const r of targets) setCellTextValue(r, col, "");
              notifyEdit();
              renderAll();
              pulseAnchor(null, "muted");
            },
          }
        );
      }
      entries.push({ divider: true });
      if (col.hideable) {
        entries.push({
          icon: "🙈",
          label: `隐藏「${col.label}」列`,
          onClick: () => {
            if (!view.hiddenCols.includes(col.key)) view.hiddenCols.push(col.key);
            notifyEdit();
            renderFilterBar();
            renderStage();
          },
        });
      }
      if (view.hiddenCols.length > 0) {
        entries.push({
          icon: "👁️",
          label: `显示全部隐藏列 (${view.hiddenCols.length})`,
          onClick: () => {
            view.hiddenCols = [];
            notifyEdit();
            renderFilterBar();
            renderStage();
          },
        });
      }
      entries.push(
        { icon: "✨", label: "全部行列自适应", onClick: autoFitAllColumnsAndRows },
        { icon: "↺", label: "重置所有列宽与行高", onClick: resetTableLayout }
      );
      openContextMenu(ev.clientX, ev.clientY, entries);
    };

    const openCellContextMenu = (ev, row, col, origIdx) => {
      ev.preventDefault();
      ev.stopPropagation();
      if (activeRowId !== row.id) {
        activeRowId = row.id;
        for (const rEl of sliceHost.children) {
          rEl.classList?.toggle("is-active", rEl.dataset?.rowId === row.id);
        }
        renderInspector();
      }
      const inSelection = selectedIds.has(row.id) && selectedIds.size > 1;
      const targetIds = inSelection ? new Set(selectedIds) : new Set([row.id]);
      const targetRows = sheet.rows.filter((r) => targetIds.has(r.id));
      const scopeLabel = inSelection ? `已选 ${targetRows.length} 行` : `第 #${origIdx} 行`;
      const rowMasterIdx = sheet.rows.findIndex((r) => r.id === row.id);
      const cellEditable = Boolean(col && (col.varName || ["group", "prompt", "text"].includes(col.key)));

      const copySelectedTSV = () => {
        const exportCols = cols.filter((c) => c.key !== "chk" && c.key !== "idx");
        const lines = targetRows.map((r) => exportCols.map((c) => getCellTextValue(r, c).replace(/[\t\r\n]+/g, " ")).join("\t"));
        void copyText(lines.join("\n")).then(() => inkFeedback(`已复制 ${targetRows.length} 行`, { icon: "copy" }));
      };

      const entries = [
        {
          icon: "📋",
          label: "复制单元格内容",
          disabled: !col || col.key === "chk" || col.key === "idx",
          onClick: () => {
            const val = getCellTextValue(row, col);
            void copyText(val).then(() => inkFeedback("已复制单元格", { icon: "copy" }));
          },
        },
        {
          icon: "📑",
          label: inSelection ? `复制选中 ${targetRows.length} 行 (TSV)` : "复制整行 (TSV)",
          onClick: copySelectedTSV,
        },
        {
          icon: "📥",
          label: "粘贴到当前单元格",
          disabled: !cellEditable,
          onClick: () => void pasteIntoCell(row, col),
        },
        { divider: true },
        {
          icon: "⬆",
          label: "在上方插入一行",
          onClick: () => {
            const nr = insertSheetRowAt(sheet.rows, Math.max(0, rowMasterIdx), { group: row.group || "" });
            activeRowId = nr.id;
            notifyEdit();
            renderAll();
          },
        },
        {
          icon: "⬇",
          label: "在下方插入一行",
          onClick: () => {
            const nr = insertSheetRowAt(sheet.rows, rowMasterIdx + 1, { group: row.group || "" });
            activeRowId = nr.id;
            notifyEdit();
            renderAll();
          },
        },
        {
          icon: "🧬",
          label: "复制并新增副本行",
          onClick: () => {
            const nr = duplicateSheetRowAt(sheet.rows, rowMasterIdx);
            if (nr) activeRowId = nr.id;
            notifyEdit();
            renderAll();
            pulseAnchor();
          },
        },
        { divider: true },
        {
          icon: "↩️",
          label: "单元格自动换行",
          hint: view.wrapText ? "已开启" : "已关闭",
          checked: view.wrapText,
          onClick: () => {
            view.wrapText = !view.wrapText;
            notifyEdit();
            renderFilterBar();
            renderStage();
          },
        },
        {
          icon: "↕️",
          label: `${scopeLabel} 自适应行高`,
          hint: "双击行缝",
          onClick: () => {
            for (const r of targetRows) delete view.rowHeights[r.id];
            view.autoRowHeight = true;
            notifyEdit();
            renderFilterBar();
            syncMountedRowPositions();
            pulseAnchor();
          },
        },
        {
          icon: "📏",
          label: `设置行高（${scopeLabel}）…`,
          hint: `${computeRowHeight(row, sheet, view)}px`,
          onClick: () => openRowHeightDialog(targetRows, scopeLabel),
        },
        col?.resizable ? {
          icon: "↔️",
          label: `自适应「${col.label}」列宽`,
          onClick: () => {
            const fit = computeAutoFitColWidth(col.key, filtered, sheet);
            view.colWidths[col.key] = fit;
            col.width = fit;
            notifyEdit();
            applyGridMetricsLive();
            syncMountedRowPositions();
            pulseAnchor();
          },
        } : null,
        col?.resizable ? {
          icon: "📐",
          label: `设置「${col.label}」列宽…`,
          hint: `${col.width}px`,
          onClick: () => openColWidthDialog(col),
        } : null,
        { icon: "✨", label: "全部行列自适应", onClick: autoFitAllColumnsAndRows },
        { divider: true },
        { icon: "🎨", label: `设置画风（${scopeLabel}）…`, onClick: () => openBulkValueDialog("style1", "画风", targetIds) },
        { icon: "🧩", label: `设置图型（${scopeLabel}）…`, onClick: () => openBulkValueDialog("layout", "图型", targetIds) },
        { icon: "📐", label: `设置比例（${scopeLabel}）…`, onClick: () => openBulkValueDialog("ratio", "比例", targetIds) },
        { icon: "🏷️", label: `设置分组（${scopeLabel}）…`, onClick: () => openBulkValueDialog("group", "分组", targetIds) },
        { icon: "📝", label: `按模板批量命名（${scopeLabel}）…`, onClick: () => openBulkFileNameDialog(targetIds) },
        row.activeImagePath ? {
          icon: "✏️",
          label: "重命名已生成的图片文件…",
          onClick: () => openRenameImageFileModal({
            path: row.activeImagePath,
            currentName: row.fileName || extractFileNameParts(row.activeImagePath).baseName,
            onRenamed: (res) => syncRenamedImageInSheet(res),
          }),
        } : null,
        onStartSheetJob ? { divider: true } : null,
        onStartSheetJob ? {
          icon: "🚀",
          label: inSelection ? `生成 / 重绘选中 ${targetRows.length} 行` : (row.activeImagePath ? "重绘本行" : "生成本行"),
          onClick: () => onStartSheetJob({
            node,
            runMode: "selected",
            rowIds: [...targetIds],
            modelRef: defaultImageModel,
            resolution: defaultResolution,
            concurrency: Math.min(5, Math.max(1, targetIds.size)),
          }),
        } : null,
        { divider: true },
        {
          icon: "🗑",
          label: inSelection ? `删除选中 ${targetRows.length} 行` : "删除本行",
          danger: true,
          onClick: () => {
            sheet.rows = sheet.rows.filter((r) => !targetIds.has(r.id));
            if (!sheet.rows.length) sheet.rows.push(createSheetRow());
            for (const id of targetIds) {
              selectedIds.delete(id);
              delete view.rowHeights[id];
            }
            if (!sheet.rows.some((r) => r.id === activeRowId)) activeRowId = sheet.rows[0].id;
            notifyEdit();
            renderAll();
            pulseAnchor(null, "muted");
          },
        },
      ].filter(Boolean);

      openContextMenu(ev.clientX, ev.clientY, entries);
    };

    let resizeBadge = null;
    const showResizeBadge = (clientX, clientY, text) => {
      if (!resizeBadge) {
        resizeBadge = el("div", { class: "pc-sh-resize-badge" });
        root.appendChild(resizeBadge);
      }
      const rr = root.getBoundingClientRect();
      resizeBadge.textContent = text;
      resizeBadge.style.left = `${Math.max(8, Math.min(rr.width - 110, clientX - rr.left + 12))}px`;
      resizeBadge.style.top = `${Math.max(8, Math.min(rr.height - 34, clientY - rr.top - 28))}px`;
    };
    const hideResizeBadge = () => {
      if (resizeBadge) {
        resizeBadge.remove();
        resizeBadge = null;
      }
    };

    const bindColResizer = (handleEl, col) => {
      handleEl.addEventListener("click", (ev) => ev.stopPropagation());
      handleEl.addEventListener("dblclick", (ev) => {
        ev.preventDefault();
        ev.stopPropagation();
        const fit = computeAutoFitColWidth(col.key, filtered, sheet);
        view.colWidths[col.key] = fit;
        col.width = fit;
        notifyEdit();
        applyGridMetricsLive();
        syncMountedRowPositions();
        pulseAnchor();
      });
      handleEl.addEventListener("pointerdown", (ev) => {
        if (ev.button !== 0) return;
        ev.preventDefault();
        ev.stopPropagation();
        closeContextMenu();
        const startX = ev.clientX;
        const startW = Math.round(handleEl.parentElement?.getBoundingClientRect?.().width || col.width);
        col.width = startW;
        handleEl.classList.add("is-dragging");
        document.body.classList.add("is-col-resizing");
        showResizeBadge(ev.clientX, ev.clientY, `列宽 ${startW}px`);
        const onMove = (mv) => {
          const nextW = Math.max(SHEET_COL_MIN_WIDTH, Math.min(SHEET_COL_MAX_WIDTH, Math.round(startW + (mv.clientX - startX))));
          showResizeBadge(mv.clientX, mv.clientY, `列宽 ${nextW}px`);
          if (nextW === col.width) return;
          col.width = nextW;
          view.colWidths[col.key] = nextW;
          applyGridMetricsLive(col.key);
        };
        const onUp = () => {
          handleEl.classList.remove("is-dragging");
          document.body.classList.remove("is-col-resizing");
          hideResizeBadge();
          window.removeEventListener("pointermove", onMove);
          window.removeEventListener("pointerup", onUp);
          window.removeEventListener("pointercancel", onUp);
          syncMountedRowPositions();
          notifyEdit();
        };
        window.addEventListener("pointermove", onMove);
        window.addEventListener("pointerup", onUp);
        window.addEventListener("pointercancel", onUp);
      });
    };

    const bindRowResizer = (handleEl, row, visIdx, origIdx) => {
      handleEl.addEventListener("click", (ev) => ev.stopPropagation());
      handleEl.addEventListener("dblclick", (ev) => {
        ev.preventDefault();
        ev.stopPropagation();
        delete view.rowHeights[row.id];
        view.autoRowHeight = true;
        notifyEdit();
        syncMountedRowPositions();
        pulseAnchor();
      });
      handleEl.addEventListener("pointerdown", (ev) => {
        if (ev.button !== 0) return;
        ev.preventDefault();
        ev.stopPropagation();
        closeContextMenu();
        const startY = ev.clientY;
        const startH = layout.heights[visIdx];
        handleEl.classList.add("is-dragging");
        document.body.classList.add("is-row-resizing");
        showResizeBadge(ev.clientX, ev.clientY, `行高 ${startH}px`);
        const onMove = (mv) => {
          const nextH = Math.max(SHEET_ROW_MIN_HEIGHT, Math.min(SHEET_ROW_MAX_HEIGHT, Math.round(startH + (mv.clientY - startY))));
          showResizeBadge(mv.clientX, mv.clientY, `行高 ${nextH}px`);
          if (nextH === view.rowHeights[row.id]) return;
          view.rowHeights[row.id] = nextH;
          syncMountedRowPositions();
        };
        const onUp = () => {
          handleEl.classList.remove("is-dragging");
          document.body.classList.remove("is-row-resizing");
          hideResizeBadge();
          window.removeEventListener("pointermove", onMove);
          window.removeEventListener("pointerup", onUp);
          window.removeEventListener("pointercancel", onUp);
          notifyEdit();
        };
        window.addEventListener("pointermove", onMove);
        window.addEventListener("pointerup", onUp);
        window.addEventListener("pointercancel", onUp);
      });
    };

    // Build header cells with draggable column resizers + right-click menu
    for (const col of cols) {
      const headerContent = col.key === "chk"
        ? [headChk]
        : col.key === "fileName"
          ? [
              el("span", { class: "pc-sh-hlabel" }, col.label),
              el("button", {
                type: "button",
                class: "pc-sh-h-ai-btn",
                dataset: { helpId: "canvas.sheet.ai_filename", helpLabel: "批量数据表·AI 取文件名" },
                title: "✨ AI 智能取文件名（按提示词、日期、分组或自定义规则批量生成，默认留空，生成后可微调）",
                "aria-label": "AI 智能取文件名",
                onClick: (ev) => {
                  ev.stopPropagation();
                  openAIFileNameDialog(selectedIds.size > 0 ? selectedIds : new Set(filtered.map((r) => r.id)));
                },
              }, createSparkleIconEl()),
            ]
          : [el("span", { class: "pc-sh-hlabel" }, col.label)];

      const cell = el("div", {
        class: `pc-sh-hc pc-sh-c pc-sh-col-${col.key.startsWith("var:") ? "var" : col.key}` + (col.sticky ? " is-sticky" : ""),
        style: col.sticky ? { left: `${col.stickyLeft}px` } : null,
        title: col.resizable ? `${col.label}（拖动任意单元格右边框调宽 · 双击自适应 · 右键更多选项）` : col.label,
        onContextmenu: (ev) => openHeaderContextMenu(ev, col),
      }, ...headerContent);

      if (col.resizable) {
        const resizer = el("div", {
          class: "pc-sh-col-resizer",
          title: "拖动调整列宽 · 双击自适应列宽",
        });
        bindColResizer(resizer, col);
        cell.appendChild(resizer);
      }
      headerRow.appendChild(cell);
    }

    const indexById = new Map(sheet.rows.map((r, i) => [r.id, i + 1]));

    const paintVisibleSlice = () => {
      clear(sliceHost);
      if (!filtered.length) {
        sliceHost.appendChild(el("div", { class: "muted", style: { padding: "36px 16px", textAlign: "center" } },
          "没有匹配的行。试试清空筛选，或点上方「📊 导入表格」/ 直接 Ctrl+V 粘贴 Excel 表格。"
        ));
        return;
      }
      const viewH = scroller.clientHeight || 520;
      const top = scroller.scrollTop;
      lastScrollTop = top;
      lastScrollLeft = scroller.scrollLeft;

      const firstVis = findRowIndexByOffset(layout.offsets, top);
      const lastVis = findRowIndexByOffset(layout.offsets, top + viewH);
      const startIdx = Math.max(0, firstVis - SHEET_OVERSCAN);
      const endIdx = Math.min(filtered.length, lastVis + SHEET_OVERSCAN + 1);

      for (let i = startIdx; i < endIdx; i++) {
        const row = filtered[i];
        const origIdx = indexById.get(row.id) || (i + 1);
        const isSel = selectedIds.has(row.id);
        const isAct = row.id === activeRowId;
        const rowH = layout.heights[i];
        const rowTop = layout.offsets[i];

        const vrow = el("div", {
          class: "pc-sheet-vrow" + (view.wrapText ? " is-wrap" : " is-nowrap") + (isAct ? " is-active" : "") + (isSel ? " is-selected" : "") + (row.enabled === false ? " is-disabled" : "") + (row.status === "running" ? " is-running" : ""),
          dataset: { visIdx: String(i), rowId: row.id },
          style: {
            top: `${rowTop}px`,
            height: `${rowH}px`,
            gridTemplateColumns: gridTemplate,
          },
          onClick: () => {
            if (activeRowId !== row.id) {
              activeRowId = row.id;
              for (const rEl of sliceHost.children) {
                rEl.classList?.toggle("is-active", rEl.dataset?.rowId === row.id);
              }
              renderInspector();
            }
          },
        });

        let tplPreviewEl = null;

        const maybeAdjustRowHeightOnInput = () => {
          if (!view.wrapText || !view.autoRowHeight || view.rowHeights[row.id]) return;
          const nextH = computeRowHeight(row, sheet, view, getEffectiveWidthMap());
          if (nextH !== layout.heights[i]) {
            syncMountedRowPositions();
          }
        };

        const makeEditableTextarea = (col, initialVal, placeholder, onUpdate) => {
          const ta = el("textarea", {
            class: "pc-sh-ta" + (view.wrapText ? " is-wrap" : " is-nowrap"),
            rows: "1",
            placeholder,
          });
          ta.value = initialVal || "";
          ta.addEventListener("click", (e) => {
            e.stopPropagation();
            if (activeRowId !== row.id) {
              activeRowId = row.id;
              for (const rEl of sliceHost.children) {
                rEl.classList?.toggle("is-active", rEl.dataset?.rowId === row.id);
              }
              renderInspector();
            }
          });
          ta.addEventListener("keydown", (e) => {
            if (!view.wrapText && e.key === "Enter") {
              e.preventDefault();
              ta.blur();
            }
          });
          ta.addEventListener("input", () => {
            onUpdate(ta.value);
            notifyEdit();
            maybeAdjustRowHeightOnInput();
          });
          return ta;
        };

        for (const col of cols) {
          let cellInner = null;
          if (col.key === "chk") {
            const chk = el("input", { type: "checkbox", checked: isSel });
            chk.addEventListener("click", (e) => e.stopPropagation());
            chk.addEventListener("change", () => {
              if (chk.checked) selectedIds.add(row.id);
              else selectedIds.delete(row.id);
              vrow.classList.toggle("is-selected", chk.checked);
              renderBulkBar();
            });
            cellInner = chk;
          } else if (col.key === "idx") {
            cellInner = [
              el("span", { class: "mono muted" }, String(origIdx)),
              view.rowHeights[row.id] ? el("span", { class: "pc-sh-pin-dot", title: `已手动固定行高 ${view.rowHeights[row.id]}px（双击行底边恢复自适应）` }) : null,
            ].filter(Boolean);
          } else if (col.key === "group") {
            cellInner = makeEditableTextarea(col, row.group, "分组…", (v) => { row.group = v; });
          } else if (col.key === "fileName") {
            const defHint = row.activeImagePath
              ? extractFileNameParts(row.activeImagePath).baseName
              : "留空自动命名";
            cellInner = makeEditableTextarea(col, row.fileName, defHint, (v) => { row.fileName = v; });
          } else if (col.varName) {
            cellInner = makeEditableTextarea(col, row.vars?.[col.varName] || "", `{{${col.varName}}}…`, (v) => {
              row.vars = row.vars || {};
              row.vars[col.varName] = v;
              if (sheet.template && tplPreviewEl) {
                tplPreviewEl.textContent = resolveRowPrompt(row, sheet) || "（请填写变量）";
              }
            });
          } else if (col.key === "prompt") {
            if (sheet.template) {
              const renderedPrompt = resolveRowPrompt(row, sheet);
              tplPreviewEl = el("div", { class: "pc-sh-tpl-main" + (view.wrapText ? " is-wrap" : "") }, renderedPrompt || "（请在变量列或右侧填写变量）");
              cellInner = el("div", { class: "pc-sh-tpl-preview", title: renderedPrompt },
                tplPreviewEl,
                row.refs?.length ? el("span", { class: "pc-sh-ref-tag", title: `本行专属参考图 ${row.refs.length} 张` }, `📎${row.refs.length}`) : null
              );
            } else {
              const pTa = makeEditableTextarea(col, row.prompt, "输入本行主题/提示词（支持自动换行，拖单元格边框可调宽高）…", (v) => { row.prompt = v; });
              cellInner = el("div", { class: "pc-sh-prompt-box" },
                pTa,
                row.refs?.length ? el("span", { class: "pc-sh-ref-tag", title: `本行专属参考图 ${row.refs.length} 张` }, `📎${row.refs.length}`) : null
              );
            }
          } else if (col.key === "text") {
            cellInner = makeEditableTextarea(col, row.text, "画面文案…", (v) => { row.text = v; });
          } else if (col.key === "override") {
            const styleChip = buildMiniResourceThumbBtn({
              kind: "style",
              rowValue: row.style1,
              fallbackValue: defStyle,
              onPick: () => openStylePicker({
                title: `第 #${origIdx} 行画风`,
                currentId: row.style1 || defStyle,
                empty: "沿用画布默认",
                onPick: (pickedId) => {
                  row.style1 = pickedId;
                  notifyEdit();
                  renderStage();
                  if (activeRowId === row.id) renderInspector();
                },
              }),
            });
            const layoutChip = buildMiniResourceThumbBtn({
              kind: "layout",
              rowValue: row.layout,
              fallbackValue: defLayout,
              onPick: () => openLayoutPicker({
                title: `第 #${origIdx} 行图型`,
                currentId: row.layout || defLayout,
                empty: "沿用画布默认",
                onPick: (pickedId) => {
                  row.layout = pickedId;
                  notifyEdit();
                  renderStage();
                  if (activeRowId === row.id) renderInspector();
                },
              }),
            });
            const ratioPill = el("span", {
              class: "pc-sh-ratio-pill" + (row.ratio ? " is-custom" : ""),
              title: row.ratio ? `本行单独比例：${row.ratio}` : `沿用画布默认比例：${defRatio}`,
            }, row.ratio || defRatio);
            cellInner = el("div", { class: "pc-sh-ovr-visuals" }, styleChip, layoutChip, ratioPill);
          } else if (col.key === "status") {
            cellInner = row.status === "running"
              ? el("span", { class: "pc-sh-status is-running" },
                  createSketchSpinnerSvg({ size: 18, className: "ak-ink-thinking-svg" }),
                  "绘制中"
                )
              : row.activeImagePath
                ? el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
                    el("img", {
                      class: "pc-sh-thumb",
                      src: localImg(row.activeThumbPath || row.activeImagePath, 120),
                      alt: "",
                      title: "点击放大预览",
                      onClick: (e) => { e.stopPropagation(); openLightboxForRow(row); },
                    }),
                    row.starred ? el("span", { class: "pc-sh-star", title: "已标星" }, "★") : null,
                    row.needsRedraw ? el("span", { class: "pc-sh-redraw", title: "标记待重绘" }, "⚑") : null,
                    row.status === "failed" ? el("span", { class: "pc-sh-status is-failed", title: row.error }, "失败") : null
                  )
                : row.status === "failed"
                  ? el("span", { class: "pc-sh-status is-failed", title: row.error || "生成失败" }, "✕ 失败")
                  : el("span", { class: "pc-sh-status is-pending" }, row.enabled === false ? "已停用" : "待出图");
          }

          const cellEl = el("div", {
            class: `pc-sh-c pc-sh-col-${col.key.startsWith("var:") ? "var" : col.key}` + (col.sticky ? " is-sticky" : ""),
            dataset: { colKey: col.key },
            style: col.sticky ? { left: `${col.stickyLeft}px` } : null,
            onContextmenu: (ev) => openCellContextMenu(ev, row, col, origIdx),
          });
          if (Array.isArray(cellInner)) cellEl.append(...cellInner);
          else if (cellInner) cellEl.appendChild(cellInner);
          if (col.resizable) {
            const cellColResizer = el("div", {
              class: "pc-sh-col-resizer is-cell",
              title: "拖动单元格右边框调整列宽 · 双击自适应列宽",
            });
            bindColResizer(cellColResizer, col);
            cellEl.appendChild(cellColResizer);
          }
          vrow.appendChild(cellEl);
        }

        // Full-width bottom border handle so user can drag ANY cell's bottom edge to resize row height
        const fullRowResizer = el("div", {
          class: "pc-sh-row-resizer",
          title: "拖动单元格底边框调整本行高度 · 双击恢复自适应行高",
        });
        bindRowResizer(fullRowResizer, row, i, origIdx);
        vrow.appendChild(fullRowResizer);

        sliceHost.appendChild(vrow);
      }
    };

    let rafId = 0;
    scroller.addEventListener("scroll", () => {
      closeContextMenu();
      if (rafId) return;
      rafId = requestAnimationFrame(() => {
        rafId = 0;
        paintVisibleSlice();
      });
    });

    leftStage.appendChild(scroller);
    if (typeof ResizeObserver === "function") {
      const ro = new ResizeObserver(() => {
        if (!scroller.isConnected) { ro.disconnect(); return; }
        if (fitColumnsToStage()) {
          applyGridMetricsLive();
          syncMountedRowPositions();
        }
      });
      ro.observe(scroller);
    }
    requestAnimationFrame(() => {
      if (fitColumnsToStage()) {
        applyGridMetricsLive();
        syncMountedRowPositions();
      }
      scroller.scrollTop = Math.min(lastScrollTop, Math.max(0, scroller.scrollHeight - scroller.clientHeight));
      scroller.scrollLeft = Math.min(lastScrollLeft, Math.max(0, scroller.scrollWidth - scroller.clientWidth));
      paintVisibleSlice();
    });
  };

  const renderReviewStage = (filtered) => {
    const hintBar = el("div", { class: "row pc-sheet-review-hint", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
      el("span", { class: "muted", style: { fontSize: "12px" } }, "键盘极速验收：←/→ 切换 · 1 标星通过 · R 标记待重绘 · E 聚焦改词 · 点击图片放大翻页"),
      el("div", { class: "row", style: { gap: "6px" } },
        onStartSheetJob ? el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          onClick: () => {
            const ids = sheet.rows.filter((r) => r.needsRedraw || r.status === "failed").map((r) => r.id);
            if (!ids.length) return toast("没有标记待重绘或失败的行");
            onStartSheetJob({ node, runMode: "selected", rowIds: ids, modelRef: defaultImageModel, resolution: defaultResolution, concurrency: 3 });
          },
        }, "↻ 一键重跑待重绘 / 失败") : null
      )
    );
    const grid = el("div", { class: "pc-sheet-review-grid" });
    const indexById = new Map(sheet.rows.map((r, i) => [r.id, i + 1]));
    const showList = filtered.slice(0, 240);
    if (!showList.length) {
      grid.appendChild(el("div", { class: "muted", style: { padding: "40px", textAlign: "center", gridColumn: "1 / -1" } }, "当前筛选条件下没有行"));
    } else {
      showList.forEach((row) => {
        const idx = indexById.get(row.id) || 1;
        const isAct = row.id === activeRowId;
        const imgBox = row.status === "running"
          ? el("div", { class: "pc-rev-img is-empty" }, createSketchSpinnerSvg({ size: 42 }), el("small", { class: "muted" }, "绘制中…"))
          : row.activeImagePath
            ? el("button", {
                type: "button",
                class: "pc-rev-img is-clickable",
                onClick: (e) => { e.stopPropagation(); openLightboxForRow(row); },
              }, el("img", { src: localImg(row.activeThumbPath || row.activeImagePath, 640), alt: "" }))
            : el("div", { class: "pc-rev-img is-empty" }, el("span", { class: "muted" }, row.status === "failed" ? `失败：${(row.error || "").slice(0, 24)}` : "待出图"));

        grid.appendChild(el("article", {
          class: "pc-rev-card" + (isAct ? " is-active" : "") + (row.starred ? " is-starred" : "") + (row.needsRedraw ? " is-redraw" : ""),
          onClick: () => { activeRowId = row.id; renderStage(); renderInspector(); },
        },
          el("div", { class: "pc-rev-head" },
            el("span", { class: "mono muted" }, `#${idx}`),
            row.group ? el("span", { class: "ak-tree-pill" }, row.group) : null,
            el("div", { class: "row", style: { gap: "4px", marginLeft: "auto" } },
              el("button", {
                type: "button",
                class: "pc-rev-flag" + (row.starred ? " is-on" : ""),
                title: "标星通过 (1)",
                onClick: (e) => { e.stopPropagation(); row.starred = !row.starred; if (row.starred) row.needsRedraw = false; notifyEdit(); renderTopbar(); renderFilterBar(); renderStage(); renderInspector(); },
              }, "★"),
              el("button", {
                type: "button",
                class: "pc-rev-flag is-warn" + (row.needsRedraw ? " is-on" : ""),
                title: "标记待重绘 (R)",
                onClick: (e) => { e.stopPropagation(); row.needsRedraw = !row.needsRedraw; if (row.needsRedraw) row.starred = false; notifyEdit(); renderFilterBar(); renderStage(); renderInspector(); },
              }, "⚑")
            )
          ),
          imgBox,
          el("div", { class: "pc-rev-desc" }, (resolveRowPrompt(row, sheet) || row.text || "（空白行）").slice(0, 80))
        ));
      });
    }
    leftStage.append(hintBar, grid);
  };

  const renderStage = () => {
    clear(leftStage);
    const filtered = getFilteredRows();
    if (viewMode === "review") renderReviewStage(filtered);
    else renderTableStage(filtered);
  };

  const renderInspector = () => {
    clear(inspector);
    const rowIdx = sheet.rows.findIndex((r) => r.id === activeRowId);
    const row = rowIdx >= 0 ? sheet.rows[rowIdx] : sheet.rows[0];
    if (!row) {
      inspector.appendChild(el("div", { class: "muted", style: { padding: "24px", textAlign: "center" } }, "点击左侧任意行展开精修面板"));
      return;
    }
    activeRowId = row.id;

    const enabledChk = el("input", { type: "checkbox", checked: row.enabled !== false });
    enabledChk.addEventListener("change", () => { row.enabled = enabledChk.checked; notifyEdit(); renderTopbar(); renderStage(); });

    const syncRowFieldToGrid = (colKey, val) => {
      const mounted = leftStage.querySelector(`.pc-sheet-vrow[data-row-id="${CSS.escape(row.id)}"] .pc-sh-c[data-col-key="${CSS.escape(colKey)}"] textarea`);
      if (mounted && mounted.value !== val) mounted.value = val;
    };

    const grpIn = el("input", { class: "input", value: row.group || "", placeholder: "如：第1集 / 春季SKU" });
    grpIn.addEventListener("input", () => { row.group = grpIn.value; syncRowFieldToGrid("group", grpIn.value); notifyEdit(); });

    const hasCustomFileName = Boolean(String(row.fileName || "").trim());
    const fileNamePreview = el("small", { class: "muted mono", style: { fontSize: "11px" } });
    const updateInspFileNameHint = () => {
      const resolved = resolveRowFileName(row, sheet, rowIdx + 1);
      fileNamePreview.textContent = resolved ? `落盘名：${resolved}.png` : "默认留空（自动命名），点表头 ✨ 可由 AI 批量取名";
    };
    const fileNameIn = el("input", {
      class: "input mono",
      value: row.fileName || "",
      placeholder: "留空自动命名（建议点 ✨ AI 取名后在此微调）",
    });
    fileNameIn.addEventListener("input", () => {
      row.fileName = fileNameIn.value;
      syncRowFieldToGrid("fileName", fileNameIn.value);
      updateInspFileNameHint();
      notifyEdit();
    });
    updateInspFileNameHint();
    const fileNameBlock = hasCustomFileName
      ? el("label", { class: "col", style: { gap: "3px" } },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
            el("span", { class: "ak-cs-label" }, "文件名微调"),
            el("button", {
              type: "button",
              class: "pc-link-btn",
              style: { fontSize: "11px" },
              onClick: () => openAIFileNameDialog(new Set([row.id])),
            }, "✨ AI 重取")
          ),
          fileNameIn,
          fileNamePreview
        )
      : el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", padding: "4px 0" } },
          el("span", { class: "muted", style: { fontSize: "11.5px" } }, "文件名：留空（自动命名）"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            title: "用 AI 为批量数据表生成文件名（生成后可微调）",
            onClick: () => openAIFileNameDialog(),
          }, "✨ AI 取文件名")
        );

    const promptIn = el("textarea", {
      class: "textarea pc-sh-insp-prompt",
      rows: "8",
      placeholder: sheet.template ? "选填：追加到模板渲染结果后的专属补充描述…" : "填写 40–90 字完全自包含的画面提示词（人物身份+时间地点+动作神态+关键物件）…",
    });
    promptIn.value = row.prompt || "";
    promptIn.addEventListener("input", () => {
      row.prompt = promptIn.value;
      autoGrowTextarea(promptIn, 180, 460);
      syncRowFieldToGrid("prompt", promptIn.value);
      notifyEdit();
    });

    const copyIn = el("textarea", { class: "textarea pc-sh-insp-copy", rows: "3", placeholder: "画面文字 / 标题卖点（选填）…" });
    copyIn.value = row.text || "";
    copyIn.addEventListener("input", () => {
      row.text = copyIn.value;
      autoGrowTextarea(copyIn, 64, 180);
      syncRowFieldToGrid("text", copyIn.value);
      notifyEdit();
    });

    const stylePickerCard = buildInspectorResourceCard({
      kind: "style",
      value: row.style1,
      fallback: defStyle,
      onPick: () => openStylePicker({
        title: `第 #${rowIdx + 1} 行画风`,
        currentId: row.style1 || defStyle,
        empty: "沿用画布默认",
        onPick: (pickedId) => { row.style1 = pickedId; notifyEdit(); renderStage(); renderInspector(); },
      }),
      onClear: () => { row.style1 = ""; notifyEdit(); renderStage(); renderInspector(); },
    });

    const layoutPickerCard = buildInspectorResourceCard({
      kind: "layout",
      value: row.layout,
      fallback: defLayout,
      onPick: () => openLayoutPicker({
        title: `第 #${rowIdx + 1} 行图型`,
        currentId: row.layout || defLayout,
        empty: "沿用画布默认",
        onPick: (pickedId) => { row.layout = pickedId; notifyEdit(); renderStage(); renderInspector(); },
      }),
      onClear: () => { row.layout = ""; notifyEdit(); renderStage(); renderInspector(); },
    });

    const ratioSel = el("select", { class: "select select-sm" },
      el("option", { value: "", selected: !row.ratio }, `沿用全局 (${defRatio})`),
      ...SHEET_RATIOS.map((rv) => el("option", { value: rv, selected: row.ratio === rv }, rv))
    );
    ratioSel.addEventListener("change", () => { row.ratio = ratioSel.value; notifyEdit(); renderStage(); });

    // Variable inputs if template mode has varColumns
    const varFields = sheet.varColumns.length
      ? el("div", { class: "col pc-sh-insp-vars", style: { gap: "6px" } },
          el("span", { class: "ak-cs-label" }, "本行模板变量"),
          ...sheet.varColumns.map((vc) => {
            const vIn = el("input", { class: "input input-sm", value: row.vars?.[vc] || "", placeholder: `输入 {{${vc}}}` });
            vIn.addEventListener("input", () => {
              row.vars = row.vars || {};
              row.vars[vc] = vIn.value;
              notifyEdit();
              if (sheet.template) renderStage();
            });
            return el("label", { class: "row", style: { gap: "6px", alignItems: "center" } },
              el("span", { class: "muted mono", style: { fontSize: "11px", minWidth: "64px" } }, vc),
              vIn
            );
          })
        )
      : null;

    // Per-row exclusive refs
    const refsBox = el("div", { class: "col", style: { gap: "6px" } },
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
        el("span", { class: "ak-cs-label" }, `本行专属参考图 (${(row.refs || []).length})`),
        onPickRefs ? el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => onPickRefs(row, (nextRefs) => {
            row.refs = nextRefs;
            notifyEdit();
            renderStage();
            renderInspector();
          }),
        }, "📎 选图 / 管理") : null
      ),
      row.refs?.length
        ? el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
            ...row.refs.map((rf, ri) => el("div", { class: "pc-sh-ref-mini" },
              el("img", { src: localImg(rf.path, 120), alt: rf.label || "" }),
              el("button", {
                type: "button",
                class: "pc-sh-ref-x",
                onClick: () => { row.refs = row.refs.filter((_, j) => j !== ri); notifyEdit(); renderStage(); renderInspector(); },
              }, "×")
            ))
          )
        : el("small", { class: "muted" }, row.refHint ? `提示：${row.refHint}` : "未挂载本行专属参考图（自动继承画布公共角色参考图）")
    );

    // Active image preview & history switcher
    const imgPreview = row.activeImagePath
      ? el("div", { class: "pc-sh-insp-hero", onClick: () => openLightboxForRow(row), title: "点击放大查看" },
          el("img", { src: localImg(row.activeImagePath, 720), alt: "" })
        )
      : null;

    const historyStrip = row.history?.length > 1
      ? el("div", { class: "col", style: { gap: "4px" } },
          el("span", { class: "ak-cs-label" }, `历史版本 (${row.history.length}) · 点击切换选用`),
          el("div", { class: "row", style: { gap: "5px", flexWrap: "wrap" } },
            ...row.history.map((h) => el("button", {
              type: "button",
              class: "pc-sh-hist-btn" + (h.path === row.activeImagePath ? " is-active" : ""),
              onClick: () => { row.activeImagePath = h.path; row.activeThumbPath = h.thumb || h.path; notifyEdit(); renderStage(); renderInspector(); },
            }, el("img", { src: localImg(h.thumb || h.path, 120), alt: "" })))
          )
        )
      : null;

    inspector.append(...[
      el("div", { class: "ak-cs-pane-head" },
        el("strong", null, `第 #${rowIdx + 1} 行精修`),
        el("label", { class: "row", style: { gap: "4px", alignItems: "center", fontSize: "11.5px", cursor: "pointer" } }, enabledChk, "参与出图")
      ),
      imgPreview,
      el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
        onStartSheetJob ? el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          disabled: row.status === "running",
          onClick: () => onStartSheetJob({
            node,
            runMode: "selected",
            rowIds: [row.id],
            modelRef: defaultImageModel,
            resolution: defaultResolution,
            concurrency: 1,
          }),
        }, row.status === "running" ? "⏳ 绘制中…" : (row.activeImagePath ? "↻ 重绘本行" : "✨ 生成本行")) : null,
        el("button", {
          type: "button",
          class: "btn btn-sm" + (row.starred ? " is-active" : ""),
          onClick: () => { row.starred = !row.starred; if (row.starred) row.needsRedraw = false; notifyEdit(); renderTopbar(); renderFilterBar(); renderStage(); renderInspector(); },
        }, row.starred ? "★ 已标星" : "☆ 标星"),
        el("button", {
          type: "button",
          class: "btn btn-sm" + (row.needsRedraw ? " is-active" : ""),
          onClick: () => { row.needsRedraw = !row.needsRedraw; if (row.needsRedraw) row.starred = false; notifyEdit(); renderFilterBar(); renderStage(); renderInspector(); },
        }, row.needsRedraw ? "⚑ 待重绘" : "⚑ 标记重绘"),
        row.activeImagePath ? el("button", {
          type: "button",
          class: "btn btn-sm",
          title: `当前磁盘文件：${extractFileNameParts(row.activeImagePath).fileName}`,
          onClick: () => openRenameImageFileModal({
            path: row.activeImagePath,
            currentName: row.fileName || extractFileNameParts(row.activeImagePath).baseName,
            onRenamed: (res) => syncRenamedImageInSheet(res),
          }),
        }, "✏️ 重命名文件") : null
      ),
      row.activeImagePath ? el("div", { class: "muted mono", style: { fontSize: "11px", wordBreak: "break-all" } }, `文件：${extractFileNameParts(row.activeImagePath).fileName}`) : null,
      row.error ? el("div", { class: "badge badge-warn", style: { whiteSpace: "normal", fontSize: "11.5px" } }, `上次失败：${row.error}`) : null,
      historyStrip,
      el("label", { class: "col", style: { gap: "3px" } }, el("span", { class: "ak-cs-label" }, "分组 / 集数 / 批次"), grpIn),
      fileNameBlock,
      varFields,
      el("label", { class: "col", style: { gap: "3px" } }, el("span", { class: "ak-cs-label" }, sheet.template ? "本行补充提示词（选填）" : "主题 / 提示词"), promptIn),
      sheet.template ? el("div", { class: "pc-sh-rendered-box" },
        el("small", { class: "muted" }, "模板实时渲染结果："),
        el("div", null, resolveRowPrompt(row, sheet) || "（请填写变量）")
      ) : null,
      el("label", { class: "col", style: { gap: "3px" } }, el("span", { class: "ak-cs-label" }, "画面文案（选填）"), copyIn),
      el("div", { class: "col", style: { gap: "8px" } },
        el("div", { class: "col", style: { gap: "4px" } }, el("span", { class: "ak-cs-label" }, "覆盖画风"), stylePickerCard),
        el("div", { class: "col", style: { gap: "4px" } }, el("span", { class: "ak-cs-label" }, "覆盖图型"), layoutPickerCard),
        el("label", { class: "col", style: { gap: "3px" } }, el("span", { class: "ak-cs-label" }, "覆盖比例"), ratioSel)
      ),
      refsBox,
    ].filter(Boolean));

    requestAnimationFrame(() => {
      if (promptIn.isConnected) autoGrowTextarea(promptIn, 180, 460);
      if (copyIn.isConnected) autoGrowTextarea(copyIn, 64, 180);
    });
  };

  const renderAll = () => {
    renderTopbar();
    renderHud();
    renderTemplateBar();
    renderFilterBar();
    renderBulkBar();
    renderStage();
    renderInspector();
  };

  // Support direct Ctrl+V multi-row paste when not focused inside an input/textarea
  const onPaste = (e) => {
    const tag = document.activeElement?.tagName;
    if (tag === "INPUT" || tag === "TEXTAREA") return;
    const text = e.clipboardData?.getData("text/plain") || "";
    if (!text.includes("\n") && !text.includes("\t")) return;
    e.preventDefault();
    const parsed = parseDelimitedTable(text, 2001);
    if (!parsed.rows.length) return;
    const hasH = looksLikeHeaderRow(parsed.rows);
    const hdrs = hasH ? parsed.rows[0].map((c, i) => c || `列${i + 1}`) : parsed.rows[0].map((_, i) => `列${i + 1}`);
    const built = buildSheetRowsFromGrid(parsed.rows, { hasHeader: hasH, headers: hdrs, mapping: guessColumnMapping(hdrs) });
    if (!built.rows.length) return;
    const added = built.rows.map((r) => createSheetRow(r));
    if (sheet.rows.length === 1 && !sheet.rows[0].prompt && !sheet.rows[0].text) sheet.rows = added;
    else sheet.rows = [...sheet.rows, ...added];
    for (const vc of built.varColumns) {
      if (!sheet.varColumns.includes(vc)) sheet.varColumns.push(vc);
    }
    if (built.varColumns.length) showTemplateBar = true;
    notifyEdit();
    renderAll();
    inkFeedback(`已追加 ${added.length} 行`);
  };

  // Keyboard shortcuts for Review Wall
  const onKeyDown = (e) => {
    if (viewMode !== "review") return;
    const tag = document.activeElement?.tagName;
    if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") return;
    const filtered = getFilteredRows();
    if (!filtered.length) return;
    const curIdx = Math.max(0, filtered.findIndex((r) => r.id === activeRowId));
    const curRow = filtered[curIdx];
    if (e.key === "ArrowRight") {
      e.preventDefault();
      activeRowId = filtered[Math.min(filtered.length - 1, curIdx + 1)].id;
      renderStage(); renderInspector();
    } else if (e.key === "ArrowLeft") {
      e.preventDefault();
      activeRowId = filtered[Math.max(0, curIdx - 1)].id;
      renderStage(); renderInspector();
    } else if (e.key === "1" && curRow) {
      e.preventDefault();
      curRow.starred = !curRow.starred;
      if (curRow.starred) curRow.needsRedraw = false;
      notifyEdit(); renderTopbar(); renderFilterBar(); renderStage(); renderInspector();
    } else if ((e.key === "r" || e.key === "R") && curRow) {
      e.preventDefault();
      curRow.needsRedraw = !curRow.needsRedraw;
      if (curRow.needsRedraw) curRow.starred = false;
      notifyEdit(); renderFilterBar(); renderStage(); renderInspector();
    } else if ((e.key === "e" || e.key === "E") && curRow) {
      e.preventDefault();
      inspector.querySelector(".pc-sh-insp-prompt")?.focus();
    }
  };

  root.addEventListener("paste", onPaste);
  window.addEventListener("keydown", onKeyDown);
  const unregSheetSave = registerSaveShortcut({
    id: "canvas-batch-sheet",
    element: root,
    priority: 30,
    when: () => !hasStackedModalOpen(),
    onSave: () => {
      notifyEdit();
      if (typeof onSave === "function") return onSave();
      inkFeedback("已同步保存", { tone: "seal" });
    },
  });

  renderAll();
  showModal(`${node.title || "出图参数"} · 批量数据表`, root, [], {
    className: "pc-sheet-modal",
    flush: true,
    hideHeader: true,
    hideFooter: true,
    onClose: () => {
      closeContextMenu();
      unregSheetSave();
      root.removeEventListener("paste", onPaste);
      window.removeEventListener("keydown", onKeyDown);
      unregisterSync?.();
      unregisterSync = null;
      onClosed?.();
    },
  });

  if (typeof registerJobSync === "function") {
    unregisterSync = registerJobSync((nextJob) => {
      curJob = nextJob;
      const changed = mergeJobSnapshotIntoSheet(node, nextJob);
      renderTopbar();
      renderHud();
      if (changed) {
        const tag = document.activeElement?.tagName;
        const isTyping = tag === "INPUT" || tag === "TEXTAREA";
        renderFilterBar();
        if (!isTyping) {
          renderStage();
          renderInspector();
        }
      }
    });
  }
}
