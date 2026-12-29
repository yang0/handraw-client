package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Works organization layer: virtual collections (many-to-many folders), freeform
// tags, smart view counts, and metadata facets stored purely in SQLite so
// physical work files are never moved or broken (#862).

const worksOrgSchema = `
CREATE TABLE IF NOT EXISTS work_collections (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  color TEXT NOT NULL DEFAULT '#B74227',
  icon TEXT NOT NULL DEFAULT '📁',
  sort_order INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS work_collection_items (
  collection_id TEXT NOT NULL,
  run_id TEXT NOT NULL,
  added_at TEXT NOT NULL,
  PRIMARY KEY (collection_id, run_id)
);
CREATE INDEX IF NOT EXISTS idx_work_collection_items_run ON work_collection_items(run_id);
CREATE TABLE IF NOT EXISTS work_tags (
  run_id TEXT NOT NULL,
  tag TEXT NOT NULL,
  created_at TEXT NOT NULL,
  PRIMARY KEY (run_id, tag)
);
CREATE INDEX IF NOT EXISTS idx_work_tags_tag ON work_tags(tag);
`

type WorkCollection struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Color     string `json:"color"`
	Icon      string `json:"icon"`
	SortOrder int    `json:"sortOrder"`
	RunCount  int    `json:"runCount"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}

type WorkTagCount struct {
	Tag   string `json:"tag"`
	Count int    `json:"count"`
}

type WorkFacetItem struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Count int    `json:"count"`
}

type WorksSmartCounts struct {
	All         int `json:"all"`
	Unorganized int `json:"unorganized"`
	Starred     int `json:"starred"`
	Hot         int `json:"hot"`
	Recent7d    int `json:"recent7d"`
	Missing     int `json:"missing"`
	Trash       int `json:"trash"`
}

type WorksFacets struct {
	Smart       WorksSmartCounts `json:"smart"`
	Collections []WorkCollection `json:"collections"`
	Tags        []WorkTagCount   `json:"tags"`
	Styles      []WorkFacetItem  `json:"styles"`
	Models      []WorkFacetItem  `json:"models"`
	Months      []WorkFacetItem  `json:"months"`
	Modes       []WorkFacetItem  `json:"modes"`
}

func normalizeWorkTag(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimLeft(s, "#＃")
	s = strings.TrimSpace(s)
	if len([]rune(s)) > 28 {
		s = string([]rune(s)[:28])
	}
	return s
}

func normalizeCollectionColor(raw string) string {
	c := strings.TrimSpace(raw)
	if len(c) == 7 && c[0] == '#' {
		return c
	}
	return "#B74227"
}

func (d *DB) hydrateRunsOrg(runs []Run) {
	if d == nil || d.sql == nil || len(runs) == 0 {
		return
	}
	ids := make([]string, len(runs))
	for i := range runs {
		ids[i] = runs[i].ID
	}
	colMap := make(map[string][]string, len(runs))
	tagMap := make(map[string][]string, len(runs))

	const chunkSize = 400
	for start := 0; start < len(ids); start += chunkSize {
		end := start + chunkSize
		if end > len(ids) {
			end = len(ids)
		}
		batch := ids[start:end]
		ph := make([]string, len(batch))
		args := make([]any, len(batch))
		for i, id := range batch {
			ph[i] = "?"
			args[i] = id
		}
		inClause := strings.Join(ph, ",")

		if rows, err := d.sql.Query(`SELECT run_id, collection_id FROM work_collection_items WHERE run_id IN (`+inClause+`) ORDER BY added_at ASC`, args...); err == nil {
			for rows.Next() {
				var rid, cid string
				if rows.Scan(&rid, &cid) == nil {
					colMap[rid] = append(colMap[rid], cid)
				}
			}
			rows.Close()
		}
		if rows, err := d.sql.Query(`SELECT run_id, tag FROM work_tags WHERE run_id IN (`+inClause+`) ORDER BY tag ASC`, args...); err == nil {
			for rows.Next() {
				var rid, tg string
				if rows.Scan(&rid, &tg) == nil {
					tagMap[rid] = append(tagMap[rid], tg)
				}
			}
			rows.Close()
		}
	}
	for i := range runs {
		if c := colMap[runs[i].ID]; len(c) > 0 {
			runs[i].CollectionIDs = c
		}
		if t := tagMap[runs[i].ID]; len(t) > 0 {
			runs[i].Tags = t
		}
	}
}

func (d *DB) hydrateRunOrg(r *Run) {
	if r == nil || r.ID == "" {
		return
	}
	slice := []Run{*r}
	d.hydrateRunsOrg(slice)
	r.CollectionIDs = slice[0].CollectionIDs
	r.Tags = slice[0].Tags
}

func (d *DB) ListWorkCollections() ([]WorkCollection, error) {
	rows, err := d.sql.Query(`
