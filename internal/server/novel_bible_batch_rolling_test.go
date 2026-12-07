package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/settings"
)

func buildMultiChapterTestNovel(chapterCount int) string {
	var sb strings.Builder
	for i := 1; i <= chapterCount; i++ {
		sb.WriteString(fmt.Sprintf("第%d章 山门风云%d\n", i, i))
		sb.WriteString(fmt.Sprintf("韩立在第%d章背着药篓走过七玄门青石阶，身旁跟着张铁，怀里揣着一只神秘绿瓶。", i))
		// Add enough narrative text so normal vs compact budget differences are observable.
		sb.WriteString(strings.Repeat(fmt.Sprintf("山风掠过第%d章松林石阶，药香与尘土交织，少年眼神沉静。", i), 45))
		sb.WriteString("\n\n")
	}
	return sb.String()
}

func registerMockBatchTextProvider(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	mockAPI := httptest.NewServer(handler)
	t.Cleanup(mockAPI.Close)

	providerID := fmt.Sprintf("mockbatch_%d", time.Now().UnixNano())
	_, err := settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{
			ID:      providerID,
			Name:    "MockBatchText",
			Kind:    "openai",
			Purpose: "text",
			BaseURL: mockAPI.URL + "/v1",
			Enabled: true,
			Models: []settings.Model{
				{ID: "fast-text", Label: "Fast Text", Kind: "text"},
			},
		})
		return nil
	})
	if err != nil {
		t.Fatalf("register mock provider failed: %v", err)
	}
	_ = secrets.Set("provider:"+providerID, "sk-batch-test")
	return providerID + ":fast-text"
}

var segIdxLineRe = regexp.MustCompile(`segmentIndex=(\d+)`)

func extractTargetSegIndicesFromPrompt(userMsg string) []int {
	line := ""
	for _, l := range strings.Split(userMsg, "\n") {
		if strings.HasPrefix(l, "【本次规划目标章节】") {
			line = l
			break
		}
	}
	matches := segIdxLineRe.FindAllStringSubmatch(line, -1)
	out := make([]int, 0, len(matches))
	for _, m := range matches {
		var idx int
		_, _ = fmt.Sscanf(m[1], "%d", &idx)
		out = append(out, idx)
	}
	return out
}

func TestNovelBibleBatchRollingWindowsAcrossManyChapters(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	var mu sync.Mutex
	var prompts []string
	var callTargets [][]int

	modelRef := registerMockBatchTextProvider(t, func(w http.ResponseWriter, r *http.Request) {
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
		userMsg := ""
		isContinuation := false
		for _, m := range req.Messages {
			if m.Role == "user" {
				if strings.Contains(m.Content, "无缝续写剩余 JSON") {
					isContinuation = true
				} else if userMsg == "" {
					userMsg = m.Content
				}
			}
		}
		if isContinuation {
			// Return empty on continuation so this test specifically exercises compact fallback retry.
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{"message": map[string]any{"content": ""}}},
			})
			return
		}
		targets := extractTargetSegIndicesFromPrompt(userMsg)
		mu.Lock()
		prompts = append(prompts, userMsg)
		callTargets = append(callTargets, targets)
		mu.Unlock()

		var schedules []map[string]any
		for _, segIdx := range targets {
			lookID := "look_1"
			lookLabel := "村野粗布少年"
			if segIdx >= 4 {
				lookID = "new_look_2"
				lookLabel = "神手谷青袍弟子"
			}
			schedules = append(schedules, map[string]any{
				"segmentIndex": segIdx,
				"chapterTitle": fmt.Sprintf("第%d章 山门风云%d", segIdx+1, segIdx+1),
				"directives": []map[string]any{
					{
						"characterId":   "new_char_1",
						"characterName": "韩立",
						"lookId":        lookID,
						"lookLabel":     lookLabel,
						"reason":        fmt.Sprintf("第%d章延续造型", segIdx+1),
					},
				},
				"endState": map[string]any{
					"location":       fmt.Sprintf("七玄门外门石阶_%d", segIdx+1),
					"timeNote":       fmt.Sprintf("第%d章黄昏", segIdx+1),
					"summary":        fmt.Sprintf("第%d章收束在石阶口", segIdx+1),
					"characterLooks": map[string]string{"韩立": lookID + ":" + lookLabel},
				},
			})
		}

		proposedLooks := []map[string]any{}
		if len(targets) > 0 && targets[0] >= 4 {
			proposedLooks = append(proposedLooks, map[string]any{
				"id":                  "new_look_2",
				"label":               "神手谷青袍弟子",
				"periodTag":           "第5章拜入神手谷后",
				"appearance":          "青布窄袖弟子长袍，腰悬药囊",
				"triggerChapterIndex": 4,
				"basisKind":           "semantic",
				"triggerQuote":        "拜入神手谷正式换穿青袍",
				"reason":              "身份转为谷中弟子",
			})
		}

		payload := map[string]any{
			"summary":      fmt.Sprintf("完成 %v 章规划", targets),
			"genre":        "古风仙侠",
			"eraSpec":      "古风仙侠山门器物基准",
			"worldSummary": "冷雾青石山门与暖烛丹房对比",
			"characters": []map[string]any{
				{
					"id":            "new_char_1",
					"name":          "韩立",
					"aliases":       []string{"二愣子"},
					"roleTag":       "男主",
					"scope":         "core",
					"baseFeatures":  "皮肤黝黑眼神沉稳",
					"appearance":    "粗布短褐背负药篓",
					"proposedLooks": proposedLooks,
				},
			},
			"props": []map[string]any{
				{
					"id":          "new_prop_1",
					"name":        "掌天瓶",
					"aliases":     []string{"神秘绿瓶"},
					"scope":       "core",
					"description": "墨绿色带暗纹的袖珍古瓶",
				},
			},
			"scenes": []map[string]any{
				{
					"id":          "new_scene_1",
					"name":        "七玄门青石阶",
					"scope":       "arc",
					"description": "云雾缭绕的山门石阶",
				},
			},
			"chapterSchedules":   schedules,
			"continuityWarnings": []any{},
		}
		replyBytes, _ := json.Marshal(payload)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": string(replyBytes)}}},
		})
	})

	rrImp := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/books/import", map[string]any{
		"title":       "滚动窗口测试小说",
		"fileName":    "rolling.txt",
		"text":        buildMultiChapterTestNovel(6),
		"windowRunes": 6000,
	})
	if rrImp.Code != 200 {
		t.Fatalf("import book failed: %d %s", rrImp.Code, rrImp.Body.String())
	}
	var impResp struct {
		Book struct {
			ID string `json:"id"`
		} `json:"book"`
	}
	_ = json.Unmarshal(rrImp.Body.Bytes(), &impResp)

	rrPlan := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/bible/batch-plan", map[string]any{
		"bookId":           impResp.Book.ID,
		"segmentIndices":   []int{0, 1, 2, 3, 4, 5},
		"ensureDecomposed": false,
		"modelRef":         modelRef,
	})
	if rrPlan.Code != 200 {
		t.Fatalf("batch-plan failed: %d %s", rrPlan.Code, rrPlan.Body.String())
	}
	var planResp struct {
		Plan           BatchBiblePlanPayload `json:"plan"`
		WindowsScanned int                   `json:"windowsScanned"`
	}
	if err := json.Unmarshal(rrPlan.Body.Bytes(), &planResp); err != nil {
		t.Fatalf("decode plan resp failed: %v", err)
	}

	if planResp.WindowsScanned != 3 {
		t.Fatalf("expected 3 rolling micro-windows for 6 chapters, got %d (calls=%v)", planResp.WindowsScanned, callTargets)
	}
	if len(prompts) != 3 {
		t.Fatalf("expected 3 LLM calls, got %d", len(prompts))
	}
	// Window 2 must receive Window 1's virtual vault character & rolling endState continuity anchor!
	if !strings.Contains(prompts[1], "韩立") {
		t.Fatalf("expected window 2 prompt to inherit virtual vault character 韩立 from window 1")
	}
	if !strings.Contains(prompts[1], "七玄门外门石阶_2") {
		t.Fatalf("expected window 2 prompt to receive chapter 2 rolling endState location anchor, got:\n%s", prompts[1])
	}
	// Merged plan must deduplicate characters, keep IsExisting=false (real saved vault is empty), and include all 6 schedules.
	if len(planResp.Plan.Characters) != 1 {
		t.Fatalf("expected 1 deduplicated character, got %d: %+v", len(planResp.Plan.Characters), planResp.Plan.Characters)
	}
	if planResp.Plan.Characters[0].IsExisting {
		t.Fatalf("expected brand-new character IsExisting=false relative to real saved vault")
	}
	if len(planResp.Plan.Characters[0].ProposedLooks) != 1 || planResp.Plan.Characters[0].ProposedLooks[0].Label != "神手谷青袍弟子" {
		t.Fatalf("expected 1 merged proposed look from window 3, got %+v", planResp.Plan.Characters[0].ProposedLooks)
	}
	if len(planResp.Plan.ChapterSchedules) != 6 {
		t.Fatalf("expected 6 merged chapter schedules, got %d", len(planResp.Plan.ChapterSchedules))
	}
	for i, cs := range planResp.Plan.ChapterSchedules {
		if cs.SegmentIndex != i {
			t.Fatalf("schedule[%d] segmentIndex=%d, want %d", i, cs.SegmentIndex, i)
		}
	}

	// Verify merged plan applies cleanly to project vault via batch-apply.
	rrApply := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/bible/batch-apply", planResp.Plan)
	if rrApply.Code != 200 {
		t.Fatalf("batch-apply failed: %d %s", rrApply.Code, rrApply.Body.String())
	}
}

