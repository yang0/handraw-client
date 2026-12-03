package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yang0/handraw-client/internal/site"
)

func TestArticleRecommendStylesSkipsGenderBiasedAndLockedForEngineeringArticle(t *testing.T) {
	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/community/resources":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"items": []map[string]any{
					{
						"code":          "FA-001",
						"kind":          "style",
						"sourceType":    "exclusive",
						"group":         "FA 国际社论幽默 / Editorial",
						"name":          "锁定的独占画风",
						"unlockCost":    5,
						"unlocked":      false,
						"promptHidden":  true,
						"siteModelOnly": true,
					},
				},
			})
		case "/data/catalog.json":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"version": 1,
				"resources": []map[string]any{
					{
						"id":          "FB-027",
						"kind":        "style",
						"name":        "Edwardian Vintage Ink Fashion Editorial",
						"group":       "FB 经典绘本叙事 / Picture Book",
						"description": "爱德华时代复古时尚墨水插画风、典雅复古的礼帽长裙剪影、极简复古蓝与芥末黄点缀平涂",
						"image":       "/images/individual/FB/FB-027.webp",
					},
					{
						"id":          "FI-001",
						"kind":        "style",
						"name":        "Minimalist Engineering Photography",
						"group":       "FI 写实摄影与视觉大片 / Realistic",
						"description": "科技与建筑工程极简写实商业摄影、清晰光影层次",
						"image":       "/images/individual/FI/FI-001.webp",
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockSite.Close()

	srv, _ := setupTestServer(t, mockSite.URL)
	srv.Site = site.NewWithBase(mockSite.URL, "test")
	h := srv.Handler()

	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/article/recommend-styles", map[string]any{
		"title":   "筑牢大地的未来：高边坡支护工程实录",
		"content": "层层阶梯边坡施工中，男性工程师站在平台俯瞰坡顶截水沟与坡脚锚索挡墙，以科学工程之力守护长远之安。",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("POST /api/article/recommend-styles failed: %d %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		RecommendedStyles       []string                    `json:"recommendedStyles"`
		RecommendedStyleDetails []canvasStyleRecommendation `json:"recommendedStyleDetails"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.RecommendedStyles) == 0 || len(resp.RecommendedStyleDetails) != len(resp.RecommendedStyles) {
		t.Fatalf("expected non-empty matching recommendedStyles & details, got %+v", resp)
	}
	for _, id := range resp.RecommendedStyles {
		if id == "FB-027" || id == "FA-001" {
			t.Fatalf("expected gender-biased FB-027 and locked FA-001 excluded for engineering article, got %v", resp.RecommendedStyles)
		}
	}

	// Article plan fallback should also return curated usable styles rather than hardcoded FA-013/FB-001/FE-001.
	rrPlan := doReq(t, h, srv.Token, http.MethodPost, "/api/article/plan", map[string]any{
		"title":   "筑牢大地的未来",
		"content": "层层阶梯边坡与截水沟工程设计实录，详细讲解锚索挡墙与岩土防护工艺。",
	})
	if rrPlan.Code != http.StatusOK {
		t.Fatalf("POST /api/article/plan failed: %d %s", rrPlan.Code, rrPlan.Body.String())
	}
	var planResp struct {
		RecommendedStyles       []string                    `json:"recommendedStyles"`
		RecommendedStyleDetails []canvasStyleRecommendation `json:"recommendedStyleDetails"`
	}
	if err := json.Unmarshal(rrPlan.Body.Bytes(), &planResp); err != nil {
		t.Fatal(err)
	}
	if len(planResp.RecommendedStyles) == 0 {
		t.Fatalf("expected recommendedStyles in article plan response")
	}
	for _, id := range planResp.RecommendedStyles {
		if id == "FB-027" || id == "FA-001" || id == "FA-013" {
			t.Fatalf("unexpected biased/locked/missing style %q in article plan recommendations: %v", id, planResp.RecommendedStyles)
		}
	}
}
