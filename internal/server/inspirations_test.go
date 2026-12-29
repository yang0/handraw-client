package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/settings"
)

func TestInspirationsCRUDClipOrganizeAndPublish(t *testing.T) {
	var mu sync.Mutex
	var capturedPublish map[string]any
	var capturedGenerate map[string]any

	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/me/inspirations":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "items": []any{}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/ai/chat":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"content": `{
					"title": "手绘雨夜暖灯小书店",
					"prompt": "Warm editorial ink and watercolor bookstore on a rainy evening, glowing window, orange cat sleeping",
					"promptZh": "暖纸手绘水彩风格，雨夜亮着暖灯的小书店，一只橘猫在橱窗里打盹",
					"slots": [
						{"key": "subject", "label": "主角", "defaultValue": "橘猫"},
						{"key": "scene", "label": "地点", "defaultValue": "雨夜小书店"}
					],
					"tags": ["手绘", "书店", "治愈"],
					"suggestedStyle": "FA-001"
				}`,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/inspirations":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			capturedPublish = body
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":      true,
				"id":      "insp_pub_001",
				"url":     "/inspirations/insp_pub_001",
				"price":   body["price"],
				"reward":  map[string]any{"awarded": 5, "kind": "inspiration_share"},
				"message": "已发布到社区灵感广场",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/inspirations/feed":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"items": []map[string]any{
					{
						"id":           "insp_pub_001",
						"title":        "手绘雨夜暖灯小书店",
						"price":        5,
						"promptLocked": true,
						"promptPreview": "Warm editorial ink...",
					},
				},
				"total": 1,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/inspirations/insp_pub_001/unlock":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":              true,
				"unlocked":        true,
				"pointsSpent":     5,
				"unlockedContent": "Warm editorial ink and watercolor bookstore",
				"inspiration": map[string]any{
					"id":           "insp_pub_001",
					"prompt":       "Warm editorial ink and watercolor bookstore",
					"promptLocked": false,
					"unlocked":     true,
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/me/creator-earnings":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":             true,
				"publishedCount": 2,
				"totalForks":     4,
				"totalUnlocks":   3,
				"totalEarned":    22,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/studio/quote":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true, "quoteId": "q_test", "quoteToken": "qt_test", "totalCents": 0, "freeCount": 1, "perImageCents": 0,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/studio/generate":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			capturedGenerate = body
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":        true,
				"imageData": "data:image/png;base64," + base64.StdEncoding.EncodeToString(tinyPNG(t)),
			})
		default:
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "not found: " + r.URL.Path})
		}
	}))
	defer mockSite.Close()

	srv, cancel := setupTestServer(t, mockSite.URL)
	defer cancel()

	h := srv.Handler()

	// Unauthenticated public feed proxy should still work via GetPublic.
	recPub := doReq(t, h, srv.Token, http.MethodGet, "/api/site/inspirations", nil)
	if recPub.Code != http.StatusOK {
		t.Fatalf("unauthenticated public feed failed: status=%d body=%s", recPub.Code, recPub.Body.String())
	}

	// Authenticate client with mock site token.
	_ = secrets.Set(secrets.SiteToken, "hwt_test_token")

	// 1. Chrome clip bridge CORS + auth checks.
	clipTok := settings.EnsureClipToken()
	if clipTok == "" {
		t.Fatal("expected non-empty clip token")
	}

	// Preflight OPTIONS from chrome-extension:// should succeed with CORS headers.
	optReq := httptest.NewRequest(http.MethodOptions, "http://127.0.0.1:8787/api/inspirations/clip", nil)
	optReq.Host = "127.0.0.1:8787"
	optReq.Header.Set("Origin", "chrome-extension://abcdefghijklmnop")
	optRec := httptest.NewRecorder()
	h.ServeHTTP(optRec, optReq)
	if optRec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 for clip OPTIONS, got %d", optRec.Code)
	}
	if optRec.Header().Get("Access-Control-Allow-Origin") != "chrome-extension://abcdefghijklmnop" {
		t.Fatalf("missing CORS allow-origin header: %q", optRec.Header().Get("Access-Control-Allow-Origin"))
	}

	// Missing clip token should be rejected with 403.
	badClip := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8787/api/inspirations/clip", strings.NewReader(`{"rawText":"test"}`))
	badClip.Host = "127.0.0.1:8787"
	badClip.Header.Set("Origin", "chrome-extension://abcdefghijklmnop")
	badClipRec := httptest.NewRecorder()
	h.ServeHTTP(badClipRec, badClip)
	if badClipRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for missing clip token, got %d", badClipRec.Code)
	}

	// Valid clip from Chrome extension succeeds!
	imgDataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(tinyPNG(t))
	clipBody, _ := json.Marshal(map[string]any{
		"title":        "X 推文灵感",
		"imageDataUrl": imgDataURL,
		"rawText":      "🔥 Amazing prompt!! Warm bookstore on rainy night #AIart #prompt",
		"sourceUrl":    "https://x.com/artist/status/123456",
		"sourceAuthor": "@artist",
		"autoOrganize": false,
	})
	clipReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8787/api/inspirations/clip", bytes.NewReader(clipBody))
	clipReq.Host = "127.0.0.1:8787"
	clipReq.Header.Set("Origin", "chrome-extension://abcdefghijklmnop")
	clipReq.Header.Set("X-Handraw-Clip-Token", clipTok)
	clipRec := httptest.NewRecorder()
	h.ServeHTTP(clipRec, clipReq)
	if clipRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid clip, got %d: %s", clipRec.Code, clipRec.Body.String())
	}
	var clipResp struct {
		OK   bool            `json:"ok"`
		Item inspirationItem `json:"item"`
	}
	if err := json.Unmarshal(clipRec.Body.Bytes(), &clipResp); err != nil || clipResp.Item.ID == "" {
		t.Fatalf("invalid clip response: %s", clipRec.Body.String())
	}
	if clipResp.Item.Source != "x" {
		t.Fatalf("expected source 'x' inferred from x.com URL, got %q", clipResp.Item.Source)
	}
	inspID := clipResp.Item.ID

	// 2. AI 1-click organize
	orgRec := doReq(t, h, srv.Token, http.MethodPost, "/api/inspirations/"+inspID+"/organize", map[string]any{})
	if orgRec.Code != http.StatusOK {
		t.Fatalf("organize failed: %d %s", orgRec.Code, orgRec.Body.String())
	}
	var orgResp struct {
		OK   bool            `json:"ok"`
		Item inspirationItem `json:"item"`
	}
	_ = json.Unmarshal(orgRec.Body.Bytes(), &orgResp)
	if !orgResp.Item.AIOrganized || orgResp.Item.Title != "手绘雨夜暖灯小书店" || len(orgResp.Item.Slots) != 2 {
		t.Fatalf("unexpected organized item: %+v", orgResp.Item)
	}

	// 3. Publish with price=0 must be rejected (paid-only prompt sharing #76)
	freePubRec := doReq(t, h, srv.Token, http.MethodPost, "/api/inspirations/"+inspID+"/publish", map[string]any{
		"price": 0,
	})
	if freePubRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when publishing free prompt, got %d %s", freePubRec.Code, freePubRec.Body.String())
	}

	// Publish to community with price=5 (paid unlock)
	pubRec := doReq(t, h, srv.Token, http.MethodPost, "/api/inspirations/"+inspID+"/publish", map[string]any{
		"price": 5,
		"notes": "适合做小红书封面",
	})
	if pubRec.Code != http.StatusOK {
		t.Fatalf("publish failed: %d %s", pubRec.Code, pubRec.Body.String())
	}
	mu.Lock()
	gotPrice := capturedPublish["price"]
	mu.Unlock()
	if gotPrice != float64(5) {
		t.Fatalf("expected published price 5, got %v", gotPrice)
	}

	// 4. Unlock proxy & creator earnings proxy
	unRec := doReq(t, h, srv.Token, http.MethodPost, "/api/site/inspirations/insp_pub_001/unlock", map[string]any{})
	if unRec.Code != http.StatusOK || !strings.Contains(unRec.Body.String(), `"unlocked":true`) {
		t.Fatalf("unlock proxy failed: %d %s", unRec.Code, unRec.Body.String())
	}

	earnRec := doReq(t, h, srv.Token, http.MethodGet, "/api/site/creator-earnings", nil)
	if earnRec.Code != http.StatusOK || !strings.Contains(earnRec.Body.String(), `"totalEarned":22`) {
		t.Fatalf("earnings proxy failed: %d %s", earnRec.Code, earnRec.Body.String())
	}

	// 5. Generate with forkOf passes forkOf to site /api/studio/generate
	genRec := doReq(t, h, srv.Token, http.MethodPost, "/api/generate", map[string]any{
		"mode":      "single",
		"title":     "做同款测试",
		"modelRef":  "site:seedream-4.5",
		"forkOf":    "work_999",
		"confirmed": true,
		"items": []map[string]any{
			{"theme": "雨夜书店", "style": "FA-001", "ratio": "3:4", "mode": "pure-image"},
		},
	})
	if genRec.Code != http.StatusOK {
		t.Fatalf("generate failed: %d %s", genRec.Code, genRec.Body.String())
	}

	// Wait briefly for worker to invoke mockSite /api/studio/generate
	for i := 0; i < 40; i++ {
		mu.Lock()
		got := capturedGenerate
		mu.Unlock()
		if got != nil {
			if got["forkOf"] != "work_999" {
				t.Fatalf("expected forkOf='work_999' in site generate payload, got %v", got["forkOf"])
			}
			break
		}
		if i == 39 {
			t.Fatalf("timed out waiting for mock site /api/studio/generate")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestInspirationsPublishRawTextFallbackAndBatch(t *testing.T) {
	var mu sync.Mutex
	var published []map[string]any
	pubSeq := 0

	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/inspirations":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			pubSeq++
			seq := pubSeq
			published = append(published, body)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":    true,
				"id":    "insp_batch_" + string(rune('0'+seq)),
				"url":   "/inspirations/insp_batch_" + string(rune('0'+seq)),
				"price": body["price"],
			})
		default:
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "not found"})
		}
	}))
	defer mockSite.Close()

	srv, cancel := setupTestServer(t, mockSite.URL)
	defer cancel()
	h := srv.Handler()
	_ = secrets.Set(secrets.SiteToken, "hwt_batch_token")

	imgDataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(tinyPNG(t))

	// Create an item directly on disk with only RawText (no Prompt/PromptZh) to verify fallback.
	rawOnlySaved, _, err := saveInspirationImageBytes("insp_rawonly", tinyPNG(t))
	if err != nil {
		t.Fatalf("saveInspirationImageBytes: %v", err)
	}
	rawOnlyItem, err := srv.saveInspiration("insp_rawonly", inspirationData{
		Title:     "仅原文灵感",
		ImagePath: rawOnlySaved,
		RawText:   "Warm hand-drawn coffee shop at dusk, ink linework",
		Source:    "x",
	})
	if err != nil {
		t.Fatalf("saveInspiration: %v", err)
	}

	// Create a second standard item via API.
	cRec := doReq(t, h, srv.Token, http.MethodPost, "/api/inspirations", map[string]any{
		"title":        "森林小屋插画",
		"imageDataUrl": imgDataURL,
		"prompt":       "Watercolor cabin in autumn woods, warm paper texture",
		"tags":         []string{"水彩", "治愈"},
		"source":       "local",
	})
	if cRec.Code != http.StatusOK {
		t.Fatalf("create second inspiration failed: %d %s", cRec.Code, cRec.Body.String())
	}
	var cResp struct {
		Item inspirationItem `json:"item"`
	}
	_ = json.Unmarshal(cRec.Body.Bytes(), &cResp)

	// Publish both sequentially as the batch-share flow does.
	for _, id := range []string{rawOnlyItem.ID, cResp.Item.ID} {
		rec := doReq(t, h, srv.Token, http.MethodPost, "/api/inspirations/"+id+"/publish", map[string]any{
			"price": 8,
			"notes": "批量分享测试",
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("publish %s failed: %d %s", id, rec.Code, rec.Body.String())
		}
	}

	mu.Lock()
	gotCount := len(published)
	firstPrompt := published[0]["prompt"]
	mu.Unlock()
	if gotCount != 2 {
		t.Fatalf("expected 2 published payloads, got %d", gotCount)
	}
	if firstPrompt != "Warm hand-drawn coffee shop at dusk, ink linework" {
		t.Fatalf("expected rawText fallback prompt, got %v", firstPrompt)
	}

	// Verify both local items persisted PublishedID and PublishedPrice=8.
	for _, id := range []string{rawOnlyItem.ID, cResp.Item.ID} {
		it, err := srv.readInspiration(id)
		if err != nil {
			t.Fatalf("readInspiration(%s): %v", id, err)
		}
		if it.PublishedID == "" || it.PublishedPrice != 8 {
			t.Fatalf("expected published metadata on %s, got id=%q price=%d", id, it.PublishedID, it.PublishedPrice)
		}
	}
}