func TestNovelBibleBatchAdaptiveBisectionOnTimeoutAndBadJSON(t *testing.T) {
	origCallTimeout := batchBibleCallTimeout
	origCompactTimeout := batchBibleCompactTimeout
	batchBibleCallTimeout = 140 * time.Millisecond
	batchBibleCompactTimeout = 400 * time.Millisecond
	t.Cleanup(func() {
		batchBibleCallTimeout = origCallTimeout
		batchBibleCompactTimeout = origCompactTimeout
	})

	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	var mu sync.Mutex
	var seg1Attempts int
	var seg1PromptLens []int
	var bisectedCalls [][]int

	modelRef := registerMockBatchTextProvider(t, func(w http.ResponseWriter, r *http.Request) {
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
		userMsg := ""
		isContinuation := false
		for _, m := range req.Messages {
			if m.Role == "user" {
				if strings.Contains(m.Content, "无缝续写剩余 JSON") {
					isContinuation = true
				} else if userMsg == "" {
					userMsg = m.Content
				}
			}
		}
		if isContinuation {
			// Return empty on continuation so this test specifically exercises compact fallback retry.
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{"message": map[string]any{"content": ""}}},
			})
			return
		}
		targets := extractTargetSegIndicesFromPrompt(userMsg)
		mu.Lock()
		bisectedCalls = append(bisectedCalls, targets)
		mu.Unlock()

		// Simulate slow LLM timeout whenever 2 chapters are requested at once.
		if len(targets) >= 2 {
			select {
			case <-time.After(320 * time.Millisecond):
			case <-r.Context().Done():
				return
			}
		}

		// Simulate truncated JSON on the first single-chapter attempt for segment 1 to exercise compact fallback retry!
		if len(targets) == 1 && targets[0] == 1 {
			mu.Lock()
			seg1Attempts++
			attempt := seg1Attempts
			seg1PromptLens = append(seg1PromptLens, len([]rune(userMsg)))
			mu.Unlock()
			if attempt == 1 {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"choices": []map[string]any{{"message": map[string]any{"content": `{"summary":"truncated JSON response...`}}},
				})
				return
			}
		}

		segIdx := targets[0]
		payload := map[string]any{
			"summary": fmt.Sprintf("单章第%d章完成", segIdx+1),
			"characters": []map[string]any{
				{
					"id":         "new_char_1",
					"name":       "韩立",
					"roleTag":    "男主",
					"scope":      "core",
					"appearance": "粗布短褐背药篓",
				},
			},
			"chapterSchedules": []map[string]any{
				{
					"segmentIndex": segIdx,
					"chapterTitle": fmt.Sprintf("第%d章 山门风云%d", segIdx+1, segIdx+1),
					"directives": []map[string]any{
						{"characterId": "new_char_1", "characterName": "韩立", "lookId": "look_1", "lookLabel": "常态"},
					},
					"endState": map[string]any{
						"location": fmt.Sprintf("山门节点_%d", segIdx+1),
					},
				},
			},
		}
		replyBytes, _ := json.Marshal(payload)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": string(replyBytes)}}},
		})
	})

	rrImp := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/books/import", map[string]any{
		"title":       "自适应二分测试小说",
		"fileName":    "bisect.txt",
		"text":        buildMultiChapterTestNovel(2),
		"windowRunes": 6000,
	})
	if rrImp.Code != 200 {
		t.Fatalf("import failed: %d %s", rrImp.Code, rrImp.Body.String())
	}
	var impResp struct {
		Book struct {
			ID string `json:"id"`
		} `json:"book"`
	}
	_ = json.Unmarshal(rrImp.Body.Bytes(), &impResp)

	rrPlan := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/bible/batch-plan", map[string]any{
		"bookId":           impResp.Book.ID,
		"segmentIndices":   []int{0, 1},
		"ensureDecomposed": false,
		"modelRef":         modelRef,
	})
	if rrPlan.Code != 200 {
		t.Fatalf("expected adaptive bisection + compact retry to recover cleanly, got %d %s", rrPlan.Code, rrPlan.Body.String())
	}
	var planResp struct {
		Plan           BatchBiblePlanPayload `json:"plan"`
		WindowsScanned int                   `json:"windowsScanned"`
	}
	if err := json.Unmarshal(rrPlan.Body.Bytes(), &planResp); err != nil {
		t.Fatalf("decode failed: %v", err)
	}
	if planResp.WindowsScanned != 2 {
		t.Fatalf("expected windowsScanned=2 after bisection of [0,1], got %d (calls=%v)", planResp.WindowsScanned, bisectedCalls)
	}
	if len(planResp.Plan.ChapterSchedules) != 2 {
		t.Fatalf("expected 2 chapter schedules after bisection, got %d", len(planResp.Plan.ChapterSchedules))
	}
	if seg1Attempts != 2 {
		t.Fatalf("expected segment 1 to retry once in compact mode, got attempts=%d", seg1Attempts)
	}
	if len(seg1PromptLens) == 2 && seg1PromptLens[1] >= seg1PromptLens[0] {
		t.Fatalf("expected compact retry prompt to be shorter than normal prompt: normal=%d compact=%d", seg1PromptLens[0], seg1PromptLens[1])
	}
}

