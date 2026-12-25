package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/resources"
	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/site"
	"github.com/yang0/handraw-client/internal/store"
)

func TestGalleryThumbsPackVersionQueryAndFallbackOnUpstreamFailure(t *testing.T) {
	imgPack := makeTaggedPNG(t, 'P')

	var upstreamStatus atomic.Int32
	upstreamStatus.Store(http.StatusBadGateway)
	var upstreamHits atomic.Int32

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/images/") {
			http.NotFound(w, r)
			return
		}
		upstreamHits.Add(1)
		st := int(upstreamStatus.Load())
		if st == http.StatusTooManyRequests {
			w.Header().Set("Retry-After", "1")
		}
		http.Error(w, "upstream failure", st)
	}))
	defer upstream.Close()

	srv, _ := setupTestServer(t, upstream.URL)
	h := srv.Handler()

	// Seed a baseline gallery-thumbs.pak containing SC-014.webp & FA-040.webp.
	zipBytes, _, _ := makeTestThumbsZip(t, "2026.12.25.1", map[string][]byte{
		"images/layouts/social-cards/SC-014.webp": imgPack,
		"images/individual/FA/FA-040.webp":        imgPack,
	})
	pakPath := filepath.Join(appdir.Root(), galleryThumbsFilename)
	if err := os.WriteFile(pakPath, zipBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	pack := newGalleryThumbsPack(pakPath)
	if err := pack.Load(); err != nil {
		t.Fatalf("load pack: %v", err)
	}
	t.Cleanup(func() { _ = pack.Close() })
	srv.galleryThumbs = pack

	// 1. baselinePackRelPath accepts ?v=... cache-buster tokens attached by /api/discover/feed (#910).
	rel, ok := baselinePackRelPath("https://img.handraw-style.com/images/layouts/social-cards/SC-014.webp?v=6afe3828-14842&w=480")
	if !ok || rel != "images/layouts/social-cards/SC-014.webp" {
		t.Fatalf("expected baselinePackRelPath hit with ?v=..., got ok=%v rel=%q", ok, rel)
	}
	// Still rejects ?original=1 / ?download=1 / ?w=960 for Layer-2 fast path.
	if _, ok := baselinePackRelPath("https://handraw-style.com/images/individual/FA/FA-040.webp?v=123&w=960"); ok {
		t.Fatal("expected w=960 to bypass Layer-2 fast path")
	}

	// 2. Discover card URL with ?v=... & w=480 hits Layer 2 pack directly with ZERO upstream requests.
	rrPack := doReq(t, h, srv.Token, http.MethodGet,
		"/files/remote?url="+url.QueryEscape("/images/layouts/social-cards/SC-014.webp?v=6afe3828-14842")+"&w=480", nil)
	if rrPack.Code != http.StatusOK || rrPack.Header().Get("X-Handraw-Cache") != "pack" || !bytes.Equal(rrPack.Body.Bytes(), imgPack) {
		t.Fatalf("expected 200 pack hit for ?v= URL, got code=%d cache=%q", rrPack.Code, rrPack.Header().Get("X-Handraw-Cache"))
	}
	if upstreamHits.Load() != 0 {
		t.Fatalf("expected 0 upstream hits for ?v= baseline pack hit, got %d", upstreamHits.Load())
	}

	// 3. High-res w=960 request when upstream returns 502 falls back to gallery-thumbs.pak instead of failing.
	rrFb502 := doReq(t, h, srv.Token, http.MethodGet,
		"/files/remote?url="+url.QueryEscape("/images/individual/FA/FA-040.webp?v=abc")+"&w=960", nil)
	if rrFb502.Code != http.StatusOK || rrFb502.Header().Get("X-Handraw-Cache") != "pack-fallback" || !bytes.Equal(rrFb502.Body.Bytes(), imgPack) {
		t.Fatalf("expected 200 pack-fallback on upstream 502, got code=%d cache=%q", rrFb502.Code, rrFb502.Header().Get("X-Handraw-Cache"))
	}

	// 4. When host circuit breaker is open, /images/* still falls back to gallery-thumbs.pak cleanly!
	uParsed, _ := url.Parse(upstream.URL)
	hostKey := strings.ToLower(uParsed.Hostname())
	for i := 0; i < remoteBreakerThreshold; i++ {
		srv.recordRemoteFailure(hostKey)
	}
	if !srv.remoteBreakerIsOpen(hostKey) {
		t.Fatalf("expected breaker open after %d failures", remoteBreakerThreshold)
	}
	hitsBeforeOpen := upstreamHits.Load()
	rrFbOpen := doReq(t, h, srv.Token, http.MethodGet,
		"/files/remote?url="+url.QueryEscape("/images/individual/FA/FA-040.webp")+"&w=960", nil)
	if rrFbOpen.Code != http.StatusOK || rrFbOpen.Header().Get("X-Handraw-Cache") != "pack-fallback" || !bytes.Equal(rrFbOpen.Body.Bytes(), imgPack) {
		t.Fatalf("expected 200 pack-fallback while breaker open, got code=%d cache=%q", rrFbOpen.Code, rrFbOpen.Header().Get("X-Handraw-Cache"))
	}
	if upstreamHits.Load() != hitsBeforeOpen {
		t.Fatalf("open breaker pack fallback must not hit upstream (before=%d after=%d)", hitsBeforeOpen, upstreamHits.Load())
	}
}

