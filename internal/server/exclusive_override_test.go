package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/jobs"
	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/store"
)

func TestExclusiveStyleOverridesStaticPackCodes(t *testing.T) {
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
						"description":   "官网限定原创画风《松散黑线冷幽默涂鸦》，2 积分解锁。",
						"image":         "/uploads/EXCL-FA-001-ec800c3e.webp",
						"author":        "",
						"authorName":    "手绘风官方",
						"unlockCost":    2,
						"unlocked":      false,
						"isMine":        false,
						"promptHidden":  true,
						"siteModelOnly": true,
					},
				},
			})
		case r.URL.Path == "/api/economy/public-models" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"specifications": []map[string]any{
					{"id": "spec-1", "model": "seedream-4.5", "resolution": "1k", "quality": "standard", "enabled": true, "verified": true},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer fakeSite.Close()

	srv, cancel := setupTestServer(t, fakeSite.URL)
	defer cancel()
	h := srv.Handler()
	_ = secrets.Set(secrets.SiteToken, "tok_test_exclusive")
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })

	// 1. Summary deduplicates overridden FA-001 and exposes EXCLUSIVE group without double-counting.
	rrSum := doReq(t, h, srv.Token, http.MethodGet, "/api/resources/summary", nil)
	if rrSum.Code != http.StatusOK {
		t.Fatalf("GET /api/resources/summary failed: %d %s", rrSum.Code, rrSum.Body.String())
	}
	var sumResp struct {
		Counts map[string]int `json:"counts"`
		Groups []struct {
			Code  string `json:"code"`
			Zh    string `json:"zh"`
			Count int    `json:"count"`
		} `json:"groups"`
	}
	if err := json.Unmarshal(rrSum.Body.Bytes(), &sumResp); err != nil {
		t.Fatalf("decode summary: %v", err)
	}
	if sumResp.Counts["styles"] != 2 {
		t.Fatalf("expected deduplicated style count 2 (FA-001 override + FA-002), got %d", sumResp.Counts["styles"])
	}
	foundExclGroup := false
	for _, g := range sumResp.Groups {
		if g.Code == "EXCLUSIVE" {
			foundExclGroup = true
			if g.Count != 1 {
				t.Fatalf("expected EXCLUSIVE group count 1, got %d", g.Count)
			}
		}
		if g.Code == "FA" && g.Count != 2 {
			t.Fatalf("expected FA group count 2 (no double count), got %d", g.Count)
		}
	}
	if !foundExclGroup {
		t.Fatalf("expected EXCLUSIVE group in summary, got %+v", sumResp.Groups)
	}

	// 2. Styles list (unfiltered, exact search q=FA-001, group=FA, group=EXCLUSIVE) never leaks old static FA-001.
	for _, tc := range []struct {
		url       string
		wantCount int
	}{
		{"/api/resources/styles", 2},
		{"/api/resources/styles?q=FA-001", 1},
		{"/api/resources/styles?group=FA", 2},
		{"/api/resources/styles?group=EXCLUSIVE", 1},
	} {
		rr := doReq(t, h, srv.Token, http.MethodGet, tc.url, nil)
		if rr.Code != http.StatusOK {
			t.Fatalf("GET %s failed: %d %s", tc.url, rr.Code, rr.Body.String())
		}
		if strings.Contains(rr.Body.String(), "Gemma Correll") {
			t.Fatalf("GET %s leaked old static artist name: %s", tc.url, rr.Body.String())
		}
		var listResp struct {
			Items []struct {
				Number        string `json:"number"`
				NameZh        string `json:"nameZh"`
				Source        string `json:"source"`
				GroupCode     string `json:"groupCode"`
				Traits        string `json:"traits"`
				UnlockCost    int    `json:"unlockCost"`
				PromptHidden  bool   `json:"promptHidden"`
				SiteModelOnly bool   `json:"siteModelOnly"`
			} `json:"items"`
		}
		if err := json.Unmarshal(rr.Body.Bytes(), &listResp); err != nil {
			t.Fatalf("decode %s: %v", tc.url, err)
		}
		if len(listResp.Items) != tc.wantCount {
			t.Fatalf("GET %s: want %d items, got %d: %+v", tc.url, tc.wantCount, len(listResp.Items), listResp.Items)
		}
		fa001Count := 0
		for _, it := range listResp.Items {
			if it.Number == "FA-001" {
				fa001Count++
				if it.Source != "exclusive" || it.UnlockCost != 2 || !it.PromptHidden || !it.SiteModelOnly || it.Traits != "" || it.NameZh != "松散黑线冷幽默涂鸦" || it.GroupCode != "FA" {
					t.Fatalf("GET %s returned malformed FA-001 override: %+v", tc.url, it)
				}
			}
		}
		if fa001Count != 1 {
			t.Fatalf("GET %s: want exactly 1 FA-001, got %d", tc.url, fa001Count)
		}
	}

	// 3. Style detail endpoint returns the online exclusive override, NOT the old bundled static style.
	rrDetail := doReq(t, h, srv.Token, http.MethodGet, "/api/resources/styles/FA-001", nil)
	if rrDetail.Code != http.StatusOK {
		t.Fatalf("GET /api/resources/styles/FA-001 failed: %d %s", rrDetail.Code, rrDetail.Body.String())
	}
	if strings.Contains(rrDetail.Body.String(), "Gemma Correll") {
		t.Fatalf("style detail leaked old static artist name: %s", rrDetail.Body.String())
	}
	var detailResp struct {
		Style struct {
			Number        string `json:"number"`
			NameZh        string `json:"nameZh"`
			Source        string `json:"source"`
			Traits        string `json:"traits"`
			UnlockCost    int    `json:"unlockCost"`
			PromptHidden  bool   `json:"promptHidden"`
			SiteModelOnly bool   `json:"siteModelOnly"`
		} `json:"style"`
		Decision map[string]any `json:"decision"`
	}
	if err := json.Unmarshal(rrDetail.Body.Bytes(), &detailResp); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if detailResp.Style.Source != "exclusive" || detailResp.Style.NameZh != "松散黑线冷幽默涂鸦" || detailResp.Style.Traits != "" || detailResp.Style.UnlockCost != 2 || !detailResp.Style.PromptHidden {
		t.Fatalf("unexpected exclusive detail payload: %+v", detailResp)
	}

	// 4. Inspiration sampling skips paid exclusive FA-001 and returns free FA-002.
	for i := 0; i < 6; i++ {
		rrRand := doReq(t, h, srv.Token, http.MethodGet, "/api/resources/random", nil)
		if rrRand.Code != http.StatusOK {
			t.Fatalf("GET /api/resources/random failed: %d %s", rrRand.Code, rrRand.Body.String())
		}
		var randResp struct {
			Style struct {
				Number string `json:"number"`
			} `json:"style"`
		}
		_ = json.Unmarshal(rrRand.Body.Bytes(), &randResp)
		if randResp.Style.Number != "FA-002" {
			t.Fatalf("expected inspiration sampling to pick free FA-002 instead of exclusive FA-001, got %q", randResp.Style.Number)
		}
	}

	// 5. Chat plan defaults to free FA-002 when unlocked, and resolves new exclusive name when user explicitly selects FA-001.
	rrPlanDefault := doReq(t, h, srv.Token, http.MethodPost, "/api/studio/chat-plan", map[string]any{
		"message": "一只小猫在窗边晒太阳",
	})
	if rrPlanDefault.Code != http.StatusOK {
		t.Fatalf("POST /api/studio/chat-plan default failed: %d %s", rrPlanDefault.Code, rrPlanDefault.Body.String())
	}
	var planDefault struct {
		Common struct {
			Style1     string `json:"style1"`
			Style1Name string `json:"style1Name"`
		} `json:"common"`
	}
	_ = json.Unmarshal(rrPlanDefault.Body.Bytes(), &planDefault)
	if planDefault.Common.Style1 != "FA-002" {
		t.Fatalf("expected default chat-plan style1=FA-002, got %+v", planDefault.Common)
	}

	rrPlanLocked := doReq(t, h, srv.Token, http.MethodPost, "/api/studio/chat-plan", map[string]any{
		"message":  "一只小猫在窗边晒太阳",
		"selected": map[string]any{"style1": "FA-001"},
	})
	if rrPlanLocked.Code != http.StatusOK {
		t.Fatalf("POST /api/studio/chat-plan selected FA-001 failed: %d %s", rrPlanLocked.Code, rrPlanLocked.Body.String())
	}
	var planLocked struct {
		Common struct {
			Style1     string `json:"style1"`
			Style1Name string `json:"style1Name"`
		} `json:"common"`
	}
	_ = json.Unmarshal(rrPlanLocked.Body.Bytes(), &planLocked)
	if planLocked.Common.Style1 != "FA-001" || planLocked.Common.Style1Name != "松散黑线冷幽默涂鸦" {
		t.Fatalf("expected exclusive style1Name '松散黑线冷幽默涂鸦', got %+v", planLocked.Common)
	}

	// 6. Generation gate rejects BYOK with site_model_required and locked website model with asset_locked using exclusive wording.
	_, _ = settings.Update(func(st *settings.Settings) error {
		st.Providers = []settings.Provider{{
			ID: "byok", Name: "BYOK", Enabled: true, Purpose: "image", BaseURL: fakeSite.URL,
			Models: []settings.Model{{ID: "custom-img", Label: "Custom Img"}},
		}}
		return nil
	})
	rrByok := doReq(t, h, srv.Token, http.MethodPost, "/api/generate", map[string]any{
		"mode":     "single",
		"modelRef": "byok:custom-img",
		"input":    map[string]any{"style": "FA-001", "theme": "窗台小猫"},
	})
	if rrByok.Code != http.StatusForbidden || !strings.Contains(rrByok.Body.String(), "site_model_required") || !strings.Contains(rrByok.Body.String(), "官网独占") {
		t.Fatalf("expected 403 site_model_required with 官网独占 wording for BYOK, got %d %s", rrByok.Code, rrByok.Body.String())
	}

	rrLocked := doReq(t, h, srv.Token, http.MethodPost, "/api/generate", map[string]any{
		"mode":     "single",
		"modelRef": "site:seedream-4.5",
		"input":    map[string]any{"style": "FA-001", "theme": "窗台小猫"},
	})
	if rrLocked.Code != http.StatusForbidden || !strings.Contains(rrLocked.Body.String(), "asset_locked") || !strings.Contains(rrLocked.Body.String(), "官网独占") {
		t.Fatalf("expected 403 asset_locked with 官网独占 wording for locked site model, got %d %s", rrLocked.Code, rrLocked.Body.String())
	}

	// 7. Similar styles, buildPrompt notice, chat catalog, chat-plan prompt, and recipe resolution all respect exclusive override (#212).
	rrPrompt := doReq(t, h, srv.Token, http.MethodPost, "/api/prompt", map[string]any{
		"style": "FA-001",
		"theme": "窗台小猫",
	})
	if rrPrompt.Code != http.StatusOK || !strings.Contains(rrPrompt.Body.String(), "官网独占") {
		t.Fatalf("expected /api/prompt to report 官网独占 notice, got %d %s", rrPrompt.Code, rrPrompt.Body.String())
	}

	rrSim := doReq(t, h, srv.Token, http.MethodGet, "/api/resources/styles/FA-002/similar?n=5", nil)
	if rrSim.Code != http.StatusOK {
		t.Fatalf("GET /api/resources/styles/FA-002/similar failed: %d %s", rrSim.Code, rrSim.Body.String())
	}
	if strings.Contains(rrSim.Body.String(), "Gemma Correll") || !strings.Contains(rrSim.Body.String(), "松散黑线冷幽默涂鸦") {
		t.Fatalf("similar styles leaked static name or missed exclusive override: %s", rrSim.Body.String())
	}

	p := srv.Pack()
	snap := srv.communityCatalog(context.Background(), false)
	compact := buildCompactCatalogBlock(p, snap)
	if strings.Contains(compact, "Gemma Correll") || !strings.Contains(compact, "FA-001:松散黑线冷幽默涂鸦(需解锁)") {
		t.Fatalf("buildCompactCatalogBlock leaked static name or missed override: %s", compact)
	}
	planMsgsDefault := buildChatPlanMessages(p, snap, chatPlanRequest{Message: "画一只猫"})
	if strings.Contains(planMsgsDefault[0].Content.(string), "Gemma Correll") || strings.Contains(planMsgsDefault[0].Content.(string), "FA-001(") {
		t.Fatalf("buildChatPlanMessages should omit locked overridden FA-001 when unselected: %s", planMsgsDefault[0].Content)
	}
	planMsgsSelected := buildChatPlanMessages(p, snap, chatPlanRequest{
		Message:  "画一只猫",
		Selected: chatPlanSelected{Style1: "FA-001"},
	})
	if !strings.Contains(planMsgsSelected[0].Content.(string), "FA-001(松散黑线冷幽默涂鸦)") {
		t.Fatalf("buildChatPlanMessages should include selected exclusive name: %s", planMsgsSelected[0].Content)
	}
	resolvedRec := srv.resolveRunRecipe(store.Run{Recipe: json.RawMessage(`{"styleIds":["FA-001"]}`)}, nil)
	if stylesSlice, ok := resolvedRec["styles"].([]map[string]string); !ok || len(stylesSlice) != 1 || stylesSlice[0]["name"] != "松散黑线冷幽默涂鸦" {
		t.Fatalf("resolveRunRecipe missed exclusive override: %+v", resolvedRec["styles"])
	}

	// 8. SQLite KV persistence retains exclusive overrides after memory cache clear & site outage (#212).
	fakeSite.Close()
	srv.invalidateCommunityCache()
	rrOffline := doReq(t, h, srv.Token, http.MethodGet, "/api/resources/styles/FA-001", nil)
	if rrOffline.Code != http.StatusOK {
		t.Fatalf("offline GET /api/resources/styles/FA-001 failed: %d %s", rrOffline.Code, rrOffline.Body.String())
	}
	if strings.Contains(rrOffline.Body.String(), "Gemma Correll") || !strings.Contains(rrOffline.Body.String(), "松散黑线冷幽默涂鸦") {
		t.Fatalf("offline detail did not fall back to SQLite-persisted exclusive catalog: %s", rrOffline.Body.String())
	}
}