func TestNovelBibleBatchIncrementalCarryPlan12Chapters(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	modelRef := registerMockBatchTextProvider(t, func(w http.ResponseWriter, r *http.Request) {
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
		userMsg := ""
		isContinuation := false
		for _, m := range req.Messages {
			if m.Role == "user" {
				if strings.Contains(m.Content, "无缝续写剩余 JSON") {
					isContinuation = true
				} else if userMsg == "" {
					userMsg = m.Content
				}
			}
		}
		if isContinuation {
			// Return empty on continuation so this test specifically exercises compact fallback retry.
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{"message": map[string]any{"content": ""}}},
			})
			return
		}
		targets := extractTargetSegIndicesFromPrompt(userMsg)
		var schedules []map[string]any
		for _, segIdx := range targets {
			schedules = append(schedules, map[string]any{
				"segmentIndex": segIdx,
				"chapterTitle": fmt.Sprintf("第%d章 山门风云%d", segIdx+1, segIdx+1),
				"directives": []map[string]any{
					{"characterId": "new_char_1", "characterName": "韩立", "lookId": "look_1", "lookLabel": "常态"},
				},
				"endState": map[string]any{
					"location": fmt.Sprintf("场景_%d", segIdx+1),
				},
			})
		}
		payload := map[string]any{
			"summary": "递增批次规划",
			"characters": []map[string]any{
				{"id": "new_char_1", "name": "韩立", "roleTag": "男主", "scope": "core", "appearance": "粗布短褐"},
			},
			"chapterSchedules": schedules,
		}
		replyBytes, _ := json.Marshal(payload)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": string(replyBytes)}}},
		})
	})

	rrImp := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/books/import", map[string]any{
		"title":       "十二章连载测试",
		"fileName":    "12ch.txt",
		"text":        buildMultiChapterTestNovel(12),
		"windowRunes": 6000,
	})
	if rrImp.Code != 200 {
		t.Fatalf("import failed: %d %s", rrImp.Code, rrImp.Body.String())
	}
	var impResp struct {
		Book struct {
			ID string `json:"id"`
		} `json:"book"`
	}
	_ = json.Unmarshal(rrImp.Body.Bytes(), &impResp)

	// Simulate frontend sequential 2-chapter batches passing carryPlan across 12 chapters (> old 10-chapter cap).
	var carry *BatchBiblePlanPayload
	anchor := -1
	for start := 0; start < 12; start += 2 {
		chunk := []int{start, start + 1}
		reqBody := map[string]any{
			"bookId":             impResp.Book.ID,
			"segmentIndices":     chunk,
			"anchorSegmentIndex": anchor,
			"ensureDecomposed":   false,
			"modelRef":           modelRef,
		}
		if carry != nil {
			reqBody["carryPlan"] = carry
		}
		rr := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/bible/batch-plan", reqBody)
		if rr.Code != 200 {
			t.Fatalf("batch %v failed: %d %s", chunk, rr.Code, rr.Body.String())
		}
		var resp struct {
			Plan BatchBiblePlanPayload `json:"plan"`
		}
		if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode failed: %v", err)
		}
		p := resp.Plan
		carry = &p
		anchor = chunk[len(chunk)-1]
	}

	if carry == nil {
		t.Fatalf("expected non-nil accumulated carryPlan")
	}
	if len(carry.SegmentIndices) != 12 || len(carry.ChapterSchedules) != 12 {
		t.Fatalf("expected all 12 chapters accumulated, got segs=%d schedules=%d", len(carry.SegmentIndices), len(carry.ChapterSchedules))
	}
	for i := 0; i < 12; i++ {
		if carry.ChapterSchedules[i].SegmentIndex != i {
			t.Fatalf("schedule[%d] segmentIndex=%d, want %d", i, carry.ChapterSchedules[i].SegmentIndex, i)
		}
	}
	if len(carry.Characters) != 1 {
		t.Fatalf("expected 1 deduplicated character across 12 chapters, got %d", len(carry.Characters))
	}

	rrApply := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/bible/batch-apply", *carry)
	if rrApply.Code != 200 {
		t.Fatalf("batch-apply for 12-chapter plan failed: %d %s", rrApply.Code, rrApply.Body.String())
	}
}

