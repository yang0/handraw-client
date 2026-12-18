package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/site"
)

func TestPackImageFetcherQueueWaitDoesNotEatUpstreamTimeout(t *testing.T) {
	f := newPackImageFetcher(2)
	f.queueTimeout = 2 * time.Second
	f.upstreamTimeout = 130 * time.Millisecond

	// 6 distinct items * 70ms with 2 slots takes ~210ms total (> 130ms upstreamTimeout).
	// Because upstreamTimeout starts AFTER acquiring the semaphore slot, all 6 must succeed (#321).
	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		key := fmt.Sprintf("img-%d", i)
		go func(k string) {
			defer wg.Done()
			data, _, err := f.fetch(context.Background(), k, func(fctx context.Context) ([]byte, string, error) {
				select {
				case <-time.After(70 * time.Millisecond):
					return []byte("ok"), "image/webp", nil
				case <-fctx.Done():
					return nil, "", fctx.Err()
				}
			})
			if err != nil || string(data) != "ok" {
				errs <- fmt.Errorf("%s failed: err=%v data=%q", k, err, string(data))
			}
		}(key)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

func TestStaticCatalogImagesUnifySmallWidthTo480(t *testing.T) {
	png := tinyPNG(t)
	var hits atomic.Int32
	var seenW atomic.Value
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/images/") {
			http.NotFound(w, r)
			return
		}
		hits.Add(1)
		seenW.Store(r.URL.Query().Get("w"))
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(png)
	}))
	defer upstream.Close()

	srv, _ := setupTestServer(t, upstream.URL)
	h := srv.Handler()

	// Requesting /images/... at w=160, w=240, and w=480 must share a single w=480 cache entry (#321).
	for i, wVal := range []string{"160", "240", "480"} {
		rr := doReq(t, h, srv.Token, http.MethodGet, "/files/remote?url="+url.QueryEscape("/images/individual/FA/FA-001.webp")+"&w="+wVal, nil)
		if rr.Code != 200 {
			t.Fatalf("req %d (w=%s) expected 200, got %d", i, wVal, rr.Code)
		}
		if i > 0 && rr.Header().Get("X-Handraw-Cache") != "hit" {
			t.Fatalf("req %d (w=%s) expected cache hit, got %q", i, wVal, rr.Header().Get("X-Handraw-Cache"))
		}
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 upstream hit across w=160/240/480, got %d", hits.Load())
	}
	if gotW, _ := seenW.Load().(string); gotW != "480" {
		t.Fatalf("expected canonical upstream w=480, got %q", gotW)
	}

	// Non-catalog /generated/ keeps smaller width, and /images/ w=960 keeps 960.
	genURL, err := resolveRemoteMediaURL(srv, "/generated/work_1.png", 160)
	if err != nil || !containsQueryParam(genURL, "w", "160") {
		t.Fatalf("expected /generated/ w=160 preserved, got %q err=%v", genURL, err)
	}
	hiResURL, err := resolveRemoteMediaURL(srv, "/images/individual/FA/FA-001.webp", 960)
	if err != nil || !containsQueryParam(hiResURL, "w", "960") {
		t.Fatalf("expected /images/ w=960 preserved, got %q err=%v", hiResURL, err)
	}
}

func containsQueryParam(rawURL, key, want string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	return u.Query().Get(key) == want
}

func TestRemoteBreakerDoesNotTripOnTimeouts(t *testing.T) {
	if shouldTripRemoteBreaker(context.DeadlineExceeded) {
		t.Fatal("context.DeadlineExceeded must not trip host-wide circuit breaker")
	}
	if shouldTripRemoteBreaker(fmt.Errorf("wrapped: %w", context.DeadlineExceeded)) {
		t.Fatal("wrapped context.DeadlineExceeded must not trip host-wide circuit breaker")
	}
	if shouldTripRemoteBreaker(context.Canceled) {
		t.Fatal("context.Canceled must not trip host-wide circuit breaker")
	}
	if !shouldTripRemoteBreaker(&site.APIError{Status: 502, Message: "bad gateway"}) {
		t.Fatal("upstream 502 should count toward circuit breaker")
	}
	if !shouldTripRemoteBreaker(errors.New("connection refused")) {
		t.Fatal("connection refused should count toward circuit breaker")
	}
}

