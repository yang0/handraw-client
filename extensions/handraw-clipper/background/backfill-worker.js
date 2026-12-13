// Isolated On-Demand Full Backfill Worker for Handraw Clipper (#518).
// Runs strictly on its OWN scheduling lane (/api/viral/backfill/worker/*),
// its own alarm, its own busy flag, and its own tab — NEVER blocking or slowing
// down the fast incremental radar worker (radar-worker.js).

import {
  WORKER_VERSION,
  fetchTwitterOpenApiOps,
  getActiveRadarPlatform,
  normalizeBase,
  saveTwitterOpsCache,
  sleep,
  waitForTabComplete,
} from "./radar-worker.js";

const BACKFILL_ALARM_NAME = "handraw-backfill-poll";
let backfillBusy = false;

// Executed in page MAIN world on x.com to resolve userId + profile + first/next GraphQL page.
async function fetchXBackfillPageInPage(handleHint, remoteOps, userIdHint, cursor, pageSize) {
  const BEARER = "AAAAAAAAAAAAAAAAAAAAANRILgAAAAAAnNwIzUejRCOuH5E6I8xnZz4puTs%3D1Zv7ttfk8LF81IUq16cHjhLTvJu4FA33AGWWjCpTnA";
  const DEFAULT_UBSN = {
    queryId: "IGgvgiOx4QZndDHuD3x9TQ",
    features: {
      hidden_profile_subscriptions_enabled: true,
      profile_label_improvements_pcf_label_in_post_enabled: true,
      responsive_web_profile_redirect_enabled: true,
      rweb_tipjar_consumption_enabled: true,
      responsive_web_graphql_exclude_directive_enabled: true,
      verified_phone_label_enabled: false,
      subscriptions_verification_info_is_identity_verified_enabled: true,
      subscriptions_verification_info_verified_since_enabled: true,
      highlights_tweets_tab_ui_enabled: true,
      responsive_web_twitter_article_notes_tab_enabled: true,
      subscriptions_feature_can_gift_premium: true,
      creator_subscriptions_tweet_preview_api_enabled: true,
      responsive_web_graphql_skip_user_profile_image_extensions_enabled: false,
      responsive_web_graphql_timeline_navigation_enabled: true,
    },
    fieldToggles: { withPayments: true, withAuxiliaryUserLabels: true },
  };
  const DEFAULT_UT = {
    queryId: "lrMzG9qPQHpqJdP3AbM-bQ",
    features: {
      rweb_video_screen_enabled: true,
      rweb_cashtags_enabled: true,
      payments_enabled: false,
      profile_label_improvements_pcf_label_in_post_enabled: true,
      responsive_web_profile_redirect_enabled: true,
      rweb_tipjar_consumption_enabled: true,
      verified_phone_label_enabled: false,
      creator_subscriptions_tweet_preview_api_enabled: true,
      responsive_web_graphql_timeline_navigation_enabled: true,
      responsive_web_graphql_skip_user_profile_image_extensions_enabled: false,
      premium_content_api_read_enabled: false,
      communities_web_enable_tweet_community_results_fetch: true,
      c9s_tweet_anatomy_moderator_badge_enabled: true,
      responsive_web_grok_analyze_button_fetch_trends_enabled: false,
      responsive_web_grok_analyze_post_followups_enabled: true,
      rweb_cashtags_composer_attachment_enabled: true,
      responsive_web_jetfuel_frame: true,
      responsive_web_grok_share_attachment_enabled: true,
      responsive_web_grok_annotations_enabled: true,
      articles_preview_enabled: true,
      responsive_web_edit_tweet_api_enabled: true,
      graphql_is_translatable_rweb_tweet_is_translatable_enabled: true,
      view_counts_everywhere_api_enabled: true,
      longform_notetweets_consumption_enabled: true,
      responsive_web_twitter_article_tweet_consumption_enabled: true,
      tweet_awards_web_tipping_enabled: false,
      content_disclosure_indicator_enabled: true,
      content_disclosure_ai_generated_indicator_enabled: true,
      responsive_web_grok_show_grok_translated_post: false,
      responsive_web_grok_analysis_button_from_backend: true,
      post_ctas_fetch_enabled: false,
      freedom_of_speech_not_reach_fetch_enabled: true,
      standardized_nudges_misinfo: true,
      tweet_with_visibility_results_prefer_gql_limited_actions_policy_enabled: true,
      longform_notetweets_rich_text_read_enabled: true,
      longform_notetweets_inline_media_enabled: true,
      responsive_web_grok_image_annotation_enabled: true,
      responsive_web_grok_imagine_annotation_enabled: true,
      responsive_web_grok_community_note_auto_translation_is_enabled: false,
      responsive_web_enhance_cards_enabled: false,
    },
    fieldToggles: {
      withPayments: true,
      withAuxiliaryUserLabels: true,
      withArticleRichContentState: true,
      withArticlePlainText: true,
      withArticleSummaryText: true,
      withArticleVoiceOver: true,
      withGrokAnalyze: true,
      withDisallowedReplyControls: true,
    },
  };

  const getCookie = (name) => {
    const m = String(document.cookie || "").match(new RegExp(`(?:^|;\\s*)${name}=([^;]+)`));
    return m ? decodeURIComponent(m[1]) : "";
  };
  const mergeOp = (cand, fallback) => {
    const qid = cand && typeof cand.queryId === "string" && /^[A-Za-z0-9_-]+$/.test(cand.queryId)
      ? cand.queryId
      : fallback.queryId;
    const hasFeat = cand?.features && typeof cand.features === "object" && Object.keys(cand.features).length > 0;
    const hasToggles = cand?.fieldToggles && typeof cand.fieldToggles === "object" && Object.keys(cand.fieldToggles).length > 0;
    return {
      queryId: qid,
      features: hasFeat ? { ...fallback.features, ...cand.features } : fallback.features,
      fieldToggles: hasToggles ? { ...fallback.fieldToggles, ...cand.fieldToggles } : fallback.fieldToggles,
    };
  };
  const dedupeOps = (list) => {
    const seenQ = new Set();
    const out = [];
    for (const op of list) {
      if (!op || !op.queryId || seenQ.has(op.queryId)) continue;
      seenQ.add(op.queryId);
      out.push(op);
    }
    return out;
  };
  const parseOpFromBundle = (text, opName) => {
    if (!text || !opName) return null;
    const esc = opName.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
    const reA = new RegExp(`queryId:"([A-Za-z0-9_-]+)"[^}]{0,400}operationName:"${esc}"`);
    const reB = new RegExp(`operationName:"${esc}"[^}]{0,400}queryId:"([A-Za-z0-9_-]+)"`);
    const mA = text.match(reA);
    const mB = mA ? null : text.match(reB);
    const m = mA || mB;
    if (!m || typeof m.index !== "number") return null;
    const win = text.slice(Math.max(0, m.index - 500), Math.min(text.length, m.index + 1600));
    const quotedKeys = (src) => (src ? Array.from(src.matchAll(/"([^"]+)"/g)).map((x) => x[1]) : []);
    const toFlags = (keys) => Object.fromEntries(keys.filter(Boolean).map((k) => [k, true]));
    return {
      queryId: m[1],
      features: toFlags(quotedKeys(win.match(/featureSwitches:\[([^\]]*)\]/)?.[1])),
      fieldToggles: toFlags(quotedKeys(win.match(/fieldToggles:\[([^\]]*)\]/)?.[1])),
    };
  };
  const scanBundles = async (opName) => {
    try {
      const rawUrls = Array.from(document.scripts).map((s) => s.src).filter(Boolean).concat(
        performance.getEntriesByType("resource").map((r) => r.name).filter((u) => typeof u === "string" && u.includes("client-web") && u.endsWith(".js")),
      );
      const unique = Array.from(new Set(rawUrls)).filter((u) => /twimg\.com|x\.com|twitter\.com/i.test(u));
      const priority = unique.filter((u) => /\/(?:main|api|bundle\.Profile)\./i.test(u));
      const others = unique.filter((u) => !priority.includes(u));
      const cands = Array.from(new Set([...priority, ...others.slice(0, 10), ...others.slice(-12)])).slice(0, 24);
      for (const u of cands) {
        try {
          const ctrl = new AbortController();
          const t = setTimeout(() => ctrl.abort(), 3000);
          const r = await fetch(u, { signal: ctrl.signal });
          clearTimeout(t);
          if (!r.ok) continue;
          const op = parseOpFromBundle(await r.text(), opName);
          if (op) return op;
        } catch {}
      }
    } catch {}
    return null;
  };
  const buildGqlUrl = (opName, op, variables) => {
    const params = [
      `variables=${encodeURIComponent(JSON.stringify(variables))}`,
      `features=${encodeURIComponent(JSON.stringify(op.features || {}))}`,
    ];
    if (op.fieldToggles && Object.keys(op.fieldToggles).length > 0) {
      params.push(`fieldToggles=${encodeURIComponent(JSON.stringify(op.fieldToggles))}`);
    }
    return `/i/api/graphql/${op.queryId}/${opName}?${params.join("&")}`;
  };
  const gqlCall = async (opName, cands, fallbackDef, variables, headers, discoveredOut) => {
    let lastStatus = 0;
    const tried = new Set();
    const runList = async (list) => {
      for (const rawOp of list) {
        const op = mergeOp(rawOp, fallbackDef);
        if (tried.has(op.queryId)) continue;
        tried.add(op.queryId);
        try {
          const ctrl = new AbortController();
          const t = setTimeout(() => ctrl.abort(), 12000);
          const resp = await fetch(buildGqlUrl(opName, op, variables), { headers, credentials: "include", signal: ctrl.signal });
          clearTimeout(t);
          lastStatus = resp.status;
          if (resp.ok) {
            const json = await resp.json().catch(() => null);
            if (json && typeof json === "object") return { ok: true, data: json, op };
          }
          if (resp.status === 401 || resp.status === 403 || resp.status === 429) {
            return { ok: false, status: resp.status };
          }
        } catch {
          lastStatus = -1;
        }
      }
      return null;
    };
    const r1 = await runList(cands);
    if (r1) return r1;
    const fresh = await scanBundles(opName);
    if (fresh) {
      const merged = mergeOp(fresh, fallbackDef);
      const r2 = await runList([merged]);
      if (r2?.ok) {
        discoveredOut[opName] = merged;
        return r2;
      }
      if (r2) return r2;
    }
    return { ok: false, status: lastStatus };
  };
  const cleanTweetText = (rawText, urlsEntity) => {
    let txt = String(rawText || "");
    if (Array.isArray(urlsEntity)) {
      for (const u of urlsEntity) {
        if (u?.url && u?.display_url) txt = txt.split(u.url).join(u.display_url);
      }
    }
    return txt.replace(/\s*https?:\/\/t\.co\/[A-Za-z0-9]+\s*$/g, "").trim();
  };
  const parseIsoDate = (raw) => {
    if (!raw) return "";
    const d = new Date(raw);
    return Number.isNaN(d.getTime()) ? "" : d.toISOString();
  };

  const ct0 = getCookie("ct0");
  if (!ct0) {
    return { status: "needs_login", error: "Chrome 中未检测到有效的 X 登录态（缺少 ct0 Cookie），请先登录 x.com" };
  }
  const headers = {
    Authorization: `Bearer ${decodeURIComponent(BEARER)}`,
    "X-Csrf-Token": ct0,
    "X-Twitter-Auth-Type": "OAuth2Session",
    "X-Twitter-Active-User": "yes",
  };
  const discoveredOps = {};
  let userId = String(userIdHint || "").trim();
  let screenName = String(handleHint || "").replace(/^@+/, "").trim();
  if (!screenName) {
    const m = location.pathname.match(/^\/([A-Za-z0-9_]{1,30})(?:\/|$)/);
    if (m) screenName = m[1];
  }
  let profile = null;

  if (!userId) {
    const uRes = await gqlCall(
      "UserByScreenName",
      dedupeOps([remoteOps?.UserByScreenName, DEFAULT_UBSN]),
      DEFAULT_UBSN,
      { screen_name: screenName, withSafetyModeUserFields: true },
      headers,
      discoveredOps,
    );
    if (!uRes.ok) {
      return {
        status: uRes.status === 401 || uRes.status === 403 ? "needs_login" : "error",
        error: uRes.status === 429 ? "X 接口触发临时限流 (HTTP 429)，请稍后再试" : `X 用户解析失败 (HTTP ${uRes.status})`,
      };
    }
    const ur = uRes.data?.data?.user?.result;
    if (!ur || ur.__typename === "UserUnavailable") {
      return { status: "error", error: `X 账号 @${screenName} 不存在或已被冻结` };
    }
    userId = String(ur.rest_id || "").trim();
    const core = ur.core || {};
    const legacy = ur.legacy || {};
    screenName = String(core.screen_name || legacy.screen_name || screenName).trim();
    const rawAva = String(ur.avatar?.image_url || legacy.profile_image_url_https || "").trim();
    profile = {
      name: String(core.name || legacy.name || `@${screenName}`).trim(),
      handle: screenName,
      avatarUrl: rawAva ? rawAva.replace(/_normal(\.[A-Za-z0-9]+)?(\?.*)?$/, "_400x400$1$2") : "",
      bio: String(ur.profile_bio?.description || legacy.description || "").trim(),
      followers: Number(ur.relationship_counts?.followers ?? legacy.followers_count ?? legacy.normal_followers_count ?? 0) || 0,
      platformUserId: screenName.toLowerCase(),
    };
  }

  if (!userId) {
    return { status: "error", error: `未能获取 @${screenName} 的用户 ID` };
  }

  const vars = {
    userId,
    count: Math.min(40, Math.max(20, Number(pageSize) || 25)),
    includePromotedContent: false,
    withQuickPromoteEligibilityTweetFields: true,
    withVoice: true,
  };
  if (cursor) vars.cursor = cursor;

  const utRes = await gqlCall(
    "UserTweets",
    dedupeOps([remoteOps?.UserTweets, DEFAULT_UT]),
    DEFAULT_UT,
    vars,
    headers,
    discoveredOps,
  );
  if (!utRes.ok) {
    return {
      status: utRes.status === 401 || utRes.status === 403 ? "needs_login" : "error",
      error: utRes.status === 429 ? "X 全量抓取触发临时限流 (HTTP 429)，已保留已拉取内容" : `X UserTweets 翻页失败 (HTTP ${utRes.status})`,
      profile,
      userId,
      screenName,
    };
  }

  const tlRoot = utRes.data?.data?.user?.result || {};
  const instructionSets = [
    tlRoot.timeline_v2?.timeline?.instructions,
    tlRoot.timeline?.timeline?.instructions,
  ].filter(Array.isArray);

  const seen = new Set();
  const posts = [];
  let nextCursor = "";
  const handleLow = screenName.toLowerCase();

  const visit = (node) => {
    if (!node || typeof node !== "object") return;
    if (typeof node.entryId === "string" && node.entryId.startsWith("promoted-")) return;
    if (
      (node.entryType === "TimelineTimelineCursor" || node.__typename === "TimelineTimelineCursor") &&
      (node.cursorType === "Bottom" || node.cursorType === "ShowMore") &&
      node.value
    ) {
      nextCursor = String(node.value);
    }
    if (node.tweet_results?.result) {
      const rawRes = node.tweet_results.result;
      const tw = rawRes.__typename === "TweetWithVisibilityResults" && rawRes.tweet
        ? rawRes.tweet
        : (rawRes.tweet || rawRes);
      const tLegacy = tw?.legacy || {};
      const tid = String(tw?.rest_id || "").trim();
      if (tid && !seen.has(tid)) {
        seen.add(tid);
        const fullRaw = String(tLegacy.full_text || "");
        const isRT = Boolean(tLegacy.retweeted_status_result || fullRaw.startsWith("RT @"));
        const replyTo = String(tLegacy.in_reply_to_screen_name || "").toLowerCase();
        const isOtherReply = Boolean(replyTo && replyTo !== handleLow);
        if (!isRT && !isOtherReply) {
          const authorObj = tw?.core?.user_results?.result;
          const twHandle = String(authorObj?.core?.screen_name || authorObj?.legacy?.screen_name || screenName).trim();
          const artRes = tw?.article?.article_results?.result;
          const artTitle = String(artRes?.title || "").trim();
          const artPreview = String(artRes?.preview_text || "").trim();
          let artBody = String(artRes?.plain_text || "").trim();
          if (!artBody && Array.isArray(artRes?.content_state?.blocks)) {
            artBody = artRes.content_state.blocks.map((b) => String(b?.text || "").trim()).filter(Boolean).join("\n\n");
          }
          const noteObj = tw?.note_tweet?.note_tweet_results?.result;
          const noteText = String(noteObj?.text || "").trim();
          const baseText = cleanTweetText(noteText || fullRaw, noteObj?.entity_set?.urls || tLegacy?.entities?.urls);
          const bodyAfterTitle = artTitle ? (artBody || artPreview || baseText) : baseText;
          const fullText = artTitle
            ? (bodyAfterTitle && bodyAfterTitle !== artTitle ? `${artTitle}\n\n${bodyAfterTitle}` : artTitle)
            : bodyAfterTitle;
          const lines = fullText.split("\n").map((l) => l.trim()).filter(Boolean);
          const firstLine = (artTitle || lines[0] || `X 推文 ${tid.slice(-6)}`).trim();
          const remainder = artTitle
            ? (bodyAfterTitle && bodyAfterTitle !== artTitle ? bodyAfterTitle : "")
            : (lines.length > 1 ? lines.slice(1).join("\n") : "");

          const mediaUrls = [];
          const seenImg = new Set();
          let coverWidth = 0;
          let coverHeight = 0;
          let isVideo = false;
          const pushImg = (u, w = 0, h = 0) => {
            const clean = String(u || "").trim();
            if (!clean || seenImg.has(clean) || mediaUrls.length >= 9) return;
            seenImg.add(clean);
            if (mediaUrls.length === 0 && w > 0 && h > 0) {
              coverWidth = w;
              coverHeight = h;
            }
            mediaUrls.push(clean);
          };
          const artMedia = artRes?.cover_media?.media_info;
          if (artMedia?.original_img_url) {
            pushImg(artMedia.original_img_url, Number(artMedia.original_img_width) || 0, Number(artMedia.original_img_height) || 0);
          }
          const mediaList = tLegacy?.extended_entities?.media || tLegacy?.entities?.media || [];
          if (Array.isArray(mediaList)) {
            for (const mItem of mediaList) {
              if (mItem?.type === "video" || mItem?.type === "animated_gif") isVideo = true;
              pushImg(mItem?.media_url_https, Number(mItem?.original_info?.width) || 0, Number(mItem?.original_info?.height) || 0);
            }
          }
          posts.push({
            itemId: tid,
            title: firstLine.slice(0, 180),
            summary: remainder.slice(0, 360),
            fullText: fullText.slice(0, 16000),
            sourceUrl: `https://x.com/${twHandle}/status/${tid}`,
            coverUrl: mediaUrls[0] || "",
            mediaUrls,
            coverWidth,
            coverHeight,
            contentType: isVideo ? "video" : "article",
            publishedAt: parseIsoDate(tLegacy.created_at),
            metrics: {
              views: Number(tw?.views?.count) || 0,
              likes: Number(tLegacy.favorite_count) || 0,
              collects: Number(tLegacy.bookmark_count) || 0,
              comments: Number(tLegacy.reply_count) || 0,
              shares: Number(tLegacy.retweet_count) || 0,
              imageCount: mediaUrls.length,
              metricSource: "clipper",
            },
          });
        }
      }
    }
    if (Array.isArray(node)) {
      for (const item of node) visit(item);
      return;
    }
    for (const child of Object.values(node)) {
      if (child && typeof child === "object") visit(child);
    }
  };
  visit(instructionSets.flat());

  return {
    status: "ok",
    profile,
    userId,
    screenName,
    posts,
    nextCursor,
    _discoveredOps: Object.keys(discoveredOps).length > 0 ? discoveredOps : null,
  };
}

