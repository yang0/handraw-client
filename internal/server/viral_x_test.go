package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/viral"
)

func TestViralXCacheMP4Endpoint(t *testing.T) {
	s, stop := setupTestServer(t, "")
	defer stop()
	h := s.Handler()

	// Empty request -> 400
	rrEmpty := doReq(t, h, s.Token, http.MethodPost, "/api/viral/x/cache-mp4", map[string]any{})
	if rrEmpty.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty x cache-mp4, got %d %s", rrEmpty.Code, rrEmpty.Body.String())
	}

	mp4Bytes := make([]byte, 8192)
	copy(mp4Bytes[:16], []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0x00, 0x00, 0x02, 0x00})

	var mockSrv *httptest.Server
	mockSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/VoxcatAI/status/2135651979942940968":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"tweet": map[string]any{
					"id":   "2135651979942940968",
					"text": "Rainy night in Liyue Harbor.",
					"media": map[string]any{
						"videos": []map[string]any{
							{
								"type":          "video",
								"url":           mockSrv.URL + "/vid_hd.mp4",
								"thumbnail_url": "https://pbs.twimg.com/thumb.jpg",
								"duration":      45.0,
								"formats": []map[string]any{
									{"url": mockSrv.URL + "/vid_hd.mp4", "container": "mp4", "bitrate": 2176000},
								},
							},
						},
					},
				},
			})
		case "/vid_hd.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write(mp4Bytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockSrv.Close()

	prevHook := xVideoDownloadOptsHook
	xVideoDownloadOptsHook = func() *viral.XVideoOptions {
		return &viral.XVideoOptions{
			FxAPIBase:            mockSrv.URL,
			VxAPIBase:            "-",
			DirectBase:           "-",
			AllowLoopbackForTest: true,
		}
	}
	t.Cleanup(func() { xVideoDownloadOptsHook = prevHook })

	// Seed a Vault item + Radar post with no local video yet.
	savedItem, err := s.saveViralItem(viral.Item{
		ID:          "vh_x_test_1",
		Platform:    viral.PlatformXArticle,
		ContentType: viral.ContentVideo,
		Title:       "Rainy night in Liyue Harbor",
		SourceURL:   "https://x.com/VoxcatAI/status/2135651979942940968",
	})
	if err != nil {
		t.Fatal(err)
	}
	radar := s.viralRadar()
	now := time.Now().UTC().Format(time.RFC3339)
	rp, err := radar.UpsertManualIngestPost(viral.RadarPost{
		Platform:    viral.PlatformXArticle,
		ContentType: viral.ContentVideo,
		Title:       "Rainy night in Liyue Harbor",
		SourceURL:   "https://x.com/VoxcatAI/status/2135651979942940968",
		FetchedAt:   now,
	})
	if err != nil {
		t.Fatal(err)
	}

	rrOK := doReq(t, h, s.Token, http.MethodPost, "/api/viral/x/cache-mp4", map[string]any{
		"sourceUrl": "https://x.com/VoxcatAI/status/2135651979942940968",
		"itemId":    savedItem.ID,
		"postId":    rp.ID,
	})
	if rrOK.Code != http.StatusOK {
		t.Fatalf("expected 200 for x cache-mp4, got %d %s", rrOK.Code, rrOK.Body.String())
	}
	var resp struct {
		OK          bool   `json:"ok"`
		StatusID    string `json:"statusId"`
		Service     string `json:"service"`
		VideoPath   string `json:"videoPath"`
		Size        int64  `json:"size"`
		DurationSec int    `json:"durationSec"`
	}
	if err := json.Unmarshal(rrOK.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.OK || resp.StatusID != "2135651979942940968" || resp.Service != "fxtwitter" || resp.Size != int64(len(mp4Bytes)) || resp.DurationSec != 45 {
		t.Fatalf("unexpected x cache-mp4 response: %+v", resp)
	}
	if _, err := os.Stat(resp.VideoPath); err != nil {
		t.Fatalf("cached MP4 missing on disk %q: %v", resp.VideoPath, err)
	}
	if filepath.Base(resp.VideoPath) != "x_2135651979942940968.mp4" {
		t.Fatalf("unexpected cached MP4 filename: %q", resp.VideoPath)
	}

	// Verify Radar post updated with local video path.
	rpAfter, err := radar.GetPost(rp.ID)
	if err != nil || rpAfter.VideoURL != resp.VideoPath {
		t.Fatalf("expected radar post updated with local videoPath, got %+v err=%v", rpAfter, err)
	}
	// Verify media-download serves the cached MP4 cleanly.
	rrDl := doReq(t, h, s.Token, http.MethodGet, "/api/viral/media-download?path="+resp.VideoPath+"&kind=video&name=x_demo", nil)
	if rrDl.Code != http.StatusOK || rrDl.Body.Len() != len(mp4Bytes) {
		t.Fatalf("expected media-download 200 with %d bytes, got %d len=%d", len(mp4Bytes), rrDl.Code, rrDl.Body.Len())
	}
}
