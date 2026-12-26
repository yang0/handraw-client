// 微信公众号（mp.weixin.qq.com）草稿箱适配器
// 长图文（news）：纯 HTTP API + scoped declarativeNetRequest，后台直存草稿箱；
// 贴图/小绿书（newspic / createType=8）：真实编辑页标签页 + Content Script DataTransfer 上传与 ProseMirror 填充 + MAIN 世界校验，仅点击「保存为草稿」，绝不自动群发 (#279, #927).

import { withHeaderRules, fetchWithTimeout } from "../dnr.js";
import { fetchJobMedia, blobToDataUrl } from "../bridge.js";

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

export const WEIXIN_HEADER_RULES = [
  {
    urlFilter: "*://mp.weixin.qq.com/cgi-bin/*",
    headers: {
      Origin: "https://mp.weixin.qq.com",
      Referer: "https://mp.weixin.qq.com/",
    },
    resourceTypes: ["xmlhttprequest", "other"],
  },
];

const HEADER_RULES = WEIXIN_HEADER_RULES;

let cachedMeta = null;

export function getCachedWeixinMeta() {
  return cachedMeta ? { ...cachedMeta } : null;
}

// Strictly parse WeChat MP login state from final redirected URL + HTML (#296).
// Logged-out https://mp.weixin.qq.com/ contains unrelated JS objects with `t: "...account-logout...svg"`,
// so we ONLY accept strictly numeric 6..20-digit tokens from /cgi-bin/ authenticated pages.
export function parseWeixinHomeAuth(finalUrl, html) {
  const urlStr = String(finalUrl || "");
  const body = String(html || "");
  const urlTokenMatch = urlStr.match(/[?&]token=(\d{6,20})(?:&|#|$)/);
  let token = urlTokenMatch ? urlTokenMatch[1] : "";
  if (!token && /\/cgi-bin\//i.test(urlStr)) {
    const htmlTokenMatch =
      body.match(/[?&]token=(\d{6,20})\b/) ||
      body.match(/window\.wx\s*=\s*\{[\s\S]{0,1200}?\bt\s*:\s*["'](\d{6,20})["']/);
    if (htmlTokenMatch) token = htmlTokenMatch[1];
  }
  if (!/^\d{6,20}$/.test(token)) {
    return { isAuthenticated: false, token: "", nickName: "", userName: "", ticket: "", avatar: "" };
  }
  const nickMatch = body.match(/nick_name\s*:\s*["']([^"']+)["']/);
  const userMatch = body.match(/user_name\s*:\s*["']([^"']+)["']/);
  const ticketMatch = body.match(/ticket\s*:\s*["']([^"']+)["']/);
  const headMatch =
    body.match(/head_img\s*:\s*['"]([^'"]+)['"]/) ||
    body.match(/class="weui-desktop-account__thumb"[^>]*src="([^"]+)"/);
  let avatar = headMatch ? headMatch[1] : "";
  if (avatar.startsWith("http://")) avatar = avatar.replace("http://", "https://");
  return {
    isAuthenticated: true,
    token,
    userName: userMatch ? userMatch[1] : "",
    nickName: nickMatch ? nickMatch[1] : "微信公众号",
    ticket: ticketMatch ? ticketMatch[1] : "",
    avatar,
  };
}

export async function checkWeixinAuth() {
  try {
    const resp = await fetchWithTimeout("https://mp.weixin.qq.com/", { method: "GET", credentials: "include" }, 15000);
    const html = await resp.text();
    const parsed = parseWeixinHomeAuth(resp.url || "", html);
    if (!parsed.isAuthenticated) {
      cachedMeta = null;
      return {
        platform: "weixin",
        isAuthenticated: false,
        loginUrl: "https://mp.weixin.qq.com/",
      };
    }

    cachedMeta = {
      token: parsed.token,
      userName: parsed.userName,
      nickName: parsed.nickName,
      ticket: parsed.ticket,
      avatar: parsed.avatar,
    };
    return {
      platform: "weixin",
      isAuthenticated: true,
      username: cachedMeta.nickName,
      userId: cachedMeta.userName || "",
      handle: cachedMeta.userName || "",
      avatar: cachedMeta.avatar,
      loginUrl: "https://mp.weixin.qq.com/",
    };
  } catch (err) {
    cachedMeta = null;
    return {
      platform: "weixin",
      isAuthenticated: false,
      error: err?.message || "检查公众号登录态失败",
      loginUrl: "https://mp.weixin.qq.com/",
    };
  }
}

async function readImageDimensions(blob) {
  if (!blob || typeof createImageBitmap !== "function") return { width: 0, height: 0 };
  let bmp = null;
  try {
    bmp = await createImageBitmap(blob);
    return { width: Number(bmp.width) || 0, height: Number(bmp.height) || 0 };
  } catch {
    return { width: 0, height: 0 };
  } finally {
    try { bmp?.close?.(); } catch {}
  }
}

async function uploadBlobToWeixin(meta, blob, filename) {
  const ts = Date.now();
  const safeName = filename || `${ts}.png`;
  const dims = await readImageDimensions(blob);
  const formData = new FormData();
  formData.append("type", blob.type || "image/png");
  formData.append("id", String(ts));
  formData.append("name", safeName);
  formData.append("lastModifiedDate", new Date().toString());
  formData.append("size", String(blob.size));
  formData.append("file", blob, safeName);

  const url =
    `https://mp.weixin.qq.com/cgi-bin/filetransfer?action=upload_material&f=json&scene=1&writetype=doublewrite` +
    `&groupid=1&ticket_id=${encodeURIComponent(meta.userName || "")}&ticket=${encodeURIComponent(meta.ticket || "")}` +
    `&svr_time=${Math.floor(ts / 1000)}&token=${encodeURIComponent(meta.token)}&lang=zh_CN&seq=${ts}&t=${Math.random()}`;

  const resp = await fetchWithTimeout(url, { method: "POST", credentials: "include", body: formData }, 45000);
  const res = await resp.json();
  if (!res?.cdn_url) {
    // Fallback to uploadimg2cdn if upload_material rejects.
    const fbForm = new FormData();
    fbForm.append("file", blob, safeName);
    const fbUrl = `https://mp.weixin.qq.com/cgi-bin/uploadimg2cdn?action=upload_avatar&t=ajax-uploadimg&token=${encodeURIComponent(meta.token)}&lang=zh_CN`;
    const fbResp = await fetchWithTimeout(fbUrl, { method: "POST", credentials: "include", body: fbForm }, 45000);
    const fbRes = await fbResp.json().catch(() => ({}));
    if (fbRes?.url) {
      return { url: fbRes.url, fileId: "", width: dims.width, height: dims.height };
    }
    throw new Error(res?.base_resp?.err_msg || "上传图片到公众号素材库失败");
  }
  return {
    url: String(res.cdn_url),
    fileId: res.content ? String(res.content) : "",
    width: dims.width,
    height: dims.height,
  };
}

function escapeHtml(s) {
  return String(s || "")
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;");
}

function fallbackMarkdownToWechatHtml(md) {
  const lines = String(md || "").replace(/\r\n/g, "\n").split("\n");
  const out = [];
  for (const raw of lines) {
    const line = raw.trim();
    if (!line) continue;
    if (line.startsWith("# ")) continue;
    if (line.startsWith("## ")) {
      out.push(`<h2 style="font-size:17px;font-weight:bold;color:#1f1c18;margin:22px 0 10px;">${escapeHtml(line.slice(3))}</h2>`);
    } else if (line.startsWith("### ")) {
      out.push(`<h3 style="font-size:16px;font-weight:bold;color:#2c2722;margin:18px 0 8px;">${escapeHtml(line.slice(4))}</h3>`);
    } else if (line.startsWith("> ")) {
      out.push(`<blockquote style="border-left:3px solid #c84b31;padding:6px 12px;margin:12px 0;color:#5c534a;background:#fbf7f0;">${escapeHtml(line.slice(2))}</blockquote>`);
    } else if (line === "---" || line === "***") {
      out.push(`<hr style="border:none;border-top:1px solid #e5ddd1;margin:20px 0;"/>`);
    } else {
      const imgMatch = line.match(/^!\[([^\]]*)\]\(([^)]+)\)$/);
      if (imgMatch) {
        out.push(`<p style="text-align:center;margin:16px 0;"><img src="${escapeHtml(imgMatch[2].trim())}" alt="${escapeHtml(imgMatch[1])}" style="max-width:100%;height:auto;border-radius:6px;"/></p>`);
      } else if (/!\[[^\]]*\]\([^)]+\)/.test(line)) {
        const parts = line.split(/(!\[[^\]]*\]\([^)]+\))/g);
        for (const part of parts) {
          const p = part.trim();
          if (!p) continue;
          const m = p.match(/^!\[([^\]]*)\]\(([^)]+)\)$/);
          if (m) {
            out.push(`<p style="text-align:center;margin:16px 0;"><img src="${escapeHtml(m[2].trim())}" alt="${escapeHtml(m[1])}" style="max-width:100%;height:auto;border-radius:6px;"/></p>`);
          } else {
            let txt = escapeHtml(p);
            txt = txt.replace(/\*\*([^*]+)\*\*/g, "<strong>$1</strong>");
            txt = txt.replace(/`([^`]+)`/g, `<code style="background:#f3ede2;color:#b53f27;padding:2px 5px;border-radius:3px;font-size:13px;">$1</code>`);
            out.push(`<p style="font-size:15px;line-height:1.8;color:#333333;margin:0 0 14px;">${txt}</p>`);
          }
        }
      } else {
        let txt = escapeHtml(line);
        txt = txt.replace(/\*\*([^*]+)\*\*/g, "<strong>$1</strong>");
        txt = txt.replace(/`([^`]+)`/g, `<code style="background:#f3ede2;color:#b53f27;padding:2px 5px;border-radius:3px;font-size:13px;">$1</code>`);
        out.push(`<p style="font-size:15px;line-height:1.8;color:#333333;margin:0 0 14px;">${txt}</p>`);
      }
    }
  }
  return out.join("");
}

