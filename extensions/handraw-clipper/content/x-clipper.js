(() => {
  const MARK_ATTR = "data-handraw-clipper-bound";
  const SHOW_MORE_TEXT_RE = /^(显示更多|Show more|もっと見る|もっと表示|Mostrar más|Voir plus|Mehr anzeigen)$/i;
  const PROMPT_IN_REPLY_RE = /评论区|楼下|回复里|回复中|评论里|评论中|见评论|在评论|看评论|附评论|置顶评论|提示词在|提示在|提示如下|咒语在|下方|prompt\b.{0,30}(below|reply|replies|comment|comments|thread|👇|⬇️|⬇|↓)|in the (reply|replies|comments)|reply below|thread below|check (the )?comments|👇|⬇️|⬇|↓|🧵/i;
  const DISCOVER_MORE_RE = /^(Discover more|发现更多|More posts|相关帖子|更多帖子|You might also like|你可能还喜欢)$/i;
  const X_BEARER = "AAAAAAAAAAAAAAAAAAAAANRILgAAAAAAnNwIzUejRCOuH5E6I8xnZz4puTs%3D1Zv7ttfk8LF81IUq16cHjhLTvJu4FA33AGWWjCpTnA";
  const X_TWEET_DETAIL_FEATURES = {
    rweb_video_screen_enabled: false,
    payments_enabled: false,
    profile_label_improvements_pcf_label_in_post_enabled: true,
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
    responsive_web_jetfuel_frame: true,
    responsive_web_grok_share_attachment_enabled: true,
    articles_preview_enabled: true,
    responsive_web_edit_tweet_api_enabled: true,
    graphql_is_translatable_rweb_tweet_is_translatable_enabled: true,
    view_counts_everywhere_api_enabled: true,
    longform_notetweets_consumption_enabled: true,
    responsive_web_twitter_article_tweet_consumption_enabled: true,
    tweet_awards_web_tipping_enabled: false,
    responsive_web_grok_show_grok_translated_post: false,
    responsive_web_grok_analysis_button_from_backend: true,
    creator_subscriptions_quote_tweet_preview_enabled: false,
    freedom_of_speech_not_reach_fetch_enabled: true,
    standardized_nudges_misinfo: true,
    tweet_with_visibility_results_prefer_gql_limited_actions_policy_enabled: true,
    longform_notetweets_rich_text_read_enabled: true,
    longform_notetweets_inline_media_enabled: true,
    responsive_web_grok_image_annotation_enabled: true,
    responsive_web_grok_imagine_annotation_enabled: true,
    responsive_web_grok_community_note_auto_translation_is_enabled: false,
    responsive_web_enhance_cards_enabled: false,
    rweb_lists_timeline_redesign_enabled: true,
    responsive_web_twitter_blue_verified_badge_is_enabled: true,
    tweetypie_unmention_optimization_enabled: true,
    vibe_api_enabled: true,
    responsive_web_text_conversations_enabled: false,
    interactive_text_enabled: true,
    blue_business_profile_image_shape_enabled: true,
  };
  const X_FIELD_TOGGLES = {
    withArticleRichContentState: true,
    withArticlePlainText: false,
    withGrokAnalyze: false,
    withDisallowedReplyControls: false,
  };

  let cachedTweetDetailQid = "";

  function readCookie(name) {
    try {
      const m = document.cookie.match(new RegExp(`(?:^|;\\s*)${name}=([^;]+)`));
      return m ? decodeURIComponent(m[1]).trim() : "";
    } catch {
      return "";
    }
  }

  async function discoverTweetDetailQid() {
    if (cachedTweetDetailQid) return cachedTweetDetailQid;
    try {
      const scripts = Array.from(document.querySelectorAll('script[src*="abs.twimg.com/responsive-web/client-web/"]'))
        .map((s) => s.src)
        .sort((a, b) => (b.includes("/main.") ? 1 : 0) - (a.includes("/main.") ? 1 : 0));
      for (const src of scripts.slice(0, 4)) {
        try {
          const resp = await fetch(src, { cache: "force-cache" });
          if (!resp.ok) continue;
          const text = await resp.text();
          const m = text.match(/queryId:"([A-Za-z0-9_-]+)",operationName:"TweetDetail"/);
          if (m) {
            cachedTweetDetailQid = m[1];
            return cachedTweetDetailQid;
          }
        } catch {}
      }
    } catch {}
    return "";
  }

  const PROMPT_IN_REPLY_EXPLICIT_RE = /评论区|楼下|回复里|回复中|评论里|评论中|见评论|在评论|看评论|附评论|置顶评论|prompt\b.{0,30}(below|reply|replies|comment|comments|thread)|in the (reply|replies|comments)|reply below|thread below|check (the )?comments/i;
  const PROMPT_INLINE_HEADER_RE = /(?:^|\n)\s*(?:ref\.?\s*)?(?:prompt|提示词|咒语)\s*(?:[:：]|👇[\u{1F3FB}-\u{1F3FF}]?|⬇️|⬇|↓|\n)/iu;
  const PROMPT_SIGNAL_RE = /(prompt|提示词|咒语|构图|光影|色调|画幅|镜头|插画|海报|写实|人像|风格|9:16|3:4|16:9|4:5|1:1|photorealistic|cinematic|editorial|illustration|composition|lighting|camera|portrait|poster|--ar\b)/i;
  const CHATTER_REPLY_RE = /^(?:thanks|thank\s*you|thx|tysm|appreciate\s+it|glad\s+you\s+like|you'?re\s+welcome|welcome|haha|lol|lmao|nice\s+one|awesome|agreed|definitely|truly|cheers|love\s+it|sure|yes|yeah|yep|nope|谢谢|多谢|感谢|哈哈|是的呢|是的|对的|不错|确实|谦虚了|点个关注|欢迎|可以的|太强了|必须得|很舒服|后面可以考虑)/i;

  function isChatterOrStrangerReplyText(text, authorHandle) {
    const t = String(text || "").trim();
    if (!t || t.length < 6) return true;
    const authorNorm = String(authorHandle || "").trim().toLowerCase().replace(/^@/, "");
    // Replies starting with @otherHandle are direct conversations with commenters, not self-reply prompts (#229).
    const leadingMention = t.match(/^@([A-Za-z0-9_]{1,30})\b/);
    if (leadingMention) {
      const target = leadingMention[1].toLowerCase();
      if (!authorNorm || target !== authorNorm) {
        return true;
      }
    }
    if (t.length <= 100 && !PROMPT_SIGNAL_RE.test(t) && CHATTER_REPLY_RE.test(t)) {
      return true;
    }
    return false;
  }

  function mainTweetAlreadyHasPrompt(mainText) {
    const t = String(mainText || "").trim();
    if (!t) return false;
    const m = PROMPT_INLINE_HEADER_RE.exec(t);
    if (m) {
      const after = t.slice(m.index + m[0].length).trim();
      if (after.length >= 80 && !PROMPT_IN_REPLY_EXPLICIT_RE.test(after.slice(0, 60))) {
        return true;
      }
    }
    // Long descriptive tweet with prompt cues and no explicit "in comments" pointer
    if (t.length >= 260 && PROMPT_SIGNAL_RE.test(t) && !PROMPT_IN_REPLY_EXPLICIT_RE.test(t)) {
      return true;
    }
    return false;
  }

  function isReplyingToOtherUserInDom(article, authorHandle) {
    if (!article) return false;
    const authorNorm = String(authorHandle || "").trim().toLowerCase().replace(/^@/, "");
    const tweetTextEl = article.querySelector('[data-testid="tweetText"]');
    // Inspect reply context line ("Replying to @xxx" / "回复 @xxx") that appears above tweetText
    const candidates = Array.from(article.querySelectorAll("div, span"));
    for (const el of candidates) {
      if (tweetTextEl && (el === tweetTextEl || tweetTextEl.contains(el) || el.contains(tweetTextEl))) continue;
      if (isInsideQuotedTweet(el, article)) continue;
      const txt = (el.textContent || "").trim();
      if (!txt || txt.length > 120) continue;
      if (!/(?:Replying to|回复)\s+@/i.test(txt)) continue;
      const handles = Array.from(txt.matchAll(/@([A-Za-z0-9_]{1,30})/g)).map((m) => m[1].toLowerCase());
      if (handles.some((h) => !authorNorm || h !== authorNorm)) {
        return true;
      }
    }
    return false;
  }

  function extractGqlTweetNode(rawResult) {
    if (!rawResult || typeof rawResult !== "object") return null;
    const tr = rawResult.__typename === "TweetWithVisibilityResults" ? rawResult.tweet : rawResult;
    if (!tr || typeof tr !== "object") return null;
    const legacy = tr.legacy || {};
    const userRes = tr.core?.user_results?.result || {};
    const screenName = userRes.core?.screen_name || userRes.legacy?.screen_name || "";
    const noteText = tr.note_tweet?.note_tweet_results?.result?.text || "";
    const fullText = String(noteText || legacy.full_text || "").trim();
    const tid = String(tr.rest_id || legacy.id_str || "").trim();
    const inReplyToStatusId = String(legacy.in_reply_to_status_id_str || "").trim();
    const inReplyToScreenName = String(legacy.in_reply_to_screen_name || "").trim();
    if (!tid && !fullText) return null;
    return { id: tid, screenName, text: fullText, inReplyToStatusId, inReplyToScreenName };
  }

  // Fast in-page X GraphQL TweetDetail fetch (#222): grabs complete Note Tweet main
  // text + all author self-replies in ~250ms with zero background-tab throttling.
  async function fetchAuthorRepliesViaGraphQL(sourceUrl, expectedAuthor) {
    const m = String(sourceUrl || "").match(/\/status\/(\d+)/i);
    if (!m) return null;
    const statusId = m[1];
    const ct0 = readCookie("ct0");
    if (!ct0) return null;
    const qid = await discoverTweetDetailQid();
    if (!qid) return null;

    const variables = {
      focalTweetId: statusId,
      with_rux_injections: false,
      rankingMode: "Relevance",
      includePromotedContent: true,
      withCommunity: true,
      withQuickPromoteEligibilityTweetFields: true,
      withBirdwatchNotes: true,
      withVoice: true,
    };
    const qs = new URLSearchParams({
      variables: JSON.stringify(variables),
      features: JSON.stringify(X_TWEET_DETAIL_FEATURES),
      fieldToggles: JSON.stringify(X_FIELD_TOGGLES),
    });
    const ctrl = new AbortController();
    const timer = setTimeout(() => ctrl.abort(), 8000);
    try {
      const resp = await fetch(`/i/api/graphql/${qid}/TweetDetail?${qs.toString()}`, {
        method: "GET",
        credentials: "include",
        headers: {
          authorization: `Bearer ${X_BEARER}`,
          "x-csrf-token": ct0,
          "x-twitter-auth-type": "OAuth2Session",
          "x-twitter-active-user": "yes",
        },
        signal: ctrl.signal,
      });
      if (!resp.ok) return null;
      const data = await resp.json();
      const instructions = data?.data?.threaded_conversation_with_injections_v2?.instructions || [];
      const nodes = [];
      for (const instr of instructions) {
        for (const entry of instr?.entries || []) {
          const content = entry?.content || {};
          if (content.itemContent?.tweet_results?.result) {
            const n = extractGqlTweetNode(content.itemContent.tweet_results.result);
            if (n) nodes.push(n);
          }
          if (Array.isArray(content.items)) {
            for (const it of content.items) {
              const r = it?.item?.itemContent?.tweet_results?.result;
              if (r) {
                const n = extractGqlTweetNode(r);
                if (n) nodes.push(n);
              }
            }
          }
        }
      }
      if (!nodes.length) return null;
      const focalIdx = nodes.findIndex((n) => n.id === statusId);
      const focal = focalIdx >= 0 ? nodes[focalIdx] : nodes[0];
      const authorNorm = String(focal.screenName || expectedAuthor || "").trim().toLowerCase().replace(/^@/, "");
      const mainText = focal.text || "";
      const seen = new Set([mainText]);
      const selfThreadIds = new Set([statusId]);
      const replyTexts = [];
      const replyUrls = [];
      const start = focalIdx >= 0 ? focalIdx + 1 : 1;
      for (let i = start; i < nodes.length; i++) {
        const n = nodes[i];
        const sn = String(n.screenName || "").trim().toLowerCase().replace(/^@/, "");
        if (!authorNorm || sn !== authorNorm) continue;
        // Strict self-reply chain check (#229): exclude author's casual replies to other commenters
        const replyToSn = String(n.inReplyToScreenName || "").trim().toLowerCase().replace(/^@/, "");
        if (replyToSn && replyToSn !== authorNorm) continue;
        if (n.inReplyToStatusId && !selfThreadIds.has(n.inReplyToStatusId)) continue;
        if (!n.text || n.text.length < 6 || seen.has(n.text)) continue;
        if (isChatterOrStrangerReplyText(n.text, authorNorm)) continue;
        seen.add(n.text);
        if (n.id) selfThreadIds.add(n.id);
        replyTexts.push(n.text);
        if (n.id) replyUrls.push(`https://x.com/${n.screenName || authorNorm}/status/${n.id}`);
        if (replyTexts.length >= 3) break;
      }
      return {
        mainText,
        replyTexts,
        replyUrls,
        author: focal.screenName ? `@${focal.screenName}` : expectedAuthor,
      };
    } catch {
      return null;
    } finally {
      clearTimeout(timer);
    }
  }

  function normalizeTwimgUrl(rawUrl) {
    try {
      const u = new URL(rawUrl);
      if (u.hostname.includes("pbs.twimg.com")) {
        u.searchParams.set("name", "large");
      }
      return u.toString();
    } catch {
      return rawUrl;
    }
  }

  function isStatusDetailPage() {
    return /^\/[^/]+\/status\/\d+/i.test(location.pathname || "");
  }

  function extractCanonicalStatusUrl(article) {
    const timeEl = article.querySelector("time");
    const timeLink = timeEl ? timeEl.closest('a[href*="/status/"]') : null;
    const fallbackLink = article.querySelector('a[href*="/status/"]');
    const rawHref = (timeLink && timeLink.href) || (fallbackLink && fallbackLink.href) || location.href;
    try {
      const u = new URL(rawHref);
      const m = u.pathname.match(/^\/([^/]+)\/status\/(\d+)/);
      if (m) {
        return `https://x.com/${m[1]}/status/${m[2]}`;
      }
      return u.toString();
    } catch {
      return rawHref;
    }
  }

  function extractAuthorHandle(article) {
    const userNameBox = article.querySelector('[data-testid="User-Name"]');
    if (userNameBox) {
      const m = (userNameBox.innerText || "").match(/@[A-Za-z0-9_]+/);
      if (m) return m[0];
    }
    const statusUrl = extractCanonicalStatusUrl(article);
    const m = statusUrl.match(/x\.com\/([^/]+)\/status\//i);
    return m ? `@${m[1]}` : "";
  }

  function sameHandle(a, b) {
    const na = String(a || "").trim().toLowerCase().replace(/^@/, "");
    const nb = String(b || "").trim().toLowerCase().replace(/^@/, "");
    return Boolean(na && nb && na === nb);
  }

  function isInsideQuotedTweet(node, article) {
    if (!node || !article) return false;
    const primaryUserHeader = article.querySelector('[data-testid="User-Name"]');
    let cur = node.parentElement;
    while (cur && cur !== article) {
      if (cur.getAttribute("data-testid") === "quoteTweet") return true;
      if (cur.getAttribute("role") === "link" && cur.getAttribute("tabindex") === "0") {
        const nestedUser = cur.querySelector('[data-testid="User-Name"]');
        if (nestedUser && nestedUser !== primaryUserHeader) return true;
      }
      cur = cur.parentElement;
    }
    return false;
  }

  function queryTweetArticles() {
    const legacy = document.querySelectorAll('article[data-testid="tweet"]');
    if (legacy.length > 0) return Array.from(legacy);
    return Array.from(document.querySelectorAll("article")).filter((a) =>
      Boolean(a.querySelector('[data-engagement-action="reply"], a[href*="/status/"]'))
    );
  }

  function findEngagementBar(article) {
    const byAction = article.querySelector('[role="group"][id$="-counts"]');
    if (byAction) return { bar: byAction, isXWeb: true };
    const groups = article.querySelectorAll('[role="group"]');
    for (const g of groups) {
      if (g.querySelector('[data-engagement-action="reply"], [data-engagement-action="like"]')) {
        return { bar: g, isXWeb: true };
      }
      if (g.querySelector('[data-testid="reply"], [data-testid="like"], [data-testid="retweet"]')) {
        return { bar: g, isXWeb: false };
      }
    }
    return { bar: null, isXWeb: false };
  }

  function readTweetText(article) {
    const allNodes = Array.from(article.querySelectorAll('[data-testid="tweetText"]'));
    if (allNodes.length > 0) {
      const ownNodes = allNodes.filter((n) => !isInsideQuotedTweet(n, article));
      const useNodes = ownNodes.length > 0 ? ownNodes : allNodes.slice(0, 1);
      return useNodes
        .map((n) => (n.innerText || n.textContent || "").trim())
        .filter(Boolean)
        .join("\n\n");
    }
    // New x-web rewrite (no data-testid): extract visible body text excluding chrome & engagement bar.
    const { bar } = findEngagementBar(article);
    const clone = article.cloneNode(true);
    for (const sel of [
      '[role="group"]',
      'button',
      '[data-post-avatar]',
      'time',
      'video',
      'svg',
      '[class*="handraw-x-"]',
    ]) {
      for (const n of clone.querySelectorAll(sel)) n.remove();
    }
    // Remove leading @handle / display name lines if repeated in header
    const lines = String(clone.innerText || clone.textContent || "")
      .replace(/\r/g, "")
      .split("\n")
      .map((l) => l.trim())
      .filter((l) => l && !SHOW_MORE_TEXT_RE.test(l) && !/^(翻译自|显示原文|关于自动翻译|来自 .+ 的广告)$/.test(l));
    if (!lines.length && bar) return "";
    // Drop first 2 header lines when second line is @handle
    if (lines.length >= 2 && /^@[A-Za-z0-9_]+$/.test(lines[1])) {
      return lines.slice(2).join("\n");
    }
    return lines.join("\n");
  }

  function extractImages(article) {
    const allImgs = Array.from(article.querySelectorAll('img[src*="pbs.twimg.com/media"]'));
    const ownImgs = allImgs.filter((im) => !isInsideQuotedTweet(im, article));
    const useImgs = ownImgs.length > 0 ? ownImgs : allImgs;
    return useImgs
      .map((img) => normalizeTwimgUrl(img.src))
      .filter(Boolean);
  }

  function findShowMoreControl(article) {
    const byTestId = article.querySelector('[data-testid="tweet-text-show-more-link"]');
    if (byTestId) return byTestId;
    const candidates = article.querySelectorAll('button, [role="button"], a');
    for (const el of candidates) {
      const txt = (el.textContent || "").trim();
      if (SHOW_MORE_TEXT_RE.test(txt)) return el;
    }
    return null;
  }

  function isSafeInlineExpandControl(ctrl) {
    if (!ctrl) return false;
    // Never click an <a href="..."> that would navigate the timeline tab away.
    if (ctrl.tagName === "A" && ctrl.getAttribute("href")) return false;
    const parentLink = ctrl.closest("a[href]");
    if (parentLink && parentLink.getAttribute("href")) return false;
    return true;
  }

  async function tryExpandTweetInline(article) {
    const ctrl = findShowMoreControl(article);
    if (!ctrl) return { expanded: false, stillTruncated: false };
    if (!isSafeInlineExpandControl(ctrl)) {
      return { expanded: false, stillTruncated: true };
    }
    const beforeLen = readTweetText(article).length;
    ctrl.click();
    const expanded = await new Promise((resolve) => {
      let done = false;
      const finish = (ok) => {
        if (done) return;
        done = true;
        clearTimeout(timer);
        obs.disconnect();
        resolve(ok);
      };
      const check = () => {
        const afterLen = readTweetText(article).length;
        const stillHasCtrl = Boolean(findShowMoreControl(article));
        if (afterLen > beforeLen || !stillHasCtrl) {
          finish(true);
        }
      };
      const obs = new MutationObserver(check);
      obs.observe(article, { childList: true, subtree: true, characterData: true });
      const timer = setTimeout(() => finish(readTweetText(article).length > beforeLen), 1800);
      check();
    });
    const stillTruncated = Boolean(findShowMoreControl(article)) || !expanded;
    return { expanded, stillTruncated };
  }

  function reachedDiscoverMoreBoundary(prevArticle, nextArticle) {
    if (!prevArticle || !nextArticle) return false;
    const prevCell = prevArticle.closest('[data-testid="cellInnerDiv"]');
    const nextCell = nextArticle.closest('[data-testid="cellInnerDiv"]');
    if (!prevCell || !nextCell || prevCell.parentElement !== nextCell.parentElement) return false;
    let cur = prevCell.nextElementSibling;
    let steps = 0;
    while (cur && cur !== nextCell && steps < 12) {
      const txt = (cur.innerText || cur.textContent || "").trim();
      if (txt && txt.length < 40 && DISCOVER_MORE_RE.test(txt)) return true;
      cur = cur.nextElementSibling;
      steps++;
    }
    return false;
  }

  async function collectAuthorRepliesFromDom(article, authorHandle, mainText) {
    // Only harvest replies from DOM on a status detail page (#222). On profile/home
    // timelines, adjacent tweets by the same author are unrelated posts — let the
    // serialized background detail-tab fetcher pull real comment-section replies instead.
    if (!authorHandle || !isStatusDetailPage()) return { replyTexts: [], replyUrls: [] };
    const all = queryTweetArticles();
    const idx = all.indexOf(article);
    if (idx < 0) return { replyTexts: [], replyUrls: [] };

    const replyTexts = [];
    const replyUrls = [];
    const seen = new Set([mainText.trim()]);
    const maxLookahead = 18;
    let prevArt = article;

    for (let i = idx + 1; i < all.length && i <= idx + maxLookahead; i++) {
      const cand = all[i];
      if (reachedDiscoverMoreBoundary(prevArt, cand)) break;
      prevArt = cand;
      const candAuthor = extractAuthorHandle(cand);
      if (!sameHandle(candAuthor, authorHandle)) {
        continue;
      }
      if (isReplyingToOtherUserInDom(cand, authorHandle)) {
        continue;
      }
      await tryExpandTweetInline(cand);
      const txt = readTweetText(cand);
      if (!txt || txt.length < 6 || seen.has(txt)) continue;
      if (isChatterOrStrangerReplyText(txt, authorHandle)) continue;
      seen.add(txt);
      replyTexts.push(txt);
      const rUrl = extractCanonicalStatusUrl(cand);
      if (/\/status\/\d+/i.test(rUrl)) replyUrls.push(rUrl);
      if (replyTexts.length >= 3) break;
    }
    return { replyTexts, replyUrls };
  }

  function findParentTweetMedia(article, authorHandle) {
    if (!isStatusDetailPage()) return null;
    const all = queryTweetArticles();
    const idx = all.indexOf(article);
    if (idx <= 0) return null;

    let fallback = null;
    for (let i = idx - 1; i >= 0; i--) {
      const prev = all[i];
      const prevImgs = extractImages(prev);
      if (!prevImgs.length) continue;
      const info = {
        imageUrl: prevImgs[0],
        sourceUrl: extractCanonicalStatusUrl(prev),
        parentText: readTweetText(prev),
      };
      if (sameHandle(extractAuthorHandle(prev), authorHandle)) {
        return info;
      }
      if (!fallback) fallback = info;
    }
    return fallback;
  }

  function mergeMainAndReplies(mainText, replyTexts) {
    const cleanMain = String(mainText || "").trim();
    const cleanReplies = (replyTexts || []).map((t) => String(t || "").trim()).filter(Boolean);
    if (!cleanReplies.length) return cleanMain;
    if (!cleanMain) return cleanReplies.join("\n\n");
    return `[主推文]\n${cleanMain}\n\n[作者评论区补充]\n${cleanReplies.join("\n\n")}`;
  }

  function shouldCheckRepliesOnList(mainText, hasMedia, sourceUrl, sourceAuthor, replyCount) {
    if (replyCount > 0) return false;
    if (!/^https:\/\/x\.com\/[^/]+\/status\/\d+/i.test(sourceUrl || "")) return false;
    if (!sourceAuthor) return false;
    const t = String(mainText || "").trim();
    // If main tweet ALREADY contains a substantial inline prompt (e.g. "Prompt ⬇️\n..."),
    // don't go hunting comment replies where chatter lives (#229).
    if (mainTweetAlreadyHasPrompt(t)) return false;
    if (PROMPT_IN_REPLY_RE.test(t)) return true;
    // Even on list views without explicit "prompt below" wording, short/medium media
    // posts often place the actual prompt in the author's first self-reply (#222).
    if (!isStatusDetailPage() && hasMedia && t.length < 320) return true;
    return false;
  }

  async function extractTweetPayload(article, { truncated = false } = {}) {
    const mainText = readTweetText(article);
    let imgs = extractImages(article);
    let sourceUrl = extractCanonicalStatusUrl(article);
    const sourceAuthor = extractAuthorHandle(article);

    // If user clicks clip on a text-only comment reply on a detail page, borrow cover image from parent tweet (#100).
    let parentMedia = null;
    if (!imgs.length) {
      parentMedia = findParentTweetMedia(article, sourceAuthor);
      if (parentMedia?.imageUrl) {
        imgs = [parentMedia.imageUrl];
        if (parentMedia.sourceUrl) sourceUrl = parentMedia.sourceUrl;
      }
    }

    let { replyTexts, replyUrls } = await collectAuthorRepliesFromDom(article, sourceAuthor, mainText);
    let finalMainText = mainText;
    let gqlResolved = false;

    // Fast path (#222): fetch complete Note Tweet + author self-replies directly via X GraphQL
    // inside the authenticated page (~250ms, immune to Chrome background-tab throttling).
    if (shouldCheckRepliesOnList(mainText, imgs.length > 0, sourceUrl, sourceAuthor, replyTexts.length)) {
      const gql = await fetchAuthorRepliesViaGraphQL(sourceUrl, sourceAuthor);
      if (gql) {
        gqlResolved = true;
        if (gql.mainText && gql.mainText.length > finalMainText.length) {
          finalMainText = gql.mainText;
        }
        if (gql.replyTexts && gql.replyTexts.length > 0) {
          replyTexts = gql.replyTexts;
          replyUrls = gql.replyUrls || [];
        }
      }
    }

    const mergedText = mergeMainAndReplies(finalMainText, replyTexts);
    const checkReplies = !gqlResolved && shouldCheckRepliesOnList(finalMainText, imgs.length > 0, sourceUrl, sourceAuthor, replyTexts.length);

    const titleSeed = (parentMedia?.parentText || finalMainText || replyTexts[0] || "").replace(/\s+/g, " ").trim();
    const title = titleSeed
      ? titleSeed.slice(0, 32)
      : (sourceAuthor ? `${sourceAuthor} 的 X 灵感图` : "X 推文灵感");

    return {
      title,
      imageUrl: imgs[0] || "",
      rawText: mergedText,
      prompt: mergedText,
      replyTexts,
      replyUrls,
      sourceUrl,
      sourceAuthor,
      sourceChannel: "x",
      truncated: Boolean(!gqlResolved && (truncated || findShowMoreControl(article))),
      checkReplies,
    };
  }

  function showInlineToast(message, isError = false) {
    const id = "handraw-x-toast";
    const old = document.getElementById(id);
    if (old) old.remove();
    const div = document.createElement("div");
    div.id = id;
    div.className = "handraw-x-toast" + (isError ? " is-error" : "");
    div.textContent = message;
    document.body.appendChild(div);
    setTimeout(() => div.remove(), 3400);
  }

  function attachButtonToTweet(article) {
    if (!article || article.getAttribute(MARK_ATTR) === "1") return;
    const { bar: actionBar, isXWeb } = findEngagementBar(article);
    if (!actionBar) return;
    const hasMedia = Boolean(article.querySelector('img[src*="pbs.twimg.com/media"], video, [data-press-control]'));
    const hasText = Boolean(article.querySelector('[data-testid="tweetText"]')) || (isXWeb && Boolean(article.querySelector('a[href*="/status/"]')));
    if (!hasMedia && !hasText) return;

    article.setAttribute(MARK_ATTR, "1");

    const btn = document.createElement("button");
    btn.type = "button";
    btn.className = "handraw-x-clip-btn";
    btn.title = "一键收藏图片与提示词到手绘风灵感库（自动检查展开全文与作者评论区提示词）";
    btn.textContent = "📌 收进手绘风";

    btn.addEventListener("click", async (ev) => {
      ev.preventDefault();
      ev.stopPropagation();
      if (btn.disabled) return;
      btn.disabled = true;
      btn.textContent = "收藏中…";
      const expandRes = await tryExpandTweetInline(article);
      const payload = await extractTweetPayload(article, { truncated: expandRes.stillTruncated });
      if (payload.checkReplies) {
        btn.textContent = "检查评论区…";
      }
      try {
        const res = await chrome.runtime.sendMessage({
          type: "clip",
          payload,
          showToast: false,
        });
        if (res?.ok) {
          btn.classList.add("is-saved");
          btn.textContent = "✓ 已收进灵感库";
          const serverPrompt = typeof res?.item?.prompt === "string" ? res.item.prompt.trim() : null;
          const gotReplies = Number(res.repliesFound || 0) > 0 || (payload.replyTexts && payload.replyTexts.length > 0);
          const replyHint = gotReplies ? "（已自动合并作者评论区提示词）" : "";
          const warnHint = res.imageWarning ? `（${res.imageWarning}）` : "";
          if (res.channel !== "cloud" && serverPrompt === "") {
            showInlineToast(`✓ 已收进灵感图（该帖未包含提示词）${warnHint}`);
          } else {
            showInlineToast(
              res.channel === "cloud"
                ? `☁ 已存入云端暂存箱${replyHint}，打开手绘风客户端自动同步`
                : `✓ 已收进手绘风灵感库${replyHint}${warnHint || "，AI 正在后台整理提示词"}`
            );
          }
        } else {
          btn.disabled = false;
          btn.textContent = "📌 收进手绘风";
          showInlineToast(`收集失败：${res?.error || "请先点击扩展图标配对本机客户端"}`, true);
        }
      } catch (err) {
        btn.disabled = false;
        btn.textContent = "📌 收进手绘风";
        showInlineToast(`收集失败：${err?.message || "扩展通信异常"}`, true);
      }
    });

    const viralBtn = document.createElement("button");
    viralBtn.type = "button";
    viralBtn.className = "handraw-x-clip-btn";
    viralBtn.title = "将当前 X 推文或长文（含封面图、摘要与浏览/赞/转/评/书签数据）收藏到手绘风本地「爆款」库";
    viralBtn.textContent = "🔥 收爆款";
    viralBtn.addEventListener("click", async (ev) => {
      ev.preventDefault();
      ev.stopPropagation();
      if (viralBtn.disabled) return;
      viralBtn.disabled = true;
      viralBtn.textContent = "收藏中…";
      try {
        const expandRes = await tryExpandTweetInline(article);
        const payload = await extractTweetPayload(article, { truncated: expandRes.stillTruncated });
        const readBtnMetric = (testId, actionName, groupLabelPattern) => {
          const n = article.querySelector(`[data-testid="${testId}"]`);
          if (n) {
            const aria = n.getAttribute("aria-label") || "";
            const m = aria.match(/([0-9][0-9.,]*\s*[KMBkmb万亿]?)/);
            return m?.[1] || n.innerText?.trim() || "";
          }
          if (actionName) {
            const xBtn = actionBar.querySelector(`[data-engagement-action="${actionName}"] button`);
            const xAria = xBtn?.getAttribute("aria-label") || "";
            const xm = xAria.match(/([0-9][0-9.,]*\s*[KMBkmb万亿]?)/);
            if (xm?.[1]) return xm[1];
          }
          if (groupLabelPattern) {
            const gAria = actionBar.getAttribute("aria-label") || "";
            const gm = gAria.match(groupLabelPattern);
            if (gm?.[1]) return gm[1];
          }
          return "";
        };
        const viewsLink = article.querySelector('a[href$="/analytics"]');
        const viewsText = viewsLink?.getAttribute("aria-label")?.match(/([0-9][0-9.,]*\s*[KMBkmb万亿]?)/)?.[1]
          || viewsLink?.innerText?.trim() || "";
        const parseMetricNum = (s) => {
          const clean = String(s || "").replace(/,/g, "").trim();
          const m = clean.match(/([0-9]+(?:\.[0-9]+)?)\s*([KMBkmb万亿]?)/);
          if (!m) return 0;
          let n = parseFloat(m[1]) || 0;
          const u = (m[2] || "").toLowerCase();
          if (u === "k") n *= 1000;
          else if (u === "m") n *= 1000000;
          else if (u === "b") n *= 1000000000;
          else if (u === "万") n *= 10000;
          else if (u === "亿") n *= 100000000;
          return Math.max(0, Math.round(n));
        };
        const topComments = [];
        if (location.pathname.includes("/status/")) {
          const allTweets = queryTweetArticles();
          const focalIdx = allTweets.indexOf(article);
          const seenC = new Set();
          for (const rep of allTweets.slice(focalIdx >= 0 ? focalIdx + 1 : 0)) {
            if (rep === article) continue;
            const repText = (rep.querySelector('[data-testid="tweetText"]')?.innerText || "").trim();
            if (!repText || seenC.has(repText)) continue;
            seenC.add(repText);
            const nameNode = rep.querySelector('[data-testid="User-Name"]');
            const repAuthor = (nameNode?.querySelector("span")?.innerText || "").trim().slice(0, 48);
            const repLikeNode = rep.querySelector('[data-testid="like"], [data-testid="unlike"]');
            const repLikes = parseMetricNum(repLikeNode?.getAttribute("aria-label") || repLikeNode?.innerText || "");
            topComments.push({ author: repAuthor, content: repText.slice(0, 500), likes: repLikes });
            if (topComments.length >= 20) break;
          }
        }
        const res = await chrome.runtime.sendMessage({
          type: "viralClip",
          payload: {
            platform: "x_article",
            contentType: "article",
            title: payload.title || (payload.rawText || "").split("\n")[0].slice(0, 80) || "X 爆款内容",
            summary: (payload.rawText || "").slice(0, 260),
            rawText: payload.rawText || "",
            sourceUrl: payload.sourceUrl || location.href,
            authorName: payload.sourceAuthor || "",
            coverUrl: payload.imageUrl || "",
            views: viewsText,
            likes: readBtnMetric("like", "like", /([0-9][0-9.,]*\s*[KMBkmb万亿]?)\s*(?:次点赞|likes?)/i)
              || readBtnMetric("unlike", "like", /([0-9][0-9.,]*\s*[KMBkmb万亿]?)\s*(?:次点赞|likes?)/i),
            shares: readBtnMetric("retweet", "retweet", /([0-9][0-9.,]*\s*[KMBkmb万亿]?)\s*(?:次?转帖|reposts?|retweets?)/i)
              || readBtnMetric("unretweet", "retweet", /([0-9][0-9.,]*\s*[KMBkmb万亿]?)\s*(?:次?转帖|reposts?|retweets?)/i),
            comments: readBtnMetric("reply", "reply", /([0-9][0-9.,]*\s*[KMBkmb万亿]?)\s*(?:条回复|repl(?:y|ies))/i),
            collects: readBtnMetric("bookmark", "bookmark", /([0-9][0-9.,]*\s*[KMBkmb万亿]?)\s*(?:次收藏|bookmarks?)/i)
              || readBtnMetric("removeBookmark", "bookmark", /([0-9][0-9.,]*\s*[KMBkmb万亿]?)\s*(?:次收藏|bookmarks?)/i),
            topComments,
            ingestMode: "clipper",
          },
        });
        if (res?.ok) {
          viralBtn.classList.add("is-saved");
          viralBtn.textContent = "✓ 已收爆款";
          showInlineToast("✓ 已收藏到本机手绘风「爆款」库");
        } else {
          viralBtn.disabled = false;
          viralBtn.textContent = "🔥 收爆款";
          showInlineToast(`收藏爆款失败：${res?.error || "请先打开并配对本机客户端"}`, true);
        }
      } catch (err) {
        viralBtn.disabled = false;
        viralBtn.textContent = "🔥 收爆款";
        showInlineToast(`收藏爆款失败：${err?.message || "扩展通信异常"}`, true);
      }
    });
    if (isXWeb) {
      const row = document.createElement("div");
      row.className = "handraw-x-action-row";
      row.appendChild(btn);
      row.appendChild(viralBtn);
      const container = actionBar.parentElement || actionBar;
      container.insertAdjacentElement("afterend", row);
    } else {
      actionBar.appendChild(btn);
      actionBar.appendChild(viralBtn);
    }
  }

  let pendingFrame = 0;
  function scheduleScan() {
    if (pendingFrame) return;
    pendingFrame = requestAnimationFrame(() => {
      pendingFrame = 0;
      for (const art of queryTweetArticles()) {
        if (art.getAttribute(MARK_ATTR) !== "1") {
          attachButtonToTweet(art);
        }
      }
    });
  }

  const observer = new MutationObserver(() => scheduleScan());
  observer.observe(document.body, { childList: true, subtree: true });
  scheduleScan();
})();
