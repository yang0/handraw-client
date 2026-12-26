package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const viralArchivePostsBackfillKVKey = "viral_archive_posts_backfill_v1"

const viralArchivePostsSchema = `
CREATE TABLE IF NOT EXISTS viral_archive_posts (
  post_key TEXT PRIMARY KEY,
  platform TEXT NOT NULL DEFAULT '',
  content_type TEXT NOT NULL DEFAULT '',
  title TEXT NOT NULL DEFAULT '',
  summary TEXT NOT NULL DEFAULT '',
  author_name TEXT NOT NULL DEFAULT '',
  author_id TEXT NOT NULL DEFAULT '',
  source_url TEXT NOT NULL DEFAULT '',
  cover_url TEXT NOT NULL DEFAULT '',
  likes INTEGER NOT NULL DEFAULT 0,
  views INTEGER NOT NULL DEFAULT 0,
  collects INTEGER NOT NULL DEFAULT 0,
  comments INTEGER NOT NULL DEFAULT 0,
  shares INTEGER NOT NULL DEFAULT 0,
  followers INTEGER NOT NULL DEFAULT 0,
  low_fan_ratio REAL NOT NULL DEFAULT 0,
  published_at TEXT NOT NULL DEFAULT '',
  first_seen_at TEXT NOT NULL DEFAULT '',
  last_seen_at TEXT NOT NULL DEFAULT '',
  hit_count INTEGER NOT NULL DEFAULT 1,
  consecutive_days INTEGER NOT NULL DEFAULT 1,
  archive_count INTEGER NOT NULL DEFAULT 1,
  best_rank INTEGER NOT NULL DEFAULT 0,
  from_pinned INTEGER NOT NULL DEFAULT 0,
  source_category TEXT NOT NULL DEFAULT '',
  latest_cache_key TEXT NOT NULL DEFAULT '',
  latest_action TEXT NOT NULL DEFAULT '',
  latest_label TEXT NOT NULL DEFAULT '',
  item_json TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX IF NOT EXISTS idx_vap_plat_seen ON viral_archive_posts(platform, last_seen_at DESC);
CREATE INDEX IF NOT EXISTS idx_vap_likes ON viral_archive_posts(likes DESC);
CREATE INDEX IF NOT EXISTS idx_vap_views ON viral_archive_posts(views DESC);
CREATE INDEX IF NOT EXISTS idx_vap_ratio ON viral_archive_posts(low_fan_ratio DESC);
CREATE INDEX IF NOT EXISTS idx_vap_hits ON viral_archive_posts(hit_count DESC);
CREATE INDEX IF NOT EXISTS idx_vap_seen ON viral_archive_posts(last_seen_at DESC);
CREATE INDEX IF NOT EXISTS idx_vap_pinned_seen ON viral_archive_posts(from_pinned, last_seen_at DESC);

CREATE TABLE IF NOT EXISTS viral_archive_version_posts (
  version_id TEXT NOT NULL,
  cache_key TEXT NOT NULL,
  post_key TEXT NOT NULL,
  rank_pos INTEGER NOT NULL DEFAULT 0,
  fetched_at TEXT NOT NULL DEFAULT '',
  rank_date TEXT NOT NULL DEFAULT '',
  action TEXT NOT NULL DEFAULT '',
  category TEXT NOT NULL DEFAULT '',
  label TEXT NOT NULL DEFAULT '',
  PRIMARY KEY(version_id, post_key)
);
CREATE INDEX IF NOT EXISTS idx_vavp_post_fetched ON viral_archive_version_posts(post_key, fetched_at DESC);
CREATE INDEX IF NOT EXISTS idx_vavp_cache_key ON viral_archive_version_posts(cache_key);

CREATE VIRTUAL TABLE IF NOT EXISTS viral_archive_posts_fts USING fts5(
  post_key UNINDEXED,
  title,
  summary,
  author_name,
  source_label,
  tokenize='trigram'
);
`

// ViralArchiveSummary is returned by GET /api/viral/cloud/archive/summary (#930).
type ViralArchiveSummary struct {
	TotalArchives     int   `json:"totalArchives"`
	TotalVersions     int   `json:"totalVersions"`
	TotalItems        int   `json:"totalItems"`
	UniquePosts       int   `json:"uniquePosts"`
	PinnedCount       int   `json:"pinnedCount"`
	StorageBytes      int64 `json:"storageBytes"`
	RetentionDays     int   `json:"retentionDays"`
	ExpiringSoonCount int   `json:"expiringSoonCount"`
	BackfillReady     bool  `json:"backfillReady"`
}

// ViralArchivePost represents one deduplicated post in the normalized 180-day post pool (#930).
type ViralArchivePost struct {
	PostKey         string          `json:"postKey"`
	Platform        string          `json:"platform"`
	ContentType     string          `json:"contentType"`
	Title           string          `json:"title"`
	Summary         string          `json:"summary"`
	Author          string          `json:"author"`
	AuthorID        string          `json:"authorId"`
	SourceURL       string          `json:"sourceUrl"`
	CoverURL        string          `json:"coverUrl"`
	Likes           int64           `json:"likes"`
	Views           int64           `json:"views"`
	Collects        int64           `json:"collects"`
	Comments        int64           `json:"comments"`
	Shares          int64           `json:"shares"`
	Followers       int64           `json:"followers"`
	LowFanRatio     float64         `json:"lowFanRatio"`
	PublishedAt     string          `json:"publishedAt"`
	FirstSeenAt     string          `json:"firstSeenAt"`
	LastSeenAt      string          `json:"lastSeenAt"`
	HitCount        int             `json:"hitCount"`
	ConsecutiveDays int             `json:"consecutiveDays"`
	ArchiveCount    int             `json:"archiveCount"`
	BestRank        int             `json:"bestRank"`
	FromPinned      bool            `json:"fromPinned"`
	SourceCategory  string          `json:"sourceCategory"`
	LatestCacheKey  string          `json:"latestCacheKey"`
	LatestAction    string          `json:"latestAction"`
	LatestLabel     string          `json:"latestLabel"`
	Item            json.RawMessage `json:"item"`
}

// ViralArchivePostQuery configures filtering, sorting, and pagination on viral_archive_posts.
type ViralArchivePostQuery struct {
	Query    string
	Platform string
	Category string // all | rank | topic
	Days     int    // 0 | 7 | 30 | 90 | 180
	Preset   string // all | streak | low_fan | recent_rank | pinned
	MinLikes int64
	MinRatio float64
	Sort     string // latest | likes | views | ratio | hits
	Offset   int
	Limit    int
}

// ViralArchivePostsFacets holds facet counts for the Post Pool toolbar.
type ViralArchivePostsFacets struct {
	ByPlatform map[string]int `json:"byPlatform"`
	ByCategory map[string]int `json:"byCategory"`
	ByPreset   map[string]int `json:"byPreset"`
}