// Replace local://N placeholders atomically so local://1 NEVER clobbers local://10+ (#298).
export function replaceWeixinMediaPlaceholders(rawHtml, mediaList, uploadedMap) {
  let contentHtml = String(rawHtml || "");
  const usedIndices = new Set();

  const byPlaceholder = new Map();
  for (const m of mediaList || []) {
    const up = uploadedMap.get(m.idx);
    if (up?.url && m.placeholder) {
      byPlaceholder.set(String(m.placeholder).trim(), { idx: m.idx, url: up.url });
    }
  }

  // 1. Exact single-pass boundary match for local://N tokens (prevents local://1 eating local://10).
  contentHtml = contentHtml.replace(/local:\/\/(\d+)(?!\d)/g, (full) => {
    const hit = byPlaceholder.get(full);
    if (!hit) return full;
    usedIndices.add(hit.idx);
    return hit.url;
  });

  // 2. Fallback for non-local:// custom placeholders (sorted longest-first) and filename src matches.
  const remaining = (mediaList || [])
    .filter((m) => !usedIndices.has(m.idx) && uploadedMap.get(m.idx)?.url)
    .sort((a, b) => String(b.placeholder || b.filename || "").length - String(a.placeholder || a.filename || "").length);

  for (const m of remaining) {
    const up = uploadedMap.get(m.idx);
    if (!up?.url) continue;
    if (m.placeholder && !/^local:\/\/\d+$/.test(m.placeholder) && contentHtml.includes(m.placeholder)) {
      contentHtml = contentHtml.split(m.placeholder).join(up.url);
      usedIndices.add(m.idx);
      continue;
    }
    if (m.filename && contentHtml.includes(m.filename)) {
      const escaped = m.filename.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
      const re = new RegExp(`src=["'][^"']*${escaped}[^"']*["']`, "gi");
      if (re.test(contentHtml)) {
        contentHtml = contentHtml.replace(re, `src="${up.url}"`);
        usedIndices.add(m.idx);
      }
    }
  }

  // 3. Append any remaining inline images that weren't referenced in HTML (e.g. Canvas slide sets).
  for (const m of mediaList || []) {
    if (m.role === "cover" || usedIndices.has(m.idx)) continue;
    const up = uploadedMap.get(m.idx);
    if (up?.url) {
      contentHtml += `<p style="text-align:center;margin:16px 0;"><img src="${up.url}" style="max-width:100%;height:auto;border-radius:6px;"/></p>`;
    }
  }
  return contentHtml;
}

