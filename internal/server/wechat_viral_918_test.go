package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/store"
	"github.com/yang0/handraw-client/internal/viral"
)

func TestViralCoverNegCacheClearAndWechatReferer_918(t *testing.T) {
	resetViralCoverNegCacheForTest()
	t.Cleanup(resetViralCoverNegCacheForTest)

	// 1. WeChat ecosystem referer mapping (keep tc.qq.com -> channels intact).
	refCases := []struct {
		host       string
		wantRef    string
		wantDirect bool
	}{
		{"mmbiz.qpic.cn", "https://mp.weixin.qq.com/", true},
		{"wx.qpic.cn", "https://mp.weixin.qq.com/", true},
		{"res.wx.qq.com", "https://mp.weixin.qq.com/", true},
		{"wxapp.tc.qq.com", "https://channels.weixin.qq.com/", true},
	}
	for _, tc := range refCases {
		gotRef, gotDirect := refererForViralCover(tc.host)
		if gotRef != tc.wantRef || gotDirect != tc.wantDirect {
			t.Fatalf("refererForViralCover(%q) = (%q, %v), want (%q, %v)",
				tc.host, gotRef, gotDirect, tc.wantRef, tc.wantDirect)
		}
	}

	// 2. http:// -> https:// scheme upgrade covers mmbiz.qpic.cn and res.wx.qq.com.
	for _, raw := range []string{
		"http://mmbiz.qpic.cn/mmbiz_jpg/abc/0?wx_fmt=jpeg",
		"http://res.wx.qq.com/a/b/c.png",
	} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		upgradeViralCoverScheme(u)
		if u.Scheme != "https" {
			t.Fatalf("expected https upgrade for %q, got %q", raw, u.String())
		}
	}

	// 3. Negative cache hit -> clearViralCoverNegStatus -> immediate 200 recovery.
	imgOK := makeTaggedPNG(t, 'W')
	var failUpstream atomic.Bool
	failUpstream.Store(true)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failUpstream.Load() {
			http.Error(w, "expired", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(imgOK)
	}))
	defer upstream.Close()

	origGuard := viralCoverURLGuard
	viralCoverURLGuard = func(raw string) (*url.URL, bool) {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			return nil, false
		}
		return u, true
	}
	t.Cleanup(func() { viralCoverURLGuard = origGuard })

	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	coverURL := upstream.URL + "/wechat-cover-918.jpg"
	// First request records negative cache entry on upstream 403.
	rr1 := doReq(t, h, srv.Token, http.MethodGet, "/api/viral/cover?u="+url.QueryEscape(coverURL), nil)
	if rr1.Code == http.StatusOK {
		t.Fatalf("expected non-200 on upstream 403, got %d", rr1.Code)
	}

	// Even if upstream recovers, cached neg entry still blocks until cleared.
	failUpstream.Store(false)
	rrNeg := doReq(t, h, srv.Token, http.MethodGet, "/api/viral/cover?u="+url.QueryEscape(coverURL), nil)
	if rrNeg.Header().Get("X-Handraw-Cache") != "neg-hit" {
		t.Fatalf("expected neg-hit before clearing, got code=%d cache=%q", rrNeg.Code, rrNeg.Header().Get("X-Handraw-Cache"))
	}

	// Clearing via clearViralCoverNegStatus immediately restores 200 OK.
	clearViralCoverNegStatus(coverURL)
	rr2 := doReq(t, h, srv.Token, http.MethodGet, "/api/viral/cover?u="+url.QueryEscape(coverURL), nil)
	if rr2.Code != http.StatusOK || !bytes.Equal(rr2.Body.Bytes(), imgOK) {
		t.Fatalf("expected 200 OK after clearViralCoverNegStatus, got code=%d len=%d", rr2.Code, rr2.Body.Len())
	}

	// 4. Force re-fetch via POST /api/viral/radar/posts/{id}/deep-fetch clears neg cache for post CoverURL + MediaURLs.
	mediaURL := upstream.URL + "/wechat-media-918.jpg"
	recordViralCoverNegStatus(coverURL, http.StatusForbidden)
	recordViralCoverNegStatus(mediaURL, http.StatusForbidden)
	if _, neg := getViralCoverNegStatus(mediaURL); !neg {
		t.Fatalf("expected mediaURL to be neg-cached")
	}
	_ = srv.viralRadar()
	nowStr := time.Now().UTC().Format(time.RFC3339)
	seededPost := viral.RadarPost{
		ID:           "rp_wx_force_918",
		AccountID:    "ra_wx_918",
		CanonicalKey: "wechat_article:force:918",
		Platform:     viral.PlatformWechatArticle,
		Title:        "强制重抓清缓存",
		SourceURL:    upstream.URL + "/wechat-post-918",
		CoverURL:     coverURL,
		MediaURLs:    []string{coverURL, mediaURL},
		FetchedAt:    nowStr,
	}
	rawPost, err := json.Marshal(seededPost)
	if err != nil {
		t.Fatalf("marshal seededPost: %v", err)
	}
	if err := srv.DB.PutDoc(&store.Doc{
		Kind:      "viral_radar_post",
		ID:        seededPost.ID,
		Name:      seededPost.Title,
		Data:      rawPost,
		CreatedAt: nowStr,
		UpdatedAt: nowStr,
	}); err != nil {
		t.Fatalf("PutDoc viral_radar_post: %v", err)
	}
	// Calling deep-fetch with force=true must evict negative cache immediately for both coverURL and mediaURL.
	rrForce := doReq(t, h, srv.Token, http.MethodPost, "/api/viral/radar/posts/"+seededPost.ID+"/deep-fetch", map[string]any{"force": true})
	if rrForce.Code != http.StatusOK {
		t.Fatalf("expected 200 from force deep-fetch, got %d: %s", rrForce.Code, rrForce.Body.String())
	}
	// Wait for the spawned background direct deep-fetch goroutine to finish before
	// closing upstream/DB and removing t.TempDir() (avoids macOS RemoveAll race).
	var forceResp struct {
		Job struct {
			ID string `json:"id"`
		} `json:"job"`
	}
	if err := json.Unmarshal(rrForce.Body.Bytes(), &forceResp); err != nil {
		t.Fatalf("decode deep-fetch response: %v", err)
	}
	if jobID := strings.TrimSpace(forceResp.Job.ID); jobID != "" {
		radar := srv.viralRadar()
		defer func() {
			deadline := time.Now().Add(10 * time.Second)
			for time.Now().Before(deadline) {
				j, err := radar.GetDeepFetchJob(jobID)
				if err != nil || j == nil || j.FinishedAt != "" ||
					j.Status == viral.DeepFetchStatusDone ||
					j.Status == viral.DeepFetchStatusError ||
					j.Status == viral.DeepFetchStatusCanceled {
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
			_, _ = radar.CancelDeepFetchJob(jobID)
		}()
	}
	if _, neg := getViralCoverNegStatus(coverURL); neg {
		t.Fatalf("expected force=true deep-fetch to clear neg cache for post coverURL")
	}
	if _, neg := getViralCoverNegStatus(mediaURL); neg {
		t.Fatalf("expected force=true deep-fetch to clear neg cache for post mediaURL")
	}
}

func TestMostlyChineseIgnoresMarkdownImageAndBareURLs_918(t *testing.T) {
	wechatGalleryDump := strings.Join([]string{
		"本来想低调，结果围巾抢镜了🧣",
		"![图1](https://mmbiz.qpic.cn/sz_mmbiz_jpg/abcdef1234567890/0?wx_fmt=jpeg&from=appmsg&tp=webp)",
		"![图2](https://mmbiz.qpic.cn/sz_mmbiz_jpg/ghijkl1234567890/0?wx_fmt=jpeg&from=appmsg&tp=webp)",
		"![图4](https://318.wxapp.tc.qq.com/318/20304/stodownload?m=aaaaaaaaaaaa&filekey=bbbbbbbbbbbb&dis_t=1700000000)",
		"![图7](https://318.wxapp.tc.qq.com/318/20304/stodownload?m=cccccccccccc&filekey=dddddddddddd&dis_t=1700000000)",
	}, "\n\n")
	if !mostlyChinese(wechatGalleryDump) {
		t.Fatalf("expected Chinese post with embedded markdown image URLs to be detected as mostlyChinese")
	}

	chineseWithLinks := "[查看公众号原文](https://mp.weixin.qq.com/s/VeryLongAsciiSlugTokenHere123456) 今天整理了一份秋冬围巾搭配指南 https://example.com/very/long/english/url/path/with/many/words"
	if !mostlyChinese(chineseWithLinks) {
		t.Fatalf("expected Chinese post with markdown/bare URLs to be detected as mostlyChinese")
	}

	englishPost := "Just shipped our new multi-agent workflow engine for video production. Check out the full walkthrough here: https://example.com/launch ![cover](https://cdn.example.com/img.png)"
	if mostlyChinese(englishPost) {
		t.Fatalf("expected genuine English post to return mostlyChinese=false")
	}

	englishLinkLabel := "[OpenAI Developer Release Notes](https://openai.com/blog)"
	if mostlyChinese(englishLinkLabel) {
		t.Fatalf("expected English markdown link label to return mostlyChinese=false")
	}
}

func TestUpsertViralSelfHealsDeletedCoverPath_918(t *testing.T) {
	resetViralCoverNegCacheForTest()
	t.Cleanup(resetViralCoverNegCacheForTest)

	imgCover := makeTaggedPNG(t, 'H')
	imgSlide := makeTaggedPNG(t, 'S')
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		if strings.Contains(r.URL.Path, "slide") {
			_, _ = w.Write(imgSlide)
			return
		}
		_, _ = w.Write(imgCover)
	}))
	defer upstream.Close()

	origGuard := viralCoverURLGuard
	viralCoverURLGuard = func(raw string) (*url.URL, bool) {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			return nil, false
		}
		return u, true
	}
	t.Cleanup(func() { viralCoverURLGuard = origGuard })

	srv, _ := setupTestServer(t, "")
	ctx := context.Background()

	// 1. Create initial viral item with a cover downloaded to disk.
	coverURL := upstream.URL + "/cover.png"
	item1, merged1, err := srv.upsertViralFromRequest(ctx, viralUpsertReq{
		Platform:     viral.PlatformWechatArticle,
		CanonicalKey: "wechat_article:heal:918",
		Title:        "封面自愈测试",
		CoverURL:     coverURL,
	}, "radar")
	if err != nil || merged1 || item1.CoverPath == "" {
		t.Fatalf("initial upsert failed: merged=%v coverPath=%q err=%v", merged1, item1.CoverPath, err)
	}
	if !viralMediaFileAlive(item1.CoverPath) {
		t.Fatalf("expected initial CoverPath to exist on disk: %q", item1.CoverPath)
	}

	// 2. Delete CoverPath from disk to simulate missing/corrupted local cache.
	deadPath := item1.CoverPath
	if err := os.Remove(deadPath); err != nil {
		t.Fatalf("remove deadPath: %v", err)
	}
	if viralMediaFileAlive(deadPath) {
		t.Fatalf("expected deadPath to be gone")
	}

	// 3. Re-upsert with CoverURL only -> must detect missing disk file and re-download CoverPath!
	item2, merged2, err := srv.upsertViralFromRequest(ctx, viralUpsertReq{
		Platform:     viral.PlatformWechatArticle,
		CanonicalKey: "wechat_article:heal:918",
		Title:        "封面自愈测试",
		CoverURL:     coverURL,
	}, "radar")
	if err != nil || !merged2 {
		t.Fatalf("re-upsert failed: merged=%v err=%v", merged2, err)
	}
	if !viralMediaFileAlive(item2.CoverPath) {
		t.Fatalf("expected healed CoverPath alive on disk, got %q", item2.CoverPath)
	}

	// 4. Delete again and re-upsert with RemoteImageURLs containing a Live Photo stodownload + valid slide:
	// stodownload must be skipped and CoverPath must heal from slide image!
	_ = os.Remove(item2.CoverPath)
	item3, _, err := srv.upsertViralFromRequest(ctx, viralUpsertReq{
		Platform:     viral.PlatformWechatArticle,
		CanonicalKey: "wechat_article:heal:918",
		Title:        "封面自愈测试",
		RemoteImageURLs: []string{
			"https://318.wxapp.tc.qq.com/318/20304/stodownload?m=skipme&filekey=123",
			upstream.URL + "/slide1.png",
		},
	}, "radar")
	if err != nil {
		t.Fatalf("re-upsert with RemoteImageURLs failed: %v", err)
	}
	if len(item3.ImagePaths) != 1 || !viralMediaFileAlive(item3.ImagePaths[0]) {
		t.Fatalf("expected 1 healed slide image (skipping stodownload), got %v", item3.ImagePaths)
	}
	if item3.CoverPath != item3.ImagePaths[0] || !viralMediaFileAlive(item3.CoverPath) {
		t.Fatalf("expected CoverPath healed from imgPaths[0] %q, got %q", item3.ImagePaths[0], item3.CoverPath)
	}
}
