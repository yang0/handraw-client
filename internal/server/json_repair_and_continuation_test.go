package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/yang0/handraw-client/internal/providers"
)

func TestUniversalJSONExtractAndRepair(t *testing.T) {
	// 1. Leaked <think> block containing stray braces + markdown fences + trailing comma + raw newline in string
	raw := "<think>先分析一下角色 {韩立} 和 [七玄门] 的结构...</think>\n```json\n{\n  \"storyCore\": \"少年进山门\n开启修仙路\",\n  \"bible\": {\n    \"title\": \"测试小说\",\n    \"characters\": [{\"id\":\"char_1\",\"name\":\"韩立\",\"appearance\":\"粗布衣\",}],\n  },\n  \"episodes\": [{\"topic\":\"第一章\",\"imageCount\":7,}],\n}\n```\n希望这个 JSON 对你有帮助！"
	repaired, ok := extractAndRepairJSON(raw)
	if !ok {
		t.Fatalf("expected extractAndRepairJSON to succeed, got ok=false cand=%q", repaired)
	}
	parsed, err := parseNovelAnalyzeResponse(repaired)
	if err != nil {
		t.Fatalf("expected parseNovelAnalyzeResponse to succeed on repaired JSON: %v", err)
	}
	if parsed.Bible.Title != "测试小说" || len(parsed.Bible.Characters) != 1 || len(parsed.Episodes) != 1 {
		t.Fatalf("unexpected parsed content: %+v", parsed)
	}

	// 2. Unescaped interior ASCII double quotes inside a Chinese dialogue string value
	rawQuotes := `{"storyCore":"三叔说"进七玄门每月一两银子"，少年点头。","bible":{"title":"山村少年","characters":[{"id":"char_1","name":"韩立"}]},"episodes":[{"topic":"出发","imageCount":6}]}`
	repairedQ, okQ := extractAndRepairJSON(rawQuotes)
	if !okQ {
		t.Fatalf("expected unescaped interior quotes to be repaired, got cand=%q", repairedQ)
	}
	parsedQ, errQ := parseNovelAnalyzeResponse(repairedQ)
	if errQ != nil || !strings.Contains(parsedQ.StoryCore, "进七玄门") {
		t.Fatalf("expected quote-repaired JSON to parse cleanly: err=%v parsed=%+v", errQ, parsedQ)
	}

	// 3. Severely truncated JSON (only storyCore, missing bible & episodes) must be detected as truncated and rejected by parseNovelAnalyzeResponse
	trunc := `{"storyCore":"我十岁这年，三叔说动我爹带我出山村。","`
	if !isTruncatedJSONText(trunc, "length") {
		t.Fatalf("expected truncated JSON to be detected by isTruncatedJSONText")
	}
	if _, err := parseNovelAnalyzeResponse(trunc); err == nil {
		t.Fatalf("expected truncated storyCore-only stub to fail parseNovelAnalyzeResponse")
	}

	// 4. Overlap-deduplicating continuation stitcher
	part1 := `{"storyCore":"开篇悬念","bible":{"title":"试药","characters":[{"id":"char_1","name":"韩`
	part2 := `name":"韩立","appearance":"素青布衫"}]},"episodes":[{"topic":"深夜试药","imageCount":7}]}`
	stitched := stitchContinuedJSON(part1, part2)
	if !json.Valid([]byte(stitched)) {
		t.Fatalf("expected stitched JSON to be valid, got: %s", stitched)
	}
}

func TestHostChatAutoContinuationRecoversTruncatedJSONUniversally(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")

	var mu sync.Mutex
	var callCount int
	var receivedMaxTokens []int
	var receivedJSONModes []bool

	modelRef := registerMockBatchTextProvider(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		var req struct {
			MaxTokens      int            `json:"max_tokens"`
			ResponseFormat map[string]any `json:"response_format"`
			Messages       []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)

		mu.Lock()
		callCount++
		turn := callCount
		receivedMaxTokens = append(receivedMaxTokens, req.MaxTokens)
		receivedJSONModes = append(receivedJSONModes, req.ResponseFormat != nil)
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		if turn == 1 {
			// Turn 1: simulates hitting token limit right after storyCore (exact failure mode reported by user!)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{
					"finish_reason": "length",
					"message": map[string]any{
						"content": `{"storyCore":"少年被带出山村踏入未知修仙路。","`,
					},
				}},
			})
			return
		}
		// Turn 2: continuation turn (JSONMode must be false!) seamlessly finishes the JSON!
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"finish_reason": "stop",
				"message": map[string]any{
					"content": `pacingReason":"一章核心冲突紧凑拆1集","bible":{"title":"山村修仙","characters":[{"id":"char_1","name":"韩立","roleTag":"男主","appearance":"粗布少年"}]},"episodes":[{"topic":"进山门","sourceExcerpt":"三叔带少年走出山村。","imageCount":7}]}`,
				},
			}},
		})
	})

	res, err := srv.executeHostChatWithJSONFallback(context.Background(), hostChatRequest{
		ModelRef:   modelRef,
		Scene:      "canvas",
		Capability: "text",
		System:     "只输出 JSON",
		Messages:   []providers.ChatMessage{{Role: "user", Content: "请分析这段内容"}},
		JSONMode:   true,
	})
	if err != nil {
		t.Fatalf("executeHostChatWithJSONFallback failed: %v", err)
	}
	if callCount != 2 {
		t.Fatalf("expected 2 calls (initial + 1 auto-continuation), got %d", callCount)
	}
	if receivedMaxTokens[0] < 8192 {
		t.Fatalf("expected generous default MaxTokens >= 8192 for JSONMode, got %d", receivedMaxTokens[0])
	}
	if !receivedJSONModes[0] || receivedJSONModes[1] {
		t.Fatalf("expected JSONMode true on turn 1 and false on continuation turn 2, got %v", receivedJSONModes)
	}
	fullText := asString(res["text"])
	parsed, pErr := parseNovelAnalyzeResponse(fullText)
	if pErr != nil {
		t.Fatalf("expected stitched response to parse cleanly, err=%v text=%s", pErr, fullText)
	}
	if parsed.Bible.Title != "山村修仙" || len(parsed.Episodes) != 1 || parsed.Episodes[0].Topic != "进山门" {
		t.Fatalf("unexpected stitched parsed result: %+v", parsed)
	}
}

