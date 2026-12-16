// 百家号（baijiahao.baidu.com）草稿箱适配器
// 参考 Wechatsync / MultiPost：纯 HTTP API + __BJH__INIT__AUTH__ 令牌 + 封面裁剪上传直存草稿箱 (#595)

import { withHeaderRules, fetchWithTimeout } from "../dnr.js";
import { prepareArticleHtml, processArticleImages } from "./html-utils.js";

const BAIJIAHAO_LOGIN_URL = "https://baijiahao.baidu.com/builder/theme/bjh/login";

const HEADER_RULES = [
  {
    urlFilter: "*://baijiahao.baidu.com/*",
    headers: {
      Origin: "https://baijiahao.baidu.com",
      Referer: "https://baijiahao.baidu.com/",
    },
    resourceTypes: ["xmlhttprequest", "other"],
  },
];

export async function checkBaijiahaoAuth() {
  try {
    return await withHeaderRules(HEADER_RULES, async () => {
      const resp = await fetchWithTimeout(
        `https://baijiahao.baidu.com/builder/app/appinfo?_=${Date.now()}`,
        { method: "GET", credentials: "include" },
        15000
      );
      if (!resp.ok) {
        return { platform: "baijiahao", isAuthenticated: false, loginUrl: BAIJIAHAO_LOGIN_URL };
      }
      const res = await resp.json().catch(() => ({}));
      if (res?.errmsg === "success" && res?.data?.user) {
        const u = res.data.user;
        return {
          platform: "baijiahao",
          isAuthenticated: true,
          username: u.name || "百家号作者",
          avatar: u.avatar || "",
          loginUrl: BAIJIAHAO_LOGIN_URL,
        };
      }
      return { platform: "baijiahao", isAuthenticated: false, loginUrl: BAIJIAHAO_LOGIN_URL };
    });
  } catch (err) {
    return {
      platform: "baijiahao",
      isAuthenticated: false,
      error: err?.message || "检查百家号登录态失败",
      loginUrl: BAIJIAHAO_LOGIN_URL,
    };
  }
}

