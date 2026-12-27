package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/harnesses"
	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/settings"
)

func TestServeSQLiteSWRFreshStaleSingleflightAndOfflineFallback(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")

	var fetchCount atomic.Int32
	var payloadVer atomic.Int32
	payloadVer.Store(1)
	var failFetch atomic.Bool

	makeOpt := func(tokenFP string, freshTTL time.Duration, force bool) swrOptions {
		return swrOptions{
			Key:            "swr_unit_test_v1:" + tokenFP,
			SiteBase:       "https://example.test",
			TokenFP:        tokenFP,
			FreshTTL:       freshTTL,
			ForceRefresh:   force,
			AllowSWR:       true,
			EventName:      "unit_swr_updated",
			RefreshTimeout: 2 * time.Second,
			Fetch: func(ctx context.Context) (json.RawMessage, error) {
				fetchCount.Add(1)
				if failFetch.Load() {
					return nil, errors.New("network unreachable")
				}
				time.Sleep(25 * time.Millisecond)
				v := payloadVer.Load()
				return json.Marshal(map[string]any{"version": v})
			},
		}
	}

	// 1. Cold fetch populates L1 + SQLite L2.
	res1, err := srv.serveSQLiteSWR(context.Background(), makeOpt("fp_alice", time.Minute, false))
	if err != nil {
		t.Fatalf("cold fetch failed: %v", err)
	}
	if res1.Cached || res1.Stale || !strings.Contains(string(res1.Payload), `"version":1`) {
		t.Fatalf("unexpected cold result: %+v payload=%s", res1, string(res1.Payload))
	}
	if fetchCount.Load() != 1 {
		t.Fatalf("expected 1 fetch, got %d", fetchCount.Load())
	}

	// 2. Fresh hit serves from L1 without upstream call.
	res2, err := srv.serveSQLiteSWR(context.Background(), makeOpt("fp_alice", time.Minute, false))
	if err != nil || !res2.Cached || res2.Stale {
		t.Fatalf("expected fresh L1 cache hit, got res=%+v err=%v", res2, err)
	}
	if fetchCount.Load() != 1 {
		t.Fatalf("fresh hit must not re-fetch, got %d", fetchCount.Load())
	}

	// 3. Clearing L1 simulates restart: SQLite L2 still returns immediately.
	srv.swrMu.Lock()
	srv.swrMem = map[string]swrCacheEntry{}
	srv.swrMu.Unlock()

	res3, err := srv.serveSQLiteSWR(context.Background(), makeOpt("fp_alice", time.Minute, false))
	if err != nil || !res3.Cached || res3.Stale || !strings.Contains(string(res3.Payload), `"version":1`) {
		t.Fatalf("expected fresh SQLite L2 hit, got res=%+v payload=%s err=%v", res3, string(res3.Payload), err)
	}
	if fetchCount.Load() != 1 {
		t.Fatalf("L2 hit must not re-fetch, got %d", fetchCount.Load())
	}

	// 4. Account isolation: different tokenFP misses Alice's cache.
	resBob, err := srv.serveSQLiteSWR(context.Background(), makeOpt("fp_bob", time.Minute, false))
	if err != nil || resBob.Cached {
		t.Fatalf("expected Bob to miss Alice's cache, got res=%+v err=%v", resBob, err)
	}
	if fetchCount.Load() != 2 {
		t.Fatalf("expected 2 fetches after Bob cold miss, got %d", fetchCount.Load())
	}

	// 5. Stale SWR: expire Alice's entry, bump payload version to 2, fire 4 concurrent
	// requests -> all return stale v1 immediately and trigger exactly 1 background refresh + 1 SSE event.
	sub := make(chan []byte, 16)
	srv.events.mu.Lock()
	srv.events.subs[sub] = struct{}{}
	srv.events.mu.Unlock()
	defer func() {
		srv.events.mu.Lock()
		delete(srv.events.subs, sub)
		srv.events.mu.Unlock()
	}()

	srv.swrMu.Lock()
	ent := srv.swrMem["swr_unit_test_v1:fp_alice"]
	ent.FetchedAtMs = time.Now().Add(-10 * time.Minute).UnixMilli()
	srv.swrMem["swr_unit_test_v1:fp_alice"] = ent
	srv.swrMu.Unlock()
	_ = srv.DB.SetKV("swr_unit_test_v1:fp_alice", ent)

	payloadVer.Store(2)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, rErr := srv.serveSQLiteSWR(context.Background(), makeOpt("fp_alice", time.Minute, false))
			if rErr != nil || !r.Cached || !r.Stale || !strings.Contains(string(r.Payload), `"version":1`) {
				t.Errorf("concurrent SWR expected stale v1, got res=%+v payload=%s err=%v", r, string(r.Payload), rErr)
			}
		}()
	}
	wg.Wait()

	// Wait for background refresh SSE event.
	gotEvent := false
	deadline := time.After(2 * time.Second)
	for !gotEvent {
		select {
		case rawEvt := <-sub:
			if strings.Contains(string(rawEvt), `"type":"unit_swr_updated"`) {
				gotEvent = true
			}
		case <-deadline:
			t.Fatalf("timed out waiting for unit_swr_updated SSE event")
		}
	}
	if fetchCount.Load() != 3 {
		t.Fatalf("singleflight SWR should execute exactly 1 background fetch (total 3), got %d", fetchCount.Load())
	}
	resAfter, err := srv.serveSQLiteSWR(context.Background(), makeOpt("fp_alice", time.Minute, false))
	if err != nil || !resAfter.Cached || !strings.Contains(string(resAfter.Payload), `"version":2`) {
		t.Fatalf("expected updated cached v2 after SWR, got res=%+v payload=%s err=%v", resAfter, string(resAfter.Payload), err)
	}

	// 6. Offline fallback when AllowSWR=false and upstream fails.
	failFetch.Store(true)
	optOffline := makeOpt("fp_alice", time.Nanosecond, false)
	optOffline.AllowSWR = false
	resOff, err := srv.serveSQLiteSWR(context.Background(), optOffline)
	if err != nil || !resOff.Offline || !strings.Contains(string(resOff.Payload), `"version":2`) {
		t.Fatalf("expected offline fallback v2, got res=%+v payload=%s err=%v", resOff, string(resOff.Payload), err)
	}
}

