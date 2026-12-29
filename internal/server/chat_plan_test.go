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

func TestChatPlanClarifyAndAssetKitMatching(t *testing.T) {
	var capturedSystem, capturedUser string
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
		if len(req.Messages) >= 2 {
			capturedSystem = req.Messages[0].Content
			capturedUser = req.Messages[len(req.Messages)-1].Content
		}
		replyJSON := `{
			"status": "clarify",
			"seriesTitle": "你好，我是暖通老王，全预混壁挂炉选购避坑指南！",
			"reply": "我先帮你核对角色和专业术语，确认后立刻生成分镜大纲。",
			"clarify": {
				"summary": "4张全预混壁挂炉对比科普图文，包含两位出镜角色",
				"asrFixes": ["全域混 → 全预混", "壁瓜炉 → 壁挂炉"],
				"keyFacts": ["全预混热效率最高可达108%", "二级能效常规炉热效率约89%"],
				"characters": [
					{"name": "暖暖", "roleHint": "主讲博主", "importance": "lead", "defaultMode": "cast"},
					{"name": "老陈", "roleHint": "暖通工程师", "importance": "minor", "defaultMode": "reuse"},
					{"name": "业主小李", "roleHint": "提问业主", "importance": "minor", "suggestedAppearance": "30岁青年男士，短发戴黑框眼镜，穿深蓝卫衣", "defaultMode": "cast"}
				]
			},
			"common": {"style1": "FA-001", "mode": "graphic-text", "ratio": "3:4"},
			"items": []
		}`
		respBytes, _ := json.Marshal(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": replyJSON}}},
		})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(respBytes)
	}))
	defer mockRelay.Close()

	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	// Seed local AssetKit with 1 image-backed character (with alias "暖暖") and 1 text-only character ("老陈").
	srv.EnsureAssetKitsMigrated()
	srv.assetKitMu.Lock()
	_, err := srv.saveAssetKitDocUnlocked(&AssetKit{
		ID:   "kit_hvac",
		Name: "暖通专栏人物库",
		Characters: []NovelCharacter{
			{
				ID:         "char_xiaonuan",
				Name:       "小暖",
				Aliases:    []string{"暖暖"},
				Appearance: "28岁短发女博主，穿米白亚麻衬衫配卡其西裤",
				RefSpecs:   []generateItemRef{{Path: "/local/assets/xiaonuan_sheet.png", Role: "角色长相"}},
			},
			{
				ID:         "char_laochen",
				Name:       "老陈",
				Appearance: "45岁暖通高级工程师，戴银边眼镜，穿深灰工装夹克",
			},
		},
	})
	srv.assetKitMu.Unlock()
	if err != nil {
		t.Fatalf("save AssetKit failed: %v", err)
	}

	rrProv := doReq(t, h, srv.Token, "POST", "/api/providers", map[string]any{
		"id":      "clarifyrelay",
		"name":    "ClarifyRelay",
		"kind":    "openai",
		"purpose": "text",
		"baseUrl": mockRelay.URL + "/v1",
		"apiKey":  "sk-clarify",
		"enabled": true,
		"models":  []map[string]any{{"id": "gpt-4o-mini", "name": "GPT-4o Mini"}},
	})
	if rrProv.Code != 200 {
		t.Fatalf("add provider failed: %d %s", rrProv.Code, rrProv.Body.String())
	}

	rr := doReq(t, h, srv.Token, "POST", "/api/studio/chat-plan", map[string]any{
		"message":      "你好，我是暖通老王，今天讲全域混壁瓜炉怎么选，暖暖和老陈一起给业主小李拆解参数",
		"modelRef":     "clarifyrelay:gpt-4o-mini",
		"targetCount":  4,
		"allowClarify": true,
	})
	if rr.Code != 200 {
		t.Fatalf("clarify chat-plan failed: %d %s", rr.Code, rr.Body.String())
	}
	var res chatPlanResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal clarify response: %v", err)
	}
	if res.Status != "clarify" || res.Clarify == nil {
		t.Fatalf("expected status=clarify with non-nil clarify payload, got %+v", res)
	}
	if len(res.Items) != 0 {
		t.Fatalf("expected 0 items in clarify response, got %d", len(res.Items))
	}
	if strings.Contains(res.SeriesTitle, "你好") || strings.Contains(res.SeriesTitle, "我是") || len([]rune(res.SeriesTitle)) > 18 {
		t.Fatalf("expected clean seriesTitle <=18 chars without greeting, got %q", res.SeriesTitle)
	}
	if !strings.Contains(capturedSystem, "本地角色库索引") || !strings.Contains(capturedSystem, "char_xiaonuan") {
		t.Fatalf("expected AssetKit character index injected into system prompt, got:\n%s", capturedSystem)
	}
	if strings.Contains(res.Reply, "¥") || strings.Contains(res.Reply, "积分") || strings.Contains(res.Reply, "元") {
		t.Fatalf("reply must not contain price/cost text, got %q", res.Reply)
	}
	_ = capturedUser

	if len(res.Clarify.Characters) != 3 {
		t.Fatalf("expected 3 clarify characters, got %+v", res.Clarify.Characters)
	}
	c0 := res.Clarify.Characters[0]
	if c0.Matched == nil || c0.Matched.KitID != "kit_hvac" || c0.Matched.CharID != "char_xiaonuan" || !c0.Matched.HasImage || c0.Matched.RefPath != "/local/assets/xiaonuan_sheet.png" {
		t.Fatalf("expected alias 暖暖 matched deterministically to 小暖 with image, got %+v", c0.Matched)
	}
	if c0.DefaultMode != "reuse" {
		t.Fatalf("expected image-backed matched character defaultMode=reuse, got %q", c0.DefaultMode)
	}
	c1 := res.Clarify.Characters[1]
	if c1.Matched == nil || c1.Matched.CharID != "char_laochen" || c1.Matched.HasImage {
		t.Fatalf("expected 老陈 matched as text-only AssetKit character, got %+v", c1.Matched)
	}
	if c1.DefaultMode != "text" || !strings.Contains(c1.SuggestedAppearance, "银边眼镜") {
		t.Fatalf("expected text-only character defaultMode=text & appearance backfilled, got %+v", c1)
	}
	c2 := res.Clarify.Characters[2]
	if c2.Matched != nil || c2.DefaultMode != "cast" {
		t.Fatalf("expected unmatched character 业主小李 to keep cast mode and nil Matched, got %+v", c2)
	}

	// SkipClarify=true must NOT accept a clarify response (returns error when items empty).
	rrSkip := doReq(t, h, srv.Token, "POST", "/api/studio/chat-plan", map[string]any{
		"message":      "测试跳过澄清",
		"modelRef":     "clarifyrelay:gpt-4o-mini",
		"allowClarify": true,
		"skipClarify":  true,
	})
	if rrSkip.Code == 200 {
		t.Fatalf("expected skipClarify=true to reject empty-items clarify response, got 200 %s", rrSkip.Body.String())
	}
}

