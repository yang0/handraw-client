package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/netutil"
	"github.com/yang0/handraw-client/internal/viral"
)

// detectViralPlatformFromURL classifies any single-post URL into one of the 8 supported platforms (#567).
func detectViralPlatformFromURL(u *url.URL) string {
	if u == nil {
		return viral.PlatformWeb
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	path := strings.ToLower(u.Path)
	switch {
	case host == "mp.weixin.qq.com":
		return viral.PlatformWechatArticle
	case host == "channels.weixin.qq.com" || (host == "weixin.qq.com" && strings.HasPrefix(path, "/sph/")):
		return viral.PlatformWechatChannels
	case host == "xiaohongshu.com" || strings.HasSuffix(host, ".xiaohongshu.com") || host == "xhslink.com" || strings.HasSuffix(host, ".xhslink.com"):
		return viral.PlatformXiaohongshu
	case host == "douyin.com" || strings.HasSuffix(host, ".douyin.com") || host == "iesdouyin.com" || strings.HasSuffix(host, ".iesdouyin.com"):
		return viral.PlatformDouyin
	case host == "bilibili.com" || strings.HasSuffix(host, ".bilibili.com") || host == "b23.tv":
		return viral.PlatformBilibili
	case host == "youtube.com" || strings.HasSuffix(host, ".youtube.com") || host == "youtu.be":
		return viral.PlatformYouTube
	case host == "x.com" || strings.HasSuffix(host, ".x.com") ||
		host == "twitter.com" || strings.HasSuffix(host, ".twitter.com") ||
		host == "fxtwitter.com" || host == "www.fxtwitter.com" ||
		host == "vxtwitter.com" || host == "www.vxtwitter.com" ||
		host == "fixupx.com" || host == "www.fixupx.com" ||
		host == "t.co":
		return viral.PlatformXArticle
	default:
		return viral.PlatformWeb
	}
}

// viralIngestURL handles POST /api/viral/ingest-url (#567).
// Accepts a single URL (or App share text containing a URL), auto-detects the platform,
// extracts complete content + media + metrics via direct fetch or isolated Chrome deep-fetch,
// and persists the result into "我的爆款库" (Viral Vault).
func (s *Server) viralIngestURL(_ http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		URL string `json:"url"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	raw := viral.ExtractURLFromText(req.URL)
	if raw == "" {
		return nil, bad("请粘贴有效的内容链接（支持直接粘贴小红书/抖音/B站/视频号/公众号/X/YouTube 分享文案）")
	}
	parsed, ok := isSafePublicCoverURL(raw)
	if !ok {
		return nil, bad("仅支持公开的 http/https 内容链接")
	}

	directTr := netutil.NewTransport()
	directTr.Proxy = nil
	directHC := &http.Client{Timeout: 20 * time.Second, Transport: directTr}
	proxyHC := netutil.NewClient(35 * time.Second)

	// Expand short links (xhslink.com, v.douyin.com, b23.tv, t.co, etc.) before routing.
	initialPlat := detectViralPlatformFromURL(parsed)
	expandHC := directHC
	if initialPlat == viral.PlatformYouTube || initialPlat == viral.PlatformXArticle {
		expandHC = proxyHC
	}
	expandedRaw := viral.ExpandShortURL(r.Context(), expandHC, raw)
	if expandedRaw != "" && expandedRaw != raw {
		if eu, safe := isSafePublicCoverURL(expandedRaw); safe {
			raw = expandedRaw
			parsed = eu
		}
	}

	platform := detectViralPlatformFromURL(parsed)

	// Helper to save a directly fetched report into Viral Vault and return immediate success.
	saveDirect := func(up viralUpsertReq) (any, error) {
		if up.SourceURL == "" {
			up.SourceURL = raw
		}
		if up.Platform == "" {
			up.Platform = platform
		}
		item, merged, err := s.upsertViralFromRequest(r.Context(), up, "link")
		if err != nil {
			return nil, err
		}
		s.trackViralFeature("viral_ingest_url", map[string]any{"platform": item.Platform, "mode": "direct"})
		return map[string]any{
			"ok":       true,
			"mode":     "saved",
			"platform": item.Platform,
			"created":  !merged,
			"merged":   merged,
			"item":     item,
		}, nil
	}

	// Helper to hand off to the isolated Chrome deep-fetch lane (which auto-saves into Viral Vault on completion).
	handoffToChrome := func(plat, targetURL, fallbackReason string) (any, error) {
		radar := s.viralRadar()
		if radar == nil {
			return nil, bad(fallbackReason)
		}
		workerOnline := radar.Stats().WorkerOnline
		if !workerOnline {
			return nil, &apiError{
				Status: http.StatusUnprocessableEntity,
				Msg:    fallbackReason + "；请打开已安装「手绘风灵感捕手」的 Chrome 浏览器后点击重试，即可自动接力抓取完整内容",
			}
		}
		post, err := radar.UpsertManualIngestPost(viral.RadarPost{
			Platform:  plat,
			Title:     "正在抓取链接内容…",
			SourceURL: targetURL,
		})
		if err != nil {
			return nil, err
		}
		job, updatedPost, err := radar.StartDeepFetch(post.ID, true)
		if err != nil {
			return nil, err
		}
		s.trackViralFeature("viral_ingest_url", map[string]any{"platform": plat, "mode": "chrome_deepfetch"})
		return map[string]any{
			"ok":           true,
			"mode":         "async_deepfetch",
			"platform":     plat,
			"workerOnline": true,
			"job":          job,
			"post":         updatedPost,
			"message":      "已派发至 Chrome 灵感捕手自动抓取，完成后将自动收入爆款库",
		}, nil
	}

	switch platform {
	case viral.PlatformWechatArticle:
		rep, err := viral.FetchWechatPostDirect(r.Context(), directHC, raw)
		if err != nil {
			return nil, bad("抓取公众号文章失败：" + err.Error())
		}
		platOut := viral.PlatformWechatArticle
		if rep.ContentType == viral.ContentGallery {
			platOut = viral.PlatformWechatGallery
		}
		return saveDirect(reportToViralUpsert(platOut, raw, rep))

	case viral.PlatformWechatChannels:
		feed, feedErr := viral.ResolveWechatChannelsURL(r.Context(), directHC, raw)
		// Also opportunistically cache the unencrypted MP4 via free pure-Go sph parser (#603),
		// with a bounded timeout so link ingest stays snappy and never fails if free parsers rate-limit.
		var localVideoPath string
		var sphMeta viral.WechatChannelsVideoMeta
		if shareURL, shortID := viral.NormalizeWechatChannelsSphURL(firstStr(feed.SourceURL, raw)); shareURL != "" && shortID != "" {
			dlCtx, dlCancel := context.WithTimeout(r.Context(), 40*time.Second)
			dlHC := &http.Client{Timeout: 35 * time.Second, Transport: directTr}
			if dst, _, meta, dlErr := viral.DownloadWechatChannelsMP4ToLocal(dlCtx, dlHC, shareURL, appdir.ViralMedia(), effectiveWechatChannelsDownloadOpts(false, 1)); dlErr == nil && dst != "" {
				localVideoPath = dst
				sphMeta = meta
			}
			dlCancel()
		}
		if feedErr != nil && localVideoPath == "" {
			return nil, bad("抓取微信视频号失败：" + feedErr.Error())
		}
		m := feed.Metrics
		if m.DurationSec <= 0 && sphMeta.DurationSec > 0 {
			m.DurationSec = sphMeta.DurationSec
		}
		title := firstStr(feed.Title, sphMeta.Title, "微信视频号视频")
		summary := firstStr(feed.Summary, sphMeta.Title)
		return saveDirect(viralUpsertReq{
			Platform:    viral.PlatformWechatChannels,
			ContentType: viral.ContentVideo,
			Title:       title,
			Summary:     summary,
			RawText:     firstStr(summary, title),
			AuthorName:  firstStr(feed.AuthorName, sphMeta.Author),
			CoverURL:    firstStr(feed.CoverURL, sphMeta.CoverURL),
			VideoPath:   localVideoPath,
			SourceURL:   firstStr(feed.SourceURL, sphMeta.ShareURL, raw),
			PublishedAt: feed.PublishedAt,
			Metrics:     &m,
		})

	case viral.PlatformBilibili:
		rep, err := viral.FetchBilibiliPostDirect(r.Context(), directHC, raw)
		if err != nil {
			return nil, bad("抓取 B 站视频失败：" + err.Error())
		}
		return saveDirect(reportToViralUpsert(viral.PlatformBilibili, firstStr(rep.SourceURL, raw), rep))

	case viral.PlatformYouTube:
		// Prefer Chrome 灵感捕手 when online (logged-in browser, zero HTTP 429);
		// otherwise try lightweight Go fallback and hand off to Chrome on 429/error (#577).
		if radar := s.viralRadar(); radar != nil && radar.Stats().WorkerOnline {
			return handoffToChrome(viral.PlatformYouTube, raw, "")
		}
		rep, err := viral.FetchYouTubePostDirect(r.Context(), proxyHC, raw)
		if err == nil && rep != nil {
			return saveDirect(reportToViralUpsert(viral.PlatformYouTube, firstStr(rep.SourceURL, raw), rep))
		}
		return handoffToChrome(viral.PlatformYouTube, raw, "YouTube 直连受限（"+err.Error()+"）")

	case viral.PlatformXArticle:
		up, err := fetchXTweetForViral(r.Context(), raw, parsed)
		if err == nil && up != nil {
			return saveDirect(*up)
		}
		return handoffToChrome(viral.PlatformXArticle, raw, "直连抓取 X 推文失败（可能受网络代理限制或推文需登录查看）")

	case viral.PlatformXiaohongshu:
		rep, err := viral.FetchXiaohongshuPostDirect(r.Context(), directHC, raw)
		if err == nil && rep != nil {
			return saveDirect(reportToViralUpsert(viral.PlatformXiaohongshu, firstStr(rep.SourceURL, raw), rep))
		}
		return handoffToChrome(viral.PlatformXiaohongshu, raw, "小红书该链接触发登录或访问令牌限制，直连暂不可用")

	case viral.PlatformDouyin:
		rep, err := viral.FetchDouyinPostDirect(r.Context(), directHC, raw)
		if err == nil && rep != nil {
			return saveDirect(reportToViralUpsert(viral.PlatformDouyin, firstStr(rep.SourceURL, raw), rep))
		}
		return handoffToChrome(viral.PlatformDouyin, raw, "抖音该链接触发验证限制，直连暂不可用")

	default:
		ext, err := (genericWebAdapter{}).Extract(r.Context(), raw, parsed)
		if err != nil {
			return nil, err
		}
		if ext == nil || (strings.TrimSpace(ext.Text) == "" && len(ext.Images) == 0 && strings.TrimSpace(ext.Title) == "") {
			return nil, bad("未能从该网页提取到有效正文或配图，建议使用「Chrome 灵感捕手」在浏览器中一键剪藏")
		}
		cover := ""
		if len(ext.Images) > 0 {
			cover = ext.Images[0]
		}
		return saveDirect(viralUpsertReq{
			Platform:        viral.PlatformWeb,
			ContentType:     viral.ContentArticle,
			Title:           ext.Title,
			Summary:         firstNRunes(strings.TrimSpace(ext.Text), 360),
			RawText:         firstStr(strings.TrimSpace(ext.Markdown), strings.TrimSpace(ext.Text)),
			AuthorName:      ext.Author,
			CoverURL:        cover,
			RemoteImageURLs: ext.Images,
			SourceURL:       firstStr(ext.SourceURL, raw),
		})
	}
}

func reportToViralUpsert(platform, fallbackURL string, rep *viral.DeepFetchWorkerReport) viralUpsertReq {
	cover := strings.TrimSpace(rep.CoverURL)
	if cover == "" && len(rep.MediaURLs) > 0 {
		cover = rep.MediaURLs[0]
	}
	rawText := strings.TrimSpace(rep.FullText)
	summary := strings.TrimSpace(rep.Summary)
	if summary == "" && rawText != "" {
		summary = firstNRunes(rawText, 360)
	}
	title := strings.TrimSpace(rep.Title)
	if title == "" {
		title = firstNRunes(firstStr(summary, rawText, "未命名爆款"), 60)
	}
	rawVideo := strings.TrimSpace(rep.VideoURL)
	videoURL := rawVideo
	videoPath := ""
	if rawVideo != "" && filepath.IsAbs(rawVideo) {
		videoURL = ""
		videoPath = rawVideo
	}
	return viralUpsertReq{
		Platform:        platform,
		ContentType:     rep.ContentType,
		Title:           title,
		Summary:         summary,
		RawText:         rawText,
		AuthorName:      strings.TrimSpace(rep.AuthorName),
		CoverURL:        cover,
		VideoURL:        videoURL,
		VideoPath:       videoPath,
		RemoteImageURLs: rep.MediaURLs,
		TopComments:     rep.TopComments,
		Tags:            rep.Tags,
		PublishedAt:     strings.TrimSpace(rep.PublishedAt),
		SourceURL:       firstStr(strings.TrimSpace(rep.SourceURL), fallbackURL),
		Metrics:         rep.Metrics,
	}
}

// fetchXTweetForViral extracts an X/Twitter post or X Article via FxTwitter (with metrics & video)
// and falls back to VxTwitter.
func fetchXTweetForViral(ctx context.Context, rawURL string, u *url.URL) (*viralUpsertReq, error) {
	m := reXStatusPath.FindStringSubmatch(u.Path)
	if len(m) < 3 {
		return nil, errors.New("请粘贴具体的 X 推文链接（格式如 https://x.com/用户名/status/推文ID）")
	}
	userSeg := strings.TrimSpace(m[1])
	if userSeg == "" {
		userSeg = "i"
	}
	statusID := m[2]

	if up, err := fetchViralViaFxTwitter(ctx, userSeg, statusID); err == nil && up != nil {
		return up, nil
	}
	if ext, err := fetchViaVxTwitter(ctx, userSeg, statusID); err == nil && ext != nil {
		cover := ""
		if len(ext.Images) > 0 {
			cover = ext.Images[0]
		}
		return &viralUpsertReq{
			Platform:        viral.PlatformXArticle,
			ContentType:     viral.ContentArticle,
			Title:           ext.Title,
			Summary:         firstNRunes(strings.TrimSpace(ext.Text), 360),
			RawText:         strings.TrimSpace(ext.Text),
			AuthorName:      ext.Author,
			CoverURL:        cover,
			RemoteImageURLs: ext.Images,
			SourceURL:       firstStr(ext.SourceURL, rawURL),
		}, nil
	}
	return nil, errors.New("fxtwitter and vxtwitter unavailable")
}

func fetchViralViaFxTwitter(ctx context.Context, userSeg, statusID string) (*viralUpsertReq, error) {
	ep := fmt.Sprintf("%s/%s/status/%s", strings.TrimRight(fxTwitterAPIBase, "/"), url.PathEscape(userSeg), url.PathEscape(statusID))
	hc := netutil.NewClient(15 * time.Second)
	resp, err := netutil.DoWithRetry(ctx, hc, func() (*http.Request, error) {
		r, rerr := http.NewRequestWithContext(ctx, http.MethodGet, ep, nil)
		if rerr != nil {
			return nil, rerr
		}
		r.Header.Set("User-Agent", "HandrawClient/1.0 (+https://handraw-style.com)")
		r.Header.Set("Accept", "application/json")
		return r, nil
	})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fxtwitter http %d", resp.StatusCode)
	}

	type fxMediaFormat struct {
		URL         string `json:"url"`
		ContentType string `json:"content_type"`
		Container   string `json:"container"`
		Bitrate     int64  `json:"bitrate"`
	}
	type fxMediaVideo struct {
		URL          string          `json:"url"`
		ThumbnailURL string          `json:"thumbnail_url"`
		Duration     float64         `json:"duration"`
		Formats      []fxMediaFormat `json:"formats"`
		Variants     []fxMediaFormat `json:"variants"`
	}
	type fxRichTweet struct {
		URL          string `json:"url"`
		ID           string `json:"id"`
		Text         string `json:"text"`
		CreatedAt    string `json:"created_at"`
		CreatedTS    int64  `json:"created_timestamp"`
		Likes        int64  `json:"likes"`
		Retweets     int64  `json:"retweets"`
		Replies      int64  `json:"replies"`
		Views        int64  `json:"views"`
		Bookmarks    int64  `json:"bookmarks"`
		Author       struct {
			Name       string `json:"name"`
			ScreenName string `json:"screen_name"`
			AvatarURL  string `json:"avatar_url"`
		} `json:"author"`
		Media *struct {
			Photos []struct {
				URL string `json:"url"`
			} `json:"photos"`
			Videos []fxMediaVideo `json:"videos"`
		} `json:"media"`
		Article *struct {
			Title       string `json:"title"`
			PreviewText string `json:"preview_text"`
			CoverMedia  *struct {
				MediaInfo *struct {
					OriginalImgURL string `json:"original_img_url"`
				} `json:"media_info"`
			} `json:"cover_media"`
			Content *struct {
				Blocks []struct {
					Text string `json:"text"`
				} `json:"blocks"`
			} `json:"content"`
		} `json:"article"`
		Quote *struct {
			Text   string `json:"text"`
			Author struct {
				ScreenName string `json:"screen_name"`
			} `json:"author"`
			Media *struct {
				Photos []struct {
					URL string `json:"url"`
				} `json:"photos"`
			} `json:"media"`
		} `json:"quote"`
	}

	var payload struct {
		Code  int          `json:"code"`
		Tweet *fxRichTweet `json:"tweet"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&payload); err != nil {
		return nil, err
	}
	if payload.Tweet == nil {
		return nil, errors.New("fxtwitter empty tweet")
	}
	tw := payload.Tweet
	var textParts []string
	var images []string
	videoURL := ""
	durSec := 0
	title := ""

	if tw.Article != nil {
		if t := strings.TrimSpace(tw.Article.Title); t != "" {
			title = t
			textParts = append(textParts, t)
		}
		if tw.Article.CoverMedia != nil && tw.Article.CoverMedia.MediaInfo != nil {
			images = appendUniqueURL(images, normalizeTwitterMediaOrig(tw.Article.CoverMedia.MediaInfo.OriginalImgURL))
		}
		if tw.Article.Content != nil && len(tw.Article.Content.Blocks) > 0 {
			var blocks []string
			for _, blk := range tw.Article.Content.Blocks {
				if bt := strings.TrimSpace(blk.Text); bt != "" {
					blocks = append(blocks, bt)
				}
			}
			if len(blocks) > 0 {
				textParts = append(textParts, strings.Join(blocks, "\n\n"))
			}
		} else if prev := strings.TrimSpace(tw.Article.PreviewText); prev != "" {
			textParts = append(textParts, prev)
		}
	}

	if mainTxt := strings.TrimSpace(tw.Text); mainTxt != "" {
		textParts = append(textParts, mainTxt)
	}
	if tw.Media != nil {
		for _, ph := range tw.Media.Photos {
			images = appendUniqueURL(images, normalizeTwitterMediaOrig(ph.URL))
		}
		for _, vd := range tw.Media.Videos {
			if videoURL == "" {
				best := ""
				if u := strings.TrimSpace(vd.URL); u != "" && !strings.Contains(strings.ToLower(u), ".m3u8") {
					best = u
				}
				var bestBr int64 = -1
				for _, list := range [][]fxMediaFormat{vd.Formats, vd.Variants} {
					for _, fm := range list {
						u := strings.TrimSpace(fm.URL)
						if u == "" || strings.Contains(strings.ToLower(u), ".m3u8") {
							continue
						}
						ct := strings.ToLower(strings.TrimSpace(fm.ContentType))
						cnt := strings.ToLower(strings.TrimSpace(fm.Container))
						if cnt == "m3u8" || strings.Contains(ct, "mpegurl") {
							continue
						}
						if (cnt != "" && cnt != "mp4") || (ct != "" && !strings.Contains(ct, "mp4")) {
							continue
						}
						if best == "" || fm.Bitrate > bestBr {
							best = u
							bestBr = fm.Bitrate
						}
					}
				}
				if best != "" {
					videoURL = best
					if vd.Duration > 0 {
						durSec = int(vd.Duration + 0.5)
					}
				}
			}
			if vd.ThumbnailURL != "" {
				images = appendUniqueURL(images, normalizeTwitterMediaOrig(vd.ThumbnailURL))
			}
		}
	}
	if tw.Quote != nil {
		if qt := strings.TrimSpace(tw.Quote.Text); qt != "" {
			qAuthor := strings.TrimSpace(tw.Quote.Author.ScreenName)
			if qAuthor != "" {
				textParts = append(textParts, fmt.Sprintf("[引用 @%s]\n%s", qAuthor, qt))
			} else {
				textParts = append(textParts, "[引用推文]\n"+qt)
			}
		}
		if len(images) == 0 && tw.Quote.Media != nil {
			for _, ph := range tw.Quote.Media.Photos {
				images = appendUniqueURL(images, normalizeTwitterMediaOrig(ph.URL))
			}
		}
	}

	fullText := strings.TrimSpace(strings.Join(textParts, "\n\n"))
	if fullText == "" && len(images) == 0 && videoURL == "" {
		return nil, errors.New("fxtwitter no content")
	}

	screen := firstStr(strings.TrimSpace(tw.Author.ScreenName), userSeg)
	authorName := firstStr(strings.TrimSpace(tw.Author.Name), screen)
	if title == "" {
		title = firstNRunes(strings.TrimSpace(strings.Split(fullText, "\n")[0]), 60)
	}
	pubAt := ""
	if tw.CreatedTS > 0 {
		pubAt = time.Unix(tw.CreatedTS, 0).UTC().Format(time.RFC3339)
	}
	cover := ""
	if len(images) > 0 {
		cover = images[0]
	}
	ct := viral.ContentArticle
	if videoURL != "" && tw.Article == nil {
		ct = viral.ContentVideo
	}
	canonicalURL := fmt.Sprintf("https://x.com/%s/status/%s", firstStr(screen, "i"), firstStr(tw.ID, statusID))
	return &viralUpsertReq{
		Platform:        viral.PlatformXArticle,
		ContentType:     ct,
		Title:           title,
		Summary:         firstNRunes(fullText, 360),
		RawText:         fullText,
		AuthorName:      authorName,
		AuthorHandle:    screen,
		CoverURL:        cover,
		VideoURL:        videoURL,
		RemoteImageURLs: images,
		PublishedAt:     pubAt,
		SourceURL:       canonicalURL,
		Metrics: &viral.Metrics{
			Views:        tw.Views,
			Likes:        tw.Likes,
			Collects:     tw.Bookmarks,
			Comments:     tw.Replies,
			Shares:       tw.Retweets,
			DurationSec:  durSec,
			ImageCount:   len(images),
			MetricSource: "api",
		},
	}, nil
}
