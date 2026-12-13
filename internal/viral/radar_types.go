package viral

// Radar engine modes:
//   - "direct": fetched silently in pure Go (YouTube official RSS, Bilibili space API)
//   - "extension": fetched silently via the user's logged-in Chrome handraw-clipper worker (Douyin, Xiaohongshu)
const (
	RadarEngineDirect    = "direct"
	RadarEngineExtension = "extension"
)

// RadarAccountStatus represents the latest check state of a tracked benchmark creator.
const (
	RadarStatusIdle       = "idle"
	RadarStatusQueued     = "queued"
	RadarStatusSyncing    = "syncing"
	RadarStatusOK         = "ok"
	RadarStatusNeedsLogin = "needs_login"
	RadarStatusError      = "error"
)

// RadarPlatformEngine returns which fetch engine handles a radar platform.
func RadarPlatformEngine(platform string) string {
	switch NormalizePlatform(platform) {
	case PlatformYouTube, PlatformBilibili:
		return RadarEngineDirect
	case PlatformDouyin, PlatformXiaohongshu:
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
	ID                 string `json:"id"`
	Platform           string `json:"platform"`           // douyin | xiaohongshu | bilibili | youtube
	Engine             string `json:"engine"`             // direct | extension
	ProfileURL         string `json:"profileUrl"`         // normalized profile URL
	PlatformUserID     string `json:"platformUserId"`     // UC... | mid | sec_uid | xhs_uid
	Name               string `json:"name"`               // creator display name
	Handle             string `json:"handle,omitempty"`   // @handle or short id
	AvatarURL          string `json:"avatarUrl,omitempty"`
	Bio                string `json:"bio,omitempty"`
	Followers          int64  `json:"followers,omitempty"`
	Group              string `json:"group,omitempty"`           // custom vertical / niche group
	Enabled            bool   `json:"enabled"`                   // included in auto silent polling
	IntervalMinutes    int    `json:"intervalMinutes,omitempty"` // 0 = use global RadarSettings.IntervalMinutes
	Status             string `json:"status"`                    // idle | queued | syncing | ok | needs_login | error
	LastError          string `json:"lastError,omitempty"`
	LastCheckedAt      string `json:"lastCheckedAt,omitempty"`
	NextCheckAt        string `json:"nextCheckAt,omitempty"`
	PostCount          int    `json:"postCount,omitempty"`
	UnreadCount        int    `json:"unreadCount,omitempty"`
	BaselineEngagement int64  `json:"baselineEngagement,omitempty"` // median engagement across recent posts
	CreatedAt          string `json:"createdAt"`
	UpdatedAt          string `json:"updatedAt"`
}

// RadarPost is one newly discovered piece of content from a tracked benchmark creator.
type RadarPost struct {
	ID              string  `json:"id"`           // deterministic canonical id (e.g. dy:74..., xhs:67..., bili:BV..., yt:dQw...)
	CanonicalKey    string  `json:"canonicalKey"` // matches ViralItem.CanonicalKey for dedup when saving to vault
	AccountID       string  `json:"accountId"`
	Platform        string  `json:"platform"`
	AuthorName      string  `json:"authorName"`
	AuthorAvatar    string  `json:"authorAvatar,omitempty"`
	Group           string  `json:"group,omitempty"`
	ContentType     string  `json:"contentType"` // video | note | article
	Title           string  `json:"title"`
	Summary         string  `json:"summary,omitempty"`
	SourceURL       string  `json:"sourceUrl"`
	CoverURL        string  `json:"coverUrl,omitempty"`
	CoverWidth      int     `json:"coverWidth,omitempty"`
	CoverHeight     int     `json:"coverHeight,omitempty"`
	PublishedAt     string  `json:"publishedAt,omitempty"`
	FetchedAt       string  `json:"fetchedAt"`
	Metrics         Metrics `json:"metrics"`
	EngagementScore int64   `json:"engagementScore,omitempty"`
	OutlierRatio    float64 `json:"outlierRatio,omitempty"` // >= 2.0 highlights breakout hits vs creator's median
	IsRead          bool    `json:"isRead"`
	SavedViralID    string  `json:"savedViralId,omitempty"`
}

// RadarSettings controls silent polling cadence and automatic history/cache retention.
type RadarSettings struct {
	AutoEnabled        bool `json:"autoEnabled"`
	IntervalMinutes    int  `json:"intervalMinutes"`    // 0 = manual only; default 120 (2h)
	RetentionDays      int  `json:"retentionDays"`      // auto-prune radar posts older than N days; default 30
	MaxPostsPerAccount int  `json:"maxPostsPerAccount"` // cap retained posts per creator; default 60
	CoverCacheMaxMB    int  `json:"coverCacheMaxMB"`    // disk budget for cache/viral-covers; default 250
}

// DefaultRadarSettings returns balanced defaults for silent polling and history governance.
func DefaultRadarSettings() RadarSettings {
	return RadarSettings{
		AutoEnabled:        true,
		IntervalMinutes:    120,
		RetentionDays:      30,
		MaxPostsPerAccount: 60,
		CoverCacheMaxMB:    250,
	}
}

// Normalize clamps RadarSettings into safe bounds.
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
	return out
}

// RadarWorkerTask is leased to the Chrome extension silent worker (one account at a time).
type RadarWorkerTask struct {
	AccountID      string `json:"accountId"`
	Platform       string `json:"platform"`
	ProfileURL     string `json:"profileUrl"`
	PlatformUserID string `json:"platformUserId,omitempty"`
	Name           string `json:"name,omitempty"`
	MaxItems       int    `json:"maxItems"`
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
	ItemID      string  `json:"itemId,omitempty"`
	Title       string  `json:"title"`
	Summary     string  `json:"summary,omitempty"`
	SourceURL   string  `json:"sourceUrl"`
	CoverURL    string  `json:"coverUrl,omitempty"`
	CoverWidth  int     `json:"coverWidth,omitempty"`
	CoverHeight int     `json:"coverHeight,omitempty"`
	ContentType string  `json:"contentType,omitempty"`
	PublishedAt string  `json:"publishedAt,omitempty"`
	Metrics     Metrics `json:"metrics"`
}

// RadarWorkerReport is posted by the Chrome extension after checking one account.
type RadarWorkerReport struct {
	AccountID     string              `json:"accountId"`
	Status        string              `json:"status"` // ok | needs_login | error
	Error         string              `json:"error,omitempty"`
	WorkerVersion string              `json:"workerVersion,omitempty"`
	Profile       *RadarWorkerProfile `json:"profile,omitempty"`
	Posts         []RadarWorkerPost   `json:"posts,omitempty"`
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

// RadarStorageStats surfaces live retention metrics in the UI.
type RadarStorageStats struct {
	TotalPosts     int   `json:"totalPosts"`
	UnreadPosts    int   `json:"unreadPosts"`
	OutlierPosts   int   `json:"outlierPosts"`
	AccountCount   int   `json:"accountCount"`
	CacheFiles     int   `json:"cacheFiles"`
	CacheBytes     int64 `json:"cacheBytes"`
	WorkerOnline   bool  `json:"workerOnline"`
	WorkerLastSeen string `json:"workerLastSeen,omitempty"`
	WorkerVersion  string `json:"workerVersion,omitempty"`
}