func TestChatPlanClarifyChoicesSecondTurnAndTextOnlyAnchors(t *testing.T) {
	var capturedUser string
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
		capturedUser = req.Messages[len(req.Messages)-1].Content
		replyJSON := `{
			"status": "ready",
			"intent": "multi",
			"kind": "multi",
			"seriesTitle": "全预混壁挂炉选购避坑",
			"reply": "已按确认的角色与事实生成 3 页分镜大纲。",
			"common": {"style1": "FA-001", "mode": "graphic-text", "ratio": "3:4"},
			"items": [
				{"index":1,"role":"cover","title":"避坑封面","subject":"暖通展厅里，小暖（短发米白衬衫）指着全预混壁挂炉讲解选购要点","displayCopy":"全预混壁挂炉避坑","characters":["小暖","路人甲"]},
				{"index":2,"role":"body","title":"核心参数","subject":"小暖与老陈（银边眼镜深灰夹克）对照结构图对比108%与89%热效率","displayCopy":"热效率核心对比","characters":["小暖","老陈"]},
				{"index":3,"role":"summary","title":"参数清单","subject":"纯信息卡片总结全预混壁挂炉选购3条核心检查项","displayCopy":"一图收藏选购清单","characters":[]}
			]
		}`
		respBytes, _ := json.Marshal(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": replyJSON}}},
		})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(respBytes)
	}))
	defer mockRelay.Close()

	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()
	_ = doReq(t, h, srv.Token, "POST", "/api/providers", map[string]any{
		"id":      "turn2relay",
		"name":    "Turn2Relay",
		"kind":    "openai",
		"purpose": "text",
		"baseUrl": mockRelay.URL + "/v1",
		"apiKey":  "sk-turn2",
		"enabled": true,
		"models":  []map[string]any{{"id": "gpt-4o-mini", "name": "GPT-4o Mini"}},
	})

	rr := doReq(t, h, srv.Token, "POST", "/api/studio/chat-plan", map[string]any{
		"message":      "你好，我是暖通老王，聊聊全预混壁挂炉",
		"modelRef":     "turn2relay:gpt-4o-mini",
		"targetCount":  3,
		"allowClarify": true,
		"clarifyChoices": map[string]any{
			"characters": []map[string]any{
				{"name": "小暖", "mode": "reuse", "kitId": "kit_hvac", "charId": "char_xiaonuan", "refPath": "/local/xiaonuan.png", "appearance": "短发米白衬衫"},
				{"name": "老陈", "mode": "text", "appearance": "银边眼镜深灰夹克"},
				{"name": "路人甲", "mode": "none"},
			},
			"keyFacts": []string{"全预混热效率最高可达108%"},
		},
	})
	if rr.Code != 200 {
		t.Fatalf("second turn chat-plan failed: %d %s", rr.Code, rr.Body.String())
	}
	var res chatPlanResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.Status != "ready" || res.Clarify != nil {
		t.Fatalf("expected status=ready and nil clarify on second turn, got %+v", res)
	}
	if !strings.Contains(capturedUser, "银边眼镜深灰夹克") || !strings.Contains(capturedUser, "全预混热效率最高可达108%") {
		t.Fatalf("expected clarifyChoices injected into prompt, got:\n%s", capturedUser)
	}
	if len(res.CharacterAnchors) != 2 {
		t.Fatalf("expected 2 active characterAnchors (reuse + text, excluding none), got %+v", res.CharacterAnchors)
	}
	if res.CharacterAnchors[0].Mode != "reuse" || res.CharacterAnchors[0].RefPath != "/local/xiaonuan.png" {
		t.Fatalf("unexpected reuse anchor: %+v", res.CharacterAnchors[0])
	}
	if res.CharacterAnchors[1].Mode != "text" || res.CharacterAnchors[1].Appearance != "银边眼镜深灰夹克" {
		t.Fatalf("unexpected text-only anchor: %+v", res.CharacterAnchors[1])
	}
	if !res.Common.DisableCoverAnchor {
		t.Fatalf("expected common.disableCoverAnchor=true when image-backed character anchor is active")
	}
	if len(res.Items[0].Characters) != 1 || res.Items[0].Characters[0] != "小暖" {
		t.Fatalf("expected excluded character 路人甲 filtered from item 0 characters, got %+v", res.Items[0].Characters)
	}
	if len(res.Items[1].Characters) != 2 || len(res.Items[2].Characters) != 0 {
		t.Fatalf("expected per-page character lists preserved, got item1=%v item2=%v", res.Items[1].Characters, res.Items[2].Characters)
	}
}

func TestChatPlanCustomRealisticMinimalStyleNonTruncationAndGuards(t *testing.T) {
	pack, err := resources.Load(filepath.Join("..", "resources", "builtin"))
	if err != nil {
		t.Fatalf("resources.Load builtin failed: %v", err)
	}
	longConstraint := "现代极简室内装修实景摄影风格，干净自然采光，高质感空间纵深，严格禁止贴纸、禁止手绘涂鸦框、无小字卡片堆积，固定低饱和水泥灰与暖原木配色体系，画面只保留极少大字标题"
	customStyle := resources.Style{
		Number:         "MY-S-099",
		NameZh:         "极简实景装修风",
		GenerationName: "极简实景装修风",
		Traits:         longConstraint,
		Source:         "mine",
		IsMine:         true,
	}
	pack.Styles = append(pack.Styles, customStyle)

	if !isRealisticOrMinimalCustomStyle(customStyle) {
		t.Fatalf("expected MY-S-099 to be detected as realistic/minimal custom style")
	}
	if isRealisticOrMinimalCustomStyle(resources.Style{Number: "FA-001", NameZh: "治愈水彩手绘", Traits: "柔和透明水彩笔触与暖黄纸纹"}) {
		t.Fatalf("ordinary watercolor style should NOT be flagged as realistic/minimal custom style")
	}

	msgs := buildChatPlanMessages(pack, communityCatalogSnapshot{}, chatPlanRequest{
		Message:     "120平极简原木风客厅装修避坑指南",
		TargetCount: 4,
		Selected:    chatPlanSelected{Style1: "MY-S-099", Mode: "graphic-text"},
	})
	sysMsg, _ := msgs[0].Content.(string)
	userMsg, _ := msgs[len(msgs)-1].Content.(string)
	// Full traits beyond 20 chars MUST reach the planner without truncation!
	if !strings.Contains(sysMsg, "严格禁止贴纸") || !strings.Contains(sysMsg, "固定低饱和水泥灰与暖原木配色体系") {
		t.Fatalf("expected full selected custom style traits (not truncated to 20 chars) in system prompt, got:\n%s", sysMsg)
	}
	if !strings.Contains(userMsg, "无小字卡片堆积") {
		t.Fatalf("expected selected custom style full constraints in user message, got:\n%s", userMsg)
	}

	// Finalizer + XHS suite defaults must set DisableCoverAnchor & SuppressMultiPointCards,
	// keep colors empty, and NOT force IG-* card layouts when layout/color are unlocked.
	resp := &chatPlanResponse{
		Kind:   "multi",
		Common: chatPlanCommon{Style1: "MY-S-099", Mode: "graphic-text", Ratio: "3:4", Colors: []string{"C-001"}},
		Items: []chatPlanItem{
			{Index: 1, Role: "cover", Title: "封面", Subject: "120平极简原木客厅全景", Layout: "SC-008"},
			{Index: 2, Role: "body", Title: "灯光要点", Subject: "1. 无主灯筒灯离墙30cm；2. 3500K暖白光；3. 避免吊顶压层高", Layout: "IG-007"},
			{Index: 3, Role: "summary", Title: "总结", Subject: "1. 瓷砖通铺；2. 隐藏踢脚线；3. 极简门套", Layout: "SC-016"},
		},
	}
	sel := chatPlanSelected{Style1: "MY-S-099", Mode: "graphic-text"}
	finalizeChatPlanWithOverrides(resp, pack, communityCatalogSnapshot{}, sel, "120平极简客厅装修")
	ensureXHSSuiteRecipeDefaults(resp, pack, sel, "120平极简客厅装修")

	if !resp.Common.DisableCoverAnchor || !resp.Common.SuppressMultiPointCards {
		t.Fatalf("expected disableCoverAnchor=true & suppressMultiPointCards=true for realistic/minimal custom style, got %+v", resp.Common)
	}
	if len(resp.Common.Colors) != 0 {
		t.Fatalf("expected no forced C-* colors when user did not lock color on minimal custom style, got %v", resp.Common.Colors)
	}
	if resp.Items[1].Layout != "" {
		t.Fatalf("expected forced IG-007 cleared on minimal custom style, got %q", resp.Items[1].Layout)
	}
	if strings.HasPrefix(resp.Items[2].Layout, "IG-") {
		t.Fatalf("expected SC-016 NOT upgraded to IG-* card when SuppressMultiPointCards is active, got %q", resp.Items[2].Layout)
	}

	// When user explicitly chooses styleCompliance="cards", allow card layouts again.
	cardsResp := &chatPlanResponse{
		Kind:   "multi",
		Common: chatPlanCommon{Style1: "MY-S-099", Mode: "graphic-text", Ratio: "3:4"},
		Items: []chatPlanItem{
			{Index: 1, Role: "cover", Title: "封面", Subject: "封面", Layout: "SC-008"},
			{Index: 2, Role: "body", Title: "要点", Subject: "1. 无主灯；2. 3500K；3. 避坑", Layout: "IG-007"},
		},
	}
	finalizeChatPlanWithContext(cardsResp, pack, communityCatalogSnapshot{}, sel, "120平极简客厅装修", chatPlanFinalizeContext{
		ClarifyChoices: &chatPlanClarifyChoices{StyleCompliance: "cards"},
	})
	if cardsResp.Common.SuppressMultiPointCards {
		t.Fatalf("expected SuppressMultiPointCards=false when user chose styleCompliance=cards")
	}
	if cardsResp.Items[1].Layout != "IG-007" {
		t.Fatalf("expected IG-007 preserved when user chose styleCompliance=cards, got %q", cardsResp.Items[1].Layout)
	}
}

