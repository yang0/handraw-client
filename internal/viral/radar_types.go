package viral

// Radar engine modes:
//   - "direct": fetched silently in pure Go (YouTube official RSS, Bilibili space API, WeChat album, RSS/Atom, WeChat Channels preview)
//   - "extension": fetched silently via the user's logged-in Chrome handraw-clipper worker (Douyin, Xiaohongshu, X, WeChat MP backend)
//   - "cloud": fetched strictly on-demand via Handraw cloud relay (WeChat Official Account / WeChat Channels paid data API, #540)
const (
	RadarEngineDirect    = "direct"
	RadarEngineExtension = "extension"
	RadarEngineCloud     = "cloud"
)

// Fetch modes for benchmark radar vs on-demand single-post deep fetch (#518).
const (
	FetchModeIncremental = "incremental"
	FetchModeFull        = "full"
)

// DeepFetch job lifecycle states (strictly isolated from radar scheduling).
const (
	DeepFetchStatusQueued   = "queued"
	DeepFetchStatusRunning  = "running"
	DeepFetchStatusDone     = "done"
	DeepFetchStatusError    = "error"
	DeepFetchStatusCanceled = "canceled"
)

// RadarAccountStatus represents the latest check state of a tracked benchmark creator.
const (
	RadarStatusIdle        = "idle"
	RadarStatusQueued      = "queued"
	RadarStatusSyncing     = "syncing"
	RadarStatusOK          = "ok"
	RadarStatusNeedsLogin  = "needs_login"
	RadarStatusRiskControl = "risk_control"
	RadarStatusTransient   = "transient"
	RadarStatusError       = "error"
)

// AllRadarPlatforms enumerates all benchmark radar platforms in UI display order.
var AllRadarPlatforms = []string{
	PlatformXiaohongshu,
	PlatformWechatArticle,
	PlatformDouyin,
	PlatformXArticle,
	PlatformWechatChannels,
	PlatformBilibili,
	PlatformYouTube,
	PlatformRSS,
}

// RadarPlatformRiskLevel returns the baseline anti-risk tier ("high" | "medium" | "low") for a platform.
func RadarPlatformRiskLevel(platform string) string {
	switch NormalizePlatform(platform) {
	case PlatformXiaohongshu, PlatformWechatArticle:
		return "high"
	case PlatformDouyin, PlatformXArticle, PlatformWechatChannels:
		return "medium"
	default:
		return "low"
	}
}

// RadarPlatformEngine returns the default fetch engine for a radar platform.
// Note: some platforms (e.g. wechat_article appmsgalbum vs MP backend) set Engine per account.
func RadarPlatformEngine(platform string) string {
	switch NormalizePlatform(platform) {
	case PlatformYouTube, PlatformBilibili, PlatformRSS, PlatformWechatChannels:
		return RadarEngineDirect
	case PlatformDouyin, PlatformXiaohongshu, PlatformXArticle, PlatformWechatArticle:
		return RadarEngineExtension
	default:
		return ""
	}
}

// IsSupportedRadarPlatform reports whether a platform is supported by Benchmark Account Radar.
func IsSupportedRadarPlatform(platform string) bool {
	return RadarPlatformEngine(platform) != ""
}

