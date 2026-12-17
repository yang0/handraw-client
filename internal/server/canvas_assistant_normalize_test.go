package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestNormalizeCanvasAssistantSingleImageMergesSplitPrompt(t *testing.T) {
	// Exact repro from user report (#232): user asks for 1 image, LLM splits
	// subject + style + composition/whitespace into 3 prompt entries.
	raw := map[string]any{
		"title": "旅游手绘海报",
		"nodes": []any{
			map[string]any{
				"id":   "params",
				"type": "parameters",
				"mode": "cartesian",
				"fields": map[string]any{
					"prompt": []any{
						"旅游海报主视觉：目的地风景全景，山川湖海与地标建筑",
						"手绘插画风格，柔和水彩质感与细腻线条",
						"画面留白干净，构图简洁，主次分明，无多余装饰",
					},
					"style1": []any{"FA-001", "FB-002"},
					"layout": []any{"SC-008"},
					"ratio":  []any{"3:4"},
					"mode":   []any{"graphic-text"},
				},
			},
			map[string]any{
				"id":     "output",
				"type":   "output",
				"repeat": 2,
			},
		},
	}

	got := normalizeCanvasAssistantResponse("帮我做一张旅游海报，手绘插画风格，画面留白干净", raw)
	nodes := got["nodes"].([]any)
	params := nodes[0].(map[string]any)
	fields := params["fields"].(map[string]any)

	prompts, ok := fields["prompt"].([]string)
	if !ok || len(prompts) != 1 {
		t.Fatalf("expected 1 merged prompt for single-image request, got %#v", fields["prompt"])
	}
	if !strings.Contains(prompts[0], "旅游海报主视觉") || !strings.Contains(prompts[0], "手绘插画风格") || !strings.Contains(prompts[0], "画面留白干净") {
		t.Fatalf("merged prompt lost content: %q", prompts[0])
	}
	styles, ok := fields["style1"].([]string)
	if !ok || len(styles) != 1 || styles[0] != "FA-001" {
		t.Fatalf("expected single style1 for single-image request, got %#v", fields["style1"])
	}
	out := nodes[1].(map[string]any)
	if out["repeat"] != 1 {
		t.Fatalf("expected output repeat=1, got %#v", out["repeat"])
	}
}

func TestNormalizeCanvasAssistantImplicitSingleMergesModifierClauses(t *testing.T) {
	// Even without explicitly typing "一张", splitting style/composition clauses
	// into separate prompt items should be collapsed back into 1 prompt.
	raw := map[string]any{
		"raw": json.RawMessage(`{
			"title": "咖啡馆插画",
			"nodes": [{
				"id": "params",
				"type": "parameters",
				"fields": {
					"prompt": [
						"街角咖啡馆窗边，热拿铁与翻开的笔记本",
						"手绘水彩风格，温暖细腻线条与纸面质感",
						"构图简洁留白，暖色调自然光影"
					],
					"style1": ["FA-001"]
				}
			}]
		}`),
	}

	got := normalizeCanvasAssistantResponse("街角咖啡馆窗边热拿铁与笔记本，水彩手绘构图简洁", raw)
	inner, ok := got["raw"].(map[string]any)
	if !ok {
		t.Fatalf("expected raw to be decoded & normalized, got %T", got["raw"])
	}
	nodes := inner["nodes"].([]any)
	fields := nodes[0].(map[string]any)["fields"].(map[string]any)
	prompts, ok := fields["prompt"].([]string)
	if !ok || len(prompts) != 1 {
		t.Fatalf("expected 1 merged prompt when clauses are style/composition modifiers, got %#v", fields["prompt"])
	}
}

