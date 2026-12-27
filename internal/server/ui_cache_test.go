package server

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/yang0/handraw-client/web"
)

// #255 / #959: entry HTML pages keep Cache-Control: no-store and issue the hw
// cookie; embedded static assets (zero ModTime) return ETag + no-cache and
// respond 304 Not Modified on matching If-None-Match so upgrades always fetch
// fresh assets while avoiding redundant loopback body transfers.
func TestEmbeddedUIAssetsETagAndEntryPagesNoStore(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	srv.Web = web.FS
	h := srv.Handler()

	// (a) Entry HTML pages (and SPA fallback) keep no-store and set hw cookie.
	// Note: Go's http.ServeFileFS redirects /index.html -> ./ with 301, so test "/"
	// directly for 200 and verify /index.html separately keeps no-store + hw cookie.
	for _, p := range []string{"/", "/quick.html", "/dsh-host.html", "/nonexistent-spa-route"} {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18520"+p, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status=%d", p, rec.Code)
		}
		if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
			t.Fatalf("GET %s Cache-Control=%q, want no-store", p, cc)
		}
		foundCookie := false
		for _, c := range rec.Result().Cookies() {
			if c.Name == "hw" && c.Value == srv.Token {
				foundCookie = true
			}
		}
		if !foundCookie {
			t.Fatalf("GET %s missing hw cookie with server token", p)
		}
	}
	{
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18520/index.html", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK && rec.Code != http.StatusMovedPermanently {
			t.Fatalf("GET /index.html status=%d, want 200 or 301", rec.Code)
		}
		if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
			t.Fatalf("GET /index.html Cache-Control=%q, want no-store", cc)
		}
		foundCookie := false
		for _, c := range rec.Result().Cookies() {
			if c.Name == "hw" && c.Value == srv.Token {
				foundCookie = true
			}
		}
		if !foundCookie {
			t.Fatalf("GET /index.html missing hw cookie with server token")
		}
	}

	// (b) Embedded static assets (ModTime().IsZero()) return ETag + no-cache and 304 on match.
	for _, p := range []string{"/js/app.js", "/js/autoshare.js", "/css/app.css"} {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18520"+p, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status=%d", p, rec.Code)
		}
		etag := rec.Header().Get("ETag")
		if etag == "" || !strings.HasPrefix(etag, `"`) || !strings.HasSuffix(etag, `"`) {
			t.Fatalf("GET %s ETag=%q, want quoted strong ETag", p, etag)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
			t.Fatalf("GET %s Cache-Control=%q, want no-cache", p, cc)
		}
		if rec.Body.Len() == 0 {
			t.Fatalf("GET %s expected non-empty body", p)
		}

		// Exact, comma-separated, weak W/, and wildcard matches all return 304.
		for _, inm := range []string{etag, `"other", ` + etag, "W/" + etag, "*"} {
			req304 := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18520"+p, nil)
			req304.Header.Set("If-None-Match", inm)
			rec304 := httptest.NewRecorder()
			h.ServeHTTP(rec304, req304)
			if rec304.Code != http.StatusNotModified {
				t.Fatalf("GET %s If-None-Match=%s status=%d, want 304", p, inm, rec304.Code)
			}
			if rec304.Header().Get("ETag") != etag {
				t.Fatalf("GET %s 304 ETag=%q, want %q", p, rec304.Header().Get("ETag"), etag)
			}
			if rec304.Header().Get("Cache-Control") != "no-cache" {
				t.Fatalf("GET %s 304 Cache-Control=%q, want no-cache", p, rec304.Header().Get("Cache-Control"))
			}
			if rec304.Body.Len() != 0 {
				t.Fatalf("GET %s 304 expected empty body, got %d bytes", p, rec304.Body.Len())
			}
		}

		// Mismatched If-None-Match returns 200 with full body.
		reqMiss := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18520"+p, nil)
		reqMiss.Header.Set("If-None-Match", `"0000000000000000"`)
		recMiss := httptest.NewRecorder()
		h.ServeHTTP(recMiss, reqMiss)
		if recMiss.Code != http.StatusOK || recMiss.Body.Len() == 0 {
			t.Fatalf("GET %s mismatch status=%d bodyLen=%d, want 200 non-empty", p, recMiss.Code, recMiss.Body.Len())
		}
	}

	// fs.Sub(web.FS, ...) also has zero ModTime and supports ETag/304.
	subFS, err := fs.Sub(web.FS, "js")
	if err != nil {
		t.Fatalf("fs.Sub: %v", err)
	}
	subSrv, _ := setupTestServer(t, "")
	subSrv.Web = subFS
	subH := subSrv.Handler()
	reqSub := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18520/app.js", nil)
	recSub := httptest.NewRecorder()
	subH.ServeHTTP(recSub, reqSub)
	if recSub.Code != http.StatusOK || recSub.Header().Get("ETag") == "" || recSub.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("subFS GET /app.js status=%d etag=%q cc=%q", recSub.Code, recSub.Header().Get("ETag"), recSub.Header().Get("Cache-Control"))
	}
	reqSub304 := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18520/app.js", nil)
	reqSub304.Header.Set("If-None-Match", recSub.Header().Get("ETag"))
	recSub304 := httptest.NewRecorder()
	subH.ServeHTTP(recSub304, reqSub304)
	if recSub304.Code != http.StatusNotModified {
		t.Fatalf("subFS GET /app.js 304 status=%d, want 304", recSub304.Code)
	}
}

