// 今日头条（mp.toutiao.com）草稿箱适配器
// 先通过 upload_picture 将正文与封面图上传至头条 CDN，再打开头条 v4 编辑器（Syllepsis/ProseMirror）
// 自动填充标题与富文本正文并等待头条原生自动保存草稿，绝不自动公开发布 (#595)

import { withHeaderRules, fetchWithTimeout } from "../dnr.js";
import { fetchJobMedia } from "../bridge.js";
import { escapeHtml, prepareArticleHtml, processArticleImages } from "./html-utils.js";

const TOUTIAO_LOGIN_URL = "https://mp.toutiao.com/auth/page/login";
const TOUTIAO_EDIT_URL = "https://mp.toutiao.com/profile_v4/graphic/publish";
const TOUTIAO_UPLOAD_URL =
  "https://mp.toutiao.com/mp/agw/article_material/photo/upload_picture?type=ueditor&pgc_watermark=0&action=uploadimage&encode=utf-8&is_private=0";

const HEADER_RULES = [
  {
    urlFilter: "*://mp.toutiao.com/*",
    headers: {
      Origin: "https://mp.toutiao.com",
      Referer: "https://mp.toutiao.com/profile_v4/graphic/publish",
    },
    resourceTypes: ["xmlhttprequest", "other"],
  },
];

function sleep(ms) {
  return new Promise((r) => setTimeout(r, ms));
}

function truncateToutiaoTitle(raw, maxLen = 30) {
  const s = String(raw || "").trim();
  const chars = Array.from(s);
  if (chars.length <= maxLen) return s;
  const breakPoints = ["——", "：", ":", "，", "—", "｜", "|", " - "];
  const minKeep = Math.floor(maxLen * 0.5);
  const sliced = chars.slice(0, maxLen).join("");
  for (const bp of breakPoints) {
    const idx = sliced.lastIndexOf(bp);
    if (idx >= minKeep) {
      return sliced.slice(0, idx).trim();
    }
  }
  return sliced.trim();
}

export async function checkToutiaoAuth() {
  try {
    return await withHeaderRules(HEADER_RULES, async () => {
      const resp = await fetchWithTimeout(
        "https://mp.toutiao.com/mp/agw/media/get_media_info",
        { method: "GET", credentials: "include" },
        15000
      );
      if (!resp.ok) {
        return { platform: "toutiao", isAuthenticated: false, loginUrl: TOUTIAO_LOGIN_URL };
      }
      const res = await resp.json().catch(() => ({}));
      const user = res?.data?.user || res?.data?.media || null;
      const uid = user?.id || user?.media_id || "";
      if (uid) {
        return {
          platform: "toutiao",
          isAuthenticated: true,
          username: user.screen_name || user.name || "头条号作者",
          avatar: user.https_avatar_url || user.avatar_url || "",
          loginUrl: TOUTIAO_LOGIN_URL,
        };
      }
      return { platform: "toutiao", isAuthenticated: false, loginUrl: TOUTIAO_LOGIN_URL };
    });
  } catch (err) {
    return {
      platform: "toutiao",
      isAuthenticated: false,
      error: err?.message || "检查今日头条登录态失败",
      loginUrl: TOUTIAO_LOGIN_URL,
    };
  }
}

async function waitForTabComplete(tabId, timeoutMs = 25000) {
  const start = Date.now();
  while (Date.now() - start < timeoutMs) {
    const tab = await chrome.tabs.get(tabId).catch(() => null);
    if (!tab) throw new Error("今日头条编辑页已被关闭");
    if (tab.status === "complete") {
      await sleep(1000);
      return tab;
    }
    await sleep(300);
  }
  return chrome.tabs.get(tabId);
}

