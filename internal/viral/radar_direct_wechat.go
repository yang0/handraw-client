package viral

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	wechatChannelsPreviewOrigin = "https://channels.weixin.qq.com"
	wechatChannelsFeedInfoAPI   = "https://channels.weixin.qq.com/finder-preview/api/feed/get_feed_info"
	wechatChannelsUserPageAPI   = "https://channels.weixin.qq.com/finder-preview/api/feed/get_userpage"
)

var (
	rssStripTagRe = regexp.MustCompile(`(?is)<[^>]+>`)
	rssSpacesRe   = regexp.MustCompile(`\s+`)
	rssImgSrcRe   = regexp.MustCompile(`(?is)<img\b[^>]*?(?:data-src|src)\s*=\s*["']([^"']+)["']`)
)

// ---------- 1. WeChat Official Account Public Collection (appmsgalbum) ----------

// FetchWechatAlbumDirect fetches one or more public WeChat Official Account collections
// (mp.weixin.qq.com/mp/appmsgalbum) without requiring login or third-party APIs.
func FetchWechatAlbumDirect(ctx context.Context, directHC *http.Client, acc *RadarAccount) (DirectFetchResult, error) {
	if directHC == nil {
		directHC = &http.Client{Timeout: 20 * time.Second}
	}
	biz, albumIDs := parseWechatAlbumList(acc.ProfileURL, acc.PlatformUserID)
	if biz == "" || len(albumIDs) == 0 {
		return DirectFetchResult{}, fmt.Errorf("公众号合集缺少 __biz 或 album_id 参数")
	}

	merged := DirectFetchResult{
		Profile: RadarWorkerProfile{
			PlatformUserID: "album:" + biz + ":" + strings.Join(albumIDs, ","),
		},
	}
	seen := map[string]bool{}
	var firstErr error
	var okCount int
	var primaryNick string
	var primaryAlbumTitle string

	for idx, albumID := range albumIDs {
		if idx > 0 {
			select {
			case <-ctx.Done():
				return DirectFetchResult{}, ctx.Err()
			case <-time.After(220 * time.Millisecond):
			}
		}
		apiURL := fmt.Sprintf(
			"https://mp.weixin.qq.com/mp/appmsgalbum?__biz=%s&action=getalbum&album_id=%s&count=20&f=json",
			url.QueryEscape(biz),
			url.QueryEscape(albumID),
		)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		req.Header.Set("User-Agent", radarBrowserUA)
		req.Header.Set("Referer", "https://mp.weixin.qq.com/")
		req.Header.Set("Accept", "application/json, text/plain, */*")
		req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")

		resp, err := directHC.Do(req)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("访问公众号合集失败：%w", err)
			}
			continue
		}
		if resp.StatusCode >= 400 {
			resp.Body.Close()
			if firstErr == nil {
				firstErr = fmt.Errorf("公众号合集返回 HTTP %d", resp.StatusCode)
			}
			continue
		}
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		part, err := ParseWechatAlbumJSON(raw, biz, albumID)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		okCount++
		if merged.Profile.AvatarURL == "" && part.Profile.AvatarURL != "" {
			merged.Profile.AvatarURL = part.Profile.AvatarURL
		}
		if primaryNick == "" && part.Profile.Name != "" {
			if cut := strings.Index(part.Profile.Name, " · "); cut > 0 {
				primaryNick = strings.TrimSpace(part.Profile.Name[:cut])
				primaryAlbumTitle = strings.TrimSpace(part.Profile.Name[cut+len(" · "):])
			} else {
				primaryNick = strings.TrimSpace(part.Profile.Name)
			}
		}
		for _, p := range part.Posts {
			dedup := firstNonEmptyStr(p.ItemID, p.SourceURL, p.Title)
			if dedup == "" || seen[dedup] {
				continue
			}
			seen[dedup] = true
			merged.Posts = append(merged.Posts, p)
		}
	}

	if okCount == 0 {
		if firstErr != nil {
			return DirectFetchResult{}, firstErr
		}
		return DirectFetchResult{}, fmt.Errorf("未读取到该公众号合集的公开文章列表，请检查合集链接是否有效")
	}

	if len(albumIDs) == 1 {
		if primaryNick != "" && primaryAlbumTitle != "" {
			merged.Profile.Name = primaryNick + " · " + primaryAlbumTitle
		} else {
			merged.Profile.Name = firstNonEmptyStr(primaryNick, primaryAlbumTitle, "公众号合集 "+shortTail(albumIDs[0], 6))
		}
	} else {
		merged.Profile.Name = firstNonEmptyStr(primaryNick, "公众号合集 "+shortTail(albumIDs[0], 6))
	}

	sort.Slice(merged.Posts, func(i, j int) bool {
		return merged.Posts[i].PublishedAt > merged.Posts[j].PublishedAt
	})
	if len(merged.Posts) > 24 {
		merged.Posts = merged.Posts[:24]
	}
	return merged, nil
}

