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
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/settings"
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

func TestViralSourcesHTTPAndPushAPI(t *testing.T) {
	s, cancel := setupTestServer(t, "")
	defer cancel()
	h := s.Handler()
	clipTok := settings.EnsureClipToken()

	rssSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<?xml version="1.0"?><rss version="2.0"><channel><title>T</title><item><title>AI 选题洞察</title><link>https://example.com/a1</link><description>摘要内容</description></item></channel></rss>`))
	}))
	defer rssSrv.Close()

	// Create an RSS source via API.
	saveRR := doReq(t, h, s.Token, "POST", "/api/viral/sources", map[string]any{
		"id":      "demo-rss",
		"name":    "演示 RSS",
		"driver":  "rss",
		"mode":    "feed",
		"enabled": true,
		"config":  map[string]any{"feeds": []map[string]any{{"name": "Demo", "url": rssSrv.URL}}},
	})
	if saveRR.Code != 200 {
		t.Fatalf("save rss source failed: %d %s", saveRR.Code, saveRR.Body.String())
	}
	runRR := doReq(t, h, s.Token, "POST", "/api/viral/sources/demo-rss/test", map[string]any{})
	if runRR.Code != 200 || !strings.Contains(runRR.Body.String(), "AI 选题洞察") {
		t.Fatalf("test rss source failed: %d %s", runRR.Code, runRR.Body.String())
	}

	// Push an item via X-Handraw-Clip-Token to /api/viral/push/{sourceId}.
	pushBody, _ := json.Marshal(map[string]any{
		"items": []map[string]any{
			{"title": "外部推送视频号爆款", "platform": "wechat_channels", "metrics": map[string]any{"likes": 8800}},
		},
	})
	pReq := httptest.NewRequest("POST", "http://127.0.0.1/api/viral/sources/my-webhook/push", bytes.NewReader(pushBody))
	pReq.Header.Set("Content-Type", "application/json")
	pReq.Header.Set("X-Handraw-Clip-Token", clipTok)
	pRR := httptest.NewRecorder()
	h.ServeHTTP(pRR, pReq)
	if pRR.Code != 200 {
		t.Fatalf("push endpoint failed: %d %s", pRR.Code, pRR.Body.String())
	}
	pushRunRR := doReq(t, h, s.Token, "POST", "/api/viral/sources/my-webhook/run", map[string]any{})
	if pushRunRR.Code != 200 || !strings.Contains(pushRunRR.Body.String(), "外部推送视频号爆款") {
		t.Fatalf("run push source failed: %d %s", pushRunRR.Code, pushRunRR.Body.String())
	}

	// Cover proxy SSRF guard must reject loopback / private URLs.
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
