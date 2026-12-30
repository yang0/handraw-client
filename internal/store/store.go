// Package store is the local SQLite index: runs (generation tasks), their
// images, and JSON documents (recipes, canvases, articles, personal library).
// Image files live on disk; the database only indexes them.
package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"
)

type DB struct {
	sql            *sql.DB
	path           string
	mu             sync.Mutex // serialize writes; SQLite allows one writer
	docsGen        atomic.Uint64
	docsKindMu     sync.RWMutex
	docsKindVer    map[string]uint64
	facetsMu       sync.RWMutex
	facetsValid    bool
	facetsGen      uint64
	facetsAt       time.Time
	facetsCache    WorksFacets
	closeOnce      sync.Once
	closeCh        chan struct{}
	bgWG           sync.WaitGroup
	bgCloseTimeout time.Duration
}

const schema = `
PRAGMA journal_mode=WAL;
PRAGMA foreign_keys=ON;
CREATE TABLE IF NOT EXISTS runs (
  id TEXT PRIMARY KEY,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  mode TEXT NOT NULL,            -- quick | single | series | article | canvas | edit
  title TEXT NOT NULL DEFAULT '',
  original_request TEXT NOT NULL DEFAULT '',
  prompt_zh TEXT NOT NULL DEFAULT '',
  prompt_en TEXT NOT NULL DEFAULT '',
  recipe TEXT NOT NULL DEFAULT '{}',
  model TEXT NOT NULL DEFAULT '',
  model_label TEXT NOT NULL DEFAULT '',
  source TEXT NOT NULL DEFAULT '', -- site | provider
  cost_cents INTEGER NOT NULL DEFAULT 0,
  free_count INTEGER NOT NULL DEFAULT 0,
  status TEXT NOT NULL DEFAULT 'queued', -- queued | running | done | partial | failed | canceled
  error TEXT NOT NULL DEFAULT '',
  dir TEXT NOT NULL DEFAULT '',
  starred INTEGER NOT NULL DEFAULT 0,
  parent_id TEXT NOT NULL DEFAULT '',  -- edits: the run this one revises
  group_id TEXT NOT NULL DEFAULT '',   -- article / canvas / series id
  remote_run_id TEXT NOT NULL DEFAULT '',
  published_work_id TEXT NOT NULL DEFAULT '',
  published_url TEXT NOT NULL DEFAULT '',
  published_inspiration_id TEXT NOT NULL DEFAULT '',
  published_inspiration_url TEXT NOT NULL DEFAULT '',
  deleted_at TEXT NOT NULL DEFAULT '',
  meta TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX IF NOT EXISTS runs_created ON runs(created_at DESC);
CREATE INDEX IF NOT EXISTS runs_group ON runs(group_id);
CREATE INDEX IF NOT EXISTS idx_runs_deleted_created ON runs(deleted_at, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_runs_parent ON runs(parent_id);
CREATE TABLE IF NOT EXISTS images (
  id TEXT PRIMARY KEY,
  run_id TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
  idx INTEGER NOT NULL,
  status TEXT NOT NULL DEFAULT 'queued', -- queued | running | done | failed | canceled
  path TEXT NOT NULL DEFAULT '',
  thumb TEXT NOT NULL DEFAULT '',
  width INTEGER NOT NULL DEFAULT 0,
  height INTEGER NOT NULL DEFAULT 0,
  sha256 TEXT NOT NULL DEFAULT '',
  theme TEXT NOT NULL DEFAULT '',
  prompt TEXT NOT NULL DEFAULT '',
  error TEXT NOT NULL DEFAULT '',
  remote_task_id TEXT NOT NULL DEFAULT '',
  cost_cents INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  meta TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX IF NOT EXISTS images_run ON images(run_id, idx);
CREATE INDEX IF NOT EXISTS idx_images_run_status ON images(run_id, status);
CREATE TABLE IF NOT EXISTS docs (
  kind TEXT NOT NULL,          -- recipe | canvas | article | style | layout | asset | plugin
  id TEXT NOT NULL,
  name TEXT NOT NULL DEFAULT '',
  data TEXT NOT NULL DEFAULT '{}',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  remote_id TEXT NOT NULL DEFAULT '',
  remote_rev INTEGER NOT NULL DEFAULT 0,
  dirty INTEGER NOT NULL DEFAULT 0,  -- changed locally since last sync
  deleted INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY(kind, id)
);
CREATE INDEX IF NOT EXISTS idx_docs_kind_deleted_updated ON docs(kind, deleted, updated_at DESC);
CREATE TABLE IF NOT EXISTS kv (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS viral_rank_cache (
  cache_key TEXT PRIMARY KEY,
  action TEXT NOT NULL,
  scope TEXT NOT NULL DEFAULT '',
  rank_date TEXT NOT NULL DEFAULT '',
  payload TEXT NOT NULL,
  item_count INTEGER NOT NULL DEFAULT 0,
  fetched_at TEXT NOT NULL,
  expires_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_viral_rank_cache_action_date ON viral_rank_cache(action, rank_date);
CREATE INDEX IF NOT EXISTS idx_viral_rank_cache_fetched ON viral_rank_cache(fetched_at DESC);
CREATE TABLE IF NOT EXISTS viral_archive_versions (
  id TEXT PRIMARY KEY,
  cache_key TEXT NOT NULL,
  snapshot_id TEXT NOT NULL DEFAULT '',
  request_id TEXT NOT NULL DEFAULT '',
  action TEXT NOT NULL,
  label TEXT NOT NULL DEFAULT '',
  scope TEXT NOT NULL DEFAULT '',
  rank_date TEXT NOT NULL DEFAULT '',
  canonical_params TEXT NOT NULL DEFAULT '{}',
  payload TEXT NOT NULL,
  item_count INTEGER NOT NULL DEFAULT 0,
  fetched_at TEXT NOT NULL,
  expires_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_viral_archive_versions_key_fetched ON viral_archive_versions(cache_key, fetched_at DESC);
CREATE INDEX IF NOT EXISTS idx_viral_archive_versions_fetched ON viral_archive_versions(fetched_at DESC);
CREATE TABLE IF NOT EXISTS viral_archive_pins (
  cache_key TEXT PRIMARY KEY,
  pinned_at TEXT NOT NULL
);
CREATE VIRTUAL TABLE IF NOT EXISTS runs_fts USING fts5(run_id UNINDEXED, text, tokenize='trigram');
`

// sqliteFileDSN encodes URI delimiters (%, ?, #) in path so data directories
// containing special characters never corrupt the SQLite DSN (#179).
func sqliteFileDSN(path string) string {
	esc := strings.NewReplacer("%", "%25", "?", "%3F", "#", "%23").Replace(filepath.ToSlash(path))
	return "file:" + esc + "?_pragma=busy_timeout(5000)"
}