func TestSiteModelsSWRReturnsInstantCachedAndHarnessesCacheWorks(t *testing.T) {
	var upstreamHits atomic.Int32
	var slowUpstream atomic.Bool
	siteSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/economy/public-models" {
			upstreamHits.Add(1)
			if slowUpstream.Load() {
				time.Sleep(300 * time.Millisecond)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"model":"gpt-image-2.6","label":"GPT Image 2.6","supportsFree":true}]`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer siteSrv.Close()

	srv, _ := setupTestServer(t, siteSrv.URL)

	// Seed legacy SQLite site_models_cache to simulate restarted client with warm DB.
	legacy := json.RawMessage(`[{"model":"legacy-cached-model","label":"Cached Model"}]`)
	if err := srv.DB.SetKV("site_models_cache", legacy); err != nil {
		t.Fatalf("SetKV failed: %v", err)
	}

	slowUpstream.Store(true)
	start := time.Now()
	raw := srv.fetchSiteModelsCached(context.Background())
	elapsed := time.Since(start)
	if elapsed > 120*time.Millisecond {
		t.Fatalf("stale site_models SWR blocked for %v; expected instant return from SQLite", elapsed)
	}
	if !strings.Contains(string(raw), "legacy-cached-model") {
		t.Fatalf("expected cached legacy model immediately, got %s", string(raw))
	}

	// Wait for background refresh to update cache to upstream model.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		got := srv.fetchSiteModelsCached(context.Background())
		if strings.Contains(string(got), "gpt-image-2.6") {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if got := srv.fetchSiteModelsCached(context.Background()); !strings.Contains(string(got), "gpt-image-2.6") {
		t.Fatalf("expected background SWR refresh to populate gpt-image-2.6, got %s", string(got))
	}
	if upstreamHits.Load() < 1 {
		t.Fatalf("expected upstream /api/models refresh hit, got %d", upstreamHits.Load())
	}

	// Harnesses Discover 60s snapshot cache + Rescan invalidation.
	t.Setenv("HANDRAW_HARNESS_TEST_ISOLATE", "1")
	harnesses.Rescan()
	st := settings.Get()
	first := harnesses.Discover(st.Harnesses)
	second := harnesses.Discover(st.Harnesses)
	if len(first) == 0 || len(first) != len(second) {
		t.Fatalf("unexpected harnesses.Discover lengths: first=%d second=%d", len(first), len(second))
	}
	// Mutating returned slice must not pollute cache.
	first[0].Name = "MUTATED_NAME"
	third := harnesses.Discover(st.Harnesses)
	if third[0].Name == "MUTATED_NAME" {
		t.Fatalf("harnesses.Discover cache must return cloned slices")
	}
	harnesses.InvalidateDiscoverCache()
}

func TestSiteHistoryCollectionsAndEarningsSQLiteSWR(t *testing.T) {
	var histHits, colHits, earnHits atomic.Int32
	siteSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/me/generations":
			n := histHits.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{"id": "gen-1", "status": "done", "imageUrl": "/img/h1.png", "version": n},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/studio/history/delete":
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/collections/feed":
			n := colHits.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{"id": "col-1", "imageUrl": "/img/c1.png", "version": n},
				},
				"total": 1,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/collections/toggle":
			_, _ = w.Write([]byte(`{"ok":true,"favorited":false}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/me/creator-earnings":
			n := earnHits.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"totalEarned": 100 + n,
			})
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not found"}`))
		}
	}))
	defer siteSrv.Close()

	srv, _ := setupTestServer(t, siteSrv.URL)
	if err := secrets.Set(secrets.SiteToken, "hwt_test_swr_account"); err != nil {
		t.Fatalf("secrets.Set failed: %v", err)
	}
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })

	// 1. Site History: first hit fetches, second hit serves from SQLite/L1 cache, DELETE invalidates.
	req := httptest.NewRequest(http.MethodGet, "/api/site/history", nil)
	if _, err := srv.siteHistory(httptest.NewRecorder(), req); err != nil {
		t.Fatalf("siteHistory 1 failed: %v", err)
	}
	// Simulate restart by clearing L1 memory.
	srv.swrMu.Lock()
	srv.swrMem = map[string]swrCacheEntry{}
	srv.swrMu.Unlock()
	res2, err := srv.siteHistory(httptest.NewRecorder(), req)
	if err != nil {
		t.Fatalf("siteHistory 2 failed: %v", err)
	}
	if histHits.Load() != 1 {
		t.Fatalf("expected siteHistory L2 cache hit (1 upstream call), got %d", histHits.Load())
	}
	if m, ok := res2.(map[string]any); !ok || m["cached"] != true {
		t.Fatalf("expected cached=true on second siteHistory call, got %#v", res2)
	}
	// Delete invalidates cache -> next call hits upstream.
	delReq := httptest.NewRequest(http.MethodDelete, "/api/site/history/gen-1", nil)
	delReq.SetPathValue("id", "gen-1")
	if _, err := srv.siteHistoryDelete(httptest.NewRecorder(), delReq); err != nil {
		t.Fatalf("siteHistoryDelete failed: %v", err)
	}
	if _, err := srv.siteHistory(httptest.NewRecorder(), req); err != nil {
		t.Fatalf("siteHistory 3 failed: %v", err)
	}
	if histHits.Load() != 2 {
		t.Fatalf("expected upstream refetch after delete invalidation, got %d", histHits.Load())
	}

	// 2. Site Collections: caches page 1 and invalidates on toggle.
	colReq := httptest.NewRequest(http.MethodGet, "/api/site/collections?bucket=all&limit=36&offset=0", nil)
	if _, err := srv.siteCollections(httptest.NewRecorder(), colReq); err != nil {
		t.Fatalf("siteCollections 1 failed: %v", err)
	}
	if _, err := srv.siteCollections(httptest.NewRecorder(), colReq); err != nil {
		t.Fatalf("siteCollections 2 failed: %v", err)
	}
	if colHits.Load() != 1 {
		t.Fatalf("expected 1 upstream siteCollections call, got %d", colHits.Load())
	}
	toggleReq := httptest.NewRequest(http.MethodPost, "/api/site/collections/toggle", strings.NewReader(`{"targetId":"col-1"}`))
	if _, err := srv.siteCollectionsToggle(httptest.NewRecorder(), toggleReq); err != nil {
		t.Fatalf("siteCollectionsToggle failed: %v", err)
	}
	if _, err := srv.siteCollections(httptest.NewRecorder(), colReq); err != nil {
		t.Fatalf("siteCollections 3 failed: %v", err)
	}
	if colHits.Load() != 2 {
		t.Fatalf("expected 2 upstream siteCollections calls after toggle invalidation, got %d", colHits.Load())
	}

	// 3. Creator Earnings: caches and supports ?refresh=1 force sync.
	earnReq := httptest.NewRequest(http.MethodGet, "/api/site/creator-earnings", nil)
	if _, err := srv.siteCreatorEarnings(httptest.NewRecorder(), earnReq); err != nil {
		t.Fatalf("siteCreatorEarnings 1 failed: %v", err)
	}
	if _, err := srv.siteCreatorEarnings(httptest.NewRecorder(), earnReq); err != nil {
		t.Fatalf("siteCreatorEarnings 2 failed: %v", err)
	}
	if earnHits.Load() != 1 {
		t.Fatalf("expected 1 upstream creator-earnings call, got %d", earnHits.Load())
	}
	earnRefreshReq := httptest.NewRequest(http.MethodGet, "/api/site/creator-earnings?refresh=1", nil)
	if _, err := srv.siteCreatorEarnings(httptest.NewRecorder(), earnRefreshReq); err != nil {
		t.Fatalf("siteCreatorEarnings refresh failed: %v", err)
	}
	if earnHits.Load() != 2 {
		t.Fatalf("expected 2 upstream creator-earnings calls after refresh=1, got %d", earnHits.Load())
	}
}

