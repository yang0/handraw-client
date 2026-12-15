package store

import (
	"database/sql"
	"encoding/json"
	"strings"
	"time"
)

const (
	viralRankCacheMaxRows = 200
	viralRankCacheMaxAge  = 30 * 24 * time.Hour
)

// ViralRankCacheEntry persists a previously unlocked Hot Rankings snapshot
// locally so switching categories/dates or restarting the app opens instantly
// without re-fetching from the cloud (#555).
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
	CacheKey  string `json:"cacheKey"`
	Action    string `json:"action"`
	Scope     string `json:"scope"`
	RankDate  string `json:"rankDate"`
	ItemCount int    `json:"itemCount"`
	FetchedAt string `json:"fetchedAt"`
	ExpiresAt string `json:"expiresAt"`
	Fresh     bool   `json:"fresh"`
}

func isCacheFresh(expiresAt string, now time.Time) bool {
	if strings.TrimSpace(expiresAt) == "" {
		return false
	}
	t, err := time.Parse(time.RFC3339, expiresAt)
	if err != nil {
		t, err = time.Parse(time.RFC3339Nano, expiresAt)
		if err != nil {
			return false
		}
	}
	return now.Before(t)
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

func (d *DB) PutViralRankCache(e ViralRankCacheEntry) error {
	if d == nil || d.sql == nil || strings.TrimSpace(e.CacheKey) == "" || len(e.Payload) == 0 {
		return nil
	}
	now := time.Now().UTC()
	if strings.TrimSpace(e.FetchedAt) == "" {
		e.FetchedAt = now.Format(time.RFC3339)
	}
	if strings.TrimSpace(e.ExpiresAt) == "" {
		e.ExpiresAt = now.Add(12 * time.Hour).Format(time.RFC3339)
	}
	_, err := d.sql.Exec(`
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
		strings.TrimSpace(e.CacheKey),
		strings.TrimSpace(e.Action),
		strings.TrimSpace(e.Scope),
		strings.TrimSpace(e.RankDate),
		string(e.Payload),
		e.ItemCount,
		e.FetchedAt,
		e.ExpiresAt,
	)
	if err != nil {
		return err
	}
	_ = d.PruneViralRankCache(viralRankCacheMaxRows, viralRankCacheMaxAge)
	return nil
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
		where = append(where, "action = ?")
		args = append(args, a)
	}
	if dt := strings.TrimSpace(rankDate); dt != "" {
		where = append(where, "rank_date = ?")
		args = append(args, dt)
	}
	q := `SELECT cache_key, action, scope, rank_date, item_count, fetched_at, expires_at FROM viral_rank_cache`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY fetched_at DESC LIMIT 200"
	rows, err := d.sql.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	now := time.Now().UTC()
	out := make([]ViralRankCacheMeta, 0)
	for rows.Next() {
		var m ViralRankCacheMeta
		if err := rows.Scan(&m.CacheKey, &m.Action, &m.Scope, &m.RankDate, &m.ItemCount, &m.FetchedAt, &m.ExpiresAt); err != nil {
			continue
		}
		m.Fresh = isCacheFresh(m.ExpiresAt, now)
		out = append(out, m)
	}
	return out, nil
}

func (d *DB) PruneViralRankCache(maxRows int, maxAge time.Duration) error {
	if d == nil || d.sql == nil {
		return nil
	}
	if maxAge > 0 {
		cutoff := time.Now().UTC().Add(-maxAge).Format(time.RFC3339)
		_, _ = d.sql.Exec(`DELETE FROM viral_rank_cache WHERE fetched_at < ?`, cutoff)
	}
	if maxRows > 0 {
		_, _ = d.sql.Exec(`
			DELETE FROM viral_rank_cache
			WHERE cache_key NOT IN (
				SELECT cache_key FROM viral_rank_cache ORDER BY fetched_at DESC LIMIT ?
			)`, maxRows)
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
		res, err = d.sql.Exec(`DELETE FROM viral_rank_cache WHERE action = ?`, a)
	} else {
		res, err = d.sql.Exec(`DELETE FROM viral_rank_cache`)
	}
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}