// TestNovelBibleBatchPreventsIDHijackBaseLookDupAliasDriftAndInternalAnchorLeak reproduces the
// exact real-world Cast Studio bug (#408):
// - Book with 前言(seg0) + 第一章 山边小村(seg1) + 第二章 青牛镇(seg2)
// - Window 2 LLM accidentally assigns char_2 (韩父's ID!) to brand-new character 王护法
// - Window 1/2 LLM puts initial default outfits of brand-new characters into proposedLooks
// - Window 2 refers to 三叔 by alias 韩胖子 in directives/endState and leaves raw new_look_4 in endState
// - Rolling window 2 has internal anchor seg1 which must NOT leak into external plan.Anchor
func TestNovelBibleBatchPreventsIDHijackBaseLookDupAliasDriftAndInternalAnchorLeak(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	modelRef := registerMockBatchTextProvider(t, func(w http.ResponseWriter, r *http.Request) {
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
		userMsg := ""
		for _, m := range req.Messages {
			if m.Role == "user" && userMsg == "" {
				userMsg = m.Content
			}
		}
		targets := extractTargetSegIndicesFromPrompt(userMsg)
		var payload map[string]any
		if len(targets) > 0 && targets[0] == 1 {
			// Window 1: 第一章 山边小村 -> 4 brand-new characters, each mistakenly with 1 initial proposedLook
			payload = map[string]any{
				"summary": "第一章 山边小村设定完成",
				"characters": []map[string]any{
					{
						"id": "new_char_1", "name": "韩立", "roleTag": "男主", "scope": "core", "appearance": "粗麻交领短褐草鞋",
						"proposedLooks": []map[string]any{{
							"id": "new_look_1", "label": "村野粗布少年", "appearance": "粗麻交领短褐，洗得发白泛黄",
							"triggerChapterIndex": 1, "basisKind": "semantic", "reason": "确立新角唯一日常造型",
						}},
					},
					{
						"id": "new_char_2", "name": "韩父", "roleTag": "配角", "scope": "arc", "appearance": "深灰粗麻交领短褐",
						"proposedLooks": []map[string]any{{
							"id": "new_look_2", "label": "山村农夫粗褐", "appearance": "深灰粗麻交领短褐，手边常握旱烟杆",
							"triggerChapterIndex": 1, "basisKind": "semantic", "reason": "确立农夫常态",
						}},
					},
					{
						"id": "new_char_3", "name": "韩母", "roleTag": "配角", "scope": "arc", "appearance": "靛蓝粗布衣裙",
						"proposedLooks": []map[string]any{{
							"id": "new_look_3", "label": "山村农妇布裙", "appearance": "靛蓝粗布交领上衣，头挽低髻",
							"triggerChapterIndex": 1, "basisKind": "semantic", "reason": "确立农妇常态",
						}},
					},
					{
						"id": "new_char_4", "name": "三叔", "aliases": []string{"韩胖子"}, "roleTag": "配角", "scope": "arc", "appearance": "暗纹缎子掌柜长衫",
						"proposedLooks": []map[string]any{{
							"id": "new_look_4", "label": "酒楼掌柜缎衫", "appearance": "暗纹酱红缎衫腰束玉带",
							"triggerChapterIndex": 1, "basisKind": "semantic", "reason": "确立掌柜常态",
						}},
					},
				},
				"chapterSchedules": []map[string]any{{
					"segmentIndex": 1,
					"chapterTitle": "第一章 山边小村",
					"directives": []map[string]any{
						{"characterId": "new_char_1", "characterName": "韩立", "lookId": "new_look_1", "lookLabel": "村野粗布少年"},
						{"characterId": "new_char_2", "characterName": "韩父", "lookId": "new_look_2", "lookLabel": "山村农夫粗褐"},
						{"characterId": "new_char_3", "characterName": "韩母", "lookId": "new_look_3", "lookLabel": "山村农妇布裙"},
						{"characterId": "new_char_4", "characterName": "三叔", "lookId": "new_look_4", "lookLabel": "酒楼掌柜缎衫"},
					},
					"endState": map[string]any{
						"location": "村口土路",
						"characterLooks": map[string]string{
							"韩立": "new_look_1:村野粗布少年",
							"韩父": "new_look_2:山村农夫粗褐",
							"韩母": "new_look_3:山村农妇布裙",
							"三叔": "new_look_4:酒楼掌柜缎衫",
						},
					},
				}},
			}
		} else {
			// Window 2: 第二章 青牛镇 -> LLM mistakenly assigns char_2 (韩父's ID!) to brand-new 王护法,
			// and uses alias "韩胖子" for 三叔!
			payload = map[string]any{
				"summary": "第二章 青牛镇设定完成",
				"characters": []map[string]any{
					{"id": "char_1", "name": "韩立", "roleTag": "男主", "scope": "core"},
					{"id": "char_4", "name": "韩胖子", "aliases": []string{"三叔"}, "roleTag": "配角", "scope": "arc"},
					{
						"id": "char_2", "name": "王护法", "roleTag": "门派护法", "scope": "arc", "appearance": "深靛青窄袖劲装黑披风",
						"proposedLooks": []map[string]any{{
							"id": "new_look_1", "label": "七玄门护法玄青劲装", "appearance": "深靛青窄袖劲装，外罩玄黑短披风，侧悬窄鞘长刀",
							"triggerChapterIndex": 2, "basisKind": "semantic", "reason": "护法为门派武职，确立门派劲装定妆",
						}},
					},
				},
				"chapterSchedules": []map[string]any{{
					"segmentIndex": 2,
					"chapterTitle": "第二章 青牛镇",
					"directives": []map[string]any{
						{"characterId": "char_1", "characterName": "韩立", "lookId": "look_1", "lookLabel": "村野粗布少年"},
						{"characterId": "char_4", "characterName": "韩胖子", "lookId": "look_1", "lookLabel": "酒楼掌柜缎衫"},
						{"characterId": "char_2", "characterName": "王护法", "lookId": "new_look_1", "lookLabel": "七玄门护法玄青劲装"},
					},
					"endState": map[string]any{
						"location": "青牛镇春香酒楼门前",
						"characterLooks": map[string]string{
							"韩立":  "look_1:村野粗布少年",
							"韩胖子": "look_1:酒楼掌柜缎衫",
							"王护法": "new_look_1:七玄门护法玄青劲装",
						},
					},
				}},
			}
		}
		b, _ := json.Marshal(payload)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": string(b)}}},
		})
	})

	novelText := "前言\n" + strings.Repeat("凡人修仙传序言，一段关于山村少年步入修仙世界的故事。", 8) + "\n\n" +
		"第一章 山边小村\n" + strings.Repeat("韩立十岁这年，三叔来到山边小村劝说韩父韩母，带韩立前往青牛镇投奔七玄门。", 12) + "\n\n" +
		"第二章 青牛镇\n" + strings.Repeat("连赶三天路抵达青牛镇，韩胖子带韩立拜见七玄门王护法，王护法身着玄青劲装乘马车而来。", 12) + "\n"

	rrImp := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/books/import", map[string]any{
		"title":       "凡人修仙传回归测试",
		"fileName":    "fanren.txt",
		"text":        novelText,
		"windowRunes": 6000,
	})
	if rrImp.Code != 200 {
		t.Fatalf("import failed: %d %s", rrImp.Code, rrImp.Body.String())
	}
	var impResp struct {
		Book struct {
			ID string `json:"id"`
		} `json:"book"`
	}
	_ = json.Unmarshal(rrImp.Body.Bytes(), &impResp)

	// Step 1: Scan seg 1 (第一章 山边小村) with external anchor seg 0 (前言)
	rr1 := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/bible/batch-plan", map[string]any{
		"bookId":             impResp.Book.ID,
		"segmentIndices":     []int{1},
		"anchorSegmentIndex": 0,
		"ensureDecomposed":   false,
		"modelRef":           modelRef,
	})
	if rr1.Code != 200 {
		t.Fatalf("batch-plan seg 1 failed: %d %s", rr1.Code, rr1.Body.String())
	}
	var resp1 struct {
		Plan BatchBiblePlanPayload `json:"plan"`
	}
	_ = json.Unmarshal(rr1.Body.Bytes(), &resp1)

	// Step 2: Roll into seg 2 (第二章 青牛镇) with carryPlan from Step 1 and rolling anchor seg 1
	rr2 := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/bible/batch-plan", map[string]any{
		"bookId":             impResp.Book.ID,
		"segmentIndices":     []int{2},
		"anchorSegmentIndex": 1,
		"carryPlan":          resp1.Plan,
		"ensureDecomposed":   false,
		"modelRef":           modelRef,
	})
	if rr2.Code != 200 {
		t.Fatalf("batch-plan seg 2 failed: %d %s", rr2.Code, rr2.Body.String())
	}
	var resp2 struct {
		Plan BatchBiblePlanPayload `json:"plan"`
	}
	_ = json.Unmarshal(rr2.Body.Bytes(), &resp2)
	plan := resp2.Plan

	// Assert 1: 5 distinct characters (韩立, 韩父, 韩母, 三叔, 王护法) — NO hijacking of 王护法 into 韩父!
	if len(plan.Characters) != 5 {
		t.Fatalf("expected 5 distinct characters (韩立/韩父/韩母/三叔/王护法), got %d: %+v", len(plan.Characters), plan.Characters)
	}
	byName := map[string]BatchPlanCharacter{}
	for _, c := range plan.Characters {
		byName[c.Name] = c
	}
	hanFu, okHF := byName["韩父"]
	wangHF, okWH := byName["王护法"]
	sanShu, okSS := byName["三叔"]
	if !okHF || !okWH || !okSS {
		t.Fatalf("missing expected characters in plan: %+v", byName)
	}
	if hanFu.ID == wangHF.ID {
		t.Fatalf("韩父 and 王护法 must have distinct canonical IDs, both got %q", hanFu.ID)
	}

	// Assert 2: Brand-new characters' initial base outfits folded into look_1 (BaseLookLabel), NOT duplicated in ProposedLooks!
	if len(hanFu.ProposedLooks) != 0 || hanFu.BaseLookLabel != "山村农夫粗褐" {
		t.Fatalf("expected 韩父 initial outfit folded into BaseLookLabel with 0 duplicate proposedLooks, got %+v", hanFu)
	}
	if len(wangHF.ProposedLooks) != 0 || wangHF.BaseLookLabel != "七玄门护法玄青劲装" {
		t.Fatalf("expected 王护法 initial outfit folded into BaseLookLabel with 0 duplicate proposedLooks, got %+v", wangHF)
	}

	// Assert 3: Chapter 2 directive & endState canonicalize alias "韩胖子" -> "三叔" and remap raw new_look_* -> look_1!
	if len(plan.ChapterSchedules) != 2 {
		t.Fatalf("expected 2 chapter schedules, got %d", len(plan.ChapterSchedules))
	}
	ch2 := plan.ChapterSchedules[1]
	foundSanShu := false
	foundWang := false
	for _, d := range ch2.Directives {
		if d.CharacterName == "韩胖子" {
			t.Fatalf("expected alias 韩胖子 to be canonicalized to 三叔 in chapter 2 directives, got %+v", d)
		}
		if d.CharacterName == "三叔" && d.CharacterID == sanShu.ID {
			foundSanShu = true
		}
		if d.CharacterName == "王护法" && d.CharacterID == wangHF.ID && d.LookID == "look_1" {
			foundWang = true
		}
	}
	if !foundSanShu || !foundWang {
		t.Fatalf("expected canonical 三叔 and 王护法(look_1) in chapter 2 directives, got %+v", ch2.Directives)
	}
	if _, hasRawAlias := ch2.EndState.CharacterLooks["韩胖子"]; hasRawAlias {
		t.Fatalf("expected endState.CharacterLooks key 韩胖子 canonicalized to 三叔, got %+v", ch2.EndState.CharacterLooks)
	}
	if v := ch2.EndState.CharacterLooks["王护法"]; !strings.HasPrefix(v, "look_1:") {
		t.Fatalf("expected 王护法 endState look remapped from new_look_1 to look_1, got %q", v)
	}
	if v := plan.ChapterSchedules[0].EndState.CharacterLooks["三叔"]; strings.Contains(v, "new_look_") {
		t.Fatalf("expected chapter 1 endState look remapped from new_look_4 to look_1, got %q", v)
	}

	// Assert 4: External anchor remains 前言 (seg 0), NEVER internal rolling chapter 第一章 (seg 1)!
	if plan.Anchor == nil || plan.Anchor.SegmentIndex != 0 {
		t.Fatalf("expected external anchor to remain segment 0 (前言), got %+v", plan.Anchor)
	}

	// Assert 5: batch-apply persists all 5 characters with descriptive look_1 labels and zero duplicate look_2!
	rrApply := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/bible/batch-apply", plan)
	if rrApply.Code != 200 {
		t.Fatalf("batch-apply failed: %d %s", rrApply.Code, rrApply.Body.String())
	}
	var applyResp struct {
		Project NovelProject `json:"project"`
	}
	_ = json.Unmarshal(rrApply.Body.Bytes(), &applyResp)
	if len(applyResp.Project.Vault.Characters) != 5 {
		t.Fatalf("expected 5 characters persisted in vault, got %d", len(applyResp.Project.Vault.Characters))
	}
	for _, vc := range applyResp.Project.Vault.Characters {
		if len(vc.Looks) != 1 {
			t.Fatalf("expected character %s to have exactly 1 base look (no duplicate look_2), got %+v", vc.Name, vc.Looks)
		}
		if vc.Name == "王护法" && vc.Looks[0].Label != "七玄门护法玄青劲装" {
			t.Fatalf("expected 王护法 look_1 label to be 七玄门护法玄青劲装, got %+v", vc.Looks[0])
		}
	}
}