func TestResolveClipperExtensionDir(t *testing.T) {
	writeManifest := func(dir string) string {
		t.Helper()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
		if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(`{"manifest_version":3}`), 0o644); err != nil {
			t.Fatalf("write manifest: %v", err)
		}
		abs, _ := filepath.Abs(dir)
		return abs
	}

	// 1. Packaged layout: extensions/handraw-clipper alongside executable
	t1 := t.TempDir()
	want1 := writeManifest(filepath.Join(t1, "extensions", "handraw-clipper"))
	got1, ok1 := resolveClipperExtensionDirFrom(filepath.Join(t1, "handraw.exe"), t.TempDir(), t.TempDir())
	if !ok1 || got1 != want1 {
		t.Fatalf("packaged layout: got (%q, %v), want (%q, true)", got1, ok1, want1)
	}

	// 2. Dev dist/ layout: <repo>/dist/handraw.exe -> <repo>/extensions/handraw-clipper
	t2 := t.TempDir()
	want2 := writeManifest(filepath.Join(t2, "extensions", "handraw-clipper"))
	got2, ok2 := resolveClipperExtensionDirFrom(filepath.Join(t2, "dist", "handraw.exe"), t.TempDir(), t.TempDir())
	if !ok2 || got2 != want2 {
		t.Fatalf("dist layout: got (%q, %v), want (%q, true)", got2, ok2, want2)
	}

	// 3. macOS .app bundle layout: Contents/MacOS/handraw -> Contents/Resources/extensions/handraw-clipper
	t3 := t.TempDir()
	want3 := writeManifest(filepath.Join(t3, "Handraw.app", "Contents", "Resources", "extensions", "handraw-clipper"))
	got3, ok3 := resolveClipperExtensionDirFrom(filepath.Join(t3, "Handraw.app", "Contents", "MacOS", "handraw"), t.TempDir(), t.TempDir())
	if !ok3 || got3 != want3 {
		t.Fatalf("macOS bundle layout: got (%q, %v), want (%q, true)", got3, ok3, want3)
	}

	// 4. Fallback when missing: still returns absolute path alongside executable with exists=false
	t4 := t.TempDir()
	got4, ok4 := resolveClipperExtensionDirFrom(filepath.Join(t4, "handraw.exe"), t.TempDir(), t.TempDir())
	want4, _ := filepath.Abs(filepath.Join(t4, "extensions", "handraw-clipper"))
	if ok4 || got4 != want4 || !filepath.IsAbs(got4) {
		t.Fatalf("missing fallback: got (%q, %v), want (%q, false)", got4, ok4, want4)
	}

	// 5. Verify both API endpoints expose absolute clipExtensionDir and pre-paired defaults.json (#185)
	srv, cancel := setupTestServer(t, "http://127.0.0.1:1")
	defer cancel()
	h := srv.Handler()
	for _, ep := range []string{"/api/inspirations", "/api/settings"} {
		rec := doReq(t, h, srv.Token, http.MethodGet, ep, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s failed: %d %s", ep, rec.Code, rec.Body.String())
		}
		var payload map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &payload)
		dir, _ := payload["clipExtensionDir"].(string)
		exists, _ := payload["clipExtensionExists"].(bool)
		if dir == "" || !filepath.IsAbs(dir) || !exists {
			t.Fatalf("GET %s returned invalid clipExtensionDir=(%q, %v)", ep, dir, exists)
		}
	}

	// 6. Verify POST /api/settings/clipper/prepare writes pre-paired defaults.json and rotate syncs it.
	prepRec := doReq(t, h, srv.Token, http.MethodPost, "/api/settings/clipper/prepare", map[string]any{"openFolder": false})
	if prepRec.Code != http.StatusOK {
		t.Fatalf("POST /api/settings/clipper/prepare failed: %d %s", prepRec.Code, prepRec.Body.String())
	}
	var prep struct {
		Dir       string `json:"clipExtensionDir"`
		ClipToken string `json:"clipToken"`
		PrePaired bool   `json:"prePaired"`
	}
	_ = json.Unmarshal(prepRec.Body.Bytes(), &prep)
	if !prep.PrePaired || prep.Dir == "" || prep.ClipToken == "" {
		t.Fatalf("unexpected prepare payload: %+v", prep)
	}
	defBytes, err := os.ReadFile(filepath.Join(prep.Dir, "defaults.json"))
	if err != nil || !strings.Contains(string(defBytes), prep.ClipToken) {
		t.Fatalf("expected pre-paired defaults.json with token %q, err=%v content=%s", prep.ClipToken, err, string(defBytes))
	}
	rotRec := doReq(t, h, srv.Token, http.MethodPost, "/api/settings/clip-token/rotate", map[string]any{})
	if rotRec.Code != http.StatusOK {
		t.Fatalf("POST /api/settings/clip-token/rotate failed: %d %s", rotRec.Code, rotRec.Body.String())
	}
	var rot struct {
		ClipToken string `json:"clipToken"`
	}
	_ = json.Unmarshal(rotRec.Body.Bytes(), &rot)
	defBytes2, err := os.ReadFile(filepath.Join(prep.Dir, "defaults.json"))
	if err != nil || rot.ClipToken == "" || !strings.Contains(string(defBytes2), rot.ClipToken) {
		t.Fatalf("expected rotated token %q synced into defaults.json, err=%v content=%s", rot.ClipToken, err, string(defBytes2))
	}
}

