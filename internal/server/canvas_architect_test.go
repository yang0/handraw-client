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

func TestCanvasArchitectMultiTurnClarifyAndProposalWithMockLLM(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")

	var llmCalls atomic.Int32
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		callNum := llmCalls.Add(1)

		var reply string
		if callNum == 1 {
			// Turn 1: vague input -> clarify
			reply = `{
				"status": "clarify",
				"reply": "好的！请问你想围绕什么细分主题创作小红书？是打算精做单篇多图笔记，还是搭建批量 10~20 篇账号矩阵？",
				"quickOptions": ["手冲咖啡新手避坑 · 批量内容工厂", "手冲咖啡单篇 6 图笔记"],
				"proposal": null
			}`
		} else {
			// Turn 2: multi-turn history -> ready proposal (with an invalid locked style EX-999 that server must sanitize!)
			if len(req.Messages) < 4 {
				t.Errorf("expected system + 3 conversation messages on turn 2, got %d", len(req.Messages))
			}
			reply = `{
				"status": "ready",
				"reply": "已为你设计好「手冲咖啡批量内容工厂」3 节点流水线，确认无误后点击下方按钮即可一键铺设到画布！",
				"quickOptions": ["每篇改为 8 张图", "切换为风格池轮换"],
				"proposal": {
					"title": "手冲咖啡 · 批量内容工厂",
					"workflowType": "xhs_batch",
					"recommendedStyles": [{"id": "EX-999", "reason": "虚构锁定画风应被自动替换为可用画风"}],
					"nodes": [
						{"id":"persona1","type":"persona","title":"1. 博主身份","x":40,"y":56,"name":"手冲咖啡师","niche":"居家手冲咖啡避坑"},
						{"id":"topics1","type":"topics","title":"2. 批量选题","x":420,"y":56,"defaultImageCount":6,"items":[{"id":"tp_1","topic":"手冲咖啡水温怎么控不苦涩","imageCount":6,"enabled":true}]},
						{"id":"runner1","type":"batch_runner","title":"3. 轮询出图+文","x":820,"y":56,"styleStrategy":"single","style1":"EX-999","ratio":"3:4","gateMode":"plan_first"}
					],
					"edges": [
						{"id":"e1","from":"persona1","to":"topics1"},
						{"id":"e2","from":"persona1","to":"runner1"},
						{"id":"e3","from":"topics1","to":"runner1"}
					]
				}
			}`
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": reply}}},
		})
	}))
	t.Cleanup(mockLLM.Close)

	_, err := settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{
			ID:      "mockarch",
			Name:    "MockArch",
			Kind:    "openai",
			Purpose: "text",
			BaseURL: mockLLM.URL + "/v1",
			Enabled: true,
			Models:  []settings.Model{{ID: "arch-txt", Label: "Arch Txt", Kind: "text"}},
		})
		return nil
	})
	if err != nil {
		t.Fatalf("update settings failed: %v", err)
	}
	_ = secrets.Set("provider:mockarch", "sk-arch")

	h := srv.Handler()

	// Turn 1: Clarify without premature proposal
	rr1 := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/architect", map[string]any{
		"modelRef": "mockarch:arch-txt",
		"messages": []map[string]any{
			{"role": "user", "content": "我想做小红书"},
		},
	})
	if rr1.Code != 200 {
		t.Fatalf("turn 1 failed: %d %s", rr1.Code, rr1.Body.String())
	}
	var out1 struct {
		Status       string                   `json:"status"`
		Reply        string                   `json:"reply"`
		QuickOptions []string                 `json:"quickOptions"`
		Proposal     *canvasArchitectProposal `json:"proposal"`
	}
	_ = json.Unmarshal(rr1.Body.Bytes(), &out1)
	if out1.Status != "clarify" || out1.Proposal != nil || len(out1.QuickOptions) == 0 {
		t.Fatalf("expected clarify turn without proposal, got status=%q proposal=%+v opts=%v", out1.Status, out1.Proposal, out1.QuickOptions)
	}

	// Turn 2: Follow-up answer produces ready proposal with validated unlocked style & nodePreview
	rr2 := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/architect", map[string]any{
		"modelRef": "mockarch:arch-txt",
		"messages": []map[string]any{
			{"role": "user", "content": "我想做小红书"},
			{"role": "assistant", "content": out1.Reply},
			{"role": "user", "content": "手冲咖啡新手避坑 · 批量内容工厂"},
		},
	})
	if rr2.Code != 200 {
		t.Fatalf("turn 2 failed: %d %s", rr2.Code, rr2.Body.String())
	}
	var out2 struct {
		Status   string                   `json:"status"`
		Reply    string                   `json:"reply"`
		Proposal *canvasArchitectProposal `json:"proposal"`
	}
	_ = json.Unmarshal(rr2.Body.Bytes(), &out2)
	if out2.Status != "ready" || out2.Proposal == nil {
		t.Fatalf("expected ready proposal on turn 2, got status=%q body=%s", out2.Status, rr2.Body.String())
	}
	if out2.Proposal.WorkflowType != "xhs_batch" || len(out2.Proposal.Nodes) != 3 || len(out2.Proposal.NodePreview) != 3 {
		t.Fatalf("unexpected proposal structure: %+v", out2.Proposal)
	}
	runnerNode, _ := out2.Proposal.Nodes[2].(map[string]any)
	style1 := asString(runnerNode["style1"])
	if style1 == "" || style1 == "EX-999" {
		t.Fatalf("expected invalid/locked style EX-999 to be repaired to unlocked pack style, got %q", style1)
	}
}

