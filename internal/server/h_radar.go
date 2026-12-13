package server

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/yang0/handraw-client/internal/appdir"
)

// RadarTrendItem represents a single normalized hot topic from a public trend board (#509).
type RadarTrendItem struct {
	ID       string `json:"id"`
	Source   string `json:"source"`
	SourceCN string `json:"sourceCn"`
	Rank     int    `json:"rank"`
	Title    string `json:"title"`
	Summary  string `json:"summary,omitempty"`
	HotText  string `json:"hotText,omitempty"`
	URL      string `json:"url"`
}

type radarSourceStatus struct {
	Source   string `json:"source"`
	SourceCN string `json:"sourceCn"`
	OK       bool   `json:"ok"`
	Count    int    `json:"count"`
	Error    string `json:"error,omitempty"`
}

type radarTrendCacheEntry struct {
	Items     []RadarTrendItem
	Status    radarSourceStatus
	FetchedAt time.Time
}

type RadarRSSFeed struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	URL         string `json:"url"`
	AddedAt     string `json:"addedAt"`
	LastError   string `json:"lastError,omitempty"`
	LastFetched string `json:"lastFetched,omitempty"`
}

type RadarRSSItem struct {
	ID          string `json:"id"`
	FeedID      string `json:"feedId"`
	FeedTitle   string `json:"feedTitle"`
	Title       string `json:"title"`
	Summary     string `json:"summary,omitempty"`
	URL         string `json:"url"`
	PublishedAt string `json:"publishedAt,omitempty"`
}

type radarRSSCacheEntry struct {
	Items     []RadarRSSItem
	Err       string
	FetchedAt time.Time
}

var (
	radarMu         sync.Mutex
	radarTrendCache = map[string]radarTrendCacheEntry{}
	radarRSSCache   = map[string]radarRSSCacheEntry{}
	radarHTMLTagRe  = regexp.MustCompile(`<[^>]+>`)
)

const radarCacheTTL = 10 * time.Minute

type radarSourceDef struct {
	ID      string
	LabelCN string
	Fetch   func(ctx context.Context) ([]RadarTrendItem, error)
}

func radarSources() []radarSourceDef {
	return []radarSourceDef{
		{ID: "zhihu", LabelCN: "知乎热榜", Fetch: fetchZhihuTrends},
		{ID: "weibo", LabelCN: "微博热搜", Fetch: fetchWeiboTrends},
		{ID: "bilibili", LabelCN: "B站热门", Fetch: fetchBilibiliTrends},
		{ID: "baidu", LabelCN: "百度热搜", Fetch: fetchBaiduTrends},
		{ID: "douyin", LabelCN: "抖音热榜", Fetch: fetchDouyinTrends},
		{ID: "hn", LabelCN: "科技 HN", Fetch: fetchHackerNewsTrends},
	}
}

func radarHTTPGet(ctx context.Context, rawURL string, extraHeaders map[string]string) ([]byte, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	if err := validatePublicHTTPURL(u); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "application/json, application/xml, text/xml, text/html, */*;q=0.8")
	for k, v := range extraHeaders {
		req.Header.Set(k, v)
	}
	client := &http.Client{
		Timeout: 8 * time.Second,
		Transport: &http.Transport{
			Proxy:       http.ProxyFromEnvironment,
			DialContext: safeExtractDialContext,
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 4<<20))
}

func cleanRadarText(raw string, maxRunes int) string {
	s := radarHTMLTagRe.ReplaceAllString(raw, " ")
	s = html.UnescapeString(s)
	s = strings.Join(strings.Fields(s), " ")
	if maxRunes > 0 {
		r := []rune(s)
		if len(r) > maxRunes {
			return string(r[:maxRunes]) + "…"
		}
	}
	return s
}

