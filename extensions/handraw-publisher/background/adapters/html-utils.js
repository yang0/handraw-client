// Shared HTML/Markdown helpers, local media upload pipeline, and pure-JS MD5
// for multi-platform draft adapters (Zhihu / Baijiahao / Toutiao) (#595).

import { fetchJobMedia } from "../bridge.js";
import { fetchWithTimeout } from "../dnr.js";

export function escapeHtml(s) {
  return String(s || "")
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;");
}

function renderInlineMarkdown(text) {
  let s = escapeHtml(text);
  // Inline code first so underscores/asterisks inside code stay intact.
  const codeSlots = [];
  s = s.replace(/`([^`\n]+)`/g, (_m, code) => {
    const idx = codeSlots.length;
    codeSlots.push(`<code>${code}</code>`);
    return `\u0000CODE${idx}\u0000`;
  });
  // Inline images
  s = s.replace(/!\[([^\]]*)\]\(([^)\s]+)(?:\s+&quot;[^&]*&quot;)?\)/g, (_m, alt, url) => {
    return `<img src="${url}" alt="${alt}" />`;
  });
  // Links
  s = s.replace(/\[([^\]]+)\]\((https?:\/\/[^)\s]+)\)/g, '<a href="$2" target="_blank" rel="noopener noreferrer">$1</a>');
  // Bold + italic
  s = s.replace(/\*\*\*([^*]+)\*\*\*/g, "<strong><em>$1</em></strong>");
  s = s.replace(/\*\*([^*]+)\*\*/g, "<strong>$1</strong>");
  s = s.replace(/__([^_]+)__/g, "<strong>$1</strong>");
  s = s.replace(/\*([^*\n]+)\*/g, "<em>$1</em>");
  s = s.replace(/~~([^~]+)~~/g, "<del>$1</del>");
  // Restore code slots
  s = s.replace(/\u0000CODE(\d+)\u0000/g, (_m, i) => codeSlots[Number(i)] || "");
  return s;
}

function isTableSeparatorLine(line) {
  return /^\s*\|?\s*:?-{3,}:?\s*(\|\s*:?-{3,}:?\s*)+\|?\s*$/.test(line);
}

function splitTableCells(line) {
  return String(line || "")
    .trim()
    .replace(/^\|/, "")
    .replace(/\|$/, "")
    .split("|")
    .map((c) => c.trim());
}

/**
 * Converts Markdown into clean semantic HTML (no WeChat inline styles) suitable
 * for Zhihu, Baijiahao, and Toutiao editors. Preserves local://N image srcs.
 */
export function markdownToCleanHtml(md) {
  const lines = String(md || "").replace(/\r\n/g, "\n").split("\n");
  const out = [];
  let i = 0;

  while (i < lines.length) {
    const raw = lines[i];
    const trimmed = raw.trim();

    if (!trimmed) {
      i++;
      continue;
    }

    // Fenced code block
    const fenceMatch = trimmed.match(/^```([a-zA-Z0-9+#._-]*)/);
    if (fenceMatch) {
      const lang = fenceMatch[1] || "";
      const codeLines = [];
      i++;
      while (i < lines.length && !lines[i].trim().startsWith("```")) {
        codeLines.push(lines[i]);
        i++;
      }
      if (i < lines.length) i++;
      const langAttr = lang ? ` data-lang="${escapeHtml(lang)}" class="language-${escapeHtml(lang)}"` : "";
      out.push(`<pre${langAttr}><code>${escapeHtml(codeLines.join("\n"))}</code></pre>`);
      continue;
    }

    // Horizontal rule
    if (/^(?:---+|\*\*\*+|___+)$/.test(trimmed)) {
      out.push("<hr />");
      i++;
      continue;
    }

    // Headings (# title at top is usually redundant with article.title)
    const hMatch = trimmed.match(/^(#{1,6})\s+(.+)$/);
    if (hMatch) {
      const level = hMatch[1].length;
      const content = renderInlineMarkdown(hMatch[2].trim());
      if (level === 1 && out.length === 0) {
        i++;
        continue;
      }
      const tag = `h${Math.min(6, Math.max(2, level))}`;
      out.push(`<${tag}>${content}</${tag}>`);
      i++;
      continue;
    }

    // Standalone image line
    const soloImg = trimmed.match(/^!\[([^\]]*)\]\(([^)\s]+)(?:\s+"[^"]*")?\)$/);
    if (soloImg) {
      out.push(`<p><img src="${escapeHtml(soloImg[2].trim())}" alt="${escapeHtml(soloImg[1])}" /></p>`);
      i++;
      continue;
    }

    // Blockquote
    if (trimmed.startsWith(">")) {
      const qLines = [];
      while (i < lines.length && lines[i].trim().startsWith(">")) {
        qLines.push(lines[i].trim().replace(/^>\s?/, ""));
        i++;
      }
      const inner = qLines
        .filter((l) => l.length > 0)
        .map((l) => `<p>${renderInlineMarkdown(l)}</p>`)
        .join("");
      if (inner) out.push(`<blockquote>${inner}</blockquote>`);
      continue;
    }

    // Markdown Table
    if (trimmed.includes("|") && i + 1 < lines.length && isTableSeparatorLine(lines[i + 1])) {
      const headers = splitTableCells(trimmed);
      i += 2;
      const rows = [];
      while (i < lines.length && lines[i].trim() && lines[i].includes("|")) {
        rows.push(splitTableCells(lines[i]));
        i++;
      }
      const thead = `<thead><tr>${headers.map((h) => `<th>${renderInlineMarkdown(h)}</th>`).join("")}</tr></thead>`;
      const tbody = `<tbody>${rows
        .map((r) => `<tr>${r.map((c) => `<td>${renderInlineMarkdown(c)}</td>`).join("")}</tr>`)
        .join("")}</tbody>`;
      out.push(`<table>${thead}${tbody}</table>`);
      continue;
    }

    // Unordered list
    if (/^[-*+]\s+/.test(trimmed)) {
      const items = [];
      while (i < lines.length && /^[-*+]\s+/.test(lines[i].trim())) {
        items.push(`<li>${renderInlineMarkdown(lines[i].trim().replace(/^[-*+]\s+/, ""))}</li>`);
        i++;
      }
      out.push(`<ul>${items.join("")}</ul>`);
      continue;
    }

    // Ordered list
    if (/^\d+\.\s+/.test(trimmed)) {
      const items = [];
      while (i < lines.length && /^\d+\.\s+/.test(lines[i].trim())) {
        items.push(`<li>${renderInlineMarkdown(lines[i].trim().replace(/^\d+\.\s+/, ""))}</li>`);
        i++;
      }
      out.push(`<ol>${items.join("")}</ol>`);
      continue;
    }

    // Paragraph (collect contiguous plain lines)
    const pLines = [trimmed];
    i++;
    while (
      i < lines.length &&
      lines[i].trim() &&
      !/^(#{1,6}\s+|```|>|[-*+]\s+|\d+\.\s+|---+$|\*\*\*+$|___+$|!\[[^\]]*\]\([^)]+\)$)/.test(lines[i].trim()) &&
      !(lines[i].includes("|") && i + 1 < lines.length && isTableSeparatorLine(lines[i + 1]))
    ) {
      pLines.push(lines[i].trim());
      i++;
    }
    out.push(`<p>${renderInlineMarkdown(pLines.join("<br />"))}</p>`);
  }

  return out.join("\n");
}

/**
 * Produces clean HTML for Zhihu / Baijiahao / Toutiao from an article payload.
 */
export function prepareArticleHtml(article) {
  const md = String(article?.markdown || "").trim();
  if (md) {
    return markdownToCleanHtml(md);
  }
  const wx = String(article?.wechatHtml || "").trim();
  if (wx) {
    return wx;
  }
  const plain = String(article?.plainText || "").trim();
  if (!plain) return "";
  return plain
    .split(/\n{2,}/)
    .map((p) => p.trim())
    .filter(Boolean)
    .map((p) => `<p>${escapeHtml(p).replace(/\n/g, "<br />")}</p>`)
    .join("\n");
}

/**
 * Replaces all <img src="..."> (including local://N placeholders) in HTML by uploading
 * each unique image via uploadBlob (or uploadRemoteUrl when provided).
 * Also uploads the cover image if needed and returns { html, coverUploaded, uploadedCount }.
 */
export async function processArticleImages({
  html,
  jobId,
  mediaList = [],
  coverMediaIdx = null,
  uploadBlob,
  uploadRemoteUrl = null,
  skipPatterns = [],
  formatImgTag = null,
  onProgress = null,
}) {
  let content = String(html || "");
  const imgRegex = /<img\b[^>]*?\bsrc=["']([^"']+)["'][^>]*>/gi;
  const uniqueSrcs = [];
  const seen = new Set();

  let m;
  while ((m = imgRegex.exec(content)) !== null) {
    const src = String(m[1] || "").trim();
    if (!src || seen.has(src)) continue;
    if (skipPatterns.some((pat) => src.includes(pat))) continue;
    seen.add(src);
    uniqueSrcs.push(src);
  }

  // Ensure the matched cover media is uploaded even if not referenced inline in HTML (#598).
  const coverMedia = (typeof coverMediaIdx === "number" && coverMediaIdx >= 0
    ? mediaList.find((x) => x?.idx === coverMediaIdx)
    : null) || mediaList.find((x) => x?.role === "cover") || mediaList[0] || null;
  const coverPlaceholder = coverMedia ? (coverMedia.placeholder || `local://${coverMedia.idx}`) : "";
  if (coverPlaceholder && !seen.has(coverPlaceholder)) {
    seen.add(coverPlaceholder);
    uniqueSrcs.push(coverPlaceholder);
  }

  const uploadedMap = new Map();
  const total = uniqueSrcs.length;

  for (let i = 0; i < total; i++) {
    const src = uniqueSrcs[i];
    if (onProgress) onProgress(i + 1, total, src);

    const localMatch = src.match(/^local:\/\/(\d+)$/);
    let uploaded = null;
    if (localMatch) {
      const idx = Number(localMatch[1]);
      const { blob, filename } = await fetchJobMedia(jobId, idx);
      uploaded = await uploadBlob(blob, filename || `image_${idx}.png`);
    } else if (/^data:image\//i.test(src)) {
      const resp = await fetch(src);
      const blob = await resp.blob();
      uploaded = await uploadBlob(blob, `image_${i}.png`);
    } else if (/^https?:\/\//i.test(src)) {
      if (typeof uploadRemoteUrl === "function") {
        try {
          uploaded = await uploadRemoteUrl(src);
        } catch {
          uploaded = null;
        }
      }
      if (!uploaded) {
        const resp = await fetchWithTimeout(src, { method: "GET", credentials: "omit" }, 25000);
        if (!resp.ok) throw new Error(`下载正文外链图片失败（HTTP ${resp.status}）：${src}`);
        const blob = await resp.blob();
        uploaded = await uploadBlob(blob, `image_${i}.jpg`);
      }
    }

    if (uploaded?.url) {
      uploadedMap.set(src, uploaded);
    }
  }

  // Replace img tags in HTML
  content = content.replace(/<img\b[^>]*?\bsrc=["']([^"']+)["'][^>]*>/gi, (fullTag, src) => {
    const hit = uploadedMap.get(String(src || "").trim());
    if (!hit?.url) return fullTag;
    if (typeof formatImgTag === "function") {
      return formatImgTag(fullTag, hit);
    }
    return fullTag.replace(/\bsrc=["'][^"']+["']/i, `src="${escapeHtml(hit.url)}"`);
  });

  // Also replace any stray raw local://N tokens outside <img> if present.
  for (const [src, hit] of uploadedMap.entries()) {
    if (src.startsWith("local://") && content.includes(src)) {
      content = content.split(src).join(hit.url);
    }
  }

  const coverUploaded = coverPlaceholder ? (uploadedMap.get(coverPlaceholder) || null) : (uploadedMap.values().next().value || null);
  return {
    html: content,
    coverUploaded,
    uploadedCount: uploadedMap.size,
  };
}

/**
 * Pure-JS RFC 1321 MD5 returning 32-char lowercase hex (zero dependencies for MV3 SW).
 */
export function md5Hex(input) {
  const bytes = input instanceof Uint8Array
    ? input
    : (input instanceof ArrayBuffer ? new Uint8Array(input) : new TextEncoder().encode(String(input || "")));

  const bitLen = bytes.length * 8;
  const padLen = ((bytes.length + 8) >> 6) * 64 + 64;
  const buf = new Uint8Array(padLen);
  buf.set(bytes);
  buf[bytes.length] = 0x80;
  const dv = new DataView(buf.buffer);
  dv.setUint32(padLen - 8, bitLen >>> 0, true);
  dv.setUint32(padLen - 4, Math.floor(bitLen / 0x100000000) >>> 0, true);

  let a0 = 0x67452301;
  let b0 = 0xefcdab89;
  let c0 = 0x98badcfe;
  let d0 = 0x10325476;

  const s = [
    7, 12, 17, 22, 7, 12, 17, 22, 7, 12, 17, 22, 7, 12, 17, 22,
    5, 9, 14, 20, 5, 9, 14, 20, 5, 9, 14, 20, 5, 9, 14, 20,
    4, 11, 16, 23, 4, 11, 16, 23, 4, 11, 16, 23, 4, 11, 16, 23,
    6, 10, 15, 21, 6, 10, 15, 21, 6, 10, 15, 21, 6, 10, 15, 21,
  ];
  const K = new Uint32Array(64);
  for (let i = 0; i < 64; i++) {
    K[i] = Math.floor(Math.abs(Math.sin(i + 1)) * 0x100000000) >>> 0;
  }

  for (let offset = 0; offset < padLen; offset += 64) {
    const M = new Uint32Array(16);
    for (let j = 0; j < 16; j++) {
      M[j] = dv.getUint32(offset + j * 4, true);
    }
    let A = a0;
    let B = b0;
    let C = c0;
    let D = d0;
    for (let i = 0; i < 64; i++) {
      let F = 0;
      let g = 0;
      if (i < 16) {
        F = (B & C) | (~B & D);
        g = i;
      } else if (i < 32) {
        F = (D & B) | (~D & C);
        g = (5 * i + 1) % 16;
      } else if (i < 48) {
        F = B ^ C ^ D;
        g = (3 * i + 5) % 16;
      } else {
        F = C ^ (B | ~D);
        g = (7 * i) % 16;
      }
      const sum = (A + F + K[i] + M[g]) >>> 0;
      A = D;
      D = C;
      C = B;
      const rot = (sum << s[i]) | (sum >>> (32 - s[i]));
      B = (B + rot) >>> 0;
    }
    a0 = (a0 + A) >>> 0;
    b0 = (b0 + B) >>> 0;
    c0 = (c0 + C) >>> 0;
    d0 = (d0 + D) >>> 0;
  }

  const out = new Uint8Array(16);
  const odv = new DataView(out.buffer);
  odv.setUint32(0, a0, true);
  odv.setUint32(4, b0, true);
  odv.setUint32(8, c0, true);
  odv.setUint32(12, d0, true);
  return Array.from(out, (b) => b.toString(16).padStart(2, "0")).join("");
}
