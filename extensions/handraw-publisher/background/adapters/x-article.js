// X (Twitter) Articles 长文草稿箱适配器
// 打开真实 x.com/compose/articles 编辑器标签页，通过 MAIN world 原生上传封面、填充标题与正文、
// 并调用编辑器 React Fiber onFilesAdded 插入正文配图并精确定位，彻底避免 MV3 Service Worker 403 (#279, #296).
// 绝不点击发布按钮，仅保存至 X Articles 草稿箱。

import { fetchWithTimeout, getCookieValue } from "../dnr.js";
import { fetchJobMedia, blobToDataUrl } from "../bridge.js";

const BEARER_TOKEN =
  "AAAAAAAAAAAAAAAAAAAAANRILgAAAAAAnNwIzUejRCOuH5E6I8xnZz4puTs=1Zv7ttfk8LF81IUq16cHjhLTvJu4FA33AGWWjCpTnA";
const X_ARTICLES_URL = "https://x.com/compose/articles";
const X_MAX_IMAGE_BYTES = 4.8 * 1024 * 1024; // X 媒体硬上限 5 MB
const X_TARGET_IMAGE_BYTES = 850 * 1024; // 目标压缩体积 <= 850 KB，大幅加速代理上传 (#299)
const X_PASSTHROUGH_BYTES = 450 * 1024; // 小于 450 KB 的 JPG/PNG 直接透传免重编码
const X_PREP_CONCURRENCY = 4;

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function mapWithConcurrency(items, limit, worker) {
  const results = new Array(items.length);
  let cursor = 0;
  const runners = Array.from({ length: Math.min(limit, items.length) }, async () => {
    while (true) {
      const idx = cursor++;
      if (idx >= items.length) break;
      results[idx] = await worker(items[idx], idx);
    }
  });
  await Promise.all(runners);
  return results;
}

export async function hasXSessionCookies() {
  const ct0 = (await getCookieValue("https://x.com", "ct0")) || (await getCookieValue("https://twitter.com", "ct0"));
  const authToken = (await getCookieValue("https://x.com", "auth_token")) || (await getCookieValue("https://twitter.com", "auth_token"));
  return Boolean(ct0 && authToken);
}

export async function checkXAuth() {
  try {
    const ct0 = (await getCookieValue("https://x.com", "ct0")) || (await getCookieValue("https://twitter.com", "ct0"));
    const authToken = (await getCookieValue("https://x.com", "auth_token")) || (await getCookieValue("https://twitter.com", "auth_token"));
    const ok = Boolean(ct0 && authToken);
    if (!ok) {
      return { platform: "x", isAuthenticated: false, loginUrl: "https://x.com/i/flow/login" };
    }
    let username = "X 账号（已登录）";
    let userId = "";
    let handle = "";
    let avatar = "";
    let profileUrl = "";
    try {
      const resp = await fetchWithTimeout(
        "https://api.x.com/1.1/account/verify_credentials.json",
        {
          method: "GET",
          credentials: "include",
          headers: {
            authorization: `Bearer ${BEARER_TOKEN}`,
            "x-csrf-token": ct0,
            "x-twitter-auth-type": "OAuth2Session",
            "x-twitter-active-user": "yes",
          },
        },
        10000
      );
      if (resp.ok) {
        const j = await resp.json();
        const screenName = String(j?.screen_name || "").trim();
        const displayName = String(j?.name || "").trim();
        userId = String(j?.id_str || screenName || "").trim();
        handle = screenName ? `@${screenName}` : "";
        username = displayName || (screenName ? `@${screenName}` : "X 账号（已登录）");
        avatar = String(j?.profile_image_url_https || "").trim().replace("_normal.", "_200x200.");
        profileUrl = screenName ? `https://x.com/${screenName}` : "";
      }
    } catch {
      // Cookie auth is still valid even if verify_credentials is blocked/rate-limited.
    }
    return {
      platform: "x",
      isAuthenticated: true,
      username,
      userId,
      handle,
      avatar,
      profileUrl,
      loginUrl: X_ARTICLES_URL,
    };
  } catch (err) {
    return {
      platform: "x",
      isAuthenticated: false,
      error: err?.message || "检查 X 登录态失败",
      loginUrl: "https://x.com/i/flow/login",
    };
  }
}

// Compress large Handraw PNGs / WebPs into crisp <=850 KB JPEGs inside the Service Worker
// so 10+ image X Articles upload 5-10x faster and avoid proxy upload timeouts (#296, #299).
export async function normalizeImageForX(blob, filename) {
  const mime = String(blob?.type || "").toLowerCase();
  const safeName = filename || "image.png";
  // Preserve animated GIFs under X's hard limit.
  if (mime === "image/gif" && blob.size <= X_MAX_IMAGE_BYTES) {
    return { blob, mime, filename: safeName };
  }
  // Small JPEG/PNG files don't need re-encoding overhead.
  if ((mime === "image/jpeg" || mime === "image/png") && blob.size <= X_PASSTHROUGH_BYTES) {
    return { blob, mime, filename: safeName };
  }
  if (typeof createImageBitmap !== "function" || typeof OffscreenCanvas === "undefined") {
    const fallbackMime = mime === "image/jpeg" || mime === "image/png" || mime === "image/gif" ? mime : "image/png";
    return { blob, mime: fallbackMime, filename: safeName };
  }
  const bitmap = await createImageBitmap(blob);
  try {
    const passes = [
      { maxDim: 2048, qualities: [0.88, 0.80, 0.72] },
      { maxDim: 1600, qualities: [0.80, 0.72] },
      { maxDim: 1280, qualities: [0.72, 0.62] },
    ];
    let bestBlob = null;
    const base = String(safeName).replace(/\.[^.]+$/, "");
    for (const pass of passes) {
      let w = bitmap.width;
      let h = bitmap.height;
      if (Math.max(w, h) > pass.maxDim) {
        const ratio = pass.maxDim / Math.max(w, h);
        w = Math.max(1, Math.round(w * ratio));
        h = Math.max(1, Math.round(h * ratio));
      }
      const canvas = new OffscreenCanvas(w, h);
      const ctx = canvas.getContext("2d");
      ctx.fillStyle = "#ffffff";
      ctx.fillRect(0, 0, w, h);
      ctx.drawImage(bitmap, 0, 0, w, h);
      for (const q of pass.qualities) {
        const out = await canvas.convertToBlob({ type: "image/jpeg", quality: q });
        if (!bestBlob || out.size < bestBlob.size) bestBlob = out;
        if (out.size <= X_TARGET_IMAGE_BYTES) {
          // If input was already a JPEG smaller than our re-encode and under max limit, keep original.
          if (mime === "image/jpeg" && blob.size <= out.size && blob.size <= X_MAX_IMAGE_BYTES) {
            return { blob, mime, filename: safeName };
          }
          return { blob: out, mime: "image/jpeg", filename: `${base}.jpg` };
        }
      }
    }
    if (bestBlob && bestBlob.size <= X_MAX_IMAGE_BYTES) {
      if (mime === "image/jpeg" && blob.size <= bestBlob.size && blob.size <= X_MAX_IMAGE_BYTES) {
        return { blob, mime, filename: safeName };
      }
      return { blob: bestBlob, mime: "image/jpeg", filename: `${base}.jpg` };
    }
    if (bestBlob) {
      return { blob: bestBlob, mime: "image/jpeg", filename: `${base}.jpg` };
    }
  } finally {
    try { bitmap.close(); } catch {}
  }
  const fallbackMime = mime === "image/jpeg" || mime === "image/png" || mime === "image/gif" ? mime : "image/png";
  return { blob, mime: fallbackMime, filename: safeName };
}

function escapeHtml(s) {
  return String(s || "")
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;");
}

