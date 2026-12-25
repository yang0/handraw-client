// Package viral provides the local-first Viral Hits vault data model,
// cross-platform URL canonicalization, and the multi-platform Benchmark
// Account Radar (对标号跟踪雷达) runtime.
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
	SchemaItem = "handraw.viral.item.v1"
)

// Canonical platform identifiers.
const (
	PlatformXiaohongshu    = "xiaohongshu"
	PlatformWechatArticle  = "wechat_article"
	PlatformWechatGallery  = "wechat_gallery"
	PlatformXArticle       = "x_article"
	PlatformDouyin         = "douyin"
	PlatformWechatChannels = "wechat_channels"
	PlatformBilibili       = "bilibili"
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
	Views        int64   `json:"views,omitempty"`
	Likes        int64   `json:"likes,omitempty"`
	Collects     int64   `json:"collects,omitempty"`
	Comments     int64   `json:"comments,omitempty"`
	Shares       int64   `json:"shares,omitempty"`
	Followers    int64   `json:"followers,omitempty"`
	Heat         int64   `json:"heat,omitempty"`
	Rank         int     `json:"rank,omitempty"`
	GrowthPct    float64 `json:"growthPct,omitempty"`
	DurationSec  int     `json:"durationSec,omitempty"`
	ImageCount   int     `json:"imageCount,omitempty"`
	MetricSource string  `json:"metricSource,omitempty"` // clipper | screenshot_ocr | api | feed | pack | command | manual
}

// CommentInsights distills top comments into four actionable demand quadrants
// plus concrete differentiated remix angles (#861).
type CommentInsights struct {
	Questions    []string `json:"questions,omitempty"`    // 高频提问（观众没看懂什么）
	Complaints   []string `json:"complaints,omitempty"`   // 吐槽抱怨（真实情绪与痛点）
	ToolRequests []string `json:"toolRequests,omitempty"` // 求推荐/求模板/求链接（变现信号）
	MoreRequests []string `json:"moreRequests,omitempty"` // 催更/想要更多（续集切角）
	Angles       []string `json:"angles,omitempty"`       // 评论区未满足痛点衍生的新选题切角
}

// Analysis stores structured AI or curator breakdown of why an item went viral.
type Analysis struct {
	HookFormula       string           `json:"hookFormula,omitempty"`
	WhyItWorked       string           `json:"whyItWorked,omitempty"`
	Structure         []string         `json:"structure,omitempty"`
	VisualStyleNotes  string           `json:"visualStyleNotes,omitempty"`
	RecommendedStyles []string         `json:"recommendedStyles,omitempty"`
	TitleTemplates    []string         `json:"titleTemplates,omitempty"`
	RemixPages        []string         `json:"remixPages,omitempty"`
	CommentInsights   *CommentInsights `json:"commentInsights,omitempty"`
	CuratorNote       string           `json:"curatorNote,omitempty"`
	AnalyzedAt        string           `json:"analyzedAt,omitempty"`
	Model             string           `json:"model,omitempty"`
}

// TranscriptWord is one word/character-level timestamp entry returned by Volcengine ASR (#618).
type TranscriptWord struct {
	StartMs         int    `json:"startMs"`
	EndMs           int    `json:"endMs"`
	Text            string `json:"text"`
	BlankDurationMs int    `json:"blankDurationMs,omitempty"`
}

// TranscriptSegment is one timestamped sentence/utterance in a video transcript (#606).
type TranscriptSegment struct {
	StartMs int              `json:"startMs"`
	EndMs   int              `json:"endMs"`
	Text    string           `json:"text"`
	Speaker string           `json:"speaker,omitempty"`
	Words   []TranscriptWord `json:"words,omitempty"`
}

