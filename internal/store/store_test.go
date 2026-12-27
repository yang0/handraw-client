package store

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStoreBatchImagesLikeEscapeAndActiveImages(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	r1 := &Run{ID: "run_1", Mode: "single", Title: "猫和雨夜", Status: "done"}
	if err := db.InsertRun(r1, []Image{
		{ID: "img_1a", Idx: 0, Status: "done", Path: "a.png"},
		{ID: "img_1b", Idx: 1, Status: "queued", Path: ""},
	}); err != nil {
		t.Fatal(err)
	}

	r2 := &Run{ID: "run_2", Mode: "single", Title: "50% 折扣海报", Status: "running"}
	if err := db.InsertRun(r2, []Image{
		{ID: "img_2a", Idx: 0, Status: "running", Path: ""},
	}); err != nil {
		t.Fatal(err)
	}

	r3 := &Run{ID: "run_3", Mode: "single", Title: "a_b 网格", Status: "done"}
	if err := db.InsertRun(r3, nil); err != nil {
		t.Fatal(err)
	}

	// 1. Batched ListRuns loads all images cleanly without N+1.
	runs, total, err := db.ListRuns(RunQuery{Limit: 10})
	if err != nil || total != 3 || len(runs) != 3 {
		t.Fatalf("ListRuns all: total=%d len=%d err=%v", total, len(runs), err)
	}
	byID := map[string]Run{}
	for _, r := range runs {
		byID[r.ID] = r
	}
	if len(byID["run_1"].Images) != 2 || byID["run_1"].Images[0].ID != "img_1a" || byID["run_1"].Images[1].ID != "img_1b" {
		t.Fatalf("run_1 images mismatch: %+v", byID["run_1"].Images)
	}
	if len(byID["run_3"].Images) != 0 {
		t.Fatalf("run_3 should have 0 images, got %+v", byID["run_3"].Images)
	}

	// 2. Short LIKE search escapes '%' and '_' wildcards properly (#177).
	pctRuns, pctTotal, err := db.ListRuns(RunQuery{Search: "%"})
	if err != nil || pctTotal != 1 || len(pctRuns) != 1 || pctRuns[0].ID != "run_2" {
		t.Fatalf("search '%%' must match only literal '%%', got total=%d runs=%+v err=%v", pctTotal, pctRuns, err)
	}
	usRuns, usTotal, err := db.ListRuns(RunQuery{Search: "_"})
	if err != nil || usTotal != 1 || len(usRuns) != 1 || usRuns[0].ID != "run_3" {
		t.Fatalf("search '_' must match only literal '_', got total=%d runs=%+v err=%v", usTotal, usRuns, err)
	}

	// 3. ActiveImages returns queued/running images in a single query.
	active, err := db.ActiveImages()
	if err != nil || len(active) != 2 {
		t.Fatalf("ActiveImages expected 2 active images, got %d (err=%v)", len(active), err)
	}
	if active[0].ID != "img_1b" || active[1].ID != "img_2a" {
		t.Fatalf("unexpected active image order: %+v", active)
	}

	// 4. SoftDeleteRun hides deleted run from ListRuns.
	if err := db.SoftDeleteRun("run_3"); err != nil {
		t.Fatal(err)
	}
	_, totalAfter, err := db.ListRuns(RunQuery{})
	if err != nil || totalAfter != 2 {
		t.Fatalf("expected 2 runs after soft delete, got %d (err=%v)", totalAfter, err)
	}
}

func TestStoreOpenEscapesSpecialPathCharsInDSN(t *testing.T) {
	got := sqliteFileDSN(`/tmp/a#b?c%20d/handraw.db`)
	want := `file:/tmp/a%23b%3Fc%2520d/handraw.db?_pragma=busy_timeout(5000)`
	if got != want {
		t.Fatalf("sqliteFileDSN = %q, want %q", got, want)
	}
	// Open a real DB inside a directory with '#' and '%' characters.
	specialDir := filepath.Join(t.TempDir(), "user#1%20data")
	dbPath := filepath.Join(specialDir, "handraw.db")
	if err := os.MkdirAll(specialDir, 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open(%q) failed: %v", dbPath, err)
	}
	defer db.Close()
	if err := db.SetKV("k", "v"); err != nil {
		t.Fatalf("SetKV failed on special path DB: %v", err)
	}
}

func TestStoreOpenFailsFastOnReadOnlyDatabase(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "ro.sqlite")
	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("initial Open failed: %v", err)
	}
	_ = db.SetKV("hello", "world")
	_ = db.Close()

	if err := os.Chmod(dbPath, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dbPath, 0o644) })

	if db2, err := Open(dbPath); err == nil {
		_ = db2.Close()
		t.Fatalf("expected Open on read-only DB %q to fail fast", dbPath)
	}
}