func parseWechatAlbumList(profileURL, platformUserID string) (biz string, albumIDs []string) {
	seen := map[string]bool{}
	addID := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] || len(albumIDs) >= 4 {
			return
		}
		seen[id] = true
		albumIDs = append(albumIDs, id)
	}
	if strings.HasPrefix(platformUserID, "album:") {
		parts := strings.SplitN(strings.TrimPrefix(platformUserID, "album:"), ":", 2)
		if len(parts) == 2 && parts[0] != "" && parts[1] != "" {
			biz = strings.TrimSpace(parts[0])
			for _, id := range strings.Split(parts[1], ",") {
				addID(id)
			}
			if biz != "" && len(albumIDs) > 0 {
				return biz, albumIDs
			}
		}
	}
	if u, err := url.Parse(strings.TrimSpace(profileURL)); err == nil {
		q := u.Query()
		biz = strings.TrimSpace(q.Get("__biz"))
		addID(q.Get("album_id"))
	}
	return biz, albumIDs
}

type wxAlbumArticle struct {
	Title        string `json:"title"`
	URL          string `json:"url"`
	CoverImg     string `json:"cover_img"`
	CoverImg11   string `json:"cover_img_1_1"`
	CoverImg169  string `json:"cover_img_16_9"`
	CreateTime   any    `json:"create_time"`
	MsgID        any    `json:"msgid"`
	ItemIdx      any    `json:"itemidx"`
	ItemShowType any    `json:"item_show_type"`
}

