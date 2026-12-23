package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

const (
	viralRankCacheMaxRows         = 2000
	viralRankCacheMaxAge          = 180 * 24 * time.Hour
	viralArchiveMaxVersionsPerKey = 10
)

// ViralRankCacheEntry persists a previously unlocked Hot Rankings / Topic Search
// snapshot locally so switching categories/dates or restarting the app opens
// instantly without re-fetching from the cloud (#555, #834).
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

// ViralArchiveVersionMeta is lightweight metadata for multi-version dropdown switching.
type ViralArchiveVersionMeta struct {
	ID         string `json:"id"`
	SnapshotID string `json:"snapshotId,omitempty"`
	RequestID  string `json:"requestId,omitempty"`
	ItemCount  int    `json:"itemCount"`
	FetchedAt  string `json:"fetchedAt"`
	ExpiresAt  string `json:"expiresAt"`
	Fresh      bool   `json:"fresh"`
}

// ViralArchiveEntry represents one grouped cache_key in the 180-day Archive Center.
type ViralArchiveEntry struct {
	CacheKey         string                    `json:"cacheKey"`
	Action           string                    `json:"action"`
	Label            string                    `json:"label"`
	Category         string                    `json:"category"` // rank | topic | monitor
	Scope            string                    `json:"scope"`
	RankDate         string                    `json:"rankDate"`
	CanonicalParams  json.RawMessage           `json:"canonicalParams,omitempty"`
	LatestVersionID  string                    `json:"latestVersionId"`
	LatestSnapshotID string                    `json:"latestSnapshotId,omitempty"`
	LatestRequestID  string                    `json:"latestRequestId,omitempty"`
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
	var e ViralRankCacheEntry
	var payload string
	err := d.sql.QueryRow(`
		SELECT cache_key, action, scope, rank_date, payload, item_count, fetched_at, expires_at
		FROM viral_rank_cache
		WHERE cache_key = ?`, strings.TrimSpace(cacheKey)).Scan(
		&e.CacheKey, &e.Action, &e.Scope, &e.RankDate, &payload, &e.ItemCount, &e.FetchedAt, &e.ExpiresAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	e.Payload = json.RawMessage(payload)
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

// PutViralArchiveVersion inserts or deduplicates a snapshot version and keeps viral_rank_cache synced
// with the newest fetched version for cache_key (#834).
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

	// Deduplicate by (cache_key, snapshot_id) or near-identical timestamp when snapshot_id is absent.
	verID := strings.TrimSpace(v.ID)
	if sid != "" {
		var existingID string
		if err := d.sql.QueryRow(`SELECT id FROM viral_archive_versions WHERE cache_key = ? AND snapshot_id = ? LIMIT 1`, ck, sid).Scan(&existingID); err == nil && existingID != "" {
			verID = existingID
		}
	} else {
		var existingID, existingFetched string
		var existingCnt int
		if err := d.sql.QueryRow(`SELECT id, fetched_at, item_count FROM viral_archive_versions WHERE cache_key = ? ORDER BY fetched_at DESC LIMIT 1`, ck).Scan(&existingID, &existingFetched, &existingCnt); err == nil && existingID != "" {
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

	_, err = d.sql.Exec(`
		INSERT INTO viral_archive_versions(
			id, cache_key, snapshot_id, request_id, action, label, scope, rank_date,
			canonical_params, payload, item_count, fetched_at, expires_at
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			snapshot_id = CASE WHEN excluded.snapshot_id <> '' THEN excluded.snapshot_id ELSE viral_archive_versions.snapshot_id END,
			request_id = CASE WHEN excluded.request_id <> '' THEN excluded.request_id ELSE viral_archive_versions.request_id END,
			action = excluded.action,
			label = CASE WHEN excluded.label <> '' THEN excluded.label ELSE viral_archive_versions.label END,
			scope = CASE WHEN excluded.scope <> '' THEN excluded.scope ELSE viral_archive_versions.scope END,
			rank_date = CASE WHEN excluded.rank_date <> '' THEN excluded.rank_date ELSE viral_archive_versions.rank_date END,
			canonical_params = CASE WHEN excluded.canonical_params <> '{}' THEN excluded.canonical_params ELSE viral_archive_versions.canonical_params END,
			payload = excluded.payload,
			item_count = excluded.item_count,
			fetched_at = excluded.fetched_at,
			expires_at = excluded.expires_at`,
		verID, ck, sid, rid, act, label, scope, rankDate, paramsStr, string(v.Payload), v.ItemCount, v.FetchedAt, v.ExpiresAt,
	)
	if err != nil {
		return err
	}

	// Keep only the newest N versions per cache_key.
	_, _ = d.sql.Exec(`
		DELETE FROM viral_archive_versions
		WHERE cache_key = ?
		  AND id NOT IN (
			SELECT id FROM viral_archive_versions
			WHERE cache_key = ?
			ORDER BY fetched_at DESC, id DESC
			LIMIT ?
		  )`, ck, ck, viralArchiveMaxVersionsPerKey)

	// Sync viral_rank_cache with the newest version for this cache_key so older replays never regress latest cache.
	if err := d.syncLatestRankCacheRow(ck); err != nil {
		return err
	}
	_ = d.PruneViralRankCache(viralRankCacheMaxRows, viralRankCacheMaxAge)
	return nil
}

func (d *DB) syncLatestRankCacheRow(cacheKey string) error {
	var action, scope, rankDate, payload, fetchedAt, expiresAt string
	var itemCount int
	err := d.sql.QueryRow(`
		SELECT action, scope, rank_date, payload, item_count, fetched_at, expires_at
		FROM viral_archive_versions
		WHERE cache_key = ?
		ORDER BY fetched_at DESC, id DESC
		LIMIT 1`, cacheKey).Scan(&action, &scope, &rankDate, &payload, &itemCount, &fetchedAt, &expiresAt)
	if err == sql.ErrNoRows {
		_, _ = d.sql.Exec(`DELETE FROM viral_rank_cache WHERE cache_key = ?`, cacheKey)
		return nil
	}
	if err != nil {
		return err
	}
	_, err = d.sql.Exec(`
		INSERT INTO viral_rank_cache(cache_key, action, scope, rank_date, payload, item_count, fetched_at, expires_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(cache_key) DO UPDATE SET
			action = excluded.action,
			scope = excluded.scope,
			rank_date = excluded.rank_date,
			payload = excluded.payload,
			item_count = excluded.item_count,
			fetched_at = excluded.fetched_at,
			expires_at = excluded.expires_at`,
		cacheKey, action, scope, rankDate, payload, itemCount, fetchedAt, expiresAt,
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

// ListViralArchiveEntries returns grouped 180-day local archive entries sorted by pinned then newest fetchedAt.
func (d *DB) ListViralArchiveEntries(category, q string, limit int) ([]ViralArchiveEntry, int64, error) {
	if d == nil || d.sql == nil {
		return nil, 0, nil
	}
	if limit <= 0 || limit > 2000 {
		limit = 500
	}
	catFilter := strings.ToLower(strings.TrimSpace(category))
	qLow := strings.ToLower(strings.TrimSpace(q))
	now := time.Now().UTC()
	cutoff := now.Add(-viralRankCacheMaxAge).Format(time.RFC3339)

	pins := map[string]string{}
	if prows, err := d.sql.Query(`SELECT cache_key, pinned_at FROM viral_archive_pins`); err == nil {
		for prows.Next() {
			var ck, pat string
			if prows.Scan(&ck, &pat) == nil {
				pins[ck] = pat
			}
		}
		prows.Close()
	}

	rows, err := d.sql.Query(`
		SELECT id, cache_key, snapshot_id, request_id, action, label, scope, rank_date,
		       canonical_params, LENGTH(payload), item_count, fetched_at, expires_at
		FROM viral_archive_versions
		WHERE fetched_at >= ?
		ORDER BY fetched_at DESC, id DESC`, cutoff)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	grouped := map[string]*ViralArchiveEntry{}
	var totalBytes int64
	for rows.Next() {
		var (
			id, ck, sid, rid, act, label, scope, rankDate, paramsStr, fetchedAt, expiresAt string
			payloadBytes                                                                   int64
			itemCount                                                                      int
		)
		if err := rows.Scan(&id, &ck, &sid, &rid, &act, &label, &scope, &rankDate, &paramsStr, &payloadBytes, &itemCount, &fetchedAt, &expiresAt); err != nil {
			continue
		}
		totalBytes += payloadBytes
		fresh := isCacheFresh(expiresAt, now)
		ent, exists := grouped[ck]
		if !exists {
			pinnedAt, pinned := pins[ck]
			if strings.TrimSpace(paramsStr) == "" {
				paramsStr = "{}"
			}
			ent = &ViralArchiveEntry{
				CacheKey:         ck,
				Action:           act,
				Label:            label,
				Category:         classifyArchiveAction(act),
				Scope:            scope,
				RankDate:         rankDate,
				CanonicalParams:  json.RawMessage(paramsStr),
				LatestVersionID:  id,
				LatestSnapshotID: sid,
				LatestRequestID:  rid,
				ItemCount:        itemCount,
				FetchedAt:        fetchedAt,
				ExpiresAt:        expiresAt,
				Fresh:            fresh,
				Pinned:           pinned,
				PinnedAt:         pinnedAt,
				Source:           "local",
			}
			grouped[ck] = ent
		}
		ent.StorageBytes += payloadBytes
		ent.VersionCount++
		if len(ent.Versions) < viralArchiveMaxVersionsPerKey {
			ent.Versions = append(ent.Versions, ViralArchiveVersionMeta{
				ID:         id,
				SnapshotID: sid,
				RequestID:  rid,
				ItemCount:  itemCount,
				FetchedAt:  fetchedAt,
				ExpiresAt:  expiresAt,
				Fresh:      fresh,
			})
		}
	}

	out := make([]ViralArchiveEntry, 0, len(grouped))
	for _, ent := range grouped {
		if (catFilter == "rank" || catFilter == "topic" || catFilter == "monitor") && ent.Category != catFilter {
			continue
		}
		if qLow != "" {
			hay := strings.ToLower(strings.Join([]string{
				ent.Label, ent.Scope, ent.RankDate, ent.Action, string(ent.CanonicalParams),
			}, " "))
			if !strings.Contains(hay, qLow) {
				continue
			}
		}
		out = append(out, *ent)
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Pinned != out[j].Pinned {
			return out[i].Pinned
		}
		if out[i].Pinned && out[i].PinnedAt != out[j].PinnedAt {
			return out[i].PinnedAt > out[j].PinnedAt
		}
		if out[i].FetchedAt != out[j].FetchedAt {
			return out[i].FetchedAt > out[j].FetchedAt
		}
		return out[i].CacheKey < out[j].CacheKey
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, totalBytes, nil
}

// GetViralArchiveVersion returns the specified (or latest) version payload, all version metadata
// for cache_key, and the item keys of the immediately older version for "🆕 新上榜" diff badges.
func (d *DB) GetViralArchiveVersion(cacheKey, versionID string) (*ViralArchiveVersion, []ViralArchiveVersionMeta, []string, error) {
	if d == nil || d.sql == nil || strings.TrimSpace(cacheKey) == "" {
		return nil, nil, nil, nil
	}
	ck := strings.TrimSpace(cacheKey)
	vid := strings.TrimSpace(versionID)
	now := time.Now().UTC()

	rows, err := d.sql.Query(`
		SELECT id, snapshot_id, request_id, item_count, fetched_at, expires_at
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
		if err := rows.Scan(&m.ID, &m.SnapshotID, &m.RequestID, &m.ItemCount, &m.FetchedAt, &m.ExpiresAt); err == nil {
			m.Fresh = isCacheFresh(m.ExpiresAt, now)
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
			ItemCount: v.ItemCount,
			FetchedAt: v.FetchedAt,
			ExpiresAt: v.ExpiresAt,
			Fresh:     v.Fresh,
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
	var paramsStr, payloadStr string
	err = d.sql.QueryRow(`
		SELECT id, cache_key, snapshot_id, request_id, action, label, scope, rank_date,
		       canonical_params, payload, item_count, fetched_at, expires_at
		FROM viral_archive_versions
		WHERE id = ?`, targetID).Scan(
		&v.ID, &v.CacheKey, &v.SnapshotID, &v.RequestID, &v.Action, &v.Label, &v.Scope, &v.RankDate,
		&paramsStr, &payloadStr, &v.ItemCount, &v.FetchedAt, &v.ExpiresAt,
	)
	if err == sql.ErrNoRows {
		return nil, versions, nil, nil
	}
	if err != nil {
		return nil, nil, nil, err
	}
	if strings.TrimSpace(paramsStr) != "" {
		v.CanonicalParams = json.RawMessage(paramsStr)
	}
	v.Payload = json.RawMessage(payloadStr)
	v.Fresh = isCacheFresh(v.ExpiresAt, now)

	// Extract previous version's item keys for pure-local "new on list" highlighting.
	var prevKeys []string
	if targetIdx+1 < len(versions) {
		prevID := versions[targetIdx+1].ID
		var prevPayload string
		if err := d.sql.QueryRow(`SELECT payload FROM viral_archive_versions WHERE id = ?`, prevID).Scan(&prevPayload); err == nil && prevPayload != "" {
			prevKeys = extractViralPayloadItemKeys(prevPayload)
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
	if t := str("title"); t != "" {
		return "t:" + strings.ToLower(t)
	}
	return ""
}

func (d *DB) SetViralArchivePinned(cacheKey string, pinned bool) error {
	if d == nil || d.sql == nil || strings.TrimSpace(cacheKey) == "" {
		return nil
	}
	ck := strings.TrimSpace(cacheKey)
	if !pinned {
		_, err := d.sql.Exec(`DELETE FROM viral_archive_pins WHERE cache_key = ?`, ck)
		return err
	}
	_, err := d.sql.Exec(`
		INSERT INTO viral_archive_pins(cache_key, pinned_at) VALUES(?, ?)
		ON CONFLICT(cache_key) DO UPDATE SET pinned_at = excluded.pinned_at`,
		ck, time.Now().UTC().Format(time.RFC3339),
	)
	return err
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
	if vid != "" {
		res, err := d.sql.Exec(`DELETE FROM viral_archive_versions WHERE cache_key = ? AND id = ?`, ck, vid)
		if err != nil {
			return 0, err
		}
		n, _ := res.RowsAffected()
		_ = d.syncLatestRankCacheRow(ck)
		var rem int
		_ = d.sql.QueryRow(`SELECT COUNT(*) FROM viral_archive_versions WHERE cache_key = ?`, ck).Scan(&rem)
		if rem == 0 {
			_, _ = d.sql.Exec(`DELETE FROM viral_archive_pins WHERE cache_key = ?`, ck)
		}
		return n, nil
	}
	res, err := d.sql.Exec(`DELETE FROM viral_archive_versions WHERE cache_key = ?`, ck)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	res2, _ := d.sql.Exec(`DELETE FROM viral_rank_cache WHERE cache_key = ?`, ck)
	if n == 0 && res2 != nil {
		n, _ = res2.RowsAffected()
	}
	_, _ = d.sql.Exec(`DELETE FROM viral_archive_pins WHERE cache_key = ?`, ck)
	return n, nil
}

// SearchViralArchiveItems scans local 180-day latest snapshots for posts matching all tokens in q (zero cloud cost).
func (d *DB) SearchViralArchiveItems(q string, limit int) ([]ViralArchiveSearchHit, error) {
	if d == nil || d.sql == nil {
		return nil, nil
	}
	tokens := strings.Fields(strings.ToLower(strings.TrimSpace(q)))
	if len(tokens) == 0 {
		return []ViralArchiveSearchHit{}, nil
	}
	if limit <= 0 || limit > 200 {
		limit = 80
	}
	cutoff := time.Now().UTC().Add(-viralRankCacheMaxAge).Format(time.RFC3339)

	// Scan the latest snapshot of each cache_key in viral_rank_cache joined with optional label.
	rows, err := d.sql.Query(`
		SELECT c.cache_key, c.action, c.scope, c.rank_date, c.payload, c.fetched_at,
		       COALESCE((SELECT v.label FROM viral_archive_versions v WHERE v.cache_key = c.cache_key ORDER BY v.fetched_at DESC LIMIT 1), '') AS label
		FROM viral_rank_cache c
		WHERE c.fetched_at >= ?
		ORDER BY c.fetched_at DESC
		LIMIT 1000`, cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	seen := map[string]struct{}{}
	hits := make([]ViralArchiveSearchHit, 0, min(limit, 32))
	for rows.Next() {
		var ck, act, scope, rankDate, payloadStr, fetchedAt, label string
		if err := rows.Scan(&ck, &act, &scope, &rankDate, &payloadStr, &fetchedAt, &label); err != nil {
			continue
		}
		// Fast coarse substring pre-filter on raw JSON before full unmarshal.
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
		if err := json.Unmarshal([]byte(payloadStr), &parsed); err != nil {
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
	if maxAge > 0 {
		cutoff := time.Now().UTC().Add(-maxAge).Format(time.RFC3339)
		_, _ = d.sql.Exec(`DELETE FROM viral_archive_versions WHERE fetched_at < ?`, cutoff)
		_, _ = d.sql.Exec(`DELETE FROM viral_rank_cache WHERE fetched_at < ?`, cutoff)
	}
	if maxRows > 0 {
		// Preserve pinned cache_keys first when enforcing maxRows cap.
		_, _ = d.sql.Exec(`
			DELETE FROM viral_rank_cache
			WHERE cache_key NOT IN (SELECT cache_key FROM viral_archive_pins)
			  AND cache_key NOT IN (
				SELECT cache_key FROM viral_rank_cache ORDER BY fetched_at DESC LIMIT ?
			  )`, maxRows)
		_, _ = d.sql.Exec(`
			DELETE FROM viral_archive_versions
			WHERE cache_key NOT IN (SELECT cache_key FROM viral_rank_cache)`)
	}
	return nil
}

func (d *DB) ClearViralRankCache(action string) (int64, error) {
	if d == nil || d.sql == nil {
		return 0, nil
	}
	var res sql.Result
	var err error
	if a := strings.TrimSpace(action); a != "" {
		_, _ = d.sql.Exec(`DELETE FROM viral_archive_versions WHERE action = ?`, a)
		res, err = d.sql.Exec(`DELETE FROM viral_rank_cache WHERE action = ?`, a)
	} else {
		_, _ = d.sql.Exec(`DELETE FROM viral_archive_versions`)
		_, _ = d.sql.Exec(`DELETE FROM viral_archive_pins`)
		res, err = d.sql.Exec(`DELETE FROM viral_rank_cache`)
	}
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}
