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
	"github.com/yang0/handraw-client/internal/store"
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

func TestCanvasArchitectAutoMatchesSavedNovelCanvasAndAddsVideoNodeNonDestructively(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	legacyGraph := map[string]any{
		"format": 2,
		"nodes": []any{
			map[string]any{"id": "nb_custom_1", "type": "novel_book", "title": "1. 小说导入与管理", "x": 28, "y": 52, "bookId": "book_fanren", "novelTitle": "凡人修仙传"},
			map[string]any{"id": "ns_custom_2", "type": "novel_source", "title": "2. 本章原文与分集", "x": 412, "y": 52, "bookId": "book_fanren", "novelTitle": "凡人修仙传", "novelText": "韩立在神手谷悄悄握紧了那只神秘的小绿瓶……", "episodes": []any{map[string]any{"id": "ep_1", "topic": "墨大夫夺舍惊魂"}}},
			map[string]any{"id": "nbi_custom_3", "type": "novel_bible", "title": "3. 设定圣经", "x": 800, "y": 52, "style": "FA-002", "characters": []any{map[string]any{"id": "char_hl", "name": "韩立", "voiceId": "zh_male_m191_uranus_bigtts"}}},
			map[string]any{"id": "nd_custom_4", "type": "novel_director", "title": "4. 漫画推文导演台", "x": 1196, "y": 52, "style1": "FA-002", "ratio": "3:4", "batchId": "batch_keep_88"},
		},
		"edges": []any{
			map[string]any{"id": "e1", "from": "nb_custom_1", "to": "ns_custom_2"},
			map[string]any{"id": "e2", "from": "ns_custom_2", "to": "nbi_custom_3"},
			map[string]any{"id": "e3", "from": "ns_custom_2", "to": "nd_custom_4"},
			map[string]any{"id": "e4", "from": "nbi_custom_3", "to": "nd_custom_4"},
		},
	}
	rawBytes, _ := json.Marshal(legacyGraph)
	if err := srv.DB.PutDoc(&store.Doc{
		Kind: "canvas",
		ID:   "canvas_legacy_novel",
		Name: "凡人修仙传·第二章",
		Data: rawBytes,
	}); err != nil {
		t.Fatalf("insert saved canvas failed: %v", err)
	}

	// User types in the blank initial dialog without manually selecting any doc first:
	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/architect", map[string]any{
		"messages": []map[string]any{
			{"role": "user", "content": "之前我做了小说推文，没有接视频生成节点，现在想接了"},
		},
	})
	if rr.Code != 200 {
		t.Fatalf("architect refactor failed: %d %s", rr.Code, rr.Body.String())
	}

	var out struct {
		Status          string                   `json:"status"`
		MatchedSavedDoc map[string]any           `json:"matchedSavedDoc"`
		Proposal        *canvasArchitectProposal `json:"proposal"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode failed: %v", err)
	}
	if out.Status != "ready" || out.Proposal == nil {
		t.Fatalf("expected ready refactor proposal, got status=%q body=%s", out.Status, rr.Body.String())
	}
	if asString(out.MatchedSavedDoc["id"]) != "canvas_legacy_novel" || out.Proposal.TargetDocID != "canvas_legacy_novel" {
		t.Fatalf("expected auto-matched saved doc canvas_legacy_novel, got matched=%v target=%q", out.MatchedSavedDoc, out.Proposal.TargetDocID)
	}
	if !out.Proposal.IsRefactor || out.Proposal.AddedCount != 1 || (out.Proposal.KeptCount+out.Proposal.UpdatedCount) != 4 || out.Proposal.RemovedCount != 0 || len(out.Proposal.Nodes) != 5 {
		t.Fatalf("expected 4 preserved (kept+updated) + 1 added = 5 nodes, got %+v", out.Proposal)
	}

	byID := map[string]map[string]any{}
	for _, nr := range out.Proposal.Nodes {
		nm, _ := nr.(map[string]any)
		byID[asString(nm["id"])] = nm
	}
	// Verify all custom node IDs and heavy user assets survived intact!
	if asString(byID["ns_custom_2"]["novelText"]) != "韩立在神手谷悄悄握紧了那只神秘的小绿瓶……" {
		t.Fatalf("expected novelText preserved on ns_custom_2, got %+v", byID["ns_custom_2"])
	}
	if len(asAnySlice(byID["ns_custom_2"]["episodes"])) != 1 {
		t.Fatalf("expected episodes preserved on ns_custom_2, got %+v", byID["ns_custom_2"]["episodes"])
	}
	if len(asAnySlice(byID["nbi_custom_3"]["characters"])) != 1 {
		t.Fatalf("expected characters preserved on nbi_custom_3, got %+v", byID["nbi_custom_3"]["characters"])
	}
	if asString(byID["nd_custom_4"]["batchId"]) != "batch_keep_88" {
		t.Fatalf("expected batchId preserved on nd_custom_4, got %+v", byID["nd_custom_4"])
	}
	if byID["novel_video1"] == nil || asString(byID["novel_video1"]["type"]) != "novel_video" {
		t.Fatalf("expected novel_video1 added, got nodes=%+v", out.Proposal.Nodes)
	}

	// Verify wire from custom director ID -> novel_video1!
	hasDirToVideo := false
	for _, er := range out.Proposal.Edges {
		em, _ := er.(map[string]any)
		if asString(em["from"]) == "nd_custom_4" && asString(em["to"]) == "novel_video1" {
			hasDirToVideo = true
		}
	}
	if !hasDirToVideo {
		t.Fatalf("expected edge nd_custom_4 -> novel_video1, got edges=%+v", out.Proposal.Edges)
	}
}

func TestCanvasArchitectInCanvasRefactorPreservesOmittedNodesAndAssetsWithMockLLM(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")

	// Simulate a sloppy LLM that only outputs novel_dir1 + novel_video1 (forgetting upstream nodes & omitting assets).
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reply := `{
			"status": "ready",
			"reply": "已为你接好第 5 节点漫剧视频合成，并将导演台比例改为 9:16",
			"proposal": {
				"title": "剑来 · 第一章",
				"workflowType": "novel_promo",
				"nodes": [
					{"id": "novel_dir1", "type": "novel_director", "title": "4. 漫画推文导演台", "ratio": "9:16"},
					{"id": "novel_video1", "type": "novel_video", "title": "5. 漫剧视频合成", "narratorVoiceId": "zh_male_dayi_saturn_bigtts", "dialogueEnabled": true}
				],
				"edges": [
					{"from": "novel_dir1", "to": "novel_video1"}
				]
			}
		}`
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": reply}}},
		})
	}))
	t.Cleanup(mockLLM.Close)

	_, _ = settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{
			ID:      "mockrefactor",
			Name:    "MockRefactor",
			Kind:    "openai",
			Purpose: "text",
			BaseURL: mockLLM.URL + "/v1",
			Enabled: true,
			Models:  []settings.Model{{ID: "ref-txt", Label: "Ref Txt", Kind: "text"}},
		})
		return nil
	})
	_ = secrets.Set("provider:mockrefactor", "sk-ref")

	existingGraph := map[string]any{
		"docId": "doc_jianlai",
		"name":  "剑来·泥瓶巷",
		"nodes": []any{
			map[string]any{"id": "novel_book1", "type": "novel_book", "title": "1. 小说导入与管理", "x": 28, "y": 52, "bookId": "bk_jl"},
			map[string]any{"id": "novel_src1", "type": "novel_source", "title": "2. 本章原文与分集", "x": 412, "y": 52, "novelText": "陈平安坐在泥瓶巷门槛上……"},
			map[string]any{"id": "novel_bible1", "type": "novel_bible", "title": "3. 设定圣经", "x": 800, "y": 52, "style": "FA-002", "characters": []any{map[string]any{"id": "c1", "name": "陈平安"}}},
			map[string]any{"id": "novel_dir1", "type": "novel_director", "title": "4. 漫画推文导演台", "x": 1196, "y": 52, "style1": "FA-002", "ratio": "3:4", "batchId": "bat_jl_1"},
		},
		"edges": []any{
			map[string]any{"id": "e0", "from": "novel_book1", "to": "novel_src1"},
			map[string]any{"id": "e1", "from": "novel_src1", "to": "novel_bible1"},
			map[string]any{"id": "e2", "from": "novel_src1", "to": "novel_dir1"},
			map[string]any{"id": "e3", "from": "novel_bible1", "to": "novel_dir1"},
		},
	}

	rr := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/canvas/architect", map[string]any{
		"modelRef":      "mockrefactor:ref-txt",
		"existingGraph": existingGraph,
		"messages": []map[string]any{
			{"role": "user", "content": "帮我接上漫剧视频合成节点，并把画幅改成 9:16"},
		},
	})
	if rr.Code != 200 {
		t.Fatalf("in-canvas refactor failed: %d %s", rr.Code, rr.Body.String())
	}

	var out struct {
		Status   string                   `json:"status"`
		Proposal *canvasArchitectProposal `json:"proposal"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &out)
	if out.Status != "ready" || out.Proposal == nil || len(out.Proposal.Nodes) != 5 {
		t.Fatalf("expected omitted upstream nodes to be preserved (total 5 nodes), got %+v", out.Proposal)
	}
	if out.Proposal.Title != "剑来·泥瓶巷" {
		t.Fatalf("expected existing canvas name preserved, got %q", out.Proposal.Title)
	}

	byID := map[string]map[string]any{}
	for _, nr := range out.Proposal.Nodes {
		nm, _ := nr.(map[string]any)
		byID[asString(nm["id"])] = nm
	}
	if asString(byID["novel_src1"]["novelText"]) != "陈平安坐在泥瓶巷门槛上……" {
		t.Fatalf("expected omitted novel_src1 novelText preserved, got %+v", byID["novel_src1"])
	}
	if asString(byID["novel_dir1"]["ratio"]) != "9:16" || asString(byID["novel_dir1"]["batchId"]) != "bat_jl_1" {
		t.Fatalf("expected novel_dir1 ratio updated to 9:16 while keeping batchId, got %+v", byID["novel_dir1"])
	}
}