async function uploadBlobToToutiao(blob, filename) {
  const formData = new FormData();
  formData.append("upfile", blob, filename || "image.png");
  const resp = await fetchWithTimeout(
    TOUTIAO_UPLOAD_URL,
    { method: "POST", credentials: "include", body: formData },
    45000
  );
  const data = await resp.json().catch(() => ({}));
  const imgUrl = String(data?.url || data?.web_url || "").trim();
  if (!imgUrl || (data?.state && data.state !== "SUCCESS" && data?.code !== 0)) {
    throw new Error(data?.message || data?.state || "上传图片到今日头条失败");
  }
  return {
    url: imgUrl,
    webUri: String(data.original || data.origin_web_uri || data.web_uri || ""),
    width: Number(data.width) || 0,
    height: Number(data.height) || 0,
  };
}

function cleanHtmlForToutiao(html) {
  let res = String(html || "");
  // Strip external <a> links keeping inner text (Toutiao rejects external links).
  res = res.replace(/<a\b[^>]*>([\s\S]*?)<\/a>/gi, "$1");
  res = res.replace(/<iframe\b[^>]*>[\s\S]*?<\/iframe>/gi, "");
  res = res.replace(/<img\b[^>]*\.svg[^>]*>/gi, "");
  return res;
}

/**
 * Runs inside https://mp.toutiao.com/profile_v4/graphic/publish MAIN world to fill
 * the title textarea and Syllepsis (ProseMirror) rich-text editor, then waits for
 * Toutiao's built-in auto-save to persist the draft.
 */
async function blobToDataUrl(blob) {
  const buf = await blob.arrayBuffer();
  const bytes = new Uint8Array(buf);
  let bin = "";
  const chunk = 0x8000;
  for (let i = 0; i < bytes.length; i += chunk) {
    bin += String.fromCharCode(...bytes.subarray(i, i + chunk));
  }
  return `data:${blob.type || "image/png"};base64,${btoa(bin)}`;
}

