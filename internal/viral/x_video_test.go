package viral

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func sampleValidMP4Bytes() []byte {
	// Minimal ISO BMFF header ("ftypisom") padded past minXMP4Bytes (4096).
	buf := make([]byte, 8192)
	copy(buf[:16], []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0x00, 0x00, 0x02, 0x00})
	return buf
}

func TestResolveXVideoMetaFormatsAndFallbacks(t *testing.T) {
	mp4Bytes := sampleValidMP4Bytes()
	var cdnSrv *httptest.Server
	cdnSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/hd.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write(mp4Bytes)
		case "/redirect.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write(mp4Bytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer cdnSrv.Close()

	// 1. FxTwitter returns "formats" (not "variants") including m3u8 + low + hd MP4 -> picks highest bitrate MP4.
	fxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/VoxcatAI/status/2135651979942940968" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"tweet": map[string]any{
					"id":   "2135651979942940968",
					"text": "Rainy night in Liyue Harbor.",
					"author": map[string]any{
						"name":        "Voxcat",
						"screen_name": "VoxcatAI",
					},
					"media": map[string]any{
						"videos": []map[string]any{
							{
								"type":          "video",
								"url":           cdnSrv.URL + "/low.mp4",
								"thumbnail_url": "https://pbs.twimg.com/thumb.jpg",
								"duration":      45.041,
								"formats": []map[string]any{
									{"url": cdnSrv.URL + "/stream.m3u8", "container": "m3u8"},
									{"url": cdnSrv.URL + "/low.mp4", "container": "mp4", "bitrate": 256000},
									{"url": cdnSrv.URL + "/hd.mp4", "container": "mp4", "bitrate": 2176000},
								},
							},
						},
					},
				},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer fxSrv.Close()

	// 2. Direct redirect fallback (d.fxtwitter.com) returns 302 Location straight to MP4.
	dirSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/user/status/999000111" {
			w.Header().Set("Location", cdnSrv.URL+"/redirect.mp4")
			w.WriteHeader(http.StatusFound)
			return
		}
		http.NotFound(w, r)
	}))
	defer dirSrv.Close()

	dstDir := t.TempDir()
	dst, sz, meta, err := DownloadXVideoMP4ToLocal(
		context.Background(),
		fxSrv.Client(),
		"https://x.com/VoxcatAI/status/2135651979942940968",
		"",
		dstDir,
		XVideoOptions{
			FxAPIBase:            fxSrv.URL,
			VxAPIBase:            "-",
			DirectBase:           "-",
			AllowLoopbackForTest: true,
		},
	)
	if err != nil {
		t.Fatalf("DownloadXVideoMP4ToLocal failed: %v", err)
	}
	if meta.Service != "fxtwitter" || meta.VideoURL != cdnSrv.URL+"/hd.mp4" || meta.DurationSec != 45 {
		t.Fatalf("unexpected fxtwitter meta: %+v", meta)
	}
	if sz != int64(len(mp4Bytes)) || filepath.Base(dst) != "x_2135651979942940968.mp4" {
		t.Fatalf("unexpected downloaded file dst=%q sz=%d", dst, sz)
	}
	rawDisk, err := os.ReadFile(dst)
	if err != nil || !bytes.Equal(rawDisk, mp4Bytes) {
		t.Fatalf("disk MP4 mismatch: err=%v len=%d", err, len(rawDisk))
	}

	// Second call hits local cache idempotently without re-fetching.
	dst2, sz2, meta2, err := DownloadXVideoMP4ToLocal(
		context.Background(),
		fxSrv.Client(),
		"https://x.com/VoxcatAI/status/2135651979942940968",
		"",
		dstDir,
		XVideoOptions{
			FxAPIBase:            "-",
			VxAPIBase:            "-",
			DirectBase:           "-",
			AllowLoopbackForTest: true,
		},
	)
	if err != nil || dst2 != dst || sz2 != sz || meta2.Service != "local_cache" {
		t.Fatalf("expected local_cache hit, got dst=%q sz=%d meta=%+v err=%v", dst2, sz2, meta2, err)
	}

	// Direct redirect fallback when FxTwitter & VxTwitter are unavailable.
	dst3, _, meta3, err := DownloadXVideoMP4ToLocal(
		context.Background(),
		dirSrv.Client(),
		"https://x.com/user/status/999000111",
		"",
		dstDir,
		XVideoOptions{
			FxAPIBase:            fxSrv.URL, // returns 404
			VxAPIBase:            "-",
			DirectBase:           dirSrv.URL,
			AllowLoopbackForTest: true,
		},
	)
	if err != nil || meta3.Service != "fxtwitter_direct" || filepath.Base(dst3) != "x_999000111.mp4" {
		t.Fatalf("expected fxtwitter_direct fallback success, got dst=%q meta=%+v err=%v", dst3, meta3, err)
	}
}

