package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestSiteWindvaneFetchesEightCardsCachesAndFallbacksOffline(t *testing.T) {
	var hits atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/forum/topics" {
			http.NotFound(w, r)
			return
		}
		hits.Add(1)
		if r.URL.Query().Get("category") != "windvane" {
			t.Errorf("expected category=windvane, got %q", r.URL.Query().Get("category"))
		}
		items := make([]map[string]any, 0, 10)
		for i := range 10 {
			imgs := []string{}
			if i >= 2 {
				imgs = []string{fmt.Sprintf("/uploads/wv_%d_a.jpg", i), fmt.Sprintf("/uploads/wv_%d_b.jpg", i)}
			}
			items = append(items, map[string]any{
				"id":            fmt.Sprintf("topic_wv_%d", i),
				"category":      "windvane",
				"categoryLabel": "风向标",
				"pinned":        i == 0,
				"featured":      i == 0,
				"title":         fmt.Sprintf("今日风向标帖子 %d", i+1),
				"authorName":    "旺德福",
				"createdAt":     "2 小时前",
				"publishedAtMs": 1796857160000 - int64(i)*1000,
				"images":        imgs,
				"summary":       fmt.Sprintf("摘要内容 %d", i+1),
			})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "items": items})
	}))
	defer mock.Close()

	srv, _ := setupTestServer(t, mock.URL)
	h := srv.Handler()

	rr := doReq(t, h, srv.Token, http.MethodGet, "/api/site/windvane", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("windvane failed: %d %s", rr.Code, rr.Body.String())
	}
	var feed windvaneFeed
	if err := json.Unmarshal(rr.Body.Bytes(), &feed); err != nil {
		t.Fatal(err)
	}
	if len(feed.Items) != 8 {
		t.Fatalf("expected strictly 8 windvane cards, got %d", len(feed.Items))
	}
	if feed.Items[0].ID != "topic_wv_0" || !feed.Items[0].Pinned || feed.Items[0].Image != "" {
		t.Fatalf("unexpected first item: %+v", feed.Items[0])
	}
	if feed.Items[2].Image != "/uploads/wv_2_a.jpg" || feed.Items[2].ImageCount != 2 {
		t.Fatalf("unexpected image metadata on card 3: %+v", feed.Items[2])
	}
	if feed.Items[0].Href != mock.URL+"/forum/?id=topic_wv_0&view=topic" {
		t.Fatalf("unexpected topic href: %q", feed.Items[0].Href)
	}
	if got := discoveryForumBoardLink("https://handraw-style.com", "windvane"); got != "https://forum.handraw-style.com/?category=windvane" {
		t.Fatalf("unexpected production board href: %q", got)
	}

	// Second request hits cache.
	rr2 := doReq(t, h, srv.Token, http.MethodGet, "/api/site/windvane", nil)
	if rr2.Code != http.StatusOK || hits.Load() != 1 {
		t.Fatalf("expected cached response (hits=%d), code=%d", hits.Load(), rr2.Code)
	}

	// Force offline with expired cache -> returns offline cached 8 cards cleanly.
	mock.Close()
	feed.CachedAt = time.Now().Add(-2 * windvaneCacheTTL)
	if err := srv.DB.SetKV(windvaneCacheKey, feed); err != nil {
		t.Fatal(err)
	}
	rrOff := doReq(t, h, srv.Token, http.MethodGet, "/api/site/windvane", nil)
	var offFeed windvaneFeed
	_ = json.Unmarshal(rrOff.Body.Bytes(), &offFeed)
	if !offFeed.Offline || len(offFeed.Items) != 8 {
		t.Fatalf("expected offline fallback with 8 cached items, got %+v", offFeed)
	}
}
