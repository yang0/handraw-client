package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func resetViralCoverNegCacheForTest() {
	viralCoverNegMu.Lock()
	defer viralCoverNegMu.Unlock()
	viralCoverNegCache = map[string]viralCoverNegEntry{}
}

func TestMediaResilienceCanonicalSiteImageBase(t *testing.T) {
	s, cancel := setupTestServer(t, "https://handraw-style.com")
	defer cancel()

	cases := []struct {
		name     string
		rawURL   string
		width    int
		wantHost string
		wantPath string
		wantQ    string
	}{
		{
			name:     "img subdomain /uploads/ webp",
			rawURL:   "https://img.handraw-style.com/uploads/UPL-123.webp?v=2",
			width:    480,
			wantHost: "handraw-style.com",
			wantPath: "/uploads/UPL-123.webp",
			wantQ:    "v=2&w=480",
		},
		{
			name:     "img subdomain /generated/ png",
			rawURL:   "https://img.handraw-style.com/generated/chatgen_abc.png",
			width:    480,
			wantHost: "handraw-style.com",
			wantPath: "/generated/chatgen_abc.png",
			wantQ:    "w=480",
		},
		{
			name:     "static subdomain /uploads/ gif (non-resizable)",
			rawURL:   "https://static.handraw-style.com/uploads/anim.gif?t=1",
			width:    480,
			wantHost: "handraw-style.com",
			wantPath: "/uploads/anim.gif",
			wantQ:    "t=1",
		},
		{
			name:     "img subdomain /images/ canonicalizes width>=480",
			rawURL:   "https://img.handraw-style.com/images/styles/001.webp",
			width:    240,
			wantHost: "handraw-style.com",
			wantPath: "/images/styles/001.webp",
			wantQ:    "w=480",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveRemoteMediaURL(s, tc.rawURL, tc.width)
			if err != nil {
				t.Fatalf("resolveRemoteMediaURL(%q) error: %v", tc.rawURL, err)
			}
			u, err := url.Parse(got)
			if err != nil {
				t.Fatalf("parse resolved URL %q: %v", got, err)
			}
			if u.Host != tc.wantHost || u.Path != tc.wantPath || u.RawQuery != tc.wantQ {
				t.Fatalf("got %s (host=%q path=%q query=%q), want host=%q path=%q query=%q",
					got, u.Host, u.Path, u.RawQuery, tc.wantHost, tc.wantPath, tc.wantQ)
			}
		})
	}
}

func TestMediaResilienceViralCoverProxyExpiredAndNegCache(t *testing.T) {
	resetViralCoverNegCacheForTest()
	t.Cleanup(resetViralCoverNegCacheForTest)

	var hits403, hits404, hits410, hits500 atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/expired-403.jpg":
			hits403.Add(1)
			http.Error(w, "forbidden", http.StatusForbidden)
		case "/missing-404.jpg":
			hits404.Add(1)
			http.Error(w, "not found", http.StatusNotFound)
		case "/gone-410.jpg":
			hits410.Add(1)
			http.Error(w, "gone", http.StatusGone)
		case "/err-500.jpg":
			hits500.Add(1)
			http.Error(w, "boom", http.StatusInternalServerError)
		default:
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte("\x89PNG\r\n\x1a\nok"))
		}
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

	s, cancel := setupTestServer(t, "")
	defer cancel()
	h := s.Handler()

	// 1. Upstream 403 -> 404 (not 502) + X-Handraw-Upstream-Status: 403 + negative cache on 2nd call.
	u403 := "/api/viral/cover?u=" + url.QueryEscape(upstream.URL+"/expired-403.jpg")
	rr1 := doReq(t, h, s.Token, "GET", u403, nil)
	if rr1.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for upstream 403 cover, got %d", rr1.Code)
	}
	if got := rr1.Header().Get("X-Handraw-Upstream-Status"); got != "403" {
		t.Fatalf("expected X-Handraw-Upstream-Status=403, got %q", got)
	}
	rr1Cached := doReq(t, h, s.Token, "GET", u403, nil)
	if rr1Cached.Code != http.StatusNotFound || rr1Cached.Header().Get("X-Handraw-Cache") != "neg-hit" || rr1Cached.Header().Get("X-Handraw-Upstream-Status") != "403" {
		t.Fatalf("expected neg-hit 404/403 on repeat request, got code=%d cache=%q up=%q",
			rr1Cached.Code, rr1Cached.Header().Get("X-Handraw-Cache"), rr1Cached.Header().Get("X-Handraw-Upstream-Status"))
	}
	if hits403.Load() != 1 {
		t.Fatalf("expected dead cover negative cache to prevent repeat upstream hits, got %d", hits403.Load())
	}

	// 2. Upstream 404 -> 404 + X-Handraw-Upstream-Status: 404 + neg-hit on 2nd call.
	u404 := "/api/viral/cover?u=" + url.QueryEscape(upstream.URL+"/missing-404.jpg")
	rr2 := doReq(t, h, s.Token, "GET", u404, nil)
	if rr2.Code != http.StatusNotFound || rr2.Header().Get("X-Handraw-Upstream-Status") != "404" {
		t.Fatalf("expected 404 with upstream=404, got code=%d up=%q", rr2.Code, rr2.Header().Get("X-Handraw-Upstream-Status"))
	}
	_ = doReq(t, h, s.Token, "GET", u404, nil)
	if hits404.Load() != 1 {
		t.Fatalf("expected 1 upstream hit for 404 cover due to neg cache, got %d", hits404.Load())
	}

	// 3. Upstream 410 -> 410 + X-Handraw-Upstream-Status: 410 + neg-hit on 2nd call.
	u410 := "/api/viral/cover?u=" + url.QueryEscape(upstream.URL+"/gone-410.jpg")
	rr3 := doReq(t, h, s.Token, "GET", u410, nil)
	if rr3.Code != http.StatusGone || rr3.Header().Get("X-Handraw-Upstream-Status") != "410" {
		t.Fatalf("expected 410 with upstream=410, got code=%d up=%q", rr3.Code, rr3.Header().Get("X-Handraw-Upstream-Status"))
	}
	rr3Cached := doReq(t, h, s.Token, "GET", u410, nil)
	if rr3Cached.Code != http.StatusGone || rr3Cached.Header().Get("X-Handraw-Cache") != "neg-hit" || hits410.Load() != 1 {
		t.Fatalf("expected cached 410 neg-hit, got code=%d cache=%q hits=%d",
			rr3Cached.Code, rr3Cached.Header().Get("X-Handraw-Cache"), hits410.Load())
	}

	// 4. Upstream 500 -> still 502 + X-Handraw-Upstream-Status: 500, and NOT negative-cached.
	u500 := "/api/viral/cover?u=" + url.QueryEscape(upstream.URL+"/err-500.jpg")
	rr4 := doReq(t, h, s.Token, "GET", u500, nil)
	if rr4.Code != http.StatusBadGateway || rr4.Header().Get("X-Handraw-Upstream-Status") != "500" {
		t.Fatalf("expected 502 with upstream=500, got code=%d up=%q", rr4.Code, rr4.Header().Get("X-Handraw-Upstream-Status"))
	}
	_ = doReq(t, h, s.Token, "GET", u500, nil)
	if hits500.Load() != 2 {
		t.Fatalf("expected 500 not to be negative-cached (2 upstream hits), got %d", hits500.Load())
	}
}

