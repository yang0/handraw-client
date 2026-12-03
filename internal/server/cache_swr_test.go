package server

import (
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
)

func TestRemoteImageStaleWhileRevalidateAndImmutableHeaders(t *testing.T) {
	var hits atomic.Int32
	img1 := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 1, 2, 3, 4}
	img2 := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 5, 6, 7, 8}

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/images/") {
			http.NotFound(w, r)
			return
		}
		n := hits.Add(1)
		w.Header().Set("Content-Type", "image/png")
		if n == 1 {
			_, _ = w.Write(img1)
		} else {
			_, _ = w.Write(img2)
		}
	}))
	defer upstream.Close()

	srv, _ := setupTestServer(t, upstream.URL)
	h := srv.Handler()
	reqPath := "/files/remote?url=" + url.QueryEscape("/images/individual/FA/FA-001.png") + "&w=480"

	// 1. Cold miss fetches once and sets immutable long-lived Cache-Control.
	rr1 := doReq(t, h, srv.Token, http.MethodGet, reqPath, nil)
	if rr1.Code != http.StatusOK {
		t.Fatalf("cold miss status=%d body=%s", rr1.Code, rr1.Body.String())
	}
	if !strings.Contains(rr1.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("expected immutable Cache-Control on static remote image, got %q", rr1.Header().Get("Cache-Control"))
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 upstream hit, got %d", hits.Load())
	}

	// 2. Warm disk hit returns immediately without touching upstream.
	rr2 := doReq(t, h, srv.Token, http.MethodGet, reqPath, nil)
	if rr2.Code != http.StatusOK || rr2.Header().Get("X-Handraw-Cache") != "hit" {
		t.Fatalf("warm hit status=%d cache=%q", rr2.Code, rr2.Header().Get("X-Handraw-Cache"))
	}
	if hits.Load() != 1 {
		t.Fatalf("warm hit must not touch upstream, got %d hits", hits.Load())
	}

	// 3. Age cache file past 30-day TTL: must serve stale immediately and refresh asynchronously (#257).
	cacheRoot := filepath.Join(appdir.Cache(), "remote-img")
	oldTime := time.Now().Add(-35 * 24 * time.Hour)
	_ = filepath.Walk(cacheRoot, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			_ = os.Chtimes(p, oldTime, oldTime)
		}
		return nil
	})
	rr3 := doReq(t, h, srv.Token, http.MethodGet, reqPath, nil)
	if rr3.Code != http.StatusOK || rr3.Header().Get("X-Handraw-Cache") != "stale" {
		t.Fatalf("stale-while-revalidate status=%d cache=%q", rr3.Code, rr3.Header().Get("X-Handraw-Cache"))
	}
	if string(rr3.Body.Bytes()) != string(img1) {
		t.Fatalf("expected immediate stale bytes on SWR response")
	}
	// Background refresh completes shortly and writes img2 to disk.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && hits.Load() < 2 {
		time.Sleep(25 * time.Millisecond)
	}
	if hits.Load() < 2 {
		t.Fatalf("expected async background refresh after stale hit, hits=%d", hits.Load())
	}
}