func TestResolveItemInputFidelityAndXHSBatchCoverAnchorExclusion(t *testing.T) {
	if got := resolveItemInputFidelity("edit", nil, false); got != "high" {
		t.Fatalf("edit mode should resolve to high, got %q", got)
	}
	if got := resolveItemInputFidelity("single", nil, true); got != "high" {
		t.Fatalf("hasEditBase should resolve to high, got %q", got)
	}
	if got := resolveItemInputFidelity("series", []RunRefMeta{
		{Role: "首图版式与画风锚点", Source: "cover_anchor"},
		{Role: "角色长相", Source: "asset"},
	}, false); got != "high" {
		t.Fatalf("mixed character + cover anchor should resolve to high, got %q", got)
	}
	if got := resolveItemInputFidelity("series", []RunRefMeta{
		{Role: "首图版式与画风锚点", Source: "cover_anchor"},
	}, false); got != "low" {
		t.Fatalf("cover-anchor-only ref should resolve to low, got %q", got)
	}
	if got := resolveItemInputFidelity("series", []RunRefMeta{
		{Role: "画风质感", Source: "style"},
	}, false); got != "low" {
		t.Fatalf("style-only ref should resolve to low, got %q", got)
	}
	if got := resolveItemInputFidelity("single", []RunRefMeta{
		{Source: "gallery", GalleryID: "ruic-poses", ItemID: "p1"},
	}, false); got != "high" {
		t.Fatalf("gallery ref should resolve to high, got %q", got)
	}

	// Verify xhs_batch_runner skips P1 cover anchor when slide already has a character ref.
	batchWithChar := &XHSBatchDoc{
		WorkflowKind: WorkflowKindXHSBatch,
		VisualConfig: BatchVisualConfig{
			ModelRef:  "site:gpt-image-2.6",
			Ratio:     "3:4",
			IPRefMode: IPRefModeAll,
			Refs:      []string{"/tmp/ip_char.png"},
			RefSpecs:  []generateItemRef{{Path: "/tmp/ip_char.png", LocalPath: "/tmp/ip_char.png", Role: "角色长相", Label: "主角小暖"}},
		},
		Persona: PersonaProfile{IPRefMode: IPRefModeAll},
	}
	topic := BatchTopicItem{
		Topic: "测试角色与首图锚点互斥",
		PlanSlides: []BatchSlidePlan{
			{Role: "cover", Title: "P1", Theme: "封面"},
			{Role: "body", Title: "P2", Theme: "内页干货"},
		},
	}
	itemWithChar := buildSlideGenerateItem(batchWithChar, topic, 1, "/tmp/p1_cover.png")
	for _, sp := range itemWithChar.RefSpecs {
		if sp.Role == "首图版式与画风锚点" || sp.Path == "/tmp/p1_cover.png" {
			t.Fatalf("P2 with character asset ref must NOT also attach P1 cover anchor: %+v", itemWithChar.RefSpecs)
		}
	}

	batchNoChar := &XHSBatchDoc{
		WorkflowKind: WorkflowKindXHSBatch,
		VisualConfig: BatchVisualConfig{
			ModelRef: "site:gpt-image-2.6",
			Ratio:    "3:4",
		},
	}
	itemNoChar := buildSlideGenerateItem(batchNoChar, topic, 1, "/tmp/p1_cover.png")
	foundCover := false
	for _, sp := range itemNoChar.RefSpecs {
		if sp.Role == "首图版式与画风锚点" && sp.Path == "/tmp/p1_cover.png" {
			foundCover = true
		}
	}
	if !foundCover {
		t.Fatalf("P2 without character ref should still attach P1 cover anchor, got %+v", itemNoChar.RefSpecs)
	}
}

func TestCreateCastCharacterEndpoint(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	tinyB64 := makeTinyPNGB64(t)

	mockImgAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/images/generations" || r.URL.Path == "/v1/images/edits" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{{"b64_json": tinyB64}},
			})
			return
		}
		w.WriteHeader(404)
	}))
	defer mockImgAPI.Close()

	h := srv.Handler()
	_ = doReq(t, h, srv.Token, "POST", "/api/providers", map[string]any{
		"id":      "castprov",
		"name":    "CastProv",
		"kind":    "openai",
		"purpose": "image",
		"baseUrl": mockImgAPI.URL + "/v1",
		"apiKey":  "sk-cast",
		"enabled": true,
		"models":  []map[string]any{{"id": "img-1", "name": "Img 1", "kind": "image"}},
	})

	// 1. Missing name -> 400.
	rrBad := doReq(t, h, srv.Token, "POST", "/api/create/cast-character", map[string]any{
		"name":     "   ",
		"modelRef": "castprov:img-1",
	})
	if rrBad.Code != 400 {
		t.Fatalf("expected 400 for blank character name, got %d %s", rrBad.Code, rrBad.Body.String())
	}

	// 2. Valid three_view 1-character 16:9 turnaround sheet.
	rr3 := doReq(t, h, srv.Token, "POST", "/api/create/cast-character", map[string]any{
		"name":       "林晚",
		"appearance": "26岁短发职场女性，戴细金丝眼镜，穿米白风衣与深灰直筒裤",
		"style":      "FA-001",
		"modelRef":   "castprov:img-1",
		"resolution": "1k",
		"quality":    "standard",
		"view":       "three_view",
		"kitId":      "kit_default",
	})
	if rr3.Code != 200 {
		t.Fatalf("cast-character three_view failed: %d %s", rr3.Code, rr3.Body.String())
	}
	var res3 struct {
		OK       bool     `json:"ok"`
		RunID    string   `json:"runId"`
		ImageIDs []string `json:"imageIds"`
		Prompt   string   `json:"prompt"`
	}
	if err := json.Unmarshal(rr3.Body.Bytes(), &res3); err != nil {
		t.Fatal(err)
	}
	if !res3.OK || res3.RunID == "" || len(res3.ImageIDs) != 1 {
		t.Fatalf("unexpected cast-character response: %+v", res3)
	}
	if !strings.Contains(res3.Prompt, "单人角色设定三视图") || !strings.Contains(res3.Prompt, sheetRule) || !strings.Contains(res3.Prompt, "林晚") {
		t.Fatalf("expected 1-character three-view whiteSheet prompt, got:\n%s", res3.Prompt)
	}
	im3, err := srv.DB.GetImage(res3.ImageIDs[0])
	if err != nil {
		t.Fatalf("get created cast image: %v", err)
	}
	var spec3 struct {
		Ratio string `json:"ratio"`
	}
	_ = json.Unmarshal(im3.Meta, &spec3)
	if spec3.Ratio != "16:9" {
		t.Fatalf("expected cast-character job ratio=16:9, got %q", spec3.Ratio)
	}

	// 3. Valid four_view turnaround sheet includes bottom name label rule.
	rr4 := doReq(t, h, srv.Token, "POST", "/api/create/cast-character", map[string]any{
		"name":       "老陈",
		"appearance": "45岁工程师，深灰夹克",
		"modelRef":   "castprov:img-1",
		"view":       "four_view",
	})
	if rr4.Code != 200 {
		t.Fatalf("cast-character four_view failed: %d %s", rr4.Code, rr4.Body.String())
	}
	var res4 struct {
		OK     bool   `json:"ok"`
		Prompt string `json:"prompt"`
	}
	_ = json.Unmarshal(rr4.Body.Bytes(), &res4)
	if !res4.OK || !strings.Contains(res4.Prompt, "单人角色设定四视图") || !strings.Contains(res4.Prompt, "四视图署名") {
		t.Fatalf("expected four_view turnaround prompt with footer label, got:\n%s", res4.Prompt)
	}
}