func TestCanvasArchitectLocalFallbackClarifyAndThreeWorkflowTypes(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	// 1. Underspecified 1st turn -> local clarify
	rrClarify := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/architect", map[string]any{
		"messages": []map[string]any{
			{"role": "user", "content": "做小说"},
		},
	})
	if rrClarify.Code != 200 {
		t.Fatalf("local clarify failed: %d %s", rrClarify.Code, rrClarify.Body.String())
	}
	var clarifyOut struct {
		Status       string                   `json:"status"`
		QuickOptions []string                 `json:"quickOptions"`
		Proposal     *canvasArchitectProposal `json:"proposal"`
	}
	_ = json.Unmarshal(rrClarify.Body.Bytes(), &clarifyOut)
	if clarifyOut.Status != "clarify" || clarifyOut.Proposal != nil || len(clarifyOut.QuickOptions) < 2 {
		t.Fatalf("expected local clarify on vague '做小说', got %+v", clarifyOut)
	}

	// 2. Follow-up turn -> 4-node novel_promo proposal with comicNarration & comicBubble enabled by default
	rrNovel := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/architect", map[string]any{
		"messages": []map[string]any{
			{"role": "user", "content": "做小说"},
			{"role": "assistant", "content": "请问是什么题材和视角？"},
			{"role": "user", "content": "古风仙侠《青云问道》，第一人称沉浸视角，9:16 竖屏"},
		},
	})
	if rrNovel.Code != 200 {
		t.Fatalf("local novel proposal failed: %d %s", rrNovel.Code, rrNovel.Body.String())
	}
	var novelOut struct {
		Status   string                   `json:"status"`
		Proposal *canvasArchitectProposal `json:"proposal"`
	}
	_ = json.Unmarshal(rrNovel.Body.Bytes(), &novelOut)
	if novelOut.Status != "ready" || novelOut.Proposal == nil || novelOut.Proposal.WorkflowType != "novel_promo" || len(novelOut.Proposal.Nodes) != 5 {
		t.Fatalf("expected 5-node novel_promo proposal, got %+v", novelOut)
	}
	dirNode, _ := novelOut.Proposal.Nodes[3].(map[string]any)
	if dirNode["comicNarration"] != true || dirNode["comicBubble"] != true || dirNode["ratio"] != "9:16" {
		t.Fatalf("expected novel_director comicNarration=true comicBubble=true ratio=9:16, got %+v", dirNode)
	}
	videoNode, _ := novelOut.Proposal.Nodes[4].(map[string]any)
	if asString(videoNode["type"]) != "novel_video" || videoNode["dialogueEnabled"] != true {
		t.Fatalf("expected 5th node novel_video with dialogueEnabled=true, got %+v", videoNode)
	}

	// 3. Detailed single-post prompt -> custom_graph with parameters + output + copy + post
	rrPost := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/architect", map[string]any{
		"messages": []map[string]any{
			{"role": "user", "content": "帮我做一套 6 张猫咪冬季护理小红书图文，同时配好文案节点"},
		},
	})
	if rrPost.Code != 200 {
		t.Fatalf("local custom_graph proposal failed: %d %s", rrPost.Code, rrPost.Body.String())
	}
	var postOut struct {
		Status   string                   `json:"status"`
		Proposal *canvasArchitectProposal `json:"proposal"`
	}
	_ = json.Unmarshal(rrPost.Body.Bytes(), &postOut)
	if postOut.Status != "ready" || postOut.Proposal == nil || postOut.Proposal.WorkflowType != "custom_graph" || len(postOut.Proposal.Nodes) < 4 {
		t.Fatalf("expected custom_graph proposal with copy & post nodes, got %+v", postOut)
	}
}