// ViralArchivePostsResult is returned by QueryViralArchivePosts.
type ViralArchivePostsResult struct {
	Items         []ViralArchivePost      `json:"items"`
	Total         int                     `json:"total"`
	Offset        int                     `json:"offset"`
	Limit         int                     `json:"limit"`
	HasMore       bool                    `json:"hasMore"`
	Facets        ViralArchivePostsFacets `json:"facets"`
	BackfillReady bool                    `json:"backfillReady"`
}

// ViralArchivePostAppearance records one snapshot appearance for a post's provenance history.
type ViralArchivePostAppearance struct {
	VersionID string `json:"versionId"`
	CacheKey  string `json:"cacheKey"`
	Action    string `json:"action"`
	Category  string `json:"category"`
	Label     string `json:"label"`
	RankDate  string `json:"rankDate"`
	FetchedAt string `json:"fetchedAt"`
	RankPos   int    `json:"rankPos"`
	Pinned    bool   `json:"pinned"`
}

// ViralArchiveCleanupRuleStats summarizes what one cleanup rule would reclaim.
type ViralArchiveCleanupRuleStats struct {
	ArchiveCount int   `json:"archiveCount"`
	VersionCount int   `json:"versionCount"`
	ReclaimBytes int64 `json:"reclaimBytes"`
}

// ViralArchiveCleanupResult is returned by BulkCleanupViralArchive.
type ViralArchiveCleanupResult struct {
	Rule            string                                  `json:"rule,omitempty"`
	DryRun          bool                                    `json:"dryRun"`
	DeletedArchives int                                     `json:"deletedArchives,omitempty"`
	DeletedVersions int                                     `json:"deletedVersions,omitempty"`
	ReclaimedBytes  int64                                   `json:"reclaimedBytes,omitempty"`
	Rules           map[string]ViralArchiveCleanupRuleStats `json:"rules,omitempty"`
	Summary         *ViralArchiveSummary                    `json:"summary,omitempty"`
}

type viralArchiveBackfillCheckpoint struct {
	Done              bool   `json:"done"`
	Cursor            string `json:"cursor"`
	ProcessedVersions int    `json:"processedVersions"`
	UpdatedAt         string `json:"updatedAt"`
}

type extractedArchivePost struct {
	postKey     string
	platform    string
	contentType string
	title       string
	summary     string
	authorName  string
	authorID    string
	sourceURL   string
	coverURL    string
	likes       int64
	views       int64
	collects    int64
	comments    int64
	shares      int64
	followers   int64
	lowFanRatio float64
	publishedAt string
	rankPos     int
	itemJSON    string
}

func truncateArchiveRunes(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	rs := []rune(s)
	return string(rs[:maxRunes])
}

func parseArchiveMetricInt64(v any) int64 {
	if v == nil {
		return 0
	}
	switch n := v.(type) {
	case int:
		return int64(n)
	case int64:
		return n
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return 0
		}
		return int64(math.Round(n))
	case json.Number:
		if iv, err := n.Int64(); err == nil {
			return iv
		}
		if fv, err := n.Float64(); err == nil {
			return int64(math.Round(fv))
		}
	case string:
		s := strings.TrimSpace(n)
		if s == "" || s == "-" || s == "--" {
			return 0
		}
		s = strings.ReplaceAll(s, ",", "")
		s = strings.TrimSuffix(s, "+")
		s = strings.TrimPrefix(s, "+")
		mult := 1.0
		low := strings.ToLower(s)
		switch {
		case strings.HasSuffix(low, "亿"):
			mult = 1e8
			s = strings.TrimSuffix(s, "亿")
		case strings.HasSuffix(low, "万"):
			mult = 1e4
			s = strings.TrimSuffix(s, "万")
		case strings.HasSuffix(low, "w"):
			mult = 1e4
			s = s[:len(s)-1]
		case strings.HasSuffix(low, "k"):
			mult = 1e3
			s = s[:len(s)-1]
		}
		if fv, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil && !math.IsNaN(fv) && !math.IsInf(fv, 0) {
			return int64(math.Round(fv * mult))
		}
	}
	return 0
}

func parseArchiveMetricFloat(v any) float64 {
	if v == nil {
		return 0
	}
	switch n := v.(type) {
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return 0
		}
		return n
	case int:
		return float64(n)
	case int64:
		return float64(n)
	case json.Number:
		if fv, err := n.Float64(); err == nil {
			return fv
		}
	case string:
		s := strings.TrimSpace(n)
		s = strings.TrimSuffix(s, "x")
		s = strings.TrimSuffix(s, "X")
		s = strings.TrimSuffix(s, "%")
		s = strings.ReplaceAll(s, ",", "")
		if fv, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil && !math.IsNaN(fv) && !math.IsInf(fv, 0) {
			return fv
		}
	}
	return 0
}