// ParseWechatAlbumJSON decodes WeChat's getalbum JSON payload into a DirectFetchResult.
func ParseWechatAlbumJSON(raw []byte, biz, albumID string) (DirectFetchResult, error) {
	var body struct {
		BaseResp struct {
			Ret int    `json:"ret"`
			Msg string `json:"errmsg"`
		} `json:"base_resp"`
		GetAlbumResp struct {
			BaseInfo struct {
				Title    string `json:"title"`
				Nickname string `json:"nickname"`
				HeadImg  string `json:"headimg"`
			} `json:"base_info"`
			ArticleList json.RawMessage `json:"article_list"`
		} `json:"getalbum_resp"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return DirectFetchResult{}, fmt.Errorf("解析公众号合集 JSON 失败：%w", err)
	}
	if body.BaseResp.Ret != 0 && len(body.GetAlbumResp.ArticleList) == 0 {
		return DirectFetchResult{}, fmt.Errorf("公众号合集接口返回错误(%d)：%s", body.BaseResp.Ret, firstNonEmptyStr(body.BaseResp.Msg, "合集不可访问"))
	}

	var articles []wxAlbumArticle
	trimmed := bytes.TrimSpace(body.GetAlbumResp.ArticleList)
	if len(trimmed) > 0 && string(trimmed) != "null" {
		if trimmed[0] == '[' {
			_ = json.Unmarshal(trimmed, &articles)
		} else if trimmed[0] == '{' {
			var one wxAlbumArticle
			if json.Unmarshal(trimmed, &one) == nil {
				articles = append(articles, one)
			}
		}
	}

	nick := strings.TrimSpace(body.GetAlbumResp.BaseInfo.Nickname)
	albumTitle := strings.TrimSpace(body.GetAlbumResp.BaseInfo.Title)
	name := nick
	if nick != "" && albumTitle != "" {
		name = nick + " · " + albumTitle
	} else if name == "" {
		name = firstNonEmptyStr(albumTitle, "公众号合集 "+shortTail(albumID, 6))
	}

	res := DirectFetchResult{
		Profile: RadarWorkerProfile{
			Name:           name,
			AvatarURL:      normalizeHTTPURL(body.GetAlbumResp.BaseInfo.HeadImg),
			PlatformUserID: "album:" + biz + ":" + albumID,
		},
	}

	seen := map[string]bool{}
	for _, a := range articles {
		link := html.UnescapeString(strings.TrimSpace(a.URL))
		link = strings.ReplaceAll(link, "http://", "https://")
		title := html.UnescapeString(strings.TrimSpace(a.Title))
		if title == "" && link == "" {
			continue
		}
		itemID := strings.TrimSpace(anyToString(a.MsgID))
		if idx := strings.TrimSpace(anyToString(a.ItemIdx)); itemID != "" && idx != "" {
			itemID = biz + "_" + itemID + "_" + idx
		}
		dedup := firstNonEmptyStr(itemID, link, title)
		if seen[dedup] {
			continue
		}
		seen[dedup] = true

		cover := firstNonEmptyStr(a.CoverImg169, a.CoverImg, a.CoverImg11)
		pubAt := unixAnyToRFC3339(a.CreateTime)
		ct := ContentArticle
		if anyToInt64(a.ItemShowType) == 8 {
			ct = ContentGallery
		}
		res.Posts = append(res.Posts, RadarWorkerPost{
			ItemID:      itemID,
			Title:       title,
			SourceURL:   link,
			CoverURL:    normalizeHTTPURL(cover),
			CoverWidth:  900,
			CoverHeight: 500,
			ContentType: ct,
			PublishedAt: pubAt,
			Metrics: Metrics{
				MetricSource: "api",
			},
		})
	}
	sort.Slice(res.Posts, func(i, j int) bool {
		return res.Posts[i].PublishedAt > res.Posts[j].PublishedAt
	})
	if len(res.Posts) > 24 {
		res.Posts = res.Posts[:24]
	}
	if len(res.Posts) == 0 && nick == "" && albumTitle == "" {
		return res, fmt.Errorf("未读取到该公众号合集的公开文章列表，请检查合集链接是否有效")
	}
	return res, nil
}

// ---------- 2. Generic RSS 2.0 / Atom 1.0 Feed (compatible with WeWe-RSS, blogs, newsletters) ----------

// FetchRSSDirect fetches a standard RSS 2.0 or Atom 1.0 feed in pure Go.
func FetchRSSDirect(ctx context.Context, hc, directHC *http.Client, acc *RadarAccount) (DirectFetchResult, error) {
	feedURL := strings.TrimSpace(acc.ProfileURL)
	if feedURL == "" {
		return DirectFetchResult{}, fmt.Errorf("RSS 订阅链接不能为空")
	}
	client := hc
	if u, err := url.Parse(feedURL); err == nil {
		h := strings.ToLower(u.Hostname())
		if h == "127.0.0.1" || h == "localhost" || strings.HasPrefix(h, "192.168.") || strings.HasPrefix(h, "10.") {
			client = directHC
		}
	}
	if client == nil {
		client = directHC
	}
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, feedURL, nil)
	if err != nil {
		return DirectFetchResult{}, err
	}
	req.Header.Set("User-Agent", radarBrowserUA)
	req.Header.Set("Accept", "application/rss+xml, application/atom+xml, application/xml, text/xml, */*")

	resp, err := client.Do(req)
	if err != nil && directHC != nil && client != directHC {
		req2, rErr := http.NewRequestWithContext(ctx, http.MethodGet, feedURL, nil)
		if rErr == nil {
			req2.Header = req.Header.Clone()
			resp, err = directHC.Do(req2)
		}
	}
	if err != nil {
		return DirectFetchResult{}, fmt.Errorf("拉取 RSS 订阅失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return DirectFetchResult{}, fmt.Errorf("RSS 订阅返回 HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return DirectFetchResult{}, err
	}
	return ParseRSSOrAtomFeed(raw, feedURL)
}

type radarRSSDoc struct {
	Channel struct {
		Title       string `xml:"title"`
		Description string `xml:"description"`
		Image       struct {
			URL string `xml:"url"`
		} `xml:"image"`
		Items []struct {
			Title          string `xml:"title"`
			Link           string `xml:"link"`
			GUID           string `xml:"guid"`
			Description    string `xml:"description"`
			ContentEncoded string `xml:"encoded"`
			PubDate        string `xml:"pubDate"`
			Enclosure      struct {
				URL  string `xml:"url,attr"`
				Type string `xml:"type,attr"`
			} `xml:"enclosure"`
			MediaThumbnail struct {
				URL string `xml:"url,attr"`
			} `xml:"thumbnail"`
			MediaContent struct {
				URL  string `xml:"url,attr"`
				Type string `xml:"type,attr"`
			} `xml:"content"`
		} `xml:"item"`
	} `xml:"channel"`
}

type radarAtomDoc struct {
	Title    string `xml:"title"`
	Subtitle string `xml:"subtitle"`
	Icon     string `xml:"icon"`
	Logo     string `xml:"logo"`
	Entries  []struct {
		ID        string `xml:"id"`
		Title     string `xml:"title"`
		Summary   string `xml:"summary"`
		Content   string `xml:"content"`
		Published string `xml:"published"`
		Updated   string `xml:"updated"`
		Links     []struct {
			Href string `xml:"href,attr"`
			Rel  string `xml:"rel,attr"`
			Type string `xml:"type,attr"`
		} `xml:"link"`
		MediaGroup struct {
			Thumbnail struct {
				URL string `xml:"url,attr"`
			} `xml:"thumbnail"`
		} `xml:"group"`
	} `xml:"entry"`
}

// ParseRSSOrAtomFeed parses RSS 2.0 or Atom 1.0 XML bytes into a DirectFetchResult.
func ParseRSSOrAtomFeed(raw []byte, feedURL string) (DirectFetchResult, error) {
	var rss radarRSSDoc
	if err := xml.Unmarshal(raw, &rss); err == nil && (strings.TrimSpace(rss.Channel.Title) != "" || len(rss.Channel.Items) > 0) {
		res := DirectFetchResult{
			Profile: RadarWorkerProfile{
				Name:           firstNonEmptyStr(cleanPlainHTML(rss.Channel.Title, 80), "RSS 订阅"),
				AvatarURL:      normalizeHTTPURL(rss.Channel.Image.URL),
				Bio:            cleanPlainHTML(rss.Channel.Description, 160),
				PlatformUserID: feedURL,
			},
		}
		for _, it := range rss.Channel.Items {
			title := cleanPlainHTML(it.Title, 180)
			link := strings.TrimSpace(it.Link)
			if title == "" && link == "" {
				continue
			}
			bodyHTML := firstNonEmptyStr(it.ContentEncoded, it.Description)
			cover := ""
			if strings.HasPrefix(strings.ToLower(it.Enclosure.Type), "image/") && it.Enclosure.URL != "" {
				cover = it.Enclosure.URL
			}
			if cover == "" && it.MediaThumbnail.URL != "" {
				cover = it.MediaThumbnail.URL
			}
			if cover == "" && it.MediaContent.URL != "" && (it.MediaContent.Type == "" || strings.HasPrefix(strings.ToLower(it.MediaContent.Type), "image/")) {
				cover = it.MediaContent.URL
			}
			if cover == "" {
				cover = extractFirstImgSrc(bodyHTML)
			}
			res.Posts = append(res.Posts, RadarWorkerPost{
				ItemID:      firstNonEmptyStr(strings.TrimSpace(it.GUID), link),
				Title:       firstNonEmptyStr(title, link),
				Summary:     cleanPlainHTML(firstNonEmptyStr(it.Description, it.ContentEncoded), 260),
				SourceURL:   link,
				CoverURL:    normalizeHTTPURL(cover),
				CoverWidth:  16,
				CoverHeight: 9,
				ContentType: ContentArticle,
				PublishedAt: parseFlexibleTime(it.PubDate),
				Metrics:     Metrics{MetricSource: "feed"},
			})
			if len(res.Posts) >= 24 {
				break
			}
		}
		return res, nil
	}

	var atom radarAtomDoc
	if err := xml.Unmarshal(raw, &atom); err == nil && (strings.TrimSpace(atom.Title) != "" || len(atom.Entries) > 0) {
		res := DirectFetchResult{
			Profile: RadarWorkerProfile{
				Name:           firstNonEmptyStr(cleanPlainHTML(atom.Title, 80), "Atom 订阅"),
				AvatarURL:      normalizeHTTPURL(firstNonEmptyStr(atom.Icon, atom.Logo)),
				Bio:            cleanPlainHTML(atom.Subtitle, 160),
				PlatformUserID: feedURL,
			},
		}
		for _, e := range atom.Entries {
			title := cleanPlainHTML(e.Title, 180)
			link := ""
			cover := strings.TrimSpace(e.MediaGroup.Thumbnail.URL)
			for _, lk := range e.Links {
				href := strings.TrimSpace(lk.Href)
				if href == "" {
					continue
				}
				if strings.EqualFold(lk.Rel, "enclosure") && strings.HasPrefix(strings.ToLower(lk.Type), "image/") && cover == "" {
					cover = href
					continue
				}
				if link == "" && (lk.Rel == "" || strings.EqualFold(lk.Rel, "alternate")) {
					link = href
				}
			}
			if link == "" && len(e.Links) > 0 {
				link = strings.TrimSpace(e.Links[0].Href)
			}
			if title == "" && link == "" {
				continue
			}
			bodyHTML := firstNonEmptyStr(e.Content, e.Summary)
			if cover == "" {
				cover = extractFirstImgSrc(bodyHTML)
			}
			res.Posts = append(res.Posts, RadarWorkerPost{
				ItemID:      firstNonEmptyStr(strings.TrimSpace(e.ID), link),
				Title:       firstNonEmptyStr(title, link),
				Summary:     cleanPlainHTML(firstNonEmptyStr(e.Summary, e.Content), 260),
				SourceURL:   link,
				CoverURL:    normalizeHTTPURL(cover),
				CoverWidth:  16,
				CoverHeight: 9,
				ContentType: ContentArticle,
				PublishedAt: parseFlexibleTime(firstNonEmptyStr(e.Published, e.Updated)),
				Metrics:     Metrics{MetricSource: "feed"},
			})
			if len(res.Posts) >= 24 {
				break
			}
		}
		return res, nil
	}

	return DirectFetchResult{}, fmt.Errorf("未能识别为有效的 RSS 2.0 或 Atom 1.0 订阅源")
}

// ---------- 3. WeChat Channels (Official Keyless Finder Preview APIs) ----------

// WechatChannelsResolvedFeed holds metadata parsed from a public WeChat Channels share link.
type WechatChannelsResolvedFeed struct {
	ShortURI        string  `json:"shortUri,omitempty"`
	ExportID        string  `json:"exportId,omitempty"`
	Title           string  `json:"title"`
	Summary         string  `json:"summary,omitempty"`
	AuthorName      string  `json:"authorName,omitempty"`
	AuthorAvatar    string  `json:"authorAvatar,omitempty"`
	CoverURL        string  `json:"coverUrl,omitempty"`
	SourceURL       string  `json:"sourceUrl,omitempty"`
	PublishedAt     string  `json:"publishedAt,omitempty"`
	Metrics         Metrics `json:"metrics"`
}

// FetchWechatChannelsDirect fetches either:
//   - a WeChat Channels creator preview profile (eid:<exportUsername>) via get_userpage, or
//   - a single shared video link (sph:<shortUri> / feed:<exportId>) via get_feed_info.
func FetchWechatChannelsDirect(ctx context.Context, directHC *http.Client, acc *RadarAccount) (DirectFetchResult, error) {
	if directHC == nil {
		directHC = &http.Client{Timeout: 20 * time.Second}
	}
	uid := strings.TrimSpace(acc.PlatformUserID)
	switch {
	case strings.HasPrefix(uid, "eid:"):
		eid := strings.TrimSpace(strings.TrimPrefix(uid, "eid:"))
		return fetchWechatChannelsUserPage(ctx, directHC, eid, acc.ProfileURL)
	case strings.HasPrefix(uid, "sph:"):
		shortURI := strings.TrimSpace(strings.TrimPrefix(uid, "sph:"))
		return fetchWechatChannelsSingleFeed(ctx, directHC, shortURI, "", acc.ProfileURL)
	case strings.HasPrefix(uid, "feed:"):
		exportID := strings.TrimSpace(strings.TrimPrefix(uid, "feed:"))
		return fetchWechatChannelsSingleFeed(ctx, directHC, "", exportID, acc.ProfileURL)
	case strings.HasPrefix(uid, "author:"):
		// Merged share-archive creator without a profile eid: nothing to poll remotely, stay healthy.
		return DirectFetchResult{
			Profile: RadarWorkerProfile{
				Name:           acc.Name,
				AvatarURL:      acc.AvatarURL,
				PlatformUserID: uid,
			},
		}, nil
	default:
		// Attempt to parse from ProfileURL as fallback.
		if p, err := ParseProfileURL(acc.ProfileURL); err == nil && p.Platform == PlatformWechatChannels && p.PlatformUserID != "" {
			cp := *acc
			cp.PlatformUserID = p.PlatformUserID
			return FetchWechatChannelsDirect(ctx, directHC, &cp)
		}
		return DirectFetchResult{}, fmt.Errorf("未识别的视频号标识，请粘贴视频号主页预览链接或 weixin.qq.com/sph/... 分享链接")
	}
}

func fetchWechatChannelsUserPage(ctx context.Context, hc *http.Client, exportUsername, profileURL string) (DirectFetchResult, error) {
	if exportUsername == "" {
		return DirectFetchResult{}, fmt.Errorf("缺少视频号主页 eid 参数")
	}
	payload := map[string]any{
		"baseReq":        map[string]any{},
		"exportUsername": exportUsername,
	}
	referer := "https://channels.weixin.qq.com/finder-preview/pages/profile?eid=" + url.QueryEscape(exportUsername)
	raw, err := postWechatChannelsPreviewJSON(ctx, hc, wechatChannelsUserPageAPI, referer, payload)
	if err != nil {
		return DirectFetchResult{}, err
	}
	return ParseWechatChannelsUserPageJSON(raw, exportUsername, firstNonEmptyStr(profileURL, referer))
}

func fetchWechatChannelsSingleFeed(ctx context.Context, hc *http.Client, shortURI, exportID, sourceURL string) (DirectFetchResult, error) {
	resolved, err := resolveWechatChannelsFeedByIDs(ctx, hc, shortURI, exportID, sourceURL)
	if err != nil {
		return DirectFetchResult{}, err
	}
	authorKey := ""
	if resolved.AuthorName != "" {
		authorKey = "author:" + resolved.AuthorName
	} else if shortURI != "" {
		authorKey = "sph:" + shortURI
	} else {
		authorKey = "feed:" + exportID
	}
	itemID := firstNonEmptyStr(resolved.ShortURI, resolved.ExportID)
	res := DirectFetchResult{
		Profile: RadarWorkerProfile{
			Name:           firstNonEmptyStr(resolved.AuthorName, "微信视频号"),
			AvatarURL:      resolved.AuthorAvatar,
			PlatformUserID: authorKey,
		},
		Posts: []RadarWorkerPost{
			{
				ItemID:      itemID,
				Title:       resolved.Title,
				Summary:     resolved.Summary,
				SourceURL:   firstNonEmptyStr(resolved.SourceURL, sourceURL),
				CoverURL:    resolved.CoverURL,
				CoverWidth:  9,
				CoverHeight: 16,
				ContentType: ContentVideo,
				PublishedAt: resolved.PublishedAt,
				Metrics:     resolved.Metrics,
			},
		},
	}
	return res, nil
}

// ResolveWechatChannelsURL resolves a public WeChat Channels share link (weixin.qq.com/sph/...
// or channels.weixin.qq.com/finder-preview/pages/sph?id=... / feed?eid=...) without login.
func ResolveWechatChannelsURL(ctx context.Context, directHC *http.Client, rawURL string) (WechatChannelsResolvedFeed, error) {
	if directHC == nil {
		directHC = &http.Client{Timeout: 18 * time.Second}
	}
	s := strings.TrimSpace(rawURL)
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return WechatChannelsResolvedFeed{}, fmt.Errorf("无效的视频号链接")
	}
	host := strings.ToLower(u.Hostname())
	shortURI := ""
	exportID := ""
	if host == "weixin.qq.com" {
		if m := wxSphShortRe.FindStringSubmatch(u.Path); len(m) == 2 {
			shortURI = m[1]
		}
	} else if host == "channels.weixin.qq.com" {
		shortURI = strings.TrimSpace(u.Query().Get("id"))
		exportID = strings.TrimSpace(u.Query().Get("eid"))
	}
	if shortURI == "" && exportID == "" {
		return WechatChannelsResolvedFeed{}, fmt.Errorf("未从链接中提取到视频号分享码（支持 https://weixin.qq.com/sph/...）")
	}
	canonURL := s
	if shortURI != "" {
		canonURL = "https://weixin.qq.com/sph/" + shortURI
	}
	return resolveWechatChannelsFeedByIDs(ctx, directHC, shortURI, exportID, canonURL)
}

func resolveWechatChannelsFeedByIDs(ctx context.Context, hc *http.Client, shortURI, exportID, sourceURL string) (WechatChannelsResolvedFeed, error) {
	payload := map[string]any{
		"baseReq": map[string]any{"generalToken": ""},
	}
	referer := wechatChannelsPreviewOrigin + "/"
	if shortURI != "" {
		payload["shortUri"] = shortURI
		referer = wechatChannelsPreviewOrigin + "/finder-preview/pages/sph?id=" + url.QueryEscape(shortURI)
	} else if exportID != "" {
		payload["exportId"] = exportID
		referer = wechatChannelsPreviewOrigin + "/finder-preview/pages/feed?eid=" + url.QueryEscape(exportID)
	} else {
		return WechatChannelsResolvedFeed{}, fmt.Errorf("缺少视频号分享码或 exportId")
	}
	raw, err := postWechatChannelsPreviewJSON(ctx, hc, wechatChannelsFeedInfoAPI, referer, payload)
	if err != nil {
		return WechatChannelsResolvedFeed{}, err
	}
	return ParseWechatChannelsFeedJSON(raw, shortURI, exportID, sourceURL)
}

func postWechatChannelsPreviewJSON(ctx context.Context, hc *http.Client, endpoint, referer string, payload any) ([]byte, error) {
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", radarBrowserUA)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", wechatChannelsPreviewOrigin)
	req.Header.Set("Referer", referer)
	req.Header.Set("Accept", "application/json, text/plain, */*")

	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("访问微信视频号预览接口失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("微信视频号预览接口返回 HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 4<<20))
}

// ParseWechatChannelsFeedJSON decodes finder-preview/api/feed/get_feed_info JSON.
func ParseWechatChannelsFeedJSON(raw []byte, shortURI, exportID, sourceURL string) (WechatChannelsResolvedFeed, error) {
	var body struct {
		ErrCode int    `json:"errCode"`
		ErrMsg  string `json:"errMsg"`
		Error   *struct {
			Name    string `json:"name"`
			Message string `json:"message"`
		} `json:"error"`
		Data struct {
			AuthorInfo struct {
				Nickname   string `json:"nickname"`
				HeadImgURL string `json:"headImgUrl"`
			} `json:"authorInfo"`
			FeedInfo struct {
				Description     string `json:"description"`
				Desc            string `json:"desc"`
				CoverURL        string `json:"coverUrl"`
				CreateTime      int64  `json:"createtime"`
				LikeCountFmt    string `json:"likeCountFmt"`
				FavCountFmt     string `json:"favCountFmt"`
				ForwardCountFmt string `json:"forwardCountFmt"`
				CommentCountFmt string `json:"commentCountFmt"`
			} `json:"feedInfo"`
			SceneInfo struct {
				DynamicExportID string `json:"dynamicExportId"`
			} `json:"sceneInfo"`
			ErrMsg struct {
				Type int    `json:"type"`
				Msg  string `json:"msg"`
			} `json:"errMsg"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return WechatChannelsResolvedFeed{}, fmt.Errorf("解析视频号接口响应失败：%w", err)
	}
	if body.Error != nil && body.Error.Message != "" {
		return WechatChannelsResolvedFeed{}, fmt.Errorf("视频号预览接口返回异常：%s", body.Error.Message)
	}
	if body.ErrCode != 0 {
		return WechatChannelsResolvedFeed{}, fmt.Errorf("视频号接口返回错误(%d)：%s", body.ErrCode, firstNonEmptyStr(body.ErrMsg, "请确认链接有效"))
	}
	if body.Data.ErrMsg.Type != 0 && body.Data.AuthorInfo.Nickname == "" && body.Data.FeedInfo.Description == "" {
		return WechatChannelsResolvedFeed{}, fmt.Errorf("该视频号内容当前不可公开预览：%s", firstNonEmptyStr(body.Data.ErrMsg.Msg, "可能已删除或设为私密"))
	}

	desc := strings.TrimSpace(firstNonEmptyStr(body.Data.FeedInfo.Description, body.Data.FeedInfo.Desc))
	title := trimRuneLen(strings.Split(desc, "\n")[0], 140)
	if title == "" {
		if body.Data.AuthorInfo.Nickname != "" {
			title = body.Data.AuthorInfo.Nickname + " 的视频号作品"
		} else {
			title = "视频号作品 " + shortTail(firstNonEmptyStr(shortURI, exportID), 6)
		}
	}
	dynEid := strings.TrimSpace(firstNonEmptyStr(body.Data.SceneInfo.DynamicExportID, exportID))
	pubAt := ""
	if body.Data.FeedInfo.CreateTime > 0 {
		pubAt = time.Unix(body.Data.FeedInfo.CreateTime, 0).UTC().Format(time.RFC3339)
	}
	return WechatChannelsResolvedFeed{
		ShortURI:     shortURI,
		ExportID:     dynEid,
		Title:        title,
		Summary:      trimRuneLen(desc, 400),
		AuthorName:   strings.TrimSpace(body.Data.AuthorInfo.Nickname),
		AuthorAvatar: normalizeHTTPURL(body.Data.AuthorInfo.HeadImgURL),
		CoverURL:     normalizeHTTPURL(body.Data.FeedInfo.CoverURL),
		SourceURL:    firstNonEmptyStr(sourceURL, "https://weixin.qq.com/sph/"+shortURI),
		PublishedAt:  pubAt,
		Metrics: Metrics{
			Likes:        ParseHumanCount(body.Data.FeedInfo.LikeCountFmt),
			Collects:     ParseHumanCount(body.Data.FeedInfo.FavCountFmt),
			Shares:       ParseHumanCount(body.Data.FeedInfo.ForwardCountFmt),
			Comments:     ParseHumanCount(body.Data.FeedInfo.CommentCountFmt),
			MetricSource: "api",
		},
	}, nil
}

