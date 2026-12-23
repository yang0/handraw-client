package store

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

func TestViralRankCache180dMultiVersionArchive(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "test.sqlite"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	now := time.Now().UTC()
	ck := "rank.wechat_10w|科技数码|2026-12-01"

	// Put v1 from 120 days ago (within 180d, expired > 24h)
	v1Fetched := now.Add(-120 * 24 * time.Hour)
	v1Payload := json.RawMessage(`{"items":[{"id":"a1","title":"AI绘画教程第一期","authorName":"作者甲"}]}`)
	if err := db.PutViralArchiveVersion(ViralArchiveVersion{
		CacheKey:   ck,
		SnapshotID: "snap-1",
		RequestID:  "req-1",
		Action:     "rank.wechat_10w",
		Label:      "公众号 10W+ 爆文榜",
		Scope:      "科技数码",
		RankDate:   "2026-12-01",
		Payload:    v1Payload,
		ItemCount:  1,
		FetchedAt:  v1Fetched.Format(time.RFC3339),
		ExpiresAt:  v1Fetched.Add(12 * time.Hour).Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("put v1: %v", err)
	}

	// Put an expired entry from 190 days ago -> should be pruned
	oldFetched := now.Add(-190 * 24 * time.Hour)
	if err := db.PutViralArchiveVersion(ViralArchiveVersion{
		CacheKey:   "rank.wechat_10w|过期测试|2026-01-01",
		SnapshotID: "snap-old",
		Action:     "rank.wechat_10w",
		Scope:      "过期测试",
		RankDate:   "2026-01-01",
		Payload:    json.RawMessage(`{"items":[{"id":"old1","title":"超过半年"}]}`),
		ItemCount:  1,
		FetchedAt:  oldFetched.Format(time.RFC3339),
		ExpiresAt:  oldFetched.Add(12 * time.Hour).Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("put old: %v", err)
	}

	// Put v2 for same cache_key (2 days ago, adding item a2)
	v2Fetched := now.Add(-48 * time.Hour)
	v2Payload := json.RawMessage(`{"items":[{"id":"a1","title":"AI绘画教程第一期","authorName":"作者甲"},{"id":"a2","title":"小红书爆款手绘秘籍","authorName":"作者乙"}]}`)
	if err := db.PutViralArchiveVersion(ViralArchiveVersion{
		CacheKey:   ck,
		SnapshotID: "snap-2",
		RequestID:  "req-2",
		Action:     "rank.wechat_10w",
		Label:      "公众号 10W+ 爆文榜",
		Scope:      "科技数码",
		RankDate:   "2026-12-01",
		Payload:    v2Payload,
		ItemCount:  2,
		FetchedAt:  v2Fetched.Format(time.RFC3339),
		ExpiresAt:  v2Fetched.Add(12 * time.Hour).Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("put v2: %v", err)
	}

	// 120-day item survives, 190-day item pruned
	entries, totalBytes, err := db.ListViralArchiveEntries("all", "", 100)
	if err != nil {
		t.Fatalf("list archive: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected 1 surviving archive entry, got %d", len(entries))
	}
	if totalBytes <= 0 {
		t.Fatalf("expected positive storage bytes, got %d", totalBytes)
	}
	if entries[0].VersionCount != 2 || len(entries[0].Versions) != 2 {
		t.Fatalf("expected 2 versions, got count=%d len=%d", entries[0].VersionCount, len(entries[0].Versions))
	}
	if entries[0].Fresh {
		t.Fatalf("expected 48h-old entry to be archived (Fresh=false)")
	}

	// Get latest version returns prevItemKeys from v1 for diffing
	ver, metas, prevKeys, err := db.GetViralArchiveVersion(ck, "")
	if err != nil || ver == nil {
		t.Fatalf("get latest version: %v", err)
	}
	if ver.SnapshotID != "snap-2" || len(metas) != 2 {
		t.Fatalf("unexpected latest version: snap=%s metas=%d", ver.SnapshotID, len(metas))
	}
	if len(prevKeys) != 1 || prevKeys[0] != "id:a1" {
		t.Fatalf("expected prevKeys=[id:a1], got %v", prevKeys)
	}

	// Switch to older version v1 explicitly
	ver1, _, prevKeys1, err := db.GetViralArchiveVersion(ck, "snap-1")
	if err != nil || ver1 == nil || ver1.SnapshotID != "snap-1" {
		t.Fatalf("expected snap-1, got %+v err=%v", ver1, err)
	}
	if len(prevKeys1) != 0 {
		t.Fatalf("oldest version should have no prevKeys, got %v", prevKeys1)
	}

	// Pinning puts entry at top
	if err := db.SetViralArchivePinned(ck, true); err != nil {
		t.Fatalf("pin: %v", err)
	}
	entriesPinned, _, _ := db.ListViralArchiveEntries("all", "", 100)
	if !entriesPinned[0].Pinned {
		t.Fatalf("expected entry pinned=true")
	}

	// Cross-archive post search finds a2 without cloud calls
	hits, err := db.SearchViralArchiveItems("小红书 手绘", 20)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(hits) != 1 || hits[0].CacheKey != ck {
		t.Fatalf("expected 1 search hit for ck, got %d", len(hits))
	}

	// Delete only latest version -> falls back to v1 in viral_rank_cache
	deleted, err := db.DeleteViralArchive(ck, ver.ID)
	if err != nil || deleted != 1 {
		t.Fatalf("delete v2: deleted=%d err=%v", deleted, err)
	}
	latestAfter, err := db.GetViralRankCache(ck)
	if err != nil || latestAfter == nil || latestAfter.ItemCount != 1 {
		t.Fatalf("expected viral_rank_cache fallback to v1 itemCount=1, got %+v err=%v", latestAfter, err)
	}

	// Delete entire cache_key
	if _, err := db.DeleteViralArchive(ck, ""); err != nil {
		t.Fatalf("delete all for ck: %v", err)
	}
	entriesEmpty, _, _ := db.ListViralArchiveEntries("all", "", 100)
	if len(entriesEmpty) != 0 {
		t.Fatalf("expected 0 entries after delete, got %d", len(entriesEmpty))
	}
}