func TestInspirationCategoryTaxonomyAndFilter(t *testing.T) {
	cases := []struct {
		title string
		tags  []string
		want  string
	}{
		{"明制红梅祈福雪景古风摄影", []string{"古风摄影", "明制汉服"}, "人物写真"},
		{"一张自拍生成12种美姿", []string{"自拍姿势", "3x4网格", "人像摄影"}, "人物写真"},
		{"结构即版式：自然科学编辑海报", []string{"自然科学海报", "标本档案"}, "科普信息图"},
		{"负空间植物艺术海报模板", []string{"负空间", "植物海报", "极简排版"}, "海报排版"},
		{"电影级角色设定参考图", []string{"角色设定图", "角色三视图"}, "角色设定"},
		{"手绘儿童绘本插画", []string{"儿童绘本"}, "插画绘本"},
		{"创意反差视觉广告", []string{"反差创意"}, "创意脑洞"},
	}
	for _, tc := range cases {
		got := inferInspirationCategory(inspirationData{Title: tc.title, Tags: tc.tags})
		if got != tc.want {
			t.Errorf("inferInspirationCategory(%q, %v) = %q, want %q", tc.title, tc.tags, got, tc.want)
		}
	}

	norm := normalizeInspirationTags([]string{"#人物写真", "人物写真", " #古风 ", "汉服", "多维标签"})
	if len(norm) != 4 || norm[0] != "人物写真" || norm[1] != "古风" || norm[2] != "汉服" || norm[3] != "多维标签" {
		t.Fatalf("unexpected normalizeInspirationTags output: %v", norm)
	}

	srv, cancel := setupTestServer(t, "http://127.0.0.1:1")
	defer cancel()
	h := srv.Handler()
	if _, err := srv.saveInspiration("", inspirationData{Title: "明制汉服摄影", Tags: []string{"古风摄影", "明制汉服"}, Prompt: "p1", Source: "x"}); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.saveInspiration("", inspirationData{Title: "负空间艺术海报", Tags: []string{"负空间", "植物海报"}, Prompt: "p2", Source: "x"}); err != nil {
		t.Fatal(err)
	}

	rec := doReq(t, h, srv.Token, http.MethodGet, "/api/inspirations?category="+url.QueryEscape("海报排版"), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/inspirations?category failed: %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		TotalCount int               `json:"totalCount"`
		Items      []inspirationItem `json:"items"`
		Categories []struct {
			Category string `json:"category"`
			Count    int    `json:"count"`
		} `json:"categories"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.TotalCount != 2 {
		t.Fatalf("expected totalCount=2, got %d", resp.TotalCount)
	}
	if len(resp.Items) != 1 || resp.Items[0].Category != "海报排版" {
		t.Fatalf("expected 1 filtered item in 海报排版, got %+v", resp.Items)
	}
	if len(resp.Categories) != 2 {
		t.Fatalf("expected 2 non-empty categories, got %+v", resp.Categories)
	}
}

func TestDefaultBridgePortAndCleanClipEndpoint(t *testing.T) {
	if DefaultPort != 18520 {
		t.Fatalf("expected DefaultPort 18520 matching Chrome clipper default, got %d", DefaultPort)
	}
	srv, cancel := setupTestServer(t, "http://127.0.0.1:1")
	defer cancel()

	// Pick a free preferred port via Listen(ctx, 0), close it, then verify Listen binds it and falls back when occupied.
	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	addr, err := srv.Listen(ctx1, 0)
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}
	h := srv.Handler()
	rec := doReq(t, h, srv.Token, http.MethodGet, "/api/inspirations", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/inspirations failed: %d", rec.Code)
	}
	var resp struct {
		ClipEndpoint string `json:"clipEndpoint"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.ClipEndpoint != addr {
		t.Fatalf("expected clipEndpoint to be clean base URL %q, got %q", addr, resp.ClipEndpoint)
	}
	if strings.Contains(resp.ClipEndpoint, "/api/inspirations/clip") {
		t.Fatalf("clipEndpoint must not include /api/inspirations/clip suffix: %q", resp.ClipEndpoint)
	}

	settRec := doReq(t, h, srv.Token, http.MethodGet, "/api/settings", nil)
	var settResp struct {
		ClipEndpoint string `json:"clipEndpoint"`
	}
	_ = json.Unmarshal(settRec.Body.Bytes(), &settResp)
	if settResp.ClipEndpoint != addr {
		t.Fatalf("expected /api/settings clipEndpoint %q, got %q", addr, settResp.ClipEndpoint)
	}
}

func TestInspirationCustomFoldersBatchMoveAndMultiTagFilter(t *testing.T) {
	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && r.URL.Path == "/api/ai/chat" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"content": `{
					"title": "秋日茶饮海报",
					"prompt": "Warm hand-drawn tea shop poster",
					"promptZh": "暖纸手绘茶饮海报",
					"folder": "茶饮客户",
					"tags": ["水彩", "封面", "茶饮"],
					"slots": []
				}`,
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "items": []any{}})
	}))
	defer mockSite.Close()

	srv, cancel := setupTestServer(t, mockSite.URL)
	defer cancel()
	h := srv.Handler()
	_ = secrets.Set(secrets.SiteToken, "hwt_folders_test")

	// 0. Fresh DB auto-seeds the 7 default editable folders and lets users edit/delete them freely.
	initRec := doReq(t, h, srv.Token, http.MethodGet, "/api/inspirations", nil)
	var initResp struct {
		Folders []string `json:"folders"`
	}
	_ = json.Unmarshal(initRec.Body.Bytes(), &initResp)
	if len(initResp.Folders) != len(inspirationCategoryRules) {
		t.Fatalf("expected %d default editable folders on fresh DB, got %v", len(inspirationCategoryRules), initResp.Folders)
	}
	// Delete one default folder ("创意脑洞") and verify it stays deleted (never re-seeded).
	delDef := doReq(t, h, srv.Token, http.MethodDelete, "/api/inspirations/folders?name="+url.QueryEscape("创意脑洞"), nil)
	if delDef.Code != http.StatusOK {
		t.Fatalf("delete default folder failed: %d %s", delDef.Code, delDef.Body.String())
	}

	// 1. Create custom folders + verify reserved/duplicate names are rejected
	rec := doReq(t, h, srv.Token, http.MethodPost, "/api/inspirations/folders", map[string]any{"name": "茶饮客户"})
	if rec.Code != http.StatusOK {
		t.Fatalf("create folder failed: %d %s", rec.Code, rec.Body.String())
	}
	rec2 := doReq(t, h, srv.Token, http.MethodPost, "/api/inspirations/folders", map[string]any{"name": "空分组测试"})
	if rec2.Code != http.StatusOK {
		t.Fatalf("create second folder failed: %d %s", rec2.Code, rec2.Body.String())
	}
	dupRec := doReq(t, h, srv.Token, http.MethodPost, "/api/inspirations/folders", map[string]any{"name": "茶饮客户"})
	if dupRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on duplicate folder, got %d", dupRec.Code)
	}
	resvRec := doReq(t, h, srv.Token, http.MethodPost, "/api/inspirations/folders", map[string]any{"name": "未分组"})
	if resvRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on reserved folder name, got %d", resvRec.Code)
	}

	// 2. Seed 3 items: 1 in 茶饮客户 (tags 水彩, 封面), 1 in 茶饮客户 (tags 水彩), 1 ungrouped (tags 封面)
	it1, err := srv.saveInspiration("", inspirationData{Title: "A-水彩封面", Folder: "茶饮客户", Tags: []string{"水彩", "封面"}, Prompt: "p1", Source: "local"})
	if err != nil {
		t.Fatal(err)
	}
	it2, err := srv.saveInspiration("", inspirationData{Title: "B-仅水彩", Folder: "茶饮客户", Tags: []string{"水彩"}, Prompt: "p2", Source: "local"})
	if err != nil {
		t.Fatal(err)
	}
	it3, err := srv.saveInspiration("", inspirationData{Title: "C-未分组", Folder: "", Tags: []string{"封面"}, Prompt: "p3", Source: "import"})
	if err != nil {
		t.Fatal(err)
	}

	// 3. List all: verify 6 remaining default folders + 2 custom folders (including 0-count 空分组测试) & deleted default stays gone
	listRec := doReq(t, h, srv.Token, http.MethodGet, "/api/inspirations", nil)
	var listResp struct {
		TotalCount     int `json:"totalCount"`
		UngroupedCount int `json:"ungroupedCount"`
		FolderItems    []struct {
			Name  string `json:"name"`
			Count int    `json:"count"`
		} `json:"folderItems"`
		Items []inspirationItem `json:"items"`
	}
	_ = json.Unmarshal(listRec.Body.Bytes(), &listResp)
	if listResp.TotalCount != 3 || listResp.UngroupedCount != 1 {
		t.Fatalf("unexpected counts: total=%d ungrouped=%d", listResp.TotalCount, listResp.UngroupedCount)
	}
	wantFolderTotal := len(inspirationCategoryRules) - 1 + 2
	if len(listResp.FolderItems) != wantFolderTotal {
		t.Fatalf("expected %d folderItems, got %+v", wantFolderTotal, listResp.FolderItems)
	}
	byName := map[string]int{}
	for _, fi := range listResp.FolderItems {
		byName[fi.Name] = fi.Count
	}
	if _, stillExists := byName["创意脑洞"]; stillExists {
		t.Fatalf("deleted default folder 创意脑洞 must not be re-seeded: %+v", listResp.FolderItems)
	}
	if byName["茶饮客户"] != 2 {
		t.Fatalf("expected 茶饮客户 count=2, got %+v", listResp.FolderItems)
	}
	if c, ok := byName["空分组测试"]; !ok || c != 0 {
		t.Fatalf("expected 空分组测试 present with count=0, got %+v", listResp.FolderItems)
	}

	// 4. Filter by folder + multi-tag intersection (tags=水彩,封面 -> only it1)
	multiRec := doReq(t, h, srv.Token, http.MethodGet, "/api/inspirations?folder="+url.QueryEscape("茶饮客户")+"&tags="+url.QueryEscape("水彩,封面"), nil)
	var multiResp struct {
		Items []inspirationItem `json:"items"`
	}
	_ = json.Unmarshal(multiRec.Body.Bytes(), &multiResp)
	if len(multiResp.Items) != 1 || multiResp.Items[0].ID != it1.ID {
		t.Fatalf("expected only it1 for folder+multi-tag intersection, got %+v", multiResp.Items)
	}

	// 5. Filter by __ungrouped__ -> only it3
	ungRec := doReq(t, h, srv.Token, http.MethodGet, "/api/inspirations?folder=__ungrouped__", nil)
	var ungResp struct {
		Items []inspirationItem `json:"items"`
	}
	_ = json.Unmarshal(ungRec.Body.Bytes(), &ungResp)
	if len(ungResp.Items) != 1 || ungResp.Items[0].ID != it3.ID {
		t.Fatalf("expected only it3 for __ungrouped__, got %+v", ungResp.Items)
	}

	// 6. AI organize on ungrouped item recommends existing folder 茶饮客户 without inventing new ones
	orgRec := doReq(t, h, srv.Token, http.MethodPost, "/api/inspirations/"+it3.ID+"/organize", map[string]any{})
	if orgRec.Code != http.StatusOK {
		t.Fatalf("organize failed: %d %s", orgRec.Code, orgRec.Body.String())
	}
	got3, _ := srv.readInspiration(it3.ID)
	if got3.Folder != "茶饮客户" {
		t.Fatalf("expected AI organize to assign existing folder 茶饮客户, got %q", got3.Folder)
	}

	// 7. Batch move it2 + it3 into a new folder 新提案分组
	bmRec := doReq(t, h, srv.Token, http.MethodPost, "/api/inspirations/batch-folder", map[string]any{
		"ids":    []string{it2.ID, it3.ID},
		"folder": "新提案分组",
	})
	if bmRec.Code != http.StatusOK {
		t.Fatalf("batch-folder failed: %d %s", bmRec.Code, bmRec.Body.String())
	}
	got2, _ := srv.readInspiration(it2.ID)
	got3, _ = srv.readInspiration(it3.ID)
	if got2.Folder != "新提案分组" || got3.Folder != "新提案分组" {
		t.Fatalf("expected batch moved items in 新提案分组, got %q / %q", got2.Folder, got3.Folder)
	}

	// 8. Rename folder 新提案分组 -> 正式提案 and verify items updated
	renRec := doReq(t, h, srv.Token, http.MethodPatch, "/api/inspirations/folders", map[string]any{
		"oldName": "新提案分组",
		"newName": "正式提案",
	})
	if renRec.Code != http.StatusOK {
		t.Fatalf("rename folder failed: %d %s", renRec.Code, renRec.Body.String())
	}
	got2, _ = srv.readInspiration(it2.ID)
	if got2.Folder != "正式提案" {
		t.Fatalf("expected renamed folder 正式提案 on it2, got %q", got2.Folder)
	}

	// 9. Delete folder 正式提案 -> items safely move back to ungrouped (Folder=="") and are NOT deleted
	delRec := doReq(t, h, srv.Token, http.MethodDelete, "/api/inspirations/folders?name="+url.QueryEscape("正式提案"), nil)
	if delRec.Code != http.StatusOK {
		t.Fatalf("delete folder failed: %d %s", delRec.Code, delRec.Body.String())
	}
	got2, err = srv.readInspiration(it2.ID)
	if err != nil || got2.Folder != "" {
		t.Fatalf("expected it2 preserved and moved to ungrouped, err=%v folder=%q", err, got2.Folder)
	}

	// 10. Deleting ALL remaining folders persists [] (must NOT re-seed defaults on next list).
	for _, f := range srv.loadSavedInspirationFolders() {
		dRec := doReq(t, h, srv.Token, http.MethodDelete, "/api/inspirations/folders?name="+url.QueryEscape(f), nil)
		if dRec.Code != http.StatusOK {
			t.Fatalf("delete folder %q failed: %d", f, dRec.Code)
		}
	}
	emptyListRec := doReq(t, h, srv.Token, http.MethodGet, "/api/inspirations", nil)
	var emptyListResp struct {
		Folders []string `json:"folders"`
	}
	_ = json.Unmarshal(emptyListRec.Body.Bytes(), &emptyListResp)
	if len(emptyListResp.Folders) != 0 {
		t.Fatalf("expected 0 folders after deleting all, got %v", emptyListResp.Folders)
	}

	// 11. Fresh server with pre-existing ungrouped item backfills matching default folder ONCE on first init.
	srv2, cancel2 := setupTestServer(t, mockSite.URL)
	defer cancel2()
	legacyItem, err := srv2.saveInspiration("", inspirationData{
		Title:  "手绘水彩猫咪绘本",
		Tags:   []string{"水彩", "绘本"},
		Prompt: "Watercolor cat storybook",
		Source: "local",
	})
	if err != nil {
		t.Fatal(err)
	}
	bfRec := doReq(t, srv2.Handler(), srv2.Token, http.MethodGet, "/api/inspirations", nil)
	if bfRec.Code != http.StatusOK {
		t.Fatalf("backfill list failed: %d", bfRec.Code)
	}
	gotLegacy, err := srv2.readInspiration(legacyItem.ID)
	if err != nil || gotLegacy.Folder != "插画绘本" {
		t.Fatalf("expected legacy ungrouped item backfilled to 插画绘本, got folder=%q err=%v", gotLegacy.Folder, err)
	}
}

