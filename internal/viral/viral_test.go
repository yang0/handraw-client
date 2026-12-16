package viral

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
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

func TestWechatAndChannelsURLParsing(t *testing.T) {
	blob := `
公众号:少数派
微信公众号：数字生命卡兹克
https://mp.weixin.qq.com/mp/appmsgalbum?__biz=MzU0OTkwODU2MA==&action=getalbum&album_id=4402588672441188356
https://mp.weixin.qq.com/s/NyLFMiko0ShDLW9QARv7Pg
https://weixin.qq.com/sph/AxieVeRf5Q
https://channels.weixin.qq.com/finder-preview/pages/profile?eid=export_user_abc123
https://example.com/feeds/MP_WXS_123.atom
rss:https://blog.example.com/custom-endpoint
`
	entries := ExtractProfileInputs(blob)
	if len(entries) != 8 {
		t.Fatalf("expected 8 extracted inputs, got %d: %v", len(entries), entries)
	}

	p0, err := ParseProfileURL(entries[0])
	if err != nil || p0.Platform != PlatformWechatArticle || p0.Engine != RadarEngineExtension || p0.PlatformUserID != "name:少数派" || p0.HintName != "少数派" {
		t.Fatalf("bad wechat name parse: %+v err=%v", p0, err)
	}
	p2, err := ParseProfileURL(entries[2])
	if err != nil || p2.Platform != PlatformWechatArticle || p2.Engine != RadarEngineDirect || p2.PlatformUserID != "album:MzU0OTkwODU2MA==:4402588672441188356" {
		t.Fatalf("bad wechat album parse: %+v err=%v", p2, err)
	}
	p3, err := ParseProfileURL(entries[3])
	if err != nil || p3.Platform != PlatformWechatArticle || p3.Engine != RadarEngineExtension || !p3.NeedsResolve {
		t.Fatalf("bad wechat article parse: %+v err=%v", p3, err)
	}
	p4, err := ParseProfileURL(entries[4])
	if err != nil || p4.Platform != PlatformWechatChannels || p4.Engine != RadarEngineDirect || !p4.NeedsResolve || p4.PlatformUserID != "sph:AxieVeRf5Q" {
		t.Fatalf("bad wechat channels sph parse: %+v err=%v", p4, err)
	}
	p5, err := ParseProfileURL(entries[5])
	if err != nil || p5.Platform != PlatformWechatChannels || p5.Engine != RadarEngineDirect || p5.PlatformUserID != "eid:export_user_abc123" {
		t.Fatalf("bad wechat channels profile parse: %+v err=%v", p5, err)
	}
	p6, err := ParseProfileURL(entries[6])
	if err != nil || p6.Platform != PlatformRSS || p6.Engine != RadarEngineDirect {
		t.Fatalf("bad atom auto-detect parse: %+v err=%v", p6, err)
	}
	p7, err := ParseProfileURL(entries[7])
	if err != nil || p7.Platform != PlatformRSS || p7.Engine != RadarEngineDirect || p7.ProfileURL != "https://blog.example.com/custom-endpoint" {
		t.Fatalf("bad rss: shorthand parse: %+v err=%v", p7, err)
	}

	// Ensure Channels profile URL + distinct item fallback IDs do NOT collide on canonical key.
	ckA := CanonicalKeyFor(PlatformWechatChannels, "https://channels.weixin.qq.com/finder-preview/pages/profile?eid=export_user_abc123", "sph_item_a")
	ckB := CanonicalKeyFor(PlatformWechatChannels, "https://channels.weixin.qq.com/finder-preview/pages/profile?eid=export_user_abc123", "sph_item_b")
	if ckA == ckB || ckA != "sph:sph_item_a" || ckB != "sph:sph_item_b" {
		t.Fatalf("expected distinct channels profile item keys, got %q vs %q", ckA, ckB)
	}
	if ckS := CanonicalKeyFor(PlatformWechatChannels, "https://weixin.qq.com/sph/AxieVeRf5Q", ""); ckS != "sph:AxieVeRf5Q" {
		t.Fatalf("expected sph:AxieVeRf5Q, got %q", ckS)
	}
}

