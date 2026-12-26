package store

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestViralArchivePostPoolStreakFTSAndShortSearch_930(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "posts.sqlite"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	now := time.Now().UTC()
	d1 := now.AddDate(0, 0, -3)
	d2 := now.AddDate(0, 0, -2)
	d3 := now.AddDate(0, 0, -1)

	// Post p_streak appears 3 consecutive days across 3 snapshots (rank 5 -> rank 2 -> rank 1).
	// Post p_lowfan is a low-fan viral hit with 500 followers and 3000 likes (ratio 6.0).
	// Post p_ai has short keywords "AI" and "副业" and special punctuation "C++ (2026)".
	snaps := []struct {
		ck      string
		sid     string
		action  string
		label   string
		dt      time.Time
		payload string
	}{
		{
			ck:     "rank.xhs_hot|设计|" + d1.Format("2006-01-02"),
			sid:    "s1",
			action: "rank.xhs_hot",
			label:  "小红书热门笔记榜",
			dt:     d1,
			payload: `{"items":[
				{"id":"p_other1","title":"普通占位1","metrics":{"likes":50}},
				{"id":"p_other2","title":"普通占位2","metrics":{"likes":60}},
				{"id":"p_streak","title":"手绘插画接单实战复盘","summary":"连续霸榜爆款方法论","authorName":"画师小王","sourceUrl":"https://xhs.example/p_streak","rank":5,"metrics":{"likes":1800,"views":42000,"collects":600,"followers":20000}}
			]}`,
		},
		{
			ck:     "rank.xhs_hot|设计|" + d2.Format("2006-01-02"),
			sid:    "s2",
			action: "rank.xhs_hot",
			label:  "小红书热门笔记榜",
			dt:     d2,
			payload: `{"items":[
				{"id":"p_lowfan","title":"500粉素人单篇爆款笔记","summary":"低粉高赞模型拆解","authorName":"素人黑马","sourceUrl":"https://xhs.example/p_lowfan","rank":1,"metrics":{"likes":3000,"views":50000,"collects":1200,"followers":500}},
				{"id":"p_streak","title":"手绘插画接单实战复盘","summary":"连续霸榜爆款方法论","authorName":"画师小王","sourceUrl":"https://xhs.example/p_streak","rank":2,"metrics":{"likes":2600,"views":61000,"collects":900,"followers":20000}}
			]}`,
		},
		{
			ck:     "rank.xhs_hot|设计|" + d3.Format("2006-01-02"),
			sid:    "s3",
			action: "rank.xhs_hot",
			label:  "小红书热门笔记榜",
			dt:     d3,
			payload: `{"items":[
				{"id":"p_streak","title":"手绘插画接单实战复盘","summary":"连续霸榜爆款方法论","authorName":"画师小王","sourceUrl":"https://xhs.example/p_streak","rank":1,"metrics":{"likes":4200,"views":95000,"collects":1500,"followers":20000}}
			]}`,
		},
		{
			ck:     "topic:wechat.search_works|ai_sidehustle",
			sid:    "s4",
			action: "wechat.search_works",
			label:  "公众号找选题",
			dt:     now,
			payload: `{"items":[
				{"id":"p_ai","title":"AI 副业变现 C++ (2026) 指南","summary":"普通人如何用AI做副业","authorName":"效率君","sourceUrl":"https://mp.example/p_ai","metrics":{"likes":800,"views":120000}}
			]}`,
		},
	}

	for _, sn := range snaps {
		if err := db.PutViralArchiveVersion(ViralArchiveVersion{
			CacheKey:   sn.ck,
			SnapshotID: sn.sid,
			Action:     sn.action,
			Label:      sn.label,
			RankDate:   sn.dt.Format("2006-01-02"),
			Payload:    json.RawMessage(sn.payload),
			ItemCount:  1,
			FetchedAt:  sn.dt.Format(time.RFC3339),
			ExpiresAt:  sn.dt.Add(12 * time.Hour).Format(time.RFC3339),
		}); err != nil {
			t.Fatalf("put %s: %v", sn.sid, err)
		}
	}

	// 1. Verify streak preset + consecutiveDays=3 + hitCount=3 + bestRank=1 + max likes=4200
	streakRes, err := db.QueryViralArchivePosts(ViralArchivePostQuery{Preset: "streak", Sort: "hits"})
	if err != nil {
		t.Fatalf("query streak: %v", err)
	}
	if streakRes.Total != 1 || len(streakRes.Items) != 1 {
		t.Fatalf("expected 1 streak post, got total=%d items=%+v", streakRes.Total, streakRes.Items)
	}
	sp := streakRes.Items[0]
	if sp.ConsecutiveDays != 3 || sp.HitCount != 3 || sp.ArchiveCount != 3 || sp.BestRank != 1 || sp.Likes != 4200 {
		t.Fatalf("unexpected streak metrics: %+v", sp)
	}

	// 2. Verify post provenance history returns all 3 appearances newest-first
	hist, err := db.GetViralArchivePostHistory(sp.PostKey)
	if err != nil || len(hist) != 3 {
		t.Fatalf("expected 3 appearances, got len=%d err=%v", len(hist), err)
	}
	if hist[0].RankPos != 1 || hist[1].RankPos != 2 || hist[2].RankPos != 5 {
		t.Fatalf("unexpected provenance rank order: %+v", hist)
	}

	// 3. Verify low_fan preset + ratio sort
	lfRes, err := db.QueryViralArchivePosts(ViralArchivePostQuery{Preset: "low_fan", Sort: "ratio"})
	if err != nil {
		t.Fatalf("query low_fan: %v", err)
	}
	if lfRes.Total != 1 || lfRes.Items[0].LowFanRatio != 6.0 || lfRes.Items[0].Followers != 500 {
		t.Fatalf("expected p_lowfan with ratio=6.0, got %+v", lfRes.Items)
	}

	// 4. Short 1-2 rune LIKE search ("AI" and "副业") MUST match p_ai!
	for _, shortQ := range []string{"AI", "ai", "副业", "AI 副业"} {
		res, err := db.QueryViralArchivePosts(ViralArchivePostQuery{Query: shortQ})
		if err != nil {
			t.Fatalf("short search %q failed: %v", shortQ, err)
		}
		if res.Total != 1 || res.Items[0].PostKey != "u:https://mp.example/p_ai" {
			t.Fatalf("short search %q expected p_ai, got total=%d items=%+v", shortQ, res.Total, res.Items)
		}
	}

	// 5. FTS5 trigram search (>= 3 runes) + special FTS5 characters never error!
	ftsRes, err := db.QueryViralArchivePosts(ViralArchivePostQuery{Query: "手绘插画"})
	if err != nil || ftsRes.Total != 1 || ftsRes.Items[0].PostKey != sp.PostKey {
		t.Fatalf("FTS5 search failed: err=%v total=%d", err, ftsRes.Total)
	}
	specialRes, err := db.QueryViralArchivePosts(ViralArchivePostQuery{Query: `C++ (2026) "quote" * -OR`})
	if err != nil {
		t.Fatalf("special char FTS5 query must not error, got: %v", err)
	}
	_ = specialRes

	// 6. Pinning syncs from_pinned; unpinning clears it only when no other pinned archive holds it.
	if err := db.SetViralArchivePinned(snaps[0].ck, true); err != nil {
		t.Fatalf("pin snaps[0]: %v", err)
	}
	if err := db.SetViralArchivePinned(snaps[1].ck, true); err != nil {
		t.Fatalf("pin snaps[1]: %v", err)
	}
	pinRes, err := db.QueryViralArchivePosts(ViralArchivePostQuery{Preset: "pinned"})
	if err != nil {
		t.Fatalf("query pinned: %v", err)
	}
	foundStreak := false
	for _, it := range pinRes.Items {
		if it.PostKey == sp.PostKey && it.FromPinned {
			foundStreak = true
		}
	}
	if !foundStreak {
		t.Fatalf("expected p_streak in pinned preset")
	}
	// Unpin snaps[0]; p_streak is still in snaps[1] (pinned), so from_pinned stays true!
	_ = db.SetViralArchivePinned(snaps[0].ck, false)
	histAfterHalfUnpin, _ := db.GetViralArchivePostHistory(sp.PostKey)
	pinCount := 0
	for _, a := range histAfterHalfUnpin {
		if a.Pinned {
			pinCount++
		}
	}
	if pinCount != 1 {
		t.Fatalf("expected 1 pinned appearance remaining, got %d", pinCount)
	}
	// Unpin snaps[1] -> p_streak no longer pinned
	_ = db.SetViralArchivePinned(snaps[1].ck, false)
	pinResAfter, _ := db.QueryViralArchivePosts(ViralArchivePostQuery{Preset: "pinned"})
	if pinResAfter.Total != 0 {
		t.Fatalf("expected 0 pinned posts after unpinning all, got %d", pinResAfter.Total)
	}

	// 7. Deleting one version decrements streak/hits; deleting all removes post + FTS5 row.
	if _, err := db.DeleteViralArchive(snaps[2].ck, ""); err != nil {
		t.Fatalf("delete snaps[2]: %v", err)
	}
	afterDel1, _ := db.QueryViralArchivePosts(ViralArchivePostQuery{Query: "手绘插画"})
	if afterDel1.Total != 1 || afterDel1.Items[0].HitCount != 2 || afterDel1.Items[0].ConsecutiveDays != 2 || afterDel1.Items[0].BestRank != 2 {
		t.Fatalf("expected reconciled hitCount=2 consecutiveDays=2 bestRank=2, got %+v", afterDel1.Items)
	}
	_, _ = db.DeleteViralArchive(snaps[0].ck, "")
	_, _ = db.DeleteViralArchive(snaps[1].ck, "")
	afterDelAll, _ := db.QueryViralArchivePosts(ViralArchivePostQuery{Query: "手绘插画"})
	if afterDelAll.Total != 0 {
		t.Fatalf("expected post deleted from pool & FTS5, got %d", afterDelAll.Total)
	}
}

