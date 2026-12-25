package server

import (
	"bytes"
	"context"
	"encoding/json"
	"image/color"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/jobs"
	"github.com/yang0/handraw-client/internal/resources"
	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/viral"
)

func TestStyleSwapAppendsStyleCoverRefAndLegacyExactDegrades_914(t *testing.T) {
	srv, cancel := setupTestServer(t, "http://127.0.0.1:1")
	defer cancel()
	h := srv.Handler()

	// Configure a BYOK image provider that supports reference images.
	fakeImgProv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer fakeImgProv.Close()
	if rr := doReq(t, h, srv.Token, http.MethodPost, "/api/providers", map[string]any{
		"id":      "byok-swap-919",
		"name":    "BYOK Ref",
		"kind":    "openai",
		"baseUrl": fakeImgProv.URL,
		"apiKey":  "sk-swap-919",
		"models":  []map[string]any{{"id": "gpt-image-1", "name": "GPT Image", "type": "image", "canRefImage": true}},
	}); rr.Code != 200 {
		t.Fatalf("save provider failed: %d %s", rr.Code, rr.Body.String())
	}

	tmp := t.TempDir()
	origImg := filepath.Join(tmp, "orig.png")
	styleCover := filepath.Join(tmp, "style_cover.png")
	writeTestPNGFile(t, origImg, 128, 128, color.RGBA{220, 80, 60, 255})
	writeTestPNGFile(t, styleCover, 128, 128, color.RGBA{40, 120, 210, 255})

	// Create a custom style with a distinct cover image.
	rrStyle := doReq(t, h, srv.Token, http.MethodPost, "/api/mine/styles", map[string]any{
		"name":         "测试换画风风格",
		"traits":       "水彩笔触与清晰手绘线条",
		"traitsEn":     "watercolor brushwork with clean hand-drawn lineart",
		"tags":         []string{"水彩", "手绘"},
		"image":        styleCover,
		"requireCover": true,
	})
	if rrStyle.Code != 200 {
		t.Fatalf("create custom style failed: %d %s", rrStyle.Code, rrStyle.Body.String())
	}
	var styleResp struct {
		Style resources.Style `json:"style"`
	}
	_ = json.Unmarshal(rrStyle.Body.Bytes(), &styleResp)

	// 1. style_swap with custom style bound: Ref 1 = source image (换画风原图) AND Ref 2 = target style cover (画风参考).
	rrGen := doReq(t, h, srv.Token, http.MethodPost, "/api/generate", map[string]any{
		"mode":         "single",
		"modelRef":     "byok-swap-919:gpt-image-1",
		"remixRefMode": "style_swap",
		"directPrompt": false,
		"items": []map[string]any{{
			"theme":       "保留原图内容构图与文字，切换至目标画风",
			"style":       styleResp.Style.Number,
			"ratio":       "1:1",
			"refMode":     "style_swap",
			"sourceImage": origImg,
		}},
	})
	if rrGen.Code != 200 {
		t.Fatalf("POST /api/generate style_swap failed: %d %s", rrGen.Code, rrGen.Body.String())
	}
	var genResp struct {
		Images []struct {
			Meta json.RawMessage `json:"meta"`
		} `json:"images"`
	}
	if err := json.Unmarshal(rrGen.Body.Bytes(), &genResp); err != nil || len(genResp.Images) != 1 {
		t.Fatalf("unexpected generate response: %s", rrGen.Body.String())
	}
	var spec jobs.Spec
	if err := json.Unmarshal(genResp.Images[0].Meta, &spec); err != nil {
		t.Fatalf("decode spec failed: %v", err)
	}
	if len(spec.Refs) != 2 || filepath.Clean(spec.Refs[0]) != filepath.Clean(origImg) {
		t.Fatalf("expected style_swap spec.Refs to contain [origImg, styleCover], got %v", spec.Refs)
	}
	for _, want := range []string{"换画风原图（内容与构图锁定基准）", "彻底剥离并丢弃该参考图原本的绘画媒介", "参考图 2（画风参考）"} {
		if !strings.Contains(spec.Prompt, want) {
			t.Fatalf("expected style_swap spec.Prompt to contain %q, got:\n%s", want, spec.Prompt)
		}
	}

	// 2. Legacy pixel_lock / exactRemix gracefully degrades to style_ref (+ preserveLayout) without 400 and never emits removed exact_replica wording.
	rrLegacy := doReq(t, h, srv.Token, http.MethodPost, "/api/generate", map[string]any{
		"mode":         "single",
		"modelRef":     "byok-swap-919:gpt-image-1",
		"remixRefMode": "pixel_lock",
		"exactRemix":   true,
		"directPrompt": false,
		"items": []map[string]any{{
			"theme":       "旧版兼容测试主体",
			"style":       styleResp.Style.Number,
			"ratio":       "1:1",
			"refMode":     "pixel_lock",
			"sourceImage": origImg,
		}},
	})
	if rrLegacy.Code != 200 {
		t.Fatalf("legacy pixel_lock / exactRemix should gracefully degrade with 200, got %d %s", rrLegacy.Code, rrLegacy.Body.String())
	}
	var legacyResp struct {
		Images []struct {
			Meta json.RawMessage `json:"meta"`
		} `json:"images"`
	}
	if err := json.Unmarshal(rrLegacy.Body.Bytes(), &legacyResp); err != nil || len(legacyResp.Images) != 1 {
		t.Fatalf("unexpected legacy generate response: %s", rrLegacy.Body.String())
	}
	var legacySpec jobs.Spec
	if err := json.Unmarshal(legacyResp.Images[0].Meta, &legacySpec); err != nil {
		t.Fatalf("decode legacy spec failed: %v", err)
	}
	if !strings.Contains(legacySpec.Prompt, "借风保构图视觉参考图") || strings.Contains(legacySpec.Prompt, "1:1 像素级精确复刻基准图") {
		t.Fatalf("expected legacy pixel_lock to degrade to style_ref preserve_layout directive, got:\n%s", legacySpec.Prompt)
	}
}

