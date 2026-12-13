package viral

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/store"
)

func TestCanonicalKeyAndHumanCount(t *testing.T) {
	k1 := CanonicalKeyFor(PlatformXiaohongshu, "https://www.xiaohongshu.com/explore/66ab1234567890abcdef1234?xsec_token=abc&utm_source=x", "")
	k2 := CanonicalKeyFor(PlatformXiaohongshu, "https://www.xiaohongshu.com/discovery/item/66ab1234567890abcdef1234?spm=123", "")
	if k1 != "xhs:66ab1234567890abcdef1234" || k1 != k2 {
		t.Fatalf("expected matching xhs canonical key, got %q vs %q", k1, k2)
	}
	if k := CanonicalKeyFor(PlatformBilibili, "https://www.bilibili.com/video/BV1pTyAz3EHY?spm_id_from=333", ""); k != "bili:BV1pTyAz3EHY" {
		t.Fatalf("expected bili canonical key, got %q", k)
	}
	if k := CanonicalKeyFor(PlatformYouTube, "https://youtu.be/dQw4w9WgXcQ?si=xyz", ""); k != "yt:dQw4w9WgXcQ" {
		t.Fatalf("expected yt canonical key, got %q", k)
	}
	cases := map[string]int64{
		"1.2万":  12000,
		"10万+":  100000,
		"3.5k":  3500,
		"2.4M":  2400000,
		"1,234": 1234,
	}
	for raw, want := range cases {
		if got := ParseHumanCount(raw); got != want {
			t.Fatalf("ParseHumanCount(%q) = %d, want %d", raw, got, want)
		}
	}
}

func TestParseProfileURLAndBatchExtraction(t *testing.T) {
	blob := `
	看看这几个对标博主：
	https://www.douyin.com/user/MS4wLjABAAAA1234567890abcdef?from_tab_name=main
	https://www.xiaohongshu.com/user/profile/5f1234567890abcdef123456
	https://space.bilibili.com/946974/video
	https://www.youtube.com/@OpenAI
	`
	urls := ExtractProfileURLs(blob)
	if len(urls) != 4 {
		t.Fatalf("expected 4 extracted URLs, got %d: %v", len(urls), urls)
	}

	p0, err := ParseProfileURL(urls[0])
	if err != nil || p0.Platform != PlatformDouyin || p0.Engine != RadarEngineExtension || p0.PlatformUserID != "MS4wLjABAAAA1234567890abcdef" {
		t.Fatalf("bad douyin parse: %+v err=%v", p0, err)
	}
	p1, err := ParseProfileURL(urls[1])
	if err != nil || p1.Platform != PlatformXiaohongshu || p1.Engine != RadarEngineExtension || p1.PlatformUserID != "5f1234567890abcdef123456" {
		t.Fatalf("bad xhs parse: %+v err=%v", p1, err)
	}
	p2, err := ParseProfileURL(urls[2])
	if err != nil || p2.Platform != PlatformBilibili || p2.Engine != RadarEngineDirect || p2.PlatformUserID != "946974" {
		t.Fatalf("bad bili parse: %+v err=%v", p2, err)
	}
	p3, err := ParseProfileURL(urls[3])
	if err != nil || p3.Platform != PlatformYouTube || p3.Engine != RadarEngineDirect || p3.ProfileURL != "https://www.youtube.com/@OpenAI" {
		t.Fatalf("bad yt parse: %+v err=%v", p3, err)
	}
	// Single-video share links (e.g. iesdouyin.com/share/video/... from v.douyin.com) must also be accepted.
	p4, err := ParseProfileURL("https://www.iesdouyin.com/share/video/7709401228987354419/?region=CN")
	if err != nil || p4.Platform != PlatformDouyin || !p4.PendingAuthor || p4.ProfileURL != "https://www.douyin.com/video/7709401228987354419" {
		t.Fatalf("bad douyin share video parse: %+v err=%v", p4, err)
	}
	p5, err := ParseProfileURL("https://v.douyin.com/s8xHJrKEdZo/")
	if err != nil || p5.Platform != PlatformDouyin || !p5.NeedsResolve {
		t.Fatalf("bad v.douyin.com parse: %+v err=%v", p5, err)
	}
	// X (Twitter) profile and single-tweet links must resolve to canonical https://x.com/<handle>.
	px1, err := ParseProfileURL("https://x.com/karpathy")
	if err != nil || px1.Platform != PlatformXArticle || px1.Engine != RadarEngineExtension || px1.PlatformUserID != "karpathy" || px1.ProfileURL != "https://x.com/karpathy" {
		t.Fatalf("bad x profile parse: %+v err=%v", px1, err)
	}
	px2, err := ParseProfileURL("https://twitter.com/OpenAI/status/1900000000000000000?s=20")
	if err != nil || px2.Platform != PlatformXArticle || px2.PlatformUserID != "openai" || px2.ProfileURL != "https://x.com/OpenAI" {
		t.Fatalf("bad x status parse: %+v err=%v", px2, err)
	}
	if _, err := ParseProfileURL("https://x.com/home"); err == nil {
		t.Fatalf("expected reserved x.com/home path to be rejected")
	}
}