func TestInspirationsLocalLikeFavoriteAndSiteLikeProxy(t *testing.T) {
	var likedTargetType, likedTargetID string
	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/interactions/like" {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			likedTargetType, _ = body["targetType"].(string)
			likedTargetID, _ = body["id"].(string)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"targetType":"inspiration","targetId":"insp_remote_1","liked":true,"likes":4}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer mockSite.Close()

	srv, cancel := setupTestServer(t, mockSite.URL)
	defer cancel()
	h := srv.Handler()

	it1, err := srv.saveInspiration("", inspirationData{Title: "灵感甲", Prompt: "prompt a", Source: "local"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = srv.saveInspiration("", inspirationData{Title: "灵感乙", Prompt: "prompt b", Source: "local"})
	if err != nil {
		t.Fatal(err)
	}

	// Toggle local liked & favorite via PATCH /api/inspirations/{id}
	patchRec := doReq(t, h, srv.Token, http.MethodPatch, "/api/inspirations/"+it1.ID, map[string]any{
		"liked":    true,
		"favorite": true,
	})
	if patchRec.Code != http.StatusOK {
		t.Fatalf("patch like/favorite failed: %d %s", patchRec.Code, patchRec.Body.String())
	}
	got1, err := srv.readInspiration(it1.ID)
	if err != nil || !got1.Liked || !got1.Favorite {
		t.Fatalf("expected liked=true favorite=true persisted, got liked=%v fav=%v err=%v", got1.Liked, got1.Favorite, err)
	}

	// GET /api/inspirations?favorite=1 returns only favorited items and reports favoriteCount
	favRec := doReq(t, h, srv.Token, http.MethodGet, "/api/inspirations?favorite=1", nil)
	if favRec.Code != http.StatusOK {
		t.Fatalf("list favorite=1 failed: %d %s", favRec.Code, favRec.Body.String())
	}
	var favResp struct {
		FavoriteCount int               `json:"favoriteCount"`
		Items         []inspirationItem `json:"items"`
	}
	_ = json.Unmarshal(favRec.Body.Bytes(), &favResp)
	if favResp.FavoriteCount != 1 || len(favResp.Items) != 1 || favResp.Items[0].ID != it1.ID {
		t.Fatalf("expected favoriteCount=1 and only it1, got count=%d items=%+v", favResp.FavoriteCount, favResp.Items)
	}

	// Logged-out POST /api/site/interactions/like returns 401
	_ = secrets.Delete(secrets.SiteToken)
	unauthRec := doReq(t, h, srv.Token, http.MethodPost, "/api/site/interactions/like", map[string]any{
		"targetType": "inspiration",
		"id":         "insp_remote_1",
	})
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when logged out, got %d %s", unauthRec.Code, unauthRec.Body.String())
	}

	// Logged-in POST /api/site/interactions/like forwards to site
	_ = secrets.Set(secrets.SiteToken, "hwt_like_test")
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })
	likeRec := doReq(t, h, srv.Token, http.MethodPost, "/api/site/interactions/like", map[string]any{
		"targetType": "inspiration",
		"id":         "insp_remote_1",
		"action":     "set",
	})
	if likeRec.Code != http.StatusOK {
		t.Fatalf("site interactions like proxy failed: %d %s", likeRec.Code, likeRec.Body.String())
	}
	if likedTargetType != "inspiration" || likedTargetID != "insp_remote_1" {
		t.Fatalf("expected forwarded targetType=inspiration id=insp_remote_1, got %q %q", likedTargetType, likedTargetID)
	}
}