// TestNovelBibleBatchPerChapterPropSceneScoping verifies (#410) that multi-chapter batch-plan +
// batch-apply strictly scopes ActiveCharacterIDs, ActivePropIDs, and ActiveSceneIDs per chapter
// using explicit schedule propIds/sceneIds (including AI-synthesized descriptive names not verbatim in raw text).
func TestNovelBibleBatchPerChapterPropSceneScoping(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	var seenUserMsg string
	modelRef := registerMockBatchTextProvider(t, func(w http.ResponseWriter, r *http.Request) {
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
		userMsg := ""
		for _, m := range req.Messages {
			if m.Role == "user" {
				userMsg += m.Content + "\n"
			}
		}
		seenUserMsg = userMsg
		targets := extractTargetSegIndicesFromPrompt(userMsg)
		payload := map[string]any{
			"summary": "2章分章道具场景精准隔离测试",
			"characters": []map[string]any{
				{"id": "new_char_1", "name": "韩立", "roleTag": "男主", "scope": "core", "baseLookLabel": "村野粗布少年", "appearance": "粗布短褐"},
				{"id": "new_char_2", "name": "韩父", "roleTag": "配角", "scope": "arc", "baseLookLabel": "山村农夫", "appearance": "灰褐短打"},
				{"id": "new_char_3", "name": "王护法", "roleTag": "配角", "scope": "arc", "baseLookLabel": "玄青劲装", "appearance": "深青劲装"},
			},
			"props": []map[string]any{
				{"id": "new_prop_1", "name": "老旱烟杆", "scope": "arc", "description": "黄铜烟锅竹制老旱烟杆"},
				{"id": "new_prop_2", "name": "七玄门玄铁令牌", "scope": "core", "description": "刻有玄字纹样的黑铁腰牌"},
			},
			"scenes": []map[string]any{
				{"id": "new_scene_1", "name": "韩家夯土农舍前屋", "scope": "arc", "description": "低矮夯土农舍与木桌"},
				{"id": "new_scene_2", "name": "青牛镇酒楼正门", "scope": "arc", "description": "青瓦飞檐酒楼与石板街"},
			},
			"chapterSchedules": []map[string]any{
				{
					"segmentIndex": targets[0],
					"chapterTitle": "第一章 山边小村",
					"propIds":      []string{"new_prop_1"},
					"sceneIds":     []string{"new_scene_1"},
					"directives": []map[string]any{
						{"characterId": "new_char_1", "characterName": "韩立", "lookId": "look_1", "lookLabel": "村野粗布少年"},
						{"characterId": "new_char_2", "characterName": "韩父", "lookId": "look_1", "lookLabel": "山村农夫"},
					},
					"endState": map[string]any{"location": "村口土路", "summary": "告别家人上车"},
				},
				{
					"segmentIndex": targets[1],
					"chapterTitle": "第二章 青牛镇",
					"propIds":      []string{"new_prop_2"},
					"sceneIds":     []string{"new_scene_2"},
					"directives": []map[string]any{
						{"characterId": "new_char_1", "characterName": "韩立", "lookId": "look_1", "lookLabel": "村野粗布少年"},
						{"characterId": "new_char_3", "characterName": "王护法", "lookId": "look_1", "lookLabel": "玄青劲装"},
					},
					"endState": map[string]any{"location": "青牛镇", "summary": "拜见王护法"},
				},
			},
		}
		replyBytes, _ := json.Marshal(payload)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": string(replyBytes)}}},
		})
	})

	// Deliberately keep raw text generic so AI-synthesized scene/prop names ("韩家夯土农舍前屋", "七玄门玄铁令牌")
	// do NOT appear verbatim in raw text and MUST come from explicit per-chapter propIds/sceneIds!
	bookText := "第一章 山边小村\n" + strings.Repeat("韩立背着柴禾回到山村家里，看见父亲默默抽烟，母亲在屋里忙活，三叔带来出门谋生的消息，众人商议许久决定次日清晨启程离村。", 6) +
		"\n\n第二章 青牛镇\n" + strings.Repeat("韩立随车一路颠簸来到热闹的青牛镇，在镇口客栈门前见到一名身手敏捷的武师掏出随身腰牌，安排少年启程前往七玄门参加入门考核。", 6) + "\n"
	rrImp := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/books/import", map[string]any{
		"title":       "分章道具场景隔离测试",
		"fileName":    "scope.txt",
		"text":        bookText,
		"windowRunes": 6000,
	})
	if rrImp.Code != 200 {
		t.Fatalf("import failed: %d %s", rrImp.Code, rrImp.Body.String())
	}
	var impResp struct {
		Book struct {
			ID string `json:"id"`
		} `json:"book"`
	}
	_ = json.Unmarshal(rrImp.Body.Bytes(), &impResp)

	rrPlan := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/bible/batch-plan", map[string]any{
		"bookId":           impResp.Book.ID,
		"segmentIndices":   []int{0, 1},
		"ensureDecomposed": false,
		"userPrompt":       "韩立入镇后保持粗布风格，整体偏写实朴素古风",
		"modelRef":         modelRef,
	})
	if rrPlan.Code != 200 {
		t.Fatalf("batch-plan failed: %d %s", rrPlan.Code, rrPlan.Body.String())
	}
	if !strings.Contains(seenUserMsg, "韩立入镇后保持粗布风格，整体偏写实朴素古风") {
		t.Fatalf("expected userPrompt forwarded into batch-plan LLM message, got: %s", seenUserMsg)
	}
	var planResp struct {
		Plan BatchBiblePlanPayload `json:"plan"`
	}
	_ = json.Unmarshal(rrPlan.Body.Bytes(), &planResp)

	if len(planResp.Plan.ChapterSchedules) != 2 {
		t.Fatalf("expected 2 chapter schedules, got %d", len(planResp.Plan.ChapterSchedules))
	}
	if len(planResp.Plan.ChapterSchedules[0].PropIDs) != 1 || len(planResp.Plan.ChapterSchedules[0].SceneIDs) != 1 {
		t.Fatalf("expected ch1 explicit propIds & sceneIds normalized, got %+v", planResp.Plan.ChapterSchedules[0])
	}

	rrApply := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/bible/batch-apply", planResp.Plan)
	if rrApply.Code != 200 {
		t.Fatalf("batch-apply failed: %d %s", rrApply.Code, rrApply.Body.String())
	}
	var applyResp struct {
		Project NovelProject `json:"project"`
	}
	_ = json.Unmarshal(rrApply.Body.Bytes(), &applyResp)

	ch1 := findProjectChapterBySegment(&applyResp.Project, 0)
	ch2 := findProjectChapterBySegment(&applyResp.Project, 1)
	if ch1 == nil || ch2 == nil {
		t.Fatalf("expected both ch1 and ch2 persisted, got %+v", applyResp.Project.Chapters)
	}
	propNameByID := map[string]string{}
	for _, p := range applyResp.Project.Vault.Props {
		propNameByID[p.ID] = p.Name
	}
	sceneNameByID := map[string]string{}
	for _, sc := range applyResp.Project.Vault.Scenes {
		sceneNameByID[sc.ID] = sc.Name
	}
	charNameByID := map[string]string{}
	for _, c := range applyResp.Project.Vault.Characters {
		charNameByID[c.ID] = c.Name
	}

	namesOf := func(ids []string, m map[string]string) []string {
		out := make([]string, 0, len(ids))
		for _, id := range ids {
			out = append(out, m[id])
		}
		return out
	}

	// Chapter 1 must contain ONLY ch1's characters (韩立, 韩父), prop (老旱烟杆), and scene (韩家夯土农舍前屋)
	ch1Chars := strings.Join(namesOf(ch1.ActiveCharacterIDs, charNameByID), ",")
	ch1Props := strings.Join(namesOf(ch1.ActivePropIDs, propNameByID), ",")
	ch1Scenes := strings.Join(namesOf(ch1.ActiveSceneIDs, sceneNameByID), ",")
	if !strings.Contains(ch1Chars, "韩父") || strings.Contains(ch1Chars, "王护法") {
		t.Fatalf("ch1 characters mis-scoped: %q", ch1Chars)
	}
	if ch1Props != "老旱烟杆" {
		t.Fatalf("expected ch1 active props=[老旱烟杆], got %q", ch1Props)
	}
	if ch1Scenes != "韩家夯土农舍前屋" {
		t.Fatalf("expected ch1 active scenes=[韩家夯土农舍前屋], got %q", ch1Scenes)
	}

	// Chapter 2 must contain ONLY ch2's characters (韩立, 王护法), prop (七玄门玄铁令牌), and scene (青牛镇酒楼正门)
	ch2Chars := strings.Join(namesOf(ch2.ActiveCharacterIDs, charNameByID), ",")
	ch2Props := strings.Join(namesOf(ch2.ActivePropIDs, propNameByID), ",")
	ch2Scenes := strings.Join(namesOf(ch2.ActiveSceneIDs, sceneNameByID), ",")
	if !strings.Contains(ch2Chars, "王护法") || strings.Contains(ch2Chars, "韩父") {
		t.Fatalf("ch2 characters mis-scoped: %q", ch2Chars)
	}
	if ch2Props != "七玄门玄铁令牌" {
		t.Fatalf("expected ch2 active props=[七玄门玄铁令牌], got %q", ch2Props)
	}
	if ch2Scenes != "青牛镇酒楼正门" {
		t.Fatalf("expected ch2 active scenes=[青牛镇酒楼正门], got %q", ch2Scenes)
	}
}