// Harvest currently rendered Douyin cards on page (called repeatedly across gentle scroll steps).
function harvestDouyinPageInPage(skipIds = []) {
  const parseCount = (raw) => {
    const s = String(raw || "").replace(/[,+\s]/g, "").trim();
    if (!s) return 0;
    const m = s.match(/([0-9]+(?:\.[0-9]+)?)\s*(亿|万|w|k)?/i);
    if (!m) return 0;
    let n = parseFloat(m[1]);
    if (!Number.isFinite(n)) return 0;
    const u = (m[2] || "").toLowerCase();
    if (u === "亿") n *= 1e8;
    else if (u === "万" || u === "w") n *= 1e4;
    else if (u === "k") n *= 1e3;
    return Math.round(n);
  };
  const bodyText = (document.body?.innerText || "").slice(0, 4000);
  const hasCaptcha = /安全验证|拖动滑块|完成验证|请完成下列验证/.test(bodyText)
    || Boolean(document.querySelector('[class*="captcha"], [id*="captcha"], iframe[src*="verify"]'));
  const links = Array.from(document.querySelectorAll('a[href*="/video/"], a[href*="/note/"]'));
  if (!links.length && hasCaptcha) {
    return { status: "needs_login", error: "抖音全量抓取触发安全验证，请先在 Chrome 过验证" };
  }
  const skipSet = new Set(Array.isArray(skipIds) ? skipIds : []);
  const posts = [];
  for (const a of links) {
    const href = a.href || "";
    const m = href.match(/\/(video|note)\/(\d{10,25})/);
    if (!m) continue;
    const itemId = m[2];
    if (skipSet.has(itemId)) continue;
    skipSet.add(itemId);
    const card = a.closest("li") || a;
    const img = card.querySelector("img");
    const titleNode = card.querySelector("p") || a.querySelector("p");
    let title = (titleNode?.textContent || img?.alt || "").trim();
    if (!title) {
      title = (card.innerText || "").split("\n").map((x) => x.trim()).filter((x) => x && !/^[0-9.,万wW亿]+$/.test(x) && !/置顶/.test(x))[0] || "";
    }
    if (!title) title = `抖音作品 ${itemId.slice(-6)}`;
    let likes = 0;
    for (const sp of card.querySelectorAll("span")) {
      const t = (sp.textContent || "").trim();
      if (/^[0-9]+(?:\.[0-9]+)?[万wW亿kK]?$/.test(t)) {
        const v = parseCount(t);
        if (v > likes) likes = v;
      }
    }
    posts.push({
      itemId,
      title: title.slice(0, 160),
      sourceUrl: `https://www.douyin.com/${m[1]}/${itemId}`,
      coverUrl: img?.currentSrc || img?.src || "",
      coverWidth: img?.naturalWidth || 0,
      coverHeight: img?.naturalHeight || 0,
      contentType: m[1] === "note" ? "note" : "video",
      metrics: { likes, metricSource: "clipper" },
    });
  }
  const reachedEnd = /暂时没有更多了|没有更多作品/.test((document.body?.innerText || "").slice(-800));
  return { status: "ok", posts, reachedEnd };
}

