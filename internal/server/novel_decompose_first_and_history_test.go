package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestNovelDecomposeFirstPersistsAndFeedsLeanBible(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	var mu sync.Mutex
	var callOrder []string
	var decomposeCalls int
	var biblePrompts []string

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
		sysMsg, userMsg := "", ""
		for _, m := range req.Messages {
			if m.Role == "system" {
				sysMsg = m.Content
			} else if m.Role == "user" {
				userMsg = m.Content
			}
		}

		var reply string
		if strings.Contains(sysMsg, "小说章节拆解编剧") {
			mu.Lock()
			decomposeCalls++
			callOrder = append(callOrder, "decompose")
			mu.Unlock()
			reply = `{
				"storyCore": "韩立在神手谷接受墨大夫试药考验并暗藏绿瓶秘密",
				"pacingReason": "本章分两段冲突，拆为2集节奏最紧凑",
				"onStageCharacters": ["韩立", "墨大夫"],
				"onStageProps": ["神秘绿瓶"],
				"onStageScenes": ["神手谷药房"],
				"episodes": [
					{
						"topic": "深夜试药惊魂：墨大夫冷眼盯紧药碗",
						"openingHook": "昏黄药房内墨大夫递来漆黑苦药",
						"angle": "师徒试探与心理博弈",
						"sourceExcerpt": "墨大夫端起药碗递到韩立面前，冷冷看着他喝下。",
						"payoff": "韩立不动声色藏起袖中绿瓶",
						"cliffhanger": "墨大夫眼神骤然一沉",
						"imageCount": 7
					},
					{
						"topic": "药渣异香：韩立察觉师父真正企图",
						"openingHook": "韩立半夜翻查药渣发现异常灵草",
						"angle": "少年反侦察反转",
						"sourceExcerpt": "月色透过药房窗棂，韩立捏起一片发黑药叶神色凝重。",
						"payoff": "韩立决定暗中留后手",
						"cliffhanger": "门外忽然响起脚步声",
						"imageCount": 7
					}
				]
			}`
		} else {
			mu.Lock()
			callOrder = append(callOrder, "bible")
			biblePrompts = append(biblePrompts, userMsg)
			mu.Unlock()
			targets := extractTargetSegIndicesFromPrompt(userMsg)
			var schedules []map[string]any
			for _, segIdx := range targets {
				schedules = append(schedules, map[string]any{
					"segmentIndex": segIdx,
					"chapterTitle": fmt.Sprintf("第%d章 山门风云%d", segIdx+1, segIdx+1),
					"directives": []map[string]any{
						{"characterId": "new_char_1", "characterName": "韩立", "lookId": "look_1", "lookLabel": "药童青衫"},
					},
					"endState": map[string]any{"location": "神手谷药房"},
				})
			}
			payload := map[string]any{
				"summary": "仅针对已拆解出镜主体建档",
				"characters": []map[string]any{
					{"id": "new_char_1", "name": "韩立", "roleTag": "男主", "scope": "core", "appearance": "素青药童布衫"},
					{"id": "new_char_2", "name": "墨大夫", "roleTag": "师父", "scope": "core", "appearance": "灰黑长袍消瘦阴郁"},
				},
				"props": []map[string]any{
					{"id": "new_prop_1", "name": "神秘绿瓶", "scope": "core", "description": "掌心大小的暗纹墨绿小瓶"},
				},
				"scenes": []map[string]any{
					{"id": "new_scene_1", "name": "神手谷药房", "scope": "arc", "description": "满架药柜与暖黄油灯的古旧木屋"},
				},
				"chapterSchedules": schedules,
			}
			b, _ := json.Marshal(payload)
			reply = string(b)
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": reply}}},
		})
	})

	novelText := "第一章 试药风波\n" +
		"韩立在神手谷药房里帮墨大夫煎药，怀里揣着神秘绿瓶。刚才村口路过的王铁匠和卖菜老汉闲聊了几句山外天气，但他们并不在药房内。\n" +
		strings.Repeat("药房灯火摇曳，墨大夫端来苦药试探韩立，少年不动声色应对。", 20) + "\n\n" +
		"第二章 暗查药渣\n" +
		"夜深人静，韩立在神手谷药房翻查药渣，想起墨大夫白日的反常神色，握紧了袖中的神秘绿瓶。\n" +
		strings.Repeat("窗外松风呼啸，月光映在药柜与药钵上，韩立心中已生戒备。", 20)

	rrImp := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/books/import", map[string]any{
		"title":       "先拆解再建圣经测试",
		"fileName":    "decompose_first.txt",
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

	// 1. Call batch-plan with default ensureDecomposed (omitted => true): must decompose BOTH chapters FIRST, persist them, then feed decomposed beats into Bible!
	rrPlan1 := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/bible/batch-plan", map[string]any{
		"bookId":         impResp.Book.ID,
		"segmentIndices": []int{0, 1},
		"modelRef":       modelRef,
	})
	if rrPlan1.Code != 200 {
		t.Fatalf("batch-plan #1 failed: %d %s", rrPlan1.Code, rrPlan1.Body.String())
	}
	var resp1 struct {
		Plan              BatchBiblePlanPayload `json:"plan"`
		Project           *NovelProject         `json:"project"`
		DecomposedSummary struct {
			Enabled                 bool  `json:"enabled"`
			ReusedSegments          []int `json:"reusedSegments"`
			NewlyDecomposedSegments []int `json:"newlyDecomposedSegments"`
		} `json:"decomposedSummary"`
	}
	if err := json.Unmarshal(rrPlan1.Body.Bytes(), &resp1); err != nil {
		t.Fatalf("decode resp1 failed: %v", err)
	}

	if !resp1.DecomposedSummary.Enabled || len(resp1.DecomposedSummary.NewlyDecomposedSegments) != 2 {
		t.Fatalf("expected 2 newly decomposed segments before Bible planning, got %+v", resp1.DecomposedSummary)
	}
	if len(callOrder) != 3 || callOrder[0] != "decompose" || callOrder[1] != "decompose" || callOrder[2] != "bible" {
		t.Fatalf("expected decompose -> decompose -> bible execution order, got %v", callOrder)
	}
	if len(biblePrompts) != 1 || !strings.Contains(biblePrompts[0], "【已拆解分集大纲") || !strings.Contains(biblePrompts[0], "神手谷药房") {
		t.Fatalf("expected Bible prompt to be driven by persisted decomposed beats & on-stage cast, got:\n%s", strings.Join(biblePrompts, "\n---\n"))
	}
	if resp1.Project == nil || len(resp1.Project.Chapters) != 2 {
		t.Fatalf("expected persisted decompositions in NovelProject.Chapters, got %+v", resp1.Project)
	}
	for i, ch := range resp1.Project.Chapters {
		if len(ch.Episodes) != 2 || ch.DecomposedAt == "" || ch.DecomposedTextSig == "" {
			t.Fatalf("chapter %d missing persisted decomposition metadata: %+v", i, ch)
		}
	}

	// Verify series-overview accurately reports decomposed=true while produced=false!
	rrOv := doReq(t, h, srv.Token, http.MethodGet, "/api/canvas/novel/series-overview?bookId="+impResp.Book.ID+"&projectId="+resp1.Project.ID, nil)
	if rrOv.Code != 200 {
		t.Fatalf("series-overview failed: %d %s", rrOv.Code, rrOv.Body.String())
	}
	var ov struct {
		Book struct {
			Segments []struct {
				Index                  int  `json:"index"`
				Decomposed             bool `json:"decomposed"`
				DecomposedEpisodeCount int  `json:"decomposedEpisodeCount"`
				Produced               bool `json:"produced"`
				Adapted                bool `json:"adapted"`
			} `json:"segments"`
		} `json:"book"`
	}
	_ = json.Unmarshal(rrOv.Body.Bytes(), &ov)
	if len(ov.Book.Segments) != 2 || !ov.Book.Segments[0].Decomposed || ov.Book.Segments[0].DecomposedEpisodeCount != 2 || ov.Book.Segments[0].Produced {
		t.Fatalf("expected segment 0 decomposed=true(2 eps) & produced=false, got %+v", ov.Book.Segments)
	}

	// 2. Second batch-plan call on the same 2 chapters must REUSE persisted decompositions (0 new decompose LLM calls)!
	prevDecompCalls := decomposeCalls
	rrPlan2 := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/bible/batch-plan", map[string]any{
		"bookId":         impResp.Book.ID,
		"projectId":      resp1.Project.ID,
		"segmentIndices": []int{0, 1},
		"modelRef":       modelRef,
	})
	if rrPlan2.Code != 200 {
		t.Fatalf("batch-plan #2 failed: %d %s", rrPlan2.Code, rrPlan2.Body.String())
	}
	var resp2 struct {
		DecomposedSummary struct {
			ReusedSegments          []int `json:"reusedSegments"`
			NewlyDecomposedSegments []int `json:"newlyDecomposedSegments"`
		} `json:"decomposedSummary"`
	}
	_ = json.Unmarshal(rrPlan2.Body.Bytes(), &resp2)
	if decomposeCalls != prevDecompCalls || len(resp2.DecomposedSummary.ReusedSegments) != 2 || len(resp2.DecomposedSummary.NewlyDecomposedSegments) != 0 {
		t.Fatalf("expected 100%% persisted decomposition cache hit on second run, calls=%d->%d summary=%+v", prevDecompCalls, decomposeCalls, resp2.DecomposedSummary)
	}

	// 3. Explicit POST /api/canvas/novel/chapters/decompose: cached when forceRemake=false, re-runs when forceRemake=true.
	rrDecCached := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/chapters/decompose", map[string]any{
		"bookId":         impResp.Book.ID,
		"projectId":      resp1.Project.ID,
		"segmentIndices": []int{0},
		"forceRemake":    false,
		"modelRef":       modelRef,
	})
	if rrDecCached.Code != 200 || decomposeCalls != prevDecompCalls {
		t.Fatalf("expected chapters/decompose cache hit without LLM call, code=%d calls=%d", rrDecCached.Code, decomposeCalls)
	}
	rrDecForce := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/chapters/decompose", map[string]any{
		"bookId":         impResp.Book.ID,
		"projectId":      resp1.Project.ID,
		"segmentIndices": []int{0},
		"forceRemake":    true,
		"modelRef":       modelRef,
	})
	if rrDecForce.Code != 200 || decomposeCalls != prevDecompCalls+1 {
		t.Fatalf("expected chapters/decompose forceRemake=true to invoke 1 LLM call, code=%d calls=%d", rrDecForce.Code, decomposeCalls)
	}
}

