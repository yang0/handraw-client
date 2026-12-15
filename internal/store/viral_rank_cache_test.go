package store

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

func TestViralRankCacheCRUDAndPrune(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "rank_cache.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	now := time.Now().UTC()
	entry := ViralRankCacheEntry{
		CacheKey:  "rank.wechat_10w:总排名:2026-12-14",
		Action:    "rank.wechat_10w",
		Scope:     "总排名",
		RankDate:  "2026-12-14",
		Payload:   json.RawMessage(`{"ok":true,"items":[{"title":"爆款一"}]}`),
		ItemCount: 1,
		FetchedAt: now.Format(time.RFC3339),
		ExpiresAt: now.Add(12 * time.Hour).Format(time.RFC3339),
	}
	if err := db.PutViralRankCache(entry); err != nil {
		t.Fatalf("PutViralRankCache: %v", err)
	}

	got, err := db.GetViralRankCache(entry.CacheKey)
	if err != nil || got == nil {
		t.Fatalf("GetViralRankCache: got=%v err=%v", got, err)
	}
	if got.ItemCount != 1 || got.Scope != "总排名" {
		t.Fatalf("unexpected entry: %+v", got)
	}

	meta, err := db.ListViralRankCacheMeta("rank.wechat_10w", "2026-12-14")
	if err != nil || len(meta) != 1 || !meta[0].Fresh {
		t.Fatalf("unexpected meta: %+v err=%v", meta, err)
	}

	// Expired entry reports Fresh=false
	expired := ViralRankCacheEntry{
		CacheKey:  "rank.douyin_surge:全部:2026-12-15",
		Action:    "rank.douyin_surge",
		Scope:     "全部",
		RankDate:  "2026-12-15",
		Payload:   json.RawMessage(`{"ok":true,"items":[]}`),
		FetchedAt: now.Add(-2 * time.Hour).Format(time.RFC3339),
		ExpiresAt: now.Add(-1 * time.Hour).Format(time.RFC3339),
	}
	if err := db.PutViralRankCache(expired); err != nil {
		t.Fatalf("PutViralRankCache expired: %v", err)
	}
	meta2, err := db.ListViralRankCacheMeta("rank.douyin_surge", "")
	if err != nil || len(meta2) != 1 || meta2[0].Fresh {
		t.Fatalf("expected stale meta2, got %+v err=%v", meta2, err)
	}

	// Clear one action leaves the other intact
	n, err := db.ClearViralRankCache("rank.douyin_surge")
	if err != nil || n != 1 {
		t.Fatalf("ClearViralRankCache: n=%d err=%v", n, err)
	}
	if got2, _ := db.GetViralRankCache(entry.CacheKey); got2 == nil {
		t.Fatalf("expected rank.wechat_10w to remain after clearing douyin")
	}
}
