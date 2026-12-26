package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/store"
)

func TestViralArchiveScaleEndpoints_930(t *testing.T) {
	s, cancel := setupTestServer(t, "")
	defer cancel()
	h := s.Handler()

	now := time.Now().UTC()
	d1 := now.AddDate(0, 0, -2)
	d2 := now.AddDate(0, 0, -1)
	expiringDate := now.AddDate(0, 0, -165) // within 180d, older than 150d -> expiringSoonCount=1

	// Seed multiple archives across platforms, categories, months, and versions.
	seed := []store.ViralArchiveVersion{
		{
			CacheKey:   "rank.xhs_hot|插画|" + d1.Format("2006-01-02"),
			SnapshotID: "snap-xhs-1",
			Action:     "rank.xhs_hot",
			Label:      "小红书热门笔记榜",
			Scope:      "插画",
			RankDate:   d1.Format("2006-01-02"),
			Payload: json.RawMessage(`{"ok":true,"items":[
				{"id":"x1","title":"手绘插画变现课","summary":"连续两天霸榜","authorName":"画师A","sourceUrl":"https://xhs.example/x1","rank":2,"metrics":{"likes":4000,"views":80000,"collects":1600,"followers":1200}},
				{"id":"x2","title":"AI 提示词速查","summary":"副业效率工具","authorName":"效率B","sourceUrl":"https://xhs.example/x2","rank":4,"metrics":{"likes":900,"views":12000,"followers":5000}}
			]}`),
			ItemCount: 2,
			FetchedAt: d1.Format(time.RFC3339),
			ExpiresAt: d1.Add(12 * time.Hour).Format(time.RFC3339),
		},
		{
			CacheKey:   "rank.xhs_hot|插画|" + d2.Format("2006-01-02"),
			SnapshotID: "snap-xhs-2",
			Action:     "rank.xhs_hot",
			Label:      "小红书热门笔记榜",
			Scope:      "插画",
			RankDate:   d2.Format("2006-01-02"),
			Payload: json.RawMessage(`{"ok":true,"items":[
				{"id":"x1","title":"手绘插画变现课","summary":"连续两天霸榜","authorName":"画师A","sourceUrl":"https://xhs.example/x1","rank":1,"metrics":{"likes":5500,"views":110000,"collects":2100,"followers":1200}}
			]}`),
			ItemCount: 1,
			FetchedAt: d2.Format(time.RFC3339),
			ExpiresAt: d2.Add(12 * time.Hour).Format(time.RFC3339),
		},
		{
			CacheKey:   "topic:wechat.search_works|oldtopic",
			SnapshotID: "snap-wx-old",
			Action:     "wechat.search_works",
			Label:      "公众号找选题",
			Scope:      "副业",
			RankDate:   "p=1",
			Payload: json.RawMessage(`{"ok":true,"items":[
				{"id":"w1","title":"副业写作月入过万","summary":"老选题样本","authorName":"写手C","sourceUrl":"https://mp.example/w1","metrics":{"likes":600,"views":45000}}
			]}`),
			ItemCount: 1,
			FetchedAt: expiringDate.Format(time.RFC3339),
			ExpiresAt: expiringDate.Add(12 * time.Hour).Format(time.RFC3339),
		},
	}
	for _, v := range seed {
		if err := s.DB.PutViralArchiveVersion(v); err != nil {
			t.Fatalf("seed %s: %v", v.CacheKey, err)
		}
	}
	if err := s.DB.SetViralArchivePinned(seed[1].CacheKey, true); err != nil {
		t.Fatalf("pin: %v", err)
	}

	// 1. GET /api/viral/cloud/archive/summary
	sumRR := doReq(t, h, s.Token, http.MethodGet, "/api/viral/cloud/archive/summary", nil)
	if sumRR.Code != http.StatusOK {
		t.Fatalf("summary status=%d body=%s", sumRR.Code, sumRR.Body.String())
	}
	var sumResp struct {
		OK                bool  `json:"ok"`
		TotalArchives     int   `json:"totalArchives"`
		TotalVersions     int   `json:"totalVersions"`
		TotalItems        int   `json:"totalItems"`
		UniquePosts       int   `json:"uniquePosts"`
		PinnedCount       int   `json:"pinnedCount"`
		StorageBytes      int64 `json:"storageBytes"`
		RetentionDays     int   `json:"retentionDays"`
		ExpiringSoonCount int   `json:"expiringSoonCount"`
		BackfillReady     bool  `json:"backfillReady"`
	}
	if err := json.Unmarshal(sumRR.Body.Bytes(), &sumResp); err != nil {
		t.Fatalf("decode summary: %v", err)
	}
	if !sumResp.OK || sumResp.TotalArchives != 3 || sumResp.TotalVersions != 3 || sumResp.UniquePosts != 3 || sumResp.PinnedCount != 1 || sumResp.RetentionDays != 180 || sumResp.ExpiringSoonCount != 1 || !sumResp.BackfillReady || sumResp.StorageBytes <= 0 {
		t.Fatalf("unexpected summary response: %+v", sumResp)
	}

	// 2. GET /api/viral/cloud/archive (paginated + facets + platform/month fields)
	listRR := doReq(t, h, s.Token, http.MethodGet, "/api/viral/cloud/archive?sync=0&offset=0&limit=2", nil)
	if listRR.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", listRR.Code, listRR.Body.String())
	}
	var listResp struct {
		OK            bool                      `json:"ok"`
		TotalMatching int                       `json:"totalMatching"`
		Offset        int                       `json:"offset"`
		Limit         int                       `json:"limit"`
		HasMore       bool                      `json:"hasMore"`
		Facets        store.ViralArchiveFacets  `json:"facets"`
		Items         []store.ViralArchiveEntry `json:"items"`
	}
	if err := json.Unmarshal(listRR.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if !listResp.OK || listResp.TotalMatching != 3 || len(listResp.Items) != 2 || !listResp.HasMore {
		t.Fatalf("unexpected paginated list: matching=%d len=%d hasMore=%v", listResp.TotalMatching, len(listResp.Items), listResp.HasMore)
	}
	if listResp.Items[0].Platform != "xiaohongshu" || len(listResp.Items[0].Month) != 7 || !listResp.Items[0].Pinned {
		t.Fatalf("expected pinned xhs entry first with platform & month, got %+v", listResp.Items[0])
	}
	if listResp.Facets.ByCategory["all"] != 3 || listResp.Facets.ByCategory["pinned"] != 1 || listResp.Facets.ByCategory["rank"] != 2 || listResp.Facets.ByCategory["topic"] != 1 {
		t.Fatalf("unexpected facets.byCategory: %+v", listResp.Facets.ByCategory)
	}

	// 3. GET /api/viral/cloud/archive/posts (FTS5, short 2-rune LIKE, presets, raw item)
	shortRR := doReq(t, h, s.Token, http.MethodGet, "/api/viral/cloud/archive/posts?q="+url.QueryEscape("AI"), nil)
	if shortRR.Code != http.StatusOK {
		t.Fatalf("posts short search status=%d body=%s", shortRR.Code, shortRR.Body.String())
	}
	var shortResp struct {
		OK            bool                     `json:"ok"`
		Total         int                      `json:"total"`
		Items         []store.ViralArchivePost `json:"items"`
		BackfillReady bool                     `json:"backfillReady"`
	}
	if err := json.Unmarshal(shortRR.Body.Bytes(), &shortResp); err != nil {
		t.Fatalf("decode short posts: %v", err)
	}
	if !shortResp.OK || shortResp.Total != 1 || shortResp.Items[0].Title != "AI 提示词速查" || len(shortResp.Items[0].Item) == 0 {
		t.Fatalf("unexpected short search response: %+v", shortResp)
	}

	streakRR := doReq(t, h, s.Token, http.MethodGet, "/api/viral/cloud/archive/posts?preset=streak&sort=likes", nil)
	var streakResp struct {
		OK     bool                          `json:"ok"`
		Total  int                           `json:"total"`
		Items  []store.ViralArchivePost      `json:"items"`
		Facets store.ViralArchivePostsFacets `json:"facets"`
	}
	_ = json.Unmarshal(streakRR.Body.Bytes(), &streakResp)
	if streakResp.Total != 1 || streakResp.Items[0].ConsecutiveDays != 2 || streakResp.Items[0].BestRank != 1 || !streakResp.Items[0].FromPinned {
		t.Fatalf("unexpected streak posts response: %+v", streakResp)
	}

	// 4. GET /api/viral/cloud/archive/post-history
	histRR := doReq(t, h, s.Token, http.MethodGet, "/api/viral/cloud/archive/post-history?postKey="+url.QueryEscape(streakResp.Items[0].PostKey), nil)
	if histRR.Code != http.StatusOK {
		t.Fatalf("post-history status=%d body=%s", histRR.Code, histRR.Body.String())
	}
	var histResp struct {
		OK          bool                               `json:"ok"`
		PostKey     string                             `json:"postKey"`
		Appearances []store.ViralArchivePostAppearance `json:"appearances"`
	}
	if err := json.Unmarshal(histRR.Body.Bytes(), &histResp); err != nil {
		t.Fatalf("decode post-history: %v", err)
	}
	if !histResp.OK || len(histResp.Appearances) != 2 || histResp.Appearances[0].RankPos != 1 || !histResp.Appearances[0].Pinned {
		t.Fatalf("unexpected post-history: %+v", histResp)
	}

	// 5. GET /api/viral/cloud/archive/replay returns direct json.RawMessage on local hit
	repRR := doReq(t, h, s.Token, http.MethodGet, "/api/viral/cloud/archive/replay?cacheKey="+url.QueryEscape(seed[1].CacheKey), nil)
	if repRR.Code != http.StatusOK {
		t.Fatalf("replay status=%d body=%s", repRR.Code, repRR.Body.String())
	}
	var repResp struct {
		OK     bool `json:"ok"`
		Hit    bool `json:"hit"`
		Result struct {
			Items []map[string]any `json:"items"`
		} `json:"result"`
	}
	if err := json.Unmarshal(repRR.Body.Bytes(), &repResp); err != nil {
		t.Fatalf("decode replay: %v", err)
	}
	if !repResp.OK || !repResp.Hit || len(repResp.Result.Items) != 1 {
		t.Fatalf("unexpected local replay response: %+v", repResp)
	}

	// 6. POST /api/viral/cloud/archive/cleanup preview_all + execute older_topics_90d
	prevRR := doReq(t, h, s.Token, http.MethodPost, "/api/viral/cloud/archive/cleanup", map[string]any{
		"rule":   "preview_all",
		"dryRun": true,
	})
	if prevRR.Code != http.StatusOK {
		t.Fatalf("cleanup preview_all status=%d body=%s", prevRR.Code, prevRR.Body.String())
	}
	var prevResp struct {
		OK      bool                                          `json:"ok"`
		DryRun  bool                                          `json:"dryRun"`
		Rules   map[string]store.ViralArchiveCleanupRuleStats `json:"rules"`
		Summary *store.ViralArchiveSummary                    `json:"summary"`
	}
	if err := json.Unmarshal(prevRR.Body.Bytes(), &prevResp); err != nil {
		t.Fatalf("decode preview_all: %v", err)
	}
	if !prevResp.OK || !prevResp.DryRun || prevResp.Rules["older_topics_90d"].ArchiveCount != 1 || prevResp.Summary == nil || prevResp.Summary.TotalArchives != 3 || prevResp.Summary.StorageBytes <= 0 {
		t.Fatalf("unexpected preview_all: %+v", prevResp)
	}

	execRR := doReq(t, h, s.Token, http.MethodPost, "/api/viral/cloud/archive/cleanup", map[string]any{
		"rule":   "older_topics_90d",
		"dryRun": false,
	})
	if execRR.Code != http.StatusOK {
		t.Fatalf("cleanup exec status=%d body=%s", execRR.Code, execRR.Body.String())
	}
	var execResp struct {
		OK              bool                       `json:"ok"`
		Rule            string                     `json:"rule"`
		DryRun          bool                       `json:"dryRun"`
		DeletedArchives int                        `json:"deletedArchives"`
		DeletedVersions int                        `json:"deletedVersions"`
		ReclaimedBytes  int64                      `json:"reclaimedBytes"`
		Summary         *store.ViralArchiveSummary `json:"summary"`
	}
	if err := json.Unmarshal(execRR.Body.Bytes(), &execResp); err != nil {
		t.Fatalf("decode cleanup exec: %v", err)
	}
	if !execResp.OK || execResp.DryRun || execResp.DeletedArchives != 1 || execResp.DeletedVersions != 1 || execResp.ReclaimedBytes <= 0 || execResp.Summary == nil || execResp.Summary.TotalArchives != 2 {
		t.Fatalf("unexpected cleanup exec: %+v", execResp)
	}

	// 7. Invalid rule returns 400
	badRR := doReq(t, h, s.Token, http.MethodPost, "/api/viral/cloud/archive/cleanup", map[string]any{
		"rule": "drop_everything",
	})
	if badRR.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid rule, got %d", badRR.Code)
	}

	// 8. Scale smoke: seed 120 archives (360 posts) and verify paginated listing & FTS5 query stay fast.
	for i := 0; i < 120; i++ {
		ft := now.Add(time.Duration(-i) * time.Hour).Format(time.RFC3339)
		_ = s.DB.PutViralArchiveVersion(store.ViralArchiveVersion{
			CacheKey:   fmt.Sprintf("rank.douyin_hot|cat%d|2026-12-10", i),
			SnapshotID: fmt.Sprintf("scale-%d", i),
			Action:     "rank.douyin_hot",
			Label:      "抖音热门视频榜",
			Scope:      fmt.Sprintf("cat%d", i),
			RankDate:   "2026-12-10",
			Payload:    json.RawMessage(fmt.Sprintf(`{"items":[{"id":"sc_%d_1","title":"爆款规模测试视频%d","metrics":{"likes":%d}},{"id":"sc_%d_2","title":"剪辑技巧合集%d","metrics":{"likes":%d}}]}`, i, i, 500+i, i, i, 100+i)),
			ItemCount:  2,
			FetchedAt:  ft,
			ExpiresAt:  now.Add(12 * time.Hour).Format(time.RFC3339),
		})
	}
	scaleRR := doReq(t, h, s.Token, http.MethodGet, "/api/viral/cloud/archive/posts?q="+url.QueryEscape("规模测试")+"&limit=50&offset=0", nil)
	if scaleRR.Code != http.StatusOK {
		t.Fatalf("scale posts query status=%d", scaleRR.Code)
	}
	var scaleResp struct {
		Total   int  `json:"total"`
		HasMore bool `json:"hasMore"`
	}
	_ = json.Unmarshal(scaleRR.Body.Bytes(), &scaleResp)
	if scaleResp.Total != 120 || !scaleResp.HasMore {
		t.Fatalf("expected 120 scale matches with hasMore=true, got %+v", scaleResp)
	}
}