// Harvest currently rendered Xiaohongshu notes on page (called across extra-gentle scroll steps).
function harvestXhsPageInPage(skipIds = []) {
  const parseCount = (raw) => {
    const s = String(raw || "").replace(/[,+\s]/g, "").trim();
    if (!s) return 0;
    const m = s.match(/([0-9]+(?:\.[0-9]+)?)\s*(亿|万|w|k)?/i);
    if (!m) return 0;
    let n = parseFloat(m[1]);
    if (!Number.isFinite(n)) return 0;
    const u = (m[2] || "").toLowerCase();
    if (u === "亿") n *= 1e8;
    else if (u === "万" || u === "w") n *= 1e4;
    else if (u === "k") n *= 1e3;
    return Math.round(n);
  };
  const bodyText = (document.body?.innerText || "").slice(0, 4000);
  const hrefNow = String(location.href || "");
  const hasCaptcha =
    /\/website-login\/captcha|\/404(?:\?|$)/.test(hrefNow) ||
    /安全验证|滑块验证|请通过安全验证|安全限制|访问过于频繁|操作过于频繁|300011|账号异常/.test(bodyText) ||
    Boolean(document.querySelector(".captcha-container, [class*='captcha'], iframe[src*='captcha']"));
  if (hasCaptcha) {
    return { status: "needs_login", error: "小红书触发安全验证或频率限制，已立即停止全量抓取以保护账号（已入库内容已保留）" };
  }
  const skipSet = new Set(Array.isArray(skipIds) ? skipIds : []);
  const posts = [];
  // Prefer DOM cards during deep scrolling since Vue updates DOM dynamically as you scroll.
  const cards = Array.from(document.querySelectorAll("section.note-item"));
  for (const c of cards) {
    const a = c.querySelector('a.cover, a[href*="/explore/"], a[href*="/user/profile/"]');
    const href = a?.href || "";
    const m = href.match(/\/(?:explore|profile\/[^/]+)\/([A-Za-z0-9]{16,32})/);
    const nid = m ? m[1] : "";
    if (!nid || skipSet.has(nid)) continue;
    skipSet.add(nid);
    const img = c.querySelector("img");
    const title = (c.querySelector(".title span, .title, a.title")?.textContent || img?.alt || "").trim() || `小红书笔记 ${nid.slice(-6)}`;
    const likes = parseCount(c.querySelector(".like-wrapper .count, .count")?.textContent || "0");
    posts.push({
      itemId: nid,
      title: title.slice(0, 160),
      sourceUrl: `https://www.xiaohongshu.com/explore/${nid}`,
      coverUrl: img?.currentSrc || img?.src || "",
      coverWidth: img?.naturalWidth || 0,
      coverHeight: img?.naturalHeight || 0,
      contentType: c.querySelector(".play-icon") ? "video" : "note",
      metrics: { likes, metricSource: "clipper" },
    });
  }
  const reachedEnd = /没有更多了|已经到底啦/.test((document.body?.innerText || "").slice(-600));
  return { status: "ok", posts, reachedEnd };
}