func TestInspirationsAutoClassifyFolderOnCreateAndOrganize(t *testing.T) {
	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/ai/chat":
			var req struct {
				FeatureScope string `json:"featureScope"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			w.Header().Set("Content-Type", "application/json")
			if req.FeatureScope == "client_inspiration_classify" {
				_, _ = w.Write([]byte(`{"content":"{\"folder\":\"人物写真\"}"}`))
				return
			}
			_, _ = w.Write([]byte(`{"content":"{\"hasPrompt\":true,\"title\":\"极简护肤电商主图\",\"prompt\":\"minimalist skincare bottle product hero shot\",\"promptZh\":\"极简护肤品瓶身主图\",\"slots\":[],\"folder\":\"电商主图\",\"tags\":[\"电商\",\"主图\"]}"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockSite.Close()

	srv, cancel := setupTestServer(t, mockSite.URL)
	defer cancel()
	h := srv.Handler()
	_ = secrets.Set(secrets.SiteToken, "hwt_classify_test")
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })

	// 1. autoOrganize=true: AI parses prompt and creates/assigns new folder "电商主图"
	rr1 := doReq(t, h, srv.Token, http.MethodPost, "/api/inspirations", map[string]any{
		"rawText":      "minimalist skincare bottle product hero shot",
		"prompt":       "minimalist skincare bottle product hero shot",
		"autoOrganize": true,
	})
	if rr1.Code != http.StatusOK {
		t.Fatalf("create with autoOrganize failed: %d %s", rr1.Code, rr1.Body.String())
	}
	var res1 struct {
		Item inspirationItem `json:"item"`
	}
	_ = json.Unmarshal(rr1.Body.Bytes(), &res1)
	if res1.Item.Folder != "电商主图" {
		t.Fatalf("expected AI organize to assign new folder 电商主图, got %q", res1.Item.Folder)
	}

	// 2. autoOrganize=false & folder="" (1-click favorite): keyword fallback on prompt assigns "海报排版" without modal
	rr2 := doReq(t, h, srv.Token, http.MethodPost, "/api/inspirations", map[string]any{
		"title":        "城市音乐节视觉",
		"prompt":       "editorial poster layout with bold typography",
		"autoOrganize": false,
	})
	if rr2.Code != http.StatusOK {
		t.Fatalf("create favorite with keyword fallback failed: %d %s", rr2.Code, rr2.Body.String())
	}
	var res2 struct {
		Item inspirationItem `json:"item"`
	}
	_ = json.Unmarshal(rr2.Body.Bytes(), &res2)
	if res2.Item.Folder != "海报排版" {
		t.Fatalf("expected keyword fallback to assign 海报排版, got %q", res2.Item.Folder)
	}

	// 3. autoOrganize=false & no keyword match: AI classify assigns "人物写真"
	rr3 := doReq(t, h, srv.Token, http.MethodPost, "/api/inspirations", map[string]any{
		"title":        "夏日胶片街拍",
		"prompt":       "candid summer street snap on 35mm film",
		"autoOrganize": false,
	})
	if rr3.Code != http.StatusOK {
		t.Fatalf("create favorite with AI classify failed: %d %s", rr3.Code, rr3.Body.String())
	}
	var res3 struct {
		Item inspirationItem `json:"item"`
	}
	_ = json.Unmarshal(rr3.Body.Bytes(), &res3)
	if res3.Item.Folder != "人物写真" {
		t.Fatalf("expected AI classify to assign 人物写真, got %q", res3.Item.Folder)
	}
}

func TestSiteInspirationsFeedCachesAndSilentRefreshes(t *testing.T) {
	var upstreamCalls atomic.Int32
	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/inspirations/feed" {
			http.NotFound(w, r)
			return
		}
		n := upstreamCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":    true,
			"total": 1,
			"items": []map[string]any{
				{"id": "insp_plaza_1", "title": "广场灵感 v" + string(rune('0'+n))},
			},
		})
	}))
	defer mockSite.Close()

	srv, cancel := setupTestServer(t, mockSite.URL)
	defer cancel()
	h := srv.Handler()

	// 1. Cold fetch hits upstream once.
	rr1 := doReq(t, h, srv.Token, http.MethodGet, "/api/site/inspirations?limit=24&offset=0&sort=latest", nil)
	if rr1.Code != http.StatusOK || upstreamCalls.Load() != 1 {
		t.Fatalf("cold fetch failed: code=%d calls=%d body=%s", rr1.Code, upstreamCalls.Load(), rr1.Body.String())
	}

	// 2. Second fetch hits memory cache immediately without calling upstream.
	rr2 := doReq(t, h, srv.Token, http.MethodGet, "/api/site/inspirations?limit=24&offset=0&sort=latest", nil)
	if rr2.Code != http.StatusOK || upstreamCalls.Load() != 1 {
		t.Fatalf("expected memory cache hit without upstream call: code=%d calls=%d", rr2.Code, upstreamCalls.Load())
	}
	if !strings.Contains(rr2.Body.String(), `"cached":true`) {
		t.Fatalf("expected cached=true on cache hit, got: %s", rr2.Body.String())
	}

	// 3. Clear memory cache to simulate app restart; DB cache still serves immediately.
	srv.plazaCacheMu.Lock()
	srv.plazaCache = nil
	srv.plazaCacheMu.Unlock()

	rr3 := doReq(t, h, srv.Token, http.MethodGet, "/api/site/inspirations?limit=24&offset=0&sort=latest", nil)
	if rr3.Code != http.StatusOK || upstreamCalls.Load() != 1 {
		t.Fatalf("expected DB cache hit after restart: code=%d calls=%d", rr3.Code, upstreamCalls.Load())
	}
	if !strings.Contains(rr3.Body.String(), `"cached":true`) {
		t.Fatalf("expected cached=true from DB cache, got: %s", rr3.Body.String())
	}

	// 4. Explicit ?refresh=1 fetches fresh upstream data (v2) and updates cache.
	rr4 := doReq(t, h, srv.Token, http.MethodGet, "/api/site/inspirations?limit=24&offset=0&sort=latest&refresh=1", nil)
	if rr4.Code != http.StatusOK || upstreamCalls.Load() != 2 {
		t.Fatalf("expected refresh=1 to fetch upstream: code=%d calls=%d", rr4.Code, upstreamCalls.Load())
	}
	if !strings.Contains(rr4.Body.String(), "广场灵感 v2") {
		t.Fatalf("expected updated v2 payload on refresh=1, got: %s", rr4.Body.String())
	}
}