func TestCanvasArchitectSanitizesMalformedCustomGraphAndSequentialEdges(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")

	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Reproduces the exact failure pattern from #338:
		// 1. Scalar strings in parameters.fields + "style" alias + "graphic-text" on node.mode;
		// 2. Unknown hallucinated node type ("magic_filter");
		// 3. Linear sequential edges (ref1 -> params -> output -> copy1 -> post1) that violate v2 port rules;
		// 4. Overlapping / same-column x coordinates that caused backward vertical wire loops.
		reply := `{
			"status": "ready",
			"reply": "已为你搭建客户端截图宣传图文工作流",
			"proposal": {
				"title": "客户端截图宣传图文",
				"workflowType": "custom_graph",
				"nodes": [
					{"id": "ref1", "type": "reference", "title": "1. 客户端截图素材", "x": 36, "y": 52},
					{"id": "params", "type": "params", "mode": "graphic-text", "x": 500, "y": 52, "fieldOrder": ["prompt", "style", "ratio", "unknownKey"], "fields": {"prompt": "手绘风客户端核心界面亮点拆解", "style": "FA-002", "layout": "SC-008", "ratio": "3:4", "unknownKey": "bad"}},
					{"id": "ghost1", "type": "magic_filter", "x": 500, "y": 52},
					{"id": "out1", "type": "generate", "x": 500, "y": 52},
					{"id": "copy1", "type": "text_copy", "title": "宣传文案", "platform": "xiaohongshu", "x": 500, "y": 320},
					{"id": "post1", "type": "note", "title": "成品笔记", "x": 500, "y": 520}
				],
				"edges": [
					{"from": "ref1", "to": "params"},
					{"from": "ghost1", "to": "out1"},
					{"from": "params", "to": "out1"},
					{"from": "out1", "to": "copy1"},
					{"from": "copy1", "to": "post1"}
				]
			}
		}`
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": reply}}},
		})
	}))
	t.Cleanup(mockLLM.Close)

	_, err := settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{
			ID:      "mocksanitize",
			Name:    "MockSanitize",
			Kind:    "openai",
			Purpose: "text",
			BaseURL: mockLLM.URL + "/v1",
			Enabled: true,
			Models:  []settings.Model{{ID: "san-txt", Label: "San Txt", Kind: "text"}},
		})
		return nil
	})
	if err != nil {
		t.Fatalf("update settings failed: %v", err)
	}
	_ = secrets.Set("provider:mocksanitize", "sk-san")

	rr := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/canvas/architect", map[string]any{
		"modelRef": "mocksanitize:san-txt",
		"messages": []map[string]any{
			{"role": "user", "content": "用客户端截图素材做小红书宣传图文"},
		},
	})
	if rr.Code != 200 {
		t.Fatalf("architect request failed: %d %s", rr.Code, rr.Body.String())
	}

	var out struct {
		Status   string                   `json:"status"`
		Proposal *canvasArchitectProposal `json:"proposal"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode response failed: %v", err)
	}
	if out.Status != "ready" || out.Proposal == nil {
		t.Fatalf("expected ready proposal, got %+v", out)
	}
	if len(out.Proposal.Nodes) != 5 {
		t.Fatalf("expected 5 valid nodes (unknown magic_filter dropped), got %d: %+v", len(out.Proposal.Nodes), out.Proposal.Nodes)
	}

	byID := map[string]map[string]any{}
	for _, nr := range out.Proposal.Nodes {
		nm, _ := nr.(map[string]any)
		byID[asString(nm["id"])] = nm
	}
	if byID["ghost1"] != nil {
		t.Fatalf("expected hallucinated ghost1 node to be filtered out")
	}

	paramsNode := byID["params"]
	if asString(paramsNode["type"]) != "parameters" || asString(paramsNode["mode"]) != "cartesian" {
		t.Fatalf("expected canonical parameters node with mode=cartesian, got %+v", paramsNode)
	}
	fields, _ := paramsNode["fields"].(map[string]any)
	for _, reqField := range []string{"prompt", "style1", "layout", "ratio", "mode"} {
		arr, ok := fields[reqField].([]any)
		if !ok || len(arr) == 0 {
			t.Fatalf("expected parameters.fields[%q] to be non-empty JSON array, got %T (%v)", reqField, fields[reqField], fields[reqField])
		}
	}
	if _, hasUnknown := fields["unknownKey"]; hasUnknown {
		t.Fatalf("expected unknownKey to be stripped from parameters.fields, got %+v", fields)
	}

	// Verify edges were rewired to legal v2 parallel topology (no edge into params, no out1 -> copy1).
	edgeSet := map[string]bool{}
	for _, er := range out.Proposal.Edges {
		em, _ := er.(map[string]any)
		from := asString(em["from"])
		to := asString(em["to"])
		edgeSet[from+"->"+to] = true
		if to == "params" || to == "ref1" {
			t.Fatalf("illegal incoming edge to source node %q: %+v", to, em)
		}
		if from == "out1" && to == "copy1" {
			t.Fatalf("illegal sequential edge out1->copy1 was not rewired")
		}
	}
	for _, mustEdge := range []string{
		"ref1->out1",
		"ref1->copy1",
		"params->out1",
		"params->copy1",
		"out1->post1",
		"copy1->post1",
	} {
		if !edgeSet[mustEdge] {
			t.Fatalf("expected sanitized edge %q, got edges=%v", mustEdge, edgeSet)
		}
	}

	// Verify strictly increasing left-to-right column x coordinates without overlaps.
	refX, _ := asCoordFloat(byID["ref1"]["x"])
	paramX, _ := asCoordFloat(byID["params"]["x"])
	outX, _ := asCoordFloat(byID["out1"]["x"])
	copyX, _ := asCoordFloat(byID["copy1"]["x"])
	postX, _ := asCoordFloat(byID["post1"]["x"])
	if !(refX < outX && paramX < copyX && outX < postX && copyX < postX) {
		t.Fatalf("expected left-to-right column layout, got refX=%v paramX=%v outX=%v copyX=%v postX=%v", refX, paramX, outX, copyX, postX)
	}
}