func TestExclusiveStyleWithLayoutOmitsPromptFromSkill(t *testing.T) {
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
					{"id": "spec-1", "model": "seedream-4.5", "resolution": "1k", "quality": "standard", "enabled": true, "verified": true},
				},
			})
		case r.URL.Path == "/api/studio/quote" && r.Method == http.MethodPost:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"quoteId": "q_excl_1", "totalCents": 0, "freeCount": 1, "affordable": true,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer fakeSite.Close()

	srv, cancel := setupTestServer(t, fakeSite.URL)
	defer cancel()
	h := srv.Handler()
	_ = secrets.Set(secrets.SiteToken, "tok_test_excl_unlocked")
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })

	// Select unlocked exclusive FA-001 + bundled layout SC-001 + color C-01.
	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/generate", map[string]any{
		"mode":     "single",
		"modelRef": "site:seedream-4.5",
		"input": map[string]any{
			"style":  "FA-001",
			"layout": "SC-001",
			"color":  "C-01",
			"theme":  "窗台小猫喝咖啡",
		},
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("POST /api/generate failed: %d %s", rr.Code, rr.Body.String())
	}
	var genResp struct {
		Images []store.Image `json:"images"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &genResp); err != nil || len(genResp.Images) != 1 {
		t.Fatalf("decode generate response: err=%v len=%d body=%s", err, len(genResp.Images), rr.Body.String())
	}
	var spec jobs.Spec
	if err := json.Unmarshal(genResp.Images[0].Meta, &spec); err != nil {
		t.Fatalf("unmarshal spec meta: %v", err)
	}
	if v, ok := spec.SiteBody["promptFromSkill"].(bool); ok && v {
		t.Fatalf("expected promptFromSkill to be omitted/false when exclusive style is paired with layout/color, got SiteBody=%+v", spec.SiteBody)
	}
	if spec.SiteBody["style1"] != "FA-001" || spec.SiteBody["layout"] != "SC-001" || spec.SiteBody["theme"] != "窗台小猫喝咖啡" {
		t.Fatalf("unexpected SiteBody fields for server-side composition: %+v", spec.SiteBody)
	}

	// A per-slide edit replaces only the visible text for protected styles.
	const revised = "雨后窗台，小猫抬爪拍打玻璃上的雨滴。"
	doc := XHSBatchDoc{WorkflowKind: WorkflowKindNovelPromo}
	it := BatchTopicItem{ResolvedStyle: "FA-001", SourceExcerpt: "[旁白] 旧配字", PlanSlides: []BatchSlidePlan{
		{Theme: "旧画面", PromptOverride: revised, Layout: "SC-001"},
	}}
	res, err := srv.executeGenerate(context.Background(), generateRequest{
		Mode: "canvas", ModelRef: "site:seedream-4.5", Items: []generateItem{buildSlideGenerateItem(&doc, it, 0, "")},
	})
	if err != nil {
		t.Fatal(err)
	}
	var edited jobs.Spec
	if err := json.Unmarshal(res["images"].([]store.Image)[0].Meta, &edited); err != nil {
		t.Fatal(err)
	}
	if edited.SiteBody["promptFromSkill"] == true || edited.SiteBody["style1"] != "FA-001" || edited.SiteBody["theme"] != revised {
		t.Fatal("manual prompt bypassed protected style composition or retained old copy")
	}
}