func TestMediaResilienceViralVideoProxyExpiredVsUpstream500(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v-403.mp4":
			http.Error(w, "forbidden", http.StatusForbidden)
		case "/v-404.mp4":
			http.Error(w, "not found", http.StatusNotFound)
		case "/v-410.mp4":
			http.Error(w, "gone", http.StatusGone)
		case "/v-500.mp4":
			http.Error(w, "server error", http.StatusInternalServerError)
		default:
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write([]byte("fake-mp4-bytes"))
		}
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

	s, cancel := setupTestServer(t, "")
	defer cancel()
	h := s.Handler()

	cases := []struct {
		path       string
		wantCode   int
		wantUpHdr  string
	}{
		{"/v-403.mp4", http.StatusNotFound, "403"},
		{"/v-404.mp4", http.StatusNotFound, "404"},
		{"/v-410.mp4", http.StatusGone, "410"},
		{"/v-500.mp4", http.StatusBadGateway, "500"},
	}
	for _, tc := range cases {
		rr := doReq(t, h, s.Token, "GET", "/api/viral/video?u="+url.QueryEscape(upstream.URL+tc.path), nil)
		if rr.Code != tc.wantCode {
			t.Fatalf("%s: expected HTTP %d, got %d", tc.path, tc.wantCode, rr.Code)
		}
		if got := rr.Header().Get("X-Handraw-Upstream-Status"); got != tc.wantUpHdr {
			t.Fatalf("%s: expected X-Handraw-Upstream-Status=%q, got %q", tc.path, tc.wantUpHdr, got)
		}
	}
}

func TestMediaResilienceViralCoverProxyTransientTimeoutRetry(t *testing.T) {
	resetViralCoverNegCacheForTest()
	t.Cleanup(resetViralCoverNegCacheForTest)

	var attempts atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		if n == 1 {
			time.Sleep(250 * time.Millisecond)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("\x89PNG\r\n\x1a\nok"))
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
	origTimeout := viralCoverAttemptTimeout
	viralCoverAttemptTimeout = 100 * time.Millisecond
	t.Cleanup(func() {
		viralCoverURLGuard = origGuard
		viralCoverAttemptTimeout = origTimeout
	})

	s, cancel := setupTestServer(t, "")
	defer cancel()
	h := s.Handler()

	rr := doReq(t, h, s.Token, "GET", "/api/viral/cover?u="+url.QueryEscape(upstream.URL+"/slow-once.png"), nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected retry to recover with 200 OK after transient timeout, got %d (up=%q)", rr.Code, rr.Header().Get("X-Handraw-Upstream-Status"))
	}
	if attempts.Load() != 2 {
		t.Fatalf("expected exactly 2 attempts (initial timeout + 1 retry), got %d", attempts.Load())
	}
}