function stripExternalLinks(html) {
  return String(html || "").replace(/<a\b[^>]*href=["'](https?:\/\/[^"']+)["'][^>]*>([\s\S]*?)<\/a>/gi, (m, href, inner) => {
    if (/mp\.weixin\.qq\.com|weixin\.qq\.com/i.test(href)) return m;
    return inner;
  });
}

function escapeRegExp(s) {
  return String(s || "").replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

export function trimWeixinNewspicTitle(raw) {
  const s = String(raw || "")
    .replace(/[\r\n\t]+/g, " ")
    .replace(/\s+/g, " ")
    .trim();
  return Array.from(s).slice(0, 20).join("");
}

export function filterWeixinNewspicMedia(mediaList, targetCoverIdx) {
  const list = Array.isArray(mediaList) ? mediaList : [];
  const hasTargetCover =
    typeof targetCoverIdx === "number" && Number.isFinite(targetCoverIdx) && targetCoverIdx >= 0;
  const filtered = hasTargetCover
    ? list.filter((m) => !(m?.role === "cover" && m.idx !== targetCoverIdx))
    : list;
  return filtered.slice(0, 20);
}

export function buildWeixinNewspicText(article, overrides = {}) {
  const raw = String(overrides?.content || article?.plainText || article?.markdown || "").trim();
  let cleaned = raw
    .replace(/```[\s\S]*?```/g, "")
    .replace(/!\[[^\]]*\]\([^)]+\)/g, "")
    .replace(/\[([^\]]+)\]\([^)]+\)/g, "$1")
    .replace(/^#{1,6}\s+/gm, "")
    .replace(/`([^`]+)`/g, "$1")
    .replace(/\*\*([^*]+)\*\*/g, "$1")
    .replace(/__([^_]+)__/g, "$1")
    .replace(/\*([^*\n]+)\*/g, "$1")
    .replace(/(^|[^A-Za-z0-9_])_([^_\n]+)_(?=$|[^A-Za-z0-9_])/g, "$1$2")
    .replace(/\r\n?/g, "\n")
    .replace(/\n{3,}/g, "\n\n")
    .trim();

  const rawTags = Array.isArray(overrides?.tags)
    ? overrides.tags
    : Array.isArray(article?.tags)
      ? article.tags
      : [];
  const existingMatches = cleaned.match(/#[^\s#]+/g) || [];
  let remainingTagSlots = Math.max(0, 10 - existingMatches.length);
  const seenTags = new Set();
  const missingTags = [];
  for (const t of rawTags) {
    if (remainingTagSlots <= 0) break;
    const tag = String(t || "")
      .trim()
      .replace(/^#+/, "")
      .replace(/\s+/g, "");
    if (!tag) continue;
    const key = tag.toLowerCase();
    if (seenTags.has(key)) continue;
    seenTags.add(key);
    const presentRe = new RegExp(`#${escapeRegExp(tag)}(?=[\\s,，。！!？?、#]|$)`, "i");
    if (presentRe.test(cleaned)) continue;
    missingTags.push(`#${tag}`);
    remainingTagSlots--;
  }

  if (missingTags.length > 0) {
    const tagLine = `${missingTags.join(" ")} `;
    cleaned = cleaned ? `${cleaned}\n\n${tagLine}` : tagLine;
  }

  return Array.from(cleaned).slice(0, 1000).join("");
}