func TestInspirationsSkipRedundantClassifyOnSite402AndRetryOnParseErr(t *testing.T) {
	var mode atomic.Value
	mode.Store("402")
	var aiCalls atomic.Int32
	var classifyCalls atomic.Int32

	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/ai/chat" {
			http.NotFound(w, r)
			return
		}
		aiCalls.Add(1)
		var req struct {
			FeatureScope string `json:"featureScope"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.FeatureScope == "client_inspiration_classify" {
			classifyCalls.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		if mode.Load().(string) == "402" {
			w.WriteHeader(http.StatusPaymentRequired)
			_, _ = w.Write([]byte(`{"error":"文字/视觉模型按 Token 计费，请先验证邮箱领取体验金","code":"payment_required"}`))
			return
		}
		if req.FeatureScope == "client_inspiration_classify" {
			_, _ = w.Write([]byte(`{"content":"{\"folder\":\"人物写真\"}"}`))
			return
		}
		// Return non-JSON so organize fails with a parse error (not 401/402/403/429).
		_, _ = w.Write([]byte(`{"content":"not-valid-json"}`))
	}))
	defer mockSite.Close()

	srv, cancel := setupTestServer(t, mockSite.URL)
	defer cancel()
	h := srv.Handler()
	_ = secrets.Set(secrets.SiteToken, "hwt_skip_402_test")
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })

	// 1. Create with autoOrganize=true when /api/ai/chat returns 402 and no keyword matches:
	// must only hit /api/ai/chat once (never fire a second classify call).
	rr1 := doReq(t, h, srv.Token, http.MethodPost, "/api/inspirations", map[string]any{
		"title":        "夏日胶片街拍",
		"prompt":       "candid summer street snap on 35mm film",
		"autoOrganize": true,
	})
	if rr1.Code != http.StatusOK {
		t.Fatalf("create on 402 should still succeed locally: %d %s", rr1.Code, rr1.Body.String())
	}
	if aiCalls.Load() != 1 || classifyCalls.Load() != 0 {
		t.Fatalf("expected 1 ai/chat call and 0 classify calls on 402, got aiCalls=%d classifyCalls=%d", aiCalls.Load(), classifyCalls.Load())
	}

	// 2. Clip with autoOrganize=true when /api/ai/chat returns 402 and a keyword matches:
	// background goroutine hits /api/ai/chat once, skips classify AI, and still assigns keyword folder.
	aiCalls.Store(0)
	classifyCalls.Store(0)
	clipRec := doReq(t, h, srv.Token, http.MethodPost, "/api/inspirations/clip", map[string]any{
		"title":        "城市音乐节视觉",
		"prompt":       "editorial poster layout with bold typography",
		"autoOrganize": true,
	})
	if clipRec.Code != http.StatusOK {
		t.Fatalf("clip failed: %d %s", clipRec.Code, clipRec.Body.String())
	}
	var clipResp struct {
		Item inspirationItem `json:"item"`
	}
	_ = json.Unmarshal(clipRec.Body.Bytes(), &clipResp)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if aiCalls.Load() >= 1 {
			if got, gErr := srv.readInspiration(clipResp.Item.ID); gErr == nil && got.Folder == "海报排版" {
				break
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	time.Sleep(150 * time.Millisecond)
	if aiCalls.Load() != 1 || classifyCalls.Load() != 0 {
		t.Fatalf("clip on 402 expected 1 ai/chat call and 0 classify calls, got aiCalls=%d classifyCalls=%d", aiCalls.Load(), classifyCalls.Load())
	}
	gotClip, err := srv.readInspiration(clipResp.Item.ID)
	if err != nil || gotClip.Folder != "海报排版" {
		t.Fatalf("expected keyword fallback folder 海报排版 on clip, got %q (err=%v)", gotClip.Folder, err)
	}

	// 3. When organize fails with a parse error (not 401/402/403/429), classify fallback still runs.
	mode.Store("parse_err")
	aiCalls.Store(0)
	classifyCalls.Store(0)
	rr3 := doReq(t, h, srv.Token, http.MethodPost, "/api/inspirations", map[string]any{
		"title":        "夏日胶片街拍",
		"prompt":       "candid summer street snap on 35mm film",
		"autoOrganize": true,
	})
	if rr3.Code != http.StatusOK {
		t.Fatalf("create on parse_err failed: %d %s", rr3.Code, rr3.Body.String())
	}
	var res3 struct {
		Item inspirationItem `json:"item"`
	}
	_ = json.Unmarshal(rr3.Body.Bytes(), &res3)
	if aiCalls.Load() != 2 || classifyCalls.Load() != 1 || res3.Item.Folder != "人物写真" {
		t.Fatalf("expected organize + classify fallback on parse_err, got aiCalls=%d classifyCalls=%d folder=%q", aiCalls.Load(), classifyCalls.Load(), res3.Item.Folder)
	}
}



func TestInspirationHideAndNsfwFilter(t *testing.T) {
	var mu sync.Mutex
	var upstreamFeeds []string
	var upstreamHidden []string
	var upstreamPrefCalls []bool
	var failUpstream atomic.Bool

	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failUpstream.Load() {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"error":"upstream down"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/inspirations/feed":
			mu.Lock()
			upstreamFeeds = append(upstreamFeeds, r.URL.RawQuery)
			mu.Unlock()
			hideNsfw := r.URL.Query().Get("hideNsfw") != "0"
			items := []map[string]any{
				{"id": "insp_1", "title": "Safe 1", "isNsfw": false},
				{"id": "insp_2", "title": "Safe 2", "isNsfw": false},
			}
			if !hideNsfw {
				items = append(items, map[string]any{"id": "insp_3", "title": "NSFW 3", "isNsfw": true})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":         true,
				"items":      items,
				"total":      len(items),
				"offset":     0,
				"nextOffset": len(items),
				"hasMore":    false,
				"hideNsfw":   hideNsfw,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/me/hidden-inspirations":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			if id, ok := body["id"].(string); ok && id != "" {
				upstreamHidden = append(upstreamHidden, id)
			}
			if ids, ok := body["ids"].([]any); ok {
				for _, x := range ids {
					if s, ok := x.(string); ok && s != "" {
						upstreamHidden = append(upstreamHidden, s)
					}
				}
			}
			outIDs := append([]string(nil), upstreamHidden...)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "ids": outIDs, "total": len(outIDs)})
		case r.Method == http.MethodGet && r.URL.Path == "/api/me/hidden-inspirations":
			mu.Lock()
			outIDs := append([]string(nil), upstreamHidden...)
			mu.Unlock()
			items := make([]map[string]any, 0, len(outIDs))
			for _, id := range outIDs {
				items = append(items, map[string]any{"id": id, "title": "Title " + id})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "ids": outIDs, "items": items, "total": len(outIDs)})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/me/hidden-inspirations/") && strings.HasSuffix(r.URL.Path, "/unhide"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/me/hidden-inspirations/"), "/unhide")
			mu.Lock()
			next := upstreamHidden[:0]
			for _, x := range upstreamHidden {
				if x != id {
					next = append(next, x)
				}
			}
			upstreamHidden = next
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "id": id, "hidden": false})
		case r.Method == http.MethodPost && r.URL.Path == "/api/me/preferences":
			var body struct {
				HideNsfw bool `json:"hideNsfw"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			upstreamPrefCalls = append(upstreamPrefCalls, body.HideNsfw)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "hideNsfw": body.HideNsfw})
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not found"}`))
		}
	}))
	defer mockSite.Close()

	srv, cancel := setupTestServer(t, mockSite.URL)
	defer cancel()
	h := srv.Handler()

	// Default HideNsfw is true
	if !settings.Get().HideNsfwEnabled() {
		t.Fatalf("expected HideNsfwEnabled default true")
	}

	// Anonymous user cannot turn OFF hideNsfw
	rrAnonPref := doReq(t, h, srv.Token, http.MethodPost, "/api/site/preferences/nsfw", map[string]any{"hideNsfw": false})
	if rrAnonPref.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when anon disables hideNsfw, got %d %s", rrAnonPref.Code, rrAnonPref.Body.String())
	}

	// Anonymous user CAN hide locally
	rrAnonHide := doReq(t, h, srv.Token, http.MethodPost, "/api/site/inspirations/insp_1/hide", map[string]any{"reason": "skip"})
	if rrAnonHide.Code != http.StatusOK {
		t.Fatalf("anon hide failed: %d %s", rrAnonHide.Code, rrAnonHide.Body.String())
	}

	// Anonymous feed defaults to hideNsfw=1 and filters insp_1 while preserving nextOffset=2
	rrFeed1 := doReq(t, h, srv.Token, http.MethodGet, "/api/site/inspirations?sort=latest&limit=24&hideNsfw=0", nil)
	if rrFeed1.Code != http.StatusOK {
		t.Fatalf("anon feed failed: %d %s", rrFeed1.Code, rrFeed1.Body.String())
	}
	var feed1 struct {
		Items      []map[string]any `json:"items"`
		NextOffset int              `json:"nextOffset"`
		HideNsfw   bool             `json:"hideNsfw"`
	}
	_ = json.Unmarshal(rrFeed1.Body.Bytes(), &feed1)
	if !feed1.HideNsfw {
		t.Fatalf("expected anon feed forced hideNsfw=true")
	}
	if len(feed1.Items) != 1 || feed1.Items[0]["id"] != "insp_2" || feed1.NextOffset != 2 {
		t.Fatalf("unexpected anon filtered feed: %+v", feed1)
	}

	// Unhide insp_1 and verify cached plaza payload still contains insp_1 (cache not mutated!)
	rrUnhide := doReq(t, h, srv.Token, http.MethodPost, "/api/site/inspirations/insp_1/unhide", map[string]any{})
	if rrUnhide.Code != http.StatusOK {
		t.Fatalf("anon unhide failed: %d %s", rrUnhide.Code, rrUnhide.Body.String())
	}
	mu.Lock()
	feedsBefore := len(upstreamFeeds)
	mu.Unlock()
	rrFeed2 := doReq(t, h, srv.Token, http.MethodGet, "/api/site/inspirations?sort=latest&limit=24", nil)
	var feed2 struct {
		Items  []map[string]any `json:"items"`
		Cached bool             `json:"cached"`
	}
	_ = json.Unmarshal(rrFeed2.Body.Bytes(), &feed2)
	if !feed2.Cached || len(feed2.Items) != 2 {
		t.Fatalf("expected cached payload with 2 unmutated items, got cached=%v len=%d", feed2.Cached, len(feed2.Items))
	}
	mu.Lock()
	if len(upstreamFeeds) != feedsBefore {
		t.Fatalf("expected cache hit without upstream call, got %d -> %d", feedsBefore, len(upstreamFeeds))
	}
	mu.Unlock()

	// Log in and test NSFW toggle + separate safe/all cache bucket + offline fallback
	_ = secrets.Set(secrets.SiteToken, "hwt_test_token")
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })
	_, _ = settings.Update(func(st *settings.Settings) error {
		st.HideNsfw = nil
		return nil
	})
	if !srv.Site.LoggedIn() {
		t.Skip("site client requires active token reload in this harness")
	}

	rrPrefOff := doReq(t, h, srv.Token, http.MethodPost, "/api/site/preferences/nsfw", map[string]any{"hideNsfw": false})
	if rrPrefOff.Code != http.StatusOK {
		t.Fatalf("auth disable hideNsfw failed: %d %s", rrPrefOff.Code, rrPrefOff.Body.String())
	}
	if settings.Get().HideNsfwEnabled() {
		t.Fatalf("expected HideNsfwEnabled false after toggle")
	}
	mu.Lock()
	if len(upstreamPrefCalls) != 1 || upstreamPrefCalls[0] {
		t.Fatalf("expected upstream preference call [false], got %v", upstreamPrefCalls)
	}
	mu.Unlock()

	rrAll := doReq(t, h, srv.Token, http.MethodGet, "/api/site/inspirations?sort=latest&limit=24", nil)
	var feedAll struct {
		Items    []map[string]any `json:"items"`
		HideNsfw bool             `json:"hideNsfw"`
	}
	_ = json.Unmarshal(rrAll.Body.Bytes(), &feedAll)
	if feedAll.HideNsfw || len(feedAll.Items) != 3 {
		t.Fatalf("expected 3 items in all bucket, got hideNsfw=%v len=%d", feedAll.HideNsfw, len(feedAll.Items))
	}

	// Hide while upstream is offline still persists locally and returns syncError
	failUpstream.Store(true)
	rrOffHide := doReq(t, h, srv.Token, http.MethodPost, "/api/site/inspirations/insp_2/hide", map[string]any{})
	if rrOffHide.Code != http.StatusOK {
		t.Fatalf("offline hide failed: %d %s", rrOffHide.Code, rrOffHide.Body.String())
	}
	var offRes map[string]any
	_ = json.Unmarshal(rrOffHide.Body.Bytes(), &offRes)
	if offRes["synced"] != false || offRes["syncError"] == "" {
		t.Fatalf("expected synced=false with syncError, got %+v", offRes)
	}
}

