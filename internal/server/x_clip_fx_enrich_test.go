package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestViralClipXFxTwitterEnrichment(t *testing.T) {
	mockFx := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 200,
			"tweet": map[string]any{
				"text":      "Full tweet body from FxTwitter with prompt details.",
				"likes":     1234,
				"retweets":  567,
				"replies":   89,
				"bookmarks": 321,
				"views":     45678,
				"author": map[string]any{
					"name":        "Alice",
					"screen_name": "alice_ai",
				},
				"created_at": "Sat Dec 26 10:00:00 +0000 2026",
				"media": map[string]any{
					"photos": []map[string]any{
						{"url": "https://pbs.twimg.com/media/demo1.jpg"},
						{"url": "https://pbs.twimg.com/media/demo2.jpg"},
					},
				},
			},
		})
	}))
	defer mockFx.Close()

	prevFx, prevVx := fxTwitterAPIBase, vxTwitterAPIBase
	fxTwitterAPIBase, vxTwitterAPIBase = mockFx.URL, "-"
	t.Cleanup(func() {
		fxTwitterAPIBase, vxTwitterAPIBase = prevFx, prevVx
	})

	// 1. Missing fields are backfilled, while existing extension-captured fields are preserved.
	req := viralUpsertReq{
		Platform:  "x_article",
		Title:     "X 爆款内容",
		RawText:   "Extension captured body + author reply prompt",
		SourceURL: "https://x.com/alice_ai/status/1234567890",
		Likes:     999,
	}
	enrichXClipViaFxTwitter(context.Background(), &req)

	if req.RawText != "Extension captured body + author reply prompt" {
		t.Fatalf("must preserve non-empty RawText from extension, got %q", req.RawText)
	}
	if req.Likes != 999 {
		t.Fatalf("must preserve non-zero Likes from extension, got %v", req.Likes)
	}
	if req.Title == "" || req.Title == "X 爆款内容" {
		t.Fatalf("expected placeholder title backfilled, got %q", req.Title)
	}
	if req.AuthorName != "Alice" || req.AuthorHandle != "alice_ai" {
		t.Fatalf("expected author backfilled, got name=%q handle=%q", req.AuthorName, req.AuthorHandle)
	}
	if req.CoverURL != "https://pbs.twimg.com/media/demo1.jpg" || len(req.RemoteImageURLs) != 2 {
		t.Fatalf("expected media backfilled, got cover=%q urls=%+v", req.CoverURL, req.RemoteImageURLs)
	}
	if req.Views != int64(45678) || req.Shares != int64(567) || req.Comments != int64(89) || req.Collects != int64(321) {
		t.Fatalf("expected missing metrics backfilled, got views=%v shares=%v comments=%v collects=%v", req.Views, req.Shares, req.Comments, req.Collects)
	}

	// 2. Non-X URLs must never trigger enrichment.
	nonX := viralUpsertReq{SourceURL: "https://www.xiaohongshu.com/explore/abc"}
	if xClipNeedsFxEnrichment(&nonX) {
		t.Fatalf("expected non-X URL to skip FxTwitter enrichment")
	}

	// 3. FxTwitter failure must degrade gracefully without error.
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer dead.Close()
	fxTwitterAPIBase = dead.URL
	reqFail := viralUpsertReq{
		SourceURL: "https://x.com/alice_ai/status/1234567890",
		Title:     "DOM Title",
	}
	enrichXClipViaFxTwitter(context.Background(), &reqFail)
	if reqFail.Title != "DOM Title" {
		t.Fatalf("expected graceful fallback preserving original title, got %q", reqFail.Title)
	}
}
