package viral

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/store"
)

func TestRecordMetricSnapshotBucketAndCap(t *testing.T) {
	base := time.Date(2026, 12, 24, 1, 0, 0, 0, time.UTC)

	// First snapshot
	snaps := recordMetricSnapshot(nil, 100, Metrics{Likes: 100, Views: 1000}, base)
	if len(snaps) != 1 || snaps[0].Engagement != 100 {
		t.Fatalf("expected 1 snapshot with engagement 100, got %+v", snaps)
	}

	// Poll 10 min later inside 30 min window -> updates latest bucket in place
	snaps = recordMetricSnapshot(snaps, 140, Metrics{Likes: 140, Views: 1400}, base.Add(10*time.Minute))
	if len(snaps) != 1 || snaps[0].Engagement != 140 || snaps[0].Likes != 140 {
		t.Fatalf("expected in-place update inside 30m bucket, got %+v", snaps)
	}

	// Poll 35 min later -> appends new bucket
	for i := 1; i <= 7; i++ {
		snaps = recordMetricSnapshot(snaps, int64(140+i*25), Metrics{Likes: int64(140 + i*25)}, base.Add(time.Duration(i*40)*time.Minute))
	}
	if len(snaps) != maxMetricSnapshots {
		t.Fatalf("expected cap at %d snapshots, got %d", maxMetricSnapshots, len(snaps))
	}
	if snaps[len(snaps)-1].Engagement != 140+7*25 {
		t.Fatalf("expected latest snapshot retained, got %+v", snaps[len(snaps)-1])
	}
}

func TestComputeGrowth24hAndRising(t *testing.T) {
	// Fewer than 2 snapshots -> 0, false
	if g, r := ComputeGrowth24h([]MetricSnapshot{{At: "2026-12-24T00:00:00Z", Engagement: 100}}, 100, 100); g != 0 || r {
		t.Fatalf("expected 0/false with <2 snaps, got %d/%v", g, r)
	}

	base := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	// +120 over 6 hours -> projected +480 / 24h >= baseline*0.35 (35) and >= 50 -> rising
	snaps := []MetricSnapshot{
		{At: base.Format(time.RFC3339), Engagement: 100},
		{At: base.Add(6 * time.Hour).Format(time.RFC3339), Engagement: 220},
	}
	growth, rising := ComputeGrowth24h(snaps, 220, 100)
	if growth != 480 || !rising {
		t.Fatalf("expected projected growth 480 & rising=true, got %d/%v", growth, rising)
	}

	// Small delta (+10 over 24 hours) -> below threshold 50 -> not rising
	smallSnaps := []MetricSnapshot{
		{At: base.Format(time.RFC3339), Engagement: 100},
		{At: base.Add(24 * time.Hour).Format(time.RFC3339), Engagement: 110},
	}
	smallGrowth, smallRising := ComputeGrowth24h(smallSnaps, 110, 100)
	if smallGrowth != 10 || smallRising {
		t.Fatalf("expected growth 10 & rising=false, got %d/%v", smallGrowth, smallRising)
	}
}