func Open(path string) (*DB, error) {
	dsn := sqliteFileDSN(path)
	d, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	d.SetMaxOpenConns(4)
	if _, err := d.Exec(schema); err != nil {
		d.Close()
		return nil, fmt.Errorf("init schema: %w", err)
	}
	if _, err := d.Exec(worksOrgSchema); err != nil {
		d.Close()
		return nil, fmt.Errorf("init works org schema: %w", err)
	}
	if _, err := d.Exec(briefingSchema); err != nil {
		d.Close()
		return nil, fmt.Errorf("init briefing schema: %w", err)
	}
	if _, err := d.Exec(viralArchivePostsSchema); err != nil {
		d.Close()
		return nil, fmt.Errorf("init viral archive posts schema: %w", err)
	}
	// Idempotent column migrations for existing databases (#118, #834, #930).
	for _, ddl := range []string{
		`ALTER TABLE runs ADD COLUMN published_inspiration_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE runs ADD COLUMN published_inspiration_url TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE viral_archive_versions ADD COLUMN payload_bytes INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE viral_archive_versions ADD COLUMN platform TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE viral_archive_versions ADD COLUMN category TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE viral_rank_cache ADD COLUMN latest_version_id TEXT NOT NULL DEFAULT ''`,
		`CREATE INDEX IF NOT EXISTS idx_viral_archive_versions_cat_fetched ON viral_archive_versions(category, fetched_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_viral_archive_versions_plat_fetched ON viral_archive_versions(platform, fetched_at DESC)`,
		// Backfill legacy viral_rank_cache rows into viral_archive_versions once (#834).
		`INSERT OR IGNORE INTO viral_archive_versions(id, cache_key, snapshot_id, request_id, action, label, scope, rank_date, canonical_params, payload, item_count, fetched_at, expires_at)
		 SELECT 'legacy:' || cache_key, cache_key, '', '', action, '', scope, rank_date, '{}', payload, item_count, fetched_at, expires_at
		 FROM viral_rank_cache
		 WHERE NOT EXISTS (SELECT 1 FROM viral_archive_versions v WHERE v.cache_key = viral_rank_cache.cache_key)`,
		// Lazily backfill byte length & latest_version_id on legacy rows once (#930).
		`UPDATE viral_archive_versions SET payload_bytes = LENGTH(CAST(payload AS BLOB)) WHERE payload_bytes = 0 AND LENGTH(CAST(payload AS BLOB)) > 0`,
		`UPDATE viral_rank_cache
		 SET latest_version_id = COALESCE((SELECT v.id FROM viral_archive_versions v WHERE v.cache_key = viral_rank_cache.cache_key ORDER BY v.fetched_at DESC, v.id DESC LIMIT 1), '')
		 WHERE latest_version_id = ''`,
	} {
		_, _ = d.Exec(ddl)
	}
	db := &DB{sql: d, path: path, docsKindVer: make(map[string]uint64), closeCh: make(chan struct{})}
	// Fail fast at startup if the SQLite file or journal directory is read-only (#499).
	if err := db.ProbeWrite(); err != nil {
		_ = d.Close()
		return nil, fmt.Errorf("database %s write check failed: %w", path, err)
	}
	db.maybeStartViralArchiveBackfillAsync()
	return db, nil
}

const defaultBGCloseTimeout = 500 * time.Millisecond

func (d *DB) Close() error {
	if d == nil {
		return nil
	}
	d.closeOnce.Do(func() {
		if d.closeCh != nil {
			close(d.closeCh)
		}
	})
	waitBG := make(chan struct{})
	go func() {
		d.bgWG.Wait()
		close(waitBG)
	}()
	timeout := d.bgCloseTimeout
	if timeout <= 0 {
		timeout = defaultBGCloseTimeout
	}
	timer := time.NewTimer(timeout)
	select {
	case <-waitBG:
		timer.Stop()
	case <-timer.C:
	}
	if d.sql == nil {
		return nil
	}
	return d.sql.Close()
}

// DocsVersion returns a monotonic counter bumped whenever docs are mutated via this DB handle.
func (d *DB) DocsVersion() uint64 {
	if d == nil {
		return 0
	}
	return d.docsGen.Load()
}

// DocsKindVersion returns a monotonic counter bumped whenever docs of the given
// kind are mutated via this DB handle (#958).
func (d *DB) DocsKindVersion(kind string) uint64 {
	if d == nil || kind == "" {
		return 0
	}
	d.docsKindMu.RLock()
	v := d.docsKindVer[kind]
	d.docsKindMu.RUnlock()
	return v
}

func (d *DB) bumpDocKind(kind string) {
	if d == nil {
		return
	}
	d.docsGen.Add(1)
	if kind == "" {
		return
	}
	d.docsKindMu.Lock()
	if d.docsKindVer == nil {
		d.docsKindVer = make(map[string]uint64)
	}
	d.docsKindVer[kind]++
	d.docsKindMu.Unlock()
}

func (d *DB) bumpDocKinds(kinds map[string]bool) {
	if d == nil || len(kinds) == 0 {
		return
	}
	d.docsGen.Add(1)
	d.docsKindMu.Lock()
	if d.docsKindVer == nil {
		d.docsKindVer = make(map[string]uint64)
	}
	for k := range kinds {
		if k != "" {
			d.docsKindVer[k]++
		}
	}
	d.docsKindMu.Unlock()
}

// FileModTimeUnixNano returns the latest on-disk modification timestamp (main DB or WAL)
// so read caches can detect external SQLite modifications as well.
func (d *DB) FileModTimeUnixNano() int64 {
	if d == nil || d.path == "" || d.path == ":memory:" {
		return 0
	}
	var latest int64
	for _, p := range []string{d.path, d.path + "-wal"} {
		if st, err := os.Stat(p); err == nil {
			if mt := st.ModTime().UnixNano(); mt > latest {
				latest = mt
			}
		}
	}
	return latest
}

func Now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

// ---------- runs ----------

type Run struct {
	ID                      string          `json:"id"`
	CreatedAt               string          `json:"createdAt"`
	UpdatedAt               string          `json:"updatedAt"`
	Mode                    string          `json:"mode"`
	Title                   string          `json:"title"`
	OriginalRequest         string          `json:"originalRequest"`
	PromptZh                string          `json:"promptZh"`
	PromptEn                string          `json:"promptEn"`
	Recipe                  json.RawMessage `json:"recipe"`
	Model                   string          `json:"model"`
	ModelLabel              string          `json:"modelLabel"`
	Source                  string          `json:"source"`
	CostCents               int             `json:"costCents"`
	FreeCount               int             `json:"freeCount"`
	Status                  string          `json:"status"`
	Error                   string          `json:"error"`
	Dir                     string          `json:"dir"`
	Starred                 bool            `json:"starred"`
	ParentID                string          `json:"parentId"`
	GroupID                 string          `json:"groupId"`
	RemoteRunID             string          `json:"remoteRunId"`
	PublishedWorkID         string          `json:"publishedWorkId"`
	PublishedURL            string          `json:"publishedUrl"`
	PublishedInspirationID  string          `json:"publishedInspirationId"`
	PublishedInspirationURL string          `json:"publishedInspirationUrl"`
	Meta                    json.RawMessage `json:"meta"`
	Images                  []Image         `json:"images,omitempty"`
	CollectionIDs           []string        `json:"collectionIds,omitempty"`
	Tags                    []string        `json:"tags,omitempty"`
}

type Image struct {
	ID           string          `json:"id"`
	RunID        string          `json:"runId"`
	Idx          int             `json:"idx"`
	Status       string          `json:"status"`
	Path         string          `json:"path"`
	Thumb        string          `json:"thumb"`
	Width        int             `json:"width"`
	Height       int             `json:"height"`
	SHA256       string          `json:"sha256"`
	Theme        string          `json:"theme"`
	Prompt       string          `json:"prompt"`
	Error        string          `json:"error"`
	RemoteTaskID string          `json:"remoteTaskId"`
	CostCents    int             `json:"costCents"`
	CreatedAt    string          `json:"createdAt"`
	UpdatedAt    string          `json:"updatedAt"`
	Meta         json.RawMessage `json:"meta"`
}

