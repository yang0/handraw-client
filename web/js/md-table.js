// Shared GFM Markdown table parser for all AI chat & copilot renderers (#858).
// Pure JS (no DOM dependencies) so it works identically across agent-panel,
// article/character copilot, and asset architect, and is directly testable.

/**
 * Splits a single GFM table row into trimmed cells while respecting escaped
 * pipes (`\|`) and pipes inside inline backtick code spans (`` `a|b` ``).
 */
export function splitMdTableRow(rawLine) {
  let s = String(rawLine || "").trim();
  if (s.startsWith("|")) s = s.slice(1);
  if (s.endsWith("|") && !s.endsWith("\\|")) s = s.slice(0, -1);

  const cells = [];
  let cur = "";
  let inCode = false;
  for (let i = 0; i < s.length; i++) {
    const ch = s[i];
    if (ch === "\\" && i + 1 < s.length && s[i + 1] === "|" && !inCode) {
      cur += "|";
      i++;
      continue;
    }
    if (ch === "`") {
      inCode = !inCode;
      cur += ch;
      continue;
    }
    if (ch === "|" && !inCode) {
      cells.push(cur.trim());
      cur = "";
      continue;
    }
    cur += ch;
  }
  cells.push(cur.trim());
  return cells;
}

/**
 * Returns true if `line` is a valid GFM table delimiter row (`| --- | :---: | ---: |`).
 */
export function isMdTableSeparator(rawLine) {
  const s = String(rawLine || "").trim();
  if (!s || !s.includes("-")) return false;
  if (!s.includes("|")) return false;
  const cells = splitMdTableRow(s);
  if (cells.length === 0) return false;
  // Require at least 2 cells unless outer pipes were explicitly present.
  if (cells.length === 1 && !(s.startsWith("|") && s.endsWith("|"))) return false;
  return cells.every((c) => /^:?-{2,}:?$/.test(c));
}

export function parseMdTableAligns(sepLine) {
  return splitMdTableRow(sepLine).map((c) => {
    const left = c.startsWith(":");
    const right = c.endsWith(":");
    if (left && right) return "center";
    if (right) return "right";
    if (left) return "left";
    return "";
  });
}

function looksLikeTableRow(rawLine) {
  const s = String(rawLine || "").trim();
  if (!s || !s.includes("|")) return false;
  // Avoid mistaking blockquotes, headings, or code fences for table rows.
  if (/^(#{1,6}\s|>\s|```)/.test(s)) return false;
  return splitMdTableRow(s).length >= 2 || (s.startsWith("|") && s.endsWith("|"));
}

/**
 * Attempts to parse a GFM table starting at `lines[startIdx]`.
 * Tolerates a single stray blank line between header/separator or between
 * pipe-delimited rows (a common LLM formatting quirk).
 * Returns `{ headers, aligns, rows, nextIndex }` or `null`.
 */
export function consumeMdTable(lines, startIdx) {
  if (!Array.isArray(lines) || startIdx < 0 || startIdx >= lines.length) return null;
  const headerLine = String(lines[startIdx] || "").trim();
  if (!looksLikeTableRow(headerLine)) return null;

  let sepIdx = startIdx + 1;
  if (sepIdx < lines.length && !String(lines[sepIdx] || "").trim()) {
    // Allow 1 blank line only if next line is an explicit pipe separator
    if (sepIdx + 1 < lines.length && isMdTableSeparator(lines[sepIdx + 1])) {
      sepIdx++;
    }
  }
  if (sepIdx >= lines.length || !isMdTableSeparator(lines[sepIdx])) return null;

  const headers = splitMdTableRow(headerLine);
  const aligns = parseMdTableAligns(lines[sepIdx]);
  const colCount = Math.max(headers.length, aligns.length);
  while (headers.length < colCount) headers.push("");
  while (aligns.length < colCount) aligns.push("");

  const rows = [];
  let i = sepIdx + 1;
  while (i < lines.length) {
    const cur = String(lines[i] || "").trim();
    if (!cur) {
      // Tolerate 1 blank line between explicit `|...|` rows
      const next = i + 1 < lines.length ? String(lines[i + 1] || "").trim() : "";
      if (next.startsWith("|") && looksLikeTableRow(next) && !isMdTableSeparator(next)) {
        i++;
        continue;
      }
      break;
    }
    if (!looksLikeTableRow(cur) || isMdTableSeparator(cur)) break;
    const cells = splitMdTableRow(cur);
    const normalized = new Array(colCount);
    for (let c = 0; c < colCount; c++) {
      normalized[c] = c < cells.length ? cells[c] : "";
    }
    rows.push(normalized);
    i++;
  }

  return { headers, aligns, rows, nextIndex: i };
}
