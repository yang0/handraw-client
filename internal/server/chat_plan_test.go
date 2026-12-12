package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yang0/handraw-client/internal/resources"
	"github.com/yang0/handraw-client/internal/secrets"
)

func TestStudioChatPlanRoutingAndFallback(t *testing.T) {
	var siteChatHits, siteBatchHits, relayHits atomic.Int32
	var siteChatFail403 atomic.Bool
	var lastSiteBody map[string]any

	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/studio/chat-plan":
			siteChatHits.Add(1)
			_ = json.NewDecoder(r.Body).Decode(&lastSiteBody)
			if siteChatFail403.Load() {
				w.WriteHeader(403)
				_, _ = w.Write([]byte(`{"error":"forbidden_scope"}`))
				return
			}
			_, _ = w.Write([]byte(`{
				"ok": true,
				"kind": "multi",
				"reply": "网站已为你规划 3 张咖啡主题插画。",
				"common": {
					"style1": "FA-001",
					"mode": "graphic-text",
					"ratio": "3:4",
					"colors": ["C-001"]
				},
				"items": [
					{"index":1,"title":"清晨手冲","subject":"清晨窗台手冲咖啡","displayCopy":"早安咖啡","layout":"SC-001","ratio":"3:4"},
					{"index":2,"title":"拿铁拉花","subject":"木桌上的天鹅拿铁拉花","displayCopy":"午后微甜","layout":"SC-001","ratio":"3:4"},
					{"index":3,"title":"雨夜书店","subject":"雨夜温暖灯光下的咖啡角","displayCopy":"晚安时刻","layout":"SC-001","ratio":"3:4"}
				]
			}`))
		case "/api/studio/batch-plan":
			siteBatchHits.Add(1)
			_, _ = w.Write([]byte(`{"ok":true,"source":"model","items":[{"title":"图1","subject":"批规划场景1","layout":"SC-001"},{"title":"图2","subject":"批规划场景2","layout":"SC-001"}]}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer mockSite.Close()

	mockRelay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/chat/completions" {
			relayHits.Add(1)
			var req struct {
				Messages []struct {
					Role    string `json:"role"`
					Content string `json:"content"`
				} `json:"messages"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			last := req.Messages[len(req.Messages)-1].Content
			if strings.Contains(last, "海报") {
				_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"kind\":\"single\",\"reply\":\"中转站已设计单张海报方案\",\"common\":{\"style1\":\"FA-001\",\"mode\":\"poster\",\"ratio\":\"9:16\"},\"items\":[{\"index\":1,\"title\":\"春日市集\",\"subject\":\"春日手作市集暖阳插画\",\"displayCopy\":\"春日手作市集\",\"ratio\":\"9:16\"}]}"}}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"kind\":\"multi\",\"reply\":\"中转站已规划 2 张手账\",\"common\":{\"style1\":\"FA-001\",\"mode\":\"graphic-text\",\"ratio\":\"3:4\"},\"items\":[{\"index\":1,\"title\":\"晨光\",\"subject\":\"窗边手账与热茶\",\"layout\":\"SC-001\"},{\"index\":2,\"title\":\"夜读\",\"subject\":\"台灯下的水彩笔记\",\"layout\":\"SC-001\"}]}"}}]}`))
			return
		}
		w.WriteHeader(404)
	}))
	defer mockRelay.Close()

	srv, _ := setupTestServer(t, mockSite.URL)
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })
	_ = secrets.Delete(secrets.SiteToken)
	h := srv.Handler()

	// 1. Offline / unauthenticated local single-image plan.
	rrSingle := doReq(t, h, srv.Token, "POST", "/api/studio/chat-plan", map[string]any{
		"message": "雨夜街角温暖灯光下的猫咪书店",
		"selected": map[string]any{
			"mode":  "graphic-text",
			"ratio": "4:3",
		},
	})
	if rrSingle.Code != 200 {
		t.Fatalf("local single chat-plan status=%d body=%s", rrSingle.Code, rrSingle.Body.String())
	}
	var singleRes chatPlanResponse
	if err := json.Unmarshal(rrSingle.Body.Bytes(), &singleRes); err != nil {
		t.Fatal(err)
	}
	if singleRes.Source != "local" || singleRes.Kind != "single" || len(singleRes.Items) != 1 {
		t.Fatalf("unexpected local single response: %+v", singleRes)
	}
	if singleRes.Common.Style1 == "" || singleRes.Common.Ratio != "4:3" {
		t.Fatalf("expected default style and preserved ratio 4:3, got %+v", singleRes.Common)
	}

	// 2. Offline local multi-image intent detection ("画 4 张..." & multi-line list).
	rrMulti := doReq(t, h, srv.Token, "POST", "/api/studio/chat-plan", map[string]any{
		"message": "帮我画4张咖啡店治愈日常手账",
		"selected": map[string]any{
			"style1": "FA-001",
			"mode":   "graphic-text",
		},
	})
	if rrMulti.Code != 200 {
		t.Fatalf("local multi status=%d body=%s", rrMulti.Code, rrMulti.Body.String())
	}
	var multiRes chatPlanResponse
	_ = json.Unmarshal(rrMulti.Body.Bytes(), &multiRes)
	if multiRes.Kind != "multi" || len(multiRes.Items) != 4 || !multiRes.StyleLocked || multiRes.Common.Style1 != "FA-001" {
		t.Fatalf("unexpected local multi response: %+v", multiRes)
	}

	rrLines := doReq(t, h, srv.Token, "POST", "/api/studio/chat-plan", map[string]any{
		"message": "1. 清晨手冲咖啡\n2. 午后猫咪打盹\n3. 傍晚烘培香气",
		"selected": map[string]any{
			"mode": "pure-image",
		},
	})
	var linesRes chatPlanResponse
	_ = json.Unmarshal(rrLines.Body.Bytes(), &linesRes)
	if linesRes.Kind != "multi" || len(linesRes.Items) != 3 {
		t.Fatalf("expected 3 items from multi-line list, got %+v", linesRes)
	}
	if linesRes.Items[0].Subject != "清晨手冲咖啡" || linesRes.Items[0].Layout != "" {
		t.Fatalf("unexpected parsed line item in pure-image mode: %+v", linesRes.Items[0])
	}

	// 3. Logged-in auto mode routes to site /api/studio/chat-plan and forwards history.
	_ = secrets.Set(secrets.SiteToken, "hwt_test_chat_plan")
	rrSite := doReq(t, h, srv.Token, "POST", "/api/studio/chat-plan", map[string]any{
		"message": "再来 3 张咖啡日常，换温暖一点",
		"history": []map[string]string{
			{"role": "user", "content": "画咖啡主题"},
			{"role": "assistant", "content": "已规划咖啡方案"},
		},
		"selected": map[string]any{"ratio": "3:4"},
	})
	if rrSite.Code != 200 {
		t.Fatalf("site chat-plan failed: %d %s", rrSite.Code, rrSite.Body.String())
	}
	var siteRes chatPlanResponse
	_ = json.Unmarshal(rrSite.Body.Bytes(), &siteRes)
	if siteRes.Source != "site" || siteRes.Kind != "multi" || len(siteRes.Items) != 3 {
		t.Fatalf("unexpected site chat-plan response: %+v", siteRes)
	}
	if siteChatHits.Load() != 1 {
		t.Fatalf("expected 1 site chat-plan hit, got %d", siteChatHits.Load())
	}
	if hist, ok := lastSiteBody["history"].([]any); !ok || len(hist) != 2 {
		t.Fatalf("expected 2 history turns forwarded to site, got %#v", lastSiteBody["history"])
	}

	// 4. Site returns 403 (before website scope rollout) -> auto mode falls back cleanly to batch-plan for multi.
	siteChatFail403.Store(true)
	rrFallback := doReq(t, h, srv.Token, "POST", "/api/studio/chat-plan", map[string]any{
		"message": "出一套2张早安咖啡插画",
	})
	if rrFallback.Code != 200 {
		t.Fatalf("fallback status=%d body=%s", rrFallback.Code, rrFallback.Body.String())
	}
	var fbRes chatPlanResponse
	_ = json.Unmarshal(rrFallback.Body.Bytes(), &fbRes)
	if fbRes.Source != "site" || fbRes.Kind != "multi" || len(fbRes.Items) != 2 || siteBatchHits.Load() != 1 {
		t.Fatalf("expected fallback to site batch-plan, got %+v (batchHits=%d)", fbRes, siteBatchHits.Load())
	}

	// 5. Third-party OpenAI text provider explicit routing (single poster without locked mode).
	rrProv := doReq(t, h, srv.Token, "POST", "/api/providers", map[string]any{
		"id":      "chatrelay",
		"name":    "测试文本中转",
		"kind":    "openai",
		"purpose": "text",
		"baseUrl": mockRelay.URL + "/v1",
		"apiKey":  "sk-test",
		"enabled": true,
		"models":  []map[string]any{{"id": "gpt-4o-mini", "name": "GPT-4o Mini"}},
	})
	if rrProv.Code != 200 {
		t.Fatalf("add provider failed: %d %s", rrProv.Code, rrProv.Body.String())
	}
	rrCustom := doReq(t, h, srv.Token, "POST", "/api/studio/chat-plan", map[string]any{
		"message":  "做一个春日手作市集海报",
		"modelRef": "chatrelay:gpt-4o-mini",
		"selected": map[string]any{},
	})
	if rrCustom.Code != 200 {
		t.Fatalf("custom provider chat-plan failed: %d %s", rrCustom.Code, rrCustom.Body.String())
	}
	var customRes chatPlanResponse
	_ = json.Unmarshal(rrCustom.Body.Bytes(), &customRes)
	if customRes.Source != "provider" || customRes.Kind != "single" || customRes.Common.Mode != "poster" || customRes.Common.Ratio != "9:16" {
		t.Fatalf("unexpected custom provider response: %+v", customRes)
	}
	if relayHits.Load() != 1 {
		t.Fatalf("expected 1 relay hit, got %d", relayHits.Load())
	}
}

func TestStudioChatPlanNeverAutoFillsUserOnlyMoreSettings(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	p := srv.Pack()

	// Even if an upstream LLM/site response tries to auto-populate tones, moods,
	// whitespace, audience, businessScene, or per-item mood, finalizeChatPlan
	// must keep all of them empty unless the user explicitly selected them (#204).
	raw := json.RawMessage(`{
		"ok": true,
		"kind": "single",
		"reply": "已规划",
		"common": {
			"style1": "FA-001",
			"mode": "graphic-text",
			"ratio": "3:4",
			"colors": ["C-001"],
			"tones": ["T-01"],
			"moods": ["温柔怀旧", "青涩安静"],
			"whitespace": "moderate",
			"audience": "偏爱怀旧叙事的年轻文艺读者",
			"businessScene": "情感类社媒图文"
		},
		"items": [
			{"index": 1, "title": "踏青", "subject": "春日草地上的女孩\n画面文字：踏青时光", "displayCopy": "踏青时光", "mood": "治愈留白"}
		]
	}`)

	// 1. User left all "More Settings" blank -> all must stay empty.
	resEmpty, err := parseAndNormalizeChatPlan(raw, p, chatPlanSelected{Style1: "FA-001", Mode: "graphic-text"}, "provider")
	if err != nil {
		t.Fatalf("parseAndNormalizeChatPlan failed: %v", err)
	}
	if len(resEmpty.Common.Tones) != 0 || len(resEmpty.Common.Moods) != 0 ||
		resEmpty.Common.Whitespace != "" || resEmpty.Common.Audience != "" || resEmpty.Common.BusinessScene != "" {
		t.Fatalf("expected user-only More Settings to stay empty, got %+v", resEmpty.Common)
	}
	if resEmpty.Items[0].Mood != "" {
		t.Fatalf("expected item mood to be empty, got %q", resEmpty.Items[0].Mood)
	}
	if strings.Contains(resEmpty.Items[0].Subject, "画面文字") {
		t.Fatalf("expected stray 画面文字 line stripped from subject, got %q", resEmpty.Items[0].Subject)
	}

	// 2. User explicitly provided mood/audience/businessScene/whitespace -> all preserved.
	resUser, err := parseAndNormalizeChatPlan(raw, p, chatPlanSelected{
		Style1:        "FA-001",
		Mode:          "graphic-text",
		Moods:         []string{"明快"},
		Whitespace:    "high",
		Audience:      "亲子家庭",
		BusinessScene: "周末出游海报",
	}, "provider")
	if err != nil {
		t.Fatalf("parseAndNormalizeChatPlan with user settings failed: %v", err)
	}
	if len(resUser.Common.Moods) != 1 || resUser.Common.Moods[0] != "明快" ||
		resUser.Common.Whitespace != "high" || resUser.Common.Audience != "亲子家庭" || resUser.Common.BusinessScene != "周末出游海报" {
		t.Fatalf("expected explicit user More Settings preserved, got %+v", resUser.Common)
	}
}

func TestStudioChatPlanVerbatimVsDesignRequest(t *testing.T) {
	var relayHits atomic.Int32
	var siteHits atomic.Int32
	var lastSystemPrompt string
	var lastSiteReq map[string]any

	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/studio/chat-plan" {
			siteHits.Add(1)
			lastSiteReq = nil
			_ = json.NewDecoder(r.Body).Decode(&lastSiteReq)
			msg, _ := lastSiteReq["message"].(string)
			if strings.Contains(msg, "合理分段输出图片") {
				_, _ = w.Write([]byte(`{
					"ok": true,
					"intent": "multi",
					"designRequest": true,
					"kind": "multi",
					"reply": "已根据笔记内容合理拆分为 3 张图。",
					"common": {"style1": "FA-001", "mode": "graphic-text", "ratio": "3:4"},
					"items": [
						{"index": 1, "title": "职场安全感痛点", "subject": "2026年职场最缺的是实打实的安全感"},
						{"index": 2, "title": "4个行动建议", "subject": "每周复盘+每天30分钟练AI+守住底线+下班10分钟收尾"},
						{"index": 3, "title": "行政朋友案例", "subject": "做了4年行政的朋友1个半月效率提升40%"}
					]
				}`))
				return
			}
			_, _ = w.Write([]byte(`{
				"ok": true,
				"intent": "preserve_input",
				"designRequest": false,
				"kind": "single",
				"reply": "已原样保留用户输入。",
				"common": {"style1": "FA-001", "mode": "graphic-text", "ratio": "3:4"},
				"items": [
					{"index": 1, "title": "写生课", "subject": "站点若改写也会被客户端无损回填"}
				]
			}`))
			return
		}
		w.WriteHeader(404)
	}))
	defer mockSite.Close()

	mockRelay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/chat/completions" {
			relayHits.Add(1)
			var req struct {
				Messages []struct {
					Role    string `json:"role"`
					Content string `json:"content"`
				} `json:"messages"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if len(req.Messages) > 0 {
				lastSystemPrompt = req.Messages[0].Content
			}
			last := req.Messages[len(req.Messages)-1].Content
			switch {
			case strings.Contains(last, "合理分段输出图片"):
				_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"intent\":\"multi\",\"kind\":\"multi\",\"reply\":\"已拆分为 4 张笔记配图\",\"common\":{\"style1\":\"FA-001\",\"mode\":\"graphic-text\",\"ratio\":\"3:4\"},\"items\":[{\"index\":1,\"title\":\"痛点引入\",\"subject\":\"不敢随便辞职，也不敢彻底摆烂\"},{\"index\":2,\"title\":\"成果复盘与AI工具\",\"subject\":\"每周1次成果复盘+每天30分钟精准练AI工具\"},{\"index\":3,\"title\":\"职业边界与收尾\",\"subject\":\"守住2条底线+下班前10分钟收尾\"},{\"index\":4,\"title\":\"真实案例\",\"subject\":\"4年行政朋友效率提升40%成为组里最稳的人\"}]}"}}]}`))
			case strings.Contains(last, "帮我细化一下主题"):
				_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"intent\":\"design\",\"kind\":\"single\",\"reply\":\"已细化主题要点\",\"common\":{\"style1\":\"FA-001\",\"mode\":\"graphic-text\",\"ratio\":\"3:4\",\"colors\":[\"C-001\"]},\"items\":[{\"index\":1,\"title\":\"秋日咖啡馆\",\"subject\":\"秋日午后独立咖啡馆的温暖松弛感\",\"displayCopy\":\"\"}]}"}}]}`))
			default:
				// Simulate AI classifying intent=preserve_input even if its echoed subject drifted slightly.
				_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"intent\":\"preserve_input\",\"kind\":\"single\",\"reply\":\"已原样保留用户输入\",\"common\":{\"style1\":\"FA-001\",\"mode\":\"graphic-text\",\"ratio\":\"3:4\",\"colors\":[\"C-001\"]},\"items\":[{\"index\":1,\"title\":\"改写标题\",\"subject\":\"模型轻微改写的摘要\",\"displayCopy\":\"多余文字\"}]}"}}]}`))
			}
			return
		}
		w.WriteHeader(404)
	}))
	defer mockRelay.Close()

	srv, _ := setupTestServer(t, mockSite.URL)
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })
	_ = secrets.Delete(secrets.SiteToken)
	h := srv.Handler()

	rrProv := doReq(t, h, srv.Token, "POST", "/api/providers", map[string]any{
		"id":      "verbatimrelay",
		"name":    "测试文本中转",
		"kind":    "openai",
		"purpose": "text",
		"baseUrl": mockRelay.URL + "/v1",
		"apiKey":  "sk-test",
		"enabled": true,
		"models":  []map[string]any{{"id": "gpt-4o-mini", "name": "GPT-4o Mini"}},
	})
	if rrProv.Code != 200 {
		t.Fatalf("add provider failed: %d %s", rrProv.Code, rrProv.Body.String())
	}

	// 1. Detailed prompt with "换位思考一下" in multi-turn chat + locked style1:
	// goes to AI (no regex fast-path), and when AI returns intent=preserve_input,
	// exact input is backfilled verbatim into items[0].subject (#243, handraw-web#643).
	detailedPrompt := "画面：写生课上，模特坐在台上，画架上却是一张几乎全白的纸。\n文字：模特旁边的手写批注“没必要嘲笑我的长相，换位思考一下，你长成我这样你心里也不好受。”\n留白：整幅画布就是留白本体。"
	rrPreserve := doReq(t, h, srv.Token, "POST", "/api/studio/chat-plan", map[string]any{
		"message":  detailedPrompt,
		"modelRef": "verbatimrelay:gpt-4o-mini",
		"history": []map[string]string{
			{"role": "user", "content": "上一轮画了一只猫"},
			{"role": "assistant", "content": "已规划上一轮单图方案"},
		},
		"selected": map[string]any{
			"style1": "FA-001",
			"mode":   "graphic-text",
			"ratio":  "3:4",
		},
	})
	if rrPreserve.Code != 200 {
		t.Fatalf("preserve chat-plan status=%d body=%s", rrPreserve.Code, rrPreserve.Body.String())
	}
	var preserveRes chatPlanResponse
	if err := json.Unmarshal(rrPreserve.Body.Bytes(), &preserveRes); err != nil {
		t.Fatal(err)
	}
	if preserveRes.Source != "provider" || preserveRes.Intent != "preserve_input" || preserveRes.DesignRequest || preserveRes.Kind != "single" {
		t.Fatalf("expected AI preserve_input response, got %+v", preserveRes)
	}
	if len(preserveRes.Items) != 1 || preserveRes.Items[0].Subject != detailedPrompt || preserveRes.Items[0].DisplayCopy != "" {
		t.Fatalf("expected lossless verbatim subject %q, got %+v", detailedPrompt, preserveRes.Items)
	}
	if !strings.Contains(lastSystemPrompt, "多轮语义判别提醒") || !strings.Contains(lastSystemPrompt, "preserve_input") {
		t.Fatalf("expected multi-turn intent reminder in system prompt, got:\n%s", lastSystemPrompt)
	}
	if relayHits.Load() != 1 {
		t.Fatalf("expected 1 LLM call (no regex fast-path bypass), got %d", relayHits.Load())
	}

	// 2. Workplace multi-point note + "以上是笔记内容，帮我合理分段输出图片" with locked style1:
	// MUST NOT skip AI or truncate items in applyOverrides (#243, handraw-web#644).
	notePrompt := "不敢随便辞职，也不敢彻底摆烂。\n1. 每周1次成果复盘\n2. 每天30分钟精准练工具\n3. 明确2条底线\n4. 下班前10分钟做收尾\n以上是笔记内容，帮我合理分段输出图片"
	rrNote := doReq(t, h, srv.Token, "POST", "/api/studio/chat-plan", map[string]any{
		"message":  notePrompt,
		"modelRef": "verbatimrelay:gpt-4o-mini",
		"selected": map[string]any{
			"style1": "FA-001",
			"mode":   "graphic-text",
			"ratio":  "3:4",
		},
	})
	if rrNote.Code != 200 {
		t.Fatalf("note multi chat-plan status=%d body=%s", rrNote.Code, rrNote.Body.String())
	}
	var noteRes chatPlanResponse
	if err := json.Unmarshal(rrNote.Body.Bytes(), &noteRes); err != nil {
		t.Fatal(err)
	}
	if noteRes.Kind != "multi" || noteRes.Intent != "multi" || !noteRes.DesignRequest || len(noteRes.Items) != 4 {
		t.Fatalf("expected 4 AI-segmented cards without truncation, got %+v", noteRes)
	}

	// 3. Site (cloud) mode: must NOT send local regex designRequest=true for "换位思考一下",
	// and must NOT crush multi-card site responses back into 1 card (#243).
	_ = secrets.Set(secrets.SiteToken, "hwt_test_ai_intent")
	rrSitePreserve := doReq(t, h, srv.Token, "POST", "/api/studio/chat-plan", map[string]any{
		"message": detailedPrompt,
		"history": []map[string]string{
			{"role": "user", "content": "上一轮画了一只猫"},
			{"role": "assistant", "content": "已规划上一轮"},
		},
		"selected": map[string]any{"style1": "FA-001", "mode": "graphic-text"},
	})
	if rrSitePreserve.Code != 200 {
		t.Fatalf("site preserve status=%d body=%s", rrSitePreserve.Code, rrSitePreserve.Body.String())
	}
	if _, forwarded := lastSiteReq["designRequest"]; forwarded {
		t.Fatalf("expected site request not to force designRequest via local regex, got %#v", lastSiteReq)
	}
	var sitePreserveRes chatPlanResponse
	_ = json.Unmarshal(rrSitePreserve.Body.Bytes(), &sitePreserveRes)
	if sitePreserveRes.Source != "site" || sitePreserveRes.Intent != "preserve_input" || len(sitePreserveRes.Items) != 1 || sitePreserveRes.Items[0].Subject != detailedPrompt {
		t.Fatalf("expected site preserve_input verbatim backfill, got %+v", sitePreserveRes)
	}

	rrSiteNote := doReq(t, h, srv.Token, "POST", "/api/studio/chat-plan", map[string]any{
		"message":  notePrompt,
		"selected": map[string]any{"style1": "FA-001", "mode": "graphic-text"},
	})
	if rrSiteNote.Code != 200 {
		t.Fatalf("site note multi status=%d body=%s", rrSiteNote.Code, rrSiteNote.Body.String())
	}
	var siteNoteRes chatPlanResponse
	_ = json.Unmarshal(rrSiteNote.Body.Bytes(), &siteNoteRes)
	if siteNoteRes.Source != "site" || siteNoteRes.Kind != "multi" || len(siteNoteRes.Items) != 3 {
		t.Fatalf("expected site multi-card note plan preserved intact, got %+v", siteNoteRes)
	}
	if siteHits.Load() != 2 {
		t.Fatalf("expected 2 site chat-plan calls, got %d", siteHits.Load())
	}
	_ = secrets.Delete(secrets.SiteToken)

	// 4. Explicit design request -> DesignRequest=true, LLM refines theme ONLY and system prompt forbids scene design (#234, #243).
	rrDesign := doReq(t, h, srv.Token, "POST", "/api/studio/chat-plan", map[string]any{
		"message":  "帮我细化一下主题：秋日独立咖啡馆",
		"modelRef": "verbatimrelay:gpt-4o-mini",
		"selected": map[string]any{"style1": "FA-001"},
	})
	if rrDesign.Code != 200 {
		t.Fatalf("design chat-plan status=%d body=%s", rrDesign.Code, rrDesign.Body.String())
	}
	var designRes chatPlanResponse
	if err := json.Unmarshal(rrDesign.Body.Bytes(), &designRes); err != nil {
		t.Fatal(err)
	}
	if !designRes.DesignRequest || designRes.Intent != "design" || designRes.Items[0].Subject != "秋日午后独立咖啡馆的温暖松弛感" {
		t.Fatalf("expected DesignRequest=true with AI refined theme, got %+v", designRes)
	}
	if !strings.Contains(lastSystemPrompt, "不要在提示词里设计画面") || !strings.Contains(lastSystemPrompt, "生图模型的事情") || !strings.Contains(lastSystemPrompt, "绝对不要把画风考虑进去") {
		t.Fatalf("expected system prompt to forbid visual scene design and style-biased themes, got:\n%s", lastSystemPrompt)
	}

	// 5. Offline expandTheme returns trimmed theme verbatim instead of injecting boilerplate scene layout (#234).
	srvOffline, _ := setupTestServer(t, "http://127.0.0.1:1")
	rrExpand := doReq(t, srvOffline.Handler(), srvOffline.Token, "POST", "/api/prompt/expand", map[string]any{
		"theme": "  雨后青石板小巷  ",
	})
	if rrExpand.Code != 200 {
		t.Fatalf("expand status=%d body=%s", rrExpand.Code, rrExpand.Body.String())
	}
	var expandRes struct {
		Theme  string `json:"theme"`
		Source string `json:"source"`
	}
	if err := json.Unmarshal(rrExpand.Body.Bytes(), &expandRes); err != nil {
		t.Fatal(err)
	}
	if expandRes.Theme != "雨后青石板小巷" || expandRes.Source != "local" {
		t.Fatalf("expected verbatim local fallback theme without scene boilerplate, got %+v", expandRes)
	}
}

func TestStudioChatPlanSkipColor(t *testing.T) {
	var lastSiteSelected map[string]any
	var lastRelaySystemPrompt string

	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/studio/chat-plan" {
			w.WriteHeader(404)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if sel, ok := body["selected"].(map[string]any); ok {
			lastSiteSelected = sel
		}
		// Simulate an upstream site response that still returns a color;
		// client normalization must still drop it when skipColor is set.
		_, _ = w.Write([]byte(`{
			"ok": true,
			"kind": "single",
			"reply": "已规划方案",
			"common": {
				"style1": "FA-001",
				"mode": "graphic-text",
				"ratio": "3:4",
				"colors": ["C-15"]
			},
			"items": [
				{"index":1,"title":"秋日茶馆","subject":"秋日午后的老茶馆","layout":"SC-001","ratio":"3:4"}
			]
		}`))
	}))
	defer mockSite.Close()

	mockRelay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			w.WriteHeader(404)
			return
		}
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if len(req.Messages) > 0 {
			lastRelaySystemPrompt = req.Messages[0].Content
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"intent\":\"design\",\"kind\":\"single\",\"reply\":\"已规划\",\"common\":{\"style1\":\"FA-001\",\"mode\":\"graphic-text\",\"ratio\":\"3:4\",\"colors\":[\"C-15\"]},\"items\":[{\"index\":1,\"title\":\"茶馆\",\"subject\":\"秋日茶馆\",\"ratio\":\"3:4\"}]}"}}]}`))
	}))
	defer mockRelay.Close()

	srv, _ := setupTestServer(t, mockSite.URL)
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })
	h := srv.Handler()

	// 1. Register a custom text provider and verify prompt omits color catalog & response strips colors when skipColor=true (#268).
	rrProv := doReq(t, h, srv.Token, "POST", "/api/providers", map[string]any{
		"id":      "skipcolorrelay",
		"name":    "跳过主题色测试模型",
		"kind":    "openai",
		"purpose": "text",
		"baseUrl": mockRelay.URL + "/v1",
		"apiKey":  "sk-test",
		"enabled": true,
		"models":  []map[string]any{{"id": "gpt-4o-mini", "name": "GPT-4o Mini"}},
	})
	if rrProv.Code != 200 {
		t.Fatalf("add provider failed: %d %s", rrProv.Code, rrProv.Body.String())
	}

	rrSkip := doReq(t, h, srv.Token, "POST", "/api/studio/chat-plan", map[string]any{
		"message":  "画一张秋日茶馆插画",
		"modelRef": "skipcolorrelay:gpt-4o-mini",
		"selected": map[string]any{
			"style1":       "FA-001",
			"colors":       []string{"C-15"},
			"colorEnabled": false,
			"skipColor":    true,
		},
	})
	if rrSkip.Code != 200 {
		t.Fatalf("skipColor provider chat-plan failed: %d %s", rrSkip.Code, rrSkip.Body.String())
	}
	var skipRes chatPlanResponse
	if err := json.Unmarshal(rrSkip.Body.Bytes(), &skipRes); err != nil {
		t.Fatal(err)
	}
	if len(skipRes.Common.Colors) != 0 || len(skipRes.Common.ColorNames) != 0 {
		t.Fatalf("expected empty colors when skipColor=true, got colors=%v names=%v", skipRes.Common.Colors, skipRes.Common.ColorNames)
	}
	if strings.Contains(lastRelaySystemPrompt, "可选主题色示例") {
		t.Fatalf("expected system prompt to omit color catalog when skipColor=true, got:\n%s", lastRelaySystemPrompt)
	}
	if !strings.Contains(lastRelaySystemPrompt, "主题色已关闭") {
		t.Fatalf("expected system prompt to explicitly forbid theme colors when skipColor=true, got:\n%s", lastRelaySystemPrompt)
	}

	// 2. Normal mode (colorEnabled=true) still includes color catalog and keeps returned valid colors.
	rrKeep := doReq(t, h, srv.Token, "POST", "/api/studio/chat-plan", map[string]any{
		"message":  "画一张秋日茶馆插画",
		"modelRef": "skipcolorrelay:gpt-4o-mini",
		"selected": map[string]any{
			"style1":       "FA-001",
			"colorEnabled": true,
		},
	})
	if rrKeep.Code != 200 {
		t.Fatalf("normal provider chat-plan failed: %d %s", rrKeep.Code, rrKeep.Body.String())
	}
	var keepRes chatPlanResponse
	if err := json.Unmarshal(rrKeep.Body.Bytes(), &keepRes); err != nil {
		t.Fatal(err)
	}
	if len(keepRes.Common.Colors) != 1 || keepRes.Common.Colors[0] != "C-15" {
		t.Fatalf("expected color C-15 preserved when enabled, got %+v", keepRes.Common)
	}
	if !strings.Contains(lastRelaySystemPrompt, "可选主题色示例") {
		t.Fatalf("expected system prompt to include color catalog when enabled")
	}

	// 3. Logged-in site proxy forwards skipColor=true & colorEnabled=false & empty colors, and clears returned colors.
	_ = secrets.Set(secrets.SiteToken, "hwt_test_skip_color")
	rrSite := doReq(t, h, srv.Token, "POST", "/api/studio/chat-plan", map[string]any{
		"message": "秋日茶馆手绘插画",
		"selected": map[string]any{
			"style1":       "FA-001",
			"colors":       []string{"C-15"},
			"colorEnabled": false,
		},
	})
	if rrSite.Code != 200 {
		t.Fatalf("site skipColor chat-plan failed: %d %s", rrSite.Code, rrSite.Body.String())
	}
	var siteRes chatPlanResponse
	if err := json.Unmarshal(rrSite.Body.Bytes(), &siteRes); err != nil {
		t.Fatal(err)
	}
	if len(siteRes.Common.Colors) != 0 || len(siteRes.Common.ColorNames) != 0 {
		t.Fatalf("expected site skipColor response to strip colors, got %+v", siteRes.Common)
	}
	if lastSiteSelected["skipColor"] != true || lastSiteSelected["colorEnabled"] != false {
		t.Fatalf("expected site payload to forward skipColor=true and colorEnabled=false, got %#v", lastSiteSelected)
	}
	if fwdColors, ok := lastSiteSelected["colors"].([]any); !ok || len(fwdColors) != 0 {
		t.Fatalf("expected site payload colors to be empty when skipped, got %#v", lastSiteSelected["colors"])
	}
}