// RadarAccount is one tracked benchmark creator profile.
type RadarAccount struct {
	ID                 string            `json:"id"`
	Platform           string            `json:"platform"`              // douyin | xiaohongshu | bilibili | youtube
	Engine             string            `json:"engine"`                // direct | extension
	ProfileURL         string            `json:"profileUrl"`            // normalized profile URL
	PlatformUserID     string            `json:"platformUserId"`        // UC... | mid | sec_uid | xhs_uid
	CloudParams        map[string]string `json:"cloudParams,omitempty"` // cloud relay lookup params (account/wxId/bizInfo/keyword) (#540)
	Name               string            `json:"name"`                  // creator display name
	Handle             string            `json:"handle,omitempty"`      // @handle or short id
	AvatarURL          string            `json:"avatarUrl,omitempty"`
	Bio                string            `json:"bio,omitempty"`
	Followers          int64             `json:"followers,omitempty"`
	Group              string            `json:"group,omitempty"`           // custom vertical / niche group
	Enabled            bool              `json:"enabled"`                   // included in auto silent polling
	IntervalMinutes    int               `json:"intervalMinutes,omitempty"` // 0 = use global RadarSettings.IntervalMinutes
	Status             string            `json:"status"`                    // idle | queued | syncing | ok | needs_login | risk_control | transient | error
	Stage              string            `json:"stage,omitempty"`           // queued | connecting | ingesting | done | error (#529)
	StageLabel         string            `json:"stageLabel,omitempty"`      // human-readable live step label (#529)
	Progress           int               `json:"progress,omitempty"`        // 0..100 live progress (#529)
	LastAdded          int               `json:"lastAdded,omitempty"`       // posts added in latest completed sync (#529)
	LastError          string            `json:"lastError,omitempty"`
	LastCheckedAt      string            `json:"lastCheckedAt,omitempty"`
	NextCheckAt        string            `json:"nextCheckAt,omitempty"`
	PostCount          int               `json:"postCount,omitempty"`
	UnreadCount        int               `json:"unreadCount,omitempty"`
	BaselineEngagement int64             `json:"baselineEngagement,omitempty"` // median engagement across recent posts
	LearnTags          []string          `json:"learnTags,omitempty"`          // 学封面 | 学钩子 | 学选题 | 学变现 | 学分镜 (#864)
	Notes              string            `json:"notes,omitempty"`              // creator notes / benchmark takeaways (#864)
	IsSelf             bool              `json:"isSelf,omitempty"`             // user's own account for Topic Editor feedback (#864)
	CreatedAt          string            `json:"createdAt"`
	UpdatedAt          string            `json:"updatedAt"`
}

// AccountHealthStats aggregates per-account performance metrics for the Account Management workbench (#864).
type AccountHealthStats struct {
	OutlierCount  int      `json:"outlierCount"`
	OutlierRate   float64  `json:"outlierRate"`
	RisingCount   int      `json:"risingCount"`
	AvgEngagement int64    `json:"avgEngagement"`
	LatestPostAt  string   `json:"latestPostAt,omitempty"`
	RecentTitles  []string `json:"recentTitles,omitempty"`
}

// RadarComment stores a top/hot comment captured during single-post deep full-content fetch (#518).
type RadarComment struct {
	Author  string `json:"author,omitempty"`
	Content string `json:"content"`
	Likes   int64  `json:"likes,omitempty"`
	Time    string `json:"time,omitempty"`
}

// MetricSnapshot records one lightweight engagement observation for 24h growth velocity (#861).
type MetricSnapshot struct {
	At         string `json:"at"`
	Engagement int64  `json:"engagement"`
	Likes      int64  `json:"likes,omitempty"`
	Views      int64  `json:"views,omitempty"`
}

