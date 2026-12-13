package viral

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// RSSFeedEntry defines a single feed URL inside an rss-driver manifest.
type RSSFeedEntry struct {
	Name     string   `json:"name,omitempty"`
	URL      string   `json:"url"`
	Category string   `json:"category,omitempty"`
	Platform string   `json:"platform,omitempty"`
	Tags     []string `json:"tags,omitempty"`
}

// RSSConfig is the config schema for driver="rss".
type RSSConfig struct {
	Feeds  []RSSFeedEntry `json:"feeds"`
	Direct bool           `json:"direct,omitempty"`
	Limit  int            `json:"limit,omitempty"`
}

func runRSSDriver(ctx context.Context, m *SourceManifest, opts RunOptions) (FeedResult, error) {
	var cfg RSSConfig
	if err := json.Unmarshal(m.Config, &cfg); err != nil {
		return FeedResult{}, fmt.Errorf("解析 RSS 配置失败：%w", err)
	}
	if len(cfg.Feeds) == 0 {
		return FeedResult{}, fmt.Errorf("RSS 信源未配置 feeds 列表")
	}
	hc := opts.HTTPClient
	if cfg.Direct && opts.DirectHTTP != nil {
		hc = opts.DirectHTTP
	}

	var all []FeedItem
	var errs []string
	for _, feed := range cfg.Feeds {
		rawURL := strings.TrimSpace(feed.URL)
		if rawURL == "" {
			continue
		}
		items, err := fetchSingleRSSFeed(ctx, hc, feed)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", firstNonEmpty(feed.Name, rawURL), err))
			continue
		}
		all = append(all, items...)
	}
	if len(all) == 0 && len(errs) > 0 {
		return FeedResult{}, fmt.Errorf("拉取 RSS 失败：%s", strings.Join(errs, "；"))
	}

	all = filterFeedItems(all, opts.Query, opts.Category)
	if cfg.Limit > 0 && len(all) > cfg.Limit {
		all = all[:cfg.Limit]
	}
	total := len(all)
	all = paginateFeedItems(all, opts.Offset, opts.Limit)
	warn := ""
	if len(errs) > 0 {
		warn = fmt.Sprintf("部分订阅源失败（%d 路）：%s", len(errs), strings.Join(errs, "；"))
	}
	return FeedResult{
		Items:   all,
		Total:   total,
		Warning: warn,
	}, nil
}

func fetchSingleRSSFeed(ctx context.Context, hc *http.Client, feed RSSFeedEntry) ([]FeedItem, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSpace(feed.URL), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "HandrawClient/1.0 (+https://handraw-style.com)")
	req.Header.Set("Accept", "application/rss+xml, application/atom+xml, application/feed+json, application/xml, text/xml, */*")
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 6<<20))
	if err != nil {
		return nil, err
	}
	return ParseFeedBytes(body, feed)
}

// ParseFeedBytes parses RSS 2.0, Atom 1.0, or JSON Feed 1.x bytes into FeedItems.
func ParseFeedBytes(body []byte, feed RSSFeedEntry) ([]FeedItem, error) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("空响应")
	}
	if trimmed[0] == '{' {
		return parseJSONFeed(trimmed, feed)
	}
	return parseXMLFeed(trimmed, feed)
}

