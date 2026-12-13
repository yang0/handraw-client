package viral

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"
)

const radarBrowserUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

// DirectFetchResult is returned by pure-Go direct fetchers (YouTube, Bilibili).
type DirectFetchResult struct {
	Profile RadarWorkerProfile
	Posts   []RadarWorkerPost
}

var (
	ytMetaChannelIDRe  = regexp.MustCompile(`"channelId"\s*:\s*"(UC[A-Za-z0-9_-]{16,40})"`)
	ytMetaExternalIDRe = regexp.MustCompile(`"externalId"\s*:\s*"(UC[A-Za-z0-9_-]{16,40})"`)
	ytCanonChannelRe   = regexp.MustCompile(`https://www\.youtube\.com/channel/(UC[A-Za-z0-9_-]{16,40})`)
	ytOGTitleRe        = regexp.MustCompile(`(?i)<meta\s+property="og:title"\s+content="([^"]+)"`)
	ytOGImageRe        = regexp.MustCompile(`(?i)<meta\s+property="og:image"\s+content="([^"]+)"`)
)

// FetchYouTubeDirect resolves a YouTube channel URL (@handle or /channel/UC...)
// and fetches its latest 15 videos via YouTube's official keyless Atom RSS feed.
func FetchYouTubeDirect(ctx context.Context, hc *http.Client, acc *RadarAccount) (DirectFetchResult, error) {
	if hc == nil {
		hc = &http.Client{Timeout: 20 * time.Second}
	}
	res := DirectFetchResult{}
	channelID := strings.TrimSpace(acc.PlatformUserID)
	if !strings.HasPrefix(channelID, "UC") {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, acc.ProfileURL, nil)
		if err != nil {
			return res, err
		}
		req.Header.Set("User-Agent", radarBrowserUA)
		req.Header.Set("Accept-Language", "en-US,en;q=0.9,zh-CN;q=0.8")
		resp, err := hc.Do(req)
		if err != nil {
			return res, fmt.Errorf("访问 YouTube 频道页失败：%w", err)
		}
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if readErr != nil {
			return res, readErr
		}
		if resp.StatusCode >= 400 {
			return res, fmt.Errorf("YouTube 频道页返回 HTTP %d", resp.StatusCode)
		}
		page := string(raw)
		for _, re := range []*regexp.Regexp{ytCanonChannelRe, ytMetaExternalIDRe, ytMetaChannelIDRe} {
			if m := re.FindStringSubmatch(page); len(m) == 2 {
				channelID = m[1]
				break
			}
		}
		if m := ytOGTitleRe.FindStringSubmatch(page); len(m) == 2 {
			res.Profile.Name = html.UnescapeString(strings.TrimSpace(m[1]))
		}
		if m := ytOGImageRe.FindStringSubmatch(page); len(m) == 2 {
			res.Profile.AvatarURL = html.UnescapeString(strings.TrimSpace(m[1]))
		}
		if channelID == "" {
			return res, fmt.Errorf("未能从该 YouTube 页面解析出 channel_id，请尝试直接粘贴 /channel/UC... 链接")
		}
	}
	res.Profile.PlatformUserID = channelID
	if !strings.Contains(acc.ProfileURL, "/@") && !strings.Contains(acc.ProfileURL, "/channel/") {
		res.Profile.ProfileURL = "https://www.youtube.com/channel/" + channelID
	}

	rssURL := "https://www.youtube.com/feeds/videos.xml?channel_id=" + channelID
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rssURL, nil)
	if err != nil {
		return res, err
	}
	req.Header.Set("User-Agent", radarBrowserUA)
	resp, err := hc.Do(req)
	if err != nil {
		return res, fmt.Errorf("拉取 YouTube 官方 RSS 失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return res, fmt.Errorf("YouTube RSS 返回 HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return res, err
	}

	var feed struct {
		Title  string `xml:"title"`
		Author struct {
			Name string `xml:"name"`
		} `xml:"author"`
		Entries []struct {
			VideoID   string `xml:"videoId"`
			Title     string `xml:"title"`
			Published string `xml:"published"`
			Updated   string `xml:"updated"`
			Links     []struct {
				Rel  string `xml:"rel,attr"`
				Href string `xml:"href,attr"`
			} `xml:"link"`
			MediaGroup struct {
				Description string `xml:"description"`
				Thumbnail   struct {
					URL    string `xml:"url,attr"`
					Width  int    `xml:"width,attr"`
					Height int    `xml:"height,attr"`
				} `xml:"thumbnail"`
				Community struct {
					Statistics struct {
						Views int64 `xml:"views,attr"`
					} `xml:"statistics"`
					StarRating struct {
						Count int64 `xml:"count,attr"`
					} `xml:"starRating"`
				} `xml:"community"`
			} `xml:"group"`
		} `xml:"entry"`
	}
	if err := xml.Unmarshal(raw, &feed); err != nil {
		return res, fmt.Errorf("解析 YouTube RSS 失败：%w", err)
	}

	if res.Profile.Name == "" {
		res.Profile.Name = firstNonEmptyStr(feed.Author.Name, feed.Title)
	}
	posts := make([]RadarWorkerPost, 0, len(feed.Entries))
	for _, e := range feed.Entries {
		vid := strings.TrimSpace(e.VideoID)
		link := ""
		for _, l := range e.Links {
			if l.Rel == "" || l.Rel == "alternate" {
				link = strings.TrimSpace(l.Href)
				break
			}
		}
		if link == "" && vid != "" {
			link = "https://www.youtube.com/watch?v=" + vid
		}
		title := strings.TrimSpace(e.Title)
		if title == "" && link == "" {
			continue
		}
		thumb := strings.TrimSpace(e.MediaGroup.Thumbnail.URL)
		if thumb == "" && vid != "" {
			thumb = "https://i.ytimg.com/vi/" + vid + "/hqdefault.jpg"
		}
		pub := strings.TrimSpace(e.Published)
		if pub == "" {
			pub = strings.TrimSpace(e.Updated)
		}
		w, h := e.MediaGroup.Thumbnail.Width, e.MediaGroup.Thumbnail.Height
		if w <= 0 || h <= 0 {
			w, h = 480, 360
		}
		posts = append(posts, RadarWorkerPost{
			ItemID:      vid,
			Title:       title,
			Summary:     trimRuneLen(strings.TrimSpace(e.MediaGroup.Description), 260),
			SourceURL:   link,
			CoverURL:    thumb,
			CoverWidth:  w,
			CoverHeight: h,
			ContentType: ContentVideo,
			PublishedAt: pub,
			Metrics: Metrics{
				Views:        e.MediaGroup.Community.Statistics.Views,
				Likes:        e.MediaGroup.Community.StarRating.Count,
				MetricSource: "api",
			},
		})
	}
	res.Posts = posts
	return res, nil
}