// RadarPost is one newly discovered piece of content from a tracked benchmark creator.
type RadarPost struct {
	ID               string           `json:"id"`           // deterministic canonical id (e.g. dy:74..., xhs:67..., bili:BV..., yt:dQw...)
	CanonicalKey     string           `json:"canonicalKey"` // matches ViralItem.CanonicalKey for dedup when saving to vault
	AccountID        string           `json:"accountId"`
	Platform         string           `json:"platform"`
	AuthorName       string           `json:"authorName"`
	AuthorHandle     string           `json:"authorHandle,omitempty"`
	AuthorAvatar     string           `json:"authorAvatar,omitempty"`
	Group            string           `json:"group,omitempty"`
	ContentType      string           `json:"contentType"` // video | note | article | gallery
	Title            string           `json:"title"`
	Summary          string           `json:"summary,omitempty"`
	FullText         string           `json:"fullText,omitempty"` // complete untruncated post/article body for local reading
	SourceURL        string           `json:"sourceUrl"`
	CoverURL         string           `json:"coverUrl,omitempty"`
	VideoURL         string           `json:"videoUrl,omitempty"`  // direct playable MP4/stream URL captured by deep fetch (#521)
	MediaURLs        []string         `json:"mediaUrls,omitempty"` // all attached images (e.g. XHS/X/WeChat full gallery)
	Tags             []string         `json:"tags,omitempty"`      // hashtags / topics captured by deep fetch
	TopComments      []RadarComment   `json:"topComments,omitempty"`
	CoverWidth       int              `json:"coverWidth,omitempty"`
	CoverHeight      int              `json:"coverHeight,omitempty"`
	PublishedAt      string           `json:"publishedAt,omitempty"`
	FetchedAt        string           `json:"fetchedAt"`
	FullFetchedAt    string           `json:"fullFetchedAt,omitempty"` // set when single-post deep fetch completed
	Metrics          Metrics          `json:"metrics"`
	MetricSnapshots  []MetricSnapshot `json:"metricSnapshots,omitempty"`
	EngagementScore  int64            `json:"engagementScore,omitempty"`
	Growth24h        int64            `json:"growth24h,omitempty"`
	Rank             int              `json:"rank,omitempty"`
	GrowthPct        float64          `json:"growthPct,omitempty"`
	IsRising         bool             `json:"isRising,omitempty"`
	IsIgnored        bool             `json:"isIgnored,omitempty"`
	OutlierRatio     float64          `json:"outlierRatio,omitempty"` // >= 2.0 highlights breakout hits vs creator's median
	IsRead           bool             `json:"isRead"`
	SavedViralID     string           `json:"savedViralId,omitempty"`
	AccountLearnTags []string         `json:"accountLearnTags,omitempty"`
}

// RadarPlatformPolicy defines per-platform polling cadence and anti-risk guardrails.
type RadarPlatformPolicy struct {
	Enabled         bool `json:"enabled"`         // enable/pause auto-polling for this platform
	IntervalMinutes int  `json:"intervalMinutes"` // per-account interval in minutes; 0 = manual only
	MaxPerHour      int  `json:"maxPerHour"`      // max profile checks per rolling hour
	MaxPerDay       int  `json:"maxPerDay"`       // max profile checks per rolling 24h
	MinCooldownSec  int  `json:"minCooldownSec"`  // min randomized spacing between checks (seconds)
	MaxCooldownSec  int  `json:"maxCooldownSec"`  // max randomized spacing between checks (seconds)
	QuietHours      bool `json:"quietHours"`      // pause auto-polling 01:00–07:30 local time
	CircuitBreakMin int  `json:"circuitBreakMin"` // auto-pause minutes on captcha/login/rate-limit
}

// DefaultPlatformPolicies returns tuned, safe anti-risk defaults for every radar platform.
func DefaultPlatformPolicies() map[string]RadarPlatformPolicy {
	return map[string]RadarPlatformPolicy{
		PlatformXiaohongshu: {
			Enabled:         true,
			IntervalMinutes: 360,
			MaxPerHour:      4,
			MaxPerDay:       24,
			MinCooldownSec:  90,
			MaxCooldownSec:  180,
			QuietHours:      true,
			CircuitBreakMin: 240,
		},
		PlatformWechatArticle: {
			Enabled:         true,
			IntervalMinutes: 240,
			MaxPerHour:      6,
			MaxPerDay:       36,
			MinCooldownSec:  65,
			MaxCooldownSec:  120,
			QuietHours:      true,
			CircuitBreakMin: 240,
		},
		PlatformDouyin: {
			Enabled:         true,
			IntervalMinutes: 180,
			MaxPerHour:      8,
			MaxPerDay:       48,
			MinCooldownSec:  30,
			MaxCooldownSec:  65,
			QuietHours:      true,
			CircuitBreakMin: 180,
		},
		PlatformXArticle: {
			Enabled:         true,
			IntervalMinutes: 180,
			MaxPerHour:      8,
			MaxPerDay:       48,
			MinCooldownSec:  35,
			MaxCooldownSec:  75,
			QuietHours:      true,
			CircuitBreakMin: 180,
		},
		PlatformWechatChannels: {
			Enabled:         true,
			IntervalMinutes: 180,
			MaxPerHour:      12,
			MaxPerDay:       80,
			MinCooldownSec:  15,
			MaxCooldownSec:  35,
			QuietHours:      false,
			CircuitBreakMin: 120,
		},
		PlatformBilibili: {
			Enabled:         true,
			IntervalMinutes: 120,
			MaxPerHour:      20,
			MaxPerDay:       120,
			MinCooldownSec:  10,
			MaxCooldownSec:  25,
			QuietHours:      false,
			CircuitBreakMin: 60,
		},
		PlatformYouTube: {
			Enabled:         true,
			IntervalMinutes: 120,
			MaxPerHour:      30,
			MaxPerDay:       240,
			MinCooldownSec:  5,
			MaxCooldownSec:  15,
			QuietHours:      false,
			CircuitBreakMin: 60,
		},
		PlatformRSS: {
			Enabled:         true,
			IntervalMinutes: 120,
			MaxPerHour:      30,
			MaxPerDay:       240,
			MinCooldownSec:  5,
			MaxCooldownSec:  15,
			QuietHours:      false,
			CircuitBreakMin: 60,
		},
	}
}