func TestStoreBatch2HelpersIndexesAndFacetsCache_958(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "batch2.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// 1. Verify nil DB DocsKindVersion safety.
	var nilDB *DB
	if nilDB.DocsKindVersion("viral") != 0 {
		t.Fatalf("expected nil DB DocsKindVersion == 0")
	}

	// 2. Verify composite indexes exist.
	wantIndexes := []string{
		"idx_runs_deleted_created",
		"idx_runs_parent",
		"idx_images_run_status",
		"idx_docs_kind_deleted_updated",
	}
	for _, idx := range wantIndexes {
		var name string
		if err := db.sql.QueryRow(`SELECT name FROM sqlite_master WHERE type='index' AND name=?`, idx).Scan(&name); err != nil {
			t.Fatalf("missing index %s: %v", idx, err)
		}
	}

	// 3. ListRunsByParent returns only non-deleted direct children, with images hydrated.
	if err := db.InsertRun(&Run{ID: "parent_1", Mode: "single", Status: "done"}, []Image{
		{ID: "p1_img", Idx: 0, Status: "done", Path: "p1.png"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.InsertRun(&Run{ID: "child_1", Mode: "edit", ParentID: "parent_1", CreatedAt: "2026-12-01T00:00:00Z", Status: "done"}, []Image{
		{ID: "c1_img", Idx: 0, Status: "done", Path: "c1.png"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.InsertRun(&Run{ID: "child_2", Mode: "edit", ParentID: "parent_1", CreatedAt: "2026-12-02T00:00:00Z", Status: "done"}, []Image{
		{ID: "c2_img", Idx: 0, Status: "done", Path: "c2.png"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.InsertRun(&Run{ID: "child_del", Mode: "edit", ParentID: "parent_1", Status: "done"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := db.SoftDeleteRun("child_del"); err != nil {
		t.Fatal(err)
	}
	children, err := db.ListRunsByParent("parent_1")
	if err != nil {
		t.Fatal(err)
	}
	if len(children) != 2 || children[0].ID != "child_2" || children[1].ID != "child_1" {
		t.Fatalf("unexpected children: %+v", children)
	}
	if len(children[0].Images) != 1 || children[0].Images[0].ID != "c2_img" {
		t.Fatalf("child_2 images not hydrated: %+v", children[0].Images)
	}
	if empty, err := db.ListRunsByParent(""); err != nil || len(empty) != 0 {
		t.Fatalf("empty parentID should return empty slice, got len=%d err=%v", len(empty), err)
	}

	// 4. ImagesByIDs dedupes and returns matching images.
	gotImgs, err := db.ImagesByIDs([]string{"c2_img", "p1_img", "c2_img", "missing", ""})
	if err != nil {
		t.Fatal(err)
	}
	if len(gotImgs) != 2 || gotImgs["p1_img"].RunID != "parent_1" || gotImgs["c2_img"].RunID != "child_2" {
		t.Fatalf("unexpected ImagesByIDs result: %+v", gotImgs)
	}

	// 5. DocsKindVersion isolates kinds; HasDirtyDocKinds filters by kind.
	if err := db.PutDoc(storeDoc("viral", "v1", false)); err != nil {
		t.Fatal(err)
	}
	vViral := db.DocsKindVersion("viral")
	vCanvas := db.DocsKindVersion("canvas")
	if vViral != 1 || vCanvas != 0 {
		t.Fatalf("unexpected initial kind versions: viral=%d canvas=%d", vViral, vCanvas)
	}
	if err := db.PutDoc(storeDoc("canvas", "c1", true)); err != nil {
		t.Fatal(err)
	}
	if db.DocsKindVersion("viral") != vViral || db.DocsKindVersion("canvas") != 1 {
		t.Fatalf("non-viral write must not bump viral version: viral=%d canvas=%d", db.DocsKindVersion("viral"), db.DocsKindVersion("canvas"))
	}
	if dirty, err := db.HasDirtyDocKinds("style", "layout", "recipe"); err != nil || dirty {
		t.Fatalf("expected no dirty sync docs, got dirty=%v err=%v", dirty, err)
	}
	if dirty, err := db.HasDirtyDocKinds("canvas"); err != nil || !dirty {
		t.Fatalf("expected dirty canvas doc, got dirty=%v err=%v", dirty, err)
	}
	if dirty, err := db.HasDirtyDocKinds(); err != nil || dirty {
		t.Fatalf("expected false for empty kinds, got dirty=%v err=%v", dirty, err)
	}

	// 6. GetWorksFacets caches, returns defensive copies, and invalidates on mutation.
	f1, err := db.GetWorksFacets()
	if err != nil {
		t.Fatal(err)
	}
	if f1.Smart.All != 3 {
		t.Fatalf("expected 3 runs with done images, got %d", f1.Smart.All)
	}
	if len(f1.Modes) > 0 {
		f1.Modes[0].Count = 99999
	}
	f2, err := db.GetWorksFacets()
	if err != nil {
		t.Fatal(err)
	}
	if len(f2.Modes) > 0 && f2.Modes[0].Count == 99999 {
		t.Fatalf("GetWorksFacets must return defensive copies")
	}
	if err := db.UpdateRun("child_1", map[string]any{"starred": true}); err != nil {
		t.Fatal(err)
	}
	f3, err := db.GetWorksFacets()
	if err != nil {
		t.Fatal(err)
	}
	if f3.Smart.Starred != 1 {
		t.Fatalf("expected facets invalidated after UpdateRun(starred=true), got starred=%d", f3.Smart.Starred)
	}
	if _, err := db.BatchSetStarred([]string{"child_2"}, true); err != nil {
		t.Fatal(err)
	}
	f4, err := db.GetWorksFacets()
	if err != nil {
		t.Fatal(err)
	}
	if f4.Smart.Starred != 2 {
		t.Fatalf("expected facets invalidated after BatchSetStarred, got starred=%d", f4.Smart.Starred)
	}
}

func storeDoc(kind, id string, dirty bool) *Doc {
	return &Doc{Kind: kind, ID: id, Name: id, Dirty: dirty}
}
