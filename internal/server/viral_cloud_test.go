package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/viral"
)

func TestViralCloudRelayProxyAndOnDemandSync(t *testing.T) {
	queryCalls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/v1/viral-data/catalog":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"enabled":         true,
				"configured":      true,
				"defaultRankDate": "2026-12-13",
				"ranks": []map[string]any{
					{"action": "rank.wechat_10w", "label": "公众号 10万+ 爆文榜", "basePriceCents": 6, "cachePriceCents": 3, "enabled": true},
				},
			})
		case r.Method == "POST" && r.URL.Path == "/api/v1/viral-data/quote":
			if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
				w.WriteHeader(http.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "unauthorized"})
				return
			}
			var body struct {
				Items []map[string]any `json:"items"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			items := make([]map[string]any, 0, len(body.Items))
			for _, it := range body.Items {
				items = append(items, map[string]any{
					"action":          it["action"],
					"status":          "cache_hit",
					"cacheHit":        true,
					"entitled":        false,
					"priceCents":      3,
					"basePriceCents":  6,
					"cachePriceCents": 3,
					"enabled":         true,
				})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"enabled":      true,
				"balanceCents": 500,
				"totalCents":   len(items) * 3,
				"sufficient":   true,
				"items":        items,
			})
		case r.Method == "POST" && r.URL.Path == "/api/v1/viral-data/query":
			queryCalls++
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":         true,
				"snapshotId": "snap-001",
				"fetchedAt":  "2026-12-14T11:05:00+08:00",
				"items": []map[string]any{
					{
						"id":          "wx_art_1",
						"title":       "AI 画风实战十万加爆文拆解",
						"summary":     "深度拆解爆文结构",
						"authorName":  "手绘风研究院",
						"sourceUrl":   "https://mp.weixin.qq.com/s/test_cloud_1",
						"contentType": "article",
						"metrics": map[string]any{
							"views":    100000,
							"likes":    2400,
							"collects": 680,
						},
					},
				},
				"billing": map[string]any{
					"status":       "settled",
					"cacheHit":     true,
					"chargedCents": 3,
					"balanceCents": 497,
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()

	s, cancel := setupTestServer(t, upstream.URL)
	defer cancel()
	h := s.Handler()

	// Save and isolate local SiteToken so tests never collide with user's desktop login
	origToken, origErr := secrets.Get(secrets.SiteToken)
	_ = secrets.Delete(secrets.SiteToken)
	t.Cleanup(func() {
		if origErr == nil && origToken != "" {
			_ = secrets.Set(secrets.SiteToken, origToken)
		} else {
			_ = secrets.Delete(secrets.SiteToken)
		}
	})

	// 1. Catalog is public (works even before login).
	catRR := doReq(t, h, s.Token, "GET", "/api/viral/cloud/catalog", nil)
	if catRR.Code != 200 || !strings.Contains(catRR.Body.String(), "rank.wechat_10w") {
		t.Fatalf("catalog failed: %d %s", catRR.Code, catRR.Body.String())
	}

	// 2. Quote requires site login.
	unauthRR := doReq(t, h, s.Token, "POST", "/api/viral/cloud/quote", map[string]any{"action": "rank.wechat_10w"})
	if unauthRR.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when not logged in, got %d", unauthRR.Code)
	}

	// Simulate logged-in site token (restored on test exit).
	_ = secrets.Set(secrets.SiteToken, "hwt_test_token_123")

	// 3. Add cloud WeChat account.
	addRR := doReq(t, h, s.Token, "POST", "/api/viral/cloud/accounts", map[string]any{
		"platform": "wechat_article",
		"name":     "手绘风研究院",
		"account":  "handraw_lab",
		"wxId":     "gh_handraw_123",
	})
	if addRR.Code != 200 {
		t.Fatalf("add cloud account failed: %d %s", addRR.Code, addRR.Body.String())
	}
	var addResp struct {
		OK      bool               `json:"ok"`
		Created bool               `json:"created"`
		Account viral.RadarAccount `json:"account"`
	}
	if err := json.Unmarshal(addRR.Body.Bytes(), &addResp); err != nil || !addResp.OK || !addResp.Created {
		t.Fatalf("unexpected add response: %s", addRR.Body.String())
	}
	if addResp.Account.Engine != viral.RadarEngineCloud {
		t.Fatalf("expected engine=cloud, got %q", addResp.Account.Engine)
	}

	// 4. Free local TriggerSync MUST skip cloud accounts (zero auto-charge!).
	syncLocalRR := doReq(t, h, s.Token, "POST", "/api/viral/radar/sync", map[string]any{
		"accountId": addResp.Account.ID,
	})
	if syncLocalRR.Code != 200 {
		t.Fatalf("local sync failed: %d %s", syncLocalRR.Code, syncLocalRR.Body.String())
	}
	if queryCalls != 0 {
		t.Fatalf("free local sync must never call paid upstream, got %d calls", queryCalls)
	}
	if strings.Contains(syncLocalRR.Body.String(), `"directStarted":1`) || strings.Contains(syncLocalRR.Body.String(), `"extQueued":1`) {
		t.Fatalf("cloud account must not be started or queued by local TriggerSync: %s", syncLocalRR.Body.String())
	}

	// 5. Quote by accountIds returns exact cloud quote.
	qRR := doReq(t, h, s.Token, "POST", "/api/viral/cloud/quote", map[string]any{
		"accountIds": []string{addResp.Account.ID},
	})
	if qRR.Code != 200 || !strings.Contains(qRR.Body.String(), `"totalCents":3`) {
		t.Fatalf("account quote failed: %d %s", qRR.Code, qRR.Body.String())
	}

	// 6. Explicit user-confirmed cloud sync fetches & ingests into local RadarService.
	cloudSyncRR := doReq(t, h, s.Token, "POST", "/api/viral/cloud/sync", map[string]any{
		"accountIds": []string{addResp.Account.ID},
	})
	if cloudSyncRR.Code != 200 || !strings.Contains(cloudSyncRR.Body.String(), `"synced":1`) || !strings.Contains(cloudSyncRR.Body.String(), `"totalChargedCents":3`) {
		t.Fatalf("cloud sync failed: %d %s", cloudSyncRR.Code, cloudSyncRR.Body.String())
	}
	if queryCalls != 1 {
		t.Fatalf("expected exactly 1 upstream query call, got %d", queryCalls)
	}

	// Verify ingested post appears in local radar posts list.
	postsRR := doReq(t, h, s.Token, "GET", "/api/viral/radar/posts?platform=wechat_article", nil)
	if postsRR.Code != 200 || !strings.Contains(postsRR.Body.String(), "AI 画风实战十万加爆文拆解") {
		t.Fatalf("expected ingested cloud post in radar posts: %d %s", postsRR.Code, postsRR.Body.String())
	}

	// 7. Save a hot-ranking item directly to local Viral Vault.
	saveRR := doReq(t, h, s.Token, "POST", "/api/viral/cloud/save-item", map[string]any{
		"id":         "hot_1",
		"platform":   "xiaohongshu",
		"title":      "小红书每日爆文第一名",
		"authorName": "爆款作者",
		"sourceUrl":  "https://www.xiaohongshu.com/explore/abcdef1234567890abcdef12",
		"metrics":    map[string]any{"likes": 32000, "collects": 12000},
	})
	if saveRR.Code != 200 || !strings.Contains(saveRR.Body.String(), `"ok":true`) {
		t.Fatalf("cloud save-item failed: %d %s", saveRR.Code, saveRR.Body.String())
	}
}

func TestViralCloudPassProxyAndMultiPlatformLibraryRouting(t *testing.T) {
	boundSlots := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/v1/viral-data/pass":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":            true,
				"hasActivePass": true,
				"active": map[string]any{
					"id":       "vp_test_1",
					"tier":     "pro",
					"planName": "专业雷达包",
					"maxSlots": 30,
					"daysLeft": 30,
				},
				"slots": []any{},
			})
		case r.Method == "POST" && r.URL.Path == "/api/v1/viral-data/pass/slots":
			boundSlots++
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "slotId": "vps_test_1"})
		case r.Method == "DELETE" && strings.HasPrefix(r.URL.Path, "/api/v1/viral-data/pass/slots/"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "removed": "vps_test_1"})
		case r.Method == "POST" && r.URL.Path == "/api/v1/viral-data/rank-preview":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "cached": true, "previewCount": 10, "totalCount": 20, "hasMore": true, "items": []any{}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()

	s, cancel := setupTestServer(t, upstream.URL)
	defer cancel()
	h := s.Handler()

	origToken, origErr := secrets.Get(secrets.SiteToken)
	_ = secrets.Set(secrets.SiteToken, "hwt_test_token_546")
	t.Cleanup(func() {
		if origErr == nil && origToken != "" {
			_ = secrets.Set(secrets.SiteToken, origToken)
		} else {
			_ = secrets.Delete(secrets.SiteToken)
		}
	})

	// 1. Pass status proxy works
	passRR := doReq(t, h, s.Token, "GET", "/api/viral/cloud/pass", nil)
	if passRR.Code != 200 || !strings.Contains(passRR.Body.String(), "专业雷达包") {
		t.Fatalf("pass proxy failed: %d %s", passRR.Code, passRR.Body.String())
	}

	// 2. Add Xiaohongshu Premium cloud account -> binds pass slot & routes to xhs.user_works
	xhsRR := doReq(t, h, s.Token, "POST", "/api/viral/cloud/accounts", map[string]any{
		"platform":    "xiaohongshu",
		"libraryTier": "premium",
		"name":        "手绘小红书达人",
		"userId":      "xhs_uid_999",
	})
	if xhsRR.Code != 200 || !strings.Contains(xhsRR.Body.String(), `"passSlotBound":true`) {
		t.Fatalf("xhs add failed: %d %s", xhsRR.Code, xhsRR.Body.String())
	}
	var xhsResp struct {
		Account viral.RadarAccount `json:"account"`
	}
	_ = json.Unmarshal(xhsRR.Body.Bytes(), &xhsResp)
	act, params, ok := viral.CloudQueryParamsForAccount(xhsResp.Account)
	if !ok || act != "xhs.user_works" || params["userId"] != "xhs_uid_999" {
		t.Fatalf("unexpected xhs query routing: ok=%v act=%s params=%v", ok, act, params)
	}

	// 3. Add Douyin Broad cloud account -> routes to douyin.user_works_broad
	dyRR := doReq(t, h, s.Token, "POST", "/api/viral/cloud/accounts", map[string]any{
		"platform":    "douyin",
		"libraryTier": "broad",
		"name":        "手绘抖音长尾号",
		"userId":      "dy_uid_777",
	})
	if dyRR.Code != 200 {
		t.Fatalf("douyin add failed: %d %s", dyRR.Code, dyRR.Body.String())
	}
	var dyResp struct {
		Account viral.RadarAccount `json:"account"`
	}
	_ = json.Unmarshal(dyRR.Body.Bytes(), &dyResp)
	act2, _, ok2 := viral.CloudQueryParamsForAccount(dyResp.Account)
	if !ok2 || act2 != "douyin.user_works_broad" || viral.CloudAccountLibraryTier(dyResp.Account) != "broad" {
		t.Fatalf("unexpected douyin broad routing: ok=%v act=%s tier=%s", ok2, act2, viral.CloudAccountLibraryTier(dyResp.Account))
	}

	if boundSlots != 2 {
		t.Fatalf("expected 2 pass slot binds, got %d", boundSlots)
	}

	// 4. Unbind slot & rank-preview proxy work
	delRR := doReq(t, h, s.Token, "DELETE", "/api/viral/cloud/pass/slots/vps_test_1", nil)
	if delRR.Code != 200 {
		t.Fatalf("unbind slot failed: %d %s", delRR.Code, delRR.Body.String())
	}
	prevRR := doReq(t, h, s.Token, "POST", "/api/viral/cloud/rank-preview", map[string]any{"action": "rank.wechat_10w"})
	if prevRR.Code != 200 || !strings.Contains(prevRR.Body.String(), `"previewCount":10`) {
		t.Fatalf("rank preview proxy failed: %d %s", prevRR.Code, prevRR.Body.String())
	}
}

func TestViralCloudQueryRetriesTransientCloudflare502WithSameIdempotencyKey(t *testing.T) {
	attempts := 0
	var seenKeys []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/v1/viral-data/query" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		attempts++
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if k, ok := body["idempotencyKey"].(string); ok {
			seenKeys = append(seenKeys, k)
		}
		if attempts <= 2 {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"error":"The origin web server returned an invalid or incomplete response to Cloudflare. This typically indicates the origin is overloaded or misconfigured."}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":    true,
			"items": []map[string]any{{"name": "示例视频号", "account": "sph_demo"}},
		})
	}))
	defer upstream.Close()

	s, cancel := setupTestServer(t, upstream.URL)
	defer cancel()
	h := s.Handler()

	origToken, origErr := secrets.Get(secrets.SiteToken)
	_ = secrets.Set(secrets.SiteToken, "hwt_test_retry_547")
	t.Cleanup(func() {
		if origErr == nil && origToken != "" {
			_ = secrets.Set(secrets.SiteToken, origToken)
		} else {
			_ = secrets.Delete(secrets.SiteToken)
		}
	})

	rr := doReq(t, h, s.Token, "POST", "/api/viral/cloud/query", map[string]any{
		"action":         "channels.search_users",
		"params":         map[string]any{"keyword": "示例", "page": 1},
		"idempotencyKey": "search-fixed-key-1",
	})
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), "示例视频号") {
		t.Fatalf("expected retry recovery to 200, got %d %s", rr.Code, rr.Body.String())
	}
	if attempts != 3 {
		t.Fatalf("expected 3 attempts (2 transient 502 + 1 success), got %d", attempts)
	}
	for i, k := range seenKeys {
		if k != "search-fixed-key-1" {
			t.Fatalf("attempt %d changed idempotencyKey: got %q", i+1, k)
		}
	}
}

func TestViralCloudRankLocalCacheAutoSaveAndLookup(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/viral-data/query" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":    true,
				"items": []map[string]any{{"rank": 1, "title": "缓存测试爆款", "platform": "wechat_article"}},
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer upstream.Close()

	s, cancel := setupTestServer(t, upstream.URL)
	defer cancel()
	h := s.Handler()

	origToken, origErr := secrets.Get(secrets.SiteToken)
	_ = secrets.Set(secrets.SiteToken, "hwt_test_rank_cache_555")
	t.Cleanup(func() {
		if origErr == nil && origToken != "" {
			_ = secrets.Set(secrets.SiteToken, origToken)
		} else {
			_ = secrets.Delete(secrets.SiteToken)
		}
	})

	// 1. Before query -> cache miss
	missRR := doReq(t, h, s.Token, "GET", "/api/viral/cloud/rank-cache?action=rank.wechat_10w&scope=%E6%80%BB%E6%8E%92%E5%90%8D&date=2026-12-10", nil)
	if missRR.Code != 200 || !strings.Contains(missRR.Body.String(), `"hit":false`) {
		t.Fatalf("expected cache miss, got %d %s", missRR.Code, missRR.Body.String())
	}

	// 2. Query rank.wechat_10w -> automatically persists into local SQLite cache
	qRR := doReq(t, h, s.Token, "POST", "/api/viral/cloud/query", map[string]any{
		"action": "rank.wechat_10w",
		"params": map[string]any{"category": "总排名", "date": "2026-12-10"},
	})
	if qRR.Code != 200 {
		t.Fatalf("rank query failed: %d %s", qRR.Code, qRR.Body.String())
	}

	// 3. Subsequent local cache lookup hits and is fresh
	hitRR := doReq(t, h, s.Token, "GET", "/api/viral/cloud/rank-cache?action=rank.wechat_10w&scope=%E6%80%BB%E6%8E%92%E5%90%8D&date=2026-12-10", nil)
	if hitRR.Code != 200 || !strings.Contains(hitRR.Body.String(), `"hit":true`) || !strings.Contains(hitRR.Body.String(), `"fresh":true`) || !strings.Contains(hitRR.Body.String(), "缓存测试爆款") {
		t.Fatalf("expected fresh local cache hit, got %d %s", hitRR.Code, hitRR.Body.String())
	}

	// 4. List metadata index includes the cached key
	listRR := doReq(t, h, s.Token, "GET", "/api/viral/cloud/rank-cache?list=1", nil)
	if listRR.Code != 200 || !strings.Contains(listRR.Body.String(), "rank.wechat_10w|总排名|2026-12-10") {
		t.Fatalf("expected cache key in list, got %d %s", listRR.Code, listRR.Body.String())
	}

	// 5. Clear removes it
	delRR := doReq(t, h, s.Token, "DELETE", "/api/viral/cloud/rank-cache?action=rank.wechat_10w", nil)
	if delRR.Code != 200 || !strings.Contains(delRR.Body.String(), `"deleted":1`) {
		t.Fatalf("clear rank cache failed: %d %s", delRR.Code, delRR.Body.String())
	}
}

func TestViralCloudVaultItemSphVideoDownload(t *testing.T) {
	var seenAction string
	var seenURL string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/viral-data/query" {
			var body struct {
				Action string         `json:"action"`
				Params map[string]any `json:"params"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			seenAction = body.Action
			seenURL, _ = body.Params["url"].(string)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":         true,
				"snapshotId": "snap_sph_1",
				"items": []map[string]any{{
					"id":       "sph_demo_1",
					"title":    "实测视频号分享链",
					"summary":  "完整视频号文案",
					"coverUrl": "https://mmbiz.qpic.cn/demo_cover.jpg",
					"videoUrl": "https://finder.video.qq.com/251/demo_mp4_url.mp4",
					"metrics":  map[string]any{"likes": 88, "durationSec": 36},
				}},
				"billing": map[string]any{"status": "billed", "chargedCents": 6, "balanceCents": 100},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer upstream.Close()

	s, cancel := setupTestServer(t, upstream.URL)
	defer cancel()
	h := s.Handler()

	origToken, origErr := secrets.Get(secrets.SiteToken)
	_ = secrets.Set(secrets.SiteToken, "hwt_test_token_vault_sph")
	t.Cleanup(func() {
		if origErr == nil && origToken != "" {
			_ = secrets.Set(secrets.SiteToken, origToken)
		} else {
			_ = secrets.Delete(secrets.SiteToken)
		}
	})

	saved, err := s.saveViralItem(viral.Item{
		ID:        "v_sph_test_1",
		Platform:  viral.PlatformWechatChannels,
		Title:     "实测视频号分享链",
		SourceURL: "https://weixin.qq.com/sph/AxieVeRf5Q",
	})
	if err != nil {
		t.Fatalf("saveViralItem: %v", err)
	}

	rr := doReq(t, h, s.Token, "POST", "/api/viral/cloud/post-detail", map[string]any{
		"itemId": saved.ID,
	})
	if rr.Code != 200 {
		t.Fatalf("post-detail for vault item failed: %d %s", rr.Code, rr.Body.String())
	}
	if seenAction != "channels.video_download" || seenURL != "https://weixin.qq.com/sph/AxieVeRf5Q" {
		t.Fatalf("expected channels.video_download for sph URL, got action=%q url=%q", seenAction, seenURL)
	}
	var resp struct {
		OK   bool       `json:"ok"`
		Item viral.Item `json:"item"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil || !resp.OK {
		t.Fatalf("unexpected resp: %s", rr.Body.String())
	}
	if resp.Item.VideoURL != "https://finder.video.qq.com/251/demo_mp4_url.mp4" || resp.Item.Metrics.DurationSec != 36 {
		t.Fatalf("expected videoUrl & durationSec persisted, got %+v", resp.Item)
	}
}

func TestLocalTopicSearchCacheAllowlistLifecycle(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/viral-data/query" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":         true,
				"action":     "xhs.viral_insight",
				"snapshotId": "snap_topic_1",
				"fetchedAt":  time.Now().UTC().Format(time.RFC3339),
				"items": []map[string]any{{
					"id":          "xhs_note_lowfan_1",
					"title":       "亚马逊广告低成本投流笔记",
					"authorName":  "跨境小黑马",
					"sourceUrl":   "https://www.xiaohongshu.com/explore/xhs_note_lowfan_1",
					"contentType": "note",
					"metrics":     map[string]any{"likes": 860, "collects": 540, "followers": 1950},
				}},
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer upstream.Close()

	s, cancel := setupTestServer(t, upstream.URL)
	defer cancel()
	h := s.Handler()

	origToken, origErr := secrets.Get(secrets.SiteToken)
	_ = secrets.Set(secrets.SiteToken, "hwt_test_topic_cache_594")
	t.Cleanup(func() {
		if origErr == nil && origToken != "" {
			_ = secrets.Set(secrets.SiteToken, origToken)
		} else {
			_ = secrets.Delete(secrets.SiteToken)
		}
	})

	// 1. Disallowed action is rejected with HTTP 400 (security allowlist).
	badRR := doReq(t, h, s.Token, "GET", "/api/viral/cloud/topic-cache?action=tools.sensitive_words&keyword=test", nil)
	if badRR.Code != 400 {
		t.Fatalf("expected 400 for non-topic action, got %d %s", badRR.Code, badRR.Body.String())
	}

	// 2. Before query -> cache miss.
	missRR := doReq(t, h, s.Token, "GET", "/api/viral/cloud/topic-cache?action=xhs.viral_insight&keyword=%E4%BA%9A%E9%A9%AC%E9%80%8A%E5%B9%BF%E5%91%8A&page=1", nil)
	if missRR.Code != 200 || !strings.Contains(missRR.Body.String(), `"hit":false`) {
		t.Fatalf("expected topic cache miss, got %d %s", missRR.Code, missRR.Body.String())
	}

	// 3. Query xhs.viral_insight -> persists locally in SQLite cache.
	qRR := doReq(t, h, s.Token, "POST", "/api/viral/cloud/query", map[string]any{
		"action": "xhs.viral_insight",
		"params": map[string]any{"keyword": "  亚马逊广告 ", "page": 1},
	})
	if qRR.Code != 200 {
		t.Fatalf("topic query failed: %d %s", qRR.Code, qRR.Body.String())
	}

	// 4. Lookup hits and is fresh even with extra whitespace normalization; preserves followers metric.
	hitRR := doReq(t, h, s.Token, "GET", "/api/viral/cloud/topic-cache?action=xhs.viral_insight&keyword=%E4%BA%9A%E9%A9%AC%E9%80%8A%E5%B9%BF%E5%91%8A&page=1", nil)
	if hitRR.Code != 200 || !strings.Contains(hitRR.Body.String(), `"hit":true`) || !strings.Contains(hitRR.Body.String(), `"followers":1950`) {
		t.Fatalf("expected fresh topic cache hit with followers, got %d %s", hitRR.Code, hitRR.Body.String())
	}

	// 5. Topic list contains the cached search, while rank-cache?list=1 stays cleanly isolated!
	tListRR := doReq(t, h, s.Token, "GET", "/api/viral/cloud/topic-cache?list=1", nil)
	if tListRR.Code != 200 || !strings.Contains(tListRR.Body.String(), `"scope":"亚马逊广告"`) {
		t.Fatalf("expected topic entry in topic-cache list, got %d %s", tListRR.Code, tListRR.Body.String())
	}
	rListRR := doReq(t, h, s.Token, "GET", "/api/viral/cloud/rank-cache?list=1", nil)
	if rListRR.Code != 200 || strings.Contains(rListRR.Body.String(), "xhs.viral_insight") {
		t.Fatalf("rank-cache list should isolate topic cache rows, got %d %s", rListRR.Code, rListRR.Body.String())
	}

	// 6. Clear removes it cleanly.
	delRR := doReq(t, h, s.Token, "DELETE", "/api/viral/cloud/topic-cache?action=xhs.viral_insight", nil)
	if delRR.Code != 200 || !strings.Contains(delRR.Body.String(), `"deleted":1`) {
		t.Fatalf("clear topic cache failed: %d %s", delRR.Code, delRR.Body.String())
	}
}
