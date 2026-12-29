package server

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/viral"
)

func writeSolidPNG(t *testing.T, dir, name string, w, h int) string {
	t.Helper()
	p := filepath.Join(dir, name)
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatalf("encode %s: %v", name, err)
	}
	if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	return p
}

func TestRemixExtremeAspectRatioWarnings_977(t *testing.T) {
	dir := t.TempDir()
	ultraWide := writeSolidPNG(t, dir, "wide_1536x464.png", 1536, 464)
	ultraTall := writeSolidPNG(t, dir, "tall_300x1200.png", 300, 1200)
	normalSq := writeSolidPNG(t, dir, "sq_1024x1024.png", 1024, 1024)

	// 1. Ultra-wide 1536x464 (3.31:1 > 2.6) -> snaps to 2.35:1 with single deduplicated warning.
	widePlan := &visualRemixPlan{
		Pages: []remixPage{
			{Title: "横幅页1", Subject: "测试横幅内容"},
			{Title: "横幅页2", Subject: "测试横幅内容二"},
		},
	}
	attachRemixSourcePages(widePlan, []string{ultraWide}, "style_ref", "shared_ref")
	attachRemixSourcePages(widePlan, []string{ultraWide}, "style_ref", "shared_ref")
	if widePlan.Pages[0].Ratio != "2.35:1" {
		t.Fatalf("expected ultra-wide ratio 2.35:1, got %q", widePlan.Pages[0].Ratio)
	}
	if len(widePlan.Warnings) != 1 {
		t.Fatalf("expected 1 deduplicated warning for ultra-wide image, got %d: %v", len(widePlan.Warnings), widePlan.Warnings)
	}
	for _, want := range []string{"1536×464", "3.31:1", "2.35:1", "超宽"} {
		if !strings.Contains(widePlan.Warnings[0], want) {
			t.Fatalf("ultra-wide warning missing %q: %q", want, widePlan.Warnings[0])
		}
	}

	// 2. Ultra-tall 300x1200 (0.25:1 < 0.38) -> snaps to 9:16 with friendly warning.
	tallPlan := &visualRemixPlan{
		Pages: []remixPage{{Title: "长图页", Subject: "测试竖长图"}},
	}
	attachRemixSourcePages(tallPlan, []string{ultraTall}, "style_ref", "shared_ref")
	if tallPlan.Pages[0].Ratio != "9:16" {
		t.Fatalf("expected ultra-tall ratio 9:16, got %q", tallPlan.Pages[0].Ratio)
	}
	if len(tallPlan.Warnings) != 1 {
		t.Fatalf("expected 1 warning for ultra-tall image, got %d: %v", len(tallPlan.Warnings), tallPlan.Warnings)
	}
	for _, want := range []string{"300×1200", "0.25:1", "9:16", "超长"} {
		if !strings.Contains(tallPlan.Warnings[0], want) {
			t.Fatalf("ultra-tall warning missing %q: %q", want, tallPlan.Warnings[0])
		}
	}

	// 3. Normal 1024x1024 (1.0:1) -> no warning.
	normalPlan := &visualRemixPlan{
		Pages: []remixPage{{Title: "方图页", Subject: "测试正常比例"}},
	}
	attachRemixSourcePages(normalPlan, []string{normalSq}, "style_ref", "shared_ref")
	if normalPlan.Pages[0].Ratio != "1:1" {
		t.Fatalf("expected normal ratio 1:1, got %q", normalPlan.Pages[0].Ratio)
	}
	if len(normalPlan.Warnings) != 0 {
		t.Fatalf("expected no warnings for 1024x1024 image, got %v", normalPlan.Warnings)
	}

	// 4. End-to-end POST /api/remix/plan returns HTTP 200 (non-blocking) with warnings for 1536x464.
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := `{"observations":[{"index":1,"mainSubject":"电商横幅展示"}],"summary":"横幅复刻","styleName":"简约商拍风","style":"明亮棚拍质感","characters":[],"pages":[{"title":"横幅","subject":"简约商拍产品横幅","copy":"","cast":[]}],"title":"横幅测试","content":"内容","tags":["电商"]}`
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": resp}}},
		})
	}))
	defer mock.Close()
	if rrProv := doReq(t, h, srv.Token, "POST", "/api/providers", map[string]any{
		"id": "uw-vision", "name": "vision", "kind": "openai", "purpose": "text",
		"baseUrl": mock.URL + "/v1", "apiKey": "mock", "enabled": true,
		"models": []any{map[string]any{"id": "gpt-4o", "kind": "text", "canVision": true}},
	}); rrProv.Code != 200 {
		t.Fatal(rrProv.Body.String())
	}
	rr := doReq(t, h, srv.Token, "POST", "/api/remix/plan", map[string]any{
		"paths": []string{ultraWide}, "count": 1, "fidelityMode": "style_ref", "modelRef": "uw-vision:gpt-4o",
	})
	if rr.Code != 200 {
		t.Fatalf("expected non-blocking 200 for ultra-wide image, got %d: %s", rr.Code, rr.Body.String())
	}
	var got visualRemixPlan
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode plan: %v", err)
	}
	if len(got.Pages) != 1 || got.Pages[0].Ratio != "2.35:1" {
		t.Fatalf("expected page ratio 2.35:1, got %+v", got.Pages)
	}
	if len(got.Warnings) != 1 || !strings.Contains(got.Warnings[0], "1536×464") || !strings.Contains(got.Warnings[0], "2.35:1") {
		t.Fatalf("expected ultra-wide warning in response warnings, got %v", got.Warnings)
	}
}

func TestBuildEcommerceRemixPromptBlockIncludesSkuCount_977(t *testing.T) {
	block := buildEcommerceRemixPromptBlock(&viral.ProductMeta{
		Platform:    "amazon",
		Title:       "Insulated Mug",
		MainCount:   6,
		SkuCount:    4,
		DetailCount: 5,
	})
	want := "采集图片：主图 6 张 · SKU 4 张 · 详情/A+ 5 张"
	if !strings.Contains(block, want) {
		t.Fatalf("expected %q in prompt block, got:\n%s", want, block)
	}

	skuOnly := buildEcommerceRemixPromptBlock(&viral.ProductMeta{
		Platform: "taobao",
		Title:    "陶瓷杯",
		SkuImages: []string{
			"https://img.alicdn.com/a.jpg",
			"https://img.alicdn.com/b.jpg",
			"https://img.alicdn.com/c.jpg",
		},
	})
	wantSkuOnly := "采集图片：主图 0 张 · SKU 3 张 · 详情/A+ 0 张"
	if !strings.Contains(skuOnly, wantSkuOnly) {
		t.Fatalf("expected %q in sku-only prompt block, got:\n%s", wantSkuOnly, skuOnly)
	}
}
