// 知乎专栏（zhuanlan.zhihu.com）草稿箱适配器
// 参考 Wechatsync zhihu.ts：纯 HTTP API + AliOSS V1 签名直传图片 + Draft.js HTML 适配 (#595)

import { withHeaderRules, fetchWithTimeout } from "../dnr.js";
import { prepareArticleHtml, processArticleImages, md5Hex } from "./html-utils.js";

const ZHIHU_LOGIN_URL = "https://www.zhihu.com/signin";
const ZHIHU_EQUATION_URL = "//www.zhihu.com/equation?tex=";

const HEADER_RULES = [
  {
    urlFilter: "*://www.zhihu.com/api/*",
    headers: {
      "x-requested-with": "fetch",
      Origin: "https://www.zhihu.com",
      Referer: "https://www.zhihu.com/",
    },
    resourceTypes: ["xmlhttprequest", "other"],
  },
  {
    urlFilter: "*://zhuanlan.zhihu.com/api/*",
    headers: {
      "x-requested-with": "fetch",
      Origin: "https://zhuanlan.zhihu.com",
      Referer: "https://zhuanlan.zhihu.com/",
    },
    resourceTypes: ["xmlhttprequest", "other"],
  },
  {
    urlFilter: "*://api.zhihu.com/*",
    headers: {
      "x-requested-with": "fetch",
      Origin: "https://zhuanlan.zhihu.com",
      Referer: "https://zhuanlan.zhihu.com/",
    },
    resourceTypes: ["xmlhttprequest", "other"],
  },
  {
    urlFilter: "*://zhihu-pics-upload.zhimg.com/*",
    headers: {
      Origin: "https://zhuanlan.zhihu.com",
      Referer: "https://zhuanlan.zhihu.com/",
    },
    resourceTypes: ["xmlhttprequest", "other"],
  },
];

export async function checkZhihuAuth() {
  try {
    return await withHeaderRules(HEADER_RULES.slice(0, 1), async () => {
      const resp = await fetchWithTimeout(
        "https://www.zhihu.com/api/v4/me",
        {
          method: "GET",
          credentials: "include",
          headers: { "x-requested-with": "fetch" },
        },
        15000
      );
      if (!resp.ok) {
        return { platform: "zhihu", isAuthenticated: false, loginUrl: ZHIHU_LOGIN_URL };
      }
      const data = await resp.json().catch(() => ({}));
      if (data?.id) {
        return {
          platform: "zhihu",
          isAuthenticated: true,
          username: data.name || "知乎用户",
          avatar: data.avatar_url || "",
          loginUrl: ZHIHU_LOGIN_URL,
        };
      }
      return { platform: "zhihu", isAuthenticated: false, loginUrl: ZHIHU_LOGIN_URL };
    });
  } catch (err) {
    return {
      platform: "zhihu",
      isAuthenticated: false,
      error: err?.message || "检查知乎登录态失败",
      loginUrl: ZHIHU_LOGIN_URL,
    };
  }
}

async function hmacSha1Base64(key, message) {
  const enc = new TextEncoder();
  const cryptoKey = await crypto.subtle.importKey(
    "raw",
    enc.encode(key),
    { name: "HMAC", hash: "SHA-1" },
    false,
    ["sign"]
  );
  const sig = await crypto.subtle.sign("HMAC", cryptoKey, enc.encode(message));
  let bin = "";
  const arr = new Uint8Array(sig);
  for (let i = 0; i < arr.length; i++) bin += String.fromCharCode(arr[i]);
  return btoa(bin);
}

async function waitForZhihuImageReady(imageId) {
  for (let i = 0; i < 10; i++) {
    const resp = await fetchWithTimeout(
      `https://api.zhihu.com/images/${encodeURIComponent(imageId)}`,
      { method: "GET", credentials: "include" },
      15000
    );
    const data = await resp.json().catch(() => ({}));
    if (data?.status === "completed" || data?.original_hash) {
      return data;
    }
    await new Promise((r) => setTimeout(r, 1000));
  }
  throw new Error("知乎图片处理超时");
}

