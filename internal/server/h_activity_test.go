package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/settings"
)

func TestSiteActivitiesFetchAndSWRCache(t *testing.T) {
	pulseHits := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/community/pulse":
			pulseHits++
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"activeActivity": map[string]any{
					"id":            "topic_1798249617614_607d",
					"title":         "活动贴：拒绝网红脸！晒出有辨识度的角色",
					"rawTitle":      "活动贴：拒绝网红脸！晒出有辨识度的角色",
					"summary":       "旧图/翻车图直接发楼下，前 20 位直充 20 张 1K",
					"category":      "showcase",
					"categoryLabel": "AI 交流区",
					"url":           "/t/topic_1798249617614_607d",
					"replyCount":    3,
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	srv, _ := setupTestServer(t, ts.URL)
	h := srv.Handler()

	rr := doReq(t, h, srv.Token, http.MethodGet, "/api/site/activities", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/site/activities status=%d body=%s", rr.Code, rr.Body.String())
	}
	var res siteActivitiesFeed
	if err := json.Unmarshal(rr.Body.Bytes(), &res); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if res.ActiveActivity == nil || res.ActiveActivity.ID != "topic_1798249617614_607d" {
		t.Fatalf("expected activeActivity topic_1798249617614_607d, got %+v", res.ActiveActivity)
	}
	if strings.HasPrefix(res.ActiveActivity.Title, "活动贴：") {
		t.Fatalf("expected redundant prefix stripped, got %q", res.ActiveActivity.Title)
	}
	if !strings.HasSuffix(res.ActiveActivity.Href, "/t/topic_1798249617614_607d") {
		t.Fatalf("unexpected href: %q", res.ActiveActivity.Href)
	}
	if len(res.ActiveActivities) != 1 {
		t.Fatalf("expected 1 active activity, got %d", len(res.ActiveActivities))
	}

	// Second call within TTL hits KV cache without hitting upstream again.
	rr2 := doReq(t, h, srv.Token, http.MethodGet, "/api/site/activities?swr=1", nil)
	if rr2.Code != http.StatusOK {
		t.Fatalf("cached GET status=%d", rr2.Code)
	}
	if pulseHits != 1 {
		t.Fatalf("expected 1 upstream hit (cached), got %d", pulseHits)
	}
}

func TestSiteActivitySubmitRequiresAuthAndUploadsLocalWork(t *testing.T) {
	var uploadedCat string
	var postedPath string
	var postedBody map[string]any

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/studio/uploads":
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			uploadedCat, _ = b["cat"].(string)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":  true,
				"url": "/uploads/UPL-test-activity.png",
			})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/forum/topics/"):
			postedPath = r.URL.Path
			_ = json.NewDecoder(r.Body).Decode(&postedBody)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":             true,
				"topicId":        "topic_1798249617614_607d",
				"replyId":        "rep_test_939",
				"rewardedFree1k": 1,
				"images":         []string{"/uploads/UPL-test-activity.png"},
				"sharedPrompt":   postedBody["sharedPrompt"],
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	srv, _ := setupTestServer(t, ts.URL)
	h := srv.Handler()

	// 1. Logged out -> 401 auth_required.
	rrUnauth := doReq(t, h, srv.Token, http.MethodPost, "/api/site/activities/topic_1798249617614_607d/submit", map[string]any{
		"text": "hello",
	})
	if rrUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when logged out, got %d body=%s", rrUnauth.Code, rrUnauth.Body.String())
	}

	// Simulate logged-in desktop session token.
	if err := secrets.Set(secrets.SiteToken, "hwt_test_token_939"); err != nil {
		t.Fatalf("set site token: %v", err)
	}
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })

	// 2. Reject invalid topic ID and path traversal.
	rrBadTopic := doReq(t, h, srv.Token, http.MethodPost, "/api/site/activities/bad!id/submit", map[string]any{
		"text": "test",
	})
	if rrBadTopic.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid topic id, got %d", rrBadTopic.Code)
	}
	rrTraversal := doReq(t, h, srv.Token, http.MethodPost, "/api/site/activities/topic_1798249617614_607d/submit", map[string]any{
		"imagePath": "../secret.png",
		"text":      "test",
	})
	if rrTraversal.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for relative path traversal, got %d body=%s", rrTraversal.Code, rrTraversal.Body.String())
	}

	// 3. Create a real local PNG inside WorksDir and submit with opt-in sharedPrompt.
	worksDir := settings.Get().WorksDir
	_ = os.MkdirAll(worksDir, 0o755)
	pngBytes := []byte{
		0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A,
		0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x02, 0x00, 0x00, 0x00, 0x90, 0x77, 0x53,
		0xDE, 0x00, 0x00, 0x00, 0x0C, 0x49, 0x44, 0x41,
		0x54, 0x08, 0xD7, 0x63, 0xF8, 0xCF, 0xC0, 0x00,
		0x00, 0x03, 0x01, 0x01, 0x00, 0x18, 0xDD, 0x8D,
		0xB0, 0x00, 0x00, 0x00, 0x00, 0x49, 0x45, 0x4E,
		0x44, 0xAE, 0x42, 0x60, 0x82,
	}
	localImgPath := filepath.Join(worksDir, "activity_test_portrait.png")
	if err := os.WriteFile(localImgPath, pngBytes, 0o644); err != nil {
		t.Fatalf("write png: %v", err)
	}

	rrOK := doReq(t, h, srv.Token, http.MethodPost, "/api/site/activities/topic_1798249617614_607d/submit", map[string]any{
		"imagePath":     "activity_test_portrait.png",
		"text":          "桌面端直接来交个作业",
		"includePrompt": true,
		"sharedPrompt":  "电影感街拍人像，85mm 镜头，自然肤质",
		"mountedStyle":  "FE-061",
	})
	if rrOK.Code != http.StatusOK {
		t.Fatalf("expected 200 submit, got %d body=%s", rrOK.Code, rrOK.Body.String())
	}
	if uploadedCat != "forum" {
		t.Fatalf("expected upload cat=forum, got %q", uploadedCat)
	}
	if postedPath != "/api/forum/topics/topic_1798249617614_607d/replies" {
		t.Fatalf("unexpected postedPath: %q", postedPath)
	}
	if gotPrompt, _ := postedBody["sharedPrompt"].(string); gotPrompt != "电影感街拍人像，85mm 镜头，自然肤质" {
		t.Fatalf("expected sharedPrompt forwarded, got %q", gotPrompt)
	}
	var okBody map[string]any
	_ = json.Unmarshal(rrOK.Body.Bytes(), &okBody)
	if okBody["replyId"] != "rep_test_939" || int(okBody["rewardedFree1k"].(float64)) != 1 {
		t.Fatalf("unexpected submit response: %+v", okBody)
	}
}
