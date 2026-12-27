package viral

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/store"
)

func TestRadarPostsCacheAndInvalidation_949(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "radar-cache-949.sqlite"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	svc := NewRadarService(db, nil, nil, nil, nil)
	now := time.Now().UTC().Format(time.RFC3339)

	acc := &RadarAccount{
		ID:        "acc_1",
		Platform:  PlatformXiaohongshu,
		Engine:    RadarEngineExtension,
		Name:      "测试账号",
		Enabled:   true,
		Status:    RadarStatusOK,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := svc.saveAccount(acc); err != nil {
		t.Fatalf("saveAccount: %v", err)
	}

	p1 := &RadarPost{
		ID:          "rp_1",
		AccountID:   "acc_1",
		Platform:    PlatformXiaohongshu,
		Title:       "第一条",
		PublishedAt: now,
		FetchedAt:   now,
	}
	if err := svc.savePost(p1); err != nil {
		t.Fatalf("savePost p1: %v", err)
	}

	snap1 := svc.loadAllPostsSnapshot()
	if len(snap1) != 1 || snap1[0].ID != "rp_1" {
		t.Fatalf("unexpected snap1: %+v", snap1)
	}
	snap2 := svc.loadAllPostsSnapshot()
	if len(snap2) != 1 || &snap1[0] != &snap2[0] {
		t.Fatalf("expected cached snapshot slice to be reused across reads")
	}

	// Mutating loadAllPosts() defensive copy must not corrupt cached snapshot.
	cp := svc.loadAllPosts()
	cp[0].Title = "mutated"
	if got := svc.loadAllPostsSnapshot()[0].Title; got != "第一条" {
		t.Fatalf("cache corrupted via defensive copy mutation: got %q", got)
	}

	// Non-post doc writes (e.g. account update) must NOT bust the radar posts cache.
	acc.Name = "测试账号更新"
	if err := svc.saveAccount(acc); err != nil {
		t.Fatalf("saveAccount update: %v", err)
	}
	snapAfterAcc := svc.loadAllPostsSnapshot()
	if len(snapAfterAcc) != 1 || &snap1[0] != &snapAfterAcc[0] {
		t.Fatalf("expected account update not to invalidate radar posts cache")
	}

	// savePost invalidates cache.
	p2 := &RadarPost{
		ID:          "rp_2",
		AccountID:   "acc_1",
		Platform:    PlatformXiaohongshu,
		Title:       "第二条",
		PublishedAt: now,
		FetchedAt:   now,
	}
	if err := svc.savePost(p2); err != nil {
		t.Fatalf("savePost p2: %v", err)
	}
	if got := len(svc.loadAllPostsSnapshot()); got != 2 {
		t.Fatalf("expected 2 posts after savePost, got %d", got)
	}

	// DeletePost invalidates cache.
	if err := svc.DeletePost("rp_1"); err != nil {
		t.Fatalf("DeletePost: %v", err)
	}
	if got := len(svc.loadAllPostsSnapshot()); got != 1 {
		t.Fatalf("expected 1 post after DeletePost, got %d", got)
	}

	// DeleteAccount invalidates cache.
	if err := svc.DeleteAccount("acc_1"); err != nil {
		t.Fatalf("DeleteAccount: %v", err)
	}
	if got := len(svc.loadAllPostsSnapshot()); got != 0 {
		t.Fatalf("expected 0 posts after DeleteAccount, got %d", got)
	}
}

func TestRadarCoverCacheStatsTTL_949(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(t.TempDir(), "radar-cover-949.sqlite"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	svc := NewRadarService(db, nil, nil, func() string { return dir }, nil)
	if err := os.WriteFile(filepath.Join(dir, "a.img"), []byte("12345"), 0o600); err != nil {
		t.Fatalf("write a.img: %v", err)
	}
	st1 := svc.Stats()
	if st1.CacheFiles != 1 || st1.CacheBytes != 5 {
		t.Fatalf("expected 1 file / 5 bytes, got %d / %d", st1.CacheFiles, st1.CacheBytes)
	}

	// Writing a new file inside the 5-minute TTL serves the cached measurement.
	if err := os.WriteFile(filepath.Join(dir, "b.img"), []byte("67890"), 0o600); err != nil {
		t.Fatalf("write b.img: %v", err)
	}
	st2 := svc.Stats()
	if st2.CacheFiles != 1 || st2.CacheBytes != 5 {
		t.Fatalf("expected cached stats (1/5) within TTL, got %d / %d", st2.CacheFiles, st2.CacheBytes)
	}

	// Explicit invalidation refreshes immediately.
	svc.InvalidateCoverCacheStats()
	st3 := svc.Stats()
	if st3.CacheFiles != 2 || st3.CacheBytes != 10 {
		t.Fatalf("expected refreshed stats (2/10) after invalidation, got %d / %d", st3.CacheFiles, st3.CacheBytes)
	}
}

func TestRadarListPostsLimitOneAndSnapshot_949(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "radar-limit1-949.sqlite"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	svc := NewRadarService(db, nil, nil, nil, nil)
	base := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

	acc := &RadarAccount{
		ID:        "acc_x",
		Platform:  PlatformXiaohongshu,
		Engine:    RadarEngineExtension,
		Name:      "排序测试",
		Enabled:   true,
		Status:    RadarStatusOK,
		CreatedAt: base.Format(time.RFC3339),
		UpdatedAt: base.Format(time.RFC3339),
	}
	if err := svc.saveAccount(acc); err != nil {
		t.Fatalf("saveAccount: %v", err)
	}

	posts := []RadarPost{
		{
			ID: "rp_a", AccountID: "acc_x", Platform: PlatformXiaohongshu, Title: "A",
			PublishedAt: base.Add(1 * time.Hour).Format(time.RFC3339), FetchedAt: base.Format(time.RFC3339),
			Metrics: Metrics{Likes: 50, Views: 100, Comments: 3}, Growth24h: 10, OutlierRatio: 1.2,
		},
		{
			ID: "rp_b", AccountID: "acc_x", Platform: PlatformXiaohongshu, Title: "B",
			PublishedAt: base.Add(3 * time.Hour).Format(time.RFC3339), FetchedAt: base.Format(time.RFC3339),
			Metrics: Metrics{Likes: 50, Views: 500, Comments: 1}, Growth24h: 80, OutlierRatio: 2.5,
		},
		{
			ID: "rp_c", AccountID: "acc_x", Platform: PlatformXiaohongshu, Title: "C",
			PublishedAt: base.Add(2 * time.Hour).Format(time.RFC3339), FetchedAt: base.Format(time.RFC3339),
			Metrics: Metrics{Likes: 99, Views: 200, Comments: 20}, Growth24h: 40, OutlierRatio: 3.1,
		},
	}
	for i := range posts {
		if err := svc.savePost(&posts[i]); err != nil {
			t.Fatalf("savePost %s: %v", posts[i].ID, err)
		}
	}

	for _, sortBy := range []string{"", "latest", "likes", "views", "comments", "growth", "outlier"} {
		full := svc.ListPosts(RadarListQuery{SortBy: sortBy, Limit: 10})
		one := svc.ListPosts(RadarListQuery{SortBy: sortBy, Limit: 1})
		if len(one.Posts) != 1 || one.Posts[0].ID != full.Posts[0].ID {
			t.Fatalf("sortBy=%q: limit=1 got %+v, want %q", sortBy, one.Posts, full.Posts[0].ID)
		}
		if one.Total != full.Total || !one.HasMore {
			t.Fatalf("sortBy=%q: unexpected pagination total=%d hasMore=%v", sortBy, one.Total, one.HasMore)
		}
	}

	snapAccs, snapStats, snapHealth := svc.Snapshot()
	if !reflect.DeepEqual(snapAccs, svc.ListAccounts()) {
		t.Fatalf("Snapshot accounts mismatch")
	}
	if !reflect.DeepEqual(snapStats, svc.Stats()) {
		t.Fatalf("Snapshot stats mismatch")
	}
	if !reflect.DeepEqual(snapHealth, svc.ComputeAccountHealthStats()) {
		t.Fatalf("Snapshot health mismatch")
	}
}