func TestStaticUIAssetsDevModTimeAndChangedBytes(t *testing.T) {
	// (c) Non-zero ModTime (dev disk filesystem) keeps Cache-Control: no-store and skips ETag.
	devFS := fstest.MapFS{
		"index.html": &fstest.MapFile{Data: []byte("<!doctype html>")},
		"app.js":     &fstest.MapFile{Data: []byte("console.log('dev');"), ModTime: time.Now()},
		"icon.svg":   &fstest.MapFile{Data: []byte("<svg></svg>"), ModTime: time.Now()},
	}
	srv, _ := setupTestServer(t, "")
	srv.Web = devFS
	h := srv.Handler()

	for _, p := range []string{"/app.js", "/icon.svg"} {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18520"+p, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("dev GET %s status=%d", p, rec.Code)
		}
		if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
			t.Fatalf("dev GET %s Cache-Control=%q, want no-store", p, cc)
		}
		if etag := rec.Header().Get("ETag"); etag != "" {
			t.Fatalf("dev GET %s ETag=%q, want empty", p, etag)
		}
	}

	// (d) Changed bytes on zero-ModTime FS produce a different ETag and 200 OK.
	memFS := fstest.MapFS{
		"index.html": &fstest.MapFile{Data: []byte("<!doctype html>")},
		"bundle.js":  &fstest.MapFile{Data: []byte("console.log('v1');")},
		"pic.webp":   &fstest.MapFile{Data: []byte("RIFFv1")},
		"font.woff2": &fstest.MapFile{Data: []byte("wOF2v1")},
		"sub.html":   &fstest.MapFile{Data: []byte("<p>v1</p>")},
	}
	srv.Web = memFS
	req1 := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18520/bundle.js", nil)
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, req1)
	etag1 := rec1.Header().Get("ETag")
	if rec1.Code != http.StatusOK || etag1 == "" || rec1.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("mem v1 status=%d etag=%q cc=%q", rec1.Code, etag1, rec1.Header().Get("Cache-Control"))
	}

	// Verify other static asset extensions also get ETag + no-cache.
	for _, p := range []string{"/pic.webp", "/font.woff2", "/sub.html"} {
		r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18520"+p, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK || w.Header().Get("ETag") == "" || w.Header().Get("Cache-Control") != "no-cache" {
			t.Fatalf("mem GET %s status=%d etag=%q cc=%q", p, w.Code, w.Header().Get("ETag"), w.Header().Get("Cache-Control"))
		}
	}

	memFS["bundle.js"] = &fstest.MapFile{Data: []byte("console.log('v2');")}
	req2 := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18520/bundle.js", nil)
	req2.Header.Set("If-None-Match", etag1)
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	etag2 := rec2.Header().Get("ETag")
	if rec2.Code != http.StatusOK {
		t.Fatalf("mem v2 with stale ETag status=%d, want 200", rec2.Code)
	}
	if etag2 == "" || etag2 == etag1 {
		t.Fatalf("mem v2 ETag=%q, want non-empty and != %q", etag2, etag1)
	}
	if got := rec2.Body.String(); got != "console.log('v2');" {
		t.Fatalf("mem v2 body=%q", got)
	}
}

func TestBootUsesCachedPack(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	invalidateResourcesPackCache()
	out, err := srv.boot(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18520/api/boot", nil))
	if err != nil {
		t.Fatalf("boot failed: %v", err)
	}
	m, ok := out.(map[string]any)
	if !ok {
		t.Fatalf("boot returned %T, want map[string]any", out)
	}
	if _, hasPack := m["pack"]; hasPack {
		resPackCacheMu.Lock()
		_, cached := resPackCache[srv.DB]
		resPackCacheMu.Unlock()
		if !cached {
			t.Fatalf("expected boot() to populate resPackCache via s.pack()")
		}
	}
}
