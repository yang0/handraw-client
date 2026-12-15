package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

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