async function uploadBlobToZhihu(blob) {
  const buf = await blob.arrayBuffer();
  const imageHash = md5Hex(buf);

  const tokenResp = await fetchWithTimeout(
    "https://api.zhihu.com/images",
    {
      method: "POST",
      credentials: "include",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ image_hash: imageHash, source: "article" }),
    },
    20000
  );
  if (!tokenResp.ok) {
    const txt = await tokenResp.text().catch(() => "");
    throw new Error(`获取知乎图片上传凭证失败（HTTP ${tokenResp.status}）：${txt.slice(0, 120)}`);
  }
  const tokenData = await tokenResp.json();
  const uploadFile = tokenData?.upload_file;
  if (!uploadFile) {
    throw new Error("知乎未返回有效图片上传参数（请确认已登录知乎）");
  }

  // Already exists on Zhihu CDN (MD5 deduplication: state === 1 often omits object_key) (#595)
  if (uploadFile.state === 1) {
    if (uploadFile.original_hash) {
      return { url: `https://pic4.zhimg.com/${uploadFile.original_hash}` };
    }
    if (uploadFile.image_id) {
      const detail = await waitForZhihuImageReady(uploadFile.image_id);
      const key = detail.original_hash || uploadFile.object_key;
      if (key) return { url: `https://pic4.zhimg.com/${key}` };
    }
  }

  if (!uploadFile.object_key) {
    throw new Error("知乎未返回有效图片上传参数（请确认已登录知乎）");
  }

  const token = tokenData.upload_token;
  if (!token?.access_id || !token?.access_key || !token?.access_token) {
    throw new Error("知乎未返回 OSS 上传令牌");
  }

  const contentType = blob.type || "application/octet-stream";
  const ossDate = new Date().toUTCString();
  const ossUserAgent = "aliyun-sdk-js/6.8.0";
  const canonicalizedOSSHeaders =
    `x-oss-date:${ossDate}\n` +
    `x-oss-security-token:${token.access_token}\n` +
    `x-oss-user-agent:${ossUserAgent}`;
  const canonicalizedResource = `/zhihu-pics/${uploadFile.object_key}`;
  const stringToSign = `PUT\n\n${contentType}\n${ossDate}\n${canonicalizedOSSHeaders}\n${canonicalizedResource}`;
  const signature = await hmacSha1Base64(token.access_key, stringToSign);

  const putResp = await fetchWithTimeout(
    `https://zhihu-pics-upload.zhimg.com/${uploadFile.object_key}`,
    {
      method: "PUT",
      credentials: "omit",
      headers: {
        "Content-Type": contentType,
        Authorization: `OSS ${token.access_id}:${signature}`,
        "x-oss-date": ossDate,
        "x-oss-security-token": token.access_token,
        "x-oss-user-agent": ossUserAgent,
      },
      body: blob,
    },
    45000
  );
  if (!putResp.ok) {
    const errTxt = await putResp.text().catch(() => "");
    throw new Error(`上传图片到知乎 OSS 失败（HTTP ${putResp.status}）：${errTxt.slice(0, 120)}`);
  }

  let finalKey = uploadFile.object_key;
  if (blob.type === "image/gif" && !finalKey.endsWith(".gif")) {
    finalKey += ".gif";
  }
  return { url: `https://pic4.zhimg.com/${finalKey}` };
}

async function uploadRemoteUrlToZhihu(src) {
  const resp = await fetchWithTimeout(
    "https://zhuanlan.zhihu.com/api/uploaded_images",
    {
      method: "POST",
      credentials: "include",
      headers: {
        "x-requested-with": "fetch",
        "Content-Type": "application/x-www-form-urlencoded",
      },
      body: new URLSearchParams({ url: src, source: "article" }),
    },
    20000
  );
  if (!resp.ok) throw new Error(`HTTP ${resp.status}`);
  const data = await resp.json().catch(() => ({}));
  if (data?.src) return { url: data.src };
  throw new Error("知乎外链转存未返回图片地址");
}