func TestChatPlanClarifyPriceScrubberAndSiteFallbackCompat(t *testing.T) {
	pack, err := resources.Load(filepath.Join("..", "resources", "builtin"))
	if err != nil {
		t.Fatalf("resources.Load builtin failed: %v", err)
	}

	// 1. Deterministic price/credits scrubber strips hallucinated currency/credits while preserving domain numbers.
	rawClarify := json.RawMessage(`{
		"status": "clarify",
		"seriesTitle": "全预混壁挂炉科普",
		"reply": "先确认两位角色（每张约¥0.5 / 10积分），不扣费即可生成分镜大纲。",
		"clarify": {
			"summary": "4张全预混壁挂炉图文，单张需3元，请确认角色。",
			"keyFacts": ["全预混热效率最高可达108%（24kW）", "每张参考价格￥2.5元，色温3500K"],
			"styleConflict": {
				"styleCode": "MY-S-088",
				"styleName": "极简实景风",
				"message": "当前画风偏极简实景，切换卡片需要5积分吗？",
				"defaultMode": "cards"
			},
			"characters": [
				{"name": "小暖", "roleHint": "主讲（需2元定妆）", "suggestedAppearance": "28岁短发女博主穿米白衬衫，额外计费¥1"}
			]
		},
		"items": []
	}`)
	res, err := parseAndNormalizeChatPlanWithOptions(rawClarify, pack, chatPlanSelected{}, "provider", chatPlanParseOptions{AllowClarify: true})
	if err != nil {
		t.Fatalf("parseAndNormalizeChatPlanWithOptions failed: %v", err)
	}
	checkNoPrice := func(label, val string) {
		for _, banned := range []string{"¥", "￥", "元", "积分", "扣费"} {
			if strings.Contains(val, banned) {
				t.Fatalf("%s must not contain %q, got %q", label, banned, val)
			}
		}
	}
	checkNoPrice("reply", res.Reply)
	checkNoPrice("summary", res.Clarify.Summary)
	checkNoPrice("styleConflict.reason", res.Clarify.StyleConflict.Reason)
	checkNoPrice("char.roleHint", res.Clarify.Characters[0].RoleHint)
	checkNoPrice("char.suggestedAppearance", res.Clarify.Characters[0].SuggestedAppearance)
	if len(res.Clarify.KeyFacts) < 2 || !strings.Contains(res.Clarify.KeyFacts[0], "108%") || !strings.Contains(res.Clarify.KeyFacts[0], "24kW") || !strings.Contains(res.Clarify.KeyFacts[1], "3500K") {
		t.Fatalf("expected technical numbers preserved after scrubbing, got %+v", res.Clarify.KeyFacts)
	}
	if res.Clarify.StyleConflict.StyleID != "MY-S-088" || res.Clarify.StyleConflict.DefaultChoice != "cards" || !strings.Contains(res.Clarify.StyleConflict.Reason, "极简实景") {
		t.Fatalf("expected styleCode/message/defaultMode normalized cleanly, got %+v", res.Clarify.StyleConflict)
	}

	// 2. Site fallback normalizes handraw-web characterAnchors (assetId/imageUrl/needsCasting).
	rawSiteAnchors := json.RawMessage(`{
		"status": "ready",
		"kind": "multi",
		"reply": "已规划",
		"characterAnchors": [
			{"name": "小暖", "assetId": "ast_1", "imageUrl": "/uploads/nuan.png", "appearance": "短发衬衫"},
			{"name": "老陈", "needsCasting": true, "appearance": "深灰夹克"}
		],
		"common": {"style1": "FA-001", "mode": "graphic-text", "ratio": "3:4"},
		"items": [
			{"index": 1, "title": "P1", "subject": "小暖讲解壁挂炉", "characters": ["小暖"]},
			{"index": 2, "title": "P2", "subject": "老陈拆解热效率", "characters": ["老陈"]}
		]
	}`)
	resAnchors, err := parseAndNormalizeChatPlanWithOptions(rawSiteAnchors, pack, chatPlanSelected{}, "site", chatPlanParseOptions{})
	if err != nil {
		t.Fatalf("parse site characterAnchors failed: %v", err)
	}
	if len(resAnchors.CharacterAnchors) != 2 {
		t.Fatalf("expected 2 normalized characterAnchors, got %+v", resAnchors.CharacterAnchors)
	}
	if resAnchors.CharacterAnchors[0].Mode != "reuse" || resAnchors.CharacterAnchors[0].CharID != "ast_1" || resAnchors.CharacterAnchors[0].RefPath != "/uploads/nuan.png" {
		t.Fatalf("unexpected anchor[0]: %+v", resAnchors.CharacterAnchors[0])
	}
	if resAnchors.CharacterAnchors[1].Mode != "cast" {
		t.Fatalf("expected needsCasting=true -> mode=cast, got %+v", resAnchors.CharacterAnchors[1])
	}

	// 3. Site ChatPlan fallback forwards non-hidden style1Traits & customStyle=true for MY-S-* custom style.
	var capturedSiteSelected map[string]any
	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/ai/chat":
			w.WriteHeader(503)
		case "/api/studio/chat-plan":
			var req map[string]any
			_ = json.NewDecoder(r.Body).Decode(&req)
			capturedSiteSelected, _ = req["selected"].(map[string]any)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"status":"ready","kind":"single","reply":"ok","common":{"style1":"MY-S-088","mode":"graphic-text","ratio":"3:4"},"items":[{"index":1,"title":"客厅","subject":"现代极简原木客厅"}]}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer mockSite.Close()

	srv, _ := setupTestServer(t, mockSite.URL)
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })
	_ = secrets.Set(secrets.SiteToken, "hwt_test_site_traits")
	h := srv.Handler()
	rrStyle := doReq(t, h, srv.Token, "POST", "/api/mine/styles", map[string]any{
		"name":           "极简实景建筑风",
		"nameZh":         "极简实景建筑风",
		"generationName": "极简实景建筑风",
		"traits":         "极简现代室内实景摄影，禁止贴纸，无小字卡片，固定原木与水泥灰配色",
	})
	if rrStyle.Code != 200 {
		t.Fatalf("create custom style failed: %d %s", rrStyle.Code, rrStyle.Body.String())
	}
	var createdStyle struct {
		Style struct {
			Number string `json:"number"`
		} `json:"style"`
	}
	_ = json.Unmarshal(rrStyle.Body.Bytes(), &createdStyle)
	if createdStyle.Style.Number == "" {
		t.Fatalf("expected non-empty custom style number, got %s", rrStyle.Body.String())
	}
	rr := doReq(t, h, srv.Token, "POST", "/api/studio/chat-plan", map[string]any{
		"message":      "客厅装修方案",
		"allowClarify": true,
		"selected":     map[string]any{"style1": createdStyle.Style.Number, "mode": "graphic-text"},
	})
	if rr.Code != 200 {
		t.Fatalf("site fallback chat-plan failed: %d %s", rr.Code, rr.Body.String())
	}
	traitsVal, _ := capturedSiteSelected["style1Traits"].(string)
	isCustomVal, _ := capturedSiteSelected["customStyle"].(bool)
	if !strings.Contains(traitsVal, "禁止贴纸") || !isCustomVal {
		t.Fatalf("expected style1Traits & customStyle=true forwarded to site ChatPlan, got %#v", capturedSiteSelected)
	}
}

