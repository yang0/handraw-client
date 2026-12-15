package viral

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/store"
)

func openTestRadarServiceForX(t *testing.T, hc *http.Client) *RadarService {
	t.Helper()
	d, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return NewRadarService(d, hc, hc, func() string { return t.TempDir() }, nil)
}

func TestDeepFetchXVideoEnrichmentViaFxTwitter(t *testing.T) {
	fxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/OpenAI/status/1900000000000000001" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 200,
			"tweet": map[string]any{
				"media": map[string]any{
					"videos": []map[string]any{
						{
							"type":          "video",
							"url":           "https://video.twimg.com/ext_tw_video/1900001/pu/vid/480x270/low.mp4",
							"thumbnail_url": "https://pbs.twimg.com/ext_tw_video_thumb/1900001/pu/img/thumb.jpg",
							"duration":      42.4,
							"variants": []map[string]any{
								{"url": "https://video.twimg.com/ext_tw_video/1900001/pu/pl/stream.m3u8", "content_type": "application/x-mpegURL", "bitrate": 0},
								{"url": "https://video.twimg.com/ext_tw_video/1900001/pu/vid/480x270/low.mp4", "content_type": "video/mp4", "bitrate": 432000},
								{"url": "https://video.twimg.com/ext_tw_video/1900001/pu/vid/1280x720/hd.mp4", "content_type": "video/mp4", "bitrate": 2176000},
							},
						},
					},
				},
			},
		})
	}))
	defer fxSrv.Close()

	origFx, origVx := xDeepFetchFxAPIBase, xDeepFetchVxAPIBase
	xDeepFetchFxAPIBase = fxSrv.URL
	xDeepFetchVxAPIBase = ""
	t.Cleanup(func() {
		xDeepFetchFxAPIBase = origFx
		xDeepFetchVxAPIBase = origVx
	})

	svc := openTestRadarServiceForX(t, fxSrv.Client())
	now := time.Now().UTC().Format(time.RFC3339)
	post := RadarPost{
		ID:          "rp_x_vid_1",
		AccountID:   "ra_x_1",
		Platform:    PlatformXArticle,
		ContentType: ContentNote,
		Title:       "Demo X video tweet",
		SourceURL:   "https://x.com/OpenAI/status/1900000000000000001",
		FetchedAt:   now,
	}
	if err := svc.savePost(&post); err != nil {
		t.Fatalf("savePost: %v", err)
	}

	var hookVideoURL string
	svc.SetOnDeepFetchDone(func(p *RadarPost) string {
		hookVideoURL = p.VideoURL
		return "vh_auto_1"
	})

	job, _, err := svc.StartDeepFetch(post.ID, true)
	if err != nil {
		t.Fatalf("StartDeepFetch: %v", err)
	}

	updated, err := svc.ReportDeepFetchWorkerResult(DeepFetchWorkerReport{
		JobID:    job.ID,
		PostID:   post.ID,
		Status:   RadarStatusOK,
		FullText: "Introducing our new video demo!",
		// Extension DOM scraper could not read MSE blob: video URL.
		VideoURL: "",
	})
	if err != nil {
		t.Fatalf("ReportDeepFetchWorkerResult: %v", err)
	}

	wantMP4 := "https://video.twimg.com/ext_tw_video/1900001/pu/vid/1280x720/hd.mp4"
	if updated.VideoURL != wantMP4 {
		t.Fatalf("expected highest-bitrate MP4 %q, got %q", wantMP4, updated.VideoURL)
	}
	if updated.ContentType != ContentVideo {
		t.Fatalf("expected ContentType=video, got %q", updated.ContentType)
	}
	if updated.Metrics.DurationSec != 42 {
		t.Fatalf("expected DurationSec=42, got %d", updated.Metrics.DurationSec)
	}
	if updated.CoverURL != "https://pbs.twimg.com/ext_tw_video_thumb/1900001/pu/img/thumb.jpg" {
		t.Fatalf("expected CoverURL populated from video thumbnail, got %q", updated.CoverURL)
	}
	if hookVideoURL != wantMP4 {
		t.Fatalf("expected onDeepFetchDone hook to receive VideoURL %q, got %q", wantMP4, hookVideoURL)
	}
}

