// 百家号（baijiahao.baidu.com）草稿箱适配器
// 参考 Wechatsync baijiahao.ts：纯 HTTP API + __BJH__INIT__AUTH__ 令牌直存草稿箱，支持封面与无封面安全降级 (#595)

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

async function uploadBlobToBaijiahao(blob, filename) {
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
  return { url: String(res.ret.https_url) };
}

async function postBaijiahaoSave(authToken, params) {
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
  try {
    return JSON.parse(jsonStr);
  } catch {
    return { errno: -1, errmsg: `异常响应：${rawText.slice(0, 120)}` };
  }
}

export async function publishBaijiahaoDraft(jobId, article, override = {}, report = () => {}) {
  return withHeaderRules(HEADER_RULES, async () => {
    report("running", "正在检查百家号登录态…", 8);
    const auth = await checkBaijiahaoAuth();
    if (!auth.isAuthenticated) {
      throw new Error("请先在浏览器中登录百家号（baijiahao.baidu.com）后再试");
    }

    report("running", "正在获取百家号编辑凭证…", 18);
    const authToken = await fetchBaijiahaoAuthToken();

    const title = String(override.title || article.title || "未命名文章").trim().slice(0, 64);
    const baseHtml = prepareArticleHtml(article);

    const targetCoverIdx = typeof override.coverMediaIdx === "number" ? override.coverMediaIdx : article.coverMediaIdx;
    const { html: content, coverUploaded } = await processArticleImages({
      html: baseHtml,
      jobId,
      mediaList: article.media || [],
      coverMediaIdx: targetCoverIdx,
      uploadBlob: (blob, filename) => uploadBlobToBaijiahao(blob, filename),
      skipPatterns: ["baijiahao.baidu.com", "bdstatic.com", "bcebos.com"],
      onProgress: (idx, total) => {
        const pct = Math.min(82, 22 + Math.round((idx / Math.max(1, total)) * 58));
        report("running", `正在上传配图到百家号（${idx}/${total}）…`, pct);
      },
    });

    const baseParams = {
      title,
      content,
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
    };

    report("running", "正在保存百家号草稿…", 90);
    let res = null;
    let savedWithCover = false;

    if (coverUploaded?.url) {
      const coverSrc = coverUploaded.url;
      const withCoverParams = {
        ...baseParams,
        "cover_image_source[wide_cover_image_source]": "text",
        cover_layout: "one",
        cover_source: "upload",
        cover_images: JSON.stringify([
          {
            src: coverSrc,
            cropData: {},
            machine_chooseimg: 0,
            isLegal: 0,
            cover_source_tag: "text",
          },
        ]),
        _cover_images_map: JSON.stringify([
          { src: coverSrc, origin_src: coverSrc },
        ]),
      };
      res = await postBaijiahaoSave(authToken, withCoverParams);
      if (res?.errmsg === "success" && res?.ret?.article_id) {
        savedWithCover = true;
      } else {
        // Fallback: save draft without cover fields so article content is never blocked by cover validation.
        res = await postBaijiahaoSave(authToken, baseParams);
      }
    } else {
      res = await postBaijiahaoSave(authToken, baseParams);
    }

    if (res?.errmsg !== "success" || !res?.ret?.article_id) {
      const detail = res?.errmsg || (res?.errno !== undefined ? `errno=${res.errno}` : "未知错误");
      throw new Error(`保存百家号草稿失败（${detail}）`);
    }

    const postId = String(res.ret.article_id);
    return {
      draftId: postId,
      draftUrl: `https://baijiahao.baidu.com/builder/rc/edit?type=news&article_id=${encodeURIComponent(postId)}`,
      accountKey: auth.username || "",
      message: savedWithCover ? "已保存到百家号草稿箱（含封面）" : "已保存到百家号草稿箱",
    };
  });
}
