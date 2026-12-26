package store

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"
)

const (
	viralRankCacheMaxRows         = 20000
	viralRankCacheMaxAge          = 180 * 24 * time.Hour
	viralArchiveMaxVersionsPerKey = 10
)

// ViralRankCacheEntry persists a previously unlocked Hot Rankings / Topic Search
// snapshot locally so switching categories/dates or restarting the app opens
// instantly without re-fetching from the cloud (#555, #834, #930).
type ViralRankCacheEntry struct {
	CacheKey  string          `json:"cacheKey"`
	Action    string          `json:"action"`
	Scope     string          `json:"scope"`
	RankDate  string          `json:"rankDate"`
	Payload   json.RawMessage `json:"payload"`
	ItemCount int             `json:"itemCount"`
	FetchedAt string          `json:"fetchedAt"`
	ExpiresAt string          `json:"expiresAt"`
}

// ViralRankCacheMeta is the lightweight index row returned to the UI so
// category/platform chips can show which snapshots are already cached locally.
type ViralRankCacheMeta struct {
	CacheKey     string `json:"cacheKey"`
	Action       string `json:"action"`
	Scope        string `json:"scope"`
	RankDate     string `json:"rankDate"`
	ItemCount    int    `json:"itemCount"`
	FetchedAt    string `json:"fetchedAt"`
	ExpiresAt    string `json:"expiresAt"`
	Fresh        bool   `json:"fresh"`
	Archived     bool   `json:"archived"`
	VersionCount int    `json:"versionCount"`
}

// ViralArchiveVersion stores a point-in-time snapshot within the 180-day local archive (#834).
type ViralArchiveVersion struct {
	ID              string          `json:"id"`
	CacheKey        string          `json:"cacheKey"`
	SnapshotID      string          `json:"snapshotId,omitempty"`
	RequestID       string          `json:"requestId,omitempty"`
	Action          string          `json:"action"`
	Label           string          `json:"label"`
	Scope           string          `json:"scope"`
	RankDate        string          `json:"rankDate"`
	CanonicalParams json.RawMessage `json:"canonicalParams,omitempty"`
	Payload         json.RawMessage `json:"payload,omitempty"`
	ItemCount       int             `json:"itemCount"`
	FetchedAt       string          `json:"fetchedAt"`
	ExpiresAt       string          `json:"expiresAt"`
	Fresh           bool            `json:"fresh"`
}

// ViralArchiveVersionMeta is lightweight metadata for multi-version switching.
type ViralArchiveVersionMeta struct {
	ID         string `json:"id"`
	SnapshotID string `json:"snapshotId,omitempty"`
	RequestID  string `json:"requestId,omitempty"`
	RankDate   string `json:"rankDate,omitempty"`
	ItemCount  int    `json:"itemCount"`
	FetchedAt  string `json:"fetchedAt"`
	ExpiresAt  string `json:"expiresAt"`
	Fresh      bool   `json:"fresh"`
	Source     string `json:"source,omitempty"`
}

// ViralArchiveEntry represents one grouped cache_key in the 180-day Archive Center.
type ViralArchiveEntry struct {
	CacheKey         string                    `json:"cacheKey"`
	Action           string                    `json:"action"`
	Label            string                    `json:"label"`
	Category         string                    `json:"category"` // rank | topic | monitor
	Platform         string                    `json:"platform"`
	Month            string                    `json:"month"` // YYYY-MM
	Scope            string                    `json:"scope"`
	RankDate         string                    `json:"rankDate"`
	CanonicalParams  json.RawMessage           `json:"canonicalParams,omitempty"`
	LatestVersionID  string                    `json:"latestVersionId"`
	LatestSnapshotID string                    `json:"latestSnapshotId,omitempty"`
	LatestRequestID  string                    `json:"latestRequestId,omitempty"`
	LatestFetchedAt  string                    `json:"latestFetchedAt,omitempty"`
	ItemCount        int                       `json:"itemCount"`
	FetchedAt        string                    `json:"fetchedAt"`
	ExpiresAt        string                    `json:"expiresAt"`
	Fresh            bool                      `json:"fresh"`
	Pinned           bool                      `json:"pinned"`
	PinnedAt         string                    `json:"pinnedAt,omitempty"`
	VersionCount     int                       `json:"versionCount"`
	Versions         []ViralArchiveVersionMeta `json:"versions"`
	StorageBytes     int64                     `json:"storageBytes"`
	Source           string                    `json:"source"` // local | cloud | synced
}

// ViralArchiveListQuery configures SQL-pushed pagination and faceting for archive listings (#930).
type ViralArchiveListQuery struct {
	Category string // all | rank | topic | pinned | monitor
	Platform string // "" | all | xiaohongshu | wechat_article | douyin | wechat_channels | hotspot | ...
	Month    string // "" | YYYY-MM
	Query    string
	Offset   int
	Limit    int
}

// ViralArchiveMonthFacet holds archive counts per YYYY-MM month.
type ViralArchiveMonthFacet struct {
	Month string `json:"month"`
	Count int    `json:"count"`
}

// ViralArchiveFacets exposes category, platform, and month distributions for sidebar filters.
type ViralArchiveFacets struct {
	ByCategory map[string]int           `json:"byCategory"`
	ByPlatform map[string]int           `json:"byPlatform"`
	ByMonth    []ViralArchiveMonthFacet `json:"byMonth"`
}

// ViralArchiveListResult is returned by ListViralArchiveEntriesPage.
type ViralArchiveListResult struct {
	Items         []ViralArchiveEntry
	TotalMatching int
	TotalAll      int
	TotalItems    int
	StorageBytes  int64
	Facets        ViralArchiveFacets
}

// ViralArchiveSearchHit represents one post matched across all 180-day archived snapshots.
type ViralArchiveSearchHit struct {
	CacheKey     string          `json:"cacheKey"`
	Action       string          `json:"action"`
	Category     string          `json:"category"`
	ArchiveLabel string          `json:"archiveLabel"`
	Scope        string          `json:"scope"`
	RankDate     string          `json:"rankDate"`
	FetchedAt    string          `json:"fetchedAt"`
	Item         json.RawMessage `json:"item"`
}

// encodeViralPayload compresses a JSON payload with fast Gzip for compact SQLite storage (#930).
func encodeViralPayload(raw []byte) ([]byte, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var buf bytes.Buffer
	gw, err := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if err != nil {
		return raw, err
	}
	if _, err := gw.Write(raw); err != nil {
		_ = gw.Close()
		return raw, err
	}
	if err := gw.Close(); err != nil {
		return raw, err
	}
	return buf.Bytes(), nil
}

// decodeViralPayload transparently detects Gzip magic (0x1f 0x8b) and decompresses,
// while leaving legacy plain UTF-8 JSON payloads untouched (#930).
func decodeViralPayload(stored []byte) ([]byte, error) {
	if len(stored) >= 2 && stored[0] == 0x1f && stored[1] == 0x8b {
		gr, err := gzip.NewReader(bytes.NewReader(stored))
		if err != nil {
			return nil, err
		}
		defer gr.Close()
		return io.ReadAll(gr)
	}
	return stored, nil
}