// TestNovelProjectDeleteAssetConcurrentAndClearAll verifies (#412) that rapid concurrent
// delete-asset requests never lose updates and that clearAll atomically clears chapter/project assets.
func TestNovelProjectDeleteAssetConcurrentAndClearAll(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	seg0 := 0
	seg1 := 1
	rrCreate := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/projects", NovelProject{
		Title: "并发删卡测试",
		Vault: NovelBible{
			Title: "并发删卡测试",
			Characters: []NovelCharacter{
				{ID: "char_1", Name: "韩立"},
				{ID: "char_2", Name: "韩父"},
				{ID: "char_3", Name: "三叔"},
			},
			Props: []NovelProp{
				{ID: "prop_1", Name: "老旱烟杆"},
				{ID: "prop_2", Name: "碎银包"},
				{ID: "prop_3", Name: "玄铁令牌"},
			},
			Scenes: []NovelScene{
				{ID: "scene_1", Name: "韩家农舍前屋"},
				{ID: "scene_2", Name: "山村土路"},
				{ID: "scene_3", Name: "青牛镇酒楼"},
			},
		},
		Chapters: []NovelProjectChapter{
			{
				ID:                 "seg_0",
				Seq:                1,
				SegmentIndex:       &seg0,
				Title:              "第一章",
				ActiveCharacterIDs: []string{"char_1", "char_2", "char_3"},
				ActivePropIDs:      []string{"prop_1", "prop_2"},
				ActiveSceneIDs:     []string{"scene_1", "scene_2"},
			},
			{
				ID:                 "seg_1",
				Seq:                2,
				SegmentIndex:       &seg1,
				Title:              "第二章",
				ActiveCharacterIDs: []string{"char_1"},
				ActivePropIDs:      []string{"prop_3"},
				ActiveSceneIDs:     []string{"scene_3"},
			},
		},
	})
	if rrCreate.Code != 200 {
		t.Fatalf("create project failed: %d %s", rrCreate.Code, rrCreate.Body.String())
	}
	var created struct {
		Project NovelProject `json:"project"`
	}
	_ = json.Unmarshal(rrCreate.Body.Bytes(), &created)
	pid := created.Project.ID

	// Fire 7 concurrent delete-asset requests simultaneously (simulating rapid clicks on × in the node UI)
	deletes := []map[string]any{
		{"kind": "character", "id": "char_1", "name": "韩立", "scope": "project"},
		{"kind": "character", "id": "char_2", "name": "韩父", "scope": "project"},
		{"kind": "character", "id": "char_3", "name": "三叔", "scope": "project"},
		{"kind": "prop", "id": "prop_1", "name": "老旱烟杆", "scope": "project"},
		{"kind": "prop", "id": "prop_2", "name": "碎银包", "scope": "project"},
		{"kind": "scene", "id": "scene_1", "name": "韩家农舍前屋", "scope": "project"},
		{"kind": "scene", "id": "scene_2", "name": "山村土路", "scope": "project"},
	}
	var wg sync.WaitGroup
	for _, body := range deletes {
		wg.Add(1)
		go func(payload map[string]any) {
			defer wg.Done()
			rr := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/projects/"+pid+"/delete-asset", payload)
			if rr.Code != 200 {
				t.Errorf("concurrent delete failed (%v): %d %s", payload, rr.Code, rr.Body.String())
			}
		}(body)
	}
	wg.Wait()

	rrGet := doReq(t, h, srv.Token, http.MethodGet, "/api/canvas/novel/projects/"+pid, nil)
	if rrGet.Code != 200 {
		t.Fatalf("get project failed: %d", rrGet.Code)
	}
	var got struct {
		Project NovelProject `json:"project"`
	}
	_ = json.Unmarshal(rrGet.Body.Bytes(), &got)
	if len(got.Project.Vault.Characters) != 0 || len(got.Project.Vault.Props) != 1 || len(got.Project.Vault.Scenes) != 1 {
		t.Fatalf("expected 0 chars, 1 prop (prop_3), 1 scene (scene_3) after concurrent deletes; got chars=%d props=%d scenes=%d",
			len(got.Project.Vault.Characters), len(got.Project.Vault.Props), len(got.Project.Vault.Scenes))
	}
	ch0 := findProjectChapterBySegment(&got.Project, 0)
	if ch0 == nil || len(ch0.ActiveCharacterIDs) != 0 || len(ch0.ActivePropIDs) != 0 || len(ch0.ActiveSceneIDs) != 0 {
		t.Fatalf("expected ch0 completely empty after concurrent deletes, got %+v", ch0)
	}

	// Now verify chapter-scoped clearAll on seg 1 clears ch1 without touching vault, then project clearAll clears vault too
	rrClrCh := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/projects/"+pid+"/delete-asset", map[string]any{
		"clearAll":     true,
		"scope":        "chapter",
		"segmentIndex": 1,
	})
	if rrClrCh.Code != 200 {
		t.Fatalf("clearAll chapter failed: %d %s", rrClrCh.Code, rrClrCh.Body.String())
	}
	var afterCh struct {
		Project NovelProject `json:"project"`
	}
	_ = json.Unmarshal(rrClrCh.Body.Bytes(), &afterCh)
	ch1 := findProjectChapterBySegment(&afterCh.Project, 1)
	if ch1 == nil || len(ch1.ActivePropIDs) != 0 || len(ch1.ActiveSceneIDs) != 0 {
		t.Fatalf("expected ch1 cleared, got %+v", ch1)
	}

	rrClrAll := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/projects/"+pid+"/delete-asset", map[string]any{
		"clearAll": true,
		"scope":    "project",
	})
	if rrClrAll.Code != 200 {
		t.Fatalf("clearAll project failed: %d %s", rrClrAll.Code, rrClrAll.Body.String())
	}
	var afterAll struct {
		Project NovelProject `json:"project"`
	}
	_ = json.Unmarshal(rrClrAll.Body.Bytes(), &afterAll)
	if len(afterAll.Project.Vault.Props) != 0 || len(afterAll.Project.Vault.Scenes) != 0 {
		t.Fatalf("expected entire vault cleared, got %+v", afterAll.Project.Vault)
	}
}

