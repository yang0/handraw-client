package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/settings"
)

func setupMockAssetArchitectServer(t *testing.T, replyFn func(call int32, body string) string) (*Server, func()) {
	t.Helper()
	var calls int32
	mockAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		var raw json.RawMessage
		_ = json.NewDecoder(r.Body).Decode(&raw)
		content := replyFn(n, string(raw))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": content}}},
		})
	}))
	t.Cleanup(mockAPI.Close)

	srv, cancel := setupTestServer(t, "")
	_, err := settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{
			ID:      "mockarch",
			Name:    "MockArch",
			Kind:    "openai",
			Purpose: "text",
			BaseURL: mockAPI.URL + "/v1",
			Enabled: true,
			Models:  []settings.Model{{ID: "txt-1", Label: "Txt 1", Kind: "text"}},
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = secrets.Set("provider:mockarch", "sk-test")
	return srv, cancel
}

func TestAssetArchitectAutoSplitsMultiCharacterCard(t *testing.T) {
	srv, cancel := setupMockAssetArchitectServer(t, func(call int32, _ string) string {
		// Simulate a weak model combining two characters into one card.
		return `{"status":"ready","reply":"已为你拟好情侣IP库。","quickOptions":["再加一只橘猫"],"draft":{"mode":"new_kit","kitName":"新婚情侣日常","summary":"温柔搞笑夫妻日常","eraSpec":"现代都市","characters":[{"tempId":"dc_1","name":"双人情侣","roleTag":"主角","appearance":"女生：26岁齐肩黑发，浅杏色针织衫；男生：27岁微卷短发，细框眼镜，驼色卫衣"}],"scenes":[{"name":"出租屋客厅","description":"暖黄台灯与米色布艺沙发"}],"prompts":[{"category":"文案","title":"吐槽开场","content":"和{{角色名}}结婚第7天"}]}}`
	})
	defer cancel()
	h := srv.Handler()

	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/asset-kits/architect", map[string]any{
		"messages": []map[string]any{{"role": "user", "content": "新婚情侣日常漫画"}},
		"modelRef": "mockarch:txt-1",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("architect failed: %d %s", rr.Code, rr.Body.String())
	}
	var out struct {
		Status   string              `json:"status"`
		Degraded bool                `json:"degraded"`
		Draft    assetArchitectDraft `json:"draft"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Status != "ready" || out.Degraded {
		t.Fatalf("unexpected status/degraded: %+v", out)
	}
	if len(out.Draft.Characters) != 2 {
		t.Fatalf("expected multi-character card auto-split into 2 independent cards, got %d: %+v", len(out.Draft.Characters), out.Draft.Characters)
	}
	if len(out.Draft.Prompts) != 0 || out.Draft.Persona != nil {
		t.Fatalf("expected text-only prompts and persona to be stripped from architect draft (#859), got prompts=%+v persona=%+v", out.Draft.Prompts, out.Draft.Persona)
	}
}

func TestAssetArchitectAppendAndDegradedFallback(t *testing.T) {
	// 1. Seed existing kit and append via targetKitId.
	srv, cancel := setupMockAssetArchitectServer(t, func(call int32, _ string) string {
		return `{"status":"ready","reply":"已为你追加闺蜜角色。","draft":{"characters":[{"name":"苏糖","roleTag":"闺蜜","appearance":"25岁高马尾栗色卷发，牛仔外套"}]}}`
	})
	defer cancel()
	h := srv.Handler()
	rrKit := doReq(t, h, srv.Token, http.MethodPost, "/api/asset-kits", map[string]any{
		"name":           "情侣日常 IP",
		"defaultStyleId": "FH-031",
		"eraSpec":        "现代都市",
	})
	var kRes struct{ Kit AssetKit }
	_ = json.Unmarshal(rrKit.Body.Bytes(), &kRes)

	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/asset-kits/architect", map[string]any{
		"targetKitId": kRes.Kit.ID,
		"messages":    []map[string]any{{"role": "user", "content": "加个毒舌闺蜜"}},
		"modelRef":    "mockarch:txt-1",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("append architect failed: %d %s", rr.Code, rr.Body.String())
	}
	var out struct {
		Draft             assetArchitectDraft         `json:"draft"`
		RecommendedStyles []canvasStyleRecommendation `json:"recommendedStyles"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &out)
	if out.Draft.Mode != "append" || out.Draft.DefaultStyleID != "FH-031" || len(out.Draft.Characters) != 1 {
		t.Fatalf("expected append draft inheriting FH-031, got %+v", out.Draft)
	}
	if len(out.RecommendedStyles) == 0 || out.RecommendedStyles[0].ID != "FH-031" {
		t.Fatalf("expected existing kit style FH-031 prepended in recommendations, got %+v", out.RecommendedStyles)
	}

	// 2. Degraded fallback when LLM returns invalid JSON.
	srvBad, cancelBad := setupMockAssetArchitectServer(t, func(call int32, _ string) string {
		return "not-valid-json-at-all"
	})
	defer cancelBad()
	rrBad := doReq(t, srvBad.Handler(), srvBad.Token, http.MethodPost, "/api/asset-kits/architect", map[string]any{
		"messages": []map[string]any{{"role": "user", "content": "咖啡店橘猫老板"}},
		"modelRef": "mockarch:txt-1",
	})
	if rrBad.Code != http.StatusOK {
		t.Fatalf("expected 200 degraded fallback, got %d %s", rrBad.Code, rrBad.Body.String())
	}
	var badOut struct {
		Degraded bool                `json:"degraded"`
		Draft    assetArchitectDraft `json:"draft"`
	}
	_ = json.Unmarshal(rrBad.Body.Bytes(), &badOut)
	if !badOut.Degraded || len(badOut.Draft.Characters) != 1 {
		t.Fatalf("expected degraded=true with 1 fallback char, got %+v", badOut)
	}
}

