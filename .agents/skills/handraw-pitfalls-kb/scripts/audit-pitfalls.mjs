#!/usr/bin/env node
// Handraw High-Frequency Pitfalls Static Auditor (HP-001, HP-002, HP-003, HP-009)
// Usage: node --experimental-vm-modules .agents/skills/handraw-pitfalls-kb/scripts/audit-pitfalls.mjs [--fail-on-colormix] <file1> [file2 ...]
import fs from "fs";
import path from "path";
import vm from "vm";

const rawArgs = process.argv.slice(2);
let failOnColorMix = false;
const targets = [];
for (const a of rawArgs) {
  if (a === "--fail-on-colormix") {
    failOnColorMix = true;
  } else {
    targets.push(a);
  }
}

if (!targets.length) {
  console.error("Usage: node --experimental-vm-modules audit-pitfalls.mjs [--fail-on-colormix] <js-or-css-files...>");
  process.exit(2);
}

let errorCount = 0;
let warnCount = 0;
let colorMixWarnCount = 0;

function lineOf(src, index) {
  return src.slice(0, index).split(/\r?\n/).length;
}

const REGEX_PRECEDING_KEYWORDS = new Set([
  "return", "throw", "case", "delete", "void", "typeof",
  "in", "of", "instanceof", "new", "yield", "await", "else", "do",
]);

function isIdentStart(ch) {
  return (ch >= "a" && ch <= "z") || (ch >= "A" && ch <= "Z") || ch === "_" || ch === "$";
}

function isIdentPart(ch) {
  return isIdentStart(ch) || (ch >= "0" && ch <= "9");
}

function tryScanRegexEnd(src, slashIdx) {
  let i = slashIdx + 1;
  let inClass = false;
  while (i < src.length) {
    const ch = src[i];
    if (ch === "\n" || ch === "\r") return -1;
    if (ch === "\\") {
      i += 2;
      continue;
    }
    if (ch === "[") {
      inClass = true;
    } else if (ch === "]" && inClass) {
      inClass = false;
    } else if (ch === "/" && !inClass) {
      i++;
      while (i < src.length && /[a-z]/i.test(src[i])) i++;
      return i;
    }
    i++;
  }
  return -1;
}

// Replaces JS // single-line and /* */ block comments with spaces while
// preserving strings ('...', "...", `...${...}...` including http:// / https://),
// RegExp literals (/.../), and exact character offsets & newlines (#985).
function stripJSComments(src) {
  const out = [];
  const tplBraceStack = [];
  let braceDepth = 0;
  let prevKind = "start"; // "start" | "ident" | "keyword" | "num" | "str" | "regex" | "punct"
  let prevToken = "";
  let i = 0;

  function scanTemplateBody() {
    while (i < src.length) {
      const ch = src[i];
      if (ch === "\\") {
        out.push(ch);
        if (i + 1 < src.length) out.push(src[i + 1]);
        i += 2;
        continue;
      }
      if (ch === "`") {
        out.push(ch);
        i++;
        prevKind = "str";
        prevToken = "`";
        return;
      }
      if (ch === "$" && src[i + 1] === "{") {
        out.push("$", "{");
        i += 2;
        tplBraceStack.push(braceDepth);
        prevKind = "punct";
        prevToken = "${";
        return;
      }
      out.push(ch);
      i++;
    }
  }

  while (i < src.length) {
    const ch = src[i];
    const next = src[i + 1];

    // Single-line // comment
    if (ch === "/" && next === "/") {
      out.push(" ", " ");
      i += 2;
      while (i < src.length && src[i] !== "\n" && src[i] !== "\r") {
        out.push(" ");
        i++;
      }
      continue;
    }

    // Multi-line /* ... */ comment
    if (ch === "/" && next === "*") {
      out.push(" ", " ");
      i += 2;
      while (i < src.length) {
        if (src[i] === "*" && src[i + 1] === "/") {
          out.push(" ", " ");
          i += 2;
          break;
        }
        if (src[i] === "\n" || src[i] === "\r") {
          out.push(src[i]);
        } else {
          out.push(" ");
        }
        i++;
      }
      continue;
    }

    // Single or double quoted string
    if (ch === "'" || ch === '"') {
      const quote = ch;
      out.push(ch);
      i++;
      while (i < src.length) {
        const sc = src[i];
        if (sc === "\\") {
          out.push(sc);
          if (i + 1 < src.length) out.push(src[i + 1]);
          i += 2;
          continue;
        }
        out.push(sc);
        i++;
        if (sc === quote) break;
      }
      prevKind = "str";
      prevToken = quote;
      continue;
    }

    // Template literal
    if (ch === "`") {
      out.push(ch);
      i++;
      scanTemplateBody();
      continue;
    }

    // Resume template literal when closing `${ ... }`
    if (ch === "{") {
      braceDepth++;
      out.push(ch);
      i++;
      prevKind = "punct";
      prevToken = "{";
      continue;
    }
    if (ch === "}") {
      out.push(ch);
      i++;
      if (tplBraceStack.length > 0 && braceDepth === tplBraceStack[tplBraceStack.length - 1]) {
        tplBraceStack.pop();
        scanTemplateBody();
        continue;
      }
      if (braceDepth > 0) braceDepth--;
      prevKind = "punct";
      prevToken = "}";
      continue;
    }

    // RegExp literal vs division operator
    if (ch === "/") {
      const canStartRegex =
        prevKind === "start" ||
        prevKind === "keyword" ||
        (prevKind === "punct" && prevToken !== ")" && prevToken !== "]" && prevToken !== "++" && prevToken !== "--");
      if (canStartRegex) {
        const regEnd = tryScanRegexEnd(src, i);
        if (regEnd > i) {
          while (i < regEnd) {
            out.push(src[i]);
            i++;
          }
          prevKind = "regex";
          prevToken = "/";
          continue;
        }
      }
      out.push(ch);
      i++;
      prevKind = "punct";
      prevToken = "/";
      continue;
    }

    // Whitespace
    if (ch === " " || ch === "\t" || ch === "\n" || ch === "\r") {
      out.push(ch);
      i++;
      continue;
    }

    // Identifiers / keywords
    if (isIdentStart(ch)) {
      let start = i;
      while (i < src.length && isIdentPart(src[i])) {
        out.push(src[i]);
        i++;
      }
      const word = src.slice(start, i);
      prevKind = REGEX_PRECEDING_KEYWORDS.has(word) ? "keyword" : "ident";
      prevToken = word;
      continue;
    }

    // Numbers
    if (ch >= "0" && ch <= "9") {
      while (i < src.length && /[0-9a-fA-FxXoObB._n]/.test(src[i])) {
        out.push(src[i]);
        i++;
      }
      prevKind = "num";
      prevToken = "0";
      continue;
    }

    // Punctuation (track ++ / -- accurately)
    if ((ch === "+" && next === "+") || (ch === "-" && next === "-")) {
      out.push(ch, next);
      i += 2;
      prevKind = "punct";
      prevToken = ch + next;
      continue;
    }

    out.push(ch);
    i++;
    prevKind = "punct";
    prevToken = ch;
  }

  return out.join("");
}

