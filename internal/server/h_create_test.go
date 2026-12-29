package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/jobs"
	"github.com/yang0/handraw-client/internal/prompt"
	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/store"
)

func TestProtectedStyleCloudComposeCarriesComicBubbleAndNarrationDirectives_980(t *testing.T) {
	fakeSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v1/community/resources" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"items": []map[string]any{
					{
						"id":            "FI-030",
						"code":          "FI-030",
						"kind":          "style",
						"sourceType":    "exclusive",
						"name":          "冷绿低饱和精密电影感",
						"description":   "电影感专属画风",
						"image":         "/uploads/fi030.webp",
						"unlockCost":    0,
						"unlocked":      true,
						"isMine":        false,
						"promptHidden":  true,
						"siteModelOnly": true,
					},
				},
			})
		case r.URL.Path == "/api/economy/public-models" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"specifications": []map[string]any{
					{"id": "spec-1", "model": "gpt-image-2.6", "resolution": "1k", "quality": "standard", "enabled": true, "verified": true},
				},
			})
		case r.URL.Path == "/api/studio/quote" && r.Method == http.MethodPost:
			_ = json.NewEncoder(w).Encode(map[string]any{"quoteId": "q-980", "totalCents": 0, "freeCount": 2})
		default:
			http.NotFound(w, r)
		}
	}))
	defer fakeSite.Close()

	srv, cancel := setupTestServer(t, fakeSite.URL)
	defer cancel()
	_ = secrets.Set(secrets.SiteToken, "tok_test_980")
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })

	h := srv.Handler()
	rules := srv.Rules()

	// 1. /api/prompt with protected style FI-030 and layout=="" still carries ComicStoryboardTags.
	rrPrev := doReq(t, h, srv.Token, http.MethodPost, "/api/prompt", map[string]any{
		"style":          "FI-030",
		"layout":         "",
		"theme":          "午夜停尸间，陈默颤抖着接起响铃手机",
		"mode":           "graphic-text",
		"comicNarration": true,
		"comicBubble":    true,
	})
	if rrPrev.Code != http.StatusOK {
		t.Fatalf("/api/prompt failed: %d %s", rrPrev.Code, rrPrev.Body.String())
	}
	var prevResp struct {
		Result prompt.Result `json:"result"`
	}
	if err := json.Unmarshal(rrPrev.Body.Bytes(), &prevResp); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prevResp.Result.Primary, rules.ComicNarrationInstruction) ||
		!strings.Contains(prevResp.Result.Primary, rules.ComicBubbleInstruction) {
		t.Fatalf("protected style preview with layout==\"\" missing comic directives: %s", prevResp.Result.Primary)
	}

	// 2. /api/generate on site:gpt-image-2.6 with protected FI-030 and layout=="":
	//    siteBody.theme MUST explicitly carry both ComicNarrationInstruction & ComicBubbleInstruction.
	rrGen := doReq(t, h, srv.Token, http.MethodPost, "/api/generate", map[string]any{
		"mode":            "series",
		"modelRef":        "site:gpt-image-2.6",
		"resolution":      "1k",
		"confirmed":       true,
		"originalRequest": "《午夜十三响》第1集",
		"items": []map[string]any{
			{
				"style":          "FI-030",
				"layout":         "",
				"mode":           "graphic-text",
				"ratio":          "3:4",
				"theme":          "停尸间惨白灯光下，陈默盯着手机屏幕上的来电显示「爸爸」。",
				"text":           "旁白：午夜零点。\n陈默：「爸？你不是已经……」",
				"comicNarration": true,
				"comicBubble":    true,
			},
		},
	})
	if rrGen.Code != http.StatusOK {
		t.Fatalf("/api/generate failed: %d %s", rrGen.Code, rrGen.Body.String())
	}
	var genResp struct {
		Images []store.Image `json:"images"`
	}
	if err := json.Unmarshal(rrGen.Body.Bytes(), &genResp); err != nil || len(genResp.Images) != 1 {
		t.Fatalf("decode /api/generate failed: err=%v len=%d body=%s", err, len(genResp.Images), rrGen.Body.String())
	}
	var spec jobs.Spec
	if err := json.Unmarshal(genResp.Images[0].Meta, &spec); err != nil {
		t.Fatalf("unmarshal image meta failed: %v", err)
	}
	if pfs, _ := spec.SiteBody["promptFromSkill"].(bool); pfs {
		t.Fatalf("protected style FI-030 must leave promptFromSkill unset for server-side compose, got true")
	}
	siteTheme, _ := spec.SiteBody["theme"].(string)
	if !strings.Contains(siteTheme, rules.ComicNarrationInstruction) || !strings.Contains(siteTheme, rules.ComicBubbleInstruction) {
		t.Fatalf("protected siteBody.theme missing comic directives when layout==\"\": %s", siteTheme)
	}

	// 3. OrderedComicText on protected style FI-030 via internal executeGenerate:
	//    siteBody.theme MUST carry ComicStoryboardTags AND clear "主题：" separation before lettering lines.
	runRes, err := srv.executeGenerate(context.Background(), generateRequest{
		Mode:       "canvas",
		ModelRef:   "site:gpt-image-2.6",
		Resolution: "1k",
		Confirmed:  true,
		Items: []generateItem{
			{
				orderedComicText: true,
				Style:            "FI-030",
				Layout:           "SB-002",
				Mode:             "graphic-text",
				Ratio:            "3:4",
				Theme:            orderedComicLetteringGuide + "\n旁白：「我等了三个小时。」\n对白气泡（指向林遥）：「看清楚时间。」",
				Extra:            eventMarker + "林遥把回执拍在桌上。",
				ComicNarration:   true,
				ComicBubble:      true,
			},
		},
	})
	if err != nil {
		t.Fatalf("executeGenerate ordered protected failed: %v", err)
	}
	ordImgs, _ := runRes["images"].([]store.Image)
	if len(ordImgs) != 1 {
		t.Fatalf("executeGenerate expected 1 image, got %d (%#v)", len(ordImgs), runRes["images"])
	}
	var ordSpec jobs.Spec
	if err := json.Unmarshal(ordImgs[0].Meta, &ordSpec); err != nil {
		t.Fatalf("unmarshal ordered spec failed: %v", err)
	}
	ordTheme, _ := ordSpec.SiteBody["theme"].(string)
	if !strings.Contains(ordTheme, rules.ComicNarrationInstruction) || !strings.Contains(ordTheme, rules.ComicBubbleInstruction) {
		t.Fatalf("protected ordered siteBody.theme missing comic directives: %s", ordTheme)
	}
	if !strings.Contains(ordTheme, "\n\n主题：") || !strings.Contains(ordTheme, prompt.ComicReadingOrder) {
		t.Fatalf("protected ordered siteBody.theme missing clear 主题： separation or reading order: %s", ordTheme)
	}
	if strings.Index(ordTheme, rules.ComicBubbleInstruction) >= strings.Index(ordTheme, "主题：") {
		t.Fatalf("comic directives must precede 主题： in protected ordered siteBody.theme: %s", ordTheme)
	}
}