func TestRemoteMedia429RetryAndBreakerTolerance(t *testing.T) {
	imgOK := makeTaggedPNG(t, 'R')
	var hits429 atomic.Int32

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/uploads/rate-limited-recover.png":
			n := hits429.Add(1)
			if n <= 2 {
				w.Header().Set("Retry-After", "0")
				http.Error(w, "too many requests", http.StatusTooManyRequests)
				return
			}
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(imgOK)
		case "/uploads/always-404.png":
			http.NotFound(w, r)
		case "/uploads/always-403.png":
			http.Error(w, "forbidden", http.StatusForbidden)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	srv, _ := setupTestServer(t, upstream.URL)
	h := srv.Handler()

	// 1. Transient 429 recovers via bounded jittered retry -> HTTP 200.
	rr := doReq(t, h, srv.Token, http.MethodGet,
		"/files/remote?url="+url.QueryEscape("/uploads/rate-limited-recover.png")+"&w=480", nil)
	if rr.Code != http.StatusOK || !bytes.Equal(rr.Body.Bytes(), imgOK) {
		t.Fatalf("expected 429 retry recovery to 200, got code=%d hits=%d", rr.Code, hits429.Load())
	}
	if hits429.Load() != 3 {
		t.Fatalf("expected 3 attempts (2x 429 + 1x 200), got %d", hits429.Load())
	}

	// 2. 4xx client errors & 429 never trip host-wide circuit breaker.
	if shouldTripRemoteBreaker(&site.APIError{Status: http.StatusNotFound}) {
		t.Fatal("404 must not trip host circuit breaker")
	}
	if shouldTripRemoteBreaker(&site.APIError{Status: http.StatusForbidden}) {
		t.Fatal("403 must not trip host circuit breaker")
	}
	if shouldTripRemoteBreaker(&site.APIError{Status: http.StatusTooManyRequests}) {
		t.Fatal("429 must not trip host circuit breaker")
	}
	if remoteBreakerThreshold < 15 || remoteBreakerCooldown > 5*time.Second {
		t.Fatalf("expected relaxed breaker threshold>=15 & cooldown<=5s, got threshold=%d cooldown=%v",
			remoteBreakerThreshold, remoteBreakerCooldown)
	}
}

