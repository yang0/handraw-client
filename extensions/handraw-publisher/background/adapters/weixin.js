// 微信公众号（mp.weixin.qq.com）草稿箱适配器
// 纯 HTTP API + scoped declarativeNetRequest，后台直存草稿箱，绝不自动群发 (#279).

import { withHeaderRules, fetchWithTimeout } from "../dnr.js";
import { fetchJobMedia } from "../bridge.js";

const HEADER_RULES = [
  {
    urlFilter: "*://mp.weixin.qq.com/cgi-bin/*",
    headers: {
      Origin: "https://mp.weixin.qq.com",
      Referer: "https://mp.weixin.qq.com/",
    },
    resourceTypes: ["xmlhttprequest", "other"],
  },
];

let cachedMeta = null;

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

async function uploadBlobToWeixin(meta, blob, filename) {
  const ts = Date.now();
  const safeName = filename || `${ts}.png`;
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
      return { url: fbRes.url, fileId: "" };
    }
    throw new Error(res?.base_resp?.err_msg || "上传图片到公众号素材库失败");
  }
  return {
    url: String(res.cdn_url),
    fileId: res.content ? String(res.content) : "",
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

export async function publishWeixinDraft(jobId, article, overrides, reportProgress) {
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

    for (let i = 0; i < mediaList.length; i++) {
      const m = mediaList[i];
      const pct = 10 + Math.round(((i + 0.3) / Math.max(1, mediaList.length)) * 65);
      reportProgress("running", `正在上传公众号配图 ${i + 1}/${mediaList.length}…`, pct);
      const { blob, filename } = await fetchJobMedia(jobId, m.idx, m.filename, m.mime);
      const res = await uploadBlobToWeixin(meta, blob, filename);
      uploaded.set(m.idx, res);
      if (m.idx === article.coverMediaIdx || (!coverUrl && m.role === "cover")) {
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

    reportProgress("running", "正在写入微信公众号草稿箱…", 85);
    const title = String(overrides?.title || article.title || "未命名文章").trim().slice(0, 64);
    const digest = String(overrides?.summary || article.summary || "").trim().slice(0, 120);

    const formData = new URLSearchParams({
      token: meta.token,
      lang: "zh_CN",
      f: "json",
      ajax: "1",
      random: String(Math.random()),
      AppMsgId: "",
      count: "1",
      data_seq: "0",
      operate_from: "Chrome",
      isnew: "0",
      title0: title,
      author0: String(overrides?.author || ""),
      writerid0: "0",
      fileid0: coverFileId || "",
      digest0: digest,
      auto_gen_digest0: digest ? "0" : "1",
      content0: contentHtml,
      sourceurl0: "",
      need_open_comment0: "1",
      only_fans_can_comment0: "0",
      cdn_url0: coverUrl || "",
      cdn_235_1_url0: coverUrl || "",
      cdn_1_1_url0: coverUrl || "",
      cdn_url_back0: coverUrl || "",
      crop_list0: "",
      show_cover_pic0: "0",
      copyright_type0: "0",
      fee0: "0",
      share_page_type0: "0",
      share_imageinfo0: '{"list":[]}',
      dot0: "{}",
      categories_list0: "[]",
    });

    const resp = await fetchWithTimeout(
      `https://mp.weixin.qq.com/cgi-bin/operate_appmsg?t=ajax-response&sub=create&type=77&token=${encodeURIComponent(meta.token)}&lang=zh_CN`,
      {
        method: "POST",
        credentials: "include",
        headers: { "Content-Type": "application/x-www-form-urlencoded" },
        body: formData,
      },
      30000
    );
    const res = await resp.json();
    if (!res?.appMsgId) {
      const code = res?.base_resp?.ret ?? res?.ret ?? "";
      const errMsg = res?.base_resp?.err_msg || (code === 200003 ? "公众号登录已失效，请重新扫码登录" : `公众号草稿保存失败 (${code || "unknown"})`);
      throw new Error(errMsg);
    }

    const draftUrl = `https://mp.weixin.qq.com/cgi-bin/appmsg?t=media/appmsg_edit&action=edit&type=77&appmsgid=${encodeURIComponent(String(res.appMsgId))}&token=${encodeURIComponent(meta.token)}&lang=zh_CN`;
    return {
      draftUrl,
      draftOnly: true,
      message: "已保存到微信公众号草稿箱",
    };
  });
}
