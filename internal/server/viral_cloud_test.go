package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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

	// Simulate logged-in site token (cleaned up on test exit).
	_ = secrets.Set(secrets.SiteToken, "hwt_test_token_123")
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })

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
