package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
)

func TestSiteDiscoverUsesServerFeedSnapshotFirst(t *testing.T) {
	var feedHits, legacyHits atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/discover/feed":
			feedHits.Add(1)
			if r.URL.Query().Get("tab") != "recommended" || r.URL.Query().Get("page") != "1" {
				t.Errorf("unexpected feed query: %s", r.URL.RawQuery)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":  true,
				"rev": "abc123",
				"items": []map[string]any{
					{
						"id":             "w_top",
						"kind":           "work",
						"title":          "Top Work",
						"href":           "/?view=work&id=w_top",
						"image":          "/generated/top.png",
						"extraWorkCount": 3,
						"moreHref":       "/?view=works&author=bob",
					},
					{
						"id":    "FB-008",
						"kind":  "style",
						"title": "Storybook",
						"href":  "https://forum.handraw-style.com/t/FB-008",
						"image": "/images/individual/FB/FB-008.webp?v=6942a8e1-16480",
					},
				},
			})
		case "/api/works/feed", "/api/boot", "/data/catalog.json":
			legacyHits.Add(1)
			http.Error(w, "should not be called when /api/discover/feed succeeds", http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()

	srv, _ := setupTestServer(t, mock.URL)
	resp := doReq(t, srv.Handler(), srv.Token, http.MethodGet, "/api/site/discover", nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", resp.Code, resp.Body.String())
	}
	var feed discoveryFeed
	if err := json.Unmarshal(resp.Body.Bytes(), &feed); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if feedHits.Load() != 1 || legacyHits.Load() != 0 {
		t.Fatalf("feedHits=%d legacyHits=%d, want 1/0", feedHits.Load(), legacyHits.Load())
	}
	if len(feed.Items) != 2 || feed.Items[0].ID != "w_top" || feed.Items[1].ID != "FB-008" {
		t.Fatalf("unexpected items: %+v", feed.Items)
	}
	if feed.Items[0].Href != mock.URL+"/?view=work&id=w_top" {
		t.Fatalf("href not normalized: %q", feed.Items[0].Href)
	}
	if feed.Items[0].MoreHref != mock.URL+"/?view=works&author=bob" {
		t.Fatalf("moreHref not normalized: %q", feed.Items[0].MoreHref)
	}
	if feed.Items[1].Image != "/images/individual/FB/FB-008.webp?v=6942a8e1-16480" {
		t.Fatalf("versioned image lost: %q", feed.Items[1].Image)
	}
}