func TestViralCoverProxySocialCDNsAndPrecacheSurvival(t *testing.T) {
	resetViralCoverNegCacheForTest()
	t.Cleanup(resetViralCoverNegCacheForTest)

	// 1. Verify refererForViralCover covers .xhscdn.net, .rednotecdn.com, and .tc.qq.com (#910).
	refCases := []struct {
		host       string
		wantRef    string
		wantDirect bool
	}{
		{"sns-img-hw.xhscdn.net", "https://www.xiaohongshu.com/", true},
		{"sns-i14-ae.rednotecdn.com", "https://www.xiaohongshu.com/", true},
		{"wxapp.tc.qq.com", "https://channels.weixin.qq.com/", true},
	}
	for _, tc := range refCases {
		gotRef, gotDirect := refererForViralCover(tc.host)
		if gotRef != tc.wantRef || gotDirect != tc.wantDirect {
			t.Fatalf("refererForViralCover(%q) = (%q, %v), want (%q, %v)",
				tc.host, gotRef, gotDirect, tc.wantRef, tc.wantDirect)
		}
	}

	// 1b. Verify http:// -> https:// upgrade for XHS CDNs (#910).
	for _, raw := range []string{
		"http://sns-img-hw.xhscdn.net/notes_pre_post/abc.jpg",
		"http://sns-img-bd.xhscdn.com/abc.jpg",
		"http://sns-i27-ae.rednotecdn.com/abc.webp",
	} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		upgradeViralCoverScheme(u)
		if u.Scheme != "https" {
			t.Fatalf("expected https upgrade for %q, got %q", raw, u.String())
		}
	}

	// 2. Verify precacheViralCovers freezes a fresh cover onto local disk so later upstream 403 still serves 200!
	imgCover := makeTaggedPNG(t, 'C')
	var expired atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if expired.Load() {
			http.Error(w, "signed url expired", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(imgCover)
	}))
	defer upstream.Close()

	origGuard := viralCoverURLGuard
	viralCoverURLGuard = func(raw string) (*url.URL, bool) {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			return nil, false
		}
		return u, true
	}
	t.Cleanup(func() { viralCoverURLGuard = origGuard })

	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	coverURL := upstream.URL + "/signed-xhs-cover.jpg"
	cached := precacheViralCovers(context.Background(), []string{coverURL, coverURL})
	if cached != 1 {
		t.Fatalf("expected 1 deduplicated cover cached, got %d", cached)
	}

	// Now simulate the signed CDN URL expiring with HTTP 403!
	expired.Store(true)
	rr := doReq(t, h, srv.Token, http.MethodGet, "/api/viral/cover?u="+url.QueryEscape(coverURL), nil)
	if rr.Code != http.StatusOK || !bytes.Equal(rr.Body.Bytes(), imgCover) {
		t.Fatalf("expected precached cover to survive upstream 403 with 200, got code=%d len=%d", rr.Code, rr.Body.Len())
	}
}

