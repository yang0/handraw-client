package viral

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func makeValidDummyMP4(size int) []byte {
	if size < 32 {
		size = 32
	}
	buf := make([]byte, size)
	// ISO BMFF ftyp box header: size=24, type="ftyp", major_brand="isom"
	copy(buf[0:12], []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm'})
	copy(buf[12:24], []byte{0x00, 0x00, 0x02, 0x00, 'i', 's', 'o', 'm', 'm', 'p', '4', '1'})
	return buf
}

func TestNormalizeWechatChannelsSphURL(t *testing.T) {
	cases := []struct {
		in      string
		wantURL string
		wantID  string
	}{
		{"https://weixin.qq.com/sph/ABuMheH3kg", "https://weixin.qq.com/sph/ABuMheH3kg", "ABuMheH3kg"},
		{"看看这个视频 https://weixin.qq.com/sph/AxieVeRf5Q 哈哈", "https://weixin.qq.com/sph/AxieVeRf5Q", "AxieVeRf5Q"},
		{"https://channels.weixin.qq.com/finder-preview/pages/sph?id=AKpkkTAX7q&foo=1", "https://weixin.qq.com/sph/AKpkkTAX7q", "AKpkkTAX7q"},
		{"https://mp.weixin.qq.com/s/abc123", "", ""},
	}
	for _, tc := range cases {
		u, id := NormalizeWechatChannelsSphURL(tc.in)
		if u != tc.wantURL || id != tc.wantID {
			t.Fatalf("NormalizeWechatChannelsSphURL(%q) = (%q,%q), want (%q,%q)", tc.in, u, id, tc.wantURL, tc.wantID)
		}
	}
}

func TestDownloadWechatChannelsMP4FallbackAndRefererAndValidation(t *testing.T) {
	dummyMP4 := makeValidDummyMP4(32 << 10) // 32 KiB valid MP4
	var seenReferer atomic.Value
	var seenQuery atomic.Value
	var ynvanHits atomic.Int32
	var mtotechHits atomic.Int32

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ynvan":
			ynvanHits.Add(1)
			// Simulate 429 rate-limit on ynvan -> must immediately fall back to mtotech!
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"code":429,"msg":"rate limited"}`))
		case "/mtotech":
			mtotechHits.Add(1)
			var req map[string]string
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req["url"] != "https://weixin.qq.com/sph/ABuMheH3kg" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"h264_url":    srv.URL + "/cdn/video.mp4?encfilekey=abc&token=xyz&sign=keepme",
					"description": "魔幻大东北",
					"author":      "野生prompt君",
				},
			})
		case "/cdn/video.mp4":
			seenReferer.Store(r.Header.Get("Referer"))
			seenQuery.Store(r.URL.RawQuery)
			if r.Header.Get("Referer") != wechatChannelsReferer {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write(dummyMP4)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	opts := WechatChannelsDownloadOptions{
		YnvanEndpoint:        srv.URL + "/ynvan",
		MtotechEndpoint:      srv.URL + "/mtotech",
		MaxRounds:            1,
		BackoffBase:          10 * time.Millisecond,
		SkipRateLimit:        true,
		AllowLoopbackForTest: true,
	}
	dst, size, meta, err := DownloadWechatChannelsMP4ToLocal(context.Background(), srv.Client(), "https://weixin.qq.com/sph/ABuMheH3kg", dir, opts)
	if err != nil {
		t.Fatalf("DownloadWechatChannelsMP4ToLocal failed: %v", err)
	}
	if ynvanHits.Load() != 1 || mtotechHits.Load() != 1 {
		t.Fatalf("expected fallback ynvan=1 mtotech=1, got %d/%d", ynvanHits.Load(), mtotechHits.Load())
	}
	if meta.Service != "mtotech" || meta.Author != "野生prompt君" || meta.Title != "魔幻大东北" {
		t.Fatalf("unexpected meta: %+v", meta)
	}
	if seenReferer.Load() != wechatChannelsReferer {
		t.Fatalf("expected Referer %q, got %v", wechatChannelsReferer, seenReferer.Load())
	}
	if seenQuery.Load() != "encfilekey=abc&token=xyz&sign=keepme" {
		t.Fatalf("signed query params mutated: %v", seenQuery.Load())
	}
	if size != int64(len(dummyMP4)) || filepath.Base(dst) != "wxch_ABuMheH3kg.mp4" {
		t.Fatalf("unexpected dst=%q size=%d", dst, size)
	}
	raw, _ := os.ReadFile(dst)
	if !bytes.Equal(raw, dummyMP4) {
		t.Fatalf("downloaded file bytes mismatch")
	}

	// Second call hits local disk cache without touching parsers again.
	dst2, size2, meta2, err := DownloadWechatChannelsMP4ToLocal(context.Background(), srv.Client(), "https://weixin.qq.com/sph/ABuMheH3kg", dir, opts)
	if err != nil || dst2 != dst || size2 != size || meta2.Service != "cache" {
		t.Fatalf("expected disk cache hit, got dst=%q size=%d meta=%+v err=%v", dst2, size2, meta2, err)
	}
	if mtotechHits.Load() != 1 {
		t.Fatalf("disk cache hit should not re-query parser, mtotechHits=%d", mtotechHits.Load())
	}
}

func TestResolveWechatChannelsFreeMP4RejectsPrivateSSRFAndBadMP4(t *testing.T) {
	// 1. SSRF rejection when AllowLoopbackForTest=false
	if isSafePublicVideoURL("http://127.0.0.1:8080/x.mp4", false) {
		t.Fatal("must reject loopback HTTP URL")
	}
	if isSafePublicVideoURL("https://192.168.1.5/x.mp4", false) {
		t.Fatal("must reject RFC1918 private IP")
	}
	if !isSafePublicVideoURL("https://finder.video.qq.com/251/20302/stodownload?encfilekey=123", false) {
		t.Fatal("must allow public HTTPS Tencent video CDN")
	}

	// 2. Reject HTML error body disguised as 200 OK
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ynvan":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"data": map[string]any{"video_url": srv.URL + "/bad.mp4"},
			})
		case "/bad.mp4":
			_, _ = w.Write([]byte("<html><body>403 Forbidden HTML</body></html>" + strings.Repeat(" ", 20000)))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	_, _, _, err := DownloadWechatChannelsMP4ToLocal(context.Background(), srv.Client(), "https://weixin.qq.com/sph/BadStream1", t.TempDir(), WechatChannelsDownloadOptions{
		YnvanEndpoint:        srv.URL + "/ynvan",
		MtotechEndpoint:      srv.URL + "/mtotech",
		MaxRounds:            1,
		SkipRateLimit:        true,
		AllowLoopbackForTest: true,
	})
	if err == nil || !strings.Contains(err.Error(), "非有效 MP4") {
		t.Fatalf("expected invalid MP4 rejection error, got %v", err)
	}
}