function stripCSSComments(src) {
  const out = [];
  let i = 0;
  while (i < src.length) {
    const ch = src[i];
    if (ch === "/" && src[i + 1] === "*") {
      out.push(" ", " ");
      i += 2;
      while (i < src.length) {
        if (src[i] === "*" && src[i + 1] === "/") {
          out.push(" ", " ");
          i += 2;
          break;
        }
        out.push(src[i] === "\n" || src[i] === "\r" ? src[i] : " ");
        i++;
      }
      continue;
    }
    if (ch === "'" || ch === '"') {
      const q = ch;
      out.push(ch);
      i++;
      while (i < src.length) {
        const sc = src[i];
        if (sc === "\\") {
          out.push(sc);
          if (i + 1 < src.length) out.push(src[i + 1]);
          i += 2;
          continue;
        }
        out.push(sc);
        i++;
        if (sc === q) break;
      }
      continue;
    }
    out.push(ch);
    i++;
  }
  return out.join("");
}

function auditJS(file) {
  const rawSrc = fs.readFileSync(file, "utf8");

  // 1. HP-009: ESM parse check via vm.SourceTextModule on unmodified source
  try {
    new vm.SourceTextModule(rawSrc, { identifier: file });
  } catch (err) {
    console.error(`[ERROR][HP-009] ${file}: ESM syntax error -> ${err.message}`);
    errorCount++;
  }

  // Strip comments while preserving strings (including http:// / https://) and line numbers
  const src = stripJSComments(rawSrc);

  // 2. HP-009: WebKit 15 forbidden RegExp lookbehind (?<= or (?<!
  const lbRe = /\(\?<[=!]/g;
  let lb;
  while ((lb = lbRe.exec(src))) {
    console.error(`[ERROR][HP-009] ${file}:${lineOf(src, lb.index)}: RegExp lookbehind breaks macOS 12 WebKit 15`);
    errorCount++;
  }

  // 3. HP-002: Native DOM .append / .prepend / .replaceChildren passing top-level null/false/undefined
  const appRe = /\.(append|prepend|replaceChildren)\s*\(/g;
  let m;
  while ((m = appRe.exec(src))) {
    const prefix = src.slice(Math.max(0, m.index - 24), m.index);
    if (/\b(fd|form|formData|params|qs|sp|searchParams|headers)\s*$/i.test(prefix)) continue;
    let i = m.index + m[0].length;
    let depth = 1;
    let inStr = null;
    while (i < src.length && depth > 0) {
      const ch = src[i];
      if (inStr) {
        if (ch === "\\") { i += 2; continue; }
        if (ch === inStr) inStr = null;
      } else {
        if (ch === '"' || ch === "'" || ch === "`") inStr = ch;
        else if (ch === "(") depth++;
        else if (ch === ")") depth--;
      }
      i++;
    }
    const callBody = src.slice(m.index + m[0].length, i - 1);
    let argStart = 0, d = 0, str = null;
    const args = [];
    for (let j = 0; j < callBody.length; j++) {
      const ch = callBody[j];
      if (str) { if (ch === "\\") { j++; continue; } if (ch === str) str = null; continue; }
      if (ch === '"' || ch === "'" || ch === "`") { str = ch; continue; }
      if (ch === "(" || ch === "[" || ch === "{") d++;
      else if (ch === ")" || ch === "]" || ch === "}") d--;
      else if (ch === "," && d === 0) { args.push(callBody.slice(argStart, j).trim()); argStart = j + 1; }
    }
    args.push(callBody.slice(argStart).trim());
    for (const a of args) {
      if (!a || /^\.\.\./.test(a)) continue;
      let top = "", pd = 0, ps = null;
      for (let k = 0; k < a.length; k++) {
        const ch = a[k];
        if (ps) { if (ch === "\\") { k++; continue; } if (ch === ps) ps = null; continue; }
        if (ch === '"' || ch === "'" || ch === "`") { ps = ch; continue; }
        if (ch === "(" || ch === "[" || ch === "{") pd++;
        else if (ch === ")" || ch === "]" || ch === "}") pd--;
        else if (pd === 0) top += ch;
      }
      if (/(\?.*:\s*(null|undefined|false)\b|^\s*(null|undefined|false)\s*$)/.test(top)) {
        console.error(`[ERROR][HP-002] ${file}:${lineOf(src, m.index)}: native .${m[1]}() may render literal "null"/"false" -> ${a.slice(0, 90).replace(/\s+/g, " ")}`);
        errorCount++;
      }
    }
  }

  // 4. HP-001: Flag el("select", ...) for human review
  const selRe = /\bel\(\s*["']select["']/g;
  let sm;
  while ((sm = selRe.exec(src))) {
    console.warn(`[WARN][HP-001] ${file}:${lineOf(src, sm.index)}: <select> detected — confirm it holds <=8 fixed enum options, NOT a large/content dataset`);
    warnCount++;
  }

  // 5. HP-003: Flag href="#" without preventDefault or .focus() without preventScroll
  const hrefRe = /href\s*:\s*["']#["']/g;
  let hm;
  while ((hm = hrefRe.exec(src))) {
    console.warn(`[WARN][HP-003] ${file}:${lineOf(src, hm.index)}: href="#" detected — prefer <button type="button"> or ensure e.preventDefault() to prevent scroll-jump`);
    warnCount++;
  }
}

function auditCSS(file) {
  const rawSrc = fs.readFileSync(file, "utf8");
  const cleanSrc = stripCSSComments(rawSrc);
  const lines = cleanSrc.split(/\r?\n/);
  // HP-009: color-mix() should be preceded by a solid fallback declaration for the same property
  for (let i = 0; i < lines.length; i++) {
    const ln = lines[i];
    if (!ln.includes("color-mix(")) continue;
    const cm = ln.match(/^\s*([a-z-]+)\s*:\s*.*color-mix\(/i);
    if (!cm) continue;
    const prop = cm[1].toLowerCase();
    let prev = "";
    for (let p = i - 1; p >= 0; p--) {
      const cand = (lines[p] || "").trim();
      if (cand !== "") {
        prev = cand.toLowerCase();
        break;
      }
    }
    if (!prev.startsWith(prop + ":")) {
      const msg = `[WARN][HP-009] ${file}:${i + 1}: ${prop}: color-mix(...) without immediate preceding solid fallback for WebKit 15`;
      if (failOnColorMix) {
        console.error(msg.replace("[WARN]", "[ERROR]"));
        errorCount++;
      } else {
        console.warn(msg);
      }
      warnCount++;
      colorMixWarnCount++;
    }
  }
}

for (const raw of targets) {
  const file = path.resolve(raw);
  if (!fs.existsSync(file)) {
    console.error(`[ERROR] File not found: ${raw}`);
    errorCount++;
    continue;
  }
  if (file.endsWith(".js") || file.endsWith(".mjs")) auditJS(file);
  else if (file.endsWith(".css")) auditCSS(file);
}

console.log(`PITFALL_AUDIT_DONE: errors=${errorCount} warnings=${warnCount} colorMixWarnings=${colorMixWarnCount}`);
process.exit(errorCount > 0 ? 1 : 0);