function formatInlineMarkdown(raw) {
  let out = escapeHtml(raw);
  out = out.replace(/\*\*([^*]+)\*\*/g, "<strong>$1</strong>");
  out = out.replace(/`([^`]+)`/g, "<code>$1</code>");
  out = out.replace(/\*([^*]+)\*/g, "<em>$1</em>");
  return out;
}

function isMarkdownTableSeparatorLine(rawLine) {
  const s = String(rawLine || "").trim();
  if (!s.includes("|") && !s.includes("-")) return false;
  const hasEdgePipe = s.startsWith("|") || s.endsWith("|");
  const stripped = s.replace(/^\|/, "").replace(/\|$/, "");
  const cells = stripped.split("|").map((c) => c.trim());
  if (cells.length === 0) return false;
  if (cells.length === 1 && !hasEdgePipe) return false;
  return cells.every((c) => /^:?-{2,}:?$/.test(c));
}

function normalizeMarkdownTableRow(rawLine) {
  const s = String(rawLine || "").trim();
  const withStart = s.startsWith("|") ? s : `| ${s}`;
  return withStart.endsWith("|") ? withStart : `${withStart} |`;
}

function parseMarkdownTableCells(rawLine) {
  let s = String(rawLine || "").trim();
  if (s.startsWith("|")) s = s.slice(1);
  if (s.endsWith("|")) s = s.slice(0, -1);
  return s.split("|").map((c) => c.trim());
}

function markdownTableRowsToHtml(tableRows) {
  if (!Array.isArray(tableRows) || tableRows.length < 2) return "";
  const headerCells = parseMarkdownTableCells(tableRows[0]);
  const bodyRows = tableRows.slice(2).map(parseMarkdownTableCells);
  const thead = `<thead><tr>${headerCells.map((c) => `<th>${formatInlineMarkdown(c)}</th>`).join("")}</tr></thead>`;
  const tbody = bodyRows.length
    ? `<tbody>${bodyRows.map((row) => `<tr>${headerCells.map((_, idx) => `<td>${formatInlineMarkdown(row[idx] ?? "")}</td>`).join("")}</tr>`).join("")}</tbody>`
    : "";
  return `<table>${thead}${tbody}</table>`;
}

// Convert Markdown into clean HTML for X Articles paste (Lexical native or Draft.js fallback).
// Inline images use placeholder paragraphs so each uploaded image can be placed at its exact slot.
// On Lexical editors (options.nativeLexical), dividers and tables emit native <hr> and <table> HTML (#755).
export function markdownToXArticleHtml(markdown, inlineItems, tableItems = null, options = {}) {
  const nativeLexical = Boolean(options?.nativeLexical);
  const byPlaceholder = new Map();
  const byFilename = new Map();
  for (const it of inlineItems || []) {
    if (it.origPlaceholder) byPlaceholder.set(it.origPlaceholder, it);
    if (it.origFilename) byFilename.set(it.origFilename, it);
    if (it.filename) byFilename.set(it.filename, it);
  }

  const lines = String(markdown || "").replace(/\r\n/g, "\n").split("\n");
  const blocks = [];
  const usedMarkers = new Set();
  let dividerCount = 0;
  let listType = ""; // ul | ol
  let listBuf = [];
  let inFence = false;

  const flushList = () => {
    if (!listType || listBuf.length === 0) return;
    blocks.push(`<${listType}>${listBuf.map((li) => `<li>${li}</li>`).join("")}</${listType}>`);
    listType = "";
    listBuf = [];
  };

  for (let i = 0; i < lines.length; i++) {
    const rawLine = lines[i];
    const line = rawLine.trim();
    if (/^```/.test(line)) {
      inFence = !inFence;
      flushList();
      blocks.push(`<p>${escapeHtml(rawLine)}</p>`);
      continue;
    }
    if (!line) {
      flushList();
      continue;
    }
    if (!inFence && line.includes("|") && i + 1 < lines.length && isMarkdownTableSeparatorLine(lines[i + 1])) {
      flushList();
      const tableRows = [normalizeMarkdownTableRow(lines[i]), normalizeMarkdownTableRow(lines[i + 1])];
      let j = i + 2;
      while (j < lines.length) {
        const bodyLine = lines[j].trim();
        if (!bodyLine || !bodyLine.includes("|")) break;
        tableRows.push(normalizeMarkdownTableRow(lines[j]));
        j += 1;
      }
      i = j - 1;
      if (nativeLexical) {
        const tblHtml = markdownTableRowsToHtml(tableRows);
        if (tblHtml) {
          blocks.push(tblHtml);
          continue;
        }
      }
      if (Array.isArray(tableItems)) {
        const marker = `HANDRAW_TABLE_${tableItems.length + 1}_SLOT`;
        tableItems.push({ marker, markdown: tableRows.join("\n") });
        blocks.push(`<p>${marker}</p>`);
        continue;
      }
      for (const r of tableRows) {
        blocks.push(`<p>${escapeHtml(r)}</p>`);
      }
      continue;
    }
    if (line.startsWith("# ")) {
      flushList();
      continue; // Title goes into dedicated Article Title box
    }
    if (/^(?:[-*_—]\s*){3,}$/.test(line)) {
      flushList();
      if (nativeLexical) {
        blocks.push("<hr>");
        continue;
      }
      dividerCount += 1;
      blocks.push(`<p>HANDRAW_DIVIDER_${dividerCount}_SLOT</p>`);
      continue;
    }
    const resolveInlineItem = (rawTarget) => {
      const target = String(rawTarget || "").trim();
      let matched = byPlaceholder.get(target) || null;
      if (!matched) {
        for (const [fname, item] of byFilename.entries()) {
          if (fname && target.includes(fname)) {
            matched = item;
            break;
          }
        }
      }
      return matched;
    };

    const emitMarkerFor = (matched) => {
      if (!matched) return;
      if (!usedMarkers.has(matched.marker)) {
        usedMarkers.add(matched.marker);
        blocks.push(`<p>${matched.marker}</p>`);
        return;
      }
      // Same image referenced multiple times in markdown -> assign a distinct marker & clone
      // so every HANDRAW_IMG_*_SLOT in the HTML has a unique 1-to-1 upload entry (#298).
      if (Array.isArray(inlineItems)) {
        const nextMarker = `HANDRAW_IMG_${inlineItems.length + 1}_SLOT`;
        inlineItems.push({ ...matched, marker: nextMarker });
        usedMarkers.add(nextMarker);
        blocks.push(`<p>${nextMarker}</p>`);
      }
    };

    const imgMatch = line.match(/^!\[([^\]]*)\]\(([^)]+)\)$/);
    if (imgMatch) {
      flushList();
      emitMarkerFor(resolveInlineItem(imgMatch[2]));
      continue;
    }
    if (/!\[[^\]]*\]\([^)]+\)/.test(line)) {
      flushList();
      const parts = line.split(/(!\[[^\]]*\]\([^)]+\))/g);
      for (const part of parts) {
        const p = part.trim();
        if (!p) continue;
        const m = p.match(/^!\[([^\]]*)\]\(([^)]+)\)$/);
        if (m) {
          emitMarkerFor(resolveInlineItem(m[2]));
        } else {
          blocks.push(`<p>${formatInlineMarkdown(p)}</p>`);
        }
      }
      continue;
    }
    if (line.startsWith("## ")) {
      flushList();
      blocks.push(`<h2>${formatInlineMarkdown(line.slice(3).trim())}</h2>`);
    } else if (line.startsWith("### ")) {
      flushList();
      blocks.push(`<h3>${formatInlineMarkdown(line.slice(4).trim())}</h3>`);
    } else if (line.startsWith("> ")) {
      flushList();
      blocks.push(`<blockquote>${formatInlineMarkdown(line.slice(2).trim())}</blockquote>`);
    } else if (/^[-*+]\s+/.test(line)) {
      if (listType !== "ul") flushList();
      listType = "ul";
      listBuf.push(formatInlineMarkdown(line.replace(/^[-*+]\s+/, "")));
    } else if (/^\d+\.\s+/.test(line)) {
      if (listType !== "ol") flushList();
      listType = "ol";
      listBuf.push(formatInlineMarkdown(line.replace(/^\d+\.\s+/, "")));
    } else {
      flushList();
      blocks.push(`<p>${formatInlineMarkdown(line)}</p>`);
    }
  }
  flushList();

  // Append any inline images that were not explicitly referenced in markdown.
  for (const it of inlineItems || []) {
    if (!usedMarkers.has(it.marker)) {
      blocks.push(`<p>${it.marker}</p>`);
    }
  }

  return blocks.join("") || "<p> </p>";
}

function waitForTabComplete(tabId, timeoutMs = 25000) {
  return new Promise((resolve, reject) => {
    let settled = false;
    const finish = (err) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      chrome.tabs.onUpdated.removeListener(listener);
      if (err) reject(err);
      else resolve();
    };
    const timer = setTimeout(() => {
      finish(new Error("打开 X Articles 页面超时"));
    }, timeoutMs);
    const listener = (id, info) => {
      if (id === tabId && info.status === "complete") {
        finish(null);
      }
    };
    chrome.tabs.onUpdated.addListener(listener);
    chrome.tabs.get(tabId).then((t) => {
      if (t?.status === "complete") finish(null);
    }).catch(() => {});
  });
}

async function execMain(tabId, func, args = []) {
  const results = await chrome.scripting.executeScript({
    target: { tabId },
    world: "MAIN",
    func,
    args,
  });
  return results?.[0]?.result;
}

async function waitUntil(fn, timeoutMs = 25000, stepMs = 400) {
  const deadline = Date.now() + timeoutMs;
  let last = null;
  while (Date.now() < deadline) {
    last = await fn();
    if (last) return last;
    await sleep(stepMs);
  }
  return last;
}

