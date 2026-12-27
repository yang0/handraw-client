package store

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestBriefingScoreCacheHitAndInvalidation(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "briefing.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Empty lookup returns ErrNotFound
	if _, err := db.GetBriefingItemScore("item_1", "prof_a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}

	// Batch upsert
	err = db.UpsertBriefingItemScores([]BriefingItemScore{
		{
			ItemKey:     "item_1",
			ProfileHash: "prof_a",
			ContentHash: "hash_v1",
			Score:       8.6,
			Reason:      "强反差案例",
			Summary:     "摘要1",
			Angle:       "拆解前后对比图",
			Tags:        []string{"爆款", "爆款", " 视觉 "},
			ModelUsed:   "gpt-test",
		},
		{
			ItemKey:     "item_2",
			ProfileHash: "prof_a",
			ContentHash: "hash_2",
			Score:       7.2,
			Reason:      "有数据",
			Summary:     "摘要2",
			Angle:       "信息图",
			Tags:        nil,
			ModelUsed:   "gpt-test",
		},
	})
	if err != nil {
		t.Fatalf("UpsertBriefingItemScores: %v", err)
	}

	got, err := db.GetBriefingItemScore("item_1", "prof_a")
	if err != nil {
		t.Fatalf("GetBriefingItemScore: %v", err)
	}
	if got.Score != 8.6 || got.ContentHash != "hash_v1" || len(got.Tags) != 2 || got.Tags[0] != "爆款" || got.Tags[1] != "视觉" {
		t.Fatalf("unexpected cached score: %+v", got)
	}

	// Profile isolation: different profile_hash must miss
	if _, err := db.GetBriefingItemScore("item_1", "prof_b"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected profile_hash isolation miss, got %v", err)
	}

	// Batch fetch returns map with non-nil empty tags slice for item_2
	batch, err := db.GetBriefingItemScoresBatch("prof_a", []string{"item_1", "item_2", "missing"})
	if err != nil {
		t.Fatalf("GetBriefingItemScoresBatch: %v", err)
	}
	if len(batch) != 2 {
		t.Fatalf("expected 2 batch hits, got %d", len(batch))
	}
	if batch["item_2"].Tags == nil || len(batch["item_2"].Tags) != 0 {
		t.Fatalf("expected non-nil empty tags slice, got %#v", batch["item_2"].Tags)
	}

	// Upsert same (item_key, profile_hash) with new content_hash updates in place
	if err := db.UpsertBriefingItemScore(BriefingItemScore{
		ItemKey:     "item_1",
		ProfileHash: "prof_a",
		ContentHash: "hash_v2",
		Score:       9.1,
		Reason:      "更新后更强",
	}); err != nil {
		t.Fatalf("update score: %v", err)
	}
	updated, err := db.GetBriefingItemScore("item_1", "prof_a")
	if err != nil {
		t.Fatalf("GetBriefingItemScore after update: %v", err)
	}
	if updated.ContentHash != "hash_v2" || updated.Score != 9.1 {
		t.Fatalf("expected updated score 9.1/hash_v2, got %+v", updated)
	}
}

func TestBriefingRunsCRUDAndLatest(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "briefing_runs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Empty list must return non-nil slice
	empty, err := db.ListBriefingRuns(10)
	if err != nil {
		t.Fatalf("ListBriefingRuns empty: %v", err)
	}
	if empty == nil || len(empty) != 0 {
		t.Fatalf("expected non-nil empty slice, got %#v", empty)
	}

	hasToday, err := db.HasCompletedBriefingRunForDate("2026-12-26")
	if err != nil || hasToday {
		t.Fatalf("expected no completed run yet, has=%v err=%v", hasToday, err)
	}

	// Save older done run, newer done run, and newest error run
	if err := db.SaveBriefingRun(BriefingRunRecord{
		ID:           "brf_20261225_aaa1",
		DateKey:      "2026-12-25",
		ProfileID:    "creator_viral",
		WindowHours:  24,
		Status:       "done",
		ItemCount:    20,
		ClusterCount: 6,
		CachedHits:   5,
		LLMScored:    15,
		PayloadJSON:  `{"id":"brf_20261225_aaa1"}`,
		Markdown:     "# 2026-12-25",
		CreatedAt:    "2026-12-25T08:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveBriefingRun(BriefingRunRecord{
		ID:           "brf_20261226_bbb2",
		DateKey:      "2026-12-26",
		ProfileID:    "ai_tech_radar",
		WindowHours:  24,
		Status:       "done",
		ItemCount:    30,
		ClusterCount: 8,
		CachedHits:   18,
		LLMScored:    12,
		PayloadJSON:  `{"id":"brf_20261226_bbb2"}`,
		Markdown:     "# 2026-12-26",
		CreatedAt:    "2026-12-26T08:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveBriefingRun(BriefingRunRecord{
		ID:          "brf_20261226_err3",
		DateKey:     "2026-12-26",
		ProfileID:   "ai_tech_radar",
		WindowHours: 24,
		Status:      "error",
		Error:       "timeout",
		CreatedAt:   "2026-12-26T09:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	// Latest prefers done over newer error
	latest, err := db.GetLatestBriefingRun()
	if err != nil {
		t.Fatalf("GetLatestBriefingRun: %v", err)
	}
	if latest.ID != "brf_20261226_bbb2" {
		t.Fatalf("expected latest done run brf_20261226_bbb2, got %s", latest.ID)
	}

	// Get by ID returns error run cleanly
	errRun, err := db.GetBriefingRun("brf_20261226_err3")
	if err != nil || errRun.Status != "error" || errRun.Error != "timeout" {
		t.Fatalf("GetBriefingRun error run: %+v err=%v", errRun, err)
	}

	// List newest first
	list, err := db.ListBriefingRuns(14)
	if err != nil || len(list) != 3 {
		t.Fatalf("ListBriefingRuns: len=%d err=%v", len(list), err)
	}
	if list[0].ID != "brf_20261226_err3" || list[1].ID != "brf_20261226_bbb2" || list[2].ID != "brf_20261225_aaa1" {
		t.Fatalf("unexpected run ordering: %+v", []string{list[0].ID, list[1].ID, list[2].ID})
	}

	hasToday, err = db.HasCompletedBriefingRunForDate("2026-12-26")
	if err != nil || !hasToday {
		t.Fatalf("expected completed run for 2026-12-26, has=%v err=%v", hasToday, err)
	}
}

func TestBriefingFeedbackCRUDAndClear(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "briefing_fb.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Empty list is non-nil
	initList, err := db.ListBriefingFeedback(20)
	if err != nil || initList == nil || len(initList) != 0 {
		t.Fatalf("expected non-nil empty feedback slice, got %#v err=%v", initList, err)
	}

	if err := db.SaveBriefingFeedback(BriefingFeedbackRecord{
		ItemKey:  "k_1",
		Title:    "深度评测",
		Platform: "xiaohongshu",
		Verdict:  "up",
		Tags:     []string{"干货"},
		Reason:   "数据扎实",
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveBriefingFeedback(BriefingFeedbackRecord{
		ItemKey:  "k_2",
		Title:    "震惊体水文",
		Platform: "douyin",
		Verdict:  "down",
		Reason:   "标题党",
	}); err != nil {
		t.Fatal(err)
	}
	// Re-voting k_1 replaces previous row rather than duplicating
	if err := db.SaveBriefingFeedback(BriefingFeedbackRecord{
		ItemKey:  "k_1",
		Title:    "深度评测",
		Platform: "xiaohongshu",
		Verdict:  "down",
		Reason:   "改主意了",
	}); err != nil {
		t.Fatal(err)
	}

	fbMap, err := db.GetBriefingFeedbackMap([]string{"k_1", "k_2", "k_3"})
	if err != nil {
		t.Fatal(err)
	}
	if fbMap["k_1"] != "down" || fbMap["k_2"] != "down" || fbMap["k_3"] != "" {
		t.Fatalf("unexpected feedback map: %+v", fbMap)
	}

	list, err := db.ListBriefingFeedback(20)
	if err != nil || len(list) != 2 {
		t.Fatalf("expected 2 deduplicated feedback rows, got %d err=%v", len(list), err)
	}

	// Clear removes row cleanly
	if err := db.SaveBriefingFeedback(BriefingFeedbackRecord{
		ItemKey: "k_1",
		Verdict: "clear",
	}); err != nil {
		t.Fatal(err)
	}
	fbMap, _ = db.GetBriefingFeedbackMap([]string{"k_1", "k_2"})
	if fbMap["k_1"] != "" || fbMap["k_2"] != "down" {
		t.Fatalf("expected k_1 cleared, got %+v", fbMap)
	}
}

func TestBriefingFastSourceChecksAndRunSummaries(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "briefing_fast.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if has, err := db.HasActiveDocKind("viral"); err != nil || has {
		t.Fatalf("expected false for empty viral kind, got has=%v err=%v", has, err)
	}
	if has, err := db.HasAnyViralArchiveVersion(); err != nil || has {
		t.Fatalf("expected false for empty archive versions, got has=%v err=%v", has, err)
	}

	if err := db.PutDoc(&Doc{Kind: "viral", ID: "v1", Name: "test", Data: []byte(`{}`), Deleted: false}); err != nil {
		t.Fatal(err)
	}
	if has, err := db.HasActiveDocKind("viral"); err != nil || !has {
		t.Fatalf("expected true for active viral doc, got has=%v err=%v", has, err)
	}
	if err := db.PutDoc(&Doc{Kind: "viral", ID: "v1", Name: "test", Data: []byte(`{}`), Deleted: true}); err != nil {
		t.Fatal(err)
	}
	if has, err := db.HasActiveDocKind("viral"); err != nil || has {
		t.Fatalf("expected false after soft-delete, got has=%v err=%v", has, err)
	}

	if err := db.SaveBriefingRun(BriefingRunRecord{
		ID:          "brf_sum_1",
		DateKey:     "2026-12-26",
		ProfileID:   "creator_viral",
		EditorID:    "ed_1",
		WindowHours: 24,
		Status:      "done",
		ItemCount:   12,
		ClusterCount: 5,
		PayloadJSON: `{"big":"blob"}`,
		Markdown:    "# huge markdown",
		CreatedAt:   "2026-12-26T08:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	sums, err := db.ListBriefingRunSummaries(14)
	if err != nil {
		t.Fatalf("ListBriefingRunSummaries: %v", err)
	}
	if len(sums) != 1 || sums[0].ID != "brf_sum_1" || sums[0].EditorID != "ed_1" || sums[0].ClusterCount != 5 {
		t.Fatalf("unexpected summaries: %+v", sums)
	}
	if sums[0].PayloadJSON != "" || sums[0].Markdown != "" {
		t.Fatalf("expected heavy blobs omitted from summary, got payload=%q md=%q", sums[0].PayloadJSON, sums[0].Markdown)
	}
}