// Transcript stores extracted spoken script (native subtitle or cloud/BYOK ASR)
// plus optional AI-cleaned version for 1-click Canvas & Article handoff (#606).
type Transcript struct {
	Source      string              `json:"source,omitempty"` // native_subtitle | cloud_asr | byok_asr
	Model       string              `json:"model,omitempty"`
	DurationSec int                 `json:"durationSec,omitempty"`
	AudioSHA256 string              `json:"audioSha256,omitempty"`
	RawText     string              `json:"rawText,omitempty"`
	Segments    []TranscriptSegment `json:"segments,omitempty"`
	CleanScript string              `json:"cleanScript,omitempty"`
	Hook        string              `json:"hook,omitempty"`
	KeyPoints   []string            `json:"keyPoints,omitempty"`
	UpdatedAt   string              `json:"updatedAt,omitempty"`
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
	VideoURL      string         `json:"videoUrl,omitempty"`
	VideoPath     string         `json:"videoPath,omitempty"`
	ImagePaths    []string       `json:"imagePaths,omitempty"`
	TopComments   []RadarComment `json:"topComments,omitempty"`
	EvidencePath  string         `json:"evidencePath,omitempty"`
	PublishedAt   string         `json:"publishedAt,omitempty"`
	CapturedAt    string         `json:"capturedAt"`
	UpdatedAt     string         `json:"updatedAt"`
	Category         string         `json:"category,omitempty"`
	Folder           string         `json:"folder,omitempty"`
	Tags             []string       `json:"tags,omitempty"`
	Notes            string         `json:"notes,omitempty"`
	Favorite         bool           `json:"favorite,omitempty"`
	DigestStatus     string         `json:"digestStatus,omitempty"`     // "" | evergreen | reused | archived (#865)
	ReuseSummary     string         `json:"reuseSummary,omitempty"`     // 1-line AI-distilled reuse value (#865)
	StructureTag     string         `json:"structureTag,omitempty"`     // e.g. 钩子/对比/清单/教程/故事 (#865)
	UsedInRefs       []string       `json:"usedInRefs,omitempty"`       // linked article/topic/canvas refs (#865)
	LastResurfacedAt string         `json:"lastResurfacedAt,omitempty"` // last time shown in daily resurface (#865)
	IngestMode       string         `json:"ingestMode,omitempty"`       // clipper | remix | screenshot | extension | push | manual | bookmark_sync
	SourceExtID   string         `json:"sourceExtId,omitempty"`
	Metrics       Metrics        `json:"metrics"`
	Analysis      *Analysis      `json:"analysis,omitempty"`
	Transcript    *Transcript    `json:"transcript,omitempty"`
	Extra         map[string]any `json:"extra,omitempty"`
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
	case "bili", "bilibili", "b站", "哔哩哔哩":
		return PlatformBilibili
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
	case host == "channels.weixin.qq.com" || (host == "weixin.qq.com" && strings.HasPrefix(strings.ToLower(u.Path), "/sph/")):
		return PlatformWechatChannels
	case host == "bilibili.com" || strings.HasSuffix(host, ".bilibili.com") || host == "b23.tv":
		return PlatformBilibili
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
	case PlatformDouyin, PlatformWechatChannels, PlatformBilibili, PlatformYouTube:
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

// CanonicalizeURL strips known tracking query params and fragments for stable deduplication.
func CanonicalizeURL(raw string) string {
	return cleanURLParams(raw, false)
}

// SanitizeHTTPURL returns raw trimmed only if it is a valid http:// or https:// URL with a host;
// otherwise returns "" so non-URL placeholder text (e.g. cloud API notices) never pollutes SourceURL (#562).
func SanitizeHTTPURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return ""
	}
	return s
}

// PreserveAccessURL strips tracking params while preserving platform access tokens
// required to actually open the URL in a browser (e.g. Xiaohongshu xsec_token/xsec_source) (#519).
func PreserveAccessURL(platform, raw string) string {
	clean := SanitizeHTTPURL(raw)
	if clean == "" {
		return ""
	}
	keepXsec := NormalizePlatform(platform) == PlatformXiaohongshu
	return cleanURLParams(clean, keepXsec)
}

func cleanURLParams(raw string, keepXsec bool) string {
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
		if keepXsec && (low == "xsec_token" || low == "xsec_source") {
			continue
		}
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
	biliBVIDRe  = regexp.MustCompile(`/video/(BV[0-9A-Za-z]{8,14})`)
	ytShortIDRe = regexp.MustCompile(`/(?:shorts|embed|live)/([A-Za-z0-9_-]{8,16})`)
	wxSlugRe     = regexp.MustCompile(`/s/([A-Za-z0-9_-]{12,64})`)
	wxSphShortRe = regexp.MustCompile(`/sph/([A-Za-z0-9_-]{4,64})`)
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
			case p == PlatformBilibili || strings.Contains(host, "bilibili.com"):
				if m := biliBVIDRe.FindStringSubmatch(u.Path); len(m) == 2 {
					return "bili:" + m[1]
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
			case p == PlatformWechatChannels || host == "channels.weixin.qq.com" || (host == "weixin.qq.com" && strings.HasPrefix(strings.ToLower(u.Path), "/sph/")):
				if m := wxSphShortRe.FindStringSubmatch(u.Path); len(m) == 2 {
					return "sph:" + m[1]
				}
				if id := strings.TrimSpace(u.Query().Get("id")); id != "" {
					return "sph:" + id
				}
				lowPath := strings.ToLower(u.Path)
				if !strings.Contains(lowPath, "/pages/profile") {
					if eid := strings.TrimSpace(u.Query().Get("eid")); eid != "" {
						return "sph:" + eid
					}
					if oid := strings.TrimSpace(u.Query().Get("oid")); oid != "" {
						return "sph:" + oid
					}
				}
				if fb := strings.TrimSpace(fallbackID); fb != "" {
					return "sph:" + fb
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