func TestSiteDiscoverStaleWhileRevalidate(t *testing.T) {
	var version atomic.Int32
	version.Store(1)
	refreshedCh := make(chan struct{}, 1)
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v := version.Load()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/works/feed":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{"id": fmt.Sprintf("work_v%d", v), "title": fmt.Sprintf("V%d", v), "images": []string{"/generated/v.png"}, "publishedAtMs": int64(v * 100)},
				},
			})
		case "/api/boot":
			fmt.Fprint(w, `{"topics":[]}`)
		case "/data/catalog.json":
			fmt.Fprint(w, `{"resources":[]}`)
			if v == 2 {
				select {
				case refreshedCh <- struct{}{}:
				default:
				}
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()

	srv, _ := setupTestServer(t, mock.URL)
	h := srv.Handler()

	// Seed cache with v1.
	rr1 := doReq(t, h, srv.Token, http.MethodGet, "/api/site/discover", nil)
	if rr1.Code != 200 {
		t.Fatalf("initial discover failed: %d", rr1.Code)
	}
	var f1 discoveryFeed
	_ = json.Unmarshal(rr1.Body.Bytes(), &f1)
	if len(f1.Items) != 1 || f1.Items[0].ID != "work_v1" {
		t.Fatalf("unexpected v1 items: %+v", f1.Items)
	}

	// Expire cache and bump upstream to v2.
	f1.CachedAt = time.Now().Add(-2 * discoveryCacheTTL)
	if err := srv.DB.SetKV(discoveryCacheKey, f1); err != nil {
		t.Fatal(err)
	}
	version.Store(2)

	// ?swr=1 returns stale v1 immediately and refreshes v2 in background.
	rrStale := doReq(t, h, srv.Token, http.MethodGet, "/api/site/discover?swr=1", nil)
	if rrStale.Code != 200 {
		t.Fatalf("swr discover failed: %d", rrStale.Code)
	}
	var fStale discoveryFeed
	_ = json.Unmarshal(rrStale.Body.Bytes(), &fStale)
	if !fStale.Stale || len(fStale.Items) != 1 || fStale.Items[0].ID != "work_v1" {
		t.Fatalf("expected immediate stale v1 response, got stale=%v items=%+v", fStale.Stale, fStale.Items)
	}

	select {
	case <-refreshedCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for background SWR refresh")
	}
	// Wait briefly for KV write to finish after HTTP response.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		rrFresh := doReq(t, h, srv.Token, http.MethodGet, "/api/site/discover?swr=1", nil)
		var fFresh discoveryFeed
		_ = json.Unmarshal(rrFresh.Body.Bytes(), &fFresh)
		if !fFresh.Stale && len(fFresh.Items) == 1 && fFresh.Items[0].ID == "work_v2" {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("expected SWR background refresh to update discover cache to v2")
}

func TestGalleryPrewarmCachesUncachedAndSkipsCached(t *testing.T) {
	png := tinyPNG(t)
	var hits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/images/") {
			http.NotFound(w, r)
			return
		}
		hits.Add(1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(png)
	}))
	defer upstream.Close()

	srv, _ := setupTestServer(t, upstream.URL)
	h := srv.Handler()
	u1, _ := resolveRemoteMediaURL(srv, "/images/individual/FA/FA-001.webp", 480)
	u2, _ := resolveRemoteMediaURL(srv, "/images/individual/FA/FA-002.webp", 480)

	warmed := srv.prewarmGalleryThumbnails(context.Background(), []string{u1, u2}, 2)
	if warmed != 2 || hits.Load() != 2 {
		t.Fatalf("expected 2 warmed thumbnails and 2 hits, got warmed=%d hits=%d", warmed, hits.Load())
	}

	// Second prewarm pass must skip already-cached files completely.
	warmed2 := srv.prewarmGalleryThumbnails(context.Background(), []string{u1, u2}, 2)
	if warmed2 != 0 || hits.Load() != 2 {
		t.Fatalf("expected 0 warmed on second pass, got warmed=%d hits=%d", warmed2, hits.Load())
	}

	// Subsequent /files/remote request hits local disk cache directly without upstream I/O.
	rr := doReq(t, h, srv.Token, http.MethodGet, "/files/remote?url="+url.QueryEscape("/images/individual/FA/FA-001.webp")+"&w=480", nil)
	if rr.Code != 200 || rr.Header().Get("X-Handraw-Cache") != "hit" || hits.Load() != 2 {
		t.Fatalf("expected prewarmed cache hit, got code=%d cache=%q hits=%d", rr.Code, rr.Header().Get("X-Handraw-Cache"), hits.Load())
	}
}