func extractArchivePostsFromPayload(action, category, label string, rawPayload []byte) []extractedArchivePost {
	if len(rawPayload) == 0 {
		return nil
	}
	var parsed struct {
		Items []json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(rawPayload, &parsed); err != nil || len(parsed.Items) == 0 {
		return nil
	}
	fallbackPlat := InferViralArchivePlatform("", action, "", label)
	seen := make(map[string]struct{}, len(parsed.Items))
	out := make([]extractedArchivePost, 0, len(parsed.Items))

	for idx, rawIt := range parsed.Items {
		var obj map[string]any
		if err := json.Unmarshal(rawIt, &obj); err != nil || len(obj) == 0 {
			continue
		}
		strOf := func(m map[string]any, keys ...string) string {
			for _, k := range keys {
				if v, ok := m[k]; ok && v != nil {
					s := strings.TrimSpace(fmt.Sprint(v))
					if s != "" && s != "<nil>" {
						return s
					}
				}
			}
			return ""
		}
		metricsMap, _ := obj["metrics"].(map[string]any)
		metricInt := func(keys ...string) int64 {
			if metricsMap != nil {
				for _, k := range keys {
					if v, ok := metricsMap[k]; ok && v != nil {
						if n := parseArchiveMetricInt64(v); n > 0 {
							return n
						}
					}
				}
			}
			for _, k := range keys {
				if v, ok := obj[k]; ok && v != nil {
					if n := parseArchiveMetricInt64(v); n > 0 {
						return n
					}
				}
			}
			return 0
		}

		postKey := viralItemFingerprint(obj)
		if postKey == "" {
			sum := sha256.Sum256(rawIt)
			postKey = "h:" + hex.EncodeToString(sum[:10])
		}
		if _, dup := seen[postKey]; dup {
			continue
		}
		seen[postKey] = struct{}{}

		plat := InferViralArchivePlatform(strOf(obj, "platform"), action, "", label)
		if plat == "" {
			plat = fallbackPlat
		}
		title := strOf(obj, "title", "name")
		summary := truncateArchiveRunes(strOf(obj, "summary", "desc", "description", "content", "rawText"), 600)
		author := strOf(obj, "authorName", "author", "nickname", "accountName", "userName")
		authorID := strOf(obj, "authorId", "userId", "uid", "accountId")
		sourceURL := strOf(obj, "sourceUrl", "url", "articleUrl", "link")
		coverURL := strOf(obj, "coverUrl", "cover", "thumbUrl", "imageUrl")
		contentType := strOf(obj, "contentType", "mediaType", "type")
		publishedAt := strOf(obj, "publishedAt", "publishTime", "createTime", "pubDate")

		likes := metricInt("likes", "likeCount", "diggCount", "likeNum", "likedCount")
		views := metricInt("views", "readCount", "viewCount", "playCount", "readNum", "heat")
		collects := metricInt("collects", "collectCount", "favCount", "collectedCount")
		comments := metricInt("comments", "commentCount", "commentNum")
		shares := metricInt("shares", "shareCount", "forwardCount")
		followers := metricInt("followers", "fansCount", "followerCount", "fans")

		lowFanRatio := 0.0
		if metricsMap != nil {
			lowFanRatio = parseArchiveMetricFloat(metricsMap["lowFanRatio"])
		}
		if lowFanRatio <= 0 {
			lowFanRatio = parseArchiveMetricFloat(obj["lowFanRatio"])
		}
		if lowFanRatio <= 0 && followers > 0 && likes > 0 {
			lowFanRatio = math.Round((float64(likes)/float64(followers))*100) / 100
		}

		rankPos := int(metricInt("rank", "rankPos", "position"))
		if rankPos <= 0 && category == "rank" {
			rankPos = idx + 1
		}

		out = append(out, extractedArchivePost{
			postKey:     postKey,
			platform:    plat,
			contentType: contentType,
			title:       title,
			summary:     summary,
			authorName:  author,
			authorID:    authorID,
			sourceURL:   sourceURL,
			coverURL:    coverURL,
			likes:       likes,
			views:       views,
			collects:    collects,
			comments:    comments,
			shares:      shares,
			followers:   followers,
			lowFanRatio: lowFanRatio,
			publishedAt: publishedAt,
			rankPos:     rankPos,
			itemJSON:    string(rawIt),
		})
	}
	return out
}

func indexVersionPostsTx(tx *sql.Tx, verID, cacheKey, action, category, label, rankDate, fetchedAt string, rawPayload []byte) error {
	if verID == "" {
		return nil
	}
	touched := map[string]struct{}{}
	if rows, err := tx.Query(`SELECT post_key FROM viral_archive_version_posts WHERE version_id = ?`, verID); err == nil {
		for rows.Next() {
			var pk string
			if rows.Scan(&pk) == nil && pk != "" {
				touched[pk] = struct{}{}
			}
		}
		rows.Close()
	}
	if _, err := tx.Exec(`DELETE FROM viral_archive_version_posts WHERE version_id = ?`, verID); err != nil {
		return err
	}

	posts := extractArchivePostsFromPayload(action, category, label, rawPayload)
	for _, p := range posts {
		touched[p.postKey] = struct{}{}
		if _, err := tx.Exec(`
			INSERT INTO viral_archive_version_posts(
				version_id, cache_key, post_key, rank_pos, fetched_at, rank_date, action, category, label
			) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(version_id, post_key) DO UPDATE SET
				cache_key = excluded.cache_key,
				rank_pos = excluded.rank_pos,
				fetched_at = excluded.fetched_at,
				rank_date = excluded.rank_date,
				action = excluded.action,
				category = excluded.category,
				label = excluded.label`,
			verID, cacheKey, p.postKey, p.rankPos, fetchedAt, rankDate, action, category, label,
		); err != nil {
			return err
		}

		if _, err := tx.Exec(`
			INSERT INTO viral_archive_posts(
				post_key, platform, content_type, title, summary, author_name, author_id,
				source_url, cover_url, likes, views, collects, comments, shares, followers,
				low_fan_ratio, published_at, first_seen_at, last_seen_at,
				hit_count, consecutive_days, archive_count, best_rank, from_pinned,
				source_category, latest_cache_key, latest_action, latest_label, item_json
			) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, 1, 1, ?, 0, ?, ?, ?, ?, ?)
			ON CONFLICT(post_key) DO UPDATE SET
				platform = CASE WHEN excluded.platform <> '' AND (viral_archive_posts.platform = '' OR excluded.last_seen_at >= viral_archive_posts.last_seen_at) THEN excluded.platform ELSE viral_archive_posts.platform END,
				content_type = CASE WHEN excluded.content_type <> '' AND (viral_archive_posts.content_type = '' OR excluded.last_seen_at >= viral_archive_posts.last_seen_at) THEN excluded.content_type ELSE viral_archive_posts.content_type END,
				title = CASE WHEN excluded.title <> '' AND (viral_archive_posts.title = '' OR excluded.last_seen_at >= viral_archive_posts.last_seen_at) THEN excluded.title ELSE viral_archive_posts.title END,
				summary = CASE WHEN excluded.summary <> '' AND (viral_archive_posts.summary = '' OR excluded.last_seen_at >= viral_archive_posts.last_seen_at) THEN excluded.summary ELSE viral_archive_posts.summary END,
				author_name = CASE WHEN excluded.author_name <> '' AND (viral_archive_posts.author_name = '' OR excluded.last_seen_at >= viral_archive_posts.last_seen_at) THEN excluded.author_name ELSE viral_archive_posts.author_name END,
				author_id = CASE WHEN excluded.author_id <> '' AND (viral_archive_posts.author_id = '' OR excluded.last_seen_at >= viral_archive_posts.last_seen_at) THEN excluded.author_id ELSE viral_archive_posts.author_id END,
				source_url = CASE WHEN excluded.source_url <> '' AND (viral_archive_posts.source_url = '' OR excluded.last_seen_at >= viral_archive_posts.last_seen_at) THEN excluded.source_url ELSE viral_archive_posts.source_url END,
				cover_url = CASE WHEN excluded.cover_url <> '' AND (viral_archive_posts.cover_url = '' OR excluded.last_seen_at >= viral_archive_posts.last_seen_at) THEN excluded.cover_url ELSE viral_archive_posts.cover_url END,
				likes = MAX(viral_archive_posts.likes, excluded.likes),
				views = MAX(viral_archive_posts.views, excluded.views),
				collects = MAX(viral_archive_posts.collects, excluded.collects),
				comments = MAX(viral_archive_posts.comments, excluded.comments),
				shares = MAX(viral_archive_posts.shares, excluded.shares),
				followers = CASE WHEN excluded.followers > 0 AND (viral_archive_posts.followers = 0 OR excluded.last_seen_at >= viral_archive_posts.last_seen_at) THEN excluded.followers ELSE viral_archive_posts.followers END,
				low_fan_ratio = MAX(viral_archive_posts.low_fan_ratio, excluded.low_fan_ratio),
				published_at = CASE WHEN excluded.published_at <> '' AND (viral_archive_posts.published_at = '' OR excluded.last_seen_at >= viral_archive_posts.last_seen_at) THEN excluded.published_at ELSE viral_archive_posts.published_at END,
				first_seen_at = CASE WHEN viral_archive_posts.first_seen_at = '' OR excluded.first_seen_at < viral_archive_posts.first_seen_at THEN excluded.first_seen_at ELSE viral_archive_posts.first_seen_at END,
				last_seen_at = CASE WHEN excluded.last_seen_at > viral_archive_posts.last_seen_at THEN excluded.last_seen_at ELSE viral_archive_posts.last_seen_at END,
				source_category = CASE WHEN excluded.last_seen_at >= viral_archive_posts.last_seen_at THEN excluded.source_category ELSE viral_archive_posts.source_category END,
				latest_cache_key = CASE WHEN excluded.last_seen_at >= viral_archive_posts.last_seen_at THEN excluded.latest_cache_key ELSE viral_archive_posts.latest_cache_key END,
				latest_action = CASE WHEN excluded.last_seen_at >= viral_archive_posts.last_seen_at THEN excluded.latest_action ELSE viral_archive_posts.latest_action END,
				latest_label = CASE WHEN excluded.last_seen_at >= viral_archive_posts.last_seen_at THEN excluded.latest_label ELSE viral_archive_posts.latest_label END,
				item_json = CASE WHEN excluded.last_seen_at >= viral_archive_posts.last_seen_at THEN excluded.item_json ELSE viral_archive_posts.item_json END`,
			p.postKey, p.platform, p.contentType, p.title, p.summary, p.authorName, p.authorID,
			p.sourceURL, p.coverURL, p.likes, p.views, p.collects, p.comments, p.shares, p.followers,
			p.lowFanRatio, p.publishedAt, fetchedAt, fetchedAt, p.rankPos,
			category, cacheKey, action, label, p.itemJSON,
		); err != nil {
			return err
		}
	}

	if len(touched) == 0 {
		return nil
	}
	keys := make([]string, 0, len(touched))
	for k := range touched {
		keys = append(keys, k)
	}
	return reconcilePostAggregatesTx(tx, keys)
}

func deleteVersionsAndPostsTx(tx *sql.Tx, versionIDs []string) error {
	if len(versionIDs) == 0 {
		return nil
	}
	touched := map[string]struct{}{}
	const chunkSize = 400
	for start := 0; start < len(versionIDs); start += chunkSize {
		end := start + chunkSize
		if end > len(versionIDs) {
			end = len(versionIDs)
		}
		batch := versionIDs[start:end]
		ph := make([]string, len(batch))
		args := make([]any, len(batch))
		for i, id := range batch {
			ph[i] = "?"
			args[i] = id
		}
		inClause := strings.Join(ph, ",")
		if rows, err := tx.Query(`SELECT DISTINCT post_key FROM viral_archive_version_posts WHERE version_id IN (`+inClause+`)`, args...); err == nil {
			for rows.Next() {
				var pk string
				if rows.Scan(&pk) == nil && pk != "" {
					touched[pk] = struct{}{}
				}
			}
			rows.Close()
		}
		if _, err := tx.Exec(`DELETE FROM viral_archive_version_posts WHERE version_id IN (`+inClause+`)`, args...); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM viral_archive_versions WHERE id IN (`+inClause+`)`, args...); err != nil {
			return err
		}
	}
	if len(touched) == 0 {
		return nil
	}
	keys := make([]string, 0, len(touched))
	for k := range touched {
		keys = append(keys, k)
	}
	return reconcilePostAggregatesTx(tx, keys)
}

func computeConsecutiveDayStreak(dates map[string]struct{}) int {
	if len(dates) == 0 {
		return 1
	}
	parsed := make([]time.Time, 0, len(dates))
	for ds := range dates {
		if t, err := time.Parse("2006-01-02", ds); err == nil {
			parsed = append(parsed, t)
		}
	}
	if len(parsed) == 0 {
		return 1
	}
	sort.Slice(parsed, func(i, j int) bool { return parsed[i].Before(parsed[j]) })
	best := 1
	cur := 1
	for i := 1; i < len(parsed); i++ {
		days := int(math.Round(parsed[i].Sub(parsed[i-1]).Hours() / 24.0))
		if days == 1 {
			cur++
			if cur > best {
				best = cur
			}
		} else if days > 1 {
			cur = 1
		}
	}
	return best
}

func appearanceCalendarDate(rankDate, fetchedAt string) string {
	rd := strings.TrimSpace(rankDate)
	if len(rd) >= 10 && rd[4] == '-' && rd[7] == '-' {
		return rd[:10]
	}
	fa := strings.TrimSpace(fetchedAt)
	if len(fa) >= 10 && fa[4] == '-' && fa[7] == '-' {
		return fa[:10]
	}
	return ""
}

func reconcilePostAggregatesTx(tx *sql.Tx, postKeys []string) error {
	if len(postKeys) == 0 {
		return nil
	}
	type postAgg struct {
		versions    map[string]struct{}
		cacheKeys   map[string]struct{}
		dates       map[string]struct{}
		bestRank    int
		firstSeenAt string
		lastSeenAt  string
		latestCK    string
		latestAct   string
		latestCat   string
		latestLabel string
		fromPinned  bool
	}
	const chunkSize = 400
	for start := 0; start < len(postKeys); start += chunkSize {
		end := start + chunkSize
		if end > len(postKeys) {
			end = len(postKeys)
		}
		batch := postKeys[start:end]
		ph := make([]string, len(batch))
		args := make([]any, len(batch))
		for i, k := range batch {
			ph[i] = "?"
			args[i] = k
		}
		inClause := strings.Join(ph, ",")

		aggMap := make(map[string]*postAgg, len(batch))
		rows, err := tx.Query(`
			SELECT vp.post_key, vp.version_id, vp.cache_key, vp.rank_pos, vp.fetched_at, vp.rank_date,
			       vp.action, vp.category, vp.label,
			       CASE WHEN p.cache_key IS NOT NULL THEN 1 ELSE 0 END AS is_pinned
			FROM viral_archive_version_posts vp
			LEFT JOIN viral_archive_pins p ON p.cache_key = vp.cache_key
			WHERE vp.post_key IN (`+inClause+`)`, args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var pk, vid, ck, fetchedAt, rankDate, act, cat, label string
			var rankPos, isPinned int
			if err := rows.Scan(&pk, &vid, &ck, &rankPos, &fetchedAt, &rankDate, &act, &cat, &label, &isPinned); err != nil {
				continue
			}
			a, ok := aggMap[pk]
			if !ok {
				a = &postAgg{
					versions:  map[string]struct{}{},
					cacheKeys: map[string]struct{}{},
					dates:     map[string]struct{}{},
				}
				aggMap[pk] = a
			}
			a.versions[vid] = struct{}{}
			a.cacheKeys[ck] = struct{}{}
			if d := appearanceCalendarDate(rankDate, fetchedAt); d != "" {
				a.dates[d] = struct{}{}
			}
			if rankPos > 0 && (a.bestRank == 0 || rankPos < a.bestRank) {
				a.bestRank = rankPos
			}
			if a.firstSeenAt == "" || (fetchedAt != "" && fetchedAt < a.firstSeenAt) {
				a.firstSeenAt = fetchedAt
			}
			if a.lastSeenAt == "" || fetchedAt >= a.lastSeenAt {
				a.lastSeenAt = fetchedAt
				a.latestCK = ck
				a.latestAct = act
				a.latestCat = cat
				a.latestLabel = label
			}
			if isPinned == 1 {
				a.fromPinned = true
			}
		}
		rows.Close()

		for _, pk := range batch {
			a, alive := aggMap[pk]
			var rowID int64
			var title, summary, authorName string
			scanErr := tx.QueryRow(`SELECT rowid, title, summary, author_name FROM viral_archive_posts WHERE post_key = ?`, pk).
				Scan(&rowID, &title, &summary, &authorName)
			if scanErr == sql.ErrNoRows {
				continue
			}
			if scanErr != nil {
				return scanErr
			}

			if !alive {
				if _, err := tx.Exec(`DELETE FROM viral_archive_posts_fts WHERE rowid = ?`, rowID); err != nil {
					return err
				}
				if _, err := tx.Exec(`DELETE FROM viral_archive_posts WHERE rowid = ?`, rowID); err != nil {
					return err
				}
				continue
			}

			hitCount := len(a.versions)
			archiveCount := len(a.cacheKeys)
			streak := computeConsecutiveDayStreak(a.dates)
			pinnedInt := 0
			if a.fromPinned {
				pinnedInt = 1
			}
			if _, err := tx.Exec(`
				UPDATE viral_archive_posts
				SET first_seen_at = ?, last_seen_at = ?, hit_count = ?, consecutive_days = ?,
				    archive_count = ?, best_rank = ?, from_pinned = ?,
				    source_category = ?, latest_cache_key = ?, latest_action = ?, latest_label = ?
				WHERE rowid = ?`,
				a.firstSeenAt, a.lastSeenAt, hitCount, streak,
				archiveCount, a.bestRank, pinnedInt,
				a.latestCat, a.latestCK, a.latestAct, a.latestLabel, rowID,
			); err != nil {
				return err
			}
			// O(log N) FTS5 refresh keyed by rowid.
			if _, err := tx.Exec(`DELETE FROM viral_archive_posts_fts WHERE rowid = ?`, rowID); err != nil {
				return err
			}
			if _, err := tx.Exec(`
				INSERT INTO viral_archive_posts_fts(rowid, post_key, title, summary, author_name, source_label)
				VALUES(?, ?, ?, ?, ?, ?)`,
				rowID, pk, title, summary, authorName, a.latestLabel,
			); err != nil {
				return err
			}
		}
	}
	return nil
}

func syncPostsPinnedForCacheKeyTx(tx *sql.Tx, cacheKey string) error {
	_, err := tx.Exec(`
		UPDATE viral_archive_posts
		SET from_pinned = CASE
			WHEN EXISTS (
				SELECT 1 FROM viral_archive_version_posts vp
				JOIN viral_archive_pins p ON p.cache_key = vp.cache_key
				WHERE vp.post_key = viral_archive_posts.post_key
			) THEN 1 ELSE 0 END
		WHERE post_key IN (SELECT DISTINCT post_key FROM viral_archive_version_posts WHERE cache_key = ?)`, cacheKey)
	return err
}

// IsViralArchivePostsBackfillReady reports whether all legacy versions have been indexed into viral_archive_posts.
func (d *DB) IsViralArchivePostsBackfillReady() bool {
	if d == nil || d.sql == nil {
		return true
	}
	var cp viralArchiveBackfillCheckpoint
	if err := d.GetKV(viralArchivePostsBackfillKVKey, &cp); err == nil && cp.Done {
		return true
	}
	// If there are no versions missing from viral_archive_version_posts (e.g. fresh DB or all newly written), ready!
	var pending int
	if err := d.sql.QueryRow(`
		SELECT COUNT(*) FROM viral_archive_versions v
		WHERE v.item_count > 0
		  AND NOT EXISTS (SELECT 1 FROM viral_archive_version_posts vp WHERE vp.version_id = v.id)`).Scan(&pending); err == nil {
		return pending == 0
	}
	return true
}

// maybeStartViralArchiveBackfillAsync launches a cancellable background backfill only if
// legacy versions exist without post-pool rows (#930).
func (d *DB) maybeStartViralArchiveBackfillAsync() {
	if d == nil || d.sql == nil || d.IsViralArchivePostsBackfillReady() {
		return
	}
	d.bgWG.Add(1)
	go func() {
		defer d.bgWG.Done()
		for {
			select {
			case <-d.closeCh:
				return
			default:
			}
			processed, done, err := d.BackfillViralArchivePosts(50)
			if err != nil || done || processed == 0 {
				return
			}
		}
	}()
}

// BackfillViralArchivePosts incrementally indexes legacy viral_archive_versions into
// viral_archive_posts + FTS5 with checkpoint persistence in kv key viral_archive_posts_backfill_v1 (#930).
// Safe and idempotent; returns (processedInBatch, done, err).
func (d *DB) BackfillViralArchivePosts(batchSize int) (int, bool, error) {
	if d == nil || d.sql == nil {
		return 0, true, nil
	}
	if batchSize <= 0 {
		batchSize = 50
	}

	var cp viralArchiveBackfillCheckpoint
	_ = d.GetKV(viralArchivePostsBackfillKVKey, &cp)

	d.mu.Lock()
	defer d.mu.Unlock()

	type verRow struct {
		id, cacheKey, action, label, scope, rankDate, fetchedAt string
		platform, category                                      string
		payloadBytes                                            int
		rawPayload                                              []byte
	}

	rows, err := d.sql.Query(`
		SELECT id, cache_key, action, label, scope, rank_date, fetched_at, platform, category, payload_bytes, payload
		FROM viral_archive_versions
		WHERE id > ?
		ORDER BY id ASC
		LIMIT ?`, cp.Cursor, batchSize)
	if err != nil {
		return 0, false, err
	}
	var batch []verRow
	for rows.Next() {
		var r verRow
		if err := rows.Scan(&r.id, &r.cacheKey, &r.action, &r.label, &r.scope, &r.rankDate, &r.fetchedAt, &r.platform, &r.category, &r.payloadBytes, &r.rawPayload); err == nil {
			batch = append(batch, r)
		}
	}
	rows.Close()

	tx, err := d.sql.Begin()
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()

	for _, r := range batch {
		cat := r.category
		if cat == "" {
			cat = classifyArchiveAction(r.action)
		}
		plat := r.platform
		if plat == "" {
			plat = InferViralArchivePlatform("", r.action, r.scope, r.label)
		}
		pBytes := r.payloadBytes
		if pBytes == 0 && len(r.rawPayload) > 0 {
			pBytes = len(r.rawPayload)
		}
		if r.category == "" || r.platform == "" || r.payloadBytes == 0 {
			_, _ = tx.Exec(`
				UPDATE viral_archive_versions
				SET category = ?, platform = ?, payload_bytes = ?
				WHERE id = ?`, cat, plat, pBytes, r.id)
		}
		decoded, derr := decodeViralPayload(r.rawPayload)
		if derr == nil && len(decoded) > 0 {
			if err := indexVersionPostsTx(tx, r.id, r.cacheKey, r.action, cat, r.label, r.rankDate, r.fetchedAt, decoded); err != nil {
				return 0, false, err
			}
		}
		cp.Cursor = r.id
		cp.ProcessedVersions++
	}

	done := len(batch) < batchSize
	cp.Done = done
	cp.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	cpBytes, _ := json.Marshal(cp)
	if _, err := tx.Exec(`INSERT INTO kv(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		viralArchivePostsBackfillKVKey, string(cpBytes)); err != nil {
		return 0, false, err
	}

	if err := tx.Commit(); err != nil {
		return 0, false, err
	}
	return len(batch), done, nil
}

// GetViralArchiveSummary returns lightweight O(1)/indexed counts and storage metrics (#930).
func (d *DB) GetViralArchiveSummary() (*ViralArchiveSummary, error) {
	sum := &ViralArchiveSummary{
		RetentionDays: 180,
		BackfillReady: true,
	}
	if d == nil || d.sql == nil {
		return sum, nil
	}
	now := time.Now().UTC()
	cutoff180 := now.Add(-viralRankCacheMaxAge).Format(time.RFC3339)
	cutoff150 := now.Add(-150 * 24 * time.Hour).Format(time.RFC3339)

	_ = d.sql.QueryRow(`
		SELECT COUNT(*), COALESCE(SUM(payload_bytes), 0)
		FROM viral_archive_versions v
		WHERE v.fetched_at >= ? OR v.cache_key IN (SELECT cache_key FROM viral_archive_pins)`, cutoff180).
		Scan(&sum.TotalVersions, &sum.StorageBytes)

	_ = d.sql.QueryRow(viralArchiveLatestCTE+`
		SELECT COUNT(*),
		       COALESCE(SUM(item_count), 0),
		       COALESCE(SUM(CASE WHEN pinned = 1 THEN 1 ELSE 0 END), 0),
		       COALESCE(SUM(CASE WHEN pinned = 0 AND fetched_at < ? AND fetched_at >= ? THEN 1 ELSE 0 END), 0)
		FROM latest`, cutoff180, cutoff150, cutoff180).
		Scan(&sum.TotalArchives, &sum.TotalItems, &sum.PinnedCount, &sum.ExpiringSoonCount)

	_ = d.sql.QueryRow(`SELECT COUNT(*) FROM viral_archive_posts`).Scan(&sum.UniquePosts)
	sum.BackfillReady = d.IsViralArchivePostsBackfillReady()
	return sum, nil
}

// buildFTS5QuotedQuery safely double-quotes tokens for SQLite FTS5 trigram MATCH.
func buildFTS5QuotedQuery(tokens []string) string {
	parts := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		esc := strings.ReplaceAll(tok, `"`, `""`)
		parts = append(parts, `"`+esc+`"`)
	}
	return strings.Join(parts, " ")
}

const sqlLowFanPresetCond = `((p.followers > 0 AND ((p.followers <= 10000 AND (p.likes >= 200 OR p.collects >= 150 OR p.low_fan_ratio >= 0.25)) OR p.low_fan_ratio >= 1.0)) OR lower(p.latest_action) LIKE '%lowfan%' OR lower(p.latest_action) LIKE '%dark_horse%')`

func appendPostQueryWhere(where *[]string, args *[]any, q ViralArchivePostQuery, includePlatform, includeCategory, includePreset bool, cutoff7d string) {
	if qStr := strings.TrimSpace(q.Query); qStr != "" {
		tokens := strings.Fields(qStr)
		if len(tokens) > 8 {
			tokens = tokens[:8]
		}
		var ftsTokens []string
		for _, tok := range tokens {
			if utf8.RuneCountInString(tok) >= 3 {
				ftsTokens = append(ftsTokens, tok)
			} else {
				like := "%" + escapeSQLLike(strings.ToLower(tok)) + "%"
				*where = append(*where, `(lower(p.title) LIKE ? ESCAPE '\' OR lower(p.summary) LIKE ? ESCAPE '\' OR lower(p.author_name) LIKE ? ESCAPE '\' OR lower(p.latest_label) LIKE ? ESCAPE '\')`)
				*args = append(*args, like, like, like, like)
			}
		}
		if len(ftsTokens) > 0 {
			*where = append(*where, `p.rowid IN (SELECT rowid FROM viral_archive_posts_fts WHERE viral_archive_posts_fts MATCH ?)`)
			*args = append(*args, buildFTS5QuotedQuery(ftsTokens))
		}
	}
	if includePlatform {
		if plat := NormalizeViralArchivePlatform(q.Platform); plat != "" {
			*where = append(*where, `p.platform = ?`)
			*args = append(*args, plat)
		}
	}
	if includeCategory {
		cat := strings.ToLower(strings.TrimSpace(q.Category))
		if cat == "rank" || cat == "topic" || cat == "monitor" {
			*where = append(*where, `p.source_category = ?`)
			*args = append(*args, cat)
		}
	}
	if q.Days > 0 {
		cutoff := time.Now().UTC().AddDate(0, 0, -q.Days).Format(time.RFC3339)
		*where = append(*where, `p.last_seen_at >= ?`)
		*args = append(*args, cutoff)
	}
	if q.MinLikes > 0 {
		*where = append(*where, `p.likes >= ?`)
		*args = append(*args, q.MinLikes)
	}
	if q.MinRatio > 0 {
		*where = append(*where, `p.low_fan_ratio >= ?`)
		*args = append(*args, q.MinRatio)
	}
	if includePreset {
		switch strings.ToLower(strings.TrimSpace(q.Preset)) {
		case "streak":
			*where = append(*where, `p.consecutive_days >= 2`)
		case "low_fan":
			*where = append(*where, sqlLowFanPresetCond)
		case "recent_rank":
			*where = append(*where, `p.source_category = 'rank' AND p.last_seen_at >= ?`)
			*args = append(*args, cutoff7d)
		case "pinned":
			*where = append(*where, `p.from_pinned = 1`)
		}
	}
}

// QueryViralArchivePosts queries the normalized deduplicated post pool with FTS5 trigram + short-token LIKE,
// faceted counts, presets, sorting, and pagination (#930).
func (d *DB) QueryViralArchivePosts(q ViralArchivePostQuery) (*ViralArchivePostsResult, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 100 {
		limit = 100
	}
	offset := q.Offset
	if offset < 0 {
		offset = 0
	}

	res := &ViralArchivePostsResult{
		Items:  []ViralArchivePost{},
		Offset: offset,
		Limit:  limit,
		Facets: ViralArchivePostsFacets{
			ByPlatform: map[string]int{},
			ByCategory: map[string]int{"all": 0, "rank": 0, "topic": 0},
			ByPreset:   map[string]int{"all": 0, "streak": 0, "low_fan": 0, "recent_rank": 0, "pinned": 0},
		},
		BackfillReady: true,
	}
	if d == nil || d.sql == nil {
		return res, nil
	}
	res.BackfillReady = d.IsViralArchivePostsBackfillReady()
	cutoff7d := time.Now().UTC().AddDate(0, 0, -7).Format(time.RFC3339)

	// 1. Facet: byPlatform (ignoring platform filter).
	{
		w := []string{"1=1"}
		var a []any
		appendPostQueryWhere(&w, &a, q, false, true, true, cutoff7d)
		if rows, err := d.sql.Query(`SELECT p.platform, COUNT(*) FROM viral_archive_posts p WHERE `+strings.Join(w, " AND ")+` AND p.platform <> '' GROUP BY p.platform`, a...); err == nil {
			for rows.Next() {
				var p string
				var cnt int
				if rows.Scan(&p, &cnt) == nil && p != "" {
					res.Facets.ByPlatform[p] = cnt
				}
			}
			rows.Close()
		}
	}

	// 2. Facet: byCategory (ignoring category filter).
	{
		w := []string{"1=1"}
		var a []any
		appendPostQueryWhere(&w, &a, q, true, false, true, cutoff7d)
		var allCnt, rankCnt, topicCnt int
		if err := d.sql.QueryRow(`
			SELECT COUNT(*),
			       COALESCE(SUM(CASE WHEN p.source_category = 'rank' THEN 1 ELSE 0 END), 0),
			       COALESCE(SUM(CASE WHEN p.source_category = 'topic' THEN 1 ELSE 0 END), 0)
			FROM viral_archive_posts p WHERE `+strings.Join(w, " AND "), a...).Scan(&allCnt, &rankCnt, &topicCnt); err == nil {
			res.Facets.ByCategory["all"] = allCnt
			res.Facets.ByCategory["rank"] = rankCnt
			res.Facets.ByCategory["topic"] = topicCnt
		}
	}

	// 3. Facet: byPreset (ignoring preset filter).
	{
		w := []string{"1=1"}
		var a []any
		appendPostQueryWhere(&w, &a, q, true, true, false, cutoff7d)
		var allCnt, streakCnt, lowFanCnt, recentRankCnt, pinnedCnt int
		facetArgs := append([]any{cutoff7d}, a...)
		if err := d.sql.QueryRow(`
			SELECT COUNT(*),
			       COALESCE(SUM(CASE WHEN p.consecutive_days >= 2 THEN 1 ELSE 0 END), 0),
			       COALESCE(SUM(CASE WHEN `+sqlLowFanPresetCond+` THEN 1 ELSE 0 END), 0),
			       COALESCE(SUM(CASE WHEN p.source_category = 'rank' AND p.last_seen_at >= ? THEN 1 ELSE 0 END), 0),
			       COALESCE(SUM(CASE WHEN p.from_pinned = 1 THEN 1 ELSE 0 END), 0)
			FROM viral_archive_posts p WHERE `+strings.Join(w, " AND "), facetArgs...).
			Scan(&allCnt, &streakCnt, &lowFanCnt, &recentRankCnt, &pinnedCnt); err == nil {
			res.Facets.ByPreset["all"] = allCnt
			res.Facets.ByPreset["streak"] = streakCnt
			res.Facets.ByPreset["low_fan"] = lowFanCnt
			res.Facets.ByPreset["recent_rank"] = recentRankCnt
			res.Facets.ByPreset["pinned"] = pinnedCnt
		}
	}

	// 4. Main filtered query + total + sort + pagination.
	where := []string{"1=1"}
	var args []any
	appendPostQueryWhere(&where, &args, q, true, true, true, cutoff7d)
	whereSQL := strings.Join(where, " AND ")

	if err := d.sql.QueryRow(`SELECT COUNT(*) FROM viral_archive_posts p WHERE `+whereSQL, args...).Scan(&res.Total); err != nil {
		return nil, err
	}
	if res.Total == 0 || offset >= res.Total {
		return res, nil
	}

	orderBy := "p.last_seen_at DESC, p.likes DESC, p.post_key ASC"
	switch strings.ToLower(strings.TrimSpace(q.Sort)) {
	case "likes":
		orderBy = "p.likes DESC, p.last_seen_at DESC, p.post_key ASC"
	case "views":
		orderBy = "p.views DESC, p.last_seen_at DESC, p.post_key ASC"
	case "ratio":
		orderBy = "p.low_fan_ratio DESC, p.likes DESC, p.last_seen_at DESC, p.post_key ASC"
	case "hits":
		orderBy = "p.consecutive_days DESC, p.hit_count DESC, p.likes DESC, p.last_seen_at DESC, p.post_key ASC"
	}

	pageArgs := append(append([]any{}, args...), limit, offset)
	rows, err := d.sql.Query(`
		SELECT p.post_key, p.platform, p.content_type, p.title, p.summary, p.author_name, p.author_id,
		       p.source_url, p.cover_url, p.likes, p.views, p.collects, p.comments, p.shares, p.followers,
		       p.low_fan_ratio, p.published_at, p.first_seen_at, p.last_seen_at,
		       p.hit_count, p.consecutive_days, p.archive_count, p.best_rank, p.from_pinned,
		       p.source_category, p.latest_cache_key, p.latest_action, p.latest_label, p.item_json
		FROM viral_archive_posts p
		WHERE `+whereSQL+`
		ORDER BY `+orderBy+`
		LIMIT ? OFFSET ?`, pageArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var p ViralArchivePost
		var fromPinned int
		var itemStr string
		if err := rows.Scan(
			&p.PostKey, &p.Platform, &p.ContentType, &p.Title, &p.Summary, &p.Author, &p.AuthorID,
			&p.SourceURL, &p.CoverURL, &p.Likes, &p.Views, &p.Collects, &p.Comments, &p.Shares, &p.Followers,
			&p.LowFanRatio, &p.PublishedAt, &p.FirstSeenAt, &p.LastSeenAt,
			&p.HitCount, &p.ConsecutiveDays, &p.ArchiveCount, &p.BestRank, &fromPinned,
			&p.SourceCategory, &p.LatestCacheKey, &p.LatestAction, &p.LatestLabel, &itemStr,
		); err != nil {
			continue
		}
		p.FromPinned = fromPinned == 1
		if strings.TrimSpace(itemStr) == "" {
			itemStr = "{}"
		}
		p.Item = json.RawMessage(itemStr)
		res.Items = append(res.Items, p)
	}
	res.HasMore = offset+len(res.Items) < res.Total
	return res, rows.Err()
}

// GetViralArchivePostHistory returns all snapshot appearances of a postKey, newest first (#930).
func (d *DB) GetViralArchivePostHistory(postKey string) ([]ViralArchivePostAppearance, error) {
	out := []ViralArchivePostAppearance{}
	if d == nil || d.sql == nil || strings.TrimSpace(postKey) == "" {
		return out, nil
	}
	rows, err := d.sql.Query(`
		SELECT vp.version_id, vp.cache_key, vp.action, vp.category, vp.label, vp.rank_date, vp.fetched_at, vp.rank_pos,
		       CASE WHEN p.cache_key IS NOT NULL THEN 1 ELSE 0 END AS pinned
		FROM viral_archive_version_posts vp
		LEFT JOIN viral_archive_pins p ON p.cache_key = vp.cache_key
		WHERE vp.post_key = ?
		ORDER BY vp.fetched_at DESC, vp.version_id DESC`, strings.TrimSpace(postKey))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var a ViralArchivePostAppearance
		var pinned int
		if err := rows.Scan(&a.VersionID, &a.CacheKey, &a.Action, &a.Category, &a.Label, &a.RankDate, &a.FetchedAt, &a.RankPos, &pinned); err != nil {
			continue
		}
		a.Pinned = pinned == 1
		out = append(out, a)
	}
	return out, rows.Err()
}