// FetchBilibiliDirect fetches a Bilibili UP master's public profile card and latest
// archived videos via keyless domestic endpoints (card + seasons_series + masterpiece).
func FetchBilibiliDirect(ctx context.Context, directHC *http.Client, acc *RadarAccount) (DirectFetchResult, error) {
	if directHC == nil {
		directHC = &http.Client{Timeout: 18 * time.Second}
	}
	res := DirectFetchResult{}
	mid := strings.TrimSpace(acc.PlatformUserID)
	if mid == "" {
		return res, fmt.Errorf("缺少 B 站 UP 主 mid")
	}
	res.Profile.PlatformUserID = mid

	// 1. Fetch UP profile card (nickname, avatar, follower count, bio)
	cardURL := "https://api.bilibili.com/x/web-interface/card?mid=" + mid
	if raw, err := biliGetJSON(ctx, directHC, cardURL, "https://space.bilibili.com/"+mid); err == nil {
		var cardResp struct {
			Code int `json:"code"`
			Data struct {
				Card struct {
					Name string `json:"name"`
					Face string `json:"face"`
					Sign string `json:"sign"`
					Fans int64  `json:"fans"`
				} `json:"card"`
				Follower int64 `json:"follower"`
			} `json:"data"`
		}
		if json.Unmarshal(raw, &cardResp) == nil && cardResp.Code == 0 {
			res.Profile.Name = strings.TrimSpace(cardResp.Data.Card.Name)
			res.Profile.AvatarURL = normalizeHTTPURL(cardResp.Data.Card.Face)
			res.Profile.Bio = trimRuneLen(strings.TrimSpace(cardResp.Data.Card.Sign), 180)
			if cardResp.Data.Follower > 0 {
				res.Profile.Followers = cardResp.Data.Follower
			} else {
				res.Profile.Followers = cardResp.Data.Card.Fans
			}
		}
	}

	// 2. Fetch archives from seasons_series + masterpiece (both keyless & HTTP 200 without login).
	seenBV := map[string]bool{}
	var collected []RadarWorkerPost
	addArchive := func(bvid, title, pic string, pubdate int64, duration int, views, likes, favs, replies int64) {
		bvid = strings.TrimSpace(bvid)
		title = strings.TrimSpace(title)
		if bvid == "" || title == "" || seenBV[bvid] {
			return
		}
		seenBV[bvid] = true
		pubStr := ""
		if pubdate > 0 {
			pubStr = time.Unix(pubdate, 0).UTC().Format(time.RFC3339)
		}
		collected = append(collected, RadarWorkerPost{
			ItemID:      bvid,
			Title:       title,
			SourceURL:   "https://www.bilibili.com/video/" + bvid,
			CoverURL:    normalizeHTTPURL(pic),
			CoverWidth:  16,
			CoverHeight: 10,
			ContentType: ContentVideo,
			PublishedAt: pubStr,
			Metrics: Metrics{
				Views:        views,
				Likes:        likes,
				Collects:     favs,
				Comments:     replies,
				DurationSec:  duration,
				MetricSource: "api",
			},
		})
	}

	ssURL := "https://api.bilibili.com/x/polymer/web-space/home/seasons_series?mid=" + mid + "&page_num=1&page_size=10"
	if raw, err := biliGetJSON(ctx, directHC, ssURL, "https://space.bilibili.com/"+mid); err == nil {
		var ssResp struct {
			Code int `json:"code"`
			Data struct {
				ItemsLists struct {
					SeasonsList []struct {
						Archives []struct {
							BVID     string `json:"bvid"`
							Title    string `json:"title"`
							Pic      string `json:"pic"`
							PubDate  int64  `json:"pubdate"`
							Duration int    `json:"duration"`
							Stat     struct {
								View int64 `json:"view"`
							} `json:"stat"`
						} `json:"archives"`
					} `json:"seasons_list"`
					SeriesList []struct {
						Archives []struct {
							BVID     string `json:"bvid"`
							Title    string `json:"title"`
							Pic      string `json:"pic"`
							PubDate  int64  `json:"pubdate"`
							Duration int    `json:"duration"`
							Stat     struct {
								View int64 `json:"view"`
							} `json:"stat"`
						} `json:"archives"`
					} `json:"series_list"`
				} `json:"items_lists"`
			} `json:"data"`
		}
		if json.Unmarshal(raw, &ssResp) == nil && ssResp.Code == 0 {
			for _, s := range ssResp.Data.ItemsLists.SeasonsList {
				for _, a := range s.Archives {
					addArchive(a.BVID, a.Title, a.Pic, a.PubDate, a.Duration, a.Stat.View, 0, 0, 0)
				}
			}
			for _, s := range ssResp.Data.ItemsLists.SeriesList {
				for _, a := range s.Archives {
					addArchive(a.BVID, a.Title, a.Pic, a.PubDate, a.Duration, a.Stat.View, 0, 0, 0)
				}
			}
		}
	}

	mpURL := "https://api.bilibili.com/x/space/masterpiece?vmid=" + mid
	if raw, err := biliGetJSON(ctx, directHC, mpURL, "https://space.bilibili.com/"+mid); err == nil {
		var mpResp struct {
			Code int `json:"code"`
			Data []struct {
				BVID     string `json:"bvid"`
				Title    string `json:"title"`
				Pic      string `json:"pic"`
				PubDate  int64  `json:"pubdate"`
				Duration int    `json:"duration"`
				Stat     struct {
					View     int64 `json:"view"`
					Like     int64 `json:"like"`
					Favorite int64 `json:"favorite"`
					Reply    int64 `json:"reply"`
				} `json:"stat"`
			} `json:"data"`
		}
		if json.Unmarshal(raw, &mpResp) == nil && mpResp.Code == 0 {
			for _, a := range mpResp.Data {
				addArchive(a.BVID, a.Title, a.Pic, a.PubDate, a.Duration, a.Stat.View, a.Stat.Like, a.Stat.Favorite, a.Stat.Reply)
			}
		}
	}

	// Sort newest-first and keep top 24.
	sort.Slice(collected, func(i, j int) bool {
		return collected[i].PublishedAt > collected[j].PublishedAt
	})
	if len(collected) > 24 {
		collected = collected[:24]
	}
	res.Posts = collected
	if res.Profile.Name == "" && len(res.Posts) == 0 {
		return res, fmt.Errorf("未获取到该 B 站 UP 主公开数据，请核对空间链接")
	}
	return res, nil
}

func biliGetJSON(ctx context.Context, hc *http.Client, targetURL, referer string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", radarBrowserUA)
	req.Header.Set("Referer", referer)
	req.Header.Set("Accept", "application/json, */*")
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 4<<20))
}

func normalizeHTTPURL(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "//") {
		return "https:" + s
	}
	if strings.HasPrefix(s, "http://") {
		return "https://" + strings.TrimPrefix(s, "http://")
	}
	return s
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func trimRuneLen(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes]) + "…"
}
