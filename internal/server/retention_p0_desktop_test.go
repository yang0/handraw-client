package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/secrets"
)

type mockNotifyHost struct {
	nopHost
	mu     sync.Mutex
	events [][2]string
	ch     chan [2]string
}

func newMockNotifyHost() *mockNotifyHost {
	return &mockNotifyHost{ch: make(chan [2]string, 8)}
}

func (m *mockNotifyHost) Notify(title, message string) error {
	m.mu.Lock()
	m.events = append(m.events, [2]string{title, message})
	m.mu.Unlock()
	select {
	case m.ch <- [2]string{title, message}:
	default:
	}
	return nil
}

func (m *mockNotifyHost) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.events)
}

type fakeNetTimeoutErr struct{}

func (fakeNetTimeoutErr) Error() string   { return "i/o timeout" }
func (fakeNetTimeoutErr) Timeout() bool   { return true }
func (fakeNetTimeoutErr) Temporary() bool { return true }

// TestExpiringQuotaTrayToastDedupedPerCSTDay verifies #950:
// - fires OS tray toast once when soonestExpiringGrant has remaining >= 10 and hoursLeft <= 72
// - deduplicates in SQLite kv to at most once per CST day
// - fires again on the next CST day
// - skips when remaining < 10 or hoursLeft > 72
func TestExpiringQuotaTrayToastDedupedPerCSTDay(t *testing.T) {
	var ecoPayload atomic.Value
	ecoPayload.Store(`{
		"cash": {"balanceCents": 0},
		"points": 12,
		"freeQuota": [{"resolution": "1K", "remaining": 50, "total": 60}],
		"freeGeneration": {
			"soonestExpiringGrant": {"remaining": 48, "expiresAt": "2026-12-26T12:00:00Z", "hoursLeft": 48, "daysLeft": 2},
			"dailyCheckinRemaining": 2,
			"dailyCheckinExpiresAt": "2026-12-24T16:00:00Z"
		},
		"checkin": {"checkedInToday": false, "units": 1, "checkinRewardFree1k": 2, "checkinStreak": 3}
	}`)

	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/economy" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(ecoPayload.Load().(string)))
			return
		}
		http.NotFound(w, r)
	}))
	defer mockSite.Close()

	srv, _ := setupTestServer(t, mockSite.URL)
	nh := newMockNotifyHost()
	srv.Host = nh
	curNow := time.Date(2026, 12, 24, 10, 0, 0, 0, cstZone)
	srv.nowFn = func() time.Time { return curNow }

	t.Setenv("HANDRAW_SECRETS", "memory")
	_ = secrets.Set(secrets.SiteToken, "hwt_toast_test")
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })

	h := srv.Handler()

	// 1. First balance fetch on 2026-12-24 CST triggers 1 toast.
	rr1 := doReq(t, h, srv.Token, http.MethodGet, "/api/account/balance", nil)
	if rr1.Code != http.StatusOK {
		t.Fatalf("balance 1 failed: %d %s", rr1.Code, rr1.Body.String())
	}
	select {
	case ev := <-nh.ch:
		if !strings.Contains(ev[0], "即将到期") || !strings.Contains(ev[1], "48") {
			t.Fatalf("unexpected toast payload: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expected expiring-quota OS tray toast on first balance fetch")
	}

	// Verify SQLite kv recorded today's CST date.
	kvKey := "expiring_quota_toast_day:" + srv.Site.TokenFingerprint()
	var savedDay string
	if err := srv.DB.GetKV(kvKey, &savedDay); err != nil || savedDay != "2026-12-24" {
		t.Fatalf("expected kv %q=2026-12-24, got %q err=%v", kvKey, savedDay, err)
	}

	// 2. Second balance fetch on the same CST day must NOT re-fire toast.
	rr2 := doReq(t, h, srv.Token, http.MethodGet, "/api/account/balance", nil)
	if rr2.Code != http.StatusOK {
		t.Fatalf("balance 2 failed: %d", rr2.Code)
	}
	time.Sleep(50 * time.Millisecond)
	if got := nh.count(); got != 1 {
		t.Fatalf("expected toast deduped to 1 per CST day, got %d", got)
	}

	// 3. Next CST day with <= 24h left fires urgent hour-based toast.
	curNow = time.Date(2026, 12, 25, 9, 0, 0, 0, cstZone)
	ecoPayload.Store(`{
		"freeGeneration": {
			"soonestExpiringGrant": {"remaining": 22, "expiresAt": "2026-12-26T00:00:00Z", "hoursLeft": 15, "daysLeft": 1}
		}
	}`)
	rr3 := doReq(t, h, srv.Token, http.MethodGet, "/api/account/balance", nil)
	if rr3.Code != http.StatusOK {
		t.Fatalf("balance 3 failed: %d", rr3.Code)
	}
	select {
	case ev := <-nh.ch:
		if !strings.Contains(ev[1], "22") || !strings.Contains(ev[1], "15 小时") {
			t.Fatalf("expected 24h urgent toast wording, got %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expected toast on next CST day")
	}

	// 4. Next day with remaining < 10 or hoursLeft > 72 must NOT fire.
	curNow = time.Date(2026, 12, 26, 9, 0, 0, 0, cstZone)
	ecoPayload.Store(`{
		"freeGeneration": {
			"soonestExpiringGrant": {"remaining": 9, "hoursLeft": 12, "daysLeft": 1}
		}
	}`)
	_ = doReq(t, h, srv.Token, http.MethodGet, "/api/account/balance", nil)
	ecoPayload.Store(`{
		"freeGeneration": {
			"soonestExpiringGrant": {"remaining": 50, "hoursLeft": 120, "daysLeft": 5}
		}
	}`)
	_ = doReq(t, h, srv.Token, http.MethodGet, "/api/account/balance", nil)
	time.Sleep(50 * time.Millisecond)
	if got := nh.count(); got != 2 {
		t.Fatalf("expected no toast for remaining<10 or hoursLeft>72, got count=%d", got)
	}
}

// TestFileRemoteResizedFallbackMIMEAndTimeoutClassification verifies #952 fixes
// for /files/remote 502 media_proxy_err:
//  1. Upstream 502 on ?w=480 thumbnail resizer falls back once to unresized URL.
//  2. Non-image HTML on ?w=480 falls back; persistent non-image sets X-Handraw-Upstream-Status=non-image.
//  3. AVIF and SVG payloads without image/* Content-Type are accepted cleanly.
//  4. net.Error timeouts do not trip the host-wide circuit breaker.
//  5. Mid-body EOF reset during site.Client.Fetch is retried cleanly.
func TestFileRemoteResizedFallbackMIMEAndTimeoutClassification(t *testing.T) {
	pngBytes := tinyPNG(t)
	avifBytes := append([]byte{0x00, 0x00, 0x00, 0x1c}, []byte("ftypavif0000mif1")...)
	svgBytes := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="4" height="4"></svg>`)

	var midResetAttempts atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/uploads/resizer_502.png":
			if r.URL.Query().Get("w") != "" {
				http.Error(w, "resizer failed", http.StatusBadGateway)
				return
			}
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		case "/uploads/html_error.png":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<html><body>502 Bad Gateway</body></html>"))
		case "/uploads/modern.avif":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(avifBytes)
		case "/uploads/vector.svg":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write(svgBytes)
		case "/uploads/mid_reset.png":
			if midResetAttempts.Add(1) == 1 {
				// Advertise larger Content-Length and abruptly close connection mid-body to trigger io.ErrUnexpectedEOF.
				w.Header().Set("Content-Type", "image/png")
				w.Header().Set("Content-Length", "4096")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(pngBytes[:8])
				if hj, ok := w.(http.Hijacker); ok {
					if conn, _, err := hj.Hijack(); err == nil {
						_ = conn.Close()
						return
					}
				}
				return
			}
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	srv, _ := setupTestServer(t, upstream.URL)
	h := srv.Handler()

	// 1. ?w=480 502 recovers cleanly via unresized fallback.
	rr1 := doReq(t, h, srv.Token, http.MethodGet, "/files/remote?url="+url.QueryEscape("/uploads/resizer_502.png")+"&w=480", nil)
	if rr1.Code != http.StatusOK {
		t.Fatalf("expected 200 via unresized fallback, got %d %s", rr1.Code, rr1.Body.String())
	}

	// 2. Persistent non-image HTML returns 502 with sanitized X-Handraw-Upstream-Status=non-image.
	rr2 := doReq(t, h, srv.Token, http.MethodGet, "/files/remote?url="+url.QueryEscape("/uploads/html_error.png")+"&w=480", nil)
	if rr2.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 for non-image HTML, got %d", rr2.Code)
	}
	if got := rr2.Header().Get("X-Handraw-Upstream-Status"); got != "non-image" {
		t.Fatalf("expected X-Handraw-Upstream-Status=non-image, got %q", got)
	}

	// 3. AVIF & SVG without image/* header are detected and served 200.
	rrAvif := doReq(t, h, srv.Token, http.MethodGet, "/files/remote?url="+url.QueryEscape("/uploads/modern.avif")+"&w=480", nil)
	if rrAvif.Code != http.StatusOK || rrAvif.Header().Get("Content-Type") != "image/avif" {
		t.Fatalf("expected AVIF 200 image/avif, got %d ct=%q", rrAvif.Code, rrAvif.Header().Get("Content-Type"))
	}
	rrSvg := doReq(t, h, srv.Token, http.MethodGet, "/files/remote?url="+url.QueryEscape("/uploads/vector.svg")+"&w=480", nil)
	if rrSvg.Code != http.StatusOK || rrSvg.Header().Get("Content-Type") != "image/svg+xml" {
		t.Fatalf("expected SVG 200 image/svg+xml, got %d ct=%q", rrSvg.Code, rrSvg.Header().Get("Content-Type"))
	}

	// 4. net.Error timeout must NOT trip remote breaker and must classify as timeout.
	if shouldTripRemoteBreaker(fakeNetTimeoutErr{}) {
		t.Fatal("net.Error timeout must not trip remote circuit breaker")
	}
	if !isRemoteTimeoutErr(fakeNetTimeoutErr{}) {
		t.Fatal("isRemoteTimeoutErr must detect net.Error timeout")
	}

	// 5. Mid-body unexpected EOF during Fetch retries cleanly and returns 200.
	data, _, err := srv.Site.Fetch(context.Background(), "/uploads/mid_reset.png")
	if err != nil {
		t.Fatalf("expected Fetch to retry mid-body EOF reset and succeed, got err=%v", err)
	}
	if len(data) != len(pngBytes) {
		t.Fatalf("expected full png bytes (%d), got %d", len(pngBytes), len(data))
	}
	if midResetAttempts.Load() < 2 {
		t.Fatalf("expected >= 2 attempts on mid-body EOF, got %d", midResetAttempts.Load())
	}
	_ = json.Valid
	_ = io.EOF
}