func TestChatPlanContentMatchedFallbackAndCrossGroupCatalog(t *testing.T) {
	pack := &resources.Pack{
		Styles: []resources.Style{
			{Number: "FA-002", Group: "FA", NameZh: "极简手绘涂鸦", Traits: "松散黑线、极简留白"},
			{Number: "FB-011", Group: "FB", NameZh: "新国风工笔水墨", Traits: "宣纸水墨晕染、青绿山水、古典东方意境"},
			{Number: "FC-018", Group: "FC", NameZh: "科技蓝图信息架构", Traits: "清晰几何线条、蓝图网格、科技架构示意图"},
			{Number: "FD-009", Group: "FD", NameZh: "日系治愈水彩绘本", Traits: "暖色水彩、温柔治愈美食与猫"},
			{Number: "FE-005", Group: "FE", NameZh: "复古赛博霓虹海报", Traits: "高对比霓虹、赛博朋克街头夜景"},
		},
	}

	// 1. Different topics should resolve to different content-matched styles instead of always FA-002 (#295).
	inkResp := buildLocalChatPlan(pack, "古风水墨江南烟雨茶馆", chatPlanSelected{})
	techResp := buildLocalChatPlan(pack, "AI Agent 系统架构与知识图谱科普信息图", chatPlanSelected{})
	foodResp := buildLocalChatPlan(pack, "周末治愈系手冲咖啡与甜点绘本", chatPlanSelected{})

	if inkResp.Common.Style1 != "FB-011" {
		t.Fatalf("expected ink prompt to pick FB-011, got %q (%s)", inkResp.Common.Style1, inkResp.Common.Style1Name)
	}
	if techResp.Common.Style1 != "FC-018" {
		t.Fatalf("expected tech diagram prompt to pick FC-018, got %q (%s)", techResp.Common.Style1, techResp.Common.Style1Name)
	}
	if foodResp.Common.Style1 != "FD-009" {
		t.Fatalf("expected cozy cafe prompt to pick FD-009, got %q (%s)", foodResp.Common.Style1, foodResp.Common.Style1Name)
	}

	// 2. buildChatPlanMessages must expose cross-group styles with traits (not just FA-*).
	msgs := buildChatPlanMessages(pack, communityCatalogSnapshot{}, chatPlanRequest{
		Message: "AI Agent 系统架构图",
	})
	if len(msgs) == 0 {
		t.Fatal("expected non-empty chat plan messages")
	}
	sys, _ := msgs[0].Content.(string)
	for _, want := range []string{"FB-011", "FC-018", "FD-009", "FE-005", "严禁偷懒固定选列表第 1 个或 FA-002"} {
		if !strings.Contains(sys, want) {
			t.Fatalf("expected system prompt to include %q, got:\n%s", want, sys)
		}
	}

	// 3. Locked exclusive style returned when user didn't lock style1 should fall back to content-matched free style.
	snap := communityCatalogSnapshot{
		Styles: []resources.Style{
			{Number: "EX-999", Group: "EX", NameZh: "付费专属风格", Source: "exclusive", PromptHidden: true, Unlocked: false},
		},
	}
	resp := &chatPlanResponse{
		Common: chatPlanCommon{Style1: "EX-999"},
		Items:  []chatPlanItem{{Index: 1, Subject: "古风水墨山河长卷"}},
	}
	finalizeChatPlanWithOverrides(resp, pack, snap, chatPlanSelected{}, "古风水墨山河长卷")
	if resp.Common.Style1 != "FB-011" {
		t.Fatalf("expected locked EX-999 to be replaced by content-matched FB-011, got %q", resp.Common.Style1)
	}
}