const runCols = `id, created_at, updated_at, mode, title, original_request, prompt_zh, prompt_en, recipe, model, model_label, source, cost_cents, free_count, status, error, dir, starred, parent_id, group_id, remote_run_id, published_work_id, published_url, published_inspiration_id, published_inspiration_url, meta`

func rawOr(b json.RawMessage, def string) string {
	if len(b) == 0 {
		return def
	}
	return string(b)
}

func (d *DB) InsertRun(r *Run, images []Image) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := Now()
	if r.CreatedAt == "" {
		r.CreatedAt = now
	}
	r.UpdatedAt = now
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`INSERT INTO runs (`+runCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.ID, r.CreatedAt, r.UpdatedAt, r.Mode, r.Title, r.OriginalRequest, r.PromptZh, r.PromptEn,
		rawOr(r.Recipe, "{}"), r.Model, r.ModelLabel, r.Source, r.CostCents, r.FreeCount, r.Status, r.Error,
		r.Dir, boolInt(r.Starred), r.ParentID, r.GroupID, r.RemoteRunID, r.PublishedWorkID, r.PublishedURL,
		r.PublishedInspirationID, r.PublishedInspirationURL, rawOr(r.Meta, "{}"))
	if err != nil {
		return err
	}
	for i := range images {
		im := &images[i]
		im.RunID = r.ID
		im.CreatedAt, im.UpdatedAt = now, now
		if im.Status == "" {
			im.Status = "queued"
		}
		if _, err := tx.Exec(`INSERT INTO images (id, run_id, idx, status, path, thumb, width, height, sha256, theme, prompt, error, remote_task_id, cost_cents, created_at, updated_at, meta) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			im.ID, im.RunID, im.Idx, im.Status, im.Path, im.Thumb, im.Width, im.Height, im.SHA256, im.Theme, im.Prompt, im.Error, im.RemoteTaskID, im.CostCents, im.CreatedAt, im.UpdatedAt, rawOr(im.Meta, "{}")); err != nil {
			return err
		}
	}
	text := strings.Join([]string{r.Title, r.OriginalRequest, r.PromptZh, r.PromptEn}, "\n")
	if _, err := tx.Exec(`INSERT INTO runs_fts (run_id, text) VALUES (?, ?)`, r.ID, text); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	d.invalidateWorksFacets()
	return nil
}

// UpdateRun sets the given columns. Only whitelisted columns are accepted.
func (d *DB) UpdateRun(id string, fields map[string]any) error {
	return d.update("runs", runFields, id, fields)
}

func (d *DB) UpdateImage(id string, fields map[string]any) error {
	return d.update("images", imageFields, id, fields)
}

// RenameImagePath updates any images rows referencing oldPath (and optionally
// oldThumb) after an in-place local file rename, returning affected run IDs (#850).
func (d *DB) RenameImagePath(oldPath, newPath, oldThumb, newThumb string) ([]string, error) {
	oldClean := filepath.Clean(strings.TrimSpace(oldPath))
	newClean := filepath.Clean(strings.TrimSpace(newPath))
	if oldClean == "" || newClean == "" {
		return nil, nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	rows, err := d.sql.Query(`SELECT id, run_id, path, thumb FROM images WHERE lower(path) = lower(?) OR path = ?`, oldClean, oldPath)
	if err != nil {
		return nil, err
	}
	type hit struct {
		id    string
		runID string
		thumb string
	}
	var hits []hit
	for rows.Next() {
		var h hit
		var p string
		if sErr := rows.Scan(&h.id, &h.runID, &p, &h.thumb); sErr != nil {
			continue
		}
		if strings.EqualFold(filepath.Clean(p), oldClean) {
			hits = append(hits, h)
		}
	}
	_ = rows.Close()
	if len(hits) == 0 {
		return nil, nil
	}
	now := Now()
	seenRuns := map[string]bool{}
	var runIDs []string
	oldThumbClean := ""
	if strings.TrimSpace(oldThumb) != "" {
		oldThumbClean = filepath.Clean(strings.TrimSpace(oldThumb))
	}
	newThumbClean := ""
	if strings.TrimSpace(newThumb) != "" {
		newThumbClean = filepath.Clean(strings.TrimSpace(newThumb))
	}
	for _, h := range hits {
		nextThumb := h.thumb
		if oldThumbClean != "" && newThumbClean != "" && strings.EqualFold(filepath.Clean(h.thumb), oldThumbClean) {
			nextThumb = newThumbClean
		} else if strings.EqualFold(filepath.Clean(h.thumb), oldClean) {
			nextThumb = newClean
		}
		if _, err := d.sql.Exec(`UPDATE images SET path = ?, thumb = ?, updated_at = ? WHERE id = ?`, newClean, nextThumb, now, h.id); err != nil {
			if len(runIDs) > 0 {
				d.invalidateWorksFacets()
			}
			return runIDs, err
		}
		if h.runID != "" && !seenRuns[h.runID] {
			seenRuns[h.runID] = true
			runIDs = append(runIDs, h.runID)
		}
	}
	if len(runIDs) > 0 {
		d.invalidateWorksFacets()
	}
	return runIDs, nil
}

var runFields = map[string]bool{"title": true, "status": true, "error": true, "cost_cents": true, "free_count": true, "starred": true,
	"remote_run_id": true, "published_work_id": true, "published_url": true, "published_inspiration_id": true, "published_inspiration_url": true,
	"deleted_at": true, "meta": true, "prompt_zh": true, "prompt_en": true, "dir": true}
var imageFields = map[string]bool{"status": true, "path": true, "thumb": true, "width": true, "height": true, "sha256": true, "error": true,
	"remote_task_id": true, "cost_cents": true, "meta": true, "prompt": true, "theme": true}

func (d *DB) update(table string, allowed map[string]bool, id string, fields map[string]any) error {
	if len(fields) == 0 {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	sets := []string{"updated_at = ?"}
	args := []any{Now()}
	for k, v := range fields {
		if !allowed[k] {
			return fmt.Errorf("field %q not updatable", k)
		}
		if b, ok := v.(bool); ok {
			v = boolInt(b)
		}
		if raw, ok := v.(json.RawMessage); ok {
			v = string(raw)
		}
		sets = append(sets, k+" = ?")
		args = append(args, v)
	}
	args = append(args, id)
	_, err := d.sql.Exec("UPDATE "+table+" SET "+strings.Join(sets, ", ")+" WHERE id = ?", args...)
	if err == nil && (table == "runs" || table == "images") {
		d.invalidateWorksFacets()
	}
	return err
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func scanRun(sc interface{ Scan(...any) error }) (Run, error) {
	var r Run
	var recipe, meta string
	var starred int
	err := sc.Scan(&r.ID, &r.CreatedAt, &r.UpdatedAt, &r.Mode, &r.Title, &r.OriginalRequest, &r.PromptZh, &r.PromptEn,
		&recipe, &r.Model, &r.ModelLabel, &r.Source, &r.CostCents, &r.FreeCount, &r.Status, &r.Error, &r.Dir, &starred,
		&r.ParentID, &r.GroupID, &r.RemoteRunID, &r.PublishedWorkID, &r.PublishedURL, &r.PublishedInspirationID, &r.PublishedInspirationURL, &meta)
	r.Recipe = json.RawMessage(recipe)
	r.Meta = json.RawMessage(meta)
	r.Starred = starred == 1
	return r, err
}

func (d *DB) GetRun(id string) (Run, error) {
	row := d.sql.QueryRow(`SELECT `+runCols+` FROM runs WHERE id = ? AND deleted_at = ''`, id)
	r, err := scanRun(row)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	r.Images, err = d.Images(id)
	if err == nil {
		d.hydrateRunOrg(&r)
	}
	return r, err
}

// GetRunAny fetches a run by ID regardless of soft-deletion state (#378).
func (d *DB) GetRunAny(id string) (Run, error) {
	row := d.sql.QueryRow(`SELECT `+runCols+` FROM runs WHERE id = ?`, id)
	r, err := scanRun(row)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	r.Images, err = d.Images(id)
	return r, err
}

func (d *DB) Images(runID string) ([]Image, error) {
	rows, err := d.sql.Query(`SELECT id, run_id, idx, status, path, thumb, width, height, sha256, theme, prompt, error, remote_task_id, cost_cents, created_at, updated_at, meta FROM images WHERE run_id = ? ORDER BY idx`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Image{}
	for rows.Next() {
		var im Image
		var meta string
		if err := rows.Scan(&im.ID, &im.RunID, &im.Idx, &im.Status, &im.Path, &im.Thumb, &im.Width, &im.Height, &im.SHA256, &im.Theme, &im.Prompt, &im.Error, &im.RemoteTaskID, &im.CostCents, &im.CreatedAt, &im.UpdatedAt, &meta); err != nil {
			return nil, err
		}
		im.Meta = json.RawMessage(meta)
		out = append(out, im)
	}
	return out, rows.Err()
}

func (d *DB) GetImage(id string) (Image, error) {
	var im Image
	var meta string
	err := d.sql.QueryRow(`SELECT id, run_id, idx, status, path, thumb, width, height, sha256, theme, prompt, error, remote_task_id, cost_cents, created_at, updated_at, meta FROM images WHERE id = ?`, id).
		Scan(&im.ID, &im.RunID, &im.Idx, &im.Status, &im.Path, &im.Thumb, &im.Width, &im.Height, &im.SHA256, &im.Theme, &im.Prompt, &im.Error, &im.RemoteTaskID, &im.CostCents, &im.CreatedAt, &im.UpdatedAt, &meta)
	if errors.Is(err, sql.ErrNoRows) {
		return im, ErrNotFound
	}
	im.Meta = json.RawMessage(meta)
	return im, err
}

type RunQuery struct {
	Search       string
	Mode         string
	Starred      bool
	Published    string // "", "yes", "no", "1", "0"
	GroupID      string
	Status       string
	HasImages    bool
	CollectionID string // specific collection id, or "__unorganized__" (#862)
	Tag          string // comma-separated tags (AND intersection) (#862)
	Style        string // style code inside recipe JSON (#862)
	Model        string // model or model_label (#862)
	Outcome      string // "hot" | "normal" | "cold" (#862)
	Days         int    // e.g. 1, 7, 30 (#862)
	Month        string // YYYY-MM prefix (#862)
	Sort         string // "newest" | "oldest" | "most_images" (#862)
	Limit        int
	Offset       int
}

func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

// ImagesByRunIDs fetches images for multiple runs in a single batched query
// to avoid N+1 round-trips in ListRuns (#177).
func (d *DB) ImagesByRunIDs(runIDs []string) (map[string][]Image, error) {
	res := make(map[string][]Image, len(runIDs))
	if len(runIDs) == 0 {
		return res, nil
	}
	const chunkSize = 400
	for start := 0; start < len(runIDs); start += chunkSize {
		end := start + chunkSize
		if end > len(runIDs) {
			end = len(runIDs)
		}
		batch := runIDs[start:end]
		placeholders := make([]string, len(batch))
		args := make([]any, len(batch))
		for i, id := range batch {
			placeholders[i] = "?"
			args[i] = id
		}
		q := `SELECT id, run_id, idx, status, path, thumb, width, height, sha256, theme, prompt, error, remote_task_id, cost_cents, created_at, updated_at, meta FROM images WHERE run_id IN (` + strings.Join(placeholders, ",") + `) ORDER BY run_id, idx`
		rows, err := d.sql.Query(q, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var im Image
			var meta string
			if err := rows.Scan(&im.ID, &im.RunID, &im.Idx, &im.Status, &im.Path, &im.Thumb, &im.Width, &im.Height, &im.SHA256, &im.Theme, &im.Prompt, &im.Error, &im.RemoteTaskID, &im.CostCents, &im.CreatedAt, &im.UpdatedAt, &meta); err != nil {
				rows.Close()
				return nil, err
			}
			im.Meta = json.RawMessage(meta)
			res[im.RunID] = append(res[im.RunID], im)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return res, nil
}

// ImagesByIDs fetches images by ID in deduped, chunked batches to avoid N+1
// round-trips in callers such as resolvePostImages (#958).
func (d *DB) ImagesByIDs(ids []string) (map[string]Image, error) {
	res := make(map[string]Image, len(ids))
	if d == nil || d.sql == nil || len(ids) == 0 {
		return res, nil
	}
	seen := make(map[string]struct{}, len(ids))
	clean := make([]string, 0, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		clean = append(clean, id)
	}
	if len(clean) == 0 {
		return res, nil
	}
	const chunkSize = 400
	for start := 0; start < len(clean); start += chunkSize {
		end := start + chunkSize
		if end > len(clean) {
			end = len(clean)
		}
		batch := clean[start:end]
		placeholders := make([]string, len(batch))
		args := make([]any, len(batch))
		for i, id := range batch {
			placeholders[i] = "?"
			args[i] = id
		}
		q := `SELECT id, run_id, idx, status, path, thumb, width, height, sha256, theme, prompt, error, remote_task_id, cost_cents, created_at, updated_at, meta FROM images WHERE id IN (` + strings.Join(placeholders, ",") + `)`
		rows, err := d.sql.Query(q, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var im Image
			var meta string
			if err := rows.Scan(&im.ID, &im.RunID, &im.Idx, &im.Status, &im.Path, &im.Thumb, &im.Width, &im.Height, &im.SHA256, &im.Theme, &im.Prompt, &im.Error, &im.RemoteTaskID, &im.CostCents, &im.CreatedAt, &im.UpdatedAt, &meta); err != nil {
				rows.Close()
				return nil, err
			}
			im.Meta = json.RawMessage(meta)
			res[im.ID] = im
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return res, nil
}

func buildRunsWhere(q RunQuery) (string, []any, string) {
	where := []string{"r.deleted_at = ''"}
	args := []any{}
	if s := strings.TrimSpace(q.Search); s != "" {
		tokens := strings.Fields(s)
		if len(tokens) > 6 {
			tokens = tokens[:6]
		}
		for _, tok := range tokens {
			like := "%" + escapeLike(tok) + "%"
			where = append(where, `(r.title LIKE ? ESCAPE '\' OR r.original_request LIKE ? ESCAPE '\' OR r.prompt_zh LIKE ? ESCAPE '\' OR r.recipe LIKE ? ESCAPE '\' OR EXISTS (SELECT 1 FROM images i WHERE i.run_id = r.id AND (i.theme LIKE ? ESCAPE '\' OR i.prompt LIKE ? ESCAPE '\')) OR EXISTS (SELECT 1 FROM work_tags wt WHERE wt.run_id = r.id AND wt.tag LIKE ? ESCAPE '\'))`)
			args = append(args, like, like, like, like, like, like, like)
		}
	}
	if q.Mode != "" {
		where = append(where, "r.mode = ?")
		args = append(args, q.Mode)
	}
	if q.Starred {
		where = append(where, "r.starred = 1")
	}
	if q.Published == "yes" || q.Published == "1" {
		where = append(where, "(r.published_work_id != '' OR r.published_inspiration_id != '')")
	} else if q.Published == "no" || q.Published == "0" {
		where = append(where, "(r.published_work_id = '' AND r.published_inspiration_id = '')")
	}
	if q.GroupID != "" {
		where = append(where, "r.group_id = ?")
		args = append(args, q.GroupID)
	}
	if q.Status != "" {
		where = append(where, "r.status = ?")
		args = append(args, q.Status)
	}
	if q.HasImages {
		where = append(where, "EXISTS (SELECT 1 FROM images i WHERE i.run_id = r.id AND i.status = 'done' AND i.path != '')")
	}
	if cid := strings.TrimSpace(q.CollectionID); cid != "" {
		if cid == "__unorganized__" {
			where = append(where, "NOT EXISTS (SELECT 1 FROM work_collection_items wci WHERE wci.run_id = r.id)")
		} else {
			where = append(where, "EXISTS (SELECT 1 FROM work_collection_items wci WHERE wci.run_id = r.id AND wci.collection_id = ?)")
			args = append(args, cid)
		}
	}
	if rawTags := strings.TrimSpace(q.Tag); rawTags != "" {
		for _, part := range strings.Split(rawTags, ",") {
			nt := normalizeWorkTag(part)
			if nt == "" {
				continue
			}
			where = append(where, "EXISTS (SELECT 1 FROM work_tags wt WHERE wt.run_id = r.id AND LOWER(wt.tag) = LOWER(?))")
			args = append(args, nt)
		}
	}
	if st := strings.TrimSpace(q.Style); st != "" {
		where = append(where, `LOWER(r.recipe) LIKE LOWER(?) ESCAPE '\'`)
		args = append(args, `%"`+escapeLike(st)+`"%`)
	}
	if md := strings.TrimSpace(q.Model); md != "" {
		where = append(where, "(r.model = ? OR r.model_label = ?)")
		args = append(args, md, md)
	}
	if oc := strings.TrimSpace(q.Outcome); oc != "" {
		where = append(where, `(r.meta LIKE ? ESCAPE '\' OR r.meta LIKE ? ESCAPE '\')`)
		args = append(args, `%"rating":"`+escapeLike(oc)+`"%`, `%"rating": "`+escapeLike(oc)+`"%`)
	}
	if q.Days > 0 {
		cutoff := time.Now().UTC().AddDate(0, 0, -q.Days).Format(time.RFC3339Nano)
		where = append(where, "r.created_at >= ?")
		args = append(args, cutoff)
	}
	if m := strings.TrimSpace(q.Month); len(m) == 7 && m[4] == '-' {
		where = append(where, "substr(r.created_at, 1, 7) = ?")
		args = append(args, m)
	}
	orderBy := "r.created_at DESC"
	switch strings.ToLower(strings.TrimSpace(q.Sort)) {
	case "oldest":
		orderBy = "r.created_at ASC"
	case "most_images":
		orderBy = "(SELECT COUNT(*) FROM images i WHERE i.run_id = r.id AND i.status = 'done' AND i.path != '') DESC, r.created_at DESC"
	}
	return strings.Join(where, " AND "), args, orderBy
}