func TestChatPlanLongNarrativeForcesClarifyInsteadOfSinglePreserveInput(t *testing.T) {
	novel := "云华大学是雷江市大学城之中，在全国范围之内属于二流高校的大学。\n" +
		"云华大学一间的男生宿舍之中，岳重整理了一下衣物，对着镜子整理着自己的着装。\n" +
		"“蝼蚁般的凡人们，我是神！现在，倒计时开始！”一个莫名的声音出现在岳重的脑海之中。\n" +
		"岳重盯着手中凭空出现的新手木棒，一个箭步上前反锁宿舍房门，拿着望远镜看向窗外，发现大道上出现了撕咬女生的丧尸。\n" +
		"同班同学徐铮化作丧尸撞破木门，岳重一棍砍翻徐铮，爆出三级技能书《召唤特种骷髅》，召唤出浑身黑雾、双目灵魂魔火的人形骷髅白骨，手持白骨之斧劈开木桌迎战冲入宿舍的四头丧尸。"

	if !looksLikeLongNarrativeOrArticle(novel) {
		t.Fatalf("expected long multi-paragraph novel excerpt to be detected as long narrative")
	}
	if looksLikeLongNarrativeOrArticle("一只晒太阳的橘猫") {
		t.Fatalf("short single-image theme must NOT trigger long narrative guard")
	}
	if looksLikeLongNarrativeOrArticle("【画面：暖光咖啡馆里的少女】【文字：周末慢时光】【留白：顶部留白40%】" + strings.Repeat("细节描述补充说明。", 30)) {
		t.Fatalf("explicitly structured single-image prompt must NOT trigger long narrative guard")
	}

	// Simulate an LLM that wrongly returns preserve_input/single on call 1,
	// then returns structured clarify on the forced clarify-only retry (call 2).
	callCount := 0
	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/ai/chat" {
			w.WriteHeader(404)
			return
		}
		callCount++
		w.Header().Set("Content-Type", "application/json")
		if callCount == 1 {
			// Stubborn model ignores Rule 0 and outputs single preserve_input.
			_, _ = w.Write([]byte(`{"ok":true,"content":"{\"status\":\"ready\",\"intent\":\"preserve_input\",\"kind\":\"single\",\"reply\":\"已保留原稿\",\"common\":{\"style1\":\"FG-023\",\"mode\":\"graphic-text\",\"ratio\":\"3:4\"},\"items\":[{\"index\":1,\"title\":\"宿舍丧尸爆发\",\"subject\":\"原稿\"}]}"}`))
			return
		}
		// Forced clarify-only retry returns characters + outputPlan!
		_, _ = w.Write([]byte(`{"ok":true,"content":"{\"status\":\"clarify\",\"seriesTitle\":\"末世神魔宿舍求生\",\"reply\":\"这段小说包含多名核心角色和多幕战斗剧情，先确认一下拆页方式与角色安排。\",\"clarify\":{\"summary\":\"云华大学宿舍丧尸爆发，岳重击杀丧尸徐铮并召唤特种骷髅白骨迎战。\",\"outputPlan\":{\"defaultMode\":\"multi\",\"defaultCount\":6,\"multiLabel\":\"拆成多页连载分镜（推荐）\",\"singleLabel\":\"只画 1 张核心名场面\",\"counts\":[4,6,8]},\"characters\":[{\"name\":\"岳重\",\"roleHint\":\"主角\",\"importance\":\"lead\",\"suggestedAppearance\":\"20岁中国男大学生，短黑发，坚毅神情，穿深色休闲夹克与牛仔裤，手持一米长粗糙木棒\",\"defaultMode\":\"cast\"},{\"name\":\"白骨（特种骷髅）\",\"roleHint\":\"召唤物\",\"importance\":\"lead\",\"suggestedAppearance\":\"人形骷髅战士，骨架缠绕黑色死气雾气，眼眶燃烧幽蓝灵魂魔火，手持一米二白骨巨斧\",\"defaultMode\":\"cast\"},{\"name\":\"徐铮\",\"roleHint\":\"配角/丧尸\",\"importance\":\"minor\",\"suggestedAppearance\":\"短发体格健壮的足球队男生丧尸，双眼翻白，穿沾血运动衫\",\"defaultMode\":\"text\"}]},\"common\":{\"style1\":\"FG-023\",\"mode\":\"graphic-text\",\"ratio\":\"3:4\",\"colors\":[]},\"items\":[]}"}`))
	}))
	defer mockSite.Close()

	srv, _ := setupTestServer(t, mockSite.URL)
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })
	_ = secrets.Set(secrets.SiteToken, "hwt_test_long_novel")
	h := srv.Handler()

	rr := doReq(t, h, srv.Token, "POST", "/api/studio/chat-plan", map[string]any{
		"message":      novel,
		"allowClarify": true,
		"selected":     map[string]any{"style1": "FG-023", "mode": "graphic-text"},
	})
	if rr.Code != 200 {
		t.Fatalf("chat-plan failed: %d %s", rr.Code, rr.Body.String())
	}
	var resp chatPlanResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if resp.Status != "clarify" || resp.Clarify == nil {
		t.Fatalf("expected forced status=clarify on long novel, got status=%q items=%d", resp.Status, len(resp.Items))
	}
	if callCount != 2 {
		t.Fatalf("expected 2 AI calls (initial + forced clarify retry), got %d", callCount)
	}
	if resp.Clarify.OutputPlan == nil || resp.Clarify.OutputPlan.DefaultMode != "multi" || resp.Clarify.OutputPlan.DefaultCount != 6 {
		t.Fatalf("expected outputPlan multi/6, got %#v", resp.Clarify.OutputPlan)
	}
	if len(resp.Clarify.Characters) != 3 || resp.Clarify.Characters[0].Name != "岳重" {
		t.Fatalf("expected 3 extracted characters starting with 岳重, got %#v", resp.Clarify.Characters)
	}

	// Verify 2600+ char novel dynamically upgrades stingy [4,6,8] counts to [12,16,20,24].
	longNovel := strings.Repeat(novel, 12)
	def2600, counts2600 := suggestPageCountsForText(longNovel)
	if def2600 < 16 || len(counts2600) == 0 || counts2600[len(counts2600)-1] < 24 {
		t.Fatalf("expected >=16 default and up to 24 counts for 2600+ char novel, got def=%d counts=%v", def2600, counts2600)
	}
	clStingy := &chatPlanClarify{
		Summary:    "长篇小说",
		OutputPlan: &chatPlanClarifyOutputPlan{DefaultMode: "multi", DefaultCount: 6, Counts: []int{4, 6, 8}},
	}
	enrichClarifyPayload(clStingy, chatPlanParseOptions{OrigMsg: longNovel}, chatPlanSelected{})
	if clStingy.OutputPlan.DefaultCount < 16 || clStingy.OutputPlan.Counts[len(clStingy.OutputPlan.Counts)-1] < 24 {
		t.Fatalf("expected stingy [4,6,8] upgraded for 2600-char novel, got %#v", clStingy.OutputPlan)
	}

	// Verify story/novel Round-2 planning marks storyMode=true, starts P1 on body (no cover),
	// instructs rich narration+dialogue in displayCopy, and avoids IG-* / SC-001 dry-goods cards.
	if !looksLikeNarrativeStory(novel) {
		t.Fatalf("expected novel excerpt to be detected as narrative story")
	}
	if looksLikeNarrativeStory("壁挂炉选购避坑指南：1. 看型号带Q 2. 看最低热输出 3. 签合同核对参数") {
		t.Fatalf("dry-goods listicle must NOT be misclassified as narrative story")
	}
	pack, err := srv.pack()
	if err != nil {
		t.Fatalf("load pack: %v", err)
	}
	storyMsgs := buildChatPlanMessagesWithAssets(pack, communityCatalogSnapshot{}, chatPlanRequest{
		Message:     novel,
		TargetCount: 16,
		ClarifyChoices: &chatPlanClarifyChoices{
			OutputMode:  "multi",
			TargetCount: 16,
		},
	}, nil)
	lastUser, _ := storyMsgs[len(storyMsgs)-1].Content.(string)
	if !strings.Contains(lastUser, "旁白：") || !strings.Contains(lastUser, "对白：") {
		t.Fatalf("expected story multi-page prompt to require narration+dialogue in displayCopy, got:\n%s", lastUser)
	}
	if strings.Contains(lastUser, "小红书成套图文模式") {
		t.Fatalf("story multi-page prompt must NOT use XHS dry-goods listicle template")
	}
	storyResp := &chatPlanResponse{
		Kind:   "multi",
		Common: chatPlanCommon{Style1: "FG-023", Mode: "graphic-text", Ratio: "3:4"},
		Items: []chatPlanItem{
			{Index: 1, Role: "cover", Title: "第一幕", Subject: "岳重在宿舍手持新手木棒", DisplayCopy: "旁白：神魔倒计时结束。\n岳重：“这是怎么回事？”", Layout: "SC-001"},
			{Index: 2, Role: "body", Title: "第二幕", Subject: "白骨手持白骨之斧迎战丧尸", DisplayCopy: "旁白：特种骷髅现身。\n岳重：“白骨，干掉它们！”", Layout: "IG-007"},
		},
	}
	finalizeChatPlanWithContext(storyResp, pack, communityCatalogSnapshot{}, chatPlanSelected{}, novel, chatPlanFinalizeContext{})
	ensureXHSSuiteRecipeDefaults(storyResp, pack, chatPlanSelected{}, novel)
	if !storyResp.Common.StoryMode {
		t.Fatalf("expected Common.StoryMode=true for multi-page novel")
	}
	if storyResp.Items[0].Role != "body" {
		t.Fatalf("story P1 must be role=body (no cover poster), got %q", storyResp.Items[0].Role)
	}
	if storyResp.Items[0].Layout == "SC-001" || strings.HasPrefix(storyResp.Items[1].Layout, "IG-") {
		t.Fatalf("story slides must not keep SC-001 or IG-* layouts, got P1=%q P2=%q", storyResp.Items[0].Layout, storyResp.Items[1].Layout)
	}
}