func TestDeepFetchXVideoQuoteAndVxFallbackAndSelfHeal(t *testing.T) {
	fxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/alice/status/20001":
			// Quoted tweet holds the video.
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"tweet": map[string]any{
					"quote": map[string]any{
						"media": map[string]any{
							"videos": []map[string]any{
								{
									"type":     "video",
									"url":      "https://video.twimg.com/amplify_video/20001/vid/720x720/quoted.mp4",
									"duration": 15.2,
								},
							},
						},
					},
				},
			})
		default:
			http.Error(w, "upstream error", http.StatusBadGateway)
		}
	}))
	defer fxSrv.Close()

	vxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/bob/status/20002" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"media_extended": []map[string]any{
				{
					"type":            "video",
					"url":             "https://video.twimg.com/ext_tw_video/20002/vid/fallback.mp4",
					"thumbnail_url":   "https://pbs.twimg.com/ext_tw_video_thumb/20002/thumb.jpg",
					"duration_millis": 18600,
				},
			},
		})
	}))
	defer vxSrv.Close()

	origFx, origVx := xDeepFetchFxAPIBase, xDeepFetchVxAPIBase
	xDeepFetchFxAPIBase = fxSrv.URL
	xDeepFetchVxAPIBase = vxSrv.URL
	t.Cleanup(func() {
		xDeepFetchFxAPIBase = origFx
		xDeepFetchVxAPIBase = origVx
	})

	// 1. Quoted video extraction.
	pQuote := &RadarPost{
		Platform:  PlatformXArticle,
		SourceURL: "https://x.com/alice/status/20001",
	}
	if !enrichXPostVideoViaFxTwitter(context.Background(), fxSrv.Client(), pQuote) {
		t.Fatal("expected quoted tweet video to be extracted")
	}
	if pQuote.VideoURL != "https://video.twimg.com/amplify_video/20001/vid/720x720/quoted.mp4" {
		t.Fatalf("unexpected quoted video URL: %q", pQuote.VideoURL)
	}

	// 2. VxTwitter fallback + StartDeepFetch self-healing an already-deep-fetched X post.
	svc := openTestRadarServiceForX(t, vxSrv.Client())
	now := time.Now().UTC().Format(time.RFC3339)
	existing := RadarPost{
		ID:            "rp_x_old_20002",
		AccountID:     "ra_x_2",
		Platform:      PlatformXArticle,
		ContentType:   ContentNote,
		Title:         "Older deep-fetched X video post without videoUrl",
		FullText:      "Already deep-fetched earlier without video",
		SourceURL:     "https://x.com/bob/status/20002",
		FetchedAt:     now,
		FullFetchedAt: now,
		SavedViralID:  "vh_existing_1",
	}
	if err := svc.savePost(&existing); err != nil {
		t.Fatalf("savePost: %v", err)
	}

	hookCalls := 0
	var syncedVideo string
	svc.SetOnDeepFetchDone(func(p *RadarPost) string {
		hookCalls++
		syncedVideo = p.VideoURL
		return "vh_existing_1"
	})

	job, healedPost, err := svc.StartDeepFetch(existing.ID, false)
	if err != nil {
		t.Fatalf("StartDeepFetch(force=false): %v", err)
	}
	wantVx := "https://video.twimg.com/ext_tw_video/20002/vid/fallback.mp4"
	if healedPost.VideoURL != wantVx {
		t.Fatalf("expected self-healed VideoURL %q, got %q", wantVx, healedPost.VideoURL)
	}
	if healedPost.Metrics.DurationSec != 19 {
		t.Fatalf("expected rounded DurationSec=19, got %d", healedPost.Metrics.DurationSec)
	}
	if hookCalls != 1 || syncedVideo != wantVx {
		t.Fatalf("expected vault sync hook called once with %q, got calls=%d url=%q", wantVx, hookCalls, syncedVideo)
	}
	if job.Status != DeepFetchStatusDone {
		t.Fatalf("expected cached healed job done, got %q", job.Status)
	}
}