// NormalizePlatformPolicy clamps a single platform's policy into safe bounds.
func NormalizePlatformPolicy(platform string, p RadarPlatformPolicy) RadarPlatformPolicy {
	defMap := DefaultPlatformPolicies()
	plat := NormalizePlatform(platform)
	def, ok := defMap[plat]
	if !ok {
		def = defMap[PlatformBilibili]
	}
	out := p

	// Interval bounds: 0 (manual) or clamped [minIv, 2880]
	minIv := 30
	if plat == PlatformXiaohongshu {
		minIv = 120
	} else if plat == PlatformWechatArticle {
		minIv = 60
	}
	if out.IntervalMinutes < 0 {
		out.IntervalMinutes = 0
	}
	if out.IntervalMinutes > 0 && out.IntervalMinutes < minIv {
		out.IntervalMinutes = minIv
	}
	if out.IntervalMinutes > 2880 {
		out.IntervalMinutes = 2880
	}

	maxHourCap := 60
	maxDayCap := 500
	minCoolFloor := 5
	switch plat {
	case PlatformXiaohongshu:
		maxHourCap = 8
		maxDayCap = 60
		minCoolFloor = 45
	case PlatformWechatArticle:
		maxHourCap = 12
		maxDayCap = 80
		minCoolFloor = 30
	case PlatformDouyin, PlatformXArticle:
		maxHourCap = 20
		maxDayCap = 120
		minCoolFloor = 15
	}

	if out.MaxPerHour <= 0 {
		out.MaxPerHour = def.MaxPerHour
	}
	if out.MaxPerHour > maxHourCap {
		out.MaxPerHour = maxHourCap
	}
	if out.MaxPerDay <= 0 {
		out.MaxPerDay = def.MaxPerDay
	}
	if out.MaxPerDay < out.MaxPerHour {
		out.MaxPerDay = out.MaxPerHour
	}
	if out.MaxPerDay > maxDayCap {
		out.MaxPerDay = maxDayCap
	}

	if out.MinCooldownSec <= 0 {
		out.MinCooldownSec = def.MinCooldownSec
	}
	if out.MinCooldownSec < minCoolFloor {
		out.MinCooldownSec = minCoolFloor
	}
	if out.MinCooldownSec > 600 {
		out.MinCooldownSec = 600
	}
	if out.MaxCooldownSec < out.MinCooldownSec {
		out.MaxCooldownSec = out.MinCooldownSec
	}
	if out.MaxCooldownSec > 900 {
		out.MaxCooldownSec = 900
	}

	if out.CircuitBreakMin <= 0 {
		out.CircuitBreakMin = def.CircuitBreakMin
	}
	if out.CircuitBreakMin < 15 {
		out.CircuitBreakMin = 15
	}
	if out.CircuitBreakMin > 1440 {
		out.CircuitBreakMin = 1440
	}
	return out
}

