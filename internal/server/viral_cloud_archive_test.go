package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/site"
	"github.com/yang0/handraw-client/internal/store"
)

func TestViralCloudArchiveEndpointsAndCloudHydration(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "viral-archive.sqlite"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	// Seed one local 12-day-old rank snapshot
	now := time.Now().UTC()
	twelveDaysAgo := now.Add(-12 * 24 * time.Hour)
	localKey := buildLocalRankCacheKey("rank.wechat_10w", "科技数码", "2026-12-10")
	if err := db.PutViralArchiveVersion(store.ViralArchiveVersion{
		CacheKey:   localKey,
		SnapshotID: "snap-local-1",
		RequestID:  "req-local-1",
		Action:     "rank.wechat_10w",
		Label:      "公众号 10W+ 爆文榜",
		Scope:      "科技数码",
		RankDate:   "2026-12-10",
		Payload:    json.RawMessage(`{"items":[{"id":"p1","title":"本地十万加爆文","authorName":"手绘君"}]}`),
		ItemCount:  1,
		FetchedAt:  twelveDaysAgo.Format(time.RFC3339),
		ExpiresAt:  twelveDaysAgo.Add(12 * time.Hour).Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("seed local: %v", err)
	}

	// Fake cloud server with one matching entry + one cloud-only topic archive
	cloudSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/viral-data/archive":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"summary": map[string]any{
					"savedCents":      18,
					"freeReplayCalls": 4,
				},
				"items": []map[string]any{
					{
						"cacheKey":         "cloud-ck-rank",
						"action":           "rank.wechat_10w",
						"label":            "公众号 10W+ 爆文榜",
						"category":         "rank",
						"canonicalParams":  map[string]any{"category": "科技数码", "date": "2026-12-10"},
						"latestRequestId":  "req-local-1",
						"latestSnapshotId": "snap-local-1",
						"latestFetchedAt":  twelveDaysAgo.Format(time.RFC3339),
						"itemCount":        1,
						"versionCount":     1,
						"versions": []map[string]any{
							{"requestId": "req-local-1", "snapshotId": "snap-local-1", "fetchedAt": twelveDaysAgo.Format(time.RFC3339), "itemCount": 1},
						},
					},
					{
						"cacheKey":         "cloud-ck-topic",
						"action":           "wechat.search_works",
						"label":            "公众号找选题",
						"category":         "topic",
						"canonicalParams":  map[string]any{"keyword": "水彩插画"},
						"latestRequestId":  "req-cloud-only",
						"latestSnapshotId": "snap-cloud-only",
						"latestFetchedAt":  now.Add(-5 * 24 * time.Hour).Format(time.RFC3339),
						"itemCount":        2,
						"versionCount":     1,
						"versions": []map[string]any{
							{"requestId": "req-cloud-only", "snapshotId": "snap-cloud-only", "fetchedAt": now.Add(-5 * 24 * time.Hour).Format(time.RFC3339), "itemCount": 2},
						},
					},
				},
			})
		case "/api/v1/viral-data/history/req-cloud-only/snapshot":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":              true,
				"requestId":       "req-cloud-only",
				"cacheKey":        "cloud-ck-topic",
				"action":          "wechat.search_works",
				"label":           "公众号找选题",
				"canonicalParams": map[string]any{"keyword": "水彩插画"},
				"snapshotId":      "snap-cloud-only",
				"fetchedAt":       now.Add(-5 * 24 * time.Hour).Format(time.RFC3339),
				"itemCount":       2,
				"items": []map[string]any{
					{"id": "c1", "title": "水彩插画变现指南", "authorName": "云端作者"},
					{"id": "c2", "title": "手绘头像接单技巧", "authorName": "云端作者2"},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer cloudSrv.Close()

	origToken, origErr := secrets.Get(secrets.SiteToken)
	_ = secrets.Set(secrets.SiteToken, "hwt_test_archive_834")
	t.Cleanup(func() {
		if origErr == nil && origToken != "" {
			_ = secrets.Set(secrets.SiteToken, origToken)
		} else {
			_ = secrets.Delete(secrets.SiteToken)
		}
	})
	sc := site.NewWithBase(cloudSrv.URL, "0.6.60-test")
	s := &Server{DB: db, Site: sc}

	// 1) Archive list merges local + cloud-only cleanly
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/viral/cloud/archive", nil)
	outAny, err := s.viralCloudArchiveList(rec, req)
	if err != nil {
		t.Fatalf("archive list: %v", err)
	}
	outMap := outAny.(map[string]any)
	if !outMap["cloudSynced"].(bool) {
		t.Fatalf("expected cloudSynced=true")
	}
	items := outMap["items"].([]store.ViralArchiveEntry)
	if len(items) != 2 {
		t.Fatalf("expected 2 merged archive entries, got %d", len(items))
	}

	// 2) Replay cloud-only request hydrates local SQLite
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest("GET", "/api/viral/cloud/archive/replay?requestId=req-cloud-only", nil)
	repAny, err := s.viralCloudArchiveReplay(rec2, req2)
	if err != nil {
		t.Fatalf("archive replay: %v", err)
	}
	repMap := repAny.(map[string]any)
	if !repMap["fromCloudReplay"].(bool) || !repMap["hit"].(bool) {
		t.Fatalf("expected fromCloudReplay=true hit=true, got %+v", repMap)
	}
	if repMap["fresh"].(bool) {
		t.Fatalf("expected 5-day-old cloud snapshot to have fresh=false")
	}

	// 3) Cross-archive search now finds the hydrated cloud post locally!
	rec3 := httptest.NewRecorder()
	req3 := httptest.NewRequest("GET", "/api/viral/cloud/archive/search?q=水彩插画", nil)
	srAny, err := s.viralCloudArchiveSearch(rec3, req3)
	if err != nil {
		t.Fatalf("archive search: %v", err)
	}
	srMap := srAny.(map[string]any)
	if srMap["total"].(int) != 1 {
		t.Fatalf("expected 1 hydrated search hit, got %+v", srMap)
	}

	// 4) Pin + Delete local cache works cleanly
	pinBody, _ := json.Marshal(map[string]any{"cacheKey": localKey, "pinned": true})
	_, err = s.viralCloudArchivePin(httptest.NewRecorder(), httptest.NewRequest("POST", "/api/viral/cloud/archive/pin", bytes.NewReader(pinBody)))
	if err != nil {
		t.Fatalf("pin: %v", err)
	}
	delResAny, err := s.viralCloudArchiveDelete(httptest.NewRecorder(), httptest.NewRequest("DELETE", "/api/viral/cloud/archive/item?cacheKey="+localKey, nil))
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if delResAny.(map[string]any)["deleted"].(int64) != 1 {
		t.Fatalf("expected deleted=1, got %+v", delResAny)
	}
}