func TestInspirationsReversePromptPersistsPromptAndFixesDefaultTitle(t *testing.T) {
	mockVision := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		resp := `{"prompt":"Warm paper hand-drawn watercolor illustration of an orange tabby cat beside a ceramic pour-over coffee mug on a wooden desk, soft morning window light","promptZh":"暖纸手绘水彩插画，一只橘猫端坐在木质书桌的陶瓷手冲咖啡杯旁，柔和清晨窗光","title":"暖纸手绘橘猫咖啡插画","ratio":"3:4","style":"暖纸水彩手绘"}`
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": resp}}},
		})
	}))
	defer mockVision.Close()

	srv, cancel := setupTestServer(t, "")
	defer cancel()
	h := srv.Handler()

	// Configure mock vision text provider as default vision route.
	rrProv := doReq(t, h, srv.Token, http.MethodPost, "/api/providers", map[string]any{
		"id": "rev-vision", "name": "rev-vision", "kind": "openai", "purpose": "text",
		"baseUrl": mockVision.URL + "/v1", "apiKey": "mock", "enabled": true,
		"models": []any{map[string]any{"id": "gpt-4o-mini", "kind": "text", "canVision": true}},
	})
	if rrProv.Code != http.StatusOK {
		t.Fatalf("add provider failed: %d %s", rrProv.Code, rrProv.Body.String())
	}

	tmp := t.TempDir()
	imgPath := filepath.Join(tmp, "cat.jpg")
	var imgBuf bytes.Buffer
	if err := jpeg.Encode(&imgBuf, image.NewRGBA(image.Rect(0, 0, 48, 64)), nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(imgPath, imgBuf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}

	// 1. Default/placeholder title ("未命名灵感") with empty prompt -> reverse-prompt persists prompt, promptZh, rawText, clears PromptInvalid, and replaces default title.
	itDefault, err := srv.saveInspiration("", inspirationData{
		Title:     "",
		ImagePath: imgPath,
		Source:    "import",
	})
	if err != nil {
		t.Fatal(err)
	}
	if itDefault.Title != "未命名灵感" || !itDefault.PromptInvalid {
		t.Fatalf("expected default title 未命名灵感 and promptInvalid=true, got title=%q invalid=%v", itDefault.Title, itDefault.PromptInvalid)
	}

	rr1 := doReq(t, h, srv.Token, http.MethodPost, "/api/inspirations/"+itDefault.ID+"/reverse-prompt", map[string]any{})
	if rr1.Code != http.StatusOK {
		t.Fatalf("reverse-prompt failed: %d %s", rr1.Code, rr1.Body.String())
	}
	var res1 struct {
		OK           bool            `json:"ok"`
		TitleUpdated bool            `json:"titleUpdated"`
		Item         inspirationItem `json:"item"`
	}
	if err := json.Unmarshal(rr1.Body.Bytes(), &res1); err != nil {
		t.Fatal(err)
	}
	if !res1.OK || !res1.TitleUpdated || res1.Item.Title != "暖纸手绘橘猫咖啡插画" {
		t.Fatalf("expected title updated to 暖纸手绘橘猫咖啡插画, got %+v", res1)
	}
	if res1.Item.PromptInvalid || !strings.Contains(res1.Item.Prompt, "orange tabby cat") || !strings.Contains(res1.Item.PromptZh, "橘猫") || res1.Item.RawText != res1.Item.Prompt {
		t.Fatalf("expected persisted prompt/promptZh/rawText and promptInvalid=false, got %+v", res1.Item)
	}
	stored1, err := srv.readInspiration(itDefault.ID)
	if err != nil || stored1.Title != "暖纸手绘橘猫咖啡插画" || stored1.Prompt != res1.Item.Prompt || stored1.RawText != res1.Item.Prompt || stored1.PromptInvalid {
		t.Fatalf("expected persisted item in DB, got %+v err=%v", stored1, err)
	}

	// 2. Custom non-placeholder title is preserved while prompt/rawText are still persisted.
	itCustom, err := srv.saveInspiration("", inspirationData{
		Title:     "我的手工咖啡馆参考",
		ImagePath: imgPath,
		Source:    "import",
	})
	if err != nil {
		t.Fatal(err)
	}
	rr2 := doReq(t, h, srv.Token, http.MethodPost, "/api/inspirations/"+itCustom.ID+"/reverse-prompt", map[string]any{})
	if rr2.Code != http.StatusOK {
		t.Fatalf("reverse-prompt custom failed: %d %s", rr2.Code, rr2.Body.String())
	}
	var res2 struct {
		TitleUpdated bool            `json:"titleUpdated"`
		Item         inspirationItem `json:"item"`
	}
	_ = json.Unmarshal(rr2.Body.Bytes(), &res2)
	if res2.TitleUpdated || res2.Item.Title != "我的手工咖啡馆参考" || res2.Item.PromptInvalid || res2.Item.Prompt == "" {
		t.Fatalf("expected custom title preserved and prompt saved, got %+v", res2)
	}
}