func TestMineSyncSkipsPushOnCoverUploadFailureAndEmptyCover(t *testing.T) {
	pngBytes := tinyPNG(t)
	tmpCover := filepath.Join(t.TempDir(), "private-style-cover.png")
	if err := os.WriteFile(tmpCover, pngBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	var failCoverUpload atomic.Bool
	failCoverUpload.Store(true)
	var coverAttempts atomic.Int32
	var resourcePutHits atomic.Int32
	var pushedExamples []string

	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/auth/me" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"ok":true,"username":"tester"}`))
		case r.URL.Path == "/api/v1/me/resources/cover" && r.Method == http.MethodPost:
			coverAttempts.Add(1)
			if failCoverUpload.Load() {
				http.Error(w, "upstream 502", http.StatusBadGateway)
				return
			}
			_, _ = w.Write([]byte(`{"ok":true,"uid":"cov-910-ok","imageUrl":"/api/library/assets/cov-910-ok/image"}`))
		case strings.HasPrefix(r.URL.Path, "/api/v1/me/resources/") && r.Method == http.MethodPut:
			resourcePutHits.Add(1)
			var body struct {
				ID       string   `json:"id"`
				Examples []string `json:"examples"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			pushedExamples = append([]string(nil), body.Examples...)
			_, _ = w.Write([]byte(`{"ok":true,"resource":{"id":"` + body.ID + `","revision":1}}`))
		case r.URL.Path == "/api/v1/me/resources" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"ok":true,"items":[],"hasMore":false,"nextCursor":"1"}`))
		case r.URL.Path == "/api/v1/me/recipes" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"ok":true,"items":[],"hasMore":false}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockSite.Close()

	srv, _ := setupTestServer(t, mockSite.URL)
	if err := secrets.Set(secrets.SiteToken, "hwt_test_910_cover_sync"); err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()

	// 1. Explicit nonexistent cover path is rejected even without requireCover=true.
	rrBadStyle := doReq(t, h, srv.Token, http.MethodPost, "/api/mine/styles", map[string]any{
		"name":   "坏封面画风",
		"traits": "水彩手绘笔触",
		"image":  filepath.Join(t.TempDir(), "does-not-exist.png"),
	})
	if rrBadStyle.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for explicit nonexistent style cover, got %d %s", rrBadStyle.Code, rrBadStyle.Body.String())
	}
	rrBadLayout := doReq(t, h, srv.Token, http.MethodPost, "/api/mine/layouts", map[string]any{
		"name":        "坏封面图型",
		"description": "双栏对称手绘卡片",
		"image":       filepath.Join(t.TempDir(), "does-not-exist.png"),
	})
	if rrBadLayout.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for explicit nonexistent layout cover, got %d %s", rrBadLayout.Code, rrBadLayout.Body.String())
	}

	// 2. Create a valid style with local cover AND seed a coverless local style.
	rrCreate := doReq(t, h, srv.Token, http.MethodPost, "/api/mine/styles", map[string]any{
		"name":   "带封面私密画风",
		"traits": "暖调钢笔淡彩质感",
		"image":  tmpCover,
	})
	if rrCreate.Code != http.StatusOK {
		t.Fatalf("create valid style failed: %d %s", rrCreate.Code, rrCreate.Body.String())
	}
	var createResp struct {
		DocID string `json:"docId"`
	}
	_ = json.Unmarshal(rrCreate.Body.Bytes(), &createResp)

	emptyRaw, _ := json.Marshal(resources.Style{
		Number: "MY-S-999", NameZh: "无封面草稿画风", GenerationName: "无封面草稿画风",
		Traits: "仅文字描述无封面", Source: "mine",
	})
	if err := srv.DB.PutDoc(&store.Doc{
		Kind: "style", ID: "mine:empty-cover-910", Name: "无封面草稿画风", Data: emptyRaw, Dirty: true,
	}); err != nil {
		t.Fatal(err)
	}

	// 3. First sync while cover upload returns 502: MUST NOT push examples:[] for either style and MUST keep Dirty=true!
	rrSync1 := doReq(t, h, srv.Token, http.MethodPost, "/api/mine/sync", nil)
	if rrSync1.Code != http.StatusOK {
		t.Fatalf("first sync failed: %d %s", rrSync1.Code, rrSync1.Body.String())
	}
	if coverAttempts.Load() == 0 {
		t.Fatal("expected cover upload attempt during first sync")
	}
	if resourcePutHits.Load() != 0 {
		t.Fatalf("must NOT PUT /api/v1/me/resources when cover upload failed or cover is empty, got %d PUTs", resourcePutHits.Load())
	}
	doc1, err := srv.DB.GetDoc("style", createResp.DocID)
	if err != nil || !doc1.Dirty {
		t.Fatalf("expected style with failed cover upload to remain Dirty=true, got err=%v dirty=%v", err, doc1.Dirty)
	}

	// 4. Once cover upload recovers, next sync uploads cover, pushes ONLY the covered style with non-empty examples, and clears Dirty!
	failCoverUpload.Store(false)
	rrSync2 := doReq(t, h, srv.Token, http.MethodPost, "/api/mine/sync", nil)
	if rrSync2.Code != http.StatusOK {
		t.Fatalf("second sync failed: %d %s", rrSync2.Code, rrSync2.Body.String())
	}
	if resourcePutHits.Load() != 1 {
		t.Fatalf("expected exactly 1 PUT (covered style only; coverless style skipped), got %d", resourcePutHits.Load())
	}
	if len(pushedExamples) != 1 || pushedExamples[0] != "/api/library/assets/cov-910-ok/image" {
		t.Fatalf("expected non-empty uploaded cover in examples, got %v", pushedExamples)
	}
	doc2, err := srv.DB.GetDoc("style", createResp.DocID)
	if err != nil || doc2.Dirty {
		t.Fatalf("expected recovered style marked Dirty=false, got err=%v dirty=%v", err, doc2.Dirty)
	}
	emptyDoc, err := srv.DB.GetDoc("style", "mine:empty-cover-910")
	if err != nil || !emptyDoc.Dirty {
		t.Fatalf("expected coverless local style never pushed (remains Dirty=true locally), got err=%v dirty=%v", err, emptyDoc.Dirty)
	}
}
