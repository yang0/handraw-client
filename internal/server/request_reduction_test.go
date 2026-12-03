package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/secrets"
)

func TestSyncResourcesDeduplicatesAuthMeAcrossSubSyncs(t *testing.T) {
	var meHits atomic.Int32
	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/auth/me":
			meHits.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"username": "tester", "displayName": "Tester"})
		case "/api/v1/me/resources", "/api/v1/me/recipes", "/api/studio/asset-categories", "/api/library/assets":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockSite.Close()

	srv, _ := setupTestServer(t, mockSite.URL)
	if err := secrets.Set(secrets.SiteToken, "hwt_dedup_me"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })

	if _, err := srv.syncResourcesInternal(context.Background()); err != nil {
		t.Fatalf("syncResourcesInternal failed: %v", err)
	}
	if got := meHits.Load(); got != 1 {
		t.Fatalf("expected exactly 1 /api/auth/me call across resources+recipes+assets sync, got %d", got)
	}

	// Second sync within 5m reuses cached /api/auth/me (still 1 hit total).
	if _, err := srv.syncResourcesInternal(context.Background()); err != nil {
		t.Fatalf("second syncResourcesInternal failed: %v", err)
	}
	if got := meHits.Load(); got != 1 {
		t.Fatalf("expected second sync within TTL to reuse cached /api/auth/me, got %d hits", got)
	}
}

func TestAccountAndBalanceCachedQueryAndInvalidation(t *testing.T) {
	var meHits atomic.Int32
	var ecoHits atomic.Int32
	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/auth/me":
			n := meHits.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"username": "u1", "displayName": "User", "rev": n})
		case "/api/economy":
			n := ecoHits.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "points": 100 + n})
		case "/api/wallet/checkin":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "awarded": 1})
		case "/api/auth/tokens":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockSite.Close()

	srv, _ := setupTestServer(t, mockSite.URL)
	if err := secrets.Set(secrets.SiteToken, "hwt_cache_test"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })
	h := srv.Handler()

	// Two consecutive ?cached=1 calls hit upstream only once each.
	for i := 0; i < 2; i++ {
		if rr := doReq(t, h, srv.Token, "GET", "/api/account?cached=1", nil); rr.Code != 200 {
			t.Fatalf("account cached HTTP %d", rr.Code)
		}
		if rr := doReq(t, h, srv.Token, "GET", "/api/account/balance?cached=1", nil); rr.Code != 200 {
			t.Fatalf("balance cached HTTP %d", rr.Code)
		}
	}
	if meHits.Load() != 1 || ecoHits.Load() != 1 {
		t.Fatalf("expected cached=1 hits [1,1], got me=%d eco=%d", meHits.Load(), ecoHits.Load())
	}

	// Check-in invalidates balance cache so the next cached=1 balance fetches fresh data.
	if rr := doReq(t, h, srv.Token, "POST", "/api/account/checkin", map[string]any{}); rr.Code != 200 {
		t.Fatalf("checkin HTTP %d: %s", rr.Code, rr.Body.String())
	}
	if rr := doReq(t, h, srv.Token, "GET", "/api/account/balance?cached=1", nil); rr.Code != 200 {
		t.Fatalf("balance after checkin HTTP %d", rr.Code)
	}
	if ecoHits.Load() != 2 {
		t.Fatalf("expected checkin to invalidate economy cache (ecoHits=2), got %d", ecoHits.Load())
	}
}

func TestShouldRunBackgroundSyncIdleAndJitter(t *testing.T) {
	base := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

	// Jitter stays within [24m, 36m]
	for _, seed := range []string{"tok-a", "tok-b", "tok-c", "0123456789abcdef"} {
		iv := jitteredBgSyncInterval(seed)
		if iv < 24*time.Minute || iv > 36*time.Minute {
			t.Fatalf("jittered interval out of range for %q: %v", seed, iv)
		}
	}

	// Active user: does not run at 10m, runs at 30m
	if shouldRunBackgroundSync(base.Add(10*time.Minute), base, base.Add(9*time.Minute), false, 30*time.Minute) {
		t.Fatalf("should not run active sync at 10m")
	}
	if !shouldRunBackgroundSync(base.Add(30*time.Minute), base, base.Add(28*time.Minute), false, 30*time.Minute) {
		t.Fatalf("expected active sync at 30m")
	}

	// Idle user (>=15m inactive, no dirty docs): skips 30m & 1h, runs at 2h
	if shouldRunBackgroundSync(base.Add(45*time.Minute), base, base.Add(5*time.Minute), false, 30*time.Minute) {
		t.Fatalf("expected idle client to skip sync at 45m")
	}
	if !shouldRunBackgroundSync(base.Add(2*time.Hour), base, base.Add(5*time.Minute), false, 30*time.Minute) {
		t.Fatalf("expected idle client keep-fresh sync at 2h")
	}

	// Dirty local docs push promptly after 5m even when idle
	if !shouldRunBackgroundSync(base.Add(6*time.Minute), base, base.Add(0), true, 30*time.Minute) {
		t.Fatalf("expected dirty docs to trigger sync after 5m")
	}
}
