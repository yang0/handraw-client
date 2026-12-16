package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/viral"
)

func TestViralWechatChannelsCacheMP4Endpoint(t *testing.T) {
	s, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := s.Handler()

	// 1. Validation errors
	rrEmpty := doReq(t, h, s.Token, http.MethodPost, "/api/viral/wechat-channels/cache-mp4", map[string]any{})
	if rrEmpty.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on empty url, got %d", rrEmpty.Code)
	}
	rrBad := doReq(t, h, s.Token, http.MethodPost, "/api/viral/wechat-channels/cache-mp4", map[string]any{
		"sourceUrl": "https://mp.weixin.qq.com/s/not-a-sph",
	})
	if rrBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on non-sph url, got %d", rrBad.Code)
	}

	// 2. End-to-end free MP4 caching attaches videoPath & durationSec to Vault item.
	dummyMP4 := make([]byte, 32<<10)
	copy(dummyMP4[0:12], []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm'})

	var mockSrv *httptest.Server
	mockSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ynvan":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"data": map[string]any{
					"video_url": mockSrv.URL + "/stream.mp4?token=ok",
					"title":     "魔幻大东北",
					"duration":  75.7,
					"author":    map[string]any{"name": "野生prompt君"},
				},
			})
		case "/stream.mp4":
			if r.Header.Get("Referer") != "https://channels.weixin.qq.com/" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write(dummyMP4)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockSrv.Close()

	prevHook := wechatChannelsDownloadOptsHook
	wechatChannelsDownloadOptsHook = func() *viral.WechatChannelsDownloadOptions {
		return &viral.WechatChannelsDownloadOptions{
			YnvanEndpoint:        mockSrv.URL + "/ynvan",
			MtotechEndpoint:      mockSrv.URL + "/mtotech",
			MaxRounds:            1,
			BackoffBase:          10 * time.Millisecond,
			SkipRateLimit:        true,
			AllowLoopbackForTest: true,
		}
	}
	t.Cleanup(func() { wechatChannelsDownloadOptsHook = prevHook })

	saved, err := s.saveViralItem(viral.Item{
		Platform:    viral.PlatformWechatChannels,
		ContentType: viral.ContentVideo,
		Title:       "魔幻大东北",
		SourceURL:   "https://weixin.qq.com/sph/ABuMheH3kg",
	})
	if err != nil {
		t.Fatalf("saveViralItem: %v", err)
	}

	rrOK := doReq(t, h, s.Token, http.MethodPost, "/api/viral/wechat-channels/cache-mp4", map[string]any{
		"itemId": saved.ID,
	})
	if rrOK.Code != http.StatusOK {
		t.Fatalf("expected 200 for sph cache-mp4, got %d %s", rrOK.Code, rrOK.Body.String())
	}
	var resp struct {
		OK          bool       `json:"ok"`
		ShortID     string     `json:"shortId"`
		Service     string     `json:"service"`
		VideoPath   string     `json:"videoPath"`
		Size        int64      `json:"size"`
		DurationSec int        `json:"durationSec"`
		Item        viral.Item `json:"item"`
	}
	if err := json.Unmarshal(rrOK.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode resp: %v", err)
	}
	if !resp.OK || resp.ShortID != "ABuMheH3kg" || resp.Service != "ynvan" || resp.VideoPath == "" || resp.DurationSec != 76 {
		t.Fatalf("unexpected cache-mp4 response: %+v", resp)
	}
	if _, err := os.Stat(resp.VideoPath); err != nil {
		t.Fatalf("cached MP4 missing at %q: %v", resp.VideoPath, err)
	}
	if resp.Item.VideoPath != resp.VideoPath {
		t.Fatalf("vault item VideoPath not persisted: %+v", resp.Item)
	}
}
