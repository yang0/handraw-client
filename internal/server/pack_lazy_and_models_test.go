package server

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/resources"
)

func TestFilePackLazyFetchAndDiskCache(t *testing.T) {
	var hits atomic.Int32
	var gotW string
	// Minimal valid PNG header bytes so detectRemoteImageMIME recognizes image/png.
	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 1}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/images/individual/FA/FA-001.png", "/images/layouts/logo/LG-001.webp":
			hits.Add(1)
			gotW = r.URL.Query().Get("w")
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
			return
		}
		http.NotFound(w, r)
	}))
	defer upstream.Close()

	srv, _ := setupTestServer(t, upstream.URL)
	packDir := filepath.Join(t.TempDir(), "embedded-pack")
	if err := resources.EnsureBuiltin(packDir); err != nil {
		t.Fatalf("EnsureBuiltin: %v", err)
	}
	// Plant a stale local/builtin image file to verify gallery /files/pack ignores
	// local builtin files and fetches ?w=480 remote thumbnails instead (#242).
	staleBuiltin := filepath.Join(packDir, "images", "individual", "FA", "FA-001.png")
	if err := os.MkdirAll(filepath.Dir(staleBuiltin), 0o755); err != nil {
		t.Fatalf("mkdir stale builtin: %v", err)
	}
	if err := os.WriteFile(staleBuiltin, []byte("STALE_BUILTIN"), 0o644); err != nil {
		t.Fatalf("write stale builtin: %v", err)
	}
	p, err := resources.Load(packDir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	prev := resources.Current()
	resources.SetCurrent(p)
	t.Cleanup(func() { resources.SetCurrent(prev) })
	srv.PackDir = packDir

	h := srv.Handler()
	// 1st request: ignores stale local builtin file -> fetches ?w=480 thumbnail from upstream.
	rr1 := doReq(t, h, srv.Token, http.MethodGet, "/files/pack/images/individual/FA/FA-001.png", nil)
	if rr1.Code != 200 {
		t.Fatalf("first lazy fetch expected 200, got %d %s", rr1.Code, rr1.Body.String())
	}
	if hits.Load() != 1 || gotW != "480" {
		t.Fatalf("expected 1 upstream hit with w=480 on cold fetch, got hits=%d w=%q", hits.Load(), gotW)
	}
	if rr1.Body.String() == "STALE_BUILTIN" {
		t.Fatalf("expected /files/pack not to serve stale builtin disk image")
	}

	// 2nd request: served from remote-img thumbnail cache without hitting upstream again.
	rr2 := doReq(t, h, srv.Token, http.MethodGet, "/files/pack/images/individual/FA/FA-001.png", nil)
	if rr2.Code != 200 || rr2.Header().Get("X-Handraw-Cache") != "hit" {
		t.Fatalf("second cached fetch expected 200 cache hit, got %d cache=%q", rr2.Code, rr2.Header().Get("X-Handraw-Cache"))
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 0 additional upstream hits on warm cache, got total %d", hits.Load())
	}

	// Canonicalizes img.handraw-style.com /images/... onto SiteBase so ?w=480 hits Python resize + CF cache.
	rrImgDomain := doReq(t, h, srv.Token, http.MethodGet, "/files/remote?url=https%3A%2F%2Fimg.handraw-style.com%2Fimages%2Flayouts%2Flogo%2FLG-001.webp&w=480", nil)
	if rrImgDomain.Code != 200 || hits.Load() != 2 || gotW != "480" {
		t.Fatalf("expected img.handraw-style.com /images/ normalized to SiteBase ?w=480, got code=%d hits=%d w=%q", rrImgDomain.Code, hits.Load(), gotW)
	}

	// Reject non-image paths and path traversal.
	rrBad := doReq(t, h, srv.Token, http.MethodGet, "/files/pack/references/styles.json", nil)
	if rrBad.Code != 404 {
		t.Fatalf("expected 404 for non-image pack path, got %d", rrBad.Code)
	}
}