SELECT c.id, c.name, c.color, c.icon, c.sort_order, c.created_at, c.updated_at,
       COUNT(DISTINCT CASE
         WHEN r.id IS NOT NULL AND r.deleted_at = ''
              AND EXISTS (SELECT 1 FROM images i WHERE i.run_id = r.id AND i.status = 'done' AND i.path != '')
         THEN r.id ELSE NULL END) AS run_cnt
FROM work_collections c
LEFT JOIN work_collection_items wci ON wci.collection_id = c.id
LEFT JOIN runs r ON r.id = wci.run_id
GROUP BY c.id
ORDER BY c.sort_order ASC, c.created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WorkCollection{}
	for rows.Next() {
		var c WorkCollection
		if err := rows.Scan(&c.ID, &c.Name, &c.Color, &c.Icon, &c.SortOrder, &c.CreatedAt, &c.UpdatedAt, &c.RunCount); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (d *DB) FindWorkCollectionByName(name string) (WorkCollection, bool, error) {
	clean := strings.TrimSpace(name)
	if clean == "" {
		return WorkCollection{}, false, nil
	}
	var c WorkCollection
	err := d.sql.QueryRow(
		`SELECT id, name, color, icon, sort_order, created_at, updated_at FROM work_collections WHERE LOWER(name) = LOWER(?) LIMIT 1`,
		clean,
	).Scan(&c.ID, &c.Name, &c.Color, &c.Icon, &c.SortOrder, &c.CreatedAt, &c.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return WorkCollection{}, false, nil
	}
	if err != nil {
		return WorkCollection{}, false, err
	}
	return c, true, nil
}

func (d *DB) CreateWorkCollection(name, color, icon string) (WorkCollection, error) {
	clean := strings.TrimSpace(name)
	if clean == "" {
		return WorkCollection{}, fmt.Errorf("作品集名称不能为空")
	}
	if len([]rune(clean)) > 40 {
		clean = string([]rune(clean)[:40])
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.sql.Begin()
	if err != nil {
		return WorkCollection{}, err
	}
	defer tx.Rollback()
	now := Now()
	var maxOrder int
	_ = tx.QueryRow(`SELECT COALESCE(MAX(sort_order), 0) FROM work_collections`).Scan(&maxOrder)
	ic := strings.TrimSpace(icon)
	if ic == "" {
		ic = "📁"
	}
	c := WorkCollection{
		ID:        "col_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12],
		Name:      clean,
		Color:     normalizeCollectionColor(color),
		Icon:      ic,
		SortOrder: maxOrder + 1,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if _, err := tx.Exec(
		`INSERT INTO work_collections(id, name, color, icon, sort_order, created_at, updated_at) VALUES(?,?,?,?,?,?,?)`,
		c.ID, c.Name, c.Color, c.Icon, c.SortOrder, c.CreatedAt, c.UpdatedAt,
	); err != nil {
		return c, err
	}
	if err := tx.Commit(); err != nil {
		return c, err
	}
	d.invalidateWorksFacets()
	return c, nil
}

func (d *DB) UpdateWorkCollection(id, name, color, icon string) (WorkCollection, error) {
	id = strings.TrimSpace(id)
	d.mu.Lock()
	defer d.mu.Unlock()
	var cur WorkCollection
	err := d.sql.QueryRow(`SELECT id, name, color, icon, sort_order, created_at, updated_at FROM work_collections WHERE id = ?`, id).
		Scan(&cur.ID, &cur.Name, &cur.Color, &cur.Icon, &cur.SortOrder, &cur.CreatedAt, &cur.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return cur, ErrNotFound
	}
	if err != nil {
		return cur, err
	}
	if n := strings.TrimSpace(name); n != "" {
		if len([]rune(n)) > 40 {
			n = string([]rune(n)[:40])
		}
		cur.Name = n
	}
	if strings.TrimSpace(color) != "" {
		cur.Color = normalizeCollectionColor(color)
	}
	if strings.TrimSpace(icon) != "" {
		cur.Icon = strings.TrimSpace(icon)
	}
	cur.UpdatedAt = Now()
	_, err = d.sql.Exec(`UPDATE work_collections SET name = ?, color = ?, icon = ?, updated_at = ? WHERE id = ?`,
		cur.Name, cur.Color, cur.Icon, cur.UpdatedAt, cur.ID)
	if err == nil {
		d.invalidateWorksFacets()
	}
	return cur, err
}

// DeleteWorkCollection deletes only the virtual collection and membership links;
// it NEVER deletes any runs, images, or files on disk (#862).
func (d *DB) DeleteWorkCollection(id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return ErrNotFound
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM work_collection_items WHERE collection_id = ?`, id); err != nil {
		return err
	}
	res, err := tx.Exec(`DELETE FROM work_collections WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	d.invalidateWorksFacets()
	return nil
}

func (d *DB) AddRunsToCollection(collectionID string, runIDs []string) (int, error) {
	collectionID = strings.TrimSpace(collectionID)
	d.mu.Lock()
	defer d.mu.Unlock()
	var exists int
	if err := d.sql.QueryRow(`SELECT 1 FROM work_collections WHERE id = ?`, collectionID).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrNotFound
		}
		return 0, err
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	now := Now()
	added := 0
	for _, rid := range runIDs {
		rid = strings.TrimSpace(rid)
		if rid == "" {
			continue
		}
		res, err := tx.Exec(`INSERT OR IGNORE INTO work_collection_items(collection_id, run_id, added_at) VALUES(?,?,?)`, collectionID, rid, now)
		if err != nil {
			return 0, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			added++
		}
	}
	_, _ = tx.Exec(`UPDATE work_collections SET updated_at = ? WHERE id = ?`, now, collectionID)
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	if added > 0 {
		d.invalidateWorksFacets()
	}
	return added, nil
}

func (d *DB) RemoveRunsFromCollection(collectionID string, runIDs []string) (int, error) {
	collectionID = strings.TrimSpace(collectionID)
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	removed := 0
	for _, rid := range runIDs {
		rid = strings.TrimSpace(rid)
		if rid == "" {
			continue
		}
		res, err := tx.Exec(`DELETE FROM work_collection_items WHERE collection_id = ? AND run_id = ?`, collectionID, rid)
		if err != nil {
			return 0, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			removed++
		}
	}
	_, _ = tx.Exec(`UPDATE work_collections SET updated_at = ? WHERE id = ?`, Now(), collectionID)
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	if removed > 0 {
		d.invalidateWorksFacets()
	}
	return removed, nil
}

func (d *DB) ListWorkTags() ([]WorkTagCount, error) {
	rows, err := d.sql.Query(`
SELECT wt.tag, COUNT(DISTINCT wt.run_id) AS cnt
FROM work_tags wt
JOIN runs r ON r.id = wt.run_id
WHERE r.deleted_at = ''
  AND EXISTS (SELECT 1 FROM images i WHERE i.run_id = r.id AND i.status = 'done' AND i.path != '')
GROUP BY wt.tag
ORDER BY cnt DESC, wt.tag ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WorkTagCount{}
	for rows.Next() {
		var item WorkTagCount
		if err := rows.Scan(&item.Tag, &item.Count); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (d *DB) BatchUpdateRunTags(runIDs []string, addTags, removeTags []string) error {
	if len(runIDs) == 0 {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := Now()
	for _, rid := range runIDs {
		rid = strings.TrimSpace(rid)
		if rid == "" {
			continue
		}
		for _, t := range addTags {
			nt := normalizeWorkTag(t)
			if nt == "" {
				continue
			}
			if _, err := tx.Exec(`INSERT OR IGNORE INTO work_tags(run_id, tag, created_at) VALUES(?,?,?)`, rid, nt, now); err != nil {
				return err
			}
		}
		for _, t := range removeTags {
			nt := normalizeWorkTag(t)
			if nt == "" {
				continue
			}
			if _, err := tx.Exec(`DELETE FROM work_tags WHERE run_id = ? AND tag = ?`, rid, nt); err != nil {
				return err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	d.invalidateWorksFacets()
	return nil
}

func (d *DB) BatchSetStarred(runIDs []string, starred bool) (int, error) {
	if len(runIDs) == 0 {
		return 0, nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	val := 0
	if starred {
		val = 1
	}
	now := Now()
	updated := 0
	for _, rid := range runIDs {
		rid = strings.TrimSpace(rid)
		if rid == "" {
			continue
		}
		res, err := tx.Exec(`UPDATE runs SET starred = ?, updated_at = ? WHERE id = ? AND deleted_at = ''`, val, now, rid)
		if err != nil {
			return 0, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			updated++
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	if updated > 0 {
		d.invalidateWorksFacets()
	}
	return updated, nil
}

func extractStyleCodesFromRecipe(raw string) []string {
	if raw == "" || raw == "{}" {
		return nil
	}
	var m map[string]any
	if json.Unmarshal([]byte(raw), &m) != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	add := func(v string) {
		v = strings.TrimSpace(v)
		if v == "" || seen[strings.ToUpper(v)] {
			return
		}
		seen[strings.ToUpper(v)] = true
		out = append(out, v)
	}
	for _, key := range []string{"style", "style1", "style2"} {
		if s, ok := m[key].(string); ok {
			add(s)
		}
	}
	if arr, ok := m["styleIds"].([]any); ok {
		for _, item := range arr {
			if s, ok := item.(string); ok {
				add(s)
			}
		}
	}
	return out
}

func (d *DB) invalidateWorksFacets() {
	if d == nil {
		return
	}
	d.facetsMu.Lock()
	d.facetsGen++
	d.facetsValid = false
	d.facetsCache = WorksFacets{}
	d.facetsMu.Unlock()
}

func cloneWorksFacets(src WorksFacets) WorksFacets {
	dst := WorksFacets{
		Smart: src.Smart,
	}
	if src.Collections != nil {
		dst.Collections = make([]WorkCollection, len(src.Collections))
		copy(dst.Collections, src.Collections)
	}
	if src.Tags != nil {
		dst.Tags = make([]WorkTagCount, len(src.Tags))
		copy(dst.Tags, src.Tags)
	}
	if src.Styles != nil {
		dst.Styles = make([]WorkFacetItem, len(src.Styles))
		copy(dst.Styles, src.Styles)
	}
	if src.Models != nil {
		dst.Models = make([]WorkFacetItem, len(src.Models))
		copy(dst.Models, src.Models)
	}
	if src.Months != nil {
		dst.Months = make([]WorkFacetItem, len(src.Months))
		copy(dst.Months, src.Months)
	}
	if src.Modes != nil {
		dst.Modes = make([]WorkFacetItem, len(src.Modes))
		copy(dst.Modes, src.Modes)
	}
	return dst
}

// GetWorksFacets returns cached works facet counts with defensive copying and
// generation-guarded invalidation on every run/image/org mutation (#958).
func (d *DB) GetWorksFacets() (WorksFacets, error) {
	if d == nil || d.sql == nil {
		return WorksFacets{}, nil
	}
	d.facetsMu.RLock()
	if d.facetsValid && time.Since(d.facetsAt) < time.Minute {
		cp := cloneWorksFacets(d.facetsCache)
		d.facetsMu.RUnlock()
		return cp, nil
	}
	genBefore := d.facetsGen
	d.facetsMu.RUnlock()

	out, err := d.computeWorksFacets()
	if err != nil {
		return out, err
	}

	d.facetsMu.Lock()
	if d.facetsGen == genBefore {
		d.facetsCache = cloneWorksFacets(out)
		d.facetsValid = true
		d.facetsAt = time.Now()
	}
	d.facetsMu.Unlock()
	return out, nil
}

func (d *DB) computeWorksFacets() (WorksFacets, error) {
	var out WorksFacets
	var err error
	out.Collections, err = d.ListWorkCollections()
	if err != nil {
		return out, err
	}
	out.Tags, err = d.ListWorkTags()
	if err != nil {
		return out, err
	}

	cutoff7d := time.Now().UTC().AddDate(0, 0, -7).Format(time.RFC3339Nano)
	rows, err := d.sql.Query(`
SELECT r.id, r.created_at, r.mode, r.model, r.model_label, r.starred, r.recipe, r.meta,
       EXISTS(SELECT 1 FROM work_collection_items wci WHERE wci.run_id = r.id) AS has_col
FROM runs r
WHERE r.deleted_at = ''
  AND EXISTS (SELECT 1 FROM images i WHERE i.run_id = r.id AND i.status = 'done' AND i.path != '')`)
	if err != nil {
		return out, err
	}
	defer rows.Close()

	styleCounts := map[string]int{}
	modelCounts := map[string]int{}
	modelLabels := map[string]string{}
	monthCounts := map[string]int{}
	modeCounts := map[string]int{}

	for rows.Next() {
		var id, createdAt, mode, model, modelLabel, recipe, meta string
		var starred, hasCol int
		if err := rows.Scan(&id, &createdAt, &mode, &model, &modelLabel, &starred, &recipe, &meta, &hasCol); err != nil {
			return out, err
		}
		out.Smart.All++
		if hasCol == 0 {
			out.Smart.Unorganized++
		}
		if starred != 0 {
			out.Smart.Starred++
		}
		if createdAt >= cutoff7d {
			out.Smart.Recent7d++
		}
		if strings.Contains(meta, `"rating":"hot"`) || strings.Contains(meta, `"rating": "hot"`) {
			out.Smart.Hot++
		}
		if len(createdAt) >= 7 {
			monthCounts[createdAt[:7]]++
		}
		if mode != "" {
			modeCounts[mode]++
		}
		if mk := strings.TrimSpace(model); mk != "" {
			modelCounts[mk]++
			if modelLabels[mk] == "" {
				lbl := strings.TrimSpace(modelLabel)
				if lbl == "" {
					lbl = mk
				}
				modelLabels[mk] = lbl
			}
		}
		for _, sc := range extractStyleCodesFromRecipe(recipe) {
			styleCounts[sc]++
		}
	}
	if err := rows.Err(); err != nil {
		return out, err
	}

	toSortedFacets := func(counts map[string]int, labels map[string]string, limit int, sortByKeyDesc bool) []WorkFacetItem {
		arr := make([]WorkFacetItem, 0, len(counts))
		for k, c := range counts {
			lbl := k
			if labels != nil && labels[k] != "" {
				lbl = labels[k]
			}
			arr = append(arr, WorkFacetItem{Key: k, Label: lbl, Count: c})
		}
		sort.Slice(arr, func(i, j int) bool {
			if sortByKeyDesc {
				return arr[i].Key > arr[j].Key
			}
			if arr[i].Count != arr[j].Count {
				return arr[i].Count > arr[j].Count
			}
			return arr[i].Key < arr[j].Key
		})
		if limit > 0 && len(arr) > limit {
			arr = arr[:limit]
		}
		return arr
	}

	out.Styles = toSortedFacets(styleCounts, nil, 30, false)
	out.Models = toSortedFacets(modelCounts, modelLabels, 20, false)
	out.Months = toSortedFacets(monthCounts, nil, 24, true)
	out.Modes = toSortedFacets(modeCounts, map[string]string{
		"quick": "快门", "single": "单图", "series": "系列", "article": "文章配图", "canvas": "画布", "edit": "修订",
	}, 10, false)
	_ = d.sql.QueryRow(`SELECT COUNT(*) FROM runs WHERE deleted_at != ''`).Scan(&out.Smart.Trash)
	return out, nil
}