func (d *DB) ListRunIDs(q RunQuery) ([]string, int, error) {
	w, args, orderBy := buildRunsWhere(q)
	var total int
	if err := d.sql.QueryRow("SELECT COUNT(*) FROM runs r WHERE "+w, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit := 5000
	if q.Limit > 0 && q.Limit <= 5000 {
		limit = q.Limit
	}
	rows, err := d.sql.Query("SELECT r.id FROM runs r WHERE "+w+" ORDER BY "+orderBy+" LIMIT ?", append(args, limit)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, 0, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return ids, total, nil
}

func (d *DB) ListRuns(q RunQuery) ([]Run, int, error) {
	w, args, orderBy := buildRunsWhere(q)
	var total int
	if err := d.sql.QueryRow("SELECT COUNT(*) FROM runs r WHERE "+w, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if q.Limit <= 0 || q.Limit > 500 {
		q.Limit = 60
	}
	cols := "r." + strings.ReplaceAll(runCols, ", ", ", r.")
	rows, err := d.sql.Query("SELECT "+cols+" FROM runs r WHERE "+w+" ORDER BY "+orderBy+" LIMIT ? OFFSET ?", append(args, q.Limit, q.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	var out []Run
	var runIDs []string
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			rows.Close()
			return nil, 0, err
		}
		out = append(out, r)
		runIDs = append(runIDs, r.ID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, 0, err
	}
	rows.Close()
	if len(runIDs) > 0 {
		byRun, err := d.ImagesByRunIDs(runIDs)
		if err != nil {
			return nil, 0, err
		}
		for i := range out {
			if imgs := byRun[out[i].ID]; imgs != nil {
				out[i].Images = imgs
			} else {
				out[i].Images = []Image{}
			}
		}
		d.hydrateRunsOrg(out)
	}
	if out == nil {
		out = []Run{}
	}
	return out, total, nil
}

// ListRunsByParent returns non-deleted direct child runs for parentID ordered
// newest first, hydrating images and org metadata consistently with ListRuns (#958).
func (d *DB) ListRunsByParent(parentID string) ([]Run, error) {
	parentID = strings.TrimSpace(parentID)
	if parentID == "" || d == nil || d.sql == nil {
		return []Run{}, nil
	}
	rows, err := d.sql.Query(`SELECT `+runCols+` FROM runs WHERE parent_id = ? AND deleted_at = '' ORDER BY created_at DESC`, parentID)
	if err != nil {
		return nil, err
	}
	var out []Run
	var runIDs []string
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, r)
		runIDs = append(runIDs, r.ID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if len(runIDs) > 0 {
		byRun, err := d.ImagesByRunIDs(runIDs)
		if err != nil {
			return nil, err
		}
		for i := range out {
			if imgs := byRun[out[i].ID]; imgs != nil {
				out[i].Images = imgs
			} else {
				out[i].Images = []Image{}
			}
		}
		d.hydrateRunsOrg(out)
	}
	if out == nil {
		out = []Run{}
	}
	return out, nil
}

// ActiveImages returns images still queued or running (to resume after restart).
func (d *DB) ActiveImages() ([]Image, error) {
	rows, err := d.sql.Query(`SELECT id, run_id, idx, status, path, thumb, width, height, sha256, theme, prompt, error, remote_task_id, cost_cents, created_at, updated_at, meta FROM images WHERE status IN ('queued','running') ORDER BY created_at, idx`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Image{}
	for rows.Next() {
		var im Image
		var meta string
		if err := rows.Scan(&im.ID, &im.RunID, &im.Idx, &im.Status, &im.Path, &im.Thumb, &im.Width, &im.Height, &im.SHA256, &im.Theme, &im.Prompt, &im.Error, &im.RemoteTaskID, &im.CostCents, &im.CreatedAt, &im.UpdatedAt, &meta); err != nil {
			return nil, err
		}
		im.Meta = json.RawMessage(meta)
		out = append(out, im)
	}
	return out, rows.Err()
}

func (d *DB) SoftDeleteRun(id string) error {
	return d.UpdateRun(id, map[string]any{"deleted_at": Now()})
}

func (d *DB) RestoreRun(id string) error {
	return d.UpdateRun(id, map[string]any{"deleted_at": ""})
}

func (d *DB) ListDeletedRuns(limit int) ([]Run, int, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	var total int
	if err := d.sql.QueryRow(`SELECT COUNT(*) FROM runs WHERE deleted_at != ''`).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := d.sql.Query(`SELECT `+runCols+` FROM runs WHERE deleted_at != '' ORDER BY deleted_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, 0, err
	}
	var out []Run
	var runIDs []string
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			rows.Close()
			return nil, 0, err
		}
		out = append(out, r)
		runIDs = append(runIDs, r.ID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, 0, err
	}
	rows.Close()
	if len(runIDs) > 0 {
		byRun, err := d.ImagesByRunIDs(runIDs)
		if err != nil {
			return nil, 0, err
		}
		for i := range out {
			if imgs := byRun[out[i].ID]; imgs != nil {
				out[i].Images = imgs
			} else {
				out[i].Images = []Image{}
			}
		}
	}
	if out == nil {
		out = []Run{}
	}
	return out, total, nil
}

func (d *DB) PurgeDeletedRuns(ids []string) ([]Run, error) {
	seen := map[string]bool{}
	var clean []string
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id != "" && !seen[id] {
			seen[id] = true
			clean = append(clean, id)
		}
	}
	if len(clean) == 0 {
		return []Run{}, nil
	}
	ph := strings.TrimRight(strings.Repeat("?,", len(clean)), ",")
	qArgs := make([]any, len(clean))
	for i, id := range clean {
		qArgs[i] = id
	}
	rows, err := d.sql.Query(`SELECT `+runCols+` FROM runs WHERE deleted_at != '' AND id IN (`+ph+`)`, qArgs...)
	if err != nil {
		return nil, err
	}
	var doomed []Run
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		doomed = append(doomed, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if len(doomed) == 0 {
		return []Run{}, nil
	}
	return d.deleteDoomedRunsTx(doomed)
}

func (d *DB) PurgeAllDeletedRuns() ([]Run, error) {
	rows, err := d.sql.Query(`SELECT ` + runCols + ` FROM runs WHERE deleted_at != ''`)
	if err != nil {
		return nil, err
	}
	var doomed []Run
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		doomed = append(doomed, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if len(doomed) == 0 {
		return []Run{}, nil
	}
	return d.deleteDoomedRunsTx(doomed)
}

func (d *DB) deleteDoomedRunsTx(doomed []Run) ([]Run, error) {
	tx, err := d.sql.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	for _, r := range doomed {
		_, _ = tx.Exec(`DELETE FROM work_collection_items WHERE run_id = ?`, r.ID)
		_, _ = tx.Exec(`DELETE FROM work_tags WHERE run_id = ?`, r.ID)
		_, _ = tx.Exec(`DELETE FROM runs_fts WHERE run_id = ?`, r.ID)
		if _, err := tx.Exec(`DELETE FROM images WHERE run_id = ?`, r.ID); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(`DELETE FROM runs WHERE id = ? AND deleted_at != ''`, r.ID); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	d.invalidateWorksFacets()
	return doomed, nil
}

func (d *DB) SetRunCoverImage(runID, imageID string) error {
	runID = strings.TrimSpace(runID)
	imageID = strings.TrimSpace(imageID)
	if runID == "" || imageID == "" {
		return errors.New("缺少作品或图片 ID")
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT id, status FROM images WHERE run_id = ? ORDER BY idx ASC, created_at ASC`, runID)
	if err != nil {
		return err
	}
	var ids []string
	found := false
	for rows.Next() {
		var id, status string
		if err := rows.Scan(&id, &status); err != nil {
			rows.Close()
			return err
		}
		if id == imageID {
			if status != "done" {
				rows.Close()
				return errors.New("只能将已完成的图片设为封面")
			}
			found = true
		} else {
			ids = append(ids, id)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	if !found {
		return ErrNotFound
	}
	ordered := append([]string{imageID}, ids...)
	for i, id := range ordered {
		if _, err := tx.Exec(`UPDATE images SET idx = ? WHERE id = ? AND run_id = ?`, i, id, runID); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE runs SET updated_at = ? WHERE id = ?`, Now(), runID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	d.invalidateWorksFacets()
	return nil
}

func (d *DB) DeleteRunImage(runID, imageID string) (Image, error) {
	runID = strings.TrimSpace(runID)
	imageID = strings.TrimSpace(imageID)
	if runID == "" || imageID == "" {
		return Image{}, errors.New("缺少作品或图片 ID")
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return Image{}, err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT id, run_id, idx, status, path, thumb FROM images WHERE run_id = ? ORDER BY idx ASC, created_at ASC`, runID)
	if err != nil {
		return Image{}, err
	}
	var all []Image
	doneCount := 0
	targetIdx := -1
	for rows.Next() {
		var im Image
		if err := rows.Scan(&im.ID, &im.RunID, &im.Idx, &im.Status, &im.Path, &im.Thumb); err != nil {
			rows.Close()
			return Image{}, err
		}
		if im.Status == "done" && strings.TrimSpace(im.Path) != "" {
			doneCount++
		}
		if im.ID == imageID {
			targetIdx = len(all)
		}
		all = append(all, im)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return Image{}, err
	}
	rows.Close()
	if targetIdx < 0 {
		return Image{}, ErrNotFound
	}
	target := all[targetIdx]
	if target.Status == "done" && strings.TrimSpace(target.Path) != "" && doneCount <= 1 {
		return Image{}, errors.New("这是本组最后一张图片，如需删除请直接删除整组作品")
	}
	if _, err := tx.Exec(`DELETE FROM images WHERE id = ? AND run_id = ?`, imageID, runID); err != nil {
		return Image{}, err
	}
	idx := 0
	for i, im := range all {
		if i == targetIdx {
			continue
		}
		if _, err := tx.Exec(`UPDATE images SET idx = ? WHERE id = ? AND run_id = ?`, idx, im.ID, runID); err != nil {
			return Image{}, err
		}
		idx++
	}
	if _, err := tx.Exec(`UPDATE runs SET updated_at = ? WHERE id = ?`, Now(), runID); err != nil {
		return Image{}, err
	}
	if err := tx.Commit(); err != nil {
		return Image{}, err
	}
	d.invalidateWorksFacets()
	return target, nil
}

func (d *DB) FindLocalRunsByRemoteKeys(remoteIDs, workIDs []string) (map[string]string, error) {
	out := map[string]string{}
	uniq := func(in []string) []string {
		seen := map[string]bool{}
		var res []string
		for _, s := range in {
			c := strings.TrimSpace(s)
			if c != "" && !seen[c] {
				seen[c] = true
				res = append(res, c)
			}
		}
		return res
	}
	rIDs := uniq(remoteIDs)
	wIDs := uniq(workIDs)
	if len(rIDs) == 0 && len(wIDs) == 0 {
		return out, nil
	}
	clauses := []string{}
	args := []any{}
	if len(rIDs) > 0 {
		ph := strings.TrimRight(strings.Repeat("?,", len(rIDs)), ",")
		clauses = append(clauses, "remote_run_id IN ("+ph+")")
		for _, id := range rIDs {
			args = append(args, id)
		}
	}
	if len(wIDs) > 0 {
		ph := strings.TrimRight(strings.Repeat("?,", len(wIDs)), ",")
		clauses = append(clauses, "published_work_id IN ("+ph+")")
		for _, id := range wIDs {
			args = append(args, id)
		}
	}
	q := `SELECT id, remote_run_id, published_work_id FROM runs WHERE deleted_at = '' AND (` + strings.Join(clauses, " OR ") + `) ORDER BY created_at DESC`
	rows, err := d.sql.Query(q, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, remoteID, workID string
		if err := rows.Scan(&id, &remoteID, &workID); err != nil {
			return out, err
		}
		if remoteID = strings.TrimSpace(remoteID); remoteID != "" {
			if _, exists := out[remoteID]; !exists {
				out[remoteID] = id
			}
		}
		if workID = strings.TrimSpace(workID); workID != "" {
			if _, exists := out[workID]; !exists {
				out[workID] = id
			}
		}
	}
	return out, rows.Err()
}

// CountActiveRunsInDir returns how many non-deleted runs share the exact same
// output directory (#263). Used by workDelete to avoid moving a shared workflow
// or daily studio folder when deleting a single run.
func (d *DB) CountActiveRunsInDir(dir string) (int, error) {
	if strings.TrimSpace(dir) == "" {
		return 0, nil
	}
	var n int
	err := d.sql.QueryRow(`SELECT COUNT(*) FROM runs WHERE deleted_at = '' AND dir = ?`, dir).Scan(&n)
	return n, err
}

// ---------- docs ----------

type Doc struct {
	Kind      string          `json:"kind"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Data      json.RawMessage `json:"data"`
	CreatedAt string          `json:"createdAt"`
	UpdatedAt string          `json:"updatedAt"`
	RemoteID  string          `json:"remoteId"`
	RemoteRev int             `json:"remoteRev"`
	Dirty     bool            `json:"dirty"`
	Deleted   bool            `json:"deleted"`
}

var ErrNotFound = errors.New("not found")

// PutDoc inserts or replaces a document. dirty marks it for upload.
func (d *DB) PutDoc(doc *Doc) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := Now()
	if doc.CreatedAt == "" {
		doc.CreatedAt = now
	}
	doc.UpdatedAt = now
	_, err := d.sql.Exec(`INSERT INTO docs (kind, id, name, data, created_at, updated_at, remote_id, remote_rev, dirty, deleted)
VALUES (?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(kind, id) DO UPDATE SET name=excluded.name, data=excluded.data, updated_at=excluded.updated_at,
 remote_id=excluded.remote_id, remote_rev=excluded.remote_rev, dirty=excluded.dirty, deleted=excluded.deleted`,
		doc.Kind, doc.ID, doc.Name, rawOr(doc.Data, "{}"), doc.CreatedAt, doc.UpdatedAt, doc.RemoteID, doc.RemoteRev, boolInt(doc.Dirty), boolInt(doc.Deleted))
	if err == nil {
		d.bumpDocKind(doc.Kind)
	}
	return err
}

func (d *DB) GetDoc(kind, id string) (Doc, error) {
	var doc Doc
	var data string
	var dirty, deleted int
	err := d.sql.QueryRow(`SELECT kind, id, name, data, created_at, updated_at, remote_id, remote_rev, dirty, deleted FROM docs WHERE kind = ? AND id = ?`, kind, id).
		Scan(&doc.Kind, &doc.ID, &doc.Name, &data, &doc.CreatedAt, &doc.UpdatedAt, &doc.RemoteID, &doc.RemoteRev, &dirty, &deleted)
	if errors.Is(err, sql.ErrNoRows) {
		return doc, ErrNotFound
	}
	doc.Data = json.RawMessage(data)
	doc.Dirty, doc.Deleted = dirty == 1, deleted == 1
	return doc, err
}

// ListDocs lists documents of a kind; includeDeleted keeps tombstones (sync).
func (d *DB) ListDocs(kind string, includeDeleted bool) ([]Doc, error) {
	q := `SELECT kind, id, name, data, created_at, updated_at, remote_id, remote_rev, dirty, deleted FROM docs WHERE kind = ?`
	if !includeDeleted {
		q += " AND deleted = 0"
	}
	q += " ORDER BY updated_at DESC"
	rows, err := d.sql.Query(q, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Doc{}
	for rows.Next() {
		var doc Doc
		var data string
		var dirty, deleted int
		if err := rows.Scan(&doc.Kind, &doc.ID, &doc.Name, &data, &doc.CreatedAt, &doc.UpdatedAt, &doc.RemoteID, &doc.RemoteRev, &dirty, &deleted); err != nil {
			return nil, err
		}
		doc.Data = json.RawMessage(data)
		doc.Dirty, doc.Deleted = dirty == 1, deleted == 1
		out = append(out, doc)
	}
	return out, rows.Err()
}

func (d *DB) DeleteDocHard(kind, id string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sql.Exec(`DELETE FROM docs WHERE kind = ? AND id = ?`, kind, id)
	if err == nil {
		d.bumpDocKind(kind)
	}
	return err
}

// HasDirtyDocKinds reports whether any document in the given kinds has dirty = 1 (#958).
func (d *DB) HasDirtyDocKinds(kinds ...string) (bool, error) {
	if d == nil || d.sql == nil || len(kinds) == 0 {
		return false, nil
	}
	placeholders := make([]string, len(kinds))
	args := make([]any, len(kinds))
	for i, k := range kinds {
		placeholders[i] = "?"
		args[i] = k
	}
	var exists int
	q := `SELECT EXISTS(SELECT 1 FROM docs WHERE kind IN (` + strings.Join(placeholders, ",") + `) AND dirty = 1 LIMIT 1)`
	if err := d.sql.QueryRow(q, args...).Scan(&exists); err != nil {
		return false, err
	}
	return exists == 1, nil
}

// ---------- kv ----------

func (d *DB) SetKV(key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err = d.sql.Exec(`INSERT INTO kv (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, string(b))
	return err
}

func (d *DB) GetKV(key string, out any) error {
	var s string
	err := d.sql.QueryRow(`SELECT value FROM kv WHERE key = ?`, key).Scan(&s)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(s), out)
}

func (d *DB) DeleteKV(key string) error {
	if d == nil {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sql.Exec(`DELETE FROM kv WHERE key = ?`, key)
	return err
}

func (d *DB) DeleteKVPrefix(prefix string) error {
	if d == nil || prefix == "" {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sql.Exec(`DELETE FROM kv WHERE key LIKE ? ESCAPE '\'`, escapeSQLLike(prefix)+"%")
	return err
}

func escapeSQLLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

// Stats summarizes the local library for the home page.
func (d *DB) Stats() map[string]int {
	out := map[string]int{}
	var n int
	d.sql.QueryRow(`SELECT COUNT(*) FROM runs WHERE deleted_at = ''`).Scan(&n)
	out["runs"] = n
	d.sql.QueryRow(`SELECT COUNT(*) FROM images i JOIN runs r ON r.id = i.run_id WHERE i.status = 'done' AND r.deleted_at = ''`).Scan(&n)
	out["images"] = n
	d.sql.QueryRow(`SELECT COALESCE(SUM(cost_cents),0) FROM runs WHERE deleted_at = ''`).Scan(&n)
	out["costCents"] = n
	return out
}

// PathRewriteStats reports how many database rows were updated when migrating
// a storage directory from one location to another.
type PathRewriteStats struct {
	Runs   int `json:"runs"`
	Images int `json:"images"`
	Docs   int `json:"docs"`
}

// RewritePathPrefix rewrites all stored file paths under oldRoot to point to
// newRoot across runs, images, and docs JSON payloads inside one transaction.
func (d *DB) RewritePathPrefix(oldRoot, newRoot string) (PathRewriteStats, error) {
	var stats PathRewriteStats
	oldClean := filepath.Clean(strings.TrimSpace(oldRoot))
	newClean := filepath.Clean(strings.TrimSpace(newRoot))
	if oldClean == "" || newClean == "" || samePathRoot(oldClean, newClean) {
		return stats, nil
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	tx, err := d.sql.Begin()
	if err != nil {
		return stats, err
	}
	defer tx.Rollback()

	// 1. Update runs.dir
	type idDir struct {
		id, dir string
	}
	var runUpdates []idDir
	if rows, err := tx.Query(`SELECT id, dir FROM runs WHERE dir != ''`); err != nil {
		return stats, err
	} else {
		for rows.Next() {
			var id, dir string
			if err := rows.Scan(&id, &dir); err != nil {
				rows.Close()
				return stats, err
			}
			if next, changed := RewritePath(dir, oldClean, newClean); changed {
				runUpdates = append(runUpdates, idDir{id: id, dir: next})
			}
		}
		rows.Close()
	}
	for _, u := range runUpdates {
		if _, err := tx.Exec(`UPDATE runs SET dir = ? WHERE id = ?`, u.dir, u.id); err != nil {
			return stats, err
		}
		stats.Runs++
	}

	// 2. Update images.path and images.thumb
	type imgUpd struct {
		id, path, thumb string
	}
	var imgUpdates []imgUpd
	if rows, err := tx.Query(`SELECT id, path, thumb FROM images WHERE path != '' OR thumb != ''`); err != nil {
		return stats, err
	} else {
		for rows.Next() {
			var id, p, th string
			if err := rows.Scan(&id, &p, &th); err != nil {
				rows.Close()
				return stats, err
			}
			nextP, c1 := RewritePath(p, oldClean, newClean)
			nextTh, c2 := RewritePath(th, oldClean, newClean)
			if c1 || c2 {
				imgUpdates = append(imgUpdates, imgUpd{id: id, path: nextP, thumb: nextTh})
			}
		}
		rows.Close()
	}
	for _, u := range imgUpdates {
		if _, err := tx.Exec(`UPDATE images SET path = ?, thumb = ? WHERE id = ?`, u.path, u.thumb, u.id); err != nil {
			return stats, err
		}
		stats.Images++
	}

	// 3. Update any local file paths embedded inside docs.data JSON (canvas, articles, recipes, etc.)
	type docUpd struct {
		kind, id, data string
	}
	var docUpdates []docUpd
	if rows, err := tx.Query(`SELECT kind, id, data FROM docs WHERE data != '' AND data != '{}'`); err != nil {
		return stats, err
	} else {
		for rows.Next() {
			var kind, id, data string
			if err := rows.Scan(&kind, &id, &data); err != nil {
				rows.Close()
				return stats, err
			}
			encoded, err := RewriteRootJSON([]byte(data), oldClean, newClean)
			if err != nil || string(encoded) == data {
				continue
			}
			docUpdates = append(docUpdates, docUpd{kind: kind, id: id, data: string(encoded)})
		}
		rows.Close()
	}
	docKinds := map[string]bool{}
	for _, u := range docUpdates {
		if _, err := tx.Exec(`UPDATE docs SET data = ? WHERE kind = ? AND id = ?`, u.data, u.kind, u.id); err != nil {
			return stats, err
		}
		docKinds[u.kind] = true
		stats.Docs++
	}

	if err := tx.Commit(); err != nil {
		return stats, err
	}
	if stats.Docs > 0 {
		d.bumpDocKinds(docKinds)
	}
	if stats.Runs > 0 || stats.Images > 0 {
		d.invalidateWorksFacets()
	}
	return stats, nil
}

// HasImagePath reports whether cleanPath is explicitly recorded as an existing
// image path or thumbnail in the local images table (#860). Used as an exact
// single-file fallback by serveLocal so historical works stay viewable even if
// settings.json loses LegacyWorksDirs after a reset or migration.
func (s *DB) HasImagePath(p string) bool {
	if s == nil || s.sql == nil {
		return false
	}
	clean := filepath.Clean(strings.TrimSpace(p))
	if clean == "" || clean == "." {
		return false
	}
	slash := filepath.ToSlash(clean)
	var one int
	if runtime.GOOS == "windows" {
		err := s.sql.QueryRow(
			`SELECT 1 FROM images
			 WHERE LOWER(path) = LOWER(?) OR LOWER(path) = LOWER(?)
			    OR LOWER(thumb) = LOWER(?) OR LOWER(thumb) = LOWER(?)
			 LIMIT 1`,
			clean, slash, clean, slash,
		).Scan(&one)
		return err == nil && one == 1
	}
	err := s.sql.QueryRow(
		`SELECT 1 FROM images
		 WHERE path = ? OR path = ? OR thumb = ? OR thumb = ?
		 LIMIT 1`,
		clean, slash, clean, slash,
	).Scan(&one)
	return err == nil && one == 1
}

// RewritePath replaces oldRoot prefix with newRoot if p equals oldRoot or is a
// child path under oldRoot (case-insensitive on Windows).
func RewritePath(p, oldRoot, newRoot string) (string, bool) {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return p, false
	}
	cleanP := filepath.Clean(trimmed)
	cleanOld := filepath.Clean(oldRoot)
	cleanNew := filepath.Clean(newRoot)

	cmpP, cmpOld := cleanP, cleanOld
	if runtime.GOOS == "windows" {
		cmpP = strings.ToLower(cmpP)
		cmpOld = strings.ToLower(cmpOld)
	}
	if cmpP == cmpOld {
		return cleanNew, true
	}
	prefix := cmpOld
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	if strings.HasPrefix(cmpP, prefix) {
		rel := cleanP[len(cleanOld):]
		rel = strings.TrimLeft(rel, `/\`)
		return filepath.Join(cleanNew, rel), true
	}
	return p, false
}

func samePathRoot(a, b string) bool {
	ca, cb := filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

func rewriteJSONPaths(v any, oldRoot, newRoot string) (any, bool) {
	switch x := v.(type) {
	case string:
		return RewritePath(x, oldRoot, newRoot)
	case []any:
		changed := false
		for i, elem := range x {
			if nv, c := rewriteJSONPaths(elem, oldRoot, newRoot); c {
				x[i] = nv
				changed = true
			}
		}
		return x, changed
	case map[string]any:
		changed := false
		for k, val := range x {
			if nv, c := rewriteJSONPaths(val, oldRoot, newRoot); c {
				x[k] = nv
				changed = true
			}
		}
		return x, changed
	default:
		return v, false
	}
}