func TestStartContentPrewarmTieredPipeline(t *testing.T) {
	var modelsHits, worksHits, bootHits, catalogHits, windvaneHits, plazaHits, histHits, colHits, earnHits atomic.Int32
	siteSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/economy/public-models":
			modelsHits.Add(1)
			_, _ = w.Write([]byte(`[{"model":"gpt-image-2.6","label":"GPT Image 2.6"}]`))
		case "/api/works/feed":
			worksHits.Add(1)
			_, _ = w.Write([]byte(`{"items":[{"id":"w1","title":"Work 1","image":"/img/w1.png"}]}`))
		case "/api/boot":
			bootHits.Add(1)
			_, _ = w.Write([]byte(`{"topics":[],"works":[],"inspirations":[]}`))
		case "/data/catalog.json":
			catalogHits.Add(1)
			_, _ = w.Write([]byte(`{"resources":[]}`))
		case "/api/forum/topics":
			windvaneHits.Add(1)
			_, _ = w.Write([]byte(`{"items":[{"id":"t1","title":"[2026-12-10] 1-行业速览","summary":"要点"}]}`))
		case "/api/inspirations/feed":
			plazaHits.Add(1)
			_, _ = w.Write([]byte(`{"items":[{"id":"i1","title":"Insp 1","imageUrl":"/img/i1.png"}],"total":1}`))
		case "/api/v1/me/generations":
			histHits.Add(1)
			_, _ = w.Write([]byte(`{"items":[{"id":"g1","status":"done","imageUrl":"/img/g1.png"}]}`))
		case "/api/collections/feed":
			colHits.Add(1)
			_, _ = w.Write([]byte(`{"items":[{"id":"c1","imageUrl":"/img/c1.png"}],"total":1}`))
		case "/api/me/creator-earnings":
			earnHits.Add(1)
			_, _ = w.Write([]byte(`{"totalEarned":42}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer siteSrv.Close()

	t.Setenv("HANDRAW_HARNESS_TEST_ISOLATE", "1")
	srv, _ := setupTestServer(t, siteSrv.URL)
	if err := secrets.Set(secrets.SiteToken, "hwt_test_prewarm_pipeline"); err != nil {
		t.Fatalf("secrets.Set failed: %v", err)
	}
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })

	// Speed up stage delays for deterministic unit testing.
	orig1, orig2, orig3 := prewarmStage1Delay, prewarmStage2Delay, prewarmStage3Delay
	prewarmStage1Delay = 5 * time.Millisecond
	prewarmStage2Delay = 15 * time.Millisecond
	prewarmStage3Delay = 25 * time.Millisecond
	t.Cleanup(func() {
		prewarmStage1Delay, prewarmStage2Delay, prewarmStage3Delay = orig1, orig2, orig3
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv.StartContentPrewarm(ctx)

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if modelsHits.Load() > 0 &&
			worksHits.Load() > 0 &&
			windvaneHits.Load() > 0 &&
			plazaHits.Load() > 0 &&
			histHits.Load() > 0 &&
			colHits.Load() > 0 &&
			earnHits.Load() > 0 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if modelsHits.Load() == 0 || worksHits.Load() == 0 || windvaneHits.Load() == 0 || plazaHits.Load() == 0 || histHits.Load() == 0 || colHits.Load() == 0 || earnHits.Load() == 0 {
		t.Fatalf("prewarm did not warm expected endpoints: models=%d works=%d boot=%d catalog=%d windvane=%d plaza=%d hist=%d col=%d earn=%d",
			modelsHits.Load(), worksHits.Load(), bootHits.Load(), catalogHits.Load(), windvaneHits.Load(), plazaHits.Load(), histHits.Load(), colHits.Load(), earnHits.Load())
	}

	// Verify top remote thumbnails are collected from Discover + Plaza + History + Collections.
	thumbs := srv.collectContentPrewarmImageURLs(12)
	joined := strings.Join(thumbs, ",")
	for _, want := range []string{"/img/w1.png", "/img/i1.png", "/img/g1.png", "/img/c1.png"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected collected prewarm thumbnails to include %s, got %v", want, thumbs)
		}
	}
}

func TestPrewarmLocalSnapshots(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")

	// Seed persisted community catalog locally to verify zero-network alias warmup.
	base := srv.Site.Base()
	fp := srv.Site.TokenFingerprint()
	if err := srv.DB.SetKV(communityCatalogKVPrefix+base+":"+fp, communityCatalogSnapshot{}); err != nil {
		t.Fatalf("SetKV failed: %v", err)
	}

	// Should complete quickly with zero remote network calls and warm briefing + pack caches.
	srv.prewarmLocalSnapshots(context.Background())

	// Radar service is initialized and snapshotted cleanly.
	if srv.ViralRadar == nil {
		t.Fatalf("expected prewarmLocalSnapshots to initialize and snapshot ViralRadar")
	}

	// Canceled context short-circuits without error or panic.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	srv.prewarmLocalSnapshots(cctx)
}