func TestSiteSocialProxyRoutes(t *testing.T) {
	var mu sync.Mutex
	var lastCommentText string
	var cardAuthHeaders []string
	var followActions []string
	var togglePayload map[string]any

	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/works/work_42/comments":
			var body struct {
				Text string `json:"text"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			lastCommentText = body.Text
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"comment": map[string]any{
					"id":   "cmt_1",
					"text": body.Text,
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/users/alice_art/card":
			auth := r.Header.Get("Authorization")
			mu.Lock()
			cardAuthHeaders = append(cardAuthHeaders, auth)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":        true,
				"username":  "alice_art",
				"following": auth != "",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/users/alice_art/follow":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			act, _ := body["action"].(string)
			mu.Lock()
			followActions = append(followActions, act)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":        true,
				"username":  "alice_art",
				"action":    act,
				"following": act != "unfollow",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/interactions/toggle":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			togglePayload = body
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":         true,
				"targetType": body["targetType"],
				"targetId":   body["targetId"],
				"action":     body["action"],
				"active":     true,
				"count":      7,
			})
		default:
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "not found: " + r.URL.Path})
		}
	}))
	defer mockSite.Close()

	srv, cancel := setupTestServer(t, mockSite.URL)
	defer cancel()
	h := srv.Handler()

	// Ensure logged-out state
	_ = secrets.Delete(secrets.SiteToken)
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })

	// 1. Logged-out: 3 auth-required routes must return 401
	recCmtUnauth := doReq(t, h, srv.Token, http.MethodPost, "/api/site/works/work_42/comments", map[string]any{"text": "赞"})
	if recCmtUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for logged-out work comment, got %d %s", recCmtUnauth.Code, recCmtUnauth.Body.String())
	}
	recFollowUnauth := doReq(t, h, srv.Token, http.MethodPost, "/api/site/users/alice_art/follow", nil)
	if recFollowUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for logged-out user follow, got %d %s", recFollowUnauth.Code, recFollowUnauth.Body.String())
	}
	recToggleUnauth := doReq(t, h, srv.Token, http.MethodPost, "/api/site/interactions/toggle", map[string]any{
		"targetType": "work",
		"targetId":   "work_42",
		"action":     "like",
	})
	if recToggleUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for logged-out interaction toggle, got %d %s", recToggleUnauth.Code, recToggleUnauth.Body.String())
	}

	// 2. Logged-out: GET /api/site/users/{username}/card uses optional auth (public GET succeeds)
	recCardAnon := doReq(t, h, srv.Token, http.MethodGet, "/api/site/users/alice_art/card", nil)
	if recCardAnon.Code != http.StatusOK || !strings.Contains(recCardAnon.Body.String(), `"following":false`) {
		t.Fatalf("expected logged-out user card 200 with following=false, got %d %s", recCardAnon.Code, recCardAnon.Body.String())
	}

	// Authenticate client
	_ = secrets.Set(secrets.SiteToken, "hwt_social_proxy_test")

	// 3. Logged-in: GET /api/site/users/{username}/card forwards auth header
	recCardAuth := doReq(t, h, srv.Token, http.MethodGet, "/api/site/users/alice_art/card", nil)
	if recCardAuth.Code != http.StatusOK || !strings.Contains(recCardAuth.Body.String(), `"following":true`) {
		t.Fatalf("expected logged-in user card 200 with following=true, got %d %s", recCardAuth.Code, recCardAuth.Body.String())
	}
	mu.Lock()
	if len(cardAuthHeaders) != 2 || cardAuthHeaders[0] != "" || !strings.HasPrefix(cardAuthHeaders[1], "Bearer ") {
		mu.Unlock()
		t.Fatalf("unexpected card auth headers: %#v", cardAuthHeaders)
	}
	mu.Unlock()

	// 4. Logged-in: POST /api/site/works/{id}/comments rejects empty text and forwards valid comment
	recCmtEmpty := doReq(t, h, srv.Token, http.MethodPost, "/api/site/works/work_42/comments", map[string]any{"text": "   "})
	if recCmtEmpty.Code != http.StatusBadRequest || !strings.Contains(recCmtEmpty.Body.String(), "评论内容不能为空") {
		t.Fatalf("expected 400 评论内容不能为空, got %d %s", recCmtEmpty.Code, recCmtEmpty.Body.String())
	}
	recCmtOK := doReq(t, h, srv.Token, http.MethodPost, "/api/site/works/work_42/comments", map[string]any{"text": "  画风很治愈！  "})
	if recCmtOK.Code != http.StatusOK || !strings.Contains(recCmtOK.Body.String(), `"id":"cmt_1"`) {
		t.Fatalf("expected 200 for work comment, got %d %s", recCmtOK.Code, recCmtOK.Body.String())
	}
	mu.Lock()
	if lastCommentText != "画风很治愈！" {
		mu.Unlock()
		t.Fatalf("expected trimmed comment forwarded, got %q", lastCommentText)
	}
	mu.Unlock()

	// 5. Logged-in: POST /api/site/users/{username}/follow defaults to {"action":"toggle"} and preserves explicit action
	recFollowDef := doReq(t, h, srv.Token, http.MethodPost, "/api/site/users/alice_art/follow", nil)
	if recFollowDef.Code != http.StatusOK || !strings.Contains(recFollowDef.Body.String(), `"action":"toggle"`) {
		t.Fatalf("expected 200 default toggle follow, got %d %s", recFollowDef.Code, recFollowDef.Body.String())
	}
	recFollowExplicit := doReq(t, h, srv.Token, http.MethodPost, "/api/site/users/alice_art/follow", map[string]any{"action": "unfollow"})
	if recFollowExplicit.Code != http.StatusOK || !strings.Contains(recFollowExplicit.Body.String(), `"following":false`) {
		t.Fatalf("expected 200 explicit unfollow, got %d %s", recFollowExplicit.Code, recFollowExplicit.Body.String())
	}
	mu.Lock()
	if len(followActions) != 2 || followActions[0] != "toggle" || followActions[1] != "unfollow" {
		mu.Unlock()
		t.Fatalf("unexpected follow actions forwarded: %#v", followActions)
	}
	mu.Unlock()

	// 6. Logged-in: POST /api/site/interactions/toggle rejects missing target fields and forwards valid payload
	recToggleBad := doReq(t, h, srv.Token, http.MethodPost, "/api/site/interactions/toggle", map[string]any{"action": "like"})
	if recToggleBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing targetType/targetId, got %d %s", recToggleBad.Code, recToggleBad.Body.String())
	}
	recToggleOK := doReq(t, h, srv.Token, http.MethodPost, "/api/site/interactions/toggle", map[string]any{
		"targetType": "work",
		"targetId":   "work_42",
		"action":     "like",
	})
	if recToggleOK.Code != http.StatusOK || !strings.Contains(recToggleOK.Body.String(), `"count":7`) {
		t.Fatalf("expected 200 for interaction toggle, got %d %s", recToggleOK.Code, recToggleOK.Body.String())
	}
	mu.Lock()
	if togglePayload["targetType"] != "work" || togglePayload["targetId"] != "work_42" || togglePayload["action"] != "like" {
		mu.Unlock()
		t.Fatalf("unexpected toggle payload forwarded: %#v", togglePayload)
	}
	mu.Unlock()
}