func TestStyleSwapEmptyThemeMirrorsFallbackToProtectedSiteTheme_919(t *testing.T) {
	origToken, origErr := secrets.Get(secrets.SiteToken)
	t.Cleanup(func() {
		if origErr == nil && origToken != "" {
			_ = secrets.Set(secrets.SiteToken, origToken)
		} else {
			_ = secrets.Delete(secrets.SiteToken)
		}
	})

	fakeSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v1/community/resources" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"items": []map[string]any{
					{
						"id":            "FA-001",
						"code":          "FA-001",
						"kind":          "style",
						"sourceType":    "exclusive",
						"group":         "FA 国际社论幽默 / Editorial & Humor Doodle",
						"name":          "松散黑线冷幽默涂鸦",
						"image":         "/uploads/EXCL-FA-001.webp",
						"unlockCost":    2,
						"unlocked":      true,
						"promptHidden":  true,
						"siteModelOnly": true,
					},
				},
			})
		case r.URL.Path == "/api/economy/public-models" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"specifications": []map[string]any{
					{"id": "spec-swap-1", "model": "seedream-4.5", "resolution": "1k", "quality": "standard", "enabled": true, "verified": true},
				},
			})
		case r.URL.Path == "/api/studio/quote" && r.Method == http.MethodPost:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"quoteId": "q_swap_excl", "totalCents": 0, "freeCount": 1, "affordable": true,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer fakeSite.Close()

	srv, cancel := setupTestServer(t, fakeSite.URL)
	defer cancel()
	h := srv.Handler()
	_ = secrets.Set(secrets.SiteToken, "tok_test_swap_excl")

	origImg := filepath.Join(t.TempDir(), "orig.png")
	writeTestPNGFile(t, origImg, 128, 128, color.RGBA{220, 80, 60, 255})

	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/generate", map[string]any{
		"mode":         "single",
		"modelRef":     "site:seedream-4.5",
		"remixRefMode": "style_swap",
		"items": []map[string]any{{
			"theme":       "",
			"style":       "FA-001",
			"ratio":       "1:1",
			"refMode":     "style_swap",
			"sourceImage": origImg,
		}},
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("POST /api/generate protected style_swap failed: %d %s", rr.Code, rr.Body.String())
	}
	var genResp struct {
		Images []struct {
			Meta json.RawMessage `json:"meta"`
		} `json:"images"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &genResp); err != nil || len(genResp.Images) != 1 {
		t.Fatalf("unexpected generate response: %s", rr.Body.String())
	}
	var spec jobs.Spec
	if err := json.Unmarshal(genResp.Images[0].Meta, &spec); err != nil {
		t.Fatalf("decode spec failed: %v", err)
	}
	if v, ok := spec.SiteBody["promptFromSkill"].(bool); ok && v {
		t.Fatalf("expected promptFromSkill omitted for protected exclusive style_swap, got %+v", spec.SiteBody)
	}
	siteTheme, _ := spec.SiteBody["theme"].(string)
	for _, want := range []string{"严格保留所附换画风原图的主体", "换画风原图（内容与构图锁定基准）"} {
		if !strings.Contains(siteTheme, want) {
			t.Fatalf("expected protected style_swap SiteBody.theme to contain %q, got:\n%s", want, siteTheme)
		}
	}
	if spec.SiteBody["style1"] != "FA-001" || len(spec.Refs) != 1 || filepath.Clean(spec.Refs[0]) != filepath.Clean(origImg) {
		t.Fatalf("unexpected protected style_swap SiteBody/Refs: style1=%v refs=%v", spec.SiteBody["style1"], spec.Refs)
	}
}

func TestPutCustomStyleCoverOnlyPreservesMetadata_914(t *testing.T) {
	srv, cancel := setupTestServer(t, "http://127.0.0.1:1")
	defer cancel()
	h := srv.Handler()

	tmp := t.TempDir()
	cover1 := filepath.Join(tmp, "cover1.png")
	cover2 := filepath.Join(tmp, "cover2.png")
	cover3 := filepath.Join(tmp, "cover3.png")
	writeTestPNGFile(t, cover1, 128, 128, color.RGBA{200, 100, 80, 255})
	writeTestPNGFile(t, cover2, 128, 128, color.RGBA{80, 180, 120, 255})
	writeTestPNGFile(t, cover3, 128, 128, color.RGBA{60, 90, 200, 255})

	rrCreate := doReq(t, h, srv.Token, http.MethodPost, "/api/mine/styles", map[string]any{
		"name":         "彩铅绘本画风",
		"traits":       "柔和彩铅肌理与细腻手绘轮廓",
		"traitsEn":     "soft colored pencil texture with delicate hand-drawn outlines",
		"tags":         []string{"彩铅", "绘本", "治愈"},
		"license":      "自定义商用许可",
		"image":        cover1,
		"requireCover": true,
	})
	if rrCreate.Code != 200 {
		t.Fatalf("create style failed: %d %s", rrCreate.Code, rrCreate.Body.String())
	}
	var created struct {
		DocID string          `json:"docId"`
		Style resources.Style `json:"style"`
	}
	_ = json.Unmarshal(rrCreate.Body.Bytes(), &created)

	// 1. Cover-only update by docId (omitting traits, traitsEn, tags, name, license) preserves ALL metadata.
	rrCover := doReq(t, h, srv.Token, http.MethodPost, "/api/mine/styles", map[string]any{
		"docId":     created.DocID,
		"coverOnly": true,
		"image":     cover2,
		"images":    []string{cover2},
	})
	if rrCover.Code != 200 {
		t.Fatalf("coverOnly by docId failed: %d %s", rrCover.Code, rrCover.Body.String())
	}
	var updated struct {
		Style resources.Style `json:"style"`
	}
	_ = json.Unmarshal(rrCover.Body.Bytes(), &updated)
	if updated.Style.Traits != "柔和彩铅肌理与细腻手绘轮廓" ||
		updated.Style.TraitsEn != "soft colored pencil texture with delicate hand-drawn outlines" ||
		len(updated.Style.Tags) != 3 || updated.Style.Tags[0] != "彩铅" ||
		updated.Style.License != "自定义商用许可" ||
		updated.Style.NameZh != "彩铅绘本画风" ||
		updated.Style.RemoteImageURL != "" ||
		updated.Style.Image == created.Style.Image {
		t.Fatalf("coverOnly did not preserve metadata or update cover: %+v", updated.Style)
	}

	// 2. Cover-only update by style number also works.
	rrByNum := doReq(t, h, srv.Token, http.MethodPost, "/api/mine/styles", map[string]any{
		"number":    created.Style.Number,
		"coverOnly": true,
		"image":     cover3,
	})
	if rrByNum.Code != 200 {
		t.Fatalf("coverOnly by number failed: %d %s", rrByNum.Code, rrByNum.Body.String())
	}

	// 3. Missing style -> 404; missing/broken cover -> 400.
	rrNotFound := doReq(t, h, srv.Token, http.MethodPost, "/api/mine/styles", map[string]any{
		"docId":     "mine:does-not-exist",
		"coverOnly": true,
		"image":     cover2,
	})
	if rrNotFound.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown docId, got %d %s", rrNotFound.Code, rrNotFound.Body.String())
	}
	rrBadCover := doReq(t, h, srv.Token, http.MethodPost, "/api/mine/styles", map[string]any{
		"docId":     created.DocID,
		"coverOnly": true,
		"image":     filepath.Join(tmp, "nonexistent.png"),
	})
	if rrBadCover.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing cover file, got %d %s", rrBadCover.Code, rrBadCover.Body.String())
	}
}

func TestRemixPlanSignedOutVisionReturnsLoginRequired_914(t *testing.T) {
	origToken, origErr := secrets.Get(secrets.SiteToken)
	t.Cleanup(func() {
		if origErr == nil && origToken != "" {
			_ = secrets.Set(secrets.SiteToken, origToken)
		} else {
			_ = secrets.Delete(secrets.SiteToken)
		}
	})
	_ = secrets.Delete(secrets.SiteToken)

	srv, cancel := setupTestServer(t, "http://127.0.0.1:1")
	defer cancel()
	h := srv.Handler()

	imgPath := filepath.Join(t.TempDir(), "ref.png")
	writeTestPNGFile(t, imgPath, 128, 128, color.RGBA{180, 120, 90, 255})

	// 1. Signed out + NO provider configured -> 401 login_required
	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/remix/plan", map[string]any{
		"paths":        []string{imgPath},
		"count":        1,
		"fidelityMode": "style_ref",
	})
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when signed out with no provider, got %d %s", rr.Code, rr.Body.String())
	}
	var payload map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &payload)
	if payload["code"] != "login_required" {
		t.Fatalf("expected code=login_required, got %+v", payload)
	}

	// 2. Signed out + text-only BYOK provider configured -> 400 VISION_UNSUPPORTED
	if rrProv := doReq(t, h, srv.Token, http.MethodPost, "/api/providers", map[string]any{
		"id":      "text-only-914",
		"name":    "DeepSeek",
		"kind":    "openai",
		"baseUrl": "http://127.0.0.1:1",
		"apiKey":  "sk-text-only",
		"enabled": true,
		"models":  []map[string]any{{"id": "deepseek-chat", "name": "DeepSeek Chat", "type": "text", "supportsVision": false}},
	}); rrProv.Code != 200 {
		t.Fatalf("save text-only provider failed: %d %s", rrProv.Code, rrProv.Body.String())
	}

	rrNoVis := doReq(t, h, srv.Token, http.MethodPost, "/api/remix/plan", map[string]any{
		"paths":        []string{imgPath},
		"count":        1,
		"fidelityMode": "style_ref",
	})
	if rrNoVis.Code != http.StatusBadRequest || !strings.Contains(rrNoVis.Body.String(), "VISION_UNSUPPORTED") {
		t.Fatalf("expected 400 VISION_UNSUPPORTED with text-only provider, got %d %s", rrNoVis.Code, rrNoVis.Body.String())
	}
}

func TestRemixRefinePageCountModularPropsScenesAndAssetRefImage_914(t *testing.T) {
	var nextReply string
	fakeLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": nextReply}}},
		})
	}))
	defer fakeLLM.Close()

	srv, cancel := setupTestServer(t, "http://127.0.0.1:1")
	defer cancel()
	h := srv.Handler()

	if rr := doReq(t, h, srv.Token, http.MethodPost, "/api/providers", map[string]any{
		"id":      "mock-llm-914",
		"name":    "Mock LLM",
		"kind":    "openai",
		"baseUrl": fakeLLM.URL,
		"apiKey":  "sk-mock-914",
		"enabled": true,
		"models":  []map[string]any{{"id": "gpt-4o", "name": "GPT-4o", "type": "text", "supportsVision": true}},
	}); rr.Code != 200 {
		t.Fatalf("save provider failed: %d %s", rr.Code, rr.Body.String())
	}

	tmp := t.TempDir()
	img1 := filepath.Join(tmp, "p1.png")
	img2 := filepath.Join(tmp, "p2.png")
	writeTestPNGFile(t, img1, 300, 400, color.RGBA{210, 120, 90, 255})
	writeTestPNGFile(t, img2, 400, 300, color.RGBA{90, 140, 210, 255})

	// 1. Refine note plan changing 2 pages -> 1 page preserves sourceImages, refMode, and ratio.
	nextReply = `{"summary":"合并为1页","style":"水彩手绘","characters":[],"pages":[{"title":"合页","subject":"合并后的完整构图","copy":"精华卡片","cast":[]}],"title":"新标题","content":"新正文","tags":["效率"]}`
	rrRefine := doReq(t, h, srv.Token, http.MethodPost, "/api/remix/refine", map[string]any{
		"instruction": "把两页合并成 1 页精华",
		"modelRef":    "mock-llm-914:gpt-4o",
		"plan": map[string]any{
			"intent":       "note",
			"fidelityMode": "style_ref",
			"style":        "水彩手绘",
			"title":        "旧标题",
			"content":      "旧正文",
			"pages": []map[string]any{
				{"title": "P1", "subject": "图1", "sourceImage": img1, "sourceImages": []string{img1}, "refMode": "style_ref", "ratio": "3:4"},
				{"title": "P2", "subject": "图2", "sourceImage": img2, "sourceImages": []string{img2}, "refMode": "style_ref", "ratio": "4:3"},
			},
		},
	})
	if rrRefine.Code != 200 {
		t.Fatalf("refine failed: %d %s", rrRefine.Code, rrRefine.Body.String())
	}
	var refined visualRemixPlan
	_ = json.Unmarshal(rrRefine.Body.Bytes(), &refined)
	if len(refined.Pages) != 1 || len(refined.Pages[0].SourceImages) != 2 || refined.Pages[0].RefMode != "style_ref" || refined.Pages[0].Ratio == "" {
		t.Fatalf("expected refined merged page to preserve both source images + refMode + ratio, got %+v", refined.Pages)
	}

	// 2. Refine modular asset plan with props & scenes (0 characters) preserves per-item SourceImage.
	nextReply = `{"summary":"补充材质细节","extractedAssets":{"characters":[],"props":[{"name":"陶瓷手冲壶","category":"器物","appearance":"哑光白陶手冲壶，带木质手柄"}],"scenes":[{"name":"木质吧台","timeOfDay":"清晨","mood":"安静","appearance":"洒满斜阳的木质手冲咖啡吧台"}]}}`
	rrMod := doReq(t, h, srv.Token, http.MethodPost, "/api/remix/refine", map[string]any{
		"instruction": "把材质写得更细一点",
		"modelRef":    "mock-llm-914:gpt-4o",
		"plan": map[string]any{
			"intent": "asset",
			"extractedAssets": map[string]any{
				"characters": []any{},
				"props":      []map[string]any{{"name": "陶瓷手冲壶", "appearance": "白陶壶", "sourceImage": img1}},
				"scenes":     []map[string]any{{"name": "木质吧台", "appearance": "木吧台", "sourceImage": img2}},
			},
		},
	})
	if rrMod.Code != 200 {
		t.Fatalf("modular refine failed: %d %s", rrMod.Code, rrMod.Body.String())
	}
	var modOut visualRemixPlan
	_ = json.Unmarshal(rrMod.Body.Bytes(), &modOut)
	if modOut.ExtractedAssets == nil || len(modOut.ExtractedAssets.Props) != 1 || modOut.ExtractedAssets.Props[0].SourceImage != img1 ||
		len(modOut.ExtractedAssets.Scenes) != 1 || modOut.ExtractedAssets.Scenes[0].SourceImage != img2 {
		t.Fatalf("expected modular refine to preserve prop/scene SourceImage, got %+v", modOut.ExtractedAssets)
	}

	// 3. POST /api/asset-kits/architect preserves RefImage on character, prop, and scene when LLM omits it.
	nextReply = `{"status":"ready","reply":"已按建议微调发色与道具细节","quickOptions":["继续微调"],"draft":{"mode":"new_kit","kitName":"咖啡日常","characters":[{"tempId":"rm_ch_1","name":"小满","roleTag":"主角","appearance":"栗色波波头女生穿米白围裙","portraitView":"three_view","scope":"core"}],"props":[{"tempId":"rm_pr_1","name":"手冲壶","description":"哑光白陶手冲壶","ratio":"1:1"}],"scenes":[{"tempId":"rm_sc_1","name":"街角咖啡馆","description":"木质窗边与清晨阳光","ratio":"16:9"}]}}`
	rrArch := doReq(t, h, srv.Token, http.MethodPost, "/api/asset-kits/architect", map[string]any{
		"modelRef": "mock-llm-914:gpt-4o",
		"messages": []map[string]any{{"role": "user", "content": "把小满头发改成栗色波波头"}},
		"currentDraft": map[string]any{
			"mode":    "new_kit",
			"kitName": "咖啡日常",
			"characters": []map[string]any{{
				"tempId": "rm_ch_1", "name": "小满", "appearance": "黑长发女生", "refImage": img1,
			}},
			"props": []map[string]any{{
				"tempId": "rm_pr_1", "name": "手冲壶", "description": "白陶壶", "refImage": img2,
			}},
			"scenes": []map[string]any{{
				"tempId": "rm_sc_1", "name": "街角咖啡馆", "description": "窗边阳光", "refImage": img2,
			}},
		},
	})
	if rrArch.Code != 200 {
		t.Fatalf("asset architect failed: %d %s", rrArch.Code, rrArch.Body.String())
	}
	var archResp struct {
		Draft *assetArchitectDraft `json:"draft"`
	}
	_ = json.Unmarshal(rrArch.Body.Bytes(), &archResp)
	if archResp.Draft == nil ||
		len(archResp.Draft.Characters) != 1 || archResp.Draft.Characters[0].RefImage != img1 ||
		len(archResp.Draft.Props) != 1 || archResp.Draft.Props[0].RefImage != img2 ||
		len(archResp.Draft.Scenes) != 1 || archResp.Draft.Scenes[0].RefImage != img2 {
		t.Fatalf("expected asset architect to preserve refImage across refinement, got %+v", archResp.Draft)
	}
}

func TestViralOpenRemixIncludesTranscriptTagsAndRemoteCover_914(t *testing.T) {
	srv, cancel := setupTestServer(t, "http://127.0.0.1:1")
	defer cancel()
	h := srv.Handler()

	// Serve a real PNG over local httptest and allow it through viralCoverURLGuard for this test.
	tmp := t.TempDir()
	pngFile := filepath.Join(tmp, "remote_cover.png")
	writeTestPNGFile(t, pngFile, 128, 128, color.RGBA{120, 180, 140, 255})
	pngBytes, _ := os.ReadFile(pngFile)

	remoteCDN := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}))
	defer remoteCDN.Close()

	origGuard := viralCoverURLGuard
	viralCoverURLGuard = func(raw string) (*url.URL, bool) {
		u, err := url.Parse(raw)
		return u, err == nil
	}
	t.Cleanup(func() { viralCoverURLGuard = origGuard })

	it, err := srv.saveViralItem(viral.Item{
		Platform:    viral.PlatformDouyin,
		ContentType: viral.ContentVideo,
		Title:       "3步做好爆款口播",
		RawText:     "视频简介内容",
		CoverURL:    remoteCDN.URL + "/cover.png",
		Tags:        []string{"口播", "效率"},
		Transcript: &viral.Transcript{
			Source:      "cloud_asr",
			Hook:        "前3秒决定80%完播率",
			CleanScript: "大家好，今天拆解三个高完播口播结构。",
			KeyPoints:   []string{"黄金3秒钩子", "案例对比"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/viral/"+it.ID+"/open-remix", map[string]any{})
	if rr.Code != 200 {
		t.Fatalf("open-remix failed: %d %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		OK    bool           `json:"ok"`
		Count int            `json:"count"`
		Note  map[string]any `json:"note"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &resp)
	if !resp.OK || resp.Count != 1 {
		t.Fatalf("expected remote cover to materialize into refs (count=1), got %+v", resp)
	}
	if resp.Note["hasTranscript"] != true {
		t.Fatalf("expected hasTranscript=true, got %+v", resp.Note)
	}
	noteText := asString(resp.Note["text"])
	for _, want := range []string{"【视频口播稿】", "前3秒决定80%完播率", "三个高完播口播结构", "黄金3秒钩子"} {
		if !strings.Contains(noteText, want) {
			t.Fatalf("expected open-remix note.text to contain %q, got %q", want, noteText)
		}
	}
	tagsRaw, _ := resp.Note["tags"].([]any)
	if len(tagsRaw) != 2 {
		t.Fatalf("expected 2 tags passed into remix note, got %+v", resp.Note["tags"])
	}
}

