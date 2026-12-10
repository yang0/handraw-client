package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yang0/handraw-client/internal/secrets"
)

func TestSiteCollectionsFeedAndFallback(t *testing.T) {
	var gotPath, gotQuery string
	returnFeed404 := false

	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/collections/feed":
			if returnFeed404 {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"error":"not_found"}`))
				return
			}
			_, _ = w.Write([]byte(`{"ok":true,"bucket":"works","total":2,"hasMore":false,"counts":{"all":5,"works":2,"styles":2,"layouts":0,"inspirations":1,"topics":0},"items":[{"id":"w_1","bucket":"works","bucketLabel":"作品","title":"冬日暖阳","image":"/generated/w_1.webp","authorName":"测试作者","href":"/?view=work&id=w_1"}]}`))
		case "/api/v1/me/collection-items":
			_, _ = w.Write([]byte(`{"ok":true,"items":[{"id":"official:FA-002","ref":"FA-002","name":"暖纸水彩","kind":"style"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockSite.Close()

	srv, _ := setupTestServer(t, mockSite.URL)
	if err := secrets.Set(secrets.SiteToken, "tok_test_collections"); err != nil {
		t.Fatalf("set site token failed: %v", err)
	}
	defer func() { _ = secrets.Delete(secrets.SiteToken) }()

	h := srv.Handler()

	// 1. Primary path calls /api/collections/feed with bucket/limit/offset forwarded.
	rr := doReq(t, h, srv.Token, http.MethodGet, "/api/site/collections?bucket=works&limit=20&offset=10", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/site/collections status=%d body=%s", rr.Code, rr.Body.String())
	}
	if gotPath != "/api/collections/feed" || gotQuery != "bucket=works&limit=20&offset=10" {
		t.Fatalf("unexpected upstream request: path=%q query=%q", gotPath, gotQuery)
	}
	var resp struct {
		SiteBase string `json:"siteBase"`
		Data     struct {
			Total  int            `json:"total"`
			Counts map[string]int `json:"counts"`
			Items  []struct {
				ID     string `json:"id"`
				Bucket string `json:"bucket"`
				Image  string `json:"image"`
				Href   string `json:"href"`
			} `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response failed: %v", err)
	}
	if resp.SiteBase != mockSite.URL || resp.Data.Total != 2 || len(resp.Data.Items) != 1 || resp.Data.Items[0].Image != "/generated/w_1.webp" {
		t.Fatalf("unexpected collections response: %+v", resp)
	}

	// 2. Fallback to /api/v1/me/collection-items when /api/collections/feed returns 404.
	returnFeed404 = true
	rr2 := doReq(t, h, srv.Token, http.MethodGet, "/api/site/collections", nil)
	if rr2.Code != http.StatusOK {
		t.Fatalf("fallback GET /api/site/collections status=%d body=%s", rr2.Code, rr2.Body.String())
	}
	if gotPath != "/api/v1/me/collection-items" {
		t.Fatalf("expected fallback to /api/v1/me/collection-items, got %q", gotPath)
	}
}
