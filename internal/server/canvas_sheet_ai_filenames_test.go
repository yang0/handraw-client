package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestCanvasSheetAIFilenamesSanitizeDedupeAndOnlyEmpty(t *testing.T) {
	srv := &Server{}
	var seenPrompt string
	mockChat := func(_ context.Context, req hostChatRequest) (map[string]any, error) {
		if len(req.Messages) > 0 {
			seenPrompt = asString(req.Messages[0].Content)
		}
		return map[string]any{
			"text": "```json\n{\"items\":[" +
				"{\"id\":\"r1\",\"fileName\":\"20261224_雨夜/书店:猫.png\"}," +
				"{\"id\":\"r3\",\"fileName\":\"20261224_雨夜/书店:猫.webp\"}," +
				"{\"id\":\"r4\",\"fileName\":\"已定名\"}" +
				"]}\n```",
		}, nil
	}

	res, err := srv.runCanvasSheetAIFilenames(context.Background(), canvasSheetAIFilenamesReq{
		Rule:      "日期加提示词关键词",
		Today:     "2026-12-24",
		OnlyEmpty: true,
		Rows: []canvasSheetAIFilenameRow{
			{ID: "r1", Index: 1, Prompt: "雨夜书店窗边的橘猫"},
			{ID: "r2", Index: 2, Prompt: "清晨咖啡馆", CurrentFileName: "已定名"},
			{ID: "r3", Index: 3, Prompt: "雨夜书店另一只猫"},
			{ID: "r4", Index: 4, Prompt: "冲突测试"},
		},
	}, mockChat)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(seenPrompt, "20261224") || !strings.Contains(seenPrompt, "日期加提示词关键词") {
		t.Fatalf("expected date and rule in prompt, got: %s", seenPrompt)
	}
	if strings.Contains(seenPrompt, "清晨咖啡馆") {
		t.Fatalf("onlyEmpty=true should skip already named row r2")
	}

	items, ok := res["items"].([]canvasSheetAIFilenameItem)
	if !ok {
		t.Fatalf("expected []canvasSheetAIFilenameItem, got %T", res["items"])
	}
	if len(items) != 3 {
		t.Fatalf("expected 3 generated items, got %d: %+v", len(items), items)
	}
	if items[0].ID != "r1" || strings.ContainsAny(items[0].FileName, `\/:.`) {
		t.Fatalf("r1 should strip extension and illegal chars, got %+v", items[0])
	}
	if items[1].ID != "r3" || items[1].FileName == items[0].FileName || !strings.HasSuffix(items[1].FileName, "_02") {
		t.Fatalf("r3 should deduplicate against r1 with _02 suffix, got %+v", items[1])
	}
	if items[2].ID != "r4" || items[2].FileName != "已定名_02" {
		t.Fatalf("r4 should deduplicate against preserved r2 name '已定名', got %+v", items[2])
	}
	if res["skipped"] != 1 {
		t.Fatalf("expected skipped=1, got %v", res["skipped"])
	}
}

func TestCanvasSheetAIFilenamesChunking(t *testing.T) {
	srv := &Server{}
	rows := make([]canvasSheetAIFilenameRow, 65)
	for i := range rows {
		rows[i] = canvasSheetAIFilenameRow{
			ID:     fmt.Sprintf("row_%03d", i+1),
			Index:  i + 1,
			Prompt: fmt.Sprintf("测试场景 %d", i+1),
		}
	}
	callCount := 0
	mockChat := func(_ context.Context, req hostChatRequest) (map[string]any, error) {
		callCount++
		start := (callCount - 1) * canvasSheetAINameChunkSize
		end := start + canvasSheetAINameChunkSize
		if end > len(rows) {
			end = len(rows)
		}
		var list []map[string]string
		for i := start; i < end; i++ {
			list = append(list, map[string]string{
				"id":       rows[i].ID,
				"fileName": fmt.Sprintf("scene_%03d", i+1),
			})
		}
		b, _ := json.Marshal(map[string]any{"items": list})
		return map[string]any{"text": string(b)}, nil
	}

	res, err := srv.runCanvasSheetAIFilenames(context.Background(), canvasSheetAIFilenamesReq{
		Rule: "英文scene加编号",
		Rows: rows,
	}, mockChat)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if callCount != 2 {
		t.Fatalf("expected 2 chunked calls for 65 rows, got %d", callCount)
	}
	items := res["items"].([]canvasSheetAIFilenameItem)
	if len(items) != 65 {
		t.Fatalf("expected 65 items, got %d", len(items))
	}
}

func TestCanvasSheetAIFilenamesValidation(t *testing.T) {
	srv := &Server{}
	if _, err := srv.runCanvasSheetAIFilenames(context.Background(), canvasSheetAIFilenamesReq{}, nil); err == nil {
		t.Fatalf("expected error on empty rows")
	}

	// All rows already named with OnlyEmpty=true should succeed with 0 calls
	called := false
	res, err := srv.runCanvasSheetAIFilenames(context.Background(), canvasSheetAIFilenamesReq{
		OnlyEmpty: true,
		Rows:      []canvasSheetAIFilenameRow{{ID: "r1", CurrentFileName: "keep_me"}},
	}, func(context.Context, hostChatRequest) (map[string]any, error) {
		called = true
		return nil, nil
	})
	if err != nil || called {
		t.Fatalf("expected immediate no-op when all rows already named, err=%v called=%v", err, called)
	}
	if res["updated"] != 0 || res["skipped"] != 1 {
		t.Fatalf("unexpected no-op stats: %+v", res)
	}
}
