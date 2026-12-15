package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yang0/handraw-client/internal/site"
)

func TestSiteGroupQRSuccessAndFallback(t *testing.T) {
	// Reset in-memory cache so test is deterministic.
	groupQRCacheMu.Lock()
	groupQRCacheBase = ""
	groupQRCacheVal = siteGroupQRPayload{}
	groupQRCacheMu.Unlock()

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/community/group-qr" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"title":"💬 微信群","subtitle":"扫码加群","note":"群满看 X","groupLabel":"扫码加入交流群","groupImage":"/api/community/group-qr/image/group?v=abc123","xLabel":"X @yang02010","xUrl":"https://x.com/yang02010"}`))
	}))
	defer ts.Close()

	srv := &Server{Site: site.NewWithBase(ts.URL, "test")}
	req := httptest.NewRequest(http.MethodGet, "/api/site/group-qr", nil)
	raw, err := srv.siteGroupQR(httptest.NewRecorder(), req)
	if err != nil {
		t.Fatalf("siteGroupQR error: %v", err)
	}
	b, _ := json.Marshal(raw)
	var got siteGroupQRPayload
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !got.OK {
		t.Fatalf("expected ok=true, got %+v", got)
	}
	wantImg := ts.URL + "/api/community/group-qr/image/group?v=abc123"
	if got.GroupImage != wantImg {
		t.Fatalf("GroupImage = %q, want %q", got.GroupImage, wantImg)
	}
	if got.ForumURL != ts.URL+"/forum/" {
		t.Fatalf("ForumURL = %q, want %q", got.ForumURL, ts.URL+"/forum/")
	}

	// Fallback when upstream returns 503 with refresh=1.
	badTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusServiceUnavailable)
	}))
	defer badTS.Close()

	srvBad := &Server{Site: site.NewWithBase(badTS.URL, "test")}
	raw2, err := srvBad.siteGroupQR(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/site/group-qr?refresh=1", nil))
	if err != nil {
		t.Fatalf("siteGroupQR fallback error: %v", err)
	}
	b2, _ := json.Marshal(raw2)
	var got2 siteGroupQRPayload
	_ = json.Unmarshal(b2, &got2)
	if got2.OK {
		t.Fatalf("expected ok=false on 503, got %+v", got2)
	}
	if got2.ForumURL != badTS.URL+"/forum/" {
		t.Fatalf("fallback ForumURL = %q, want %q", got2.ForumURL, badTS.URL+"/forum/")
	}
	if got2.Error == "" {
		t.Fatalf("expected non-empty error on fallback")
	}
}