func TestCanvasArchitectAmbiguousSavedCanvasesPromptsSelection(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	for _, name := range []string{"仙逆·第一章", "遮天·第一章"} {
		g := map[string]any{
			"format": 2,
			"nodes": []any{
				map[string]any{"id": "ns1", "type": "novel_source", "title": "本章原文"},
				map[string]any{"id": "nd1", "type": "novel_director", "title": "导演台"},
			},
			"edges": []any{map[string]any{"id": "e1", "from": "ns1", "to": "nd1"}},
		}
		b, _ := json.Marshal(g)
		_ = srv.DB.PutDoc(&store.Doc{Kind: "canvas", ID: "id_" + name, Name: name, Data: b})
	}

	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/architect", map[string]any{
		"messages": []map[string]any{
			{"role": "user", "content": "之前我做了小说推文，没接视频节点，现在帮我接上"},
		},
	})
	if rr.Code != 200 {
		t.Fatalf("ambiguous canvas request failed: %d %s", rr.Code, rr.Body.String())
	}
	var out struct {
		Status        string                  `json:"status"`
		CandidateDocs []architectCandidateDoc `json:"candidateDocs"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &out)
	if out.Status != "select_canvas" || len(out.CandidateDocs) != 2 {
		t.Fatalf("expected select_canvas with 2 candidateDocs, got status=%q cands=%+v", out.Status, out.CandidateDocs)
	}
}

func TestCanvasArchitectFoldsPerThemeReferenceNodesAndAutoZips(t *testing.T) {
	rawNodes := []any{
		map[string]any{
			"id": "ref_main", "type": "reference", "title": "蓝梦角色参考图", "refMode": "bundle", "refs": []any{},
		},
		map[string]any{
			"id": "ref_t1", "type": "reference", "title": "主题1专属角色参考图", "refMode": "bundle", "refs": []any{},
		},
		map[string]any{
			"id": "ref_t2", "type": "reference", "title": "主题2专属角色参考图", "refMode": "bundle", "refs": []any{},
		},
		map[string]any{
			"id": "ref_t3", "type": "reference", "title": "主题3专属角色参考图", "refMode": "bundle", "refs": []any{},
		},
		map[string]any{
			"id": "params", "type": "parameters", "mode": "cartesian",
			"fields": map[string]any{
				"prompt": []any{"主题1内容", "主题2内容", "主题3内容"},
				"style1": []any{"FA-019"},
				"layout": []any{"SC-025", "SC-020", "SC-007"},
				"ratio":  []any{"3:4"},
			},
		},
		map[string]any{
			"id": "output", "type": "output", "mode": "cartesian", "repeat": 1, "resolution": "1k",
		},
	}
	rawEdges := []any{
		map[string]any{"from": "ref_main", "to": "output"},
		map[string]any{"from": "ref_t1", "to": "output"},
		map[string]any{"from": "ref_t2", "to": "output"},
		map[string]any{"from": "ref_t3", "to": "output"},
		map[string]any{"from": "params", "to": "output"},
	}

	outNodes, outEdges := sanitizeArchitectProposalGraph(rawNodes, rawEdges, "custom_graph", "FA-019")

	if len(outNodes) != 3 {
		t.Fatalf("expected 3 nodes after folding 3 per-theme ref nodes (ref_main + params + output), got %d: %+v", len(outNodes), outNodes)
	}

	byID := map[string]map[string]any{}
	for _, nr := range outNodes {
		nm, _ := nr.(map[string]any)
		byID[asString(nm["id"])] = nm
	}
	if byID["ref_main"] == nil {
		t.Fatalf("expected shared global reference node ref_main to be preserved")
	}
	for _, folded := range []string{"ref_t1", "ref_t2", "ref_t3"} {
		if byID[folded] != nil {
			t.Fatalf("expected per-theme reference node %s to be folded into parameters.themeRefHints", folded)
		}
	}

	params := byID["params"]
	if params == nil {
		t.Fatalf("expected params node")
	}
	if asString(params["mode"]) != "zip" {
		t.Fatalf("expected params.mode auto-switched to zip, got %q", asString(params["mode"]))
	}
	hints, ok := params["themeRefHints"].([]string)
	if !ok || len(hints) != 3 {
		t.Fatalf("expected 3 themeRefHints, got %#v", params["themeRefHints"])
	}
	if hints[0] != "主题1专属角色参考图" || hints[1] != "主题2专属角色参考图" || hints[2] != "主题3专属角色参考图" {
		t.Fatalf("unexpected themeRefHints: %#v", hints)
	}

	// Only ref_main -> output and params -> output should remain.
	if len(outEdges) != 2 {
		t.Fatalf("expected 2 clean edges after folding, got %d: %+v", len(outEdges), outEdges)
	}
}

func TestCanvasArchitectPreservesExplicitThemeRefHintsAndPreviewDetail(t *testing.T) {
	rawNodes := []any{
		map[string]any{
			"id": "ref1", "type": "reference", "title": "1. 主角蓝梦", "refMode": "bundle", "refs": []any{},
		},
		map[string]any{
			"id": "params", "type": "parameters",
			"fields": map[string]any{
				"prompt": []any{"主题A", "主题B", "主题C"},
				"style1": []any{"FA-002"},
				"ratio":  []any{"3:4"},
			},
			"themeRefHints": []any{"反派上司", "", "搞笑搭档"},
		},
		map[string]any{"id": "output", "type": "output"},
	}
	rawEdges := []any{
		map[string]any{"from": "ref1", "to": "output"},
		map[string]any{"from": "params", "to": "output"},
	}

	outNodes, _ := sanitizeArchitectProposalGraph(rawNodes, rawEdges, "custom_graph", "FA-002")
	if len(outNodes) != 3 {
		t.Fatalf("expected 3 nodes (1. 主角蓝梦 must NOT be mistakenly folded), got %d", len(outNodes))
	}
	params := outNodes[1].(map[string]any)
	if asString(params["mode"]) != "zip" {
		t.Fatalf("expected mode=zip when themeRefHints is non-empty, got %q", asString(params["mode"]))
	}
	hints, _ := params["themeRefHints"].([]string)
	if len(hints) != 3 || hints[0] != "反派上司" || hints[1] != "" || hints[2] != "搞笑搭档" {
		t.Fatalf("unexpected explicit themeRefHints: %#v", hints)
	}
	preview := buildArchitectNodePreview(outNodes)
	if len(preview) != 3 || !strings.Contains(preview[1].Detail, "含 2 页专属角色槽") {
		t.Fatalf("expected preview detail to mention 2 exclusive slots, got %+v", preview)
	}
}

func TestDetectRequestedIPCharacter(t *testing.T) {
	cases := []struct {
		prompt   string
		wantIP   bool
		wantName string
	}{
		{"用IP小灵通做一套职场吐槽小红书图文", true, "小灵通"},
		{"我想做一个叫「小灵通」的IP形象，做 6 张科普图", true, "小灵通"},
		{"用小灵通这个IP批量做 10 篇小红书账号矩阵", true, "小灵通"},
		{"以蓝梦为主角画一套 4 张情绪漫画", true, "蓝梦"},
		{"帮我做一套固定角色四季日常插画，保持角色一致", true, ""},
		{"帮我做一套 6 张猫咪冬季护理小红书图文，同时配好文案节点", false, ""},
		{"手冲咖啡新手避坑 · 批量内容工厂", false, ""},
	}
	for _, tc := range cases {
		gotIP, gotName := detectRequestedIPCharacter(tc.prompt)
		if gotIP != tc.wantIP || gotName != tc.wantName {
			t.Errorf("detectRequestedIPCharacter(%q) = (%v, %q), want (%v, %q)", tc.prompt, gotIP, gotName, tc.wantIP, tc.wantName)
		}
	}
}

func TestCanvasArchitectInjectsIPConsistencyAcrossWorkflowTypes(t *testing.T) {
	// 1. custom_graph where LLM forgot reference node for named IP "小灵通"
	customNodes := []any{
		map[string]any{
			"id": "params", "type": "parameters", "mode": "zip",
			"fields": map[string]any{
				"prompt": []any{"主题：小灵通第一天上班", "主题：小灵通下班吃火锅"},
				"style1": []any{"FA-002"},
				"layout": []any{"SC-001", "SC-007"},
				"ratio":  []any{"3:4"},
			},
		},
		map[string]any{"id": "output", "type": "output"},
		map[string]any{"id": "copy1", "type": "copy", "platform": "xiaohongshu"},
		map[string]any{"id": "post1", "type": "post", "platform": "xiaohongshu"},
	}
	customEdges := []any{
		map[string]any{"from": "params", "to": "output"},
		map[string]any{"from": "params", "to": "copy1"},
		map[string]any{"from": "output", "to": "post1"},
		map[string]any{"from": "copy1", "to": "post1"},
	}
	sanN, sanE := sanitizeArchitectProposalGraph(customNodes, customEdges, "custom_graph", "FA-002")
	outN, outE := ensureIPConsistencyInProposal(sanN, sanE, "custom_graph", "我想用叫小灵通的IP做一套小红书图文")

	var refNode map[string]any
	for _, nr := range outN {
		nm, _ := nr.(map[string]any)
		if asString(nm["type"]) == "reference" {
			refNode = nm
		}
	}
	if refNode == nil {
		t.Fatalf("expected IP reference node to be injected for custom_graph")
	}
	if !strings.Contains(asString(refNode["title"]), "小灵通") || !strings.Contains(asString(refNode["defaultNote"]), "小灵通") {
		t.Fatalf("expected injected reference node to carry IP name 小灵通, got %+v", refNode)
	}
	if asString(refNode["sourceMode"]) != "generate" {
		t.Fatalf("expected injected IP reference node to default to 2-stage sourceMode=generate, got %+v", refNode)
	}
	refID := asString(refNode["id"])
	hasOutEdge, hasCopyEdge := false, false
	for _, er := range outE {
		em, _ := er.(map[string]any)
		if asString(em["from"]) == refID && asString(em["to"]) == "output" {
			hasOutEdge = true
		}
		if asString(em["from"]) == refID && asString(em["to"]) == "copy1" {
			hasCopyEdge = true
		}
	}
	if !hasOutEdge || !hasCopyEdge {
		t.Fatalf("expected ref_ip wired to both output and copy1, edges=%+v", outE)
	}

	// 2. xhs_batch where LLM output fixed 3 nodes for named IP "小灵通" -> upgraded to 4 nodes with ref_ip -> runner1
	batchNodes := []any{
		map[string]any{"id": "persona1", "type": "persona", "name": "小灵通科普", "niche": "AI 工具科普"},
		map[string]any{"id": "topics1", "type": "topics", "items": []any{map[string]any{"id": "tp_1", "topic": "小灵通教你用AI", "imageCount": 6, "enabled": true}}},
		map[string]any{"id": "runner1", "type": "batch_runner", "style1": "FA-002"},
	}
	batchEdges := []any{
		map[string]any{"from": "persona1", "to": "topics1"},
		map[string]any{"from": "persona1", "to": "runner1"},
		map[string]any{"from": "topics1", "to": "runner1"},
	}
	sanBN, sanBE := sanitizeArchitectProposalGraph(batchNodes, batchEdges, "xhs_batch", "FA-002")
	outBN, outBE := ensureIPConsistencyInProposal(sanBN, sanBE, "xhs_batch", "用IP小灵通批量做 10 篇小红书账号矩阵")
	if len(outBN) != 4 {
		t.Fatalf("expected 4 nodes for IP xhs_batch (persona + ref_ip + topics + runner), got %d", len(outBN))
	}
	var batchRefID string
	var personaDesc string
	for _, nr := range outBN {
		nm, _ := nr.(map[string]any)
		if asString(nm["type"]) == "reference" {
			batchRefID = asString(nm["id"])
		}
		if asString(nm["type"]) == "persona" {
			personaDesc = asString(nm["ipDescription"])
		}
	}
	if batchRefID == "" || !strings.Contains(personaDesc, "小灵通") {
		t.Fatalf("expected ref_ip and persona.ipDescription containing 小灵通, refID=%q desc=%q", batchRefID, personaDesc)
	}
	wiredToRunner := false
	for _, er := range outBE {
		em, _ := er.(map[string]any)
		if asString(em["from"]) == batchRefID && asString(em["to"]) == "runner1" {
			wiredToRunner = true
		}
	}
	if !wiredToRunner {
		t.Fatalf("expected ref_ip wired to batch_runner in xhs_batch, edges=%+v", outBE)
	}

	// 3. novel_promo pre-seeds named IP character in novel_bible.characters
	novelNodes := []any{
		map[string]any{"id": "novel_src1", "type": "novel_source", "novelTitle": "小灵通历险记"},
		map[string]any{"id": "novel_bible1", "type": "novel_bible", "novelTitle": "小灵通历险记", "style": "FA-002"},
		map[string]any{"id": "novel_dir1", "type": "novel_director", "style1": "FA-002"},
	}
	novelEdges := []any{
		map[string]any{"from": "novel_src1", "to": "novel_bible1"},
		map[string]any{"from": "novel_src1", "to": "novel_dir1"},
		map[string]any{"from": "novel_bible1", "to": "novel_dir1"},
	}
	sanNN, sanNE := sanitizeArchitectProposalGraph(novelNodes, novelEdges, "novel_promo", "FA-002")
	outNN, _ := ensureIPConsistencyInProposal(sanNN, sanNE, "novel_promo", "用IP小灵通做连载漫画故事")
	var seededName string
	for _, nr := range outNN {
		nm, _ := nr.(map[string]any)
		if asString(nm["type"]) == "novel_bible" {
			if chars, ok := nm["characters"].([]any); ok && len(chars) > 0 {
				if cm, ok2 := chars[0].(map[string]any); ok2 {
					seededName = asString(cm["name"])
				}
			}
		}
	}
	if seededName != "小灵通" {
		t.Fatalf("expected novel_bible.characters to pre-seed 小灵通, got %q", seededName)
	}

	// 4. Stage-titled global reference node ("第1步 · IP「小灵通」角色定妆") must NEVER be mistakenly folded into themeRefHints!
	stageNodes := []any{
		map[string]any{"id": "ref_ip", "type": "reference", "title": "第1步 · IP「小灵通」角色定妆", "sourceMode": "generate", "refs": []any{}},
		map[string]any{
			"id": "params", "type": "parameters", "mode": "zip",
			"fields": map[string]any{
				"prompt": []any{"主题1", "主题2", "主题3"},
				"style1": []any{"FA-002"},
				"layout": []any{"SC-001", "IG-007", "SC-007"},
				"ratio":  []any{"3:4"},
			},
		},
		map[string]any{"id": "output", "type": "output", "title": "第3步 · 批量出套图"},
	}
	stageEdges := []any{
		map[string]any{"from": "ref_ip", "to": "output"},
		map[string]any{"from": "params", "to": "output"},
	}
	sanSN, _ := sanitizeArchitectProposalGraph(stageNodes, stageEdges, "custom_graph", "FA-002")
	if len(sanSN) != 3 {
		t.Fatalf("expected 第1步 global reference node NOT to be folded into themeRefHints, got %d nodes: %+v", len(sanSN), sanSN)
	}
	if parsePerThemeRefIndex("第1步 · IP「小灵通」角色定妆") != 0 {
		t.Fatalf("parsePerThemeRefIndex must ignore 第1步 stage prefix")
	}
	if parsePerThemeRefIndex("第2页专属角色参考图") != 2 {
		t.Fatalf("parsePerThemeRefIndex must still match 第2页")
	}
}

func TestCanvasArchitectSinglePostXhsCharacterNodeIsUserDriven(t *testing.T) {
	customNodes := []any{
		map[string]any{
			"id": "params", "type": "parameters", "mode": "zip",
			"fields": map[string]any{
				"prompt": []any{"封面：手冲咖啡避坑", "1. 浅烘豆挑选"},
				"style1": []any{"FA-002"},
				"layout": []any{"SC-001", "IG-007"},
				"ratio":  []any{"3:4"},
			},
		},
		map[string]any{"id": "output", "type": "output"},
		map[string]any{"id": "copy1", "type": "copy", "platform": "xiaohongshu"},
		map[string]any{"id": "post1", "type": "post", "platform": "xiaohongshu"},
	}
	customEdges := []any{
		map[string]any{"from": "params", "to": "output"},
		map[string]any{"from": "params", "to": "copy1"},
		map[string]any{"from": "output", "to": "post1"},
		map[string]any{"from": "copy1", "to": "post1"},
	}

	// 1. Plain Xiaohongshu note without IP mention must NOT force-inject a character reference node (#631).
	sanN, sanE := sanitizeArchitectProposalGraph(customNodes, customEdges, "custom_graph", "FA-002")
	outN, _ := ensureIPConsistencyInProposal(sanN, sanE, "custom_graph", "帮我做一篇手冲咖啡新手避坑小红书笔记")
	for _, nr := range outN {
		nm, _ := nr.(map[string]any)
		if asString(nm["type"]) == "reference" {
			t.Fatalf("expected NO character reference node when user didn't request IP, got %+v", nm)
		}
	}

	// 2. Explicit IP opt-out ("不要IP参与") must NOT match IP token AND strips any accidental character ref node.
	if wants, _ := detectRequestedIPCharacter("做一篇不要IP参与的小红书美食笔记"); wants {
		t.Fatalf("expected detectRequestedIPCharacter=false for '不要IP参与'")
	}
	withAccidentalRef := append([]any{
		map[string]any{"id": "ref_ip", "type": "reference", "title": "第1步 · 角色定妆", "sourceMode": "generate", "defaultRole": "角色长相", "refs": []any{}},
	}, customNodes...)
	withAccidentalEdges := append([]any{
		map[string]any{"id": "e_r", "from": "ref_ip", "to": "output"},
	}, customEdges...)
	outN2, outE2 := ensureIPConsistencyInProposal(withAccidentalRef, withAccidentalEdges, "custom_graph", "做一篇不要IP参与的小红书笔记")
	for _, nr := range outN2 {
		nm, _ := nr.(map[string]any)
		if asString(nm["type"]) == "reference" {
			t.Fatalf("expected accidental character reference node stripped on opt-out, got %+v", nm)
		}
	}
	for _, er := range outE2 {
		em, _ := er.(map[string]any)
		if asString(em["from"]) == "ref_ip" || asString(em["to"]) == "ref_ip" {
			t.Fatalf("expected edge connected to stripped ref_ip removed, got %+v", em)
		}
	}

	// 3. Explicit IP request ("用IP「小灵通」做一篇手冲咖啡小红书笔记") includes reference node with detailed description.
	sanN3, sanE3 := sanitizeArchitectProposalGraph(customNodes, customEdges, "custom_graph", "FA-002")
	outN3, outE3 := ensureIPConsistencyInProposal(sanN3, sanE3, "custom_graph", "用IP「小灵通」做一篇手冲咖啡小红书笔记")
	var refNode map[string]any
	for _, nr := range outN3 {
		nm, _ := nr.(map[string]any)
		if asString(nm["type"]) == "reference" {
			refNode = nm
		}
	}
	if refNode == nil {
		t.Fatalf("expected character reference node when user explicitly requests IP")
	}
	note := strings.TrimSpace(asString(refNode["defaultNote"]))
	if !strings.Contains(note, "小灵通") || isGenericCharacterPlaceholder(note) {
		t.Fatalf("expected detailed non-placeholder defaultNote mentioning 小灵通, got %q", note)
	}
	if asString(refNode["sourceMode"]) != "generate" || asString(refNode["defaultRole"]) != "角色长相" {
		t.Fatalf("expected sourceMode=generate and defaultRole=角色长相, got %+v", refNode)
	}
	refID := asString(refNode["id"])
	hasOut, hasCopy := false, false
	for _, er := range outE3 {
		em, _ := er.(map[string]any)
		if asString(em["from"]) == refID && asString(em["to"]) == "output" {
			hasOut = true
		}
		if asString(em["from"]) == refID && asString(em["to"]) == "copy1" {
			hasCopy = true
		}
	}
	if !hasOut || !hasCopy {
		t.Fatalf("expected IP reference node wired to output and copy1, edges=%+v", outE3)
	}

	// 4. Local fallback /api/canvas/architect & /api/canvas/assistant omit character node unless user asks for IP.
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()
	rrArch := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/architect", map[string]any{
		"messages": []map[string]any{
			{"role": "user", "content": "帮我做一篇 6 张手冲咖啡新手避坑小红书笔记"},
		},
	})
	if rrArch.Code != 200 {
		t.Fatalf("architect fallback failed: %d %s", rrArch.Code, rrArch.Body.String())
	}
	if strings.Contains(rrArch.Body.String(), `"type":"reference"`) {
		t.Fatalf("expected architect fallback without IP to omit reference node, got: %s", rrArch.Body.String())
	}

	rrAsst := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/assistant", map[string]any{
		"prompt": "帮我做一套 6 张手冲咖啡避坑小红书笔记",
	})
	if rrAsst.Code != 200 {
		t.Fatalf("assistant fallback failed: %d %s", rrAsst.Code, rrAsst.Body.String())
	}
	if strings.Contains(rrAsst.Body.String(), `"type":"reference"`) {
		t.Fatalf("expected assistant fallback without IP to omit reference node, got: %s", rrAsst.Body.String())
	}

	rrArchIP := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/architect", map[string]any{
		"messages": []map[string]any{
			{"role": "user", "content": "用固定角色橘猫阿福做一篇 6 张手冲咖啡小红书笔记"},
		},
	})
	if rrArchIP.Code != 200 || !strings.Contains(rrArchIP.Body.String(), `"type":"reference"`) || strings.Contains(rrArchIP.Body.String(), "可补充外貌") {
		t.Fatalf("expected architect fallback with IP to include detailed reference node, got: %d %s", rrArchIP.Code, rrArchIP.Body.String())
	}
}

func TestCanvasArchitectFallbackSurfacesDegradedReason(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	var mode atomic.Int32 // 1=502, 2=non-json
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode.Load() {
		case 1:
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"error":{"message":"upstream gateway 502"}}`))
		case 2:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"sorry I cannot produce json"}}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(mockLLM.Close)

	_, err := settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{
			ID:      "mockfail",
			Name:    "MockFail",
			Kind:    "openai",
			Purpose: "text",
			BaseURL: mockLLM.URL + "/v1",
			Enabled: true,
			Models:  []settings.Model{{ID: "fail-txt", Label: "Fail Txt", Kind: "text"}},
		})
		return nil
	})
	if err != nil {
		t.Fatalf("update settings failed: %v", err)
	}
	_ = secrets.Set("provider:mockfail", "sk-fail")

	h := srv.Handler()

	// 1. Upstream HTTP 502 -> degraded=true, fallbackReason=ai_error, readable aiError
	mode.Store(1)
	rr1 := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/architect", map[string]any{
		"modelRef": "mockfail:fail-txt",
		"messages": []map[string]any{{"role": "user", "content": "帮我做手冲咖啡小红书笔记"}},
	})
	if rr1.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rr1.Code, rr1.Body.String())
	}
	var out1 map[string]any
	if err := json.Unmarshal(rr1.Body.Bytes(), &out1); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if out1["degraded"] != true || out1["fallbackReason"] != "ai_error" || strings.TrimSpace(asString(out1["aiError"])) == "" {
		t.Fatalf("expected degraded ai_error response, got %+v", out1)
	}

	// 2. Upstream non-JSON -> degraded=true, fallbackReason=parse_error
	mode.Store(2)
	rr2 := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/architect", map[string]any{
		"modelRef": "mockfail:fail-txt",
		"messages": []map[string]any{{"role": "user", "content": "帮我做手冲咖啡小红书笔记"}},
	})
	if rr2.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rr2.Code, rr2.Body.String())
	}
	var out2 map[string]any
	if err := json.Unmarshal(rr2.Body.Bytes(), &out2); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if out2["degraded"] != true || out2["fallbackReason"] != "parse_error" || strings.TrimSpace(asString(out2["aiError"])) == "" {
		t.Fatalf("expected degraded parse_error response, got %+v", out2)
	}
}