// TestNovelBibleBatchAdviseIntentRouting verifies (#413) that batch-advise classifies broad planning
// requests as action="plan" (with optional planSpanCount) and targeted wardrobe tweaks as action="advise".
func TestNovelBibleBatchAdviseIntentRouting(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	modelRef := registerMockBatchTextProvider(t, func(w http.ResponseWriter, r *http.Request) {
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
		lastUser := ""
		for i := len(req.Messages) - 1; i >= 0; i-- {
			if req.Messages[i].Role == "user" {
				lastUser = req.Messages[i].Content
				break
			}
		}
		var payload map[string]any
		if strings.Contains(lastUser, "重新规划") || strings.Contains(lastUser, "后面4章") {
			payload = map[string]any{
				"action":        "plan",
				"planSpanCount": 4,
				"reply":         "好的，我将按你的要求为您重新规划接下来 4 章的角色、道具与场景设定。",
				"patch":         map[string]any{},
			}
		} else {
			payload = map[string]any{
				"action": "advise",
				"reply":  "建议给韩立新增一套外门青衣杂役造型。",
				"patch": map[string]any{
					"addOrUpdateLooks": []map[string]any{
						{"characterId": "char_1", "characterName": "韩立", "label": "外门青衣杂役", "appearance": "青色粗布短褂腰系灰布带"},
					},
				},
			}
		}
		b, _ := json.Marshal(payload)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": string(b)}}},
		})
	})

	rrPlanIntent := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/bible/batch-advise", map[string]any{
		"userPrompt": "帮我按写实古风重新规划后面4章的角色和场景",
		"modelRef":   modelRef,
	})
	if rrPlanIntent.Code != 200 {
		t.Fatalf("plan intent call failed: %d %s", rrPlanIntent.Code, rrPlanIntent.Body.String())
	}
	var resp1 struct {
		Action        string `json:"action"`
		PlanSpanCount int    `json:"planSpanCount"`
	}
	_ = json.Unmarshal(rrPlanIntent.Body.Bytes(), &resp1)
	if resp1.Action != "plan" || resp1.PlanSpanCount != 4 {
		t.Fatalf("expected action=plan & planSpanCount=4, got %+v", resp1)
	}

	rrAdviseIntent := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/bible/batch-advise", map[string]any{
		"userPrompt": "韩立进七玄门后换青衣",
		"modelRef":   modelRef,
	})
	if rrAdviseIntent.Code != 200 {
		t.Fatalf("advise intent call failed: %d %s", rrAdviseIntent.Code, rrAdviseIntent.Body.String())
	}
	var resp2 struct {
		Action string                 `json:"action"`
		Patch  *BatchBibleAdvisePatch `json:"patch"`
	}
	_ = json.Unmarshal(rrAdviseIntent.Body.Bytes(), &resp2)
	if resp2.Action != "advise" || resp2.Patch == nil || len(resp2.Patch.AddOrUpdateLooks) != 1 {
		t.Fatalf("expected action=advise with 1 look patch, got %+v", resp2)
	}
}