func TestWechatAlbumAndRSSAndChannelsParsers(t *testing.T) {
	// 1. WeChat appmsgalbum JSON (single-object article_list edge case + item_show_type=8 gallery)
	albumJSON := `{
		"base_resp": {"ret": 0},
		"getalbum_resp": {
			"base_info": {"title": "AI 工具精选", "nickname": "测试公众号", "headimg": "http://wx.qlogo.cn/head.jpg"},
			"article_list": {
				"title": "手绘风自动化实战",
				"url": "http://mp.weixin.qq.com/s?__biz=MzA1&amp;mid=100&amp;idx=1&amp;sn=abc",
				"cover_img_16_9": "http://mmbiz.qpic.cn/cover.jpg",
				"create_time": "1735689600",
				"msgid": "100",
				"itemidx": "1",
				"item_show_type": "8"
			}
		}
	}`
	aRes, err := ParseWechatAlbumJSON([]byte(albumJSON), "MzA1", "999")
	if err != nil {
		t.Fatalf("ParseWechatAlbumJSON failed: %v", err)
	}
	if aRes.Profile.Name != "测试公众号 · AI 工具精选" || len(aRes.Posts) != 1 || aRes.Posts[0].ContentType != ContentGallery {
		t.Fatalf("unexpected album result: %+v", aRes)
	}

	// 2. RSS 2.0 & Atom 1.0 feeds
	rssXML := `<?xml version="1.0" encoding="UTF-8"?>
	<rss version="2.0"><channel>
		<title>WeWe-RSS 少数派</title>
		<item>
			<title>效率工具年终盘点</title>
			<link>https://mp.weixin.qq.com/s/abcdef12345678</link>
			<description><![CDATA[<p>正文摘要</p><img src="https://mmbiz.qpic.cn/p1.jpg" />]]></description>
			<pubDate>Sun, 13 Dec 2026 08:00:00 +0800</pubDate>
		</item>
	</channel></rss>`
	rRes, err := ParseRSSOrAtomFeed([]byte(rssXML), "http://127.0.0.1:4000/feeds/sspai.xml")
	if err != nil || rRes.Profile.Name != "WeWe-RSS 少数派" || len(rRes.Posts) != 1 || rRes.Posts[0].CoverURL != "https://mmbiz.qpic.cn/p1.jpg" {
		t.Fatalf("unexpected RSS parse result: %+v err=%v", rRes, err)
	}

	// 3. WeChat Channels single feed preview JSON
	feedJSON := `{
		"errCode": 0,
		"data": {
			"authorInfo": {"nickname": "园区景点", "headImgUrl": "https://wx.qlogo.cn/finderhead/a.jpg"},
			"feedInfo": {
				"description": "夏浪狂欢节现场实拍 #上海滩",
				"coverUrl": "https://finder.video.qq.com/cover.jpg",
				"createtime": 1765584000,
				"likeCountFmt": "4153",
				"favCountFmt": "1.3万",
				"forwardCountFmt": "1139",
				"commentCountFmt": "584"
			},
			"sceneInfo": {"dynamicExportId": "export/UzFfBgAA123"}
		}
	}`
	fRes, err := ParseWechatChannelsFeedJSON([]byte(feedJSON), "AxieVeRf5Q", "", "https://weixin.qq.com/sph/AxieVeRf5Q")
	if err != nil {
		t.Fatalf("ParseWechatChannelsFeedJSON failed: %v", err)
	}
	if fRes.AuthorName != "园区景点" || fRes.Metrics.Likes != 4153 || fRes.Metrics.Collects != 13000 || fRes.Metrics.Shares != 1139 || fRes.Metrics.Comments != 584 {
		t.Fatalf("unexpected channels feed result: %+v", fRes)
	}

	// 4. WeChat Channels creator profile preview JSON
	userPageJSON := `{
		"errCode": 0,
		"data": {
			"authorInfo": {"nickname": "知识博主A", "headImgUrl": "https://wx.qlogo.cn/finderhead/b.jpg", "signature": "每天分享AI干货"},
			"feedInfo": [
				{"desc": "视频一：提示词技巧", "coverUrl": "https://finder.video.qq.com/v1.jpg", "createtime": 1765584000, "likeCountFmt": "2.1万"},
				{"desc": "视频二：工作流拆解", "coverUrl": "https://finder.video.qq.com/v2.jpg", "createtime": 1765497600, "likeCountFmt": "850"}
			]
		}
	}`
	uRes, err := ParseWechatChannelsUserPageJSON([]byte(userPageJSON), "export_u_1", "https://channels.weixin.qq.com/finder-preview/pages/profile?eid=export_u_1")
	if err != nil || uRes.Profile.Name != "知识博主A" || len(uRes.Posts) != 2 || uRes.Posts[0].Metrics.Likes != 21000 || uRes.Posts[0].ItemID == uRes.Posts[1].ItemID {
		t.Fatalf("unexpected channels userpage result: %+v err=%v", uRes, err)
	}
}