func TestComputeOutlierRatiosAndHistoryRetention(t *testing.T) {
	posts := []RadarPost{
		{ID: "1", Metrics: Metrics{Likes: 100}},
		{ID: "2", Metrics: Metrics{Likes: 120}},
		{ID: "3", Metrics: Metrics{Likes: 110}},
		{ID: "4", Metrics: Metrics{Likes: 440}}, // 4x above median (~115)
	}
	median := ComputeOutlierRatios(posts)
	if median != 115 {
		t.Fatalf("expected median 115, got %d", median)
	}
	if posts[3].OutlierRatio < 3.5 {
		t.Fatalf("expected breakout outlier ratio >= 3.5, got %.1f", posts[3].OutlierRatio)
	}

	// Test rolling history retention (by days + per-account cap) and cover cache LRU budget.
	tmp := t.TempDir()
	db, err := store.Open(filepath.Join(tmp, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cacheDir := filepath.Join(tmp, "covers")
	_ = os.MkdirAll(cacheDir, 0o755)

	svc := NewRadarService(db, nil, nil, func() string { return cacheDir }, nil)
	_, err = svc.SaveSettings(RadarSettings{
		AutoEnabled:        true,
		IntervalMinutes:    120,
		RetentionDays:      14,
		MaxPostsPerAccount: 15,
		CoverCacheMaxMB:    50,
	})
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	// Seed 18 fresh posts + 2 expired posts (40 days old) for one creator.
	acc := &RadarAccount{
		ID:       "ra_test1",
		Platform: PlatformDouyin,
		Engine:   RadarEngineExtension,
		Name:     "高频博主",
		Enabled:  true,
		Status:   RadarStatusOK,
	}
	if err := svc.saveAccount(acc); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		pub := now.Add(-time.Duration(i) * time.Hour)
		if i >= 18 {
			pub = now.Add(-40 * 24 * time.Hour)
		}
		p := &RadarPost{
			ID:          "rp_dy_" + string(rune('a'+i)),
			AccountID:   acc.ID,
			Platform:    PlatformDouyin,
			Title:       "测试作品",
			PublishedAt: pub.Format(time.RFC3339),
			FetchedAt:   now.Format(time.RFC3339),
		}
		if err := svc.savePost(p); err != nil {
			t.Fatal(err)
		}
	}

	// Create 3 cover cache files, one old (40d), two fresh.
	oldFile := filepath.Join(cacheDir, "old.jpg")
	_ = os.WriteFile(oldFile, make([]byte, 1024), 0o600)
	oldTime := time.Now().Add(-40 * 24 * time.Hour)
	_ = os.Chtimes(oldFile, oldTime, oldTime)
	_ = os.WriteFile(filepath.Join(cacheDir, "new1.jpg"), make([]byte, 2048), 0o600)
	_ = os.WriteFile(filepath.Join(cacheDir, "new2.jpg"), make([]byte, 2048), 0o600)

	rep, err := svc.PruneHistory()
	if err != nil {
		t.Fatal(err)
	}
	if rep.RemovedExpiredPosts != 2 || rep.RemovedOverflowPosts != 3 || rep.RemainingPosts != 15 {
		t.Fatalf("unexpected prune report: %+v", rep)
	}
	if rep.RemovedCacheFiles != 1 || rep.FreedCacheBytes != 1024 {
		t.Fatalf("expected 1 expired cache file removed, got %+v", rep)
	}

	// Test LRU size cap eviction directly (max 3000 bytes -> should evict oldest file).
	rm, freed, rem := PruneCoverCacheDir(cacheDir, 3000, 0)
	if rm != 1 || freed != 2048 || rem != 2048 {
		t.Fatalf("expected LRU eviction of 1 file (2048B), got rm=%d freed=%d rem=%d", rm, freed, rem)
	}
}

func TestXhsPersistedAntiRiskGuardrails(t *testing.T) {
	tmp := t.TempDir()
	db, err := store.Open(filepath.Join(tmp, "xhs_guard.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	svc := NewRadarService(db, nil, nil, nil, nil)
	_, err = svc.SaveSettings(RadarSettings{
		AutoEnabled:        true,
		IntervalMinutes:    120,
		XhsIntervalMinutes: 360,
		XhsMaxPerHour:      2,
		XhsMaxPerDay:       10,
		QuietHoursEnabled:  false,
		RetentionDays:      30,
		MaxPostsPerAccount: 60,
		CoverCacheMaxMB:    250,
	})
	if err != nil {
		t.Fatal(err)
	}

	a1 := &RadarAccount{ID: "ra_xhs1", Platform: PlatformXiaohongshu, Engine: RadarEngineExtension, ProfileURL: "https://www.xiaohongshu.com/user/profile/1111111111111111", Name: "XHS1", Enabled: true, Status: RadarStatusQueued}
	a2 := &RadarAccount{ID: "ra_xhs2", Platform: PlatformXiaohongshu, Engine: RadarEngineExtension, ProfileURL: "https://www.xiaohongshu.com/user/profile/2222222222222222", Name: "XHS2", Enabled: true, Status: RadarStatusQueued}
	_ = svc.saveAccount(a1)
	_ = svc.saveAccount(a2)

	// 1. One XHS account is leased.
	t1 := svc.NextWorkerTask("1.1.0")
	if t1 == nil || (t1.AccountID != a1.ID && t1.AccountID != a2.ID) {
		t.Fatalf("expected an XHS account leased, got %+v", t1)
	}
	otherID := a2.ID
	if t1.AccountID == a2.ID {
		otherID = a1.ID
	}
	// Report success -> sets persisted 90~180s cooldown + increments rolling counters.
	if _, err := svc.IngestWorkerReport(RadarWorkerReport{AccountID: t1.AccountID, Status: RadarStatusOK}); err != nil {
		t.Fatal(err)
	}

	// 2. Simulate client restart (fresh RadarService on same SQLite DB): 2nd XHS account MUST still be blocked by persisted cooldown!
	svc2 := NewRadarService(db, nil, nil, nil, nil)
	if t2 := svc2.NextWorkerTask("1.1.0"); t2 != nil {
		t.Fatalf("expected persisted XHS cooldown to block 2nd account after restart, got %+v", t2)
	}
	st := svc2.Stats()
	if st.XhsGuard == nil || st.XhsGuard.HourUsed != 1 || st.XhsGuard.DayUsed != 1 || st.XhsGuard.NextAllowedAt == "" {
		t.Fatalf("unexpected XhsGuard stats: %+v", st.XhsGuard)
	}

	// 3. Report needs_login -> trips persisted 4h circuit breaker; ResumePlatformGuard clears it.
	if _, err := svc2.IngestWorkerReport(RadarWorkerReport{AccountID: otherID, Status: RadarStatusNeedsLogin, Error: "滑块验证"}); err != nil {
		t.Fatal(err)
	}
	st2 := svc2.Stats()
	if st2.XhsGuard == nil || st2.XhsGuard.PausedUntil == "" {
		t.Fatalf("expected 4h XHS circuit breaker tripped, got %+v", st2.XhsGuard)
	}
	svc2.ResumePlatformGuard(PlatformXiaohongshu)
	st3 := svc2.Stats()
	if st3.XhsGuard == nil || st3.XhsGuard.PausedUntil != "" {
		t.Fatalf("expected circuit breaker cleared after ResumePlatformGuard, got %+v", st3.XhsGuard)
	}
}