func TestEncodeRefThumbnailsDedupeAndErrors_914(t *testing.T) {
	tmp := t.TempDir()
	good := filepath.Join(tmp, "ok.png")
	writeTestPNGFile(t, good, 128, 128, color.RGBA{100, 150, 200, 255})
	badExt := filepath.Join(tmp, "photo.heic")
	_ = os.WriteFile(badExt, []byte("not-a-valid-image"), 0o644)

	// Duplicate paths deduplicate cleanly with 0 errors.
	urls, paths, errs := encodeRefThumbnailsDetailed([]string{good, good}, 20, 960, 82)
	if len(urls) != 1 || len(paths) != 1 || len(errs) != 0 {
		t.Fatalf("expected deduped 1 image with 0 errs, got urls=%d paths=%d errs=%v", len(urls), len(paths), errs)
	}

	// Missing & unsupported format produce clear actionable reasons.
	_, _, errs2 := encodeRefThumbnailsDetailed([]string{filepath.Join(tmp, "missing.png"), badExt}, 20, 960, 82)
	if len(errs2) != 2 || !strings.Contains(errs2[0], "不存在") || !strings.Contains(errs2[1], "格式暂不支持") {
		t.Fatalf("expected actionable encode errors, got %v", errs2)
	}
}

func TestInspirationsMaterializeRefsSSRFAndImageValidation_914(t *testing.T) {
	srv, cancel := setupTestServer(t, "http://127.0.0.1:1")
	defer cancel()
	h := srv.Handler()

	// 1. SSRF guard blocks loopback IP by default (allowPrivateURLFetchForTest == false).
	prevAllow := allowPrivateURLFetchForTest
	allowPrivateURLFetchForTest = false
	t.Cleanup(func() { allowPrivateURLFetchForTest = prevAllow })

	rrSSRF := doReq(t, h, srv.Token, http.MethodPost, "/api/inspirations/materialize-refs", map[string]any{
		"refSpecs": []map[string]any{
			{"index": 1, "source": "media_ref", "url": "http://127.0.0.1:65432/secret.png"},
		},
	})
	if rrSSRF.Code != 200 {
		t.Fatalf("materialize-refs returned HTTP %d: %s", rrSSRF.Code, rrSSRF.Body.String())
	}
	var ssrfResp struct {
		Paths    []string `json:"paths"`
		Warnings []string `json:"warnings"`
	}
	_ = json.Unmarshal(rrSSRF.Body.Bytes(), &ssrfResp)
	if len(ssrfResp.Paths) != 0 || len(ssrfResp.Warnings) == 0 || !strings.Contains(ssrfResp.Warnings[0], "安全策略拦截") {
		t.Fatalf("expected SSRF block warning and 0 paths, got %+v", ssrfResp)
	}

	// 2. Non-image HTML 200 response rejected by image.DecodeConfig; genuine PNG succeeds.
	tmp := t.TempDir()
	pngFile := filepath.Join(tmp, "valid.png")
	writeTestPNGFile(t, pngFile, 64, 64, color.RGBA{200, 150, 90, 255})
	pngBytes, _ := os.ReadFile(pngFile)

	var sawUA string
	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawUA = r.Header.Get("User-Agent")
		if strings.HasSuffix(r.URL.Path, "captcha.webp") {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<html><body>Please verify captcha</body></html>"))
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}))
	defer imgSrv.Close()

	allowPrivateURLFetchForTest = true
	rrMixed := doReq(t, h, srv.Token, http.MethodPost, "/api/inspirations/materialize-refs", map[string]any{
		"refSpecs": []map[string]any{
			{"index": 1, "source": "media_ref", "url": imgSrv.URL + "/captcha.webp"},
			{"index": 2, "source": "media_ref", "url": imgSrv.URL + "/ok.png"},
		},
	})
	if rrMixed.Code != 200 {
		t.Fatalf("materialize-refs mixed failed: %d %s", rrMixed.Code, rrMixed.Body.String())
	}
	var mixedResp struct {
		Paths    []string `json:"paths"`
		Warnings []string `json:"warnings"`
	}
	_ = json.Unmarshal(rrMixed.Body.Bytes(), &mixedResp)
	if len(mixedResp.Paths) != 1 || len(mixedResp.Warnings) != 1 || !strings.Contains(mixedResp.Warnings[0], "不是有效图片") {
		t.Fatalf("expected 1 valid cached PNG and 1 non-image rejection warning, got %+v", mixedResp)
	}
	if !strings.Contains(sawUA, "Mozilla/5.0") {
		t.Fatalf("expected realistic browser User-Agent header, got %q", sawUA)
	}
	// Verify cached file is actually PNG bytes.
	cachedBytes, err := os.ReadFile(mixedResp.Paths[0])
	if err != nil || !bytes.Equal(cachedBytes, pngBytes) {
		t.Fatalf("cached file mismatch: err=%v len=%d", err, len(cachedBytes))
	}
}