// RadarSettings controls silent polling cadence, per-platform anti-risk guardrails, and history retention.
type RadarSettings struct {
	AutoEnabled           bool                           `json:"autoEnabled"`
	IntervalMinutes       int                            `json:"intervalMinutes"`    // legacy fallback general cadence; default 120 (2h)
	XhsIntervalMinutes    int                            `json:"xhsIntervalMinutes"` // legacy mirror of platforms.xiaohongshu.intervalMinutes
	XhsMaxPerHour         int                            `json:"xhsMaxPerHour"`      // legacy mirror of platforms.xiaohongshu.maxPerHour
	XhsMaxPerDay          int                            `json:"xhsMaxPerDay"`       // legacy mirror of platforms.xiaohongshu.maxPerDay
	QuietHoursEnabled     bool                           `json:"quietHoursEnabled"`  // legacy global quiet hours toggle
	Platforms             map[string]RadarPlatformPolicy `json:"platforms,omitempty"`
	RetentionDays         int                            `json:"retentionDays"`      // auto-prune radar posts older than N days; default 30
	MaxPostsPerAccount    int                            `json:"maxPostsPerAccount"` // cap retained posts per creator; default 60
	CoverCacheMaxMB       int                            `json:"coverCacheMaxMB"`    // disk budget for cache/viral-covers; default 250
	DailyCloudBudgetCents int                            `json:"dailyCloudBudgetCents"`
}

// DefaultRadarSettings returns balanced defaults for silent polling, per-platform safety, and history governance.
func DefaultRadarSettings() RadarSettings {
	return RadarSettings{
		AutoEnabled:           true,
		IntervalMinutes:       120,
		XhsIntervalMinutes:    360,
		XhsMaxPerHour:         4,
		XhsMaxPerDay:          24,
		QuietHoursEnabled:     true,
		Platforms:             DefaultPlatformPolicies(),
		RetentionDays:         30,
		MaxPostsPerAccount:    60,
		CoverCacheMaxMB:       250,
		DailyCloudBudgetCents: 500,
	}
}

// PolicyFor returns the normalized policy for a given radar platform.
func (s RadarSettings) PolicyFor(platform string) RadarPlatformPolicy {
	plat := NormalizePlatform(platform)
	if s.Platforms != nil {
		if p, ok := s.Platforms[plat]; ok {
			return NormalizePlatformPolicy(plat, p)
		}
	}
	defMap := DefaultPlatformPolicies()
	if def, ok := defMap[plat]; ok {
		return def
	}
	return defMap[PlatformBilibili]
}