func TestNovelAutopilotAvoidsDuplicateProductionAndReturnsHistoricalCanvas(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	// Register a mock provider so image/text model config is valid.
	modelRef := registerMockBatchTextProvider(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": `{"episodes":[]}`}}},
		})
	})

	rrImp := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/books/import", map[string]any{
		"title":       "防重复制作与历史画布加载测试",
		"fileName":    "anti_dup.txt",
		"text":        buildMultiChapterTestNovel(3),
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

	// Seed a NovelProject where:
	// - segment 0 is ALREADY PRODUCED with historical canvasId="canvas_hist_ch0"
	// - segment 1 is ONLY DECOMPOSED (analyzed, no batchId/doneImages)
	// - segment 2 is unworked
	seg0, seg1 := 0, 1
	proj, err := srv.saveNovelProjectDoc(&NovelProject{
		Title:  "防重复制作与历史画布加载测试",
		BookID: impResp.Book.ID,
		Chapters: []NovelProjectChapter{
			{
				ID:           "seg_0",
				Seq:          1,
				SegmentIndex: &seg0,
				Title:        "第1章 山门风云1",
				CanvasID:     "canvas_hist_ch0",
				BatchID:      "batch_hist_ch0",
				DoneImages:   8,
				Status:       "done",
			},
			{
				ID:           "seg_1",
				Seq:          2,
				SegmentIndex: &seg1,
				Title:        "第2章 山门风云2",
				Status:       "analyzed",
				Episodes:     []BatchTopicItem{{ID: "tp_1", Index: 0, Topic: "第2章已拆解分集", ImageCount: 6, Enabled: true}},
				DecomposedAt: time.Now().UTC().Format(time.RFC3339),
			},
		},
	})
	if err != nil {
		t.Fatalf("save project failed: %v", err)
	}

	// Case A: Requesting already-produced segment [0] WITHOUT forceRemake must NOT start duplicate production,
	// and must return alreadyProduced=true + existingCanvasId="canvas_hist_ch0"!
	rrDup := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/autopilot/start", map[string]any{
		"bookId":          impResp.Book.ID,
		"projectId":       proj.ID,
		"segmentIndices":  []int{0},
		"analyzeModelRef": modelRef,
		"imageModelRef":   modelRef,
		"autoRenderVideo": false,
	})
	if rrDup.Code != 200 {
		t.Fatalf("autopilot duplicate guard call failed: %d %s", rrDup.Code, rrDup.Body.String())
	}
	var dupResp struct {
		Started                 bool   `json:"started"`
		AlreadyProduced         bool   `json:"alreadyProduced"`
		ExistingCanvasID        string `json:"existingCanvasId"`
		SkippedProducedSegments []int  `json:"skippedProducedSegments"`
	}
	if err := json.Unmarshal(rrDup.Body.Bytes(), &dupResp); err != nil {
		t.Fatalf("decode dupResp failed: %v", err)
	}
	if dupResp.Started || !dupResp.AlreadyProduced || dupResp.ExistingCanvasID != "canvas_hist_ch0" || len(dupResp.SkippedProducedSegments) != 1 || dupResp.SkippedProducedSegments[0] != 0 {
		t.Fatalf("expected duplicate guard to block rerun & return historical canvasId, got %+v", dupResp)
	}

	// Case B: Mixed request [0, 1, 2] without forceRemake automatically skips produced [0] and only queues [1, 2]!
	rrMix := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/autopilot/start", map[string]any{
		"bookId":          impResp.Book.ID,
		"projectId":       proj.ID,
		"segmentIndices":  []int{0, 1, 2},
		"analyzeModelRef": modelRef,
		"imageModelRef":   modelRef,
		"autoRenderVideo": false,
	})
	if rrMix.Code != 200 {
		t.Fatalf("autopilot mixed call failed: %d %s", rrMix.Code, rrMix.Body.String())
	}
	var mixResp struct {
		Started                 bool  `json:"started"`
		Segments                []int `json:"segments"`
		SkippedProducedSegments []int `json:"skippedProducedSegments"`
	}
	_ = json.Unmarshal(rrMix.Body.Bytes(), &mixResp)
	// Stop background autopilot goroutine cleanly immediately.
	_ = doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/autopilot/stop", map[string]any{
		"projectId": proj.ID,
		"bookId":    impResp.Book.ID,
		"mode":      "pause_takeover",
	})
	if !mixResp.Started || len(mixResp.SkippedProducedSegments) != 1 || mixResp.SkippedProducedSegments[0] != 0 || len(mixResp.Segments) != 2 || mixResp.Segments[0] != 1 || mixResp.Segments[1] != 2 {
		t.Fatalf("expected mixed queue to auto-skip produced segment 0 and run [1,2], got %+v", mixResp)
	}

	// Case C: Explicit forceRemake=true on [0] is honored!
	rrForce := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/autopilot/start", map[string]any{
		"bookId":          impResp.Book.ID,
		"projectId":       proj.ID,
		"segmentIndices":  []int{0},
		"forceRemake":     true,
		"analyzeModelRef": modelRef,
		"imageModelRef":   modelRef,
		"autoRenderVideo": false,
	})
	if rrForce.Code != 200 {
		t.Fatalf("autopilot forceRemake call failed: %d %s", rrForce.Code, rrForce.Body.String())
	}
	var forceResp struct {
		Started                 bool  `json:"started"`
		Segments                []int `json:"segments"`
		SkippedProducedSegments []int `json:"skippedProducedSegments"`
	}
	_ = json.Unmarshal(rrForce.Body.Bytes(), &forceResp)
	_ = doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/autopilot/stop", map[string]any{
		"projectId": proj.ID,
		"bookId":    impResp.Book.ID,
		"mode":      "pause_takeover",
	})
	if !forceResp.Started || len(forceResp.Segments) != 1 || forceResp.Segments[0] != 0 || len(forceResp.SkippedProducedSegments) != 0 {
		t.Fatalf("expected explicit forceRemake=true to honor remake of segment 0, got %+v", forceResp)
	}
}