func TestChatPlanMidnightThirteenRegressionWithFI030(t *testing.T) {
	pack, err := resources.Load(filepath.Join("..", "resources", "builtin"))
	if err != nil {
		t.Fatalf("resources.Load builtin failed: %v", err)
	}

	script := "《午夜十三响：我爹的葬礼上，活人替死人收尸》\n" +
		"【第1集：黄金3秒开场，死人来电】\n" +
		"灵堂里一片死寂，陈默正准备上香，兜里的手机突然“叮铃铃——”疯响起来。\n" +
		"屏幕亮着，来电显示赫然是“爸爸”。\n" +
		"陈默惊恐地按下接听，听筒里传来一阵急促的喘息声，接着是父亲颤抖的声音：“别信警察，我不是自杀……”\n" +
		"话音未落，一阵凄厉的惨叫划破听筒，电话“嘟——嘟——”挂断了。\n" +
		"陈默猛地冲到棺材前，一把掀开白布，死死盯着父亲攥紧的左手。"

	if !looksLikeNarrativeStory(script) {
		t.Fatalf("expected real regression script to be detected by looksLikeNarrativeStory")
	}
	if !looksLikeLongNarrativeOrArticle(script) {
		t.Fatalf("expected real regression script to be detected by looksLikeLongNarrativeOrArticle")
	}

	fi030 := resources.Style{
		Number:         "FI-030",
		NameZh:         "冷绿低饱和精密电影感",
		GenerationName: "David Fincher Desaturated Moody Green-Toned Precision Thriller Cinema",
		GroupZh:        "写实摄影与视觉大片",
		Group:          "FI 写实摄影与视觉大片 / Realistic, Photography & Cinematic Styles",
		Source:         "exclusive",
		PromptHidden:   true,
	}
	if isRealisticOrMinimalCustomStyle(fi030) {
		t.Fatalf("official/exclusive cinematic style FI-030 must NOT false-positive as minimal/no-text custom style")
	}
	if builtinFI030, ok := pack.Style("FI-030"); ok && isRealisticOrMinimalCustomStyle(builtinFI030) {
		t.Fatalf("builtin FI-030 must NOT false-positive as minimal/no-text custom style")
	}

	snap := communityCatalogSnapshot{Styles: []resources.Style{fi030}}
	sel := chatPlanSelected{Style1: "FI-030", Mode: "graphic-text", Ratio: "3:4"}

	// Planner prompt must use story/comic instructions with SB-* layouts (NOT XHS dry-goods / empty layout).
	msgs := buildChatPlanMessagesWithAssets(pack, snap, chatPlanRequest{
		Message:     script,
		TargetCount: 8,
		Selected:    sel,
		ClarifyChoices: &chatPlanClarifyChoices{
			OutputMode:  "multi",
			TargetCount: 8,
			Characters: []chatPlanCharacterChoice{
				{Name: "陈默", Mode: "cast", Appearance: "26岁青年，黑西装白衬衫，神色惊恐"},
				{Name: "父亲", Mode: "cast", Appearance: "55岁中年男子，灰色中山装"},
			},
		},
	}, nil)
	sysMsg, _ := msgs[0].Content.(string)
	userMsg, _ := msgs[len(msgs)-1].Content.(string)
	if strings.Contains(sysMsg, "自定义实景/极简画风保护") {
		t.Fatalf("FI-030 in story mode must NOT emit custom minimal style suppression rule")
	}
	if !strings.Contains(sysMsg, "SB-006(") {
		t.Fatalf("story mode layout catalog must surface SB-* storyboard layouts")
	}
	if !strings.Contains(userMsg, "旁白：") || !strings.Contains(userMsg, "对白：") || !strings.Contains(userMsg, "SB-006") {
		t.Fatalf("expected story prompt with narration/dialogue & SB-* layouts, got:\n%s", userMsg)
	}
	if strings.Contains(userMsg, "小红书成套图文模式") || strings.Contains(userMsg, `items[].layout 留空 ""`) {
		t.Fatalf("story prompt with FI-030 must NOT use XHS dry-goods mode or empty layout guidance, got:\n%s", userMsg)
	}

	// Finalize + recipe defaults on an 8-page response whose upstream layouts were empty / SC-001 / SC-005 / IG-007.
	resp := &chatPlanResponse{
		Kind:   "multi",
		Common: chatPlanCommon{Style1: "FI-030", Mode: "graphic-text", Ratio: "3:4"},
		Items: []chatPlanItem{
			{Index: 1, Role: "cover", Title: "死人来电", Subject: "深夜灵堂白烛摇曳，陈默手持震动手机脸色惨白", DisplayCopy: "旁白：葬礼灵堂骤然死寂。\n陈默：“爸？来电显示竟然是爸爸！”", Layout: ""},
			{Index: 2, Role: "body", Title: "颤抖警告", Subject: "陈默按下接听紧贴耳边，冷绿灯光照出额头冷汗", DisplayCopy: "旁白：听筒里传来急促喘息。\n父亲：“别信警察，我不是自杀……”", Layout: "SC-001"},
			{Index: 3, Role: "body", Title: "凄厉惨叫", Subject: "手机屏幕瞬间变黑，听筒传来忙音，陈默瞳孔骤缩", DisplayCopy: "旁白：凄厉惨叫后电话挂断。\n陈默：“爸！你在哪？！”", Layout: "SC-005"},
			{Index: 4, Role: "body", Title: "掀开白布", Subject: "陈默猛地冲到棺木前一把掀开白布", DisplayCopy: "旁白：他冲向灵堂正中的棺木。\n陈默：“不可能……你刚才明明说话了！”", Layout: "IG-007"},
			{Index: 5, Role: "body", Title: "死死攥拳", Subject: "陈默盯着父亲青灰僵硬的左手死死攥成拳头", DisplayCopy: "旁白：死者左手反常地死死攥紧。\n陈默：“手里藏着什么？”", Layout: ""},
			{Index: 6, Role: "body", Title: "血迹钥匙", Subject: "陈默掰开手指，掌心露出沾着黑血的黄铜钥匙和湿纸条", DisplayCopy: "旁白：掌心里没有遗书，只有钥匙与纸条。\n陈默：“老陆钟表行……”", Layout: "SC-025"},
			{Index: 7, Role: "body", Title: "血字警告", Subject: "湿纸条上歪斜血字在冷光下刺目显现", DisplayCopy: "旁白：纸条上是父亲最后的求救。\n纸条：“十二点前，去老陆钟表行！”", Layout: ""},
			{Index: 8, Role: "summary", Title: "第十三响", Subject: "灵堂挂钟逼近午夜十二点，门外寒风猛推木门", DisplayCopy: "旁白：挂钟秒针逼近十二点。\n陈默：“第十三声到底是什么？”", Layout: ""},
		},
	}
	finalizeChatPlanWithContext(resp, pack, snap, sel, script, chatPlanFinalizeContext{})
	ensureXHSSuiteRecipeDefaults(resp, pack, sel, script)

	if !resp.Common.StoryMode {
		t.Fatalf("expected StoryMode=true for Midnight Thirteen script")
	}
	if resp.Common.SuppressMultiPointCards {
		t.Fatalf("expected SuppressMultiPointCards=false for FI-030 story mode")
	}
	for i, it := range resp.Items {
		if it.Role != "body" {
			t.Fatalf("page %d must have role=body (no cover poster page), got %q", i+1, it.Role)
		}
		if !strings.HasPrefix(it.Layout, "SB-") {
			t.Fatalf("page %d must be assigned an SB-* storyboard layout (not empty/SC-001/SC-005/IG-*), got %q", i+1, it.Layout)
		}
	}

	// Even when a custom MY-S-* minimal/realistic style is used in StoryMode, SuppressMultiPointCards
	// must NOT suppress SB-* layouts (#980).
	customMinimal := resources.Style{
		Number: "MY-S-777",
		NameZh: "极简实景电影风",
		Traits: "极简实景摄影，无贴纸，无小字",
		Source: "mine",
		IsMine: true,
	}
	if !isRealisticOrMinimalCustomStyle(customMinimal) {
		t.Fatalf("custom MY-S-777 minimal/realistic style should match isRealisticOrMinimalCustomStyle")
	}
	customSnap := communityCatalogSnapshot{Styles: []resources.Style{customMinimal}}
	customSel := chatPlanSelected{Style1: "MY-S-777", Mode: "graphic-text", Ratio: "3:4"}
	customStoryResp := &chatPlanResponse{
		Kind:   "multi",
		Common: chatPlanCommon{Style1: "MY-S-777", Mode: "graphic-text", Ratio: "3:4"},
		Items: []chatPlanItem{
			{Index: 1, Role: "cover", Title: "第一幕", Subject: "陈默在灵堂接起死人来电", DisplayCopy: "旁白：手机疯响。\n陈默：“爸？”", Layout: ""},
			{Index: 2, Role: "body", Title: "第二幕", Subject: "陈默冲到棺材前掀开白布", DisplayCopy: "旁白：左手死死攥紧。\n陈默：“这是什么？”", Layout: "SC-005"},
		},
	}
	finalizeChatPlanWithContext(customStoryResp, pack, customSnap, customSel, script, chatPlanFinalizeContext{})
	ensureXHSSuiteRecipeDefaults(customStoryResp, pack, customSel, script)
	if !customStoryResp.Common.StoryMode || customStoryResp.Common.SuppressMultiPointCards {
		t.Fatalf("StoryMode must never set SuppressMultiPointCards=true, got %+v", customStoryResp.Common)
	}
	for i, it := range customStoryResp.Items {
		if !strings.HasPrefix(it.Layout, "SB-") {
			t.Fatalf("custom minimal style in StoryMode page %d must still get SB-* layout, got %q", i+1, it.Layout)
		}
	}
}

