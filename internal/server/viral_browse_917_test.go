package server

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/store"
	"github.com/yang0/handraw-client/internal/viral"
)

func TestViralCloudMetadataPreservationAndArchiveCount_917(t *testing.T) {
	s, cancel := setupTestServer(t, "")
	defer cancel()
	h := s.Handler()

	// 1. Open cloud item preserves followers, shares, mediaUrls, rank, growthPct (string "+245%").
	openRR := doReq(t, h, s.Token, http.MethodPost, "/api/viral/cloud/open-item", map[string]any{
		"id":          "cloud_lowfan_1",
		"platform":    "xiaohongshu",
		"contentType": "note",
		"title":       "500粉素人爆款拆解",
		"summary":     "赞粉比超 10 倍",
		"authorName":  "素人小黑马",
		"coverUrl":    "https://cdn.example.com/c1.jpg",
		"mediaUrls":   []string{"https://cdn.example.com/m1.jpg", "https://cdn.example.com/m2.jpg"},
		"sourceUrl":   "https://www.xiaohongshu.com/explore/66ab99990000111122223333",
		"rank":        2,
		"metrics": map[string]any{
			"views":     38000,
			"likes":     5400,
			"collects":  2100,
			"comments":  320,
			"shares":    480,
			"followers": 510,
			"growthPct": "+245%",
		},
	})
	if openRR.Code != http.StatusOK {
		t.Fatalf("open-item failed: %d %s", openRR.Code, openRR.Body.String())
	}
	var openResp struct {
		OK   bool            `json:"ok"`
		Post viral.RadarPost `json:"post"`
	}
	if err := json.Unmarshal(openRR.Body.Bytes(), &openResp); err != nil || !openResp.OK {
		t.Fatalf("decode open-item: %v %s", err, openRR.Body.String())
	}
	if openResp.Post.Metrics.Followers != 510 || openResp.Post.Metrics.Shares != 480 || openResp.Post.Rank != 2 || openResp.Post.GrowthPct != 245 {
		t.Fatalf("open-item lost metadata: %+v", openResp.Post)
	}
	if len(openResp.Post.MediaURLs) != 3 {
		t.Fatalf("expected 3 mediaUrls (cover + 2 media), got %+v", openResp.Post.MediaURLs)
	}

	// 2. Save cloud item to Vault preserves metrics.followers, shares, rank, growthPct & extra.mediaUrls.
	// Use a local httptest server for cover/media so test never makes real external HTTP calls.
	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer imgSrv.Close()

	saveRR := doReq(t, h, s.Token, http.MethodPost, "/api/viral/cloud/save-item", map[string]any{
		"id":          "cloud_lowfan_save",
		"platform":    "douyin",
		"contentType": "video",
		"title":       "低粉高赞视频样本",
		"summary":     "1000粉产出2万赞",
		"authorName":  "黑马作者",
		"coverUrl":    imgSrv.URL + "/cover.jpg",
		"mediaUrls":   []string{imgSrv.URL + "/g1.jpg", imgSrv.URL + "/g2.jpg"},
		"sourceUrl":   "https://www.douyin.com/video/7412345678901234567",
		"rank":        5,
		"growthPct":   180.5,
		"metrics": map[string]any{
			"views":     120000,
			"likes":     21000,
			"shares":    1900,
			"followers": 980,
		},
	})
	if saveRR.Code != http.StatusOK {
		t.Fatalf("save-item failed: %d %s", saveRR.Code, saveRR.Body.String())
	}
	var saveResp struct {
		OK   bool       `json:"ok"`
		Item viral.Item `json:"item"`
	}
	if err := json.Unmarshal(saveRR.Body.Bytes(), &saveResp); err != nil || !saveResp.OK {
		t.Fatalf("decode save-item: %v %s", err, saveRR.Body.String())
	}
	if saveResp.Item.Metrics.Followers != 980 || saveResp.Item.Metrics.Shares != 1900 || saveResp.Item.Metrics.Rank != 5 || saveResp.Item.Metrics.GrowthPct != 180.5 {
		t.Fatalf("save-item lost metrics: %+v", saveResp.Item.Metrics)
	}
	if saveResp.Item.Extra == nil || saveResp.Item.Extra["mediaUrls"] == nil {
		t.Fatalf("expected extra.mediaUrls preserved, got %+v", saveResp.Item.Extra)
	}

	// 3. GET /api/viral/cloud/archive?sync=0&limit=1 returns accurate summary.totalArchives across ALL local archives.
	now := time.Now().UTC()
	for idx, key := range []string{"rank.wechat_10w|A|2026-12-20", "rank.xhs_hot|B|2026-12-21", "rank.douyin_hot|C|2026-12-22"} {
		if err := s.DB.PutViralArchiveVersion(store.ViralArchiveVersion{
			CacheKey:  key,
			Action:    "rank.wechat_10w",
			Label:     "测试榜",
			Payload:   json.RawMessage(`{"items":[{"id":"x"}]}`),
			ItemCount: 10 + idx,
			FetchedAt: now.Add(time.Duration(-idx) * time.Hour).Format(time.RFC3339),
			ExpiresAt: now.Add(12 * time.Hour).Format(time.RFC3339),
		}); err != nil {
			t.Fatalf("seed archive %d: %v", idx, err)
		}
	}
	archRR := doReq(t, h, s.Token, http.MethodGet, "/api/viral/cloud/archive?sync=0&limit=1", nil)
	if archRR.Code != http.StatusOK {
		t.Fatalf("archive list failed: %d %s", archRR.Code, archRR.Body.String())
	}
	var archResp struct {
		OK      bool `json:"ok"`
		Summary struct {
			TotalArchives int `json:"totalArchives"`
			LocalCount    int `json:"localCount"`
			TotalItems    int `json:"totalItems"`
		} `json:"summary"`
		Items []json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(archRR.Body.Bytes(), &archResp); err != nil {
		t.Fatalf("decode archive resp: %v", err)
	}
	if len(archResp.Items) != 1 {
		t.Fatalf("expected limit=1 to slice items to 1, got %d", len(archResp.Items))
	}
	if archResp.Summary.TotalArchives != 3 || archResp.Summary.LocalCount != 3 || archResp.Summary.TotalItems != 33 {
		t.Fatalf("expected accurate summary across all 3 archives (totalItems=33), got %+v", archResp.Summary)
	}
}

func TestViralVaultCacheFilteringSortingPagination_917(t *testing.T) {
	s, cancel := setupTestServer(t, "")
	defer cancel()
	h := s.Handler()

	items := []viral.Item{
		{
			ID:          "v_1",
			Platform:    viral.PlatformXiaohongshu,
			ContentType: viral.ContentNote,
			Title:       "最早发布但刚更新",
			PublishedAt: "2026-11-01T10:00:00Z",
			CapturedAt:  "2026-12-20T10:00:00Z",
			Metrics:     viral.Metrics{Likes: 100},
			Analysis:    &viral.Analysis{HookFormula: "反常识数字钩子"},
		},
		{
			ID:          "v_2",
			Platform:    viral.PlatformDouyin,
			ContentType: viral.ContentVideo,
			Title:       "最新发布有口播无拆解",
			PublishedAt: "2026-12-24T08:00:00Z",
			CapturedAt:  "2026-12-24T09:00:00Z",
			Metrics:     viral.Metrics{Likes: 500},
			Transcript:  &viral.Transcript{RawText: "大家好今天分享三个效率工具"},
		},
		{
			ID:          "v_3",
			Platform:    viral.PlatformYouTube,
			ContentType: viral.ContentVideo,
			Title:       "无发布时间回退CapturedAt且有分段口播和拆解",
			CapturedAt:  "2026-12-15T12:00:00Z",
			Metrics:     viral.Metrics{Likes: 300},
			Transcript:  &viral.Transcript{Segments: []viral.TranscriptSegment{{StartMs: 0, EndMs: 3000, Text: "第一句"}}},
			Analysis:    &viral.Analysis{WhyItWorked: "痛点切入精准"},
		},
		{
			ID:          "v_4",
			Platform:    viral.PlatformWechatArticle,
			ContentType: viral.ContentArticle,
			Title:       "中间发布纯文章",
			PublishedAt: "2026-12-10T06:00:00Z",
			CapturedAt:  "2026-12-11T06:00:00Z",
			Metrics:     viral.Metrics{Likes: 200},
		},
	}
	for _, it := range items {
		if _, err := s.saveViralItem(it); err != nil {
			t.Fatalf("save %s: %v", it.ID, err)
		}
	}

	// 1. Cache populates on first load and serves subsequent reads until invalidated
	first := s.loadAllViralItems()
	if len(first) != 4 {
		t.Fatalf("expected 4 items, got %d", len(first))
	}
	s.viralCacheMu.RLock()
	cachedValid := s.viralCacheValid
	cachedGen := s.viralCacheGen
	s.viralCacheMu.RUnlock()
	if !cachedValid || cachedGen == 0 {
		t.Fatalf("expected viral index cache valid after loadAllViralItems")
	}

	// Writing a non-viral doc must NOT invalidate viralCacheGen / viralCacheItems (#958).
	s.viralCacheMu.RLock()
	genBeforeNonViral := s.viralCacheGen
	itemsBeforeNonViral := len(s.viralCacheItems)
	s.viralCacheMu.RUnlock()
	if err := s.DB.PutDoc(&store.Doc{Kind: "canvas", ID: "cv_unrelated_958", Name: "无关画布"}); err != nil {
		t.Fatalf("put non-viral doc: %v", err)
	}
	if err := s.DB.PutDoc(&store.Doc{Kind: "article_meta", ID: "am_unrelated_958", Name: "无关文章"}); err != nil {
		t.Fatalf("put article_meta doc: %v", err)
	}
	_ = s.loadAllViralItems()
	s.viralCacheMu.RLock()
	genAfterNonViral := s.viralCacheGen
	validAfterNonViral := s.viralCacheValid
	itemsAfterNonViral := len(s.viralCacheItems)
	s.viralCacheMu.RUnlock()
	if !validAfterNonViral || genAfterNonViral != genBeforeNonViral || itemsAfterNonViral != itemsBeforeNonViral {
		t.Fatalf("non-viral doc write must not invalidate viral cache: before=(gen=%d,len=%d) after=(valid=%v,gen=%d,len=%d)",
			genBeforeNonViral, itemsBeforeNonViral, validAfterNonViral, genAfterNonViral, itemsAfterNonViral)
	}

	// Direct DB.PutDoc for kind=viral (bypassing saveViralItem) invalidates via DocsKindVersion("viral").
	raw5, _ := json.Marshal(viral.Item{
		ID:          "v_5",
		Platform:    viral.PlatformBilibili,
		ContentType: viral.ContentVideo,
		Title:       "直接写入DB条目",
		PublishedAt: "2026-12-25T01:00:00Z",
		CapturedAt:  "2026-12-25T01:00:00Z",
	})
	if err := s.DB.PutDoc(&store.Doc{Kind: viralDocKind, ID: "v_5", Name: "v_5", Data: raw5}); err != nil {
		t.Fatalf("direct PutDoc: %v", err)
	}
	afterDirectPut := s.loadAllViralItems()
	if len(afterDirectPut) != 5 {
		t.Fatalf("expected cache invalidation on direct PutDoc -> 5 items, got %d", len(afterDirectPut))
	}
	s.viralCacheMu.RLock()
	genAfterViral := s.viralCacheGen
	s.viralCacheMu.RUnlock()
	if genAfterViral <= genBeforeNonViral {
		t.Fatalf("expected viralCacheGen bumped after viral PutDoc: before=%d after=%d", genBeforeNonViral, genAfterViral)
	}

	// Delete via API invalidates cache
	delRR := doReq(t, h, s.Token, http.MethodDelete, "/api/viral/v_5", nil)
	if delRR.Code != http.StatusOK {
		t.Fatalf("delete v_5 failed: %d %s", delRR.Code, delRR.Body.String())
	}
	if len(s.loadAllViralItems()) != 4 {
		t.Fatalf("expected cache invalidation on delete -> 4 items")
	}

	// 2. sort=published orders by PublishedAt desc with CapturedAt fallback: v_2 (12-24) > v_3 (12-15 fallback) > v_4 (12-10) > v_1 (11-01)
	pubRR := doReq(t, h, s.Token, http.MethodGet, "/api/viral?sort=published", nil)
	if pubRR.Code != http.StatusOK {
		t.Fatalf("sort=published failed: %d %s", pubRR.Code, pubRR.Body.String())
	}
	var pubResp struct {
		Items         []viral.Item   `json:"items"`
		Total         int            `json:"total"`
		FilteredTotal int            `json:"filteredTotal"`
		Offset        int            `json:"offset"`
		Limit         int            `json:"limit"`
		HasMore       bool           `json:"hasMore"`
		DigestStats   map[string]int `json:"digestStats"`
	}
	if err := json.Unmarshal(pubRR.Body.Bytes(), &pubResp); err != nil {
		t.Fatalf("decode pubResp: %v", err)
	}
	wantOrder := []string{"v_2", "v_3", "v_4", "v_1"}
	if len(pubResp.Items) != 4 || pubResp.Total != 4 || pubResp.FilteredTotal != 4 || pubResp.Offset != 0 || pubResp.Limit != 0 || pubResp.HasMore {
		t.Fatalf("unexpected unpaginated response: total=%d filtered=%d offset=%d limit=%d hasMore=%v len=%d",
			pubResp.Total, pubResp.FilteredTotal, pubResp.Offset, pubResp.Limit, pubResp.HasMore, len(pubResp.Items))
	}
	for i, id := range wantOrder {
		if pubResp.Items[i].ID != id {
			t.Fatalf("sort=published pos %d: want %s, got %s", i, id, pubResp.Items[i].ID)
		}
	}
	if pubResp.DigestStats["hasTranscript"] != 2 || pubResp.DigestStats["analyzed"] != 2 {
		t.Fatalf("unexpected digestStats: %+v", pubResp.DigestStats)
	}

	// 3. hasTranscript=1 and analyzed=1 filters
	trRR := doReq(t, h, s.Token, http.MethodGet, "/api/viral?hasTranscript=1", nil)
	var trResp struct {
		Items         []viral.Item `json:"items"`
		Total         int          `json:"total"`
		FilteredTotal int          `json:"filteredTotal"`
	}
	_ = json.Unmarshal(trRR.Body.Bytes(), &trResp)
	if trResp.FilteredTotal != 2 || len(trResp.Items) != 2 || trResp.Total != 4 {
		t.Fatalf("expected hasTranscript=1 -> 2/4 items, got %+v", trResp)
	}

	anaRR := doReq(t, h, s.Token, http.MethodGet, "/api/viral?analyzed=1", nil)
	var anaResp struct {
		Items         []viral.Item `json:"items"`
		FilteredTotal int          `json:"filteredTotal"`
	}
	_ = json.Unmarshal(anaRR.Body.Bytes(), &anaResp)
	if anaResp.FilteredTotal != 2 || len(anaResp.Items) != 2 {
		t.Fatalf("expected analyzed=1 -> 2 items, got %+v", anaResp)
	}

	bothRR := doReq(t, h, s.Token, http.MethodGet, "/api/viral?hasTranscript=1&analyzed=1", nil)
	var bothResp struct {
		Items         []viral.Item `json:"items"`
		FilteredTotal int          `json:"filteredTotal"`
	}
	_ = json.Unmarshal(bothRR.Body.Bytes(), &bothResp)
	if bothResp.FilteredTotal != 1 || bothResp.Items[0].ID != "v_3" {
		t.Fatalf("expected hasTranscript+analyzed -> v_3, got %+v", bothResp)
	}

	// 4. Pagination: offset=1&limit=2 on sort=published -> [v_3, v_4], hasMore=true
	p1RR := doReq(t, h, s.Token, http.MethodGet, "/api/viral?sort=published&offset=1&limit=2", nil)
	var p1Resp struct {
		Items         []viral.Item `json:"items"`
		Total         int          `json:"total"`
		FilteredTotal int          `json:"filteredTotal"`
		Offset        int          `json:"offset"`
		Limit         int          `json:"limit"`
		HasMore       bool         `json:"hasMore"`
	}
	_ = json.Unmarshal(p1RR.Body.Bytes(), &p1Resp)
	if len(p1Resp.Items) != 2 || p1Resp.Items[0].ID != "v_3" || p1Resp.Items[1].ID != "v_4" || p1Resp.Total != 4 || p1Resp.FilteredTotal != 4 || p1Resp.Offset != 1 || p1Resp.Limit != 2 || !p1Resp.HasMore {
		t.Fatalf("unexpected page 1 response: %+v", p1Resp)
	}

	// Final page: offset=3&limit=2 -> [v_1], hasMore=false
	p2RR := doReq(t, h, s.Token, http.MethodGet, "/api/viral?sort=published&offset=3&limit=2", nil)
	var p2Resp struct {
		Items   []viral.Item `json:"items"`
		HasMore bool         `json:"hasMore"`
	}
	_ = json.Unmarshal(p2RR.Body.Bytes(), &p2Resp)
	if len(p2Resp.Items) != 1 || p2Resp.Items[0].ID != "v_1" || p2Resp.HasMore {
		t.Fatalf("unexpected final page response: %+v", p2Resp)
	}
}

func TestViralRadarPostsHTTPFiltersAndEnrichment_917(t *testing.T) {
	s, cancel := setupTestServer(t, "")
	defer cancel()
	h := s.Handler()
	r := s.viralRadar()

	// Seed an account with LearnTags & Followers via HTTP API
	addRR := doReq(t, h, s.Token, http.MethodPost, "/api/viral/radar/accounts", map[string]any{
		"text":  "https://www.douyin.com/user/MS4wLjABAAAA917testaccount",
		"group": "AI工具",
	})
	if addRR.Code != http.StatusOK {
		t.Fatalf("add account: %d %s", addRR.Code, addRR.Body.String())
	}
	var addOut struct {
		Added []viral.RadarAccount `json:"added"`
	}
	_ = json.Unmarshal(addRR.Body.Bytes(), &addOut)
	accID := addOut.Added[0].ID

	patchRR := doReq(t, h, s.Token, http.MethodPatch, "/api/viral/radar/accounts/"+accID, map[string]any{
		"learnTags": []string{"学钩子", "学选题"},
	})
	if patchRR.Code != http.StatusOK {
		t.Fatalf("patch account: %d %s", patchRR.Code, patchRR.Body.String())
	}

	// Report 2 posts via IngestWorkerReport
	_, err := r.IngestWorkerReport(viral.RadarWorkerReport{
		AccountID: accID,
		Status:    viral.RadarStatusOK,
		Profile:   &viral.RadarWorkerProfile{Name: "测试号917", Followers: 6600},
		Posts: []viral.RadarWorkerPost{
			{
				ItemID:      "7491700000000000001",
				Title:       "普通视频A",
				FullText:    "完整脚本包含工作流自动化",
				SourceURL:   "https://www.douyin.com/video/7491700000000000001",
				ContentType: viral.ContentVideo,
				Metrics:     viral.Metrics{Likes: 200, Views: 5000, Comments: 15},
			},
			{
				ItemID:      "7491700000000000002",
				Title:       "普通图文B",
				SourceURL:   "https://www.douyin.com/note/7491700000000000002",
				ContentType: viral.ContentNote,
				Metrics:     viral.Metrics{Likes: 900, Views: 20000, Comments: 80},
			},
		},
	})
	if err != nil {
		t.Fatalf("ingest: %v", err)
	}

	// Query HTTP endpoint with contentType=image, unsaved=1, sort=likes
	rr := doReq(t, h, s.Token, http.MethodGet, "/api/viral/radar/posts?contentType=image&unsaved=1&sort=likes", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("radar posts failed: %d %s", rr.Code, rr.Body.String())
	}
	var listOut viral.RadarListResult
	if err := json.Unmarshal(rr.Body.Bytes(), &listOut); err != nil {
		t.Fatalf("decode listOut: %v", err)
	}
	if listOut.Total != 1 || listOut.Posts[0].Title != "普通图文B" {
		t.Fatalf("expected 普通图文B, got %+v", listOut.Posts)
	}
	if listOut.Posts[0].Metrics.Followers != 6600 || len(listOut.Posts[0].AccountLearnTags) != 2 {
		t.Fatalf("expected followers=6600 & 2 learnTags, got followers=%d tags=%+v",
			listOut.Posts[0].Metrics.Followers, listOut.Posts[0].AccountLearnTags)
	}

	// Query HTTP endpoint with hasFullText=1 & FullText search
	rrFull := doReq(t, h, s.Token, http.MethodGet, "/api/viral/radar/posts?hasFullText=1&q="+url.QueryEscape("工作流自动化"), nil)
	var fullOut viral.RadarListResult
	_ = json.Unmarshal(rrFull.Body.Bytes(), &fullOut)
	if fullOut.Total != 1 || fullOut.Posts[0].Title != "普通视频A" {
		t.Fatalf("expected 普通视频A via hasFullText+q, got %+v", fullOut.Posts)
	}
}

func makeTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x % 255), G: uint8(y % 255), B: 140, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestViralCoverProxyResizeCacheAndETag304_917(t *testing.T) {
	s, cancel := setupTestServer(t, "")
	defer cancel()
	h := s.Handler()

	bigPNG := makeTestPNG(t, 1000, 800)
	smallPNG := makeTestPNG(t, 200, 150)
	fakeAVIF := []byte{0x00, 0x00, 0x00, 0x1c, 'f', 't', 'y', 'p', 'a', 'v', 'i', 'f', 0x00, 0x00, 0x00, 0x00}

	var hits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/big.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(bigPNG)
		case "/small.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(smallPNG)
		case "/fake.avif":
			w.Header().Set("Content-Type", "image/avif")
			_, _ = w.Write(fakeAVIF)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()

	origGuard := viralCoverURLGuard
	viralCoverURLGuard = func(raw string) (*url.URL, bool) {
		u, err := url.Parse(raw)
		return u, err == nil
	}
	t.Cleanup(func() { viralCoverURLGuard = origGuard })

	doCover := func(path, ifNoneMatch string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8787"+path, nil)
		req.Host = "127.0.0.1:8787"
		req.Header.Set("X-Handraw-Token", s.Token)
		if ifNoneMatch != "" {
			req.Header.Set("If-None-Match", ifNoneMatch)
		}
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		return rr
	}

	// 1. Request big.png with ?w=520 -> downscales proportionally to 520x416 JPEG + caches on disk + sets ETag
	bigURL := upstream.URL + "/big.png"
	rr1 := doCover("/api/viral/cover?u="+url.QueryEscape(bigURL)+"&w=520", "")
	if rr1.Code != http.StatusOK {
		t.Fatalf("cover w=520 failed: %d %s", rr1.Code, rr1.Body.String())
	}
	if ct := rr1.Header().Get("Content-Type"); ct != "image/jpeg" {
		t.Fatalf("expected image/jpeg for resized cover, got %q", ct)
	}
	etag := rr1.Header().Get("ETag")
	if etag == "" {
		t.Fatalf("expected ETag header on resized cover")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(rr1.Body.Bytes()))
	if err != nil || format != "jpeg" || cfg.Width != 520 || cfg.Height != 416 {
		t.Fatalf("expected 520x416 jpeg, got %dx%d format=%q err=%v", cfg.Width, cfg.Height, format, err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 upstream fetch, got %d", hits.Load())
	}
	cacheDir, _, _ := viralCoverCachePaths(bigURL)
	thumbPath := viralCoverThumbPath(cacheDir, bigURL, 520)
	if st, err := os.Stat(thumbPath); err != nil || st.Size() == 0 {
		t.Fatalf("expected resized disk cache %s, err=%v", thumbPath, err)
	}

	// 2. Conditional GET with If-None-Match -> 304 Not Modified without upstream fetch
	rr304 := doCover("/api/viral/cover?u="+url.QueryEscape(bigURL)+"&w=520", etag)
	if rr304.Code != http.StatusNotModified || rr304.Body.Len() != 0 {
		t.Fatalf("expected 304 empty body, got %d len=%d", rr304.Code, rr304.Body.Len())
	}
	if hits.Load() != 1 {
		t.Fatalf("expected zero additional upstream fetches on 304, got %d", hits.Load())
	}

	// 3. Width clamped to [120..1200]: w=50 -> 120px wide
	rrClamp := doCover("/api/viral/cover?u="+url.QueryEscape(bigURL)+"&w=50", "")
	cfgClamp, _, err := image.DecodeConfig(bytes.NewReader(rrClamp.Body.Bytes()))
	if err != nil || cfgClamp.Width != 120 {
		t.Fatalf("expected clamped width 120, got %dx%d err=%v", cfgClamp.Width, cfgClamp.Height, err)
	}

	// 4. Omitting w serves exact original PNG bytes + ETag/304
	rrOrig := doCover("/api/viral/cover?u="+url.QueryEscape(bigURL), "")
	if rrOrig.Code != http.StatusOK || !bytes.Equal(rrOrig.Body.Bytes(), bigPNG) {
		t.Fatalf("expected exact original PNG bytes when w omitted")
	}
	origETag := rrOrig.Header().Get("ETag")
	rrOrig304 := doCover("/api/viral/cover?u="+url.QueryEscape(bigURL), origETag)
	if rrOrig304.Code != http.StatusNotModified {
		t.Fatalf("expected 304 on original cover with matching ETag, got %d", rrOrig304.Code)
	}

	// 5. Small image (200x150) with w=520 skips upscale and returns original bytes
	smallURL := upstream.URL + "/small.png"
	rrSmall := doCover("/api/viral/cover?u="+url.QueryEscape(smallURL)+"&w=520", "")
	if rrSmall.Code != http.StatusOK || rrSmall.Header().Get("Content-Type") != "image/png" || !bytes.Equal(rrSmall.Body.Bytes(), smallPNG) {
		t.Fatalf("expected small image served unscaled as original PNG, got %d ct=%s", rrSmall.Code, rrSmall.Header().Get("Content-Type"))
	}

	// 6. Unsupported format (fake AVIF) with w=520 falls back gracefully to original bytes
	avifURL := upstream.URL + "/fake.avif"
	rrAvif := doCover("/api/viral/cover?u="+url.QueryEscape(avifURL)+"&w=520", "")
	if rrAvif.Code != http.StatusOK || !bytes.Equal(rrAvif.Body.Bytes(), fakeAVIF) {
		t.Fatalf("expected graceful fallback to original bytes for unsupported format, got %d", rrAvif.Code)
	}
}