func TestSiteClientUsesDedicatedMediaTransport(t *testing.T) {
	sc := site.New("0.6.40")
	if sc.HTTP == nil || sc.MediaHTTP == nil {
		t.Fatal("expected both HTTP and MediaHTTP clients initialized")
	}
	if sc.HTTP.Transport == sc.MediaHTTP.Transport {
		t.Fatal("MediaHTTP must use a dedicated transport separate from JSON API HTTP transport")
	}
}

func TestRemoteMediaRejectsNonMediaSitePath(t *testing.T) {
	var hits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			http.NotFound(w, r)
			return
		}
		hits.Add(1)
		http.Error(w, "should not be reached", http.StatusForbidden)
	}))
	defer upstream.Close()

	srv, _ := setupTestServer(t, upstream.URL)
	h := srv.Handler()
	for _, badTarget := range []string{
		"/?view=work&id=work_123",
		upstream.URL + "/?view=work&id=work_123",
		"https://handraw-style.com/forum/?id=topic_1",
	} {
		rr := doReq(t, h, srv.Token, http.MethodGet, "/files/remote?url="+url.QueryEscape(badTarget)+"&w=480", nil)
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for non-media site path %q, got %d %s", badTarget, rr.Code, rr.Body.String())
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("non-media site paths must never be proxied upstream, got %d hits", hits.Load())
	}
}

func TestPackImageFetcherCancelsQueuedZombieWaiters(t *testing.T) {
	f := newPackImageFetcher(1)
	f.queueTimeout = 5 * time.Second
	f.upstreamTimeout = 2 * time.Second

	blockerRelease := make(chan struct{})
	blockerEntered := make(chan struct{})

	// 1. Occupy the single concurrency slot with an active request.
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, _, _ = f.fetch(context.Background(), "blocker", func(fctx context.Context) ([]byte, string, error) {
			close(blockerEntered)
			<-blockerRelease
			return []byte("blocker"), "image/webp", nil
		})
	}()
	<-blockerEntered

	// 2. Queue 4 callers that all cancel before acquiring a slot (#520).
	var zombieHits atomic.Int32
	var zWG sync.WaitGroup
	for i := 0; i < 4; i++ {
		zWG.Add(1)
		key := fmt.Sprintf("zombie-%d", i)
		go func(k string) {
			defer zWG.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
			defer cancel()
			_, _, err := f.fetch(ctx, k, func(fctx context.Context) ([]byte, string, error) {
				zombieHits.Add(1)
				return []byte("zombie"), "image/webp", nil
			})
			if !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) {
				t.Errorf("%s expected canceled error, got %v", k, err)
			}
		}(key)
	}
	zWG.Wait()
	// Give queued goroutines a brief moment to drop out of waitCtx.Done().
	time.Sleep(30 * time.Millisecond)

	// 3. Release blocker and run a fresh live request — zombies must not run or starve it.
	close(blockerRelease)
	wg.Wait()

	data, _, err := f.fetch(context.Background(), "live", func(fctx context.Context) ([]byte, string, error) {
		return []byte("live-ok"), "image/webp", nil
	})
	if err != nil || string(data) != "live-ok" {
		t.Fatalf("expected live request to succeed cleanly, got data=%q err=%v", string(data), err)
	}
	if got := zombieHits.Load(); got != 0 {
		t.Fatalf("canceled queued requests must not invoke upstream fetch, got %d hits", got)
	}
}

