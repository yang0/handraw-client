package server

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/web"
)

func TestUnifiedAuthGateZeroLeakAndBootSnapshot(t *testing.T) {
	var siteHits atomic.Int32
	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		siteHits.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "token expired"})
	}))
	defer mockSite.Close()

	srv, _ := setupTestServer(t, mockSite.URL)
	_ = secrets.Delete(secrets.SiteToken)
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })
	h := srv.Handler()

	// 1. /api/boot exposes loggedIn=false, authOnboarded=false, siteBase immediately.
	rrBoot := doReq(t, h, srv.Token, http.MethodGet, "/api/boot", nil)
	if rrBoot.Code != http.StatusOK {
		t.Fatalf("GET /api/boot status=%d body=%s", rrBoot.Code, rrBoot.Body.String())
	}
	var boot map[string]any
	if err := json.Unmarshal(rrBoot.Body.Bytes(), &boot); err != nil {
		t.Fatalf("decode boot: %v", err)
	}
	if boot["loggedIn"] != false || boot["authOnboarded"] != false {
		t.Fatalf("unexpected boot auth snapshot: %+v", boot)
	}

	// 2. Signed-out calls to auth-required business routes NEVER hit the remote site.
	siteHits.Store(0)
	unauthCalls := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodPost, "/api/generate", map[string]any{"modelRef": "site:gpt-image-2.6", "items": []map[string]any{{"theme": "test"}}}},
		{http.MethodPost, "/api/resources/community/CS-001/unlock", map[string]any{}},
		{http.MethodPost, "/api/account/checkin", map[string]any{}},
		{http.MethodPost, "/api/mine/suggest-name", map[string]any{"description": "水墨手绘", "modelRef": "site:text"}},
		{http.MethodPost, "/api/host/models/chat", map[string]any{"messages": []map[string]any{{"role": "user", "content": "hi"}}}},
	}
	for _, tc := range unauthCalls {
		rr := doReq(t, h, srv.Token, tc.method, tc.path, tc.body)
		if rr.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s expected 401, got %d %s", tc.method, tc.path, rr.Code, rr.Body.String())
		}
		var payload map[string]any
		_ = json.Unmarshal(rr.Body.Bytes(), &payload)
		if payload["code"] != "login_required" {
			t.Fatalf("%s %s expected code=login_required, got %+v", tc.method, tc.path, payload)
		}
	}
	if siteHits.Load() != 0 {
		t.Fatalf("signed-out business calls leaked %d HTTP requests to remote server; want 0", siteHits.Load())
	}

	// 3. PATCH /api/settings persists authOnboarded=true and reflects in /api/boot.
	rrPatch := doReq(t, h, srv.Token, http.MethodPatch, "/api/settings", map[string]any{"authOnboarded": true})
	if rrPatch.Code != http.StatusOK {
		t.Fatalf("PATCH /api/settings failed: %d %s", rrPatch.Code, rrPatch.Body.String())
	}
	rrBoot2 := doReq(t, h, srv.Token, http.MethodGet, "/api/boot", nil)
	var boot2 map[string]any
	_ = json.Unmarshal(rrBoot2.Body.Bytes(), &boot2)
	if boot2["authOnboarded"] != true {
		t.Fatalf("expected authOnboarded=true after patch, got %+v", boot2)
	}

	// 4. Stale/revoked token returning 401 from remote server self-heals by deleting local token
	// and normalizing code=login_required so subsequent calls make zero remote hits.
	if err := secrets.Set(secrets.SiteToken, "hwt_stale_revoked_token"); err != nil {
		t.Fatal(err)
	}
	siteHits.Store(0)
	rrStale := doReq(t, h, srv.Token, http.MethodPost, "/api/account/checkin", map[string]any{})
	if rrStale.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on stale token, got %d %s", rrStale.Code, rrStale.Body.String())
	}
	var stalePayload map[string]any
	_ = json.Unmarshal(rrStale.Body.Bytes(), &stalePayload)
	if stalePayload["code"] != "login_required" {
		t.Fatalf("expected stale token 401 to normalize code=login_required, got %+v", stalePayload)
	}
	if secrets.Has(secrets.SiteToken) {
		t.Fatal("expected stale token to be cleared after 401")
	}
	hitsAfterFirst := siteHits.Load()
	rrAfter := doReq(t, h, srv.Token, http.MethodPost, "/api/account/checkin", map[string]any{})
	if rrAfter.Code != http.StatusUnauthorized || siteHits.Load() != hitsAfterFirst {
		t.Fatalf("subsequent call after token self-heal must not hit remote site (hits before=%d after=%d)", hitsAfterFirst, siteHits.Load())
	}
}

// TestAuthWelcomeGateUIAndRoutes verifies that unauthenticated launch guides users
// into the editorial split-card login modal with register + forgot-password routes
// and embedded welcome hero artwork (#416).
func TestAuthWelcomeGateUIAndRoutes(t *testing.T) {
	heroBytes, err := fs.ReadFile(web.FS, "img/welcome-hero.webp")
	if err != nil {
		t.Fatalf("expected embedded web/img/welcome-hero.webp: %v", err)
	}
	if len(heroBytes) < 10*1024 {
		t.Fatalf("welcome-hero.webp looks unexpectedly tiny: %d bytes", len(heroBytes))
	}

	appRaw, err := fs.ReadFile(web.FS, "js/app.js")
	if err != nil {
		t.Fatalf("read web/js/app.js: %v", err)
	}
	appSrc := string(appRaw)
	if !strings.Contains(appSrc, "if (!showedPrivacyGate && !isLoggedIn()) {\n    await openAuthPromptModal({") &&
		!strings.Contains(appSrc, "if (!showedPrivacyGate && !isLoggedIn()) {\r\n    await openAuthPromptModal({") {
		t.Fatalf("web/js/app.js must guide unauthenticated users to openAuthPromptModal on startup")
	}

	gateRaw, err := fs.ReadFile(web.FS, "js/auth-gate.js")
	if err != nil {
		t.Fatalf("read web/js/auth-gate.js: %v", err)
	}
	gateSrc := string(gateRaw)
	for _, want := range []string{
		"/?view=auth&tab=register",
		"/?view=recovery",
		"auth-gate-forgot",
		"auth-gate-register",
		"auth-gate-login",
		"./img/welcome-hero.webp",
	} {
		if !strings.Contains(gateSrc, want) {
			t.Errorf("web/js/auth-gate.js missing expected auth welcome token %q", want)
		}
	}
}