func TestRadarIgnorePreservesDedupBaselineAndSort(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "test.sqlite"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	svc := NewRadarService(db, nil, nil, nil, nil)
	acc := RadarAccount{
		ID:       "ra_test",
		Platform: PlatformXiaohongshu,
		Engine:   RadarEngineExtension,
		Name:     "测试博主",
		Enabled:  true,
		Status:   RadarStatusOK,
	}
	if err := svc.saveAccount(&acc); err != nil {
		t.Fatalf("save account: %v", err)
	}

	ckLow := CanonicalKeyFor(PlatformXiaohongshu, "https://www.xiaohongshu.com/explore/ext_low", "ext_low")
	ckFast := CanonicalKeyFor(PlatformXiaohongshu, "https://www.xiaohongshu.com/explore/ext_fast", "ext_fast")
	ckOutlier := CanonicalKeyFor(PlatformXiaohongshu, "https://www.xiaohongshu.com/explore/ext_outlier", "ext_outlier")
	idLow := "rp_" + strings.ReplaceAll(ckLow, ":", "_")
	idFast := "rp_" + strings.ReplaceAll(ckFast, ":", "_")
	idOutlier := "rp_" + strings.ReplaceAll(ckOutlier, ":", "_")
	now := time.Now().UTC()
	posts := []RadarPost{
		{
			ID:              idLow,
			CanonicalKey:    ckLow,
			AccountID:       acc.ID,
			Platform:        PlatformXiaohongshu,
			Title:           "普通日常帖",
			SourceURL:       "https://www.xiaohongshu.com/explore/ext_low",
			PublishedAt:     now.Add(-2 * time.Hour).Format(time.RFC3339),
			FetchedAt:       now.Add(-2 * time.Hour).Format(time.RFC3339),
			Metrics:         Metrics{Likes: 100},
			EngagementScore: 100,
			OutlierRatio:    1.0,
			Growth24h:       20,
			IsRising:        false,
			MetricSnapshots: []MetricSnapshot{
				{At: now.Add(-6 * time.Hour).Format(time.RFC3339), Engagement: 90},
				{At: now.Format(time.RFC3339), Engagement: 100},
			},
		},
		{
			ID:              idFast,
			CanonicalKey:    ckFast,
			AccountID:       acc.ID,
			Platform:        PlatformXiaohongshu,
			Title:           "急速起量帖",
			SourceURL:       "https://www.xiaohongshu.com/explore/ext_fast",
			PublishedAt:     now.Add(-5 * time.Hour).Format(time.RFC3339),
			FetchedAt:       now.Add(-5 * time.Hour).Format(time.RFC3339),
			Metrics:         Metrics{Likes: 280},
			EngagementScore: 280,
			OutlierRatio:    2.8,
			Growth24h:       620,
			IsRising:        true,
			MetricSnapshots: []MetricSnapshot{
				{At: now.Add(-4 * time.Hour).Format(time.RFC3339), Engagement: 120},
				{At: now.Format(time.RFC3339), Engagement: 280},
			},
		},
		{
			ID:              idOutlier,
			CanonicalKey:    ckOutlier,
			AccountID:       acc.ID,
			Platform:        PlatformXiaohongshu,
			Title:           "高爆发黑马帖",
			SourceURL:       "https://www.xiaohongshu.com/explore/ext_outlier",
			PublishedAt:     now.Add(-1 * time.Hour).Format(time.RFC3339),
			FetchedAt:       now.Add(-1 * time.Hour).Format(time.RFC3339),
			Metrics:         Metrics{Likes: 500},
			EngagementScore: 500,
			OutlierRatio:    5.0,
			Growth24h:       180,
			IsRising:        true,
		},
	}
	for i := range posts {
		if err := svc.savePost(&posts[i]); err != nil {
			t.Fatalf("save post %s: %v", posts[i].ID, err)
		}
	}

	// Sort by growth -> idFast first
	growthRes := svc.ListPosts(RadarListQuery{SortBy: "growth"})
	if len(growthRes.Posts) != 3 || growthRes.Posts[0].ID != idFast {
		t.Fatalf("expected %s first when sorting by growth, got %+v", idFast, growthRes.Posts)
	}
	if growthRes.RisingTotal != 2 || growthRes.IgnoredTotal != 0 {
		t.Fatalf("expected rising=2 ignored=0, got rising=%d ignored=%d", growthRes.RisingTotal, growthRes.IgnoredTotal)
	}

	// Sort by outlier -> idOutlier first
	outRes := svc.ListPosts(RadarListQuery{SortBy: "outlier"})
	if outRes.Posts[0].ID != idOutlier {
		t.Fatalf("expected %s first when sorting by outlier, got %s", idOutlier, outRes.Posts[0].ID)
	}

	// OnlyRising filter
	risingRes := svc.ListPosts(RadarListQuery{OnlyRising: true})
	if len(risingRes.Posts) != 2 {
		t.Fatalf("expected 2 rising posts, got %d", len(risingRes.Posts))
	}

	// Ignore idFast -> hidden from default list, visible in OnlyIgnored, IgnoredTotal==1
	if changed := svc.SetPostsIgnored([]string{idFast}, true); changed != 1 {
		t.Fatalf("expected changed=1, got %d", changed)
	}
	afterIgnore := svc.ListPosts(RadarListQuery{})
	if len(afterIgnore.Posts) != 2 || afterIgnore.IgnoredTotal != 1 || afterIgnore.RisingTotal != 1 {
		t.Fatalf("expected 2 visible / 1 ignored / 1 rising after ignore, got total=%d ignored=%d rising=%d",
			len(afterIgnore.Posts), afterIgnore.IgnoredTotal, afterIgnore.RisingTotal)
	}
	for _, p := range afterIgnore.Posts {
		if p.ID == idFast {
			t.Fatalf("ignored post %s should not appear in default list", idFast)
		}
	}
	ignOnly := svc.ListPosts(RadarListQuery{OnlyIgnored: true})
	if len(ignOnly.Posts) != 1 || ignOnly.Posts[0].ID != idFast {
		t.Fatalf("expected %s in OnlyIgnored, got %+v", idFast, ignOnly.Posts)
	}

	// Re-ingest same canonical post -> preserves IsIgnored and snapshots (non-destructive dedup)
	_, err = svc.IngestWorkerReport(RadarWorkerReport{
		AccountID: acc.ID,
		Status:    RadarStatusOK,
		Posts: []RadarWorkerPost{
			{
				ItemID:      "ext_fast",
				Title:       "急速起量帖（更新）",
				SourceURL:   "https://www.xiaohongshu.com/explore/ext_fast",
				PublishedAt: now.Add(-5 * time.Hour).Format(time.RFC3339),
				Metrics:     Metrics{Likes: 310},
			},
		},
	})
	if err != nil {
		t.Fatalf("re-ingest failed: %v", err)
	}
	gotFast, err := svc.GetPost(idFast)
	if err != nil || !gotFast.IsIgnored || len(gotFast.MetricSnapshots) < 2 {
		t.Fatalf("expected re-ingest to preserve IsIgnored & snapshots, got err=%v ignored=%v snaps=%d",
			err, gotFast.IsIgnored, len(gotFast.MetricSnapshots))
	}

	// Restore idFast -> back in default list
	if changed := svc.SetPostsIgnored([]string{idFast}, false); changed != 1 {
		t.Fatalf("expected restore changed=1, got %d", changed)
	}
	restored := svc.ListPosts(RadarListQuery{})
	if len(restored.Posts) != 3 || restored.IgnoredTotal != 0 {
		t.Fatalf("expected 3 visible / 0 ignored after restore, got %d / %d", len(restored.Posts), restored.IgnoredTotal)
	}
}
