// 今日头条（mp.toutiao.com）草稿箱适配器
// 参考 Wechatsync toutiao 方案：优先纯 HTTP 直存草稿，若触发字节反爬签名（msToken/a_bogus）
// 则自动在 mp.toutiao.com 后台标签页 MAIN world 执行签名请求，绝不自动公开发布 (#595)

import { withHeaderRules, fetchWithTimeout } from "../dnr.js";
import { escapeHtml, prepareArticleHtml, processArticleImages } from "./html-utils.js";

const TOUTIAO_LOGIN_URL = "https://mp.toutiao.com/auth/page/login";
const TOUTIAO_EDIT_URL = "https://mp.toutiao.com/profile_v4/graphic/publish";
const TOUTIAO_UPLOAD_URL =
  "https://mp.toutiao.com/mp/agw/article_material/photo/upload_picture?type=ueditor&pgc_watermark=0&action=uploadimage&encode=utf-8&is_private=0";
const TOUTIAO_PUBLISH_URL =
  "https://mp.toutiao.com/mp/agw/article/publish?source=mp&type=article&aid=1231";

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

async function waitForTabComplete(tabId, timeoutMs = 20000) {
  const start = Date.now();
  while (Date.now() - start < timeoutMs) {
    const tab = await chrome.tabs.get(tabId).catch(() => null);
    if (!tab) throw new Error("今日头条后台标签页已关闭");
    if (tab.status === "complete") {
      await sleep(1200);
      return tab;
    }
    await sleep(300);
  }
  return chrome.tabs.get(tabId);
}

/**
 * Opens or reuses a background mp.toutiao.com editor tab so window.fetch runs in
 * MAIN world with ByteDance's secsdk/byted_acrawler msToken + a_bogus signing.
 */
async function withToutiaoMainTab(fn) {
  const existing = await chrome.tabs.query({ url: "https://mp.toutiao.com/profile_v4/graphic/*" }).catch(() => []);
  let tab = existing.find((t) => t?.id) || null;
  let createdTemp = false;
  if (!tab) {
    tab = await chrome.tabs.create({ url: TOUTIAO_EDIT_URL, active: false });
    createdTemp = true;
    await waitForTabComplete(tab.id);
  }
  try {
    return await fn(tab.id);
  } finally {
    if (createdTemp && tab?.id) {
      chrome.tabs.remove(tab.id).catch(() => {});
    }
  }
}

async function execMainWorldFetch(tabId, url, formFields) {
  const results = await chrome.scripting.executeScript({
    target: { tabId },
    world: "MAIN",
    args: [url, formFields],
    func: async (targetUrl, fields) => {
      try {
        const body = new URLSearchParams(fields);
        const resp = await window.fetch(targetUrl, {
          method: "POST",
          credentials: "include",
          headers: { "Content-Type": "application/x-www-form-urlencoded" },
          body,
        });
        const text = await resp.text();
        let data = null;
        try {
          data = JSON.parse(text);
        } catch {}
        return { ok: resp.ok, status: resp.status, data, text: text.slice(0, 400) };
      } catch (err) {
        return { ok: false, status: 0, error: err?.message || String(err) };
      }
    },
  });
  return results?.[0]?.result || { ok: false, error: "页面脚本未返回结果" };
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
  if (data?.state !== "SUCCESS" || !data?.url) {
    throw new Error(data?.message || data?.state || "上传图片到今日头条失败");
  }
  return {
    url: String(data.url),
    webUri: String(data.original || data.origin_web_uri || data.web_uri || ""),
    width: Number(data.width) || 0,
    height: Number(data.height) || 0,
  };
}

function cleanHtmlForToutiao(html) {
  let res = String(html || "");
  // Strip external <a> links keeping inner text (Toutiao rejects external links in drafts).
  res = res.replace(/<a\b[^>]*>([\s\S]*?)<\/a>/gi, "$1");
  // Remove iframes and svg images
  res = res.replace(/<iframe\b[^>]*>[\s\S]*?<\/iframe>/gi, "");
  res = res.replace(/<img\b[^>]*\.svg[^>]*>/gi, "");
  return res;
}

