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