func TestViralArchiveBackfillAndBulkCleanup_930(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "backfill-cleanup.sqlite")
	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	now := time.Now().UTC()
	// Insert 3 legacy plain-JSON versions directly via SQL (simulating pre-#930 database).
	for i := 1; i <= 3; i++ {
		ts := now.AddDate(0, 0, -i).Format(time.RFC3339)
		raw := fmt.Sprintf(`{"items":[{"id":"legacy_%d","title":"遗留快照文章%d","metrics":{"likes":%d}}]}`, i, i, i*100)
		_, err := db.sql.Exec(`
			INSERT INTO viral_archive_versions(id, cache_key, snapshot_id, request_id, action, label, scope, rank_date, canonical_params, payload, payload_bytes, platform, category, item_count, fetched_at, expires_at)
			VALUES(?, ?, '', '', 'rank.wechat_10w', '旧榜', '科技', ?, '{}', ?, 0, '', '', 1, ?, ?)`,
			fmt.Sprintf("leg:%02d", i), fmt.Sprintf("rank.wechat_10w|科技|2026-12-%02d", i), fmt.Sprintf("2026-12-%02d", i), raw, ts, ts)
		if err != nil {
			t.Fatalf("seed legacy %d: %v", i, err)
		}
	}

	if db.IsViralArchivePostsBackfillReady() {
		t.Fatalf("expected backfillReady=false before backfill")
	}

	// Run incremental backfill with batchSize=2 (should take 2 calls).
	n1, done1, err := db.BackfillViralArchivePosts(2)
	if err != nil || n1 != 2 || done1 {
		t.Fatalf("batch 1 unexpected: n=%d done=%v err=%v", n1, done1, err)
	}
	n2, done2, err := db.BackfillViralArchivePosts(2)
	if err != nil || n2 != 1 || !done2 {
		t.Fatalf("batch 2 unexpected: n=%d done=%v err=%v", n2, done2, err)
	}
	if !db.IsViralArchivePostsBackfillReady() {
		t.Fatalf("expected backfillReady=true after completing backfill")
	}
	postsRes, err := db.QueryViralArchivePosts(ViralArchivePostQuery{Query: "遗留快照"})
	if err != nil || postsRes.Total != 3 {
		t.Fatalf("expected 3 backfilled posts searchable via FTS5, got total=%d err=%v", postsRes.Total, err)
	}

	// Now seed data for BulkCleanupViralArchive rules:
	// - Topic older than 100 days (unpinned)
	// - Topic 45 days old (unpinned)
	// - Topic 100 days old (PINNED - must survive!)
	// - Rank archive with 5 versions (keep_latest_3_versions should prune 2)
	old100 := now.AddDate(0, 0, -100)
	old45 := now.AddDate(0, 0, -45)
	_ = db.PutViralArchiveVersion(ViralArchiveVersion{
		CacheKey: "topic:wechat.search_works|t100", SnapshotID: "t100", Action: "wechat.search_works", Label: "旧选题100",
		Payload: json.RawMessage(`{"items":[{"id":"t100_1","title":"百日前选题"}]}`), ItemCount: 1, FetchedAt: old100.Format(time.RFC3339),
	})
	_ = db.PutViralArchiveVersion(ViralArchiveVersion{
		CacheKey: "topic:wechat.search_works|t45", SnapshotID: "t45", Action: "wechat.search_works", Label: "旧选题45",
		Payload: json.RawMessage(`{"items":[{"id":"t45_1","title":"45日前选题"}]}`), ItemCount: 1, FetchedAt: old45.Format(time.RFC3339),
	})
	_ = db.PutViralArchiveVersion(ViralArchiveVersion{
		CacheKey: "topic:wechat.search_works|tpin", SnapshotID: "tpin", Action: "wechat.search_works", Label: "置顶旧选题",
		Payload: json.RawMessage(`{"items":[{"id":"tpin_1","title":"置顶保护选题"}]}`), ItemCount: 1, FetchedAt: old100.Format(time.RFC3339),
	})
	_ = db.SetViralArchivePinned("topic:wechat.search_works|tpin", true)

	for i := 1; i <= 5; i++ {
		ft := now.Add(time.Duration(-i) * time.Hour).Format(time.RFC3339)
		_ = db.PutViralArchiveVersion(ViralArchiveVersion{
			CacheKey: "rank.douyin_hot|娱乐|2026-12-20", SnapshotID: fmt.Sprintf("mv-%d", i), Action: "rank.douyin_hot", Label: "抖音热门",
			Payload: json.RawMessage(fmt.Sprintf(`{"items":[{"id":"mv_%d","title":"多版本样本%d"}]}`, i, i)), ItemCount: 1, FetchedAt: ft,
		})
	}

	// 1. preview_all reports exact counts for all 4 rules without deleting anything.
	prev, err := db.BulkCleanupViralArchive("preview_all", true)
	if err != nil {
		t.Fatalf("preview_all: %v", err)
	}
	if prev.Rules["older_topics_90d"].ArchiveCount != 1 || prev.Rules["older_topics_90d"].VersionCount != 1 {
		t.Fatalf("unexpected older_topics_90d preview: %+v", prev.Rules["older_topics_90d"])
	}
	if prev.Rules["older_topics_30d"].ArchiveCount != 2 || prev.Rules["older_topics_30d"].VersionCount != 2 {
		t.Fatalf("unexpected older_topics_30d preview: %+v", prev.Rules["older_topics_30d"])
	}
	if prev.Rules["keep_latest_3_versions"].ArchiveCount != 0 || prev.Rules["keep_latest_3_versions"].VersionCount != 2 {
		t.Fatalf("unexpected keep_latest_3_versions preview: %+v", prev.Rules["keep_latest_3_versions"])
	}

	// 2. Execute keep_latest_3_versions
	resKeep3, err := db.BulkCleanupViralArchive("keep_latest_3_versions", false)
	if err != nil || resKeep3.DeletedVersions != 2 || resKeep3.DeletedArchives != 0 {
		t.Fatalf("keep_latest_3_versions exec unexpected: %+v err=%v", resKeep3, err)
	}

	// 3. Execute older_topics_30d -> removes t100 and t45, preserves pinned tpin!
	res30, err := db.BulkCleanupViralArchive("older_topics_30d", false)
	if err != nil || res30.DeletedArchives != 2 || res30.DeletedVersions != 2 || res30.ReclaimedBytes <= 0 {
		t.Fatalf("older_topics_30d exec unexpected: %+v err=%v", res30, err)
	}

	// 4. Execute all_unpinned_local -> only pinned tpin survives!
	resAll, err := db.BulkCleanupViralArchive("all_unpinned_local", false)
	if err != nil || resAll.Summary == nil || resAll.Summary.TotalArchives != 1 || resAll.Summary.PinnedCount != 1 {
		t.Fatalf("all_unpinned_local exec unexpected: %+v err=%v", resAll, err)
	}
	surviving, _ := db.QueryViralArchivePosts(ViralArchivePostQuery{Preset: "pinned"})
	if surviving.Total != 1 || surviving.Items[0].Title != "置顶保护选题" {
		t.Fatalf("expected only pinned topic post surviving, got %+v", surviving.Items)
	}
}