// Paginated WeChat MP backfill page fetcher (1 page = count=5 pushes = ~5~15 articles).
async function fetchWechatMpBackfillPageInPage(token, fakeid, beginOffset) {
  const cleanStr = (v) => String(v || "").trim();
  const normUrl = (u) => {
    const s = cleanStr(u);
    if (!s) return "";
    if (s.startsWith("//")) return "https:" + s;
    return s.replace(/^http:\/\//i, "https://");
  };
  const ajaxHeaders = { "X-Requested-With": "XMLHttpRequest", Accept: "application/json, text/javascript, */*; q=0.01" };
  const pubUrl = `/cgi-bin/appmsgpublish?sub=list&search_field=null&begin=${encodeURIComponent(String(beginOffset))}&count=5&query=&fakeid=${encodeURIComponent(fakeid)}&type=101_1&free_publish_type=1&sub_action=list_ex&token=${encodeURIComponent(token)}&lang=zh_CN&f=json&ajax=1`;
  const resp = await fetch(pubUrl, { credentials: "include", headers: ajaxHeaders }).then((r) => r.json()).catch(() => null);
  if (!resp || typeof resp !== "object") {
    return { status: "needs_login", error: "无法访问公众号后台，请确认 Chrome 已登录 mp.weixin.qq.com" };
  }
  const code = Number(resp?.base_resp?.ret || 0);
  if (code === 200003) {
    return { status: "needs_login", error: "公众号后台登录态已过期（200003）" };
  }
  if (code === 200013) {
    return { status: "rate_limited", error: "触发微信频率限制（200013），已自动停止并保留已抓取内容" };
  }
  if (code !== 0) {
    return { status: "error", error: `公众号后台返回错误 (${code})` };
  }
  const posts = [];
  const seen = new Set();
  let totalCount = 0;
  try {
    const pageObj = typeof resp.publish_page === "string" ? JSON.parse(resp.publish_page) : resp.publish_page;
    totalCount = Number(pageObj?.total_count || 0);
    const pubList = Array.isArray(pageObj?.publish_list) ? pageObj.publish_list : [];
    for (const entry of pubList) {
      let info = entry?.publish_info;
      if (typeof info === "string") {
        try { info = JSON.parse(info); } catch { info = null; }
      }
      const ex = Array.isArray(info?.appmsgex) ? info.appmsgex : [];
      for (const it of ex) {
        const link = normUrl(it.link);
        const title = cleanStr(it.title);
        const itemId = cleanStr(it.aid || it.appmsgid || "");
        const key = itemId || link || title;
        if (!key || seen.has(key)) continue;
        seen.add(key);
        const ts = Number(it.update_time || it.create_time || 0);
        posts.push({
          itemId,
          title: title.slice(0, 180),
          summary: cleanStr(it.digest).slice(0, 320),
          sourceUrl: link,
          coverUrl: normUrl(it.cover),
          coverWidth: 900,
          coverHeight: 383,
          contentType: Number(it.item_show_type) === 8 ? "gallery" : "article",
          publishedAt: ts > 0 ? new Date(ts * 1000).toISOString() : "",
          metrics: { metricSource: "clipper" },
        });
      }
    }
  } catch {}
  return { status: "ok", posts, totalCount };
}

async function runSingleBackfillTask(parsedOrigin, cfg, task) {
  const targetItems = Math.max(30, Math.min(200, Number(task.targetItems) || 80));
  const sendProgress = async ({ fetchedCount, message, profile = null, posts = [] }) => {
    const resp = await fetch(`${parsedOrigin}/api/viral/backfill/worker/progress`, {
      method: "POST",
      credentials: "omit",
      signal: AbortSignal.timeout(15000),
      headers: {
        "Content-Type": "application/json",
        "X-Handraw-Clip-Token": cfg.clipToken,
        "X-Handraw-Worker-Version": WORKER_VERSION,
      },
      body: JSON.stringify({
        jobId: task.jobId,
        fetchedCount,
        message,
        workerVersion: WORKER_VERSION,
        profile,
        posts,
      }),
    }).catch(() => null);
    if (!resp || !resp.ok) return false;
    const data = await resp.json().catch(() => ({}));
    return Boolean(data?.canceled);
  };

  // ── 1. X (Twitter) GraphQL Cursor-Paginated Deep Backfill ─────────────────
  if (task.platform === "x_article") {
    let tabId = null;
    try {
      const remoteOpsPromise = fetchTwitterOpenApiOps();
      const tab = await chrome.tabs.create({ url: task.profileUrl, active: false });
      tabId = tab.id;
      const loaded = await waitForTabComplete(tabId, 16000);
      if (!loaded) return { status: "error", error: "X 全量抓取标签页提前关闭" };
      await sleep(1400);

      let remoteOps = await remoteOpsPromise;
      const mHandle = String(task.profileUrl || "").match(/(?:x\.com|twitter\.com)\/([A-Za-z0-9_]{1,30})/i);
      const handleHint = task.platformUserId || (mHandle ? mHandle[1] : "");

      let userId = "";
      let cursor = "";
      let totalFetched = 0;
      let latestProfile = null;
      const seenCursors = new Set();
      const maxPages = Math.min(10, Math.ceil(targetItems / 16) + 2);

      for (let page = 1; page <= maxPages && totalFetched < targetItems; page++) {
        if (page > 1) {
          await sleep(2200 + Math.floor(Math.random() * 800));
        }
        const execRes = await chrome.scripting.executeScript({
          target: { tabId },
          world: "MAIN",
          func: fetchXBackfillPageInPage,
          args: [handleHint, remoteOps, userId, cursor, Math.min(35, targetItems - totalFetched + 8)],
        });
        const r = execRes?.[0]?.result;
        if (!r || typeof r !== "object") {
          if (totalFetched > 0) break;
          return { status: "error", error: "X 全量抓取返回空结果" };
        }
        if (r._discoveredOps) {
          await saveTwitterOpsCache(r._discoveredOps);
          remoteOps = { ...(remoteOps || {}), ...r._discoveredOps };
        }
        if (r.profile) latestProfile = r.profile;
        if (r.userId) userId = r.userId;

        if (r.status !== "ok") {
          if (totalFetched > 0) {
            return {
              status: "ok",
              fetchedCount: totalFetched,
              profile: latestProfile,
              posts: [],
              message: `X 全量抓取已归档 ${totalFetched} 条（提前结束：${r.error || "接口限制"}）`,
            };
          }
          return { status: r.status, error: r.error || "X 全量抓取失败", profile: latestProfile };
        }

        const batch = Array.isArray(r.posts) ? r.posts : [];
        totalFetched += batch.length;
        const canceled = await sendProgress({
          fetchedCount: totalFetched,
          message: `X 独立全量线第 ${page} 页（已扫描 ${totalFetched} / ${targetItems} 条）…`,
          profile: page === 1 ? latestProfile : null,
          posts: batch,
        });
        if (canceled) {
          return { status: "canceled", fetchedCount: totalFetched, profile: latestProfile, posts: [] };
        }
        if (!batch.length || !r.nextCursor || r.nextCursor === cursor || seenCursors.has(r.nextCursor)) {
          break;
        }
        seenCursors.add(r.nextCursor);
        cursor = r.nextCursor;
      }

      return {
        status: "ok",
        fetchedCount: totalFetched,
        profile: latestProfile,
        posts: [],
        message: `X 全量抓取完成，共扫描 ${totalFetched} 条历史推文`,
      };
    } catch (err) {
      return { status: "error", error: err?.message || String(err) };
    } finally {
      if (tabId !== null) await chrome.tabs.remove(tabId).catch(() => {});
    }
  }

  // ── 2. WeChat MP Paginated Deep Backfill ──────────────────────────────────
  if (task.platform === "wechat_article") {
    let tempMpTabId = null;
    try {
      const fakeid = String(task.platformUserId || "").trim();
      if (!fakeid || fakeid.startsWith("name:")) {
        return { status: "error", error: "请先完成一次雷达同步以识别公众号 fakeid，再启动全量抓取" };
      }
      let targetTabId = null;
      let mpToken = "";
      const openTabs = await chrome.tabs.query({ url: "https://mp.weixin.qq.com/*" }).catch(() => []);
      for (const tb of openTabs) {
        try {
          const u = new URL(tb.url || "");
          const tk = u.searchParams.get("token");
          if (tk && u.pathname.startsWith("/cgi-bin/")) {
            targetTabId = tb.id;
            mpToken = tk;
            break;
          }
        } catch {}
      }
      if (!targetTabId || !mpToken) {
        const mpTab = await chrome.tabs.create({ url: "https://mp.weixin.qq.com/", active: false });
        tempMpTabId = mpTab.id;
        await waitForTabComplete(tempMpTabId, 18000);
        await sleep(2200);
        const refreshed = await chrome.tabs.get(tempMpTabId).catch(() => null);
        try {
          const u = new URL(refreshed?.url || "");
          const tk = u.searchParams.get("token");
          if (tk && u.pathname.startsWith("/cgi-bin/")) {
            targetTabId = tempMpTabId;
            mpToken = tk;
          }
        } catch {}
      }
      if (!targetTabId || !mpToken) {
        return { status: "needs_login", error: "请先在 Chrome 登录 mp.weixin.qq.com，再启动公众号全量抓取" };
      }

      let totalFetched = 0;
      const maxPages = Math.min(8, Math.ceil(targetItems / 8));
      for (let p = 0; p < maxPages && totalFetched < targetItems; p++) {
        if (p > 0) {
          // Yield gently if radar lane is touching WeChat MP.
          while (getActiveRadarPlatform() === "wechat_article") await sleep(1500);
          await sleep(4500 + Math.floor(Math.random() * 2000));
        }
        const execRes = await chrome.scripting.executeScript({
          target: { tabId: targetTabId },
          world: "MAIN",
          func: fetchWechatMpBackfillPageInPage,
          args: [mpToken, fakeid, p * 5],
        });
        const r = execRes?.[0]?.result;
        if (!r || typeof r !== "object") break;
        if (r.status === "rate_limited") {
          return {
            status: totalFetched > 0 ? "ok" : "error",
            fetchedCount: totalFetched,
            posts: [],
            error: totalFetched > 0 ? "" : r.error,
            message: totalFetched > 0 ? `公众号全量抓取已保留 ${totalFetched} 篇（遇到 200013 自动停手）` : r.error,
          };
        }
        if (r.status !== "ok") {
          if (totalFetched > 0) break;
          return { status: r.status, error: r.error || "公众号全量抓取失败" };
        }
        const batch = Array.isArray(r.posts) ? r.posts : [];
        if (!batch.length) break;
        totalFetched += batch.length;
        const canceled = await sendProgress({
          fetchedCount: totalFetched,
          message: `公众号独立全量线第 ${p + 1} 页（已扫描 ${totalFetched} / ${targetItems} 篇）…`,
          posts: batch,
        });
        if (canceled) {
          return { status: "canceled", fetchedCount: totalFetched, posts: [] };
        }
      }
      return {
        status: "ok",
        fetchedCount: totalFetched,
        posts: [],
        message: `公众号全量抓取完成，共扫描 ${totalFetched} 篇`,
      };
    } catch (err) {
      return { status: "error", error: err?.message || String(err) };
    } finally {
      if (tempMpTabId !== null) await chrome.tabs.remove(tempMpTabId).catch(() => {});
    }
  }

  // ── 3. Douyin & Xiaohongshu Controlled Multi-Scroll Deep Backfill ─────────
  let tabId = null;
  try {
    const isXhs = task.platform === "xiaohongshu";
    const tab = await chrome.tabs.create({ url: task.profileUrl, active: false });
    tabId = tab.id;
    const loaded = await waitForTabComplete(tabId, 20000);
    if (!loaded) return { status: "error", error: "全量抓取标签页提前关闭" };
    await sleep(isXhs ? 3600 : 2800);

    const seenIds = [];
    const seenSet = new Set();
    let totalFetched = 0;
    let drySteps = 0;
    const maxSteps = isXhs ? 10 : 18;
    const harvestFn = isXhs ? harvestXhsPageInPage : harvestDouyinPageInPage;

    for (let step = 0; step < maxSteps && totalFetched < targetItems; step++) {
      // On Xiaohongshu, yield gently if radar lane happens to run XHS.
      if (isXhs && getActiveRadarPlatform() === "xiaohongshu") {
        await sleep(3000);
      }
      const res = await chrome.scripting.executeScript({
        target: { tabId },
        world: "MAIN",
        func: harvestFn,
        args: [seenIds],
      });
      const r = res?.[0]?.result;
      if (!r || typeof r !== "object") break;
      if (r.status !== "ok") {
        if (totalFetched > 0) {
          return {
            status: "ok",
            fetchedCount: totalFetched,
            posts: [],
            message: `已归档 ${totalFetched} 条（提前保护停止：${r.error || "平台限制"}）`,
          };
        }
        return { status: r.status, error: r.error || "全量抓取失败" };
      }

      const fresh = [];
      for (const p of (r.posts || [])) {
        if (p.itemId && !seenSet.has(p.itemId)) {
          seenSet.add(p.itemId);
          seenIds.push(p.itemId);
          fresh.push(p);
        }
      }
      if (fresh.length > 0) {
        drySteps = 0;
        totalFetched += fresh.length;
        const canceled = await sendProgress({
          fetchedCount: totalFetched,
          message: `${isXhs ? "小红书" : "抖音"}独立全量线深度滚动中（已扫描 ${totalFetched} / ${targetItems} 条）…`,
          posts: fresh,
        });
        if (canceled) {
          return { status: "canceled", fetchedCount: totalFetched, posts: [] };
        }
      } else {
        drySteps++;
      }

      if (r.reachedEnd || drySteps >= 3 || totalFetched >= targetItems) {
        break;
      }

      const scrollPx = isXhs ? (520 + Math.floor(Math.random() * 240)) : (980 + Math.floor(Math.random() * 320));
      await chrome.scripting.executeScript({
        target: { tabId },
        func: (dy) => { try { window.scrollBy({ top: dy, behavior: "smooth" }); } catch {} },
        args: [scrollPx],
      }).catch(() => {});
      await sleep(isXhs ? (2400 + Math.floor(Math.random() * 1200)) : (1300 + Math.floor(Math.random() * 500)));
    }

    if (totalFetched === 0) {
      return { status: "error", error: `未在${isXhs ? "小红书" : "抖音"}主页读取到可归档作品，请确认 Chrome 已登录该平台` };
    }
    return {
      status: "ok",
      fetchedCount: totalFetched,
      posts: [],
      message: `${isXhs ? "小红书" : "抖音"}全量抓取完成，共扫描 ${totalFetched} 条`,
    };
  } catch (err) {
    return { status: "error", error: err?.message || String(err) };
  } finally {
    if (tabId !== null) await chrome.tabs.remove(tabId).catch(() => {});
  }
}

export async function pollBackfillOnce(loadConfig) {
  if (backfillBusy) return { ok: true, busy: true };
  const cfg = await loadConfig();
  const base = normalizeBase(cfg?.clientUrl);
  if (!base || !cfg?.clipToken) return { ok: false, error: "unpaired" };

  let parsedBase;
  try {
    parsedBase = new URL(base);
    if (parsedBase.protocol !== "http:" || !["127.0.0.1", "localhost"].includes(parsedBase.hostname)) {
      return { ok: false, error: "non-local" };
    }
  } catch {
    return { ok: false, error: "bad-url" };
  }

  backfillBusy = true;
  try {
    // Only avoid opening a duplicate tab to the exact same high-risk platform if radar is touching it right now.
    const activeRadarPlat = getActiveRadarPlatform();
    const qs = new URLSearchParams({ v: WORKER_VERSION });
    if (activeRadarPlat === "xiaohongshu" || activeRadarPlat === "wechat_article") {
      qs.set("skip", activeRadarPlat);
    }

    const nextResp = await fetch(`${parsedBase.origin}/api/viral/backfill/worker/next?${qs.toString()}`, {
      method: "GET",
      credentials: "omit",
      signal: AbortSignal.timeout(8000),
      headers: {
        "X-Handraw-Clip-Token": cfg.clipToken,
        "X-Handraw-Worker-Version": WORKER_VERSION,
      },
    }).catch(() => null);
    if (!nextResp || !nextResp.ok) return { ok: false, offline: true };

    const nextData = await nextResp.json().catch(() => ({}));
    const task = nextData?.task || null;
    if (!task || !task.jobId || !task.accountId || !task.profileUrl) {
      return { ok: true, idle: true };
    }

    const res = await runSingleBackfillTask(parsedBase.origin, cfg, task);
    await fetch(`${parsedBase.origin}/api/viral/backfill/worker/report`, {
      method: "POST",
      credentials: "omit",
      signal: AbortSignal.timeout(15000),
      headers: {
        "Content-Type": "application/json",
        "X-Handraw-Clip-Token": cfg.clipToken,
        "X-Handraw-Worker-Version": WORKER_VERSION,
      },
      body: JSON.stringify({
        jobId: task.jobId,
        accountId: task.accountId,
        workerVersion: WORKER_VERSION,
        status: res.status || "ok",
        error: res.error || "",
        message: res.message || "",
        fetchedCount: Number(res.fetchedCount || 0),
        profile: res.profile || null,
        posts: Array.isArray(res.posts) ? res.posts : [],
      }),
    }).catch(() => {});

    // Check if another backfill job is queued after a brief breather.
    setTimeout(() => void pollBackfillOnce(loadConfig), 6000);
    return { ok: true, jobId: task.jobId, status: res.status || "ok" };
  } finally {
    backfillBusy = false;
  }
}

export function initBackfillWorker(loadConfig) {
  const ensureAlarm = () => {
    try {
      chrome.alarms.create(BACKFILL_ALARM_NAME, { periodInMinutes: 1 });
    } catch {}
  };
  ensureAlarm();
  chrome.runtime.onInstalled.addListener(() => {
    ensureAlarm();
    void pollBackfillOnce(loadConfig);
  });
  chrome.runtime.onStartup.addListener(() => {
    ensureAlarm();
    void pollBackfillOnce(loadConfig);
  });
  chrome.alarms.onAlarm.addListener((alarm) => {
    if (alarm?.name === BACKFILL_ALARM_NAME) {
      void pollBackfillOnce(loadConfig);
    }
  });
  void pollBackfillOnce(loadConfig);
}