function buildWeixinNewspicEditorUrl(token) {
  return `https://mp.weixin.qq.com/cgi-bin/appmsg?t=media/appmsg_edit_v2&action=edit&isNew=1&type=77&createType=8&token=${encodeURIComponent(token)}&lang=zh_CN`;
}

function buildWeixinNewspicDraftEditUrl(token, savedId) {
  return `https://mp.weixin.qq.com/cgi-bin/appmsg?t=media/appmsg_edit_v2&action=edit&type=77&createType=8&appmsgid=${encodeURIComponent(savedId)}&token=${encodeURIComponent(token)}&lang=zh_CN`;
}

function buildWeixinNewspicDraftListUrl(token) {
  return `https://mp.weixin.qq.com/cgi-bin/appmsg?begin=0&count=10&type=77&action=list&item_show_type=8&token=${encodeURIComponent(token)}&lang=zh_CN`;
}

function waitForTabComplete(tabId, timeoutMs = 30000) {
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
      finish(new Error("打开微信公众号贴图编辑器超时"));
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

function syncWeixinNewspicTitleAndReadInitialId(expectedTitle) {
  const initialAppId = String(window.wx?.cgiData?.app_id || "").trim();
  let titleSynced = false;
  try {
    const te = window.wx?.ueditor?.titleEditor;
    if (te && typeof te.setContent === "function") {
      const rawCurrent = typeof te.getContent === "function" ? String(te.getContent() || "") : "";
      const plainCurrent = rawCurrent.replace(/<[^>]+>/g, "").replace(/\u200b/g, "").trim();
      const target = String(expectedTitle || "").trim();
      if (plainCurrent !== target) {
        te.setContent(target);
        titleSynced = true;
      }
    }
  } catch {}
  return { initialAppId, titleSynced };
}

function readWeixinNewspicMainAppId() {
  const id = String(window.wx?.cgiData?.app_id || "").trim();
  return /^\d+$/.test(id) && id !== "0" ? id : "";
}

function extractAppMsgIdFromUrl(u) {
  const m = String(u || "").match(/[?&]appmsgid=(\d+)/i);
  return m && m[1] && m[1] !== "0" ? m[1] : "";
}

async function publishWeixinNewspicDraft(jobId, article, overrides, reportProgress) {
  reportProgress("running", "正在检查微信公众号登录态…", 5);
  const auth = await checkWeixinAuth();
  if (!auth.isAuthenticated || !cachedMeta) {
    throw new Error("未登录微信公众号，请先在浏览器打开 mp.weixin.qq.com 扫码登录");
  }
  const meta = cachedMeta;
  const accountKey = String(meta.userName || meta.nickName || "").trim();

  const targetCoverIdx =
    typeof overrides?.coverMediaIdx === "number" ? overrides.coverMediaIdx : article.coverMediaIdx;
  const effectiveMedia = filterWeixinNewspicMedia(article.media, targetCoverIdx);
  if (effectiveMedia.length === 0) {
    throw new Error("公众号小绿书（贴图模式）至少需要 1 张图片");
  }

  const files = [];
  for (let i = 0; i < effectiveMedia.length; i++) {
    const m = effectiveMedia[i];
    const pct = 8 + Math.round(((i + 1) / effectiveMedia.length) * 32);
    reportProgress("running", `正在读取本地贴图 ${i + 1}/${effectiveMedia.length}…`, pct);
    const { blob, filename, mime } = await fetchJobMedia(jobId, m.idx, m.filename, m.mime);
    const dataUrl = await blobToDataUrl(blob);
    files.push({ dataUrl, filename, mime });
  }

  const title = trimWeixinNewspicTitle(overrides?.title ?? article?.title ?? "");
  const content = buildWeixinNewspicText(article, overrides);
  const editorUrl = buildWeixinNewspicEditorUrl(meta.token);

  reportProgress("running", "正在打开微信公众号贴图（小绿书）编辑器…", 45);
  const tab = await chrome.tabs.create({ url: editorUrl, active: true });
  await waitForTabComplete(tab.id, 30000);
  await sleep(800);

  const tabInfo = await chrome.tabs.get(tab.id);
  if (!/\/cgi-bin\/appmsg/i.test(tabInfo.url || "") || /login/i.test(tabInfo.url || "")) {
    throw new Error("微信公众号登录态已失效，请在新打开的页面重新扫码登录后重试");
  }

  await chrome.scripting.executeScript({
    target: { tabId: tab.id },
    files: ["content/wx-newspic-composer.js"],
  });

  reportProgress("running", `正在上传 ${files.length} 张贴图并填入标题与文案…`, 58);
  const fillRes = await chrome.tabs.sendMessage(tab.id, {
    type: "WX_NEWSPIC_FILL",
    payload: { title, content, files },
  });
  if (!fillRes?.ok) {
    throw new Error(fillRes?.error || "微信公众号贴图页面填充失败，请检查打开的公众号标签页");
  }
  const uploadedCount = Number(fillRes.uploadedCount) || files.length;

  reportProgress("running", "正在同步标题并保存为草稿…", 82);
  const mainSync = await execMain(tab.id, syncWeixinNewspicTitleAndReadInitialId, [title]).catch(() => ({
    initialAppId: "",
    titleSynced: false,
  }));
  const initialAppId = String(mainSync?.initialAppId || "").trim();
  const initialUrlId = extractAppMsgIdFromUrl(tabInfo.url || "");
  await sleep(300);

  const clickRes = await chrome.tabs.sendMessage(tab.id, { type: "WX_NEWSPIC_CLICK_SAVE" });
  if (!clickRes?.ok) {
    throw new Error(clickRes?.error || "点击微信公众号「保存为草稿」按钮失败");
  }

  let savedToDraft = false;
  let tabClosed = false;
  let savedId = "";
  let toastText = "";
  let latestTabUrl = tabInfo.url || editorUrl;

  const saveDeadline = Date.now() + 25000;
  try {
    while (Date.now() < saveDeadline) {
      const [mainAppId, pollRes, curTab] = await Promise.all([
        execMain(tab.id, readWeixinNewspicMainAppId).catch(() => ""),
        chrome.tabs.sendMessage(tab.id, { type: "WX_NEWSPIC_POLL_SAVE" }).catch(() => null),
        chrome.tabs.get(tab.id).catch(() => null),
      ]);
      if (!curTab) {
        tabClosed = true;
        break;
      }
      if (curTab.url) latestTabUrl = curTab.url;

      if (pollRes?.errorToast) {
        throw new Error(`微信公众号保存草稿失败：${pollRes.errorToast}`);
      }

      const urlId = extractAppMsgIdFromUrl(latestTabUrl) || String(pollRes?.appMsgId || "");
      const gotMainId = Boolean(mainAppId && mainAppId !== initialAppId);
      const gotUrlId = Boolean(urlId && urlId !== initialUrlId);
      if (gotMainId) savedId = mainAppId;
      else if (gotUrlId) savedId = urlId;

      if (pollRes?.toastText) toastText = pollRes.toastText;

      if (savedId) {
        savedToDraft = true;
        break;
      }
      if (toastText && /保存成功|已保存/.test(toastText)) {
        savedToDraft = true;
        // Brief grace wait so window.wx.cgiData.app_id / URL appmsgid can settle right after the toast.
        await sleep(600);
        const [lateMainId, lateTab] = await Promise.all([
          execMain(tab.id, readWeixinNewspicMainAppId).catch(() => ""),
          chrome.tabs.get(tab.id).catch(() => null),
        ]);
        if (lateTab?.url) latestTabUrl = lateTab.url;
        const lateUrlId = extractAppMsgIdFromUrl(latestTabUrl);
        if (lateMainId && lateMainId !== initialAppId) savedId = lateMainId;
        else if (lateUrlId && lateUrlId !== initialUrlId) savedId = lateUrlId;
        break;
      }
      await sleep(400);
    }
  } finally {
    if (!tabClosed) {
      await chrome.tabs.sendMessage(tab.id, { type: "WX_NEWSPIC_STOP_OBSERVER" }).catch(() => {});
    }
  }

  if (!savedToDraft) {
    const fallbackUrl = tabClosed
      ? buildWeixinNewspicDraftListUrl(meta.token)
      : latestTabUrl || buildWeixinNewspicDraftListUrl(meta.token);
    const msg = tabClosed
      ? `已上传 ${uploadedCount} 张图并点击「保存为草稿」，但公众号编辑标签页已被关闭，请前往贴图草稿箱核对保存状态`
      : `已上传 ${uploadedCount} 张图并点击「保存为草稿」（未检测到保存成功确认，请在打开的公众号标签页或草稿箱核对）`;
    return {
      status: "uncertain",
      state: "uncertain",
      progress: 90,
      draftUrl: fallbackUrl,
      draftId: "",
      accountKey,
      updatedExisting: false,
      draftOnly: true,
      message: msg,
      error: msg,
    };
  }

  const draftUrl = savedId
    ? buildWeixinNewspicDraftEditUrl(meta.token, savedId)
    : buildWeixinNewspicDraftListUrl(meta.token);

  return {
    draftUrl,
    draftId: savedId,
    accountKey,
    updatedExisting: false,
    draftOnly: true,
    message: `已上传 ${uploadedCount} 张图并保存到微信公众号贴图（小绿书）草稿箱`,
  };
}

export function buildWeixinDraftFormParams(meta, {
  title,
  digest,
  contentHtml,
  coverUrl,
  coverFileId,
  overrides = {},
  appMsgId = "",
}) {
  const safeTitle = Array.from(String(title || "未命名文章").trim()).slice(0, 64).join("");
  const safeDigest = Array.from(String(digest || "").trim()).slice(0, 120).join("");
  const needOpenComment = overrides?.needOpenComment === false ? "0" : "1";
  const onlyFansCanComment = overrides?.onlyFansCanComment ? "1" : "0";
  const sourceUrl = String(overrides?.sourceUrl || "").trim();
  const showCoverPic = overrides?.showCoverPic ? "1" : "0";

  return new URLSearchParams({
    token: meta.token,
    lang: "zh_CN",
    f: "json",
    ajax: "1",
    random: String(Math.random()),
    AppMsgId: String(appMsgId || ""),
    count: "1",
    data_seq: "0",
    operate_from: "Chrome",
    isnew: "0",
    title0: safeTitle,
    author0: String(overrides?.author || ""),
    writerid0: "0",
    fileid0: coverFileId || "",
    digest0: safeDigest,
    auto_gen_digest0: safeDigest ? "0" : "1",
    content0: contentHtml,
    sourceurl0: sourceUrl,
    need_open_comment0: needOpenComment,
    only_fans_can_comment0: onlyFansCanComment,
    cdn_url0: coverUrl || "",
    cdn_235_1_url0: coverUrl || "",
    cdn_1_1_url0: coverUrl || "",
    cdn_url_back0: coverUrl || "",
    crop_list0: "",
    show_cover_pic0: showCoverPic,
    copyright_type0: "0",
    fee0: "0",
    share_page_type0: "0",
    share_imageinfo0: '{"list":[]}',
    dot0: "{}",
    categories_list0: "[]",
  });
}

async function submitWeixinAppmsg(meta, subAction, formData) {
  const resp = await fetchWithTimeout(
    `https://mp.weixin.qq.com/cgi-bin/operate_appmsg?t=ajax-response&sub=${encodeURIComponent(subAction)}&type=77&token=${encodeURIComponent(meta.token)}&lang=zh_CN`,
    {
      method: "POST",
      credentials: "include",
      headers: { "Content-Type": "application/x-www-form-urlencoded" },
      body: formData,
    },
    30000
  );
  return resp.json();
}

export async function publishWeixinDraft(jobId, article, overrides, reportProgress) {
  const articleType =
    String(overrides?.articleType || "news").trim().toLowerCase() === "newspic" ? "newspic" : "news";
  if (articleType === "newspic") {
    return publishWeixinNewspicDraft(jobId, article, overrides || {}, reportProgress);
  }

  return withHeaderRules(HEADER_RULES, async () => {
    reportProgress("running", "正在检查微信公众号登录态…", 5);
    const auth = await checkWeixinAuth();
    if (!auth.isAuthenticated || !cachedMeta) {
      throw new Error("未登录微信公众号，请先在浏览器打开 mp.weixin.qq.com 扫码登录");
    }
    const meta = cachedMeta;

    const mediaList = Array.isArray(article.media) ? article.media : [];
    const uploaded = new Map();
    let coverUrl = "";
    let coverFileId = "";

    const targetCoverIdx = typeof overrides?.coverMediaIdx === "number" ? overrides.coverMediaIdx : article.coverMediaIdx;
    const effectiveMedia = mediaList.filter(
      (m) => !(m.role === "cover" && typeof targetCoverIdx === "number" && targetCoverIdx >= 0 && m.idx !== targetCoverIdx)
    );

    for (let i = 0; i < effectiveMedia.length; i++) {
      const m = effectiveMedia[i];
      const pct = 10 + Math.round(((i + 0.3) / Math.max(1, effectiveMedia.length)) * 65);
      reportProgress("running", `正在上传公众号配图 ${i + 1}/${effectiveMedia.length}…`, pct);
      const { blob, filename } = await fetchJobMedia(jobId, m.idx, m.filename, m.mime);
      const res = await uploadBlobToWeixin(meta, blob, filename);
      uploaded.set(m.idx, res);
      if (m.idx === targetCoverIdx || (!coverUrl && m.role === "cover")) {
        coverUrl = res.url;
        coverFileId = res.fileId;
      }
    }
    if (!coverUrl && uploaded.size > 0) {
      const first = uploaded.values().next().value;
      coverUrl = first.url;
      coverFileId = first.fileId;
    }

    let contentHtml = String(article.wechatHtml || "").trim();
    if (!contentHtml) {
      contentHtml = fallbackMarkdownToWechatHtml(article.markdown || article.plainText || "");
    }
    // Replace local://N placeholders or matching filenames with uploaded mmbiz URLs atomically (#298).
    contentHtml = replaceWeixinMediaPlaceholders(contentHtml, mediaList, uploaded);
    contentHtml = stripExternalLinks(contentHtml).replace(/>\s+</g, "><");

    const title = String(overrides?.title || article.title || "未命名文章").trim();
    const digest = String(overrides?.summary || article.summary || "").trim();
    const requestedDraftId = String(overrides?.appMsgId || "").trim();
    const accountKey = String(meta.userName || meta.nickName || "").trim();

    let res = null;
    let updatedExisting = false;
    let fallbackCreated = false;

    if (requestedDraftId) {
      reportProgress("running", "正在更新已有微信公众号草稿…", 85);
      const updateForm = buildWeixinDraftFormParams(meta, {
        title,
        digest,
        contentHtml,
        coverUrl,
        coverFileId,
        overrides,
        appMsgId: requestedDraftId,
      });
      const updRes = await submitWeixinAppmsg(meta, "update", updateForm);
      if (updRes?.appMsgId || updRes?.base_resp?.ret === 0) {
        res = { ...updRes, appMsgId: updRes?.appMsgId || requestedDraftId };
        updatedExisting = true;
      } else {
        // Remote draft may have been manually deleted on mp.weixin.qq.com; fall back cleanly to create (#508).
        fallbackCreated = true;
      }
    }

    if (!res) {
      reportProgress("running", "正在写入微信公众号草稿箱…", 88);
      const createForm = buildWeixinDraftFormParams(meta, {
        title,
        digest,
        contentHtml,
        coverUrl,
        coverFileId,
        overrides,
        appMsgId: "",
      });
      res = await submitWeixinAppmsg(meta, "create", createForm);
    }

    if (!res?.appMsgId) {
      const code = res?.base_resp?.ret ?? res?.ret ?? "";
      const errMsg = res?.base_resp?.err_msg || (code === 200003 ? "公众号登录已失效，请重新扫码登录" : `公众号草稿保存失败 (${code || "unknown"})`);
      throw new Error(errMsg);
    }

    const savedId = String(res.appMsgId);
    const draftUrl = `https://mp.weixin.qq.com/cgi-bin/appmsg?t=media/appmsg_edit&action=edit&type=77&appmsgid=${encodeURIComponent(savedId)}&token=${encodeURIComponent(meta.token)}&lang=zh_CN`;
    const msg = updatedExisting
      ? "已更新微信公众号图文原草稿"
      : (fallbackCreated ? "原草稿已不存在，已新建微信公众号图文草稿" : "已保存到微信公众号图文草稿箱");
    return {
      draftUrl,
      draftId: savedId,
      accountKey,
      updatedExisting,
      draftOnly: true,
      message: msg,
    };
  });
}

// Batch-upload local images referenced in rich-text HTML to WeChat MP CDN (mmbiz.qpic.cn)
// so users can Ctrl+V straight into mp.weixin.qq.com without "图片载入失败" (#946).
export async function uploadWeixinMediaBatch(jobId, mediaList) {
  return withHeaderRules(HEADER_RULES, async () => {
    const auth = await checkWeixinAuth();
    if (!auth.isAuthenticated || !cachedMeta) {
      return {
        ok: false,
        code: "needs_login",
        error: "未登录微信公众号，请先在浏览器打开 mp.weixin.qq.com 扫码登录",
        urls: {},
        errors: {},
      };
    }
    const meta = cachedMeta;
    const accountKey = String(meta.userName || meta.nickName || "").trim();
    const list = Array.isArray(mediaList) ? mediaList : [];
    const urls = {};
    const errors = {};
    for (let i = 0; i < list.length; i++) {
      const m = list[i];
      const key = String(m?.idx ?? i);
      try {
        const { blob, filename } = await fetchJobMedia(jobId, m.idx, m.filename, m.mime);
        const res = await uploadBlobToWeixin(meta, blob, filename);
        if (res?.url) {
          urls[key] = String(res.url).replace(/^http:\/\/mmbiz\./i, "https://mmbiz.");
        } else {
          errors[key] = "公众号图床未返回图片地址";
        }
      } catch (err) {
        errors[key] = err?.message || "上传公众号图片失败";
      }
    }
    const ok = list.length === 0 || Object.keys(urls).length > 0;
    return {
      ok,
      code: ok ? "" : "upload_failed",
      accountKey,
      urls,
      errors,
      error: ok ? "" : (Object.values(errors)[0] || "上传公众号图片失败"),
    };
  });
}