func TestNovelAnalyzeRecoversFromBrokenJSONModeRelayViaFallback(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	var mu sync.Mutex
	var jsonModeHistory []bool

	modelRef := registerMockBatchTextProvider(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		var req struct {
			ResponseFormat map[string]any `json:"response_format"`
			Messages       []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		isCont := false
		for _, m := range req.Messages {
			if m.Role == "user" && strings.Contains(m.Content, "无缝续写剩余 JSON") {
				isCont = true
			}
		}

		mu.Lock()
		jsonModeHistory = append(jsonModeHistory, req.ResponseFormat != nil)
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		if req.ResponseFormat != nil {
			// Simulate a relay whose response_format=json_object silently truncates output
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{
					"finish_reason": "stop",
					"message": map[string]any{
						"content": `{"storyCore":"被强制 json_object 截断的输出","`,
					},
				}},
			})
			return
		}
		if isCont {
			// Simulate continuation also returning empty so retry with JSONMode=false is exercised!
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{
					"finish_reason": "stop",
					"message":       map[string]any{"content": ""},
				}},
			})
			return
		}
		// When JSONMode=false on retry, model outputs complete valid JSON!
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"finish_reason": "stop",
				"message": map[string]any{
					"content": `{"storyCore":"少年告别山村踏上宗门试炼之路","pacingReason":"拆1集","bible":{"title":"山门试炼","genre":"古风仙侠","characters":[{"id":"char_1","name":"韩立","roleTag":"男主","appearance":"粗布短褐"}],"scenes":[{"id":"scene_1","name":"山村土路","description":"清晨薄雾山路"}]},"episodes":[{"topic":"告别山村踏上试炼路","sourceExcerpt":"三叔带着十岁少年踏出山村。","imageCount":6}]}`,
				},
			}},
		})
	})

	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/analyze", map[string]any{
		"title":     "山门试炼",
		"text":      "我十岁这年，三叔用七玄门内门弟子每月一两银子的承诺说动我爹，把我带出山村。清晨的山路上雾气弥漫，爹娘站在村口挥手，我背着小包袱回头看了一眼土墙茅屋，跟着三叔走向远处的群山。",
		"splitMode": "single",
		"modelRef":  modelRef,
	})
	if rr.Code != 200 {
		t.Fatalf("expected /api/canvas/novel/analyze to recover via JSONMode=false retry, got %d %s", rr.Code, rr.Body.String())
	}
	if len(jsonModeHistory) < 2 || !jsonModeHistory[0] || jsonModeHistory[len(jsonModeHistory)-1] {
		t.Fatalf("expected initial JSONMode=true then fallback JSONMode=false, history=%v", jsonModeHistory)
	}
}

func TestSanitizeJSONSyntaxInteriorQuotesAndInvalidEscapes(t *testing.T) {
	// 1. Unescaped ASCII quotes followed by comma + Chinese text, or colon inside value string (#933).
	rawCommaColon := `{
  "primaryPick": {
    "coverTitle": "实测"免费领", 坑有多深？",
    "hardReason": "正文出现"X": 空泛无实操, 且路径 C:\Users\demo\~test 包含非法转义 \'foo\'"
  },
  "rejected": [
    {"title": "包含大括号"}的句子", "reason": "命中红线"营销号", 直接淘汰", "fatalLight": "visualizable"}
  ]
}`
	repaired, ok := extractAndRepairJSON(rawCommaColon)
	if !ok {
		t.Fatalf("expected extractAndRepairJSON to repair interior quotes/escapes, got ok=false cand=%q", repaired)
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(repaired), &obj); err != nil {
		t.Fatalf("expected valid JSON after repair: %v\nrepaired=%s", err, repaired)
	}
	pk, _ := obj["primaryPick"].(map[string]any)
	if !strings.Contains(asString(pk["coverTitle"]), "免费领") {
		t.Fatalf("unexpected coverTitle: %v", pk["coverTitle"])
	}
	if !strings.Contains(asString(pk["hardReason"]), "空泛无实操") {
		t.Fatalf("unexpected hardReason: %v", pk["hardReason"])
	}
	rej, _ := obj["rejected"].([]any)
	if len(rej) != 1 {
		t.Fatalf("expected 1 rejected item, got %v", rej)
	}
}