// ParseWechatChannelsUserPageJSON decodes finder-preview/api/feed/get_userpage JSON.
func ParseWechatChannelsUserPageJSON(raw []byte, exportUsername, profileURL string) (DirectFetchResult, error) {
	var body struct {
		ErrCode int    `json:"errCode"`
		ErrMsg  string `json:"errMsg"`
		Error   *struct {
			Name    string `json:"name"`
			Message string `json:"message"`
		} `json:"error"`
		Data struct {
			AuthorInfo struct {
				Nickname    string `json:"nickname"`
				HeadImgURL  string `json:"headImgUrl"`
				Signature   string `json:"signature"`
				VerifyInfo  string `json:"verifyInfo"`
				Region      string `json:"region"`
				OriginalCnt int64  `json:"originalCnt"`
				LockWording string `json:"lockWording"`
			} `json:"authorInfo"`
			FeedInfo []struct {
				ExportID        string `json:"exportId"`
				DynamicExportID string `json:"dynamicExportId"`
				Desc            string `json:"desc"`
				Description     string `json:"description"`
				CoverURL        string `json:"coverUrl"`
				CreateTime      int64  `json:"createtime"`
				LikeCountFmt    string `json:"likeCountFmt"`
				FavCountFmt     string `json:"favCountFmt"`
				ForwardCountFmt string `json:"forwardCountFmt"`
				CommentCountFmt string `json:"commentCountFmt"`
			} `json:"feedInfo"`
			ErrMsg struct {
				Type int    `json:"type"`
				Msg  string `json:"msg"`
			} `json:"errMsg"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return DirectFetchResult{}, fmt.Errorf("解析视频号主页 JSON 失败：%w", err)
	}
	if body.Error != nil && body.Error.Message != "" {
		return DirectFetchResult{}, fmt.Errorf("视频号主页预览接口异常：%s", body.Error.Message)
	}
	if body.ErrCode != 0 {
		return DirectFetchResult{}, fmt.Errorf("视频号主页接口返回错误(%d)：%s", body.ErrCode, firstNonEmptyStr(body.ErrMsg, "请核对视频号主页链接"))
	}
	if body.Data.ErrMsg.Type != 0 && body.Data.AuthorInfo.Nickname == "" {
		return DirectFetchResult{}, fmt.Errorf("该视频号主页暂不可公开预览：%s", firstNonEmptyStr(body.Data.ErrMsg.Msg, body.Data.AuthorInfo.LockWording, "账号已设为私密或不可访问"))
	}

	bioParts := []string{}
	if v := strings.TrimSpace(body.Data.AuthorInfo.VerifyInfo); v != "" {
		bioParts = append(bioParts, v)
	}
	if s := strings.TrimSpace(body.Data.AuthorInfo.Signature); s != "" {
		bioParts = append(bioParts, s)
	}

	res := DirectFetchResult{
		Profile: RadarWorkerProfile{
			Name:           firstNonEmptyStr(strings.TrimSpace(body.Data.AuthorInfo.Nickname), "视频号 "+shortTail(exportUsername, 8)),
			AvatarURL:      normalizeHTTPURL(body.Data.AuthorInfo.HeadImgURL),
			Bio:            trimRuneLen(strings.Join(bioParts, " · "), 180),
			PlatformUserID: "eid:" + exportUsername,
			ProfileURL:     profileURL,
		},
	}

	for _, f := range body.Data.FeedInfo {
		desc := strings.TrimSpace(firstNonEmptyStr(f.Desc, f.Description))
		title := trimRuneLen(strings.Split(desc, "\n")[0], 140)
		if title == "" {
			title = res.Profile.Name + " 视频号动态"
		}
		eid := strings.TrimSpace(firstNonEmptyStr(f.ExportID, f.DynamicExportID))
		itemID := eid
		if itemID == "" {
			sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%s", exportUsername, f.CreateTime, title)))
			itemID = "sph_" + hex.EncodeToString(sum[:8])
		}
		srcURL := profileURL
		if eid != "" {
			srcURL = "https://channels.weixin.qq.com/finder-preview/pages/feed?eid=" + url.QueryEscape(eid)
		}
		pubAt := ""
		if f.CreateTime > 0 {
			pubAt = time.Unix(f.CreateTime, 0).UTC().Format(time.RFC3339)
		}
		res.Posts = append(res.Posts, RadarWorkerPost{
			ItemID:      itemID,
			Title:       title,
			Summary:     trimRuneLen(desc, 320),
			SourceURL:   srcURL,
			CoverURL:    normalizeHTTPURL(f.CoverURL),
			CoverWidth:  9,
			CoverHeight: 16,
			ContentType: ContentVideo,
			PublishedAt: pubAt,
			Metrics: Metrics{
				Likes:        ParseHumanCount(f.LikeCountFmt),
				Collects:     ParseHumanCount(f.FavCountFmt),
				Shares:       ParseHumanCount(f.ForwardCountFmt),
				Comments:     ParseHumanCount(f.CommentCountFmt),
				MetricSource: "api",
			},
		})
	}
	sort.Slice(res.Posts, func(i, j int) bool {
		return res.Posts[i].PublishedAt > res.Posts[j].PublishedAt
	})
	if len(res.Posts) > 24 {
		res.Posts = res.Posts[:24]
	}
	return res, nil
}

// ---------- Helpers ----------

func cleanPlainHTML(s string, maxRunes int) string {
	s = rssStripTagRe.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	s = strings.TrimSpace(rssSpacesRe.ReplaceAllString(s, " "))
	if maxRunes > 0 {
		return trimRuneLen(s, maxRunes)
	}
	return s
}

func extractFirstImgSrc(htmlDoc string) string {
	m := rssImgSrcRe.FindStringSubmatch(htmlDoc)
	if len(m) != 2 {
		return ""
	}
	u := strings.TrimSpace(html.UnescapeString(m[1]))
	if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "//") {
		return u
	}
	return ""
}

func parseFlexibleTime(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	layouts := []string{
		time.RFC3339,
		time.RFC3339Nano,
		time.RFC1123Z,
		time.RFC1123,
		time.RFC822Z,
		time.RFC822,
		"Mon, 2 Jan 2006 15:04:05 -0700",
		"Mon, 2 Jan 2006 15:04:05 MST",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05",
		"2006-01-02",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC().Format(time.RFC3339)
		}
	}
	return ""
}

func anyToString(v any) string {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case float64:
		return strconv.FormatInt(int64(x), 10)
	case int64:
		return strconv.FormatInt(x, 10)
	case int:
		return strconv.Itoa(x)
	default:
		return ""
	}
}

func anyToInt64(v any) int64 {
	switch x := v.(type) {
	case float64:
		return int64(x)
	case int64:
		return x
	case int:
		return int64(x)
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n
	default:
		return 0
	}
}

func unixAnyToRFC3339(v any) string {
	sec := anyToInt64(v)
	if sec <= 0 {
		return ""
	}
	if sec > 1e12 {
		sec = sec / 1000
	}
	return time.Unix(sec, 0).UTC().Format(time.RFC3339)
}