func TestChatPlanScriptFormatsRecognitionAndNonCollapse(t *testing.T) {
	promoScript := "【第1集】深夜钟表行\n" +
		"【画面】暴雨夜，老陆钟表行橱窗泛着冷绿微光，陈默推门而入，雨水顺着黑色风衣滴落。\n" +
		"【旁白】离午夜十二点只剩最后十分钟，他手里紧攥着那把沾血的黄铜钥匙。\n" +
		"【对白】陈默：“老陆，我爸临死前让我来找你！”\n" +
		"【音效】咔嚓——墙上十三座老座钟同时停摆。"

	multiVisualScript := "【画面】镜1：深夜灵堂，陈默低头盯着震动的手机屏幕，呼吸骤停。\n" +
		"【画面】镜2：他猛地冲到棺木前掀开白布，冷光照出父亲青灰色的左手。\n" +
		"【画面】镜3：掌心滚出一把沾满黑血的黄铜钥匙和折成方块的湿纸条。"

	scriptMD := "## 场1 灵堂 内 夜\n" +
		"**陈默**：谁在外面敲门？\n" +
		"[VO] 灵堂里的白烛无风自灭，空气瞬间降至冰点。\n" +
		"**父亲**：别信警察，去老陆钟表行。\n" +
		"[SFX] 叮铃铃——电话铃声再度刺破死寂。"

	scriptTriangle := "1-1 灵堂 内 夜\n" +
		"△ 灵堂空无一人，惨白灯光下棺木静静停放，陈默缓缓走近。\n" +
		"陈默：爸，你到底留下了什么？\n" +
		"△ 手机骤然震动，屏幕上亮起刺眼的两个字。"

	dialogueOnly := "林遥：门锁明显被人撬过。\n周沉：别开灯，退到我身后。\n林遥：里面有呼吸声！"

	bookTitleQuotes := "《深夜钟表行》的故事发生在暴雨夜，老陆低头擦着怀表，听见门轴发出一声轻响：“十二点还没到，客人来早了。”"

	for name, sample := range map[string]string{
		"promo_script":       promoScript,
		"multi_visual_block": multiVisualScript,
		"script_md":          scriptMD,
		"script_triangle":    scriptTriangle,
		"dialogue_only":      dialogueOnly,
		"book_title_quotes":  bookTitleQuotes,
	} {
		if !looksLikeNarrativeStory(sample) {
			t.Fatalf("%s must be recognized by looksLikeNarrativeStory", name)
		}
	}
	for name, sample := range map[string]string{
		"promo_script":       promoScript,
		"multi_visual_block": multiVisualScript,
		"script_md":          scriptMD,
		"script_triangle":    scriptTriangle,
	} {
		if !looksLikeLongNarrativeOrArticle(sample) {
			t.Fatalf("%s must NOT be treated as single-image prompt by looksLikeLongNarrativeOrArticle", name)
		}
	}

	// Knowledge / dry-goods / single-image prompts must stay false.
	dryGoodsCases := map[string]string{
		"xhs_tips":            "冬季马拉松注意事项：1. 赛前充分热身，采用分层穿衣法；2. 赛中每5公里补水，防止失温；3. 赛后第一时间披上保温毯，更换干爽衣物。记住“宁冷勿捂”口诀，收藏这篇攻略不踩坑！",
		"book_review_list":    "推荐一本好书《深度工作》，作者提到“深度工作是稀缺能力”。以下是3个实操技巧：\n1. 每天留出90分钟无打扰时段\n2. 关闭手机非必要通知\n3. 用清单记录每日完成事项",
		"age_range_guide":     "1-3 岁宝宝辅食避坑指南：\n1. 不要过早加盐加糖\n2. 每次只引入一种新食材观察过敏\n3. 保证每日优质蛋白与铁元素摄入",
		"single_image_prompt": "【画面：暖光咖啡馆里的少女手捧拿铁望向窗外细雨】【文字：周末慢时光】【留白：顶部留白40%用于排版】",
	}
	for name, sample := range dryGoodsCases {
		if looksLikeNarrativeStory(sample) {
			t.Fatalf("non-story case %s must NOT trigger looksLikeNarrativeStory", name)
		}
	}
	if looksLikeLongNarrativeOrArticle(dryGoodsCases["single_image_prompt"] + strings.Repeat("细节描述补充。", 25)) {
		t.Fatalf("single-image power-user prompt must still return false from looksLikeLongNarrativeOrArticle")
	}

	// End-to-end HTTP test: pasted promo_script with 【画面】 must NOT collapse via preserve_input and wipe DisplayCopy.
	mockRelay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			w.WriteHeader(404)
			return
		}
		replyJSON := `{
			"status": "ready",
			"intent": "preserve_input",
			"kind": "single",
			"reply": "已按单页分镜整理",
			"common": {"style1": "FI-030", "mode": "graphic-text", "ratio": "3:4"},
			"items": [{
				"index": 1,
				"title": "暴雨钟表行",
				"subject": "暴雨夜老陆钟表行冷绿灯光下，陈默身穿湿透黑风衣推门而入，紧攥沾血黄铜钥匙",
				"displayCopy": "旁白：离午夜十二点只剩最后十分钟。\n陈默：“老陆，我爸临死前让我来找你！”",
				"layout": ""
			}]
		}`
		respBytes, _ := json.Marshal(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": replyJSON}}},
		})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(respBytes)
	}))
	defer mockRelay.Close()

	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	builtinPack, err := resources.Load(filepath.Join("..", "resources", "builtin"))
	if err != nil {
		t.Fatalf("resources.Load builtin failed: %v", err)
	}
	prevPack := resources.Current()
	resources.SetCurrent(builtinPack)
	t.Cleanup(func() { resources.SetCurrent(prevPack) })
	h := srv.Handler()
	_ = doReq(t, h, srv.Token, "POST", "/api/providers", map[string]any{
		"id":      "scriptrelay",
		"name":    "ScriptRelay",
		"kind":    "openai",
		"purpose": "text",
		"baseUrl": mockRelay.URL + "/v1",
		"apiKey":  "sk-script",
		"enabled": true,
		"models":  []map[string]any{{"id": "gpt-4o-mini", "name": "GPT-4o Mini"}},
	})

	// When allowClarify=false, preserve_input must NOT overwrite Subject or wipe DisplayCopy,
	// and single-page story still gets StoryMode=true and an SB-* layout.
	rrNoClarify := doReq(t, h, srv.Token, "POST", "/api/studio/chat-plan", map[string]any{
		"message":      promoScript,
		"modelRef":     "scriptrelay:gpt-4o-mini",
		"allowClarify": false,
		"selected":     map[string]any{"style1": "FI-030", "mode": "graphic-text", "ratio": "3:4"},
	})
	if rrNoClarify.Code != 200 {
		t.Fatalf("promoScript chat-plan failed: %d %s", rrNoClarify.Code, rrNoClarify.Body.String())
	}
	var noClarifyRes chatPlanResponse
	if err := json.Unmarshal(rrNoClarify.Body.Bytes(), &noClarifyRes); err != nil {
		t.Fatal(err)
	}
	if noClarifyRes.Intent == "preserve_input" {
		t.Fatalf("promoScript must NOT collapse to preserve_input, got %+v", noClarifyRes)
	}
	if !noClarifyRes.Common.StoryMode || noClarifyRes.Common.SuppressMultiPointCards {
		t.Fatalf("expected StoryMode=true and SuppressMultiPointCards=false, got %+v", noClarifyRes.Common)
	}
	if len(noClarifyRes.Items) != 1 || !strings.Contains(noClarifyRes.Items[0].DisplayCopy, "旁白：") {
		t.Fatalf("expected DisplayCopy preserved on single-page script, got %+v", noClarifyRes.Items)
	}
	if !strings.HasPrefix(noClarifyRes.Items[0].Layout, "SB-") {
		t.Fatalf("expected single-page story to receive SB-* layout, got %q", noClarifyRes.Items[0].Layout)
	}
}

func TestChatPlanPlannerAutoPureDoesNotWipeDisplayCopyWithoutExplicitNoText(t *testing.T) {
	pack, err := resources.Load(filepath.Join("..", "resources", "builtin"))
	if err != nil {
		t.Fatalf("resources.Load builtin failed: %v", err)
	}

	script := "【第1集】灵堂来电\n【画面】深夜灵堂，陈默紧握手机。\n【对白】陈默：“爸，你不是已经……”"
	rawLLMPure := json.RawMessage(`{
		"status": "ready",
		"intent": "multi",
		"kind": "multi",
		"reply": "已规划 2 页分镜",
		"common": {"style1": "FI-030", "mode": "pure-image", "ratio": "3:4"},
		"items": [
			{"index": 1, "title": "死人来电", "subject": "深夜灵堂陈默惊恐接听手机", "displayCopy": "旁白：葬礼灵堂手机骤响。\n陈默：“爸？来电显示是爸爸！”", "layout": "SB-006"},
			{"index": 2, "title": "掀开白布", "subject": "陈默冲向棺木掀开白布", "displayCopy": "旁白：听筒里传来惨叫。\n父亲：“别信警察，我不是自杀！”", "layout": "SB-003"}
		]
	}`)

	selGraphic := chatPlanSelected{Style1: "FI-030", Mode: "graphic-text", Ratio: "3:4"}
	resp, err := parseAndNormalizeChatPlanWithOptions(rawLLMPure, pack, selGraphic, "provider", chatPlanParseOptions{
		OrigMsg: script,
	})
	if err != nil {
		t.Fatalf("parseAndNormalizeChatPlanWithOptions failed: %v", err)
	}
	if resp.Common.Mode != "graphic-text" || resp.Common.ModeOverride {
		t.Fatalf("plannerAutoPure must NOT override graphic-text without explicitNoText, got mode=%q override=%v", resp.Common.Mode, resp.Common.ModeOverride)
	}
	for i, it := range resp.Items {
		if strings.TrimSpace(it.DisplayCopy) == "" {
			t.Fatalf("page %d DisplayCopy must NOT be wiped when explicitNoText is false", i+1)
		}
		if !strings.HasPrefix(it.Layout, "SB-") {
			t.Fatalf("page %d expected SB-* layout preserved, got %q", i+1, it.Layout)
		}
	}

	// Non-story graphic-text request must also resist unprompted LLM pure-image mode.
	rawNonStoryPure := json.RawMessage(`{
		"status": "ready",
		"intent": "design",
		"kind": "single",
		"reply": "已规划单图",
		"common": {"style1": "FA-002", "mode": "pure-image", "ratio": "3:4"},
		"items": [
			{"index": 1, "title": "早安咖啡", "subject": "清晨窗边手冲咖啡与可颂", "displayCopy": "早安慢时光", "layout": "SC-008"}
		]
	}`)
	resp2, err := parseAndNormalizeChatPlanWithOptions(rawNonStoryPure, pack, chatPlanSelected{Style1: "FA-002", Mode: "graphic-text"}, "provider", chatPlanParseOptions{
		OrigMsg: "画一张清晨手冲咖啡图文卡",
	})
	if err != nil {
		t.Fatalf("parse non-story pure failed: %v", err)
	}
	if resp2.Common.Mode != "graphic-text" || resp2.Common.ModeOverride {
		t.Fatalf("non-story graphic-text must NOT be overridden to pure-image without explicit no-text, got mode=%q override=%v", resp2.Common.Mode, resp2.Common.ModeOverride)
	}
	if resp2.Items[0].DisplayCopy != "早安慢时光" {
		t.Fatalf("expected non-story DisplayCopy preserved, got %q", resp2.Items[0].DisplayCopy)
	}
}

