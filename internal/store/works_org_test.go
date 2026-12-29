package store

import (
	"fmt"
	"path/filepath"
	"sync"
	"testing"
)

func TestWorksOrgConcurrentWritesSerialized(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "works_org_concurrent.db")
	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer db.Close()

	const runCount = 12
	runIDs := make([]string, runCount)
	for i := 0; i < runCount; i++ {
		rid := fmt.Sprintf("run_conc_%02d", i)
		runIDs[i] = rid
		if err := db.InsertRun(&Run{
			ID:     rid,
			Mode:   "single",
			Title:  fmt.Sprintf("作品 %d", i),
			Status: "done",
		}, []Image{
			{
				ID:     fmt.Sprintf("img_conc_%02d", i),
				RunID:  rid,
				Idx:    0,
				Status: "done",
				Path:   fmt.Sprintf("/tmp/fake_%02d.png", i),
			},
		}); err != nil {
			t.Fatalf("InsertRun %s failed: %v", rid, err)
		}
	}

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers*8)
	cols := make([]WorkCollection, workers)

	// 1. Concurrent CreateWorkCollection: verify zero SQLITE_BUSY and unique sort_order 1..workers.
	for w := 0; w < workers; w++ {
		w := w
		wg.Add(1)
		go func() {
			defer wg.Done()
			col, cErr := db.CreateWorkCollection(fmt.Sprintf("并发作品集-%02d", w), "#B74227", "📁")
			if cErr != nil {
				errs <- fmt.Errorf("CreateWorkCollection(%d): %w", w, cErr)
				return
			}
			cols[w] = col
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatal(e)
	}

	seenOrders := map[int]bool{}
	for _, c := range cols {
		if c.SortOrder < 1 || c.SortOrder > workers {
			t.Fatalf("unexpected SortOrder %d outside 1..%d", c.SortOrder, workers)
		}
		if seenOrders[c.SortOrder] {
			t.Fatalf("duplicate SortOrder %d under concurrent CreateWorkCollection", c.SortOrder)
		}
		seenOrders[c.SortOrder] = true
	}

	// 2. Concurrent mixed mutations across UpdateWorkCollection, Add/RemoveRuns, Tags, Starred, DeleteWorkCollection, and GetWorksFacets.
	errs2 := make(chan error, workers*8)
	for w := 0; w < workers; w++ {
		w := w
		wg.Add(1)
		go func() {
			defer wg.Done()
			col := cols[w]
			if _, err := db.UpdateWorkCollection(col.ID, fmt.Sprintf("已更新-%02d", w), "#286E49", "⭐"); err != nil {
				errs2 <- fmt.Errorf("UpdateWorkCollection(%d): %w", w, err)
				return
			}
			if _, err := db.AddRunsToCollection(col.ID, runIDs); err != nil {
				errs2 <- fmt.Errorf("AddRunsToCollection(%d): %w", w, err)
				return
			}
			if _, err := db.RemoveRunsFromCollection(col.ID, runIDs[:3]); err != nil {
				errs2 <- fmt.Errorf("RemoveRunsFromCollection(%d): %w", w, err)
				return
			}
			if err := db.BatchUpdateRunTags(runIDs, []string{fmt.Sprintf("tag_%d", w%4)}, []string{fmt.Sprintf("tag_%d", (w+1)%4)}); err != nil {
				errs2 <- fmt.Errorf("BatchUpdateRunTags(%d): %w", w, err)
				return
			}
			if _, err := db.BatchSetStarred(runIDs, w%2 == 0); err != nil {
				errs2 <- fmt.Errorf("BatchSetStarred(%d): %w", w, err)
				return
			}
			if _, err := db.GetWorksFacets(); err != nil {
				errs2 <- fmt.Errorf("GetWorksFacets(%d): %w", w, err)
				return
			}
			if w%3 == 0 {
				if err := db.DeleteWorkCollection(col.ID); err != nil {
					errs2 <- fmt.Errorf("DeleteWorkCollection(%d): %w", w, err)
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs2)
	for e := range errs2 {
		t.Fatal(e)
	}

	remaining, err := db.ListWorkCollections()
	if err != nil {
		t.Fatalf("ListWorkCollections failed: %v", err)
	}
	wantRemaining := 0
	for w := 0; w < workers; w++ {
		if w%3 != 0 {
			wantRemaining++
		}
	}
	if len(remaining) != wantRemaining {
		t.Fatalf("remaining collections = %d, want %d", len(remaining), wantRemaining)
	}
}