func isCacheFresh(expiresAt string, now time.Time) bool {
	if strings.TrimSpace(expiresAt) == "" {
		return false
	}
	t, err := parseArchiveTime(expiresAt)
	if err != nil {
		return false
	}
	return now.Before(t)
}

func parseArchiveTime(raw string) (time.Time, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, fmt.Errorf("empty time")
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC(), nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC(), nil
	}
	return time.Time{}, fmt.Errorf("invalid time: %s", s)
}

func classifyArchiveAction(action string) string {
	act := strings.TrimSpace(action)
	if strings.HasPrefix(act, "rank.") {
		return "rank"
	}
	switch act {
	case "wechat.search_works", "xhs.search_works", "xhs.viral_insight", "douyin.search_works", "channels.search_works":
		return "topic"
	default:
		return "monitor"
	}
}

// ClassifyViralArchiveAction returns rank | topic | monitor for an archive action.
func ClassifyViralArchiveAction(action string) string {
	return classifyArchiveAction(action)
}

// NormalizeViralArchivePlatform maps platform aliases to canonical platform IDs.
func NormalizeViralArchivePlatform(raw string) string {
	p := strings.ToLower(strings.TrimSpace(raw))
	if p == "" || p == "all" {
		return ""
	}
	switch p {
	case "xhs", "redbook", "xiaohongshu", "小红书":
		return "xiaohongshu"
	case "dy", "douyin", "抖音":
		return "douyin"
	case "wx", "wechat", "mp", "wechat_article", "gongzhonghao", "公众号":
		return "wechat_article"
	case "sph", "channels", "wechat_channels", "finder", "视频号":
		return "wechat_channels"
	case "hot", "hotspot", "全网热搜", "热搜":
		return "hotspot"
	case "bili", "bilibili", "b站":
		return "bilibili"
	case "twitter", "x", "x_article":
		return "x"
	case "yt", "youtube":
		return "youtube"
	default:
		return p
	}
}

// InferViralArchivePlatform derives the canonical platform from explicit item platform or action/scope/label.
func InferViralArchivePlatform(rawPlat, action, scope, label string) string {
	if p := NormalizeViralArchivePlatform(rawPlat); p != "" {
		return p
	}
	act := strings.ToLower(strings.TrimSpace(action))
	switch {
	case strings.Contains(act, "xhs"):
		return "xiaohongshu"
	case strings.Contains(act, "douyin"):
		return "douyin"
	case strings.Contains(act, "channels") || strings.Contains(act, "sph"):
		return "wechat_channels"
	case strings.Contains(act, "wechat") || strings.Contains(act, "wx"):
		return "wechat_article"
	case strings.Contains(act, "hotspot"):
		return "hotspot"
	case strings.Contains(act, "bili"):
		return "bilibili"
	case strings.Contains(act, "youtube"):
		return "youtube"
	}
	hay := strings.ToLower(scope + " " + label)
	switch {
	case strings.Contains(hay, "小红书") || strings.Contains(hay, "xhs"):
		return "xiaohongshu"
	case strings.Contains(hay, "抖音") || strings.Contains(hay, "douyin"):
		return "douyin"
	case strings.Contains(hay, "视频号") || strings.Contains(hay, "channels"):
		return "wechat_channels"
	case strings.Contains(hay, "公众号") || strings.Contains(hay, "wechat"):
		return "wechat_article"
	case strings.Contains(hay, "热搜") || strings.Contains(hay, "hotspot"):
		return "hotspot"
	case strings.Contains(hay, "b站") || strings.Contains(hay, "bilibili"):
		return "bilibili"
	case strings.Contains(hay, "youtube"):
		return "youtube"
	default:
		return ""
	}
}

func archiveMonthFromTime(ts string) string {
	s := strings.TrimSpace(ts)
	if len(s) >= 7 && s[4] == '-' {
		return s[:7]
	}
	return ""
}

func archiveVersionID(cacheKey, snapshotID string, fetched time.Time) string {
	if sid := strings.TrimSpace(snapshotID); sid != "" {
		return "snap:" + sid
	}
	sum := sha256.Sum256([]byte(cacheKey + "|" + fetched.UTC().Format(time.RFC3339Nano)))
	return "v:" + hex.EncodeToString(sum[:12])
}