export async function publishXArticleDraft(jobId, article, overrides, reportProgress) {
  reportProgress("running", "正在检查 X 登录态…", 5);
  // Fast cookie check avoids blocking up to 10s on verify_credentials.json before opening editor (#300).
  const hasCookies = await hasXSessionCookies();
  if (!hasCookies) {
    throw new Error("未登录 X，请先在浏览器打开 x.com 登录后重试");
  }

  // 1. Fetch & compress cover and inline images in parallel inside the Service Worker (#299).
  const mediaList = Array.isArray(article.media) ? article.media : [];
  let preparedCount = 0;
  const preparedMedia = await mapWithConcurrency(mediaList, X_PREP_CONCURRENCY, async (m) => {
    const { blob: rawBlob, filename: rawName } = await fetchJobMedia(jobId, m.idx, m.filename, m.mime);
    const norm = await normalizeImageForX(rawBlob, rawName);
    const dataUrl = await blobToDataUrl(norm.blob);
    preparedCount += 1;
    const pct = 8 + Math.round((preparedCount / Math.max(1, mediaList.length)) * 22);
    reportProgress("running", `正在压缩准备配图 ${preparedCount}/${mediaList.length}…`, pct);
    return { m, norm, dataUrl };
  });

  const targetCoverIdx = typeof overrides?.coverMediaIdx === "number" ? overrides.coverMediaIdx : article.coverMediaIdx;
  let coverFile = null;
  const inlineItems = [];
  for (const { m, norm, dataUrl } of preparedMedia) {
    const isCover = m.idx === targetCoverIdx || (!coverFile && m.role === "cover" && !(typeof targetCoverIdx === "number" && targetCoverIdx >= 0));
    if (isCover) {
      coverFile = { dataUrl, filename: norm.filename, mime: norm.mime };
    } else if (m.role !== "cover") {
      inlineItems.push({
        marker: `HANDRAW_IMG_${inlineItems.length + 1}_SLOT`,
        origPlaceholder: m.placeholder || "",
        origFilename: m.filename || "",
        filename: norm.filename,
        mime: norm.mime,
        dataUrl,
      });
    }
  }

  // 2. Open real X Articles page in an active tab so all uploads run natively in x.com origin.
  reportProgress("running", "正在打开 X Articles 编辑器并新建草稿…", 35);
  const tab = await chrome.tabs.create({ url: X_ARTICLES_URL, active: true });
  await waitForTabComplete(tab.id, 30000);
  await sleep(500);

  const curTab = await chrome.tabs.get(tab.id);
  if (/\/i\/flow\/login|\/login/i.test(curTab.url || "")) {
    throw new Error("X 登录已失效，请在新标签页登录后重试");
  }

  // Click the "Create / 撰写" button to open a brand new draft editor (/compose/articles/edit/<id>).
  const clickedCreate = await waitUntil(async () => {
    return await execMain(tab.id, () => {
      if (/\/compose\/articles\/edit\/\d+/.test(location.href)) return true;
      const sels = [
        'button[aria-label="create"]',
        'button[aria-label="Create"]',
        'button[aria-label="撰写"]',
        'button[aria-label="写文章"]',
        '[data-testid="createArticle"]',
        '[data-testid="empty_state_button_text"]',
      ];
      for (const s of sels) {
        const el = document.querySelector(s);
        if (el) {
          el.click();
          return true;
        }
      }
      const fallback = [...document.querySelectorAll('button, a, [role="button"]')].find((node) => {
        const txt = `${node.getAttribute("aria-label") || ""} ${node.innerText || ""}`.trim();
        return /^(create|撰写|写文章|write)$/i.test(txt);
      });
      if (fallback) {
        fallback.click();
        return true;
      }
      return false;
    });
  }, 20000, 350);

  if (!clickedCreate) {
    throw new Error("未找到 X Articles 新建草稿按钮（请确认当前 X 账号已开通 X Premium 长文权限）");
  }

  // Wait for editor URL + title textarea to appear.
  const editorReady = await waitUntil(async () => {
    return await execMain(tab.id, () => {
      const titleBox = document.querySelector(
        'textarea[placeholder="添加标题"], textarea[placeholder="Add a title"], textarea[placeholder="タイトルを追加"], textarea[name="Article Title"]'
      );
      if (titleBox && /\/compose\/articles\/edit\/\d+/.test(location.href)) {
        return location.href;
      }
      return "";
    });
  }, 30000, 350);

  if (!editorReady) {
    throw new Error("等待 X Articles 编辑器加载超时，请查看打开的 X 标签页");
  }
  await sleep(350);

  // 3. Upload cover image natively via X's own cover fileInput (no Service Worker 403!).
  if (coverFile) {
    reportProgress("running", "正在上传 X 长文封面图…", 48);
    const coverRes = await execMain(
      tab.id,
      async (fileSpec) => {
        const sleepMs = (ms) => new Promise((r) => setTimeout(r, ms));
        const parts = String(fileSpec.dataUrl).split(",");
        const bin = atob(parts[1] || "");
        const bytes = new Uint8Array(bin.length);
        for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
        const file = new File([bytes], fileSpec.filename || "cover.jpg", { type: fileSpec.mime || "image/jpeg" });

        const input = document.querySelector('input[data-testid="fileInput"], input[type="file"][accept*="image"]');
        if (!input) return { ok: false, error: "未找到封面上传控件" };

        const dt = new DataTransfer();
        dt.items.add(file);
        input.files = dt.files;
        input.dispatchEvent(new Event("change", { bubbles: true }));

        // Wait for crop dialog "Apply / 应用" button and click it if shown.
        const deadline = Date.now() + 20000;
        let clickedApply = false;
        while (Date.now() < deadline) {
          const apply = document.querySelector('[data-testid="applyButton"]');
          if (apply && !apply.disabled) {
            apply.click();
            clickedApply = true;
            break;
          }
          await sleepMs(200);
        }
        if (clickedApply) {
          const closeDeadline = Date.now() + 15000;
          while (Date.now() < closeDeadline) {
            if (!document.querySelector('[role="dialog"][aria-modal="true"]')) break;
            await sleepMs(200);
          }
        }
        await sleepMs(350);
        return { ok: true, clickedApply };
      },
      [coverFile]
    );
    if (!coverRes?.ok) {
      throw new Error(`X 长文封面上传失败：${coverRes?.error || "未知错误"}`);
    }
  }

  // 4. Fill article title & paste formatted HTML body (supports both Lexical #755 and legacy Draft.js #434).
  reportProgress("running", "正在写入标题与正文内容…", 60);
  const title = String(overrides?.title || article.title || "Untitled Article").trim();
  const isLexicalEditor = Boolean(
    await execMain(tab.id, () => Boolean(document.querySelector('[data-lexical-editor="true"]'))).catch(() => false)
  );
  const tableItems = [];
  const bodyHtml = markdownToXArticleHtml(article.markdown || article.plainText || "", inlineItems, tableItems, {
    nativeLexical: isLexicalEditor,
  });
  const expectedFirstMarker = inlineItems[0]?.marker || tableItems[0]?.marker || "";

  await chrome.tabs.update(tab.id, { active: true }).catch(() => {});
  const textRes = await execMain(
    tab.id,
    async (titleText, htmlPayload, firstMarker) => {
      const sleepMs = (ms) => new Promise((r) => setTimeout(r, ms));
      const titleBox = document.querySelector(
        'textarea[placeholder="添加标题"], textarea[placeholder="Add a title"], textarea[placeholder="タイトルを追加"], textarea[name="Article Title"]'
      );
      if (!titleBox) return { ok: false, error: "未找到标题输入框" };

      titleBox.focus();
      const nativeSetter = Object.getOwnPropertyDescriptor(window.HTMLTextAreaElement.prototype, "value")?.set;
      if (nativeSetter) {
        nativeSetter.call(titleBox, titleText);
      } else {
        titleBox.value = titleText;
      }
      titleBox.dispatchEvent(new Event("input", { bubbles: true }));
      titleBox.dispatchEvent(new Event("change", { bubbles: true }));
      await sleepMs(250);

      const findEditor = () =>
        document.querySelector('[data-lexical-editor="true"]') ||
        document.querySelector('[data-testid="composer"][contenteditable="true"]') ||
        document.querySelector('.DraftEditor-editorContainer [contenteditable="true"]') ||
        [...document.querySelectorAll('[contenteditable="true"]')].at(-1);
      const findDraftNode = (ed) => {
        if (!ed) return null;
        const fk = Object.keys(ed).find((k) => k.startsWith("__reactFiber$") || k.startsWith("__reactInternalInstance$"));
        if (!fk) return null;
        let f = ed[fk];
        for (let d = 0; d < 100 && f; d++) {
          const sn = f.stateNode;
          if (sn?.props?.editorState && typeof sn.props.onChange === "function") return sn;
          f = f.return;
        }
        return null;
      };
      const getDraftPlainText = (ed) => {
        if (ed?.__lexicalEditor) {
          return String(ed.innerText || "");
        }
        const dn = findDraftNode(ed);
        if (dn?.props?.editorState) {
          try {
            return String(dn.props.editorState.getCurrentContent().getPlainText("\n") || "");
          } catch {}
        }
        return String(ed?.innerText || "");
      };
      const focusEditorCaret = (ed) => {
        if (!ed) return;
        const firstBlk = ed.querySelector('[data-block="true"], p, h1, h2, h3') || ed;
        firstBlk.click?.();
        ed.click?.();
        ed.focus?.();
        try {
          const range = document.createRange();
          range.selectNodeContents(firstBlk);
          range.collapse(true);
          const sel = window.getSelection();
          sel.removeAllRanges();
          sel.addRange(range);
          document.dispatchEvent(new Event("selectionchange", { bubbles: true }));
        } catch {}
        if (ed.__lexicalEditor) return;
        const dn = findDraftNode(ed);
        if (dn?.props?.editorState) {
          try {
            const es = dn.props.editorState;
            const EditorState = es.constructor;
            dn.props.onChange(EditorState.moveFocusToEnd(es));
          } catch {}
        }
      };

      const editor = findEditor();
      if (!editor) return { ok: false, error: "未找到正文编辑区" };

      const plainFallback = (() => {
        try {
          const tmp = document.createElement("div");
          tmp.innerHTML = htmlPayload;
          return tmp.innerText || tmp.textContent || "";
        } catch {
          return "";
        }
      })();
      const isHydrated = (ed) => {
        const pt = getDraftPlainText(ed).replace(/\s+/g, "");
        if (pt.length < 10) return false;
        if (firstMarker && !pt.includes(firstMarker)) return false;
        return true;
      };

      let pasted = false;
      for (let attempt = 1; attempt <= 3; attempt++) {
        const liveEd = findEditor() || editor;
        focusEditorCaret(liveEd);
        await sleepMs(180);

        const dt = new DataTransfer();
        dt.setData("text/html", htmlPayload);
        if (plainFallback) dt.setData("text/plain", plainFallback);
        liveEd.dispatchEvent(new ClipboardEvent("paste", { bubbles: true, cancelable: true, clipboardData: dt }));

        const pasteDeadline = Date.now() + 2500;
        while (Date.now() < pasteDeadline) {
          if (isHydrated(findEditor() || liveEd)) {
            pasted = true;
            break;
          }
          await sleepMs(150);
        }
        if (pasted) break;
        await sleepMs(350);
      }

      const finalText = getDraftPlainText(findEditor() || editor);
      if (!pasted && finalText.replace(/\s+/g, "").length < 10) {
        return { ok: false, error: "正文未能写入 X 编辑器（请保持 X 标签页在前台后重试）" };
      }
      return { ok: true, chars: finalText.length };
    },
    [title, bodyHtml, expectedFirstMarker]
  );

  if (!textRes?.ok) {
    throw new Error(`写入 X 长文标题/正文失败：${textRes?.error || "未知错误"}`);
  }

  // 5. Upload each inline image natively via Draft.js React Fiber onFilesAdded (with Insert-dialog fallback)
  // and place it at its exact marker without false-positive blob: wait loops (#298, #299).
  const placedMediaKeys = new Set();
  const uploadAndPlaceInline = async (item, knownKeys, useDialogFallback = false, existingMediaKey = "") => {
    return await execMain(
      tab.id,
      async (spec, knownList, preferDialog, preferredExistingKey) => {
        const sleepMs = (ms) => new Promise((r) => setTimeout(r, ms));
        const findEditor = () => {
          const lex = document.querySelector('[data-lexical-editor="true"]');
          if (lex) return lex;
          const sels =
            "[data-contents='true'] [contenteditable='true'], [contenteditable='true'][role='textbox'], [contenteditable='true'].public-DraftEditor-content, [contenteditable='true']";
          const all = [...document.querySelectorAll(sels)];
          return (
            all.find((n) => {
              const r = n.getBoundingClientRect();
              return r.width > 200 && r.height > 80;
            }) || all.at(-1)
          );
        };
        const findDraftNode = (editor) => {
          if (!editor) return null;
          const fk = Object.keys(editor).find((k) => k.startsWith("__reactFiber$") || k.startsWith("__reactInternalInstance$"));
          if (!fk) return null;
          let f = editor[fk];
          for (let d = 0; d < 100 && f; d++) {
            const sn = f.stateNode;
            if (sn?.props?.editorState && typeof sn.props.onChange === "function") return sn;
            f = f.return;
          }
          return null;
        };
        const getMediaKeys = (draftNode) => {
          if (!draftNode?.props?.editorState) return [];
          const keys = [];
          const cs = draftNode.props.editorState.getCurrentContent();
          cs.getBlockMap().forEach((block, key) => {
            if (block.getType() !== "atomic") return;
            let et = "";
            block.findEntityRanges(
              (c) => Boolean(c.getEntity()),
              (start) => {
                if (et) return;
                const ek = block.getCharacterList().get(start)?.getEntity?.();
                if (!ek) return;
                try { et = cs.getEntity(ek).getType() || ""; } catch {}
              }
            );
            if (et === "MEDIA" || et === "IMAGE") keys.push(key);
          });
          return keys;
        };
        const findMarkerBlockKey = (draftNode, marker) => {
          if (!draftNode?.props?.editorState) return null;
          const cs = draftNode.props.editorState.getCurrentContent();
          let exact = null;
          let partial = null;
          cs.getBlockMap().forEach((blk, key) => {
            if (blk.getType() === "atomic") return;
            const txt = (blk.getText() || "").replace(/\u200b/g, "").trim();
            if (txt === marker) exact = key;
            else if (!partial && txt.includes(marker)) partial = key;
          });
          return exact || partial;
        };
        const findNonAtomicAnchorKey = (bm) => {
          let lastNonAtomic = null;
          bm.forEach((blk, key) => {
            if (blk.getType() !== "atomic") lastNonAtomic = key;
          });
          return lastNonAtomic;
        };
        // Only check progressbars scoped inside the article body editor — NEVER check blob: URLs,
        // because X Articles keeps blob: src URLs on inserted images for the entire open session (#299).
        const hasEditorProgressbar = () => {
          const bars = [
            ...document.querySelectorAll(
              '.DraftEditor-editorContainer [role="progressbar"], [data-testid="composer"] [role="progressbar"]'
            ),
          ];
          return bars.some((el) => {
            const r = el.getBoundingClientRect();
            return r.width > 2 && r.height > 2;
          });
        };
        const isMediaBlockReadyInDom = (mediaKey) => {
          if (hasEditorProgressbar()) return false;
          const root =
            document.querySelector('.DraftEditor-editorContainer [data-contents="true"]') ||
            document.querySelector('.DraftEditor-editorContainer') ||
            document.querySelector('[data-testid="composer"]');
          if (!root) return true;
          const blockEl =
            root.querySelector(`[data-block="true"][data-offset-key^="${mediaKey}-"]`) ||
            root.querySelector(`[data-offset-key^="${mediaKey}-"]`)?.closest('[data-block="true"]');
          if (!blockEl) return false;
          if (blockEl.querySelector('[role="progressbar"]')) return false;
          const imgs = [...blockEl.querySelectorAll("img")];
          if (imgs.length === 0) return false;
          return imgs.every((im) => im.complete && im.naturalWidth > 0);
        };
        const findUploadErrorToast = () => {
          const nodes = [...document.querySelectorAll('[data-testid="toast"], [role="alert"]')];
          for (const n of nodes) {
            const r = n.getBoundingClientRect();
            if (r.width <= 0 || r.height <= 0) continue;
            const txt = (n.innerText || "").trim();
            if (/(upload.*fail|failed to upload|unable to.*upload|too large|media.*error|上传失败|无法上传|图片过大|超出限制)/i.test(txt)) {
              return txt.slice(0, 120);
            }
          }
          return "";
        };
        const clickVisibleApply = () => {
          const btns = [...document.querySelectorAll('[data-testid="applyButton"]')];
          for (const b of btns) {
            const r = b.getBoundingClientRect();
            if (!b.disabled && r.width > 8 && r.height > 8) {
              b.click();
              return true;
            }
          }
          return false;
        };
        const dismissInsertMediaDialogs = () => {
          let closed = false;
          const dialogs = [...document.querySelectorAll('[role="dialog"]')];
          for (const d of dialogs) {
            const r = d.getBoundingClientRect();
            if (r.width <= 10 || r.height <= 10) continue;
            // Never cancel an active crop dialog with an Apply button.
            const apply = d.querySelector('[data-testid="applyButton"]');
            if (apply && !apply.disabled) {
              apply.click();
              continue;
            }
            const txt = d.innerText || "";
            const isInsertModal =
              Boolean(d.querySelector('input[type="file"]')) ||
              /选择文件或将其拖至此处|Drop files here|each block can include|添加媒体|Insert media|上传媒体|媒体内容/i.test(txt);
            if (!isInsertModal) continue;
            const closeBtn =
              d.querySelector('[data-testid="app-bar-close"]') ||
              d.querySelector('button[aria-label="关闭"], button[aria-label="Close"], button[aria-label="閉じる"], button[aria-label="Cancel"], button[aria-label="取消"]');
            if (closeBtn) {
              closeBtn.click();
              closed = true;
            } else {
              d.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", code: "Escape", keyCode: 27, bubbles: true }));
              document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", code: "Escape", keyCode: 27, bubbles: true }));
              closed = true;
            }
          }
          return closed;
        };
        const selectMarkerInDom = (editor, marker, selectFull = false) => {
          const root =
            document.querySelector('.DraftEditor-editorContainer [data-contents="true"]') ||
            editor;
          if (!root) return false;
          const blocks = [...root.querySelectorAll('[data-block="true"], p, h1, h2, h3, h4, li, blockquote')];
          const target =
            blocks.find((b) => (b.innerText || "").replace(/\u200b/g, "").trim() === marker) ||
            blocks.find((b) => (b.innerText || "").includes(marker));
          if (!target) return false;
          const walker = document.createTreeWalker(target, NodeFilter.SHOW_TEXT);
          let node;
          while ((node = walker.nextNode())) {
            const idx = (node.textContent || "").indexOf(marker);
            if (idx !== -1) {
              target.scrollIntoView({ block: "center" });
              editor.focus?.();
              const range = document.createRange();
              range.setStart(node, idx);
              if (selectFull) range.setEnd(node, idx + marker.length);
              else range.collapse(true);
              const sel = window.getSelection();
              sel.removeAllRanges();
              sel.addRange(range);
              document.dispatchEvent(new Event("selectionchange", { bubbles: true }));
              return true;
            }
          }
          return false;
        };
        const isMediaEntityUploading = (draftNode, mediaKey) => {
          try {
            const cs = draftNode?.props?.editorState?.getCurrentContent?.();
            const blk = cs?.getBlockMap?.()?.get?.(mediaKey);
            if (!blk) return false;
            let uploading = false;
            blk.findEntityRanges(
              (c) => Boolean(c.getEntity()),
              (start) => {
                if (uploading) return;
                const ek = blk.getCharacterList().get(start)?.getEntity?.();
                if (!ek) return;
                const data = cs.getEntity(ek)?.getData?.() || {};
                if (
                  data.isUploading === true ||
                  data.uploading === true ||
                  data.status === "uploading" ||
                  (typeof data.progress === "number" && data.progress >= 0 && data.progress < 100)
                ) {
                  uploading = true;
                }
              }
            );
            return uploading;
          } catch {
            return false;
          }
        };
        const findOnFilesAdded = (editor) => {
          const fk = Object.keys(editor).find((k) => k.startsWith("__reactFiber$") || k.startsWith("__reactInternalInstance$"));
          if (!fk) return null;
          const walkChild = (node, depth) => {
            if (!node || depth > 8) return null;
            const props = node.memoizedProps || node.stateNode?.props;
            if (typeof props?.onFilesAdded === "function") return props.onFilesAdded;
            return walkChild(node.child, depth + 1) || walkChild(node.sibling, depth);
          };
          let f = editor[fk];
          for (let d = 0; d < 160 && f; d++) {
            const props = f.memoizedProps || f.stateNode?.props;
            if (typeof props?.onFilesAdded === "function") return props.onFilesAdded;
            const hit = walkChild(f.child, 0);
            if (hit) return hit;
            f = f.return;
          }
          return null;
        };
        const triggerInsertMediaDialog = async (file) => {
          const isVis = (el) => {
            if (!el) return false;
            const r = el.getBoundingClientRect();
            return r.width > 6 && r.height > 6;
          };
          const insertBtn =
            [...document.querySelectorAll('button[aria-label="添加媒体内容"], button[aria-label="Insert media"], button[aria-label="插入"]')].find(isVis) ||
            [...document.querySelectorAll('button, [role="button"]')].find((el) => isVis(el) && /^(Insert|插入|添加媒体内容)$/i.test((el.innerText || el.getAttribute("aria-label") || "").trim()));
          if (!insertBtn) return false;
          insertBtn.click();
          await sleepMs(250);
          const menuItem = [...document.querySelectorAll('[role="menuitem"]')].find(
            (el) => isVis(el) && /媒体|Media|Photos?|Images?|照片/i.test(el.innerText || "")
          );
          if (menuItem) {
            menuItem.click();
            await sleepMs(250);
          }
          const dialogDeadline = Date.now() + 4500;
          let dialog = null;
          while (Date.now() < dialogDeadline) {
            const dialogs = [...document.querySelectorAll('[role="dialog"]')].filter(
              (d) => isVis(d) && (d.querySelector('input[type="file"]') || /选择文件或将其拖至此处|Drop files here|each block can include/i.test(d.innerText || ""))
            );
            if (dialogs.length) {
              dialog = dialogs.at(-1);
              break;
            }
            await sleepMs(180);
          }
          if (!dialog) return false;
          const input = dialog.querySelector('input[type="file"]');
          if (input) {
            const dt = new DataTransfer();
            dt.items.add(file);
            input.files = dt.files;
            input.dispatchEvent(new Event("input", { bubbles: true }));
            input.dispatchEvent(new Event("change", { bubbles: true }));
          }
          const dropDt = new DataTransfer();
          dropDt.items.add(file);
          for (const evType of ["dragenter", "dragover", "drop"]) {
            dialog.dispatchEvent(new DragEvent(evType, { bubbles: true, cancelable: true, dataTransfer: dropDt }));
          }
          return true;
        };

        const editor = findEditor();
        if (!editor) return { ok: false, error: "未找到正文编辑器" };

        // ---- Lexical editor path (X Articles 2026+, #755) ----
        const getLexicalEditor = (ed) => {
          if (ed?.__lexicalEditor) return ed.__lexicalEditor;
          if (!ed) return null;
          const fk = Object.keys(ed).find((k) => k.startsWith("__reactFiber$") || k.startsWith("__reactInternalInstance$"));
          if (!fk) return null;
          let f = ed[fk];
          for (let d = 0; d < 20 && f; d++) {
            const mp = f.memoizedProps;
            if (mp?.editor && typeof mp.editor.getEditorState === "function") return mp.editor;
            f = f.return;
          }
          return null;
        };
        const findLexicalFbProps = (ed) => {
          if (!ed) return null;
          const fk = Object.keys(ed).find((k) => k.startsWith("__reactFiber$") || k.startsWith("__reactInternalInstance$"));
          if (!fk) return null;
          let f = ed[fk];
          for (let d = 0; d < 80 && f; d++) {
            const mp = f.memoizedProps;
            if (mp && typeof mp.onInsertMediaFiles === "function") return mp;
            f = f.return;
          }
          return null;
        };
        const getLexicalEmbeds = (lexEd) => {
          try {
            const children = lexEd.getEditorState().toJSON()?.root?.children || [];
            const out = [];
            for (const c of children) {
              if (c?.type !== "article-embed" || !c.embed) continue;
              const em = c.embed;
              const mediaId = String(em.mediaIds?.[0] || em.assets?.[0]?.mediaId || "");
              out.push({
                kind: String(em.kind || ""),
                mediaId,
                uploadId: String(em.uploadId || ""),
                previewUrl: String(em.previewUrl || em.assets?.[0]?.url || ""),
              });
            }
            return out;
          } catch {
            return [];
          }
        };
        const selectLexicalMarker = (ed, marker, selectFull = true) => {
          if (!ed) return false;
          const blocks = [...ed.querySelectorAll("p, h1, h2, h3, h4, li, blockquote, div")];
          const target =
            blocks.find((b) => (b.innerText || "").replace(/\u200b/g, "").trim() === marker) ||
            blocks.find((b) => b.children.length === 0 && (b.innerText || "").includes(marker)) ||
            blocks.find((b) => (b.innerText || "").includes(marker));
          if (!target) return false;
          const walker = document.createTreeWalker(target, NodeFilter.SHOW_TEXT);
          let node;
          while ((node = walker.nextNode())) {
            const idx = (node.textContent || "").indexOf(marker);
            if (idx !== -1) {
              target.scrollIntoView({ block: "center" });
              ed.focus?.();
              const range = document.createRange();
              range.setStart(node, idx);
              if (selectFull) range.setEnd(node, idx + marker.length);
              else range.collapse(true);
              const sel = window.getSelection();
              sel.removeAllRanges();
              sel.addRange(range);
              document.dispatchEvent(new Event("selectionchange", { bubbles: true }));
              return true;
            }
          }
          return false;
        };
        const lexEdInit = getLexicalEditor(editor);
        if (lexEdInit) {
          const liveHasMarker = () => {
            const live = findEditor() || editor;
            return String(live?.innerText || "").includes(spec.marker);
          };
          if (!liveHasMarker()) {
            return { ok: true, alreadyReplaced: true };
          }
          const knownSet = new Set(knownList || []);
          const currentEmbeds = getLexicalEmbeds(lexEdInit);
          let newMediaId = "";
          if (preferredExistingKey && currentEmbeds.some((e) => e.kind === "media" && e.mediaId === preferredExistingKey)) {
            newMediaId = preferredExistingKey;
          } else {
            const orphan = currentEmbeds.find((e) => e.kind === "media" && e.mediaId && !knownSet.has(e.mediaId));
            if (orphan) newMediaId = orphan.mediaId;
          }

          if (!newMediaId) {
            const beforeMediaIds = new Set(currentEmbeds.filter((e) => e.mediaId).map((e) => e.mediaId));
            const beforeUploadIds = new Set(currentEmbeds.filter((e) => e.uploadId).map((e) => e.uploadId));
            const parts = String(spec.dataUrl).split(",");
            const bin = atob(parts[1] || "");
            const bytes = new Uint8Array(bin.length);
            for (let j = 0; j < bin.length; j++) bytes[j] = bin.charCodeAt(j);
            const file = new File([bytes], spec.filename || "inline.jpg", { type: spec.mime || "image/jpeg" });

            selectLexicalMarker(editor, spec.marker, true);
            await sleepMs(120);

            const fbProps = findLexicalFbProps(findEditor() || editor);
            if (!preferDialog && fbProps?.onInsertMediaFiles) {
              fbProps.onInsertMediaFiles([file]);
            } else {
              const triggered = await triggerInsertMediaDialog(file);
              if (!triggered) {
                if (fbProps?.onInsertMediaFiles) {
                  fbProps.onInsertMediaFiles([file]);
                } else {
                  return { ok: false, error: "未找到 Lexical 图片上传回调或插入媒体按钮" };
                }
              }
            }

            let seenUploadId = "";
            let vanishCount = 0;
            let toastSeenAt = 0;
            const deadline = Date.now() + 45000;
            while (Date.now() < deadline) {
              await sleepMs(250);
              clickVisibleApply();
              const liveEd = findEditor() || editor;
              const liveLex = getLexicalEditor(liveEd) || lexEdInit;
              const embeds = getLexicalEmbeds(liveLex);
              const done = embeds.find((e) => e.kind === "media" && e.mediaId && !beforeMediaIds.has(e.mediaId));
              if (done) {
                newMediaId = done.mediaId;
                break;
              }
              const uploading = embeds.find((e) => e.kind === "mediaUpload" && e.uploadId && !beforeUploadIds.has(e.uploadId));
              if (uploading) {
                seenUploadId = uploading.uploadId;
                vanishCount = 0;
              } else if (seenUploadId) {
                vanishCount += 1;
                if (vanishCount >= 4) {
                  const errTxt = findUploadErrorToast();
                  return { ok: false, error: errTxt ? `X 拒绝上传配图 ${spec.filename}：${errTxt}` : `配图 ${spec.filename} 上传被 X 取消或失败` };
                }
              }
              const errToast = findUploadErrorToast();
              if (errToast) {
                if (!toastSeenAt) toastSeenAt = Date.now();
                else if (Date.now() - toastSeenAt > 1200) {
                  return { ok: false, error: `X 拒绝上传配图 ${spec.filename}：${errToast}` };
                }
              } else {
                toastSeenAt = 0;
              }
            }
            if (!newMediaId) {
              return { ok: false, error: `等待配图 ${spec.filename} 上传完成超时` };
            }
          }

          dismissInsertMediaDialogs();
          await sleepMs(250);

          // Delete marker if it somehow survived (e.g. partial text or preferredExistingKey reuse).
          let stillPresent = liveHasMarker();
          if (stillPresent) {
            const liveEd = findEditor() || editor;
            if (selectLexicalMarker(liveEd, spec.marker, true)) {
              try {
                if (!document.execCommand("delete", false)) {
                  document.execCommand("insertText", false, "");
                }
              } catch {}
              await sleepMs(250);
              stillPresent = liveHasMarker();
            }
          }
          return {
            ok: !stillPresent,
            mediaKey: newMediaId,
            replacedMarker: !stillPresent,
            error: stillPresent ? `占位符 ${spec.marker} 未被替换` : "",
          };
        }

        // ---- Legacy Draft.js editor path ----
        let draftNode = findDraftNode(editor);
        const onFilesAdded = findOnFilesAdded(editor);
        if (!draftNode) {
          return { ok: false, error: "未找到 Draft.js 或 Lexical 编辑器实例" };
        }
        if (!preferDialog && !onFilesAdded) {
          return { ok: false, error: "未找到编辑器图片上传钩子" };
        }

        // Brief scoped wait only if an active editor upload spinner is actually visible.
        const preDeadline = Date.now() + 4000;
        while (Date.now() < preDeadline && hasEditorProgressbar()) {
          await sleepMs(200);
        }

        const initialMarkerKey = findMarkerBlockKey(draftNode, spec.marker);
        if (!initialMarkerKey) {
          return { ok: true, alreadyReplaced: true };
        }

        // Reuse preferredExistingKey (recovery pass when X reverted marker removal) or an orphan
        // late-arriving MEDIA block if a previous attempt timed out right before X finished.
        const knownSet = new Set(knownList || []);
        const currentMediaKeys = getMediaKeys(draftNode);
        let newMediaKey = "";
        if (preferredExistingKey && currentMediaKeys.includes(preferredExistingKey)) {
          newMediaKey = preferredExistingKey;
        } else {
          newMediaKey = currentMediaKeys.find((k) => !knownSet.has(k)) || "";
        }

        if (!newMediaKey) {
          // Place both DOM selection and Draft.js selection onto the non-atomic marker block.
          selectMarkerInDom(editor, spec.marker);
          try {
            const es0 = draftNode.props.editorState;
            const EditorState = es0.constructor;
            const SelectionState = es0.getSelection().constructor;
            const sel0 = SelectionState.createEmpty(initialMarkerKey);
            draftNode.props.onChange(EditorState.forceSelection(es0, sel0));
            await sleepMs(80);
          } catch {}

          const beforeSet = new Set(getMediaKeys(findDraftNode(findEditor()) || draftNode));
          const parts = String(spec.dataUrl).split(",");
          const bin = atob(parts[1] || "");
          const bytes = new Uint8Array(bin.length);
          for (let j = 0; j < bin.length; j++) bytes[j] = bin.charCodeAt(j);
          const file = new File([bytes], spec.filename || "inline.jpg", { type: spec.mime || "image/jpeg" });

          if (preferDialog || !onFilesAdded) {
            const triggered = await triggerInsertMediaDialog(file);
            if (!triggered) {
              if (onFilesAdded) {
                editor.focus?.();
                onFilesAdded([file]);
              } else {
                return { ok: false, error: "无法打开 X 插入媒体对话框" };
              }
            }
          } else {
            editor.focus?.();
            onFilesAdded([file]);
          }

          // Poll every 200ms (up to 45s) re-querying fresh Draft.js fiber each tick.
          const deadline = Date.now() + 45000;
          let toastSeenAt = 0;
          let toastText = "";
          while (Date.now() < deadline) {
            clickVisibleApply();
            const liveDraft = findDraftNode(findEditor()) || draftNode;
            const curKeys = getMediaKeys(liveDraft);
            const added = curKeys.find((k) => !beforeSet.has(k));
            if (added) {
              newMediaKey = added;
              draftNode = liveDraft;
              break;
            }
            const errToast = findUploadErrorToast();
            if (errToast) {
              toastText = errToast;
              if (!toastSeenAt) toastSeenAt = Date.now();
              else if (Date.now() - toastSeenAt > 1200) {
                return { ok: false, error: `X 拒绝上传配图 ${spec.filename}：${toastText}` };
              }
            } else {
              toastSeenAt = 0;
            }
            await sleepMs(200);
          }
          if (!newMediaKey) {
            return { ok: false, error: `等待配图 ${spec.filename} 上传完成超时` };
          }
        }

        // Wait ONLY until THIS specific media block renders, has no editor progressbar,
        // and its Draft.js entity is not marked uploading (typically <600ms!).
        const readyDeadline = Date.now() + 12000;
        const softNoImgDeadline = Date.now() + 3500;
        while (Date.now() < readyDeadline) {
          clickVisibleApply();
          const liveDraft = findDraftNode(findEditor()) || draftNode;
          const entityBusy = isMediaEntityUploading(liveDraft, newMediaKey);
          if (!entityBusy && isMediaBlockReadyInDom(newMediaKey)) break;
          if (!entityBusy && !hasEditorProgressbar() && Date.now() > softNoImgDeadline) break;
          await sleepMs(200);
        }
        dismissInsertMediaDialogs();
        await sleepMs(550);

        // Re-read fresh Draft.js state, move newMediaKey onto markerKey's exact slot & clean the marker.
        draftNode = findDraftNode(findEditor()) || draftNode;
        const es = draftNode.props.editorState;
        const EditorState = es.constructor;
        const SelectionState = es.getSelection().constructor;
        const cs = es.getCurrentContent();
        const bm = cs.getBlockMap();
        const markerKey = findMarkerBlockKey(draftNode, spec.marker);
        if (!markerKey) {
          return { ok: true, mediaKey: newMediaKey, replacedMarker: true };
        }
        if (!bm.has(newMediaKey)) {
          return { ok: false, error: `配图块 ${newMediaKey} 在上传落稳后丢失` };
        }

        const markerBlk = bm.get(markerKey);
        const markerRawText = (markerBlk.getText() || "").replace(/\u200b/g, "");
        const leftoverText = markerRawText.split(spec.marker).join("").trim();
        const ordered = [];
        bm.forEach((_blk, key) => {
          if (key === markerKey) {
            ordered.push(newMediaKey);
            if (leftoverText) ordered.push(key);
          } else if (key !== newMediaKey) {
            ordered.push(key);
          }
        });
        let nextBm = bm.constructor();
        for (const k of ordered) {
          if (k === markerKey && leftoverText) {
            const orig = bm.get(k);
            const chars = orig.getCharacterList();
            const baseChar = chars.size > 0 ? chars.first() : null;
            const nextChars = baseChar
              ? chars.constructor(Array.from({ length: leftoverText.length }, () => baseChar))
              : chars.slice(0, leftoverText.length);
            nextBm = nextBm.set(k, orig.set("text", leftoverText).set("characterList", nextChars));
          } else {
            nextBm = nextBm.set(k, bm.get(k));
          }
        }
        const safeAnchor = findNonAtomicAnchorKey(nextBm) || ordered.at(-1);
        const sel = SelectionState.createEmpty(safeAnchor);
        const nextCs = cs.set("blockMap", nextBm).set("selectionBefore", sel).set("selectionAfter", sel);
        let nextEs = EditorState.push(es, nextCs, "remove-range");
        nextEs = EditorState.forceSelection(nextEs, sel);
        draftNode.props.onChange(nextEs);

        const verifyDeadline = Date.now() + 1200;
        let stillPresent = true;
        while (Date.now() < verifyDeadline) {
          await sleepMs(150);
          const freshDraft = findDraftNode(findEditor()) || draftNode;
          stillPresent = Boolean(findMarkerBlockKey(freshDraft, spec.marker));
          if (!stillPresent) break;
        }
        // DOM delete fallback if Draft.js ignored blockMap removal (e.g. first-block edge case).
        if (stillPresent) {
          const liveEd = findEditor();
          if (liveEd && selectMarkerInDom(liveEd, spec.marker, true)) {
            try {
              if (!document.execCommand("delete", false)) {
                document.execCommand("insertText", false, "");
              }
            } catch {}
            await sleepMs(350);
            const freshDraft = findDraftNode(findEditor()) || draftNode;
            stillPresent = Boolean(findMarkerBlockKey(freshDraft, spec.marker));
          }
        }
        return {
          ok: !stillPresent,
          mediaKey: newMediaKey,
          replacedMarker: !stillPresent,
          error: stillPresent ? `占位符 ${spec.marker} 未被替换` : "",
        };
      },
      [item, Array.from(knownKeys), useDialogFallback, existingMediaKey]
    );
  };

  for (let i = 0; i < inlineItems.length; i++) {
    const item = inlineItems[i];
    const pct = 64 + Math.round(((i + 0.5) / Math.max(1, inlineItems.length)) * 30);
    reportProgress("running", `正在插入正文配图 ${i + 1}/${inlineItems.length}…`, pct);

    let lastErr = "";
    let succeeded = false;
    for (let attempt = 1; attempt <= 3; attempt++) {
      const useDialogFallback = attempt === 3;
      const imgRes = await uploadAndPlaceInline(item, placedMediaKeys, useDialogFallback);
      if (imgRes?.ok) {
        if (imgRes.mediaKey) {
          placedMediaKeys.add(imgRes.mediaKey);
          item.placedMediaKey = imgRes.mediaKey;
        }
        succeeded = true;
        break;
      }
      lastErr = imgRes?.error || "未知错误";
      if (attempt < 3) {
        reportProgress(
          "running",
          `正在重试正文配图 ${i + 1}/${inlineItems.length}（第 ${attempt + 1} 次）…`,
          pct
        );
        await execMain(tab.id, () => {
          document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
        }).catch(() => {});
        await sleep(800);
      }
    }
    if (!succeeded) {
      throw new Error(`X 正文配图 ${i + 1} 上传失败：${lastErr}`);
    }
  }

  // Helper: convert one HANDRAW_DIVIDER_*_SLOT marker into a native X Articles divider (<div role="separator">) (#434).
  const insertOneNativeDivider = async (marker) => {
    for (let attempt = 1; attempt <= 2; attempt++) {
      const res = await execMain(
        tab.id,
        async (markerText) => {
          const sleepMs = (ms) => new Promise((r) => setTimeout(r, ms));
          const isVis = (el) => {
            if (!el) return false;
            const r = el.getBoundingClientRect();
            return r.width > 6 && r.height > 6;
          };
          const findEditor = () => {
            const sels =
              "[data-contents='true'] [contenteditable='true'], [contenteditable='true'][role='textbox'], [contenteditable='true'].public-DraftEditor-content, [contenteditable='true']";
            const all = [...document.querySelectorAll(sels)];
            return (
              all.find((n) => {
                const r = n.getBoundingClientRect();
                return r.width > 200 && r.height > 80;
              }) || all.at(-1)
            );
          };
          const findDraftNode = (editor) => {
            if (!editor) return null;
            const fk = Object.keys(editor).find((k) => k.startsWith("__reactFiber$") || k.startsWith("__reactInternalInstance$"));
            if (!fk) return null;
            let f = editor[fk];
            for (let d = 0; d < 100 && f; d++) {
              const sn = f.stateNode;
              if (sn?.props?.editorState && typeof sn.props.onChange === "function") return sn;
              f = f.return;
            }
            return null;
          };
          const getAllBlockKeys = (draftNode) => {
            if (!draftNode?.props?.editorState) return [];
            const keys = [];
            draftNode.props.editorState.getCurrentContent().getBlockMap().forEach((_blk, key) => {
              keys.push(key);
            });
            return keys;
          };
          const getSeparatorBlockKeys = () => {
            const root = document.querySelector('.DraftEditor-editorContainer [data-contents="true"]') || document;
            const keys = [];
            root.querySelectorAll('[role="separator"], hr').forEach((sep) => {
              const blk = sep.closest('[data-block="true"]');
              const off = blk?.getAttribute("data-offset-key") || "";
              const k = off.split("-")[0];
              if (k) keys.push(k);
            });
            return keys;
          };
          const findMarkerBlockKey = (draftNode, text) => {
            if (!draftNode?.props?.editorState) return null;
            let exact = null;
            let partial = null;
            draftNode.props.editorState.getCurrentContent().getBlockMap().forEach((blk, key) => {
              if (blk.getType() === "atomic") return;
              const t = (blk.getText() || "").replace(/\u200b/g, "").trim();
              if (t === text) exact = key;
              else if (!partial && t.includes(text)) partial = key;
            });
            return exact || partial;
          };
          const findNonAtomicAnchorKey = (bm) => {
            let lastNonAtomic = null;
            bm.forEach((blk, key) => {
              if (blk.getType() !== "atomic") lastNonAtomic = key;
            });
            return lastNonAtomic;
          };
          const selectMarkerInDom = (editor, text, selectFull = false) => {
            const root = document.querySelector('.DraftEditor-editorContainer [data-contents="true"]') || editor;
            if (!root) return false;
            const blocks = [...root.querySelectorAll('[data-block="true"], p, h1, h2, h3, h4, li, blockquote')];
            const target =
              blocks.find((b) => (b.innerText || "").replace(/\u200b/g, "").trim() === text) ||
              blocks.find((b) => (b.innerText || "").includes(text));
            if (!target) return false;
            const walker = document.createTreeWalker(target, NodeFilter.SHOW_TEXT);
            let node;
            while ((node = walker.nextNode())) {
              const idx = (node.textContent || "").indexOf(text);
              if (idx !== -1) {
                target.scrollIntoView({ block: "center" });
                editor.focus?.();
                const range = document.createRange();
                range.setStart(node, idx);
                if (selectFull) range.setEnd(node, idx + text.length);
                else range.collapse(true);
                const sel = window.getSelection();
                sel.removeAllRanges();
                sel.addRange(range);
                document.dispatchEvent(new Event("selectionchange", { bubbles: true }));
                return true;
              }
            }
            return false;
          };

          const editor = findEditor();
          if (!editor) return { ok: false };
          const lexDividerEd = editor.__lexicalEditor;
          if (lexDividerEd) {
            const findLexP = (ed, txt) => {
              const els = [...ed.querySelectorAll("p, h1, h2, h3, li, blockquote")];
              return els.find((b) => (b.innerText || "").replace(/\u200b/g, "").trim() === txt) ||
                els.find((b) => (b.innerText || "").includes(txt));
            };
            const targetP = findLexP(editor, markerText);
            if (!targetP) return { ok: true, alreadyReplaced: true };
            targetP.scrollIntoView({ block: "center" });
            editor.focus?.();
            const walker = document.createTreeWalker(targetP, NodeFilter.SHOW_TEXT);
            let tn;
            while ((tn = walker.nextNode())) {
              const idx = (tn.textContent || "").indexOf(markerText);
              if (idx !== -1) {
                const range = document.createRange();
                range.setStart(tn, idx);
                range.setEnd(tn, idx + markerText.length);
                const sel = window.getSelection();
                sel.removeAllRanges();
                sel.addRange(range);
                document.dispatchEvent(new Event("selectionchange", { bubbles: true }));
                break;
              }
            }
            await sleepMs(120);
            let hrOk = false;
            for (const [k] of (lexDividerEd._commands || new Map()).entries()) {
              if (k?.type === "INSERT_HORIZONTAL_RULE_COMMAND") {
                hrOk = Boolean(lexDividerEd.dispatchCommand(k, undefined));
                break;
              }
            }
            await sleepMs(200);
            if ((editor.innerText || "").includes(markerText)) {
              const tp2 = findLexP(editor, markerText);
              if (tp2) {
                const r = document.createRange();
                r.selectNodeContents(tp2);
                const s = window.getSelection();
                s.removeAllRanges();
                s.addRange(r);
                try { document.execCommand("delete", false); } catch {}
                await sleepMs(150);
              }
            }
            return { ok: hrOk || !(editor.innerText || "").includes(markerText), dividerKey: "lexical_hr" };
          }
          let draftNode = findDraftNode(editor);
          if (!editor || !draftNode) return { ok: false };
          const initialKey = findMarkerBlockKey(draftNode, markerText);
          if (!initialKey) return { ok: true, alreadyReplaced: true };

          // Close any lingering dropdown menu before focusing marker.
          if (document.querySelector('[role="menu"]')) {
            document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", code: "Escape", keyCode: 27, bubbles: true }));
            await sleepMs(120);
          }

          selectMarkerInDom(editor, markerText, false);
          try {
            const es0 = draftNode.props.editorState;
            const EditorState = es0.constructor;
            const SelectionState = es0.getSelection().constructor;
            draftNode.props.onChange(EditorState.forceSelection(es0, SelectionState.createEmpty(initialKey)));
            await sleepMs(100);
          } catch {}

          const liveBeforeDraft = findDraftNode(findEditor()) || draftNode;
          const beforeAllKeys = new Set(getAllBlockKeys(liveBeforeDraft));
          const beforeSepKeys = new Set(getSeparatorBlockKeys());
          const insertBtn =
            [...document.querySelectorAll('button[aria-label="添加媒体内容"], button[aria-label="Insert media"], button[aria-label="Insert"], button[aria-label="插入"]')].find(isVis) ||
            [...document.querySelectorAll('button, [role="button"]')].find((el) => isVis(el) && /^(Insert|插入|添加媒体内容)$/i.test((el.innerText || el.getAttribute("aria-label") || "").trim()));

          let newDividerKey = "";
          if (insertBtn) {
            insertBtn.click();
            const menuDeadline = Date.now() + 2500;
            let dividerItem = null;
            while (Date.now() < menuDeadline) {
              dividerItem = [...document.querySelectorAll('[role="menuitem"]')].find(
                (el) => isVis(el) && /^(分割线|分隔线|Divider|Horizontal\s*rule|区切り線)$/i.test((el.innerText || el.textContent || "").trim())
              );
              if (dividerItem) break;
              await sleepMs(100);
            }
            if (dividerItem) {
              dividerItem.click();
              const addDeadline = Date.now() + 3000;
              while (Date.now() < addDeadline) {
                const liveDraft = findDraftNode(findEditor()) || draftNode;
                const addedSep = getSeparatorBlockKeys().find((k) => !beforeSepKeys.has(k));
                if (addedSep) {
                  newDividerKey = addedSep;
                  draftNode = liveDraft;
                  break;
                }
                const liveBm = liveDraft?.props?.editorState?.getCurrentContent?.()?.getBlockMap?.();
                const addedBlock = getAllBlockKeys(liveDraft).find((k) => {
                  if (beforeAllKeys.has(k)) return false;
                  const bt = liveBm?.get?.(k)?.getType?.() || "";
                  return bt === "atomic" || bt === "divider" || bt === "separator";
                });
                if (addedBlock) {
                  newDividerKey = addedBlock;
                  draftNode = liveDraft;
                  break;
                }
                await sleepMs(100);
              }
            } else {
              document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", code: "Escape", keyCode: 27, bubbles: true }));
            }
          }

          if (!newDividerKey) {
            return { ok: false, dividerKey: "" };
          }

          draftNode = findDraftNode(findEditor()) || draftNode;
          const es = draftNode.props.editorState;
          const EditorState = es.constructor;
          const SelectionState = es.getSelection().constructor;
          const cs = es.getCurrentContent();
          const bm = cs.getBlockMap();
          const markerKey = findMarkerBlockKey(draftNode, markerText);
          if (!markerKey) return { ok: true, dividerKey: newDividerKey };
          if (!bm.has(newDividerKey)) return { ok: false, dividerKey: "" };

          const markerRaw = (bm.get(markerKey).getText() || "").replace(/\u200b/g, "");
          const leftoverText = markerRaw.split(markerText).join("").trim();
          const ordered = [];
          bm.forEach((_blk, key) => {
            if (key === markerKey) {
              ordered.push(newDividerKey);
              if (leftoverText) ordered.push(key);
            } else if (key !== newDividerKey) {
              ordered.push(key);
            }
          });
          let nextBm = bm.constructor();
          for (const k of ordered) {
            if (k === markerKey && leftoverText) {
              const orig = bm.get(k);
              const chars = orig.getCharacterList();
              const baseChar = chars.size > 0 ? chars.first() : null;
              const nextChars = baseChar
                ? chars.constructor(Array.from({ length: leftoverText.length }, () => baseChar))
                : chars.slice(0, leftoverText.length);
              nextBm = nextBm.set(k, orig.set("text", leftoverText).set("characterList", nextChars));
            } else {
              nextBm = nextBm.set(k, bm.get(k));
            }
          }
          const safeAnchor = findNonAtomicAnchorKey(nextBm) || ordered.at(-1);
          const sel = SelectionState.createEmpty(safeAnchor);
          const nextCs = cs.set("blockMap", nextBm).set("selectionBefore", sel).set("selectionAfter", sel);
          let nextEs = EditorState.push(es, nextCs, "remove-range");
          nextEs = EditorState.forceSelection(nextEs, sel);
          draftNode.props.onChange(nextEs);
          await sleepMs(220);

          // DOM delete fallback if marker text still appears.
          const liveEd = findEditor();
          if (liveEd && (liveEd.innerText || "").includes(markerText) && selectMarkerInDom(liveEd, markerText, true)) {
            try {
              if (!document.execCommand("delete", false)) {
                document.execCommand("insertText", false, "");
              }
            } catch {}
            await sleepMs(200);
          }
          return { ok: true, dividerKey: newDividerKey };
        },
        [marker]
      ).catch(() => ({ ok: false }));
      if (res?.ok) return res;
      await sleep(300);
    }
    return { ok: false };
  };

  // Final verification + automatic recovery pass if X's async upload/autosave callback
  // reverted an earlier marker deletion (e.g. HANDRAW_IMG_4_SLOT / HANDRAW_IMG_5_SLOT) (#298, #434).
  const scanLeftoverMarkers = async () => {
    const res = await execMain(tab.id, () => {
      const found = new Set();
      const collect = (s) => {
        const m = String(s || "").match(/HANDRAW_(?:IMG|DIVIDER|TABLE)_\d+_SLOT/g);
        if (m) m.forEach((x) => found.add(x));
      };
      const ed =
        document.querySelector('[data-lexical-editor="true"]') ||
        document.querySelector('.DraftEditor-editorContainer [contenteditable="true"]') ||
        document.querySelector('[data-testid="composer"][contenteditable="true"]') ||
        document.querySelector('.DraftEditor-editorContainer, [data-testid="composer"]');
      if (ed) {
        collect(ed.innerText || "");
        const fk = Object.keys(ed).find((k) => k.startsWith("__reactFiber$") || k.startsWith("__reactInternalInstance$"));
        if (fk) {
          let f = ed[fk];
          for (let d = 0; d < 100 && f; d++) {
            const sn = f.stateNode;
            if (sn?.props?.editorState) {
              try {
                sn.props.editorState.getCurrentContent().getBlockMap().forEach((blk) => {
                  collect(blk.getText?.() || "");
                });
              } catch {}
              break;
            }
            f = f.return;
          }
        }
      }
      return Array.from(found);
    });
    return Array.isArray(res) ? res : [];
  };

  // Directly remove any resurrected marker block whose image was already placed (or divider marker)
  // without re-uploading a duplicate image (#434).
  const stripMarkerBlocksDirectly = async (markers) => {
    if (!markers || markers.length === 0) return;
    await execMain(
      tab.id,
      async (markerList) => {
        const sleepMs = (ms) => new Promise((r) => setTimeout(r, ms));
        const findEditor = () => {
          const lex = document.querySelector('[data-lexical-editor="true"]');
          if (lex) return lex;
          const sels =
            "[data-contents='true'] [contenteditable='true'], [contenteditable='true'][role='textbox'], [contenteditable='true'].public-DraftEditor-content, [contenteditable='true']";
          const all = [...document.querySelectorAll(sels)];
          return (
            all.find((n) => {
              const r = n.getBoundingClientRect();
              return r.width > 200 && r.height > 80;
            }) || all.at(-1)
          );
        };
        const findDraftNode = (editor) => {
          if (!editor) return null;
          const fk = Object.keys(editor).find((k) => k.startsWith("__reactFiber$") || k.startsWith("__reactInternalInstance$"));
          if (!fk) return null;
          let f = editor[fk];
          for (let d = 0; d < 100 && f; d++) {
            const sn = f.stateNode;
            if (sn?.props?.editorState && typeof sn.props.onChange === "function") return sn;
            f = f.return;
          }
          return null;
        };
        const selectMarkerInDom = (editor, text) => {
          const root = document.querySelector('.DraftEditor-editorContainer [data-contents="true"]') || editor;
          if (!root) return false;
          const blocks = [...root.querySelectorAll('[data-block="true"], p, h1, h2, h3, h4, li, blockquote')];
          const target =
            blocks.find((b) => (b.innerText || "").replace(/\u200b/g, "").trim() === text) ||
            blocks.find((b) => (b.innerText || "").includes(text));
          if (!target) return false;
          const walker = document.createTreeWalker(target, NodeFilter.SHOW_TEXT);
          let node;
          while ((node = walker.nextNode())) {
            const idx = (node.textContent || "").indexOf(text);
            if (idx !== -1) {
              target.scrollIntoView({ block: "center" });
              editor.focus?.();
              const range = document.createRange();
              range.setStart(node, idx);
              range.setEnd(node, idx + text.length);
              const sel = window.getSelection();
              sel.removeAllRanges();
              sel.addRange(range);
              document.dispatchEvent(new Event("selectionchange", { bubbles: true }));
              return true;
            }
          }
          return false;
        };

        const editor = findEditor();
        const draftNode = findDraftNode(editor);
        if (draftNode?.props?.editorState) {
          const es = draftNode.props.editorState;
          const EditorState = es.constructor;
          const SelectionState = es.getSelection().constructor;
          const cs = es.getCurrentContent();
          const bm = cs.getBlockMap();
          let changed = false;
          let nextBm = bm.constructor();
          let lastNonAtomic = null;
          bm.forEach((blk, key) => {
            if (blk.getType() === "atomic") {
              nextBm = nextBm.set(key, blk);
              return;
            }
            const raw = (blk.getText() || "").replace(/\u200b/g, "");
            let cleaned = raw;
            for (const m of markerList) {
              if (cleaned.includes(m)) {
                cleaned = cleaned.split(m).join("");
                changed = true;
              }
            }
            if (cleaned !== raw) {
              const trimmed = cleaned.trim();
              if (!trimmed) {
                // Drop empty marker-only block completely.
                return;
              }
              const chars = blk.getCharacterList();
              const baseChar = chars.size > 0 ? chars.first() : null;
              const nextChars = baseChar
                ? chars.constructor(Array.from({ length: trimmed.length }, () => baseChar))
                : chars.slice(0, trimmed.length);
              nextBm = nextBm.set(key, blk.set("text", trimmed).set("characterList", nextChars));
              lastNonAtomic = key;
            } else {
              nextBm = nextBm.set(key, blk);
              lastNonAtomic = key;
            }
          });
          if (changed && nextBm.size > 0) {
            const anchor = lastNonAtomic || nextBm.keySeq().last();
            const sel = SelectionState.createEmpty(anchor);
            const nextCs = cs.set("blockMap", nextBm).set("selectionBefore", sel).set("selectionAfter", sel);
            draftNode.props.onChange(EditorState.forceSelection(EditorState.push(es, nextCs, "remove-range"), sel));
            await sleepMs(350);
          }
        }

        // DOM fallback for any marker still visible after Draft.js state update.
        const liveEd = findEditor();
        if (liveEd) {
          for (const m of markerList) {
            if ((liveEd.innerText || "").includes(m) && selectMarkerInDom(liveEd, m)) {
              try {
                if (!document.execCommand("delete", false)) {
                  document.execCommand("insertText", false, "");
                }
              } catch {}
              await sleepMs(250);
            }
          }
        }
      },
      [markers]
    ).catch(() => {});
  };

  // Helper: convert HANDRAW_TABLE_*_SLOT marker paragraphs into native X Articles MARKDOWN atomic blocks (#589).
  const insertNativeTables = async (itemsToPlace) => {
    if (!Array.isArray(itemsToPlace) || itemsToPlace.length === 0) return { ok: true, replaced: 0 };
    const res = await execMain(
      tab.id,
      async (tables) => {
        const sleepMs = (ms) => new Promise((r) => setTimeout(r, ms));
        const findEditor = () => {
          const lex = document.querySelector('[data-lexical-editor="true"]');
          if (lex) return lex;
          const sels =
            "[data-contents='true'] [contenteditable='true'], [contenteditable='true'][role='textbox'], [contenteditable='true'].public-DraftEditor-content, [contenteditable='true']";
          const all = [...document.querySelectorAll(sels)];
          return (
            all.find((n) => {
              const r = n.getBoundingClientRect();
              return r.width > 200 && r.height > 80;
            }) || all.at(-1)
          );
        };
        const findDraftNode = (editor) => {
          if (!editor) return null;
          const fk = Object.keys(editor).find((k) => k.startsWith("__reactFiber$") || k.startsWith("__reactInternalInstance$"));
          if (!fk) return null;
          let f = editor[fk];
          for (let d = 0; d < 100 && f; d++) {
            const sn = f.stateNode;
            if (sn?.props?.editorState && typeof sn.props.onChange === "function") return sn;
            f = f.return;
          }
          return null;
        };

        const editor = findEditor();
        const draftNode = findDraftNode(editor);
        if (!editor || !draftNode) return { ok: false, replaced: 0, error: "editor_not_found" };

        const tableByMarker = new Map();
        for (const t of tables || []) {
          if (t?.marker && t?.markdown) tableByMarker.set(String(t.marker).trim(), String(t.markdown));
        }
        if (tableByMarker.size === 0) return { ok: true, replaced: 0 };

        const es = draftNode.props.editorState;
        const EditorState = es.constructor;
        const SelectionState = es.getSelection().constructor;
        let cs = es.getCurrentContent();
        const bm = cs.getBlockMap();

        const entries = [];
        let replaced = 0;
        let anchorKey = "";
        let sampleUnstyled = null;

        bm.forEach((blk, key) => {
          const txt = (blk.getText() || "").replace(/\u200b/g, "").trim();
          if (blk.getType() !== "atomic" && tableByMarker.has(txt)) {
            const md = tableByMarker.get(txt);
            cs = cs.createEntity("MARKDOWN", "MUTABLE", { markdown: md });
            const ek = cs.getLastCreatedEntityKey();
            const charList = blk.getCharacterList().slice(0, 1).map((cm) => cm.set("entity", ek));
            const newKey = "tbl" + Math.random().toString(36).slice(2, 7) + replaced;
            const atomicBlk = blk
              .set("key", newKey)
              .set("type", "atomic")
              .set("text", " ")
              .set("characterList", charList);
            entries.push([newKey, atomicBlk]);
            replaced += 1;
            if (!sampleUnstyled) sampleUnstyled = blk;
          } else {
            entries.push([key, blk]);
            if (blk.getType() !== "atomic") anchorKey = key;
          }
        });

        if (replaced === 0) return { ok: true, replaced: 0 };

        // Ensure at least one non-atomic block exists so Draft.js selection stays valid.
        if (!anchorKey && sampleUnstyled) {
          const trailKey = "end" + Math.random().toString(36).slice(2, 7);
          const trailBlk = sampleUnstyled
            .set("key", trailKey)
            .set("type", "unstyled")
            .set("text", "")
            .set("characterList", sampleUnstyled.getCharacterList().slice(0, 0));
          entries.push([trailKey, trailBlk]);
          anchorKey = trailKey;
        }

        const nextBM = bm.constructor(entries);
        const nextCS = cs.set("blockMap", nextBM);
        let nextES = EditorState.push(es, nextCS, "apply-entity");
        if (anchorKey) {
          nextES = EditorState.forceSelection(nextES, SelectionState.createEmpty(anchorKey));
        }
        draftNode.props.onChange(nextES);
        await sleepMs(600);
        return { ok: true, replaced };
      },
      [itemsToPlace]
    ).catch((err) => ({ ok: false, replaced: 0, error: err?.message || String(err) }));
    return res || { ok: false, replaced: 0 };
  };

  const runLeftoverCleanup = async (maxRounds = 3, { includeDividers = true, includeTables = true } = {}) => {
    const keepMarker = (m) => (includeDividers || !m.startsWith("HANDRAW_DIVIDER_")) && (includeTables || !m.startsWith("HANDRAW_TABLE_"));
    let leftover = (await scanLeftoverMarkers()).filter(keepMarker);
    for (let round = 1; round <= maxRounds && leftover.length > 0; round++) {
      reportProgress("running", `正在复核清理残留占位符（${leftover.length} 处）…`, 93);
      const directStrip = [];
      const tablesToRetry = [];
      for (const marker of leftover) {
        if (marker.startsWith("HANDRAW_DIVIDER_")) {
          const divRes = await insertOneNativeDivider(marker);
          if (!divRes?.ok && round === maxRounds) {
            directStrip.push(marker);
          }
          continue;
        }
        if (marker.startsWith("HANDRAW_TABLE_")) {
          const matchedTbl = tableItems.find((t) => t.marker === marker);
          if (matchedTbl) tablesToRetry.push(matchedTbl);
          else directStrip.push(marker);
          continue;
        }
        const matched = inlineItems.find((it) => it.marker === marker);
        if (!matched) {
          directStrip.push(marker);
          continue;
        }
        // If this image was already placed in the editor, uploadAndPlaceInline with preferredExistingKey
        // reuses the existing media block and deletes the marker; if that still fails, strip directly.
        const recRes = await uploadAndPlaceInline(
          matched,
          placedMediaKeys,
          round >= 2,
          matched.placedMediaKey || ""
        );
        if (recRes?.ok && recRes.mediaKey) {
          placedMediaKeys.add(recRes.mediaKey);
          matched.placedMediaKey = recRes.mediaKey;
        } else if (matched.placedMediaKey) {
          directStrip.push(marker);
        }
      }
      if (tablesToRetry.length > 0) {
        await insertNativeTables(tablesToRetry);
      }
      if (directStrip.length > 0) {
        await stripMarkerBlocksDirectly(directStrip);
      }
      await sleep(900);
      leftover = (await scanLeftoverMarkers()).filter(keepMarker);
      // Last resort on final round for any marker whose image is already placed: direct strip.
      if (leftover.length > 0 && round === maxRounds) {
        const alreadyPlaced = leftover.filter((m) => {
          if (m.startsWith("HANDRAW_DIVIDER_")) return true;
          if (m.startsWith("HANDRAW_TABLE_")) return false;
          const it = inlineItems.find((x) => x.marker === m);
          return !it || Boolean(it.placedMediaKey);
        });
        if (alreadyPlaced.length > 0) {
          await stripMarkerBlocksDirectly(alreadyPlaced);
          await sleep(600);
          leftover = (await scanLeftoverMarkers()).filter(keepMarker);
        }
      }
    }
    return leftover;
  };

  // First let all inline image uploads & X async media callbacks settle completely,
  // and clean any resurrected HANDRAW_IMG_*_SLOT markers BEFORE inserting native dividers & tables (#434, #589).
  await sleep(1500);
  let imgLeftover = await runLeftoverCleanup(3, { includeDividers: false, includeTables: false });
  if (imgLeftover.length > 0) {
    throw new Error(`以下配图占位符未能成功替换为图片：${imgLeftover.join(", ")}`);
  }

  // 5.5. Now replace all HANDRAW_DIVIDER_*_SLOT markers with native X Articles dividers (Insert -> 分割线 / Divider).
  const dividerMarkers = Array.from(new Set(bodyHtml.match(/HANDRAW_DIVIDER_\d+_SLOT/g) || []));
  if (dividerMarkers.length > 0) {
    reportProgress("running", `正在插入原生分割线（${dividerMarkers.length} 处）…`, 91);
    for (const marker of dividerMarkers) {
      await insertOneNativeDivider(marker);
      await sleep(250);
    }
    await sleep(600);
    await runLeftoverCleanup(2, { includeDividers: true, includeTables: false });
  }

  // 5.6. Replace all HANDRAW_TABLE_*_SLOT markers with native X Articles MARKDOWN atomic table blocks (#589).
  if (tableItems.length > 0) {
    reportProgress("running", `正在转换原生表格（${tableItems.length} 处）…`, 93);
    await insertNativeTables(tableItems);
    await sleep(600);
    await runLeftoverCleanup(2, { includeDividers: true, includeTables: true });
  }

  // 6. Dismiss any stray Insert-Media dialog, blur editor & wait briefly for X Articles auto-save.
  reportProgress("running", "正在等待 X 草稿自动保存…", 95);
  await execMain(tab.id, async () => {
    const sleepMs = (ms) => new Promise((r) => setTimeout(r, ms));
    for (let pass = 0; pass < 3; pass++) {
      let dismissed = false;
      const dialogs = [...document.querySelectorAll('[role="dialog"]')];
      for (const d of dialogs) {
        const r = d.getBoundingClientRect();
        if (r.width <= 10 || r.height <= 10) continue;
        const apply = d.querySelector('[data-testid="applyButton"]');
        if (apply && !apply.disabled) {
          apply.click();
          dismissed = true;
          continue;
        }
        const txt = d.innerText || "";
        const isInsertModal =
          Boolean(d.querySelector('input[type="file"]')) ||
          /选择文件或将其拖至此处|Drop files here|each block can include|添加媒体|Insert media|上传媒体|媒体内容/i.test(txt);
        if (!isInsertModal) continue;
        const closeBtn =
          d.querySelector('[data-testid="app-bar-close"]') ||
          d.querySelector('button[aria-label="关闭"], button[aria-label="Close"], button[aria-label="閉じる"], button[aria-label="Cancel"], button[aria-label="取消"]');
        if (closeBtn) {
          closeBtn.click();
        } else {
          d.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", code: "Escape", keyCode: 27, bubbles: true }));
          document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", code: "Escape", keyCode: 27, bubbles: true }));
        }
        dismissed = true;
      }
      if (!dismissed) break;
      await sleepMs(250);
    }
    const ed =
      document.querySelector('[data-lexical-editor="true"]') ||
      document.querySelector('[data-testid="composer"][contenteditable="true"]') ||
      document.querySelector('.DraftEditor-editorContainer [contenteditable="true"]');
    ed?.blur?.();
  }).catch(() => {});
  await sleep(2200);

  // Post-autosave guard: X's async media/autosave callbacks can resurrect previously deleted
  // marker blocks right after blur; re-scan and clean once more before returning (#434).
  const postSaveLeftover = await scanLeftoverMarkers();
  if (postSaveLeftover.length > 0) {
    await runLeftoverCleanup(2);
    await execMain(tab.id, () => {
      const ed =
        document.querySelector('[data-lexical-editor="true"]') ||
        document.querySelector('[data-testid="composer"][contenteditable="true"]') ||
        document.querySelector('.DraftEditor-editorContainer [contenteditable="true"]');
      ed?.blur?.();
    }).catch(() => {});
    await sleep(1500);
  }
  const finalTab = await chrome.tabs.get(tab.id).catch(() => ({ url: editorReady }));
  const draftUrl = finalTab.url || editorReady || X_ARTICLES_URL;

  const imgSummary = [
    coverFile ? "封面 1 张" : "",
    inlineItems.length ? `正文配图 ${inlineItems.length} 张` : "",
    tableItems.length ? `原生表格 ${tableItems.length} 个` : "",
  ]
    .filter(Boolean)
    .join("、");
  return {
    draftUrl,
    draftOnly: true,
    message: imgSummary ? `已保存到 X Articles 草稿箱（含${imgSummary}）` : "已保存到 X Articles 草稿箱",
  };
}