func TestWechatMpGuardAndChannelsAuthorMerge(t *testing.T) {
	tmp := t.TempDir()
	db, err := store.Open(filepath.Join(tmp, "wx_guard.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	svc := NewRadarService(db, nil, nil, nil, nil)
	_, _ = svc.SaveSettings(RadarSettings{
		AutoEnabled:        true,
		IntervalMinutes:    120,
		QuietHoursEnabled:  false,
		RetentionDays:      30,
		MaxPostsPerAccount: 60,
		CoverCacheMaxMB:    250,
	})

	// 1. WeChat MP account cooldown & circuit breaker
	w1 := &RadarAccount{ID: "ra_wx1", Platform: PlatformWechatArticle, Engine: RadarEngineExtension, ProfileURL: "https://mp.weixin.qq.com/#handraw_wx=A", PlatformUserID: "name:A", Name: "A", Enabled: true, Status: RadarStatusQueued}
	w2 := &RadarAccount{ID: "ra_wx2", Platform: PlatformWechatArticle, Engine: RadarEngineExtension, ProfileURL: "https://mp.weixin.qq.com/#handraw_wx=B", PlatformUserID: "name:B", Name: "B", Enabled: true, Status: RadarStatusQueued}
	_ = svc.saveAccount(w1)
	_ = svc.saveAccount(w2)

	t1 := svc.NextWorkerTask("1.2.0")
	if t1 == nil || t1.Platform != PlatformWechatArticle {
		t.Fatalf("expected wechat_article task leased, got %+v", t1)
	}
	if _, err := svc.IngestWorkerReport(RadarWorkerReport{
		AccountID: t1.AccountID,
		Status:    RadarStatusOK,
		Profile:   &RadarWorkerProfile{Name: "公众号A", PlatformUserID: "MzA1FakeID=="},
		Posts:     []RadarWorkerPost{{ItemID: "aid1", Title: "文章1", SourceURL: "https://mp.weixin.qq.com/s/article11111111"}},
	}); err != nil {
		t.Fatal(err)
	}
	// Cooldown should block 2nd wechat_article immediately.
	if t2 := svc.NextWorkerTask("1.2.0"); t2 != nil {
		t.Fatalf("expected WeChat MP cooldown to block 2nd account, got %+v", t2)
	}
	svc.ResumePlatformGuard(PlatformWechatArticle)
	if t3 := svc.NextWorkerTask("1.2.0"); t3 == nil || t3.AccountID == t1.AccountID {
		t.Fatalf("expected 2nd WeChat MP account leased after ResumePlatformGuard, got %+v", t3)
	}

	// 2. Two WeChat Channels single-share accounts resolving to same author merge into 1 account with 2 posts
	c1 := &RadarAccount{ID: "ra_ch1", Platform: PlatformWechatChannels, Engine: RadarEngineDirect, ProfileURL: "https://weixin.qq.com/sph/code1", PlatformUserID: "sph:code1", Name: "视频号（解析中…）", Enabled: true, Status: RadarStatusQueued}
	c2 := &RadarAccount{ID: "ra_ch2", Platform: PlatformWechatChannels, Engine: RadarEngineDirect, ProfileURL: "https://weixin.qq.com/sph/code2", PlatformUserID: "sph:code2", Name: "视频号（解析中…）", Enabled: true, Status: RadarStatusQueued}
	_ = svc.saveAccount(c1)
	_ = svc.saveAccount(c2)

	if _, err := svc.IngestWorkerReport(RadarWorkerReport{
		AccountID: c1.ID,
		Status:    RadarStatusOK,
		Profile:   &RadarWorkerProfile{Name: "园区景点", PlatformUserID: "author:园区景点"},
		Posts:     []RadarWorkerPost{{ItemID: "code1", Title: "视频1", SourceURL: "https://weixin.qq.com/sph/code1", Metrics: Metrics{Likes: 100}}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.IngestWorkerReport(RadarWorkerReport{
		AccountID: c2.ID,
		Status:    RadarStatusOK,
		Profile:   &RadarWorkerProfile{Name: "园区景点", PlatformUserID: "author:园区景点"},
		Posts:     []RadarWorkerPost{{ItemID: "code2", Title: "视频2", SourceURL: "https://weixin.qq.com/sph/code2", Metrics: Metrics{Likes: 500}}},
	}); err != nil {
		t.Fatal(err)
	}
	var chAccs []RadarAccount
	for _, a := range svc.ListAccounts() {
		if a.Platform == PlatformWechatChannels {
			chAccs = append(chAccs, a)
		}
	}
	if len(chAccs) != 1 || chAccs[0].Name != "园区景点" || chAccs[0].PostCount != 2 || chAccs[0].NextCheckAt != "" {
		t.Fatalf("expected 1 merged archive-only channels account with 2 posts and empty NextCheckAt, got %+v", chAccs)
	}
}

func TestPerPlatformGuardrailsAndXFullTextMedia(t *testing.T) {
	tmp := t.TempDir()
	db, err := store.Open(filepath.Join(tmp, "all_guards.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	svc := NewRadarService(db, nil, nil, nil, nil)
	pols := DefaultPlatformPolicies()
	// Customize X with strict 1/hour limit and short circuit break for testing.
	pols[PlatformXArticle] = RadarPlatformPolicy{
		Enabled:         true,
		IntervalMinutes: 180,
		MaxPerHour:      1,
		MaxPerDay:       10,
		MinCooldownSec:  20,
		MaxCooldownSec:  25,
		QuietHours:      false,
		CircuitBreakMin: 90,
	}
	savedCfg, err := svc.SaveSettings(RadarSettings{
		AutoEnabled:        true,
		Platforms:          pols,
		RetentionDays:      30,
		MaxPostsPerAccount: 60,
		CoverCacheMaxMB:    250,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(savedCfg.Platforms) != len(AllRadarPlatforms) {
		t.Fatalf("expected %d platform policies, got %d", len(AllRadarPlatforms), len(savedCfg.Platforms))
	}

	x1 := &RadarAccount{ID: "ra_x1", Platform: PlatformXArticle, Engine: RadarEngineExtension, ProfileURL: "https://x.com/voxcat", PlatformUserID: "voxcat", Name: "VoxCat", Handle: "voxcat", Enabled: true, Status: RadarStatusQueued}
	x2 := &RadarAccount{ID: "ra_x2", Platform: PlatformXArticle, Engine: RadarEngineExtension, ProfileURL: "https://x.com/karpathy", PlatformUserID: "karpathy", Name: "Karpathy", Handle: "karpathy", Enabled: true, Status: RadarStatusQueued}
	_ = svc.saveAccount(x1)
	_ = svc.saveAccount(x2)

	t1 := svc.NextWorkerTask("1.2.1")
	if t1 == nil || t1.Platform != PlatformXArticle {
		t.Fatalf("expected X task leased, got %+v", t1)
	}
	// Report full X tweet with fullText + 3 mediaUrls.
	if _, err := svc.IngestWorkerReport(RadarWorkerReport{
		AccountID: t1.AccountID,
		Status:    RadarStatusOK,
		Profile:   &RadarWorkerProfile{Name: "VoxCat", Handle: "voxcat"},
		Posts: []RadarWorkerPost{{
			ItemID:    "1900000000000000123",
			Title:     "通用提示词 | 棱面 Faceted Silhouette",
			Summary:   "风格基调：现代主义雕塑 × 几何表现主义",
			FullText:  "通用提示词 | 棱面 Faceted Silhouette\n\n风格基调：现代主义雕塑 × 几何表现主义\n\n完整提示词段落用于本地直接阅读。",
			SourceURL: "https://x.com/voxcat/status/1900000000000000123",
			CoverURL:  "https://pbs.twimg.com/media/img1.jpg",
			MediaURLs: []string{"https://pbs.twimg.com/media/img1.jpg", "https://pbs.twimg.com/media/img2.jpg", "https://pbs.twimg.com/media/img3.jpg"},
		}},
	}); err != nil {
		t.Fatal(err)
	}

	// Verify FullText, MediaURLs, and AuthorHandle persisted.
	list := svc.ListPosts(RadarListQuery{Platform: PlatformXArticle, Limit: 10})
	if len(list.Posts) != 1 || !strings.Contains(list.Posts[0].FullText, "完整提示词段落用于本地直接阅读") || len(list.Posts[0].MediaURLs) != 3 || list.Posts[0].AuthorHandle != "voxcat" {
		t.Fatalf("expected fullText + 3 mediaUrls + authorHandle persisted, got %+v", list.Posts)
	}

	// 2nd X account must now be blocked by X's per-platform hourly limit (1/1) & cooldown!
	if t2 := svc.NextWorkerTask("1.2.1"); t2 != nil {
		t.Fatalf("expected X per-platform guardrail to block 2nd account, got %+v", t2)
	}
	st := svc.Stats()
	if len(st.PlatformGuards) != len(AllRadarPlatforms) {
		t.Fatalf("expected %d platformGuards in stats, got %d", len(AllRadarPlatforms), len(st.PlatformGuards))
	}
	xg := st.PlatformGuards[PlatformXArticle]
	if xg == nil || xg.HourUsed != 1 || xg.HourLimit != 1 || xg.NextAllowedAt == "" {
		t.Fatalf("unexpected X guard stats: %+v", xg)
	}

	// Simulate 429 error -> trips X circuit breaker; ResumePlatformGuard clears it.
	if _, err := svc.IngestWorkerReport(RadarWorkerReport{AccountID: x2.ID, Status: RadarStatusError, Error: "X 接口触发临时限流 (HTTP 429)"}); err != nil {
		t.Fatal(err)
	}
	st2 := svc.Stats()
	if st2.PlatformGuards[PlatformXArticle].PausedUntil == "" {
		t.Fatalf("expected HTTP 429 to trip X circuit breaker, got %+v", st2.PlatformGuards[PlatformXArticle])
	}
	svc.ResumePlatformGuard(PlatformXArticle)
	if svc.Stats().PlatformGuards[PlatformXArticle].PausedUntil != "" {
		t.Fatalf("expected ResumePlatformGuard to clear X circuit breaker")
	}
}

func TestLiveWechatSmoke(t *testing.T) {
	if os.Getenv("HANDRAW_LIVE_TEST") != "1" {
		t.Skip("set HANDRAW_LIVE_TEST=1 to run live WeChat endpoints smoke test")
	}
	feed, err := ResolveWechatChannelsURL(t.Context(), nil, "https://weixin.qq.com/sph/AxieVeRf5Q")
	if err != nil {
		t.Fatalf("live ResolveWechatChannelsURL failed: %v", err)
	}
	t.Logf("Live Channels feed: author=%q title=%q likes=%d collects=%d shares=%d comments=%d cover=%v",
		feed.AuthorName, feed.Title, feed.Metrics.Likes, feed.Metrics.Collects, feed.Metrics.Shares, feed.Metrics.Comments, feed.CoverURL != "")
	if feed.AuthorName == "" || feed.Title == "" {
		t.Fatalf("expected non-empty author and title from live Channels feed: %+v", feed)
	}

	albumAcc := &RadarAccount{
		ID:             "ra_live_album",
		Platform:       PlatformWechatArticle,
		Engine:         RadarEngineDirect,
		ProfileURL:     "https://mp.weixin.qq.com/mp/appmsgalbum?__biz=MzU0OTkwODU2MA==&action=getalbum&album_id=4402588672441188356",
		PlatformUserID: "album:MzU0OTkwODU2MA==:4402588672441188356",
	}
	albumRes, err := FetchWechatAlbumDirect(t.Context(), nil, albumAcc)
	if err != nil {
		t.Fatalf("live FetchWechatAlbumDirect failed: %v", err)
	}
	t.Logf("Live WeChat album: name=%q posts=%d first=%q", albumRes.Profile.Name, len(albumRes.Posts), func() string {
		if len(albumRes.Posts) > 0 {
			return albumRes.Posts[0].Title
		}
		return ""
	}())
	if len(albumRes.Posts) == 0 {
		t.Fatalf("expected at least 1 article from live WeChat album")
	}

	// Live test: pasting a WeChat article URL with embedded albums auto-upgrades to direct multi-album fetch.
	parsed, err := ParseProfileURL("https://mp.weixin.qq.com/s/qYkbuaAtu_JeoQa21cyV8w")
	if err != nil {
		t.Fatalf("ParseProfileURL article failed: %v", err)
	}
	resolved, err := ResolveShortProfileURL(t.Context(), &http.Client{Timeout: 25 * time.Second}, parsed)
	if err != nil {
		t.Fatalf("ResolveShortProfileURL article failed: %v", err)
	}
	t.Logf("Live article resolved: engine=%s userID=%s name=%q profileURL=%s",
		resolved.Engine, resolved.PlatformUserID, resolved.HintName, resolved.ProfileURL)
	if resolved.Engine != RadarEngineDirect || !strings.HasPrefix(resolved.PlatformUserID, "album:MjM5NjAxOTU4MA==:") {
		t.Fatalf("expected auto-upgrade to direct multi-album, got %+v", resolved)
	}
	luojiRes, err := FetchWechatAlbumDirect(t.Context(), nil, &RadarAccount{
		ID:             "ra_live_luoji",
		Platform:       PlatformWechatArticle,
		Engine:         RadarEngineDirect,
		ProfileURL:     resolved.ProfileURL,
		PlatformUserID: resolved.PlatformUserID,
	})
	if err != nil {
		t.Fatalf("live FetchWechatAlbumDirect for 罗辑思维 failed: %v", err)
	}
	t.Logf("Live 罗辑思维 multi-album: name=%q posts=%d first=%q", luojiRes.Profile.Name, len(luojiRes.Posts), func() string {
		if len(luojiRes.Posts) > 0 {
			return luojiRes.Posts[0].Title
		}
		return ""
	}())
	if len(luojiRes.Posts) < 10 {
		t.Fatalf("expected >= 10 merged articles across 罗辑思维 albums, got %d", len(luojiRes.Posts))
	}
}

func TestExtractWechatAlbumsFromHTML(t *testing.T) {
	doc := `
		var biz = "MjM5NjAxOTU4MA==";
		tag_link: 'https://mp.weixin.qq.com/mp/appmsgalbum?__biz=MjM5NjAxOTU4MA==\x26amp;action=getalbum\x26amp;album_id=3751920137209839616#wechat_redirect',
		tag_link: 'https://mp.weixin.qq.com/mp/appmsgalbum?__biz=MjM5NjAxOTU4MA==&amp;action=getalbum&amp;album_id=3883552899498213378#wechat_redirect',
		tag_link: 'https://mp.weixin.qq.com/mp/appmsgalbum?__biz=OTk5OTk5OTk5OQ==&amp;action=getalbum&amp;album_id=1111111111111111111#wechat_redirect',
	`
	biz, albums := extractWechatAlbumsFromHTML(doc, "MjM5NjAxOTU4MA==")
	if biz != "MjM5NjAxOTU4MA==" {
		t.Fatalf("unexpected biz: %q", biz)
	}
	if len(albums) != 2 || albums[0] != "3751920137209839616" || albums[1] != "3883552899498213378" {
		t.Fatalf("expected 2 same-biz albums, got %v", albums)
	}

	gotBiz, gotIDs := parseWechatAlbumList("", "album:MjM5NjAxOTU4MA==:3751920137209839616,3883552899498213378")
	if gotBiz != "MjM5NjAxOTU4MA==" || len(gotIDs) != 2 {
		t.Fatalf("parseWechatAlbumList failed: biz=%q ids=%v", gotBiz, gotIDs)
	}
}

func TestIncrementalWatermarkAndIsolatedDeepFetchLane(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "dual_lane.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	svc := NewRadarService(db, nil, nil, nil, nil)
	added, _, err := svc.AddAccountsFromText(t.Context(), "https://x.com/karpathy\nhttps://www.douyin.com/user/MS4wLjABAAAA_dual_lane_test_01", "AI")
	if err != nil || len(added) != 2 {
		t.Fatalf("AddAccountsFromText failed: err=%v added=%d", err, len(added))
	}
	var xAcc, dyAcc RadarAccount
	for _, a := range added {
		if a.Platform == PlatformXArticle {
			xAcc = a
		} else if a.Platform == PlatformDouyin {
			dyAcc = a
		}
	}

	// 1. First radar lease for X has no watermark yet (initial window = 16).
	svc.TriggerSync(t.Context(), xAcc.ID, "")
	t1 := svc.NextWorkerTask("1.3.1", PlatformDouyin)
	if t1 == nil || t1.AccountID != xAcc.ID || t1.Mode != FetchModeIncremental {
		t.Fatalf("expected initial incremental radar task for X, got %+v", t1)
	}
	if len(t1.KnownItemIDs) != 0 || t1.MaxItems != 16 {
		t.Fatalf("expected empty watermark and MaxItems=16 on first sync, got ids=%v max=%d", t1.KnownItemIDs, t1.MaxItems)
	}

	// Report initial tweet summary on radar lane.
	oldISO := time.Now().UTC().AddDate(0, 0, -90).Format(time.RFC3339)
	nAdded, err := svc.IngestWorkerReport(RadarWorkerReport{
		AccountID:     xAcc.ID,
		Status:        RadarStatusOK,
		Mode:          FetchModeIncremental,
		WorkerVersion: "1.3.1",
		Posts: []RadarWorkerPost{
			{
				ItemID:      "1900000000000000001",
				Title:       "Short radar preview",
				SourceURL:   "https://x.com/karpathy/status/1900000000000000001",
				PublishedAt: oldISO,
				Metrics:     Metrics{Likes: 500, Views: 10000},
			},
		},
	})
	if err != nil || nAdded != 1 {
		t.Fatalf("initial ingest failed: added=%d err=%v", nAdded, err)
	}

	// 2. Subsequent radar lease carries knownItemIds watermark and smaller incremental window (12).
	svc.TriggerSync(t.Context(), xAcc.ID, "")
	t2 := svc.NextWorkerTask("1.3.1", PlatformDouyin)
	if t2 == nil || t2.AccountID != xAcc.ID {
		t.Fatalf("expected second incremental radar task, got %+v", t2)
	}
	if t2.MaxItems != 12 || len(t2.KnownItemIDs) == 0 {
		t.Fatalf("expected MaxItems=12 and non-empty watermark, got max=%d ids=%v", t2.MaxItems, t2.KnownItemIDs)
	}
	// Reporting Unchanged=true with 0 posts succeeds cleanly without duplicating work.
	if nUnch, err := svc.IngestWorkerReport(RadarWorkerReport{
		AccountID:       xAcc.ID,
		Status:          RadarStatusOK,
		Mode:            FetchModeIncremental,
		Unchanged:       true,
		SkippedExisting: 1,
	}); err != nil || nUnch != 0 {
		t.Fatalf("unchanged report failed: added=%d err=%v", nUnch, err)
	}

	// 3. Start Single-Post Deep Fetch on the ISOLATED deep-fetch lane.
	posts := svc.ListPosts(RadarListQuery{AccountID: xAcc.ID, Limit: 10}).Posts
	if len(posts) != 1 {
		t.Fatalf("expected 1 post, got %d", len(posts))
	}
	targetPost := posts[0]
	job, _, err := svc.StartDeepFetch(targetPost.ID, false)
	if err != nil || job == nil || job.Status != DeepFetchStatusQueued {
		t.Fatalf("StartDeepFetch failed: job=%+v err=%v", job, err)
	}
	dfTask := svc.NextDeepFetchWorkerTask("1.3.1")
	if dfTask == nil || dfTask.JobID != job.ID || dfTask.PostID != targetPost.ID {
		t.Fatalf("expected deep-fetch task on isolated lane, got %+v", dfTask)
	}

	// 4. CRITICAL INVARIANT: While single-post deep-fetch is RUNNING on the deep-fetch lane,
	//    the Radar Lane must remain 100% unblocked and immediately lease Douyin!
	svc.TriggerSync(t.Context(), dyAcc.ID, "")
	dyRadarTask := svc.NextWorkerTask("1.3.1")
	if dyRadarTask == nil || dyRadarTask.AccountID != dyAcc.ID {
		t.Fatalf("deep-fetch lane blocked radar lane! expected Douyin radar task, got %+v", dyRadarTask)
	}

	// 5. Report full post content (untruncated body + multi-image gallery + tags + top comments).
	updated, err := svc.ReportDeepFetchWorkerResult(DeepFetchWorkerReport{
		JobID:     job.ID,
		PostID:    targetPost.ID,
		Status:    RadarStatusOK,
		FullText:  "Full untruncated thread body with deep insights and continuation.",
		MediaURLs: []string{"https://pbs.twimg.com/media/img1.jpg", "https://pbs.twimg.com/media/img2.jpg"},
		Tags:      []string{"LLM", "Agent"},
		TopComments: []RadarComment{
			{Author: "reader1", Content: "This breakdown is gold!", Likes: 42},
		},
		Metrics: &Metrics{Views: 25000, Likes: 1200, Collects: 340},
	})
	if err != nil || updated == nil {
		t.Fatalf("ReportDeepFetchWorkerResult failed: %v", err)
	}
	if updated.FullFetchedAt == "" || len(updated.MediaURLs) != 2 || len(updated.Tags) != 2 || len(updated.TopComments) != 1 {
		t.Fatalf("expected full body, 2 images, 2 tags, 1 top comment, got %+v", updated)
	}

	// 6. Calling StartDeepFetch again with force=false returns cached done job immediately (no duplicate scraping).
	cachedJob, _, err := svc.StartDeepFetch(targetPost.ID, false)
	if err != nil || cachedJob.Status != DeepFetchStatusDone {
		t.Fatalf("expected cached done job on repeat deep-fetch, got %+v err=%v", cachedJob, err)
	}

	// 7. Subsequent incremental radar check MUST preserve deep-fetched FullText/Tags/TopComments/FullFetchedAt.
	if _, err := svc.IngestWorkerReport(RadarWorkerReport{
		AccountID: xAcc.ID,
		Status:    RadarStatusOK,
		Mode:      FetchModeIncremental,
		Posts: []RadarWorkerPost{
			{
				ItemID:    "1900000000000000001",
				Title:     "Short radar preview",
				SourceURL: "https://x.com/karpathy/status/1900000000000000001",
				Metrics:   Metrics{Likes: 1300},
			},
		},
	}); err != nil {
		t.Fatalf("incremental update failed: %v", err)
	}
	reloaded, err := svc.GetPost(targetPost.ID)
	if err != nil || reloaded.FullFetchedAt == "" || len(reloaded.TopComments) != 1 || reloaded.Metrics.Likes != 1300 {
		t.Fatalf("expected deep-fetched content preserved across radar sync, got %+v", reloaded)
	}
}

func TestPrunePreservesWechatAlbumAndRecoversStaleSyncing(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "prune_wx.db")
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	svc := NewRadarService(db, nil, nil, nil, nil)
	wxAcc := &RadarAccount{
		ID:             "ra_wx_album",
		Platform:       PlatformWechatArticle,
		Engine:         RadarEngineDirect,
		ProfileURL:     "https://mp.weixin.qq.com/mp/appmsgalbum?__biz=MjM5NjAxOTU4MA==&action=getalbum&album_id=3751920137209839616",
		PlatformUserID: "album:MjM5NjAxOTU4MA==:3751920137209839616,3883552899498213378",
		Name:           "罗辑思维",
		Enabled:        true,
		Status:         RadarStatusSyncing,
		UpdatedAt:      time.Now().UTC().Add(-10 * time.Minute).Format(time.RFC3339),
	}
	if err := svc.saveAccount(wxAcc); err != nil {
		t.Fatal(err)
	}

	// 1. Stale syncing account with no active lease/directBusy must recover automatically.
	svc.recoverStaleSyncing(false)
	gotAcc, err := svc.GetAccount(wxAcc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotAcc.Status != RadarStatusQueued {
		t.Fatalf("expected stale unchecked syncing account to recover to queued, got %q", gotAcc.Status)
	}

	// 2. Ingest 24 historical (>180 days old) WeChat album posts -> PruneHistory MUST preserve all 24.
	var posts []RadarWorkerPost
	base := time.Now().UTC().Add(-200 * 24 * time.Hour)
	for i := 0; i < 24; i++ {
		posts = append(posts, RadarWorkerPost{
			ItemID:      "MjM5NjAxOTU4MA==_" + time.Duration(i).String(),
			Title:       "罗辑思维精选文章",
			SourceURL:   "https://mp.weixin.qq.com/s?__biz=MjM5NjAxOTU4MA==&mid=100" + string(rune('a'+i)) + "&idx=1",
			PublishedAt: base.Add(time.Duration(i) * 24 * time.Hour).Format(time.RFC3339),
		})
	}
	if _, err := svc.IngestWorkerReport(RadarWorkerReport{
		AccountID: wxAcc.ID,
		Status:    RadarStatusOK,
		Posts:     posts,
	}); err != nil {
		t.Fatal(err)
	}
	listed := svc.ListPosts(RadarListQuery{AccountID: wxAcc.ID, Limit: 50})
	if listed.Total != 24 {
		t.Fatalf("expected PruneHistory to preserve 24 historical WeChat album posts, got %d", listed.Total)
	}
}

func TestDeepFetchLiveProgressStagesAndCancel(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "df_prog.db")
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	var events []string
	svc := NewRadarService(db, nil, nil, nil, func(event string, payload any) {
		if event == "viral_deepfetch" {
			if m, ok := payload.(map[string]any); ok {
				if act, _ := m["action"].(string); act != "" {
					events = append(events, act)
				}
			}
		}
	})

	post := &RadarPost{
		ID:           "rp_xhs_prog1",
		CanonicalKey: "xhs:prog1",
		AccountID:    "ra_xhs_p",
		Platform:     PlatformXiaohongshu,
		Title:        "进度测试笔记",
		SourceURL:    "https://www.xiaohongshu.com/explore/66ab1234567890abcdef9999",
		FetchedAt:    time.Now().UTC().Format(time.RFC3339),
	}
	if err := svc.savePost(post); err != nil {
		t.Fatal(err)
	}

	job, _, err := svc.StartDeepFetch(post.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if job.Progress != 8 || job.Stage != "queued" {
		t.Fatalf("expected initial queued progress 8, got %+v", job)
	}

	task := svc.NextDeepFetchWorkerTask("1.3.2")
	if task == nil || task.JobID != job.ID {
		t.Fatalf("expected leased deepfetch task, got %+v", task)
	}

	canceled, err := svc.ReportDeepFetchProgress(DeepFetchWorkerProgress{
		JobID:    job.ID,
		PostID:   post.ID,
		Progress: 48,
		Stage:    "rendering",
		Message:  "页面已加载，等待动态正文与评论渲染…",
	})
	if err != nil || canceled {
		t.Fatalf("ReportDeepFetchProgress failed: canceled=%v err=%v", canceled, err)
	}
	got, err := svc.GetDeepFetchJob(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Progress != 48 || got.Stage != "rendering" || got.Status != DeepFetchStatusRunning {
		t.Fatalf("unexpected progress state: %+v", got)
	}

	// Cancel and verify worker gets canceled=true on next progress tick.
	if _, err := svc.CancelDeepFetchJob(job.ID); err != nil {
		t.Fatal(err)
	}
	canceled2, err := svc.ReportDeepFetchProgress(DeepFetchWorkerProgress{
		JobID:    job.ID,
		Progress: 72,
		Stage:    "extracting",
	})
	if err != nil || !canceled2 {
		t.Fatalf("expected canceled=true after cancel, got canceled=%v err=%v", canceled2, err)
	}
	if len(events) < 3 {
		t.Fatalf("expected started/running/progress/canceled events, got %v", events)
	}

	// Verify PreserveAccessURL retains XHS xsec_token/xsec_source while stripping tracking params.
	rawXhs := "https://www.xiaohongshu.com/explore/6ad7515e000000002a005e26?xsec_token=AB123_tok&xsec_source=pc_user&utm_source=copy&xhsshare=CopyLink"
	preserved := PreserveAccessURL(PlatformXiaohongshu, rawXhs)
	if !strings.Contains(preserved, "xsec_token=AB123_tok") || !strings.Contains(preserved, "xsec_source=pc_user") || strings.Contains(preserved, "utm_source") || strings.Contains(preserved, "xhsshare") {
		t.Fatalf("unexpected PreserveAccessURL result: %q", preserved)
	}
	if ck := CanonicalKeyFor(PlatformXiaohongshu, preserved, ""); ck != "xhs:6ad7515e000000002a005e26" {
		t.Fatalf("expected stable canonical key, got %q", ck)
	}

	// Verify RecoverStaleDeepFetchJobs fails a >45s queued extension job with actionable feedback instead of sticking at 8%.
	staleJob := &DeepFetchJob{
		ID:        "df_stale_q",
		PostID:    post.ID,
		AccountID: post.AccountID,
		Platform:  PlatformXiaohongshu,
		Engine:    RadarEngineExtension,
		Title:     post.Title,
		SourceURL: post.SourceURL,
		Status:    DeepFetchStatusQueued,
		Progress:  8,
		Stage:     "queued",
		CreatedAt: time.Now().UTC().Add(-60 * time.Second).Format(time.RFC3339),
	}
	if err := svc.saveDeepFetchJob(staleJob); err != nil {
		t.Fatal(err)
	}
	// Override UpdatedAt directly in DB to simulate 60s elapsed without pickup.
	staleJob.UpdatedAt = time.Now().UTC().Add(-60 * time.Second).Format(time.RFC3339)
	rawBytes, _ := json.Marshal(staleJob)
	_ = db.PutDoc(&store.Doc{Kind: docKindRadarDeepFetchJob, ID: staleJob.ID, Name: staleJob.Title, Data: rawBytes, CreatedAt: staleJob.CreatedAt, UpdatedAt: staleJob.UpdatedAt})

	svc.RecoverStaleDeepFetchJobs(false)
	gotStale, err := svc.GetDeepFetchJob(staleJob.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotStale.Status != DeepFetchStatusError || !strings.Contains(gotStale.Error, "超时") {
		t.Fatalf("expected stale queued job to fail with timeout feedback, got %+v", gotStale)
	}

	// Verify mediaAssetDedupKey collapses Xiaohongshu signed CDN variants of the same image.
	u1 := "https://sns-webpic-qc.xhscdn.com/202612132247/a022455d9d448485b87c3083af672dc7/spectrum/1040g34o327gs8q1l6a105ngvoma0988bdp1iii0!nc_n_webp_mw_1"
	u2 := "https://sns-webpic-qc.xhscdn.com/202612132248/35760cc06d95342c0bc6e546ae2eb15f/spectrum/1040g34o327gs8q1l6a105ngvoma0988bdp1iii0!nd_dft_wlteh_webp_3"
	if mediaAssetDedupKey(u1) != mediaAssetDedupKey(u2) {
		t.Fatalf("expected same XHS CDN asset dedup key, got %q vs %q", mediaAssetDedupKey(u1), mediaAssetDedupKey(u2))
	}
}

func TestDeepFetchAutoSavesToVaultHook(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "df_autosave.db")
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	svc := NewRadarService(db, nil, nil, nil, nil)
	hookCalls := 0
	svc.SetOnDeepFetchDone(func(p *RadarPost) string {
		hookCalls++
		return "vir_auto_" + p.ID
	})

	post := &RadarPost{
		ID:           "rp_auto_1",
		CanonicalKey: "xhs:auto_1",
		AccountID:    "ra_auto",
		Platform:     PlatformXiaohongshu,
		Title:        "测试自动入库笔记",
		SourceURL:    "https://www.xiaohongshu.com/explore/66ab1234567890abcdef1111",
		FetchedAt:    time.Now().UTC().Format(time.RFC3339),
	}
	if err := svc.savePost(post); err != nil {
		t.Fatal(err)
	}

	job, _, err := svc.StartDeepFetch(post.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if task := svc.NextDeepFetchWorkerTask("1.3.2"); task == nil || task.JobID != job.ID {
		t.Fatalf("expected leased task, got %+v", task)
	}

	updated, err := svc.ReportDeepFetchWorkerResult(DeepFetchWorkerReport{
		JobID:     job.ID,
		PostID:    post.ID,
		Status:    RadarStatusOK,
		FullText:  "抓取到的完整正文内容",
		MediaURLs: []string{"https://example.com/1.jpg", "https://example.com/2.jpg"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if hookCalls != 1 {
		t.Fatalf("expected onDeepFetchDone called once, got %d", hookCalls)
	}
	if updated.SavedViralID != "vir_auto_rp_auto_1" || !updated.IsRead {
		t.Fatalf("expected SavedViralID and IsRead populated, got savedViralId=%q isRead=%v", updated.SavedViralID, updated.IsRead)
	}
	doneJob, err := svc.GetDeepFetchJob(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(doneJob.Message, "已自动收入「我的爆款库」") {
		t.Fatalf("expected job message to mention auto-save, got %q", doneJob.Message)
	}

	// Cached fast-path: if a previously deep-fetched post has empty SavedViralID, StartDeepFetch fills it automatically.
	legacyPost := &RadarPost{
		ID:            "rp_legacy_full",
		CanonicalKey:  "xhs:legacy_full",
		AccountID:     "ra_auto",
		Platform:      PlatformXiaohongshu,
		Title:         "历史已深抓但未入库",
		SourceURL:     "https://www.xiaohongshu.com/explore/66ab1234567890abcdef2222",
		FullText:      "历史完整正文",
		FullFetchedAt: time.Now().UTC().Format(time.RFC3339),
		FetchedAt:     time.Now().UTC().Format(time.RFC3339),
	}
	if err := svc.savePost(legacyPost); err != nil {
		t.Fatal(err)
	}
	cachedJob, cachedPost, err := svc.StartDeepFetch(legacyPost.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if hookCalls != 2 || cachedPost.SavedViralID != "vir_auto_rp_legacy_full" || cachedJob.Status != DeepFetchStatusDone {
		t.Fatalf("expected cached fast-path to auto-save, calls=%d savedId=%q status=%q", hookCalls, cachedPost.SavedViralID, cachedJob.Status)
	}
}

func TestRadarPublishedAtNotPollutedByFetchedAt(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "pubtime.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	svc := NewRadarService(db, nil, nil, nil, nil)
	acc := &RadarAccount{
		ID:             "ra_xhs_pubtime",
		Platform:       PlatformXiaohongshu,
		Engine:         RadarEngineExtension,
		ProfileURL:     "https://www.xiaohongshu.com/user/profile/5f1234560000000001001234",
		PlatformUserID: "5f1234560000000001001234",
		Name:           "小红书测试号",
		Enabled:        true,
	}
	if err := svc.saveAccount(acc); err != nil {
		t.Fatal(err)
	}

	// 1. Worker ingest with empty PublishedAt must keep PublishedAt empty (not backfill nowStr).
	added, err := svc.IngestWorkerReport(RadarWorkerReport{
		AccountID: acc.ID,
		Status:    RadarStatusOK,
		Posts: []RadarWorkerPost{
			{
				ItemID:    "670000000000000001000001",
				Title:     "无发布时间笔记",
				SourceURL: "https://www.xiaohongshu.com/explore/670000000000000001000001",
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if added != 1 {
		t.Fatalf("expected added=1, got %d", added)
	}
	list := svc.ListPosts(RadarListQuery{AccountID: acc.ID})
	if len(list.Posts) != 1 || list.Posts[0].PublishedAt != "" || list.Posts[0].FetchedAt == "" {
		t.Fatalf("expected empty PublishedAt and non-empty FetchedAt, got %+v", list.Posts)
	}

	// 2. Cloud rank item with empty PublishedAt must keep PublishedAt empty.
	cloudPost, err := svc.UpsertRankPost(RadarPost{
		Platform:  PlatformXiaohongshu,
		Title:     "榜单无发布时间条",
		SourceURL: "https://www.xiaohongshu.com/explore/670000000000000001000002",
	})
	if err != nil {
		t.Fatal(err)
	}
	if cloudPost.PublishedAt != "" || cloudPost.FetchedAt == "" {
		t.Fatalf("expected cloud post empty PublishedAt, got pub=%q fetched=%q", cloudPost.PublishedAt, cloudPost.FetchedAt)
	}

	// 3. Legacy polluted post (PublishedAt == FetchedAt) heals on read & can be overwritten by deep-fetch.
	nowTS := time.Now().UTC().Format(time.RFC3339)
	polluted := &RadarPost{
		ID:           "rp_xhs_670000000000000001000003",
		CanonicalKey: "xhs:670000000000000001000003",
		AccountID:    acc.ID,
		Platform:     PlatformXiaohongshu,
		Title:        "旧版污染时间笔记",
		SourceURL:    "https://www.xiaohongshu.com/explore/670000000000000001000003",
		PublishedAt:  nowTS,
		FetchedAt:    nowTS,
	}
	if err := svc.savePost(polluted); err != nil {
		t.Fatal(err)
	}
	got, err := svc.GetPost(polluted.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.PublishedAt != "" {
		t.Fatalf("expected legacy PublishedAt==FetchedAt to sanitize to empty, got %q", got.PublishedAt)
	}

	job, _, err := svc.StartDeepFetch(polluted.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	realPub := "2026-12-01T08:30:00Z"
	updated, err := svc.ReportDeepFetchWorkerResult(DeepFetchWorkerReport{
		JobID:       job.ID,
		PostID:      polluted.ID,
		Status:      RadarStatusOK,
		FullText:    "深抓回真实正文与真实发布时间",
		PublishedAt: realPub,
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.PublishedAt != realPub {
		t.Fatalf("expected deep-fetch to heal PublishedAt=%q, got %q", realPub, updated.PublishedAt)
	}
}

func TestSanitizeRadarCommentsPurgesPlaceholderNoise(t *testing.T) {
	in := []RadarComment{
		{Author: "星辰小院", Content: "..."},
		{Author: "路人甲", Content: "\u200b ··· \u200b"},
		{Author: "路人乙", Content: "⋯"},
		{Author: "星际老贼", Content: "为什么女职工是男职工的1/3，女职工就占一份？", Likes: 12},
		{Author: "感悟人生", Content: "[玫瑰][玫瑰][玫瑰]"},
		{Author: "重复", Content: "  [玫瑰][玫瑰][玫瑰] "},
	}
	got := SanitizeRadarComments(in)
	if len(got) != 2 {
		t.Fatalf("expected 2 real comments after purging noise & dupes, got %d: %+v", len(got), got)
	}
	if got[0].Author != "星际老贼" || got[1].Content != "[玫瑰][玫瑰][玫瑰]" {
		t.Fatalf("unexpected sanitized comments: %+v", got)
	}
}