// Normalize clamps RadarSettings and every per-platform policy into safe bounds.
func (s RadarSettings) Normalize() RadarSettings {
	out := s
	if out.IntervalMinutes < 0 {
		out.IntervalMinutes = 0
	}
	if out.IntervalMinutes > 0 && out.IntervalMinutes < 30 {
		out.IntervalMinutes = 30
	}
	if out.IntervalMinutes > 1440 {
		out.IntervalMinutes = 1440
	}
	if out.XhsIntervalMinutes < 0 {
		out.XhsIntervalMinutes = 0
	}
	if out.XhsIntervalMinutes > 0 && out.XhsIntervalMinutes < 120 {
		out.XhsIntervalMinutes = 120
	}
	if out.XhsIntervalMinutes > 2880 {
		out.XhsIntervalMinutes = 2880
	}
	if out.XhsMaxPerHour <= 0 {
		out.XhsMaxPerHour = 4
	}
	if out.XhsMaxPerHour > 8 {
		out.XhsMaxPerHour = 8
	}
	if out.XhsMaxPerDay <= 0 {
		out.XhsMaxPerDay = 24
	}
	if out.XhsMaxPerDay < 4 {
		out.XhsMaxPerDay = 4
	}
	if out.XhsMaxPerDay > 60 {
		out.XhsMaxPerDay = 60
	}

	defs := DefaultPlatformPolicies()
	normPlats := make(map[string]RadarPlatformPolicy, len(defs))
	hadExplicitXhs := false
	for _, plat := range AllRadarPlatforms {
		if out.Platforms != nil {
			if p, ok := out.Platforms[plat]; ok {
				if plat == PlatformXiaohongshu {
					hadExplicitXhs = true
				}
				normPlats[plat] = NormalizePlatformPolicy(plat, p)
				continue
			}
		}
		def := defs[plat]
		// Backfill legacy settings seamlessly when upgrading from pre-per-platform configs.
		if plat == PlatformXiaohongshu {
			def.IntervalMinutes = out.XhsIntervalMinutes
			def.MaxPerHour = out.XhsMaxPerHour
			def.MaxPerDay = out.XhsMaxPerDay
			def.QuietHours = out.QuietHoursEnabled
		} else if plat == PlatformDouyin || plat == PlatformXArticle || plat == PlatformWechatArticle {
			def.QuietHours = out.QuietHoursEnabled
		}
		normPlats[plat] = NormalizePlatformPolicy(plat, def)
	}
	// Keep legacy XHS fields mirrored with platforms.xiaohongshu for backward compatibility.
	if hadExplicitXhs {
		xp := normPlats[PlatformXiaohongshu]
		out.XhsIntervalMinutes = xp.IntervalMinutes
		out.XhsMaxPerHour = xp.MaxPerHour
		out.XhsMaxPerDay = xp.MaxPerDay
	}
	out.Platforms = normPlats

	if out.RetentionDays < 7 {
		out.RetentionDays = 7
	}
	if out.RetentionDays > 365 {
		out.RetentionDays = 365
	}
	if out.MaxPostsPerAccount < 15 {
		out.MaxPostsPerAccount = 15
	}
	if out.MaxPostsPerAccount > 300 {
		out.MaxPostsPerAccount = 300
	}
	if out.CoverCacheMaxMB < 50 {
		out.CoverCacheMaxMB = 50
	}
	if out.CoverCacheMaxMB > 2048 {
		out.CoverCacheMaxMB = 2048
	}
	if out.DailyCloudBudgetCents < 0 {
		out.DailyCloudBudgetCents = 0
	}
	if out.DailyCloudBudgetCents > 100000 {
		out.DailyCloudBudgetCents = 100000
	}
	return out
}

// RadarXhsGuardStatus surfaces live Xiaohongshu anti-risk pacing, quotas, and circuit-breaker state (legacy mirror).
type RadarXhsGuardStatus struct {
	HourUsed      int    `json:"hourUsed"`
	HourLimit     int    `json:"hourLimit"`
	DayUsed       int    `json:"dayUsed"`
	DayLimit      int    `json:"dayLimit"`
	NextAllowedAt string `json:"nextAllowedAt,omitempty"`
	PausedUntil   string `json:"pausedUntil,omitempty"`
	PauseReason   string `json:"pauseReason,omitempty"`
	PauseKind     string `json:"pauseKind,omitempty"`
	InQuietHours  bool   `json:"inQuietHours"`
}

// RadarPlatformGuardStatus surfaces live per-platform pacing, quotas, and circuit-breaker state.
type RadarPlatformGuardStatus struct {
	Platform      string `json:"platform"`
	Enabled       bool   `json:"enabled"`
	RiskLevel     string `json:"riskLevel"`
	HourUsed      int    `json:"hourUsed"`
	HourLimit     int    `json:"hourLimit"`
	DayUsed       int    `json:"dayUsed"`
	DayLimit      int    `json:"dayLimit"`
	NextAllowedAt string `json:"nextAllowedAt,omitempty"`
	PausedUntil   string `json:"pausedUntil,omitempty"`
	PauseReason   string `json:"pauseReason,omitempty"`
	PauseKind     string `json:"pauseKind,omitempty"`
	InQuietHours  bool   `json:"inQuietHours"`
}