func fetchZhihuTrends(ctx context.Context) ([]RadarTrendItem, error) {
	body, err := radarHTTPGet(ctx, "https://www.zhihu.com/api/v3/feed/topstory/hot-lists/total?limit=25", map[string]string{
		"Referer": "https://www.zhihu.com/hot",
	})
	if err != nil {
		return nil, err
	}
	var payload struct {
		Data []struct {
			DetailText string `json:"detail_text"`
			Target     struct {
				ID      any    `json:"id"`
				Title   string `json:"title"`
				Excerpt string `json:"excerpt"`
				URL     string `json:"url"`
			} `json:"target"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	out := make([]RadarTrendItem, 0, len(payload.Data))
	for i, it := range payload.Data {
		title := cleanRadarText(it.Target.Title, 120)
		if title == "" {
			continue
		}
		link := strings.TrimSpace(it.Target.URL)
		if strings.Contains(link, "api.zhihu.com/questions/") {
			link = strings.Replace(link, "api.zhihu.com/questions/", "www.zhihu.com/question/", 1)
		}
		if link == "" && it.Target.ID != nil {
			link = fmt.Sprintf("https://www.zhihu.com/question/%v", it.Target.ID)
		}
		out = append(out, RadarTrendItem{
			ID:       fmt.Sprintf("zhihu-%d", i+1),
			Source:   "zhihu",
			SourceCN: "知乎热榜",
			Rank:     i + 1,
			Title:    title,
			Summary:  cleanRadarText(it.Target.Excerpt, 180),
			HotText:  strings.TrimSpace(it.DetailText),
			URL:      link,
		})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("未获取到知乎热榜条目")
	}
	return out, nil
}

func fetchWeiboTrends(ctx context.Context) ([]RadarTrendItem, error) {
	body, err := radarHTTPGet(ctx, "https://weibo.com/ajax/side/hotSearch", map[string]string{
		"Referer": "https://weibo.com/",
	})
	if err != nil {
		return nil, err
	}
	var payload struct {
		Data struct {
			Realtime []struct {
				Note string `json:"note"`
				Word string `json:"word"`
				Num  int64  `json:"num"`
				Ad   int    `json:"is_ad"`
			} `json:"realtime"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	out := make([]RadarTrendItem, 0, 25)
	rank := 0
	for _, it := range payload.Data.Realtime {
		if it.Ad != 0 {
			continue
		}
		title := cleanRadarText(firstStr(it.Note, it.Word), 100)
		if title == "" {
			continue
		}
		rank++
		hot := ""
		if it.Num >= 10000 {
			hot = fmt.Sprintf("%.1f万热度", float64(it.Num)/10000.0)
		} else if it.Num > 0 {
			hot = fmt.Sprintf("%d", it.Num)
		}
		out = append(out, RadarTrendItem{
			ID:       fmt.Sprintf("weibo-%d", rank),
			Source:   "weibo",
			SourceCN: "微博热搜",
			Rank:     rank,
			Title:    title,
			HotText:  hot,
			URL:      "https://s.weibo.com/weibo?q=" + url.QueryEscape("#"+title+"#"),
		})
		if rank >= 25 {
			break
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("未获取到微博热搜条目")
	}
	return out, nil
}

func fetchBilibiliTrends(ctx context.Context) ([]RadarTrendItem, error) {
	body, err := radarHTTPGet(ctx, "https://api.bilibili.com/x/web-interface/ranking/v2?rid=0&type=all", map[string]string{
		"Referer": "https://www.bilibili.com/",
	})
	if err != nil {
		return nil, err
	}
	var payload struct {
		Data struct {
			List []struct {
				Title string `json:"title"`
				Desc  string `json:"desc"`
				Bvid  string `json:"bvid"`
				Owner struct {
					Name string `json:"name"`
				} `json:"owner"`
				Stat struct {
					View int64 `json:"view"`
				} `json:"stat"`
			} `json:"list"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	out := make([]RadarTrendItem, 0, 25)
	for i, it := range payload.Data.List {
		if i >= 25 {
			break
		}
		title := cleanRadarText(it.Title, 120)
		if title == "" {
			continue
		}
		hot := ""
		if it.Stat.View >= 10000 {
			hot = fmt.Sprintf("%.1f万播放", float64(it.Stat.View)/10000.0)
		}
		summary := cleanRadarText(it.Desc, 160)
		if it.Owner.Name != "" {
			if summary != "" {
				summary = "UP：" + it.Owner.Name + " · " + summary
			} else {
				summary = "UP：" + it.Owner.Name
			}
		}
		out = append(out, RadarTrendItem{
			ID:       fmt.Sprintf("bilibili-%d", i+1),
			Source:   "bilibili",
			SourceCN: "B站热门",
			Rank:     i + 1,
			Title:    title,
			Summary:  summary,
			HotText:  hot,
			URL:      "https://www.bilibili.com/video/" + url.PathEscape(it.Bvid),
		})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("未获取到B站热门条目")
	}
	return out, nil
}

func fetchBaiduTrends(ctx context.Context) ([]RadarTrendItem, error) {
	body, err := radarHTTPGet(ctx, "https://top.baidu.com/api/board?platform=wise&tab=realtime", map[string]string{
		"Referer": "https://top.baidu.com/",
	})
	if err != nil {
		return nil, err
	}
	var payload struct {
		Data struct {
			Cards []struct {
				Content []struct {
					Word     string `json:"word"`
					Desc     string `json:"desc"`
					HotScore string `json:"hotScore"`
					URL      string `json:"url"`
					RawURL   string `json:"rawUrl"`
				} `json:"content"`
			} `json:"cards"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	out := make([]RadarTrendItem, 0, 25)
	rank := 0
	for _, card := range payload.Data.Cards {
		for _, it := range card.Content {
			title := cleanRadarText(it.Word, 100)
			if title == "" {
				continue
			}
			rank++
			link := firstStr(strings.TrimSpace(it.RawURL), strings.TrimSpace(it.URL))
			if link == "" {
				link = "https://www.baidu.com/s?wd=" + url.QueryEscape(title)
			}
			out = append(out, RadarTrendItem{
				ID:       fmt.Sprintf("baidu-%d", rank),
				Source:   "baidu",
				SourceCN: "百度热搜",
				Rank:     rank,
				Title:    title,
				Summary:  cleanRadarText(it.Desc, 160),
				HotText:  strings.TrimSpace(it.HotScore),
				URL:      link,
			})
			if rank >= 25 {
				break
			}
		}
		if rank >= 25 {
			break
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("未获取到百度热搜条目")
	}
	return out, nil
}

func fetchDouyinTrends(ctx context.Context) ([]RadarTrendItem, error) {
	body, err := radarHTTPGet(ctx, "https://www.iesdouyin.com/web/api/v2/hotsearch/billboard/word/", map[string]string{
		"Referer": "https://www.douyin.com/",
	})
	if err != nil {
		return nil, err
	}
	var payload struct {
		WordList []struct {
			Word     string `json:"word"`
			HotValue int64  `json:"hot_value"`
		} `json:"word_list"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	out := make([]RadarTrendItem, 0, 25)
	for i, it := range payload.WordList {
		if i >= 25 {
			break
		}
		title := cleanRadarText(it.Word, 100)
		if title == "" {
			continue
		}
		hot := ""
		if it.HotValue >= 10000 {
			hot = fmt.Sprintf("%.1f万热度", float64(it.HotValue)/10000.0)
		}
		out = append(out, RadarTrendItem{
			ID:       fmt.Sprintf("douyin-%d", i+1),
			Source:   "douyin",
			SourceCN: "抖音热榜",
			Rank:     i + 1,
			Title:    title,
			HotText:  hot,
			URL:      "https://www.douyin.com/search/" + url.PathEscape(title),
		})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("未获取到抖音热榜条目")
	}
	return out, nil
}

func fetchHackerNewsTrends(ctx context.Context) ([]RadarTrendItem, error) {
	body, err := radarHTTPGet(ctx, "https://hn.algolia.com/api/v1/search?tags=front_page&hitsPerPage=20", nil)
	if err != nil {
		return nil, err
	}
	var payload struct {
		Hits []struct {
			ObjectID    string `json:"objectID"`
			Title       string `json:"title"`
			URL         string `json:"url"`
			Points      int    `json:"points"`
			NumComments int    `json:"num_comments"`
			Author      string `json:"author"`
		} `json:"hits"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	out := make([]RadarTrendItem, 0, len(payload.Hits))
	for i, it := range payload.Hits {
		title := cleanRadarText(it.Title, 140)
		if title == "" {
			continue
		}
		link := strings.TrimSpace(it.URL)
		if link == "" {
			link = "https://news.ycombinator.com/item?id=" + url.QueryEscape(it.ObjectID)
		}
		out = append(out, RadarTrendItem{
			ID:       fmt.Sprintf("hn-%d", i+1),
			Source:   "hn",
			SourceCN: "科技 HN",
			Rank:     i + 1,
			Title:    title,
			Summary:  fmt.Sprintf("%d 分 · %d 评论 · by %s", it.Points, it.NumComments, it.Author),
			HotText:  fmt.Sprintf("%d pts", it.Points),
			URL:      link,
		})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("未获取到 Hacker News 热门条目")
	}
	return out, nil
}

func (s *Server) radarTrends(w http.ResponseWriter, r *http.Request) (any, error) {
	sourceFilter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("source")))
	force := r.URL.Query().Get("force") == "1"

	defs := radarSources()
	selected := make([]radarSourceDef, 0, len(defs))
	for _, d := range defs {
		if sourceFilter == "" || sourceFilter == "all" || sourceFilter == d.ID {
			selected = append(selected, d)
		}
	}
	if len(selected) == 0 {
		return nil, bad("不支持的热榜来源：" + sourceFilter)
	}

	type resultPair struct {
		items  []RadarTrendItem
		status radarSourceStatus
	}
	results := make([]resultPair, len(selected))
	var wg sync.WaitGroup
	for idx, def := range selected {
		wg.Add(1)
		go func(i int, d radarSourceDef) {
			defer wg.Done()
			if !force {
				radarMu.Lock()
				cached, ok := radarTrendCache[d.ID]
				radarMu.Unlock()
				if ok && time.Since(cached.FetchedAt) < radarCacheTTL {
					results[i] = resultPair{items: cached.Items, status: cached.Status}
					return
				}
			}
			fctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
			defer cancel()
			items, err := d.Fetch(fctx)
			st := radarSourceStatus{
				Source:   d.ID,
				SourceCN: d.LabelCN,
				OK:       err == nil && len(items) > 0,
				Count:    len(items),
			}
			if err != nil {
				st.Error = err.Error()
			}
			radarMu.Lock()
			if st.OK {
				radarTrendCache[d.ID] = radarTrendCacheEntry{Items: items, Status: st, FetchedAt: time.Now()}
			}
			radarMu.Unlock()
			results[i] = resultPair{items: items, status: st}
		}(idx, def)
	}
	wg.Wait()

	allItems := make([]RadarTrendItem, 0, 80)
	statuses := make([]radarSourceStatus, 0, len(results))
	for _, rp := range results {
		statuses = append(statuses, rp.status)
		allItems = append(allItems, rp.items...)
	}
	// When viewing "all", interleave by rank so every platform surfaces near the top.
	if sourceFilter == "" || sourceFilter == "all" {
		sort.SliceStable(allItems, func(i, j int) bool {
			return allItems[i].Rank < allItems[j].Rank
		})
	}
	return map[string]any{
		"ok":       true,
		"items":    allItems,
		"sources":  statuses,
		"cachedAt": time.Now().UTC().Format(time.RFC3339),
	}, nil
}

// ---------- RSS / Atom Subscriptions ----------

func radarRSSStorePath() string {
	return filepath.Join(appdir.Root(), "radar_rss_feeds.json")
}

func loadRadarRSSFeeds() []RadarRSSFeed {
	raw, err := os.ReadFile(radarRSSStorePath())
	if err != nil {
		return []RadarRSSFeed{}
	}
	var list []RadarRSSFeed
	if json.Unmarshal(raw, &list) != nil {
		return []RadarRSSFeed{}
	}
	return list
}

func saveRadarRSSFeeds(feeds []RadarRSSFeed) error {
	p := radarRSSStorePath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(feeds, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, data, 0o600)
}

type xmlRSSDoc struct {
	Channel struct {
		Title string `xml:"title"`
		Items []struct {
			Title       string `xml:"title"`
			Link        string `xml:"link"`
			Description string `xml:"description"`
			PubDate     string `xml:"pubDate"`
			GUID        string `xml:"guid"`
		} `xml:"item"`
	} `xml:"channel"`
}

type xmlAtomDoc struct {
	Title   string `xml:"title"`
	Entries []struct {
		ID        string `xml:"id"`
		Title     string `xml:"title"`
		Summary   string `xml:"summary"`
		Content   string `xml:"content"`
		Updated   string `xml:"updated"`
		Published string `xml:"published"`
		Links     []struct {
			Href string `xml:"href,attr"`
			Rel  string `xml:"rel,attr"`
		} `xml:"link"`
	} `xml:"entry"`
}

func parseRSSOrAtom(feedID, fallbackTitle string, data []byte) (string, []RadarRSSItem, error) {
	var rss xmlRSSDoc
	if err := xml.Unmarshal(data, &rss); err == nil && (rss.Channel.Title != "" || len(rss.Channel.Items) > 0) {
		feedTitle := firstStr(cleanRadarText(rss.Channel.Title, 80), fallbackTitle, "RSS 订阅")
		items := make([]RadarRSSItem, 0, len(rss.Channel.Items))
		for i, it := range rss.Channel.Items {
			if i >= 25 {
				break
			}
			title := cleanRadarText(it.Title, 140)
			if title == "" {
				continue
			}
			items = append(items, RadarRSSItem{
				ID:          fmt.Sprintf("%s-%d", feedID, i+1),
				FeedID:      feedID,
				FeedTitle:   feedTitle,
				Title:       title,
				Summary:     cleanRadarText(it.Description, 220),
				URL:         strings.TrimSpace(it.Link),
				PublishedAt: strings.TrimSpace(it.PubDate),
			})
		}
		return feedTitle, items, nil
	}

	var atom xmlAtomDoc
	if err := xml.Unmarshal(data, &atom); err == nil && (atom.Title != "" || len(atom.Entries) > 0) {
		feedTitle := firstStr(cleanRadarText(atom.Title, 80), fallbackTitle, "Atom 订阅")
		items := make([]RadarRSSItem, 0, len(atom.Entries))
		for i, it := range atom.Entries {
			if i >= 25 {
				break
			}
			title := cleanRadarText(it.Title, 140)
			if title == "" {
				continue
			}
			link := ""
			for _, lk := range it.Links {
				if lk.Href != "" && (lk.Rel == "" || lk.Rel == "alternate") {
					link = strings.TrimSpace(lk.Href)
					break
				}
			}
			if link == "" && len(it.Links) > 0 {
				link = strings.TrimSpace(it.Links[0].Href)
			}
			items = append(items, RadarRSSItem{
				ID:          fmt.Sprintf("%s-%d", feedID, i+1),
				FeedID:      feedID,
				FeedTitle:   feedTitle,
				Title:       title,
				Summary:     cleanRadarText(firstStr(it.Summary, it.Content), 220),
				URL:         link,
				PublishedAt: firstStr(strings.TrimSpace(it.Published), strings.TrimSpace(it.Updated)),
			})
		}
		return feedTitle, items, nil
	}

	return "", nil, fmt.Errorf("未能识别为有效的 RSS 2.0 或 Atom 订阅源")
}

func fetchFeedItems(ctx context.Context, feed RadarRSSFeed, force bool) (string, []RadarRSSItem, error) {
	if !force {
		radarMu.Lock()
		cached, ok := radarRSSCache[feed.ID]
		radarMu.Unlock()
		if ok && time.Since(cached.FetchedAt) < radarCacheTTL && cached.Err == "" {
			return feed.Title, cached.Items, nil
		}
	}
	raw, err := radarHTTPGet(ctx, feed.URL, nil)
	if err != nil {
		return feed.Title, nil, err
	}
	title, items, err := parseRSSOrAtom(feed.ID, feed.Title, raw)
	if err != nil {
		return feed.Title, nil, err
	}
	radarMu.Lock()
	radarRSSCache[feed.ID] = radarRSSCacheEntry{Items: items, FetchedAt: time.Now()}
	radarMu.Unlock()
	return title, items, nil
}

func (s *Server) radarRSSList(w http.ResponseWriter, r *http.Request) (any, error) {
	force := r.URL.Query().Get("force") == "1"
	feedFilter := strings.TrimSpace(r.URL.Query().Get("feedId"))

	radarMu.Lock()
	feeds := loadRadarRSSFeeds()
	radarMu.Unlock()

	if len(feeds) == 0 {
		return map[string]any{"ok": true, "feeds": []RadarRSSFeed{}, "items": []RadarRSSItem{}}, nil
	}

	type rssRes struct {
		idx   int
		items []RadarRSSItem
		err   string
	}
	outRes := make([]rssRes, len(feeds))
	var wg sync.WaitGroup
	for i, f := range feeds {
		if feedFilter != "" && f.ID != feedFilter {
			continue
		}
		wg.Add(1)
		go func(idx int, fd RadarRSSFeed) {
			defer wg.Done()
			fctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
			defer cancel()
			_, items, err := fetchFeedItems(fctx, fd, force)
			if err != nil {
				outRes[idx] = rssRes{idx: idx, err: err.Error()}
				return
			}
			outRes[idx] = rssRes{idx: idx, items: items}
		}(i, f)
	}
	wg.Wait()

	allItems := make([]RadarRSSItem, 0, 60)
	for i := range feeds {
		if outRes[i].err != "" {
			feeds[i].LastError = outRes[i].err
		} else if len(outRes[i].items) > 0 {
			feeds[i].LastError = ""
			allItems = append(allItems, outRes[i].items...)
		}
	}
	return map[string]any{
		"ok":    true,
		"feeds": feeds,
		"items": allItems,
	}, nil
}

func (s *Server) radarRSSAdd(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		URL   string `json:"url"`
		Title string `json:"title"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	rawURL := strings.TrimSpace(req.URL)
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, bad("请输入有效的 RSS / Atom 链接")
	}
	if err := validatePublicHTTPURL(u); err != nil {
		return nil, bad(err.Error())
	}

	fctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	body, err := radarHTTPGet(fctx, rawURL, nil)
	if err != nil {
		return nil, bad("拉取 RSS 失败：" + err.Error())
	}
	feedID := "rss_" + uuid.NewString()[:8]
	parsedTitle, items, err := parseRSSOrAtom(feedID, strings.TrimSpace(req.Title), body)
	if err != nil {
		return nil, bad(err.Error())
	}
	finalTitle := firstStr(strings.TrimSpace(req.Title), parsedTitle, u.Hostname())
	for i := range items {
		items[i].FeedTitle = finalTitle
	}

	radarMu.Lock()
	defer radarMu.Unlock()
	feeds := loadRadarRSSFeeds()
	for _, existing := range feeds {
		if strings.EqualFold(strings.TrimSpace(existing.URL), rawURL) {
			return nil, bad("该 RSS 订阅源已存在")
		}
	}
	if len(feeds) >= 40 {
		return nil, bad("最多支持添加 40 个 RSS 订阅源")
	}
	now := time.Now().UTC().Format(time.RFC3339)
	feed := RadarRSSFeed{
		ID:          feedID,
		Title:       finalTitle,
		URL:         rawURL,
		AddedAt:     now,
		LastFetched: now,
	}
	feeds = append([]RadarRSSFeed{feed}, feeds...)
	if err := saveRadarRSSFeeds(feeds); err != nil {
		return nil, err
	}
	radarRSSCache[feedID] = radarRSSCacheEntry{Items: items, FetchedAt: time.Now()}
	return map[string]any{
		"ok":    true,
		"feed":  feed,
		"items": items,
	}, nil
}

func (s *Server) radarRSSDelete(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		return nil, bad("缺少订阅 ID")
	}
	radarMu.Lock()
	defer radarMu.Unlock()
	feeds := loadRadarRSSFeeds()
	next := make([]RadarRSSFeed, 0, len(feeds))
	found := false
	for _, f := range feeds {
		if f.ID == id {
			found = true
			continue
		}
		next = append(next, f)
	}
	if !found {
		return nil, notFound("未找到该 RSS 订阅源")
	}
	delete(radarRSSCache, id)
	if err := saveRadarRSSFeeds(next); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "id": id}, nil
}
