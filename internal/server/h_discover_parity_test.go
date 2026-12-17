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
