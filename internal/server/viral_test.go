package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/viral"
)

func makeTinyJPEGDataURL(t *testing.T) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.Set(0, 0, color.RGBA{R: 180, G: 60, B: 40, A: 255})
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestViralVaultClipDedupAndRemixLinkage(t *testing.T) {
	s, cancel := setupTestServer(t, "")
	defer cancel()
	h := s.Handler()
	clipTok := settings.EnsureClipToken()
	tinyImg := makeTinyJPEGDataURL(t)

	// 1. Clip a Xiaohongshu note using X-Handraw-Clip-Token (no X-Handraw-Token required).
	clipBody, _ := json.Marshal(map[string]any{
		"platform":   "xiaohongshu",
		"title":      "小红书爆款封面公式",
		"summary":    "三步做出高点击封面",
		"sourceUrl":  "https://www.xiaohongshu.com/explore/66ab1234567890abcdef1234?xsec_token=secret123",
		"authorName": "手绘博主",
		"likes":      "1.5万",
		"collects":   "8200",
		"comments":   "310",
		"images":     []string{tinyImg},
	})
	req := httptest.NewRequest("POST", "http://127.0.0.1/api/viral/clip", bytes.NewReader(clipBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Handraw-Clip-Token", clipTok)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != 200 {
		t.Fatalf("viral clip failed: %d %s", rr.Code, rr.Body.String())
	}
	var clipResp struct {
		OK     bool `json:"ok"`
		Merged bool `json:"merged"`
		Item   struct {
			ID           string   `json:"id"`
			CanonicalKey string   `json:"canonicalKey"`
			CoverPath    string   `json:"coverPath"`
			ImagePaths   []string `json:"imagePaths"`
			Metrics      struct {
				Likes    int64 `json:"likes"`
				Collects int64 `json:"collects"`
			} `json:"metrics"`
		} `json:"item"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &clipResp); err != nil || !clipResp.OK || clipResp.Merged {
		t.Fatalf("unexpected clip response: %s", rr.Body.String())
	}
	if clipResp.Item.CanonicalKey != "xhs:66ab1234567890abcdef1234" || clipResp.Item.Metrics.Likes != 15000 || len(clipResp.Item.ImagePaths) != 1 {
		t.Fatalf("unexpected item: %+v", clipResp.Item)
	}
	if _, err := os.Stat(clipResp.Item.CoverPath); err != nil {
		t.Fatalf("expected persisted cover file on disk: %v", err)
	}

	// 2. Clip the same note again with updated likes and different tracking param -> merges cleanly.
	clipBody2, _ := json.Marshal(map[string]any{
		"platform":  "xiaohongshu",
		"sourceUrl": "https://www.xiaohongshu.com/explore/66ab1234567890abcdef1234?spm=other",
		"likes":     "2.1万",
	})
	req2 := httptest.NewRequest("POST", "http://127.0.0.1/api/viral/clip", bytes.NewReader(clipBody2))
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set("X-Handraw-Clip-Token", clipTok)
	rr2 := httptest.NewRecorder()
	h.ServeHTTP(rr2, req2)
	if rr2.Code != 200 {
		t.Fatalf("second clip failed: %d %s", rr2.Code, rr2.Body.String())
	}
	var clipResp2 struct {
		Merged bool `json:"merged"`
		Item   struct {
			ID      string `json:"id"`
			Metrics struct {
				Likes int64 `json:"likes"`
			} `json:"metrics"`
		} `json:"item"`
	}
	_ = json.Unmarshal(rr2.Body.Bytes(), &clipResp2)
	if !clipResp2.Merged || clipResp2.Item.ID != clipResp.Item.ID || clipResp2.Item.Metrics.Likes != 21000 {
		t.Fatalf("expected canonical merge with updated likes, got %+v", clipResp2)
	}

	// 3. Test clipRemix passing social metrics + saving from remix temp cache into durable viral media.
	remixBody, _ := json.Marshal(map[string]any{
		"title":      "复刻测试笔记",
		"text":       "复刻正文描述",
		"sourceUrl":  "https://www.xiaohongshu.com/explore/99cd1234567890abcdef9999",
		"authorName": "复刻原作者",
		"likes":      "3.2万",
		"collects":   "9100",
		"images":     []string{tinyImg},
	})
	rReq := httptest.NewRequest("POST", "http://127.0.0.1/api/inspirations/clip/remix", bytes.NewReader(remixBody))
	rReq.Header.Set("Content-Type", "application/json")
	rReq.Header.Set("X-Handraw-Clip-Token", clipTok)
	rRR := httptest.NewRecorder()
	h.ServeHTTP(rRR, rReq)
	if rRR.Code != 200 {
		t.Fatalf("clipRemix failed: %d %s", rRR.Code, rRR.Body.String())
	}
	takeRR := doReq(t, h, s.Token, "POST", "/api/remix/take", map[string]any{})
	var taken struct {
		Note struct {
			Refs       []string `json:"refs"`
			AuthorName string   `json:"authorName"`
			Metrics    struct {
				Likes    int64 `json:"likes"`
				Collects int64 `json:"collects"`
			} `json:"metrics"`
		} `json:"note"`
	}
	if err := json.Unmarshal(takeRR.Body.Bytes(), &taken); err != nil || taken.Note.Metrics.Likes != 32000 || len(taken.Note.Refs) != 1 {
		t.Fatalf("expected remix note with social metrics, got %s", takeRR.Body.String())
	}

	// Persist remix note to viral vault via localImagePaths -> copied out of cache/note-remix into viral-media.
	saveRR := doReq(t, h, s.Token, "POST", "/api/viral", map[string]any{
		"platform":        "xiaohongshu",
		"title":           "复刻测试笔记",
		"rawText":         "复刻正文描述",
		"sourceUrl":       "https://www.xiaohongshu.com/explore/99cd1234567890abcdef9999",
		"authorName":      taken.Note.AuthorName,
		"localImagePaths": taken.Note.Refs,
		"ingestMode":      "remix",
		"metrics":         map[string]any{"likes": 32000, "collects": 9100},
	})
	if saveRR.Code != 200 {
		t.Fatalf("save from remix failed: %d %s", saveRR.Code, saveRR.Body.String())
	}
	var saved struct {
		Item struct {
			ID        string `json:"id"`
			CoverPath string `json:"coverPath"`
		} `json:"item"`
	}
	_ = json.Unmarshal(saveRR.Body.Bytes(), &saved)
	if !strings.HasPrefix(filepath.Clean(saved.Item.CoverPath), filepath.Clean(appdir.ViralMedia())) {
		t.Fatalf("expected cover copied into durable viral-media dir, got %q", saved.Item.CoverPath)
	}

	// 4. Open viral item back into remix workbench.
	openRR := doReq(t, h, s.Token, "POST", "/api/viral/"+saved.Item.ID+"/open-remix", map[string]any{})
	if openRR.Code != 200 {
		t.Fatalf("open-remix failed: %d %s", openRR.Code, openRR.Body.String())
	}
}

func TestViralRadarAPIWorkerAndVaultPersistence(t *testing.T) {
	s, cancel := setupTestServer(t, "")
	defer cancel()
	h := s.Handler()
	clipTok := settings.EnsureClipToken()

	// 1. Add a Douyin benchmark creator via batch text endpoint.
	addRR := doReq(t, h, s.Token, "POST", "/api/viral/radar/accounts", map[string]any{
		"text":  "推荐对标 https://www.douyin.com/user/MS4wLjABAAAA9876543210abcdef",
		"group": "AI工具",
	})
	if addRR.Code != 200 {
		t.Fatalf("add radar account failed: %d %s", addRR.Code, addRR.Body.String())
	}
	var addResp struct {
		OK    bool `json:"ok"`
		Added []struct {
			ID       string `json:"id"`
			Platform string `json:"platform"`
			Engine   string `json:"engine"`
		} `json:"added"`
	}
	if err := json.Unmarshal(addRR.Body.Bytes(), &addResp); err != nil || len(addResp.Added) != 1 || addResp.Added[0].Platform != "douyin" {
		t.Fatalf("unexpected add response: %s", addRR.Body.String())
	}
	accID := addResp.Added[0].ID

	// 2. Chrome extension silent worker polls /api/viral/radar/worker/next using X-Handraw-Clip-Token.
	nextReq := httptest.NewRequest("GET", "http://127.0.0.1/api/viral/radar/worker/next?v=1.1.0", nil)
	nextReq.Header.Set("X-Handraw-Clip-Token", clipTok)
	nextRR := httptest.NewRecorder()
	h.ServeHTTP(nextRR, nextReq)
	if nextRR.Code != 200 || !strings.Contains(nextRR.Body.String(), accID) {
		t.Fatalf("worker/next failed: %d %s", nextRR.Code, nextRR.Body.String())
	}

	// 3. Extension worker reports 4 posts (1 breakout 4x outlier).
	repBody, _ := json.Marshal(map[string]any{
		"accountId":     accID,
		"status":        "ok",
		"workerVersion": "1.1.0",
		"profile":       map[string]any{"name": "测试抖音博主", "followers": 120000},
		"posts": []map[string]any{
			{"itemId": "7400000000000000001", "title": "常规作品1", "sourceUrl": "https://www.douyin.com/video/7400000000000000001", "metrics": map[string]any{"likes": 1000}},
			{"itemId": "7400000000000000002", "title": "常规作品2", "sourceUrl": "https://www.douyin.com/video/7400000000000000002", "metrics": map[string]any{"likes": 1100}},
			{"itemId": "7400000000000000003", "title": "常规作品3", "sourceUrl": "https://www.douyin.com/video/7400000000000000003", "metrics": map[string]any{"likes": 1200}},
			{"itemId": "7400000000000000004", "title": "超级黑马爆款", "sourceUrl": "https://www.douyin.com/video/7400000000000000004", "metrics": map[string]any{"likes": 5200}},
		},
	})
	repReq := httptest.NewRequest("POST", "http://127.0.0.1/api/viral/radar/worker/report", bytes.NewReader(repBody))
	repReq.Header.Set("Content-Type", "application/json")
	repReq.Header.Set("X-Handraw-Clip-Token", clipTok)
	repRR := httptest.NewRecorder()
	h.ServeHTTP(repRR, repReq)
	if repRR.Code != 200 {
		t.Fatalf("worker/report failed: %d %s", repRR.Code, repRR.Body.String())
	}

	// 4. Query onlyOutliers waterfall endpoint -> should isolate the breakout hit.
	outRR := doReq(t, h, s.Token, "GET", "/api/viral/radar/posts?onlyOutliers=1&limit=10", nil)
	if outRR.Code != 200 || !strings.Contains(outRR.Body.String(), "超级黑马爆款") {
		t.Fatalf("expected breakout hit in onlyOutliers feed, got %d %s", outRR.Code, outRR.Body.String())
	}
	var outResp struct {
		Posts []struct {
			ID           string  `json:"id"`
			OutlierRatio float64 `json:"outlierRatio"`
		} `json:"posts"`
	}
	_ = json.Unmarshal(outRR.Body.Bytes(), &outResp)
	if len(outResp.Posts) != 1 || outResp.Posts[0].OutlierRatio < 2.0 {
		t.Fatalf("expected 1 outlier post with ratio>=2, got %+v", outResp.Posts)
	}

	// 5. Save that breakout post permanently to Vault, then delete the radar account -> Vault item must survive!
	saveRR := doReq(t, h, s.Token, "POST", "/api/viral/radar/posts/"+outResp.Posts[0].ID+"/save", map[string]any{})
	if saveRR.Code != 200 {
		t.Fatalf("save radar post to vault failed: %d %s", saveRR.Code, saveRR.Body.String())
	}
	delRR := doReq(t, h, s.Token, "DELETE", "/api/viral/radar/accounts/"+accID, nil)
	if delRR.Code != 200 {
		t.Fatalf("delete radar account failed: %d %s", delRR.Code, delRR.Body.String())
	}
	vaultRR := doReq(t, h, s.Token, "GET", "/api/viral", nil)
	if vaultRR.Code != 200 || !strings.Contains(vaultRR.Body.String(), "超级黑马爆款") {
		t.Fatalf("expected saved viral vault item to survive radar account removal, got %s", vaultRR.Body.String())
	}

	// 6. Cover proxy SSRF guard + referer rules.
	badCover := doReq(t, h, s.Token, "GET", "/api/viral/cover?u=http://127.0.0.1:18520/secret.jpg", nil)
	if badCover.Code == 200 {
		t.Fatalf("expected loopback cover proxy request to be rejected, got 200")
	}
	if ref, direct := refererForViralCover("i1.hdslb.com"); ref != "https://www.bilibili.com/" || !direct {
		t.Fatalf("expected Bilibili CDN referer and direct mode, got ref=%q direct=%v", ref, direct)
	}
}

func TestViralTranslateAndMostlyChinese(t *testing.T) {
	if mostlyChinese("OpenAI releases new coding agent benchmark") {
		t.Fatalf("expected English sentence not to be detected as mostlyChinese")
	}
	if !mostlyChinese("GitHub 每日热门开源项目榜单更新") {
		t.Fatalf("expected Chinese sentence to be detected as mostlyChinese")
	}

	s, cancel := setupTestServer(t, "")
	defer cancel()
	h := s.Handler()

	// Chinese-only input should short-circuit immediately without needing an upstream LLM.
	rr := doReq(t, h, s.Token, "POST", "/api/viral/translate", map[string]any{
		"modelRef": "site:text",
		"items": []map[string]any{
			{"key": "k1", "title": "手绘风客户端更新说明", "summary": "支持一键翻译外文爆款信源"},
		},
	})
	if rr.Code != 200 {
		t.Fatalf("expected 200 for Chinese-only viral translate, got %d: %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		OK           bool `json:"ok"`
		Translations map[string]struct {
			TitleZh   string `json:"titleZh"`
			SummaryZh string `json:"summaryZh"`
		} `json:"translations"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil || !resp.OK {
		t.Fatalf("unexpected translate response: %s", rr.Body.String())
	}
	if resp.Translations["k1"].TitleZh != "手绘风客户端更新说明" {
		t.Fatalf("expected original Chinese title echoed back, got %+v", resp.Translations["k1"])
	}
}

func TestViralWechatRadarAndCoverReferer(t *testing.T) {
	if ref, direct := refererForViralCover("finder.video.qq.com"); ref != "https://channels.weixin.qq.com/" || !direct {
		t.Fatalf("expected Channels cover referer and direct mode, got ref=%q direct=%v", ref, direct)
	}
	if ref, direct := refererForViralCover("wx.qlogo.cn"); ref != "https://channels.weixin.qq.com/" || !direct {
		t.Fatalf("expected wx.qlogo.cn referer and direct mode, got ref=%q direct=%v", ref, direct)
	}

	s, cancel := setupTestServer(t, "")
	defer cancel()
	h := s.Handler()

	// Add a WeChat Official Account by name shorthand ("公众号:少数派").
	addRR := doReq(t, h, s.Token, "POST", "/api/viral/radar/accounts", map[string]any{
		"text":  "公众号:少数派",
		"group": "效率工具",
	})
	if addRR.Code != 200 {
		t.Fatalf("add wechat radar account failed: %d %s", addRR.Code, addRR.Body.String())
	}
	var addResp struct {
		Added []struct {
			ID       string `json:"id"`
			Platform string `json:"platform"`
			Engine   string `json:"engine"`
			Name     string `json:"name"`
		} `json:"added"`
	}
	if err := json.Unmarshal(addRR.Body.Bytes(), &addResp); err != nil || len(addResp.Added) != 1 {
		t.Fatalf("unexpected add wechat response: %s", addRR.Body.String())
	}
	if addResp.Added[0].Platform != "wechat_article" || addResp.Added[0].Engine != "extension" || addResp.Added[0].Name != "少数派" {
		t.Fatalf("unexpected wechat account fields: %+v", addResp.Added[0])
	}

	// Lease task via Chrome extension worker endpoint & ingest articles.
	clipTok := settings.EnsureClipToken()
	nextReq := httptest.NewRequest("GET", "http://127.0.0.1/api/viral/radar/worker/next?v=1.2.0", nil)
	nextReq.Header.Set("X-Handraw-Clip-Token", clipTok)
	nextRR := httptest.NewRecorder()
	h.ServeHTTP(nextRR, nextReq)
	if nextRR.Code != 200 || !strings.Contains(nextRR.Body.String(), addResp.Added[0].ID) {
		t.Fatalf("expected leased wechat task, got %d %s", nextRR.Code, nextRR.Body.String())
	}

	repBody, _ := json.Marshal(map[string]any{
		"accountId":     addResp.Added[0].ID,
		"status":        "ok",
		"workerVersion": "1.2.0",
		"profile": map[string]any{
			"name":           "少数派",
			"platformUserId": "MzA5MDU1OTk4MQ==",
			"avatarUrl":      "https://mmbiz.qpic.cn/avatar.jpg",
		},
		"posts": []map[string]any{
			{
				"itemId":    "2247510001_1",
				"title":     "公众号爆款结构拆解",
				"summary":   "深度拆解一篇 10w+ 公众号长文",
				"sourceUrl": "https://mp.weixin.qq.com/s/testArticleSlug1234",
				"coverUrl":  "https://mmbiz.qpic.cn/cover1.jpg",
			},
		},
	})
	repReq := httptest.NewRequest("POST", "http://127.0.0.1/api/viral/radar/worker/report", bytes.NewReader(repBody))
	repReq.Header.Set("Content-Type", "application/json")
	repReq.Header.Set("X-Handraw-Clip-Token", clipTok)
	repRR := httptest.NewRecorder()
	h.ServeHTTP(repRR, repReq)
	if repRR.Code != 200 {
		t.Fatalf("wechat worker report failed: %d %s", repRR.Code, repRR.Body.String())
	}

	postsRR := doReq(t, h, s.Token, "GET", "/api/viral/radar/posts?platform=wechat_article", nil)
	if postsRR.Code != 200 || !strings.Contains(postsRR.Body.String(), "公众号爆款结构拆解") {
		t.Fatalf("expected wechat radar post returned, got %d %s", postsRR.Code, postsRR.Body.String())
	}

	// Verify per-platform guardrail settings PUT + overview platformGuards readout.
	putRR := doReq(t, h, s.Token, "PUT", "/api/viral/radar/settings", map[string]any{
		"autoEnabled":        true,
		"retentionDays":      30,
		"maxPostsPerAccount": 60,
		"coverCacheMaxMB":    250,
		"platforms": map[string]any{
			"x_article": map[string]any{
				"enabled":         true,
				"intervalMinutes": 240,
				"maxPerHour":      5,
				"maxPerDay":       30,
				"minCooldownSec":  40,
				"maxCooldownSec":  80,
				"quietHours":      true,
				"circuitBreakMin": 120,
			},
		},
	})
	if putRR.Code != 200 || !strings.Contains(putRR.Body.String(), `"platformGuards"`) {
		t.Fatalf("expected per-platform settings saved with platformGuards, got %d %s", putRR.Code, putRR.Body.String())
	}
	ovRR := doReq(t, h, s.Token, "GET", "/api/viral/radar/overview", nil)
	if ovRR.Code != 200 || !strings.Contains(ovRR.Body.String(), `"wechat_channels"`) || !strings.Contains(ovRR.Body.String(), `"maxPerHour":5`) {
		t.Fatalf("expected overview to return customized per-platform policy and guards, got %d %s", ovRR.Code, ovRR.Body.String())
	}
}

func TestViralVideoProxyAndVaultVideoPersistence(t *testing.T) {
	s, cancel := setupTestServer(t, "")
	defer cancel()
	h := s.Handler()

	// 1. SSRF guard must reject loopback / private IPs on /api/viral/video.
	badVid := doReq(t, h, s.Token, "GET", "/api/viral/video?u=http://127.0.0.1:18520/secret.mp4", nil)
	if badVid.Code != 403 {
		t.Fatalf("expected loopback video proxy request to be rejected with 403, got %d", badVid.Code)
	}
	badPriv := doReq(t, h, s.Token, "GET", "/api/viral/video?u=http://192.168.1.10/a.mp4", nil)
	if badPriv.Code != 403 {
		t.Fatalf("expected private IP video proxy request to be rejected with 403, got %d", badPriv.Code)
	}

	// 2. Video CDN Referer routing for Xiaohongshu / Douyin / Bilibili / X.
	if ref, direct := refererForViralCover("sns-video-bd.xhscdn.com"); ref != "https://www.xiaohongshu.com/" || !direct {
		t.Fatalf("expected XHS video CDN referer, got ref=%q direct=%v", ref, direct)
	}
	if ref, direct := refererForViralCover("v3-web.douyinvod.com"); ref != "https://www.douyin.com/" || !direct {
		t.Fatalf("expected Douyin VOD referer, got ref=%q direct=%v", ref, direct)
	}

	// 3. Vault create preserves videoUrl and Xiaohongshu xsec_token.
	rr := doReq(t, h, s.Token, "POST", "/api/viral", map[string]any{
		"platform":    "xiaohongshu",
		"contentType": "video",
		"title":       "AI 建筑草图转概念视频",
		"sourceUrl":   "https://www.xiaohongshu.com/explore/6af6fbba000000002a029a3f?xsec_token=TOK123&xsec_source=pc_user",
		"videoUrl":    "https://sns-video-bd.xhscdn.com/stream/demo.mp4",
	})
	if rr.Code != 200 {
		t.Fatalf("create video vault item failed: %d %s", rr.Code, rr.Body.String())
	}
	body := rr.Body.String()
	if !strings.Contains(body, `"videoUrl":"https://sns-video-bd.xhscdn.com/stream/demo.mp4"`) || !strings.Contains(body, "xsec_token=TOK123") {
		t.Fatalf("expected videoUrl and xsec_token preserved in vault item, got %s", body)
	}
}

func TestViralClipLocalVideoUploadAndRangeServe(t *testing.T) {
	s, cancel := setupTestServer(t, "")
	defer cancel()
	h := s.Handler()
	clipTok := settings.EnsureClipToken()

	// 1. Clip a Xiaohongshu video note with topComments via clip token.
	clipBody, _ := json.Marshal(map[string]any{
		"platform":    "xiaohongshu",
		"contentType": "video",
		"title":       "缓存视频直存测试",
		"sourceUrl":   "https://www.xiaohongshu.com/explore/6af6fbba000000002a029a40?xsec_token=TOK999",
		"images":      []string{makeTinyJPEGDataURL(t)},
		"topComments": []map[string]any{
			{"author": "路人甲", "content": "这个教程太实用了！", "likes": 128},
			{"author": "路人甲", "content": "这个教程太实用了！", "likes": 128}, // duplicate filtered
			{"author": "", "content": "求参数模板", "likes": 45},
		},
	})
	reqClip := httptest.NewRequest("POST", "http://127.0.0.1/api/viral/clip", bytes.NewReader(clipBody))
	reqClip.Header.Set("Content-Type", "application/json")
	reqClip.Header.Set("X-Handraw-Clip-Token", clipTok)
	rrClip := httptest.NewRecorder()
	h.ServeHTTP(rrClip, reqClip)
	if rrClip.Code != 200 {
		t.Fatalf("viral clip failed: %d %s", rrClip.Code, rrClip.Body.String())
	}
	var clipResp struct {
		OK   bool `json:"ok"`
		Item struct {
			ID          string `json:"id"`
			TopComments []struct {
				Author  string `json:"author"`
				Content string `json:"content"`
				Likes   int64  `json:"likes"`
			} `json:"topComments"`
		} `json:"item"`
	}
	if err := json.Unmarshal(rrClip.Body.Bytes(), &clipResp); err != nil || clipResp.Item.ID == "" {
		t.Fatalf("decode clip resp: %v %s", err, rrClip.Body.String())
	}
	if len(clipResp.Item.TopComments) != 2 || clipResp.Item.TopComments[0].Author != "路人甲" || clipResp.Item.TopComments[0].Likes != 128 {
		t.Fatalf("expected 2 deduplicated topComments preserved, got %+v", clipResp.Item.TopComments)
	}

	// 2. Reject HTML error payload disguised as video upload.
	badReq := httptest.NewRequest("POST", "http://127.0.0.1/api/viral/clip/video?itemId="+url.QueryEscape(clipResp.Item.ID), strings.NewReader("<!DOCTYPE html><html>forbidden</html>"+strings.Repeat(" ", 2048)))
	badReq.Header.Set("Content-Type", "video/mp4")
	badReq.Header.Set("X-Handraw-Clip-Token", clipTok)
	rrBad := httptest.NewRecorder()
	h.ServeHTTP(rrBad, badReq)
	if rrBad.Code != 400 {
		t.Fatalf("expected HTML payload to be rejected with 400, got %d %s", rrBad.Code, rrBad.Body.String())
	}

	// 3. Upload valid MP4 header + bytes via clip token and attach to clipped item.
	mp4Bytes := make([]byte, 4096)
	copy(mp4Bytes[0:12], []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm'})
	upReq := httptest.NewRequest("POST", "http://127.0.0.1/api/viral/clip/video?durationSec=15&itemId="+url.QueryEscape(clipResp.Item.ID), bytes.NewReader(mp4Bytes))
	upReq.Header.Set("Content-Type", "video/mp4")
	upReq.Header.Set("X-Handraw-Clip-Token", clipTok)
	rrUp := httptest.NewRecorder()
	h.ServeHTTP(rrUp, upReq)
	if rrUp.Code != 200 {
		t.Fatalf("viral video upload failed: %d %s", rrUp.Code, rrUp.Body.String())
	}
	var upResp struct {
		OK        bool   `json:"ok"`
		VideoPath string `json:"videoPath"`
		Size      int64  `json:"size"`
		Item      struct {
			VideoPath   string `json:"videoPath"`
			ContentType string `json:"contentType"`
			Metrics     struct {
				DurationSec int `json:"durationSec"`
			} `json:"metrics"`
		} `json:"item"`
	}
	if err := json.Unmarshal(rrUp.Body.Bytes(), &upResp); err != nil {
		t.Fatalf("decode upload resp: %v", err)
	}
	if upResp.VideoPath == "" || upResp.Item.VideoPath != upResp.VideoPath || upResp.Size != 4096 || upResp.Item.Metrics.DurationSec != 15 {
		t.Fatalf("unexpected upload response: %+v", upResp)
	}
	if !strings.HasSuffix(upResp.VideoPath, ".mp4") || !isSubPathOf(appdir.ViralMedia(), upResp.VideoPath) {
		t.Fatalf("videoPath not persisted under ViralMedia: %s", upResp.VideoPath)
	}

	// 4. Local video must stream with 206 Partial Content via /files/local.
	rangeReq := httptest.NewRequest("GET", "http://127.0.0.1/files/local?p="+url.QueryEscape(upResp.VideoPath)+"&t="+url.QueryEscape(s.Token), nil)
	rangeReq.Header.Set("Range", "bytes=0-1023")
	rrRange := httptest.NewRecorder()
	h.ServeHTTP(rrRange, rangeReq)
	if rrRange.Code != 206 || rrRange.Body.Len() != 1024 {
		t.Fatalf("expected 206 Partial Content with 1024 bytes, got %d len=%d", rrRange.Code, rrRange.Body.Len())
	}

	// 5. Deleting the viral item removes the persisted local video file.
	rrDel := doReq(t, h, s.Token, "DELETE", "/api/viral/"+url.PathEscape(clipResp.Item.ID), nil)
	if rrDel.Code != 200 {
		t.Fatalf("delete viral item failed: %d %s", rrDel.Code, rrDel.Body.String())
	}
	if _, err := os.Stat(upResp.VideoPath); !os.IsNotExist(err) {
		t.Fatalf("expected deleted item's local video to be cleaned up, stat err=%v", err)
	}
}


func TestViralUploadImageAndManualCreate(t *testing.T) {
	s, cancel := setupTestServer(t, "")
	defer cancel()
	h := s.Handler()

	// 1. Reject invalid image bytes.
	badReq := httptest.NewRequest("POST", "http://127.0.0.1/api/viral/upload-image", strings.NewReader("not-an-image"))
	badReq.Header.Set("X-Handraw-Token", s.Token)
	badReq.Header.Set("Content-Type", "image/png")
	rrBad := httptest.NewRecorder()
	h.ServeHTTP(rrBad, badReq)
	if rrBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid image, got %d %s", rrBad.Code, rrBad.Body.String())
	}

	// 2. Upload two valid PNG images.
	pngBytes := tinyPNG(t)
	var paths []string
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest("POST", "http://127.0.0.1/api/viral/upload-image", bytes.NewReader(pngBytes))
		req.Header.Set("X-Handraw-Token", s.Token)
		req.Header.Set("Content-Type", "image/png")
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("upload image %d failed: %d %s", i, rr.Code, rr.Body.String())
		}
		var res struct {
			OK   bool   `json:"ok"`
			Path string `json:"path"`
			Size int    `json:"size"`
		}
		if err := json.Unmarshal(rr.Body.Bytes(), &res); err != nil {
			t.Fatalf("decode upload image resp: %v", err)
		}
		if !res.OK || res.Path == "" || !isSubPathOf(appdir.ViralMedia(), res.Path) {
			t.Fatalf("unexpected upload image resp: %+v", res)
		}
		paths = append(paths, res.Path)
	}

	// 3. Create manual gallery item without explicit contentType -> inferred as gallery.
	rrCreate := doReq(t, h, s.Token, "POST", "/api/viral", map[string]any{
		"title":           "本地多图爆款测试",
		"summary":         "这是可选简介",
		"rawText":         "这是可选简介",
		"platform":        "other",
		"localImagePaths": paths,
		"ingestMode":      "manual",
	})
	if rrCreate.Code != http.StatusOK {
		t.Fatalf("create gallery viral item failed: %d %s", rrCreate.Code, rrCreate.Body.String())
	}
	var createRes struct {
		OK   bool `json:"ok"`
		Item struct {
			ID          string   `json:"id"`
			ContentType string   `json:"contentType"`
			Title       string   `json:"title"`
			Summary     string   `json:"summary"`
			CoverPath   string   `json:"coverPath"`
			ImagePaths  []string `json:"imagePaths"`
			Metrics     struct {
				ImageCount int `json:"imageCount"`
			} `json:"metrics"`
		} `json:"item"`
	}
	if err := json.Unmarshal(rrCreate.Body.Bytes(), &createRes); err != nil {
		t.Fatalf("decode create resp: %v", err)
	}
	if createRes.Item.ContentType != "gallery" || len(createRes.Item.ImagePaths) != 2 || createRes.Item.CoverPath != paths[0] || createRes.Item.Metrics.ImageCount != 2 {
		t.Fatalf("unexpected gallery item: %+v", createRes.Item)
	}

	// 4. Upload video via X-Handraw-Token and create manual video item without explicit contentType -> inferred as video.
	mp4Bytes := make([]byte, 4096)
	copy(mp4Bytes[0:12], []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm'})
	vReq := httptest.NewRequest("POST", "http://127.0.0.1/api/viral/clip/video", bytes.NewReader(mp4Bytes))
	vReq.Header.Set("X-Handraw-Token", s.Token)
	vReq.Header.Set("Content-Type", "video/mp4")
	rrV := httptest.NewRecorder()
	h.ServeHTTP(rrV, vReq)
	if rrV.Code != http.StatusOK {
		t.Fatalf("upload video failed: %d %s", rrV.Code, rrV.Body.String())
	}
	var vRes struct {
		VideoPath string `json:"videoPath"`
	}
	_ = json.Unmarshal(rrV.Body.Bytes(), &vRes)
	rrVC := doReq(t, h, s.Token, "POST", "/api/viral", map[string]any{
		"title":       "本地视频爆款测试",
		"platform":    "other",
		"videoPath":   vRes.VideoPath,
		"durationSec": 42,
		"ingestMode":  "manual",
	})
	if rrVC.Code != http.StatusOK {
		t.Fatalf("create video viral item failed: %d %s", rrVC.Code, rrVC.Body.String())
	}
	var vcRes struct {
		Item struct {
			ContentType string `json:"contentType"`
			VideoPath   string `json:"videoPath"`
			Metrics     struct {
				DurationSec int `json:"durationSec"`
			} `json:"metrics"`
		} `json:"item"`
	}
	_ = json.Unmarshal(rrVC.Body.Bytes(), &vcRes)
	if vcRes.Item.ContentType != "video" || vcRes.Item.VideoPath != vRes.VideoPath || vcRes.Item.Metrics.DurationSec != 42 {
		t.Fatalf("unexpected video item: %+v", vcRes.Item)
	}
}

func TestViralTranscriptSearchBudgetAndCommentInsights(t *testing.T) {
	srv, h, modelRef, setReply, _ := setupMockTopicEditorLLM(t)

	// 1. Save a viral video item with timestamped Transcript + TopComments
	it := viral.Item{
		Schema:      viral.SchemaItem,
		ID:          "vi_tr_861",
		Platform:    viral.PlatformBilibili,
		ContentType: viral.ContentVideo,
		Title:       "十分钟搭好个人知识库",
		AuthorName:  "知识匠人",
		Transcript: &viral.Transcript{
			RawText:     "大家好今天分享一个逆向复盘卡片法，记住每天只写三句话。",
			CleanScript: "大家好，今天分享一个逆向复盘卡片法，记住每天只写三句话。",
			Segments: []viral.TranscriptSegment{
				{StartMs: 0, EndMs: 5000, Text: "大家好今天聊聊个人知识库"},
				{StartMs: 83000, EndMs: 91000, Text: "核心秘诀就是逆向复盘卡片法每天只写三句话"},
			},
		},
		TopComments: []viral.RadarComment{
			{Author: "读者A", Content: "这个逆向模板在哪里领？求链接", Likes: 99},
			{Author: "读者B", Content: "手机端同步老是报错太烦了", Likes: 45},
		},
		CapturedAt: "2026-12-24T01:00:00Z",
		UpdatedAt:  "2026-12-24T01:00:00Z",
	}
	if _, err := srv.saveViralItem(it); err != nil {
		t.Fatalf("saveViralItem: %v", err)
	}

	// Search by transcript phrase -> returns transcriptMatches with exact startMs=83000
	rrSearch := doReq(t, h, srv.Token, http.MethodGet, "/api/viral?q="+url.QueryEscape("逆向复盘卡片法"), nil)
	if rrSearch.Code != http.StatusOK {
		t.Fatalf("search transcript failed: %d %s", rrSearch.Code, rrSearch.Body.String())
	}
	var searchResp struct {
		Total             int                            `json:"total"`
		TranscriptMatches map[string]transcriptSearchHit `json:"transcriptMatches"`
	}
	if err := json.Unmarshal(rrSearch.Body.Bytes(), &searchResp); err != nil {
		t.Fatalf("decode search resp: %v", err)
	}
	if searchResp.Total != 1 {
		t.Fatalf("expected 1 match for transcript phrase, got %d", searchResp.Total)
	}
	hit, ok := searchResp.TranscriptMatches[it.ID]
	if !ok || hit.StartMs != 83000 || !strings.Contains(hit.Snippet, "逆向复盘卡片法") {
		t.Fatalf("unexpected transcript match hit: %+v", searchResp.TranscriptMatches)
	}

	// Search by TopComments phrase -> also matches
	rrComment := doReq(t, h, srv.Token, http.MethodGet, "/api/viral?q="+url.QueryEscape("手机端同步老是报错"), nil)
	if rrComment.Code != http.StatusOK {
		t.Fatalf("search comment failed: %d", rrComment.Code)
	}
	var commentResp struct {
		Total int `json:"total"`
	}
	_ = json.Unmarshal(rrComment.Body.Bytes(), &commentResp)
	if commentResp.Total != 1 {
		t.Fatalf("expected 1 match for comment text, got %d", commentResp.Total)
	}

	// 2. Daily cloud budget GET / PUT + spend cap enforcement
	rrPut := doReq(t, h, srv.Token, http.MethodPut, "/api/viral/cloud/budget", map[string]any{
		"dailyBudgetCents": 100,
	})
	if rrPut.Code != http.StatusOK {
		t.Fatalf("budget PUT failed: %d %s", rrPut.Code, rrPut.Body.String())
	}
	srv.addTodayCloudSpendCents(80)
	if err := srv.checkDailyCloudBudget(15); err != nil {
		t.Fatalf("expected 80+15<=100 allowed, got %v", err)
	}
	if err := srv.checkDailyCloudBudget(25); err == nil {
		t.Fatalf("expected 80+25>100 blocked by budget cap")
	}
	rrGet := doReq(t, h, srv.Token, http.MethodGet, "/api/viral/cloud/budget", nil)
	var bResp struct {
		TodaySpendCents  int64 `json:"todaySpendCents"`
		DailyBudgetCents int64 `json:"dailyBudgetCents"`
	}
	_ = json.Unmarshal(rrGet.Body.Bytes(), &bResp)
	if bResp.TodaySpendCents != 80 || bResp.DailyBudgetCents != 100 {
		t.Fatalf("unexpected budget GET response: %+v", bResp)
	}
	// 0 = unlimited
	_ = doReq(t, h, srv.Token, http.MethodPut, "/api/viral/cloud/budget", map[string]any{"dailyBudgetCents": 0})
	if err := srv.checkDailyCloudBudget(9999); err != nil {
		t.Fatalf("expected unlimited budget (0) to allow calls, got %v", err)
	}

	// 3. AI viralAnalyze distills commentInsights when TopComments exist
	setReply(`{"hookFormula":"反差+限时","whyItWorked":"低门槛方法论","structure":["钩子","方法","模板"],"visualStyleNotes":"手绘白底卡片","recommendedStyles":["001"],"titleTemplates":["10分钟搞定X"],"remixPages":["封面"],"commentInsights":{"questions":["三句话怎么选"],"complaints":["手机端同步报错"],"toolRequests":["求逆向模板链接"],"moreRequests":["出手机端教程"],"angles":["专门做一篇手机端无痛同步避坑"]}}`)
	rrAna := doReq(t, h, srv.Token, http.MethodPost, "/api/viral/"+it.ID+"/analyze", map[string]any{
		"modelRef": modelRef,
	})
	if rrAna.Code != http.StatusOK {
		t.Fatalf("viralAnalyze failed: %d %s", rrAna.Code, rrAna.Body.String())
	}
	var anaResp struct {
		Item viral.Item `json:"item"`
	}
	if err := json.Unmarshal(rrAna.Body.Bytes(), &anaResp); err != nil {
		t.Fatalf("decode analyze resp: %v", err)
	}
	ci := anaResp.Item.Analysis.CommentInsights
	if ci == nil || len(ci.Questions) == 0 || len(ci.Complaints) == 0 || len(ci.ToolRequests) == 0 || len(ci.MoreRequests) == 0 || len(ci.Angles) == 0 {
		t.Fatalf("expected full commentInsights persisted, got %+v", anaResp.Item.Analysis)
	}
}

func TestViralP0LabelsAndWhitespaceDedup(t *testing.T) {
	if lbl := defaultViralActionLabel("rank.douyin_hot_works"); lbl != "抖音每日热门作品榜" {
		t.Fatalf("unexpected label for rank.douyin_hot_works: %q", lbl)
	}
	if lbl := defaultViralActionLabel("rank.xhs_dark_horse"); lbl != "小红书黑马爆文榜" {
		t.Fatalf("unexpected label for rank.xhs_dark_horse: %q", lbl)
	}
	if lbl := defaultViralActionLabel("wechat.search_account"); lbl != "公众号搜号" {
		t.Fatalf("unexpected label for wechat.search_account: %q", lbl)
	}
	k1, _, _, ok1 := buildLocalTopicCacheKey("xhs.viral_insight", map[string]any{"keyword": "亚马逊广告"})
	k2, _, _, ok2 := buildLocalTopicCacheKey("xhs.viral_insight", map[string]any{"keyword": "亚马逊 广告"})
	if !ok1 || !ok2 || k1 != k2 {
		t.Fatalf("expected whitespace-normalized CJK keys equal, got k1=%q k2=%q", k1, k2)
	}
}

func TestViralP1AccountsDashboardBatchAndAIGroup(t *testing.T) {
	srv, h, modelRef, setReply, _ := setupMockTopicEditorLLM(t)

	// Add 2 accounts
	_ = doReq(t, h, srv.Token, http.MethodPost, "/api/viral/radar/accounts", map[string]any{"url": "https://www.xiaohongshu.com/user/profile/5f1234560000000001001111"})
	_ = doReq(t, h, srv.Token, http.MethodPost, "/api/viral/radar/accounts", map[string]any{"url": "https://www.xiaohongshu.com/user/profile/5f1234560000000001002222"})
	accs := srv.viralRadar().ListAccounts()
	if len(accs) != 2 {
		t.Fatalf("expected 2 accounts, got %d", len(accs))
	}
	id1, id2 := accs[0].ID, accs[1].ID

	// Patch learnTags / notes / isSelf
	rrPatch := doReq(t, h, srv.Token, http.MethodPatch, "/api/viral/radar/accounts/"+id1, map[string]any{
		"learnTags": []string{"学封面", "学钩子"},
		"notes":     "反差封面很强",
		"isSelf":    true,
	})
	if rrPatch.Code != http.StatusOK {
		t.Fatalf("patch account failed: %d %s", rrPatch.Code, rrPatch.Body.String())
	}

	// GET dashboard
	rrDash := doReq(t, h, srv.Token, http.MethodGet, "/api/viral/accounts/dashboard", nil)
	if rrDash.Code != http.StatusOK {
		t.Fatalf("dashboard failed: %d %s", rrDash.Code, rrDash.Body.String())
	}
	var dash struct {
		OK       bool                    `json:"ok"`
		Accounts []viralDashboardAccount `json:"accounts"`
		Summary  struct {
			Total     int `json:"total"`
			Ungrouped int `json:"ungrouped"`
			SelfCount int `json:"selfCount"`
		} `json:"summary"`
		Platforms []viralPlatformConnection `json:"platforms"`
	}
	if err := json.Unmarshal(rrDash.Body.Bytes(), &dash); err != nil {
		t.Fatalf("decode dashboard: %v", err)
	}
	if !dash.OK || dash.Summary.Total != 2 || dash.Summary.Ungrouped != 2 || dash.Summary.SelfCount != 1 || len(dash.Platforms) < 7 {
		t.Fatalf("unexpected dashboard summary: %+v platforms=%d", dash.Summary, len(dash.Platforms))
	}

	// AI auto-group (dry-run then apply)
	setReply(`{"groups":[{"group":"手绘视觉","accountIds":["` + id1 + `"],"reason":"封面党"},{"group":"AI 工具","accountIds":["` + id2 + `"],"reason":"教程"}]}`)
	rrAI := doReq(t, h, srv.Token, http.MethodPost, "/api/viral/radar/accounts/ai-group", map[string]any{
		"onlyUngrouped": true,
		"apply":         false,
		"modelRef":      modelRef,
	})
	if rrAI.Code != http.StatusOK {
		t.Fatalf("ai-group dry-run failed: %d %s", rrAI.Code, rrAI.Body.String())
	}
	var aiRes struct {
		Groups []struct {
			Group      string   `json:"group"`
			AccountIDs []string `json:"accountIds"`
		} `json:"groups"`
	}
	_ = json.Unmarshal(rrAI.Body.Bytes(), &aiRes)
	if len(aiRes.Groups) != 2 {
		t.Fatalf("expected 2 AI groups, got %+v", aiRes.Groups)
	}
	rrApply := doReq(t, h, srv.Token, http.MethodPost, "/api/viral/radar/accounts/ai-group", map[string]any{
		"apply":       true,
		"assignments": aiRes.Groups,
	})
	if rrApply.Code != http.StatusOK {
		t.Fatalf("ai-group apply failed: %d %s", rrApply.Code, rrApply.Body.String())
	}

	// Batch set_group + set_enabled + delete
	rrBG := doReq(t, h, srv.Token, http.MethodPost, "/api/viral/radar/accounts/batch", map[string]any{
		"ids":    []string{id1, id2},
		"action": "set_group",
		"group":  "核心对标",
	})
	if rrBG.Code != http.StatusOK {
		t.Fatalf("batch set_group failed: %d", rrBG.Code)
	}
	rrBE := doReq(t, h, srv.Token, http.MethodPost, "/api/viral/radar/accounts/batch", map[string]any{
		"ids":     []string{id2},
		"action":  "set_enabled",
		"enabled": false,
	})
	if rrBE.Code != http.StatusOK {
		t.Fatalf("batch set_enabled failed: %d", rrBE.Code)
	}
	a2, _ := srv.viralRadar().GetAccount(id2)
	if a2.Group != "核心对标" || a2.Enabled {
		t.Fatalf("unexpected batch result on acc2: %+v", a2)
	}
	rrBD := doReq(t, h, srv.Token, http.MethodPost, "/api/viral/radar/accounts/batch", map[string]any{
		"ids":    []string{id2},
		"action": "delete",
	})
	if rrBD.Code != http.StatusOK || len(srv.viralRadar().ListAccounts()) != 1 {
		t.Fatalf("batch delete failed: %d count=%d", rrBD.Code, len(srv.viralRadar().ListAccounts()))
	}
}

func TestViralP2BookmarksOrganizeSynthesizeResurfaceAndRecall(t *testing.T) {
	srv, h, modelRef, setReply, _ := setupMockTopicEditorLLM(t)
	clipTok := settings.EnsureClipToken()

	// 1. Bookmark sync job queue: start -> worker/next (clip token) -> worker/progress -> worker/report
	rrStart := doReq(t, h, srv.Token, http.MethodPost, "/api/viral/bookmarks/sync/start", map[string]any{
		"platform": "bilibili",
		"maxItems": 30,
	})
	if rrStart.Code != http.StatusOK {
		t.Fatalf("bookmark sync start failed: %d %s", rrStart.Code, rrStart.Body.String())
	}
	var startRes struct {
		Job BookmarkSyncJob `json:"job"`
	}
	_ = json.Unmarshal(rrStart.Body.Bytes(), &startRes)

	nextReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/viral/bookmarks/worker/next", nil)
	nextReq.Header.Set("X-Handraw-Clip-Token", clipTok)
	rrNext := httptest.NewRecorder()
	h.ServeHTTP(rrNext, nextReq)
	if rrNext.Code != http.StatusOK || !strings.Contains(rrNext.Body.String(), startRes.Job.ID) {
		t.Fatalf("bookmark worker/next failed: %d %s", rrNext.Code, rrNext.Body.String())
	}

	progBody, _ := json.Marshal(map[string]any{"jobId": startRes.Job.ID, "percent": 60, "stageLabel": "读取中"})
	progReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/viral/bookmarks/worker/progress", bytes.NewReader(progBody))
	progReq.Header.Set("Content-Type", "application/json")
	progReq.Header.Set("X-Handraw-Clip-Token", clipTok)
	rrProg := httptest.NewRecorder()
	h.ServeHTTP(rrProg, progReq)
	if rrProg.Code != http.StatusOK {
		t.Fatalf("bookmark worker/progress failed: %d %s", rrProg.Code, rrProg.Body.String())
	}

	repBody, _ := json.Marshal(map[string]any{
		"jobId":  startRes.Job.ID,
		"status": "ok",
		"items": []map[string]any{
			{
				"title":      "手绘构图三分法避坑实战",
				"summary":    "用 3 张草稿对比讲透重心与留白",
				"sourceUrl":  "https://www.bilibili.com/video/BV1xx411c7mD",
				"authorName": "构图阿杰",
				"folder":     "绘画教程",
				"metrics":    map[string]any{"views": 52000, "collects": 3100},
			},
			{
				"title":      "手绘构图三分法避坑实战",
				"summary":    "重复项应去重",
				"sourceUrl":  "https://www.bilibili.com/video/BV1xx411c7mD",
				"authorName": "构图阿杰",
				"folder":     "绘画教程",
			},
			{
				"title":      "普通人怎么把收藏夹做成选题库",
				"summary":    "告别信息囤积，用 AI 批量聚类和旧藏唤醒",
				"sourceUrl":  "https://www.bilibili.com/video/BV1yy411c7mE",
				"authorName": "效率小林",
			},
		},
	})
	repReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/viral/bookmarks/worker/report", bytes.NewReader(repBody))
	repReq.Header.Set("Content-Type", "application/json")
	repReq.Header.Set("X-Handraw-Clip-Token", clipTok)
	rrRep := httptest.NewRecorder()
	h.ServeHTTP(rrRep, repReq)
	if rrRep.Code != http.StatusOK {
		t.Fatalf("bookmark worker/report failed: %d %s", rrRep.Code, rrRep.Body.String())
	}
	var repRes struct {
		Job BookmarkSyncJob `json:"job"`
	}
	_ = json.Unmarshal(rrRep.Body.Bytes(), &repRes)
	if repRes.Job.Added != 2 || repRes.Job.Merged != 1 {
		t.Fatalf("expected added=2 merged=1 dedup, got %+v", repRes.Job)
	}

	items := srv.loadAllViralItems()
	if len(items) != 2 {
		t.Fatalf("expected 2 unique vault items, got %d", len(items))
	}

	// 2. AI Organize (dry-run + apply)
	setReply(`{"clusters":[{"name":"内容效率","summary":"盘活旧收藏","itemIds":["` + items[0].ID + `","` + items[1].ID + `"]}],"items":[{"id":"` + items[0].ID + `","folder":"内容效率","structureTag":"对比","reuseSummary":"可改写成避坑对照卡","tags":["构图"]},{"id":"` + items[1].ID + `","folder":"内容效率","structureTag":"清单","reuseSummary":"可直接做选题工作流","tags":["效率"]}]}`)
	rrOrg := doReq(t, h, srv.Token, http.MethodPost, "/api/viral/ai-organize", map[string]any{
		"scope":    "all",
		"apply":    false,
		"modelRef": modelRef,
	})
	if rrOrg.Code != http.StatusOK {
		t.Fatalf("ai-organize dry-run failed: %d %s", rrOrg.Code, rrOrg.Body.String())
	}
	var orgRes struct {
		Patches []vaultOrganizePatch `json:"patches"`
	}
	_ = json.Unmarshal(rrOrg.Body.Bytes(), &orgRes)
	if len(orgRes.Patches) != 2 {
		t.Fatalf("expected 2 patches, got %+v", orgRes.Patches)
	}
	rrOrgApply := doReq(t, h, srv.Token, http.MethodPost, "/api/viral/ai-organize", map[string]any{
		"apply":   true,
		"patches": orgRes.Patches,
	})
	if rrOrgApply.Code != http.StatusOK {
		t.Fatalf("ai-organize apply failed: %d %s", rrOrgApply.Code, rrOrgApply.Body.String())
	}

	// 3. Multi-item Synthesize
	setReply(`{"title":"别再吃灰收藏了！我用三分法把 100 条废稿变爆款","subtitle":"跨平台融合实战","hook":"你的收藏夹其实藏着 10 篇 10W+","synthesisNote":"结合构图对比与收藏夹唤醒","angles":["对比卡"],"outline":["痛点","三分法","唤醒"],"draftMarkdown":"# 标题\n正文","visualPlan":"左右对比手绘卡"}`)
	rrSyn := doReq(t, h, srv.Token, http.MethodPost, "/api/viral/synthesize", map[string]any{
		"itemIds":  []string{items[0].ID, items[1].ID},
		"target":   "article",
		"modelRef": modelRef,
	})
	if rrSyn.Code != http.StatusOK {
		t.Fatalf("synthesize failed: %d %s", rrSyn.Code, rrSyn.Body.String())
	}
	if !strings.Contains(rrSyn.Body.String(), "别再吃灰收藏了") {
		t.Fatalf("unexpected synthesize response: %s", rrSyn.Body.String())
	}

	// 4. Daily Resurface + Cross-Page Recall
	rrResurf := doReq(t, h, srv.Token, http.MethodGet, "/api/viral/resurface?limit=3", nil)
	if rrResurf.Code != http.StatusOK || !strings.Contains(rrResurf.Body.String(), `"stats"`) {
		t.Fatalf("resurface failed: %d %s", rrResurf.Code, rrResurf.Body.String())
	}
	rrRecall := doReq(t, h, srv.Token, http.MethodGet, "/api/viral/recall?q="+url.QueryEscape("手绘构图怎么避坑"), nil)
	if rrRecall.Code != http.StatusOK || !strings.Contains(rrRecall.Body.String(), "手绘构图三分法避坑实战") {
		t.Fatalf("recall failed: %d %s", rrRecall.Code, rrRecall.Body.String())
	}

	// 5. Stopword noise filtering & requireSubstance gate (#874)
	_ = doReq(t, h, srv.Token, http.MethodPost, "/api/viral", map[string]any{
		"title":    "一只手，看懂人体14种器官",
		"platform": "xiaohongshu",
	})
	_ = doReq(t, h, srv.Token, http.MethodPost, "/api/viral", map[string]any{
		"title":    "猫咪手冲咖啡纯标题空壳",
		"platform": "xiaohongshu",
	})
	rrCat := doReq(t, h, srv.Token, http.MethodGet, "/api/viral/recall?q="+url.QueryEscape("一只猫"), nil)
	if rrCat.Code != http.StatusOK {
		t.Fatalf("recall 一只猫 HTTP %d", rrCat.Code)
	}
	if strings.Contains(rrCat.Body.String(), "人体14种器官") {
		t.Fatalf("stopword bigram '一只' must not match unrelated item: %s", rrCat.Body.String())
	}
	rrSub := doReq(t, h, srv.Token, http.MethodGet, "/api/viral/recall?requireSubstance=1&q="+url.QueryEscape("猫咪手冲咖啡"), nil)
	if rrSub.Code != http.StatusOK {
		t.Fatalf("recall requireSubstance HTTP %d", rrSub.Code)
	}
	if strings.Contains(rrSub.Body.String(), "猫咪手冲咖啡纯标题空壳") {
		t.Fatalf("bare-title bookmark without substance must be skipped when requireSubstance=1: %s", rrSub.Body.String())
	}
}