func TestSiteDiscoverFallbackMergesCatalogOverlayAndFiltersHidden(t *testing.T) {
	var overlayHits atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/discover/feed":
			http.NotFound(w, r)
		case "/api/works/feed":
			fmt.Fprint(w, `{"items":[{"id":"w1","images":["/generated/a.png"],"publishedAtMs":10}]}`)
		case "/api/boot":
			fmt.Fprint(w, `{"catalogOverlaySplit":true,"topics":[]}`)
		case "/api/catalog/overlay":
			overlayHits.Add(1)
			fmt.Fprint(w, `{"resourceRanking":{"style":["FI-021","FA-002"]},"hiddenCatalogIds":["FA-001"],"officialOverrides":[{"id":"FI-021","name":"Ranked First"}]}`)
		case "/data/catalog.json":
			fmt.Fprint(w, `{"resources":[{"id":"FA-001","kind":"style","image":"/images/fa1.webp"},{"id":"FA-002","kind":"style","image":"/images/fa2.webp"},{"id":"FI-021","kind":"style","image":"/images/fi21.webp"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()

	srv, _ := setupTestServer(t, mock.URL)
	resp := doReq(t, srv.Handler(), srv.Token, http.MethodGet, "/api/site/discover", nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", resp.Code, resp.Body.String())
	}
	var feed discoveryFeed
	if err := json.Unmarshal(resp.Body.Bytes(), &feed); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if overlayHits.Load() != 1 {
		t.Fatalf("expected 1 overlay hit, got %d", overlayHits.Load())
	}
	var styleIDs []string
	var firstStyleTitle string
	for _, it := range feed.Items {
		if it.Kind == "style" {
			styleIDs = append(styleIDs, it.ID)
			if firstStyleTitle == "" {
				firstStyleTitle = it.Title
			}
		}
	}
	if want := []string{"FI-021", "FA-002"}; !reflect.DeepEqual(styleIDs, want) {
		t.Fatalf("styleIDs = %v, want %v", styleIDs, want)
	}
	if firstStyleTitle != "Ranked First" {
		t.Fatalf("override not applied: got %q", firstStyleTitle)
	}
}

func TestSiteDiscoverFetchesMultipleStaticPagesAndDedupes(t *testing.T) {
	var p1Hits, p2Hits, p3Hits atomic.Int32
	makeCards := func(prefix string, n int) []map[string]any {
		out := make([]map[string]any, 0, n)
		for i := range n {
			out = append(out, map[string]any{
				"id":    fmt.Sprintf("%s_%d", prefix, i),
				"kind":  "work",
				"title": fmt.Sprintf("%s %d", prefix, i),
				"href":  fmt.Sprintf("/?view=work&id=%s_%d", prefix, i),
				"image": "/generated/p.png",
			})
		}
		return out
	}
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/discover/feed" {
			http.NotFound(w, r)
			return
		}
		page := r.URL.Query().Get("page")
		switch page {
		case "1":
			p1Hits.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":         true,
				"rev":        "snap948",
				"page":       1,
				"totalPages": 5,
				"totalItems": 240,
				"hasMore":    true,
				"items":      makeCards("p1", 48),
			})
		case "2":
			p2Hits.Add(1)
			if r.URL.Query().Get("rev") != "snap948" {
				t.Errorf("page 2 missing rev pinning: %s", r.URL.RawQuery)
			}
			items := makeCards("p2", 47)
			// Duplicate one item from page 1 to verify kind:id dedup.
			items = append(items, map[string]any{"id": "p1_0", "kind": "work", "title": "dup"})
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":         true,
				"rev":        "snap948",
				"page":       2,
				"totalPages": 5,
				"totalItems": 240,
				"hasMore":    true,
				"items":      items,
			})
		case "3":
			p3Hits.Add(1)
			if r.URL.Query().Get("rev") != "snap948" {
				t.Errorf("page 3 missing rev pinning: %s", r.URL.RawQuery)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":         true,
				"rev":        "snap948",
				"page":       3,
				"totalPages": 5,
				"totalItems": 240,
				"hasMore":    true,
				"items":      makeCards("p3", 48),
			})
		default:
			t.Errorf("unexpected extra page fetch: %s", page)
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()

	srv, _ := setupTestServer(t, mock.URL)
	resp := doReq(t, srv.Handler(), srv.Token, http.MethodGet, "/api/site/discover", nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", resp.Code, resp.Body.String())
	}
	var feed discoveryFeed
	if err := json.Unmarshal(resp.Body.Bytes(), &feed); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if p1Hits.Load() != 1 || p2Hits.Load() != 1 || p3Hits.Load() != 1 {
		t.Fatalf("hits p1=%d p2=%d p3=%d, want 1/1/1", p1Hits.Load(), p2Hits.Load(), p3Hits.Load())
	}
	if len(feed.Items) != 143 {
		t.Fatalf("expected 143 unique cards (48+47+48), got %d", len(feed.Items))
	}
	if feed.Items[0].ID != "p1_0" || feed.Items[48].ID != "p2_0" || feed.Items[95].ID != "p3_0" {
		t.Fatalf("expected page order preserved: [0]=%s [48]=%s [95]=%s", feed.Items[0].ID, feed.Items[48].ID, feed.Items[95].ID)
	}
	if feed.TotalItems != 240 || !feed.HasMore {
		t.Fatalf("expected totalItems=240 hasMore=true, got %d / %v", feed.TotalItems, feed.HasMore)
	}
	if feed.Rev != "snap948" || feed.Page != 3 || feed.NextPage != 4 || feed.TotalPages != 5 {
		t.Fatalf("expected rev=snap948 page=3 nextPage=4 totalPages=5, got rev=%q page=%d nextPage=%d totalPages=%d",
			feed.Rev, feed.Page, feed.NextPage, feed.TotalPages)
	}
}

func TestSiteDiscoverPaginatedModeBFetchesSinglePageAndCaches(t *testing.T) {
	var p4Hits atomic.Int32
	var unexpectedHits atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/discover/feed" {
			unexpectedHits.Add(1)
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("tab") != "recommended" {
			t.Errorf("expected tab=recommended, got %q", r.URL.RawQuery)
		}
		if r.URL.Query().Get("page") == "4" {
			p4Hits.Add(1)
			if r.URL.Query().Get("rev") != "r1" {
				t.Errorf("expected rev=r1, got %q", r.URL.RawQuery)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":         true,
				"rev":        "r1",
				"page":       4,
				"totalPages": 6,
				"totalItems": 288,
				"hasMore":    true,
				"items": []map[string]any{
					{
						"id":       "p4_0",
						"kind":     "work",
						"title":    "Page 4 Work",
						"href":     "/?view=work&id=p4_0",
						"moreHref": "/?view=works&author=alice",
						"image":    "/generated/p4_0.png",
					},
					{
						"id":    "p4_0",
						"kind":  "work",
						"title": "Duplicate on Page 4",
					},
					{
						"id":    "FA-010",
						"kind":  "style",
						"title": "Style 10",
						"image": "/images/individual/FA/FA-010.webp",
					},
				},
			})
			return
		}
		unexpectedHits.Add(1)
		http.NotFound(w, r)
	}))
	defer mock.Close()

	srv, _ := setupTestServer(t, mock.URL)
	h := srv.Handler()

	// Mode B ignores swr=1, fetches single upstream page 4 with rev=r1, normalizes links, dedupes.
	rr1 := doReq(t, h, srv.Token, http.MethodGet, "/api/site/discover?page=4&rev=r1&swr=1", nil)
	if rr1.Code != http.StatusOK {
		t.Fatalf("page=4 status = %d, body = %s", rr1.Code, rr1.Body.String())
	}
	var feed1 discoveryFeed
	if err := json.Unmarshal(rr1.Body.Bytes(), &feed1); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if p4Hits.Load() != 1 || unexpectedHits.Load() != 0 {
		t.Fatalf("hits p4=%d unexpected=%d, want 1/0", p4Hits.Load(), unexpectedHits.Load())
	}
	if feed1.Rev != "r1" || feed1.Page != 4 || feed1.NextPage != 5 || feed1.TotalPages != 6 || feed1.TotalItems != 288 || !feed1.HasMore {
		t.Fatalf("unexpected page 4 metadata: %+v", feed1)
	}
	if len(feed1.Items) != 2 {
		t.Fatalf("expected 2 deduped items, got %d: %+v", len(feed1.Items), feed1.Items)
	}
	if feed1.Items[0].Href != mock.URL+"/?view=work&id=p4_0" || feed1.Items[0].MoreHref != mock.URL+"/?view=works&author=alice" {
		t.Fatalf("links not normalized: %+v", feed1.Items[0])
	}
	if feed1.Items[1].Href == "" {
		t.Fatalf("expected fallback discoveryLink for style card without href: %+v", feed1.Items[1])
	}

	// Repeat call hits in-memory page cache without hitting upstream again.
	rr2 := doReq(t, h, srv.Token, http.MethodGet, "/api/site/discover?page=4&rev=r1", nil)
	if rr2.Code != http.StatusOK {
		t.Fatalf("cached page=4 status = %d, body = %s", rr2.Code, rr2.Body.String())
	}
	var feed2 discoveryFeed
	if err := json.Unmarshal(rr2.Body.Bytes(), &feed2); err != nil {
		t.Fatalf("unmarshal cached: %v", err)
	}
	if p4Hits.Load() != 1 {
		t.Fatalf("expected repeat page=4 call to hit in-memory cache (hits=1), got %d", p4Hits.Load())
	}
	if !reflect.DeepEqual(feed1.Items, feed2.Items) || feed2.NextPage != 5 || feed2.Rev != "r1" {
		t.Fatalf("cached page=4 mismatch: %+v", feed2)
	}

	// Out-of-range page > 100 returns HTTP 200 empty feed without hitting upstream.
	rrOver := doReq(t, h, srv.Token, http.MethodGet, "/api/site/discover?page=101&rev=r1", nil)
	if rrOver.Code != http.StatusOK {
		t.Fatalf("page=101 status = %d, body = %s", rrOver.Code, rrOver.Body.String())
	}
	var feedOver discoveryFeed
	if err := json.Unmarshal(rrOver.Body.Bytes(), &feedOver); err != nil {
		t.Fatalf("unmarshal page=101: %v", err)
	}
	if len(feedOver.Items) != 0 || feedOver.HasMore || feedOver.NextPage != 0 || unexpectedHits.Load() != 0 {
		t.Fatalf("expected empty non-more page=101 without upstream call, got %+v unexpected=%d", feedOver, unexpectedHits.Load())
	}
}

func TestSiteDiscoverPaginatedRevRolloverAndLastPage(t *testing.T) {
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/discover/feed" {
			http.NotFound(w, r)
			return
		}
		switch r.URL.Query().Get("page") {
		case "4":
			// Upstream rolled over from requested rev=r1 to active rev=r2.
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":         true,
				"rev":        "r2",
				"page":       4,
				"totalPages": 5,
				"totalItems": 220,
				"hasMore":    true,
				"items": []map[string]any{
					{"id": "roll_1", "kind": "work", "title": "Rolled Over", "href": "/?view=work&id=roll_1"},
				},
			})
		case "5":
			if r.URL.Query().Get("rev") != "r2" {
				t.Errorf("expected client to pass rolled rev=r2, got %q", r.URL.RawQuery)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":         true,
				"rev":        "r2",
				"page":       5,
				"totalPages": 5,
				"totalItems": 220,
				"hasMore":    false,
				"items": []map[string]any{
					{"id": "last_1", "kind": "work", "title": "Final Item", "href": "/?view=work&id=last_1"},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()

	srv, _ := setupTestServer(t, mock.URL)
	h := srv.Handler()

	rr4 := doReq(t, h, srv.Token, http.MethodGet, "/api/site/discover?page=4&rev=r1", nil)
	if rr4.Code != http.StatusOK {
		t.Fatalf("page=4 status = %d, body = %s", rr4.Code, rr4.Body.String())
	}
	var f4 discoveryFeed
	if err := json.Unmarshal(rr4.Body.Bytes(), &f4); err != nil {
		t.Fatalf("unmarshal f4: %v", err)
	}
	if f4.Rev != "r2" || f4.Page != 4 || f4.NextPage != 5 || !f4.HasMore {
		t.Fatalf("expected rev rollover to r2 with nextPage=5, got %+v", f4)
	}

	rr5 := doReq(t, h, srv.Token, http.MethodGet, "/api/site/discover?page=5&rev=r2", nil)
	if rr5.Code != http.StatusOK {
		t.Fatalf("page=5 status = %d, body = %s", rr5.Code, rr5.Body.String())
	}
	var f5 discoveryFeed
	if err := json.Unmarshal(rr5.Body.Bytes(), &f5); err != nil {
		t.Fatalf("unmarshal f5: %v", err)
	}
	if f5.Rev != "r2" || f5.Page != 5 || f5.NextPage != 0 || f5.HasMore || f5.TotalPages != 5 {
		t.Fatalf("expected last page hasMore=false nextPage=0, got %+v", f5)
	}
}

func TestSiteDiscoverPaginatedErrorReturns502WithoutPollutingModeACache(t *testing.T) {
	var p1Hits atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/discover/feed" {
			http.NotFound(w, r)
			return
		}
		switch r.URL.Query().Get("page") {
		case "1":
			p1Hits.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":         true,
				"rev":        "r1",
				"page":       1,
				"totalPages": 5,
				"totalItems": 240,
				"hasMore":    true,
				"items": []map[string]any{
					{"id": "p1_0", "kind": "work", "title": "P1", "href": "/?view=work&id=p1_0"},
				},
			})
		case "2", "3":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":         true,
				"rev":        "r1",
				"page":       2,
				"totalPages": 5,
				"totalItems": 240,
				"hasMore":    true,
				"items": []map[string]any{
					{"id": "p" + r.URL.Query().Get("page") + "_0", "kind": "work", "title": "PX", "href": "/?view=work&id=px"},
				},
			})
		case "4":
			http.Error(w, "upstream failure", http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()

	srv, _ := setupTestServer(t, mock.URL)
	h := srv.Handler()

	// Seed Mode A KV cache.
	rrInit := doReq(t, h, srv.Token, http.MethodGet, "/api/site/discover", nil)
	if rrInit.Code != http.StatusOK {
		t.Fatalf("init status = %d, body = %s", rrInit.Code, rrInit.Body.String())
	}
	var initFeed discoveryFeed
	if err := json.Unmarshal(rrInit.Body.Bytes(), &initFeed); err != nil {
		t.Fatalf("unmarshal init: %v", err)
	}
	if len(initFeed.Items) != 3 || initFeed.Rev != "r1" || initFeed.NextPage != 4 {
		t.Fatalf("unexpected Mode A init feed: %+v", initFeed)
	}

	// Upstream 500 on page 4 -> HTTP 502.
	rrErr500 := doReq(t, h, srv.Token, http.MethodGet, "/api/site/discover?page=4&rev=r1", nil)
	if rrErr500.Code != http.StatusBadGateway {
		t.Fatalf("expected HTTP 502 on upstream 500, got %d %s", rrErr500.Code, rrErr500.Body.String())
	}

	// Close server to simulate network error on page 5 -> HTTP 502.
	mock.Close()
	rrErrNet := doReq(t, h, srv.Token, http.MethodGet, "/api/site/discover?page=5&rev=r1", nil)
	if rrErrNet.Code != http.StatusBadGateway {
		t.Fatalf("expected HTTP 502 on network error, got %d %s", rrErrNet.Code, rrErrNet.Body.String())
	}

	// Mode A KV cache remains intact and serves cached feed without hitting closed upstream.
	rrAfter := doReq(t, h, srv.Token, http.MethodGet, "/api/site/discover", nil)
	if rrAfter.Code != http.StatusOK {
		t.Fatalf("Mode A after Mode B errors status = %d, body = %s", rrAfter.Code, rrAfter.Body.String())
	}
	var afterFeed discoveryFeed
	if err := json.Unmarshal(rrAfter.Body.Bytes(), &afterFeed); err != nil {
		t.Fatalf("unmarshal after: %v", err)
	}
	if p1Hits.Load() != 1 || !reflect.DeepEqual(initFeed.Items, afterFeed.Items) || afterFeed.Offline {
		t.Fatalf("Mode A KV cache was polluted: p1Hits=%d offline=%v items=%+v", p1Hits.Load(), afterFeed.Offline, afterFeed.Items)
	}
}

func TestSiteDiscoverPageCacheBoundedSize(t *testing.T) {
	srv := New("test")
	for i := 0; i < discoveryPageCacheMax+10; i++ {
		key := discoveryPageCacheKey("https://handraw-style.com", "r1", i+2)
		srv.setDiscoveryPageCache(key, discoveryFeed{Page: i + 2, Rev: "r1", Items: []discoveryCard{}})
	}
	srv.discoverPageCacheMu.Lock()
	count := len(srv.discoverPageCache)
	srv.discoverPageCacheMu.Unlock()
	if count != discoveryPageCacheMax {
		t.Fatalf("expected page cache bounded at %d entries, got %d", discoveryPageCacheMax, count)
	}
}