function transformZhihuTables(html) {
  let out = html.replace(/<figure[^>]*>\s*(<table[\s\S]*?<\/table>)\s*<\/figure>/gi, "$1");
  out = out.replace(/<table[^>]*>([\s\S]*?)<\/table>/gi, (_m, inner) => {
    const theadMatch = inner.match(/<thead[^>]*>([\s\S]*?)<\/thead>/i);
    const tbodyMatch = inner.match(/<tbody[^>]*>([\s\S]*?)<\/tbody>/i);
    let headerRows = "";
    let bodyRows = "";
    if (theadMatch) {
      headerRows = theadMatch[1].replace(/<td([^>]*)>/gi, "<th$1>").replace(/<\/td>/gi, "</th>");
    }
    if (tbodyMatch) {
      bodyRows = tbodyMatch[1];
    } else {
      bodyRows = inner.replace(/<thead[^>]*>[\s\S]*?<\/thead>/gi, "").replace(/<\/?tbody[^>]*>/gi, "");
    }
    return `<table data-draft-node="block" data-draft-type="table" data-size="normal" data-row-style="normal"><tbody>${headerRows}${bodyRows}</tbody></table>`;
  });
  return out;
}

function transformZhihuContent(html) {
  let res = transformZhihuTables(html);

  // Unwrap <p><img ...></p> before wrapping with <figure> so Draft.js doesn't nest figure inside p
  res = res.replace(/<p[^>]*>\s*(<img\b[^>]*>)\s*<\/p>/gi, "$1");

  // Wrap non-equation images in <figure>
  res = res.replace(/<img([^>]+)src="([^"]+)"([^>]*)>/gi, (img, _before, src) => {
    if (String(src).replace(/^https?:/i, "").startsWith(ZHIHU_EQUATION_URL)) {
      return img;
    }
    return `<figure>${img}</figure>`;
  });

  // Normalize code blocks to <pre lang="..."><code>...</code></pre>
  res = res.replace(/<pre([^>]*)>([\s\S]*?)<\/pre>/gi, (_m, attrs, inner) => {
    const langMatch =
      String(attrs).match(/\sdata-lang="([^"]+)"/i) ||
      String(attrs).match(/\slang="([^"]+)"/i) ||
      String(attrs).match(/\sclass="[^"]*(?:language|lang)-([a-zA-Z0-9+#._-]+)[^"]*"/i) ||
      String(inner).match(/<code[^>]*class="[^"]*(?:language|lang)-([a-zA-Z0-9+#._-]+)[^"]*"/i);
    const lang = langMatch?.[1]?.replace(/[^a-zA-Z0-9+#._-]/g, "").toLowerCase() || "";
    const cleanedInner = String(inner).replace(/<code([^>]*)>/i, "<code>");
    return lang ? `<pre lang="${lang}">${cleanedInner}</pre>` : `<pre>${cleanedInner}</pre>`;
  });

  // Mark blockquotes for Draft.js
  res = res.replace(
    /<blockquote([^>]*)>/gi,
    '<blockquote data-draft-node="block" data-draft-type="blockquote"$1>'
  );

  // Strip non-draft data-* and inline style attributes
  res = res.replace(/\s*data-(?!draft)[a-z-]+="[^"]*"/gi, "");
  res = res.replace(/\s*style="[^"]*"/gi, "");

  // Convert LaTeX $...$ and $$...$$ to Zhihu native equation images (skipping <pre>/<code>) (#596)
  const codeHolders = [];
  res = res.replace(/<pre\b[\s\S]*?<\/pre>|<code\b[\s\S]*?<\/code>/gi, (m) => {
    const idx = codeHolders.length;
    codeHolders.push(m);
    return `\u0000ZHCODE${idx}\u0000`;
  });
  res = res.replace(
    /(?<!\\)(?:\$\$(?!\$)([\s\S]+?)\$\$(?!\$)|\$(?!\s|\$)([^\r\n$]+?)(?<!\s|\\)\$(?![\d$]))/g,
    (full, blockTex, inlineTex) => {
      const tex = (blockTex !== undefined ? blockTex : inlineTex || "").trim();
      if (!tex) return full;
      const eeimg = blockTex !== undefined ? "2" : "1";
      const safeAlt = tex.replace(/&/g, "&amp;").replace(/"/g, "&quot;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
      return `<img eeimg="${eeimg}" src="${ZHIHU_EQUATION_URL}${encodeURIComponent(tex)}" alt="${safeAlt}" />`;
    }
  );
  res = res.replace(/\u0000ZHCODE(\d+)\u0000/g, (_m, i) => codeHolders[Number(i)] || "");

  return res;
}

export async function publishZhihuDraft(jobId, article, override = {}, report = () => {}) {
  return withHeaderRules(HEADER_RULES, async () => {
    report("running", "正在检查知乎登录态…", 8);
    const auth = await checkZhihuAuth();
    if (!auth.isAuthenticated) {
      throw new Error("请先在浏览器中登录知乎（www.zhihu.com）后再试");
    }

    const title = String(override.title || article.title || "未命名文章").trim().slice(0, 100);

    report("running", "正在创建知乎专栏草稿…", 18);
    const createResp = await fetchWithTimeout(
      "https://zhuanlan.zhihu.com/api/articles/drafts",
      {
        method: "POST",
        credentials: "include",
        headers: {
          "Content-Type": "application/json",
          "x-requested-with": "fetch",
        },
        body: JSON.stringify({ title, content: "", delta_time: 0 }),
      },
      20000
    );
    const createText = await createResp.text();
    if (!createResp.ok) {
      throw new Error(`创建知乎草稿失败（HTTP ${createResp.status}）：${createText.slice(0, 140)}`);
    }
    let createData;
    try {
      createData = JSON.parse(createText);
    } catch {
      throw new Error("创建知乎草稿返回了非 JSON 响应，请检查知乎登录态");
    }
    const draftId = String(createData?.id || "").trim();
    if (!draftId) {
      throw new Error("知乎未返回草稿 ID");
    }

    const baseHtml = prepareArticleHtml(article);
    const targetCoverIdx = typeof override.coverMediaIdx === "number" ? override.coverMediaIdx : article.coverMediaIdx;
    const { html: uploadedHtml, coverUploaded } = await processArticleImages({
      html: baseHtml,
      jobId,
      mediaList: article.media || [],
      coverMediaIdx: targetCoverIdx,
      uploadBlob: (blob) => uploadBlobToZhihu(blob),
      uploadRemoteUrl: (src) => uploadRemoteUrlToZhihu(src),
      skipPatterns: ["zhimg.com", ZHIHU_EQUATION_URL],
      onProgress: (idx, total) => {
        const pct = Math.min(82, 22 + Math.round((idx / Math.max(1, total)) * 58));
        report("running", `正在上传配图到知乎图床（${idx}/${total}）…`, pct);
      },
    });

    const finalContent = transformZhihuContent(uploadedHtml);

    report("running", "正在写入知乎专栏草稿内容…", 90);
    const patchBody = { title, content: finalContent };
    if (coverUploaded?.url) {
      patchBody.titleImage = coverUploaded.url;
    }

    const updateResp = await fetchWithTimeout(
      `https://zhuanlan.zhihu.com/api/articles/${encodeURIComponent(draftId)}/draft`,
      {
        method: "PATCH",
        credentials: "include",
        headers: {
          "Content-Type": "application/json",
          "x-requested-with": "fetch",
        },
        body: JSON.stringify(patchBody),
      },
      25000
    );
    if (!updateResp.ok) {
      const errTxt = await updateResp.text().catch(() => "");
      throw new Error(`更新知乎草稿失败（HTTP ${updateResp.status}）：${errTxt.slice(0, 140)}`);
    }

    return {
      draftId,
      draftUrl: `https://zhuanlan.zhihu.com/p/${draftId}/edit`,
      accountKey: auth.username || "",
      message: "已保存到知乎专栏草稿箱",
    };
  });
}