func TestHelpKBAndUIGuideRemix_914(t *testing.T) {
	srv, cancel := setupTestServer(t, "http://127.0.0.1:1")
	defer cancel()

	if !validUIGuideViews["remix"] {
		t.Fatal("expected validUIGuideViews to include remix")
	}
	prof := srv.resolveAgentProfile("app_help", "help")
	_, reg, _ := srv.buildAgentRuntimeTools(context.Background(), prof, &AgentRunRequest{}, "read-only")

	for _, tid := range []string{"create.remix", "remix.intents", "remix.extract_asset"} {
		res := reg["highlight_ui_guide"].Handler(context.Background(), map[string]any{
			"steps": []any{map[string]any{"targetId": tid, "title": "测试步骤", "text": "验证灵感复刻指引定位。"}},
		}, &AgentRunRequest{}, nil)
		if !res.OK || len(res.Artifacts) != 1 {
			t.Fatalf("expected highlight_ui_guide(%s) OK, got %+v", tid, res)
		}
	}

	resSearch := reg["search_app_help_docs"].Handler(context.Background(), map[string]any{"query": "灵感复刻仅换画风和提取角色"}, &AgentRunRequest{}, nil)
	for _, want := range []string{"灵感复刻", "仅换画风", "纯词复刻", "借风重做", "自由发挥", "AI 资产架构师"} {
		if !resSearch.OK || !strings.Contains(resSearch.Output, want) {
			t.Fatalf("expected remix help doc to contain %q, got %+v", want, resSearch.Output)
		}
	}
	for _, removed := range []string{"原样精仿", "1:1 原图直参"} {
		if strings.Contains(resSearch.Output, removed) {
			t.Fatalf("expected remix help doc NOT to contain removed phrase %q, got %+v", removed, resSearch.Output)
		}
	}
}