async function fillToutiaoEditorInTab(tabId, payload) {
  const results = await chrome.scripting.executeScript({
    target: { tabId },
    world: "MAIN",
    args: [payload],
    func: async ({ title, html, plainText, coverDataUrl, coverFilename, coverMime }) => {
      const wait = (ms) => new Promise((r) => setTimeout(r, ms));
      const waitForAny = async (selectors, timeoutMs = 15000) => {
        const deadline = Date.now() + timeoutMs;
        while (Date.now() < deadline) {
          for (const sel of selectors) {
            const node = document.querySelector(sel);
            if (node) return node;
          }
          await wait(250);
        }
        return null;
      };

      if (/\/auth\/page\/login|passport\.toutiao\.com/i.test(location.href)) {
        return { ok: false, error: "今日头条未登录或登录态已过期，请先登录后重试" };
      }

      const titleEl = await waitForAny([
        '.publish-editor-title textarea[placeholder*="标题"]',
        ".publish-editor-title textarea",
        'textarea[placeholder*="标题"]',
        ".publish-editor-title [contenteditable]",
        '[data-placeholder*="标题"]',
        ".article-title-input",
      ], 15000);

      if (!titleEl) {
        return { ok: false, error: "未找到今日头条标题输入框（页面可能未加载完成或需重新登录）" };
      }

      const editor = await waitForAny([
        '.ProseMirror[contenteditable="true"]',
        ".syl-editor .ProseMirror",
        '.syl-editor [contenteditable="true"]',
        '[contenteditable="true"].ProseMirror',
      ], 15000);

      if (!editor) {
        return { ok: false, error: "未找到今日头条正文编辑器（ProseMirror）" };
      }

      // 1. Fill Title via native setter so React controlled state updates cleanly
      titleEl.focus();
      await wait(120);
      if (titleEl.tagName === "TEXTAREA" || titleEl.tagName === "INPUT") {
        const proto = titleEl.tagName === "INPUT" ? HTMLInputElement.prototype : HTMLTextAreaElement.prototype;
        const setter = Object.getOwnPropertyDescriptor(proto, "value")?.set;
        if (setter) setter.call(titleEl, title);
        else titleEl.value = title;
        titleEl.dispatchEvent(new Event("input", { bubbles: true }));
        titleEl.dispatchEvent(new Event("change", { bubbles: true }));
      } else {
        titleEl.textContent = title;
        titleEl.dispatchEvent(new Event("input", { bubbles: true }));
        titleEl.dispatchEvent(new Event("change", { bubbles: true }));
      }
      await wait(250);

      // 2. Fill Body into Syllepsis (ProseMirror) via synthetic clipboard paste
      editor.focus();
      await wait(200);
      try {
        const sel = window.getSelection();
        const range = document.createRange();
        range.selectNodeContents(editor);
        sel.removeAllRanges();
        sel.addRange(range);
      } catch {}

      let bodyFilled = false;
      try {
        const dt = new DataTransfer();
        dt.setData("text/html", html || `<p>${plainText || ""}</p>`);
        dt.setData("text/plain", plainText || "");
        const pasteEv = new ClipboardEvent("paste", {
          bubbles: true,
          cancelable: true,
          clipboardData: dt,
        });
        editor.dispatchEvent(pasteEv);
        await wait(600);
        bodyFilled = (editor.textContent || "").trim().length > 0 || editor.querySelectorAll("img").length > 0;
      } catch {}

      // Fallback 1: execCommand('insertHTML')
      if (!bodyFilled) {
        try {
          editor.focus();
          document.execCommand("selectAll", false, null);
          document.execCommand("insertHTML", false, html || `<p>${plainText || ""}</p>`);
          await wait(450);
          bodyFilled = (editor.textContent || "").trim().length > 0 || editor.querySelectorAll("img").length > 0;
        } catch {}
      }

      // Fallback 2: direct innerHTML + input event
      if (!bodyFilled) {
        editor.innerHTML = html || `<p>${plainText || ""}</p>`;
        editor.dispatchEvent(new Event("input", { bubbles: true }));
        await wait(400);
        bodyFilled = (editor.textContent || "").trim().length > 0 || editor.querySelectorAll("img").length > 0;
      }

      if (!bodyFilled) {
        return { ok: false, error: "正文未能写入今日头条编辑器，请在打开的页面中手动粘贴" };
      }

      // 2.5. Actively set Toutiao's "展示封面 -> 单图" cover box with the matched cover file (#598)
      let coverSet = false;
      if (coverDataUrl) {
        try {
          const dataUrlToFile = (dataUrl, name, mime) => {
            const parts = String(dataUrl).split(",");
            const raw = atob(parts[1] || "");
            const arr = new Uint8Array(raw.length);
            for (let i = 0; i < raw.length; i++) arr[i] = raw.charCodeAt(i);
            return new File([arr], name || "cover.png", { type: mime || "image/png" });
          };
          const coverFile = dataUrlToFile(coverDataUrl, coverFilename, coverMime);

          // Step A: Select "单图" radio option in the cover section
          const radioLabels = Array.from(document.querySelectorAll('label, .byte-radio, [role="radio"]'));
          for (const lbl of radioLabels) {
            const txt = String(lbl.textContent || "").replace(/\s+/g, "").trim();
            if (txt === "单图") {
              try { lbl.click(); } catch {}
              await wait(400);
              break;
            }
          }

          // Step B: Find cover "+" upload trigger and click it to open Toutiao's cover upload modal
          const coverAddSelectors = [
            ".article-cover-add",
            ".pgc-cover-add",
            ".article-cover-images .cover-add",
            '[class*="cover-add"]',
            '[class*="article-cover"] [class*="add"]',
          ];
          let addTrigger = null;
          for (const sel of coverAddSelectors) {
            const elNode = document.querySelector(sel);
            if (elNode) {
              addTrigger = elNode;
              break;
            }
          }
          if (addTrigger) {
            try { addTrigger.click(); } catch {}
            await wait(700);
          }

          // Step C: If Toutiao opened the "选择封面" modal with tabs ("正文图" / "本地上传"), switch to "本地上传"
          const modalTabs = Array.from(document.querySelectorAll('.byte-modal [role="tab"], .byte-tabs-header-title, .byte-modal button, .byte-modal span'));
          for (const t of modalTabs) {
            const txt = String(t.textContent || "").replace(/\s+/g, "").trim();
            if (txt === "本地上传" || txt === "上传图片") {
              try { t.click(); } catch {}
              await wait(450);
              break;
            }
          }

          // Step D: Locate the image <input type="file"> inside the modal (or cover area) and upload the 1:1 cover file
          const fileInputs = Array.from(document.querySelectorAll('.byte-modal input[type="file"], [class*="cover"] input[type="file"], input[type="file"]'))
            .filter((inp) => !inp.disabled && (!inp.accept || /image|\*/i.test(inp.accept)));
          const fileInput = fileInputs[fileInputs.length - 1] || null;
          if (fileInput) {
            const dt = new DataTransfer();
            dt.items.add(coverFile);
            fileInput.files = dt.files;
            fileInput.dispatchEvent(new Event("input", { bubbles: true }));
            fileInput.dispatchEvent(new Event("change", { bubbles: true }));
            await wait(2200);

            // Step E: Click "确定" in the crop/upload dialog if present
            const confirmBtns = Array.from(document.querySelectorAll('.byte-modal button, .byte-drawer button, button.byte-btn-primary'));
            for (const btn of confirmBtns) {
              const txt = String(btn.textContent || "").replace(/\s+/g, "").trim();
              if ((txt === "确定" || txt === "确认" || txt === "完成") && !btn.disabled) {
                try {
                  btn.click();
                  coverSet = true;
                  await wait(900);
                } catch {}
                break;
              }
            }
          }
        } catch {}
      }

      // 3. Actively trigger Toutiao's "存草稿" button (NEVER click publish) if available, then wait for save
      const tryClickSaveDraft = () => {
        const candidates = Array.from(document.querySelectorAll('button, [role="button"], .byte-btn'));
        for (const btn of candidates) {
          const txt = String(btn.textContent || "").replace(/\s+/g, "").trim();
          if (txt === "存草稿" || txt === "保存草稿") {
            try {
              btn.click();
              return true;
            } catch {}
          }
        }
        return false;
      };

      await wait(600);
      tryClickSaveDraft();

      let autoSaved = false;
      const saveDeadline = Date.now() + 7500;
      while (Date.now() < saveDeadline) {
        const pageText = document.body?.innerText || "";
        if (/草稿已保存|已自动保存|保存成功|已存入草稿/.test(pageText) || /[?&]pgc_id=\d+/.test(location.href)) {
          autoSaved = true;
          break;
        }
        await wait(450);
      }

      let draftId = (location.href.match(/[?&]pgc_id=(\d+)/) || [])[1] || "";

      // If URL didn't update with pgc_id, query Toutiao's draft list inside MAIN world to get the exact pgc_id
      if (!draftId) {
        try {
          const listResp = await window.fetch(
            "https://mp.toutiao.com/mp/agw/article/list?status=draft&count=5&page=1",
            { method: "GET", credentials: "include" }
          );
          const listData = await listResp.json().catch(() => null);
          const items = listData?.data?.data || listData?.data?.articles || listData?.data?.list || [];
          if (Array.isArray(items) && items.length > 0) {
            const matched = items.find((it) => String(it?.title || "").trim() === title) || items[0];
            const foundId = matched?.pgc_id || matched?.id || matched?.item_id || "";
            if (foundId) {
              draftId = String(foundId);
              autoSaved = true;
            }
          }
        } catch {}
      }

      const draftUrl = draftId
        ? `https://mp.toutiao.com/profile_v4/graphic/publish?pgc_id=${encodeURIComponent(draftId)}`
        : "https://mp.toutiao.com/profile_v4/manage/content/all";

      return {
        ok: true,
        autoSaved,
        coverSet,
        draftId,
        draftUrl,
      };
    },
  });
  return results?.[0]?.result || { ok: false, error: "今日头条编辑页脚本未返回结果" };
}

