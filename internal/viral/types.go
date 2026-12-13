// Package viral provides the local-first Viral Hits vault data model,
// cross-platform URL canonicalization, and the extensible Viral Source
// Protocol v1 runtime (rss, http-json, pack, command, push).
package viral

import (
	"crypto/sha256"
	"encoding/hex"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

const (
	SchemaItem   = "handraw.viral.item.v1"
	SchemaFeed   = "handraw.viral.feed.v1"
	SchemaSource = "handraw.viral.source.v1"
)

// Canonical platform identifiers.
const (
	PlatformXiaohongshu    = "xiaohongshu"
	PlatformWechatArticle  = "wechat_article"
	PlatformWechatGallery  = "wechat_gallery"
	PlatformXArticle       = "x_article"
	PlatformDouyin         = "douyin"
	PlatformWechatChannels = "wechat_channels"
	PlatformYouTube        = "youtube"
	PlatformRSS            = "rss"
	PlatformWeb            = "web"
	PlatformOther          = "other"
)

// ContentType identifies the media/format category of a viral item.
const (
	ContentNote    = "note"
	ContentArticle = "article"
	ContentGallery = "gallery"
	ContentVideo   = "video"
	ContentTopic   = "topic"
	ContentAccount = "account"
)

// Metrics captures public social engagement snapshot numbers.
type Metrics struct {
	Views        int64  `json:"views,omitempty"`
	Likes        int64  `json:"likes,omitempty"`
	Collects     int64  `json:"collects,omitempty"`
	Comments     int64  `json:"comments,omitempty"`
	Shares       int64  `json:"shares,omitempty"`
	Heat         int64  `json:"heat,omitempty"`
	Rank         int    `json:"rank,omitempty"`
	DurationSec  int    `json:"durationSec,omitempty"`
	ImageCount   int    `json:"imageCount,omitempty"`
	MetricSource string `json:"metricSource,omitempty"` // clipper | screenshot_ocr | api | feed | pack | command | manual
}

// Analysis stores structured AI or curator breakdown of why an item went viral.
type Analysis struct {
	HookFormula       string   `json:"hookFormula,omitempty"`
	WhyItWorked       string   `json:"whyItWorked,omitempty"`
	Structure         []string `json:"structure,omitempty"`
	VisualStyleNotes  string   `json:"visualStyleNotes,omitempty"`
	RecommendedStyles []string `json:"recommendedStyles,omitempty"`
	TitleTemplates    []string `json:"titleTemplates,omitempty"`
	RemixPages        []string `json:"remixPages,omitempty"`
	CuratorNote       string   `json:"curatorNote,omitempty"`
	AnalyzedAt        string   `json:"analyzedAt,omitempty"`
	Model             string   `json:"model,omitempty"`
}

// Item is one persisted viral hit inside the user's local vault.
// Fields are designed to remain schema-compatible with future optional sharing.
type Item struct {
	ID            string         `json:"id"`
	Schema        string         `json:"schema,omitempty"`
	CanonicalKey  string         `json:"canonicalKey,omitempty"`
	Platform      string         `json:"platform"`
	ContentType   string         `json:"contentType"`
	Title         string         `json:"title"`
	Summary       string         `json:"summary,omitempty"`
	RawText       string         `json:"rawText,omitempty"`
	SourceURL     string         `json:"sourceUrl,omitempty"`
	AuthorName    string         `json:"authorName,omitempty"`
	AuthorHandle  string         `json:"authorHandle,omitempty"`
	CoverPath     string         `json:"coverPath,omitempty"`
	CoverURL      string         `json:"coverUrl,omitempty"`
	ImagePaths    []string       `json:"imagePaths,omitempty"`
	EvidencePath  string         `json:"evidencePath,omitempty"`
	PublishedAt   string         `json:"publishedAt,omitempty"`
	CapturedAt    string         `json:"capturedAt"`
	UpdatedAt     string         `json:"updatedAt"`
	Category      string         `json:"category,omitempty"`
	Folder        string         `json:"folder,omitempty"`
	Tags          []string       `json:"tags,omitempty"`
	Notes         string         `json:"notes,omitempty"`
	Favorite      bool           `json:"favorite,omitempty"`
	IngestMode    string         `json:"ingestMode,omitempty"` // clipper | remix | screenshot | extension | push | manual
	SourceExtID   string         `json:"sourceExtId,omitempty"`
	Metrics       Metrics        `json:"metrics"`
	Analysis      *Analysis      `json:"analysis,omitempty"`
	Extra         map[string]any `json:"extra,omitempty"`
}

// FeedItem is the normalized item returned by any Viral Source driver.
type FeedItem struct {
	ID           string         `json:"id,omitempty"`
	CanonicalKey string         `json:"canonicalKey,omitempty"`
	Platform     string         `json:"platform,omitempty"`
	ContentType  string         `json:"contentType,omitempty"`
	Title        string         `json:"title"`
	Summary      string         `json:"summary,omitempty"`
	SourceURL    string         `json:"sourceUrl,omitempty"`
	AuthorName   string         `json:"authorName,omitempty"`
	AuthorHandle string         `json:"authorHandle,omitempty"`
	CoverURL     string         `json:"coverUrl,omitempty"`
	ImageURLs    []string       `json:"imageUrls,omitempty"`
	PublishedAt  string         `json:"publishedAt,omitempty"`
	CapturedAt   string         `json:"capturedAt,omitempty"`
	Category     string         `json:"category,omitempty"`
	Tags         []string       `json:"tags,omitempty"`
	Metrics      Metrics        `json:"metrics"`
	Extra        map[string]any `json:"extra,omitempty"`
}

// FeedResult is the unified response of fetching or searching a viral source.
// Brief supports rich Markdown synthesis reports (e.g. 30-day deep research tools).
type FeedResult struct {
	Schema    string     `json:"schema,omitempty"`
	SourceID  string     `json:"sourceId,omitempty"`
	Brief     string     `json:"brief,omitempty"`
	Items     []FeedItem `json:"items"`
	Total     int        `json:"total"`
	FetchedAt string     `json:"fetchedAt,omitempty"`
	Cached    bool       `json:"cached,omitempty"`
	Warning   string     `json:"warning,omitempty"`
}

// NormalizePlatform maps aliases to a canonical platform key.
func NormalizePlatform(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch s {
	case "xhs", "xiaohongshu", "rednote", "小红书":
		return PlatformXiaohongshu
	case "wechat", "weixin", "wx", "mp", "wechat_article", "公众号", "公众号文章":
		return PlatformWechatArticle
	case "wechat_gallery", "wechat_image", "xiaolvshu", "公众号贴图", "小绿书":
		return PlatformWechatGallery
	case "x", "twitter", "x_article", "x_post", "tweet":
		return PlatformXArticle
	case "dy", "douyin", "tiktok_cn", "抖音":
		return PlatformDouyin
	case "channels", "finder", "sph", "wechat_channels", "视频号", "微信视频号":
		return PlatformWechatChannels
	case "yt", "youtube", "油管":
		return PlatformYouTube
	case "rss", "atom", "feed":
		return PlatformRSS
	case "web", "blog", "news":
		return PlatformWeb
	case "":
		return PlatformOther
	default:
		return s
	}
}

// InferPlatformFromURL detects a known platform from a source URL.
func InferPlatformFromURL(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return PlatformOther
	}
	host := strings.ToLower(u.Hostname())
	switch {
	case host == "xiaohongshu.com" || strings.HasSuffix(host, ".xiaohongshu.com") || host == "xhslink.com":
		return PlatformXiaohongshu
	case host == "mp.weixin.qq.com":
		return PlatformWechatArticle
	case host == "x.com" || strings.HasSuffix(host, ".x.com") || host == "twitter.com" || strings.HasSuffix(host, ".twitter.com"):
		return PlatformXArticle
	case host == "douyin.com" || strings.HasSuffix(host, ".douyin.com") || host == "iesdouyin.com":
		return PlatformDouyin
	case host == "channels.weixin.qq.com":
		return PlatformWechatChannels
	case host == "youtube.com" || strings.HasSuffix(host, ".youtube.com") || host == "youtu.be":
		return PlatformYouTube
	default:
		return PlatformWeb
	}
}