// RadarWorkerTask is leased to the Chrome extension silent worker (one account at a time).
// Always runs in fast incremental mode with KnownItemIDs / KnownURLs for early stop (#518).
type RadarWorkerTask struct {
	AccountID      string   `json:"accountId"`
	Platform       string   `json:"platform"`
	ProfileURL     string   `json:"profileUrl"`
	PlatformUserID string   `json:"platformUserId,omitempty"`
	Name           string   `json:"name,omitempty"`
	MaxItems       int      `json:"maxItems"`
	Mode           string   `json:"mode,omitempty"`         // "incremental" (default)
	KnownItemIDs   []string `json:"knownItemIds,omitempty"` // recent already-ingested item IDs for early stop
	KnownURLs      []string `json:"knownUrls,omitempty"`    // recent already-ingested canonical URLs
}

// RadarWorkerProfile carries creator metadata observed by the extension worker.
type RadarWorkerProfile struct {
	Name           string `json:"name,omitempty"`
	Handle         string `json:"handle,omitempty"`
	AvatarURL      string `json:"avatarUrl,omitempty"`
	Bio            string `json:"bio,omitempty"`
	Followers      int64  `json:"followers,omitempty"`
	PlatformUserID string `json:"platformUserId,omitempty"`
	ProfileURL     string `json:"profileUrl,omitempty"`
}

// RadarWorkerPost is one item reported back by the Chrome extension worker.
type RadarWorkerPost struct {
	ItemID      string   `json:"itemId,omitempty"`
	Title       string   `json:"title"`
	Summary     string   `json:"summary,omitempty"`
	FullText    string   `json:"fullText,omitempty"`
	SourceURL   string   `json:"sourceUrl"`
	CoverURL    string   `json:"coverUrl,omitempty"`
	VideoURL    string   `json:"videoUrl,omitempty"`
	MediaURLs   []string `json:"mediaUrls,omitempty"`
	CoverWidth  int      `json:"coverWidth,omitempty"`
	CoverHeight int      `json:"coverHeight,omitempty"`
	ContentType string   `json:"contentType,omitempty"`
	PublishedAt string   `json:"publishedAt,omitempty"`
	Metrics     Metrics  `json:"metrics"`
}

// RadarWorkerReport is posted by the Chrome extension after checking one account.
type RadarWorkerReport struct {
	AccountID       string              `json:"accountId"`
	Status          string              `json:"status"` // ok | needs_login | risk_control | transient | error
	Error           string              `json:"error,omitempty"`
	WorkerVersion   string              `json:"workerVersion,omitempty"`
	Mode            string              `json:"mode,omitempty"` // "incremental" | "full"
	Unchanged       bool                `json:"unchanged,omitempty"`
	SkippedExisting int                 `json:"skippedExisting,omitempty"`
	Profile         *RadarWorkerProfile `json:"profile,omitempty"`
	Posts           []RadarWorkerPost   `json:"posts,omitempty"`
}

// RadarAuthHeartbeat is posted passively by the Chrome extension when it observes
// the user's real browser session on a platform tab without triggering extra requests (#950).
type RadarAuthHeartbeat struct {
	Platform      string `json:"platform"`
	Authenticated bool   `json:"authenticated"`
	Guest         bool   `json:"guest"`
	Captcha       bool   `json:"captcha"`
	Source        string `json:"source,omitempty"`
	WorkerVersion string `json:"workerVersion,omitempty"`
}

// DeepFetchJob tracks one on-demand single-post full-content fetch job on its own isolated lane (#518).
type DeepFetchJob struct {
	ID         string `json:"id"`
	PostID     string `json:"postId"`
	AccountID  string `json:"accountId"`
	Platform   string `json:"platform"`
	Engine     string `json:"engine"` // direct | extension
	Title      string `json:"title"`
	SourceURL  string `json:"sourceUrl"`
	Status     string `json:"status"`             // queued | running | done | error | canceled
	Progress   int    `json:"progress,omitempty"` // 0-100 live stage progress (#519)
	Stage      string `json:"stage,omitempty"`    // queued | opening | fetching | rendering | extracting | comments | saving | done
	Message    string `json:"message,omitempty"`
	Error      string `json:"error,omitempty"`
	StartedAt  string `json:"startedAt,omitempty"`
	FinishedAt string `json:"finishedAt,omitempty"`
	CreatedAt  string `json:"createdAt"`
	UpdatedAt  string `json:"updatedAt"`
}