// TestNovelParallelChapterDecompositionBoundedConcurrency verifies that decomposing multiple
// uncached chapters runs concurrently (bounded to <=3 workers), persists all chapters in order
// without data races, and hits 100% cache on a second pass (#407).
func TestNovelParallelChapterDecompositionBoundedConcurrency(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	var inFlight atomic.Int32
	var peakInFlight atomic.Int32
	var totalCalls atomic.Int32

	modelRef := registerMockBatchTextProvider(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		cur := inFlight.Add(1)
		totalCalls.Add(1)
		for {
			prev := peakInFlight.Load()
			if cur <= prev || peakInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
		time.Sleep(80 * time.Millisecond)
		inFlight.Add(-1)

		reply := `{
			"storyCore": "少年踏入山门面临新考验",
			"pacingReason": "单章一集紧凑推进",
			"onStageCharacters": ["韩立", "三叔"],
			"onStageProps": ["碎银包"],
			"onStageScenes": ["山村土路"],
			"episodes": [{
				"topic": "少年踏出山村第一步",
				"openingHook": "清晨薄雾里马车停在村口",
				"angle": "离开故土的抉择",
				"sourceExcerpt": "三叔笑着递来银袋，韩立背起行囊踏上山道。",
				"payoff": "正式踏入七玄门考核之路",
				"cliffhanger": "前方山门人影攒动",
				"imageCount": 8
			}]
		}`
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": reply}}},
		})
	})

	var bookBuf strings.Builder
	for i := 1; i <= 4; i++ {
		bookBuf.WriteString(fmt.Sprintf("第%d章 山门试炼%d\n", i, i))
		bookBuf.WriteString(strings.Repeat(fmt.Sprintf("韩立在第%d章经历试炼与抉择，三叔与同门在旁见证。", i), 25))
		bookBuf.WriteString("\n\n")
	}
	rrImp := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/books/import", map[string]any{
		"title": "并发拆解测试小说",
		"text":  bookBuf.String(),
	})
	if rrImp.Code != http.StatusOK {
		t.Fatalf("import book failed: %d %s", rrImp.Code, rrImp.Body.String())
	}
	var impResp struct {
		Book NovelBookMeta `json:"book"`
	}
	if err := json.Unmarshal(rrImp.Body.Bytes(), &impResp); err != nil {
		t.Fatal(err)
	}
	if impResp.Book.SegmentCount < 4 {
		t.Fatalf("expected >=4 segments, got %d", impResp.Book.SegmentCount)
	}

	rrDec := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/chapters/decompose", map[string]any{
		"bookId":         impResp.Book.ID,
		"segmentIndices": []int{0, 1, 2, 3},
		"modelRef":       modelRef,
	})
	if rrDec.Code != http.StatusOK {
		t.Fatalf("decompose failed: %d %s", rrDec.Code, rrDec.Body.String())
	}
	var decResp struct {
		NewlyDecomposedSegments []int        `json:"newlyDecomposedSegments"`
		ReusedSegments          []int        `json:"reusedSegments"`
		Project                 NovelProject `json:"project"`
	}
	if err := json.Unmarshal(rrDec.Body.Bytes(), &decResp); err != nil {
		t.Fatal(err)
	}

	peak := peakInFlight.Load()
	if peak < 2 || peak > int32(chapterDecomposeMaxConcurrency) {
		t.Fatalf("expected bounded parallel peak in [2..%d], got peak=%d", chapterDecomposeMaxConcurrency, peak)
	}
	if len(decResp.NewlyDecomposedSegments) != 4 || len(decResp.ReusedSegments) != 0 {
		t.Fatalf("expected 4 newly decomposed and 0 reused, got newly=%v reused=%v", decResp.NewlyDecomposedSegments, decResp.ReusedSegments)
	}
	if len(decResp.Project.Chapters) != 4 {
		t.Fatalf("expected 4 persisted chapters in project, got %d", len(decResp.Project.Chapters))
	}

	// Second call must reuse 100% persisted cache with 0 additional LLM calls
	callsBefore := totalCalls.Load()
	rrDec2 := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/chapters/decompose", map[string]any{
		"bookId":         impResp.Book.ID,
		"projectId":      decResp.Project.ID,
		"segmentIndices": []int{0, 1, 2, 3},
		"modelRef":       modelRef,
	})
	if rrDec2.Code != http.StatusOK {
		t.Fatalf("second decompose failed: %d %s", rrDec2.Code, rrDec2.Body.String())
	}
	var decResp2 struct {
		NewlyDecomposedSegments []int `json:"newlyDecomposedSegments"`
		ReusedSegments          []int `json:"reusedSegments"`
	}
	if err := json.Unmarshal(rrDec2.Body.Bytes(), &decResp2); err != nil {
		t.Fatal(err)
	}
	if len(decResp2.ReusedSegments) != 4 || len(decResp2.NewlyDecomposedSegments) != 0 || totalCalls.Load() != callsBefore {
		t.Fatalf("expected 100%% cache hit on second call, got reused=%v newly=%v callsDelta=%d", decResp2.ReusedSegments, decResp2.NewlyDecomposedSegments, totalCalls.Load()-callsBefore)
	}
}