export async function publishToutiaoDraft(jobId, article, override = {}, report = () => {}) {
  return withHeaderRules(HEADER_RULES, async () => {
    report("running", "正在检查今日头条登录态…", 8);
    const auth = await checkToutiaoAuth();
    if (!auth.isAuthenticated) {
      throw new Error("请先在浏览器中登录头条号（mp.toutiao.com）后再试");
    }

    const title = String(override.title || article.title || "未命名文章").trim().slice(0, 60);
    const baseHtml = cleanHtmlForToutiao(prepareArticleHtml(article));

    const { html: content, coverUploaded } = await processArticleImages({
      html: baseHtml,
      jobId,
      mediaList: article.media || [],
      uploadBlob: (blob, filename) => uploadBlobToToutiao(blob, filename),
      skipPatterns: ["pstatp.com", "toutiaoimg.com", "byteimg.com"],
      formatImgTag: (_origTag, up) => {
        const attrs = [`src="${escapeHtml(up.url)}"`, 'image_type="1"'];
        if (up.webUri) attrs.push(`web_uri="${escapeHtml(up.webUri)}"`);
        if (up.width > 0) attrs.push(`img_width="${up.width}"`);
        if (up.height > 0) attrs.push(`img_height="${up.height}"`);
        return `<img ${attrs.join(" ")} />`;
      },
      onProgress: (idx, total) => {
        const pct = Math.min(78, 16 + Math.round((idx / Math.max(1, total)) * 60));
        report("running", `正在上传配图到今日头条（${idx}/${total}）…`, pct);
      },
    });

    const pgcFeedCovers = [];
    if (coverUploaded?.url && coverUploaded?.webUri) {
      pgcFeedCovers.push({
        id: 0,
        url: coverUploaded.url,
        uri: coverUploaded.webUri,
        origin_uri: coverUploaded.webUri,
        ic_uri: "",
        thumb_width: coverUploaded.width || 0,
        thumb_height: coverUploaded.height || 0,
      });
    }

    const formFields = {
      title,
      article_ad_type: "2",
      article_type: "0",
      from_diagnosis: "0",
      origin_debut_check_pgc_normal: "0",
      tree_plan_article: "0",
      save: "0", // 0 = 仅保存草稿，不公开发布
      pgc_id: "0",
      content,
      pgc_feed_covers: JSON.stringify(pgcFeedCovers),
    };

    report("running", "正在保存今日头条草稿…", 86);

    // 1. Try fast direct HTTP save first.
    let pgcId = "";
    let directErr = "";
    try {
      const resp = await fetchWithTimeout(
        TOUTIAO_PUBLISH_URL,
        {
          method: "POST",
          credentials: "include",
          headers: { "Content-Type": "application/x-www-form-urlencoded" },
          body: new URLSearchParams(formFields),
        },
        20000
      );
      const data = await resp.json().catch(() => ({}));
      if (data?.data?.pgc_id) {
        pgcId = String(data.data.pgc_id);
      } else {
        directErr = data?.message || `HTTP ${resp.status}`;
      }
    } catch (e) {
      directErr = e?.message || String(e);
    }

    // 2. Fallback: run inside mp.toutiao.com MAIN world so ByteDance's page SDK attaches msToken/a_bogus.
    if (!pgcId) {
      report("running", "正在通过头条号页面签名通道保存草稿…", 92);
      const pageRes = await withToutiaoMainTab((tabId) =>
        execMainWorldFetch(tabId, TOUTIAO_PUBLISH_URL, formFields)
      );
      if (pageRes?.data?.data?.pgc_id) {
        pgcId = String(pageRes.data.data.pgc_id);
      } else {
        const msg = pageRes?.data?.message || pageRes?.error || directErr || "保存今日头条草稿失败";
        throw new Error(`保存今日头条草稿失败：${msg}`);
      }
    }

    return {
      draftId: pgcId,
      draftUrl: `https://mp.toutiao.com/profile_v4/graphic/publish?pgc_id=${encodeURIComponent(pgcId)}`,
      accountKey: auth.username || "",
      message: "已保存到今日头条草稿箱",
    };
  });
}