func parseJSONFeed(body []byte, feed RSSFeedEntry) ([]FeedItem, error) {
	var jf struct {
		Title string `json:"title"`
		Items []struct {
			ID            string   `json:"id"`
			URL           string   `json:"url"`
			Title         string   `json:"title"`
			Summary       string   `json:"summary"`
			ContentText   string   `json:"content_text"`
			ContentHTML   string   `json:"content_html"`
			Image         string   `json:"image"`
			BannerImage   string   `json:"banner_image"`
			DatePublished string   `json:"date_published"`
			Tags          []string `json:"tags"`
			Authors       []struct {
				Name string `json:"name"`
			} `json:"authors"`
			Author *struct {
				Name string `json:"name"`
			} `json:"author"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &jf); err != nil {
		return nil, fmt.Errorf("解析 JSON Feed 失败：%w", err)
	}
	out := make([]FeedItem, 0, len(jf.Items))
	for _, it := range jf.Items {
		author := feed.Name
		if len(it.Authors) > 0 && it.Authors[0].Name != "" {
			author = it.Authors[0].Name
		} else if it.Author != nil && it.Author.Name != "" {
			author = it.Author.Name
		} else if author == "" {
			author = jf.Title
		}
		summary := firstNonEmpty(it.Summary, it.ContentText, stripHTMLText(it.ContentHTML))
		cover := firstNonEmpty(it.Image, it.BannerImage, extractFirstImgSrc(it.ContentHTML))
		tags := append([]string{}, feed.Tags...)
		tags = append(tags, it.Tags...)
		plat := feed.Platform
		if plat == "" && it.URL != "" {
			plat = InferPlatformFromURL(it.URL)
		}
		if plat == "" || plat == PlatformWeb {
			plat = PlatformRSS
		}
		out = append(out, FeedItem{
			ID:          it.ID,
			Platform:    plat,
			ContentType: ContentArticle,
			Title:       firstNonEmpty(it.Title, truncateRunes(summary, 60)),
			Summary:     truncateRunes(summary, 320),
			SourceURL:   it.URL,
			AuthorName:  author,
			CoverURL:    cover,
			PublishedAt: normalizeFeedTime(it.DatePublished),
			Category:    feed.Category,
			Tags:        tags,
			Metrics:     Metrics{MetricSource: "feed"},
		})
	}
	return out, nil
}

type xmlRSS struct {
	Channel struct {
		Title string `xml:"title"`
		Items []struct {
			Title       string   `xml:"title"`
			Link        string   `xml:"link"`
			GUID        string   `xml:"guid"`
			Description string   `xml:"description"`
			Encoded     string   `xml:"http://purl.org/rss/1.0/modules/content/ encoded"`
			PubDate     string   `xml:"pubDate"`
			Author      string   `xml:"author"`
			Creator     string   `xml:"http://purl.org/dc/elements/1.1/ creator"`
			Categories  []string `xml:"category"`
			Enclosure   struct {
				URL  string `xml:"url,attr"`
				Type string `xml:"type,attr"`
			} `xml:"enclosure"`
			MediaThumb struct {
				URL string `xml:"url,attr"`
			} `xml:"http://search.yahoo.com/mrss/ thumbnail"`
			MediaContent struct {
				URL  string `xml:"url,attr"`
				Type string `xml:"type,attr"`
			} `xml:"http://search.yahoo.com/mrss/ content"`
		} `xml:"item"`
	} `xml:"channel"`
}

type xmlAtom struct {
	Title   string `xml:"title"`
	Entries []struct {
		ID      string `xml:"id"`
		Title   string `xml:"title"`
		Summary string `xml:"summary"`
		Content string `xml:"content"`
		Updated string `xml:"updated"`
		Published string `xml:"published"`
		Author  struct {
			Name string `xml:"name"`
		} `xml:"author"`
		Links []struct {
			Href string `xml:"href,attr"`
			Rel  string `xml:"rel,attr"`
			Type string `xml:"type,attr"`
		} `xml:"link"`
		Categories []struct {
			Term string `xml:"term,attr"`
		} `xml:"category"`
		MediaThumb struct {
			URL string `xml:"url,attr"`
		} `xml:"http://search.yahoo.com/mrss/ thumbnail"`
		MediaGroup struct {
			Thumb struct {
				URL string `xml:"url,attr"`
			} `xml:"http://search.yahoo.com/mrss/ thumbnail"`
			Desc string `xml:"http://search.yahoo.com/mrss/ description"`
		} `xml:"http://search.yahoo.com/mrss/ group"`
	} `xml:"entry"`
}

func parseXMLFeed(body []byte, feed RSSFeedEntry) ([]FeedItem, error) {
	var rss xmlRSS
	if err := xml.Unmarshal(body, &rss); err == nil && len(rss.Channel.Items) > 0 {
		out := make([]FeedItem, 0, len(rss.Channel.Items))
		for _, it := range rss.Channel.Items {
			rawHTML := firstNonEmpty(it.Encoded, it.Description)
			summary := stripHTMLText(firstNonEmpty(it.Description, it.Encoded))
			cover := it.MediaThumb.URL
			if cover == "" && strings.HasPrefix(strings.ToLower(it.MediaContent.Type), "image/") {
				cover = it.MediaContent.URL
			}
			if cover == "" && strings.HasPrefix(strings.ToLower(it.Enclosure.Type), "image/") {
				cover = it.Enclosure.URL
			}
			if cover == "" {
				cover = extractFirstImgSrc(rawHTML)
			}
			author := firstNonEmpty(it.Creator, it.Author, feed.Name, rss.Channel.Title)
			tags := append([]string{}, feed.Tags...)
			tags = append(tags, it.Categories...)
			plat := feed.Platform
			if plat == "" && it.Link != "" {
				plat = InferPlatformFromURL(it.Link)
			}
			if plat == "" || plat == PlatformWeb {
				plat = PlatformRSS
			}
			out = append(out, FeedItem{
				ID:          firstNonEmpty(it.GUID, it.Link),
				Platform:    plat,
				ContentType: InferContentType(plat, ""),
				Title:       strings.TrimSpace(html.UnescapeString(it.Title)),
				Summary:     truncateRunes(summary, 320),
				SourceURL:   strings.TrimSpace(it.Link),
				AuthorName:  strings.TrimSpace(author),
				CoverURL:    strings.TrimSpace(cover),
				PublishedAt: normalizeFeedTime(it.PubDate),
				Category:    feed.Category,
				Tags:        tags,
				Metrics:     Metrics{MetricSource: "feed"},
			})
		}
		return out, nil
	}

	var atom xmlAtom
	if err := xml.Unmarshal(body, &atom); err == nil && len(atom.Entries) > 0 {
		out := make([]FeedItem, 0, len(atom.Entries))
		for _, e := range atom.Entries {
			link := ""
			cover := firstNonEmpty(e.MediaThumb.URL, e.MediaGroup.Thumb.URL)
			for _, l := range e.Links {
				if l.Rel == "" || l.Rel == "alternate" {
					if link == "" {
						link = l.Href
					}
				} else if l.Rel == "enclosure" && strings.HasPrefix(strings.ToLower(l.Type), "image/") && cover == "" {
					cover = l.Href
				}
			}
			rawHTML := firstNonEmpty(e.Content, e.Summary)
			if cover == "" {
				cover = extractFirstImgSrc(rawHTML)
			}
			summary := stripHTMLText(firstNonEmpty(e.Summary, e.MediaGroup.Desc, e.Content))
			author := firstNonEmpty(e.Author.Name, feed.Name, atom.Title)
			tags := append([]string{}, feed.Tags...)
			for _, c := range e.Categories {
				if c.Term != "" {
					tags = append(tags, c.Term)
				}
			}
			plat := feed.Platform
			if plat == "" && link != "" {
				plat = InferPlatformFromURL(link)
			}
			if plat == "" || plat == PlatformWeb {
				plat = PlatformRSS
			}
			out = append(out, FeedItem{
				ID:          firstNonEmpty(e.ID, link),
				Platform:    plat,
				ContentType: InferContentType(plat, ""),
				Title:       strings.TrimSpace(html.UnescapeString(e.Title)),
				Summary:     truncateRunes(summary, 320),
				SourceURL:   strings.TrimSpace(link),
				AuthorName:  strings.TrimSpace(author),
				CoverURL:    strings.TrimSpace(cover),
				PublishedAt: normalizeFeedTime(firstNonEmpty(e.Published, e.Updated)),
				Category:    feed.Category,
				Tags:        tags,
				Metrics:     Metrics{MetricSource: "feed"},
			})
		}
		return out, nil
	}
	return nil, fmt.Errorf("未识别的 RSS/Atom 格式")
}

var (
	htmlTagRe = regexp.MustCompile(`<[^>]+>`)
	imgTagRe  = regexp.MustCompile(`(?i)<img\b[^>]*>`)
	imgSrcRe  = regexp.MustCompile(`(?i)src=["']([^"']+)["']`)
	spaceRe   = regexp.MustCompile(`\s+`)
)

func stripHTMLText(raw string) string {
	if raw == "" {
		return ""
	}
	s := htmlTagRe.ReplaceAllString(raw, " ")
	s = html.UnescapeString(s)
	return strings.TrimSpace(spaceRe.ReplaceAllString(s, " "))
}

func extractFirstImgSrc(raw string) string {
	for _, tag := range imgTagRe.FindAllString(raw, 8) {
		lowTag := strings.ToLower(tag)
		if strings.Contains(lowTag, `width="16"`) || strings.Contains(lowTag, `width="20"`) || strings.Contains(lowTag, `width="24"`) {
			continue
		}
		m := imgSrcRe.FindStringSubmatch(tag)
		if len(m) != 2 {
			continue
		}
		u := m[1]
		lowU := strings.ToLower(u)
		if !strings.HasPrefix(lowU, "http://") && !strings.HasPrefix(lowU, "https://") {
			continue
		}
		if strings.Contains(lowU, "/icons/") || strings.Contains(lowU, "favicon") || strings.Contains(lowU, "emoji") || strings.Contains(lowU, "shields.io") {
			continue
		}
		return u
	}
	return ""
}

func normalizeFeedTime(raw string) string {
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
		"2006-01-02",
	}
	for _, l := range layouts {
		if t, err := time.Parse(l, s); err == nil {
			return t.UTC().Format(time.RFC3339)
		}
	}
	return s
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func truncateRunes(s string, max int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= max {
		return string(r)
	}
	return string(r[:max]) + "…"
}