func (d *DB) GetViralRankCache(cacheKey string) (*ViralRankCacheEntry, error) {
	if d == nil || d.sql == nil || strings.TrimSpace(cacheKey) == "" {
		return nil, nil
	}
	ck := strings.TrimSpace(cacheKey)
	var e ViralRankCacheEntry
	var rawPayload []byte
	var latestVerID string
	err := d.sql.QueryRow(`
		SELECT cache_key, action, scope, rank_date, payload, latest_version_id, item_count, fetched_at, expires_at
		FROM viral_rank_cache
		WHERE cache_key = ?`, ck).Scan(
		&e.CacheKey, &e.Action, &e.Scope, &e.RankDate, &rawPayload, &latestVerID, &e.ItemCount, &e.FetchedAt, &e.ExpiresAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(rawPayload) == 0 {
		if latestVerID != "" {
			_ = d.sql.QueryRow(`SELECT payload FROM viral_archive_versions WHERE id = ?`, latestVerID).Scan(&rawPayload)
		}
		if len(rawPayload) == 0 {
			_ = d.sql.QueryRow(`
				SELECT payload FROM viral_archive_versions
				WHERE cache_key = ?
				ORDER BY fetched_at DESC, id DESC
				LIMIT 1`, ck).Scan(&rawPayload)
		}
	}
	decoded, err := decodeViralPayload(rawPayload)
	if err != nil {
		return nil, err
	}
	e.Payload = json.RawMessage(decoded)
	return &e, nil
}

// PutViralRankCache persists the latest snapshot and appends a version into the 180-day archive.
func (d *DB) PutViralRankCache(e ViralRankCacheEntry) error {
	return d.PutViralArchiveVersion(ViralArchiveVersion{
		CacheKey:  e.CacheKey,
		Action:    e.Action,
		Scope:     e.Scope,
		RankDate:  e.RankDate,
		Payload:   e.Payload,
		ItemCount: e.ItemCount,
		FetchedAt: e.FetchedAt,
		ExpiresAt: e.ExpiresAt,
	})
}

// PutViralArchiveVersion inserts or deduplicates a snapshot version (Gzip-compressed),
// indexes its posts into viral_archive_posts + FTS5, and keeps viral_rank_cache synced
// without duplicating the payload JSON (#834, #930).
func (d *DB) PutViralArchiveVersion(v ViralArchiveVersion) error {
	if d == nil || d.sql == nil || strings.TrimSpace(v.CacheKey) == "" || len(v.Payload) == 0 {
		return nil
	}
	ck := strings.TrimSpace(v.CacheKey)
	act := strings.TrimSpace(v.Action)
	now := time.Now().UTC()
	fetchedT, err := parseArchiveTime(v.FetchedAt)
	if err != nil {
		fetchedT = now
	}
	v.FetchedAt = fetchedT.UTC().Format(time.RFC3339)
	if _, err := parseArchiveTime(v.ExpiresAt); err != nil {
		v.ExpiresAt = fetchedT.Add(12 * time.Hour).UTC().Format(time.RFC3339)
	}
	paramsStr := strings.TrimSpace(string(v.CanonicalParams))
	if paramsStr == "" {
		paramsStr = "{}"
	}
	sid := strings.TrimSpace(v.SnapshotID)
	rid := strings.TrimSpace(v.RequestID)
	label := strings.TrimSpace(v.Label)
	scope := strings.TrimSpace(v.Scope)
	rankDate := strings.TrimSpace(v.RankDate)
	category := classifyArchiveAction(act)
	platform := InferViralArchivePlatform("", act, scope, label)

	rawPayload := []byte(v.Payload)
	compressed, err := encodeViralPayload(rawPayload)
	if err != nil {
		return err
	}
	payloadBytes := len(compressed)

	d.mu.Lock()
	defer d.mu.Unlock()

	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Deduplicate by (cache_key, snapshot_id) or near-identical timestamp when snapshot_id is absent.
	verID := strings.TrimSpace(v.ID)
	if sid != "" {
		var existingID string
		if err := tx.QueryRow(`SELECT id FROM viral_archive_versions WHERE cache_key = ? AND snapshot_id = ? LIMIT 1`, ck, sid).Scan(&existingID); err == nil && existingID != "" {
			verID = existingID
		}
	} else {
		var existingID, existingFetched string
		var existingCnt int
		if err := tx.QueryRow(`SELECT id, fetched_at, item_count FROM viral_archive_versions WHERE cache_key = ? ORDER BY fetched_at DESC LIMIT 1`, ck).Scan(&existingID, &existingFetched, &existingCnt); err == nil && existingID != "" {
			if prevT, perr := parseArchiveTime(existingFetched); perr == nil {
				diff := fetchedT.Sub(prevT)
				if diff < 0 {
					diff = -diff
				}
				if diff <= 60*time.Second && existingCnt == v.ItemCount {
					verID = existingID
				}
			}
		}
	}
	if verID == "" {
		verID = archiveVersionID(ck, sid, fetchedT)
	}

	_, err = tx.Exec(`
		INSERT INTO viral_archive_versions(
			id, cache_key, snapshot_id, request_id, action, label, scope, rank_date,
			canonical_params, payload, payload_bytes, platform, category, item_count, fetched_at, expires_at
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			snapshot_id = CASE WHEN excluded.snapshot_id <> '' THEN excluded.snapshot_id ELSE viral_archive_versions.snapshot_id END,
			request_id = CASE WHEN excluded.request_id <> '' THEN excluded.request_id ELSE viral_archive_versions.request_id END,
			action = excluded.action,
			label = CASE WHEN excluded.label <> '' THEN excluded.label ELSE viral_archive_versions.label END,
			scope = CASE WHEN excluded.scope <> '' THEN excluded.scope ELSE viral_archive_versions.scope END,
			rank_date = CASE WHEN excluded.rank_date <> '' THEN excluded.rank_date ELSE viral_archive_versions.rank_date END,
			canonical_params = CASE WHEN excluded.canonical_params <> '{}' THEN excluded.canonical_params ELSE viral_archive_versions.canonical_params END,
			payload = excluded.payload,
			payload_bytes = excluded.payload_bytes,
			platform = CASE WHEN excluded.platform <> '' THEN excluded.platform ELSE viral_archive_versions.platform END,
			category = CASE WHEN excluded.category <> '' THEN excluded.category ELSE viral_archive_versions.category END,
			item_count = excluded.item_count,
			fetched_at = excluded.fetched_at,
			expires_at = excluded.expires_at`,
		verID, ck, sid, rid, act, label, scope, rankDate, paramsStr, compressed, payloadBytes, platform, category, v.ItemCount, v.FetchedAt, v.ExpiresAt,
	)
	if err != nil {
		return err
	}

	// Keep only the newest N versions per cache_key; collect evicted version IDs for post-pool cleanup.
	var evictedVerIDs []string
	if erows, qerr := tx.Query(`
		SELECT id FROM viral_archive_versions
		WHERE cache_key = ?
		  AND id NOT IN (
			SELECT id FROM viral_archive_versions
			WHERE cache_key = ?
			ORDER BY fetched_at DESC, id DESC
			LIMIT ?
		  )`, ck, ck, viralArchiveMaxVersionsPerKey); qerr == nil {
		for erows.Next() {
			var eid string
			if erows.Scan(&eid) == nil && eid != "" {
				evictedVerIDs = append(evictedVerIDs, eid)
			}
		}
		erows.Close()
	}
	if len(evictedVerIDs) > 0 {
		if err := deleteVersionsAndPostsTx(tx, evictedVerIDs); err != nil {
			return err
		}
	}

	// Sync viral_rank_cache metadata (payload='' + latest_version_id) without duplicating JSON.
	if err := syncLatestRankCacheRowTx(tx, ck); err != nil {
		return err
	}

	// Index normalized posts + FTS5 for this version inside the same transaction.
	if err := indexVersionPostsTx(tx, verID, ck, act, category, label, rankDate, v.FetchedAt, rawPayload); err != nil {
		return err
	}

	// Enforce 180-day retention (protecting pinned keys) & 20k row cap + orphan pin cleanup.
	if err := pruneViralRankCacheTx(tx, viralRankCacheMaxRows, viralRankCacheMaxAge); err != nil {
		return err
	}

	return tx.Commit()
}

func syncLatestRankCacheRowTx(tx *sql.Tx, cacheKey string) error {
	var verID, action, scope, rankDate, fetchedAt, expiresAt string
	var itemCount int
	err := tx.QueryRow(`
		SELECT id, action, scope, rank_date, item_count, fetched_at, expires_at
		FROM viral_archive_versions
		WHERE cache_key = ?
		ORDER BY fetched_at DESC, id DESC
		LIMIT 1`, cacheKey).Scan(&verID, &action, &scope, &rankDate, &itemCount, &fetchedAt, &expiresAt)
	if err == sql.ErrNoRows {
		_, _ = tx.Exec(`DELETE FROM viral_rank_cache WHERE cache_key = ?`, cacheKey)
		return nil
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(`
		INSERT INTO viral_rank_cache(cache_key, action, scope, rank_date, payload, latest_version_id, item_count, fetched_at, expires_at)
		VALUES(?, ?, ?, ?, '', ?, ?, ?, ?)
		ON CONFLICT(cache_key) DO UPDATE SET
			action = excluded.action,
			scope = excluded.scope,
			rank_date = excluded.rank_date,
			payload = '',
			latest_version_id = excluded.latest_version_id,
			item_count = excluded.item_count,
			fetched_at = excluded.fetched_at,
			expires_at = excluded.expires_at`,
		cacheKey, action, scope, rankDate, verID, itemCount, fetchedAt, expiresAt,
	)
	return err
}

func (d *DB) ListViralRankCacheMeta(action, rankDate string) ([]ViralRankCacheMeta, error) {
	if d == nil || d.sql == nil {
		return nil, nil
	}
	var (
		args  []any
		where []string
	)
	if a := strings.TrimSpace(action); a != "" {
		where = append(where, "c.action = ?")
		args = append(args, a)
	}
	if dt := strings.TrimSpace(rankDate); dt != "" {
		where = append(where, "c.rank_date = ?")
		args = append(args, dt)
	}
	q := `
		SELECT c.cache_key, c.action, c.scope, c.rank_date, c.item_count, c.fetched_at, c.expires_at,
		       COALESCE((SELECT COUNT(*) FROM viral_archive_versions v WHERE v.cache_key = c.cache_key), 1) AS ver_cnt
		FROM viral_rank_cache c`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY c.fetched_at DESC LIMIT 2000"
	rows, err := d.sql.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	now := time.Now().UTC()
	out := make([]ViralRankCacheMeta, 0)
	for rows.Next() {
		var m ViralRankCacheMeta
		if err := rows.Scan(&m.CacheKey, &m.Action, &m.Scope, &m.RankDate, &m.ItemCount, &m.FetchedAt, &m.ExpiresAt, &m.VersionCount); err != nil {
			continue
		}
		m.Fresh = isCacheFresh(m.ExpiresAt, now)
		m.Archived = true
		if m.VersionCount < 1 {
			m.VersionCount = 1
		}
		out = append(out, m)
	}
	return out, nil
}

// sqlEffectiveCategoryExpr computes category when legacy rows have category = ''.
const sqlEffectiveCategoryExpr = `CASE
	WHEN v.category <> '' THEN v.category
	WHEN v.action LIKE 'rank.%' THEN 'rank'
	WHEN v.action IN ('wechat.search_works','xhs.search_works','xhs.viral_insight','douyin.search_works','channels.search_works') THEN 'topic'
	ELSE 'monitor'
END`

// sqlEffectivePlatformExpr derives platform when legacy rows have platform = ''.
const sqlEffectivePlatformExpr = `CASE
	WHEN v.platform <> '' THEN v.platform
	WHEN lower(v.action) LIKE '%xhs%' THEN 'xiaohongshu'
	WHEN lower(v.action) LIKE '%douyin%' THEN 'douyin'
	WHEN lower(v.action) LIKE '%channels%' OR lower(v.action) LIKE '%sph%' THEN 'wechat_channels'
	WHEN lower(v.action) LIKE '%wechat%' OR lower(v.action) LIKE '%wx%' THEN 'wechat_article'
	WHEN lower(v.action) LIKE '%hotspot%' THEN 'hotspot'
	WHEN lower(v.action) LIKE '%bili%' THEN 'bilibili'
	WHEN lower(v.action) LIKE '%youtube%' THEN 'youtube'
	ELSE ''
END`

const viralArchiveLatestCTE = `
WITH scoped AS (
	SELECT
		v.id,
		v.cache_key,
		v.snapshot_id,
		v.request_id,
		v.action,
		v.label,
		v.scope,
		v.rank_date,
		v.canonical_params,
		v.payload_bytes,
		` + sqlEffectivePlatformExpr + ` AS eff_platform,
		` + sqlEffectiveCategoryExpr + ` AS eff_category,
		v.item_count,
		v.fetched_at,
		v.expires_at,
		substr(v.fetched_at, 1, 7) AS eff_month,
		CASE WHEN p.cache_key IS NOT NULL THEN 1 ELSE 0 END AS pinned,
		COALESCE(p.pinned_at, '') AS pinned_at,
		ROW_NUMBER() OVER (PARTITION BY v.cache_key ORDER BY v.fetched_at DESC, v.id DESC) AS rn,
		COUNT(*) OVER (PARTITION BY v.cache_key) AS version_count,
		SUM(v.payload_bytes) OVER (PARTITION BY v.cache_key) AS key_storage_bytes
	FROM viral_archive_versions v
	LEFT JOIN viral_archive_pins p ON p.cache_key = v.cache_key
	WHERE v.fetched_at >= ? OR p.cache_key IS NOT NULL
),
latest AS (
	SELECT * FROM scoped WHERE rn = 1
)
`

func appendArchiveFilterSQL(where *[]string, args *[]any, cat, plat, month, qStr string) {
	switch cat {
	case "pinned":
		*where = append(*where, "pinned = 1")
	case "rank", "topic", "monitor":
		*where = append(*where, "eff_category = ?")
		*args = append(*args, cat)
	}
	if plat != "" {
		*where = append(*where, "eff_platform = ?")
		*args = append(*args, plat)
	}
	if len(month) == 7 && month[4] == '-' {
		*where = append(*where, "eff_month = ?")
		*args = append(*args, month)
	}
	if qStr != "" {
		tokens := strings.Fields(strings.ToLower(qStr))
		if len(tokens) > 6 {
			tokens = tokens[:6]
		}
		for _, tok := range tokens {
			like := "%" + escapeSQLLike(tok) + "%"
			*where = append(*where, `(lower(label) LIKE ? ESCAPE '\' OR lower(scope) LIKE ? ESCAPE '\' OR lower(rank_date) LIKE ? ESCAPE '\' OR lower(action) LIKE ? ESCAPE '\' OR lower(canonical_params) LIKE ? ESCAPE '\')`)
			*args = append(*args, like, like, like, like, like)
		}
	}
}

// ListViralArchiveEntriesPage performs SQL-pushed paginated and faceted archive listing
// without touching payload overflow pages (#930).
func (d *DB) ListViralArchiveEntriesPage(q ViralArchiveListQuery) (*ViralArchiveListResult, error) {
	res := &ViralArchiveListResult{
		Items: []ViralArchiveEntry{},
		Facets: ViralArchiveFacets{
			ByCategory: map[string]int{"all": 0, "pinned": 0, "rank": 0, "topic": 0},
			ByPlatform: map[string]int{},
			ByMonth:    []ViralArchiveMonthFacet{},
		},
	}
	if d == nil || d.sql == nil {
		return res, nil
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 5000 {
		limit = 5000
	}
	offset := q.Offset
	if offset < 0 {
		offset = 0
	}
	catFilter := strings.ToLower(strings.TrimSpace(q.Category))
	platFilter := NormalizeViralArchivePlatform(q.Platform)
	monthFilter := strings.TrimSpace(q.Month)
	qStr := strings.TrimSpace(q.Query)

	now := time.Now().UTC()
	cutoff := now.Add(-viralRankCacheMaxAge).Format(time.RFC3339)

	// 1. Global totals (across all surviving archives, independent of current filters).
	_ = d.sql.QueryRow(viralArchiveLatestCTE+`
		SELECT COUNT(*), COALESCE(SUM(item_count), 0), COALESCE(SUM(key_storage_bytes), 0)
		FROM latest`, cutoff).Scan(&res.TotalAll, &res.TotalItems, &res.StorageBytes)

	// 2. Facet: byCategory (respects platform & q, ignores category & month so sibling pills stay clickable).
	{
		w := []string{"1=1"}
		a := []any{cutoff}
		appendArchiveFilterSQL(&w, &a, "", platFilter, "", qStr)
		var allCnt, pinCnt, rankCnt, topicCnt int
		if err := d.sql.QueryRow(viralArchiveLatestCTE+`
			SELECT COUNT(*),
			       COALESCE(SUM(CASE WHEN pinned = 1 THEN 1 ELSE 0 END), 0),
			       COALESCE(SUM(CASE WHEN eff_category = 'rank' THEN 1 ELSE 0 END), 0),
			       COALESCE(SUM(CASE WHEN eff_category = 'topic' THEN 1 ELSE 0 END), 0)
			FROM latest WHERE `+strings.Join(w, " AND "), a...).Scan(&allCnt, &pinCnt, &rankCnt, &topicCnt); err == nil {
			res.Facets.ByCategory["all"] = allCnt
			res.Facets.ByCategory["pinned"] = pinCnt
			res.Facets.ByCategory["rank"] = rankCnt
			res.Facets.ByCategory["topic"] = topicCnt
		}
	}

	// 3. Facet: byPlatform (respects category & q, ignores platform & month).
	{
		w := []string{"1=1"}
		a := []any{cutoff}
		appendArchiveFilterSQL(&w, &a, catFilter, "", "", qStr)
		if rows, err := d.sql.Query(viralArchiveLatestCTE+`
			SELECT eff_platform, COUNT(*) FROM latest
			WHERE `+strings.Join(w, " AND ")+` AND eff_platform <> ''
			GROUP BY eff_platform`, a...); err == nil {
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

	// 4. Facet: byMonth (respects category, platform, q; ignores month).
	{
		w := []string{"1=1"}
		a := []any{cutoff}
		appendArchiveFilterSQL(&w, &a, catFilter, platFilter, "", qStr)
		if rows, err := d.sql.Query(viralArchiveLatestCTE+`
			SELECT eff_month, COUNT(*) FROM latest
			WHERE `+strings.Join(w, " AND ")+` AND eff_month <> ''
			GROUP BY eff_month
			ORDER BY eff_month DESC`, a...); err == nil {
			for rows.Next() {
				var m string
				var cnt int
				if rows.Scan(&m, &cnt) == nil && m != "" {
					res.Facets.ByMonth = append(res.Facets.ByMonth, ViralArchiveMonthFacet{Month: m, Count: cnt})
				}
			}
			rows.Close()
		}
	}

	// 5. Filtered count + paginated page rows (no payload column touched).
	where := []string{"1=1"}
	args := []any{cutoff}
	appendArchiveFilterSQL(&where, &args, catFilter, platFilter, monthFilter, qStr)
	whereSQL := strings.Join(where, " AND ")

	if err := d.sql.QueryRow(viralArchiveLatestCTE+`SELECT COUNT(*) FROM latest WHERE `+whereSQL, args...).Scan(&res.TotalMatching); err != nil {
		return nil, err
	}
	if res.TotalMatching == 0 || offset >= res.TotalMatching {
		return res, nil
	}

	pageArgs := append(append([]any{}, args...), limit, offset)
	rows, err := d.sql.Query(viralArchiveLatestCTE+`
		SELECT id, cache_key, snapshot_id, request_id, action, label, scope, rank_date,
		       canonical_params, eff_platform, eff_category, eff_month, item_count, fetched_at, expires_at,
		       pinned, pinned_at, version_count, key_storage_bytes
		FROM latest
		WHERE `+whereSQL+`
		ORDER BY pinned DESC, pinned_at DESC, fetched_at DESC, cache_key ASC
		LIMIT ? OFFSET ?`, pageArgs...)
	if err != nil {
		return nil, err
	}
	var cacheKeys []string
	for rows.Next() {
		var (
			id, ck, sid, rid, act, label, scope, rankDate, paramsStr string
			plat, cat, month, fetchedAt, expiresAt, pinnedAt         string
			itemCount, pinnedInt, versionCount                       int
			keyStorageBytes                                          int64
		)
		if err := rows.Scan(
			&id, &ck, &sid, &rid, &act, &label, &scope, &rankDate,
			&paramsStr, &plat, &cat, &month, &itemCount, &fetchedAt, &expiresAt,
			&pinnedInt, &pinnedAt, &versionCount, &keyStorageBytes,
		); err != nil {
			continue
		}
		if strings.TrimSpace(paramsStr) == "" {
			paramsStr = "{}"
		}
		if plat == "" {
			plat = InferViralArchivePlatform("", act, scope, label)
		}
		if month == "" {
			month = archiveMonthFromTime(fetchedAt)
		}
		fresh := isCacheFresh(expiresAt, now)
		res.Items = append(res.Items, ViralArchiveEntry{
			CacheKey:         ck,
			Action:           act,
			Label:            label,
			Category:         cat,
			Platform:         plat,
			Month:            month,
			Scope:            scope,
			RankDate:         rankDate,
			CanonicalParams:  json.RawMessage(paramsStr),
			LatestVersionID:  id,
			LatestSnapshotID: sid,
			LatestRequestID:  rid,
			LatestFetchedAt:  fetchedAt,
			ItemCount:        itemCount,
			FetchedAt:        fetchedAt,
			ExpiresAt:        expiresAt,
			Fresh:            fresh,
			Pinned:           pinnedInt == 1,
			PinnedAt:         pinnedAt,
			VersionCount:     versionCount,
			Versions:         []ViralArchiveVersionMeta{},
			StorageBytes:     keyStorageBytes,
			Source:           "local",
		})
		cacheKeys = append(cacheKeys, ck)
	}
	rows.Close()

	// 6. Batch-load lightweight version history ONLY for the current page's cache_keys.
	if len(cacheKeys) > 0 {
		versByKey := d.loadArchiveVersionsMetaByKeys(cacheKeys, now)
		for i := range res.Items {
			if vs := versByKey[res.Items[i].CacheKey]; len(vs) > 0 {
				res.Items[i].Versions = vs
			}
		}
	}
	return res, nil
}

func (d *DB) loadArchiveVersionsMetaByKeys(keys []string, now time.Time) map[string][]ViralArchiveVersionMeta {
	out := make(map[string][]ViralArchiveVersionMeta, len(keys))
	const chunkSize = 400
	for start := 0; start < len(keys); start += chunkSize {
		end := start + chunkSize
		if end > len(keys) {
			end = len(keys)
		}
		batch := keys[start:end]
		ph := make([]string, len(batch))
		args := make([]any, len(batch))
		for i, k := range batch {
			ph[i] = "?"
			args[i] = k
		}
		rows, err := d.sql.Query(`
			SELECT cache_key, id, snapshot_id, request_id, rank_date, item_count, fetched_at, expires_at
			FROM viral_archive_versions
			WHERE cache_key IN (`+strings.Join(ph, ",")+`)
			ORDER BY cache_key, fetched_at DESC, id DESC`, args...)
		if err != nil {
			continue
		}
		for rows.Next() {
			var ck string
			var m ViralArchiveVersionMeta
			if err := rows.Scan(&ck, &m.ID, &m.SnapshotID, &m.RequestID, &m.RankDate, &m.ItemCount, &m.FetchedAt, &m.ExpiresAt); err != nil {
				continue
			}
			if len(out[ck]) >= viralArchiveMaxVersionsPerKey {
				continue
			}
			m.Fresh = isCacheFresh(m.ExpiresAt, now)
			m.Source = "local"
			out[ck] = append(out[ck], m)
		}
		rows.Close()
	}
	return out
}

// ListViralArchiveEntries returns grouped 180-day local archive entries sorted by pinned then newest fetchedAt.
// Preserved for backward compatibility with existing callers (Topic Editor, Briefing, tests).
func (d *DB) ListViralArchiveEntries(category, q string, limit int) ([]ViralArchiveEntry, int64, error) {
	if d == nil || d.sql == nil {
		return nil, 0, nil
	}
	if limit <= 0 || limit > 2000 {
		limit = 500
	}
	res, err := d.ListViralArchiveEntriesPage(ViralArchiveListQuery{
		Category: category,
		Query:    q,
		Offset:   0,
		Limit:    limit,
	})
	if err != nil {
		return nil, 0, err
	}
	return res.Items, res.StorageBytes, nil
}

// GetViralArchiveVersion returns the specified (or latest) version payload, all version metadata
// for cache_key, and the item keys of the immediately older version for "🆕 新上榜" diff badges.
func (d *DB) GetViralArchiveVersion(cacheKey, versionID string) (*ViralArchiveVersion, []ViralArchiveVersionMeta, []string, error) {
	return d.GetViralArchiveVersionOpts(cacheKey, versionID, true)
}

// GetViralArchiveVersionOpts fetches a snapshot version with optional previous-version diff extraction (#930).
func (d *DB) GetViralArchiveVersionOpts(cacheKey, versionID string, includeDiff bool) (*ViralArchiveVersion, []ViralArchiveVersionMeta, []string, error) {
	if d == nil || d.sql == nil || strings.TrimSpace(cacheKey) == "" {
		return nil, nil, nil, nil
	}
	ck := strings.TrimSpace(cacheKey)
	vid := strings.TrimSpace(versionID)
	now := time.Now().UTC()

	rows, err := d.sql.Query(`
		SELECT id, snapshot_id, request_id, rank_date, item_count, fetched_at, expires_at
		FROM viral_archive_versions
		WHERE cache_key = ?
		ORDER BY fetched_at DESC, id DESC
		LIMIT ?`, ck, viralArchiveMaxVersionsPerKey)
	if err != nil {
		return nil, nil, nil, err
	}
	versions := make([]ViralArchiveVersionMeta, 0)
	for rows.Next() {
		var m ViralArchiveVersionMeta
		if err := rows.Scan(&m.ID, &m.SnapshotID, &m.RequestID, &m.RankDate, &m.ItemCount, &m.FetchedAt, &m.ExpiresAt); err == nil {
			m.Fresh = isCacheFresh(m.ExpiresAt, now)
			m.Source = "local"
			versions = append(versions, m)
		}
	}
	rows.Close()

	if len(versions) == 0 {
		// Fallback to legacy viral_rank_cache row if somehow not migrated yet.
		legacy, err := d.GetViralRankCache(ck)
		if err != nil || legacy == nil {
			return nil, nil, nil, err
		}
		v := &ViralArchiveVersion{
			ID:        "legacy:" + ck,
			CacheKey:  legacy.CacheKey,
			Action:    legacy.Action,
			Scope:     legacy.Scope,
			RankDate:  legacy.RankDate,
			Payload:   legacy.Payload,
			ItemCount: legacy.ItemCount,
			FetchedAt: legacy.FetchedAt,
			ExpiresAt: legacy.ExpiresAt,
			Fresh:     isCacheFresh(legacy.ExpiresAt, now),
		}
		return v, []ViralArchiveVersionMeta{{
			ID:        v.ID,
			RankDate:  v.RankDate,
			ItemCount: v.ItemCount,
			FetchedAt: v.FetchedAt,
			ExpiresAt: v.ExpiresAt,
			Fresh:     v.Fresh,
			Source:    "local",
		}}, nil, nil
	}

	targetIdx := 0
	if vid != "" {
		for i, vm := range versions {
			if vm.ID == vid || (vm.SnapshotID != "" && vm.SnapshotID == vid) || (vm.RequestID != "" && vm.RequestID == vid) {
				targetIdx = i
				break
			}
		}
	}
	targetID := versions[targetIdx].ID

	var v ViralArchiveVersion
	var paramsStr string
	var rawPayload []byte
	err = d.sql.QueryRow(`
		SELECT id, cache_key, snapshot_id, request_id, action, label, scope, rank_date,
		       canonical_params, payload, item_count, fetched_at, expires_at
		FROM viral_archive_versions
		WHERE id = ?`, targetID).Scan(
		&v.ID, &v.CacheKey, &v.SnapshotID, &v.RequestID, &v.Action, &v.Label, &v.Scope, &v.RankDate,
		&paramsStr, &rawPayload, &v.ItemCount, &v.FetchedAt, &v.ExpiresAt,
	)
	if err == sql.ErrNoRows {
		return nil, versions, nil, nil
	}
	if err != nil {
		return nil, nil, nil, err
	}
	decoded, err := decodeViralPayload(rawPayload)
	if err != nil {
		return nil, nil, nil, err
	}
	if strings.TrimSpace(paramsStr) != "" {
		v.CanonicalParams = json.RawMessage(paramsStr)
	}
	v.Payload = json.RawMessage(decoded)
	v.Fresh = isCacheFresh(v.ExpiresAt, now)

	// Extract previous version's item keys only when requested (includeDiff=true).
	var prevKeys []string
	if includeDiff && targetIdx+1 < len(versions) {
		prevID := versions[targetIdx+1].ID
		var prevRaw []byte
		if err := d.sql.QueryRow(`SELECT payload FROM viral_archive_versions WHERE id = ?`, prevID).Scan(&prevRaw); err == nil && len(prevRaw) > 0 {
			if prevDec, derr := decodeViralPayload(prevRaw); derr == nil && len(prevDec) > 0 {
				prevKeys = extractViralPayloadItemKeys(string(prevDec))
			}
		}
	}
	return &v, versions, prevKeys, nil
}

func extractViralPayloadItemKeys(rawPayload string) []string {
	var parsed struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal([]byte(rawPayload), &parsed); err != nil {
		return nil
	}
	seen := map[string]struct{}{}
	out := make([]string, 0, len(parsed.Items))
	for _, it := range parsed.Items {
		k := viralItemFingerprint(it)
		if k == "" {
			continue
		}
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, k)
	}
	return out
}

func viralItemFingerprint(it map[string]any) string {
	str := func(keys ...string) string {
		for _, k := range keys {
			if v, ok := it[k]; ok && v != nil {
				s := strings.TrimSpace(fmt.Sprint(v))
				if s != "" && s != "<nil>" {
					return s
				}
			}
		}
		return ""
	}
	if u := str("sourceUrl", "url", "articleUrl", "link"); u != "" {
		return "u:" + strings.ToLower(u)
	}
	if id := str("id", "workUuid", "noteId", "videoId", "awemeId"); id != "" {
		return "id:" + strings.ToLower(id)
	}
	if t := str("title", "name"); t != "" {
		return "t:" + strings.ToLower(t)
	}
	return ""
}

// SetViralArchivePinned updates pin status and syncs from_pinned in viral_archive_posts in one tx.
func (d *DB) SetViralArchivePinned(cacheKey string, pinned bool) error {
	if d == nil || d.sql == nil || strings.TrimSpace(cacheKey) == "" {
		return nil
	}
	ck := strings.TrimSpace(cacheKey)
	d.mu.Lock()
	defer d.mu.Unlock()

	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if !pinned {
		if _, err := tx.Exec(`DELETE FROM viral_archive_pins WHERE cache_key = ?`, ck); err != nil {
			return err
		}
	} else {
		if _, err := tx.Exec(`
			INSERT INTO viral_archive_pins(cache_key, pinned_at) VALUES(?, ?)
			ON CONFLICT(cache_key) DO UPDATE SET pinned_at = excluded.pinned_at`,
			ck, time.Now().UTC().Format(time.RFC3339),
		); err != nil {
			return err
		}
	}
	if err := syncPostsPinnedForCacheKeyTx(tx, ck); err != nil {
		return err
	}
	return tx.Commit()
}

// SetViralArchivePin is an alias for SetViralArchivePinned.
func (d *DB) SetViralArchivePin(cacheKey string, pinned bool) error {
	return d.SetViralArchivePinned(cacheKey, pinned)
}

// DeleteViralArchive removes a single version or an entire local cache_key (never affects cloud 180d snapshots).
func (d *DB) DeleteViralArchive(cacheKey, versionID string) (int64, error) {
	if d == nil || d.sql == nil {
		return 0, nil
	}
	ck := strings.TrimSpace(cacheKey)
	vid := strings.TrimSpace(versionID)
	if ck == "" {
		return 0, nil
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	tx, err := d.sql.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	if vid != "" {
		var exists int
		_ = tx.QueryRow(`SELECT COUNT(*) FROM viral_archive_versions WHERE cache_key = ? AND id = ?`, ck, vid).Scan(&exists)
		if exists == 0 {
			return 0, tx.Commit()
		}
		if err := deleteVersionsAndPostsTx(tx, []string{vid}); err != nil {
			return 0, err
		}
		if err := syncLatestRankCacheRowTx(tx, ck); err != nil {
			return 0, err
		}
		var rem int
		_ = tx.QueryRow(`SELECT COUNT(*) FROM viral_archive_versions WHERE cache_key = ?`, ck).Scan(&rem)
		if rem == 0 {
			_, _ = tx.Exec(`DELETE FROM viral_archive_pins WHERE cache_key = ?`, ck)
		}
		if err := tx.Commit(); err != nil {
			return 0, err
		}
		return int64(exists), nil
	}

	var verIDs []string
	if rows, qerr := tx.Query(`SELECT id FROM viral_archive_versions WHERE cache_key = ?`, ck); qerr == nil {
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil && id != "" {
				verIDs = append(verIDs, id)
			}
		}
		rows.Close()
	}
	n := int64(len(verIDs))
	if len(verIDs) > 0 {
		if err := deleteVersionsAndPostsTx(tx, verIDs); err != nil {
			return 0, err
		}
	}
	res2, err := tx.Exec(`DELETE FROM viral_rank_cache WHERE cache_key = ?`, ck)
	if err != nil {
		return 0, err
	}
	if n == 0 && res2 != nil {
		n, _ = res2.RowsAffected()
	}
	_, _ = tx.Exec(`DELETE FROM viral_archive_pins WHERE cache_key = ?`, ck)
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return n, nil
}

// SearchViralArchiveItems searches local 180-day archived posts matching all tokens in q (zero cloud cost).
// Uses FTS5-backed viral_archive_posts when available, falling back to legacy snapshot scan if needed (#930).
func (d *DB) SearchViralArchiveItems(q string, limit int) ([]ViralArchiveSearchHit, error) {
	if d == nil || d.sql == nil {
		return nil, nil
	}
	qTrim := strings.TrimSpace(q)
	tokens := strings.Fields(strings.ToLower(qTrim))
	if len(tokens) == 0 {
		return []ViralArchiveSearchHit{}, nil
	}
	if limit <= 0 || limit > 200 {
		limit = 80
	}

	// Fast path: query the normalized FTS5 post pool when populated.
	var postCount int
	_ = d.sql.QueryRow(`SELECT COUNT(*) FROM viral_archive_posts`).Scan(&postCount)
	if postCount > 0 {
		postRes, err := d.QueryViralArchivePosts(ViralArchivePostQuery{
			Query:  qTrim,
			Sort:   "latest",
			Offset: 0,
			Limit:  limit,
		})
		if err == nil {
			if len(postRes.Items) == 0 && !postRes.BackfillReady {
				// Fall through to legacy scan while backfill is still in progress.
			} else {
				// Batch-fetch scope and rank_date from viral_rank_cache for matched cache_keys.
				scopeByKey := map[string][2]string{}
				keySet := make([]string, 0, len(postRes.Items))
				seenKeys := map[string]struct{}{}
				for _, p := range postRes.Items {
					if p.LatestCacheKey != "" {
						if _, dup := seenKeys[p.LatestCacheKey]; !dup {
							seenKeys[p.LatestCacheKey] = struct{}{}
							keySet = append(keySet, p.LatestCacheKey)
						}
					}
				}
				if len(keySet) > 0 {
					ph := make([]string, len(keySet))
					args := make([]any, len(keySet))
					for i, k := range keySet {
						ph[i] = "?"
						args[i] = k
					}
					if rows, qerr := d.sql.Query(`SELECT cache_key, scope, rank_date FROM viral_rank_cache WHERE cache_key IN (`+strings.Join(ph, ",")+`)`, args...); qerr == nil {
						for rows.Next() {
							var ck, sc, rd string
							if rows.Scan(&ck, &sc, &rd) == nil {
								scopeByKey[ck] = [2]string{sc, rd}
							}
						}
						rows.Close()
					}
				}
				hits := make([]ViralArchiveSearchHit, 0, len(postRes.Items))
				for _, p := range postRes.Items {
					meta := scopeByKey[p.LatestCacheKey]
					hits = append(hits, ViralArchiveSearchHit{
						CacheKey:     p.LatestCacheKey,
						Action:       p.LatestAction,
						Category:     p.SourceCategory,
						ArchiveLabel: p.LatestLabel,
						Scope:        meta[0],
						RankDate:     meta[1],
						FetchedAt:    p.LastSeenAt,
						Item:         p.Item,
					})
				}
				return hits, nil
			}
		}
	}

	// Fallback: decode latest snapshot payloads directly (e.g. before legacy backfill completes).
	cutoff := time.Now().UTC().Add(-viralRankCacheMaxAge).Format(time.RFC3339)
	rows, err := d.sql.Query(`
		SELECT c.cache_key, c.action, c.scope, c.rank_date, c.payload, c.latest_version_id, c.fetched_at,
		       COALESCE((SELECT v.label FROM viral_archive_versions v WHERE v.cache_key = c.cache_key ORDER BY v.fetched_at DESC LIMIT 1), '') AS label
		FROM viral_rank_cache c
		WHERE c.fetched_at >= ? OR c.cache_key IN (SELECT cache_key FROM viral_archive_pins)
		ORDER BY c.fetched_at DESC
		LIMIT 1000`, cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	seen := map[string]struct{}{}
	hits := make([]ViralArchiveSearchHit, 0, min(limit, 32))
	for rows.Next() {
		var ck, act, scope, rankDate, latestVerID, fetchedAt, label string
		var rawPayload []byte
		if err := rows.Scan(&ck, &act, &scope, &rankDate, &rawPayload, &latestVerID, &fetchedAt, &label); err != nil {
			continue
		}
		if len(rawPayload) == 0 {
			if latestVerID != "" {
				_ = d.sql.QueryRow(`SELECT payload FROM viral_archive_versions WHERE id = ?`, latestVerID).Scan(&rawPayload)
			}
			if len(rawPayload) == 0 {
				_ = d.sql.QueryRow(`SELECT payload FROM viral_archive_versions WHERE cache_key = ? ORDER BY fetched_at DESC, id DESC LIMIT 1`, ck).Scan(&rawPayload)
			}
		}
		decoded, derr := decodeViralPayload(rawPayload)
		if derr != nil || len(decoded) == 0 {
			continue
		}
		payloadStr := string(decoded)
		lowRaw := strings.ToLower(payloadStr)
		coarseOK := true
		for _, tok := range tokens {
			if !strings.Contains(lowRaw, tok) {
				coarseOK = false
				break
			}
		}
		if !coarseOK {
			continue
		}
		var parsed struct {
			Items []json.RawMessage `json:"items"`
		}
		if err := json.Unmarshal(decoded, &parsed); err != nil {
			continue
		}
		for _, rawIt := range parsed.Items {
			var obj map[string]any
			if err := json.Unmarshal(rawIt, &obj); err != nil {
				continue
			}
			hay := strings.ToLower(strings.Join([]string{
				fmt.Sprint(obj["title"]),
				fmt.Sprint(obj["summary"]),
				fmt.Sprint(obj["authorName"]),
				fmt.Sprint(obj["author"]),
				fmt.Sprint(obj["nickname"]),
				fmt.Sprint(obj["accountName"]),
				fmt.Sprint(obj["tags"]),
			}, " "))
			matched := true
			for _, tok := range tokens {
				if !strings.Contains(hay, tok) {
					matched = false
					break
				}
			}
			if !matched {
				continue
			}
			fp := viralItemFingerprint(obj)
			if fp != "" {
				if _, dup := seen[fp]; dup {
					continue
				}
				seen[fp] = struct{}{}
			}
			hits = append(hits, ViralArchiveSearchHit{
				CacheKey:     ck,
				Action:       act,
				Category:     classifyArchiveAction(act),
				ArchiveLabel: label,
				Scope:        scope,
				RankDate:     rankDate,
				FetchedAt:    fetchedAt,
				Item:         rawIt,
			})
			if len(hits) >= limit {
				return hits, nil
			}
		}
	}
	return hits, nil
}

func (d *DB) PruneViralRankCache(maxRows int, maxAge time.Duration) error {
	if d == nil || d.sql == nil {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if err := pruneViralRankCacheTx(tx, maxRows, maxAge); err != nil {
		return err
	}
	return tx.Commit()
}

func pruneViralRankCacheTx(tx *sql.Tx, maxRows int, maxAge time.Duration) error {
	var expiredVerIDs []string
	affectedCacheKeys := map[string]struct{}{}

	if maxAge > 0 {
		cutoff := time.Now().UTC().Add(-maxAge).Format(time.RFC3339)
		if rows, err := tx.Query(`
			SELECT id, cache_key FROM viral_archive_versions
			WHERE fetched_at < ?
			  AND cache_key NOT IN (SELECT cache_key FROM viral_archive_pins)`, cutoff); err == nil {
			for rows.Next() {
				var id, ck string
				if rows.Scan(&id, &ck) == nil && id != "" {
					expiredVerIDs = append(expiredVerIDs, id)
					affectedCacheKeys[ck] = struct{}{}
				}
			}
			rows.Close()
		}
		if len(expiredVerIDs) > 0 {
			if err := deleteVersionsAndPostsTx(tx, expiredVerIDs); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`
			DELETE FROM viral_rank_cache
			WHERE fetched_at < ?
			  AND cache_key NOT IN (SELECT cache_key FROM viral_archive_pins)`, cutoff); err != nil {
			return err
		}
	}

	if maxRows > 0 {
		// Preserve pinned cache_keys first when enforcing maxRows cap.
		if _, err := tx.Exec(`
			DELETE FROM viral_rank_cache
			WHERE cache_key NOT IN (SELECT cache_key FROM viral_archive_pins)
			  AND cache_key NOT IN (
				SELECT cache_key FROM viral_rank_cache ORDER BY fetched_at DESC LIMIT ?
			  )`, maxRows); err != nil {
			return err
		}
		var capEvictedIDs []string
		if rows, err := tx.Query(`
			SELECT id FROM viral_archive_versions
			WHERE cache_key NOT IN (SELECT cache_key FROM viral_rank_cache)
			  AND cache_key NOT IN (SELECT cache_key FROM viral_archive_pins)`); err == nil {
			for rows.Next() {
				var id string
				if rows.Scan(&id) == nil && id != "" {
					capEvictedIDs = append(capEvictedIDs, id)
				}
			}
			rows.Close()
		}
		if len(capEvictedIDs) > 0 {
			if err := deleteVersionsAndPostsTx(tx, capEvictedIDs); err != nil {
				return err
			}
		}
	}

	// Re-sync viral_rank_cache for any cache_key that lost some (not all) versions to age prune.
	for ck := range affectedCacheKeys {
		_ = syncLatestRankCacheRowTx(tx, ck)
	}

	// Clean up orphan pin entries whose cache_key has no remaining version (#930).
	if _, err := tx.Exec(`
		DELETE FROM viral_archive_pins
		WHERE cache_key NOT IN (SELECT DISTINCT cache_key FROM viral_archive_versions)`); err != nil {
		return err
	}
	return nil
}

func (d *DB) ClearViralRankCache(action string) (int64, error) {
	if d == nil || d.sql == nil {
		return 0, nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	tx, err := d.sql.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	var res sql.Result
	if a := strings.TrimSpace(action); a != "" {
		var verIDs []string
		if rows, qerr := tx.Query(`SELECT id FROM viral_archive_versions WHERE action = ?`, a); qerr == nil {
			for rows.Next() {
				var id string
				if rows.Scan(&id) == nil && id != "" {
					verIDs = append(verIDs, id)
				}
			}
			rows.Close()
		}
		if len(verIDs) > 0 {
			if err := deleteVersionsAndPostsTx(tx, verIDs); err != nil {
				return 0, err
			}
		}
		res, err = tx.Exec(`DELETE FROM viral_rank_cache WHERE action = ?`, a)
		if err != nil {
			return 0, err
		}
		_, _ = tx.Exec(`DELETE FROM viral_archive_pins WHERE cache_key NOT IN (SELECT DISTINCT cache_key FROM viral_archive_versions)`)
	} else {
		_, _ = tx.Exec(`DELETE FROM viral_archive_version_posts`)
		_, _ = tx.Exec(`DELETE FROM viral_archive_posts_fts`)
		_, _ = tx.Exec(`DELETE FROM viral_archive_posts`)
		_, _ = tx.Exec(`DELETE FROM viral_archive_versions`)
		_, _ = tx.Exec(`DELETE FROM viral_archive_pins`)
		res, err = tx.Exec(`DELETE FROM viral_rank_cache`)
		if err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// sortArchiveMonthFacets sorts YYYY-MM facets newest first (used by merged cloud+local handler).
func SortArchiveMonthFacets(m map[string]int) []ViralArchiveMonthFacet {
	out := make([]ViralArchiveMonthFacet, 0, len(m))
	for month, cnt := range m {
		if month == "" || cnt <= 0 {
			continue
		}
		out = append(out, ViralArchiveMonthFacet{Month: month, Count: cnt})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Month > out[j].Month
	})
	return out
}