func TestAssetKitAIAssistPolishAndDeriveLook(t *testing.T) {
	srv, cancel := setupMockAssetArchitectServer(t, func(call int32, _ string) string {
		if call == 1 {
			return "26岁齐肩黑直发女生，眉眼柔和，身穿浅杏色粗针织毛衣配卡其百褶裙，耳戴小珍珠耳钉。"
		}
		return `{"label":"冬季大衣","description":"26岁齐肩黑直发女生，眉眼柔和，外搭驼色双排扣羊毛长款大衣与米白针织围巾。","suggestedStyles":[]}`
	})
	defer cancel()
	h := srv.Handler()

	rrP := doReq(t, h, srv.Token, http.MethodPost, "/api/asset-kits/ai-assist", map[string]any{
		"action":      "polish",
		"kind":        "character",
		"name":        "林晚",
		"description": "温柔短发米色毛衣",
		"modelRef":    "mockarch:txt-1",
	})
	if rrP.Code != http.StatusOK {
		t.Fatalf("polish failed: %d %s", rrP.Code, rrP.Body.String())
	}
	var pRes struct{ Description string }
	_ = json.Unmarshal(rrP.Body.Bytes(), &pRes)
	if pRes.Description == "" {
		t.Fatalf("expected polished description")
	}

	rrD := doReq(t, h, srv.Token, http.MethodPost, "/api/asset-kits/ai-assist", map[string]any{
		"action":      "derive_look",
		"name":        "林晚",
		"description": pRes.Description,
		"hint":        "冬季大衣",
		"modelRef":    "mockarch:txt-1",
	})
	if rrD.Code != http.StatusOK {
		t.Fatalf("derive_look failed: %d %s", rrD.Code, rrD.Body.String())
	}
	var dRes struct {
		Label       string `json:"label"`
		Description string `json:"description"`
	}
	_ = json.Unmarshal(rrD.Body.Bytes(), &dRes)
	if dRes.Label != "冬季大衣" || dRes.Description == "" {
		t.Fatalf("unexpected derive_look result: %+v", dRes)
	}
}