func TestCanvasArchitectSplitsMultiCharacterReferenceNode(t *testing.T) {
	// 1. Exact couple casting note packed into a single reference node must split into 2 independent turnaround nodes (#639).
	coupleNote := "女生：齐肩黑色短发、圆润鹅蛋脸、笑成月牙的眼睛，奶油白针织开衫配卡其长裙；男生：微卷黑短发、清瘦方脸、细框眼镜，驼色宽松卫衣配深蓝牛仔裤；两人手绘淡彩质感、身形松弛自然。"
	rawNodes := []any{
		map[string]any{
			"id":            "ref_couple",
			"type":          "reference",
			"title":         "第1步 · 双人情侣角色定妆",
			"sourceMode":    "generate",
			"portraitRatio": "16:9",
			"portraitCount": 1,
			"refMode":       "bundle",
			"defaultRole":   "角色长相",
			"defaultNote":   coupleNote,
			"refs":          []any{},
			"x":             36,
			"y":             52,
		},
		map[string]any{
			"id":   "params",
			"type": "parameters",
			"mode": "zip",
			"fields": map[string]any{
				"prompt": []any{"主题：清晨一起吃早餐", "主题：晚饭后散步"},
				"style1": []any{"FD-020"},
			},
			"x": 36,
			"y": 480,
		},
		map[string]any{"id": "output", "type": "output", "repeat": 1, "x": 500, "y": 52},
		map[string]any{"id": "copy1", "type": "copy", "platform": "xiaohongshu", "x": 500, "y": 360},
	}
	rawEdges := []any{
		map[string]any{"id": "e1", "from": "ref_couple", "to": "output"},
		map[string]any{"id": "e2", "from": "ref_couple", "to": "copy1"},
		map[string]any{"id": "e3", "from": "params", "to": "output"},
		map[string]any{"id": "e4", "from": "params", "to": "copy1"},
	}

	outNodes, outEdges := sanitizeArchitectProposalGraph(rawNodes, rawEdges, "custom_graph", "FD-020")
	var refs []map[string]any
	for _, rn := range outNodes {
		nm, _ := rn.(map[string]any)
		if asString(nm["type"]) == "reference" {
			refs = append(refs, nm)
		}
	}
	if len(refs) != 2 {
		t.Fatalf("expected 2 split reference nodes, got %d: %+v", len(refs), refs)
	}
	if asString(refs[0]["title"]) != "第1步 · 「女生」角色定妆" || asString(refs[1]["title"]) != "第1步 · 「男生」角色定妆" {
		t.Fatalf("unexpected split titles: %q, %q", asString(refs[0]["title"]), asString(refs[1]["title"]))
	}
	for _, rn := range refs {
		if asString(rn["portraitRatio"]) != "16:9" || asString(rn["portraitView"]) != "three_view" {
			t.Fatalf("expected 16:9 three_view on %s, got ratio=%q view=%q", asString(rn["id"]), asString(rn["portraitRatio"]), asString(rn["portraitView"]))
		}
		if !strings.Contains(asString(rn["defaultNote"]), "手绘淡彩质感、身形松弛自然") {
			t.Fatalf("expected shared style suffix preserved in %s, got %q", asString(rn["id"]), asString(rn["defaultNote"]))
		}
	}
	edgeCount := map[string]int{}
	for _, re := range outEdges {
		em, _ := re.(map[string]any)
		edgeCount[asString(em["from"])+"->"+asString(em["to"])]++
	}
	for _, rn := range refs {
		id := asString(rn["id"])
		if edgeCount[id+"->output"] != 1 || edgeCount[id+"->copy1"] != 1 {
			t.Fatalf("expected %s wired to both output and copy1, got edges=%+v", id, edgeCount)
		}
	}
	if y0, _ := asCoordFloat(refs[0]["y"]); y0 >= 0 {
		y1, _ := asCoordFloat(refs[1]["y"])
		if y1-y0 < 180 {
			t.Fatalf("expected split nodes spaced vertically, got y0=%v y1=%v", y0, y1)
		}
	}

	// 2. When user explicitly asks for 四视图, ensureIPConsistencyInProposal upgrades split nodes to four_view.
	outNodes4, _ := ensureIPConsistencyInProposal(outNodes, outEdges, "custom_graph", "画情侣日常连载，每个角色先出四视图定妆")
	for _, rn := range outNodes4 {
		nm, _ := rn.(map[string]any)
		if asString(nm["type"]) == "reference" && asString(nm["portraitView"]) != "four_view" {
			t.Fatalf("expected four_view upgrade, got %+v", nm)
		}
	}

	// 3. Single-character attribute list must NOT be split.
	singleAttrs := "发型：齐肩黑色短发、圆润鹅蛋脸；穿搭：奶油白针织开衫配卡其长裙；配饰：细框眼镜"
	if got := parseMultiCharacterCastingNote(singleAttrs); len(got) != 0 {
		t.Fatalf("expected single-character attribute list not to split, got %+v", got)
	}

	// 4. Quoted character names are extracted cleanly.
	quoted := parseMultiCharacterCastingNote("女主「林晚」：25岁温柔长发，身穿米白风衣\n男主「顾沉」：28岁短发金丝眼镜，身穿深灰大衣")
	if len(quoted) != 2 || quoted[0].Name != "林晚" || quoted[1].Name != "顾沉" {
		t.Fatalf("unexpected quoted split: %+v", quoted)
	}

	// 5. Existing reference node that already holds locked refs must NOT be split.
	lockedNodes := []any{
		map[string]any{
			"id":          "ref_locked",
			"type":        "reference",
			"title":       "第1步 · 双人角色定妆",
			"sourceMode":  "generate",
			"defaultNote": coupleNote,
			"refs":        []any{map[string]any{"path": "works/a.png"}},
		},
		map[string]any{"id": "output", "type": "output"},
	}
	lockedOut, _ := sanitizeArchitectProposalGraph(lockedNodes, []any{map[string]any{"from": "ref_locked", "to": "output"}}, "custom_graph", "FD-020")
	refCnt := 0
	for _, rn := range lockedOut {
		if nm, _ := rn.(map[string]any); asString(nm["type"]) == "reference" {
			refCnt++
		}
	}
	if refCnt != 1 {
		t.Fatalf("expected locked reference node not to split, got %d", refCnt)
	}
}
