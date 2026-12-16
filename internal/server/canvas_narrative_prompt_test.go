package server

import (
	"context"
	"strings"
	"testing"
)

func TestCanvasNarrativeFirstPromptsAndSanitizer(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")

	// 1. Canvas Architect system prompt enforces narrative-first rules and forbids visual staging & cover tags.
	archPrompt := srv.buildCanvasArchitectSystemPrompt(context.Background(), 1, nil)
	for _, want := range []string{
		"叙事优先铁律",
		"严禁指挥画面",
		"画面留白可放标题",
		"交给生图模型自主发挥",
	} {
		if !strings.Contains(archPrompt, want) {
			t.Fatalf("canvas architect prompt missing %q", want)
		}
	}

	// 2. Canvas Assistant system prompt enforces the same narrative-first discipline.
	assistPrompt := srv.buildCanvasAssistantPrompt(context.Background(), "做一套成都老巷小面馆小红书 6 张图")
	for _, want := range []string{
		"叙事优先铁律",
		"严禁标注封面",
		"画面留白可放标题",
		"交给生图模型自主发挥",
	} {
		// Accept either "严禁标封面" or "严禁标注封面"
		if want == "严禁标注封面" {
			if !strings.Contains(assistPrompt, "严禁标封面") && !strings.Contains(assistPrompt, "严禁标注封面") {
				t.Fatalf("canvas assistant prompt missing cover-ban clause")
			}
			continue
		}
		if !strings.Contains(assistPrompt, want) {
			t.Fatalf("canvas assistant prompt missing %q", want)
		}
	}

	// 3. stripCanvasNarrativeMetaPrefix cleanly removes redundant LLM role/cover/opening prefixes
	//    while leaving pure narrative body untouched.
	cases := []struct {
		in   string
		want string
	}{
		{
			in:   "主题：开头吸引画面：清晨六点的成都老巷，小面馆刚升起第一缕热气。",
			want: "清晨六点的成都老巷，小面馆刚升起第一缕热气。",
		},
		{
			in:   "小红书封面图：一个人去成都吃小面是什么体验",
			want: "一个人去成都吃小面是什么体验",
		},
		{
			in:   "封面主视觉：成都老巷的早茶与慢生活",
			want: "成都老巷的早茶与慢生活",
		},
		{
			in:   "结尾总结卡：这一趟最难忘的三口味道",
			want: "这一趟最难忘的三口味道",
		},
		{
			in:   "旅游海报主视觉：山川湖海与地标建筑",
			want: "旅游海报主视觉：山川湖海与地标建筑",
		},
	}
	for _, tc := range cases {
		if got := stripCanvasNarrativeMetaPrefix(tc.in); got != tc.want {
			t.Fatalf("stripCanvasNarrativeMetaPrefix(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// 4. Multi-image Canvas normalization strips accidental meta-role prefixes from fields.prompt.
	raw := map[string]any{
		"nodes": []any{
			map[string]any{
				"id":   "params",
				"type": "parameters",
				"mode": "cartesian",
				"fields": map[string]any{
					"prompt": []any{
						"开头吸引画面：清晨六点的成都老巷，小面馆刚升起热气",
						"封面：老板一筷挑起红油挂满的小面",
						"结尾总结卡：离开巷口时嘴里还留着花椒香",
					},
					"style1": []any{"FB-034"},
				},
			},
			map[string]any{"id": "out", "type": "output", "repeat": 1},
		},
		"edges": []any{map[string]any{"id": "e1", "from": "params", "to": "out"}},
	}
	norm := normalizeCanvasAssistantResponse("帮我做小红书成都小面馆 3 张图", raw)
	nodes := norm["nodes"].([]any)
	paramsNode := nodes[0].(map[string]any)
	fields := paramsNode["fields"].(map[string]any)
	prompts, _ := toNonEmptyStringSlice(fields["prompt"])
	if len(prompts) != 3 {
		t.Fatalf("expected 3 prompts, got %#v", prompts)
	}
	for _, p := range prompts {
		for _, banned := range []string{"开头吸引画面：", "封面：", "结尾总结卡："} {
			if strings.HasPrefix(p, banned) {
				t.Fatalf("normalized prompt still has banned prefix %q: %q", banned, p)
			}
		}
	}
}
