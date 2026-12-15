package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/viral"
)

func TestDetectViralPlatformFromURLAllEightPlatforms(t *testing.T) {
	cases := map[string]string{
		"https://mp.weixin.qq.com/s/abc123":                            viral.PlatformWechatArticle,
		"https://weixin.qq.com/sph/AxieVeRf5Q":                         viral.PlatformWechatChannels,
		"https://channels.weixin.qq.com/finder-preview/123":            viral.PlatformWechatChannels,
		"https://www.xiaohongshu.com/explore/66ab1234567890abcdef1111": viral.PlatformXiaohongshu,
		"http://xhslink.com/a/test123":                                 viral.PlatformXiaohongshu,
		"https://www.douyin.com/video/7400000000000000001":             viral.PlatformDouyin,
		"https://v.douyin.com/s8xHJrKEdZo/":                            viral.PlatformDouyin,
		"https://www.bilibili.com/video/BV1xx411c7mD":                  viral.PlatformBilibili,
		"https://b23.tv/abcXYZ":                                        viral.PlatformBilibili,
		"https://www.youtube.com/watch?v=dQw4w9WgXcQ":                  viral.PlatformYouTube,
		"https://youtu.be/dQw4w9WgXcQ":                                 viral.PlatformYouTube,
		"https://x.com/karpathy/status/1900000000000000123":            viral.PlatformXArticle,
		"https://t.co/abcdef":                                          viral.PlatformXArticle,
		"https://sspai.com/post/99999":                                 viral.PlatformWeb,
	}
	for raw, want := range cases {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("parse %q: %v", raw, err)
		}
		if got := detectViralPlatformFromURL(u); got != want {
			t.Errorf("detectViralPlatformFromURL(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestViralIngestURLDirectXAndSSRFGuard(t *testing.T) {
	fxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 200,
			"tweet": map[string]any{
				"id":                "1900000000000000777",
				"text":              "Building clean single-link viral ingest pipelines.",
				"created_timestamp": 1734000000,
				"likes":             420,
				"retweets":          88,
				"replies":           31,
				"views":             19500,
				"bookmarks":         140,
				"author": map[string]any{
					"name":        "Karpathy",
					"screen_name": "karpathy",
				},
			},
		})
	}))
	defer fxSrv.Close()

	origFx := fxTwitterAPIBase
	fxTwitterAPIBase = fxSrv.URL
	defer func() { fxTwitterAPIBase = origFx }()

	srv, cancel := setupTestServer(t, "")
	defer cancel()
	h := srv.Handler()

	// 1. SSRF / loopback URL must be rejected cleanly with 400.
	badBody, _ := json.Marshal(map[string]any{"url": "http://127.0.0.1:8080/secret"})
	reqBad := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/viral/ingest-url", bytes.NewReader(badBody))
	reqBad.Header.Set("Content-Type", "application/json")
	reqBad.Header.Set("X-Handraw-Token", srv.Token)
	recBad := httptest.NewRecorder()
	h.ServeHTTP(recBad, reqBad)
	if recBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for loopback URL, got %d: %s", recBad.Code, recBad.Body.String())
	}

	// 2. X status link inside share text -> direct FxTwitter fetch + auto-save into Viral Vault.
	okBody, _ := json.Marshal(map[string]any{
		"url": "分享一条干货推文 https://x.com/karpathy/status/1900000000000000777 推荐阅读！",
	})
	reqOK := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/viral/ingest-url", bytes.NewReader(okBody))
	reqOK.Header.Set("Content-Type", "application/json")
	reqOK.Header.Set("X-Handraw-Token", srv.Token)
	recOK := httptest.NewRecorder()
	h.ServeHTTP(recOK, reqOK)
	if recOK.Code != http.StatusOK {
		t.Fatalf("expected 200 for X ingest, got %d: %s", recOK.Code, recOK.Body.String())
	}
	var resp struct {
		OK       bool       `json:"ok"`
		Mode     string     `json:"mode"`
		Platform string     `json:"platform"`
		Created  bool       `json:"created"`
		Item     viral.Item `json:"item"`
	}
	if err := json.Unmarshal(recOK.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !resp.OK || resp.Mode != "saved" || resp.Platform != viral.PlatformXArticle || !resp.Created {
		t.Fatalf("unexpected ingest response: %+v", resp)
	}
	if resp.Item.AuthorName != "Karpathy" || resp.Item.Metrics.Likes != 420 || resp.Item.Metrics.Collects != 140 || resp.Item.Metrics.Views != 19500 {
		t.Fatalf("unexpected saved item fields: %+v", resp.Item)
	}
}

func TestDownloadRemoteVideoToViralAndLocalPathPersistence(t *testing.T) {
	srv, cancel := setupTestServer(t, "")
	defer cancel()

	// Build a minimal valid MP4 header ("ftypisom") padded to 2048 bytes.
	fakeMP4 := make([]byte, 2048)
	copy(fakeMP4[4:12], []byte("ftypisom"))

	mediaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write(fakeMP4)
		case "/html-wall":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<!doctype html><html><body>403 expired</body></html>"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mediaSrv.Close()

	// 1. Valid MP4 downloads atomically into appdir.ViralMedia().
	dst, size, err := downloadRemoteVideoWithClient(context.Background(), mediaSrv.Client(), mediaSrv.URL+"/ok.mp4", "https://channels.weixin.qq.com/")
	if err != nil {
		t.Fatalf("downloadRemoteVideoWithClient failed: %v", err)
	}
	if size != int64(len(fakeMP4)) || !strings.HasSuffix(dst, ".mp4") || !isSubPathOf(appdir.ViralMedia(), dst) {
		t.Fatalf("unexpected cached video result: dst=%q size=%d", dst, size)
	}
	if st, err := os.Stat(dst); err != nil || st.Size() != int64(len(fakeMP4)) {
		t.Fatalf("expected persisted video on disk: %v", err)
	}

	// 2. HTML error page masquerading as 200 OK must be rejected.
	if badDst, _, err := downloadRemoteVideoWithClient(context.Background(), mediaSrv.Client(), mediaSrv.URL+"/html-wall", ""); err == nil || badDst != "" {
		t.Fatalf("expected HTML response to be rejected, got dst=%q err=%v", badDst, err)
	}

	// 3. RadarService.SetPostLocalVideoPath updates post.VideoURL to the verified local MP4 path.
	radar := srv.viralRadar()
	post, err := radar.UpsertManualIngestPost(viral.RadarPost{
		Platform:  viral.PlatformWechatChannels,
		Title:     "视频号测试作品",
		SourceURL: "https://weixin.qq.com/sph/AxieVeRf5Q",
	})
	if err != nil {
		t.Fatal(err)
	}
	updated, err := radar.SetPostLocalVideoPath(post.ID, dst)
	if err != nil {
		t.Fatalf("SetPostLocalVideoPath failed: %v", err)
	}
	if updated.VideoURL != dst || !filepath.IsAbs(updated.VideoURL) {
		t.Fatalf("expected absolute local video path stored on post, got %q", updated.VideoURL)
	}
}
