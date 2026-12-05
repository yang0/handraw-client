package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/yang0/handraw-client/internal/harnesses"
	"github.com/yang0/handraw-client/internal/settings"
)

func TestRemoteMediaRetryAndCircuitBreaker(t *testing.T) {
	var hits atomic.Int32
	var failAlways atomic.Bool
	siteSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		if failAlways.Load() || n == 1 {
			http.Error(w, "upstream error", http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte{
			0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
			0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
			0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
			0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4,
			0x89, 0x00, 0x00, 0x00, 0x0a, 0x49, 0x44, 0x41,
			0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00,
			0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00,
			0x00, 0x00, 0x00, 0x49, 0x45, 0x4e, 0x44, 0xae,
			0x42, 0x60, 0x82,
		})
	}))
	defer siteSrv.Close()

	srv, _ := setupTestServer(t, siteSrv.URL)
	h := srv.Handler()

	// 1. Single transient 502 recovers automatically via retry -> HTTP 200.
	rr1 := doReq(t, h, srv.Token, http.MethodGet, "/files/remote?url="+url.QueryEscape("/uploads/transient_311.png")+"&w=480", nil)
	if rr1.Code != 200 {
		t.Fatalf("expected transient failure to recover to 200, got %d", rr1.Code)
	}
	if hits.Load() != 2 {
		t.Fatalf("expected 2 hits (1 fail + 1 retry), got %d", hits.Load())
	}

	// 2. 4 consecutive failures trip per-host circuit breaker -> 5th request fast-fails with 503 + X-Handraw-Circuit: open.
	failAlways.Store(true)
	for i := 0; i < remoteBreakerThreshold; i++ {
		u := "/uploads/fail_311_" + string(rune('a'+i)) + ".png"
		rr := doReq(t, h, srv.Token, http.MethodGet, "/files/remote?url="+url.QueryEscape(u)+"&w=480", nil)
		if rr.Code != http.StatusBadGateway {
			t.Fatalf("failure %d expected 502, got %d", i, rr.Code)
		}
	}
	hitsBeforeOpen := hits.Load()
	rrOpen := doReq(t, h, srv.Token, http.MethodGet, "/files/remote?url="+url.QueryEscape("/uploads/fail_311_open.png")+"&w=480", nil)
	if rrOpen.Code != http.StatusServiceUnavailable || rrOpen.Header().Get("X-Handraw-Circuit") != "open" {
		t.Fatalf("expected 503 with X-Handraw-Circuit=open, got code=%d hdr=%q", rrOpen.Code, rrOpen.Header().Get("X-Handraw-Circuit"))
	}
	if hits.Load() != hitsBeforeOpen {
		t.Fatalf("open circuit must not hit upstream (before=%d after=%d)", hitsBeforeOpen, hits.Load())
	}
}

func TestFileVaultAssetStripsFragmentQueryAndPipeSize(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	vaultDir := t.TempDir()
	mediaDir := filepath.Join(vaultDir, "media")
	if err := os.MkdirAll(mediaDir, 0o755); err != nil {
		t.Fatalf("mkdir media: %v", err)
	}
	pngBytes := []byte{
		0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
		0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4,
		0x89, 0x00, 0x00, 0x00, 0x0a, 0x49, 0x44, 0x41,
		0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00,
		0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00,
		0x00, 0x00, 0x00, 0x49, 0x45, 0x4e, 0x44, 0xae,
		0x42, 0x60, 0x82,
	}
	if err := os.WriteFile(filepath.Join(mediaDir, "pic.png"), pngBytes, 0o644); err != nil {
		t.Fatalf("write pic.png: %v", err)
	}
	_, _ = settings.Update(func(st *settings.Settings) error {
		st.ArticleVaultDir = vaultDir
		return nil
	})
	h := srv.Handler()
	for _, rawPath := range []string{
		"media/pic.png#center",
		"media/pic.png|300",
		"/media/pic.png?v=2",
	} {
		rr := doReq(t, h, srv.Token, http.MethodGet, "/files/vault-asset?path="+url.QueryEscape(rawPath), nil)
		if rr.Code != 200 {
			t.Fatalf("GET /files/vault-asset?path=%s expected 200, got %d", rawPath, rr.Code)
		}
	}
}

func TestHarnessCLIErrorMapsToHTTP429(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	wrapped := srv.h(func(w http.ResponseWriter, r *http.Request) (any, error) {
		return nil, &harnesses.CLIError{Status: 429, Code: "rate_limited", Message: "CodeBuddy CLI 触发频率限制"}
	})
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/studio/chat-plan", nil)
	wrapped.ServeHTTP(rr, req)
	if rr.Code != 429 {
		t.Fatalf("expected HTTP 429 for harness CLI rate limit, got %d %s", rr.Code, rr.Body.String())
	}
}