func TestModelsEndpointCachesAndTimesOutFast(t *testing.T) {
	var hits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/economy/public-models" {
			hits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"id":"seedream-4.5","label":"Seedream 4.5"}]`))
			return
		}
		http.NotFound(w, r)
	}))
	defer upstream.Close()

	srv, _ := setupTestServer(t, upstream.URL)
	h := srv.Handler()

	rr1 := doReq(t, h, srv.Token, http.MethodGet, "/api/models", nil)
	if rr1.Code != 200 {
		t.Fatalf("first /api/models failed: %d %s", rr1.Code, rr1.Body.String())
	}
	rr2 := doReq(t, h, srv.Token, http.MethodGet, "/api/models", nil)
	if rr2.Code != 200 {
		t.Fatalf("second /api/models failed: %d", rr2.Code)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected /api/models to reuse in-memory cache (1 upstream call), got %d", hits.Load())
	}

	// Verify slow/hanging upstream falls back promptly instead of stalling 60s.
	origTimeout := siteModelsFetchTimeout
	siteModelsFetchTimeout = 150 * time.Millisecond
	t.Cleanup(func() { siteModelsFetchTimeout = origTimeout })

	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * time.Second)
	}))
	defer slow.Close()

	srvSlow, _ := setupTestServer(t, slow.URL)
	start := time.Now()
	rrSlow := doReq(t, srvSlow.Handler(), srvSlow.Token, http.MethodGet, "/api/models", nil)
	elapsed := time.Since(start)
	if rrSlow.Code != 200 {
		t.Fatalf("slow /api/models should gracefully degrade to 200, got %d", rrSlow.Code)
	}
	if elapsed > time.Second {
		t.Fatalf("slow /api/models took too long (%v); expected prompt timeout fallback", elapsed)
	}
}

func TestFilePackLazyFetchDedupsCapsConcurrencyAndRetries429(t *testing.T) {
	origDelay := packFetchRetryBaseDelay
	packFetchRetryBaseDelay = 10 * time.Millisecond
	t.Cleanup(func() { packFetchRetryBaseDelay = origDelay })

	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 1}
	var curInflight, maxInflight atomic.Int32
	var retryHits, dedupHits atomic.Int32

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := curInflight.Add(1)
		for {
			prev := maxInflight.Load()
			if n <= prev || maxInflight.CompareAndSwap(prev, n) {
				break
			}
		}
		defer curInflight.Add(-1)

		switch r.URL.Path {
		case "/images/tones/T-13.webp":
			if retryHits.Add(1) == 1 {
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte("Too Many Requests"))
				return
			}
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		case "/images/tones/T-14.webp":
			dedupHits.Add(1)
			time.Sleep(40 * time.Millisecond)
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		default:
			time.Sleep(30 * time.Millisecond)
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		}
	}))
	defer upstream.Close()

	srv, _ := setupTestServer(t, upstream.URL)
	packDir := filepath.Join(t.TempDir(), "embedded-pack")
	if err := resources.EnsureBuiltin(packDir); err != nil {
		t.Fatalf("EnsureBuiltin: %v", err)
	}
	p, err := resources.Load(packDir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	prev := resources.Current()
	resources.SetCurrent(p)
	t.Cleanup(func() { resources.SetCurrent(prev) })
	srv.PackDir = packDir
	h := srv.Handler()

	// 1. Upstream 429 on first attempt retries and returns 200.
	rrRetry := doReq(t, h, srv.Token, http.MethodGet, "/files/pack/images/tones/T-13.webp", nil)
	if rrRetry.Code != 200 {
		t.Fatalf("expected 429 retry to succeed with 200, got %d", rrRetry.Code)
	}
	if retryHits.Load() != 2 {
		t.Fatalf("expected 2 upstream attempts (429 then 200), got %d", retryHits.Load())
	}

	// 2. Concurrent requests for the same path coalesce into 1 upstream fetch.
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rr := doReq(t, h, srv.Token, http.MethodGet, "/files/pack/images/tones/T-14.webp", nil)
			if rr.Code != 200 {
				t.Errorf("coalesced fetch failed with %d", rr.Code)
			}
		}()
	}
	wg.Wait()
	if dedupHits.Load() != 1 {
		t.Fatalf("expected 1 coalesced upstream hit for T-14.webp, got %d", dedupHits.Load())
	}

	// 3. Burst of 18 distinct images respects max concurrency cap (defaultPackImgConcurrency).
	maxInflight.Store(0)
	for i := 1; i <= 18; i++ {
		wg.Add(1)
		path := fmt.Sprintf("/files/pack/images/tones/burst-%02d.webp", i)
		go func(u string) {
			defer wg.Done()
			rr := doReq(t, h, srv.Token, http.MethodGet, u, nil)
			if rr.Code != 200 {
				t.Errorf("burst fetch %s failed with %d", u, rr.Code)
			}
		}(path)
	}
	wg.Wait()
	if peak := maxInflight.Load(); peak > int32(defaultPackImgConcurrency) {
		t.Fatalf("expected peak upstream concurrency <= %d, got %d", defaultPackImgConcurrency, peak)
	}
}

func TestLocalPreviewAndRemoteWidthClamp(t *testing.T) {
	srv, _ := setupTestServer(t, "https://handraw-style.com")
	resolved, err := resolveRemoteMediaURL(srv, "https://handraw-style.com/generated/test.png?w=2560&original=1", 1280)
	if err != nil {
		t.Fatalf("resolveRemoteMediaURL: %v", err)
	}
	u, err := url.Parse(resolved)
	if err != nil {
		t.Fatalf("url.Parse: %v", err)
	}
	if got := u.Query().Get("w"); got != "960" {
		t.Fatalf("expected remote width clamped to 960, got %q (%s)", got, resolved)
	}
	if u.Query().Get("original") != "" {
		t.Fatalf("expected original param stripped, got %s", resolved)
	}

	packDir := t.TempDir()
	srv.PackDir = packDir
	srcPath := filepath.Join(packDir, "large.png")
	srcImg := image.NewRGBA(image.Rect(0, 0, 1200, 1000))
	for y := 0; y < 1000; y += 10 {
		for x := 0; x < 1200; x += 10 {
			srcImg.Set(x, y, color.RGBA{R: 180, G: 90, B: 60, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, srcImg); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	if err := os.WriteFile(srcPath, pngBuf.Bytes(), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	h := srv.Handler()
	reqURL := "/files/local?w=1280&p=" + url.QueryEscape(srcPath)
	rr1 := doReq(t, h, srv.Token, http.MethodGet, reqURL, nil)
	if rr1.Code != 200 {
		t.Fatalf("GET /files/local?w=1280 expected 200, got %d %s", rr1.Code, rr1.Body.String())
	}
	if ct := rr1.Header().Get("Content-Type"); ct != "image/jpeg" {
		t.Fatalf("expected compressed JPEG preview, got %q", ct)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(rr1.Body.Bytes()))
	if err != nil {
		t.Fatalf("DecodeConfig: %v", err)
	}
	if cfg.Width != 960 || cfg.Height != 800 {
		t.Fatalf("expected 1200x1000 resized to 960x800, got %dx%d", cfg.Width, cfg.Height)
	}

	rr2 := doReq(t, h, srv.Token, http.MethodGet, reqURL, nil)
	if rr2.Code != 200 || rr2.Header().Get("X-Handraw-Cache") != "hit" {
		t.Fatalf("expected second local preview cache hit, got code=%d cache=%q", rr2.Code, rr2.Header().Get("X-Handraw-Cache"))
	}
}