func TestNormalizeCanvasAssistantPreservesMultiImageSeries(t *testing.T) {
	raw := map[string]any{
		"title": "小红书手冲咖啡 4 页指南",
		"nodes": []any{
			map[string]any{
				"id":   "params",
				"type": "parameters",
				"fields": map[string]any{
					"prompt": []any{
						"封面：3分钟学会手冲咖啡",
						"步骤1：磨豆与水温控制",
						"步骤2：闷蒸与分段注水",
						"总结：新手避坑清单",
					},
					"style1": []any{"FA-001"},
				},
			},
			map[string]any{
				"id":     "output",
				"type":   "output",
				"repeat": 1,
			},
		},
	}

	got := normalizeCanvasAssistantResponse("帮我做一套4张小红书图文笔记，介绍手冲咖啡教程", raw)
	nodes := got["nodes"].([]any)
	fields := nodes[0].(map[string]any)["fields"].(map[string]any)
	prompts, ok := toNonEmptyStringSlice(fields["prompt"])
	if !ok || len(prompts) != 4 {
		t.Fatalf("expected 4 prompts preserved for explicit multi-image series, got %#v", fields["prompt"])
	}
}

func TestCanvasAssistantLocalFallbackSingleImage(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/assistant", map[string]any{
		"prompt": "帮我做一张海边日落的手绘明信片",
	})
	if rr.Code != 200 {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		Source string           `json:"source"`
		Nodes  []map[string]any `json:"nodes"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Source != "local" {
		t.Fatalf("expected local fallback in test server, got %q", resp.Source)
	}
	if len(resp.Nodes) < 2 {
		t.Fatalf("expected parameters + output nodes, got %+v", resp.Nodes)
	}
	fields, _ := resp.Nodes[0]["fields"].(map[string]any)
	prompts, _ := toNonEmptyStringSlice(fields["prompt"])
	if len(prompts) != 1 {
		t.Fatalf("expected single prompt in local fallback for single-image request, got %#v", prompts)
	}
}

func TestNormalizeCanvasAssistant6ImagesParallelPromptAndTextSwitchesToZip(t *testing.T) {
	// Repro #251 Case A: user asks for 6 Xiaohongshu images; LLM returns 6 prompts + 6 texts
	// with mode="cartesian", which would otherwise explode to 6×6=36 images.
	raw := map[string]any{
		"title": "小红书手冲咖啡6张图",
		"nodes": []any{
			map[string]any{
				"id":   "params",
				"type": "parameters",
				"mode": "cartesian",
				"fields": map[string]any{
					"prompt": []any{"图1 封面", "图2 磨豆", "图3 水温", "图4 闷蒸", "图5 注水", "图6 总结"},
					"text":   []any{"封面标题", "磨豆粗细", "水温92℃", "闷蒸30秒", "分段注水", "一图收藏"},
					"style1": []any{"FA-001", "FA-001", "FA-001", "FA-001", "FA-001", "FA-001"},
					"layout": []any{"SC-008"},
					"ratio":  []any{"3:4"},
				},
			},
			map[string]any{
				"id":     "output",
				"type":   "output",
				"mode":   "cartesian",
				"repeat": 6, // LLM also mistakenly set repeat=6 -> would be 36*6!
			},
		},
		"edges": []any{
			map[string]any{"id": "e1", "from": "params", "to": "output"},
			map[string]any{"id": "e2", "from": "params", "to": "output"}, // duplicate edge
		},
	}

	got := normalizeCanvasAssistantResponse("帮我做小红书风格6张图", raw)
	nodes := got["nodes"].([]any)
	edges := got["edges"].([]any)
	if len(edges) != 1 {
		t.Fatalf("expected duplicate edge collapsed to 1, got %d", len(edges))
	}
	params := nodes[0].(map[string]any)
	if params["mode"] != "zip" {
		t.Fatalf("expected parameters mode switched to zip (6 images, not 36), got %#v", params["mode"])
	}
	fields := params["fields"].(map[string]any)
	styles, _ := toNonEmptyStringSlice(fields["style1"])
	if len(styles) != 1 || styles[0] != "FA-001" {
		t.Fatalf("expected constant style1 array collapsed to 1, got %#v", fields["style1"])
	}
	out := nodes[1].(map[string]any)
	if asIntCount(out["repeat"], 0) != 1 {
		t.Fatalf("expected accidental output.repeat=6 reset to 1, got %#v", out["repeat"])
	}
}

func TestNormalizeCanvasAssistant6ImagesSeparateParameterNodesSwitchesOutputToZip(t *testing.T) {
	// Repro #251 Case B: two separate parameter nodes (6 prompts + 6 layouts) wired into output with cartesian.
	raw := map[string]any{
		"nodes": []any{
			map[string]any{"id": "p1", "type": "parameter", "parameter": "prompt", "values": []any{"1", "2", "3", "4", "5", "6"}},
			map[string]any{"id": "p2", "type": "parameter", "parameter": "layout", "values": []any{"SC-001", "SC-002", "SC-003", "SC-004", "SC-005", "SC-006"}},
			map[string]any{"id": "out", "type": "output", "mode": "cartesian", "repeat": 1},
		},
		"edges": []any{
			map[string]any{"id": "e1", "from": "p1", "to": "out"},
			map[string]any{"id": "e2", "from": "p2", "to": "out"},
		},
	}

	got := normalizeCanvasAssistantResponse("帮我做小红书风格6张图", raw)
	out := got["nodes"].([]any)[2].(map[string]any)
	if out["mode"] != "zip" {
		t.Fatalf("expected output mode switched to zip for equal-length parallel parameter nodes, got %#v", out["mode"])
	}
}

func TestNormalizeCanvasAssistantPreservesExplicitMatrixComparison(t *testing.T) {
	// Legitimate matrix comparison ("对比 2 种画风 × 3 个主题") must stay cartesian (6 images).
	raw := map[string]any{
		"nodes": []any{
			map[string]any{
				"id":   "params",
				"type": "parameters",
				"mode": "cartesian",
				"fields": map[string]any{
					"prompt": []any{"咖啡馆", "书店", "公园"},
					"style1": []any{"FA-001", "FB-002", "FA-001"},
				},
			},
			map[string]any{"id": "out", "type": "output", "mode": "cartesian", "repeat": 1},
		},
		"edges": []any{
			map[string]any{"id": "e1", "from": "params", "to": "out"},
		},
	}

	got := normalizeCanvasAssistantResponse("帮我对比2种画风在3个场景下的效果", raw)
	params := got["nodes"].([]any)[0].(map[string]any)
	if params["mode"] != "cartesian" {
		t.Fatalf("expected cartesian preserved for explicit matrix comparison, got %#v", params["mode"])
	}
	styles, _ := toNonEmptyStringSlice(params["fields"].(map[string]any)["style1"])
	if len(styles) != 2 {
		t.Fatalf("expected duplicate style1 deduped to 2 distinct styles, got %#v", styles)
	}
}

func TestCanvasAssistantLocalFallbackHonorsExplicit6Images(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/assistant", map[string]any{
		"prompt": "帮我做小红书风格6张图，主题是周末居家整理",
	})
	if rr.Code != 200 {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		Source string           `json:"source"`
		Nodes  []map[string]any `json:"nodes"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	fields, _ := resp.Nodes[0]["fields"].(map[string]any)
	prompts, _ := toNonEmptyStringSlice(fields["prompt"])
	if len(prompts) != 6 {
		t.Fatalf("expected 6 prompts in local fallback for 6-image request, got %d (%#v)", len(prompts), prompts)
	}
}

func TestNormalizeCanvasAssistantResetsSinglePromptRepeat8(t *testing.T) {
	// Repro #638: LLM outputs 1 prompt + output.repeat=8 for "做8张连载插画" (no repeat intent).
	raw := map[string]any{
		"nodes": []any{
			map[string]any{
				"id":   "params",
				"type": "parameters",
				"mode": "cartesian",
				"fields": map[string]any{
					"prompt": []any{"结婚第7天，我还是没喊出「老公」"},
					"style1": []any{"FA-013"},
				},
			},
			map[string]any{"id": "out", "type": "output", "mode": "cartesian", "repeat": 8},
		},
		"edges": []any{
			map[string]any{"id": "e1", "from": "params", "to": "out"},
		},
	}

	got := normalizeCanvasAssistantResponse("结婚第7天，我还是没喊出「老公」，帮我做8张固定角色多场景插画", raw)
	out := got["nodes"].([]any)[1].(map[string]any)
	if asIntCount(out["repeat"], 0) != 1 {
		t.Fatalf("expected single-prompt output.repeat=8 reset to 1, got %#v", out["repeat"])
	}
}
