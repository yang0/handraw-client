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

func TestSiteQuoteRetriesAndRefreshesOn409SpecUnavailable(t *testing.T) {
	var quoteCalls []string
	var publicModelCalls int
	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/economy/public-models":
			publicModelCalls++
			_, _ = w.Write([]byte(`{
				"ok": true,
				"specifications": [
					{"id": "image-gpt-image-2-6-fresh-1k", "name": "gpt-image-2.6", "model": "gpt-image-2.6", "resolution": "1k", "quality": "auto", "priceCents": 3, "enabled": true, "verified": true}
				],
				"policies": [{"resolution": "1k", "freeUnits": 10}]
			}`))
		case "/api/studio/quote":
			var body struct {
				Items []struct {
					SpecID string `json:"specId"`
				} `json:"items"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			sid := ""
			if len(body.Items) > 0 {
				sid = body.Items[0].SpecID
			}
			quoteCalls = append(quoteCalls, sid)
			if sid != "image-gpt-image-2-6-fresh-1k" {
				w.WriteHeader(409)
				_, _ = w.Write([]byte(`{"error":{"code":"spec_unavailable","message":"此生图规格尚未验证开放，请联系管理员配置"}}`))
				return
			}
			_, _ = w.Write([]byte(`{"quoteId":"q_fresh_1","totalCents":0,"freeCount":1}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer mockSite.Close()

	srv, _ := setupTestServer(t, mockSite.URL)
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })
	_ = secrets.Set(secrets.SiteToken, "hwt_test_retry_409")
	stalePayload := json.RawMessage(`{"ok":true,"specifications":[{"id":"image-gpt-image-2-6-stale-1k","name":"gpt-image-2.6","model":"gpt-image-2.6","resolution":"1k","quality":"auto","enabled":true,"verified":true}]}`)
	srv.setMarketCache("site_models:"+mockSite.URL, stalePayload)
	if err := srv.DB.SetKV("site_models_cache", stalePayload); err != nil {
		t.Fatalf("seed stale site_models_cache: %v", err)
	}

	h := srv.Handler()
	rr := doReq(t, h, srv.Token, "POST", "/api/quote", map[string]any{
		"modelRef":   "site:gpt-image-2.6",
		"resolution": "1k",
		"count":      1,
	})
	if rr.Code != 200 {
		t.Fatalf("expected quote retry 200, got %d %s", rr.Code, rr.Body.String())
	}
	if publicModelCalls < 1 {
		t.Fatalf("expected PublicModels refresh on 409 spec_unavailable, got %d", publicModelCalls)
	}
	if len(quoteCalls) != 2 || quoteCalls[0] != "image-gpt-image-2-6-stale-1k" || quoteCalls[1] != "image-gpt-image-2-6-fresh-1k" {
		t.Fatalf("expected stale then fresh specId quote calls, got %+v", quoteCalls)
	}
}

func TestResolveDefaultImageModelFallsBackFromRetiredSiteModel(t *testing.T) {
	active := []map[string]any{
		{"model": "gpt-image-2.5", "id": "gpt-image-2.5"},
		{"model": "gpt-image-2.6", "id": "gpt-image-2.6"},
	}
	if got := resolveDefaultImageModel("site:gpt-image-2", active); got != DefaultSiteImageModelRef {
		t.Fatalf("expected retired site:gpt-image-2 to fall back to %q, got %q", DefaultSiteImageModelRef, got)
	}
	if got := resolveDefaultImageModel("site:gpt-image-2.5", active); got != "site:gpt-image-2.5" {
		t.Fatalf("expected active site:gpt-image-2.5 preserved, got %q", got)
	}
	if got := resolveDefaultImageModel("custom:flux-pro", active); got != "custom:flux-pro" {
		t.Fatalf("expected third-party provider default preserved, got %q", got)
	}
}