func TestChatPlanXhsMultiPointLayoutGuardAndCatalog(t *testing.T) {
	pack, err := resources.Load(filepath.Join("..", "resources", "builtin"))
	if err != nil {
		t.Fatalf("resources.Load builtin failed: %v", err)
	}

	// 1. Cross-category curated layout catalog must expose SC-* and IG-* layouts instead of only SB-001..SB-024 (#460).
	msgs := buildChatPlanMessages(pack, communityCatalogSnapshot{}, chatPlanRequest{
		Message:     "冬季马拉松注意事项",
		TargetCount: 4,
	})
	if len(msgs) < 2 {
		t.Fatalf("expected system + user messages, got %d", len(msgs))
	}
	sys, _ := msgs[0].Content.(string)
	for _, want := range []string{"SC-008(", "IG-007(", "IG-003(", "SC-010("} {
		if !strings.Contains(sys, want) {
			t.Fatalf("expected XHS chat-plan system prompt layout catalog to include %q", want)
		}
	}
	userMsg, _ := msgs[len(msgs)-1].Content.(string)
	if !strings.Contains(userMsg, "严禁为多要点内容页或清单总结页分配 SC-016") {
		t.Fatalf("expected XHS user prompt to forbid SC-016 on multi-point slides, got:\n%s", userMsg)
	}

	// 2. finalizeChatPlanWithOverrides upgrades SC-016 on multi-point summary/body slides while keeping cover SC-008.
	resp := &chatPlanResponse{
		Kind:   "multi",
		Common: chatPlanCommon{Style1: "FA-002", Mode: "graphic-text", Ratio: "3:4"},
		Items: []chatPlanItem{
			{
				Index: 1, Role: "cover", Title: "封面 | 冬季马拉松注意事项",
				Subject:     "冬季马拉松注意事项：低温跑步的赛前、赛中、赛后全流程要点提示",
				DisplayCopy: "冬季马拉松 注意事项",
				Layout:      "SC-008",
			},
			{
				Index: 2, Role: "body", Title: "赛前准备",
				Subject:     "赛前准备：低温环境下要充分热身唤醒肌肉，采用分层穿衣法方便途中增减，帽子手套护住头手等末端部位，赛前少量多次补水",
				DisplayCopy: "赛前：热身到位 分层穿衣",
				Layout:      "SC-016",
			},
			{
				Index: 3, Role: "body", Title: "短句氛围页",
				Subject:     "雪山晨光里的跑者背影",
				DisplayCopy: "享受冬跑",
				Layout:      "SC-008",
			},
			{
				Index: 4, Role: "summary", Title: "赛后恢复与收藏清单",
				Subject:     "赛后恢复与收藏清单：终点尽快换下湿衣、披上保暖层，及时补充热饮与碳水，做舒缓拉伸再返程；收藏这份冬季跑马要点，冷天也能安全完赛",
				DisplayCopy: "赛后：先换干衣 再慢恢复",
				Layout:      "SC-016",
			},
		},
	}
	finalizeChatPlanWithOverrides(resp, pack, communityCatalogSnapshot{}, chatPlanSelected{}, "冬季马拉松注意事项")

	if resp.Items[0].Layout != "SC-008" {
		t.Fatalf("cover slide should keep SC-008, got %q", resp.Items[0].Layout)
	}
	if isMinimalNoListLayout(resp.Items[1].Layout) || resp.Items[1].Layout == "" {
		t.Fatalf("multi-point body slide should upgrade away from SC-016, got %q", resp.Items[1].Layout)
	}
	if resp.Items[2].Layout != "SC-008" {
		t.Fatalf("short single-scene body slide should keep SC-008, got %q", resp.Items[2].Layout)
	}
	if isMinimalNoListLayout(resp.Items[3].Layout) || resp.Items[3].Layout == "" {
		t.Fatalf("multi-point summary checklist slide should upgrade away from SC-016, got %q", resp.Items[3].Layout)
	}

	// 3. When user explicitly locks SC-016 globally, respect the user's explicit selection.
	lockedResp := &chatPlanResponse{
		Kind:   "multi",
		Common: chatPlanCommon{Style1: "FA-002", Mode: "graphic-text", Ratio: "3:4"},
		Items: []chatPlanItem{
			{Index: 1, Role: "cover", Subject: "封面", Layout: "SC-008"},
			{Index: 2, Role: "summary", Subject: "赛后恢复与收藏清单：换湿衣、披保暖层、补热饮、做拉伸，冷天安全完赛", Layout: "SC-016"},
		},
	}
	finalizeChatPlanWithOverrides(lockedResp, pack, communityCatalogSnapshot{}, chatPlanSelected{Layout: "SC-016"}, "冬季马拉松")
	if lockedResp.Items[1].Layout != "SC-016" {
		t.Fatalf("explicitly locked layout SC-016 must be preserved, got %q", lockedResp.Items[1].Layout)
	}
}

func TestChatPlanSupportsCustomTargetCountUpTo18(t *testing.T) {
	pack, err := resources.Load(filepath.Join("..", "resources", "builtin"))
	if err != nil {
		t.Fatalf("resources.Load builtin failed: %v", err)
	}
	msgs := buildChatPlanMessages(pack, communityCatalogSnapshot{}, chatPlanRequest{
		Message:     "春季轻断食一周食谱",
		TargetCount: 15,
	})
	userMsg, _ := msgs[len(msgs)-1].Content.(string)
	if !strings.Contains(userMsg, "拆分为共 15 页连贯的分镜大纲") || !strings.Contains(userMsg, "items 数组长度严格为 15") {
		t.Fatalf("expected custom TargetCount=15 in prompt, got:\n%s", userMsg)
	}
	local := buildLocalChatPlanWithCount(pack, "春季轻断食", chatPlanSelected{}, 15)
	if len(local.Items) != 15 {
		t.Fatalf("expected local fallback to produce 15 items, got %d", len(local.Items))
	}
}