func TestRemoteImageNegativeCacheStops404RetryAmplification(t *testing.T) {
	var hits atomic.Int32
	var authHits atomic.Int32
	png := tinyPNG(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/generated/deleted_work.png":
			hits.Add(1)
			http.NotFound(w, r)
		case "/generated/gone_work.png":
			hits.Add(1)
			http.Error(w, "gone", http.StatusGone)
		case "/generated/transient_502.png":
			hits.Add(1)
			http.Error(w, "bad gateway", http.StatusBadGateway)
		case "/generated/auth_gated.png":
			authHits.Add(1)
			if r.Header.Get("Authorization") == "" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(png)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	srv, _ := setupTestServer(t, upstream.URL)
	h := srv.Handler()

	// 1. 404 is negatively cached across &_r= retries so upstream is hit only once.
	for i := 0; i < 3; i++ {
		path := "/files/remote?url=" + url.QueryEscape("/generated/deleted_work.png") + "&w=480"
		if i > 0 {
			path += fmt.Sprintf("&_r=%d_%d", i, time.Now().UnixMilli())
		}
		rr := doReq(t, h, srv.Token, http.MethodGet, path, nil)
		if rr.Code != http.StatusNotFound {
			t.Fatalf("req %d expected 404, got %d", i, rr.Code)
		}
		if i == 0 && rr.Header().Get("X-Handraw-Cache") == "neg-hit" {
			t.Fatalf("first 404 must not be neg-hit")
		}
		if i > 0 && rr.Header().Get("X-Handraw-Cache") != "neg-hit" {
			t.Fatalf("retry %d expected X-Handraw-Cache=neg-hit, got %q", i, rr.Header().Get("X-Handraw-Cache"))
		}
	}
	if hits.Load() != 1 {
		t.Fatalf("expected exactly 1 upstream hit for 404 across 3 retries, got %d", hits.Load())
	}

	// 2. 410 Gone is also negatively cached.
	for i := 0; i < 2; i++ {
		rr := doReq(t, h, srv.Token, http.MethodGet, "/files/remote?url="+url.QueryEscape("/generated/gone_work.png")+"&w=480", nil)
		if rr.Code != http.StatusGone {
			t.Fatalf("expected 410, got %d", rr.Code)
		}
	}
	if hits.Load() != 2 {
		t.Fatalf("expected 410 to hit upstream once (total hits=2), got %d", hits.Load())
	}

	// 3. Transient 502 must NOT be negatively cached.
	for i := 0; i < 2; i++ {
		rr := doReq(t, h, srv.Token, http.MethodGet, "/files/remote?url="+url.QueryEscape("/generated/transient_502.png")+"&w=480", nil)
		if rr.Code != http.StatusBadGateway {
			t.Fatalf("expected 502, got %d", rr.Code)
		}
	}
	if hits.Load() < 4 {
		t.Fatalf("expected 502 not to be negatively cached (hits >= 4), got %d", hits.Load())
	}

	// 4. Auth state transition must not hit stale unauthenticated 404 negative cache.
	_ = secrets.Set(secrets.SiteToken, "")
	t.Cleanup(func() { _ = secrets.Set(secrets.SiteToken, "") })
	rrAnon := doReq(t, h, srv.Token, http.MethodGet, "/files/remote?url="+url.QueryEscape("/generated/auth_gated.png")+"&w=480", nil)
	if rrAnon.Code != http.StatusNotFound {
		t.Fatalf("expected anon 404, got %d", rrAnon.Code)
	}
	if err := secrets.Set(secrets.SiteToken, "fresh-session-token"); err != nil {
		t.Fatalf("set site token: %v", err)
	}
	rrAuthed := doReq(t, h, srv.Token, http.MethodGet, "/files/remote?url="+url.QueryEscape("/generated/auth_gated.png")+"&w=480", nil)
	if rrAuthed.Code != http.StatusOK {
		t.Fatalf("expected 200 after token login without hitting stale neg-cache, got %d", rrAuthed.Code)
	}
	if authHits.Load() != 2 {
		t.Fatalf("expected 2 upstream hits across anon->authed transition, got %d", authHits.Load())
	}
}