func TestPerItemSuppressGraphicTextSuffixDoesNotContaminateBatch_980(t *testing.T) {
	srv, cancel := setupTestServer(t, "http://127.0.0.1:1")
	defer cancel()
	_, _, _ = setupMockOpenAIForBatch(t)
	h := srv.Handler()
	suffix := srv.Rules().GraphicTextSuffix

	// Even if an older caller hoists top-level suppressGraphicTextSuffix=true, an item
	// that explicitly sets suppressGraphicTextSuffix=false must retain GraphicTextSuffix.
	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/generate", map[string]any{
		"mode":                      "series",
		"modelRef":                  "mockxhs:img-1",
		"resolution":                "1k",
		"confirmed":                 true,
		"suppressGraphicTextSuffix": true,
		"items": []map[string]any{
			{
				"style":                     "FA-002",
				"mode":                      "graphic-text",
				"ratio":                     "16:9",
				"theme":                     "角色定妆三视图：陈默",
				"suppressGraphicTextSuffix": true,
			},
			{
				"style":                     "FA-002",
				"mode":                      "graphic-text",
				"ratio":                     "3:4",
				"theme":                     "第一幕：午夜停尸间，陈默接起电话。",
				"comicNarration":            true,
				"comicBubble":               true,
				"suppressGraphicTextSuffix": false,
			},
		},
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("/api/generate batch failed: %d %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		Images []store.Image `json:"images"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil || len(resp.Images) != 2 {
		t.Fatalf("decode /api/generate batch failed: err=%v len=%d body=%s", err, len(resp.Images), rr.Body.String())
	}
	imgs := resp.Images
	if strings.Contains(imgs[0].Prompt, suffix) {
		t.Fatalf("item 0 with suppressGraphicTextSuffix=true must omit GraphicTextSuffix, got: %s", imgs[0].Prompt)
	}
	if !strings.Contains(imgs[1].Prompt, suffix) {
		t.Fatalf("item 1 with suppressGraphicTextSuffix=false must NOT be contaminated by item 0 or top-level flag, got: %s", imgs[1].Prompt)
	}
	if !strings.Contains(imgs[1].Prompt, srv.Rules().ComicBubbleInstruction) {
		t.Fatalf("item 1 with comicBubble=true and layout==\"\" must include ComicBubbleInstruction, got: %s", imgs[1].Prompt)
	}
}