func TestChatPlanStoryModeForcedByMultiCharCastingSinglePageAndSiteFallback(t *testing.T) {
	pack, err := resources.Load(filepath.Join("..", "resources", "builtin"))
	if err != nil {
		t.Fatalf("resources.Load builtin failed: %v", err)
	}

	// 1. Multi-character casting (2+ cast characters) forces StoryMode=true even on a brief prompt.
	shortPrompt := "陈默和老陆在深夜钟表行见面"
	respCast := &chatPlanResponse{
		Kind:   "multi",
		Common: chatPlanCommon{Style1: "FI-030", Mode: "graphic-text", Ratio: "3:4"},
		Items: []chatPlanItem{
			{Index: 1, Role: "cover", Title: "进门", Subject: "陈默推开老陆钟表行木门", DisplayCopy: "旁白：雨夜钟表行。\n陈默：“老陆，开门！”", Layout: ""},
			{Index: 2, Role: "body", Title: "对峙", Subject: "老陆抬头盯着陈默手中的钥匙", DisplayCopy: "旁白：老陆神色一凛。\n老陆：“你怎么会有这把钥匙？”", Layout: ""},
		},
	}
	finalizeChatPlanWithContext(respCast, pack, communityCatalogSnapshot{}, chatPlanSelected{Style1: "FI-030", Mode: "graphic-text"}, shortPrompt, chatPlanFinalizeContext{
		ClarifyChoices: &chatPlanClarifyChoices{
			OutputMode:  "multi",
			TargetCount: 2,
			Characters: []chatPlanCharacterChoice{
				{Name: "陈默", Mode: "cast", Appearance: "黑风衣青年"},
				{Name: "老陆", Mode: "cast", Appearance: "白发修表匠"},
			},
		},
	})
	if !respCast.Common.StoryMode {
		t.Fatalf("expected 2+ cast characters to force StoryMode=true")
	}
	if respCast.Items[0].Role != "body" || !strings.HasPrefix(respCast.Items[0].Layout, "SB-") || !strings.HasPrefix(respCast.Items[1].Layout, "SB-") {
		t.Fatalf("expected StoryMode multi-char casting to drop cover role and assign SB-* layouts, got %+v", respCast.Items)
	}

	// 2. ClarifyChoices.CustomNote indicating comic/storyboard forces StoryMode=true.
	respNote := &chatPlanResponse{
		Kind:   "single",
		Common: chatPlanCommon{Style1: "FA-002", Mode: "graphic-text", Ratio: "3:4"},
		Items: []chatPlanItem{
			{Index: 1, Title: "钟表行", Subject: "雨夜钟表行对峙画面", DisplayCopy: "旁白：十二点将至。\n陈默：“告诉我真相！”", Layout: ""},
		},
	}
	finalizeChatPlanWithContext(respNote, pack, communityCatalogSnapshot{}, chatPlanSelected{Mode: "graphic-text"}, "雨夜钟表行", chatPlanFinalizeContext{
		ClarifyChoices: &chatPlanClarifyChoices{
			OutputMode: "single",
			CustomNote: "画成悬疑漫画分镜，保留对话气泡",
		},
	})
	if !respNote.Common.StoryMode || !strings.HasPrefix(respNote.Items[0].Layout, "SB-") {
		t.Fatalf("expected clarify customNote comic hint to enable single-page StoryMode + SB-* layout, got common=%+v item=%+v", respNote.Common, respNote.Items[0])
	}

	// 3. Single-page story prompt (TargetCount <= 1) includes story displayCopy + SB-* layout guidance.
	singleStoryMsgs := buildChatPlanMessagesWithAssets(pack, communityCatalogSnapshot{}, chatPlanRequest{
		Message:     "【第1集】\n【画面】暴雨夜，陈默站在钟表行门前。\n【对白】陈默：“老陆，开门！”",
		TargetCount: 0,
		Selected:    chatPlanSelected{Style1: "FI-030", Mode: "graphic-text"},
	}, nil)
	singleUserMsg, _ := singleStoryMsgs[len(singleStoryMsgs)-1].Content.(string)
	if !strings.Contains(singleUserMsg, "旁白：") || !strings.Contains(singleUserMsg, "SB-006") {
		t.Fatalf("expected single-page story prompt to include narration/dialogue & SB-* guidance, got:\n%s", singleUserMsg)
	}

	// 4. planWithSite fallback must NOT wrap story/script requests in Xiaohongshu cover+dry-goods prompt.
	var capturedSiteMsg string
	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/ai/chat":
			w.WriteHeader(503)
		case "/api/studio/chat-plan":
			var req map[string]any
			_ = json.NewDecoder(r.Body).Decode(&req)
			capturedSiteMsg, _ = req["message"].(string)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"ok": true,
				"status": "ready",
				"kind": "multi",
				"reply": "ok",
				"common": {"style1": "FI-030", "mode": "graphic-text", "ratio": "3:4"},
				"items": [
					{"index": 1, "role": "cover", "title": "P1", "subject": "灵堂手机疯响", "displayCopy": "旁白：灵堂死寂。\n陈默：“爸？”", "layout": ""},
					{"index": 2, "role": "body", "title": "P2", "subject": "陈默掀开白布", "displayCopy": "旁白：左手攥紧。\n陈默：“钥匙！”", "layout": ""}
				]
			}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer mockSite.Close()

	srv, _ := setupTestServer(t, mockSite.URL)
	prevPack := resources.Current()
	resources.SetCurrent(pack)
	t.Cleanup(func() { resources.SetCurrent(prevPack) })
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })
	_ = secrets.Set(secrets.SiteToken, "hwt_test_story_site_fallback")
	rrSite := doReq(t, srv.Handler(), srv.Token, "POST", "/api/studio/chat-plan", map[string]any{
		"message":     "《午夜十三响》\n【第1集：死人来电】\n陈默惊恐接听电话，听筒传来父亲颤抖的声音：“别信警察！”电话嘟——嘟——挂断。",
		"targetCount": 2,
		"selected":    map[string]any{"style1": "FI-030", "mode": "graphic-text", "ratio": "3:4"},
	})
	if rrSite.Code != 200 {
		t.Fatalf("site fallback story chat-plan failed: %d %s", rrSite.Code, rrSite.Body.String())
	}
	if strings.Contains(capturedSiteMsg, "小红书选题") || strings.Contains(capturedSiteMsg, "封面+干货内页+总结收藏卡") {
		t.Fatalf("planWithSite fallback must NOT wrap story script as XHS dry-goods cover+summary, got:\n%s", capturedSiteMsg)
	}
	if !strings.Contains(capturedSiteMsg, "漫画分镜") || !strings.Contains(capturedSiteMsg, "SB-*") {
		t.Fatalf("planWithSite fallback for story should instruct comic storyboard & SB-*, got:\n%s", capturedSiteMsg)
	}
	var siteRes chatPlanResponse
	if err := json.Unmarshal(rrSite.Body.Bytes(), &siteRes); err != nil {
		t.Fatal(err)
	}
	if !siteRes.Common.StoryMode || siteRes.Items[0].Role != "body" || !strings.HasPrefix(siteRes.Items[0].Layout, "SB-") || !strings.HasPrefix(siteRes.Items[1].Layout, "SB-") {
		t.Fatalf("expected site fallback story normalized with StoryMode=true, role=body, SB-* layouts, got %+v", siteRes)
	}
}
