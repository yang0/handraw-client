package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Personal Daily Creative Briefing Engine persistence (#929):
// - briefing_item_scores: content-addressed LLM score cache keyed by (item_key, profile_hash)
// - briefing_runs: historical daily briefing snapshots & rendered Markdown
// - briefing_feedback: user thumbs up/down taste anchors
const briefingSchema = `
CREATE TABLE IF NOT EXISTS briefing_item_scores (
  item_key TEXT NOT NULL,
  profile_hash TEXT NOT NULL,
  content_hash TEXT NOT NULL DEFAULT '',
  score REAL NOT NULL DEFAULT 0,
  reason TEXT NOT NULL DEFAULT '',
  summary TEXT NOT NULL DEFAULT '',
  angle TEXT NOT NULL DEFAULT '',
  tags_json TEXT NOT NULL DEFAULT '[]',
  model_used TEXT NOT NULL DEFAULT '',
  scored_at TEXT NOT NULL,
  PRIMARY KEY (item_key, profile_hash)
);
CREATE INDEX IF NOT EXISTS idx_briefing_scores_profile ON briefing_item_scores(profile_hash, scored_at DESC);

CREATE TABLE IF NOT EXISTS briefing_runs (
  id TEXT PRIMARY KEY,
  date_key TEXT NOT NULL,
  profile_id TEXT NOT NULL DEFAULT '',
  editor_id TEXT NOT NULL DEFAULT '',
  window_hours INTEGER NOT NULL DEFAULT 24,
  status TEXT NOT NULL DEFAULT 'done',
  error TEXT NOT NULL DEFAULT '',
  item_count INTEGER NOT NULL DEFAULT 0,
  cluster_count INTEGER NOT NULL DEFAULT 0,
  cached_hits INTEGER NOT NULL DEFAULT 0,
  llm_scored INTEGER NOT NULL DEFAULT 0,
  payload_json TEXT NOT NULL DEFAULT '{}',
  markdown TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_briefing_runs_created ON briefing_runs(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_briefing_runs_date ON briefing_runs(date_key, status);

CREATE TABLE IF NOT EXISTS briefing_feedback (
  id TEXT PRIMARY KEY,
  item_key TEXT NOT NULL,
  title TEXT NOT NULL DEFAULT '',
  platform TEXT NOT NULL DEFAULT '',
  verdict TEXT NOT NULL,
  tags_json TEXT NOT NULL DEFAULT '[]',
  reason TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_briefing_feedback_item ON briefing_feedback(item_key, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_briefing_feedback_created ON briefing_feedback(created_at DESC);
`

// BriefingItemScore stores one cached LLM evaluation for a candidate under a scoring profile hash.
type BriefingItemScore struct {
	ItemKey     string   `json:"itemKey"`
	ProfileHash string   `json:"profileHash"`
	ContentHash string   `json:"contentHash"`
	Score       float64  `json:"score"`
	Reason      string   `json:"reason"`
	Summary     string   `json:"summary"`
	Angle       string   `json:"angle"`
	Tags        []string `json:"tags"`
	ModelUsed   string   `json:"modelUsed"`
	ScoredAt    string   `json:"scoredAt"`
}

// BriefingRunRecord stores one persisted daily briefing run row in SQLite.
type BriefingRunRecord struct {
	ID           string `json:"id"`
	DateKey      string `json:"dateKey"`
	ProfileID    string `json:"profileId"`
	EditorID     string `json:"editorId"`
	WindowHours  int    `json:"windowHours"`
	Status       string `json:"status"`
	Error        string `json:"error"`
	ItemCount    int    `json:"itemCount"`
	ClusterCount int    `json:"clusterCount"`
	CachedHits   int    `json:"cachedHits"`
	LLMScored    int    `json:"llmScored"`
	PayloadJSON  string `json:"payloadJson"`
	Markdown     string `json:"markdown"`
	CreatedAt    string `json:"createdAt"`
}

// BriefingFeedbackRecord stores one user up/down taste feedback row.
type BriefingFeedbackRecord struct {
	ID        string   `json:"id"`
	ItemKey   string   `json:"itemKey"`
	Title     string   `json:"title"`
	Platform  string   `json:"platform"`
	Verdict   string   `json:"verdict"`
	Tags      []string `json:"tags"`
	Reason    string   `json:"reason"`
	CreatedAt string   `json:"createdAt"`
}

func marshalBriefingTags(tags []string) string {
	clean := make([]string, 0, len(tags))
	seen := make(map[string]bool, len(tags))
	for _, t := range tags {
		t = strings.TrimSpace(t)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		clean = append(clean, t)
	}
	b, err := json.Marshal(clean)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func unmarshalBriefingTags(raw string) []string {
	out := []string{}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	var parsed []string
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return out
	}
	for _, t := range parsed {
		if s := strings.TrimSpace(t); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// ---------- briefing_item_scores ----------

func (d *DB) GetBriefingItemScore(itemKey, profileHash string) (*BriefingItemScore, error) {
	if d == nil || d.sql == nil {
		return nil, ErrNotFound
	}
	itemKey = strings.TrimSpace(itemKey)
	profileHash = strings.TrimSpace(profileHash)
	if itemKey == "" || profileHash == "" {
		return nil, ErrNotFound
	}
	var (
		sc       BriefingItemScore
		tagsJSON string
	)
	err := d.sql.QueryRow(`
		SELECT item_key, profile_hash, content_hash, score, reason, summary, angle, tags_json, model_used, scored_at
		FROM briefing_item_scores
		WHERE item_key = ? AND profile_hash = ?
	`, itemKey, profileHash).Scan(
		&sc.ItemKey, &sc.ProfileHash, &sc.ContentHash, &sc.Score,
		&sc.Reason, &sc.Summary, &sc.Angle, &tagsJSON, &sc.ModelUsed, &sc.ScoredAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	sc.Tags = unmarshalBriefingTags(tagsJSON)
	return &sc, nil
}

func (d *DB) GetBriefingItemScoresBatch(profileHash string, itemKeys []string) (map[string]BriefingItemScore, error) {
	out := map[string]BriefingItemScore{}
	if d == nil || d.sql == nil || strings.TrimSpace(profileHash) == "" || len(itemKeys) == 0 {
		return out, nil
	}
	dedup := make([]string, 0, len(itemKeys))
	seen := make(map[string]bool, len(itemKeys))
	for _, k := range itemKeys {
		k = strings.TrimSpace(k)
		if k != "" && !seen[k] {
			seen[k] = true
			dedup = append(dedup, k)
		}
	}
	if len(dedup) == 0 {
		return out, nil
	}
	const chunkSize = 400
	for start := 0; start < len(dedup); start += chunkSize {
		end := start + chunkSize
		if end > len(dedup) {
			end = len(dedup)
		}
		chunk := dedup[start:end]
		placeholders := strings.TrimRight(strings.Repeat("?,", len(chunk)), ",")
		args := make([]any, 0, len(chunk)+1)
		args = append(args, strings.TrimSpace(profileHash))
		for _, k := range chunk {
			args = append(args, k)
		}
		rows, err := d.sql.Query(fmt.Sprintf(`
			SELECT item_key, profile_hash, content_hash, score, reason, summary, angle, tags_json, model_used, scored_at
			FROM briefing_item_scores
			WHERE profile_hash = ? AND item_key IN (%s)
		`, placeholders), args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var (
				sc       BriefingItemScore
				tagsJSON string
			)
			if err := rows.Scan(
				&sc.ItemKey, &sc.ProfileHash, &sc.ContentHash, &sc.Score,
				&sc.Reason, &sc.Summary, &sc.Angle, &tagsJSON, &sc.ModelUsed, &sc.ScoredAt,
			); err != nil {
				rows.Close()
				return nil, err
			}
			sc.Tags = unmarshalBriefingTags(tagsJSON)
			out[sc.ItemKey] = sc
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return out, nil
}

func (d *DB) UpsertBriefingItemScore(sc BriefingItemScore) error {
	return d.UpsertBriefingItemScores([]BriefingItemScore{sc})
}

func (d *DB) UpsertBriefingItemScores(scores []BriefingItemScore) error {
	if d == nil || d.sql == nil || len(scores) == 0 {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	stmt, err := tx.Prepare(`
		INSERT INTO briefing_item_scores
			(item_key, profile_hash, content_hash, score, reason, summary, angle, tags_json, model_used, scored_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(item_key, profile_hash) DO UPDATE SET
			content_hash = excluded.content_hash,
			score = excluded.score,
			reason = excluded.reason,
			summary = excluded.summary,
			angle = excluded.angle,
			tags_json = excluded.tags_json,
			model_used = excluded.model_used,
			scored_at = excluded.scored_at
	`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	defer stmt.Close()
	now := Now()
	for _, sc := range scores {
		itemKey := strings.TrimSpace(sc.ItemKey)
		profileHash := strings.TrimSpace(sc.ProfileHash)
		if itemKey == "" || profileHash == "" {
			continue
		}
		scoredAt := strings.TrimSpace(sc.ScoredAt)
		if scoredAt == "" {
			scoredAt = now
		}
		if _, err := stmt.Exec(
			itemKey,
			profileHash,
			strings.TrimSpace(sc.ContentHash),
			sc.Score,
			sc.Reason,
			sc.Summary,
			sc.Angle,
			marshalBriefingTags(sc.Tags),
			strings.TrimSpace(sc.ModelUsed),
			scoredAt,
		); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

// ---------- briefing_runs ----------

func (d *DB) SaveBriefingRun(rec BriefingRunRecord) error {
	if d == nil || d.sql == nil {
		return errors.New("database unavailable")
	}
	rec.ID = strings.TrimSpace(rec.ID)
	if rec.ID == "" {
		return errors.New("briefing run id is required")
	}
	if strings.TrimSpace(rec.DateKey) == "" {
		rec.DateKey = time.Now().Format("2006-01-02")
	}
	if strings.TrimSpace(rec.Status) == "" {
		rec.Status = "done"
	}
	if strings.TrimSpace(rec.PayloadJSON) == "" {
		rec.PayloadJSON = "{}"
	}
	if strings.TrimSpace(rec.CreatedAt) == "" {
		rec.CreatedAt = Now()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sql.Exec(`
		INSERT INTO briefing_runs
			(id, date_key, profile_id, editor_id, window_hours, status, error, item_count, cluster_count, cached_hits, llm_scored, payload_json, markdown, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			date_key = excluded.date_key,
			profile_id = excluded.profile_id,
			editor_id = excluded.editor_id,
			window_hours = excluded.window_hours,
			status = excluded.status,
			error = excluded.error,
			item_count = excluded.item_count,
			cluster_count = excluded.cluster_count,
			cached_hits = excluded.cached_hits,
			llm_scored = excluded.llm_scored,
			payload_json = excluded.payload_json,
			markdown = excluded.markdown,
			created_at = excluded.created_at
	`,
		rec.ID, rec.DateKey, rec.ProfileID, rec.EditorID, rec.WindowHours,
		rec.Status, rec.Error, rec.ItemCount, rec.ClusterCount, rec.CachedHits,
		rec.LLMScored, rec.PayloadJSON, rec.Markdown, rec.CreatedAt,
	)
	return err
}

func scanBriefingRunRow(scan func(dest ...any) error) (BriefingRunRecord, error) {
	var rec BriefingRunRecord
	err := scan(
		&rec.ID, &rec.DateKey, &rec.ProfileID, &rec.EditorID, &rec.WindowHours,
		&rec.Status, &rec.Error, &rec.ItemCount, &rec.ClusterCount, &rec.CachedHits,
		&rec.LLMScored, &rec.PayloadJSON, &rec.Markdown, &rec.CreatedAt,
	)
	return rec, err
}

func (d *DB) GetBriefingRun(id string) (*BriefingRunRecord, error) {
	if d == nil || d.sql == nil || strings.TrimSpace(id) == "" {
		return nil, ErrNotFound
	}
	row := d.sql.QueryRow(`
		SELECT id, date_key, profile_id, editor_id, window_hours, status, error, item_count, cluster_count, cached_hits, llm_scored, payload_json, markdown, created_at
		FROM briefing_runs
		WHERE id = ?
	`, strings.TrimSpace(id))
	rec, err := scanBriefingRunRow(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

func (d *DB) GetLatestBriefingRun() (*BriefingRunRecord, error) {
	if d == nil || d.sql == nil {
		return nil, ErrNotFound
	}
	row := d.sql.QueryRow(`
		SELECT id, date_key, profile_id, editor_id, window_hours, status, error, item_count, cluster_count, cached_hits, llm_scored, payload_json, markdown, created_at
		FROM briefing_runs
		WHERE status = 'done'
		ORDER BY created_at DESC
		LIMIT 1
	`)
	rec, err := scanBriefingRunRow(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		row2 := d.sql.QueryRow(`
			SELECT id, date_key, profile_id, editor_id, window_hours, status, error, item_count, cluster_count, cached_hits, llm_scored, payload_json, markdown, created_at
			FROM briefing_runs
			ORDER BY created_at DESC
			LIMIT 1
		`)
		rec, err = scanBriefingRunRow(row2.Scan)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

func (d *DB) ListBriefingRuns(limit int) ([]BriefingRunRecord, error) {
	out := []BriefingRunRecord{}
	if d == nil || d.sql == nil {
		return out, nil
	}
	if limit <= 0 {
		limit = 14
	}
	if limit > 200 {
		limit = 200
	}
	rows, err := d.sql.Query(`
		SELECT id, date_key, profile_id, editor_id, window_hours, status, error, item_count, cluster_count, cached_hits, llm_scored, payload_json, markdown, created_at
		FROM briefing_runs
		ORDER BY created_at DESC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		rec, err := scanBriefingRunRow(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// ListBriefingRunSummaries returns recent briefing run metadata without loading
// heavy payload_json or markdown blobs (#949).
func (d *DB) ListBriefingRunSummaries(limit int) ([]BriefingRunRecord, error) {
	out := []BriefingRunRecord{}
	if d == nil || d.sql == nil {
		return out, nil
	}
	if limit <= 0 {
		limit = 14
	}
	if limit > 200 {
		limit = 200
	}
	rows, err := d.sql.Query(`
		SELECT id, date_key, profile_id, editor_id, window_hours, status, error, item_count, cluster_count, cached_hits, llm_scored, created_at
		FROM briefing_runs
		ORDER BY created_at DESC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var rec BriefingRunRecord
		if err := rows.Scan(
			&rec.ID, &rec.DateKey, &rec.ProfileID, &rec.EditorID, &rec.WindowHours,
			&rec.Status, &rec.Error, &rec.ItemCount, &rec.ClusterCount, &rec.CachedHits,
			&rec.LLMScored, &rec.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// HasActiveDocKind checks whether at least one non-deleted doc of kind exists (#949).
func (d *DB) HasActiveDocKind(kind string) (bool, error) {
	if d == nil || d.sql == nil {
		return false, nil
	}
	kind = strings.TrimSpace(kind)
	if kind == "" {
		return false, nil
	}
	var exists bool
	if err := d.sql.QueryRow(`SELECT EXISTS(SELECT 1 FROM docs WHERE kind = ? AND deleted = 0 LIMIT 1)`, kind).Scan(&exists); err != nil {
		return false, err
	}
	return exists, nil
}

// HasAnyViralArchiveVersion checks whether any viral archive snapshot exists (#949).
func (d *DB) HasAnyViralArchiveVersion() (bool, error) {
	if d == nil || d.sql == nil {
		return false, nil
	}
	var exists bool
	if err := d.sql.QueryRow(`SELECT EXISTS(SELECT 1 FROM viral_archive_versions LIMIT 1)`).Scan(&exists); err != nil {
		return false, err
	}
	return exists, nil
}

func (d *DB) HasCompletedBriefingRunForDate(dateKey string) (bool, error) {
	if d == nil || d.sql == nil || strings.TrimSpace(dateKey) == "" {
		return false, nil
	}
	var cnt int
	err := d.sql.QueryRow(`
		SELECT COUNT(1) FROM briefing_runs WHERE date_key = ? AND status = 'done'
	`, strings.TrimSpace(dateKey)).Scan(&cnt)
	if err != nil {
		return false, err
	}
	return cnt > 0, nil
}

// ---------- briefing_feedback ----------

func (d *DB) SaveBriefingFeedback(rec BriefingFeedbackRecord) error {
	if d == nil || d.sql == nil {
		return errors.New("database unavailable")
	}
	rec.ItemKey = strings.TrimSpace(rec.ItemKey)
	if rec.ItemKey == "" {
		return errors.New("item_key is required")
	}
	verdict := strings.ToLower(strings.TrimSpace(rec.Verdict))
	if verdict != "up" && verdict != "down" && verdict != "clear" {
		return fmt.Errorf("invalid feedback verdict: %q", rec.Verdict)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM briefing_feedback WHERE item_key = ?`, rec.ItemKey); err != nil {
		_ = tx.Rollback()
		return err
	}
	if verdict != "clear" {
		id := strings.TrimSpace(rec.ID)
		if id == "" {
			id = "bfb_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
		}
		createdAt := strings.TrimSpace(rec.CreatedAt)
		if createdAt == "" {
			createdAt = Now()
		}
		if _, err := tx.Exec(`
			INSERT INTO briefing_feedback (id, item_key, title, platform, verdict, tags_json, reason, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		`, id, rec.ItemKey, strings.TrimSpace(rec.Title), strings.TrimSpace(rec.Platform), verdict, marshalBriefingTags(rec.Tags), strings.TrimSpace(rec.Reason), createdAt); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func (d *DB) DeleteBriefingFeedbackByItemKey(itemKey string) error {
	return d.SaveBriefingFeedback(BriefingFeedbackRecord{
		ItemKey: itemKey,
		Verdict: "clear",
	})
}

func (d *DB) ListBriefingFeedback(limit int) ([]BriefingFeedbackRecord, error) {
	out := []BriefingFeedbackRecord{}
	if d == nil || d.sql == nil {
		return out, nil
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 200 {
		limit = 200
	}
	rows, err := d.sql.Query(`
		SELECT id, item_key, title, platform, verdict, tags_json, reason, created_at
		FROM briefing_feedback
		ORDER BY created_at DESC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			rec      BriefingFeedbackRecord
			tagsJSON string
		)
		if err := rows.Scan(&rec.ID, &rec.ItemKey, &rec.Title, &rec.Platform, &rec.Verdict, &tagsJSON, &rec.Reason, &rec.CreatedAt); err != nil {
			return nil, err
		}
		rec.Tags = unmarshalBriefingTags(tagsJSON)
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (d *DB) GetBriefingFeedbackMap(itemKeys []string) (map[string]string, error) {
	out := map[string]string{}
	if d == nil || d.sql == nil || len(itemKeys) == 0 {
		return out, nil
	}
	dedup := make([]string, 0, len(itemKeys))
	seen := make(map[string]bool, len(itemKeys))
	for _, k := range itemKeys {
		k = strings.TrimSpace(k)
		if k != "" && !seen[k] {
			seen[k] = true
			dedup = append(dedup, k)
		}
	}
	if len(dedup) == 0 {
		return out, nil
	}
	const chunkSize = 400
	for start := 0; start < len(dedup); start += chunkSize {
		end := start + chunkSize
		if end > len(dedup) {
			end = len(dedup)
		}
		chunk := dedup[start:end]
		placeholders := strings.TrimRight(strings.Repeat("?,", len(chunk)), ",")
		args := make([]any, 0, len(chunk))
		for _, k := range chunk {
			args = append(args, k)
		}
		rows, err := d.sql.Query(fmt.Sprintf(`
			SELECT item_key, verdict
			FROM briefing_feedback
			WHERE item_key IN (%s)
			ORDER BY created_at ASC
		`, placeholders), args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var k, v string
			if err := rows.Scan(&k, &v); err != nil {
				rows.Close()
				return nil, err
			}
			out[k] = v
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return out, nil
}
