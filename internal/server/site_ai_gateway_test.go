package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/settings"
)

func TestHostChatAndDesktopChatUseUnifiedSiteAIGateway(t *testing.T) {
	var aiCalls atomic.Int32
	var sawModelField atomic.Bool
	var lastCap string

	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/ai/chat":
			aiCalls.Add(1)
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if _, hasModel := body["model"]; hasModel {
				sawModelField.Store(true)
			}
			lastCap, _ = body["capability"].(string)
			_, _ = w.Write([]byte(`{"ok":true,"capability":"` + lastCap + `","service":"智能文字服务","content":"这是网站统一网关的回复","text":"这是网站统一网关的回复","toolCalls":[],"finishReason":"stop"}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer mockSite.Close()

	srv, _ := setupTestServer(t, mockSite.URL)
	_ = secrets.Set(secrets.SiteToken, "hwt_test_studio")
	_, _ = settings.Update(func(st *settings.Settings) error {
		st.DefaultTextModel = "site:auto"
		st.DefaultVisionModel = "site:auto"
		return nil
	})
	h := srv.Handler()

	// 1. Plugin unified gateway (/api/host/models/chat) uses official /api/ai/chat first.
	rrHost := doReq(t, h, srv.Token, "POST", "/api/host/models/chat", map[string]any{
		"capability": "text",
		"messages":   []map[string]any{{"role": "user", "content": "你好"}},
	})
	if rrHost.Code != 200 || !strings.Contains(rrHost.Body.String(), `"source":"site"`) || !strings.Contains(rrHost.Body.String(), "网站统一网关的回复") {
		t.Fatalf("hostModelsChat failed: %d %s", rrHost.Code, rrHost.Body.String())
	}

	// 2. Desktop article edit (/api/article/edit) uses official /api/ai/chat first.
	rrArt := doReq(t, h, srv.Token, "POST", "/api/article/edit", map[string]any{
		"title":       "雨夜咖啡馆",
		"content":     "雨滴落在玻璃窗上，温暖的灯光映出画架。",
		"instruction": "帮我润色这段描写",
		"mode":        "edit",
	})
	if rrArt.Code != 200 || !strings.Contains(rrArt.Body.String(), `"source":"site"`) {
		t.Fatalf("articleEdit failed: %d %s", rrArt.Code, rrArt.Body.String())
	}

	if aiCalls.Load() < 2 {
		t.Fatalf("expected >= 2 calls to /api/ai/chat, got %d", aiCalls.Load())
	}
	if sawModelField.Load() {
		t.Fatal("site:auto must omit model field when calling /api/ai/chat")
	}
}

func TestExplicitSiteModelForwardsModelToAIGateway(t *testing.T) {
	var lastReqModel string
	var lastHasModel bool
	var aiCalls atomic.Int32
	var articlePlanEndpointCalls atomic.Int32

	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/ai/chat":
			aiCalls.Add(1)
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			rawModel, hasModel := body["model"]
			lastHasModel = hasModel
			lastReqModel, _ = rawModel.(string)
			scope, _ := body["featureScope"].(string)
			if scope == "article_plan" {
				_, _ = w.Write([]byte(`{"ok":true,"capability":"text","model":"` + lastReqModel + `","service":"Gemini Helium","content":"{\"recommendedStyles\":[\"FA-001\"],\"slots\":[{\"role\":\"cover\",\"anchor\":\"\",\"title\":\"封面\",\"theme\":\"雨夜咖啡馆封面\"}]}","text":"","toolCalls":[],"finishReason":"stop"}`))
				return
			}
			_, _ = w.Write([]byte(`{"ok":true,"capability":"text","model":"` + lastReqModel + `","service":"Gemini Helium","content":"这是 Gemini Helium 的写作回复","text":"这是 Gemini Helium 的写作回复","toolCalls":[],"finishReason":"stop"}`))
		case "/api/studio/article-plan":
			articlePlanEndpointCalls.Add(1)
			w.WriteHeader(500)
		default:
			w.WriteHeader(404)
		}
	}))
	defer mockSite.Close()

	srv, _ := setupTestServer(t, mockSite.URL)
	_ = secrets.Set(secrets.SiteToken, "hwt_test_helium")
	h := srv.Handler()

	// 1. site:text and site:vision remain model-agnostic (must omit "model").
	for _, ref := range []string{"site:auto", "site:text", "site:vision"} {
		lastReqModel = ""
		lastHasModel = false
		capStr := "text"
		if ref == "site:vision" {
			capStr = "vision"
		}
		rr := doReq(t, h, srv.Token, "POST", "/api/host/models/chat", map[string]any{
			"capability": capStr,
			"modelRef":   ref,
			"messages":   []map[string]any{{"role": "user", "content": "你好"}},
		})
		if rr.Code != 200 {
			t.Fatalf("%s hostModelsChat failed: %d %s", ref, rr.Code, rr.Body.String())
		}
		if lastHasModel {
			t.Fatalf("%s must omit model field when calling /api/ai/chat, got %q", ref, lastReqModel)
		}
	}

	// 2. Explicit site:gemini-helium forwards "model": "gemini-helium" to /api/ai/chat.
	lastReqModel = ""
	lastHasModel = false
	rrHelium := doReq(t, h, srv.Token, "POST", "/api/host/models/chat", map[string]any{
		"capability": "text",
		"modelRef":   "site:gemini-helium",
		"messages":   []map[string]any{{"role": "user", "content": "帮我润色这段文字"}},
	})
	if rrHelium.Code != 200 || !strings.Contains(rrHelium.Body.String(), `"model":"gemini-helium"`) {
		t.Fatalf("explicit site:gemini-helium hostModelsChat failed: %d %s", rrHelium.Code, rrHelium.Body.String())
	}
	if !lastHasModel || lastReqModel != "gemini-helium" {
		t.Fatalf("expected /api/ai/chat to receive model=gemini-helium, got has=%v model=%q", lastHasModel, lastReqModel)
	}

	// 3. articlePlan with explicit site:gemini-helium routes through /api/ai/chat with model=gemini-helium.
	lastReqModel = ""
	lastHasModel = false
	rrPlan := doReq(t, h, srv.Token, "POST", "/api/article/plan", map[string]any{
		"title":    "雨夜咖啡馆",
		"content":  "雨滴落在玻璃窗上，温暖的灯光映出画架。",
		"modelRef": "site:gemini-helium",
	})
	if rrPlan.Code != 200 || !strings.Contains(rrPlan.Body.String(), `"model":"gemini-helium"`) {
		t.Fatalf("articlePlan with site:gemini-helium failed: %d %s", rrPlan.Code, rrPlan.Body.String())
	}
	if !lastHasModel || lastReqModel != "gemini-helium" {
		t.Fatalf("expected articlePlan to forward model=gemini-helium to /api/ai/chat, got has=%v model=%q", lastHasModel, lastReqModel)
	}
	if articlePlanEndpointCalls.Load() != 0 {
		t.Fatalf("expected articlePlan with explicit site model to bypass /api/studio/article-plan, got %d hits", articlePlanEndpointCalls.Load())
	}
	if aiCalls.Load() < 5 {
		t.Fatalf("expected >= 5 calls to /api/ai/chat, got %d", aiCalls.Load())
	}
}