async function fetchBaijiahaoAuthToken() {
  const resp = await fetchWithTimeout(
    "https://baijiahao.baidu.com/builder/rc/edit",
    { method: "GET", credentials: "include" },
    20000
  );
  const html = await resp.text();
  const match = html.match(/window\.__BJH__INIT__AUTH__\s*=\s*['"]([^'"]+)['"]/);
  if (!match?.[1]) {
    throw new Error("未获取到百家号编辑令牌，请先登录百家号后台（baijiahao.baidu.com）");
  }
  return match[1];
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

function calcCropParams(width, height, ratio) {
  const w0 = Math.max(1, Number(width) || 900);
  const h0 = Math.max(1, Number(height) || 600);
  let w;
  let h;
  let x;
  let y;
  if (w0 / h0 > ratio) {
    h = h0;
    w = Math.max(1, Math.floor(h0 * ratio));
    y = 0;
    x = Math.max(0, Math.floor((w0 - w) / 2));
  } else {
    w = w0;
    h = Math.max(1, Math.floor(w0 / ratio));
    x = 0;
    y = Math.max(0, Math.floor((h0 - h) / 2));
  }
  return { x, y, w, h };
}

async function cropBaijiahaoCover(src, crop) {
  try {
    const fd = new FormData();
    fd.append("auto", "true");
    fd.append("x", String(crop.x));
    fd.append("y", String(crop.y));
    fd.append("w", String(crop.w));
    fd.append("h", String(crop.h));
    fd.append("src", src);
    fd.append("type", "newsRow");
    fd.append("cutting_type", "cover_image");
    const resp = await fetchWithTimeout(
      "https://baijiahao.baidu.com/pcui/Picture/CuttingPicproxy",
      { method: "POST", credentials: "include", body: fd },
      25000
    );
    if (!resp.ok) return src;
    const res = await resp.json().catch(() => ({}));
    if (res?.errno === 0 && res?.data?.https_src) {
      return String(res.data.https_src);
    }
  } catch {}
  return src;
}

async function uploadBlobToBaijiahao(blob, filename) {
  const dims = await readImageDimensions(blob);
  const formData = new FormData();
  formData.append("media", blob, filename || "image.jpg");
  formData.append("type", "image");
  formData.append("app_id", "1589639493090963");
  formData.append("is_waterlog", "1");
  formData.append("save_material", "1");
  formData.append("no_compress", "0");
  formData.append("is_events", "");
  formData.append("article_type", "news");

  const resp = await fetchWithTimeout(
    "https://baijiahao.baidu.com/pcui/picture/uploadproxy",
    { method: "POST", credentials: "include", body: formData },
    45000
  );
  const res = await resp.json().catch(() => ({}));
  if (res?.errmsg !== "success" || !res?.ret?.https_url) {
    throw new Error(res?.errmsg || "上传图片到百家号失败");
  }
  return {
    url: String(res.ret.https_url),
    width: dims.width,
    height: dims.height,
  };
}

export async function publishBaijiahaoDraft(jobId, article, override = {}, report = () => {}) {
  return withHeaderRules(HEADER_RULES, async () => {
    report("running", "正在检查百家号登录态…", 8);
    const auth = await checkBaijiahaoAuth();
    if (!auth.isAuthenticated) {
      throw new Error("请先在浏览器中登录百家号（baijiahao.baidu.com）后再试");
    }

    report("running", "正在获取百家号编辑凭证…", 16);
    const authToken = await fetchBaijiahaoAuthToken();

    const title = String(override.title || article.title || "未命名文章").trim().slice(0, 64);
    const abstract = String(override.summary || article.summary || "").trim().slice(0, 120);
    const baseHtml = prepareArticleHtml(article);

    const { html: content, coverUploaded } = await processArticleImages({
      html: baseHtml,
      jobId,
      mediaList: article.media || [],
      uploadBlob: (blob, filename) => uploadBlobToBaijiahao(blob, filename),
      skipPatterns: ["baijiahao.baidu.com", "bdstatic.com", "bcebos.com"],
      onProgress: (idx, total) => {
        const pct = Math.min(76, 20 + Math.round((idx / Math.max(1, total)) * 54));
        report("running", `正在上传配图到百家号（${idx}/${total}）…`, pct);
      },
    });

    const params = {
      title,
      content,
      abstract,
      feed_cat: "1",
      len: String(content.length),
      activity_list: JSON.stringify([{ id: 408, is_checked: 0 }]),
      source_reprinted_allow: "0",
      original_status: "0",
      original_handler_status: "1",
      isBeautify: "false",
      subtitle: "",
      bjhtopic_id: "",
      bjhtopic_info: "",
      type: "news",
      source: "upload",
    };

    if (coverUploaded?.url) {
      report("running", "正在裁剪并设置百家号文章封面…", 82);
      const hCrop = calcCropParams(coverUploaded.width, coverUploaded.height, 1.5);
      const vCrop = calcCropParams(coverUploaded.width, coverUploaded.height, 0.75);
      const [hCoverUrl, vCoverUrl] = await Promise.all([
        cropBaijiahaoCover(coverUploaded.url, hCrop),
        cropBaijiahaoCover(coverUploaded.url, vCrop),
      ]);
      params.cover_layout = "one";
      params.cover_source = "upload";
      params["cover_image_source[wide_cover_image_source]"] = "local";
      params.vertical_cover = vCoverUrl;
      params.cover_images = JSON.stringify([
        {
          src: hCoverUrl,
          cropData: { x: hCrop.x, y: hCrop.y, width: hCrop.w, height: hCrop.h },
          machine_chooseimg: 0,
          isLegal: 1,
          cover_source_tag: "local",
        },
      ]);
      params._cover_images_map = JSON.stringify([
        { src: hCoverUrl, origin_src: coverUploaded.url },
      ]);
      params.cover_images_map = JSON.stringify([{ src: hCoverUrl }]);
    }

    report("running", "正在保存百家号草稿…", 90);
    const saveResp = await fetchWithTimeout(
      "https://baijiahao.baidu.com/pcui/article/save?callback=bjhdraft",
      {
        method: "POST",
        credentials: "include",
        headers: {
          "Content-Type": "application/x-www-form-urlencoded",
          token: authToken,
        },
        body: new URLSearchParams(params),
      },
      25000
    );

    const rawText = await saveResp.text();
    const jsonStr = rawText.trim().replace(/^bjhdraft\(/, "").replace(/\);?$/, "");
    let res;
    try {
      res = JSON.parse(jsonStr);
    } catch {
      throw new Error(`百家号返回了异常响应：${rawText.slice(0, 120)}`);
    }

    if (res?.errmsg !== "success" || !res?.ret?.article_id) {
      throw new Error(res?.errmsg || "保存百家号草稿失败");
    }

    const postId = String(res.ret.article_id);
    return {
      draftId: postId,
      draftUrl: `https://baijiahao.baidu.com/builder/rc/edit?type=news&article_id=${encodeURIComponent(postId)}`,
      accountKey: auth.username || "",
      message: coverUploaded?.url ? "已保存到百家号草稿箱（含封面）" : "已保存到百家号草稿箱",
    };
  });
}