// DeepFetchWorkerProgress reports intermediate stage progress while a single-post deep fetch runs (#519).
type DeepFetchWorkerProgress struct {
	JobID         string `json:"jobId"`
	PostID        string `json:"postId,omitempty"`
	Progress      int    `json:"progress"`
	Stage         string `json:"stage,omitempty"`
	Message       string `json:"message,omitempty"`
	WorkerVersion string `json:"workerVersion,omitempty"`
}

// DeepFetchWorkerTask is leased strictly on the isolated single-post deep-fetch lane (never blocks radar).
type DeepFetchWorkerTask struct {
	JobID             string `json:"jobId"`
	PostID            string `json:"postId"`
	Platform          string `json:"platform"`
	SourceURL         string `json:"sourceUrl"`
	AccountProfileURL string `json:"accountProfileUrl,omitempty"`
	Title             string `json:"title,omitempty"`
}

// DeepFetchWorkerReport delivers complete content of one post back from Chrome or Go direct deep-fetch.
type DeepFetchWorkerReport struct {
	JobID         string         `json:"jobId"`
	PostID        string         `json:"postId"`
	Status        string         `json:"status"` // ok | needs_login | error | canceled
	Error         string         `json:"error,omitempty"`
	Message       string         `json:"message,omitempty"`
	WorkerVersion string         `json:"workerVersion,omitempty"`
	SourceURL     string         `json:"sourceUrl,omitempty"`
	Title         string         `json:"title,omitempty"`
	AuthorName    string         `json:"authorName,omitempty"`
	AuthorAvatar  string         `json:"authorAvatar,omitempty"`
	Summary       string         `json:"summary,omitempty"`
	FullText      string         `json:"fullText,omitempty"`
	CoverURL      string         `json:"coverUrl,omitempty"`
	VideoURL      string         `json:"videoUrl,omitempty"`
	ContentType   string         `json:"contentType,omitempty"`
	MediaURLs     []string       `json:"mediaUrls,omitempty"`
	Tags          []string       `json:"tags,omitempty"`
	PublishedAt   string         `json:"publishedAt,omitempty"`
	Metrics       *Metrics       `json:"metrics,omitempty"`
	TopComments   []RadarComment `json:"topComments,omitempty"`
}

// RadarPruneReport summarizes a history & cache cleanup pass.
type RadarPruneReport struct {
	RemovedExpiredPosts  int   `json:"removedExpiredPosts"`
	RemovedOverflowPosts int   `json:"removedOverflowPosts"`
	RemovedCacheFiles    int   `json:"removedCacheFiles"`
	FreedCacheBytes      int64 `json:"freedCacheBytes"`
	RemainingPosts       int   `json:"remainingPosts"`
	RemainingCacheBytes  int64 `json:"remainingCacheBytes"`
}

// RadarStorageStats surfaces live retention metrics and per-platform anti-risk guard status in the UI.
type RadarStorageStats struct {
	TotalPosts     int                                  `json:"totalPosts"`
	UnreadPosts    int                                  `json:"unreadPosts"`
	OutlierPosts   int                                  `json:"outlierPosts"`
	AccountCount   int                                  `json:"accountCount"`
	CacheFiles     int                                  `json:"cacheFiles"`
	CacheBytes     int64                                `json:"cacheBytes"`
	WorkerOnline   bool                                 `json:"workerOnline"`
	WorkerLastSeen string                               `json:"workerLastSeen,omitempty"`
	WorkerVersion  string                               `json:"workerVersion,omitempty"`
	XhsGuard       *RadarXhsGuardStatus                 `json:"xhsGuard,omitempty"`
	PlatformGuards map[string]*RadarPlatformGuardStatus `json:"platformGuards,omitempty"`
}