type cleanupSelection struct {
	versionIDs      []string
	affectedKeys    []string
	removedArchives int
	reclaimBytes    int64
}

func selectCleanupTargets(q interface {
	Query(string, ...any) (*sql.Rows, error)
}, rule string, now time.Time) (*cleanupSelection, error) {
	sel := &cleanupSelection{}
	var rows *sql.Rows
	var err error

	switch rule {
	case "older_topics_30d", "older_topics_90d":
		days := 30
		if rule == "older_topics_90d" {
			days = 90
		}
		cutoff := now.AddDate(0, 0, -days).Format(time.RFC3339)
		rows, err = q.Query(`
			SELECT v.id, v.cache_key, v.payload_bytes
			FROM viral_archive_versions v
			WHERE (`+sqlEffectiveCategoryExpr+`) = 'topic'
			  AND v.fetched_at < ?
			  AND v.cache_key NOT IN (SELECT cache_key FROM viral_archive_pins)`, cutoff)
	case "keep_latest_3_versions":
		rows, err = q.Query(`
			WITH ranked AS (
				SELECT id, cache_key, payload_bytes,
				       ROW_NUMBER() OVER (PARTITION BY cache_key ORDER BY fetched_at DESC, id DESC) AS rn
				FROM viral_archive_versions
			)
			SELECT id, cache_key, payload_bytes
			FROM ranked
			WHERE rn > 3`)
	case "all_unpinned_local":
		rows, err = q.Query(`
			SELECT v.id, v.cache_key, v.payload_bytes
			FROM viral_archive_versions v
			WHERE v.cache_key NOT IN (SELECT cache_key FROM viral_archive_pins)`)
	default:
		return nil, fmt.Errorf("unsupported cleanup rule: %s", rule)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	delByKey := map[string]int{}
	for rows.Next() {
		var id, ck string
		var pb int64
		if err := rows.Scan(&id, &ck, &pb); err != nil {
			continue
		}
		sel.versionIDs = append(sel.versionIDs, id)
		sel.reclaimBytes += pb
		delByKey[ck]++
	}
	if len(delByKey) == 0 {
		return sel, nil
	}
	sel.affectedKeys = make([]string, 0, len(delByKey))
	for ck := range delByKey {
		sel.affectedKeys = append(sel.affectedKeys, ck)
	}

	// Count how many archives (cache_keys) will have ALL their versions deleted.
	if rule == "keep_latest_3_versions" {
		sel.removedArchives = 0
		return sel, nil
	}
	if rule == "all_unpinned_local" {
		sel.removedArchives = len(delByKey)
		return sel, nil
	}
	const chunkSize = 400
	for start := 0; start < len(sel.affectedKeys); start += chunkSize {
		end := start + chunkSize
		if end > len(sel.affectedKeys) {
			end = len(sel.affectedKeys)
		}
		batch := sel.affectedKeys[start:end]
		ph := make([]string, len(batch))
		args := make([]any, len(batch))
		for i, k := range batch {
			ph[i] = "?"
			args[i] = k
		}
		crows, cerr := q.Query(`SELECT cache_key, COUNT(*) FROM viral_archive_versions WHERE cache_key IN (`+strings.Join(ph, ",")+`) GROUP BY cache_key`, args...)
		if cerr != nil {
			return nil, cerr
		}
		for crows.Next() {
			var ck string
			var total int
			if crows.Scan(&ck, &total) == nil && total <= delByKey[ck] {
				sel.removedArchives++
			}
		}
		crows.Close()
	}
	return sel, nil
}

// BulkCleanupViralArchive previews or executes one-shot bulk archive cleanup rules inside a single transaction (#930).
func (d *DB) BulkCleanupViralArchive(rule string, dryRun bool) (*ViralArchiveCleanupResult, error) {
	if d == nil || d.sql == nil {
		return &ViralArchiveCleanupResult{Rule: rule, DryRun: dryRun}, nil
	}
	rule = strings.TrimSpace(rule)
	now := time.Now().UTC()

	if rule == "preview_all" {
		rules := map[string]ViralArchiveCleanupRuleStats{}
		for _, r := range []string{"older_topics_30d", "older_topics_90d", "keep_latest_3_versions", "all_unpinned_local"} {
			sel, err := selectCleanupTargets(d.sql, r, now)
			if err != nil {
				return nil, err
			}
			rules[r] = ViralArchiveCleanupRuleStats{
				ArchiveCount: sel.removedArchives,
				VersionCount: len(sel.versionIDs),
				ReclaimBytes: sel.reclaimBytes,
			}
		}
		sum, _ := d.GetViralArchiveSummary()
		return &ViralArchiveCleanupResult{
			DryRun:  true,
			Rules:   rules,
			Summary: sum,
		}, nil
	}

	if dryRun {
		sel, err := selectCleanupTargets(d.sql, rule, now)
		if err != nil {
			return nil, err
		}
		sum, _ := d.GetViralArchiveSummary()
		return &ViralArchiveCleanupResult{
			Rule:            rule,
			DryRun:          true,
			DeletedArchives: sel.removedArchives,
			DeletedVersions: len(sel.versionIDs),
			ReclaimedBytes:  sel.reclaimBytes,
			Summary:         sum,
		}, nil
	}

	sel, err := func() (*cleanupSelection, error) {
		d.mu.Lock()
		defer d.mu.Unlock()

		tx, err := d.sql.Begin()
		if err != nil {
			return nil, err
		}
		defer tx.Rollback()

		sel, err := selectCleanupTargets(tx, rule, now)
		if err != nil {
			return nil, err
		}
		if len(sel.versionIDs) > 0 {
			if err := deleteVersionsAndPostsTx(tx, sel.versionIDs); err != nil {
				return nil, err
			}
			for _, ck := range sel.affectedKeys {
				if err := syncLatestRankCacheRowTx(tx, ck); err != nil {
					return nil, err
				}
			}
			if _, err := tx.Exec(`DELETE FROM viral_archive_pins WHERE cache_key NOT IN (SELECT DISTINCT cache_key FROM viral_archive_versions)`); err != nil {
				return nil, err
			}
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return sel, nil
	}()
	if err != nil {
		return nil, err
	}

	sum, _ := d.GetViralArchiveSummary()
	return &ViralArchiveCleanupResult{
		Rule:            rule,
		DryRun:          false,
		DeletedArchives: sel.removedArchives,
		DeletedVersions: len(sel.versionIDs),
		ReclaimedBytes:  sel.reclaimBytes,
		Summary:         sum,
	}, nil
}
