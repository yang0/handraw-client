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

func TestViralArchiveGzipNoDuplicationAndLegacyFallback_930(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "gzip.sqlite"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	now := time.Now().UTC()
	ck := "rank.xhs_hot|美食|2026-12-20"
	// Build a repetitive JSON payload that compresses significantly with gzip.
	items := make([]map[string]any, 0, 25)
	for i := 0; i < 25; i++ {
		items = append(items, map[string]any{
			"id":         "note_" + string(rune('a'+i)),
			"title":      "小红书爆款手绘美食插画教程与运营拆解分享",
			"summary":    "详细记录高赞笔记的封面构图、配色技巧与互动引导方法论，适合新手直接复用。",
			"authorName": "手绘美食家",
			"metrics":    map[string]any{"likes": 1200 + i*10, "views": 30000},
		})
	}
	rawJSON, _ := json.Marshal(map[string]any{"ok": true, "items": items})

	if err := db.PutViralArchiveVersion(ViralArchiveVersion{
		CacheKey:   ck,
		SnapshotID: "snap-gz-1",
		Action:     "rank.xhs_hot",
		Label:      "小红书热门笔记榜",
		Scope:      "美食",
		RankDate:   "2026-12-20",
		Payload:    rawJSON,
		ItemCount:  len(items),
		FetchedAt:  now.Format(time.RFC3339),
		ExpiresAt:  now.Add(12 * time.Hour).Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("put gzipped version: %v", err)
	}

	// Verify stored bytes in viral_archive_versions are gzipped (0x1f 0x8b) and payload_bytes matches compressed size.
	var storedBytes []byte
	var payloadBytes int
	var plat, cat string
	if err := db.sql.QueryRow(`SELECT payload, payload_bytes, platform, category FROM viral_archive_versions WHERE cache_key = ?`, ck).
		Scan(&storedBytes, &payloadBytes, &plat, &cat); err != nil {
		t.Fatalf("query raw stored payload: %v", err)
	}
	if len(storedBytes) < 2 || storedBytes[0] != 0x1f || storedBytes[1] != 0x8b {
		t.Fatalf("expected gzip magic 0x1f 0x8b, got %x", storedBytes[:min(4, len(storedBytes))])
	}
	if payloadBytes != len(storedBytes) || payloadBytes >= len(rawJSON) {
		t.Fatalf("expected compressed payload_bytes=%d < raw=%d", payloadBytes, len(rawJSON))
	}
	if plat != "xiaohongshu" || cat != "rank" {
		t.Fatalf("expected platform=xiaohongshu category=rank, got %q %q", plat, cat)
	}

	// Verify viral_rank_cache does NOT duplicate the full JSON payload.
	var cachePayload string
	var latestVerID string
	if err := db.sql.QueryRow(`SELECT payload, latest_version_id FROM viral_rank_cache WHERE cache_key = ?`, ck).
		Scan(&cachePayload, &latestVerID); err != nil {
		t.Fatalf("query viral_rank_cache: %v", err)
	}
	if cachePayload != "" || latestVerID == "" {
		t.Fatalf("expected empty viral_rank_cache.payload and non-empty latest_version_id, got payloadLen=%d verID=%q", len(cachePayload), latestVerID)
	}

	// Verify GetViralRankCache and GetViralArchiveVersionOpts transparently decompress.
	cached, err := db.GetViralRankCache(ck)
	if err != nil || cached == nil || string(cached.Payload) != string(rawJSON) {
		t.Fatalf("GetViralRankCache mismatch: err=%v len=%d want=%d", err, len(cached.Payload), len(rawJSON))
	}
	ver, _, prevKeys, err := db.GetViralArchiveVersionOpts(ck, "", false)
	if err != nil || ver == nil || string(ver.Payload) != string(rawJSON) || len(prevKeys) != 0 {
		t.Fatalf("GetViralArchiveVersionOpts(false) mismatch: err=%v prevKeys=%v", err, prevKeys)
	}

	// Verify legacy plain-UTF8 TEXT row reads cleanly alongside gzipped BLOB rows.
	legacyCK := "rank.wechat_10w|历史明文|2026-11-01"
	legacyJSON := `{"ok":true,"items":[{"id":"leg1","title":"旧版明文JSON测试"}]}`
	_, err = db.sql.Exec(`
		INSERT INTO viral_archive_versions(id, cache_key, snapshot_id, request_id, action, label, scope, rank_date, canonical_params, payload, payload_bytes, platform, category, item_count, fetched_at, expires_at)
		VALUES('leg:v1', ?, '', '', 'rank.wechat_10w', '公众号 10W+ 爆文榜', '历史明文', '2026-11-01', '{}', ?, ?, '', '', 1, ?, ?)`,
		legacyCK, legacyJSON, len(legacyJSON), now.Add(-10*24*time.Hour).Format(time.RFC3339), now.Format(time.RFC3339))
	if err != nil {
		t.Fatalf("insert legacy version: %v", err)
	}
	_, err = db.sql.Exec(`
		INSERT INTO viral_rank_cache(cache_key, action, scope, rank_date, payload, latest_version_id, item_count, fetched_at, expires_at)
		VALUES(?, 'rank.wechat_10w', '历史明文', '2026-11-01', ?, '', 1, ?, ?)`,
		legacyCK, legacyJSON, now.Add(-10*24*time.Hour).Format(time.RFC3339), now.Format(time.RFC3339))
	if err != nil {
		t.Fatalf("insert legacy cache: %v", err)
	}
	legVer, _, _, err := db.GetViralArchiveVersion(legacyCK, "")
	if err != nil || legVer == nil || string(legVer.Payload) != legacyJSON {
		t.Fatalf("legacy GetViralArchiveVersion failed: err=%v got=%q", err, string(legVer.Payload))
	}
	legCache, err := db.GetViralRankCache(legacyCK)
	if err != nil || legCache == nil || string(legCache.Payload) != legacyJSON {
		t.Fatalf("legacy GetViralRankCache failed: err=%v got=%q", err, string(legCache.Payload))
	}
}

func TestViralArchivePinnedAgeProtectionAndOrphanPinCleanup_930(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "pin-protect.sqlite"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	now := time.Now().UTC()
	pinnedCK := "rank.wechat_10w|置顶常青|2026-01-01"
	unpinnedOldCK := "rank.wechat_10w|过期清理|2026-01-02"

	// Put pinnedCK as recent first, pin it, then age it back 220 days.
	if err := db.PutViralArchiveVersion(ViralArchiveVersion{
		CacheKey:   pinnedCK,
		SnapshotID: "snap-pin",
		Action:     "rank.wechat_10w",
		Label:      "置顶老榜",
		Payload:    json.RawMessage(`{"items":[{"id":"pin1","title":"常青置顶爆款"}]}`),
		ItemCount:  1,
		FetchedAt:  now.Format(time.RFC3339),
		ExpiresAt:  now.Add(12 * time.Hour).Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("put pinned: %v", err)
	}
	if err := db.SetViralArchivePinned(pinnedCK, true); err != nil {
		t.Fatalf("pin: %v", err)
	}
	old220 := now.Add(-220 * 24 * time.Hour).Format(time.RFC3339)
	_, _ = db.sql.Exec(`UPDATE viral_archive_versions SET fetched_at = ? WHERE cache_key = ?`, old220, pinnedCK)
	_, _ = db.sql.Exec(`UPDATE viral_rank_cache SET fetched_at = ? WHERE cache_key = ?`, old220, pinnedCK)

	// Insert an orphan pin row with no versions.
	_, _ = db.sql.Exec(`INSERT INTO viral_archive_pins(cache_key, pinned_at) VALUES('orphan:key', ?)`, now.Format(time.RFC3339))

	// Put unpinned 220d-old version -> Put triggers prune!
	if err := db.PutViralArchiveVersion(ViralArchiveVersion{
		CacheKey:   unpinnedOldCK,
		SnapshotID: "snap-old",
		Action:     "rank.wechat_10w",
		Label:      "过期老榜",
		Payload:    json.RawMessage(`{"items":[{"id":"old1","title":"已过期爆款"}]}`),
		ItemCount:  1,
		FetchedAt:  old220,
		ExpiresAt:  old220,
	}); err != nil {
		t.Fatalf("put unpinned old: %v", err)
	}

	// Pinned 220d-old archive MUST survive; unpinned 220d-old MUST be pruned; orphan pin MUST be cleaned!
	page, err := db.ListViralArchiveEntriesPage(ViralArchiveListQuery{Category: "all", Limit: 50})
	if err != nil {
		t.Fatalf("list page: %v", err)
	}
	if len(page.Items) != 1 || page.Items[0].CacheKey != pinnedCK || !page.Items[0].Pinned {
		t.Fatalf("expected only pinnedCK surviving, got %+v", page.Items)
	}
	var orphanCnt int
	_ = db.sql.QueryRow(`SELECT COUNT(*) FROM viral_archive_pins WHERE cache_key = 'orphan:key'`).Scan(&orphanCnt)
	if orphanCnt != 0 {
		t.Fatalf("expected orphan pin cleaned up, got %d", orphanCnt)
	}
}

func TestViralArchivePagePaginationAndFacets_930(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "facets.sqlite"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	dec := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	nov := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)

	seed := []ViralArchiveVersion{
		{CacheKey: "rank.xhs_hot|美妆|2026-12-15", Action: "rank.xhs_hot", Label: "小红书热门笔记榜", Scope: "美妆", RankDate: "2026-12-15", Payload: json.RawMessage(`{"items":[{"id":"1","title":"A"}]}`), ItemCount: 1, FetchedAt: dec.Format(time.RFC3339)},
		{CacheKey: "rank.wechat_10w|科技|2026-12-14", Action: "rank.wechat_10w", Label: "公众号 10W+ 爆文榜", Scope: "科技", RankDate: "2026-12-14", Payload: json.RawMessage(`{"items":[{"id":"2","title":"B"}]}`), ItemCount: 1, FetchedAt: dec.Add(-24 * time.Hour).Format(time.RFC3339)},
		{CacheKey: "topic:douyin.search_works|abc", Action: "douyin.search_works", Label: "抖音找选题", Scope: "AI绘画", RankDate: "p=1", Payload: json.RawMessage(`{"items":[{"id":"3","title":"C"}]}`), ItemCount: 1, FetchedAt: nov.Format(time.RFC3339)},
	}
	for _, v := range seed {
		if err := db.PutViralArchiveVersion(v); err != nil {
			t.Fatalf("seed %s: %v", v.CacheKey, err)
		}
	}
	if err := db.SetViralArchivePinned("topic:douyin.search_works|abc", true); err != nil {
		t.Fatalf("pin: %v", err)
	}

	page1, err := db.ListViralArchiveEntriesPage(ViralArchiveListQuery{Offset: 0, Limit: 2})
	if err != nil {
		t.Fatalf("page1: %v", err)
	}
	if page1.TotalMatching != 3 || page1.TotalAll != 3 || len(page1.Items) != 2 {
		t.Fatalf("unexpected page1 totals: matching=%d all=%d len=%d", page1.TotalMatching, page1.TotalAll, len(page1.Items))
	}
	// Pinned entry sorted first
	if page1.Items[0].CacheKey != "topic:douyin.search_works|abc" || page1.Items[0].Platform != "douyin" || page1.Items[0].Month != "2026-11" {
		t.Fatalf("unexpected first item: %+v", page1.Items[0])
	}
	if page1.Facets.ByCategory["all"] != 3 || page1.Facets.ByCategory["pinned"] != 1 || page1.Facets.ByCategory["rank"] != 2 || page1.Facets.ByCategory["topic"] != 1 {
		t.Fatalf("unexpected byCategory facets: %+v", page1.Facets.ByCategory)
	}
	if page1.Facets.ByPlatform["xiaohongshu"] != 1 || page1.Facets.ByPlatform["wechat_article"] != 1 || page1.Facets.ByPlatform["douyin"] != 1 {
		t.Fatalf("unexpected byPlatform facets: %+v", page1.Facets.ByPlatform)
	}
	if len(page1.Facets.ByMonth) != 2 || page1.Facets.ByMonth[0].Month != "2026-12" || page1.Facets.ByMonth[0].Count != 2 {
		t.Fatalf("unexpected byMonth facets: %+v", page1.Facets.ByMonth)
	}

	// Filter by month=2026-11
	novPage, err := db.ListViralArchiveEntriesPage(ViralArchiveListQuery{Month: "2026-11", Limit: 10})
	if err != nil || novPage.TotalMatching != 1 || len(novPage.Items) != 1 || novPage.Items[0].Platform != "douyin" {
		t.Fatalf("month filter failed: err=%v res=%+v", err, novPage)
	}

	// Filter by platform=xhs alias
	xhsPage, err := db.ListViralArchiveEntriesPage(ViralArchiveListQuery{Platform: "xhs", Limit: 10})
	if err != nil || xhsPage.TotalMatching != 1 || xhsPage.Items[0].Platform != "xiaohongshu" {
		t.Fatalf("platform filter failed: err=%v res=%+v", err, xhsPage)
	}
}