export async function publishToutiaoDraft(jobId, article, override = {}, report = () => {}) {
  return withHeaderRules(HEADER_RULES, async () => {
    report("running", "正在检查今日头条登录态…", 8);
    const auth = await checkToutiaoAuth();
    if (!auth.isAuthenticated) {
      throw new Error("请先在浏览器中登录头条号（mp.toutiao.com）后再试");
    }

    const title = truncateToutiaoTitle(override.title || article.title || "未命名文章", 30);
    const baseHtml = cleanHtmlForToutiao(prepareArticleHtml(article));

    const targetCoverIdx = typeof override.coverMediaIdx === "number" ? override.coverMediaIdx : article.coverMediaIdx;
    const { html: content, coverUploaded } = await processArticleImages({
      html: baseHtml,
      jobId,
      mediaList: article.media || [],
      coverMediaIdx: targetCoverIdx,
      uploadBlob: (blob, filename) => uploadBlobToToutiao(blob, filename),
      skipPatterns: ["pstatp.com", "toutiaoimg.com", "byteimg.com", "toutiaostatic.com"],
      formatImgTag: (_origTag, up) => {
        const attrs = [`src="${escapeHtml(up.url)}"`, 'image_type="1"'];
        if (up.webUri) attrs.push(`web_uri="${escapeHtml(up.webUri)}"`);
        if (up.width > 0) attrs.push(`img_width="${up.width}"`);
        if (up.height > 0) attrs.push(`img_height="${up.height}"`);
        return `<img ${attrs.join(" ")} />`;
      },
      onProgress: (idx, total) => {
        const pct = Math.min(62, 14 + Math.round((idx / Math.max(1, total)) * 46));
        report("running", `正在上传配图到今日头条图床（${idx}/${total}）…`, pct);
      },
    });

    // Fetch the matched cover blob (e.g. 1:1 square cover for Toutiao) as a DataURL so
    // fillToutiaoEditorInTab can upload it directly into Toutiao's "展示封面 -> 单图" box (#598).
    let coverDataUrl = "";
    let coverFilename = "cover.png";
    let coverMime = "image/png";
    const mediaList = Array.isArray(article.media) ? article.media : [];
    const matchedCoverMedia = (typeof targetCoverIdx === "number" && targetCoverIdx >= 0
      ? mediaList.find((x) => x?.idx === targetCoverIdx)
      : null) || mediaList.find((x) => x?.role === "cover") || null;
    if (matchedCoverMedia) {
      try {
        const fetched = await fetchJobMedia(jobId, matchedCoverMedia.idx, matchedCoverMedia.filename, matchedCoverMedia.mime);
        if (fetched?.blob) {
          coverDataUrl = await blobToDataUrl(fetched.blob);
          coverFilename = fetched.filename || matchedCoverMedia.filename || "cover.png";
          coverMime = fetched.blob.type || matchedCoverMedia.mime || "image/png";
        }
      } catch {}
    }

    report("running", "正在打开今日头条创作页面并填充内容…", 72);
    const tab = await chrome.tabs.create({ url: TOUTIAO_EDIT_URL, active: true });
    await waitForTabComplete(tab.id);

    report("running", "正在写入标题、正文与 1:1 封面并保存草稿…", 84);
    const res = await fillToutiaoEditorInTab(tab.id, {
      title,
      html: content,
      plainText: String(article.plainText || article.markdown || "").trim(),
      coverDataUrl,
      coverFilename,
      coverMime,
    });
    if (!res?.ok) {
      throw new Error(res?.error || "填充今日头条编辑页失败");
    }

    return {
      draftId: res.draftId || "",
      draftUrl: res.draftUrl || TOUTIAO_EDIT_URL,
      accountKey: auth.username || "",
      message: res.autoSaved
        ? (res.coverSet ? "已填入今日头条编辑器（含专属封面）并保存草稿" : "已填入今日头条编辑器并自动保存草稿")
        : "已填入今日头条编辑器（请在页面中确认保存草稿）",
    };
  });
}