func TestDeepFetchXExtensionTimeoutAutoFallsBackToFxTwitter(t *testing.T) {
	fxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/VoxcatAI/status/2135651979942940968" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 200,
			"tweet": map[string]any{
				"id":   "2135651979942940968",
				"text": "Rainy night in Liyue Harbor. Yelan vs. 4-arm Sukuna",
				"author": map[string]any{
					"name":        "Voxcat",
					"screen_name": "VoxcatAI",
				},
				"media": map[string]any{
					"videos": []map[string]any{
						{
							"type":          "video",
							"url":           "https://video.twimg.com/amplify_video/2135651748308267008/vid/avc1/848x480/DzanIJ8msPI1V6K2.mp4?tag=29",
							"thumbnail_url": "https://pbs.twimg.com/amplify_video_thumb/2135651748308267008/img/kXsVLyZC5lu6roqg.jpg",
							"duration":      45.041,
						},
					},
				},
			},
		})
	}))
	defer fxSrv.Close()

	origFx, origVx, origDir := xDeepFetchFxAPIBase, xDeepFetchVxAPIBase, xDeepFetchDirectBase
	xDeepFetchFxAPIBase = fxSrv.URL
	xDeepFetchVxAPIBase = ""
	xDeepFetchDirectBase = ""
	t.Cleanup(func() {
		xDeepFetchFxAPIBase = origFx
		xDeepFetchVxAPIBase = origVx
		xDeepFetchDirectBase = origDir
	})

	svc := openTestRadarServiceForX(t, fxSrv.Client())
	now := time.Now().UTC().Format(time.RFC3339)
	post := RadarPost{
		ID:          "rp_x_2135651979942940968",
		AccountID:   "ra_x_voxcat",
		Platform:    PlatformXArticle,
		ContentType: ContentVideo,
		Title:       "Rainy night in Liyue Harbor.",
		SourceURL:   "https://x.com/VoxcatAI/status/2135651979942940968",
		FetchedAt:   now,
	}
	if err := svc.savePost(&post); err != nil {
		t.Fatal(err)
	}
	job, _, err := svc.StartDeepFetch(post.ID, true)
	if err != nil {
		t.Fatal(err)
	}

	// Simulate Chrome extension background-tab timeout ("X 推文详情页超时未渲染").
	updated, err := svc.ReportDeepFetchWorkerResult(DeepFetchWorkerReport{
		JobID:  job.ID,
		PostID: post.ID,
		Status: RadarStatusError,
		Error:  "X 推文详情页超时未渲染（请确认代理连通与登录态）",
	})
	if err != nil {
		t.Fatalf("expected auto-recovery via FxTwitter, got err: %v", err)
	}
	if updated == nil || updated.VideoURL == "" || updated.FullFetchedAt == "" {
		t.Fatalf("expected recovered VideoURL & FullFetchedAt, got %+v", updated)
	}
	gotJob, err := svc.GetDeepFetchJob(job.ID)
	if err != nil || gotJob.Status != DeepFetchStatusDone {
		t.Fatalf("expected deep-fetch job marked done after recovery, got %+v err=%v", gotJob, err)
	}
}

func TestLiveDownloadXVideoFromRealTweet(t *testing.T) {
	if os.Getenv("HANDRAW_LIVE_X_TEST") != "1" {
		t.Skip("set HANDRAW_LIVE_X_TEST=1 to run live X MP4 download smoke test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	hc := &http.Client{Timeout: 40 * time.Second}
	dst, sz, meta, err := DownloadXVideoMP4ToLocal(ctx, hc, "https://x.com/VoxcatAI/status/2135651979942940968", "", t.TempDir(), XVideoOptions{})
	if err != nil {
		t.Fatalf("live download failed: %v", err)
	}
	if sz < 100*1024 {
		t.Fatalf("expected real MP4 > 100KB, got %d bytes (%s)", sz, dst)
	}
	t.Logf("live X MP4 ok: service=%s statusId=%s duration=%ds size=%.2fMB dst=%s", meta.Service, meta.StatusID, meta.DurationSec, float64(sz)/(1024*1024), dst)
}
