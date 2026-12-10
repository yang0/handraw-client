package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yang0/handraw-client/internal/secrets"
)

func TestSiteSpecIDResolutionForQuoteAndGenerate(t *testing.T) {
	var lastQuoteSpecID, lastQuoteRes string
	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/economy/public-models":
			_, _ = w.Write([]byte(`{
				"ok": true,
				"specifications": [
					{"id": "image-gpt-image-2-5-deadbeef-1k", "name": "gpt-image-2.5 1K", "model": "gpt-image-2.5", "resolution": "1k", "quality": "standard", "priceCents": 0, "enabled": true, "verified": true}
				],
				"policies": [{"resolution": "1k", "freeUnits": 100}]
			}`))
		case "/api/studio/quote":
			var body struct {
				Items []struct {
					SpecID     string `json:"specId"`
					Resolution string `json:"resolution"`
				} `json:"items"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if len(body.Items) == 0 || body.Items[0].SpecID != "image-gpt-image-2-5-deadbeef-1k" {
				w.WriteHeader(409)
				_, _ = w.Write([]byte(`{"error":{"code":"spec_unavailable","message":"此生图规格尚未验证开放，请联系管理员配置"}}`))
				return
			}
			lastQuoteSpecID = body.Items[0].SpecID
			lastQuoteRes = body.Items[0].Resolution
			_, _ = w.Write([]byte(`{"quoteId":"q_verified_1","totalCents":0,"freeCount":1}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer mockSite.Close()

	srv, _ := setupTestServer(t, mockSite.URL)
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })
	_ = secrets.Set(secrets.SiteToken, "hwt_test_spec")
	h := srv.Handler()

	// 1. Quote for site:gpt-image-2.5 with requested 2k -> resolves verified 1k specId automatically!
	rrQ := doReq(t, h, srv.Token, "POST", "/api/quote", map[string]any{
		"modelRef":   "site:gpt-image-2.5",
		"resolution": "2k",
		"count":      1,
	})
	if rrQ.Code != 200 {
		t.Fatalf("quote failed: %d %s", rrQ.Code, rrQ.Body.String())
	}
	if lastQuoteSpecID != "image-gpt-image-2-5-deadbeef-1k" || lastQuoteRes != "1k" {
		t.Fatalf("expected resolved specId & 1k, got specId=%q res=%q", lastQuoteSpecID, lastQuoteRes)
	}

	// 2. Generate with site:gpt-image-2.5 (empty resolution) -> passes verified specId!
	rrGen := doReq(t, h, srv.Token, "POST", "/api/generate", map[string]any{
		"mode":     "single",
		"title":    "秋天咖啡馆",
		"modelRef": "site:gpt-image-2.5",
		"items":    []map[string]any{{"theme": "秋天咖啡馆手绘海报", "style": "FA-001", "ratio": "3:4"}},
	})
	if rrGen.Code != 200 {
		t.Fatalf("generate with site:gpt-image-2.5 failed: %d %s", rrGen.Code, rrGen.Body.String())
	}
}
