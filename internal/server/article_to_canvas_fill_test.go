package server

import (
	"strings"
	"testing"
)

func TestArticleToCanvasSlotFillSourceContent(t *testing.T) {
	longBody := strings.Repeat("这是文章中的真实案例与核心观点。", 500) // > 6000 runes
	req := canvasSlotFillRequest{
		PresetID:       "single_post",
		Topic:          "普通人如何建立写作护城河",
		SourceContent:  longBody,
		CharacterCount: 0,
		PageCount:      6,
		Ratio:          "3:4",
		Platform:       "xiaohongshu",
	}
	clampCanvasSlotFillReq(&req)
	if len([]rune(req.SourceContent)) != 6000 {
		t.Fatalf("expected SourceContent truncated to 6000 runes, got %d", len([]rune(req.SourceContent)))
	}
	if req.Topic != "普通人如何建立写作护城河" {
		t.Fatalf("expected Topic preserved cleanly, got %q", req.Topic)
	}

	prompt := buildCanvasSlotFillPrompt(req)
	if !strings.Contains(prompt, "【原文参考材料") || !strings.Contains(prompt, "这是文章中的真实案例与核心观点。") {
		t.Fatalf("expected prompt to include article source content section")
	}

	// ensureSlotTopicSelfContained must never inject SourceContent into per-page topics.
	pageTopic := ensureSlotTopicSelfContained("清晨书桌前写作", req.Topic, nil)
	if strings.Contains(pageTopic, "这是文章中的真实案例") {
		t.Fatalf("per-page topic must not include raw SourceContent: %s", pageTopic)
	}

	// role_series (漫画型图文笔记) must still enforce story-only layouts (no SC-001 / IG-*).
	comicReq := canvasSlotFillRequest{
		PresetID:       "role_series",
		Topic:          "社恐新人第一天上班",
		SourceContent:  "小陈背着双肩包走进公司，紧张得手心出汗。",
		CharacterCount: 1,
		PageCount:      6,
		Ratio:          "3:4",
		Platform:       "xiaohongshu",
	}
	clampCanvasSlotFillReq(&comicReq)
	comicPrompt := buildCanvasSlotFillPrompt(comicReq)
	if !strings.Contains(comicPrompt, "严禁使用 SC-001 封面卡或 IG-* 干货信息图") {
		t.Fatalf("expected role_series prompt to forbid cover/IG layouts")
	}
	if !strings.Contains(comicPrompt, "【原文参考材料") {
		t.Fatalf("expected role_series prompt to include source content section")
	}

	// normalizeSlotFillResult must replace invalid cover/IG layouts in role_series.
	var s Server
	res := s.normalizeSlotFillResult(comicReq, &canvasSlotFillResult{
		Title:      "社恐入职日记",
		Characters: []canvasSlotCharacter{{Name: "小陈", Appearance: "短发格子衬衫双肩包男生"}},
		Pages: []canvasSlotPage{
			{Topic: "小陈背着双肩包站在写字楼玻璃门前深呼吸", Copy: "第一天上班", Layout: "SC-001"},
			{Topic: "小陈坐在工位上双手紧握水杯不敢抬头看同事", Copy: "不敢说话", Layout: "IG-007"},
		},
	})
	for i, pg := range res.Pages {
		if pg.Layout == "SC-001" || strings.HasPrefix(pg.Layout, "IG-") {
			t.Fatalf("page %d kept disallowed comic layout %q", i, pg.Layout)
		}
	}
}
