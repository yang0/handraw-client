package server

import (
	"context"
	"strings"
	"testing"
)

func TestCanvasNarrativeThemeDescriptionPrompts(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")

	archPrompt := srv.buildCanvasArchitectSystemPrompt(context.Background(), 1, nil)
	for _, want := range []string{
		"主题与文案叙事规则",
		"不要拆到单独的 fields.text 字段",
		"结合所选画风和图型自主发挥",
		"不用写这张图片是否是封面",
		"画面留白可放标题",
		"文案：来成都的第一口烟火气",
	} {
		if !strings.Contains(archPrompt, want) {
			t.Fatalf("canvas architect prompt missing %q", want)
		}
	}

	assistPrompt := srv.buildCanvasAssistantPrompt(context.Background(), "做一套成都老巷小面馆小红书 6 张图")
	for _, want := range []string{
		"主题与文案叙事规则",
		"不要拆到单独的 fields.text 字段",
		"结合所选画风和图型自行发挥",
		"不用写这张图片是否是封面",
		"画面留白可放标题",
		"文案：来成都的第一口烟火气",
	} {
		if !strings.Contains(assistPrompt, want) {
			t.Fatalf("canvas assistant prompt missing %q", want)
		}
	}

	got := extractPromptCandidateText(map[string]any{
		"theme": "清晨六点的天津老街，绿豆面煎饼摊的鏊子刚热起来，天津人的一天从这一口开始。",
		"copy":  "天津早点的灵魂，藏在清晨六点的煎饼摊里",
	})
	want := "主题：清晨六点的天津老街，绿豆面煎饼摊的鏊子刚热起来，天津人的一天从这一口开始。\n文案：天津早点的灵魂，藏在清晨六点的煎饼摊里"
	if got != want {
		t.Fatalf("unexpected extracted theme+copy: got %q, want %q", got, want)
	}
}