// InferContentType returns a sensible default ContentType for a platform.
func InferContentType(platform, current string) string {
	c := strings.ToLower(strings.TrimSpace(current))
	switch c {
	case ContentNote, ContentArticle, ContentGallery, ContentVideo, ContentTopic, ContentAccount:
		return c
	}
	switch NormalizePlatform(platform) {
	case PlatformXiaohongshu:
		return ContentNote
	case PlatformWechatGallery:
		return ContentGallery
	case PlatformWechatArticle, PlatformXArticle, PlatformRSS, PlatformWeb:
		return ContentArticle
	case PlatformDouyin, PlatformWechatChannels, PlatformYouTube:
		return ContentVideo
	default:
		return ContentNote
	}
}

var trackingQueryKeys = map[string]bool{
	"fbclid": true, "gclid": true, "yclid": true, "mc_cid": true, "mc_eid": true,
	"spm": true, "s": true, "t": true, "ref_src": true, "ref_url": true, "si": true,
	"share_source": true, "share_id": true, "share_from": true,
	"xsec_token": true, "xsec_source": true, "xhsshare": true,
	"appuid": true, "apptime": true, "from": true, "isappinstalled": true,
	"chksm": true, "scene": true, "poc_token": true,
}

// CanonicalizeURL strips known tracking query params and fragments.
func CanonicalizeURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return s
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	u.Fragment = ""
	q := u.Query()
	for k := range q {
		low := strings.ToLower(k)
		if trackingQueryKeys[low] || strings.HasPrefix(low, "utm_") {
			q.Del(k)
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}

var (
	xhsNoteIDRe = regexp.MustCompile(`/(?:explore|discovery/item|notes)/([A-Za-z0-9]{16,32})`)
	xStatusIDRe = regexp.MustCompile(`/(?:status|articles)/(\d{10,25})`)
	dyVideoIDRe = regexp.MustCompile(`/(?:video|note)/(\d{10,25})`)
	ytShortIDRe = regexp.MustCompile(`/(?:shorts|embed|live)/([A-Za-z0-9_-]{8,16})`)
	wxSlugRe    = regexp.MustCompile(`/s/([A-Za-z0-9_-]{12,64})`)
)

// CanonicalKeyFor computes a stable cross-session deduplication key for a viral item.
func CanonicalKeyFor(platform, rawURL, fallbackID string) string {
	p := NormalizePlatform(platform)
	cleanURL := CanonicalizeURL(rawURL)
	if cleanURL != "" {
		if u, err := url.Parse(cleanURL); err == nil {
			host := strings.ToLower(u.Hostname())
			switch {
			case p == PlatformXiaohongshu || strings.Contains(host, "xiaohongshu.com"):
				if m := xhsNoteIDRe.FindStringSubmatch(u.Path); len(m) == 2 {
					return "xhs:" + m[1]
				}
			case p == PlatformYouTube || strings.Contains(host, "youtube.com") || host == "youtu.be":
				if host == "youtu.be" {
					id := strings.Trim(strings.TrimSpace(u.Path), "/")
					if id != "" {
						return "yt:" + strings.SplitN(id, "/", 2)[0]
					}
				}
				if v := strings.TrimSpace(u.Query().Get("v")); v != "" {
					return "yt:" + v
				}
				if m := ytShortIDRe.FindStringSubmatch(u.Path); len(m) == 2 {
					return "yt:" + m[1]
				}
			case p == PlatformXArticle || host == "x.com" || host == "twitter.com":
				if m := xStatusIDRe.FindStringSubmatch(u.Path); len(m) == 2 {
					return "x:" + m[1]
				}
			case p == PlatformDouyin || strings.Contains(host, "douyin.com"):
				if m := dyVideoIDRe.FindStringSubmatch(u.Path); len(m) == 2 {
					return "dy:" + m[1]
				}
				if mid := strings.TrimSpace(u.Query().Get("modal_id")); mid != "" {
					return "dy:" + mid
				}
			case p == PlatformWechatArticle || p == PlatformWechatGallery || host == "mp.weixin.qq.com":
				if m := wxSlugRe.FindStringSubmatch(u.Path); len(m) == 2 {
					return "wx:" + m[1]
				}
				biz := u.Query().Get("__biz")
				mid := u.Query().Get("mid")
				idx := u.Query().Get("idx")
				if biz != "" && mid != "" {
					return "wx:" + biz + "_" + mid + "_" + idx
				}
			}
			sum := sha256.Sum256([]byte(cleanURL))
			return p + ":" + hex.EncodeToString(sum[:8])
		}
	}
	fb := strings.TrimSpace(fallbackID)
	if fb != "" {
		sum := sha256.Sum256([]byte(p + ":" + fb))
		return p + ":" + hex.EncodeToString(sum[:8])
	}
	return ""
}

var numTokenRe = regexp.MustCompile(`(?i)([0-9]+(?:\.[0-9]+)?)\s*(亿|万|千|w|k|m|b)?`)

// ParseHumanCount parses Chinese and English compact counters ("1.2万", "10万+", "3.4K", "1,234").
func ParseHumanCount(raw string) int64 {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0
	}
	s = strings.ReplaceAll(s, ",", "")
	s = strings.ReplaceAll(s, " ", "")
	s = strings.TrimSuffix(s, "+")
	if v, err := strconv.ParseInt(s, 10, 64); err == nil {
		if v < 0 {
			return 0
		}
		return v
	}
	m := numTokenRe.FindStringSubmatch(s)
	if len(m) < 2 {
		return 0
	}
	f, err := strconv.ParseFloat(m[1], 64)
	if err != nil || f < 0 || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	mult := 1.0
	if len(m) >= 3 {
		switch strings.ToLower(m[2]) {
		case "千", "k":
			mult = 1e3
		case "万", "w":
			mult = 1e4
		case "m":
			mult = 1e6
		case "亿":
			mult = 1e8
		case "b":
			mult = 1e9
		}
	}
	return int64(math.Round(f * mult))
}

// NormalizeTags cleans, trims, strips leading #, and deduplicates tags.
func NormalizeTags(raw []string) []string {
	out := make([]string, 0, len(raw))
	seen := map[string]bool{}
	for _, t := range raw {
		c := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(t), "#"))
		if c == "" {
			continue
		}
		key := strings.ToLower(c)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, c)
		if len(out) >= 16 {
			break
		}
	}
	return out
}
